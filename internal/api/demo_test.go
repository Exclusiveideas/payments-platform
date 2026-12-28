package api_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"payments-platform/internal/api"
	"payments-platform/internal/testdb"
)

func TestDemo(t *testing.T) {
	pool := testdb.New(t)
	shop, _, _ := testdb.Shop(t, pool)
	open := func(demoShop int64) *httptest.ResponseRecorder {
		h := (&api.Server{Pool: pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			Pages: http.NotFoundHandler(), PublicURL: "https://pay.example", DemoShop: demoShop}).Handler()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/public/demo", nil))
		return w
	}
	if w := open(0); w.Code != http.StatusNotFound {
		t.Errorf("demo switched off: status %d, want 404", w.Code)
	}
	w := open(shop)
	var body struct{ URL string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusCreated || !strings.HasPrefix(body.URL, "https://pay.example/pay/") {
		t.Errorf("demo: status %d, body %s", w.Code, w.Body)
	}
	// Fill the rest of the day's orders.
	if _, err := pool.Exec(context.Background(), `
		insert into checkouts (merchant_id, idempotency_key, amount, description, return_url)
		select $1, 'fill ' || n, 100000, 'x', 'https://pay.example/' from generate_series(1, 999) n`, shop); err != nil {
		t.Fatal(err)
	}
	if w := open(shop); w.Code != http.StatusTooManyRequests {
		t.Errorf("after 1000 orders: status %d, want 429", w.Code)
	}
}

func TestLookAround(t *testing.T) {
	pool := testdb.New(t)
	shop, _, _ := testdb.Shop(t, pool)
	_, ownKey, _ := testdb.Shop(t, pool)
	server := func(demoShop int64) func(method, path, body, key string) *http.Response {
		h := (&api.Server{Pool: pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			Pages: http.NotFoundHandler(), PublicURL: "https://pay.example", DemoShop: demoShop}).Handler()
		return func(method, path, body, key string) *http.Response {
			r := httptest.NewRequest(method, path, strings.NewReader(body))
			r.Header.Set("Idempotency-Key", "one")
			r.Header.Set("Look-Around", "yes")
			if key != "" {
				r.Header.Set("Authorization", "Bearer "+key)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			return w.Result()
		}
	}
	on, off := server(shop), server(0)

	var summary struct {
		ReadOnly bool `json:"read_only"`
	}
	if err := json.NewDecoder(on("GET", "/v1/summary", "", "").Body).Decode(&summary); err != nil || !summary.ReadOnly {
		t.Errorf("summary: read_only is %v, error %v", summary.ReadOnly, err)
	}

	// The receipt's address lets anyone open that customer's payment page.
	var paid string
	if err := pool.QueryRow(t.Context(), `
		with c as (insert into checkouts (merchant_id, idempotency_key, amount, description, return_url)
			values ($1, 'c', 100000, 'x', 'https://pay.example/') returning id)
		insert into payments (merchant_id, idempotency_key, amount, card, checkout_id)
		select $1, 'p', 100000, 'test_ok', id from c returning id`, shop).Scan(&paid); err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(on("GET", "/v1/payments/"+paid+"/detail", "", "").Body)
	if err != nil || !strings.Contains(string(body), paid) || strings.Contains(string(body), "receipt_url") {
		t.Errorf("visitor's view of a payment: %s, %v", body, err)
	}

	pay := `{"amount": 100000, "card_number": "4242 4242 4242 4242"}`
	link := `{"amount": 100000, "description": "x", "return_url": "https://shop.example"}`
	for _, try := range []struct {
		call                    func(method, path, body, key string) *http.Response
		method, path, body, key string
		want                    int
	}{
		{on, "GET", "/v1/payments", "", "", http.StatusOK},
		{on, "GET", "/v1/balance", "", "", http.StatusOK},
		{on, "POST", "/v1/payments", pay, "", http.StatusForbidden},
		{on, "POST", "/v1/checkouts", link, "", http.StatusForbidden},
		{on, "PUT", "/v1/webhook", `{"url": "https://evil.example"}`, "", http.StatusForbidden},
		{on, "POST", "/v1/payments/pay_x/refunds", `{"amount": 100}`, "", http.StatusForbidden},
		{on, "DELETE", "/v1/shop", "", "", http.StatusForbidden},
		{on, "POST", "/v1/payments", pay, ownKey, http.StatusCreated}, // a key always wins
		{on, "DELETE", "/v1/shop", "", ownKey, http.StatusForbidden},  // not a test shop
		{off, "GET", "/v1/summary", "", "", http.StatusUnauthorized},
	} {
		if got := try.call(try.method, try.path, try.body, try.key).StatusCode; got != try.want {
			t.Errorf("%s %s: status %d, want %d", try.method, try.path, got, try.want)
		}
	}
}
