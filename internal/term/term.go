package term

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// rawMax: the most of a terminal's bytes kept for a page that opens it later.
const rawMax = 1 << 20

// Keep: how long an ended terminal stays, to be read.
const Keep = 10 * time.Minute

// The size of a terminal an agent's command line runs in: wide, so that little is folded.
const (
	AgentCols = 200
	AgentRows = 50
)

// How long a call that reads a terminal waits (Settle): till it ends; till it has been quiet for
// QuietAsking with a screen that looks like a prompt (Screen.Asking), or for QuietSilent without;
// Total at most. Variables, for tests.
var (
	QuietAsking = 5 * time.Second
	QuietSilent = 30 * time.Second
	Total       = 100 * time.Second
)

// Backend is where a terminal's program runs: this computer (Local), or another's executor.
type Backend interface {
	// Write types p to the program.
	Write(p []byte) error
	// Resize tells it the terminal's size.
	Resize(cols, rows int) error
	// Stop ends it: a hangup, then for good.
	Stop()
}

// Exit is how a terminal's program ended.
type Exit struct {
	Code   *int
	Signal string
	Error  string // why it could not start, or what cut it off
}

// Info is what a terminal is, from its opening.
type Info struct {
	ID       string
	Computer string // the computer it is at ("": Iridium's own)
	Line     string // the command line it runs; "": a person's shell
	Cwd      string
	By       string // who opened it, as shown
	Session  string // the agent's session that opened it; "": a person did
	Channel  string // the channel it was opened from, or its agent was working for; "": none
	Started  time.Time
}

// Terminal is one terminal: its program's bytes as they came (for a page to draw) and the screen
// they make (for an agent to read).
type Terminal struct {
	Info

	mu     sync.Mutex
	be     Backend
	raw    []byte
	base   int64 // raw[0]'s place in all the program wrote
	scr    *Screen
	ended  bool
	exit   Exit
	endAt  time.Time
	active time.Time // when it last wrote, or was last typed to
	// ver grows with everything written and typed; seen is what each reader (an agent's session)
	// last read it at: one that types must have read the screen as it is (Type).
	ver    int64
	seen   map[string]int64
	change chan struct{} // closed at each change, and made anew
	done   chan struct{} // closed at its end
}

func newTerminal(in Info, cols, rows int) *Terminal {
	return &Terminal{Info: in, scr: NewScreen(cols, rows), active: in.Started, seen: map[string]int64{}, change: make(chan struct{}), done: make(chan struct{})}
}

func (t *Terminal) changed() {
	close(t.change)
	t.change = make(chan struct{})
}

// Feed is what the program wrote next. at: its place in all it wrote (-1: right after the last);
// what was fed before is not taken twice. replay: it is old (a terminal taken up again), so the
// program is not answered what it asked then.
func (t *Terminal) Feed(at int64, p []byte, replay bool) {
	t.mu.Lock()
	end := t.base + int64(len(t.raw))
	if at >= 0 && at < end {
		if at+int64(len(p)) <= end {
			t.mu.Unlock()
			return
		}
		p = p[end-at:]
	} else if at > end {
		// Some was lost on the way: what is kept starts again here.
		t.raw, t.base = t.raw[:0], at
	}
	if len(p) == 0 {
		t.mu.Unlock()
		return
	}
	t.raw = append(t.raw, p...)
	if over := len(t.raw) - rawMax; over > 0 {
		t.raw = append(t.raw[:0], t.raw[over:]...)
		t.base += int64(over)
	}
	var answers [][]byte
	if !replay {
		t.scr.Reply = func(b []byte) { answers = append(answers, b) }
	}
	_, _ = t.scr.Write(p)
	t.scr.Reply = nil
	t.ver++
	if !replay {
		t.active = time.Now()
	}
	be := t.be
	t.changed()
	t.mu.Unlock()
	for _, a := range answers {
		if be != nil {
			_ = be.Write(a)
		}
	}
}

// End is the program's end.
func (t *Terminal) End(x Exit) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return
	}
	t.ended, t.exit, t.endAt = true, x, time.Now()
	t.ver++
	close(t.done)
	t.changed()
}

// Done is closed at the program's end.
func (t *Terminal) Done() <-chan struct{} { return t.done }

// Ended reports whether the program ended, and how.
func (t *Terminal) Ended() (bool, Exit, time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ended, t.exit, t.endAt
}

// Size is the terminal's columns and rows.
func (t *Terminal) Size() (cols, rows int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.scr.Size()
}

// End of what the program wrote so far: the place its next byte has.
func (t *Terminal) Offset() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.base + int64(len(t.raw))
}

// Read is the program's bytes from place from (not a place in what is kept: from where that
// starts, cut true), where the next will be, and a channel closed when there is more or it ends.
func (t *Terminal) Read(from int64) (p []byte, next int64, cut bool, more <-chan struct{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	end := t.base + int64(len(t.raw))
	if from < t.base || from > end {
		from, cut = t.base, true
	}
	return append([]byte(nil), t.raw[from-t.base:]...), end, cut, t.change
}

// Typed is a person's typing (or a page's): written to the program as it is. Agents' readings of
// the screen are stale from now, whatever the program does with it.
func (t *Terminal) Typed(p []byte) error {
	t.mu.Lock()
	be, ended := t.be, t.ended
	t.ver++
	t.active = time.Now()
	t.mu.Unlock()
	if ended || be == nil {
		return ErrEnded
	}
	return be.Write(p)
}

// Type is an agent's typing, as reader: done only if reader has read the screen as it is now
// (Screen, or a Type that was done); else nothing is typed (ok false), the terminal having
// changed since, by its program or by somebody else's typing: the caller reads it again first.
func (t *Terminal) Type(reader string, p []byte) (ok bool, err error) {
	t.mu.Lock()
	if t.ended || t.be == nil {
		t.mu.Unlock()
		return false, ErrEnded
	}
	if v, read := t.seen[reader]; !read || v != t.ver {
		t.mu.Unlock()
		return false, nil
	}
	be := t.be
	t.active = time.Now()
	// Its own typing leaves its reading good, and makes every other's stale.
	t.ver++
	t.seen[reader] = t.ver
	t.mu.Unlock()
	return true, be.Write(p)
}

// Resize makes the terminal cols by rows.
func (t *Terminal) Resize(cols, rows int) error {
	if cols < 2 || rows < 1 || cols > 1000 || rows > 500 {
		return nil
	}
	t.mu.Lock()
	if c, r := t.scr.Size(); c == cols && r == rows || t.ended {
		t.mu.Unlock()
		return nil
	}
	t.scr.Resize(cols, rows)
	be := t.be
	t.changed()
	t.mu.Unlock()
	if be == nil {
		return nil
	}
	return be.Resize(cols, rows)
}

// Stop ends the program.
func (t *Terminal) Stop() {
	t.mu.Lock()
	be, ended := t.be, t.ended
	t.mu.Unlock()
	if !ended && be != nil {
		be.Stop()
	}
}

// Settle waits till the terminal is worth reading (see QuietAsking): ended, or quiet. total: the
// longest it waits (0: Total).
func (t *Terminal) Settle(ctx context.Context, total time.Duration) {
	if total <= 0 {
		total = Total
	}
	deadline := time.Now().Add(total)
	for {
		t.mu.Lock()
		ended, asking, active, ch := t.ended, t.scr.Asking(), t.active, t.change
		t.mu.Unlock()
		if ended {
			return
		}
		quiet := QuietSilent
		if asking {
			quiet = QuietAsking
		}
		now := time.Now()
		wait := min(quiet-now.Sub(active), deadline.Sub(now))
		if wait <= 0 {
			return
		}
		tm := time.NewTimer(wait)
		select {
		case <-ch:
		case <-tm.C:
		case <-ctx.Done():
			tm.Stop()
			return
		}
		tm.Stop()
	}
}

// WaitEnd waits for the program's end, d at most: false, it still runs.
func (t *Terminal) WaitEnd(ctx context.Context, d time.Duration) bool {
	tm := time.NewTimer(d)
	defer tm.Stop()
	for {
		t.mu.Lock()
		ended, ch := t.ended, t.change
		t.mu.Unlock()
		if ended {
			return true
		}
		select {
		case <-ch:
		case <-tm.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// Screen is the terminal as reader reads it now (reader "": nobody's reading is noted): its
// lines (Screen.Lines), all of them or, with last > 0, the last that many; whether it still
// runs, and how it ended.
func (t *Terminal) Screen(reader string, last int) (lines []string, dropped int, running bool, x Exit) {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines, dropped = t.scr.Lines()
	if last > 0 && len(lines) > last {
		dropped += len(lines) - last
		lines = lines[len(lines)-last:]
	}
	if reader != "" {
		t.seen[reader] = t.ver
	}
	return lines, dropped, !t.ended, t.exit
}

// ErrEnded: the terminal's program has ended.
var ErrEnded = errString("the terminal has ended")

// ErrNone: no such terminal.
var ErrNone = errString("no such terminal")

type errString string

func (e errString) Error() string { return string(e) }

// Registry is the terminals there are, by ID.
type Registry struct {
	mu    sync.Mutex
	terms map[string]*Terminal
}

func NewRegistry() *Registry { return &Registry{terms: map[string]*Terminal{}} }

// NewID is an ID no terminal has: t- and four hex digits, short enough to type.
func (r *Registry) NewID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for {
		b := make([]byte, 2)
		_, _ = rand.Read(b)
		id := "t-" + hex.EncodeToString(b)
		if r.terms[id] == nil {
			return id
		}
	}
}

// Add makes the terminal in says (its ID from NewID), of cols by rows, with nothing running in it
// yet: Start gives it its program.
func (r *Registry) Add(in Info, cols, rows int) *Terminal {
	if in.Started.IsZero() {
		in.Started = time.Now()
	}
	t := newTerminal(in, cols, rows)
	r.mu.Lock()
	r.terms[in.ID] = t
	r.mu.Unlock()
	return t
}

// Start gives the terminal the program that runs in it.
func (t *Terminal) Start(be Backend) {
	t.mu.Lock()
	t.be = be
	t.mu.Unlock()
}

// Backend is what runs the terminal's program, or nil before Start.
func (t *Terminal) Backend() Backend {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.be
}

// Drop forgets a terminal (one that could not start).
func (r *Registry) Drop(id string) {
	r.mu.Lock()
	delete(r.terms, id)
	r.mu.Unlock()
}

// Get is terminal id, or nil.
func (r *Registry) Get(id string) *Terminal {
	r.sweep()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.terms[strings.ToLower(id)]
}

// List is the terminals, oldest first.
func (r *Registry) List() []*Terminal {
	r.sweep()
	r.mu.Lock()
	out := make([]*Terminal, 0, len(r.terms))
	for _, t := range r.terms {
		out = append(out, t)
	}
	r.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Started.Equal(out[j].Started) {
			return out[i].Started.Before(out[j].Started)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// sweep forgets the terminals that ended Keep ago.
func (r *Registry) sweep() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, t := range r.terms {
		if ended, _, at := t.Ended(); ended && time.Since(at) > Keep {
			delete(r.terms, id)
		}
	}
}

// IsID reports whether s looks like a terminal's ID.
func IsID(s string) bool {
	if len(s) != 6 || !strings.HasPrefix(s, "t-") {
		return false
	}
	_, err := strconv.ParseUint(s[2:], 16, 16)
	return err == nil
}

// Text is lines as an agent is told them: runs of empty lines made one, and of more than max
// lines (0: any number) the first quarter and the last three, with a line between that says how
// many are left out (and how to read them all). dropped: lines before these no longer kept.
func Text(lines []string, dropped, max int, all string) string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if l == "" && len(out) > 0 && out[len(out)-1] == "" {
			continue
		}
		out = append(out, l)
	}
	var sb strings.Builder
	if dropped > 0 {
		sb.WriteString("[" + strconv.Itoa(dropped) + " earlier lines are not shown]\n")
	}
	if max > 0 && len(out) > max {
		head := max / 4
		tail := max - head
		left := len(out) - max
		note := "[" + strconv.Itoa(left) + " lines left out"
		if all != "" {
			note += ": " + all
		}
		out = append(append(append([]string(nil), out[:head]...), note+"]"), out[len(out)-tail:]...)
	}
	sb.WriteString(strings.Join(out, "\n"))
	return sb.String()
}

// Keys are the keys an agent types by name (ir sh <terminal> --keys …).
var Keys = map[string]string{
	"enter": "\r", "tab": "\t", "esc": "\x1b", "space": " ", "backspace": "\x7f",
	"up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D",
	"home": "\x1b[H", "end": "\x1b[F", "pageup": "\x1b[5~", "pagedown": "\x1b[6~", "delete": "\x1b[3~",
}

// Key is the bytes a named key types: one of Keys, or ctrl-<letter>; ok false: no such key.
func Key(name string) (string, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if k, ok := Keys[name]; ok {
		return k, true
	}
	if rest, ok := strings.CutPrefix(name, "ctrl-"); ok && len(rest) == 1 {
		switch c := rest[0]; {
		case c >= 'a' && c <= 'z':
			return string(rune(c - 'a' + 1)), true
		case c == '[' || c == '\\' || c == ']':
			return string(rune(c - '[' + 0x1b)), true
		}
	}
	return "", false
}
