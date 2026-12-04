package discover

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
)

func TestProcessStart(t *testing.T) {
	const childMode = "IRIDIUM_TEST_PROCESS_START_CHILD"
	if os.Getenv(childMode) == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestProcessStart$")
	cmd.Env = append(os.Environ(), childMode+"=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	})
	pid := cmd.Process.Pid
	start, err := ProcessStart(pid)
	if err != nil || start == 0 {
		t.Fatalf("running process: start %d, %v", start, err)
	}
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if next, err := ProcessStart(pid); !errors.Is(err, os.ErrNotExist) && (err != nil || next == start) {
		t.Fatalf("ended process: start %d, %v", next, err)
	}
}
