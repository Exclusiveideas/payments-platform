package refunds

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/bank"
	"payments-platform/internal/jobs"
	"payments-platform/internal/ledger"
	"payments-platform/internal/notify"
)

// Bank is the one thing we need from a bank here. bank.Client fits, and so does
// the pretend one in the tests.
type Bank interface {
	Refund(ctx context.Context, key string, req bank.RefundRequest) error
}

// Worker sends refunds to the bank.
type Worker struct {
	Pool *pgxpool.Pool
	Bank Bank
	Log  *slog.Logger
}

// Do is the jobs.Runner function for jobs.SendRefund.
func (w *Worker) Do(ctx context.Context, job jobs.Job) error {
	r, err := scan(w.Pool.QueryRow(ctx, `select `+columns+` from refunds r where id = $1`, job.RefundID))
	if err != nil {
		return err
	}
	// The refund's id is the key, so every retry sends the same one.
	if err := w.Bank.Refund(ctx, r.ID, bank.RefundRequest{Charge: r.PaymentID, Amount: int64(r.Amount)}); err != nil {
		return w.saveUnknown(ctx, job, err)
	}
	return w.saveSucceeded(ctx, job)
}

// saveSucceeded saves the books, the status, the shop's notification and the
// finished job together.
func (w *Worker) saveSucceeded(ctx context.Context, job jobs.Job) error {
	return pgx.BeginFunc(ctx, w.Pool, func(tx pgx.Tx) error {
		r, err := scan(tx.QueryRow(ctx, `select `+columns+` from refunds r where id = $1 for update`, job.RefundID))
		if err != nil {
			return err
		}
		if r.Status == Succeeded {
			return jobs.Finish(ctx, tx, job)
		}
		var shop int64
		if err := tx.QueryRow(ctx, `select merchant_id from payments where id = $1`, r.PaymentID).Scan(&shop); err != nil {
			return err
		}
		if err := recordRefund(ctx, tx, shop, r); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`update refunds set status = 'succeeded', updated_at = now() where id = $1`, r.ID); err != nil {
			return err
		}
		if err := notify.Queue(ctx, tx, shop, notify.Event{
			PaymentID: r.PaymentID, RefundID: r.ID, Type: "refund.succeeded", Amount: r.Amount,
		}); err != nil {
			return err
		}
		return jobs.Finish(ctx, tx, job)
	})
}

// recordRefund writes the refund in the books. The shop pays all of it, and we
// keep our fee from the payment.
func recordRefund(ctx context.Context, tx pgx.Tx, merchantID int64, r Refund) error {
	shop, err := ledger.ShopAccount(ctx, tx, merchantID, ledger.ShopWaiting)
	if err != nil {
		return err
	}
	return ledger.Record(ctx, tx, ledger.Transfer{
		PaymentID: r.PaymentID,
		RefundID:  r.ID,
		Kind:      "refund",
		Entries: []ledger.Entry{
			{Account: ledger.BankOwesUs, Amount: r.Amount},
			{Account: shop, Amount: -r.Amount},
		},
	})
}

// saveUnknown notes that the bank didn't answer and puts the job back.
func (w *Worker) saveUnknown(ctx context.Context, job jobs.Job, reason error) error {
	w.Log.Warn("refund result unknown, will ask again",
		"refund", job.RefundID, "attempt", job.Attempt, "reason", reason)
	return pgx.BeginFunc(ctx, w.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`update refunds set status = 'unknown', updated_at = now() where id = $1 and status = 'pending'`,
			job.RefundID); err != nil {
			return err
		}
		return jobs.Retry(ctx, tx, job, jobs.Backoff(job.Attempt), reason)
	})
}
