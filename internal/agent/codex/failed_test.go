package codex

import (
	"encoding/json"
	"testing"

	"github.com/kumoSleeping/iridium/internal/agent"
)

// A Codex turn completed failed is told so, before its end.
func TestTurnFailed(t *testing.T) {
	d := New(Options{Logf: t.Logf})
	d.mu.Lock()
	d.move(agent.Running, "")
	d.completed(json.RawMessage(`{"id":"t1","status":"failed","error":{"message":"unexpected status 401 Unauthorized","codexErrorInfo":"unauthorized"}}`))
	evs := d.take()
	d.mu.Unlock()
	f, e := -1, -1
	for i, ev := range evs {
		switch v := ev.(type) {
		case agent.TurnFailed:
			if v.Why != "unexpected status 401 Unauthorized" {
				t.Errorf("why %q", v.Why)
			}
			f = i
		case agent.TurnEnd:
			e = i
		}
	}
	if f < 0 || e < 0 || f > e {
		t.Errorf("failed at %d, end at %d: %#v", f, e, evs)
	}
}
