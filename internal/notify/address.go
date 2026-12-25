package notify

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"
)

// ErrURL means we won't send notifications to this address.
var ErrURL = errors.New("url must be a public https address")

// CheckURL refuses addresses that are plainly wrong when a shop saves them.
func CheckURL(raw string, allowLocal bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || len(raw) > 2000 {
		return ErrURL
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !allowLocal) {
		return ErrURL
	}
	return nil
}

// newClient makes a web client that is safe to point at a stranger's address.
//
// A shop chooses where we connect to. Without a check, it could make our server
// call our own database, or a cloud host's private settings page. The check
// runs on the real IP address at the moment of connecting, because a harmless
// looking name can point anywhere.
func newClient(timeout time.Duration, allowLocal bool) *http.Client {
	dialer := &net.Dialer{Timeout: timeout}
	if !allowLocal {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			ip, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			if !public(ip.Addr()) {
				return fmt.Errorf("%s is not a public address", ip.Addr())
			}
			return nil
		}
	}
	return &http.Client{
		Timeout: timeout,
		// No Proxy here: through a proxy, the check above would see the proxy's address.
		Transport: &http.Transport{DialContext: dialer.DialContext, MaxIdleConnsPerHost: 10, ForceAttemptHTTP2: true},
		// A redirect counts as a failure, so a shop has to give its real address.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// notPublic lists special ranges that Go's own checks below don't cover.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // shared by internet providers and some clouds
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"), // IPv4 addresses dressed up as IPv6
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
}

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, p := range notPublic {
		if p.Contains(ip) {
			return false
		}
	}
	// IsGlobalUnicast leaves out loopback, link-local and multicast addresses.
	return ip.IsGlobalUnicast() && !ip.IsPrivate()
}
