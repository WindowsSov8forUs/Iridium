package hold

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Prepare readies dir for a new holder: the pipe, the spec, and none of the last one's exit or
// pid. out.log, in.log and err.log are kept and appended to, so byte offsets stay valid.
func Prepare(dir string, spec Spec) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := prepareInput(dir); err != nil {
		return err
	}
	b, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, FileSpec), b); err != nil {
		return err
	}
	for _, f := range []string{FileExit, FilePID} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// ReadExit is the exit file, or nil while there is none.
func ReadExit(dir string) (*Exit, error) {
	b, err := os.ReadFile(filepath.Join(dir, FileExit))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var e Exit
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, fmt.Errorf("exit file: %w", err)
	}
	return &e, nil
}

// ReadPID is the agent's pid, 0 until the holder started it.
func ReadPID(dir string) int {
	b, err := os.ReadFile(filepath.Join(dir, FilePID))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

// OutSize is out.log's length, 0 if there is none.
func OutSize(dir string) int64 {
	st, err := os.Stat(filepath.Join(dir, FileOutLog))
	if err != nil {
		return 0
	}
	return st.Size()
}

// InSize is in.log's length, 0 if there is none.
func InSize(dir string) int64 {
	st, err := os.Stat(filepath.Join(dir, FileInLog))
	if err != nil {
		return 0
	}
	return st.Size()
}

// InReplay streams lines recorded in in.log by an earlier daemon (from fromIn to endIn, with
// recorded out.log offset >= fromOut), yielding each before output at or after its out.log
// offset is replayed. Not safe for concurrent use.
type InReplay struct {
	f       *os.File
	r       *bufio.Reader
	fromOut int64
	have    bool
	outOff  int64
	data    []byte
}

// OpenInReplay opens in.log in dir for lines written between byte offsets [fromIn, endIn) whose
// recorded out.log offset is at least fromOut. Returns nil if there are no matching lines.
func OpenInReplay(dir string, fromIn, endIn, fromOut int64) *InReplay {
	if endIn <= fromIn {
		return nil
	}
	f, err := os.Open(filepath.Join(dir, FileInLog))
	if err != nil {
		return nil
	}
	if fromIn > 0 {
		if _, err := f.Seek(fromIn, io.SeekStart); err != nil {
			_ = f.Close()
			return nil
		}
	}
	ir := &InReplay{
		f:       f,
		r:       bufio.NewReaderSize(io.LimitReader(f, endIn-fromIn), 64<<10),
		fromOut: fromOut,
	}
	ir.advance()
	if !ir.have {
		ir.Close()
		return nil
	}
	return ir
}

func (ir *InReplay) advance() {
	ir.have, ir.data = false, nil
	for {
		line, err := ir.r.ReadBytes('\n')
		if len(line) == 0 || line[len(line)-1] != '\n' {
			return
		}
		line = bytes.TrimSuffix(line, []byte{'\n'})
		sp := bytes.IndexByte(line, ' ')
		if sp <= 0 {
			if err != nil {
				return
			}
			continue
		}
		off, parseErr := strconv.ParseInt(string(line[:sp]), 10, 64)
		if parseErr != nil || off < ir.fromOut {
			if err != nil {
				return
			}
			continue
		}
		ir.have = true
		ir.outOff = off
		ir.data = line[sp+1:]
		return
	}
}

// DrainTo calls fn for every recorded input line whose out.log offset is <= outOff.
func (ir *InReplay) DrainTo(outOff int64, fn func([]byte)) {
	if ir == nil {
		return
	}
	for ir.have && ir.outOff <= outOff {
		fn(ir.data)
		ir.advance()
	}
	if !ir.have {
		ir.Close()
	}
}

// Close releases the underlying file.
func (ir *InReplay) Close() {
	if ir == nil || ir.f == nil {
		return
	}
	_ = ir.f.Close()
	ir.f = nil
	ir.r = nil
	ir.have = false
	ir.data = nil
}

// ErrNoHolder: no holder has the input pipe open, so nothing written would reach an agent.
var ErrNoHolder = errors.New("hold: no holder reads the input pipe")

// Input writes lines into a holder's pipe. One per hold directory; safe for concurrent use.
type Input struct {
	path string
	mu   sync.Mutex
	f    *os.File
}

func NewInput(dir string) *Input { return &Input{path: filepath.Join(dir, FileIn)} }

// Ready reports whether a holder reads the pipe.
func (in *Input) Ready() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.open() == nil
}

// WriteLine writes line and a newline. The line must not hold a newline itself. A write blocks
// while the pipe is full, as when the agent does not read its stdin.
func (in *Input) WriteLine(line []byte) error {
	if bytes.IndexByte(line, '\n') >= 0 {
		return errors.New("hold: a line with a newline in it")
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if err := in.open(); err != nil {
		return err
	}
	buf := make([]byte, 0, len(line)+1)
	buf = append(append(buf, line...), '\n')
	if _, err := in.f.Write(buf); err != nil {
		in.f.Close()
		in.f = nil
		if noReader(err) {
			return ErrNoHolder
		}
		return err
	}
	return nil
}

// open opens the pipe for writing without waiting for a reader: none is ErrNoHolder.
func (in *Input) open() error {
	if in.f != nil {
		return nil
	}
	f, err := openWriter(in.path)
	if err != nil {
		return err
	}
	in.f = f
	return nil
}

// CloseIdle releases the writer between turns. Never stall the output reader on
// a write to a full pipe: the next idle poll can close it instead.
func (in *Input) CloseIdle() {
	if in.mu.TryLock() {
		in.closeLocked()
		in.mu.Unlock()
	}
}

func (in *Input) Close() error {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.closeLocked()
}

func (in *Input) closeLocked() error {
	if in.f == nil {
		return nil
	}
	err := in.f.Close()
	in.f = nil
	return err
}

// Line is one complete line of out.log. Data is nil for a line longer than the Tail's max, whose
// length is still given.
type Line struct {
	Off  int64
	Len  int64
	Data []byte
}

// Tail follows out.log from a byte offset, giving only complete lines, split on 0x0A alone and
// never decoded (U+2028 inside a line is just bytes). Not safe for concurrent use.
type Tail struct {
	path    string
	max     int64
	f       *os.File
	pos     int64  // next byte to read
	start   int64  // offset of the line being assembled
	partial []byte // its bytes so far, unless it outgrew max
	skip    bool   // the line being assembled outgrew max
	buf     []byte
}

// NewTail follows path from off, which must be the start of a line (0, or an Offset from before).
// max: lines longer are given without their bytes; 0 for no limit.
func NewTail(path string, off int64, max int64) *Tail {
	return &Tail{path: path, max: max, pos: off, start: off}
}

// Offset is where the next line starts: what to save to read on from after a restart.
func (t *Tail) Offset() int64 { return t.start }

// Read gives the lines completed since the last call; none while the file does not exist yet.
func (t *Tail) Read() ([]Line, error) {
	var lines []Line
	err := t.ReadLines(func(l Line) { lines = append(lines, l) })
	return lines, err
}

// ReadLines delivers each complete line before reading another block. A long
// replay needs only the read buffer and the current line.
func (t *Tail) ReadLines(yield func(Line)) error {
	if t.f == nil {
		// The log is append-only. While idle, reopen only for new bytes, even
		// if the last read ended partway through a line (pos > Offset()).
		if st, err := os.Stat(t.path); err == nil && st.Size() <= t.pos {
			return nil
		}
		f, err := os.Open(t.path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		t.f = f
	}
	if t.buf == nil {
		t.buf = make([]byte, 256<<10)
	}

	for {
		n, err := t.f.ReadAt(t.buf, t.pos)
		chunk := t.buf[:n]
		base := t.pos
		t.pos += int64(n)
		for len(chunk) > 0 {
			i := bytes.IndexByte(chunk, '\n')
			if i < 0 {
				t.add(chunk)
				break
			}
			t.add(chunk[:i])
			end := base + int64(len(t.buf[:n])-len(chunk)) + int64(i)
			l := Line{Off: t.start, Len: end - t.start}
			if !t.skip {
				l.Data = t.partial
			}
			t.partial, t.skip = nil, false
			t.start = end + 1
			yield(l)
			chunk = chunk[i+1:]
		}
		if err != nil && err != io.EOF {
			return err
		}
		if err == io.EOF || n == 0 {
			return nil
		}
	}
}

func (t *Tail) add(b []byte) {
	if t.skip {
		return
	}
	if t.max > 0 && int64(len(t.partial)+len(b)) > t.max {
		t.partial, t.skip = nil, true
		return
	}
	t.partial = append(t.partial, b...)
}

// Close releases the reader. Read resumes at pos with any partial line intact.
func (t *Tail) Close() error {
	t.buf = nil
	if t.f == nil {
		return nil
	}
	err := t.f.Close()
	t.f = nil
	return err
}
