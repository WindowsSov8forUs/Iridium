package server

import (
	"slices"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Memory and recall (docs/channels.md "记忆"): an agent keeps a note, finds it and the
// channel's words again; a role's card has a copy of its session's, and a session started from
// it a copy of the card's.
func TestMemoryAndRoles(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	first := l.memberIDs(ch)[0]
	var kept struct{ ID int64 }
	l.want(200, "agent-in:"+first, "POST", "/v1/internal/remember", api.Remember{Text: "kumo wants short answers (#1)"}, &kept)
	l.want(400, "agent-in:"+first, "POST", "/v1/internal/remember", api.Remember{Text: strings.Repeat("x", api.MemoryMax+1)}, nil)
	l.want(400, "web", "POST", "/v1/internal/remember", api.Remember{Text: "not an agent"}, nil)
	var mem []api.Memory
	l.want(200, "agent-in:"+first, "GET", "/v1/internal/memory", nil, &mem)
	// Kept outside a call: kept in no channel (hereOf), at no message (a session is no channel,
	// docs/route.md).
	if len(mem) != 1 || mem[0].ID != kept.ID || mem[0].Session != first || mem[0].Channel != "" || mem[0].Seq != 0 {
		t.Fatalf("its memory: %+v", mem)
	}
	var hits []api.RecallHit
	l.want(200, "agent-in:"+first, "POST", "/v1/internal/recall", api.Recall{Q: "short"}, &hits)
	if len(hits) == 0 || hits[0].Kind != "memory" {
		t.Errorf("recalled: %+v", hits)
	}
	l.want(200, "agent-in:"+first, "POST", "/v1/internal/recall", api.Recall{Q: "first"}, &hits)
	if len(hits) == 0 || hits[0].Kind != "message" || hits[0].Channel != ch || !strings.Contains(hits[0].Get, "message.get") {
		t.Errorf("recalled of the channel: %+v", hits)
	}
	// The other agent's memory is its own.
	l.want(200, "agent-in:"+second, "GET", "/v1/internal/memory", nil, &mem)
	if len(mem) != 0 {
		t.Errorf("another's memory: %+v", mem)
	}
	// Kept as a role (存为角色): copies of its card and its memory go onto the card; a session
	// started from it has copies of them, and is none of the role's (kumo, 2026-12-06).
	l.want(200, "web", "PATCH", "/v1/internal/members/claude", map[string]any{"avatar": "🐟"}, nil)
	l.want(403, "agent-in:"+first, "POST", "/v1/internal/roles", api.NewRole{Session: first}, nil)
	var role api.Role
	l.want(200, "web", "POST", "/v1/internal/roles", api.NewRole{Session: first}, &role)
	if role.Name != "claude" || role.Agent != api.AgentClaude || role.Avatar == "" || role.Memories != 1 {
		t.Fatalf("the role: %+v", role)
	}
	var roles []api.Role
	l.want(200, "web", "GET", "/v1/internal/roles", nil, &roles)
	if len(roles) != 1 {
		t.Fatalf("the roles: %+v", roles)
	}
	third := l.agentOf(l.create(200, "web", api.NewSession{Role: "claude", Cwd: atHost(l.work), Text: "hello"}))
	// Its role's name is not its name (kumo, 2026-12-06): the tests give it one (testNames).
	if name := l.s.ch.Name(third); name == "claude" || name == "" {
		t.Errorf("its name %q", name)
	}
	var p api.Self
	l.want(200, "agent-in:"+third, "GET", "/v1/internal/self", nil, &p)
	if len(p.Memory) != 1 || !strings.Contains(p.Avatar, "v=g") {
		t.Errorf("a session of the role: %+v", p)
	}
	// Each its own from then on: what the new one remembers is neither the first's nor the card's.
	l.want(200, "agent-in:"+third, "POST", "/v1/internal/remember", api.Remember{Text: "third's own"}, &kept)
	l.want(200, "agent-in:"+first, "GET", "/v1/internal/memory", nil, &mem)
	if len(mem) != 1 {
		t.Errorf("the first's memory: %+v", mem)
	}
	l.want(200, "web", "GET", "/v1/internal/roles", nil, &roles)
	if roles[0].Memories != 1 {
		t.Errorf("the card's memory: %+v", roles[0])
	}
	// A person forgets a memory: the session's alone.
	l.want(200, "web", "DELETE", "/v1/internal/memory/"+itoa(kept.ID)+"?session="+third, nil, nil)
	l.want(200, "agent-in:"+third, "GET", "/v1/internal/memory", nil, &mem)
	if len(mem) != 1 || mem[0].Text != "kumo wants short answers (#1)" {
		t.Errorf("forgotten: %+v", mem)
	}
	// 存为角色 over the card: the third's memory and card in place of what it had, its name kept.
	l.want(200, "agent-in:"+third, "POST", "/v1/internal/remember", api.Remember{Text: "one more"}, nil)
	l.want(404, "web", "POST", "/v1/internal/roles", api.NewRole{Session: third, Over: "nobody"}, nil)
	l.want(200, "web", "POST", "/v1/internal/roles", api.NewRole{Session: third, Over: role.ID}, &role)
	l.want(200, "web", "GET", "/v1/internal/roles", nil, &roles)
	if len(roles) != 1 || role.Name != "claude" || role.Memories != 2 {
		t.Errorf("kept over: %+v; %+v", role, roles)
	}
	// Kept again, new: a name of its own.
	var again api.Role
	l.want(200, "web", "POST", "/v1/internal/roles", api.NewRole{Session: first}, &again)
	if again.Name != "claude-2" || again.ID == role.ID {
		t.Errorf("kept again: %+v", again)
	}
	// The card gone, the sessions keep what they remember.
	l.want(200, "web", "DELETE", "/v1/internal/roles/"+role.ID, nil, nil)
	l.want(200, "agent-in:"+third, "GET", "/v1/internal/memory", nil, &mem)
	if len(mem) != 2 {
		t.Errorf("after the role: %+v", mem)
	}
	// No route makes a session a role's, or none's.
	l.want(404, "web", "DELETE", "/v1/internal/sessions/"+third+"/role", nil, nil)
}

func TestSelfShowsEffectiveTurnAccess(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	s, pc := w.l.s, w.pc.App.ID
	if _, err := s.gate().SetOwner(pc, w.kumo); err != nil {
		t.Fatal(err)
	}
	if err := s.gate().SetComputerUsers(pc, w.kumo, []string{w.guest}); err != nil {
		t.Fatal(err)
	}
	self := func(who byte) api.Self {
		t.Helper()
		var out api.Self
		if code := w.get(who, "/v1/internal/self", &out); code != 200 {
			t.Fatalf("GET self: %d", code)
		}
		return out
	}
	hasPC := func(out api.Self) bool {
		return slices.ContainsFunc(out.Computers, func(c api.CallComputer) bool { return c.Name == atRef("pc") })
	}
	for _, who := range []byte{'B', 'A'} {
		out := self(who)
		if out.ActsAs.Login != w.guest || !out.ActsAs.Guest || out.ActsAs.Unknown || !slices.Equal(out.ActsAs.Channels, []string{w.a}) || !hasPC(out) {
			t.Fatalf("%c: actor %+v, computers %+v", who, out.ActsAs, out.Computers)
		}
	}
	if err := s.gate().SetComputerUsers(pc, w.kumo, nil); err != nil {
		t.Fatal(err)
	}
	if hasPC(self('A')) {
		t.Fatal("revoked computer still listed in the guest's turn")
	}
	s.noteOrigin(caller{Identity: noOne()}, w.helperA, "")
	out := self('A')
	if !out.ActsAs.Unknown || !out.ActsAs.Guest || out.ActsAs.Login != "" || len(out.ActsAs.Channels)+len(out.ActsAs.Guilds) != 0 || hasPC(out) {
		t.Fatalf("unattributed turn: %+v, %+v", out.ActsAs, out.Computers)
	}
}
