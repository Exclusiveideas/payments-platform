package jobs_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"payments-platform/internal/jobs"
	"payments-platform/internal/payments"
	"payments-platform/internal/testdb"
)

// Without "for update skip locked", workers that ask at the same moment get the
// same job. One worker at a time would never show it, so this uses ten.
func TestWorkersNeverTakeTheSameJob(t *testing.T) {
	ctx, pool := context.Background(), testdb.New(t)
	shop, _, _ := testdb.Shop(t, pool)
	const total = 100
	for i := range total {
		p := payments.NewPayment{MerchantID: shop, IdempotencyKey: fmt.Sprint("order-", i), Amount: 1_000_000, CardNumber: "4242424242424242"}
		if _, _, err := payments.Create(ctx, pool, p); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex // guards taken
	taken := map[string]int{}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			for {
				job, ok, err := jobs.Take(ctx, pool, jobs.ChargePayment, time.Minute)
				if err != nil {
					t.Error(err)
				}
				if !ok {
					return
				}
				mu.Lock()
				taken[job.PaymentID]++
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if len(taken) != total {
		t.Errorf("%d payments were taken, want %d", len(taken), total)
	}
	for id, n := range taken {
		if n != 1 {
			t.Errorf("payment %s was taken %d times, want 1", id, n)
		}
	}
}
