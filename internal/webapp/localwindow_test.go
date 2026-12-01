package webapp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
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

	// The window on loopback with its cookie is this machine's, a public origin or not.
	if rw := do("GET", "127.0.0.1:7810", local, nil, "/v1/x", cookie); !isHost(rw) {
		t.Fatalf("window: %d %s", rw.Code, rw.Body)
	}
	if rw := do("GET", "localhost:7810", "[::1]:50000", nil, "/_ir/api/session", cookie); rw.Code != 200 || !strings.Contains(rw.Body.String(), `"local":true`) {
		t.Fatalf("session: %d %s", rw.Code, rw.Body)
	}
	// Without it, or with another value: not the host; its health and the open paths as anyone's.
	for name, rw := range map[string]*httptest.ResponseRecorder{
		"no cookie":     do("GET", "127.0.0.1:7810", local, nil, "/v1/x"),
		"forged cookie": do("GET", "127.0.0.1:7810", local, nil, "/v1/x", &http.Cookie{Name: LocalCookie, Value: strings.Repeat("0", 64)}),
		"empty cookie":  do("GET", "127.0.0.1:7810", local, nil, "/v1/x", &http.Cookie{Name: LocalCookie, Value: ""}),
	} {
		if isHost(rw) || rw.Code != http.StatusMisdirectedRequest {
			t.Errorf("%s: %d %s", name, rw.Code, rw.Body)
		}
	}
	if rw := do("GET", "127.0.0.1:7810", local, nil, "/_ir/health"); rw.Code != 200 {
		t.Errorf("health, no cookie: %d", rw.Code)
	}
	if rw := do("GET", "127.0.0.1:7810", local, map[string]string{"Accept": "text/html"}, "/"); rw.Code != http.StatusMisdirectedRequest || !strings.Contains(rw.Body.String(), "ir public") {
		t.Errorf("a page, no cookie: %d %s", rw.Code, rw.Body)
	}
	// Through the tunnel (forwarded), from elsewhere, or with the public Host: not the host, the
	// cookie or not.
	for name, rw := range map[string]*httptest.ResponseRecorder{
		"forwarded":   do("GET", "127.0.0.1:7810", local, map[string]string{"Cf-Connecting-IP": "203.0.113.9"}, "/v1/x", cookie),
		"x-forwarded": do("GET", "127.0.0.1:7810", local, map[string]string{"X-Forwarded-For": "203.0.113.9"}, "/v1/x", cookie),
		"far peer":    do("GET", "127.0.0.1:7810", "192.0.2.4:50000", nil, "/v1/x", cookie),
		"public host": do("GET", "ir.example.com", local, nil, "/v1/x", cookie),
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
	if rw := do("POST", "127.0.0.1:7810", local, map[string]string{"Origin": "http://127.0.0.1:7810", "Sec-Fetch-Site": "same-origin"}, "/v1/x", cookie); !isHost(rw) {
		t.Errorf("same origin: %d %s", rw.Code, rw.Body)
	}
	// The events' websocket the same: the window's with the cookie, not without.
	ws := map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Origin": "http://127.0.0.1:7810", "Sec-Fetch-Site": "same-origin"}
	if rw := do("GET", "127.0.0.1:7810", local, ws, "/v1/x", cookie); !isHost(rw) {
		t.Errorf("websocket with the cookie: %d %s", rw.Code, rw.Body)
	}
	if rw := do("GET", "127.0.0.1:7810", local, ws, "/v1/x"); isHost(rw) {
		t.Errorf("websocket without it: the host")
	}
}

// Public off: the local-only mode as ever, no cookie needed.
func TestLocalModeNoCookie(t *testing.T) {
	h := newHarness(t, "")
	r := httptest.NewRequest("GET", "/v1/x", nil)
	r.Host, r.RemoteAddr = "127.0.0.1:7810", "127.0.0.1:50000"
	rw := httptest.NewRecorder()
	h.h.ServeHTTP(rw, r)
	var a appReply
	if rw.Code != 200 || json.Unmarshal(rw.Body.Bytes(), &a) != nil || !a.Host {
		t.Fatalf("local-only: %d %s", rw.Code, rw.Body)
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

// The secret is kept in the state dir (0600), the same after ir_web is opened again (the public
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
	// Local-only, then the public origin set: ir_web opened anew over the same state, the cookie
	// the window had before still this machine's.
	h := newHarness(t, "")
	before := h.w.LocalSecret()
	h.open(testOrigin)
	if h.w.LocalSecret() != before {
		t.Fatal("changed as the public origin was set")
	}
}

// forwarder runs a pass-through TCP forwarder on 127.0.0.1 to back (socat, ssh -R or -L, frp or
// rathole in TCP mode, HAProxy without forwardfor): what the client wrote goes on as it is, from
// 127.0.0.1. ask sends a GET through it with host and the cookie, if any.
func forwarder(t *testing.T, back string) (ask func(host, path string, cookie *http.Cookie) (int, string, []*http.Cookie)) {
	t.Helper()
	fwd, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fwd.Close() })
	go func() {
		for {
			in, err := fwd.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", back)
			if err != nil {
				in.Close()
				continue
			}
			go func() { io.Copy(out, in); out.Close() }()
			go func() { io.Copy(in, out); in.Close() }()
		}
	}()
	return func(host, path string, cookie *http.Cookie) (int, string, []*http.Cookie) {
		c, err := net.Dial("tcp", fwd.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		extra := ""
		if cookie != nil {
			extra = "Cookie: " + cookie.Name + "=" + cookie.Value + "\r\n"
		}
		fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\n%sConnection: close\r\n\r\n", path, host, extra)
		resp, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), resp.Cookies()
	}
}

// The hole a pass-through forwarder made (otae-c, 2026-12-01): through it, someone outside writing
// a loopback Host is not this machine, with no cookie or a forged one; the public address's check
// still sees the honest request as from outside, and one with a loopback Host as not (the Flow
// refuses such a forwarder: flow.go). The same shape with the real cookie, as ssh -L by this
// machine's user is: this machine.
func TestForwarderNotHost(t *testing.T) {
	h := newHarness(t, testOrigin)
	h.probe = "tok1"
	srv := httptest.NewServer(h.h)
	defer srv.Close()
	ask := forwarder(t, strings.TrimPrefix(srv.URL, "http://"))
	isHost := func(code int, body string) bool {
		var a appReply
		return code == 200 && json.Unmarshal([]byte(body), &a) == nil && a.Host
	}
	outside := func(host string) bool {
		code, body, _ := ask(host, "/_ir/health?probe=tok1", nil)
		var got health
		json.Unmarshal([]byte(body), &got)
		if code != 200 || got.Probe != "tok1" {
			t.Fatalf("the check by %s: %d %s", host, code, body)
		}
		return got.Outside
	}
	if !outside("ir.example.com") || outside("127.0.0.1") {
		t.Fatal("the check through a forwarder: the public Host from outside, loopback's not")
	}
	for name, c := range map[string]*http.Cookie{"no cookie": nil, "forged": {Name: LocalCookie, Value: strings.Repeat("f", 64)}} {
		if code, body, _ := ask("127.0.0.1", "/v1/x", c); isHost(code, body) {
			t.Errorf("%s: an outside request through the forwarder is the host: %d %s", name, code, body)
		}
	}
	// This machine's user, through ssh -L: a code from ir on this machine, then the cookie.
	code, _, got := ask("127.0.0.1:7810", LocalPath+"?code="+h.w.LocalCode(), nil)
	if code != 200 || len(got) != 1 {
		t.Fatalf("the code through ssh -L: %d %v", code, got)
	}
	if code, body, _ := ask("127.0.0.1:7810", "/v1/x", got[0]); !isHost(code, body) {
		t.Errorf("with the cookie through ssh -L: %d %s", code, body)
	}
}
