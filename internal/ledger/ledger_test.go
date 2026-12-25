package ledger_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/ledger"
	"payments-platform/internal/testdb"
)

// newPayment adds a bare payment row, because every transfer points at one.
func newPayment(t *testing.T, pool *pgxpool.Pool, shop int64, key string) (id string) {
	t.Helper()
	err := pool.QueryRow(context.Background(),
		`insert into payments (merchant_id, idempotency_key, amount, card) values ($1, $2, 100000, 'test_ok') returning id`,
		shop, key).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func record(pool *pgxpool.Pool, payment string, entries ...ledger.Entry) error {
	ctx := context.Background()
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return ledger.Record(ctx, tx, ledger.Transfer{PaymentID: payment, Kind: "payment", Entries: entries})
	})
}

func wantBalance(t *testing.T, pool *pgxpool.Pool, account ledger.AccountID, want ledger.Kobo) {
	t.Helper()
	got, err := ledger.Balance(context.Background(), pool, account)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("account %d balance = %d, want %d", account, got, want)
	}
}

func TestUnbalancedTransferIsRefused(t *testing.T) {
	pool := testdb.New(t)
	shop, _, account := testdb.Shop(t, pool)
	p := newPayment(t, pool, shop, "a")

	err := record(pool, p,
		ledger.Entry{Account: ledger.BankOwesUs, Amount: -100}, ledger.Entry{Account: account, Amount: 99})
	if !errors.Is(err, ledger.ErrUnbalanced) {
		t.Fatalf("got %v, want ErrUnbalanced", err)
	}
	wantBalance(t, pool, account, 0)
}

// The database must protect the books even from code that skips our package.
func TestDatabaseProtectsTheBooks(t *testing.T) {
	pool := testdb.New(t)
	shop, _, account := testdb.Shop(t, pool)
	p := newPayment(t, pool, shop, "a")
	if err := record(pool, p,
		ledger.Entry{Account: ledger.BankOwesUs, Amount: -100}, ledger.Entry{Account: account, Amount: 100}); err != nil {
		t.Fatal(err)
	}
	newPayment(t, pool, shop, "b")

	for name, test := range map[string]struct{ sql, wantErr string }{
		"add a lone entry":       {`insert into entries (transfer_id, account_id, amount) select id, 1, 5 from transfers`, "does not balance"},
		"add an empty transfer":  {`insert into transfers (payment_id, kind) select id, 'x' from payments limit 1`, "does not balance"},
		"edit an entry":          {`update entries set amount = 1`, "never changed"},
		"delete an entry":        {`delete from entries`, "never changed"},
		"wipe the entries":       {`truncate entries`, "never changed"},
		"record a payment again": {`insert into transfers (payment_id, kind) select payment_id, kind from transfers`, "duplicate key"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pool.Exec(context.Background(), test.sql)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Errorf("got %v, want an error containing %q", err, test.wantErr)
			}
		})
	}
}

// Many payments and the background adding-up run at once. No kobo may go missing.
func TestBusyAccountsAddUpUnderLoad(t *testing.T) {
	pool := testdb.New(t)
	shop, _, account := testdb.Shop(t, pool)
	const n = 200
	ids := make([]string, n)
	for i := range ids {
		ids[i] = newPayment(t, pool, shop, string(rune('a'))+strings.Repeat("x", i))
	}

	var writers, adders sync.WaitGroup
	done := make(chan struct{})
	for range 3 {
		adders.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
					if err := ledger.AddUpBusyAccounts(context.Background(), pool); err != nil {
						t.Error(err)
						return
					}
				}
			}
		})
	}
	for _, id := range ids {
		writers.Go(func() {
			if err := record(pool, id,
				ledger.Entry{Account: ledger.BankOwesUs, Amount: -1000},
				ledger.Entry{Account: account, Amount: 985},
				ledger.Entry{Account: ledger.OurFees, Amount: 15}); err != nil {
				t.Error(err)
			}
		})
	}
	writers.Wait()
	close(done)
	adders.Wait()

	wantBalance(t, pool, ledger.BankOwesUs, -1000*n)
	wantBalance(t, pool, account, 985*n)
	wantBalance(t, pool, ledger.OurFees, 15*n)
}
