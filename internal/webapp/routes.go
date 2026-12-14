package webapp

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/kumoSleeping/iridium/internal/gate"
)

//go:embed web
var webFS embed.FS

var pages = map[string][2]string{ // path → file, content type
	"/_ir/link.js":  {"web/link.js", "application/javascript"},
	"/_ir/link.css": {"web/link.css", "text/css; charset=utf-8"},
	"/_ir/login":    {"web/gate.html", "text/html; charset=utf-8"},
	"/_ir/app":      {"web/gate.html", "text/html; charset=utf-8"}, // the desktop app's login, allowed here
	"/_ir/bind":     {"web/gate.html", "text/html; charset=utf-8"},
	"/_ir/join":     {"web/gate.html", "text/html; charset=utf-8"},
	"/_ir/gate.js":  {"web/gate.js", "text/javascript; charset=utf-8"},
	"/_ir/gate.css": {"web/gate.css", "text/css; charset=utf-8"},
}

const gateCSP = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; manifest-src 'self'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'; require-trusted-types-for 'script'"

const maxBody = 64 << 10

func (w *Web) gateHeaders(h http.Header) {
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", gateCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	if w.secure {
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
}

// serveGate answers /_ir/* but avatars (the core's). Its pages and ceremonies are open to anyone
// (they make their own checks).
func (w *Web) serveGate(rw http.ResponseWriter, r *http.Request) {
	w.gateHeaders(rw.Header())
	p := r.URL.Path
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch {
	case isUpgrade(r):
		writeJSON(rw, http.StatusNotFound, apiError{"not_found"})
	case (p == "/_ir" || p == "/_ir/") && get:
		http.Redirect(rw, r, "/_ir/login", http.StatusFound)
	case p == "/_ir/health" && get:
		writeJSON(rw, http.StatusOK, map[string]bool{"ok": true})
	case pages[p][0] != "" && get:
		if !w.public && strings.HasPrefix(pages[p][1], "text/html") {
			http.Redirect(rw, r, "/", http.StatusFound) // nothing to log in to
			return
		}
		data, _ := webFS.ReadFile(pages[p][0])
		rw.Header().Set("Content-Type", pages[p][1])
		http.ServeContent(rw, r, "", time.Time{}, bytes.NewReader(data))
	case p == "/_ir/api/session" && get:
		w.apiSession(rw, r)
	case p == "/_ir/app/finish" && get && w.public:
		// The desktop app's web view with its ticket: the page makes the device's key, then
		// POSTs /_ir/api/app/finish.
		data, _ := webFS.ReadFile("web/gate.html")
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(rw, r, "", time.Time{}, bytes.NewReader(data))
	case (p == "/_ir/api/app/start" || p == "/_ir/api/app/poll") && r.Method == http.MethodPost && w.public:
		// The app's own requests, not a page's: no cookie, no Origin; its secret is what counts.
		key := gate.ClientKey(r, w.ipHeader)
		r.Body = http.MaxBytesReader(rw, r.Body, maxBody)
		if p == "/_ir/api/app/start" {
			w.apiAppStart(rw, r, key)
		} else {
			w.apiAppPoll(rw, r, key)
		}
	case strings.HasPrefix(p, "/_ir/api/") && r.Method == http.MethodPost && w.public:
		w.serveAPI(rw, r)
	default:
		writeJSON(rw, http.StatusNotFound, apiError{"not_found"})
	}
}

func (w *Web) serveAPI(rw http.ResponseWriter, r *http.Request) {
	if !w.originOK(r) {
		writeJSON(rw, http.StatusForbidden, apiError{"bad_origin"})
		return
	}
	if r.URL.Path == "/_ir/api/logout" {
		w.apiLogout(rw, r)
		return
	}
	key := gate.ClientKey(r, w.ipHeader)
	// A client that failed too often in a while is turned away from the ways in (limiter.go).
	if w.tries.blocked(key, w.now()) {
		writeJSON(rw, http.StatusTooManyRequests, apiError{"too_many"})
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, maxBody)
	switch r.URL.Path {
	case "/_ir/api/bind/options":
		var req struct{ Token string }
		if !decodeJSON(rw, r, &req) {
			return
		}
		link := w.flows.take(req.Token, flowBindLink, w.now())
		if link == nil {
			w.failed(rw, key, "bind", http.StatusForbidden, "flow_expired", ErrNoFlow)
			return
		}
		id, opts, err := w.bindOptions(link.login, flowBrowserBind)
		if err != nil {
			writeJSON(rw, http.StatusConflict, apiError{"bind_unavailable"})
			return
		}
		writeJSON(rw, http.StatusOK, ceremony{Flow: id, Options: opts})
	case "/_ir/api/bind/verify":
		var req verifyRequest
		if !decodeJSON(rw, r, &req) {
			return
		}
		f := w.flows.take(req.Flow, flowBrowserBind, w.now())
		if f == nil {
			w.failed(rw, key, "bind", http.StatusForbidden, "flow_expired", ErrNoFlow)
			return
		}
		if err := w.finishPasskey(f, req.Response, r); err != nil {
			writeJSON(rw, http.StatusBadRequest, apiError{"bind_failed"})
			return
		}
		if w.cfg.OnPasskey != nil {
			w.cfg.OnPasskey(f.login)
		}
		writeJSON(rw, http.StatusOK, map[string]bool{"ok": true})
	case "/_ir/api/join/check":
		w.apiJoinCheck(rw, r, key)
	case "/_ir/api/join/enter":
		w.apiJoinEnter(rw, r, key)
	case "/_ir/api/login/options":
		w.apiLoginOptions(rw, r)
	case "/_ir/api/login/verify":
		w.apiLoginVerify(rw, r, key)
	case "/_ir/api/device/challenge":
		w.apiChallenge(rw, r)
	case "/_ir/api/device/renew":
		w.apiRenew(rw, r, key)
	case "/_ir/api/device/bind":
		w.apiBindKey(rw, r, key)
	case "/_ir/api/app/code":
		w.apiAppCode(rw, r, key)
	case "/_ir/api/app/info":
		w.apiAppInfo(rw, r, key)
	case "/_ir/api/app/answer":
		w.apiAppAnswer(rw, r, key)
	case "/_ir/api/app/finish":
		w.apiAppFinish(rw, r, key)
	default:
		writeJSON(rw, http.StatusNotFound, apiError{"not_found"})
	}
}

func decodeJSON(rw http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeJSON(rw, http.StatusBadRequest, apiError{"bad_request"})
		return false
	}
	return true
}

// setCookie sets s's cookie token: till its end (CookieUntil) for a device with its key; for one
// without, the browser's session's alone. The desktop app's is Lax: its window comes to this site
// from its own page each time it is opened, and a Strict cookie is not sent then (kumo,
// 2026-11-22); unsafe requests are still checked for their origin (originOK).
func (w *Web) setCookie(rw http.ResponseWriter, token string, s Session, now time.Time) {
	c := &http.Cookie{Name: CookieName, Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	if len(s.PubKey) > 0 {
		c.MaxAge = max(1, int(s.CookieUntil.Sub(now)/time.Second))
	}
	if s.App {
		c.SameSite = http.SameSiteLaxMode
		// The app's web view with no key (未绑定): not the browser session's, which ends with the
		// app (each restart, each update, was a login again): the login's life, UnboundTTL.
		if len(s.PubKey) == 0 {
			c.MaxAge = max(1, int(s.ExpiresAt.Sub(now)/time.Second))
		}
	}
	http.SetCookie(rw, c)
}

func clearedCookie() *http.Cookie {
	return &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
}

// failed counts a failure against the client (limiter.go) and answers.
func (w *Web) failed(rw http.ResponseWriter, key, what string, status int, code string, err error) {
	w.tries.fail(key, w.now())
	args := []any{"client", key}
	var pe *protocol.Error
	if errors.As(err, &pe) {
		args = append(args, "reason", pe.Details) // never DevInfo, which echoes request data
	} else if err != nil {
		args = append(args, "reason", err.Error())
	}
	w.log.Info("webapp: "+what+" failed", args...)
	writeJSON(rw, status, apiError{code})
}

type sessionReply struct {
	Authenticated bool   `json:"authenticated"`
	Name          string `json:"name,omitempty"`
	Local         bool   `json:"local,omitempty"`   // local-only mode: no login
	Setup         bool   `json:"setup,omitempty"`   // no login reached from a browser yet (needsSetupLocked)
	Passkey       bool   `json:"passkey,omitempty"` // some login has a passkey: the button is there
	// Device: this device's login, logged in: its ID, whether it has a key of its own (bound),
	// whether it is from before device keys (legacy: the page binds one now), its cookie's end
	// (ms), when the page gets the next ahead of.
	Device *deviceReply `json:"device,omitempty"`
}

type deviceReply struct {
	ID     string `json:"id"`
	Bound  bool   `json:"bound"`
	Legacy bool   `json:"legacy,omitempty"`
	Until  int64  `json:"until"`
}

func (w *Web) apiSession(rw http.ResponseWriter, r *http.Request) {
	if !w.public {
		writeJSON(rw, http.StatusOK, sessionReply{Authenticated: true, Name: w.core.HostName(), Local: true})
		return
	}
	sess, until, ok := w.identifyCookie(r, w.now())
	reply := sessionReply{Authenticated: ok}
	if ok {
		info, _ := w.core.Endpoint(sess.Login)
		reply.Name = info.Name
		reply.Device = &deviceReply{ID: sess.ID, Bound: len(sess.PubKey) > 0, Legacy: sess.legacy(), Until: until.UnixMilli()}
	}
	w.mu.Lock()
	reply.Passkey = w.hasPasskeyLocked()
	reply.Setup = w.needsSetupLocked()
	w.mu.Unlock()
	writeJSON(rw, http.StatusOK, reply)
}

func (w *Web) apiLogout(rw http.ResponseWriter, r *http.Request) {
	// Logging out ends this device's login: its row goes, and its key with it.
	if s, ok := w.identify(r, w.now()); ok {
		w.mu.Lock()
		w.commitLocked(Change{DeleteSessions: []string{s.ID}})
		w.mu.Unlock()
		w.cancel(func(f *inFlight) bool { return f.session == s.ID })
	}
	http.SetCookie(rw, clearedCookie())
	writeJSON(rw, http.StatusOK, map[string]bool{"ok": true})
}

// inviteLocked finds the live invite for token.
func (w *Web) inviteLocked(token string, now time.Time) (Invite, bool) {
	if !gate.WellFormedSecret(token) {
		return Invite{}, false
	}
	h := gate.HashSecret(token)
	for _, inv := range w.st.invites {
		if gate.SameHash(inv.Hash, h) && (inv.Setup || now.Before(inv.ExpiresAt)) {
			return inv, true
		}
	}
	return Invite{}, false
}

type joinRequest struct {
	Token string  `json:"token"`
	Name  *string `json:"name"`
	// Key: the device's key's public half (devicekey.go); "" none, 未绑定.
	Key string `json:"key,omitempty"`
	// App: the desktop app's own window opened the link (docs/app.md "登录"): the request it
	// asked by (app/start) and its secret. The device is the app's then (its computer's name,
	// its machine), as one app/finish logs in.
	App *appJoin `json:"app,omitempty"`
}

type appJoin struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

type joinReply struct {
	Name      string `json:"name,omitempty"` // the inviter's suggestion; the login's, for Add
	NameError string `json:"nameError,omitempty"`
	// Add: the link was issued for the login Name, no new login: no name to choose.
	Add bool `json:"add,omitempty"`
}

// boundLocked is the login invite inv was issued for, if it is one, and whether that login is
// still there.
func (w *Web) boundLocked(inv Invite) (gate.EndpointInfo, bool) {
	info, ok := w.core.Endpoint(inv.Login)
	return info, ok && info.Kind == gate.KindPanel
}

// apiJoinCheck validates an invite token and, if given, a name (the page checks as you type).
func (w *Web) apiJoinCheck(rw http.ResponseWriter, r *http.Request, key string) {
	var req joinRequest
	if !decodeJSON(rw, r, &req) {
		return
	}
	w.mu.Lock()
	inv, ok := w.inviteLocked(req.Token, w.now())
	var reply joinReply
	if ok && inv.Login != "" {
		var info gate.EndpointInfo
		info, ok = w.boundLocked(inv)
		reply.Name, reply.Add = info.Name, true
	} else if ok {
		reply.Name = inv.Name
		if req.Name != nil {
			_, err := w.checkNameLocked(*req.Name, inv.ID)
			reply.NameError = gate.NameCode(err)
		}
	}
	w.mu.Unlock()
	if !ok {
		w.failed(rw, key, "invite", http.StatusForbidden, "invalid_invite", nil)
		return
	}
	writeJSON(rw, http.StatusOK, reply)
}

type ceremony struct {
	Flow    string `json:"flow"`
	Options any    `json:"options"` // publicKey options for navigator.credentials
}

type verifyRequest struct {
	Flow     string          `json:"flow"`
	Response json.RawMessage `json:"response"`
	Key      string          `json:"key,omitempty"` // the device's key (joinRequest.Key)
}

// apiJoinEnter takes an issued link (签发): the device that opened it is logged in, a new login
// made by its name first unless the link was issued for one. One link, one device.
func (w *Web) apiJoinEnter(rw http.ResponseWriter, r *http.Request, key string) {
	var req joinRequest
	if !decodeJSON(rw, r, &req) {
		return
	}
	pub, err := parseDeviceKey(req.Key)
	if err != nil {
		writeJSON(rw, http.StatusBadRequest, apiError{"bad_key"})
		return
	}
	now := w.now()
	var app *appLogin
	if req.App != nil {
		if app = w.takeAppJoin(*req.App, now); app == nil {
			w.failed(rw, key, "device login", http.StatusForbidden, "app_expired", errors.New("no such request of the app's"))
			return
		}
	}
	w.mu.Lock()
	inv, ok := w.inviteLocked(req.Token, now)
	if !ok {
		w.mu.Unlock()
		w.failed(rw, key, "invite", http.StatusForbidden, "invalid_invite", nil)
		return
	}
	if inv.Login != "" {
		info, ok := w.boundLocked(inv)
		if !ok {
			w.mu.Unlock()
			w.failed(rw, key, "invite", http.StatusForbidden, "invalid_invite", nil)
			return
		}
		token, s := w.newSessionLocked(info.ID, ViaIssue, nil, pub, r, now)
		app.mark(&s)
		err := w.commitLocked(Change{DeleteInvites: []string{inv.ID}, Sessions: []Session{s}})
		w.mu.Unlock()
		if err != nil {
			writeJSON(rw, http.StatusInternalServerError, apiError{"internal"})
			return
		}
		w.core.Seen(info.ID)
		if inv.Setup {
			w.removeSetupFile()
		}
		w.log.Info("webapp: device issued", "endpoint", info.ID, "name", info.Name, "device", s.ID, "bound", len(pub) > 0, "app", s.App, "client", key)
		if w.cfg.OnPasskey != nil {
			w.cfg.OnPasskey(info.ID)
		}
		w.appDevice(info.ID, s)
		w.setCookie(rw, token, s, now)
		writeJSON(rw, http.StatusOK, map[string]any{"ok": true, "name": info.Name, "device": s.ID})
		return
	}
	raw := inv.Name
	if req.Name != nil {
		raw = *req.Name
	}
	name, err := w.checkNameLocked(raw, inv.ID)
	if err != nil {
		w.mu.Unlock()
		writeJSON(rw, http.StatusConflict, joinReply{NameError: gate.NameCode(err)})
		return
	}
	info, err := w.core.CreateWebLogin(name)
	if err != nil {
		w.mu.Unlock()
		if gate.NameCode(err) != "" {
			writeJSON(rw, http.StatusConflict, joinReply{NameError: gate.NameCode(err)})
		} else {
			writeJSON(rw, http.StatusInternalServerError, apiError{"internal"})
		}
		return
	}
	token, s := w.newSessionLocked(info.ID, ViaIssue, nil, pub, r, now)
	app.mark(&s)
	// With a login there, the first-run link has done its part, whichever invite was used.
	del := append(w.setupInvitesLocked(), inv.ID)
	err = w.commitLocked(Change{DeleteInvites: del, Creds: []Cred{{Login: info.ID}}, Sessions: []Session{s}})
	w.mu.Unlock()
	if err != nil {
		w.core.Revoke(info.ID)
		writeJSON(rw, http.StatusInternalServerError, apiError{"internal"})
		return
	}
	w.removeSetupFile()
	w.log.Info("webapp: login joined", "endpoint", info.ID, "name", info.Name, "client", key, "setup", inv.Setup,
		"perms", len(inv.Perms) > 0, "device", s.ID, "bound", len(pub) > 0, "app", s.App)
	if w.cfg.OnJoin != nil {
		w.cfg.OnJoin(Joined{Endpoint: info, Perms: inv.Perms, Setup: inv.Setup})
	}
	w.appDevice(info.ID, s)
	w.setCookie(rw, token, s, now)
	writeJSON(rw, http.StatusOK, map[string]any{"ok": true, "name": info.Name, "device": s.ID})
}

func (w *Web) apiLoginOptions(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	has := w.hasPasskeyLocked()
	w.mu.Unlock()
	if !has {
		writeJSON(rw, http.StatusConflict, apiError{"no_passkey"})
		return
	}
	// Discoverable login: no credential IDs go to anonymous visitors; the browser offers
	// the passkeys it holds for this site.
	assertion, session, err := w.wa.BeginDiscoverableLogin()
	if err != nil {
		w.log.Error("webapp: login options", "err", err)
		writeJSON(rw, http.StatusInternalServerError, apiError{"internal"})
		return
	}
	id := w.flows.put(&flow{kind: flowLogin, session: session}, w.now())
	writeJSON(rw, http.StatusOK, ceremony{Flow: id, Options: assertion.Response})
}

var (
	errUnknownCredential = errors.New("unknown credential")
	errCounter           = errors.New("signature counter did not increase")
)

func (w *Web) apiLoginVerify(rw http.ResponseWriter, r *http.Request, key string) {
	var req verifyRequest
	if !decodeJSON(rw, r, &req) {
		return
	}
	pub, err := parseDeviceKey(req.Key)
	if err != nil {
		writeJSON(rw, http.StatusBadRequest, apiError{"bad_key"})
		return
	}
	now := w.now()
	f := w.flows.take(req.Flow, flowLogin, now)
	if f == nil {
		w.failed(rw, key, "login", http.StatusForbidden, "flow_expired", errors.New("unknown or expired flow"))
		return
	}
	var login string
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, c := range w.st.creds {
			for _, pk := range c.Passkeys {
				if !bytes.Equal(pk.Credential.ID, rawID) || !bytes.Equal(pk.handle(c), userHandle) {
					continue
				}
				info, live := w.core.Endpoint(c.Login)
				if !live || info.Kind != gate.KindPanel {
					continue
				}
				login = c.Login
				// The library checks the handle against the user's: this passkey's.
				return waUser{name: info.Name, cred: Cred{Login: c.Login, UserHandle: userHandle, Passkeys: []Passkey{pk}}}, nil
			}
		}
		return nil, errUnknownCredential
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(req.Response)
	var cred *webauthn.Credential
	if err == nil {
		_, cred, err = w.wa.ValidatePasskeyLogin(handler, *f.session, parsed)
	}
	if err == nil && cred.Authenticator.CloneWarning {
		err = errCounter // a copy of the key is in use somewhere
	}
	if err != nil {
		w.failed(rw, key, "login", http.StatusForbidden, "auth_failed", err)
		return
	}

	w.mu.Lock()
	c, ok := w.st.creds[login]
	info, live := w.core.Endpoint(login)
	i := -1
	if ok && live {
		i = slices.IndexFunc(c.Passkeys, func(pk Passkey) bool { return bytes.Equal(pk.Credential.ID, cred.ID) })
	}
	if i < 0 { // revoked during the ceremony
		w.mu.Unlock()
		writeJSON(rw, http.StatusForbidden, apiError{"auth_failed"})
		return
	}
	c.Passkeys = slices.Clone(c.Passkeys)
	c.Passkeys[i].Credential = *cred
	c.Passkeys[i].LastUsedAt = now
	token, s := w.newSessionLocked(login, ViaPasskey, cred.ID, pub, r, now)
	err = w.commitLocked(Change{Creds: []Cred{c}, Sessions: []Session{s}})
	w.mu.Unlock()
	if err != nil {
		writeJSON(rw, http.StatusInternalServerError, apiError{"internal"})
		return
	}
	w.core.Seen(login)
	w.log.Info("webapp: login logged in", "endpoint", login, "name", info.Name, "client", key, "device", s.ID, "bound", len(pub) > 0)
	if w.cfg.OnPasskey != nil {
		w.cfg.OnPasskey(login)
	}
	w.setCookie(rw, token, s, now)
	writeJSON(rw, http.StatusOK, map[string]any{"ok": true, "name": info.Name, "device": s.ID})
}

// waUser presents a login to the WebAuthn library.
type waUser struct {
	name string
	cred Cred
}

func (u waUser) WebAuthnID() []byte          { return u.cred.UserHandle }
func (u waUser) WebAuthnName() string        { return u.name }
func (u waUser) WebAuthnDisplayName() string { return u.name }
func (u waUser) WebAuthnCredentials() []webauthn.Credential {
	out := make([]webauthn.Credential, len(u.cred.Passkeys))
	for i, pk := range u.cred.Passkeys {
		out[i] = pk.Credential
	}
	return out
}
