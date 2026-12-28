package checkout

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/payments"
	"payments-platform/internal/testdb"
)

const okCard, badCard = "4242424242424242", "4000000000000002"

func open(t *testing.T) (*pgxpool.Pool, New, Checkout) {
	t.Helper()
	pool := testdb.New(t)
	shop, _, _ := testdb.Shop(t, pool)
	n := New{MerchantID: shop, IdempotencyKey: "order-1", Amount: 1_000_000, Description: "Red shoes", ReturnURL: "https://shop.example"}
	c, created, err := Create(context.Background(), pool, n)
	if err != nil || !created {
		t.Fatal(created, err)
	}
	return pool, n, c
}

// settle does the worker's part: it gives the waiting payment a result.
func settle(t *testing.T, pool *pgxpool.Pool, status payments.Status) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `update payments set status = $1 where status in ('pending', 'unknown')`, status); err != nil {
		t.Fatal(err)
	}
}

func wantState(t *testing.T, pool *pgxpool.Pool, id string, want State) {
	t.Helper()
	c, err := Get(context.Background(), pool, id)
	if err != nil || c.State != want {
		t.Errorf("state = %q, %v; want %q", c.State, err, want)
	}
}

func countPayments(t *testing.T, pool *pgxpool.Pool) (n int) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), `select count(*) from payments`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDeclinedCardCanBeReplaced(t *testing.T) {
	pool, _, c := open(t)
	ctx := context.Background()
	wantState(t, pool, c.ID, Open)
	for _, step := range []struct {
		card   string
		result payments.Status
		want   State
	}{{badCard, payments.Declined, Declined}, {okCard, payments.Unknown, Checking}} {
		got, err := Pay(ctx, pool, c.ID, step.card)
		if err != nil || got.State != Processing {
			t.Fatal(got.State, err)
		}
		settle(t, pool, step.result)
		wantState(t, pool, c.ID, step.want)
	}
	settle(t, pool, payments.Succeeded)
	wantState(t, pool, c.ID, Paid)
	if n := countPayments(t, pool); n != 2 {
		t.Errorf("%d payments, want 2", n)
	}
}

// Twenty taps at once, from tabs with different cards, make one payment.
func TestManyTapsPayOnce(t *testing.T) {
	pool, _, c := open(t)
	if _, err := Pay(context.Background(), pool, c.ID, badCard); err != nil {
		t.Fatal(err)
	}
	settle(t, pool, payments.Declined)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			card := okCard
			if i%2 == 0 {
				card = badCard
			}
			if _, err := Pay(context.Background(), pool, c.ID, card); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := countPayments(t, pool); n != 2 {
		t.Errorf("%d payments, want the declined one and one more", n)
	}
}

// Even code that skips Pay can't make a second live payment.
func TestDatabaseRefusesSecondLivePayment(t *testing.T) {
	pool, n, c := open(t)
	if _, err := Pay(context.Background(), pool, c.ID, okCard); err != nil {
		t.Fatal(err)
	}
	_, _, err := payments.Create(context.Background(), pool, payments.NewPayment{
		MerchantID: n.MerchantID, IdempotencyKey: "sneaky", Amount: 1_000_000, CardNumber: okCard, CheckoutID: c.ID})
	if err == nil {
		t.Error("the database accepted a second payment for one checkout")
	}
}

func TestRefusals(t *testing.T) {
	pool, n, c := open(t)
	ctx := context.Background()
	want := func(name string, got, want error) {
		t.Helper()
		if !errors.Is(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}

	again, created, err := Create(ctx, pool, n)
	if err != nil || created || again.ID != c.ID {
		t.Errorf("same key: got %v %v %v, want the first checkout", again.ID, created, err)
	}
	other := n
	other.Amount++
	_, _, err = Create(ctx, pool, other)
	want("used key, new amount", err, payments.ErrKeyReused)
	other = n
	other.Description = " "
	_, _, err = Create(ctx, pool, other)
	want("empty description", err, ErrDescription)

	_, err = Pay(ctx, pool, "co_nope", okCard)
	want("unknown checkout", err, ErrNotFound)
	_, err = Pay(ctx, pool, c.ID, "4111111111111111")
	want("real-looking card", err, payments.ErrCard)
	wantState(t, pool, c.ID, Open)

	for range maxTries {
		if _, err := Pay(ctx, pool, c.ID, badCard); err != nil {
			t.Fatal(err)
		}
		settle(t, pool, payments.Declined)
	}
	_, err = Pay(ctx, pool, c.ID, okCard)
	want("too many tries", err, ErrTooMany)

	if _, err := pool.Exec(ctx, `update checkouts set expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	wantState(t, pool, c.ID, Expired)
	_, err = Pay(ctx, pool, c.ID, okCard)
	want("expired", err, ErrExpired)
}

func TestRefundsShowOnTheirOwnCheckout(t *testing.T) {
	pool, n, c := open(t)
	ctx := context.Background()
	n.IdempotencyKey = "order-2"
	other, _, err := Create(ctx, pool, n)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{c.ID, other.ID} {
		if _, err := Pay(ctx, pool, id, okCard); err != nil {
			t.Fatal(err)
		}
	}
	settle(t, pool, payments.Succeeded)
	if _, err := pool.Exec(ctx, `
		insert into refunds (payment_id, idempotency_key, amount, status)
		select p.id, r.status, r.amount, r.status from payments p,
			(values ('succeeded', 300000), ('pending', 20000), ('unknown', 1000)) r (status, amount)
		where p.checkout_id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	if c, err = Get(ctx, pool, c.ID); err != nil || c.State != Paid || c.Refunded != 300_000 || c.Refunding != 21_000 {
		t.Errorf("refunded checkout: %+v, %v", c, err)
	}
	if other, err = Get(ctx, pool, other.ID); err != nil || other.Refunded != 0 || other.Refunding != 0 {
		t.Errorf("the other checkout: %+v, %v", other, err)
	}
}
