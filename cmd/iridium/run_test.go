package main

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kumoSleeping/iridium/internal/desktop"
)

// A service of before: its --join, --name, --roots, --no-shell are put in the settings once, an
// entry each, joined (one shown in the window, not joined, too); started again, each is left as
// the settings have it then (renamed, left); written into a service again, only --no-server is.
func TestLegacyJoinsImported(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "app.json")
	t.Setenv("IR_APP_CONFIG", cfg)
	// b.example in the window's list, not joined.
	if err := os.WriteFile(cfg, []byte(`{"servers":[{"url":"https://b.example","off":true,"loggedIn":true}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	parse := func(in string) *runFlags {
		t.Helper()
		var f runFlags
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		f.register(fs)
		if err := fs.Parse(splitWords(in)); err != nil {
			t.Fatal(err)
		}
		return &f
	}
	f := parse("--no-server --join https://a --join b.example --name nas --roots /x --no-shell --agents codex")
	if got := f.serveArgs(); !slices.Equal(got, []string{"--no-server"}) {
		t.Fatalf("serveArgs = %q", got)
	}
	if joins, err := f.importLegacy(); !joins || err != nil {
		t.Fatalf("import: %v %v", joins, err)
	}
	all, _ := desktop.JoinStates()
	if len(all) != 2 || all[0].URL != "https://b.example" || all[1].URL != "https://a" {
		t.Fatalf("imported: %+v", all)
	}
	for _, s := range all {
		if s.Name != "nas" || s.Shell || !slices.Equal(s.Roots, []string{"/x"}) {
			t.Fatalf("imported terms: %+v", s)
		}
	}
	// Changed since (iridium computer join --name), started again with the same line: as changed.
	if err := desktop.Join(desktop.Terms{Addrs: []string{"https://a"}, Name: "box"}); err != nil {
		t.Fatal(err)
	}
	if joins, err := parse("--no-server --join https://a --name nas").importLegacy(); !joins || err != nil {
		t.Fatalf("again: %v %v", joins, err)
	}
	if st, _, _ := desktop.JoinStatus("https://a"); st.Name != "box" || !st.Shell {
		t.Fatalf("imported twice: %+v", st)
	}
	// Left since: left still.
	if err := desktop.Leave("https://b.example"); err != nil {
		t.Fatal(err)
	}
	if _, err := parse("--no-server --join https://b.example").importLegacy(); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := desktop.JoinStatus("https://b.example"); ok {
		t.Fatal("left, joined again by the service's line")
	}
	if joins, _ := parse("").importLegacy(); joins {
		t.Fatal("no --join: joins")
	}
}

func splitWords(s string) []string {
	var out []string
	for _, w := range slices.Collect(func(yield func(string) bool) {
		start := -1
		for i, r := range s + " " {
			if r == ' ' {
				if start >= 0 && !yield(s[start:i]) {
					return
				}
				start = -1
			} else if start < 0 {
				start = i
			}
		}
	}) {
		out = append(out, w)
	}
	return out
}

// -h is a runtime command's help, never one of its arguments (kumo #76): ir stop -h stops nothing.
func TestRuntimeHelp(t *testing.T) {
	for _, c := range []string{"app", "start", "stop", "server", "computer", "status", "serve"} {
		if code, ok := runtimeCmd([]string{c, "-h"}); !ok || code != 0 {
			t.Errorf("ir %s -h: %d %v", c, code, ok)
		}
	}
}
