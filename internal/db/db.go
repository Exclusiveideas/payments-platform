// Package db connects to PostgreSQL and sets up the tables.
package db

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The SQL files are packed inside the program, so there is only one file to deploy.
//
//go:embed migrations/*.sql
var migrations embed.FS

// migrationLock is any number that nothing else in this database uses as a lock.
const migrationLock = 72_410_001

// Open connects to the database and brings its tables up to date.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return pool, nil
}

// migrate runs each SQL file once, in name order. It all happens in one
// transaction, and the lock makes sure only one server does it at a time.
func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	files, err := fs.Glob(migrations, "migrations/*.sql") // already sorted
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock($1)`, migrationLock); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `create table if not exists schema_migrations (name text primary key)`); err != nil {
			return err
		}
		for _, name := range files {
			tag, err := tx.Exec(ctx, `insert into schema_migrations values ($1) on conflict do nothing`, name)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue // this file has run before
			}
			sql, err := migrations.ReadFile(name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		return nil
	})
}
