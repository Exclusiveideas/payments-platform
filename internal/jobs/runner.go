package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Runner takes one kind of job off the list and does it, over and over.
type Runner struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
	Kind string
	// Do does one job. It must finish the job or put it back itself. If it
	// returns an error, the job comes back once its borrowed time runs out.
	Do func(ctx context.Context, job Job) error
	// BorrowFor is how long a worker may hold a job before others can take it.
	// Keep it longer than any outside call, to avoid doing the job twice.
	BorrowFor time.Duration
	// IdleWait is how long to pause when the list is empty.
	IdleWait time.Duration
}

// Run starts n workers and returns once ctx is cancelled and they have stopped.
func (r *Runner) Run(ctx context.Context, n int) {
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() { r.loop(ctx) })
	}
	wg.Wait()
}

func (r *Runner) loop(ctx context.Context) {
	for ctx.Err() == nil {
		// WithoutCancel lets a job that has started finish during a shutdown.
		worked, err := r.RunOne(context.WithoutCancel(ctx))
		if err != nil {
			r.Log.Error("job failed", "kind", r.Kind, "error", err)
		}
		if !worked || err != nil {
			select {
			case <-ctx.Done():
			case <-time.After(r.IdleWait):
			}
		}
	}
}

// RunOne does one job. worked is false when the list was empty.
func (r *Runner) RunOne(ctx context.Context) (worked bool, err error) {
	// If the database hangs, give up and let another worker have the job.
	ctx, cancel := context.WithTimeout(ctx, r.BorrowFor)
	defer cancel()

	job, ok, err := Take(ctx, r.Pool, r.Kind, r.BorrowFor)
	if err != nil {
		return false, fmt.Errorf("take job: %w", err)
	}
	if !ok {
		return false, nil
	}
	if err := r.Do(ctx, job); err != nil {
		return true, fmt.Errorf("payment %s: %w", job.PaymentID, err)
	}
	return true, nil
}
