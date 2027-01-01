package server

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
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

func TestAgentIDMixedVersions(t *testing.T) {
	t.Parallel()
	newCh, oldRun := start(t), start(t)
	rm := pairLink(t, oldRun, newCh)

	// Direction 1: new channel node + old running node.
	// Joining puts <running-node>/agent:<sid> into newCh's channel.
	ch := newCh.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(newCh.work), Text: "hi"})
	newCh.waitReply("web", ch, "ok: hi")
	var ms api.ChannelMembers
	newCh.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "OldPeer"}, &ms)
	idx := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "OldPeer" })
	if idx < 0 {
		t.Fatalf("OldPeer not found: %+v", ms.Members)
	}
	sid := ms.Members[idx].Session
	canon := ident.AgentOf(oldRun.s.self, sid)
	legacy := ident.AgentOf(newCh.s.self, sid)
	if ms.Members[idx].Member != canon {
		t.Fatalf("member = %q, want canonical %q", ms.Members[idx].Member, canon)
	}
	// Wake works and delivers a turn on oldRun.
	newCh.send("web", ch, api.Send{Text: "@OldPeer HOLD"})
	waitFarTurn(t, oldRun, newCh, sid)
	// Member card lookup works using both canonical ID and legacy <newCh>/agent:<sid>.
	var card api.MemberCard
	newCh.want(200, "web", "GET", "/v1/internal/members/"+url.PathEscape(canon), nil, &card)
	if card.Session != sid {
		t.Fatalf("card canonical session = %q, want %q", card.Session, sid)
	}
	newCh.want(200, "web", "GET", "/v1/internal/members/"+url.PathEscape(legacy), nil, &card)
	if card.Session != sid {
		t.Fatalf("card legacy session = %q, want %q", card.Session, sid)
	}
	// Old peer leaving via legacy <newCh>/agent:<sid> is normalized and removes the row.
	newCh.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+url.PathEscape(legacy), nil, nil)
	if newCh.s.ch.In(ch, sid) {
		t.Fatalf("legacy leave did not remove %s from %s", sid, ch)
	}

	// Direction 2: verify memberPathID translation for peers with and without "agent-id".
	if !newCh.s.peerAgentID(oldRun.s.self) {
		t.Fatalf("expected live new peer %s to advertise agent-id", oldRun.s.self)
	}
	oldApp := "ffffffffffffffff"
	if oldRun.s.peerAgentID(oldApp) {
		t.Fatal("unknown peer must not report agent-id support")
	}
	localCh := oldRun.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(oldRun.work), Text: "hi"})
	oldRun.waitReply("web", localCh, "ok: hi")
	localSID := oldRun.agentOf(localCh)
	if got := oldRun.s.memberPathID(oldApp, "self", caller{session: localSID}); got != ident.AgentOf(oldApp, localSID) {
		t.Fatalf("old peer self = %q, want %q", got, ident.AgentOf(oldApp, localSID))
	}
	if got := oldRun.s.memberPathID(oldApp, ident.AgentOf(oldRun.s.self, localSID), caller{}); got != ident.AgentOf(oldApp, localSID) {
		t.Fatalf("old peer self/agent = %q, want %q", got, ident.AgentOf(oldApp, localSID))
	}
	if got := oldRun.s.memberPathID(newCh.s.self, "self", caller{session: localSID}); got != ident.AgentOf(oldRun.s.self, localSID) {
		t.Fatalf("new peer self = %q, want %q", got, ident.AgentOf(oldRun.s.self, localSID))
	}
	// Also verify old peer's cardFromNode path works when hitting new running node.
	oldRun.want(200, "web", "GET", "/v1/internal/members/"+url.PathEscape(ident.AgentOf(oldRun.s.self, localSID)), nil, &card)
	if card.Session != localSID {
		t.Fatalf("card on new running node = %q, want %q", card.Session, localSID)
	}
}

func TestAgentIDAntiImpersonation(t *testing.T) {
	t.Parallel()
	a, b := start(t), start(t)
	pairLink(t, a, b)

	ch := a.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(a.work), Text: "hi"})
	a.waitReply("web", ch, "ok: hi")
	localSID := a.agentOf(ch)

	// Peer cannot spoof a local session via Satori-User-ID: agent:<localSID> (ownAgentLogin).
	if !a.s.ownAgentLogin(b.s.self, ident.AgentPrefix+localSID) {
		t.Fatalf("ownAgentLogin failed to flag local session %s", localSID)
	}
	// Also verify linkAgent rejects peer claiming a local session or a third node's far session.
	if _, ok := a.s.linkAgent(gate.Identity{App: b.s.self, Self: a.s.self}, localSID, ""); ok {
		t.Fatalf("linkAgent allowed peer %s to impersonate local session %s", b.s.self, localSID)
	}
	thirdSID := "77777777-6666-5555-4444-333333333333"
	if err := a.s.keepFar(thirdSID, farRow{App: "cccccccccccccccc", Login: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.s.linkAgent(gate.Identity{App: b.s.self, Self: a.s.self}, thirdSID, ""); ok {
		t.Fatalf("linkAgent allowed peer %s to impersonate third-node session %s", b.s.self, thirdSID)
	}
	// Real HTTP request from peer B attempting to spoof a local session is refused (403, no login row).
	peerTok := b.s.links.Tokens()[mustLinkID(t, b, a.s.self)]
	if peerTok == "" {
		t.Fatalf("missing link token on B for A")
	}
	localLogin := ident.AgentPrefix + localSID
	req, err := http.NewRequest("POST", a.base+"/v1/message.list", bytes.NewReader([]byte(`{"channel_id":"`+ch+`"}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+peerTok)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(satori.HeaderPlatform, "iridium")
	req.Header.Set(satori.HeaderUser, localLogin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(raw), errOwnAgent.Rule) {
		t.Fatalf("HTTP spoof local: got %d %s, want 403 %q", resp.StatusCode, raw, errOwnAgent.Rule)
	}
	if _, found, err := a.s.st.Login(b.s.self, localLogin); err != nil || found {
		t.Fatalf("HTTP spoof local created login row: found=%v err=%v", found, err)
	}
	// HTTP login header carrying <self>/agent:<localSID> contains '/' and is refused by validLogin.
	if validLogin(ident.AgentOf(a.s.self, localSID)) {
		t.Fatal("validLogin unexpectedly accepted node-qualified agent ID")
	}

	// Agent running on R seated in channels of both A and C: called by A, it may read and speak in C;
	// C attributes the message to A's login (not the seated agent running on R).
	a3, r3, c3 := start(t), start(t), start(t)
	rm := pairLink(t, r3, a3)
	pairNamed(t, r3, c3, "To-c3", "From-r3c")
	pairNamed(t, c3, a3, "To-a3c", "From-c3")
	pairNamed(t, a3, c3, "To-c3a", "From-a3")
	ch3 := a3.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(a3.work), Text: "hi"})
	a3.waitReply("web", ch3, "ok: hi")
	var ms3 api.ChannelMembers
	a3.want(200, "web", "POST", "/v1/internal/channels/"+ch3+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "Helper"}, &ms3)
	idx3 := slices.IndexFunc(ms3.Members, func(m api.ChannelMember) bool { return m.Nick == "Helper" })
	if idx3 < 0 {
		t.Fatalf("Helper not found: %+v", ms3.Members)
	}
	sid3 := ms3.Members[idx3].Session
	var room3 satori.Channel
	c3.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]string{"name": "croom"}, "_data": map[string]string{"cwd": atHost(c3.work)}}, &room3)
	c3.want(200, "socket", "PUT", grantPath("link:"+mustLinkID(t, c3, a3.s.self), a3.s.personID(a3.s.meID())), api.MachineGrant{All: true, Bash: true, Harness: []string{"*"}}, nil)
	r3.want(200, "socket", "PUT", grantPath("link:"+mustLinkID(t, r3, c3.s.self), c3.s.personID(c3.s.meID())), api.MachineGrant{All: true, Bash: true, Admin: true, Harness: []string{"*"}}, nil)
	c3.want(200, "web", "POST", "/v1/internal/channels/"+room3.ID+"/members", api.NewMember{Session: sid3, Node: r3.s.self, Nick: "Helper"}, nil)

	a3.send("web", ch3, api.Send{Text: "@Helper HOLD"})
	waitFarTurn(t, r3, a3, sid3)
	r3.want(200, "agent-in:"+sid3, "POST", "/v1/message.list", map[string]any{"channel_id": c3.s.self + "/" + room3.ID}, nil)
	r3.want(200, "agent-in:"+sid3, "POST", "/v1/message.create", map[string]any{"channel_id": c3.s.self + "/" + room3.ID, "content": "to C"}, nil)
	var page struct {
		Data []satori.Message `json:"data"`
	}
	c3.wantSat(200, "web", "message.list", map[string]any{"channel_id": room3.ID}, &page)
	wantAuthor := ident.AgentOf(a3.s.self, sid3)
	mi := slices.IndexFunc(page.Data, func(m satori.Message) bool { return m.Content == "to C" })
	if mi < 0 {
		t.Fatalf("message %q not found at C: %+v", "to C", page.Data)
	}
	if got := page.Data[mi].User.ID; got != wantAuthor {
		t.Fatalf("message %q at C attributed to %q, want %q", "to C", got, wantAuthor)
	}
	if _, asSeat := c3.s.sessionOf(wantAuthor); asSeat {
		t.Fatalf("C unexpectedly treated A's login %s as the seated agent", wantAuthor)
	}
}

func TestAgentIDGuestCardMountedFar(t *testing.T) {
	t.Parallel()
	host, room := start(t), start(t)
	peer := pairLink(t, host, room)
	roomGroup, err := room.s.st.AddWorkspace("room-g", room.work)
	if err != nil {
		t.Fatal(err)
	}
	otherGroup, err := room.s.st.AddWorkspace("other-g", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ch := joinChannel(t, room, "room-ch", roomGroup)
	var ms api.ChannelMembers
	room.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: peer.App, Nick: "Helper"}, &ms)
	idx := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Node == peer.App })
	if idx < 0 {
		t.Fatalf("mounted far agent not found: %+v", ms.Members)
	}
	far := ms.Members[idx]
	path := "/v1/internal/members/" + url.PathEscape(far.Member)
	var ms2 api.ChannelMembers
	room.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "Local"}, &ms2)
	li := slices.IndexFunc(ms2.Members, func(m api.ChannelMember) bool { return m.Nick == "Local" })
	if li < 0 {
		t.Fatalf("local agent not found: %+v", ms2.Members)
	}
	localPath := "/v1/internal/members/" + url.PathEscape(ms2.Members[li].Member)

	guest := room.addGuest("guest1")
	cross := room.addGuest("cross1")
	room.want(200, "socket", "PUT", grantPath(store.Host, room.s.personID(cross)), api.MachineGrant{Bash: true, Guilds: []int64{otherGroup}}, nil)
	room.want(200, "web", "PUT", "/v1/internal/channels/"+ch+"/people/"+url.PathEscape(room.s.personID(guest)), nil, nil)
	room.want(200, "web", "PUT", "/v1/internal/channels/"+ch+"/people/"+url.PathEscape(room.s.personID(cross)), nil, nil)

	for _, tc := range []struct {
		name, login string
		color       api.Color
		allow422    bool
	}{
		{"guest", guest, "red", false},
		{"cross-group", cross, "blue", true},
	} {
		req := httptest.NewRequest("PATCH", path, nil)
		req.SetPathValue("who", far.Member)
		cal := caller{Identity: gate.Identity{App: room.s.self, Login: tc.login, Self: room.s.self}}
		if room.s.itselfOrLinked("who")(cal, req) {
			t.Fatalf("%s unexpectedly passed itselfOrLinked for mounted far agent %s", tc.name, far.Member)
		}
		persona := "hacked"
		code := room.asLogin(room.s.webToken, tc.login, "PATCH", path, api.ProfilePatch{Persona: &persona}, nil)
		if code != 403 && !(tc.allow422 && code == 422) {
			t.Fatalf("%s patched persona on mounted far agent: got %d, want 403", tc.name, code)
		}
		c := tc.color
		farCode := room.asLogin(room.s.webToken, tc.login, "PATCH", path, api.ProfilePatch{Color: &c}, nil)
		if tc.name == "guest" && farCode != 200 {
			t.Fatalf("guest patched color on mounted far agent: got %d, want 200", farCode)
		}
		if tc.name == "cross-group" {
			localCode := room.asLogin(room.s.webToken, tc.login, "PATCH", localPath, api.ProfilePatch{Color: &c}, nil)
			if farCode != localCode {
				t.Fatalf("cross-group color mismatch: mounted far=%d, local=%d", farCode, localCode)
			}
		}
	}
	allowed := "allowed"
	room.want(200, "web", "PATCH", path, api.ProfilePatch{Persona: &allowed}, nil)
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
