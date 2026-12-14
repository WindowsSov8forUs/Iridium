//go:build linux || darwin

package term

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func quick(t *testing.T) {
	t.Helper()
	qa, qs, tot, lg := QuietAsking, QuietSilent, Total, linger
	QuietAsking, QuietSilent, Total, linger = 150*time.Millisecond, 600*time.Millisecond, 10*time.Second, 200*time.Millisecond
	t.Cleanup(func() { QuietAsking, QuietSilent, Total, linger = qa, qs, tot, lg })
}

func open(t *testing.T, r *Registry, line string) *Terminal {
	t.Helper()
	tm := r.Add(Info{ID: r.NewID(), Line: line}, AgentCols, AgentRows)
	env := Env(append(os.Environ(), EnvTerm+"=t-0000"), tm.ID, true)
	if err := Local(tm, Argv(env, line), env, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		tm.Stop()
		// The reader must finish before quick restores the shared linger duration.
		if !tm.WaitEnd(context.Background(), 10*time.Second) {
			t.Error("test terminal did not exit")
		}
	})
	return tm
}

func read(tm *Terminal, reader string) (string, bool, Exit) {
	l, d, running, x := tm.Screen(reader, 0)
	return Text(l, d, 0, ""), running, x
}

func TestCommandRunsToItsEnd(t *testing.T) {
	quick(t)
	tm := open(t, NewRegistry(), `printf 'a\nb\n'; test -t 1 && echo tty; echo "$PAGER $TERM $IRIDIUM_TERM"; exit 7`)
	tm.Settle(context.Background(), 0)
	text, running, x := read(tm, "a")
	if running || x.Code == nil || *x.Code != 7 {
		t.Fatalf("running %v, exit %+v", running, x)
	}
	if text != "a\nb\ntty\ncat xterm-256color "+tm.ID {
		t.Fatalf("read %q", text)
	}
}

func TestPromptIsReadAndAnswered(t *testing.T) {
	quick(t)
	tm := open(t, NewRegistry(), `printf 'name? '; read n; echo "hello $n"`)
	start := time.Now()
	tm.Settle(context.Background(), 0)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("a prompt was waited at for %v", d)
	}
	text, running, _ := read(tm, "a")
	if !running || text != "name?" {
		t.Fatalf("running %v, read %q", running, text)
	}
	if ok, err := tm.Type("a", "a", []byte("kumo\r")); !ok || err != nil {
		t.Fatalf("typing after reading: %v %v", ok, err)
	}
	tm.Settle(context.Background(), 0)
	text, running, x := read(tm, "a")
	if running || x.Code == nil || *x.Code != 0 || text != "name? kumo\nhello kumo" {
		t.Fatalf("running %v, exit %+v, read %q", running, x, text)
	}
}

// One that types must have read the screen as it is: not after a person typed, nor after the
// program wrote more, nor without having read at all.
func TestTypingNeedsTheScreenRead(t *testing.T) {
	quick(t)
	tm := open(t, NewRegistry(), `printf '1? '; read a; printf '2? '; read b; echo "$a-$b"`)
	tm.Settle(context.Background(), 0)
	if ok, _ := tm.Type("agent", "agent", []byte("x\r")); ok {
		t.Fatal("typed without having read")
	}
	read(tm, "agent")
	// A person types in between.
	if err := tm.Typed([]byte("person\r"), "person"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := tm.Type("agent", "agent", []byte("y\r")); ok {
		t.Fatal("typed over what a person typed, unread")
	}
	tm.Settle(context.Background(), 0)
	if text, _, _ := read(tm, "agent"); !strings.HasSuffix(text, "2?") {
		t.Fatalf("read %q", text)
	}
	// Another agent's typing makes it stale too.
	read(tm, "other")
	if ok, _ := tm.Type("agent", "agent", []byte("mine\r")); !ok {
		t.Fatal("typing after reading was refused")
	}
	if ok, _ := tm.Type("other", "other", []byte("theirs\r")); ok {
		t.Fatal("typed after another agent typed, unread")
	}
	tm.Settle(context.Background(), 0)
	if text, running, _ := read(tm, "agent"); running || !strings.HasSuffix(text, "person-mine") {
		t.Fatalf("running %v, read %q", running, text)
	}
	if _, err := tm.Type("agent", "agent", []byte("z")); err != ErrEnded {
		t.Fatalf("typing into an ended terminal: %v", err)
	}
}

func TestPageReadsBytes(t *testing.T) {
	quick(t)
	tm := open(t, NewRegistry(), `printf '\033[31mred\033[0m\n'`)
	tm.Settle(context.Background(), 0)
	p, next, cut, _ := tm.Read(0)
	if cut || !strings.Contains(string(p), "\x1b[31mred") || next != int64(len(p)) {
		t.Fatalf("bytes %q next %d cut %v", p, next, cut)
	}
	p, _, cut, _ = tm.Read(next)
	if len(p) != 0 || cut {
		t.Fatalf("read past the end: %q %v", p, cut)
	}
}

func TestFedTwiceTakenOnce(t *testing.T) {
	tm := newTerminal(Info{ID: "t-0000", Started: time.Now()}, 20, 5)
	tm.Feed(0, []byte("abc"), false)
	tm.Feed(1, []byte("bcde"), true)
	tm.Feed(0, []byte("ab"), true)
	tm.Feed(9, []byte("xy"), true) // a gap: what is kept starts again
	l, _, _, _ := tm.Screen("", 0)
	if strings.Join(l, "|") != "abcdexy" {
		t.Fatalf("read %q", l)
	}
	if p, next, cut, _ := tm.Read(0); string(p) != "xy" || next != 11 || !cut {
		t.Fatalf("bytes %q next %d cut %v", p, next, cut)
	}
}

func TestProgramIsAnswered(t *testing.T) {
	quick(t)
	// The shell asks where the cursor is and reads the terminal's answer, as a program would.
	tm := open(t, NewRegistry(), `stty raw -echo; printf 'ab\033[6n'; dd bs=1 count=6 2>/dev/null | od -c | head -1; stty sane`)
	// Till it ends: quiet a moment after the ask is not answered yet where od starts slowly (CI).
	tm.WaitEnd(context.Background(), 10*time.Second)
	text, _, _ := read(tm, "a")
	if !strings.Contains(text, "033   [   1   ;   3   R") {
		t.Fatalf("read %q", text)
	}
}

// An ended command's whole output, up to a size: past it, its start and end, and how many lines
// are left out and how to read them.
func TestTextBytes(t *testing.T) {
	var lines []string
	for i := range 100 {
		lines = append(lines, fmt.Sprintf("line %03d", i)) // 9 bytes with its newline
	}
	if got := TextBytes(lines, 0, 1000, "ir sh t-1 --full"); got != strings.Join(lines, "\n") {
		t.Fatalf("under the size: all of it: %q", got)
	}
	got := TextBytes(lines, 0, 90, "ir sh t-1 --full")
	want := "line 000\nline 001\n[90 lines left out, past 90 bytes: `ir sh t-1 --full` shows them]\nline 092\nline 093\nline 094\nline 095\nline 096\nline 097\nline 098\nline 099"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

// Who pressed Enter, as a CLI run in the terminal is counted to them: the last Enter at or before
// a time, by hand or by an agent; typing with no Enter is no one's.
func TestWhoTyped(t *testing.T) {
	quick(t)
	tm := open(t, NewRegistry(), "cat")
	if _, ok := tm.WhoTyped(time.Now()); ok {
		t.Fatal("no one has typed")
	}
	before := time.Now()
	if err := tm.Typed([]byte("abc"), "kumo"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tm.WhoTyped(time.Now()); ok {
		t.Fatal("typing with no Enter gave a line to no one")
	}
	_ = tm.Typed([]byte("\r"), "kumo")
	mid := time.Now()
	time.Sleep(10 * time.Millisecond)
	read(tm, "agent")
	if ok, err := tm.Type("agent", "neon", []byte("hi\r")); !ok || err != nil {
		t.Fatalf("typed %v %v", ok, err)
	}
	if w, ok := tm.WhoTyped(time.Now()); !ok || w.Who != "neon" || !w.Agent {
		t.Fatalf("now: %+v %v", w, ok)
	}
	if w, ok := tm.WhoTyped(mid.Add(-typedSlack)); !ok || w.Who != "kumo" || w.Agent {
		t.Fatalf("a line written down a moment after its Enter: %+v %v", w, ok)
	}
	if _, ok := tm.WhoTyped(before.Add(-time.Hour)); ok {
		t.Fatal("before any Enter")
	}
	if tm.Pid() == 0 {
		t.Fatal("a local terminal has its program's process")
	}
}
