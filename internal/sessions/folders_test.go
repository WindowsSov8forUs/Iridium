package sessions

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/pathsafe"
	"github.com/kumoSleeping/iridium/internal/session"
)

// The test peer shares /g, holding a.txt ("hello") and d/.
func (p peer) Folders(ctx context.Context) ([]string, error) { return []string{"/g"}, nil }
func (p peer) FolderList(ctx context.Context, path string) (api.DirListing, error) {
	if path != "/g" {
		return api.DirListing{}, fmt.Errorf("%w: %s", pathsafe.ErrOutside, path)
	}
	return api.DirListing{Path: "/g", Open: true, Entries: []api.DirEntry{{Name: "a.txt", Type: "file", Size: 5}, {Name: "d", Type: "dir"}}}, nil
}
func (p peer) FolderStat(ctx context.Context, path string) (api.DirEntry, error) {
	switch path {
	case "/g/a.txt":
		return api.DirEntry{Name: "a.txt", Type: "file", Size: 5}, nil
	case "/g/d":
		return api.DirEntry{Name: "d", Type: "dir"}, nil
	}
	return api.DirEntry{}, os.ErrNotExist
}
func (p peer) FolderRead(ctx context.Context, path string, offset, length int64) ([]byte, error) {
	if path != "/g/a.txt" {
		return nil, files.ErrNotFile
	}
	b := []byte("hello")
	return b[min(offset, 5):min(offset+length, 5)], nil
}

// written: what the test peer was written, by path, a piece after another.
var written sync.Map

func (p peer) FolderWritePart(ctx context.Context, path, write string, size, offset int64, data []byte) error {
	if len(data) > MaxFolderRead || write == "" {
		return fmt.Errorf("%w: a piece of %d", session.ErrBadRequest, len(data))
	}
	v, _ := written.LoadOrStore(path, &bytes.Buffer{})
	b := v.(*bytes.Buffer)
	if int64(b.Len()) != offset {
		return fmt.Errorf("%w: at %d, not %d", session.ErrBadRequest, b.Len(), offset)
	}
	b.Write(data)
	return nil
}

func (p peer) FolderMkdir(ctx context.Context, path string) error {
	if path == "/g/d" {
		return fmt.Errorf("mkdir %s: %w", path, fs.ErrExist)
	}
	return nil
}

// A's shared folders cross: listed, asked after, read, written; their errors of their kind again.
func TestFolders(t *testing.T) {
	written.Clear() // what a run before it (-count) wrote
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	local := &fake{}
	a, b := pipes()
	go Serve(ctx, a, local, NewFeed(local), hub.New(), peer{}, nodeA, t.Logf)
	rm := NewRouter(&none{}).Remote("appA")
	rm.Takes, rm.Node = []string{TakesIr}, nodeB
	go rm.Attach(ctx, b)
	for !rm.Online() {
		time.Sleep(time.Millisecond)
	}
	if roots, err := rm.Folders(ctx); err != nil || len(roots) != 1 || roots[0] != "/g" {
		t.Fatalf("folders: %v %v", roots, err)
	}
	if l, err := rm.FolderList(ctx, "/g"); err != nil || len(l.Entries) != 2 || l.Entries[0].Name != "a.txt" {
		t.Fatalf("list: %+v %v", l, err)
	}
	if _, err := rm.FolderList(ctx, "/etc"); !errors.Is(err, pathsafe.ErrDenied) {
		t.Fatalf("list outside: %v", err)
	}
	if e, err := rm.FolderStat(ctx, "/g/d"); err != nil || e.Type != "dir" {
		t.Fatalf("stat: %+v %v", e, err)
	}
	if _, err := rm.FolderStat(ctx, "/g/none"); !errors.Is(err, files.ErrNoRef) {
		t.Fatalf("stat none: %v", err)
	}
	if got, err := rm.FolderRead(ctx, "/g/a.txt", 1, 3); err != nil || string(got) != "ell" {
		t.Fatalf("read: %q %v", got, err)
	}
	if _, err := rm.FolderRead(ctx, "/g/d", 0, 3); !errors.Is(err, files.ErrNotFile) {
		t.Fatalf("read a folder: %v", err)
	}
	big := bytes.Repeat([]byte("0123456789"), MaxFolderRead/4)
	if err := rm.FolderWrite(ctx, "/g/new.bin", bytes.NewReader(big), int64(len(big))); err != nil {
		t.Fatal(err)
	}
	if v, ok := written.Load("/g/new.bin"); !ok || !bytes.Equal(v.(*bytes.Buffer).Bytes(), big) {
		t.Fatal("not written there whole")
	}
	if err := rm.FolderWrite(ctx, "/g/short", bytes.NewReader(big[:10]), 20); err == nil {
		t.Fatal("a file shorter than it said written")
	}
	if err := rm.FolderMkdir(ctx, "/g/d"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("mkdir of one there: %v", err)
	}
	for _, m := range []string{"Folders", "FolderList", "FolderStat", "FolderRead", "FolderWritePart", "FolderMkdir"} {
		if !PeerCalls[m] {
			t.Fatalf("%s is no call", m)
		}
	}
}

func (p peer) FolderCommit(ctx context.Context, path, base string, data []byte) error {
	return fs.ErrPermission
}
