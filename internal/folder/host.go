package folder

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/passthrough"
	"github.com/kumoSleeping/iridium/internal/remote"
)

// Host is this computer's files, every path through the files service's guard.
func Host(fs *files.Service) Folder { return host{fs: fs} }

type host struct {
	fs      *files.Service
	browser bool
	scope   []string
}

func (host) App() string { return "" }

func (host) Native(p string) string {
	if p != "" {
		home, _ := os.UserHomeDir()
		if home != "" || (p != "~" && !strings.HasPrefix(p, "~/")) {
			p = remote.Native(string(filepath.Separator), home, p)
		}
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return p
}

func (host) IsAbs(p string) bool          { return filepath.IsAbs(p) }
func (host) Join(dir, name string) string { return filepath.Join(dir, name) }
func (host) Roots() []string              { return nil }
func (host) Page(p string) string         { return p }
func (host) WriteMax() int64              { return 0 }

func (host) Dir(p string) string {
	if d := filepath.Dir(p); d != p {
		return d
	}
	return ""
}

func (h host) Browser(scope ...string) Folder {
	return host{fs: h.fs, browser: true, scope: scope}
}

func (h host) Within(scope ...string) Folder {
	return host{fs: h.fs, browser: h.browser, scope: scope}
}

// real is path as the guard lets it be used (a dot name on the way too, kumo #4740: what none
// may use is the guard's): symlinks resolved.
func (h host) real(path string) (string, error) {
	return h.fs.Guarded(path, h.scope...)
}

func (h host) Stat(_ context.Context, path string) (api.DirEntry, error) {
	p, err := h.real(path)
	if err != nil {
		return api.DirEntry{}, err
	}
	st, err := os.Stat(p)
	if err != nil {
		return api.DirEntry{}, err
	}
	return files.Entry(filepath.Base(path), st), nil
}

func (h host) Open(_ context.Context, path string) (File, error) {
	p, err := h.real(path)
	if err != nil {
		return nil, err
	}
	// Stat before opening so a named pipe cannot block, then the open file again.
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, files.ErrNotFile
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	if st, err = f.Stat(); err != nil || !st.Mode().IsRegular() {
		f.Close()
		if err == nil {
			err = files.ErrNotFile
		}
		return nil, err
	}
	return f, nil
}

func (h host) List(_ context.Context, path string) (api.DirListing, error) {
	if h.browser {
		return h.fs.Browse(path, h.scope...)
	}
	return h.fs.List(path, h.scope...)
}

func (h host) Write(_ context.Context, path string, r io.Reader, size int64) error {
	if h.browser {
		return errReadOnly
	}
	p, err := h.fs.Guarded(path, h.scope...)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".ir-copy-*")
	if err != nil {
		return err
	}
	defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
	// A computer's file is read best in its pieces: neither side's own small buffer.
	if _, err := io.CopyBuffer(struct{ io.Writer }{tmp}, exactly(r, size), make([]byte, piece(size))); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Link(tmp.Name(), p) // never over a file
}

func (h host) Mkdir(_ context.Context, path string) error {
	if h.browser {
		return errReadOnly
	}
	p, err := h.fs.Guarded(path, h.scope...)
	if err != nil {
		return err
	}
	return os.Mkdir(p, 0o755)
}

func (h host) Commit(ctx context.Context, path, base string, data []byte) error {
	if h.browser {
		return errReadOnly
	}
	p, err := h.real(path)
	if err != nil {
		return err
	}
	return passthrough.Commit(p, base, data)
}
