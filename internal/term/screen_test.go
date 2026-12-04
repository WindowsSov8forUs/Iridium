package term

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func text(s *Screen) string {
	l, _ := s.Lines()
	return strings.Join(l, "\n")
}

func feed(cols, rows int, in string) *Screen {
	s := NewScreen(cols, rows)
	_, _ = s.Write([]byte(in))
	return s
}

func TestScreenReads(t *testing.T) {
	for _, c := range []struct {
		name, in, want string
		cols, rows     int
	}{
		{"plain lines", "one\r\ntwo\r\n", "one\ntwo", 20, 5},
		{"colours dropped", "\x1b[1;31mred\x1b[0m plain\r\n", "red plain", 20, 5},
		{"a line drawn over", "loading 10%\rloading 99%\rdone       \r\n", "done", 30, 5},
		{"a folded line is one line", "abcdefghijklmnopqrstuvwxyz\r\nnext", "abcdefghijklmnopqrstuvwxyz\nnext", 10, 5},
		{"what scrolled off is kept", "1\r\n2\r\n3\r\n4\r\n5\r\n6", "1\n2\n3\n4\n5\n6", 10, 3},
		{"erased to the line's end", "hello world\x1b[6D\x1b[K\r\n", "hello", 20, 5},
		{"the cursor placed", "\x1b[3;5Hx\x1b[1;1Hy", "y\n\n    x", 20, 5},
		{"the screen cleared", "old\r\nolder\x1b[2J\x1b[Hnew", "new", 20, 5},
		{"wide characters", "你好，世界\r\nok", "你好，世界\nok", 20, 5},
		{"a wide character that does not fit goes to the next row", "abc你好", "abc你好", 4, 5},
		{"a joining mark", "éa", "éa", 10, 2},
		{"a title is not text", "\x1b]0;my title\x07shown\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\", "shownlink", 30, 3},
		{"backspace and tab", "ab\bc\tx", "ac      x", 20, 3},
		{"characters deleted and put in", "abcdef\x1b[1;2H\x1b[2P\x1b[1;1H\x1b[2@", "  adef", 20, 3},
		{"lines put in and taken out", "a\r\nb\r\nc\x1b[1;1H\x1b[L\x1b[3;1H\x1b[M", "\na\nc", 10, 5},
		{"only rows that scroll scroll", "\x1b[2;3rtop\r\n1\r\n2\r\n3\r\n4", "top\n3\n4", 10, 4},
		{"the last column waits", "abcde\r\nx", "abcde\nx", 5, 3},
		{"a character repeated", "-\x1b[4b", "-----", 10, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := text(feed(c.cols, c.rows, c.in)); got != c.want {
				t.Fatalf("read %q, want %q", got, c.want)
			}
		})
	}
}

func TestScreenCharacterAcrossWrites(t *testing.T) {
	s := NewScreen(10, 2)
	b := []byte("好的")
	for i := range b {
		_, _ = s.Write(b[i : i+1])
	}
	if got := text(s); got != "好的" {
		t.Fatalf("read %q", got)
	}
}

func TestScreenOtherScreen(t *testing.T) {
	s := feed(20, 4, "before\r\n$ vi\r\n\x1b[?1049h\x1b[2J\x1b[Hfile text\x1b[4;1H-- INSERT --")
	if got := text(s); got != "file text\n\n\n-- INSERT --" {
		t.Fatalf("a full-screen program's screen read %q", got)
	}
	if !s.Asking() {
		t.Fatal("a full-screen program is one that waits for typing")
	}
	_, _ = s.Write([]byte("\x1b[?1049l$ "))
	if got := text(s); got != "before\n$ vi\n$" {
		t.Fatalf("after it left, read %q", got)
	}
}

func TestScreenAsking(t *testing.T) {
	if feed(20, 4, "building\r\n").Asking() {
		t.Fatal("a cursor at a line's start is no prompt")
	}
	if !feed(20, 4, "Password: ").Asking() {
		t.Fatal("a cursor after text is a prompt")
	}
}

func TestScreenAnswers(t *testing.T) {
	s := NewScreen(20, 5)
	var got []string
	s.Reply = func(b []byte) { got = append(got, string(b)) }
	_, _ = s.Write([]byte("ab\r\ncd\x1b[6n\x1b[c\x1b[>c\x1b[5n"))
	want := []string{"\x1b[2;3R", "\x1b[?1;2c", "\x1b[>0;276;0c", "\x1b[0n"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("answered %q, want %q", got, want)
	}
}

func TestScreenResized(t *testing.T) {
	s := feed(10, 3, "1\r\n2\r\n3")
	s.Resize(20, 2)
	_, _ = s.Write([]byte("\r\n4"))
	if got := text(s); got != "1\n2\n3\n4" {
		t.Fatalf("read %q", got)
	}
	if c, r := s.Size(); c != 20 || r != 2 {
		t.Fatalf("size %d by %d", c, r)
	}
}

func TestScreenPastIsBounded(t *testing.T) {
	s := NewScreen(10, 2)
	for range histMax + 50 {
		_, _ = s.Write([]byte("x\r\n"))
	}
	l, dropped := s.Lines()
	if dropped != 49 || len(l) != histMax+1 {
		t.Fatalf("%d lines, %d dropped", len(l), dropped)
	}
}

func FuzzScreen(f *testing.F) {
	f.Add([]byte("\x1b[2;3r\x1b[?1049h你\x1b[5@\x1b[3P\x1b[2L\x1b[M\x1b[10b\x1bM\x1b[S\x1b[T"), 7, 3)
	f.Fuzz(func(t *testing.T, in []byte, cols, rows int) {
		s := NewScreen(cols%300, rows%100)
		_, _ = s.Write(in)
		s.Resize((cols/3)%200, (rows/3)%60)
		_, _ = s.Write(in)
		s.Lines()
	})
}

// What real programs wrote to a terminal of 80 by 24 (testdata/screens/*.raw: ls, git, vi, less,
// man, nano, bash, python, wide characters…), read as xterm.js reads it (*.want, made with
// @xterm/headless 6.0.0: its lines, then the cursor and which screen): the page draws with
// xterm.js, and an agent must be told the same.
func TestScreenAsXterm(t *testing.T) {
	raws, _ := filepath.Glob("testdata/screens/*.raw")
	if len(raws) < 10 {
		t.Fatalf("%d recordings", len(raws))
	}
	for _, f := range raws {
		t.Run(strings.TrimSuffix(filepath.Base(f), ".raw"), func(t *testing.T) {
			in, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(strings.TrimSuffix(f, ".raw") + ".want")
			if err != nil {
				t.Fatal(err)
			}
			// In pieces of every size, as it would come.
			for _, piece := range []int{len(in), 1, 7, 4096} {
				s := NewScreen(80, 24)
				for i := 0; i < len(in); i += piece {
					_, _ = s.Write(in[i:min(len(in), i+piece)])
				}
				which := "main"
				if s.onAlt {
					which = "alt"
				}
				got := text(s) + fmt.Sprintf("\n@%d,%d,%s\n", s.b.x, s.b.y, which)
				if got == string(want) {
					continue
				}
				gl, wl := strings.Split(got, "\n"), strings.Split(string(want), "\n")
				for i := range max(len(gl), len(wl)) {
					var g, w string
					if i < len(gl) {
						g = gl[i]
					}
					if i < len(wl) {
						w = wl[i]
					}
					if g != w {
						t.Fatalf("in pieces of %d, line %d of %d/%d:\n got %q\nwant %q", piece, i+1, len(gl), len(wl), g, w)
					}
				}
			}
		})
	}
}
