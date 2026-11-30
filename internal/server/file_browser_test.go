package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Web file browsing: list a folder, read a Range slice, honor the host guard, refuse app tokens.
func TestFileBrowserAccess(t *testing.T) {
	t.Parallel()
	l := start(t)
	const route = "/v1/internal/web/files"
	const name = "some notes.txt"
	path := filepath.Join(l.work, name)
	if err := os.WriteFile(path, []byte("preview content"), 0o600); err != nil {
		t.Fatal(err)
	}
	list := route + "?path=" + url.QueryEscape(l.work)
	content := route + "/content?path=" + url.QueryEscape(path)

	var listing api.DirListing
	l.want(http.StatusOK, "web", "GET", list, nil, &listing)
	if len(listing.Entries) != 1 || listing.Entries[0].Name != name || listing.Entries[0].Type != "file" {
		t.Fatalf("unexpected directory listing: %+v", listing)
	}
	var body string
	status := l.doWith("web", "GET", content, nil, &body, http.Header{"Range": {"bytes=0-6"}})
	if status != http.StatusPartialContent || body != "preview" {
		t.Fatalf("ranged preview: got %d, %q", status, body)
	}

	// The host file guard still applies, and an app token is refused.
	l.want(http.StatusForbidden, "web", "GET", route+"?path="+url.QueryEscape(l.cfg.StatePath()), nil, nil)
	private := filepath.Join(l.cfg.StatePath(), name)
	if err := os.WriteFile(private, []byte("private file"), 0o600); err != nil {
		t.Fatal(err)
	}
	l.want(http.StatusForbidden, "web", "GET", route+"/content?path="+url.QueryEscape(private), nil, nil)
	app := l.newApp("browse")
	l.want(http.StatusForbidden, app.Token, "GET", list, nil, nil)
	l.want(http.StatusForbidden, app.Token, "GET", content, nil, nil)
}

// Older executors omit open from fs.list.browser replies; treat a successful listing as open.
func TestFileBrowserLegacyReply(t *testing.T) {
	t.Parallel()
	hub := &remote.Hub{Logf: t.Logf}
	l := startWith(t, func(s *Server, _ config.Config, _ string) { s.Remote = hub })
	const machine, home = "legacy", "/shared"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.Serve(w, r, machine, machine)
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	conn := wire.NewConn(ws)
	t.Cleanup(func() { conn.Close() })
	conn.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method != "fs.list.browser" {
			return nil, &wire.Error{Code: wire.CodeUnsupported, Message: method}
		}
		return wire.ListReply{Entries: []wire.Entry{{Name: "project", Type: "dir"}}}, nil
	}
	go conn.Run(t.Context())
	if err := conn.Call(ctx, "hello", wire.Hello{Protocol: wire.Protocol, Home: home, Sep: "/"}, nil); err != nil {
		t.Fatal(err)
	}
	for {
		if _, ok := hub.Machine(machine).Hello(); ok {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("the executor did not connect")
		case <-time.After(10 * time.Millisecond):
		}
	}
	var listing api.DirListing
	l.want(http.StatusOK, "web", http.MethodGet, "/v1/internal/web/files?machine="+machine, nil, &listing)
	if !listing.Open || listing.Path != home || len(listing.Entries) != 1 || listing.Entries[0].Name != "project" {
		t.Fatalf("legacy listing: %+v", listing)
	}
}

// A login can browse folders within both its scope and the computer's shared roots.
// A grant at one computer does not grant the same path at another.
func TestFileBrowserScope(t *testing.T) {
	t.Parallel()
	const name = "note.txt"
	const content = "preview content"
	hub := &remote.Hub{}
	l := startWith(t, func(s *Server, _ config.Config, _ string) { s.Remote = hub; s.WatchMachines() })
	here := filepath.Join(l.work, "here")
	hostBranch := filepath.Join(l.work, "host-branch")
	first, second := filepath.Join(hostBranch, "first"), filepath.Join(hostBranch, "second")
	hiddenRoot := filepath.Join(l.work, ".hidden-root")
	shared := filepath.Join(l.work, "shared")
	there := filepath.Join(shared, "there")
	sibling := filepath.Join(shared, "sibling")
	remoteBranch := filepath.Join(l.work, "remote-branch")
	remoteProject := filepath.Join(remoteBranch, "project")
	ungranted := filepath.Join(l.work, "no-login-grant")
	denied := filepath.Join(l.work, "denied")
	for _, dir := range []string{here, first, second, hiddenRoot, there, sibling, remoteProject, ungranted, denied} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(l.work, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	tok := l.newApp("pc")
	exe, err := executor.New(executor.Options{
		URL:   "ws" + strings.TrimPrefix(l.base, "http") + "/v1/internal/exec",
		Token: tok.Token, State: t.TempDir(), Roots: []string{shared, remoteProject, ungranted, hiddenRoot, denied},
		Deny: []string{denied}, Logf: t.Logf,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = exe.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; exe.Close() })
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, ok := hub.Machine(tok.App.ID).Hello(); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no executor")
		}
	}

	login, err := l.s.gate().CreateWebLogin("files-guest")
	if err != nil {
		t.Fatal(err)
	}
	// Basic, with no channels: the files are not for it.
	basic := caller{Identity: gate.Identity{App: gate.WebApp, Login: login.ID}}
	if _, err := l.s.browserScope(basic, gate.HostID); err == nil {
		t.Fatal("a basic login browses the files")
	}
	if _, err := l.s.st.SetLoginClass(login.ID, store.ClassTrusted); err != nil {
		t.Fatal(err)
	}
	l.s.trustChanged(login.ID)
	c := caller{Identity: gate.Identity{App: gate.WebApp, Login: login.ID}}
	mux := http.NewServeMux()
	l.s.fileRoutes(mux, false)
	req := func(t *testing.T, route, machine, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		raw := "/v1/internal/web/files" + route + "?" + url.Values{"machine": {machine}, "path": {path}}.Encode()
		r := httptest.NewRequest(http.MethodGet, raw, nil)
		if route == "/content" {
			r.Header.Set("Range", "bytes=0-6")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, c)))
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d (%s)", raw, w.Code, want, w.Body)
		}
		return w
	}
	// Trusted: the host's folders, any (no scope); another computer's, its shared roots alone.
	for machine, dir := range map[string]string{"": here, "pc": there} {
		w := req(t, "", machine, dir, http.StatusOK)
		var list api.DirListing
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatalf("listing at %q: %v", machine, err)
		}
		if !list.Open || filepath.FromSlash(list.Path) != dir || len(list.Entries) != 1 || list.Entries[0].Name != name {
			t.Fatalf("folder at %q: %+v, want %s with %s", machine, list, dir, name)
		}
		if w := req(t, "/content", machine, filepath.Join(dir, name), http.StatusPartialContent); w.Body.String() != content[:7] {
			t.Fatalf("preview at %q: %q", machine, w.Body)
		}
	}
	req(t, "", "", there, http.StatusOK)
	req(t, "", "", first, http.StatusOK)
	req(t, "/content", "", filepath.Join(l.work, name), http.StatusPartialContent)
	req(t, "", "pc", remoteProject, http.StatusOK)
	for _, machine := range []string{"", "pc"} {
		req(t, "", machine, hiddenRoot, http.StatusForbidden)
	}
	req(t, "/content", "pc", filepath.Join(l.work, name), http.StatusForbidden)
	req(t, "", "pc", denied, http.StatusForbidden)
	req(t, "", "pc", here, http.StatusForbidden) // The computer does not share it.
	req(t, "/content", "pc", filepath.Join(sibling, name), http.StatusPartialContent)
	req(t, "", "pc", there+string(filepath.Separator)+".."+string(filepath.Separator)+"sibling", http.StatusOK)
	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(there, "linked")
		if err := os.Symlink(here, link); err != nil { // out of what the computer shares
			t.Skipf("no directory links: %v", err)
		}
		req(t, "", "pc", link, http.StatusForbidden)
		req(t, "/content", "pc", filepath.Join(link, name), http.StatusForbidden)
	})
	t.Run("hidden paths", func(t *testing.T) {
		for machine, root := range map[string]string{"": here, "pc": there} {
			dir := filepath.Join(root, "project")
			dot := filepath.Join(dir, ".hidden")
			if err := os.MkdirAll(dot, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dot, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			dotFile := filepath.Join(dir, ".private")
			if err := os.WriteFile(dotFile, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			w := req(t, "", machine, dir, http.StatusOK)
			var list api.DirListing
			if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
				t.Fatal(err)
			}
			for _, entry := range list.Entries {
				if entry.Name == filepath.Base(dot) || entry.Name == filepath.Base(dotFile) {
					t.Errorf("browser at %q listed hidden entry %q", machine, entry.Name)
				}
			}
			req(t, "", machine, dot, http.StatusForbidden)
			req(t, "/content", machine, filepath.Join(dot, name), http.StatusForbidden)
			req(t, "/content", machine, dotFile, http.StatusForbidden)
			t.Run("alias "+dir, func(t *testing.T) {
				link := filepath.Join(dir, "alias")
				if err := os.Symlink(dot, link); err != nil {
					t.Skipf("no directory links: %v", err)
				}
				req(t, "", machine, link, http.StatusForbidden)
				req(t, "/content", machine, filepath.Join(link, name), http.StatusForbidden)
			})
		}
		// Other executor callers retain their own permissions.
		if _, err := hub.Machine(tok.App.ID).ReadAt(ctx, filepath.Join(there, "project", ".hidden", name), 0, 1); err != nil {
			t.Fatalf("ordinary executor read: %v", err)
		}
	})
}
