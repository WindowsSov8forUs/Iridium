package server

import (
	"math/rand/v2"
	"net/http"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/store"
)

// namePoolLowWater triggers a one-shot low-pool notice on a newly created agent's next turn.
const namePoolLowWater = 5

func (s *Server) namePoolRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/utils/names", s.nonGuestOr(s.namePoolAllowed, s.getNamePool))
	mux.HandleFunc("POST /v1/internal/utils/names", s.nonGuestOr(s.namePoolAllowed, s.addNamePool))
	mux.HandleFunc("DELETE /v1/internal/utils/names", s.nonGuestOr(s.namePoolAllowed, s.removeNamePool))
}

// namePoolAllowed grants a linked peer with Bash rights access to this node's name pool via the
// existing Link chain (the same grant required to pull agents or use this node's host).
func (s *Server) namePoolAllowed(c caller, _ *http.Request) bool {
	return s.linkRights(c).Bash
}

// nodeNamePool forwards /v1/internal/utils/names?node=<node> to a linked Iridium via nodeSend.
// Returns true when handled (forwarded or rejected).
func (s *Server) nodeNamePool(w http.ResponseWriter, r *http.Request) bool {
	node := strings.TrimSpace(r.URL.Query().Get("node"))
	if node == "" {
		return false
	}
	app, err := s.nodeRef(node)
	if placeError(w, err) {
		return true
	}
	if app == "" {
		return false
	}
	q := r.URL.Query()
	q.Del("node")
	r.URL.RawQuery = q.Encode()
	s.nodeSend(w, r, app, "/v1/internal/utils/names", nil, nil)
	return true
}

func (s *Server) namePoolView() (api.NamePool, error) {
	entries, err := s.st.NamePool()
	if err != nil {
		return api.NamePool{}, err
	}
	activeRows, err := s.st.ActiveNames()
	if err != nil {
		return api.NamePool{}, err
	}
	type holder struct {
		session string
		agent   api.Agent
		model   string
		color   api.Color
	}
	activeByName := map[string]holder{}
	for _, a := range activeRows {
		k := strings.ToLower(strings.TrimSpace(a.Name))
		if k == "" {
			continue
		}
		h := holder{}
		if sid, ok := s.sessionOf(a.Member); ok {
			h.session = sid
			if st, err := s.ss.State(sid); err == nil {
				h.agent, h.model, h.color = st.Agent, st.Model, st.Color
			}
		}
		activeByName[k] = h
	}
	out := api.NamePool{Node: s.ownName(), Entries: make([]api.NamePoolEntry, 0, len(entries))}
	for _, e := range entries {
		item := api.NamePoolEntry{
			Name:      e.Name,
			Scopes:    e.Scopes,
			UsedEver:  e.UsedEver,
			CreatedAt: e.CreatedAt,
		}
		if h, ok := activeByName[strings.ToLower(e.Name)]; ok {
			item.Active = true
			item.UsedEver = true
			item.Session = h.session
			item.Agent = h.agent
			item.Model = h.model
			item.Color = h.color
			out.Active++
		} else {
			out.Free++
		}
		out.Entries = append(out.Entries, item)
	}
	out.Total = len(out.Entries)
	return out, nil
}

func (s *Server) getNamePool(w http.ResponseWriter, r *http.Request) {
	if s.nodeNamePool(w, r) {
		return
	}
	view, err := s.namePoolView()
	if err != nil {
		s.error(w, err)
		return
	}
	reply(w, http.StatusOK, view)
}

func (s *Server) addNamePool(w http.ResponseWriter, r *http.Request) {
	if s.nodeNamePool(w, r) {
		return
	}
	var req api.NamePoolAdd
	if !readJSON(w, r, &req) {
		return
	}
	var items []store.NamePoolEntry
	var invalid []string
	collect := func(names, scopes []string) {
		for _, raw := range names {
			n := strings.TrimSpace(raw)
			if n == "" {
				continue
			}
			if !deliver.NickSyntax(n) || deliver.Reserved(n) {
				invalid = append(invalid, n)
				continue
			}
			items = append(items, store.NamePoolEntry{Name: n, Scopes: scopes})
		}
	}
	collect(req.Names, req.Scopes)
	for key, names := range req.Groups {
		collect(names, []string{key})
	}
	if len(items) == 0 && len(invalid) == 0 {
		fail(w, http.StatusBadRequest, "names or groups required")
		return
	}
	added, updated, err := s.st.AddNamePool(items)
	if err != nil {
		s.error(w, err)
		return
	}
	view, err := s.namePoolView()
	if err != nil {
		s.error(w, err)
		return
	}
	reply(w, http.StatusOK, api.NamePoolAddResult{
		Node:    view.Node,
		Added:   added,
		Updated: updated,
		Invalid: invalid,
		Total:   view.Total,
		Free:    view.Free,
	})
}

func (s *Server) removeNamePool(w http.ResponseWriter, r *http.Request) {
	if s.nodeNamePool(w, r) {
		return
	}
	var req api.NamePoolRemove
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Names) == 0 {
		fail(w, http.StatusBadRequest, "names required")
		return
	}
	removed, err := s.st.RemoveNamePool(req.Names)
	if err != nil {
		s.error(w, err)
		return
	}
	view, err := s.namePoolView()
	if err != nil {
		s.error(w, err)
		return
	}
	reply(w, http.StatusOK, api.NamePoolRemoveResult{
		Node:    view.Node,
		Removed: removed,
		Total:   view.Total,
		Free:    view.Free,
	})
}

// assignPoolNameAndColor draws a free scoped name and colour for a newly created channel agent
// when none was explicitly requested, and queues a low-pool reminder if free stock is running low.
func (s *Server) assignPoolNameAndColor(id string, req api.NewSession) {
	if s.st == nil || s.ch == nil {
		return
	}
	picked, remaining, err := s.st.DrawPoolName(string(req.Agent), req.Model)
	if err != nil {
		s.logf("server: draw pool name for %s: %v", id, err)
	} else if picked != "" {
		if err := s.ch.SetName(id, picked); err != nil {
			s.logf("server: set drawn name %q for %s: %v", picked, id, err)
		}
	}
	if s.st.Overlay(id).Color == "" {
		if c := s.pickFreeColor(req.JoinTo); c != "" {
			if err := s.st.SetColor(id, c); err != nil {
				s.logf("server: set auto color %q for %s: %v", c, id, err)
			}
		}
	}
	if err == nil && remaining <= namePoolLowWater && s.relay != nil {
		scope := string(req.Agent)
		if req.Model != "" && scope != "" {
			scope += "/" + req.Model
		}
		s.relay.Note(id, assemble.NamePoolLow(s.ownName(), remaining, scope))
	}
}

func (s *Server) pickFreeColor(ch string) string {
	used := map[string]bool{}
	if ch != "" {
		if taken, ok := (relayFacts{s}).AgentColors(ch); ok {
			for _, c := range taken {
				used[c] = true
			}
		}
	}
	var free []string
	for _, c := range api.Colors {
		if !used[string(c)] {
			free = append(free, string(c))
		}
	}
	if len(free) == 0 {
		for _, c := range api.Colors {
			free = append(free, string(c))
		}
	}
	return free[rand.IntN(len(free))]
}
