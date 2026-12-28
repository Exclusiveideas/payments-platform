// Package jobs is a to-do list kept in PostgreSQL.
//
// Because the list lives in the same database as the payments, "save the
// payment" and "add the job" happen in one transaction. Neither can get lost.
package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The kinds of job.
const (
	ChargePayment = "charge_payment" // ask the bank to charge a payment
	NotifyShop    = "notify_shop"    // tell a shop's server what happened
	SendRefund    = "send_refund"    // ask the bank to give money back
)

// Job is one thing to do.
type Job struct {
	ID        int64
	Kind      string
	PaymentID string
	RefundID  string // empty unless the job is about a refund
	// Attempt counts how many times the job has been taken. It also proves who
	// holds the job: once another server takes it, the number moves on.
	Attempt int
}

// Add puts a job on the list, as part of the caller's transaction.
func Add(ctx context.Context, tx pgx.Tx, kind, paymentID string) error {
	_, err := tx.Exec(ctx, `insert into jobs (kind, payment_id) values ($1, $2)`, kind, paymentID)
	return err
}

// AddForRefund is Add, for a job about one of the payment's refunds.
func AddForRefund(ctx context.Context, tx pgx.Tx, kind, paymentID, refundID string) error {
	_, err := tx.Exec(ctx, `insert into jobs (kind, payment_id, refund_id) values ($1, $2, $3)`, kind, paymentID, refundID)
	return err
}

// Take borrows the next job of one kind for a while. If this server dies, the time runs out
// and another server can take the job. ok is false when there is nothing to do.
//
// "skip locked" lets many workers ask at once without waiting for each other.
func Take(ctx context.Context, pool *pgxpool.Pool, kind string, borrowFor time.Duration) (job Job, ok bool, err error) {
	err = pool.QueryRow(ctx, `
		update jobs set run_at = now() + $1, attempts = attempts + 1
		where id = (
			select id from jobs where kind = $2 and run_at <= now()
			order by run_at for update skip locked limit 1
		)
		returning id, kind, payment_id, coalesce(refund_id, ''), attempts`, borrowFor, kind).
		Scan(&job.ID, &job.Kind, &job.PaymentID, &job.RefundID, &job.Attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, false, nil
	}
	return job, err == nil, err
}

// Finish removes a job, as part of the transaction that saves its result.
func Finish(ctx context.Context, tx pgx.Tx, job Job) error {
	_, err := tx.Exec(ctx, `delete from jobs where id = $1`, job.ID)
	return err
}

// Retry puts a job back on the list for later. If another server has taken the
// job since, the attempt number won't match and nothing changes.
func Retry(ctx context.Context, tx pgx.Tx, job Job, wait time.Duration, reason error) error {
	_, err := tx.Exec(ctx,
		`update jobs set run_at = now() + $3, last_error = $4 where id = $1 and attempts = $2`,
		job.ID, job.Attempt, wait, reason.Error())
	return err
}

// Backoff is how long to wait before the next try: 0.5s, 1s, 2s, up to a minute.
func Backoff(attempt int) time.Duration {
	wait := 500 * time.Millisecond
	for i := 1; i < attempt && wait < time.Minute; i++ {
		wait *= 2
	}
	return min(wait, time.Minute)
}
