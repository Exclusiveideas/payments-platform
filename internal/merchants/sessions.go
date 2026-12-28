package merchants

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SignIn swaps an API key for a session token. The browser then never has to
// keep the API key. The token works for 12 hours, or for as long as the shop
// does if that's a test shop, whose owner may have lost the key by tomorrow.
func SignIn(ctx context.Context, pool *pgxpool.Pool, apiKey string) (token string, until time.Time, err error) {
	id, err := ByAPIKey(ctx, pool, apiKey)
	if err != nil {
		return "", until, err
	}
	token = rand.Text()
	return token, until, pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `delete from sessions where expires_at < now()`); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			insert into sessions (token_hash, merchant_id, expires_at)
			select $1, id, coalesce(expires_at, now() + interval '12 hours') from merchants where id = $2
			returning expires_at`, hash(token), id).Scan(&until)
	})
}

// BySession finds the shop that a session token belongs to.
func BySession(ctx context.Context, pool *pgxpool.Pool, token string) (id int64, err error) {
	err = pool.QueryRow(ctx, `
		select m.id from sessions s join merchants m on m.id = s.merchant_id
		where s.token_hash = $1 and s.expires_at > now() and (m.expires_at is null or m.expires_at > now())`,
		hash(token)).Scan(&id)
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
