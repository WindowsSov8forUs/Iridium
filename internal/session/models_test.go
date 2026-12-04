package session

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Claude's "default" says the account's model (Fable 5.2); the settings' "model" is what one given
// none runs: that one is marked, in the list as a new session's menu has it (NamedModels).
func TestSettingsDefault(t *testing.T) {
	ms := []api.Model{
		{Value: "default", Name: "Default (recommended)", Description: "Fable 5.2", Resolved: "claude-fable-5-2"},
		{Value: "opus", Name: "Opus 5.5", Resolved: "claude-opus-5-5"},
		{Value: "fable", Name: "Fable 5.2", Resolved: "claude-fable-5-2"},
		{Value: "sonnet", Name: "Sonnet 5.5", Resolved: "claude-sonnet-5-5"},
	}
	for _, c := range []struct{ settings, want string }{{"", "fable"}, {"claude-opus-5-5", "opus"}, {"sonnet", "sonnet"}, {"claude-made-up", "claude-made-up"}} {
		got := slices.Clone(ms)
		settingsDefault(got, c.settings)
		def, ok := api.DefaultModel(api.NamedModels(got))
		if !ok || def.Value != c.want {
			t.Errorf("settings %q: default %+v, want %s", c.settings, def, c.want)
		}
	}
}

// RefreshQuota with no process of the agent running: its process is started with no turn, asked
// and stopped, and what it said is the quota read; not again within the minute; nothing left.
func TestRefreshQuotaStartsOne(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	if q := r.m.Quota(); len(q.Agents) != 0 {
		t.Fatalf("read before any ran: %+v", q)
	}
	ctx, cancel := context.WithTimeout(bg, 30*time.Second)
	defer cancel()
	if err := r.m.RefreshQuota(ctx, api.AgentClaude, ""); err != nil {
		t.Fatal(err)
	}
	q := r.m.Quota()
	if len(q.Agents) != 1 || q.Agents[0].Agent != api.AgentClaude || q.Agents[0].Account != "user@example.com" || len(q.Agents[0].Windows) != 1 || q.Agents[0].Windows[0].Percent != 10 || q.Agents[0].Live {
		t.Fatalf("the quota read: %+v", q)
	}
	at := q.Agents[0].At
	time.Sleep(5 * time.Millisecond)
	if err := r.m.RefreshQuota(ctx, api.AgentClaude, ""); err != nil {
		t.Fatal(err)
	}
	if again := r.m.Quota().Agents[0].At; again != at {
		t.Errorf("asked again within the minute: %d then %d", at, again)
	}
	if dirs, _ := filepath.Glob(filepath.Join(r.m.holdRoot(), "quota-*")); len(dirs) != 0 {
		t.Errorf("its directory left: %v", dirs)
	}
	if got, _ := r.m.List(bg); len(got) != 0 {
		t.Errorf("a session left: %+v", got)
	}
}
