// Package notify tells a shop's server what happened to a payment or a refund.
//
// A notification can arrive twice: if the shop's reply gets lost, we have to
// send again. So each one has an id that stays the same, and the shop ignores
// an id it has already seen.
//
// Messages follow the Standard Webhooks format, so shops can check them with
// existing libraries: https://www.standardwebhooks.com
package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/jobs"
	"payments-platform/internal/ledger"
)

// waits is how long to wait after each failed try. After the last one we give
// up, just over three days in.
var waits = []time.Duration{
	5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour,
	10 * time.Hour, 14 * time.Hour, 20 * time.Hour, 24 * time.Hour,
}

// testShopTries is how often we try to reach a test shop's server. Its owner is a
// stranger who may have given us someone else's address, so we stop early.
const testShopTries = 3

// Event is something a shop wants to know about.
type Event struct {
	PaymentID string
	Type      string // such as "payment.succeeded" or "refund.succeeded"
	Amount    ledger.Kobo
	// CheckoutID tells the shop which order was paid. It's empty for payments
	// made straight through the API.
	CheckoutID string
	RefundID   string // empty unless this is about a refund
}

// Queue saves a notification and a job to send it, as part of the transaction
// that changed the payment. It does nothing for a shop with no webhook.
func Queue(ctx context.Context, tx pgx.Tx, merchantID int64, e Event) error {
	data := map[string]any{"id": e.PaymentID, "amount": e.Amount}
	if e.CheckoutID != "" {
		data["checkout_id"] = e.CheckoutID
	}
	if e.RefundID != "" {
		data["id"], data["payment_id"] = e.RefundID, e.PaymentID
	}
	body, err := json.Marshal(map[string]any{
		"type":      e.Type,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"data":      data,
	})
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		insert into notifications (payment_id, type, body, refund_id)
		select $2, $3, $4, nullif($5, '') from merchants where id = $1 and webhook_url is not null`,
		merchantID, e.PaymentID, e.Type, string(body), e.RefundID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if e.RefundID != "" {
		return jobs.AddForRefund(ctx, tx, jobs.NotifyShop, e.PaymentID, e.RefundID)
	}
	return jobs.Add(ctx, tx, jobs.NotifyShop, e.PaymentID)
}

// Sender delivers notifications.
type Sender struct {
	pool   *pgxpool.Pool
	log    *slog.Logger
	client *http.Client
}

// NewSender returns a Sender that gives a shop's server up to timeout to answer.
// allowLocal lets it call private addresses.
func NewSender(pool *pgxpool.Pool, log *slog.Logger, timeout time.Duration, allowLocal bool) *Sender {
	return &Sender{pool: pool, log: log, client: newClient(timeout, allowLocal)}
}

type message struct {
	id, body, url string
	secret        []byte
	testShop      bool
}

// Do is the jobs.Runner function for jobs.NotifyShop.
func (s *Sender) Do(ctx context.Context, job jobs.Job) error {
	var m message
	err := s.pool.QueryRow(ctx, `
		select n.id, n.body, m.webhook_url, m.webhook_secret, m.expires_at is not null
		from notifications n
		join payments p on p.id = n.payment_id
		join merchants m on m.id = p.merchant_id
		where n.payment_id = $1 and coalesce(n.refund_id, '') = $2`, job.PaymentID, job.RefundID).
		Scan(&m.id, &m.body, &m.url, &m.secret, &m.testShop)
	if err != nil {
		return err
	}
	sendErr := s.send(ctx, m)

	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if sendErr == nil {
			if _, err := tx.Exec(ctx, `update notifications set delivered_at = now() where id = $1`, m.id); err != nil {
				return err
			}
			return jobs.Finish(ctx, tx, job)
		}
		s.log.Warn("shop did not accept notification", "notification", m.id, "attempt", job.Attempt, "reason", sendErr)
		tries := len(waits) + 1
		if m.testShop {
			tries = testShopTries
		}
		if job.Attempt < tries {
			return jobs.Retry(ctx, tx, job, waits[job.Attempt-1], sendErr)
		}
		if _, err := tx.Exec(ctx, `update notifications set gave_up_at = now() where id = $1`, m.id); err != nil {
			return err
		}
		return jobs.Finish(ctx, tx, job)
	})
}

// send posts one message. Only a 2xx answer counts as delivered.
func (s *Sender) send(ctx context.Context, m message) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url, strings.NewReader(m.body))
	if err != nil {
		return err
	}
	sentAt := strconv.FormatInt(time.Now().Unix(), 10)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("webhook-id", m.id)
	r.Header.Set("webhook-timestamp", sentAt)
	r.Header.Set("webhook-signature", Sign(m.secret, m.id, sentAt, m.body))

	resp, err := s.client.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, 10_000) // lets the connection be reused
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("shop answered with status %d", resp.StatusCode)
	}
	return nil
}

// Sign makes the signature for a message. Only someone with the secret can make
// it. The time is signed too, so a shop can refuse an old message that someone
// recorded and sent again.
func Sign(secret []byte, id, sentAt, body string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(id + "." + sentAt + "." + body))
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// SecretText is how a secret is shown to a shop.
func SecretText(secret []byte) string {
	return "whsec_" + base64.StdEncoding.EncodeToString(secret)
}
