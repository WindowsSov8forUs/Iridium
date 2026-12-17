package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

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
		rm.Actor = s.linkActor
		rm.OnAccess = func(a api.LinkAccess) {
			if len(a.Offered) > 0 {
				var logins []api.PairLogin
				for _, login := range a.Offered {
					logins = append(logins, api.PairLogin{ID: login, Name: login})
				}
				if err := s.pairLogins(rm.App, api.Need{Pair: &api.PairRequest{Logins: logins}}); err != nil {
					s.logf("server: offered agents: %v", err)
				}
			}
			s.receiveLinkAccess(rm.App, a)
			s.watching.again(rm.App)
			s.atsChanged()
			s.unreadSoon()
			s.terminalsChanged()
		}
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
		rm.OnConnect = func() {
			s.openPending(rm)
			s.publishNodeRows()
			s.warmRemoteWatchers(rm.App)
		}
		rm.OnState = func(key string, v json.RawMessage) {
			kind, id, _ := strings.Cut(key, ":")
			s.farSaved.updates.RLock()
			defer s.farSaved.updates.RUnlock()
			if (kind == "session" || kind == "context") && s.far.Far(id) != rm.App {
				return
			}
			s.hub.Set(key, v)
			var st api.SessionState
			if kind == "session" && json.Unmarshal(v, &st) == nil && st.ID == id && id != "" {
				s.farState(st)
			}
		}
		rm.OnDraft = s.hub.PushDraft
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
	mux.HandleFunc("POST /v1/internal/link/continuation", s.continuationResult)
}

// linkSessions is GET /v1/internal/link/sessions: another Iridium (A) that runs sessions for
// this one, by its own TOKEN alone, serving its calls of them till it hangs up.
func (s *Server) linkSessions(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	info, ok := s.gate().Endpoint(c.App)
	if c.agent || c.App == "" || c.Host() || !ok || info.Kind != gate.KindChannel || info.Type != linkAppType {
		s.forbid(w, r, errLinkToken)
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sessions.BinaryProtocol}})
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
	if err := rm.Attach(r.Context(), sessions.NewWS(ws)); err != nil && r.Context().Err() == nil {
		s.stood(c.App, nil, err)
		if was, _ := s.farSaid.Swap(c.App, err.Error()); was != err.Error() {
			s.logf("server: sessions of app %s: %v", c.App, err)
		}
	}
}

// ServeSessions serves link l's Iridium (B) its calls of the sessions this one runs for it.
func (x linkLocal) ServeSessions(ctx context.Context, l serverlink.Link, c sessions.Conn) error {
	s := x.s
	peer := linkPeer{s: s, l: l}
	local := localSessions{Manager: s.m, s: s, allowsRole: func(r store.Role) bool { return linkOffersAgent(peer.now(), r.Agent) }}
	err := sessions.Serve(ctx, c, local, s.feed, s.hub, peer, s.self, s.logf)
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

// whose is how the sessions B holds here are kept (heldKey: "held:<whose>/<session>"), and the
// channels of B its turns' usage is for (TurnFor): linkWhose.
func (p linkPeer) whose() string { return linkWhose(p.l) }

// linkWhose is the Iridium of link l as what is of it here is kept: its app here, or the link
// where it is none (it shares nothing back).
func linkWhose(l serverlink.Link) string {
	if l.App != "" {
		return l.App
	}
	return "link:" + l.ID
}

// Drives: session id is held by B (started here for B, or put into a channel of B's).
func (p linkPeer) Drives(id string) bool { return p.now().On && p.s.heldBy(p.whose(), id) }

// Theirs: turn of session id ("" the one it is at now), or its input input, is B's (relay.Whose,
// as a call's Ir).
func (p linkPeer) Theirs(id, turn, input string) bool {
	return p.s.relay.Whose(id, turn, input) == p.Ir()
}

// heldKey keeps that linked Iridium whose holds session id here ("held:<id>/<whose>").
func heldKey(id, whose string) string { return session.HeldKeyOf(id, whose) }

func (s *Server) heldValue(whose, id string) (forPeer, ok bool) {
	if s.st == nil || whose == "" || id == "" {
		return false, false
	}
	return session.ParseHeldValue(s.st.Kept(heldKey(id, whose)))
}

func (s *Server) heldBy(whose, id string) bool {
	_, ok := s.heldValue(whose, id)
	return ok
}

func (s *Server) wasPeerDriven(id string) bool {
	if s.st == nil || id == "" {
		return false
	}
	rows, _ := s.st.KeptUnder("drove:" + id + "/")
	return len(rows) > 0
}

// joinHeldValue is the held value for session id when it joins or is attached to another linked
// Iridium's channel: peer-started if id is (or was) peer-started, else HeldOwn.
func (s *Server) joinHeldValue(id string) string {
	if _, forPeer := s.holdersOf(id); forPeer || s.wasPeerDriven(id) {
		return session.HeldPeer
	}
	return session.HeldOwn
}

// holdersOf are the linked Iridiums (linkPeer.whose, sorted) that currently hold session id, and
// whether id was started for a linked Iridium (forPeer).
func (s *Server) holdersOf(id string) (out []string, forPeer bool) {
	if s.st == nil || id == "" {
		return nil, false
	}
	prefix := session.HeldPrefix(id)
	rows, _ := s.st.KeptUnder(prefix)
	for k, v := range rows {
		whose := strings.TrimPrefix(k, prefix)
		if peer, ok := session.ParseHeldValue(v); ok && whose != "" {
			out = append(out, whose)
			if peer {
				forPeer = true
			}
		}
	}
	slices.Sort(out)
	return out, forPeer
}

// remoteHolder is the linked Iridium (linkPeer.whose) a peer-started session id (in no local
// channel here) defaults to at rest or for a turn no input began: its sole holder, or the holder
// that gave it input last. "" when id is this node's own session or no holder matches.
func (s *Server) remoteHolder(id string) string {
	if s.ch != nil && len(s.ch.Of(id)) > 0 {
		return ""
	}
	hs, forPeer := s.holdersOf(id)
	if !forPeer || len(hs) == 0 {
		return ""
	}
	if len(hs) == 1 {
		return hs[0]
	}
	if o, ok := s.keptOriginOf(lastOriginKey(id)); ok && slices.Contains(hs, o.App) {
		return o.App
	}
	return ""
}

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
	_, c.Limited = s.linkPerson(*o)
	if !o.Web() && !o.Host() && o.Login != "" {
		c.Who, c.Name = s.loginID(o.App, o.Login), cmp.Or(o.Name, o.Login)
		return c
	}
	c.Who = o.ID()
	c.Name = cmp.Or(s.Tag(c.Who), o.Name, c.Who)
	return c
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

// Reports: the turn whose held call the turn session id's agent began itself reports on
// (reportsOn), told to B with its start.
func (p linkPeer) Reports(id, turn string) string { return p.s.reportsOn(id, turn) }

// Ir: B as a call's Ir here (session.Call): the link's ID.
func (p linkPeer) Ir() string { return p.l.ID }

func (p linkPeer) offerFor(kind api.Agent, login string) (serverlink.Offer, bool) {
	if login != "" {
		return p.now().Offer(login)
	}
	for _, o := range p.now().Offered {
		if api.Agent(o.Agent) == kind {
			return o, true
		}
	}
	return serverlink.Offer{}, false
}

func (p linkPeer) canAttach(row api.Session, login string) bool {
	if row.Channel || row.Subagent || row.Node != "" || row.Computer != "" {
		return false
	}
	_, ok := p.offerFor(row.Agent, login)
	return ok
}

func (p linkPeer) resolveResume(ctx context.Context, arg, login string) (string, error) {
	if arg == "" || len(arg) >= fullID || p.s.m == nil {
		return arg, nil
	}
	rows, err := p.s.m.AgentRows(ctx)
	if err != nil {
		return arg, nil
	}
	got, _, err := matchSessionPrefix(arg, rows, func(row api.Session) bool {
		return p.canAttach(row, login)
	})
	return got, err
}

// Open makes a session of what B is shared as o.Login, in no channel here, in the folder o.New.Cwd
// (within one shared with B: linkCwd) or the one the login was shared with, or attaches an
// existing session on this node (o.Resume): one held or previously driven for B, one revived from
// an executor, or (when o.Only) any agent session hosted here of a kind offered on this Link,
// recording HeldOwn for this node's own sessions and HeldPeer for peer-started ones.
func (p linkPeer) Open(ctx context.Context, o sessions.Open) (string, error) {
	s, app := p.s, p.whose()
	var off serverlink.Offer
	if !o.Only {
		var ok bool
		off, ok = p.now().Offer(o.Login)
		if !ok {
			return "", fmt.Errorf("%w: %s is not shared", session.ErrBadRequest, o.Login)
		}
	}
	here := ""
	if o.Resume != "" {
		switch h := s.st.Kept(drivesKey(app, o.Resume)); {
		case p.Drives(o.Resume):
			here = o.Resume
		case s.st.Kept(droveKey(o.Resume, app)) != "":
			// One B was done with (Close), back: B's again, if it is still here and shared.
			st, err := s.m.State(o.Resume)
			if err != nil || !p.canAttach(st.Session, o.Login) {
				break
			}
			here = o.Resume
			if st.Archived {
				if err := s.m.ArchiveTree(ctx, here, false); err != nil {
					return "", err
				}
			}
			if err := s.st.Keep(heldKey(here, app), session.HeldPeer); err != nil {
				return "", err
			}
			if err := s.st.ForgetKept(droveKey(here, app)); err != nil {
				return "", err
			}
			s.m.Refresh([]string{here})
			s.logf("server: session %s here runs for app %s again", here, app)
		case h != "" && h != o.Resume && p.Drives(h):
			here = h
			s.logf("server: session %s here, run for app %s as %s there: that one is told its ID here", here, app, o.Resume)
		case o.Login != "" && revive.RanFor(p.l.URL, o.Resume):
			if roff, ok := p.now().Offer(o.Login); ok {
				if h, ok := s.reviveDrive(app, o.Resume, roff, o.Resume); ok {
					here = h
				}
			}
		}
		if here != "" {
			if st, err := s.m.State(here); err != nil || st.Channel {
				here = ""
			}
		}
	}
	if here == "" && o.Only {
		resume, err := p.resolveResume(ctx, o.Resume, o.Login)
		if err != nil {
			return "", err
		}
		if s.ch != nil {
			if _, isCh := s.ch.Channel(resume); isCh {
				return "", fmt.Errorf("%w: %s is a channel, not an agent's session", session.ErrBadRequest, resume)
			}
		}
		if s.m == nil {
			return "", fmt.Errorf("%w: %s is no session here", session.ErrNotFound, resume)
		}
		st, err := s.m.State(resume)
		if err != nil {
			return "", fmt.Errorf("%w: %s is no session here", session.ErrNotFound, resume)
		}
		if !p.canAttach(st.Session, o.Login) {
			if st.Subagent || st.Node != "" || st.Computer != "" {
				return "", fmt.Errorf("%w: %s cannot be attached across nodes", session.ErrBadRequest, resume)
			}
			return "", fmt.Errorf("%w: %s is not shared", session.ErrBadRequest, cmp.Or(o.Login, string(st.Agent)))
		}
		if st.Archived {
			if err := s.m.ArchiveTree(ctx, resume, false); err != nil {
				return "", err
			}
		}
		if err := s.st.Keep(heldKey(resume, app), s.joinHeldValue(resume)); err != nil {
			return "", err
		}
		if err := s.st.ForgetKept(droveKey(resume, app)); err != nil {
			return "", err
		}
		s.m.Refresh([]string{resume})
		s.logf("server: existing session %s attached for app %s", resume, app)
		return resume, nil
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
		start.UsedColors = o.UsedColors
		start.Agent, start.Computer, start.Cwd, start.ForChannel = api.Agent(off.Agent), gate.HostID, cwd, true
		start.Caller, start.Workspace, start.Members, start.Node, start.Text = "", 0, nil, "", ""
		host := caller{Identity: gate.HostIdentity}
		// Refused as a local add is (addAgent): what it was given is not dropped quietly.
		id, err := s.create(ctx, host, start)
		if err != nil {
			return "", err
		}
		here = id
		if err := s.st.Keep(heldKey(here, app), session.HeldPeer); err != nil {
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

// Close: B has done with session id. For a session of this node's own (HeldOwn), only B's hold is
// removed and the process is left untouched. For a session started for a linked Iridium, B's
// release is noted under droveKey (for Open Resume) and the session is archived (stopping its
// process and releasing its active name in name_pool) once no linked Iridium holds id and id is
// in no local channel here.
func (p linkPeer) Close(ctx context.Context, id string) error {
	whose := p.whose()
	forPeer, ok := p.s.heldValue(whose, id)
	if !ok {
		return session.ErrNotFound
	}
	if err := p.s.st.ForgetKept(heldKey(id, whose)); err != nil {
		return err
	}
	if !forPeer {
		return nil
	}
	if err := p.s.st.Keep(droveKey(id, whose), "1"); err != nil {
		return err
	}
	if rem, _ := p.s.holdersOf(id); len(rem) == 0 && (p.s.ch == nil || len(p.s.ch.Of(id)) == 0) {
		if p.s.m != nil {
			if err := p.s.m.ArchiveTree(ctx, id, true); err != nil && !errors.Is(err, session.ErrNotFound) {
				return err
			}
		} else if err := p.s.ss.Stop(ctx, id); err != nil && !errors.Is(err, session.ErrNotLive) {
			return err
		}
	}
	p.s.m.Refresh([]string{id})
	return nil
}

// droveKey keeps that linked Iridium whose held peer-started session id before releasing it
// (Close), so whose may carry it on again (Open with it as Resume).
func droveKey(id, whose string) string { return "drove:" + id + "/" + whose }

// PeerSessions lists the agent sessions running on this node of the kinds offered on p.l.
func (p linkPeer) PeerSessions(ctx context.Context) ([]api.Session, error) {
	if p.s.m == nil {
		return []api.Session{}, nil
	}
	rows, err := p.s.m.AgentRows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]api.Session, 0, len(rows))
	for _, row := range rows {
		if !p.canAttach(row, "") {
			continue
		}
		if row.Title == "" && p.s.ch != nil {
			row.Title = p.s.ch.Name(row.ID)
		}
		row.Workspace, row.Pinned, row.Order = 0, false, 0
		row.Launcher, row.Opener, row.WorkChannel = "", "", ""
		row.Agents, row.In, row.Spawned = nil, nil, nil
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b api.Session) int {
		return cmp.Or(cmp.Compare(b.UpdatedAt, a.UpdatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// Choices: what a session of the login shared with B may be started with here, as this
// Iridium's own add menu has it for that kind.
func (p linkPeer) Choices(ctx context.Context, login string) (api.AgentChoices, error) {
	off, ok := p.now().Offer(login)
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

// PeerSync sets 同步更新 with that Iridium here, as its own PUT apps/{it}/sync does.
func (p linkPeer) PeerSync(_ context.Context, on bool) error {
	return p.s.setSync(p.whose(), on, "the Iridium "+p.whose())
}

// PeerQuota answers with the offered agents' cached windows, with the requesting link as the
// source. Account names, plans and monetary balances belong to the executor.
func (p linkPeer) PeerQuota(ctx context.Context, offset int) (api.Quota, error) {
	out := api.Quota{Agents: []api.AgentQuota{}}
	if offset < -maxOffset || offset > maxOffset {
		return out, fmt.Errorf("%w: invalid quota offset", session.ErrBadRequest)
	}
	offered := p.now().Offered
	if len(offered) == 0 {
		return out, nil
	}
	for _, q := range p.s.m.Quota().Agents {
		for _, offer := range offered {
			if offer.Agent == q.Agent && len(q.Windows) > 0 {
				out.Agents = append(out.Agents, api.AgentQuota{Agent: q.Agent, Provider: q.Provider, Windows: slices.Clone(q.Windows), At: q.At, Live: q.Live})
				break
			}
		}
	}
	app := p.whose()
	err := p.s.countOtherTokens(ctx, &out, time.Now().In(time.FixedZone("", offset)), func(terminal, via string) bool {
		return terminal == app || via == app // the two paths counted by PeerUsage
	})
	return out, err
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
