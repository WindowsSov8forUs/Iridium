package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// Every app is limited, by a fixed rule (kumo, 2026-12-04): it sees only the channels whose
// people name it or its logins (everyone's, "*", does not count), speaks there and wakes the
// agents there. It makes no session, opens no folder and runs no command line. The host sees
// every one.
func TestAppLimited(t *testing.T) {
	t.Parallel()
	l := start(t)
	a, b := filepath.Join(l.work, "a"), filepath.Join(l.work, "b")
	for _, d := range []string{a, b} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	inA := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(a), Text: "one"})
	inB := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b), Text: "two"})
	l.waitReply("web", inA, "ok: one")
	l.waitReply("web", inB, "ok: two")

	app := l.newApp("bot")
	if list := l.sessions(app.Token); len(list) != 0 {
		t.Fatalf("named nowhere, it sees: %+v", list)
	}
	// Everyone's channel is not one that names it.
	l.want(200, "web", "PUT", "/v1/internal/channels/"+inA+"/people", api.People{People: []string{"*"}}, nil)
	if list := l.sessions(app.Token); len(list) != 0 {
		t.Fatalf("everyone's channel: %+v", list)
	}
	l.want(200, "web", "PUT", "/v1/internal/channels/"+inA+"/people", api.People{People: []string{l.s.appMember(app.App.ID)}}, nil)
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
	l.create(403, app.Token, api.NewSession{Agent: api.AgentClaude, Cwd: atHost(a), Text: "x"})
	l.want(403, app.Token, "GET", "/v1/internal/folders?path="+url.QueryEscape(atHost(a)), nil, nil)
	c := caller{Identity: gate.Identity{App: app.App.ID, Name: "bot"}}
	if err := l.s.needNonGuest(c); !access.IsDenied(err) {
		t.Fatalf("an app: %v", err)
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
	l.want(200, "web", "PUT", "/v1/internal/channels/"+inB+"/people", api.People{People: []string{l.s.loginID(app.App.ID, "u1")}}, nil)
	if !l.s.seenBy(u1, st(inB)) || l.s.seenBy(u2, st(inB)) || l.s.seenBy(c, st(inB)) {
		t.Fatal("one login named: that one alone")
	}

	// Its TOKEN says it is a guest.
	var me api.Me
	if l.want(200, app.Token, "GET", "/v1/internal/me", nil, &me); me.Bash {
		t.Fatalf("me: %+v", me)
	}
}

// A guest login of this node (none is made yet but by an invite that says nothing of it) enters only its
// channels and manages nothing; one not a guest, as every login there before 2026-11-30 is, sees
// and does all.
func TestGuestAndNonGuestLogins(t *testing.T) {
	t.Parallel()
	l := start(t)
	inA := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "one"})
	inB := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "two"})
	l.waitReply("web", inA, "ok: one")
	l.waitReply("web", inB, "ok: two")
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)

	info, err := l.s.gate().CreateWebLogin("guest")
	if err != nil {
		t.Fatal(err)
	}
	l.s.joined(webapp.Joined{Endpoint: info})
	l.nameLogin(inA, info.ID)

	guest := caller{Identity: l.s.webWho(info.ID, "guest")}
	nonGuest := caller{Identity: l.s.webWho(l.addPanel("kumo"), "kumo")}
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
	if sb := (satoriBackend{l.s}); !sb.Sees(satori.Caller{App: l.s.self, Login: info.ID, Self: guest}, inA) || sb.Sees(satori.Caller{App: l.s.self, Login: info.ID, Self: guest}, inB) {
		t.Fatal("Satori's channels")
	}
	var me api.Me
	if l.asLogin(tok, info.ID, "GET", "/v1/internal/me", nil, &me); me.Bash {
		t.Fatalf("guest, said not a guest: %+v", me)
	}
	if me = (api.Me{}); l.asLogin(tok, nonGuest.Login, "GET", "/v1/internal/me", nil, &me) != 200 || !me.Bash {
		t.Fatalf("not a guest, not said so: %+v", me)
	}
	for name, c := range map[string]struct {
		c    caller
		want bool
	}{"guest": {guest, false}, "not a guest": {nonGuest, true}, "host": {caller{Identity: localIdentity, socket: true}, true}} {
		if l.s.manager(c.c) != c.want || l.s.panel(c.c) != c.want || (l.s.needNonGuest(c.c) == nil) != c.want {
			t.Errorf("%s: manages, approves, not a guest: want %v", name, c.want)
		}
	}
	// What only who manages may do: refused.
	for _, r := range []struct{ method, path string }{
		{"GET", "/v1/internal/settings"}, {"GET", "/v1/internal/quota"}, {"POST", "/v1/internal/invites"},
		{"GET", "/v1/internal/folders?path=" + url.QueryEscape(atHost(""))}, {"PUT", "/v1/internal/settings"},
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
		if lg.App == l.s.self && lg.Bash == (lg.ID == info.ID) {
			t.Errorf("%s, a guest: %v", lg.Name, !lg.Bash)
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
		return l.s.nonGuest(caller{Identity: l.s.webWho(info.ID, "")})
	}
	if _, err := l.s.makeInvite("pad", inviteSlot{Access: store.Access{Bash: true}}); err != nil {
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
	if !l.s.guestLogin("nobody") {
		t.Error("one not there, not a guest")
	}
}

// Another's input joining a turn going on: the turn stays the first's (neither a guest);
// none going on, the input's own.
func TestJoinedOrigin(t *testing.T) {
	t.Parallel()
	l := start(t)
	l.s.noteOrigin(caller{Identity: l.s.webWho("pad0000000000000", "pad")}, "S1", "")
	if o := l.s.joinedOrigin("S1", localIdentity); o.Login != "pad0000000000000" {
		t.Errorf("joining S1's turn: %+v", o)
	}
	if o := l.s.joinedOrigin("S3", localIdentity); !o.Host() {
		t.Errorf("no turn: %+v", o)
	}
}

// What was open to any login of this node, now its own or a non-guest's: another login's passkey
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
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	l.want(200, "web", "PUT", "/v1/internal/github", api.SetGitHub{Token: tok}, nil) // the host's
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	info, err := l.s.gate().CreateWebLogin("guest")
	if err != nil {
		t.Fatal(err)
	}
	l.s.joined(webapp.Joined{Endpoint: info}) // guest
	l.nameLogin(ch, info.ID)

	guest := l.s.webWho(info.ID, "guest")
	kumo := l.addPanel("kumo")
	nonGuest := l.s.webWho(kumo, "kumo")
	web := l.s.webToken
	pk := func(login string) string { return "/v1/internal/apps/" + l.s.self + "/logins/" + login + "/passkeys" }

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
	l.s.noteOrigin(caller{Identity: l.s.meIdentity()}, ch, "")
	if l.want(200, agent, "GET", "/v1/internal/github/token", nil, &got); got.Token != tok {
		t.Errorf("the host's turn: %+v", got)
	}

	// Another's binding, addressed by the full member ID through either kind of client.
	member := l.s.personID(l.s.meID())
	l.want(404, "socket", "DELETE", "/v1/internal/github/", nil, nil)
	if code := l.asLogin(web, info.ID, "DELETE", "/v1/internal/github", nil, nil); code != 200 {
		t.Errorf("its own (none): %d", code)
	}
	for _, id := range []string{member, url.PathEscape(member)} {
		l.want(200, "socket", "PUT", "/v1/internal/github", api.SetGitHub{Token: tok}, nil)
		path := "/v1/internal/github/" + id
		if code := l.asLogin(web, info.ID, "DELETE", path, nil, nil); code != 403 {
			t.Errorf("a guest unbinds another's: %d", code)
		}
		l.want(200, agent, "GET", "/v1/internal/github/token", nil, nil)
		if code := l.asLogin(web, kumo, "DELETE", path, nil, nil); code != 200 {
			t.Errorf("a login not a guest unbinds another's: %d", code)
		}
		l.want(204, agent, "GET", "/v1/internal/github/token", nil, nil)
	}
}

func TestUnownedLinkAccess(t *testing.T) {
	w := newAccessWorldAs(t, true)
	s := w.l.s
	node := w.peer.App.ID
	const key = "link:peerlink"
	peer := gate.Identity{App: node, Node: true, Self: s.self, Login: "member"}
	if err := s.st.ChangeAccess(key, node+"/*", "", &store.Access{Bash: true}); err != nil {
		t.Fatal(err)
	}
	if !s.can(peer, key).Bash {
		t.Fatal("upgrade lost wildcard access")
	}
	if err := s.st.ChangeAccess(key, peer.ID(), "", &store.Access{Guilds: []int64{w.groupA}}); err != nil {
		t.Fatal(err)
	}
	if a := s.can(peer, key); a.Bash || !a.Allows(w.groupA) {
		t.Fatal("explicit entry lost")
	}
	peer.App = "other"
	if s.can(peer, key).Bash {
		t.Fatal("another node got wildcard access")
	}
}
