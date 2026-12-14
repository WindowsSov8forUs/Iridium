package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/place"
)

// A computer of the Iridium that called an agent's turn (B), for ir cp, ir ls and a file linked
// (kumo, 2026-12-09: 远端和本地一样): at the Iridium that runs the agent (A), a folder over B's
// file routes (placeCaller in Server.folder), each call sent on as toCaller sends (irAt), so that
// B answers it as the person its turn is for (linkAgent); at B, those routes are the folder over
// the wire (folderWire, linkfiles.go), its places resolved as for that agent (placeRef).

// callerFiles is computer name at the Iridium ir (a link here) as session's agent reaches it
// there: folder.Far and FarWriter over its routes.
type callerFiles struct {
	s       *Server
	ir      string
	session string
	name    string
}

// do asks route of that Iridium for the file at path there, with q and body (size bytes): its
// answer's body, or its refusal (callerAnswer).
func (x callerFiles) do(ctx context.Context, method, route, path string, q url.Values, body io.Reader, size int64) ([]byte, error) {
	if q == nil {
		q = url.Values{}
	}
	q.Set("path", place.Join(x.name, path))
	req, err := http.NewRequestWithContext(ctx, method, "http://ir/v1/internal/"+route+"?"+q.Encode(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = size
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	w := &bufWriter{h: http.Header{}}
	if !x.s.ir.Serve(w, req, x.ir, x.session) {
		return nil, errors.New("the Iridium this turn was called from takes none of it now")
	}
	if w.code == 0 {
		w.code = http.StatusOK
	}
	if w.code >= 300 {
		return nil, callerRefusal(w.code, w.b.Bytes())
	}
	return w.b.Bytes(), nil
}

func (x callerFiles) FolderList(ctx context.Context, path string) (api.DirListing, error) {
	b, err := x.do(ctx, http.MethodGet, "files", path, nil, nil, 0)
	if err != nil {
		return api.DirListing{}, err
	}
	var l api.DirListing
	if err := json.Unmarshal(b, &l); err != nil {
		return api.DirListing{}, err
	}
	if _, rest, ok := place.Split(l.Path); ok {
		l.Path = rest
	}
	return l, nil
}

func (x callerFiles) FolderStat(ctx context.Context, path string) (api.DirEntry, error) {
	b, err := x.do(ctx, http.MethodGet, "files/stat", path, nil, nil, 0)
	if err != nil {
		return api.DirEntry{}, err
	}
	var e api.DirEntry
	return e, json.Unmarshal(b, &e)
}

func (x callerFiles) FolderRead(ctx context.Context, path string, offset, length int64) ([]byte, error) {
	q := url.Values{"offset": {strconv.FormatInt(offset, 10)}, "length": {strconv.FormatInt(length, 10)}}
	return x.do(ctx, http.MethodGet, "files/read", path, q, nil, 0)
}

func (x callerFiles) FolderWrite(ctx context.Context, path string, r io.Reader, size int64) error {
	q := url.Values{"size": {strconv.FormatInt(size, 10)}}
	_, err := x.do(ctx, http.MethodPut, "files/write", path, q, r, size)
	return err
}

func (x callerFiles) FolderMkdir(ctx context.Context, path string) error {
	_, err := x.do(ctx, http.MethodPost, "files/mkdir", path, nil, nil, 0)
	return err
}

// bufWriter keeps an answer whole: its status and body.
type bufWriter struct {
	h    http.Header
	code int
	b    bytes.Buffer
}

func (w *bufWriter) Header() http.Header { return w.h }
func (w *bufWriter) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}
func (w *bufWriter) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.b.Write(p)
}
func (w *bufWriter) Flush() {}

// to writes what w took to out: its headers, its status, its body.
func (w *bufWriter) to(out http.ResponseWriter) {
	for k, v := range w.h {
		out.Header()[k] = v
	}
	out.WriteHeader(cmp.Or(w.code, http.StatusOK))
	_, _ = out.Write(w.b.Bytes())
}

// callerAnswer is a refusal of the Iridium that called the turn, given on as it said it
// (folderError): its status, its body; nothing there is fs.ErrNotExist.
type callerAnswer struct {
	code     int
	body     []byte
	msg      string
	notExist bool
}

func (e *callerAnswer) Error() string { return e.msg }
func (e *callerAnswer) Is(t error) bool {
	return t == fs.ErrNotExist && e.notExist
}

func callerRefusal(code int, body []byte) error {
	var a api.Error
	_ = json.Unmarshal(body, &a)
	msg := a.Message
	if msg == "" {
		msg = fmt.Sprintf("%d %s", code, strings.TrimSpace(string(body)))
	}
	return &callerAnswer{code: code, body: body, msg: msg, notExist: code == http.StatusUnprocessableEntity && (a.Code == "no_such_path" || a.Code == "no_such_file")}
}

// callerRefused answers err as the Iridium that called the turn did, if it is its refusal.
func callerRefused(w http.ResponseWriter, err error) bool {
	var a *callerAnswer
	if !errors.As(err, &a) {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(a.code)
	_, _ = w.Write(a.body)
	return true
}

func (x callerFiles) FolderCommit(ctx context.Context, path, base string, data []byte) error {
	_, err := x.do(ctx, http.MethodPut, "files/commit", path, url.Values{"base": {base}}, bytes.NewReader(data), int64(len(data)))
	return err
}
