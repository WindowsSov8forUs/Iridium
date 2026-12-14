package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// An update should not buy an idle holder another hour. Its conversation can
// still be resumed after the first reap by the new daemon.
func TestIdleReapAcrossRestart(t *testing.T) {
	r := newRig(t, nil)
	id, err := r.m.Create(t.Context(), api.NewSession{Cwd: r.cwd, Text: "before"}, "web")
	if err != nil {
		t.Fatal(err)
	}
	before := r.waitState(id, "idle holder", func(s *api.SessionState) bool {
		return s.Live && s.Status == api.StatusIdle && s.Last != nil && s.Last.Text == "ok: before"
	})
	r.m.Close()
	path := filepath.Join(r.m.holdRoot(), id, fileSeen)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var mark seenMeta
	if err := json.Unmarshal(b, &mark); err != nil {
		t.Fatal(err)
	}
	if mark.LastActive == 0 || mark.Offset == 0 {
		t.Fatalf("incomplete checkpoint: %+v", mark)
	}
	mark.LastActive = time.Now().Add(-2 * time.Hour).UnixMilli()
	if err := writeJSON(path, mark); err != nil {
		t.Fatal(err)
	}
	caught := make(chan struct{}, 1)
	r.start(r.options(), func(n Notice) {
		if n.Session == id && n.Kind == NoticeCaught {
			select {
			case caught <- struct{}{}:
			default:
			}
		}
	})
	select {
	case <-caught:
	case <-time.After(10 * time.Second):
		t.Fatal("holder did not catch up")
	}
	r.m.reapOnce()
	r.waitState(id, "idle process reaped", func(s *api.SessionState) bool { return !s.Live })
	if _, err := r.m.Send(t.Context(), id, "after", "web"); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "reply after reap", func(s *api.SessionState) bool {
		return s.Live && s.Proc > before.Proc && s.Last != nil && s.Last.Text == "ok: after"
	})
}

// An adopted holder whose launch-time tool contract (procMeta.Tools) is outdated is stopped once
// idle past givenFor even when IdleReap is disabled, so the next message resumes with new tools.
func TestStaleToolsReapOnIdle(t *testing.T) {
	r := newRig(t, nil)
	id, err := r.m.Create(t.Context(), api.NewSession{Cwd: r.cwd, Text: "before"}, "web")
	if err != nil {
		t.Fatal(err)
	}
	before := r.waitState(id, "idle holder", func(s *api.SessionState) bool {
		return s.Live && s.Status == api.StatusIdle && s.Last != nil && s.Last.Text == "ok: before"
	})
	r.m.Close()
	// Simulate an older binary's proc.json with an outdated Tools fingerprint and idle > givenFor.
	procPath := filepath.Join(r.m.holdRoot(), id, fileProc)
	b, err := os.ReadFile(procPath)
	if err != nil {
		t.Fatal(err)
	}
	var pm procMeta
	if err := json.Unmarshal(b, &pm); err != nil {
		t.Fatal(err)
	}
	pm.Tools = "outdated-tools"
	if err := writeJSON(procPath, pm); err != nil {
		t.Fatal(err)
	}
	seenPath := filepath.Join(r.m.holdRoot(), id, fileSeen)
	sb, err := os.ReadFile(seenPath)
	if err != nil {
		t.Fatal(err)
	}
	var mark seenMeta
	if err := json.Unmarshal(sb, &mark); err != nil {
		t.Fatal(err)
	}
	mark.LastActive = time.Now().Add(-2 * givenFor).UnixMilli()
	if err := writeJSON(seenPath, mark); err != nil {
		t.Fatal(err)
	}
	caught := make(chan struct{}, 1)
	opts := r.options()
	opts.Config.IdleReap = 0 // disable normal idle reap to prove stale tools alone triggers stop
	r.start(opts, func(n Notice) {
		if n.Session == id && n.Kind == NoticeCaught {
			select {
			case caught <- struct{}{}:
			default:
			}
		}
	})
	select {
	case <-caught:
	case <-time.After(10 * time.Second):
		t.Fatal("holder did not catch up")
	}
	r.m.reapOnce()
	r.waitState(id, "stale-tools process stopped", func(s *api.SessionState) bool { return !s.Live })
	if _, err := r.m.Send(t.Context(), id, "after", "web"); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "resumed with new tools", func(s *api.SessionState) bool {
		return s.Live && s.Proc > before.Proc && s.Last != nil && s.Last.Text == "ok: after"
	})
}
