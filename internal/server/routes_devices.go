package server

// A login of ir_web's devices and what renews them (docs/api.md "身份", docs/web.md "设备"):
//
//   - 签发 again for a login there (POST internal/invites {login}): one not a guest in person or
//     the host; or the login itself in person, guest or not, from a device not added by 添加设备
//     (kumo, 2026-12-07); the link logs in one more device of it.
//   - Its devices' logins (设备登录): listed to it and to who manages; 锁定 one (its row goes, its
//     cookie is refused, its open streams end now): it, or who manages; a device's renewal locked
//     by wrong codes unlocked: one not a guest in person or the host.
//   - Bound from its own page (a person on that login, in person): a passkey and an
//     authenticator, by the login itself, guest or not (kumo, 2026-12-02: no 允许自行绑定).
//     The authenticator removed: it, or who manages.

import (
	"errors"
	"net/http"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

func (s *Server) deviceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/apps/ir_web/logins/{login}/devices", s.passkeyLogin(s.listDevices))
	mux.HandleFunc("DELETE /v1/internal/apps/ir_web/logins/{login}/devices/{device}", s.passkeyLogin(s.lockDevice))
	mux.HandleFunc("POST /v1/internal/apps/ir_web/logins/{login}/devices/{device}/unlock", s.managing(s.unlockDevice))
	mux.HandleFunc("POST /v1/internal/apps/ir_web/logins/{login}/authenticator", s.binding(s.beginAuthenticator))
	mux.HandleFunc("PUT /v1/internal/apps/ir_web/logins/{login}/authenticator", s.binding(s.confirmAuthenticator))
	mux.HandleFunc("DELETE /v1/internal/apps/ir_web/logins/{login}/authenticator", s.passkeyLogin(s.removeAuthenticator))
}

var (
	errBind = errors.New("only a person on that login binds it")
)

// managing lets through one not a guest in person or the host (never an agent), with the login
// of ir_web {login} names found.
func (s *Server) managing(h func(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, ok := s.webLogin(w, r)
		if !ok {
			return
		}
		if !s.panel(callerOf(r)) {
			forbid(w, errApprove)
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
			forbid(w, errBind)
			return
		}
		h(w, r, info)
	}
}

// mayBind: c is a person on login, in person: every login binds its own passkeys and
// authenticator (kumo, 2026-12-02: no 允许自行绑定).
func (s *Server) mayBind(c caller, login string) bool {
	return !c.byAgent() && c.Web() && c.ID() == login
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	c := callerOf(r)
	out := api.Devices{Devices: []api.DeviceLogin{}, Links: []api.IssuedLink{}, MayBind: s.mayBind(c, login.ID)}
	for _, d := range s.web().Devices(login.ID, c.web) {
		out.Devices = append(out.Devices, api.DeviceLogin{ID: d.ID, Platform: d.Platform, Device: api.Device(d.Device), Via: api.DeviceVia(d.Via),
			App: d.App, Place: d.Place, Bound: d.Bound, Legacy: d.Legacy, Current: d.Current, Expired: d.Expired,
			RenewLockedUntil: ms(d.RenewLockedUntil), CreatedAt: ms(d.CreatedAt), LastSeenAt: ms(d.LastSeenAt), ExpiresAt: ms(d.ExpiresAt)})
	}
	for _, l := range s.web().IssuedLinks(login.ID) {
		out.Links = append(out.Links, api.IssuedLink{ID: l.ID, CreatedAt: ms(l.CreatedAt), ExpiresAt: ms(l.ExpiresAt)})
	}
	var at time.Time
	out.Authenticator, at = s.web().Authenticator(login.ID)
	out.AuthenticatorAt = ms(at)
	reply(w, http.StatusOK, out)
}

// lockDevice is 删除 (the page's key): the device's login ends now, its open streams with it.
func (s *Server) lockDevice(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	if !s.deviceDone(w, s.web().LockDevice(login.ID, r.PathValue("device"))) {
		return
	}
	s.logf("server: %s locked a device of %s", callerOf(r).Name, login.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) unlockDevice(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	if !s.deviceDone(w, s.web().UnlockRenewal(login.ID, r.PathValue("device"))) {
		return
	}
	s.logf("server: %s let a device of %s renew again", callerOf(r).Name, login.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) deviceDone(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, webapp.ErrNoDevice):
		refuse(w, http.StatusUnprocessableEntity, "no_such_device", err.Error())
	default:
		s.error(w, err)
	}
	return false
}

// beginAuthenticator makes a secret to bind, shown this once: text, URI, QR code.
func (s *Server) beginAuthenticator(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	secret, uri, err := s.web().BeginTOTP(login.ID)
	if err != nil {
		s.gateDone(w, err)
		return
	}
	out := api.AuthenticatorSetup{Secret: secret, URI: uri, ExpiresAt: ms(time.Now().Add(10 * time.Minute))}
	if out.QR, err = qrSVG(uri); err != nil {
		s.logf("server: the authenticator's QR code: %v", err)
	}
	reply(w, http.StatusOK, out)
}

// confirmAuthenticator binds it once a code from it is right.
func (s *Server) confirmAuthenticator(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	var req api.AuthenticatorCode
	if !readJSON(w, r, &req) {
		return
	}
	switch err := s.web().ConfirmTOTP(login.ID, req.Code); {
	case errors.Is(err, webapp.ErrBadCode):
		refuse(w, http.StatusBadRequest, "bad_code", err.Error())
		return
	case errors.Is(err, webapp.ErrNoPending):
		refuse(w, http.StatusConflict, "no_pending", err.Error())
		return
	case err != nil:
		s.error(w, err)
		return
	}
	s.logf("server: an authenticator bound to %s", login.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) removeAuthenticator(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	if err := s.web().RemoveTOTP(login.ID); err != nil {
		s.error(w, err)
		return
	}
	s.logf("server: %s removed the authenticator of %s", callerOf(r).Name, login.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// issueFor is POST internal/invites {login}: 签发 again for a login there, by one not a guest in
// person or the host; or by a person on that login for itself (kumo, 2026-12-07: a guest too),
// from a device that may let others in (not one by 添加设备), a few unused at once.
func (s *Server) issueFor(w http.ResponseWriter, r *http.Request, req api.NewInvite) {
	c := callerOf(r)
	if c.byAgent() {
		forbid(w, errApprove)
		return
	}
	info, ok := s.gate().Find(req.Login)
	own := ok && info.Kind == gate.KindPanel && c.Web() && c.ID() == info.ID
	if !own && !s.mayApprove(c) {
		forbid(w, errApprove)
		return
	}
	if !ok || info.Kind != gate.KindPanel {
		refuse(w, http.StatusUnprocessableEntity, "no_such_login", "no such login of ir_web")
		return
	}
	if own {
		s.issued(w, c, info, func() (webapp.InviteLink, error) { return s.web().IssueOwnLink(info.ID, c.web) })
		return
	}
	s.issued(w, c, info, func() (webapp.InviteLink, error) { return s.web().IssueLink(info.ID) })
}

// issued answers a link issue makes for login.
func (s *Server) issued(w http.ResponseWriter, c caller, info gate.EndpointInfo, issue func() (webapp.InviteLink, error)) {
	link, err := issue()
	switch {
	case errors.Is(err, webapp.ErrAddedDevice), errors.Is(err, webapp.ErrNoDevice):
		refuse(w, http.StatusForbidden, "added_device", err.Error())
		return
	case errors.Is(err, webapp.ErrTooManyLinks):
		refuse(w, http.StatusTooManyRequests, "too_many_links", err.Error())
		return
	}
	if err != nil {
		s.gateDone(w, err)
		return
	}
	out := api.Invite{ID: link.ID, Name: info.Name, URL: link.URL, ExpiresAt: ms(link.ExpiresAt)}
	s.logf("server: %s issued a link for %s", c.Name, info.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, out)
}
