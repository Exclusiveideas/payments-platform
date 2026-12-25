package payments

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/bank"
	"payments-platform/internal/jobs"
	"payments-platform/internal/ledger"
	"payments-platform/internal/merchants"
	"payments-platform/internal/testdb"
)

const okCard, badCard = "4242424242424242", "4000000000000002"

// scriptedBank remembers keys like a real bank, and can lose its replies.
type scriptedBank struct {
	mu          sync.Mutex
	charged     map[string]int64
	loseReplies int // how many of the next replies to lose
}

func (b *scriptedBank) Charge(_ context.Context, key string, r bank.ChargeRequest) (bank.Result, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	result := bank.Approved
	if r.Card == "test_declined" {
		result = bank.Declined
	} else {
		b.charged[key] = r.Amount
	}
	if b.loseReplies > 0 {
		b.loseReplies--
		return "", errors.New("reply lost")
	}
	return result, nil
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
	b := &scriptedBank{charged: map[string]int64{}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := &Worker{Pool: pool, Bank: b, Log: log}
	r := &jobs.Runner{Pool: pool, Log: log, Kind: jobs.ChargePayment, Do: w.Do, BorrowFor: 10 * time.Second}
	return &world{t, pool, b, w, r, shop, account}
}

func (w *world) create(key, card string) Payment {
	w.t.Helper()
	p, _, err := Create(context.Background(), w.pool, NewPayment{MerchantID: w.shop, IdempotencyKey: key, Amount: 1_000_000, CardNumber: card})
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w *world) runOne() {
	w.t.Helper()
	worked, err := w.runner.RunOne(context.Background())
	if err != nil || !worked {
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

func (w *world) want(p Payment, status Status, balance ledger.Kobo, jobsLeft int) {
	w.t.Helper()
	ctx := context.Background()
	got, err := Get(ctx, w.pool, w.shop, p.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	b, err := ledger.Balance(ctx, w.pool, w.account)
	if err != nil {
		w.t.Fatal(err)
	}
	var n int
	if err := w.pool.QueryRow(ctx, `select count(*) from jobs`).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	if got.Status != status || b != balance || n != jobsLeft {
		w.t.Errorf("got %s, shop balance %d, %d jobs; want %s, %d, %d", got.Status, b, n, status, balance, jobsLeft)
	}
}

func TestPaymentSucceeds(t *testing.T) {
	w := setup(t)
	p := w.create("order-1", okCard)
	w.want(p, Pending, 0, 1)
	w.runOne()
	w.want(p, Succeeded, 985_000, 0)
}

func TestShopWithWebhookIsNotified(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	if _, err := merchants.SetWebhook(ctx, w.pool, w.shop, "https://shop.example/hook"); err != nil {
		t.Fatal(err)
	}
	p := w.create("order-1", okCard)
	w.runOne()
	w.want(p, Succeeded, 985_000, 1) // the one job left is the notification
	var kind, body string
	if err := w.pool.QueryRow(ctx, `select j.kind, n.body from jobs j join notifications n using (payment_id)`).Scan(&kind, &body); err != nil {
		t.Fatal(err)
	}
	if kind != jobs.NotifyShop || !strings.Contains(body, p.ID) || !strings.Contains(body, "payment.succeeded") {
		t.Errorf("job %s, body %s", kind, body)
	}
}

func TestDeclinedPaymentMovesNoMoney(t *testing.T) {
	w := setup(t)
	p := w.create("order-1", badCard)
	w.runOne()
	w.want(p, Declined, 0, 0)
}

func TestDoubleTapMakesOnePayment(t *testing.T) {
	w := setup(t)
	var wg sync.WaitGroup
	ids := make([]string, 20)
	made := make([]bool, 20)
	for i := range ids {
		wg.Go(func() {
			p, created, err := Create(context.Background(), w.pool, NewPayment{MerchantID: w.shop, IdempotencyKey: "order-1", Amount: 1_000_000, CardNumber: okCard})
			if err != nil {
				t.Error(err)
			}
			ids[i], made[i] = p.ID, created
		})
	}
	wg.Wait()
	created := 0
	for i := range ids {
		if ids[i] != ids[0] {
			t.Errorf("got two payments: %s and %s", ids[0], ids[i])
		}
		if made[i] {
			created++
		}
	}
	if created != 1 {
		t.Errorf("created %d times, want 1", created)
	}
	w.want(Payment{ID: ids[0]}, Pending, 0, 1)
}

func TestLostReplyIsUnknownThenSettled(t *testing.T) {
	w := setup(t)
	w.bank.loseReplies = 1
	p := w.create("order-1", okCard)
	w.runOne()
	w.want(p, Unknown, 0, 1) // charged at the bank, but we don't know that yet
	w.makeJobsDue()
	w.runOne()
	w.want(p, Succeeded, 985_000, 0)
	if len(w.bank.charged) != 1 {
		t.Errorf("bank charged %d keys, want 1", len(w.bank.charged))
	}
}

// A server charges the card, then dies before saving. Another one takes over.
func TestCrashAfterChargeIsFinishedByAnotherWorker(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	p := w.create("order-1", okCard)
	if _, ok, err := jobs.Take(ctx, w.pool, jobs.ChargePayment, time.Minute); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := w.bank.Charge(ctx, p.ID, bank.ChargeRequest{Amount: int64(p.Amount), Card: p.Card}); err != nil {
		t.Fatal(err)
	}
	// ...the first server dies here.
	w.want(p, Pending, 0, 1)
	w.makeJobsDue()
	w.runOne()
	w.want(p, Succeeded, 985_000, 0)
	if len(w.bank.charged) != 1 {
		t.Errorf("bank charged %d keys, want 1", len(w.bank.charged))
	}
}

// A slow server wakes up after another one has finished its job.
func TestLateWorkerChangesNothing(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	p := w.create("order-1", okCard)
	late, ok, err := jobs.Take(ctx, w.pool, jobs.ChargePayment, time.Minute)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	w.makeJobsDue()
	w.runOne()
	if err := w.worker.saveResult(ctx, late, bank.Approved); err != nil {
		t.Fatal(err)
	}
	if err := w.worker.saveUnknown(ctx, late, errors.New("timeout")); err != nil {
		t.Fatal(err)
	}
	w.want(p, Succeeded, 985_000, 0)
}

func TestBadPaymentsAreRefused(t *testing.T) {
	w := setup(t)
	w.create("used", okCard)
	for name, test := range map[string]struct {
		in   NewPayment
		want error
	}{
		"no key":                     {NewPayment{w.shop, "", 1_000_000, okCard, ""}, ErrKey},
		"too small":                  {NewPayment{w.shop, "k", MinAmount - 1, okCard, ""}, ErrAmount},
		"negative":                   {NewPayment{w.shop, "k", -1_000_000, okCard, ""}, ErrAmount},
		"too large":                  {NewPayment{w.shop, "k", MaxAmount + 1, okCard, ""}, ErrAmount},
		"card not on the test list":  {NewPayment{w.shop, "k", 1_000_000, "4111111111111111", ""}, ErrCard},
		"used key, different amount": {NewPayment{w.shop, "used", 2_000_000, okCard, ""}, ErrKeyReused},
		"used key, different card":   {NewPayment{w.shop, "used", 1_000_000, badCard, ""}, ErrKeyReused},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := Create(context.Background(), w.pool, test.in); !errors.Is(err, test.want) {
				t.Errorf("got %v, want %v", err, test.want)
			}
		})
	}
}

func TestFeeRoundsDown(t *testing.T) {
	for amount, want := range map[ledger.Kobo]ledger.Kobo{1_000_000: 15_000, 10_000: 150, 10_001: 150, 10_066: 150, 10_067: 151} {
		if got := fee(amount); got != want {
			t.Errorf("fee(%d) = %d, want %d", amount, got, want)
		}
	}
}
