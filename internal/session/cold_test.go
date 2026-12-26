package session

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Reopening a cold conversation must give the same record, including the
// carried tail, without restarting its holder or changing the list summary.
func TestColdRecord(t *testing.T) {
	r := newRig(t, nil)
	id, err := r.m.Create(t.Context(), api.NewSession{Cwd: r.cwd, Text: "before"}, "web")
	if err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "first reply", func(s *api.SessionState) bool {
		return s.Last != nil && s.Last.Text == "ok: before" && s.Status == api.StatusIdle
	})
	if err := r.m.Stop(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "holder stopped", func(s *api.SessionState) bool { return !s.Live })
	r.again()
	waitFor(t, "record indexed", func() bool { _, known := r.m.InTurn(id); return known })
	h, err := r.m.get(id)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() api.SessionState {
		t.Helper()
		var s api.SessionState
		if err := json.Unmarshal(r.hub.Get("session:"+id), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	page := r.messages(id) // unchanged over the restart: read as it is opened
	before := snapshot()
	if before.Tail == nil || len(before.Tail.Blocks) == 0 {
		t.Fatal("missing original tail")
	}
	now := time.Now()
	h.trimRecord(now)
	if snapshot().Tail == nil {
		t.Fatal("discarded a recently read record")
	}
	sub := r.hub.Subscribe([]string{"session:" + id})
	h.trimRecord(now.Add(31 * time.Minute))
	sub.Close()
	if snapshot().Tail == nil {
		t.Fatal("discarded a watched record")
	}
	h.trimRecord(now.Add(62 * time.Minute))
	cold := snapshot()
	if cold.Tail != nil || cold.End != before.End || !reflect.DeepEqual(cold.Session, before.Session) {
		t.Fatalf("cold state changed the summary or kept the tail: %+v", cold)
	}
	if got := r.messages(id); !reflect.DeepEqual(got, page) {
		t.Fatalf("reopened record: %+v", got)
	}
	after := snapshot()
	if !reflect.DeepEqual(after.Tail, before.Tail) || after.Live || after.Proc != before.Proc {
		t.Fatalf("reopened state: %+v", after)
	}
	if err := r.m.SetArchived(t.Context(), id, true); err != nil {
		t.Fatal(err)
	}
	r.m.reapOnce()
	if s := snapshot(); !s.Archived || s.Tail != nil {
		t.Fatalf("archived state: %+v", s)
	}
}
