package merchants

import (
	"context"
	"crypto/rand"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SignIn swaps an API key for a session token that works for 12 hours. The
// browser then never has to keep the API key.
func SignIn(ctx context.Context, pool *pgxpool.Pool, apiKey string) (token string, err error) {
	id, err := ByAPIKey(ctx, pool, apiKey)
	if err != nil {
		return "", err
	}
	token = rand.Text()
	return token, pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `delete from sessions where expires_at < now()`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `insert into sessions (token_hash, merchant_id) values ($1, $2)`, hash(token), id)
		return err
	})
}

// BySession finds the shop that a session token belongs to.
func BySession(ctx context.Context, pool *pgxpool.Pool, token string) (id int64, err error) {
	err = pool.QueryRow(ctx,
		`select merchant_id from sessions where token_hash = $1 and expires_at > now()`, hash(token)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrBadKey
	}
	return id, err
}

// SignOut ends a session straight away.
func SignOut(ctx context.Context, pool *pgxpool.Pool, token string) error {
	_, err := pool.Exec(ctx, `delete from sessions where token_hash = $1`, hash(token))
	return err
}
