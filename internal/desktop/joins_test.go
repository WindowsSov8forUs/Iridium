package desktop

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// This computer's own Iridium is never joined to itself: refused, said why (test instance,
// 2026-12-07: joined at its own address, it said only 未接入).
func TestJoinOwnRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("IR_APP_CONFIG", t.TempDir()+"/app.json")
	cfg := filepath.Join(home, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"listen":"127.0.0.1:7899"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IRIDIUM_CONFIG", cfg)
	if err := Join(Terms{Addrs: []string{"http://127.0.0.1:7899"}}); !errors.Is(err, ErrOwn) {
		t.Fatalf("own address: %v", err)
	}
	if err := Join(Terms{Addrs: []string{"https://other.example"}}); err != nil {
		t.Fatalf("another: %v", err)
	}
}

// A join run again keeps what it is not given (a rename widened its folders to all, test
// instance, 2026-12-07); what it is given replaces.
func TestJoinAgainKeepsUnset(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("IR_APP_CONFIG", t.TempDir()+"/app.json")
	t.Setenv("IRIDIUM_CONFIG", filepath.Join(home, "none.json"))
	const a = "https://other.example"
	all := []string{"roots", "shell", "proxy"}
	if err := Join(Terms{Addrs: []string{a}, Roots: []string{"/tmp"}, NoShell: true, Unset: []string{"proxy"}}); err != nil {
		t.Fatal(err)
	}
	if err := Join(Terms{Addrs: []string{a}, Name: "box", Unset: all}); err != nil {
		t.Fatal(err)
	}
	c, _ := loadConfig()
	if e := c.server(a); e == nil || !slices.Equal(e.Roots, []string{"/tmp"}) || !e.NoShell || e.Computer != "box" {
		t.Fatalf("kept: %+v", e)
	}
	if err := Join(Terms{Addrs: []string{a}, Unset: []string{"shell", "proxy"}}); err != nil {
		t.Fatal(err)
	}
	if c, _ := loadConfig(); len(c.server(a).Roots) != 0 || !c.server(a).NoShell {
		t.Fatalf("roots given (all): %+v", c.server(a))
	}
}

func TestApplyWidenedCUPreservesRootsOnDisable(t *testing.T) {
	s := Server{URL: "https://ir.kumo.ltd", Off: false, NoShell: false, Roots: []string{"/Users/kumo/work"}}
	applyWidenedCU(&s, false, false, []string{"/tmp/join/k1/no-fs"})
	if !s.Off {
		t.Fatal("expected s.Off=true after disabling files")
	}
	if s.NoShell {
		t.Fatal("expected s.NoShell preserved as false")
	}
	if len(s.Roots) != 1 || s.Roots[0] != "/Users/kumo/work" {
		t.Fatalf("expected s.Roots preserved as [/Users/kumo/work], got %v", s.Roots)
	}
	applyWidenedCU(&s, true, false, []string{"/Users/kumo/work"})
	if s.Off || s.NoShell || len(s.Roots) != 1 || s.Roots[0] != "/Users/kumo/work" {
		t.Fatalf("unexpected state after reopen: %+v", s)
	}
}


// End-to-end test using real desktop Joins + app.json + applyWidenedCU + remote.Hub on a
// non-standby device (Standby=false):
// 1. Turning off files keeps the device online in 0-privilege standby (never drops offline).
// 2. Editing app.json while closed (new folder list, files-only without shell) and restarting
//    Joins restores the LIVE new folder list and shell=false on reopen.
// 3. Hello.Link reflects the desktop app's own Link toggle (offersAgents), not server peering.
// 4. ShellModOff in app.json reports Hello.ShellModOff and rejects web Files/Shell grants.
func TestDesktopJoinsGrantFilesEndToEnd(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_STATE_HOME", "LOCALAPPDATA"} {
		t.Setenv(k, home)
	}
	t.Setenv("IR_APP_CONFIG", filepath.Join(home, "app.json"))
	t.Setenv("IRIDIUM_CONFIG", filepath.Join(home, "none.json"))

	hub := &remote.Hub{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/internal/exec" {
			hub.Serve(w, r, "pc1", "macbook")
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	base, err := join.BaseDir()
	if err != nil {
		t.Fatal(err)
	}
	tokDir := filepath.Join(base, "tokens")
	if err := os.MkdirAll(tokDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tokDir, join.Key(srv.URL)), []byte("test-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	dirA, dirB := t.TempDir(), t.TempDir()
	// Start as a pre-standby device: Standby=false, LoggedIn=false, Off=false, Roots=[dirA], Link=false.
	cfg, err := updateConfig(func(c *Config) {
		c.Servers = []Server{{
			URL:     srv.URL,
			Off:     false,
			NoShell: false,
			Roots:   []string{dirA},
			CU:      false,
			Link:    false,
			Standby: false,
		}}
	})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var asked [][]executor.Item
	var watching sync.WaitGroup
	makeJoins := func() *Joins {
		j := &Joins{Settings: true}
		j.AskEach = func(_ context.Context, _ string, _ string, items []executor.Item) []bool {
			mu.Lock()
			asked = append(asked, slices.Clone(items))
			mu.Unlock()
			yes := make([]bool, len(items))
			for i := range yes {
				yes[i] = true
			}
			return yes
		}
		j.WidenedCU = func(server string, shell, cu bool, roots []string) {
			_, err := updateConfig(func(c *Config) {
				if s := c.server(server); s != nil {
					applyWidenedCU(s, shell, cu, roots)
				}
			})
			if err == nil {
				// Mirror runtime.go's async config watcher: read latest app.json after RPC finishes.
				watching.Go(func() {
					time.Sleep(25 * time.Millisecond)
					if latest, err := loadConfig(); err == nil {
						j.Sync(latest)
					}
				})
			}
		}
		return j
	}

	waitHello := func(cond func(wire.Hello) bool) wire.Hello {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if mc := hub.Find("pc1"); mc != nil {
				if hi, ok := mc.Hello(); ok && cond(*hi) {
					return *hi
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("timed out waiting for expected executor hello")
		return wire.Hello{}
	}

	j1 := makeJoins()
	j1.Sync(cfg)

	hi := waitHello(func(h wire.Hello) bool {
		return h.ShellOn() && slices.Equal(h.Roots, []string{dirA})
	})
	if !slices.Contains(hi.Caps, wire.CapGrantFiles) {
		t.Fatalf("desktop Joins must advertise CapGrantFiles, got %v", hi.Caps)
	}
	if hi.Link == nil || *hi.Link {
		t.Fatalf("Link is off, expected Hello.Link=false, got %v", hi.Link)
	}

	// 1. Close files via web grant on a non-standby device: must stay online in standby.
	no, yes := false, true
	g1, err := hub.Find("pc1").Grant(context.Background(), wire.GrantParams{Files: &no})
	if err != nil {
		t.Fatalf("grant files=false: %v", err)
	}
	if g1.Shell || !executor.IsNoFSRoots(g1.Roots) {
		t.Fatalf("expected shell=false + no-fs after files=false, got %+v", g1)
	}
	time.Sleep(150 * time.Millisecond)
	curHello, online := hub.Find("pc1").Hello()
	if !online || curHello.ShellOn() || !executor.IsNoFSRoots(curHello.Roots) {
		t.Fatalf("non-standby device must stay online in 0-privilege standby after files=false, online=%v hello=%+v", online, curHello)
	}
	// app.json preserves original dirA and NoShell=false while setting Off=true, Standby=true, KeepAlive=true.
	saved, _ := loadConfig()
	if s := saved.server(srv.URL); s == nil || !s.Off || !s.Standby || !s.KeepAlive || s.NoShell || !slices.Equal(s.Roots, []string{dirA}) {
		t.Fatalf("unexpected app.json after files=false: %+v", s)
	}
	// While closed in standby, Joined() still includes this server AND full-replace (Only=true)
	// folder edits are rejected without overwriting app.json's saved dirA / NoShell=false.
	if !slices.Contains(Joined(), srv.URL) {
		t.Fatalf("expected standby server in Joined(), got %v", Joined())
	}
	if _, err := hub.Find("pc1").Grant(context.Background(), wire.GrantParams{Roots: []string{curHello.Roots[0], dirB}, Only: true}); !wire.IsCode(err, wire.CodeDenied) {
		t.Fatalf("expected denied Only=true folder replace while files closed, got %v", err)
	}
	savedAfter, _ := loadConfig()
	if s := savedAfter.server(srv.URL); s == nil || !s.Off || s.NoShell || !slices.Equal(s.Roots, []string{dirA}) {
		t.Fatalf("rejected grants while closed must not mutate app.json: %+v", s)
	}

	// 1b. Additive Agent request for Shell=true on standby prompts ONLY ItemShell and succeeds
	// without writing no-fs into app.json.
	mu.Lock()
	asked = nil
	mu.Unlock()
	gShell, err := hub.Find("pc1").Grant(context.Background(), wire.GrantParams{Shell: &yes})
	if err != nil || !gShell.Shell {
		t.Fatalf("additive Shell grant on standby must succeed, got %+v err=%v", gShell, err)
	}
	mu.Lock()
	if len(asked) != 1 || len(asked[0]) != 1 || asked[0][0].Kind != executor.ItemShell {
		t.Fatalf("standby Shell grant must prompt ONLY [ItemShell], got %+v", asked)
	}
	mu.Unlock()
	waitHello(func(h wire.Hello) bool {
		return h.ShellOn() && slices.Equal(h.Roots, []string{dirA})
	})
	savedShell, _ := loadConfig()
	if s := savedShell.server(srv.URL); s == nil || s.Off || s.NoShell || !slices.Equal(s.Roots, []string{dirA}) {
		t.Fatalf("standby Shell grant must preserve dirA without no-fs: %+v", s)
	}

	// 1c. Close files again and send an additive folder-only grant (Roots=[dirB], no Shell):
	// must prompt ONLY [ItemFolder(dirB)] (no unrequested Shell, no unrequested dirA) and open ONLY [dirB]!
	if _, err := hub.Find("pc1").Grant(context.Background(), wire.GrantParams{Files: &no}); err != nil {
		t.Fatalf("re-close files: %v", err)
	}
	waitHello(func(h wire.Hello) bool {
		return !h.ShellOn() && executor.IsNoFSRoots(h.Roots)
	})
	mu.Lock()
	asked = nil
	mu.Unlock()
	gDir, err := hub.Find("pc1").Grant(context.Background(), wire.GrantParams{Roots: []string{dirB}})
	if err != nil || gDir.Shell || !slices.Equal(gDir.Roots, []string{dirB}) {
		t.Fatalf("additive folder-only grant on standby must open ONLY [dirB] with shell=false, got %+v err=%v", gDir, err)
	}
	mu.Lock()
	if len(asked) != 1 || len(asked[0]) != 1 || asked[0][0].Kind != executor.ItemFolder || asked[0][0].Value != dirB {
		t.Fatalf("standby folder-only grant must prompt ONLY [ItemFolder(dirB)], got %+v", asked)
	}
	mu.Unlock()
	waitHello(func(h wire.Hello) bool {
		return !h.ShellOn() && slices.Equal(h.Roots, []string{dirB})
	})

	// Close files back to standby before step 2's offline edit + restart test (reset asked log).
	if _, err := hub.Find("pc1").Grant(context.Background(), wire.GrantParams{Files: &no}); err != nil {
		t.Fatalf("close files before step 2: %v", err)
	}
	waitHello(func(h wire.Hello) bool {
		return !h.ShellOn() && executor.IsNoFSRoots(h.Roots)
	})
	mu.Lock()
	asked = nil
	mu.Unlock()

	// 2. While closed, edit app.json to [dirB] + files-only (NoShell=true), then restart Joins.
	cfg2, err := updateConfig(func(c *Config) {
		s := c.server(srv.URL)
		s.Roots = []string{dirB}
		s.NoShell = true
	})
	if err != nil {
		t.Fatal(err)
	}
	// The watcher is the loop that stops them (runtime.go): one of its rounds after Stop had j1 run again and come as
	// pc1 before j2, which then told nothing.
	watching.Wait()
	j1.Stop()
	// Wait for old connection to drop before starting j2.
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, ok := hub.Find("pc1").Hello(); !ok {
			break
		}
	}

	j2 := makeJoins()
	defer j2.Stop()
	j2.Sync(cfg2)
	waitHello(func(h wire.Hello) bool {
		return !h.ShellOn() && executor.IsNoFSRoots(h.Roots)
	})

	// Reopen via web grant: must read live app.json ([dirB], shell=false), NOT stale dirA or shell=true!
	g2, err := hub.Find("pc1").Grant(context.Background(), wire.GrantParams{Files: &yes})
	if err != nil {
		t.Fatalf("grant files=true after restart: %v", err)
	}
	if g2.Shell || !slices.Equal(g2.Roots, []string{dirB}) {
		t.Fatalf("expected restored shell=false roots=[%s], got %+v", dirB, g2)
	}
	mu.Lock()
	if len(asked) != 1 || len(asked[0]) != 1 || asked[0][0].Kind != executor.ItemFolder || asked[0][0].Value != dirB {
		t.Fatalf("expected single ItemFolder(%s) prompt, got %+v", dirB, asked)
	}
	mu.Unlock()

	// 3. Hello.Link tracks offersAgents(s) accurately.
	watching.Wait()
	cfg3, err := updateConfig(func(c *Config) {
		c.AgentOn = true
		c.server(srv.URL).Link = true
	})
	if err != nil {
		t.Fatal(err)
	}
	j2.Sync(cfg3)
	waitHello(func(h wire.Hello) bool {
		return h.Link != nil && *h.Link
	})

	cfg4, err := updateConfig(func(c *Config) {
		c.server(srv.URL).Link = false
	})
	if err != nil {
		t.Fatal(err)
	}
	j2.Sync(cfg4)
	waitHello(func(h wire.Hello) bool {
		return h.Link != nil && !*h.Link
	})

	// 4. Turning off the global 终端与文件 module (ShellModOff=true) reports Hello.ShellModOff and
	// rejects web Files/Shell grants without prompting or bouncing back.
	cfg5, err := updateConfig(func(c *Config) {
		c.ShellModOff = true
		c.server(srv.URL).KeepAlive = true
	})
	if err != nil {
		t.Fatal(err)
	}
	j2.Sync(cfg5)
	waitHello(func(h wire.Hello) bool {
		return h.ShellModOff && !h.ShellOn() && executor.IsNoFSRoots(h.Roots)
	})
	mu.Lock()
	askedBefore := len(asked)
	mu.Unlock()
	if _, err := hub.Find("pc1").Grant(context.Background(), wire.GrantParams{Files: &yes}); !wire.IsCode(err, wire.CodeDenied) {
		t.Fatalf("expected CodeDenied when ShellModOff=true, got %v", err)
	}
	mu.Lock()
	if len(asked) != askedBefore {
		t.Fatalf("ShellModOff grant rejection must not prompt, asked=%d before=%d", len(asked), askedBefore)
	}
	mu.Unlock()

	// 5. Leaving a server that is still connected in standby (KeepAlive=true, Off=true) must
	// succeed via Leave() (same predicate as Joined()) and disconnect cleanly.
	if err := Leave(srv.URL); err != nil {
		t.Fatalf("Leave on standby server failed: %v", err)
	}
	if slices.Contains(Joined(), srv.URL) {
		t.Fatalf("expected server removed from Joined() after Leave, got %v", Joined())
	}
	cfgLeft, _ := loadConfig()
	j2.Sync(cfgLeft)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, online := hub.Find("pc1").Hello(); !online {
			return
		}
	}
	t.Fatal("expected standby connection to disconnect after Leave + Sync")
}

// A server signed out before upgrade (main left Standby=true, LoggedIn=false, Off=true with a
// kept token on disk) must stay disconnected after upgrade.
func TestSignedOutPreUpgradeStandbyDoesNotReconnect(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_STATE_HOME", "LOCALAPPDATA"} {
		t.Setenv(k, home)
	}
	t.Setenv("IR_APP_CONFIG", filepath.Join(home, "app.json"))
	t.Setenv("IRIDIUM_CONFIG", filepath.Join(home, "none.json"))

	connected := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case connected <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	base, err := join.BaseDir()
	if err != nil {
		t.Fatal(err)
	}
	tokDir := filepath.Join(base, "tokens")
	if err := os.MkdirAll(tokDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tokDir, join.Key(srv.URL)), []byte("old-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Exact shape left by main after sign-out: Off=true, Standby=true, LoggedIn=false, KeepAlive=false.
	s := Server{URL: srv.URL, Off: true, Standby: true, LoggedIn: false}
	cfg := Config{Servers: []Server{s}}
	if cfg.joinWanted(s) {
		t.Fatalf("signed-out server with kept token must not want join: %+v", s)
	}
	j := &Joins{Settings: true}
	defer j.Stop()
	j.Sync(cfg)
	select {
	case <-connected:
		t.Fatal("signed-out pre-upgrade server must not reconnect")
	case <-time.After(150 * time.Millisecond):
	}
}


// Leaving a server that was previously given rights must succeed even while the corresponding
// global module (ShellModOff, ICUOn=false, AgentOn=false) is off, and re-enabling the module
// afterwards must not reconnect it.
func TestLeaveSucceedsWhenGlobalModulesOff(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(*Config, string)
		reopen func(*Config)
	}{
		{
			name: "shell_mod_off",
			setup: func(c *Config, u string) {
				c.ShellModOff = true
				c.Servers = []Server{{URL: u, Off: false}}
			},
			reopen: func(c *Config) { c.ShellModOff = false },
		},
		{
			name: "cu_mod_off",
			setup: func(c *Config, u string) {
				off := false
				c.ICUOn = &off
				c.Servers = []Server{{URL: u, Off: true, CU: true}}
			},
			reopen: func(c *Config) { on := true; c.ICUOn = &on },
		},
		{
			name: "link_mod_off",
			setup: func(c *Config, u string) {
				c.AgentOn = false
				c.Servers = []Server{{URL: u, Off: true, Link: true}}
			},
			reopen: func(c *Config) { c.AgentOn = true },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			for _, k := range []string{"HOME", "XDG_STATE_HOME", "LOCALAPPDATA"} {
				t.Setenv(k, home)
			}
			t.Setenv("IR_APP_CONFIG", filepath.Join(home, "app.json"))
			t.Setenv("IRIDIUM_CONFIG", filepath.Join(home, "none.json"))
			const u = "https://peer.example"
			if _, err := updateConfig(func(c *Config) { tc.setup(c, u) }); err != nil {
				t.Fatal(err)
			}
			if err := Leave(u); err != nil {
				t.Fatalf("Leave failed while module off: %v", err)
			}
			c, err := updateConfig(tc.reopen)
			if err != nil {
				t.Fatal(err)
			}
			if s := c.server(u); s == nil || s.given() || c.joinWanted(*s) {
				t.Fatalf("left server must stay disconnected after module reopens: %+v", s)
			}
		})
	}
}


// Verifies #497 security invariants end-to-end with real desktop Joins + app.json:
// 1. Never-given standby device receiving folder-only {Roots: [dirX]} prompts ONLY [ItemFolder(dirX)]
//    (never adds unrequested ItemShell) and opens ONLY [dirX] with shell=false.
// 2. Previously-closed device (saved [dirA] + shell=true) receiving {Roots: [dirX]} prompts ONLY
//    [ItemFolder(dirX)] and opens ONLY [dirX] with shell=false (never opens unrequested dirA or shell).
func TestStandbyGrantOnlyOpensRequestedItems(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"HOME", "XDG_STATE_HOME", "LOCALAPPDATA"} {
		t.Setenv(k, home)
	}
	t.Setenv("IR_APP_CONFIG", filepath.Join(home, "app.json"))
	t.Setenv("IRIDIUM_CONFIG", filepath.Join(home, "none.json"))

	hub := &remote.Hub{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/internal/exec" {
			hub.Serve(w, r, "pc1", "macbook")
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	base, err := join.BaseDir()
	if err != nil {
		t.Fatal(err)
	}
	tokDir := filepath.Join(base, "tokens")
	if err := os.MkdirAll(tokDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tokDir, join.Key(srv.URL)), []byte("test-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	dirA, dirX := t.TempDir(), t.TempDir()
	// Case 1: Never-given standby (Off=true, NoShell=false, Roots=nil, KeepAlive=true).
	cfg, err := updateConfig(func(c *Config) {
		c.Servers = []Server{{URL: srv.URL, Off: true, NoShell: false, Roots: nil, KeepAlive: true}}
	})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var asked [][]executor.Item
	j := &Joins{Settings: true}
	defer j.Stop()
	j.AskEach = func(_ context.Context, _ string, _ string, items []executor.Item) []bool {
		mu.Lock()
		asked = append(asked, slices.Clone(items))
		mu.Unlock()
		yes := make([]bool, len(items))
		for i := range yes {
			yes[i] = true
		}
		return yes
	}
	j.WidenedCU = func(server string, shell, cu bool, roots []string) {
		_, err := updateConfig(func(c *Config) {
			if s := c.server(server); s != nil {
				applyWidenedCU(s, shell, cu, roots)
			}
		})
		if err == nil {
			go func() {
				time.Sleep(25 * time.Millisecond)
				if latest, err := loadConfig(); err == nil {
					j.Sync(latest)
				}
			}()
		}
	}
	j.Sync(cfg)

	waitHello := func(cond func(wire.Hello) bool) wire.Hello {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if mc := hub.Find("pc1"); mc != nil {
				if hi, ok := mc.Hello(); ok && cond(*hi) {
					return *hi
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("timed out waiting for expected hello")
		return wire.Hello{}
	}
	waitHello(func(h wire.Hello) bool { return !h.ShellOn() && executor.IsNoFSRoots(h.Roots) })

	g1, err := hub.Find("pc1").Grant(context.Background(), wire.GrantParams{Roots: []string{dirX}})
	if err != nil {
		t.Fatalf("never-given folder-only grant: %v", err)
	}
	if g1.Shell || !slices.Equal(g1.Roots, []string{dirX}) {
		t.Fatalf("folder-only grant must open ONLY [dirX] with shell=false, got %+v", g1)
	}
	mu.Lock()
	if len(asked) != 1 || len(asked[0]) != 1 || asked[0][0].Kind != executor.ItemFolder || asked[0][0].Value != dirX {
		t.Fatalf("never-given folder-only grant must prompt ONLY [ItemFolder(dirX)], got %+v", asked)
	}
	asked = nil
	mu.Unlock()

	// Case 2: Previously-closed device (saved [dirA] + shell=true); request {Roots: [dirX]} only.
	cfg2, err := updateConfig(func(c *Config) {
		s := c.server(srv.URL)
		s.Off = true
		s.NoShell = false
		s.Roots = []string{dirA}
		s.KeepAlive = true
	})
	if err != nil {
		t.Fatal(err)
	}
	j.Sync(cfg2)
	waitHello(func(h wire.Hello) bool { return !h.ShellOn() && executor.IsNoFSRoots(h.Roots) })

	g2, err := hub.Find("pc1").Grant(context.Background(), wire.GrantParams{Roots: []string{dirX}})
	if err != nil {
		t.Fatalf("closed-device folder-only grant: %v", err)
	}
	if g2.Shell || !slices.Equal(g2.Roots, []string{dirX}) {
		t.Fatalf("folder-only grant must NOT open unrequested dirA or shell, got %+v", g2)
	}
	mu.Lock()
	if len(asked) != 1 || len(asked[0]) != 1 || asked[0][0].Kind != executor.ItemFolder || asked[0][0].Value != dirX {
		t.Fatalf("closed-device folder-only grant must prompt ONLY [ItemFolder(dirX)], got %+v", asked)
	}
	mu.Unlock()
}
