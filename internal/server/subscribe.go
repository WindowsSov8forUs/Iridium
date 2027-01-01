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
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/relay"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/store"
)

// validateWake checks explicit sender choices before creating a session or changing a nick.
// A hosted agent's member ID belongs to this channel's node, not its executor.
func (s *Server) validateWake(ch string, on, was []api.Trigger) error {
	had := map[string]bool{}
	for _, tr := range was {
		if tr.Message == nil {
			continue
		}
		for _, raw := range tr.Message.From {
			if id, err := s.parseID(raw); err == nil {
				had[id] = true
			}
		}
	}
	var people map[string]bool
	var linkCheck map[string]func(string) bool
	for i, tr := range on {
		if tr.Message == nil {
			continue
		}
		for _, raw := range tr.Message.From {
			id, err := s.parseID(raw)
			if err != nil {
				return err
			}
			if had[id] {
				continue
			}
			switch {
			case id == ident.Everyone, id == ident.AnyAgent:
				continue
			case ident.IsAgent(id):
				if session, ok := s.sessionOf(id); ok && s.ch.In(ch, session) {
					continue
				}
			case ident.KindOf(id) == ident.Script:
				node, name, _ := ident.ScriptName(id)
				if _, ok, err := s.st.Script(ch, name); err != nil {
					return err
				} else if ok && node == s.self {
					continue
				}
			default:
				if node, login, isLogin := ident.Login(id); isLogin && node != s.self && s.isNodeApp(node) {
					if linkCheck == nil {
						linkCheck = map[string]func(string) bool{}
					}
					among, ok := linkCheck[node]
					if !ok {
						g, _ := s.guildOf(ch)
						_, loginHas := s.linkGroupOf(node, g)
						among = s.amongPeople(ch, node, true, loginHas)
						linkCheck[node] = among
					}
					if among(login) {
						continue
					}
					break
				}
				// Include people on Links sharing this group, just as the wake menu does, and every
				// Bot in the channel, a linked Iridium's too.
				if people == nil {
					apps, logins, bots, err := s.peopleOf(ch)
					if err != nil {
						return err
					}
					people = make(map[string]bool)
					for _, a := range apps {
						people[a.Member] = a.Whole
					}
					for _, l := range logins {
						people[l.Member] = true
					}
					for _, b := range bots {
						people[b.Member] = true
					}
				}
				if people[id] {
					continue
				}
				matched := false
				for p, ok := range people {
					if !ok || !ident.Wildcard(p) || !ident.Matches(p, id) {
						continue
					}
					if p == s.self+"/*" {
						if _, exists := s.gate().Endpoint(id); !exists {
							continue
						}
					}
					matched = true
					break
				}
				if matched {
					continue
				}
			}
			return fmt.Errorf("%w[%d].message.from: %q is not a member of this channel", channel.ErrOn, i, id)
		}
	}
	return nil
}

// makerOn is what wakes agent id brought into a channel by c, where nothing else is said
// (docs/channels.md "唤醒"): the words of the person who brought it in, its login (an agent's
// ir: its turn's login), and, brought in by an agent, that agent's status tag naming it. The
// host's ir with no login: the host's Master's words. Never everyone ("*").
func (s *Server) makerOn(c caller, id string) []api.Trigger {
	var from []string
	if callerSID, byLinkAgent := strings.CutPrefix(c.Login, ident.AgentPrefix); byLinkAgent && callerSID != "" && (s.isLinkCaller(c) || c.via != "") {
		// Clear local agent flags so turnLink does not rewrite the Link agent login to HostID
		// before turnIdentity unwraps c.linkFor.
		turn := c
		turn.agent, turn.session = false, ""
		if p, ok := s.turnIdentity(turn); ok && p.Login != "" && p.Login != gate.HostID && p.Login != unknownOrigin {
			from = append(from, ident.PersonOf(p.App, p.Login))
		}
		if callerSID != id {
			from = append(from, s.agentID(callerSID))
		}
	} else {
		if c.Login == "" && (c.Host() || c.App == s.self || c.App == "") {
			if m, err := s.st.AccessList(store.Host); err == nil && m.Master != "" {
				from = append(from, m.Master)
			}
		} else {
			from = append(from, s.readerOf(c))
		}
		if c.session != "" && c.session != id {
			from = append(from, s.agentID(c.session))
		}
	}
	if len(from) == 0 {
		return []api.Trigger{}
	}
	return []api.Trigger{{Message: &api.MessageTrigger{From: from}}}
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
// to an event of its kinds are woken, not the one it is about. What an agent's doing set off goes on its run.
func (s *Server) eventWakes(ch string, seq int64, ev *channel.Event, text string, kinds []string) {
	list, _ := s.relay.Agents(ch)
	who, lk := deliver.From{}, s.relay.Chain.Of(ch, "")
	if id, ok := s.sessionOf(ev.Member); ok {
		who, lk = deliver.From{Member: ev.Member, Session: id}, s.relay.Chain.Of(ch, id)
	}
	for _, a := range list {
		if s.agentID(a.Session) == ev.Member {
			continue
		}
		texts, ok := eventFires(a.On, kinds)
		if !ok {
			continue
		}
		go s.wakeFor(ch, a.Session, seq, text+s.onText(texts), s.relay.Chain.Reach(who, lk), nil)
	}
}

// wakeFor gives words to agent to in channel ch, at its event seq: Iridium's own, for a
// subscription (in its <iridium>: relay.Delivery Own).
func (s *Server) wakeFor(ch, to string, seq int64, words string, lk relay.Link, origin *gate.Identity) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := s.relay.Deliver(ctx, relay.Delivery{Channel: ch, To: to, Seq: seq, Said: words, Own: true, From: relay.FromIridium, Link: lk, Origin: origin}); err != nil {
		s.logf("server: channel %s: a subscription of %s: %v", ch, to, err)
	}
}

// cronAgents wakes the agents a time of whose subscriptions is minute at, each once a minute:
// a line of the channel says so, and it is what they are given.
func (s *Server) cronAgents(at time.Time) {
	r := &s.scripts
	for _, m := range s.ch.Subscribers() {
		type group struct {
			key    string
			origin *gate.Identity
			texts  []api.Trigger
		}
		var groups []group
		due := false
		for _, t := range m.On() {
			if t.Cron == "" {
				continue
			}
			if sp, err := cron.Parse(t.Cron); err == nil && sp.Match(at) {
				due = true
				o := s.cronActorOrigin(m.Channel, m.Session, t)
				key := ""
				if o != nil {
					key = o.ID()
				}
				idx := slices.IndexFunc(groups, func(g group) bool { return g.key == key })
				if idx < 0 {
					groups = append(groups, group{key: key, origin: o})
					idx = len(groups) - 1
				}
				if t.Text != "" {
					groups[idx].texts = append(groups[idx].texts, t)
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
		for _, g := range groups {
			go s.wakeFor(m.Channel, m.Session, seq, text+s.onText(g.texts), s.relay.Chain.Person(m.Channel, api.SystemID), g.origin)
		}
	}
}

// loops are the rings of channel ch's subscriptions through a command (warnings, a line each),
// those through member first: a script that names an agent whose words run it… Each goes round
// till MaxIdle turns in a row are of words alone. Agents wake each other by explicit mentions or handoffs.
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
			agents = append(agents, deliver.Agent{Session: m.Session, Member: m.Member, Call: m.Shown()})
		}
	}
	if xs, err := s.st.Scripts(ch); err == nil {
		for _, x := range xs {
			if x.Enabled {
				nodes = append(nodes, node{member: s.scriptMember(x.Name), name: "「" + x.Name + "」", on: triggersOf(x), run: x.Run})
			}
		}
	}
	// wakes: what a's words set off of b. A script's words wake only whom they name; an agent's
	// last words, the scripts whose message subscription they are for.
	wakes := func(a, b node) bool {
		if a.member == b.member {
			return false
		}
		if a.run != "" {
			id, _ := s.sessionOf(b.member)
			return b.run == "" && slices.Contains(deliver.Called(a.run, agents), id)
		}
		return b.run != "" && slices.ContainsFunc(b.on, func(t api.Trigger) bool {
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
					out = append(out, fmt.Sprintf("loop: %s → %s (stops only after %d agent turns in a row with no tool called)", strings.Join(names, " → "), nodes[path[0]].name, deliver.MaxIdle))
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
	if _, name, ok := ident.ScriptName(member); ok {
		return "「" + name + "」"
	}
	if id, ok := s.sessionOf(member); ok {
		return "@" + s.ch.ShownIn(ch, id)
	}
	return member
}
