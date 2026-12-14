package folder

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/pathsafe"
)

// far shares /g, holding big (farPiece and a bit more of 'x') and .env; what it is written, kept.
type far struct {
	reads int
	wrote map[string]string
}

const bigSize = farPiece + 3

func (f *far) FolderList(ctx context.Context, path string) (api.DirListing, error) {
	return api.DirListing{Path: path, Open: true, Entries: []api.DirEntry{{Name: "big", Type: "file", Size: bigSize}, {Name: ".env", Type: "file", Size: 1}}}, nil
}
func (f *far) FolderWrite(ctx context.Context, path string, r io.Reader, size int64) error {
	b, err := io.ReadAll(r)
	f.wrote[path] = string(b)
	return err
}
func (f *far) FolderMkdir(ctx context.Context, path string) error {
	f.wrote[path] = "/"
	return nil
}
func (f *far) FolderStat(ctx context.Context, path string) (api.DirEntry, error) {
	if path == "/g/.env" {
		return api.DirEntry{Name: ".env", Type: "file", Size: 1}, nil
	}
	if path != "/g/big" {
		return api.DirEntry{}, files.ErrNoRef // as it crosses (sessions' no_file)
	}
	return api.DirEntry{Name: "big", Type: "file", Size: bigSize}, nil
}
func (f *far) FolderRead(ctx context.Context, path string, offset, length int64) ([]byte, error) {
	f.reads++
	return []byte(strings.Repeat("x", int(min(length, bigSize-offset)))), nil
}

// Another Iridium's folder, as one here is: read in its pieces, written,
// nothing there as here; its Browser lists no dot names (one asked for is read) and writes
// nothing.
func TestNode(t *testing.T) {
	ctx := context.Background()
	f := &far{wrote: map[string]string{}}
	n := Node("app", "", f, []string{"/g"})
	if n.App() != "app" || n.Native("") != "/g" || !n.IsAbs("/g/x") || !n.IsAbs(`C:\x`) || n.IsAbs("x") || n.Join("/g/", "a") != "/g/a" {
		t.Fatal("paths")
	}
	// One at a computer there: the same, its paths bare (the computer is the folder's).
	if c := Node("app", "box", f, nil).(interface{ Computer() string }); c.Computer() != "box" {
		t.Fatal("a computer's folder")
	}
	for p, up := range map[string]string{"/g/a/": "/g", "/g": "/", "/": "", "C:/x": "C:/", `C:\x\y`: `C:\x`, "C:/": "", "~/a": "~", "~": ""} {
		if got := n.Dir(p); got != up {
			t.Errorf("Dir(%q): %q, want %q", p, got, up)
		}
	}
	l, err := n.List(ctx, "/g")
	if err != nil || l.ReadOnly || len(l.Entries) != 2 {
		t.Fatalf("list: %+v %v", l, err)
	}
	if l, err := n.Browser().List(ctx, "/g"); err != nil || !l.ReadOnly || len(l.Entries) != 1 || l.Entries[0].Name != "big" {
		t.Fatalf("the browser's list: %+v %v", l, err)
	}
	if _, err := n.Browser().Stat(ctx, "/g/.env"); err != nil {
		t.Fatalf("the browser's dot name asked for: %v", err)
	}
	file, err := n.Open(ctx, "/g/big")
	if err != nil {
		t.Fatal(err)
	}
	// In its pieces (as the server copies it, piecesWriter): a call each.
	var got strings.Builder
	n2, err := io.CopyBuffer(struct{ io.Writer }{&got}, file, make([]byte, Pieces(file)))
	if err != nil || n2 != bigSize || f.reads != 2 || Pieces(file) != farPiece {
		t.Fatalf("read: %d %v, %d calls", n2, err, f.reads)
	}
	if _, err := n.Stat(ctx, "/g/none"); !IsNotExist(err) {
		t.Fatalf("none: %v", err)
	}
	if err := n.Mkdir(ctx, "/g/x"); err != nil || f.wrote["/g/x"] != "/" {
		t.Fatalf("mkdir: %v", err)
	}
	if err := n.Write(ctx, "/g/y", strings.NewReader("hi"), 2); err != nil || f.wrote["/g/y"] != "hi" {
		t.Fatalf("write: %v", err)
	}
	if err := n.Browser().Write(ctx, "/g/z", strings.NewReader(""), 0); err == nil || f.wrote["/g/z"] != "" {
		t.Fatalf("the browser wrote: %v", err)
	}
	if _, err := n.Browser("/g/sub").Stat(ctx, "/g/big"); !errors.Is(err, pathsafe.ErrOutside) {
		t.Fatalf("out of scope: %v", err)
	}
}

func (f *far) FolderCommit(ctx context.Context, path, base string, data []byte) error {
	return fs.ErrPermission
}
