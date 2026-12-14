package server

import (
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

// A role can be saved before the Codex account that will run it has listed its models.
func TestCodexRoleEffort(t *testing.T) {
	t.Parallel()
	l := start(t)
	// This test has no avatar readers. Keep role edits from scheduling an asynchronous
	// face refresh that can outlive the test's store.
	l.s.faceMu.Lock()
	l.s.faceDue = true
	l.s.faceMu.Unlock()

	const path = "/v1/internal/roles"
	var role api.Role
	l.want(200, "web", "POST", path, api.NewRole{Role: api.Role{
		Name: "Astra", Agent: api.AgentCodex, Model: "gpt-6.3-astra", Effort: "persistent",
	}}, &role)
	if role.Effort != "persistent" {
		t.Fatalf("created role: %+v", role)
	}
	for _, level := range []string{"future-level", "persistent"} {
		l.want(200, "web", "PATCH", path+"/"+role.ID, api.RolePatch{Effort: &level}, nil)
		var roles []api.Role
		l.want(200, "web", "GET", path, nil, &roles)
		if len(roles) != 1 || roles[0].Effort != level {
			t.Fatalf("saved roles: %+v, want effort %q", roles, level)
		}
	}
}

// Recall and roles (docs/channels.md "角色"): channel message search works via POST internal/recall,
// memory routes are gone (404), and a role's persona/avatar card copies cleanly onto sessions
// started from it while remaining independent thereafter.
func TestRecallAndRoles(t *testing.T) {
	t.Parallel()
	l, ch, _ := two(t)
	first := l.memberIDs(ch)[0]

	// Memory routes are removed.
	l.want(404, "agent-in:"+first, "POST", "/v1/internal/remember", map[string]string{"text": "note"}, nil)
	l.want(404, "agent-in:"+first, "GET", "/v1/internal/memory", nil, nil)
	l.want(404, "web", "DELETE", "/v1/internal/memory/1?session="+first, nil, nil)

	// Channel message recall remains intact.
	var hits []api.RecallHit
	l.want(200, "agent-in:"+first, "POST", "/v1/internal/recall", api.Recall{Q: "first"}, &hits)
	if len(hits) == 0 || hits[0].Kind != "message" || hits[0].Channel != ch || !strings.Contains(hits[0].Get, "message.get") {
		t.Errorf("recalled of the channel: %+v", hits)
	}

	// Kept as a role (存为角色): copies of its persona and avatar go onto the card; a session
	// started from it gets copies of them and stays independent (kumo, 2026-12-06).
	l.want(200, "web", "PATCH", "/v1/internal/members/claude", map[string]any{"avatar": "🐟", "persona": "concise reviewer"}, nil)
	l.want(403, "agent-in:"+first, "POST", "/v1/internal/roles", api.NewRole{Session: first}, nil)
	var role api.Role
	l.want(200, "web", "POST", "/v1/internal/roles", api.NewRole{Session: first}, &role)
	if role.Name != "claude" || role.Agent != api.AgentClaude || role.Avatar == "" || role.Persona != "concise reviewer" {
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
	if p.Persona != "concise reviewer" || !strings.Contains(p.Avatar, "v=g") {
		t.Errorf("a session of the role: %+v", p)
	}
	// System prompt includes <role> persona and no <memory>.
	sys := l.s.selfText(third)
	if !sys.Has("role") || sys.Persona != "concise reviewer" {
		t.Errorf("system prompt persona: %+v", sys)
	}
	// Updating third's persona stays independent of first and role until saved over.
	l.want(200, "web", "PATCH", "/v1/internal/members/"+third, map[string]any{"persona": "updated persona"}, nil)
	l.want(200, "agent-in:"+first, "GET", "/v1/internal/self", nil, &p)
	if p.Persona != "concise reviewer" {
		t.Errorf("first persona changed: %+v", p)
	}
	l.want(404, "web", "POST", "/v1/internal/roles", api.NewRole{Session: third, Over: "nobody"}, nil)
	l.want(200, "web", "POST", "/v1/internal/roles", api.NewRole{Session: third, Over: role.ID}, &role)
	l.want(200, "web", "GET", "/v1/internal/roles", nil, &roles)
	if len(roles) != 1 || role.Name != "claude" || role.Persona != "updated persona" {
		t.Errorf("kept over: %+v; %+v", role, roles)
	}
	// Kept again, new: a name of its own.
	var again api.Role
	l.want(200, "web", "POST", "/v1/internal/roles", api.NewRole{Session: first}, &again)
	if again.Name != "claude-2" || again.ID == role.ID {
		t.Errorf("kept again: %+v", again)
	}
	// The card gone, the sessions keep their own persona.
	l.want(200, "web", "DELETE", "/v1/internal/roles/"+role.ID, nil, nil)
	l.want(200, "agent-in:"+third, "GET", "/v1/internal/self", nil, &p)
	if p.Persona != "updated persona" {
		t.Errorf("after role delete: %+v", p)
	}
	// No route makes a session a role's, or none's.
	l.want(404, "web", "DELETE", "/v1/internal/sessions/"+third+"/role", nil, nil)
}
