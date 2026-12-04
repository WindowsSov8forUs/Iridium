package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// An app is no guest (kumo, 2026-12-04: no 访客模式 of an app): it and its logins see every
// session, as the host does, named in its people or not.
func TestAppNoGuest(t *testing.T) {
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
		t.Fatalf("an app sees every session: %d", n)
	}
	l.want(200, app.Token, "GET", "/v1/internal/sessions/"+inB, nil, nil)
	c := caller{Identity: gate.Identity{App: app.App.ID, Name: "bot"}}
	if err := l.s.needNonGuest(c); err != nil {
		t.Fatalf("an app: %v", err)
	}
	now := time.Now()
	l.s.st.AddLogin(app.App.ID, "u1", "u1", 20, now)
	if ok, err := l.s.st.ApproveLogin(app.App.ID, "u1", now); !ok || err != nil {
		t.Fatal(ok, err)
	}
	st, err := l.s.m.State(inB)
	if err != nil {
		t.Fatal(err)
	}
	if !l.s.seenBy(caller{Identity: gate.Identity{App: app.App.ID, Login: "u1"}}, st.Session) {
		t.Fatal("an app's login: every session")
	}
	// One that is no app there (removed since, never there) is not let past as one.
	if l.s.needNonGuest(caller{Identity: gate.Identity{App: "gone", Name: "gone"}}) == nil {
		t.Fatal("an app not there")
	}
}

// A guest login of ir_web (none is made yet but by an invite that says nothing of it) enters only its
// channels and manages nothing; one not a guest, as every login there before 2026-11-30 is, sees
// and does all.
func TestGuestAndNonGuestLogins(t *testing.T) {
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
	l.s.guestChanged(info.ID)
	guest := caller{Identity: gate.Identity{App: gate.WebApp, Login: info.ID, Name: "guest"}}
	nonGuest := caller{Identity: gate.Identity{App: gate.WebApp, Login: l.addPanel("kumo"), Name: "kumo"}}
	tok := l.s.webToken
	all := l.sessions("socket")
	if got := l.s.filterSessions(guest, all); len(got) != 1 || got[0].ID != inA {
		t.Fatalf("a guest's channels: %+v", got)
	}
	if got := l.s.filterSessions(nonGuest, all); len(got) != len(all) {
		t.Fatalf("a non-guest login's: %+v", got)
	}
	if code := l.asLogin(tok, info.ID, "GET", "/v1/internal/sessions/"+inB, nil, nil); code != 422 {
		t.Fatalf("a channel not its own: %d", code)
	}
	if code := l.asLogin(tok, info.ID, "GET", "/v1/internal/sessions/"+inA, nil, nil); code != 200 {
		t.Fatalf("its channel: %d", code)
	}
	if sb := (satoriBackend{l.s}); !sb.Sees(satori.Caller{App: gate.WebApp, Login: info.ID, Self: guest}, inA) || sb.Sees(satori.Caller{App: gate.WebApp, Login: info.ID, Self: guest}, inB) {
		t.Fatal("Satori's channels")
	}
	var me api.Me
	if l.asLogin(tok, info.ID, "GET", "/v1/internal/me", nil, &me); !me.Guest {
		t.Fatalf("guest, said not a guest: %+v", me)
	}
	if me = (api.Me{}); l.asLogin(tok, nonGuest.Login, "GET", "/v1/internal/me", nil, &me) != 200 || me.Guest {
		t.Fatalf("not a guest, not said so: %+v", me)
	}
	for name, c := range map[string]struct {
		c    caller
		want bool
	}{"guest": {guest, false}, "not a guest": {nonGuest, true}, "host": {caller{Identity: localIdentity, socket: true}, true}} {
		if l.s.manager(c.c) != c.want || l.s.mayApprove(c.c) != c.want || (l.s.needNonGuest(c.c) == nil) != c.want {
			t.Errorf("%s: manages, approves, not a guest: want %v", name, c.want)
		}
	}
	// What only who manages may do: refused.
	for _, r := range []struct{ method, path string }{
		{"GET", "/v1/internal/settings"}, {"GET", "/v1/internal/quota"}, {"POST", "/v1/internal/invites"},
		{"GET", "/v1/internal/folders"}, {"PUT", "/v1/internal/settings"},
	} {
		if code := l.asLogin(tok, info.ID, r.method, r.path, map[string]any{}, nil); code != 403 {
			t.Errorf("%s %s by a guest: %d", r.method, r.path, code)
		}
	}
	var as api.Apps
	if l.asLogin(tok, info.ID, "GET", "/v1/internal/apps", nil, &as); as.Full {
		t.Error("a guest gets the whole list")
	}
	if l.asLogin(tok, nonGuest.Login, "GET", "/v1/internal/apps", nil, &as); !as.Full {
		t.Error("a login not a guest does not get the whole list")
	}
	for _, lg := range as.Logins {
		if lg.App == gate.WebApp && lg.Guest != (lg.ID == info.ID) {
			t.Errorf("%s, a guest: %v", lg.Name, lg.Guest)
		}
	}
}

// An invite makes a login not a guest; one that says nothing of it (or from before) a guest; the
// first-run link's, one not a guest.
func TestInviteGuest(t *testing.T) {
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
		return l.s.nonGuest(caller{Identity: gate.Identity{App: gate.WebApp, Login: info.ID}})
	}
	if _, err := l.s.makeInvite("pad", inviteSlot{}); err != nil {
		t.Fatal(err)
	}
	var slot []byte
	for _, i := range l.s.web().Invites() {
		if i.Name == "pad" {
			slot = i.Perms
		}
	}
	if !join("pad", webapp.Joined{Perms: slot}) {
		t.Errorf("an invite's login a guest: %s", slot)
	}
	if join("old", webapp.Joined{Perms: []byte(`{"_perms":{"agents":["codex"],"scope":["*"]}}`)}) || join("none", webapp.Joined{}) {
		t.Error("an invite saying nothing of it made a login not a guest")
	}
	if !join("first", webapp.Joined{Setup: true}) {
		t.Error("the first-run link's login a guest")
	}
	if g, _ := l.s.st.LoginGuest("nobody"); !g {
		t.Error("one not there, not a guest")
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

// What was open to any login of ir_web, now its own or a non-guest's: another login's passkey
// link, another's GitHub unbound, another's GitHub token in a turn (the machine's own login, none
// bound, as before for every turn).
func TestNonGuestOnly(t *testing.T) {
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
	l.s.joined(webapp.Joined{Endpoint: info}) // guest
	if err := l.s.st.SetLoginChannels(info.ID, []string{ch}); err != nil {
		t.Fatal(err)
	}
	l.s.guestChanged(info.ID)
	guest := gate.Identity{App: gate.WebApp, Login: info.ID, Name: "guest"}
	kumo := l.addPanel("kumo")
	nonGuest := gate.Identity{App: gate.WebApp, Login: kumo, Name: "kumo"}
	web := l.s.webToken
	pk := func(login string) string { return "/v1/internal/apps/ir_web/logins/" + login + "/passkeys" }

	// A passkey bound: by the login itself, guest or not; never for another. A link issued
	// for a login: by one not a guest.
	if code := l.asLogin(web, info.ID, "POST", pk(kumo)+"/options", nil, nil); code != 403 {
		t.Errorf("a guest binds another's passkey: %d", code)
	}
	if code := l.asLogin(web, info.ID, "POST", pk(info.ID)+"/options", nil, nil); code != 200 {
		t.Errorf("a guest binds its own: %d", code)
	}
	if code := l.asLogin(web, kumo, "POST", pk(info.ID)+"/options", nil, nil); code != 403 {
		t.Errorf("a login not a guest binds another's: %d", code)
	}
	if code := l.asLogin(web, kumo, "POST", pk(kumo)+"/options", nil, nil); code != 200 {
		t.Errorf("a login not a guest binds its own: %d", code)
	}
	if code := l.asLogin(web, info.ID, "POST", "/v1/internal/invites", api.NewInvite{Login: info.ID}, nil); code != 403 {
		t.Errorf("a guest issues itself a link: %d", code)
	}
	if code := l.asLogin(web, kumo, "POST", "/v1/internal/invites", api.NewInvite{Login: info.ID}, nil); code != 200 {
		t.Errorf("a login not a guest issues another a link: %d", code)
	}

	// Another's GitHub token: in a non-guest's turn only; one's own (none here) as before.
	agent := "agent-in:" + ch
	l.s.noteOrigin(caller{Identity: guest}, ch, "")
	l.want(403, agent, "GET", "/v1/internal/github/token?user=@otae-1204", nil, nil)
	l.want(204, agent, "GET", "/v1/internal/github/token", nil, nil)
	l.s.noteOrigin(caller{Identity: nonGuest}, ch, "")
	var got api.GitHubToken
	if l.want(200, agent, "GET", "/v1/internal/github/token?user=@otae-1204", nil, &got); got.Token != tok {
		t.Errorf("a non-guest turn names another: %+v", got)
	}
	l.s.noteOrigin(caller{Identity: localIdentity}, ch, "")
	if l.want(200, agent, "GET", "/v1/internal/github/token", nil, &got); got.Token != tok {
		t.Errorf("the host's turn: %+v", got)
	}

	// Another's GitHub unbound: one not a guest only.
	if code := l.asLogin(web, info.ID, "DELETE", "/v1/internal/github/local", nil, nil); code != 403 {
		t.Errorf("a guest unbinds another's: %d", code)
	}
	if code := l.asLogin(web, info.ID, "DELETE", "/v1/internal/github", nil, nil); code != 200 {
		t.Errorf("its own (none): %d", code)
	}
	if code := l.asLogin(web, kumo, "DELETE", "/v1/internal/github/local", nil, nil); code != 200 {
		t.Errorf("a login not a guest unbinds another's: %d", code)
	}
}
