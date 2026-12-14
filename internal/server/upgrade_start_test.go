package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/store/storetest"
	"github.com/kumoSleeping/iridium/internal/upgrade"
)

// stops is a launcher that only notes the units asked to stop.
type stops struct {
	mu    sync.Mutex
	units []string
}

func (l *stops) Start(context.Context, platform.Unit) error { return nil }
func (l *stops) Stop(_ context.Context, name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.units = append(l.units, name)
	return nil
}
func (l *stops) Kill(context.Context, string, string, bool) error { return nil }
func (l *stops) State(context.Context, string) (platform.State, error) {
	return platform.State{}, nil
}
func (l *stops) List(context.Context, string) ([]string, error) { return nil, nil }

// holdDir writes a hosted session's directory, as an older Iridium left it.
func holdDir(t *testing.T, state, id, meta string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(session.HoldRoot(state), id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	files[session.MetaFile] = meta
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// The sessions of kind link from before 0.2.108: one whose Iridium is known kept as that
// Iridium's, pending, its last state its kind; one whose is not, nothing kept; both stopped and
// put aside. A session of another kind is left as it is; done once.
func TestUpgradeLinkSessions(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	cfg := config.Config{StateDir: state, UnitPrefix: "iridium-test-"}
	st, err := store.Open(storetest.Seeded(t, filepath.Join(state, "iridium.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const known, unknown, own = "11111111-0000-0000-0000-000000000001", "11111111-0000-0000-0000-000000000002", "11111111-0000-0000-0000-000000000003"
	holdDir(t, state, known, `{"id":"`+known+`","agent":"link","cwd":"/x","created":1}`, map[string]string{"far-record.json": `{"at":1,"head":"h","kind":"codex"}`})
	holdDir(t, state, unknown, `{"id":"`+unknown+`","agent":"link","cwd":"/x","created":1}`, map[string]string{})
	ownDir := holdDir(t, state, own, `{"id":"`+own+`","agent":"claude","cwd":"/x","created":1}`, map[string]string{})
	st.Keep("link:"+known, `{"app":"east","login":"helper"}`)
	l := &stops{}
	BeforeLoad(cfg, st, l, t.Logf)

	var r farRow
	if json.Unmarshal([]byte(st.Kept(farPrefix+known)), &r) != nil || r != (farRow{App: "east", Login: "helper", Kind: api.AgentCodex, Pending: true}) {
		t.Fatalf("far row: %q", st.Kept(farPrefix+known))
	}
	var s api.SessionState
	if json.Unmarshal([]byte(st.Kept(farStatePrefix+known)), &s) != nil || s.ID != known || s.Agent != api.AgentCodex {
		t.Fatalf("far state: %q", st.Kept(farStatePrefix+known))
	}
	if st.Kept(farPrefix+unknown) != "" || st.Kept("link:"+known) != "" {
		t.Fatal("kept what it should not")
	}
	slices.Sort(l.units)
	if !slices.Equal(l.units, []string{"iridium-test-" + known, "iridium-test-" + unknown}) {
		t.Fatalf("stopped: %v", l.units)
	}
	for _, id := range []string{known, unknown} {
		if _, err := os.Stat(filepath.Join(session.HoldRoot(state), id)); !os.IsNotExist(err) {
			t.Fatalf("%s left: %v", id, err)
		}
		if _, err := os.Stat(filepath.Join(state, "released", id, session.MetaFile)); err != nil {
			t.Fatalf("%s not put aside: %v", id, err)
		}
	}
	if _, err := os.Stat(filepath.Join(ownDir, session.MetaFile)); err != nil {
		t.Fatalf("another kind's moved: %v", err)
	}
	if st.Kept(upgrade.Prefix+"0.2.109-link-sessions") == "" {
		t.Fatal("not marked done")
	}
	// Done: not again.
	holdDir(t, state, unknown, `{"id":"`+unknown+`","agent":"link","cwd":"/x","created":1}`, map[string]string{})
	BeforeLoad(cfg, st, l, t.Logf)
	if len(l.units) != 2 {
		t.Fatalf("run again: %v", l.units)
	}
}

// A node already upgraded to 0.2.126 must repair its bindings even though NodeIDs is done.
func TestUpgradeGitHubReseal(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	st, err := store.Open(filepath.Join(state, "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Keep(upgrade.Prefix+"0.2.126-node-ids", "done"); err != nil {
		t.Fatal(err)
	}
	const login, token = "account", "test-token"
	member := st.Node() + "/" + login
	if err := st.PutGitHub(store.GitHub{Member: login, Login: "octocat"}, token); err != nil {
		t.Fatal(err)
	}
	if err := st.Keep("github:"+member, st.Kept("github:"+login)); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteGitHub(login); err != nil {
		t.Fatal(err)
	}
	BeforeLoad(config.Config{StateDir: state, UnitPrefix: "iridium-test-"}, st, &stops{}, t.Logf)
	if _, got, ok, err := st.GitHubToken(member); err != nil || !ok || got != token {
		t.Fatalf("binding after startup: found %t, token matches %t, error %v", ok, got == token, err)
	}
	if st.Kept(upgrade.Prefix+"0.2.127-github-reseal") == "" {
		t.Error("GitHub reseal not marked done")
	}
}

// 0.2.121-quota-machines: the quota an earlier Iridium kept of another computer's login is
// dropped from quota.json before the sessions load; this computer's stays.
func TestUpgradeQuotaMachines(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	cfg := config.Config{StateDir: state, UnitPrefix: "iridium-test-"}
	st, err := store.Open(filepath.Join(state, "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	path := filepath.Join(cfg.StatePath(), "quota.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`[{"agent":"codex","windows":[]},{"agent":"codex","machine":"m1","windows":[]}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	BeforeLoad(cfg, st, &stops{}, t.Logf)
	var got []map[string]any
	if b, err := os.ReadFile(path); err != nil || json.Unmarshal(b, &got) != nil || len(got) != 1 || got[0]["machine"] != nil {
		t.Fatalf("quota.json: %s %v", got, err)
	}
	if st.Kept(upgrade.Prefix+"0.2.121-quota-machines") == "" {
		t.Error("not marked done")
	}
}
