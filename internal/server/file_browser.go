package server

import (
	"cmp"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/folder"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// browserLocation is a resolved web file-browser target: the folder there as the browser reads
// it (within the login's scope) and the path there.
type browserLocation struct {
	fold folder.Folder
	path string
}

// browserAt resolves the request's computer, path (defaulting to the first allowed root, the
// computer's first shared root, or home) and login scope; it has answered when nil.
func (s *Server) browserAt(w http.ResponseWriter, r *http.Request) *browserLocation {
	q := r.URL.Query()
	c := callerOf(r)
	if !webPerson(c) {
		forbid(w, errGuest)
		return nil
	}
	at, path, err := s.placeOf(c, q.Get("path"))
	if err != nil {
		s.error(w, err)
		return nil
	}
	fold := s.folderAt(w, r, at)
	if fold == nil {
		return nil
	}
	if path == "" {
		path = "~"
		if roots := fold.Roots(); len(roots) > 0 {
			path = roots[0]
		}
	}
	if path, err = s.pathAt(c, fold, path); err != nil {
		s.error(w, err)
		return nil
	}
	return &browserLocation{fold: fold.Browser(), path: path}
}

// browseFiles is GET /v1/internal/web/files: one level of a folder on the host or a connected
// computer. An empty path opens the first allowed root or home; an ancestor outside the open
// scope returns open=false with only the entries leading to open directories.
func (s *Server) browseFiles(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	at := s.browserAt(w, r)
	if at == nil {
		return
	}
	out, err := at.fold.List(r.Context(), at.path)
	if err != nil {
		s.browserError(w, err)
		return
	}
	out.Path = s.placeOut(callerOf(r), at.fold, out.Path)
	reply(w, http.StatusOK, out)
}

// browseFile is GET /v1/internal/web/files/content: one regular file on the host or a connected
// computer, served with Range support for preview or download.
func (s *Server) browseFile(w http.ResponseWriter, r *http.Request) {
	at := s.browserAt(w, r)
	if at == nil {
		return
	}
	f, err := at.fold.Open(r.Context(), at.path)
	if err != nil {
		s.browserError(w, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		s.browserError(w, err)
		return
	}
	s.serveBrowserFile(w, r, at, st.Name(), st.ModTime(), f)
}

// serveBrowserFile serves one file through ServePathContent (one read best in pieces, a
// computer's, through piecesWriter) and logs successful GET reads. Full 200 reads log every time;
// a burst of 206 range reads for the same login, computer, path and action logs once per
// browserRangeLogWindow.
func (s *Server) serveBrowserFile(w http.ResponseWriter, r *http.Request, at *browserLocation, name string, mtime time.Time, src folder.File) {
	machine := cmp.Or(at.fold.App(), gate.HostID)
	if n := folder.Pieces(src); n > 0 {
		w = piecesWriter{w, n}
	}
	out := browserFileResponse{ResponseWriter: w}
	files.ServePathContent(&out, r, name, mtime, src)
	if r.Method != http.MethodGet || (out.status != http.StatusOK && out.status != http.StatusPartialContent) {
		return
	}
	c := callerOf(r)
	login := c.ID()
	action := "preview"
	if r.URL.Query().Has("download") {
		action = "download"
	}
	if out.status == http.StatusPartialContent && out.bytes > 0 {
		key := browserReadKey{login: login, machine: machine, path: at.path, action: action}
		if !s.browserRanges.first(key) {
			return
		}
	}
	s.logf("file browser: read login=%q name=%q machine=%q path=%q action=%s status=%d bytes=%d", login, c.Name, machine, at.path, action, out.status, out.bytes)
}

const browserRangeLogWindow = time.Minute

type browserReadKey struct {
	login, machine, path, action string
}

// browserRangeLog deduplicates 206 range-read logs per (login, machine, path, action) for one
// fixed window, so a PDF viewer's burst of range requests writes one line instead of dozens.
type browserRangeLog struct {
	mu      sync.Mutex
	until   map[browserReadKey]time.Time
	sweepAt time.Time
}

// first reports whether key should be logged now, opening a fixed browserRangeLogWindow and
// sweeping expired entries at most once per window.
func (l *browserRangeLog) first(key browserReadKey) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Before(l.until[key]) {
		return false
	}
	if !now.Before(l.sweepAt) {
		for read, until := range l.until {
			if !now.Before(until) {
				delete(l.until, read)
			}
		}
		l.sweepAt = now.Add(browserRangeLogWindow)
	}
	if l.until == nil {
		l.until = make(map[browserReadKey]time.Time)
	}
	l.until[key] = now.Add(browserRangeLogWindow)
	return true
}

// browserFileResponse captures status and bytes written without losing the underlying writer's
// ReadFrom (piecesWriter's buffer for a computer's files, sendfile for this one's).
type browserFileResponse struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *browserFileResponse) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *browserFileResponse) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (w *browserFileResponse) ReadFrom(src io.Reader) (int64, error) {
	n, err := io.Copy(w.ResponseWriter, src)
	w.bytes += n
	return n, err
}

// browserError answers a browser folder's error. Older executors must update before browsing so
// both the login scope and the browser's path rules are enforced there.
func (s *Server) browserError(w http.ResponseWriter, err error) {
	if wire.IsCode(err, wire.CodeUnsupported) {
		refuse(w, http.StatusConflict, "scoped_files_unsupported", "update the connected computer to use the file browser")
		return
	}
	s.folderError(w, err)
}

// piecesWriter lets http.ServeContent copy a file read best in pieces of n bytes (a computer's)
// in those instead of its default 32 KB buffer, avoiding thousands of round trips on large
// downloads. ServeContent passes a LimitedReader for the response length, so short files and
// ranges allocate only what they need.
type piecesWriter struct {
	http.ResponseWriter
	n int
}

func (w piecesWriter) ReadFrom(src io.Reader) (int64, error) {
	size := int64(w.n)
	if limit, ok := src.(*io.LimitedReader); ok {
		if limit.N <= 0 {
			return 0, nil
		}
		size = min(size, limit.N)
	}
	// Hide ResponseWriter's ReadFrom so CopyBuffer uses our buffer rather than its smaller one.
	return io.CopyBuffer(struct{ io.Writer }{w.ResponseWriter}, src, make([]byte, size))
}
