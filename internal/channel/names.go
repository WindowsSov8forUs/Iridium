package channel

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/ident"
)

// An agent's names (docs/channels.md "称呼", kumo, 2026-12-06): its own name, the one it chooses
// (Satori's user.name; two agents may have one), and its name in each channel (Satori's
// guild.member.nick, its row's nick there; "" its own name), unique in that channel among its
// members' (agents' and people's, any case). An agent that joins a channel, or whose name
// changes, where another goes by that name already is given "<name>-2" (-3…) there, and told
// once (OnTaken); a name so given (ChannelMember.Given) goes once its name is free there again.
// It may choose its name in a channel itself (SetMemberNick): that one is never taken back.

// Taken is a name in a channel given an agent because another there goes by its own: Session's
// agent goes by Nick in Channel, as Other (a member, or "a person") goes by Name there.
type Taken struct {
	Session, Channel, Other, Name, Nick string
}

// Name is the name session's agent chose ("" none yet). One another Iridium runs: the one it
// has there.
func (s *Service) Name(session string) string {
	if st, far := s.far(session); far {
		if st == nil {
			return ""
		}
		return st.AgentName
	}
	return s.members().names[session]
}

// Display is what session's agent is shown as while it has no name: its model's name, else its
// kind's (never kept as its name).
func (s *Service) Display(session string) string {
	if s.ss == nil {
		return ""
	}
	st, err := s.ss.State(session)
	if err != nil {
		if st, far := s.far(session); far && st != nil {
			return agents.ModelName(*st)
		}
		return ""
	}
	return agents.ModelName(*st)
}

// Shown is what session's agent is shown as outside a channel: its name, else Display.
func (s *Service) Shown(session string) string {
	return cmp.Or(s.Name(session), s.Display(session), "agent")
}

// ShownIn is what session's agent is shown as in channel: its name there (Member.Shown), Shown
// where it is none of channel's.
func (s *Service) ShownIn(channel, session string) string {
	ms, _ := s.Members(channel)
	for _, m := range ms {
		if m.Session == session {
			if c := m.Called(); c != "" {
				return c
			}
			break
		}
	}
	return s.Shown(session)
}

// Named are channel's members (Members), each agent with its Display where it has no name.
func (s *Service) Named(channel string) ([]Member, error) {
	ms, err := s.Members(channel)
	if err != nil {
		return nil, err
	}
	for i, m := range ms {
		if m.Agent() && m.Called() == "" {
			ms[i].Display = s.Display(m.Session)
		}
	}
	return ms, nil
}

// SetName makes name session's agent's own name ("": none). ErrNick: no name; ErrFarNick:
// another Iridium runs it. In each channel it is in where another goes by name, it is given
// "<name>-2" (settle).
func (s *Service) SetName(session, name string) error {
	if name != "" && !deliver.ValidNick(name) {
		return ErrNick
	}
	if _, far := s.far(session); far {
		return ErrFarNick
	}
	s.nmu.Lock()
	defer s.nmu.Unlock()
	was := s.Name(session)
	err := s.st.SetAgentCalled(session, name)
	s.changed()
	if err != nil {
		return err
	}
	s.renamed(session, was)
	return nil
}

// Renamed: session's agent, one another Iridium runs, goes by another name there (was before):
// settled in each channel here as SetName does.
func (s *Service) Renamed(session, was string) {
	s.nmu.Lock()
	defer s.nmu.Unlock()
	s.renamed(session, was)
}

// renamed settles each channel of session's agent, its name changed from was. Under nmu.
func (s *Service) renamed(session, was string) {
	member := ident.AgentOf(s.st.Node(), session)
	for _, ch := range s.Of(session) {
		ms, _ := s.Members(ch)
		for _, m := range ms {
			// The name given for the name it had: gone with it.
			if m.Member == member && m.Nick != "" && (m.Given || strings.EqualFold(m.Nick, m.Name)) {
				s.setNick(ch, member, "", false)
			}
		}
		s.settle(ch, session)
	}
}

// SetMemberNick makes nick session's agent's name in channel ("": its own name, as settle has
// it). ErrNick: no name; ErrNickTaken: another member there goes by it (any case);
// ErrNoMember: it is none of channel's.
func (s *Service) SetMemberNick(channel, session, nick string) error {
	if nick != "" && !deliver.ValidNick(nick) {
		return ErrNick
	}
	s.nmu.Lock()
	defer s.nmu.Unlock()
	ms, err := s.Members(channel)
	if err != nil {
		return err
	}
	member := ident.AgentOf(s.st.Node(), session)
	var me *Member
	for i := range ms {
		if ms[i].Member == member {
			me = &ms[i]
		}
	}
	if me == nil {
		return ErrNoMember
	}
	if nick != "" {
		if other := s.holder(channel, ms, nick, session); other != "" {
			return fmt.Errorf("%q: %s goes by it in this channel: %w", nick, other, ErrNickTaken)
		}
		if nick == me.Name {
			nick = "" // its own name: the default
		}
	}
	if err := s.setNick(channel, member, nick, false); err != nil {
		return err
	}
	s.settle(channel, session)
	return nil
}

// setNick writes member's nick in channel; given: Iridium gave it.
func (s *Service) setNick(channel, member, nick string, given bool) error {
	defer s.changed()
	return s.st.SetMemberNick(channel, member, nick, given)
}

// holder is who of ms (channel's members), besides session's agent, goes by name (any case): an
// agent member, or "a person" (one of channel's people: PeopleNames); "" none. 全体成员 and
// 全体Agent are always taken.
func (s *Service) holder(channel string, ms []Member, name, session string) string {
	if deliver.Reserved(name) {
		return "everyone"
	}
	for _, m := range ms {
		if m.Agent() && m.Session != session && strings.EqualFold(m.Called(), name) {
			return m.Member
		}
	}
	if s.PeopleNames != nil && slices.ContainsFunc(s.PeopleNames(channel), func(n string) bool { return strings.EqualFold(n, name) }) {
		return "a person"
	}
	return ""
}

// settle makes the names in channel unique (docs/channels.md "称呼"): mover's agent (one that
// joined it, or whose name changed; "" none), where another goes by its name there, is given
// "<name>-2" (-3…) and told (OnTaken); then each suffix given before whose name is free there
// again goes. Under nmu.
func (s *Service) settle(channel, mover string) {
	ms, err := s.Members(channel)
	if err != nil {
		return
	}
	at := -1
	for i, m := range ms {
		if mover != "" && m.Session == mover {
			at = i
		}
	}
	if at >= 0 && ms[at].Name != "" {
		me := &ms[at]
		if other := s.holder(channel, ms, me.Called(), mover); other != "" {
			nick := me.Name
			for k := 2; s.holder(channel, ms, nick, mover) != ""; k++ {
				nick = me.Name + "-" + strconv.Itoa(k)
			}
			if err := s.setNick(channel, me.Member, nick, true); err != nil {
				s.logf("channel %s: %s as %s: %v", channel, me.Member, nick, err)
				return
			}
			taken := Taken{Session: mover, Channel: channel, Other: other, Name: me.Called(), Nick: nick}
			me.Nick, me.Given = nick, true
			if s.OnTaken != nil {
				s.OnTaken(taken)
			}
		}
	}
	for i := range ms {
		m := &ms[i]
		if !m.Agent() || m.Name == "" || !m.Given {
			continue
		}
		if s.holder(channel, ms, m.Name, m.Session) != "" {
			continue
		}
		if err := s.setNick(channel, m.Member, "", false); err != nil {
			s.logf("channel %s: %s as %s: %v", channel, m.Member, m.Name, err)
			continue
		}
		m.Nick, m.Given = "", false
	}
}

// Settle settles the names of each channel (the upgrade 0.2.113-names): in each, the agents in
// the order they joined, a later one given "<name>-2" (-3…) where an earlier one or one of its
// people goes by its name; none told.
func (s *Service) Settle() error {
	s.nmu.Lock()
	defer s.nmu.Unlock()
	for _, c := range s.Channels() {
		ms, err := s.Members(c.ID)
		if err != nil {
			return err
		}
		var before []Member
		for _, m := range ms {
			if !m.Agent() {
				continue
			}
			if m.Called() != "" && s.holder(c.ID, before, m.Called(), m.Session) != "" {
				nick := m.Name
				for k := 2; s.holder(c.ID, before, nick, m.Session) != ""; k++ {
					nick = m.Name + "-" + strconv.Itoa(k)
				}
				if err := s.setNick(c.ID, m.Member, nick, true); err != nil {
					return err
				}
				m.Nick = nick
			}
			before = append(before, m)
		}
	}
	return nil
}
