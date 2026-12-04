//go:build linux || darwin

package term

import (
	"context"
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
	env := Env(os.Environ(), true)
	if err := Local(tm, Argv(env, line), env, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tm.Stop)
	return tm
}

func read(tm *Terminal, reader string) (string, bool, Exit) {
	l, d, running, x := tm.Screen(reader, 0)
	return Text(l, d, 0, ""), running, x
}

func TestCommandRunsToItsEnd(t *testing.T) {
	quick(t)
	tm := open(t, NewRegistry(), `printf 'a\nb\n'; test -t 1 && echo tty; echo "$PAGER $TERM"; exit 7`)
	tm.Settle(context.Background(), 0)
	text, running, x := read(tm, "a")
	if running || x.Code == nil || *x.Code != 7 {
		t.Fatalf("running %v, exit %+v", running, x)
	}
	if text != "a\nb\ntty\ncat xterm-256color" {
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
	if ok, err := tm.Type("a", []byte("kumo\r")); !ok || err != nil {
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
	if ok, _ := tm.Type("agent", []byte("x\r")); ok {
		t.Fatal("typed without having read")
	}
	read(tm, "agent")
	// A person types in between.
	if err := tm.Typed([]byte("person\r")); err != nil {
		t.Fatal(err)
	}
	if ok, _ := tm.Type("agent", []byte("y\r")); ok {
		t.Fatal("typed over what a person typed, unread")
	}
	tm.Settle(context.Background(), 0)
	if text, _, _ := read(tm, "agent"); !strings.HasSuffix(text, "2?") {
		t.Fatalf("read %q", text)
	}
	// Another agent's typing makes it stale too.
	read(tm, "other")
	if ok, _ := tm.Type("agent", []byte("mine\r")); !ok {
		t.Fatal("typing after reading was refused")
	}
	if ok, _ := tm.Type("other", []byte("theirs\r")); ok {
		t.Fatal("typed after another agent typed, unread")
	}
	tm.Settle(context.Background(), 0)
	if text, running, _ := read(tm, "agent"); running || !strings.HasSuffix(text, "person-mine") {
		t.Fatalf("running %v, read %q", running, text)
	}
	if _, err := tm.Type("agent", []byte("z")); err != ErrEnded {
		t.Fatalf("typing into an ended terminal: %v", err)
	}
}

func TestSilentCommandIsLeftRunning(t *testing.T) {
	quick(t)
	tm := open(t, NewRegistry(), `echo started; sleep 30`)
	start := time.Now()
	tm.Settle(context.Background(), 0)
	d := time.Since(start)
	if d < 500*time.Millisecond || d > 3*time.Second {
		t.Fatalf("a silent command was waited for %v", d)
	}
	text, running, _ := read(tm, "a")
	if !running || text != "started" {
		t.Fatalf("running %v, read %q", running, text)
	}
	tm.Stop()
	if !tm.WaitEnd(context.Background(), 5*time.Second) {
		t.Fatal("stopped, it still runs")
	}
	if _, running, x := read(tm, "a"); running || x.Signal != "HUP" {
		t.Fatalf("after stop: running %v, exit %+v", running, x)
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
	tm.Settle(context.Background(), 0)
	text, _, _ := read(tm, "a")
	if !strings.Contains(text, "033   [   1   ;   3   R") {
		t.Fatalf("read %q", text)
	}
}

func TestRegistry(t *testing.T) {
	r := NewRegistry()
	id := r.NewID()
	if !IsID(id) || IsID("t-xyz1") || IsID("host") {
		t.Fatalf("id %q", id)
	}
	tm := r.Add(Info{ID: id}, 80, 24)
	if r.Get(strings.ToUpper(id)) != nil && r.Get(id) != tm {
		t.Fatal("not found by its ID")
	}
	tm.End(Exit{})
	tm.mu.Lock()
	tm.endAt = time.Now().Add(-Keep - time.Second)
	tm.mu.Unlock()
	if r.Get(id) != nil || len(r.List()) != 0 {
		t.Fatal("an ended terminal was kept past its time")
	}
}

func TestTextLeavesOut(t *testing.T) {
	var lines []string
	for i := range 40 {
		lines = append(lines, string(rune('a'+i%26)))
	}
	got := Text(append([]string{"x", "", "", "y"}, lines...), 3, 8, "ir sh t-1 --full")
	want := "[3 earlier lines are not shown]\nx\n\n[35 lines left out: ir sh t-1 --full]\ni\nj\nk\nl\nm\nn"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestKeys(t *testing.T) {
	for name, want := range map[string]string{"ctrl-c": "\x03", "Enter": "\r", "ctrl-[": "\x1b", "up": "\x1b[A"} {
		if got, ok := Key(name); !ok || got != want {
			t.Fatalf("%s types %q", name, got)
		}
	}
	if _, ok := Key("hyper-x"); ok {
		t.Fatal("no such key")
	}
}
