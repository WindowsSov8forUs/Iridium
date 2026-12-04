package server

import (
	"encoding/json"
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
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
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
		Offered: []serverlink.OfferState{{Login: "helper", Agent: "nosuch"}}}, nil)
	a.want(403, "agent", "POST", "/v1/internal/serverlinks", serverlink.NewLink{URL: b.base, Token: tok.Token,
		Offered: []serverlink.OfferState{{Login: "helper", Agent: api.AgentClaude}}}, nil)
	var raw string
	a.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{Name: "B", URL: b.base, Token: tok.Token,
		Offered: []serverlink.OfferState{{Login: "helper", Agent: api.AgentClaude}}}, &raw)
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

// linkedPair is two Iridiums, A linked to B: B's app "alpha" made by hand, a room at B whose
// people name A's login "helper" (A's claude), the login approved, the link up.
func linkedPair(t *testing.T) (b, a *live, tok api.Token, room string, view func() serverlink.View) {
	t.Helper()
	b, a = start(t), start(t)
	b.want(200, "socket", "POST", "/v1/internal/apps", api.NewApp{Name: "alpha"}, &tok)
	room = b.create(200, "socket", api.NewSession{Cwd: b.work})
	b.want(200, "socket", "PUT", "/v1/internal/channels/"+room+"/people",
		api.People{People: append(slices.Clone(DefaultPeople), channel.PersonMember(tok.App.ID, "helper"))}, nil)
	a.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{Name: "B", URL: b.base, Token: tok.Token,
		Offered: []serverlink.OfferState{{Login: "helper", Agent: api.AgentClaude}}}, nil)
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
	view = func() serverlink.View {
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
	return b, a, tok, room, view
}

// An ask of A's agent in a turn one of B's people began is a card at B (docs/link.md "提问"): a
// message of A's login there with the ask itself, for that person. A question is theirs to answer
// from B, not another's of B; a step's approval waits on A's own people, and B is told how it
// went. None of it is given to B's agents as words.
func TestServerLinkAsks(t *testing.T) {
	t.Parallel()
	b, a, tok, room, view := linkedPair(t)
	helper := tok.App.ID + "/helper"
	type row struct {
		id string
		d  satori.LogData
	}
	// The asks' messages at B, as a page lists them.
	asks := func() []row {
		t.Helper()
		var page satori.BidiList[satori.Message]
		b.wantSat(200, "socket", "message.list", map[string]any{"channel_id": room, "limit": 200}, &page)
		var out []row
		for _, m := range page.Data {
			var d satori.LogData
			if raw, err := json.Marshal(m.Data); err == nil {
				_ = json.Unmarshal(raw, &d)
			}
			if m.User != nil && m.User.ID == helper && d.Far && d.Asked != nil {
				out = append(out, row{m.ID, d})
			}
		}
		return out
	}
	wait := func(what string, n int, ok func(row) bool) row {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(30 * time.Millisecond) {
			rs := asks()
			if len(rs) == n && ok(rs[n-1]) {
				return rs[n-1]
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %+v\nB: %s", what, rs, strings.Join(b.said("socket", room), "\n"))
			}
		}
	}
	other := b.addPanel("other")

	// A question, of the turn B's host began.
	if code, _ := b.send("socket", room, api.Send{Text: "@helper please QUESTION"}); code != 200 {
		t.Fatalf("said at B: %d", code)
	}
	q := wait("the question at B", 1, func(r row) bool { return len(r.d.Ask) > 0 })
	var ask api.Ask
	if err := json.Unmarshal(q.d.Ask, &ask); err != nil || ask.Kind != "question" || ask.Card == nil || ask.Card.ID != "far:"+room+":"+q.id || q.d.For != gate.HostID || q.d.Asked.Kind != "question" {
		t.Fatalf("the question: %v %+v card %+v for %q asked %+v", err, ask, ask.Card, q.d.For, q.d.Asked)
	}
	answer := map[string]any{"id": ask.Card.ID, "choices": []string{"0.1", "1.0"}}
	// Another of B's people: not theirs; a message that is no ask: no such.
	if code := b.satAs(other, "internal/button", answer, nil); code != 403 {
		t.Errorf("another answers it at B: %d", code)
	}
	if code := b.sat("socket", "internal/button", map[string]any{"id": "far:" + room + ":1", "choices": []string{"0.1"}}, nil); code == 200 {
		t.Errorf("a message that is no ask answered")
	}
	// The one who asked for the turn: answered at A as B's login, the agent goes on.
	b.wantSat(200, "socket", "internal/button", answer, nil)
	// (The tests' agent, answered, says its input back.)
	b.waitSaid("socket", room, helper, "ok: ", "please QUESTION")
	// Over, and who answered it (told as the agent took the answer, or just after).
	if done := wait("the question over at B", 1, func(r row) bool { return len(r.d.Ask) == 0 && r.d.Answer != nil }); done.d.For != "" {
		t.Errorf("an ask over still for %q", done.d.For)
	}
	mir := view().Mirrors[0]

	// A step's approval: shown at B, not B's to give (a guest at A); A's own person gives it.
	agent := a.s.ch.Agents(mir.Here)[0]
	if code, _ := b.send("socket", room, api.Send{Text: "@helper please ASK"}); code != 200 {
		t.Fatalf("said at B: %d", code)
	}
	p := wait("the step at B", 2, func(r row) bool { return len(r.d.Ask) > 0 })
	if err := json.Unmarshal(p.d.Ask, &ask); err != nil || ask.Kind != "permission" || p.d.For != gate.HostID {
		t.Fatalf("the step: %v %+v for %q", err, ask, p.d.For)
	}
	b.wantSat(200, "socket", "internal/button", map[string]any{"id": ask.Card.ID, "option": session.OptionAllow}, nil)
	time.Sleep(time.Second)
	var st api.SessionState
	if a.want(200, "socket", "GET", "/v1/internal/sessions/"+agent, nil, &st); len(st.Asks) != 1 {
		t.Fatalf("B's person approved A's step: %+v", st.Asks)
	}
	if code := a.answer("socket", api.CardAnswer{Card: session.AskCardID(agent, st.Asks[0].RequestID), Option: session.OptionAllow}); code != 200 {
		t.Fatalf("A's person approves: %d", code)
	}
	if over := wait("the step over at B", 2, func(r row) bool { return len(r.d.Ask) == 0 && r.d.Answer != nil }); over.d.Answer.Option != session.OptionAllow {
		t.Errorf("how the step went: %+v", over.d.Answer)
	}
}

func init() { serverlink.PairEvery = 30 * time.Millisecond }

// A link made with no TOKEN pairs at B (docs/link.md "建立"): this Iridium asks B's pairing route
// by its name, both show the code, and a person at B allowing it once gives the TOKEN and
// approves the offered logins with it. Denied, it stays so till asked again.
func TestServerLinkPairs(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	views := func() []serverlink.View {
		t.Helper()
		var vs []serverlink.View
		a.want(200, "socket", "GET", "/v1/internal/serverlinks", nil, &vs)
		return vs
	}
	// The link's view once ok says so of it, and B's pairing need by then.
	until := func(id, what string, ok func(v serverlink.View) bool) serverlink.View {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			for _, v := range views() {
				if v.ID == id && ok(v) {
					return v
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %+v", what, views())
			}
		}
	}
	pairNeed := func(name string) api.Need {
		t.Helper()
		var ns api.Needs
		b.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
		for _, n := range ns.Pending {
			if n.Kind == api.NeedAppJoin && n.Name == name {
				return n
			}
		}
		t.Fatalf("no pairing need for %s at B: %+v", name, ns)
		return api.Need{}
	}
	var made serverlink.View
	a.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{Name: "B", URL: b.base, As: "east",
		Offered: []serverlink.OfferState{{Login: "helper", Agent: api.AgentClaude}, {Login: "second", Agent: api.AgentClaude}}}, &made)
	v := until(made.ID, "no code", func(v serverlink.View) bool { return v.Pairing == "pending" && v.Code != "" })
	nd := pairNeed("east")
	if nd.Code != v.Code || nd.Pair == nil || nd.Pair.Type != "iridium" || len(nd.Pair.Logins) != 2 || nd.Pair.Logins[0].ID != "helper" {
		t.Fatalf("B's need %+v (pair %+v), A shows %s", nd, nd.Pair, v.Code)
	}
	b.want(200, "socket", "POST", "/v1/internal/needs/"+nd.ID, api.NeedAnswer{Allow: true}, nil)
	v = until(made.ID, "not linked", func(v serverlink.View) bool {
		return v.Connected && v.Pairing == "" && v.Offered[0].State == "ok" && v.Offered[1].State == "ok"
	})
	if v.Code != "" {
		t.Fatalf("a paired link still shows a code: %+v", v)
	}
	// No login waits at B: they came approved with the pairing.
	var ns api.Needs
	b.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
	if len(ns.Pending) != 0 {
		t.Fatalf("needs left at B: %+v", ns.Pending)
	}
	var apps api.Apps
	b.want(200, "socket", "GET", "/v1/internal/apps", nil, &apps)
	if !slices.ContainsFunc(apps.Apps, func(x api.App) bool { return x.Name == "east" && x.Type == "iridium" }) {
		t.Fatalf("B's apps: %+v", apps.Apps)
	}
	// The TOKEN is kept, never listed.
	raw, _ := json.Marshal(views())
	if tok := a.s.links.Tokens()[made.ID]; tok == "" || strings.Contains(string(raw), tok) {
		t.Fatalf("TOKEN kept %v, listed: %s", tok != "", raw)
	}

	// Another, denied at B: it stays denied; asked again, a new code waits.
	var two serverlink.View
	a.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{URL: b.base, As: "west",
		Offered: []serverlink.OfferState{{Login: "helper", Agent: api.AgentClaude}}}, &two)
	v = until(two.ID, "no code", func(v serverlink.View) bool { return v.Pairing == "pending" && v.Code != "" })
	first := v.Code
	a.want(400, "socket", "POST", "/v1/internal/serverlinks/"+two.ID+"/pair", nil, nil)
	b.want(200, "socket", "POST", "/v1/internal/needs/"+pairNeed("west").ID, api.NeedAnswer{Allow: false}, nil)
	until(two.ID, "not denied", func(v serverlink.View) bool { return v.Pairing == "denied" && v.Code == "" && !v.Connected })
	a.want(200, "socket", "POST", "/v1/internal/serverlinks/"+two.ID+"/pair", nil, nil)
	v = until(two.ID, "no new code", func(v serverlink.View) bool { return v.Pairing == "pending" && v.Code != "" })
	if nd := pairNeed("west"); nd.Code != v.Code {
		t.Fatalf("asked again: B's code %s, A's %s (first %s)", nd.Code, v.Code, first)
	}
	a.want(200, "socket", "DELETE", "/v1/internal/serverlinks/"+two.ID, nil, nil)
}
