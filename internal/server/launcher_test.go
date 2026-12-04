package server

import (
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

// An agent started by ir inside another's session (no caller in the body) hangs under that one,
// in its folder for "."; one the page starts has no launcher.
func TestLauncherFromSession(t *testing.T) {
	t.Parallel()
	l := start(t)
	top := l.agentOf(l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work}))
	// The channel made for the one top starts has both: the new agent and top.
	child := ""
	for _, id := range l.memberIDs(l.create(200, "agent-in:"+top, api.NewSession{Agent: api.AgentClaude, Cwd: "."})) {
		if id != top {
			child = id
		}
	}
	var list []api.Session
	list = l.sessions("web")
	got := map[string]api.Session{}
	for _, s := range list {
		got[s.ID] = s
	}
	if s, ok := got[top]; !ok || s.Launcher != "" {
		t.Errorf("the page's session has a launcher: %+v", s)
	}
	if s := got[child]; child == "" || s.Launcher != top || s.Cwd != l.work {
		t.Errorf("the child: launcher %q cwd %q, want %q %q", s.Launcher, s.Cwd, top, l.work)
	}
}
