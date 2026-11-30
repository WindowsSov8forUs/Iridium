package server

import (
	"encoding/json"
	"sync"

	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/session"
)

// The login a turn is for (decision 18, draft 二「权限」): set as a person's message (or new
// session) starts it; a message an agent sends with ir from session S, or a session it starts,
// is for S's own turn's login, down the chain to the first person. An agent's ir acts as that
// login (within its app's), not as whoever first opened the session.
//
// Kept in memory, and for a turn going on in the store too (meta "origin:<session>", the
// identity alone: app, login, name), so that a turn running or waiting on an ask across a restart
// is for the same login after it (kumo, 2026-11-30: a basic login's own question left its needs
// as the daemon restarted). Written as it is noted, forgotten as the turn ends (a note made after
// the turn began, an input joining it, stays till the next turn's end). Each ask keeps the login
// of the turn that raised it ("askorigin:<session>:<request>") till it is over: who may answer it
// does not change as others speak meanwhile. What is not kept (a turn the agent began itself after
// a restart, a session from before this) the opener stands in for, or in a channel a basic login
// enters a basic login with no channels (fail closed).
type origins struct {
	mu sync.Mutex
	m  map[string]gate.Identity
	// noted: a session's origin was noted since its turn began (an input for the next turn,
	// or one joining it): its end forgets nothing kept.
	noted map[string]bool
}

// keptOrigin is an identity as the store keeps it.
type keptOrigin struct {
	App   string `json:"app"`
	Login string `json:"login,omitempty"`
	Name  string `json:"name,omitempty"`
}

func originKey(id string) string             { return "origin:" + id }
func askOriginKey(id, request string) string { return "askorigin:" + id + ":" + request }

// keepOrigin keeps o under key ("" forgets it).
func (s *Server) keepOrigin(key string, o *gate.Identity) {
	if s.st == nil {
		return
	}
	v := ""
	if o != nil {
		b, _ := json.Marshal(keptOrigin{App: o.App, Login: o.Login, Name: o.Name})
		v = string(b)
	}
	if err := s.st.Keep(key, v); err != nil {
		s.logf("server: keeping %s: %v", key, err)
	}
}

// keptOriginOf is the identity kept under key, if any.
func (s *Server) keptOriginOf(key string) (gate.Identity, bool) {
	if s.st == nil {
		return gate.Identity{}, false
	}
	var k keptOrigin
	if v := s.st.Kept(key); v == "" || json.Unmarshal([]byte(v), &k) != nil || k.App == "" {
		return gate.Identity{}, false
	}
	if k.App == gate.HostID {
		return gate.HostIdentity, true
	}
	return gate.Identity{App: k.App, Login: k.Login, Name: k.Name}, true
}

// noteOrigin records whose turn session id now runs: c's, or for an agent's ir (via: the session
// it runs in, c.session or the request's caller) that session's turn's.
func (s *Server) noteOrigin(c caller, id, via string) {
	o := c.Identity
	if via == "" {
		via = c.session
	}
	if via != "" && (c.agent || c.socket || c.session != "") {
		if x, ok := s.originOf(via); ok {
			o = x
		}
	}
	o.Session = ""
	s.turns.mu.Lock()
	if s.turns.m == nil {
		s.turns.m, s.turns.noted = map[string]gate.Identity{}, map[string]bool{}
	}
	s.turns.m[id] = o
	s.turns.noted[id] = true
	s.turns.mu.Unlock()
	if s.m != nil {
		if at, ok := s.m.Where(id); ok && !at.Bare {
			s.keepOrigin(originKey(id), &o)
		}
	}
}

// originNotice keeps the kept origins with the turns (the Manager's notices, as they happen):
// a turn's end forgets its own, unless one was noted for the next; an ask keeps its turn's; one
// over forgets it.
func (s *Server) originNotice(n session.Notice) {
	switch n.Kind {
	case session.NoticeTurnStart:
		s.turns.mu.Lock()
		delete(s.turns.noted, n.Session)
		s.turns.mu.Unlock()
	case session.NoticeTurnEnd, session.NoticeEnded:
		s.turns.mu.Lock()
		next := s.turns.noted[n.Session]
		s.turns.mu.Unlock()
		if !next {
			s.keepOrigin(originKey(n.Session), nil)
		}
	case session.NoticeAsk:
		if n.Ask == nil {
			return
		}
		if o, ok := s.originOf(n.Session); ok && o.Login != unknownOrigin {
			s.keepOrigin(askOriginKey(n.Session, n.Ask.RequestID), &o)
		}
	case session.NoticeAskDone:
		s.keepOrigin(askOriginKey(n.Session, n.RequestID), nil)
	}
}

// askOriginOf is whose turn raised ask request of session id: as kept, else whose turn it runs.
func (s *Server) askOriginOf(id, request string) (gate.Identity, bool) {
	if o, ok := s.keptOriginOf(askOriginKey(id, request)); ok {
		return o, true
	}
	return s.originOf(id)
}

// originOf is whose turn session id runs: as noted, else its opener (the host if none).
func (s *Server) originOf(id string) (gate.Identity, bool) {
	s.turns.mu.Lock()
	o, ok := s.turns.m[id]
	s.turns.mu.Unlock()
	if ok {
		return o, true
	}
	if s.st == nil {
		return gate.Identity{}, false
	}
	// A turn going on before a restart: as it was kept.
	if o, ok := s.keptOriginOf(originKey(id)); ok {
		s.turns.mu.Lock()
		if s.turns.m == nil {
			s.turns.m, s.turns.noted = map[string]gate.Identity{}, map[string]bool{}
		}
		if _, there := s.turns.m[id]; !there {
			s.turns.m[id] = o
		}
		s.turns.mu.Unlock()
		return o, true
	}
	// Not known (a turn begun with none kept), in a channel a basic login enters: a basic one's,
	// not its opener's or the host's (kumo, 2026-11-30: fail closed) till a person speaks to it.
	if s.basicAround(id) {
		return gate.Identity{App: gate.WebApp, Login: unknownOrigin, Name: "?"}, true
	}
	op := s.st.Opener(id)
	if op == "" || op == gate.HostID {
		return gate.HostIdentity, op != ""
	}
	if info, ok := s.gate().Endpoint(op); ok {
		return info.Identity(), true
	}
	return gate.Identity{}, false
}

// Owner is the ID usage of session id's turn is counted to: its origin's (session.Options.Owner).
func (s *Server) Owner(id string) string {
	if s == nil {
		return ""
	}
	o, ok := s.originOf(id)
	if !ok {
		return ""
	}
	if o.Login == unknownOrigin {
		return s.st.Opener(id) // counted to who opened it, as before
	}
	return o.ID()
}
