package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/hold"
)

// Only the daemon's descriptors count. The holder keeps its pipe and logs open.
func TestIdleHoldDescriptors(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	ctx := context.Background()
	id, err := r.m.Create(ctx, api.NewSession{Cwd: r.cwd, Text: "before"}, "alice")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(r.cfg.StatePath(), "hold", id)
	open := func() (in, out bool) {
		entries, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, ent := range entries {
			path, err := os.Readlink("/proc/self/fd/" + ent.Name())
			if err != nil || filepath.Dir(path) != dir {
				continue
			}
			switch filepath.Base(path) {
			case hold.FileIn:
				in = true
			case hold.FileOutLog:
				out = true
			}
		}
		return
	}
	released := func() bool { in, out := open(); return !in && !out }
	r.waitState(id, "first reply", func(s *api.SessionState) bool {
		return s.Live && s.Status == api.StatusIdle && s.Last != nil && s.Last.Text == "ok: before"
	})
	waitFor(t, "both idle descriptors released", released)
	// The holder gets input independently of the daemon. Even without a new
	// daemon write, output must wake the reader and a background task keeps it.
	other := hold.NewInput(dir)
	defer other.Close()
	if err := other.WriteLine([]byte(`{"type":"user","uuid":"outside","message":{"role":"user","content":[{"type":"text","text":"build BGSTAY"}]}}`)); err != nil {
		t.Fatal(err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	s := r.waitState(id, "background task", func(s *api.SessionState) bool {
		return s.Status == api.StatusIdle && len(s.Tasks) == 1 && s.Last != nil && s.Last.Text == "ok: build BGSTAY"
	})
	waitFor(t, "background output consumed", func() bool {
		b, err := os.ReadFile(filepath.Join(dir, fileSeen))
		var mark seenMeta
		return err == nil && json.Unmarshal(b, &mark) == nil && mark.Offset == hold.OutSize(dir)
	})
	if _, out := open(); !out {
		t.Error("log closed while the background task was running")
	}
	task := s.Tasks[0].ID
	if err := r.m.StopTask(ctx, id, task); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the same agent's report", func(st *api.SessionState) bool {
		return st.Live && st.Proc == s.Proc && st.Status == api.StatusIdle && len(st.Tasks) == 0 && st.Last != nil && st.Last.Text == "report: "+task
	})
	waitFor(t, "both descriptors released after the report", released)
}
