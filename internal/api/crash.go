package api

import (
	"net/http"

	"payments-platform/internal/crashlab"
)

// The home page gives each visitor one payment, and a plug to pull under it.

func (s *Server) openPlug(w http.ResponseWriter, r *http.Request) {
	id, err := s.Plugs.Open(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *Server) plugState(w http.ResponseWriter, r *http.Request) {
	s.sendPlug(w, r, s.Plugs.State)
}

func (s *Server) pullPlug(w http.ResponseWriter, r *http.Request) {
	s.sendPlug(w, r, s.Plugs.Pull)
}

func (s *Server) sendPlug(w http.ResponseWriter, r *http.Request, do func(id string) (crashlab.PlugState, error)) {
	state, err := do(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, http.StatusOK, state)
}

// The "crash it" page is open to everyone. A visitor can start a run and choose
// what to crash, and nothing else.

func (s *Server) crashState(w http.ResponseWriter, _ *http.Request) {
	s.send(w, http.StatusOK, s.Crash.State())
}

func (s *Server) startCrashRun(w http.ResponseWriter, _ *http.Request) {
	s.send(w, http.StatusOK, s.Crash.Start())
}

func (s *Server) crashSomething(w http.ResponseWriter, r *http.Request) {
	crashes := map[string]func() error{"database": s.Crash.CrashDatabase}
	for i, name := range [crashlab.Servers]string{"server-1", "server-2", "server-3"} {
		crashes[name] = func() error { return s.Crash.KillServer(i) }
	}
	crash, ok := crashes[r.PathValue("what")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := crash(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.send(w, http.StatusOK, s.Crash.State())
}
