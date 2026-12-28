// Package web holds the pages people see. They are written in TypeScript in
// src/, and built into dist/, which is then packed inside the Go program.
package web

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:dist
var files embed.FS

// about is what search engines and link previews say about each public page. All
// other pages are private, such as a checkout, so they stay out of both.
var about = map[string]struct{ title, text string }{
	"/": {"Pull the plug on a payment",
		"A payment system you can break. Buy the sandals, kill the server halfway, and see if it charges you twice."},
	"/crash": {"Black out the market",
		"300 payments, three servers and a database. Cut the power to any of them and see if anyone pays twice."},
	"/open": {"Open a test shop",
		"Name a shop, make a payment link and get paid in test money. No email, no password, and it deletes itself."},
	"/how": {"How a payment survives a crash",
		"Every place a server can die during a payment, and what saves the money each time. Built with Go and PostgreSQL."},
}

// Handler serves the built files. Any path that isn't a file gets index.html,
// and the TypeScript there decides what to show. Link previews need publicURL,
// because they only accept full addresses.
func Handler(publicURL string) http.Handler {
	dist, err := fs.Sub(files, "dist")
	if err != nil {
		panic(err) // can't happen: the folder is packed in when we compile
	}
	assets := http.FileServerFS(dist)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			// Every build gives these files new names, so they never go stale.
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
			assets.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/icon.svg" || r.URL.Path == "/share.png" {
			h.Set("Cache-Control", "public, max-age=86400")
			assets.ServeHTTP(w, r)
			return
		}
		page, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			http.Error(w, "the pages aren't built yet: run make web", http.StatusServiceUnavailable)
			return
		}
		if a, public := about[r.URL.Path]; public {
			page = bytes.Replace(page, []byte("<title>Checkout</title>"), fmt.Appendf(nil, `<title>%[1]s</title>
    <meta name="description" content="%[2]s" />
    <meta property="og:type" content="website" />
    <meta property="og:title" content="%[1]s" />
    <meta property="og:description" content="%[2]s" />
    <meta property="og:url" content="%[3]s%[4]s" />
    <meta property="og:image" content="%[3]s/share.png" />
    <meta name="twitter:card" content="summary_large_image" />`, a.title, a.text, publicURL, r.URL.Path), 1)
		} else {
			h.Set("X-Robots-Tag", "noindex")
		}
		// Only our own code may run here, and no other site may put this page in
		// a frame to trick people into clicking.
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
		h.Set("Referrer-Policy", "no-referrer") // the checkout id is in our address
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
}
