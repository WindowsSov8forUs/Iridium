package desktop

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"

	"github.com/kumoSleeping/iridium/internal/api"
)

// The window of this computer's Iridium gets its local window's cookie from the daemon's socket,
// set for its host, once; another Iridium's page gets nothing (otae-c, 2026-12-01).
func TestLocalCookie(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("IR_APP_CONFIG", filepath.Join(dir, "app.json"))
	// The daemon's socket, answering as the daemon does to its host's own ir.
	sock := filepath.Join(dir, "ir.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("no unix socket here: %v", err)
	}
	asked := 0
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/internal/public/local" {
			http.NotFound(w, r)
			return
		}
		asked++
		json.NewEncoder(w).Encode(api.LocalWindow{Link: "http://127.0.0.1:7810/_ir/local?code=x", Cookie: "ir_local", CookieValue: "s3cret"})
	}))
	srv.Listener = ln
	srv.Start()
	defer srv.Close()
	cfgPath := filepath.Join(dir, "config.json")
	os.WriteFile(cfgPath, []byte(`{"socket": "`+filepath.ToSlash(sock)+`"}`), 0o600)
	t.Setenv("IRIDIUM_CONFIG", cfgPath)

	localCookies.mu.Lock()
	localCookies.set = nil
	localCookies.mu.Unlock()
	t.Cleanup(func() {
		localCookies.mu.Lock()
		localCookies.set = nil
		localCookies.mu.Unlock()
	})
	var set []mygo.Cookie
	was := setCookie
	setCookie = func(c mygo.Cookie) error { set = append(set, c); return nil }
	defer func() { setCookie = was }()
	if _, err := updateConfig(func(c *Config) { c.setLocal("http://127.0.0.1:7810", true); c.add("https://ir.example.com") }); err != nil {
		t.Fatal(err)
	}
	logf := func(string, ...any) {}
	if localCookie("https://ir.example.com", logf) || asked != 0 {
		t.Fatal("another Iridium's page asked for it")
	}
	if !localCookie("http://127.0.0.1:7810", logf) || len(set) != 1 {
		t.Fatalf("this computer's: %v", set)
	}
	c := set[0]
	if c.Name != "ir_local" || c.Value != "s3cret" || c.Domain != "127.0.0.1" || c.Path != "/" || !c.HTTPOnly || c.Secure || c.SameSite != mygo.CookieSameSiteStrict || c.Expires.IsZero() {
		t.Fatalf("the cookie: %+v", c)
	}
	// Again with the same value: not set again, its pages not loaded again.
	if localCookie("http://127.0.0.1:7810", logf) || len(set) != 1 {
		t.Fatalf("again: %v", set)
	}
	if _, err := localWindowAsk(context.Background()); err != nil {
		t.Fatal(err)
	}
}
