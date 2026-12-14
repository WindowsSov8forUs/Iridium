package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/satori"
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
	mux.HandleFunc("PUT /v1/internal/me/profile", func(w http.ResponseWriter, r *http.Request) { s.gate().ServeProfile(w, r, "") })
	// Another's: who manages only (the gate checks, by Config.Manager).
	// A computer's: its owner's too (owncomputer.go).
	mux.HandleFunc("PUT /v1/internal/apps/{id}/profile", func(w http.ResponseWriter, r *http.Request) {
		if c := callerOf(r); !s.manager(c) && s.ownComputer(c, r.PathValue("id")) {
			s.gate().ServeProfileOf(w, r, r.PathValue("id"))
			return
		}
		s.gate().ServeProfile(w, r, r.PathValue("id"))
	})
	// The device it runs on: its own, or (who manages) another's.
	mux.HandleFunc("PUT /v1/internal/me/device", func(w http.ResponseWriter, r *http.Request) { s.setDevice(w, r, "") })
	mux.HandleFunc("PUT /v1/internal/apps/{id}/device", func(w http.ResponseWriter, r *http.Request) { s.setDevice(w, r, r.PathValue("id")) })
	// The list is public (draft 二「消息」); what manages them only to one that manages (apps).
	mux.HandleFunc("GET /v1/internal/apps", s.apps)
	mux.HandleFunc("GET /v1/internal/nodes", s.nodes)
	mux.HandleFunc("GET /v1/internal/nodes/{node}/avatar", s.nodeAvatarGet) // linknode.go
	s.passkeyRoutes(mux)
	mux.HandleFunc("DELETE /v1/internal/apps/{id}", s.approverOr(s.owns("id"), s.revoke))
	mux.HandleFunc("DELETE /v1/internal/apps/{id}/logins/{login}", s.admin(s.removeLogin))
	// The face of another app's login (this node's are the gate's: PUT apps/{id}/profile): a non-guest
	// person gives or takes it; anyone sees it where the login speaks.
	mux.HandleFunc("GET /v1/internal/apps/{id}/logins/{login}/avatar", s.loginAvatarGet)
	mux.HandleFunc("PUT /v1/internal/apps/{id}/logins/{login}/avatar", s.admin(s.loginAvatarPut))
	mux.HandleFunc("DELETE /v1/internal/apps/{id}/logins/{login}/avatar", s.admin(s.loginAvatarPut))
	// An app's own login's face, given by the app itself with its TOKEN (another Iridium's, for
	// the roles it offers here: internal/link showFaces).
	mux.HandleFunc("PUT /v1/internal/me/logins/{login}/avatar", s.ownLoginAvatarPut)
	// An app's own login's name and face, by its TOKEN (another Iridium's agents and people as
	// they first speak here: linkremote.go).
	mux.HandleFunc("PUT /v1/internal/me/logins/{login}/profile", s.ownLoginProfilePut)
	// A person of this node (a login of its app, {app} its node ID) in 访客模式 or not, a guest's
	// channels: one not a guest sets them (guest.go).

	// Not s.manage: 签发 for itself is every login's in person (issueFor); a new login is who
	// manages' (invite).
	mux.HandleFunc("POST /v1/internal/invites", s.invite)
	mux.HandleFunc("GET /v1/internal/needs", s.listNeeds) // needs_more.go
	mux.HandleFunc("POST /v1/internal/needs/{id}", s.answerNeed)
	mux.HandleFunc("GET /v1/internal/needs/{id}", s.needState)
	mux.HandleFunc("GET /v1/internal/usage", s.usage) // routes_usage.go
	// The home page's numbers, sums only: every caller's (routes_home.go).
	mux.HandleFunc("GET /v1/internal/home", s.home)
	mux.HandleFunc("POST /v1/internal/usage/reassign", s.usageMove)
	// Each agent's account as last read: its quota windows, or its balance (dsh); asked for, not
	// carried (kumo, 2026-11-24).
	mux.HandleFunc("GET /v1/internal/quota", s.nonGuestOnly(func(w http.ResponseWriter, r *http.Request) { reply(w, http.StatusOK, s.m.Quota()) }))
	mux.HandleFunc("POST /v1/internal/quota/refresh", s.nonGuestOnly(s.quotaRefresh))
	mux.HandleFunc("GET /v1/internal/sessions/{id}/quota", s.manageOrGuest(s.sessionQuota))
	mux.HandleFunc("GET /v1/internal/public", s.localManage(s.publicState))
	// Opening or closing the web layer: a person's ir at the host only (decision 3), never a login.
	mux.HandleFunc("PUT /v1/internal/public", func(w http.ResponseWriter, r *http.Request) {
		if !callerOf(r).machine() {
			forbid(w, errors.New("only the host's ir sets public.origin"))
			return
		}
		s.setPublic(w, r)
	})
	// Turning the public address on, step by step (public.Flow, docs/public.md): a direct local/LAN
	// host admin or host CLI only, never an external login arriving via public.origin.
	mux.HandleFunc("POST /v1/internal/public/flow", s.localAdmin(func(w http.ResponseWriter, r *http.Request) {
		var req api.StartPublic
		if !readJSON(w, r, &req) || !s.hasFlow(w) {
			return
		}
		if err := s.Flow.Start(req); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		s.publicState(w, r)
	}))
	mux.HandleFunc("POST /v1/internal/public/flow/answer", s.localAdmin(func(w http.ResponseWriter, r *http.Request) {
		var req api.PublicAnswer
		if !readJSON(w, r, &req) || !s.hasFlow(w) {
			return
		}
		if err := s.Flow.Answer(req.Host); err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
		s.publicState(w, r)
	}))
	mux.HandleFunc("POST /v1/internal/public/flow/retry", s.localAdmin(func(w http.ResponseWriter, r *http.Request) {
		if !s.hasFlow(w) {
			return
		}
		if err := s.Flow.Retry(); err != nil {
			fail(w, http.StatusConflict, err.Error())
			return
		}
		s.publicState(w, r)
	}))
	mux.HandleFunc("DELETE /v1/internal/public", s.localAdmin(func(w http.ResponseWriter, r *http.Request) {
		if !s.hasFlow(w) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		if err := s.Flow.Off(ctx); err != nil {
			fail(w, http.StatusBadGateway, err.Error())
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
		if !callerOf(r).machine() {
			forbid(w, errors.New("only the host's ir gets this machine's way in"))
			return
		}
		web := s.web()
		if web == nil {
			fail(w, http.StatusConflict, "no web layer here")
			return
		}
		reply(w, http.StatusOK, api.LocalWindow{
			Link:    s.localBase() + webapp.LocalPath + "?code=" + web.LocalCode(),
			Expires: time.Now().Add(webapp.LocalCodeLife).UnixMilli(),
			Cookie:  webapp.LocalCookie, CookieValue: web.LocalSecret(),
		})
	})
	// The tunnel made to match public.json now (ir public, after writing or removing it).
	mux.HandleFunc("POST /v1/internal/public/tunnel", func(w http.ResponseWriter, r *http.Request) {
		if !callerOf(r).machine() {
			forbid(w, errors.New("only the host's ir runs the tunnel"))
			return
		}
		if s.Tunnel == nil {
			fail(w, http.StatusConflict, "no tunnel here")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := s.Tunnel.Check(ctx); err != nil {
			fail(w, http.StatusBadGateway, err.Error())
			return
		}
		reply(w, http.StatusOK, map[string]bool{"ok": true})
	})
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
var errManageApps = errors.New("only a host admin or the local entry can manage this")

// manage lets who manages through (manager: also an agent's ir of a turn of one's, to read or to
// ask a person); apps manage nothing.
func (s *Server) manage(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.manager(callerOf(r)) {
			forbid(w, errManageApps)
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
		if c := callerOf(r); !s.nonGuestAt(c, r.PathValue("id")) && !s.guestSteers(c, r.PathValue("id")) {
			forbid(w, errManageApps)
			return
		}
		h(w, r)
	}
}

// admin limits changes to a host admin in person or the local entry.
func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.panel(callerOf(r)) {
			forbid(w, errManageApps)
			return
		}
		h(w, r)
	}
}

// localPanel reports whether c is a host admin in person arriving directly at this machine (local
// or private LAN browser, or host socket), never an external session arriving through public.origin.
func (s *Server) localPanel(c caller) bool { return c.Host() && s.panel(c) }

// localAdmin limits host-level configuration (such as public access) to direct local/LAN admins.
func (s *Server) localAdmin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.localPanel(callerOf(r)) {
			forbid(w, errors.New("only a local host admin may change this"))
			return
		}
		h(w, r)
	}
}

// localManage allows direct local/LAN admins and host-socket managers (including local agents on a
// manager's turn) to read host-level state, while blocking external public.origin logins.
func (s *Server) localManage(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r)
		if !(c.Host() || c.socket) || !s.manager(c) {
			forbid(w, errors.New("only a local host manager may read this"))
			return
		}
		h(w, r)
	}
}

func (s *Server) finishWelcome(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !c.person() || c.Login == "" {
		forbid(w, errors.New("only a logged-in person finishes onboarding"))
		return
	}
	if err := s.st.ClearWelcomePending(c.Login); err != nil {
		s.error(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

var errApprove = errors.New("this request needs an authorized person")

func (s *Server) bashUser(c caller) bool { return !c.byAgent() && s.nonGuest(c) }

func (s *Server) bashPerson(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r)
		if !s.bashUser(c) {
			forbid(w, errNonGuestOnly)
			return
		}
		h(w, r)
	}
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	info, ok := s.gate().Endpoint(c.Endpoint())
	if !ok {
		refuse(w, http.StatusUnprocessableEntity, "no_such_app", "no such app or login")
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
		s.error(w, err)
		return
	}
	c := callerOf(r)
	manages := s.panel(c)
	visible := out.Apps[:0]
	for _, a := range out.Apps {
		if !a.Host && (a.Computer != nil || a.Type == api.TypeComputer) && !s.can(c.Identity, a.ID).Bash {
			continue
		}
		if a.Type == linkAppType && (c.Web() || c.Host()) {
			s.receivedView(c, &a)
		}
		visible = append(visible, a)
	}
	out.Apps = visible
	if !manages {
		full := out
		out = publicApps(out, s.self)
		for i, a := range out.Apps {
			if a.LinkGrant != nil && a.LinkGrant.Bash {
				out.Apps[i].Far, out.Apps[i].Shares = full.Apps[i].Far, full.Apps[i].Shares
			}
		}
		// Another Iridium's person adding to a channel its link shares (?channel=): the apps as
		// one not a guest sees them, each Iridium's shares with them and whether it takes seats now
		// (its + lists them, FarRows).
		if ch := r.URL.Query().Get("channel"); ch != "" && s.nonGuestAt(c, ch) {
			for i := range out.Apps {
				if j := slices.IndexFunc(full.Apps, func(a api.App) bool { return a.ID == out.Apps[i].ID }); j >= 0 {
					out.Apps[i].Shares, out.Apps[i].Far = full.Apps[j].Shares, full.Apps[j].Far
				}
			}
		} else if !s.nonGuest(c) {
			out = s.sharedApps(c, out)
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
			out.Links = s.linkViews(c)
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
func (s *Server) allApps() (api.Apps, error) {
	a := s.gate().Access()
	out := api.Apps{Apps: []api.App{}, Logins: []api.Login{}, Invites: []api.PendingInvite{}, Full: true}
	computers := s.computers()
	host, _ := s.gate().Endpoint(gate.HostID)
	h := s.appOf(host)
	h.Computer = s.hostComputer()
	out.Apps = append(out.Apps, h)
	// Ir-Web wears the host's face (kumo, 2026-11-26): the same Iridium, through a browser.
	web := api.App{ID: s.self, Name: s.ownName(), Web: true, Avatar: h.Avatar}
	var apps []api.App
	for _, e := range a.Endpoints {
		if e.Kind == gate.KindPanel {
			l := s.loginOf(e)
			out.Logins = append(out.Logins, l)
			web.Logins++
			web.Online = web.Online || l.Online
			web.Connections += l.Connections
			web.UsedToday += l.UsedToday
			web.LastSeenAt = max(web.LastSeenAt, l.LastSeenAt)
			continue
		}
		app := s.appOf(e)
		if m := computers[e.ID]; m != nil {
			app.Computer, app.Online = m, m.Online
			// One paired before its type was said is a computer all the same: one word for it.
			if app.Type == "" {
				app.Type = api.TypeComputer
			}
		}
		// Whose personal computer it is, locked strictly to that single login (never shared).
		if o, ok := s.gate().Endpoint(e.Owner); ok && e.Owner != "" && o.Kind == gate.KindPanel && app.Type == api.TypeComputer {
			app.Owner = &api.AppOwner{ID: o.ID, Name: o.Name}
		}
		if app.Type == linkAppType {
			// Reached as the links say (nodeOnline: their connection, whichever side dialed it), not by
			// its connections in alone (#953: one linked back late was 已断开 here a long while).
			app.Online = app.Online || s.nodeOnline(e.ID)
			app.Far, app.Shares = s.far.Remote(e.ID).Online(), s.sharesOf(e.ID)
			st := s.standOf(e.ID)
			app.Version, app.Old = st.Version, st.Old
		}
		apps = append(apps, app)
	}
	// This node's app only with more than one login (or a public origin): one alone is this
	// machine's person.
	if s.web().Public() || web.Logins > 1 {
		out.Apps = append(out.Apps, web)
	}
	out.Apps = append(out.Apps, apps...)
	others, err := s.st.Logins()
	if err != nil {
		return api.Apps{}, err
	}
	shown := s.shownNames()
	for _, l := range others {
		face := s.loginAvatarURL(l.App, l.ID)
		name, one := shown[l.App+"/"+l.ID]
		if !one {
			name = l.Name
		} else if face == "" {
			// An app's one login is the app (kumo #270): its face too.
			face = ""
			if info, ok := s.gate().Endpoint(l.App); ok {
				face = info.Avatar
			}
		}
		out.Logins = append(out.Logins, api.Login{App: l.App, ID: l.ID, Name: name, Avatar: face, CreatedAt: ms(l.CreatedAt),
			LastSeenAt: ms(l.LastActive), ApprovedAt: ms(l.ApprovedAt)})
	}
	for _, i := range s.web().Invites() {
		out.Invites = append(out.Invites, api.PendingInvite{ID: i.ID, Name: i.Name, Setup: i.Setup,
			CreatedAt: ms(i.CreatedAt), ExpiresAt: ms(i.ExpiresAt)})
	}
	return out, nil
}

// publicApps is what every caller sees of the list: the apps and the approved logins, who they
// are and whether they are online, the apps' computers; not their trust or usage, nor the
// logins waiting or the invites.
func publicApps(in api.Apps, self string) api.Apps {
	out := api.Apps{Apps: make([]api.App, 0, len(in.Apps)), Logins: []api.Login{}, Invites: []api.PendingInvite{}}
	for _, a := range in.Apps {
		out.Apps = append(out.Apps, api.App{ID: a.ID, Name: a.Name, Type: a.Type, Avatar: a.Avatar, Host: a.Host, Web: a.Web,
			Online: a.Online, Connections: a.Connections, LastSeenAt: a.LastSeenAt, Device: a.Device, Computer: a.Computer, Owner: a.Owner, Users: a.Users,
			Version: a.Version, Old: a.Old, Received: a.Received, LinkGrant: a.LinkGrant})
	}
	for _, l := range in.Logins {
		if l.ApprovedAt == 0 && l.App != self {
			continue
		}
		out.Logins = append(out.Logins, api.Login{App: l.App, ID: l.ID, Name: l.Name, Avatar: l.Avatar, Online: l.Online, Connections: l.Connections,
			LastSeenAt: l.LastSeenAt, ApprovedAt: l.ApprovedAt, Device: l.Device})
	}
	return out
}

// revoke removes an app, a login ("应用/登录", or for a person its ID) or an unused invite. The
// host and this node's app are built in.
func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	ref := r.PathValue("id")
	if gate.IsHostRef(ref) || ref == s.self {
		refuse(w, http.StatusUnprocessableEntity, "built_in", ref+" is built in")
		return
	}
	if rest, ok := strings.CutPrefix(ref, s.self+"/"); ok && strings.Contains(rest, "/") {
		ref = rest // a bot's login by its ID, "<self>/<app>/<login>"
	}
	if app, login, ok := strings.Cut(ref, "/"); ok && app != s.self {
		s.dropLogin(w, app, login)
		return
	}
	s.gateDone(w, s.removeRef(callerOf(r), ref))
}

// Managing an existing login can also give its holder's rights to another
// device. An admin cannot issue for, or remove, a peer or the Master.
func (s *Server) managesLogin(c caller, login string) bool {
	if !s.panel(c) {
		return false
	}
	m, err := s.st.AccessList(store.Host)
	if err != nil {
		return false
	}
	who := s.personID(login)
	return who != m.Master && (!m.Users[who].Admin || m.Master != "" && m.Master == c.ID())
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
	return s.gate().Revoke(info.ID)
}

// removeLogin removes login {login} of app {id}: for another app's, it asks again as it next speaks;
// a linked Iridium's, never (dropLogin).
func (s *Server) removeLogin(w http.ResponseWriter, r *http.Request) {
	app, login := r.PathValue("id"), r.PathValue("login")
	if app == s.self {
		s.gateDone(w, s.removeRef(callerOf(r), s.personID(login)))
		return
	}
	s.dropLogin(w, app, login)
}

func (s *Server) dropLogin(w http.ResponseWriter, appRef, login string) {
	info, found := s.appRef(appRef)
	if !found || info.Kind != gate.KindChannel || info.Host() {
		refuse(w, http.StatusUnprocessableEntity, "no_such_app", s.appMiss(appRef).Error())
		return
	}
	// Another Iridium's logins are approved with its link, all of them (kumo, 2026-12-08): the link
	// is removed, not one of them; one not wanted in a channel is taken out of that channel.
	if isNode(info) {
		refuse(w, http.StatusUnprocessableEntity, "node_login", "a linked Iridium's logins go with its link: remove the link")
		return
	}
	gone, err := s.st.DeleteLogin(info.ID, login)
	if err != nil {
		s.error(w, err)
		return
	}
	s.leaveAll(func(m string) bool { return m == s.loginID(info.ID, login) })
	if !gone {
		refuse(w, http.StatusUnprocessableEntity, "no_such_login", "no such login: "+appRef+"/"+login)
		return
	}
	if err := s.st.DeleteAvatar(s.loginAvatarKey(info.ID, login)); err != nil {
		s.logf("server: the face of login %s of %s: %v", login, info.Name, err)
	}
	s.botFaces.Delete(botFaceKey{info.ID, login})
	s.logf("server: login %s of %s removed", login, info.Name)
	s.sat.LoginEvent(info.ID, "login-removed", satori.LoginInfo{ID: login, Name: login})
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// setDevice sets the device app or login ref (ID or name; "" the caller) runs on.
func (s *Server) setDevice(w http.ResponseWriter, r *http.Request, ref string) {
	var req api.SetDevice
	if !readJSON(w, r, &req) {
		return
	}
	if !req.Device.Valid() {
		fail(w, http.StatusBadRequest, `device is "computer", "laptop", "phone" or "none"`)
		return
	}
	c := callerOf(r)
	if ref == "" {
		ref = c.ID()
	}
	info, found := s.appRef(ref)
	if !found {
		refuse(w, http.StatusUnprocessableEntity, "no_such_app", s.appMiss(ref).Error())
		return
	}
	if !s.ownCard(c, info) && !s.manager(c) {
		forbid(w, errors.New("only this node's people and the host set another's device"))
		return
	}
	if info.Kind == gate.KindChannel && !info.Host() {
		refuse(w, http.StatusUnprocessableEntity, "no_device", "only a browser and the host have a device")
		return
	}
	// A browser's own (the settings' key): the passkey it logged in with, its device.
	if pk := s.web().SessionPasskey(c.web); s.cardID(info) == c.ID() && pk != "" {
		if err := s.web().SetPasskeyDevice(info.ID, pk, string(req.Device)); err != nil {
			s.error(w, err)
			return
		}
		s.terminalsChanged()
		reply(w, http.StatusOK, api.SetDevice{Device: s.deviceOf(info.ID)})
		return
	}
	if err := s.st.SetDevice(info.ID, string(req.Device)); err != nil {
		s.error(w, err)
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
	if req.Login == "" && !s.manager(c) {
		forbid(w, errManageApps)
		return
	}
	if !s.web().Public() {
		refuse(w, http.StatusForbidden, "not_public", "no public origin: passkeys need one (ir public)")
		return
	}
	if req.Login != "" { // 签发 again, for a login there or for itself (routes_devices.go)
		s.issueFor(w, r, req)
		return
	}
	if _, err := s.web().CheckLoginName(req.Name); req.Name != "" && err != nil {
		s.gateDone(w, err)
		return
	}
	if c.agent {
		cf := s.asks.addNeed(api.Need{Kind: api.NeedInvite, Name: req.Name, Asker: c.Name, Session: c.session, Channels: s.inviteChannels(c.session)})
		s.logf("server: %s asks a person for an invite (%s), need %s", c.Name, req.Name, cf.ID)
		reply(w, http.StatusAccepted, api.Pending{Need: cf})
		return
	}
	if !s.panel(c) {
		forbid(w, errApprove)
		return
	}
	slot, err := s.slotOf(c, store.Access{Admin: req.Admin, Bash: req.Bash, Guilds: req.Guilds}, nil)
	if err != nil {
		s.fault(w, err)
		return
	}
	inv, err := s.makeInvite(req.Name, slot)
	if err != nil {
		s.gateDone(w, err)
		return
	}
	reply(w, http.StatusOK, inv)
}

// ask turns an agent's request for a secret into a need for a person: 202 and no secret.
func (s *Server) ask(w http.ResponseWriter, c caller, kind api.NeedKind, name string) {
	cf := s.asks.add(kind, name, c.Name, c.session)
	s.logf("server: %s asks a person for a %s (%s), need %s", c.Name, kind, name, cf.ID)
	reply(w, http.StatusAccepted, api.Pending{Need: cf})
}

// makeInvite makes a slot for a login of this node of 访客模式 (and channels) slot says
// (docs/api.md "身份").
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
}

// pairerOf is the login of this node a person allowing a pairing is on (an owner is kept by its
// login: gate.SetOwner), "" for any other caller.
func pairerOf(c caller) string {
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
	// Check the kind while the request is still available to its authorized audience.
	cf, ok := s.asks.lookup(id, true)
	if !s.mayHandleNeed(c, cf) {
		forbid(w, errApprove)
		return
	}
	var slot inviteSlot
	if ok && a.Allow {
		switch {
		case cf.Kind == api.NeedInvite:
			chs := a.Channels
			if chs == nil && !a.Bash && len(a.Guilds) == 0 {
				chs = cf.Channels
			}
			var err error
			slot, err = s.slotOf(c, store.Access{Admin: a.Admin, Bash: a.Bash, Guilds: a.Guilds}, chs)
			if err != nil {
				s.fault(w, err)
				return
			}
		case cf.Kind == api.NeedSecretSet && (a.Value == "" || len(a.Value) > secrets.MaxValue):
			refuse(w, http.StatusUnprocessableEntity, "bad_value", "type the value (64 KiB at most)")
			return
		case cf.Kind == api.NeedAppJoin && !s.checkBackOffer(w, cf, a):
			return
		}
	}
	cf, ok = s.asks.take(id)
	if !ok {
		refuse(w, http.StatusUnprocessableEntity, "no_such_need", "no such need waiting")
		return
	}
	st := api.NeedState{ID: id, Kind: cf.Kind, Name: cf.Name, State: "denied"}
	out := api.NeedReply{}
	var err error
	switch {
	case !a.Allow && cf.Kind == api.NeedLoginJoin:
		// Denied, it is gone: it asks again as it next speaks.
		_, err = s.st.DeleteLogin(cf.App.ID, cf.Login)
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
		var tok *api.Token
		if tok, err = s.pairAllowed(cf, pairerOf(c)); err == nil {
			s.pairBacked(cf, a, tok.App.ID, s.ownName())
			s.pairToken(id, tok.Token, tok.Login)
			st.Name = tok.App.Name
		}
	case cf.Kind == api.NeedComputerJoin, cf.Kind == api.NeedComputerLeave:
		err = s.joinedAllowed(cf, c)
	case cf.Kind == api.NeedComputerGrant:
		err = s.grantNeed(r.Context(), cf, c.Name)
		if errors.Is(err, errGrantDeclined) {
			st.State, err = "denied", nil
			a.Allow = false
		}
	case cf.Kind == api.NeedLoginJoin:
		var there bool
		if there, err = s.st.ApproveLogin(cf.App.ID, cf.Login, time.Now()); err == nil && !there {
			err = errors.New("the login is gone")
		}
		if err == nil {
			s.sat.LoginEvent(cf.App.ID, "login-added", satori.LoginInfo{ID: cf.Login, Name: cf.Name})
		}
		s.terminalsChanged()
	}
	if a.Allow {
		st.State = "allowed"
	}
	if err != nil {
		st.State, st.Error = "failed", err.Error()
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
	// An agent can poll its own request but cannot decide it.
	if !s.mayHandleNeed(c, n) && !(c.socket && c.byAgent() && (!found || c.session == n.Session)) {
		forbid(w, errApprove)
		return
	}
	var d time.Duration
	if v := r.URL.Query().Get("wait"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			refuse(w, http.StatusUnprocessableEntity, "bad_wait", "bad wait")
			return
		}
		d = time.Duration(min(n, 60)) * time.Second
	}
	st, ok := s.asks.wait(r.Context(), r.PathValue("id"), d)
	if !ok {
		refuse(w, http.StatusUnprocessableEntity, "no_such_need", "no such need")
		return
	}
	reply(w, http.StatusOK, st)
}

func (s *Server) publicState(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusOK, s.PublicState(r.Context()))
}

// PublicState is the public address, how it is had and the way to it.
func (s *Server) PublicState(ctx context.Context) api.PublicState {
	st := api.PublicState{Origin: s.origin(), Flow: api.PublicFlow{Steps: []api.PublicStep{}}}
	st.Passkeys = s.web().HasPasskey()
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
		fail(w, http.StatusConflict, "no public flow here")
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

// setPublic sets public.origin: a new web layer takes over, every browser request the old one let in
// is ended (apps' TOKEN traffic stays), and the config file says it for the next start.
func (s *Server) setPublic(w http.ResponseWriter, r *http.Request) {
	var req api.SetPublic
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.SetPublicOrigin(req.Origin); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.logf("server: %s set public.origin to %q", callerOf(r).Name, req.Origin)
	s.publicState(w, r)
}

// SetPublicOrigin opens the web layer for origin ("" is off: this machine only) in place of the one
// there.
func (s *Server) SetPublicOrigin(origin string) error {
	if err := s.setPublicOrigin(origin); err != nil {
		return err
	}
	s.PublishPublic() // after gmu: it reads the origin under it
	return nil
}

func (s *Server) setPublicOrigin(origin string) error {
	s.gmu.Lock()
	defer s.gmu.Unlock()
	// newWeb reads cfg.StatePath while other settings can change. SaveConfig
	// takes cmu itself, after the new web layer has opened successfully.
	s.cmu.Lock()
	web, err := s.newWeb(origin)
	s.cmu.Unlock()
	if err != nil {
		return err
	}
	if err := s.SaveConfig(func(c *config.Config) { c.Public.Origin = origin }); err != nil {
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
func (s *Server) gateDone(w http.ResponseWriter, err error) {
	var ne *gate.NameError
	switch {
	case err == nil:
		reply(w, http.StatusOK, map[string]any{"ok": true})
	case errors.As(err, &ne):
		reply(w, http.StatusUnprocessableEntity, api.Error{Code: "bad_name", Message: err.Error(), NameError: ne.Code})
	case errors.Is(err, gate.ErrNotFound), errors.Is(err, webapp.ErrNotFound):
		refuse(w, http.StatusUnprocessableEntity, "not_found", err.Error())
	case errors.Is(err, webapp.ErrLastPasskey):
		refuse(w, http.StatusConflict, "last_passkey", err.Error())
	case errors.Is(err, gate.ErrComputerOwner):
		refuse(w, http.StatusConflict, "computer_owner", err.Error())
	case errors.Is(err, webapp.ErrNotPublic):
		refuse(w, http.StatusForbidden, "not_public", err.Error())
	case errors.Is(err, gate.ErrLocal), errors.Is(err, gate.ErrBuiltIn):
		refuse(w, http.StatusUnprocessableEntity, "built_in", err.Error())
	default:
		s.error(w, err)
	}
}

// loginAvatarKey is the key the face of login of app (not a person of this node) is kept under:
// "login:" and its ID.
func (s *Server) loginAvatarKey(app, login string) string { return "login:" + s.loginID(app, login) }

// loginAvatarURL is where the face of login of app is had, its version in it; "" none.
func (s *Server) loginAvatarURL(app, login string) string {
	_, v, ok, err := s.st.Avatar(s.loginAvatarKey(app, login))
	if err != nil || !ok {
		return ""
	}
	return "/v1/internal/apps/" + url.PathEscape(app) + "/logins/" + url.PathEscape(login) + "/avatar?v=" + v
}

// appLogin is the app {id} (its ID or name) of a request and its login {login}, one of another
// app than this node's; when there is none it has answered.
func (s *Server) appLogin(w http.ResponseWriter, r *http.Request) (app, login string, ok bool) {
	info, found := s.appRef(r.PathValue("id"))
	if !found || info.Kind != gate.KindChannel || info.Host() {
		refuse(w, http.StatusUnprocessableEntity, "no_such_app", s.appMiss(r.PathValue("id")).Error())
		return "", "", false
	}
	login = r.PathValue("login")
	if _, there, err := s.st.Login(info.ID, login); err != nil || !there {
		if err != nil {
			s.error(w, err)
		} else {
			refuse(w, http.StatusUnprocessableEntity, "no_such_login", "no such login: "+info.Name+"/"+login)
		}
		return "", "", false
	}
	return info.ID, login, true
}

// loginAvatarGet is the face of an app's login; 404 none.
func (s *Server) loginAvatarGet(w http.ResponseWriter, r *http.Request) {
	img, v, ok, err := s.st.Avatar(s.loginAvatarKey(r.PathValue("id"), r.PathValue("login")))
	if err != nil {
		s.error(w, err)
		return
	}
	if !ok {
		refuse(w, http.StatusNotFound, "not_found", "no avatar")
		return
	}
	serveFace(w, r, img, v)
}

// ownLoginAvatarPut gives a login of the app that calls a face (the body as loginAvatarPut's):
// an app's own TOKEN only, of a login it has here.
func (s *Server) ownLoginAvatarPut(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.agent || c.App == "" || c.Host() || c.App == s.self {
		forbid(w, errors.New("an app's own TOKEN only"))
		return
	}
	if info, ok := s.gate().Endpoint(c.App); !ok || info.Kind != gate.KindChannel {
		forbid(w, errors.New("an app's own TOKEN only"))
		return
	}
	login := r.PathValue("login")
	if _, there, err := s.st.Login(c.App, login); err != nil || !there {
		if err != nil {
			s.error(w, err)
		} else {
			refuse(w, http.StatusUnprocessableEntity, "no_such_login", "no such login: "+login)
		}
		return
	}
	img, v, good := avatarBody(w, r)
	if !good {
		return
	}
	if err := s.changeLogin(c.App, login, loginChange{avatar: img, version: v}); err != nil {
		s.fault(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// loginAvatarPut gives an app's login a face (the body: a PNG, JPEG or WebP image, or JSON with
// it in base64), or with DELETE takes it away.
func (s *Server) loginAvatarPut(w http.ResponseWriter, r *http.Request) {
	app, login, ok := s.appLogin(w, r)
	if !ok {
		return
	}
	change := loginChange{removeAvatar: r.Method == http.MethodDelete}
	if !change.removeAvatar {
		var good bool
		change.avatar, change.version, good = avatarBody(w, r)
		if !good {
			return
		}
	}
	if err := s.changeLogin(app, login, change); err != nil {
		s.fault(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"ok": true})
}
