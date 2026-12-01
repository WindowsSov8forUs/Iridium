package session

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
