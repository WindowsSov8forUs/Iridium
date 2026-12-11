package server

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
)

// A folder group made by hand (POST internal/guilds; kumo, 2026-12-08): of a folder here by one
// who manages, of a folder at a computer joined here by the host or that computer's owner alone,
// an agent as the person whose turn it is; the folder there now (422), the
// computer connected (409 offline). A group at a computer says the computer and its name, and its
// folder there without the prefix; a channel made there before, in none, goes in it.
func TestCreateGuild(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.Remote = &remote.Hub{}
		s.WatchMachines()
		s.Discover = discover.New(discover.Options{Store: s.st, Logf: t.Logf})
	})
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo"}, &inv)
	kumo := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "otae"}, &inv)
	otae := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad", Guest: true}, &inv)
	pad := enter(l, inv.URL)
	var me api.Me
	kumo.do("GET", "/v1/internal/me", nil, &me)

	const route = "/v1/internal/guilds"
	// Here.
	proj := filepath.Join(l.work, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	for who, b := range map[string]*browser{"a guest": pad} {
		if code := b.do("POST", route, api.NewGuild{Path: atHost(proj)}, nil); code != 403 {
			t.Errorf("here, by %s: %d, want 403", who, code)
		}
	}
	byAgent := filepath.Join(l.work, "agent")
	if err := os.MkdirAll(byAgent, 0o755); err != nil {
		t.Fatal(err)
	}
	if code := l.do("agent", "POST", route, api.NewGuild{Path: atHost(byAgent)}, nil); code != 200 {
		t.Errorf("here, by an agent of the host's turn: %d, want 200", code)
	}
	var g api.Workspace
	if code := otae.do("POST", route, api.NewGuild{Path: atHost(proj)}, &g); code != 200 || g.Path != proj || g.Name != "proj" || g.Computer != "" {
		t.Fatalf("here, by one who manages: %d %+v", code, g)
	}
	if code := l.do("socket", "POST", route, api.NewGuild{Path: atHost(proj)}, nil); code != 409 {
		t.Errorf("a group of that folder twice: %d, want 409", code)
	}
	if code := l.do("socket", "POST", route, api.NewGuild{Path: atHost(filepath.Join(l.work, "none"))}, nil); code != 422 {
		t.Errorf("no such folder here: %d, want 422", code)
	}

	// At a computer, kumo's.
	if code, _, e := l.pairFrom("", api.PairRequest{Name: "mac", OS: "darwin", MachineID: "mac-hash"}); code != 200 {
		t.Fatalf("pair: %d %+v", code, e)
	}
	nd := l.pending()
	l.s.asks.take(nd.ID)
	tok, err := l.s.pairAllowed(nd, me.Login)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	exe, err := executor.New(executor.Options{URL: "ws" + strings.TrimPrefix(l.base, "http") + "/v1/internal/exec", Token: tok.Token, State: t.TempDir(),
		Logf: t.Logf, MachineID: "mac-hash", Home: home, Shell: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = exe.Run(ctx); close(done) }()
	stop := func() { cancel(); <-done; exe.Close() }
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			stop()
		}
	})
	mac := tok.App.ID
	online := func() bool {
		if mc := l.s.Remote.Find(mac); mc != nil {
			_, ok := mc.Hello()
			return ok
		}
		return false
	}
	for deadline := time.Now().Add(10 * time.Second); !online(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("mac never connected")
		}
	}
	there := filepath.ToSlash(filepath.Join(home, "app"))
	other := filepath.ToSlash(filepath.Join(home, "other"))
	for _, p := range []string{there, other} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A channel made there before any group: in none.
	ch, err := l.s.create(context.Background(), caller{Identity: l.s.webWho(me.Login, "")}, api.NewSession{Cwd: "mac@" + l.s.ownName() + ":" + there})
	if err != nil {
		t.Fatal(err)
	}
	if ws := l.s.st.Overlay(ch).Workspace; ws != 0 {
		t.Fatalf("a channel at a computer put in group %d by itself", ws)
	}
	var guest api.Me
	if code := pad.do("GET", "/v1/internal/me", nil, &guest); code != 200 {
		t.Fatalf("guest login: %d", code)
	}
	if code := kumo.do("PUT", "/v1/internal/apps/"+mac+"/users", api.SetComputerUsers{Users: []string{guest.Login}}, nil); code != 200 {
		t.Fatalf("sharing: %d", code)
	}
	for who, b := range map[string]*browser{"another login": otae, "a shared guest": pad} {
		if code := b.do("POST", route, api.NewGuild{Path: atRef("mac") + ":" + there}, nil); code != 403 {
			t.Errorf("at mac, by %s: %d, want 403", who, code)
		}
	}
	if code := kumo.do("POST", route, api.NewGuild{Path: atRef("mac") + ":" + filepath.ToSlash(filepath.Join(home, "none"))}, nil); code != 422 {
		t.Errorf("no such folder at mac: %d, want 422", code)
	}
	g = api.Workspace{}
	if code := kumo.do("POST", route, api.NewGuild{Path: atRef("mac") + ":" + there + "/"}, &g); code != 200 {
		t.Fatalf("at mac, by its owner: %d", code)
	}
	if g.Path != mac+":"+there || g.Computer != mac || g.ComputerName != "mac" || g.Folder != there || g.Name != "app" {
		t.Errorf("made at mac: %+v", g)
	}
	if ws := l.s.st.Overlay(ch).Workspace; ws != g.ID {
		t.Errorf("the channel there: in %d, want %d", ws, g.ID)
	}
	// This machine's ir, logged in as another than its owner: refused (kumo #4790).
	if code := l.do("socket", "POST", route, api.NewGuild{Path: atRef("mac") + ":" + other, Name: "其他"}, nil); code != 403 {
		t.Errorf("at mac, by this machine's ir as another: %d, want 403", code)
	}
	ws, err := l.s.Discover.Workspaces()
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 3 {
		t.Errorf("groups: %+v", ws)
	}

	// Not connected: 409 offline.
	stop()
	for deadline := time.Now().Add(10 * time.Second); online(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("mac never went")
		}
	}
	if code := kumo.do("POST", route, api.NewGuild{Path: atRef("mac") + ":" + home}, nil); code != 409 {
		t.Errorf("at mac, offline: %d, want 409", code)
	}
}

// A channel's agents are told the folder the channel is listed in, its own directory, with its
// group's id and name: one opened in a folder under its group's is not told the group's folder
// for its own (StarFreedomX, 2026-12-10).
func TestGuildFolderIsTheChannels(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.Discover = discover.New(discover.Options{Store: s.st, Logf: t.Logf})
	})
	proj := filepath.Join(l.work, "proj")
	sub := filepath.Join(proj, "ir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	var g api.Workspace
	l.want(200, "socket", "POST", "/v1/internal/guilds", api.NewGuild{Path: atHost(proj)}, &g)
	for _, dir := range []string{proj, sub} {
		ch := l.create(200, "web", api.NewSession{Cwd: atHost(dir)})
		got, ok := relayFacts{l.s}.Guild(ch)
		if !ok || got.ID != strconv.FormatInt(g.ID, 10) || got.Name != "proj" || got.Folder != atHost(dir) {
			t.Errorf("a channel of %s: %+v %v, want group %d (proj) and folder %s", dir, got, ok, g.ID, atHost(dir))
		}
	}
}
