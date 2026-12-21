package desktop

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// A live page may be slow to settle, especially when someone is signing in.
func TestPaneRecovery(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_ir/health" {
			t.Errorf("unexpected probe: %s", r.URL.Path)
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	p := &pane{name: "p"}
	for _, path := range []string{"/#/s/chat", "/_ir/login", "/_ir/join", "/_ir/app", "/_ir/bind"} {
		if p.dead(srv.URL, srv.URL+path) {
			t.Fatalf("reloaded %s", path)
		}
	}
	if !p.dead(srv.URL, "chrome-error://chromewebdata/") || !p.dead(srv.URL, "about:blank") {
		t.Fatal("missed browser error page")
	}
	target := srv.URL + "/?theme=dark&keep=1#/s/chat"
	m := &mainWin{panes: map[string]*pane{srv.URL: p}, lastURL: map[string]string{srv.URL: target}}
	u := &ui{shows: map[string]string{p.name: srv.URL}, mains: []*mainWin{m}}
	defer func() { u.mu.Lock(); p.stopRecovery(); u.mu.Unlock() }()
	for _, empty := range []bool{false, true} {
		old := p.loads.Load()
		u.paneFailed(p, srv.URL, empty)
		n := p.loads.Load()
		u.paintLoad(p, old, false)
		if !p.dead(srv.URL, target) || !p.stuck.Load() {
			t.Fatal("a stale paint hid the failed load")
		}
		var got string
		u.probePane(p, srv.URL, n, func(raw string) error { got = raw; return nil })
		if cleanPaneURL(got, srv.URL+"/") != srv.URL+"/?keep=1#/s/chat" || !p.loading.Load() || p.stuck.Load() {
			t.Fatalf("recovery: %q", got)
		}
		if empty {
			u.painted(p)
		} else {
			u.paintLoad(p, p.loads.Load(), false)
		}
		if p.recoverFails != 0 {
			t.Fatal("successful load kept the previous retry delay")
		}
		if p.dead(srv.URL, target) || p.loading.Load() {
			t.Fatal("page still covered")
		}
	}
	u.paneFailed(p, srv.URL, false)
	n := p.loads.Load()
	u.painted(p)
	u.probePane(p, srv.URL, n, func(string) error { t.Fatal("replaced a recovered page"); return nil })
}
