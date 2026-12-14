package passthrough

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func fixture(t *testing.T) (Engine, string) {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(k, dir)
	}
	path := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(path, []byte("one\ntwo\nthree\n"), 0640); err != nil {
		t.Fatal(err)
	}
	return Engine{Session: "a", Exchange: func(r FileRequest) (FileReply, error) {
		if r.Base != "" {
			return FileReply{}, Commit(path, r.Base, r.Data)
		}
		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return FileReply{Missing: true}, nil
		}
		return FileReply{Data: b}, err
	}}, path
}

func TestCheckoutConflict(t *testing.T) {
	e, file := fixture(t)
	const path = "/@ir/host@A/work/a.txt"
	read := Request{Op: "prepare", Mode: "read", Path: path}
	edit := Request{Op: "prepare", Mode: "edit", Path: path}
	r, err := e.Run(read)
	if err != nil {
		t.Fatal(err)
	}
	if display, ok := DisplayShadow(r.Shadow); !ok || display != "/@ir/host@A/work/a.txt" {
		t.Fatal(display)
	}
	st, err := os.Stat(r.Shadow)
	if err != nil {
		t.Fatal(err)
	}
	w, err := e.Run(edit)
	if err != nil {
		t.Fatal(err)
	}
	if now, err := os.Stat(w.Shadow); err != nil || !os.SameFile(st, now) || !st.ModTime().Equal(now.ModTime()) {
		t.Fatal("edit invalidated the native tool's read stamp")
	}
	if _, err := e.Run(edit); err == nil {
		t.Fatal("overlapping edit replaced a checkout")
	}
	if err := os.WriteFile(w.Shadow, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("theirs"), 0640); err != nil {
		t.Fatal(err)
	}
	commit := Request{Op: "commit", Shadow: w.Shadow}
	if _, err := e.Run(commit); !errors.Is(err, ErrChanged) {
		t.Fatalf("conflict: %v", err)
	}
	if _, err := os.Lstat(w.Shadow); !os.IsNotExist(err) {
		t.Fatal("dirty shadow retained")
	}
	if got, _ := os.ReadFile(file); string(got) != "theirs" {
		t.Fatalf("overwrote concurrent edit: %q", got)
	}
	if _, err := e.Run(edit); !errors.Is(err, ErrChanged) {
		t.Fatal("a failed write advanced the base")
	}
	if _, err := e.Run(read); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Run(edit); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.Shadow, []byte("rebased"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Run(commit); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != "rebased" {
		t.Fatalf("after reread: %q", got)
	}
	if _, err := os.Stat(w.Shadow); err != nil {
		t.Fatal(err)
	}
}

func TestSingleFileTools(t *testing.T) {
	e, file := fixture(t)
	const path = "/@ir/pc@A/C/work/test.txt"
	if got, err := Place(path); err != nil || got != "/@ir/pc@A/C/work/test.txt" {
		t.Fatalf("drive path %q: %v", got, err)
	}
	for _, bad := range []string{"/local", "/@ir/pc@A/../home/x", "/@ir/pc@A/", "/@ir/pc@A/C/../a", "/@ir/@/x"} {
		if _, err := Place(bad); err == nil {
			t.Fatal(bad)
		}
	}
	text := "updated"
	write := Request{Op: "write", Path: path, Text: &text}
	if _, err := e.Run(write); err == nil {
		t.Fatal("blind overwrite")
	}
	r, err := e.Run(Request{Op: "read", Path: path, Offset: 2, Limit: 1})
	if err != nil || r.Text != "two\n" {
		t.Fatalf("slice %q: %v", r.Text, err)
	}
	if _, err := e.Run(Request{Op: "edit", Path: path, Old: "two", New: &text}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != "one\nupdated\nthree\n" {
		t.Fatalf("lost unseen lines: %q", got)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Run(write); !errors.Is(err, ErrChanged) {
		t.Fatalf("recreated a deleted file: %v", err)
	}
	e.Session = "fresh"
	if _, err := e.Run(write); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("\x89PNG\r\n\x1a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err = e.Run(Request{Op: "read", Path: path})
	if err != nil || !strings.HasPrefix(r.Image, "data:image/png;base64,") {
		t.Fatalf("image: %+v %v", r, err)
	}
}

// Readers of the same revision must not both win a concurrent write.
func TestConcurrentCommit(t *testing.T) {
	_, file := fixture(t)
	data, _ := os.ReadFile(file)
	start := make(chan struct{})
	results := make(chan error, 12)
	var wg sync.WaitGroup
	for i := range cap(results) {
		wg.Go(func() { <-start; results <- Commit(file, Hash(data), bytes.Repeat([]byte{byte(i)}, 1024)) })
	}
	close(start)
	wg.Wait()
	close(results)
	wins := 0
	for err := range results {
		if err == nil {
			wins++
		} else if !errors.Is(err, ErrChanged) {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatalf("successful writes: %d", wins)
	}
	if paths, _ := filepath.Glob(filepath.Join(filepath.Dir(file), ".ir-tool-*")); len(paths) > 0 {
		t.Fatalf("temporary files: %v", paths)
	}
}
