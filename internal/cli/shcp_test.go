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
	t.Setenv("SHELL", "/bin/sh")
	_, work := rig(t)
	if r := ir("sh"); !strings.Contains(r.out, "[no terminals.") {
		t.Errorf("ir sh with none: %+v", r)
	}
	if r := ir("sh", "host:"+work, "--", "echo", "hi-$((40+2))", "&&", "pwd"); r.code != 0 || !strings.Contains(r.out, "hi-42") || !strings.Contains(r.out, work) {
		t.Fatalf("ir sh: %+v", r)
	}
	if r := ir("sh", "host", "exit 4"); r.code != 4 {
		t.Errorf("ir sh's exit code: %+v", r)
	}
	if r := ir("sh", "host", "--stop"); r.code != 1 || !strings.Contains(r.err, "usage: ir sh") {
		t.Errorf("ir sh with a flag and no terminal: %+v", r)
	}
	if r := ir("sh", "nowhere", "--", "true"); r.code == 0 || !strings.Contains(r.err, "no such computer: nowhere. Yours to use: host") {
		t.Errorf("ir sh at no computer: %+v", r)
	}
	// This computer is not Windows: no ir cmd, no ir ps here.
	if r := ir("cmd", "host", "--", "dir"); r.code != 1 || !strings.Contains(r.err, "host is not Windows") || !strings.Contains(r.err, "ir sh host -- <command line>") {
		t.Errorf("ir cmd at a computer not Windows: %+v", r)
	}
	if r := ir("sh", "--help"); !strings.Contains(r.out, "A Windows computer takes ir cmd or ir ps") {
		t.Errorf("ir sh --help: %+v", r)
	}
	// No command line: a shell there, left running; typed to and ended as any.
	if r := ir("sh", "host:"+work); r.code != 75 {
		t.Errorf("a shell: %+v", r)
	} else if i := strings.Index(r.out, "[still running: "); i < 0 {
		t.Errorf("a shell: %+v", r)
	} else {
		sh := r.out[i+len("[still running: "):][:6]
		if r := ir("sh", sh, "--", "pwd; echo sh-$((1+1))"); r.code != 75 || !strings.Contains(r.out, work) || !strings.Contains(r.out, "sh-2") {
			t.Errorf("typed into the shell: %+v", r)
		}
		if r := ir("sh"); !strings.Contains(r.out, sh+"\thost\trunning\t") || !strings.Contains(r.out, "(a shell)") || !strings.Contains(r.out, "[1 running, ") || !strings.Contains(r.out, "--stop` ends it]") {
			t.Errorf("ir sh lists the shell: %+v", r)
		}
		if r := ir("sh", "--mine"); !strings.Contains(r.out, sh+"\thost\trunning\t") {
			t.Errorf("ir sh --mine lists the shell: %+v", r)
		}
		if r := ir("sh", sh, "--tail", "2"); r.code != 75 || !strings.HasPrefix(r.out, "sh-2\n") {
			t.Errorf("its last lines: %+v", r)
		}
		if r := ir("sh", sh, "--tail", "0"); r.code == 0 || !strings.Contains(r.err, "--tail takes") {
			t.Errorf("--tail 0: %+v", r)
		}
		if r := ir("sh", sh, "--stop"); r.code != 1 || !strings.Contains(r.err, "SIGHUP") {
			t.Errorf("the shell stopped: %+v", r)
		}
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
	if r := ir("sh"); !strings.Contains(r.out, "\tSIGHUP\t") || !strings.Contains(r.out, "\texit 6\t") || !strings.Contains(r.out, "[none running, ") {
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
	// Several into a folder made for them; a folder, file by file.
	into := filepath.Join(work, "into")
	if r := ir("cp", src, dst, into); r.code != 0 || r.out != into+"\t6\t2 files\n" {
		t.Fatalf("ir cp, several: %+v", r)
	}
	if r := ir("cp", into, filepath.Join(work, "again")); r.code != 0 || !strings.HasSuffix(r.out, "\t2 files\n") {
		t.Fatalf("ir cp, a folder: %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "again", "b.txt")); string(b) != "one" {
		t.Errorf("ir cp, a folder, wrote %q", b)
	}
}
