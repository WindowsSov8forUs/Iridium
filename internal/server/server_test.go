package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store/storetest"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

func TestMain(m *testing.M) {
	if code, ok := testagent.Main(); ok {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func setup(t *testing.T) (*Server, config.Config, string) {
	t.Helper()
	return setupWith(t, nil)
}

// setupWith is setup with the session manager's options changed by edit first.
func setupWith(t *testing.T, edit func(*session.Options)) (*Server, config.Config, string) {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0o700)
	cfg := config.Default()
	cfg.Listen = "127.0.0.1:0"
	cfg.StateDir = filepath.Join(root, "state")
	cfg.Socket = filepath.Join(root, "run", "ir.sock")
	cfg.ClaudeHome = filepath.Join(root, "claude")
	cfg.Programs = testagent.Programs(t, bin)
	os.MkdirAll(cfg.StateDir, 0o700)
	st := storetest.Open(t, filepath.Join(cfg.StateDir, "iridium.db"))
	h := hub.New()
	l := &platform.Direct{}
	var srv *Server
	tag := func(id string) string { return srv.Tag(id) }
	o := session.Options{Config: cfg, Store: st, Hub: h, Launcher: l, Exe: os.Args[0], UnitPrefix: "iridium-test-", Logf: t.Logf, Poll: 10 * time.Millisecond, ReadEvery: 20 * time.Millisecond, Tag: tag, LoginHome: t.TempDir()}
	if edit != nil {
		edit(&o)
	}
	m, err := session.New(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		m.Close()
		testagent.KillAll(l, "iridium-test-")
	})
	work := filepath.Join(root, "work")
	os.MkdirAll(work, 0o700)
	srv = New(cfg, m, h, t.Logf)
	// Its home in the test's directory: the scratch folder made there, never in the user's.
	srv.Home = filepath.Join(root, "home")
	os.MkdirAll(srv.Home, 0o700)
	// The tests call agents by numbered names (claude2): Iridium gives none (testNames).
	srv.ch.GiveName = testNames(srv)
	// Testagent echoes replies without calling ir api PATCH need=...; dedicated tests opt in.
	srv.relay.RequireTurnMark = false
	t.Cleanup(srv.Close)
	// This machine's own ways in logged in as a person, as ir login and the page's 登录 do.
	logInHere(t, srv)
	return srv, cfg, work
}

func call(t *testing.T, c *http.Client, method, url string, body any, out any) int {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, r)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func TestGuard(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	h := s.Handler(false)
	for _, c := range []struct {
		method, host, origin string
		want                 int
	}{
		{"GET", "127.0.0.1:7810", "", 200},
		{"GET", "localhost:7810", "", 200},
		{"GET", "evil.example:7810", "", http.StatusMisdirectedRequest},
		{"POST", "127.0.0.1:7810", "http://evil.example", http.StatusForbidden},
		{"POST", "127.0.0.1:7810", "http://127.0.0.1:7810", http.StatusBadRequest}, // let through, then a bad body
	} {
		path := "/v1/internal/roles"
		req := httptest.NewRequest(c.method, "http://"+c.host+path, strings.NewReader("{"))
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != c.want {
			t.Errorf("%s %s origin %q: %d, want %d", c.method, c.host, c.origin, w.Code, c.want)
		}
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// testNames gives an agent a name as it joins, for the tests to call it by: its harness's name
// and a number where another has it (claude, claude2). Iridium gives none (docs/channels.md "称呼").
func testNames(s *Server) func(string, func(string) bool) string {
	return func(id string, taken func(string) bool) string {
		stem := "agent"
		if st, err := s.ss.State(id); err == nil && st.Agent != "" {
			stem = string(st.Agent)
		}
		nick := stem
		for i := 2; taken(nick); i++ {
			nick = fmt.Sprintf("%s%d", stem, i)
		}
		return nick
	}
}

// The local API can change the public origin and settings as soon as the
// listeners open. The local executor still connects to this instance.
func TestStartupConfig(t *testing.T) {
	t.Parallel()
	l := start(t)
	const origin = "https://ir.example.com"
	lang := "zh"
	var wg sync.WaitGroup
	wg.Go(func() {
		if code := l.do("socket", "PUT", "/v1/internal/settings", api.SettingsPatch{Lang: &lang}, nil); code != http.StatusOK {
			t.Errorf("settings: HTTP %d", code)
		}
	})
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: origin}, nil)
	wg.Wait()
	l.stop()
	if l.s.origin() != origin || l.s.m.Tuned().Lang != lang {
		t.Fatal("lost a configuration change during startup")
	}
	local, err := remote.ReadLocalExec(l.cfg.StatePath())
	if err != nil {
		t.Fatal(err)
	}
	if local.WS != remote.LocalExecWSURL(strings.TrimPrefix(l.base, "http://")) || !l.s.matchLocalExec(local.Token) {
		t.Fatal("local executor cannot connect to the running instance")
	}
}
