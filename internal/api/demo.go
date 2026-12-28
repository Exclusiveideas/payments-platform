package api

import (
	"crypto/rand"
	"errors"
	"net/http"
	"time"

	"payments-platform/internal/checkout"
)

// demoLimit is how many demo orders visitors can open in a day, all together.
const demoLimit = 1000

var (
	errDemoBusy    = errors.New("the demo shop is closed for today, please come back tomorrow")
	errOnlyLooking = errors.New("you're only looking around, so you can't change anything")
)

// visitor is the session cookie of someone looking around the demo shop's
// dashboard. It isn't a secret: anyone can have it, and it can only read. Real
// session tokens are long and random, so none can ever be the same.
const visitor = "visitor"

func (s *Server) lookAround(w http.ResponseWriter, _ *http.Request) {
	s.setSession(w, visitor, 12*time.Hour)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) isVisitor(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	return err == nil && c.Value == visitor && s.DemoShop != 0 && r.Header.Get("Authorization") == ""
}

// site tells the home page what it can offer.
func (s *Server) site(w http.ResponseWriter, _ *http.Request) {
	s.send(w, http.StatusOK, map[string]bool{"demo": s.DemoShop != 0, "crash": s.Crash != nil})
}

// openDemo lets a visitor without an API key try the payment page. The order is
// always the same, so nobody can use it to write a payment page of their own.
func (s *Server) openDemo(w http.ResponseWriter, r *http.Request) {
	var today int
	if err := s.Pool.QueryRow(r.Context(), `
		select count(*) from checkouts
		where merchant_id = $1 and created_at > now() - interval '1 day'`, s.DemoShop).Scan(&today); err != nil {
		s.fail(w, r, err)
		return
	}
	if today >= demoLimit {
		s.fail(w, r, errDemoBusy)
		return
	}
	c, _, err := checkout.Create(r.Context(), s.Pool, checkout.New{
		MerchantID: s.DemoShop, IdempotencyKey: "demo " + rand.Text(),
		Amount: 2_450_000, Description: "Leather sandals, size 42", ReturnURL: s.PublicURL + "/dashboard?look",
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, http.StatusCreated, map[string]string{"id": c.ID, "url": s.PublicURL + "/pay/" + c.ID})
}
