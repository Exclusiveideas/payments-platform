package api_test

import (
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

func TestAPI(t *testing.T) {
	pool := testdb.New(t)
	_, ada, _ := testdb.Shop(t, pool)
	_, other, _ := testdb.Shop(t, pool)
	h := (&api.Server{Pool: pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Pages: http.NotFoundHandler(), PublicURL: "https://pay.example"}).Handler()

	call := func(method, path, apiKey, idemKey, body string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+apiKey)
		r.Header.Set("Idempotency-Key", idemKey)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: %v in %q", method, path, err, w.Body)
		}
		return w.Code, out
	}
	want := func(name string, got, want int) {
		t.Helper()
		if got != want {
			t.Errorf("%s: status %d, want %d", name, got, want)
		}
	}

	good := `{"amount": 1000000, "card_number": "4242 4242 4242 4242"}`
	code, first := call("POST", "/v1/payments", ada, "order-1", good)
	want("create", code, http.StatusCreated)
	code, again := call("POST", "/v1/payments", ada, "order-1", good)
	want("create again", code, http.StatusOK)
	if first["id"] != again["id"] {
		t.Errorf("same key made two payments: %v and %v", first["id"], again["id"])
	}
	code, theirs := call("POST", "/v1/payments", other, "order-1", good)
	want("another shop, same key", code, http.StatusCreated)
	if theirs["id"] == first["id"] {
		t.Error("two shops share a payment")
	}

	path := "/v1/payments/" + first["id"].(string)
	code, _ = call("GET", path, ada, "", "")
	want("read own payment", code, http.StatusOK)
	code, _ = call("GET", path, other, "", "")
	want("read another shop's payment", code, http.StatusNotFound)
	code, _ = call("GET", path, "sk_test_wrong", "", "")
	want("wrong API key", code, http.StatusUnauthorized)
	code, _ = call("POST", "/v1/payments", ada, "", good)
	want("no idempotency key", code, http.StatusBadRequest)
	code, _ = call("POST", "/v1/payments", ada, "x", `{"amount": 10.5}`)
	want("fraction of a kobo", code, http.StatusBadRequest)
	code, _ = call("GET", "/v1/balance", ada, "", "")
	want("balance", code, http.StatusOK)

	code, hook := call("PUT", "/v1/webhook", ada, "", `{"url": "https://shop.example/hook"}`)
	want("set webhook", code, http.StatusOK)
	if secret, _ := hook["secret"].(string); !strings.HasPrefix(secret, "whsec_") {
		t.Errorf("webhook secret = %q", secret)
	}
	code, _ = call("PUT", "/v1/webhook", ada, "", `{"url": "http://127.0.0.1:5432"}`)
	want("private webhook", code, http.StatusUnprocessableEntity)

	order := `{"amount": 1000000, "description": "Red shoes", "return_url": "https://shop.example"}`
	code, co := call("POST", "/v1/checkouts", ada, "order-2", order)
	want("open checkout", code, http.StatusCreated)
	if url, _ := co["url"].(string); url != "https://pay.example/pay/"+co["id"].(string) {
		t.Errorf("checkout url = %q", url)
	}
	public := "/public/checkouts/" + co["id"].(string)
	code, paid := call("POST", public+"/pay", "", "", `{"card_number": "4242 4242 4242 4242"}`)
	want("pay checkout", code, http.StatusOK)
	if paid["state"] != "processing" {
		t.Errorf("state = %v, want processing", paid["state"])
	}
	code, _ = call("GET", "/public/checkouts/co_guess", "", "", "")
	want("guessed checkout", code, http.StatusNotFound)
	code, _ = call("POST", "/v1/checkouts", ada, "order-3", `{"amount": 1000000, "description": "x", "return_url": "javascript:alert(1)"}`)
	want("script as return address", code, http.StatusUnprocessableEntity)

	code, _ = call("POST", path+"/refunds", ada, "refund-1", `{"amount": 500000}`)
	want("refund a payment that isn't finished", code, http.StatusConflict)
	if _, err := pool.Exec(t.Context(), `update payments set status = 'succeeded' where id = $1`, first["id"]); err != nil {
		t.Fatal(err)
	}
	code, refund := call("POST", path+"/refunds", ada, "refund-1", `{"amount": 500000}`)
	want("refund", code, http.StatusCreated)
	code, _ = call("POST", path+"/refunds", ada, "refund-1", `{"amount": 500000}`)
	want("same refund again", code, http.StatusOK)
	code, _ = call("POST", path+"/refunds", ada, "refund-2", `{"amount": 500001}`)
	want("refund too much", code, http.StatusUnprocessableEntity)
	code, _ = call("POST", path+"/refunds", other, "refund-1", `{"amount": 500000}`)
	want("refund another shop's payment", code, http.StatusNotFound)
	code, detail := call("GET", path+"/detail", ada, "", "")
	want("details", code, http.StatusOK)
	if link, ok := detail["receipt_url"]; ok {
		t.Errorf("a payment from code has the receipt %v, want none", link)
	}
	var paidID string
	if err := pool.QueryRow(t.Context(), `select id from payments where checkout_id = $1`, co["id"]).Scan(&paidID); err != nil {
		t.Fatal(err)
	}
	if _, detail = call("GET", "/v1/payments/"+paidID+"/detail", ada, "", ""); detail["receipt_url"] != co["url"] {
		t.Errorf("receipt = %v, want %v", detail["receipt_url"], co["url"])
	}
	code, _ = call("GET", "/v1/refunds/"+refund["id"].(string), ada, "", "")
	want("read own refund", code, http.StatusOK)
	code, _ = call("GET", "/v1/refunds/"+refund["id"].(string), other, "", "")
	want("read another shop's refund", code, http.StatusNotFound)

	// A refused card number must not come back in the reply.
	code, out := call("POST", "/v1/payments", ada, "y", `{"amount": 1000000, "card_number": "4111111111111111"}`)
	want("real-looking card", code, http.StatusUnprocessableEntity)
	if strings.Contains(out["error"].(string), "4111") {
		t.Error("the error repeats the card number")
	}
}
