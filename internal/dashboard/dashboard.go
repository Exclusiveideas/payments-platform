// Package dashboard answers a shop owner's questions about their payments. It
// only reads, so it is free to look across every table.
package dashboard

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/ledger"
	"payments-platform/internal/payments"
	"payments-platform/internal/refunds"
)

// PageSize is how many payments List returns at a time.
const PageSize = 25

// Summary is the top of the dashboard. The numbers cover the last 24 hours,
// apart from Waiting, which is the shop's whole balance.
type Summary struct {
	Shop      string      `json:"shop"`
	Waiting   ledger.Kobo `json:"waiting"`
	Taken     ledger.Kobo `json:"taken"`
	Succeeded int         `json:"succeeded"`
	Declined  int         `json:"declined"`
	Open      int         `json:"open"` // no final answer from the bank yet, however old
	// OpenedAt and ExpiresAt are only there for a test shop. It gets deleted then.
	OpenedAt  *time.Time `json:"opened_at,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// GetSummary adds up a shop's payments.
func GetSummary(ctx context.Context, pool *pgxpool.Pool, merchantID int64) (s Summary, err error) {
	err = pool.QueryRow(ctx, `
		select m.name, a.balance,
			coalesce(sum(p.amount) filter (where p.status = 'succeeded'), 0)::bigint,
			count(p.id) filter (where p.status = 'succeeded'),
			count(p.id) filter (where p.status = 'declined'),
			(select count(*) from payments o where o.merchant_id = m.id and o.status in ('pending', 'unknown')),
			case when m.expires_at is not null then m.created_at end, m.expires_at
		from merchants m
		join accounts a on a.merchant_id = m.id and a.kind = $2
		left join payments p on p.merchant_id = m.id and p.created_at > now() - interval '24 hours'
		where m.id = $1
		group by m.id, a.balance`, merchantID, ledger.ShopWaiting).
		Scan(&s.Shop, &s.Waiting, &s.Taken, &s.Succeeded, &s.Declined, &s.Open, &s.OpenedAt, &s.ExpiresAt)
	return s, err
}

// Payment is one row in the list.
type Payment struct {
	ID          string          `json:"id"`
	Amount      ledger.Kobo     `json:"amount"`
	Status      payments.Status `json:"status"`
	Card        string          `json:"card"`
	Description string          `json:"description"` // empty for payments made through the API
	CreatedAt   time.Time       `json:"created_at"`
	Refunded    ledger.Kobo     `json:"refunded"`
	Refunding   ledger.Kobo     `json:"refunding"` // the bank hasn't confirmed it yet
}

const paymentColumns = `p.id, p.amount, p.status, p.card, coalesce(c.description, ''), p.created_at,
	back.refunded, back.refunding
	from payments p left join checkouts c on c.id = p.checkout_id
	cross join lateral (
		select coalesce(sum(r.amount) filter (where r.status = 'succeeded'), 0)::bigint as refunded,
			coalesce(sum(r.amount) filter (where r.status <> 'succeeded'), 0)::bigint as refunding
		from refunds r where r.payment_id = p.id) back`

// List returns a shop's newest payments. To get the next page, pass the id of
// the last payment on this one as before. Unlike page numbers, that never
// repeats or skips a payment when new ones arrive in between.
func List(ctx context.Context, pool *pgxpool.Pool, merchantID int64, status payments.Status, before string) ([]Payment, error) {
	rows, err := pool.Query(ctx, `
		select `+paymentColumns+`
		where p.merchant_id = $1
			and ($2 = '' or p.status = $2)
			and ($3 = '' or (p.created_at, p.id) <
				(select created_at, id from payments where id = $3 and merchant_id = $1))
		order by p.created_at desc, p.id desc
		limit $4`, merchantID, string(status), before, PageSize)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Payment])
}

// Entry is one line in the books, in words.
type Entry struct {
	Account string      `json:"account"`
	Amount  ledger.Kobo `json:"amount"`
}

// Notification is whether the shop's server has heard about a payment.
type Notification struct {
	ID          string     `json:"id"`
	Type        string     `json:"type"`
	DeliveredAt *time.Time `json:"delivered_at"`
	GaveUpAt    *time.Time `json:"gave_up_at"`
	Tries       int        `json:"tries"` // failed tries so far, while we're still trying
	NextTryAt   *time.Time `json:"next_try_at"`
}

// Refund is money going back to the customer.
type Refund struct {
	ID        string         `json:"id"`
	Amount    ledger.Kobo    `json:"amount"`
	Status    refunds.Status `json:"status"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// Detail is everything about one payment.
type Detail struct {
	Payment
	UpdatedAt     time.Time      `json:"updated_at"`
	Entries       []Entry        `json:"entries"` // of the payment, not its refunds
	Notifications []Notification `json:"notifications"`
	Refunds       []Refund       `json:"refunds"`
	CheckoutID    string         `json:"-"` // empty for payments made through the API
}

// Get returns one of a shop's payments. Another shop's payment is "not found".
func Get(ctx context.Context, pool *pgxpool.Pool, merchantID int64, id string) (d Detail, err error) {
	// One snapshot for all the queries, so the status and the books always agree.
	snapshot := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err = pgx.BeginTxFunc(ctx, pool, snapshot, func(tx pgx.Tx) error {
		p := &d.Payment
		err := tx.QueryRow(ctx, `select `+paymentColumns+` where p.id = $1 and p.merchant_id = $2`, id, merchantID).
			Scan(&p.ID, &p.Amount, &p.Status, &p.Card, &p.Description, &p.CreatedAt, &p.Refunded, &p.Refunding)
		if errors.Is(err, pgx.ErrNoRows) {
			return payments.ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `select updated_at, coalesce(checkout_id, '') from payments where id = $1`, id).
			Scan(&d.UpdatedAt, &d.CheckoutID); err != nil {
			return err
		}

		rows, err := tx.Query(ctx, `
			select a.kind, e.amount from entries e
			join transfers t on t.id = e.transfer_id
			join accounts a on a.id = e.account_id
			where t.payment_id = $1 and t.refund_id is null order by e.id`, id)
		if err != nil {
			return err
		}
		if d.Entries, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Entry]); err != nil {
			return err
		}

		rows, err = tx.Query(ctx, `
			select n.id, n.type, n.delivered_at, n.gave_up_at, coalesce(j.attempts, 0), j.run_at
			from notifications n
			left join jobs j on j.payment_id = n.payment_id and j.kind = 'notify_shop'
				and j.refund_id is not distinct from n.refund_id
			where n.payment_id = $1 order by n.created_at`, id)
		if err != nil {
			return err
		}
		if d.Notifications, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Notification]); err != nil {
			return err
		}

		rows, err = tx.Query(ctx, `
			select id, amount, status, updated_at from refunds where payment_id = $1 order by created_at`, id)
		if err != nil {
			return err
		}
		d.Refunds, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Refund])
		return err
	})
	return d, err
}
