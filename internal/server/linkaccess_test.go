package server

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/store"
)

func TestUpgradeLinkAccess(t *testing.T) {
	w := newAccessWorldAs(t, true)
	s := w.l.s
	if err := s.st.DropAccess("link:peerlink"); err != nil {
		t.Fatal(err)
	}
	off := false
	if err := s.links.SetScope("peerlink", api.ServerLinkPatch{On: &off}); err != nil {
		t.Fatal(err)
	}
	if err := s.upgradeLinkAccess(); err != nil {
		t.Fatal(err)
	}
	l, ok := s.links.Get("peerlink")
	if !ok || !l.On || !l.Shares(w.groupA) {
		t.Fatal("old group lost")
	}
	a, err := s.st.AccessList("link:peerlink")
	if err != nil || len(a.Users) != 1 || !a.Users[w.peer.App.ID+"/*"].Bash {
		t.Fatalf("old grants: %v, %v", a, err)
	}
}

func TestLinkScopeChanges(t *testing.T) {
	a, b := start(t), start(t)
	rm, _ := pairBoth(t, a, b)
	guest := b.addGuest("limited")
	ctx := gate.NewContext(t.Context(), b.s.webWho(guest, "limited"))
	if _, err := rm.Choices(ctx, "claude"); err == nil {
		t.Fatal("restricted login used wildcard")
	}

	id, ok := a.s.links.Of(b.s.self)
	if !ok {
		t.Fatal("no Link")
	}
	l, ok := b.s.links.ByApp(a.s.self)
	if !ok {
		t.Fatal("no reverse transport")
	}
	get := func() api.LinkAccess {
		var out api.LinkAccess
		if code := a.asLogin(l.Token, "", "GET", "/v1/internal/link/access", nil, &out); code != 200 {
			t.Fatalf("access: %d", code)
		}
		return out
	}
	who := b.s.personID(b.s.meID())
	user := gate.Identity{Self: a.s.self, Node: true, App: b.s.self, Login: b.s.meID()}
	if snap := get(); !snap.On || !slices.ContainsFunc(snap.Users, func(x api.MachineMember) bool { return x.Who == b.s.self+"/*" && x.Bash }) {
		t.Fatal("missing migrated grant")
	}
	all := true
	offers := []api.ServerLinkOffer{{Agent: api.AgentCodex}}
	a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+id, api.ServerLinkPatch{All: &all, Offered: &offers}, nil)
	if snap := get(); !slices.Equal(snap.Offered, []string{"codex"}) {
		t.Fatal("wrong offered agents")
	}
	if _, err := rm.Choices(t.Context(), "claude"); err == nil {
		t.Fatal("old agent offer retained")
	}

	g, err := a.s.st.CreateWorkspace("later", a.work+"/new")
	if err != nil {
		t.Fatal(err)
	}
	if lk, _ := a.s.links.Get(id); !lk.Shares(g) || len(lk.Groups) != 0 {
		t.Fatal("new workspace excluded")
	}
	a.want(400, "socket", "PUT", "/v1/internal/machines/link:"+id+"/master", api.SetMaster{Who: who}, nil)
	if err := a.s.st.DropAccess("link:" + id); err != nil {
		t.Fatal(err)
	}
	a.want(200, "socket", "PUT", grantPath("link:"+id, who), api.MachineGrant{Bash: true}, nil)
	cli := gate.HostIdentity
	cli.Login = b.s.meID()
	if _, err := rm.Choices(gate.NewContext(t.Context(), cli), "codex"); err != nil {
		t.Fatalf("signed-in CLI: %v", err)
	}
	for _, on := range []bool{false, true} {
		a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+id, api.ServerLinkPatch{On: &on}, nil)
		if snap := get(); snap.On != on || !snap.All || len(snap.Users) != 1 || snap.Users[0].Who != who {
			t.Fatal("switch discarded state")
		}
		if a.s.can(user, "link:"+id).Bash != on {
			t.Fatal("switch ignored")
		}
		for until := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if v, ok := b.s.receivedAccess.Load(a.s.self); ok {
				got := v.(api.LinkAccess)
				if got.All && got.On == on && len(got.Users) == 1 && got.Users[0].Who == who {
					break
				}
			}
			if time.Now().After(until) {
				t.Fatalf("access push on=%v", on)
			}
		}
	}
}

func testReturnVisit(t *testing.T, a, b *live, id, source, receiver string) {
	t.Helper()
	if err := b.s.setHostAccess(receiver, store.Access{Bash: true}); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(12 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, seen := a.s.receivedAccess.Load(b.s.self)
		_, sent := b.s.receivedAccess.Load(a.s.self)
		if seen && sent && b.s.far.Remote(a.s.self).Online() {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("pair not ready: sent=%v seen=%v", sent, seen)
		}
	}
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work)})
	room := b.s.self + "/" + ch
	read := func(who string) int { return a.satAs(who, "message.list", map[string]any{"channel_id": room}, nil) }
	denied := func(who string) {
		t.Helper()
		if code := read(who); code != 403 && code != 404 && code != 422 {
			t.Fatalf("unexpected channel visibility: %d", code)
		}
	}
	denied(source)
	path := "/v1/internal/channels/" + ch + "/members"
	var members api.ChannelMembers
	if code := b.asLogin(b.s.webToken, receiver, "POST", path, api.NewMember{Node: a.s.self, Agent: "claude", Nick: "helper"}, &members); code != 200 {
		t.Fatalf("add offered agent: %d", code)
	}
	var member string
	for _, m := range members.Members {
		if m.Node == a.s.self {
			member = m.Member
		}
	}
	if member == "" {
		t.Fatal("missing offered agent")
	}
	if code := read(source); code != 200 {
		t.Fatalf("return read: %d", code)
	}
	denied(a.addGuest("reader"))
	if code := a.satAs(source, "message.create", map[string]any{"channel_id": room, "content": "@helper hello"}, nil); code != 200 {
		t.Fatalf("return mention: %d", code)
	}
	b.waitSaid("web", ch, "ok: #", "hello")
	if code := a.satAs(source, "message.create", map[string]any{"channel_id": room, "content": "@helper /clear"}, nil); code == 200 {
		t.Fatal("return command allowed")
	}
	for _, on := range []bool{false, true} {
		a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+id, api.ServerLinkPatch{On: &on}, nil)
		for until := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			v, ok := b.s.receivedAccess.Load(a.s.self)
			if ok && v.(api.LinkAccess).On == on {
				break
			}
			if time.Now().After(until) {
				t.Fatalf("return offer on=%v", on)
			}
		}
		if !on {
			denied(source)
		} else if code := read(source); code != 200 {
			t.Fatalf("reopened: %d", code)
		}
	}
	cl := caller{Identity: a.s.webWho(source, "source")}
	var row satori.Channel
	if code := a.satAs(source, "channel.get", map[string]any{"channel_id": room}, &row); code != 200 || row.ID != room || row.Audience != nil {
		t.Fatalf("client channel: %d %s %v", code, row.ID, row.Audience)
	}
	if !a.s.remoteVisible(cl, b.s.self, room) {
		t.Fatal("missing return access")
	}
	b.want(200, "web", "DELETE", path+"/"+url.PathEscape(member), nil, nil)
	for end := time.Now().Add(5 * time.Second); a.s.remoteVisible(cl, b.s.self, room); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("last remote agent left but the cached return grant survived")
		}
	}
	denied(source)
}

func TestLinkedAudience(t *testing.T) {
	w := newAccessWorld(t)
	s, app := w.l.s, w.peer.App.ID
	backend := satoriBackend{s: s}
	s.receivedAccess.Store(app, api.LinkAccess{On: true, Groups: []int64{1, 2}, Users: []api.MachineMember{
		{Who: s.personID(w.kumo), Guilds: []int64{1, 3}},
		{Who: s.personID(w.guest), Guilds: []int64{2}},
	}})
	channels := []satori.Channel{}
	for i, name := range []string{"one", "two", "private"} {
		id := app + "/" + name
		channels = append(channels, satori.Channel{ID: id, Audience: &satori.Audience{Guild: int64(i + 1)}, Data: &api.Session{ID: id, Workspace: int64(i + 1)}})
	}
	s.acceptChannels(app, channels, true, false)
	s.acceptChannels(app, channels[1:2], true, false)
	s.acceptChannels(app, []satori.Channel{{ID: app + "/return", Audience: &satori.Audience{Return: true}}}, false, false)
	for i, ch := range channels[:2] {
		s.remoteEvent(app, satori.Event{Type: "message-created", Channel: &satori.Channel{ID: strings.TrimPrefix(ch.ID, app+"/")}, Audience: &satori.Audience{Guild: int64(i + 1)}, Message: &satori.Message{ID: "1", Content: `<at type="all"/>`, Data: map[string]string{"kind": "user"}}})
	}
	for i, login := range []string{w.kumo, w.guest} {
		p := s.personOf(caller{Identity: s.webWho(login, "")})
		if marks := s.atsOf(p); len(marks) != 1 || marks[channels[i].ID].Seq != 1 {
			t.Errorf("marks: %d %v", i, marks)
		}

		c := satori.Caller{App: s.self, Login: login}
		rows := backend.RemoteChannels(t.Context(), c, false)
		if len(rows) != 1 || rows[0].ID != channels[i].ID {
			t.Fatalf("offline rows for %d: %+v", i, rows)
		}
		for j, ch := range channels {
			if backend.Sees(c, ch.ID) != (i == j) {
				t.Errorf("event for %d from group %d", i, j+1)
			}
		}
		if backend.Sees(c, app+"/return") != (i == 0) {
			t.Errorf("return event for %d", i)
		}
	}
}

func TestPeerChannelAudience(t *testing.T) {
	a, b := start(t), start(t)
	pairBoth(t, b, a)
	node := a.s.self
	room := a.create(200, "web", api.NewSession{Cwd: atHost(a.work)})
	group, err := a.s.st.CreateWorkspace("shared", a.work+"/shared")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.s.st.Assign(room, group, true); err != nil {
		t.Fatal(err)
	}
	a.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Node: b.s.self, Agent: api.AgentClaude}, nil)
	restricted := b.addGuest("reader")
	cl := caller{Identity: b.s.webWho(restricted, "reader")}
	id, ok := b.s.links.Of(node)
	if !ok {
		t.Fatal("missing transport")
	}
	link, ok := a.s.links.Of(b.s.self)
	if !ok {
		t.Fatal("missing offer")
	}
	if err := a.s.links.SetGroups(link, []int64{group}); err != nil {
		t.Fatal(err)
	}
	if err := a.s.st.ChangeAccess("link:"+link, cl.ID(), "", &store.Access{Guilds: []int64{group}}); err != nil {
		t.Fatal(err)
	}
	a.s.publishLinkAccess(link)
	raw, err := b.s.linkc.Call(t.Context(), id, b.s.linkLogin(cl, node), "channel.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	var page satori.List[satori.Channel]
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(page.Data, func(c satori.Channel) bool { return c.ID == room })
	if i < 0 || page.Data[i].Audience == nil || !page.Data[i].Audience.Return || page.Data[i].Audience.Guild != group {
		t.Fatal("missing node audience in channel.list")
	}
	var client satori.List[satori.Channel]
	b.wantSat(200, "web", "channel.list", nil, &client)
	full := node + "/" + room
	if !slices.ContainsFunc(client.Data, func(c satori.Channel) bool { return c.ID == full && c.Audience == nil }) {
		t.Fatal("channel missing or audience exposed")
	}
	b.s.acceptChannels(node, nil, true, true)
	b.s.remotes.mu.Lock()
	cached := b.s.remotes.node(b.s, node).Audiences[full]
	b.s.remotes.mu.Unlock()
	if cached.Return || cached.Guild != group {
		t.Fatalf("absent channel after refresh: %+v", cached)
	}
}
