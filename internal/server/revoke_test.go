//go:build linux || darwin

package server

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
)

func TestRevokeWork(t *testing.T) {
	l := start(t)
	user := l.addPanel("editor")
	master := l.addPanel("master")
	s := l.s
	l.want(200, "socket", "PUT", "/v1/internal/machines/host/master", api.SetMaster{Who: s.personID(master)}, nil)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work)})
	sid := l.agentOf(ch)
	base := "/v1/internal/channels/" + ch
	member := ident.AgentOf(s.self, sid)
	schedule := []api.Trigger{{Cron: "1 2 3 4 *", By: s.personID(master)}, {Event: []string{"join"}}}
	as := func(method, path string, req, out any) {
		t.Helper()
		if code := l.asLogin(s.webToken, user, method, path, req, out); code != 200 {
			t.Fatalf("%s %s: %d", method, path, code)
		}
	}
	as("PATCH", base+"/members/"+url.PathEscape(member), api.MemberPatch{On: &schedule}, nil)
	as("POST", base+"/scripts", api.NewScript{Name: "mine", Run: "true", On: []api.Trigger{{Command: "mine"}}}, nil)
	l.want(200, "web", "POST", base+"/scripts", api.NewScript{Name: "other", Run: "true", On: []api.Trigger{{Command: "other"}}}, nil)
	var term api.Term
	as("POST", "/v1/internal/terms", api.NewTerm{Computer: atRef(""), Cwd: l.work}, &term)
	opened := s.terms.Get(term.ID)
	if opened == nil {
		t.Fatal("no terminal")
	}
	if code := l.satAs(user, "message.create", map[string]any{"channel_id": ch, "content": "@" + s.ch.ShownIn(ch, sid) + " HOLD"}, nil); code != 200 {
		t.Fatal(code)
	}
	l.running(sid)
	if code := l.asLogin(s.webToken, master, "DELETE", grantPath("host", s.personID(user)), nil, nil); code != 200 {
		t.Fatal(code)
	}
	if s.terms.Get(term.ID) != nil {
		t.Error("terminal retained")
	}
	select {
	case <-opened.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("terminal still running")
	}
	if rows, err := s.st.Scripts(ch); err != nil || len(rows) != 1 || rows[0].Name != "other" {
		t.Fatalf("scripts: %v %v", rows, err)
	}
	row, ok := s.memberRow(ch, member)
	if !ok || len(row.On()) != 1 || len(row.On()[0].Event) == 0 {
		t.Fatal("cron or unrelated subscription")
	}
	l.idle(sid)
	if !s.ch.In(ch, sid) {
		t.Fatal("agent removed")
	}
}

func TestRevokeLinkShell(t *testing.T) {
	a, b := start(t), start(t)
	pairBoth(t, a, b)
	link, ok := a.s.links.ByApp(b.s.self)
	if !ok {
		t.Fatal("no link")
	}
	login := b.s.meID()
	c := caller{Identity: gate.Identity{Self: a.s.self, App: b.s.self, Node: true, Login: login}}
	sh, err := a.s.termOpen(t.Context(), c, "", "", a.work, 80, 24, true)
	if err != nil {
		t.Fatal(err)
	}
	a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+link.ID, api.ServerLinkPatch{On: ptr(false)}, nil)
	select {
	case <-sh.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("remote shell still open")
	}
}

func TestRevokeNamedCron(t *testing.T) {
	l := start(t)
	who := l.addGuest("guest")
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work)})
	l.nameLogin(ch, who)
	sid := l.agentOf(ch)
	member := ident.AgentOf(l.s.self, sid)
	on := []api.Trigger{{Cron: "1 2 3 4 *"}}
	path := "/v1/internal/channels/" + ch + "/members/" + url.PathEscape(member)
	if code := l.asLogin(l.s.webToken, who, "PATCH", path, api.MemberPatch{On: &on}, nil); code != 200 {
		t.Fatal(code)
	}
	on = append(on, api.Trigger{Cron: "5 6 7 8 *"})
	l.want(200, "web", "PATCH", path, api.MemberPatch{On: &on}, nil)
	if err := l.s.ch.SetPeople(ch, l.s.defaultPeople()); err != nil {
		t.Fatal(err)
	}
	m, ok := l.s.memberRow(ch, member)
	if !ok || len(m.On()) != 1 || m.On()[0].Cron != on[1].Cron {
		t.Fatalf("remaining schedules: %v", m.On())
	}
}

func TestRevokeLinkTurn(t *testing.T) {
	r := newFarRig(t)
	link, ok := r.a.s.links.ByApp(r.b.s.self)
	if !ok {
		t.Fatal("no link")
	}
	r.call(r.kumo)
	r.a.want(200, "socket", "DELETE", grantPath("link:"+link.ID, r.b.s.self+"/*"), nil, nil)
	for end := time.Now().Add(4 * time.Second); r.seen(true); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("linked turn survived wildcard removal")
		}
	}
	if !r.b.s.ch.In(r.ch, r.far) {
		t.Fatal("remote agent removed")
	}
}

// A restricted login can have a personal grant even when the node wildcard
// is present. Only unrestricted logins keep using it after revocation.
func TestRevokeLimitedLink(t *testing.T) {
	a, b := start(t), start(t)
	node, ch, _ := remoteRoom(t, a, b)
	other := b.addPanel("other")
	user := b.addGuest("limited")
	link, ok := a.s.links.Of(b.s.self)
	if !ok {
		t.Fatal("no link")
	}
	path := grantPath("link:"+link, b.s.personID(user))
	a.want(200, "socket", "PUT", path, api.MachineGrant{Bash: true}, nil)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if g, ok := b.s.receivedGrant(caller{Identity: b.s.webWho(user, "limited")}, node); ok && g.Bash {
			break
		}
		if time.Now().After(end) {
			t.Fatal("no grant update")
		}
	}
	var sh api.Term
	term := api.NewTerm{Computer: "host@" + b.s.nodeName(node), Cwd: a.work}
	if code := b.asLogin(b.s.webToken, user, "POST", "/v1/internal/terms", term, &sh); code != 200 {
		t.Fatalf("open: %d", code)
	}
	opened := a.s.terms.Get(strings.TrimPrefix(sh.ID, node+"/"))
	if opened == nil {
		t.Fatal("missing terminal")
	}
	a.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "helper"}, nil)
	sid := a.agentOf(ch)
	member := ident.AgentOf(node, sid)
	tick := []api.Trigger{{Cron: "12 10 3 4 *"}}
	patch := "/v1/internal/channels/" + url.PathEscape(node+"/"+ch) + "/members/" + url.PathEscape(member)
	if code := b.asLogin(b.s.webToken, user, "PATCH", patch, api.MemberPatch{On: &tick}, nil); code != 200 {
		t.Fatalf("schedule: %d", code)
	}
	room := map[string]any{"channel_id": node + "/" + ch, "content": "@helper HOLD"}
	if code := b.satAs(user, "message.create", room, nil); code != 200 {
		t.Fatalf("send: %d", code)
	}
	a.running(sid)
	a.want(200, "socket", "DELETE", path, nil, nil)
	if a.s.terms.Get(opened.ID) != nil {
		t.Error("restricted terminal survived revocation")
	}
	row, ok := a.s.memberRow(ch, member)
	if !ok || len(row.On()) != 0 {
		t.Error("restricted schedule survived revocation")
	}
	if code := b.satAs(other, "message.list", map[string]any{"channel_id": node + "/" + ch}, nil); code != 200 {
		t.Fatalf("remaining access: %d", code)
	}
	a.idle(sid)
}
