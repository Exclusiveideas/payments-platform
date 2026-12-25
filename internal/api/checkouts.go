package api

import (
	"net/http"

	"payments-platform/internal/checkout"
	"payments-platform/internal/ledger"
	"payments-platform/internal/notify"
)

func (s *Server) createCheckout(w http.ResponseWriter, r *http.Request, merchantID int64) {
	var body struct {
		Amount      ledger.Kobo `json:"amount"`
		Description string      `json:"description"`
		ReturnURL   string      `json:"return_url"`
	}
	if !s.read(w, r, &body, "amount, description and return_url") {
		return
	}
	// The payment page links to this address, so it must be a plain web address.
	if err := notify.CheckURL(body.ReturnURL, s.AllowLocalURLs); err != nil {
		s.fail(w, r, err)
		return
	}
	c, created, err := checkout.Create(r.Context(), s.Pool, checkout.New{
		MerchantID:     merchantID,
		IdempotencyKey: r.Header.Get("Idempotency-Key"),
		Amount:         body.Amount,
		Description:    body.Description,
		ReturnURL:      body.ReturnURL,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, okOrCreated(created), map[string]string{"id": c.ID, "url": s.PublicURL + "/pay/" + c.ID})
}

// checkoutJSON is what a shopper may see.
type checkoutJSON struct {
	Shop        string         `json:"shop"`
	Amount      ledger.Kobo    `json:"amount"`
	Description string         `json:"description"`
	ReturnURL   string         `json:"return_url"`
	State       checkout.State `json:"state"`
}

func (s *Server) getCheckout(w http.ResponseWriter, r *http.Request) {
	c, err := checkout.Get(r.Context(), s.Pool, r.PathValue("id"))
	s.sendCheckout(w, r, c, err)
}

func (s *Server) payCheckout(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CardNumber string `json:"card_number"`
	}
	if !s.read(w, r, &body, "card_number") {
		return
	}
	c, err := checkout.Pay(r.Context(), s.Pool, r.PathValue("id"), withoutSpaces(body.CardNumber))
	s.sendCheckout(w, r, c, err)
}

func (s *Server) sendCheckout(w http.ResponseWriter, r *http.Request, c checkout.Checkout, err error) {
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, http.StatusOK, checkoutJSON{c.Shop, c.Amount, c.Description, c.ReturnURL, c.State})
}
