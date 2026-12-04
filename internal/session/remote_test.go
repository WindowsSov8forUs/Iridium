package session

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/agent/dsh"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/harness"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

func presetIDs(l []agent.Preset) string {
	ids := make([]string, len(l))
	for i, p := range l {
		ids[i] = p.ID
	}
	return strings.Join(ids, " ")
}

// At a machine with the dsh plugin speaking dsh.inproc, presets come from Desktop's registry
// (agent.presets), models come from desktop.models, broken presets are rejected, and Prepare sets
// Host.Inproc without agent.prepare or patch files.
func TestRemotePresets(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	hub := &remote.Hub{Logf: t.Logf}
	r := newRig(t, func(_ *config.Config, o *Options) { o.Remote = hub })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { hub.Serve(w, req, "m1", "pc") }))
	t.Cleanup(srv.Close)
	there := t.TempDir()
	desktop := filepath.Join(there, "desktop")
	os.MkdirAll(desktop, 0o700)
	os.WriteFile(filepath.Join(desktop, "open.json"), []byte("[]"), 0o600)
	presets := `{"default": "mine", "presets": [
		{"id": "standard", "plugins": "- id: persona\n  name: '@deepseek-ai/dsh-persona'\n"},
		{"id": "mine", "name": "Mine", "description": "My own", "plugins": "- id: persona\n  name: '@deepseek-ai/dsh-persona'\n  config:\n    prefix: You are mine.\n- id: tool-web\n  name: '@deepseek-ai/dsh-tool-web'\n"},
		{"id": "gone", "plugins": "", "broken": "missing service"}]}`
	os.WriteFile(filepath.Join(desktop, "presets.json"), []byte(presets), 0o600)
	os.WriteFile(filepath.Join(desktop, "models.json"), []byte(`{"default":"openrouter/x/y","models":[{"value":"openrouter/x/y","name":"XY"}]}`), 0o600)
	agents, _ := json.Marshal([]wire.AgentInfo{{Agent: "dsh", Argv: []string{"@dsh-desktop"}, Version: "0.2.2-rc.5", Home: filepath.Join(there, ".dsh")}})
	cmd := exec.Command("node", filepath.Join(testagent.DSHPlugin(t), "test", "run.mjs"), "ws"+strings.TrimPrefix(srv.URL, "http"), "tok", filepath.Join(there, "executor"))
	cmd.Env = append(os.Environ(), "IRIDIUM_TEST_AGENTS="+string(agents), "IRIDIUM_TEST_DSH="+desktop, `IRIDIUM_TEST_INPROC=["/bin/true"]`)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Signal(syscall.SIGTERM); _ = cmd.Wait() })
	waitFor(t, "the executor", func() bool { _, ok := hub.Machine("m1").Hello(); return ok })

	launch := agent.SpawnOptions{Session: "x", Cwd: "/w", Remote: &agent.Remote{Argv: []string{"@dsh-desktop"}}}
	if err := r.m.o.Channels[api.AgentDsh].(harness.Launcher).Prepare(bg, harness.Ref{ID: "x", As: "x", Agent: api.AgentDsh, Machine: "m1"}, &launch); err != nil {
		t.Fatal(err)
	}
	if launch.Host == nil || !launch.Host.Inproc || launch.Host.Prepare != nil {
		t.Fatalf("expected inproc host without agent.prepare, got %+v", launch.Host)
	}
	cat, err := launch.Catalog()
	if err != nil || cat.Default != "openrouter/x/y" || len(cat.Models) != 1 {
		t.Fatalf("desktop.models: %+v %v", cat, err)
	}

	l, def, err := r.m.Presets(bg, api.AgentDsh, "m1")
	if err != nil || def != "mine" || presetIDs(l) != "standard mine" || l[1].Name != "Mine" || l[1].Description != "My own" {
		t.Fatalf("presets: %+v %q %v", l, def, err)
	}
	if _, err := r.m.checkPreset(bg, api.AgentDsh, "m1", "gone"); !errors.Is(err, ErrBadRequest) {
		t.Errorf("a broken preset: %v", err)
	}
	// Spawn inproc uses @dsh-desktop --preset mine without any --patch.
	spec, err := dsh.New(dsh.Options{}).Spawn(agent.SpawnOptions{Session: "x", Cwd: "/w", Preset: "mine", Host: launch.Host, Remote: launch.Remote})
	if err != nil || len(spec.Argv) < 3 || spec.Argv[0] != "@dsh-desktop" || spec.Argv[1] != "--preset" || spec.Argv[2] != "mine" {
		t.Fatalf("inproc spawn: %+v %v", spec, err)
	}
}
