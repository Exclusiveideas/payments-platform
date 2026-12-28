// Package crashlab runs a complete copy of the platform so that we can break it.
//
// A lab has its own PostgreSQL, fake bank, shop and three app servers. They are
// real programs, and breaking them means killing them without warning. The crash
// test uses a lab, and so does the public "crash it" page. Nothing in a lab
// touches the real database, and it's all deleted afterwards.
package crashlab

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/db"
	"payments-platform/internal/fakebank"
	"payments-platform/internal/merchants"
)

// Servers is how many copies of the app a lab runs.
const Servers = 3

// Options sets how busy and how slow a lab is.
type Options struct {
	App          string        // path of the app program
	Orders       int           // how many orders the shoppers send
	Shoppers     int           // how many shoppers send them at the same time
	Pause        time.Duration // longest break a shopper takes between orders
	BankDelay    time.Duration // longest time the bank takes
	BankTimeout  time.Duration // how long the app waits for the bank
	BorrowFor    time.Duration // how long a worker may hold a job
	RestartAfter time.Duration // how long a crashed program stays down
}

// Lab is one running copy of the platform.
type Lab struct {
	opts    Options
	dir     string
	pg      *postgres
	pool    *pgxpool.Pool
	bank    *fakebank.Server
	road    *road
	bankURL string
	shop    *shopServer
	apiKey  string
	servers [Servers]*server

	cancel  context.CancelFunc // stops the app servers
	running sync.WaitGroup
	web     []*http.Server // the bank and the shop
}

// server is one copy of the app.
type server struct {
	addr string
	mu   sync.Mutex
	cmd  *exec.Cmd // nil while it's down
}

// Start builds a lab. Call Stop when done with it, even if Start fails.
func Start(ctx context.Context, opts Options) (*Lab, error) {
	ctx, cancel := context.WithCancel(ctx)
	l := &Lab{opts: opts, cancel: cancel, shop: &shopServer{heard: map[string]map[string]bool{}}}
	return l, l.start(ctx)
}

func (l *Lab) start(ctx context.Context) (err error) {
	if l.dir, err = os.MkdirTemp("", "crashlab"); err != nil {
		return err
	}
	if l.pg, err = startPostgres(l.dir); err != nil {
		return err
	}
	if l.pool, err = db.Open(ctx, l.pg.url("postgres")); err != nil {
		return err
	}
	if l.bank, err = fakebank.New(fakebank.Options{MaxDelay: l.opts.BankDelay, LoseReply: 0.05}); err != nil {
		return err
	}
	l.road = newRoad(l.bank.Handler())
	if l.bankURL, err = l.serve(l.road); err != nil {
		return err
	}
	shopURL, err := l.serve(l.shop)
	if err != nil {
		return err
	}
	shopID, apiKey, err := merchants.Create(ctx, l.pool, "Crash test shop")
	if err != nil {
		return err
	}
	l.apiKey = apiKey
	if l.shop.secret, err = merchants.SetWebhook(ctx, l.pool, shopID, shopURL); err != nil {
		return err
	}
	for i := range l.servers {
		addr, err := freeAddr()
		if err != nil {
			return err
		}
		s := &server{addr: addr}
		l.servers[i] = s
		l.running.Go(func() { l.keepRunning(ctx, s, i+1) })
	}
	return nil
}

// Stop kills everything and deletes the lab.
func (l *Lab) Stop() {
	l.cancel()
	l.running.Wait()
	if l.pool != nil {
		l.pool.Close()
	}
	if l.pg != nil {
		l.pg.stop()
	}
	for _, s := range l.web {
		_ = s.Close()
	}
	_ = os.RemoveAll(l.dir)
}

// keepRunning starts a server again whenever it dies, as a hosting company would.
func (l *Lab) keepRunning(ctx context.Context, s *server, number int) {
	for ctx.Err() == nil {
		c := exec.CommandContext(ctx, l.opts.App) // killed when ctx is cancelled
		// Only these settings: the lab must never see the real ones.
		c.Env = []string{
			"ADDR=" + s.addr, "DATABASE_URL=" + l.pg.url("postgres") + "?pool_max_conns=12",
			"BANK_URL=" + roadFor(l.bankURL, number),
			"BANK_TIMEOUT=" + l.opts.BankTimeout.String(), "SHOP_TIMEOUT=500ms",
			"JOB_BORROW=" + l.opts.BorrowFor.String(), "ALLOW_LOCAL_URLS=yes",
		}
		if c.Start() == nil {
			s.set(c)
			_ = c.Wait()
			s.set(nil)
		}
		// A short rest even in a hurry, in case it can't start at all.
		sleep(ctx, max(l.opts.RestartAfter, 20*time.Millisecond))
	}
}

func (s *server) set(c *exec.Cmd) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cmd = c
}

func (s *server) up() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cmd != nil
}

// KillServer stops a server the hard way (SIGKILL). It gets no chance to clean
// up. It returns false if the server was already down.
func (l *Lab) KillServer(i int) bool {
	s := l.servers[i]
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cmd != nil && s.cmd.Process.Kill() == nil
}

// ErrAlreadyDown means there was nothing left to crash.
var ErrAlreadyDown = errors.New("it's already down")

// CrashDatabase stops the database without letting it tidy up, then starts it
// again. It returns once the database is back.
func (l *Lab) CrashDatabase(ctx context.Context) error {
	if !l.pg.claim() {
		return ErrAlreadyDown
	}
	return l.crashClaimed(ctx)
}

func (l *Lab) crashClaimed(ctx context.Context) error {
	return l.pg.crash(func() { sleep(ctx, l.opts.RestartAfter) })
}

// serve puts a handler on a free port on this computer.
func (l *Lab) serve(h http.Handler) (url string, err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	s := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	l.web = append(l.web, s)
	go func() { _ = s.Serve(ln) }() // returns when Stop closes it
	return "http://" + ln.Addr().String(), nil
}

func freeAddr() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("find a free port: %w", err)
	}
	return ln.Addr().String(), ln.Close()
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
