package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/pathsafe"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Inside the channels and folder groups given to it, a guest acts as a member (kumo,
// 2026-12-07): it stops and steers the agents' turns, adds and takes out agents, sets their
// model, effort, preset and a mode that asks, renames, pins, colours and archives the channel,
// makes a channel in a folder group given to it, reads the channel's commands. What runs on or
// reaches the host beyond the agents themselves (terminals, files, scripts run, secrets,
// computers, approvals) stays with those not guests (guest.go). A guest login of this node, in
// person or an agent of a turn it started; never an app's (its own fixed rule, kumo 2026-12-04).

// bypassModes are the approval modes that ask nobody about anything: a guest puts no agent in one
// (an agent in one already stays).
var bypassModes = []string{"bypassPermissions", "dontAsk", "danger-full-access"}

// errBypassMode: a guest asked for a mode that asks nobody.
var errBypassMode = &access.Denied{Reason: "a guest sets only a mode that asks or is stricter, not bypassPermissions, dontAsk or danger-full-access"}

// errNonGuestHere: a guest would archive a channel someone not a guest is in.
var errNonGuestHere = &access.Denied{Reason: "someone not a guest is in this channel: one not a guest archives it"}

// guestActs: c, a guest login of this node in person or an agent of a turn it started, or a login
// of another Iridium (isLinkCaller), acts in channel ch as one of its members: ch is a channel it
// enters (another Iridium's: one its link shares); for an agent, one its session is in too.
func (s *Server) guestActs(c caller, ch string) bool {
	if c.script != "" || s.ch == nil || s.nonGuest(c) {
		return false
	}
	if _, is := s.ch.Channel(ch); !is {
		return false
	}
	if c.byAgent() && (c.session == "" || !s.ch.In(ch, c.session)) {
		return false
	}
	if !c.Web() {
		return s.nonGuestAt(c, ch)
	}
	return s.entersHere(c, ch)
}

// guestSteers: c acts (guestActs) in channel id, or in a channel session id's agent is a member of.
func (s *Server) guestSteers(c caller, id string) bool {
	if s.guestActs(c, id) {
		return true
	}
	return s.ch != nil && slices.ContainsFunc(s.ch.Of(id), func(ch string) bool { return s.guestActs(c, ch) })
}

// inGuestTurn guards controls that act on a running turn, after the caller has
// passed the session's access check. A newer queued call can belong to a
// different channel from the input the running turn actually took.
func (s *Server) inGuestTurn(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, id := callerOf(r), r.PathValue("id")
		if !s.nonGuest(c) {
			call, ok := s.route.WorkChannel(id)
			ch := call.Channel
			if !ok {
				ch = s.route.Current(id)
			}
			if ch != "" && !s.guestActs(c, ch) {
				forbid(w, &access.Denied{Reason: "a guest stops and steers the turns run for a channel it is in"})
				return
			}
		}
		h(w, r)
	}
}

// guestSub: what a guest may do at /v1/internal/sessions/{id}/sub of an agent in its channel
// (guestSteers): stop its turn, its tasks, go on with or steer its queue; set its model, mode,
// effort, preset, ultracode, name; read its state (guestView), presets, quota, what it was given
// there.
func guestSub(method, sub string) bool {
	first, rest, _ := strings.Cut(sub, "/")
	switch method {
	case http.MethodGet, http.MethodHead:
		return slices.Contains([]string{"", "presets", "quota", "injections"}, sub)
	case http.MethodPost:
		return slices.Contains([]string{"interrupt", "stop", "continue"}, sub) ||
			first == "tasks" && strings.HasSuffix(rest, "/stop") && strings.Count(rest, "/") == 1 ||
			first == "queue" && strings.HasSuffix(rest, "/steer") && strings.Count(rest, "/") == 1
	case http.MethodPut:
		return slices.Contains([]string{"model", "mode", "effort", "preset", "ultracode"}, sub)
	case http.MethodPatch:
		return sub == ""
	}
	return false
}

// guestOnSession: c, a guest, may do method sub of session id (guestSub, guestSteers).
func (s *Server) guestOnSession(c caller, method, id, sub string) bool {
	return guestSub(method, sub) && s.guestSteers(c, id)
}

// steers lets h act on session {id} for a caller that may use it, or for a guest of a channel
// it is in (guestSteers).
func (s *Server) steers(h http.HandlerFunc) http.HandlerFunc {
	use := s.use(h)
	return func(w http.ResponseWriter, r *http.Request) {
		if c := callerOf(r); !s.nonGuest(c) && s.guestSteers(c, r.PathValue("id")) {
			h(w, r)
			return
		}
		use(w, r)
	}
}

// guestHere: c is a guest acting in the channel the request's {id} names (guestActs).
func (s *Server) guestHere(c caller, r *http.Request) bool {
	// A local login may manage a remote channel only under its own grant
	// there. The provider checks the channel against the shared groups.
	if app, _, remote := s.remoteID(r.PathValue("id")); remote && c.Web() {
		grant, _ := s.receivedGrant(c, app)
		return grant.Bash
	}
	ch, _, err := s.seeingChannel(c, r.PathValue("id"))
	return err == nil && s.guestActs(c, ch)
}

// guestHereOr is guestHere, or ok says c may.
func (s *Server) guestHereOr(ok func(c caller, r *http.Request) bool) func(c caller, r *http.Request) bool {
	return func(c caller, r *http.Request) bool { return s.guestHere(c, r) || ok(c, r) }
}

// webGuest: c is a guest login of this node or an agent of a turn it started (not an app): it reads
// what it picks an agent to add from (choices, roles, personas).
func (s *Server) webGuest(c caller, r *http.Request) bool {
	return c.Web() && c.script == "" && r.URL.Query().Get("node") == "" && r.URL.Query().Get("app") == ""
}

// readsChoices: c reads what an agent to add or of a channel may run with (choices, roles,
// personas): a guest (webGuest), or another Iridium's login, whose model menu of an agent of a
// channel shared with it, and whose + there, list them (docs/link.md "对方 agent 的操作").
func (s *Server) readsChoices(c caller, r *http.Request) bool {
	q := r.URL.Query()
	return s.webGuest(c, r) || s.linkRights(c).Bash && (q.Get("node") == "" && q.Get("app") == "" || s.nonGuestAt(c, q.Get("channel")))
}

// nonGuestAt: c acts on channel or session id as one not a guest, judged as its person (an
// agent's: its turn's, whose rights it has, as here): one not a guest (nonGuest), or another
// Iridium (its TOKEN, a person's login, an agent's of a turn of a person there; a turn it called
// here) and id is a channel its link shares, an agent of one (linkRecord) or a session this one
// runs for it (linkPeer.Owns; docs/link.md "Link 互信"; its guests get nothing of a link, which
// that Iridium holds back). The one check of it.
func (s *Server) nonGuestAt(c caller, id string) bool {
	return s.nonGuestAtGuild(c, id, func() (int64, bool) { return s.guildOf(id) })
}

func (s *Server) nonGuestAtGuild(c caller, id string, guild func() (int64, bool)) bool {
	if s.nonGuest(c) {
		return true
	}
	l, _, ok := s.turnLink(c)
	if !ok || !s.linkRights(c).Bash || s.ch == nil || id == "" {
		return false
	}
	if _, is := s.ch.Channel(id); is {
		g, found := guild()
		return found && l.Shares(g)
	}
	return s.linkRecord(l, id) || linkPeer{s: s, l: l}.Drives(id)
}

// linkNonGuest: c is another Iridium's, in channel {id} its link shares (nonGuestAt): one not a
// guest there (rule one, kumo #760, #823).
func (s *Server) linkNonGuest(c caller, r *http.Request) bool {
	return s.isLinkCaller(c) && s.nonGuestAt(c, r.PathValue("id"))
}

// usesAgent returns the session c may use in ch. A guest acting there may
// also use an agent in that channel or one the channel archived.
func (s *Server) usesAgent(c caller, ch, id string) (*api.SessionState, error) {
	if s.guestActs(c, ch) && (s.ch.In(ch, id) || s.st.Kept(archivedKey(ch, ident.AgentOf(s.self, id))) != "") {
		return s.ss.State(id)
	}
	return s.using(c, id)
}

// joinsItself is c, another Iridium's agent by its login there ("agent:<session>"), putting its
// own session in channel ch, one its link shares (nonGuestAt; docs/link.md "加入"), as that agent's
// ir here is (linkAgent): its session kept as that Iridium's (far:), a member here as one that
// Iridium runs for a channel here is, driven by this one (that one let it, as it asked). False:
// c is none such.
func (s *Server) joinsItself(c caller, ch string, req api.NewMember) (caller, bool) {
	callerSID, ok := strings.CutPrefix(c.Login, ident.AgentPrefix)
	target := req.Session
	if !ok || callerSID == "" || target == "" || !s.isLinkCaller(c) || !s.nonGuestAt(c, ch) {
		return caller{}, false
	}
	if s.ch != nil {
		if _, is := s.ch.Channel(target); is {
			return caller{}, false
		}
	}
	if s.m != nil {
		if _, err := s.m.State(target); err == nil {
			return caller{}, false
		}
	}
	if r, far := s.farOf(target); !far {
		if err := s.keepFar(target, farRow{App: c.App}); err != nil {
			s.logf("server: %s of app %s, joining %s: %v", target, c.App, ch, err)
			return caller{}, false
		}
	} else if r.App != c.App {
		return caller{}, false
	}
	return s.linkAgent(c.Identity, target)
}

// guestMember checks a new member a guest adds to channel ch (memberAdd, a new channel's): a new
// agent of this node, started in the channel's folder; no session there is, no other folder, no
// other Iridium's.
func guestMember(req api.NewMember) error {
	if req.Session != "" || req.Cwd != "" || req.Node != "" || req.Agent == agents.Link {
		return &access.Denied{Reason: "a guest adds a new agent of this Iridium, started in the channel's folder"}
	}
	return nil
}

// guestMode checks the mode a guest starts or sets an agent of kind in: none of bypassModes; none
// given, the agent's own default unless it is one of them, then the first of its modes that is
// neither one nor read-only nor plan (dsh: workspace-write).
func guestMode(kind api.Agent, mode string) (string, error) {
	if slices.Contains(bypassModes, mode) {
		return "", errBypassMode
	}
	if mode != "" {
		return mode, nil
	}
	info, ok := agents.Get(kind)
	if !ok || !slices.Contains(bypassModes, info.Caps.DefaultMode) {
		return "", nil
	}
	for _, m := range info.Caps.Modes {
		if !slices.Contains(bypassModes, m) && m != "read-only" && m != "plan" {
			return m, nil
		}
	}
	return "", errBypassMode
}

// guestSetMode checks mode, which guest c sets for session id (PUT …/mode).
func (s *Server) guestSetMode(id, mode string) error {
	st, err := s.ss.State(id)
	if err != nil {
		return err
	}
	if slices.Contains(bypassModes, mode) {
		return errBypassMode
	}
	if mode == "" {
		if info, ok := agents.Get(st.Agent); ok && slices.Contains(bypassModes, info.Caps.DefaultMode) {
			return errBypassMode
		}
	}
	return nil
}

// guestPatch checks what a guest changes of channel or agent id (patchAs): of a channel it acts
// in, its name, pin, colour, place in the list, and archiving it where none but guests are
// (nonGuestsIn); not its folder group. Of an agent of one, its name and colour.
func (s *Server) guestPatch(c caller, id string, p api.SessionPatch) error {
	// Another Iridium's: as one not a guest (nonGuestAt).
	if s.nonGuestAt(c, id) {
		return nil
	}
	if s.guestActs(c, id) {
		if p.Workspace != nil || p.Detach != nil {
			return errGuest
		}
		if p.Archived != nil && s.nonGuestsIn(id) {
			return errNonGuestHere
		}
		return nil
	}
	if s.guestSteers(c, id) && (p == api.SessionPatch{Name: p.Name, Color: p.Color}) {
		return nil
	}
	return errGuest
}

// nonGuestsIn: someone not a guest is in channel ch: it made it, is named among its people by
// its own name (everyone, an app's all do not count), or said something there. The host, or a
// login of this node not a guest.
func (s *Server) nonGuestsIn(ch string) bool {
	nonGuest := func(id string) bool {
		if id == gate.HostID {
			return true
		}
		info, ok := s.gate().Endpoint(id)
		return ok && (info.Host() || info.Kind == gate.KindPanel && !s.guestLogin(info.ID))
	}
	if c, ok := s.ch.Channel(ch); ok && c.Creator != "" && nonGuest(c.Creator) {
		return true
	}
	for _, p := range s.ch.People(ch) {
		if node, login, ok := ident.Login(p); ok && (node == s.self && nonGuest(login) || node == gate.HostID) {
			return true
		}
	}
	authors, err := s.st.ChannelAuthors(ch)
	if err != nil {
		s.logf("server: who spoke in %s: %v", ch, err)
		return true
	}
	return slices.ContainsFunc(authors, nonGuest)
}

// guestChannel checks a channel guest c makes (channel.create): in a folder group given to it
// (req.Workspace), of this computer, its folder that group's or one under it (none: the
// group's). People are the default ones; its agents as a guest adds them (guestMember).
// Another Iridium's (isLinkCaller): in a group its link shares, in its folder, as one not a
// guest within it: who speaks there as it says, its agents in a mode it picks (create).
func (s *Server) guestChannel(c caller, req *api.NewSession) error {
	l, _, linked := s.turnLink(c)
	// Another Iridium's: in a folder group its link shares.
	given := func(g int64) bool {
		if linked {
			return l.Shares(g) && s.linkRights(c).Allows(g)
		}
		return c.Web() && s.can(c.Identity, store.Host).Allows(g)
	}
	if req.Workspace == 0 || !given(req.Workspace) {
		return &access.Denied{Reason: "a guest makes a channel in a folder group given to it (guild_id)"}
	}
	g, err := s.st.Workspace(req.Workspace)
	if err != nil {
		return fmt.Errorf("%w: %d: no such folder group", session.ErrBadRequest, req.Workspace)
	}
	gp := place.FromKey(g.Path)
	if gp.App != "" {
		return &access.Denied{Reason: "a guest makes a channel in a folder group of this computer"}
	}
	if req.Computer != "" || req.Node != "" {
		return &access.Denied{Reason: "a guest makes a channel in its folder group's folder"}
	}
	if req.Members != nil {
		if len(req.Members.People) > 0 && !linked {
			return &access.Denied{Reason: "a guest does not set who speaks in a channel"}
		}
		for _, a := range req.Members.Agents {
			if err := guestMember(a); err != nil {
				return err
			}
		}
	}
	return nil
}

// guestUnder checks, after where, that guest c's new channel's folder is folder group g's or
// one under it.
func (s *Server) guestUnder(ctx context.Context, c caller, req *api.NewSession) error {
	if s.nonGuest(c) {
		return nil
	}
	g, err := s.st.Workspace(req.Workspace)
	if req.Cwd != "" {
		req.Cwd = filepath.Clean(req.Cwd) // no "..": under it as written
	}
	if err == nil && g.Path == "" {
		dir, e := s.scratchAt(ctx, "")
		if e != nil {
			return e
		}
		if req.Computer == "" && req.Cwd == dir {
			return nil
		}
		return &access.Denied{Reason: "an unbound group uses the scratch directory"}
	}
	if err != nil || req.Computer != "" || !pathsafe.Within(req.Cwd, g.Path) {
		return &access.Denied{Reason: "a guest makes a channel in its folder group's folder or one under it"}
	}
	return nil
}

// guestView is agent session st as a guest of a channel it is in sees it (guestSteers): what it
// is and runs with, to stop it and pick its model, effort and mode; its queue only of the
// channels the guest acts in; nothing of its record, its asks, its tasks or its work elsewhere.
func (s *Server) guestView(c caller, st *api.SessionState) *api.SessionState {
	out := &api.SessionState{
		Session: api.Session{ID: st.ID, Agent: st.Agent, Name: st.Name, Status: st.Status, CompactingSince: st.CompactingSince,
			Hosted: st.Hosted, Live: st.Live, Archived: st.Archived, Node: st.Node, UpdatedAt: st.UpdatedAt},
		Asks: []api.Ask{}, Tasks: []api.Task{}, Queue: []api.Queued{},
		Model: st.Model, Mode: st.Mode, Proc: st.Proc, Pick: st.Pick, Effort: st.Effort, EffortNow: st.EffortNow,
		Models: st.Models, Efforts: st.Efforts, Preset: st.Preset, Ultracode: st.Ultracode, AgentName: st.AgentName,
	}
	for _, m := range st.Modes {
		if !slices.Contains(bypassModes, m) || m == st.Mode {
			out.Modes = append(out.Modes, m)
		}
	}
	for _, q := range st.Queue {
		if q.Channel != "" && s.guestActs(c, q.Channel) {
			out.Queue = append(out.Queue, q)
		}
	}
	return out
}

// guestViewJSON is state v (a session's, JSON) as guestView has it; "null" if it is not one.
func (s *Server) guestViewJSON(c caller, v []byte) []byte {
	var st api.SessionState
	if json.Unmarshal(v, &st) != nil || st.ID == "" {
		return []byte("null")
	}
	b, _ := json.Marshal(s.guestView(c, &st))
	return b
}
