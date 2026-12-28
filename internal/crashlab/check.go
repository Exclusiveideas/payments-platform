package crashlab

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"payments-platform/internal/bank"
	"payments-platform/internal/fakebank"
)

// Report compares the bank's records with our books and with what the shop heard.
type Report struct {
	BankMoved     int64 // kobo, charges minus refunds
	BankRepeats   int   // requests the bank had already handled
	Notifications int
	NotifyRepeats int
	Checks        []Check
}

// Check is one thing that must be exactly right.
type Check struct {
	Name string `json:"name"`
	Got  int64  `json:"got"`
	Want int64  `json:"want"`
}

// Passed is true when every check is right.
func (r Report) Passed() bool {
	for _, c := range r.Checks {
		if c.Got != c.Want {
			return false
		}
	}
	return len(r.Checks) > 0
}

// Check inspects a lab whose orders are all finished.
func (l *Lab) Check(ctx context.Context) (Report, error) {
	bankSays := l.bank.Report()
	r := Report{BankRepeats: bankSays.Repeats, BankMoved: moved(bankSays)}
	charged := map[int64]int{} // amount -> how many times money moved
	for _, c := range bankSays.Charges {
		if c.Result == bank.Approved {
			charged[c.Amount]++
		}
	}
	refunded := map[int64]int{}
	for _, c := range bankSays.Refunds {
		refunded[c.Amount]++
	}
	missing, extra, refunds, notRefunded, extraRefunds := 0, 0, 0, 0, 0
	for order := 1; order <= l.opts.Orders; order++ {
		want := 1
		if isDeclined(order) {
			want = 0
		}
		got := charged[amountOf(order)]
		missing += max(0, want-got)
		extra += max(0, got-want)

		want = 0
		if isRefunded(order) {
			want = 1
		}
		refunds += want
		got = refunded[refundOf(order)]
		notRefunded += max(0, want-got)
		extraRefunds += max(0, got-want)
	}

	rows, err := l.pool.Query(ctx, `select id || ' payment.' || status from payments
		union all select id || ' refund.' || status from refunds`)
	if err != nil {
		return r, err
	}
	events, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return r, err
	}
	l.shop.mu.Lock()
	defer l.shop.mu.Unlock()
	r.Notifications, r.NotifyRepeats = l.shop.total, l.shop.total-len(l.shop.heard)
	notHeard, twoIDs := 0, 0
	for _, e := range events {
		switch len(l.shop.heard[e]) {
		case 0:
			notHeard++
		case 1:
		default:
			twoIDs++
		}
	}

	expect := func(name string, got, want int64) { r.Checks = append(r.Checks, Check{name, got, want}) }
	query := func(sql string) (n int64) {
		if qerr := l.pool.QueryRow(ctx, sql).Scan(&n); qerr != nil {
			err = errors.Join(err, qerr)
		}
		return n
	}
	declined := l.opts.Orders / 10
	expect("orders charged more than once", int64(extra), 0)
	expect("orders never charged", int64(missing), 0)
	expect("orders refunded more than once", int64(extraRefunds), 0)
	expect("orders never refunded", int64(notRefunded), 0)
	expect("kobo the books say the bank moved", query(booked), r.BankMoved)
	expect("payments marked succeeded", query(`select count(*) from payments where status = 'succeeded'`), int64(l.opts.Orders-declined))
	expect("payments marked declined", query(`select count(*) from payments where status = 'declined'`), int64(declined))
	expect("refunds marked succeeded", query(`select count(*) from refunds where status = 'succeeded'`), int64(refunds))
	expect("transfers that don't add up to zero", query(`select count(*) from (select from entries group by transfer_id having sum(amount) <> 0) x`), 0)
	expect("balances that don't match their entries", query(`
		select count(*) from accounts a
		where balance + coalesce((select sum(amount) from balance_changes where account_id = a.id), 0)
		   <> coalesce((select sum(amount) from entries where account_id = a.id), 0)`), 0)
	expect("results the shop never heard about", int64(notHeard), 0)
	expect("results with two different notifications", int64(twoIDs), 0)
	expect("wrong results sent to the shop", int64(len(l.shop.heard)-(len(events)-notHeard)), 0)
	expect("notifications with a bad signature", int64(l.shop.forged), 0)
	return r, err
}

// moved adds up the bank's records: charges minus refunds.
func moved(r fakebank.Report) (total int64) {
	for _, c := range r.Charges {
		if c.Result == bank.Approved {
			total += c.Amount
		}
	}
	for _, c := range r.Refunds {
		total -= c.Amount
	}
	return total
}

// booked adds up the money our books say the bank has moved.
const booked = `select coalesce(-sum(amount), 0)::bigint from entries where account_id = 1`
