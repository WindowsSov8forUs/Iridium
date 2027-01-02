//go:build linux

package webterm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kumoSleeping/iridium/internal/platform"
)

func TestWebTermHelperMain(t *testing.T) {
	if os.Getenv("IRIDIUM_WEBTERM_HELPER") != "1" {
		return
	}
	if os.Getenv("IRIDIUM_WEBTERM_AGENT") == "1" {
		if err := platform.MarkStarted(); err != nil {
			t.Fatalf("MarkStarted: %v", err)
		}
	}
	os.Exit(Main())
}

func openPTYPair(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(m.Fd()), unix.TIOCGPTN)
	if err != nil {
		m.Close()
		t.Fatal(err)
	}
	if err := unix.IoctlSetPointerInt(int(m.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		m.Close()
		t.Fatal(err)
	}
	s, err := os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		m.Close()
		t.Fatal(err)
	}
	return m, s
}

func TestWebTermAgentCannotStart(t *testing.T) {
	var cur unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_LOCKS, &cur); err != nil || cur.Max != unix.RLIM_INFINITY {
		t.Skipf("test process RLIMIT_LOCKS is not unlimited (max=%d err=%v)", cur.Max, err)
	}
	ours, theirs, err := pair(unix.SOCK_SEQPACKET)
	if err != nil {
		t.Fatal(err)
	}
	defer ours.Close()
	defer theirs.Close()

	cmd := exec.Command(os.Args[0], "-test.run=^TestWebTermHelperMain$")
	cmd.Env = append(os.Environ(), "IRIDIUM_WEBTERM_HELPER=1", "IRIDIUM_WEBTERM_AGENT=1")
	cmd.ExtraFiles = []*os.File{theirs}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = theirs.Close()
	if err := cmd.Wait(); err == nil {
		t.Fatal("starter succeeded under agent mark")
	}
}

func TestWebTermStartExitAndSignal(t *testing.T) {
	var cur unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_LOCKS, &cur); err != nil || cur.Max != unix.RLIM_INFINITY {
		t.Skipf("test process RLIMIT_LOCKS is not unlimited (max=%d err=%v)", cur.Max, err)
	}
	ours, theirs, err := pair(unix.SOCK_SEQPACKET)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestWebTermHelperMain$")
	cmd.Env = append(os.Environ(), "IRIDIUM_WEBTERM_HELPER=1")
	cmd.ExtraFiles = []*os.File{theirs}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		ours.Close()
		theirs.Close()
		t.Fatal(err)
	}
	_ = theirs.Close()

	_ = ours.SetReadDeadline(time.Now().Add(5 * time.Second))
	var ack [1]byte
	if n, err := ours.Read(ack[:]); err != nil || n != 1 {
		ours.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("starter ready ack failed: n=%d err=%v", n, err)
	}
	_ = ours.SetReadDeadline(time.Time{})

	ctl.Lock()
	oldF, oldC := ctl.f, ctl.c
	if err := adopt(ours); err != nil {
		ctl.Unlock()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	ctl.Unlock()
	t.Cleanup(func() {
		ctl.Lock()
		c, f := ctl.c, ctl.f
		ctl.c, ctl.f = oldC, oldF
		ctl.Unlock()
		if c != nil {
			_ = c.Close()
		}
		if f != nil {
			_ = f.Close()
		}
		_ = cmd.Wait()
	})

	// Exit code 3 and mark check while alive.
	m1, s1 := openPTYPair(t)
	defer m1.Close()
	defer s1.Close()
	pid, wait, err := Start([]string{"/bin/sh", "-c", "sleep 0.2; exit 3"}, os.Environ(), "/", s1)
	if err != nil {
		t.Fatalf("Start exit 3: %v", err)
	}
	if got := platform.OriginOf(pid); got != platform.OriginWebTerminal {
		t.Fatalf("shell origin=%v want OriginWebTerminal", got)
	}
	code, sig, err := wait()
	if err != nil || code != 3 || sig != 0 {
		t.Fatalf("exit 3 got code=%d sig=%d err=%v", code, sig, err)
	}

	// Signal KILL.
	m2, s2 := openPTYPair(t)
	defer m2.Close()
	defer s2.Close()
	_, wait2, err := Start([]string{"/bin/sh", "-c", "kill -9 $$"}, os.Environ(), "/", s2)
	if err != nil {
		t.Fatalf("Start kill -9: %v", err)
	}
	code2, sig2, err := wait2()
	if err != nil || code2 != 0 || sig2 != int(syscall.SIGKILL) {
		t.Fatalf("kill -9 got code=%d sig=%d err=%v", code2, sig2, err)
	}
}

func TestWebTermOpenRefused(t *testing.T) {
	var cur unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_LOCKS, &cur); err != nil || cur.Max != unix.RLIM_INFINITY {
		t.Skipf("test process RLIMIT_LOCKS is not unlimited (max=%d err=%v)", cur.Max, err)
	}
	script := filepath.Join(t.TempDir(), "starter")
	body := "#!/bin/sh\nIRIDIUM_WEBTERM_HELPER=1 IRIDIUM_WEBTERM_AGENT=1 exec " + strconv.Quote(os.Args[0]) + " -test.run=^TestWebTermHelperMain$\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err := Open(script)
	elapsed := time.Since(start)
	if err == nil {
		ctl.Lock()
		c, f := ctl.c, ctl.f
		ctl.c, ctl.f = nil, nil
		ctl.Unlock()
		if c != nil {
			_ = c.Close()
		}
		if f != nil {
			_ = f.Close()
		}
		t.Fatal("Open succeeded when starter refused to start")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("Open took %v to fail (expected prompt EOF): %v", elapsed, err)
	}
}
