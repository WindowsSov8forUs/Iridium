//go:build linux || darwin

package server

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/term"
)

// An agent of B's, in a turn B's own person called, runs a command line at the host of A, an
// Iridium linked with B (kumo, 2026-12-09, #4334: every host of a Link): sent on by B's link to
// A as the person's login there, A deciding as for its host; the terminal is A's, named at B
// "<A>/<id>" and read, typed into and ended by that. A person's shell there and its bytes go
// the same way. A computer at A is not opened from B.
func TestNodeHostTerm(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	_, node := pairBoth(t, a, b)
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "first"})
	b.waitReply("web", ch, "ok: first")
	own := "agent-in:" + b.agentOf(ch)
	host := "host@" + b.s.nodeName(node)

	var sc api.TermScreen
	b.want(200, own, "POST", "/v1/internal/terms/run", api.TermRun{Computer: host, Cwd: a.work, Line: `echo there > ran-at-a; printf 'go on? '; read x; echo "got $x"`}, &sc)
	there, named := strings.CutPrefix(sc.Term, node+"/")
	if !named || !term.IsID(sc.Term) || !sc.Running || !strings.Contains(sc.Text, "go on?") {
		t.Fatalf("run at %s: %+v", host, sc)
	}
	if _, err := os.Stat(filepath.Join(a.work, "ran-at-a")); err != nil {
		t.Fatalf("the line did not run at A: %v", err)
	}
	at := a.s.terms.Get(there)
	if at == nil || len(b.s.terms.List()) != 0 {
		t.Fatalf("the terminal is A's: at A %v, at B %d", at != nil, len(b.s.terms.List()))
	}
	// At A it is the agent's own login of B's app there, as its words in A's channels are; no
	// session of A's.
	whose := a.s.links.List()[0].App
	if at.Session != "" || at.Opener != whose+"/agent:"+b.agentOf(ch) {
		t.Fatalf("opened at A by %q (session %q), want %s/agent:%s", at.Opener, at.Session, whose, b.agentOf(ch))
	}
	// Read, typed into, from B, by its ID there (the slash escaped, as ir sh sends it).
	id := url.PathEscape(sc.Term)
	sc = api.TermScreen{}
	b.want(200, own, "GET", "/v1/internal/terms/"+id+"/screen?now", nil, &sc)
	if sc.Term != node+"/"+there || !sc.Running {
		t.Fatalf("read from B: %+v", sc)
	}
	sc = api.TermScreen{}
	b.want(200, own, "POST", "/v1/internal/terms/"+id+"/input", api.TermType{Text: "yes", Wait: 5}, &sc)
	if sc.Refused || !strings.Contains(sc.Text, "got yes") {
		t.Fatalf("typed from B: %+v", sc)
	}
	// A linked agent has no local session but can reread the final screen.
	sc = api.TermScreen{}
	b.want(200, own, "GET", "/v1/internal/terms/"+id+"/screen?full", nil, &sc)
	if sc.Running || !strings.Contains(sc.Text, "got yes") {
		t.Fatalf("last screen from B: %+v", sc)
	}
	// Ended from B.
	b.want(200, own, "POST", "/v1/internal/terms/run", api.TermRun{Computer: host, Line: `printf 'w? '; read x`}, &sc)
	there = strings.TrimPrefix(sc.Term, node+"/")
	sc = api.TermScreen{}
	b.want(200, own, "DELETE", "/v1/internal/terms/"+url.PathEscape(node+"/"+there), nil, &sc)
	if a.s.terms.Get(there) != nil || sc.Running || sc.Term != node+"/"+there {
		t.Fatalf("ended from B: %+v", sc)
	}
	// None there: A's answer.
	var raw string
	if code := b.do(own, "GET", "/v1/internal/terms/"+url.PathEscape(node+"/t-0000")+"/screen", nil, &raw); code != 422 || !strings.Contains(raw, "no_such_terminal") {
		t.Fatalf("no such terminal: %d %s", code, raw)
	}
	// A computer at A: its owner's, in the turns called there.
	if code := b.do(own, "POST", "/v1/internal/terms/run", api.TermRun{Computer: "box@" + b.s.nodeName(node), Line: "true"}, &raw); code != 422 || !strings.Contains(raw, "no_such_computer") || !strings.Contains(raw, "its owner's turns") {
		t.Fatalf("a computer at A: %d %s", code, raw)
	}
	// A person's shell at A's host, from B's page: opened there, drawn and typed into here. An
	// agent opens none, there as here.
	// The words a local agent gets for a shell here; A says the same to the agent's login, asked
	// by B's TOKEN there.
	const noShell = "a shell is opened by a person; an agent runs a command line (ir sh)"
	if code := b.do(own, "POST", "/v1/internal/terms", api.NewTerm{Computer: atRef("")}, &raw); code != 403 || !strings.Contains(raw, noShell) {
		t.Fatalf("an agent's shell at B: %d %s", code, raw)
	}
	if code := b.do(own, "POST", "/v1/internal/terms", api.NewTerm{Computer: host}, &raw); code != 403 || !strings.Contains(raw, noShell) {
		t.Fatalf("an agent's shell at A: %d %s", code, raw)
	}
	var tok string
	for _, x := range b.s.links.Tokens() {
		tok = x
	}
	as := http.Header{satori.HeaderPlatform: {satori.Platform}, satori.HeaderUser: {"agent:" + b.agentOf(ch)}}
	if code := a.doWith(tok, "POST", "/v1/internal/terms", api.NewTerm{}, &raw, as); code != 403 || !strings.Contains(raw, noShell) {
		t.Fatalf("an agent's login's shell, at A: %d %s", code, raw)
	}
	// What a long one says to read it all by names it as here.
	b.want(200, own, "POST", "/v1/internal/terms/run", api.TermRun{Computer: host, Line: `seq 1 1000; printf 'q? '; read x`}, &sc)
	if !strings.HasPrefix(sc.Term, node+"/") || !strings.Contains(sc.Text, "ir sh "+sc.Term+" --full") {
		t.Fatalf("its hint: %q of %s", sc.Text, sc.Term)
	}
	long := sc.Term
	// Listed at B, asked for A by itself: those the agent opened at A, by their IDs here, at A's
	// host; no one else's. B's own list has none of them, and asks A nothing.
	other := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "second"})
	b.waitReply("web", other, "ok: second")
	var ts, none, local []api.Term
	b.want(200, own, "GET", "/v1/internal/terms?node="+node, nil, &ts)
	b.want(200, "agent-in:"+b.agentOf(other), "GET", "/v1/internal/terms?node="+url.QueryEscape(b.s.nodeName(node)), nil, &none)
	if i := slices.IndexFunc(ts, func(x api.Term) bool { return x.ID == long }); i < 0 || ts[i].Computer != node || ts[i].Ended != 0 || len(none) != 0 {
		t.Fatalf("listed at B: %+v; to another agent: %+v", ts, none)
	}
	began := time.Now()
	b.want(200, own, "GET", "/v1/internal/terms", nil, &local)
	healthy := time.Since(began)
	if len(local) != 0 {
		t.Fatalf("B's own list: %+v", local)
	}
	b.want(200, own, "DELETE", "/v1/internal/terms/"+url.PathEscape(long), nil, nil)
	var sh api.Term
	b.want(200, "web", "POST", "/v1/internal/terms", api.NewTerm{Computer: host, Cwd: a.work}, &sh)
	there, named = strings.CutPrefix(sh.ID, node+"/")
	if !named || sh.Computer != node || a.s.terms.Get(there) == nil {
		t.Fatalf("a shell at A: %+v", sh)
	}
	b.want(200, "web", "DELETE", "/v1/internal/terms/"+url.PathEscape(sh.ID), nil, nil)
	// A terminal there drawn on B's page from its bytes, typed into from it.
	b.want(200, own, "POST", "/v1/internal/terms/run", api.TermRun{Computer: host, Line: `printf 'name? '; read n; echo "hi $n"`}, &sc)
	p, code := dialTerm(t, b.base, url.PathEscape(sc.Term), &websocket.DialOptions{HTTPClient: b.web})
	if code != 101 {
		t.Fatalf("its socket by B: %d", code)
	}
	p.until("name? ")
	p.typeIn("kumo\n")
	p.until("hi kumo")
	// B's guests have nothing of a link (readsShared), an agent of a guest's turn neither.
	guest, err := b.s.gate().CreateWebLogin("visitor")
	if err != nil {
		t.Fatal(err)
	}
	if b.s.readsShared(caller{Identity: b.s.webWho(guest.ID, ""), agent: true, session: b.agentOf(ch)}, node) != errSharedGuest {
		t.Fatal("an agent of a guest's turn reads what A shares")
	}
	// A gone: B's own list as fast, waiting on nothing; A's, asked for, is not connected, A not
	// asked at all.
	a.stop()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if id, _ := b.s.linkc.Of(node); !b.s.linkc.Online(id) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("B's link to A still up")
		}
	}
	began = time.Now()
	b.want(200, own, "GET", "/v1/internal/terms", nil, &local)
	gone := time.Since(began)
	began = time.Now()
	code = b.do(own, "GET", "/v1/internal/terms?node="+node, nil, &raw)
	asked := time.Since(began)
	t.Logf("GET internal/terms at B: %v with A up, %v with A gone; ?node=A with A gone: %d in %v", healthy, gone, code, asked)
	if gone > remoteWait/3 || healthy > remoteWait/3 || code != 409 || !strings.Contains(raw, "offline") || asked > remoteWait/3 {
		t.Fatalf("with A gone: own list %v (up: %v), ?node %d %s in %v", gone, healthy, code, raw, asked)
	}
}

// B's own agent, in B's channel shared with A, woken there by A's person over the Link, runs a
// command line at A's host (kumo, 2026-12-09, #4334: every host of a Link, whoever's turn it
// is): sent on as the agent's login there, run at A.
func TestNodeHostTermTheirTurn(t *testing.T) {
	t.Parallel()
	a := start(t)
	var pc, mio string
	tok := session.IRTokenPrefix + randHex(16)
	b := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.tokenFor = func(got string) (string, string, bool) { return pc, mio, got == tok && mio != "" }
	})
	machine, _, err := b.s.gate().CreateApp("pc", api.TypeComputer)
	if err != nil {
		t.Fatal(err)
	}
	pc = machine.ID
	node, room, whose := remoteRoom(t, b, a) // B's room, shared with A: node B at A, whose A at B
	var ms api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "Mio"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Shown == "Mio" })
	if i < 0 {
		t.Fatalf("members: %+v", ms.Members)
	}
	mio = ms.Members[i].Session
	// A's person speaks in B's room through the link: the agent's turn is theirs.
	a.wantSat(200, "web", "message.create", map[string]any{"channel_id": node + "/" + room, "content": "@Mio HOLD"}, nil)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if o, ok := b.s.actsAs(mio); ok && o.App == whose && o.Login == a.s.meID() {
			break
		}
		if time.Now().After(deadline) {
			o, _ := b.s.actsAs(mio)
			t.Fatalf("the turn at B is %+v, not %s/%s", o, whose, a.s.meID())
		}
	}
	var sc api.TermScreen
	b.want(200, "agent-in:"+mio, "POST", "/v1/internal/terms/run", api.TermRun{Computer: "host@" + b.s.nodeName(whose), Cwd: a.work, Line: `echo there > ran-at-a`, Wait: 5}, &sc)
	there, named := strings.CutPrefix(sc.Term, whose+"/")
	if _, err := os.Stat(filepath.Join(a.work, "ran-at-a")); err != nil || !named {
		t.Fatalf("the line did not run at A: %v, %+v", err, sc)
	}
	if at := a.s.terms.Get(there); at == nil || at.Opener != node+"/agent:"+mio {
		t.Fatalf("at A: %+v", at)
	}
	// The same turn through B's Computer session credential can reach
	// the visitor's terminal too, with the same agent identity.
	var screen api.TermScreen
	if code := b.doWith("", "GET", "/v1/internal/terms/"+url.PathEscape(sc.Term)+"/screen?now", nil, &screen, http.Header{"Authorization": {"Bearer " + tok}}); code != 200 || screen.Term != sc.Term {
		t.Fatalf("Computer session returning to visitor: %d, terminal %q", code, screen.Term)
	}
	// A shell: none for an agent, as here.
	var raw string
	if code := b.do("agent-in:"+mio, "POST", "/v1/internal/terms", api.NewTerm{Computer: "host@" + b.s.nodeName(whose)}, &raw); code != 403 || !strings.Contains(raw, "a shell is opened by a person; an agent runs a command line (ir sh)") {
		t.Fatalf("its shell at A: %d %s", code, raw)
	}
}
