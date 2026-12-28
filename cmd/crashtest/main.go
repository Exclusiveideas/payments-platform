// Command crashtest tries to break the platform, then checks the books.
//
// It starts its own PostgreSQL, a fake bank and three app servers. While orders
// come in, it keeps killing the servers and the database without warning. At the
// end, every order must be charged exactly once, no order may be refunded twice,
// and our books must match the bank's records to the kobo. The shop must hear
// about them all.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"os/signal"
	"syscall"
	"time"

	"payments-platform/internal/crashlab"
)

func main() {
	orders := flag.Int("orders", 5000, "how many orders to send")
	app := flag.String("app", "bin/app", "path of the app program")
	flag.Parse()
	if err := run(*app, *orders); err != nil {
		log.Fatalf("FAIL: %v", err)
	}
	fmt.Println("PASS")
}

func run(app string, orders int) error {
	// Ctrl+C cancels ctx too, so the clean-up below still runs.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()

	// Short waits, so the test doesn't sit around.
	lab, err := crashlab.Start(ctx, crashlab.Options{
		App: app, Orders: orders, Shoppers: 40, Pause: 150 * time.Millisecond, BankDelay: 45 * time.Millisecond,
		BankTimeout: 300 * time.Millisecond, BorrowFor: 2 * time.Second,
	})
	defer lab.Stop()
	if err != nil {
		return err
	}

	// Break things in the background until every order is finished.
	var serverKills, dbCrashes int
	breakCtx, stopBreaking := context.WithCancel(ctx)
	defer stopBreaking()
	broken := make(chan error, 1)
	go func() {
		for n := 1; ; n++ {
			select {
			case <-breakCtx.Done():
				broken <- nil
				return
			case <-time.After(200*time.Millisecond + rand.N(300*time.Millisecond)):
			}
			if lab.KillServer(rand.IntN(crashlab.Servers)) {
				serverKills++
			}
			if n%6 == 0 {
				if err := lab.CrashDatabase(ctx); err != nil {
					broken <- err
					return
				}
				dbCrashes++
			}
		}
	}()

	start := time.Now()
	resends, err := lab.SendOrders(ctx)
	if err != nil {
		return err
	}
	if err := lab.WaitUntilDone(ctx); err != nil {
		return err
	}
	stopBreaking()
	if err := <-broken; err != nil {
		return err
	}
	fmt.Printf("%d orders in %.0fs, %d server kills, %d database crashes, %d requests sent again\n",
		orders, time.Since(start).Seconds(), serverKills, dbCrashes, resends)

	report, err := lab.Check(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("shop got %d notifications, %d of them repeats\n", report.Notifications, report.NotifyRepeats)
	fmt.Printf("bank moved ₦%.2f, and saw %d requests it had already handled\n", float64(report.BankMoved)/100, report.BankRepeats)
	for _, c := range report.Checks {
		mark := "ok "
		if c.Got != c.Want {
			mark = "BAD"
		}
		fmt.Printf("  %s %s: %d (want %d)\n", mark, c.Name, c.Got, c.Want)
	}
	if !report.Passed() {
		return errors.New("some checks failed, see BAD above")
	}
	return nil
}
