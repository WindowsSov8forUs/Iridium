package server

// The passkeys of a login of this node, one per device (docs/web.md "通行密钥"): listed, bound from
// the login's own page (a login not a guest, or a guest allowed to bind itself), set to a device,
// removed. A person on that login, or one who manages, lists, sets and removes them.

import (
	"errors"
	"net/http"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

func (s *Server) passkeyRoutes(mux *http.ServeMux) {
	const base = "/v1/internal/apps/{app}/logins/{login}/passkeys"
	mux.HandleFunc("GET "+base, s.passkeyLogin(s.listPasskeys))
	mux.HandleFunc("POST "+base+"/link", s.binding(func(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
		link, err := s.web().PasskeyLink(login.ID)
		if err != nil {
			s.gateDone(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		reply(w, http.StatusOK, map[string]string{"url": link})
	}))
	mux.HandleFunc("POST "+base+"/options", s.binding(s.passkeyOptions))
	mux.HandleFunc("POST "+base, s.binding(s.bindPasskey))
	mux.HandleFunc("PUT "+base+"/{passkey}/device", s.passkeyLogin(s.setPasskeyDevice))
	mux.HandleFunc("DELETE "+base+"/{passkey}", s.passkeyLogin(s.removePasskey))
	s.deviceRoutes(mux) // routes_devices.go
}

// selfApp: the app {app} of a person's route (apps/{app}/logins/{login}/…) is this node, whose
// logins are its people; any other is answered as an app not here.
func (s *Server) selfApp(w http.ResponseWriter, r *http.Request) bool {
	if a := r.PathValue("app"); a != s.self {
		refuse(w, http.StatusUnprocessableEntity, "no_such_app", s.appMiss(a).Error())
		return false
	}
	return true
}

var errPasskeys = errors.New("only a person on that login, or one who manages, handles its passkeys and devices")

// passkeyLogin lets through a person (never an agent) on the login {login} names, or one who
// manages, with that login of this node found: h gets it.
func (s *Server) passkeyLogin(h func(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r)
		info, ok := s.webLogin(w, r)
		if !ok {
			return
		}
		if c.byAgent() || !(s.manager(c) || (c.Web() && c.Login == info.ID)) {
			forbid(w, errPasskeys)
			return
		}
		h(w, r, info)
	}
}

// webLogin is the login of this node {login} names; answered if there is none.
func (s *Server) webLogin(w http.ResponseWriter, r *http.Request) (gate.EndpointInfo, bool) {
	if !s.selfApp(w, r) {
		return gate.EndpointInfo{}, false
	}
	info, ok := s.gate().Find(r.PathValue("login"))
	if !ok || info.Kind != gate.KindPanel {
		refuse(w, http.StatusUnprocessableEntity, "no_such_login", "no such person here")
		return info, false
	}
	return info, true
}

func (s *Server) listPasskeys(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	out := api.Passkeys{Passkeys: []api.Passkey{}}
	for _, p := range s.web().Passkeys(login.ID, callerOf(r).web) {
		out.Passkeys = append(out.Passkeys, api.Passkey{ID: p.ID, Name: p.Name, Device: api.Device(p.Device), Auto: p.Auto,
			Current: p.Current, CreatedAt: ms(p.CreatedAt), LastUsedAt: ms(p.LastUsedAt)})
	}
	reply(w, http.StatusOK, out)
}

// passkeyOptions begins binding a passkey on the device asking: navigator.credentials.create's
// options.
func (s *Server) passkeyOptions(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	flow, options, err := s.web().BindPasskeyOptions(login.ID)
	if err != nil {
		s.gateDone(w, err)
		return
	}
	reply(w, http.StatusOK, api.PasskeyCeremony{Flow: flow, Options: options})
}

// bindPasskey ends it: the passkey the browser made is the login's.
func (s *Server) bindPasskey(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	var req api.BindPasskey
	if !readJSON(w, r, &req) {
		return
	}
	switch err := s.web().BindPasskey(login.ID, req.Flow, req.Response, r); {
	case errors.Is(err, webapp.ErrNoFlow):
		refuse(w, http.StatusConflict, "flow_expired", err.Error())
		return
	case errors.Is(err, webapp.ErrTaken):
		refuse(w, http.StatusConflict, "already_registered", err.Error())
		return
	case err != nil:
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.logf("server: a passkey bound to %s", login.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) setPasskeyDevice(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	var req api.PasskeyDevice
	if !readJSON(w, r, &req) {
		return
	}
	if req.Device != "" && !req.Device.Valid() {
		fail(w, http.StatusBadRequest, `device is "computer", "laptop", "phone", "none" or "" (by the browser)`)
		return
	}
	if !s.passkeyDone(w, s.web().SetPasskeyDevice(login.ID, r.PathValue("passkey"), string(req.Device))) {
		return
	}
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) removePasskey(w http.ResponseWriter, r *http.Request, login gate.EndpointInfo) {
	if !s.passkeyDone(w, s.web().RemovePasskey(login.ID, r.PathValue("passkey"))) {
		return
	}
	s.logf("server: a passkey of %s removed", login.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]any{"ok": true})
}

// passkeyDone answers err of a change to a passkey, if there is one: false then.
func (s *Server) passkeyDone(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, webapp.ErrNoPasskey):
		refuse(w, http.StatusUnprocessableEntity, "no_such_passkey", err.Error())
	case errors.Is(err, webapp.ErrBadDevice):
		fail(w, http.StatusBadRequest, err.Error())
	default:
		s.error(w, err)
	}
	return false
}
