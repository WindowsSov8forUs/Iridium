package folder_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/folder"
	"github.com/kumoSleeping/iridium/internal/pathsafe"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// tree is a folder with a file, a dot file, a subfolder and a link that leads nowhere.
func tree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello there"), 0o600)
	os.WriteFile(filepath.Join(dir, ".hidden"), []byte("x"), 0o600)
	os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	os.Symlink(filepath.Join(dir, "none"), filepath.Join(dir, "gone"))
	return dir
}

// both runs test on this computer's folder and on a computer's, each over a tree of its own.
func both(t *testing.T, test func(t *testing.T, f folder.Folder, dir string)) {
	t.Run("host", func(t *testing.T) {
		state := t.TempDir()
		test(t, folder.Host(files.New(files.Options{State: state})), tree(t))
	})
	t.Run("computer", func(t *testing.T) {
		test(t, computer(t, false), tree(t))
	})
}

// computer is the folder at an executor (old: one from before fs.write.part) joined to a hub.
func computer(t *testing.T, old bool) folder.Folder {
	t.Helper()
	hub := &remote.Hub{Logf: t.Logf}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hub.Serve(w, r, "m1", "pc") }))
	t.Cleanup(srv.Close)
	exe, err := executor.New(executor.Options{URL: "ws" + strings.TrimPrefix(srv.URL, "http"), Token: "tok", State: t.TempDir(), Home: t.TempDir(), Logf: t.Logf, NoWritePart: old})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = exe.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; exe.Close() })
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if hi, ok := hub.Machine("m1").Hello(); ok {
			return folder.Computer(hub.Machine("m1"), hi)
		}
		if time.Now().After(deadline) {
			t.Fatal("no executor")
		}
	}
}

// Stat, Open and List the same here and at a computer; a directory is not a file; nothing at a
// path, a link that leads nowhere too, is IsNotExist.
func TestRead(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, f folder.Folder, dir string) {
		ctx := t.Context()
		if st, err := f.Stat(ctx, filepath.Join(dir, "a.txt")); err != nil || st.Type != "file" || st.Size != 11 || st.Name != "a.txt" {
			t.Errorf("a.txt: %+v %v", st, err)
		}
		if st, err := f.Stat(ctx, filepath.Join(dir, "sub")); err != nil || st.Type != "dir" {
			t.Errorf("sub: %+v %v", st, err)
		}
		for _, name := range []string{"none", "gone"} {
			if _, err := f.Stat(ctx, filepath.Join(dir, name)); !folder.IsNotExist(err) {
				t.Errorf("%s: %v", name, err)
			}
		}
		file, err := f.Open(ctx, filepath.Join(dir, "a.txt"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		st, _ := file.Stat()
		b := make([]byte, 5)
		if n, err := file.ReadAt(b, 6); err != nil || string(b[:n]) != "there" || st.Name() != "a.txt" || st.Size() != 11 {
			t.Errorf("read: %q %v %s %d", b[:n], err, st.Name(), st.Size())
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		if all, _ := io.ReadAll(file); string(all) != "hello there" {
			t.Errorf("read whole: %q", all)
		}
		if _, err := f.Open(ctx, filepath.Join(dir, "sub")); !errors.Is(err, files.ErrNotFile) {
			t.Errorf("open a folder: %v", err)
		}
		l, err := f.List(ctx, dir)
		if err != nil || l.Path != dir || len(l.Entries) != 4 {
			t.Errorf("list: %+v %v", l, err)
		}
	})
}

// The browser's: no dot names in a listing, one asked for read as any (kumo #4740); it writes
// nothing.
func TestBrowser(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, f folder.Folder, dir string) {
		ctx, b := t.Context(), f.Browser()
		l, err := b.List(ctx, dir)
		if err != nil || !l.Open || len(l.Entries) != 3 {
			t.Errorf("list: %+v %v", l, err)
		}
		for _, e := range l.Entries {
			if e.Name == ".hidden" {
				t.Error("a dot file listed")
			}
		}
		if file, err := b.Open(ctx, filepath.Join(dir, ".hidden")); err != nil {
			t.Errorf("a dot file asked for: %v", err)
		} else {
			file.Close()
		}
		if file, err := b.Open(ctx, filepath.Join(dir, "a.txt")); err != nil {
			t.Error(err)
		} else {
			file.Close()
		}
		if err := b.Write(ctx, filepath.Join(dir, "new.txt"), strings.NewReader("x"), 1); err == nil {
			t.Error("the browser wrote")
		}
	})
}

// Write: a new file, whole; never over one; a source that ends early leaves nothing, nor a part.
func TestWrite(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, f folder.Folder, dir string) {
		ctx := t.Context()
		data := bytes.Repeat([]byte("0123456789abcdef"), wire.MaxRead/16+1000) // more than a piece
		p := filepath.Join(dir, "new.bin")
		if err := f.Write(ctx, p, bytes.NewReader(data), int64(len(data))); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(p); sha256.Sum256(got) != sha256.Sum256(data) {
			t.Errorf("written: %d bytes, not the same", len(got))
		}
		if err := f.Write(ctx, filepath.Join(dir, "a.txt"), strings.NewReader("over"), 4); err == nil {
			t.Error("written over a file")
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "hello there" {
			t.Errorf("a.txt: %q", b)
		}
		short := filepath.Join(dir, "short.bin")
		if err := f.Write(ctx, short, strings.NewReader("abc"), 10); err == nil {
			t.Error("a short source written")
		}
		if _, err := os.Stat(short); err == nil {
			t.Error("a short source left a file")
		}
		if m, _ := filepath.Glob(filepath.Join(dir, ".*.part")); len(m) > 0 {
			t.Errorf("parts left: %v", m)
		}
		if m, _ := filepath.Glob(filepath.Join(dir, ".ir-copy-*")); len(m) > 0 {
			t.Errorf("temporary files left: %v", m)
		}
	})
}

// Within holds writes as it holds reads, here and at a computer: a file or a folder in its
// scope, none beside it.
func TestWithinWrites(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, f folder.Folder, dir string) {
		ctx := t.Context()
		sub := filepath.Join(dir, "sub")
		in := f.Within(sub)
		if err := in.Write(ctx, filepath.Join(sub, "w"), strings.NewReader("x"), 1); err != nil {
			t.Fatal(err)
		}
		if err := in.Mkdir(ctx, filepath.Join(sub, "d")); err != nil {
			t.Fatal(err)
		}
		if err := in.Write(ctx, filepath.Join(dir, "w"), strings.NewReader("x"), 1); err == nil {
			t.Error("written beside its scope")
		}
		if err := in.Mkdir(ctx, filepath.Join(dir, "d")); err == nil {
			t.Error("a folder made beside its scope")
		}
		for _, p := range []string{"w", "d"} {
			if _, err := os.Stat(filepath.Join(dir, p)); err == nil {
				t.Errorf("%s beside its scope", p)
			}
		}
	})
}

// This computer's folder holds to the files service's guard: its state directory is denied.
func TestHostGuard(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	f := folder.Host(files.New(files.Options{State: state}))
	os.WriteFile(filepath.Join(state, "secret"), []byte("x"), 0o600)
	if _, err := f.Open(t.Context(), filepath.Join(state, "secret")); !errors.Is(err, pathsafe.ErrDenied) {
		t.Errorf("open in the state directory: %v", err)
	}
	if err := f.Write(t.Context(), filepath.Join(state, "new"), strings.NewReader("x"), 1); !errors.Is(err, pathsafe.ErrDenied) {
		t.Errorf("write in the state directory: %v", err)
	}
	if _, err := f.Open(t.Context(), "relative"); err == nil {
		t.Error("a relative path opened")
	}
}

// An executor from before fs.write.part: a file of at most WriteWhole, in one fs.write; more is
// ErrTooLarge. A computer's errors are ComputerErrors.
func TestComputerOld(t *testing.T) {
	t.Parallel()
	f, dir := computer(t, true), t.TempDir()
	if f.WriteMax() != folder.WriteWhole {
		t.Errorf("WriteMax: %d", f.WriteMax())
	}
	if err := f.Write(t.Context(), filepath.Join(dir, "a"), strings.NewReader("abc"), 3); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a")); string(b) != "abc" {
		t.Errorf("written: %q", b)
	}
	if err := f.Write(t.Context(), filepath.Join(dir, "b"), bytes.NewReader(make([]byte, folder.WriteWhole+1)), folder.WriteWhole+1); !errors.Is(err, files.ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
	if _, err := f.Stat(t.Context(), filepath.Join(dir, "none")); !folder.IsComputer(err) || !folder.IsNotExist(err) {
		t.Errorf("none: %v", err)
	}
}

// A computer's paths as the page writes them and as it does, and the folder each is in.
func TestComputerPaths(t *testing.T) {
	t.Parallel()
	win := &wire.Hello{Sep: `\`, Home: `C:\Users\kumo`}
	unix := &wire.Hello{Sep: "/", Home: "/Users/kumo"}
	for _, c := range []struct {
		hi               *wire.Hello
		page, native, up string
	}{
		{win, "", `C:\Users\kumo`, `C:\Users`},
		{win, "~", `C:\Users\kumo`, `C:\Users`},
		{win, "~/a/b", `C:\Users\kumo\a\b`, `C:\Users\kumo\a`},
		{win, "C:/Users", `C:\Users`, `C:\`},
		{win, "/C/Users", `C:\Users`, `C:\`},
		{win, "/C/", `C:\`, ""},
		{win, "/C", `C:\`, ""},
		{win, "C:", `C:\`, ""},
		{win, "D:/x", `D:\x`, `D:\`},
		{unix, "", "/Users/kumo", "/Users"},
		{unix, "/Users", "/Users", "/"},
		{unix, "/A/b", "/A/b", "/A"},
		{unix, "/", "/", ""},
	} {
		f := folder.Computer(nil, c.hi)
		if n := f.Native(c.page); n != c.native || f.Dir(n) != c.up {
			t.Errorf("%q: %q (up %q), want %q (up %q)", c.page, n, f.Dir(n), c.native, c.up)
		}
	}
	if got := folder.Computer(nil, win).Page(`C:\Users\kumo`); got != "C:/Users/kumo" {
		t.Errorf("page: %q", got)
	}
}
