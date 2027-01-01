package files

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/pathsafe"
)

// File links (docs/api.md "文件链接"): ir attach <path> gives a file an id, and a reply puts it in
// its words where it belongs, as ![caption](ir:id) (a picture, a video or a sound shows there) or
// [text](ir:id) (a file to download). A file of at most linkCopyMax is copied when attached
// (links/<id>/<name> in the state directory): what the reply showed stays as it was, the original
// changed or gone. A larger one is given where it is, and no longer once it changed. An id is the
// key's HMAC of the session, the path and the file's size and mtime: the same file attached again,
// after a restart too, has the same id and is not copied again; knowing it is what lets a page
// show the file, in any session.

// linkCopyMax is the largest file a link copies.
const linkCopyMax = 64 << 20

var (
	ErrChanged = fault.New(fault.FileChanged, "the file changed or went away since it was attached")

	// linkRef is an id as a reply writes it.
	linkRef = regexp.MustCompile(`\bir:([a-z2-7]{10})\b`)
	linkID  = regexp.MustCompile(`^[a-z2-7]{10}$`)
)

// link is a file link's record, links/<id>.json.
type link struct {
	ID      string `json:"id"`
	Session string `json:"session,omitempty"` // the session ir attach ran in
	Path    string `json:"path"`              // the file attached
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Mtime   int64  `json:"mtime"` // ns: the file's when attached
	Sha256  string `json:"sha256,omitempty"`
	Copied  bool   `json:"copied,omitempty"` // links/<id>/<name> is what is given
	At      int64  `json:"at"`               // ms
}

func (s *Service) linkDir() string { return filepath.Join(s.o.State, "links") }

// Unlinked rejects even malformed metadata: it may be the only reference.
func (s *Service) Unlinked(id string) bool {
	if !linkID.MatchString(id) {
		return false
	}
	s.mu.Lock()
	_, cached := s.links[id]
	pending := s.snapshots[id] != nil
	s.mu.Unlock()
	_, err := os.Lstat(filepath.Join(s.linkDir(), id+".json"))
	return !cached && !pending && os.IsNotExist(err)
}

func (s *Service) CleanOrphans(clean func() error) error {
	s.linkWrite.Lock()
	defer s.linkWrite.Unlock()
	return clean()
}

// ForgetLinks evicts deleted or cleaned link IDs from the in-memory link and visualization caches
// so subsequent lookups or re-attachments never serve stale Copied metadata pointing to ENOENT.
func (s *Service) ForgetLinks(ids ...string) {
	if s == nil || len(ids) == 0 {
		return
	}
	drop := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			drop[id] = true
		}
	}
	if len(drop) == 0 {
		return
	}
	s.mu.Lock()
	for id := range drop {
		delete(s.links, id)
	}
	for k, v := range s.seenViz {
		if drop[v.id] {
			delete(s.seenViz, k)
		}
	}
	s.mu.Unlock()
}

// ProtectedLinkIDs returns link IDs that must not be garbage-collected as unreferenced:
// 1) any in-flight visualization snapshot,
// 2) every link ID referenced by links/visualizations/* (Codex visualizations), and
// 3) every session-owned link (links/<id>.json with Session != "") whose session keepSession
//    reports as still existing (protecting 1:1 direct session attachments in native transcripts).
func (s *Service) ProtectedLinkIDs(keepSession func(session string) bool) (map[string]bool, error) {
	out := map[string]bool{}
	if s == nil {
		return out, nil
	}
	s.mu.Lock()
	for id := range s.snapshots {
		out[id] = true
	}
	s.mu.Unlock()

	vizDir := filepath.Join(s.linkDir(), "visualizations")
	if vds, err := os.ReadDir(vizDir); err == nil {
		for _, vd := range vds {
			if !vd.Type().IsRegular() {
				continue
			}
			b, rerr := os.ReadFile(filepath.Join(vizDir, vd.Name()))
			if rerr != nil {
				return nil, rerr
			}
			if id := strings.TrimSpace(string(b)); linkID.MatchString(id) {
				out[id] = true
			}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	if keepSession == nil {
		return out, nil
	}
	ds, err := os.ReadDir(s.linkDir())
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, d := range ds {
		name := d.Name()
		if !d.Type().IsRegular() || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !linkID.MatchString(id) {
			continue
		}
		b, rerr := os.ReadFile(filepath.Join(s.linkDir(), name))
		if rerr != nil {
			if os.IsNotExist(rerr) {
				continue
			}
			return nil, rerr
		}
		var l link
		if json.Unmarshal(b, &l) != nil {
			// Malformed metadata: fail closed by protecting it.
			out[id] = true
			continue
		}
		if l.Session != "" && keepSession(l.Session) {
			out[id] = true
			if linkID.MatchString(l.ID) {
				out[l.ID] = true
			}
		}
	}
	return out, nil
}

// given is where link l's file is read: its copy, or the file attached if it has not changed.
func (s *Service) given(l link) (string, error) {
	if l.Copied {
		p := filepath.Join(s.linkDir(), l.ID, l.Name)
		if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
			return "", ErrChanged
		}
		return p, nil
	}
	if err := s.asAttached(l); err != nil {
		return "", err
	}
	return l.Path, nil
}

// asAttached: the file link l was made of is still there as it was then.
func (s *Service) asAttached(l link) error {
	if _, err := s.o.Guard.Check(l.Path); err != nil {
		return err
	}
	st, err := os.Stat(l.Path)
	if err != nil || !st.Mode().IsRegular() || st.Size() != l.Size || st.ModTime().UnixNano() != l.Mtime {
		return ErrChanged
	}
	return nil
}

// linkOf is the record of id.
func (s *Service) linkOf(id string) (link, error) {
	if !linkID.MatchString(id) {
		return link{}, ErrNoRef
	}
	s.mu.Lock()
	l, ok := s.links[id]
	s.mu.Unlock()
	if ok {
		return l, nil
	}
	b, err := os.ReadFile(filepath.Join(s.linkDir(), id+".json"))
	if err != nil || json.Unmarshal(b, &l) != nil || l.ID != id {
		return link{}, ErrNoRef
	}
	s.mu.Lock()
	s.links[id] = l
	s.mu.Unlock()
	return l, nil
}

// Linked is the path file link id is read from, if it is still given.
func (s *Service) Linked(id string) (string, error) {
	l, err := s.linkOf(id)
	if err != nil {
		return "", err
	}
	return s.given(l)
}

// Link gives the file at path (absolute) a link, attached in session ("" if none): the same one
// again while the file is the same.
func (s *Service) Link(session, path string) (api.FileLink, error) {
	if !filepath.IsAbs(path) {
		return api.FileLink{}, fmt.Errorf("%w: the path must be absolute", ErrBad)
	}
	path = filepath.Clean(path)
	if _, err := s.o.Guard.Check(path); err != nil {
		return api.FileLink{}, err
	}
	st, err := os.Stat(path)
	if err != nil {
		return api.FileLink{}, err
	}
	if !st.Mode().IsRegular() {
		return api.FileLink{}, ErrNotFile
	}
	l, ok := s.sameLink(session, path, st.Size(), st.ModTime().UnixNano())
	if !ok {
		if l, err = s.newLink(session, path, filepath.Base(path), st.Size(), st.ModTime().UnixNano(), nil); err != nil {
			return api.FileLink{}, err
		}
	}
	return s.linkInfo(l)
}

// LinkEmbed is Link for a file embedded in session's own reply: if Guard denies path because it
// sits inside the agent's own home, a regular non-dot file inside that session's EmbedDir subdir
// (no symlinks anywhere beneath EmbedDir) is still snapshotted into linkDir.
func (s *Service) LinkEmbed(session, path string) (api.FileLink, error) {
	l, err := s.Link(session, path)
	if err == nil || !errors.Is(err, pathsafe.ErrDenied) || s.o.EmbedDir == nil {
		return l, err
	}
	if own, oerr := s.linkOwnEmbed(session, path); oerr == nil {
		return own, nil
	} else if !errors.Is(oerr, pathsafe.ErrDenied) {
		return api.FileLink{}, oerr
	}
	return api.FileLink{}, err
}

func (s *Service) linkOwnEmbed(session, path string) (api.FileLink, error) {
	root, ownID := s.o.EmbedDir(session)
	if root == "" || ownID == "" || ownID == "." || ownID == ".." || strings.ContainsAny(ownID, `/\`) {
		return api.FileLink{}, pathsafe.ErrDenied
	}
	clean := filepath.Clean(path)
	realRoot, rerr := filepath.EvalSymlinks(root)
	if rerr != nil {
		return api.FileLink{}, pathsafe.ErrDenied
	}
	var rel string
	for _, base := range []string{filepath.Join(root, ownID), filepath.Join(realRoot, ownID)} {
		if r, err := filepath.Rel(base, clean); err == nil && r != "." && filepath.IsLocal(r) {
			rel = r
			break
		}
	}
	if rel == "" {
		return api.FileLink{}, pathsafe.ErrDenied
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") {
			return api.FileLink{}, pathsafe.ErrDenied
		}
	}
	f, info, err := openOwnEmbed(realRoot, ownID, rel)
	if err != nil {
		return api.FileLink{}, err
	}
	defer f.Close()
	canon := filepath.Join(realRoot, ownID, rel)
	l, ok := s.sameLink(session, canon, info.Size(), info.ModTime().UnixNano())
	if !ok {
		if l, err = s.newLink(session, canon, filepath.Base(canon), info.Size(), info.ModTime().UnixNano(), f); err != nil {
			return api.FileLink{}, err
		}
	}
	return s.linkInfo(l)
}

func openOwnEmbed(root, ownID, rel string) (*os.File, os.FileInfo, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, nil, pathsafe.ErrDenied
	}
	defer r.Close()
	if info, err := r.Lstat(ownID); err != nil || !info.IsDir() {
		return nil, nil, pathsafe.ErrDenied
	}
	own, err := r.OpenRoot(ownID)
	if err != nil {
		return nil, nil, pathsafe.ErrDenied
	}
	defer own.Close()
	for d := filepath.Dir(rel); d != "."; d = filepath.Dir(d) {
		info, err := own.Lstat(d)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil, err
			}
			return nil, nil, pathsafe.ErrDenied
		}
		if !info.IsDir() {
			return nil, nil, pathsafe.ErrDenied
		}
	}
	info, err := own.Lstat(rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, err
		}
		return nil, nil, pathsafe.ErrDenied
	}
	if !info.Mode().IsRegular() {
		return nil, nil, pathsafe.ErrDenied
	}
	if info.Size() > linkCopyMax {
		return nil, nil, fmt.Errorf("%w: %s is %d MB, at most %d MB", ErrTooLarge, filepath.Base(rel), info.Size()>>20, linkCopyMax>>20)
	}
	f, err := own.Open(rel)
	if err != nil {
		return nil, nil, err
	}
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() {
		f.Close()
		return nil, nil, ErrNotFile
	}
	if finfo.Size() > linkCopyMax {
		f.Close()
		return nil, nil, fmt.Errorf("%w: %s is %d MB, at most %d MB", ErrTooLarge, filepath.Base(rel), finfo.Size()>>20, linkCopyMax>>20)
	}
	return f, finfo, nil
}

// LinkFrom gives a file not on this computer a link, attached in session: at origin (a place,
// "<computer ID>:<path>", or another Iridium's link), named name, of size and mtime, its bytes read
// from src. It is copied whole (at most linkCopyMax): nothing here reads origin again.
func (s *Service) LinkFrom(session, origin, name string, size int64, mtime time.Time, src io.Reader) (api.FileLink, error) {
	name = filepath.Base(filepath.Clean("/" + strings.ReplaceAll(name, `\`, "/")))
	if origin == "" || name == "/" || name == "." || size < 0 {
		return api.FileLink{}, fmt.Errorf("%w: a file's place, name and size", ErrBad)
	}
	if size > linkCopyMax {
		return api.FileLink{}, fmt.Errorf("%w: %s is %d MB, a link from another computer at most %d MB", ErrTooLarge, name, size>>20, linkCopyMax>>20)
	}
	l, ok := s.sameLink(session, origin, size, mtime.UnixNano())
	if !ok {
		var err error
		if l, err = s.newLink(session, origin, name, size, mtime.UnixNano(), src); err != nil {
			return api.FileLink{}, err
		}
	}
	return s.linkInfo(l)
}

// linkIDOf is the id of the file at path, of size and mtime (ns), attached in session.
func (s *Service) linkIDOf(session, path string, size, mtime int64) string {
	m := hmac.New(sha256.New, s.key)
	fmt.Fprintf(m, "link\x00%s\x00%s\x00%d\x00%d", session, path, size, mtime)
	return refEncoding.EncodeToString(m.Sum(nil))[:10]
}

// sameLink is the link session already gave the file at path, as it is now (size, mtime in ns):
// its record on disk.
func (s *Service) sameLink(session, path string, size, mtime int64) (link, bool) {
	l, err := s.linkOf(s.linkIDOf(session, path, size, mtime))
	if err != nil || l.Session != session || l.Path != path || l.Size != size || l.Mtime != mtime {
		return link{}, false
	}
	if _, err := s.given(l); err != nil {
		return link{}, false
	}
	return l, true
}

// newLink makes the link of the file at path (here, or a place elsewhere when src is given: then
// copied whatever its size, src's bytes being size).
func (s *Service) newLink(session, path, name string, size, mtime int64, src io.Reader) (link, error) {
	s.linkWrite.Lock()
	defer s.linkWrite.Unlock()
	l := link{
		ID: s.linkIDOf(session, path, size, mtime), Session: session, Path: path,
		Name: name, Size: size, Mtime: mtime, At: time.Now().UnixMilli(),
	}
	if err := os.MkdirAll(s.linkDir(), 0o700); err != nil {
		return link{}, err
	}
	far := src != nil
	if size <= linkCopyMax || far {
		if src == nil {
			f, err := os.Open(path)
			if err != nil {
				return link{}, err
			}
			defer f.Close()
			src = f
		}
		sum, err := s.copyLink(l, src)
		if err == nil && far {
			// Elsewhere, the bytes given are the file's whole: one shorter or longer is not it.
			if st, serr := os.Stat(filepath.Join(s.linkDir(), l.ID, l.Name)); serr != nil || st.Size() != size {
				os.RemoveAll(filepath.Join(s.linkDir(), l.ID))
				err = fmt.Errorf("%w: %s: %d bytes read of %d", ErrChanged, name, statSize(st), size)
			}
		}
		if err != nil {
			return link{}, err
		}
		l.Copied, l.Sha256 = true, sum
	}
	j, err := json.Marshal(l)
	if err != nil {
		return link{}, err
	}
	if err := writeAtomic(filepath.Join(s.linkDir(), l.ID+".json"), j); err != nil {
		return link{}, err
	}
	s.mu.Lock()
	s.links[l.ID] = l
	s.mu.Unlock()
	return l, nil
}

// writeAtomic writes b to path (0600) through a temporary file beside it.
func writeAtomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".part-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// copyLink copies l's file to links/<id>/<name>, giving its sha256.
func (s *Service) copyLink(l link, src io.Reader) (string, error) {
	dir := filepath.Join(s.linkDir(), l.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".part-*")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(tmp, h), io.LimitReader(src, linkCopyMax+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(dir, l.Name))
	}
	if err != nil {
		os.Remove(tmp.Name())
		os.Remove(dir)
		return "", err
	}
	return sumOf(h), nil
}

// linkInfo is link l as ir attach prints it.
func (s *Service) linkInfo(l link) (api.FileLink, error) {
	f, err := s.linkFile(l)
	if err != nil {
		return api.FileLink{}, err
	}
	md := "[" + l.Name + "](ir:" + l.ID + ")"
	if f.Kind != api.FileKindFile {
		md = "!" + md
	}
	return api.FileLink{File: f, Link: "ir:" + l.ID, Markdown: md}, nil
}

// linkFile is link l as a block's Files have it.
func (s *Service) linkFile(l link) (api.FileRef, error) {
	p, err := s.given(l)
	if err != nil {
		return api.FileRef{}, err
	}
	f, err := s.Info(p)
	if err != nil {
		return api.FileRef{}, err
	}
	f.Ref, f.Path, f.Name, f.Sha256 = l.ID, "ir:"+l.ID, l.Name, l.Sha256
	return f, nil
}

// Links is the ids of the file links text has (ir:<id>), in order, each once; fenced code is not
// looked in.
func Links(text string) []string {
	if !strings.Contains(text, "ir:") {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, m := range linkRef.FindAllStringSubmatch(fence.ReplaceAllString(text, ""), -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

var (
	linkImage = regexp.MustCompile(`!\[[^\]\n]*\]\(\s*<?ir:([a-z2-7]{10})>?\s*\)`)
	linkText  = regexp.MustCompile(`\[([^\]\n]*)\]\(\s*<?ir:([a-z2-7]{10})>?\s*\)`)
)

// DropLinks is text with the file links of ids taken out, outside fenced code, for where the files
// go as themselves (a chat's reply): a picture's goes, a link leaves its words.
func DropLinks(text string, ids map[string]bool) string {
	if len(ids) == 0 {
		return text
	}
	drop := func(s string) string {
		s = linkImage.ReplaceAllStringFunc(s, func(m string) string {
			if ids[linkImage.FindStringSubmatch(m)[1]] {
				return ""
			}
			return m
		})
		return linkText.ReplaceAllStringFunc(s, func(m string) string {
			if sm := linkText.FindStringSubmatch(m); ids[sm[2]] {
				return sm[1]
			}
			return m
		})
	}
	var b strings.Builder
	at := 0
	for _, f := range fence.FindAllStringIndex(text, -1) {
		b.WriteString(drop(text[at:f[0]]))
		b.WriteString(text[f[0]:f[1]])
		at = f[1]
	}
	b.WriteString(drop(text[at:]))
	return strings.TrimSpace(blankRun.ReplaceAllString(b.String(), "\n\n"))
}

// LinkFiles is the files text links (ir:<id>) that are still given, as a block's Files have them.
func (s *Service) LinkFiles(text string) []api.FileRef {
	var out []api.FileRef
	for _, id := range Links(text) {
		if f, err := s.LinkInfo(id); err == nil {
			out = append(out, f)
		}
	}
	return out
}

// LinkKinds are what the files text links are, by their names: none of them looked at.
func (s *Service) LinkKinds(text string) []api.FileKind {
	var out []api.FileKind
	for _, id := range Links(text) {
		if l, err := s.linkOf(id); err == nil {
			out = append(out, kind(typeByName(l.Name)))
		}
	}
	return out
}

// LinkInfo is file link id as a block's Files have it, if it is still given.
func (s *Service) LinkInfo(id string) (api.FileRef, error) {
	l, err := s.linkOf(id)
	if err != nil {
		return api.FileRef{}, err
	}
	return s.linkFile(l)
}

// IsLink: ref is a file link's id.
func IsLink(ref string) bool { return linkID.MatchString(ref) }

// LinkSession is the session file link id was attached in; ok false: id is no link.
func (s *Service) LinkSession(id string) (session string, ok bool) {
	l, err := s.linkOf(id)
	if err != nil {
		return "", false
	}
	return l.Session, true
}

func statSize(st os.FileInfo) int64 {
	if st == nil {
		return 0
	}
	return st.Size()
}
