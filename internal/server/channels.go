package server

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agentcolor"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/namepool"
	"github.com/kumoSleeping/iridium/internal/ownership"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/relay"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// Channels (docs/channels.md, docs/route.md): who is in one, and where a message said there
// goes. A session is no channel: it is in channels as a member (subscriptions: it sees what is
// said and speaks with ir). A message is said in the channel and given only to the agents the
// rules wake (package deliver): each gets the words under their number and what the channel said
// since it last read it (internal/relay: strategy plans it, assemble writes it, and what was
// given is kept: store.Injection). Here: the server's side of it (rows, members, faces, routes).

// homeOf is the channel session id's agent was started for, when that is the one channel it is
// in: where what it writes in a turn it began itself is written when no call is open for it (a
// wake-up it set itself, a task's end told late; route.Router.Home). "" for any other.
func (s *Server) homeOf(id string) string {
	if s.own == nil {
		return ""
	}
	in := s.ch.Of(id)
	if len(in) != 1 {
		return ""
	}
	node, bare, ok := ownership.SplitChannel(s.own.HomeOf(id))
	if ok && node == s.self && bare == in[0] {
		return bare
	}
	return ""
}

func (s *Server) channelRoutes(mux *http.ServeMux) {
	s.scriptRoutes(mux)
	mux.HandleFunc("GET /v1/internal/agents/managed", s.masked(s.managedAgents))
	mux.HandleFunc("POST /v1/internal/agents/archive", s.archiveAgents)
	mux.HandleFunc("POST /v1/internal/channels/archive", s.admin(s.archiveChannels))
	mux.HandleFunc("GET /v1/internal/channels/{id}/members", s.membersGet)
	mux.HandleFunc("GET /v1/internal/channels/{id}/viewers", s.linkViewers)
	// A guest acting in the channel as a member: its agents (guestcan.go).
	mux.HandleFunc("POST /v1/internal/channels/{id}/members", s.nonGuestOr(s.guestHereOr(s.launching), s.memberAdd))
	mux.HandleFunc("PATCH /v1/internal/channels/{id}/members/{member...}", s.nonGuestOr(s.guestHereOr(s.itself("member")), s.memberPatch))
	mux.HandleFunc("DELETE /v1/internal/channels/{id}/members/{member...}", s.nonGuestOr(s.guestHereOr(s.itself("member")), s.memberRemove))
	mux.HandleFunc("POST /v1/internal/channels/{id}/archived/{member...}", s.nonGuestOr(s.guestHere, s.memberRestore))
	mux.HandleFunc("PUT /v1/internal/channels/{id}/people", s.nonGuestOr(s.linkNonGuest, s.peoplePut))
	mux.HandleFunc("PUT /v1/internal/channels/{id}/people/{person...}", s.nonGuestOr(s.linkNonGuest, s.personPut))
	mux.HandleFunc("DELETE /v1/internal/channels/{id}/people/{person...}", s.nonGuestOr(s.linkNonGuest, s.personPut))
	mux.HandleFunc("GET /v1/internal/channels/{id}/avatar", s.avatarGet)
	mux.HandleFunc("PUT /v1/internal/channels/{id}/avatar", s.nonGuestOr(s.guestHere, s.avatarPut))
	mux.HandleFunc("DELETE /v1/internal/channels/{id}/avatar", s.nonGuestOr(s.guestHere, s.avatarPut))
	mux.HandleFunc("GET /v1/internal/channels/{id}/reads", s.readsGet)
	mux.HandleFunc("GET /v1/internal/channels/{id}/timeline", s.timelineGet)
	mux.HandleFunc("GET /v1/internal/channels/{id}/work", s.channelWorkGet)
	mux.HandleFunc("POST /v1/internal/channels/{id}/read", s.readPost)
	mux.HandleFunc("PUT /v1/internal/channels/{id}/marks/{seq}", s.markSet)
	mux.HandleFunc("DELETE /v1/internal/channels/{id}/marks/{seq}", s.markSet)
	mux.HandleFunc("POST /v1/internal/reads", s.readsPost)
	mux.HandleFunc("GET /v1/internal/unread", s.unreadGet)
	mux.HandleFunc("POST /v1/internal/channels/{id}/continue", s.goOn)
	mux.HandleFunc("GET /v1/internal/ats", s.atsGet)
	mux.HandleFunc("GET /v1/internal/side", s.sideGet)
	mux.HandleFunc("GET /v1/internal/agents/{agent}/choices", s.nonGuestOr(s.readsAgentChoices, s.agentChoices))
	mux.HandleFunc("GET /v1/internal/agents/{agent}/avatar", s.nonGuestOr(s.readsChoices, s.agentModelFace))
	agentAvatarPath := func(r *http.Request) string {
		return "/v1/internal/agents/" + url.PathEscape(r.PathValue("agent")) + "/avatar"
	}
	mux.HandleFunc("PUT /v1/internal/agents/{agent}/avatar", s.nodeGuard(agentAvatarPath, nil, s.canAdmin, s.agentModelFacePut))
	mux.HandleFunc("DELETE /v1/internal/agents/{agent}/avatar", s.nodeGuard(agentAvatarPath, nil, s.canAdmin, s.agentModelFacePut))
	mux.HandleFunc("GET /v1/internal/sessions/{id}/injections", s.steers(s.injections))
	s.profileRoutes(mux)
	s.packRoutes(mux)
}

// plainWakeFrom are the senders whose every message wakes an agent (on: its wake-ups), as its
// plain message one names them: of no words in particular, with no text of its own (the page's
// scripts.ts fromOf).
func plainWakeFrom(on []api.Trigger) []string {
	for _, tr := range on {
		if tr.Message != nil && len(tr.Message.Words) == 0 && tr.Text == "" && len(tr.Message.From) > 0 {
			return slices.Clone(tr.Message.From)
		}
	}
	return nil
}

// channelOf is what the list of sessions marks id with: a channel's agents, and the channels a
// session is in. Each agent's kind (ChannelAgent.Agent) the list fills in, which knows it
// (markChannels).
func (s *Server) channelOf(id string) (agents []api.ChannelAgent, in []string) {
	if _, is := s.ch.Channel(id); is {
		ms, _ := s.ch.Named(id)
		for _, m := range ms {
			if m.Agent() {
				a := api.ChannelAgent{Session: m.Session, Nick: m.Shown(), WakeFrom: plainWakeFrom(m.On())}
				// One another Iridium runs (no row in the list): its lamp and face as it last said.
				if st, _ := s.far.FarLast(m.Session); st != nil {
					a.ShowSession(st.Session, id)
					a.Avatar = sessionFaceURL(st)
				}
				agents = append(agents, a)
			}
		}
	}
	in = s.ch.Of(id)
	// Started for a channel and not in it yet (addAgent, launch: its process starts, and the
	// list is told, before it joins): listed as in it already, or it is drawn as a session of
	// its own for that moment, a row that comes and goes (kumo, 2026-12-04).
	if ch, ok := s.joining.Load(id); ok && !slices.Contains(in, ch.(string)) {
		in = append(slices.Clone(in), ch.(string))
	}
	return agents, in
}

// membersChanged tells the pages a channel's members changed: the list of sessions again, and
// the state "channels" (a number that only goes up; a page reads the members again).
func (s *Server) membersChanged(refresh ...string) {
	s.hub.Set("channels", s.channelsSeq.Add(1))
	if len(refresh) > 0 {
		s.m.Refresh(refresh)
	} else {
		s.m.PublishList()
	}
}

// errNotMember: the caller sees the channel but is not one of its people.
var errNotMember = &access.Denied{What: "speaking in this channel", Need: access.NeedMember, Rule: "it can be read, not spoken in"}

// notInChannel refuses an agent's ir that would speak or act in channel ch, which its session is
// no member of: how it joins, where it may (joinsAny), else that a person of the channel adds it.
func (s *Server) notInChannel(c caller, ch string) error {
	d := &access.Denied{What: "acting in channel " + ch, Need: access.NeedMember,
		Rule: "your session is no member of it (ir api internal/self lists yours); a person of the channel adds it"}
	if s.joinsAny(c, ch) {
		d.Rule = fmt.Sprintf("your session is no member of it (ir api internal/self lists yours); join it first: ir api POST internal/channels/%s/members session=%s", ch, cmp.Or(c.session, c.Session))
	}
	return d
}

// joinsAny: c is an agent's ir whose turn is a non-guest's at ch (nonGuestAt: the host's, a login
// of this node not a guest, or another Iridium's in a channel its link shares; what an agent's ir
// may is its turn's, origin.go), and ch a channel it sees. Such an agent joins it by itself, brings
// others in, renames and archives it without being in it (kumo, 2026-12-06); it speaks there only
// once in (inChannel). A guest's agent, an app's, or outside what a link shares: only where it is
// a member.
func (s *Server) joinsAny(c caller, ch string) bool {
	if cmp.Or(c.session, c.Session) == "" || c.script != "" || s.ch == nil || !s.nonGuestAt(c, ch) {
		return false
	}
	if _, is := s.ch.Channel(ch); !is {
		return false
	}
	st, err := s.ss.State(ch)
	return err == nil && s.seenBy(c, st.Session)
}

// managesChannel checks that c may manage channel ch (join it, bring an agent in, rename,
// archive): one that acts there (inChannel), or an agent that joins any channel it sees
// (joinsAny).
func (s *Server) managesChannel(c caller, ch string) error {
	err := s.inChannel(c, ch)
	if err != nil && s.joinsAny(c, ch) {
		return nil
	}
	return err
}

// inChannel checks that c may act in channel ch (docs/channels.md "人"): the host logged in as a
// person always, as no one never (errLoginNeeded); an
// agent's ir only where its session is a member (agent:<session>), whoever it acts for; else
// the caller's login, as the channel's people name it. Whoever is not may still read.
func (s *Server) inChannel(c caller, ch string) error {
	me := cmp.Or(c.session, c.Session)
	// A session is no channel: who may use it acts on it (using, its callers'), an agent on its
	// own and on one it shares a channel with.
	if _, is := s.ch.Channel(ch); !is {
		if me != "" && me != ch && !s.peers(me, ch) {
			return errNotMember
		}
		return nil
	}
	switch {
	case s.isLinkCaller(c):
		// Another Iridium's people and agents: in a channel shared with it (linkremote.go).
		if s.entersHere(c, ch) {
			return nil
		}
		return errNotMember
	case c.script != "":
		// A channel's script acts in its channel ("<channel>/<name>").
		if strings.HasPrefix(c.script, ch+"/") {
			return nil
		}
		return errNotMember
	case me != "":
		// An agent's ir: where its session is a member, whoever its turn acts for.
		if s.ch.In(ch, me) {
			return nil
		}
		return s.notInChannel(c, ch)
	case c.bare():
		// This machine's own way in, as no one (docs/node.md "本机"): reads, speaks nowhere.
		return errLoginNeeded
	case c.Host():
		return nil
	case c.Bot:
		if s.named(c, ch) && s.botOwnerAllowsChannel(c, ch, func() (int64, bool) { return s.guildOf(ch) }) {
			return nil
		}
		return errNotMember
	case s.has(ch, c.App, c.Login):
		return nil
	case c.Web() && !c.byAgent() && !s.hasAll(c) && s.entersHere(c, ch):
		// One given the channel's folder group is one of its people, whoever they name
		// (kumo, 2026-12-02: worked out, not written in).
		return nil
	}
	return errNotMember
}

// mayAnswer: c may answer session id's asks (docs/channels.md "提问"): it may use the session,
// or it sees one of the channels the session's agent is a member of and may act there.
func (s *Server) mayAnswer(c caller, id string) error {
	_, err := s.using(c, id)
	if err != nil && s.answersIn(c, id) {
		return nil
	}
	return err
}

// answersIn: c, a person or an app, sees one of the channels session id's agent is a member of,
// and is one of those who act there.
func (s *Server) answersIn(c caller, id string) bool {
	if c.byAgent() {
		return false // people and apps answer; an agent, only where it may use the session
	}
	if !s.nonGuestAt(c, id) {
		// The asks of its own turns alone, in a channel it enters (mayAnswerAsGuest).
		st, err := s.ss.State(id)
		if err != nil || !slices.ContainsFunc(st.Asks, func(a api.Ask) bool {
			o, ok := s.askOriginOf(id, a.RequestID)
			return ok && s.ownTurn(o, c)
		}) {
			return false
		}
		return slices.ContainsFunc(s.ch.Of(id), func(ch string) bool { return s.entersHere(c, ch) })
	}
	for _, ch := range s.ch.Of(id) {
		st, err := s.ss.State(ch)
		if err == nil && s.seenBy(c, st.Session) && s.inChannel(c, ch) == nil {
			return true
		}
	}
	return false
}

// seeingChannel is the channel ch names (its id, the start of it, or self: the caller's own) if
// c sees it.
func (s *Server) seeingChannel(c caller, ch string) (string, *api.SessionState, error) {
	ch, err := s.sessionArg(context.Background(), c, ch)
	if err != nil {
		return "", nil, err
	}
	st, err := s.saidState(ch)
	if err != nil {
		return "", nil, err
	}
	if !s.seenBy(c, st.Session) {
		return "", nil, errNoSession
	}
	return ch, st, nil
}

// membersOf are channel ch's members as the API gives them.
func (s *Server) membersOf(c caller, ch string) (api.ChannelMembers, error) {
	ms, err := s.ch.Named(ch)
	if err != nil {
		return api.ChannelMembers{}, err
	}
	var snap *ownership.Snapshot
	var vis store.Visibility
	if s.own != nil {
		var err error
		if snap, err = s.own.Snapshot(); err != nil {
			s.logf("ownership: snapshot for members of %s: %v", ch, err)
		}
		if s.st != nil {
			if vis, err = s.st.Visibility(); err != nil {
				s.logf("ownership: visibility for members of %s: %v", ch, err)
			}
		}
	}
	out := api.ChannelMembers{Limited: s.isLinkCaller(c) && !s.nonGuestAt(c, ch), Channel: ch, Members: []api.ChannelMember{}, Joined: s.inChannel(c, ch) == nil, Me: s.memberOf(c)}
	for _, m := range ms {
		am := api.ChannelMember{Member: m.Member, Session: m.Session, Nick: m.Called(), Seen: m.Seen}
		if m.Agent() {
			am.AgentName = m.Name
			am.Color = s.agentColor(m.Session, nil)
			am.On, am.Approvers, am.Shown = m.On(), m.Approvers(), m.Shown()
			if st, ok := s.knownState(m.Session); ok {
				am.Agent, am.Status, am.Cwd, am.Computer, am.Node = st.Agent, st.Status, st.Cwd, st.Computer, st.Node
				s.keepChoices(st)
				am.Name = s.sessionName(st)
				am.Avatar = sessionFaceURL(st)
				am.Model, am.Effort = satori.ModelID(*st), cmp.Or(st.Effort, st.EffortNow)
			} else if s.far != nil {
				if app := s.far.Far(m.Session); app != "" {
					am.Node = app
					if r, ok := s.farOf(m.Session); ok && r.Kind != "" {
						am.Agent = r.Kind
					}
				}
			}
			am.Ownership = s.ownershipViewWith(snap, vis, c, ch, m.Session)
		}
		out.Members = append(out.Members, am)
	}
	out.Archived = s.archivedOf(ch)
	if out.Apps, out.Logins, out.Bots, err = s.peopleOf(ch); err != nil {
		return api.ChannelMembers{}, err
	}
	if !c.byAgent() && s.nonGuestAt(c, ch) {
		for i, login := range out.Logins {
			out.Logins[i].CannotApprove = !s.eligibleApprover(login.Member)
		}
	}
	return out, nil
}

// botIn reports whether who, a Bot's ID (of this node or a linked one), is named among ch's people:
// a Bot is in by name alone, never by Everyone ("*").
func (s *Server) botIn(ch, who string) bool {
	return s.ch != nil && slices.Contains(s.ch.People(ch), who)
}

// botJoinedChannels returns caller-visible channels Bot id is in.
func (s *Server) botJoinedChannels(c caller, id string) []api.BotChannel {
	if s.ch == nil {
		return nil
	}
	var out []api.BotChannel
	for _, ch := range s.ch.Channels() {
		if !s.botIn(ch.ID, s.personID(id)) {
			continue
		}
		if st, err := s.ss.State(ch.ID); err == nil && s.seenBy(c, st.Session) {
			var avatar string
			if _, v, ok := s.channelFace(ch.ID); ok {
				avatar = "/v1/internal/channels/" + ch.ID + "/avatar?of=channel&v=" + v
			}
			out = append(out, api.BotChannel{ID: ch.ID, Name: s.channelName(ch.ID), Avatar: avatar})
		}
	}
	return out
}

// linkGroupOf reports whether app's Link default row (<app>/*) allows folder group g (0: none),
// and returns loginHas telling whether an individual login of app has group g (its own row
// overrides the default; host/unknown placeholders do not fall back to the default).
func (s *Server) linkGroupOf(app string, g int64) (defaultHas bool, loginHas func(string) bool) {
	loginHas = func(string) bool { return false }
	if g == 0 {
		return false, loginHas
	}
	l, ok := s.linkOfWhose(app)
	if !ok || !l.Shares(g) {
		return false, loginHas
	}
	m, err := s.st.AccessList("link:" + l.ID)
	if err != nil {
		return false, loginHas
	}
	defaultHas = m.Users[ident.People(app)].Allows(g)
	loginHas = func(login string) bool {
		if row, hasOwn := m.Users[s.loginID(app, login)]; hasOwn {
			return row.Allows(g)
		}
		return login != gate.HostID && login != unknownOrigin && defaultHas
	}
	return defaultHas, loginHas
}

// amongPeople tells which logins of app are among channel ch's people: one rule for the page's
// members (peopleOf) and Satori's guild.member.list of a channel (satoriBackend.LoginsIn). link:
// app is another Iridium's; loginHas: linkGroupOf for the channel's group.
func (s *Server) amongPeople(ch, app string, link bool, loginHas func(string) bool) func(login string) bool {
	return func(login string) bool {
		if ident.IsBotLogin(login) {
			return s.botIn(ch, s.loginID(app, login))
		}
		// A Link app's logins are also the agent kinds it is offered and its agents' sessions, no
		// people: an agent in the channel is a member of its own.
		if link && (strings.HasPrefix(login, ident.AgentPrefix) || strings.HasPrefix(login, "script:") || api.Agent(login).Known()) {
			return false
		}
		return s.has(ch, app, login) || link && loginHas(login)
	}
}

// peopleOf are the apps, logins and Bots among channel ch's people (api.ChannelMembers' Apps,
// Logins, Bots), named and faced as the apps' list has them (publicApps): an app with a login of
// the people, or all of whose logins are; no computer. A linked Iridium's Bots appear in Bots, not
// Logins.
func (s *Server) peopleOf(ch string) ([]api.ChannelApp, []api.ChannelLogin, []api.ChannelBot, error) {
	apps, logins, bots := []api.ChannelApp{}, []api.ChannelLogin{}, []api.ChannelBot{}
	all, err := s.appList(false)
	if err != nil {
		return nil, nil, nil, err
	}
	all = publicApps(all)
	g, _ := s.guildOf(ch)
	seenBot := map[string]bool{}
	for _, a := range all.Apps {
		if a.Host || a.Computer != nil || a.Type == api.TypeComputer {
			continue
		}
		isBot, link := a.Type == api.TypeBot, a.Type == linkAppType
		var defaultHas bool
		var loginHas func(string) bool
		if link {
			defaultHas, loginHas = s.linkGroupOf(a.ID, g)
		}
		among := s.amongPeople(ch, a.ID, link, loginHas)
		whole, n := !isBot && (s.has(ch, a.ID, "") || defaultHas), len(logins)
		for _, l := range all.Logins {
			if l.App != a.ID || !among(l.ID) {
				continue
			}
			member := s.loginID(a.ID, l.ID)
			switch {
			case link && ident.IsBotLogin(l.ID):
				seenBot[member] = true
				bots = append(bots, api.ChannelBot{
					App: a.ID, ID: l.ID, Name: l.Name, Avatar: l.Avatar,
					Member: member, Node: a.ID, Online: a.Online, CreatedAt: l.CreatedAt,
				})
				continue
			case isBot:
				seenBot[member] = true
				bots = append(bots, api.ChannelBot{
					App: a.ID, ID: l.ID, Name: l.Name, Avatar: l.Avatar,
					Member: member, Online: a.Online, CreatedAt: a.CreatedAt,
				})
			}
			logins = append(logins, api.ChannelLogin{App: a.ID, ID: l.ID, Name: l.Name, Avatar: l.Avatar, Member: member})
		}
		if a.Type == linkAppType {
			for _, p := range s.ch.People(ch) {
				if seenBot[p] {
					continue
				}
				if node, login, ok := ident.BotLogin(p); ok && node == a.ID {
					seenBot[p] = true
					bots = append(bots, api.ChannelBot{
						App: a.ID, ID: login, Name: strings.TrimPrefix(login, ident.BotPrefix),
						Member: p, Node: a.ID, Online: a.Online,
					})
				}
			}
		}
		if whole || len(logins) > n {
			apps = append(apps, api.ChannelApp{ID: a.ID, Name: a.Name, Type: a.Type, Avatar: a.Avatar, Web: a.Web, Member: s.appMember(a.ID), Whole: whole})
		}
	}
	slices.SortFunc(bots, func(a, b api.ChannelBot) int {
		if a.CreatedAt != b.CreatedAt {
			return cmp.Compare(b.CreatedAt, a.CreatedAt)
		}
		return cmp.Compare(a.Member, b.Member)
	})
	return apps, logins, bots, nil
}

func (s *Server) membersGet(w http.ResponseWriter, r *http.Request) {
	// Another Iridium's channel: done there (linknode.go).
	if s.nodeMembers(w, r) {
		return
	}
	c := callerOf(r)
	ch, _, err := s.seeingChannel(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	out, err := s.membersOf(c, ch)
	if err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, out)
}

// memberFault answers with a membership's error.

// The entry node may have expanded both card pictures after checking the
// original invitation. Apply the same limits as a linked hand with text.
func readMember(w http.ResponseWriter, r *http.Request, linked bool, req *api.NewMember) bool {
	if !linked {
		return readJSON(w, r, req)
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, satori.MaxCardBody))
	if err == nil {
		if !decodeJSON(w, bytes.NewReader(body), req) {
			return false
		}
		if len(body)-satori.PortraitBytes(req.Avatar, req.TemplateAvatar) <= satori.MaxBody {
			return true
		}
		err = &http.MaxBytesError{Limit: satori.MaxBody}
	}
	refuse(w, fault.BadRequest, "bad request body: "+err.Error())
	return false
}

// memberAdd puts an agent in the channel: a session there is (Session), or a new one started
// for it. Whoever may use that session, or start that agent there, may add it: a person of the
// channel, an agent that is a member of it, or one that joins any it sees (joinsAny): itself,
// as one joins a group (kumo, 2026-12-06), or another.
func (s *Server) memberAdd(w http.ResponseWriter, r *http.Request) {
	if s.nodeMembers(w, r) {
		return
	}
	c := callerOf(r)
	ch, st, err := s.seeingChannel(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	if err := s.managesChannel(c, ch); err != nil {
		s.error(w, r, err)
		return
	}
	var req api.NewMember
	linked := s.isLinkCaller(c)
	if !readMember(w, r, linked, &req) {
		return
	}
	namedNode := req.Session != "" && (req.Node != "" || strings.Contains(req.Session, "/"))
	if err := s.memberNode(&req); err != nil {
		s.error(w, r, err)
		return
	}
	// A guest acting in the channel (guestcan.go), or an app's agent into the channel it works
	// for (launchIn): a new agent of this node, in the channel's folder. Another Iridium's agent
	// puts itself in, as an agent here does (joinsItself).
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if linked && namedNode {
		if err := s.linkNamedSession(ctx, c, ch, &req); err != nil {
			s.error(w, r, err)
			return
		}
	}
	itself := false
	if !s.nonGuest(c) {
		if a, ok := s.joinsItself(c, ch, req); ok {
			c, itself = a, true
		} else if s.nonGuestAt(c, ch) {
			// Another Iridium's person in a channel its link shares: one not a guest here (rule
			// one, kumo #760, #823: what it sees it may use).
		} else if !s.guestActs(c, ch) && !s.launchIn(c, ch) {
			s.error(w, r, errGuest)
			return
		} else if err := s.guestMember(c, ch, req); err != nil {
			s.error(w, r, err)
			return
		}
	}
	if err := s.prepareAgent(ctx, c, ch, &req); err != nil {
		s.error(w, r, err)
		return
	}
	id, seq, err := s.inviteAgent(ctx, c, ch, st, req)
	if err != nil {
		if itself {
			s.farLeft(ctx, req.Session) // in no channel here: that Iridium's own again
		}
		s.error(w, r, err)
		return
	}
	if seq >= 0 {
		shown := s.ch.ShownIn(ch, id)
		switch {
		case strings.TrimSpace(req.Text) != "":
			// Invited with words (an agent bringing one in to work with: kumo, 2026-11-16): said
			// by the one inviting, calling it (a person), handing them to it (an agent), as any
			// message there is.
			text := s.callWords(ch, id) + " " + req.Text
			if c.session != "" {
				text = s.handWords(ch, id, req.Text)
			}
			if _, err := s.sendAs(ctx, c, s.fromOf(c, ""), ch, api.Send{Text: text}); err != nil {
				// It is in all the same; the words were not said (409 behind: read, then say them).
				s.logf("server: channel %s: the words for @%s: %v", ch, shown, err)
				s.membersChanged()
				s.error(w, r, err)
				return
			}
		case seq > 0 && req.Greet:
			s.greet(c, ch, id, seq)
		}
	}
	out, err := s.membersOf(c, ch)
	if err != nil {
		s.error(w, r, err)
		return
	}
	s.membersChanged()
	reply(w, http.StatusOK, out)
}

// inviteAgent puts an agent in channel ch as addAgent does, and says so there: a line of Iridium's,
// who brought it in (the join event; the page draws "kumo 邀请 X 加入"). seq: that line's
// number; -1, it is not to be found among the members.
func (s *Server) inviteAgent(ctx context.Context, c caller, ch string, st *api.SessionState, req api.NewMember) (id string, seq int64, err error) {
	id, err = s.addPreparedAgent(ctx, c, ch, st, req)
	if err != nil {
		return "", 0, err
	}
	m, ok := s.memberRow(ch, s.agentID(id))
	if !ok {
		return id, -1, nil
	}
	shown := s.ch.ShownIn(ch, id)
	return id, s.tellMembers(c, ch, fmt.Sprintf("@%s 加入了频道", shown), channel.Event{Type: "join", Member: m.Member, Nick: shown, Name: s.agentName(id)}), nil
}

// Check the whole hand before writing a channel or message. An automatic draw on
// an earlier card should also avoid colours deliberately chosen on later cards.
func (s *Server) validateHand(ch string, cards []api.NewMember) error {
	var used map[api.Color]bool
	for _, a := range cards {
		if err := namepool.Validate(a.Nick); err != nil {
			return fmt.Errorf("%w: %w", session.ErrBadRequest, err)
		}
		if a.Color == "" || a.Session != "" {
			continue
		}
		if used == nil {
			if ch != "" {
				used = s.usedChannelAgentColors(ch)
			} else {
				used = make(map[api.Color]bool)
			}
		}
		color, err := agentcolor.CheckChoice(a.Color, used)
		if err != nil {
			return err
		}
		used[color] = true
	}
	if err := s.validateHandNames(ch, cards); err != nil {
		return err
	}
	for i := range cards {
		if cards[i].Color == "" {
			cards[i].HandColors = used
		}
	}
	return nil
}

// addAgent puts an agent in channel ch (st: the channel's state) as c: session req.Session,
// which c may use, else a new session of req.Agent, started in req.Cwd (a place, <computer>@<node>:<path>; none:
// the channel's folder, or this node's scratch folder where that is at a computer) as any session
// is: listed in its folder; at another node (req.Node, memberNode), its session made there.
// Where it was started and by whom is kept (Spawned). The session it is.
func (s *Server) addAgent(ctx context.Context, c caller, ch string, st *api.SessionState, req api.NewMember) (string, error) {
	if err := s.prepareAgent(ctx, c, ch, &req); err != nil {
		return "", err
	}
	return s.addPreparedAgent(ctx, c, ch, st, req)
}

// addPreparedAgent is also called after message.create validated the whole hand.
func (s *Server) addPreparedAgent(ctx context.Context, c caller, ch string, st *api.SessionState, req api.NewMember) (string, error) {
	if err := namepool.Validate(req.Nick); err != nil {
		return "", err
	}
	// A session is no channel: no agent joins one.
	if _, is := s.ch.Channel(ch); !is {
		return "", fmt.Errorf("%w: %s is a session, not a channel: an agent joins a channel", session.ErrBadRequest, ch)
	}
	if !req.FromArchive {
		if err := s.validateWake(ch, req.On, nil); err != nil {
			return "", err
		}
	}
	id := req.Session
	var started, restored, attachedFar bool
	if id != "" {
		if _, far := s.farOf(id); far || req.App != "" {
			defer s.ownArchMu.lock(id)()
		}
		if req.App != "" {
			var err error
			id, attachedFar, err = s.farAttach(ctx, c, req.App, id, ch)
			if err != nil {
				return "", err
			}
		}
		rollbackFar := func() {
			if attachedFar {
				s.farLeft(ctx, id)
			}
		}
		full, err := s.sessionArg(ctx, c, id)
		if err != nil {
			rollbackFar()
			return "", err
		}
		id = full
		agent, err := s.usesAgent(c, ch, id)
		if err != nil {
			rollbackFar()
			return "", err
		}
		if s.ch.In(ch, id) {
			rollbackFar()
			return "", channel.ErrMember
		}
		if _, is := s.ch.Channel(id); is {
			rollbackFar()
			return "", fmt.Errorf("%w: %s is a channel, not an agent's session", session.ErrBadRequest, id)
		}
		_, far := s.farOf(id)
		inArchived := far && s.st.Kept(archivedKey(ch, s.agentID(id))) != ""
		if agent.Archived || inArchived {
			var err error
			if app := s.far.Far(id); app != "" {
				if inArchived && req.App == "" && s.own != nil && s.peerOwnership(app) {
					if err := s.own.SyncPeerNow(ctx, app, id); err != nil {
						s.logf("ownership: sync recoverable before restore %s/%s: %v", app, id, err)
					}
				}
				err = s.far.Remote(app).ArchiveIn(ctx, id, ch, false)
			} else {
				err = s.ss.Archive(ctx, id, false)
			}
			if err != nil {
				rollbackFar()
				return "", err
			}
			restored = true
		}
	} else {
		ns := api.NewSession{Agent: req.Agent, Cwd: cmp.Or(req.Cwd, st.Cwd), Computer: st.Computer, Model: req.Model, Mode: req.Mode,
			Effort: req.Effort, Preset: req.Preset, Attach: req.Attach, Template: req.Template, Appearance: req.Appearance,
			UsedTemplate: req.UsedTemplate, UsedTemplateNode: req.UsedTemplateNode, UsedAppearance: req.UsedAppearance, UsedAppearanceNode: req.UsedAppearanceNode,
			RoleLabel: req.RoleLabel, TemplateAvatar: req.TemplateAvatar, Nick: req.Nick, Persona: req.Persona, Avatar: req.Avatar,
			Color: req.Color, PreviewNick: req.PreviewNick, PreviewColor: req.PreviewColor, ForChannel: true}
		switch {
		case req.Cwd != "":
			ns.Computer = "" // as written: its prefix, or the caller's own place (where)
		case st.Computer != "":
			// The channel's folder is at a computer, and an agent runs on this node's own (kumo,
			// 2026-12-04): its scratch folder here (where; kumo, 2026-12-03).
			ns.Computer, ns.Cwd = "", ""
		default: // the channel's folder, here
			ns.Computer = gate.HostID
		}
		ns.JoinTo = ch
		defer s.agentColors.Lock(ch)()
		ns.UsedNicks = s.channelNicks(ch)
		if req.Nick != "" {
			for _, nick := range ns.UsedNicks {
				if strings.EqualFold(nick, req.Nick) {
					return "", fmt.Errorf("%q: %w", req.Nick, namepool.ErrNickTaken)
				}
			}
		} else {
			ns.UsedNicks = append(ns.UsedNicks, req.HandNames...)
		}
		ns.UsedColors = s.usedChannelAgentColors(ch)
		maps.Copy(ns.UsedColors, req.HandColors)
		if ns.Color != "" {
			if _, err := agentcolor.CheckChoice(ns.Color, ns.UsedColors); err != nil {
				return "", err
			}
		}
		var err error
		if req.Agent == agents.Link {
			// Another Iridium's agent: its session made there, none here (docs/link.md "会话接口").
			// A face's file is read here, in the channel's folder.
			id, err = s.farMember(ctx, c, ch, req, ns, place.Place{App: cmp.Or(st.Computer, gate.HostID), Path: st.Cwd})
		} else {
			if req.Cwd == "" && st.Computer == "" {
				ns.Workspace = st.Workspace
			}
			id, err = s.create(ctx, c, ns)
		}
		if err != nil {
			return "", err
		}
		started = true
		defer s.joining.Delete(id)
		s.keepSpawned(id, api.Spawned{By: c.session, Channel: ch})
	}
	// req.Nick: a new agent's own name; a session there was, its name in this channel
	// (docs/channels.md "称呼").
	nick := req.Nick
	_, far := s.farOf(id)
	if started {
		// A new agent already received its name where it runs.
		nick = ""
	}
	if req.On == nil && !req.FromArchive {
		req.On = s.makerOn(c, id)
	}
	s.ownCron(c, req.On, nil)
	var inTx func(*sql.Tx) error
	if started && !far {
		createdBy := ""
		if c.session != "" {
			createdBy = s.agentID(c.session)
		}
		home := s.ownFullChannel(ch)
		inTx = func(tx *sql.Tx) error {
			return s.st.InsertNewOwnershipTx(tx, id, home, createdBy)
		}
	}
	m, err := s.ch.JoinWith(ch, id, req.On, nick, req.FromArchive, inTx)
	if err != nil {
		if started {
			// Not in the channel after all: not started for it either.
			if err := s.st.Keep(spawnedKey(id), ""); err != nil {
				s.logf("server: forgetting where %s was started: %v", id, err)
			}
		}
		// A new remote agent is released. A restored one returns to the archive.
		if restored || started && !far {
			if rollback := s.ss.Archive(ctx, id, true); rollback != nil {
				s.logf("server: archiving %s after failed join: %v", id, rollback)
			}
		}
		if far && (started || restored || attachedFar) {
			s.farLeft(ctx, id)
		}
		return "", err
	}
	s.logf("server: channel %s: %s joined as @%s (%s)", ch, id, s.ch.ShownIn(ch, id), m.Triggers)
	s.hub.Set(facesKey, s.facesNow())
	s.m.Refresh([]string{ch, id})
	s.sat.AgentJoined(ch, id)
	return id, nil
}

// cleared: session next goes on in session old's place (/clear). It is in the channels old was
// in, under old's nick and face; what old started for a channel, next started. Old, in the archive, is in none of them any more.
func (s *Server) cleared(old, next string) {
	// Running node R: copy held: entries before Moved fires OnAgentMoved/OnCleared so
	// peers can immediately attach next. Offline peers resolve session_before (#3819).
	if old != "" && next != "" && old != next && (s.far == nil || s.far.Far(next) == "") && s.st != nil {
		prefix := session.HeldPrefix(old)
		if rows, err := s.st.KeptUnder(prefix); err == nil {
			for k, v := range rows {
				holder := strings.TrimPrefix(k, prefix)
				if holder != "" && v != "" {
					_ = s.st.Keep(heldKey(next, holder), v)
				}
			}
		}
	}
	if err := s.ch.Moved(old, next); err != nil {
		s.logf("server: %s going on as %s: its channels: %v", old, next, err)
		return
	}
	if kept, err := s.st.KeptUnder(spawnedKey("")); err == nil {
		for key, v := range kept {
			var sp api.Spawned
			if json.Unmarshal([]byte(v), &sp) != nil || sp.By != old {
				continue
			}
			sp.By = next
			s.keepSpawned(strings.TrimPrefix(key, spawnedKey("")), sp)
		}
	}
	s.facesChanged()
	s.membersChanged()
}

// channelRows are the channels, each as the list of sessions has it: no agent, in its folder, last active when something was last said in it.
func (s *Server) channelRows(over map[string]store.Overlay) []api.Session {
	var out []api.Session
	for _, c := range s.ch.Channels() {
		out = append(out, s.rowOf(c, over))
	}
	return out
}

// channelRow is channel id as channelRows has it.
func (s *Server) channelRow(id string) (api.Session, bool) {
	c, ok := s.ch.Channel(id)
	if !ok {
		return api.Session{}, false
	}
	return s.rowOf(c, nil), true
}

func (s *Server) rowOf(c store.Channel, over map[string]store.Overlay) api.Session {
	row := api.Session{ID: c.ID, Cwd: c.Cwd, Computer: c.Machine, Title: c.Name, Status: api.StatusIdle, Channel: true,
		UpdatedAt: max(c.Created, s.st.ChannelTouched(c.ID))}
	// Its marks: the newest in Needs, the others' after (api.Session.NeedOf).
	for i, n := range c.Needs {
		x := api.ChannelNeed{Needs: n.Need, NeedsFor: n.For}
		if len(n.For) > 0 {
			x.NeedsNames = s.needNamesOf(c.ID, n.For)
		}
		if i == 0 {
			row.Needs, row.NeedsFor, row.NeedsNames = x.Needs, x.NeedsFor, x.NeedsNames
		} else {
			row.NeedsMore = append(row.NeedsMore, x)
		}
	}
	row.Grantable = s.grantable(c.ID) // the guest route's own test (guest.go)
	row.Voices = s.voicesOf(c)
	// Its last words under its name in the list, as a session's are (kumo, 2026-11-16: an
	// agent's reply there was not shown): who said them, what.
	if m, ok := s.ch.Latest(c.ID); ok {
		row.Last = s.lastSaid(m, over)
	}
	return row
}

// voicesOf are the people who made channel c or have spoken in it (api.Session.Voices).
func (s *Server) voicesOf(c store.Channel) []string {
	said, err := s.st.Voices(c.ID)
	if err != nil {
		s.logf("server: voices of %s: %v", c.ID, err)
	}
	var out []string
	for _, who := range append([]string{c.Creator}, said...) {
		if ident.IsPerson(who) && !slices.Contains(out, who) {
			out = append(out, who)
		}
	}
	return out
}

// lastSaid is message m as a row of the list shows it under its name: who said it, what.
func (s *Server) lastSaid(m channel.Message, over map[string]store.Overlay) *api.LastSaid {
	// Render forwards before clipping the preview, while their closing tags are still present.
	// Files are shown by kind ([图片], [文件]), never by path; links by their words.
	text := transcript.Line(satori.AtWords(satori.ForwardWords(m.Text), s.nameOfID))
	for _, f := range m.D.Files {
		word := "[文件]"
		if f.Kind == api.FileKindImage {
			word = "[图片]"
		}
		if !strings.Contains(text, word) {
			text = strings.TrimSpace(text + " " + word)
		}
	}
	if strings.TrimSpace(text) == "" && m.D.Wait != nil {
		text = m.D.Wait.Text
	}
	text = head(text, 200)
	if text == "" {
		return nil
	}
	last := &api.LastSaid{Role: "user", Text: text, From: m.Name, At: m.At, Writing: m.D.Writing}
	if id, agent := s.sessionOf(m.Author); agent {
		last.Role, last.From, last.Nick, last.Session, last.Color = "assistant", "", s.ch.Shown(id), id, s.agentColor(id, over)
	} else {
		last.FromTerminal = m.Author
	}
	return last
}

// channelLast are the last words session id is listed with, where they are not its record's
// (rec); a channel's row is made whole by channelRows. A session's row is its record's last
// words, unless they were taken back.
func (s *Server) channelLast(id string, rec *api.LastSaid) (*api.LastSaid, bool) {
	if _, is := s.ch.Channel(id); is {
		return nil, false
	}
	return s.recordLast(id, rec)
}

// channelListChanged: message m was added, promoted from KindWork, finalized, revised, or edited
// in its channel. Refresh the sidebar list when the message can affect the row's preview.
func (s *Server) channelListChanged(m channel.Message) {
	if m.Kind == channel.KindUser || m.Kind == channel.KindSaid {
		s.listSoon()
		s.unreadSoon(m.Channel) // a channel's end moved (unread.go)
	}
}

// channelAdded: message m was just written to its channel. Someone's words in a channel listed
// with them make the list again, shortly: m's writer may hold a session's lock.
func (s *Server) channelAdded(m channel.Message) {
	// A person replying clears the channel's "needs you" mark and any pending turn-mark nudge;
	// if the next turn stops unfinished, the agent marks the new blocker again.
	clearedNeed := false
	if m.Kind == channel.KindUser {
		s.relay.ClearChannelNudge(m.Channel)
		// A reply may still be setting the need. Check it inside AnswerNeed's lock.
		if _, ok := s.ch.Channel(m.Channel); ok {
			clearBy := ""
			if m.D.Choice > 0 {
				if src, ok := s.ch.Get(m.Channel, m.D.Choice); ok {
					clearBy = src.D.Session
				}
			}
			changed, err := s.ch.AnswerNeed(m.Channel, m.Author, clearBy)
			if err != nil {
				s.logf("channel %s: clear need: %v", m.Channel, err)
			} else if changed {
				clearedNeed = true
			}
		}
	}
	// Words in a channel dragged to its place: it holds that place no longer, it goes up by them
	// (kumo, 2026-12-06: a row dragged once stayed below the newer ones for good).
	if (m.Kind == channel.KindUser || m.Kind == channel.KindSaid) && s.st.Overlay(m.Channel).Order != 0 {
		if err := s.st.SetOrder(m.Channel, 0); err != nil {
			s.logf("channel %s: %v", m.Channel, err)
		}
	}
	if clearedNeed {
		go s.publishNeedNow()
		s.unreadSoon(m.Channel)
	} else {
		s.channelListChanged(m)
	}
	// A line of the channel's own: the subscriptions waiting for it (subscribe.go).
	if m.Kind == channel.KindEvent && eventKinds(m.D.Event) != nil {
		go s.eventHeard(m)
	}
}

// listNow publishes the session list immediately, cancelling any pending listSoon debounce timer.
func (s *Server) listNow() {
	s.listMu.Lock()
	if s.closed.Load() {
		s.listMu.Unlock()
		return
	}
	if s.listTimer != nil {
		s.listTimer.Stop()
		s.listTimer = nil
	}
	s.listNotifying = true
	s.listMu.Unlock()
	s.m.PublishListNow()
	s.listMu.Lock()
	s.listNotifying = false
	s.listMu.Unlock()
}

// publishNeedNow settles the freshly published list and immediately refreshes "side".
func (s *Server) publishNeedNow() {
	s.listNow()
	s.m.SettleList()
	s.sideNow()
}

// listSoon makes the list of sessions again in a moment, once for all asked for meanwhile.
func (s *Server) listSoon() {
	s.listMu.Lock()
	if s.closed.Load() || s.listTimer != nil {
		s.listMu.Unlock()
		return
	}
	s.listTimer = time.AfterFunc(listDelay, func() {
		s.listMu.Lock()
		s.listTimer = nil
		if s.closed.Load() {
			s.listMu.Unlock()
			return
		}
		s.listNotifying = true
		s.listMu.Unlock()
		s.m.PublishList()
		s.listMu.Lock()
		s.listNotifying = false
		s.listMu.Unlock()
	})
	s.listMu.Unlock()
}

// listPending reports channel/list changes scheduled by listSoon that PublishList has not taken yet.
func (s *Server) listPending() bool {
	s.listMu.Lock()
	defer s.listMu.Unlock()
	return s.listTimer != nil || s.listNotifying
}

// listDelay: how long listSoon gathers.
const listDelay = 200 * time.Millisecond

// needMemberNorm converts a channel_messages.author value into the member ID format used by
// side.go / memberOf (e.g. "host" -> "host/*", "<node>/<login>" unchanged).
func (s *Server) needMemberNorm(author string) string {
	if author == "" {
		return ""
	}
	if strings.Contains(author, "/") {
		return author
	}
	return s.appMember(author)
}

// needRecipients computes who should receive the amber "needs you" mark on channel ch:
// the turn initiator chain (or human caller) plus all people who spoke in ch after afterSeq.
func (s *Server) needRecipients(c caller, ch string, afterSeq int64) []string {
	seen := map[string]bool{}
	var out []string
	add := func(m string) {
		if m == "" || seen[m] || strings.HasSuffix(m, "/"+unknownOrigin) {
			return
		}
		if app, ok := strings.CutSuffix(m, "/*"); ok && s.isNodeApp(app) {
			return
		}
		if _, isAgent := s.sessionOf(m); isAgent || ident.KindOf(m) == ident.Agent || ident.KindOf(m) == ident.Script {
			return
		}
		seen[m] = true
		out = append(out, m)
	}
	addID := func(o gate.Identity) {
		if !s.isRealInitiator(o) {
			return
		}
		add(s.memberOf(caller{Identity: o}))
	}
	if me := cmp.Or(c.session, c.Session); me != "" {
		for _, o := range s.turnInitiators(me) {
			addID(o)
		}
		if c.linkFor != "" {
			add(s.needMemberNorm(c.linkFor))
		}
		if len(out) == 0 && !c.bare() {
			addID(c.Identity)
		}
		if len(out) == 0 && s.relay != nil {
			if lk := s.relay.Chain.Of(ch, me); lk.Origin != "" {
				add(s.needMemberNorm(lk.Origin))
			}
		}
	} else {
		if c.linkFor != "" {
			add(s.needMemberNorm(c.linkFor))
		}
		if !c.bare() {
			if m := s.memberOf(c); ident.KindOf(m) == ident.Agent {
				if f, ok := s.linkForOf(m); ok && f.ID != "" {
					add(s.needMemberNorm(f.ID))
				}
			} else {
				addID(c.Identity)
			}
		}
	}
	if speakers, err := s.st.ChannelUserSpeakersAfter(ch, afterSeq); err == nil {
		for _, a := range speakers {
			add(s.needMemberNorm(a))
		}
	}
	return out
}

// needNamesOf resolves human display names for member IDs in NeedFor.
func (s *Server) needNamesOf(ch string, members []string) []string {
	if len(members) == 0 {
		return nil
	}
	out := make([]string, 0, len(members))
	seen := map[string]bool{}
	for _, m := range members {
		name := ""
		if app, ok := strings.CutSuffix(m, "/*"); ok {
			name = s.Tag(app)
		} else if ident.IsAgent(m) {
			if sid, ok := s.sessionOf(m); ok {
				name = s.ch.ShownIn(ch, sid)
			}
			if name == "" {
				name = m
			}
		} else {
			if s.gate() != nil {
				if p, ok := s.personProfile(m); ok && p.Name != "" {
					name = p.Name
				} else if app, login, ok := s.appLoginOf(m); ok {
					if app == s.self {
						if p, ok := s.personProfile(login); ok && p.Name != "" {
							name = p.Name
						}
					}
					if name == "" {
						name = s.nameNow(app, login, "")
					}
				}
			}
			if name == "" {
				name = s.st.ChannelAuthorName(ch, m)
			}
			if name == "" {
				if _, login, ok := s.appLoginOf(m); ok && login != "" {
					name = login
				} else {
					name = m
				}
			}
		}
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// createChannel makes a channel as c (channel.create with no agent): in
// req.Cwd, with the people and agents req.Members names; then req.Text, its first words, said
// in it. Whoever may see that folder may make one there.
func (s *Server) createChannel(ctx context.Context, c caller, req api.NewSession) (string, error) {
	id := session.NewChannelID()
	first := req.Text
	req.Text = ""
	made, err := s.createChannelAs(ctx, c, req, id)
	if !made {
		return "", err
	}
	// Made by an agent's ir: that agent is in it, as whoever makes a group is (kumo, 2026-12-04);
	// an agent speaks only where it is a member (kumo, 2026-12-06).
	if st, e := s.ss.State(c.session); c.session != "" && e == nil && !st.Archived && !st.Subagent && !st.Channel {
		if _, e := s.ch.Join(id, c.session, nil, "", false); e != nil {
			s.logf("server: channel %s: %s, which made it, is not in it: %v", id, c.session, e)
		} else {
			s.logf("server: channel %s: %s, which made it, is in it", id, c.session)
			s.membersChanged()
		}
	}
	if err == nil && strings.TrimSpace(first) != "" {
		_, err = s.sendAs(ctx, c, s.fromOf(c, ""), id, api.Send{Text: first})
	}
	return id, err
}

// createChannelAs is createChannel under the id given; made: the channel is there, whatever
// came of setting it up.
func (s *Server) createChannelAs(ctx context.Context, c caller, req api.NewSession, id string) (made bool, err error) {
	// A guest: in a folder group given to it, in its folder (guestcan.go).
	if err := s.guestUnder(ctx, c, &req); err != nil {
		return false, err
	}
	setup := api.ChannelSetup{}
	if req.Members != nil {
		setup = *req.Members
	}
	if err := s.validateHand("", setup.Agents); err != nil {
		return false, &createError{err}
	}
	if err := s.ch.Create(store.Channel{ID: id, Name: req.Name, Cwd: req.Cwd, Machine: req.Computer, Creator: c.ID()}); err != nil {
		return false, &createError{err}
	}
	if req.Computer != "" && !c.byAgent() {
		if err := s.st.SetOpener(id, c.ID()); err != nil {
			s.logf("server: opener of %s: %v", id, err)
		}
	}
	if err := s.m.ListChannel(id, req.Computer, req.Cwd, req.Caller, req.Workspace); err != nil {
		return true, err
	}
	setup.Nick, setup.On = "", nil
	err = s.setUp(ctx, c, id, setup, req.Text)
	s.m.RefreshSoon([]string{id})
	return true, err
}

// spawnedKey is where what is kept of a session started for a channel is.
func spawnedKey(id string) string { return "spawned:" + id }

// keepSpawned keeps where session id was started and by whom.
func (s *Server) keepSpawned(id string, sp api.Spawned) {
	b, err := json.Marshal(sp)
	if err == nil {
		err = s.st.Keep(spawnedKey(id), string(b))
	}
	if err != nil {
		s.logf("server: keeping where %s was started: %v", id, err)
	}
}

// spawnedOf is where session id was started and by whom, if it was started for a channel.
func (s *Server) spawnedOf(id string) *api.Spawned {
	return parseSpawned(s.st.Kept(spawnedKey(id)))
}

// markSpawned reads one snapshot for a whole sidebar, including sessions
// started for a channel that have since left it.
func (s *Server) markSpawned(list []api.Session) {
	kept, err := s.st.KeptUnder(spawnedKey(""))
	if err != nil {
		s.logf("server: reading session origins: %v", err)
		return
	}
	var snap *ownership.Snapshot
	var vis store.Visibility
	if s.own != nil {
		var err error
		if snap, err = s.own.Snapshot(); err != nil {
			s.logf("ownership: snapshot for session list: %v", err)
		}
		if s.st != nil {
			if vis, err = s.st.Visibility(); err != nil {
				s.logf("ownership: visibility for session list: %v", err)
			}
		}
	}
	for i := range list {
		list[i].Spawned = parseSpawned(kept[spawnedKey(list[i].ID)])
		if snap != nil {
			home := snap.HomeOf(list[i].ID)
			if home != "" {
				if node, bare, ok := ownership.SplitChannel(home); ok && node == s.self && slices.Contains(list[i].In, bare) {
					list[i].Ownership = &api.Ownership{ForChannel: true, Home: home}
				}
			}
		}
	}
	for _, row := range list {
		fullCh := s.ownFullChannel(row.ID)
		for j, a := range row.Agents {
			if s.far != nil && s.far.Far(a.Session) != "" {
				row.Agents[j].ArchiveWith = s.farWillArchiveWithIn(snap, vis, kept, a.Session, row.ID)
			} else if snap != nil {
				row.Agents[j].ArchiveWith = snap.CheckLeave(a.Session, row.ID) && snap.HomeOf(a.Session) == fullCh
			}
		}
	}
}

func parseSpawned(kept string) *api.Spawned {
	if kept == "" {
		return nil
	}
	var sp api.Spawned
	if json.Unmarshal([]byte(kept), &sp) != nil {
		return nil
	}
	return &sp
}

// peoplePut sets who the channel's people are; the one who sets them stays one. Another
// Iridium's channel's, set there (nodeChannel), as its own people set them.
func (s *Server) peoplePut(w http.ResponseWriter, r *http.Request) {
	s.setPeopleOf(w, r, "people", func([]string) ([]string, bool) {
		var req api.People
		ok := readJSON(w, r, &req)
		return req.People, ok
	})
}

// personPut is PUT and DELETE /v1/internal/channels/{id}/people/{person}: that one (its whole ID)
// among the channel's people, or no longer, the others as they are.
func (s *Server) personPut(w http.ResponseWriter, r *http.Request) {
	who := r.PathValue("person")
	s.setPeopleOf(w, r, "people/"+url.PathEscape(who), func(now []string) ([]string, bool) {
		if slices.Contains(now, who) == (r.Method == http.MethodPut) {
			return now, true
		}
		if r.Method == http.MethodPut {
			return append(now, who), true
		}
		now = slices.DeleteFunc(now, func(p string) bool { return p == who })
		if len(now) == 0 {
			now = append(now, s.memberOf(callerOf(r))) // none would be everyone
		}
		return now, true
	})
}

// setPeopleOf sets the people of channel {id} to what people makes of those now (false: answered
// already); sub: the route's end, for another Iridium's channel.
func (s *Server) setPeopleOf(w http.ResponseWriter, r *http.Request, sub string, people func(now []string) ([]string, bool)) {
	if s.nodeChannel(w, r, sub) {
		return
	}
	c := callerOf(r)
	ch, _, err := s.seeingChannel(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	if !s.inPerson(c) {
		s.forbid(w, r, &access.Denied{What: "changing a channel's people", Need: access.NeedPerson})
		return
	}
	if err := s.inChannel(c, ch); err != nil {
		s.error(w, r, err)
		return
	}
	to, ok := people(slices.Clone(s.ch.People(ch)))
	if !ok {
		return
	}
	if err := s.changePeople(c, ch, to); err != nil {
		s.error(w, r, err)
		return
	}
	out, err := s.membersOf(c, ch)
	if err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, out)
}

// changePeople makes channel ch's people people, as c, its members told.
func (s *Server) changePeople(c caller, ch string, people []string) error {
	before := s.ch.People(ch)
	if err := s.setPeople(c, ch, people); err != nil {
		return err
	}
	after := s.ch.People(ch)
	ev := channel.Event{Type: "people", Everyone: slices.Contains(after, channel.Everyone)}
	// Added, removed: those who came in or went out, not an entry spelled another way (one login
	// gathered into everyone or its app's all is still in).
	self := s.memberOf(c)
	for _, p := range after {
		// Its own entry (it chose the people) is not news.
		if !s.coveredBy(before, p) && p != channel.Everyone && p != self {
			ev.Added = append(ev.Added, p)
		}
	}
	for _, p := range before {
		if !s.coveredBy(after, p) && p != channel.Everyone && p != self {
			ev.Removed = append(ev.Removed, p)
		}
	}
	if ev.Everyone != slices.Contains(before, channel.Everyone) || len(ev.Added)+len(ev.Removed) > 0 {
		text := "成员改为全体"
		if !ev.Everyone {
			text = fmt.Sprintf("成员改为 %d 个", len(after))
		}
		s.tellMembers(c, ch, text, ev)
	}
	s.membersChanged()
	return nil
}

// setUp makes new channel id as setup says: its people, its agents; then first, its first words,
// said in it. An agent that cannot
// be started leaves the channel without it, and a line of Iridium's in the channel says so.
func (s *Server) setUp(ctx context.Context, c caller, id string, setup api.ChannelSetup, first string) error {
	st, err := s.ss.State(id)
	if err != nil {
		return err
	}
	if err := s.setNewPeople(c, id, setup.People); err != nil {
		return fmt.Errorf("%w: %w", session.ErrBadRequest, err)
	}
	s.addOthers(ctx, c, id, st, setup.Agents)
	s.membersChanged()
	if strings.TrimSpace(first) != "" {
		if _, err := s.sendAs(ctx, c, s.fromOf(c, ""), id, api.Send{Text: first}); err != nil {
			return err
		}
	}
	return nil
}

// addOthers puts agents in new channel id (st: its state). One that cannot be started leaves the
// channel without it: the channel is made and stays, and says who is not in it and why (kumo,
// 2026-11-18: answered with an error, the page stayed where it was and each press made another).
func (s *Server) addOthers(ctx context.Context, c caller, id string, st *api.SessionState, agents []api.NewMember) error {
	for _, a := range agents {
		if _, err := s.addAgent(ctx, c, id, st, a); err != nil {
			s.notIn(c, id, a, err)
		}
	}
	return nil
}

// notIn says in channel id that agent a, asked for by c, could not be brought in, and why.
func (s *Server) notIn(c caller, id string, a api.NewMember, err error) {
	s.logf("server: channel %s: adding %s: %v", id, a.Agent, err)
	who := cmp.Or(a.Nick, string(a.Agent), a.Template, a.Session)
	if a.Node != "" {
		who += "（" + a.Node + "）"
	}
	reason := err.Error()
	if errors.Is(err, store.ErrNickTaken) {
		reason = "名字已被占用"
	}
	s.sat.Happened(id, s.actorOf(c), fmt.Sprintf("%s 未加入：%s", who, s.MaskText(reason)), c.ID(), nil)
}

// choicesTried is how many sessions of a kind are asked for their models, the latest first.
const choicesTried = 30

// probeWait is how long agentChoices waits for a kind's models asked of the agent where none of
// its sessions said them.
const probeWait = 20 * time.Second

// agentChoices is what a new agent of kind {agent} may be started with, on this node (?node=
// another, linked here: that one says). No harness lists its models before it runs, so they are those the
// latest hosted session of the kind has; none (kumo, 2026-12-01: a Claude added had no model to
// pick), with ?probe=1 (on intent only) the agent's own, its process started and asked
// (session.ProbeModels), kept as a session's would be. One that cannot be asked: none, and the
// page adds it as it is.
func (s *Server) agentChoices(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	kind := api.Agent(r.PathValue("agent"))
	// ?channel= another Iridium's: what an agent of kind runs with there, that one says (the model
	// menu of an agent of its channel; linknode.go).
	if app, _, ok := s.remoteID(r.URL.Query().Get("channel")); ok {
		s.nodeSend(w, r, app, "/v1/internal/agents/"+url.PathEscape(string(kind))+"/choices", nil)
		return
	}
	if ch := r.URL.Query().Get("channel"); ch != "" {
		if _, _, err := s.seeingChannel(c, ch); err != nil {
			s.error(w, r, err)
			return
		}
	}
	var out api.AgentChoices
	q := r.URL.Query()
	// ?node=: another Iridium's agent of kind, that Iridium says (docs/link.md "会话接口").
	m := api.NewMember{Agent: kind, Node: q.Get("node")}
	err := s.memberNode(&m)
	if err == nil && m.Node != "" {
		if err = s.linkMember(m); err == nil {
			out, err = s.far.Remote(m.App).Choices(r.Context(), m.Login)
			if err == nil {
				for i := range out.Models {
					if strings.HasPrefix(out.Models[i].Avatar, "/v1/internal/agents/") {
						sep := "?"
						if strings.Contains(out.Models[i].Avatar, "?") {
							sep = "&"
						}
						out.Models[i].Avatar += sep + "node=" + url.QueryEscape(m.App)
					}
				}
			}
		}
	} else if err == nil {
		out, err = s.choicesOf(r.Context(), c, kind, r.URL.Query().Get("probe") == "1")
	}
	if err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, out)
}

// choicesOf is what a new agent of kind may be started with here (agentChoices); probe: on
// intent, its agent started and asked when no session has said them under its login now.
func (s *Server) choicesOf(ctx context.Context, c caller, kind api.Agent, probe bool) (api.AgentChoices, error) {
	machine := ""
	out := api.AgentChoices{Models: []api.Model{}, Efforts: []string{}}
	// What one said last, kept (keepChoices), at once (kumo, 2026-11-15: the invite menu's models
	// pop as the chat's own do); the sessions are asked after, for the next time. Said under
	// another login or settings (stale): given still, and on intent asked anew behind the reply,
	// the page asking again while that runs (Refreshing).
	if kept := s.st.Kept(choicesKey(kind, machine)); kept != "" && json.Unmarshal([]byte(kept), &out) == nil && len(out.Models) > 0 {
		out.Stale = s.st.Kept(choicesMarkKey(kind, machine)) != s.m.LoginMark(kind)
		// One asking of a kind at a place at a time: each makes the whole list, and a menu's
		// kinds, every page's, ask at once (otae, 2026-11-25: 57 of them at a time).
		if _, running := s.choosing.LoadOrStore(choicesKey(kind, machine), true); !running {
			go func() {
				defer s.choosing.Delete(choicesKey(kind, machine))
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				_, _ = s.askChoices(ctx, c, kind, machine)
			}()
		}
		// Stale, on intent: the agent asked (a session under the login now, else its own
		// process), once at a time; the page asks again while it runs, without intent.
		refresh := "refresh:" + choicesKey(kind, machine)
		started := false
		if out.Stale && probe {
			if _, running := s.choosing.LoadOrStore(refresh, true); !running {
				started = true
				parent := s.lctx
				if parent == nil {
					parent = context.Background()
				}
				go func() {
					defer s.choosing.Delete(refresh)
					ctx, cancel := context.WithTimeout(parent, 45*time.Second)
					defer cancel()
					if got, _ := s.askChoices(ctx, c, kind, machine); got == nil {
						s.probeChoicesWithin(ctx, kind, true, 45*time.Second)
					}
				}()
			}
		}
		// Started here: refreshing, though it may be done already (the page asks once more and
		// has what it kept).
		_, running := s.choosing.Load(refresh)
		out.Refreshing = out.Stale && (started || running || s.m.ProbingModels(kind))
	} else {
		refresh := "refresh:" + choicesKey(kind, machine)
		got, err := s.askChoices(ctx, c, kind, machine)
		if err != nil {
			return out, err
		}
		if got == nil {
			got = s.probeChoices(ctx, kind, probe)
		}
		if got != nil {
			out = *got
		} else {
			started := false
			if s.m.ProbingModels(kind) {
				started = s.warmChoices(kind)
			}
			_, running := s.choosing.Load(refresh)
			out.Refreshing = started || running || s.m.ProbingModels(kind)
		}
	}
	out.Presets = s.presetsAt(ctx, kind, machine)
	out.Attached = s.m.StartKeys(kind)
	s.nameChoices(&out, kind, machine)
	return out, nil
}

// modelFaceURL returns the URL for the saved model-level face (m:<agent>:<model>) of kind + model
// when one exists on this node.
func (s *Server) modelFaceURL(kind api.Agent, candidates ...string) string {
	return modelFaceURLIn(s.knownFaces(), kind, candidates...)
}

func modelFaceURLIn(faces knownFaces, kind api.Agent, candidates ...string) string {
	for _, cand := range candidates {
		if cand == "" || cand == "default" {
			continue
		}
		if _, v, ok := faceIn(faces, "", "m:"+string(kind)+":"+cand); ok {
			return "/v1/internal/agents/" + url.PathEscape(string(kind)) + "/avatar?model=" + url.QueryEscape(cand) + "&v=" + v
		}
	}
	return ""
}

// agentModelFace serves the model-level avatar kept under m:<agent>:<model> (local or proxied
// from a linked node when ?node= is set).
func (s *Server) agentModelFace(w http.ResponseWriter, r *http.Request) {
	kind := api.Agent(r.PathValue("agent"))
	if s.nodeAsk(w, r, "/v1/internal/agents/"+url.PathEscape(string(kind))+"/avatar") {
		return
	}
	model := strings.TrimSpace(r.URL.Query().Get("model"))
	if kind == "" || model == "" || model == "default" {
		refuse(w, fault.NotFound, "no avatar")
		return
	}
	large := r.URL.Query().Get("size") == "large"
	img, v, ok := s.faceSize("", "m:"+string(kind)+":"+model, large)
	if !ok {
		refuse(w, fault.NotFound, "no avatar")
		return
	}
	serveFace(w, r, img, v)
}

// agentModelFacePut sets or deletes a model's default avatar under m:<agent>:<model> (Admin only;
// a linked peer's Admin may change only agent kinds offered to that Link).
func (s *Server) agentModelFacePut(w http.ResponseWriter, r *http.Request) {
	kind := api.Agent(r.PathValue("agent"))
	if _, ok := agents.Get(kind); !ok {
		refuse(w, fault.BadRequest, "unknown agent")
		return
	}
	if l, _, linked := s.turnLink(callerOf(r)); linked && !s.linkUsesAgent(callerOf(r), l, string(kind)) {
		s.forbid(w, r, s.kindNotOffered(r, string(kind)))
		return
	}
	model := strings.TrimSpace(r.URL.Query().Get("model"))
	if !api.KnownModel(model) {
		refuse(w, fault.BadRequest, "model required")
		return
	}
	key := "m:" + string(kind) + ":" + model
	if r.Method == http.MethodDelete {
		if err := s.st.DeleteAvatar(key); err != nil {
			s.error(w, r, err)
			return
		}
	} else {
		small, large, v, ok := avatarBodyLarge(w, r)
		if !ok {
			return
		}
		if err := s.st.PutAvatarLarge(key, small, large, v); err != nil {
			s.error(w, r, err)
			return
		}
	}
	s.cardsChanged(true)
	s.refreshModelFaces(kind, model)
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// Editing or deleting a card refreshes every live follower, including linked sessions.
func (s *Server) cardSessions(key string) []string {
	if s.m == nil {
		return nil
	}
	rows, err := s.m.AgentRows(context.Background())
	if err != nil {
		return nil
	}
	faces := s.knownFaces()
	var ids []string
	for _, row := range rows {
		session := store.ChannelProfileKey(row.ID)
		if store.AppearanceProfileKey(faces.Appearances[session]) == key || store.TemplateProfileKey(faces.Templates[session]) == key {
			ids = append(ids, row.ID)
		}
	}
	return ids
}

func (s *Server) refreshCardFaces(ids []string) {
	s.cardsChanged(true)
	if len(ids) > 0 {
		s.m.Refresh(ids)
	}
}

// refreshModelFaces refreshes sessions of kind whose resolved model matches model.
func (s *Server) refreshModelFaces(kind api.Agent, model string) {
	if s.m == nil || kind == "" || model == "" {
		return
	}
	rows, err := s.m.AgentRows(context.Background())
	if err != nil || len(rows) == 0 {
		return
	}
	var ids []string
	for _, row := range rows {
		if row.Agent != kind {
			continue
		}
		if st, err := s.m.State(row.ID); err == nil && resolvedModelID(st) == model {
			ids = append(ids, row.ID)
		}
	}
	if len(ids) > 0 {
		s.m.Refresh(ids)
	}
}

// nameChoices makes out say which model a new session of kind at machine runs when given none:
// the one its models mark Default (kept ones from before may still list "default": NamedModels);
// an agent that names none: Ran, the model its kind last ran there, a row added for one not
// listed. Picked: the level last picked for each model (session.EffortKey), by the id it ran as,
// else by its value.
func (s *Server) nameChoices(out *api.AgentChoices, kind api.Agent, machine string) {
	out.Models = api.NamedModels(out.Models)
	defer func() {
		s.pickedEfforts(out, kind, machine)
		faces := s.knownFaces()
		for i := range out.Models {
			if out.Models[i].Avatar == "" {
				out.Models[i].Avatar = modelFaceURLIn(faces, kind, out.Models[i].Value, out.Models[i].Resolved)
			}
		}
	}()
	if _, ok := api.DefaultModel(out.Models); ok {
		return
	}
	ran := s.st.Kept(session.RanKey(kind, machine))
	if !api.KnownModel(ran) {
		return
	}
	for _, m := range out.Models {
		if m.Value == ran || m.Resolved == ran || m.Name == ran {
			out.Ran = m.Value
			return
		}
	}
	out.Models, out.Ran = append([]api.Model{{Value: ran, Name: ran}}, out.Models...), ran
}

// pickedEfforts puts in out.Picked the level last picked for each of its models at machine.
func (s *Server) pickedEfforts(out *api.AgentChoices, kind api.Agent, machine string) {
	prefix := session.EffortKey(kind, machine, "")
	kept, err := s.st.KeptUnder(prefix)
	if err != nil || len(kept) == 0 {
		return
	}
	for _, m := range out.Models {
		for _, id := range []string{m.Resolved, m.Value} {
			if v := kept[prefix+id]; id != "" && v != "" {
				if out.Picked == nil {
					out.Picked = map[string]string{}
				}
				out.Picked[m.Value] = v
				break
			}
		}
	}
}

// presetsWait is how long the presets of kind at machine are waited for before the kept ones
// stand in (an agent's host's registry, which its channel keeps half a minute).
const presetsWait = 2 * time.Second

// presetsAt are the presets kind has at machine now (otae, 2026-11-22: the list a session saw
// before the agent's host was there stood in for the host's), kept for the next time; those kept last
// while it does not answer; nil for a kind with none.
func (s *Server) presetsAt(ctx context.Context, kind api.Agent, machine string) *api.Presets {
	if info, _ := agents.Get(kind); !info.Presets {
		return nil
	}
	ask := func(ctx context.Context, wait time.Duration) (*api.Presets, error) {
		ctx, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		if machine != "" {
			return nil, nil // of a session that ran at another computer: what was kept
		}
		p, err := s.m.PagePresets(ctx, kind)
		if err != nil || len(p.Presets) == 0 {
			return nil, err
		}
		if b, err := json.Marshal(p); err == nil {
			_ = s.st.Keep("presets:"+string(kind)+":"+machine, string(b))
		}
		return &p, nil
	}
	if p, _ := ask(ctx, presetsWait); p != nil {
		return p
	}
	// Slow the first time (its host reads each preset): asked on past this request, kept for the
	// next.
	go func() {
		if _, err := ask(context.Background(), 30*time.Second); err != nil {
			s.logf("server: presets of %s at %q: %v", kind, machine, err)
		}
	}()
	return s.keptPresets(kind, machine)
}

// keptPresets are the presets a session of kind at machine listed last (askChoices); nil for
// none, or a kind with none.
func (s *Server) keptPresets(kind api.Agent, machine string) *api.Presets {
	var p api.Presets
	if kept := s.st.Kept("presets:" + string(kind) + ":" + machine); kept == "" || json.Unmarshal([]byte(kept), &p) != nil || len(p.Presets) == 0 {
		return nil
	}
	return &p
}

// askChoices asks the latest hosted sessions of kind at machine that c sees for their models,
// keeping those the one that said them last says (keepChoices); here, only those said under the
// agent's login now (a session started before a login changed goes on saying the old one's). nil
// when none says them.
func (s *Server) askChoices(ctx context.Context, c caller, kind api.Agent, machine string) (*api.AgentChoices, error) {
	list, err := s.sessionRows(ctx, c)
	if err != nil {
		return nil, err
	}
	var last *api.SessionState
	var lastAt time.Time
	tried := 0
	for _, ss := range list {
		if ss.Agent != kind || !ss.Hosted || ss.Computer != machine || !s.seenBy(c, ss) {
			continue
		}
		if tried++; tried > choicesTried {
			break
		}
		// One that says its models (pi says them only while it runs: an idle one has its
		// efforts alone, and is passed over).
		st, err := s.ss.State(ss.ID)
		if err != nil || len(st.Models) == 0 || !s.saidNow(st) {
			continue
		}
		if at, _ := s.m.ModelsSaid(ss.ID); last == nil || at.After(lastAt) {
			last, lastAt = st, at
		}
	}
	if last == nil {
		return nil, nil
	}
	s.keepChoices(last)
	// An agent with presets (dsh): its list kept beside, for the invite menu.
	if info, _ := agents.Get(kind); info.Presets {
		if p, err := s.ss.SessionPresets(ctx, last.ID); err == nil && len(p.Presets) > 0 {
			if b, err := json.Marshal(p); err == nil {
				_ = s.st.Keep("presets:"+string(kind)+":"+machine, string(b))
			}
		}
	}
	return &api.AgentChoices{Models: append([]api.Model{}, last.Models...), Efforts: append([]string{}, last.Efforts...)}, nil
}

// saidNow: session st's models were said under its agent's login here as it is now (a session at
// another computer: its, as ever). One taken up as the daemon started said them under none known
// (""), not the one now, where a login is known; where none is ("": an agent whose login is not
// read, no LoginHome), each one's count.
func (s *Server) saidNow(st *api.SessionState) bool {
	// A linked node has its own catalog. Its session has no local login mark,
	// which otherwise matches a local agent without a login marker.
	if st.Node != "" {
		return false
	}
	if st.Computer != "" {
		return true
	}
	_, mark := s.m.ModelsSaid(st.ID)
	return mark == s.m.LoginMark(st.Agent)
}

// probeChoices are the models and efforts of kind as the agent says them (session.ProbeModels),
// kept (choicesKey). OpenCode deletes its temporary ACP session. No choices on timeout,
// unsupported probes or during backoff. start: asked for on intent (?probe=1: the page's + pointed at or
// pressed), its process started if need be; else only what a probe said lately, nothing started
// (a page's reading ahead as it idles).
func (s *Server) probeChoices(ctx context.Context, kind api.Agent, start bool) *api.AgentChoices {
	return s.probeChoicesWithin(ctx, kind, start, cmp.Or(s.probeWait, probeWait))
}

func (s *Server) probeChoicesWithin(ctx context.Context, kind api.Agent, start bool, wait time.Duration) *api.AgentChoices {
	const machine = ""
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	// Kept under the mark it was asked under, which may be one from before a login changed.
	models, efforts, mark, err := s.m.ProbeModels(ctx, kind, start)
	if err != nil || len(models) == 0 || ctx.Err() != nil {
		return nil
	}
	out := api.AgentChoices{Models: models, Efforts: append([]string{}, efforts...)}
	s.keepChoicesOf(kind, machine, mark, out)
	return &out
}

// warmChoices pre-warms or finishes persisting kind's probed model catalog in the background
// (singleflight per kind on s.choosing).
func (s *Server) warmChoices(kind api.Agent) bool {
	refresh := "refresh:" + choicesKey(kind, "")
	if _, running := s.choosing.LoadOrStore(refresh, true); running {
		return false
	}
	parent := s.lctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		defer s.choosing.Delete(refresh)
		ctx, cancel := context.WithTimeout(parent, 45*time.Second)
		defer cancel()
		s.probeChoicesWithin(ctx, kind, true, 45*time.Second)
	}()
	return true
}

// knownModels are the models kept for agent a at machine (keepChoices); nil if none.
func (s *Server) knownModels(a api.Agent, machine string) []api.Model {
	var c api.AgentChoices
	if kept := s.st.Kept(choicesKey(a, machine)); kept != "" && json.Unmarshal([]byte(kept), &c) == nil {
		return c.Models
	}
	return nil
}

// sessionName is satori.SessionName of st, its model named from the models kept for its agent
// where st has none (a session not running since the daemon started).
func (s *Server) sessionName(st *api.SessionState) string {
	n := *st
	if len(n.Models) == 0 {
		n.Models = s.knownModels(n.Agent, n.Computer)
	}
	return satori.SessionName(n)
}

func choicesKey(kind api.Agent, machine string) string {
	return "choices:" + string(kind) + ":" + machine
}

// choicesMarkKey keeps the login mark the choices kept for kind at machine were said under
// (session.LoginMark); none for those of another computer.
func choicesMarkKey(kind api.Agent, machine string) string {
	return "choices-mark:" + string(kind) + ":" + machine
}

// keepChoices keeps the models and efforts session st says its kind has where it runs, if it
// says any, under its agent's login now (saidNow), and they are not those kept.
func (s *Server) keepChoices(st *api.SessionState) {
	// Without its models (an idle pi says its efforts alone) it would put over what has them.
	if len(st.Models) == 0 || !s.saidNow(st) {
		return
	}
	_, mark := s.m.ModelsSaid(st.ID)
	if st.Computer != "" {
		mark = ""
	}
	s.keepChoicesOf(st.Agent, st.Computer, mark, api.AgentChoices{Models: append([]api.Model{}, st.Models...), Efforts: append([]string{}, st.Efforts...)})
}

// keepChoicesOf keeps c as kind's choices at machine, said under login mark.
func (s *Server) keepChoicesOf(kind api.Agent, machine, mark string, c api.AgentChoices) {
	b, err := json.Marshal(api.AgentChoices{Models: c.Models, Efforts: c.Efforts})
	if err != nil {
		return
	}
	if key := choicesKey(kind, machine); s.st.Kept(key) != string(b) {
		if err := s.st.Keep(key, string(b)); err != nil {
			s.logf("server: keeping the choices of %s: %v", kind, err)
		}
	}
	if key := choicesMarkKey(kind, machine); s.st.Kept(key) != mark {
		if err := s.st.Keep(key, mark); err != nil {
			s.logf("server: keeping the choices of %s: %v", kind, err)
		}
	}
}

// memberRow is member of channel ch as written.
func (s *Server) memberRow(ch, member string) (channel.Member, bool) {
	ms, _ := s.ch.Named(ch)
	for _, m := range ms {
		if m.Member == member {
			return m, true
		}
	}
	return channel.Member{}, false
}

// agentName is what session id's agent runs as now.
func (s *Server) agentName(id string) string {
	st, err := s.saidState(id)
	if err != nil {
		return ""
	}
	return s.sessionName(st)
}

// tellMembers says in channel ch that its members changed: an event (docs/channels.md "事件"),
// ev, which c did (its author), text its words for those that read words alone, the doer named
// in them where it is not the member it is of.
func (s *Server) tellMembers(c caller, ch, text string, ev channel.Event) int64 {
	by := s.actorOf(c)
	if by.Name != "" && by.ID != ev.Member {
		switch ev.Type {
		case "join":
			text = fmt.Sprintf("%s 邀请 @%s 加入了频道", by.Name, ev.Nick)
		case "leave":
			text = fmt.Sprintf("%s 将 @%s 移出了频道", by.Name, ev.Nick)
		case "rename":
			text = fmt.Sprintf("%s 将 @%s 改名为 @%s", by.Name, ev.From, ev.Nick)
		case "script", "people":
			text = by.Name + " " + text
		}
	}
	return s.sat.Happened(ch, by, text, c.ID(), &ev)
}

// actorOf is c as the doer of something in a channel (an event's author, docs/channels.md "事
// 件"): an agent's ir its agent ("agent:<session>", by the name it is shown by); a command's ir
// its command ("script:<name>"); else its user (a login's, an app's login's, an app's).
func (s *Server) actorOf(c caller) satori.User {
	switch {
	case c.session != "":
		return satori.User{ID: s.agentID(c.session), Name: s.ch.Shown(c.session)}
	case c.script != "":
		_, name, _ := strings.Cut(c.script, "/")
		return satori.User{ID: s.scriptMember(name), Name: name}
	}
	return s.satoriUser(c)
}

// greet asks session id's agent, just invited into channel ch by c (its join there, seq), to
// say a line there: hello, and who it is (kumo, 2026-11-16: an agent invited says a word, not
// a face that flashes up and goes). Asked in its <iridium>, not by a message (relay.Delivery
// Greet). A turn of its own, as a message given to it is; not waited for.
func (s *Server) greet(c caller, ch, id string, seq int64) {
	by := s.actorOf(c).Name
	lk := s.relay.Chain.Person(ch, c.ID())
	o := s.originFor(c, c.session)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if _, err := s.relay.Deliver(ctx, relay.Delivery{Channel: ch, To: id, Seq: seq, Greet: true, By: by, From: session.From(api.SystemID, ""), Link: lk, Origin: &o}); err != nil {
			s.logf("server: channel %s: greeting from %s: %v", ch, id, err)
		}
	}()
}

// defaultPeople are a new channel's people when its maker names none (the user, 2026-11-13):
// this node's people ("<self>/*": this machine's window and ir among them, logged in), no Bot's;
// the one that makes it is one too (setPeople).
func (s *Server) defaultPeople() []string { return []string{ident.People(s.self)} }

// setPeople makes people channel ch's, c with them (the host is one always). Not an app's login
// (an agent's ir in a turn an app began): an app is among a channel's people only as one not a
// guest names it (kumo, 2026-12-04: every app limited).
func (s *Server) setPeople(c caller, ch string, people []string) error {
	if len(people) > 0 && !slices.Contains(people, channel.Everyone) && c.App == s.self {
		if me := s.memberOf(c); !slices.Contains(people, me) && !slices.Contains(people, s.appMember(c.App)) {
			people = append(people, me)
		}
	}
	return s.ch.SetPeople(ch, people)
}

func (s *Server) peopleChanged(ch string, before, after []string) {
	s.sat.PeopleChanged(ch, before, after)
	if slices.ContainsFunc(before, func(id string) bool { return !slices.Contains(after, id) }) {
		s.enforce(accessChange{machine: store.Host, channel: ch})
	}
	for _, p := range slices.Concat(before, after) {
		if node, login, ok := ident.Login(p); ok && node == s.self && slices.Contains(before, p) != slices.Contains(after, p) {
			s.watching.again(login)
		}
	}
}

// setNewPeople makes the people of channel ch, just made by c, people; none named, the
// defaultPeople. An app makes no channel (kumo, 2026-12-04), nor is one of a channel an agent
// of its turn starts.
func (s *Server) setNewPeople(c caller, ch string, people []string) error {
	if len(people) == 0 {
		people = s.defaultPeople()
	}
	return s.setPeople(c, ch, people)
}

// memberArg is the member r's path names, written whole (parseID: 422 bad_id, answered, for one
// that is not; docs/node.md "身份"): "self", the calling agent's own (docs/channels.md "称呼").
func (s *Server) memberArg(w http.ResponseWriter, c caller, r *http.Request) (string, bool) {
	m := r.PathValue("member")
	if m == "self" && c.session != "" {
		return s.agentID(c.session), true
	}
	m, err := s.parseID(m)
	if err != nil {
		s.error(w, r, err)
		return "", false
	}
	return m, true
}

func (s *Server) memberPatch(w http.ResponseWriter, r *http.Request) {
	// Another Iridium's channel: done there (linknode.go).
	if s.nodeMembers(w, r) {
		return
	}
	c := callerOf(r)
	ch, _, err := s.seeingChannel(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	if err := s.inChannel(c, ch); err != nil {
		s.error(w, r, err)
		return
	}
	var p api.MemberPatch
	if !readJSON(w, r, &p) {
		return
	}
	member, ok := s.memberArg(w, c, r)
	if !ok {
		return
	}
	// Changing a nickname does not acknowledge an automatic name change.
	// People and apps must be able to use the session.
	if p.Nick != nil && c.session == "" {
		if id, ok := s.sessionOf(member); ok {
			if _, err := s.usesAgent(c, ch, id); err != nil {
				s.error(w, r, err)
				return
			}
		}
	}
	was, found := s.memberRow(ch, member)
	// A guest: an agent's nick and wake-up alone; the people stay as they are.
	if !s.nonGuest(c) && !was.Agent() {
		s.error(w, r, errGuest)
		return
	}
	// Only non-guest people (local or linked) may change approvers; agents, guests and bots never.
	if p.Approvers != nil {
		if c.byAgent() || !s.nonGuestAt(c, ch) {
			s.forbid(w, r, &access.Denied{What: "changing approvers", Need: access.NeedBash})
			return
		}
		if was.Agent() {
			if err := s.validateApprovers(ch, was.Member, *p.Approvers); err != nil {
				s.error(w, r, err)
				return
			}
		}
	}
	if p.On != nil && was.Agent() {
		if err := s.validateWake(ch, *p.On, was.On()); err != nil {
			s.error(w, r, err)
			return
		}
		s.ownCron(c, *p.On, was.On())
	}
	if !found {
		s.error(w, r, channel.ErrNoMember)
		return
	}
	// A name conflict must not apply the rest of a combined patch.
	if p.Nick != nil {
		if !was.Agent() {
			s.error(w, r, namepool.ErrInvalidNick)
			return
		}
		if err := s.ch.SetNick(ch, was.Session, *p.Nick); err != nil {
			s.error(w, r, err)
			return
		}
	}
	now := was
	if p.On != nil || p.Approvers != nil {
		now, err = s.ch.Change(ch, member, p.On, p.Approvers)
		if err != nil {
			s.error(w, r, err)
			return
		}
	} else if p.Nick != nil {
		now, _ = s.memberRow(ch, member)
	}
	if now.Agent() {
		if from, to := was.Shown(), s.ch.ShownIn(ch, now.Session); from != to {
			s.tellMembers(c, ch, fmt.Sprintf("@%s 改名为 @%s", from, to), channel.Event{Type: "rename", Member: now.Member, Nick: to, From: from})
		}
	}
	var warn []string
	if now.Agent() && was.Triggers != now.Triggers {
		on := now.On()
		shown := s.ch.ShownIn(ch, now.Session)
		s.tellMembers(c, ch, fmt.Sprintf("@%s 唤醒：%s", shown, s.onWords(on)), channel.Event{Type: "wake", Member: now.Member, Nick: shown, On: on})
		s.readsChanged(ch) // the channel's own agent: how far it has read depends on it
		warn = s.loops(ch, now.Member)
	}
	if now.Agent() && was.ChannelMember.Approvers != now.ChannelMember.Approvers {
		ap := now.Approvers()
		shown := s.ch.ShownIn(ch, now.Session)
		s.tellMembers(c, ch, fmt.Sprintf("@%s 审批：%s", shown, s.approverWords(ap)), channel.Event{Type: "approvers", Member: now.Member, Nick: shown, Approvers: ap})
	}
	s.membersChanged()
	out, err := s.membersOf(c, ch)
	if err != nil {
		s.error(w, r, err)
		return
	}
	out.Warn = warn
	reply(w, http.StatusOK, out)
}

// Faces (docs/channels.md "头像"): a channel's (?of=channel), and an agent's under its session's
// id (resolved across own, followed appearance, and model default layers).

// resolvedModelID returns the concrete model ID used for model default avatar storage, or ""
// when unknown or "default".
func resolvedModelID(st *api.SessionState) string {
	if st == nil || st.Channel || st.Agent == "" {
		return ""
	}
	model := cmp.Or(st.Model, st.Pick)
	if !api.KnownModel(model) {
		return ""
	}
	return model
}

// modelAvatarKey is where the face of the sessions of st's model is kept; "" while the model is
// not known.
func modelAvatarKey(st *api.SessionState) string {
	model := resolvedModelID(st)
	if model == "" {
		return ""
	}
	return "m:" + string(st.Agent) + ":" + model
}

// avatarOf is the face of channel ch (st its state): a channel's own, or an agent's three layers.
// When large is true, it returns the 512px variant (falling back to 128px).
func (s *Server) avatarOf(ch string, st *api.SessionState, large bool) (image []byte, version string, ok bool) {
	return avatarIn(liveFaces{st: s.st, large: large}, ch, st)
}

// avatarIn is avatarOf, looked up in src.
func avatarIn(src faceSrc, ch string, st *api.SessionState) (image []byte, version string, ok bool) {
	if st == nil || st.Channel {
		return faceIn(src, store.ChannelProfileKey(ch), "")
	}
	img, v, _, _, ok := agentFaceIn(src, ch, st)
	return img, v, ok
}

// channelFace is channel ch's face (GET …?of=channel): its own, and without one none: the page
// draws its agents' (the user, 2026-11-16). A session's id is no channel: none.
func (s *Server) channelFace(ch string) (image []byte, version string, ok bool) {
	return s.channelFaceIn(liveFaces{st: s.st}, ch)
}

// channelFaceIn is channelFace, looked up in src.
func (s *Server) channelFaceIn(src faceSrc, ch string) (image []byte, version string, ok bool) {
	if _, is := s.ch.Channel(ch); !is {
		return nil, "", false
	}
	return faceIn(src, store.ChannelProfileKey(ch), "")
}

// AgentAvatar is where the face of session id's agent is fetched, by its version where it runs
// (its state's Face); "" if it has none.
func (s *Server) AgentAvatar(id string) string {
	st, err := s.saidState(id)
	if err != nil {
		return ""
	}
	return sessionFaceURL(st)
}

// sessionFaceURL uses the version in the same snapshot as the member's
// node and status. No second lookup on the link is needed.
func sessionFaceURL(st *api.SessionState) string {
	if st.Face == "" {
		return ""
	}
	return agentFaceURL(st.ID, st.Face)
}

// agentFaceURL is where the face of session id's agent is fetched here, at its version ("" none
// said: asked anew each time).
func agentFaceURL(id, version string) string {
	p := "/v1/internal/channels/" + url.PathEscape(id) + "/avatar"
	if version != "" {
		p += "?v=" + url.QueryEscape(version)
	}
	return p
}

func (s *Server) avatarGet(w http.ResponseWriter, r *http.Request) {
	// Another Iridium's channel or agent: its face there (linknode.go).
	if app, rest, ok := s.remoteID(r.PathValue("id")); ok {
		src := "/v1/internal/channels/" + url.PathEscape(rest) + "/avatar"
		if r.URL.RawQuery != "" {
			src += "?" + r.URL.RawQuery
		}
		if err := s.readsShared(callerOf(r), app); err != nil {
			s.forbid(w, r, err)
			return
		}
		s.nodeAvatar(w, r, app, src)
		return
	}
	c := callerOf(r)
	ch, st, err := s.seeingChannel(c, r.PathValue("id"))
	if errors.Is(err, errNoSession) {
		// An agent of a channel a guest enters: its face alone, not its session (guest.go).
		if id := r.PathValue("id"); s.seesAgentFace(c, id) {
			if x, e := s.saidState(id); e == nil {
				ch, st, err = id, x, nil
			}
		}
	}
	if err != nil {
		s.error(w, r, err)
		return
	}
	var img []byte
	var v string
	ok := false
	large := r.URL.Query().Get("size") == "large"
	switch _, is := s.ch.Channel(ch); {
	case r.URL.Query().Get("of") == "channel":
		img, v, ok = s.channelFace(ch)
	case is:
		img, v, ok = s.avatarOf(ch, st, large)
	default:
		img, v, ok = s.agentFace(r.Context(), st, large)
	}
	if !ok {
		refuse(w, fault.NotFound, "no avatar")
		return
	}
	serveFace(w, r, img, v)
}

// agentFace is the face of st's agent, read where it runs (sessions.Sessions.Face). One another
// Iridium runs is kept here as that one's other faces are (nodeFaceKey), read there again as its
// state says another version, and shown while that Iridium is not connected.
func (s *Server) agentFace(ctx context.Context, st *api.SessionState, large bool) (img []byte, v string, ok bool) {
	var size []string
	if large {
		size = []string{"large"}
	}
	app := s.far.Far(st.ID)
	if app == "" {
		img, v, err := s.ss.Face(ctx, st.ID, size...)
		return img, v, err == nil
	}
	key := nodeFaceKey(app, "/v1/internal/channels/"+url.PathEscape(st.ID)+"/avatar", "", "", "", large)
	had, hv, found, _ := s.st.Avatar(key)
	if found && hv == st.Face {
		return had, hv, true
	}
	img, v, err := s.ss.Face(ctx, st.ID, size...)
	switch {
	case err == nil:
		if err := s.st.PutAvatar(key, img, v); err != nil {
			s.logf("server: the face of %s of %s: %v", st.ID, app, err)
		}
		return img, v, true
	case errors.Is(err, session.ErrNotFound):
		if found {
			_ = s.st.DeleteAvatar(key)
		}
		return nil, "", false
	}
	return had, hv, found
}

// avatarPut gives channel {id} a face (the body: a PNG, JPEG or WebP image, or JSON with it in
// base64), or with DELETE takes it away. A session's updates only its own layer and never modifies
// the model default (managed at PUT/DELETE internal/agents/{agent}/avatar). Any of the channel's
// members may, its agents too (kumo, 2026-11-17: an agent asked to change a face was refused here,
// though its card's PATCH let it).
func (s *Server) avatarPut(w http.ResponseWriter, r *http.Request) {
	if s.nodeChannel(w, r, "avatar") {
		return
	}
	c := callerOf(r)
	ch, _, err := s.seeingChannel(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	if err := s.inChannel(c, ch); err != nil {
		s.error(w, r, err)
		return
	}
	_, is := s.ch.Channel(ch)
	var a sessions.Avatar
	if r.Method != http.MethodDelete {
		if !is {
			small, large, v, ok := avatarBodyLarge(w, r)
			if !ok {
				return
			}
			a = sessions.Avatar{Image: small, Large: large, Version: v}
		} else {
			img, v, ok := avatarBody(w, r)
			if !ok {
				return
			}
			a = sessions.Avatar{Image: img, Version: v}
		}
	}
	if !is {
		// An agent's: where it runs (sessions.Sessions.PatchAgent).
		if err := s.ss.PatchAgent(r.Context(), ch, sessions.AgentPatch{Avatar: &a}); err != nil {
			s.error(w, r, err)
			return
		}
	} else {
		key := store.ChannelProfileKey(ch)
		p := s.st.Profile(key)
		had := p.Avatar != ""
		if err := s.putFace(key, &p, a); err != nil {
			s.error(w, r, err)
			return
		}
		if had {
			if err := s.st.SetProfile(key, p); err != nil {
				s.error(w, r, err)
				return
			}
		}
	}
	// The pages draw the faces again.
	s.facesChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// viewers are the people looking at each channel now: by channel, by member, how many pages of
// theirs have it open.
type viewers struct {
	mu sync.Mutex
	of map[string]map[string]*api.Viewer
}

// viewing: c has channel ch open on a page, until the func it gives is called. The pages are
// told who is looking (the carried state "viewers:<ch>"); this machine's own page as the person
// it is logged in as (docs/node.md "本机"), as no one not at all.
func (s *Server) viewing(c caller, ch string) func() {
	if c.bare() {
		return func() {}
	}
	me, name := s.memberOf(c), s.satoriUser(c).Name
	var avatar string
	if c.Web() {
		if info, ok := s.gate().Endpoint(me); ok {
			avatar = info.Avatar
		}
	} else if c.Login != "" {
		avatar = s.loginAvatarURL(c.App, c.Login)
	}
	change := func(by int) {
		s.viewers.mu.Lock()
		if s.viewers.of == nil {
			s.viewers.of = map[string]map[string]*api.Viewer{}
		}
		in := s.viewers.of[ch]
		if in == nil {
			in = map[string]*api.Viewer{}
			s.viewers.of[ch] = in
		}
		v := in[me]
		if v == nil {
			v = &api.Viewer{Member: me, Name: name, Avatar: avatar, Since: time.Now().UnixMilli()}
			in[me] = v
		}
		if v.Pages += by; v.Pages <= 0 {
			delete(in, me)
		}
		if len(in) == 0 {
			delete(s.viewers.of, ch)
		}
		s.hub.Set("viewers:"+ch, s.viewersOfLocked(ch))
		s.viewers.mu.Unlock()
	}
	change(1)
	return func() { change(-1) }
}

// viewersOf are the people looking at channel ch now, the first to open it first.
func (s *Server) viewersOf(ch string) []api.Viewer {
	s.viewers.mu.Lock()
	defer s.viewers.mu.Unlock()
	return s.viewersOfLocked(ch)
}

// viewersOfLocked is viewersOf with s.viewers.mu held.
func (s *Server) viewersOfLocked(ch string) []api.Viewer {
	out := []api.Viewer{}
	for _, v := range s.viewers.of[ch] {
		out = append(out, *v)
	}
	slices.SortFunc(out, func(a, b api.Viewer) int {
		return cmp.Or(cmp.Compare(a.Since, b.Since), cmp.Compare(a.Member, b.Member))
	})
	return out
}

// readsOf is how far each member has read channel ch: the people that opened it, as they said
// (readPost); its agents, as far as each was given (what named another was not given to it,
// though it receives all that names nobody). This machine's own page reads as the person it is
// logged in as (docs/node.md "本机"); a row of the host's (before 0.2.115, or as no one) is left out.
func (s *Server) readsOf(ch string) api.ChannelReads {
	out := api.ChannelReads{Channel: ch, End: s.ch.End(ch), Readers: []api.Reader{}}
	rows, err := s.st.ChannelReads(ch)
	if err != nil {
		s.logf("server: channel %s: who read it: %v", ch, err)
	}
	for _, r := range rows {
		if r.Reader == gate.HostID || strings.HasPrefix(r.Reader, gate.HostID+"/") {
			continue
		}
		out.Readers = append(out.Readers, api.Reader{Member: r.Reader, Name: r.Name, Seq: min(r.Seq, out.End), At: r.At})
	}
	ms, _ := s.ch.Members(ch)
	for _, m := range ms {
		if !m.Agent() {
			continue
		}
		rd := api.Reader{Member: m.Member, Nick: s.ch.ShownIn(ch, m.Session), Seq: m.Seen}
		if st, ok := s.knownState(m.Session); ok {
			rd.Agent, rd.Name = st.Agent, s.sessionName(st)
		} else if s.far != nil {
			if r, ok := s.farOf(m.Session); ok && r.Kind != "" {
				rd.Agent = r.Kind
			}
		}
		out.Readers = append(out.Readers, rd)
	}
	return out
}

// seen: session's agent was given channel ch up to message seq; the pages are told.
func (s *Server) seen(ch, session string, seq int64) {
	s.ch.Seen(ch, session, seq)
	s.readsChanged(ch)
}

// readsChanged tells the pages how far channel ch is read now (the carried state "reads:<ch>").
func (s *Server) readsChanged(ch string) {
	s.readsMu.Lock()
	defer s.readsMu.Unlock()
	s.hub.Set("reads:"+ch, s.readsOf(ch))
}

func (s *Server) readsGet(w http.ResponseWriter, r *http.Request) {
	ch, _, err := s.seeingChannel(callerOf(r), r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, s.readsOf(ch))
}

var reTimelineControl = regexp.MustCompile(`<choice\b[^>]*?/?>`)

func (s *Server) timelineGet(w http.ResponseWriter, r *http.Request) {
	if s.nodeChannel(w, r, "timeline") {
		return
	}
	ch, _, err := s.seeingChannel(callerOf(r), r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	_, localOffSec := time.Now().Zone()
	tzOffsetMin := -localOffSec / 60
	if rawTZ := r.URL.Query().Get("tz"); rawTZ != "" {
		if parsed, err := strconv.Atoi(rawTZ); err == nil {
			tzOffsetMin = store.ClampTZOffset(parsed)
		}
	}
	clean := func(raw string) string {
		// Reuse the exact channel preview pipeline (lastSaid:914) so markdown bold, backticks,
		// image links, forwards, and @mentions render as clean one-line text.
		if strings.Contains(raw, "<choice") {
			raw = reTimelineControl.ReplaceAllString(raw, " ")
		}
		return transcript.Line(satori.AtWords(satori.ForwardWords(raw), s.nameOfID))
	}
	tl, err := s.st.ChannelTimeline(ch, tzOffsetMin, clean)
	if err != nil {
		s.error(w, r, err)
		return
	}
	faces := s.facesNow()
	faceTable, _ := s.st.Faces()
	out := api.ChannelTimeline{
		Channel: ch,
		End:     max(tl.End, s.ch.End(ch)),
		Total:   tl.Total,
		Buckets: make([]api.TimelineBucket, len(tl.Buckets)),
	}
	for i, b := range tl.Buckets {
		senders := make([]api.TimelineSender, 0, len(b.Senders))
		for _, snd := range b.Senders {
			ts := api.TimelineSender{Member: snd.Member, Name: snd.Name}
			if sid, ok := ident.LocalSession(s.self, snd.Member); ok {
				if st, ok := s.knownState(sid); ok {
					ts.Agent = st.Agent
					if ts.Name == "" {
						ts.Name = s.sessionName(st)
					}
				} else if s.far != nil {
					if r, ok := s.farOf(sid); ok && r.Kind != "" {
						ts.Agent = r.Kind
					}
				}
				if v := faces[sid]; v != "" {
					ts.Avatar = "/v1/internal/channels/" + url.PathEscape(sid) + "/avatar?v=" + v
				}
			} else if app, login, ok := ident.AppLogin(s.self, snd.Member); ok && faceTable.Versions != nil {
				if v, ok := faceTable.Versions[s.loginAvatarKey(app, login)]; ok && v != "" {
					ts.Avatar = "/v1/internal/apps/" + url.PathEscape(app) + "/logins/" + url.PathEscape(login) + "/avatar?v=" + v
				}
			}
			senders = append(senders, ts)
		}
		out.Buckets[i] = api.TimelineBucket{
			First:   b.First,
			Last:    b.Last,
			At:      b.At,
			EndAt:   b.EndAt,
			Count:   b.Count,
			Preview: b.Preview,
			Senders: senders,
		}
	}
	reply(w, http.StatusOK, out)
}

// readPost: the person who calls has read the channel up to a message. A login's own; an
// agent's place is what it was given.
func (s *Server) readPost(w http.ResponseWriter, r *http.Request) {
	if app, _, ok := s.remoteID(r.PathValue("id")); ok {
		s.remoteReadPost(w, r, app, r.PathValue("id"))
		return
	}
	c := callerOf(r)
	ch, _, err := s.seeingChannel(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	if c.byAgent() {
		s.forbid(w, r, &access.Denied{What: "setting an agent's read place", Rule: "an agent has read what it was given"})
		return
	}
	var req api.Read
	if !readJSON(w, r, &req) {
		return
	}
	seq := min(req.Seq, s.ch.End(ch))
	if seq < 1 {
		refuse(w, fault.BadRequest, "seq: the number of a message of the channel")
		return
	}
	moved, err := s.st.SetChannelRead(ch, s.memberOf(c), s.satoriUser(c).Name, seq)
	if err != nil {
		s.error(w, r, err)
		return
	}
	if moved {
		s.readsChanged(ch)
		s.unreadSoon(ch) // its other devices (unread.go)
	}
	s.readTo(ch, s.readerOf(c), seq, seq >= s.ch.End(ch)) // what named it up to there (ats.go)
	reply(w, http.StatusOK, s.readsOf(ch))
}

// markSet marks a message for the person asking (docs/channels.md "书签"), or takes the mark off.
func (s *Server) markSet(w http.ResponseWriter, r *http.Request) {
	if s.nodeChannel(w, r, "marks/"+url.PathEscape(r.PathValue("seq"))) {
		return
	}
	c := callerOf(r)
	ch, _, err := s.seeingChannel(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	if c.byAgent() {
		s.forbid(w, r, &access.Denied{What: "marking a message", Rule: "the marks are a person's own"})
		return
	}
	seq, err := strconv.ParseInt(r.PathValue("seq"), 10, 64)
	if err != nil || seq < 1 {
		refuse(w, fault.BadRequest, "seq: the number of a message of the channel")
		return
	}
	switch err := s.ch.Mark(ch, seq, s.memberOf(c), r.Method == http.MethodPut); {
	case errors.Is(err, channel.ErrNoMessage):
		refuse(w, fault.NoSuchMessage, err.Error())
	case err != nil:
		s.error(w, r, err)
	default:
		reply(w, http.StatusOK, struct{}{})
	}
}

// memberRemove takes a member out; an agent's session stays, as any session.
func (s *Server) memberRemove(w http.ResponseWriter, r *http.Request) {
	// Another Iridium's channel: done there (linknode.go).
	if s.nodeMembers(w, r) {
		return
	}
	c := callerOf(r)
	ch, _, err := s.seeingChannel(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	if err := s.inChannel(c, ch); err != nil {
		s.error(w, r, err)
		return
	}
	member, ok := s.memberArg(w, c, r)
	if !ok {
		return
	}
	// An agent of the channel takes an agent out as a person does, itself too (kumo, 2026-12-04:
	// its ir was refused, and one done with its work stayed till a person pressed 移出). It
	// archives only a session it started itself; the people it never changes.
	if c.byAgent() && !s.ch.In(ch, c.session) {
		s.forbid(w, r, &access.Denied{What: "changing this channel's members", Need: access.NeedMember, Rule: "an agent's ir changes the members of a channel its agent is in"})
		return
	}
	// Agents alone: the people are set whole (PUT …/people), which keeps whoever sets them in.
	id, ok := s.sessionOf(member)
	if !ok {
		refuse(w, fault.BadRequest, "member: an agent (agent:<session>); the people are set with PUT …/people")
		return
	}
	archive := r.URL.Query().Get("archive") == "1"
	var expectedRev int64
	if rawRev := r.URL.Query().Get("expectedRev"); rawRev != "" {
		if v, err := strconv.ParseInt(rawRev, 10, 64); err == nil {
			expectedRev = v
		}
	}
	// ?archive=1: whole-archive from the agent's home channel.
	// Removing a channel-owned agent from its last unarchived channel also archives it.
	if archive {
		if _, err := s.usesAgent(c, ch, id); err != nil {
			s.error(w, r, err)
			return
		}
		if s.far != nil && s.far.Far(id) != "" {
			if err := s.archiveRemoteFromHome(r.Context(), c, ch, id, expectedRev); err != nil {
				s.error(w, r, err)
				return
			}
		} else {
			byAgent := ""
			holderNonGuest := false
			if c.byAgent() {
				byAgent = s.agentID(c.session)
				holderNonGuest = s.holderNonGuest(c)
			}
			allowShared := s.nonGuestAt(c, ch) && !c.byAgent()
			if s.own != nil {
				if _, err := s.own.CheckArchiveFromHome(id, s.ownFullChannel(ch), expectedRev, allowShared, byAgent, holderNonGuest); err != nil {
					if fault.Of(err).Is(fault.Conflict) {
						refuse(w, fault.Conflict, err.Error())
						return
					}
					s.forbid(w, r, &access.Denied{What: "archiving this agent", Rule: err.Error()})
					return
				}
			}
			if _, err := s.removeAgents(r.Context(), c, []string{id}, ch, true); err != nil {
				s.error(w, r, err)
				return
			}
		}
	} else {
		if s.far != nil && s.far.Far(id) != "" {
			if s.ch.In(ch, id) && s.farIsSoleChannel(id, ch) {
				archive = true
				if app := s.far.Far(id); !s.peerOwnership(app) {
					if err := s.closeLegacyFarBeforeArchive(r.Context(), app, id); err != nil {
						s.logf("server: channel %s: legacy peer refused stopping %s on leave: %v", ch, id, err)
						archive = false
					}
				}
			}
		} else if s.own != nil {
			if sole, err := s.own.CheckLeave(id, ch); err == nil && sole {
				archive = true
			}
		}
		if _, err := s.removeAgents(r.Context(), c, []string{id}, ch, archive); err != nil {
			s.error(w, r, err)
			return
		}
	}
	out, err := s.membersOf(c, ch)
	if err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, out)
}

// injections is all a session keeps of what it was given (store.InjectionsKept, newest first):
// the page shows each of its record's blocks as it was given (web/src/chat/given.ts). For a
// session hosted on another linked Iridium (s.far), remote injections (system prompt, host-side
// <iridium> additions, remote events) are fetched and merged with local channel records.
func (s *Server) injections(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rows, err := s.st.Injections(id, 0)
	if err != nil {
		s.error(w, r, err)
		return
	}
	local := make([]api.Injection, 0, len(rows))
	for _, in := range rows {
		local = append(local, normalizeInjection(api.Injection{ID: in.ID, Channel: in.Channel, Seq: in.Seq, Input: in.Input, At: in.At, Record: json.RawMessage(in.Record)}))
	}
	all := local
	if s.far != nil && s.far.Far(id) != "" {
		if remote, err := s.ss.Injections(r.Context(), id); err == nil && len(remote) > 0 {
			all = mergeInjections(local, remote)
		}
	}
	out := []api.Injection{}
	c := callerOf(r)
	for _, in := range all {
		// A guest: system prompt of a session it may steer, plus what it was given in channels the
		// guest acts in (guestcan.go).
		if !s.nonGuest(c) && c.session != id && !isSystemInjection(in.Record) && !s.guestActs(c, in.Channel) {
			continue
		}
		out = append(out, in)
	}
	reply(w, http.StatusOK, out)
}

func isSystemInjection(raw json.RawMessage) bool {
	var r struct {
		Kind assemble.Kind `json:"kind"`
	}
	return json.Unmarshal(raw, &r) == nil && r.Kind == assemble.KindSystem
}

func isFlattenedMessage(r assemble.Record) bool {
	return len(r.Parts) == 0 || (len(r.Parts) == 1 && r.Parts[0].Kind == assemble.KindMessage)
}

func normalizeInjection(in api.Injection) api.Injection {
	var r assemble.Record
	if json.Unmarshal(in.Record, &r) != nil || r.Text == "" {
		return in
	}
	if isFlattenedMessage(r) && assemble.Framed(r.Text) {
		if parts, ok := assemble.ParseFramed(r.Text); ok {
			r.Kind = parts[0].Kind
			r.Parts = parts
			r.Chars = assemble.Chars(r.Text)
			if b, err := json.Marshal(r); err == nil {
				in.Record = b
			}
		}
	}
	return in
}

func mergeInjections(local, remote []api.Injection) []api.Injection {
	localByInput := make(map[string]api.Injection, len(local))
	merged := make([]api.Injection, 0, len(local)+len(remote))
	for _, in := range local {
		if in.Input != "" {
			if _, exists := localByInput[in.Input]; !exists {
				localByInput[in.Input] = in
			}
		} else {
			merged = append(merged, in)
		}
	}
	seenInput := make(map[string]bool, len(localByInput))
	for _, rin := range remote {
		rin = normalizeInjection(rin)
		if rin.Input != "" {
			if lin, ok := localByInput[rin.Input]; ok {
				seenInput[rin.Input] = true
				merged = append(merged, mergeInjectionPair(lin, rin))
				continue
			}
		}
		merged = append(merged, rin)
	}
	for _, lin := range local {
		if lin.Input != "" && !seenInput[lin.Input] {
			merged = append(merged, lin)
		}
	}
	slices.SortStableFunc(merged, func(a, b api.Injection) int {
		if c := cmp.Compare(b.At, a.At); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return merged
}

func mergeInjectionPair(local, remote api.Injection) api.Injection {
	out := local
	out.Channel = cmp.Or(local.Channel, remote.Channel)
	out.Seq = cmp.Or(local.Seq, remote.Seq)
	out.At = cmp.Or(local.At, remote.At)
	var lrec, rrec assemble.Record
	lerr := json.Unmarshal(local.Record, &lrec)
	rerr := json.Unmarshal(remote.Record, &rrec)
	if rerr != nil || rrec.Text == "" {
		return out
	}
	rec := rrec
	rec.Chars = assemble.Chars(rec.Text)
	if lerr == nil && len(lrec.Parts) > 0 {
		// Prefer remote structured parts; if remote was flattened (older peer), combine parsed
		// remote structure with local channel parts when available.
		if isFlattenedMessage(rec) {
			if parsed, ok := assemble.ParseFramed(rec.Text); ok {
				rec.Parts = parsed
				rec.Kind = parsed[0].Kind
			} else if rec.Text == lrec.Text {
				rec.Parts = lrec.Parts
				rec.Kind = lrec.Kind
			}
		}
		if len(rec.Parts) > 0 && rec.Parts[len(rec.Parts)-1].Kind == assemble.KindChannel &&
			lrec.Parts[len(lrec.Parts)-1].Kind == assemble.KindChannel &&
			len(lrec.Parts[len(lrec.Parts)-1].Sections) > len(rec.Parts[len(rec.Parts)-1].Sections) {
			rec.Parts[len(rec.Parts)-1] = lrec.Parts[len(lrec.Parts)-1]
		}
	}
	if b, err := json.Marshal(rec); err == nil {
		out.Record = b
	}
	return out
}

// ---- where a message goes ----

// sendChannel says req in channel ch as c and gives it to the agents it wakes (relay.Post): c
// sees the channel and is one of its people; a person needs the right to use each agent the
// message names (wakeCheck).
func (s *Server) sendChannel(ctx context.Context, c caller, from, ch string, req api.Send, beforeWake func()) (api.SendReply, error) {
	st, err := s.ss.State(ch)
	if err != nil {
		return api.SendReply{}, err
	}
	if !s.seenBy(c, st.Session) {
		return api.SendReply{}, errNoSession
	}
	if err := s.inChannel(c, ch); err != nil {
		return api.SendReply{}, err
	}
	text, images, err := s.files.Message(ch, req.Text, req.Attachments)
	if err != nil {
		return api.SendReply{}, fileErr{err}
	}
	u := s.satoriUser(c)
	if tag := s.m.SourceTag(from); tag != "" {
		u.Name = tag
	}
	origin := s.originFor(c, c.session)
	endBotCall, isBotCall := s.botCall(c, ch)
	if isBotCall {
		defer endBotCall()
	}
	return s.relay.Post(ctx, relay.Post{Channel: ch, Text: req.Text, Given: text, Images: images, Files: s.files.Refs(ch, req.Attachments),
		ID: req.ID, Quote: req.Quote, Choice: req.Choice, From: from, User: u, Member: s.readerOf(c), Session: c.session, By: c.ID(),
		Origin: origin, Device: s.deviceOfCaller(c), May: func(t string) error {
			err := s.wakeCheck(c, ch, t)
			if err == nil && isBotCall {
				s.noteBotWokenSession(c.App, ch, t)
			}
			return err
		}, BeforeWake: beforeWake})
}

// channelName is what channel ch goes by: its name, else its title. Asked for a block of a page
// at a time, so its name alone is read, not its whole state (otae, 2026-11-25).
func (s *Server) channelName(ch string) string {
	if app, _, ok := s.remoteID(ch); ok {
		return s.remoteName(app, ch)
	}
	return s.MaskText(s.m.Called(ch))
}

// goOn: a person goes on where agents passing a message on were paused (继续; kumo, 2026-11-26):
// the run begins anew as their speaking begins it, and the message paused is passed on as it was
// to be. Once for each message.
func (s *Server) goOn(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.byAgent() || ident.IsAgent(c.ID()) {
		s.forbid(w, r, &access.Denied{What: "resuming paused collaboration", Need: access.NeedPerson, Rule: "a channel member chooses Continue"})
		return
	}
	if s.nodeChannel(w, r, "continue") {
		return
	}
	ch, _, err := s.seeingChannel(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	if s.isLinkCaller(c) && !s.guestActs(c, ch) {
		s.forbid(w, r, errNotShared)
		return
	}
	if err := s.inChannel(c, ch); err != nil {
		s.error(w, r, err)
		return
	}
	var req api.Read
	if !readJSON(w, r, &req) {
		return
	}
	origin := s.originFor(c, "")
	endBotCall, isBotCall := s.botCall(c, ch)
	if isBotCall {
		defer endBotCall()
	}
	switch err := s.relay.GoOn(ch, req.Seq, c.ID(), s.actorOf(c), origin, func(t string) error {
		err := s.wakeCheck(c, ch, t)
		if err == nil && isBotCall {
			s.noteBotWokenSession(c.App, ch, t)
		}
		return err
	}); {
	case errors.Is(err, relay.ErrNotAgents), errors.Is(err, relay.ErrGoneOn):
		s.error(w, r, err)
		return
	case err != nil:
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// EditGiven changes message seq of channel ch where it waits in the queues of the agents it
// was given to (satori.Backend; relay.EditGiven), as c may.
func (b satoriBackend) EditGiven(c satori.Caller, ch string, seq int64, old string, text *string) (int, error) {
	return b.s.relay.EditGiven(ch, seq, old, text, func(t string) error { return b.s.wakeCheck(b.s.callerAs(c), ch, t) })
}

// Unqueue takes back a command said in channel ch while it waits in its agent's queue
// (satori.Channels; relay.Unqueue), as c may.
func (b satoriBackend) Unqueue(c satori.Caller, ch, input string) (bool, error) {
	to, err := b.s.relay.Unqueue(ch, input, func(t string) error { return b.s.wakeCheck(b.s.callerAs(c), ch, t) })
	return to != "", err
}

func avatarRaw(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2*gate.MaxAvatarBytes))
	if err != nil {
		refuse(w, fault.AvatarTooLarge, "at most 2 MB")
		return nil, false
	}
	// As JSON: {"avatar": the image in base64, or a data: URL}.
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		var body struct {
			Avatar string `json:"avatar"`
		}
		if json.Unmarshal(data, &body) != nil {
			refuse(w, fault.BadRequest, "avatar: the image in base64")
			return nil, false
		}
		b64 := body.Avatar
		if strings.HasPrefix(b64, "data:") {
			_, b64, _ = strings.Cut(b64, ",")
		}
		if data, err = base64.StdEncoding.DecodeString(b64); err != nil {
			refuse(w, fault.BadRequest, "avatar: the image in base64")
			return nil, false
		}
	}
	return data, true
}

// avatarBody is the image a PUT of a face carries (the image itself, or JSON {"avatar": base64 or
// a data: URL}), made into a 128px face (gate.MakeAvatar); when it is not one it has answered.
func avatarBody(w http.ResponseWriter, r *http.Request) ([]byte, string, bool) {
	data, ok := avatarRaw(w, r)
	if !ok {
		return nil, "", false
	}
	img, v, err := gate.MakeAvatar(data)
	switch {
	case errors.Is(err, gate.ErrAvatarTooLarge):
		refuse(w, fault.AvatarTooLarge, "at most 2 MB")
		return nil, "", false
	case err != nil:
		refuse(w, fault.AvatarFormat, "a PNG, JPEG or WebP image")
		return nil, "", false
	}
	return img, v, true
}

// avatarBodyLarge is avatarBody producing both 128px and 512px images (gate.MakeAvatarLarge).
func avatarBodyLarge(w http.ResponseWriter, r *http.Request) ([]byte, []byte, string, bool) {
	data, ok := avatarRaw(w, r)
	if !ok {
		return nil, nil, "", false
	}
	small, large, v, err := gate.MakeAvatarLarge(data)
	switch {
	case errors.Is(err, gate.ErrAvatarTooLarge):
		refuse(w, fault.AvatarTooLarge, "at most 2 MB")
		return nil, nil, "", false
	case err != nil:
		refuse(w, fault.AvatarFormat, "a PNG, JPEG or WebP image")
		return nil, nil, "", false
	}
	return small, large, v, true
}

// ---- the agents a channel archived ----

// An agent taken out and archived (移出并归档) is remembered by the channel it left, with its
// name there (Nick as shown, Own its explicit nickname) and what woke it, so its 归档 lists it and one press brings it back to work there (kumo,
// 2026-11-27): its session out of the archive and in the channel again, in one step.

type archivedMember struct {
	At   int64         `json:"at"`
	Nick string        `json:"nick"`
	Own  string        `json:"own,omitempty"`
	On   []api.Trigger `json:"on,omitempty"`
}

func archivedKey(ch, member string) string { return "archived:" + ch + "/" + member }

func (s *Server) keepArchived(ch string, m channel.Member) {
	a := archivedMember{At: time.Now().UnixMilli(), Nick: m.Shown(), Own: m.Nick, On: m.On()}
	b, _ := json.Marshal(a)
	if err := s.st.Keep(archivedKey(ch, m.Member), string(b)); err != nil {
		s.logf("server: channel %s: keeping %s as archived: %v", ch, m.Member, err)
	}
}

// archivedOf are ch's archived agents whose sessions are still in the archive, newest first.
func (s *Server) archivedOf(ch string) []api.ChannelMember {
	kept, err := s.st.KeptUnder(archivedKey(ch, ""))
	if err != nil || len(kept) == 0 {
		return nil
	}
	type one struct {
		at int64
		m  api.ChannelMember
	}
	var all []one
	for k, v := range kept {
		var a archivedMember
		if v == "" || json.Unmarshal([]byte(v), &a) != nil {
			continue
		}
		member := strings.TrimPrefix(k, archivedKey(ch, ""))
		id, ok := s.sessionOf(member)
		if !ok || s.ch.In(ch, id) {
			continue
		}
		st, ok := s.knownState(id)
		if !ok {
			continue
		}
		am := api.ChannelMember{Member: member, Session: id, Nick: a.Nick, On: a.On, Agent: st.Agent, Status: st.Status, Cwd: st.Cwd, Computer: st.Computer, Node: st.Node, Name: s.sessionName(st)}
		am.Avatar = sessionFaceURL(st)
		all = append(all, one{a.At, am})
	}
	slices.SortFunc(all, func(a, b one) int { return cmp.Compare(b.at, a.at) })
	out := make([]api.ChannelMember, len(all))
	for i, o := range all {
		out[i] = o.m
	}
	return out
}

// memberRestore brings an archived agent of the channel back: its session out of the archive,
// in the channel again under its nick, woken as it was.
func (s *Server) memberRestore(w http.ResponseWriter, r *http.Request) {
	if s.nodeMembersAt(w, r, "archived") {
		return
	}
	c := callerOf(r)
	ch, st, err := s.seeingChannel(c, r.PathValue("id"))
	if err != nil {
		s.error(w, r, err)
		return
	}
	if err := s.inChannel(c, ch); err != nil {
		s.error(w, r, err)
		return
	}
	if !s.inPerson(c) {
		s.forbid(w, r, &access.Denied{What: "changing a channel's members", Need: access.NeedPerson})
		return
	}
	member, ok := s.memberArg(w, c, r)
	if !ok {
		return
	}
	var a archivedMember
	id, ok := s.sessionOf(member)
	if v := s.st.Kept(archivedKey(ch, member)); !ok || v == "" || json.Unmarshal([]byte(v), &a) != nil {
		refuse(w, fault.NoSuchMember, "not an agent this channel archived")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if s.far != nil && s.own != nil {
		if app := s.far.Far(id); app != "" && s.peerOwnership(app) {
			if err := s.own.SyncPeerNow(ctx, app, id); err != nil {
				s.logf("ownership: sync recoverable before restore %s/%s: %v", app, id, err)
			}
		}
	}
	if _, err := s.addAgent(ctx, c, ch, st, api.NewMember{Session: id, On: a.On, Nick: a.Own, FromArchive: true}); err != nil {
		s.error(w, r, err)
		return
	}
	if err := s.st.Keep(archivedKey(ch, member), ""); err != nil {
		s.logf("server: channel %s: forgetting %s as archived: %v", ch, member, err)
	} else if s.far.Far(id) != "" && s.own != nil {
		if err := s.own.OnFarRecoverableChanged(ctx, id); err != nil {
			s.logf("ownership: recoverable cleared %s in %s: %v", id, ch, err)
		}
	}
	if m, ok := s.memberRow(ch, member); ok {
		s.tellMembers(c, ch, fmt.Sprintf("@%s 加入了频道", m.Shown()), channel.Event{Type: "join", Member: m.Member, Nick: m.Shown(), Name: s.agentName(id)})
	}
	out, err := s.membersOf(c, ch)
	if err != nil {
		s.error(w, r, err)
		return
	}
	s.membersChanged()
	reply(w, http.StatusOK, out)
}

// callWords are the words that call session's agent in channel ch: Satori's <at
// id="agent:<session>" name/> (its name there), which calls whoever says it (an agent's plain
// "@name" calls no one; docs/inputs.md "@").
func (s *Server) callWords(ch, session string) string {
	return satori.String([]satori.Element{satori.Tag("at", []string{"id", s.agentID(session), "name", s.ch.ShownIn(ch, session)})})
}

// handWords are an agent's words text handed to the agent of session in channel ch: text, then
// its status tag naming that agent (<iridium:next …>…</iridium:next>), handing the next step to it
// (docs/channels.md "唤醒"); its summary, text's first words.
func (s *Server) handWords(ch, session, text string) string {
	wait := strings.Join(strings.Fields(text), " ")
	if r := []rune(wait); len(r) > 80 {
		wait = string(r[:80]) + "…"
	}
	return text + "\n" + satori.String([]satori.Element{{
		Type:     "iridium:next",
		Attrs:    []satori.Attr{{Key: "id", Value: s.agentID(session)}, {Key: "name", Value: s.ch.ShownIn(ch, session)}},
		Children: []satori.Element{satori.Text(wait)},
	}})
}
