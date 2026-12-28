// Package merchants manages the shops that take payments through us.
package merchants

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/ledger"
)

// ErrBadKey means no shop has this API key.
var ErrBadKey = errors.New("unknown API key")

// Create adds a shop and opens its account in the books. The API key is
// returned once and can't be read back, because we only store its hash.
func Create(ctx context.Context, pool *pgxpool.Pool, name string) (id int64, apiKey string, err error) {
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		id, apiKey, err = CreateIn(ctx, tx, name, nil)
		return err
	})
	return id, apiKey, err
}

// CreateIn is Create, as part of the caller's transaction. A shop with an
// expiresAt stops working then. Without one, it stays forever.
func CreateIn(ctx context.Context, tx pgx.Tx, name string, expiresAt *time.Time) (id int64, apiKey string, err error) {
	apiKey = "sk_test_" + rand.Text()
	if err := tx.QueryRow(ctx,
		`insert into merchants (name, api_key_hash, expires_at) values ($1, $2, $3) returning id`,
		name, hash(apiKey), expiresAt).Scan(&id); err != nil {
		return 0, "", err
	}
	_, err = tx.Exec(ctx, `insert into accounts (merchant_id, kind) values ($1, $2)`, id, ledger.ShopWaiting)
	return id, apiKey, err
}

// ByAPIKey finds the shop that owns an API key.
func ByAPIKey(ctx context.Context, pool *pgxpool.Pool, apiKey string) (id int64, err error) {
	err = pool.QueryRow(ctx,
		`select id from merchants where api_key_hash = $1 and (expires_at is null or expires_at > now())`, hash(apiKey)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrBadKey
	}
	return id, err
}

// SetWebhook saves where to send a shop's notifications and makes a new signing
// secret for it. Unlike an API key, the secret itself is stored, because we need
// it to sign every message.
func SetWebhook(ctx context.Context, pool *pgxpool.Pool, id int64, url string) (secret []byte, err error) {
	secret = make([]byte, 32)
	_, _ = rand.Read(secret) // never fails: Go stops the program if it can't get random bytes
	_, err = pool.Exec(ctx,
		`update merchants set webhook_url = $2, webhook_secret = $3 where id = $1`, id, url, secret)
	return secret, err
}

// A plain SHA-256 is enough here. Slow password hashes protect short, guessable
// passwords, and these keys are 130 random bits.
func hash(apiKey string) []byte {
	sum := sha256.Sum256([]byte(apiKey))
	return sum[:]
}
