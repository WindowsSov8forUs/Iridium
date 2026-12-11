package session

import (
	"encoding/json"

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
	case h.taskEnded != nil && h.taskEnded.From != "":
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
			// A live task's end also identifies its reporting turn when no payer is known.
			if src.From != "" || ended == nil && !replay {
				ended = &src
			}
		}
	}
	switch {
	case ended == nil:
	case h.selfTurn && h.turn != agent.Idle:
		if ended.From != "" {
			h.selfTurn = false
			h.setTurnLocked(*ended, "", replay)
		}
	case h.taskEnded == nil || ended.From != "":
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
func (m *Manager) payer(id, from, login, input string) (who, via string) {
	iridium := from == api.HostID || from == api.SourceIridium || from == "Iridium" || from == ""
	if input != "" && m.o.Store != nil && (iridium || m.paidFrom(input, from)) {
		if p := m.o.Store.Payer(input); p != "" {
			return p, m.usageVia(p)
		}
	}
	if m.o.Owner == nil {
		return from, ""
	}
	if !iridium {
		if w, v := m.o.Owner(id); v != "" && (w == from || v == from) {
			return w, v
		}
		who := api.Sender(from, login)
		return who, m.usageVia(who)
	}
	w, v := m.o.Owner(id)
	if w == "" {
		return from, ""
	}
	return w, v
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
			m.wg.Add(1)
			go func() {
				defer m.wg.Done()
				select {
				case <-w:
				case <-m.ctx.Done():
				}
				f()
			}()
			return
		}
	}
	f()
}

// recordUsage writes the turn's usage rows, one per model: its share of the session's running
// totals where the totals before it are known, else the result's tokens, without a cost. from,
// login: whose the turn is (turnBegunLocked); input: the one that began it, for the channel it
// is for (Options.For).
func (h *Hosted) recordUsage(e agent.TurnUsage, base *agent.Usage, from, login, model, input string) {
	if base == nil {
		h.mu.Lock()
		if h.newSession {
			base = &agent.Usage{}
		}
		h.mu.Unlock()
	}
	type row struct {
		model  string
		tokens agent.Tokens
		cost   *float64
	}
	var rows []row
	if base != nil && e.Total != nil {
		for name, d := range e.Total.Since(base) {
			cost := d.CostUSD
			rows = append(rows, row{name, d.Tokens, &cost})
		}
	} else if e.Tokens != (agent.Tokens{}) {
		rows = append(rows, row{model, e.Tokens, e.CostUSD})
	}
	if len(rows) == 0 {
		h.publish()
		return
	}
	h.m.whenWired(func() {
		who, via := h.m.payer(h.id, from, login, input)
		channel := ""
		if h.m.o.For != nil {
			channel = h.m.o.For(h.id, input)
		}
		for _, r := range rows {
			t := r.tokens
			err := h.m.o.Store.AddUsage(store.Usage{Terminal: who, Via: via, Session: h.id, Machine: h.meta.Machine, Channel: channel, Agent: string(h.meta.Agent), Model: r.model, Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite, CostUSD: r.cost})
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
		h.publish()
	})
}
