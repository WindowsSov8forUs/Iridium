package server

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

func TestContinuationOrigin(t *testing.T) {
	rig := newRestartRig(t)
	s := &Server{st: rig.st, route: route.New(rig.st), logf: t.Logf}
	const id = "sample"
	for i, label := range []string{"A", "B"} {
		in := session.NewInputID()
		s.noteInput(id, in, gate.Identity{App: "sample", Login: label})
		if _, err := s.route.Add(route.Call{Session: id, Input: in, Channel: "c", Seq: int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
		notice := session.Notice{Kind: session.NoticeTaken, Session: id, Turn: "t", Text: in}
		s.route.Watch(notice)
		s.originNotice(notice)
		if i == 0 {
			n := session.Notice{Kind: session.NoticeTurnStart, Session: id, Turn: "t", Input: in}
			s.route.Watch(n)
			s.originNotice(n)
		}
	}
	initial, _ := s.originOf(id)
	call, ok := s.route.Of(id, "t")
	if !ok {
		t.Fatal("missing call")
	}
	s.originNotice(session.Notice{Kind: session.NoticeTurnEnd, Session: id, Turn: "t"})
	resumed, _ := s.inputOrigin(id, call.Input)
	t.Logf("current=%s selectedMessage=%d continuation=%s", initial.Login, call.Seq, resumed.Login)
	if initial.Login != "A" || call.Seq != 2 || initial.Login != resumed.Login {
		t.Error("continuation did not keep original participant")
	}
	restarted := &Server{st: rig.st, route: route.New(rig.st), logf: t.Logf}
	restarted.noteInput(id, "", gate.Identity{App: "sample", Login: "C"})
	if o, ok := restarted.inputOrigin(id, call.Input); !ok || o.Login != "A" {
		t.Errorf("lost owner on restart: %+v", o)
	}
	if _, ok := restarted.inputOrigin(id, "missing"); ok {
		t.Error("unrelated session input became the owner")
	}
	host := relayHost{s: restarted}
	if o, ok := host.OriginOfInput(id, "missing", "missing"); !ok || o.Login != unknownOrigin {
		t.Error("missing source fell back to another login")
	}
}

func TestLinkTurnRoles(t *testing.T) {
	a, b := start(t), start(t)
	pairBoth(t, a, b)
	id, ok := a.s.links.Of(b.s.self)
	if !ok {
		t.Fatal("missing link")
	}
	if err := a.s.st.DropAccess("link:" + id); err != nil {
		t.Fatal(err)
	}
	who := b.s.personID(b.s.meID())
	a.want(200, "socket", "PUT", grantPath("link:"+id, who), api.MachineGrant{Admin: true, Bash: true}, nil)
	path := "/v1/internal/roles?node=" + a.s.self
	b.want(200, "web", "GET", path, nil, nil)
	const sid = "caller-session"
	input := session.NewInputID()
	b.s.noteInput(sid, input, b.s.webWho(b.s.meID(), "initiator"))
	b.s.originNotice(session.Notice{Kind: session.NoticeTurnStart, Session: sid, Turn: "t", Input: input})
	b.want(200, "agent", "GET", path, nil, nil)
	other := b.addGuest("observer")
	in := session.NewInputID()
	b.s.noteInput(sid, in, b.s.webWho(other, "observer"))
	b.s.originNotice(session.Notice{Kind: session.NoticeTaken, Session: sid, Turn: "t", Text: in})
	b.want(200, "agent", "GET", path, nil, nil)
	a.want(200, "socket", "PUT", grantPath("link:"+id, who), api.MachineGrant{Harness: []string{}}, nil) // a row of nothing: no row is the Link's default
	b.want(403, "agent", "GET", path, nil, nil)
}

func TestBotChannelScope(t *testing.T) {
	l := start(t)
	var bot api.Token
	l.want(200, "socket", "POST", "/v1/internal/apps", api.NewApp{Name: "reader"}, &bot)
	name := l.botOf(bot.App.ID)
	login := l.s.loginID(bot.App.ID, name)
	l.want(422, "socket", "PUT", grantPath(store.Host, l.s.loginID(bot.App.ID, "unapproved")), api.MachineGrant{All: true}, nil)
	room := l.create(200, "socket", api.NewSession{Agent: "claude", Cwd: atHost(l.work), Members: &api.ChannelSetup{People: []string{login}}})
	o := l.s.identity(bot.App.ID, name, "reader")
	if !l.s.entersHere(caller{Identity: o}, room) {
		t.Fatal("named bot cannot enter its channel")
	}
	if l.s.entersHere(caller{Identity: l.s.identity(bot.App.ID, "other", "")}, room) {
		t.Fatal("another login inherited bot membership")
	}
	const sid = "caller-session"
	input := session.NewInputID()
	l.s.noteInput(sid, input, o)
	l.s.originNotice(session.Notice{Kind: session.NoticeTurnStart, Session: sid, Turn: "bot", Input: input})
	l.want(403, "agent", "GET", "/v1/internal/serverlinks", nil, nil)
	l.want(403, "agent", "GET", "/v1/internal/harness", nil, nil)
}

func TestPendingComputerGrantRestarts(t *testing.T) {
	rig := newRestartRig(t)
	fresh := func() *needs {
		n := newNeeds(hub.New())
		n.restoreGrants(rig.st, t.Logf)
		return n
	}
	first := fresh()
	first.add(api.NeedSecretSet, "example", "user", "s1")
	request := api.Need{Kind: api.NeedComputerGrant, Computer: "box", Session: "s1", Shell: true, GrantTurn: "turn", GrantInput: "first"}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			first.addUnless(func(n api.Need) bool {
				return n.Kind == request.Kind && n.Computer == request.Computer && n.Session == request.Session
			}, request)
		})
	}
	wg.Wait()
	second := fresh()
	cards := second.pending().Pending
	if len(cards) != 1 || cards[0].Kind != request.Kind || cards[0].Computer != request.Computer || !cards[0].Shell {
		t.Fatal("restore should keep only one computer request")
	}
	card := cards[0]
	if n, ok := first.lookup(card.ID, true); !ok || n.ExpiresAt != card.ExpiresAt {
		t.Fatal("changed request identity or extended deadline")
	}
	if taken, ok := second.take(card.ID); !ok || taken.GrantTurn != request.GrantTurn || taken.GrantInput != request.GrantInput {
		t.Fatal("request lost its turn or could not be claimed")
	}
	if _, ok := second.take(card.ID); ok {
		t.Fatal("two devices claimed the same request")
	}
	third := fresh()
	if len(third.pending().Pending) != 0 {
		t.Fatal("in-flight decision replayed after restart")
	}
	expired := third.addNeed(request)
	third.mu.Lock()
	third.pruneLocked(time.UnixMilli(expired.ExpiresAt))
	third.mu.Unlock()
	if len(fresh().pending().Pending) != 0 {
		t.Fatal("expired request resurrected")
	}
}

func TestManagedAppRoles(t *testing.T) {
	l := start(t)
	var app, other api.Token
	l.want(200, "socket", "POST", "/v1/internal/apps", api.NewApp{Name: "client"}, &app)
	l.want(200, "socket", "POST", "/v1/internal/apps", api.NewApp{Name: "other"}, &other)
	admin := l.addGuest("admin")
	l.want(200, "socket", "PUT", grantPath(store.Host, l.s.personID(admin)), api.MachineGrant{Admin: true}, nil)
	appPath := "/v1/internal/apps/" + app.App.ID
	toggle := func(login string, path string, on bool, want int) {
		t.Helper()
		if code := l.asLogin(l.s.webToken, login, "PUT", path+"/managed-logins", map[string]bool{"on": on}, nil); code != want {
			t.Fatalf("setting login policy: status %d, want %d", code, want)
		}
	}
	get := func(token, login string, want int) api.Me {
		t.Helper()
		var me api.Me
		h := http.Header{HeaderLogin: {login}, "Authorization": {"Bearer " + token}}
		if code := l.doWith("", "GET", "/v1/internal/me", nil, &me, h); code != want {
			t.Fatalf("login %q: status %d, want %d", login, code, want)
		}
		return me
	}
	get(app.Token, "pending", 403)
	toggle(admin, appPath, true, 200)
	get(app.Token, "pending", 403)
	if me := get(app.Token, "member", 200); me.All || me.Admin || me.Bash {
		t.Fatal("automatic approval granted host access")
	}
	get(other.Token, "member", 403)
	who := l.s.loginID(app.App.ID, "member")
	role := grantPath(store.Host, who)
	put := func(grant api.MachineGrant, want int) {
		t.Helper()
		if code := l.asLogin(l.s.webToken, admin, "PUT", role, grant, nil); code != want {
			t.Fatalf("ordinary admin granting app role: status %d, want %d", code, want)
		}
	}
	// Any Member can grant Restricted or Member on a managed app login.
	put(api.MachineGrant{All: true}, 200)
	if me := get(app.Token, "member", 200); !me.All || me.Admin || me.Bash || me.Master {
		t.Fatal("approved login did not get its assigned User role")
	}
	put(api.MachineGrant{Admin: true, Bash: true}, 200)
	put(api.MachineGrant{Admin: true}, 200)
	if me := get(app.Token, "member", 200); !me.Admin || !me.Bash || me.Master {
		t.Fatal("approved login did not get its merged Admin role")
	}
	target := grantPath(store.Host, l.s.personID(l.addGuest("target")))
	appCannotEditRoster := func() {
		t.Helper()
		for _, method := range []string{"PUT", "DELETE"} {
			if code := l.asLogin(app.Token, "member", method, target, api.MachineGrant{Admin: true}, nil); code != http.StatusForbidden {
				t.Fatalf("app login editing host roster with %s: status %d, want 403", method, code)
			}
		}
	}
	appCannotEditRoster()
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	if code := l.asLogin(app.Token, "member", "POST", "/v1/internal/invites", api.NewInvite{Name: "guest"}, nil); code != http.StatusForbidden {
		t.Fatalf("app login issuing a web invite: status %d, want 403", code)
	}
	need := l.s.asks.add(api.NeedInvite, "native", "agent", "")
	if code := l.asLogin(app.Token, "member", "POST", "/v1/internal/needs/"+need.ID, api.NeedAnswer{Allow: true}, nil); code != http.StatusForbidden {
		t.Fatalf("app login approving a web invite: status %d, want 403", code)
	}
	toggle(admin, appPath, false, 200)
	get(app.Token, "after-disable", 403)
	if me := get(app.Token, "member", 200); !me.Admin {
		t.Fatal("disabling login policy revoked an independent role")
	}
	l.want(200, "socket", "PUT", role, api.MachineGrant{Admin: true, Bash: true}, nil)
	appCannotEditRoster()
	put(api.MachineGrant{Admin: true}, 200)
	var renewed api.AppToken
	if code := l.asLogin(l.s.webToken, admin, "POST", appPath+"/token", nil, &renewed); code != 200 || renewed.Token == "" {
		t.Fatalf("member renewing privileged app token: %d (%+v), want 200", code, renewed)
	}
	app.Token = renewed.Token
	if code := l.asLogin(l.s.webToken, admin, "DELETE", appPath+"/logins/member", nil, nil); code != 200 {
		t.Fatalf("member deleting privileged app login: %d, want 200", code)
	}
	toggle(admin, appPath, true, 200)
	if me := get(app.Token, "member", 200); me.Admin || me.Bash {
		t.Fatal("re-created login inherited its removed role")
	}
}

// A continuation written by Iridium can wait across a restart. Its visible
// sender and usage payer do not determine whose permission it can use.
func TestQueuedInputOriginAcrossRestart(t *testing.T) {
	r := newRestartRig(t)
	open := func() *Server {
		return &Server{st: r.st, self: r.st.Node(), route: route.New(r.st), logf: t.Logf}
	}
	before := open()
	const id = "session-with-two-calls"
	alice := before.webWho("alice", "Alice")
	alice.Limited = true
	bob := before.webWho("bob", "Bob")
	input := session.NewInputID()
	before.noteInput(id, input, alice)
	before.noteInput(id, "", bob)
	if err := r.st.AddInput(store.Input{Session: id, ID: input, Terminal: api.SystemID, State: "queued", Payer: bob.ID()}); err != nil {
		t.Fatal(err)
	}

	after := open()
	// Retrying the same input must preserve both identity and Link restrictions.
	after.noteInput(id, input, bob)
	after.originNotice(session.Notice{Session: id, Kind: session.NoticeTurnStart, Turn: "resumed", Input: input})
	got, ok := after.originOf(id)
	if !ok || got.ID() != alice.ID() || !got.Limited {
		t.Fatalf("queued continuation changed origin or scope: %+v", got)
	}
	other, ok := after.beginOrigin(session.Notice{Session: "another-session", Input: input})
	if ok && other.ID() == alice.ID() {
		t.Fatal("one session could inherit another session's pending input")
	}
	unbound := session.NewInputID()
	if err := r.st.AddInput(store.Input{Session: id, ID: unbound, Terminal: api.SystemID, State: "queued", Payer: bob.ID()}); err != nil {
		t.Fatal(err)
	}
	if o, ok := after.beginOrigin(session.Notice{Session: id, Input: unbound}); !ok || o.Login != unknownOrigin {
		t.Fatalf("unbound system input adopted a login: %+v", o)
	}
}

func TestLegacyContinuationUsesStoredLogin(t *testing.T) {
	rig := newRestartRig(t)
	s := &Server{st: rig.st, self: rig.st.Node(), route: route.New(rig.st), logf: t.Logf}
	host := relayHost{s: s}
	const id = "old-session"
	turn := session.NewTurnID()
	webInput, localInput, aside := session.NewInputID(), session.NewInputID(), session.NewInputID()
	for _, in := range []store.Input{
		{ID: webInput, Session: id, State: "sent", Terminal: s.self, Login: "alice"},
		{ID: aside, Session: id, State: "sent", Terminal: s.self, Login: "bob"},
		{ID: localInput, Session: id, State: "sent", Terminal: gate.HostID},
	} {
		if err := s.st.AddInput(in); err != nil {
			t.Fatal(err)
		}
	}
	for i, in := range []string{webInput, aside} {
		if _, err := s.route.Add(route.Call{Session: id, Input: in, Turn: turn, Channel: "room", Seq: int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		input string
		want  string
	}{
		{webInput, s.personID("alice")},
		{aside, s.personID("alice")}, // a continuation of the turn, even if it replies to Bob
		{localInput, gate.HostID},
	} {
		if got, ok := host.OriginOfInput(id, tc.input, ""); !ok || got.ID() != tc.want {
			t.Fatalf("continuation origin %q, want %q", got.ID(), tc.want)
		}
	}
	for input, want := range map[string]string{webInput: s.personID("alice"), localInput: gate.HostID} {
		if got, ok := s.beginOrigin(session.Notice{Session: id, Input: input}); !ok || got.ID() != want {
			t.Fatalf("queued origin %q, want %q", got.ID(), want)
		}
	}
	if got, ok := host.OriginOfInput("another-session", localInput, ""); !ok || got.Host() {
		t.Fatal("local authority crossed sessions")
	}
}

func TestTurnOriginFromEarlyTakenInputs(t *testing.T) {
	rig := newRestartRig(t)
	open := func() *Server {
		return &Server{st: rig.st, self: rig.st.Node(), route: route.New(rig.st), logf: t.Logf}
	}
	s := open()
	const id = "queued-session"
	alice, bob := s.webWho("alice", "Alice"), s.webWho("bob", "Bob")
	alice.Limited = true
	first, aside := session.NewInputID(), session.NewInputID()
	s.noteInput(id, "", bob)
	s.noteInput(id, first, alice)
	s.noteInput(id, aside, bob)

	// The accepting notices arrive before the driver reports the turn start.
	// Only the persisted input origins survive this reconstruction.
	s = open()
	turn := session.NewTurnID()
	for _, input := range []string{first, aside} {
		s.originNotice(session.Notice{Kind: session.NoticeTaken, Session: id, Turn: turn, Text: input})
	}
	s.originNotice(session.Notice{Kind: session.NoticeTurnStart, Session: id, Turn: turn})
	if got, ok := s.originOf(id); !ok || got.ID() != alice.ID() || !got.Limited {
		t.Fatalf("turn without an input ID chose the wrong origin: %+v", got)
	}
	if got, ok := s.keptOriginOf(turnOriginKey(id, turn)); !ok || got.ID() != alice.ID() || !got.Limited {
		t.Fatalf("turn origin was not kept: %+v", got)
	}
	// Bob's input was given to the driver but can still start its own turn.
	s.originNotice(session.Notice{Kind: session.NoticeTurnEnd, Session: id, Turn: turn, Waiting: []string{aside}})
	if _, ok := s.keptOriginOf(inputOriginKey(id, first)); ok {
		t.Fatal("the consumed input's origin still waits")
	}
	s = open()
	next := session.NewTurnID()
	s.originNotice(session.Notice{Kind: session.NoticeTaken, Session: id, Turn: next, Text: aside})
	s.originNotice(session.Notice{Kind: session.NoticeTurnStart, Session: id, Turn: next})
	if got, ok := s.originOf(id); !ok || got.ID() != bob.ID() {
		t.Fatalf("the queued input did not start a turn for its sender: %+v", got)
	}
}

// Continuation recovery has no way to reconstruct a pending card or recover
// its card ID, command, or one-use confirmation from persisted task data.
func TestNativeApprovalContinuationAcrossRestart(t *testing.T) {
	rig := newRestartRig(t)
	active := newNeeds(hub.New())
	active.restoreGrants(rig.st, t.Logf)
	cases := []struct {
		kind                  api.NeedKind
		outcome, afterRestart string
	}{
		{api.NeedSecretSet, "allowed", "allowed"},
		{api.NeedSecretUse, "allowed", "expired"},
		{api.NeedAppMake, "denied", "denied"},
		{api.NeedAppToken, "failed", "failed"},
		{api.NeedComputerJoin, "", "expired"},
	}
	want := make(map[string]string, len(cases))
	for _, tc := range cases {
		n := active.addNeed(api.Need{
			Kind: tc.kind, Session: "executor", GrantTurn: "source-turn", GrantInput: "source-input",
			ResumeID: session.NewInputID(),
			Note:     "private-fixture-marker", Command: "private-fixture-marker", Code: "private-fixture-marker",
		})
		if tc.outcome != "" {
			if _, ok := active.take(n.ID); !ok {
				t.Fatal("could not claim approval")
			}
			active.finish(n.ID, api.NeedState{ID: n.ID, Kind: n.Kind, State: tc.outcome, Error: "private-fixture-marker"})
		}
		record := rig.st.Kept(approvalWakePrefix + n.ResumeID)
		if record == "" || strings.Contains(record, n.ID) || strings.Contains(record, "private-fixture-marker") {
			t.Fatalf("%s recovery must keep task metadata only", n.Kind)
		}
		want[n.ResumeID] = tc.afterRestart
	}

	recovered := newNeeds(hub.New())
	recovered.restoreGrants(rig.st, t.Logf)
	recovered.restoreApprovals(func(n api.Need, outcome string) bool {
		if outcome != want[n.ResumeID] || n.GrantTurn != "source-turn" || n.GrantInput != "source-input" ||
			n.Session != "executor" || n.ID != "" {
			t.Fatalf("unexpected recovered outcome for %s: %q", n.Kind, outcome)
		}
		delete(want, n.ResumeID)
		return true
	})
	if len(want) != 0 || len(recovered.pending().Pending) != 0 {
		t.Fatal("missing outcome or replayed card after restart")
	}
	rows, err := rig.st.KeptUnder(approvalWakePrefix)
	if err != nil || len(rows) != 0 {
		t.Fatalf("consumed recovery metadata was not removed: %d records, %v", len(rows), err)
	}
}
