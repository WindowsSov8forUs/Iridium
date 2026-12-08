package server

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/session"
)

// shellRoutes: command lines run at a session's machine and folder, without its agent (docs/api.md
// "命令"). Only panels and 本机: a Bot asks agents, it does not run commands.
func (s *Server) shellRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/internal/sessions/{id}/shell", s.manages(s.use(s.shellRun)))
	mux.HandleFunc("GET /v1/internal/shell/{run}", s.shellers(s.shellRead))
	mux.HandleFunc("DELETE /v1/internal/shell/{run}", s.shellers(s.shellStop))
	// The old way to a command line at a computer, run to its end outside a terminal: gone (kumo,
	// 2026-12-07). ir sh runs it in a terminal (terms/run), and where none opens (an older
	// Iridium there; Windows: ir cmd, ir ps), the same way.
	mux.HandleFunc("POST /v1/internal/computers/{id}/shell", func(w http.ResponseWriter, r *http.Request) {
		refuse(w, http.StatusGone, "gone", "no longer supported: use ir sh <computer>[:dir] -- <line>")
	})
}

// shellers lets through who runs or reads command lines: the host, a login of ir_web not a guest (its
// session's $), an agent of a non-guest's turn (ir sh).
func (s *Server) shellers(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c := callerOf(r); !c.Host() && !c.Web() && !c.agent && c.session == "" || !s.nonGuest(c) {
			forbid(w, errors.New("command lines are the host's, ir_web's and agents'"))
			return
		}
		h(w, r)
	}
}

const ndjson = "application/x-ndjson"

func (s *Server) shellRun(w http.ResponseWriter, r *http.Request) {
	var req api.ShellRun
	if !readJSON(w, r, &req) {
		return
	}
	ctx, cancel := agentCtx(r)
	defer cancel()
	st, err := s.ss.Shell(ctx, r.PathValue("id"), req.Line, req.Cwd)
	if err != nil {
		s.shellError(w, err)
		return
	}
	reply(w, http.StatusOK, st)
}

func (s *Server) shellRead(w http.ResponseWriter, r *http.Request) {
	from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	out, err := s.m.ShellRead(r.PathValue("run"), max(0, from))
	if err != nil {
		s.shellError(w, err)
		return
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) shellStop(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := agentCtx(r)
	defer cancel()
	if err := s.m.ShellStop(ctx, r.PathValue("run")); errors.Is(err, session.ErrNoRun) {
		s.shellError(w, err) // 422, as GET of one not there (it was a 500)
	} else {
		s.settle(w, err)
	}
}

func (s *Server) shellError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, session.ErrNoRun), errors.Is(err, fs.ErrNotExist), wire.IsCode(err, wire.CodeNotFound):
		refuse(w, http.StatusUnprocessableEntity, "no_such_path", err.Error())
	case errors.Is(err, session.ErrNoShell):
		refuse(w, http.StatusForbidden, "no_shell", err.Error())
	case errors.Is(err, session.ErrOffline):
		fail(w, http.StatusConflict, err.Error())
	case errors.As(err, new(*wire.Error)):
		fail(w, http.StatusBadRequest, err.Error())
	default:
		s.error(w, err)
	}
}

// roughly is d as a person says it: 40s, 12m, 3h, 2d.
func roughly(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}
