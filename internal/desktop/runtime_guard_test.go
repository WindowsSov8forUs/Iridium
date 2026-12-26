//go:build !windows

package desktop

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFakeBinary(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestShouldBlockReplacement(t *testing.T) {
	probe := func(schema int, known bool, ver string) func(string) (int, bool, string, error) {
		return func(string) (int, bool, string, error) { return schema, known, ver, nil }
	}
	if a, _ := shouldBlockReplacement("/x", "b.1234567", 0, nil, probe(10, true, "")); a != guardAllow {
		t.Fatal("no db should allow replacement")
	}
	if a, _ := shouldBlockReplacement("/x", "b.1234567", 123, nil, probe(122, true, "")); a != guardBlock {
		t.Fatal("lower schema should be blocked")
	}
	if a, _ := shouldBlockReplacement("/x", "b.1234567", 123, nil, probe(123, true, "")); a != guardAllow {
		t.Fatal("same schema should be allowed")
	}
	if a, _ := shouldBlockReplacement("/x", "b.1234567", 123, nil, probe(124, true, "")); a != guardAllow {
		t.Fatal("newer schema should be allowed")
	}
	for _, old := range []string{"v0.3.1", "v0.3.0", "v0.2.120"} {
		if a, _ := shouldBlockReplacement("/x", "b.1234567", 123, nil, probe(0, false, old)); a != guardBlock {
			t.Fatalf("stable %s without schema should be blocked", old)
		}
	}
	for _, okVer := range []string{"b.abcdef0", "v0.3.2"} {
		if a, _ := shouldBlockReplacement("/x", "b.1234567", 123, nil, probe(0, false, okVer)); a != guardAllow {
			t.Fatalf("%s without schema should be allowed", okVer)
		}
	}
	// StartTrial rollback: current beta listed in .refused must allow handover.
	if a, _ := shouldBlockReplacement("/x", "b.1234567", 123, []string{"b.1234567"}, probe(0, false, "v0.3.1")); a != guardAllow {
		t.Fatal("refused beta rollback must be allowed")
	}
}

func TestGuardReplacementRestoresSelfAndNotPrev(t *testing.T) {
	dir := t.TempDir()
	origBody := "echo 123"
	self := writeFakeBinary(t, dir, "iridium", origBody)
	prev := writeFakeBinary(t, dir, "iridium.prev", "echo PREV")
	selfFile, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer selfFile.Close()

	// Replace self on disk with a script mimicking v0.3.1 (unknown schema, prints version).
	oldScript := `if [ "$1" = "version" ]; then echo "iridium v0.3.1"; exit 0; fi; exit 2`
	writeFakeBinary(t, dir, "iridium.new", oldScript)
	if err := os.Rename(filepath.Join(dir, "iridium.new"), self); err != nil {
		t.Fatal(err)
	}
	// Ensure mtime differs cleanly.
	past := time.Now().Add(-10 * time.Second)
	_ = os.Chtimes(self, past, past)

	var logs []string
	action, seenTime, _ := guardReplacement(context.Background(), self, selfFile, 123, func(f string, a ...any) {
		logs = append(logs, f)
	})
	if action != guardBlock {
		t.Fatal("expected v0.3.1 replacement to be blocked")
	}
	if seenTime.IsZero() || !seenTime.Equal(modTime(self)) {
		t.Fatalf("seenTime %v does not match restored modTime %v", seenTime, modTime(self))
	}
	got, err := os.ReadFile(self)
	if err != nil || !strings.Contains(string(got), origBody) || strings.Contains(string(got), "PREV") {
		t.Fatalf("restored binary wrong: %q err=%v", got, err)
	}
	if prevBytes, _ := os.ReadFile(prev); !strings.Contains(string(prevBytes), "PREV") {
		t.Fatalf(".prev should remain untouched: %q", prevBytes)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "restored running binary") {
		t.Fatalf("unexpected logs: %v", logs)
	}
}

func TestGuardReplacementReadOnlyStillBlocks(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write read-only dirs")
	}
	dir := t.TempDir()
	self := writeFakeBinary(t, dir, "iridium", "echo 123")
	selfFile, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer selfFile.Close()

	// Replace with lower-schema script, then make dir read-only so restore fails.
	writeFakeBinary(t, dir, "iridium.new", `if [ "$1" = "schema" ]; then echo 120; exit 0; fi; exit 2`)
	if err := os.Rename(filepath.Join(dir, "iridium.new"), self); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	var logs []string
	action, seenTime, _ := guardReplacement(context.Background(), self, selfFile, 123, func(f string, a ...any) {
		logs = append(logs, f)
	})
	if action != guardBlock {
		t.Fatal("lower schema replacement must stay blocked even when restore fails")
	}
	if seenTime.IsZero() || !seenTime.Equal(modTime(self)) {
		t.Fatalf("seenTime %v should advance to on-disk modTime %v to stop re-probing", seenTime, modTime(self))
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "restore failed") {
		t.Fatalf("unexpected logs: %v", logs)
	}
}

func TestSchemaSubcommand(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "iridium")
	build := exec.Command("go", "build", "-o", bin, "../../cmd/iridium")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	out, err := exec.Command(bin, "schema").Output()
	if err != nil {
		t.Fatalf("schema command failed: %v", err)
	}
	if strings.TrimSpace(string(out)) == "" {
		t.Fatal("empty schema output")
	}
	// Also works when invoked via symlink named `ir`.
	ir := filepath.Join(filepath.Dir(bin), "ir")
	if err := os.Symlink(bin, ir); err != nil {
		t.Fatal(err)
	}
	irOut, err := exec.Command(ir, "schema").Output()
	if err != nil || strings.TrimSpace(string(irOut)) != strings.TrimSpace(string(out)) {
		t.Fatalf("ir schema mismatch: %q vs %q err=%v", irOut, out, err)
	}
}

func TestGuardReplacementDefersOnProbeTimeout(t *testing.T) {
	prev := probeTimeout
	probeTimeout = 80 * time.Millisecond
	defer func() { probeTimeout = prev }()

	dir := t.TempDir()
	self := writeFakeBinary(t, dir, "iridium", "echo 123")
	selfFile, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer selfFile.Close()

	slowScript := "sleep 2; echo 120"
	writeFakeBinary(t, dir, "iridium.new", slowScript)
	if err := os.Rename(filepath.Join(dir, "iridium.new"), self); err != nil {
		t.Fatal(err)
	}
	var logs []string
	action, seenTime, _ := guardReplacement(context.Background(), self, selfFile, 123, func(f string, a ...any) {
		logs = append(logs, f)
	})
	if action != guardDefer {
		t.Fatalf("timeout should defer handover, got %v", action)
	}
	if !seenTime.IsZero() {
		t.Fatalf("defer must not advance seenTime, got %v", seenTime)
	}
	if got, _ := os.ReadFile(self); !strings.Contains(string(got), "sleep 2") {
		t.Fatalf("defer must not overwrite disk binary: %q", got)
	}
}

func TestGuardReplacementBundleSkipsSingleFileRestore(t *testing.T) {
	prev := inBundle
	inBundle = func(string) bool { return true }
	defer func() { inBundle = prev }()

	dir := t.TempDir()
	self := writeFakeBinary(t, dir, "iridium", "echo 123")
	selfFile, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer selfFile.Close()

	oldScript := `if [ "$1" = "version" ]; then echo "iridium v0.3.1"; exit 0; fi; exit 2`
	writeFakeBinary(t, dir, "iridium.new", oldScript)
	if err := os.Rename(filepath.Join(dir, "iridium.new"), self); err != nil {
		t.Fatal(err)
	}
	var logs []string
	action, seenTime, _ := guardReplacement(context.Background(), self, selfFile, 123, func(f string, a ...any) {
		logs = append(logs, f)
	})
	if action != guardBlock || seenTime.IsZero() {
		t.Fatalf("bundle should block and record modTime: action=%v seen=%v", action, seenTime)
	}
	if got, _ := os.ReadFile(self); !strings.Contains(string(got), "v0.3.1") {
		t.Fatalf("macOS bundle must not restore single executable: %q", got)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "app bundle") {
		t.Fatalf("unexpected logs: %v", logs)
	}
}
