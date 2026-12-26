package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/folder"
	"github.com/kumoSleeping/iridium/internal/pathsafe"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// The folder picker (docs/api.md "文件夹组和目录"): here, at a computer, at another Iridium linked
// here, one way over the place's folder.Folder; what differs is the place's own (its guard, its
// executor's roots, what it shares) and the picker's roots here (pickerRoots).

// folders is GET /v1/internal/folders?path=: the subfolders of a folder, path a place
// (<computer>@<node>:<path>). Folders only,
// none hidden (a dot first), a link only when it leads to a folder the place lets be read
// (its guard and the picker's roots on where it leads), sorted by name; parent, the folder above
// when the picker may go there ("" at its top).
func (s *Server) folders(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	fold, path := s.pickerAt(w, r, q.Get("path"))
	if fold == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), folder.BrowseTimeout)
	defer cancel()
	l, err := fold.List(ctx, path)
	if err != nil {
		s.pickerError(w, r, err)
		return
	}
	c := callerOf(r)
	out := api.Folders{NavigationOnly: !l.Open, Path: s.placeOut(c, fold, fold.Page(l.Path)), Folders: pickFolders(ctx, fold, l)}
	if up := fold.Dir(l.Path); place.IsDrive(l.Path) {
		out.Parent = s.placeOut(c, fold, cmp.Or(fold.Page(up), "/"))
	} else if up != "" {
		if st, err := fold.Stat(ctx, up); err == nil && st.Type == "dir" {
			out.Parent = s.placeOut(c, fold, fold.Page(up))
		}
	}
	reply(w, http.StatusOK, out)
}

// pickerAt is the folder at a request's place as the picker goes in it, and the whole path there;
// it has answered when the folder is nil. Its caller one not a guest, or the computer's owner
// (usesComputer). Held within the picker's roots where there are any, the first its home ("",
// ~, ~/…); elsewhere "" is the place's home (a computer's) or first shared folder (another
// Iridium's).
func (s *Server) pickerAt(w http.ResponseWriter, r *http.Request, path string) (folder.Folder, string) {
	c := callerOf(r)
	at, p, err := s.placeOf(c, path)
	if err != nil {
		s.error(w, r, err)
		return nil, ""
	}
	fold := s.folderAt(w, r, at)
	if fold == nil || !s.pickerCaller(w, r, c, fold) {
		return nil, ""
	}
	roots, err := s.pickerRoots(fold)
	if err != nil {
		s.error(w, r, err)
		return nil, ""
	}
	if len(roots) > 0 {
		fold = fold.Within(roots...)
		switch {
		case p == "" || p == "~":
			p = roots[0]
		case strings.HasPrefix(p, "~/"):
			p = fold.Join(roots[0], p[2:])
		}
	}
	if windowsFolder(fold) {
		fold = fold.Browser(roots...)
		if p == "/" {
			return fold, p
		}
	}
	if p, err = s.pathAt(c, fold, cmp.Or(p, fold.Native(""))); err != nil {
		s.error(w, r, err)
		return nil, ""
	}
	return fold, p
}

// pickerRoots are where the picker goes at fold's place beyond what the place allows: here
// FolderRoots (none: the home); at a computer or another Iridium none, the place holding its
// own (its executor's roots, what it shares).
func (s *Server) pickerRoots(fold folder.Folder) ([]string, error) {
	if fold.App() != "" {
		return nil, nil
	}
	if len(s.FolderRoots) > 0 {
		return s.FolderRoots, nil
	}
	home, err := s.hostHome()
	return []string{home}, err
}

// folderAt already checked access to remote folders. The host picker
// also requires host use for an agent acting on a restricted login.
func (s *Server) pickerCaller(w http.ResponseWriter, r *http.Request, c caller, fold folder.Folder) bool {
	if fold.App() != "" {
		return true
	}
	if err := s.needNonGuest(c); err != nil {
		s.error(w, r, err)
		return false
	}
	return true
}

// pickLinks is how many links pickFolders asks where they lead at once.
const pickLinks = 8

// pickFolders are the folders in listing l of fold as the picker shows them: none hidden; a link
// where it leads if that is a folder fold lets be read (Stat: links followed, the place's guard
// and fold's scope on where it leads); sorted by name, case aside.
func pickFolders(ctx context.Context, fold folder.Folder, l api.DirListing) []string {
	out := []string{}
	var links []string
	for _, e := range l.Entries {
		switch {
		case pathsafe.BrowserHidden(e.Name):
		case e.Type == "dir":
			out = append(out, e.Name)
		case e.Type == "link":
			links = append(links, e.Name)
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, pickLinks)
	for _, name := range links {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			if st, err := fold.Stat(ctx, fold.Join(l.Path, name)); err == nil && st.Type == "dir" {
				mu.Lock()
				out = append(out, name)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	slices.SortFunc(out, func(a, b string) int {
		if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	return out
}

// makeFolder is POST /v1/internal/folders: a folder Name made in Path, a place, where the file browser shows (kumo, 2026-11-30: a folder it showed,
// made in, was "not a folder you may pick"): Path a folder the browser reads (no hidden one on
// the way there, where its links lead too, where the place can tell), outside the picker's roots
// too; Name one plain folder name (folderName); in another Iridium's shared folders too. One
// there is 409 exists, one the system refuses 403 no_permission.
func (s *Server) makeFolder(w http.ResponseWriter, r *http.Request) {
	var req api.NewFolder
	if !readJSON(w, r, &req) {
		return
	}
	fold, dir := s.folderPlace(w, r, cmp.Or(req.Path, "~"))
	if fold == nil || !s.pickerCaller(w, r, callerOf(r), fold) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if !folderName(name) {
		refuse(w, fault.BadRequest, "not a folder name")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), folder.BrowseTimeout)
	defer cancel()
	// The folder as the browser reads it; an executor from before its rules, as it is.
	st, err := fold.Browser().Stat(ctx, dir)
	if wire.IsCode(err, wire.CodeUnsupported) {
		st, err = fold.Stat(ctx, dir)
	}
	if err == nil && st.Type != "dir" {
		err = fmt.Errorf("%w: not a folder: %s", fs.ErrNotExist, dir)
	}
	if err != nil {
		s.mkdirError(w, r, err)
		return
	}
	// One there is said so: a computer's fs.mkdir makes what is missing, and takes one there.
	p := fold.Join(dir, name)
	if _, err := fold.Stat(ctx, p); err == nil {
		refuse(w, fault.Exists, p+": already there")
		return
	}
	if err := fold.Mkdir(ctx, p); err != nil {
		s.mkdirError(w, r, err)
		return
	}
	reply(w, http.StatusOK, api.FolderReply{Path: s.placeOut(callerOf(r), fold, fold.Page(p))})
}

// folderName: name is one plain folder name at any place: not empty, . or .., no separator nor
// a character Windows refuses in one (:*?"<>|, NUL), at most 255 bytes; a dot first too (kumo
// #4740).
func folderName(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 255 &&
		!strings.ContainsAny(name, `/\:*?"<>|`+"\x00")
}

// pickerError answers the picker's error at any place: nothing there 422 no_such_path, one the
// picker may not show 403 outside; else as folderError.
func (s *Server) pickerError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case folder.IsNotExist(err):
		refuse(w, fault.NoSuchPath, err.Error())
	case errors.Is(err, fs.ErrPermission), refusedThere(err):
		refuse(w, fault.SystemDenied, err.Error())
	default:
		s.folderError(w, r, err)
	}
}

// mkdirError answers a new folder's error at any place: one there 409 exists, one the system
// refuses 403 no_permission; else as pickerError.
func (s *Server) mkdirError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, fs.ErrExist):
		refuse(w, fault.Exists, err.Error())
	default:
		s.pickerError(w, r, err)
	}
}

// refusedThere: err is a computer's system refusing a folder by its permissions, as an executor
// from before CodeNoPermission says it (CodeFailed, the error's words: Unix's, Windows').
func refusedThere(err error) bool {
	if !wire.IsCode(err, wire.CodeFailed) {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "permission denied") || strings.Contains(msg, "access is denied") || strings.Contains(msg, "operation not permitted")
}
