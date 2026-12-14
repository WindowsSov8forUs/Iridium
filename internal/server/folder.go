package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/folder"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

var errNoExecutors = errors.New("no executors here")

// folder is the files at place at for c: this computer's (placeHere), a connected computer's
// through its executor, another Iridium's linked here (what it shares, at its host or a computer
// there) over the sessions connection, a computer of the Iridium that called c's turn over its
// file routes (callerFiles). The one place that tells them apart.
func (s *Server) folder(ctx context.Context, c caller, at placeAt) (folder.Folder, error) {
	switch at.Kind {
	case placeHere:
		return s.localFolder("")
	case placeNode:
		return s.nodeFolder(ctx, at.ID, at.Computer)
	case placeCaller:
		ir := s.calledAt(c)
		return folder.Node(at.ID, "", callerFiles{s: s, ir: ir, session: c.session, name: at.ID}, nil), nil
	}
	return s.localFolder(at.ID)
}

// localFolder is the files at a place of this Iridium's own by its app ID: "" this computer's,
// else a connected computer's through its executor.
func (s *Server) localFolder(id string) (folder.Folder, error) {
	if id == "" {
		return folder.Host(s.files), nil
	}
	if s.Remote == nil {
		return nil, errNoExecutors
	}
	mc := s.Remote.Find(id)
	if mc == nil {
		return nil, fmt.Errorf("%w: %s", errOffline, s.offlineText(id))
	}
	hi, ok := mc.Hello()
	if !ok {
		return nil, fmt.Errorf("%w: %s", errOffline, s.offlineText(id))
	}
	return folder.Computer(mc, hi), nil
}

// nodeFolder is the files node (another Iridium linked here, its app ID) shares with this one at
// its computer (its name there, "" its host): those of the folders of the groups it shares
// (docs/node.md "目标"), as it says them now.
func (s *Server) nodeFolder(ctx context.Context, node, computer string) (folder.Folder, error) {
	rm := s.far.Remote(node)
	if !rm.Online() {
		return nil, fmt.Errorf("%w: %s", errOffline, s.nodeName(node))
	}
	ctx, cancel := context.WithTimeout(ctx, folder.BrowseTimeout)
	defer cancel()
	roots, err := rm.Folders(ctx)
	if errors.Is(err, sessions.ErrOlder) {
		return nil, fmt.Errorf("%w: %s is of an older version, which shares no folder this way", errOffline, s.nodeName(node))
	}
	if err != nil {
		return nil, err
	}
	f := nodeAt{rm, ""}
	if computer != "" {
		f.pre = place.At(computer, s.nodeName(node))
	}
	var at []string
	for _, r := range roots {
		if p, ok := f.in(r); ok {
			at = append(at, p)
		}
	}
	return folder.Node(node, computer, f, at), nil
}

// nodeAt is another Iridium's files at one place there, its paths bare here: its host's as they
// cross, a computer's written whole on the wire (pre, <computer>@<node>; that Iridium takes the
// computer alone and answers <computer>@<its own name>:<path>, linkPeer.share).
type nodeAt struct {
	folder.Far
	pre string
}

// on is path here as it crosses.
func (n nodeAt) on(path string) string {
	if n.pre == "" {
		return path
	}
	return place.Join(n.pre, path)
}

// in is path, as that Iridium answers it, here: ok, it is at this place.
func (n nodeAt) in(path string) (string, bool) {
	name, rest, whole := place.Split(path)
	if n.pre == "" {
		return path, !whole
	}
	if !whole {
		return "", false
	}
	comp, _, _ := place.Ref(name)
	want, _, _ := place.Ref(n.pre)
	return rest, gate.NameKey(comp) == gate.NameKey(want)
}

func (n nodeAt) FolderList(ctx context.Context, path string) (api.DirListing, error) {
	l, err := n.Far.FolderList(ctx, n.on(path))
	if p, ok := n.in(l.Path); ok {
		l.Path = p
	}
	return l, err
}
func (n nodeAt) FolderStat(ctx context.Context, path string) (api.DirEntry, error) {
	return n.Far.FolderStat(ctx, n.on(path))
}
func (n nodeAt) FolderRead(ctx context.Context, path string, offset, length int64) ([]byte, error) {
	return n.Far.FolderRead(ctx, n.on(path), offset, length)
}
func (n nodeAt) FolderWrite(ctx context.Context, path string, r io.Reader, size int64) error {
	return n.Far.FolderWrite(ctx, n.on(path), r, size)
}
func (n nodeAt) FolderMkdir(ctx context.Context, path string) error {
	return n.Far.FolderMkdir(ctx, n.on(path))
}

// folderFor is the folder at place at for c, one c may use: one at the Iridium that called c's
// turn as that one says (as the person its turn is for); here as usesComputer says (another
// node's, one not a guest), but c's own place (own: it is there).
func (s *Server) folderFor(ctx context.Context, c caller, at placeAt, own bool) (folder.Folder, error) {
	if at.Kind != placeCaller && !(own && at.ID == s.ownPlace(c)) {
		if err := s.usesComputer(c, cmp.Or(at.ID, gate.HostID)); err != nil {
			return nil, err
		}
	}
	return s.folder(ctx, c, at)
}

// folderAt is folderFor's folder at place at for the request's caller; it has answered when nil.
func (s *Server) folderAt(w http.ResponseWriter, r *http.Request, at placeAt) folder.Folder {
	fold, err := s.folderFor(r.Context(), callerOf(r), at, false)
	if err != nil {
		s.folderFault(w, err)
	}
	return fold
}

// placeFolder is the folder at c's place and the whole path there (pathAt): path as written
// (<computer>@<node>:<path>).
func (s *Server) placeFolder(ctx context.Context, c caller, path string) (folder.Folder, string, error) {
	at, p, err := s.placeOf(c, path)
	if err != nil {
		return nil, "", err
	}
	fold, err := s.folderFor(ctx, c, at, false)
	if err != nil {
		return nil, "", err
	}
	p, err = s.pathAt(c, fold, p)
	return fold, p, err
}

// folderPlace is placeFolder for a request; it has answered when the folder is nil.
func (s *Server) folderPlace(w http.ResponseWriter, r *http.Request, path string) (folder.Folder, string) {
	fold, p, err := s.placeFolder(r.Context(), callerOf(r), path)
	if err != nil {
		s.folderFault(w, err)
		return nil, ""
	}
	return fold, p
}

// pathAt is p as a whole path at fold (<computer>@<node>:p too, fold's): ~ and ~/… its home, a
// relative one from the caller's session's folder when that runs at fold, else from its home
// (kumo, #4457).
func (s *Server) pathAt(c caller, fold folder.Folder, p string) (string, error) {
	if name, path, ok := place.Split(p); ok {
		at, err := s.placeID(c, name)
		switch {
		case err != nil:
			return "", err
		case at.ID != fold.App() || gate.NameKey(at.Computer) != gate.NameKey(folderComputer(fold)):
			return "", fmt.Errorf("%w: %s is at %s, not here", session.ErrBadRequest, p, name)
		}
		p = path
	}
	p = fold.Native(p)
	if fold.IsAbs(p) {
		return p, nil
	}
	if bm, cwd, ok := s.base(c); ok && bm == fold.App() {
		return fold.Join(cwd, p), nil
	}
	if p == "" || p == "." {
		p = "~"
	} else {
		p = fold.Native("~/" + p)
	}
	if p = fold.Native(p); fold.IsAbs(p) {
		return p, nil
	}
	return "", errWhole(p)
}

// placeOut is path at fold as an answer to c writes it: whole (placePrefix; at another Iridium's
// computer <computer>@<node>), so that what is answered is asked again as it is.
func (s *Server) placeOut(c caller, fold folder.Folder, path string) string {
	if path == "" {
		return path
	}
	if comp := folderComputer(fold); comp != "" {
		return place.Join(place.At(comp, s.nodeName(fold.App())), path)
	}
	return place.Format(place.Place{App: fold.App(), Path: path}, s.placePrefix)
}

// folderComputer is the computer at another Iridium fold is at, by its name there ("" none: its
// host, or not another Iridium's; folder.Node).
func folderComputer(fold folder.Folder) string {
	if n, ok := fold.(interface{ Computer() string }); ok {
		return n.Computer()
	}
	return ""
}

// placePrefix is how a place at app id is prefixed (place.Format): "" this node's host
// host@<its name>, a node's host@<its name>, a computer here <its name>@<this node>; else id as
// it is (a place at the Iridium that called a turn: <computer>@<node>).
func (s *Server) placePrefix(id string) string {
	if id == "" {
		return place.At("", s.ownName())
	}
	if info, ok := s.gate().Endpoint(id); ok {
		if isNode(info) {
			return place.At("", cmp.Or(info.Name, id))
		}
		return place.At(cmp.Or(info.Name, id), s.ownName())
	}
	return id
}

// folderError answers a Folder's error: a computer's as remoteFileError, this one's as fileError.
func (s *Server) folderError(w http.ResponseWriter, err error) {
	if callerRefused(w, err) {
		return
	}
	if folder.IsComputer(err) {
		s.remoteFileError(w, err)
		return
	}
	s.fileError(w, err)
}

// readAll is the file at path in fold, read up to a byte past limit.
func readAll(ctx context.Context, fold folder.Folder, path string, limit int64) ([]byte, error) {
	f, err := fold.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit+1))
}

func (n nodeAt) FolderCommit(ctx context.Context, path, base string, data []byte) error {
	return n.Far.FolderCommit(ctx, n.on(path), base, data)
}
