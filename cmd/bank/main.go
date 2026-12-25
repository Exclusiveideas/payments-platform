// Command bank runs the fake bank.
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"payments-platform/internal/fakebank"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:9000", "address to listen on")
	file := flag.String("file", "", "file to keep charges in (default: memory only)")
	delay := flag.Duration("max-delay", 300*time.Millisecond, "longest delay before a charge")
	lose := flag.Float64("lose", 0.05, "share of replies to lose, 0 to 1")
	flag.Parse()

	b, err := fakebank.New(fakebank.Options{File: *file, MaxDelay: *delay, LoseReply: *lose})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("fake bank on http://%s", *addr)
	srv := &http.Server{Addr: *addr, Handler: b.Handler(), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
