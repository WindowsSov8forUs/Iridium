package server

// A login of this node's devices and how they are managed (docs/web.md "设备登录"):
//
//   - 签发 again for a login there (POST internal/invites {login}): one not a guest in person or
//     the host; or the login itself in person, guest or not, from a device not added by 添加设备
//     (kumo, 2026-12-07); the link logs in one more device of it.
//   - Its devices' logins (设备登录): listed to it and to who manages; 锁定 one (its row goes, its
//     cookie is refused, its open streams end now): it, or who manages; 续签 one (direct reset to
//     full 180 days, also restoring an expired device within KeepExpired): an admin (Master or host
//     for any login; other admins for themselves and non-Master logins).
//   - Bound from its own page (a person on that login, in person): a passkey, by the login itself,
//     guest or not (kumo, 2026-12-02: no 允许自行绑定).

import (
	"errors"
	"net/http"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

func (s *Server) deviceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/apps/{app}/logins/{login}/devices", s.passkeyLogin(s.listDevices))
	mux.HandleFunc("DELETE /v1/internal/apps/{app}/logins/{login}/devices/{device}", s.passkeyLogin(s.lockDevice))
	mux.HandleFunc("POST /v1/internal/apps/{app}/logins/{login}/devices/{device}/renew", s.managingDevice(s.renewDevice))
}

var (
	errBind = &access.Denied{What: "binding this login", Rule: "only the person on that login binds it"}
)

// managingDevice lets through an admin (host or Admin in person, never an agent without a turn):
// the host or Master may renew any login's devices; another admin may renew its own or any
// non-Master login's devices.
func (s *Server) managingDevice(h func(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, ok := s.webLogin(w, r)
		if !ok {
			return
		}
		c := callerOf(r)
		if !s.panel(c) {
			s.forbid(w, r, errApprove)
			return
		}
		own := c.Web() && c.Login == info.ID
		if !own && !c.Host() && !s.managesLogin(c, info.ID) {
			s.forbid(w, r, errApprove)
			return
		}
		h(w, r, info)
	}
}

// binding lets through a person on the login {login} names, in person, who may bind it (mayBind).
func (s *Server) binding(h func(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, ok := s.webLogin(w, r)
		if !ok {
			return
		}
		if !s.mayBind(callerOf(r), info.ID) {
			s.forbid(w, r, errBind)
			return
		}
		h(w, r, info)
	}
}

// mayBind: c is a person on login, in person: every login binds its own passkeys
// (kumo, 2026-12-02: no 允许自行绑定).
func (s *Server) mayBind(c caller, login string) bool {
	return !c.byAgent() && c.Web() && c.Login == login
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	c := callerOf(r)
	out := api.Devices{Devices: []api.DeviceLogin{}, Links: []api.IssuedLink{}, MayBind: s.mayBind(c, login.ID)}
	for _, d := range s.web().Devices(login.ID, c.web) {
		out.Devices = append(out.Devices, api.DeviceLogin{ID: d.ID, Platform: d.Platform, Device: api.Device(d.Device), Via: api.DeviceVia(d.Via),
			App: d.App, Place: d.Place, Bound: d.Bound, Legacy: d.Legacy, Current: d.Current, Expired: d.Expired,
			CreatedAt: ms(d.CreatedAt), LastSeenAt: ms(d.LastSeenAt), ExpiresAt: ms(d.ExpiresAt)})
	}
	for _, l := range s.web().IssuedLinks(login.ID) {
		out.Links = append(out.Links, api.IssuedLink{ID: l.ID, CreatedAt: ms(l.CreatedAt), ExpiresAt: ms(l.ExpiresAt)})
	}
	reply(w, http.StatusOK, out)
}

// lockDevice is 删除 (the page's key): the device's login ends now, its open streams with it.
func (s *Server) lockDevice(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	if !s.deviceDone(w, r, s.web().LockDevice(login.ID, r.PathValue("device"))) {
		return
	}
	s.logf("server: %s locked a device of %s", callerOf(r).Name, login.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// renewDevice is 续签 (admin only): extends the device's login to a full 180 days from now.
func (s *Server) renewDevice(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	until, err := s.web().RenewDevice(login.ID, r.PathValue("device"))
	if !s.deviceDone(w, r, err) {
		return
	}
	s.logf("server: %s renewed a device of %s", callerOf(r).Name, login.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, api.DeviceRenewed{OK: true, ExpiresAt: ms(until)})
}

func (s *Server) deviceDone(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, webapp.ErrNoDevice):
		refuse(w, fault.NoSuchDevice, err.Error())
	case errors.Is(err, webapp.ErrUnboundDevice):
		refuse(w, fault.UnboundDevice, err.Error())
	default:
		s.error(w, r, err)
	}
	return false
}

// errIssue: a link that logs its opener in as a login already here is the Master's to give, to
// another person (kumo, 2026-12-22: one that issues for itself, or an admin for anyone, would
// spread a login by hand).
var errIssue = &access.Denied{What: "issuing a link for a login", Need: access.NeedRule,
	Rule: "the Master alone, for another person; for the Master's own, ir login link in a terminal of this machine"}

// issueFor is POST internal/invites {login}: 签发 again for a login there, one that lost its
// devices: by the Master in person for another, or by this machine's own ir for any.
func (s *Server) issueFor(w http.ResponseWriter, r *http.Request, req api.NewInvite) {
	c := callerOf(r)
	if !s.inPerson(c) {
		s.forbid(w, r, errApprove)
		return
	}
	if c.ownTerm { // ir login link in this Iridium's own web terminal: a way into any login
		s.forbid(w, r, &access.Denied{What: "issuing a device link", Need: access.NeedRule, Rule: ownTermRule})
		return
	}
	if !s.isMasterCaller(c) {
		s.forbid(w, r, errIssue)
		return
	}
	info, ok := s.gate().Find(req.Login)
	if !ok || info.Kind != gate.KindPanel {
		refuse(w, fault.NoSuchLogin, "no such person here")
		return
	}
	if c.Web() && c.Login == info.ID {
		s.forbid(w, r, errIssue)
		return
	}
	link, err := s.web().IssueLink(info.ID)
	if err != nil {
		s.gateDone(w, r, err)
		return
	}
	s.logf("server: %s issued a link for %s", c.Name, info.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, api.Invite{ID: link.ID, Name: info.Name, URL: link.URL, ExpiresAt: ms(link.ExpiresAt)})
}
