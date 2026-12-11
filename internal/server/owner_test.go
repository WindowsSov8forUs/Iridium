package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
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

// A desktop computer follows the app login until its owner is set manually.
func TestDesktopComputerOwner(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.Remote = &remote.Hub{}
		s.WatchMachines()
	})
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo"}, &inv)
	kumo := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad", Guest: true}, &inv)
	pad := enter(l, inv.URL)

	// pair pairs a computer on machine; run connects it saying program.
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
	owner := func(id string, online bool) string {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var as api.Apps
			l.want(200, "socket", "GET", "/v1/internal/apps", nil, &as)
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
	// ownedBy is owner(id, true) once it is want: a computer is its app's login's as its hello is
	// kept (machineSeen), a moment after it is online, or as the app's login is told
	// (appLoggedIn), maybe just after that answers.
	ownedBy := func(id, want string) string {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if o := owner(id, true); o == want || time.Now().After(deadline) {
				return o
			}
		}
	}
	// login logs the desktop app on machine in as b's login, as the app does (applogin.go).
	login := func(b *browser, machine string) {
		t.Helper()
		app := &browser{l: l}
		secret := "the app's secret " + machine
		v := sha256.Sum256([]byte(secret))
		var st struct {
			ID     string
			Number int
		}
		if code := app.do("POST", "/_ir/api/app/start", map[string]string{"name": "kumo-mac", "verifier": base64.RawURLEncoding.EncodeToString(v[:]), "machine": machine}, &st); code != 200 {
			t.Fatalf("app/start: %d", code)
		}
		if code := b.do("POST", "/_ir/api/app/answer", map[string]any{"id": st.ID, "allow": true, "pick": st.Number}, nil); code != 200 {
			t.Fatalf("app/answer: %d", code)
		}
		var p struct{ Status, Ticket string }
		if code := app.do("POST", "/_ir/api/app/poll", map[string]string{"id": st.ID, "secret": secret}, &p); code != 200 || p.Ticket == "" {
			t.Fatalf("app/poll: %d %+v", code, p)
		}
		k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
		if code := app.do("POST", "/_ir/api/app/finish", map[string]string{"ticket": p.Ticket, "key": base64.RawURLEncoding.EncodeToString(der)}, nil); code != 200 {
			t.Fatalf("app/finish: %d", code)
		}
	}
	var me api.Me
	kumo.do("GET", "/v1/internal/me", nil, &me)

	// Joined first, the app logged in after: kumo's then. Its machine's other executor is not.
	mac := pair("mac", "mac-hash", "")
	run(mac, "ir-app 0.2.99", "mac-hash")
	other := pair("mac-cli", "mac-hash", "")
	run(other, "ir-computer 0.2.99", "mac-hash")
	if o := owner(mac.App.ID, true); o != "" {
		t.Fatalf("allowed by the host, before the app logged in: %q", o)
	}
	login(kumo, "mac-hash")
	if o := ownedBy(mac.App.ID, me.Login); o != me.Login {
		t.Fatalf("the app logged in as kumo: %q, want %q", o, me.Login)
	}
	if o := owner(other.App.ID, true); o != "" {
		t.Fatalf("not the app's executor: %q", o)
	}

	// Approved by a different login: still kumo's once the desktop executor connects.
	var padMe api.Me
	pad.do("GET", "/v1/internal/me", nil, &padMe)
	login(kumo, "pc-hash")
	pc := pair("pc", "pc-hash", padMe.Login)
	if o := owner(pc.App.ID, false); o != padMe.Login {
		t.Fatalf("before hello: %q, want pairing login %q", o, padMe.Login)
	}

	// OnChanged runs after WatchMachines has processed the hello or disconnect.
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
	stop := run(pc, "ir-app 0.2.99", "pc-hash")
	waitChange()
	if o := owner(pc.App.ID, true); o != me.Login {
		t.Fatalf("joined as kumo's app: %q", o)
	}
	reconnect := func() {
		stop()
		waitChange()
		stop = run(pc, "ir-app 0.2.99", "pc-hash")
		waitChange()
	}

	path := "/v1/internal/apps/" + pc.App.ID
	l.want(200, "socket", "PUT", path+"/owner", api.SetOwner{Login: padMe.Login}, nil)
	l.want(200, "socket", "PUT", path+"/users", api.SetComputerUsers{Users: []string{me.Login}}, nil)
	checkTransfer := func() {
		t.Helper()
		info, ok := l.s.gate().Endpoint(pc.App.ID)
		if !ok || info.Owner != padMe.Login || !slices.Equal(info.Users, []string{me.Login}) {
			t.Fatalf("after manual transfer: owner %q, users %v", info.Owner, info.Users)
		}
	}
	reconnect()
	checkTransfer()
	login(kumo, "pc-hash")
	checkTransfer()

	l.want(200, "socket", "PUT", path+"/owner", api.SetOwner{Clear: true}, nil)
	reconnect()
	if o := owner(pc.App.ID, true); o != "" {
		t.Fatalf("after manual clear and reconnect: %q", o)
	}

	// A guest's app: its computer is its own as well (kumo, 2026-12-02).
	login(pad, "pad-hash")
	tab := pair("tab", "pad-hash", "")
	run(tab, "ir-app 0.2.99", "pad-hash")
	if o := ownedBy(tab.App.ID, padMe.Login); o != padMe.Login {
		t.Fatalf("a guest's: %q", o)
	}

	// A link the guest issued for itself, opened in the app's own window (no browser; kumo,
	// 2026-12-07): the app asks as before, its window enters with the request; the computer the
	// app joined from is the guest's too.
	tv := pair("tv", "tv-hash", "")
	run(tv, "ir-app 0.2.99", "tv-hash")
	if code := pad.do("POST", "/v1/internal/invites", api.NewInvite{Login: padMe.Login}, &inv); code != 200 {
		t.Fatalf("pad issues for itself: %d", code)
	}
	app := &browser{l: l}
	sum := sha256.Sum256([]byte("tv secret"))
	var st struct {
		ID   string
		Join bool
	}
	if code := app.do("POST", "/_ir/api/app/start", map[string]string{"name": "tv", "verifier": base64.RawURLEncoding.EncodeToString(sum[:]), "machine": "tv-hash"}, &st); code != 200 || !st.Join {
		t.Fatalf("app/start: %d %+v", code, st)
	}
	_, token, _ := strings.Cut(inv.URL, "#")
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if code := app.do("POST", "/_ir/api/join/enter", map[string]any{"token": token, "key": base64.RawURLEncoding.EncodeToString(der),
		"app": map[string]string{"id": st.ID, "secret": "tv secret"}}, nil); code != 200 {
		t.Fatalf("join/enter in the app: %d", code)
	}
	if o := ownedBy(tv.App.ID, padMe.Login); o != padMe.Login {
		t.Fatalf("joined in the app's window: %q, want %q", o, padMe.Login)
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
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad", Guest: true}, &inv)
	pad := enter(l, inv.URL)
	var me api.Me
	if pad.do("GET", "/v1/internal/me", nil, &me); !me.Guest || me.Login == "" {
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
		if code := pad.do(c.method, c.path, c.body, nil); code != 403 && code != 422 {
			t.Fatalf("%s %s, not pad's: %d", c.method, c.path, code)
		}
	}
	// Its own: renamed, nobody's, its own again, removed.
	if code := pad.do("PUT", "/v1/internal/apps/"+mine+"/profile", map[string]string{"name": "pad-pc-2"}, nil); code != 200 {
		t.Fatalf("its own renamed: %d", code)
	}
	if code := pad.do("PUT", "/v1/internal/apps/"+mine+"/owner", api.SetOwner{Clear: true}, nil); code != 200 {
		t.Fatalf("its own made nobody's: %d", code)
	}
	if code := pad.do("PUT", "/v1/internal/apps/"+mine+"/owner", api.SetOwner{}, nil); code != 403 {
		t.Fatalf("nobody's, taken by a guest: %d", code)
	}
	l.want(200, "socket", "PUT", "/v1/internal/apps/"+mine+"/owner", api.SetOwner{Login: me.Login}, nil)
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
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo"}, &inv)
	kumo := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "otae"}, &inv)
	otae := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad", Guest: true}, &inv)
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
		{"GET", "/v1/internal/folders?path=" + url.QueryEscape(atRef(mac)+":~"), nil},
		{"GET", "/v1/internal/web/files?path=" + url.QueryEscape(atRef(mac)+":"), nil},
		{"POST", "/v1/internal/folders", api.NewFolder{Path: atRef(mac) + ":~", Name: "made"}},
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
	l.want(200, "socket", "PUT", "/v1/internal/apps/"+mac+"/owner", api.SetOwner{Login: l.s.meID()}, nil)
	if code := l.do("socket", "POST", run, api.TermRun{Computer: mac, Line: "true"}, nil); code != 200 {
		t.Fatalf("a command line at its own by this machine's ir logged in: %d", code)
	}
	l.want(200, "socket", "PUT", "/v1/internal/apps/"+mac+"/owner", api.SetOwner{Login: me.Login}, nil)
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
	req := api.NewSession{Agent: api.AgentClaude, Cwd: mac + "@" + l.s.ownName() + ":~"}
	if err := l.s.where(context.Background(), web(other.Login, false), &req); err == nil {
		t.Fatal("another places a session there")
	}

	// A guest may use a shared computer in person or through its agent, but only its
	// owner or an administrator can replace its users or change its settings.
	usersPath := "/v1/internal/apps/" + mac + "/users"
	setUsers := api.SetComputerUsers{Users: []string{guest.Login}}
	if code := kumo.do("PUT", usersPath, setUsers, nil); code != 200 {
		t.Fatalf("share: %d", code)
	}
	if code := pad.do("POST", run, api.TermRun{Computer: mac, Line: "true"}, nil); code != 200 {
		t.Fatalf("shared terminal: %d", code)
	}
	if err := l.s.usesComputer(web(guest.Login, true), mac); err != nil {
		t.Fatalf("shared guest turn: %v", err)
	}
	if code := pad.do("PUT", usersPath, api.SetComputerUsers{Users: []string{other.Login}}, nil); code != 403 {
		t.Fatalf("guest reshared computer: %d", code)
	}
	if l.s.seesGrant(web(guest.Login, false), api.Need{Computer: mac}) {
		t.Fatal("shared guest can approve the computer's grants")
	}
	var listed api.Apps
	if code := pad.do("GET", "/v1/internal/apps", nil, &listed); code != 200 {
		t.Fatalf("list computers: %d", code)
	}
	i := slices.IndexFunc(listed.Apps, func(a api.App) bool { return a.ID == mac })
	if i < 0 || !slices.Equal(listed.Apps[i].Users, setUsers.Users) {
		t.Fatal("shared guest missing from computer listing")
	}

	// A guest's own: the guest in person, and an agent of its turn (kumo, 2026-12-07).
	l.want(200, "socket", "PUT", "/v1/internal/apps/"+mac+"/owner", api.SetOwner{Login: guest.Login}, nil)
	if code := pad.do("GET", "/v1/internal/folders?path="+url.QueryEscape(atRef(mac)+":~"), nil, nil); code != 200 {
		t.Fatalf("a guest's own, by the guest: %d", code)
	}
	if code := kumo.do("GET", "/v1/internal/folders?path="+url.QueryEscape(atRef(mac)+":~"), nil, nil); code != 403 {
		t.Fatalf("a guest's own, by another: %d", code)
	}
	if err := l.s.usesComputer(web(guest.Login, true), mac); err != nil {
		t.Fatalf("an agent of a guest's turn, at the guest's computer: %v", err)
	}
	if err := l.s.usesComputer(web(me.Login, true), mac); err == nil {
		t.Fatal("an agent of another's turn uses a guest's computer")
	}

	if code := pad.do("PUT", usersPath, api.SetComputerUsers{Users: []string{other.Login}}, nil); code != 200 {
		t.Fatalf("guest owner sharing: %d", code)
	}

	// Nobody's: nobody's to use till one claims it (kumo #4755).
	l.want(200, "socket", "PUT", "/v1/internal/apps/"+mac+"/owner", api.SetOwner{Clear: true}, nil)
	if code := otae.do("GET", "/v1/internal/folders?path="+url.QueryEscape(atRef(mac)+":~"), nil, nil); code != 403 {
		t.Fatalf("nobody's, by one not a guest: %d", code)
	}
	if code := pad.do("GET", "/v1/internal/folders?path="+url.QueryEscape(atRef(mac)+":~"), nil, nil); code != 403 {
		t.Fatalf("nobody's, by a guest: %d", code)
	}
}
