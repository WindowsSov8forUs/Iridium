package folder

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/pathsafe"
)

// Far is what another Iridium linked here gives of its files, read and written as files here
// are: those in the folders of the groups it shares with this one
// (sessions.Remote, over the sessions connection; it holds them to those itself,
// sessions.PeerFolders), a computer at the Iridium that called an agent's turn, as that one
// serves it to the agent (server's callerFiles).
type Far interface {
	FolderList(ctx context.Context, path string) (api.DirListing, error)
	FolderStat(ctx context.Context, path string) (api.DirEntry, error)
	FolderRead(ctx context.Context, path string, offset, length int64) ([]byte, error)
	FolderWrite(ctx context.Context, path string, r io.Reader, size int64) error
	FolderMkdir(ctx context.Context, path string) error
	FolderCommit(ctx context.Context, path, base string, data []byte) error
}

// farPiece is the most one FolderRead is asked for (sessions.MaxFolderRead).
const farPiece = 4 << 20

// Node is the files another Iridium (app, its app's ID here) shares with this one at its
// computer (its name there, "" its host), through f; roots, its shared folders there as it said
// them. Every one of its paths is whole as it writes them ('/'-separated, or a drive's); it
// resolves ~ itself. As files here are: by the other's rules; its Browser lists no names with a
// dot first and writes nothing.
func Node(app, computer string, f Far, roots []string) Folder {
	return &node{app: app, computer: computer, f: f, roots: roots}
}

type node struct {
	app, computer string
	f             Far
	roots         []string
	scope         []string
	browser       bool // a Browser's: no dot names listed, writes nothing
}

func (n *node) App() string { return n.app }

// Computer is the computer there its files are at, by its name there ("" its host).
func (n *node) Computer() string { return n.computer }

func (n *node) Native(p string) string {
	if p == "" && len(n.roots) > 0 {
		return n.roots[0]
	}
	return p
}

func (n *node) IsAbs(p string) bool {
	return strings.HasPrefix(p, "/") || p == "~" || strings.HasPrefix(p, "~/") || drive(p) || strings.HasPrefix(p, `\\`)
}

func (n *node) Join(dir, name string) string {
	if dir == "" {
		return name
	}
	return strings.TrimRight(dir, `/\`) + "/" + name
}

func (n *node) Roots() []string      { return n.roots }
func (n *node) Page(p string) string { return p }

// Dir is p's parent as the other writes it, "" at a root (/, a drive's, ~).
func (n *node) Dir(p string) string {
	t := strings.TrimRight(p, `/\`)
	i := strings.LastIndexAny(t, `/\`)
	switch {
	case i < 0 || t == "" || len(t) == 2 && drive(t):
		return ""
	case i == 0:
		return p[:1]
	case i == 2 && drive(t):
		return t[:3]
	}
	return t[:i]
}

func (n *node) Browser(scope ...string) Folder {
	return &node{app: n.app, computer: n.computer, f: n.f, roots: n.roots, scope: scope, browser: true}
}

func (n *node) Within(scope ...string) Folder {
	return &node{app: n.app, computer: n.computer, f: n.f, roots: n.roots, scope: scope, browser: n.browser}
}

func (n *node) WriteMax() int64 { return 0 }

func (n *node) Write(ctx context.Context, path string, r io.Reader, size int64) error {
	if n.browser {
		return errReadOnly
	}
	return farErr(n.f.FolderWrite(ctx, path, r, size))
}

func (n *node) Mkdir(ctx context.Context, path string) error {
	if n.browser {
		return errReadOnly
	}
	return farErr(n.f.FolderMkdir(ctx, path))
}

// in: path is within the scope asked here (none: what the other allows).
func (n *node) in(path string) error {
	if len(n.scope) == 0 {
		return nil
	}
	for _, s := range n.scope {
		if pathsafe.Within(path, s) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", pathsafe.ErrOutside, path)
}

// farErr is err as this one's are: nothing there is fs.ErrNotExist.
func farErr(err error) error {
	if errors.Is(err, files.ErrNoRef) && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %w", fs.ErrNotExist, err)
	}
	return err
}

func (n *node) Stat(ctx context.Context, path string) (api.DirEntry, error) {
	if err := n.in(path); err != nil {
		return api.DirEntry{}, err
	}
	e, err := n.f.FolderStat(ctx, path)
	return e, farErr(err)
}

func (n *node) List(ctx context.Context, path string) (api.DirListing, error) {
	if err := n.in(path); err != nil {
		return api.DirListing{}, err
	}
	l, err := n.f.FolderList(ctx, path)
	if err != nil {
		return api.DirListing{}, farErr(err)
	}
	if l.Entries == nil {
		l.Entries = []api.DirEntry{}
	}
	if n.browser {
		l.Entries = slices.DeleteFunc(l.Entries, func(e api.DirEntry) bool { return pathsafe.BrowserHidden(e.Name) })
	}
	// What the other says (one from before writes nothing); a Browser's, none.
	l.ReadOnly = l.ReadOnly || n.browser
	return l, nil
}

func (n *node) Open(ctx context.Context, path string) (File, error) {
	st, err := n.Stat(ctx, path)
	if err != nil {
		return nil, err
	}
	if st.Type != "file" || st.Size < 0 {
		return nil, files.ErrNotFile
	}
	return &farFile{SectionReader: io.NewSectionReader(farReader(ctx, n, path), 0, st.Size), info: remoteInfo{st.Name, st.Size, time.UnixMilli(st.Mtime)}}, nil
}

// farReader reads a file there at any offset, in farPiece calls.
func farReader(ctx context.Context, n *node, path string) *Pieced {
	return NewPieced(func(offset, length int64) ([]byte, error) {
		b, err := n.f.FolderRead(ctx, path, offset, length)
		return b, farErr(err)
	})
}

// Pieced reads a file another Iridium has at any offset, a call there each piece of FarPiece
// (FolderRead, sessions.FileRead). The last piece is kept: reads one after another, each of a
// little (a page's, 32 KB), ask for each piece once.
type Pieced struct {
	read func(offset, length int64) ([]byte, error)
	mu   sync.Mutex
	at   int64
	last []byte
	end  int64 // where the file ends, as a short piece said; -1 not known
}

// NewPieced is a Pieced of read: read(offset, length), at most length bytes from offset, fewer at
// the file's end.
func NewPieced(read func(offset, length int64) ([]byte, error)) *Pieced {
	return &Pieced{read: read, end: -1}
}

// FarPiece is the most one piece of Pieced is (sessions.MaxFolderRead).
const FarPiece = farPiece

func (p *Pieced) ReadAt(dst []byte, offset int64) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	total := 0
	for total < len(dst) {
		at := offset + int64(total)
		if p.end >= 0 && at >= p.end {
			return total, io.EOF
		}
		if at < p.at || at >= p.at+int64(len(p.last)) {
			b, err := p.read(at, farPiece)
			if err != nil {
				return total, err
			}
			p.at, p.last = at, b
			if len(b) < farPiece {
				p.end = at + int64(len(b))
			}
			if len(b) == 0 {
				return total, io.EOF
			}
		}
		total += copy(dst[total:], p.last[at-p.at:])
	}
	return total, nil
}

type farFile struct {
	*io.SectionReader
	info remoteInfo
}

func (f *farFile) Close() error               { return nil }
func (f *farFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *farFile) Pieces() int                { return farPiece }

// drive: p begins with a Windows drive (C:, C:\x, C:/x).
func drive(p string) bool {
	return len(p) >= 2 && p[1] == ':' && (p[0]|0x20 >= 'a' && p[0]|0x20 <= 'z') && (len(p) == 2 || p[2] == '/' || p[2] == '\\')
}

func (n *node) Commit(ctx context.Context, path, base string, data []byte) error {
	if n.browser {
		return errReadOnly
	}
	if err := n.in(path); err != nil {
		return err
	}
	return farErr(n.f.FolderCommit(ctx, path, base, data))
}
