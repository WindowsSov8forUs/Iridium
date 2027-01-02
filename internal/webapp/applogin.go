package webapp

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
)

// 添加设备 (docs/web.md "添加设备"): a device not logged in is let in by a logged-in device of a
// login, which sees what asks (its browser, rough place, a short code) and allows it. The desktop
// app logs in so too (docs/app.md "登录"): its web view has no passkey, and the system's browser,
// where the person is logged in, allows it. No QR code (kumo, 2026-12-02): a browser's request is
// found by its code, typed on the logged-in device (POST /_ir/api/app/code {code} → {id}).
// It is allowed there by one key, never by who was handed a link alone (kumo, 2027-01-02: no
// numbers to match):
//
//   - a browser's or a terminal's (ir login): in the session its code was typed in;
//
//   - the desktop app's (the app at hand opened the page): in a browser on the app's network (its
//     client key, gate.ClientKey) at once; in one elsewhere (a proxy, a phone's browser on another
//     line) by a code the browser takes to the app itself, at 127.0.0.1 on that computer (RFC
//     8252): one asking as an app from another computer never gets it.
//
//     1. The new device asks: POST /_ir/api/app/start {name, verifier, port} (the desktop app, its
//     computer's name, the port it listens at on 127.0.0.1) or {device: true, verifier} (a
//     browser's login page) → {id, code, url}; verifier is the SHA-256 (base64url) of a secret
//     only the asking page or app holds.
//     2. A logged-in device opens /_ir/app and its code is typed there, or the app opens url
//     (/_ir/app?id=…) in the system's browser; there the person sees what asks (info) and allows
//     it or turns it down (answer {id, allow}): POST /_ir/api/app/info, /_ir/api/app/answer, with
//     the cookie. answer's {to} is where the browser takes the app its code. A device that came in
//     so itself does not allow another (ViaDevice).
//     3. The new device polls POST /_ir/api/app/poll {id, secret} (code: the one brought to the app):
//     once allowed it gets a ticket, once.
//     4. It posts POST /_ir/api/app/finish {ticket, key} (the desktop app's web view from the page at
//     GET /_ir/app/finish?ticket=…): a device's login of the login that allowed it, its key bound,
//     its cookie set.
//
// Who knows the id alone (it is in the address bar) gets nothing: the ticket needs the secret,
// and the finish needs the ticket. One allowed request admits one device. A request is pending
// AppLoginTTL at most, a ticket AppTicketTTL; both are in memory only.
const (
	AppLoginTTL  = 10 * time.Minute
	AppTicketTTL = 2 * time.Minute
	maxAppLogins = 200
	maxAppPerKey = 5 // pending at once from one client
)

type appLogin struct {
	name     string // the computer's, as the desktop app says; "" a browser's
	app      bool   // the desktop app's
	cli      bool   // ir at a terminal's (ir login)
	platform string // the asking browser ("Mac · Chrome"), as it said
	place    string // its country (placeOf)
	device   string // what its browser said it is (deviceOfBrowser)
	client   string // its client key (gate.ClientKey)
	verifier []byte // SHA-256 of the asker's secret
	code     string // shown on the new device, typed on the logged-in one (a browser's)
	typed    string // the session its code was typed in, which may answer it (not the app's)
	port     int    // where the app listens on its own computer (0: an app from before)
	expires  time.Time

	answered bool
	allowed  bool
	login    string // the login that allowed it
	brought  string // HashSecret of the code the browser is to take to the app; login then allows it
	ticket   string // HashSecret of the ticket, once handed out

	// Of an application allowed (ask.go): how its device is said to have come in, and what its
	// finish ends.
	via  string
	done func()
}

type appLogins struct {
	mu sync.Mutex
	m  map[string]*appLogin // by id
}

func (a *appLogins) pruneLocked(now time.Time) {
	for id, l := range a.m {
		if !now.Before(l.expires) {
			delete(a.m, id)
		}
	}
}

// codeAlphabet: no 0/O, 1/I/L.
const codeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

func newCode() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	out := make([]byte, 0, 7)
	for i, c := range b {
		if i == 3 {
			out = append(out, '-')
		}
		out = append(out, codeAlphabet[int(c)%len(codeAlphabet)])
	}
	return string(out)
}

// add is l kept, with an id and a code of its own; false: too many are pending. A client at
// its bound has its oldest asked request dropped for this one, not refused: a login page shown
// again and again (a reload, its key pressed back and forth) asks each time, and was told
// 尝试太多次 (kumo, 2026-12-02). Only one of them is ever shown.
func (a *appLogins) add(l *appLogin, now time.Time) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneLocked(now)
	mine, oldest := 0, ""
	for id, x := range a.m {
		if x.client == l.client && !x.answered {
			mine++
			if oldest == "" || x.expires.Before(a.m[oldest].expires) {
				oldest = id
			}
		}
	}
	if mine >= maxAppPerKey {
		delete(a.m, oldest)
	}
	if len(a.m) >= maxAppLogins {
		return "", false
	}
	// A code typed names one request: none pending has it already.
	for taken := true; taken; {
		l.code, taken = newCode(), false
		for _, x := range a.m {
			taken = taken || x.code == l.code
		}
	}
	id := gate.NewSecret()
	l.expires = now.Add(AppLoginTTL)
	a.m[id] = l
	return id, true
}

type appStartRequest struct {
	Name     string `json:"name"`
	Device   bool   `json:"device"` // a browser's login page, not the desktop app
	Verifier string `json:"verifier"`
	// CLI: ir at a terminal (ir login), not the desktop app: name is its computer's.
	CLI bool `json:"cli,omitempty"`
	// Port: where the desktop app listens on 127.0.0.1 for the code its browser brings.
	Port int `json:"port,omitempty"`
	// Ask: one with no login here applies (ask.go): the desktop app, or a login page (Device), for
	// a login alone.
	Ask *Ask `json:"ask,omitempty"`
}

// apiAppStart: the app's first step; open to anyone (as pairing is), bounded in number.
func (w *Web) apiAppStart(rw http.ResponseWriter, r *http.Request, key string) {
	if w.tries.blocked(key, w.now()) {
		writeJSON(rw, http.StatusTooManyRequests, apiError{"too_many"})
		return
	}
	var req appStartRequest
	if !decodeJSON(rw, r, &req) {
		return
	}
	v, err := base64.RawURLEncoding.DecodeString(req.Verifier)
	name := strings.TrimSpace(req.Name)
	if req.Device {
		name = ""
	}
	control := func(r rune) bool { return r < 0x20 || r == 0x7f }
	if err != nil || len(v) != sha256.Size || (name == "") != req.Device || req.CLI && req.Device || req.Port != 0 && (req.Port < 1024 || req.Port > 65535) || utf8.RuneCountInString(name) > 40 || strings.ContainsFunc(name, control) {
		writeJSON(rw, http.StatusBadRequest, apiError{"bad_request"})
		return
	}
	if req.Ask != nil {
		if w.cfg.Asks == nil || req.CLI || req.Device && req.Ask.Way != AskUse {
			writeJSON(rw, http.StatusBadRequest, apiError{"bad_request"})
			return
		}
		a := *req.Ask
		a.Computer, a.Client, a.Verifier = name, key, v
		if req.Device {
			a.OS, a.Page = "", AskPage{On: true, Browser: platformOf(r.UserAgent()), Place: w.placeOf(r)}
		}
		w.startAsk(rw, a)
		return
	}
	l := &appLogin{name: name, app: !req.Device && !req.CLI, cli: req.CLI, platform: platformOf(r.UserAgent()), place: w.placeOf(r), device: deviceOfBrowser(r),
		client: key, verifier: v, port: req.Port}
	if l.app {
		l.platform, l.device = name, DeviceComputer
		if strings.Contains(r.UserAgent(), "Android") {
			l.device = DevicePhone
		}
	}
	if l.cli {
		l.platform, l.device = name+" · ir", DeviceComputer
	}
	id, ok := w.apps.add(l, w.now())
	if !ok {
		w.failed(rw, key, "device login", http.StatusTooManyRequests, "too_many", errors.New("too many pending"))
		return
	}
	w.log.Info("webapp: device login asked", "name", name, "platform", l.platform, "client", key)
	url := w.requestOrigin(r) + "/_ir/app"
	if l.app {
		url += "?id=" + id
	}
	// join: an issued link the app's own window opens logs it in by this request too (join/enter
	// {app}), no browser (docs/app.md "登录"); an app that does not see it goes by the browser.
	// oneKey: an app from before shows no code to check.
	writeJSON(rw, http.StatusOK, map[string]any{"id": id, "code": l.code, "url": url, "expires": l.expires, "join": l.app, "oneKey": l.app})
}

const localSocketClient = "local-socket"

// StartLocalCLI asks for a local terminal's login over the unix socket on a gated instance:
// its code is typed on a signed-in device at /_ir/app, as ir login <address>'s is.
func (w *Web) StartLocalCLI(name string, verifier []byte) (id, code, appURL string, err error) {
	if len(verifier) != sha256.Size {
		return "", "", "", fault.New(fault.BadRequest, "webapp: invalid verifier")
	}
	l := &appLogin{
		name:     name,
		cli:      true,
		platform: name + " · ir",
		device:   DeviceComputer,
		client:   localSocketClient,
		verifier: slices.Clone(verifier),
	}
	id, ok := w.apps.add(l, w.now())
	if !ok {
		return "", "", "", fault.New(fault.TooMany, "webapp: too many pending device logins")
	}
	w.log.Info("webapp: local terminal login asked", "name", name, "platform", l.platform)
	if w.origin != "" {
		appURL = w.origin + "/_ir/app"
	}
	return id, l.code, appURL, nil
}

// PollLocalCLI checks a local terminal login request started by StartLocalCLI. Once answered and
// allowed, the request is consumed and the approving login's ID is returned.
func (w *Web) PollLocalCLI(id, secret string) (status, login string) {
	sum := sha256.Sum256([]byte(secret))
	now := w.now()
	w.apps.mu.Lock()
	defer w.apps.mu.Unlock()
	w.apps.pruneLocked(now)
	l, ok := w.apps.m[id]
	if !ok || !l.cli || l.client != localSocketClient || subtle.ConstantTimeCompare(sum[:], l.verifier) != 1 {
		return "expired", ""
	}
	if !l.answered {
		return "pending", ""
	}
	delete(w.apps.m, id)
	if !l.allowed {
		return "denied", ""
	}
	return "allowed", l.login
}

// takeAppJoin is the desktop app's request j names, taken (it admits one device), if j's secret is
// the one it was asked with and nobody has answered it; nil otherwise.
func (w *Web) takeAppJoin(j appJoin, now time.Time) *appLogin {
	sum := sha256.Sum256([]byte(j.Secret))
	w.apps.mu.Lock()
	defer w.apps.mu.Unlock()
	w.apps.pruneLocked(now)
	l, ok := w.apps.m[j.ID]
	if !ok || !l.app || l.answered || subtle.ConstantTimeCompare(sum[:], l.verifier) != 1 {
		return nil
	}
	delete(w.apps.m, j.ID)
	return l
}

// mark makes s the desktop app's that asked by l (none: as it is), as app/finish does.
func (l *appLogin) mark(s *Session) {
	if l == nil {
		return
	}
	s.App, s.Platform, s.Device = true, l.platform, l.device
}

type appPollRequest struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
	Code   string `json:"code,omitempty"` // the one the browser brought to the app
	Name   string `json:"name,omitempty"` // an application's: the computer, as its device is called
}

// apiAppPoll: the app waiting; only it has the secret.
func (w *Web) apiAppPoll(rw http.ResponseWriter, r *http.Request, key string) {
	var req appPollRequest
	if !decodeJSON(rw, r, &req) {
		return
	}
	sum := sha256.Sum256([]byte(req.Secret))
	now := w.now()
	if w.pollAsk(rw, r, req, now) {
		return
	}
	w.apps.mu.Lock()
	defer w.apps.mu.Unlock()
	w.apps.pruneLocked(now)
	l, ok := w.apps.m[req.ID]
	if !ok || subtle.ConstantTimeCompare(sum[:], l.verifier) != 1 {
		writeJSON(rw, http.StatusNotFound, apiError{"expired"})
		return
	}
	if !l.answered && l.brought != "" && subtle.ConstantTimeCompare([]byte(gate.HashSecret(req.Code)), []byte(l.brought)) == 1 {
		l.answered, l.allowed = true, true
		w.log.Info("webapp: device login answered", "endpoint", l.login, "allowed", true, "computer", l.name, "brought", true, "client", key)
	}
	switch {
	case !l.answered:
		writeJSON(rw, http.StatusOK, map[string]string{"status": "pending"})
	case !l.allowed:
		delete(w.apps.m, req.ID)
		writeJSON(rw, http.StatusOK, map[string]string{"status": "denied"})
	case l.ticket != "":
		writeJSON(rw, http.StatusNotFound, apiError{"expired"}) // handed out already
	default:
		t := gate.NewSecret()
		l.ticket = gate.HashSecret(t)
		l.expires = now.Add(AppTicketTTL)
		name := ""
		if info, ok := w.core.Endpoint(l.login); ok {
			name = info.Name
		}
		writeJSON(rw, http.StatusOK, map[string]string{"status": "allowed", "ticket": t, "name": name})
	}
}

type appFinishRequest struct {
	Ticket string `json:"ticket"`
	Key    string `json:"key,omitempty"` // the device's key (joinRequest.Key)
}

// apiAppFinish: the new device, with its ticket, logged in as the login that allowed it (via
// ViaDevice), its key bound.
func (w *Web) apiAppFinish(rw http.ResponseWriter, r *http.Request, key string) {
	var req appFinishRequest
	if !decodeJSON(rw, r, &req) {
		return
	}
	pub, err := parseDeviceKey(req.Key)
	if err != nil {
		writeJSON(rw, http.StatusBadRequest, apiError{"bad_key"})
		return
	}
	now := w.now()
	var found *appLogin
	if gate.WellFormedSecret(req.Ticket) {
		h := gate.HashSecret(req.Ticket)
		w.apps.mu.Lock()
		w.apps.pruneLocked(now)
		for id, l := range w.apps.m {
			if l.ticket != "" && subtle.ConstantTimeCompare([]byte(l.ticket), []byte(h)) == 1 {
				found = l
				delete(w.apps.m, id)
				break
			}
		}
		w.apps.mu.Unlock()
	}
	if found == nil {
		w.failed(rw, key, "device login", http.StatusForbidden, "expired", errors.New("no such ticket"))
		return
	}
	w.mu.Lock()
	info, live := w.core.Endpoint(found.login)
	if !live || info.Kind != gate.KindPanel {
		w.mu.Unlock()
		writeJSON(rw, http.StatusForbidden, apiError{"expired"})
		return
	}
	via := ViaDevice
	if found.via != "" {
		via = found.via
	}
	if found.cli {
		if len(pub) == 0 {
			w.mu.Unlock()
			writeJSON(rw, http.StatusBadRequest, apiError{"bad_key"}) // a terminal's login is its key's
			return
		}
		via = ViaCLI
	}
	token, s := w.newSessionLocked(found.login, via, nil, pub, r, now)
	s.App, s.Platform, s.Place, s.Device = found.app, found.platform, found.place, found.device
	err = w.commitLocked(Change{Sessions: []Session{s}})
	w.mu.Unlock()
	if err != nil {
		writeJSON(rw, http.StatusInternalServerError, apiError{"internal"})
		return
	}
	w.core.Seen(found.login)
	if found.done != nil {
		found.done()
	}
	w.log.Info("webapp: device added", "endpoint", found.login, "name", info.Name, "device", s.ID, "app", found.app, "bound", len(pub) > 0, "client", key)
	if w.cfg.OnPasskey != nil {
		w.cfg.OnPasskey(found.login)
	}
	w.setCookie(rw, r, token, s, now)
	writeJSON(rw, http.StatusOK, map[string]any{"ok": true, "name": info.Name, "device": s.ID})
}

// approves: s may allow another device: not one that came in by another's allowing (添加设备),
// nor the desktop app's from before (it came so), nor a local login (this machine's alone).
func (s Session) approves() bool {
	return s.Via != ViaDevice && s.Via != ViaCLI && s.Via != ViaLocal && !(s.Via == "" && s.App)
}

type appIDRequest struct {
	ID    string `json:"id"`
	Allow bool   `json:"allow"`
}

// appAsked is the pending request a logged-in browser names, and the answer it sends; when it
// is not (not logged in, no such request) it has answered.
func (w *Web) appAsked(rw http.ResponseWriter, r *http.Request) (sess Session, l *appLogin, req appIDRequest, ok bool) {
	sess, ok = w.identify(r, w.now())
	if !ok {
		writeJSON(rw, http.StatusUnauthorized, apiError{"unauthenticated"})
		return
	}
	if !sess.approves() {
		ok = false
		writeJSON(rw, http.StatusForbidden, apiError{"added_device"})
		return
	}
	if ok = decodeJSON(rw, r, &req); !ok {
		return
	}
	w.apps.mu.Lock()
	w.apps.pruneLocked(w.now())
	// Not the app's: of the session its code was typed in alone; to any other it is not there.
	l, ok = w.apps.m[req.ID]
	ok = ok && (l.app || l.typed == sess.ID)
	w.apps.mu.Unlock()
	if !ok {
		writeJSON(rw, http.StatusNotFound, apiError{"expired"})
	}
	return sess, l, req, ok
}

// codeKey is a short code as typed: its letters and digits alone, upper case ("3y4 tnp" is 3Y4-TNP).
func codeKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// apiAppCode: a logged-in device types the code a new device shows (添加设备 has no QR code; kumo,
// 2026-12-02: a computer's browser cannot scan one) and gets its request's id, for /_ir/app?id=….
// A code that names none is a failure, counted as a wrong passkey is (limiter.go): ~7·10⁸ codes,
// each 10 minutes, 20 tries a client.
func (w *Web) apiAppCode(rw http.ResponseWriter, r *http.Request, key string) {
	sess, ok := w.identify(r, w.now())
	if !ok {
		writeJSON(rw, http.StatusUnauthorized, apiError{"unauthenticated"})
		return
	}
	if !sess.approves() {
		writeJSON(rw, http.StatusForbidden, apiError{"added_device"})
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(rw, r, &req) {
		return
	}
	want := codeKey(req.Code)
	w.apps.mu.Lock()
	w.apps.pruneLocked(w.now())
	id := ""
	for k, l := range w.apps.m {
		if !l.app && !l.answered && want != "" && codeKey(l.code) == want {
			id, l.typed = k, sess.ID
			break
		}
	}
	w.apps.mu.Unlock()
	if id == "" {
		w.failed(rw, key, "device code", http.StatusNotFound, "no_such_code", nil)
		return
	}
	writeJSON(rw, http.StatusOK, map[string]string{"id": id})
}

// direct: an answer from client (gate.ClientKey) to l is the whole of it: all but the desktop app's
// from another network, whose yes the browser takes to the app itself.
func (l *appLogin) direct(client string) bool { return !l.app || client == l.client }

// apiAppInfo: what the browser shows before the person answers. old: an app from before, which no
// browser elsewhere can take its code to: it is to be updated.
func (w *Web) apiAppInfo(rw http.ResponseWriter, r *http.Request, key string) {
	_, l, _, ok := w.appAsked(rw, r)
	if !ok {
		return
	}
	w.apps.mu.Lock()
	reply := map[string]any{"name": l.name, "app": l.app, "cli": l.cli, "platform": l.platform, "place": l.place, "answered": l.answered,
		"phone": l.app && l.device == DevicePhone, "old": !l.direct(key) && l.port == 0}
	w.apps.mu.Unlock()
	writeJSON(rw, http.StatusOK, reply)
}

// apiAppAnswer: the person allows what asks (as their login) or turns it down, once. {to}: the
// app's from another network is allowed once the browser has gone there, on the app's own computer.
func (w *Web) apiAppAnswer(rw http.ResponseWriter, r *http.Request, key string) {
	sess, l, req, ok := w.appAsked(rw, r)
	if !ok {
		return
	}
	w.apps.mu.Lock()
	if l.answered {
		w.apps.mu.Unlock()
		writeJSON(rw, http.StatusConflict, apiError{"answered"})
		return
	}
	if req.Allow && !l.direct(key) {
		if l.port == 0 {
			w.apps.mu.Unlock()
			writeJSON(rw, http.StatusNotFound, apiError{"expired"})
			return
		}
		code := gate.NewSecret()
		l.login, l.brought = sess.Login, gate.HashSecret(code)
		to := fmt.Sprintf("http://127.0.0.1:%d/?code=%s", l.port, code)
		w.apps.mu.Unlock()
		w.log.Info("webapp: device login handed to the app", "endpoint", sess.Login, "by", sess.ID, "computer", l.name, "client", key)
		writeJSON(rw, http.StatusOK, map[string]any{"ok": true, "to": to})
		return
	}
	l.answered, l.allowed, l.login = true, req.Allow, sess.Login
	w.apps.mu.Unlock()
	w.log.Info("webapp: device login answered", "endpoint", sess.Login, "by", sess.ID, "allowed", req.Allow, "computer", l.name, "client", key)
	writeJSON(rw, http.StatusOK, map[string]any{"ok": true})
}
