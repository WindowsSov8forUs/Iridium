package executor

import (
	"testing"

	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

func TestNoShell(t *testing.T) {
	e := &Executor{o: Options{State: t.TempDir()}, holds: map[string]*holder{}}
	for _, argv := range [][]string{{"/bin/sh", "-c", "id"}, {"/n/node", "/d/bin.js", "--profile", "sdk"}} {
		if _, err := e.start("sh-1", spec{Argv: argv}); !wire.IsCode(err, wire.CodeDenied) {
			t.Errorf("%q started: %v", argv, err)
		}
	}
	if hi := e.hello(); hi.ShellOn() || !hi.NoShell || hi.AgentShell {
		t.Error("the hello does not say so")
	}
}

// Its owner turns things off at this computer (Set): command lines stop, the folders narrow; at
// once.
func TestSet(t *testing.T) {
	logs := 0
	e, err := New(Options{State: t.TempDir(), Shell: true, Logf: func(string, ...any) { logs++ }})
	if err != nil {
		t.Fatal(err)
	}
	e.Set(false, []string{"/w"})
	hi := e.hello()
	if hi.ShellOn() || len(hi.Agents) != 0 || len(hi.Roots) != 1 {
		t.Fatalf("hello after Set: shell %v, agents %v, roots %v", hi.ShellOn(), hi.Agents, hi.Roots)
	}
	if _, err := e.start("sh-1", spec{Argv: []string{"/bin/sh", "-c", "id"}}); !wire.IsCode(err, wire.CodeDenied) {
		t.Errorf("a command line started: %v", err)
	}
	n := logs
	e.Set(false, []string{"/w"}) // the same: nothing done
	if logs != n {
		t.Error("the same terms set again were taken for a change")
	}
}
