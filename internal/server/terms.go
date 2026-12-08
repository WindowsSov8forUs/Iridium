package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/cmdline"
	"github.com/kumoSleeping/iridium/internal/pty"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/term"
)

// Terminals (docs/term.md; kumo, 2026-12-04): a program in a pseudo-terminal at a computer,
// Iridium's own or a person's. A person's is a shell, drawn on the page from its bytes
// (GET …/ws); an agent's ir sh runs its command line in one and is told its screen as text
// (TermScreen), reads it and types into it by its ID while it runs. Each is used by those who may
// run command lines at its computer: at Iridium's own, who manages; at a person's, its owner.
func (s *Server) termRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/terms", s.termList)
	mux.HandleFunc("POST /v1/internal/terms", s.termNew)
	mux.HandleFunc("POST /v1/internal/terms/run", s.termRun)
	mux.HandleFunc("GET /v1/internal/terms/{id}", s.termOf(func(w http.ResponseWriter, r *http.Request, t *term.Terminal) {
		reply(w, http.StatusOK, termInfo(t))
	}))
	mux.HandleFunc("GET /v1/internal/terms/{id}/screen", s.termOf(s.termScreen))
	mux.HandleFunc("POST /v1/internal/terms/{id}/input", s.termOf(s.termInput))
	mux.HandleFunc("DELETE /v1/internal/terms/{id}", s.termOf(s.termStop))
	mux.HandleFunc("GET /v1/internal/terms/{id}/ws", s.termOf(s.termSocket))
}

// errNoTerm: no terminal opens at that computer (no pseudo-terminals there, or an executor from
// before them): a command line runs there the older way.
var errNoTerm = errors.New("no terminals at that computer")

// termsAt: c may open and use the terminals at computer ("" Iridium's own): where it may run
// command lines.
func (s *Server) termsAt(c caller, computer string) error {
	if computer == "" {
		if s.manager(c) {
			return nil
		}
		return access.ErrManage
	}
	return s.usesComputer(c, computer)
}

// termUser: c is of a kind that may have terminals at all: the host, a login of ir_web (a guest
// has its own computer's), their agents. Never an app or its logins.
func termUser(c caller) bool { return c.Host() || c.Web() }

var errTermUser = &access.Denied{Reason: "terminals are the host's and ir_web's logins' (and their agents')"}

// termComputer is the computer ref names (computerRef): "" for this node's own, else a
// computer's ID. Another node has none from here (docs/node.md "目标").
func (s *Server) termComputer(ref string) (string, error) {
	id, err := s.computerRef(ref)
	if errors.Is(err, errNoComputer) {
		if node, nerr := s.nodeRef(ref); nerr == nil && node != "" {
			return "", fmt.Errorf("%w: %s is another Iridium: no terminal there from here", errNoComputer, s.nodeName(node))
		}
	}
	return id, err
}

func termInfo(t *term.Terminal) api.Term {
	cols, rows := t.Size()
	out := api.Term{ID: t.ID, Computer: t.Computer, Line: t.Line, Cwd: t.Cwd, By: t.By, Session: t.Session, Cols: cols, Rows: rows, Started: t.Started.UnixMilli()}
	if ended, x, at := t.Ended(); ended {
		out.Ended, out.Exit, out.Signal = at.UnixMilli(), x.Code, x.Signal
	}
	return out
}

// termsChanged tells the pages the terminals changed (one opened, one ended): they fetch
// GET /v1/internal/terms again. The key "terms" carries a count, nothing of them.
func (s *Server) termsChanged() { s.hub.Set("terms", s.termsSeq.Add(1)) }

// termOf lets h act on terminal {id} for a caller that may use its computer's.
func (s *Server) termOf(h func(http.ResponseWriter, *http.Request, *term.Terminal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r)
		if !termUser(c) {
			forbid(w, errTermUser)
			return
		}
		t := s.terms.Get(r.PathValue("id"))
		if t == nil || s.termsAt(c, t.Computer) != nil {
			// One of a computer not the caller's is not there for it.
			refuse(w, http.StatusUnprocessableEntity, "no_such_terminal", "no such terminal (GET internal/terms lists them; one that ended is kept ten minutes)")
			return
		}
		h(w, r, t)
	}
}

func (s *Server) termList(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !termUser(c) {
		forbid(w, errTermUser)
		return
	}
	// ?mine: those the caller opened (ir sh --mine): an agent, its session's; a person, by hand.
	mine := r.URL.Query().Has("mine")
	out := []api.Term{}
	may := map[string]bool{}
	for _, t := range s.terms.List() {
		if mine && !openedBy(t, c) {
			continue
		}
		ok, asked := may[t.Computer]
		if !asked {
			ok = s.termsAt(c, t.Computer) == nil
			may[t.Computer] = ok
		}
		if ok {
			out = append(out, termInfo(t))
		}
	}
	reply(w, http.StatusOK, out)
}

// openedBy: c opened t: an agent, in its session; a person, by hand (not an agent of theirs).
func openedBy(t *term.Terminal, c caller) bool {
	if c.session != "" {
		return t.Session == c.session
	}
	return t.Session == "" && t.Opener == c.ID()
}

// reader is who c is as a terminal's reader: the session an agent runs in, else the person.
func reader(c caller) string {
	if c.session != "" {
		return "session:" + c.session
	}
	return "person:" + c.App + "/" + c.Login
}

// termNew is POST /v1/internal/terms: a person's shell.
func (s *Server) termNew(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	var req api.NewTerm
	if !readJSON(w, r, &req) {
		return
	}
	computer, err := s.termComputer(req.Computer)
	if err == nil {
		err = s.termsAt(c, computer)
	}
	if err == nil && c.byAgent() {
		err = &access.Denied{Reason: "a shell is opened by a person; an agent runs a command line (ir sh)"}
	}
	if err != nil {
		s.termError(w, r, computer, err)
		return
	}
	if req.Cols < 2 || req.Rows < 1 {
		req.Cols, req.Rows = 80, 24
	}
	ctx, cancel := agentCtx(r)
	defer cancel()
	t, err := s.termOpen(ctx, c, computer, "", req.Cwd, min(req.Cols, 1000), min(req.Rows, 500))
	if err != nil {
		s.termError(w, r, computer, err)
		return
	}
	reply(w, http.StatusOK, termInfo(t))
}

// termRun is POST /v1/internal/terms/run: ir sh <computer> -- <line>, and at a Windows computer
// ir cmd and ir ps (kumo, 2026-12-08): there is no terminal there, the line runs to its end.
func (s *Server) termRun(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	var req api.TermRun
	if !readJSON(w, r, &req) {
		return
	}
	if !cmdline.Known(req.With) {
		fail(w, http.StatusBadRequest, "with: sh, cmd or ps")
		return
	}
	req.Line = strings.TrimSpace(req.Line)
	if req.Line == "" && (!req.Shell || cmdline.ForWindows(req.With)) {
		fail(w, http.StatusBadRequest, "no command")
		return
	}
	// No computer: the caller's own place (ownPlace; ir sh C:\x, a folder there).
	computer, err := s.ownPlace(c), error(nil)
	if req.Computer != "" {
		computer, err = s.termComputer(req.Computer)
	}
	if err == nil {
		err = s.termsAt(c, computer)
	}
	if err == nil {
		// As its system is known now (its own hello, or the last it said): the system's own
		// check comes as the line is sent there (MachineShell).
		err = cmdline.Fits(s.systemOf(computer), req.With)
	}
	if err != nil {
		s.termError(w, r, computer, err)
		return
	}
	if cmdline.ForWindows(req.With) {
		if n, most := cmdline.TooLong(req.With, req.Line); most != 0 {
			refuse(w, http.StatusUnprocessableEntity, "line_too_long", fmt.Sprintf("the command line is %d characters: ir %s takes at most %d (Windows' limit on a command line). Copy a script there (ir cp) and run that", n, req.With, most))
			return
		}
		s.runPlain(w, r, computer, req)
		return
	}
	ctx, cancel := agentCtx(r)
	t, err := s.termOpen(ctx, c, computer, req.Line, req.Cwd, term.AgentCols, term.AgentRows)
	cancel()
	if errors.Is(err, errNoTerm) && req.Line != "" {
		s.runPlain(w, r, computer, req)
		return
	}
	if err != nil {
		s.termError(w, r, computer, err)
		return
	}
	t.Settle(r.Context(), time.Duration(req.Wait)*time.Second)
	if r.Context().Err() != nil {
		// Its caller is gone without its ID: nobody would read it, or end it.
		t.Stop()
		return
	}
	reply(w, http.StatusOK, s.screenOf(t, reader(c), true))
}

// screenOf is terminal t as rd reads it now. all: everything it wrote (ended: up to term.Whole,
// kumo 2026-12-07; still running: up to 400 lines; the middle of a longer one left out), else its
// last screen.
func (s *Server) screenOf(t *term.Terminal, rd string, all bool) api.TermScreen {
	last, most := 0, 400
	if !all {
		_, rows := t.Size()
		last, most = rows, 0
	}
	lines, dropped, running, x := t.Screen(rd, last)
	if !all {
		dropped = 0 // it knows it reads the last screen
	}
	full := "ir sh " + t.ID + " --full"
	text := term.Text(lines, dropped, most, full)
	if all && !running {
		text = term.TextBytes(lines, dropped, term.Whole, full)
	}
	out := api.TermScreen{Term: t.ID, Text: text, Running: running, Open: s.openBy(rd)}
	if !running {
		out.Exit, out.Signal, out.Error = x.Code, x.Signal, x.Error
	}
	return out
}

// openBy is how many terminals reader rd's session opened and still run; 0 for a person.
func (s *Server) openBy(rd string) int {
	id, ok := strings.CutPrefix(rd, "session:")
	if !ok {
		return 0
	}
	n := 0
	for _, t := range s.terms.List() {
		if ended, _, _ := t.Ended(); t.Session == id && !ended {
			n++
		}
	}
	return n
}

// termScreen is GET /v1/internal/terms/{id}/screen, ir sh <terminal>: the terminal read, once it
// is worth reading (ended, or quiet); ?full: all it wrote, not the last screen; ?tail=N: its last
// N lines (what scrolled off and the screen); ?now: as it is.
func (s *Server) termScreen(w http.ResponseWriter, r *http.Request, t *term.Terminal) {
	q := r.URL.Query()
	if !q.Has("now") {
		wait, _ := strconv.Atoi(q.Get("wait"))
		t.Settle(r.Context(), time.Duration(wait)*time.Second)
		if r.Context().Err() != nil {
			return
		}
	}
	tail := 0
	if v := q.Get("tail"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "tail takes a number of lines")
			return
		}
		tail = n
	}
	if q.Has("full") || tail > 0 {
		lines, dropped, running, x := t.Screen(reader(callerOf(r)), tail)
		if tail > 0 {
			dropped = 0 // it asked for the last lines
		}
		out := api.TermScreen{Term: t.ID, Text: term.Text(lines, dropped, 0, ""), Running: running, Open: s.openBy(reader(callerOf(r)))}
		if !running {
			out.Exit, out.Signal, out.Error = x.Code, x.Signal, x.Error
		}
		reply(w, http.StatusOK, out)
		return
	}
	reply(w, http.StatusOK, s.screenOf(t, reader(callerOf(r)), false))
}

// termInput is POST /v1/internal/terms/{id}/input, ir sh <terminal> -- <text>: typed only by one
// who has read the terminal as it is (term.Terminal.Type); else the answer is how it is now,
// Refused, and nothing was typed.
func (s *Server) termInput(w http.ResponseWriter, r *http.Request, t *term.Terminal) {
	c := callerOf(r)
	var req api.TermType
	if !readJSON(w, r, &req) {
		return
	}
	var typed strings.Builder
	if req.Text != "" || !req.Raw && len(req.Keys) == 0 {
		typed.WriteString(strings.ReplaceAll(strings.ReplaceAll(req.Text, "\r\n", "\r"), "\n", "\r"))
		if !req.Raw {
			typed.WriteString("\r")
		}
	}
	for _, k := range req.Keys {
		b, ok := term.Key(k)
		if !ok {
			fail(w, http.StatusBadRequest, fmt.Sprintf("no key %q: enter, tab, esc, space, backspace, delete, up, down, left, right, home, end, pageup, pagedown, ctrl-<letter>", k))
			return
		}
		typed.WriteString(b)
	}
	rd := reader(c)
	ok, err := t.Type(rd, c.ID(), []byte(typed.String()))
	if errors.Is(err, term.ErrEnded) {
		out := s.screenOf(t, rd, false)
		out.Refused, out.Error = true, "the terminal has ended: nothing was typed"
		reply(w, http.StatusOK, out)
		return
	}
	if err != nil {
		s.termError(w, r, t.Computer, err)
		return
	}
	if !ok {
		out := s.screenOf(t, rd, false)
		out.Refused = true
		reply(w, http.StatusOK, out)
		return
	}
	s.logf("term: %s typed into %s", c.Name, t.ID)
	t.Settle(r.Context(), time.Duration(req.Wait)*time.Second)
	if r.Context().Err() != nil {
		return
	}
	reply(w, http.StatusOK, s.screenOf(t, rd, false))
}

// termStop is DELETE /v1/internal/terms/{id}: its program ended (a hangup, then for good).
func (s *Server) termStop(w http.ResponseWriter, r *http.Request, t *term.Terminal) {
	t.Stop()
	t.WaitEnd(r.Context(), 5*time.Second)
	reply(w, http.StatusOK, s.screenOf(t, reader(callerOf(r)), false))
}

// termError answers what kept a terminal from opening or being typed to.
func (s *Server) termError(w http.ResponseWriter, r *http.Request, computer string, err error) {
	switch {
	case errors.Is(err, errNoComputer):
		refuse(w, http.StatusUnprocessableEntity, "no_such_computer", err.Error()+". "+s.termPlaces(callerOf(r)))
	case errors.Is(err, errNoTerm):
		refuse(w, http.StatusUnprocessableEntity, "no_terminal", "no terminal opens at that computer (its Iridium is older): only a command line run to its end, ir sh <computer> -- <command line>")
	case errors.Is(err, cmdline.ErrWindows):
		name := s.termName(computer)
		refuse(w, http.StatusUnprocessableEntity, "use_cmd_or_ps", fmt.Sprintf("%s is Windows: no sh, no terminals there. ir cmd %s -- <command line> runs it by cmd.exe, ir ps %s -- <command line> by PowerShell", name, name, name))
	case errors.Is(err, cmdline.ErrNotWindows):
		name := s.termName(computer)
		refuse(w, http.StatusUnprocessableEntity, "use_sh", fmt.Sprintf("%s is not Windows (%s): ir cmd and ir ps are for Windows; ir sh %s -- <command line>", name, cmp.Or(s.systemOf(computer), "not known"), name))
	case errors.Is(err, session.ErrNoPS):
		name := s.termName(computer)
		refuse(w, http.StatusUnprocessableEntity, "ps_unsupported", fmt.Sprintf("the Iridium at %s is older, from before ir ps: update it there. ir cmd %s -- <command line> runs by cmd.exe meanwhile", name, name))
	case errors.Is(err, session.ErrOffline), errors.Is(err, wire.ErrOffline), errors.Is(err, errOffline):
		refuse(w, http.StatusConflict, "offline", s.offlineText(computer))
	case errors.Is(err, session.ErrNoShell), wire.IsCode(err, wire.CodeDenied):
		name := computer
		if info, ok := s.gate().Endpoint(computer); ok {
			name = info.Name
		}
		asked := s.machineDenied(r.Context(), computer, true, "")
		refuse(w, http.StatusForbidden, "no_shell", noShellText(name, asked))
	case errors.As(err, new(*wire.Error)):
		fail(w, http.StatusBadRequest, err.Error())
	default:
		s.error(w, err)
	}
}

// hostOS is the system of this Iridium's own computer (tests play another).
var hostOS = runtime.GOOS

// systemOf is computer's system ("" this Iridium's own): as its hello says, else as it last said
// ("" not known).
func (s *Server) systemOf(computer string) string {
	if computer == "" {
		return hostOS
	}
	if s.Remote != nil {
		if mc := s.Remote.Find(computer); mc != nil {
			if hi, ok := mc.Hello(); ok && hi.OS != "" {
				return hi.OS
			}
		}
	}
	if m := s.computerOf(computer); m != nil {
		return m.OS
	}
	return ""
}

// termName is computer as ir sh takes it: host, or its name.
func (s *Server) termName(computer string) string {
	if computer == "" {
		return "host"
	}
	if info, ok := s.gate().Endpoint(computer); ok && info.Name != "" {
		return info.Name
	}
	return computer
}

// termPlaces says where c may run command lines, by the names ir sh takes: host, and each
// computer that is its to use (one not connected, and one of Windows, said so).
func (s *Server) termPlaces(c caller) string {
	var names []string
	for id, m := range s.computers() {
		info, ok := s.gate().Endpoint(id)
		if !ok || !s.isComputer(info) || s.usesComputer(c, id) != nil {
			continue
		}
		name := cmp.Or(info.Name, id)
		switch {
		case !m.Online:
			name += " (not connected)"
		case m.OS == "windows":
			name += " (Windows: ir cmd, ir ps)"
		}
		names = append(names, name)
	}
	slices.Sort(names)
	if s.termsAt(c, "") == nil {
		host := "host"
		if hostOS == "windows" {
			host += " (Windows: ir cmd, ir ps)"
		}
		names = append([]string{host}, names...)
	}
	if len(names) == 0 {
		return "None is yours to use"
	}
	return "Yours to use: " + strings.Join(names, ", ")
}

// offlineText says computer id is not connected, and since when if that is known.
func (s *Server) offlineText(id string) string {
	name := id
	if info, ok := s.gate().Endpoint(id); ok {
		name = info.Name
	}
	if m := s.computerOf(id); m != nil && m.SeenAt > 0 {
		return fmt.Sprintf("%s is not connected (it last connected %s ago)", name, roughly(time.Since(time.UnixMilli(m.SeenAt))))
	}
	return name + " is not connected"
}

// termWait: how long opening a terminal waits for a computer not connected to come back.
var termWait = 10 * time.Second

// termOpen opens a terminal of cols by rows at computer ("" Iridium's own) for c, running line
// ("": a shell) in cwd ("": the home there). errNoTerm where none opens.
func (s *Server) termOpen(ctx context.Context, c caller, computer, line, cwd string, cols, rows int) (*term.Terminal, error) {
	// Who opened it, as shown: an agent as it is shown (its nick, else its name), not the login
	// its turn is for.
	by := c.Name
	if c.session != "" && s.ch != nil {
		by = cmp.Or(s.ch.Shown(c.session), by)
	}
	in := term.Info{ID: s.terms.NewID(), Computer: computer, Line: line, Cwd: cwd, By: by, Opener: c.ID(), Session: c.session}
	// An agent's (its command line, its shell): nothing pages in it.
	agent := line != "" || c.byAgent()
	if computer == "" {
		env := term.Env(s.m.ShellEnv(), in.ID, agent)
		t := s.terms.Add(in, cols, rows)
		if err := term.Local(t, term.Argv(env, line), env, cwd); err != nil {
			s.terms.Drop(in.ID)
			if errors.Is(err, pty.ErrUnsupported) {
				return nil, errNoTerm
			}
			return nil, &wire.Error{Code: wire.CodeBadRequest, Message: err.Error()}
		}
		s.termOpened(t, c)
		return t, nil
	}
	if s.Remote == nil {
		return nil, session.ErrOffline
	}
	mc := s.Remote.Find(computer)
	if mc == nil {
		return nil, session.ErrOffline
	}
	// Just gone, it may be back in a moment (a proxy's cut, a Mac waking): wait a little for it.
	hi, ok := mc.Hello()
	for wait := time.Now().Add(termWait); !ok && time.Now().Before(wait) && ctx.Err() == nil; hi, ok = mc.Hello() {
		time.Sleep(250 * time.Millisecond)
	}
	switch {
	case !ok:
		return nil, session.ErrOffline
	case !hi.ShellOn():
		return nil, session.ErrNoShell
	case !mc.Has(wire.CapTerm):
		return nil, errNoTerm
	}
	meta, _ := json.Marshal(termMeta{By: in.By, Opener: in.Opener, Session: in.Session})
	t := s.terms.Add(in, cols, rows)
	far := newFarTerm(s, mc, t, -1)
	t.Start(far)
	if err := mc.TermOpen(ctx, wire.TermOpen{Term: in.ID, Line: line, Cwd: cwd, Cols: cols, Rows: rows, Agent: agent, Meta: meta}, far); err != nil {
		far.close()
		s.terms.Drop(in.ID)
		return nil, err
	}
	s.termOpened(t, c)
	return t, nil
}

// termOpened notes a terminal that opened, and tells the pages of it and of its end.
func (s *Server) termOpened(t *term.Terminal, c caller) {
	what := "a shell"
	if t.Line != "" {
		what = "a command line"
	}
	at := "this computer"
	if t.Computer != "" {
		at = t.Computer
	}
	s.logf("term: %s opened %s (%s) at %s", c.Name, t.ID, what, at)
	s.termWatch(t)
}

func (s *Server) termWatch(t *term.Terminal) {
	s.termsChanged()
	go func() {
		<-t.Done()
		s.termsChanged()
	}()
}

// termMeta is what a terminal's executor keeps of it for this side (wire.TermOpen.Meta): who
// opened it, so that an Iridium started again takes it up as it was. One kept by an executor
// before 2026-12-06 may have a "channel" too: terminals are of no channel now, it is not read.
type termMeta struct {
	By      string `json:"by,omitempty"`
	Opener  string `json:"opener,omitempty"`
	Session string `json:"session,omitempty"`
}

// farTerm is a terminal at another computer: what is typed goes there in order, by a goroutine
// of its own (what the terminal answers its program is typed from the connection's reading
// goroutine, which must not wait on the machine); what its program writes comes back to t.
type farTerm struct {
	s  *Server
	mc *remote.Machine
	t  *term.Terminal
	// old: what it wrote before this place is old (a terminal taken up again): fed as a replay.
	old int64

	mu   sync.Mutex
	q    [][]byte
	kick chan struct{}
	end  chan struct{}
	once sync.Once
}

func newFarTerm(s *Server, mc *remote.Machine, t *term.Terminal, old int64) *farTerm {
	f := &farTerm{s: s, mc: mc, t: t, old: old, kick: make(chan struct{}, 1), end: make(chan struct{})}
	go f.pump()
	return f
}

func (f *farTerm) pump() {
	for {
		f.mu.Lock()
		var p []byte
		for _, b := range f.q {
			p = append(p, b...)
		}
		f.q = nil
		f.mu.Unlock()
		if len(p) > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			err := f.mc.TermIn(ctx, f.t.ID, p)
			cancel()
			if err != nil && !errors.Is(err, wire.ErrOffline) {
				f.s.logf("term: typing into %s: %v", f.t.ID, err)
			}
			continue
		}
		select {
		case <-f.kick:
		case <-f.end:
			return
		}
	}
}

func (f *farTerm) close() { f.once.Do(func() { close(f.end) }) }

func (f *farTerm) Write(p []byte) error {
	if _, err := f.mc.Conn(); err != nil {
		return session.ErrOffline
	}
	f.mu.Lock()
	f.q = append(f.q, append([]byte(nil), p...))
	f.mu.Unlock()
	select {
	case f.kick <- struct{}{}:
	default:
	}
	return nil
}

func (f *farTerm) Resize(cols, rows int) error {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = f.mc.TermResize(ctx, f.t.ID, cols, rows)
	}()
	return nil
}

func (f *farTerm) Stop() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := f.mc.TermClose(ctx, f.t.ID); err != nil {
			// Not reached, or it knows no such terminal: there is nothing to wait for.
			f.Exit(wire.TermExit{Term: f.t.ID, Error: "it could not be ended there: " + err.Error()})
		}
	}()
}

// Out and Exit: remote.TermSink.
func (f *farTerm) Out(at int64, data []byte) { f.t.Feed(at, data, at < f.old) }

func (f *farTerm) Exit(e wire.TermExit) {
	f.t.End(term.Exit{Code: e.Code, Signal: e.Signal, Error: e.Error})
	f.mc.TermForget(f.t.ID)
	f.close()
}

// termsSync brings the terminals at machine id, which has just connected, in line with what its
// executor has: those known here hear again from where they left; those it has that are not
// known (this Iridium started again) are taken up as they were; those known that it no longer
// has (it started again) have ended.
func (s *Server) termsSync(id string) {
	if s.Remote == nil {
		return
	}
	mc := s.Remote.Find(id)
	if mc == nil || mc.ID() != id || !mc.Has(wire.CapTerm) {
		return
	}
	if _, err := mc.Conn(); err != nil {
		return
	}
	s.termsMu.Lock()
	defer s.termsMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list, err := mc.TermList(ctx)
	if err != nil {
		return
	}
	there := map[string]bool{}
	for _, st := range list {
		there[st.Term] = true
		t := s.terms.Get(st.Term)
		switch {
		case t != nil && t.Computer == id:
			if ended, _, _ := t.Ended(); ended {
				continue
			}
			if far, ok := t.Backend().(*farTerm); ok {
				_ = mc.TermAttach(ctx, st.Term, t.Offset(), far)
			}
		case t == nil && st.Exit == nil:
			var meta termMeta
			_ = json.Unmarshal(st.Meta, &meta)
			t = s.terms.Add(term.Info{ID: st.Term, Computer: id, Line: st.Line, Cwd: st.Cwd, By: meta.By, Opener: meta.Opener, Session: meta.Session, Started: time.UnixMilli(st.Started)}, max(st.Cols, 2), max(st.Rows, 1))
			far := newFarTerm(s, mc, t, st.End)
			t.Start(far)
			if err := mc.TermAttach(ctx, st.Term, st.Base, far); err != nil {
				far.close()
				s.terms.Drop(st.Term)
				continue
			}
			s.logf("term: took up %s at %s again", st.Term, id)
			s.termWatch(t)
		}
	}
	for _, t := range s.terms.List() {
		if t.Computer == id && !there[t.ID] {
			if ended, _, _ := t.Ended(); !ended {
				t.End(term.Exit{Error: "the Iridium at its computer started again: the terminal is gone"})
				if far, ok := t.Backend().(*farTerm); ok {
					mc.TermForget(t.ID)
					far.close()
				}
			}
		}
	}
}

// runPlain is a command line run where no terminal opens (Windows: ir cmd, ir ps; an executor from
// before terminals), the older way: to its end, its output as it wrote it. Not ended after req.Wait
// seconds (0: term.Total), it is stopped: there is no terminal to leave it in.
func (s *Server) runPlain(w http.ResponseWriter, r *http.Request, computer string, req api.TermRun) {
	total := term.Total
	if req.Wait > 0 {
		total = time.Duration(req.Wait) * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), total)
	defer cancel()
	var st api.ShellStarted
	var run *remote.Run
	var err error
	if computer == "" {
		st, err = s.m.HostShell(ctx, req.With, req.Line, req.Cwd)
	} else {
		st, run, err = s.m.MachineShell(ctx, computer, req.With, req.Line, req.Cwd, true)
	}
	if err != nil {
		s.termError(w, r, computer, err)
		return
	}
	out := api.TermScreen{}
	var text strings.Builder
	cut := func() {
		out.Error = "it had not ended after " + roughly(total) + ": it was stopped (no terminal opens at that computer to leave it running in)"
	}
	if run != nil {
		for {
			ev, err := run.Next(ctx)
			if err != nil {
				sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
				_ = run.Stop(sctx)
				scancel()
				if r.Context().Err() != nil {
					return
				}
				cut()
				break
			}
			text.WriteString(ev.Data)
			if ev.Gone {
				out.Error = "the computer's connection ended: the command line was stopped"
				break
			}
			if ev.Exit != nil {
				out.Exit, out.Error = ev.Exit.Code, ev.Exit.Error
				if ev.Exit.Signal != nil {
					out.Signal = *ev.Exit.Signal
				}
				break
			}
		}
	} else {
		var from int64
		for wait := 100 * time.Millisecond; ; wait = min(wait*3/2, time.Second) {
			o, err := s.m.ShellRead(st.Run, from)
			if err != nil {
				s.shellError(w, err)
				return
			}
			text.WriteString(o.Data)
			from = o.Next
			if o.Done {
				out.Exit, out.Signal, out.Error = o.Code, o.Signal, o.Err
				break
			}
			if o.Data != "" {
				wait = 100 * time.Millisecond
				continue
			}
			select {
			case <-time.After(wait):
				continue
			case <-ctx.Done():
			}
			sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = s.m.ShellStop(sctx, st.Run)
			scancel()
			if r.Context().Err() != nil {
				return
			}
			cut()
			break
		}
	}
	out.Text = strings.TrimRight(text.String(), "\r\n")
	if len(out.Text) > term.Whole {
		// No terminal keeps it to read again: its start and end.
		out.Text = term.TextBytes(strings.Split(out.Text, "\n"), 0, term.Whole, "")
	}
	reply(w, http.StatusOK, out)
}

// termSocket is GET /v1/internal/terms/{id}/ws: the terminal for a page that draws it. Binary
// messages are bytes: down, what its program wrote, from place ?from (0: all that is kept); up,
// what is typed. Text messages are JSON: down {"t":"hello","cols","rows","at"} first, then
// {"t":"size","cols","rows"} when its size changes, {"t":"cut","at"} when the bytes do not go on
// from the last (some were not kept: the page starts its drawing again), {"t":"exit",…} at its
// end; up {"t":"resize","cols","rows"}. A person's alone: an agent reads the screen.
func (s *Server) termSocket(w http.ResponseWriter, r *http.Request, t *term.Terminal) {
	if c := callerOf(r); c.byAgent() {
		forbid(w, errors.New("a terminal's bytes are for a page; an agent reads its screen (ir sh "+t.ID+")"))
		return
	}
	// The page's own origin only (the default check): a terminal is typed to through this.
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Who types here: a CLI agent given its prompt by them is counted to them (cliusage).
	who := callerOf(r).ID()
	from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	type msg struct {
		T      string `json:"t"`
		Cols   int    `json:"cols,omitempty"`
		Rows   int    `json:"rows,omitempty"`
		At     int64  `json:"at"`
		Exit   *int   `json:"exit,omitempty"`
		Signal string `json:"signal,omitempty"`
		Error  string `json:"error,omitempty"`
	}
	say := func(m msg) error {
		b, _ := json.Marshal(m)
		wctx, wcancel := context.WithTimeout(ctx, 30*time.Second)
		defer wcancel()
		return ws.Write(wctx, websocket.MessageText, b)
	}
	go func() {
		defer cancel()
		for {
			typ, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				_ = t.Typed(data, who)
				continue
			}
			var m msg
			if json.Unmarshal(data, &m) == nil && m.T == "resize" {
				_ = t.Resize(m.Cols, m.Rows)
			}
		}
	}()
	cols, rows := t.Size()
	p, next, _, more := t.Read(from)
	// The hello says where its bytes start: not at ?from where that was not kept.
	if say(msg{T: "hello", Cols: cols, Rows: rows, At: next - int64(len(p))}) != nil {
		return
	}
	told := false
	// read takes what its program wrote since, saying so first when it does not go on from the last.
	read := func() bool {
		var cut bool
		p, next, cut, more = t.Read(next)
		return !cut || say(msg{T: "cut", At: next - int64(len(p))}) == nil
	}
	for {
		for len(p) > 0 {
			n := min(len(p), 64<<10)
			wctx, wcancel := context.WithTimeout(ctx, 30*time.Second)
			err := ws.Write(wctx, websocket.MessageBinary, p[:n])
			wcancel()
			if err != nil {
				return
			}
			p = p[n:]
		}
		if c, r := t.Size(); c != cols || r != rows {
			cols, rows = c, r
			if say(msg{T: "size", Cols: cols, Rows: rows}) != nil {
				return
			}
		}
		if ended, x, _ := t.Ended(); ended && !told {
			// All it wrote first: read once more before its end is said.
			if !read() {
				return
			}
			if len(p) > 0 {
				continue
			}
			told = true
			if say(msg{T: "exit", Exit: x.Code, Signal: x.Signal, Error: x.Error}) != nil {
				return
			}
		}
		select {
		case <-more:
		case <-ctx.Done():
			return
		}
		if !read() {
			return
		}
	}
}
