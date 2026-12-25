// Package bank is how we talk to a bank. The rest of the app only knows the
// Bank interface, so another provider can be plugged in later.
package bank

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Result is the bank's final answer.
type Result string

// The two final answers. Anything else is an error, which means "we don't know".
const (
	Approved Result = "approved"
	Declined Result = "declined"
)

// ChargeRequest asks the bank to take money from a card.
type ChargeRequest struct {
	Amount int64  `json:"amount"` // in kobo
	Card   string `json:"card"`   // the name of a test card
}

// Bank can charge a card.
//
// An error means we don't know what happened: the money may have moved. The
// only safe next step is to call Charge again with the same key.
type Bank interface {
	Charge(ctx context.Context, key string, req ChargeRequest) (Result, error)
}

// Client talks to a bank over HTTP.
type Client struct {
	url  string
	http *http.Client
}

// NewClient returns a client that gives up on a call after timeout.
func NewClient(url string, timeout time.Duration) *Client {
	return &Client{url: url, http: &http.Client{Timeout: timeout}}
}

// Charge implements Bank.
func (c *Client) Charge(ctx context.Context, key string, req ChargeRequest) (Result, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/charges", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", key)

	resp, err := c.http.Do(r)
	if err != nil {
		return "", fmt.Errorf("bank did not answer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("bank answered with status %d", resp.StatusCode)
	}
	var answer struct {
		Result Result `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil {
		return "", fmt.Errorf("read bank answer: %w", err)
	}
	if answer.Result != Approved && answer.Result != Declined {
		return "", fmt.Errorf("bank gave an answer we don't know: %q", answer.Result)
	}
	return answer.Result, nil
}
