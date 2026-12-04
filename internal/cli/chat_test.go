package cli

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/tui/vt"
)

// chatRig is a chat run against the rig's daemon on a test terminal.
type chatRig struct {
	t    *testing.T
	c    *chat
	term *vt.Term
	in   *io.PipeWriter
	done chan int
}

func startChat(t *testing.T, o chatOpts, w, h int) *chatRig {
	t.Helper()
	e := newEnv(io.Discard, io.Discard)
	e.person = true
	term := vt.New(w, h)
	pr, pw := io.Pipe()
	c := newChat(e, pr, term, w, h)
	c.resize, c.sizeOf = make(chan struct{}, 1), func() (int, int) { return term.W, term.H }
	r := &chatRig{t: t, c: c, term: term, in: pw, done: make(chan int, 1)}
	go func() { r.done <- c.run(o) }()
	r.keys("\x1b[1;1R") // the cursor's place, as a terminal reports it
	t.Cleanup(func() { pw.Close() })
	return r
}

func (r *chatRig) keys(s string) {
	r.t.Helper()
	if _, err := r.in.Write([]byte(s)); err != nil {
		r.t.Fatal(err)
	}
}

// see waits for the screen to show all of want: the screen.
func (r *chatRig) see(want ...string) string {
	r.t.Helper()
	var s string
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		s = r.term.Screen()
		ok := true
		for _, w := range want {
			if !strings.Contains(s, w) {
				ok = false
			}
		}
		if ok {
			if os.Getenv("IR_CHAT_SHOW") != "" {
				r.t.Logf("screen:\n%s\n%s", s, strings.Repeat("-", r.term.W))
			}
			return s
		}
	}
	r.t.Fatalf("the screen has not %q:\n%s", want, s)
	return s
}

// like waits for the screen to show what the pattern says: the screen. For an agent's answer in a
// channel, which begins with the number of the message it answers ("ok: #7: thanks").
func (r *chatRig) like(pattern string) string {
	r.t.Helper()
	re := regexp.MustCompile(pattern)
	var s string
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if s = r.term.Screen(); re.MatchString(s) {
			return s
		}
	}
	r.t.Fatalf("the screen has not %q:\n%s", pattern, s)
	return s
}

// The chat against the fake Claude: a channel entered, a message sent and its reply drawn as it
// comes, the palette, an ask answered by its number, a message's menu, Ctrl+C. The channels are
// made with their agent in them, which answers a channel's turn: what it was given, the channel's
// context after the words, so the terminal is a tall one that holds it all.
func TestChat(t *testing.T) {
	_, work := rig(t)
	r := ir("api", "channel.create", "data.name=demo", "_data.agent=claude", "_data.nick=helper", "_data.cwd="+work, "_data.text=hello", "--wait")
	if r.code != 0 {
		t.Fatalf("channel.create: %+v", r)
	}
	if r := ir("api", "channel.create", "data.name=notes", "_data.agent=claude", "_data.cwd="+work, "_data.text=jot this down", "--wait"); r.code != 0 {
		t.Fatalf("channel.create: %+v", r)
	}

	// No channel named: the channels to pick from, filtered as typed.
	c := startChat(t, chatOpts{}, 80, 200)
	c.see("› /", "demo", "notes")
	c.keys("de")
	c.see("› /de")
	c.keys("\r")
	// The channel's name over the input; its agent's words under its nick and what it runs.
	c.see("ok: #1: hello", "helper  Fake 1 · medium", "\n  demo\n", "›")
	// @ pops the names up over the input; Enter puts one.
	c.keys("@he")
	c.see("空闲")
	c.keys("\r")
	if s := c.see("› @helper"); strings.Contains(s, "空闲") {
		t.Errorf("the names stay up after one is put:\n%s", s)
	}
	c.keys("\x15") // Ctrl+U
	c.keys("hi there\r")
	c.like(`\n  hi there\n(.*\n)+  ok: #\d+: hi there\n`)

	// A turn of words and calls, as it is written: its work folded in a line.
	c.keys("show me FASTSTREAM\r")
	c.see("▸")

	c.keys("/")
	c.see("/stop", "/invite", "/model")
	c.keys("mo")
	s := c.see("› /mo")
	if strings.Contains(s, "/invite") {
		t.Errorf("the palette does not filter:\n%s", s)
	}
	// A command's choices are a level of their own, nothing of it typed into the input.
	c.keys("\r")
	s = c.see("‹ 模型", "› /")
	if strings.Contains(s, "/model") {
		t.Errorf("the model's level shows the command:\n%s", s)
	}
	c.keys("\x7f") // back to the top
	c.see("/stop", "/invite")
	c.keys("\x1b")
	time.Sleep(100 * time.Millisecond)
	// Esc with nothing open stops nobody.
	c.keys("\x1b")
	time.Sleep(100 * time.Millisecond)

	c.keys("please ASK\r")
	c.see("审批", "1 允许")
	c.keys("1\r")
	c.like(`ok: #\d+: please ASK`)

	// The last message selected (↑ on an empty input), its menu (Enter), closed (Esc).
	c.keys("\x1b[A")
	c.like(`▌ ok: #\d+: please ASK`)
	c.keys("\r")
	c.see("引用", "复制")
	c.keys("\x1b")
	time.Sleep(100 * time.Millisecond)
	c.keys("\x1b")
	time.Sleep(100 * time.Millisecond)

	// A right click on a message: its menu under it.
	c.keys("thanks\r")
	s = c.like(`ok: #\d+: thanks`)
	row := strings.Count(s[:strings.Index(s, "\n  thanks\n")+1], "\n") + 1
	c.keys(fmt.Sprintf("\x1b[<2;5;%dM", row))
	c.see("▌ thanks", "引用   复制   撤回   表情")
	c.keys("\x1b")

	c.keys("\x03")
	select {
	case code := <-c.done:
		if code != 0 {
			t.Errorf("exit %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Ctrl+C: still running")
	}
}

// TestChatShow prints the chat's screens (IR_CHAT_SHOW=1): what docs/chat.md shows.
func TestChatShow(t *testing.T) {
	if os.Getenv("IR_CHAT_SHOW") == "" {
		t.Skip("IR_CHAT_SHOW=1 prints the screens")
	}
	_, work := rig(t)
	for _, n := range []string{"界面重构", "release notes", "demo"} {
		if r := ir("api", "channel.create", "data.name="+n, "_data.agent=claude", "_data.cwd="+work, "_data.text=你好，看一下列表的动画", "--wait"); r.code != 0 {
			t.Fatalf("channel.create: %+v", r)
		}
	}
	c := startChat(t, chatOpts{}, 80, 24)
	c.see("› /", "界面重构")
	c.keys("界面\r")
	c.see("ok: 你好")
	c.keys("列表滚动时为什么会跳？FASTSTREAM\r")
	c.see("That is all of it.", "▸ bash")
	time.Sleep(300 * time.Millisecond)
	s := c.see("That is all of it.")
	row := strings.Count(s[:strings.Index(s, "▸ bash")], "\n") + 1
	c.keys(fmt.Sprintf("\x1b[<0;5;%dM", row))
	c.see("▾ bash")
	c.keys("/")
	c.see("/new")
	c.keys("\x1b")
	time.Sleep(100 * time.Millisecond)
	c.keys("谢谢\r")
	s = c.see("ok: 谢谢")
	row = strings.Count(s[:strings.Index(s, "\n  谢谢\n")+1], "\n") + 1
	c.keys(fmt.Sprintf("\x1b[<2;5;%dM", row))
	c.see("引用   复制   撤回")
	c.keys("\x1b")
	time.Sleep(100 * time.Millisecond)
	c.keys("再跑一次 ASK\r")
	c.see("1 允许")
}
