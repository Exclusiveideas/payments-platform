package crashlab

import (
	"errors"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// buildApp returns the path of the app program, freshly built.
func buildApp(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("pg_config"); err != nil {
		t.Skip("PostgreSQL isn't installed")
	}
	app := filepath.Join(t.TempDir(), "app")
	if out, err := exec.Command("go", "build", "-o", app, "payments-platform/cmd/app").CombinedOutput(); err != nil {
		t.Fatalf("build the app: %v\n%s", err, out)
	}
	return app
}

// TestShow does what a visitor does: start a run, crash one of everything, and
// wait for the result.
func TestShow(t *testing.T) {
	s := NewShow(buildApp(t), quiet)
	s.opts.Orders = 60
	defer s.Close()

	if err := s.KillServer(0); !errors.Is(err, ErrNotNow) {
		t.Errorf("crash before a run: got %v, want ErrNotNow", err)
	}
	if first, second := s.Start(), s.Start(); first.Run != 1 || second.Run != 1 {
		t.Errorf("starting twice gave runs %d and %d, want one run", first.Run, second.Run)
	}
	waitFor(t, s, func(st State) bool { return st.CanBreak && st.BankMoved > 0 && st.Servers[1] })
	// The page needs to know which server has an order, to show who dropped it.
	waitFor(t, s, func(st State) bool { return strings.Contains(st.Orders, "c") && strings.Contains(st.AskedBy, "2") })
	if err := s.KillServer(1); err != nil {
		t.Errorf("kill a server: %v", err)
	}
	if err := s.CrashDatabase(); err != nil {
		t.Errorf("crash the database: %v", err)
	}
	waitFor(t, s, func(st State) bool { return !st.Database })
	if err := s.CrashDatabase(); !errors.Is(err, ErrAlreadyDown) {
		t.Errorf("crash it while it's down: got %v, want ErrAlreadyDown", err)
	}

	end := waitFor(t, s, func(st State) bool { return st.Phase == Finished || st.Phase == Failed })
	if end.Phase != Finished || !end.Passed || end.ServerKills != 1 || end.DatabaseCrashes != 1 {
		t.Errorf("result = %+v", end)
	}
	if end.Twice != 0 || strings.Trim(end.Orders, "sd") != "" || strings.Contains(end.AskedBy, "0") {
		t.Errorf("at the end: %d charged twice, orders %s, asked by %s", end.Twice, end.Orders, end.AskedBy)
	}
	if end.BankMoved == 0 || end.BankMoved != end.BooksSay {
		t.Errorf("bank moved %d, books say %d", end.BankMoved, end.BooksSay)
	}
}

func waitFor(t *testing.T, s *Show, done func(State) bool) State {
	t.Helper()
	for start := time.Now(); time.Since(start) < time.Minute; time.Sleep(20 * time.Millisecond) {
		if st := s.State(); done(st) {
			return st
		}
	}
	t.Fatalf("gave up waiting: %+v", s.State())
	return State{}
}
