//go:build !windows

package session

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
)

// A Claude session hosted via an executor launcher (fake Claude): the executor hears from here
// whether it idles between turns, so it counts it busy only in a turn (an update's restart waits
// for that alone, kumo 2026-12-03). Ended with the executor while idle, the session is idle, no
// error, and its next message starts it again, resumed; ended in a turn, that is an error as before.
func TestRemoteIdleEnd(t *testing.T) {
	t.Parallel()
	hub := &remote.Hub{Logf: t.Logf}
	r := newRig(t, func(_ *config.Config, o *Options) {
		o.Remote = hub
		o.Launcher = hub.Machine("m1").Launcher()
	})
	hub.Dir = r.m.HoldDir
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { hub.ServeLocal(w, req, "m1", "pc") }))
	t.Cleanup(srv.Close)
	there := t.TempDir()
	work, home := filepath.Join(there, "work"), filepath.Join(there, ".claude")
	os.MkdirAll(work, 0o700)
	var exe *executor.Executor
	var stop func()
	run := func() {
		var err error
		exe, err = executor.New(executor.Options{
			URL: "ws" + strings.TrimPrefix(srv.URL, "http"), State: filepath.Join(there, "executor"), Logf: t.Logf, Shell: true,
			Env:         append(os.Environ(), "CLAUDE_CONFIG_DIR="+home),
			WrittenBusy: 50 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { _ = exe.Run(ctx); close(done) }()
		// As an update's restart: its connection ends, then its processes with it.
		stop = func() { cancel(); <-done; exe.Close() }
		waitFor(t, "the executor", func() bool { _, ok := hub.Machine("m1").Hello(); return ok })
	}
	run()
	t.Cleanup(func() { stop() })

	id, err := r.m.Create(bg, api.NewSession{Agent: api.AgentClaude, Cwd: work, Text: "hello"}, "web")
	if err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the reply", func(s *api.SessionState) bool {
		return s.Live && s.Status == api.StatusIdle && s.Last != nil && s.Last.Text == "ok: hello"
	})
	waitFor(t, "idle there", func() bool { return exe.Busy() == 0 })
	if _, err := r.m.Send(bg, id, "LONGWAIT", "web"); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the turn", func(s *api.SessionState) bool { return s.Status == api.StatusRunning })
	if n := exe.Busy(); n != 1 {
		t.Fatalf("in a turn: %d busy there", n)
	}
	r.waitState(id, "its end", func(s *api.SessionState) bool { return s.Status == api.StatusIdle && s.Last != nil && s.Last.Text == "ok: LONGWAIT" })
	waitFor(t, "idle there again", func() bool { return exe.Busy() == 0 })

	// The executor restarts (into an update) with the agent idle: ended, no crash.
	stop()
	run()
	s := r.waitState(id, "ended", func(s *api.SessionState) bool { return !s.Live })
	if s.Error != "" || s.Status != api.StatusIdle {
		t.Fatalf("ended idle: status %s, error %q", s.Status, s.Error)
	}
	if _, err := r.m.Send(bg, id, "again", "web"); err != nil {
		t.Fatal(err)
	}
	s = r.waitState(id, "the next reply", func(s *api.SessionState) bool {
		return s.Live && s.Status == api.StatusIdle && s.Last != nil && s.Last.Text == "ok: again"
	})
	if s.Proc != 2 || s.Error != "" {
		t.Errorf("started again: process %d, error %q", s.Proc, s.Error)
	}
	var said []string
	for _, b := range r.messages(id) {
		said = append(said, b.Text)
	}
	if got := strings.Join(said, "|"); got != "hello|ok: hello|LONGWAIT|ok: LONGWAIT|again|ok: again" {
		t.Errorf("resumed: %s", got)
	}

	// In a turn, the same is a crash.
	waitFor(t, "idle there", func() bool { return exe.Busy() == 0 })
	if _, err := r.m.Send(bg, id, "LONGWAIT", "web"); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the turn", func(s *api.SessionState) bool { return s.Status == api.StatusRunning })
	stop()
	run()
	r.waitState(id, "ended in its turn", func(s *api.SessionState) bool { return !s.Live && s.Error != "" })
}
