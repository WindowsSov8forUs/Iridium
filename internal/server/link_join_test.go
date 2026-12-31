package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
)

func mustLinkID(t *testing.T, on *live, peer string) string {
	t.Helper()
	lid, ok := on.s.links.Of(peer)
	if !ok {
		t.Fatalf("no link on %s for %s", on.s.self, peer)
	}
	return lid
}

func joinChannel(t *testing.T, at *live, name string, g int64) string {
	t.Helper()
	var made satori.Channel
	at.wantSat(200, "web", "channel.create", map[string]any{
		"data":  map[string]any{"name": name},
		"_data": map[string]any{"cwd": atHost(at.work)},
	}, &made)
	if err := at.s.st.Assign(made.ID, g, true); err != nil {
		t.Fatal(err)
	}
	return made.ID
}

func joinHostedAgent(t *testing.T, at *live, room string) string {
	t.Helper()
	var before api.ChannelMembers
	at.want(200, "web", "GET", "/v1/internal/channels/"+room+"/members", nil, &before)
	seen := map[string]bool{}
	for _, m := range before.Members {
		if m.Session != "" {
			seen[m.Session] = true
		}
	}
	var ms api.ChannelMembers
	at.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	for _, m := range ms.Members {
		if m.Session != "" && !seen[m.Session] {
			return m.Session
		}
	}
	t.Fatalf("no new agent session in %s", room)
	return ""
}

func TestLinkJoinNamedSession(t *testing.T) {
	t.Parallel()
	a := startWith(t, withDiscover(t))
	b := startWith(t, withDiscover(t))
	c := startWith(t, withDiscover(t))

	pairNamed(t, a, b, "To-node-a", "node-a")
	pairNamed(t, b, c, "To-node-b", "node-b")
	pairNamed(t, a, c, "To-node-a-c", "node-a-c")
	bFromA := mustLinkID(t, b, a.s.self)
	cFromB := mustLinkID(t, c, b.s.self)

	// Let B attach C's sessions when B's own person pulls one in.
	for _, login := range []string{gate.HostID, b.s.meID()} {
		if login != "" {
			c.want(200, "socket", "PUT", grantPath("link:"+cFromB, b.s.personID(login)), api.MachineGrant{Admin: true, Bash: true, All: true, Harness: []string{"*"}}, nil)
		}
	}

	ga, err := a.s.st.AddWorkspace("ga", a.work)
	if err != nil {
		t.Fatal(err)
	}
	gb, err := b.s.st.AddWorkspace("gb", b.work)
	if err != nil {
		t.Fatal(err)
	}
	gbSecret, err := b.s.st.AddWorkspace("gb-secret", b.work)
	if err != nil {
		t.Fatal(err)
	}
	gc, err := c.s.st.AddWorkspace("gc", c.work)
	if err != nil {
		t.Fatal(err)
	}
	aRoom := joinChannel(t, a, "a-room", ga)
	bRoom := joinChannel(t, b, "b-room", gb)
	bHeld := joinChannel(t, b, "b-held", gb)
	bSecret := joinChannel(t, b, "b-secret", gbSecret)
	cRoom := joinChannel(t, c, "c-room", gc)

	aSid := joinHostedAgent(t, a, aRoom)
	cMissing := joinHostedAgent(t, c, cRoom)
	cHidden := joinHostedAgent(t, c, cRoom)
	cVisible := joinHostedAgent(t, c, cRoom)

	// B holds cHidden only in bSecret (unshared) and cVisible in bHeld (shared).
	b.want(200, "web", "POST", "/v1/internal/channels/"+bSecret+"/members", api.NewMember{Session: c.s.self + "/" + cHidden}, nil)
	b.want(200, "web", "POST", "/v1/internal/channels/"+bHeld+"/members", api.NewMember{Session: c.s.self + "/" + cVisible}, nil)

	aMe := a.s.personID(a.s.meID())
	bRoomRef := b.s.self + "/" + bRoom
	aAgent := "agent-in:" + aSid

	callAdd := func(as string, req api.NewMember) (int, string) {
		t.Helper()
		var out api.Error
		code := a.do(as, "POST", "/v1/internal/channels/"+url.PathEscape(bRoomRef)+"/members", req, &out)
		return code, out.Message
	}

	// Without Admin, asking for an unheld C session still hits the named-session rule first.
	b.want(200, "socket", "PUT", grantPath("link:"+bFromA, aMe), api.MachineGrant{Guilds: []int64{gb}, Harness: []string{"*"}}, nil)
	codeNoAdmin, msgNoAdmin := callAdd(aAgent, api.NewMember{Session: c.s.self + "/" + cMissing})
	if codeNoAdmin != 403 || !strings.Contains(msgNoAdmin, "POST internal/channels/"+bRoom+"/members session=<node>/<session>") || strings.Contains(msgNoAdmin, "it needs Admin") {
		t.Fatalf("without Admin, unheld C session: %d %q", codeNoAdmin, msgNoAdmin)
	}

	// Grant gbSecret to another account on A so bSecret is shared on the Link as a whole (linkRecord is true),
	// verifying linkNamedSession checks the caller's own visibility.
	aOther := a.s.personID(a.addPanel("other"))
	b.want(200, "socket", "PUT", grantPath("link:"+bFromA, aOther), api.MachineGrant{Guilds: []int64{gbSecret}}, nil)

	// Grant Admin + Bash on gb to A's person; unheld and hidden C sessions must return the exact same text.
	b.want(200, "socket", "PUT", grantPath("link:"+bFromA, aMe), api.MachineGrant{Admin: true, Bash: true, Guilds: []int64{gb}, Harness: []string{"*"}}, nil)
	codeMissing, msgMissing := callAdd(aAgent, api.NewMember{Session: c.s.self + "/" + cMissing})
	codeHidden, msgHidden := callAdd(aAgent, api.NewMember{Session: c.s.self + "/" + cHidden})
	if codeMissing != 403 || codeHidden != 403 || msgMissing != msgHidden {
		t.Fatalf("missing vs hidden mismatch:\nmissing (%d): %q\nhidden  (%d): %q", codeMissing, msgMissing, codeHidden, msgHidden)
	}
	codePerson, msgPerson := callAdd("web", api.NewMember{Session: c.s.self + "/" + cMissing})
	if codePerson != 403 || !strings.Contains(msgPerson, "POST internal/channels/"+bRoom+"/members session=<node>/<session>") {
		t.Fatalf("person unheld C session: %d %q", codePerson, msgPerson)
	}
	codePersonHidden, msgPersonHidden := callAdd("web", api.NewMember{Session: c.s.self + "/" + cHidden})
	if codePersonHidden != 403 || msgPersonHidden != msgPerson {
		t.Fatalf("person hidden vs missing mismatch:\nhidden  (%d): %q\nmissing: %q", codePersonHidden, msgPersonHidden, msgPerson)
	}

	// Naming A's own node from A's agent is also refused.
	codeSelf, msgSelf := callAdd(aAgent, api.NewMember{Session: a.s.self + "/" + aSid})
	if codeSelf != 403 || !strings.Contains(msgSelf, "POST internal/channels/"+bRoom+"/members session=<node>/<session>") {
		t.Fatalf("agent naming own node: %d %q", codeSelf, msgSelf)
	}

	// A C session B already holds in a visible channel can be added by A's agent.
	if code, msg := callAdd(aAgent, api.NewMember{Session: c.s.self + "/" + cVisible}); code != 200 {
		t.Fatalf("visible held C session: %d %q", code, msg)
	}
	if !b.s.ch.In(bRoom, cVisible) {
		t.Fatalf("expected %s in %s", cVisible, bRoom)
	}

	// A session archived from bRoom can be brought back by A's agent with <B>/<session>.
	bArchived := joinHostedAgent(t, b, bRoom)
	b.want(200, "web", "DELETE", "/v1/internal/channels/"+bRoom+"/members/"+url.PathEscape(ident.AgentOf(b.s.self, bArchived))+"?archive=1", nil, nil)
	if b.s.ch.In(bRoom, bArchived) {
		t.Fatalf("expected %s archived out of %s", bArchived, bRoom)
	}
	if code, msg := callAdd(aAgent, api.NewMember{Session: b.s.self + "/" + bArchived}); code != 200 {
		t.Fatalf("archived B session in target channel: %d %q", code, msg)
	}
	if !b.s.ch.In(bRoom, bArchived) {
		t.Fatalf("expected %s restored into %s", bArchived, bRoom)
	}
}

func wakeSenders(on []api.Trigger) []string {
	var out []string
	for _, tr := range on {
		if tr.Message != nil {
			out = append(out, tr.Message.From...)
		}
	}
	slices.Sort(out)
	return out
}

func memberOn(t *testing.T, at *live, room, sid string) []string {
	t.Helper()
	var ms api.ChannelMembers
	at.want(200, "web", "GET", "/v1/internal/channels/"+room+"/members", nil, &ms)
	for _, m := range ms.Members {
		if m.Session == sid {
			return wakeSenders(m.On)
		}
	}
	t.Fatalf("member %s not found in %s", sid, room)
	return nil
}

func assertSameStrings(t *testing.T, label string, got []string, want ...string) {
	t.Helper()
	g := append([]string(nil), got...)
	w := append([]string(nil), want...)
	slices.Sort(g)
	slices.Sort(w)
	if !slices.Equal(g, w) {
		t.Fatalf("%s: got %v, want %v", label, g, w)
	}
}

func TestLinkJoinDefaultWake(t *testing.T) {
	t.Parallel()
	a := startWith(t, withDiscover(t))
	b := startWith(t, withDiscover(t))
	c := startWith(t, withDiscover(t))

	pairNamed(t, a, b, "To-wake-a", "wake-a")
	pairNamed(t, a, c, "To-wake-c", "wake-c")
	bFromA := mustLinkID(t, b, a.s.self)

	ga, err := a.s.st.AddWorkspace("ga", a.work)
	if err != nil {
		t.Fatal(err)
	}
	gb, err := b.s.st.AddWorkspace("gb", b.work)
	if err != nil {
		t.Fatal(err)
	}
	aRoom := joinChannel(t, a, "a-room", ga)
	bRoom := joinChannel(t, b, "b-room", gb)
	aLead := joinHostedAgent(t, a, aRoom)
	aMate := joinHostedAgent(t, a, aRoom)

	aMe := a.s.personID(a.s.meID())
	bMe := b.s.personID(b.s.meID())
	cMe := c.s.personID(c.s.meID())
	b.want(200, "socket", "PUT", grantPath("link:"+bFromA, aMe), api.MachineGrant{Admin: true, Bash: true, Guilds: []int64{gb}, Harness: []string{"*"}}, nil)

	bRoomRef := url.PathEscape(b.s.self + "/" + bRoom)
	leadCaller := "agent-in:" + aLead
	leadMemberOnB := ident.AgentOf(a.s.self, aLead)

	// Self-join wakes on A's caller only (not the agent itself).
	a.want(200, leadCaller, "POST", "/v1/internal/channels/"+bRoomRef+"/members", api.NewMember{Session: aLead}, nil)
	assertSameStrings(t, "self-join", memberOn(t, b, bRoom, aLead), aMe)

	// Teammate brought in by aLead wakes on A's caller and aLead.
	a.want(200, leadCaller, "POST", "/v1/internal/channels/"+bRoomRef+"/members", api.NewMember{Session: aMate}, nil)
	assertSameStrings(t, "teammate", memberOn(t, b, bRoom, aMate), aMe, leadMemberOnB)

	// New agent added on B by aLead wakes on A's caller and aLead.
	var added api.ChannelMembers
	a.want(200, leadCaller, "POST", "/v1/internal/channels/"+bRoomRef+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "helper"}, &added)
	var helperSID string
	for _, m := range added.Members {
		if m.Nick == "helper" {
			helperSID = m.Session
		}
	}
	if helperSID == "" {
		t.Fatal("helper not added")
	}
	assertSameStrings(t, "new agent", memberOn(t, b, bRoom, helperSID), aMe, leadMemberOnB)

	// Explicit empty on and explicit sender list are honored as written.
	a.want(200, leadCaller, "POST", "/v1/internal/channels/"+bRoomRef+"/members", map[string]any{"agent": api.AgentClaude, "nick": "quiet", "on": []any{}}, &added)
	var quietSID string
	for _, m := range added.Members {
		if m.Nick == "quiet" {
			quietSID = m.Session
		}
	}
	assertSameStrings(t, "explicit empty on", memberOn(t, b, bRoom, quietSID))

	onlyB := []api.Trigger{{Message: &api.MessageTrigger{From: []string{bMe}}}}
	a.want(200, leadCaller, "POST", "/v1/internal/channels/"+bRoomRef+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "custom", On: onlyB}, &added)
	var customSID string
	for _, m := range added.Members {
		if m.Nick == "custom" {
			customSID = m.Session
		}
	}
	assertSameStrings(t, "explicit custom on", memberOn(t, b, bRoom, customSID), bMe)

	// Third-node person calling A's agent: full <C>/<login> is recorded (host placeholder omitted).
	third := caller{
		Identity: b.s.identity(a.s.self, ident.AgentPrefix+aLead, ""),
		linkFor:  cMe,
	}
	assertSameStrings(t, "third-node self-join", wakeSenders(b.s.makerOn(third, aLead)), cMe)
	hostOnly := caller{
		Identity: b.s.identity(a.s.self, ident.AgentPrefix+aLead, ""),
		linkFor:  a.s.self + "/" + gate.HostID,
	}
	assertSameStrings(t, "host-only self-join", wakeSenders(b.s.makerOn(hostOnly, aLead)))
}

func TestLinkChannelPeopleAndWakeSenders(t *testing.T) {
	t.Parallel()
	a := startWith(t, withDiscover(t))
	b := startWith(t, withDiscover(t))
	pairNamed(t, a, b, "To-people-a", "people-a")
	bFromA := mustLinkID(t, b, a.s.self)

	aMe := a.s.personID(a.s.meID())
	aOne := a.s.personID("login-one")
	aTwo := a.s.personID("login-two")
	aNever := a.s.personID("login-never")
	now := time.Now()
	for _, login := range []string{a.s.meID(), "login-one", "login-two"} {
		if _, err := b.s.st.AddApprovedLogin(a.s.self, login, login, now); err != nil {
			t.Fatal(err)
		}
	}

	gb, err := b.s.st.AddWorkspace("gb", b.work)
	if err != nil {
		t.Fatal(err)
	}
	bRoom := joinChannel(t, b, "b-room", gb)
	bAgent := joinHostedAgent(t, b, bRoom)
	bAgentMember := ident.AgentOf(b.s.self, bAgent)

	peerPeople := func() ([]string, bool) {
		t.Helper()
		var ms api.ChannelMembers
		b.want(200, "web", "GET", "/v1/internal/channels/"+bRoom+"/members", nil, &ms)
		var out []string
		for _, l := range ms.Logins {
			if l.App == a.s.self {
				out = append(out, l.Member)
			}
		}
		whole := false
		for _, ap := range ms.Apps {
			if ap.ID == a.s.self {
				whole = ap.Whole
			}
		}
		return out, whole
	}
	satoriPeerLogins := func() []string {
		t.Helper()
		var out []string
		for _, l := range (satoriBackend{s: b.s}).LoginsIn(a.s.self, bRoom) {
			out = append(out, b.s.loginID(a.s.self, l.ID))
		}
		return out
	}

	// Single login granted group gb: only that login is listed, whole is false.
	b.want(200, "socket", "PUT", grantPath("link:"+bFromA, aOne), api.MachineGrant{Guilds: []int64{gb}}, nil)
	got, whole := peerPeople()
	assertSameStrings(t, "single login members", got, aOne)
	if whole {
		t.Fatalf("single login: expected whole=false")
	}
	assertSameStrings(t, "single login satori", satoriPeerLogins(), aOne)

	// Adding <A>/* in wake list is rejected while default row lacks gb.
	if code := b.do("web", "PATCH", "/v1/internal/channels/"+bRoom+"/members/"+url.PathEscape(bAgentMember), api.MemberPatch{
		On: &[]api.Trigger{{Message: &api.MessageTrigger{From: []string{a.s.self + "/*"}}}},
	}, nil); code != 422 {
		t.Fatalf("expected 422 for new <A>/* without default group, got %d", code)
	}

	// Default row grants gb, while login-two's own row omits gb: login-two is excluded, whole is true.
	b.want(200, "socket", "PUT", grantPath("link:"+bFromA, a.s.self+"/*"), api.MachineGrant{Guilds: []int64{gb}}, nil)
	b.want(200, "socket", "PUT", grantPath("link:"+bFromA, aTwo), api.MachineGrant{}, nil)
	got, whole = peerPeople()
	assertSameStrings(t, "default minus login-two", got, aMe, aOne)
	if !whole {
		t.Fatalf("default row granted: expected whole=true")
	}
	assertSameStrings(t, "default minus login-two satori", satoriPeerLogins(), aMe, aOne)

	// Wake validation: allow unvisited login-never (via default), reject login-two (own row lacks gb).
	b.want(200, "web", "PATCH", "/v1/internal/channels/"+bRoom+"/members/"+url.PathEscape(bAgentMember), api.MemberPatch{
		On: &[]api.Trigger{{Message: &api.MessageTrigger{From: []string{aNever}}}},
	}, nil)
	if code := b.do("web", "PATCH", "/v1/internal/channels/"+bRoom+"/members/"+url.PathEscape(bAgentMember), api.MemberPatch{
		On: &[]api.Trigger{{Message: &api.MessageTrigger{From: []string{aTwo}}}},
	}, nil); code != 422 {
		t.Fatalf("expected 422 for login-two excluded by own row, got %d", code)
	}

	// Pre-existing <A>/* stays savable even after default row loses gb.
	b.want(200, "web", "PATCH", "/v1/internal/channels/"+bRoom+"/members/"+url.PathEscape(bAgentMember), api.MemberPatch{
		On: &[]api.Trigger{{Message: &api.MessageTrigger{From: []string{a.s.self + "/*"}}}},
	}, nil)
	b.want(200, "socket", "PUT", grantPath("link:"+bFromA, a.s.self+"/*"), api.MachineGrant{}, nil)
	b.want(200, "web", "PATCH", "/v1/internal/channels/"+bRoom+"/members/"+url.PathEscape(bAgentMember), api.MemberPatch{
		On: &[]api.Trigger{{Message: &api.MessageTrigger{From: []string{a.s.self + "/*", aOne}}}},
	}, nil)
}
