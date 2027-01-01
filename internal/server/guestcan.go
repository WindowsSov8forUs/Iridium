package server

import (
	"cmp"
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
	"github.com/kumoSleeping/iridium/internal/fault"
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
var errBypassMode = &access.Denied{Kind: fault.BypassMode, What: "a mode that asks nobody (bypassPermissions, dontAsk, danger-full-access)", Need: access.NeedBash, Rule: "without it, a mode that asks or is stricter"}

// errNonGuestHere: a guest would archive a channel someone not a guest is in.
var errNonGuestHere = &access.Denied{What: "archiving this channel", Need: access.NeedBash, Rule: "someone with it is in the channel"}

// guestActs: c, a non-bash login of this node (admin without bash, user, user[guilds]) in person
// or an agent of a turn it started, or a login of another Iridium (admin, user, user[guilds] on a
// shared guild — never a return-only visit), acts in channel ch as one of its members.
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
	if l, _, ok := s.turnLink(c); ok {
		if !l.On {
			return false
		}
		g, found := s.guildOf(ch)
		return found && s.sharedChannel(c, l, g)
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
				s.forbid(w, r, &access.Denied{What: "stopping or steering this turn", Need: access.NeedBash, Rule: "without it, only the turns run for a channel you act in"})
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
	case http.MethodDelete:
		return sub == "turn/permission"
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
	// Forward remote channel management to the provider, which checks live
	// rights against the channel's group (docs/may.md rule 3).
	if app, _, remote := s.remoteID(r.PathValue("id")); remote {
		return s.readsShared(c, app) == nil
	}
	ch, _, err := s.seeingChannel(c, r.PathValue("id"))
	return err == nil && s.guestActs(c, ch)
}

// guestHereOr is guestHere, or ok says c may.
func (s *Server) guestHereOr(ok func(c caller, r *http.Request) bool) func(c caller, r *http.Request) bool {
	return func(c caller, r *http.Request) bool { return s.guestHere(c, r) || ok(c, r) }
}

// webGuest: c is a guest login of this node or an agent of a turn it started (not an app): it reads
// what it picks an agent to add from (choices, templates, appearances, personas).
func (s *Server) webGuest(c caller, r *http.Request) bool {
	return c.Web() && c.script == "" && r.URL.Query().Get("node") == "" && r.URL.Query().Get("app") == ""
}

// readsChoices: c reads what an agent to add or of a channel may run with (templates, appearances, personas,
// model avatars): any web login (with host or guild access) or any linked caller with an offered
// Harness or group/all access.
func (s *Server) readsChoices(c caller, r *http.Request) bool {
	return s.readsChoicesFor(c, r, "")
}

// The channel host checks its own guest and hop rules for the second node.
func (s *Server) readsCardLibrary(c caller, r *http.Request) bool {
	q := r.URL.Query()
	if c.Web() && c.script == "" && q.Get("node") != "" {
		if app, _, ok := s.remoteID(q.Get("channel")); ok {
			return s.readsShared(c, app) == nil
		}
	}
	return s.readsChoices(c, r)
}

// readsAgentChoices guards GET /v1/internal/agents/{agent}/choices: bare local model lookups
// follow the caller's Harness intersected with the Link's Offered kinds (no group requirement).
func (s *Server) readsAgentChoices(c caller, r *http.Request) bool {
	return s.readsChoicesFor(c, r, api.Agent(r.PathValue("agent")))
}

func (s *Server) readsChoicesFor(c caller, r *http.Request, bareKind api.Agent) bool {
	q := r.URL.Query()
	if s.hasAll(c) || s.webGuest(c, r) {
		return true
	}
	if s.forwardsForTurnOrWeb(c) && q.Get("node") != "" && q.Get("channel") == "" {
		if app, err := s.nodeRef(q.Get("node")); err == nil && app != "" {
			return s.readsShared(c, app) == nil
		}
	}
	l, _, ok := s.turnLink(c)
	if !ok {
		return false
	}
	a := s.linkRights(c)
	if bareKind != "" && q.Get("node") == "" && q.Get("app") == "" && q.Get("channel") == "" {
		return offersHarness(l, a, bareKind)
	}
	return (hasOfferedHarness(l, a) || a.All || len(a.Guilds) > 0) && (q.Get("node") == "" && q.Get("app") == "" || s.nonGuestAt(c, q.Get("channel")) || s.guestActs(c, q.Get("channel")))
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
	// Bash where it sees: everywhere with every group, else in its groups (kumo #810: one with
	// Bash need not see every channel).
	if a := s.canHost(c); a.Bash {
		if a.All {
			return true
		}
		if g, found := guild(); found && a.Allows(g) {
			return true
		}
	}
	l, _, ok := s.turnLink(c)
	if !ok || s.ch == nil || id == "" {
		return false
	}
	return s.anyLinkHolder(c, func(la store.Access) bool {
		if !la.Bash {
			return false
		}
		if _, is := s.ch.Channel(id); is {
			g, found := guild()
			return found && l.Shares(g) && la.Allows(g)
		}
		return s.linkRecord(l, id) || linkPeer{s: s, l: l}.Drives(id)
	})
}

func (s *Server) forwardsForTurnOrWeb(c caller) bool {
	return (c.Web() || (c.session != "" && !s.isLinkCaller(c))) && c.script == ""
}

// linkNonGuest: c is another Iridium's, in channel {id} its link shares (nonGuestAt): one not a
// guest there (rule one, kumo #760, #823).
func (s *Server) linkNonGuest(c caller, r *http.Request) bool {
	if app, _, remote := s.remoteID(r.PathValue("id")); remote && s.forwardsForTurnOrWeb(c) {
		return s.readsShared(c, app) == nil
	}
	return s.isLinkCaller(c) && s.nonGuestAt(c, r.PathValue("id"))
}

// usesAgent returns the session c may use in ch. A guest acting there may
// also use an agent in that channel or one the channel archived.
func (s *Server) usesAgent(c caller, ch, id string) (*api.SessionState, error) {
	if s.guestActs(c, ch) && (s.ch.In(ch, id) || s.st.Kept(archivedKey(ch, s.agentID(id))) != "") {
		return s.usingState(id)
	}
	return s.using(c, id)
}

// linkNamedSession checks a Link caller that names a session's node explicitly
// (session=<node>/<session>, or node with session). Only a session this node
// already holds on that node, visible and usable by the caller, proceeds; an
// agent naming its own node is refused here too so it cannot bypass joinsThere.
func (s *Server) linkNamedSession(ctx context.Context, c caller, ch string, req *api.NewMember) error {
	refused := &access.Denied{
		What: "adding an existing session to a channel",
		Rule: "over a Link an agent brings in only itself or one beside it in its channel, by its ID alone; any other session is brought in from " +
			s.ownName() + ", by one of its own people or an agent in a turn they called there (POST internal/channels/" + ch + "/members session=<node>/<session>)",
	}
	if strings.HasPrefix(c.Login, ident.AgentPrefix) && req.App == c.App {
		return refused
	}
	id, err := s.sessionArg(ctx, c, req.Session)
	if err != nil || id == "" {
		return refused
	}
	if _, is := s.ch.Channel(id); is {
		return refused
	}
	r, far := s.farOf(id)
	if req.App != "" {
		if !far || r.App != req.App {
			return refused
		}
	} else if far {
		return refused
	}
	if !slices.ContainsFunc(s.ch.Of(s.st.Now(id)), func(inCh string) bool { return s.entersHere(c, inCh) }) &&
		s.st.Kept(archivedKey(ch, s.agentID(id))) == "" {
		return refused
	}
	agentSt, err := s.usesAgent(c, ch, id)
	if err != nil || agentSt.Channel {
		return refused
	}
	req.Session, req.Node, req.App = id, "", ""
	return nil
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
	if _, ok := s.linkAgent(c.Identity, target, ""); !ok {
		return caller{}, false
	}
	a := c
	a.agent, a.session, a.via = true, target, c.App
	a.Identity.Session = target
	return a, true
}

// guestMember checks a new member c, not Member here, adds to a channel (memberAdd, a new
// channel's): a new agent of this node in the channel's folder; with User here, an agent offered
// by a linked node too (checked via readsShared).
func (s *Server) guestMember(c caller, ch string, req api.NewMember) error {
	// memberNode converts a kind to a Link login before a channel invite.
	// Accept only a new agent explicitly offered to this person. The provider
	// checks the live grant again on Open. A custom directory also needs Bash.
	if req.Node != "" && req.Session == "" && c.Web() && c.script == "" {
		if node, err := s.nodeRef(req.Node); err == nil && node != "" {
			if a, ok := s.receivedGrant(c, node); ok {
				if a.Bash && s.hasAll(c) {
					return nil
				}
				kind := req.Agent
				if kind == agents.Link && req.App == node {
					kind = api.Agent(req.Login)
				}
				if kind.Known() && (req.Cwd == "" || a.Bash) && api.MachineGrant(a).Uses(kind) &&
					slices.Contains(s.offeredLogins(node), string(kind)) && s.readsShared(c, node) == nil {
					return nil
				}
			}
		}
	}
	if req.Node != "" && req.Session == "" && !c.Web() && s.forwardsForTurnOrWeb(c) {
		if node, err := s.nodeRef(req.Node); err == nil && node != "" {
			kind := req.Agent
			if kind == agents.Link && req.App == node {
				kind = api.Agent(req.Login)
			}
			if kind.Known() && s.readsShared(c, node) == nil {
				return nil
			}
		}
	}
	rule := "without it, a new agent of this Iridium is added, started in the channel's folder"
	if req.Session != "" && s.isLinkCaller(c) {
		rule = "without it, bring the session in from " + s.ownName() + ", by one of its own people or an agent in a turn they called there (POST internal/channels/" + cmp.Or(ch, "<channel>") + "/members session=<node>/<session>)"
	}
	d := &access.Denied{Need: access.NeedBash, Rule: rule}
	switch {
	case req.Session != "":
		d.What = "adding an existing session to a channel"
	case req.Cwd != "":
		d.What = "adding an agent started in a folder of its own"
	case req.Agent == agents.Link:
		d.What = "adding a Link agent"
	case req.Node != "" && !s.hasAll(c):
		d.What = "adding another Iridium's agent"
		if c.Web() {
			d.Need, d.Rule = access.NeedUser, ""
		}
	default:
		return nil
	}
	return d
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
// (nonGuestsIn); not its folder group. Of an agent of one, its name.
func (s *Server) guestPatch(c caller, id string, p api.SessionPatch) error {
	// Another Iridium's: as one not a guest (nonGuestAt).
	if s.nonGuestAt(c, id) {
		return nil
	}
	if s.guestActs(c, id) {
		if p.Workspace != nil || p.Detach != nil {
			return errGuest
		}
		if p.Archived != nil && !(s.canAdmin(c) && !c.byAgent()) && s.nonGuestsIn(id) {
			return errNonGuestHere
		}
		return nil
	}
	if s.guestSteers(c, id) && (p == api.SessionPatch{Name: p.Name}) {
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
		return c.Web() && s.canHost(c).Allows(g)
	}
	if req.Workspace == 0 || !given(req.Workspace) {
		return &access.Denied{What: "making a channel outside the folder groups given to you", Need: access.NeedGroups, Rule: "name one given (guild_id)"}
	}
	g, err := s.st.Workspace(req.Workspace)
	if err != nil {
		return fmt.Errorf("%w: %d: no such folder group", session.ErrBadRequest, req.Workspace)
	}
	gp := place.FromKey(g.Path)
	if gp.App != "" {
		return &access.Denied{What: "making a channel in a folder group of a computer", Need: access.NeedBash}
	}
	if req.Computer != "" || req.Node != "" {
		return &access.Denied{What: "making a channel at a computer or another Iridium", Need: access.NeedBash, Rule: "without it, a channel is made in its folder group's folder"}
	}
	if req.Members != nil {
		if len(req.Members.People) > 0 && !linked {
			return &access.Denied{What: "setting who speaks in a new channel", Need: access.NeedBash}
		}
		// The channel does not exist yet. Its shared group was checked above.
		if linked && s.linkRights(c).Bash {
			return nil
		}
		for _, a := range req.Members.Agents {
			if err := s.guestMember(c, "", a); err != nil {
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
		return &access.Denied{What: "making a channel outside the scratch directory", Need: access.NeedBash, Rule: "without it, an unbound folder group's channel is made in the scratch directory"}
	}
	if err != nil || req.Computer != "" || !pathsafe.Within(req.Cwd, g.Path) {
		return &access.Denied{What: "making a channel outside its folder group's folder", Need: access.NeedBash, Rule: "without it, a channel is made in its folder group's folder or one under it"}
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
		TurnHolders: slices.Clone(st.TurnHolders), TurnRevoked: st.TurnRevoked,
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
