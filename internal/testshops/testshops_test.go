package testshops_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/bank"
	"payments-platform/internal/checkout"
	"payments-platform/internal/jobs"
	"payments-platform/internal/ledger"
	"payments-platform/internal/merchants"
	"payments-platform/internal/payments"
	"payments-platform/internal/refunds"
	"payments-platform/internal/testdb"
	"payments-platform/internal/testshops"
)

const okCard, badCard = "4242424242424242", "4000000000000002"

var ctx = context.Background()

type fakeBank struct{}

func (fakeBank) Charge(_ context.Context, _ string, r bank.ChargeRequest) (bank.Result, error) {
	if r.Card == "test_ok" {
		return bank.Approved, nil
	}
	return bank.Declined, nil
}

func (fakeBank) Refund(context.Context, string, bank.RefundRequest) error { return nil }

func open(t *testing.T, pool *pgxpool.Pool) (id int64, shop testshops.Shop) {
	t.Helper()
	shop, err := testshops.Open(ctx, pool, "Tola's Cakes", 72*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if id, err = merchants.ByAPIKey(ctx, pool, shop.APIKey); err != nil {
		t.Fatal(err)
	}
	return id, shop
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) (n int64) {
	t.Helper()
	if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func link(pool *pgxpool.Pool, shop int64, key, what string) (checkout.Checkout, error) {
	c, _, err := checkout.Create(ctx, pool, checkout.New{
		MerchantID: shop, IdempotencyKey: key, Amount: 500_000, Description: what, ReturnURL: "https://shop.example"})
	return c, err
}

// refund gives back part of a shop's only paid payment.
func refund(pool *pgxpool.Pool, shop int64, key string, amount ledger.Kobo) (created bool, err error) {
	var payment string
	if err := pool.QueryRow(ctx, `select id from payments where merchant_id = $1 and status = 'succeeded'`, shop).Scan(&payment); err != nil {
		return false, err
	}
	_, created, err = refunds.Create(ctx, pool, refunds.NewRefund{
		MerchantID: shop, PaymentID: payment, IdempotencyKey: key, Amount: amount})
	return created, err
}

// work lets the workers charge and refund everything that is waiting.
func work(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, r := range []*jobs.Runner{
		{Kind: jobs.ChargePayment, Do: (&payments.Worker{Pool: pool, Bank: fakeBank{}, Log: log}).Do},
		{Kind: jobs.SendRefund, Do: (&refunds.Worker{Pool: pool, Bank: fakeBank{}, Log: log}).Do},
	} {
		r.Pool, r.Log, r.BorrowFor = pool, log, time.Minute
		for worked := true; worked; {
			var err error
			if worked, err = r.RunOne(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := ledger.AddUpBusyAccounts(ctx, pool); err != nil {
		t.Fatal(err)
	}
}

func clean(t *testing.T, pool *pgxpool.Pool, want int) {
	t.Helper()
	if got, err := testshops.Clean(ctx, pool); err != nil || got != want {
		t.Fatalf("deleted %d shops, %v; want %d", got, err, want)
	}
}

func TestDeletingAShopKeepsTheBooks(t *testing.T) {
	pool := testdb.New(t)
	ada, adaKey, adaAccount := testdb.Shop(t, pool) // stays forever
	tola, shop := open(t, pool)

	if _, err := merchants.SetWebhook(ctx, pool, tola, "https://shop.example"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := merchants.SignIn(ctx, pool, shop.APIKey); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{ada, tola} {
		c, err := link(pool, id, "cake", "Cake")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := checkout.Pay(ctx, pool, c.ID, badCard); err != nil {
			t.Fatal(err)
		}
		work(t, pool)
		if _, err := checkout.Pay(ctx, pool, c.ID, okCard); err != nil {
			t.Fatal(err)
		}
	}
	work(t, pool)
	for _, id := range []int64{ada, tola} {
		if _, err := refund(pool, id, "cake was late", 100_000); err != nil {
			t.Fatal(err)
		}
	}
	work(t, pool)
	clean(t, pool, 0) // still open

	const accounts = `select sum(balance)::bigint from accounts where merchant_id is null or merchant_id = $1`
	ours, entries := count(t, pool, accounts, ada), count(t, pool, `select count(*) from entries`)

	exec(t, pool, `update merchants set expires_at = now() - interval '2 minutes' where id = $1`, tola)
	if _, err := merchants.ByAPIKey(ctx, pool, shop.APIKey); !errors.Is(err, merchants.ErrBadKey) {
		t.Errorf("key of an expired shop: %v, want ErrBadKey", err)
	}
	clean(t, pool, 1)
	clean(t, pool, 0)

	for name, sql := range map[string]string{
		"links":           `select count(*) from checkouts where merchant_id = $1`,
		"sessions":        `select count(*) from sessions where merchant_id = $1`,
		"notifications":   `select count(*) from notifications n join payments p on p.id = n.payment_id where p.merchant_id = $1`,
		"jobs":            `select count(*) from jobs j join payments p on p.id = j.payment_id where p.merchant_id = $1`,
		"declined":        `select count(*) from payments where merchant_id = $1 and status = 'declined'`,
		"private details": `select count(*) from merchants where id = $1 and (name like 'Tola%' or api_key_hash is not null or webhook_url is not null)`,
		"payment details": `select count(*) from payments where merchant_id = $1 and (checkout_id is not null or idempotency_key <> id)`,
		"refund details":  `select count(*) from refunds r join payments p on p.id = r.payment_id where p.merchant_id = $1 and r.idempotency_key <> r.id`,
	} {
		if n := count(t, pool, sql, tola); n != 0 {
			t.Errorf("%s: %d left, want 0", name, n)
		}
	}
	if n := count(t, pool, `select count(*) from entries`); n != entries {
		t.Errorf("the books had %d entries and now have %d", entries, n)
	}
	if now := count(t, pool, accounts, ada); now != ours {
		t.Errorf("other accounts added up to %d and now to %d", ours, now)
	}
	if n := count(t, pool, `select sum(balance)::bigint from accounts`); n != 0 {
		t.Errorf("all accounts add up to %d, want 0", n)
	}
	// The other shop didn't notice.
	if id, err := merchants.ByAPIKey(ctx, pool, adaKey); err != nil || id != ada {
		t.Errorf("Ada's key: %d, %v", id, err)
	}
	if b, err := ledger.Balance(ctx, pool, adaAccount); err != nil || b != 392_500 {
		t.Errorf("Ada's balance: %d, %v", b, err)
	}
	if n := count(t, pool, `select count(*) from payments where merchant_id = $1 and checkout_id is not null`, ada); n != 2 {
		t.Errorf("Ada has %d payments, want 2", n)
	}
}

func TestDeletingWaitsForTheBank(t *testing.T) {
	pool := testdb.New(t)
	id, _ := open(t, pool)
	c, err := link(pool, id, "cake", "Cake")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := checkout.Pay(ctx, pool, c.ID, okCard); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `update merchants set expires_at = now() - interval '1 day' where id = $1`, id)
	clean(t, pool, 0) // the bank may have taken the money
	work(t, pool)
	if _, err := refund(pool, id, "late", 500_000); err != nil {
		t.Fatal(err)
	}
	clean(t, pool, 0) // the bank may have given it back
	exec(t, pool, `update refunds set status = 'unknown'`)
	clean(t, pool, 0)
	work(t, pool)
	clean(t, pool, 1)
	if n := count(t, pool, `select balance from accounts where merchant_id = $1`, id); n != -7_500 { // the fee
		t.Errorf("balance is %d, want -7500", n)
	}
}

func TestClose(t *testing.T) {
	pool := testdb.New(t)
	ada, adaKey, _ := testdb.Shop(t, pool)
	if err := testshops.Close(ctx, pool, ada); !errors.Is(err, testshops.ErrNotTestShop) {
		t.Errorf("closing a permanent shop: %v, want ErrNotTestShop", err)
	}
	if _, err := merchants.ByAPIKey(ctx, pool, adaKey); err != nil {
		t.Error(err)
	}

	id, shop := open(t, pool)
	c, err := link(pool, id, "cake", "Cake")
	if err != nil {
		t.Fatal(err)
	}
	if err := testshops.Close(ctx, pool, id); err != nil {
		t.Fatal(err)
	}
	if _, err := merchants.ByAPIKey(ctx, pool, shop.APIKey); !errors.Is(err, merchants.ErrBadKey) {
		t.Errorf("key: %v, want ErrBadKey", err)
	}
	if _, err := checkout.Pay(ctx, pool, c.ID, okCard); !errors.Is(err, checkout.ErrExpired) {
		t.Errorf("paying: %v, want ErrExpired", err)
	}
	clean(t, pool, 0) // requests may still be running
	exec(t, pool, `update merchants set expires_at = now() - interval '2 minutes' where id = $1`, id)
	clean(t, pool, 1)
}

func TestLinksEndWithTheShop(t *testing.T) {
	pool := testdb.New(t)
	id, _ := open(t, pool)
	exec(t, pool, `update merchants set expires_at = now() + interval '1 hour' where id = $1`, id)
	c, err := link(pool, id, "cake", "Cake")
	if err != nil {
		t.Fatal(err)
	}
	if left := time.Until(c.ExpiresAt); left > time.Hour+time.Minute || !c.TestShop {
		t.Errorf("link lasts %s, test shop %v; want an hour, true", left, c.TestShop)
	}
}

func TestOneShopCantTakeTooMuch(t *testing.T) {
	pool := testdb.New(t)
	id, _ := open(t, pool)
	ada, _, _ := testdb.Shop(t, pool)
	pay := func(shop int64, key string) (bool, error) {
		_, created, err := payments.Create(ctx, pool, payments.NewPayment{
			MerchantID: shop, IdempotencyKey: key, Amount: 500_000, CardNumber: okCard})
		return created, err
	}
	const fill = `insert into payments (merchant_id, idempotency_key, amount, card) select $1, 'fill ' || n, 10000, 'test_ok' from generate_series(1, $2::int) n`
	exec(t, pool, fill, id, testshops.MaxPayments-1)
	exec(t, pool, fill, ada, testshops.MaxPayments+1)

	if _, err := pay(id, "last"); err != nil {
		t.Errorf("the last allowed payment: %v", err)
	}
	if _, err := pay(id, "too many"); !errors.Is(err, testshops.ErrFull) {
		t.Errorf("one too many: %v, want ErrFull", err)
	}
	// Asking again about a payment we took must not say "full".
	if created, err := pay(id, "last"); err != nil || created {
		t.Errorf("sending the last one again: created %v, %v", created, err)
	}
	if n := count(t, pool, `select count(*) from payments where merchant_id = $1`, id); n != testshops.MaxPayments {
		t.Errorf("%d payments, want %d", n, testshops.MaxPayments)
	}
	if _, err := pay(ada, "more"); err != nil {
		t.Errorf("a permanent shop has no limit: %v", err)
	}
	if _, err := link(pool, id, "x", "Verify your GTBank card"); !errors.Is(err, testshops.ErrRealName) {
		t.Errorf("link with a bank's name: %v, want ErrRealName", err)
	}
}

func TestOneShopCantRefundTooOften(t *testing.T) {
	pool := testdb.New(t)
	id, _ := open(t, pool)
	ada, _, _ := testdb.Shop(t, pool)
	for _, shop := range []int64{id, ada} {
		if _, _, err := payments.Create(ctx, pool, payments.NewPayment{
			MerchantID: shop, IdempotencyKey: "one", Amount: 500_000, CardNumber: okCard}); err != nil {
			t.Fatal(err)
		}
	}
	work(t, pool)
	exec(t, pool, `insert into refunds (payment_id, idempotency_key, amount)
		select p.id, 'fill ' || n, 1 from payments p, generate_series(1, $1::int) n`, testshops.MaxRefunds-1)

	if _, err := refund(pool, id, "last", 1); err != nil {
		t.Errorf("the last allowed refund: %v", err)
	}
	if _, err := refund(pool, id, "too many", 1); !errors.Is(err, testshops.ErrFull) {
		t.Errorf("one too many: %v, want ErrFull", err)
	}
	// Asking again about a refund we took must not say "full".
	if created, err := refund(pool, id, "last", 1); err != nil || created {
		t.Errorf("sending the last one again: created %v, %v", created, err)
	}
	if n := count(t, pool, `select count(*) from jobs where kind = 'send_refund'`); n != 1 {
		t.Errorf("%d refund jobs, want 1", n)
	}
	for _, key := range []string{"last", "more"} {
		if _, err := refund(pool, ada, key, 1); err != nil {
			t.Errorf("a permanent shop has no limit: %v", err)
		}
	}
}

func TestOnlySoManyShops(t *testing.T) {
	pool := testdb.New(t)
	exec(t, pool, `insert into merchants (name, expires_at) select 'x', now() + interval '1 day' from generate_series(1, $1::int)`, testshops.MaxOpen-1)
	exec(t, pool, `insert into merchants (name, expires_at) values ('closed', now())`) // doesn't count
	var wg sync.WaitGroup
	errs := make([]error, 5)
	for i := range errs {
		wg.Go(func() { _, errs[i] = testshops.Open(ctx, pool, "Last one", time.Hour) })
	}
	wg.Wait()
	opened := 0
	for _, err := range errs {
		if err == nil {
			opened++
		} else if !errors.Is(err, testshops.ErrAllTaken) {
			t.Error(err)
		}
	}
	if opened != 1 {
		t.Errorf("%d shops got the last place, want 1", opened)
	}
}
