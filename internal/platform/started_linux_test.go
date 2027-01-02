package platform

import (
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/unix"
)

func TestParseOrigin(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		text string
		want Origin
	}{
		{
			name: "unlimited hard limit",
			text: "Limit                     Soft Limit           Hard Limit           Units\n" +
				"Max file locks            unlimited            unlimited            locks\n",
			want: OriginOutside,
		},
		{
			name: "soft lowered hard unlimited",
			text: "Max file locks            1024                 unlimited            locks\n",
			want: OriginOutside,
		},
		{
			name: "web terminal hard limit",
			text: "Max file locks            1073741825           1073741825           locks\n",
			want: OriginWebTerminal,
		},
		{
			name: "daemon/agent hard limit",
			text: "Max file locks            1073741824           1073741824           locks\n",
			want: OriginUnknown,
		},
		{
			name: "missing line fails closed",
			text: "Max open files            1024                 4096                 files\n",
			want: OriginUnknown,
		},
		{
			name: "empty fails closed",
			text: "",
			want: OriginUnknown,
		},
		{
			name: "truncated line fails closed",
			text: "Max file locks            unlimited\n",
			want: OriginUnknown,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseOrigin(tc.text); got != tc.want {
				t.Fatalf("parseOrigin() = %v, want %v", got, tc.want)
			}
		})
	}
}

// Helper subprocess entrypoint so the test process itself never lowers RLIMIT_LOCKS.
func TestLocksHelperProcess(t *testing.T) {
	mode := os.Getenv("IRIDIUM_LOCKS_MODE")
	if mode == "" {
		return
	}
	switch mode {
	case "outside":
		if got := OriginOf(os.Getpid()); got != OriginOutside {
			t.Fatalf("OriginOf=%v want OriginOutside", got)
		}
	case "webterm-then-daemon":
		if err := MarkWebTerminal(); err != nil {
			t.Fatalf("MarkWebTerminal: %v", err)
		}
		if got := OriginOf(os.Getpid()); got != OriginWebTerminal {
			t.Fatalf("OriginOf=%v want OriginWebTerminal", got)
		}
		if err := MarkStarted(); err != nil {
			t.Fatalf("MarkStarted after webterm: %v", err)
		}
		if got := OriginOf(os.Getpid()); got != OriginUnknown {
			t.Fatalf("OriginOf after MarkStarted=%v want OriginUnknown", got)
		}
	case "daemon-refuses-webterm":
		if err := MarkStarted(); err != nil {
			t.Fatalf("MarkStarted: %v", err)
		}
		if got := OriginOf(os.Getpid()); got != OriginUnknown {
			t.Fatalf("OriginOf=%v want OriginUnknown", got)
		}
		if err := MarkWebTerminal(); err == nil {
			t.Fatal("MarkWebTerminal succeeded after MarkStarted")
		}
	default:
		t.Fatalf("unknown mode %q", mode)
	}
}

func TestOriginMarksSubprocess(t *testing.T) {
	t.Parallel()
	var cur unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_LOCKS, &cur); err != nil || cur.Max != unix.RLIM_INFINITY {
		t.Skipf("test process RLIMIT_LOCKS is not unlimited (max=%d err=%v)", cur.Max, err)
	}
	for _, mode := range []string{"outside", "webterm-then-daemon", "daemon-refuses-webterm"} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestLocksHelperProcess$")
			cmd.Env = append(os.Environ(), "IRIDIUM_LOCKS_MODE="+mode)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("helper failed: %v\n%s", err, out)
			}
		})
	}
}
