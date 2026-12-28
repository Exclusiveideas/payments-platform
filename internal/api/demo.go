package api

import (
	"crypto/rand"
	"errors"
	"net/http"

	"payments-platform/internal/checkout"
)

// demoLimit is how many demo orders visitors can open in a day, all together.
const demoLimit = 1000

var (
	errDemoBusy    = errors.New("the demo shop is closed for today, please come back tomorrow")
	errOnlyLooking = errors.New("you're only looking around, so you can't change anything")
)

// isVisitor reports whether someone is looking around the demo shop's dashboard.
// Their page says so in a header, not a cookie, so it leaves the session of a
// shop they own alone. Anyone may send it: it can only read.
func (s *Server) isVisitor(r *http.Request) bool {
	return s.DemoShop != 0 && r.Header.Get("Look-Around") != "" && r.Header.Get("Authorization") == ""
}

// site tells the home page what it can offer.
func (s *Server) site(w http.ResponseWriter, _ *http.Request) {
	s.send(w, http.StatusOK, map[string]any{
		"demo": s.DemoShop != 0, "crash": s.Crash != nil, "test_shop_days": s.TestShopDays,
	})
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
