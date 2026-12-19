package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// sessionRoutes: a session's model, mode, effort, ultracode, preset, what an app attaches to its
// page, its queue and its "always allow" rules (docs/api.md "会话设置", "待发队列").
func (s *Server) sessionRoutes(mux *http.ServeMux) {
	// What a caller may use: what it sees (perms.go).
	mux.HandleFunc("PATCH /v1/internal/sessions/{id}", s.steers(s.sessionPatch))
	mux.HandleFunc("PUT /v1/internal/sessions/{id}/model", s.steers(s.setModel))
	mux.HandleFunc("PUT /v1/internal/sessions/{id}/mode", s.steers(s.setMode))
	mux.HandleFunc("PUT /v1/internal/sessions/{id}/effort", s.steers(s.setEffort))
	mux.HandleFunc("PUT /v1/internal/sessions/{id}/ultracode", s.steers(s.setUltracode))
	mux.HandleFunc("PUT /v1/internal/sessions/{id}/preset", s.steers(s.setPreset))
	mux.HandleFunc("GET /v1/internal/sessions/{id}/presets", s.presets)
	mux.HandleFunc("PUT /v1/internal/sessions/{id}/attach/{place}", s.use(s.attach))
	mux.HandleFunc("DELETE /v1/internal/sessions/{id}/attach/{place}", s.use(s.attach))
	mux.HandleFunc("POST /v1/internal/sessions/{id}/continue", s.steers(s.inGuestTurn(s.continueQueue)))
	mux.HandleFunc("POST /v1/internal/sessions/{id}/queue/{input}/steer", s.steers(s.inGuestTurn(s.steer)))
	mux.HandleFunc("GET /v1/internal/sessions/{id}/rules", s.rules)
	mux.HandleFunc("DELETE /v1/internal/sessions/{id}/rules", s.use(s.clearRules))
	s.shellRoutes(mux)
}

func (s *Server) settle(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		s.fault(w, r, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// sessionPatch renames, archives (or restores), pins, tags, moves or takes out from under its
// launcher session {id} (a channel: Satori's channel.update). A session is no channel: these are
// its row's in the list.
func (s *Server) sessionPatch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, is := s.ch.Channel(id); is {
		refuse(w, http.StatusUnprocessableEntity, "no_such_session", "a channel: channel.update")
		return
	}
	var p api.SessionPatch
	if !readJSON(w, r, &p) {
		return
	}
	p.ByAgent = false
	if p.Workspace != nil && *p.Workspace < 0 {
		refuse(w, http.StatusBadRequest, "bad_request", "workspace")
		return
	}
	ctx, cancel := agentCtx(r)
	defer cancel()
	if err := s.patchAs(ctx, callerOf(r), id, p); err != nil {
		if errors.Is(err, store.ErrUserNamed) || errors.Is(err, store.ErrNoWorkspace) {
			s.discoverError(w, err) // its row's own: 409, 422
		} else {
			s.error(w, r, err)
		}
		return
	}
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

func agentCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 30*time.Second)
}

func (s *Server) setModel(w http.ResponseWriter, r *http.Request) {
	var req api.SetModel
	if !readJSON(w, r, &req) {
		return
	}
	ctx, cancel := agentCtx(r)
	defer cancel()
	id := r.PathValue("id")
	if err := s.ss.SetModel(ctx, id, req.Model); err != nil {
		if errors.Is(err, agent.ErrNoDefaultModel) {
			refuse(w, http.StatusBadRequest, "no_default_model", err.Error())
		} else {
			s.fault(w, r, err)
		}
		return
	}
	result := map[string]any{"ok": true}
	if st, err := s.ss.State(id); err == nil && st.ModelWait != "" {
		result["modelWait"] = st.ModelWait
	}
	reply(w, http.StatusOK, result)
}

func (s *Server) setMode(w http.ResponseWriter, r *http.Request) {
	var req api.SetMode
	if !readJSON(w, r, &req) {
		return
	}
	// A guest: a mode that asks or is stricter (guestcan.go).
	if !s.nonGuestAt(callerOf(r), r.PathValue("id")) {
		if err := s.guestSetMode(r.PathValue("id"), req.Mode); err != nil {
			s.error(w, r, err)
			return
		}
	}
	ctx, cancel := agentCtx(r)
	defer cancel()
	s.settle(w, r, s.ss.SetMode(ctx, r.PathValue("id"), req.Mode))
}

func (s *Server) setPreset(w http.ResponseWriter, r *http.Request) {
	var req api.SetPreset
	if !readJSON(w, r, &req) {
		return
	}
	ctx, cancel := agentCtx(r)
	defer cancel()
	s.settle(w, r, s.ss.SetPreset(ctx, r.PathValue("id"), req.Preset))
}

// presets are the agent presets the session may run with: those its agent registers where it runs.
func (s *Server) presets(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := agentCtx(r)
	defer cancel()
	l, err := s.ss.SessionPresets(ctx, r.PathValue("id"))
	if err != nil {
		s.fault(w, r, err)
		return
	}
	reply(w, http.StatusOK, l)
}

func (s *Server) setEffort(w http.ResponseWriter, r *http.Request) {
	var req api.SetEffort
	if !readJSON(w, r, &req) {
		return
	}
	ctx, cancel := agentCtx(r)
	defer cancel()
	s.settle(w, r, s.ss.SetEffort(ctx, r.PathValue("id"), req.Effort))
}

func (s *Server) setUltracode(w http.ResponseWriter, r *http.Request) {
	var req api.SetUltracode
	if !readJSON(w, r, &req) {
		return
	}
	ctx, cancel := agentCtx(r)
	defer cancel()
	s.settle(w, r, s.ss.SetUltracode(ctx, r.PathValue("id"), req.Ultracode))
}

// attach puts an app's Satori elements at a place on the session's page (DELETE, or empty content:
// takes them away); a button pressed in them comes to the app as interaction/button. Apps only:
// not a person's page, the host, nor an agent's ir (an executor's plugin attaches through its
// connection).
func (s *Server) attach(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.App == "" || c.Web() || c.Host() || c.socket || c.agent || c.session != "" || s.isLinkCaller(c) {
		refuse(w, http.StatusForbidden, "no_permission", "only apps can attach to a session's page on "+s.ownName())
		return
	}
	var content map[string]string
	if r.Method == http.MethodPut {
		var req api.Attach
		if !readJSON(w, r, &req) {
			return
		}
		var err error
		if content, err = session.AttachContent(req.Content); err != nil {
			s.fault(w, r, err)
			return
		}
	}
	id := r.PathValue("id")
	if ref, ok := s.m.SessionID(id); ok {
		id = ref
	}
	s.settle(w, r, s.m.Attach(id, session.FromApp(c.App), r.PathValue("place"), content))
}

func (s *Server) continueQueue(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := agentCtx(r)
	defer cancel()
	s.settle(w, r, s.ss.Continue(ctx, r.PathValue("id")))
}

func (s *Server) steer(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := agentCtx(r)
	defer cancel()
	s.settle(w, r, s.ss.Steer(ctx, r.PathValue("id"), r.PathValue("input")))
}

func (s *Server) rules(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := agentCtx(r)
	defer cancel()
	l, err := s.ss.Rules(ctx, r.PathValue("id"))
	if err != nil {
		s.fault(w, r, err)
		return
	}
	reply(w, http.StatusOK, l)
}

func (s *Server) clearRules(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := agentCtx(r)
	defer cancel()
	s.settle(w, r, s.ss.ClearRules(ctx, r.PathValue("id")))
}
