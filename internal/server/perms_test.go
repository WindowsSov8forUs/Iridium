package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// An app not trusted (one given less than all before 2026-11-30) sees only the channels whose
// people name it or its logins: everyone's ("*") does not count. It makes no session, opens no
// folder and runs no command line. A trusted app sees every one, as the host does.
func TestUntrustedApp(t *testing.T) {
	t.Parallel()
	l := start(t)
	a, b := filepath.Join(l.work, "a"), filepath.Join(l.work, "b")
	for _, d := range []string{a, b} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	inA := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: a, Text: "one"})
	inB := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: b, Text: "two"})
	l.waitReply("web", inA, "ok: one")
	l.waitReply("web", inB, "ok: two")

	app := l.newApp("bot")
	if n := len(l.sessions(app.Token)); n < 2 {
		t.Fatalf("a trusted app sees every session: %d", n)
	}
	l.want(200, "socket", "PUT", "/v1/internal/apps/bot/trusted", api.AppTrust{Trusted: false}, nil)
	if list := l.sessions(app.Token); len(list) != 0 {
		t.Fatalf("named nowhere, it sees: %+v", list)
	}
	// Everyone's channel is not one that names it.
	l.want(200, "web", "PUT", "/v1/internal/channels/"+inA+"/people", api.People{People: []string{"*"}}, nil)
	if list := l.sessions(app.Token); len(list) != 0 {
		t.Fatalf("everyone's channel: %+v", list)
	}
	l.want(200, "web", "PUT", "/v1/internal/channels/"+inA+"/people", api.People{People: []string{channel.AppMember(app.App.ID), "local/local"}}, nil)
	if list := l.sessions(app.Token); len(list) != 1 || list[0].ID != inA {
		t.Fatalf("the channel that names it: %+v", list)
	}
	l.want(200, app.Token, "GET", "/v1/internal/sessions/"+inA, nil, nil)
	// An agent of A: it names and wakes it, and does not see its session itself.
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+inA+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "helper"}, &ms)
	helper := ""
	for _, m := range ms.Members {
		if m.Nick == "helper" {
			helper = m.Session
		}
	}
	bc := caller{Identity: gate.Identity{App: app.App.ID}}
	if helper == "" || !l.s.mayWake(bc, inA, helper) || l.s.seesID(bc, helper) {
		t.Fatalf("an agent of its channel: woken, its session not seen: %q", helper)
	}
	if code, _ := l.send(app.Token, inA, api.Send{Text: "@helper hi"}); code != 200 {
		t.Fatalf("it names an agent of its channel: %d", code)
	}
	if sb := (satoriBackend{l.s}); !sb.Sees(satori.Caller{App: app.App.ID}, inA) || sb.Sees(satori.Caller{App: app.App.ID}, inB) {
		t.Fatal("Satori's channels")
	}
	if code, _ := l.send(app.Token, inA, api.Send{Text: "hello"}); code != 200 {
		t.Fatalf("it speaks where it is named: %d", code)
	}
	l.want(422, app.Token, "GET", "/v1/internal/sessions/"+inB, nil, nil)
	if code := l.sat(app.Token, "message.list", map[string]any{"channel_id": inB}, nil); code != 422 {
		t.Errorf("message.list where it is not named: %d", code)
	}
	l.want(422, app.Token, "POST", "/v1/internal/sessions/"+inB+"/stop", nil, nil)
	// No new session, no folders, no command lines.
	l.create(403, app.Token, api.NewSession{Agent: api.AgentClaude, Cwd: a, Text: "x"})
	l.want(403, app.Token, "GET", "/v1/internal/folders?path="+a, nil, nil)
	c := caller{Identity: gate.Identity{App: app.App.ID, Name: "bot"}}
	if err := l.s.needTrust(c); !access.IsDenied(err) {
		t.Fatalf("an app not trusted: %v", err)
	}
	// The host sees both.
	l.want(200, "socket", "GET", "/v1/internal/sessions/"+inB, nil, nil)

	// Its logins: the app named, every one; one login named, that one.
	now := time.Now()
	for _, id := range []string{"u1", "u2"} {
		l.s.st.AddLogin(app.App.ID, id, id, 20, now)
		if ok, err := l.s.st.ApproveLogin(app.App.ID, id, now); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	st := func(id string) api.Session {
		s, err := l.s.m.State(id)
		if err != nil {
			t.Fatal(err)
		}
		return s.Session
	}
	u1 := caller{Identity: gate.Identity{App: app.App.ID, Login: "u1"}}
	u2 := caller{Identity: gate.Identity{App: app.App.ID, Login: "u2"}}
	if !l.s.seenBy(u1, st(inA)) || !l.s.seenBy(u2, st(inA)) {
		t.Fatal("the app named: its logins")
	}
	l.want(200, "web", "PUT", "/v1/internal/channels/"+inB+"/people", api.People{People: []string{channel.PersonMember(app.App.ID, "u1"), "local/local"}}, nil)
	if !l.s.seenBy(u1, st(inB)) || l.s.seenBy(u2, st(inB)) || l.s.seenBy(c, st(inB)) {
		t.Fatal("one login named: that one alone")
	}

	// Trusted again: every one.
	l.want(200, "socket", "PUT", "/v1/internal/apps/bot/trusted", api.AppTrust{Trusted: true}, nil)
	if !l.s.seenBy(u2, st(inB)) || l.s.needTrust(c) != nil {
		t.Fatal("trusted again")
	}
}

// A basic login of ir_web (none is made yet but by an invite that says no class) enters only its
// channels and manages nothing; a trusted one, as every login there before 2026-11-30 is, sees
// and does all.
func TestBasicAndTrustedLogins(t *testing.T) {
	t.Parallel()
	l := start(t)
	inA := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "one"})
	inB := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "two"})
	l.waitReply("web", inA, "ok: one")
	l.waitReply("web", inB, "ok: two")
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)

	info, err := l.s.gate().CreateWebLogin("guest")
	if err != nil {
		t.Fatal(err)
	}
	l.s.joined(webapp.Joined{Endpoint: info})
	if err := l.s.st.SetLoginChannels(info.ID, []string{inA}); err != nil {
		t.Fatal(err)
	}
	l.s.trustChanged(info.ID)
	basic := caller{Identity: gate.Identity{App: gate.WebApp, Login: info.ID, Name: "guest"}}
	trusted := caller{Identity: gate.Identity{App: gate.WebApp, Login: l.addPanel("kumo"), Name: "kumo"}}
	tok := l.s.webToken
	all := l.sessions("socket")
	if got := l.s.filterSessions(basic, all); len(got) != 1 || got[0].ID != inA {
		t.Fatalf("a basic login's channels: %+v", got)
	}
	if got := l.s.filterSessions(trusted, all); len(got) != len(all) {
		t.Fatalf("a trusted login's: %+v", got)
	}
	if code := l.asLogin(tok, info.ID, "GET", "/v1/internal/sessions/"+inB, nil, nil); code != 422 {
		t.Fatalf("a channel not its own: %d", code)
	}
	if code := l.asLogin(tok, info.ID, "GET", "/v1/internal/sessions/"+inA, nil, nil); code != 200 {
		t.Fatalf("its channel: %d", code)
	}
	if sb := (satoriBackend{l.s}); !sb.Sees(satori.Caller{App: gate.WebApp, Login: info.ID, Self: basic}, inA) || sb.Sees(satori.Caller{App: gate.WebApp, Login: info.ID, Self: basic}, inB) {
		t.Fatal("Satori's channels")
	}
	var me api.Me
	if l.asLogin(tok, info.ID, "GET", "/v1/internal/me", nil, &me); me.Trusted {
		t.Fatalf("basic, said trusted: %+v", me)
	}
	if me = (api.Me{}); l.asLogin(tok, trusted.Login, "GET", "/v1/internal/me", nil, &me) != 200 || !me.Trusted {
		t.Fatalf("trusted, not said so: %+v", me)
	}
	for name, c := range map[string]struct {
		c    caller
		want bool
	}{"basic": {basic, false}, "trusted": {trusted, true}, "host": {caller{Identity: localIdentity, socket: true}, true}} {
		if l.s.manager(c.c) != c.want || l.s.mayApprove(c.c) != c.want || (l.s.needTrust(c.c) == nil) != c.want {
			t.Errorf("%s: manages, approves, trusted: want %v", name, c.want)
		}
	}
	// What only who manages may do: refused.
	for _, r := range []struct{ method, path string }{
		{"GET", "/v1/internal/settings"}, {"GET", "/v1/internal/quota"}, {"POST", "/v1/internal/invites"},
		{"PUT", "/v1/internal/pairing"}, {"GET", "/v1/internal/folders"}, {"PUT", "/v1/internal/settings"},
	} {
		if code := l.asLogin(tok, info.ID, r.method, r.path, map[string]any{}, nil); code != 403 {
			t.Errorf("%s %s by a basic login: %d", r.method, r.path, code)
		}
	}
	var as api.Apps
	if l.asLogin(tok, info.ID, "GET", "/v1/internal/apps", nil, &as); as.Full {
		t.Error("a basic login gets the whole list")
	}
	if l.asLogin(tok, trusted.Login, "GET", "/v1/internal/apps", nil, &as); !as.Full {
		t.Error("a trusted login does not get the whole list")
	}
	for _, lg := range as.Logins {
		want := api.ClassTrusted
		if lg.ID == info.ID {
			want = api.ClassBasic
		}
		if lg.App == gate.WebApp && lg.Class != want {
			t.Errorf("%s's class: %q", lg.Name, lg.Class)
		}
	}
}

// An invite makes a trusted login; one that says no class (or from before) a basic one; the
// first-run link's, a trusted one.
func TestInviteClass(t *testing.T) {
	t.Parallel()
	l := start(t)
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	join := func(name string, j webapp.Joined) bool {
		t.Helper()
		info, err := l.s.gate().CreateWebLogin(name)
		if err != nil {
			t.Fatal(err)
		}
		j.Endpoint = info
		l.s.joined(j)
		return l.s.trusted(caller{Identity: gate.Identity{App: gate.WebApp, Login: info.ID}})
	}
	if _, err := l.s.makeInvite("pad", inviteSlot{Class: api.ClassTrusted}); err != nil {
		t.Fatal(err)
	}
	var slot []byte
	for _, i := range l.s.web().Invites() {
		if i.Name == "pad" {
			slot = i.Perms
		}
	}
	if !join("pad", webapp.Joined{Perms: slot}) {
		t.Errorf("an invite's login not trusted: %s", slot)
	}
	if join("old", webapp.Joined{Perms: []byte(`{"_perms":{"agents":["codex"],"scope":["*"]}}`)}) || join("none", webapp.Joined{}) {
		t.Error("an invite with no class made a trusted login")
	}
	if !join("first", webapp.Joined{Setup: true}) {
		t.Error("the first-run link's login not trusted")
	}
	if c, _ := l.s.st.LoginClass("nobody"); c != store.ClassBasic {
		t.Errorf("one not there: %q", c)
	}
}

// A turn is for the person who started it: an agent's ir in it, and what that agent starts or
// sends, act as that login, down the chain.
func TestTurnOrigin(t *testing.T) {
	t.Parallel()
	l := start(t)
	web := caller{Identity: gate.Identity{App: gate.WebApp, Login: "pad0000000000000", Name: "pad"}}
	l.s.noteOrigin(web, "S1", "")
	agentInS1 := caller{Identity: localIdentity, socket: true, agent: true, session: "S1"}
	l.s.noteOrigin(agentInS1, "S2", "")
	if o, ok := l.s.originOf("S2"); !ok || o.Login != "pad0000000000000" {
		t.Fatalf("S2's turn: %+v %v", o, ok)
	}
	// A person's own message starts a turn of their own.
	l.s.noteOrigin(caller{Identity: localIdentity, socket: true}, "S2", "")
	if o, _ := l.s.originOf("S2"); !o.Host() {
		t.Fatalf("the host's turn: %+v", o)
	}
}

// What was open to any login of ir_web, now its own or a trusted one's: another login's passkey
// link, another's GitHub unbound, another's GitHub token in a turn (the machine's own login, none
// bound, as before for every turn).
func TestTrustedOnly(t *testing.T) {
	const tok = "github_pat_0123456789abcdef"
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"login":"otae-1204","id":77999307,"avatar_url":"https://a/x.png"}`))
	}))
	defer gh.Close()
	was := githubAPI
	githubAPI = gh.URL
	defer func() { githubAPI = was }()

	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	l.want(200, "web", "PUT", "/v1/internal/github", api.SetGitHub{Token: tok}, nil) // the host's
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	info, err := l.s.gate().CreateWebLogin("guest")
	if err != nil {
		t.Fatal(err)
	}
	l.s.joined(webapp.Joined{Endpoint: info}) // basic
	if err := l.s.st.SetLoginChannels(info.ID, []string{ch}); err != nil {
		t.Fatal(err)
	}
	l.s.trustChanged(info.ID)
	basic := gate.Identity{App: gate.WebApp, Login: info.ID, Name: "guest"}
	kumo := l.addPanel("kumo")
	trusted := gate.Identity{App: gate.WebApp, Login: kumo, Name: "kumo"}
	web := l.s.webToken
	pk := func(login string) string { return "/v1/internal/apps/ir_web/logins/" + login + "/passkeys" }

	// Passkey links: one's own, or a trusted one's for another.
	if code := l.asLogin(web, info.ID, "POST", pk(kumo), nil, nil); code != 403 {
		t.Errorf("a basic login makes another's passkey link: %d", code)
	}
	if code := l.asLogin(web, info.ID, "POST", pk(info.ID), nil, nil); code != 200 {
		t.Errorf("its own: %d", code)
	}
	if code := l.asLogin(web, kumo, "POST", pk(info.ID), nil, nil); code != 200 {
		t.Errorf("a trusted login's for another: %d", code)
	}

	// Another's GitHub token: in a trusted one's turn only; one's own (none here) as before.
	agent := "agent-in:" + ch
	l.s.noteOrigin(caller{Identity: basic}, ch, "")
	l.want(403, agent, "GET", "/v1/internal/github/token?user=@otae-1204", nil, nil)
	l.want(204, agent, "GET", "/v1/internal/github/token", nil, nil)
	l.s.noteOrigin(caller{Identity: trusted}, ch, "")
	var got api.GitHubToken
	if l.want(200, agent, "GET", "/v1/internal/github/token?user=@otae-1204", nil, &got); got.Token != tok {
		t.Errorf("a trusted turn names another: %+v", got)
	}
	l.s.noteOrigin(caller{Identity: localIdentity}, ch, "")
	if l.want(200, agent, "GET", "/v1/internal/github/token", nil, &got); got.Token != tok {
		t.Errorf("the host's turn: %+v", got)
	}

	// Another's GitHub unbound: a trusted person only.
	if code := l.asLogin(web, info.ID, "DELETE", "/v1/internal/github/local", nil, nil); code != 403 {
		t.Errorf("a basic login unbinds another's: %d", code)
	}
	if code := l.asLogin(web, info.ID, "DELETE", "/v1/internal/github", nil, nil); code != 200 {
		t.Errorf("its own (none): %d", code)
	}
	if code := l.asLogin(web, kumo, "DELETE", "/v1/internal/github/local", nil, nil); code != 200 {
		t.Errorf("a trusted login unbinds another's: %d", code)
	}
}
