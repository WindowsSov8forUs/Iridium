package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/place"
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
	mux.HandleFunc("POST /v1/internal/terms/{id}/pin", s.termOf(s.termPin))
	mux.HandleFunc("DELETE /v1/internal/terms/{id}", s.termOf(s.termStop))
	mux.HandleFunc("GET /v1/internal/terms/{id}/ws", s.termOf(s.termSocket))
}

// errNoTerm: no terminal opens at that computer (no pseudo-terminals there, or an executor from
// before them): a command line runs there the older way.
var errNoTerm = errors.New("no terminals at that computer")

// termsAt: c may open and use the terminals at computer ("" Iridium's own): where it may run
// command lines. Iridium's own: one not a guest; another Iridium's people (#4334); an agent run
// here or reached over a Link, of a turn of one not a guest where it acts (hostAgent), or of a turn
// of another Iridium's (its person's, or its own: what its people may, its agents' turns may; the
// computers its agent is told list this host for it, #1164).
func (s *Server) termsAt(c caller, computer string) error {
	if computer == "" {
		if s.nonGuest(c) || s.linkRights(c).Bash || s.hostAgent(c, nil) {
			return nil
		}
		return access.ErrManage
	}
	return s.usesComputer(c, computer)
}

// termUser: c is of a kind that may have terminals at all: the host, a login of this node (a guest
// has its own computer's), their agents, another Iridium's logins. Never another app or its
// logins.
func (s *Server) termUser(c caller) bool { return c.Host() || c.Web() || s.linkRights(c).Bash }

// opener is who c is as a terminal's opener: a login of this node, the host, an app's login (not the
// app, which every login of it is).
func (s *Server) opener(c caller) string {
	if !c.Web() && !c.Host() && c.Login != "" {
		return s.loginID(c.App, c.Login)
	}
	return c.ID()
}

var errTermUser = &access.Denied{Reason: "terminals are the host's and people's (and their agents')"}

// termComputer is where ref names for c (an ID, or a place's prefix: placeID): this node's own, a
// computer here, or the host of another Iridium linked here, which decides (nodeTermSend; kumo,
// 2026-12-09, #4334: every host of a Link). A computer at another Iridium is its person's, in
// the turns called from there; one at the Iridium that called c's turn is there (callerPlace
// sends it on).
func (s *Server) termComputer(c caller, ref string) (placeAt, error) {
	at, err := s.placeID(c, ref)
	switch {
	case err != nil:
	case at.Kind == placeNode && at.Computer != "":
		err = fmt.Errorf("%w: %s is used in its owner's turns at %s only", errNoComputer, place.At(at.Computer, s.nodeName(at.ID)), s.nodeName(at.ID))
	case at.Kind == placeCaller:
		err = fmt.Errorf("%w: %s, at the Iridium this turn was called from", errOffline, at.ID)
	}
	return at, err
}

// errTermPage: a shell is a person's; an agent's ir, and another Iridium's agent (agentAsks), open none.
var errTermPage = &access.Denied{Reason: "a shell is opened by a person; an agent runs a command line (ir sh)"}

// nodeTermSend sends r, about the terminals at the host of Iridium app (path there), on by this
// one's link to it (nodeSend), that one deciding as for its host (termsAt). Who asks is who
// nodeSend carries for any route (linkLogin): a person by their login there, an agent by its own
// ("agent:<session>"), an agent still there (agentAsks). A terminal there is named here as that
// Iridium's channels are, "<app>/<id>" (remoteID; termHere).
func (s *Server) nodeTermSend(w http.ResponseWriter, r *http.Request, app, path string) {
	s.nodeSend(w, r, app, path, nil, termHere)
}

// agentAsks: an agent sent c, not a person: its ir here (byAgent), or another Iridium's agent by
// its login of that Iridium's app ("agent:<session>": linkLogin).
func (s *Server) agentAsks(c caller) bool {
	return c.byAgent() || strings.HasPrefix(c.Login, "agent:") && s.isLinkCaller(c)
}

// nodeTermID is terminal id of Iridium app as named here.
func nodeTermID(app, id string) string { return app + "/" + id }

// nodeTermList is GET internal/terms?node=<node>: the terminals r's caller opened at the host of
// Iridium node (its name or app ID, as ?node is everywhere: nodeRef), as that one lists them to
// it (GET internal/terms?mine there, nodeSend), named as here (termHere). Each node is asked for
// by itself, by who lists (ir sh), so that this Iridium's own list waits on none; one not
// connected is not asked: offline. It answers within remoteWait. False: node is this one.
func (s *Server) nodeTermList(w http.ResponseWriter, r *http.Request, node string) bool {
	app, err := s.nodeRef(node)
	if placeError(w, err) {
		return true
	}
	if app == "" {
		return false
	}
	if id, linked := "", false; s.linkc != nil {
		if id, linked = s.linkc.Of(app); linked && !s.linkc.Online(id) {
			placeError(w, fmt.Errorf("%w: %s", errOffline, s.nodeName(app)))
			return true
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), remoteWait)
	defer cancel()
	r = r.Clone(ctx)
	r.URL.RawQuery = "mine"
	s.nodeSend(w, r, app, "/v1/internal/terms", nil, termHere)
	return true
}

// termHere is raw, a terminal (api.Term; a list of them) or its screen (api.TermScreen) as Iridium n.app answers
// it, as named here: its ID "<app>/<id>", in what its text says to run too; its computer, that
// Iridium's host, by that Iridium's app.
func termHere(n nodeIDs, raw []byte) []byte {
	var l []json.RawMessage
	if json.Unmarshal(raw, &l) == nil {
		for i := range l {
			l[i] = termHere(n, l[i])
		}
		out, _ := json.Marshal(l)
		return out
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return raw
	}
	var id string
	switch {
	case json.Unmarshal(m["term"], &id) == nil && id != "":
		m["term"], _ = json.Marshal(nodeTermID(n.app, id))
		var text string
		if json.Unmarshal(m["text"], &text) == nil {
			m["text"], _ = json.Marshal(strings.ReplaceAll(text, "ir sh "+id+" ", "ir sh "+nodeTermID(n.app, id)+" "))
		}
	case json.Unmarshal(m["id"], &id) == nil && id != "":
		m["id"], _ = json.Marshal(nodeTermID(n.app, id))
		m["computer"], _ = json.Marshal(n.app)
	default:
		return raw
	}
	out, _ := json.Marshal(m)
	return out
}

// nodeTerm serves r, about terminal id at Iridium app ("<app>/<id>" here), there (nodeTermSend);
// its bytes (…/ws) by a socket to it there (nodeTermSocket).
func (s *Server) nodeTerm(w http.ResponseWriter, r *http.Request, app, id string) {
	_, sub, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/v1/internal/terms/"), "/")
	path := "/v1/internal/terms/" + url.PathEscape(id)
	if sub != "" {
		path += "/" + sub
	}
	if sub == "ws" {
		s.nodeTermSocket(w, r, app, path)
		return
	}
	s.nodeTermSend(w, r, app, path)
}

// nodeTermSocket is GET internal/terms/{id}/ws of a terminal at Iridium app: the page's socket
// here and one to that Iridium's (path there, by this one's link as the person's login there:
// link.Client.Send), each message of one given to the other till either ends. That Iridium's
// refusal is the answer.
func (s *Server) nodeTermSocket(w http.ResponseWriter, r *http.Request, app, path string) {
	c := callerOf(r)
	if s.agentAsks(c) {
		forbid(w, errors.New("a terminal's bytes are for a page; an agent reads its screen (ir sh "+r.PathValue("id")+")"))
		return
	}
	if err := s.readsShared(c, app); err != nil {
		forbid(w, err)
		return
	}
	id, linked := "", false
	if s.linkc != nil {
		id, linked = s.linkc.Of(app)
	}
	if !linked {
		placeError(w, errNoNode)
		return
	}
	as := s.linkLogin(c, app)
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	via := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		out, err := http.NewRequestWithContext(req.Context(), req.Method, path, nil)
		if err != nil {
			return nil, err
		}
		out.Header = req.Header.Clone()
		return s.linkc.Send(req.Context(), id, &as, out)
	})}
	far, resp, err := websocket.Dial(ctx, "ws://node"+path, &websocket.DialOptions{HTTPClient: via})
	if err != nil {
		if resp == nil {
			placeError(w, errOffline)
			return
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		w.Header().Set("Content-Type", cmp.Or(resp.Header.Get("Content-Type"), "application/json"))
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(raw)
		return
	}
	defer far.CloseNow()
	// The page's own origin only (the default check), as for a terminal here.
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	pump := func(from, to *websocket.Conn) {
		defer cancel()
		from.SetReadLimit(1 << 22)
		for {
			typ, data, err := from.Read(ctx)
			if err != nil {
				var ce websocket.CloseError
				if errors.As(err, &ce) {
					_ = to.Close(ce.Code, ce.Reason)
				}
				return
			}
			if to.Write(ctx, typ, data) != nil {
				return
			}
		}
	}
	go pump(ws, far)
	pump(far, ws)
}

// roundTrip is a function as an http.RoundTripper.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func termInfo(t *term.Terminal) api.Term {
	cols, rows := t.Size()
	out := api.Term{ID: t.ID, Computer: t.Computer, Line: t.Line, Cwd: t.Cwd, By: t.By, Session: t.Session, Cols: cols, Rows: rows, Started: t.Started.UnixMilli(), Pinned: t.Pinned()}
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
		if app, id, ok := s.remoteID(r.PathValue("id")); ok {
			s.nodeTerm(w, r, app, id)
			return
		}
		if !s.termUser(c) && !s.agentHere(c, nil) {
			forbid(w, errTermUser)
			return
		}
		t := s.terms.Get(r.PathValue("id"))
		if t == nil || s.termsAt(c, t.Computer) != nil {
			// One of a computer not the caller's is not there for it.
			refuse(w, http.StatusUnprocessableEntity, "no_such_terminal", "no such terminal (GET internal/terms lists them; an agent's final screen is kept for ten minutes after a natural exit)")
			return
		}
		h(w, r, t)
	}
}

func (s *Server) termList(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.termUser(c) && !s.agentHere(c, nil) {
		forbid(w, errTermUser)
		return
	}
	// ?node: those the caller opened at another Iridium's host, asked there.
	if node := r.URL.Query().Get("node"); node != "" && s.nodeTermList(w, r, node) {
		return
	}
	// ?mine: those the caller opened (ir sh --mine): an agent, its session's; a person, by hand.
	mine := r.URL.Query().Has("mine")
	out := []api.Term{}
	may := map[string]bool{}
	for _, t := range s.terms.List() {
		if mine && !s.openedBy(t, c) {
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
func (s *Server) openedBy(t *term.Terminal, c caller) bool {
	if c.session != "" {
		return t.Session == c.session
	}
	return t.Session == "" && t.Opener == s.opener(c)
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
	at, err := s.termComputer(c, req.Computer)
	computer := at.ID
	if err == nil && at.Kind != placeNode {
		err = s.termsAt(c, computer)
	}
	if err == nil && s.agentAsks(c) {
		err = errTermPage
	}
	if err != nil {
		s.termError(w, r, computer, err)
		return
	}
	if at.Kind == placeNode {
		req.Computer = gate.HostID
		setJSON(r, req)
		s.nodeTermSend(w, r, at.ID, "/v1/internal/terms")
		return
	}
	if req.Cols < 2 || req.Rows < 1 {
		req.Cols, req.Rows = 80, 24
	}
	ctx, cancel := agentCtx(r)
	defer cancel()
	t, err := s.termOpen(ctx, c, computer, "", req.Cwd, min(req.Cols, 1000), min(req.Rows, 500), true)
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
	// A folder with no place (ir sh C:\x): not whole.
	computer, err := "", error(nil)
	if req.Computer == "" && req.Cwd != "" {
		err = s.bareWhole(c, req.Cwd)
	} else {
		var at placeAt
		at, err = s.termComputer(c, req.Computer)
		if computer = at.ID; err == nil && at.Kind == placeNode {
			req.Computer = gate.HostID
			setJSON(r, req)
			s.nodeTermSend(w, r, at.ID, "/v1/internal/terms/run")
			return
		}
	}
	if err == nil {
		err = s.termsAt(c, computer)
	}
	if err == nil {
		// As its system is known now (its own hello, or the last it said): the system's own
		// check comes as the line is sent there (RunLine).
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
	t, err := s.termOpen(ctx, c, computer, req.Line, req.Cwd, term.AgentCols, term.AgentRows, req.Pin)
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

// termPin is POST /v1/internal/terms/{id}/pin: the terminal shown to people or not (kumo,
// 2026-12-09): ir sh <terminal> --pin; a person's × on its tab.
func (s *Server) termPin(w http.ResponseWriter, r *http.Request, t *term.Terminal) {
	var req api.TermPin
	if !readJSON(w, r, &req) {
		return
	}
	changed := t.Pin(req.Pin)
	info := termInfo(t)
	if !req.Pin && info.Ended != 0 {
		s.dropTerm(t)
	} else if changed {
		s.termsChanged()
	}
	reply(w, http.StatusOK, info)
}

// termStop returns the final screen once, then forgets the terminal for everyone.
func (s *Server) termStop(w http.ResponseWriter, r *http.Request, t *term.Terminal) {
	t.Stop()
	t.WaitEnd(r.Context(), 5*time.Second)
	screen := s.screenOf(t, reader(callerOf(r)), false)
	s.dropTerm(t)
	reply(w, http.StatusOK, screen)
}

// dropTerm also releases a final screen retained at the executor. A live
// program already sent term.close through Stop before we waited for its exit.
func (s *Server) dropTerm(t *term.Terminal) {
	s.terms.Drop(t.ID)
	s.termsChanged()
	if far, ok := t.Backend().(*farTerm); ok {
		far.stop.Do(far.closeRemote)
	}
}

// termError answers what kept a terminal from opening or being typed to.
func (s *Server) termError(w http.ResponseWriter, r *http.Request, computer string, err error) {
	switch {
	case errors.Is(err, errNoComputer):
		refuse(w, http.StatusUnprocessableEntity, "no_such_computer", err.Error()+". "+s.termPlaces(r.Context(), callerOf(r)))
	case errors.Is(err, errNotOwner):
		refuse(w, http.StatusForbidden, "no_permission", err.Error()+". "+s.termPlaces(r.Context(), callerOf(r)))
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

// termName is computer ("" this node's host) as ir sh takes it: <computer>@<this node>.
func (s *Server) termName(computer string) string {
	return place.At(s.placeName(computer), s.ownName())
}

// termPlaces says where c may run command lines, by the names ir sh takes: host, and each
// computer that is its to use (one not connected, and one of Windows, said so).
func (s *Server) termPlaces(ctx context.Context, c caller) string {
	if ir := s.calledAt(c); ir != "" {
		return s.farPlaces(ctx, c, ir)
	}
	names := s.localPlaces(c)
	if len(names) == 0 {
		return "None is yours to use"
	}
	return "Yours to use: " + strings.Join(names, ", ")
}

// localPlaces are the computers here c may use, host first, each as it is listed.
func (s *Server) localPlaces(c caller) []string {
	var names []string
	for id, m := range s.computers() {
		info, ok := s.gate().Endpoint(id)
		if !ok || !s.isComputer(info) || !s.can(c.Identity, info.ID).Bash {
			continue
		}
		names = append(names, farLabel(place.At(cmp.Or(info.Name, id), s.ownName()), m.OS, !m.Online))
	}
	slices.Sort(names)
	if s.termsAt(c, "") == nil {
		host := place.At("", s.ownName())
		if hostOS == "windows" {
			host += " (Windows: ir cmd, ir ps)"
		}
		names = append([]string{host}, names...)
	}
	return names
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

// termOpen opens a terminal of cols by rows at computer ("" Iridium's own) for c, running line
// ("": a shell) in cwd ("": the home there), pinned (shown to people) or not. errNoTerm where none
// opens.
func (s *Server) termOpen(ctx context.Context, c caller, computer, line, cwd string, cols, rows int, pin bool) (*term.Terminal, error) {
	// Who opened it, as shown: an agent as it is shown (its nick, else its name), not the login
	// its turn is for.
	by := c.Name
	if c.session != "" && s.ch != nil {
		by = cmp.Or(s.ch.Shown(c.session), by)
	}
	in := term.Info{ID: s.terms.NewID(), Computer: computer, Line: line, Cwd: cwd, By: by, Opener: s.opener(c), Limited: c.Limited, Session: c.session}
	// An agent's (its command line, its shell): nothing pages in it.
	agent := line != "" || s.agentAsks(c)
	in.Agent, in.Changed = agent, s.termsChanged
	if computer == "" {
		env := term.Env(s.m.ShellEnv(), in.ID, agent)
		t := s.terms.Add(in, cols, rows)
		t.Pin(pin)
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
	mc, _, err := session.ShellComputer(ctx, s.Remote, computer)
	if err != nil {
		return nil, err
	}
	if !mc.Has(wire.CapTerm) {
		return nil, errNoTerm
	}
	meta, _ := json.Marshal(termMeta{By: in.By, Opener: in.Opener, Limited: in.Limited, Session: in.Session, Pinned: pin})
	t := s.terms.Add(in, cols, rows)
	t.Pin(pin)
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
	s.termsChanged()
}

// termMeta is what a terminal's executor keeps of it for this side (wire.TermOpen.Meta): who
// opened it, so that an Iridium started again takes it up as it was. One kept by an executor
// before 2026-12-06 may have a "channel" too: terminals are of no channel now, it is not read.
// Pinned as it was opened: one pinned or unpinned later is taken up as it opened.
type termMeta struct {
	Limited bool   `json:"limited,omitempty"`
	By      string `json:"by,omitempty"`
	Opener  string `json:"opener,omitempty"`
	Session string `json:"session,omitempty"`
	Pinned  bool   `json:"pinned,omitempty"`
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
	stop sync.Once // term.close, for either a running process or its retained screen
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
	f.stop.Do(func() { go f.closeRemote() })
}

func (f *farTerm) closeRemote() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := f.mc.TermClose(ctx, f.t.ID); err != nil {
		// A disconnected executor expires an already ended screen on its own.
		if ended, _, _ := f.t.Ended(); !ended {
			f.Exit(wire.TermExit{Term: f.t.ID, Error: "it could not be ended there: " + err.Error()})
		}
	}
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
				if err := mc.TermAttach(ctx, st.Term, t.Offset(), far); wire.IsCode(err, wire.CodeNotFound) {
					delete(there, st.Term) // the shell exited between list and attach
				}
			}
		case t == nil && st.Exit == nil:
			var meta termMeta
			_ = json.Unmarshal(st.Meta, &meta)
			t = s.terms.Add(term.Info{ID: st.Term, Computer: id, Line: st.Line, Cwd: st.Cwd, By: meta.By, Opener: meta.Opener, Limited: meta.Limited, Session: meta.Session, Agent: st.Agent, Changed: s.termsChanged, Started: time.UnixMilli(st.Started)}, max(st.Cols, 2), max(st.Rows, 1))
			t.Pin(meta.Pinned)
			far := newFarTerm(s, mc, t, st.End)
			t.Start(far)
			if err := mc.TermAttach(ctx, st.Term, st.Base, far); err != nil {
				mc.TermForget(st.Term)
				far.close()
				s.terms.Drop(st.Term)
				continue
			}
			s.logf("term: took up %s at %s again", st.Term, id)
			s.termsChanged()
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
	run, err := s.m.RunLine(ctx, computer, req.With, req.Line, req.Cwd)
	if err != nil {
		s.termError(w, r, computer, err)
		return
	}
	out := api.TermScreen{}
	var text strings.Builder
	for {
		ev, err := run.Next(ctx)
		if err != nil && ctx.Err() == nil {
			s.shellError(w, err)
			return
		}
		if err != nil {
			sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = run.Stop(sctx)
			scancel()
			if r.Context().Err() != nil {
				return
			}
			out.Error = "it had not ended after " + roughly(total) + ": it was stopped (no terminal opens at that computer to leave it running in)"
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
	out.Text = strings.TrimRight(text.String(), "\r\n")
	if len(out.Text) > term.Whole {
		// No terminal keeps it to read again: its start and end.
		out.Text = term.TextBytes(strings.Split(out.Text, "\n"), 0, term.Whole, "")
	}
	reply(w, http.StatusOK, out)
}

// termSocks are the terminal sockets open at the computers joined here (termSocket): whose each
// is, and how it ends. As who uses a computer changes (its users, its owner, it or a login
// removed: gate.Config.OnUsers), those of people no longer among its users end
// (enforce).
type termSocks struct {
	mu   sync.Mutex
	open map[*termSock]struct{}
}

type termSock struct {
	c        caller
	computer string
	end      context.CancelFunc
}

// add keeps a socket c opened at computer, ended by end; the func it gives forgets it.
func (ts *termSocks) add(c caller, computer string, end context.CancelFunc) func() {
	k := &termSock{c, computer, end}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.open == nil {
		ts.open = map[*termSock]struct{}{}
	}
	ts.open[k] = struct{}{}
	return func() {
		ts.mu.Lock()
		defer ts.mu.Unlock()
		delete(ts.open, k)
	}
}

// termSocket is GET /v1/internal/terms/{id}/ws: the terminal for a page that draws it. Binary
// messages are bytes: down, what its program wrote, from place ?from (0: all that is kept); up,
// what is typed. Text messages are JSON: down {"t":"hello","cols","rows","at"} first, then
// {"t":"size","cols","rows"} when its size changes, {"t":"cut","at"} when the bytes do not go on
// from the last (some were not kept: the page starts its drawing again), {"t":"exit",…} at its
// end; up {"t":"resize","cols","rows"}. A person's alone: an agent reads the screen.
func (s *Server) termSocket(w http.ResponseWriter, r *http.Request, t *term.Terminal) {
	if c := callerOf(r); s.agentAsks(c) {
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
	defer s.termSocks.add(callerOf(r), t.Computer, cancel)()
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
