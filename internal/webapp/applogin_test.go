package webapp

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/gate"
)

type appStartReply struct {
	ID, Code, URL string
}

type appPollReply struct {
	Status, Ticket, Name string
}

// startApp is the app's first step: no cookie, no Origin (not a page); from the browser's network.
func (h *harness) startApp(name, secret string) appStartReply {
	return h.startAppAt("", name, secret, 0)
}

// startAppAt is startApp from remote ("": the browser's network), the app listening at port.
func (h *harness) startAppAt(remote, name, secret string, port int) appStartReply {
	h.t.Helper()
	v := sha256.Sum256([]byte(secret))
	w := h.do(req{method: "POST", path: "/_ir/api/app/start", noCookie: true, header: map[string]string{"Origin": "", "Sec-Fetch-Site": ""}, remote: remote,
		body: appStartRequest{Name: name, Port: port, Verifier: base64.RawURLEncoding.EncodeToString(v[:])}})
	wantStatus(h.t, w, http.StatusOK)
	return decode[appStartReply](h.t, w)
}

func (h *harness) pollApp(id, secret string) (appPollReply, int) {
	h.t.Helper()
	return h.pollAppWith(id, secret, "")
}

// typeCode types code on the logged-in device the harness is: its request's id.
func (h *harness) typeCode(code string) string {
	h.t.Helper()
	w := h.do(req{method: "POST", path: "/_ir/api/app/code", body: map[string]string{"code": code}})
	wantStatus(h.t, w, http.StatusOK)
	return decode[map[string]string](h.t, w)["id"]
}

// pollAppWith is pollApp with the code a browser brought the app.
func (h *harness) pollAppWith(id, secret, code string) (appPollReply, int) {
	h.t.Helper()
	w := h.do(req{method: "POST", path: "/_ir/api/app/poll", noCookie: true, header: map[string]string{"Origin": "", "Sec-Fetch-Site": ""},
		body: appPollRequest{ID: id, Secret: secret, Code: code}})
	if w.Code != http.StatusOK {
		return appPollReply{}, w.Code
	}
	return decode[appPollReply](h.t, w), w.Code
}

func TestAppLogin(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}
	wantStatus(t, h.join(a, h.setupToken(), ptr("Kumo")), http.StatusOK)
	me, _ := h.whoami()
	browser := h.cookie

	s := h.startApp("kumo-mac", "the app's secret")
	if !strings.HasPrefix(s.URL, testOrigin+"/_ir/app?id=") || len(s.Code) != 7 {
		t.Fatalf("start: %+v", s)
	}
	h.secrets = append(h.secrets, s.ID)
	if p, _ := h.pollApp(s.ID, "the app's secret"); p.Status != "pending" {
		t.Fatalf("poll before the answer: %+v", p)
	}
	// Who has the id alone (it is in the browser's address bar) gets nothing.
	if _, code := h.pollApp(s.ID, "a guess"); code != http.StatusNotFound {
		t.Fatalf("poll with a wrong secret: %d", code)
	}
	// The page: logged in, from this site.
	h.cookie = ""
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/info", body: appIDRequest{ID: s.ID}}), http.StatusUnauthorized)
	h.cookie = browser
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: s.ID, Allow: true},
		header: map[string]string{"Origin": "https://evil.test", "Sec-Fetch-Site": "cross-site"}}), http.StatusForbidden)
	info := decode[map[string]any](t, h.do(req{method: "POST", path: "/_ir/api/app/info", body: appIDRequest{ID: s.ID}}))
	if info["name"] != "kumo-mac" || info["code"] != nil || info["old"] != false {
		t.Fatalf("info: %v", info)
	}
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: s.ID, Allow: true}}), http.StatusOK)
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: s.ID, Allow: false}}), http.StatusConflict)

	p, _ := h.pollApp(s.ID, "the app's secret")
	if p.Status != "allowed" || p.Ticket == "" || p.Name != "Kumo" {
		t.Fatalf("poll after allowing: %+v", p)
	}
	h.secrets = append(h.secrets, p.Ticket)
	if _, code := h.pollApp(s.ID, "the app's secret"); code != http.StatusNotFound {
		t.Fatalf("a second ticket: %d", code)
	}

	// The app's web view: no cookie of its own yet; its page (served at /_ir/app/finish) makes
	// its key and posts the ticket: the same login.
	h.cookie = ""
	wantStatus(t, h.do(req{path: "/_ir/app/finish?ticket=" + p.Ticket}), http.StatusOK)
	app := newDevice(t)
	w := h.do(req{method: "POST", path: "/_ir/api/app/finish", body: appFinishRequest{Ticket: p.Ticket, Key: app.pub}})
	wantStatus(t, w, http.StatusOK)
	app.id = decode[map[string]any](t, w)["device"].(string)
	if h.cookie == "" || h.cookie == browser {
		t.Fatalf("finish: cookie set %v", h.cookie != "")
	}
	if c := w.Result().Cookies()[0]; c.MaxAge != int(CookieTTL/time.Second) || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("the app's cookie lasts %ds, SameSite %v (Lax: sent as the app's own page opens this site)", c.MaxAge, c.SameSite)
	}
	// Days on, its key gets it the next cookie: still in.
	h.clock.Advance(3 * 24 * time.Hour)
	if _, code := h.whoami(); code != http.StatusUnauthorized {
		t.Fatalf("the app's cookie after days: %d", code)
	}
	wantStatus(t, h.renew(app), http.StatusOK)
	if got, code := h.whoami(); code != http.StatusOK || got.Login != me.Login {
		t.Fatalf("the app is %+v (%d), want %s", got, code, me.Login)
	}
	if d := h.w.Devices(me.Login, ""); len(d) != 2 || !slices.ContainsFunc(d, func(x DeviceInfo) bool { return x.Via == ViaDevice && x.App && x.Platform == "kumo-mac" }) {
		t.Fatalf("devices: %+v", d)
	}
	// Once only.
	appCookie := h.cookie
	h.cookie = ""
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/finish", body: appFinishRequest{Ticket: p.Ticket, Key: newDevice(t).pub}}), http.StatusForbidden)
	if h.cookie != "" {
		t.Fatal("a ticket used twice")
	}
	h.cookie = appCookie
	h.noSecretsLogged()
}

// 添加设备: a browser's login page asks; a device logged in otherwise allows it; one that came in
// so allows no other.
func TestAddDevice(t *testing.T) {
	h := newHarness(t, testOrigin)
	h.ua = uaWindows
	wantStatus(t, h.join(nil, h.setupToken(), ptr("Kumo")), http.StatusOK)
	issued := h.cookie
	me, _ := h.whoami()

	// The new browser (a phone): no cookie, its page asks with its secret.
	h.cookie, h.ua = "", uaIPhone
	v := sha256.Sum256([]byte("page secret"))
	w := h.do(req{method: "POST", path: "/_ir/api/app/start", body: appStartRequest{Device: true, Verifier: base64.RawURLEncoding.EncodeToString(v[:])}})
	wantStatus(t, w, http.StatusOK)
	st := decode[map[string]any](t, w)
	id := st["id"].(string)
	if _, qr := st["qr"]; qr || len(st["code"].(string)) != 7 {
		t.Fatalf("start: %v", st)
	}
	h.secrets = append(h.secrets, id)

	// The logged-in browser types the code it shows (as typed: lower case, a space for the dash),
	// and has its id; a code that names none is a failure.
	h.cookie, h.ua = issued, uaWindows
	// Who was handed its id alone cannot allow it: its code was not typed here.
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/info", body: appIDRequest{ID: id}}), http.StatusNotFound)
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: id, Allow: true}}), http.StatusNotFound)
	typed := strings.ToLower(strings.Replace(st["code"].(string), "-", " ", 1))
	if got := decode[map[string]string](t, h.do(req{method: "POST", path: "/_ir/api/app/code", body: map[string]string{"code": typed}})); got["id"] != id {
		t.Fatalf("by its code: %v", got)
	}
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/code", body: map[string]string{"code": "000-000"}}), http.StatusNotFound)
	// Not logged in, nothing.
	h.cookie = ""
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/code", body: map[string]string{"code": typed}}), http.StatusUnauthorized)
	h.cookie = issued
	info := decode[map[string]any](t, h.do(req{method: "POST", path: "/_ir/api/app/info", body: appIDRequest{ID: id}}))
	if info["platform"] != "iPhone · Safari" || info["app"] != false || info["code"] != nil {
		t.Fatalf("info: %v", info)
	}
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: id, Allow: true}}), http.StatusOK)

	h.cookie, h.ua = "", uaIPhone
	p, _ := h.pollApp(id, "page secret")
	if p.Status != "allowed" {
		t.Fatalf("poll: %+v", p)
	}
	phone := newDevice(t)
	w = h.do(req{method: "POST", path: "/_ir/api/app/finish", body: appFinishRequest{Ticket: p.Ticket, Key: phone.pub}})
	wantStatus(t, w, http.StatusOK)
	added := h.cookie
	if got, _ := h.whoami(); got.Login != me.Login {
		t.Fatalf("the phone is %+v", got)
	}
	d := h.w.Devices(me.Login, h.sessionID(added))
	if len(d) != 2 || !slices.ContainsFunc(d, func(x DeviceInfo) bool {
		return x.Current && x.Via == ViaDevice && x.Platform == "iPhone · Safari" && x.Device == DevicePhone && x.Bound
	}) {
		t.Fatalf("devices: %+v", d)
	}

	// The phone, come in so, allows no other device.
	h.cookie, h.ua = "", uaWindows
	w = h.do(req{method: "POST", path: "/_ir/api/app/start", body: appStartRequest{Device: true, Verifier: base64.RawURLEncoding.EncodeToString(v[:])}})
	asked := decode[appStartReply](t, w)
	other := asked.ID
	h.cookie = added
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/info", body: appIDRequest{ID: other}}), http.StatusForbidden)
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: other, Allow: true}}), http.StatusForbidden)
	if p, _ := h.pollApp(other, "page secret"); p.Status != "pending" {
		t.Fatalf("allowed by an added device: %+v", p)
	}
	// The one issued may.
	h.cookie = issued
	h.typeCode(asked.Code)
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: other, Allow: true}}), http.StatusOK)

	// One client holds a few at once at most: asking past that drops its oldest, never refused
	// (a login page shown again and again; kumo, 2026-12-02), and never counted a failure.
	h.cookie = ""
	var first string
	for i := 0; i < 4*maxAppPerKey; i++ {
		w := h.do(req{method: "POST", path: "/_ir/api/app/start", body: appStartRequest{Device: true, Verifier: base64.RawURLEncoding.EncodeToString(v[:])}})
		wantStatus(t, w, http.StatusOK)
		if i == 0 {
			first = decode[map[string]any](t, w)["id"].(string)
		}
		h.clock.Advance(time.Second)
	}
	if _, code := h.pollApp(first, "page secret"); code != http.StatusNotFound {
		t.Fatalf("the oldest kept: %d", code)
	}
	h.w.apps.mu.Lock()
	n := 0
	for _, x := range h.w.apps.m {
		if !x.answered && !x.app {
			n++
		}
	}
	h.w.apps.mu.Unlock()
	if n > maxAppPerKey {
		t.Fatalf("%d pending", n)
	}
	h.noSecretsLogged()
}

func TestAppLoginDeniedAndExpired(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}
	wantStatus(t, h.join(a, h.setupToken(), ptr("Kumo")), http.StatusOK)

	s := h.startApp("other", "s1")
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: s.ID, Allow: false}}), http.StatusOK)
	if p, _ := h.pollApp(s.ID, "s1"); p.Status != "denied" || p.Ticket != "" {
		t.Fatalf("denied: %+v", p)
	}
	if _, code := h.pollApp(s.ID, "s1"); code != http.StatusNotFound {
		t.Fatalf("after denied: %d", code)
	}

	s = h.startApp("late", "s2")
	h.clock.Advance(AppLoginTTL)
	wantStatus(t, h.renew(h.dev), http.StatusOK) // the browser's next cookie
	if _, code := h.pollApp(s.ID, "s2"); code != http.StatusNotFound {
		t.Fatalf("expired: %d", code)
	}
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: s.ID, Allow: true}}), http.StatusNotFound)

	// A ticket not used in time is gone.
	s = h.startApp("slow", "s3")
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: s.ID, Allow: true}}), http.StatusOK)
	p, _ := h.pollApp(s.ID, "s3")
	h.clock.Advance(AppTicketTTL)
	h.cookie = ""
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/finish", body: appFinishRequest{Ticket: p.Ticket}}), http.StatusForbidden)
	if h.cookie != "" {
		t.Fatal("a late ticket logged in")
	}

	// Bad starts.
	for _, body := range []appStartRequest{{Name: "x", Verifier: "short"}, {Name: "", Verifier: base64.RawURLEncoding.EncodeToString(make([]byte, 32))}, {Name: "a\nb", Verifier: base64.RawURLEncoding.EncodeToString(make([]byte, 32))}} {
		wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/start", noCookie: true, body: body}), http.StatusBadRequest)
	}
}

// 命令行: ir at a terminal asks as the desktop app does (cli); allowed, its device's login is
// bound to its key, is let to what the chat uses alone, and allows no device.
func TestCLILogin(t *testing.T) {
	h := newHarness(t, testOrigin)
	h.w.cfg.Chat = func(r *http.Request) bool { return r.URL.Path == "/v1/internal/whoami" }
	wantStatus(t, h.join(nil, h.setupToken(), ptr("Kumo")), http.StatusOK)
	me, _ := h.whoami()
	browser := h.cookie

	ask := func(secret string) appPollReply {
		t.Helper()
		v := sha256.Sum256([]byte(secret))
		w := h.do(req{method: "POST", path: "/_ir/api/app/start", noCookie: true, header: map[string]string{"Origin": "", "Sec-Fetch-Site": ""},
			body: appStartRequest{Name: "box", CLI: true, Verifier: base64.RawURLEncoding.EncodeToString(v[:])}})
		wantStatus(t, w, http.StatusOK)
		s := decode[appStartReply](t, w)
		h.secrets = append(h.secrets, s.ID)
		h.cookie = browser
		if s.URL != testOrigin+"/_ir/app" || h.typeCode(s.Code) != s.ID {
			t.Fatalf("start: %+v", s)
		}
		if info := decode[map[string]any](t, h.do(req{method: "POST", path: "/_ir/api/app/info", body: appIDRequest{ID: s.ID}})); info["cli"] != true || info["app"] != false || info["name"] != "box" {
			t.Fatalf("info: %v", info)
		}
		wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: s.ID, Allow: true}}), http.StatusOK)
		p, _ := h.pollApp(s.ID, secret)
		if p.Status != "allowed" || p.Ticket == "" {
			t.Fatalf("poll: %+v", p)
		}
		h.secrets = append(h.secrets, p.Ticket)
		h.cookie = ""
		return p
	}
	// No key, no login: a terminal's is its key's.
	p := ask("one")
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/finish", body: appFinishRequest{Ticket: p.Ticket}}), http.StatusBadRequest)
	if h.cookie != "" {
		t.Fatal("a terminal's login with no key")
	}
	p = ask("two")
	cli := newDevice(t)
	w := h.do(req{method: "POST", path: "/_ir/api/app/finish", body: appFinishRequest{Ticket: p.Ticket, Key: cli.pub}})
	wantStatus(t, w, http.StatusOK)
	cli.id = decode[map[string]any](t, w)["device"].(string)
	if d := h.w.Devices(me.Login, ""); len(d) != 2 || !slices.ContainsFunc(d, func(x DeviceInfo) bool {
		return x.ID == cli.id && x.Via == ViaCLI && !x.App && x.Platform == "box · ir"
	}) {
		t.Fatalf("devices: %+v", d)
	}
	// What the chat uses, as the login; nothing else.
	if got, code := h.whoami(); code != http.StatusOK || got.Login != me.Login {
		t.Fatalf("the chat's route: %+v (%d)", got, code)
	}
	wantStatus(t, h.do(req{path: "/v1/internal/needs"}), http.StatusForbidden)
	wantStatus(t, h.do(req{method: "POST", path: "/v1/internal/invites", body: map[string]any{}}), http.StatusForbidden)
	// It allows no device.
	v := sha256.Sum256([]byte("three"))
	s := decode[appStartReply](t, h.do(req{method: "POST", path: "/_ir/api/app/start", noCookie: true, header: map[string]string{"Origin": "", "Sec-Fetch-Site": ""},
		body: appStartRequest{Name: "other", CLI: true, Verifier: base64.RawURLEncoding.EncodeToString(v[:])}}))
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: s.ID, Allow: true}}), http.StatusForbidden)
	// Its key gets it the next cookie.
	h.clock.Advance(time.Hour)
	if _, code := h.whoami(); code != http.StatusUnauthorized {
		t.Fatalf("its cookie after an hour: %d", code)
	}
	wantStatus(t, h.renew(cli), http.StatusOK)
	if _, code := h.whoami(); code != http.StatusOK {
		t.Fatalf("after its key's proof: %d", code)
	}
	h.noSecretsLogged()
}

// The desktop app's login allowed in a browser on another network than the app's: the browser is
// sent to the app on its own computer with a code, and only the app that got it is let in. One
// asking as an app from another computer, allowed by mistake, gets nothing.
func TestAppLoginElsewhere(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}
	wantStatus(t, h.join(a, h.setupToken(), ptr("Kumo")), http.StatusOK)
	const elsewhere = "203.0.113.9:5000"
	old := func(id string) any {
		return decode[map[string]any](t, h.do(req{method: "POST", path: "/_ir/api/app/info", body: appIDRequest{ID: id}}))["old"]
	}
	allow := func(id string) *httptest.ResponseRecorder {
		return h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: id, Allow: true}})
	}

	s := h.startAppAt(elsewhere, "kumo-mac", "s1", 40123)
	h.secrets = append(h.secrets, s.ID)
	if old(s.ID) != false {
		t.Fatal("an app that listens said old")
	}
	w := allow(s.ID)
	wantStatus(t, w, http.StatusOK)
	to, _ := decode[map[string]any](t, w)["to"].(string)
	code, ok := strings.CutPrefix(to, "http://127.0.0.1:40123/?code=")
	if !ok || code == "" {
		t.Fatalf("to %q", to)
	}
	h.secrets = append(h.secrets, code)
	for _, c := range []string{"", "a guess"} {
		if p, _ := h.pollAppWith(s.ID, "s1", c); p.Status != "pending" || p.Ticket != "" {
			t.Fatalf("with the code %q: %+v", c, p)
		}
	}
	p, _ := h.pollAppWith(s.ID, "s1", code)
	if p.Status != "allowed" || p.Ticket == "" || p.Name != "Kumo" {
		t.Fatalf("with its code: %+v", p)
	}
	h.secrets = append(h.secrets, p.Ticket)

	// Turned down after: no code helps.
	s = h.startAppAt(elsewhere, "kumo-mac", "s2", 40123)
	to, _ = decode[map[string]any](t, allow(s.ID))["to"].(string)
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: s.ID}}), http.StatusOK)
	_, code, _ = strings.Cut(to, "code=")
	if p, _ := h.pollAppWith(s.ID, "s2", code); p.Status != "denied" {
		t.Fatalf("turned down: %+v", p)
	}

	// An app from before listens nowhere: it is to be updated, never allowed from elsewhere.
	s = h.startAppAt(elsewhere, "kumo-mac", "s3", 0)
	if old(s.ID) != true {
		t.Fatal("an app from before not said old")
	}
	wantStatus(t, allow(s.ID), http.StatusNotFound)
	if p, _ := h.pollApp(s.ID, "s3"); p.Status != "pending" {
		t.Fatalf("an app from before: %+v", p)
	}
	v := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, port := range []int{80, -1, 70000} {
		wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/start", noCookie: true, body: appStartRequest{Name: "x", Port: port, Verifier: v}}), http.StatusBadRequest)
	}
	h.noSecretsLogged()
}

func TestAppStartRequestOrigin(t *testing.T) {
	dir := t.TempDir()
	coreStore, err := gate.OpenJSONStore(filepath.Join(dir, "gate.json"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := OpenJSONStore(filepath.Join(dir, "web.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := gate.New(gate.Config{Self: testSelf, Store: coreStore})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	tok, err := AppToken(g)
	if err != nil {
		t.Fatal(err)
	}
	w, err := New(Config{Public: true, Core: g, Token: tok, Store: store, StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	handler := w.Handler(http.NotFoundHandler(), http.NotFoundHandler())

	sum := sha256.Sum256([]byte("secret"))
	body, _ := json.Marshal(appStartRequest{Name: "pc", Verifier: base64.RawURLEncoding.EncodeToString(sum[:])})
	cases := []struct {
		name   string
		host   string
		header map[string]string
		want   string
	}{
		{"plain http host", "192.168.1.5:7810", nil, "http://192.168.1.5:7810/_ir/app?id="},
		{"http default port stripped", "192.168.1.5:80", nil, "http://192.168.1.5/_ir/app?id="},
		{"https host header", "iridium.taildf15d9.ts.net", map[string]string{"X-Forwarded-Proto": "https"}, "https://iridium.taildf15d9.ts.net/_ir/app?id="},
		{"forwarded host and default https port", "127.0.0.1:7810", map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-Host": "iridium.taildf15d9.ts.net:443, proxy"}, "https://iridium.taildf15d9.ts.net/_ir/app?id="},
		{"invalid forwarded host", "127.0.0.1:7810", map[string]string{"X-Forwarded-Host": "evil.example/path"}, "/_ir/app?id="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/_ir/api/app/start", bytes.NewReader(body))
			r.Host = tc.host
			r.RemoteAddr = "203.0.113.9:50000"
			r.Header.Set("Content-Type", "application/json")
			for k, v := range tc.header {
				r.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			wantStatus(t, rec, http.StatusOK)
			got := decode[appStartReply](t, rec)
			if !strings.HasPrefix(got.URL, tc.want) || got.ID == "" {
				t.Fatalf("url %q, want prefix %q", got.URL, tc.want)
			}
		})
	}

	// A configured public.origin wins over Host and X-Forwarded-Host.
	h := newHarness(t, testOrigin)
	r := httptest.NewRequest(http.MethodPost, "/_ir/api/app/start", bytes.NewReader(body))
	r.Host = "127.0.0.1:7810"
	r.RemoteAddr = "203.0.113.9:50000"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-Host", "other.example")
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, r)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[appStartReply](t, rec); !strings.HasPrefix(got.URL, testOrigin+"/_ir/app?id=") {
		t.Fatalf("configured origin url %q, want prefix %q", got.URL, testOrigin+"/_ir/app?id=")
	}

	// When a passkey is bound to testOrigin (ir.example.com), /_ir/api/session reports
	// passkey=true on ir.example.com (directly or via X-Forwarded-Host) and passkey=false
	// when visited over a Tailscale IP or .ts.net hostname where that RP ID cannot work.
	wantStatus(t, h.join(&authenticator{t: t, origin: testOrigin}, h.setupToken(), ptr("mac")), http.StatusOK)
	h.bindPasskey(&authenticator{t: t, origin: testOrigin})
	checkPasskey := func(host, xfh string, want bool) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/_ir/api/session", nil)
		req.Host = host
		req.RemoteAddr = "100.64.1.9:50000"
		if xfh != "" {
			req.Header.Set("X-Forwarded-Host", xfh)
		}
		rw := httptest.NewRecorder()
		h.h.ServeHTTP(rw, req)
		wantStatus(t, rw, http.StatusOK)
		if got := decode[sessionReply](t, rw); got.Passkey != want {
			t.Fatalf("host=%q xfh=%q: Passkey=%v, want %v", host, xfh, got.Passkey, want)
		}
	}
	checkPasskey("ir.example.com", "", true)
	checkPasskey("127.0.0.1:7810", "ir.example.com", true)
	checkPasskey("100.64.1.2:7810", "", false)
	checkPasskey("iridium.taildf15d9.ts.net", "", false)
}

// The Android app's request is told as a phone's: its browser leads back to the app (gate.js).
func TestAppLoginPhone(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}
	wantStatus(t, h.join(a, h.setupToken(), ptr("Kumo")), http.StatusOK)
	for ua, phone := range map[string]bool{"Iridium (Android)": true, "Go-http-client/2.0": false} {
		v := sha256.Sum256([]byte(ua))
		s := decode[map[string]any](t, h.do(req{method: "POST", path: "/_ir/api/app/start", noCookie: true, header: map[string]string{"Origin": "", "Sec-Fetch-Site": "", "User-Agent": ua},
			body: appStartRequest{Name: "V2545A", Verifier: base64.RawURLEncoding.EncodeToString(v[:])}}))
		id := s["id"].(string)
		h.secrets = append(h.secrets, id)
		i := decode[map[string]any](t, h.do(req{method: "POST", path: "/_ir/api/app/info", body: appIDRequest{ID: id}}))
		if i["phone"] != phone || i["app"] != true {
			t.Errorf("%s: info %v", ua, i)
		}
	}
}
