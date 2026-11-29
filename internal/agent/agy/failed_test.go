package agy

import (
	"testing"

	"github.com/kumoSleeping/iridium/internal/agent"
)

// The turn's prompt answered with an error (an API's): the turn ends, told failed before it.
func TestTurnFailed(t *testing.T) {
	r := newRig(t)
	r.open("auto")
	r.take()
	send(t, r.d, "in-1", "hi")
	r.next("session/prompt")
	r.feed(
		upd(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Let me"}}`),
		`{"jsonrpc":"2.0","error":{"code":-32603,"message":"RESOURCE_EXHAUSTED: quota"},"id":"in-1"}`,
	)
	evs := r.take()
	f, e := -1, -1
	for i, ev := range evs {
		switch v := ev.(type) {
		case agent.TurnFailed:
			if v.Why != "RESOURCE_EXHAUSTED: quota" {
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
