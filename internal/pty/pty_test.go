//go:build linux || darwin

package pty

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func readAll(t *testing.T, p *PTY) string {
	t.Helper()
	var b bytes.Buffer
	done := make(chan struct{})
	go func() { _, _ = io.Copy(&b, p); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the terminal's output never ended")
	}
	return b.String()
}

func TestRunsInATerminal(t *testing.T) {
	p, err := Start([]string{"/bin/sh", "-c", "test -t 0 && test -t 1 && stty size; exit 3"}, os.Environ(), "", 91, 17)
	if err != nil {
		t.Fatal(err)
	}
	out := readAll(t, p)
	ps, _ := p.Wait()
	p.Close()
	if !strings.Contains(out, "17 91") {
		t.Fatalf("stty size said %q, not 17 91", out)
	}
	if ps.ExitCode() != 3 {
		t.Fatalf("exit %d, not 3", ps.ExitCode())
	}
}

func TestTypedAndResized(t *testing.T) {
	p, err := Start([]string{"/bin/sh", "-c", "read a; stty size; echo got:$a"}, os.Environ(), "", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	out := readAll(t, p)
	_, _ = p.Wait()
	p.Close()
	if !strings.Contains(out, "30 100") || !strings.Contains(out, "got:hello") {
		t.Fatalf("output %q", out)
	}
}

func TestClosedHangsUp(t *testing.T) {
	p, err := Start([]string{"/bin/sh", "-c", "sleep 60"}, os.Environ(), "", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _, _ = p.Wait(); close(ended) }()
	read := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, p); close(read) }() // a read under way, as there always is
	time.Sleep(100 * time.Millisecond)
	p.Hangup()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		p.Kill()
		t.Fatal("a hangup did not end what ran in the terminal")
	}
	select {
	case <-read:
	case <-time.After(5 * time.Second):
		t.Fatal("the read did not end with the program")
	}
	p.Close()
}
