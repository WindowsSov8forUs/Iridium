package server

// The subscriptions of a channel's members (docs/channels.md "订阅事件"): what wakes an agent
// beside what names it, what runs a script. Every member of a channel is given what is said there
// (it reads it as it is next woken); its subscriptions say when Iridium wakes it or runs it.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/cron"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/relay"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/store"
)

// makerOn is what a new channel's first agent is subscribed to: the words of whoever made it
// (kumo, 2026-11-23), its login ("ir_web/<login>" at the page, as the + panel's 仅自己): each of
// ir_web's logins is a person of its own. Made by no one (the host's ir with no login), every
// person's. An agent that makes one acts for its turn's login. Never all of ir_web ("ir_web/*"):
// the page has no such choice, and named it as the app (Ir-Web) where 唤醒 says it.
func makerOn(c caller) []api.Trigger {
	from := readerOf(c)
	if c.Login == "" && (c.Host() || c.App == api.WebApp || c.App == "") {
		from = channel.Everyone
	}
	return []api.Trigger{{Message: &api.MessageTrigger{From: []string{from}}}}
}

// onText is what the entries of an agent's on that woke it ask of it, a line each after what woke
// it: "[woken: a member joins] greet them".
func (s *Server) onText(ts []api.Trigger) string {
	var b strings.Builder
	for i, t := range ts {
		if i == 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "\n[woken: %s] %s", s.ruleWords(t), t.Text)
	}
	return b.String()
}

// eventKinds are the kinds of event (api.Events) a line of a channel is: a join, or "people"
// where people came or everyone may speak now.
func eventKinds(ev *channel.Event) []string {
	switch {
	case ev == nil:
		return nil
	case ev.Type == "join", ev.Type == "people" && (len(ev.Added) > 0 || ev.Everyone):
		return []string{"join"}
	}
	return nil
}

// eventFires: one of on is for an event of kinds; texts, those of them with words.
func eventFires(on []api.Trigger, kinds []string) (texts []api.Trigger, ok bool) {
	for _, t := range on {
		if slices.ContainsFunc(t.Event, func(e string) bool { return slices.Contains(kinds, e) }) {
			ok = true
			if t.Text != "" {
				texts = append(texts, t)
			}
		}
	}
	return texts, ok
}

// eventWakes: a line of channel ch (number seq, words text) told of ev: the agents subscribed
// to an event of its kinds are woken, not the one it is about. What an agent's doing set off goes on its run, and counts toward the agents in a row.
func (s *Server) eventWakes(ch string, seq int64, ev *channel.Event, text string, kinds []string) {
	list, _ := s.relay.Agents(ch)
	who, lk := deliver.From{}, s.relay.Chain.Of(ch, "")
	if id, ok := store.SessionOfMember(ev.Member); ok {
		who, lk = deliver.From{Member: ev.Member, Session: id}, s.relay.Chain.Of(ch, id)
	}
	stopped := false
	for _, a := range list {
		if store.AgentMember(a.Session) == ev.Member {
			continue
		}
		texts, ok := eventFires(a.On, kinds)
		if !ok {
			continue
		}
		if relay.Passes(who) && lk.Hop >= deliver.MaxHops {
			if !stopped {
				s.relay.Stopped(ch, seq, deliver.MaxHops, lk.Origin)
				stopped = true
			}
			continue
		}
		go s.wakeFor(ch, a.Session, seq, text+s.onText(texts), s.relay.Chain.Reach(who, lk))
	}
}

// wakeFor gives words to agent to in channel ch, at its event seq: Iridium's own, for a
// subscription (in its <iridium>: relay.Delivery Own).
func (s *Server) wakeFor(ch, to string, seq int64, words string, lk relay.Link) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := s.relay.Deliver(ctx, relay.Delivery{Channel: ch, To: to, Seq: seq, Said: words, Own: true, From: relay.FromIridium, Link: lk}); err != nil {
		s.logf("server: channel %s: a subscription of %s: %v", ch, to, err)
	}
}

// cronAgents wakes the agents a time of whose subscriptions is minute at, each once a minute:
// a line of the channel says so, and it is what they are given.
func (s *Server) cronAgents(at time.Time) {
	r := &s.scripts
	for _, m := range s.ch.Subscribers() {
		var texts []api.Trigger
		due := false
		for _, t := range m.On() {
			if t.Cron == "" {
				continue
			}
			if sp, err := cron.Parse(t.Cron); err == nil && sp.Match(at) {
				due = true
				if t.Text != "" {
					texts = append(texts, t)
				}
			}
		}
		if !due || !s.relay.Counts(m.Session) {
			continue
		}
		k := m.Channel + "\x00" + m.Member
		r.mu.Lock()
		if r.cron == nil {
			r.cron = map[string]time.Time{}
		}
		done := r.cron[k].Equal(at)
		r.cron[k] = at
		r.mu.Unlock()
		if done {
			continue
		}
		if st, err := s.ss.State(m.Channel); err != nil || st.Archived {
			continue
		}
		shown := s.ch.ShownIn(m.Channel, m.Session)
		text := fmt.Sprintf("定时 %s → @%s", at.Format("15:04"), shown)
		seq := s.sat.Happened(m.Channel, satori.User{}, text, api.SystemID, &channel.Event{Type: "cron", Member: m.Member, Nick: shown})
		if seq == 0 {
			continue
		}
		go s.wakeFor(m.Channel, m.Session, seq, text+s.onText(texts), s.relay.Chain.Person(m.Channel, api.SystemID))
	}
}

// ring refuses subscriptions on for agent member of channel ch that would close a ring of agents
// alone (kumo, 2026-11-24: not allowed from the start, not warned of): each one's last words
// waking the next, round to the first, no one having called anyone. An agent calls another by
// naming it (@). A ring through a command is not this: its words name whom they wake (loops).
// nil: none, or on is not a change of them (unknown channel).
func (s *Server) ring(ch, member string, on []api.Trigger) error {
	ms, err := s.ch.Named(ch)
	if err != nil {
		return nil
	}
	type node struct {
		member, nick string
		on           []api.Trigger
	}
	var nodes []node
	first := -1
	for _, m := range ms {
		if !m.Agent() {
			continue
		}
		n := node{member: m.Member, nick: m.Shown(), on: m.On()}
		if m.Member == member {
			n.on, first = on, len(nodes)
		}
		nodes = append(nodes, n)
	}
	if first < 0 {
		// Not of the channel yet (it joins with these): what it would be there.
		first = len(nodes)
		nodes = append(nodes, node{member: member, nick: "it", on: on})
	}
	wakes := func(a, b node) bool {
		return a.member != b.member && slices.ContainsFunc(b.on, func(t api.Trigger) bool {
			return t.Message != nil && (len(t.Message.From) == 0 || deliver.Receives(t.Message.From, a.member))
		})
	}
	seen := map[int]bool{}
	var path []int
	var walk func(i int) bool
	walk = func(i int) bool {
		path = append(path, i)
		seen[i] = true
		for j := range nodes {
			if !wakes(nodes[i], nodes[j]) {
				continue
			}
			if j == first || (!seen[j] && walk(j)) {
				return true
			}
		}
		path = path[:len(path)-1]
		return false
	}
	if !walk(first) {
		return nil
	}
	var names []string
	for _, k := range path {
		names = append(names, "@"+nodes[k].nick)
	}
	return fmt.Errorf("%w: a loop of agents waking each other by their last words alone: %s → %s; an agent calls another by naming it (@nick)", channel.ErrOn, strings.Join(names, " → "), names[0])
}

// loops are the rings of channel ch's subscriptions (warnings, a line each), those through
// member first: an agent's last words that wake another whose words wake the first, a script
// that names an agent whose words run it… Each goes round till MaxHops in a row.
func (s *Server) loops(ch, member string) []string {
	ms, err := s.ch.Named(ch)
	if err != nil {
		return nil
	}
	type node struct {
		member, name string
		on           []api.Trigger
		run          string // a script's command line
	}
	var nodes []node
	var agents []deliver.Agent
	for _, m := range ms {
		if m.Agent() {
			nodes = append(nodes, node{member: m.Member, name: "@" + m.Shown(), on: m.On()})
			agents = append(agents, deliver.Agent{Session: m.Session, Call: m.Shown()})
		}
	}
	if xs, err := s.st.Scripts(ch); err == nil {
		for _, x := range xs {
			if x.Enabled {
				nodes = append(nodes, node{member: scriptMember(x.Name), name: "「" + x.Name + "」", on: triggersOf(x), run: x.Run})
			}
		}
	}
	// wakes: what a's words set off of b. A script's words wake only whom they name; an agent's
	// last words, whoever's message subscription they are for.
	wakes := func(a, b node) bool {
		if a.member == b.member {
			return false
		}
		if a.run != "" {
			id, _ := store.SessionOfMember(b.member)
			return b.run == "" && slices.Contains(deliver.Called(a.run, agents), id)
		}
		return slices.ContainsFunc(b.on, func(t api.Trigger) bool {
			return t.Message != nil && (len(t.Message.From) == 0 || deliver.Receives(t.Message.From, a.member))
		})
	}
	// The first ring from each node, as the names it goes through.
	var out []string
	seen := map[string]bool{}
	var path []int
	on := map[int]bool{}
	var walk func(i int) bool
	walk = func(i int) bool {
		path = append(path, i)
		on[i] = true
		defer func() { path = path[:len(path)-1]; on[i] = false }()
		for j := range nodes {
			if !wakes(nodes[i], nodes[j]) {
				continue
			}
			if j == path[0] {
				var names []string
				for _, k := range path {
					names = append(names, nodes[k].name)
				}
				key := strings.Join(slices.Sorted(slices.Values(names)), " ")
				if !seen[key] {
					seen[key] = true
					out = append(out, fmt.Sprintf("loop: %s → %s (stops after %d in a row)", strings.Join(names, " → "), nodes[path[0]].name, deliver.MaxHops))
				}
				return true
			}
			if !on[j] && j > path[0] && walk(j) {
				return true
			}
		}
		return false
	}
	for i := range nodes {
		walk(i)
	}
	// Those through member first.
	slices.SortStableFunc(out, func(a, b string) int {
		ia := strings.Contains(a, s.memberName(ch, member))
		ib := strings.Contains(b, s.memberName(ch, member))
		switch {
		case ia && !ib:
			return -1
		case ib && !ia:
			return 1
		}
		return 0
	})
	return out
}

// memberName is member as a ring names it: "@nick", a script's 「name」.
func (s *Server) memberName(ch, member string) string {
	if name, ok := strings.CutPrefix(member, scriptMemberPrefix); ok {
		return "「" + name + "」"
	}
	if id, ok := store.SessionOfMember(member); ok {
		return "@" + s.ch.ShownIn(ch, id)
	}
	return member
}
