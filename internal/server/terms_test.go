//go:build linux || darwin

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/term"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// quickTerms makes the waits of a terminal's readings short.
func quickTerms(t *testing.T) {
	t.Helper()
	qa, qs, tot := term.QuietAsking, term.QuietSilent, term.Total
	term.QuietAsking, term.QuietSilent, term.Total = 200*time.Millisecond, time.Second, 20*time.Second
	t.Cleanup(func() { term.QuietAsking, term.QuietSilent, term.Total = qa, qs, tot })
}

// page is a page's socket to a terminal: what it heard.
type page struct {
	t    *testing.T
	ws   *websocket.Conn
	out  chan []byte
	said chan map[string]any
	got  strings.Builder // all its bytes so far
}

func dialTerm(t *testing.T, base, id string, o *websocket.DialOptions) (*page, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/v1/internal/terms/"+id+"/ws", o)
	if err != nil {
		if resp != nil {
			return nil, resp.StatusCode
		}
		t.Fatal(err)
	}
	p := &page{t: t, ws: ws, out: make(chan []byte, 256), said: make(chan map[string]any, 64)}
	t.Cleanup(func() { ws.CloseNow() })
	go func() {
		for {
			typ, data, err := ws.Read(context.Background())
			if err != nil {
				close(p.out)
				return
			}
			if typ == websocket.MessageBinary {
				p.out <- data
				continue
			}
			var m map[string]any
			_ = json.Unmarshal(data, &m)
			p.said <- m
		}
	}()
	return p, 101
}

// until reads the page's bytes till all of them so far have want.
func (p *page) until(want string) {
	p.t.Helper()
	end := time.After(10 * time.Second)
	for !strings.Contains(p.got.String(), want) {
		select {
		case b, ok := <-p.out:
			if !ok {
				p.t.Fatalf("the socket ended: no %q in %q", want, p.got.String())
			}
			p.got.Write(b)
		case <-end:
			p.t.Fatalf("no %q in %q", want, p.got.String())
		}
	}
}

func (p *page) told(kind string) map[string]any {
	p.t.Helper()
	end := time.After(10 * time.Second)
	for {
		select {
		case m := <-p.said:
			if m["t"] == kind {
				return m
			}
		case <-end:
			p.t.Fatalf("never told %q", kind)
		}
	}
}

func (p *page) typeIn(s string) {
	p.t.Helper()
	if err := p.ws.Write(context.Background(), websocket.MessageBinary, []byte(s)); err != nil {
		p.t.Fatal(err)
	}
}

// A terminal at Iridium's own computer (docs/term.md): an agent's command line runs in one and is
// read as a screen; it stays when it waits to be typed to; a page draws it from its bytes and a
// person types there; an agent types only having read it as it is.
func TestTerminalAtTheHost(t *testing.T) {
	quickTerms(t)
	l := start(t)
	var sc api.TermScreen
	sc = api.TermScreen{}
	l.want(200, "agent-in:one", "POST", "/v1/internal/terms/run", api.TermRun{Computer: atRef(""), Cwd: l.work, Pin: true, Line: `pwd; printf 'name? '; read n; echo "hi $n"; exit 5`}, &sc)
	if !sc.Running || !term.IsID(sc.Term) || sc.Text != l.work+"\nname?" {
		t.Fatalf("left at its prompt: %+v", sc)
	}
	id := sc.Term
	var ts []api.Term
	l.want(200, "socket", "GET", "/v1/internal/terms", nil, &ts)
	if len(ts) != 1 || ts[0].ID != id || ts[0].Computer != "" || ts[0].Session != "one" || !ts[0].Pinned || ts[0].Ended != 0 {
		t.Fatalf("listed %+v", ts)
	}
	// Another agent has not read it: nothing is typed, and it is shown the screen.
	sc = api.TermScreen{}
	l.want(200, "agent-in:two", "POST", "/v1/internal/terms/"+id+"/input", api.TermType{Text: "two"}, &sc)
	if !sc.Refused || !strings.HasSuffix(sc.Text, "name?") {
		t.Fatalf("typed unread: %+v", sc)
	}
	// A page draws it and a person types there.
	p, _ := dialTerm(t, l.base, id, nil)
	if h := p.told("hello"); h["cols"] != float64(term.AgentCols) {
		t.Fatalf("hello %+v", h)
	}
	p.until("name? ")
	p.typeIn("kumo")
	p.until("kumo")
	// The agent that opened it had read it before the person typed: its typing is not done.
	sc = api.TermScreen{}
	l.want(200, "agent-in:one", "POST", "/v1/internal/terms/"+id+"/input", api.TermType{Text: "-agent"}, &sc)
	if !sc.Refused || !strings.HasSuffix(sc.Text, "name? kumo") {
		t.Fatalf("typed over a person's typing: %+v", sc)
	}
	// Having read it, it types: Enter alone.
	sc = api.TermScreen{}
	l.want(200, "agent-in:one", "POST", "/v1/internal/terms/"+id+"/input", api.TermType{}, &sc)
	if sc.Refused || sc.Running || sc.Exit == nil || *sc.Exit != 5 || !strings.HasSuffix(sc.Text, "hi kumo") {
		t.Fatalf("typed and ended: %+v", sc)
	}
	if w, ok := l.s.terms.Get(id).WhoTyped(time.Now()); !ok || !w.Agent || w.Who != l.s.personID(l.s.meID()) { // in no session Iridium hosts: as this terminal's login
		t.Fatalf("the agent's Enter: %+v %v", w, ok)
	}
	p.until("hi kumo")
	if x := p.told("exit"); x["exit"] != float64(5) {
		t.Fatalf("the page was told %+v", x)
	}
	// All it wrote, and typing into one that ended.
	sc = api.TermScreen{}
	l.want(200, "agent-in:one", "GET", "/v1/internal/terms/"+id+"/screen?full", nil, &sc)
	if sc.Text != l.work+"\nname? kumo\nhi kumo" {
		t.Fatalf("all it wrote: %q", sc.Text)
	}
	sc = api.TermScreen{}
	l.want(200, "agent-in:one", "POST", "/v1/internal/terms/"+id+"/input", api.TermType{Text: "x"}, &sc)
	if !sc.Refused || sc.Error == "" {
		t.Fatalf("typed into an ended terminal: %+v", sc)
	}
	l.want(400, "agent-in:one", "POST", "/v1/internal/terms/"+id+"/input", api.TermType{Keys: []string{"hyper"}}, nil)
	l.want(422, "socket", "GET", "/v1/internal/terms/t-0000", nil, nil)
	// An agent reads the screen, not the bytes.
	if _, code := dialTerm(t, "http://ir", id, &websocket.DialOptions{HTTPClient: l.sock, HTTPHeader: http.Header{HeaderSession: {"one"}}}); code != 403 {
		t.Fatalf("an agent on the page's socket: %d", code)
	}
	// The step can still show the final screen until the person closes that tab.
	var ended api.Term
	l.want(200, "web", "GET", "/v1/internal/terms/"+id, nil, &ended)
	if ended.Pinned || ended.Ended == 0 {
		t.Fatalf("ended command: %+v", ended)
	}
	l.want(200, "web", "POST", "/v1/internal/terms/"+id+"/pin", api.TermPin{Pin: false}, nil)
	l.want(422, "agent-in:one", "GET", "/v1/internal/terms/"+id+"/screen?now", nil, nil)
}

// Terminals at a person's computer: opened there by its executor; its owner's alone; where none
// opens (an older executor) the command line runs the older way; none where command lines are off.
func TestTerminalAtAComputer(t *testing.T) {
	quickTerms(t)
	hub := &remote.Hub{}
	s, cfg, work := setupWith(t, func(o *session.Options) { o.Remote = hub })
	l := serveLive(t, s, cfg, work, func(s *Server, _ config.Config, _ string) { s.Remote = hub; s.WatchMachines() })
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo", Bash: true}, &inv)
	kumo := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "otae", Bash: true}, &inv)
	otae := enter(l, inv.URL)
	var last *executor.Executor
	join := func(name string, o executor.Options) string {
		t.Helper()
		tok := l.newApp(name)
		l.mine(tok.App.ID)
		o.URL, o.Token, o.State, o.Logf = "ws"+strings.TrimPrefix(l.base, "http")+"/v1/internal/exec", tok.Token, filepath.Join(t.TempDir(), "state"), t.Logf
		exe, err := executor.New(o)
		if err != nil {
			t.Fatal(err)
		}
		last = exe
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { _ = exe.Run(ctx); close(done) }()
		t.Cleanup(func() { cancel(); <-done; exe.Close() })
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, ok := hub.Machine(tok.App.ID).Hello(); ok {
				return tok.App.ID
			}
			if time.Now().After(deadline) {
				t.Fatal("no executor")
			}
		}
	}
	pc := join("pc", executor.Options{Shell: true})
	join("old", executor.Options{Shell: true, NoTerm: true})
	join("closed", executor.Options{})
	var kumoMe api.Me
	if st := kumo.do("GET", "/v1/internal/me", nil, &kumoMe); st != 200 {
		t.Fatalf("kumo me: %d", st)
	}
	if _, err := l.s.gate().SetOwner(pc, kumoMe.Login); err != nil {
		t.Fatal(err)
	}
	// Personal computers are locked to their single owner: owner transfer via API is rejected.
	l.want(400, "socket", "PUT", "/v1/internal/apps/pc/owner", api.SetOwner{Login: "kumo"}, nil)

	var sc api.TermScreen
	sc = api.TermScreen{}
	// Run by its owner: this machine's ir, logged in as another, is refused there (kumo #4790).
	if st := kumo.do("POST", "/v1/internal/terms/run", api.TermRun{Computer: atRef("pc"), Line: `test -t 1 && echo "tty $PAGER $IRIDIUM_TERM"; printf 'go on? '; read a; exit 3`}, &sc); st != 200 {
		t.Fatalf("run at pc by its owner: %d", st)
	}
	// IRIDIUM_TERM there: this Iridium's terminal, named with this Iridium (an Iridium run there
	// too takes it for none of its own).
	if !sc.Running || sc.Text != "tty cat "+strings.TrimPrefix(l.base, "http://")+"/"+sc.Term+"\ngo on?" {
		t.Fatalf("at pc: %+v", sc)
	}
	id := sc.Term
	// Its owner's alone: another login neither lists it nor reads it; its owner draws it and types.
	var ts []api.Term
	if st := otae.do("GET", "/v1/internal/terms", nil, &ts); st != 200 || len(ts) != 0 {
		t.Fatalf("another login lists %d %+v", st, ts)
	}
	if st := otae.do("GET", "/v1/internal/terms/"+id+"/screen?now", nil, nil); st != 422 {
		t.Fatalf("another login reads it: %d", st)
	}
	if st := otae.do("POST", "/v1/internal/terms/run", api.TermRun{Computer: atRef("pc"), Line: "true"}, nil); st != 403 {
		t.Fatalf("another login runs there: %d", st)
	}
	if st := kumo.do("GET", "/v1/internal/terms", nil, &ts); st != 200 || len(ts) != 1 || ts[0].Computer != pc {
		t.Fatalf("its owner lists %d %+v", st, ts)
	}
	own := &websocket.DialOptions{Host: "ir.example.com", HTTPHeader: http.Header{"Origin": {"https://ir.example.com"}, "Cookie": {webapp.CookieName + "=" + kumo.cookie}}}
	// Not from another site's page, whatever cookie comes with it.
	if _, code := dialTerm(t, l.base, id, &websocket.DialOptions{Host: "ir.example.com", HTTPHeader: http.Header{"Origin": {"https://evil.example"}, "Cookie": own.HTTPHeader["Cookie"]}}); code != 403 {
		t.Fatalf("another site's page on the socket: %d", code)
	}
	p, _ := dialTerm(t, l.base, id, own)
	p.until("go on? ")
	// Personal computers cannot be shared with another login; non-owners cannot attach or open shells.
	var friend api.Me
	if code := otae.do("GET", "/v1/internal/me", nil, &friend); code != 200 {
		t.Fatalf("otae: %d", code)
	}
	users := grantPath(pc, friend.ID)
	if code := kumo.do("PUT", users, api.MachineGrant{Bash: true}, nil); code != 400 {
		t.Fatalf("share: %d, want 400", code)
	}
	theirs := *own
	theirs.HTTPHeader = http.Header{"Origin": own.HTTPHeader["Origin"], "Cookie": {webapp.CookieName + "=" + otae.cookie}}
	if _, code := dialTerm(t, l.base, id, &theirs); code != 403 && code != 422 {
		t.Fatalf("non-owner socket: %d, want 403/422", code)
	}
	var shell api.Term
	if code := otae.do("POST", "/v1/internal/terms", api.NewTerm{Computer: atRef("pc")}, &shell); code != 403 {
		t.Fatalf("non-owner shell: %d, want 403", code)
	}
	p.typeIn("y\r")
	if x := p.told("exit"); x["exit"] != float64(3) {
		t.Fatalf("the page was told %+v", x)
	}
	// The connection made again: the terminal runs on there, and is heard from where it left. An
	// agent here runs at pc2 in a turn of pc2's owner (this machine's own login).
	pc2 := join("pc2", executor.Options{Shell: true})
	pcExe := last
	sc = api.TermScreen{}
	l.want(200, "agent-in:one", "POST", "/v1/internal/terms/run", api.TermRun{Computer: atRef("pc2"), Line: `printf '1? '; read a; printf '2? '; read b; echo "end $a$b"`}, &sc)
	if !sc.Running || sc.Text != "1?" {
		t.Fatalf("at pc2: %+v", sc)
	}
	id = sc.Term
	was, _ := hub.Machine(pc2).Conn()
	pcExe.Drop()
	<-was.Done()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if c, err := hub.Machine(pc2).Conn(); err == nil && c != was {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pc2 did not come back")
		}
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		sc = api.TermScreen{}
		l.want(200, "agent-in:one", "POST", "/v1/internal/terms/"+id+"/input", api.TermType{Text: "x"}, &sc)
		if strings.HasSuffix(sc.Text, "2?") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the connection came back: %+v", sc)
		}
	}
	// This Iridium started again: what runs there is taken up as it was, by whom it was opened.
	l.s.terms = term.NewRegistry()
	l.s.termsSync(pc2)
	var tm api.Term
	l.want(200, "socket", "GET", "/v1/internal/terms/"+id, nil, &tm)
	if tm.Session != "one" || tm.Computer != pc2 || !strings.Contains(tm.Line, "read b") || tm.Ended != 0 {
		t.Fatalf("taken up: %+v", tm)
	}
	sc = api.TermScreen{}
	l.want(200, "agent-in:one", "GET", "/v1/internal/terms/"+id+"/screen?now", nil, &sc)
	if sc.Text != "1? x\n2?" {
		t.Fatalf("taken up, it reads %q", sc.Text)
	}
	sc = api.TermScreen{}
	l.want(200, "agent-in:one", "POST", "/v1/internal/terms/"+id+"/input", api.TermType{Text: "y"}, &sc)
	if sc.Running || !strings.HasSuffix(sc.Text, "end xy") {
		t.Fatalf("taken up and typed to: %+v", sc)
	}
	// A final screen belongs to both sides until it is dismissed. Check
	// the executor independently of the host's registry, including after adoption.
	checkScreen := func(id string, want bool) {
		t.Helper()
		list, err := hub.Machine(pc2).TermList(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if (l.s.terms.Get(id) != nil) != want {
			t.Fatalf("host screen %s: want retained=%v", id, want)
		}
		for _, st := range list {
			if st.Term != id {
				continue
			}
			if !want || st.Exit == nil || st.End <= st.Base {
				t.Fatalf("unexpected executor terminal %s, want retained=%v", id, want)
			}
			return
		}
		if want {
			t.Fatalf("missing final screen at the executor: %s", id)
		}
	}
	checkScreen(id, true)
	l.want(200, "socket", "POST", "/v1/internal/terms/"+id+"/pin", api.TermPin{Pin: false}, nil)
	checkScreen(id, false)

	sc = api.TermScreen{}
	l.want(200, "agent-in:one", "POST", "/v1/internal/terms/run", api.TermRun{Computer: atRef("pc2"), Line: "echo finished"}, &sc)
	if sc.Running {
		t.Fatalf("missing ended command: %+v", sc)
	}
	id = sc.Term
	checkScreen(id, true)
	sc = api.TermScreen{}
	l.want(200, "agent-in:one", "DELETE", "/v1/internal/terms/"+id, nil, &sc)
	if sc.Running || sc.Term != id || !strings.Contains(sc.Text, "finished") {
		t.Fatalf("stopping an ended command: %+v", sc)
	}
	checkScreen(id, false)

	// One known here that is not there any more (that Iridium started again) has ended.
	lost := l.s.terms.Add(term.Info{ID: "t-ffff", Computer: pc2}, 80, 24)
	lost.Start(newFarTerm(l.s, hub.Machine(pc2), lost, -1))
	l.s.termsSync(pc2)
	if ended, x, _ := lost.Ended(); !ended || x.Error == "" {
		t.Fatalf("one not there any more: ended %v %+v", ended, x)
	}

	// An executor from before terminals: the older way, to its end.
	sc = api.TermScreen{}
	l.want(200, "socket", "POST", "/v1/internal/terms/run", api.TermRun{Computer: "old", Line: `echo plain; exit 4`}, &sc)
	if sc.Running || sc.Term != "" || sc.Text != "plain" || sc.Exit == nil || *sc.Exit != 4 {
		t.Fatalf("at an older executor: %+v", sc)
	}
	// Where no terminal opens here (Windows) the same way: one way to its end, here and there.
	for _, at := range []string{"", "old"} {
		w := httptest.NewRecorder()
		l.s.runPlain(w, httptest.NewRequest("POST", "/v1/internal/terms/run", nil), at, api.TermRun{Line: `echo plain; exit 4`})
		sc = api.TermScreen{}
		if err := json.Unmarshal(w.Body.Bytes(), &sc); err != nil || w.Code != 200 || sc.Text != "plain" || sc.Exit == nil || *sc.Exit != 4 {
			t.Fatalf("run to its end at %q: %d %s", at, w.Code, w.Body)
		}
	}
	var raw string
	if st := l.do("socket", "POST", "/v1/internal/terms/run", api.TermRun{Computer: atRef("closed"), Line: "id"}, &raw); st != 403 || !strings.Contains(raw, "no_shell") {
		t.Fatalf("command lines off: %d %s", st, raw)
	}
	if st := l.do("socket", "POST", "/v1/internal/terms/run", api.TermRun{Computer: atRef("nowhere"), Line: "id"}, &raw); st != 422 || !strings.Contains(raw, "no_such_computer") {
		t.Fatalf("nowhere: %d %s", st, raw)
	}
}

// Me says whether a shell opens at the host by the same rule the shell's route keeps: the page's
// terminal keys there are drawn by it (kumo, 2026-12-07: a key shown to one refused).
func TestMeSaysShell(t *testing.T) {
	w := newAccessWorld(t)
	for k, want := range map[byte]bool{'H': true, 'T': true, 'B': false, 'A': false} {
		code, body := w.do(k, "GET", "/v1/internal/me", nil, "")
		var me api.Me
		if code != 200 || json.Unmarshal([]byte(body), &me) != nil {
			t.Fatalf("%c: me %d %s", k, code, body)
		}
		if me.Shell != want {
			t.Errorf("%c: shell %v, want %v", k, me.Shell, want)
		}
	}
}

// A place is written <computer>@<node> (docs/node.md "名字"): the host @ or @<this one's name>,
// another node @<its name>; a node's name or a reserved one written where a computer is is
// refused, saying what to write.
func TestPlaceForms(t *testing.T) {
	quickTerms(t)
	l := start(t)
	if _, _, err := l.s.gate().CreateApp("otae", linkAppType); err != nil {
		t.Fatal(err)
	}
	own := l.s.ownName()
	var sc api.TermScreen
	l.want(200, "socket", "POST", "/v1/internal/terms/run", api.TermRun{Computer: "host@" + own, Cwd: l.work, Line: "true"}, &sc)
	if sc.Running || sc.Exit == nil || *sc.Exit != 0 {
		t.Fatalf("ir sh host@%s: %+v", own, sc)
	}
	l.want(200, "socket", "GET", "/v1/internal/files?path="+url.QueryEscape(atHost(l.work)), nil, nil)
	refused := func(method, path string, body any, says string) {
		t.Helper()
		var e api.Error
		if code := l.do("socket", method, path, body, &e); code != 422 || !strings.Contains(e.Message, says) {
			t.Errorf("%s %s %+v: %d %+v", method, path, body, code, e)
		}
	}
	// Each written in full (kumo #4457, #4483): one not whole says the whole one.
	for computer, says := range map[string]string{
		"host":           "as /@ir/host@" + own + "/<path>",
		"主机":             "as /@ir/host@" + own + "/<path>",
		"@":              "as /@ir/host@" + own + "/<path>",
		own:              "as /@ir/host@" + own + "/<path>",
		"主机@" + own:      "as /@ir/host@" + own + "/<path>",
		"otae":           "as /@ir/host@otae/<path>",
		"@otae":          "as /@ir/host@otae/<path>",
		"pc":             "as /@ir/pc@" + own + "/<path>",
		"pc@host":        "no such node: host",
		"pc@otae":        "its owner's turns at otae only",
		"host@otae":      "no such node",
		"nowhere@" + own: "no such computer",
	} {
		refused("POST", "/v1/internal/terms/run", api.TermRun{Computer: computer, Line: "true"}, says)
	}
	refused("POST", "/v1/internal/terms/run", api.TermRun{Cwd: l.work, Line: "true"}, "as /@ir/host@"+own+"/<path>")
	for p, says := range map[string]string{
		l.work:          "as /@ir/host@" + own + "/<path>",
		"~/x":           "as /@ir/host@" + own + "/<path>",
		"/@ir/host/x":   "as /@ir/host@" + own + "/<path>",
		"/@ir/@/x":      "as /@ir/host@" + own + "/<path>",
		"/@ir/otae/srv": "as /@ir/host@otae/<path>",
		"/@ir/主机/x":     "as /@ir/host@" + own + "/<path>",
	} {
		refused("GET", "/v1/internal/files?path="+url.QueryEscape(p), nil, says)
	}
	// A computer may share a node's name (kumo #4310): otae@<this one> the computer, host@otae
	// the node.
	pc, _, err := l.s.gate().CreateApp("otae", api.TypeComputer)
	if err != nil {
		t.Fatal(err)
	}
	node, _ := l.s.gate().FindAppWhere("otae", isNode)
	host := caller{Identity: localIdentity, socket: true}
	if at, err := l.s.placeRef(host, "otae@"+own); err != nil || at.Kind != placeComputer || at.ID != pc.ID {
		t.Errorf("otae@%s: %+v %v, want the computer %s", own, at, err, pc.ID)
	}
	if at, err := l.s.placeRef(host, "host@otae"); err != nil || at.Kind != placeNode || at.ID != node.ID || node.ID == pc.ID || at.Computer != "" {
		t.Errorf("host@otae: %+v %v, want the node %s", at, err, node.ID)
	}
	// A computer there: the node, the computer its own field (kumo #4276).
	if at, err := l.s.placeRef(host, "box@otae"); err != nil || at.Kind != placeNode || at.ID != node.ID || at.Computer != "box" {
		t.Errorf("box@otae: %+v %v, want the node %s at box", at, err, node.ID)
	}
	// An app by that name alone: neither, each said whole.
	var e api.Error
	if code := l.do("socket", "DELETE", "/v1/internal/apps/otae", nil, &e); code != 422 || e.Code != "not_found" || !strings.Contains(e.Message, "write otae@"+own+" or host@otae") {
		t.Errorf("removed by a bare name: %d %+v", code, e)
	}
}

// Closing a tab leaves its shell running. Natural exit and an explicit stop
// both remove it, with the final screen still returned to the stopper.
func TestShellRemoval(t *testing.T) {
	l := start(t)
	open := func() *term.Terminal {
		t.Helper()
		var x api.Term
		l.want(200, "web", "POST", "/v1/internal/terms", api.NewTerm{Computer: atRef(""), Cwd: l.work}, &x)
		tm := l.s.terms.Get(x.ID)
		if tm == nil || !tm.Pinned() {
			t.Fatal("missing shell tab")
		}
		t.Cleanup(tm.Stop)
		return tm
	}
	for _, unpin := range []bool{true, false} {
		tm := open()
		path := "/v1/internal/terms/" + tm.ID
		if unpin {
			l.want(200, "web", "POST", path+"/pin", api.TermPin{Pin: false}, nil)
			if tm.Pinned() || l.s.terms.Get(tm.ID) != tm {
				t.Fatal("unpin removed a running shell")
			}
		}
		if err := tm.Typed([]byte("exit\r"), "web"); err != nil {
			t.Fatal(err)
		}
		if !tm.WaitEnd(t.Context(), 10*time.Second) || l.s.terms.Get(tm.ID) != nil {
			t.Fatal("exited shell still registered")
		}
	}
	tm := open()
	var sc api.TermScreen
	l.want(200, "web", "DELETE", "/v1/internal/terms/"+tm.ID, nil, &sc)
	if sc.Term != tm.ID || sc.Running || l.s.terms.Get(tm.ID) != nil {
		t.Fatalf("stopped shell: %+v", sc)
	}
}
