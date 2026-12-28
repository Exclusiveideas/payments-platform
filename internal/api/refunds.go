package api

import (
	"net/http"
	"time"

	"payments-platform/internal/ledger"
	"payments-platform/internal/refunds"
)

type refundJSON struct {
	ID        string         `json:"id"`
	PaymentID string         `json:"payment_id"`
	Amount    ledger.Kobo    `json:"amount"` // in kobo
	Status    refunds.Status `json:"status"`
	CreatedAt time.Time      `json:"created_at"`
}

func (s *Server) createRefund(w http.ResponseWriter, r *http.Request, merchantID int64) {
	var body struct {
		Amount ledger.Kobo `json:"amount"`
	}
	if !s.read(w, r, &body, "amount") {
		return
	}
	refund, created, err := refunds.Create(r.Context(), s.Pool, refunds.NewRefund{
		MerchantID:     merchantID,
		PaymentID:      r.PathValue("id"),
		IdempotencyKey: r.Header.Get("Idempotency-Key"),
		Amount:         body.Amount,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, okOrCreated(created), refundJSON(refund))
}

func (s *Server) getRefund(w http.ResponseWriter, r *http.Request, merchantID int64) {
	refund, err := refunds.Get(r.Context(), s.Pool, merchantID, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, http.StatusOK, refundJSON(refund))
}
