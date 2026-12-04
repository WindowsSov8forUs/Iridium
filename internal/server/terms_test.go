//go:build linux || darwin

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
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
	l.want(200, "agent-in:one", "POST", "/v1/internal/terms/run", api.TermRun{Computer: "host", Cwd: l.work, Line: `pwd; printf 'name? '; read n; echo "hi $n"; exit 5`}, &sc)
	if !sc.Running || !term.IsID(sc.Term) || sc.Text != l.work+"\nname?" {
		t.Fatalf("left at its prompt: %+v", sc)
	}
	id := sc.Term
	var ts []api.Term
	l.want(200, "socket", "GET", "/v1/internal/terms", nil, &ts)
	if len(ts) != 1 || ts[0].ID != id || ts[0].Computer != api.HostID || ts[0].Session != "one" || ts[0].Ended != 0 {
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
}

// A person's shell, and a command line that is stopped.
func TestTerminalShellAndStop(t *testing.T) {
	quickTerms(t)
	t.Setenv("SHELL", "/bin/sh")
	l := start(t)
	var tm api.Term
	l.want(200, "web", "POST", "/v1/internal/terms", api.NewTerm{Cwd: l.work, Cols: 100, Rows: 30}, &tm)
	if tm.Line != "" || tm.Cols != 100 || tm.Computer != api.HostID {
		t.Fatalf("opened %+v", tm)
	}
	l.want(403, "agent", "POST", "/v1/internal/terms", api.NewTerm{}, nil)
	p, _ := dialTerm(t, l.base, tm.ID, nil)
	p.told("hello")
	p.typeIn("stty size; echo done-$((6*7))\r")
	p.until("30 100")
	p.until("done-42")
	if err := p.ws.Write(context.Background(), websocket.MessageText, []byte(`{"t":"resize","cols":90,"rows":20}`)); err != nil {
		t.Fatal(err)
	}
	if s := p.told("size"); s["cols"] != float64(90) {
		t.Fatalf("size %+v", s)
	}
	p.typeIn("stty size\r")
	p.until("20 90")
	// A second page comes later: it draws what was written before.
	p2, _ := dialTerm(t, l.base, tm.ID, nil)
	p2.until("done-42")
	var sc api.TermScreen
	sc = api.TermScreen{}
	l.want(200, "socket", "DELETE", "/v1/internal/terms/"+tm.ID, nil, &sc)
	if sc.Running {
		t.Fatalf("stopped, it runs: %+v", sc)
	}
	p.told("exit")
	l.want(200, "socket", "GET", "/v1/internal/terms/"+tm.ID, nil, &tm)
	if tm.Ended == 0 {
		t.Fatalf("ended: %+v", tm)
	}
}

// termsTold is what agent session ch was told of terminals with its turns: the running ones
// (each time, as said) and the ended ones.
func (l *live) termsTold(ch string) (running, ended []string) {
	l.t.Helper()
	rows, err := l.s.st.Injections(ch, 0)
	if err != nil {
		l.t.Fatal(err)
	}
	// The newest first: the oldest first here.
	for i := len(rows) - 1; i >= 0; i-- {
		var rec assemble.Record
		if json.Unmarshal([]byte(rows[i].Record), &rec) != nil {
			continue
		}
		// By its parts, not its text: another agent's answer it is shown may echo such a line.
		for _, p := range rec.Parts {
			switch {
			case strings.HasSuffix(p.Source, "channel.context.terms"):
				running = append(running, "("+p.Values["count"]+"): "+p.Values["terms"])
			case strings.HasSuffix(p.Source, "channel.context.terms-ended"):
				ended = append(ended, p.Values["terms"])
			}
		}
	}
	return running, ended
}

// An agent is told of the terminals still running, its own and its channel's, with the turn it is
// given (docs/term.md "给 agent 的话"): how many, where, whose, what runs in each; once, and
// again when they are not those it knows of, with the ones ended since. Its ir says how many of
// its own still run; a shell of its own is a command line with no command.
func TestTerminalsToldToAgents(t *testing.T) {
	quickTerms(t)
	t.Setenv("SHELL", "/bin/sh")
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Cwd: l.work})
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "main"}, &ms)
	agent := ms.Members[len(ms.Members)-1].Session
	as := "agent-in:" + agent
	var sc api.TermScreen
	l.want(200, as, "POST", "/v1/internal/terms/run", api.TermRun{Computer: "host", Line: "printf 'go? '; read x"}, &sc)
	own := sc.Term
	if !sc.Running || sc.Open != 1 {
		t.Fatalf("its command line: %+v", sc)
	}
	sc = api.TermScreen{}
	l.want(200, as, "POST", "/v1/internal/terms/run", api.TermRun{Computer: "host", Shell: true}, &sc)
	sh := sc.Term
	if !sc.Running || sc.Open != 2 {
		t.Fatalf("its shell: %+v", sc)
	}
	l.want(400, as, "POST", "/v1/internal/terms/run", api.TermRun{Computer: "host"}, nil)
	// A person's, opened from the channel's menu; one opened elsewhere is not the channel's.
	var mine, other api.Term
	l.want(200, "web", "POST", "/v1/internal/terms", api.NewTerm{Channel: ch}, &mine)
	l.want(200, "web", "POST", "/v1/internal/terms", api.NewTerm{Channel: "no-such-channel"}, &other)
	if mine.Channel != ch || other.Channel != "" {
		t.Fatalf("a person's: %+v, %+v", mine, other)
	}
	var ts []api.Term
	l.want(200, as, "GET", "/v1/internal/terms", nil, &ts)
	if len(ts) != 4 || ts[0].At != "host" || ts[0].Session != agent {
		t.Fatalf("listed %+v", ts)
	}
	say := func(text string) {
		t.Helper()
		l.send("web", ch, api.Send{Text: "@main " + text})
		l.waitSaid("web", ch, "@main ", "ok: #", text)
	}
	say("again")
	running, ended := l.termsTold(agent)
	if len(running) != 1 || len(ended) != 0 || !strings.HasPrefix(running[0], "(3): ") {
		t.Fatalf("told %q, ended %q", running, ended)
	}
	for _, want := range []string{own + " at host, yours: `printf 'go? '; read x`", sh + " at host, yours: a shell", mine.ID + " at host, ", "'s: a shell"} {
		if !strings.Contains(running[0], want) {
			t.Errorf("no %q in %q", want, running[0])
		}
	}
	if strings.Contains(running[0], other.ID) {
		t.Errorf("one of no channel told: %q", running[0])
	}
	// As it knows them: not again.
	say("more")
	if running, ended = l.termsTold(agent); len(running) != 1 || len(ended) != 0 {
		t.Fatalf("told again: %q, ended %q", running, ended)
	}
	// One ended: the ones left, and that one.
	sc = api.TermScreen{}
	l.want(200, as, "DELETE", "/v1/internal/terms/"+sh, nil, &sc)
	if sc.Running || sc.Open != 1 {
		t.Fatalf("stopped: %+v", sc)
	}
	say("third")
	running, ended = l.termsTold(agent)
	if len(running) != 2 || !strings.HasPrefix(running[1], "(2): ") || strings.Contains(running[1], sh) || len(ended) != 1 || !strings.HasPrefix(ended[0], sh+" (") {
		t.Fatalf("after one ended: %q, ended %q", running, ended)
	}
	// All ended: only that.
	l.want(200, as, "DELETE", "/v1/internal/terms/"+own, nil, nil)
	l.want(200, "web", "DELETE", "/v1/internal/terms/"+mine.ID, nil, nil)
	l.want(200, "web", "DELETE", "/v1/internal/terms/"+other.ID, nil, nil)
	say("fourth")
	if running, ended = l.termsTold(agent); len(running) != 2 || len(ended) != 2 || !strings.Contains(ended[1], own) || !strings.Contains(ended[1], mine.ID) {
		t.Fatalf("after all ended: %q, ended %q", running, ended)
	}
	// Another agent of the channel is told of the channel's, a person's opened from it, though
	// it opened none.
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "guest"}, &ms)
	guest := ms.Members[len(ms.Members)-1].Session
	l.want(200, "web", "POST", "/v1/internal/terms", api.NewTerm{Channel: ch}, &mine)
	l.send("web", ch, api.Send{Text: "@guest look"})
	l.waitSaid("web", ch, "@guest ", "ok: ")
	if running, ended = l.termsTold(guest); len(running) != 1 || len(ended) != 0 || !strings.HasPrefix(running[0], "(1): "+mine.ID+" at host, ") {
		t.Fatalf("the guest was told %q, ended %q", running, ended)
	}
	l.want(200, "web", "DELETE", "/v1/internal/terms/"+mine.ID, nil, nil)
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
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo"}, &inv)
	kumo := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "otae"}, &inv)
	otae := enter(l, inv.URL)
	var last *executor.Executor
	join := func(name string, o executor.Options) string {
		t.Helper()
		tok := l.newApp(name)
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
	pcExe := last
	join("old", executor.Options{Shell: true, NoTerm: true})
	join("closed", executor.Options{})
	l.want(200, "socket", "PUT", "/v1/internal/apps/pc/owner", api.SetOwner{Login: "kumo"}, nil)

	var sc api.TermScreen
	sc = api.TermScreen{}
	l.want(200, "socket", "POST", "/v1/internal/terms/run", api.TermRun{Computer: "pc", Line: `test -t 1 && echo "tty $PAGER"; printf 'go on? '; read a; exit 3`}, &sc)
	if !sc.Running || sc.Text != "tty cat\ngo on?" {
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
	if st := otae.do("POST", "/v1/internal/terms/run", api.TermRun{Computer: "pc", Line: "true"}, nil); st != 403 {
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
	p.typeIn("y\r")
	if x := p.told("exit"); x["exit"] != float64(3) {
		t.Fatalf("the page was told %+v", x)
	}
	// The connection made again: the terminal runs on there, and is heard from where it left.
	sc = api.TermScreen{}
	l.want(200, "agent-in:one", "POST", "/v1/internal/terms/run", api.TermRun{Computer: "pc", Line: `printf '1? '; read a; printf '2? '; read b; echo "end $a$b"`}, &sc)
	if !sc.Running || sc.Text != "1?" {
		t.Fatalf("at pc: %+v", sc)
	}
	id = sc.Term
	was, _ := hub.Machine(pc).Conn()
	pcExe.Drop()
	<-was.Done()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if c, err := hub.Machine(pc).Conn(); err == nil && c != was {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pc did not come back")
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
	l.s.termsSync(pc)
	var tm api.Term
	l.want(200, "socket", "GET", "/v1/internal/terms/"+id, nil, &tm)
	if tm.Session != "one" || tm.Computer != pc || !strings.Contains(tm.Line, "read b") || tm.Ended != 0 {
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
	// One known here that is not there any more (that Iridium started again) has ended.
	lost := l.s.terms.Add(term.Info{ID: "t-ffff", Computer: pc}, 80, 24)
	lost.Start(newFarTerm(l.s, hub.Machine(pc), lost, -1))
	l.s.termsSync(pc)
	if ended, x, _ := lost.Ended(); !ended || x.Error == "" {
		t.Fatalf("one not there any more: ended %v %+v", ended, x)
	}

	// An executor from before terminals: the older way, to its end.
	sc = api.TermScreen{}
	l.want(200, "socket", "POST", "/v1/internal/terms/run", api.TermRun{Computer: "old", Line: `echo plain; exit 4`}, &sc)
	if sc.Running || sc.Term != "" || sc.Text != "plain" || sc.Exit == nil || *sc.Exit != 4 {
		t.Fatalf("at an older executor: %+v", sc)
	}
	var raw string
	if st := l.do("socket", "POST", "/v1/internal/terms/run", api.TermRun{Computer: "closed", Line: "id"}, &raw); st != 403 || !strings.Contains(raw, "no_shell") {
		t.Fatalf("command lines off: %d %s", st, raw)
	}
	if st := l.do("socket", "POST", "/v1/internal/terms/run", api.TermRun{Computer: "nowhere", Line: "id"}, &raw); st != 422 || !strings.Contains(raw, "no_such_machine") {
		t.Fatalf("nowhere: %d %s", st, raw)
	}
}
