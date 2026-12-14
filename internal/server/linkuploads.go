package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/files"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Files sent into another Iridium's channel (docs/link.md "附件"): an upload into "<node>/<ch>" is
// made there, by this one's link, as the login of the one who sends it (link.Client.Send); its
// task and file go by "<node>/<id>" here. A file of this one's named in words said there (an
// ir: link, _data.attachments, _data.paths) is uploaded there as the words go.

// nodeOr is h, but for what f answers (another Iridium's: true).
func nodeOr(f func(http.ResponseWriter, *http.Request) bool, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !f(w, r) {
			h(w, r)
		}
	}
}

// nodeUploadNew is POST internal/sessions/{id}/uploads of another Iridium's channel {id}: the
// upload begun there. False: {id} is none.
func (s *Server) nodeUploadNew(w http.ResponseWriter, r *http.Request) bool {
	app, ch, ok := s.remoteID(r.PathValue("id"))
	if !ok {
		return false
	}
	s.forwardNodeUpload(w, r, app, "/v1/internal/sessions/"+url.PathEscape(ch)+"/uploads", true)
	return true
}

// nodeUpload is an upload {upload} made at another Iridium ("<node>/<id>": nodeUploadNew), asked
// there as it is: GET, PUT ?offset=, POST …/complete, DELETE. False: {upload} is one here.
func (s *Server) nodeUpload(w http.ResponseWriter, r *http.Request) bool {
	app, id, ok := strings.Cut(r.PathValue("upload"), "/")
	if !ok {
		return false
	}
	if id == "" || strings.Contains(id, "/") || s.gate() == nil {
		s.fileError(w, files.ErrNoUpload)
		return true
	}
	if info, found := s.gate().Endpoint(app); !found || !isNode(info) {
		s.fileError(w, files.ErrNoUpload)
		return true
	}
	path := "/v1/internal/uploads/" + url.PathEscape(id)
	if strings.HasSuffix(r.URL.Path, "/complete") {
		path += "/complete"
	}
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	if r.Method == http.MethodPut {
		// A big chunk on a slow link takes a while (uploadPut's).
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Minute))
	}
	s.forwardNodeUpload(w, r, app, path, r.Method != http.MethodDelete)
	return true
}

// forwardNodeUpload streams the request as the caller's login. Only internal
// upload tasks need their IDs qualified. Satori returns a map of form fields to URLs.
func (s *Server) forwardNodeUpload(w http.ResponseWriter, r *http.Request, app, path string, rewriteUpload bool) {
	c := callerOf(r)
	if err := s.readsShared(c, app); err != nil {
		forbid(w, err)
		return
	}
	if s.linkc == nil {
		placeError(w, errNoNode)
		return
	}
	id, linked := s.linkc.Of(app)
	if !linked {
		placeError(w, errNoNode)
		return
	}
	var body io.Reader
	if r.Method == http.MethodPut || r.Method == http.MethodPost {
		body = r.Body
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, path, body)
	if err != nil {
		s.error(w, err)
		return
	}
	if body != nil {
		req.ContentLength = r.ContentLength
		if req.ContentLength == 0 {
			req.Body = http.NoBody
		}
	}
	if v := r.Header.Get("Content-Type"); v != "" {
		req.Header.Set("Content-Type", v)
	}
	as := s.linkLogin(c, app)
	resp, err := s.linkc.Send(r.Context(), id, &as, req)
	if errors.Is(err, serverlink.ErrOffline) {
		placeError(w, errOffline)
		return
	}
	if err != nil {
		s.error(w, err)
		return
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		placeError(w, errOffline)
		return
	}
	if rewriteUpload && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusConflict) {
		var u struct {
			api.Upload
			Error string `json:"error,omitempty"`
		}
		if json.Unmarshal(raw, &u) == nil && u.ID != "" {
			u.Upload = nodeUploadHere(app, u.Upload)
			raw, _ = json.Marshal(u)
		}
	}
	if v := resp.Header.Get("Content-Type"); v != "" {
		w.Header().Set("Content-Type", v)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
}

// nodeUploadHere is upload u of Iridium app as named here: its task, channel and file "<app>/…".
func nodeUploadHere(app string, u api.Upload) api.Upload {
	u.ID = app + "/" + u.ID
	if u.Session != "" {
		u.Session = app + "/" + u.Session
	}
	if u.File != nil {
		f := nodeFileHere(app, *u.File)
		u.File = &f
	}
	return u
}

// nodeFileHere is file f of Iridium app as named here: its ref "<app>/<ref>"; its path, a link's
// "ir:<app>/<id>", none else (a path there is nothing here).
func nodeFileHere(app string, f api.FileRef) api.FileRef {
	if f.Ref != "" {
		f.Ref = app + "/" + f.Ref
	}
	if l, ok := strings.CutPrefix(f.Path, "ir:"); ok && files.IsLink(l) {
		f.Path = "ir:" + app + "/" + l
	} else {
		f.Path = ""
	}
	return f
}

// ---- this one's files, into words said there ----

// mdLink is a Markdown link or picture to file link id ("![caption](ir:id)", "[words](ir:id)").
func mdLink(id string) *regexp.Regexp {
	return regexp.MustCompile(`(!?)\[([^\]\n]*)\]\(ir:` + regexp.QuoteMeta(id) + `\)`)
}

// filesThere is message.create's body, said by c (as there) into channel ch of Iridium app (link
// id), with the files of this one's it names made that Iridium's: each uploaded into ch there and
// sent with the words (_data.attachments): an ir: link of this one's in the words (its Markdown
// picture taken out of the words, a link's words left, a bare link its file's name), a ref of
// this one's in _data.attachments (c's session's), a path of _data.paths (ir on the socket);
// one already that Iridium's ("<app>/<ref>", "ir:<app>/<id>") is named as it names it.
func (s *Server) filesThere(ctx context.Context, c caller, id string, as serverlink.Login, app, ch string, body []byte) ([]byte, error) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) != nil || obj == nil {
		return body, nil
	}
	var d map[string]json.RawMessage
	if raw, ok := obj["_data"]; ok && json.Unmarshal(raw, &d) != nil {
		d = nil
	}
	var content string
	_ = json.Unmarshal(obj["content"], &content)
	var atts, paths []string
	if d != nil {
		_ = json.Unmarshal(d["attachments"], &atts)
		_ = json.Unmarshal(d["paths"], &paths)
	}
	theirs := app + "/"
	// Its own links, as it names them.
	named := map[string]bool{}
	for _, m := range regexp.MustCompile(`\bir:`+regexp.QuoteMeta(theirs)+`([a-z2-7]{10})\b`).FindAllStringSubmatch(content, -1) {
		named[m[1]] = true
	}
	content = strings.ReplaceAll(content, "ir:"+theirs, "ir:")
	if len(paths) > 0 && !c.socket {
		return nil, fmt.Errorf("%w: _data.paths is for ir on the host's socket", session.ErrBadRequest)
	}
	push := func(p string) (string, error) {
		ref, err := s.uploadThere(ctx, id, as, ch, p)
		if err != nil {
			return "", fmt.Errorf("%s: %w", files.CleanName(p), err)
		}
		return ref, nil
	}
	var refs []string
	for _, a := range atts {
		if r, ok := strings.CutPrefix(a, theirs); ok {
			refs = append(refs, r)
			continue
		}
		if c.session == "" {
			return nil, fmt.Errorf("%w: attachment %s: not of that Iridium (upload it into the channel)", session.ErrBadRequest, a)
		}
		p, err := s.files.Lookup(c.session, a)
		if err != nil {
			return nil, fmt.Errorf("attachment %s: %w", a, err)
		}
		r, err := push(p)
		if err != nil {
			return nil, err
		}
		refs = append(refs, r)
	}
	for _, p := range paths {
		hp, err := s.hostPath(c, p)
		if err != nil {
			return nil, err
		}
		r, err := push(hp)
		if err != nil {
			return nil, err
		}
		refs = append(refs, r)
	}
	for _, l := range files.Links(content) {
		if named[l] {
			continue
		}
		p, err := s.files.Linked(l)
		if err != nil {
			continue // not this one's: words as they are
		}
		r, err := push(p)
		if err != nil {
			return nil, err
		}
		refs = append(refs, r)
		name := files.CleanName(p)
		content = mdLink(l).ReplaceAllStringFunc(content, func(m string) string {
			g := mdLink(l).FindStringSubmatch(m)
			if g[1] == "!" {
				return ""
			}
			return g[2]
		})
		content = strings.ReplaceAll(content, "ir:"+l, name)
	}
	if d == nil {
		d = map[string]json.RawMessage{}
	}
	delete(d, "paths")
	delete(d, "attachments")
	if len(refs) > 0 {
		d["attachments"], _ = json.Marshal(refs)
	}
	if len(d) > 0 {
		obj["_data"], _ = json.Marshal(d)
	} else {
		delete(obj, "_data")
	}
	if _, has := obj["content"]; has || content != "" {
		obj["content"], _ = json.Marshal(strings.TrimSpace(content))
	}
	return json.Marshal(obj)
}

// uploadThere uploads file p of this one's into channel ch of link id's Iridium as login as: its
// ref there.
func (s *Server) uploadThere(ctx context.Context, id string, as serverlink.Login, ch, p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if fi.IsDir() {
		return "", fmt.Errorf("%w: a folder", session.ErrBadRequest)
	}
	// Its own time: a file may take long, past the call's.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	call := func(method, path string, body io.Reader, n int64, ctype string, out any) error {
		req, err := http.NewRequestWithContext(ctx, method, path, body)
		if err != nil {
			return err
		}
		if body != nil {
			req.ContentLength = n
			if n == 0 {
				req.Body = http.NoBody
			}
		}
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		resp, err := s.linkc.Send(ctx, id, &as, req)
		if errors.Is(err, serverlink.ErrOffline) {
			return errOffline
		}
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode != http.StatusOK {
			var e struct {
				Error   string `json:"error"`
				Message string `json:"message"`
			}
			_ = json.Unmarshal(raw, &e)
			return fmt.Errorf("the other Iridium: %d %s", resp.StatusCode, strings.TrimSpace(e.Message+" "+e.Error))
		}
		return json.Unmarshal(raw, out)
	}
	nu, _ := json.Marshal(api.NewUpload{Name: files.CleanName(fi.Name()), Size: fi.Size()})
	var u api.Upload
	if err := call(http.MethodPost, "/v1/internal/sessions/"+url.PathEscape(ch)+"/uploads", bytes.NewReader(nu), int64(len(nu)), "application/json", &u); err != nil {
		return "", err
	}
	h := sha256.New()
	if err := call(http.MethodPut, "/v1/internal/uploads/"+url.PathEscape(u.ID)+"?offset=0", io.TeeReader(f, h), fi.Size(), "application/octet-stream", &u); err != nil {
		return "", err
	}
	done, _ := json.Marshal(api.CompleteUpload{Sha256: hex.EncodeToString(h.Sum(nil))})
	if err := call(http.MethodPost, "/v1/internal/uploads/"+url.PathEscape(u.ID)+"/complete", bytes.NewReader(done), int64(len(done)), "application/json", &u); err != nil {
		return "", err
	}
	if u.File == nil || u.File.Ref == "" {
		return "", errors.New("the other Iridium gave no file")
	}
	return u.File.Ref, nil
}
