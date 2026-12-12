package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/revive"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

// The sessions of agents another Iridium runs, and those this one runs for another
// (internal/sessions, docs/link.md "会话接口").

// wireSessions makes s.ss: this Iridium's own sessions, and those of the Iridiums connected
// (s.far says which); their states and drafts go to this one's pages as its own do.
func (s *Server) wireSessions() {
	local := localSessions{Manager: s.m, s: s}
	s.far = sessions.NewRouter(local)
	s.far.OnRemote = func(rm *sessions.Remote) {
		rm.Here = s.farHere
		rm.Caller = s.farCaller // usagewho.go
		rm.UsageHere = func(u *api.Usage) { s.farUsage(rm.App, u) }
		rm.Login = func(id string) string { r, _ := s.farOf(id); return r.Login }
		rm.SetArchived = s.farArchived
		rm.Takes = []string{sessions.TakesIr, sessions.TakesLinks} // withAgent, linkAgent; linkThere
		rm.Name = s.ownName
		// Its hello says its node ID, and this one's this one's: its app here renamed to it
		// where it is not yet (linkrename.go).
		rm.Node = s.self
		rm.OnHello = func(h sessions.Hello) error {
			s.stood(rm.App, &h, nil)
			return s.peerNode(rm.App, h.Node)
		}
		rm.OnConnect = func() { s.openPending(rm) }
		rm.OnState = func(key string, v json.RawMessage) {
			s.hub.Set(key, v)
			var st api.SessionState
			if strings.HasPrefix(key, "session:") && json.Unmarshal(v, &st) == nil && st.ID != "" {
				s.farState(st)
			}
		}
		rm.OnDraft = func(d api.DraftEvent) {
			switch {
			case d.Thinking:
				s.hub.Think(d.Session, d.Proc, d.N, d.At, d.Text)
			case d.Done:
				s.hub.Seal(d.Session, d.Proc, d.N)
			case d.Tool != nil:
				s.hub.DraftTool(d.Session, d.Proc, d.N, d.Tool.ID, d.Tool.Name, d.Text)
			default:
				s.hub.Draft(d.Session, d.Proc, d.N, d.Text)
			}
		}
	}
	s.ss = s.far
	s.feed = sessions.NewFeed(local)
	// A page asking for one first: made by where it is.
	provide := s.hub.Provide
	s.hub.Provide = func(key string) (any, bool) {
		if id, ok := strings.CutPrefix(key, "session:"); ok && s.far.Far(id) != "" {
			st, err := s.ss.State(id)
			return st, err == nil
		}
		if provide == nil {
			return nil, false
		}
		return provide(key)
	}
}

// farState takes st, the state of a session another Iridium runs as that one said it: kept; the
// list built again as what it shows of it changes; its name, changed there, the members
// read again; its face, changed there, drawn again.
func (s *Server) farState(st api.SessionState) {
	if s.relay != nil && s.far.Far(st.ID) == st.Node {
		s.relay.ObserveState(st)
	}
	s.keepFarState(st)
	// What the list shows of it (channelOf): built again as that changes, not at each state it
	// says in a turn.
	shown := struct {
		api.ChannelAgent
		Channel, Face string
	}{Channel: st.WorkChannel, Face: st.Face}
	shown.ShowSession(st.Session, st.WorkChannel)
	if was, ok := s.farListed.Swap(st.ID, shown); !ok || was != shown {
		s.m.PublishList()
	}
	name := st.AgentName
	if was, ok := s.farNamed.Swap(st.ID, name); ok && was != name {
		s.membersChanged()
		s.cardsChanged(false)
	}
	if was, ok := s.farFaced.Swap(st.ID, st.Face); ok && was != st.Face {
		s.cardsChanged(true)
	}
}

func (s *Server) sessionsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/link/sessions", s.linkSessions) // sessions.Path
}

// linkSessions is GET /v1/internal/link/sessions: another Iridium (A) that runs sessions for
// this one, by its own TOKEN alone, serving its calls of them till it hangs up.
func (s *Server) linkSessions(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	info, ok := s.gate().Endpoint(c.App)
	if c.agent || c.App == "" || c.Host() || !ok || info.Kind != gate.KindChannel || info.Type != linkAppType {
		forbid(w, errors.New("another Iridium's own TOKEN only"))
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(64 << 20)
	// Revive: once for each Iridium linked, the first time it connects past 0.2.107 (upgrade.go).
	if machine := r.Header.Get(revive.MachineHeader); machine != "" && s.st.Kept(reviveDone(c.App)) == "" {
		go s.reviveAt(c.App, machine)
	}
	// A failure logged once, till it is another (one refused as of another version dials again
	// and again: link's driveSessions).
	rm := s.far.Remote(c.App)
	if err := rm.Attach(r.Context(), &sessions.WS{C: ws}); err != nil && r.Context().Err() == nil {
		s.stood(c.App, nil, err)
		if was, _ := s.farSaid.Swap(c.App, err.Error()); was != err.Error() {
			s.logf("server: sessions of app %s: %v", c.App, err)
		}
	}
}

// ServeSessions serves link l's Iridium (B) its calls of the sessions this one runs for it.
func (x linkLocal) ServeSessions(ctx context.Context, l serverlink.Link, c sessions.Conn) error {
	s := x.s
	err := sessions.Serve(ctx, c, localSessions{Manager: s.m, s: s}, s.feed, s.hub, linkPeer{s: s, l: l}, s.self, s.logf)
	s.stood(l.App, nil, err)
	return err
}

// linkStand is how another Iridium's sessions connections with this one stand (either way: the
// one it dials here, Remote.Attach; the one this one dials there, sessions.Serve), as its app here
// shows it (api.App's Version, Old): its release, as its hello last said; Old, "peer" where it was
// refused as older (sessions.ErrPeerOld) or "here" where it refused this one (ErrHereOld), till a
// hello is taken.
type linkStand struct{ Version, Old string }

// stood keeps how app's sessions connection stands: its hello taken (h), or how it ended (err).
func (s *Server) stood(app string, h *sessions.Hello, err error) {
	if app == "" {
		return
	}
	v, _ := s.linkStood.Load(app)
	st, _ := v.(linkStand)
	switch {
	case h != nil:
		st = linkStand{Version: h.Version}
	case errors.Is(err, sessions.ErrPeerOld):
		st.Old = "peer"
	case errors.Is(err, sessions.ErrHereOld):
		st.Old = "here"
	default:
		return
	}
	// Changed, the pages read the apps again (Version, Old); a refused one dials again and again.
	if was, _ := s.linkStood.Swap(app, st); was != st {
		s.terminalsChanged()
		if was, _ := was.(linkStand); was.Version != st.Version && s.Updater != nil {
			s.Updater.Poke() // 同步更新: the release followed may have changed
		}
	}
}

// standOf is how app's sessions connections with this one stand (stood).
func (s *Server) standOf(app string) linkStand {
	v, _ := s.linkStood.Load(app)
	st, _ := v.(linkStand)
	return st
}

// linkPeer is B as this Iridium serves it (sessions.Peer).
type linkPeer struct {
	s *Server
	l serverlink.Link
}

// whose is how the sessions run for B are kept (session.DrivenKey: "<whose>/<B's ID for
// it>"), and the channels of B its turns' usage is for (TurnFor): linkWhose.
func (p linkPeer) whose() string { return linkWhose(p.l) }

// linkWhose is the Iridium of link l as what is of it here is kept: its app here, or the link
// where it is none (it shares nothing back).
func linkWhose(l serverlink.Link) string {
	if l.App != "" {
		return l.App
	}
	return "link:" + l.ID
}

// Owns: session id is run for B.
func (p linkPeer) Owns(id string) bool {
	return strings.HasPrefix(p.s.st.Kept(session.DrivenKey+id), p.whose()+"/")
}

// Joined: session id, one of this Iridium's own, put itself in a channel of B's (joinedKey).
func (p linkPeer) Joined(id string) bool { return p.s.st.Kept(joinedKey(p.whose(), id)) != "" }

// Drives: session id is run for B, or put itself in a channel of B's.
func (p linkPeer) Drives(id string) bool { return p.Owns(id) || p.Joined(id) }

// Theirs: turn of session id ("" the one it is at now), or its input input, is B's (relay.Whose,
// as a call's Ir).
func (p linkPeer) Theirs(id, turn, input string) bool {
	return p.s.relay.Whose(id, turn, input) == p.Ir()
}

// joinedKey keeps that session id of this Iridium's own put itself in a channel of whose's
// (linkPeer.whose; nodeMembersAt): this one lets that Iridium drive it (docs/link.md "加入"),
// till it is in none there (Close).
func joinedKey(whose, id string) string { return "joined:" + whose + "/" + id }

// From: B, as the app its words come by here (whose), with whose call c is at B (c.Who) the
// login of it they came from: the turn's use is counted to that one, under B (session.payer),
// its name and face kept for the usage page (keepUsageName, keepCallerFace). A call that says
// none (B knows no one's) is of the one whose call was given to session id last. The agent sees
// the tag it always has: "[link]".
func (p linkPeer) From(id string, c session.Call) string {
	whose := p.whose()
	// Written whole there ("<B>/<login>", docs/node.md "身份"): the login of B's app here, what
	// follows its node.
	who := strings.TrimPrefix(c.Who, whose+"/")
	if len(who) > 128 || strings.ContainsRune(who, '\x1f') {
		who = ""
	}
	if who == "" {
		return session.FromLogin(whose, p.s.st.LastLogin(id, whose), "link")
	}
	name := []rune(c.Name)
	p.s.keepUsageName(whose, who, string(name[:min(len(name), 64)]))
	p.s.keepCallerFace(p.l.ID, whose, who, c.Face)
	return session.FromLogin(whose, who, "link")
}

// callBy is call c for origin o (whose the turn it begins is here): its Who and Name, as another
// Iridium that runs the session counts its use (session.Call; the ID as Owner has it here).
func (s *Server) callBy(c session.Call, o *gate.Identity) session.Call {
	if o == nil || o.Login == unknownOrigin {
		return c
	}
	if !o.Web() && !o.Host() && o.Login != "" {
		c.Who, c.Name = s.loginID(o.App, o.Login), cmp.Or(o.Name, o.Login)
		return c
	}
	c.Who = o.ID()
	c.Name = cmp.Or(s.Tag(c.Who), o.Name, c.Who)
	return c
}

// drivenFor is whose session id is run for (linkPeer.whose: B as an app here, or the link where
// B is none), "" none.
func (s *Server) drivenFor(id string) string {
	if s.st == nil {
		return ""
	}
	whose, _, ok := strings.Cut(s.st.Kept(session.DrivenKey+id), "/")
	if !ok {
		return ""
	}
	return whose
}

// AskFor: B's person whose turn raised ask request of session id (askOriginOf: its input came
// from B, linkOrigin), as B named them (session.Call's Who); "" one not B's.
func (p linkPeer) AskFor(id, request string) string {
	o, ok := p.s.askOriginOf(id, request)
	if !ok || o.App != p.whose() {
		return ""
	}
	return o.Login
}

// Ir: B as a call's Ir here (session.Call): the link's ID.
func (p linkPeer) Ir() string { return p.l.ID }

// Open makes a session of what B is shared as o.Login, in no channel here, in the folder o.New.Cwd
// (within one shared with B: linkCwd) or the one the login was shared with, or finds again the
// one it asks to carry on: one driven for it before, or one that ran at this computer's executor
// for it (revive). Its ID here is what B is answered: one B named by an ID of its own before
// 0.2.108 (drivesKey) B knows by this one's from then on (B renames its records, openPending).
func (p linkPeer) Open(ctx context.Context, o sessions.Open) (string, error) {
	s, app := p.s, p.whose()
	off, ok := p.l.Offer(o.Login)
	if !ok {
		return "", fmt.Errorf("%w: %s is not shared", session.ErrBadRequest, o.Login)
	}
	here := ""
	if o.Resume != "" {
		switch h := s.st.Kept(drivesKey(app, o.Resume)); {
		case p.Owns(o.Resume):
			here = o.Resume
		case s.st.Kept(droveKey(o.Resume)) == app:
			// One B was done with (Close), back: B's again, if it is still here.
			if _, err := s.ss.State(o.Resume); err != nil {
				break
			}
			here = o.Resume
			if err := s.st.Keep(session.DrivenKey+here, app+"/"+here); err != nil {
				return "", err
			}
			if err := s.st.Keep(droveKey(here), ""); err != nil {
				return "", err
			}
			s.m.Refresh([]string{here})
			s.logf("server: session %s here runs for app %s again", here, app)
		case h != "" && h != o.Resume && p.Owns(h):
			here = h
			if err := s.st.Keep(session.DrivenKey+here, app+"/"+here); err != nil {
				return "", err
			}
			s.logf("server: session %s here, run for app %s as %s there: that one is told its ID here", here, app, o.Resume)
		case revive.RanFor(p.l.URL, o.Resume):
			if h, ok := s.reviveDrive(app, o.Resume, off, o.Resume); ok {
				here = h
			}
		}
		if here != "" {
			if _, err := s.ss.State(here); err != nil {
				here = ""
			}
		}
	}
	if here == "" && o.Only {
		return "", fmt.Errorf("%w: %s is no session run for it here", session.ErrNotFound, o.Resume)
	}
	if here == "" {
		var start api.NewSession
		if o.New != nil {
			start = *o.New
		}
		// In the folder B asks, if it is in one shared with B (linkShares); else the offer's.
		cwd := off.Cwd
		if start.Cwd != "" {
			dir, err := p.linkCwd(ctx, start.Cwd)
			if err != nil {
				return "", err
			}
			cwd = dir
		}
		// Started as one of this Iridium's own is (create: a role named, one B's people see here
		// as they list the roles, readsChoices), of the kind shared, in that folder at this
		// computer; nothing of B's place (its session, workspace, channel). Its name and card are
		// here, where it runs (docs/link.md).
		start.Agent, start.Computer, start.Cwd, start.ForChannel = api.Agent(off.Agent), gate.HostID, cwd, true
		start.Caller, start.Workspace, start.Members, start.Node, start.Text = "", 0, nil, "", ""
		host := caller{Identity: gate.HostIdentity}
		// Refused as a local add is (addAgent): what it was given is not dropped quietly.
		id, err := s.create(ctx, host, start)
		if err != nil {
			return "", err
		}
		here = id
		if err := s.st.Keep(session.DrivenKey+here, app+"/"+here); err != nil {
			return "", err
		}
		s.m.Refresh([]string{here})
		if name := o.Channel; name != "" {
			if err := s.patch(ctx, here, api.SessionPatch{Name: &name}); err != nil {
				s.logf("server: session %s run for app %s: its name: %v", here, app, err)
			}
		}
		s.logf("server: session %s here runs for app %s", here, app)
	}
	return here, nil
}

// Close: B has done with session id, one run for it: its agent stops; the session stays, B's no
// more. One of this Iridium's own (Joined), in none of B's channels now: B's to drive no more,
// its agent left as it is.
func (p linkPeer) Close(ctx context.Context, id string) error {
	if !p.Owns(id) && p.Joined(id) {
		return p.s.st.Keep(joinedKey(p.whose(), id), "")
	}
	if !p.Owns(id) {
		return session.ErrNotFound
	}
	if err := p.s.ss.Stop(ctx, id); err != nil && !errors.Is(err, session.ErrNotLive) {
		return err
	}
	// Whose it was, kept: B may bring it back (an agent archived in its channel, back: Open
	// with it as Resume).
	if err := p.s.st.Keep(droveKey(id), p.whose()); err != nil {
		return err
	}
	return p.s.st.Keep(session.DrivenKey+id, "")
}

// droveKey keeps whose session id was run for, B (linkPeer.whose), once B is done with it
// (Close): B's to carry on again (Open with it as Resume).
func droveKey(id string) string { return "drove:" + id }

// Choices: what a session of the login shared with B may be started with here, as this
// Iridium's own add menu has it for that kind.
func (p linkPeer) Choices(ctx context.Context, login string) (api.AgentChoices, error) {
	off, ok := p.l.Offer(login)
	if !ok {
		return api.AgentChoices{}, fmt.Errorf("%w: %s is not shared", session.ErrNotFound, login)
	}
	return p.s.choicesOf(ctx, caller{Identity: gate.HostIdentity}, off.Agent, true)
}

// PeerUsage: the usage here of B's own (its people, agents and bots' logins, and B as no one),
// as GET internal/usage?app=<B> has it: the rows counted to B or by it (Via), whatever session
// ran them (B is this link's: ask.Ir is not read); of those B names (ask.Only), theirs alone.
// ask.Channel, by channel: of B's channels (as TurnFor keeps them, "<whose>/<B's ID>"), named by
// B's IDs; the turns of no channel of B's are none of them (#1255).
func (p linkPeer) PeerUsage(_ context.Context, ask sessions.UsageAsk) (api.Usage, error) {
	pre := p.whose() + "/"
	var of store.UsageOf
	if ask.Channel != "" {
		of.Channel = pre + ask.Channel
	}
	byChannel := ask.By == "channel"
	if byChannel {
		ask.By, of.ByChannel = "", true
	}
	u, err := p.s.askedUsage(ask, of, p.whose())
	if err != nil || !byChannel {
		return u, err
	}
	rows := u.Rows[:0]
	for _, r := range u.Rows {
		if ch, ok := strings.CutPrefix(r.Day, pre); ok && ch != "" {
			r.Day = ch
			rows = append(rows, r)
		}
	}
	u.Rows, u.Channels = rows, nil
	return u, nil
}

var _ sessions.Peer = linkPeer{}
var _ serverlink.SessionsServer = linkLocal{}

// drivesKey is how a session this Iridium ran for B's session id (B's own ID for it, before
// 0.2.108) was kept: its ID here. Read by Open alone, when B asks for it by that ID (B renames
// it to this one's then). Delete once every Iridium is past 0.2.121.
func drivesKey(app, id string) string { return "drives:" + app + "/" + id }

// errLinkOld: the Iridium is not connected, or too old to run its agents for this one (409
// offline).
var errLinkOld = fmt.Errorf("%w: that Iridium is not connected, or too old for its agents to be added here", errOffline)
