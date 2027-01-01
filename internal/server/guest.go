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
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// What a guest may do (docs/access.md "成员"; kumo, 2026-11-30): a guest login of this node, an app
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

// unknownOrigin is the login a turn is taken to be for when it is no one's (its agent began it,
// origin.go selfBegun) in a channel a guest enters, or joined by two guests: a guest
// one with no channels.
const unknownOrigin = "\x00unknown"

// errGuest: what a guest may not do.
var errGuest = &access.Denied{Need: access.NeedBash}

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
	if s.ch == nil {
		return nil
	}
	assigned, err := s.st.Assignments()
	if err != nil {
		s.logf("server: folder grants: %v", err)
		return nil
	}
	var out []string
	for _, x := range s.ch.Channels() {
		if s.enters(c, x.ID, func() (int64, bool) { g := assigned[x.ID].Workspace; return g, g != 0 }) {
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
	if s.hasAll(c) {
		return func(string) bool { return true }
	}
	admin := s.manager(c)
	channels := sync.OnceValue(func() []string { return s.enteredChannels(c) })
	agents, people, wholeApps, apps := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	everyone := false
	next := 0
	return func(id string) bool {
		if admin && ident.IsPerson(id) || id == c.Login || id == c.App || id == c.ID() || c.Login != "" && id == s.loginID(c.App, c.Login) {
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
				case m.Agent() || ident.IsAgent(m.Member):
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

// coverOf is the wildcard that covers person id ("<node>/<login>": "<node>/*"); "" for none.
func coverOf(id string) string {
	if n := ident.Node(id); n != "" {
		return ident.People(n)
	}
	return ""
}

// wakeCheck: c may wake agent t, named or subscribed, by what it says in channel ch: one with
// Bash and every group as it may use t's session; anyone else, an agent of a channel it sees
// (mayWake).
func (s *Server) wakeCheck(c caller, ch, t string) error {
	if s.nonGuest(c) && s.hasAll(c) {
		if _, err := s.using(c, t); err != nil {
			return err
		}
		return s.mayWakeKind(c, t)
	}
	if s.mayWake(c, ch, t) {
		return s.mayWakeKind(c, t)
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
		return &access.Denied{What: "answering this ask", Need: access.NeedBash, Rule: "without it, a person answers questions in person, not a tool's or a plan's approval"}
	}
	if o, ok := s.askOriginOf(id, request); !ok || !s.ownTurn(o, c) {
		return errGuest
	}
	for _, ch := range s.ch.Of(id) {
		if s.entersHere(c, ch) {
			return nil
		}
	}
	return errNoSession
}

// ownTurn: a turn of o is c's own: c's person's, or for a Bot its creator's, whose each turn it
// begins is (originFor).
func (s *Server) ownTurn(o gate.Identity, c caller) bool {
	if s.isOrigin(o, c) {
		return true
	}
	owner, ok := s.botOwnerIdentity(c.App)
	return ok && c.Bot && !c.byAgent() && o.App == owner.App && o.Login == owner.Login
}

// guildThere: folder group g is there.
func (s *Server) guildThere(g int64) bool {
	if s.st == nil {
		return false
	}
	_, err := s.st.Workspace(g)
	return err == nil
}

// guestPerson: people entry p names one guest login of this node, which its own name alone brings
// into a channel (everyone or all of this node do not); its ID.
func (s *Server) guestPerson(p string) (string, bool) {
	node, login, ok := ident.Login(p)
	if !ok || node != s.self {
		return "", false
	}
	if _, ok := s.gate().Endpoint(login); !ok || !s.guestLogin(login) {
		return "", false
	}
	return login, true
}

// coveredBy: people entry p is among people: named, or (not a guest nor a Bot, in by name alone)
// everyone or its app's all are.
func (s *Server) coveredBy(people []string, p string) bool {
	if slices.Contains(people, p) {
		return true
	}
	if _, ok := s.guestPerson(p); ok {
		return false
	}
	if ident.KindOf(p) == ident.Bot {
		return false
	}
	return slices.Contains(people, channel.Everyone) || slices.Contains(people, coverOf(p))
}

// An approved invitation stores the exact host grant. A channel selected
// on an agent's request becomes explicit membership when the login joins.
// HarnessSet keeps an explicit empty harness slice ([]) distinct from an
// omitted nil slice on legacy invites when the slot round-trips through JSON.
type inviteSlot struct {
	store.Access
	HarnessSet bool            `json:"harnessSet,omitempty"`
	Channels   []string        `json:"channels,omitempty"`
	By         string          `json:"by,omitempty"`
	Peers      []api.PeerGrant `json:"peers,omitempty"`
}

func (s *Server) slotOf(c caller, a store.Access, channels []string) (inviteSlot, error) {
	var slot inviteSlot
	memberWrite := a.Harness != nil
	if (a.All || (!memberWrite && (a.Admin || a.Bash))) && (len(a.Guilds) > 0 || len(channels) > 0) {
		return slot, fmt.Errorf("%w: give all-group access or specific groups", session.ErrBadRequest)
	}
	by := s.canHost(c)
	if memberWrite {
		if err := s.checkHarness(&a, nil); err != nil {
			return slot, err
		}
		a.ShareLink = a.Admin
	}
	if err := s.checkGrant(&a, by, s.isMasterCaller(c), nil, memberWrite); err != nil {
		return slot, err
	}
	slot.Access = a
	slot.HarnessSet = memberWrite
	for _, ch := range channels {
		if !by.All && !s.entersHere(c, ch) {
			return slot, &access.Denied{What: "inviting to channel " + ch, Need: access.NeedUser, Rule: "or entering that channel"}
		}
		if !s.grantable(ch) {
			return slot, fmt.Errorf("%w: %s: not a channel", session.ErrBadRequest, ch)
		}
		if !slices.Contains(slot.Channels, ch) {
			slot.Channels = append(slot.Channels, ch)
		}
	}
	return slot, nil
}

func readSlot(b []byte) inviteSlot {
	var slot inviteSlot
	if len(b) != 0 && json.Unmarshal(b, &slot) != nil {
		return inviteSlot{}
	}
	if slot.HarnessSet && slot.Harness == nil {
		slot.Harness = []string{}
	}
	return slot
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
				s.error(w, r, errNotShared)
				return
			}
			s.error(w, r, errGuest)
			return
		}
		h(w, r)
	}
}

// errNotShared: another Iridium asked of a channel here its link does not share, or of none (the
// same words: whether a channel not shared is there is not told; kumo #895, #900).
var errNotShared = &access.Denied{Need: access.NeedShared, Rule: "or there is no such channel"}

// itselfOrLinked: c is the agent the request's path value param names (itself), or another
// Iridium's and it names an agent of a channel its link shares (nonGuestAt): its card.
func (s *Server) itselfOrLinked(param string) func(c caller, r *http.Request) bool {
	itself := s.itself(param)
	return func(c caller, r *http.Request) bool {
		if itself(c, r) {
			return true
		}
		who := r.PathValue(param)
		if id, ok := s.sessionOf(who); ok {
			return s.nonGuestAt(c, id)
		}
		if app, rest, remote := s.remoteID(who); remote && strings.HasPrefix(rest, ident.AgentPrefix) && s.forwardsForTurnOrWeb(c) {
			return s.readsShared(c, app) == nil
		}
		return false
	}
}

// itself: c is an agent and the request's path value param names its own session (its id, the
// member it is, its name, or "self").
func (s *Server) itself(param string) func(c caller, r *http.Request) bool {
	return func(c caller, r *http.Request) bool {
		v := strings.TrimPrefix(r.PathValue(param), "@")
		return c.session != "" && (v == "self" || v == c.session || v == s.agentID(c.session) || v == ident.AgentOf(s.self, c.session) || s.ch != nil && s.ch.Name(c.session) != "" && strings.EqualFold(v, s.ch.Name(c.session)))
	}
}

// launching: c is an agent, which may add a new agent to the channel it works for (memberAdd
// checks the rest: launchIn).
func (s *Server) launching(c caller, _ *http.Request) bool { return c.byAgent() }

// seesID: c sees session (or channel) id.
func (s *Server) seesID(c caller, id string) bool {
	st, err := s.saidState(id)
	return err == nil && s.seenBy(c, st.Session)
}

// The connection list already excludes private computers. Scope the remaining
// login details and Bot entries to the caller's channels.
func (s *Server) sharedApps(c caller, l api.Apps) api.Apps {
	sees := s.userFilter(c)
	out := api.Apps{Apps: []api.App{}, Logins: []api.Login{}, Invites: []api.PendingInvite{}}
	// receivedView already intersected the node's offers with this login's grant.
	// An offered agent need not have joined one of the caller's channels yet.
	shared := make(map[string][]string)
	for _, a := range l.Apps {
		if a.LinkGrant != nil && (a.Received != nil || len(a.Shares) > 0) {
			shared[a.ID] = a.Shares
		}
		// Whom a computer is shared with (logins of this node): those c sees; its owner in person
		// all (it puts the whole list back).
		if !(webPerson(c) && a.Owner != nil && a.Owner.ID == c.Login) {
			a.Users = slices.DeleteFunc(slices.Clone(a.Users), func(id string) bool { return !sees(s.personID(id)) })
		}
		if a.Web || a.Host || a.Computer != nil || a.Type == api.TypeComputer || a.Received != nil || a.LinkGrant != nil && (a.LinkGrant.All || len(a.LinkGrant.Guilds) > 0 || len(a.Shares) > 0) || sees(a.ID) {
			out.Apps = append(out.Apps, a)
		}
	}
	for _, lg := range l.Logins {
		if sees(s.loginID(lg.App, lg.ID)) || lg.ApprovedAt > 0 && slices.Contains(shared[lg.App], lg.ID) {
			out.Logins = append(out.Logins, lg)
		}
	}
	return out
}

// lookupAs is the path of file ref of session id for c: a file link (any session's) to one
// without all-group access only if it was attached in id, by an agent of id's channel, or
// carried/named by a message in id, so that a link's id learned elsewhere does not reach a file
// through a channel c enters. A non-link file carried by an agent's message in channel id resolves
// through that agent's session.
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
	if !s.hasAll(c) {
		if at, link := s.files.LinkSession(ref); link && at != id &&
			(s.ch == nil || !slices.Contains(s.ch.Agents(id), at) && !s.channelHasLink(id, ref)) {
			return "", files.ErrNoRef
		}
	}
	p, err := s.files.Lookup(id, ref)
	if err != nil && !files.IsLink(ref) && errors.Is(err, files.ErrNoRef) {
		if at, ok := s.channelFileSession(id, ref); ok && at != id {
			return s.files.Lookup(at, ref)
		}
	}
	return p, err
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

// Each non-agent stream receives only its own filtered needs.
func (s *Server) watchesNeeds(c caller) bool { return !c.byAgent() }
