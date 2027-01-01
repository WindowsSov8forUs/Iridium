package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/secrets"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// appRoutes are the apps' and their logins' (docs/api.md "应用"): who is calling, the list (ir
// apps), invites of this node, names and avatars, devices, removing, the needs (what waits for a
// person) and public.origin. An app comes by pairing (pairing.go), or made by hand (appmake.go).
func (s *Server) appRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/me", s.me)
	mux.HandleFunc("POST /v1/internal/me/welcome", s.finishWelcome)
	mux.HandleFunc("POST /v1/internal/local/login", s.localLogin)
	mux.HandleFunc("GET /v1/internal/local/login", s.localLoginNow)
	mux.HandleFunc("DELETE /v1/internal/local/login", s.localLogout)
	mux.HandleFunc("PUT /v1/internal/me/profile", func(w http.ResponseWriter, r *http.Request) { s.serveProfile(w, r, "", false) })
	// Another's: who manages only (the gate checks, by Config.Manager).
	// A computer's or Bot's: its owner's too (owncomputer.go).
	mux.HandleFunc("PUT /v1/internal/apps/{id}/profile", func(w http.ResponseWriter, r *http.Request) {
		// A Link's Member at the settings: the gate, by its own logins alone, does not know it.
		id := r.PathValue("id")
		if c := callerOf(r); c.member || !s.manager(c) && (s.ownComputer(c, id) || s.ownBot(c, id)) {
			s.serveProfile(w, r, id, true)
			return
		}
		s.serveProfile(w, r, id, false)
	})
	// The device it runs on: its own, or (who manages) another's.
	mux.HandleFunc("PUT /v1/internal/me/device", func(w http.ResponseWriter, r *http.Request) { s.setDevice(w, r, "") })
	mux.HandleFunc("PUT /v1/internal/apps/{id}/device", func(w http.ResponseWriter, r *http.Request) { s.setDevice(w, r, r.PathValue("id")) })
	// The list is public; what manages them only to one that manages (apps).
	mux.HandleFunc("GET /v1/internal/apps", s.apps)
	mux.HandleFunc("GET /v1/internal/nodes", s.nodes)
	mux.HandleFunc("GET /v1/internal/nodes/{node}/avatar", s.nodeAvatarGet) // linknode.go
	mux.HandleFunc("GET /v1/internal/nodes/{node}/logins", s.nodeLogins)    // linkaccess.go
	// nodesettings.go
	mux.HandleFunc("GET /v1/internal/nodes/{node}/settings/{path...}", s.nodeSettings)
	mux.HandleFunc("POST /v1/internal/nodes/{node}/settings/{path...}", s.nodeSettings)
	mux.HandleFunc("PUT /v1/internal/nodes/{node}/settings/{path...}", s.nodeSettings)
	mux.HandleFunc("PATCH /v1/internal/nodes/{node}/settings/{path...}", s.nodeSettings)
	mux.HandleFunc("DELETE /v1/internal/nodes/{node}/settings/{path...}", s.nodeSettings)
	mux.HandleFunc("POST /v1/internal/nodes/{node}/guilds/{guild}/decline", s.nodeDecline) // linknode.go
	s.passkeyRoutes(mux)
	mux.HandleFunc("DELETE /v1/internal/apps/{id}", s.approverOr(s.ownsApp("id"), s.revoke))
	mux.HandleFunc("DELETE /v1/internal/apps/{id}/logins/{login}", s.admin(s.removeLogin))
	// The face of a linked Iridium's login (this node's are the gate's), where it speaks here; given
	// with its name by that Iridium, by its TOKEN (its agents, Bots and people as they first speak
	// here: linkremote.go).
	mux.HandleFunc("GET /v1/internal/apps/{id}/logins/{login}/avatar", s.loginAvatarGet)
	mux.HandleFunc("PUT /v1/internal/me/logins/{login}/profile", s.ownLoginProfilePut)
	// A person of this node (a login of its app, {app} its node ID) in 访客模式 or not, a guest's
	// channels: one not a guest sets them (guest.go).

	// Not s.manage: 签发 for itself is every login's in person (issueFor); a new login is who
	// manages' (invite).
	mux.HandleFunc("POST /v1/internal/invites", s.invite)
	mux.HandleFunc("PATCH /v1/internal/invites/{id}", s.editInvite)
	mux.HandleFunc("DELETE /v1/internal/peer-grants/{node}/{login}", s.cancelPeerGrant)
	mux.HandleFunc("GET /v1/internal/needs", s.listNeeds) // needs_more.go
	mux.HandleFunc("POST /v1/internal/needs/{id}", s.answerNeed)
	mux.HandleFunc("GET /v1/internal/needs/{id}", s.needState)
	mux.HandleFunc("GET /v1/internal/usage", s.usage) // routes_usage.go
	// The home page's numbers, sums only: every caller's (routes_home.go).
	mux.HandleFunc("GET /v1/internal/home", s.home)
	mux.HandleFunc("POST /v1/internal/usage/reassign", s.usageMove)
	// Each agent's account as last read: its quota windows, or its balance (dsh); asked for, not
	// carried (kumo, 2026-11-24).
	mux.HandleFunc("GET /v1/internal/quota", s.admin(s.quota))
	mux.HandleFunc("POST /v1/internal/quota/refresh", s.admin(s.quotaRefresh))
	mux.HandleFunc("GET /v1/internal/sessions/{id}/quota", s.manageOrGuest(s.sessionQuota))
	mux.HandleFunc("GET /v1/internal/public", s.publicReader(s.publicState))
	// Opening or closing external access / changing listen scope.
	mux.HandleFunc("PUT /v1/internal/public", s.publicChange(func(w http.ResponseWriter, r *http.Request) {
		var req api.SetPublic
		if !readJSON(w, r, &req) {
			return
		}
		turningOff := req.ListenAll == nil && strings.TrimSpace(req.Origin) == ""
		if viaPublic(callerOf(r)) {
			switch {
			case turningOff:
				s.forbid(w, r, errPublicOffThere)
				return
			case req.ListenAll != nil: // the way one came in may be the one let go (kumo #297)
				s.forbid(w, r, errListenThere)
				return
			}
		}
		s.setPublic(w, r, req)
	}))
	// Turning the public address on, step by step (public.Flow, docs/public.md).
	mux.HandleFunc("POST /v1/internal/public/flow", s.publicChange(func(w http.ResponseWriter, r *http.Request) {
		var req api.StartPublic
		if !readJSON(w, r, &req) || !s.hasFlow(w) {
			return
		}
		if err := s.Flow.Start(req); err != nil {
			refuse(w, fault.BadRequest, err.Error())
			return
		}
		s.publicState(w, r)
	}))
	mux.HandleFunc("POST /v1/internal/public/flow/answer", s.publicChange(func(w http.ResponseWriter, r *http.Request) {
		var req api.PublicAnswer
		if !readJSON(w, r, &req) || !s.hasFlow(w) {
			return
		}
		if err := s.Flow.Answer(req.Host); err != nil {
			refuse(w, fault.FlowState, err.Error())
			return
		}
		s.publicState(w, r)
	}))
	mux.HandleFunc("POST /v1/internal/public/flow/retry", s.publicChange(func(w http.ResponseWriter, r *http.Request) {
		if !s.hasFlow(w) {
			return
		}
		if err := s.Flow.Retry(); err != nil {
			refuse(w, fault.FlowState, err.Error())
			return
		}
		s.publicState(w, r)
	}))
	mux.HandleFunc("DELETE /v1/internal/public", s.publicChange(func(w http.ResponseWriter, r *http.Request) {
		if viaPublic(callerOf(r)) {
			s.forbid(w, r, errPublicOffThere)
			return
		}
		if !s.hasFlow(w) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		if err := s.Flow.Off(ctx); err != nil {
			refuse(w, fault.PublicFailed, err.Error())
			return
		}
		s.logf("server: %s turned the public address off", callerOf(r).Name)
		s.publicState(w, r)
	}))
	// This machine's own window, the public address on (docs/public.md "本机窗口"): a one-time link for
	// a browser here, and the cookie for the desktop app's window. The host's own ir on the socket
	// alone, as the person at this machine (otae-c, 2026-12-01). Not a person not a guest, nor the
	// local window itself: one that asks for this machine's cookie over the network is the hole it
	// closes again.
	mux.HandleFunc("POST /v1/internal/public/local", func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r)
		if !c.machine() {
			s.forbid(w, r, &access.Denied{What: "reading this machine's way in", Need: access.NeedHost})
			return
		}
		if c.ownTerm {
			s.forbid(w, r, &access.Denied{What: "reading this machine's way in", Need: access.NeedRule, Rule: ownTermRule})
			return
		}
		web := s.web()
		if web == nil {
			refuse(w, fault.PublicOff, "no web layer here")
			return
		}
		reply(w, http.StatusOK, api.LocalWindow{
			Link:    s.localBase() + webapp.LocalPath + "?code=" + web.LocalCode(),
			Expires: time.Now().Add(webapp.LocalCodeLife).UnixMilli(),
			Cookie:  webapp.LocalCookie, CookieValue: web.LocalSecret(),
		})
	})
	// The tunnel made to match public.json now (ir public, after writing or removing it).
	mux.HandleFunc("POST /v1/internal/public/tunnel", s.publicChange(func(w http.ResponseWriter, r *http.Request) {
		if s.Tunnel == nil {
			refuse(w, fault.PublicOff, "no tunnel here")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := s.Tunnel.Check(ctx); err != nil {
			refuse(w, fault.PublicFailed, err.Error())
			return
		}
		reply(w, http.StatusOK, map[string]bool{"ok": true})
	}))
}

// localBase is this machine's own address of Iridium's: where it listens, loopback for any
// address (as the desktop app's window has it).
func (s *Server) localBase() string {
	host, port, err := net.SplitHostPort(s.cfg.Listen)
	if err != nil {
		return "http://" + s.cfg.Listen
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// errManageApps answers one that would manage and does not.
var errManageApps = access.ErrManage

// manage lets who manages through (manager: also an agent's ir of a turn of one's, to read or to
// ask a person); apps manage nothing.
func (s *Server) manage(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.manager(callerOf(r)) {
			s.forbid(w, r, errManageApps)
			return
		}
		h(w, r)
	}
}

// manageOrGuest is manage, or a guest of a channel session {id} is in or is (guestSteers), or
// another Iridium at an agent of a channel its link shares (nonGuestAt): the quota of the account
// its agent runs under.
func (s *Server) manageOrGuest(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r)
		if app, _, remote := s.remoteID(r.PathValue("id")); remote {
			if err := s.readsShared(c, app); err != nil {
				s.forbid(w, r, err)
				return
			}
			h(w, r)
			return
		}
		if !s.nonGuestAt(c, r.PathValue("id")) && !s.guestSteers(c, r.PathValue("id")) {
			s.forbid(w, r, errManageApps)
			return
		}
		h(w, r)
	}
}

// admin limits changes to a host admin in person or the local entry.
func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.panel(callerOf(r)) {
			s.forbid(w, r, errManageApps)
			return
		}
		h(w, r)
	}
}

// viaPublic: c, a login of this node, came through the public address: not this machine's own
// way in (its window, ir) nor its own network.
func viaPublic(c caller) bool { return c.Web() && !c.Host() && !c.socket }

// localPanel: an admin in person at this machine or on its own network (not the public address).
func (s *Server) localPanel(c caller) bool { return c.Host() && s.panel(c) }

// publicAdmin: c is the host's Master or a Member, an agent of a turn of one's too (reading).
func (s *Server) publicAdmin(c caller) bool {
	a := s.canHost(c)
	return a.Admin && a.Bash
}

// publicReader lets publicAdmin read this node's public access, from anywhere.
func (s *Server) publicReader(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c := callerOf(r); !s.publicAdmin(c) && !s.localPanel(c) {
			s.forbid(w, r, &access.Denied{What: "this Iridium's public address", Need: access.NeedBash})
			return
		}
		h(w, r)
	}
}

// errPublicOffThere: turning the public address off through itself cuts the one doing it off
// (kumo #60: the button greyed there).
var errPublicOffThere = &access.Denied{What: "turning the public address off", Need: access.NeedRule,
	Rule: "not through the public address itself: from this machine"}

// errListenThere: where the daemon listens is changed from this machine alone; through the
// public address the way in may be the one let go (kumo #297).
var errListenThere = &access.Denied{What: "changing where this Iridium listens", Need: access.NeedRule,
	Rule: "not through the public address itself: from this machine"}

// ownTermRule: what this Iridium's own web terminal does not do as the host (kumo #73, #76).
const ownTermRule = "not from a terminal of this Iridium's own page: use a terminal outside it (ssh, this machine's own)"

// errPublicOwnTerm: this Iridium's own web terminal looks at its public access and changes none.
var errPublicOwnTerm = &access.Denied{What: "changing this Iridium's public address", Need: access.NeedRule, Rule: ownTermRule}

// publicChange lets the host's Master and a Member in person change this node's public
// access, from anywhere (Master is Member), and an admin at this machine or on its own network
// as before; never from a terminal of this Iridium's page.
func (s *Server) publicChange(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r)
		switch {
		case !s.adminBash(c) && !s.localPanel(c):
			s.forbid(w, r, &access.Denied{What: "changing this Iridium's public address", Need: access.NeedBash})
		case c.ownTerm:
			s.forbid(w, r, errPublicOwnTerm)
		default:
			h(w, r)
		}
	}
}

func (s *Server) finishWelcome(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() || c.Login == "" {
		s.forbid(w, r, &access.Denied{What: "finishing onboarding", Need: access.NeedPerson, Rule: "on a login"})
		return
	}
	if err := s.st.ClearWelcomePending(c.Login); err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

var errApprove = &access.Denied{Need: access.NeedAdmin}

func (s *Server) bashUser(c caller) bool { return s.inPerson(c) && s.nonGuest(c) }

func (s *Server) bashPerson(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r)
		if !s.bashUser(c) {
			s.forbid(w, r, errNonGuestOnly)
			return
		}
		h(w, r)
	}
}

var errAdminBashOnly = &access.Denied{Need: access.NeedAdmin}

// adminBash: c has host Member in person (inPerson): the Master, the local host, or one
// granted it, or an agent in a turn of theirs.
func (s *Server) adminBash(c caller) bool {
	a := s.canHost(c)
	return s.inPerson(c) && a.Admin && a.Bash
}

func (s *Server) adminBashOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.adminBash(callerOf(r)) {
			s.forbid(w, r, errAdminBashOnly)
			return
		}
		h(w, r)
	}
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	info, ok := s.gate().Endpoint(c.Endpoint())
	if !ok {
		refuse(w, fault.NoSuchApp, "no such app or login")
		return
	}
	reply(w, http.StatusOK, s.meOf(c, info))
}

// apps lists the host, this node's app (while there is a public origin, or a login of it), the apps
// with their computers, the logins of this node and their invites. To one that does not manage, the
// public part (publicApps).
func (s *Server) apps(w http.ResponseWriter, r *http.Request) {
	// Another Iridium's channel's (?channel=<node>/<channel>): that one's, for its + (nodeAsk).
	if s.nodeAsk(w, r, "/v1/internal/apps") {
		return
	}
	out, err := s.allApps()
	if err != nil {
		s.error(w, r, err)
		return
	}
	c := callerOf(r)
	manages := s.panel(c)
	visible := out.Apps[:0]
	for _, a := range out.Apps {
		if !a.Host && (a.Computer != nil || a.Type == api.TypeComputer) && !s.offers(c, a.ID) {
			continue
		}
		if a.Type == linkAppType {
			if len(s.peerActors(c)) > 0 {
				s.receivedView(c, &a)
			}
			a.Usage = s.peerUsageOf(c, a.ID)
			if c.Web() || c.Host() {
				a.PendingAsk = s.pendingLinkAskOf(c, a.ID)
				if manages {
					a.PendingOffer = s.pendingLinkOfferOf(a.ID)
				}
			}
		}
		if s.isBotApp(a.ID) && (manages || s.ownBot(c, a.ID)) {
			a.Channels = s.botJoinedChannels(c, a.ID)
		}
		visible = append(visible, a)
	}
	out.Apps = visible
	if !manages {
		full := out
		out = publicApps(out)
		for i, a := range out.Apps {
			if a.LinkGrant != nil && len(full.Apps[i].Shares) > 0 {
				out.Apps[i].Far, out.Apps[i].Why, out.Apps[i].Shares = full.Apps[i].Far, full.Apps[i].Why, full.Apps[i].Shares
			}
		}
		// Another Iridium's person adding to a channel its link shares (?channel=): the apps as
		// one not a guest sees them, each Iridium's shares with them and whether it takes seats now
		// (its + lists them, FarRows).
		if ch := r.URL.Query().Get("channel"); ch != "" && s.nonGuestAt(c, ch) {
			for i := range out.Apps {
				if j := slices.IndexFunc(full.Apps, func(a api.App) bool { return a.ID == out.Apps[i].ID }); j >= 0 {
					out.Apps[i].Shares, out.Apps[i].Far, out.Apps[i].Why = full.Apps[j].Shares, full.Apps[j].Far, full.Apps[j].Why
				}
			}
		} else if !s.hasAll(c) {
			out = s.sharedApps(c, out)
		}
		if !manages {
			for i := range out.Apps {
				if !s.ownBot(c, out.Apps[i].ID) {
					continue
				}
				if j := slices.IndexFunc(full.Apps, func(a api.App) bool { return a.ID == out.Apps[i].ID }); j >= 0 {
					out.Apps[i].Channels = full.Apps[j].Channels
				}
			}
		}
		// Its own row with its passkeys' count, as the whole list has it.
		for i, l := range out.Logins {
			if c.Web() && l.App == s.self && l.ID == c.Login {
				if j := slices.IndexFunc(full.Logins, func(x api.Login) bool { return x.App == l.App && x.ID == l.ID }); j >= 0 {
					out.Logins[i].Passkeys = full.Logins[j].Passkeys
				}
			}
		}
	} else {
		if s.links != nil {
			if s.adminBash(c) {
				for i := range out.Apps {
					if out.Apps[i].Type == linkAppType && out.Apps[i].Path == "direct" {
						out.Apps[i].Via = s.links.PeerVia(out.Apps[i].ID)
					}
				}
			}
			out.Links = s.linkViews(c)
			sortServerLinks(out.Links, s.linkOrder())
		}
	}
	if s.bashUser(c) && s.Joins != nil {
		out.Joined, _ = s.Joins.List()
	}
	// This node's own name: a place here is written <computer>@<it> (docs/node.md "名字").
	out.OwnName = s.ownName()
	reply(w, http.StatusOK, out)
}

// allApps is the whole list apps answers one that manages: the host, this node's app, the apps with
// their computers, every login and the invites.
func (s *Server) allApps() (api.Apps, error) { return s.appList(true) }

// appList is allApps, or (not full) who they are alone, as a channel's people are drawn
// (peopleOf): names, faces, kinds, whether online; no usage, device, rights, shares or invites,
// which are reads for each of them.
func (s *Server) appList(full bool) (api.Apps, error) {
	a := s.gate().Access()
	out := api.Apps{Apps: []api.App{}, Logins: []api.Login{}, Invites: []api.PendingInvite{}, Full: full}
	computers := s.computers()
	host, _ := s.gate().Endpoint(gate.HostID)
	appOf, loginOf := appFace, s.loginFace
	if full {
		appOf, loginOf = s.appOf, s.loginOf
	}
	h := appOf(host)
	if full {
		h.Computer = s.hostComputer()
	}
	out.Apps = append(out.Apps, h)
	// Ir-Web wears the host's face (kumo, 2026-11-26): the same Iridium, through a browser.
	web := api.App{ID: s.self, Name: s.ownName(), Web: true, Avatar: h.Avatar}
	var apps []api.App
	var nodes map[string]string
	if full {
		nodes = s.nodesAtComputers(a.Endpoints)
	}
	for _, e := range a.Endpoints {
		if isBot(e) {
			// A login of this node, and what its program connects as (api.TypeBot).
			out.Logins = append(out.Logins, s.loginFace(e))
		} else if e.Kind == gate.KindPanel {
			l := loginOf(e)
			out.Logins = append(out.Logins, l)
			web.Logins++
			web.Online = web.Online || l.Online
			web.Connections += l.Connections
			web.UsedToday += l.UsedToday
			web.LastSeenAt = max(web.LastSeenAt, l.LastSeenAt)
			continue
		}
		app := appOf(e)
		if m := computers[e.ID]; m != nil {
			app.Computer, app.Online, app.Node = m, m.Online, nodes[e.ID]
		}
		if app.Type == linkAppType {
			// Reached as the links say (nodeOnline: their connection, whichever side dialed it), not by
			// its connections in alone (#953: one linked back late was 已断开 here a long while).
			if s.nodeUpdating(e.ID) {
				app.Online, app.Updating = false, true
			} else {
				app.Online = app.Online || s.nodeOnline(e.ID)
			}
			app.InOnly = !s.asksNode(e.ID)
		}
		if full {
			if err := s.fillApp(&app, e); err != nil {
				return api.Apps{}, err
			}
		}
		apps = append(apps, app)
	}
	// Even a single local login needs its app for mentions and wake lists.
	if s.web().Public() || web.Logins > 0 {
		out.Apps = append(out.Apps, web)
	}
	sortLinkApps(apps, s.linkOrder())
	out.Apps = append(out.Apps, apps...)
	others, err := s.st.Logins()
	if err != nil {
		return api.Apps{}, err
	}
	for _, l := range others {
		row := api.Login{App: l.App, ID: l.ID, Name: l.Name, Avatar: s.loginAvatarURL(l.App, l.ID), CreatedAt: ms(l.CreatedAt),
			LastSeenAt: ms(l.LastActive), ApprovedAt: ms(l.ApprovedAt)}
		if full {
			a := s.can(s.identity(l.App, l.ID, l.Name), store.Host)
			row.Admin, row.Bash, row.All, row.Guilds = a.Admin, a.Bash, a.All, a.Guilds
		}
		out.Logins = append(out.Logins, row)
	}
	if full {
		for _, i := range s.web().Invites() {
			p := api.PendingInvite{ID: i.ID, Name: i.Name, Setup: i.Setup, CreatedAt: ms(i.CreatedAt), ExpiresAt: ms(i.ExpiresAt)}
			if !i.Setup {
				slot := readSlot(i.Perms)
				g := api.MachineGrant(slot.Access)
				p.Grant = &g
				if len(slot.Peers) > 0 {
					p.Peers = slot.Peers
				}
			}
			out.Invites = append(out.Invites, p)
		}
		out.PendingPeerGrants = s.pendingPeerGrantsView()
	}
	// A bound pair's two logins by the name and face it chose (docs/link.md "账号绑定").
	for i := range out.Logins {
		s.pairShown(&out.Logins[i])
	}
	return out, nil
}

// fillApp puts on app (e at the gate) what only the whole list says of it: whose it is, whom it is
// shared with, whom a Bot runs as, how a linked Iridium is reached and what it runs.
func (s *Server) fillApp(app *api.App, e gate.EndpointInfo) error {
	// Whose computer or Bot it is, and whom a computer's roster shares it with.
	if o, ok := s.gate().Endpoint(e.Owner); ok && e.Owner != "" && o.Kind == gate.KindPanel && (app.Type == api.TypeComputer || isBot(e)) {
		app.Owner = &api.AppOwner{ID: o.ID, Name: o.Name}
		if app.Type == api.TypeComputer {
			grants, err := s.st.AccessList(e.ID)
			if err != nil {
				return err
			}
			for who := range grants.Users {
				if login, ok := strings.CutPrefix(who, s.self+"/"); ok {
					app.Users = append(app.Users, login)
				} else if ident.KindOf(who) == ident.Person {
					app.Users = append(app.Users, who)
				}
			}
			slices.Sort(app.Users)
		}
	}
	if isBot(e) {
		app.RunAs = s.botRunAsOf(e.ID)
	}
	if app.Type == linkAppType {
		if up, path, lat, _ := s.links.PeerInfo(e.ID); up {
			app.Path, app.Latency = path, lat
		}
		app.Far, app.Shares = s.far.Remote(e.ID).Online(), s.sharesOf(e.ID)
		if !app.Far {
			app.Why = fault.Of(s.nodeDown(e.ID)).Code
		}
		st := s.standOf(e.ID)
		app.Version, app.Old = st.Version, st.Old
	}
	return nil
}

// sortLinkApps reorders only the linked-Iridium entries in apps according to order,
// preserving non-Iridium positions and the relative order of unlisted peers.
func sortLinkApps(apps []api.App, order []string) {
	if len(order) == 0 {
		return
	}
	rank := make(map[string]int, len(order))
	for i, id := range order {
		rank[id] = i
	}
	var idxs []int
	var peers []api.App
	for i, a := range apps {
		if a.Type == linkAppType {
			idxs = append(idxs, i)
			peers = append(peers, a)
		}
	}
	if len(peers) < 2 {
		return
	}
	slices.SortStableFunc(peers, func(a, b api.App) int {
		ra, oka := rank[a.ID]
		if !oka {
			ra = len(order)
		}
		rb, okb := rank[b.ID]
		if !okb {
			rb = len(order)
		}
		return cmp.Compare(ra, rb)
	})
	for i, idx := range idxs {
		apps[idx] = peers[i]
	}
}

// sortServerLinks orders outgoing links by their peer app ID (or link ID before pairing).
func sortServerLinks(links []api.ServerLink, order []string) {
	if len(order) == 0 || len(links) < 2 {
		return
	}
	rank := make(map[string]int, len(order))
	for i, id := range order {
		rank[id] = i
	}
	key := func(l api.ServerLink) int {
		if l.App != "" {
			if r, ok := rank[l.App]; ok {
				return r
			}
		}
		if r, ok := rank[l.ID]; ok {
			return r
		}
		return len(order)
	}
	slices.SortStableFunc(links, func(a, b api.ServerLink) int {
		return cmp.Compare(key(a), key(b))
	})
}

// publicApps is what every caller sees of the list: the apps and the logins, who they are and
// whether they are online, the apps' computers; not their trust or usage, nor the invites.
func publicApps(in api.Apps) api.Apps {
	out := api.Apps{Apps: make([]api.App, 0, len(in.Apps)), Logins: []api.Login{}, Invites: []api.PendingInvite{}}
	for _, a := range in.Apps {
		out.Apps = append(out.Apps, api.App{ID: a.ID, Name: a.Name, Type: a.Type, Avatar: a.Avatar, Color: a.Color, Host: a.Host, Web: a.Web,
			Online: a.Online, Updating: a.Updating, Connections: a.Connections, CreatedAt: a.CreatedAt, LastSeenAt: a.LastSeenAt, Device: a.Device, Computer: a.Computer, Owner: a.Owner, Users: a.Users, Node: a.Node, InOnly: a.InOnly,
			HasToken: a.HasToken, RunAs: a.RunAs,
			Version: a.Version, Old: a.Old, Received: a.Received, LinkGrant: a.LinkGrant, PendingAsk: a.PendingAsk, PendingOffer: a.PendingOffer, Usage: a.Usage})
	}
	for _, l := range in.Logins {
		out.Logins = append(out.Logins, api.Login{App: l.App, ID: l.ID, Name: l.Name, Avatar: l.Avatar, OwnName: l.OwnName, OwnAvatar: l.OwnAvatar, Online: l.Online, Connections: l.Connections,
			LastSeenAt: l.LastSeenAt, ApprovedAt: l.ApprovedAt, Device: l.Device})
	}
	return out
}

// revoke removes an app, a login of this node (a person or a Bot, by its ID) or an unused invite.
// The host and this node's app are built in.
func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	ref := r.PathValue("id")
	if gate.IsHostRef(ref) || ref == s.self {
		refuse(w, fault.BuiltIn, ref+" is built in")
		return
	}
	if app, _, ok := strings.Cut(ref, "/"); ok && app != s.self {
		s.keepsLogin(w, app)
		return
	}
	s.gateDone(w, r, s.removeRef(callerOf(r), ref))
}

// Managing an existing login can also give its holder's rights to another
// device. None may for the Master.
func (s *Server) managesLogin(c caller, login string) bool {
	if !s.panel(c) {
		return false
	}
	m, err := s.st.AccessList(store.Host)
	if err != nil {
		return false
	}
	who := s.personID(login)
	return who != m.Master
}

// removeRef removes the app or login of this node ref (gate.Find's), or else the pending invite
// ref. The last login of this node with a passkey stays (webapp.ErrLastPasskey).
func (s *Server) removeRef(c caller, ref string) error {
	if gate.IsHostRef(ref) {
		return gate.ErrLocal
	}
	info, found := s.appRef(ref)
	if !found {
		if err := s.web().RevokeInvite(ref); !errors.Is(err, webapp.ErrNotFound) {
			return err
		}
		return s.appMiss(ref)
	}
	if info.Kind == gate.KindPanel {
		if !s.managesLogin(c, info.ID) {
			return access.ErrManage
		}
		if err := s.web().MayRemove(info.ID); err != nil {
			return err
		}
	}
	var droppedPhones []store.Phone
	if s.st != nil {
		if all, err := s.st.Phones(); err == nil {
			for _, ph := range all {
				if ph.Machine == info.ID {
					droppedPhones = append(droppedPhones, ph)
				}
			}
		}
	}
	if err := s.gate().Revoke(info.ID); err != nil {
		return err
	}
	if info.Kind == gate.KindPanel {
		s.dropPeerGrantsForWho(s.personID(info.ID))
	}
	for _, ph := range droppedPhones {
		s.ipo.DropPhone(ph.ID)
		s.stopPhoneStream(ph.ID)
	}
	return nil
}

// removeLogin removes login {login} of this node ({id}).
func (s *Server) removeLogin(w http.ResponseWriter, r *http.Request) {
	app, login := r.PathValue("id"), r.PathValue("login")
	if app == s.self {
		s.gateDone(w, r, s.removeRef(callerOf(r), s.personID(login)))
		return
	}
	s.keepsLogin(w, app)
}

// keepsLogin refuses the removal of a login of another app: a linked Iridium's go with its link, all
// of them (kumo, 2026-12-08); one not wanted in a channel is taken out of that channel.
func (s *Server) keepsLogin(w http.ResponseWriter, appRef string) {
	if info, found := s.appRef(appRef); !found || !isNode(info) {
		refuse(w, fault.NoSuchApp, s.appMiss(appRef).Error())
		return
	}
	refuse(w, fault.NodeLogin, "a linked Iridium's logins go with its link: remove the link")
}

// setDevice sets the device app or login ref (ID or name; "" the caller) runs on.
func (s *Server) setDevice(w http.ResponseWriter, r *http.Request, ref string) {
	var req api.SetDevice
	if !readJSON(w, r, &req) {
		return
	}
	if !req.Device.Valid() {
		refuse(w, fault.BadRequest, `device is "computer", "laptop", "phone" or "none"`)
		return
	}
	c := callerOf(r)
	if ref == "" {
		ref = c.ID()
	}
	info, found := s.appRef(ref)
	if !found {
		refuse(w, fault.NoSuchApp, s.appMiss(ref).Error())
		return
	}
	if !s.ownCard(c, info) && !s.manager(c) {
		s.forbid(w, r, &access.Denied{What: "setting another's device", Need: access.NeedAdmin})
		return
	}
	if info.Kind != gate.KindPanel && !info.Host() {
		refuse(w, fault.NoDevice, "only a browser and the host have a device")
		return
	}
	// A browser's own (the settings' key): the passkey it logged in with, its device.
	if pk := s.web().SessionPasskey(c.web); s.cardID(info) == c.ID() && pk != "" {
		if err := s.web().SetPasskeyDevice(info.ID, pk, string(req.Device)); err != nil {
			s.error(w, r, err)
			return
		}
		s.terminalsChanged()
		reply(w, http.StatusOK, api.SetDevice{Device: s.deviceOf(info.ID)})
		return
	}
	if err := s.st.SetDevice(info.ID, string(req.Device)); err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, api.SetDevice{Device: s.deviceOf(info.ID)})
}

// publishList makes every stream's list again: what an app sees may have changed. Through the
// manager's one builder, not a build of its own: an older list built beside it could be
// published after a newer one; and the request that asks does not wait for it.
func (s *Server) publishList() { s.m.PublishList() }

func (s *Server) invite(w http.ResponseWriter, r *http.Request) {
	var req api.NewInvite
	if !readJSON(w, r, &req) {
		return
	}
	c := callerOf(r)
	if !c.Host() && !c.Web() {
		s.forbid(w, r, errApprove)
		return
	}
	if req.Login == "" && !s.manager(c) {
		s.forbid(w, r, errManageApps)
		return
	}
	if !s.web().Public() {
		refuse(w, fault.NotPublic, "this machine only ("+s.ownName()+"): set a public address or listen on 0.0.0.0 (ir public)")
		return
	}
	if req.Login != "" { // 签发 again, for a login there or for itself (routes_devices.go)
		s.issueFor(w, r, req)
		return
	}
	if _, err := s.web().CheckLoginName(req.Name); req.Name != "" && err != nil {
		s.gateDone(w, r, err)
		return
	}
	if len(req.Peers) > 0 && c.byAgent() {
		s.forbid(w, r, errApprove)
		return
	}
	if c.agent && !s.panel(c) {
		cf := s.asks.addNeed(api.Need{Kind: api.NeedInvite, Name: req.Name, Asker: c.Name, Session: c.session, Channels: s.inviteChannels(c.session)})
		s.logf("server: %s asks a person for an invite (%s), need %s", c.Name, req.Name, cf.ID)
		reply(w, http.StatusAccepted, api.Pending{Need: cf})
		return
	}
	if !s.panel(c) {
		s.forbid(w, r, errApprove)
		return
	}
	slot, err := s.slotOf(c, inviteGrant(store.Access{Admin: req.Admin, Bash: req.Bash, All: req.All, Guilds: req.Guilds, Harness: req.Harness}), nil)
	if err != nil {
		s.error(w, r, err)
		return
	}
	if len(req.Peers) > 0 {
		peers, err := s.cleanPeerGrants(req.Peers)
		if err != nil {
			s.error(w, r, err)
			return
		}
		slot.Peers = peers
		slot.By = s.loginFor(c)
	}
	inv, err := s.makeInvite(req.Name, slot)
	if err != nil {
		s.gateDone(w, r, err)
		return
	}
	reply(w, http.StatusOK, inv)
}

// inviteGrant is the row a new login gets of what was said: a Harness not said is none (its row
// would else have every kind), but with admin or bash alone every one, as ir invite says them.
func inviteGrant(a store.Access) store.Access {
	if a.Harness != nil {
		return a
	}
	a.Harness = []string{}
	if a.Admin || a.Bash {
		a.Harness = []string{api.AllHarness}
		a.All = a.All || len(a.Guilds) == 0 && a.Admin
	}
	return a
}

// editInvite is PATCH internal/invites/{id}: what the login that takes it gets, by who may make
// one. The channels an agent's invite names stay.
func (s *Server) editInvite(w http.ResponseWriter, r *http.Request) {
	var req api.EditInvite
	if !readJSON(w, r, &req) {
		return
	}
	c := callerOf(r)
	if !s.manager(c) {
		s.forbid(w, r, errManageApps)
		return
	}
	if !s.panel(c) {
		s.forbid(w, r, errApprove)
		return
	}
	if req.Peers != nil && c.byAgent() {
		s.forbid(w, r, errApprove)
		return
	}
	slot, err := s.slotOf(c, inviteGrant(store.Access{Admin: req.Admin, Bash: req.Bash, ICU: req.ICU, All: req.All, Guilds: req.Guilds, Harness: req.Harness}), nil)
	if err != nil {
		s.error(w, r, err)
		return
	}
	var nextPeers []api.PeerGrant
	if req.Peers != nil {
		nextPeers, err = s.cleanPeerGrants(*req.Peers)
		if err != nil {
			s.error(w, r, err)
			return
		}
	}
	err = s.web().SetInvitePerms(r.PathValue("id"), func(old []byte) ([]byte, error) {
		prev := readSlot(old)
		slot.Channels = prev.Channels
		if req.Peers != nil {
			slot.Peers = nextPeers
			slot.By = s.loginFor(c)
		} else {
			slot.Peers = prev.Peers
			slot.By = prev.By
		}
		return json.Marshal(slot)
	})
	if errors.Is(err, webapp.ErrNotFound) {
		refuse(w, fault.NoSuchInvite.At(http.StatusNotFound), "the invite was taken, revoked or has expired")
		return
	}
	if err != nil {
		s.error(w, r, err)
		return
	}
	s.terminalsChanged()
	reply(w, http.StatusOK, api.MachineGrant(slot.Access))
}

// ask turns an agent's request for a secret into a need for a person: 202 and no secret.
func (s *Server) ask(w http.ResponseWriter, c caller, kind api.NeedKind, name string) {
	cf := s.asks.add(kind, name, c.Name, c.session)
	s.logf("server: %s asks a person for a %s (%s), need %s", c.Name, kind, name, cf.ID)
	reply(w, http.StatusAccepted, api.Pending{Need: cf})
}

// makeInvite makes a slot for a login of this node of 访客模式 (and channels) slot says
// (docs/access.md "成员").
func (s *Server) makeInvite(name string, slot inviteSlot) (*api.Invite, error) {
	b, err := json.Marshal(slot)
	if err != nil {
		return nil, err
	}
	inv, err := s.web().CreateInvite(name, b)
	if err != nil {
		return nil, err
	}
	// The link alone, no QR code (kumo, 2026-12-02: only Apple's camera opened one, and none used it).
	return &api.Invite{ID: inv.ID, Name: inv.Name, URL: inv.URL, ExpiresAt: ms(inv.ExpiresAt)}, nil
}

// joined is the gate's word that a login of this node registered: it takes its invite's 访客模式 and
// channels (the first-run link's: not a guest). Its row was made a guest; till this is done it
// sees nothing. A channel gone since the invite was made is not given.
func (s *Server) joined(j webapp.Joined) {
	_ = s.st.SetWelcomePending(j.Endpoint.ID)
	slot := readSlot(j.Perms)
	if j.Setup {
		who := s.personID(j.Endpoint.ID)
		s.accessMu.Lock()
		m, err := s.st.AccessList(store.Host)
		if err == nil && m.Master == "" {
			err = s.st.SetHostMaster(who)
			s.accessMu.Unlock()
			if err != nil {
				s.logf("server: first master %s: %v", who, err)
				return
			}
			s.accessUpdated(store.Host, who)
			return
		}
		s.accessMu.Unlock()
		slot = inviteSlot{Access: store.Access{Admin: true, Bash: true}}
	}
	var chs []string
	for _, ch := range slot.Channels {
		if s.grantable(ch) {
			chs = append(chs, ch)
		}
	}
	slot.Guilds = slices.DeleteFunc(slot.Guilds, func(g int64) bool { return !s.guildThere(g) })
	if err := s.setHostAccess(j.Endpoint.ID, slot.Access); err != nil {
		s.logf("server: new login %s: %v", j.Endpoint.ID, err)
		return
	}
	for _, ch := range chs {
		people := s.ch.People(ch)
		who := s.personID(j.Endpoint.ID)
		if !slices.Contains(people, who) {
			if err := s.ch.SetPeople(ch, append(people, who)); err != nil {
				s.logf("server: name %s in %s: %v", who, ch, err)
			}
		}
	}
	if len(slot.Peers) > 0 {
		s.queuePeerGrants(s.personID(j.Endpoint.ID), slot.By, slot.Peers)
	}
}

// pairerOf is the login of this node a person allowing a pairing is on (an owner is kept by its
// login: gate.SetOwner), "" for any other caller.
func (s *Server) pairerOf(c caller) string {
	if c.member {
		return s.loginFor(c)
	}
	if c.Web() && !c.byAgent() {
		return c.Login
	}
	return ""
}

func (s *Server) answerNeed(w http.ResponseWriter, r *http.Request) {
	var a api.NeedAnswer
	if !readJSON(w, r, &a) {
		return
	}
	id := r.PathValue("id")
	c := callerOf(r)
	if strings.HasPrefix(id, "bind:") {
		s.answerBind(w, r, c, id, a) // binds.go
		return
	}
	if strings.HasPrefix(id, "link_access:") {
		s.answerLinkAccess(w, r, c, id, a.Allow) // linkasks.go
		return
	}
	if strings.HasPrefix(id, computerNodeNeed) {
		s.answerComputerNode(w, r, c, id, a.Allow) // computernodes.go
		return
	}
	if strings.HasPrefix(id, "link_offer:") {
		s.answerLinkOffer(w, r, c, id, a.Allow) // linkasks.go
		return
	}
	if strings.HasPrefix(id, connectNeed) {
		s.answerConnect(w, r, c, id, a) // connectask.go
		return
	}
	if full, had := s.asks.lookup(id, false); had && full.Kind == api.NeedComputerConnect {
		s.answerComputerConnect(w, r, c, id, a) // computer_connect.go
		return
	}
	// Credential writes share the same lock as roster changes. Recheck
	// authorization before claiming the card and keep it through the write.
	cf, ok := s.asks.lookup(id, true)
	unlock := func() {}
	switch cf.Kind {
	case api.NeedSecretSet, api.NeedAppMake, api.NeedAppToken:
		s.accessMu.Lock()
		unlock = sync.OnceFunc(s.accessMu.Unlock)
		defer unlock()
	}
	if !s.mayHandleNeed(c, cf) {
		s.forbid(w, r, needRefusal(c, cf))
		return
	}
	if ok && cf.Kind == api.NeedLinkConfirm {
		s.decideLink(w, r, api.ConfirmLink{Deny: !a.Allow, Member: a.Member}, id)
		return
	}
	var slot inviteSlot
	if ok && a.Allow {
		switch {
		case cf.Kind == api.NeedInvite:
			chs := a.Channels
			if chs == nil && !a.Admin && !a.Bash && !a.All && len(a.Guilds) == 0 {
				chs = cf.Channels
			}
			var err error
			slot, err = s.slotOf(c, inviteGrant(store.Access{Admin: a.Admin, Bash: a.Bash, All: a.All, Guilds: a.Guilds, Harness: a.Harness}), chs)
			if err != nil {
				s.error(w, r, err)
				return
			}
		case cf.Kind == api.NeedSecretSet && (a.Value == "" || len(a.Value) > secrets.MaxValue):
			refuse(w, fault.BadValue, "type the value (64 KiB at most)")
			return
		case cf.Kind == api.NeedAppJoin && cf.Pair != nil && forBot(*cf.Pair):
			if err := s.checkBotAnswer(c, a); err != nil {
				s.appNameDone(w, r, err)
				return
			}
		case cf.Kind == api.NeedAppJoin && !s.checkBackOffer(w, cf, a):
			return
		case cf.Kind == api.NeedAppMake || cf.Kind == api.NeedAppToken:
			// Its TOKEN goes in place of a credential by that name only for who manages it.
			if !s.mayAnswerSecretSet(c, cf.Secrets[0]) {
				refuse(w, fault.NameTaken, "the credential "+cf.Secrets[0]+" is another's: ask for the TOKEN under another name")
				return
			}
		}
	}
	cf, ok = s.asks.take(id)
	if !ok {
		refuse(w, fault.NoSuchNeed, "no such need waiting")
		return
	}
	st := api.NeedState{ID: id, Kind: cf.Kind, Name: cf.Name, State: "denied"}
	out := api.NeedReply{}
	var err error
	switch {
	case !a.Allow:
	case cf.Kind == api.NeedInvite:
		out.Invite, err = s.makeInvite(cf.Name, slot)
		if err == nil {
			st.Name, st.ExpiresAt = out.Invite.Name, out.Invite.ExpiresAt
		}
	case cf.Kind == api.NeedSecretSet:
		err = s.storeAsked(cf, a.Value, c)
	case cf.Kind == api.NeedAppMake, cf.Kind == api.NeedAppToken:
		err = s.tokenAllowed(cf, c, &st)
	case cf.Kind == api.NeedSecretUse:
		s.allowSecretUse(cf, a.ForSession)
	case cf.Kind == api.NeedAppJoin && cf.ReturnLink != "":
		err = s.allowReturn(cf, a)
	case cf.Kind == api.NeedAppJoin:
		// The TOKEN goes to the asker alone, by its request; the person never sees it.
		if forBot(*cf.Pair) {
			var bot *api.PairState
			if bot, err = s.botPaired(c, cf.Name, a); err == nil {
				s.pairToken(id, bot.Token, bot)
				st.Name = bot.Name
			}
			break
		}
		var p paired
		if p, err = s.pairAllowed(cf, s.pairerOf(c)); err == nil {
			s.pairBacked(cf, a, p.app.ID, s.ownName())
			s.pairToken(id, p.token, nil)
			st.Name = p.app.Name
		}
	case cf.Kind == api.NeedComputerJoin, cf.Kind == api.NeedComputerLeave:
		err = s.joinedAllowed(cf, c)
	case cf.Kind == api.NeedComputerGrant:
		err = s.grantNeed(r.Context(), cf, c.Name)
		if errors.Is(err, errGrantDeclined) {
			st.State, err = "denied", nil
			a.Allow = false
		}
	}
	unlock()
	if a.Allow {
		st.State = "allowed"
	}
	if err != nil {
		st.State, st.Error = "failed", err.Error()
	}
	if cf.Kind == api.NeedComputerGrant && cf.GrantInput != "" {
		s.relay.GrantResolved(cf, st.State)
	}
	s.asks.finish(id, st)
	s.logf("server: %s answered need %s (%s): %s", c.Name, id, cf.Kind, st.State)
	out.NeedState = st
	reply(w, http.StatusOK, out)
}

// needState is how a need stands; ?wait=<seconds> (at most 60) waits for an answer.
func (s *Server) needState(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	n, found := s.asks.lookup(r.PathValue("id"), false)
	if !found && s.toCaller(w, r) {
		return // asked at the Iridium that called the turn (callerSelf)
	}
	// An agent can poll its own request but cannot decide it.
	readsOwn := (c.socket || c.commandSocket) && c.byAgent() &&
		(!found || c.session == n.Session && (n.CommandTerm == "" || n.CommandTerm == c.commandTerm)) ||
		c.member && c.byAgent() && found && n.Session == "" && n.Origin == c.ID() // over a Link (setSecret)
	if !s.mayHandleNeed(c, n) && !readsOwn {
		s.forbid(w, r, needRefusal(c, n))
		return
	}
	var d time.Duration
	if v := r.URL.Query().Get("wait"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			refuse(w, fault.BadWait, "bad wait")
			return
		}
		d = time.Duration(min(n, 60)) * time.Second
	}
	st, ok := s.asks.wait(r.Context(), r.PathValue("id"), d)
	if !ok {
		refuse(w, fault.NoSuchNeed, "no such need")
		return
	}
	reply(w, http.StatusOK, st)
}

func (s *Server) publicState(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusOK, s.PublicState(r.Context()))
}

// isListenAll reports whether listen binds all network interfaces (0.0.0.0, ::, or empty host).
func isListenAll(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	if host == "" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsUnspecified()
}

// listenWithAll switches listen's host between 0.0.0.0 (all interfaces) and 127.0.0.1 (loopback)
// while preserving its port.
func listenWithAll(listen string, all bool) (string, error) {
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", err
	}
	host := "127.0.0.1"
	if all {
		host = "0.0.0.0"
	}
	return net.JoinHostPort(host, port), nil
}

// PublicState is external access status, listen scope, and optional Cloudflare tunnel state.
func (s *Server) PublicState(ctx context.Context) api.PublicState {
	listen := s.listenConfig().Listen
	web := s.web()
	st := api.PublicState{
		Gated:     web.Public(),
		Origin:    s.origin(),
		Listen:    listen,
		ListenAll: isListenAll(listen),
		Passkeys:  web.HasPasskey(),
		Flow:      api.PublicFlow{Steps: []api.PublicStep{}},
	}
	if s.Flow != nil {
		st.Flow = s.Flow.State()
		st.Method = s.Flow.Method()
	}
	if s.Tunnel != nil {
		st.Tunnel = s.Tunnel.Running(ctx)
		if st.Method == "" && st.Origin != "" && st.Tunnel {
			st.Method = "cloudflare"
		}
	}
	if st.Method == "" && st.Origin != "" {
		st.Method = "url"
	}
	return st
}

// hasFlow answers 409 where there is no flow (a daemon set up without one: tests).
func (s *Server) hasFlow(w http.ResponseWriter) bool {
	if s.Flow == nil {
		refuse(w, fault.PublicOff, "no public flow here")
		return false
	}
	return true
}

// probing: token is a public address's check under way (webapp.Config.Probe).
func (s *Server) probing(token string) bool { return s.Flow != nil && s.Flow.Probing(token) }

func (s *Server) origin() string {
	s.gmu.Lock()
	defer s.gmu.Unlock()
	return s.cfg.Public.Origin
}

// setPublic sets where the daemon listens (ListenAll) or the public address (Origin).
func (s *Server) setPublic(w http.ResponseWriter, r *http.Request, req api.SetPublic) {
	var err error
	if req.ListenAll != nil {
		err = s.SetListenAll(*req.ListenAll)
	} else {
		err = s.SetPublicOrigin(strings.TrimSpace(req.Origin))
	}
	if err != nil {
		refuse(w, fault.BadRequest, err.Error())
		return
	}
	s.logf("server: %s set public listenAll=%v origin=%q", callerOf(r).Name, req.ListenAll != nil && *req.ListenAll, req.Origin)
	s.publicState(w, r)
}

// SetListenAll switches TCP listen between 0.0.0.0:<port> and 127.0.0.1:<port>, rebinding the
// live listener when served via Front, persisting config.json, and the web layer anew: whether
// others log in follows from it (config.Gated).
func (s *Server) SetListenAll(all bool) error {
	if err := s.setListenAll(all); err != nil {
		return err
	}
	s.PublishPublic()
	return nil
}

func (s *Server) setListenAll(all bool) error {
	s.gmu.Lock()
	defer s.gmu.Unlock()
	cur := s.listenConfig().Listen
	next, err := listenWithAll(cur, all)
	if err != nil {
		return err
	}
	if next == cur {
		return nil
	}
	if f := s.front.Load(); f != nil {
		if err := f.RebindTCP(next); err != nil {
			return err
		}
	}
	if err := s.changeLocked(func(c *config.Config) { c.Listen = next }); err != nil {
		if f := s.front.Load(); f != nil {
			_ = f.RebindTCP(cur)
		}
		return err
	}
	return nil
}

// SetPublicOrigin sets public.origin ("" none), the web layer anew with it.
func (s *Server) SetPublicOrigin(origin string) error {
	s.gmu.Lock()
	err := s.changeLocked(func(c *config.Config) { c.Public.Origin = origin })
	s.gmu.Unlock()
	if err != nil {
		return err
	}
	s.PublishPublic() // after gmu: it reads the origin under it
	return nil
}

// changeLocked changes the config where the web layer hangs on it (listen, public.origin): a web
// layer opened for it first (a bad origin refused, nothing saved), the config file saved, then put
// in place of the one there, every browser request the old one let in ended. gmu held.
func (s *Server) changeLocked(change func(*config.Config)) error {
	// newWeb reads cfg.StatePath while other settings can change; SaveConfig takes cmu itself.
	s.cmu.Lock()
	next := s.cfg
	change(&next)
	web, err := s.newWeb(next.Gated(), next.Public.Origin)
	s.cmu.Unlock()
	if err != nil {
		return err
	}
	if err := s.SaveConfig(change); err != nil {
		web.Close()
		return err
	}
	old := s.w.Swap(web)
	old.CloseAll()
	old.Close()
	return nil
}

// PublishPublic carries the public address's state anew (the hub's "public").
func (s *Server) PublishPublic() {
	if s.hub != nil {
		s.publicMu.Lock()
		defer s.publicMu.Unlock()
		s.hub.Set("public", s.PublicState(context.Background()))
	}
}

// gateDone answers a gate call's outcome.
func (s *Server) gateDone(w http.ResponseWriter, r *http.Request, err error) {
	var ne *gate.NameError
	switch {
	case err == nil:
		reply(w, http.StatusOK, map[string]any{"ok": true})
	case errors.As(err, &ne):
		reply(w, fault.BadName.Status, api.Error{Code: fault.BadName.Code, Message: err.Error(), NameError: ne.Code})
	default:
		s.error(w, r, err)
	}
}

// loginAvatarKey is the key the face of login of app (a linked Iridium's) is kept under:
// "login:" and its ID.
func (s *Server) loginAvatarKey(app, login string) string { return "login:" + s.loginID(app, login) }

// loginAvatarURL is where the face of login of app, a linked Iridium's, is had, its version in it;
// "" none.
func (s *Server) loginAvatarURL(app, login string) string {
	f, err := s.st.Faces()
	if err != nil {
		return ""
	}
	v, ok := f.Versions[s.loginAvatarKey(app, login)]
	if !ok {
		return ""
	}
	return "/v1/internal/apps/" + url.PathEscape(app) + "/logins/" + url.PathEscape(login) + "/avatar?v=" + v
}

// loginAvatarGet is the face of an app's login; 404 none.
func (s *Server) loginAvatarGet(w http.ResponseWriter, r *http.Request) {
	img, v, ok, err := s.st.Avatar(s.loginAvatarKey(r.PathValue("id"), r.PathValue("login")))
	if err != nil {
		s.error(w, r, err)
		return
	}
	if !ok {
		refuse(w, fault.NotFound, "no avatar")
		return
	}
	serveFace(w, r, img, v)
}
