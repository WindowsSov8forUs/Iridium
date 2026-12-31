package server

import (
	"strings"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/store"
)

func TestAgentIDRevokeKeepsRemoteAgent(t *testing.T) {
	t.Parallel()
	l := start(t)
	peer := "bbbbbbbbbbbbbbbb"
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "hi"})
	l.waitReply("web", ch, "ok: hi")

	remoteSID := "11111111-2222-3333-4444-555555555555"
	remoteAgent := ident.AgentOf(peer, remoteSID)
	peerPerson := ident.PersonOf(peer, "alice")
	if err := l.s.st.PutChannelMember(store.ChannelMember{Channel: ch, Member: remoteAgent, Triggers: "[]", Nick: "FarBot"}); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.PutChannelMember(store.ChannelMember{Channel: ch, Member: peerPerson, Triggers: channel.PersonRow}); err != nil {
		t.Fatal(err)
	}
	l.s.ch.Reread()

	// Before revoking: unmounted remote agent must not appear in People(ch) or resolve as a person profile/login.
	if slices.Contains(l.s.ch.People(ch), remoteAgent) {
		t.Fatalf("unmounted remote agent %s leaked into People(%s)", remoteAgent, ch)
	}
	if p, ok := l.s.ownProfile(remoteAgent); ok {
		t.Fatalf("ownProfile resolved agent %s as %+v", remoteAgent, p)
	}
	if l.s.userFilter(caller{Identity: l.s.webWho("guest", "Guest")})(peer) {
		t.Fatalf("userFilter leaked peer app %s via unmounted agent", peer)
	}

	// Revoking the peer Link removes peer people, while keeping the remote agent seated.
	l.s.revoked(peer)
	ms, err := l.s.st.ChannelMembers(ch)
	if err != nil {
		t.Fatal(err)
	}
	hasAgent := slices.ContainsFunc(ms, func(m store.ChannelMember) bool { return m.Member == remoteAgent })
	hasPerson := slices.ContainsFunc(ms, func(m store.ChannelMember) bool { return m.Member == peerPerson })
	if !hasAgent {
		t.Fatalf("revoked(%s) kicked remote agent %s out of channel %s", peer, remoteAgent, ch)
	}
	if hasPerson {
		t.Fatalf("revoked(%s) kept peer person %s in channel %s", peer, peerPerson, ch)
	}
}

func TestAgentIDLeavesThereAcceptsSelfPrefix(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "hi"})
	l.waitReply("web", ch, "ok: hi")
	localA := l.agentOf(ch)
	req, _ := http.NewRequest(http.MethodDelete, "/", nil)
	req.SetPathValue("member", ident.AgentOf(l.s.self, localA))
	if sid, _ := l.s.leavesThere(req, caller{session: localA}, "cccccccccccccccc", "members"); sid != localA {
		t.Fatalf("leavesThere(<self>/agent:%s) = %q, want %q", localA, sid, localA)
	}
}

func TestAgentIDScriptCallerDropsUnverifiedAgent(t *testing.T) {
	t.Parallel()
	l := start(t)
	peer := "eeeeeeeeeeeeeeee"
	farSID := "99999999-8888-7777-6666-555555555555"

	sc1 := l.s.scriptCaller(store.Script{Changed: `{"session":"` + farSID + `"}`})
	if !sc1.agent || !sc1.Limited || sc1.Host() {
		t.Fatalf("scriptCaller without origin = %+v, want limited non-host agent", sc1)
	}
	sc2 := l.s.scriptCaller(store.Script{Changed: `{"member":"` + ident.AgentOf(peer, farSID) + `"}`})
	if !sc2.agent || !sc2.Limited || sc2.Host() {
		t.Fatalf("scriptCaller with remote agent member = %+v, want limited non-host agent", sc2)
	}
}

func TestAgentIDApproversNormalizeBeforeChecks(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "hi"})
	l.waitReply("web", ch, "ok: hi")
	localA := l.agentOf(ch)

	peer := "cccccccccccccccc"
	farSID := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	if err := l.s.keepFar(farSID, farRow{App: peer, Login: "claude"}); err != nil {
		t.Fatal(err)
	}
	legacyFar := ident.AgentOf(l.s.self, farSID)
	canonFar := ident.AgentOf(peer, farSID)
	if err := l.s.st.PutChannelMember(store.ChannelMember{Channel: ch, Member: canonFar, Triggers: "[]", Nick: "RemoteB"}); err != nil {
		t.Fatal(err)
	}
	l.s.ch.Reread()

	if got, ok := l.s.sessionOf(canonFar); !ok || got != farSID {
		t.Fatalf("sessionOf(%s) = (%q, %v), want (%q, true)", canonFar, got, ok, farSID)
	}
	if got, ok := l.s.sessionOf(ident.AgentOf("dddddddddddddddd", farSID)); ok {
		t.Fatalf("sessionOf wrong peer unexpectedly succeeded: %q", got)
	}
	if got, err := l.s.parseID(legacyFar); err != nil || got != canonFar {
		t.Fatalf("parseID(%s) = (%q, %v), want (%q, nil)", legacyFar, got, err, canonFar)
	}

	// Self-approval using legacy ID must be refused.
	if err := l.s.validateApprovers(ch, canonFar, []string{legacyFar}); err == nil {
		t.Fatal("legacy self-approval unexpectedly allowed")
	}
	// Duplicate legacy + canonical entries collapse to one canonical entry.
	clean, err := l.s.ch.CleanApprovers([]string{legacyFar, canonFar}, ident.AgentOf(l.s.self, localA))
	if err != nil {
		t.Fatalf("CleanApprovers: %v", err)
	}
	if !slices.Equal(clean, []string{canonFar}) {
		t.Fatalf("CleanApprovers dedup = %v, want [%s]", clean, canonFar)
	}
	// Cycle detection normalizes stored legacy approver IDs before checking rings.
	var ms api.ChannelMembers
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+url.PathEscape(ident.AgentOf(l.s.self, localA)), api.MemberPatch{Approvers: &[]string{legacyFar}}, &ms)
	if err := l.s.validateApprovers(ch, canonFar, []string{ident.AgentOf(l.s.self, localA)}); err == nil {
		t.Fatal("approval cycle via normalized far agent unexpectedly allowed")
	}
}

func TestAgentIDThreeNodeRelay(t *testing.T) {
	t.Parallel()
	// Channel lives on A; agent runs on B; C has access on A only (none on B).
	// Check both topologies: C unlinked from B, and C also directly linked to B.
	a, b, c := start(t), start(t), start(t)
	rmAB := pairLink(t, b, a)
	pairLink(t, a, c)

	ch := a.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(a.work), Text: "hi"})
	a.waitReply("web", ch, "ok: hi")
	var ms api.ChannelMembers
	a.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: rmAB.App, Nick: "RemoteB"}, &ms)
	idx := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "RemoteB" })
	if idx < 0 {
		t.Fatalf("RemoteB not found: %+v", ms.Members)
	}
	sid := ms.Members[idx].Session
	canonMember := ident.AgentOf(b.s.self, sid)
	if ms.Members[idx].Member != canonMember {
		t.Fatalf("member = %q, want %q", ms.Members[idx].Member, canonMember)
	}
	viaMember := ident.AgentOf(a.s.self, sid)
	viaRec := a.s.self + "/" + sid
	recAtC := b.s.self + "/" + sid

	// Grant C's web user access to A's channel (and none on B).
	cMe := c.s.personID(c.s.meID())
	cFromA := mustLinkID(t, a, c.s.self)
	a.want(200, "socket", "PUT", grantPath("link:"+cFromA, cMe), api.MachineGrant{All: true, Bash: true, Harness: []string{"*"}}, nil)

	checkAll := func(label string) {
		t.Helper()
		a.send("web", ch, api.Send{Text: "@RemoteB HOLD"})
		waitFarTurn(t, b, a, sid)

		// Real web requests inside channel A/ch go via channel host A without ?channel=.
		var card api.MemberCard
		c.want(200, "web", "GET", "/v1/internal/members/"+url.PathEscape(viaMember), nil, &card)
		if card.Session != sid {
			t.Fatalf("%s: card session = %q, want %q", label, card.Session, sid)
		}
		var st api.SessionState
		c.want(200, "web", "GET", "/v1/internal/sessions/"+url.PathEscape(viaRec), nil, &st)
		if st.ID != viaRec || st.Node != b.s.self {
			t.Fatalf("%s: state = (%q, %q), want (%q, %q)", label, st.ID, st.Node, viaRec, b.s.self)
		}
		c.want(200, "web", "GET", "/v1/internal/sessions/"+url.PathEscape(viaRec)+"/quota", nil, nil)
		c.want(200, "web", "GET", "/v1/internal/sessions/"+url.PathEscape(viaRec)+"/injections", nil, nil)
		c.want(200, "web", "PUT", "/v1/internal/sessions/"+url.PathEscape(viaRec)+"/model", api.SetModel{Model: "haiku"}, nil)
		var taskErr map[string]any
		if code := c.do("web", "POST", "/v1/internal/sessions/"+url.PathEscape(viaRec)+"/tasks/no-such-task/stop", nil, &taskErr); !strings.Contains(fmt.Sprint(taskErr), "no background task no-such-task") {
			t.Fatalf("%s: stopTask (%d) = %v, want reached B agent (no background task)", label, code, taskErr)
		}
		c.want(200, "web", "DELETE", "/v1/internal/sessions/"+url.PathEscape(viaRec)+"/turn/permission", nil, nil)
		c.want(200, "web", "POST", "/v1/internal/sessions/"+url.PathEscape(viaRec)+"/interrupt", nil, nil)
	}

	// Topology 1: C is not linked to B.
	checkAll("unlinked")
	c.want(422, "web", "GET", "/v1/internal/sessions/"+url.PathEscape(recAtC), nil, nil)

	// Topology 2: C is also linked directly to B, with no grant for C's user on B.
	pairNamed(t, b, c, "To-c", "From-b")
	checkAll("linked-no-grant")
	if code := c.do("web", "GET", "/v1/internal/sessions/"+url.PathEscape(recAtC), nil, nil); code != 403 && code != 422 {
		t.Fatalf("direct B session without ?channel= gave %d, want 403 or 422", code)
	}
}
