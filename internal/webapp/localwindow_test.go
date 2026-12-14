package webapp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// This machine's own window with a public origin (localwindow.go): loopback (or its own address),
// no proxy's header, and the local cookie; what comes through the tunnel (the public Host, or
// forwarded) is not the host, nor is one that only looks local.
func TestLocalWindow(t *testing.T) {
	h := newHarness(t, "https://ir.example.com")
	cookie := &http.Cookie{Name: LocalCookie, Value: h.w.LocalSecret()}
	do := func(method, host, remote string, hdr map[string]string, path string, cs ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://"+host+path, nil)
		r.Host, r.RemoteAddr = host, remote
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		for _, c := range cs {
			r.AddCookie(c)
		}
		rw := httptest.NewRecorder()
		h.h.ServeHTTP(rw, r)
		return rw
	}
	isHost := func(rw *httptest.ResponseRecorder) bool {
		var a appReply
		return rw.Code == 200 && json.Unmarshal(rw.Body.Bytes(), &a) == nil && a.Host
	}
	local := "127.0.0.1:50000"

	// Direct loopback and own-address requests without proxy headers are served locally even
	// when a public origin is configured, without needing a CLI-issued one-time link.
	if rw := do("GET", "127.0.0.1:7810", local, nil, "/v1/x", cookie); !isHost(rw) {
		t.Fatalf("window with cookie: %d %s", rw.Code, rw.Body)
	}
	if rw := do("GET", "127.0.0.1:7810", local, nil, "/v1/x"); !isHost(rw) {
		t.Fatalf("direct loopback without cookie: %d %s", rw.Code, rw.Body)
	}
	if rw := do("GET", "localhost:7810", "[::1]:50000", nil, "/_ir/api/session"); rw.Code != 200 || !strings.Contains(rw.Body.String(), `"local":true`) {
		t.Fatalf("session: %d %s", rw.Code, rw.Body)
	}
	if rw := do("GET", "127.0.0.1:7810", local, nil, "/_ir/health"); rw.Code != 200 {
		t.Errorf("health: %d", rw.Code)
	}
	// Direct unproxied private LAN / Tailscale requests also remain local after public.origin is
	// enabled so LAN browsers aren't locked out right after turning public access on.
	if rw := do("GET", "192.168.1.10:7810", "192.168.1.50:50000", nil, "/v1/x"); !isHost(rw) {
		t.Fatalf("direct lan peer with public on: %d %s", rw.Code, rw.Body)
	}
	if rw := do("GET", "100.64.0.10:7810", "100.64.0.20:50000", nil, "/v1/x"); !isHost(rw) {
		t.Fatalf("direct tailscale peer with public on: %d %s", rw.Code, rw.Body)
	}
	if rw := do("POST", "192.168.1.10:7810", "192.168.1.50:50000", map[string]string{"Origin": "http://192.168.1.10:7810", "Sec-Fetch-Site": "same-origin"}, "/v1/x"); !isHost(rw) {
		t.Fatalf("direct lan POST same-origin: %d %s", rw.Code, rw.Body)
	}
	// Through the tunnel (forwarded), from elsewhere, or with the public Host: never the host,
	// cookie or not.
	for name, rw := range map[string]*httptest.ResponseRecorder{
		"forwarded":          do("GET", "127.0.0.1:7810", local, map[string]string{"Cf-Connecting-IP": "203.0.113.9"}, "/v1/x", cookie),
		"x-forwarded":        do("GET", "127.0.0.1:7810", local, map[string]string{"X-Forwarded-For": "203.0.113.9"}, "/v1/x", cookie),
		"lan-proxied":        do("GET", "192.168.1.10:7810", "192.168.1.50:50000", map[string]string{"X-Forwarded-For": "203.0.113.9"}, "/v1/x", cookie),
		"lan-cf-proxied":     do("GET", "192.168.1.10:7810", "192.168.1.50:50000", map[string]string{"Cf-Connecting-IP": "203.0.113.9"}, "/v1/x"),
		"lan-domain-rebind":  do("GET", "evil.example:7810", "192.168.1.50:50000", nil, "/v1/x", cookie),
		"far peer":           do("GET", "127.0.0.1:7810", "192.0.2.4:50000", nil, "/v1/x", cookie),
		"public peer to lan": do("GET", "192.168.1.10:7810", "203.0.113.5:50000", nil, "/v1/x", cookie),
		"public host":        do("GET", "ir.example.com", local, nil, "/v1/x", cookie),
	} {
		if isHost(rw) {
			t.Errorf("%s: the host", name)
		}
	}
	if rw := do("GET", "ir.example.com", local, nil, "/v1/x"); rw.Code != http.StatusUnauthorized && rw.Code != http.StatusFound {
		t.Errorf("public host, no session: %d", rw.Code)
	}
	// Another site's page may not act as the window.
	if rw := do("POST", "127.0.0.1:7810", local, map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, "/v1/x", cookie); rw.Code != http.StatusForbidden {
		t.Errorf("cross-site: %d", rw.Code)
	}
	if rw := do("POST", "127.0.0.1:7810", local, map[string]string{"Origin": "http://127.0.0.1:7810", "Sec-Fetch-Site": "same-origin"}, "/v1/x"); !isHost(rw) {
		t.Errorf("same origin: %d %s", rw.Code, rw.Body)
	}
	// The events' websocket the same: allowed on direct loopback, refused when proxied.
	ws := map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Origin": "http://127.0.0.1:7810", "Sec-Fetch-Site": "same-origin"}
	if rw := do("GET", "127.0.0.1:7810", local, ws, "/v1/x"); !isHost(rw) {
		t.Errorf("websocket direct loopback: %d %s", rw.Code, rw.Body)
	}
	wsProxied := map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Origin": "http://127.0.0.1:7810", "Sec-Fetch-Site": "same-origin", "X-Forwarded-For": "203.0.113.9"}
	if rw := do("GET", "127.0.0.1:7810", local, wsProxied, "/v1/x"); isHost(rw) {
		t.Errorf("websocket proxied: the host")
	}
}

// Before public.origin is configured, unproxied private LAN / Tailscale direct requests are allowed
// so Linux hosts can be configured from another machine on the LAN without hitting 421 bad_host.
func TestPrivateDirectBeforePublic(t *testing.T) {
	h := newHarness(t, "")
	do := func(host, remote string, hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://"+host+"/v1/x", nil)
		r.Host, r.RemoteAddr = host, remote
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		rw := httptest.NewRecorder()
		h.h.ServeHTTP(rw, r)
		return rw
	}
	isHost := func(rw *httptest.ResponseRecorder) bool {
		var a appReply
		return rw.Code == 200 && json.Unmarshal(rw.Body.Bytes(), &a) == nil && a.Host
	}
	for name, rw := range map[string]*httptest.ResponseRecorder{
		"rfc1918":   do("192.168.1.10:7810", "192.168.1.50:54321", nil),
		"rfc1918-10": do("10.0.0.2:7810", "10.0.0.8:54321", nil),
		"tailscale": do("100.64.0.10:7810", "100.64.0.20:54321", nil),
		"ipv6-ula":  do("[fd00::1]:7810", "[fd00::2]:54321", nil),
	} {
		if !isHost(rw) {
			t.Errorf("%s: %d %s", name, rw.Code, rw.Body)
		}
	}
	for name, rw := range map[string]*httptest.ResponseRecorder{
		"proxied-lan":   do("192.168.1.10:7810", "192.168.1.50:54321", map[string]string{"X-Forwarded-For": "203.0.113.1"}),
		"domain-rebind": do("evil.example:7810", "192.168.1.50:54321", nil),
		"public-peer":   do("192.168.1.10:7810", "203.0.113.5:54321", nil),
		"public-host":   do("203.0.113.10:7810", "192.168.1.50:54321", nil),
	} {
		if rw.Code != http.StatusMisdirectedRequest {
			t.Errorf("%s: got %d, want 421", name, rw.Code)
		}
	}
}

// A one-time code: the cookie once, while it lives, at this machine's address only; a wrong one, a
// spent one and one too old are all refused alike.
func TestLocalCode(t *testing.T) {
	h := newHarness(t, testOrigin)
	ask := func(code, host, remote string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", LocalPath+"?code="+code, nil)
		r.Host, r.RemoteAddr = host, remote
		rw := httptest.NewRecorder()
		h.h.ServeHTTP(rw, r)
		return rw
	}
	local := "127.0.0.1:50000"
	code := h.w.LocalCode()
	rw := ask(code, "127.0.0.1:7810", local)
	got := rw.Result().Cookies()
	if rw.Code != 200 || len(got) != 1 || got[0].Name != LocalCookie || got[0].Value != h.w.LocalSecret() || !got[0].HttpOnly || got[0].SameSite != http.SameSiteStrictMode || got[0].Secure || got[0].Domain != "" {
		t.Fatalf("exchanged: %d %+v", rw.Code, got)
	}
	if rw.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("cached: %v", rw.Header())
	}
	refused := func(name string, rw *httptest.ResponseRecorder) {
		t.Helper()
		if rw.Code != http.StatusForbidden || len(rw.Result().Cookies()) != 0 || !strings.Contains(rw.Body.String(), `"bad_code"`) {
			t.Errorf("%s: %d %s", name, rw.Code, rw.Body)
		}
	}
	refused("spent", ask(code, "127.0.0.1:7810", local))
	refused("wrong", ask(strings.Repeat("ab", 16), "127.0.0.1:7810", local))
	refused("none", ask("", "127.0.0.1:7810", local))
	old := h.w.LocalCode()
	h.clock.Advance(LocalCodeLife + time.Second)
	refused("too old", ask(old, "127.0.0.1:7810", local))
	// Not at this machine's address (the tunnel's, the public Host): no exchange there.
	fresh := h.w.LocalCode()
	r := httptest.NewRequest("GET", LocalPath+"?code="+fresh, nil)
	r.Host, r.RemoteAddr = "127.0.0.1:7810", local
	r.Header.Set("Cf-Connecting-Ip", "203.0.113.9")
	rw = httptest.NewRecorder()
	h.h.ServeHTTP(rw, r)
	if len(rw.Result().Cookies()) != 0 {
		t.Errorf("through the tunnel: a cookie")
	}
	if rw := ask(fresh, "ir.example.com", local); len(rw.Result().Cookies()) != 0 {
		t.Errorf("at the public Host: a cookie")
	}
	if rw := ask(fresh, "127.0.0.1:7810", local); rw.Code != 200 {
		t.Errorf("the code, unspent there: %d", rw.Code)
	}
}

// The secret is kept in the state dir (0600), the same after the web layer is opened again (the public
// address turned on: a cookie had before it still works), another once the file is gone.
func TestLocalSecretKept(t *testing.T) {
	dir := t.TempDir()
	a, err := loadLocalSecret(dir)
	if err != nil || len(a) != 64 {
		t.Fatalf("made: %q %v", a, err)
	}
	if fi, err := os.Stat(filepath.Join(dir, localFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("its file: %v %v", fi, err)
	}
	if b, _ := loadLocalSecret(dir); b != a {
		t.Fatal("not kept")
	}
	os.Remove(filepath.Join(dir, localFile))
	if b, _ := loadLocalSecret(dir); b == a {
		t.Fatal("the same after its file went")
	}
	// Local-only, then the public origin set: the web layer opened anew over the same state, the cookie
	// the window had before still this machine's.
	h := newHarness(t, "")
	before := h.w.LocalSecret()
	h.open(testOrigin)
	if h.w.LocalSecret() != before {
		t.Fatal("changed as the public origin was set")
	}
}
