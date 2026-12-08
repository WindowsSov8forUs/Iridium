package executor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/cmdline"
)

// What runs a command line: sh, or on Windows cmd.exe or PowerShell (pwsh where it is on the
// PATH), as the run asks; a shell of another system refused.
func TestRunShell(t *testing.T) {
	if got, err := runShell("linux", "", "echo hi", nil); err != nil || !slices.Equal(got, []string{"/bin/sh", "-c", "echo hi"}) {
		t.Errorf("linux: %q %v", got, err)
	}
	if got, err := runShell("darwin", cmdline.Sh, "echo hi", nil); err != nil || got[0] != "/bin/sh" {
		t.Errorf("darwin sh: %q %v", got, err)
	}
	for _, sh := range []string{cmdline.Cmd, cmdline.PS, "bash"} {
		if _, err := runShell("linux", sh, "dir", nil); err == nil {
			t.Errorf("linux ran %s", sh)
		}
	}
	// An Iridium before ir cmd says none: cmd.exe, as it always was.
	for _, sh := range []string{"", cmdline.Cmd} {
		if got, err := runShell("windows", sh, "dir & ver", nil); err != nil || !slices.Equal(got, []string{"cmd.exe", "/d", "/s", "/c", "dir & ver"}) {
			t.Errorf("windows %q: %q %v", sh, got, err)
		}
	}
	if _, err := runShell("windows", cmdline.Sh, "ls", nil); err == nil {
		t.Error("windows ran sh")
	}
	got, err := runShell("windows", cmdline.PS, "Get-Date", []string{"PATH=" + t.TempDir()})
	if err != nil || got[0] != "powershell.exe" || got[len(got)-2] != "-EncodedCommand" {
		t.Fatalf("windows ps: %q %v", got, err)
	}
	if script, _ := cmdline.Decode(got[len(got)-1]); !strings.HasSuffix(script, "\nGet-Date") {
		t.Errorf("windows ps runs %q", script)
	}
	dir := t.TempDir()
	pwsh := filepath.Join(dir, "pwsh"+exts()[0])
	if err := os.WriteFile(pwsh, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, _ := runShell("windows", cmdline.PS, "Get-Date", []string{"PATH=" + dir}); got[0] != pwsh {
		t.Errorf("pwsh on the PATH: %q", got)
	}
}
