//go:build !windows

package executor

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// Busy: every live agent while its Iridium says nothing (an older one); once it says which idle
// between turns, those are not, unless written to just now; command lines always are. Ended
// with the executor, a hold's exit is from "holder".
func TestBusy(t *testing.T) {
	e, err := New(Options{State: t.TempDir(), Shell: true, WrittenBusy: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if _, err := e.start(id, spec{Argv: []string{"/bin/sh", "-c", "cat > /dev/null"}}); err != nil {
			t.Fatal(err)
		}
	}
	say := func(holds ...string) {
		b, _ := json.Marshal(wire.IdleEvent{Holds: holds})
		e.event(wire.EventIdle, b)
	}
	if n := e.Busy(); n != 2 {
		t.Fatalf("nothing said: %d busy, want 2", n)
	}
	say("a", "gone")
	if n := e.Busy(); n != 1 {
		t.Fatalf("a idle: %d busy, want 1", n)
	}
	say("a", "b")
	if n := e.Busy(); n != 0 {
		t.Fatalf("both idle: %d busy, want 0", n)
	}
	// A message given b reaches it before the word that it is at work.
	if _, err := e.holder("b").write(1, "hi"); err != nil {
		t.Fatal(err)
	}
	if n := e.Busy(); n != 1 {
		t.Fatalf("b written to: %d busy, want 1", n)
	}
	time.Sleep(150 * time.Millisecond)
	if n := e.Busy(); n != 0 {
		t.Fatalf("b written to a while ago: %d busy, want 0", n)
	}
	e.mu.Lock()
	e.runs["r"] = &running{}
	e.mu.Unlock()
	if n := e.Busy(); n != 1 {
		t.Fatalf("a command line: %d busy, want 1", n)
	}
	e.mu.Lock()
	delete(e.runs, "r")
	e.terms["cmd"] = &terminal{open: wire.TermOpen{Term: "cmd", Line: "sleep 10"}}
	e.terms["done"] = &terminal{open: wire.TermOpen{Term: "done", Line: "echo ok"}, exit: &wire.TermExit{Term: "done"}}
	e.terms["shell"] = &terminal{open: wire.TermOpen{Term: "shell"}}
	e.mu.Unlock()
	if n := e.Busy(); n != 1 {
		t.Fatalf("an active command terminal: %d busy, want 1", n)
	}
	e.mu.Lock()
	delete(e.terms, "cmd")
	delete(e.terms, "done")
	delete(e.terms, "shell")
	e.mu.Unlock()
	say()
	if n := e.Busy(); n != 2 {
		t.Fatalf("none idle: %d busy, want 2", n)
	}

	e.Close()
	for _, id := range []string{"a", "b"} {
		if x, err := readExit(e.holder(id).dir); err != nil || x.From != "holder" {
			t.Errorf("%s ended with the executor: %+v %v", id, x, err)
		}
	}
	if n := e.Busy(); n != 0 {
		t.Fatalf("all ended: %d busy", n)
	}
}
