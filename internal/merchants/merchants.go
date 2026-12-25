// Package merchants manages the shops that take payments through us.
package merchants

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/ledger"
)

// ErrBadKey means no shop has this API key.
var ErrBadKey = errors.New("unknown API key")

// Create adds a shop and opens its account in the books. The API key is
// returned once and can't be read back, because we only store its hash.
func Create(ctx context.Context, pool *pgxpool.Pool, name string) (id int64, apiKey string, err error) {
	apiKey = "sk_test_" + rand.Text()
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`insert into merchants (name, api_key_hash) values ($1, $2) returning id`,
			name, hash(apiKey)).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`insert into accounts (merchant_id, kind) values ($1, $2)`, id, ledger.ShopWaiting)
		return err
	})
	return id, apiKey, err
}

// ByAPIKey finds the shop that owns an API key.
func ByAPIKey(ctx context.Context, pool *pgxpool.Pool, apiKey string) (id int64, err error) {
	err = pool.QueryRow(ctx, `select id from merchants where api_key_hash = $1`, hash(apiKey)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrBadKey
	}
	return id, err
}

// A plain SHA-256 is enough here. Slow password hashes protect short, guessable
// passwords, and these keys are 130 random bits.
func hash(apiKey string) []byte {
	sum := sha256.Sum256([]byte(apiKey))
	return sum[:]
}
