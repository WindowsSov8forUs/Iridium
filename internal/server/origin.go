package server

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// The login a turn is for (docs/may.md): of the input that began it. A person's
// message is for that person; a message an agent sends with ir from session S, or a session it
// starts, for S's own turn's login, down the chain to the first person. An agent's ir acts as
// that login (within its app's), not as whoever first opened the session.
//
// An origin belongs to an input, not to the session (kumo, 2026-11-30): it is noted for the input
// before it is given (noteInput), and a turn takes the origins of the inputs that began and joined
// it: the one its agent's driver says began it (session.NoticeTurnStart's Input), those given
// since the last turn ended, and those given while it runs (session.NoticeTaken). It is the
// first's from its start to its end: the words of another that join it, a guest's too, are given
// to the agent and change nothing of whose it is (kumo, 2026-12-15: an agent that loses its
// person to a word put in stops working unseen). A turn begun with no input (a background task's
// end, a wake-up it set), or by one no one's (a subscription's event, a script's words), is
// selfBegun's. None is for a turn after its end.
//
// Kept in memory, and for a turn going on in the store too (meta "origin:<session>", the identity
// alone: app, login, name), so that a turn running or waiting on an ask across a restart is for
// the same login after it: written once when the turn begins, forgotten as it
// ends. Each ask keeps the login of the turn that raised it ("askorigin:<session>:<request>")
// till it is over: who may answer it does not change as others speak meanwhile.
type origins struct {
	mu sync.Mutex
	// turn: by session, the turn going on, as seen begun.
	turn map[string]*turnOf
	// Pending inputs have been given to the driver before their turn was seen to start.
	pending map[string][]takenInput
	// inputs: by input id, whose it is (noteInput).
	inputs map[string]noted
	pruned time.Time
	// last: the last turn to begin, or the login which opened the session.
	last map[string]gate.Identity
	// ended: by session, whose its turn that ended last was: what its agent wrote in it is of that.
	ended map[string]gate.Identity
	// endedInputs: by session, the input IDs of the turn that ended last, so all real human
	// initiators stay traceable even after NoticeTurnEnd (a turn others' words joined is its
	// first's alone).
	endedInputs map[string][]string
	// changes: when each change of access was last made (enforce), for the inputs accepted before
	// it whose turn begins after it.
	changes map[accessChange]time.Time
}

// turnOf is a turn going on.
type turnOf struct {
	id      string
	base    *gate.Identity  // fixed at turn start; grants are always read at use
	inputs  []string        // all participants, for notification and attribution
	revoked map[string]bool // canonical holder keys revoked on this turn (#253, #320)
}

type takenInput struct {
	input string
	turn  string
}

func (in takenInput) belongs(turn string) bool {
	return in.turn == "" || turn == "" || in.turn == turn
}

type noted struct {
	session string
	o       gate.Identity
	at      time.Time
}

// keptOrigin is an identity as the store keeps it.
type keptOrigin struct {
	Limited bool   `json:"limited,omitempty"`
	App     string `json:"app"`
	Login   string `json:"login,omitempty"`
	Name    string `json:"name,omitempty"`
	NotedAt int64  `json:"notedAt,omitempty"`
	// Local: by this machine's own way in, logged in as the login (gate.Identity.Local).
	Local bool `json:"local,omitempty"`
}

func originKey(id string) string             { return "origin:" + id }
func lastOriginKey(id string) string         { return "lastorigin:" + id }
func turnOriginKey(id, turn string) string   { return "turnorigin:" + id + ":" + turn }
func askOriginKey(id, request string) string { return "askorigin:" + id + ":" + request }
func turnStateKey(id string) string          { return "turnstate:" + id }

const inputOriginPrefix = "inputorigin:"

func inputOriginKey(id, input string) string { return inputOriginPrefix + id + ":" + input }

// keptTurnState persists multi-input turn participants and self-revoked holder keys across a
// restart so revocations never silently reappear (#357, #359).
type keptTurnState struct {
	Turn    string   `json:"turn,omitempty"`
	Inputs  []string `json:"inputs,omitempty"`
	Revoked []string `json:"revoked,omitempty"`
}

func snapshotTurnStateLocked(t *turnOf) *keptTurnState {
	if t == nil || (len(t.inputs) <= 1 && len(t.revoked) == 0) {
		return nil
	}
	st := &keptTurnState{Turn: t.id, Inputs: slices.Clone(t.inputs)}
	if len(t.revoked) > 0 {
		st.Revoked = slices.Sorted(maps.Keys(t.revoked))
	}
	return st
}

func (s *Server) keepTurnState(id string, st *keptTurnState) {
	if s == nil || s.st == nil || id == "" {
		return
	}
	key := turnStateKey(id)
	if st == nil || (len(st.Inputs) <= 1 && len(st.Revoked) == 0) {
		if err := s.st.ForgetKept(key); err != nil {
			s.logf("server: forgetting %s: %v", key, err)
		}
		return
	}
	b, _ := json.Marshal(st)
	if err := s.st.Keep(key, string(b)); err != nil {
		s.logf("server: keeping %s: %v", key, err)
	}
}

func (s *Server) keptTurnStateOf(id string) (keptTurnState, bool) {
	if s == nil || s.st == nil || id == "" {
		return keptTurnState{}, false
	}
	v := s.st.Kept(turnStateKey(id))
	if v == "" {
		return keptTurnState{}, false
	}
	var st keptTurnState
	if json.Unmarshal([]byte(v), &st) != nil {
		return keptTurnState{}, false
	}
	return st, true
}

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
// in, c.session or the request's caller) that session's turn's. A Bot's is its creator's: what it
// begins has their rights exactly (kumo, 2026-12-20), whatever message it answers.
func (s *Server) originFor(c caller, via string) gate.Identity {
	o := c.Identity
	if owner, ok := s.botOwnerIdentity(c.App); ok && c.Bot && !c.byAgent() {
		o = owner
	}
	if via == "" {
		via = c.session
	}
	if via != "" && (c.agent || c.socket || c.session != "") {
		if x, ok := s.originOf(via); ok {
			if s.turnHolderActive(via, x) {
				o = x
			} else if h, has, allRev := s.effectiveTurnHolder(via); allRev || has {
				o = h
			} else {
				o = s.noOne()
			}
		}
	}
	o.Session = ""
	return o
}

// noteInput notes that input, about to be given to session id, is o's: the turn it begins or
// joins is (at most) o's. It returns true when input was newly recorded by this call.
func (s *Server) noteInput(id, input string, o gate.Identity) bool {
	o.Session = ""
	now := time.Now()
	created := input != ""
	if id != "" && input != "" && s.st != nil && o.App != "" {
		key := inputOriginKey(id, input)
		b, _ := json.Marshal(keptOrigin{App: o.App, Login: o.Login, Name: o.Name, Local: o.Local, Limited: o.Limited, NotedAt: now.UnixMilli()})
		if inserted, err := s.st.KeepFirst(key, string(b)); err != nil {
			s.logf("server: keeping %s: %v", key, err)
		} else if !inserted {
			created = false
			if saved, ok := s.keptOriginOf(key); ok {
				o = saved
			}
		}
	}
	changed, prune := false, false
	// Kept too as it changes (outside the lock: the store's): a turn it begins itself after a
	// restart is still that one's (selfBegun), not its opener's (#1164: another Iridium's agent's
	// became that Iridium's).
	defer func() {
		if changed {
			s.keepOrigin(lastOriginKey(id), &o)
		}
		if prune {
			s.pruneInputOrigins(now)
		}
	}()
	s.turns.mu.Lock()
	defer s.turns.mu.Unlock()
	s.turns.init()
	if input != "" {
		if prev, had := s.turns.inputs[input]; had {
			created = false
			o = prev.o
		} else {
			s.turns.inputs[input] = noted{session: id, o: o, at: now}
		}
	}
	// A numbered input is only an offer: it can wait, be cancelled or fail. Only
	// seeding a new session (no input ID) and starting a turn change its predecessor.
	if id != "" && input == "" {
		was, ok := s.turns.last[id]
		changed = !ok || was != o
		s.turns.last[id] = o
	}
	// One never given (a desktop's, one that failed) is let go of after a day.
	if now.Sub(s.turns.pruned) > time.Hour {
		s.turns.pruned = now
		prune = true
		for k, n := range s.turns.inputs {
			if now.Sub(n.at) > 24*time.Hour {
				delete(s.turns.inputs, k)
			}
		}
		maps.DeleteFunc(s.turns.changes, func(_ accessChange, at time.Time) bool { return now.Sub(at) > 24*time.Hour })
	}
	return created
}

// changed notes a change of access, made now.
func (o *origins) changed(c accessChange) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.changes == nil {
		o.changes = map[accessChange]time.Time{}
	}
	o.changes[c] = time.Now()
}

// changedSince is the changes of access made since input was noted; one noted before a restart,
// all made since the restart.
func (o *origins) changedSince(input string) []accessChange {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []accessChange
	for c, at := range o.changes {
		if !at.Before(o.inputs[input].at) {
			out = append(out, c)
		}
	}
	return out
}

func (s *Server) forgetInputOrigin(id, input string) {
	if s.st != nil && id != "" && input != "" {
		if err := s.st.ForgetKept(inputOriginKey(id, input)); err != nil {
			s.logf("server: forgetting input origin: %v", err)
		}
	}
}

func (s *Server) pruneInputOrigins(now time.Time) {
	if s.st == nil {
		return
	}
	rows, err := s.st.KeptUnder(inputOriginPrefix)
	if err != nil {
		return
	}
	for key, raw := range rows {
		id, input, ok := strings.Cut(strings.TrimPrefix(key, inputOriginPrefix), ":")
		var o keptOrigin
		if !ok || json.Unmarshal([]byte(raw), &o) != nil || o.NotedAt > now.Add(-24*time.Hour).UnixMilli() {
			continue
		}
		if _, _, accepted := s.st.InputOf(input); !accepted {
			s.forgetInputOrigin(id, input)
		}
	}
}

func (s *Server) turnInputID(id string) string {
	if s == nil || id == "" {
		return ""
	}
	s.turns.mu.Lock()
	defer s.turns.mu.Unlock()
	if live := s.turns.turn[id]; live != nil && len(live.inputs) > 0 {
		return live.inputs[0]
	}
	if pending := s.turns.pending[id]; len(pending) > 0 {
		return pending[0].input
	}
	return ""
}

func (s *Server) hasNotedInput(id, input string) bool {
	if input == "" {
		return false
	}
	s.turns.mu.Lock()
	n, ok := s.turns.inputs[input]
	s.turns.mu.Unlock()
	if ok && (n.session == "" || n.session == id) {
		return true
	}
	_, ok = s.keptOriginOf(inputOriginKey(id, input))
	return ok
}

// unnoteInput forgets input, not given after all.
func (s *Server) unnoteInput(input string) {
	s.turns.mu.Lock()
	n := s.turns.inputs[input]
	delete(s.turns.inputs, input)
	for id, pending := range s.turns.pending {
		pending = slices.DeleteFunc(pending, func(t takenInput) bool { return t.input == input })
		if len(pending) == 0 {
			delete(s.turns.pending, id)
		} else {
			s.turns.pending[id] = pending
		}
	}
	s.turns.mu.Unlock()
	if s.st != nil {
		if _, _, accepted := s.st.InputOf(input); !accepted {
			s.forgetInputOrigin(n.session, input)
		}
	}
}

func (o *origins) init() {
	if o.turn == nil {
		o.turn, o.pending, o.inputs = map[string]*turnOf{}, map[string][]takenInput{}, map[string]noted{}
		o.last, o.ended, o.endedInputs = map[string]gate.Identity{}, map[string]gate.Identity{}, map[string][]string{}
	}
}

// originNotice follows the turns (the Manager's notices, as they happen): which inputs each is
// of; the kept origin with it; an ask keeps its turn's; one over forgets it.
func (s *Server) originNotice(n session.Notice) {
	id := n.Session
	switch n.Kind {
	case session.NoticeTaken:
		if n.Text == "" {
			return
		}
		s.turns.mu.Lock()
		s.turns.init()
		t := s.turns.turn[id]
		joined := t != nil && (n.Turn == "" || t.id == "" || t.id == n.Turn)
		var snap *keptTurnState
		if joined {
			if !slices.Contains(t.inputs, n.Text) {
				t.inputs = append(t.inputs, n.Text)
			}
			snap = snapshotTurnStateLocked(t)
		} else {
			s.turns.pending[id] = append(s.turns.pending[id], takenInput{input: n.Text, turn: n.Turn})
		}
		s.turns.mu.Unlock()
		if joined {
			if snap != nil {
				s.keepTurnState(id, snap)
			}
			s.refreshTurnHolders(id)
		}
	case session.NoticeTurnStart:
		explicitInput := n.Input
		if n.Input == "" && n.Reports == "" {
			s.turns.mu.Lock()
			for _, in := range s.turns.pending[id] {
				if in.belongs(n.Turn) {
					n.Input = in.input
					break
				}
			}
			s.turns.mu.Unlock()
		}
		t := &turnOf{id: n.Turn}
		if o, ok := s.beginOrigin(n); ok {
			t.base = &o
		}
		savedState, hasSaved := s.keptTurnStateOf(id)
		sameTurn := hasSaved && savedState.Turn != "" && n.Turn != "" && savedState.Turn == n.Turn
		s.turns.mu.Lock()
		s.turns.init()
		if n.Input != "" {
			t.inputs = append(t.inputs, n.Input)
		}
		if sameTurn {
			for _, in := range savedState.Inputs {
				if in != "" && !slices.Contains(t.inputs, in) {
					t.inputs = append(t.inputs, in)
				}
			}
			if len(savedState.Revoked) > 0 {
				t.revoked = make(map[string]bool, len(savedState.Revoked))
				for _, rk := range savedState.Revoked {
					t.revoked[rk] = true
				}
			}
		}
		if prev := s.turns.turn[id]; prev != nil && prev.id != "" && prev.id == n.Turn {
			for _, in := range prev.inputs {
				if in != "" && !slices.Contains(t.inputs, in) {
					t.inputs = append(t.inputs, in)
				}
			}
			if len(prev.revoked) > 0 {
				if t.revoked == nil {
					t.revoked = make(map[string]bool, len(prev.revoked))
				}
				maps.Copy(t.revoked, prev.revoked)
			}
		}
		// An explicit background report keeps the reported task's origin.
		if n.Reports == "" || explicitInput != "" {
			var next []takenInput
			for _, in := range s.turns.pending[id] {
				if in.input == n.Input {
					continue
				}
				if in.belongs(n.Turn) {
					if !slices.Contains(t.inputs, in.input) {
						t.inputs = append(t.inputs, in.input)
					}
				} else {
					next = append(next, in)
				}
			}
			if len(next) == 0 {
				delete(s.turns.pending, id)
			} else {
				s.turns.pending[id] = next
			}
		}
		s.turns.turn[id] = t
		snap := snapshotTurnStateLocked(t)
		carry := t.base != nil && s.isRealInitiator(*t.base) && s.turns.last[id] != *t.base
		if carry {
			s.turns.last[id] = *t.base
		}
		s.turns.mu.Unlock()
		s.keepOrigin(originKey(id), t.base)
		if snap != nil || hasSaved {
			s.keepTurnState(id, snap)
		}
		// A restart can interrupt this turn before its end is recorded.
		if n.Turn != "" && t.base != nil {
			key := turnOriginKey(id, n.Turn)
			s.keepOrigin(key, t.base)
			if explicitInput != "" {
				if _, saved := s.keptOriginOf(key); saved {
					s.forgetInputOrigin(id, explicitInput)
				}
			}
		}
		if carry {
			s.keepOrigin(lastOriginKey(id), t.base)
		}
		s.refreshTurnHolders(id)
		if changes := s.turns.changedSince(n.Input); n.Input != "" && len(changes) > 0 {
			go s.enforceBegun(changes, id, t) // interrupting waits for the agent: not here
		}
	case session.NoticeTurnEnd, session.NoticeEnded:
		o, ok := s.originNow(id, true)
		s.turns.mu.Lock()
		s.turns.init()
		var lastInputs []string
		if live := s.turns.turn[id]; live != nil {
			lastInputs = slices.Clone(live.inputs)
		}
		delete(s.turns.turn, id)
		if pending := slices.DeleteFunc(s.turns.pending[id], func(in takenInput) bool {
			return in.turn == "" || in.turn == n.Turn
		}); len(pending) == 0 {
			delete(s.turns.pending, id)
		} else {
			s.turns.pending[id] = pending
		}
		if ok {
			s.turns.ended[id] = o
		}
		if len(lastInputs) > 0 {
			s.turns.endedInputs[id] = lastInputs
		}
		// The turn it begins itself next (a background task's end) goes on with this one's person
		// (selfBegun), not with one whose words only joined it (StarFreedomX, 2026-12-14).
		carry := ok && s.isRealInitiator(o) && s.turns.last[id] != o
		if carry {
			s.turns.last[id] = o
		}
		s.turns.mu.Unlock()
		s.keepOrigin(originKey(id), nil)
		if saved, has := s.keptTurnStateOf(id); has {
			for _, in := range saved.Inputs {
				if in != "" && !slices.Contains(lastInputs, in) {
					lastInputs = append(lastInputs, in)
				}
			}
			s.keepTurnState(id, nil)
		}
		if carry {
			s.keepOrigin(lastOriginKey(id), &o)
		}
		s.keepTurnOrigin(id, n.Turn, o, ok)
		// The driver can leave an input waiting to start a later turn.
		if n.Turn != "" {
			if _, saved := s.keptOriginOf(turnOriginKey(id, n.Turn)); saved {
				for _, input := range lastInputs {
					if !slices.Contains(n.Waiting, input) {
						s.forgetInputOrigin(id, input)
					}
				}
			}
		}
		if n.Kind == session.NoticeEnded {
			s.forgetFarSession(id)
		}
		s.refreshTurnHolders(id)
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

// keepTurnOrigin keeps the identity of session id's completed turn, for the turn its agent
// begins itself to report on a call of it held for its tasks, across a restart too;
// and forgets those of the turns no open call is of any more.
func (s *Server) keepTurnOrigin(id, turn string, o gate.Identity, ok bool) {
	if s.st == nil || turn == "" {
		return
	}
	if ok {
		s.keepOrigin(turnOriginKey(id, turn), &o)
	}
	kept, err := s.st.KeptUnder(turnOriginKey(id, ""))
	if err != nil || s.route == nil {
		return
	}
	open := s.route.Open(id)
	if s.asks != nil {
		for _, t := range s.asks.grantTurns(id) {
			delete(kept, turnOriginKey(id, t))
		}
	}
	pending, _ := s.st.SessionLedger(id)
	for b := pending.Back; b != nil; b = b.Next {
		delete(kept, turnOriginKey(id, b.Turn))
	}
	for k := range kept {
		t := strings.TrimPrefix(k, turnOriginKey(id, ""))
		if t != turn && !slices.ContainsFunc(open, func(c route.Call) bool { return c.Turn == t }) {
			s.keepOrigin(k, nil)
		}
	}
}

// reportsOn is the turn whose call, held for its background tasks, turn of session id's agent
// (one it began itself) reports on (route.Router.Of); "" none.
func (s *Server) reportsOn(id, turn string) string {
	if s.route == nil || turn == "" {
		return ""
	}
	if c, ok := s.route.Of(id, turn); ok && c.Held && c.Turn != turn {
		return c.Turn
	}
	return ""
}

// beginOrigin resolves an input or a held task once. In particular a wake-up
// without either must keep the same person even as new inputs arrive.
func (s *Server) beginOrigin(n session.Notice) (gate.Identity, bool) {
	id := n.Session
	if n.Input == "" {
		if turn := cmp.Or(n.Reports, s.reportsOn(id, n.Turn)); turn != "" {
			if o, ok := s.keptOriginOf(turnOriginKey(id, turn)); ok {
				return o, true
			}
		}
	} else if o, ok := s.recordedInputOrigin(id, n.Input); ok {
		return o, true
	}
	return s.selfBegun(id)
}

// The ask keeps its own turn's identity even if the agent accepts another input.
func (s *Server) askOriginOf(id, request string) (gate.Identity, bool) {
	if o, ok := s.farAskOrigin(id, request); ok {
		return o, true
	}
	if o, ok := s.keptOriginOf(askOriginKey(id, request)); ok {
		return o, true
	}
	return s.originOf(id)
}

// actsAs is who an agent's ir in session id acts as for authorization (kumo, 2026-12-09: 谁叫的给谁;
// 远端和本地一样): starts from originOf and resolves the active non-revoked holder through
// effectiveTurnHolder/turnMay so single-identity host routes see an interjecting Member/Master
// without shifting turn attribution in originOf (#359, #369, #388). False: none known, or the
// host's: the caller as it came.
func (s *Server) actsAs(id string) (gate.Identity, bool) {
	o, ok := s.originOf(id)
	if !ok {
		return gate.Identity{}, false
	}
	if h, has, allRev := s.effectiveTurnHolder(id); allRev {
		return h, true
	} else if has {
		o = h
	}
	if o.App == gate.HostID {
		return gate.Identity{}, false
	}
	return o, true
}

// originOf is whose turn session id runs (attribution: turnBy, askOriginOf, scripts, sidebars,
// Owner): always the initiator, even if an interjector joins or a holder revokes permissions
// (#388, #397); with none seen going on, as kept (across a restart), else selfBegun.
func (s *Server) originOf(id string) (gate.Identity, bool) { return s.originNow(id, false) }

// originNow is originOf; on: a turn is known to go on (a notice of it, its usage), so that one
// kept is of it.
func (s *Server) originNow(id string, on bool) (gate.Identity, bool) {
	s.turns.mu.Lock()
	if live := s.turns.turn[id]; live != nil {
		base := live.base
		s.turns.mu.Unlock()
		if base != nil {
			return *base, true
		}
		return gate.Identity{}, false
	}
	// Only the first input offered for the upcoming turn can own it.
	input := ""
	if pending := s.turns.pending[id]; len(pending) > 0 {
		input = pending[0].input
	}
	s.turns.mu.Unlock()
	if k, ok := s.keptOriginOf(originKey(id)); ok {
		if on {
			return k, true
		}
		if in, known := s.inTurn(id); in || !known {
			return k, true
		}
		s.keepOrigin(originKey(id), nil)
		if _, has := s.keptTurnStateOf(id); has {
			s.keepTurnState(id, nil)
		}
	}
	if input != "" {
		if o, ok := s.recordedInputOrigin(id, input); ok {
			return o, true
		}
	}
	return s.selfBegun(id)
}

// inTurn: session id's agent has a turn going on; known: as far as Iridium can tell (it hosts it,
// past reading again what it said before a restart).
func (s *Server) inTurn(id string) (in, known bool) {
	if s.m == nil {
		return false, false
	}
	return s.ss.InTurn(id)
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

// selfBegun is the default person for an agent's own turn without a held
// task: the previous turn's person, then the hosting app or session opener.
func (s *Server) selfBegun(id string) (gate.Identity, bool) {
	if o, ok := s.previous(id, nil); ok {
		return o, true
	}
	if s.st == nil {
		return gate.Identity{}, false
	}
	// One another Iridium runs for this one, given nothing here: that Iridium's app, never its
	// opener here.
	if app, ok := s.farSelf(id); ok {
		return app, true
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

// previous is whose session id's work was before now, the one order every fallback here reads it
// in: whose its turn that ended last was, or whose input was given it last (last; across a
// restart as kept, lastOriginKey); else, one run here for another Iridium, the person there whose
// input was given it last (remoteLast). keep (nil: any) passes over the ones it does not take.
func (s *Server) previous(id string, keep func(gate.Identity) bool) (gate.Identity, bool) {
	takes := func(o gate.Identity) bool { return keep == nil || keep(o) }
	s.turns.mu.Lock()
	o, ok := s.turns.last[id]
	s.turns.mu.Unlock()
	if ok && takes(o) {
		return o, true
	}
	if s.st == nil {
		return gate.Identity{}, false
	}
	if !ok {
		if k, kept := s.keptOriginOf(lastOriginKey(id)); kept {
			s.turns.mu.Lock()
			s.turns.init()
			if _, set := s.turns.last[id]; !set {
				s.turns.last[id] = k
			}
			s.turns.mu.Unlock()
			if takes(k) {
				return k, true
			}
		}
	} else if k, kept := s.keptOriginOf(lastOriginKey(id)); kept && takes(k) {
		return k, true
	}
	if o, ok := s.remoteLast(id); ok && takes(o) {
		return o, true
	}
	return gate.Identity{}, false
}

// remoteLast is, for session id run here for another Iridium (linkOrigin), the person there whose
// input was given it last (that Iridium's app, no login, when none was), as Owner counts it;
// never this one's host, who opened it for that one.
func (s *Server) remoteLast(id string) (gate.Identity, bool) {
	whose := s.remoteHolder(id)
	if whose == "" || s.st == nil {
		return gate.Identity{}, false
	}
	login := s.st.LastLogin(id, whose)
	return s.identity(whose, login, cmp.Or(s.st.Kept(usageNameKey(api.Sender(whose, login))), login)), true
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

// inputOrigin resolves a continuation by its call, independently of where the
// reply goes. A later input (or a different turn in the same session) cannot
// change whose work is being continued.
func (s *Server) inputOrigin(id, input string) (gate.Identity, bool) {
	if input == "" {
		return gate.Identity{}, false
	}
	if s.st != nil {
		if c, ok := s.st.InputCall(id, input); ok && c.Turn != "" {
			if o, found := s.keptOriginOf(turnOriginKey(id, c.Turn)); found {
				return o, true
			}
			if cs, err := s.st.TurnCalls(id, c.Turn); err == nil && len(cs) > 0 {
				input = cs[0].Input
			}
		}
	}
	return s.recordedInputOrigin(id, input)
}

// recordedInputOrigin looks up one input. Older local inputs identify their
// sender by the recorded terminal and login, independent of the usage payer.
func (s *Server) recordedInputOrigin(id, input string) (gate.Identity, bool) {
	if input == "" {
		return gate.Identity{}, false
	}
	s.turns.mu.Lock()
	noted, ok := s.turns.inputs[input]
	s.turns.mu.Unlock()
	if ok && (noted.session == "" || noted.session == id) {
		return noted.o, true
	}
	if o, ok := s.keptOriginOf(inputOriginKey(id, input)); ok {
		return o, true
	}
	if s.st == nil {
		return gate.Identity{}, false
	}
	if sid, _, ok := s.st.InputOf(input); !ok || sid != id {
		return gate.Identity{}, false
	}
	from, login, _, _ := s.st.Source(input)
	if from == gate.HostID {
		return gate.HostIdentity, true
	}
	if from == s.self && login != "" {
		return s.webWho(login, ""), true
	}
	return s.noOne(), true
}

// turnInitiators returns every real initiator associated with session id's current (or most
// recently ended) turn, walking up subagent Parent / dispatched Launcher chains when id has
// none of its own. Unlike originOf (whose a turn is: its first's), this keeps every real human
// initiator and never returns unknownOrigin.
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
		var inputs []string
		if live := s.turns.turn[cur]; live != nil {
			if live.base != nil {
				add(*live.base)
			}
			inputs = append(inputs, live.inputs...)
		} else {
			for _, in := range s.turns.pending[cur] {
				inputs = append(inputs, in.input)
			}
		}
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
		s.turns.mu.Unlock()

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
		if o, ok := s.previous(cur, s.isRealInitiator); ok {
			add(o)
			return out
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

// joinedOrigin is whose session id's turn going on is once an input of o's joins it: still its
// own, as turnOrigin makes it. None going on: o's, the turn it begins.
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
		return x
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

func (s *Server) holderKey(o gate.Identity) string {
	id := o.ID()
	if id == "" {
		id = o.App + "\x00" + o.Login
	}
	if s != nil && s.st != nil {
		return s.oneID(id)
	}
	return id
}

func (s *Server) identityRole(o gate.Identity) string {
	if s == nil {
		return "restricted"
	}
	if o.Host() || (s.st != nil && s.hostMaster(o.ID())) {
		return "master"
	}
	if s.g == nil {
		return "restricted"
	}
	if o.Node && !o.Web() {
		if l, _, ok := s.turnLink(caller{Identity: o}); ok && l.On && s.linkGrant(l, o, hasDefault(o.Login, o.Limited)).Bash {
			return "member"
		}
		return "restricted"
	}
	if s.can(o, store.Host).Bash {
		return "member"
	}
	return "restricted"
}

// identityDisplay resolves a holder's display fields without touching s.m or Hosted (safe under h.mu).
func (s *Server) identityDisplay(o gate.Identity) (who, name, avatar string) {
	who = o.ID()
	switch {
	case o.Host():
		who = cmp.Or(who, gate.HostID)
		name = cmp.Or(o.Name, s.ownName())
		if o.Login != "" && o.Login != gate.HostID && s.g != nil {
			if info, ok := s.gate().Endpoint(o.Login); ok {
				name = cmp.Or(info.Name, name)
				avatar = info.Avatar
			}
		}
	case o.Web():
		name = cmp.Or(o.Name, o.Login)
		if s.g != nil {
			if info, ok := s.gate().Endpoint(o.Login); ok {
				name = cmp.Or(info.Name, name)
				avatar = info.Avatar
			}
		}
	case o.Bot:
		name, avatar, _ = s.loginNow(o.App, o.Login)
		name = cmp.Or(name, o.Name)
	case o.Login != "":
		name = cmp.Or(s.peerLoginName(o.App, o.Login, caller{Identity: o}), o.Name, o.Login)
		if s.st != nil {
			avatar = s.loginAvatarURL(o.App, o.Login)
		}
	default:
		name = cmp.Or(o.Name, o.App, "?")
	}
	return who, cmp.Or(name, who, "?"), avatar
}

// liveTurnHolders returns active non-revoked permission holders for session id's running turn
// (initiator first, plus interjecting Member/Master callers; Restricted interjections never add
// permissions, #253, #277, #320). allRevoked is true when at least one holder revoked and zero remain.
func (s *Server) liveTurnHolders(id string) (active []gate.Identity, allRevoked bool) {
	if s == nil || id == "" {
		return nil, false
	}
	var (
		base     *gate.Identity
		inputs   []string
		rev      map[string]bool
		resolved map[string]gate.Identity
		fromLive bool
	)
	s.turns.mu.Lock()
	if live := s.turns.turn[id]; live != nil {
		fromLive = true
		if live.base != nil {
			cp := *live.base
			base = &cp
		}
		inputs = slices.Clone(live.inputs)
		rev = maps.Clone(live.revoked)
		resolved = make(map[string]gate.Identity, len(inputs))
		for _, in := range inputs {
			if n, ok := s.turns.inputs[in]; ok {
				resolved[in] = n.o
			}
		}
	}
	s.turns.mu.Unlock()

	if !fromLive {
		k, ok := s.keptOriginOf(originKey(id))
		if !ok {
			return nil, false
		}
		base = &k
		if st, has := s.keptTurnStateOf(id); has {
			inputs = st.Inputs
			if len(st.Revoked) > 0 {
				rev = make(map[string]bool, len(st.Revoked))
				for _, rk := range st.Revoked {
					rev[rk] = true
				}
			}
		}
	}

	var candidates []gate.Identity
	if base != nil && s.isRealInitiator(*base) {
		candidates = append(candidates, *base)
	}
	for _, in := range inputs {
		o, ok := resolved[in]
		if !ok {
			o, ok = s.keptOriginOf(inputOriginKey(id, in))
		}
		if ok && s.isRealInitiator(o) {
			candidates = append(candidates, o)
		}
	}
	seen := map[string]bool{}
	for i, o := range candidates {
		if o.Web() && s.g != nil {
			if _, exists := s.gate().Endpoint(o.Login); !exists {
				continue
			}
		}
		key := s.holderKey(o)
		if seen[key] {
			continue
		}
		seen[key] = true
		if rev[key] || (o.ID() != "" && rev[o.ID()]) {
			continue
		}
		if i > 0 && s.identityRole(o) == "restricted" && !s.holdsFarRole(id, o) {
			continue
		}
		active = append(active, o)
	}
	return active, len(rev) > 0 && len(active) == 0
}

// holdsFarRole reports whether o has Member/Master access on the peer node running session id,
// so a caller who is Restricted on the channel host B but Member on executor A still appears in
// B's holder list (preventing B from falsely reporting all-revoked) and can revoke A from B (#404).
func (s *Server) holdsFarRole(id string, o gate.Identity) bool {
	if s == nil || s.far == nil || id == "" {
		return false
	}
	app := s.far.Far(id)
	if app == "" {
		return false
	}
	c := caller{Identity: o}
	if peer, ok := s.resolvePeerCaller(c); ok {
		c = peer
	}
	g, known := s.receivedGrant(c, app)
	return known && (g.Admin || g.Bash)
}

// turnHolderActive reports whether o still holds an unrevoked permission on session id's turn
// (true when id has no governed turn record). Reuses holders so there is only one holder source.
func (s *Server) turnHolderActive(id string, o gate.Identity) bool {
	hs, allRev := s.holders(caller{Identity: o, agent: true, session: id})
	if allRev {
		return false
	}
	want := s.holderKey(o)
	for _, h := range hs {
		if s.holderKey(h.Identity) == want {
			return true
		}
	}
	return false
}

// effectiveTurnHolder picks a single non-revoked holder for actsAs (used by host-level routes that
// inspect caller.Identity directly): prefers the first Member/Master over a Restricted initiator
// so host-level authorization sees an interjecting Member without altering originOf (#359, #388).
func (s *Server) effectiveTurnHolder(id string) (who gate.Identity, ok, allRevoked bool) {
	hs, allRev := s.holders(caller{agent: true, session: id})
	if allRev {
		return s.noOne(), false, true
	}
	if len(hs) == 0 || (hs[0].Login == "" && hs[0].App == "") {
		return gate.Identity{}, false, false
	}
	for _, h := range hs {
		if s.identityRole(h.Identity) != "restricted" {
			return h.Identity, true, false
		}
	}
	return hs[0].Identity, true, false
}

func (s *Server) turnRevoked(id string) bool {
	if s == nil || id == "" {
		return false
	}
	s.turns.mu.Lock()
	live := s.turns.turn[id]
	hasLive := live != nil
	hasRev := hasLive && len(live.revoked) > 0
	s.turns.mu.Unlock()
	if hasLive {
		if !hasRev {
			return false
		}
	} else {
		st, ok := s.keptTurnStateOf(id)
		if !ok || len(st.Revoked) == 0 {
			return false
		}
	}
	_, allRevoked := s.liveTurnHolders(id)
	return allRevoked
}

// turnHolderInfos builds api.TurnHolder snapshots for SessionState (safe under Hosted.mu).
func (s *Server) turnHolderInfos(id string) ([]api.TurnHolder, bool) {
	active, allRevoked := s.liveTurnHolders(id)
	if len(active) == 0 {
		return nil, allRevoked
	}
	s.turns.mu.Lock()
	var baseKey string
	var baseCopy *gate.Identity
	if live := s.turns.turn[id]; live != nil && live.base != nil {
		cp := *live.base
		baseCopy = &cp
	}
	s.turns.mu.Unlock()
	if baseCopy == nil {
		if k, ok := s.keptOriginOf(originKey(id)); ok {
			baseCopy = &k
		}
	}
	if baseCopy != nil {
		baseKey = s.holderKey(*baseCopy)
	}
	out := make([]api.TurnHolder, 0, len(active))
	for i, o := range active {
		who, name, avatar := s.identityDisplay(o)
		init := (baseKey != "" && s.holderKey(o) == baseKey) || (baseKey == "" && i == 0)
		out = append(out, api.TurnHolder{
			Who:       who,
			Name:      name,
			Avatar:    avatar,
			Role:      s.identityRole(o),
			Initiator: init,
		})
	}
	return out, false
}

// turnPermLine returns a short soft-constraint notice when a Restricted caller interjects into a
// running turn holding higher-privilege permissions (#277, #320), or when a newly joining holder
// brings the turn to two or more bound GitHub accounts (#649, #652).
func (s *Server) turnPermLine(id string, speaker gate.Identity) string {
	if s == nil || !s.isRealInitiator(speaker) {
		return ""
	}
	active, allRevoked := s.liveTurnHolders(id)
	role := s.identityRole(speaker)
	var parts []string
	if role == "restricted" {
		if allRevoked {
			parts = append(parts, "Permissions on this turn: none (revoked).")
		} else {
			var names []string
			hasPriv := false
			for _, h := range active {
				if s.identityRole(h) != "restricted" {
					hasPriv = true
				}
				_, name, _ := s.identityDisplay(h)
				names = append(names, name)
			}
			if hasPriv {
				_, speakerName, _ := s.identityDisplay(speaker)
				parts = append(parts, "Permissions on this turn: "+strings.Join(names, ", ")+". "+speakerName+" has restricted access here; confirm with a holder before running machine actions for them.")
			}
		}
	}
	if !allRevoked && len(active) >= 1 && (role != "restricted" || s.holdsFarRole(id, speaker)) {
		sk := s.holderKey(speaker)
		already := slices.ContainsFunc(active, func(h gate.Identity) bool { return s.holderKey(h) == sk })
		if !already {
			next := append(slices.Clone(active), speaker)
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			gh, _ := s.resolveHoldersGitHub(ctx, next, false)
			cancel()
			if len(gh) >= 2 {
				parts = append(parts, "GitHub accounts in this turn: "+formatGitHubChoices(gh)+". Set IR_GITHUB_USER=<name or @login> when running git or gh.")
			}
		}
	}
	return strings.Join(parts, "\n")
}

// prepareTurnRevoke resolves the active-holder revocation keys belonging to caller c on session
// id (and their wire keys for forwarding to a peer running the session). Returns nil keys when c
// does not hold a permission on the turn (#253, #320, #352).
func (s *Server) prepareTurnRevoke(id string, c caller) (keys map[string]bool, remoteKeys []string, actorName string) {
	if s == nil || id == "" {
		return nil, nil, ""
	}
	keys = map[string]bool{}
	addKey := func(o gate.Identity) {
		if k := s.holderKey(o); k != "" {
			keys[k] = true
		}
		if oid := o.ID(); oid != "" {
			keys[oid] = true
		}
	}
	addKey(c.Identity)
	if tid, ok := s.turnIdentity(c); ok {
		addKey(tid)
	}
	active, _ := s.liveTurnHolders(id)
	remote := map[string]bool{}
	addRemote := func(k string) {
		if k != "" {
			remote[k] = true
		}
	}
	matched := false
	for _, h := range active {
		if keys[s.holderKey(h)] || (h.ID() != "" && keys[h.ID()]) {
			matched = true
			addKey(h)
			cp := h
			addRemote(s.callBy(session.Call{}, &cp).Who)
			if h.Host() {
				addRemote(gate.HostID)
				if s.self != "" {
					addRemote(s.self + "/" + gate.HostID)
				}
			}
			if actorName == "" {
				_, actorName, _ = s.identityDisplay(h)
			}
		}
	}
	if !matched {
		return nil, nil, ""
	}
	for k := range keys {
		addRemote(k)
	}
	if c.Host() {
		addRemote(gate.HostID)
		if s.self != "" {
			addRemote(s.self + "/" + gate.HostID)
		}
	}
	return keys, slices.Sorted(maps.Keys(remote)), actorName
}

func (s *Server) recordTurnRevoke(id string, keys map[string]bool) bool {
	if s == nil || id == "" || len(keys) == 0 {
		return false
	}
	changed := false
	var snap *keptTurnState
	s.turns.mu.Lock()
	live := s.turns.turn[id]
	if live != nil {
		if live.revoked == nil {
			live.revoked = make(map[string]bool, len(keys))
		}
		for k := range keys {
			if k != "" && !live.revoked[k] {
				live.revoked[k] = true
				changed = true
			}
		}
		if changed {
			snap = snapshotTurnStateLocked(live)
		}
	}
	s.turns.mu.Unlock()
	if live != nil {
		if changed {
			s.keepTurnState(id, snap)
		}
		return changed
	}
	if _, ok := s.keptOriginOf(originKey(id)); !ok {
		return false
	}
	st, _ := s.keptTurnStateOf(id)
	for k := range keys {
		if k != "" && !slices.Contains(st.Revoked, k) {
			st.Revoked = append(st.Revoked, k)
			changed = true
		}
	}
	if changed {
		slices.Sort(st.Revoked)
		s.keepTurnState(id, &st)
	}
	return changed
}

// revokePeerTurn applies a self-revocation forwarded by peer whose for session id's active turn,
// scoped strictly to holders originating from whose (#352, #357, #359).
func (s *Server) revokePeerTurn(id, whose string, rawKeys []string) bool {
	if s == nil || id == "" || whose == "" || len(rawKeys) == 0 {
		return false
	}
	want := map[string]bool{}
	addWant := func(k string) {
		if k == "" {
			return
		}
		want[k] = true
		if s.st != nil {
			if canon := s.oneID(k); canon != "" {
				want[canon] = true
			}
		}
	}
	for _, k := range rawKeys {
		addWant(k)
		if trimmed, ok := strings.CutPrefix(k, whose+"/"); ok {
			addWant(trimmed)
		} else {
			addWant(whose + "/" + k)
		}
	}
	active, _ := s.liveTurnHolders(id)
	keys := map[string]bool{}
	for _, h := range active {
		if h.App != whose {
			continue
		}
		hk := s.holderKey(h)
		if want[hk] || (h.ID() != "" && want[h.ID()]) || (h.Login != "" && want[h.Login]) {
			if hk != "" {
				keys[hk] = true
			}
			if oid := h.ID(); oid != "" {
				keys[oid] = true
			}
		}
	}
	if len(keys) == 0 {
		return false
	}
	changed := s.recordTurnRevoke(id, keys)
	if changed {
		s.refreshTurnHolders(id)
	}
	return changed
}

// refreshTurnHolders publishes the states of sessions ids again (their turn's holders as they
// are now): one run by another Iridium as last heard from it, those here in one Refresh (each
// Refresh makes the whole list again: one per session took 3 s at 2026-12-18's channel.create).
func (s *Server) refreshTurnHolders(ids ...string) {
	if s == nil {
		return
	}
	s.recheckLeases()
	for _, id := range ids {
		s.pushFarHolders(id)
	}
	var here []string
	for _, id := range ids {
		if id == "" {
			continue
		}
		if s.far != nil && s.far.Far(id) != "" {
			if st, _ := s.far.FarLast(id); st != nil && s.hub != nil {
				cp := *st
				s.farHere(&cp)
				if cp.Node == "" {
					cp.Node = s.far.Far(id)
				}
				s.sayFar(&cp)
			}
			continue
		}
		here = append(here, id)
	}
	if s.m != nil && len(here) > 0 {
		s.m.Refresh(here)
	}
}

func (s *Server) refreshAllTurnHolders() { s.refreshTurnHoldersIn("") }

// refreshTurnHoldersIn refreshes every session with a turn or an origin kept; ch given, only
// those that are agents of channel ch (a change to its people reaches no other's turn; a channel
// just made has none).
func (s *Server) refreshTurnHoldersIn(ch string) {
	if s == nil || s.closed.Load() {
		return
	}
	var in map[string]bool
	if ch != "" {
		if s.ch == nil {
			return
		}
		ms, _ := s.ch.Members(ch)
		in = map[string]bool{}
		for _, m := range ms {
			if m.Agent() {
				in[m.Session] = true
			}
		}
		if len(in) == 0 {
			return
		}
	}
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if id != "" && !seen[id] && (in == nil || in[id]) {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	s.turns.mu.Lock()
	for id := range s.turns.turn {
		add(id)
	}
	s.turns.mu.Unlock()
	if s.st != nil {
		if kept, err := s.st.KeptUnder("origin:"); err == nil {
			for k := range kept {
				add(strings.TrimPrefix(k, "origin:"))
			}
		}
	}
	s.refreshTurnHolders(ids...)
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
	if o, ok := s.remoteLast(id); ok {
		if o.Login != "" {
			if first, rest, ok2 := ident.Split(o.Login); ok2 && ident.ValidNode(first) && rest != "" {
				if first == o.App {
					return ident.PersonOf(o.App, rest), o.App
				}
				return o.Login, o.App
			}
			return api.Sender(o.App, o.Login), o.App
		}
		return o.App, ""
	}
	o, ok := s.originNow(id, true)
	// One another Iridium runs for this one, a turn of that one's own (farSelf): counted to whose
	// input was given it last (selfBegun), else to who opened it, never to that Iridium's app.
	if app, far := s.farSelf(id); far && ok && o == app {
		o, ok = s.selfBegun(id)
		ok = ok && o != app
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
