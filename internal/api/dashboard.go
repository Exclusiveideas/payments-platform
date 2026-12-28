package api

import (
	"net/http"
	"strings"
	"time"

	"payments-platform/internal/dashboard"
	"payments-platform/internal/merchants"
	"payments-platform/internal/payments"
)

const sessionCookie = "session"

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		APIKey string `json:"api_key"`
	}
	if !s.read(w, r, &body, "api_key") {
		return
	}
	token, until, err := merchants.SignIn(r.Context(), s.Pool, strings.TrimSpace(body.APIKey))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.setSession(w, token, time.Until(until))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := merchants.SignOut(r.Context(), s.Pool, c.Value); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.endSession(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) endSession(w http.ResponseWriter) { s.setSession(w, "", -time.Second) }

func (s *Server) setSession(w http.ResponseWriter, token string, lasts time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/v1", MaxAge: int(lasts.Seconds()),
		HttpOnly: true,                    // scripts on the page can't read it
		SameSite: http.SameSiteStrictMode, // other sites can't use it
		Secure:   strings.HasPrefix(s.PublicURL, "https://"),
	})
}

func (s *Server) getSummary(w http.ResponseWriter, r *http.Request, merchantID int64) {
	summary, err := dashboard.GetSummary(r.Context(), s.Pool, merchantID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, http.StatusOK, struct {
		dashboard.Summary
		ReadOnly bool `json:"read_only"`
		CanOpen  bool `json:"can_open"` // visitors can open a shop of their own
	}{summary, s.isVisitor(r), s.TestShopDays > 0})
}

func (s *Server) listPayments(w http.ResponseWriter, r *http.Request, merchantID int64) {
	q := r.URL.Query()
	list, err := dashboard.List(r.Context(), s.Pool, merchantID, payments.Status(q.Get("status")), q.Get("before"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, http.StatusOK, map[string]any{"payments": list, "more": len(list) == dashboard.PageSize})
}

func (s *Server) getPaymentDetail(w http.ResponseWriter, r *http.Request, merchantID int64) {
	d, err := dashboard.Get(r.Context(), s.Pool, merchantID, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The payment page is the customer's receipt. Whoever has its address can open
	// it, so the shop may have it, and visitors to the demo shop may not.
	var receipt string
	if d.CheckoutID != "" && !s.isVisitor(r) {
		receipt = s.PublicURL + "/pay/" + d.CheckoutID
	}
	s.send(w, http.StatusOK, struct {
		dashboard.Detail
		ReceiptURL string `json:"receipt_url,omitempty"`
	}{d, receipt})
}
