package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/folder"
	"github.com/kumoSleeping/iridium/internal/gate"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/passthrough"
	"github.com/kumoSleeping/iridium/internal/pathsafe"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

// The files of the folders a link shares, as its Iridium (B) reads and writes them over the
// sessions connection (sessions.PeerFolders; docs/node.md "目标"): held at one check
// (linkShares), by the link as it is now, its groups changed since B connected too. B's paths are
// whole ('/' for a separator here too, ~ this one's home): the host's bare, one at a computer
// here <its name>@<node>:<path>, the node B's name for this one or this one's own (its computer
// alone is looked at); its answers' are '/'-separated, a computer's <its name>@<this one's own
// name>:<path>.

// now is B's link as kept now; taken away, one that shares nothing.
func (p linkPeer) now() serverlink.Link {
	if p.s.links != nil {
		if l, ok := p.s.links.Get(p.l.ID); ok {
			return l
		}
	}
	return serverlink.Link{ID: p.l.ID}
}

// share is the place of B's path and the whole path there.
func (p linkPeer) share(path string) (linkShare, string, error) {
	shares, err := p.s.linkShares(p.now())
	if err != nil {
		return linkShare{}, "", err
	}
	name, rest, ok := place.Split(path)
	if !ok {
		name, rest = "", path
	} else if comp, _, at := place.Ref(name); !at {
		return linkShare{}, "", place.Whole(path, place.At(name, p.s.ownName()))
	} else if name = comp; place.IsHost(comp) {
		name = ""
	}
	i := slices.IndexFunc(shares, func(x linkShare) bool { return gate.NameKey(x.name) == gate.NameKey(name) })
	if i < 0 {
		return linkShare{}, "", fmt.Errorf("%w: %s: no folder shared there", fs.ErrNotExist, path)
	}
	x := shares[i]
	if x.fold == nil {
		return linkShare{}, "", fmt.Errorf("%w: %s", errOffline, p.s.offlineText(name))
	}
	rest = x.fold.Native(rest)
	if !x.fold.IsAbs(rest) {
		return linkShare{}, "", fmt.Errorf("%w: %q: a whole path", session.ErrBadRequest, path)
	}
	return x, rest, nil
}

// out is path there as answered to B (which names this one its own way: nodeAt there).
func (x linkShare) out(path string) string {
	if x.name == "" {
		return filepath.ToSlash(path)
	}
	return place.Join(x.at, x.fold.Page(path))
}

// at is the folder B reads and writes and path as a whole path there.
func (p linkPeer) at(_ context.Context, path string) (folder.Folder, string, error) {
	x, path, err := p.share(path)
	if err != nil {
		return nil, "", err
	}
	return x.fold, path, nil
}

// wire is the folders B reads and writes, its errors made those of this Iridium's own.
func (p linkPeer) wire() folderWire {
	return folderWire{func(ctx context.Context, path string) (folder.Folder, string, error) {
		fold, path, err := p.at(ctx, path)
		return farFolder{fold}, path, err
	}}
}

// Folders: the shared groups' folders.
func (p linkPeer) Folders(ctx context.Context) ([]string, error) {
	shares, err := p.s.linkShares(p.now())
	if err != nil {
		return []string{}, nil
	}
	out := []string{}
	for _, x := range shares {
		for _, d := range x.dirs {
			if x.fold == nil {
				out = append(out, x.at+":"+d)
			} else {
				out = append(out, x.out(d))
			}
		}
	}
	return out, nil
}

// FolderList: one level of a shared folder as files here are listed (names with a dot first
// too), or of one above it, the names on the way to the shared ones alone (the file browser's).
func (p linkPeer) FolderList(ctx context.Context, path string) (api.DirListing, error) {
	x, at, err := p.share(path)
	if err != nil {
		return api.DirListing{}, err
	}
	l, err := p.wire().FolderList(ctx, path)
	if errors.Is(err, pathsafe.ErrOutside) || wire.IsCode(err, wire.CodeDenied) {
		if l, err = x.browse.List(ctx, at); err == nil {
			l.ReadOnly = true
		}
	}
	if err != nil {
		return api.DirListing{}, linkErr(err)
	}
	l.Path = x.out(l.Path)
	return l, nil
}

// FolderStat: what is at path, in a shared folder.
func (p linkPeer) FolderStat(ctx context.Context, path string) (api.DirEntry, error) {
	return p.wire().FolderStat(ctx, path)
}

// FolderRead: a piece of a file in a shared folder.
func (p linkPeer) FolderRead(ctx context.Context, path string, offset, length int64) ([]byte, error) {
	return p.wire().FolderRead(ctx, path, offset, length)
}

// FolderMkdir: a folder made in a shared one.
func (p linkPeer) FolderMkdir(ctx context.Context, path string) error {
	return p.wire().FolderMkdir(ctx, path)
}

// linkWriteIdle is how long a file B writes waits for its next piece before it is given up.
var linkWriteIdle = 2 * time.Minute

// linkWrite is a file B is writing here (FolderWritePart): its bytes go to folderWire's
// FolderWrite as they come, through pw.
type linkWrite struct {
	mu       sync.Mutex // a piece at a time
	pw       *io.PipeWriter
	at, size int64
	done     chan error // FolderWrite's answer
	idle     *time.Timer
}

// FolderWritePart: a piece of a new file in a shared folder. The first begins its FolderWrite
// (folderWire's, as one here is written), fed each piece as it comes; the last answers as it
// ends. One left linkWriteIdle is given up: nothing at path.
func (p linkPeer) FolderWritePart(ctx context.Context, path, write string, size, offset int64, data []byte) error {
	if write == "" || size < 0 || offset < 0 || offset+int64(len(data)) > size || len(data) > sessions.MaxFolderRead {
		return fmt.Errorf("%w: a piece of a file: its write, size, offset, at most %d bytes", session.ErrBadRequest, sessions.MaxFolderRead)
	}
	key := p.l.ID + "/" + write
	var w *linkWrite
	if offset == 0 {
		pr, pw := io.Pipe()
		w = &linkWrite{pw: pw, size: size, done: make(chan error, 1)}
		w.idle = time.AfterFunc(linkWriteIdle, func() {
			p.s.linkWrites.CompareAndDelete(key, w)
			pw.CloseWithError(errors.New("given up: no piece came"))
		})
		if _, there := p.s.linkWrites.LoadOrStore(key, w); there {
			w.idle.Stop()
			return fmt.Errorf("%w: write %s begun already", session.ErrBadRequest, write)
		}
		wctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		go func() {
			defer cancel()
			err := p.wire().FolderWrite(wctx, path, pr, size)
			pr.CloseWithError(cmp.Or(err, io.ErrClosedPipe))
			w.done <- err
		}()
	} else if v, ok := p.s.linkWrites.Load(key); ok {
		w = v.(*linkWrite)
	} else {
		return fmt.Errorf("%w: no write %s here", session.ErrBadRequest, write)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if offset != w.at || size != w.size {
		return fmt.Errorf("%w: write %s: at %d of %d, not %d of %d", session.ErrBadRequest, write, w.at, w.size, offset, size)
	}
	w.idle.Reset(linkWriteIdle)
	end := func(err error) error {
		w.idle.Stop()
		p.s.linkWrites.CompareAndDelete(key, w)
		return err
	}
	if _, err := w.pw.Write(data); err != nil {
		w.pw.CloseWithError(err)
		return end(linkErr(cmp.Or(<-w.done, err)))
	}
	if w.at += int64(len(data)); w.at < size {
		return nil
	}
	w.pw.Close()
	return end(linkErr(<-w.done))
}

// farFolder is a folder here as B is answered of it: its errors made those of this Iridium's own
// (a computer's codes of its kind: nothing there, one there, refused), which cross the wire.
type farFolder struct{ folder.Folder }

func (f farFolder) Stat(ctx context.Context, path string) (api.DirEntry, error) {
	e, err := f.Folder.Stat(ctx, path)
	return e, linkErr(err)
}

func (f farFolder) Open(ctx context.Context, path string) (folder.File, error) {
	r, err := f.Folder.Open(ctx, path)
	return r, linkErr(err)
}

func (f farFolder) List(ctx context.Context, path string) (api.DirListing, error) {
	l, err := f.Folder.List(ctx, path)
	return l, linkErr(err)
}

func (f farFolder) Write(ctx context.Context, path string, r io.Reader, size int64) error {
	return linkErr(f.Folder.Write(ctx, path, r, size))
}

func (f farFolder) Mkdir(ctx context.Context, path string) error {
	return linkErr(f.Folder.Mkdir(ctx, path))
}

// linkErr is err, a computer's here, as one of this Iridium's own: its kind kept over the wire.
func linkErr(err error) error {
	switch {
	case err == nil || !folder.IsComputer(err):
		return err
	case wire.IsCode(err, wire.CodeNotFound):
		return fmt.Errorf("%w: %w", fs.ErrNotExist, err)
	case wire.IsCode(err, wire.CodeExists):
		return fmt.Errorf("%w: %w", fs.ErrExist, err)
	case wire.IsCode(err, wire.CodeDenied), wire.IsCode(err, wire.CodeNoPermission):
		return fmt.Errorf("%w: %w", pathsafe.ErrDenied, err)
	}
	return err
}

// folderWire is a folder served over the wire, the one server of it: at resolves a path asked to
// a folder and the whole path there. Behind linkPeer (the folders a link shares, read over the
// sessions connection: linkShares') and the file routes an agent another Iridium runs reaches the
// computers here by (overWire: placeFolder's, as for that agent; its callerFiles there).
type folderWire struct {
	at func(ctx context.Context, path string) (folder.Folder, string, error)
}

func (x folderWire) FolderList(ctx context.Context, path string) (api.DirListing, error) {
	fold, path, err := x.at(ctx, path)
	if err != nil {
		return api.DirListing{}, err
	}
	return fold.List(ctx, path)
}

func (x folderWire) FolderStat(ctx context.Context, path string) (api.DirEntry, error) {
	fold, path, err := x.at(ctx, path)
	if err != nil {
		return api.DirEntry{}, err
	}
	return fold.Stat(ctx, path)
}

// FolderRead: length bytes (at most sessions.MaxFolderRead) of the file at path from offset,
// fewer at its end.
func (x folderWire) FolderRead(ctx context.Context, path string, offset, length int64) ([]byte, error) {
	if offset < 0 || length < 0 {
		return nil, fmt.Errorf("%w: offset, length: not below 0", session.ErrBadRequest)
	}
	fold, path, err := x.at(ctx, path)
	if err != nil {
		return nil, err
	}
	f, err := fold.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := make([]byte, min(length, sessions.MaxFolderRead))
	n, err := f.ReadAt(b, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return b[:n], nil
}

// FolderWrite: a new file at path of r's size bytes, never over one (folder.Folder's Write).
func (x folderWire) FolderWrite(ctx context.Context, path string, r io.Reader, size int64) error {
	if size < 0 {
		return fmt.Errorf("%w: size: not below 0", session.ErrBadRequest)
	}
	fold, path, err := x.at(ctx, path)
	if err != nil {
		return err
	}
	if most := fold.WriteMax(); most > 0 && size > most {
		return fmt.Errorf("%w: %d bytes: to that computer at most %d (its Iridium is older)", files.ErrTooLarge, size, most)
	}
	return fold.Write(ctx, path, r, size)
}

// FolderMkdir: a folder made at path, its parent there.
func (x folderWire) FolderMkdir(ctx context.Context, path string) error {
	fold, path, err := x.at(ctx, path)
	if err != nil {
		return err
	}
	return fold.Mkdir(ctx, path)
}

// overWire is GET files/stat, GET files/read?offset&length, PUT files/write?size (the body) and
// POST files/mkdir, each ?path a place: the folder over the wire on HTTP, its places as for the
// caller (placeFolder).
func (s *Server) overWire(w http.ResponseWriter, r *http.Request) {
	q, ctx, c := r.URL.Query(), r.Context(), callerOf(r)
	x := folderWire{func(ctx context.Context, p string) (folder.Folder, string, error) { return s.placeFolder(ctx, c, p) }}
	num := func(k string) int64 {
		n, err := strconv.ParseInt(q.Get(k), 10, 64)
		if err != nil {
			return -1
		}
		return n
	}
	var err error
	switch p := q.Get("path"); path.Base(r.URL.Path) {
	case "stat":
		var e api.DirEntry
		if e, err = x.FolderStat(ctx, p); err == nil {
			reply(w, http.StatusOK, e)
			return
		}
	case "read":
		var b []byte
		if b, err = x.FolderRead(ctx, p, num("offset"), num("length")); err == nil {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(b)
			return
		}
	case "commit":
		fold, name := s.folderPlace(w, r, p)
		if fold == nil {
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, sessions.MaxFolderRead))
		if err != nil {
			fail(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		}
		if s.commitFile(w, r, fold, name, q.Get("base"), data) {
			w.WriteHeader(http.StatusNoContent)
		}
		return
	case "write":
		if err = x.FolderWrite(ctx, p, r.Body, num("size")); err == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	case "mkdir":
		if err = x.FolderMkdir(ctx, p); err == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	s.folderFault(w, err)
}

// linkCwd is folder dir, which B asks a session of it opened in (sessions.Open's Cwd): a folder
// in a shared one here (not at a computer), as a whole path here.
func (p linkPeer) linkCwd(ctx context.Context, dir string) (string, error) {
	x, path, err := p.share(dir)
	if err != nil {
		return "", fmt.Errorf("%w: cwd %q: not in a folder shared with it (%v)", session.ErrBadRequest, dir, err)
	}
	// An agent runs on this Iridium's own computer (api.NewSession's Computer).
	if x.name != "" {
		return "", fmt.Errorf("%w: cwd %q: a folder at a computer here; an agent runs on this Iridium's own", session.ErrBadRequest, dir)
	}
	fold := x.fold
	st, err := fold.Stat(ctx, path)
	if err != nil {
		return "", fmt.Errorf("%w: cwd %q: not in a folder shared with it (%v)", session.ErrBadRequest, dir, err)
	}
	if st.Type != "dir" {
		return "", fmt.Errorf("%w: cwd %q: no folder", session.ErrBadRequest, dir)
	}
	return path, nil
}

func (p linkPeer) FolderCommit(ctx context.Context, path, base string, data []byte) error {
	fold, path, err := p.at(ctx, path)
	if err != nil {
		return err
	}
	err = fold.Commit(ctx, path, base, data)
	if errors.Is(err, passthrough.ErrChanged) {
		return fs.ErrExist
	}
	return linkErr(err)
}
