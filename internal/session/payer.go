package session

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Whose a turn is, for its usage (kumo, 2026-12-06: every row counted to who caused it).
//
// A turn begun by an input is that input's (store.Source): who sent it, the login they came by,
// the session whose agent sent it. A message that runs on its own in a turn takes the turn from
// there on (agent.Taken). A turn its agent begins itself is of whoever caused it: a background
// task's end, the turn the task was started in; else the last input given (lastFrom). That holds
// across a restart: lastFrom is read from the store (the last input sent), and the turn going on
// is kept (turnKey) from its start to its end, as a turn replayed from the agent's output says no
// input (its driver learns that from what Iridium wrote, not from what the agent says).

// source is where a turn's words came from: who (terminal), their login, the session whose agent
// sent them.
type source struct {
	From  string `json:"from,omitempty"`
	Login string `json:"login,omitempty"`
	Via   string `json:"via,omitempty"`
}

// keptTurn is the turn going on as the store keeps it (turnKey).
type keptTurn struct {
	source
	Input string `json:"input,omitempty"`
}

// turnKey keeps whose session id's running turn is, from its start to its end.
func turnKey(id string) string { return "turnsource:" + id }

// restoreLastLocked reads lastFrom from the store once, where a restart left it unknown.
func (h *Hosted) restoreLastLocked() {
	if h.lastRead || h.lastFrom != "" {
		return
	}
	h.lastRead = true
	if from, login, tag, ok := h.m.o.Store.LastSource(h.id); ok {
		h.lastFrom, h.lastLogin, h.lastVia = from, login, viaOf(tag)
	}
}

// turnBegunLocked: a turn began, by input ("" its agent's own, or one the driver does not know).
// Replayed (a restart), one that says no input is the turn kept going on, if one is.
func (h *Hosted) turnBegunLocked(input string, replay bool) {
	h.restoreLastLocked()
	src := source{h.lastFrom, h.lastLogin, h.lastVia}
	h.selfTurn = false
	switch {
	case input != "":
		if from, login, tag, ok := h.m.o.Store.Source(input); ok {
			src = source{from, login, viaOf(tag)}
		}
	case replay:
		var k keptTurn
		if v := h.m.o.Store.Kept(turnKey(h.id)); v != "" && json.Unmarshal([]byte(v), &k) == nil && k.From != "" {
			src, input = k.source, k.Input
		}
	case h.taskEnded != nil:
		src = *h.taskEnded // a background task ended: the turn it was started in
	default:
		h.selfTurn = true // an ended task may say whose yet (tasksLocked)
	}
	h.taskEnded = nil
	h.setTurnLocked(src, input, replay)
}

// setTurnLocked makes the running turn src's, as begun by input; kept unless replayed.
func (h *Hosted) setTurnLocked(src source, input string, replay bool) {
	h.turnFrom, h.turnLogin, h.turnVia, h.turnInput = src.From, src.Login, src.Via, input
	if replay {
		return
	}
	v := ""
	if src.From != "" {
		b, _ := json.Marshal(keptTurn{src, input})
		v = string(b)
	}
	if err := h.m.o.Store.Keep(turnKey(h.id), v); err != nil {
		h.logf("keeping whose its turn is: %v", err)
	}
}

// turnOverLocked: the running turn ended.
func (h *Hosted) turnOverLocked(replay bool) {
	h.selfTurn = false
	if replay {
		return
	}
	if err := h.m.o.Store.Keep(turnKey(h.id), ""); err != nil {
		h.logf("forgetting whose its turn was: %v", err)
	}
}

// tasksLocked follows the background tasks: each new one is the running turn's (or the last
// one's); one ended says whose the turn its end begins is: the running one its agent began
// itself, else the next such.
func (h *Hosted) tasksLocked(tasks []api.Task, replay bool) {
	now := source{h.turnFrom, h.turnLogin, h.turnVia}
	if now.From == "" {
		h.restoreLastLocked()
		now = source{h.lastFrom, h.lastLogin, h.lastVia}
	}
	seen := make(map[string]bool, len(tasks))
	for _, t := range tasks {
		seen[t.ID] = true
		if _, ok := h.taskFrom[t.ID]; !ok {
			if h.taskFrom == nil {
				h.taskFrom = map[string]source{}
			}
			h.taskFrom[t.ID] = now
		}
	}
	var ended *source
	for id, src := range h.taskFrom {
		if !seen[id] {
			delete(h.taskFrom, id)
			if src.From != "" {
				ended = &src
			}
		}
	}
	switch {
	case ended == nil:
	case h.selfTurn && h.turn != agent.Idle:
		h.selfTurn = false
		h.setTurnLocked(*ended, "", replay)
	default:
		h.taskEnded = ended
	}
}

// payer is whom a turn begun by from (with input, "" none) is counted to, and the app it came by
// (Options.Owner): from, unless Iridium began it (the host's own relays and prompts, or no one
// known), then the person its input says it is for (store.Input.Payer: kumo, 2026-12-07, a
// person, never Iridium), else the person its turn is for. An input that says whom it is for
// (Call.Pays) is counted to them whoever from is, where the turn is its (from its own). from the person the turn is for, or
// the app that person spoke by (an app's login: counted to that login of it), as Owner has
// them. login: the login of from's the input said it came from (store.Input.Login), where Owner
// knows none: counted to it, by from (another Iridium's caller there, of the link from:
// docs/link.md "用量").
// isAgentIdentity reports whether id is an agent's ("agent:<uuid>" or "<node>/agent:<uuid>"),
// which must never be recorded as a terminal payer.
func isAgentIdentity(id string) bool {
	if strings.HasPrefix(id, ident.AgentPrefix) || ident.IsAgent(id) {
		return true
	}
	_, rest, ok := ident.Split(id)
	return ok && strings.HasPrefix(rest, ident.AgentPrefix)
}

func agentSessionID(self, id string) string {
	if strings.HasPrefix(id, ident.AgentPrefix) {
		return strings.TrimPrefix(id, ident.AgentPrefix)
	}
	if self != "" {
		if sid, ok := ident.LocalSession(self, id); ok {
			return sid
		}
	}
	if _, sid, ok := ident.Session(id); ok {
		return sid
	}
	return ""
}

// canonicalPayer unwraps multi-hop "<peerA>/<peerB>/<login>" identities so an already
// node-qualified "<peerB>/<login>" is never double-prefixed, recording via = <peerA> instead.
func (m *Manager) canonicalPayer(who, via string) (string, string) {
	self := ""
	if m.o.Store != nil {
		self = m.o.Store.Node()
	}
	for {
		first, rest, ok := ident.Split(who)
		if !ok || !ident.ValidNode(first) || first == self {
			break
		}
		second, tail, ok2 := ident.Split(rest)
		if !ok2 || !ident.ValidNode(second) || tail == "" {
			break
		}
		if via == "" {
			via = first
		}
		who = rest
	}
	if via == "" {
		via = m.usageVia(who)
	}
	return who, via
}

// traceHumanPayer traces an agent caller back to its human session/input initiator or api.SystemID.
func (m *Manager) traceHumanPayer(id, from, login, input string) (string, string) {
	self := ""
	if m.o.Store != nil {
		self = m.o.Store.Node()
	}
	if input != "" && m.o.Store != nil {
		if p := m.o.Store.Payer(input); p != "" && !isAgentIdentity(p) {
			return m.canonicalPayer(p, "")
		}
	}
	visited := map[string]bool{}
	trySession := func(sid string) (string, string, bool) {
		for depth := 0; depth < 4 && sid != "" && !visited[sid]; depth++ {
			visited[sid] = true
			if m.o.Owner != nil {
				if w, v := m.o.Owner(sid); w != "" && !isAgentIdentity(w) {
					cw, cv := m.canonicalPayer(w, v)
					return cw, cv, true
				} else if isAgentIdentity(w) {
					if next := agentSessionID(self, w); next != "" && !visited[next] {
						sid = next
						continue
					}
				}
			}
			if m.o.Store != nil {
				if op := m.o.Store.Opener(sid); op != "" && !isAgentIdentity(op) {
					cw, cv := m.canonicalPayer(op, "")
					return cw, cv, true
				}
				if f, l, _, ok := m.o.Store.LastSource(sid); ok {
					cand := api.Sender(f, l)
					if cand != "" && !isAgentIdentity(cand) && cand != api.HostID && cand != api.SourceIridium && cand != "Iridium" {
						cw, cv := m.canonicalPayer(cand, "")
						return cw, cv, true
					}
					if next := agentSessionID(self, cand); next != "" && !visited[next] {
						sid = next
						continue
					}
				}
			}
			break
		}
		return "", "", false
	}
	if w, v, ok := trySession(id); ok {
		return w, v
	}
	for _, cand := range []string{from, api.Sender(from, login)} {
		if sid := agentSessionID(self, cand); sid != "" {
			if w, v, ok := trySession(sid); ok {
				return w, v
			}
		}
	}
	return api.SystemID, ""
}

func (m *Manager) payer(id, from, login, input string) (who, via string) {
	if isAgentIdentity(from) || strings.HasPrefix(login, ident.AgentPrefix) || isAgentIdentity(api.Sender(from, login)) {
		return m.traceHumanPayer(id, from, login, input)
	}
	iridium := from == api.HostID || from == api.SourceIridium || from == "Iridium" || from == ""
	if input != "" && m.o.Store != nil && (iridium || m.paidFrom(input, from)) {
		if p := m.o.Store.Payer(input); p != "" {
			if isAgentIdentity(p) {
				return m.traceHumanPayer(id, p, "", input)
			}
			return m.canonicalPayer(p, "")
		}
	}
	// Avoid double-prefixing an already node-qualified login ("<node>/<user>") arriving over Link
	// peer `from` ("<peer>"): record terminal = "<node>/<user>", via = "<peer>".
	if !iridium && login != "" {
		if first, rest, ok := ident.Split(login); ok && ident.ValidNode(first) && rest != "" {
			if first == from {
				return ident.PersonOf(from, rest), m.usageVia(ident.PersonOf(from, rest))
			}
			w, v := m.canonicalPayer(login, from)
			if isAgentIdentity(w) {
				return m.traceHumanPayer(id, w, "", input)
			}
			return w, v
		}
	}
	if m.o.Owner == nil {
		w, v := m.canonicalPayer(api.Sender(from, login), "")
		if isAgentIdentity(w) {
			return api.SystemID, ""
		}
		return w, v
	}
	if !iridium {
		if w, v := m.o.Owner(id); v != "" && (w == from || v == from) && !isAgentIdentity(w) {
			return m.canonicalPayer(w, v)
		}
		who := api.Sender(from, login)
		if isAgentIdentity(who) {
			return m.traceHumanPayer(id, who, "", input)
		}
		return m.canonicalPayer(who, "")
	}
	w, v := m.o.Owner(id)
	if isAgentIdentity(w) {
		return m.traceHumanPayer(id, w, "", input)
	}
	if w == "" {
		return from, ""
	}
	return m.canonicalPayer(w, v)
}

// usageVia is the app who (a whole ID) is counted by in usage, by its ID: another node (its
// people, its agents), a bot (its logins); none for a person of this node, and for any other.
func (m *Manager) usageVia(who string) string {
	self := ""
	if m.o.Store != nil {
		self = m.o.Store.Node()
	}
	if app, _, ok := ident.AppLogin(self, who); ok && app != "" && app != self {
		return app
	}
	return ""
}

// paidFrom: input, one that says whom it is for (Call.Pays), came from from.
func (m *Manager) paidFrom(input, from string) bool {
	t, _, _, ok := m.o.Store.Source(input)
	return ok && t == from
}

// whenWired runs f once Owner and For can answer (Options.Wired), at once if they can now; the
// daemon closing first, then.
func (m *Manager) whenWired(f func()) {
	w := m.o.Wired
	if w != nil {
		select {
		case <-w:
		default:
			if !m.goTrack(func() {
				select {
				case <-w:
				case <-m.ctx.Done():
				}
				f()
			}) {
				f()
			}
			return
		}
	}
	f()
}

// count runs f, which writes the session's use, once Owner and For can answer (whenWired): one
// after another, in the order asked, so that a turn's end closes its own rows and no other's.
func (h *Hosted) count(f func()) {
	h.countMu.Lock()
	h.counts = append(h.counts, f)
	at := len(h.counts) > 1
	h.countMu.Unlock()
	if at {
		return // done after those before it, by who is at them
	}
	h.m.whenWired(func() {
		for {
			h.countMu.Lock()
			f := h.counts[0]
			h.countMu.Unlock()
			f()
			h.countMu.Lock()
			h.counts = h.counts[1:]
			over := len(h.counts) == 0
			h.countMu.Unlock()
			if over {
				return
			}
		}
	})
}

// endUsage: the turn whose use was counted as it went ended, or its process did.
func (h *Hosted) endUsage() {
	h.count(func() {
		if err := h.m.o.Store.EndTurnUsage(h.id); err != nil {
			h.logf("usage: %v", err)
		}
	})
}

// recordUsage counts what the turn used (e: all of it, or a part), a row per model: its share of the session's running
// totals where the totals before it are known, else the result's tokens, without a cost. from,
// login: whose the turn is (turnBegunLocked); input: the one that began it, for the channel it
// is for (Options.For).
func (h *Hosted) recordUsage(e agent.TurnUsage, from, login, model, input string) {
	type row struct {
		model  string
		tokens agent.Tokens
		cost   *float64
	}
	var rows []row
	if e.Before != nil && e.Total != nil {
		for name, d := range e.Total.Since(e.Before) {
			var cost *float64
			if d.CostUSD > 0 {
				c := d.CostUSD
				cost = &c
			}
			rows = append(rows, row{name, d.Tokens, cost})
		}
	} else if len(e.Models) > 0 {
		names := make([]string, 0, len(e.Models))
		for name := range e.Models {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			d := e.Models[name]
			if d.Tokens == (agent.Tokens{}) {
				continue
			}
			m := cmp.Or(name, model)
			if m == "" && h.m.o.Store != nil {
				m = h.m.o.Store.LastModel(h.id)
			}
			var cost *float64
			if d.CostUSD > 0 {
				c := d.CostUSD
				cost = &c
			}
			rows = append(rows, row{m, d.Tokens, cost})
		}
	} else if e.Tokens != (agent.Tokens{}) {
		if model == "" && h.m.o.Store != nil {
			model = h.m.o.Store.LastModel(h.id)
		}
		rows = append(rows, row{model, e.Tokens, e.CostUSD})
	}
	if len(rows) == 0 {
		if !e.Part {
			h.endUsage()
		}
		h.publish()
		return
	}
	h.count(func() {
		who, via := h.m.payer(h.id, from, login, input)
		channel := ""
		if h.m.o.For != nil {
			channel = h.m.o.For(h.id, input)
		}
		at := time.Now().UnixMilli()
		for _, r := range rows {
			t := r.tokens
			err := h.m.o.Store.AddTurnUsage(store.Usage{At: at, Terminal: who, Via: via, Session: h.id, Machine: h.meta.Machine, Channel: channel, Agent: string(h.meta.Agent), Model: r.model, Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite, CostUSD: r.cost})
			if err != nil {
				h.logf("usage: %v", err)
				continue
			}
			h.mu.Lock()
			h.tokens.Input += int64(t.Input)
			h.tokens.CacheRead += int64(t.CacheRead)
			h.tokens.CacheWrite += int64(t.CacheWrite)
			h.mu.Unlock()
		}
		ran := h.m.o.Store.LastModel(h.id)
		h.mu.Lock()
		h.ran = ran
		h.mu.Unlock()
		if !e.Part {
			if err := h.m.o.Store.EndTurnUsage(h.id); err != nil {
				h.logf("usage: %v", err)
			}
		}
		h.publish()
	})
}

// WorkFor is whose a program is that the server itself starts (platform.Unit.For): the person of
// session id, or with none who opened it.
func (m *Manager) WorkFor(id, who string) string {
	if id != "" {
		return m.person(id)
	}
	if m.o.Person != nil {
		who = m.o.Person(who)
	}
	return who
}

// person is whose agent session id is, as work is shared out among people (platform.Unit.For): who
// opened it, down the chain of agents to a person; one nobody is known to have opened (found here,
// not started here), who spoke to it last; "" none known. By the store alone: an agent may start
// before Owner can answer (Options.Wired).
func (m *Manager) person(id string) string {
	who := ""
	for range 8 {
		if who = m.o.Store.Opener(id); who == "" {
			if from, login, _, ok := m.o.Store.LastSource(id); ok && from != api.SourceIridium {
				who = api.Sender(from, login)
			}
		}
		if !isAgentIdentity(who) {
			break
		}
		id, who = agentSessionID(m.o.Store.Node(), who), ""
	}
	if m.o.Person != nil {
		who = m.o.Person(who)
	}
	return who
}
