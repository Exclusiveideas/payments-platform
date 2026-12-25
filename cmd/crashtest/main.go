// Command crashtest tries to break the platform, then checks the books.
//
// It starts its own PostgreSQL, the fake bank and three app servers. While
// orders come in, it keeps killing the servers and the database without
// warning. At the end, every order must be charged exactly once, and our books
// must match the bank's records to the kobo. The shop must hear about them all.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/bank"
	"payments-platform/internal/db"
	"payments-platform/internal/fakebank"
	"payments-platform/internal/merchants"
	"payments-platform/internal/notify"
)

const (
	dbPort  = "55433"
	dbURL   = "postgres://postgres@127.0.0.1:" + dbPort + "/postgres"
	bankURL = "http://127.0.0.1:9100"
)

var appAddrs = []string{"127.0.0.1:8101", "127.0.0.1:8102", "127.0.0.1:8103"}

func main() {
	orders := flag.Int("orders", 5000, "how many orders to send")
	bin := flag.String("bin", "bin", "folder with the app and bank programs")
	flag.Parse()
	if err := run(*bin, *orders); err != nil {
		log.Fatalf("FAIL: %v", err)
	}
	fmt.Println("PASS")
}

func run(bin string, orders int) error {
	// Ctrl+C cancels ctx too, so the clean-up below still runs.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", "crashtest")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	pg, err := startPostgres(dir)
	if err != nil {
		return err
	}
	defer func() { _ = pg.ctl("stop", "-m", "immediate") }()
	pool, err := db.Open(ctx, dbURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	shopID, apiKey, err := merchants.Create(ctx, pool, "Crash test shop")
	if err != nil {
		return err
	}
	shop := &shopServer{heard: map[string]map[string]bool{}}
	hook := httptest.NewServer(shop)
	defer hook.Close()
	if shop.secret, err = merchants.SetWebhook(ctx, pool, shopID, hook.URL); err != nil {
		return err
	}

	logs, err := os.Create(filepath.Join(dir, "app.log"))
	if err != nil {
		return err
	}
	defer logs.Close()
	fake := exec.Command(filepath.Join(bin, "bank"), "-addr", strings.TrimPrefix(bankURL, "http://"), "-max-delay", "45ms", "-lose", "0.05")
	if err := fake.Start(); err != nil {
		return err
	}
	defer kill(fake)
	apps := make([]*exec.Cmd, len(appAddrs))
	for i := range apps {
		if apps[i], err = startApp(bin, i, logs); err != nil {
			return err
		}
	}
	defer func() {
		for _, a := range apps {
			kill(a)
		}
	}()

	// Break things in the background until every order is finished.
	var appKills, dbCrashes int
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
			i := rand.IntN(len(apps))
			kill(apps[i])
			var err error
			if apps[i], err = startApp(bin, i, logs); err != nil {
				broken <- err
				return
			}
			appKills++
			if n%6 == 0 {
				if err := pg.crash(); err != nil {
					broken <- err
					return
				}
				dbCrashes++
			}
		}
	}()

	start := time.Now()
	resends, err := sendOrders(ctx, apiKey, orders)
	if err != nil {
		return err
	}
	if err := waitUntilDone(ctx, pool, orders); err != nil {
		return err
	}
	stopBreaking()
	if err := <-broken; err != nil {
		return err
	}

	fmt.Printf("%d orders in %.0fs, %d server kills, %d database crashes, %d requests sent again\n",
		orders, time.Since(start).Seconds(), appKills, dbCrashes, resends)
	return check(ctx, pool, shop, orders)
}

// shopServer is the shop's side of notifications. It writes down which ones it
// got for each payment, and loses 5% of its replies, so some are sent twice.
type shopServer struct {
	secret []byte

	mu     sync.Mutex
	heard  map[string]map[string]bool // payment id and event -> notification ids
	forged int
	total  int
}

func (s *shopServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	var event struct {
		Type string
		Data struct{ ID string }
	}
	if err != nil || json.Unmarshal(body, &event) != nil {
		return // a killed server can leave half a message
	}
	id := r.Header.Get("webhook-id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Header.Get("webhook-signature") != notify.Sign(s.secret, id, r.Header.Get("webhook-timestamp"), string(body)) {
		s.forged++
		return
	}
	s.total++
	key := event.Data.ID + " " + event.Type
	if s.heard[key] == nil {
		s.heard[key] = map[string]bool{}
	}
	s.heard[key][id] = true
	if rand.Float64() < 0.05 {
		panic(http.ErrAbortHandler)
	}
}

// Every order gets its own amount, so we can tell orders apart at the bank.
// Every tenth order uses the card that is always declined.
func amountOf(order int) int64  { return 1_000_000 + int64(order) }
func isDeclined(order int) bool { return order%10 == 0 }

// sendOrders acts as 40 shoppers. A shopper keeps retrying until we say yes,
// and every fifth order is sent twice at the same moment.
func sendOrders(ctx context.Context, apiKey string, orders int) (resends int64, err error) {
	client := &http.Client{Timeout: time.Second}
	var next, again atomic.Int64
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			for ctx.Err() == nil {
				order := int(next.Add(1))
				if order > orders {
					return
				}
				var taps sync.WaitGroup
				if order%5 == 0 {
					taps.Go(func() { _ = sendOrder(ctx, client, apiKey, order) })
				}
				for sendOrder(ctx, client, apiKey, order) != nil && ctx.Err() == nil {
					again.Add(1)
					time.Sleep(50 * time.Millisecond)
				}
				taps.Wait()
				time.Sleep(rand.N(150 * time.Millisecond))
			}
		})
	}
	wg.Wait()
	return again.Load(), ctx.Err()
}

func sendOrder(ctx context.Context, client *http.Client, apiKey string, order int) error {
	card := "4242424242424242"
	if isDeclined(order) {
		card = "4000000000000002"
	}
	body := fmt.Sprintf(`{"amount": %d, "card_number": "%s"}`, amountOf(order), card)
	url := "http://" + appAddrs[rand.IntN(len(appAddrs))] + "/v1/payments"
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+apiKey)
	r.Header.Set("Idempotency-Key", fmt.Sprintf("order-%d", order))
	resp, err := client.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// waitUntilDone returns once no job is left. Things keep breaking meanwhile.
func waitUntilDone(ctx context.Context, pool *pgxpool.Pool, orders int) error {
	for ctx.Err() == nil {
		var left, saved int
		err := pool.QueryRow(ctx, `select (select count(*) from jobs), (select count(*) from payments)`).Scan(&left, &saved)
		if err == nil && left == 0 {
			if saved != orders {
				return fmt.Errorf("%d payments saved for %d orders", saved, orders)
			}
			return nil
		}
		// A shop that fails twice normally waits 5 minutes or more for the next
		// try. Skip that wait: we're testing crashes, not patience.
		_, _ = pool.Exec(ctx, `update jobs set run_at = now()
			where kind = 'notify_shop' and run_at > now() + interval '10 seconds'`)
		time.Sleep(200 * time.Millisecond) // an error here is just the database being down
	}
	return errors.New("orders were still waiting when time ran out")
}

// check compares the bank's records with our books.
func check(ctx context.Context, pool *pgxpool.Pool, shop *shopServer, orders int) error {
	resp, err := http.Get(bankURL + "/report")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var report fakebank.Report
	if err := json.NewDecoder(resp.Body).Decode(&report); err != nil {
		return err
	}
	charged := map[int64]int{} // amount -> how many times money moved
	var bankTotal int64
	for _, c := range report.Charges {
		if c.Result == bank.Approved {
			charged[c.Amount]++
			bankTotal += c.Amount
		}
	}
	missing, extra := 0, 0
	for order := 1; order <= orders; order++ {
		want := 1
		if isDeclined(order) {
			want = 0
		}
		got := charged[amountOf(order)]
		missing += max(0, want-got)
		extra += max(0, got-want)
	}
	shop.mu.Lock()
	defer shop.mu.Unlock()
	notHeard, twoIDs := 0, 0
	rows, err := pool.Query(ctx, `select id || ' payment.' || status from payments`)
	if err != nil {
		return err
	}
	events, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, e := range events {
		switch len(shop.heard[e]) {
		case 0:
			notHeard++
		case 1:
		default:
			twoIDs++
		}
	}
	fmt.Printf("shop got %d notifications, %d of them repeats\n", shop.total, shop.total-len(shop.heard))
	fmt.Printf("bank moved ₦%.2f, and saw %d requests it had already handled\n", float64(bankTotal)/100, report.Repeats)

	ok := true
	expect := func(what string, got, want int64) {
		mark := "ok "
		if got != want {
			mark, ok = "BAD", false
		}
		fmt.Printf("  %s %s: %d (want %d)\n", mark, what, got, want)
	}
	query := func(sql string) (n int64) {
		if qerr := pool.QueryRow(ctx, sql).Scan(&n); qerr != nil {
			err = errors.Join(err, qerr)
		}
		return n
	}
	expect("orders charged more than once", int64(extra), 0)
	expect("orders never charged", int64(missing), 0)
	expect("kobo the books say the bank moved", query(`select coalesce(-sum(amount), 0)::bigint from entries where account_id = 1`), bankTotal)
	expect("payments marked succeeded", query(`select count(*) from payments where status = 'succeeded'`), int64(orders-orders/10))
	expect("payments marked declined", query(`select count(*) from payments where status = 'declined'`), int64(orders/10))
	expect("transfers that don't add up to zero", query(`select count(*) from (select from entries group by transfer_id having sum(amount) <> 0) x`), 0)
	expect("balances that don't match their entries", query(`
		select count(*) from accounts a
		where balance + coalesce((select sum(amount) from balance_changes where account_id = a.id), 0)
		   <> coalesce((select sum(amount) from entries where account_id = a.id), 0)`), 0)
	expect("payments the shop never heard about", int64(notHeard), 0)
	expect("payments with two different notifications", int64(twoIDs), 0)
	expect("wrong results sent to the shop", int64(len(shop.heard)-(orders-notHeard)), 0)
	expect("notifications with a bad signature", int64(shop.forged), 0)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("some checks failed, see BAD above")
	}
	return nil
}

func startApp(bin string, i int, logs io.Writer) (*exec.Cmd, error) {
	c := exec.Command(filepath.Join(bin, "app"))
	c.Env = append(os.Environ(),
		"ADDR="+appAddrs[i], "DATABASE_URL="+dbURL+"?pool_max_conns=12", "BANK_URL="+bankURL,
		"BANK_TIMEOUT=300ms", "SHOP_TIMEOUT=500ms", "JOB_BORROW=2s", "ALLOW_LOCAL_WEBHOOKS=yes") // short, so the test doesn't sit waiting
	c.Stderr = logs
	return c, c.Start()
}

// kill stops a program the hard way (SIGKILL). It gets no chance to clean up.
func kill(c *exec.Cmd) {
	_ = c.Process.Kill()
	_ = c.Wait()
}

// postgres is a throwaway database that we can crash.
type postgres struct{ bin, data string }

func startPostgres(dir string) (*postgres, error) {
	out, err := exec.Command("pg_config", "--bindir").Output()
	if err != nil {
		return nil, fmt.Errorf("PostgreSQL must be installed (pg_config not found): %w", err)
	}
	pg := &postgres{bin: strings.TrimSpace(string(out)), data: filepath.Join(dir, "pg")}
	if os.Getuid() == 0 { // PostgreSQL refuses to run as root
		if err := exec.Command("chown", "postgres", dir).Run(); err != nil {
			return nil, err
		}
	}
	if err := pg.run("initdb", "-D", pg.data, "-U", "postgres", "--auth=trust"); err != nil {
		return nil, err
	}
	return pg, pg.ctl("start")
}

func (pg *postgres) ctl(args ...string) error {
	return pg.run("pg_ctl", append([]string{"-D", pg.data, "-w", "-l", pg.data + ".log",
		"-o", "-p " + dbPort + " -c listen_addresses=127.0.0.1 -c unix_socket_directories=''"}, args...)...)
}

// crash stops the database without letting it tidy up, like a power cut to the
// program, then starts it again.
func (pg *postgres) crash() error {
	if err := pg.ctl("stop", "-m", "immediate"); err != nil {
		return err
	}
	return pg.ctl("start")
}

func (pg *postgres) run(name string, args ...string) error {
	args = append([]string{filepath.Join(pg.bin, name)}, args...)
	if os.Getuid() == 0 {
		args = append([]string{"runuser", "-u", "postgres", "--"}, args...)
	}
	c := exec.Command(args[0], args[1:]...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // Ctrl+C shouldn't reach the database
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
