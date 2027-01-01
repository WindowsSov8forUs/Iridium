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

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agentcolor"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/revive"
	"github.com/kumoSleeping/iridium/internal/satori"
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
		rm.Holders = func(ctx context.Context) (string, bool, *[]string) { return s.linkHoldersFor(ctx, rm.App) }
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
		rm.OnPacks = func(p api.Packs) { s.receivePacks(rm.App, p) } // packs.go
		rm.OnOwnership = func(raw json.RawMessage) {
			if s.own != nil {
				if err := s.own.HandleOwnershipPush(context.Background(), rm.App, raw); err != nil {
					s.logf("ownership: push from %s: %v", rm.App, err)
				}
			}
		}
		rm.Caller = s.farCaller // usagewho.go
		rm.UsageHere = func(u *api.Usage) { s.farUsage(rm.App, u) }
		rm.Login = func(id string) string { r, _ := s.farOf(id); return r.Login }
		rm.SetArchived = s.farArchived
		rm.Linked = func() bool { return s.nodeOnline(rm.App) }
		rm.Takes = []string{sessions.TakesIr, sessions.TakesLinks, sessions.GivesAgentID} // withAgent, linkAgent; linkThere
		if s.own != nil {
			rm.Takes = append(rm.Takes, sessions.GivesOwnership)
		}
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
			s.warmMissingFarStates(rm.App)
			go s.pushFarHoldersFor(rm.App)
			go s.flushPeerGrantsFor(rm.App)
			s.tellPlacesAt(rm.App)
			s.edgesSoon()
			if s.own != nil {
				go func() {
					if err := s.own.OnPeerConnected(context.Background(), rm.App); err != nil {
						s.logf("ownership: connect sync with %s: %v", rm.App, err)
					}
				}()
			}
		}
		rm.OnState = func(key string, v json.RawMessage) {
			kind, id, _ := strings.Cut(key, ":")
			s.farSaved.updates.RLock()
			defer s.farSaved.updates.RUnlock()
			if (kind == "session" || kind == "context") && s.far.Far(id) != rm.App {
				return
			}
			var st api.SessionState
			if kind == "session" && json.Unmarshal(v, &st) == nil && st.ID == id && id != "" {
				s.sayFar(&st)
				s.farState(st)
				return
			}
			s.hub.Set(key, v)
		}
		rm.OnDraft = s.hub.PushDraft
		rm.OnGoesOn = s.farGoesOn
		rm.Waits = func(id string) []api.Wait {
			if s.relay == nil {
				return nil
			}
			return s.relay.Waits(id)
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

// goesOn notes whether session id's agent's work goes on past its turn, as said in channel ch
// (session.Manager.GoesOn), wherever it runs.
func (s *Server) goesOn(id, ch string) {
	if app := s.far.Far(id); app != "" {
		s.far.Remote(app).GoesOn(id, ch)
		return
	}
	s.m.GoesOn(id, ch)
}

// farGoesOn tells the pages session id's state and its channel's row, its work going on past its
// turn or no more (sessions.Remote.GoesOn): the Iridium that runs it says nothing of it.
func (s *Server) farGoesOn(id string) {
	s.farPage.Lock()
	st, _ := s.far.FarLast(id)
	if st != nil {
		s.farHere(st) // what is kept here may have changed since it was said
		s.hub.Set("session:"+id, *st)
		s.farListed.Delete(id) // what the list shows of it changed not by a state it said (farState)
	}
	s.farPage.Unlock()
	if st != nil {
		s.m.PublishList()
	}
}

// sayFar tells the pages st, a far session's state. Whether its work goes on changes beside its
// states (farGoesOn), since st was made too: st says it as it is now.
func (s *Server) sayFar(st *api.SessionState) {
	s.farPage.Lock()
	defer s.farPage.Unlock()
	s.goesOnNow(st)
	s.hub.Set("session:"+st.ID, *st)
}

// goesOnNow has st say whether its work goes on as is kept now; farPage held.
func (s *Server) goesOnNow(st *api.SessionState) {
	if last, _ := s.far.FarLast(st.ID); last != nil {
		st.Background, st.WorkChannel, st.Waits = last.Background, last.WorkChannel, last.Waits
	}
}

// waitsChanged republishes session id after its waiting ir sh commands change.
func (s *Server) waitsChanged(id string) {
	if s.far != nil && s.far.Far(id) != "" {
		s.farGoesOn(id)
		return
	}
	s.m.Refresh([]string{id})
}

// farState takes st, the state of a session another Iridium runs as that one said it: kept; the
// list built again as what it shows of it changes; its name, changed there, the members
// read again; its face, changed there, drawn again.
func (s *Server) farState(st api.SessionState) {
	if s.relay != nil && s.far.Far(st.ID) == st.Node {
		s.relay.ObserveState(st)
	}
	if st.Archived {
		s.forgetFarSession(st.ID)
	}
	s.keepFarState(st)
	// What the list shows of it (channelOf): built again as that changes, not at each state it
	// says in a turn.
	var ca api.ChannelAgent
	s.farPage.Lock()
	s.goesOnNow(&st)
	ca.ShowSession(st.Session, st.WorkChannel)
	shown := struct {
		Agent         api.Agent
		Node          string
		Status        api.Status
		Color         api.Color
		Channel, Face string
	}{Agent: ca.Agent, Node: ca.Node, Status: ca.Status, Color: ca.Color, Channel: st.WorkChannel, Face: st.Face}
	was, ok := s.farListed.Swap(st.ID, shown)
	s.farPage.Unlock()
	if !ok || was != shown {
		s.m.PublishList()
	}
	meta := farMemberShownOf(st)
	prevMeta, _ := s.farNamed.Swap(st.ID, meta)
	prevFace, hadFace := s.farFaced.Swap(st.ID, st.Face)
	wasMeta, okMeta := prevMeta.(farMemberShown)
	switch {
	case hadFace && prevFace != st.Face || !hadFace && st.Face != "":
		s.cardsChanged(true)
	case !okMeta || wasMeta.Name != meta.Name:
		s.cardsChanged(false)
	case wasMeta != meta:
		s.membersChanged()
	}
}

type farMemberShown struct {
	Agent  api.Agent
	Name   string
	Model  string
	Effort string
	Cwd    string
}

func farMemberShownOf(st api.SessionState) farMemberShown {
	return farMemberShown{
		Agent:  st.Agent,
		Name:   st.AgentName,
		Model:  satori.ModelID(st),
		Effort: cmp.Or(st.Effort, st.EffortNow),
		Cwd:    st.Cwd,
	}
}

func (s *Server) seedFarShown(st api.SessionState) {
	s.farNamed.Store(st.ID, farMemberShownOf(st))
	s.farFaced.Store(st.ID, st.Face)
}

// knownState returns session id's state without waiting on a remote node: local sessions are
// read from s.ss; remote sessions use their cached state with local overlays applied, and
// trigger a background warm read when none is cached yet.
func (s *Server) knownState(id string) (*api.SessionState, bool) {
	if s.far == nil {
		st, err := s.ss.State(id)
		return st, err == nil
	}
	app := s.far.Far(id)
	if app == "" {
		st, err := s.ss.State(id)
		return st, err == nil
	}
	st, _ := s.far.FarLast(id)
	if st == nil {
		s.warmFarState(app, id)
		return nil, false
	}
	s.farHere(st)
	st.Computer, st.Node = "", app
	st.Offline = !s.far.Remote(app).Online()
	return st, true
}

// warmFarState reads a remote session's state in the background when nothing is cached yet.
func (s *Server) warmFarState(app, id string) {
	if s.closed.Load() || s.far == nil || app == "" || id == "" || s.far.Far(id) != app {
		return
	}
	rm := s.far.Remote(app)
	if !rm.Online() {
		return
	}
	if _, loaded := s.farWarm.LoadOrStore(id, struct{}{}); loaded {
		return
	}
	go func() {
		defer s.farWarm.Delete(id)
		st, err := rm.State(id)
		if err != nil || st == nil || s.closed.Load() {
			return
		}
		s.farSaved.updates.RLock()
		defer s.farSaved.updates.RUnlock()
		if s.closed.Load() || s.far.Far(id) != app {
			return
		}
		if _, had := s.farFaced.Load(id); had {
			return
		}
		cur, ok := s.knownState(id)
		if !ok {
			return
		}
		s.sayFar(cur)
		s.farState(*cur)
	}()
}

// farCounts reports whether remote session id should receive channel messages without waiting on
// its node. A session confirmed absent stays excluded until a push, reconnect, call, or expired
// background recheck finds it again.
func (s *Server) farCounts(id string) (counts, far bool) {
	if s.far == nil {
		return false, false
	}
	app := s.far.Far(id)
	if app == "" {
		return false, false
	}
	if s.far.Remote(app).Absent(id) {
		return false, true
	}
	var kind string
	var gone bool
	if st, _ := s.far.FarLast(id); st != nil {
		kind, gone = string(st.Agent), st.Gone
	} else {
		s.warmFarState(app, id)
	}
	if kind == "" {
		if r, ok := s.farOf(id); ok {
			kind = cmp.Or(string(r.Kind), r.Login)
		}
	}
	if kind != "" {
		if row, kept, _ := s.st.ShownRow(kind, id); kept && !row.Shown {
			return gone, true
		}
	}
	return true, true
}

// usingState returns session id's state for permission checks without waiting on a remote node
// when the session's kind is known. Local sessions and uncached non-absent sessions whose stored
// kind/login is not a known agent kind go through s.ss.State; remote sessions with a known kind
// use cached state when available, else stored kind/login and local overlay/archive state, keeping
// ErrNotFound for absent unarchived sessions and warming missing cache in the background.
func (s *Server) usingState(id string) (*api.SessionState, error) {
	if s.far == nil {
		return s.ss.State(id)
	}
	app := s.far.Far(id)
	if app == "" {
		return s.ss.State(id)
	}
	absent := s.far.Remote(app).Absent(id)
	if st, ok := s.far.FarLast(id); ok && st != nil {
		if cur, ok := s.knownState(id); ok {
			if absent && !cur.Archived {
				return nil, session.ErrNotFound
			}
			return cur, nil
		}
	}
	var kind api.Agent
	if r, ok := s.farOf(id); ok {
		kind = api.Agent(cmp.Or(string(r.Kind), r.Login))
	}
	if !absent && !kind.Known() {
		return s.ss.State(id)
	}
	if !absent {
		s.warmFarState(app, id)
	}
	var archived bool
	if kind.Known() {
		if row, kept, _ := s.st.ShownRow(string(kind), id); kept && !row.Shown {
			archived = true
		}
	}
	if absent && !archived {
		return nil, session.ErrNotFound
	}
	o := s.st.Overlay(id)
	return &api.SessionState{
		Session: api.Session{
			ID:        id,
			Agent:     kind,
			Node:      app,
			Name:      o.Name,
			Pinned:    o.Pinned,
			Workspace: o.Workspace,
			Order:     o.Order,
			Archived:  archived,
			Offline:   !s.far.Remote(app).Online(),
		},
	}, nil
}

// saidState is session id's state to show, or to judge who sees it by: one another Iridium runs, as
// that one said it last (it says each change), so a channel with its agents is read while it does
// not answer. One it has said nothing of is asked for.
func (s *Server) saidState(id string) (*api.SessionState, error) {
	if s.far != nil {
		if st, _ := s.far.FarLast(id); st != nil {
			return s.usingState(id)
		}
	}
	return s.ss.State(id)
}

// farGone returns session id's last-known folder-gone status without waiting on its node.
func (s *Server) farGone(id string) (cwd string, gone, far bool) {
	if s.far == nil || s.far.Far(id) == "" {
		return "", false, false
	}
	if st, _ := s.far.FarLast(id); st != nil && st.Gone {
		return st.Cwd, true, true
	}
	return "", false, true
}

// warmMissingFarStates warms remote channel members owned by app that have no cached state yet.
func (s *Server) warmMissingFarStates(app string) {
	if s.closed.Load() || s.far == nil || s.ch == nil || app == "" {
		return
	}
	for _, id := range s.ch.AgentSessions() {
		if s.far.Far(id) != app {
			continue
		}
		if st, ok := s.far.FarLast(id); ok && st == nil {
			s.warmFarState(app, id)
		}
	}
}

func (s *Server) sessionsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/link/sessions", s.linkSessions) // sessions.Path
	mux.HandleFunc("POST /v1/internal/link/continuation", s.continuationResult)
	mux.HandleFunc("POST /v1/internal/link/holders", s.receiveFarHolders)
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
	if machine := r.Header.Get(revive.MachineHeader); machine != "" && len(machine) <= 128 {
		if s.st.Kept(reviveDone(c.App)) == "" {
			go s.reviveAt(c.App, machine)
		}
		if s.st.Kept(machineOf+c.App) != machine {
			if err := s.st.Keep(machineOf+c.App, machine); err != nil {
				s.logf("server: the machine of app %s: %v", c.App, err)
			}
			s.terminalsChanged()
		}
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
	local := localSessions{Manager: s.m, s: s}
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

// peerAgentID reports whether peer node app speaks unified <running-node>/agent:<session> IDs.
func (s *Server) peerAgentID(app string) bool {
	if app == "" {
		return false
	}
	if s.far != nil {
		if rm := s.far.Remote(app); rm.Online() {
			return rm.Gives(sessions.GivesAgentID)
		}
	}
	if s.links != nil {
		if l, ok := s.links.ByApp(app); ok {
			return s.ir.Takes(l.ID, sessions.GivesAgentID)
		}
	}
	return false
}

// standOf is how app's sessions connections with this one stand (stood).
func (s *Server) standOf(app string) linkStand {
	v, _ := s.linkStood.Load(app)
	st, _ := v.(linkStand)
	return st
}

type linkHolderGrant struct {
	grant store.Access
	admin bool
}

// linkPeer is B as this Iridium serves it (sessions.Peer).
type linkPeer struct {
	s          *Server
	l          serverlink.Link
	candidates []linkHolderGrant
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

// InputState reports whether input for session id has been accepted, is still pending, or is absent.
func (p linkPeer) InputState(id, input string) string {
	s := p.s
	if s.st != nil {
		if sid, _, ok := s.st.InputOf(input); ok && sid == id {
			return "accepted"
		}
		if _, ok := s.st.InputCall(id, input); ok {
			return "accepted"
		}
	}
	if s.route != nil {
		if _, ok := s.route.OpenInput(id, input); ok {
			return "accepted"
		}
	}
	if s.hasNotedInput(id, input) {
		return "pending"
	}
	return "absent"
}

// RevokeTurn revokes keys belonging to this peer's callers from session id's current turn when
// this peer owns that turn (#352, #357, #359).
func (p linkPeer) RevokeTurn(id string, keys []string) {
	if len(keys) == 0 || !p.Theirs(id, "", "") {
		return
	}
	p.s.revokePeerTurn(id, p.whose(), keys)
}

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
	if s.own != nil {
		if v, ok := s.own.Inspect(id); ok {
			if v.ForChannel && len(s.own.SeatPeers(id)) > 0 {
				return session.HeldPeer
			}
			return session.HeldOwn
		}
	}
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
	// follows its node. If c.Who is already node-qualified by a third node ("<A>/<login>"), keep
	// its name and face under <A>/<login> rather than double-prefixing <B>/<A>/<login>; and never
	// attribute a turn to an agent identity ("agent:<uuid>").
	raw := strings.TrimSpace(c.Who)
	if ident.IsAgent(raw) || strings.HasPrefix(raw, ident.AgentPrefix) {
		raw = ""
	}
	who := strings.TrimPrefix(raw, whose+"/")
	if strings.HasPrefix(who, ident.AgentPrefix) || len(who) > 128 || strings.ContainsRune(who, '\x1f') {
		who = ""
	}
	if who == "" {
		last := p.s.st.LastLogin(id, whose)
		if strings.HasPrefix(last, ident.AgentPrefix) || ident.IsAgent(last) {
			last = ""
		}
		return session.FromLogin(whose, last, "link")
	}
	name := []rune(c.Name)
	trimmedName := string(name[:min(len(name), 64)])
	if first, rest, ok := ident.Split(who); ok && ident.ValidNode(first) && rest != "" {
		// Unwrap any multi-hop chain "<peer>/<node>/<login>" down to "<node>/<login>".
		node, login := first, rest
		for {
			n2, r2, ok2 := ident.Split(login)
			if !ok2 || !ident.ValidNode(n2) || r2 == "" {
				break
			}
			node, login = n2, r2
		}
		if strings.HasPrefix(login, ident.AgentPrefix) {
			return session.FromLogin(whose, "", "link")
		}
		canonical := ident.PersonOf(node, login)
		p.s.keepUsageName(node, login, trimmedName)
		p.s.keepCallerFace(p.l.ID, node, login, c.Face)
		if node == whose {
			return session.FromLogin(whose, login, "link")
		}
		return session.FromLogin(whose, canonical, "link")
	}
	p.s.keepUsageName(whose, who, trimmedName)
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

func (p linkPeer) Embed(id, text string) string { return p.s.embedSaid(id, p.l.ID, text) }

// EmbedSaid links the files of words of session id's record alone: a peer names no file of this
// computer the agent has not shown itself.
func (p linkPeer) EmbedSaid(_ context.Context, id, text string) (string, error) {
	if !p.Drives(id) {
		return "", session.ErrNotFound
	}
	last, err := p.s.ss.Messages(id, -1, -1, api.RecordView{})
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(last.Blocks, func(b api.Block) bool { return b.Kind == api.BlockKindAssistant && b.Text == text }) {
		return text, nil
	}
	// One not linked before (nobody knew whose turn it was) is no answer now.
	if last, ok := p.s.embeds.Load(id); ok && files.ShowsPath(last.(embedded).out) {
		p.s.embeds.CompareAndDelete(id, last)
	}
	return p.Embed(id, text), nil
}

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
		return p.canAttach(row, login) && p.allowsKind(row.Agent)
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
		if !p.allowsKind(off.Agent) {
			return "", p.denyKind(off.Agent)
		}
	}
	here := ""
	if o.Resume != "" {
		defer s.bringingLocks.lock(o.Resume)()
		switch h := s.st.Kept(drivesKey(app, o.Resume)); {
		case p.Drives(o.Resume):
			here = o.Resume
			// Archived with B's hold still on it (B's Close never came or was refused): brought back.
			if st, err := s.m.State(here); err == nil && !st.Channel && st.Archived && !s.onlyFolderGone(st) && o.ChannelID != "" && s.own != nil {
				if !p.allowsKind(st.Session.Agent) {
					return "", p.denyKind(st.Session.Agent)
				}
				if err := s.own.CanRestoreForPeer(here, app, o.ChannelID, true); err != nil {
					return "", err
				}
				if err := s.m.ArchiveTree(ctx, here, false); err != nil {
					return "", err
				}
				s.markPeerJoining(here, app, true)
			}
		case s.st.Kept(droveKey(o.Resume, app)) != "":
			// One B was done with (Close), back: B's again, if it is still here and shared.
			st, err := s.m.State(o.Resume)
			if err != nil || !p.canAttach(st.Session, o.Login) {
				break
			}
			if st.Archived && s.own != nil {
				if err := s.own.CanRestoreForPeer(o.Resume, app, o.ChannelID, true); err != nil {
					return "", err
				}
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
			s.markPeerJoining(here, app, st.Archived)
			if s.own != nil {
				if err := s.own.RecordPeerHold(here, app, true); err != nil {
					s.logf("ownership: record peer hold %s for %s: %v", here, app, err)
				}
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
			} else if !p.allowsKind(st.Session.Agent) {
				return "", p.denyKind(st.Session.Agent)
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
		if !p.allowsKind(st.Session.Agent) {
			return "", p.denyKind(st.Session.Agent)
		}
		if st.Archived {
			if s.own != nil {
				hasDrove := s.st.Kept(droveKey(resume, app)) != ""
				if err := s.own.CanRestoreForPeer(resume, app, o.ChannelID, hasDrove); err != nil {
					return "", err
				}
			}
			if err := s.m.ArchiveTree(ctx, resume, false); err != nil {
				return "", err
			}
		}
		hv := s.joinHeldValue(resume)
		if err := s.st.Keep(heldKey(resume, app), hv); err != nil {
			return "", err
		}
		s.markPeerJoining(resume, app, st.Archived)
		if s.own != nil {
			if err := s.own.RecordPeerHold(resume, app, hv == session.HeldPeer); err != nil {
				s.logf("ownership: record peer hold %s for %s: %v", resume, app, err)
			}
		}
		if err := s.st.ForgetKept(droveKey(resume, app)); err != nil {
			return "", err
		}
		_ = s.st.ForgetKept(archReleasedKey(resume, app))
		s.m.Refresh([]string{resume})
		s.logf("server: existing session %s attached for app %s", resume, app)
		return resume, nil
	}
	if here == "" {
		var start api.NewSession
		if o.New != nil {
			start = *o.New
		}
		// In the folder B asks, if it is in one shared with B; else the offer's.
		cwd := off.Cwd
		if start.Cwd != "" {
			if !p.allowsKindAdmin(off.Agent) {
				return "", &access.Denied{What: "starting an agent in a folder here", Need: access.NeedBash}
			}
			dir, err := p.linkCwd(ctx, start.Cwd)
			if err != nil {
				return "", err
			}
			cwd = dir
		}
		// Started as one of this Iridium's own is (create: a role named, one B's people see here
		// as they read the card libraries, readsChoices), of the kind shared, in that folder at this
		// computer; nothing of B's place (its session, workspace, channel). Its name and card are
		// here, where it runs (docs/link.md).
		start.UsedNicks = o.UsedNicks
		start.UsedColors = o.UsedColors
		start.ColorScope = agentcolor.LinkScope(app, o.ChannelID, o.Channel)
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
		s.notePeerJoining(here, app, false)
		if s.own != nil {
			if err := s.own.RecordPeerHold(here, app, true); err != nil {
				s.logf("ownership: record peer hold %s for %s: %v", here, app, err)
			}
		}
		if name := o.Channel; name != "" {
			if err := s.patch(ctx, here, api.SessionPatch{Name: &name}); err != nil {
				s.logf("server: session %s run for app %s: its name: %v", here, app, err)
			}
		}
		s.logf("server: session %s here runs for app %s", here, app)
	}
	_ = s.st.ForgetKept(archReleasedKey(here, app))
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
	emptyBefore := p.s.clearPeerJoining(id, whose)
	released := p.s.st.Kept(archReleasedKey(id, whose)) != ""
	if released {
		_ = p.s.st.ForgetKept(archReleasedKey(id, whose))
	}
	if p.s.own != nil {
		var err error
		if emptyBefore {
			err = p.s.own.CancelPeerHold(id, whose)
		} else {
			err = p.s.own.DropPeerHold(id, whose)
		}
		if err != nil {
			p.s.logf("ownership: drop peer hold %s for %s: %v", id, whose, err)
		}
		p.s.own.DrainPendingArchives(ctx)
	}
	if !forPeer || emptyBefore {
		if emptyBefore && p.s.m != nil {
			p.s.m.Refresh([]string{id})
		}
		return nil
	}
	if err := p.s.st.Keep(droveKey(id, whose), "1"); err != nil {
		return err
	}
	defer p.s.bringingLocks.lock(id)()
	if rem, _ := p.s.holdersOf(id); !released && len(rem) == 0 && (p.s.ch == nil || len(p.s.ch.Of(id)) == 0) {
		// /clear leaves a busy old session to finish its turn (session/clear.go);
		// MoveAgent already moved its ownership row to next, so Close must not cut it off (#3819).
		clearedBusy := false
		if p.s.st != nil && p.s.st.NextCleared(id) != "" && p.s.isWorking(id) {
			if _, hasRec, err := p.s.st.GetOwnership(id); err == nil && !hasRec {
				clearedBusy = true
			}
		}
		if !clearedBusy {
			if p.s.m != nil {
				if err := p.s.m.ArchiveTree(ctx, id, true); err != nil && !errors.Is(err, session.ErrNotFound) {
					return err
				}
				p.s.forgetFarSession(id)
			} else if err := p.s.ss.Stop(ctx, id); err != nil && !errors.Is(err, session.ErrNotLive) {
				return err
			}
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
		if !p.canAttach(row, "") || !p.allowsKind(row.Agent) {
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
	if !p.allowsKind(off.Agent) {
		return api.AgentChoices{}, p.denyKind(off.Agent)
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
	var channels map[string]string
	if ask.AllChannels {
		channels = map[string]string{}
	}
	for _, r := range u.Rows {
		if ch, ok := strings.CutPrefix(r.Day, pre); ok && ch != "" {
			r.Day = ch
			rows = append(rows, r)
		} else if ask.AllChannels {
			if r.Day != "" {
				orig := r.Day
				r.Day = p.s.self + "/" + orig
				if title := u.Channels[orig]; title != "" {
					channels[r.Day] = title
				}
			}
			rows = append(rows, r)
		}
	}
	u.Rows, u.Channels = rows, channels
	return u, nil
}

// PeerSync sets 同步更新 with that Iridium here, as its own PUT apps/{it}/sync does.
func (p linkPeer) PeerSync(_ context.Context, on bool) error {
	return p.s.setSync(p.whose(), on, "the Iridium "+p.whose())
}

// PeerGitHub answers a single-hop GitHub lookup from the peer node that dialed or receives this Link.
func (p linkPeer) PeerGitHub(_ context.Context, login string, withToken bool) (api.GitHubPeer, error) {
	res, found, _, err := p.s.lookupGitHubForPeer(p.whose(), login, withToken)
	if err != nil || !found {
		return api.GitHubPeer{}, err
	}
	return res, nil
}

// PeerQuota answers with the offered agents' cached windows and balances, with the requesting
// link as the source. Account login emails stay private to the executor, while plan metadata,
// credits, balances and live state are preserved so remote balances and settled windows survive.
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
		if len(q.Windows) == 0 && len(q.Balance) == 0 && (q.Credits == nil || q.Credits.Remaining <= 0) {
			continue
		}
		for _, offer := range offered {
			if offer.Agent == q.Agent && p.allowsKind(offer.Agent) {
				var credits *api.QuotaCredits
				if q.Credits != nil {
					c := *q.Credits
					credits = &c
				}
				out.Agents = append(out.Agents, api.AgentQuota{
					Agent:    q.Agent,
					Provider: q.Provider,
					Plan:     q.Plan,
					PlanType: q.PlanType,
					Windows:  slices.Clone(q.Windows),
					Credits:  credits,
					Balance:  slices.Clone(q.Balance),
					At:       q.At,
					Live:     q.Live,
				})
				break
			}
		}
	}
	app := p.whose()
	linkTier := "basic"
	if p.s.isLinkAdmin(app, "*", "") {
		linkTier = "admin"
	}
	err := p.s.annotateQuota(ctx, &out, time.Now().In(time.FixedZone("", offset)), linkTier, func(terminal, via string) bool {
		return terminal == app || via == app // the two paths counted by PeerUsage
	}, true, "")
	return out, err
}

var _ sessions.Peer = linkPeer{}
var _ serverlink.SessionsServer = linkLocal{}

// drivesKey is how a session this Iridium ran for B's session id (B's own ID for it, before
// 0.2.108) was kept: its ID here. Read by Open alone, when B asks for it by that ID (B renames
// it to this one's then). Delete once every Iridium is past 0.2.121.
func drivesKey(app, id string) string { return "drives:" + app + "/" + id }
