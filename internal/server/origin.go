package server

import (
	"cmp"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/session"
)

// The login a turn is for (decision 18, draft 二「权限」): of the input that began it. A person's
// message is for that person; a message an agent sends with ir from session S, or a session it
// starts, for S's own turn's login, down the chain to the first person. An agent's ir acts as
// that login (within its app's), not as whoever first opened the session.
//
// An origin belongs to an input, not to the session (kumo, 2026-11-30): it is noted for the input
// before it is given (noteInput), and a turn takes the origins of the inputs that began and joined
// it: the one its agent's driver says began it (session.NoticeTurnStart's Input), those given
// since the last turn ended, and those given while it runs (session.NoticeTaken). Several: the
// less not a guest (lesser), never the more. A turn begun with no input (a background task's end, a
// wake-up it set), or by one no one's (a subscription's event, a script's words), is selfBegun's.
// None is for a turn after its end.
//
// Kept in memory, and for a turn going on in the store too (meta "origin:<session>", the identity
// alone: app, login, name), so that a turn running or waiting on an ask across a restart is for
// the same login after it: written as the turn begins and as an input joins it, forgotten as it
// ends. Each ask keeps the login of the turn that raised it ("askorigin:<session>:<request>")
// till it is over: who may answer it does not change as others speak meanwhile.
type origins struct {
	mu sync.Mutex
	// turn: by session, the turn going on, as seen begun.
	turn map[string]*turnOf
	// pending: by session, the inputs given with no turn seen going on: they begin the next.
	pending map[string][]string
	// inputs: by input id, whose it is (noteInput).
	inputs map[string]noted
	pruned time.Time
	// last: by session, whose the input given to it last was: outside a guest's channel,
	// whose a turn it begins itself is, as before.
	last map[string]gate.Identity
	// ended: by session, whose its turn that ended last was: what its agent wrote in it is of that.
	ended map[string]gate.Identity
	// endedInputs: by session, the input IDs of the turn that ended last, so all real human
	// initiators stay traceable even after NoticeTurnEnd (including multi-user turns where lesser
	// collapsed ended to unknownOrigin).
	endedInputs map[string][]string
}

// turnOf is a turn going on.
type turnOf struct {
	self   bool           // begun with no input
	base   *gate.Identity // whose it is as a whole: kept across a restart, or set (tests)
	inputs []string       // that began and joined it, in order
}

type noted struct {
	o  gate.Identity
	at time.Time
}

// keptOrigin is an identity as the store keeps it.
type keptOrigin struct {
	Limited bool   `json:"limited,omitempty"`
	App     string `json:"app"`
	Login   string `json:"login,omitempty"`
	Name    string `json:"name,omitempty"`
	// Local: by this machine's own way in, logged in as the login (gate.Identity.Local).
	Local bool `json:"local,omitempty"`
}

func originKey(id string) string             { return "origin:" + id }
func lastOriginKey(id string) string         { return "lastorigin:" + id }
func askOriginKey(id, request string) string { return "askorigin:" + id + ":" + request }

// noOne is the origin of a turn whose is not known, in a channel a guest enters: a guest
// login with no channels.
func (s *Server) noOne() gate.Identity { return s.webWho(unknownOrigin, "?") }

// keepOrigin keeps o under key ("" forgets it).
func (s *Server) keepOrigin(key string, o *gate.Identity) {
	if s.st == nil {
		return
	}
	v := ""
	if o != nil {
		b, _ := json.Marshal(keptOrigin{App: o.App, Login: o.Login, Name: o.Name, Local: o.Local, Limited: o.Limited})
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
	if k.App == gate.HostID { // this machine's own way in, as no one
		return gate.HostIdentity, true
	}
	o := s.identity(k.App, k.Login, k.Name)
	o.Local, o.Limited = k.Local, k.Limited
	return o, true
}

// originFor is whose an input c gives now is: c's, or for an agent's ir (via: the session it runs
// in, c.session or the request's caller) that session's turn's.
func (s *Server) originFor(c caller, via string) gate.Identity {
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
	return o
}

// noteInput notes that input, about to be given to session id, is o's: the turn it begins or
// joins is (at most) o's.
func (s *Server) noteInput(id, input string, o gate.Identity) {
	o.Session = ""
	now := time.Now()
	changed := false
	// Kept too as it changes (outside the lock: the store's): a turn it begins itself after a
	// restart is still that one's (selfBegun), not its opener's (#1164: another Iridium's agent's
	// became that Iridium's).
	defer func() {
		if changed {
			s.keepOrigin(lastOriginKey(id), &o)
		}
	}()
	s.turns.mu.Lock()
	defer s.turns.mu.Unlock()
	s.turns.init()
	if input != "" {
		s.turns.inputs[input] = noted{o, now}
	}
	if id != "" {
		was, ok := s.turns.last[id]
		changed = !ok || was != o
		s.turns.last[id] = o
	}
	// One never given (a desktop's, one that failed) is let go of after a day.
	if now.Sub(s.turns.pruned) > time.Hour {
		s.turns.pruned = now
		for k, n := range s.turns.inputs {
			if now.Sub(n.at) > 24*time.Hour {
				delete(s.turns.inputs, k)
			}
		}
	}
}

// unnoteInput forgets input, not given after all.
func (s *Server) unnoteInput(input string) {
	s.turns.mu.Lock()
	delete(s.turns.inputs, input)
	s.turns.mu.Unlock()
}

func (o *origins) init() {
	if o.turn == nil {
		o.turn, o.pending, o.inputs = map[string]*turnOf{}, map[string][]string{}, map[string]noted{}
		o.last, o.ended, o.endedInputs = map[string]gate.Identity{}, map[string]gate.Identity{}, map[string][]string{}
	}
}

// originNotice follows the turns (the Manager's notices, as they happen): which inputs each is
// of; the kept origin with it; an ask keeps its turn's; one over forgets it.
func (s *Server) originNotice(n session.Notice) {
	id := n.Session
	switch n.Kind {
	case session.NoticeTaken:
		s.turns.mu.Lock()
		s.turns.init()
		t := s.turns.turn[id]
		if t != nil {
			t.inputs = append(t.inputs, n.Text)
		} else {
			s.turns.pending[id] = append(s.turns.pending[id], n.Text)
		}
		s.turns.mu.Unlock()
		if t != nil {
			s.keepTurn(id)
		}
	case session.NoticeTurnStart:
		s.turns.mu.Lock()
		s.turns.init()
		t := &turnOf{self: n.Input == ""}
		if n.Input != "" {
			t.inputs = append(t.inputs, n.Input)
		}
		for _, in := range s.turns.pending[id] {
			if in != n.Input {
				t.inputs = append(t.inputs, in)
			}
		}
		delete(s.turns.pending, id)
		s.turns.turn[id] = t
		s.turns.mu.Unlock()
		s.keepTurn(id)
	case session.NoticeTurnEnd, session.NoticeEnded:
		o, ok := s.originNow(id, true)
		s.turns.mu.Lock()
		s.turns.init()
		var lastInputs []string
		if live := s.turns.turn[id]; live != nil {
			lastInputs = slices.Clone(live.inputs)
		}
		delete(s.turns.turn, id)
		delete(s.turns.pending, id)
		if ok {
			s.turns.ended[id] = o
		}
		if len(lastInputs) > 0 {
			s.turns.endedInputs[id] = lastInputs
		}
		s.turns.mu.Unlock()
		s.keepOrigin(originKey(id), nil)
	case session.NoticeAsk:
		if n.Ask == nil {
			return
		}
		if o, ok := s.originNow(id, true); ok && o.Login != unknownOrigin {
			s.keepOrigin(askOriginKey(id, n.Ask.RequestID), &o)
		}
	case session.NoticeAskDone:
		s.keepOrigin(askOriginKey(id, n.RequestID), nil)
	}
}

// keepTurn keeps whose session id's turn going on is, as it is now.
func (s *Server) keepTurn(id string) {
	if o, ok := s.originNow(id, true); ok {
		s.keepOrigin(originKey(id), &o)
	}
}

// askOriginOf is whose turn raised ask request of session id: as the other Iridium that runs it
// says (farAskOrigin), else as kept, else whose turn it runs.
func (s *Server) askOriginOf(id, request string) (gate.Identity, bool) {
	if o, ok := s.farAskOrigin(id, request); ok {
		return o, true
	}
	if o, ok := s.keptOriginOf(askOriginKey(id, request)); ok {
		return o, true
	}
	return s.originOf(id)
}

// actsAs is who an agent's ir in session id acts as (kumo, 2026-12-09: 谁叫的给谁; 远端和本地一样):
// the person its turn is for (originOf), for an agent run here and for another Iridium's, its ir
// sent on from there (linkAgent), alike. False: none known, or the host's: the caller as it came.
func (s *Server) actsAs(id string) (gate.Identity, bool) {
	o, ok := s.originOf(id)
	if !ok || o.App == gate.HostID {
		return gate.Identity{}, false
	}
	return o, true
}

// originOf is whose turn session id runs: of the inputs that began and joined it; with none seen
// going on, as kept (one going on across a restart), else as one it began itself (selfBegun).
func (s *Server) originOf(id string) (gate.Identity, bool) { return s.originNow(id, false) }

// originNow is originOf; on: a turn is known to go on (a notice of it, its usage), so that one
// kept is of it.
func (s *Server) originNow(id string, on bool) (gate.Identity, bool) {
	s.turns.mu.Lock()
	var t turnOf
	live := s.turns.turn[id]
	if live != nil {
		t = *live
		t.inputs = slices.Clone(live.inputs)
	}
	pending := slices.Clone(s.turns.pending[id])
	s.turns.mu.Unlock()
	if live != nil {
		return s.turnOrigin(id, t)
	}
	// None seen begun: one going on before a restart, as kept, with what was given since.
	if k, ok := s.keptOriginOf(originKey(id)); ok {
		if on {
			return s.turnOrigin(id, turnOf{base: &k, inputs: pending})
		}
		if in, known := s.inTurn(id); in || !known {
			return s.turnOrigin(id, turnOf{base: &k, inputs: pending})
		}
		s.keepOrigin(originKey(id), nil) // its turn ended as the daemon was down
	}
	return s.turnOrigin(id, turnOf{self: true, inputs: pending})
}

// inTurn: session id's agent has a turn going on; known: as far as Iridium can tell (it hosts it,
// past reading again what it said before a restart).
func (s *Server) inTurn(id string) (in, known bool) {
	if s.m == nil {
		return false, false
	}
	return s.ss.InTurn(id)
}

// turnOrigin is whose turn t of session id is: the lesser of whose it is as a whole, of its
// agent's own (self), and of each input's (one no one's is as its agent's own). For one another
// Iridium runs for this one, its agent's own is that Iridium's app's (farSelf), and makes the
// turn that app's whole: no person's here.
func (s *Server) turnOrigin(id string, t turnOf) (gate.Identity, bool) {
	if app, ok := s.farSelf(id); ok && s.ownPart(t) {
		return app, true
	}
	var o *gate.Identity
	add := func(x gate.Identity, ok bool) {
		switch {
		case !ok:
		case o == nil:
			o = &x
		default:
			y := s.lesser(*o, x)
			o = &y
		}
	}
	if t.base != nil {
		add(*t.base, true)
	}
	if t.self {
		add(s.selfBegun(id))
	}
	for _, in := range t.inputs {
		s.turns.mu.Lock()
		n, ok := s.turns.inputs[in]
		s.turns.mu.Unlock()
		if ok {
			add(n.o, true)
		} else {
			add(s.selfBegun(id))
		}
	}
	if o == nil {
		add(s.selfBegun(id))
	}
	if o == nil {
		return gate.Identity{}, false
	}
	return *o, true
}

// farSelf is the app of the Iridium that runs session id for this one (farRuns), as its TOKEN is.
func (s *Server) farSelf(id string) (gate.Identity, bool) {
	if !s.farRuns(id) {
		return gate.Identity{}, false
	}
	app := s.far.Far(id)
	if info, ok := s.gate().Endpoint(app); ok {
		return s.gate().IdentityOf(info), true
	}
	return s.identity(app, "", ""), true
}

// ownPart: turn t has a part of its agent's own (turnOrigin's self): begun with no input, or by
// none, or an input of no one's here.
func (s *Server) ownPart(t turnOf) bool {
	if t.self || t.base == nil && len(t.inputs) == 0 {
		return true
	}
	s.turns.mu.Lock()
	defer s.turns.mu.Unlock()
	for _, in := range t.inputs {
		if _, ok := s.turns.inputs[in]; !ok {
			return true
		}
	}
	return false
}

// lesser is whose a turn of a's that b's input joins (or the other way) is: never the more
// not a guest. The same one, or both not a guest: a's (the first's); one not a guest: the other's; two
// others, a guest: a guest with no channels (neither's channels).
func (s *Server) lesser(a, b gate.Identity) gate.Identity {
	if a.App == b.App && a.Login == b.Login {
		return a
	}
	ta, tb := s.nonGuestID(a), s.nonGuestID(b)
	switch {
	case ta && tb:
		return a
	case ta:
		return b
	case tb:
		return a
	}
	return s.noOne()
}

// selfBegun is whose a turn session id's agent begins itself is (no input: a background task's
// end, a wake-up it set; or one no one gave, as a subscription's event): in a channel a guest
// login enters, a guest with no channels, whoever spoke last (kumo, 2026-11-30: fail
// closed); elsewhere, as before, whose the input given to it last was (kept across a restart:
// lastOriginKey), else its opener's (the host if none). The one rule for it: change it here.
func (s *Server) selfBegun(id string) (gate.Identity, bool) {
	if s.st != nil && s.guestAround(id) {
		return s.noOne(), true
	}
	s.turns.mu.Lock()
	o, ok := s.turns.last[id]
	s.turns.mu.Unlock()
	if ok {
		return o, true
	}
	if s.st == nil {
		return gate.Identity{}, false
	}
	// Since a restart: the one whose input it was given last, as kept.
	if o, ok := s.keptOriginOf(lastOriginKey(id)); ok {
		s.turns.mu.Lock()
		s.turns.init()
		s.turns.last[id] = o
		s.turns.mu.Unlock()
		return o, true
	}
	// One run for another Iridium (linkOrigin), since a restart: its person whose input was
	// given it last, as Owner counts it; never this one's host, who opened it for that one.
	if whose := s.remoteHolder(id); whose != "" {
		login := s.st.LastLogin(id, whose)
		return s.identity(whose, login, cmp.Or(s.st.Kept(usageNameKey(api.Sender(whose, login))), login)), true
	}
	op := s.st.Opener(id)
	if op == "" || op == gate.HostID {
		return gate.HostIdentity, op != ""
	}
	if info, ok := s.gate().Endpoint(op); ok {
		return s.gate().IdentityOf(info), true
	}
	return gate.Identity{}, false
}

// openerOf is the person who opened session id, or, for one another agent started (spawnedOf),
// who opened that one; as far as known.
func (s *Server) openerOf(id string) (gate.Identity, bool) {
	if s.st == nil {
		return gate.Identity{}, false
	}
	for range 8 {
		if op := s.st.Opener(id); op != "" {
			if op == gate.HostID {
				return gate.HostIdentity, true
			}
			info, ok := s.gate().Endpoint(op)
			return s.gate().IdentityOf(info), ok
		}
		sp := s.spawnedOf(id)
		if sp == nil || sp.By == "" || sp.By == id {
			break
		}
		id = sp.By
	}
	return gate.Identity{}, false
}

// saidOrigin is whose turn session id's agent wrote what it says now in: the one going on, else
// the one that ended last (words said as it ended are of it).
func (s *Server) saidOrigin(id string) (gate.Identity, bool) {
	s.turns.mu.Lock()
	_, live := s.turns.turn[id]
	o, ended := s.turns.ended[id]
	s.turns.mu.Unlock()
	if !live && ended {
		return o, true
	}
	return s.originOf(id)
}

// isRealInitiator reports whether o identifies a real caller/person rather than unknownOrigin
// or a bare linked-node app without a login (such as farSelf).
func (s *Server) isRealInitiator(o gate.Identity) bool {
	if o.App == "" || o.Login == unknownOrigin {
		return false
	}
	if o.Login == "" && s.isNodeApp(o.App) {
		return false
	}
	return true
}

// inputOrigin resolves the turn initiator of input (or session's most recent turn/input) for
// Iridium-driven continuations (goOn: mark-required nudge, quota-back, restart resume) so the
// resumed turn keeps the same human initiator chain.
func (s *Server) inputOrigin(id, input string) (gate.Identity, bool) {
	s.turns.mu.Lock()
	var candidates []gate.Identity
	if input != "" {
		if n, ok := s.turns.inputs[input]; ok {
			candidates = append(candidates, n.o)
		}
	}
	if o, ok := s.turns.ended[id]; ok {
		candidates = append(candidates, o)
	}
	for _, in := range s.turns.endedInputs[id] {
		if n, ok := s.turns.inputs[in]; ok {
			candidates = append(candidates, n.o)
		}
	}
	if o, ok := s.turns.last[id]; ok {
		candidates = append(candidates, o)
	}
	s.turns.mu.Unlock()
	for _, o := range candidates {
		if s.isRealInitiator(o) {
			return o, true
		}
	}
	if o, ok := s.keptOriginOf(lastOriginKey(id)); ok && s.isRealInitiator(o) {
		return o, true
	}
	if whose := s.remoteHolder(id); whose != "" && s.st != nil {
		if login := s.st.LastLogin(id, whose); login != "" {
			return s.identity(whose, login, cmp.Or(s.st.Kept(usageNameKey(api.Sender(whose, login))), login)), true
		}
	}
	return gate.Identity{}, false
}

// turnInitiators returns every real initiator associated with session id's current (or most
// recently ended) turn, walking up subagent Parent / dispatched Launcher chains when id has
// none of its own. Unlike originOf (which collapses multiple inputs via lesser for fail-closed
// permissions), this preserves every real human initiator and never returns unknownOrigin.
func (s *Server) turnInitiators(id string) []gate.Identity {
	var out []gate.Identity
	seen := map[string]bool{}
	add := func(o gate.Identity) {
		if !s.isRealInitiator(o) {
			return
		}
		key := o.App + "\x00" + o.Login
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, o)
	}
	cur := id
	for range 16 {
		if cur == "" {
			break
		}
		s.turns.mu.Lock()
		var base *gate.Identity
		var inputs []string
		if live := s.turns.turn[cur]; live != nil {
			base = live.base
			inputs = append(inputs, live.inputs...)
		}
		inputs = append(inputs, s.turns.pending[cur]...)
		for _, in := range inputs {
			if n, ok := s.turns.inputs[in]; ok {
				add(n.o)
			}
		}
		ended, hasEnded := s.turns.ended[cur]
		endedIns := slices.Clone(s.turns.endedInputs[cur])
		var endedFromInputs []gate.Identity
		for _, in := range endedIns {
			if n, ok := s.turns.inputs[in]; ok {
				endedFromInputs = append(endedFromInputs, n.o)
			}
		}
		last, hasLast := s.turns.last[cur]
		s.turns.mu.Unlock()

		if base != nil {
			add(*base)
		}
		if len(out) > 0 {
			return out
		}
		if k, ok := s.keptOriginOf(originKey(cur)); ok {
			add(k)
			if len(out) > 0 {
				return out
			}
		}
		for _, o := range endedFromInputs {
			add(o)
		}
		if hasEnded {
			add(ended)
		}
		if len(out) > 0 {
			return out
		}
		if hasLast {
			add(last)
			if len(out) > 0 {
				return out
			}
		}
		if o, ok := s.keptOriginOf(lastOriginKey(cur)); ok {
			add(o)
			if len(out) > 0 {
				return out
			}
		}
		if whose := s.remoteHolder(cur); whose != "" && s.st != nil {
			if login := s.st.LastLogin(cur, whose); login != "" {
				add(s.identity(whose, login, cmp.Or(s.st.Kept(usageNameKey(api.Sender(whose, login))), login)))
				if len(out) > 0 {
					return out
				}
			}
		}
		next := ""
		if s.ss != nil {
			if st, err := s.ss.State(cur); err == nil {
				if st.Subagent && st.Parent != "" {
					next = st.Parent
				} else if st.Launcher != "" && !st.Own {
					next = st.Launcher
				}
			}
		}
		if next == "" {
			if sp := s.spawnedOf(cur); sp != nil && sp.By != "" {
				next = sp.By
			}
		}
		if next == "" || next == cur {
			break
		}
		cur = next
	}
	if op, ok := s.openerOf(id); ok {
		add(op)
	}
	return out
}

// joinedOrigin is whose session id's turn going on is once an input of o's joins it: the lesser
// of the two, as turnOrigin makes it. None going on: o's, the turn it begins.
func (s *Server) joinedOrigin(id string, o gate.Identity) gate.Identity {
	o.Session = ""
	s.turns.mu.Lock()
	_, live := s.turns.turn[id]
	s.turns.mu.Unlock()
	if !live {
		if in, _ := s.inTurn(id); !in {
			return o
		}
	}
	if x, ok := s.originOf(id); ok {
		return s.lesser(x, o)
	}
	return o
}

// TurnFor is the channel session id's turn begun by input is for (session.Options.For): the one
// its call came from (the input's injection); another Iridium's call's, "<whose>/<its channel>"
// (linkWhose: as PeerUsage answers it, #1255); a turn it began itself, its home channel (homeOf,
// as route.Router.Of); else none ("": the turn answers no call).
func (s *Server) TurnFor(id, input string) string {
	if s == nil {
		return ""
	}
	if input != "" {
		if ch, ok := s.st.InjectionChannel(id, input); ok {
			return ch
		}
		if c, ok := s.st.InputCall(id, input); ok && c.Ir != "" && c.Channel != "" && s.links != nil {
			if l, ok := s.links.Get(c.Ir); ok {
				return linkWhose(l) + "/" + c.Channel
			}
		}
	} else if ch := s.homeOf(id); ch != "" {
		return ch
	}
	return ""
}

// Owner is the ID usage of session id's turn is counted to: its origin's, and the app it came by
// (session.Options.Owner): an app's login, that app, the login counted as "<app>/<login>"
// (usageLogin).
func (s *Server) Owner(id string) (who, via string) {
	if s == nil {
		return "", ""
	}
	// A session run for another Iridium: its use is that Iridium's (the caller there, the input
	// says: session.payer), never this one's own; a turn no input of its began, the caller there
	// whose input was given to it last.
	if whose := s.remoteHolder(id); whose != "" {
		if login := s.st.LastLogin(id, whose); login != "" {
			return api.Sender(whose, login), whose
		}
		return whose, ""
	}
	o, ok := s.originNow(id, true)
	// One another Iridium runs for this one, a turn of that one's own (farSelf): counted to whose
	// input was given it last (selfBegun), never to that Iridium's app.
	if app, far := s.farSelf(id); far && ok && o == app {
		o, ok = s.selfBegun(id)
	}
	if !ok {
		// No one known to begin it (its opener removed): counted to who opened it all the same.
		return s.st.Opener(id), ""
	}
	if o.Login == unknownOrigin {
		return s.st.Opener(id), "" // counted to who opened it, as before
	}
	if !o.Web() && !o.Host() && o.Login != "" {
		return s.loginID(o.App, o.Login), s.usageVia(o.App)
	}
	return o.ID(), ""
}

// farAskOrigin is whose turn here raised ask request of session id, one another Iridium runs for
// this one: as that one says with the ask (api.Ask.For, its last state), this one's caller it
// was given by (callBy's Who). False: it runs here, or that one says none (one before 0.2.121).
func (s *Server) farAskOrigin(id, request string) (gate.Identity, bool) {
	if s.far == nil {
		return gate.Identity{}, false
	}
	st, _ := s.far.FarLast(id)
	if st == nil {
		return gate.Identity{}, false
	}
	for _, a := range st.Asks {
		if a.RequestID == request && a.For != "" {
			return s.whoIdentity(a.For), true
		}
	}
	return gate.Identity{}, false
}

// whoIdentity is the caller callBy names who (its Who, an ID): the host, a person, a bot's login.
func (s *Server) whoIdentity(who string) gate.Identity {
	if id, ok := s.identityOf(who); ok {
		return id
	}
	return s.identity(s.self, who, "")
}
