package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
)

// A server connection (docs/link.md), two Iridiums in one test: A, where the agent runs, dials
// B, where the channel is, as an app there. Someone in B's channel names A's login: the agent is
// woken at A, in a channel A keeps for B's, and its reply is said in B's channel as the login.
// Nothing comes back round; words that name no one are context at A and wake nobody; a link
// stopped and run again (a restart) neither says nor writes anything twice.
func TestServerLink(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)

	// B: an app for A, made by hand; a channel whose people name A's login "helper".
	// The app made as a person makes one (the route: it has a login of its own, named as the app
	// is; newApp's short cut has none, and A's login would go by the app's name there, as it does
	// not on a real one: the test instance, 2026-12-04).
	var tok api.Token
	b.want(200, "socket", "POST", "/v1/internal/apps", api.NewApp{Name: "alpha"}, &tok)
	room := b.create(200, "socket", api.NewSession{Cwd: b.work})
	b.want(200, "socket", "PUT", "/v1/internal/channels/"+room+"/people",
		api.People{People: append(slices.Clone(DefaultPeople), channel.PersonMember(tok.App.ID, "helper"))}, nil)

	// A: the link, by a person; its TOKEN goes in and never out.
	a.want(400, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{URL: b.base, Token: tok.Token,
		Offered: []serverlink.Offer{{Login: "helper", Agent: "nosuch"}}}, nil)
	a.want(403, "agent", "POST", "/v1/internal/serverlinks", serverlink.NewLink{URL: b.base, Token: tok.Token,
		Offered: []serverlink.Offer{{Login: "helper", Agent: api.AgentClaude}}}, nil)
	var raw string
	a.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{Name: "B", URL: b.base, Token: tok.Token,
		Offered: []serverlink.Offer{{Login: "helper", Agent: api.AgentClaude}}}, &raw)
	if strings.Contains(raw, tok.Token) {
		t.Fatalf("the TOKEN given out: %s", raw)
	}
	if fi, err := os.Stat(filepath.Join(a.cfg.StatePath(), serverlink.FileName)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the links' file: %v %v", fi, err)
	}
	if a.s.MaskText("x "+tok.Token) == "x "+tok.Token {
		t.Errorf("the TOKEN not masked")
	}

	// B approves the new login once, as any app's.
	var need api.Need
	for deadline := time.Now().Add(10 * time.Second); need.ID == ""; time.Sleep(20 * time.Millisecond) {
		var ns api.Needs
		b.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
		for _, n := range ns.Pending {
			if n.Kind == api.NeedLoginJoin && n.Login == "helper" {
				need = n
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no login waits at B: %+v", ns)
		}
	}
	b.want(200, "socket", "POST", "/v1/internal/needs/"+need.ID, api.NeedAnswer{Allow: true}, nil)
	view := func() serverlink.View {
		t.Helper()
		var vs []serverlink.View
		a.want(200, "socket", "GET", "/v1/internal/serverlinks", nil, &vs)
		if len(vs) != 1 {
			t.Fatalf("links: %+v", vs)
		}
		return vs[0]
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if v := view(); v.Connected && v.Offered[0].State == "ok" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not linked: %+v", view())
		}
	}

	// Someone at B names it: by its login's name (the app's own login has the app's).
	if code, _ := b.send("socket", room, api.Send{Text: "@helper first LONGWAIT"}); code != 200 {
		t.Fatalf("said at B: %d", code)
	}
	// At A: a channel for B's room, the agent in it, woken.
	var mir serverlink.MirrorView
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if v := view(); len(v.Mirrors) == 1 {
			mir = v.Mirrors[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no channel at A: %+v", view())
		}
	}
	if mir.Channel != room || mir.Login != "helper" {
		t.Fatalf("mirror: %+v", mir)
	}
	members := a.s.ch.Agents(mir.Here)
	if len(members) != 1 {
		t.Fatalf("agents of the mirror: %v", members)
	}
	agent := members[0]
	a.running(agent)
	// The turn is the B app's login's: its agent's ir as a guest's (no channel made).
	bApp := view().App
	if bApp == "" || !slices.Contains(a.s.ch.People(mir.Here), channel.AppMember(bApp)) {
		t.Fatalf("B's app at A: %q, people %v", bApp, a.s.ch.People(mir.Here))
	}
	if o, ok := a.s.originOf(agent); !ok || o.App != bApp || o.Login != gate.HostID {
		t.Errorf("whose turn: %+v %v", o, ok)
	}
	// Its usage counted to that login of B's app (the daemon's session.Options.Owner).
	if who, via := a.s.Owner(agent); who != bApp+"/"+gate.HostID || via != bApp {
		t.Errorf("usage counted to %q via %q", who, via)
	}
	if code := a.sat("agent-in:"+agent, "channel.create", createBody(api.NewSession{Cwd: a.work}), nil); code != 403 {
		t.Errorf("the agent of B's turn made a channel: %d", code)
	}
	// Its reply, at B, as A's login.
	b.waitSaid("socket", room, tok.App.ID+"/helper", "ok: ", "first LONGWAIT")
	a.waitSaid("socket", mir.Here, "ok: ", "first LONGWAIT")
	// At A, the mirror has B's words (by B's app's login, the agent called by its nick) and the reply.
	nick := a.s.ch.Nick(agent)
	a.waitSaid("socket", mir.Here, bApp+"/"+gate.HostID, "@"+nick+" first LONGWAIT")

	// No echo: as many messages a while later.
	count := func(l *live, ch string) int {
		n := 0
		for _, m := range l.said("socket", ch) {
			if !strings.Contains(m, " iridium ") { // Iridium's own lines (a member joined)
				n++
			}
		}
		return n
	}
	time.Sleep(time.Second)
	bn, an := count(b, room), count(a, mir.Here)
	time.Sleep(1500 * time.Millisecond)
	if count(b, room) != bn || count(a, mir.Here) != an || bn != 2 || an != 2 {
		t.Fatalf("an echo: B %d→%d, A %d→%d\nB: %s\nA: %s", bn, count(b, room), an, count(a, mir.Here),
			strings.Join(b.said("socket", room), "\n"), strings.Join(a.said("socket", mir.Here), "\n"))
	}

	// Words that name no one: context at A, nobody woken.
	b.send("socket", room, api.Send{Text: "just so you know @" + nick})
	a.waitSaid("socket", mir.Here, "just so you know ＠"+nick)
	time.Sleep(1500 * time.Millisecond)
	if count(b, room) != bn+1 || count(a, mir.Here) != an+1 {
		t.Fatalf("plain words woke it:\nB: %s\nA: %s", strings.Join(b.said("socket", room), "\n"), strings.Join(a.said("socket", mir.Here), "\n"))
	}
	var st api.SessionState
	if a.do("socket", "GET", "/v1/internal/sessions/"+agent, nil, &st); st.Status != api.StatusIdle {
		t.Errorf("the agent: %s", st.Status)
	}

	// Usage at A: B's app's (the tests' session manager has no Owner: by the app alone).
	var u api.Usage
	a.want(200, "socket", "GET", "/v1/internal/usage", nil, &u)
	if !slices.ContainsFunc(u.Rows, func(r api.UsageRow) bool { return r.Terminal == bApp }) {
		t.Errorf("usage: %+v", u.Rows)
	}

	// Stopped and run again (as a restart): it resumes; nothing twice; called again, it answers.
	a.s.links.Restart()
	for deadline := time.Now().Add(10 * time.Second); !view().Connected; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not linked again: %+v", view())
		}
	}
	time.Sleep(time.Second)
	if count(b, room) != bn+1 || count(a, mir.Here) != an+1 {
		t.Fatalf("again after a restart:\nB: %s\nA: %s", strings.Join(b.said("socket", room), "\n"), strings.Join(a.said("socket", mir.Here), "\n"))
	}
	b.send("socket", room, api.Send{Text: "@helper second"})
	b.waitSaid("socket", room, tok.App.ID+"/helper", "ok: ", "second")
	time.Sleep(time.Second)
	if count(b, room) != bn+3 || count(a, mir.Here) != an+3 || len(view().Mirrors) != 1 {
		t.Fatalf("after a restart:\nB: %s\nA: %s", strings.Join(b.said("socket", room), "\n"), strings.Join(a.said("socket", mir.Here), "\n"))
	}

	// Taken away: gone, its TOKEN with it.
	id := view().ID
	a.want(200, "socket", "DELETE", "/v1/internal/serverlinks/"+id, nil, nil)
	a.want(422, "socket", "DELETE", "/v1/internal/serverlinks/"+id, nil, nil)
	if b, _ := os.ReadFile(filepath.Join(a.cfg.StatePath(), serverlink.FileName)); strings.Contains(string(b), tok.Token) {
		t.Errorf("the TOKEN kept after the link is gone")
	}
}
