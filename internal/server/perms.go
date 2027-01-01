package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// fullAccess is the Master's, and this machine's own ir's: every right, every kind.
var fullAccess = store.Access{Admin: true, Bash: true, ICU: true, All: true, Harness: []string{api.AllHarness}, ShareLink: true}

// can resolves the rights of the login represented by the current turn.
// The local entry is privileged only on the host. An unowned Computer
// cannot be used until it has been claimed. A Computer's or a credential's
// roster ("secret:<NAME>"): its Master, its rows, and "<node>/*" for every
// person's login of this node.
func (s *Server) can(id gate.Identity, machine string) store.Access {
	if machine == store.Host && id.Host() {
		return fullAccess
	}
	linkID, link := strings.CutPrefix(machine, "link:")
	if s.st == nil {
		return store.Access{}
	}
	if link {
		l, ok := s.links.Get(linkID)
		if !ok {
			return store.Access{}
		}
		return s.linkGrant(l, id, true)
	}
	// A person of a linked node bound to one here (docs/link.md "账号绑定") is that one's on
	// its computers and credentials; personal computers and credentials also accept explicit remote
	// <node>/<login> entries without binding (#295, #300, #80).
	bound := ""
	acceptsRemote := machine != store.Host
	if !id.Web() {
		if id.Login == "" {
			return store.Access{}
		}
		if machine == store.Host {
			m, err := s.st.AccessList(store.Host)
			if err != nil {
				return store.Access{}
			}
			a, granted := m.Users[id.ID()]
			if granted && ident.KindOf(id.ID()) == ident.Script {
				return a
			}
			// Bots carry no independent host permissions; their ceiling is their creator's
			// group visibility (checked in enters/inChannel/botOwnerAllowsChannel).
			return store.Access{}
		}
		if s.isNodeApp(id.App) {
			if b, ok := s.boundOf(ident.PersonOf(id.App, id.Login)); ok {
				bound = b.Here
			}
		}
		if bound == "" && (!acceptsRemote || !id.Node || !ident.ValidNode(id.App) || id.App == s.self) {
			return store.Access{}
		}
	}
	m, err := s.st.AccessList(machine)
	if err != nil {
		s.logf("server: access for %s: %v", machine, err)
		return store.Access{}
	}
	if machine != store.Host {
		var best api.MachineGrant
		if id.Web() || bound != "" {
			who := cmp.Or(bound, id.ID())
			if m.Master != "" && who == m.Master {
				return fullAccess
			}
			if a, ok := m.Users[who]; ok {
				best = access.Higher(best, api.MachineGrant(a))
			} else if a, ok := m.Users[ident.People(s.self)]; ok {
				// Everyone of this node: local (or bound) person logins only, never unbound remote callers.
				best = access.Higher(best, api.MachineGrant{Bash: true, ICU: a.ICU, All: true})
			}
		}
		if acceptsRemote && !id.Web() && id.Node && id.App != "" && id.Login != "" && id.App != s.self {
			if a, ok := m.Users[ident.PersonOf(id.App, id.Login)]; ok {
				best = access.Higher(best, api.MachineGrant(a))
			}
		}
		return store.Access(best)
	}
	who := id.ID()
	if who == m.Master {
		return fullAccess
	}
	row, ok := m.Users[who]
	if !ok && id.Web() {
		row = hostDefault // a login of this node with no row: named into channels one by one
	}
	return s.boundHost(who, row)
}

// hostDefault is what the host gives a login of this node with no row of its own (docs/access.md
// "成员"): every kind, as the kinds' everyone rows gave before, no group, no Bash.
var hostDefault = store.Access{Harness: []string{api.AllHarness}}

func (s *Server) hostMaster(who string) bool {
	if s.st == nil || who == "" {
		return false
	}
	m, err := s.st.AccessList(store.Host)
	return err == nil && who == m.Master
}

func (s *Server) setHostAccess(login string, a store.Access) error {
	if err := s.st.ChangeAccess(store.Host, s.personID(login), "", &a); err != nil {
		return err
	}
	s.accessUpdated(store.Host, s.personID(login))
	return nil
}

// accessKey is whose trust filters c's stream: a login of this node's ID, else its app's (an app's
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
	mu       sync.Mutex
	of       map[string]map[chan struct{}]bool
	onChange func()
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
	fn := w.onChange
	for ch := range w.of[key] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	w.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// A restricted login can enter by its own name or a folder grant.
// Everyone and the whole node do not name a person.
func (s *Server) guestIn(ch string) bool {
	if s.st == nil || s.ch == nil {
		return false
	}
	m, err := s.st.AccessList(store.Host)
	if err != nil {
		return true
	}
	for _, p := range s.ch.People(ch) {
		if node, _, ok := ident.Login(p); ok && node == s.self && p != m.Master && !m.Users[p].Bash {
			return true
		}
	}
	g := sync.OnceValue(func() int64 { id, _ := s.guildOf(ch); return id })
	for who, a := range m.Users {
		if who != m.Master && len(a.Guilds) > 0 && a.Allows(g()) {
			return true
		}
	}
	return false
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

// restricted: channel ch has a guest among its people: a guest login of this node, a Bot, or
// another node's login or all of them. What an agent there does elsewhere is not told there (TellIn).
func (s *Server) restricted(ch string) bool {
	if s.guestIn(ch) {
		return true
	}
	if s.ch == nil {
		return false
	}
	for _, m := range s.ch.People(ch) {
		// Not this node's people, nor the host.
		node, _, ok := ident.Split(m)
		if ok && node != gate.HostID && (node != s.self || ident.KindOf(m) == ident.Bot) {
			return true
		}
	}
	return false
}

// A member's rights (docs/access.md "成员"): admin (管理成员, with Bash and every group), bash
// (Bash: terminals, files, secrets, tool approvals; within its groups, kumo #810), groups.
// nonGuest checks host bash (terminals, shell, secrets, tool approvals); what it sees is its groups'.
// hasAll checks full group/agent scope (Master, admin[bash], admin, user).
// manager checks host admin; canAdmin checks host admin or Link admin (config writes).
func (s *Server) nonGuestID(id gate.Identity) bool { return s.can(id, store.Host).Bash }
func (s *Server) nonGuest(c caller) bool           { return s.canHost(c).Bash }
func (s *Server) hasAllID(id gate.Identity) bool   { return s.can(id, store.Host).All }
func (s *Server) hasAll(c caller) bool             { return s.canHost(c).All }
func (s *Server) manager(c caller) bool            { return s.canHost(c).Admin }
func (s *Server) panel(c caller) bool              { return s.inPerson(c) && s.manager(c) }

// inPerson: c may do what its identity may: a person, or an agent in a turn whose person is known,
// that person's rights exactly (kumo #235, #238: an agent configures what its turn's person may).
// A script, or an agent whose turn is not known, is not. Answering asks and needs stays a
// person's (mayHandleNeed, mayAnswerAsk).
func (s *Server) inPerson(c caller) bool {
	if !c.byAgent() || c.member {
		return true
	}
	if c.script != "" || c.session == "" {
		return false
	}
	_, ok := s.originOf(c.session)
	return ok
}

// actsInPerson is caller.person widened to inPerson's agents.
func (s *Server) actsInPerson(c caller) bool { return s.inPerson(c) && (c.Web() || c.Host()) }
func (s *Server) canAdmin(c caller) bool     { return s.may(c, store.Host, access.NeedAdmin) == nil }
func (s *Server) guestLogin(id string) bool  { return !s.hasAllID(s.webWho(id, "")) }

var errNonGuestOnly = &access.Denied{Need: access.NeedBash}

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
	if s.ch == nil || s.nonGuest(c) && s.hasAll(c) {
		return s.nonGuest(c)
	}
	st, err := s.ss.State(ch)
	if err != nil || !s.seenBy(c, st.Session) {
		return false
	}
	return agent == ch || slices.Contains(s.ch.Agents(ch), agent)
}

// entersHere: c, a guest, may enter channel id: a guest login of this node its channels (those of
// the folder groups it was given, and those given one by one); an app's TOKEN, or a login of it,
// those whose people name the app or that login (named).
func (s *Server) entersHere(c caller, id string) bool {
	return s.enters(c, id, func() (int64, bool) { return s.guildOf(id) })
}

// enters is entersHere, guild the folder group channel id is in (asked only of a guest given
// some, guildOf: a channel listed in one).
func (s *Server) enters(c caller, id string, guild func() (int64, bool)) bool {
	// Another Iridium's app, its logins, or an agent running a turn for it: the groups its link shares.
	if l, _, ok := s.turnLink(c); ok {
		if ident.IsBotLogin(c.Login) && !s.named(c, id) {
			return false
		}
		g, found := guild()
		return found && s.sharedChannel(c, l, g) || !c.byAgent() && s.returnChannel(c, id)
	}
	if c.Bot {
		return s.named(c, id) && s.botOwnerAllowsChannel(c, id, guild)
	}
	if c.Web() || ident.KindOf(c.ID()) == ident.Script {
		a := s.canHost(c)
		if a.All {
			return s.grantable(id)
		}
		if len(a.Guilds) > 0 {
			if g, ok := guild(); ok && a.Allows(g) {
				return true
			}
		}
	}
	return s.named(c, id)
}

// named: channel id's people name c's login, or (not this node's own) every login of its node: a
// Bot there by its own name alone.
func (s *Server) named(c caller, id string) bool {
	if c.App == "" || c.Host() || s.ch == nil {
		return false
	}
	for _, m := range s.ch.People(id) {
		if c.App != s.self && m == s.appMember(c.App) && (c.Bot || !ident.IsBotLogin(c.Login)) || c.Login != "" && m == s.loginID(c.App, c.Login) {
			return true
		}
	}
	return false
}

// guildSeen: c sees folder group w: one with all-group access every one; a guild-scoped login
// those it was given; an app one that holds a channel it sees.
func (s *Server) guildSeen(c caller, w api.Workspace) bool {
	// Another Iridium's (its guild-* events, remoteGuildEvent): as its channels (Sees).
	if w.Node != "" {
		return s.seesRemote(c, w.Node, satori.Audience{Guild: w.ID})
	}
	if l, _, ok := s.turnLink(c); ok {
		if c.Login == "" {
			return s.linkHasGroup(l, w.ID)
		}
		return l.Shares(w.ID) && s.anyLinkHolder(c, func(a store.Access) bool { return a.Allows(w.ID) })
	}
	if s.hasAll(c) {
		return true
	}
	if a := s.canHost(c); c.Web() || a.Allows(w.ID) {
		return a.Allows(w.ID)
	}
	l, err := s.publishedSessions(context.Background())
	if err != nil {
		return false
	}
	// A channel can move between publications. Check its current assignment
	// before exposing the group; the list supplies candidate IDs only.
	assigned, err := s.st.Assignments()
	if err != nil {
		return false
	}
	return slices.ContainsFunc(l, func(x api.Session) bool {
		return assigned[x.ID].Workspace == w.ID && s.seenBy(c, api.Session{ID: x.ID})
	})
}

// seenBy: c sees session (or channel) st: one not a guest every one, anyone else the channels it
// enters (entersHere: never an agent's session by being in one of them); an agent also itself,
// its channels and those in them with it (fellow).
func (s *Server) seenBy(c caller, st api.Session) bool {
	// Its folder group as the row says it (no store read for each row of a list); a row that says
	// none (Manager.Where's, its place alone), as the store has it.
	guild := func() (int64, bool) {
		if st.Workspace == 0 {
			return s.guildOf(st.ID)
		}
		return st.Workspace, s.grantable(st.ID)
	}
	return s.nonGuestAtGuild(c, st.ID, guild) || s.enters(c, st.ID, guild) || s.fellow(c, st.ID) || c.record != "" && c.record == st.ID
}

// fellow: c is a session's agent, and id is itself, a channel it is a member of or the session of
// an agent that is a member of one with it (kumo, 2026-11-18: an agent at another computer read neither the channel it was called
// in nor those it works with there). Seeing only.
func (s *Server) fellow(c caller, id string) bool {
	me := c.session
	if me == "" || s.ch == nil {
		return false
	}
	if me == id || s.ch.In(id, me) {
		return true
	}
	return slices.ContainsFunc(s.ch.Of(me), func(ch string) bool { return s.ch.In(ch, id) })
}

var errNoSession = fmt.Errorf("%w", session.ErrNotFound)

// seeing is session id if the caller sees it.
func (s *Server) seeing(c caller, id string) (*api.SessionState, error) {
	st, err := s.saidState(id)
	if err != nil {
		return nil, err
	}
	if !s.seenBy(c, st.Session) {
		return nil, errNoSession
	}
	return st, nil
}

// sessionGuard checks every /v1/internal/sessions/{id}/… request before its route: GET (reading) needs
// the session seen by the caller, the rest that it may use it (using). Another Iridium's session,
// command line run or agent's memories: forwarded there first (nodeSessionSend, nodeForward).
func (s *Server) sessionGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.nodeForward(w, r) {
			return
		}
		// Cut where the route's own segments are: an id may hold a "/" (escaped).
		rest, ok := strings.CutPrefix(r.URL.EscapedPath(), "/v1/internal/sessions/")
		if !ok || rest == "" || s.m == nil {
			next.ServeHTTP(w, r)
			return
		}
		id, sub, _ := strings.Cut(rest, "/")
		id, _ = url.PathUnescape(id)
		sub, _ = url.PathUnescape(sub)
		// Another Iridium's channel or agent: what a member does to it done there (linknode.go
		// nodeSessionAct); the rest its routes answer for who reads what it shares.
		if app, sid, remote := s.remoteID(id); remote {
			if s.far != nil && s.far.Far(sid) == app {
				tail := ""
				if i := strings.IndexByte(rest, '/'); i >= 0 {
					tail = rest[i:]
				}
				id = sid
				r.URL.Path = "/v1/internal/sessions/" + sid + tail
				r.URL.RawPath = "/v1/internal/sessions/" + url.PathEscape(sid) + tail
			} else {
				if _, escSub, _ := strings.Cut(rest, "/"); nodeSessionAct(r.Method, sub) {
					s.nodeSessionSend(w, r, app, sid, escSub)
					return
				}
				next.ServeHTTP(w, r)
				return
			}
		}
		c := callerOf(r)
		// A guest at an agent of a channel it is in: what a member does (guestcan.go).
		// A Bot at an agent whose record it reads: the pictures and files in it.
		read := (r.Method == http.MethodGet || r.Method == http.MethodHead) && (sub == "image" || strings.HasPrefix(sub, "files/"))
		if c.Host() || !s.nonGuest(c) && s.guestOnSession(c, r.Method, id, sub) || read && s.botReads(c, id) {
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
			s.error(w, r, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// filterSessions keeps the sessions c sees (seenBy).
func (s *Server) filterSessions(c caller, l []api.Session) []api.Session {
	if s.nonGuest(c) && s.hasAll(c) {
		return l
	}
	out := make([]api.Session, 0, len(l))
	for _, x := range l {
		if s.seenBy(c, x) {
			out = append(out, x)
		}
	}
	return out
}

// stateFilter is an event stream's hub.Filter for a caller that does not see every session: the
// list without the others, a session's own states as none.
func (s *Server) stateFilter(c caller) func(key string, v []byte) []byte {
	all := s.nonGuest(c) && s.hasAll(c)
	return func(key string, v []byte) []byte {
		if all {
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
			g.Order = nil
			b, _ := json.Marshal(g)
			return b
		case key == "list" || key == session.LiveKey || key == session.ArchivedKey:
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
		case strings.HasPrefix(key, "session:"), strings.HasPrefix(key, "context:"), strings.HasPrefix(key, "reads:"), strings.HasPrefix(key, "viewers:"), strings.HasPrefix(key, "cu:"), strings.HasPrefix(key, "webpages:"):
			_, id, _ := strings.Cut(key, ":")
			// Not there (or gone): nothing, to one that does not see every session; an agent of
			// a channel a guest is in, what it sees of it (guestView).
			if st, err := s.ss.State(id); err != nil || !s.seenBy(c, st.Session) {
				if err == nil && strings.HasPrefix(key, "session:") && s.guestSteers(c, id) {
					return s.guestViewJSON(c, v)
				}
				return []byte("null")
			}
		}
		return v
	}
}
