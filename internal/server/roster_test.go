package server

import (
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

func TestHostRoster(t *testing.T) {
	l := start(t)
	master := l.addPanel("master")
	admin := l.addGuest("admin")
	member := l.addGuest("member")
	other := l.addGuest("other")
	id := l.s.personID
	group, err := l.s.st.CreateWorkspace("one", l.work+"/one")
	if err != nil {
		t.Fatal(err)
	}
	second, err := l.s.st.CreateWorkspace("two", l.work+"/two")
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "/v1/internal/machines/host/"
	grant := func(login string) string { return grantPath("host", id(login)) }
	call := func(login, method, path string, body, out any, want int) {
		t.Helper()
		if code := l.asLogin(l.s.webToken, login, method, path, body, out); code != want {
			t.Fatalf("%s %s by %s: %d, want %d", method, path, login, code, want)
		}
	}
	set := api.SetMaster{Who: id(master)}
	call(master, "PUT", prefix+"master", set, nil, 403)
	l.want(200, "socket", "PUT", prefix+"master", set, nil)
	var me api.Me
	call(master, "GET", "/v1/internal/me", nil, &me, 200)
	if !me.Master || !me.Bash || !me.Admin {
		t.Fatal("Master lacks host access")
	}
	call(master, "PUT", grant(master), api.MachineGrant{}, nil, 403)
	call(master, "PUT", grant(other), api.MachineGrant{Guilds: []int64{second + 100}}, nil, 400)
	call(admin, "PUT", grant(other), api.MachineGrant{}, nil, 403)
	call(master, "PUT", grant(admin), api.MachineGrant{Admin: true, Guilds: []int64{group}}, nil, 200)
	call(admin, "PUT", grant(other), api.MachineGrant{Admin: true}, nil, 403)
	call(admin, "PUT", grant(other), api.MachineGrant{Bash: true}, nil, 403)
	call(admin, "PUT", grant(other), api.MachineGrant{Guilds: []int64{second}}, nil, 403)
	call(admin, "PUT", grant(member), api.MachineGrant{Guilds: []int64{group, group}}, nil, 200)
	var list api.MachineAccess
	list = api.MachineAccess{}
	call(member, "GET", prefix+"access", nil, &list, 200)
	if list.Master != "" || len(list.Users) != 1 || list.Users[0].Who != id(member) || !slices.Equal(list.Users[0].Guilds, []int64{group}) {
		t.Fatalf("own grant: %+v", list)
	}
	call(member, "DELETE", grant(member), nil, nil, 403)
	call(admin, "DELETE", grant(admin), nil, nil, 403)
	call(admin, "DELETE", grant(master), nil, nil, 403)
	call(admin, "GET", prefix+"access", nil, &list, 200)
	listed := func(login string) bool {
		return slices.ContainsFunc(list.Users, func(u api.MachineMember) bool { return u.Who == id(login) })
	}
	if list.Master != id(master) || !listed(member) || !listed(admin) || listed(master) {
		t.Fatalf("admin list: %+v", list)
	}
	call(master, "PUT", grant(member), api.MachineGrant{Bash: true, Guilds: []int64{group}}, nil, 200)
	me = api.Me{}
	call(member, "GET", "/v1/internal/me", nil, &me, 200)
	if !me.Bash || me.Admin || len(me.Guilds) != 0 {
		t.Fatalf("bash login: %+v", me)
	}
	list = api.MachineAccess{}
	call(member, "GET", prefix+"access", nil, &list, 200)
	if len(list.Users) != 1 || len(list.Users[0].Guilds) != 0 {
		t.Fatalf("redundant groups: %+v", list)
	}
	call(master, "DELETE", grant(member), nil, nil, 200)
	call(member, "GET", prefix+"access", nil, nil, 403)
	l.want(200, "socket", "PUT", prefix+"master", api.SetMaster{Who: id(admin)}, nil)
	call(admin, "GET", prefix+"access", nil, &list, 200)
	if list.Master != id(admin) || listed(admin) || listed(master) || listed(member) {
		t.Fatalf("new Master still listed: %+v", list)
	}
	call(master, "PUT", grant(other), api.MachineGrant{Bash: true}, nil, 403)
}

func TestLinkRoster(t *testing.T) {
	a, b := start(t), start(t)
	pairBoth(t, a, b)
	link, ok := a.s.links.Of(b.s.self)
	if !ok {
		t.Fatal("missing Link")
	}
	hostAdminOnly := a.addGuest("adminonly")
	hostFull := a.addPanel("full")
	if err := a.s.setHostAccess(hostAdminOnly, store.Access{Admin: true}); err != nil {
		t.Fatal(err)
	}
	reader := b.addGuest("reader")
	localAdmin := b.addPanel("localAdmin")
	machine := "link:" + link
	base := "/v1/internal/machines/" + url.PathEscape(machine)
	path := grantPath(machine, b.s.personID(reader))
	grant := api.MachineGrant{Bash: true}
	callB := func(login, method, path string, body, out any, want int) {
		t.Helper()
		if code := b.asLogin(b.s.webToken, login, method, path, body, out); code != want {
			t.Fatalf("B %s %s by %s: %d, want %d", method, path, login, code, want)
		}
	}
	callA := func(login, method, path string, body, out any, want int) {
		t.Helper()
		if code := a.asLogin(a.s.webToken, login, method, path, body, out); code != want {
			t.Fatalf("A %s %s by %s: %d, want %d", method, path, login, code, want)
		}
	}
	// Links have no Master: PUT /machines/link:*/master is rejected.
	designate := "/v1/internal/machines/link:" + link + "/master"
	a.want(400, "socket", "PUT", designate, api.SetMaster{Who: b.s.personID(reader)}, nil)
	callA(hostFull, "PUT", designate, api.SetMaster{Who: b.s.personID(reader)}, nil, 400)
	// Cross-node <node>/link roster forwarding is removed.
	legacyKey := a.s.self + "/link"
	legacyBase := "/v1/internal/machines/" + url.PathEscape(legacyKey)
	callB(localAdmin, "GET", legacyBase+"/access", nil, nil, 422)
	callB(localAdmin, "PUT", grantPath(legacyKey, b.s.personID(reader)), grant, nil, 422)
	callB(localAdmin, "DELETE", grantPath(legacyKey, b.s.personID(reader)), nil, nil, 422)
	callB(localAdmin, "PUT", legacyBase+"/master", api.SetMaster{Who: b.s.personID(localAdmin)}, nil, 422)
	// Admin-only host user cannot escalate to bash on a Link.
	callA(hostAdminOnly, "PUT", path, grant, nil, 403)
	// Invalid target logins on link:<ID> are rejected.
	callA(hostFull, "PUT", grantPath(machine, a.s.personID(hostFull)), grant, nil, 422)
	for _, invalid := range []string{"agent:session", "claude"} {
		callA(hostFull, "PUT", grantPath(machine, b.s.self+"/"+invalid), grant, nil, 422)
	}
	// Wildcard cannot be given admin.
	a.want(403, "socket", "PUT", grantPath(machine, b.s.self+"/*"), api.MachineGrant{Admin: true}, nil)
	group, err := a.s.st.CreateWorkspace("limited", a.work+"/limited")
	if err != nil {
		t.Fatal(err)
	}
	specific := api.MachineGrant{Guilds: []int64{group}}
	callA(hostFull, "PUT", path, specific, nil, 403)
	if err := a.s.links.SetGroups(link, []int64{group}); err != nil {
		t.Fatal(err)
	}
	callA(hostFull, "PUT", path, specific, nil, 200)
	// The receiving node gets the read-only LinkAccess snapshot over WatchAccess:
	// a restricted member sees only its own grant; a local admin sees the full read-only summary.
	waitApp := func(login string, test func(api.App) bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(25 * time.Millisecond) {
			var apps api.Apps
			callB(login, "GET", "/v1/internal/apps", nil, &apps, 200)
			if slices.ContainsFunc(apps.Apps, func(x api.App) bool { return x.ID == a.s.self && test(x) }) {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("no matching incoming view for %s", login)
			}
		}
	}
	waitApp(reader, func(app api.App) bool {
		r := app.Received
		return app.LinkGrant != nil && !app.LinkGrant.Bash && slices.Equal(app.LinkGrant.Guilds, []int64{group}) && !app.Far && len(app.Shares) == 0 && r != nil && len(r.Users) == 1 && r.Users[0].Who == b.s.personID(reader) && len(r.Folders) == 1 && r.Folders[0].ID == group
	})
	waitApp(localAdmin, func(app api.App) bool {
		return app.LinkGrant != nil && app.LinkGrant.Bash && app.Received != nil && len(app.Received.Users) == 2 && app.Far
	})
	callA(hostFull, "PUT", path, grant, nil, 200)
	callA(hostFull, "PUT", grantPath(machine, b.s.self+"/*"), specific, nil, 200)
	waitApp(localAdmin, func(app api.App) bool {
		return app.LinkGrant != nil && !app.LinkGrant.Bash && slices.Equal(app.LinkGrant.Guilds, []int64{group})
	})
	callA(hostFull, "PUT", grantPath(machine, b.s.self+"/*"), grant, nil, 200)
	var list api.MachineAccess
	callA(hostFull, "GET", base+"/access", nil, &list, 200)
	if list.Master != "" || len(list.Users) != 2 {
		t.Fatalf("Link roster: %+v", list)
	}
	callA(hostFull, "DELETE", path, nil, nil, 200)
	callA(hostFull, "GET", base+"/access", nil, &list, 200)
	if len(list.Users) != 1 || list.Users[0].Who != b.s.self+"/*" {
		t.Fatalf("Link roster after delete: %+v", list)
	}
	// Peer TOKEN cannot edit or query A's machine roster directly.
	peer, ok := b.s.links.ByApp(a.s.self)
	if !ok {
		t.Fatal("missing reverse connection")
	}
	if code := a.asLogin(peer.Token, reader, "GET", "/v1/internal/machines/link/access", nil, nil); code != 403 {
		t.Fatalf("peer direct m=link: %d", code)
	}
}

func TestSetupInviteAutoMaster(t *testing.T) {
	l := start(t)
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	// Fresh node with no host Master: first login via setup-token automatically becomes host Master.
	first, err := l.s.gate().CreateWebLogin("founder")
	if err != nil {
		t.Fatal(err)
	}
	l.s.joined(webapp.Joined{Endpoint: first, Setup: true})
	var me api.Me
	if code := l.asLogin(l.s.webToken, first.ID, "GET", "/v1/internal/me", nil, &me); code != 200 || !me.Master || !me.Admin || !me.Bash {
		t.Fatalf("first setup login: %d master=%v admin=%v bash=%v", code, me.Master, me.Admin, me.Bash)
	}
	list, err := l.s.st.AccessList("host")
	if _, dup := list.Users[l.s.personID(first.ID)]; err != nil || list.Master != l.s.personID(first.ID) || dup {
		t.Fatalf("host access after setup: %+v err=%v", list, err)
	}
	// When host Master is already set, another Setup join does not overwrite it.
	second, err := l.s.gate().CreateWebLogin("second")
	if err != nil {
		t.Fatal(err)
	}
	l.s.joined(webapp.Joined{Endpoint: second, Setup: true})
	list, err = l.s.st.AccessList("host")
	if err != nil || list.Master != l.s.personID(first.ID) || !list.Users[l.s.personID(second.ID)].Admin || !list.Users[l.s.personID(second.ID)].Bash {
		t.Fatalf("host Master overwritten: %+v err=%v", list, err)
	}
	// Normal invite never grants host Master.
	var inv api.Invite
	if code := l.asLogin(l.s.webToken, first.ID, "POST", "/v1/internal/invites", api.NewInvite{Name: "guest", Bash: true}, &inv); code != 200 {
		t.Fatalf("invite: %d", code)
	}
	b := enter(l, inv.URL)
	me = api.Me{}
	if code := b.do("GET", "/v1/internal/me", nil, &me); code != 200 || me.Master || !me.Bash {
		t.Fatalf("normal invite: %d master=%v bash=%v", code, me.Master, me.Bash)
	}
}

func TestInviteGrantCeiling(t *testing.T) {
	l := start(t)
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	m := l.addGuest("keeper")
	d := l.addPanel("admin")
	l.want(200, "socket", "PUT", "/v1/internal/machines/host/master", api.SetMaster{Who: "keeper"}, nil)
	var invite api.Invite
	issue := func(login string, grant api.NewInvite, want int) {
		t.Helper()
		if code := l.asLogin(l.s.webToken, login, "POST", "/v1/internal/invites", grant, &invite); code != want {
			t.Fatalf("invite by %s: %d, want %d", login, code, want)
		}
	}
	issue(d, api.NewInvite{Admin: true}, 403)
	issue(m, api.NewInvite{Bash: true, Guilds: []int64{1}}, 400)
	issue(m, api.NewInvite{Name: "alice", Admin: true}, 200)
	b := enter(l, invite.URL)
	var me api.Me
	if code := b.do("GET", "/v1/internal/me", nil, &me); code != 200 || !me.Admin || me.Bash || me.Master {
		t.Fatalf("admin-only invite: %d admin=%v bash=%v master=%v", code, me.Admin, me.Bash, me.Master)
	}
	issue(me.Login, api.NewInvite{Bash: true}, 403)
	pending := l.s.asks.add(api.NeedInvite, "delegation", "agent", "")
	path := "/v1/internal/needs/" + pending.ID
	if code := b.do("POST", path, api.NeedAnswer{Allow: true, Bash: true}, nil); code != 403 {
		t.Fatalf("excess delegation: %d", code)
	}
	if code := b.do("POST", path, api.NeedAnswer{}, nil); code != 200 {
		t.Fatalf("unauthorized answer consumed the request: %d", code)
	}
}
