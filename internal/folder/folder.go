// Package folder is reading and writing files at a place: this Iridium's own computer (Host), a
// connected computer, through its executor (Computer), or another Iridium linked here, what it
// shares (Node). Each takes paths as the place writes them (Native makes them so); the
// server picks the place (Server.folder), and nothing after it asks which one it is.
package folder

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// Folder is the files at one place.
type Folder interface {
	// App is the place's app ID: "" for this Iridium's own computer.
	App() string
	// Native is p as the place writes it: ~ and ~/… from its home, its separator; a computer's
	// "" is its home too. A relative p stays relative.
	Native(p string) string
	// IsAbs: p is a whole path there.
	IsAbs(p string) bool
	// Join is name in dir there.
	Join(dir, name string) string
	// Dir is the folder whole path p is in there, "" at a root.
	Dir(p string) string
	// Page is whole path p as the page writes it: '/'-separated at a computer (Native's other way).
	Page(p string) string
	// Roots are the folders the place shares (a computer's, as its executor said); nil: all.
	Roots() []string
	// Browser is the folder as the web file browser reads it: names starting with a dot hidden
	// and refused, every path within scope (the place's own paths; none: what the place allows),
	// a listing's path as the page writes it, each call at most BrowseTimeout. It writes nothing.
	Browser(scope ...string) Folder
	// Within is the folder with what it reads and writes held within scope there, links
	// resolved where the place resolves them (the folder picker's roots). A computer whose ir
	// holds no write to folders (wire.CapWriteScope) writes nothing within one.
	Within(scope ...string) Folder

	// Stat is what is at path, links followed (its Type: file, dir, other); one that leads
	// nowhere is nothing.
	Stat(ctx context.Context, path string) (api.DirEntry, error)
	// Open is the regular file at path (files.ErrNotFile if it is not one), read anywhere in it.
	Open(ctx context.Context, path string) (File, error)
	// List is one level of the directory at path.
	List(ctx context.Context, path string) (api.DirListing, error)
	// Write makes a new file at path of the size bytes r has next: written beside it and put
	// there whole, never over a file; nothing is at path if it fails, r ending early too.
	Write(ctx context.Context, path string, r io.Reader, size int64) error
	// Commit installs one tool output only if the file still matches base.
	Commit(ctx context.Context, path, base string, data []byte) error
	// WriteMax is the largest file Write takes there (0: any), for an answer before it begins.
	WriteMax() int64
	// Mkdir makes the directory at path, its parent there already; one there is an error.
	Mkdir(ctx context.Context, path string) error
}

// File is a file open at a place: an *os.File here.
type File interface {
	io.ReadSeekCloser
	io.ReaderAt
	Stat() (fs.FileInfo, error)
}

// BrowseTimeout bounds one call of a Browser folder at a computer.
const BrowseTimeout = 20 * time.Second

// Pieces is the size f is best read in (a computer's: each read a call there); 0: any.
func Pieces(f File) int {
	if p, ok := f.(interface{ Pieces() int }); ok {
		return p.Pieces()
	}
	return 0
}

// IsNotExist: err says nothing is at the path, here or at a computer.
func IsNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || wire.IsCode(err, wire.CodeNotFound)
}

// ComputerError is what a computer's executor, or the way to it, answered.
type ComputerError struct{ Err error }

func (e *ComputerError) Error() string { return e.Err.Error() }
func (e *ComputerError) Unwrap() error { return e.Err }

// IsComputer: err is a ComputerError.
func IsComputer(err error) bool {
	var e *ComputerError
	return errors.As(err, &e)
}

// errReadOnly: a Browser folder is asked to write.
var errReadOnly = errors.New("the file browser writes nothing")

// piece is the buffer a write of size bytes is copied through: wire.MaxRead at most.
func piece(size int64) int { return int(max(1, min(size, wire.MaxRead))) }

// exactly is r's next size bytes, an error in place of io.EOF if it ends before them.
func exactly(r io.Reader, size int64) io.Reader {
	return &exact{r: io.LimitReader(r, size), size: size}
}

type exact struct {
	r          io.Reader
	size, done int64
}

func (e *exact) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	e.done += int64(n)
	if err == io.EOF && e.done < e.size {
		err = fmt.Errorf("the file ended at %d of %d bytes", e.done, e.size)
	}
	return n, err
}
