// Package refunds gives a customer back some or all of a payment.
//
//	pending ──► succeeded
//	   │           ▲
//	   ▼           │
//	unknown ───────┘
//
// "unknown" means the bank didn't answer. The money may have gone back already,
// so we ask again with the same key until the bank gives an answer.
package refunds

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/jobs"
	"payments-platform/internal/ledger"
	"payments-platform/internal/payments"
	"payments-platform/internal/testshops"
)

// Status is where a refund has got to.
type Status string

// The three states. Only Succeeded is final.
const (
	Pending   Status = "pending"
	Unknown   Status = "unknown"
	Succeeded Status = "succeeded"
)

// Problems the caller can fix. A payment that doesn't exist, or belongs to
// another shop, is payments.ErrNotFound.
var (
	ErrAmount    = errors.New("amount must be more than zero")
	ErrKey       = errors.New("an idempotency key of 1 to 255 characters is required")
	ErrKeyReused = errors.New("this idempotency key was already used for a different refund")
	ErrNotPaid   = errors.New("only a payment that succeeded can be refunded")
	ErrNotFound  = errors.New("refund not found")
	ErrTooMuch   = errors.New("that is more than what is left of the payment")
)

// Refund is money going back to one customer.
type Refund struct {
	ID        string
	PaymentID string
	Amount    ledger.Kobo
	Status    Status
	CreatedAt time.Time
}

// NewRefund is what a shop sends us.
type NewRefund struct {
	MerchantID     int64
	PaymentID      string
	IdempotencyKey string
	Amount         ledger.Kobo
}

const columns = `r.id, r.payment_id, r.amount, r.status, r.created_at`

func scan(row pgx.Row) (r Refund, err error) {
	err = row.Scan(&r.ID, &r.PaymentID, &r.Amount, &r.Status, &r.CreatedAt)
	return r, err
}

// Create saves a refund and a job to send it, in one transaction. It doesn't
// call the bank: a worker does that.
//
// Sending the same key again returns the first refund, with created = false.
func Create(ctx context.Context, pool *pgxpool.Pool, n NewRefund) (r Refund, created bool, err error) {
	switch {
	case n.IdempotencyKey == "" || len(n.IdempotencyKey) > 255:
		return r, false, ErrKey
	case n.Amount <= 0:
		return r, false, ErrAmount
	}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		paid, status, err := lockPayment(ctx, tx, n.MerchantID, n.PaymentID)
		if err != nil {
			return err
		}
		if status != payments.Succeeded {
			return ErrNotPaid
		}

		r, err = scan(tx.QueryRow(ctx,
			`select `+columns+` from refunds r where payment_id = $1 and idempotency_key = $2`,
			n.PaymentID, n.IdempotencyKey))
		if err == nil {
			if r.Amount != n.Amount {
				return ErrKeyReused
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		refunded, err := alreadyRefunded(ctx, tx, n.PaymentID)
		if err != nil {
			return err
		}
		if refunded+n.Amount > paid {
			return ErrTooMuch
		}

		r, err = scan(tx.QueryRow(ctx,
			`insert into refunds as r (payment_id, idempotency_key, amount) values ($1, $2, $3) returning `+columns,
			n.PaymentID, n.IdempotencyKey, n.Amount))
		if err != nil {
			return err
		}
		if err := testshops.CheckRoom(ctx, tx, n.MerchantID); err != nil {
			return err
		}
		created = true
		return jobs.AddForRefund(ctx, tx, jobs.SendRefund, r.PaymentID, r.ID)
	})
	if err != nil {
		return Refund{}, false, err
	}
	return r, created, nil
}

// lockPayment finds a shop's payment and locks its row, so that only one refund
// of it can be created at a time.
func lockPayment(ctx context.Context, tx pgx.Tx, merchantID int64, id string) (amount ledger.Kobo, status payments.Status, err error) {
	err = tx.QueryRow(ctx,
		`select amount, status from payments where id = $1 and merchant_id = $2 for update`,
		id, merchantID).Scan(&amount, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		err = payments.ErrNotFound
	}
	return amount, status, err
}

// alreadyRefunded adds up every refund of a payment, finished or not.
func alreadyRefunded(ctx context.Context, tx pgx.Tx, paymentID string) (total ledger.Kobo, err error) {
	err = tx.QueryRow(ctx,
		`select coalesce(sum(amount), 0)::bigint from refunds where payment_id = $1`, paymentID).Scan(&total)
	return total, err
}

// Get returns one of a shop's refunds. Another shop's refund is "not found".
func Get(ctx context.Context, pool *pgxpool.Pool, merchantID int64, id string) (Refund, error) {
	r, err := scan(pool.QueryRow(ctx, `select `+columns+`
		from refunds r join payments p on p.id = r.payment_id
		where r.id = $1 and p.merchant_id = $2`, id, merchantID))
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return r, err
}
