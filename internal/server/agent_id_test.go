package server

import (
	"net/http"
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
