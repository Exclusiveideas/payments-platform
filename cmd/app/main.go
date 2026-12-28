// Command app runs one app server: the API plus the background workers.
// Run several copies against the same database, and any copy can finish what
// another one started.
//
//	app                          start a server
//	app create-shop "Ada's Shop" add a shop and print its API key
//	app close-shop PAYMENT_LINK  delete the test shop that a payment link belongs to
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/api"
	"payments-platform/internal/bank"
	"payments-platform/internal/checkout"
	"payments-platform/internal/crashlab"
	"payments-platform/internal/db"
	"payments-platform/internal/jobs"
	"payments-platform/internal/ledger"
	"payments-platform/internal/merchants"
	"payments-platform/internal/notify"
	"payments-platform/internal/payments"
	"payments-platform/internal/refunds"
	"payments-platform/internal/testshops"
	"payments-platform/web"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	// ctx is cancelled on Ctrl+C or when the host asks us to stop.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, env("DATABASE_URL", "postgres://postgres:postgres@127.0.0.1:5432/payments"))
	if err != nil {
		return err
	}
	defer pool.Close()

	if len(os.Args) == 3 && os.Args[1] == "create-shop" {
		_, key, err := merchants.Create(ctx, pool, os.Args[2])
		if err != nil {
			return err
		}
		fmt.Println(key)
		return nil
	}
	if len(os.Args) == 3 && os.Args[1] == "close-shop" {
		c, err := checkout.Get(ctx, pool, path.Base(os.Args[2]))
		if err != nil {
			return err
		}
		if err := testshops.Close(ctx, pool, c.MerchantID); err != nil {
			return err
		}
		fmt.Printf("%s is closed, and its links have stopped working\n", c.Shop)
		return nil
	}
	if len(os.Args) > 1 {
		return errors.New(`usage: app, or app create-shop "name", or app close-shop PAYMENT_LINK`)
	}
	return serve(ctx, pool)
}

func serve(ctx context.Context, pool *pgxpool.Pool) error {
	bankTimeout, err := time.ParseDuration(env("BANK_TIMEOUT", "5s"))
	if err != nil {
		return fmt.Errorf("BANK_TIMEOUT: %w", err)
	}
	shopTimeout, err := time.ParseDuration(env("SHOP_TIMEOUT", "10s"))
	if err != nil {
		return fmt.Errorf("SHOP_TIMEOUT: %w", err)
	}
	borrowFor, err := time.ParseDuration(env("JOB_BORROW", "20s"))
	if err != nil {
		return fmt.Errorf("JOB_BORROW: %w", err)
	}
	workers, err := strconv.Atoi(env("WORKERS", "10"))
	if err != nil {
		return fmt.Errorf("WORKERS: %w", err)
	}
	testShopDays, err := strconv.Atoi(env("TEST_SHOP_DAYS", "0"))
	if err != nil {
		return fmt.Errorf("TEST_SHOP_DAYS: %w", err)
	}
	if borrowFor <= max(bankTimeout, shopTimeout) {
		return errors.New("JOB_BORROW must be longer than BANK_TIMEOUT and SHOP_TIMEOUT")
	}

	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	allowLocal := env("ALLOW_LOCAL_URLS", "no") == "yes"

	theBank := bank.NewClient(env("BANK_URL", "http://127.0.0.1:9000"), bankTimeout)
	charger := &payments.Worker{Pool: pool, Log: log, Bank: theBank}
	refunder := &refunds.Worker{Pool: pool, Log: log, Bank: theBank}
	notifier := notify.NewSender(pool, log, shopTimeout, allowLocal)
	// Each kind of job gets its own workers, so a shop with a slow server can
	// hold up notifications but never payments.
	runners := []*jobs.Runner{
		{Kind: jobs.ChargePayment, Do: charger.Do, Pool: pool, Log: log, BorrowFor: borrowFor, IdleWait: 100 * time.Millisecond},
		{Kind: jobs.SendRefund, Do: refunder.Do, Pool: pool, Log: log, BorrowFor: borrowFor, IdleWait: 200 * time.Millisecond},
		{Kind: jobs.NotifyShop, Do: notifier.Do, Pool: pool, Log: log, BorrowFor: borrowFor, IdleWait: 200 * time.Millisecond},
	}
	var demoShop int64
	if key := os.Getenv("DEMO_API_KEY"); key != "" {
		if demoShop, err = merchants.ByAPIKey(ctx, pool, key); err != nil {
			return fmt.Errorf("DEMO_API_KEY: %w", err)
		}
	}
	var crash *crashlab.Show
	var plugs *crashlab.Plugs
	if env("CRASH_PAGE", "no") == "yes" {
		self, err := os.Executable() // the page crashes other copies of this same program
		if err != nil {
			return err
		}
		crash = crashlab.NewShow(self, log)
		defer crash.Close()
		plugs = crashlab.NewPlugs(self, log)
		defer plugs.Close()
	}
	publicURL := strings.TrimRight(env("PUBLIC_URL", "http://localhost:8080"), "/")
	srv := &http.Server{
		Addr: env("ADDR", "127.0.0.1:8080"),
		Handler: (&api.Server{Pool: pool, Log: log, Pages: web.Handler(publicURL), PublicURL: publicURL,
			AllowLocalURLs: allowLocal, Crash: crash, Plugs: plugs, DemoShop: demoShop,
			TestShopDays: testShopDays, BehindProxy: env("BEHIND_PROXY", "no") == "yes"}).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}

	// If the web server can't start, cancel also stops the background work.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var background sync.WaitGroup
	for _, r := range runners {
		background.Go(func() { r.Run(ctx, workers) })
	}
	background.Go(func() {
		every(ctx, time.Second, func() {
			if err := ledger.AddUpBusyAccounts(ctx, pool); err != nil && ctx.Err() == nil {
				log.Error("add up busy accounts", "error", err)
			}
		})
	})
	background.Go(func() {
		every(ctx, 30*time.Second, func() {
			deleted, err := testshops.Clean(ctx, pool)
			if err != nil && ctx.Err() == nil {
				log.Error("delete old test shops", "error", err)
			}
			if deleted > 0 {
				log.Info("deleted old test shops", "shops", deleted)
			}
		})
	})

	failed := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", srv.Addr)
		failed <- srv.ListenAndServe()
	}()

	select {
	case err = <-failed:
	case <-ctx.Done():
		log.Info("stopping: finishing current work")
		stopCtx, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		err = srv.Shutdown(stopCtx)
	}
	cancel()
	background.Wait()
	return err
}

// every calls do again and again, with a pause in between, until ctx is cancelled.
func every(ctx context.Context, pause time.Duration, do func()) {
	tick := time.NewTicker(pause)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			do()
		}
	}
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
