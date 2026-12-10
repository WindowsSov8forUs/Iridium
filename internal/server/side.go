package server

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
)

// The carried state "side" (api.Side): every login's 收件箱 and 收藏 as rows, by its member, a
// stream carrying its caller's alone (sideFor). Worked out again shortly after any of what it is
// made of moves: the list, the unread, the marks, the asks, the favorites, the faces. The desktop
// app reads another Iridium's through it (docs/app.md "跨服"); this Iridium's page draws its own.

const sideKey = "side"

// sideDelay: how long the work gathers before it is done again.
const sideDelay = 300 * time.Millisecond

// sideOf are the states the rows are made of.
var sideOf = []string{"list", "unread", "ats", "needs", "favorites", facesKey}

// watchSide works "side" out as long as ctx lasts, as its states move.
func (s *Server) watchSide(ctx context.Context) {
	sub := s.hub.Subscribe(sideOf)
	defer sub.Close()
	moved := make(chan struct{}, 1)
	go func() {
		_ = sub.Run(ctx, func(string, []byte) error {
			select {
			case moved <- struct{}{}:
			default:
			}
			return nil
		}, func() error { return nil }, func() {})
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-moved:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(sideDelay):
		}
		s.hub.Set(sideKey, s.sideAll())
	}
}

// sideAll is every login's Side, by member, and the host's (this computer's window as no one):
// worked out ahead with them, so a change of its own (a favorite) is sent to its stream as theirs
// are (otae-c, 2026-12-07: the app read this computer's once, as it connected, and never again).
func (s *Server) sideAll() map[string]api.Side {
	all := map[string]api.Side{}
	in := s.sideInput()
	for _, p := range append(s.persons(), s.personOf(caller{Identity: gate.HostIdentity})) {
		all[p.member] = s.sideIn(p, in)
		// The same login on this machine's way in (its local login: the host's rights kept), where
		// it sees more (a guest): its own, for its stream (sideFor).
		if p.app == s.self && p.login != "" {
			lp := p
			lp.local = true
			if own := s.sideIn(lp, in); !reflect.DeepEqual(own, all[p.member]) {
				all[p.member+localSide] = own
			}
		}
	}
	return all
}

// localSide marks a login's Side on this machine's way in, where it is its own (sideAll).
const localSide = "@local"

// sideFor is the state "side" as c's stream carries it: its own; an agent has none. One not among
// the logins worked out ahead (persons: this computer's window, the host, is none of them) has its
// own worked out as it is sent (otae-c, 2026-12-07: the app read this computer's as empty, and
// its favorites were in no other Iridium's page).
func (s *Server) sideFor(c caller, v []byte) []byte {
	var all map[string]json.RawMessage
	if c.byAgent() || json.Unmarshal(v, &all) != nil {
		b, _ := json.Marshal(emptySide())
		return b
	}
	if c.Local {
		if own := all[s.readerOf(c)+localSide]; own != nil {
			return own
		}
	}
	if own := all[s.readerOf(c)]; own != nil {
		return own
	}
	b, _ := json.Marshal(s.sideIn(s.personOf(c), s.sideInput()))
	return b
}

// sideGet is GET /v1/internal/side: the caller's, as it is now.
func (s *Server) sideGet(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.byAgent() {
		reply(w, http.StatusOK, emptySide())
		return
	}
	reply(w, http.StatusOK, s.sideIn(s.personOf(c), s.sideInput()))
}

func emptySide() api.Side {
	return api.Side{Needs: []api.SideRow{}, Done: []api.SideRow{}, Running: []api.SideRow{}, Favs: []api.SideRow{}}
}

// sideInput is what every login's Side is made of alike.
type sideInput struct {
	list  []api.Session
	byID  map[string]api.Session
	needs []api.Need
	faces map[string]string
	ws    map[int64]string // workspaces' names
}

func (s *Server) sideInput() sideInput {
	in := sideInput{list: s.m.Listed(), byID: map[string]api.Session{}, faces: s.facesNow(), ws: map[int64]string{}}
	for _, x := range in.list {
		in.byID[x.ID] = x
	}
	var n api.Needs
	if json.Unmarshal(s.hub.Get("needs"), &n) == nil {
		in.needs = n.Pending
	}
	if ws, err := s.st.Workspaces(); err == nil {
		for _, w := range ws {
			in.ws[w.ID] = w.Name
		}
	}
	return in
}

var working = map[api.Status]bool{api.StatusRunning: true, api.StatusCompacting: true, api.StatusStarting: true}

// sideTree is which of the list are rows and what lights each, as the page's tree has it
// (web/src/tree.ts): a session in a channel lights the channel's; one another started (not a
// person's own) and a subagent at work hang under the topmost row they came from.
type sideTree struct {
	in     sideInput
	member map[string]string // a session in a channel: the channel
	rows   map[string]bool
}

func newSideTree(in sideInput) sideTree {
	t := sideTree{in: in, member: map[string]string{}, rows: map[string]bool{}}
	for _, x := range in.list {
		if x.Channel && !x.Archived {
			for _, a := range x.Agents {
				if a.Session != x.ID {
					t.member[a.Session] = cmp.Or(in.byID[a.Session].WorkChannel, x.ID)
				}
			}
		}
	}
	for _, x := range in.list {
		if x.Archived || x.Subagent || x.Node != "" {
			continue
		}
		if _, ok := t.member[x.ID]; ok && !x.Channel {
			continue
		}
		if !x.Channel && len(x.In) > 0 {
			continue
		}
		if x.Launcher != "" && !x.Own {
			if _, up := in.byID[x.Launcher]; up {
				continue
			}
		}
		t.rows[x.ID] = true
	}
	return t
}

// top is the row id lights ("" none): its own, its channel's, or the topmost it came from.
func (t sideTree) top(id string) string {
	for range 16 {
		if t.rows[id] {
			return id
		}
		if ch, ok := t.member[id]; ok && t.rows[ch] {
			return ch
		}
		x, ok := t.in.byID[id]
		if !ok {
			return ""
		}
		up := cmp.Or(x.Parent, x.Launcher)
		if up == "" || up == id {
			return ""
		}
		id = up
	}
	return ""
}

// lamps are each row's lamp (web/src/chat/channel/lib.ts channelLamp): one of those under it
// waiting, waiting; its own at work; one of its agents at work for it, or one under it at work,
// running; else its own. workers: by row, the sessions at work that light it (its own among them).
func (t sideTree) lamps() (lamps map[string]api.Status, workers map[string][]string) {
	under := map[string][]api.Status{}
	workers = map[string][]string{}
	for id := range t.rows {
		row := t.in.byID[id]
		if l := row.Lamp(); working[l] || l == api.StatusWaiting {
			workers[id] = append(workers[id], id)
		}
		for _, a := range row.Agents {
			if a.Status == "" {
				continue
			}
			if _, listed := t.in.byID[a.Session]; listed {
				continue
			}
			under[id] = append(under[id], a.Status)
			if working[a.Status] || a.Status == api.StatusWaiting {
				workers[id] = append(workers[id], a.Session)
			}
		}
	}
	for _, x := range t.in.list {
		if t.rows[x.ID] || x.Archived || (x.Subagent && x.Done) {
			continue
		}
		at := t.top(x.ID)
		if at == "" {
			continue
		}
		l := x.Lamp()
		under[at] = append(under[at], l)
		if working[l] || l == api.StatusWaiting {
			workers[at] = append(workers[at], x.ID)
		}
	}
	out := map[string]api.Status{}
	for id := range t.rows {
		own := t.in.byID[id].Lamp()
		l := own
		switch {
		case own == api.StatusWaiting || slices.Contains(under[id], api.StatusWaiting):
			l = api.StatusWaiting
		case working[own]:
		case slices.ContainsFunc(under[id], func(s api.Status) bool { return working[s] }):
			l = api.StatusRunning
		}
		out[id] = l
	}
	return out, workers
}

// turnBy is whose turn session id is at work in: its own turn's (originOf); a subagent's is the
// session's that started it, up to the first with a turn.
func (s *Server) turnBy(id string, byID map[string]api.Session) (gate.Identity, bool) {
	for range 16 {
		x, ok := byID[id]
		if !ok || !x.Subagent || x.Parent == "" || x.Parent == id {
			return s.originOf(id)
		}
		id = x.Parent
	}
	return gate.Identity{}, false
}

// sideIn is p's Side.
func (s *Server) sideIn(p person, in sideInput) api.Side {
	out := emptySide()
	c := s.personCaller(p)
	t := newSideTree(in)
	lamps, workers := t.lamps()
	owned := func(o gate.Identity, ok bool) bool {
		return ok && s.memberOf(caller{Identity: o}) == p.member
	}
	// A concrete request has its own origin, which can differ from the session's current turn.
	hasAsk := map[string]bool{}
	for _, n := range in.needs {
		if n.Kind == api.NeedAsk {
			hasAsk[n.Session] = true
		}
	}
	workingForMe := func(row string) bool {
		for _, id := range workers[row] {
			if hasAsk[id] && in.byID[id].Lamp() == api.StatusWaiting {
				continue
			}
			if owned(s.turnBy(id, in.byID)) {
				return true
			}
		}
		return false
	}
	unread := s.unreadIn(p, mapOf(in.list))
	ats := s.atsOf(p)
	seen := func(id string) bool { return t.rows[id] && s.seenBy(c, in.byID[id]) }
	origin := func(n api.Need) (gate.Identity, bool) {
		if n.Kind == api.NeedAsk {
			request := strings.TrimPrefix(n.ID, "ask:"+n.Session+":")
			if o, ok := s.askOriginOf(n.Session, request); ok {
				return o, true
			}
		}
		return s.turnBy(n.Session, in.byID)
	}
	// An entry for each row with a visible request; true if any of them is mine.
	asked := map[string]bool{}
	for _, n := range s.needsFor(c, in.needs) {
		if at := t.top(n.Session); n.Session != "" && at != "" && seen(at) {
			asked[at] = asked[at] || owned(origin(n))
		} else {
			out.Asks++
		}
	}
	row := func(id string) api.SideRow { return s.sideRow(p, in, id, lamps[id], unread, ats) }
	var needs, done, going []api.SideRow
	for _, x := range in.list {
		if !seen(x.ID) {
			continue
		}
		l := lamps[x.ID]
		u := unread[x.ID]
		// A message unread names me (not one to everyone): 需要你 too (otae-c #1042).
		a, at := ats[x.ID]
		atMe := at && !a.Everyone && u.Read < a.Seq
		myAsk, hasRequest := asked[x.ID]
		waiting := hasRequest || l == api.StatusWaiting
		switch {
		case waiting || atMe:
			r := row(x.ID)
			r.Asked = waiting
			r.Mine = atMe || myAsk || workingForMe(x.ID)
			needs = append(needs, r)
		case working[l]:
			if workingForMe(x.ID) {
				going = append(going, row(x.ID))
			}
		case u.Mine && u.N > 0:
			done = append(done, row(x.ID))
		}
	}
	recent := func(a, b api.SideRow) int { return cmp.Compare(b.UpdatedAt, a.UpdatedAt) }
	slices.SortStableFunc(needs, recent)
	slices.SortStableFunc(done, recent)
	slices.SortStableFunc(going, recent)
	out.Needs, out.Done, out.Running = append(out.Needs, needs...), append(out.Done, done...), append(out.Running, going...)
	if favs, err := s.st.Favorites(p.member); err == nil {
		for _, id := range favs {
			if seen(id) {
				out.Favs = append(out.Favs, row(id))
			}
		}
	}
	return out
}

func mapOf(l []api.Session) map[string]api.Session {
	m := make(map[string]api.Session, len(l))
	for _, x := range l {
		m[x.ID] = x
	}
	return m
}

// sideRow is row id as p's sidebar draws it.
func (s *Server) sideRow(p person, in sideInput, id string, lamp api.Status, unread api.ChannelUnreads, ats api.ChannelAts) api.SideRow {
	x := in.byID[id]
	r := api.SideRow{ID: id, Title: cmp.Or(x.Name, x.Title), Agent: x.Agent, Lamp: lamp, Unread: unread[id].N, Last: x.Last, UpdatedAt: x.UpdatedAt, Color: x.Color}
	r.Untitled = r.Title == ""
	r.Quiet = anothers(x, p, in.byID)
	if a, ok := ats[id]; ok {
		r.At = "me"
		if a.Everyone {
			r.At = "all"
		}
	}
	r.Face = faceURL(in.faces, id, x)
	// Its agents' marks as its row here draws them (RowFace): the member's own session's agent.
	kind := func(a api.ChannelAgent) api.Agent { return cmp.Or(in.byID[a.Session].Agent, a.Agent) }
	if x.Channel && len(x.Agents) == 1 {
		r.Agent = cmp.Or(kind(x.Agents[0]), r.Agent)
	}
	if r.Face == "" && len(x.Agents) > 1 {
		for _, a := range x.Agents[:2] {
			r.Agents = append(r.Agents, kind(a))
			if v := in.faces[a.Session]; v != "" {
				r.Faces = append(r.Faces, "/v1/internal/channels/"+url.PathEscape(a.Session)+"/avatar?v="+v)
			} else if a.Avatar != "" {
				r.Faces = append(r.Faces, a.Avatar)
			} else {
				r.Faces = append(r.Faces, "")
			}
		}
	}
	r.Where = in.ws[x.Workspace]
	return r
}

// faceURL is where row x's face is had, as its row draws it (web/src/sidebar.tsx RowFace): its
// channel's own, else its one agent's, else its own; "" none.
func faceURL(faces map[string]string, id string, x api.Session) string {
	if v := faces["c:"+id]; v != "" {
		return "/v1/internal/channels/" + url.PathEscape(id) + "/avatar?of=channel&v=" + v
	}
	solo := id
	if x.Channel && len(x.Agents) == 1 {
		solo = x.Agents[0].Session
	}
	if v := faces[solo]; v != "" && len(x.Agents) <= 1 {
		return "/v1/internal/channels/" + url.PathEscape(solo) + "/avatar?v=" + v
	}
	if x.Channel && len(x.Agents) == 1 && x.Agents[0].Avatar != "" {
		return x.Agents[0].Avatar
	}
	return ""
}

// anothers: x was opened by another app or login than p, or came from one that was (web/src/
// unread.ts anothers): quiet unless said otherwise.
func anothers(x api.Session, p person, by map[string]api.Session) bool {
	for range 16 {
		up, ok := by[cmp.Or(x.Launcher, x.Parent)]
		if !ok || up.ID == x.ID {
			break
		}
		x = up
	}
	return x.Opener != "" && x.Opener != p.id
}
