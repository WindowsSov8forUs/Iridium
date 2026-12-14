package term

import (
	"bytes"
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

// Keep is the time to read an agent's final screen after a natural exit.
var Keep = 10 * time.Minute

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
	Limited  bool // the opener did not have host use on the originating node
	ID       string
	Computer string // the computer it is at ("": Iridium's own)
	Line     string // the command line it runs; "": a person's shell
	Cwd      string
	By       string // who opened it, as shown
	Opener   string // who opened it: the gate ID of the login (or app) it was, or its agent's turn was for
	Session  string // local session, if the agent runs here
	Agent    bool   // also true for a command from a linked node without a local session
	Changed  func() // tell subscribers of an exit or expiry
	Started  time.Time
}

// Terminal is one terminal: its program's bytes as they came (for a page to draw) and the screen
// they make (for an agent to read).
type Terminal struct {
	Info

	mu       sync.Mutex
	be       Backend
	pinned   bool // shown as a tab while running
	registry *Registry
	expiry   *time.Timer // under registry.mu
	raw      []byte
	base     int64 // raw[0]'s place in all the program wrote
	scr      *Screen
	ended    bool
	exit     Exit
	endAt    time.Time
	active   time.Time // when it last wrote, or was last typed to
	// ver grows with everything written and typed; seen is what each reader (an agent's session)
	// last read it at: one that types must have read the screen as it is (Type).
	ver  int64
	seen map[string]int64
	// typed: who pressed Enter in it and when, the last typedMax (WhoTyped): the CLI an agent runs
	// in it is counted to whoever gave it its prompt (internal/cliusage).
	typed  []Typing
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
	if t.ended {
		t.mu.Unlock()
		return
	}
	t.ended, t.exit, t.endAt, t.pinned = true, x, time.Now(), false
	t.ver++
	if t.registry != nil {
		t.registry.ended(t)
	}
	close(t.done)
	t.changed()
	t.mu.Unlock()
	if t.Changed != nil {
		t.Changed()
	}
}

// Pin changes whether a running terminal is a tab.
func (t *Terminal) Pin(on bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended || t.pinned == on {
		return false
	}
	t.pinned = on
	return true
}

// Pinned reports whether the terminal is shown to people (Pin).
func (t *Terminal) Pinned() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pinned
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

// Typing is one Enter typed into a terminal: who typed it, when, and whether by an agent (ir sh
// <id> -- …) rather than by hand.
type Typing struct {
	Who   string // a gate ID: the login (or app) typing, or the one its agent's turn is for
	At    time.Time
	Agent bool
}

// typedMax: the most Enters a terminal remembers; typedSlack: how long after an Enter what it sent
// may be written down with an earlier time (WhoTyped).
const (
	typedMax   = 256
	typedSlack = 2 * time.Second
)

// noteLocked remembers who typed p if it has an Enter in it: a line given to the program. t.mu held.
func (t *Terminal) noteLocked(who string, p []byte, agent bool) {
	if who == "" || !bytes.ContainsAny(p, "\r\n") {
		return
	}
	if len(t.typed) >= typedMax {
		t.typed = append(t.typed[:0], t.typed[len(t.typed)-typedMax+1:]...)
	}
	t.typed = append(t.typed, Typing{Who: who, At: time.Now(), Agent: agent})
}

// WhoTyped is the last Enter typed into the terminal at or before at (give or take typedSlack:
// a line is written down a moment after the Enter that sent it); false when none was.
func (t *Terminal) WhoTyped(at time.Time) (Typing, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	limit := at.Add(typedSlack)
	for i := len(t.typed) - 1; i >= 0; i-- {
		if !t.typed[i].At.After(limit) {
			return t.typed[i], true
		}
	}
	return Typing{}, false
}

// Pid is the process of its program, where it runs on this computer; 0 elsewhere or before it starts.
func (t *Terminal) Pid() int {
	t.mu.Lock()
	be := t.be
	t.mu.Unlock()
	if p, ok := be.(interface{ Pid() int }); ok {
		return p.Pid()
	}
	return 0
}

// Typed is a person's typing (or a page's), by who (a gate ID; "" not known): written to the
// program as it is. Agents' readings of the screen are stale from now, whatever the program does
// with it.
func (t *Terminal) Typed(p []byte, who string) error {
	t.mu.Lock()
	be, ended := t.be, t.ended
	t.ver++
	t.active = time.Now()
	if !ended {
		t.noteLocked(who, p, false)
	}
	t.mu.Unlock()
	if ended || be == nil {
		return ErrEnded
	}
	return be.Write(p)
}

// Type is an agent's typing, as reader, for who (the gate ID its turn is for): done only if reader
// has read the screen as it is now (Screen, or a Type that was done); else nothing is typed (ok
// false), the terminal having changed since, by its program or by somebody else's typing: the
// caller reads it again first.
func (t *Terminal) Type(reader, who string, p []byte) (ok bool, err error) {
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
	t.noteLocked(who, p, true)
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
	t.registry = r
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

// ended runs before Done closes. An agent can come back for its last screen.
// Neither an old exit nor its timer may remove a newer terminal with the same ID.
func (r *Registry) ended(t *Terminal) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.terms[t.ID] != t {
		return
	}
	if !t.Agent && t.Session == "" {
		delete(r.terms, t.ID)
		return
	}
	t.expiry = time.AfterFunc(Keep, func() {
		if r.drop(t.ID, t) && t.Changed != nil {
			t.Changed()
		}
	})
}

// Drop forgets a terminal immediately, cancelling any pending expiry.
func (r *Registry) Drop(id string) { r.drop(id, nil) }

func (r *Registry) drop(id string, want *Terminal) bool {
	id = strings.ToLower(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.terms[id]
	if t == nil || (want != nil && t != want) {
		return false
	}
	if t.expiry != nil {
		t.expiry.Stop()
	}
	delete(r.terms, id)
	return true
}

// Get is terminal id, or nil.
func (r *Registry) Get(id string) *Terminal {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.terms[strings.ToLower(id)]
}

// List is the terminals, oldest first.
func (r *Registry) List() []*Terminal {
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

// IsID reports whether s looks like a terminal's ID: t- and four hex digits; one at another
// Iridium "<node>/<id>", the node by its app's ID (letters and digits).
func IsID(s string) bool {
	if node, id, ok := strings.Cut(s, "/"); ok {
		if node == "" || strings.ContainsFunc(node, func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') }) {
			return false
		}
		s = id
	}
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

// Whole is the most of a command's output an ended one gives at once (ir sh <computer> --
// <line>, kumo 2026-12-07); past it, its first quarter and last three, and a line saying how
// many lines are left out and how to read them all.
const Whole = 64 << 10

// TextBytes is Text cut by size, not lines: past most bytes, whole lines from the start up to a
// quarter of it and from the end up to the rest, with a line between that says how many are left
// out and how to read them all (all).
func TextBytes(lines []string, dropped, most int, all string) string {
	text := Text(lines, dropped, 0, "")
	if most <= 0 || len(text) <= most {
		return text
	}
	out := strings.Split(text, "\n")
	var head, tail, size int
	for head < len(out) && size+len(out[head])+1 <= most/4 {
		size += len(out[head]) + 1
		head++
	}
	for tail < len(out)-head && size+len(out[len(out)-1-tail])+1 <= most {
		size += len(out[len(out)-1-tail]) + 1
		tail++
	}
	limit := strconv.Itoa(most) + " bytes"
	if most%1024 == 0 {
		limit = strconv.Itoa(most>>10) + " KB"
	}
	note := "[" + strconv.Itoa(len(out)-head-tail) + " lines left out, past " + limit
	if all != "" {
		note += ": `" + all + "` shows them"
	}
	return strings.Join(append(append(append([]string(nil), out[:head]...), note+"]"), out[len(out)-tail:]...), "\n")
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
