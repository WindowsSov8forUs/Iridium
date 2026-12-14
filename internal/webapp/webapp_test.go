package webapp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/gate"
)

const testOrigin = "https://ir.example.com"

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// harness runs the web layer in front of the core, in front of an app that echoes the caller's identity.
type harness struct {
	t         *testing.T
	probe     string // the token of a check under way (Config.Probe)
	g         *gate.Gate
	w         *Web
	h         http.Handler
	clock     *clock
	logs      *bytes.Buffer
	dir       string
	store     *JSONStore
	coreStore *gate.JSONStore
	cookie    string  // the browser's session cookie value
	dev       *device // the browser's key (devices_test.go), as its page keeps it
	ua        string  // the browser's User-Agent, "" none
	secrets   []string
	revoked   []string
	shown     atomic.Int32 // OnTerminals calls
	joined    []Joined
	owned     []string // OnAppDevice's "login machine", as told
}

type appReply struct {
	gate.Identity
	Method string
	Host   bool
	Web    bool
	ID     string
}

// A public address's check (public.Flow): answered whatever the Host while its token is live,
// saying whether the request is seen as from outside (docs/public.md "外网检查").
func TestProbe(t *testing.T) {
	for _, origin := range []string{"", testOrigin} {
		h := newHarness(t, origin)
		h.probe = "tok1"
		ask := func(host, remote, probe string, header map[string]string) (int, health) {
			r := httptest.NewRequest("GET", "/_ir/health?probe="+probe, nil)
			r.Host, r.RemoteAddr = host, remote
			for k, v := range header {
				r.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			h.h.ServeHTTP(w, r)
			var got health
			json.Unmarshal(w.Body.Bytes(), &got)
			return w.Code, got
		}
		cf := map[string]string{"Cf-Connecting-Ip": "203.0.113.1"}
		for _, c := range []struct {
			host, remote, probe string
			header              map[string]string
			code                int
			outside             bool
		}{
			{"ir.new.example", "127.0.0.1:5000", "tok1", cf, 200, true},                             // the tunnel, the public Host
			{"127.0.0.1:7810", "127.0.0.1:5000", "tok1", cf, 200, true},                             // loopback Host, but passed on
			{"ir.new.example", "203.0.113.1:5000", "tok1", nil, 200, true},                                           // a reverse proxy elsewhere
			{"127.0.0.1:7810", "127.0.0.1:5000", "tok1", nil, 200, false},                                            // looks like this machine
			{"192.168.1.5:7810", "192.168.1.9:5000", "tok1", nil, 200, false},                                        // unmarked LAN proxy looks private-direct
			{"192.168.1.5:7810", "192.168.1.9:5000", "tok1", map[string]string{"X-Forwarded-For": "203.0.113.1"}, 200, true}, // marked LAN proxy
			{"ir.new.example", "127.0.0.1:5000", "other", cf, http.StatusMisdirectedRequest, false},                  // not a check of ours
		} {
			code, got := ask(c.host, c.remote, c.probe, c.header)
			if code != c.code || (code == 200 && (got.Probe != c.probe || got.Outside != c.outside)) {
				t.Errorf("origin %q: %s from %s probe %s %v: %d %+v", origin, c.host, c.remote, c.probe, c.header, code, got)
			}
		}
	}
}

type health struct {
	OK      bool   `json:"ok"`
	Probe   string `json:"probe"`
	Outside bool   `json:"outside"`
}

func newHarness(t *testing.T, origin string) *harness {
	t.Helper()
	h := &harness{t: t, clock: &clock{t: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)}, logs: &bytes.Buffer{}, dir: t.TempDir()}
	h.open(origin)
	return h
}

// open starts (again) the core and the web layer over the same files.
func (h *harness) open(origin string) {
	h.t.Helper()
	if h.w != nil {
		h.w.Close()
		h.g.Close()
	}
	state := filepath.Join(h.dir, "state")
	coreStore, err := gate.OpenJSONStore(filepath.Join(state, "gate.json"))
	if err != nil {
		h.t.Fatal(err)
	}
	store, err := OpenJSONStore(filepath.Join(state, "web.json"))
	if err != nil {
		h.t.Fatal(err)
	}
	h.store, h.coreStore = store, coreStore
	log := slog.New(slog.NewTextHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	g, err := gate.New(gate.Config{
		Self:           testSelf,
		Store:          coreStore,
		Logger:         log,
		Now:            h.clock.Now,
		OnRevoke:       func(id string) { h.revoked = append(h.revoked, id); h.w.Forget(id) },
		OnTerminals:    func() { h.shown.Add(1) },
		LoginNameTaken: func(name string) bool { return h.w.NameTaken(name) },
		// As the server's: its logins (none a guest here) and the host manage.
		Manager: func(id gate.Identity) bool { return id.Host() || id.Web() },
	})
	if err != nil {
		h.t.Fatal(err)
	}
	tok, err := AppToken(g, state)
	if err != nil {
		h.t.Fatal(err)
	}
	h.secrets = append(h.secrets, tok)
	w, err := New(Config{
		PublicOrigin: origin,
		Core:         g,
		Token:        tok,
		Store:        store,
		StateDir:     state,
		Logger:       log,
		Now:          h.clock.Now,
		OnJoin:       func(j Joined) { h.joined = append(h.joined, j) },
		OnAppDevice:  func(login, machine string) { h.owned = append(h.owned, login+" "+machine) },
		Probe:        func(t string) bool { return h.probe != "" && t == h.probe },
	})
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { w.Close(); g.Close() })
	h.g, h.w = g, w
	h.h = h.chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := gate.FromContext(r.Context())
		if !ok {
			http.Error(w, "no identity", 500)
			return
		}
		if r.URL.Path == "/v1/internal/me/profile" {
			g.ServeProfile(w, r, "")
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/v1/internal/apps/"); ok {
			g.ServeProfile(w, r, strings.TrimSuffix(rest, "/profile"))
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=60")
		json.NewEncoder(w).Encode(appReply{id, r.Method, id.Host(), id.Web(), id.Endpoint()})
	}))
}

// chain is the web layer in front of the core in front of api, as the server has it: the core takes
// the web layer's TOKEN with the login it names (the server's withLogin); paths not the core's are the
// page's files, which say "public".
func (h *harness) chain(api http.Handler) http.Handler {
	login := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := gate.FromContext(r.Context()); ok && id.App == testSelf {
			info, there := h.g.Seen(r.Header.Get(HeaderUser))
			if !there {
				http.Error(w, "no such login", http.StatusForbidden)
				return
			}
			id.Login, id.Name = info.ID, info.Name
			r = r.WithContext(gate.NewContext(r.Context(), id))
		}
		api.ServeHTTP(w, r)
	})
	files := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=60")
		w.Write([]byte("file"))
	})
	return h.w.Handler(h.g.Wrap(login), files)
}

// access is what `ir apps` lists of both: the core's apps and logins, the web layer's invites.
func (h *harness) access() struct {
	Endpoints []gate.EndpointInfo
	Invites   []InviteInfo
} {
	return struct {
		Endpoints []gate.EndpointInfo
		Invites   []InviteInfo
	}{h.g.Access().Endpoints, h.w.Invites()}
}

// revoke removes ref as the server does: an app or login (the last with a passkey stays), else an
// invite.
func (h *harness) revoke(ref string) error {
	if gate.IsHostRef(ref) {
		return gate.ErrLocal
	}
	info, ok := h.g.Find(ref)
	if !ok {
		return h.w.RevokeInvite(ref)
	}
	if info.Kind == gate.KindPanel {
		if err := h.w.MayRemove(info.ID); err != nil {
			return err
		}
	}
	return h.g.Revoke(info.ID)
}

type req struct {
	method, path string
	body         any
	header       map[string]string
	remote       string
	noCookie     bool
}

// do sends a request as the browser on the public origin would.
func (h *harness) do(q req) *httptest.ResponseRecorder {
	h.t.Helper()
	if q.method == "" {
		q.method = http.MethodGet
	}
	var body io.Reader
	switch b := q.body.(type) {
	case nil:
	case []byte:
		body = bytes.NewReader(b)
	default:
		data, _ := json.Marshal(b)
		body = bytes.NewReader(data)
	}
	r := httptest.NewRequest(q.method, q.path, body)
	r.Host = "ir.example.com"
	r.RemoteAddr = "198.51.100.7:40000"
	if q.remote != "" {
		r.RemoteAddr = q.remote
	}
	if q.method != http.MethodGet && q.method != http.MethodHead {
		r.Header.Set("Origin", testOrigin)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		if q.body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
	}
	if h.ua != "" {
		r.Header.Set("User-Agent", h.ua)
	}
	if h.cookie != "" && !q.noCookie {
		r.AddCookie(&http.Cookie{Name: CookieName, Value: h.cookie})
	}
	for k, v := range q.header {
		if v == "" {
			r.Header.Del(k)
		} else {
			r.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	h.h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == CookieName {
			h.cookie = c.Value
			if c.Value != "" {
				h.secrets = append(h.secrets, c.Value)
			}
		}
	}
	return w
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return v
}

func wantStatus(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status %d, want %d: %s", w.Code, code, w.Body.String())
	}
}

// tokenOf takes the secret out of a join link.
func tokenOf(t *testing.T, link string) string {
	t.Helper()
	_, token, ok := strings.Cut(link, "/_ir/join#")
	if !ok || !strings.HasPrefix(link, testOrigin) {
		t.Fatalf("bad join link")
	}
	return token
}

func (h *harness) setupToken() string {
	h.t.Helper()
	path := filepath.Join(h.dir, "state", setupFile)
	fi, err := os.Stat(path)
	if err != nil {
		h.t.Fatalf("setup file: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		h.t.Fatalf("setup file mode %v", fi.Mode().Perm())
	}
	data, _ := os.ReadFile(path)
	tok := tokenOf(h.t, strings.TrimSpace(string(data)))
	h.secrets = append(h.secrets, tok)
	return tok
}

type ceremonyReply struct {
	Flow    string          `json:"flow"`
	Options json.RawMessage `json:"options"`
}

// join takes an issued link as the join page does, with a key for this browser (a new one); a,
// if given, then binds a passkey from the login's page.
func (h *harness) join(a *authenticator, token string, name *string) *httptest.ResponseRecorder {
	h.t.Helper()
	h.dev = newDevice(h.t)
	w := h.do(req{method: "POST", path: "/_ir/api/join/enter", body: joinRequest{Token: token, Name: name, Key: h.dev.pub}})
	if w.Code != http.StatusOK {
		return w
	}
	h.dev.id = decode[map[string]any](h.t, w)["device"].(string)
	if a != nil {
		h.bindPasskey(a)
	}
	return w
}

// bindPasskey binds a's new passkey to the login this browser is on (the server's route, here
// the call it makes).
func (h *harness) bindPasskey(a *authenticator) {
	h.t.Helper()
	me, code := h.whoami()
	if code != http.StatusOK {
		h.t.Fatalf("bind a passkey, not logged in: %d", code)
	}
	flow, options, err := h.w.BindPasskeyOptions(me.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	b, _ := json.Marshal(options)
	r := httptest.NewRequest("POST", "/v1/internal/apps/ir_web/logins/x/passkeys", nil)
	r.Header.Set("User-Agent", h.ua)
	if err := h.w.BindPasskey(me.ID, flow, a.create(b), r); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) login(a *authenticator, c *vcred) *httptest.ResponseRecorder {
	h.t.Helper()
	w := h.do(req{method: "POST", path: "/_ir/api/login/options", body: map[string]any{}})
	wantStatus(h.t, w, http.StatusOK)
	cer := decode[ceremonyReply](h.t, w)
	if strings.Contains(string(cer.Options), "allowCredentials") {
		h.t.Fatalf("login options list credentials: %s", cer.Options)
	}
	return h.do(req{method: "POST", path: "/_ir/api/login/verify", body: verifyRequest{Flow: cer.Flow, Response: a.get(cer.Options, c)}})
}

func (h *harness) whoami() (appReply, int) {
	h.t.Helper()
	w := h.do(req{path: "/v1/internal/whoami"})
	if w.Code != http.StatusOK {
		return appReply{}, w.Code
	}
	return decode[appReply](h.t, w), w.Code
}

// noSecretsLogged checks that no token or cookie value reached the log.
func (h *harness) noSecretsLogged() {
	h.t.Helper()
	logs := h.logs.String()
	for _, s := range h.secrets {
		if s != "" && strings.Contains(logs, s) {
			h.t.Fatalf("a secret was logged")
		}
	}
}

func ptr(s string) *string { return &s }

func TestRegisterAndLogin(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}

	// Nothing registered yet: the app is closed, a setup link waits in the state dir.
	if _, code := h.whoami(); code != http.StatusUnauthorized {
		t.Fatalf("whoami before login: %d", code)
	}
	w := h.do(req{path: "/sessions/1?x=y", header: map[string]string{"Accept": "text/html"}})
	wantStatus(t, w, http.StatusFound)
	if loc := w.Header().Get("Location"); loc != "/_ir/login?next=%2Fsessions%2F1%3Fx%3Dy" {
		t.Fatalf("redirect to %q", loc)
	}
	if s := decode[sessionReply](t, h.do(req{path: "/_ir/api/session"})); s.Authenticated || !s.Setup {
		t.Fatalf("session before setup: %+v", s)
	}
	acc := h.access()
	if len(acc.Invites) != 1 || !acc.Invites[0].Setup {
		t.Fatalf("setup invite not listed: %+v", acc.Invites)
	}
	setup := h.setupToken()

	// The join page checks the link, then names as you type.
	reply := decode[joinReply](t, h.do(req{method: "POST", path: "/_ir/api/join/check", body: joinRequest{Token: setup}}))
	if reply.Name != "" {
		t.Fatalf("setup invite suggests %q", reply.Name)
	}
	for name, code := range map[string]string{"本机": "reserved", "IR": "reserved", "UNKNOWN": "reserved", "a/b": "invalid", "1234567890123": "too_long", "Kumo Mac": ""} {
		r := decode[joinReply](t, h.do(req{method: "POST", path: "/_ir/api/join/check", body: joinRequest{Token: setup, Name: ptr(name)}}))
		if r.NameError != code {
			t.Fatalf("name %q: %q, want %q", name, r.NameError, code)
		}
	}

	w = h.join(a, setup, ptr("  Kumo   Mac "))
	wantStatus(t, w, http.StatusOK)
	set := w.Result().Header.Get("Set-Cookie")
	for _, attr := range []string{CookieName + "=", "Path=/", "HttpOnly", "Secure", "SameSite=Strict", "Max-Age=600"} {
		if !strings.Contains(set, attr) {
			t.Fatalf("cookie %q lacks %s", set, attr)
		}
	}
	if strings.Contains(set, "Domain") {
		t.Fatalf("__Host- cookie with a Domain")
	}
	if _, err := os.Stat(filepath.Join(h.dir, "state", setupFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("setup file still there: %v", err)
	}
	me, code := h.whoami()
	if code != 200 || me.Name != "Kumo Mac" || !me.Web || me.Host {
		t.Fatalf("whoami after join: %d %+v", code, me)
	}
	mac := me.ID

	// The setup token was used up.
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/join/check", body: joinRequest{Token: setup}}), http.StatusForbidden)

	// A named invite for a second device. Its name is reserved meanwhile.
	inv, err := h.w.CreateInvite("手机", nil)
	if err != nil {
		t.Fatal(err)
	}
	if inv.ExpiresAt != h.clock.Now().Add(InviteTTL) {
		t.Fatalf("invite expires %v", inv.ExpiresAt)
	}
	tok := tokenOf(t, inv.URL)
	h.secrets = append(h.secrets, tok)
	if _, err := h.w.CheckLoginName("手机"); err != gate.ErrNameTaken {
		t.Fatalf("pending invite name not reserved: %v", err)
	}
	if _, err := h.g.CheckName("手机", ""); err != nil {
		t.Fatalf("an invite's name is a login's, free for an app: %v", err)
	}
	if _, err := h.w.CreateInvite("kumo mac", nil); err != gate.ErrNameTaken {
		t.Fatalf("invite with a taken name: %v", err)
	}
	if r := decode[joinReply](t, h.do(req{method: "POST", path: "/_ir/api/join/check", body: joinRequest{Token: tok}})); r.Name != "手机" {
		t.Fatalf("invite suggests %q", r.Name)
	}

	phone := &authenticator{t: t, origin: testOrigin}
	h.cookie = "" // another browser
	w = h.join(phone, tok, nil)
	wantStatus(t, w, http.StatusOK)
	me, _ = h.whoami()
	if me.Name != "手机" {
		t.Fatalf("second panel: %+v", me)
	}
	phoneID := me.ID
	// One use only.
	wantStatus(t, h.join(phone, tok, nil), http.StatusForbidden)

	// Log out, log back in with the first passkey.
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/logout"}), http.StatusOK)
	if h.cookie != "" {
		t.Fatalf("logout did not clear the cookie")
	}
	wantStatus(t, h.login(a, nil), http.StatusOK)
	if me, _ = h.whoami(); me.ID != mac {
		t.Fatalf("logged in as %+v", me)
	}
	if s := decode[sessionReply](t, h.do(req{path: "/_ir/api/session"})); !s.Authenticated || s.Name != "Kumo Mac" {
		t.Fatalf("session: %+v", s)
	}
	acc = h.access()
	if len(acc.Endpoints) != 2 || len(acc.Invites) != 0 {
		t.Fatalf("access: %+v", acc)
	}

	// Revoking the phone ends its sessions and closes its live connections.
	phoneCookie := h.cookie
	h.cookie = ""
	wantStatus(t, h.login(phone, nil), http.StatusOK)
	var closed bool
	r := httptest.NewRequest("GET", "/v1/internal/events", nil)
	r.Host = "ir.example.com"
	r.AddCookie(&http.Cookie{Name: CookieName, Value: h.cookie})
	tracked := false
	h.chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.g.Track(r, func() { closed = true })
		tracked = true
	})).ServeHTTP(httptest.NewRecorder(), r)
	if !tracked {
		t.Fatal("events request not served")
	}
	if info, _ := h.g.Endpoint(phoneID); info.Name != "手机" {
		t.Fatalf("endpoint lookup: %+v", info)
	}
	for _, e := range h.access().Endpoints {
		if want := map[bool]int{true: 1, false: 0}[e.ID == phoneID]; e.Online != want {
			t.Fatalf("%s online %d, want %d", e.Name, e.Online, want)
		}
	}
	if err := h.revoke("手机"); err != nil {
		t.Fatal(err)
	}
	if !closed {
		t.Fatal("revoke did not close the connection")
	}
	if len(h.revoked) != 1 || h.revoked[0] != phoneID {
		t.Fatalf("OnRevoke: %v", h.revoked)
	}
	if _, code := h.whoami(); code != http.StatusUnauthorized {
		t.Fatalf("revoked session still works: %d", code)
	}
	wantStatus(t, h.login(phone, nil), http.StatusForbidden)

	// The last passkey stays.
	if err := h.revoke(mac); err != ErrLastPasskey {
		t.Fatalf("revoke last passkey: %v", err)
	}
	h.cookie = phoneCookie
	h.noSecretsLogged()
}

func TestCounterRollback(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin, count: true}
	wantStatus(t, h.join(a, h.setupToken(), ptr("key")), http.StatusOK)
	wantStatus(t, h.login(a, nil), http.StatusOK) // counter 1
	wantStatus(t, h.login(a, nil), http.StatusOK) // counter 2
	a.creds[0].signed = 0                         // a clone replays an older counter (next use signs 1)
	wantStatus(t, h.login(a, nil), http.StatusForbidden)
	a.creds[0].signed = 5
	wantStatus(t, h.login(a, nil), http.StatusOK) // the stored counter was not lowered
}

func TestLoginRejectsForgeries(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}
	wantStatus(t, h.join(a, h.setupToken(), ptr("mac")), http.StatusOK)
	h.cookie = ""

	// A passkey for this site that the gate never registered.
	stranger := &authenticator{t: t, origin: testOrigin}
	other := newHarness(t, testOrigin)
	wantStatus(t, other.join(stranger, other.setupToken(), ptr("xy")), http.StatusOK)
	wantStatus(t, h.login(stranger, nil), http.StatusForbidden)

	// A phishing origin.
	phish := &authenticator{t: t, origin: "https://ir.example.com.evil.test", creds: a.creds}
	wantStatus(t, h.login(phish, nil), http.StatusForbidden)

	// A flow is single use.
	w := h.do(req{method: "POST", path: "/_ir/api/login/options", body: map[string]any{}})
	c := decode[ceremonyReply](t, w)
	resp := a.get(c.Options, nil)
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/login/verify", body: verifyRequest{Flow: c.Flow, Response: resp}}), http.StatusOK)
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/login/verify", body: verifyRequest{Flow: c.Flow, Response: resp}}), http.StatusForbidden)

	// Flows expire.
	w = h.do(req{method: "POST", path: "/_ir/api/login/options", body: map[string]any{}})
	c = decode[ceremonyReply](t, w)
	h.clock.Advance(flowTTL)
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/login/verify", body: verifyRequest{Flow: c.Flow, Response: a.get(c.Options, nil)}}), http.StatusForbidden)
}

func TestInviteExpiry(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}
	wantStatus(t, h.join(a, h.setupToken(), ptr("mac")), http.StatusOK)
	inv, _ := h.w.CreateInvite("", nil)
	tok := tokenOf(t, inv.URL)

	// Checked in time, taken after expiry: refused, nothing made.
	h.clock.Advance(InviteTTL - time.Minute)
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/join/check", body: joinRequest{Token: tok, Name: ptr("late")}}), http.StatusOK)
	h.clock.Advance(2 * time.Minute)
	h.cookie = ""
	wantStatus(t, h.join(nil, tok, ptr("late")), http.StatusForbidden)
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/join/check", body: joinRequest{Token: tok}}), http.StatusForbidden)
	if acc := h.access(); len(acc.Endpoints) != 1 || len(acc.Invites) != 0 {
		t.Fatalf("after expiry: %+v", acc)
	}

	// A revoked invite is gone too.
	inv, _ = h.w.CreateInvite("tablet", nil)
	if err := h.revoke("TABLET"); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, h.do(req{method: "POST", path: "/_ir/api/join/check", body: joinRequest{Token: tokenOf(t, inv.URL)}}), http.StatusForbidden)
}

// Joined carries the invite's perms. Once a panel is there, the setup link is gone and not
// listed, whichever invite the panel came by.
func TestJoinedPermsAndSetup(t *testing.T) {
	h := newHarness(t, testOrigin)
	h.setupToken()
	first, _ := h.w.CreateInvite("", nil) // a plain invite, used while the setup link waits
	wantStatus(t, h.join(&authenticator{t: t, origin: testOrigin}, tokenOf(t, first.URL), ptr("mac")), http.StatusOK)
	if _, err := os.Stat(filepath.Join(h.dir, "state", setupFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("setup file after the first panel: %v", err)
	}
	if acc := h.access(); len(acc.Invites) != 0 {
		t.Fatalf("invites after the first panel: %+v", acc.Invites)
	}
	given, _ := h.w.CreateInvite("pad", []byte(`{"x":1}`))
	plain, _ := h.w.CreateInvite("", nil)
	if acc := h.access(); len(acc.Invites) != 2 || (len(acc.Invites[0].Perms) > 0) != (acc.Invites[0].Name == "pad") || (len(acc.Invites[1].Perms) > 0) != (acc.Invites[1].Name == "pad") {
		t.Fatalf("invite's perms not listed: %+v", acc.Invites)
	}
	h.cookie = ""
	wantStatus(t, h.join(&authenticator{t: t, origin: testOrigin}, tokenOf(t, given.URL), nil), http.StatusOK)
	h.cookie = ""
	wantStatus(t, h.join(&authenticator{t: t, origin: testOrigin}, tokenOf(t, plain.URL), ptr("guest")), http.StatusOK)
	if len(h.joined) != 3 {
		t.Fatalf("joined: %+v", h.joined)
	}
	for i, want := range []Joined{{}, {Perms: []byte(`{"x":1}`)}, {}} {
		j := h.joined[i]
		if string(j.Perms) != string(want.Perms) || j.Endpoint.Kind != gate.KindPanel || j.Endpoint.ApprovedAt.IsZero() {
			t.Errorf("join %d (%s): %+v", i, j.Endpoint.Name, j)
		}
	}

	// A stale setup link (from before this rule) is dropped at start, also in local mode.
	h.store.Apply(Change{Invites: []Invite{{ID: "setup", Hash: gate.HashSecret(gate.NewSecret()), Setup: true, CreatedAt: h.clock.Now()}}})
	os.WriteFile(filepath.Join(h.dir, "state", setupFile), []byte("x\n"), 0o600)
	h.open("")
	if _, err := os.Stat(filepath.Join(h.dir, "state", setupFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale setup file kept: %v", err)
	}
	if st, _ := h.store.Load(); len(st.Invites) != 0 {
		t.Fatalf("stale setup invite kept: %+v", st.Invites)
	}
}

func TestNameRaceAtVerify(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}
	wantStatus(t, h.join(a, h.setupToken(), ptr("mac")), http.StatusOK)
	inv1, _ := h.w.CreateInvite("", nil)
	inv2, _ := h.w.CreateInvite("", nil)
	// Free as it was checked; taken by another before it is entered.
	h.cookie = ""
	if r := decode[joinReply](t, h.do(req{method: "POST", path: "/_ir/api/join/check", body: joinRequest{Token: tokenOf(t, inv1.URL), Name: ptr("pad")}})); r.NameError != "" {
		t.Fatalf("check: %+v", r)
	}
	wantStatus(t, h.join(nil, tokenOf(t, inv2.URL), ptr("PAD")), http.StatusOK)
	h.cookie = ""
	w := h.join(nil, tokenOf(t, inv1.URL), ptr("pad"))
	wantStatus(t, w, http.StatusConflict)
	if r := decode[joinReply](t, w); r.NameError != "taken" {
		t.Fatalf("race: %+v", r)
	}
}

// A device's login holds SessionTTL (180 days) from when it was made, however used; its cookie CookieTTL, the
// next one had by its key. Without a key (未绑定): the browser's session, UnboundTTL at most.
func TestSessionTimeouts(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}
	wantStatus(t, h.join(a, h.setupToken(), ptr("mac")), http.StatusOK)
	d := h.dev

	h.clock.Advance(CookieTTL - time.Second)
	if _, code := h.whoami(); code != 200 {
		t.Fatalf("the cookie in its time: %d", code)
	}
	h.clock.Advance(2 * time.Second)
	if _, code := h.whoami(); code != http.StatusUnauthorized {
		t.Fatalf("the cookie past its time: %d", code)
	}
	// Renewed by the key, day after day, till its days are over.
	days := int(SessionTTL / (24 * time.Hour))
	for day := 1; day < days; day++ {
		h.clock.Advance(24 * time.Hour)
		wantStatus(t, h.renew(d, ""), http.StatusOK)
		if _, code := h.whoami(); code != 200 {
			t.Fatalf("day %d: %d", day, code)
		}
	}
	h.clock.Advance(24 * time.Hour)
	w := h.renew(d, "")
	wantStatus(t, w, http.StatusForbidden)
	if r := decode[renewReply](t, w); r.Code != "expired" || r.Renew {
		t.Fatalf("its days over, nothing to renew with: %+v", r)
	}

	// A passkey logs in again; with no key (no WebCrypto there) for the browser's session only.
	h.cookie = ""
	w = h.login(a, nil)
	wantStatus(t, w, http.StatusOK)
	if c := w.Result().Cookies()[0]; c.MaxAge != 0 || c.Expires.Unix() > 0 {
		t.Fatalf("an unbound device's cookie lasts %d", c.MaxAge)
	}
	me, _ := h.whoami()
	if list := h.w.Devices(me.ID, h.sessionID(h.cookie)); len(list) != 2 || !list[0].Current || list[0].Bound || list[0].Via != ViaPasskey || !list[1].Expired {
		t.Fatalf("devices: %+v", list)
	}
	h.clock.Advance(UnboundTTL - time.Minute)
	if _, code := h.whoami(); code != 200 {
		t.Fatalf("unbound, in its time: %d", code)
	}
	h.clock.Advance(2 * time.Minute)
	if _, code := h.whoami(); code != http.StatusUnauthorized {
		t.Fatalf("unbound, past its time: %d", code)
	}
}

func TestSweeperClosesExpiredConnections(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}
	wantStatus(t, h.join(a, h.setupToken(), ptr("mac")), http.StatusOK)
	// A stream forwarded with a cookie ends with that cookie (its context), wherever in the core
	// it is, though the device got the next one: one copied from the browser keeps nothing open.
	r := httptest.NewRequest("GET", "/v1/internal/events", nil)
	r.Host = "ir.example.com"
	r.AddCookie(&http.Cookie{Name: CookieName, Value: h.cookie})
	streaming, ended := make(chan struct{}), make(chan struct{})
	go h.chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(streaming)
		<-r.Context().Done()
		close(ended)
	})).ServeHTTP(httptest.NewRecorder(), r)
	<-streaming
	h.w.sweep()
	select {
	case <-ended:
		t.Fatal("closed a live session's connection")
	case <-time.After(20 * time.Millisecond):
	}
	h.clock.Advance(CookieTTL / 2)
	wantStatus(t, h.renew(h.dev, ""), http.StatusOK)
	h.clock.Advance(CookieTTL / 2)
	h.w.sweep()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("a connection left open past its cookie")
	}
}

func TestStateSurvivesRestart(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}
	setup := h.setupToken()
	h.open(testOrigin) // restart before anyone registered: a new setup token
	if h.setupToken() == setup {
		t.Fatal("setup token not rotated on restart")
	}
	wantStatus(t, h.join(a, h.setupToken(), ptr("mac")), http.StatusOK)
	h.open(testOrigin)
	if _, err := os.Stat(filepath.Join(h.dir, "state", setupFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("setup file written although a passkey exists")
	}
	if me, code := h.whoami(); code != 200 || me.Name != "mac" {
		t.Fatalf("session lost on restart: %d %+v", code, me)
	}
	h.cookie = ""
	wantStatus(t, h.login(a, nil), http.StatusOK)
	fi, err := os.Stat(filepath.Join(h.dir, "state", "gate.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("state file: %v %v", err, fi.Mode())
	}
	data, _ := os.ReadFile(filepath.Join(h.dir, "state", "gate.json"))
	for _, s := range append(h.secrets, setup) {
		if bytes.Contains(data, []byte(s)) {
			t.Fatal("a raw token is stored")
		}
	}
}

func TestLocalMode(t *testing.T) {
	h := newHarness(t, "")
	if h.w.Public() {
		t.Fatal("public without an origin")
	}
	if _, err := os.Stat(filepath.Join(h.dir, "state", setupFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("setup file in local mode")
	}
	do := func(host, method, origin, site string) int {
		r := httptest.NewRequest(method, "/v1/internal/x", nil)
		r.Host = host
		r.RemoteAddr = "127.0.0.1:5000"
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if site != "" {
			r.Header.Set("Sec-Fetch-Site", site)
		}
		w := httptest.NewRecorder()
		h.h.ServeHTTP(w, r)
		if w.Code == 200 {
			if id := decode[appReply](t, w); !id.Host || id.Name != gate.HostName {
				t.Fatalf("local identity: %+v", id)
			}
		}
		return w.Code
	}
	for _, c := range []struct {
		host, method, origin, site string
		want                       int
	}{
		{"127.0.0.1:7810", "GET", "", "", 200},
		{"localhost:7810", "POST", "http://localhost:7810", "same-origin", 200},
		{"[::1]:7810", "POST", "", "", 200},                          // curl
		{"evil.example:7810", "GET", "", "", 421},                    // DNS rebinding
		{"127.0.0.1:7810", "POST", "https://evil.example", "", 403},  // CSRF
		{"127.0.0.1:7810", "POST", "", "cross-site", 403},            // CSRF
		{"127.0.0.1:7810", "POST", "http://localhost:5173", "", 403}, // another local site
		{"127.0.0.1:7810", "POST", "http://127.0.0.1:7810", "", 200},
	} {
		if got := do(c.host, c.method, c.origin, c.site); got != c.want {
			t.Errorf("%s %s origin=%q site=%q: %d, want %d", c.method, c.host, c.origin, c.site, got, c.want)
		}
	}
	r := httptest.NewRequest("GET", "/_ir/login", nil)
	r.Host = "127.0.0.1:7810"
	w := httptest.NewRecorder()
	h.h.ServeHTTP(w, r)
	wantStatus(t, w, http.StatusFound)
	if _, err := h.w.CreateInvite("", nil); err != ErrNotPublic {
		t.Fatalf("invite in local mode: %v", err)
	}
}

func TestPublicHostAndOrigin(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}
	wantStatus(t, h.join(a, h.setupToken(), ptr("mac")), http.StatusOK)

	for _, c := range []struct {
		name string
		q    req
		host string
		want int
	}{
		{"ok", req{method: "POST", path: "/v1/internal/x"}, "", 200},
		{"default port", req{path: "/v1/internal/x"}, "ir.example.com:443", 200},
		{"loopback host", req{path: "/v1/internal/x"}, "127.0.0.1:7810", 421},
		// A bearer token by a loopback name passes the host check (a local plugin), and is checked.
		{"loopback with a token", req{path: "/v1/internal/x", header: map[string]string{"Authorization": "Bearer ir_nope"}}, "127.0.0.1:7810", 401},
		{"other host with a token", req{path: "/v1/internal/x", header: map[string]string{"Authorization": "Bearer ir_nope"}}, "evil.example", 421},
		{"other host", req{path: "/v1/internal/x"}, "evil.example", 421},
		{"no origin", req{method: "POST", path: "/v1/internal/x", header: map[string]string{"Origin": ""}}, "", 403},
		{"foreign origin", req{method: "POST", path: "/v1/internal/x", header: map[string]string{"Origin": "https://evil.example"}}, "", 403},
		{"http origin", req{method: "POST", path: "/v1/internal/x", header: map[string]string{"Origin": "http://ir.example.com"}}, "", 403},
		{"cross-site", req{method: "DELETE", path: "/v1/internal/x", header: map[string]string{"Sec-Fetch-Site": "same-site"}}, "", 403},
		{"ws ok", req{path: "/ws", header: map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Origin": testOrigin}}, "", 200},
		{"ws foreign", req{path: "/ws", header: map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Origin": "https://evil.example"}}, "", 403},
		{"ws no origin", req{path: "/ws", header: map[string]string{"Upgrade": "websocket", "Connection": "Upgrade"}}, "", 403},
		{"ws to gate", req{path: "/_ir/api/session", header: map[string]string{"Upgrade": "websocket", "Origin": testOrigin}}, "", 404},
		{"ws no session", req{path: "/ws", noCookie: true, header: map[string]string{"Upgrade": "websocket", "Origin": testOrigin}}, "", 401},
		{"gate api foreign", req{method: "POST", path: "/_ir/api/login/options", body: map[string]any{}, header: map[string]string{"Origin": "https://evil.example"}}, "", 403},
		{"logout foreign", req{method: "POST", path: "/_ir/api/logout", header: map[string]string{"Origin": "https://evil.example"}}, "", 403},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := h.doHost(c.q, c.host)
			if w.Code != c.want {
				t.Fatalf("%d, want %d: %s", w.Code, c.want, w.Body.String())
			}
		})
	}
	if _, code := h.whoami(); code != 200 {
		t.Fatal("foreign logout ended the session")
	}
}

func (h *harness) doHost(q req, host string) *httptest.ResponseRecorder {
	if host == "" {
		return h.do(q)
	}
	r := httptest.NewRequest(cmp(q.method, "GET"), q.path, nil)
	r.Host = host
	r.RemoteAddr = "198.51.100.7:40000"
	for k, v := range q.header {
		r.Header.Set(k, v)
	}
	r.AddCookie(&http.Cookie{Name: CookieName, Value: h.cookie})
	w := httptest.NewRecorder()
	h.h.ServeHTTP(w, r)
	return w
}

func cmp(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// No lockout for failures (kumo, 2026-11-18): each bad invite is refused as itself, however
// many came before, and a good one from the same client is not held off.
// The ways in count each client's failures: past maxTries in a while it is turned away, others
// not (kumo, 2026-12-02; there was no limit before).
func TestLimiter(t *testing.T) {
	h := newHarness(t, testOrigin)
	bad := joinRequest{Token: strings.Repeat("A", 43)}
	for i := 0; i < maxTries; i++ {
		if code := h.do(req{method: "POST", path: "/_ir/api/join/check", body: bad, remote: "198.51.100.7:1"}).Code; code != http.StatusForbidden {
			t.Fatalf("attempt %d: %d", i, code)
		}
	}
	setup := h.setupToken()
	for _, p := range []string{"/_ir/api/join/check", "/_ir/api/join/enter", "/_ir/api/login/options", "/_ir/api/device/renew", "/_ir/api/app/start"} {
		if code := h.do(req{method: "POST", path: p, body: joinRequest{Token: setup}, remote: "198.51.100.7:2"}).Code; code != http.StatusTooManyRequests {
			t.Fatalf("%s after the bad ones: %d", p, code)
		}
	}
	// Another client is not.
	if code := h.do(req{method: "POST", path: "/_ir/api/join/check", body: joinRequest{Token: setup}, remote: "203.0.113.9:1"}).Code; code != http.StatusOK {
		t.Fatalf("another client: %d", code)
	}
	// The while over, it may again.
	h.clock.Advance(triesWindow)
	if code := h.do(req{method: "POST", path: "/_ir/api/join/check", body: joinRequest{Token: setup}, remote: "198.51.100.7:1"}).Code; code != http.StatusOK {
		t.Fatalf("after the while: %d", code)
	}
	h.noSecretsLogged()
}

func TestPagesAndHeaders(t *testing.T) {
	h := newHarness(t, testOrigin)
	for path, ctype := range map[string]string{"/_ir/login": "text/html", "/_ir/join": "text/html", "/_ir/gate.js": "text/javascript", "/_ir/gate.css": "text/css"} {
		w := h.do(req{path: path})
		wantStatus(t, w, 200)
		hd := w.Header()
		if !strings.HasPrefix(hd.Get("Content-Type"), ctype) || hd.Get("Cache-Control") != "no-store" ||
			!strings.Contains(hd.Get("Content-Security-Policy"), "script-src 'self'") ||
			!strings.Contains(hd.Get("Content-Security-Policy"), "frame-ancestors 'none'") ||
			hd.Get("X-Frame-Options") != "DENY" || hd.Get("Referrer-Policy") != "no-referrer" ||
			!strings.HasPrefix(hd.Get("Strict-Transport-Security"), "max-age=") {
			t.Fatalf("%s headers: %v", path, hd)
		}
	}
	w := h.do(req{path: "/_ir/"})
	wantStatus(t, w, http.StatusFound)
	wantStatus(t, h.do(req{path: "/_ir/nothing"}), http.StatusNotFound)
	wantStatus(t, h.do(req{path: "/_ir/health"}), http.StatusOK)
	if cc := h.do(req{path: "/_ir/api/session"}).Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("session api cache-control %q", cc)
	}
}

func TestAuthenticatedResponsesArePrivate(t *testing.T) {
	h := newHarness(t, testOrigin)
	a := &authenticator{t: t, origin: testOrigin}
	wantStatus(t, h.join(a, h.setupToken(), ptr("mac")), http.StatusOK)
	w := h.do(req{path: "/assets/app.js"}) // the app says public, max-age=60
	if cc := w.Header().Get("Cache-Control"); cc != "private, max-age=60" {
		t.Fatalf("cache-control %q", cc)
	}
	for in, want := range map[string]string{
		"":                                    "private, no-cache",
		"public, max-age=31536000, immutable": "private, max-age=31536000, immutable",
		"no-store":                            "private, no-store",
		"s-maxage=600, max-age=10":            "private, max-age=10",
		"private":                             "private",
	} {
		if got := privateCacheControl(in); got != want {
			t.Errorf("privateCacheControl(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"/":                  "/",
		"/sessions/1?x=y":    "/sessions/1?x=y",
		"":                   "/",
		"//evil.example":     "/",
		"/\\evil.example":    "/",
		"https://evil.test/": "/",
		"/_ir/login":         "/",
		"/_ir":               "/",
		"/_irx":              "/_irx",
		"/a\nb":              "/",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOriginConfig(t *testing.T) {
	cs, _ := gate.OpenJSONStore(filepath.Join(t.TempDir(), "gate.json"))
	core, err := gate.New(gate.Config{Self: testSelf, Store: cs})
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	for _, bad := range []string{"http://ir.example.com", "https://ir.example.com/path", "ftp://x", "https://user@ir.example.com", "ir.example.com", "https://127.0.0.1"} {
		if _, err := New(Config{PublicOrigin: bad, Core: core, Token: "ir_x", Store: &JSONStore{cur: newMemState(State{})}}); err == nil {
			t.Errorf("accepted origin %q", bad)
		}
	}
	for in, want := range map[string]string{
		"https://IR.Example.com/":     "https://ir.example.com",
		"https://ir.example.com:443":  "https://ir.example.com",
		"https://ir.example.com:8443": "https://ir.example.com:8443",
		"http://localhost:7810":       "http://localhost:7810",
	} {
		g, err := New(Config{PublicOrigin: in, Core: core, Token: "ir_x", Store: &JSONStore{path: filepath.Join(t.TempDir(), "g.json"), cur: newMemState(State{})}})
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if g.origin != want {
			t.Errorf("origin %q → %q, want %q", in, g.origin, want)
		}
		g.Close()
	}
}

// Names are unique within their scope: an app may share a login's name. A bare name finds the app
// first; "<node>/名字" the login. The host goes by its ID and its names, and is never removed.
func TestNameScopes(t *testing.T) {
	h := newHarness(t, testOrigin)
	wantStatus(t, h.join(&authenticator{t: t, origin: testOrigin}, h.setupToken(), ptr("mac")), http.StatusOK)
	login, _ := h.whoami()
	app, tok, err := h.g.CreateNewToken("Mac")
	if err != nil {
		t.Fatalf("an app by a login's name: %v", err)
	}
	h.secrets = append(h.secrets, tok)
	if e, ok := h.g.Find("mac"); !ok || e.ID != app.ID {
		t.Errorf("a bare name: %+v", e)
	}
	if e, ok := h.g.Find(testSelf + "/MAC"); !ok || e.ID != login.ID || !h.g.IdentityOf(e).Web() {
		t.Errorf("<node>/name: %+v", e)
	}
	if e, ok := h.g.Find(testSelf + "/" + login.ID); !ok || e.ID != login.ID {
		t.Errorf("<node>/ID: %+v", e)
	}
	for _, ref := range []string{"local", "host", "HOST", "主机", "本机"} {
		if e, ok := h.g.Find(ref); !ok || !e.Host() || h.g.IdentityOf(e) != h.g.Host() {
			t.Errorf("%s: %+v", ref, e)
		}
		if err := h.revoke(ref); err != gate.ErrLocal {
			t.Errorf("removed %s: %v", ref, err)
		}
	}
	if _, err := h.g.UpdateProfile(app.ID, gate.Profile{Name: ptr("x")}); err != gate.ErrNameLetter {
		t.Errorf("a single letter: %v", err)
	}
	// The last login with a passkey stays; the app goes.
	if err := h.revoke(testSelf + "/mac"); err != ErrLastPasskey {
		t.Errorf("the last login: %v", err)
	}
	if err := h.revoke("mac"); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.g.Find(testSelf + "/mac"); !ok {
		t.Error("the login went with the app")
	}
}

// listen set to a LAN address: the machine itself, asking at that address from it, is the local
// mode's; another machine of the LAN, or a proxy passing one on, is not (otae-c, 2026-11-30: the
// desktop window got bad_host).
func TestLocalModeOwnAddress(t *testing.T) {
	h := newHarness(t, "")
	do := func(host, remote string, header map[string]string) int {
		r := httptest.NewRequest("GET", "/v1/internal/x", nil)
		r.Host, r.RemoteAddr = host, remote
		for k, v := range header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.h.ServeHTTP(w, r)
		return w.Code
	}
	for _, c := range []struct {
		host, remote string
		header       map[string]string
		want         int
	}{
		{"192.168.1.5:7810", "192.168.1.5:5000", nil, 200},
		{"[fd7a:115c::5]:7810", "[fd7a:115c::5]:5000", nil, 200},
		{"192.168.1.5:7810", "192.168.1.9:5000", nil, 200},                                                 // private LAN peer before public origin
		{"192.168.1.5:7810", "192.168.1.5:5000", map[string]string{"X-Forwarded-For": "203.0.113.1"}, 421}, // passed on
		{"evil.example:7810", "192.168.1.5:5000", nil, 421},
	} {
		if got := do(c.host, c.remote, c.header); got != c.want {
			t.Errorf("%s from %s %v: %d, want %d", c.host, c.remote, c.header, got, c.want)
		}
	}
	// With a public origin: direct unproxied own-address and private LAN peers remain accessible
	// so LAN browsers aren't locked out after turning public access on, whereas proxied or public
	// peers are refused with 421.
	p := newHarness(t, testOrigin)
	for _, c := range []struct {
		remote string
		hdr    map[string]string
		cookie bool
		want   int
	}{
		{"192.168.1.5:5000", nil, true, 200},
		{"192.168.1.5:5000", nil, false, 200},
		{"192.168.1.9:5000", nil, false, 200},
		{"192.168.1.9:5000", map[string]string{"X-Forwarded-For": "203.0.113.1"}, true, 421},
		{"203.0.113.5:5000", nil, true, 421},
	} {
		r := httptest.NewRequest("GET", "/v1/internal/x", nil)
		r.Host, r.RemoteAddr = "192.168.1.5:7810", c.remote
		for k, v := range c.hdr {
			r.Header.Set(k, v)
		}
		if c.cookie {
			r.AddCookie(&http.Cookie{Name: LocalCookie, Value: p.w.LocalSecret()})
		}
		w := httptest.NewRecorder()
		p.h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("public, from %s %v, cookie %v: %d, want %d", c.remote, c.hdr, c.cookie, w.Code, c.want)
		}
	}
}

// testSelf is the node ID of the gates the tests make (gate.Config.Self).
const testSelf = "selfselfselfself"
