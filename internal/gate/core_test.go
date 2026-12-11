package gate

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// The core knows a request by its TOKEN alone: a cookie (the web layer's or any) is no one's, refused
// unless the path is open; the host only through AsHost, which nothing on the wire can set.
func TestCoreIsTokenOnly(t *testing.T) {
	st, err := OpenJSONStore(filepath.Join(t.TempDir(), "gate.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := New(Config{Self: testSelf, Store: st, Open: func(r *http.Request) bool { return r.URL.Path == "/v1/internal/pair" }})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	_, tok, err := g.CreateApp("bot", "")
	if err != nil {
		t.Fatal(err)
	}
	var seen *Identity
	h := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := FromContext(r.Context())
		if ok {
			seen = &id
		}
	}))
	do := func(path string, set func(*http.Request)) int {
		seen = nil
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "127.0.0.1:1"
		set(r)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	cookie := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "__Host-ir", Value: NewSecret()}) }
	if code := do("/v1/internal/me", cookie); code != http.StatusUnauthorized || seen != nil {
		t.Errorf("a cookie alone: %d %+v", code, seen)
	}
	if code := do("/v1/internal/me", func(*http.Request) {}); code != http.StatusUnauthorized {
		t.Errorf("nothing: %d", code)
	}
	// Satori's headers name a login; alone they are no one.
	if code := do("/v1/internal/me", func(r *http.Request) {
		r.Header.Set("Satori-Platform", testSelf)
		r.Header.Set("Satori-User-ID", "someone")
	}); code != http.StatusUnauthorized {
		t.Errorf("Satori headers alone: %d", code)
	}
	if code := do("/v1/internal/pair", cookie); code != 200 || seen != nil {
		t.Errorf("an open path with a cookie: %d %+v", code, seen)
	}
	if code := do("/v1/internal/me", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok) }); code != 200 || seen == nil || seen.Name != "bot" || seen.Host() {
		t.Errorf("the app's TOKEN: %d %+v", code, seen)
	}
	r := httptest.NewRequest("GET", "/v1/internal/me", nil)
	h.ServeHTTP(httptest.NewRecorder(), AsHost(r))
	if seen == nil || !seen.Host() {
		t.Errorf("AsHost: %+v", seen)
	}
	// The web layer's own TOKEN is a built-in app's: it is let in, never listed, found or removed.
	webTok := "ir_" + NewSecret()
	if err := g.SetAppToken(testSelf, webTok); err != nil {
		t.Fatal(err)
	}
	if code := do("/v1/internal/me", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+webTok) }); code != 200 || seen == nil || seen.App != testSelf || seen.Web() {
		t.Errorf("ir_web's TOKEN: %d %+v", code, seen)
	}
	for _, e := range g.Access().Endpoints {
		if e.ID == testSelf {
			t.Error("ir_web listed")
		}
	}
	if _, ok := g.ByToken(webTok); ok {
		t.Error("ir_web found by its TOKEN (Satori's IDENTIFY)")
	}
	if err := g.Revoke(testSelf); err != ErrBuiltIn {
		t.Errorf("removed ir_web: %v", err)
	}
	if _, err := g.UpdateProfile(testSelf, Profile{Name: new(string)}); err != ErrNotFound {
		t.Errorf("ir_web's profile: %v", err)
	}
}

// No lockout for failures (kumo, 2026-11-18): a client that keeps failing is told 401 each time,
// so one whose TOKEN was revoked learns it; a good TOKEN from the same address passes, on a
// request and in a stream's IDENTIFY.
func TestBadTokensNeverLock(t *testing.T) {
	st, err := OpenJSONStore(filepath.Join(t.TempDir(), "gate.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := New(Config{Self: testSelf, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	_, tok, err := g.CreateApp("bot", "")
	if err != nil {
		t.Fatal(err)
	}
	h := g.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	do := func(token string) int {
		r := httptest.NewRequest("GET", "/v1/internal/me", nil)
		r.RemoteAddr = "198.51.100.7:1"
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	bad := "ir_" + NewSecret()
	for i := 0; i < 30; i++ {
		if code := do(bad); code != http.StatusUnauthorized {
			t.Fatalf("bad token %d: %d", i, code)
		}
	}
	if code := do(tok); code != http.StatusOK {
		t.Fatalf("good token after the bad ones: %d", code)
	}
	r := httptest.NewRequest("GET", "/v1/events", nil)
	r.RemoteAddr = "198.51.100.7:1"
	if _, ok := g.ByTokenFrom(r, tok); !ok {
		t.Fatal("good token in a stream after the bad ones")
	}
	if _, ok := g.ByTokenFrom(r, bad); ok {
		t.Fatal("bad token in a stream")
	}
}

// testSelf is the node ID of the gates the tests make (Config.Self).
const testSelf = "selfselfselfself"

// Another Iridium is an app by its node ID (CreateAppID): paired again, the same app, its TOKEN
// renewed; an ID this node, a login of it, or an app of another kind has is refused.
func TestCreateAppID(t *testing.T) {
	st, err := OpenJSONStore(filepath.Join(t.TempDir(), "gate.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := New(Config{Self: testSelf, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	const node = "nodenodenodenode"
	info, tok, err := g.CreateAppID(node, "Bee", TypeIridium)
	if err != nil || info.ID != node || info.Name != "Bee" || tok == "" {
		t.Fatalf("made: %+v %v", info, err)
	}
	again, tok2, err := g.CreateAppID(node, "Bee", TypeIridium)
	if err != nil || again.ID != node || tok2 == "" || tok2 == tok {
		t.Fatalf("again: %+v %v", again, err)
	}
	if _, ok := g.ByToken(tok); ok {
		t.Error("its old TOKEN still taken")
	}
	if e, ok := g.ByToken(tok2); !ok || e.ID != node {
		t.Errorf("its new TOKEN: %+v %v", e, ok)
	}
	if n := len(g.Access().Endpoints); n != 1 {
		t.Errorf("%d apps, not one", n)
	}
	bot, _, err := g.CreateApp("bot", "")
	if err != nil {
		t.Fatal(err)
	}
	login, err := g.CreateWebLogin("kumo")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ id, typ string }{{bot.ID, TypeIridium}, {login.ID, TypeIridium}, {testSelf, TypeIridium}, {node, ""}, {"a/b", TypeIridium}} {
		if _, _, err := g.CreateAppID(c.id, "x", c.typ); !errors.Is(err, ErrIDTaken) {
			t.Errorf("%q (%q): %v", c.id, c.typ, err)
		}
	}
}
