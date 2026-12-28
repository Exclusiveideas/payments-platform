package crashlab

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"payments-platform/internal/bank"
)

// road is what lies between the servers and the bank. It notes which server
// asks about which order, and it can be slow, so that people have time to watch.
type road struct {
	bank http.Handler
	// There is how long a question takes to reach the bank. Back is how long
	// the answer takes, after the money has moved.
	there, back time.Duration

	mu    sync.Mutex
	asked map[int64]int // amount -> the server that asked last, counted from 1
}

func newRoad(bank http.Handler) *road { return &road{bank: bank, asked: map[int64]int{}} }

// roadFor gives each server its own address for the same bank.
func roadFor(url string, server int) string { return url + "/from/" + strconv.Itoa(server) }

func (rd *road) askedBy() map[int64]int {
	rd.mu.Lock()
	defer rd.mu.Unlock()
	return maps.Clone(rd.asked)
}

func (rd *road) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	from, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/from/"), "/")
	server, err := strconv.Atoi(from)
	body, readErr := io.ReadAll(r.Body)
	var req bank.ChargeRequest
	if err != nil || readErr != nil || json.Unmarshal(body, &req) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	rd.mu.Lock()
	rd.asked[req.Amount] = server
	rd.mu.Unlock()

	select {
	case <-r.Context().Done():
		return // the server died before its question got there
	case <-time.After(rd.there):
	}
	r.URL.Path, r.Body = "/"+path, io.NopCloser(bytes.NewReader(body))
	rd.bank.ServeHTTP(&slowReply{w, rd.back}, r)
}

// slowReply holds an answer back for a while.
type slowReply struct {
	http.ResponseWriter
	wait time.Duration
}

func (s *slowReply) Write(b []byte) (int, error) {
	time.Sleep(s.wait)
	s.wait = 0
	return s.ResponseWriter.Write(b)
}
