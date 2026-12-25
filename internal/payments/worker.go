package payments

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/bank"
	"payments-platform/internal/jobs"
	"payments-platform/internal/ledger"
)

// Our fee is 1.5%, written as 15 per 1,000 to stay in whole numbers.
const feePerThousand = 15

// fee rounds down, so the odd kobo goes to the shop.
func fee(amount ledger.Kobo) ledger.Kobo { return amount * feePerThousand / 1000 }

// Worker takes jobs off the to-do list and charges payments.
type Worker struct {
	Pool *pgxpool.Pool
	Bank bank.Bank
	Log  *slog.Logger
	// BorrowFor is how long a worker may hold a job before others can take it.
	// Keep it longer than the bank timeout, to avoid asking the bank twice.
	BorrowFor time.Duration
	// IdleWait is how long to pause when the list is empty.
	IdleWait time.Duration
}

// Run starts n workers and returns once ctx is cancelled and they have stopped.
func (w *Worker) Run(ctx context.Context, n int) {
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() { w.loop(ctx) })
	}
	wg.Wait()
}

func (w *Worker) loop(ctx context.Context) {
	for ctx.Err() == nil {
		// WithoutCancel lets a job that has started finish during a shutdown.
		worked, err := w.RunOne(context.WithoutCancel(ctx))
		if err != nil {
			// Nothing to clean up: the job comes back when its time runs out.
			w.Log.Error("job failed", "error", err)
		}
		if !worked || err != nil {
			select {
			case <-ctx.Done():
			case <-time.After(w.IdleWait):
			}
		}
	}
}

// RunOne does one job. worked is false when the list was empty.
func (w *Worker) RunOne(ctx context.Context) (worked bool, err error) {
	// If the database hangs, give up and let another worker have the job.
	ctx, cancel := context.WithTimeout(ctx, w.BorrowFor)
	defer cancel()

	job, ok, err := jobs.Take(ctx, w.Pool, w.BorrowFor)
	if err != nil {
		return false, fmt.Errorf("take job: %w", err)
	}
	if !ok {
		return false, nil
	}
	switch job.Kind {
	case jobs.ChargePayment:
		err = w.charge(ctx, job)
	default:
		err = fmt.Errorf("no code for job kind %q", job.Kind)
	}
	if err != nil {
		return true, fmt.Errorf("payment %s: %w", job.PaymentID, err)
	}
	return true, nil
}

// charge is the heart of the system. The order of the steps is what matters:
//
//  1. The payment is already saved, so there is a record to come back to.
//  2. Ask the bank, with no transaction open. The bank can be slow, and an open
//     transaction would hold a database connection the whole time.
//  3. Save the answer, the books and the finished job in one transaction.
//
// A crash between 2 and 3 is the dangerous case: the customer has been charged
// and we don't know it. Another worker then repeats step 2 with the same key.
// The bank recognises the key, repeats its first answer, and moves no money.
func (w *Worker) charge(ctx context.Context, job jobs.Job) error {
	p, err := scan(w.Pool.QueryRow(ctx, `select `+columns+` from payments where id = $1`, job.PaymentID))
	if err != nil {
		return err
	}
	// The payment's id is the key, so every retry sends the same one.
	result, err := w.Bank.Charge(ctx, p.ID, bank.ChargeRequest{Amount: int64(p.Amount), Card: p.Card})
	if err != nil {
		return w.saveUnknown(ctx, job, err)
	}
	return w.saveResult(ctx, job, result)
}

func (w *Worker) saveResult(ctx context.Context, job jobs.Job, result bank.Result) error {
	return pgx.BeginFunc(ctx, w.Pool, func(tx pgx.Tx) error {
		// "for update" locks the row. If two workers get here with the same
		// payment, the second waits, then sees that the first has finished.
		p, err := scan(tx.QueryRow(ctx,
			`select `+columns+` from payments where id = $1 for update`, job.PaymentID))
		if err != nil {
			return err
		}
		if p.Status.Final() {
			return jobs.Finish(ctx, tx, job)
		}

		status := Declined
		if result == bank.Approved {
			status = Succeeded
			if err := recordPayment(ctx, tx, p); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx,
			`update payments set status = $2, updated_at = now() where id = $1`, p.ID, status); err != nil {
			return err
		}
		return jobs.Finish(ctx, tx, job)
	})
}

func recordPayment(ctx context.Context, tx pgx.Tx, p Payment) error {
	shop, err := ledger.ShopAccount(ctx, tx, p.MerchantID, ledger.ShopWaiting)
	if err != nil {
		return err
	}
	ourFee := fee(p.Amount)
	return ledger.Record(ctx, tx, ledger.Transfer{
		PaymentID: p.ID,
		Kind:      "payment",
		Entries: []ledger.Entry{
			{Account: ledger.BankOwesUs, Amount: -p.Amount},
			{Account: shop, Amount: p.Amount - ourFee},
			{Account: ledger.OurFees, Amount: ourFee},
		},
	})
}

func (w *Worker) saveUnknown(ctx context.Context, job jobs.Job, reason error) error {
	w.Log.Warn("bank result unknown, will ask again",
		"payment", job.PaymentID, "attempt", job.Attempt, "reason", reason)
	return pgx.BeginFunc(ctx, w.Pool, func(tx pgx.Tx) error {
		// Only a pending payment becomes unknown. Another worker may have
		// finished it in the meantime, and a final answer must stay final.
		if _, err := tx.Exec(ctx,
			`update payments set status = 'unknown', updated_at = now() where id = $1 and status = 'pending'`,
			job.PaymentID); err != nil {
			return err
		}
		return jobs.Retry(ctx, tx, job, jobs.Backoff(job.Attempt), reason)
	})
}
