// Package checkout is the payment page's side of an order: a shop opens a
// checkout, and a shopper pays it.
package checkout

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/ledger"
	"payments-platform/internal/payments"
	"payments-platform/internal/testshops"
)

// State is what the payment page shows.
type State string

// The states of a checkout.
const (
	Open       State = "open"       // waiting for a card
	Declined   State = "declined"   // the last card was refused, try another
	Processing State = "processing" // waiting for the bank
	Checking   State = "checking"   // the bank didn't answer, asking again
	Paid       State = "paid"
	Expired    State = "expired"
)

// maxTries stops someone from using a checkout to test a pile of stolen cards.
const maxTries = 10

// Problems the caller can fix.
var (
	ErrNotFound    = errors.New("checkout not found")
	ErrExpired     = errors.New("this checkout has expired")
	ErrTooMany     = errors.New("too many cards were declined, please ask the shop for a new link")
	ErrDescription = errors.New("description must be 1 to 200 characters")
)

// Checkout is one order to be paid.
type Checkout struct {
	ID          string
	MerchantID  int64
	Shop        string
	Amount      ledger.Kobo
	Description string
	ReturnURL   string
	ExpiresAt   time.Time
	State       State
	// Refunded has gone back to the customer. Refunding is on its way back: the
	// bank hasn't confirmed it yet.
	Refunded, Refunding ledger.Kobo
	// TestShop is true when a visitor made up this shop.
	TestShop bool
}

// New is what a shop sends to open a checkout.
type New struct {
	MerchantID     int64
	IdempotencyKey string
	Amount         ledger.Kobo
	Description    string
	ReturnURL      string
}

// Create opens a checkout. Sending the same key again returns the first one.
func Create(ctx context.Context, pool *pgxpool.Pool, n New) (c Checkout, created bool, err error) {
	n.Description = strings.TrimSpace(n.Description)
	switch {
	case n.IdempotencyKey == "" || len(n.IdempotencyKey) > 255:
		return c, false, payments.ErrKey
	case n.Amount < payments.MinAmount || n.Amount > payments.MaxAmount:
		return c, false, payments.ErrAmount
	case n.Description == "" || len([]rune(n.Description)) > 200:
		return c, false, ErrDescription
	}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// A link can't outlive its shop. "least" ignores the null that a shop
		// without an end date has.
		tag, err := tx.Exec(ctx, `
			insert into checkouts (merchant_id, idempotency_key, amount, description, return_url, expires_at)
			select id, $2, $3, $4, $5, least(now() + interval '24 hours', expires_at) from merchants where id = $1
			on conflict (merchant_id, idempotency_key) do nothing`,
			n.MerchantID, n.IdempotencyKey, n.Amount, n.Description, n.ReturnURL)
		if err != nil {
			return err
		}
		created = tag.RowsAffected() == 1
		c, err = get(ctx, tx, `c.merchant_id = $1 and c.idempotency_key = $2`, n.MerchantID, n.IdempotencyKey)
		if err != nil || !created || !c.TestShop {
			return err
		}
		if err := testshops.CheckText(c.Description); err != nil {
			return err
		}
		return testshops.CheckRoom(ctx, tx, n.MerchantID)
	})
	if err != nil {
		return Checkout{}, false, err
	}
	if c.Amount != n.Amount || c.Description != n.Description || c.ReturnURL != n.ReturnURL {
		return Checkout{}, false, payments.ErrKeyReused
	}
	return c, created, nil
}

// Get returns a checkout by its id.
func Get(ctx context.Context, pool *pgxpool.Pool, id string) (Checkout, error) {
	return get(ctx, pool, `c.id = $1`, id)
}

// querier is anything that can run a query: a pool or a transaction.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func get(ctx context.Context, q querier, where string, args ...any) (c Checkout, err error) {
	// A payment that isn't declined always counts. There is at most one of them.
	var status *payments.Status // nil when nobody has tried to pay
	err = q.QueryRow(ctx, `
		select c.id, c.merchant_id, m.name, c.amount, c.description, c.return_url, c.expires_at, m.expires_at is not null,
			(select p.status from payments p where p.checkout_id = c.id
			 order by p.status = 'declined' limit 1),
			back.refunded, back.refunding
		from checkouts c join merchants m on m.id = c.merchant_id
		cross join lateral (
			select coalesce(sum(r.amount) filter (where r.status = 'succeeded'), 0)::bigint as refunded,
				coalesce(sum(r.amount) filter (where r.status <> 'succeeded'), 0)::bigint as refunding
			from refunds r join payments p on p.id = r.payment_id where p.checkout_id = c.id) back
		where `+where, args...).
		Scan(&c.ID, &c.MerchantID, &c.Shop, &c.Amount, &c.Description, &c.ReturnURL, &c.ExpiresAt, &c.TestShop, &status,
			&c.Refunded, &c.Refunding)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.State = stateOf(status, time.Now().After(c.ExpiresAt))
	return c, nil
}

func stateOf(payment *payments.Status, expired bool) State {
	if payment != nil {
		switch *payment {
		case payments.Succeeded:
			return Paid
		case payments.Pending:
			return Processing
		case payments.Unknown:
			return Checking
		}
	}
	switch {
	case expired:
		return Expired
	case payment != nil:
		return Declined
	default:
		return Open
	}
}

// Pay starts a payment for a checkout and returns its new state. If one is
// already on its way or done, it changes nothing. So a double tap, or the same
// page open in two tabs, can't pay twice.
func Pay(ctx context.Context, pool *pgxpool.Pool, id, cardNumber string) (c Checkout, err error) {
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// Lock first, then look, as two separate queries. A second tap waits on
		// the lock. Its next query then sees what the first tap saved. In one
		// query, it could still see the payments as they were before the wait.
		if _, err := tx.Exec(ctx, `select from checkouts where id = $1 for update`, id); err != nil {
			return err
		}
		var err error
		if c, err = get(ctx, tx, `c.id = $1`, id); err != nil {
			return err
		}
		switch c.State {
		case Expired:
			return ErrExpired
		case Processing, Checking, Paid:
			return nil
		}

		var tries int
		if err := tx.QueryRow(ctx, `select count(*) from payments where checkout_id = $1`, id).Scan(&tries); err != nil {
			return err
		}
		if tries >= maxTries {
			return ErrTooMany
		}
		if _, _, err := payments.CreateIn(ctx, tx, payments.NewPayment{
			MerchantID:     c.MerchantID,
			IdempotencyKey: fmt.Sprintf("checkout %s try %d", id, tries+1),
			Amount:         c.Amount,
			CardNumber:     cardNumber,
			CheckoutID:     id,
		}); err != nil {
			return err
		}
		c.State = Processing
		return nil
	})
	return c, err
}
