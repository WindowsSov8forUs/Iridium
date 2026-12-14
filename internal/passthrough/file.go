package passthrough

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/platform"
)

// FileRequest crosses the existing session-authenticated file routes. An
// empty Base reads, "new" creates, and a SHA-256 replaces a matching file.
type FileRequest struct {
	Path string `json:"path"`
	Base string `json:"base,omitempty"`
	Data []byte `json:"data,omitempty"`
}
type FileReply struct {
	Data    []byte `json:"data,omitempty"`
	Missing bool   `json:"missing,omitempty"`
}
type Request struct {
	Op     string  `json:"op"`
	Mode   string  `json:"mode,omitempty"`
	Path   string  `json:"path"`
	Shadow string  `json:"shadow,omitempty"`
	Text   *string `json:"content,omitempty"`
	Old    string  `json:"old_string,omitempty"`
	New    *string `json:"new_string,omitempty"`
	All    bool    `json:"replace_all,omitempty"`
	Offset int     `json:"offset,omitempty"`
	Limit  int     `json:"limit,omitempty"`
}
type Result struct {
	Text   string `json:"text"`
	Shadow string `json:"shadow,omitempty"`
	Image  string `json:"image,omitempty"`
	MIME   string `json:"mime,omitempty"`
}

type Engine struct {
	Session  string
	Exchange func(FileRequest) (FileReply, error)
}

// Each checkout has a stable private path across the pre- and post-tool
// processes. The saved digest is outside the file tree the editor sees.
func (e Engine) Run(req Request) (Result, error) {
	var out Result
	if e.Session == "" {
		return out, errors.New("a hosted Iridium session is required")
	}
	finish := req.Op == "commit" || req.Op == "discard"
	if finish {
		p, ok := Virtual(req.Shadow)
		if !ok {
			return out, errors.New("invalid shadow path")
		}
		req.Path = p
	}
	if _, err := Place(req.Path); err != nil {
		return out, err
	}
	dir := filepath.Join(os.TempDir(), "ir-shadow", Hash([]byte(e.Session)), Hash([]byte(req.Path)))
	shadow := filepath.Join(dir, filepath.FromSlash(req.Path))
	if finish && req.Shadow != shadow {
		return out, errors.New("shadow belongs to another session")
	}
	if err := privateDirs(filepath.Dir(shadow)); err != nil {
		return out, err
	}
	unlock, err := platform.TryLock(filepath.Join(dir, "lock"))
	if err != nil {
		return out, fmt.Errorf("file in use: %w", err)
	}
	defer unlock()
	mark := filepath.Join(dir, "base")
	pending := filepath.Join(dir, "pending")
	base, err := os.ReadFile(mark)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	save := func(hash string) error { return os.WriteFile(mark, []byte(hash), 0600) }
	push := func(data []byte, expected string) (Result, error) {
		if len(data) > MaxFile {
			return out, ErrLarge
		}
		_, err := e.Exchange(FileRequest{Path: req.Path, Base: expected, Data: data})
		if err != nil {
			return out, err
		}
		out.Text = "Saved " + req.Path
		return out, save(Hash(data))
	}
	if finish {
		// The next native edit can check this file's mtime against its read.
		// Keep the successful editor's version, never a dirty failed write.
		clean := false
		defer func() {
			if !clean {
				os.Remove(shadow)
			}
			os.Remove(pending)
		}()
		if req.Op == "discard" {
			return out, nil
		}
		if _, err := os.Stat(pending); err != nil || len(base) == 0 {
			return out, errors.New("no pending edit; read the file again")
		}
		st, err := os.Lstat(shadow)
		if err != nil {
			return out, err
		}
		if !st.Mode().IsRegular() {
			return out, errors.New("expected a regular shadow file")
		}
		f, err := os.Open(shadow)
		if err != nil {
			return out, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, MaxFile+1))
		if err != nil {
			return out, err
		}
		result, err := push(data, string(base))
		clean = err == nil
		return result, err
	}
	if _, err := os.Stat(pending); err == nil {
		return out, errors.New("another edit is pending for this file")
	}
	mode := req.Op
	if mode == "prepare" {
		mode = req.Mode
	}
	if mode != "read" && mode != "write" && mode != "edit" {
		return out, errors.New(Unsupported)
	}
	current, err := e.Exchange(FileRequest{Path: req.Path})
	if err != nil {
		return out, err
	}
	if len(current.Data) > MaxFile {
		return out, ErrLarge
	}
	hash := Hash(current.Data)
	if current.Missing {
		hash = NewFile
	}
	if mode != "read" {
		if len(base) > 0 && hash != string(base) {
			return out, ErrChanged
		}
		if !current.Missing && len(base) == 0 {
			return out, errors.New("read the existing file before editing or replacing it")
		}
	}
	if current.Missing && mode != "write" {
		if mode == "read" {
			if err := save(NewFile); err != nil {
				return out, err
			}
		}
		return out, fmt.Errorf("%s: file not found", req.Path)
	}
	if req.Op == "prepare" {
		if err := save(hash); err != nil {
			return out, err
		}
		if err := refresh(shadow, current); err != nil {
			return out, err
		}
		if mode != "read" {
			if err := os.WriteFile(pending, nil, 0600); err != nil {
				os.Remove(shadow)
				return out, err
			}
		}
		out.Shadow = shadow
		return out, nil
	}
	switch mode {
	case "read":
		out, err = render(current.Data, req.Offset, req.Limit)
		if err != nil {
			return out, err
		}
		return out, save(hash)
	case "edit":
		if req.Old == "" || req.New == nil {
			return out, errors.New("edit requires old_string and new_string")
		}
		if !utf8.Valid(current.Data) || bytes.IndexByte(current.Data, 0) >= 0 {
			return out, errors.New("cannot edit a binary file")
		}
		n := bytes.Count(current.Data, []byte(req.Old))
		if n == 0 || n > 1 && !req.All {
			return out, fmt.Errorf("old_string matched %d times; supply a unique match or replace_all", n)
		}
		if int64(len(current.Data))+int64(n)*int64(len(*req.New)-len(req.Old)) > MaxFile {
			return out, ErrLarge
		}
		return push(bytes.ReplaceAll(current.Data, []byte(req.Old), []byte(*req.New)), hash)
	default:
		if req.Text == nil {
			return out, errors.New("write requires content")
		}
		return push([]byte(*req.Text), hash)
	}
}

func render(data []byte, offset, limit int) (Result, error) {
	if offset < 0 || limit < 0 {
		return Result{}, errors.New("offset is 1-based; limit cannot be negative")
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "image/png", "image/gif", "image/jpeg", "image/webp":
		return Result{MIME: mime, Image: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)}, nil
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return Result{}, errors.New("binary file; use ir cp")
	}
	for ; offset > 1; offset-- {
		_, rest, ok := bytes.Cut(data, []byte("\n"))
		data = rest
		if !ok {
			break
		}
	}
	if limit > 0 {
		at := 0
		for range limit {
			i := bytes.IndexByte(data[at:], '\n')
			if i < 0 {
				at = len(data)
				break
			}
			at += i + 1
			if at == len(data) {
				break
			}
		}
		data = data[:at]
	}
	return Result{Text: string(data)}, nil
}

func privateDirs(dir string) error {
	root := filepath.Clean(os.TempDir())
	rel, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return errors.New("invalid shadow directory")
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		root = filepath.Join(root, part)
		if err := os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		st, err := os.Lstat(root)
		if err != nil || !st.IsDir() || (runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0) {
			return errors.New("shadow directory is not private")
		}
	}
	return nil
}

// refresh preserves a native editor's read stamp when the bytes match.
func refresh(shadow string, current FileReply) error {
	if st, err := os.Lstat(shadow); err == nil && !current.Missing && st.Mode().IsRegular() && st.Size() == int64(len(current.Data)) {
		if data, err := os.ReadFile(shadow); err == nil && bytes.Equal(data, current.Data) {
			return nil
		}
	}
	if err := os.Remove(shadow); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if current.Missing {
		return nil
	}
	f, err := os.OpenFile(shadow, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(current.Data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(shadow)
	}
	return err
}
