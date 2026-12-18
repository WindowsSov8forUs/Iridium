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
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/transcript"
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

// sideNow wakes watchSide to recompute and publish "side" without waiting for sideDelay.
func (s *Server) sideNow() {
	if s.closed.Load() || s.sideUrgent == nil {
		return
	}
	select {
	case s.sideUrgent <- struct{}{}:
	default:
	}
}

// watchSide works "side" out as long as ctx lasts, as its states move.
func (s *Server) watchSide(ctx context.Context) {
	sub := s.hub.Subscribe(sideOf)
	moved := make(chan struct{}, 1)
	s.listWG.Go(func() {
		defer sub.Close()
		_ = sub.Run(ctx, func(string, []byte) error {
			select {
			case moved <- struct{}{}:
			default:
			}
			return nil
		}, func() error { return nil }, func() {})
	})
	for {
		urgent := false
		select {
		case <-ctx.Done():
			return
		case <-s.sideUrgent:
			urgent = true
		case <-moved:
		}
		if !urgent {
			timer := time.NewTimer(sideDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-s.sideUrgent:
				timer.Stop()
			case <-timer.C:
			}
		}
		select {
		case <-moved:
		default:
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
	return api.Side{Requests: []api.SideRequest{}, Needs: []api.SideRow{}, Done: []api.SideRow{}, Running: []api.SideRow{}, Favs: []api.SideRow{}}
}

// sideInput is what every login's Side is made of alike.
type sideInput struct {
	nodeName string
	list     []api.Session
	byID     map[string]api.Session
	needs    []api.Need
	far      []api.SessionState
	faces    map[string]string
	ws       map[int64]string // workspaces' names
}

func (s *Server) sideInput() sideInput {
	in := sideInput{nodeName: s.ownName(), list: s.oneNeedsFor(s.m.Listed()), faces: s.facesNow(), ws: map[int64]string{}}
	in.byID = mapOf(in.list)
	if s.far != nil {
		in.far = s.far.FarStates()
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

// oneNeedsFor is l with its channels' need targets each by the ID it is one by here (oneID: a bound
// pair's login here, as web/src/who.ts oneID), so a person's own marks are its in the sidebar.
// A copy where any is not.
func (s *Server) oneNeedsFor(l []api.Session) []api.Session {
	// one is ids by oneID; changed: one of them was not.
	one := func(ids []string) (out []string, changed bool) {
		out = make([]string, len(ids))
		for i, id := range ids {
			out[i] = s.oneID(id)
			changed = changed || out[i] != id
		}
		return out, changed
	}
	var out []api.Session
	for i, x := range l {
		if x.Needs == "" {
			continue
		}
		y := x
		var changed bool
		y.NeedsFor, changed = one(x.NeedsFor)
		y.NeedsMore = slices.Clone(x.NeedsMore)
		for j := range y.NeedsMore {
			var c bool
			y.NeedsMore[j].NeedsFor, c = one(x.NeedsMore[j].NeedsFor)
			changed = changed || c
		}
		if changed {
			if out == nil {
				out = slices.Clone(l)
			}
			out[i] = y
		}
	}
	if out == nil {
		return l
	}
	return out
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
	// A remote member's work channel comes from its state, not the local session list.
	for _, ss := range in.far {
		if ss.WorkChannel != "" && t.member[ss.ID] != "" {
			t.member[ss.ID] = ss.WorkChannel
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

// lamps combines a row's own status with its members' and subagents' activity.
// A wait for this viewer takes priority over running work. workers records who lit each row.
func (t sideTree) lamps(member string, waitingForMe func(string) bool) (lamps map[string]api.Status, workers map[string][]string) {
	lamps = map[string]api.Status{}
	workers = map[string][]string{}
	add := func(row string, x api.Session) {
		// Filter the session's approval status before LampFor adds channel notes and external waits.
		if x.Status == api.StatusWaiting && !waitingForMe(x.ID) {
			x.Status = api.StatusIdle
		}
		l := x.LampFor(member)
		if working[l] || l == api.StatusWaiting {
			workers[row] = append(workers[row], x.ID)
		}
		switch {
		case x.ID == row || l == api.StatusWaiting:
			lamps[row] = l
		case working[l] && !working[lamps[row]] && lamps[row] != api.StatusWaiting:
			lamps[row] = api.StatusRunning
		}
	}
	for id := range t.rows {
		row := t.in.byID[id]
		add(id, row)
		for _, a := range row.Agents {
			if _, listed := t.in.byID[a.Session]; !listed && a.Status != "" {
				add(id, api.Session{ID: a.Session, Status: a.Status})
			}
		}
	}
	for _, x := range t.in.list {
		if t.rows[x.ID] || x.Archived || (x.Subagent && x.Done) {
			continue
		}
		if at := t.top(x.ID); at != "" {
			add(at, x)
		}
	}
	return lamps, workers
}

// turnBy is whose turn session id is at work in: its own turn's (originOf); a subagent's or
// dispatched session's is the session's that started it, up to the first with a turn.
func (s *Server) turnBy(id string, byID map[string]api.Session) (gate.Identity, bool) {
	for range 16 {
		x, ok := byID[id]
		if !ok {
			return s.originOf(id)
		}
		if x.Subagent && x.Parent != "" && x.Parent != id {
			id = x.Parent
			continue
		}
		if x.Launcher != "" && !x.Own && x.Launcher != id {
			if o, ok := s.originOf(id); ok && s.isRealInitiator(o) {
				return o, true
			}
			id = x.Launcher
			continue
		}
		return s.originOf(id)
	}
	return gate.Identity{}, false
}

// sideIn is p's Side.
func (s *Server) sideIn(p person, in sideInput) api.Side {
	out := emptySide()
	out.NodeName = in.nodeName
	c := s.personCaller(p)
	t := newSideTree(in)
	owned := func(o gate.Identity, ok bool) bool {
		return ok && s.memberOf(caller{Identity: o}) == p.member
	}
	ownedByTurn := func(id string) bool {
		if owned(s.turnBy(id, in.byID)) {
			return true
		}
		for _, o := range s.turnInitiators(id) {
			if owned(o, true) {
				return true
			}
		}
		return false
	}
	// A concrete ask can be routed to someone other than the current turn's owner.
	// Keep unrouted asks too, so their waiting lamps cannot fall back to turn ownership.
	hasAsk := map[string]bool{}
	for _, n := range in.needs {
		if n.Kind == api.NeedAsk {
			hasAsk[n.Session] = true
		}
	}
	seen := func(id string) bool { return t.rows[id] && s.seenBy(c, in.byID[id]) }
	asked := map[string]bool{}
	askedSession := map[string]bool{}
	markRequest := func(id string) {
		if id != "" {
			askedSession[id] = true
			if at := t.top(id); at != "" && seen(at) {
				asked[at] = true
				return
			}
		}
		out.Asks++
	}
	for _, n := range s.needsFor(c, in.needs) {
		if !s.offerSideRequest(c, n) {
			continue
		}
		out.Requests = append(out.Requests, s.sideRequest(c, n, t))
		markRequest(n.Session)
	}
	for _, ss := range in.far {
		if len(ss.Asks) == 0 {
			continue
		}
		hasAsk[ss.ID] = true
		if ss.Offline {
			continue
		}
		for _, a := range s.approvalsOf(c, ss.Session, ss.Asks) {
			card := a.Ask.Card
			n := api.Need{ID: card.ID, Kind: api.NeedAsk, Session: a.Session, Name: a.Name, Asker: string(a.Agent), Card: card}
			r := s.sideRequest(c, n, t)
			if r.Channel == "" {
				r.Channel = a.Session
			}
			out.Requests = append(out.Requests, r)
			markRequest(a.Session)
		}
		// approvalsOf handles permissions. Questions and plans stay in the channel.
		for _, a := range ss.Asks {
			if a.Kind != "question" && a.Kind != "plan" {
				continue
			}
			approvers, configured := s.askApproversFor(ss.ID)
			if _, routed := s.routedAsk(c, ss.ID, a.RequestID, approvers, configured, p.member); routed {
				markRequest(ss.ID)
			}
		}
	}
	out.Badge = &api.SideBadge{Approvals: len(out.Requests)}
	lamps, workers := t.lamps(p.member, func(id string) bool {
		if hasAsk[id] {
			return askedSession[id]
		}
		return ownedByTurn(id)
	})
	workingForMe := func(row string) bool { return slices.ContainsFunc(workers[row], ownedByTurn) }
	unread := s.unreadIn(p, in.byID)
	ats := s.atsOf(p)
	if len(ats) != 0 {
		ms, err := s.st.UnreadMentions(p.member)
		if err != nil {
			s.logf("side mentions: %v", err)
		}
		for _, m := range ms {
			if _, ok := ats[m.Channel]; !ok || !seen(m.Channel) || m.Seq <= unread[m.Channel].Read {
				continue
			}
			text := transcript.FilesAsWords(satori.AtWords(satori.ForwardWords(m.Text), s.nameOfID))
			out.Mentions = append(out.Mentions, api.SideMention{Channel: m.Channel, Seq: m.Seq, Sender: m.Name, Text: head(strings.Join(strings.Fields(text), " "), 160)})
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
		mentioned := at && u.Read < a.Seq
		out.Badge.Mention = out.Badge.Mention || mentioned
		out.Badge.Unread = out.Badge.Unread || u.N > 0
		out.Badge.Running = out.Badge.Running || working[l]
		atMe := mentioned && !a.Everyone
		waiting := asked[x.ID] || l == api.StatusWaiting
		switch {
		case waiting || atMe:
			r := row(x.ID)
			r.Asked = waiting
			n, me := x.NeedOf(p.member)
			r.NeedsMe = x.Channel && me && (len(n.NeedsFor) > 0 || u.Mine || !anothers(x, p, in.byID))
			r.Mine = atMe || asked[x.ID] || r.NeedsMe || workingForMe(x.ID)
			needs = append(needs, r)
		case working[l]:
			if workingForMe(x.ID) {
				going = append(going, row(x.ID))
			}
		case u.Mine && u.N > 0:
			done = append(done, row(x.ID))
		}
		if !waiting && !atMe && (mentioned || u.N > 0) && (working[l] || !u.Mine) {
			out.Unread = append(out.Unread, row(x.ID))
		}
	}
	recent := func(a, b api.SideRow) int { return cmp.Compare(b.UpdatedAt, a.UpdatedAt) }
	slices.SortStableFunc(needs, recent)
	slices.SortStableFunc(done, recent)
	slices.SortStableFunc(going, recent)
	slices.SortStableFunc(out.Unread, recent)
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

func (s *Server) offerSideRequest(c caller, n api.Need) bool {
	if n.Kind != api.NeedAsk {
		return true
	}
	approvers, configured := s.askApproversFor(n.Session)
	request := strings.TrimPrefix(n.ID, "ask:"+n.Session+":")
	_, routed := s.routedAsk(c, n.Session, request, approvers, configured, s.memberOf(c))
	return routed
}

func (s *Server) sideRequest(c caller, n api.Need, t sideTree) api.SideRequest {
	ch := t.top(n.Session)
	if n.Kind == api.NeedAsk && (ch == "" || ch == n.Session) {
		for _, id := range s.askScopeChannels(n.Session) {
			if s.seesID(c, id) {
				ch = id
				break
			}
		}
	}
	entry := t.in.byID[ch]
	name := cmp.Or(entry.Name, entry.Title)
	if name == "" && ch != "" && s.ch != nil {
		if info, found := s.ch.Channel(ch); found {
			name = info.Name
		}
	}

	r := api.SideRequest{ID: n.ID, Kind: n.Kind, Session: n.Session, Channel: ch, Agent: n.Asker,
		Name: cmp.Or(name, n.Name), CreatedAt: n.CreatedAt}
	if n.Card == nil {
		r.Summary = n.Name
		if n.Kind == api.NeedLoginJoin || n.Kind == api.NeedComputerLeave {
			r.Allow, r.Deny = "allow", "deny"
		}
		return r
	}
	card := n.Card
	r.Agent = cmp.Or(n.Name, n.Asker)
	// Match by session: the last speaker and the agent requesting approval can differ.
	actor := t.in.byID[n.Session]
	r.Harness, r.Color = cmp.Or(actor.Agent, api.Agent(n.Asker)), actor.Color
	node := cmp.Or(actor.Node, ident.Node(n.Session))
	if v := t.in.faces[n.Session]; v != "" {
		r.Face = agentFaceURL(n.Session, v)
	}
	for _, a := range entry.Agents {
		if a.Session == n.Session {
			r.Agent = cmp.Or(a.Nick, r.Agent)
			r.Harness = cmp.Or(a.Agent, r.Harness)
			r.Face = cmp.Or(r.Face, a.Avatar)
			r.Color = cmp.Or(a.Color, r.Color)
			node = cmp.Or(a.Node, node)
			break
		}
	}
	if node != "" && node != s.self {
		r.NodeName = s.nodeName(node)
	}
	words := card.Summary
	if card.Kind == "permission" && card.Title != "" {
		words = append([]string{card.Title}, words...)
	}
	r.Summary = head(strings.Join(strings.Fields(strings.Join(words, " ")), " "), 180)
	r.Allow, r.Deny = quickOptions(card)
	return r
}

func quickOptions(c *api.Card) (string, string) {
	if len(c.Multi) != 0 {
		return "", ""
	}
	yes, no := "allow", "deny"
	switch c.Kind {
	case "plan":
		yes, no = "approve", "reject"
	case "permission":
	default:
		return "", ""
	}
	haveYes, haveNo := false, false
	for _, o := range c.Options {
		if o.Group != 0 {
			return "", ""
		}
		switch o.ID {
		case yes:
			haveYes = true
		case no:
			haveNo = true
		case "always":
			if c.Kind != "permission" {
				return "", ""
			}
		default:
			return "", ""
		}
	}
	if !haveYes || !haveNo {
		return "", ""
	}
	return yes, no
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
	n, _ := x.NeedOf(p.member) // the mark p sees
	r := api.SideRow{ID: id, Title: cmp.Or(x.Name, x.Title), Agent: x.Agent, Lamp: lamp, Unread: unread[id].N, Last: x.Last, UpdatedAt: x.UpdatedAt, Color: x.Color, Needs: n.Needs, NeedsNames: n.NeedsNames}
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
		seen := map[string]bool{}
		for _, a := range x.Agents {
			ag := kind(a)
			var face, key string
			if v := in.faces[a.Session]; v != "" {
				face = "/v1/internal/channels/" + url.PathEscape(a.Session) + "/avatar?v=" + v
				key = "v:" + v
			} else if a.Avatar != "" {
				face = a.Avatar
				key = sideFaceToken(a.Avatar)
			} else if _, known := in.faces[a.Session]; known || len(in.faces) == 0 {
				key = "logo:" + string(ag)
			} else {
				key = "id:" + a.Session
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			r.Agents = append(r.Agents, ag)
			r.Faces = append(r.Faces, face)
			if len(r.Faces) >= 4 {
				break
			}
		}
	}
	r.Where = in.ws[x.Workspace]
	return r
}

// sideFaceToken extracts an immutable content-hash token ("v:<hash>") from a face URL when its
// ?v= query parameter carries one (matching web/src/piccache.tsx picToken), else returns raw.
func sideFaceToken(raw string) string {
	u, err := url.Parse(raw)
	if err == nil {
		if v := u.Query().Get("v"); isFaceHash(v) {
			return "v:" + v
		}
	}
	return raw
}

func isFaceHash(v string) bool {
	s := strings.TrimPrefix(v, "g")
	if len(s) < 12 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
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
