// Package payments takes a payment from "pending" to "succeeded" or "declined".
//
//	pending ──► succeeded
//	   │  └───► declined
//	   ▼
//	unknown ──► succeeded or declined
//
// "unknown" means the bank didn't answer. The customer may have been charged,
// so we never call it failed. We keep asking until the bank gives an answer.
package payments

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/jobs"
	"payments-platform/internal/ledger"
	"payments-platform/internal/testshops"
)

// Status is where a payment has got to.
type Status string

// The four states. Succeeded and Declined are final.
const (
	Pending   Status = "pending"
	Unknown   Status = "unknown"
	Succeeded Status = "succeeded"
	Declined  Status = "declined"
)

// Final reports whether the payment can still change.
func (s Status) Final() bool { return s == Succeeded || s == Declined }

// Smallest and largest payment we accept: ₦100 and ₦10,000,000.
const (
	MinAmount ledger.Kobo = 100_00
	MaxAmount ledger.Kobo = 10_000_000_00
)

// Problems the caller can fix.
var (
	ErrAmount    = errors.New("amount must be between 10000 and 1000000000 kobo")
	ErrCard      = errors.New("only test cards are accepted")
	ErrKey       = errors.New("an idempotency key of 1 to 255 characters is required")
	ErrKeyReused = errors.New("this idempotency key was already used for a different payment")
	ErrNotFound  = errors.New("payment not found")
)

// testCards lists every card number we accept and the name we store for it.
// Real card numbers are refused, and no card number is ever saved.
var testCards = map[string]string{
	"4242424242424242": "test_ok",
	"4000000000000002": "test_declined",
}

// Payment is one customer paying one shop.
type Payment struct {
	ID         string
	MerchantID int64
	Amount     ledger.Kobo
	Card       string
	Status     Status
	CreatedAt  time.Time
	CheckoutID string // empty unless it was paid on our payment page
}

// NewPayment is what a shop sends us.
type NewPayment struct {
	MerchantID     int64
	IdempotencyKey string
	Amount         ledger.Kobo
	CardNumber     string
	CheckoutID     string // empty unless it's paid on our payment page
}

const columns = `id, merchant_id, amount, card, status, created_at, coalesce(checkout_id, '')`

func scan(row pgx.Row) (p Payment, err error) {
	err = row.Scan(&p.ID, &p.MerchantID, &p.Amount, &p.Card, &p.Status, &p.CreatedAt, &p.CheckoutID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return p, err
}

// Create saves a payment and a job to charge it, in one transaction. It doesn't
// call the bank: a worker does that, so a crash here can't lose the payment.
//
// Sending the same key again returns the first payment, with created = false.
func Create(ctx context.Context, pool *pgxpool.Pool, n NewPayment) (p Payment, created bool, err error) {
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		p, created, err = CreateIn(ctx, tx, n)
		return err
	})
	return p, created, err
}

// CreateIn is Create, as part of the caller's transaction.
func CreateIn(ctx context.Context, tx pgx.Tx, n NewPayment) (p Payment, created bool, err error) {
	card, ok := testCards[n.CardNumber]
	switch {
	case n.IdempotencyKey == "" || len(n.IdempotencyKey) > 255:
		return p, false, ErrKey
	case n.Amount < MinAmount || n.Amount > MaxAmount:
		return p, false, ErrAmount
	case !ok:
		return p, false, ErrCard
	}

	p, err = scan(tx.QueryRow(ctx, `
		insert into payments (merchant_id, idempotency_key, amount, card, checkout_id)
		values ($1, $2, $3, $4, nullif($5, ''))
		on conflict (merchant_id, idempotency_key) do nothing
		returning `+columns, n.MerchantID, n.IdempotencyKey, n.Amount, card, n.CheckoutID))
	if err == nil {
		if err := testshops.CheckRoom(ctx, tx, n.MerchantID); err != nil {
			return Payment{}, false, err
		}
		return p, true, jobs.Add(ctx, tx, jobs.ChargePayment, p.ID)
	}
	if !errors.Is(err, ErrNotFound) {
		return Payment{}, false, fmt.Errorf("create payment: %w", err)
	}

	// Nothing was inserted, so this key has been used. Return that payment.
	p, err = scan(tx.QueryRow(ctx,
		`select `+columns+` from payments where merchant_id = $1 and idempotency_key = $2`,
		n.MerchantID, n.IdempotencyKey))
	if err != nil {
		return Payment{}, false, fmt.Errorf("find payment: %w", err)
	}
	if p.Amount != n.Amount || p.Card != card || p.CheckoutID != n.CheckoutID {
		return Payment{}, false, ErrKeyReused
	}
	return p, false, nil
}

// Get returns one of a shop's payments. Another shop's payment is "not found".
func Get(ctx context.Context, pool *pgxpool.Pool, merchantID int64, id string) (Payment, error) {
	return scan(pool.QueryRow(ctx,
		`select `+columns+` from payments where id = $1 and merchant_id = $2`, id, merchantID))
}
