package passthrough

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

const NewFile = "new"

var ErrChanged = errors.New("remote file changed; read it again before editing")
var ErrLarge = fmt.Errorf("single-file tools support up to %d bytes; use ir cp", MaxFile)

var destinations [64]sync.Mutex

// Commit runs on the computer that owns the file, after its usual path
// checks. Serialize comparisons for the same destination, including requests
// from different sessions. Editors outside Iridium do not take this lock.
func Commit(path, base string, data []byte) error {
	if len(data) > MaxFile {
		return ErrLarge
	}
	if base != NewFile && len(base) != 64 {
		return ErrChanged
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ir-tool-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}

	key := sha256.Sum256([]byte(filepath.Clean(path)))
	mu := &destinations[key[0]%64]
	mu.Lock()
	defer mu.Unlock()
	if base == NewFile {
		err := os.Link(tmp.Name(), path)
		if errors.Is(err, os.ErrExist) {
			return ErrChanged
		}
		return err
	}
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return ErrChanged
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > MaxFile {
		return ErrChanged
	}
	if err := os.Chmod(tmp.Name(), st.Mode().Perm()); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, io.LimitReader(f, MaxFile+1))
	f.Close()
	if err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != base {
		return ErrChanged
	}
	now, err := os.Lstat(path)
	if err != nil || !os.SameFile(st, now) || now.Size() != st.Size() || now.ModTime() != st.ModTime() {
		return ErrChanged
	}
	return os.Rename(tmp.Name(), path)
}
