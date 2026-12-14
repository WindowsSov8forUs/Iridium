package executor

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/pty"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/term"
)

// Terminals (wire.CapTerm, docs/term.md): a program in a pseudo-terminal, which outlives the
// connection that opened it. What it writes is pushed as it comes (term.out) and the last of it
// kept, so that a connection made again hears from where it left (term.attach).

// termKeep: the most of a terminal's output kept for a connection that comes back.
const termKeep = 1 << 20

// termChunk: the most one term.out carries.
const termChunk = 32 << 10

// termLinger: how long after its program ends a terminal is still read, for what that left
// running in it. termGrace: how long term.close waits after the hangup before it ends for good.
var (
	termLinger = 2 * time.Second
	termGrace  = 2 * time.Second
)

type terminal struct {
	open    wire.TermOpen
	started time.Time
	p       *pty.PTY
	done    chan struct{} // its program ended
	closing bool          // explicit close: no reconnect window

	// mu is held while its output is pushed, so that what a connection hears is in order: all
	// that was kept, then what comes.
	mu     sync.Mutex
	c      *wire.Conn
	buf    []byte
	base   int64
	exit   *wire.TermExit
	expiry *time.Timer
}

func (e *Executor) termCall(method string, params json.RawMessage) (any, error) {
	e.mu.Lock()
	c := e.conn
	e.mu.Unlock()
	switch method {
	case "term.open":
		var p wire.TermOpen
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, bad("%v", err)
		}
		return e.termOpen(c, p)
	case "term.list":
		return e.termList(), nil
	}
	var p struct {
		wire.TermAttach
		Data       []byte
		Cols, Rows int
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, bad("%v", err)
	}
	e.mu.Lock()
	t := e.terms[p.Term]
	e.mu.Unlock()
	if t == nil {
		return nil, &wire.Error{Code: wire.CodeNotFound, Message: p.Term}
	}
	switch method {
	case "term.in":
		if _, err := t.p.Write(p.Data); err != nil {
			return nil, bad("%v", err)
		}
	case "term.resize":
		if p.Cols >= 2 && p.Rows >= 1 {
			_ = t.p.Resize(p.Cols, p.Rows)
			t.mu.Lock()
			t.open.Cols, t.open.Rows = p.Cols, p.Rows
			t.mu.Unlock()
		}
	case "term.close":
		e.endTerm(t)
	case "term.attach":
		t.attach(c, p.From)
	default:
		return nil, &wire.Error{Code: wire.CodeUnsupported, Message: method}
	}
	return struct{}{}, nil
}

// termEnv is terminal id's IRIDIUM_TERM here: <the Iridium that opened it>/<id> (its address's
// host), so that an Iridium run at this computer too takes no CLI agent in it for one in a
// terminal of its own (discover termOf), nor credits who typed there.
func (e *Executor) termEnv(id string) string {
	host := "far"
	if u, err := url.Parse(e.o.URL); err == nil && u.Host != "" {
		host = u.Host
	}
	return host + "/" + id
}

func (e *Executor) termOpen(c *wire.Conn, p wire.TermOpen) (any, error) {
	if !e.shellOn() {
		e.deny(Denial{What: DeniedShell})
		return nil, &wire.Error{Code: wire.CodeDenied, Message: "command lines do not run here: its owner turned them off"}
	}
	if p.Term == "" || p.Cols < 2 || p.Rows < 1 {
		return nil, bad("bad terminal")
	}
	e.mu.Lock()
	if e.terms[p.Term] != nil {
		e.mu.Unlock()
		return nil, &wire.Error{Code: wire.CodeExists, Message: p.Term}
	}
	e.mu.Unlock()
	env := term.Env(startEnv(helloEnv(e.o.Env), e.o.Env), e.termEnv(p.Term), p.Agent)
	cwd := p.Cwd
	if cwd == "" {
		if cwd = e.o.Home; cwd == "" {
			cwd, _ = os.UserHomeDir()
		}
	}
	argv := term.Argv(env, p.Line)
	if lp := lookPath(argv[0], env); lp != "" {
		argv[0] = lp
	}
	pt, err := pty.Start(argv, env, cwd, p.Cols, p.Rows)
	if err != nil {
		return nil, bad("%v", err)
	}
	t := &terminal{open: p, started: time.Now(), p: pt, c: c, done: make(chan struct{})}
	e.mu.Lock()
	e.terms[p.Term] = t
	e.mu.Unlock()
	go e.runTerm(t)
	e.o.Logf("executor: opened a terminal (%s)", p.Term)
	return struct{}{}, nil
}

func (e *Executor) runTerm(t *terminal) {
	read := make(chan struct{})
	go func() {
		defer close(read)
		buf := make([]byte, termChunk)
		for {
			n, err := t.p.Read(buf)
			if n > 0 {
				t.wrote(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	ps, err := t.p.Wait()
	close(t.done)
	select {
	case <-read:
	case <-time.After(termLinger):
	}
	_ = t.p.Close()
	select {
	case <-read:
	case <-time.After(time.Second):
	}
	e.finishTerm(t, term.ExitOf(ps, err))
}

// finishTerm follows the final output, including bytes drained after Wait.
// Only an agent's natural exit needs a window for a disconnected reader.
func (e *Executor) finishTerm(t *terminal, x term.Exit) {
	t.mu.Lock()
	t.exit = &wire.TermExit{Term: t.open.Term, Code: x.Code, Signal: x.Signal, Error: x.Error}
	if t.c != nil {
		_ = t.c.Notify(context.Background(), "term.exit", t.exit)
	}
	keep := t.open.Agent && !t.closing
	if keep {
		t.expiry = time.AfterFunc(term.Keep, func() { e.forgetTerm(t) })
	}
	t.mu.Unlock()
	if !keep {
		e.forgetTerm(t)
	}
}

func (e *Executor) forgetTerm(t *terminal) {
	e.mu.Lock()
	if e.terms[t.open.Term] == t {
		delete(e.terms, t.open.Term)
	}
	e.mu.Unlock()
	t.mu.Lock()
	if t.expiry != nil {
		t.expiry.Stop()
	}
	t.buf, t.c = nil, nil
	t.mu.Unlock()
}

// wrote keeps p and pushes it to the connection that hears of the terminal.
func (t *terminal) wrote(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.exit != nil {
		return
	}
	at := t.base + int64(len(t.buf))
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - termKeep; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
		t.base += int64(over)
	}
	if t.c != nil {
		if t.c.Notify(context.Background(), "term.out", wire.TermOut{Term: t.open.Term, At: at, Data: p}) != nil {
			t.c = nil // gone: the next one attaches
		}
	}
}

// attach makes c the connection that hears of the terminal: first what is kept from place from.
func (t *terminal) attach(c *wire.Conn, from int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.c = c
	if c == nil {
		return
	}
	end := t.base + int64(len(t.buf))
	if from < t.base || from > end {
		from = t.base
	}
	for at := from; at < end; {
		n := min(int64(termChunk), end-at)
		if c.Notify(context.Background(), "term.out", wire.TermOut{Term: t.open.Term, At: at, Data: t.buf[at-t.base : at-t.base+n]}) != nil {
			t.c = nil
			return
		}
		at += n
	}
	if t.exit != nil {
		_ = c.Notify(context.Background(), "term.exit", t.exit)
	}
}

// endTerm hangs up a running program or releases its retained screen.
func (e *Executor) endTerm(t *terminal) {
	t.mu.Lock()
	if t.closing {
		t.mu.Unlock()
		return
	}
	t.closing = true
	ended := t.exit != nil
	t.mu.Unlock()
	if ended {
		e.forgetTerm(t)
		return
	}
	t.p.Hangup()
	go func() {
		select {
		case <-t.done:
		case <-time.After(termGrace):
			t.p.Kill()
		}
	}()
}

func (t *terminal) state() wire.TermState {
	t.mu.Lock()
	defer t.mu.Unlock()
	return wire.TermState{TermOpen: t.open, Started: t.started.UnixMilli(), Base: t.base, End: t.base + int64(len(t.buf)), Exit: t.exit}
}

func (e *Executor) termList() wire.TermList {
	ts := e.allTerms()
	out := wire.TermList{Terms: make([]wire.TermState, 0, len(ts))}
	for _, t := range ts {
		out.Terms = append(out.Terms, t.state())
	}
	sort.Slice(out.Terms, func(i, j int) bool { return out.Terms[i].Started < out.Terms[j].Started })
	return out
}

// dropTerms: c is gone; the terminals it heard of run on, heard by nobody till one attaches.
func (e *Executor) dropTerms(c *wire.Conn) {
	for _, t := range e.allTerms() {
		t.mu.Lock()
		if t.c == c {
			t.c = nil
		}
		t.mu.Unlock()
	}
}

func (e *Executor) allTerms() []*terminal {
	e.mu.Lock()
	defer e.mu.Unlock()
	ts := make([]*terminal, 0, len(e.terms))
	for _, t := range e.terms {
		ts = append(ts, t)
	}
	return ts
}

// endTerms ends every terminal: the executor closes, or its owner turned command lines off.
func (e *Executor) endTerms() {
	for _, t := range e.allTerms() {
		e.endTerm(t)
	}
}
