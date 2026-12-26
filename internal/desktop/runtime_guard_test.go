//go:build !windows

package desktop

import (
	"context"
	"errors"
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
	probe := func(schema int, known bool, err error) func(string) (int, bool, error) {
		return func(string) (int, bool, error) { return schema, known, err }
	}
	if a, _ := shouldBlockReplacement("/x", "b.1234567", 0, nil, probe(10, true, nil)); a != guardAllow {
		t.Fatal("no db should allow replacement")
	}
	if a, _ := shouldBlockReplacement("/x", "b.1234567", 123, nil, probe(122, true, nil)); a != guardBlock {
		t.Fatal("lower schema should be blocked")
	}
	if a, _ := shouldBlockReplacement("/x", "b.1234567", 123, nil, probe(123, true, nil)); a != guardAllow {
		t.Fatal("same schema should be allowed")
	}
	if a, _ := shouldBlockReplacement("/x", "b.1234567", 123, nil, probe(124, true, nil)); a != guardAllow {
		t.Fatal("newer schema should be allowed")
	}
	if a, _ := shouldBlockReplacement("/x", "b.1234567", 123, nil, probe(0, false, nil)); a != guardBlock {
		t.Fatal("binary lacking schema command should be blocked")
	}
	if a, _ := shouldBlockReplacement("/x", "b.1234567", 123, nil, probe(0, false, errors.New("probe failed"))); a != guardDefer {
		t.Fatal("probe error should defer handover")
	}
	// StartTrial rollback: current beta listed in .refused must allow handover.
	if a, _ := shouldBlockReplacement("/x", "b.1234567", 123, []string{"b.1234567"}, probe(0, false, nil)); a != guardAllow {
		t.Fatal("refused beta rollback must be allowed")
	}
}

func TestProbeBinarySchemaExitCodes(t *testing.T) {
	dir := t.TempDir()
	unknown := writeFakeBinary(t, dir, "old", `exit 2`)
	if n, known, err := probeBinarySchema(context.Background(), unknown); known || err != nil || n != 0 {
		t.Fatalf("exit 2 = (%d, %v, %v), want (0, false, nil)", n, known, err)
	}
	failed := writeFakeBinary(t, dir, "bad", `exit 1`)
	if _, known, err := probeBinarySchema(context.Background(), failed); known || err == nil {
		t.Fatalf("exit 1 = (known=%v, err=%v), want err", known, err)
	}
	garbled := writeFakeBinary(t, dir, "garbled", `echo notanumber`)
	if _, known, err := probeBinarySchema(context.Background(), garbled); known || err == nil {
		t.Fatalf("invalid output = (known=%v, err=%v), want err", known, err)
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
	action, seenTime, restored, _ := guardReplacement(context.Background(), self, selfFile, 123, func(f string, a ...any) {
		logs = append(logs, f)
	})
	if action != guardBlock || !restored {
		t.Fatalf("expected v0.3.1 replacement to be blocked and restored, got action=%v restored=%v", action, restored)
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
	action, seenTime, restored, _ := guardReplacement(context.Background(), self, selfFile, 123, func(f string, a ...any) {
		logs = append(logs, f)
	})
	if action != guardBlock || restored {
		t.Fatalf("lower schema replacement must stay blocked with restored=false when restore fails, got action=%v restored=%v", action, restored)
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
	action, seenTime, _, _ := guardReplacement(context.Background(), self, selfFile, 123, func(f string, a ...any) {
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
	action, seenTime, restored, _ := guardReplacement(context.Background(), self, selfFile, 123, func(f string, a ...any) {
		logs = append(logs, f)
	})
	if action != guardBlock || restored || seenTime.IsZero() {
		t.Fatalf("bundle should block and record modTime: action=%v seen=%v", action, seenTime)
	}
	if got, _ := os.ReadFile(self); !strings.Contains(string(got), "v0.3.1") {
		t.Fatalf("macOS bundle must not restore single executable: %q", got)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "app bundle") {
		t.Fatalf("unexpected logs: %v", logs)
	}
}

func TestChildStopsLoopOnSchemaNewerAndRecovers(t *testing.T) {
	dir := t.TempDir()
	script := writeFakeBinary(t, dir, "srv", "exit 78")
	changedCh := make(chan struct{}, 16)
	var logs []string
	c := &child{
		argv: []string{script},
		logf: func(f string, a ...any) { logs = append(logs, f) },
		poll: 20 * time.Millisecond,
		onChange: func() {
			select {
			case changedCh <- struct{}{}:
			default:
			}
		},
	}
	c.want(true)
	t.Cleanup(c.stop)

	deadline := time.Now().Add(5 * time.Second)
	for c.serverError() != ServerErrorDatabaseNewer && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := c.serverError(); got != ServerErrorDatabaseNewer {
		t.Fatalf("serverError = %q, want %q", got, ServerErrorDatabaseNewer)
	}
	if st := c.state(); st != "未运行" {
		t.Fatalf("state = %q, want 未运行", st)
	}
	// Replace script with a healthy process and bump mtime so child clears serverError and restarts.
	writeFakeBinary(t, dir, "srv.ok", "exec sleep 30")
	if err := os.Rename(filepath.Join(dir, "srv.ok"), script); err != nil {
		t.Fatal(err)
	}
	nextTime := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(script, nextTime, nextTime)

	deadline = time.Now().Add(5 * time.Second)
	for (c.serverError() != "" || c.pid() == 0) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if c.serverError() != "" || c.pid() == 0 {
		t.Fatalf("did not recover after binary update: err=%q pid=%d logs=%v", c.serverError(), c.pid(), logs)
	}
}

func TestChildSkipsBlockedUnrestoredBinaryUntilUpdated(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write read-only dirs")
	}
	dir := t.TempDir()
	work := t.TempDir()
	oldRuns := filepath.Join(work, "old-runs")
	started := filepath.Join(work, "started")
	newRan := filepath.Join(work, "new-ran")

	exe := writeFakeBinary(t, dir, "iridium", `echo ready > "`+started+`"`+"\nexec sleep 30")
	selfFile, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer selfFile.Close()

	c := &child{
		argv: []string{exe},
		logf: func(string, ...any) {},
		poll: 20 * time.Millisecond,
	}
	c.want(true)
	t.Cleanup(c.stop)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(started); err == nil && c.pid() != 0 && c.state() == "运行中" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(started); err != nil || c.pid() == 0 || c.state() != "运行中" {
		t.Fatalf("initial server did not start: startedErr=%v pid=%d state=%q", err, c.pid(), c.state())
	}

	// Replace with an older-schema binary that exits 1 (like v0.3.1), then make dir read-only so restore fails.
	oldScript := `if [ "$1" = "schema" ]; then echo 120; exit 0; fi` + "\n" +
		`echo ran >> "` + oldRuns + `"` + "\n" +
		`exit 1`
	writeFakeBinary(t, dir, "iridium.old", oldScript)
	if err := os.Rename(filepath.Join(dir, "iridium.old"), exe); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	action, seenTime, restored, _ := guardReplacement(context.Background(), exe, selfFile, 123, func(string, ...any) {})
	if action != guardBlock || restored || seenTime.IsZero() {
		t.Fatalf("expected unrestored block, got action=%v restored=%v seen=%v", action, restored, seenTime)
	}
	c.blockExe(seenTime)

	// While the current server stays up, status remains running without error.
	if st := c.state(); st != "运行中" || c.serverError() != "" {
		t.Fatalf("running server must stay unaffected: state=%q err=%q", st, c.serverError())
	}

	// Kill the running server: child must not launch the old binary and must report database-newer immediately.
	p, err := os.FindProcess(c.pid())
	if err != nil {
		t.Fatal(err)
	}
	_ = p.Kill()

	deadline = time.Now().Add(5 * time.Second)
	for c.serverError() != ServerErrorDatabaseNewer && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if c.serverError() != ServerErrorDatabaseNewer || c.state() != "未运行" {
		t.Fatalf("after exit want database-newer/未运行, got %q/%q", c.serverError(), c.state())
	}
	time.Sleep(120 * time.Millisecond)
	if _, err := os.Stat(oldRuns); !os.IsNotExist(err) {
		t.Fatalf("old binary must not run after server exit, stat err=%v", err)
	}

	// Turning the local server off and back on must still refuse to launch the old binary.
	c.want(false)
	if c.state() != "已关闭" || c.serverError() != "" {
		t.Fatalf("after off want 已关闭/'', got %q/%q", c.state(), c.serverError())
	}
	c.want(true)
	deadline = time.Now().Add(5 * time.Second)
	for c.serverError() != ServerErrorDatabaseNewer && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if c.serverError() != ServerErrorDatabaseNewer || c.state() != "未运行" {
		t.Fatalf("after off+on want database-newer/未运行, got %q/%q", c.serverError(), c.state())
	}
	time.Sleep(120 * time.Millisecond)
	if _, err := os.Stat(oldRuns); !os.IsNotExist(err) {
		t.Fatalf("old binary must not run after off+on, stat err=%v", err)
	}

	// Restoring directory write permission and installing a newer binary clears the error and recovers.
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFakeBinary(t, dir, "iridium.ok", `echo ok > "`+newRan+`"`+"\nexec sleep 30")
	if err := os.Rename(filepath.Join(dir, "iridium.ok"), exe); err != nil {
		t.Fatal(err)
	}
	nextTime := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(exe, nextTime, nextTime); err != nil {
		t.Fatal(err)
	}

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(newRan); err == nil && c.serverError() == "" && c.pid() != 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(newRan); err != nil || c.serverError() != "" || c.pid() == 0 {
		t.Fatalf("did not recover with newer binary: newRanErr=%v serverErr=%q pid=%d", err, c.serverError(), c.pid())
	}
	if _, err := os.Stat(oldRuns); !os.IsNotExist(err) {
		t.Fatalf("old binary ran unexpectedly during recovery, stat err=%v", err)
	}
}
