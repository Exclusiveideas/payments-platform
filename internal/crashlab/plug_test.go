package crashlab

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// TestPlugs pulls the plug at every stage of a payment. The customer must be
// charged once each time. All the payments run together, as visitors do.
func TestPlugs(t *testing.T) {
	p := NewPlugs(buildApp(t), quiet)
	t.Cleanup(p.Close) // after the payments below, which run in parallel

	for _, c := range []struct {
		name  string
		pull  Stage // "" to leave the plug in
		asked int
	}{
		{"before it arrives", StageSending, 1},
		{"before the bank", StageSaved, 1},
		{"after the bank", StageCharged, 2},
		{"when it's done", StageWritten, 1},
		{"never", "", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			id, err := p.Open(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if c.pull != "" {
				waitForPlug(t, p, id, c.pull)
				st, err := p.Pull(id)
				for errors.Is(err, ErrNotNow) { // the first server isn't up yet
					time.Sleep(10 * time.Millisecond)
					st, err = p.Pull(id)
				}
				if err != nil || st.PulledAt != c.pull {
					t.Errorf("pull: %+v, %v", st, err)
				}
				if _, err := p.Pull(id); !errors.Is(err, ErrAlreadyDown) {
					t.Errorf("second pull: got %v, want ErrAlreadyDown", err)
				}
			}
			end := waitForPlug(t, p, id, StageWritten)
			if c.pull != "" && c.pull != StageWritten && end.TakenBy != 2 {
				t.Errorf("server %d finished it, want the second one", end.TakenBy)
			}
			if end.Charges != 1 || end.Asked != c.asked || end.PulledAt != c.pull {
				t.Errorf("result = %+v, want 1 charge and %d questions", end, c.asked)
			}
		})
	}
}

func TestPlugsLimits(t *testing.T) {
	p := NewPlugs(buildApp(t), quiet)
	if _, err := p.State("nobody"); !errors.Is(err, ErrNoPlug) {
		t.Errorf("unknown id: got %v, want ErrNoPlug", err)
	}
	ids := make([]string, maxPlugs)
	for i := range ids {
		var err error
		if ids[i], err = p.Open(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Open(context.Background()); !errors.Is(err, ErrPlugsBusy) {
		t.Errorf("one too many: got %v, want ErrPlugsBusy", err)
	}
	waitForPlug(t, p, ids[0], StageSaved)
	dir := p.dir
	p.Close()
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("files left behind after Close: %v", err)
	}
}

func waitForPlug(t *testing.T, p *Plugs, id string, want Stage) PlugState {
	t.Helper()
	for start := time.Now(); time.Since(start) < 40*time.Second; time.Sleep(10 * time.Millisecond) {
		st, err := p.State(id)
		if err != nil || st.Stage == StageFailed {
			t.Fatalf("waiting for %s: %+v, %v", want, st, err)
		}
		if st.Stage == want {
			return st
		}
	}
	t.Fatalf("never got to %s", want)
	return PlugState{}
}
