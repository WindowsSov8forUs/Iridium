package webapp

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/gate"
)

// 添加设备 (docs/web.md "添加设备"): a device not logged in is let in by a logged-in device of a
// login, which sees what asks (its browser, rough place, a short code) and allows it. The desktop
// app logs in so too (docs/app.md "登录"): its web view has no passkey, and the system's browser,
// where the person is logged in, allows it. No QR code (kumo, 2026-12-02): a browser's request is
// found by its code, typed on the logged-in device (POST /_ir/api/app/code {code} → {id}).
//
//  1. The new device asks: POST /_ir/api/app/start {name, verifier} (the desktop app, its
//     computer's name) or {device: true, verifier} (a browser's login page) → {id, code, url};
//     verifier is the SHA-256 (base64url) of a secret only the asking page or app holds.
//  2. url (/_ir/app?id=…) is opened on a logged-in device (its code typed at /_ir/app, or the app
//     opening the system's browser); there the person sees what asks and its code (shown on the new
//     device too), and allows or turns it down: POST /_ir/api/app/info, /_ir/api/app/answer, with
//     the cookie. A device that came in so itself does not allow another (ViaDevice).
//  3. The new device polls POST /_ir/api/app/poll {id, secret}: once allowed it gets a ticket, once.
//  4. It posts POST /_ir/api/app/finish {ticket, key} (the desktop app's web view from the page at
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
	machine  string // the desktop app's computer (machineid.Hash, as its executor's hello says it)
	platform string // the asking browser ("Mac · Chrome"), as it said
	place    string // its country (placeOf)
	device   string // what its browser said it is (deviceOfBrowser)
	client   string // its client key (gate.ClientKey)
	verifier []byte // SHA-256 of the asker's secret
	code     string // shown on both sides
	expires  time.Time

	answered bool
	allowed  bool
	login    string // the login that allowed it
	ticket   string // HashSecret of the ticket, once handed out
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

type appStartRequest struct {
	Name     string `json:"name"`
	Device   bool   `json:"device"` // a browser's login page, not the desktop app
	Verifier string `json:"verifier"`
	// Machine: the desktop app's computer, as its executor's hello says it: the computer it joins
	// as is the allowing login's (Session.Machine). Not read for a browser's.
	Machine string `json:"machine,omitempty"`
	// CLI: ir at a terminal (ir login), not the desktop app: name is its computer's.
	CLI bool `json:"cli,omitempty"`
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
	name, machine := strings.TrimSpace(req.Name), strings.TrimSpace(req.Machine)
	if req.Device {
		name, machine = "", ""
	}
	if req.CLI {
		machine = "" // a terminal's login is not the app's: the computer there is not owned by it
	}
	control := func(r rune) bool { return r < 0x20 || r == 0x7f }
	if err != nil || len(v) != sha256.Size || (name == "") != req.Device || req.CLI && req.Device || utf8.RuneCountInString(name) > 40 || strings.ContainsFunc(name, control) ||
		len(machine) > 128 || strings.ContainsFunc(machine, control) {
		writeJSON(rw, http.StatusBadRequest, apiError{"bad_request"})
		return
	}
	now := w.now()
	w.apps.mu.Lock()
	w.apps.pruneLocked(now)
	// A client at its bound has its oldest asked request dropped for this one, not refused: a login
	// page shown again and again (a reload, its key pressed back and forth) asks each time, and
	// was told 尝试太多次 (kumo, 2026-12-02). Only one of them is ever shown.
	mine, oldest := 0, ""
	for id, x := range w.apps.m {
		if x.client == key && !x.answered {
			mine++
			if oldest == "" || x.expires.Before(w.apps.m[oldest].expires) {
				oldest = id
			}
		}
	}
	if mine >= maxAppPerKey {
		delete(w.apps.m, oldest)
	}
	if len(w.apps.m) >= maxAppLogins {
		w.apps.mu.Unlock()
		w.failed(rw, key, "device login", http.StatusTooManyRequests, "too_many", errors.New("too many pending"))
		return
	}
	id := gate.NewSecret()
	// A code typed names one request: none pending has it already.
	code := newCode()
	for taken := true; taken; {
		taken = false
		for _, x := range w.apps.m {
			if x.code == code {
				taken, code = true, newCode()
				break
			}
		}
	}
	l := &appLogin{name: name, app: !req.Device && !req.CLI, cli: req.CLI, machine: machine, platform: platformOf(r.UserAgent()), place: w.placeOf(r), device: deviceOfBrowser(r),
		client: key, verifier: v, code: code, expires: now.Add(AppLoginTTL)}
	if l.app {
		l.platform, l.device = name, DeviceComputer
	}
	if l.cli {
		l.platform, l.device = name+" · ir", DeviceComputer
	}
	w.apps.m[id] = l
	w.apps.mu.Unlock()
	w.log.Info("webapp: device login asked", "name", name, "platform", l.platform, "client", key)
	url := w.origin + "/_ir/app?id=" + id
	writeJSON(rw, http.StatusOK, map[string]any{"id": id, "code": l.code, "url": url, "expires": l.expires})
}

type appPollRequest struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

// apiAppPoll: the app waiting; only it has the secret.
func (w *Web) apiAppPoll(rw http.ResponseWriter, r *http.Request, key string) {
	var req appPollRequest
	if !decodeJSON(rw, r, &req) {
		return
	}
	sum := sha256.Sum256([]byte(req.Secret))
	now := w.now()
	w.apps.mu.Lock()
	defer w.apps.mu.Unlock()
	w.apps.pruneLocked(now)
	l, ok := w.apps.m[req.ID]
	if !ok || subtle.ConstantTimeCompare(sum[:], l.verifier) != 1 {
		writeJSON(rw, http.StatusNotFound, apiError{"expired"})
		return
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
	if found.cli {
		if len(pub) == 0 {
			w.mu.Unlock()
			writeJSON(rw, http.StatusBadRequest, apiError{"bad_key"}) // a terminal's login is its key's
			return
		}
		via = ViaCLI
	}
	token, s := w.newSessionLocked(found.login, via, nil, pub, r, now)
	s.App, s.Platform, s.Place, s.Device, s.Machine = found.app, found.platform, found.place, found.device, found.machine
	err = w.commitLocked(Change{Sessions: []Session{s}})
	w.mu.Unlock()
	if err != nil {
		writeJSON(rw, http.StatusInternalServerError, apiError{"internal"})
		return
	}
	w.core.Seen(found.login)
	w.log.Info("webapp: device added", "endpoint", found.login, "name", info.Name, "device", s.ID, "app", found.app, "bound", len(pub) > 0, "client", key)
	if w.cfg.OnPasskey != nil {
		w.cfg.OnPasskey(found.login)
	}
	if found.machine != "" && w.cfg.OnAppDevice != nil {
		w.cfg.OnAppDevice(found.login, found.machine)
	}
	w.setCookie(rw, token, s, now)
	writeJSON(rw, http.StatusOK, map[string]any{"ok": true, "name": info.Name, "device": s.ID})
}

// approves: s may allow another device: not one that came in by another's allowing (添加设备),
// nor the desktop app's from before (it came so).
func (s Session) approves() bool {
	return s.Via != ViaDevice && s.Via != ViaCLI && !(s.Via == "" && s.App)
}

type appIDRequest struct {
	ID    string `json:"id"`
	Allow bool   `json:"allow"`
}

// appAsked is the pending request a logged-in browser names, and the answer it sends; when it
// is not (not logged in, no such request) it has answered.
func (w *Web) appAsked(rw http.ResponseWriter, r *http.Request) (sess Session, l *appLogin, allow, ok bool) {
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
	var req appIDRequest
	if ok = decodeJSON(rw, r, &req); !ok {
		return
	}
	w.apps.mu.Lock()
	w.apps.pruneLocked(w.now())
	l, ok = w.apps.m[req.ID]
	w.apps.mu.Unlock()
	if !ok {
		writeJSON(rw, http.StatusNotFound, apiError{"expired"})
	}
	return sess, l, req.Allow, ok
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
			id = k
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

// apiAppInfo: what the browser shows before the person answers.
func (w *Web) apiAppInfo(rw http.ResponseWriter, r *http.Request) {
	_, l, _, ok := w.appAsked(rw, r)
	if !ok {
		return
	}
	w.apps.mu.Lock()
	reply := map[string]any{"name": l.name, "app": l.app, "cli": l.cli, "platform": l.platform, "place": l.place, "code": l.code, "answered": l.answered}
	w.apps.mu.Unlock()
	writeJSON(rw, http.StatusOK, reply)
}

// apiAppAnswer: the person allows the app (as their login) or turns it down; once.
func (w *Web) apiAppAnswer(rw http.ResponseWriter, r *http.Request, key string) {
	sess, l, allow, ok := w.appAsked(rw, r)
	if !ok {
		return
	}
	w.apps.mu.Lock()
	if l.answered {
		w.apps.mu.Unlock()
		writeJSON(rw, http.StatusConflict, apiError{"answered"})
		return
	}
	l.answered, l.allowed, l.login = true, allow, sess.Login
	w.apps.mu.Unlock()
	w.log.Info("webapp: device login answered", "endpoint", sess.Login, "by", sess.ID, "allowed", allow, "computer", l.name, "client", key)
	writeJSON(rw, http.StatusOK, map[string]bool{"ok": true})
}
