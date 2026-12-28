// Package api is the web API that shops use.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/checkout"
	"payments-platform/internal/crashlab"
	"payments-platform/internal/ledger"
	"payments-platform/internal/merchants"
	"payments-platform/internal/notify"
	"payments-platform/internal/payments"
	"payments-platform/internal/refunds"
	"payments-platform/internal/testshops"
)

// Server answers API requests.
type Server struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
	// Pages serves the payment page.
	Pages http.Handler
	// PublicURL is this server's own address, used to make payment page links.
	PublicURL string
	// AllowLocalURLs lets shops use http and private addresses. It's for trying
	// things out on your own computer, and must stay off in public.
	AllowLocalURLs bool
	// Crash runs the "crash it" page. Without it, there is no such page.
	Crash *crashlab.Show
	// Plugs lets visitors crash a payment of their own on the home page. It
	// comes with Crash.
	Plugs *crashlab.Plugs
	// DemoShop is the shop that visitors can buy from on the home page, or 0.
	DemoShop int64
	// TestShopDays is how long a visitor's own shop lasts. With 0, visitors
	// can't open one.
	TestShopDays int
	// BehindProxy means every request comes through our own proxy, which puts
	// the visitor's address in X-Forwarded-For. Without a proxy, visitors could
	// write anything there, so it must stay off.
	BehindProxy bool

	opened perNetwork // test shops opened today
}

// Handler returns all the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /v1/payments", s.withShop(s.createPayment))
	mux.HandleFunc("GET /v1/payments", s.withShop(s.listPayments))
	mux.HandleFunc("GET /v1/payments/{id}/detail", s.withShop(s.getPaymentDetail))
	mux.HandleFunc("GET /v1/summary", s.withShop(s.getSummary))
	mux.HandleFunc("POST /v1/session", s.signIn)
	mux.HandleFunc("DELETE /v1/session", s.signOut)
	mux.HandleFunc("GET /v1/payments/{id}", s.withShop(s.getPayment))
	mux.HandleFunc("POST /v1/payments/{id}/refunds", s.withShop(s.createRefund))
	mux.HandleFunc("GET /v1/refunds/{id}", s.withShop(s.getRefund))
	mux.HandleFunc("GET /v1/balance", s.withShop(s.getBalance))
	mux.HandleFunc("PUT /v1/webhook", s.withShop(s.setWebhook))
	mux.HandleFunc("POST /v1/checkouts", s.withShop(s.createCheckout))
	// The payment page uses these two. A shopper has no API key: knowing the
	// checkout's id is enough to see it and pay it.
	mux.HandleFunc("GET /public/checkouts/{id}", s.getCheckout)
	mux.HandleFunc("POST /public/checkouts/{id}/pay", s.payCheckout)
	mux.HandleFunc("GET /public/site", s.site)
	if s.DemoShop != 0 {
		mux.HandleFunc("POST /public/demo", s.openDemo)
	}
	if s.TestShopDays > 0 {
		mux.HandleFunc("POST /public/shops", s.openShop)
		mux.Handle("GET /open", s.Pages)
	}
	mux.HandleFunc("DELETE /v1/shop", s.withShop(s.closeShop))
	mux.Handle("GET /{$}", s.Pages)
	mux.Handle("GET /pay/{id}", s.Pages)
	mux.Handle("GET /dashboard", s.Pages)
	mux.Handle("GET /how", s.Pages)
	mux.Handle("GET /icon.svg", s.Pages)
	mux.Handle("GET /share.png", s.Pages)
	mux.Handle("GET /assets/", s.Pages)
	if s.Crash != nil {
		mux.Handle("GET /crash", s.Pages)
		mux.HandleFunc("GET /public/crash", s.crashState)
		mux.HandleFunc("POST /public/crash/run", s.startCrashRun)
		mux.HandleFunc("POST /public/crash/{what}", s.crashSomething)
	}
	if s.Plugs != nil {
		mux.HandleFunc("POST /public/plug", s.openPlug)
		mux.HandleFunc("GET /public/plug/{id}", s.plugState)
		mux.HandleFunc("POST /public/plug/{id}/pull", s.pullPlug)
	}
	// Browsers send cookies along with requests that other sites start. This
	// refuses any such request that could change something.
	return http.NewCrossOriginProtection().Handler(mux)
}

type shopHandler func(w http.ResponseWriter, r *http.Request, merchantID int64)

// withShop works out which shop is calling and passes it on. A shop's server
// sends its API key. The dashboard sends the cookie it got from signing in.
// Visitors to the demo shop may look at everything and change nothing.
func (s *Server) withShop(next shopHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := int64(0), merchants.ErrBadKey
		if key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			id, err = merchants.ByAPIKey(r.Context(), s.Pool, key)
		} else if s.isVisitor(r) {
			id, err = s.DemoShop, nil
			if r.Method != http.MethodGet {
				err = errOnlyLooking
			}
		} else if c, noCookie := r.Cookie(sessionCookie); noCookie == nil {
			id, err = merchants.BySession(r.Context(), s.Pool, c.Value)
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		next(w, r, id)
	}
}

type paymentJSON struct {
	ID        string          `json:"id"`
	Amount    ledger.Kobo     `json:"amount"` // in kobo
	Status    payments.Status `json:"status"`
	CreatedAt time.Time       `json:"created_at"`
}

func toJSON(p payments.Payment) paymentJSON {
	return paymentJSON{ID: p.ID, Amount: p.Amount, Status: p.Status, CreatedAt: p.CreatedAt}
}

func (s *Server) createPayment(w http.ResponseWriter, r *http.Request, merchantID int64) {
	var body struct {
		Amount     ledger.Kobo `json:"amount"`
		CardNumber string      `json:"card_number"`
	}
	if !s.read(w, r, &body, "amount and card_number") {
		return
	}
	p, created, err := payments.Create(r.Context(), s.Pool, payments.NewPayment{
		MerchantID:     merchantID,
		IdempotencyKey: r.Header.Get("Idempotency-Key"),
		Amount:         body.Amount,
		CardNumber:     withoutSpaces(body.CardNumber),
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, okOrCreated(created), toJSON(p))
}

func (s *Server) getPayment(w http.ResponseWriter, r *http.Request, merchantID int64) {
	p, err := payments.Get(r.Context(), s.Pool, merchantID, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, http.StatusOK, toJSON(p))
}

func (s *Server) getBalance(w http.ResponseWriter, r *http.Request, merchantID int64) {
	account, err := ledger.ShopAccount(r.Context(), s.Pool, merchantID, ledger.ShopWaiting)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	waiting, err := ledger.Balance(r.Context(), s.Pool, account)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, http.StatusOK, map[string]ledger.Kobo{"waiting": waiting})
}

func (s *Server) setWebhook(w http.ResponseWriter, r *http.Request, merchantID int64) {
	var body struct {
		URL string `json:"url"`
	}
	if !s.read(w, r, &body, "url") {
		return
	}
	if err := notify.CheckURL(body.URL, s.AllowLocalURLs); err != nil {
		s.fail(w, r, err)
		return
	}
	secret, err := merchants.SetWebhook(r.Context(), s.Pool, merchantID, body.URL)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, http.StatusOK, map[string]string{"url": body.URL, "secret": notify.SecretText(secret)})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	if err := s.Pool.Ping(ctx); err != nil {
		s.send(w, http.StatusServiceUnavailable, errorJSON{"database unavailable"})
		return
	}
	s.send(w, http.StatusOK, map[string]string{"status": "ok"})
}

// read decodes a JSON body. If it can't, it answers the request and returns false.
func (s *Server) read(w http.ResponseWriter, r *http.Request, body any, fields string) bool {
	in := json.NewDecoder(http.MaxBytesReader(w, r.Body, 10_000))
	in.DisallowUnknownFields()
	if err := in.Decode(body); err != nil {
		// Don't repeat the decoder's message: it could quote a card number.
		s.send(w, http.StatusBadRequest, errorJSON{"the body must be JSON with " + fields})
		return false
	}
	return true
}

func okOrCreated(created bool) int {
	if created {
		return http.StatusCreated
	}
	return http.StatusOK
}

func withoutSpaces(cardNumber string) string { return strings.ReplaceAll(cardNumber, " ", "") }

type errorJSON struct {
	Error string `json:"error"`
}

// userErrors are safe to show, with the HTTP status for each.
var userErrors = map[error]int{
	merchants.ErrBadKey:   http.StatusUnauthorized,
	payments.ErrNotFound:  http.StatusNotFound,
	payments.ErrKey:       http.StatusBadRequest,
	payments.ErrAmount:    http.StatusUnprocessableEntity,
	payments.ErrCard:      http.StatusUnprocessableEntity,
	payments.ErrKeyReused: http.StatusUnprocessableEntity,
	notify.ErrURL:         http.StatusUnprocessableEntity,

	refunds.ErrNotFound:  http.StatusNotFound,
	refunds.ErrKey:       http.StatusBadRequest,
	refunds.ErrAmount:    http.StatusUnprocessableEntity,
	refunds.ErrKeyReused: http.StatusUnprocessableEntity,
	refunds.ErrTooMuch:   http.StatusUnprocessableEntity,
	refunds.ErrNotPaid:   http.StatusConflict, // it may still succeed

	crashlab.ErrNotNow:      http.StatusConflict,
	crashlab.ErrAlreadyDown: http.StatusConflict,
	crashlab.ErrPlugsBusy:   http.StatusTooManyRequests,
	crashlab.ErrNoPlug:      http.StatusNotFound,

	errDemoBusy:    http.StatusTooManyRequests,
	errOnlyLooking: http.StatusForbidden,

	testshops.ErrName:        http.StatusUnprocessableEntity,
	testshops.ErrRealName:    http.StatusUnprocessableEntity,
	testshops.ErrFull:        http.StatusTooManyRequests,
	testshops.ErrAllTaken:    http.StatusTooManyRequests,
	testshops.ErrNotTestShop: http.StatusForbidden,
	errEnoughShops:           http.StatusTooManyRequests,

	checkout.ErrNotFound:    http.StatusNotFound,
	checkout.ErrExpired:     http.StatusGone,
	checkout.ErrTooMany:     http.StatusTooManyRequests,
	checkout.ErrDescription: http.StatusUnprocessableEntity,
}

// fail sends an error. Anything unexpected is logged, and the caller only learns
// that something went wrong. Retrying is safe because of the idempotency key.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	for known, status := range userErrors {
		if errors.Is(err, known) {
			s.send(w, status, errorJSON{known.Error()})
			return
		}
	}
	s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	s.send(w, http.StatusServiceUnavailable, errorJSON{"something went wrong, please try again"})
}

func (s *Server) send(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the caller hung up: nothing to do
}
