package crashlab

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"payments-platform/internal/bank"
)

// Show lets visitors break a lab from a web page. There is one run at a time,
// and everyone watches the same one. That also limits what visitors can cost us.
type Show struct {
	opts   Options
	log    *slog.Logger
	ctx    context.Context
	cancel context.CancelFunc
	runs   sync.WaitGroup

	mu      sync.Mutex // guards everything below
	state   State
	lab     *Lab      // nil unless the state is Running
	started time.Time // when the state became Running
}

// Phase is where a run has got to.
type Phase string

// The phases, in order.
const (
	Idle     Phase = "idle" // nobody has started a run yet
	Starting Phase = "starting"
	Running  Phase = "running"
	Finished Phase = "finished"
	Failed   Phase = "failed" // the lab itself went wrong, so there's no result
)

// State is what the page shows.
type State struct {
	Run   int   `json:"run"`
	Phase Phase `json:"phase"`
	// Orders has one letter per order: "." not saved yet, "p" pending,
	// "c" charged by the bank but not in our books yet, "u" unknown,
	// "s" succeeded, "d" declined.
	Orders string `json:"orders"`
	// AskedBy has one digit per order: the server that last asked the bank
	// about it, counted from 1, or "0" if none has.
	AskedBy         string        `json:"asked_by"`
	Twice           int           `json:"twice"`      // orders that the bank has charged more than once
	BankMoved       int64         `json:"bank_moved"` // kobo, from the bank's records: charges minus refunds
	BooksSay        int64         `json:"books_say"`  // kobo, from our books
	Servers         [Servers]bool `json:"servers"`    // true when up
	Database        bool          `json:"database"`   // true when up
	CanBreak        bool          `json:"can_break"`
	ServerKills     int           `json:"server_kills"`
	DatabaseCrashes int           `json:"database_crashes"`
	Passed          bool          `json:"passed"`
	Checks          []Check       `json:"checks"`
	Repeats         int           `json:"repeats"` // times the bank was asked again and moved nothing
}

const (
	breakFor = 40 * time.Second // then visitors must let the run finish
	runLimit = 3 * time.Minute
)

// ErrNotNow means there is nothing to break at the moment.
var ErrNotNow = errors.New("you can only crash things while orders are coming in")

// NewShow prepares a show. app is the path of the app program.
func NewShow(app string, log *slog.Logger) *Show {
	ctx, cancel := context.WithCancel(context.Background())
	return &Show{
		log: log, ctx: ctx, cancel: cancel, state: State{Phase: Idle, Checks: []Check{}},
		// Slow enough to watch, with about a dozen payments at the bank at any time.
		opts: Options{
			App: app, Orders: 300, Shoppers: 20, Pause: 5 * time.Second, BankDelay: 2400 * time.Millisecond,
			BankTimeout: 2800 * time.Millisecond, BorrowFor: 3500 * time.Millisecond, RestartAfter: 4 * time.Second,
		},
	}
}

// Close stops the current run and deletes its lab.
func (s *Show) Close() {
	s.cancel()
	s.runs.Wait()
}

// State returns the latest picture.
func (s *Show) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// Start begins a run, or does nothing if one is already going.
func (s *Show) Start() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	busy := s.state.Phase == Starting || s.state.Phase == Running
	if !busy && s.ctx.Err() == nil {
		s.state = State{Run: s.state.Run + 1, Phase: Starting, Checks: []Check{}}
		s.runs.Go(s.run)
	}
	return s.state
}

func (s *Show) run() {
	ctx, cancel := context.WithTimeout(s.ctx, runLimit)
	defer cancel()
	report, err := s.play(ctx)
	if err != nil {
		s.log.Error("crash page run failed", "error", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.CanBreak = false
	if err != nil {
		s.state.Phase = Failed
		return
	}
	s.state.Phase, s.state.Passed = Finished, report.Passed()
	s.state.Checks, s.state.Repeats = report.Checks, report.BankRepeats
}

func (s *Show) play(ctx context.Context) (Report, error) {
	lab, err := Start(ctx, s.opts)
	defer lab.Stop()
	if err != nil {
		return Report{}, fmt.Errorf("start: %w", err)
	}
	s.mu.Lock()
	s.lab, s.started, s.state.Phase = lab, time.Now(), Running
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.lab = nil
	}()

	watchCtx, stopWatching := context.WithCancel(ctx)
	var watching sync.WaitGroup
	watching.Go(func() {
		for watchCtx.Err() == nil {
			s.look(watchCtx, lab)
			sleep(watchCtx, 250*time.Millisecond)
		}
	})
	_, err = lab.SendOrders(ctx)
	if err == nil {
		err = lab.WaitUntilDone(ctx)
	}
	stopWatching()
	watching.Wait()
	if err != nil {
		return Report{}, err
	}
	s.look(ctx, lab)
	return lab.Check(ctx)
}

// look updates the picture. While the database is down we can't read our books,
// so they stay as they were. The bank's side carries on.
func (s *Show) look(ctx context.Context, lab *Lab) {
	orders, books, err := lab.readBooks(ctx)
	bankSays := lab.bank.Report()
	charged := map[int64]int{} // amount -> how many times money moved
	for _, c := range bankSays.Charges {
		if c.Result == bank.Approved {
			charged[c.Amount]++
		}
	}
	askedBy := lab.road.askedBy()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.state.BooksSay = books
	} else {
		orders = s.state.Orders
	}
	letters, digits := []byte(orders), make([]byte, len(orders))
	s.state.Twice = 0
	for i := range letters {
		amount := amountOf(i + 1)
		digits[i] = byte('0' + askedBy[amount])
		if (letters[i] == 'p' || letters[i] == 'u') && charged[amount] > 0 {
			letters[i] = 'c'
		}
		if charged[amount] > 1 {
			s.state.Twice++
		}
	}
	s.state.Orders, s.state.AskedBy, s.state.BankMoved = string(letters), string(digits), moved(bankSays)
	for i, server := range lab.servers {
		s.state.Servers[i] = server.up()
	}
	s.state.Database = lab.pg.up()
	s.state.CanBreak = time.Since(s.started) < breakFor
}

func (l *Lab) readBooks(ctx context.Context) (orders string, books int64, err error) {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	letters := make([]byte, l.opts.Orders)
	for i := range letters {
		letters[i] = '.'
	}
	// One snapshot, so the orders and the books show the same moment.
	err = pgx.BeginTxFunc(ctx, l.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, booked).Scan(&books); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `select idempotency_key, status from payments`)
		if err != nil {
			return err
		}
		var key, status string
		_, err = pgx.ForEachRow(rows, []any{&key, &status}, func() error {
			order, err := strconv.Atoi(key)
			if err != nil {
				return err
			}
			letters[order-1] = status[0]
			return nil
		})
		return err
	})
	return string(letters), books, err
}

// KillServer kills one of the servers, counted from 0.
func (s *Show) KillServer(i int) error {
	lab, err := s.breakable()
	if err != nil {
		return err
	}
	if i < 0 || i >= Servers {
		return ErrNotNow
	}
	if !lab.KillServer(i) {
		return ErrAlreadyDown
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.ServerKills++
	s.state.Servers[i] = false
	return nil
}

// CrashDatabase crashes the database, and returns without waiting for it to come back.
func (s *Show) CrashDatabase() error {
	lab, err := s.breakable()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lab != lab {
		return ErrNotNow // the run ended just now
	}
	if !lab.pg.claim() {
		return ErrAlreadyDown
	}
	s.state.DatabaseCrashes++
	s.state.Database = false
	s.runs.Go(func() {
		if err := lab.crashClaimed(s.ctx); err != nil {
			s.log.Error("crash page database", "error", err)
		}
	})
	return nil
}

func (s *Show) breakable() (*Lab, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lab == nil || time.Since(s.started) >= breakFor {
		return nil, ErrNotNow
	}
	return s.lab, nil
}
