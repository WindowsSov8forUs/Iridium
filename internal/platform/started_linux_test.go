package platform

import (
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/unix"
)

func TestParseLocksMayBeStarted(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		text string
		want bool
	}{
		{
			name: "unlimited hard limit",
			text: "Limit                     Soft Limit           Hard Limit           Units\n" +
				"Max file locks            unlimited            unlimited            locks\n",
			want: false,
		},
		{
			name: "finite hard limit",
			text: "Max file locks            1073741824           1073741824           locks\n",
			want: true,
		},
		{
			name: "soft lowered hard unlimited",
			text: "Max file locks            1024                 unlimited            locks\n",
			want: false,
		},
		{
			name: "missing line fails closed",
			text: "Max open files            1024                 4096                 files\n",
			want: true,
		},
		{
			name: "empty fails closed",
			text: "",
			want: true,
		},
		{
			name: "truncated line fails closed",
			text: "Max file locks            unlimited\n",
			want: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseLocksMayBeStarted(tc.text); got != tc.want {
				t.Fatalf("parseLocksMayBeStarted() = %v, want %v", got, tc.want)
			}
		})
	}
}

// Helper subprocess entrypoint so the test process itself never lowers RLIMIT_LOCKS.
func TestLocksHelperProcess(t *testing.T) {
	if os.Getenv("IRIDIUM_LOCKS_HELPER") != "1" {
		return
	}
	if os.Getenv("IRIDIUM_LOCKS_LOWER") == "1" {
		if err := MarkStarted(); err != nil {
			t.Fatalf("MarkStarted: %v", err)
		}
	}
	_, finite, err := readLocksLimit()
	if err != nil {
		t.Fatalf("getrlimit: %v", err)
	}
	wantLower := os.Getenv("IRIDIUM_LOCKS_LOWER") == "1"
	if finite != wantLower {
		t.Fatalf("finite=%v want %v", finite, wantLower)
	}
	if got := MayBeStarted(os.Getpid()); got != wantLower {
		t.Fatalf("MayBeStarted(self)=%v want %v", got, wantLower)
	}
}

func TestMayBeStartedSubprocess(t *testing.T) {
	t.Parallel()
	var cur unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_LOCKS, &cur); err != nil || cur.Max != unix.RLIM_INFINITY {
		t.Skipf("test process RLIMIT_LOCKS is not unlimited (max=%d err=%v)", cur.Max, err)
	}
	for _, lower := range []string{"0", "1"} {
		t.Run("lower="+lower, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestLocksHelperProcess$")
			cmd.Env = append(os.Environ(), "IRIDIUM_LOCKS_HELPER=1", "IRIDIUM_LOCKS_LOWER="+lower)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("helper failed: %v\n%s", err, out)
			}
		})
	}
}
