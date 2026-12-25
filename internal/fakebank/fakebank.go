// Package fakebank pretends to be a bank that is slow and sometimes loses its
// replies. It moves no real money.
package fakebank

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"net/http"
	"os"
	"sync"
	"time"

	"payments-platform/internal/bank"
)

// Charge is one line in the bank's own records.
type Charge struct {
	Key    string      `json:"key"`
	Amount int64       `json:"amount"`
	Card   string      `json:"card"`
	Result bank.Result `json:"result"`
}

// Report is the bank's side of the story. We compare it with our books.
type Report struct {
	Charges []Charge `json:"charges"`
	// Repeats counts requests whose key the bank had already seen.
	Repeats int `json:"repeats"`
}

// Options sets how badly the bank behaves.
type Options struct {
	File      string        // where to keep records, or "" for memory only
	MaxDelay  time.Duration // each request waits a random time up to this
	LoseReply float64       // share of replies lost after the money has moved, 0 to 1
}

// Server is the fake bank.
type Server struct {
	opts Options
	file *os.File

	mu      sync.Mutex // guards everything below
	byKey   map[string]Charge
	charges []Charge
	repeats int
}

// New starts a bank, loading earlier charges from opts.File. A bank that forgot
// its keys after a restart would charge people twice.
func New(opts Options) (*Server, error) {
	s := &Server{opts: opts, byKey: map[string]Charge{}}
	if opts.File == "" {
		return s, nil
	}
	if err := s.load(); err != nil {
		return nil, fmt.Errorf("load %s: %w", opts.File, err)
	}
	f, err := os.OpenFile(opts.File, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	s.file = f
	return s, err
}

func (s *Server) load() error {
	f, err := os.Open(s.opts.File)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		var c Charge
		if err := json.Unmarshal(lines.Bytes(), &c); err != nil {
			return err
		}
		s.byKey[c.Key] = c
		s.charges = append(s.charges, c)
	}
	return lines.Err()
}

// Handler returns the bank's web API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /charges", s.charge)
	mux.HandleFunc("GET /report", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, s.Report()) })
	return mux
}

func (s *Server) charge(w http.ResponseWriter, r *http.Request) {
	var req bank.ChargeRequest
	key := r.Header.Get("Idempotency-Key")
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || key == "" || req.Amount <= 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if s.opts.MaxDelay > 0 {
		time.Sleep(rand.N(s.opts.MaxDelay))
	}
	c, err := s.record(key, req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if rand.Float64() < s.opts.LoseReply {
		panic(http.ErrAbortHandler) // cut the connection without answering
	}
	writeJSON(w, map[string]bank.Result{"result": c.Result})
}

// record moves the money once per key. The same key again gets the first answer.
func (s *Server) record(key string, req bank.ChargeRequest) (Charge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, seen := s.byKey[key]; seen {
		if c.Amount != req.Amount || c.Card != req.Card {
			return Charge{}, errors.New("key was used for a different charge")
		}
		s.repeats++
		return c, nil
	}
	c := Charge{Key: key, Amount: req.Amount, Card: req.Card, Result: bank.Approved}
	if req.Card == "test_declined" {
		c.Result = bank.Declined
	}
	if s.file != nil {
		if err := json.NewEncoder(s.file).Encode(c); err != nil {
			return Charge{}, err
		}
	}
	s.byKey[key] = c
	s.charges = append(s.charges, c)
	return c, nil
}

// Report returns every charge so far.
func (s *Server) Report() Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Report{Charges: append([]Charge{}, s.charges...), Repeats: s.repeats}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v) // the caller hung up: nothing to do
}
