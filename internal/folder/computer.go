package folder

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// WriteWhole is the most Write puts at a computer whose executor writes no file in pieces (one
// from before wire.CapWritePart): in one fs.write, its frame within wire.MaxFrame in base64.
const WriteWhole = 4 << 20

// Computer is the files at computer m (connected, its hello hi), through its executor, which
// holds them to its own roots.
func Computer(m *remote.Machine, hi *wire.Hello) Folder { return &computer{m: m, hi: hi} }

type computer struct {
	m       *remote.Machine
	hi      *wire.Hello
	browser bool
	scope   []string
}

func (c *computer) App() string                  { return c.m.ID() }
func (c *computer) Native(p string) string       { return NativePath(c.hi, p) }
func (c *computer) IsAbs(p string) bool          { return remote.IsAbs(c.hi.Sep, p) }
func (c *computer) Join(dir, name string) string { return remote.Join(c.hi.Sep, dir, name) }
func (c *computer) Roots() []string              { return c.hi.Roots }
func (c *computer) Page(p string) string         { return PagePath(c.hi, p) }

// Dir is p's parent there, "" at a root (/, a drive's).
func (c *computer) Dir(p string) string {
	sep := c.hi.Sep
	t := strings.TrimSuffix(p, sep)
	i := strings.LastIndex(t, sep)
	switch {
	case i < 0 || t == "" || sep == `\` && len(t) == 2 && t[1] == ':':
		return ""
	case i == 0:
		return sep
	case sep == `\` && i == 2 && t[1] == ':':
		return t[:3]
	}
	return t[:i]
}

func (c *computer) Browser(scope ...string) Folder {
	return &computer{m: c.m, hi: c.hi, browser: true, scope: scope}
}

func (c *computer) Within(scope ...string) Folder {
	return &computer{m: c.m, hi: c.hi, browser: c.browser, scope: scope}
}

func (c *computer) WriteMax() int64 {
	if c.m.Has(wire.CapWritePart) {
		return 0
	}
	return WriteWhole
}

func (c *computer) Mkdir(ctx context.Context, path string) error {
	if err := c.writes(); err != nil {
		return err
	}
	return c.call(ctx, "fs.mkdir", wire.PathParams{Path: path, Scope: c.scope}, nil)
}

// writes: c may write, held to its scope where it has one (wire.CapWriteScope).
func (c *computer) writes() error {
	switch {
	case c.browser:
		return errReadOnly
	case len(c.scope) > 0 && !c.m.Has(wire.CapWriteScope):
		return &ComputerError{&wire.Error{Code: wire.CodeUnsupported, Message: "that computer's ir is older: it writes nothing held to folders"}}
	}
	return nil
}

// call is method there (its .browser form for a Browser folder, within BrowseTimeout).
func (c *computer) call(ctx context.Context, method string, params, out any) error {
	if c.browser {
		method += ".browser"
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, BrowseTimeout)
		defer cancel()
	}
	if err := c.m.Call(ctx, method, params, out); err != nil {
		return &ComputerError{err}
	}
	return nil
}

func (c *computer) Stat(ctx context.Context, path string) (api.DirEntry, error) {
	var st wire.Stat
	if err := c.call(ctx, "fs.stat", wire.StatParams{Path: path, Scope: c.scope}, &st); err != nil {
		return api.DirEntry{}, err
	}
	return api.DirEntry{Name: remote.Base(c.hi.Sep, path), Size: st.Size, Mtime: st.Mtime, Type: st.Type}, nil
}

func (c *computer) Open(ctx context.Context, path string) (File, error) {
	st, err := c.Stat(ctx, path)
	if err != nil {
		return nil, err
	}
	if st.Type != "file" || st.Size < 0 {
		return nil, files.ErrNotFile
	}
	at := remoteReader{ctx: ctx, c: c, path: path}
	return &remoteFile{SectionReader: io.NewSectionReader(at, 0, st.Size), info: remoteInfo{st.Name, st.Size, time.UnixMilli(st.Mtime)}}, nil
}

func (c *computer) List(ctx context.Context, path string) (api.DirListing, error) {
	if !c.browser {
		var out wire.ListReply
		if err := c.call(ctx, "fs.list", wire.PathParams{Path: path, Scope: c.scope}, &out); err != nil {
			return api.DirListing{}, err
		}
		return listing(path, out.Entries), nil
	}
	// Older executors omit Open and return a listing only for open directories.
	out := wire.BrowseReply{Open: true}
	if err := c.call(ctx, "fs.list", wire.PathParams{Path: path, Scope: c.scope}, &out); err != nil {
		return api.DirListing{}, err
	}
	l := listing(PagePath(c.hi, path), out.Entries)
	l.Open = out.Open
	return l, nil
}

func listing(path string, ents []wire.Entry) api.DirListing {
	l := api.DirListing{Path: path, Entries: make([]api.DirEntry, 0, len(ents)), Open: true}
	for _, e := range ents {
		l.Entries = append(l.Entries, api.DirEntry(e))
	}
	return l
}

// Write sends r in wire.MaxRead pieces to a part beside path, put there once whole and its
// sha256 checked (wire.CapWritePart); given up or cut off, the part is dropped. A piece is sent
// whole whatever ctx does: a write cut off midway closes the executor's connection (and every
// session over it); ctx done ends it between pieces. An executor from before: the whole file in
// one fs.write, of at most WriteWhole.
func (c *computer) Write(ctx context.Context, path string, r io.Reader, size int64) (err error) {
	if err := c.writes(); err != nil {
		return err
	}
	// As a piece is: never cut off midway.
	settle := func(f func(context.Context) error) error {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if err := f(ctx); err != nil {
			return &ComputerError{err}
		}
		return nil
	}
	r = exactly(r, size)
	if !c.m.Has(wire.CapWritePart) {
		if size > WriteWhole {
			return files.ErrTooLarge
		}
		data, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		return settle(func(ctx context.Context) error { return c.m.WriteFile(ctx, path, data, false, c.scope...) })
	}
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	upload := hex.EncodeToString(raw)
	defer func() {
		if err != nil {
			// Its part goes, whatever ctx.
			c2, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = c.m.WriteDrop(c2, path, upload)
			cancel()
		}
	}()
	h := sha256.New()
	buf := make([]byte, piece(size))
	var at int64
	for {
		n, rerr := io.ReadFull(r, buf)
		if n > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			p := buf[:n]
			if err := settle(func(ctx context.Context) error { return c.m.WritePart(ctx, path, upload, at, p, c.scope...) }); err != nil {
				return err
			}
			h.Write(p)
			at += int64(n)
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	sum := hex.EncodeToString(h.Sum(nil))
	return settle(func(ctx context.Context) error { return c.m.WriteDone(ctx, path, upload, sum, false, c.scope...) })
}

// remoteReader reads a file there at any offset, in wire.MaxRead calls.
type remoteReader struct {
	ctx  context.Context
	c    *computer
	path string
}

func (f remoteReader) ReadAt(dst []byte, offset int64) (int, error) {
	total := 0
	for total < len(dst) {
		chunk := dst[total : total+min(len(dst)-total, wire.MaxRead)]
		var reply wire.ReadReply
		params := wire.ReadParams{Path: f.path, Offset: offset + int64(total), Length: int64(len(chunk)), Scope: f.c.scope}
		if err := f.c.call(f.ctx, "fs.read", params, &reply); err != nil {
			return total, err
		}
		n := copy(chunk, reply.Data)
		total += n
		if n < len(chunk) {
			return total, io.ErrUnexpectedEOF
		}
	}
	return total, nil
}

type remoteFile struct {
	*io.SectionReader
	info remoteInfo
}

func (f *remoteFile) Close() error               { return nil }
func (f *remoteFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *remoteFile) Pieces() int                { return wire.MaxRead }

// remoteInfo is a regular file there as fs.FileInfo.
type remoteInfo struct {
	name  string
	size  int64
	mtime time.Time
}

func (i remoteInfo) Name() string       { return i.name }
func (i remoteInfo) Size() int64        { return i.size }
func (i remoteInfo) Mode() fs.FileMode  { return 0o644 }
func (i remoteInfo) ModTime() time.Time { return i.mtime }
func (i remoteInfo) IsDir() bool        { return false }
func (i remoteInfo) Sys() any           { return nil }

// NativePath is page path p as the computer writes it: its separator, ~ (and "") for its home,
// a bare drive its root.
func NativePath(hi *wire.Hello, p string) string {
	return remote.Native(hi.Sep, hi.Home, p)
}

// PagePath is the computer's path p as the page writes it: '/'-separated.
func PagePath(hi *wire.Hello, p string) string {
	if hi.Sep == `\` {
		return strings.ReplaceAll(p, `\`, "/")
	}
	return p
}

func (c *computer) Commit(ctx context.Context, path, base string, data []byte) error {
	if err := c.writes(); err != nil {
		return err
	}
	return c.call(ctx, "fs.commit", wire.CommitParams{Path: path, Base: base, Data: data, Scope: c.scope}, nil)
}
