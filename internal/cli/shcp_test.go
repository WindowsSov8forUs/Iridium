package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/term"
)

// ir sh and ir cp at the host: ir api's shell and files/copy, short; their usage when misused.
func TestShCp(t *testing.T) {
	qa, qs := term.QuietAsking, term.QuietSilent
	term.QuietAsking, term.QuietSilent = 200*time.Millisecond, time.Second
	t.Cleanup(func() { term.QuietAsking, term.QuietSilent = qa, qs })
	_, work := rig(t)
	if r := ir("sh", "host:"+work, "--", "echo", "hi-$((40+2))", "&&", "pwd"); r.code != 0 || !strings.Contains(r.out, "hi-42") || !strings.Contains(r.out, work) {
		t.Fatalf("ir sh: %+v", r)
	}
	if r := ir("sh", "host", "exit 4"); r.code != 4 {
		t.Errorf("ir sh's exit code: %+v", r)
	}
	if r := ir("sh", "host"); r.code != 1 || !strings.Contains(r.err, "usage: ir sh") {
		t.Errorf("ir sh with no command: %+v", r)
	}
	// A command line that waits to be typed to is left running in its terminal, by its ID: read,
	// typed to having read it, ended.
	r := ir("sh", "--wait", "20", "host", "--", `printf 'go on? '; read a; echo "got $a"; exit 6`)
	id := ""
	if i := strings.Index(r.out, "[still running: "); i >= 0 {
		id = r.out[i+len("[still running: "):][:6]
	}
	if r.code != 75 || !strings.HasPrefix(r.out, "go on?\n") || id == "" {
		t.Fatalf("left at its prompt: %+v", r)
	}
	if r := ir("sh"); !strings.Contains(r.out, id+"\t") || !strings.Contains(r.out, "running") {
		t.Errorf("ir sh lists: %+v", r)
	}
	if r := ir("sh", id, "--", "yes"); r.code != 6 || !strings.Contains(r.out, "go on? yes\ngot yes") {
		t.Errorf("typed to: %+v", r)
	}
	if r := ir("sh", id, "--", "more"); r.code != 77 || !strings.Contains(r.err, "ended") {
		t.Errorf("typed to an ended one: %+v", r)
	}
	if r := ir("sh", "host", "--", "echo up; sleep 60"); r.code != 75 {
		t.Errorf("a silent one: %+v", r)
	} else if i := strings.Index(r.out, "[still running: "); i < 0 {
		t.Errorf("a silent one: %+v", r)
	} else if r := ir("sh", r.out[i+len("[still running: "):][:6], "--stop"); r.code != 1 || !strings.Contains(r.err, "SIGHUP") {
		t.Errorf("stopped: %+v", r)
	}
	if r := ir("sh"); !strings.Contains(r.out, "\tSIGHUP\t") || !strings.Contains(r.out, "\texit 6\t") {
		t.Errorf("ir sh lists the ended: %+v", r)
	}
	src, dst := filepath.Join(work, "a.txt"), filepath.Join(work, "b.txt")
	if err := os.WriteFile(src, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := ir("cp", src, dst); r.code != 0 {
		t.Fatalf("ir cp: %+v", r)
	}
	if b, _ := os.ReadFile(dst); string(b) != "one" {
		t.Errorf("ir cp wrote %q", b)
	}
	if r := ir("cp", src); r.code != 1 || !strings.Contains(r.err, "usage: ir cp") {
		t.Errorf("ir cp with one path: %+v", r)
	}
}
