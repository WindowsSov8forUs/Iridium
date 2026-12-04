package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/hub"
)

// A session that ran at another computer, by an Iridium before this one, has no quota of this
// computer's: what it says is not kept, and what was kept of its login before is dropped as the
// quota is read again.
func TestQuotaOfThisComputerAlone(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.StateDir = t.TempDir()
	m := &Manager{o: Options{Config: cfg, Hub: hub.New(), Logf: t.Logf}, hosted: map[string]*Hosted{}, quota: map[string]api.AgentQuota{}}
	here := &Hosted{m: m, id: "here", meta: meta{ID: "here", Agent: api.AgentCodex}, live: true}
	there := &Hosted{m: m, id: "there", meta: meta{ID: "there", Agent: api.AgentCodex, Machine: "m1"}, live: true}
	m.hosted["here"], m.hosted["there"] = here, there
	here.setQuota([]api.QuotaWindow{{Group: "session", Percent: 10}}, nil)
	there.setQuota([]api.QuotaWindow{{Group: "session", Percent: 90}}, nil)

	if got := m.Quota().Agents; len(got) != 1 || got[0].Windows[0].Percent != 10 || !got[0].Live {
		t.Fatalf("windows %+v, want this computer's alone", got)
	}
	if q, err := m.QuotaOf("there"); err != nil || q != nil {
		t.Fatalf("the one that ran elsewhere: %+v %v", q, err)
	}

	// What an Iridium before kept of another computer's login is not read.
	if err := os.WriteFile(filepath.Join(cfg.StatePath(), fileQuota), []byte(`[{"agent":"codex","windows":[{"group":"session","percent":10}]},{"agent":"codex","machine":"m1","windows":[{"group":"session","percent":90}]}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	m2 := &Manager{o: m.o, hosted: map[string]*Hosted{}, quota: map[string]api.AgentQuota{}}
	m2.loadQuota()
	if got := m2.Quota().Agents; len(got) != 1 || got[0].Windows[0].Percent != 10 {
		t.Fatalf("loaded %+v", got)
	}
}
