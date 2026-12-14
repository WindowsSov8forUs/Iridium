package desktop

import (
	"testing"

	"github.com/egoist/mygo"
)

// The native approval popup queue (approve.go): an Iridium comes up once for new approvals;
// another waits its turn; muted/DND marks seen without popping up.
func TestApprovalsQueue(t *testing.T) {
	const a, b = "https://a.example", "https://b.example"
	var q approvalQueue
	if fresh, _ := q.note(a, []string{"ask:s:1"}, false); !fresh {
		t.Fatal("a new one, not fresh")
	}
	if fresh, _ := q.note(a, []string{"ask:s:1"}, false); fresh {
		t.Fatal("the same again, fresh")
	}
	if got := q.take(); got != a {
		t.Fatalf("shown: %q", got)
	}
	if fresh, _ := q.note(a, []string{"ask:s:1"}, false); fresh {
		t.Fatal("shown, said again: fresh")
	}
	if fresh, _ := q.note(b, []string{"ask:t:1"}, false); !fresh || q.take() != "" {
		t.Fatal("b: fresh, waiting its turn while a is up")
	}
	if fresh, _ := q.note(a, []string{"ask:s:1", "ask:s:2"}, false); !fresh {
		t.Fatal("a second one in a: not fresh")
	}
	q.clearWindow(nil)
	if got := q.take(); got != b {
		t.Fatalf("next: %q", got)
	}
	q.clearWindow(nil)
	if got := q.take(); got != "" {
		t.Fatalf("a again, its new one shown in its window: %q", got)
	}
	// Suppressed (DND / badge / silent): does not enqueue.
	if fresh, _ := q.note(a, []string{"ask:s:2", "ask:s:3"}, true); !fresh || q.take() != "" {
		t.Fatal("suppressed approval must not enqueue popup")
	}
	if fresh, _ := q.note(a, []string{"ask:s:2", "ask:s:3", "ask:s:4"}, false); !fresh || q.take() != a {
		t.Fatal("a fourth one in a, unsuppressed: a again")
	}

	wa := mygo.Rectangle{X: 0, Y: 25, Width: 1440, Height: 875}
	if x, y := cornerIn(wa, approveW, approveH, "darwin"); x != 1068 || y != 37 {
		t.Errorf("a Mac's: %d %d", x, y)
	}
	if x, y := cornerIn(mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040}, approveW, approveH, "windows"); x != 1548 || y != 816 {
		t.Errorf("Windows': %d %d", x, y)
	}
	opts := approveWindowOpts(10, 20, nil)
	if !opts.Hidden || !opts.AlwaysOnTop || !opts.DisableResize || opts.URL != "" {
		t.Fatalf("approveWindowOpts must be a hidden native always-on-top window with no web URL: %+v", opts)
	}
}
