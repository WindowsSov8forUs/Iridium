package server

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/session"
)

// shellRoutes: command lines run at a session's machine and folder, without its agent (docs/api.md
// "命令"). Only panels and 本机: a Bot asks agents, it does not run commands.
func (s *Server) shellRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/internal/sessions/{id}/shell", s.shellsAt(s.use(s.shellRun)))
	mux.HandleFunc("GET /v1/internal/shell/{run}", s.shellers(s.shellRead))
	mux.HandleFunc("DELETE /v1/internal/shell/{run}", s.shellers(s.shellStop))
}

// nonGuestOnID lets h through for one not a guest at session {id} (nonGuestAt: another
// Iridium's at an agent of a channel its link shares too).
func (s *Server) nonGuestOnID(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.nonGuestAt(callerOf(r), r.PathValue("id")) {
			s.error(w, access.ErrManage)
			return
		}
		h(w, r)
	}
}

// shellsAt lets h through for who runs a command line at session {id}'s place: at a computer one
// of its users (usesComputer: kumo #4726, a guest at its own too); at the host one not a guest at
// {id} (nonGuestOnID).
func (s *Server) shellsAt(h http.HandlerFunc) http.HandlerFunc {
	host := s.nonGuestOnID(h)
	return func(w http.ResponseWriter, r *http.Request) {
		comp := s.sessionComputer(r.PathValue("id"))
		if comp == "" {
			host(w, r)
			return
		}
		if err := s.usesComputer(callerOf(r), comp); err != nil {
			s.error(w, err)
			return
		}
		h(w, r)
	}
}

// sessionComputer is the computer here session id's folder is at (its command lines run there),
// "" the host's or another Iridium's.
func (s *Server) sessionComputer(id string) string {
	if s.farRuns(id) {
		return ""
	}
	st, err := s.ss.State(id)
	if err != nil || st.Computer == "" {
		return ""
	}
	if info, ok := s.gate().Endpoint(st.Computer); !ok || !s.isComputer(info) {
		return ""
	}
	return st.Computer
}

// shellers lets through who runs or reads command lines: of a run at a computer (the run says it,
// session.Manager.RunComputer) its users, as shellsAt; else the host, a login of this node not a
// guest (its session's $), an agent of a non-guest's turn (ir sh), another Iridium's (a run it
// started at an agent of a channel shared with it: its ID is known to the one who started it
// alone).
func (s *Server) shellers(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r)
		// One at a computer: its users' (shellsAt).
		if comp, _ := s.m.RunComputer(r.PathValue("run")); comp != "" {
			if err := s.usesComputer(c, comp); err != nil {
				s.error(w, err)
				return
			}
			h(w, r)
			return
		}
		if !s.linkRights(c).Bash && (!c.Host() && !c.Web() && !c.agent && c.session == "" || !s.nonGuest(c)) {
			forbid(w, errors.New("command lines are the host's, people's and agents'"))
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
	ctx, cancel := agentCtx(r)
	defer cancel()
	// Where it runs (sessions.Router.ShellRead: the run says its session).
	out, err := s.ss.ShellRead(ctx, "", r.PathValue("run"), max(0, from))
	if err != nil {
		s.shellError(w, err)
		return
	}
	reply(w, http.StatusOK, out)
}

func (s *Server) shellStop(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := agentCtx(r)
	defer cancel()
	if err := s.ss.ShellStop(ctx, "", r.PathValue("run")); errors.Is(err, session.ErrNoRun) {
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
