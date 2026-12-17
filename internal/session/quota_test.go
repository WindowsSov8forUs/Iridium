package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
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
	m := &Manager{o: Options{Config: cfg, Hub: hub.New(), Logf: t.Logf}, hosted: map[string]*Hosted{}, quota: map[string]keptQuota{}}
	here := &Hosted{m: m, id: "here", meta: meta{ID: "here", Agent: api.AgentCodex}, live: true}
	there := &Hosted{m: m, id: "there", meta: meta{ID: "there", Agent: api.AgentCodex, Machine: "m1"}, live: true}
	m.hosted["here"], m.hosted["there"] = here, there
	here.setQuota("", &agent.Usage{Windows: []api.QuotaWindow{{Group: "session", Percent: 10}}}, nil)
	there.setQuota("", &agent.Usage{Windows: []api.QuotaWindow{{Group: "session", Percent: 90}}}, nil)

	if got := m.Quota().Agents; len(got) != 1 || got[0].Windows[0].Percent != 10 || !got[0].Live {
		t.Fatalf("windows %+v, want this computer's alone", got)
	}
	if q, err := m.QuotaOf("there"); err != nil || q != nil {
		t.Fatalf("the one that ran elsewhere: %+v %v", q, err)
	}

	// What an Iridium before kept of another computer's login is dropped by the upgrade, once.
	if err := os.WriteFile(filepath.Join(cfg.StatePath(), fileQuota), []byte(`[{"agent":"codex","windows":[{"group":"session","percent":10}]},{"agent":"codex","machine":"m1","windows":[{"group":"session","percent":90}]}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := UpgradeQuota(cfg.StatePath()); n != 1 || err != nil {
		t.Fatalf("upgrade: %d %v", n, err)
	}
	if n, err := UpgradeQuota(cfg.StatePath()); n != 0 || err != nil {
		t.Fatalf("upgrade again: %d %v", n, err)
	}
	m2 := &Manager{o: m.o, hosted: map[string]*Hosted{}, quota: map[string]keptQuota{}}
	m2.loadQuota()
	if got := m2.Quota().Agents; len(got) != 1 || got[0].Windows[0].Percent != 10 {
		t.Fatalf("loaded %+v", got)
	}
}

// One pi process reports several providers. Only the current model's provider is shown
// in the session, and all providers on its login are live.
func TestPiProviderQuota(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.StateDir = t.TempDir()
	m := &Manager{o: Options{Config: cfg, Logf: t.Logf}, hosted: map[string]*Hosted{}, quota: map[string]keptQuota{}}
	h := &Hosted{m: m, id: "p", meta: meta{Agent: api.AgentPi}, live: true}
	m.hosted[h.id] = h
	h.onEvent(agent.ProviderQuotas{Providers: []agent.ProviderQuota{
		{Provider: "openai-codex", Windows: []api.QuotaWindow{{Group: "weekly", Percent: 24}}},
		{Provider: "deepseek", Balance: []api.Balance{{Currency: "CNY", Total: 85}}},
	}})
	if got := m.Quota().Agents; len(got) != 2 || !got[0].Live || !got[1].Live {
		t.Fatalf("live providers: %+v", got)
	}
	h.model = "openai-codex/gpt-5.4"
	if q, err := m.QuotaOf(h.id); err != nil || q == nil || len(q.Windows) != 1 || q.Windows[0].Percent != 24 {
		t.Fatalf("windows: %+v %v", q, err)
	}
	h.model = "deepseek/deepseek-chat"
	if q, err := m.QuotaOf(h.id); err != nil || q == nil || len(q.Balance) != 1 || q.Balance[0].Total != 85 {
		t.Fatalf("balance: %+v %v", q, err)
	}
	h.model = "openai/gpt-5.4"
	if q, err := m.QuotaOf(h.id); err != nil || q != nil {
		t.Fatalf("unknown provider: %+v %v", q, err)
	}
}

// Of the accounts kept of an agent, the one it is logged in to now is given (kumo, 2026-12-09:
// Antigravity's four accounts were sixteen rows), however recently the others were read; its
// account not read yet, the one read last.
func TestQuotaOfTheAccountLoggedIn(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.StateDir = t.TempDir()
	home := t.TempDir()
	m := &Manager{o: Options{Config: cfg, Hub: hub.New(), Logf: t.Logf, LoginHome: home}, hosted: map[string]*Hosted{}, quota: map[string]keptQuota{}}
	token := filepath.Join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token")
	if err := os.MkdirAll(filepath.Dir(token), 0o700); err != nil {
		t.Fatal(err)
	}
	login := func(email string, at time.Time) {
		t.Helper()
		if err := os.WriteFile(token, []byte(`{"id_token_email":"`+email+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(token, at, at) // a stamp that moves with each login
	}
	read := func(email string, pct float64) {
		t.Helper()
		m.setQuota(api.AgentQuota{Agent: api.AgentAgy, Account: email}, &agent.Usage{Windows: []api.QuotaWindow{
			{Group: "session", Model: "Gemini", Percent: pct}, {Group: "weekly", Model: "Gemini", Percent: pct}}})
		time.Sleep(2 * time.Millisecond) // the next read is newer
	}
	shown := func() (accounts []string, rows int) {
		t.Helper()
		for _, q := range m.Quota().Agents {
			if q.Agent == api.AgentAgy {
				accounts = append(accounts, q.Account)
				rows += len(q.Windows)
			}
		}
		return
	}
	t0 := time.Now()
	for i, email := range []string{"a@example.com", "b@example.com", "c@example.com", "d@example.com"} {
		login(email, t0.Add(time.Duration(i)*time.Second))
		read(email, float64(10*(i+1)))
	}
	m.setQuota(api.AgentQuota{Agent: api.AgentCodex}, &agent.Usage{Windows: []api.QuotaWindow{{Group: "session", Percent: 5}}})
	if got := m.Quota().Agents; len(got) != 2 {
		t.Fatalf("%d accounts given, want one an agent: %+v", len(got), got)
	}

	login("b@example.com", t0.Add(10*time.Second))
	if acc, rows := shown(); len(acc) != 1 || acc[0] != "b@example.com" || rows != 2 {
		t.Fatalf("logged in to b: %v, %d windows", acc, rows)
	}

	// The same login after a restart: kept with its mark (the marks' key is the store's; here
	// the one before's).
	m2 := &Manager{o: m.o, hosted: map[string]*Hosted{}, quota: map[string]keptQuota{}}
	m2.markerOnce.Do(func() { m2.marker = m.loginMarker() })
	m2.loadQuota()
	if got := m2.Quota().Agents; len(got) != 2 || got[0].Account != "b@example.com" {
		t.Fatalf("loaded %+v", got)
	}

	// An account not read yet: the one read last.
	login("e@example.com", t0.Add(20*time.Second))
	if acc, _ := shown(); len(acc) != 1 || acc[0] != "d@example.com" {
		t.Fatalf("logged in to one not read: %v", acc)
	}
}
