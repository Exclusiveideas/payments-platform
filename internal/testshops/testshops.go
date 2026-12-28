// Package testshops lets visitors open a shop of their own, and deletes it a
// few days later.
//
// Strangers use these shops, so each one has limits, and there can only be so
// many at a time.
package testshops

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/merchants"
)

// The limits. They keep one small server healthy, whatever visitors do.
const (
	MaxOpen     = 200 // test shops open at the same time
	MaxPayments = 200 // payments one test shop can take
	MaxLinks    = 200 // payment links one test shop can make
	MaxRefunds  = 200 // refunds one test shop can give
)

// Problems the caller can fix.
var (
	ErrAllTaken    = errors.New("every test shop is taken right now, please come back tomorrow")
	ErrFull        = errors.New("this test shop has reached its limit of 200 payments, 200 links and 200 refunds")
	ErrNotTestShop = errors.New("only test shops can be deleted here")
)

// openLock makes shops open one at a time, so that two can't both take the last
// place. The number means nothing. It only has to be ours.
const openLock = 72_410_002

// Shop is a test shop that has just opened.
type Shop struct {
	Name      string
	APIKey    string // shown once: we only store its hash
	ExpiresAt time.Time
}

// Open creates a shop that gets deleted once lasts is over.
func Open(ctx context.Context, pool *pgxpool.Pool, name string, lasts time.Duration) (s Shop, err error) {
	if s.Name, err = checkName(name); err != nil {
		return s, err
	}
	s.ExpiresAt = time.Now().Add(lasts)
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock($1)`, openLock); err != nil {
			return err
		}
		var open int
		if err := tx.QueryRow(ctx, `select count(*) from merchants where expires_at > now()`).Scan(&open); err != nil {
			return err
		}
		if open >= MaxOpen {
			return ErrAllTaken
		}
		_, s.APIKey, err = merchants.CreateIn(ctx, tx, s.Name, &s.ExpiresAt)
		return err
	})
	return s, err
}

// querier is anything that can run a query: a pool or a transaction.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// CheckRoom returns ErrFull if a test shop has gone over its limits. Call it
// after adding a payment, a link or a refund, in the same transaction, so that the error
// undoes it. Other shops have no limits.
func CheckRoom(ctx context.Context, q querier, shopID int64) error {
	var full bool
	err := q.QueryRow(ctx, `
		select case when expires_at is null then false else
			(select count(*) from payments where merchant_id = $1) > $2 or
			(select count(*) from checkouts where merchant_id = $1) > $3 or
			(select count(*) from refunds r join payments p on p.id = r.payment_id where p.merchant_id = $1) > $4
		end from merchants where id = $1`, shopID, MaxPayments, MaxLinks, MaxRefunds).Scan(&full)
	if err == nil && full {
		return ErrFull
	}
	return err
}

// Close ends a test shop now instead of later. Its key and its links stop
// working at once, and Clean deletes the rest.
func Close(ctx context.Context, pool *pgxpool.Pool, shopID int64) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`update merchants set expires_at = least(expires_at, now()) where id = $1 and expires_at is not null`, shopID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotTestShop
		}
		_, err = tx.Exec(ctx, `update checkouts set expires_at = least(expires_at, now()) where merchant_id = $1`, shopID)
		return err
	})
}

// Clean deletes the shops whose time is up, and returns how many.
func Clean(ctx context.Context, pool *pgxpool.Pool) (deleted int, err error) {
	for {
		found, err := cleanOne(ctx, pool)
		if err != nil || !found {
			return deleted, err
		}
		deleted++
	}
}

// cleanOne deletes everything about one shop except the money. The books can
// only be added to, so its successful payments and their refunds stay, as amounts
// without a name.
// That way our books still match the bank's records to the last kobo.
//
// Two kinds of shop have to wait for a later round: one with a payment or a refund
// that the bank hasn't answered yet, because the money may have moved, and one that
// closed under a minute ago, because its last requests may still be running.
func cleanOne(ctx context.Context, pool *pgxpool.Pool) (found bool, err error) {
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var id int64
		err := tx.QueryRow(ctx, `
			select id from merchants m
			where expires_at < now() - interval '1 minute' and deleted_at is null and not exists (
				select from payments where merchant_id = m.id and status in ('pending', 'unknown'))
			and not exists (
				select from refunds r join payments p on p.id = r.payment_id
				where p.merchant_id = m.id and r.status <> 'succeeded')
			order by expires_at for update skip locked limit 1`).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		for _, sql := range []string{
			`delete from jobs where payment_id in (select id from payments where merchant_id = $1)`,
			`delete from notifications where payment_id in (select id from payments where merchant_id = $1)`,
			`delete from payments where merchant_id = $1 and status = 'declined'`, // no money moved
			`update payments set checkout_id = null, idempotency_key = id where merchant_id = $1`,
			`update refunds set idempotency_key = id
				where payment_id in (select id from payments where merchant_id = $1)`,
			`delete from checkouts where merchant_id = $1`,
			`delete from sessions where merchant_id = $1`,
			`update merchants set name = 'Deleted test shop', api_key_hash = null,
				webhook_url = null, webhook_secret = null, deleted_at = now() where id = $1`,
		} {
			if _, err := tx.Exec(ctx, sql, id); err != nil {
				return err
			}
		}
		return nil
	})
	return found, err
}
