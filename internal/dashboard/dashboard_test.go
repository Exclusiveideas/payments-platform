package dashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"payments-platform/internal/bank"
	"payments-platform/internal/jobs"
	"payments-platform/internal/merchants"
	"payments-platform/internal/payments"
	"payments-platform/internal/refunds"
	"payments-platform/internal/testdb"
)

// honestBank approves everything except the declined test card.
type honestBank struct{}

func (honestBank) Charge(_ context.Context, _ string, r bank.ChargeRequest) (bank.Result, error) {
	if r.Card == "test_declined" {
		return bank.Declined, nil
	}
	return bank.Approved, nil
}

func (honestBank) Refund(context.Context, string, bank.RefundRequest) error { return nil }

func TestDashboard(t *testing.T) {
	ctx := context.Background()
	pool := testdb.New(t)
	ada, _, _ := testdb.Shop(t, pool)
	other, _, _ := testdb.Shop(t, pool)
	if _, err := merchants.SetWebhook(ctx, pool, ada, "https://shop.example/hook"); err != nil {
		t.Fatal(err)
	}
	pay := func(shop int64, key, card string) payments.Payment {
		t.Helper()
		p, _, err := payments.Create(ctx, pool, payments.NewPayment{MerchantID: shop, IdempotencyKey: key, Amount: 1_000_000, CardNumber: card})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// 60 payments for Ada: every tenth declined, and the last one still waiting.
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := &jobs.Runner{Pool: pool, Log: log, Kind: jobs.ChargePayment, BorrowFor: 10 * time.Second,
		Do: (&payments.Worker{Pool: pool, Bank: honestBank{}, Log: log}).Do}
	var first, last payments.Payment
	for i := range 60 {
		card := "4242424242424242"
		if i%10 == 9 && i != 59 {
			card = "4000000000000002"
		}
		last = pay(ada, fmt.Sprint(i), card)
		if i == 0 {
			first = last
		}
		if i < 59 {
			if _, err := r.RunOne(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	theirs := pay(other, "x", "4242424242424242")

	s, err := GetSummary(ctx, pool, ada)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Summary{Shop: "Ada's Shop", Waiting: 54 * 985_000, Taken: 54 * 1_000_000, Succeeded: 54, Declined: 5, Open: 1}); s != want {
		t.Errorf("summary = %+v, want %+v", s, want)
	}

	// Walk the pages. A new payment halfway through must not disturb them.
	seen := map[string]bool{}
	before, sizes := "", []int{}
	for {
		page, err := List(ctx, pool, ada, "", before)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range page {
			if seen[p.ID] {
				t.Errorf("payment %s listed twice", p.ID)
			}
			seen[p.ID] = true
		}
		if sizes = append(sizes, len(page)); len(page) < PageSize {
			break
		}
		before = page[len(page)-1].ID
		pay(ada, "late "+before, "4242424242424242")
	}
	if len(seen) != 60 || seen[theirs.ID] || !seen[first.ID] || !seen[last.ID] {
		t.Errorf("saw %d payments in pages of %v, want Ada's 60", len(seen), sizes)
	}
	declined, err := List(ctx, pool, ada, payments.Declined, "")
	if err != nil || len(declined) != 5 {
		t.Errorf("%d declined, %v; want 5", len(declined), err)
	}

	d, err := Get(ctx, pool, ada, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != payments.Succeeded || len(d.Entries) != 3 || len(d.Notifications) != 1 || d.Notifications[0].NextTryAt == nil {
		t.Errorf("detail = %+v", d)
	}

	// A refund shows up next to the payment, and leaves the payment's own lines alone.
	if _, _, err := refunds.Create(ctx, pool, refunds.NewRefund{MerchantID: ada, PaymentID: first.ID, IdempotencyKey: "r", Amount: 400_000}); err != nil {
		t.Fatal(err)
	}
	if d, err = Get(ctx, pool, ada, first.ID); err != nil || d.Refunded != 0 || d.Refunding != 400_000 {
		t.Errorf("before the bank answers: %+v, %v", d.Payment, err)
	}
	rr := &jobs.Runner{Pool: pool, Log: log, Kind: jobs.SendRefund, BorrowFor: 10 * time.Second,
		Do: (&refunds.Worker{Pool: pool, Bank: honestBank{}, Log: log}).Do}
	if worked, err := rr.RunOne(ctx); !worked || err != nil {
		t.Fatal(worked, err)
	}
	d, err = Get(ctx, pool, ada, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Refunded != 400_000 || d.Refunding != 0 || len(d.Refunds) != 1 || d.Refunds[0].Status != refunds.Succeeded || len(d.Entries) != 3 || len(d.Notifications) != 2 {
		t.Errorf("detail after a refund = %+v", d)
	}
	if _, err := Get(ctx, pool, ada, theirs.ID); !errors.Is(err, payments.ErrNotFound) {
		t.Errorf("another shop's payment: got %v, want ErrNotFound", err)
	}
}
