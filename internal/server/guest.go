package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
)

// What a guest may do (docs/api.md "身份"; kumo, 2026-11-30): a guest login of this node, an app
// (its TOKEN and its logins: every one, kumo 2026-12-04), an agent in a turn one of them started.
// It sees only its channels (perms.go
// seenBy) and the people who share one with it; there it speaks, names and wakes the agents
// already in it, and answers the questions of turns it started itself. A guest login of this node
// acts there as a member besides (guestcan.go: its agents, their settings, the channel, a new
// channel in its folder group). None changes people, settings, invites anybody, runs a script or
// command line, browses files, uses a computer but its own (owncomputer.go) or answers a tool
// approval. Its turns use a credential only as one not a guest allows it each time.

// guestAnswers: an ask of kind a guest may answer (of a turn it started): a question.
// Not a tool approval or a plan (kumo, 2026-11-30: approving a plan lets the agent
// begin to act, as a tool approval does): those one not a guest answers, told where it was called.
func guestAnswers(kind string) bool { return kind == "question" }

// unattendedModes are the approval modes that ask nobody: an agent in one does what a guest
// login asks of it with no one asked (GuestState.Warn).
var unattendedModes = []string{"auto", "dontAsk", "bypassPermissions", "danger-full-access"}

// unknownOrigin is the login a turn is taken to be for when it is no one's (its agent began it,
// origin.go selfBegun) in a channel a guest enters, or joined by two guests: a guest
// one with no channels.
const unknownOrigin = "\x00unknown"

// errGuest: what a guest may not do.
var errGuest = &access.Denied{Reason: "not for a guest, an app or their agents"}

// grantable: channel id may be given to a guest: a channel (not an agent's session, whose state
// is the agent's record, its work everywhere).
func (s *Server) grantable(id string) bool {
	if s.ch == nil {
		return false
	}
	_, ok := s.ch.Channel(id)
	return ok
}

// enteredChannels are the channels c, a guest, enters.
func (s *Server) enteredChannels(c caller) []string {
	if c.Web() {
		t := s.loginAccessOf(c.Login)
		if len(t.guilds) == 0 {
			return t.channels
		}
		return s.channelsOf(t.guilds, t.channels)
	}
	if s.ch == nil {
		return nil
	}
	var out []string
	for _, x := range s.ch.Channels() {
		if s.entersHere(c, x.ID) {
			out = append(out, x.ID)
		}
	}
	return out
}

// channelsOf are the channels given one by one (chs) and those a guest may be given in
// folder groups guilds, each once.
func (s *Server) channelsOf(guilds []int64, chs []string) []string {
	out := slices.Clone(chs)
	if s.st == nil || s.ch == nil || len(guilds) == 0 {
		return out
	}
	assigned, err := s.st.Assignments()
	if err != nil {
		return out
	}
	for _, x := range s.ch.Channels() {
		if slices.Contains(guilds, assigned[x.ID].Workspace) && !slices.Contains(out, x.ID) {
			out = append(out, x.ID)
		}
	}
	return out
}

// seesUser: c may know of user id (a person's, a bot login's, an agent's: whole IDs; an app, a
// node, the host, by their IDs).
func (s *Server) seesUser(c caller, id string) bool {
	return s.userFilter(c)(id)
}

// userFilter checks the users visible to c in one request. Each channel's members are indexed
// once, stopping at the first match for a single lookup. An app (a bot, a node) is seen by its ID
// where one of its logins, or all of them, is among the people.
func (s *Server) userFilter(c caller) func(string) bool {
	if s.nonGuest(c) {
		return func(string) bool { return true }
	}
	channels := sync.OnceValue(func() []string { return s.enteredChannels(c) })
	agents, people, wholeApps, apps := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	everyone := false
	next := 0
	return func(id string) bool {
		if id == c.Login || id == c.App || id == c.ID() || c.Login != "" && id == s.loginID(c.App, c.Login) {
			return true
		}
		agent := ident.IsAgent(id)
		cover := coverOf(id)
		chs := channels()
		for {
			if agent && agents[id] || !agent && (everyone || people[id] || wholeApps[cover] || apps[id]) {
				return true
			}
			if next == len(chs) {
				return false
			}
			members, _ := s.ch.Members(chs[next])
			next++
			for _, m := range members {
				switch {
				case m.Agent():
					agents[m.Member] = true
				case m.Member == channel.Everyone:
					everyone = true
				default:
					people[m.Member] = true
					if strings.HasSuffix(m.Member, "/*") {
						wholeApps[m.Member] = true
					}
					if app, _, ok := s.appLoginOf(m.Member); ok {
						apps[app] = true
					}
				}
			}
		}
	}
}

// coverOf is the wildcard that covers user id ("<node>/<login>": "<node>/*"; a bot's login
// "<node>/<app>/<login>": "<node>/<app>/*"); "" for none.
func coverOf(id string) string {
	i := strings.LastIndex(id, "/")
	if i <= 0 {
		return ""
	}
	return id[:i] + "/*"
}

// wakeCheck: c may wake agent t, named or subscribed, by what it says in channel ch: one not a guest
// as it may use t's session; anyone else, an agent of a channel it sees (mayWake).
func (s *Server) wakeCheck(c caller, ch, t string) error {
	if s.nonGuest(c) {
		_, err := s.using(c, t)
		return err
	}
	if s.mayWake(c, ch, t) {
		return nil
	}
	return errGuest
}

// tellIn: an ask or error of session's agent is told in channel ch (docs/channels.md "提问"):
// each it is a member of, but of a channel with a guest in it (restricted)
// only one it was called in (or the one the input it works on came from), so that what it does
// elsewhere is not shown there.
func (s *Server) tellIn(session, ch string) bool {
	return !s.restricted(ch) || s.route.In(session, ch) || s.workingFor(session) == ch
}

// workingFor is the channel the input session's agent was handed last came from (handed, its
// injection): the call of it is made as the input is given, which may be after the agent asks.
func (s *Server) workingFor(id string) string {
	in := s.handed.now(id)
	if in == "" || s.st == nil {
		return ""
	}
	ch, _ := s.st.InjectionChannel(id, in)
	return ch
}

// sessionRoute: what a guest may do at /v1/internal/sessions/{id}/sub, beyond seeing or
// using id (sessionGuard): read it (not what its agent was given, its rules or presets) and add
// a file to it; an agent, all of its own session, and stop the turn of one beside it. The rest is
// a non-guest's.
func (s *Server) sessionRoute(c caller, method, id, sub string) error {
	if s.nonGuestAt(c, id) || c.session != "" && c.session == id {
		return nil
	}
	if s.guestOnSession(c, method, id, sub) {
		return nil
	}
	first, _, _ := strings.Cut(sub, "/")
	switch {
	case method == http.MethodGet || method == http.MethodHead:
		if slices.Contains([]string{"injections", "rules", "presets"}, first) {
			return errGuest
		}
		return nil
	case method == http.MethodPost && sub == "uploads":
		return nil
	case method == http.MethodPost && sub == "interrupt" && s.peers(c.session, id):
		return nil
	}
	return errGuest
}

// launchIn: c, a guest, is an agent starting session req (ir new, or a member it adds) into
// channel ch, the one it works for, which c enters; on this node (memberAdd).
func (s *Server) launchIn(c caller, ch string) bool {
	return c.byAgent() && c.session != "" && ch != "" && s.ch.In(ch, c.session) && s.entersHere(c, ch)
}

// launches: c, a guest, starts session req from its agent's session: only as a member it adds
// to the channel that agent works for, which c enters (memberAdd, launchIn). A session of its
// own (channel.create: a channel apart, kumo 2026-12-04; put into that channel before) a guest
// makes none, by its agent neither.
func (s *Server) launches(c caller, req *api.NewSession) bool {
	return req.Agent != "" && req.Members == nil && req.Caller == c.session && req.ForChannel
}

// mayAnswerAsGuest: c, a guest, answers ask request of session id: a person (no agent), a
// question (guestAnswers), of a turn it started itself, in a channel it sees.
func (s *Server) mayAnswerAsGuest(c caller, id, request string) error {
	if c.byAgent() || !guestAnswers(s.ss.AskKind(id, request)) {
		return &access.Denied{Reason: "a guest answers questions in person; a tool's or a plan's approval is for one not a guest"}
	}
	if o, ok := s.askOriginOf(id, request); !ok || o.App != c.App || o.Login != c.Login {
		return errGuest
	}
	for _, ch := range s.ch.Of(id) {
		if s.entersHere(c, ch) {
			return nil
		}
	}
	return errNoSession
}

// setGuest puts login id of this node in 访客模式 or takes it out, given folder groups guilds (a
// guest's; none for one not a guest), each a group there, and channels one by one: of those it
// has, the ones it keeps (more, each grantable, only where one channel is still given so: an
// agent's invite, joined). Warnings: the channels it enters whose agents run unattended.
func (s *Server) setGuest(id string, guest bool, guilds []int64, channels []string, more bool) (api.GuestState, error) {
	out := api.GuestState{Guest: guest, Guilds: []int64{}, Channels: []string{}}
	if !guest {
		guilds, channels = nil, nil
	}
	was := s.loginAccessOf(id)
	for _, g := range guilds {
		if !s.guildThere(g) {
			return out, fmt.Errorf("%w: %d: no such folder group", session.ErrBadRequest, g)
		}
		if !slices.Contains(out.Guilds, g) {
			out.Guilds = append(out.Guilds, g)
		}
	}
	for _, ch := range channels {
		if !more && !slices.Contains(was.channels, ch) {
			return out, fmt.Errorf("%w: %s: a channel is no longer given by itself (a folder group is); only those given before are kept", session.ErrBadRequest, ch)
		}
		if more && !s.grantable(ch) {
			return out, fmt.Errorf("%w: %s: not a channel a guest may enter (one of its own, not an agent's session)", session.ErrBadRequest, ch)
		}
		if !slices.Contains(out.Channels, ch) {
			out.Channels = append(out.Channels, ch)
		}
	}
	if ok, err := s.st.SetLoginGuest(id, guest); err != nil {
		return out, err
	} else if !ok {
		return out, errNoLogin
	}
	if err := s.st.SetLoginChannels(id, out.Channels); err != nil {
		return out, err
	}
	if err := s.st.SetLoginGuilds(id, out.Guilds); err != nil {
		return out, err
	}
	s.guestChanged(id)
	if guest {
		s.peopleFollow(id, was.channels, out.Channels)
	}
	s.publishList()
	s.terminalsChanged()
	out.Warn = s.unattended(s.channelsOf(out.Guilds, out.Channels))
	return out, nil
}

// guildThere: folder group g is there.
func (s *Server) guildThere(g int64) bool {
	if s.st == nil {
		return false
	}
	_, err := s.st.Workspace(g)
	return err == nil
}

var errNoLogin = errors.New("no such person of this node")

// People and entry agree (kumo, 2026-11-30). What a guest enters is its login_channels, the one
// source; a channel's people say who speaks there. Given a channel (the guest route, an invite), it
// is named among the channel's people if they do not take it in already (everyone, all of this
// node); a channel taken away, its name is taken out of them (the rest stay; one left with no
// people at all keeps the logins of this node, not everyone). The other way, one not a guest naming
// a guest among a channel's people gives it the channel; taking the name out takes it away
// (entriesFollow). Only its own name counts, never everyone or all of this node. Made not a guest,
// a login keeps no channels, its name where it is.

// peopleFollow names guest id among the people of the channels it was given (now, not
// before) and takes its name out of those taken away.
func (s *Server) peopleFollow(id string, before, now []string) {
	me := s.personID(id)
	for _, ch := range now {
		if !slices.Contains(before, ch) && !s.has(ch, s.self, id) {
			if err := s.ch.SetPeople(ch, append(s.ch.People(ch), me)); err != nil {
				s.logf("server: naming %s in %s: %v", id, ch, err)
			}
		}
	}
	for _, ch := range before {
		if slices.Contains(now, ch) {
			continue
		}
		if people := s.ch.People(ch); slices.Contains(people, me) {
			people = slices.DeleteFunc(people, func(p string) bool { return p == me })
			if len(people) == 0 {
				people = []string{ident.People(s.self)} // not everyone: no Bot
			}
			if err := s.ch.SetPeople(ch, people); err != nil {
				s.logf("server: taking %s out of %s: %v", id, ch, err)
			}
		}
	}
	s.membersChanged()
}

// guestPerson: people entry p names one guest login of this node, which its own name alone brings
// into a channel (everyone or all of this node do not); its ID.
func (s *Server) guestPerson(p string) (string, bool) {
	node, login, ok := ident.Login(p)
	if !ok || node != s.self {
		return "", false
	}
	if _, ok := s.gate().Endpoint(login); !ok || s.loginAccessOf(login).nonGuest {
		return "", false
	}
	return login, true
}

// coveredBy: people entry p is among people: named, or (not a guest) everyone or its app's all
// are.
func (s *Server) coveredBy(people []string, p string) bool {
	if slices.Contains(people, p) {
		return true
	}
	if _, ok := s.guestPerson(p); ok {
		return false
	}
	return slices.Contains(people, channel.Everyone) || slices.Contains(people, coverOf(p))
}

// entriesFollow: channel ch's people, before and after, were set by one not a guest in person:
// a guest login of this node named in them now (by its own name) enters ch, one no longer named
// does not.
func (s *Server) entriesFollow(ch string, before, after []string) {
	guest := s.guestPerson
	change := func(id string, in bool) {
		chs := slices.Clone(s.loginAccessOf(id).channels)
		if in == slices.Contains(chs, ch) || in && !s.grantable(ch) {
			return
		}
		if in {
			chs = append(chs, ch)
		} else {
			chs = slices.DeleteFunc(chs, func(x string) bool { return x == ch })
		}
		if err := s.st.SetLoginChannels(id, chs); err != nil {
			s.logf("server: %s's channels: %v", id, err)
		}
		s.guestChanged(id)
	}
	for _, p := range after {
		if id, ok := guest(p); ok && !slices.Contains(before, p) {
			change(id, true)
		}
	}
	for _, p := range before {
		if id, ok := guest(p); ok && !slices.Contains(after, p) {
			change(id, false)
		}
	}
	s.publishList()
}

// unattended are the agents of the channels chs in an approval mode that asks nobody
// (unattendedModes).
func (s *Server) unattended(chs []string) []api.GuestWarn {
	var out []api.GuestWarn
	for _, ch := range chs {
		name := ""
		if c, ok := s.ch.Channel(ch); ok {
			name = c.Name
		}
		for _, a := range s.ch.Agents(ch) {
			st, err := s.ss.State(a)
			if err != nil {
				continue
			}
			mode := st.Mode
			if mode == "" {
				if info, ok := agents.Get(st.Agent); ok {
					mode = info.Caps.DefaultMode
				}
			}
			if slices.Contains(unattendedModes, mode) {
				out = append(out, api.GuestWarn{Channel: ch, Name: name, Agent: st.Agent, Nick: s.ch.Shown(a), Mode: mode})
			}
		}
	}
	return out
}

// putGuest is PUT /v1/internal/apps/{app}/logins/{login}/guest ({app} this node; one not a
// guest): the login in 访客模式 or not, a guest's folder groups and channels. No login makes
// itself one (kumo, 2026-12-07: never meant; before, only the last not a guest could not).
func (s *Server) putGuest(w http.ResponseWriter, r *http.Request) {
	if !s.selfApp(w, r) {
		return
	}
	info, ok := s.gate().Find(r.PathValue("login"))
	if !ok || info.Kind != gate.KindPanel {
		refuse(w, http.StatusUnprocessableEntity, "no_such_login", "no such person of this node")
		return
	}
	var req api.SetGuest
	if !readJSON(w, r, &req) {
		return
	}
	c := callerOf(r)
	if req.Guest && c.Web() && c.Login == info.ID {
		refuse(w, http.StatusConflict, "own_guest", "a login does not make itself a guest")
		return
	}
	st, err := s.setGuest(info.ID, req.Guest, req.Guilds, req.Channels, false)
	if err != nil {
		if errors.Is(err, errNoLogin) {
			refuse(w, http.StatusUnprocessableEntity, "no_such_login", err.Error())
			return
		}
		s.fault(w, err)
		return
	}
	s.logf("server: %s made %s guest %v (%d folder groups, %d channels)", c.Name, info.Name, st.Guest, len(st.Guilds), len(st.Channels))
	reply(w, http.StatusOK, st)
}

// inviteSlot is what an invite keeps for the login that takes it (webapp.Invite.Perms): whether
// it is a guest, and a guest's folder groups and channels. One that does not say, or says it
// badly, makes a guest with nothing (as one taken from before 2026-11-30 said less than all).
type inviteSlot struct {
	Guest    bool     `json:"guest"`
	Guilds   []int64  `json:"guilds,omitempty"`
	Channels []string `json:"channels,omitempty"`
}

// slotOf is the slot for a login, a guest or not, with folder groups and channels: a guest's
// groups each there, its channels each grantable (a person's invite gives none: invite; an
// agent's, the one it was called in).
func (s *Server) slotOf(guest bool, guilds []int64, channels []string) (inviteSlot, error) {
	if !guest {
		return inviteSlot{}, nil
	}
	slot := inviteSlot{Guest: true, Guilds: []int64{}, Channels: []string{}}
	for _, g := range guilds {
		if !s.guildThere(g) {
			return slot, fmt.Errorf("%w: %d: no such folder group", session.ErrBadRequest, g)
		}
		if !slices.Contains(slot.Guilds, g) {
			slot.Guilds = append(slot.Guilds, g)
		}
	}
	for _, ch := range channels {
		if !s.grantable(ch) {
			return slot, fmt.Errorf("%w: %s: not a channel a guest may enter", session.ErrBadRequest, ch)
		}
		if !slices.Contains(slot.Channels, ch) {
			slot.Channels = append(slot.Channels, ch)
		}
	}
	return slot, nil
}

// readSlot is what invite blob b says; none or bad: a guest with no channels.
func readSlot(b []byte) inviteSlot {
	var slot struct {
		Guest    *bool    `json:"guest"`
		Guilds   []int64  `json:"guilds"`
		Channels []string `json:"channels"`
	}
	if json.Unmarshal(b, &slot) != nil || slot.Guest == nil || *slot.Guest {
		return inviteSlot{Guest: true, Guilds: slot.Guilds, Channels: slot.Channels}
	}
	return inviteSlot{}
}

// inviteChannels are the channels an agent's invite need (of session) offers a guest: the
// one it was called in, if a guest may enter it.
func (s *Server) inviteChannels(session string) []string {
	if ch := s.route.Current(session); ch != "" && s.grantable(ch) {
		return []string{ch}
	}
	return nil
}

// nonGuestOnly lets h through for one not a guest only.
func (s *Server) nonGuestOnly(h http.HandlerFunc) http.HandlerFunc { return s.nonGuestOr(nil, h) }

// nonGuestOr lets h through for one not a guest, or for a guest that ok says may (nil: none).
// Another Iridium's, refused a channel of this one's: errNotShared, why.
func (s *Server) nonGuestOr(ok func(c caller, r *http.Request) bool, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c := callerOf(r); !s.nonGuest(c) && (ok == nil || !ok(c, r)) {
			if s.isLinkCaller(c) && strings.HasPrefix(r.URL.Path, "/v1/internal/channels/") {
				s.error(w, errNotShared)
				return
			}
			s.error(w, errGuest)
			return
		}
		h(w, r)
	}
}

// errNotShared: another Iridium asked of a channel here its link does not share, or of none (the
// same words: whether a channel not shared is there is not told; kumo #895, #900).
var errNotShared = &access.Denied{Reason: "this channel is not shared with your Iridium's Link, or there is none"}

// itselfOrLinked: c is the agent the request's path value param names (itself), or another
// Iridium's and it names an agent of a channel its link shares (nonGuestAt): its card.
func (s *Server) itselfOrLinked(param string) func(c caller, r *http.Request) bool {
	itself := s.itself(param)
	return func(c caller, r *http.Request) bool {
		if itself(c, r) {
			return true
		}
		id, ok := s.sessionOf(r.PathValue(param))
		return ok && s.nonGuestAt(c, id)
	}
}

// itself: c is an agent and the request's path value param names its own session (its id, the
// member it is, its name, or "self").
func (s *Server) itself(param string) func(c caller, r *http.Request) bool {
	return func(c caller, r *http.Request) bool {
		v := strings.TrimPrefix(r.PathValue(param), "@")
		return c.session != "" && (v == "self" || v == c.session || v == ident.AgentOf(s.self, c.session) || s.ch != nil && s.ch.Name(c.session) != "" && strings.EqualFold(v, s.ch.Name(c.session)))
	}
}

// launching: c is an agent, which may add a new agent to the channel it works for (memberAdd
// checks the rest: launchIn).
func (s *Server) launching(c caller, _ *http.Request) bool { return c.byAgent() }

// anAgent: c is an agent (its own memories), or of another Iridium asking of an agent of a
// channel its link shares (ownMemory).
func (s *Server) anAgent(c caller, r *http.Request) bool { return c.byAgent() || s.ownMemory(c, r) }

// ownMemory: c is an agent asking of its own memories or those of a session it shares a channel
// with, or another Iridium's asking of an agent of a channel its link shares (nonGuestAt); not a
// role's.
func (s *Server) ownMemory(c caller, r *http.Request) bool {
	q := r.URL.Query()
	return q.Get("role") == "" && (c.byAgent() || s.nonGuestAt(c, q.Get("session")))
}

// seesID: c sees session (or channel) id.
func (s *Server) seesID(c caller, id string) bool {
	st, err := s.ss.State(id)
	return err == nil && s.seenBy(c, st.Session)
}

// guestAround: id is a channel a guest enters, or a session that is a member of one.
func (s *Server) guestAround(id string) bool {
	if s.guestIn(id) {
		return true
	}
	return s.ch != nil && slices.ContainsFunc(s.ch.Of(id), s.guestIn)
}

// sharedApps is of the public list l what c, a guest or another Iridium, may know of: every
// computer whole, whose it is too (kumo #4726: one is used in its users' turns alone, never
// hidden); of the others, itself and those who share a channel with it (seesUser).
func (s *Server) sharedApps(c caller, l api.Apps) api.Apps {
	sees := s.userFilter(c)
	out := api.Apps{Apps: []api.App{}, Logins: []api.Login{}, Invites: []api.PendingInvite{}}
	for _, a := range l.Apps {
		// Whom a computer is shared with (logins of this node): those c sees; its owner in person
		// all (it puts the whole list back).
		if !(webPerson(c) && a.Owner != nil && a.Owner.ID == c.Login) {
			a.Users = slices.DeleteFunc(slices.Clone(a.Users), func(id string) bool { return !sees(s.personID(id)) })
		}
		if a.Web || a.Host || a.Computer != nil || a.Type == api.TypeComputer || sees(a.ID) {
			out.Apps = append(out.Apps, a)
		}
	}
	for _, lg := range l.Logins {
		if sees(s.loginID(lg.App, lg.ID)) {
			out.Logins = append(out.Logins, lg)
		}
	}
	return out
}

// lookupAs is the path of file ref of session id for c: a file link (any session's) to one not
// not a guest only if it was attached in id or by an agent of id's channel, so that a link's id
// learned elsewhere does not reach a file through a channel c enters.
func (s *Server) lookupAs(c caller, id, ref string) (string, error) {
	// Another Iridium's people and agents: a file link a message of the channel shared with it
	// names or carries, as it reads them (docs/node.md "消息里的文件"); nothing else here.
	if s.isLinkCaller(c) {
		if !files.IsLink(ref) {
			// A file such a message carries (uploaded with it): by the session it is of.
			if at, ok := s.carriedIn(id, ref); ok {
				return s.files.Lookup(at, ref)
			}
			return "", files.ErrNoRef
		}
		// Named in its words (ir:<id>), or carried as its file (attached by path: a link too).
		if _, carried := s.carriedIn(id, ref); !carried && !s.namedIn(id, ref) {
			return "", files.ErrNoRef
		}
		return s.files.Lookup(id, ref)
	}
	if !s.nonGuest(c) {
		if at, link := s.files.LinkSession(ref); link && at != id && (s.ch == nil || !slices.Contains(s.ch.Agents(id), at)) {
			return "", files.ErrNoRef
		}
	}
	return s.files.Lookup(id, ref)
}

// handed is, by session, the input its agent was handed last in the turn going on: told
// (session.NoticeTaken) before the input is sent, so before anything the agent writes for it;
// none once its turn is over. Kept as the notices come, not after Satori's queue.
type handed struct {
	mu sync.Mutex
	of map[string]string
}

// notice is the Manager's notice n (Manager.Watch: told as it happens).
func (h *handed) notice(n session.Notice) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch n.Kind {
	case session.NoticeTaken:
		if h.of == nil {
			h.of = map[string]string{}
		}
		h.of[n.Session] = n.Text
	case session.NoticeTurnEnd, session.NoticeEnded:
		delete(h.of, n.Session)
	}
}

func (h *handed) now(session string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.of[session]
}

// draftsFor is a stream's draft filter for c, a guest: of each draft (an agent's message
// being written) only what the channel it enters will show of it once said: its words, as the
// message written there; not a call's input (the channel shows a step, not that). Whether a
// draft is told in such a channel is decided at its first piece, once: the turn's input the
// agent was handed last (handed) came from that channel (its injection, kept before the input is
// sent), which is where what it writes for it is said (calls.answering). Not known then (a turn
// it began itself, a restart since, an input of its own session), no draft: the message comes
// whole as it is said.
func (s *Server) draftsFor(c caller) func(api.DraftEvent) bool {
	type at struct {
		proc, n int
		ok      bool
	}
	var mu sync.Mutex
	latest := map[string]at{}
	return func(d api.DraftEvent) bool {
		if d.Tool != nil {
			return false
		}
		// What it thinks: as its record, to one who sees the session itself, not to one only told
		// its words in a channel. Kept apart from its words' drafts (N counts each its own).
		key := d.Session
		if d.Thinking {
			key = "think:" + d.Session
		}
		mu.Lock()
		defer mu.Unlock()
		if a, ok := latest[key]; ok && a.proc == d.Proc && a.n == d.N {
			return a.ok
		}
		ok := s.seesID(c, d.Session) || (!d.Thinking && s.draftToldIn(c, d.Session))
		latest[key] = at{d.Proc, d.N, ok}
		return ok
	}
}

// draftToldIn: what session's agent writes now is said in a channel c enters (draftsFor).
func (s *Server) draftToldIn(c caller, id string) bool {
	ch := s.workingFor(id)
	return ch != "" && s.ch != nil && s.ch.In(ch, id) && s.entersHere(c, ch)
}

// watchesNeeds: c's stream carries "needs": a person who manages (all of them, needsFor), or one
// a guest or an app (its own turns' questions alone, needsFor).
func (s *Server) watchesNeeds(c caller) bool { return s.panel(c) || !s.nonGuest(c) && !c.byAgent() }
