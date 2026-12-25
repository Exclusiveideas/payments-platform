// Package testdb gives each test its own empty database.
package testdb

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"crypto/rand"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/db"
	"payments-platform/internal/ledger"
	"payments-platform/internal/merchants"
)

// New creates a database with our tables and drops it when the test ends.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run database tests (see README)")
	}
	ctx := context.Background()
	name := "test_" + strings.ToLower(rand.Text())

	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "create database "+name); err != nil {
		t.Fatal(err)
	}
	cfg := admin.Config()
	pool, err := db.Open(ctx, fmt.Sprintf("postgres://%s:%s@%s:%d/%s", cfg.User, cfg.Password, cfg.Host, cfg.Port, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		if _, err := admin.Exec(ctx, "drop database "+name); err != nil {
			t.Error(err)
		}
		_ = admin.Close(ctx)
	})
	return pool
}

// Shop adds a shop and returns its id, API key and account.
func Shop(t *testing.T, pool *pgxpool.Pool) (id int64, key string, account ledger.AccountID) {
	t.Helper()
	ctx := context.Background()
	id, key, err := merchants.Create(ctx, pool, "Ada's Shop")
	if err != nil {
		t.Fatal(err)
	}
	account, err = ledger.ShopAccount(ctx, pool, id, ledger.ShopWaiting)
	if err != nil {
		t.Fatal(err)
	}
	return id, key, account
}
