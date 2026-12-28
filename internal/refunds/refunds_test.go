package refunds

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/bank"
	"payments-platform/internal/jobs"
	"payments-platform/internal/ledger"
	"payments-platform/internal/merchants"
	"payments-platform/internal/payments"
	"payments-platform/internal/testdb"
)

const okCard, badCard = "4242424242424242", "4000000000000002"

// scriptedBank remembers keys like a real bank, and can lose its replies.
type scriptedBank struct {
	mu          sync.Mutex
	refunded    map[string]int64
	loseReplies int // how many of the next replies to lose
}

func (b *scriptedBank) Charge(_ context.Context, _ string, r bank.ChargeRequest) (bank.Result, error) {
	if r.Card == "test_declined" {
		return bank.Declined, nil
	}
	return bank.Approved, nil
}

func (b *scriptedBank) Refund(_ context.Context, key string, r bank.RefundRequest) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refunded[key] = r.Amount
	if b.loseReplies > 0 {
		b.loseReplies--
		return errors.New("reply lost")
	}
	return nil
}

type world struct {
	t       *testing.T
	pool    *pgxpool.Pool
	bank    *scriptedBank
	worker  *Worker
	runner  *jobs.Runner
	shop    int64
	account ledger.AccountID
}

func setup(t *testing.T) *world {
	pool := testdb.New(t)
	shop, _, account := testdb.Shop(t, pool)
	b := &scriptedBank{refunded: map[string]int64{}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := &Worker{Pool: pool, Bank: b, Log: log}
	r := &jobs.Runner{Pool: pool, Log: log, Kind: jobs.SendRefund, Do: w.Do, BorrowFor: 10 * time.Second}
	return &world{t, pool, b, w, r, shop, account}
}

// pay makes a ₦10,000 payment. finish says whether the bank has answered yet.
func (w *world) pay(key, card string, finish bool) string {
	w.t.Helper()
	ctx := context.Background()
	p, _, err := payments.Create(ctx, w.pool, payments.NewPayment{MerchantID: w.shop, IdempotencyKey: key, Amount: 1_000_000, CardNumber: card})
	if err != nil {
		w.t.Fatal(err)
	}
	if finish {
		charger := &payments.Worker{Pool: w.pool, Bank: w.bank, Log: w.worker.Log}
		r := &jobs.Runner{Pool: w.pool, Kind: jobs.ChargePayment, Do: charger.Do, BorrowFor: 10 * time.Second}
		if worked, err := r.RunOne(ctx); !worked || err != nil {
			w.t.Fatalf("charge: worked=%v err=%v", worked, err)
		}
	}
	return p.ID
}

func (w *world) refund(payment, key string, amount ledger.Kobo) (Refund, bool, error) {
	return Create(context.Background(), w.pool, NewRefund{MerchantID: w.shop, PaymentID: payment, IdempotencyKey: key, Amount: amount})
}

func (w *world) mustRefund(payment, key string, amount ledger.Kobo) Refund {
	w.t.Helper()
	r, _, err := w.refund(payment, key, amount)
	if err != nil {
		w.t.Fatal(err)
	}
	return r
}

func (w *world) runOne() {
	w.t.Helper()
	if worked, err := w.runner.RunOne(context.Background()); err != nil || !worked {
		w.t.Fatalf("RunOne: worked=%v err=%v", worked, err)
	}
}

// makeJobsDue skips the wait, as if the borrowed time had run out.
func (w *world) makeJobsDue() {
	w.t.Helper()
	if _, err := w.pool.Exec(context.Background(), `update jobs set run_at = now()`); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) count(sql string, args ...any) (n int) {
	w.t.Helper()
	if err := w.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *world) want(r Refund, status Status, balance ledger.Kobo, jobsLeft int) {
	w.t.Helper()
	ctx := context.Background()
	got, err := Get(ctx, w.pool, w.shop, r.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	b, err := ledger.Balance(ctx, w.pool, w.account)
	if err != nil {
		w.t.Fatal(err)
	}
	n := w.count(`select count(*) from jobs where kind = 'send_refund'`)
	if got.Status != status || b != balance || n != jobsLeft {
		w.t.Errorf("got %s, shop balance %d, %d jobs; want %s, %d, %d", got.Status, b, n, status, balance, jobsLeft)
	}
}

// ---- Save a refund and its job.

func TestRefundIsSavedWithItsJob(t *testing.T) {
	w := setup(t)
	pay := w.pay("order-1", okCard, true)
	r, created, err := w.refund(pay, "refund-1", 300_000)
	if err != nil {
		t.Fatal(err)
	}
	if !created || r.ID == "" || r.PaymentID != pay || r.Amount != 300_000 {
		t.Errorf("got %+v, created = %v", r, created)
	}
	w.want(r, Pending, 985_000, 1) // nothing has moved yet
}

func TestBadRequestsAreRefused(t *testing.T) {
	w := setup(t)
	pay := w.pay("order-1", okCard, true)
	for name, test := range map[string]struct {
		key    string
		amount ledger.Kobo
		want   error
	}{
		"no key":   {"", 300_000, ErrKey},
		"zero":     {"k", 0, ErrAmount},
		"negative": {"k", -300_000, ErrAmount},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := w.refund(pay, test.key, test.amount); !errors.Is(err, test.want) {
				t.Errorf("got %v, want %v", err, test.want)
			}
		})
	}
}

// ---- Refuse refunds that would be wrong.

func TestOnlyYourOwnPaidPayments(t *testing.T) {
	w := setup(t)
	declined := w.pay("order-1", badCard, true)
	paid := w.pay("order-2", okCard, true)
	unfinished := w.pay("order-3", okCard, false)
	if _, _, err := w.refund(declined, "k", 300_000); !errors.Is(err, ErrNotPaid) {
		t.Errorf("declined payment: got %v, want %v", err, ErrNotPaid)
	}
	if _, _, err := w.refund(unfinished, "k", 300_000); !errors.Is(err, ErrNotPaid) {
		t.Errorf("unfinished payment: got %v, want %v", err, ErrNotPaid)
	}
	r := w.mustRefund(paid, "k", 300_000)
	w.shop, _, _ = testdb.Shop(t, w.pool) // now we are a different shop
	if _, err := Get(context.Background(), w.pool, w.shop, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another shop's refund: got %v, want %v", err, ErrNotFound)
	}
	if _, _, err := w.refund(paid, "k", 300_000); !errors.Is(err, payments.ErrNotFound) {
		t.Errorf("another shop's payment: got %v, want %v", err, payments.ErrNotFound)
	}
}

func TestNeverMoreThanWasPaid(t *testing.T) {
	w := setup(t)
	pay := w.pay("order-1", okCard, true)
	if _, _, err := w.refund(pay, "too-much", 1_000_001); !errors.Is(err, ErrTooMuch) {
		t.Errorf("one kobo too many: got %v, want %v", err, ErrTooMuch)
	}
	w.mustRefund(pay, "first", 600_000)
	if _, _, err := w.refund(pay, "second", 400_001); !errors.Is(err, ErrTooMuch) {
		t.Errorf("two refunds, one kobo too many: got %v, want %v", err, ErrTooMuch)
	}
	w.mustRefund(pay, "third", 400_000) // exactly what is left
}

func TestSameKeyIsOneRefund(t *testing.T) {
	w := setup(t)
	pay := w.pay("order-1", okCard, true)
	first := w.mustRefund(pay, "refund-1", 1_000_000)
	again, created, err := w.refund(pay, "refund-1", 1_000_000)
	if err != nil || created || again.ID != first.ID {
		t.Errorf("same key: got %s, created = %v, err = %v; want %s, false, nil", again.ID, created, err, first.ID)
	}
	if _, _, err := w.refund(pay, "refund-1", 500_000); !errors.Is(err, ErrKeyReused) {
		t.Errorf("same key, new amount: got %v, want %v", err, ErrKeyReused)
	}
}

// Twenty refunds of ₦1,000 each hit a ₦10,000 payment at once. Only ten fit.
func TestManyAtTheSameMoment(t *testing.T) {
	w := setup(t)
	pay := w.pay("order-1", okCard, true)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			if _, _, err := w.refund(pay, fmt.Sprint("refund-", i), 100_000); err != nil && !errors.Is(err, ErrTooMuch) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := w.count(`select coalesce(sum(amount), 0) from refunds`); n != 1_000_000 {
		t.Errorf("refunded %d kobo of a 1000000 kobo payment", n)
	}
}

// ---- Ask the bank, then save the answer.

func TestRefundSucceeds(t *testing.T) {
	w := setup(t)
	pay := w.pay("order-1", okCard, true)
	r := w.mustRefund(pay, "refund-1", 300_000)
	w.runOne()
	w.want(r, Succeeded, 685_000, 0) // 985,000 minus 300,000
	if got := w.bank.refunded[r.ID]; got != 300_000 {
		t.Errorf("bank gave back %d for key %s, want 300000", got, r.ID)
	}
}

func TestShopHearsAboutEachRefund(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	pay := w.pay("order-1", okCard, true)
	if _, err := merchants.SetWebhook(ctx, w.pool, w.shop, "https://shop.example/hook"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"refund-1", "refund-2"} {
		w.mustRefund(pay, key, 300_000)
		w.runOne()
	}
	n := w.count(`select count(*) from jobs j join notifications n using (payment_id, refund_id)
		where j.kind = 'notify_shop' and n.type = 'refund.succeeded' and n.body like '%' || refund_id || '%'`)
	if n != 2 {
		t.Errorf("%d notifications for 2 refunds", n)
	}
}

func TestTwoPartRefundsOfOnePayment(t *testing.T) {
	w := setup(t)
	pay := w.pay("order-1", okCard, true)
	w.mustRefund(pay, "refund-1", 300_000)
	r := w.mustRefund(pay, "refund-2", 200_000)
	w.runOne()
	w.runOne()
	w.want(r, Succeeded, 485_000, 0)
}

// ---- Survive lost replies, crashes and slow workers.

func TestLostReplyIsUnknownThenSettled(t *testing.T) {
	w := setup(t)
	pay := w.pay("order-1", okCard, true)
	r := w.mustRefund(pay, "refund-1", 300_000)
	w.bank.loseReplies = 1
	w.runOne()
	w.want(r, Unknown, 985_000, 1) // the money went back, but we don't know that yet
	w.makeJobsDue()
	w.runOne()
	w.want(r, Succeeded, 685_000, 0)
	if len(w.bank.refunded) != 1 {
		t.Errorf("bank refunded %d keys, want 1", len(w.bank.refunded))
	}
}

// A server asks the bank, then dies before saving. Another one takes over.
func TestCrashMidRefund(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	pay := w.pay("order-1", okCard, true)
	r := w.mustRefund(pay, "refund-1", 300_000)
	if _, ok, err := jobs.Take(ctx, w.pool, jobs.SendRefund, time.Minute); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := w.bank.Refund(ctx, r.ID, bank.RefundRequest{Charge: pay, Amount: 300_000}); err != nil {
		t.Fatal(err)
	}
	// ...the first server dies here.
	w.want(r, Pending, 985_000, 1)
	w.makeJobsDue()
	w.runOne()
	w.want(r, Succeeded, 685_000, 0)
	if len(w.bank.refunded) != 1 {
		t.Errorf("bank refunded %d keys, want 1", len(w.bank.refunded))
	}
}

// slowBank answers only after the other worker has finished the whole job.
type slowBank struct {
	*scriptedBank
	meanwhile func()
	err       error
}

func (b slowBank) Refund(context.Context, string, bank.RefundRequest) error {
	b.meanwhile()
	return b.err
}

// A slow server hears back after another one has finished its job.
func TestLateWorkerChangesNothing(t *testing.T) {
	for name, answer := range map[string]error{"bank said yes": nil, "bank timed out": errors.New("timeout")} {
		t.Run(name, func(t *testing.T) {
			w := setup(t)
			ctx := context.Background()
			pay := w.pay("order-1", okCard, true)
			r := w.mustRefund(pay, "refund-1", 300_000)
			job, ok, err := jobs.Take(ctx, w.pool, jobs.SendRefund, time.Minute)
			if !ok || err != nil {
				t.Fatal(ok, err)
			}
			late := &Worker{Pool: w.pool, Log: w.worker.Log, Bank: slowBank{w.bank, func() { w.makeJobsDue(); w.runOne() }, answer}}
			if err := late.Do(ctx, job); err != nil {
				t.Fatal(err)
			}
			w.want(r, Succeeded, 685_000, 0)
		})
	}
}
