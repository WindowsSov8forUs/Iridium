package pi

import (
	"testing"

	"github.com/kumoSleeping/iridium/internal/agent"
)

// A model call that failed (pi's stopReason error) is told at the turn's end, before it; one
// retried after it that answers is not.
func TestTurnFailed(t *testing.T) {
	run := func(lines ...string) []agent.Event {
		d := New(Options{Logf: t.Logf})
		d.mu.Lock()
		defer d.mu.Unlock()
		d.move(agent.Running, "")
		for _, l := range lines {
			d.feed([]byte(l), false)
		}
		return d.take()
	}
	failed := `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"429: rate limit"}}`
	answered := `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"ok"}],"stopReason":"stop"}}`
	settled := `{"type":"agent_settled"}`
	evs := run(failed, settled)
	f, e := -1, -1
	for i, ev := range evs {
		switch v := ev.(type) {
		case agent.TurnFailed:
			if v.Why != "429: rate limit" {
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
	for _, ev := range run(failed, answered, settled) {
		if _, ok := ev.(agent.TurnFailed); ok {
			t.Errorf("a retry answered, still told failed")
		}
	}
}
