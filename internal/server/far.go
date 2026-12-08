package server

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

// The sessions another Iridium runs that are members of channels here (docs/link.md "会话接口"):
// no session of this Iridium's own behind them. Kept, each: whose it is (far:<id>), and its last
// state (far-state:<id>), for when that Iridium is not connected.

const (
	farPrefix      = "far:"
	farStatePrefix = "far-state:"
)

// farRow is whose session another Iridium runs: that Iridium (an app here) and the login it
// shares it as.
type farRow struct {
	App   string    `json:"app"`
	Login string    `json:"login"`
	Kind  api.Agent `json:"kind,omitempty"`
	// Pending: that Iridium is yet to be asked to carry it on (Open with it as Resume), as the
	// next time it connects: one this Iridium had before (revived, or of the kind it had for
	// another Iridium's agent before 0.2.108).
	Pending bool `json:"pending,omitempty"`
}

// farSaved: when each one's state was last kept (farKeepEvery apart at most).
type farSaved struct {
	mu sync.Mutex
	at map[string]time.Time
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

// loadFar has the router know each kept one, its last state said while its Iridium is not
// connected.
func (s *Server) loadFar() {
	rows, err := s.st.KeptUnder(farPrefix)
	if err != nil {
		s.logf("server: sessions elsewhere: %v", err)
		return
	}
	for k, v := range rows {
		var r farRow
		id := strings.TrimPrefix(k, farPrefix)
		if v == "" || json.Unmarshal([]byte(v), &r) != nil || r.App == "" {
			continue
		}
		var st api.SessionState
		if b := s.st.Kept(farStatePrefix + id); b != "" && json.Unmarshal([]byte(b), &st) == nil && st.ID == id {
			s.far.Remote(r.App).Seed(st)
		}
		s.far.Put(id, r.App)
		if r.Pending {
			s.farPending.mark(r.App)
		}
	}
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
			s.logf("server: session %s at app %s: carried on as %s there", id, rm.App, got)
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

// farHere makes st, a state of the Iridium that runs it, this one's: what this one keeps of it
// over that one's (its name, group, colour; the channels it is in here; where it was started).
func (s *Server) farHere(st *api.SessionState) {
	o := s.st.Overlay(st.ID)
	st.Name, st.Pinned, st.Workspace, st.Color, st.Order = o.Name, o.Pinned, o.Workspace, api.Color(o.Color), o.Order
	st.Archived, st.Own, st.Launcher, st.Opener, st.Subagent, st.Parent, st.Call = false, false, "", "", false, "", ""
	st.Agents, st.In = s.channelOf(st.ID)
	st.Spawned = s.spawnedOf(st.ID)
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
	st.Offline = false
	b, err := json.Marshal(st)
	if err == nil {
		err = s.st.Keep(farStatePrefix+st.ID, string(b))
	}
	if err != nil {
		s.logf("server: session %s elsewhere: keeping its state: %v", st.ID, err)
	}
}

// farMember is a session of the agent req.Login that app's Iridium shares, made there for
// channel ch here: kept as its, its face the one that Iridium shares it with.
func (s *Server) farMember(ctx context.Context, c caller, ch string, req api.NewMember) (string, error) {
	if err := s.linkMember(req); err != nil {
		return "", err
	}
	rm := s.far.Remote(req.App)
	id, err := rm.Open(ctx, sessions.Open{Login: req.Login, Model: req.Model, Effort: req.Effort, Channel: s.channelName(ch), Nick: req.Nick, Cwd: req.Cwd})
	if err != nil {
		return "", err
	}
	if err := s.keepFar(id, farRow{App: req.App, Login: req.Login}); err != nil {
		return "", err
	}
	avatar := req.Avatar
	if img, _, has, err := s.st.Avatar(loginAvatarKey(req.App, req.Login)); avatar == "" && err == nil && has {
		avatar = "data:image/webp;base64," + base64.StdEncoding.EncodeToString(img)
	}
	if avatar != "" {
		if err := s.carded(c, id, api.NewSession{Avatar: avatar}); err != nil {
			s.logf("server: session %s elsewhere: its face: %v", id, err)
		}
	}
	return id, nil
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
// this one has done with it, and it is forgotten here.
func (s *Server) farLeft(ctx context.Context, id string) {
	r, ok := s.farOf(id)
	if !ok || len(s.ch.Of(id)) > 0 {
		return
	}
	if err := s.far.Remote(r.App).Close(ctx, id); err != nil {
		s.logf("server: session %s elsewhere: telling it done with: %v", id, err)
	}
	s.far.Drop(id)
	for _, k := range []string{farPrefix + id, farStatePrefix + id} {
		if err := s.st.Keep(k, ""); err != nil {
			s.logf("server: session %s elsewhere: forgetting it: %v", id, err)
		}
	}
}

// linkMember checks a member asked for as another Iridium's agent: app is one here, connected,
// and shares login.
func (s *Server) linkMember(req api.NewMember) error {
	info, ok := s.gate().Endpoint(req.App)
	if !ok || !isNode(info) {
		return fmt.Errorf("%w: %q (GET internal/nodes lists them)", errNoNode, req.App)
	}
	if !slices.Contains(s.sharesOf(req.App), req.Login) {
		return fmt.Errorf("%w: %s does not share %q", session.ErrBadRequest, info.Name, req.Login)
	}
	if !s.far.Remote(req.App).Online() {
		return errLinkOld
	}
	return nil
}

// memberNode makes req's Node an ID: "" this one, or another Iridium linked here, then with Agent
// link, App that Iridium and Login the login it shares Agent's kind by (its ID there is the
// kind's; docs/link.md "会话接口"). Before 0.3 one was asked as Machine ("host": this one) or as
// agent link with App and Login; both are still taken.
func (s *Server) memberNode(req *api.NewMember) error {
	ref := cmp.Or(req.Node, req.Machine)
	if req.Agent == agents.Link && ref == "" {
		ref = req.App
	}
	req.Machine = ""
	// A folder at another node (名字:路径) says the node, as any place does (placeRef).
	name, path, placed := place.Split(req.Cwd)
	if ref == "" && placed {
		if id, err := s.placeRef(name); err == nil && id != "" && s.isNodeApp(id) {
			ref = id
		}
	}
	node, err := s.nodeRef(ref)
	if err != nil {
		return err
	}
	req.Node = node
	// Its folder there: the path alone, the node's own; one at another place is none of it.
	if node != "" && placed {
		if id, err := s.placeRef(name); err != nil || id != node {
			return fmt.Errorf("%w: cwd %s: a folder at %s (%s:<path>)", session.ErrBadRequest, req.Cwd, s.nodeName(node), s.nodeName(node))
		}
		req.Cwd = path
	}
	if node == "" {
		if req.Agent == agents.Link {
			return fmt.Errorf("%w: agent link: node, the Iridium that runs it (GET internal/nodes)", session.ErrBadRequest)
		}
		req.App, req.Login = "", ""
		return nil
	}
	if req.Session != "" {
		return fmt.Errorf("%w: a session is added as it is, with no node", session.ErrBadRequest)
	}
	if req.Agent != agents.Link {
		if shares := s.sharesOf(node); req.Agent == "" || !slices.Contains(shares, string(req.Agent)) {
			offers := "none"
			if len(shares) > 0 {
				offers = strings.Join(shares, ", ")
			}
			return fmt.Errorf("%w: %s offers no agent %q here (it offers: %s)", session.ErrBadRequest, s.nodeName(node), req.Agent, offers)
		}
		req.Agent, req.Login = agents.Link, string(req.Agent)
	}
	req.App = node
	return nil
}
