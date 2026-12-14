package sessions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/session"
)

// PeerFolders are the files another Iridium (B) reads and writes of this one (A) over the
// connection (docs/node.md "目标"): those in the folders of the groups A shares with it, as
// files here are (names with a dot first too, B's file browser hiding them as it does its own). A answers each by its link as it is now (one check there); a
// path outside them is refused, and with no group shared there is nothing. A group's folder at
// a computer of A's is "<its name>:<path>".
type PeerFolders interface {
	// Folders are the folders shared: the shared groups' own, whole paths as A writes them.
	Folders(ctx context.Context) ([]string, error)
	// FolderList is one level of the directory at path (its path '/'-separated).
	FolderList(ctx context.Context, path string) (api.DirListing, error)
	// FolderStat is what is at path: whether there is anything, and what.
	FolderStat(ctx context.Context, path string) (api.DirEntry, error)
	// FolderRead is at most length bytes (MaxFolderRead) of the file at path from offset; fewer
	// at its end.
	FolderRead(ctx context.Context, path string, offset, length int64) ([]byte, error)
	// FolderWritePart is piece data (at most MaxFolderRead) at offset of a new file at path of
	// size bytes, never over one; write, B's name of it: its first piece (offset 0) begins it,
	// its last ends it, answered as the file is there whole. Pieces one after another; one
	// left a while, given up, nothing at path (Remote.FolderWrite).
	FolderWritePart(ctx context.Context, path, write string, size, offset int64, data []byte) error
	// FolderCommit checks the expected content on the writing machine.
	FolderCommit(ctx context.Context, path, base string, data []byte) error
	// FolderMkdir makes the folder at path, its parent there.
	FolderMkdir(ctx context.Context, path string) error
}

// MaxFolderRead is the most one FolderRead gives.
const MaxFolderRead = 4 << 20

// The calls of PeerFolders, each made there.

func (r *Remote) Folders(ctx context.Context) (out []string, err error) {
	err = r.call(ctx, "Folders", []any{&out})
	return
}

func (r *Remote) FolderList(ctx context.Context, path string) (l api.DirListing, err error) {
	err = r.call(ctx, "FolderList", []any{&l}, path)
	return
}

func (r *Remote) FolderStat(ctx context.Context, path string) (e api.DirEntry, err error) {
	err = r.call(ctx, "FolderStat", []any{&e}, path)
	return
}

func (r *Remote) FolderRead(ctx context.Context, path string, offset, length int64) (b []byte, err error) {
	err = r.call(ctx, "FolderRead", []any{&b}, path, offset, length)
	return
}

func (r *Remote) FolderWritePart(ctx context.Context, path, write string, size, offset int64, data []byte) error {
	return r.call(ctx, "FolderWritePart", nil, path, write, size, offset, data)
}

func (r *Remote) FolderMkdir(ctx context.Context, path string) error {
	return r.call(ctx, "FolderMkdir", nil, path)
}

// FolderWrite writes the next size bytes of src as a new file at path there, a piece a call
// (FolderWritePart): folder.Far's, with FolderMkdir.
func (r *Remote) FolderWrite(ctx context.Context, path string, src io.Reader, size int64) error {
	if size < 0 {
		return fmt.Errorf("%w: size: not below 0", session.ErrBadRequest)
	}
	raw := make([]byte, 12)
	_, _ = rand.Read(raw)
	write := hex.EncodeToString(raw)
	buf := make([]byte, min(size, MaxFolderRead))
	for offset := int64(0); ; {
		n, err := io.ReadFull(src, buf[:min(int64(len(buf)), size-offset)])
		if err != nil {
			return err
		}
		if err := r.FolderWritePart(ctx, path, write, size, offset, buf[:n]); err != nil {
			return err
		}
		if offset += int64(n); offset == size {
			return nil
		}
	}
}

var _ PeerFolders = (*Remote)(nil)

func (r *Remote) FolderCommit(ctx context.Context, path, base string, data []byte) error {
	return r.call(ctx, "FolderCommit", nil, path, base, data)
}
