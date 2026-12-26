package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/gate"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

// The sessions another Iridium runs that are members of channels here (docs/link.md "会话接口"):
// no session of this Iridium's own behind them. Kept, each: whose it is (far:<id>), and its last
// state (far-state:<id>), for when that Iridium is not connected.

const (
	farPrefix      = "far:"
	farStatePrefix = "far-state:"
	linkRestartKey = "link-restart"
)

// farRow is whose session another Iridium runs: that Iridium (an app here) and the login it
// shares it as.
type farRow struct {
	App   string    `json:"app"`
	Login string    `json:"login"`
	Kind  api.Agent `json:"kind,omitempty"`
	Role  string    `json:"role,omitempty"`
	// Pending: that Iridium is yet to be asked to carry it on (Open with it as Resume), as the
	// next time it connects: one this Iridium had before (revived, or of the kind it had for
	// another Iridium's agent before 0.2.108), or one to be asked its ID there (upgradeFarIDs).
	Pending bool `json:"pending,omitempty"`
}

// farSaved: when each one's state was last kept (farKeepEvery apart at most).
type farSaved struct {
	updates sync.RWMutex // drain in-flight snapshots before releasing the last reference
	mu      sync.Mutex
	at      map[string]time.Time
}

const farKeepEvery = 10 * time.Second

// farPending are the apps with a session kept as pending (farRow.Pending), so that a connect of
// any other reads nothing.
type farPending struct {
	mu   sync.Mutex
	apps map[string]bool
}

func (p *farPending) mark(app string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.apps == nil {
		p.apps = map[string]bool{}
	}
	p.apps[app] = true
}

// take: app had one pending; it is unmarked, to be marked again for each still pending.
func (p *farPending) take(app string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	had := p.apps[app]
	delete(p.apps, app)
	return had
}

type linkRestartState struct {
	Deadlines map[string]time.Time `json:"deadlines,omitempty"`
	Updating  map[string]time.Time `json:"updating,omitempty"`
}

// PrepareLinkRestart records the delivery and updating deadlines before the updater stops the
// daemon, then rejects new peer dials with 503 starting and notifies online peers before closing.
func (s *Server) PrepareLinkRestart() {
	s.restarting.Store(true)
	state := linkRestartState{
		Deadlines: s.far.RestartDeadlines(),
	}
	if s.links != nil {
		state.Updating = s.links.UpdatingDeadlines()
	}
	b, err := json.Marshal(state)
	if err == nil {
		err = s.st.Keep(linkRestartKey, string(b))
	}
	if err != nil {
		s.logf("server: saving Link reconnect deadlines: %v", err)
	}
	if s.links != nil {
		s.links.NotifyUpdating(context.Background())
	}
}

// loadFar restores the sessions and the previous daemon's one-shot reconnect and updating windows
// before the relay can hand off replies from turns still running. left: the sessions' last states
// as that daemon left them (Left).
func (s *Server) loadFar(left map[string]json.RawMessage) {
	s.loadFarOf("", left)
	if raw := s.st.Kept(linkRestartKey); raw != "" {
		if err := s.st.ForgetKept(linkRestartKey); err != nil {
			s.logf("server: removing Link reconnect deadlines: %v", err)
		}
		var state linkRestartState
		if err := json.Unmarshal([]byte(raw), &state); err != nil || (len(state.Deadlines) == 0 && len(state.Updating) == 0) {
			var legacy map[string]time.Time
			if lerr := json.Unmarshal([]byte(raw), &legacy); lerr == nil {
				state.Deadlines = legacy
			} else if err != nil {
				s.logf("server: reading Link reconnect deadlines: %v", err)
				return
			}
		}
		s.far.ResumeReconnect(state.Deadlines)
		if s.links != nil && len(state.Updating) > 0 {
			s.links.RestoreUpdating(state.Updating)
		}
	}
}

// loadFarOf is loadFar of the sessions app's Iridium runs ("": every one's): their IDs.
func (s *Server) loadFarOf(app string, left map[string]json.RawMessage) (ids []string) {
	rows, err := s.st.KeptUnder(farPrefix)
	if err != nil {
		s.logf("server: sessions elsewhere: %v", err)
		return nil
	}
	for k, v := range rows {
		var r farRow
		id := strings.TrimPrefix(k, farPrefix)
		if v == "" || json.Unmarshal([]byte(v), &r) != nil || r.App == "" || app != "" && r.App != app {
			continue
		}
		ids = append(ids, id)
		var st api.SessionState
		b := left[id]
		if b == nil {
			b = []byte(s.st.Kept(farStatePrefix + id))
		}
		if len(b) > 0 && json.Unmarshal(b, &st) == nil && st.ID == id {
			st.Offline = true
			s.far.Remote(r.App).Seed(st)
			s.seedFarShown(st)
		}
		s.far.Put(id, r.App)
		if r.Pending {
			s.farPending.mark(r.App)
		}
	}
	return ids
}

// openPending asks rm's Iridium, connected, to carry on each session of its this one has yet to
// ask it of (farRow.Pending). Nothing is read where none is.
func (s *Server) openPending(rm *sessions.Remote) {
	if !s.farPending.take(rm.App) {
		return
	}
	rows, err := s.st.KeptUnder(farPrefix)
	if err != nil {
		s.farPending.mark(rm.App)
		return
	}
	for k, v := range rows {
		var r farRow
		id := strings.TrimPrefix(k, farPrefix)
		if json.Unmarshal([]byte(v), &r) != nil || r.App != rm.App || !r.Pending {
			continue
		}
		// An Iridium up to 0.2.120 answers a session by the ID this one asks it by, whatever its
		// own for it is: not asked till it is past that (Hello.OwnIDs).
		if !rm.OwnIDs() {
			s.farPending.mark(rm.App)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		got, err := rm.Open(ctx, sessions.Open{Login: r.Login, Resume: id, Only: true})
		cancel()
		switch {
		case errors.Is(err, session.ErrNotFound):
			// None there to carry on: asked once, not again (its last state stays, offline).
			r.Pending = false
			s.logf("server: session %s at app %s: none there; not asked again", id, rm.App)
		case err != nil:
			s.logf("server: session %s at app %s: not carried on there: %v", id, rm.App, err)
		case got != id:
			// Named here by an ID of this one's (before 0.2.108): named by that Iridium's from now on.
			if err := s.farRenamed(rm.App, id, got); err != nil {
				s.logf("server: session %s at app %s is %s there; not renamed here: %v", id, rm.App, got, err)
				s.farPending.mark(rm.App)
				continue
			}
			id, r.Pending = got, false
		default:
			r.Pending = false
			s.logf("server: session %s carried on by app %s's Iridium", id, rm.App)
		}
		if err := s.keepFar(id, r); err != nil {
			s.logf("server: session %s: %v", id, err)
			s.farPending.mark(rm.App)
		}
	}
}

// farRenamed: session old, app's Iridium's, is next there (this one named it by an ID of its own
// before 0.2.108): every record of it here is next's (channel.ReID, store.RenameSession: its far
// row and last state, its places in channels, name, card, face, overlay, messages…), and it is
// routed, watched and shown as next. Done once: old is named nowhere after it.
func (s *Server) farRenamed(app, old, next string) error {
	rows, err := s.ch.ReID(old, next)
	if err != nil {
		return err
	}
	s.dropFar(old)
	s.far.Put(next, app)
	var st api.SessionState
	if b := s.st.Kept(farStatePrefix + next); b != "" && json.Unmarshal([]byte(b), &st) == nil && st.ID == next {
		s.far.Remote(app).Seed(st)
		s.seedFarShown(st)
	}
	if st, err := s.ss.State(next); err == nil {
		s.hub.Set("session:"+next, st)
	}
	s.membersChanged()
	s.facesChanged()
	names := make([]string, 0, len(rows))
	for c, n := range rows {
		names = append(names, fmt.Sprintf("%s %d", c, n))
	}
	slices.Sort(names)
	s.logf("server: session %s at app %s is %s there: renamed here (%s)", old, app, next, strings.Join(names, ", "))
	return nil
}

// farHere makes st, a state of the Iridium that runs it, this one's: what this one keeps of it
// over that one's (its name, group; the channels it is in here; where it was started). Its
// colour is that one's, as its name is (Sessions.PatchAgent); archived here, as a session of this
// one's is kept so (its shown marker, by its kind: farArchived).
func (s *Server) farHere(st *api.SessionState) {
	o := s.st.Overlay(st.ID)
	st.Name, st.Pinned, st.Workspace, st.Order = o.Name, o.Pinned, o.Workspace, o.Order
	r, kept, _ := s.st.ShownRow(string(st.Agent), st.ID)
	st.Archived, st.Own, st.Launcher, st.Opener, st.Subagent, st.Parent, st.Call = kept && !r.Shown, false, "", "", false, "", ""
	st.Agents, st.In = s.channelOf(st.ID)
	st.Spawned = s.spawnedOf(st.ID)
	if st.Status != api.StatusIdle {
		st.TurnHolders, st.TurnRevoked = s.turnHolderInfos(st.ID)
	} else {
		st.TurnHolders, st.TurnRevoked = nil, false
	}
}

// keepFarState keeps st, a session's state another Iridium said, now and then.
func (s *Server) keepFarState(st api.SessionState) {
	s.farSaved.mu.Lock()
	if s.farSaved.at == nil {
		s.farSaved.at = map[string]time.Time{}
	}
	if time.Since(s.farSaved.at[st.ID]) < farKeepEvery {
		s.farSaved.mu.Unlock()
		return
	}
	s.farSaved.at[st.ID] = time.Now()
	s.farSaved.mu.Unlock()
	b, err := s.farStateKept(st)
	if err == nil {
		err = s.st.Keep(farStatePrefix+st.ID, string(b))
	}
	if err != nil {
		s.logf("server: session %s elsewhere: keeping its state: %v", st.ID, err)
	}
}

// farStateKept is st as it is kept.
func (s *Server) farStateKept(st api.SessionState) ([]byte, error) {
	// A push queued before Leave can arrive after it. Membership is local.
	st.In = s.ch.Of(st.ID)
	st.Offline = false
	return json.Marshal(st)
}

// farAttach mounts an existing session running on app's Iridium for caller c here.
func (s *Server) farAttach(ctx context.Context, c caller, app, id string) (string, bool, error) {
	if err := s.readsShared(c, app); err != nil {
		return "", false, err
	}
	rm := s.far.Remote(app)
	if !rm.Online() {
		return "", false, s.nodeDown(app)
	}
	got, err := rm.Open(ctx, sessions.Open{Resume: id, Only: true})
	if errors.Is(err, sessions.ErrOlder) {
		return "", false, fmt.Errorf("%w: %s", errPeerOld, s.nodeName(app))
	}
	if err != nil {
		return "", false, err
	}
	r, had := s.farOf(got)
	if had && r.App != app {
		return "", false, fmt.Errorf("%w: session %s belongs to another node", session.ErrBadRequest, got)
	}
	release := func() {
		if !had {
			_ = rm.Close(ctx, got)
		}
	}
	st, err := rm.State(got)
	if err != nil {
		release()
		return "", false, err
	}
	if !had {
		login := ""
		if slices.Contains(s.sharesOf(app), string(st.Agent)) {
			login = string(st.Agent)
		}
		if err := s.keepFar(got, farRow{App: app, Login: login}); err != nil {
			release()
			return "", false, err
		}
		if err := s.st.SetOpener(got, c.ID()); err != nil {
			s.farLeft(ctx, got)
			return "", false, err
		}
		return got, true, nil
	}
	return got, false, nil
}

// farSessions lists the agent sessions offered on node's Link, overlaying local far state for any
// already mounted here.
func (s *Server) farSessions(ctx context.Context, node string) ([]api.Session, error) {
	rm := s.far.Remote(node)
	if !rm.Online() {
		if len(s.sharesOf(node)) == 0 && s.nodeOnline(node) {
			return []api.Session{}, nil
		}
		return nil, s.nodeDown(node)
	}
	rows, err := rm.PeerSessions(ctx)
	if errors.Is(err, sessions.ErrOlder) {
		return nil, s.nodeDown(node)
	}
	if err != nil {
		return nil, err
	}
	out := make([]api.Session, 0, len(rows))
	for _, row := range rows {
		if st, ok := s.far.FarLast(row.ID); ok && st != nil && s.far.Far(row.ID) == node {
			cp := *st
			s.farHere(&cp)
			row = cp.Session
		}
		row.Node = node
		out = append(out, row)
	}
	return out, nil
}

// farMember is a session of the agent req.Login that app's Iridium shares, made there for
// channel ch here as start, what a session of this one's would be started as (addAgent; a role
// there among it, a face): kept as its; its card is that one's (sessions.Sessions.Card).
func (s *Server) farMember(ctx context.Context, c caller, ch string, req api.NewMember, start api.NewSession, dir place.Place) (string, error) {
	if err := s.linkMember(req); err != nil {
		return "", err
	}
	// Resolve any local decor card onto the remote launch request so local decoration cards work
	// seamlessly across linked nodes without needing the remote peer to know our local decor ID.
	hadDecor := start.Decor != ""
	if start.Decor != "" {
		d, err := s.decorBy(start.Decor)
		if err != nil {
			return "", err
		}
		start.Decor = ""
		if start.Nick == "" && d.AgentName != "" {
			start.Nick = d.AgentName
		}
		if start.Color == "" && d.Color != "" {
			start.Color = api.Color(d.Color)
		}
		if start.Avatar == "" {
			dkey := store.RoleProfileKey(d.ID)
			if img, _, ok, err := s.st.AvatarSize(dkey, true); err == nil && ok && len(img) > 0 {
				start.Avatar = "data:" + http.DetectContentType(img) + ";base64," + base64.StdEncoding.EncodeToString(img)
			} else if glyph := s.st.Profile(dkey).Avatar; glyph != "" {
				start.Avatar = glyph
			}
		}
	}
	// Its face made here, as c gives it (a file here read here, in dir), as PatchAgent's is: an
	// image goes as a data: URL (512px large when available, letting the remote peer scale 128px).
	if start.Avatar != "" && !strings.HasPrefix(start.Avatar, "data:") {
		a, err := s.faceMade(c, start.Avatar, dir, true)
		if err != nil {
			return "", err
		}
		start.Avatar = a.Glyph
		img := a.Large
		if len(img) == 0 {
			img = a.Image
		}
		if len(img) > 0 {
			start.Avatar = "data:" + http.DetectContentType(img) + ";base64," + base64.StdEncoding.EncodeToString(img)
		}
	}
	start.Agent, start.Cwd = api.Agent(req.Login), req.Cwd
	rm := s.far.Remote(req.App)
	ctx = gate.NewContext(ctx, c.Identity)
	// A cosmetic decor card never fails joining because its name is already active on the remote
	// node (kumo #191, #197). Likewise, when this node has no outbound linkc client to inspect a
	// one-way peer's name pool (e.g. inbound-only Link), an auto-drawn non-role nick from the
	// local pool may already be active there (kumo #216): retry with "-2", "-3", ... so joining
	// still succeeds seamlessly against older Link peers.
	hasLinkc := false
	if s.linkc != nil {
		_, hasLinkc = s.linkc.Of(req.App)
	}
	autoSuffix := hadDecor || (!hasLinkc && start.Role == "")
	baseNick := start.Nick
	var id string
	var err error
	for attempt := 1; attempt <= 64; attempt++ {
		if attempt > 1 {
			start.Nick = store.NumberedNick(baseNick, attempt)
		}
		id, err = rm.Open(ctx, sessions.Open{Login: req.Login, Channel: s.channelName(ch), UsedColors: start.UsedColors, New: &start})
		if err == nil || !autoSuffix || baseNick == "" || !errors.Is(err, store.ErrNickTaken) {
			break
		}
	}
	if err != nil {
		return "", err
	}
	if err := s.keepFar(id, farRow{App: req.App, Login: req.Login, Role: start.Role}); err != nil {
		return "", err
	}
	if err := s.st.SetOpener(id, c.ID()); err != nil {
		s.farLeft(ctx, id)
		return "", err
	}
	if who, ok := s.userOf(c, ""); ok && who != "" {
		changed := false
		if err := s.st.RoleUsed(who, "far:"+req.App+"/kind:"+req.Login); err != nil {
			s.logf("server: far kind %s/%s used: %v", req.App, req.Login, err)
		} else {
			changed = true
		}
		if start.Role != "" {
			if roleID := s.farRoleID(ctx, req.App, start.Role); roleID != "" {
				_ = s.st.ForgetKept(roleHideKey(who, req.App, roleID))
				if err := s.st.RoleUsed(who, "far:"+req.App+"/role:"+roleID); err != nil {
					s.logf("server: far role %s/%s used: %v", req.App, roleID, err)
				} else {
					changed = true
				}
			}
		} else {
			var avatar string
			if !hadDecor {
				if st, ok := s.far.FarLast(id); ok && st != nil {
					avatar = sessionFaceURL(st)
				}
			}
			if s.noteKindUse(who, api.KindUse{
				Node:   req.App,
				Agent:  api.Agent(req.Login),
				Model:  start.Model,
				Effort: start.Effort,
				Preset: start.Preset,
				Attach: start.Attach,
				Avatar: avatar,
			}) {
				changed = true
			}
		}
		if changed {
			s.hub.Set("roles", s.rolesSeq.Add(1))
		}
	}
	return id, nil
}

// farRoleID resolves ref (a peer role's ID, agentName or label, roleIn) to its ID on app, read as
// this Iridium's own (its host: what app offers this one; the one adding may be another
// Iridium's person in a channel here, with no login at app, as nodeAskFix reads for it).
func (s *Server) farRoleID(ctx context.Context, app, ref string) string {
	var rs []api.Role
	if err := s.nodeGet(ctx, caller{Identity: gate.HostIdentity}, app, "/v1/internal/roles", &rs); err != nil {
		return ""
	}
	r, err := roleIn(rs, ref)
	if err != nil {
		return ""
	}
	return r.ID
}

// keepFar keeps session id as r's, and has the router know it.
func (s *Server) keepFar(id string, r farRow) error {
	b, _ := json.Marshal(r)
	if err := s.st.Keep(farPrefix+id, string(b)); err != nil {
		return err
	}
	s.far.Put(id, r.App)
	if r.Pending {
		s.farPending.mark(r.App)
	}
	return nil
}

// farOf is whose session id is, if another Iridium runs it.
func (s *Server) farOf(id string) (farRow, bool) {
	var r farRow
	v := s.st.Kept(farPrefix + id)
	if v == "" || json.Unmarshal([]byte(v), &r) != nil || r.App == "" {
		return farRow{}, false
	}
	return r, true
}

// farLeft: session id, another Iridium's, is in no channel here any more: that Iridium is told
// this one has done with it, and it is forgotten here; one archived (Sessions.Archive) kept, its
// last state saying so, to be brought back.
func (s *Server) farLeft(ctx context.Context, id string) {
	r, ok := s.farOf(id)
	if !ok {
		return
	}
	// Archive's state push precedes Leave. Replace that snapshot even within
	// the throttle window, serialized with incoming state and dropFar.
	s.farSaved.updates.Lock()
	if st, _ := s.far.FarLast(id); st != nil {
		s.farHere(st)
		st.Node = r.App
		s.farSaved.mu.Lock()
		delete(s.farSaved.at, id)
		s.farSaved.mu.Unlock()
		s.keepFarState(*st)
		s.sayFar(st)
	}
	s.farSaved.updates.Unlock()
	if len(s.ch.Of(id)) > 0 {
		return
	}
	if err := s.far.Remote(r.App).Close(ctx, id); err != nil {
		s.logf("server: session %s elsewhere: telling it done with: %v", id, err)
	}
	if st, err := s.ss.State(id); err == nil && st.Archived {
		return
	}
	s.dropFar(id)
}

// dropFar releases the router and both copies of its last state. A late
// snapshot must not repopulate them after the session has left.
func (s *Server) dropFar(id string) {
	s.far.Drop(id)
	s.farSaved.updates.Lock()
	defer s.farSaved.updates.Unlock()
	if s.far.Far(id) != "" {
		return
	}
	s.farSaved.mu.Lock()
	delete(s.farSaved.at, id)
	s.farSaved.mu.Unlock()
	s.farListed.Delete(id)
	s.farNamed.Delete(id)
	s.farFaced.Delete(id)
	s.farWarm.Delete(id)
	s.farPage.Lock() // not told again by a farGoesOn that found it before
	s.hub.Delete("session:" + id)
	s.farPage.Unlock()
	s.hub.Delete("context:" + id)
	for _, k := range []string{farPrefix + id, farStatePrefix + id} {
		if err := s.st.ForgetKept(k); err != nil {
			s.logf("server: session %s elsewhere: forgetting it: %v", id, err)
		}
	}
}

// farArchived keeps session id, another Iridium's, archived here (on) or not, as a session of
// this one's is: its shown marker, by its kind (sessions.Remote.SetArchived; farHere reads it).
func (s *Server) farArchived(id string, on bool) error {
	st, _ := s.far.FarLast(id)
	if st == nil {
		return fmt.Errorf("%w: %s: none said of it yet", session.ErrNotLive, id)
	}
	if on {
		if err := s.st.Hide(string(st.Agent), id, 0, 0); err != nil {
			return err
		}
		s.forgetFarSession(id)
		return nil
	}
	_, err := s.st.Show(string(st.Agent), id)
	return err
}

// linkMember checks a member asked for as another Iridium's agent: app is one here, connected,
// and shares login.
func (s *Server) linkMember(req api.NewMember) error {
	info, ok := s.gate().Endpoint(req.App)
	if !ok || !isNode(info) {
		return fmt.Errorf("%w: %q (GET internal/nodes lists them)", errNoNode, req.App)
	}
	if !slices.Contains(s.offeredLogins(req.App), req.Login) {
		return fmt.Errorf("%w: %s does not share %q", session.ErrBadRequest, info.Name, req.Login)
	}
	if !s.far.Remote(req.App).Online() {
		return s.nodeDown(req.App)
	}
	return nil
}

// memberNode makes req's Node an ID: "" this one, or another Iridium linked here, then with Agent
// link, App that Iridium and Login the login it shares Agent's kind by (its ID there is the
// kind's; docs/link.md "会话接口").
func (s *Server) memberNode(req *api.NewMember) error {
	if req.Agent == agents.Link {
		if req.App != "" {
			return nil // settled already, by an earlier call
		}
		return fmt.Errorf("%w: agent: its kind (claude…); node: the Iridium that runs it (GET internal/nodes)", session.ErrBadRequest)
	}
	ref := req.Node
	// A folder at another node (host@<node>:<path>) says the node, as any place does (placeRef).
	name, path, placed := place.Split(req.Cwd)
	var at placeAt
	var aerr error
	if placed {
		at, aerr = s.placeRef(caller{}, name)
	}
	if ref == "" && placed && aerr == nil && at.Kind == placeNode {
		ref = at.ID
	}
	node, err := s.nodeRef(ref)
	if err != nil {
		return err
	}
	req.Node = node
	// Its folder there: the path alone, the node's own; one at another place is none of it.
	if node != "" && placed {
		if aerr != nil || at.ID != node {
			return fmt.Errorf("%w: cwd %s: a folder at %s (/@ir/%s/<path>)", session.ErrBadRequest, req.Cwd, s.nodeName(node), place.At("", s.nodeName(node)))
		}
		// One at a computer there goes as it is written, for that Iridium to judge (linkPeer.linkCwd).
		if at.Computer == "" {
			req.Cwd = path
		}
	}
	if prefix, rest, has := strings.Cut(req.Session, "/"); has {
		sNode, err := s.nodeRef(prefix)
		if err != nil {
			return err
		}
		if rest == "" || ref != "" && sNode != node {
			return fmt.Errorf("%w: session %s does not match node %s", session.ErrBadRequest, req.Session, req.Node)
		}
		node, req.Node, req.Session = sNode, sNode, rest
	}
	if node == "" {
		req.App, req.Login = "", ""
		return nil
	}
	if req.Session != "" {
		if req.Agent != "" || req.Role != "" || req.Cwd != "" {
			return fmt.Errorf("%w: an existing session takes no agent, role or cwd", session.ErrBadRequest)
		}
		req.App, req.Login = node, ""
		return nil
	}
	if shares := s.offeredLogins(node); req.Agent == "" || !slices.Contains(shares, string(req.Agent)) {
		offers := "none"
		if len(shares) > 0 {
			offers = strings.Join(shares, ", ")
		}
		return fmt.Errorf("%w: %s offers no agent %q here (it offers: %s)", session.ErrBadRequest, s.nodeName(node), req.Agent, offers)
	}
	req.Agent, req.Login, req.App = agents.Link, string(req.Agent), node
	return nil
}
