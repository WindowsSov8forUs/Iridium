package term

import (
	"testing"
	"testing/synctest"
)

// Final output is readable after the agent's tab goes away. Expiry must
// notify a passive subscriber even when nobody asks for the list again.
func TestFinalScreenExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		updates := make(chan struct{}, 2)
		r := NewRegistry()
		tm := r.Add(Info{ID: "t-1000", Session: "agent", Changed: func() { updates <- struct{}{} }}, 80, 24)
		tm.Pin(true)
		tm.Feed(0, []byte("last line"), false)
		tm.End(Exit{})
		<-updates
		if r.Get(tm.ID) != tm || tm.Pinned() || tm.Pin(true) {
			t.Fatal("final screen must be retained without a tab")
		}
		if lines, _, running, _ := tm.Screen("agent", 0); running || len(lines) == 0 || lines[0] != "last line" {
			t.Fatalf("last screen %q, running %v", lines, running)
		}
		<-updates
		if r.Get(tm.ID) != nil {
			t.Fatal("terminal still registered after expiry")
		}
	})
}
