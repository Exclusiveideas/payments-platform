package api_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"payments-platform/internal/api"
	"payments-platform/internal/testdb"
)

func TestSession(t *testing.T) {
	pool := testdb.New(t)
	_, key, _ := testdb.Shop(t, pool)
	h := (&api.Server{Pool: pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Pages: http.NotFoundHandler(), PublicURL: "https://pay.example"}).Handler()

	call := func(method, path, body string, cookie *http.Cookie, from string) *http.Response {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if from != "" {
			r.Header.Set("Sec-Fetch-Site", from) // browsers set this themselves
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result()
	}
	want := func(name string, got *http.Response, status int) {
		t.Helper()
		if got.StatusCode != status {
			t.Errorf("%s: status %d, want %d", name, got.StatusCode, status)
		}
	}

	want("no session", call("GET", "/v1/summary", "", nil, ""), http.StatusUnauthorized)
	want("wrong key", call("POST", "/v1/session", `{"api_key": "sk_test_no"}`, nil, ""), http.StatusUnauthorized)
	in := call("POST", "/v1/session", `{"api_key": "`+key+`"}`, nil, "same-origin")
	want("sign in", in, http.StatusNoContent)
	if len(in.Cookies()) != 1 {
		t.Fatalf("got %d cookies, want 1", len(in.Cookies()))
	}
	c := in.Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Value == key {
		t.Errorf("cookie isn't locked down: %v", c)
	}
	want("signed in", call("GET", "/v1/summary", "", c, "same-origin"), http.StatusOK)

	hook := `{"url": "https://evil.example"}`
	want("change from another site", call("PUT", "/v1/webhook", hook, c, "cross-site"), http.StatusForbidden)
	want("change from the dashboard", call("PUT", "/v1/webhook", hook, c, "same-origin"), http.StatusOK)

	want("sign out", call("DELETE", "/v1/session", "", c, "same-origin"), http.StatusNoContent)
	want("signed out", call("GET", "/v1/summary", "", c, "same-origin"), http.StatusUnauthorized)
}
