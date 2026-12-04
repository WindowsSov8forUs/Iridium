package webapp

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

type appStartReply struct {
	ID, Code, URL string
}

type appPollReply struct {
	Status, Ticket, Name string
}

// startApp is the app's first step: no cookie, no Origin (not a page).
func (h *harness) startApp(name, secret string) appStartReply {
	h.t.Helper()
	v := sha256.Sum256([]byte(secret))
	w := h.do(req{method: "POST", path: "/_ir/api/app/start", noCookie: true, header: map[string]string{"Origin": "", "Sec-Fetch-Site": ""},
		body: appStartRequest{Name: name, Verifier: base64.RawURLEncoding.EncodeToString(v[:])}})
	wantStatus(h.t, w, http.StatusOK)
	return decode[appStartReply](h.t, w)
}

func (h *harness) pollApp(id, secret string) (appPollReply, int) {
	h.t.Helper()
	w := h.do(req{method: "POST", path: "/_ir/api/app/poll", noCookie: true, header: map[string]string{"Origin": "", "Sec-Fetch-Site": ""},
		body: appPollRequest{ID: id, Secret: secret}})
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
	if info["name"] != "kumo-mac" || info["code"] != s.Code {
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
	wantStatus(t, h.renew(app, ""), http.StatusOK)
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
	if info["platform"] != "iPhone · Safari" || info["app"] != false || info["code"] != st["code"] {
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
	other := decode[map[string]any](t, w)["id"].(string)
	h.cookie = added
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/info", body: appIDRequest{ID: other}}), http.StatusForbidden)
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/app/answer", body: appIDRequest{ID: other, Allow: true}}), http.StatusForbidden)
	if p, _ := h.pollApp(other, "page secret"); p.Status != "pending" {
		t.Fatalf("allowed by an added device: %+v", p)
	}
	// The one issued may.
	h.cookie = issued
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
	wantStatus(t, h.renew(h.dev, ""), http.StatusOK) // the browser's next cookie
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
			body: appStartRequest{Name: "box", CLI: true, Machine: "box-hash", Verifier: base64.RawURLEncoding.EncodeToString(v[:])}})
		wantStatus(t, w, http.StatusOK)
		s := decode[appStartReply](t, w)
		h.secrets = append(h.secrets, s.ID)
		h.cookie = browser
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
	if h.w.AppOn("box-hash") != "" {
		t.Fatal("a terminal's login taken for the desktop app's")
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
	wantStatus(t, h.renew(cli, ""), http.StatusOK)
	if _, code := h.whoami(); code != http.StatusOK {
		t.Fatalf("after its key's proof: %d", code)
	}
	h.noSecretsLogged()
}
