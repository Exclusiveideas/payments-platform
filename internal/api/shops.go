package api

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"payments-platform/internal/merchants"
	"payments-platform/internal/testshops"
)

// shopsPerNetwork is how many test shops one network can open in a day. It's more
// than one because an office, or everyone on one mobile mast, can share an address.
const shopsPerNetwork = 5

var errEnoughShops = errors.New("your network has opened 5 shops today, please come back tomorrow")

// openShop gives a visitor a shop of their own and signs them in to it.
func (s *Server) openShop(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !s.read(w, r, &body, "name") {
		return
	}
	network := s.network(r)
	if !s.opened.add(network) {
		s.fail(w, r, errEnoughShops)
		return
	}
	shop, err := testshops.Open(r.Context(), s.Pool, body.Name, time.Duration(s.TestShopDays)*24*time.Hour)
	if err != nil {
		s.opened.takeBack(network)
		s.fail(w, r, err)
		return
	}
	token, until, err := merchants.SignIn(r.Context(), s.Pool, shop.APIKey)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.setSession(w, token, time.Until(until))
	s.send(w, http.StatusCreated, map[string]any{
		"name": shop.Name, "api_key": shop.APIKey, "expires_at": shop.ExpiresAt,
	})
}

func (s *Server) closeShop(w http.ResponseWriter, r *http.Request, merchantID int64) {
	if err := testshops.Close(r.Context(), s.Pool, merchantID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.endSession(w)
	w.WriteHeader(http.StatusNoContent)
}

// network returns the part of a visitor's address that belongs to their whole
// network. One home gets a huge block of IPv6 addresses, so those count as one.
func (s *Server) network(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if s.BehindProxy {
		// Only the last address was added by our proxy. The visitor could have
		// sent the ones before it.
		all := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		host = strings.TrimSpace(all[len(all)-1])
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	ip = ip.Unmap()
	bits := 32
	if ip.Is6() {
		bits = 48
	}
	block, _ := ip.WithZone("").Prefix(bits) // can't fail: bits always fits
	return block.String()
}

// perNetwork counts what each network did today. It lives in memory, so we never
// save anyone's address. A restart forgets the counts, which is fine: the number
// of shops open at a time is limited in the database.
type perNetwork struct {
	mu     sync.Mutex
	day    string
	counts map[string]int
}

func (p *perNetwork) add(network string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if today := time.Now().UTC().Format(time.DateOnly); p.day != today {
		p.day, p.counts = today, map[string]int{}
	}
	if p.counts[network] >= shopsPerNetwork {
		return false
	}
	p.counts[network]++
	return true
}

func (p *perNetwork) takeBack(network string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.counts[network]--; p.counts[network] <= 0 {
		delete(p.counts, network)
	}
}
