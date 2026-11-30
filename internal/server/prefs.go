package server

import (
	"errors"
	"net/http"

	"github.com/kumoSleeping/iridium/internal/api"
)

// A person's settings for the page (the sidebar's view: kumo, 2026-11-30): kept by its login, so
// they follow it to every device; the state "prefs" goes up by one as anyone's change, and each
// page asks again for its own. An agent and an app with no login have none: the defaults.

func (s *Server) prefsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/prefs", s.prefsGet)
	mux.HandleFunc("PATCH /v1/internal/prefs", s.prefsPatch)
}

// prefsOwner is whose settings c's are: the host's, a login's; "" for an agent or an app itself.
func prefsOwner(c caller) string {
	if c.byAgent() || (c.Login == "" && !c.Host()) {
		return ""
	}
	return readerOf(c)
}

// prefsOf are member's settings, the defaults filled in.
func (s *Server) prefsOf(member string) api.Prefs {
	var p api.Prefs
	if member != "" {
		p = s.st.Prefs(member)
	}
	if p.Sidebar != api.SidebarFlat {
		p.Sidebar = api.SidebarNested
	}
	return p
}

func (s *Server) prefsGet(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusOK, s.prefsOf(prefsOwner(callerOf(r))))
}

func (s *Server) prefsPatch(w http.ResponseWriter, r *http.Request) {
	var req api.PrefsPatch
	if !readJSON(w, r, &req) {
		return
	}
	member := prefsOwner(callerOf(r))
	if member == "" {
		forbid(w, errors.New("an agent or an app has no settings of its own"))
		return
	}
	p := s.prefsOf(member)
	if req.Sidebar != nil {
		if *req.Sidebar != api.SidebarNested && *req.Sidebar != api.SidebarFlat {
			refuse(w, http.StatusBadRequest, "bad_request", "sidebar: nested or flat")
			return
		}
		p.Sidebar = *req.Sidebar
	}
	if err := s.st.SetPrefs(member, p); err != nil {
		s.fault(w, err)
		return
	}
	s.hub.Set("prefs", s.prefsSeq.Add(1))
	reply(w, http.StatusOK, p)
}
