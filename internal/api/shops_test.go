package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"payments-platform/internal/testdb"
)

func TestOpenShop(t *testing.T) {
	pool := testdb.New(t)
	server := func(days int) http.Handler {
		return (&Server{Pool: pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Pages: http.NotFoundHandler(),
			PublicURL: "https://pay.example", TestShopDays: days, BehindProxy: true}).Handler()
	}
	h := server(3)
	call := func(h http.Handler, method, path, body, from string, cookie *http.Cookie) *http.Response {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Forwarded-For", from)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result()
	}
	const shop = `{"name": "Tola's Cakes"}`

	if got := call(server(0), "POST", "/public/shops", shop, "203.0.113.1", nil).StatusCode; got != http.StatusNotFound {
		t.Errorf("switched off: status %d, want 404", got)
	}
	opened := call(h, "POST", "/public/shops", shop, "203.0.113.1", nil)
	if opened.StatusCode != http.StatusCreated || len(opened.Cookies()) != 1 {
		t.Fatalf("status %d, %d cookies", opened.StatusCode, len(opened.Cookies()))
	}
	c := opened.Cookies()[0]
	if days := time.Duration(c.MaxAge) * time.Second / (24 * time.Hour); !c.HttpOnly || days < 2 {
		t.Errorf("cookie: %v", c)
	}
	var summary struct {
		Shop      string
		ExpiresAt *time.Time `json:"expires_at"`
		ReadOnly  bool       `json:"read_only"`
	}
	if err := json.NewDecoder(call(h, "GET", "/v1/summary", "", "", c).Body).Decode(&summary); err != nil {
		t.Fatal(err)
	}
	if summary.Shop != "Tola's Cakes" || summary.ExpiresAt == nil || summary.ReadOnly {
		t.Errorf("summary: %+v", summary)
	}

	// A refused name doesn't use up a turn, and an address the visitor made up
	// doesn't give them a new one.
	call(h, "POST", "/public/shops", `{"name": "PayPal"}`, "203.0.113.1", nil)
	for i := 2; i <= shopsPerNetwork+1; i++ {
		want := http.StatusCreated
		if i > shopsPerNetwork {
			want = http.StatusTooManyRequests
		}
		if got := call(h, "POST", "/public/shops", shop, "198.51.100.7, 203.0.113.1", nil).StatusCode; got != want {
			t.Errorf("shop %d: status %d, want %d", i, got, want)
		}
	}
	if got := call(h, "POST", "/public/shops", shop, "203.0.113.2", nil).StatusCode; got != http.StatusCreated {
		t.Errorf("another network: status %d, want 201", got)
	}

	if got := call(h, "DELETE", "/v1/shop", "", "", c).StatusCode; got != http.StatusNoContent {
		t.Errorf("close: status %d, want 204", got)
	}
	if got := call(h, "GET", "/v1/summary", "", "", c).StatusCode; got != http.StatusUnauthorized {
		t.Errorf("after closing: status %d, want 401", got)
	}
}

func TestNetwork(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil) // comes from 192.0.2.1
	r.Header.Set("X-Forwarded-For", "2001:db8:1:2::3")
	if got := (&Server{}).network(r); got != "192.0.2.1/32" {
		t.Errorf("without a proxy: %s", got)
	}
	if got := (&Server{BehindProxy: true}).network(r); got != "2001:db8:1::/48" {
		t.Errorf("behind a proxy: %s", got)
	}
}
