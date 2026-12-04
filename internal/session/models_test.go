package session

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// A probe of a computer's models (ProbeModels) starts its agent only when asked to (start), never
// for a reading; one that failed is not run again before 1, 5, then 30 minutes, each failure in a
// row longer; the computer connecting again starts over.
func TestProbeBackoff(t *testing.T) {
	t.Parallel()
	hub := &remote.Hub{Logf: t.Logf}
	r := newRig(t, func(_ *config.Config, o *Options) { o.Remote = hub })
	var mu sync.Mutex
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	r.m.probeNow = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	later := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { hub.Serve(w, req, "m1", "pc") }))
	t.Cleanup(srv.Close)
	there := t.TempDir()
	// Its Claude: each start written down, and it ends at once, saying nothing.
	starts := filepath.Join(there, "starts")
	exe, err := executor.New(executor.Options{URL: "ws" + strings.TrimPrefix(srv.URL, "http"), State: filepath.Join(there, "executor"), Logf: t.Logf,
		Agents: []wire.AgentInfo{{Agent: "claude", Version: "2.1.318", Argv: []string{"/bin/sh", "-c", "echo x >> " + starts + "; exit 1", "claude"}}}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = exe.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; exe.Close() })
	waitFor(t, "the executor", func() bool { _, ok := hub.Machine("m1").Hello(); return ok })
	count := func() int {
		b, _ := os.ReadFile(starts)
		return strings.Count(string(b), "x")
	}
	probe := func(start bool) error {
		_, _, err := r.m.ProbeModels(bg, api.AgentClaude, "m1", start)
		return err
	}

	if err := probe(false); !errors.Is(err, ErrNotProbed) || count() != 0 {
		t.Fatalf("a reading: %v, %d started", err, count())
	}
	if err := probe(true); err == nil || count() != 1 {
		t.Fatalf("asked: %v, %d started", err, count())
	}
	for _, step := range []struct {
		wait time.Duration
		want int
	}{
		{0, 1},                // the failure at once
		{59 * time.Second, 1}, // within a minute
		{2 * time.Second, 2},  // past it: again, failed a second time
		{4 * time.Minute, 2},  // within five
		{time.Minute, 3},      // past them: a third
		{29 * time.Minute, 3}, // within thirty
		{time.Minute, 4},      // past them
		{29 * time.Minute, 4}, // thirty again
	} {
		later(step.wait)
		at := time.Now()
		if err := probe(true); err == nil || count() != step.want {
			t.Fatalf("after %v more: %v, %d started, want %d", step.wait, err, count(), step.want)
		}
		if step.want == count() && time.Since(at) > 2*time.Second && step.wait < time.Minute {
			t.Errorf("within the backoff, answered in %v", time.Since(at))
		}
		_ = probe(false)
		if count() != step.want {
			t.Fatalf("a reading started one: %d", count())
		}
	}
	// It connects again: asked anew at once.
	exe.Drop()
	waitFor(t, "a probe after it connected again", func() bool { _ = probe(true); return count() == 5 })
	if dirs, _ := filepath.Glob(filepath.Join(r.m.holdRoot(), "models-*")); len(dirs) != 0 {
		t.Errorf("probes' directories left: %v", dirs)
	}
}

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
