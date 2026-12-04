//go:build !windows

package remote_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// heard is what a sink heard of a terminal.
type heard struct {
	mu   sync.Mutex
	out  []byte
	end  int64 // where what it heard ends
	exit *wire.TermExit
}

func (h *heard) Out(at int64, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if at != h.end {
		h.out = append(h.out, []byte("<gap>")...)
	}
	h.out = append(h.out, data...)
	h.end = at + int64(len(data))
}

func (h *heard) Exit(e wire.TermExit) {
	h.mu.Lock()
	h.exit = &e
	h.mu.Unlock()
}

func (h *heard) text() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return string(h.out)
}

func (h *heard) ended() *wire.TermExit {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.exit
}

func (h *heard) at() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.end
}

// A terminal at a machine (docs/term.md): its program runs in a pseudo-terminal, is typed to,
// and ends with its exit code.
func TestTerminalAtAMachine(t *testing.T) {
	r := newRig(t, "go")
	if !r.machine().Has(wire.CapTerm) {
		t.Fatal("the executor does not say it has terminals")
	}
	ctx := context.Background()
	h := &heard{}
	err := r.machine().TermOpen(ctx, wire.TermOpen{Term: "t-1", Line: `test -t 0 && stty size && printf 'name? ' && read n && echo "hi $n $PAGER"; exit 4`, Cols: 90, Rows: 20, Agent: true}, h)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the prompt", func() bool { return strings.Contains(h.text(), "name? ") })
	if err := r.machine().TermIn(ctx, "t-1", []byte("kumo\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "its end", func() bool { return h.ended() != nil })
	if x := h.ended(); x.Code == nil || *x.Code != 4 {
		t.Fatalf("exit %+v", x)
	}
	if got := h.text(); !strings.Contains(got, "20 90") || !strings.Contains(got, "hi kumo cat") || strings.Contains(got, "<gap>") {
		t.Fatalf("heard %q", got)
	}
	ts, err := r.machine().TermList(ctx)
	if err != nil || len(ts) != 1 || ts[0].Term != "t-1" || ts[0].Exit == nil || ts[0].End != h.at() {
		t.Fatalf("listed %+v, %v", ts, err)
	}
}

// A terminal outlives the connection: its program runs on, and the connection made again hears
// what it wrote meanwhile from where it left.
func TestTerminalOutlivesTheConnection(t *testing.T) {
	r := newRig(t, "go")
	ctx := context.Background()
	h := &heard{}
	if err := r.machine().TermOpen(ctx, wire.TermOpen{Term: "t-2", Line: `echo one; read a; echo two; read b; echo three`, Cols: 80, Rows: 24}, h); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "one", func() bool { return strings.Contains(h.text(), "one") })
	old := r.machine()
	c, _ := old.Conn()
	r.drop()
	<-c.Done()
	r.waitOnline()
	waitFor(t, "a new connection", func() bool { n, err := r.machine().Conn(); return err == nil && n != c })
	// Not attached yet: typed to, it writes on, heard by nobody.
	if err := r.machine().TermIn(ctx, "t-2", []byte("\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "two, kept there", func() bool {
		ts, _ := r.machine().TermList(ctx)
		return len(ts) == 1 && ts[0].End > h.at()
	})
	if err := r.machine().TermAttach(ctx, "t-2", h.at(), h); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "two", func() bool { return strings.Contains(h.text(), "two") })
	if err := r.machine().TermIn(ctx, "t-2", []byte("\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "its end", func() bool { return h.ended() != nil })
	if got := h.text(); strings.Contains(got, "<gap>") || strings.Count(got, "two") != 1 || !strings.Contains(got, "three") {
		t.Fatalf("heard %q", got)
	}
}

func TestTerminalClosed(t *testing.T) {
	r := newRig(t, "go")
	ctx := context.Background()
	h := &heard{}
	if err := r.machine().TermOpen(ctx, wire.TermOpen{Term: "t-3", Line: `echo up; sleep 60`, Cols: 80, Rows: 24}, h); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "up", func() bool { return strings.Contains(h.text(), "up") })
	if err := r.machine().TermResize(ctx, "t-3", 100, 30); err != nil {
		t.Fatal(err)
	}
	if err := r.machine().TermClose(ctx, "t-3"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "its end", func() bool { return h.ended() != nil })
	if x := h.ended(); x.Signal != "HUP" {
		t.Fatalf("exit %+v", x)
	}
	if err := r.machine().TermIn(ctx, "t-9", nil); !wire.IsCode(err, wire.CodeNotFound) {
		t.Fatalf("typing into no terminal: %v", err)
	}
}

// Where its owner turned command lines off no terminal opens, and those open end.
func TestTerminalNeedsCommandLines(t *testing.T) {
	r := newRigWith(t, "go", nil, func(o *executor.Options) { o.Shell = false })
	err := r.machine().TermOpen(context.Background(), wire.TermOpen{Term: "t-4", Line: "true", Cols: 80, Rows: 24}, &heard{})
	if !wire.IsCode(err, wire.CodeDenied) {
		t.Fatalf("opened where command lines are off: %v", err)
	}
}
