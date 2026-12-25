// Package web holds the pages people see. They are written in TypeScript in
// src/, and built into dist/, which is then packed inside the Go program.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:dist
var files embed.FS

// Handler serves the built files. Any path outside /assets/ gets index.html,
// and the TypeScript there decides what to show.
func Handler() http.Handler {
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
		page, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			http.Error(w, "the pages aren't built yet: run make web", http.StatusServiceUnavailable)
			return
		}
		// Only our own code may run here, and no other site may put this page in
		// a frame to trick people into clicking.
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
		h.Set("Referrer-Policy", "no-referrer") // the checkout id is in our address
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
}
