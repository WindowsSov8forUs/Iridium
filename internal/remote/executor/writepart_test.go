package executor

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// A file written in pieces (wire.CapWritePart): only in order, checked whole, never over a file,
// nothing at its place till it is done; a part dropped is gone; no ID that is not one.
func TestWritePart(t *testing.T) {
	root := t.TempDir()
	e, err := New(Options{State: t.TempDir(), Roots: []string{root}})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "sub", "f.bin")
	const up = "0123456789abcdef0123"
	sum := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	if err := e.writePart(p, "../x", 0, []byte("a")); !wire.IsCode(err, wire.CodeBadRequest) {
		t.Errorf("an ID that is not one: %v", err)
	}
	if err := e.writePart(p, up, 3, []byte("a")); !wire.IsCode(err, wire.CodeBadRequest) {
		t.Errorf("a piece with none before: %v", err)
	}
	if err := e.writePart(p, up, 0, []byte("abc")); err != nil {
		t.Fatal(err)
	}
	if err := e.writePart(p, up, 5, []byte("x")); !wire.IsCode(err, wire.CodeBadRequest) {
		t.Errorf("a piece out of place: %v", err)
	}
	if err := e.writePart(p, up, 3, []byte("def")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("at its place before it is done")
	}
	if err := e.writeDone(p, up, sum([]byte("abcdeX")), false); !wire.IsCode(err, wire.CodeBadRequest) {
		t.Errorf("a wrong sha256: %v", err)
	}
	// The part went with the wrong sum: begun again.
	e.writePart(p, up, 0, []byte("abcdef"))
	if err := e.writeDone(p, up, sum([]byte("abcdef")), false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "abcdef" {
		t.Errorf("done: %q", b)
	}
	e.writePart(p, up, 0, []byte("zz"))
	if err := e.writeDone(p, up, sum([]byte("zz")), false); !wire.IsCode(err, wire.CodeExists) {
		t.Errorf("over a file: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "abcdef" {
		t.Errorf("the file there: %q", b)
	}
	e.writePart(p, up, 0, []byte("zz"))
	if err := e.writeDrop(p, up); err != nil {
		t.Fatal(err)
	}
	if m, _ := filepath.Glob(filepath.Join(root, "sub", ".*.part")); len(m) != 0 {
		t.Errorf("parts left: %v", m)
	}
}
