package server

import (
	"cmp"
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
)

// Trust (docs/api.md "身份"; kumo, 2026-11-30), in place of 0.2's permissions (scopes and agent
// lists, gone). The host is not a guest; a login of ir_web is a guest or not; an app, and its
// logins with it, always is, by a fixed rule (kumo, 2026-12-04: every app limited, no switch).
// An agent's ir is the login its turn is for (origin.go).
//
// Not guests: every session and channel, every agent. A guest: only the channels in the folder
// groups it was given (store.LoginGuilds; those made there later too, none moved out), and those
// given one by one (store.LoginChannels). An app: only the channels whose people name it or one
// of its logins (not everyone's). Neither sees an agent's session itself, only the channels: it
// names and wakes the agents there (mayWake). Two people's channel is seen by its two, an app's
// login too. One not seen is not there for the caller (not listed, not found). What else a guest
// may and may not do: guest.go.

// guestCache is what is known of who is not a guest, read from the store as first asked.
type guestCache struct {
	mu     sync.Mutex
	logins map[string]loginAccess // by a login of ir_web's ID
	// guestIn: the channels some guest login of ir_web was given one by one, guestGuilds the
	// folder groups; nil, not read yet.
	guestIn     map[string]bool
	guestGuilds map[int64]bool
}

// loginAccess is a login of ir_web's 访客模式, and a guest's folder groups and channels.
type loginAccess struct {
	nonGuest bool
	guilds   []int64
	channels []string
}

// loginAccessOf is login id of ir_web's; not known (the store failing), guest with none.
func (s *Server) loginAccessOf(id string) loginAccess {
	s.guests.mu.Lock()
	defer s.guests.mu.Unlock()
	if t, ok := s.guests.logins[id]; ok {
		return t
	}
	if s.st == nil {
		return loginAccess{}
	}
	guest, err := s.st.LoginGuest(id)
	if err != nil {
		s.logf("server: whether %s is a guest: %v", id, err)
		return loginAccess{}
	}
	t := loginAccess{nonGuest: !guest}
	if !t.nonGuest {
		if t.channels, err = s.st.LoginChannels(id); err != nil {
			s.logf("server: %s's channels: %v", id, err)
			return loginAccess{}
		}
		if t.guilds, err = s.st.LoginGuilds(id); err != nil {
			s.logf("server: %s's folder groups: %v", id, err)
			return loginAccess{}
		}
	}
	if s.guests.logins == nil {
		s.guests.logins = map[string]loginAccess{}
	}
	s.guests.logins[id] = t
	return t
}

// guestChanged forgets what is known of login id of ir_web: read again as next asked; its open
// streams' WATCH begun again with it (watchStates).
func (s *Server) guestChanged(id string) {
	s.guests.mu.Lock()
	delete(s.guests.logins, id)
	s.guests.guestIn, s.guests.guestGuilds = nil, nil
	s.guests.mu.Unlock()
	s.watching.again(id)
}

// accessKey is whose trust filters c's stream: a login of ir_web's ID, else its app's (an app's
// logins are what it is); "" for the host, whose trust does not change.
func accessKey(c caller) string {
	switch {
	case c.Host():
		return ""
	case c.Web():
		return c.Login
	}
	return c.App
}

// watching is, by accessKey, the open streams' signals to begin their WATCH again.
type watching struct {
	mu sync.Mutex
	of map[string]map[chan struct{}]bool
}

// add keeps a signal for a stream filtered by key's trust; done forgets it. key "": none comes.
func (w *watching) add(key string) (again <-chan struct{}, done func()) {
	ch := make(chan struct{}, 1)
	if key == "" {
		return ch, func() {}
	}
	w.mu.Lock()
	if w.of == nil {
		w.of = map[string]map[chan struct{}]bool{}
	}
	if w.of[key] == nil {
		w.of[key] = map[chan struct{}]bool{}
	}
	w.of[key][ch] = true
	w.mu.Unlock()
	return ch, func() {
		w.mu.Lock()
		delete(w.of[key], ch)
		if len(w.of[key]) == 0 {
			delete(w.of, key)
		}
		w.mu.Unlock()
	}
}

// again signals each stream filtered by key's trust (one signal waiting is enough).
func (w *watching) again(key string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for ch := range w.of[key] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// guestIn reports whether some guest login of ir_web enters channel ch: given it, or given the
// folder group it is in.
func (s *Server) guestIn(ch string) bool {
	s.guests.mu.Lock()
	if s.guests.guestIn == nil || s.guests.guestGuilds == nil {
		if s.st == nil {
			s.guests.mu.Unlock()
			return false
		}
		in, err := s.st.GuestChannels()
		gs, gerr := s.st.GuestGuilds()
		if err = cmp.Or(err, gerr); err != nil {
			s.guests.mu.Unlock()
			s.logf("server: the channels of guests: %v", err)
			return true // not known: as if one were there
		}
		s.guests.guestIn, s.guests.guestGuilds = in, gs
	}
	in, gs := s.guests.guestIn[ch], s.guests.guestGuilds
	s.guests.mu.Unlock()
	if in || len(gs) == 0 {
		return in
	}
	g, ok := s.guildOf(ch)
	return ok && gs[g]
}

// guildOf is the folder group channel id is listed in, if it is a channel a guest may be
// given (grantable) and in one.
func (s *Server) guildOf(id string) (int64, bool) {
	if s.st == nil || !s.grantable(id) {
		return 0, false
	}
	g := s.st.Overlay(id).Workspace
	return g, g != 0
}

// restricted: channel ch has a guest among its people: a guest login of ir_web, or an app (or
// a login of one) named in it. What an agent there does elsewhere is not told there (TellIn).
func (s *Server) restricted(ch string) bool {
	if s.guestIn(ch) {
		return true
	}
	if s.ch == nil {
		return false
	}
	for _, m := range s.ch.People(ch) {
		app, _, ok := strings.Cut(m, "/")
		if ok && app != gate.WebApp && app != gate.HostID && m != channel.Everyone {
			return true
		}
	}
	return false
}

// nonGuestID reports whether id is not a guest: the host; a login of ir_web not a guest. Never an
// app's TOKEN or login (kumo, 2026-12-04), nor a computer's (its TOKEN is its executor's alone).
func (s *Server) nonGuestID(id gate.Identity) bool {
	switch {
	case id.Host():
		return true
	case id.Web():
		return s.loginAccessOf(id.Login).nonGuest
	}
	return false
}

// nonGuest reports whether c is nonGuest (an agent's ir: the login its turn is for).
func (s *Server) nonGuest(c caller) bool { return s.nonGuestID(c.Identity) }

// manager: c manages (approves in person, sees every app's usage, invites…): the host or a non-guest
// login of ir_web, or an agent of a turn of one's. An app manages nothing.
func (s *Server) manager(c caller) bool { return (c.Host() || c.Web()) && s.nonGuest(c) }

// panel: c is a manager in person: never an agent's ir.
func (s *Server) panel(c caller) bool { return !c.agent && s.manager(c) }

// guestLogin reports whether login id of ir_web is in 访客模式.
func (s *Server) guestLogin(id string) bool { return !s.loginAccessOf(id).nonGuest }

// errNonGuestOnly: what only one not a guest may do.
var errNonGuestOnly = &access.Denied{Reason: "only a login not a guest or the host may do this"}

// needNonGuest is an error unless c is not a guest.
func (s *Server) needNonGuest(c caller) error {
	if s.nonGuest(c) {
		return nil
	}
	return errNonGuestOnly
}

// mayWake: c may name and wake agent's session in channel ch: it sees ch, and agent is one of ch's
// agents. A guest does not see the agent's session itself (seenBy).
func (s *Server) mayWake(c caller, ch, agent string) bool {
	if s.nonGuest(c) || s.ch == nil {
		return s.nonGuest(c)
	}
	st, err := s.m.State(ch)
	if err != nil || !s.seenBy(c, st.Session) {
		return false
	}
	return agent == ch || slices.Contains(s.ch.Agents(ch), agent)
}

// entersHere: c, a guest, may enter channel id: a guest login of ir_web its channels (those of
// the folder groups it was given, and those given one by one); an app's TOKEN, or a login of it,
// those whose people name the app or that login (named).
func (s *Server) entersHere(c caller, id string) bool {
	return s.enters(c, id, func() (int64, bool) { return s.guildOf(id) })
}

// enters is entersHere, guild the folder group channel id is in (asked only of a guest given
// some, guildOf: a channel of its own, listed in one).
func (s *Server) enters(c caller, id string, guild func() (int64, bool)) bool {
	if !c.Web() {
		return s.named(c, id)
	}
	t := s.loginAccessOf(c.Login)
	if slices.Contains(t.channels, id) {
		return true
	}
	if len(t.guilds) == 0 {
		return false
	}
	g, ok := guild()
	return ok && slices.Contains(t.guilds, g)
}

// named: c, an app's TOKEN or a login of it, is one of channel id's people by name: the app or
// that login (everyone, "*", does not count): what it enters (enters) and hears of
// (satoriBackend.Member).
func (s *Server) named(c caller, id string) bool {
	if c.App == "" || c.Host() || c.App == gate.WebApp || s.ch == nil {
		return false
	}
	for _, m := range s.ch.People(id) {
		if m == channel.AppMember(c.App) || c.Login != "" && m == channel.PersonMember(c.App, c.Login) {
			return true
		}
	}
	return false
}

// guildSeen: c sees folder group w: one not a guest every one; a guest login those it was given;
// an app one that holds a channel it sees.
func (s *Server) guildSeen(c caller, w api.Workspace) bool {
	if s.nonGuest(c) {
		return true
	}
	if c.Web() {
		return slices.Contains(s.loginAccessOf(c.Login).guilds, w.ID)
	}
	l, err := s.m.List(context.Background())
	if err != nil {
		return false
	}
	return slices.ContainsFunc(l, func(x api.Session) bool { return x.Workspace == w.ID && s.seenBy(c, x) })
}

// seenBy: c sees session (or channel) st: one not a guest every one, anyone else the channels it
// enters (entersHere: never an agent's session by being in one of them); an agent also its
// channels and those in them with it (fellow). Two people's channel
// (docs/channels.md "私聊") is seen by exactly those two, whatever folder it is listed in and
// whoever asks, the host too.
func (s *Server) seenBy(c caller, st api.Session) bool {
	if s.isDM(st.ID) {
		return s.ch.Has(st.ID, c.App, c.Login)
	}
	// Its folder group as the row says it (no store read for each row of a list); a row that says
	// none (Manager.Where's, its place alone), as the store has it.
	guild := func() (int64, bool) {
		if st.Workspace == 0 {
			return s.guildOf(st.ID)
		}
		return st.Workspace, s.grantable(st.ID)
	}
	return s.nonGuest(c) || s.enters(c, st.ID, guild) || s.fellow(c, st.ID)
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
	all := s.nonGuest(c)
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
	all := s.nonGuest(c)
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
