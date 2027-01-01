package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A Member by the Link row reads and changes the other Iridium's settings through this one; one with
// no such row is refused there.
func TestNodeSettings(t *testing.T) {
	t.Parallel()
	a, b := start(t), start(t)
	pairBoth(t, a, b)
	back, ok := b.s.links.ByApp(a.s.self)
	if !ok {
		t.Fatal("missing B -> A link")
	}
	who := a.s.self + "/" + a.s.meID()
	link, ok := a.s.links.ByApp(b.s.self)
	if !ok {
		t.Fatal("missing A -> B link")
	}
	grant := func(g store.Access) {
		t.Helper()
		if err := b.s.st.ChangeAccess("link:"+back.ID, who, "", &g); err != nil {
			t.Fatal(err)
		}
	}
	at := "/v1/internal/nodes/" + b.s.self + "/settings/"
	reads := []string{"settings", "storage", "quota", "public", "machines/host/access", "guilds"}

	grant(store.Access{Harness: []string{"claude"}})
	for _, p := range reads {
		if code := a.do("web", "GET", at+p, nil, nil); code != 403 {
			t.Errorf("%s with no Member row: %d, want 403", p, code)
		}
	}
	var me api.Me
	a.want(200, "web", "GET", at+"me", nil, &me)
	if me.Admin || me.Bash {
		t.Fatalf("me with no Member row: %+v", me)
	}

	grant(store.Access{Admin: true, Bash: true})
	for _, p := range append(reads, "secrets", "actors", "agents", "templates", "appearances", "model-uses", "github", "update") {
		if code := a.do("web", "GET", at+p, nil, nil); code != 200 {
			t.Errorf("%s as a Member: %d, want 200", p, code)
		}
	}
	a.want(200, "web", "GET", at+"me", nil, &me)
	if !me.Admin || !me.Bash || me.Master || me.App != a.s.self || me.Login != a.s.meID() {
		t.Fatalf("me as a Member: %+v", me)
	}
	silent := b.addGuest("SilentAlice")
	var apps api.Apps
	a.want(200, "web", "GET", at+"apps", nil, &apps)
	if !apps.Full || apps.OwnName != b.s.ownName() || !strings.Contains(string(mustJSON(apps.Logins)), silent) || len(apps.Links) == 0 {
		t.Fatalf("apps as a Member: %+v", apps)
	}
	var shared api.Apps
	if code := b.asLogin(link.Token, a.s.meID(), "GET", "/v1/internal/apps?channel=nosuch", nil, &shared); code != 200 || shared.Full {
		t.Fatal("a channel's + got the whole list")
	}

	// What a Member changes in B's own page is changed from here, by this login.
	a.want(200, "web", "PUT", at+"settings", map[string]string{"lang": "en"}, nil)
	if got := b.s.settingsFor(caller{Identity: b.s.webWho(b.s.meID(), "")}).Lang; got != "en" {
		t.Errorf("lang there: %q", got)
	}
	// Harness settings and maintenance are local Master-only and never proxied over Link.
	if code := a.do("web", "GET", at+"harness", nil, nil); code != 404 {
		t.Errorf("harness over Link: %d, want 404", code)
	}
	if code := a.do("web", "PUT", at+"settings", map[string]string{"idleReap": "5m"}, nil); code != 403 {
		t.Errorf("idleReap over Link: %d, want 403", code)
	}
	if code := a.do("web", "PUT", at+"settings", map[string]any{"modes": map[string]string{"claude": "default"}}, nil); code != 403 {
		t.Errorf("modes over Link: %d, want 403", code)
	}
	other := b.s.self + "/" + silent
	a.want(200, "web", "PUT", at+"machines/host/access/"+url.PathEscape(other), map[string]any{"admin": true, "bash": true}, nil)
	if g := b.s.can(b.s.webWho(silent, ""), store.Host); !g.Admin || !g.Bash {
		t.Errorf("made a Member from here: %+v", g)
	}
	a.want(200, "web", "DELETE", at+"machines/host/access/"+url.PathEscape(other), nil, nil)
	var made api.App
	var tok api.AppToken
	a.want(200, "web", "POST", at+"apps", api.NewApp{Name: "FarBot"}, &made)
	a.want(200, "web", "POST", at+"apps/"+made.ID+"/token", nil, &tok)
	if info, ok := b.s.gate().Endpoint(made.ID); !ok || info.Owner != b.s.hostMasterLogin() || tok.Token == "" || !info.Token {
		t.Errorf("a Bot made and connected from here: %+v %v", info, ok)
	}
	a.want(200, "web", "DELETE", at+"apps/"+made.ID+"/token", nil, nil)
	if info, _ := b.s.gate().Endpoint(made.ID); info.Token {
		t.Errorf("its program taken away from here: %+v", info)
	}
	if code := a.do("web", "PUT", at+"machines/host/master", map[string]string{"who": other}, nil); code != 403 {
		t.Errorf("the Master from here: %d, want 403", code)
	}
	// Its own ID is what they are by; the same login's other calls there are a Link person's still.
	if code := b.asLogin(link.Token, a.s.meID(), "PUT", "/v1/internal/settings", map[string]string{"lang": "zh"}, nil); code != 403 {
		t.Errorf("not by the settings: %d, want 403", code)
	}

	// Only the settings' routes.
	for _, p := range []string{"sessions", "folders", "harness", "github/../sessions", "apps/x/logins/y/avatar"} {
		if code := a.do("web", "GET", at+p, nil, nil); code != 404 && code != 307 {
			t.Errorf("%s: %d, want 404", p, code)
		}
	}

	// The row taken away, nothing more is.
	grant(store.Access{Harness: []string{"claude"}})
	if code := a.do("web", "PUT", at+"settings", map[string]string{"lang": "zh"}, nil); code != 403 {
		t.Errorf("no Member any more: %d, want 403", code)
	}
}

// An agent in a turn of a person the Link row makes a Member reads and changes the other Iridium's
// settings as they do; rosters and requests stay theirs.
func TestNodeSettingsAgent(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	a, b := r.a, r.b
	link, ok := a.s.links.Of(b.s.self)
	if !ok {
		t.Fatal("missing A -> B link")
	}
	// B's own machine has a row there too in this rig: the person's is what counts.
	a.want(200, "socket", "DELETE", grantPath("link:"+link, b.s.personID("local")), nil, nil)
	if code, m := b.send("web", r.ch, api.Send{Text: "HOLD"}); code != 200 {
		t.Fatal(code, m)
	}
	i := slices.IndexFunc(b.s.ch.Agents(r.ch), func(id string) bool { return id != r.far })
	if i < 0 {
		t.Fatal("no agent of B's own")
	}
	as := "agent-in:" + b.s.ch.Agents(r.ch)[i]
	at := "/v1/internal/nodes/" + a.s.self + "/settings/"
	for deadline := time.Now().Add(10 * time.Second); b.do(as, "GET", at+"settings", nil, nil) != 200; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the agent does not read the settings there")
		}
	}
	for _, p := range []string{"secrets", "machines/host/access", "apps", "actors", "templates", "appearances", "model-uses", "guilds", "update"} {
		if code := b.do(as, "GET", at+p, nil, nil); code != 200 {
			t.Errorf("%s: %d, want 200", p, code)
		}
	}
	var me api.Me
	b.want(200, as, "GET", at+"me", nil, &me)
	if !me.Admin || !me.Bash || me.ID != b.s.personID(b.s.meID()) {
		t.Errorf("me of the agent: %+v", me)
	}
	b.want(200, as, "PUT", at+"settings", map[string]string{"lang": "en"}, nil)
	if got := a.s.settingsFor(caller{Identity: a.s.webWho(a.s.meID(), "")}).Lang; got != "en" {
		t.Errorf("lang there: %q", got)
	}
	row := at + "machines/host/access/" + url.PathEscape(a.s.personID(a.addGuest("Gina")))
	if code := b.do(as, "PUT", row, map[string]any{"bash": true}, nil); code != 403 {
		t.Errorf("a roster by an agent: %d, want 403", code)
	}
	if code := b.do(as, "GET", at+"needs", nil, nil); code != 403 {
		t.Errorf("requests by an agent: %d, want 403", code)
	}
	// A credential it asks for: a person there gives the value, and it reads how that went; no other's.
	var asked api.Pending
	b.want(202, as, "PUT", at+"secrets/FAR_KEY", api.SetSecret{}, &asked)
	var st api.NeedState
	b.want(200, as, "GET", at+"needs/"+asked.Need.ID, nil, &st)
	if st.State != "pending" {
		t.Errorf("asked for: %+v", st)
	}
	if code := b.do(as, "POST", at+"needs/"+asked.Need.ID, api.NeedAnswer{Allow: true, Value: "v"}, nil); code != 403 {
		t.Errorf("its own request answered by an agent: %d, want 403", code)
	}
	b.want(200, "web", "POST", at+"needs/"+asked.Need.ID, api.NeedAnswer{Allow: true, Value: "v"}, nil)
	b.want(200, as, "GET", at+"needs/"+asked.Need.ID+"?wait=1", nil, &st)
	if st.State != "allowed" {
		t.Errorf("given: %+v", st)
	}
	// The person's row taken away, the agent has none.
	a.want(200, "socket", "DELETE", grantPath("link:"+link, b.s.personID(b.s.meID())), nil, nil)
	if code := b.do(as, "GET", at+"settings", nil, nil); code != 403 {
		t.Errorf("the person no Member any more: %d, want 403", code)
	}
}

// What the login bound to a Member there owns is theirs at these settings too, and what they make
// is that login's.
func TestNodeSettingsOwnThings(t *testing.T) {
	t.Parallel()
	a, b := start(t), start(t)
	pairBoth(t, a, b)
	at := "/v1/internal/nodes/" + b.s.self + "/settings/"
	gina, other := b.addGuest("Gina"), b.addGuest("Otto")
	master := func(secret string) string {
		m, err := b.s.st.AccessList(store.SecretMachine(secret))
		if err != nil {
			t.Fatal(err)
		}
		return m.Master
	}
	give := func(secret string, want int) {
		t.Helper()
		if code := a.do("web", "PUT", at+"machines/secret:"+secret+"/master", api.SetMaster{Who: b.s.personID(other)}, nil); code != want {
			t.Errorf("giving %s on: %d, want %d", secret, code, want)
		}
	}
	// Bound to no one there: kept by its Master.
	a.want(200, "web", "PUT", at+"secrets/LOOSE_KEY", api.SetSecret{Value: "v"}, nil)
	if got := master("LOOSE_KEY"); got != b.s.personID(b.s.hostMasterLogin()) {
		t.Errorf("an unbound login's credential: Master %q", got)
	}
	give("LOOSE_KEY", 403)

	if err := b.s.st.PutBind(store.Bind{Here: b.s.personID(gina), Peer: a.s.self, There: a.s.personID(a.s.meID()), State: store.BindBound}); err != nil {
		t.Fatal(err)
	}
	a.want(200, "web", "PUT", at+"secrets/GINA_KEY", api.SetSecret{Value: "v"}, nil)
	if got := master("GINA_KEY"); got != b.s.personID(gina) {
		t.Errorf("a bound login's credential: Master %q", got)
	}
	give("GINA_KEY", 200)
	if got := master("GINA_KEY"); got != b.s.personID(other) {
		t.Errorf("given on: Master %q", got)
	}
	give("GINA_KEY", 403)

	// Gina's computer: who it takes the word of, and the card that asks.
	pc, _, err := b.s.gate().CreateApp("box", api.TypeComputer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.gate().SetOwner(pc.ID, gina); err != nil {
		t.Fatal(err)
	}
	const third = "thirdnode0000000"
	if err := b.s.st.Keep(computerNodePrefix+computerNodeKey(gina, third), "1"); err != nil {
		t.Fatal(err)
	}
	var l api.MachineAccess
	a.want(200, "web", "GET", at+"machines/"+pc.ID+"/access", nil, &l)
	if len(l.Nodes) != 1 || l.Nodes[0].ID != third {
		t.Errorf("the Iridiums let to name others: %+v", l.Nodes)
	}
	a.want(200, "web", "DELETE", at+"computers/nodes/"+third, nil, nil)
	if got := b.s.computerNodes(gina); len(got) != 0 {
		t.Errorf("taken back from here: %+v", got)
	}
	raw := mustJSON(api.Need{Computer: pc.ID, CreatedAt: 1, ComputerNode: &api.ComputerNodeAsk{Node: third, Who: "x"}})
	tail := computerNodeKey(gina, third)
	if err := b.s.st.Keep(computerNodeAskPrefix+tail, string(raw)); err != nil {
		t.Fatal(err)
	}
	var ns api.Needs
	a.want(200, "web", "GET", at+"needs", nil, &ns)
	if !slices.ContainsFunc(ns.Pending, func(n api.Need) bool { return n.ID == computerNodeNeed+tail }) {
		t.Fatalf("the card for Gina's computer: %+v", ns.Pending)
	}
	a.want(200, "web", "POST", at+"needs/"+url.PathEscape(computerNodeNeed+tail), api.NeedAnswer{Allow: true}, nil)
	if got := b.s.computerNodes(gina); len(got) != 1 {
		t.Errorf("allowed from here: %+v", got)
	}
}

// By its page of these settings a Link's Member is let past every guard a Member of this Iridium
// (S of accessTable) is, and past none it is not; an agent in a turn of theirs past the same, but
// for what is a person's own to do.
func TestLinkMemberSettingsTable(t *testing.T) {
	t.Parallel()
	w := newAccessWorldAs(t, true)
	w.roles()
	// S's groups too: every one.
	g := store.Access{Admin: true, Bash: true, All: true, Harness: []string{api.AllHarness}}
	if err := w.l.s.st.ChangeAccess("link:peerlink", w.l.s.loginID(w.peer.App.ID, "mio"), "", &g); err != nil {
		t.Fatal(err)
	}
	inPerson := []string{
		"POST internal/github/device/{id}", "DELETE internal/github/{member}", "POST internal/me/welcome",
		"POST internal/nodes/{node}/ask-access", "DELETE internal/nodes/{node}/ask-access",
		"POST internal/nodes/{node}/offer-link", "DELETE internal/nodes/{node}/offer-link", "GET internal/nodes/{node}/logins",
		"PUT internal/machines/{m}/access/{who}", "DELETE internal/machines/{m}/access/{who}", "DELETE internal/computers/nodes/{node}",
		"GET internal/needs", "GET internal/needs/{id}", "POST internal/needs/{id}",
		"GET internal/phones/attached", "POST internal/phones", "PATCH internal/phones/{id}", "DELETE internal/phones/{id}",
	}
	n := 0
	for _, route := range routesOf() {
		method, p, _ := strings.Cut(route, " ")
		row := accessTable[route]
		if !settingsPath(strings.TrimPrefix(p, "internal/")) || row.own || row.skip || strings.HasPrefix(p, "internal/me/logins/") { // me/logins: an app's TOKEN's own
			continue
		}
		want := "no"
		if strings.Contains(row.who, "S") {
			want = "ok"
		}
		for _, k := range []byte("SEF") {
			if k == 'F' && slices.Contains(inPerson, route) {
				want = "no"
			}
			if k == 'E' && method != "GET" && strings.Contains(p, "/passkeys/{") { // on its own page alone (kumo, 2026-12-22)
				want = "no"
			}
			if k == 'E' && method != "GET" && (p == "internal/github" || p == "internal/github/device" || p == "internal/computers/nodes/{node}") { // no login here is bound to it (TestBindGitHubChoice, TestNodeSettingsOwnThings)
				want = "no"
			}
			if k == 'E' && method != "GET" && p == "internal/agents/{agent}/avatar" { // peerlink offers no agents (TestRoleLinkChainAndAccess covers offered vs unshared)
				want = "no"
			}
			tg := w.targets(k, p, row)[0]
			body, ctype := w.body(k, row, tg)
			if method == "GET" {
				body = nil
			}
			code, raw := w.do(k, method, "/v1/"+w.fill(k, method, p, tg, row), body, ctype)
			if got := outcome(code, raw, row.nf); got != want {
				t.Errorf("%s by %c: %d %s, want %s: %.200s", route, k, code, got, want, raw)
			}
		}
		n++
	}
	if n < 40 {
		t.Fatalf("only %d routes", n)
	}
}
