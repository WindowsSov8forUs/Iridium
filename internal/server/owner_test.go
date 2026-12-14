package server

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
)

// A personal computer is strictly locked to the login that paired it: only its owner sees it in
// /v1/internal/apps, reconnecting preserves its owner, and transferring, clearing, or sharing it
// is rejected.
func TestDesktopComputerOwner(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.Remote = &remote.Hub{}
		s.WatchMachines()
	})
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo", Bash: true}, &inv)
	kumo := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad"}, &inv)
	pad := enter(l, inv.URL)

	pair := func(name, machine, pairer string) api.Token {
		t.Helper()
		if code, _, e := l.pairFrom("", api.PairRequest{Name: name, OS: "darwin", MachineID: machine}); code != 200 {
			t.Fatalf("pair: %d %+v", code, e)
		}
		nd := l.pending()
		l.s.asks.take(nd.ID)
		tok, err := l.s.pairAllowed(nd, pairer)
		if err != nil {
			t.Fatal(err)
		}
		return *tok
	}
	run := func(tok api.Token, program, machine string) context.CancelFunc {
		t.Helper()
		exe, err := executor.New(executor.Options{URL: "ws" + strings.TrimPrefix(l.base, "http") + "/v1/internal/exec", Token: tok.Token, State: t.TempDir(),
			Logf: t.Logf, Program: program, MachineID: machine})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { _ = exe.Run(ctx); close(done) }()
		t.Cleanup(func() { cancel(); <-done; exe.Close() })
		return cancel
	}
	ownerFor := func(b *browser, id string, online bool) string {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var as api.Apps
			if st := b.do("GET", "/v1/internal/apps", nil, &as); st != 200 {
				t.Fatalf("apps: %d", st)
			}
			i := slices.IndexFunc(as.Apps, func(a api.App) bool { return a.ID == id })
			if i >= 0 && as.Apps[i].Online == online {
				if as.Apps[i].Owner == nil {
					return ""
				}
				return as.Apps[i].Owner.ID
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s, want online %v: %+v", id, online, as.Apps)
			}
		}
	}

	var me, padMe api.Me
	kumo.do("GET", "/v1/internal/me", nil, &me)
	pad.do("GET", "/v1/internal/me", nil, &padMe)

	// Paired by kumo: visible to kumo alone, never to pad or socket.
	pc := pair("pc", "pc-hash", me.Login)
	if o := ownerFor(kumo, pc.App.ID, false); o != me.Login {
		t.Fatalf("before hello: %q, want %q", o, me.Login)
	}
	var padApps api.Apps
	pad.do("GET", "/v1/internal/apps", nil, &padApps)
	if slices.ContainsFunc(padApps.Apps, func(a api.App) bool { return a.ID == pc.App.ID }) {
		t.Fatalf("kumo's personal computer visible to pad")
	}

	changed := make(chan struct{}, 1)
	l.s.Remote.OnChanged(func(id string) {
		if id == pc.App.ID {
			select {
			case changed <- struct{}{}:
			default:
			}
		}
	})
	waitChange := func() {
		t.Helper()
		select {
		case <-changed:
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for the pc connection to change")
		}
	}
	stop := run(pc, "ir-connect-py 1", "pc-hash")
	waitChange()
	if o := ownerFor(kumo, pc.App.ID, true); o != me.Login {
		t.Fatalf("connected as kumo's: %q", o)
	}
	// Reconnecting preserves the single locked owner.
	stop()
	waitChange()
	stop = run(pc, "ir-connect-py 1", "pc-hash")
	waitChange()
	if o := ownerFor(kumo, pc.App.ID, true); o != me.Login {
		t.Fatalf("after reconnect: %q", o)
	}

	// Owner transfer, clear, and sharing are all rejected with 400.
	path := "/v1/internal/apps/" + pc.App.ID
	if code := kumo.do("PUT", "/v1/internal/machines/"+pc.App.ID+"/master", api.SetMaster{Who: padMe.ID}, nil); code != 400 {
		t.Fatalf("master transfer: %d, want 400", code)
	}
	if code := kumo.do("PUT", path+"/owner", api.SetOwner{Login: padMe.Login}, nil); code != 400 {
		t.Fatalf("owner transfer: %d, want 400", code)
	}
	if code := kumo.do("PUT", path+"/owner", api.SetOwner{Clear: true}, nil); code != 400 {
		t.Fatalf("owner clear: %d, want 400", code)
	}
	if code := kumo.do("PUT", grantPath(pc.App.ID, padMe.ID), api.MachineGrant{Bash: true}, nil); code != 400 {
		t.Fatalf("owner sharing: %d, want 400", code)
	}
	if info, ok := l.s.gate().Endpoint(pc.App.ID); !ok || info.Owner != me.Login {
		t.Fatalf("owner mutated: %+v (ok=%v)", info, ok)
	}

	// A guest's computer is locked to that guest alone.
	tab := pair("tab", "pad-hash", padMe.Login)
	run(tab, "ir-connect-py 1", "pad-hash")
	if o := ownerFor(pad, tab.App.ID, true); o != padMe.Login {
		t.Fatalf("a guest's: %q", o)
	}
	var kumoApps api.Apps
	kumo.do("GET", "/v1/internal/apps", nil, &kumoApps)
	if slices.ContainsFunc(kumoApps.Apps, func(a api.App) bool { return a.ID == tab.App.ID }) {
		t.Fatalf("pad's personal computer visible to kumo")
	}
}

// A guest has computers of its own (kumo, 2026-12-02): pairing always open, it sees
// and allows a new computer's pairing, which is its own then, listed to it whole; it keeps its
// own (name, owner, removal) and none of another's; a bot's pairing is not its to see or allow.
func TestGuestOwnComputer(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.Remote = &remote.Hub{}
		s.WatchMachines()
	})
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad"}, &inv)
	pad := enter(l, inv.URL)
	var me api.Me
	if pad.do("GET", "/v1/internal/me", nil, &me); me.Bash || me.Login == "" {
		t.Fatalf("pad: %+v", me)
	}

	// pending is the need pad sees of name, if any.
	pending := func(name string) (api.Need, bool) {
		t.Helper()
		var n api.Needs
		if code := pad.do("GET", "/v1/internal/needs", nil, &n); code != 200 {
			t.Fatalf("needs: %d", code)
		}
		for _, x := range n.Pending {
			if x.Name == name {
				return x, true
			}
		}
		return api.Need{}, false
	}
	if code, _, e := l.pairFrom("", api.PairRequest{Name: "qq", Type: "bot"}); code != 200 {
		t.Fatalf("pair a bot: %d %+v", code, e)
	}
	if code, _, e := l.pairFrom("", api.PairRequest{Name: "pad-pc", OS: "linux", MachineID: "pad-hash"}); code != 200 {
		t.Fatalf("pair a computer: %d %+v", code, e)
	}
	if _, ok := pending("qq"); ok {
		t.Fatal("a bot's pairing, seen by a guest")
	}
	for _, n := range l.s.asks.everything().Pending {
		if n.Name == "qq" {
			if code := pad.do("POST", "/v1/internal/needs/"+n.ID, api.NeedAnswer{Allow: true}, nil); code != 403 {
				t.Fatalf("a bot's pairing, allowed by a guest: %d", code)
			}
		}
	}
	nd, ok := pending("pad-pc")
	if !ok {
		t.Fatal("a computer's pairing, not seen by a guest")
	}
	if code := pad.do("POST", "/v1/internal/needs/"+nd.ID, api.NeedAnswer{Allow: true}, nil); code != 200 {
		t.Fatalf("allowed by pad: %d", code)
	}
	var as api.Apps
	pad.do("GET", "/v1/internal/apps", nil, &as)
	i := slices.IndexFunc(as.Apps, func(a api.App) bool { return a.Name == "pad-pc" })
	if i < 0 || as.Apps[i].Owner == nil || as.Apps[i].Owner.ID != me.Login {
		t.Fatalf("pad's computer, listed to pad: %+v", as.Apps)
	}
	mine := as.Apps[i].ID

	// Another's (the host's): not pad's to keep.
	other := l.newApp("other-pc")
	if err := l.s.st.SetMachine(other.App.ID, mustJSON(keptComputer{Computer: api.Computer{OS: "linux", Agents: []api.ExecAgent{}}, MachineID: "other-hash"})); err != nil {
		t.Fatal(err)
	}
	if _, err := l.s.gate().SetType(other.App.ID, api.TypeComputer); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/v1/internal/apps/" + other.App.ID + "/profile", map[string]string{"name": "x"}},
		{"PUT", "/v1/internal/apps/" + other.App.ID + "/owner", api.SetOwner{}},
		{"POST", "/v1/internal/computers/" + other.App.ID + "/grant", api.ComputerGrant{}},
		{"GET", "/v1/internal/folders?path=" + url.QueryEscape(other.App.ID+":~"), nil},
		{"DELETE", "/v1/internal/apps/" + other.App.ID, nil},
		{"PUT", "/v1/internal/apps/" + mine + "/owner", api.SetOwner{Login: "local"}},
	} {
		if code := pad.do(c.method, c.path, c.body, nil); code != 400 && code != 403 && code != 422 {
			t.Fatalf("%s %s, not pad's: %d", c.method, c.path, code)
		}
	}
	// Its own: renamed, owner locked (cannot clear), removed.
	if code := pad.do("PUT", "/v1/internal/apps/"+mine+"/profile", map[string]string{"name": "pad-pc-2"}, nil); code != 200 {
		t.Fatalf("its own renamed: %d", code)
	}
	if code := pad.do("PUT", "/v1/internal/apps/"+mine+"/owner", api.SetOwner{Clear: true}, nil); code != 400 {
		t.Fatalf("its own cleared: %d, want 400", code)
	}
	if code := pad.do("DELETE", "/v1/internal/apps/"+mine, nil, nil); code != 200 {
		t.Fatalf("its own removed: %d", code)
	}
	if _, ok := l.s.gate().Endpoint(mine); ok {
		t.Fatal("still there")
	}
}

// A computer is its owner's alone to use (kumo, 2026-12-04): its folders, its files, a command
// line there are for the login that owns it and the agents of that login's turns, and for the
// host; another login, a guest or not, and its agents are refused. A guest's own is the guest's
// in person, never by an agent. One nobody owns is for who is no guest, as before.
func TestComputerUsedByItsOwnerAlone(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.Remote = &remote.Hub{}
		s.WatchMachines()
	})
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo", Bash: true}, &inv)
	kumo := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "otae", Bash: true}, &inv)
	otae := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad"}, &inv)
	pad := enter(l, inv.URL)
	var me, other, guest api.Me
	kumo.do("GET", "/v1/internal/me", nil, &me)
	otae.do("GET", "/v1/internal/me", nil, &other)
	pad.do("GET", "/v1/internal/me", nil, &guest)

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
	t.Cleanup(func() { cancel(); <-done; exe.Close() })
	mac := tok.App.ID
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if mc := l.s.Remote.Find(mac); mc != nil {
			if _, ok := mc.Hello(); ok {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("mac never connected")
		}
	}

	uses := []struct {
		method, path string
		body         any
	}{
		{"GET", "/v1/internal/folders?path=" + url.QueryEscape(atComputer(mac, "~")), nil},
		{"GET", "/v1/internal/web/files?path=" + url.QueryEscape(atComputer(mac, "")), nil},
		{"POST", "/v1/internal/folders", api.NewFolder{Path: atComputer(mac, "~"), Name: "made"}},
	}
	// A command line there (ir sh, a terminal): its owner's, not another login's. This machine's
	// own ir (kumo #4790): logged in nowhere, refused, told to log in; logged in, as that person,
	// at that person's computer alone.
	run := "/v1/internal/terms/run"
	var e api.Error
	if code := l.do("bare", "POST", run, api.TermRun{Computer: mac, Line: "true"}, &e); code != 403 || !strings.Contains(e.Message, "ir login") {
		t.Fatalf("a command line there by this machine's ir as no one: %d %+v", code, e)
	}
	if code := l.do("socket", "POST", run, api.TermRun{Computer: mac, Line: "true"}, nil); code != 403 {
		t.Fatalf("a command line at another's by this machine's ir logged in: %d, want 403", code)
	}
	// Owner transfer via API is rejected; personal computers stay locked to their single owner.
	if code := kumo.do("PUT", "/v1/internal/apps/"+mac+"/owner", api.SetOwner{Login: l.s.meID()}, nil); code != 400 {
		t.Fatalf("owner transfer: %d, want 400", code)
	}
	for who, b := range map[string]*browser{"another login": otae, "a guest": pad} {
		if code := b.do("POST", run, api.TermRun{Computer: mac, Line: "true"}, nil); code != 403 {
			t.Fatalf("a command line there by %s on the page: %d, want 403", who, code)
		}
	}
	for _, u := range uses {
		if code := kumo.do(u.method, u.path, u.body, nil); code != 200 {
			t.Fatalf("%s %s by its owner: %d", u.method, u.path, code)
		}
		// This machine's ir, logged in as another than its owner (the page's file browser is no
		// route of the socket).
		if code := l.do("socket", u.method, u.path, u.body, nil); code != 403 && code != 404 {
			t.Fatalf("%s %s by this machine's ir as another: %d", u.method, u.path, code)
		}
		for who, b := range map[string]*browser{"another login": otae, "a guest": pad} {
			if code := b.do(u.method, u.path, u.body, nil); code != 403 {
				t.Fatalf("%s %s by %s: %d, want 403", u.method, u.path, who, code)
			}
		}
	}
	// The agents of their turns: the owner's, not another's; a session placed there is refused
	// to another the same way.
	web := func(login string, agent bool) caller {
		return caller{Identity: l.s.webWho(login, ""), agent: agent}
	}
	if err := l.s.usesComputer(web(me.Login, true), mac); err != nil {
		t.Fatalf("an agent of its owner's turn: %v", err)
	}
	if err := l.s.usesComputer(web(other.Login, true), mac); err == nil {
		t.Fatal("an agent of another's turn uses it")
	}
	req := api.NewSession{Agent: api.AgentClaude, Cwd: atComputer(mac, "~")}
	if err := l.s.where(context.Background(), web(other.Login, false), &req); err == nil {
		t.Fatal("another places a session there")
	}

	// Sharing personal computers is forbidden; non-owners cannot see or use them.
	usersPath := grantPath(mac, guest.ID)
	setUsers := api.MachineGrant{Bash: true}
	if code := kumo.do("PUT", usersPath, setUsers, nil); code != 400 {
		t.Fatalf("share: %d, want 400", code)
	}
	if code := pad.do("POST", run, api.TermRun{Computer: mac, Line: "true"}, nil); code != 403 {
		t.Fatalf("non-owner terminal: %d, want 403", code)
	}
	if l.s.seesGrant(web(guest.Login, false), api.Need{Computer: mac}) {
		t.Fatal("non-owner can approve the computer's grants")
	}
	var listed api.Apps
	if code := pad.do("GET", "/v1/internal/apps", nil, &listed); code != 200 {
		t.Fatalf("list computers: %d", code)
	}
	if slices.ContainsFunc(listed.Apps, func(a api.App) bool { return a.ID == mac }) {
		t.Fatal("kumo's computer leaked to non-owner pad")
	}

	// A guest's own personal computer: usable by the guest and its turn agents alone.
	if code, _, e := l.pairFrom("", api.PairRequest{Name: "pad-mac", OS: "darwin", MachineID: "pad-hash"}); code != 200 {
		t.Fatalf("pair pad-mac: %d %+v", code, e)
	}
	padNd := l.pending()
	l.s.asks.take(padNd.ID)
	padTok, err := l.s.pairAllowed(padNd, guest.Login)
	if err != nil {
		t.Fatal(err)
	}
	padExe, err := executor.New(executor.Options{URL: "ws" + strings.TrimPrefix(l.base, "http") + "/v1/internal/exec", Token: padTok.Token, State: t.TempDir(),
		Logf: t.Logf, MachineID: "pad-hash", Home: t.TempDir(), Shell: true})
	if err != nil {
		t.Fatal(err)
	}
	pCtx, pCancel := context.WithCancel(context.Background())
	pDone := make(chan struct{})
	go func() { _ = padExe.Run(pCtx); close(pDone) }()
	t.Cleanup(func() { pCancel(); <-pDone; padExe.Close() })
	padMac := padTok.App.ID
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if mc := l.s.Remote.Find(padMac); mc != nil {
			if _, ok := mc.Hello(); ok {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("pad-mac never connected")
		}
	}
	if code := pad.do("GET", "/v1/internal/folders?path="+url.QueryEscape(atComputer(padMac, "~")), nil, nil); code != 200 {
		t.Fatalf("a guest's own, by the guest: %d", code)
	}
	if code := kumo.do("GET", "/v1/internal/folders?path="+url.QueryEscape(atComputer(padMac, "~")), nil, nil); code != 403 {
		t.Fatalf("a guest's own, by another: %d", code)
	}
	if err := l.s.usesComputer(web(guest.Login, true), padMac); err != nil {
		t.Fatalf("an agent of a guest's turn, at the guest's computer: %v", err)
	}
	if err := l.s.usesComputer(web(me.Login, true), padMac); err == nil {
		t.Fatal("an agent of another's turn uses a guest's computer")
	}
	if code := pad.do("PUT", grantPath(padMac, other.ID), setUsers, nil); code != 400 {
		t.Fatalf("guest owner sharing: %d, want 400", code)
	}
}
