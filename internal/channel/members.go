package channel

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/namepool"
	"github.com/kumoSleeping/iridium/internal/store"
)

var (
	ErrNick      = namepool.ErrInvalidNick
	ErrNickTaken = namepool.ErrNickTaken
	ErrFarNick   = namepool.ErrFarNick
	ErrNoMember  = fault.New(fault.NoSuchMember, "no such member")
	ErrMember    = fault.New(fault.Member, "already in the channel")
	ErrChannel   = fault.New(fault.NoSuchChannel, "no such channel")
	// ErrApprovers: invalid approvers list for an agent (self, wildcard agent, bad id, cycle).
	ErrApprovers = fault.New(fault.BadApprovers, "bad approvers")
)

// written makes channel's default people (everyone) a row of its own, once someone changes its
// members. ErrChannel: channel is none.
func (s *Service) written(channel string) error {
	if _, ok := s.Channel(channel); !ok {
		return ErrChannel
	}
	rows, err := s.st.ChannelMembers(channel)
	if err != nil || len(rows) > 0 {
		return err
	}
	defer s.changed()
	return s.st.PutChannelMember(store.ChannelMember{Channel: channel, Member: Everyone, Triggers: PersonRow})
}

// An existing session can join many channels, but receives its own name only once.
func (s *Service) given(channel, session string) error {
	if s.Name(session) != "" {
		return nil
	}
	if _, far := s.far(session); far {
		return nil
	}
	if s.GiveName == nil {
		if s.NameOnJoin != nil {
			return s.NameOnJoin(channel, session)
		}
		return nil
	}
	taken := func(name string) bool {
		for _, n := range s.members().names {
			if strings.EqualFold(n, name) {
				return true
			}
		}
		return false
	}
	name := s.GiveName(session, taken)
	if name == "" {
		return nil
	}
	return s.st.SetAgentCalled(session, name)
}

// The store reads local names and nicknames under its write lock. Peer
// agents and people are resolved here using the same roster as mentions.
func (s *Service) nickScope(channel, session, nick string, restoring bool) (store.NickScope, error) {
	scope := store.NickScope{Own: s.Name(session)}
	if !restoring && (nick == "" || nick == scope.Own) {
		return scope, nil
	}
	if s.PeopleNames != nil {
		names, err := s.PeopleNames(channel)
		if err != nil {
			return scope, err
		}
		scope.Reserved = names
	}
	for _, id := range s.Agents(channel) {
		if id != session {
			if st, far := s.far(id); far && st != nil && st.AgentName != "" {
				scope.Reserved = append(scope.Reserved, st.AgentName)
			}
		}
	}
	return scope, nil
}

// CheckNick checks an existing session's proposed nickname before a batch.
// Join and SetNick repeat the check under the store's write lock.
func (s *Service) CheckNick(channel, session, nick string) error {
	scope, err := s.nickScope(channel, session, nick, false)
	if err != nil {
		return err
	}
	return s.st.CheckChannelNick(channel, session, namepool.ChannelNick(scope.Own, nick), scope)
}

func (s *Service) SetNick(channel, session, nick string) error {
	if err := namepool.Validate(nick); err != nil {
		return err
	}
	s.jmu.Lock()
	defer s.jmu.Unlock()
	scope, err := s.nickScope(channel, session, nick, false)
	if err != nil {
		return err
	}
	return s.st.SetChannelNick(channel, session, namepool.ChannelNick(scope.Own, nick), scope)
}

// Join puts session's agent in channel, its subscriptions on (none: only what names it): a
// subscription. There it sees what is said and is called by what names it; it has seen nothing
// of the channel yet. nick, if any, is its name there (ErrNickTaken where another goes by it);
// otherwise the agent uses its own name.
// A returning member keeps a free nickname or gets an unambiguous fallback.
func (s *Service) Join(channel, session string, on []api.Trigger, nick string, fromArchive bool) (Member, error) {
	return s.JoinWith(channel, session, on, nick, fromArchive, nil)
}

// JoinWith adds session to channel and runs inTx inside the same SQLite transaction.
func (s *Service) JoinWith(channel, session string, on []api.Trigger, nick string, fromArchive bool, inTx func(*sql.Tx) error) (Member, error) {
	s.jmu.Lock()
	if s.In(channel, session) {
		s.jmu.Unlock()
		return Member{}, ErrMember
	}
	on, err := s.CleanOn(on, s.agentID(session))
	if err != nil {
		s.jmu.Unlock()
		return Member{}, err
	}
	if err := namepool.Validate(nick); err != nil {
		s.jmu.Unlock()
		return Member{}, err
	}
	if err := s.written(channel); err != nil {
		s.jmu.Unlock()
		return Member{}, err
	}
	if err := s.given(channel, session); err != nil {
		s.jmu.Unlock()
		return Member{}, err
	}
	scope, err := s.nickScope(channel, session, nick, fromArchive)
	if err != nil {
		s.jmu.Unlock()
		return Member{}, err
	}
	nick = namepool.ChannelNick(scope.Own, nick)
	row := store.ChannelMember{Channel: channel, Member: s.agentID(session), Triggers: EncodeTriggers(on), Nick: nick}
	err = s.st.JoinChannelMemberWith(&row, fromArchive, scope, inTx)
	s.changed()
	s.jmu.Unlock()
	if err != nil {
		return Member{}, err
	}
	if inTx == nil && s.OnAgentJoined != nil {
		s.OnAgentJoined(channel, session)
	}
	return Member{ChannelMember: row, Session: session, Name: s.Name(session)}, nil
}

// Moved: session next goes on in session old's place (a session cleared): the channels old is
// a member of (its name in each), its name and its face are next's.
func (s *Service) Moved(old, next string) error {
	s.jmu.Lock()
	err := s.st.MoveAgent(old, next)
	s.changed()
	s.jmu.Unlock()
	if err == nil && s.OnAgentMoved != nil {
		s.OnAgentMoved(old, next)
	}
	return err
}

// ReID: session old is next, the same session by another ID (store.RenameSession): every row
// that names it is next's. Rows: how many of each "table.column" were changed.
func (s *Service) ReID(old, next string) (map[string]int64, error) {
	s.jmu.Lock()
	defer s.jmu.Unlock()
	rows, err := s.st.RenameSession(old, next)
	s.changed()
	return rows, err
}

// Leave takes member out of channel.
func (s *Service) Leave(channel, member string) error {
	var before []string
	sid, agent := s.sessionOf(member)
	if !agent && !ident.IsAgent(member) && s.OnPeople != nil {
		before = s.People(channel)
	}
	ok, err := s.st.RemoveChannelMember(channel, member)
	s.changed()
	if err == nil && !ok {
		err = ErrNoMember
	}
	if err == nil {
		err = s.unsubscribe(channel, func(from string) bool { return from == member })
	}
	if err == nil {
		err = s.pruneApprovers(channel, func(who string) bool { return who == member })
	}
	if err == nil && before != nil {
		s.OnPeople(channel, before, s.People(channel))
	}
	if err == nil && agent && s.OnAgentLeft != nil {
		s.OnAgentLeft(channel, sid)
	}
	return err
}

// unsubscribe takes the senders gone says are gone out of what wakes each agent of channel (a
// message subscription's from); one that named no other is gone with them, not left as one from
// anyone.
func (s *Service) unsubscribe(channel string, gone func(from string) bool) error {
	ms, err := s.Members(channel)
	if err != nil {
		return err
	}
	for _, m := range ms {
		if !m.Agent() {
			continue
		}
		var on []api.Trigger
		changed := false
		for _, t := range m.On() {
			if t.Message == nil || !slices.ContainsFunc(t.Message.From, gone) {
				on = append(on, t)
				continue
			}
			changed = true
			if from := slices.DeleteFunc(slices.Clone(t.Message.From), gone); len(from) > 0 {
				msg := *t.Message
				msg.From = from
				t.Message = &msg
				on = append(on, t)
			}
		}
		if !changed {
			continue
		}
		m.Triggers = EncodeTriggers(on)
		if err := s.st.PutChannelMember(m.ChannelMember); err != nil {
			return err
		}
		s.changed()
	}
	return nil
}

// EveryoneTo is on with everyone ("*") among a message subscription's senders put as people,
// each once; one left with no sender goes (none would be anyone). changed false: none had it.
func EveryoneTo(on []api.Trigger, people []string) ([]api.Trigger, bool) {
	out := make([]api.Trigger, 0, len(on))
	changed := false
	for _, t := range on {
		if t.Message == nil || !slices.Contains(t.Message.From, Everyone) {
			out = append(out, t)
			continue
		}
		changed = true
		var from []string
		for _, e := range t.Message.From {
			es := []string{e}
			if e == Everyone {
				es = people
			}
			for _, x := range es {
				if !slices.Contains(from, x) {
					from = append(from, x)
				}
			}
		}
		if len(from) == 0 {
			continue
		}
		msg := *t.Message
		msg.From = from
		t.Message = &msg
		out = append(out, t)
	}
	return out, changed
}

// EveryoneToPeople puts, in the wake list of each agent of channel, people where it has everyone
// (EveryoneTo; kumo, 2026-12-15: a wake list names people). changed: one had it.
func (s *Service) EveryoneToPeople(channel string, people []string) (changed bool, err error) {
	ms, err := s.Members(channel)
	if err != nil {
		return false, err
	}
	for _, m := range ms {
		if !m.Agent() {
			continue
		}
		on, ok := EveryoneTo(m.On(), people)
		if !ok {
			continue
		}
		changed = true
		m.Triggers = EncodeTriggers(on)
		if err := s.st.PutChannelMember(m.ChannelMember); err != nil {
			return changed, err
		}
		s.changed()
	}
	return changed, nil
}

// pruneApprovers removes entries matched by gone from every agent's approvers list in channel.
func (s *Service) pruneApprovers(channel string, gone func(who string) bool) error {
	ms, err := s.Members(channel)
	if err != nil {
		return err
	}
	for _, m := range ms {
		if !m.Agent() {
			continue
		}
		cur := m.Approvers()
		if !slices.ContainsFunc(cur, gone) {
			continue
		}
		next := slices.DeleteFunc(slices.Clone(cur), gone)
		m.ChannelMember.Approvers = EncodeApprovers(next)
		if err := s.st.PutChannelMember(m.ChannelMember); err != nil {
			return err
		}
		s.changed()
	}
	return nil
}

// CleanApprovers validates and deduplicates an approvers list for agent self: "*", "<node>/*",
// "<node>/<login>" or "<node>/agent:<session>" (never self, never "agent:*", never bots).
func (s *Service) CleanApprovers(list []string, self string) ([]string, error) {
	var out []string
	for _, raw := range list {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if s.ParseID != nil {
			var err error
			if raw, err = s.ParseID(raw); err != nil {
				return nil, err
			}
		}
		if raw == self {
			return nil, fmt.Errorf("%w: an agent cannot approve itself", ErrApprovers)
		}
		if raw == ident.AnyAgent {
			return nil, fmt.Errorf("%w: agent:* is not allowed; name each agent", ErrApprovers)
		}
		ok := raw == Everyone || ident.KindOf(raw) == ident.Person || ident.IsAgent(raw) ||
			(strings.HasSuffix(raw, "/*") && strings.Count(raw, "/") == 1 && !strings.HasPrefix(raw, "/"))
		if !ok {
			return nil, fmt.Errorf("%w: %q (use \"*\", \"<node>/*\", \"<node>/<login>\", or \"<node>/agent:<session>\")", ErrApprovers, raw)
		}
		if !slices.Contains(out, raw) {
			out = append(out, raw)
		}
	}
	return out, nil
}

// UnsubscribeGone takes out of what wakes each agent, in every channel, the agents that are no
// members of that channel (left before a member's leaving did so: the upgrade); how many
// channels had one.
func (s *Service) UnsubscribeGone() (int, error) {
	n := 0
	for _, c := range s.Channels() {
		ms, err := s.Members(c.ID)
		if err != nil {
			return n, err
		}
		in := map[string]bool{}
		for _, m := range ms {
			in[m.Member] = true
		}
		had := false
		err = s.unsubscribe(c.ID, func(from string) bool {
			g := ident.IsAgent(from) && !in[from]
			had = had || g
			return g
		})
		if err != nil {
			return n, err
		}
		if had {
			n++
		}
	}
	return n, nil
}

// Change updates subscriptions and approvers for an existing member.
func (s *Service) Change(channel, member string, on *[]api.Trigger, approvers *[]string) (Member, error) {
	if err := s.written(channel); err != nil {
		return Member{}, err
	}
	ms, err := s.Members(channel)
	if err != nil {
		return Member{}, err
	}
	for _, m := range ms {
		if m.Member != member {
			continue
		}
		if on != nil {
			if !m.Agent() {
				return Member{}, fmt.Errorf("%w: a person subscribes to nothing", ErrOn)
			}
			set, err := s.CleanOn(*on, m.Member)
			if err != nil {
				return Member{}, err
			}
			m.Triggers = EncodeTriggers(set)
		}
		if approvers != nil {
			if !m.Agent() {
				return Member{}, fmt.Errorf("%w: only an agent has approvers", ErrApprovers)
			}
			set, err := s.CleanApprovers(*approvers, m.Member)
			if err != nil {
				return Member{}, err
			}
			m.ChannelMember.Approvers = EncodeApprovers(set)
		}
		defer s.changed()
		return m, s.st.PutChannelMember(m.ChannelMember)
	}
	return Member{}, ErrNoMember
}

// Create makes a channel, listed in cwd at machine. Its people are
// everyone until they are set (the server sets a new one's as it makes it); it has no agent
// until one joins.
func (s *Service) Create(c store.Channel) error {
	if c.ID == "" {
		return ErrChannel
	}
	defer s.changed()
	return s.st.PutChannel(c)
}

// Update changes a channel's name and working directory together.
func (s *Service) Update(id string, name *string, by string, cwd *string) error {
	c, ok := s.Channel(id)
	if !ok {
		return ErrChannel
	}
	if name != nil {
		c.Name, c.NamedBy = *name, by
	}
	if cwd != nil {
		c.Cwd, c.Machine = *cwd, ""
	}
	defer s.changed()
	return s.st.PutChannel(c)
}

// SetNeed sets or clears a channel's "needs you" mark of by (the session whose turn says it; ""
// a person) and its scoped target members. A channel keeps one mark per setter, newest first: a
// turn adds, replaces or removes its own alone (kumo #254: another agent's turn replaced or
// cleared the one on kumo); a person's clear ("" by "") clears them all. replySeq identifies a
// reply being finalized, 0 marks a new action. A nil replySeq clears on a user message without
// advancing NeedSeq. changed: what shows changed.
func (s *Service) SetNeed(id, need, by string, needFor []string, replySeq *int64) (bool, error) {
	return s.setNeed(id, need, by, needFor, replySeq, nil)
}

// SetHandoffNeed ties a delivery failure to its original message. A delayed result
// must not replace a person's request or clear a different turn's mark.
func (s *Service) SetHandoffNeed(id, by string, seq int64, previous, need string, needFor []string) (bool, error) {
	return s.setNeed(id, need, by, needFor, &seq, &previous)
}

func (s *Service) onePerson(id string) string {
	if s.OnePerson != nil {
		return s.OnePerson(id)
	}
	return id
}

// AnswerNeed resolves pending "needs you" marks in channel id answered by author's user message
// (or by clearBy when the message clicked a quick-reply choice button of session clearBy).
// Unscoped marks clear on any user message; scoped marks drop only the speaking target and clear
// once no target remains.
func (s *Service) AnswerNeed(id, author, clearBy string) (bool, error) {
	defer s.lock(id)()
	c, ok := s.Channel(id)
	if !ok {
		return false, ErrChannel
	}
	if len(c.Needs) == 0 {
		return false, nil
	}
	who := s.onePerson(author)
	var needs []store.ChannelNeed
	for _, n := range c.Needs {
		if clearBy != "" && n.By == clearBy {
			continue
		}
		if len(n.For) == 0 {
			continue
		}
		if who == "" {
			needs = append(needs, n)
			continue
		}
		left := slices.DeleteFunc(slices.Clone(n.For), func(t string) bool {
			return s.onePerson(t) == who
		})
		if len(left) > 0 {
			n.For = left
			needs = append(needs, n)
		}
	}
	return s.writeNeeds(c, needs, c.NeedSeq)
}

func (s *Service) setNeed(id, need, by string, needFor []string, replySeq *int64, previous *string) (bool, error) {
	// Serialize the sequence check and write with the user message's auto-clear.
	defer s.lock(id)()
	c, ok := s.Channel(id)
	if !ok {
		return false, ErrChannel
	}
	nextSeq := c.NeedSeq
	if replySeq != nil {
		nextSeq = s.End(id)
		if *replySeq > 0 && nextSeq > *replySeq && s.st.ChannelLastUser(id) > *replySeq {
			if previous != nil || (need != "" && len(needFor) == 0) {
				return false, nil
			}
			if need != "" {
				if speakers, err := s.st.ChannelUserSpeakersAfter(id, *replySeq); err == nil && len(speakers) > 0 {
					spoke := make(map[string]bool, len(speakers))
					for _, a := range speakers {
						if p := s.onePerson(a); p != "" {
							spoke[p] = true
						}
					}
					needFor = slices.DeleteFunc(slices.Clone(needFor), func(t string) bool {
						return spoke[s.onePerson(t)]
					})
					if len(needFor) == 0 {
						return false, nil
					}
				}
			}
		}
	}
	markSeq := nextSeq
	if replySeq != nil && *replySeq > 0 {
		markSeq = *replySeq
	}
	if previous != nil {
		markSeq = *replySeq
		match := slices.ContainsFunc(c.Needs, func(n store.ChannelNeed) bool {
			return n.By == by && n.Seq == markSeq && n.Need == *previous
		})
		if !match && (need == "" || len(c.Needs) != 0) {
			return false, nil
		}
	} else if need == "" && by != "" && replySeq != nil && *replySeq > 0 {
		if slices.ContainsFunc(c.Needs, func(n store.ChannelNeed) bool { return n.By == by && n.Seq > *replySeq }) {
			return false, nil
		}
	}
	all := need == "" && by == ""
	needs := slices.DeleteFunc(slices.Clone(c.Needs), func(n store.ChannelNeed) bool { return all || n.By == by })
	if need != "" {
		needs = append([]store.ChannelNeed{{By: by, Need: need, For: slices.Clone(needFor), Seq: markSeq}}, needs...)
	}
	return s.writeNeeds(c, needs, nextSeq)
}

func (s *Service) writeNeeds(c store.Channel, needs []store.ChannelNeed, nextSeq int64) (bool, error) {
	shown := func(l []store.ChannelNeed) []string {
		var out []string
		for _, n := range l {
			out = append(out, n.Need+"\x00"+strings.Join(n.For, ","))
		}
		return out
	}
	changed := !slices.Equal(shown(c.Needs), shown(needs))
	same := slices.EqualFunc(c.Needs, needs, func(a, b store.ChannelNeed) bool {
		return a.By == b.By && a.Need == b.Need && a.Seq == b.Seq && slices.Equal(a.For, b.For)
	})
	if same && c.NeedSeq == nextSeq {
		return false, nil
	}
	c.Needs, c.NeedSeq = needs, nextSeq
	if changed {
		defer s.changed()
	}
	return changed, s.st.PutChannel(c)
}

// Remove takes a channel away, its members with it; what was said in it stays.
func (s *Service) Remove(id string) error {
	if _, ok := s.Channel(id); !ok {
		return ErrChannel
	}
	agents := s.Agents(id)
	err := s.st.DeleteChannel(id)
	s.changed()
	if err == nil && s.OnAgentLeft != nil {
		for _, sid := range agents {
			s.OnAgentLeft(id, sid)
		}
	}
	return err
}

// Seen moves session's read position in its channel up to seq.
func (s *Service) Seen(channel, session string, seq int64) {
	defer s.changed()
	if err := s.st.SetChannelSeen(channel, s.agentID(session), seq); err != nil {
		s.logf("channel %s: %s read to %d: %v", channel, session, seq, err)
	}
}

// Unseen moves session's read position in channel back to seq: what it was to be given after
// that never reached it.
func (s *Service) Unseen(channel, session string, seq int64) {
	defer s.changed()
	if err := s.st.RewindChannelSeen(channel, s.agentID(session), seq); err != nil {
		s.logf("channel %s: %s back to %d: %v", channel, session, seq, err)
	}
}

// Between are channel's messages with numbers above after and below before, the latest limit
// of them, in order.
func (s *Service) Between(channel string, after, before int64, limit int) ([]Message, error) {
	rows, err := s.st.ChannelMessages(channel, before, -1, limit)
	if err != nil {
		return nil, err
	}
	var out []Message
	for _, r := range rows {
		if r.Seq > after {
			out = append(out, read(r))
		}
	}
	return out, nil
}

// ---- the people ----

// validPeople: m names people (docs/node.md "身份"): everyone, a node's people ("<node>/*"), one
// person or one Bot.
func validPeople(m string) bool {
	if m == Everyone {
		return true
	}
	if m == ident.AnyAgent {
		return false
	}
	k := ident.KindOf(m)
	return k == ident.Person || k == ident.Bot || ident.Wildcard(m)
}

// People are the people of channel as written: Everyone, a node's people ("<node>/*"), one person
// ("<node>/<login>") or Bot ("<node>/bot:<id>").
func (s *Service) People(channel string) []string {
	ms, _ := s.Members(channel)
	var out []string
	for _, m := range ms {
		if !m.Agent() && !ident.IsAgent(m.Member) {
			out = append(out, m.Member)
		}
	}
	return out
}

// Has: who (a person's or a Bot's whole ID; a node's every login, "<…>/*", as a wildcard)
// is one of channel's people, so may speak in it, answer its agents and change its members.
// Whoever is not still reads it.
func (s *Service) Has(channel, who string) bool {
	for _, m := range s.People(channel) {
		if m == Everyone || m == who || ident.Matches(m, who) || m == who+"/*" {
			return true
		}
	}
	return false
}

// SetPeople makes people the people of channel, in place of those it had; none is everyone.
func (s *Service) SetPeople(channel string, people []string) error {
	if len(people) == 0 {
		people = []string{Everyone}
	}
	for _, p := range people {
		if s.ParseID != nil {
			var err error
			if p, err = s.ParseID(p); err != nil {
				return err
			}
		}
		if !validPeople(p) {
			return fmt.Errorf("%w: %q", ErrPeople, p)
		}
	}
	if err := s.written(channel); err != nil {
		return err
	}
	// Told after the index is made anew (the defers run last first), and only when it is done.
	before, done := s.People(channel), false
	if s.OnPeople != nil {
		defer func() {
			if done {
				s.OnPeople(channel, before, s.People(channel))
			}
		}()
	}
	defer s.changed()
	for _, old := range before {
		if !slices.Contains(people, old) {
			if _, err := s.st.RemoveChannelMember(channel, old); err != nil {
				return err
			}
		}
	}
	for _, p := range people {
		// An explicit login grants entry even alongside Everyone.
		if err := s.st.PutChannelMember(store.ChannelMember{Channel: channel, Member: p, Triggers: PersonRow}); err != nil {
			return err
		}
	}
	done = true
	return nil
}

// ErrPeople: not a way to name people.
var ErrPeople = fault.New(fault.BadRequest, "people: \"*\", \"<node>/*\", \"<node>/<login>\" or \"<node>/bot:<id>\"")
