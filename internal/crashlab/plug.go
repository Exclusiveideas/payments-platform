package crashlab

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"payments-platform/internal/db"
	"payments-platform/internal/fakebank"
	"payments-platform/internal/merchants"
)

// Plugs gives each visitor one payment of their own, and the plug of the server
// that handles it.
//
// Everything is real except the bank: the payment goes through a copy of the app
// with its own database, and pulling the plug kills that copy without warning.
// A second copy then finishes the payment. The visitors share one PostgreSQL,
// where each gets a separate database.
type Plugs struct {
	app    string
	log    *slog.Logger
	ctx    context.Context
	cancel context.CancelFunc
	open   sync.WaitGroup

	ready  sync.Mutex // guards the next four, while the first visitor sets them up
	dir    string
	pg     *postgres
	admin  *pgxpool.Pool
	apiKey string

	mu   sync.Mutex // guards byID
	byID map[string]*plug
}

const (
	maxPlugs = 6 // visitors at the same time

	// How long each part of a payment takes. Slow enough to watch and to aim at.
	plugSend  = 1200 * time.Millisecond // from the phone to us
	plugThere = 1800 * time.Millisecond // from us to the bank
	plugBack  = 3200 * time.Millisecond // from the bank back to us, after the money has moved

	plugTimeout = plugThere + plugBack + 500*time.Millisecond
	plugBorrow  = plugTimeout + 500*time.Millisecond
	plugSpare   = 2 * time.Second // how long after the first server dies the second one starts

	plugLimit = time.Minute
	plugKeep  = 10 * time.Second // how long a finished payment can still be read

	plugAmount   = 2_450_000 // kobo
	plugTemplate = "plug"    // the database that each visitor gets a copy of
)

// Errors that visitors can see.
var (
	ErrPlugsBusy = errors.New("every plug is in use right now, please try again in a few seconds")
	ErrNoPlug    = errors.New("this payment is over, please start a new one")
)

// Stage is how far a payment has got.
type Stage string

// The stages, in order.
const (
	StageSending Stage = "sending" // on its way to us, and nothing is saved
	StageSaved   Stage = "saved"   // in our database, and the bank hasn't taken any money
	StageCharged Stage = "charged" // the bank has taken the money, and our books don't say so
	StageWritten Stage = "written" // in our books
	StageFailed  Stage = "failed"  // the demo itself went wrong
)

// PlugState is what the page shows.
type PlugState struct {
	Stage Stage `json:"stage"`
	// PulledAt is the stage the payment had reached when its server died, or "".
	PulledAt Stage `json:"pulled_at"`
	Spare    bool  `json:"spare"`    // the second server is running
	TakenBy  int   `json:"taken_by"` // the server that last set off for the bank: 1, 2, or 0 for none
	Asked    int   `json:"asked"`    // questions that reached the bank
	Charges  int   `json:"charges"`  // times the bank took money
}

type plug struct {
	bank *fakebank.Server
	road *road
	pool *pgxpool.Pool
	died chan struct{} // closed when the plug is pulled

	mu    sync.Mutex
	state PlugState
	first *exec.Cmd
}

// NewPlugs prepares the plugs. app is the path of the app program.
func NewPlugs(app string, log *slog.Logger) *Plugs {
	ctx, cancel := context.WithCancel(context.Background())
	return &Plugs{app: app, log: log, ctx: ctx, cancel: cancel, byID: map[string]*plug{}}
}

// Close stops every payment and deletes the databases.
func (p *Plugs) Close() {
	p.cancel()
	p.open.Wait()
	p.ready.Lock()
	defer p.ready.Unlock()
	p.tidy()
}

// Open starts a payment and returns its id.
func (p *Plugs) Open(ctx context.Context) (id string, err error) {
	id, v := rand.Text(), &plug{died: make(chan struct{}), state: PlugState{Stage: StageSending}}
	p.mu.Lock()
	if len(p.byID) >= maxPlugs || p.ctx.Err() != nil {
		p.mu.Unlock()
		return "", ErrPlugsBusy
	}
	p.byID[id] = v
	p.open.Add(1) // before unlocking, so Close waits for it
	p.mu.Unlock()

	// From here on it no longer depends on the visitor's request.
	go func() {
		defer p.open.Done()
		if err := p.play(v, "plug_"+strings.ToLower(id)); err != nil && p.ctx.Err() == nil {
			p.log.Error("plug failed", "error", err)
			v.mu.Lock()
			v.state.Stage = StageFailed
			v.mu.Unlock()
		}
		sleep(p.ctx, plugKeep)
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.byID, id)
	}()
	return id, ctx.Err()
}

func (p *Plugs) find(id string) (*plug, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if v, ok := p.byID[id]; ok {
		return v, nil
	}
	return nil, ErrNoPlug
}

// State returns the latest picture of one payment.
func (p *Plugs) State(id string) (PlugState, error) {
	v, err := p.find(id)
	if err != nil {
		return PlugState{}, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.state, nil
}

// Pull kills the server that is handling a payment.
func (p *Plugs) Pull(id string) (PlugState, error) {
	v, err := p.find(id)
	if err != nil {
		return PlugState{}, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.state.PulledAt != "" {
		return v.state, ErrAlreadyDown
	}
	if v.first == nil || v.state.Stage == StageFailed {
		return v.state, ErrNotNow
	}
	// Nothing can change our books after this, so what we see next is exactly
	// where the payment was when its server died.
	if err := v.first.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return v.state, err
	}
	v.look(p.ctx)
	v.state.PulledAt = v.state.Stage
	close(v.died)
	return v.state, nil
}

// play takes one payment from the visitor's phone to the books.
func (p *Plugs) play(v *plug, database string) error {
	ctx, cancel := context.WithTimeout(p.ctx, plugLimit)
	defer cancel()
	if err := p.prepare(ctx, database); err != nil {
		return err
	}
	defer func() {
		// ctx may be over by now, and this must still happen.
		if _, err := p.admin.Exec(context.WithoutCancel(ctx), "drop database if exists "+database+" with (force)"); err != nil {
			p.log.Error("drop a visitor's database", "error", err)
		}
	}()

	var err error
	if v.bank, err = fakebank.New(fakebank.Options{}); err != nil {
		return err
	}
	v.road = newRoad(v.bank.Handler())
	v.road.there, v.road.back = plugThere, plugBack
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	bankServer := &http.Server{Handler: v.road, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = bankServer.Serve(ln) }() // returns at the Close below
	defer func() { _ = bankServer.Close() }()

	url := p.pg.url(database)
	pool, err := pgxpool.New(ctx, url+"?pool_max_conns=1")
	if err != nil {
		return err
	}
	defer pool.Close()

	var servers sync.WaitGroup
	defer servers.Wait()
	defer cancel() // kills the servers
	start := func(number int) (*exec.Cmd, string, error) {
		addr, err := freeAddr()
		if err != nil {
			return nil, "", err
		}
		c := exec.CommandContext(ctx, p.app)
		// Only these settings: the copies must never see the real ones.
		c.Env = []string{
			"ADDR=" + addr, "DATABASE_URL=" + url + "?pool_max_conns=4", "WORKERS=1",
			"BANK_URL=" + roadFor("http://"+ln.Addr().String(), number), "BANK_TIMEOUT=" + plugTimeout.String(),
			"SHOP_TIMEOUT=500ms", "JOB_BORROW=" + plugBorrow.String(),
		}
		if err := c.Start(); err != nil {
			return nil, "", err
		}
		servers.Go(func() { _ = c.Wait() })
		return c, addr, nil
	}
	first, addr, err := start(1)
	if err != nil {
		return err
	}
	v.mu.Lock()
	v.pool, v.first = pool, first
	v.mu.Unlock()

	spare := make(chan string, 1) // the second server's address
	go func() {
		defer close(spare)
		select {
		case <-ctx.Done():
			return
		case <-v.died:
		}
		sleep(ctx, plugSpare)
		if _, addr, err := start(2); err == nil && ctx.Err() == nil {
			spare <- addr
			v.mu.Lock()
			defer v.mu.Unlock()
			v.state.Spare = true
		}
	}()

	// The phone keeps sending the same order until a server says it's saved.
	sleep(ctx, plugSend)
	client := &http.Client{Timeout: time.Second}
	sent := false
	for ctx.Err() == nil {
		if !sent {
			select {
			case second, ok := <-spare:
				if ok {
					addr = second
				}
			default:
			}
			_, err := postOrder(ctx, client, addr, p.apiKey, "order-1", plugAmount, goodCard)
			sent = err == nil
		}
		v.mu.Lock()
		v.look(ctx)
		stage, pulled := v.state.Stage, v.state.PulledAt != ""
		v.mu.Unlock()
		if stage == StageWritten && !pulled {
			// Leave the plug in for a moment. Pulling it now changes nothing,
			// and visitors should be able to see that.
			select {
			case <-ctx.Done():
			case <-v.died:
			case <-time.After(3 * time.Second):
			}
			return nil
		}
		if stage == StageWritten {
			return nil
		}
		sleep(ctx, 100*time.Millisecond)
	}
	return fmt.Errorf("payment not finished: %w", ctx.Err())
}

// look updates the picture. The caller holds v.mu.
func (v *plug) look(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	var saved, written bool
	if err := v.pool.QueryRow(ctx, `select count(*) > 0, coalesce(bool_or(status = 'succeeded'), false) from payments`).
		Scan(&saved, &written); err != nil {
		return // keep the last picture
	}
	r := v.bank.Report()
	v.state.TakenBy = v.road.askedBy()[plugAmount]
	v.state.Charges, v.state.Asked = len(r.Charges), len(r.Charges)+r.Repeats
	switch {
	case written:
		v.state.Stage = StageWritten
	case v.state.Charges > 0:
		v.state.Stage = StageCharged
	case saved:
		v.state.Stage = StageSaved
	}
}

// prepare makes a database for one visitor. The first visitor also waits for
// PostgreSQL to start.
func (p *Plugs) prepare(ctx context.Context, database string) error {
	p.ready.Lock()
	defer p.ready.Unlock()
	if p.admin == nil {
		if err := p.startDatabase(ctx); err != nil {
			p.tidy()
			return err
		}
	}
	_, err := p.admin.Exec(ctx, "create database "+database+" template "+plugTemplate)
	if err != nil && ctx.Err() == nil && p.admin.Ping(ctx) != nil {
		p.tidy() // PostgreSQL has died, so the next visitor starts a new one
	}
	return err
}

func (p *Plugs) startDatabase(ctx context.Context) (err error) {
	if p.dir, err = os.MkdirTemp("", "plugs"); err != nil {
		return err
	}
	if p.pg, err = startPostgres(p.dir); err != nil {
		return err
	}
	admin, err := pgxpool.New(p.ctx, p.pg.url("postgres"))
	if err != nil {
		return err
	}
	if _, err := admin.Exec(ctx, "create database "+plugTemplate); err != nil {
		admin.Close()
		return err
	}
	template, err := db.Open(ctx, p.pg.url(plugTemplate))
	if err != nil {
		admin.Close()
		return err
	}
	_, p.apiKey, err = merchants.Create(ctx, template, "Ada's Shoes")
	template.Close() // a database in use can't be copied
	if err != nil {
		admin.Close()
		return err
	}
	p.admin = admin
	return nil
}

// tidy stops PostgreSQL and deletes its files. The caller holds p.ready.
func (p *Plugs) tidy() {
	if p.admin != nil {
		p.admin.Close()
	}
	if p.pg != nil {
		p.pg.stop()
	}
	if p.dir != "" {
		_ = os.RemoveAll(p.dir)
	}
	p.admin, p.pg, p.dir = nil, nil, ""
}
