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
