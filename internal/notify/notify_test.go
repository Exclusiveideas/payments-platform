package notify

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/jobs"
	"payments-platform/internal/merchants"
	"payments-platform/internal/testdb"
)

// This example comes from the Standard Webhooks project's own tests, so passing
// it means their libraries will accept our signatures.
func TestSignatureMatchesTheStandard(t *testing.T) {
	secret, err := base64.StdEncoding.DecodeString("MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw")
	if err != nil {
		t.Fatal(err)
	}
	got := Sign(secret, "msg_p5jXN8AQM9LWM0D4loKWxJek", "1614265330", `{"test": 2432232314}`)
	if want := "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

type got struct{ id, sentAt, signature, body string }

func setup(t *testing.T, answer http.HandlerFunc) (pool *pgxpool.Pool, runner *jobs.Runner, secret []byte) {
	t.Helper()
	ctx := context.Background()
	pool = testdb.New(t)
	shop, _, _ := testdb.Shop(t, pool)
	srv := httptest.NewServer(answer)
	t.Cleanup(srv.Close)
	secret, err := merchants.SetWebhook(ctx, pool, shop, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var payment string
	if err := pool.QueryRow(ctx, `insert into payments (merchant_id, idempotency_key, amount, card)
		values ($1, 'a', 1000000, 'test_ok') returning id`, shop).Scan(&payment); err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return Queue(ctx, tx, shop, Event{PaymentID: payment, Type: "payment.succeeded", Amount: 1_000_000})
	}); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return pool, &jobs.Runner{Pool: pool, Log: log, Kind: jobs.NotifyShop,
		Do: NewSender(pool, log, time.Second, true).Do, BorrowFor: 10 * time.Second}, secret
}

func count(t *testing.T, pool *pgxpool.Pool, sql string) (n int) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestResendIsIdenticalAndSigned(t *testing.T) {
	var seen []got
	pool, runner, secret := setup(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, got{r.Header.Get("webhook-id"), r.Header.Get("webhook-timestamp"), r.Header.Get("webhook-signature"), string(body)})
		if len(seen) == 1 {
			w.WriteHeader(http.StatusInternalServerError) // the shop is having a bad day
		}
	})
	for range 2 {
		if worked, err := runner.RunOne(context.Background()); !worked || err != nil {
			t.Fatal(worked, err)
		}
		if _, err := pool.Exec(context.Background(), `update jobs set run_at = now()`); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 2 || seen[0].id != seen[1].id || seen[0].body != seen[1].body {
		t.Fatalf("want the same message twice, got %+v", seen)
	}
	for _, m := range seen {
		if m.signature != Sign(secret, m.id, m.sentAt, m.body) {
			t.Error("bad signature")
		}
	}
	if !strings.Contains(seen[0].body, `"type":"payment.succeeded"`) {
		t.Errorf("unexpected body %s", seen[0].body)
	}
	if n := count(t, pool, `select count(*) from notifications where delivered_at is not null`); n != 1 {
		t.Errorf("%d delivered, want 1", n)
	}
	if n := count(t, pool, `select count(*) from jobs`); n != 0 {
		t.Errorf("%d jobs left, want 0", n)
	}
}

func TestGivesUpEarlyOnATestShop(t *testing.T) {
	tries := 0
	pool, runner, _ := setup(t, func(w http.ResponseWriter, _ *http.Request) {
		tries++
		w.WriteHeader(http.StatusTeapot)
	})
	if _, err := pool.Exec(context.Background(), `update merchants set expires_at = now() + interval '1 day'`); err != nil {
		t.Fatal(err)
	}
	for range testShopTries + 1 { // the last round finds nothing to do
		if _, err := runner.RunOne(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(context.Background(), `update jobs set run_at = now()`); err != nil {
			t.Fatal(err)
		}
	}
	if tries != testShopTries {
		t.Errorf("%d tries, want %d", tries, testShopTries)
	}
	if n := count(t, pool, `select count(*) from notifications where gave_up_at is not null`); n != 1 {
		t.Errorf("gave up on %d, want 1", n)
	}
}

func TestGivesUpAfterTheLastTry(t *testing.T) {
	tries := 0
	pool, runner, _ := setup(t, func(w http.ResponseWriter, _ *http.Request) {
		tries++
		http.Redirect(w, &http.Request{}, "http://example.com/", http.StatusFound) // not a yes
	})
	for range len(waits) + 1 {
		if worked, err := runner.RunOne(context.Background()); !worked || err != nil {
			t.Fatal(worked, err)
		}
		if _, err := pool.Exec(context.Background(), `update jobs set run_at = now()`); err != nil {
			t.Fatal(err)
		}
	}
	if tries != len(waits)+1 {
		t.Errorf("%d tries, want %d", tries, len(waits)+1)
	}
	if n := count(t, pool, `select count(*) from notifications where gave_up_at is not null`); n != 1 {
		t.Errorf("gave up on %d, want 1", n)
	}
	if n := count(t, pool, `select count(*) from jobs`); n != 0 {
		t.Errorf("%d jobs left, want 0", n)
	}
}

func TestPrivateAddressesAreRefused(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()
	// "localhost" shows that the check looks at the address behind the name.
	url := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	resp, err := newClient(time.Second, false).Get(url)
	if err == nil {
		resp.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "not a public address") || called {
		t.Errorf("err = %v, called = %v; want a refusal before connecting", err, called)
	}

	for ip, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true,
		"127.0.0.1": false, "10.1.2.3": false, "192.168.1.1": false, "172.16.0.1": false,
		"169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false,
		"::1": false, "::ffff:127.0.0.1": false, "fd00::1": false, "fe80::1": false, "64:ff9b::7f00:1": false,
	} {
		if public(netip.MustParseAddr(ip)) != want {
			t.Errorf("public(%s) = %v, want %v", ip, !want, want)
		}
	}
}

func TestCheckURL(t *testing.T) {
	for url, want := range map[string]bool{
		"https://shop.example/hook": true, "http://shop.example/hook": false, "ftp://shop.example": false,
		"https://": false, "https://user:pass@shop.example": false, "not a url": false, "": false,
	} {
		if ok := CheckURL(url, false) == nil; ok != want {
			t.Errorf("CheckURL(%q) ok = %v, want %v", url, ok, want)
		}
	}
	if CheckURL("http://127.0.0.1:3000", true) != nil {
		t.Error("local address refused while allowed")
	}
}
