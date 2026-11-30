package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Trust (docs/api.md "身份"; kumo, 2026-11-30), in place of 0.2's permissions (scopes and agent
// lists, gone). The host is trusted; a login of ir_web is trusted or basic; an app, and its
// logins with it, trusted or not. An agent's ir is the login its turn is for (origin.go).
//
// Trusted: every session and channel, every agent. A basic login: only the channels it was given
// (store.LoginChannels). An app not trusted: only the channels whose people name it or its
// logins (not everyone's). Neither sees an agent's session itself, only the channels: it names
// and wakes the agents there (mayWake). One not seen is not there for the caller (not listed, not
// found). What else one not trusted may and may not do: basic.go.

// trust is what is known of who is trusted, read from the store as first asked.
type trust struct {
	mu     sync.Mutex
	logins map[string]loginTrust // by a login of ir_web's ID
	apps   map[string]bool       // by an app's ID
	// basicIn: the channels some basic login of ir_web enters; nil, not read yet.
	basicIn map[string]bool
}

// loginTrust is a login of ir_web's class, and a basic one's channels.
type loginTrust struct {
	trusted  bool
	channels []string
}

// loginTrustOf is login id of ir_web's; not known (the store failing), basic with none.
func (s *Server) loginTrustOf(id string) loginTrust {
	s.trust.mu.Lock()
	defer s.trust.mu.Unlock()
	if t, ok := s.trust.logins[id]; ok {
		return t
	}
	if s.st == nil {
		return loginTrust{}
	}
	class, err := s.st.LoginClass(id)
	if err != nil {
		s.logf("server: %s's class: %v", id, err)
		return loginTrust{}
	}
	t := loginTrust{trusted: class == store.ClassTrusted}
	if !t.trusted {
		if t.channels, err = s.st.LoginChannels(id); err != nil {
			s.logf("server: %s's channels: %v", id, err)
			return loginTrust{}
		}
	}
	if s.trust.logins == nil {
		s.trust.logins = map[string]loginTrust{}
	}
	s.trust.logins[id] = t
	return t
}

// appTrusted reports whether app id is trusted; not known, not.
func (s *Server) appTrusted(id string) bool {
	s.trust.mu.Lock()
	defer s.trust.mu.Unlock()
	if t, ok := s.trust.apps[id]; ok {
		return t
	}
	if s.st == nil {
		return false
	}
	t, err := s.st.AppTrusted(id)
	if err != nil {
		s.logf("server: whether %s is trusted: %v", id, err)
		return false
	}
	if s.trust.apps == nil {
		s.trust.apps = map[string]bool{}
	}
	s.trust.apps[id] = t
	return t
}

// trustChanged forgets what is known of id (a login of ir_web or an app): read again as next
// asked.
func (s *Server) trustChanged(id string) {
	s.trust.mu.Lock()
	delete(s.trust.logins, id)
	delete(s.trust.apps, id)
	s.trust.basicIn = nil
	s.trust.mu.Unlock()
}

// basicIn reports whether some basic login of ir_web enters channel ch.
func (s *Server) basicIn(ch string) bool {
	s.trust.mu.Lock()
	defer s.trust.mu.Unlock()
	if s.trust.basicIn == nil {
		if s.st == nil {
			return false
		}
		in, err := s.st.BasicChannels()
		if err != nil {
			s.logf("server: the channels of basic logins: %v", err)
			return true // not known: as if one were there
		}
		s.trust.basicIn = in
	}
	return s.trust.basicIn[ch]
}

// restricted: channel ch has one not trusted among its people: a basic login of ir_web, or an
// app not trusted (or a login of one) named in it. What an agent there does elsewhere is not told
// there (TellIn).
func (s *Server) restricted(ch string) bool {
	if s.basicIn(ch) {
		return true
	}
	if s.ch == nil {
		return false
	}
	for _, m := range s.ch.People(ch) {
		app, _, ok := strings.Cut(m, "/")
		if ok && app != gate.WebApp && app != gate.HostID && m != channel.Everyone && !s.appTrusted(app) {
			return true
		}
	}
	return false
}

// trustedID reports whether id is trusted: the host; a trusted login of ir_web; a trusted app's
// own TOKEN or login.
func (s *Server) trustedID(id gate.Identity) bool {
	switch {
	case id.Host():
		return true
	case id.Web():
		return s.loginTrustOf(id.Login).trusted
	case id.App == "" || id.App == gate.WebApp:
		return false
	}
	return s.appTrusted(id.App)
}

// trusted reports whether c is trusted (an agent's ir: the login its turn is for).
func (s *Server) trusted(c caller) bool { return s.trustedID(c.Identity) }

// manager: c manages (approves in person, sees every app's usage, invites…): the host or a trusted
// login of ir_web, or an agent of a turn of one's. An app, trusted or not, manages nothing.
func (s *Server) manager(c caller) bool { return (c.Host() || c.Web()) && s.trusted(c) }

// panel: c is a manager in person: never an agent's ir.
func (s *Server) panel(c caller) bool { return !c.agent && s.manager(c) }

// classOf is login id of ir_web's class.
func (s *Server) classOf(id string) api.Class {
	if s.loginTrustOf(id).trusted {
		return api.ClassTrusted
	}
	return api.ClassBasic
}

// errNotTrusted: what only one trusted may do.
var errNotTrusted = &access.Denied{Reason: "only a trusted login, app or the host may do this"}

// needTrust is an error unless c is trusted.
func (s *Server) needTrust(c caller) error {
	if s.trusted(c) {
		return nil
	}
	return errNotTrusted
}

// mayWake: c may name and wake agent's session in channel ch: it sees ch, and agent is one of ch's
// agents. One not trusted does not see the agent's session itself (seenBy).
func (s *Server) mayWake(c caller, ch, agent string) bool {
	if s.trusted(c) || s.ch == nil {
		return s.trusted(c)
	}
	st, err := s.m.State(ch)
	if err != nil || !s.seenBy(c, st.Session) {
		return false
	}
	return agent == ch || slices.Contains(s.ch.Agents(ch), agent)
}

// entersHere: c, not trusted, may enter channel id: a basic login of ir_web its channels; an
// app's TOKEN, or a login of it, those whose people name the app or that login (everyone, "*",
// does not count).
func (s *Server) entersHere(c caller, id string) bool {
	switch {
	case c.Web():
		return slices.Contains(s.loginTrustOf(c.Login).channels, id)
	case c.App == "" || c.Host() || c.App == gate.WebApp || s.ch == nil:
		return false
	}
	for _, m := range s.ch.People(id) {
		if m == channel.AppMember(c.App) || c.Login != "" && m == channel.PersonMember(c.App, c.Login) {
			return true
		}
	}
	return false
}

// guildSeen: c sees folder group w: a trusted one every one; a basic login none (its channels a
// list of their own); an app not trusted one that holds a channel it sees.
func (s *Server) guildSeen(c caller, w api.Workspace) bool {
	if s.trusted(c) {
		return true
	}
	if c.Web() {
		return false
	}
	l, err := s.m.List(context.Background())
	if err != nil {
		return false
	}
	return slices.ContainsFunc(l, func(x api.Session) bool { return x.Workspace == w.ID && s.seenBy(c, x) })
}

// seenBy: c sees session (or channel) st: a trusted one every one, anyone else the channels it
// enters (entersHere: never an agent's session by being in one of them); an agent also its
// channels and those in them with it (fellow). Two people's channel
// (docs/channels.md "私聊") is seen by exactly those two, whatever folder it is listed in and
// whoever asks, the host too.
func (s *Server) seenBy(c caller, st api.Session) bool {
	if s.isDM(st.ID) {
		return s.ch.Has(st.ID, c.App, c.Login)
	}
	return s.trusted(c) || s.entersHere(c, st.ID) || s.fellow(c, st.ID)
}

// fellow: c is a session's agent, and id is a channel it is in or the session of an agent in one
// with it (kumo, 2026-11-18: an agent at another computer read neither the channel it was called
// in nor those it works with there). Seeing only.
func (s *Server) fellow(c caller, id string) bool {
	me := c.session
	if me == "" || s.ch == nil {
		return false
	}
	if s.ch.Speaks(id, me) {
		return true
	}
	return slices.ContainsFunc(append([]string{me}, s.ch.In(me)...), func(ch string) bool { return s.ch.Speaks(ch, id) })
}

var errNoSession = fmt.Errorf("%w", session.ErrNotFound)

// seeing is session id if the caller sees it.
func (s *Server) seeing(c caller, id string) (*api.SessionState, error) {
	st, err := s.m.State(id)
	if err != nil {
		return nil, err
	}
	if !s.seenBy(c, st.Session) {
		return nil, errNoSession
	}
	return st, nil
}

// sessionGuard checks every /v1/internal/sessions/{id}/… request before its route: GET (reading) needs
// the session seen by the caller, the rest that it may use it (using).
func (s *Server) sessionGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, "/v1/internal/sessions/")
		if !ok || rest == "" || s.m == nil {
			next.ServeHTTP(w, r)
			return
		}
		id, sub, _ := strings.Cut(rest, "/")
		c := callerOf(r)
		if c.Host() && !s.isDM(id) {
			next.ServeHTTP(w, r)
			return
		}
		var err error
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			_, err = s.seeing(c, id)
		} else {
			_, err = s.using(c, id)
		}
		if _, seen := s.seeing(c, id); seen == nil {
			if e := s.sessionRoute(c, r.Method, id, sub); e != nil {
				err = e
			}
		}
		// A session not there at all its route answers (some find one not loaded yet).
		if err != nil && (errors.Is(err, errNoSession) || !errors.Is(err, session.ErrNotFound)) {
			s.error(w, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// filterSessions keeps the sessions c sees (seenBy).
func (s *Server) filterSessions(c caller, l []api.Session) []api.Session {
	all := s.trusted(c)
	if all && !s.dms.any() {
		return l
	}
	out := make([]api.Session, 0, len(l))
	for _, x := range l {
		if s.isDM(x.ID) {
			if s.ch.Has(x.ID, c.App, c.Login) {
				out = append(out, x)
			}
		} else if all || s.seenBy(c, x) {
			out = append(out, x)
		}
	}
	return out
}

// stateFilter is an event stream's hub.Filter for a caller that does not see every session: the
// list without the others, a session's own states as none.
func (s *Server) stateFilter(c caller) func(key string, v []byte) []byte {
	all := s.trusted(c)
	return func(key string, v []byte) []byte {
		// Whoever sees every session still sees of two people's channels only its own.
		if all {
			switch {
			case !s.dms.any():
			case key == "list":
				var l []api.Session
				if json.Unmarshal(v, &l) == nil {
					v, _ = json.Marshal(s.filterSessions(c, l))
				}
			case strings.HasPrefix(key, "session:"), strings.HasPrefix(key, "context:"), strings.HasPrefix(key, "reads:"), strings.HasPrefix(key, "viewers:"):
				if _, id, _ := strings.Cut(key, ":"); s.isDM(id) && !s.ch.Has(id, c.App, c.Login) {
					return []byte("null")
				}
			}
			return v
		}
		switch {
		case key == "guilds":
			// The groups that hold what it sees, and no folder's marks (null before loaded stays null).
			var g *api.Guilds
			if json.Unmarshal(v, &g) != nil || g == nil {
				return v
			}
			g.Guilds = slices.DeleteFunc(g.Guilds, func(w api.Workspace) bool { return !s.guildSeen(c, w) })
			g.Folders = g.Folders[:0]
			b, _ := json.Marshal(g)
			return b
		case key == "list":
			var l []api.Session
			if json.Unmarshal(v, &l) != nil {
				return v
			}
			b, _ := json.Marshal(s.filterSessions(c, l))
			return b
		case key == "voice":
			// The rooms of the folder groups it sees.
			var rooms map[string]json.RawMessage
			if json.Unmarshal(v, &rooms) != nil {
				return v
			}
			for id := range rooms {
				if n, err := strconv.ParseInt(id, 10, 64); err != nil || !s.seesGuild(c, n) {
					delete(rooms, id)
				}
			}
			b, _ := json.Marshal(rooms)
			return b
		case strings.HasPrefix(key, "session:"), strings.HasPrefix(key, "context:"), strings.HasPrefix(key, "reads:"), strings.HasPrefix(key, "viewers:"):
			_, id, _ := strings.Cut(key, ":")
			// Not there (or gone): nothing, to one that does not see every session.
			if st, err := s.m.State(id); err != nil || !s.seenBy(c, st.Session) {
				return []byte("null")
			}
		}
		return v
	}
}
