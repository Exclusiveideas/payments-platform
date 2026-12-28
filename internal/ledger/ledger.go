// Package ledger is the books. It is the only package that records money.
//
// Every transfer has two or more entries that add up to zero. A negative entry
// says where the money is. A positive entry says who it belongs to.
//
// A ₦10,000 payment looks like this, in kobo:
//
//	bank owes us    -1,000,000
//	the shop          +985,000
//	our fee            +15,000
//	                ----------
//	                         0
package ledger

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Kobo is an amount of money. 100 kobo = 1 naira. Whole numbers only, because
// fractions stored as floats lose money to rounding.
type Kobo int64

// AccountID points at one row in the accounts table.
type AccountID int64

// Our own accounts, created in 001_core.sql.
const (
	BankOwesUs AccountID = 1
	OurFees    AccountID = 2
)

// ShopWaiting is money a shop has earned that the bank hasn't sent us yet.
const ShopWaiting = "shop_waiting"

// ErrUnbalanced means the entries didn't add up to zero.
var ErrUnbalanced = errors.New("entries do not add up to zero")

// Entry is one line in the books.
type Entry struct {
	Account AccountID
	Amount  Kobo
}

// Transfer is one money movement.
type Transfer struct {
	PaymentID string
	RefundID  string // empty unless money is going back
	Kind      string
	Entries   []Entry
}

// Record writes a transfer and updates the balances.
//
// It asks for a transaction (tx), not a pool, on purpose. The caller has to
// save the books together with whatever caused them, or not at all.
func Record(ctx context.Context, tx pgx.Tx, t Transfer) error {
	var total Kobo
	for _, e := range t.Entries {
		total += e.Amount
	}
	// The database checks this too. Checking here gives a clearer error.
	if total != 0 || len(t.Entries) < 2 {
		return fmt.Errorf("%w: %d entries, total %d", ErrUnbalanced, len(t.Entries), total)
	}

	var id int64
	err := tx.QueryRow(ctx,
		`insert into transfers (payment_id, kind, refund_id) values ($1, $2, nullif($3, '')) returning id`,
		t.PaymentID, t.Kind, t.RefundID).Scan(&id)
	if err != nil {
		return fmt.Errorf("insert transfer: %w", err)
	}

	// Two transfers that lock the same accounts in opposite orders would wait
	// for each other forever (a deadlock). Always going in id order avoids it.
	entries := slices.Clone(t.Entries)
	slices.SortFunc(entries, func(a, b Entry) int { return int(a.Account - b.Account) })

	for _, e := range entries {
		if _, err := tx.Exec(ctx,
			`insert into entries (transfer_id, account_id, amount) values ($1, $2, $3)`,
			id, e.Account, e.Amount); err != nil {
			return fmt.Errorf("insert entry: %w", err)
		}
		if err := addToBalance(ctx, tx, e); err != nil {
			return fmt.Errorf("update balance: %w", err)
		}
	}
	return nil
}

func addToBalance(ctx context.Context, tx pgx.Tx, e Entry) error {
	tag, err := tx.Exec(ctx,
		`update accounts set balance = balance + $2 where id = $1 and not busy`, e.Account, e.Amount)
	if err != nil || tag.RowsAffected() == 1 {
		return err
	}
	// A busy account: leave a note for AddUpBusyAccounts instead of queueing.
	_, err = tx.Exec(ctx,
		`insert into balance_changes (account_id, amount) values ($1, $2)`, e.Account, e.Amount)
	return err
}

// AddUpBusyAccounts moves waiting balance changes into the real balances.
// The delete and the update are one statement, so nothing is counted twice.
func AddUpBusyAccounts(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `
		with taken as (
			delete from balance_changes returning account_id, amount
		), sums as (
			select account_id, sum(amount)::bigint as amount from taken group by account_id
		)
		update accounts set balance = accounts.balance + sums.amount
		from sums where accounts.id = sums.account_id`)
	return err
}

// Balance returns an account's balance, including changes not added up yet.
func Balance(ctx context.Context, pool *pgxpool.Pool, id AccountID) (Kobo, error) {
	var b Kobo
	err := pool.QueryRow(ctx, `
		select balance + coalesce((select sum(amount) from balance_changes where account_id = $1), 0)::bigint
		from accounts where id = $1`, id).Scan(&b)
	return b, err
}

// querier is anything that can run a query: a pool or a transaction.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ShopAccount finds one of a shop's accounts.
func ShopAccount(ctx context.Context, q querier, merchantID int64, kind string) (AccountID, error) {
	var id AccountID
	err := q.QueryRow(ctx,
		`select id from accounts where merchant_id = $1 and kind = $2`, merchantID, kind).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("find %s account for merchant %d: %w", kind, merchantID, err)
	}
	return id, nil
}
