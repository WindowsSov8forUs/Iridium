package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/store/storetest"
	"github.com/kumoSleeping/iridium/internal/testagent"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// restartRig is an Iridium run again and again on the same state: its agents' processes (held)
// going on between runs, as a restart of iridium serve leaves them.
type restartRig struct {
	t    *testing.T
	cfg  config.Config
	st   *store.Store
	l    *platform.Direct
	work string
	left Left // what the next up is given
}

func newRestartRig(t *testing.T) *restartRig {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0o700)
	cfg := config.Default()
	cfg.Listen = "127.0.0.1:0"
	cfg.StateDir = filepath.Join(root, "state")
	cfg.Socket = testagent.Socket(t)
	cfg.ClaudeHome = filepath.Join(root, "claude")
	cfg.Programs = testagent.Programs(t, bin)
	cfg.Public.Origin = "https://ir.example.com"
	os.MkdirAll(cfg.StateDir, 0o700)
	st := storetest.Open(t, filepath.Join(cfg.StateDir, "iridium.db"))
	work := filepath.Join(root, "work")
	os.MkdirAll(work, 0o700)
	r := &restartRig{t: t, cfg: cfg, st: st, l: &platform.Direct{}, work: work}
	t.Cleanup(func() { testagent.KillAll(r.l, "iridium-test-", session.HoldRoot(cfg.StatePath())) })
	return r
}

// up runs Iridium on the rig's state: a live to call it, and how to stop it.
func (r *restartRig) up() (*live, func()) { return r.upWith(nil) }

func (r *restartRig) upWith(hook func(*Server)) (*live, func()) {
	t := r.t
	h := hub.New()
	var srv *Server
	logf := testagent.Logf(t)
	m, err := session.New(session.Options{Config: r.cfg, Store: r.st, Hub: h, Launcher: r.l, Exe: os.Args[0], UnitPrefix: "iridium-test-", Logf: logf, Poll: 10 * time.Millisecond, ReadEvery: 20 * time.Millisecond, Tag: func(id string) string { return srv.Tag(id) }})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	srv = NewAfter(r.cfg, m, h, logf, r.left)
	srv.relay.RequireTurnMark = false // The restart fixture echoes messages without calling ir, as in start.
	srv.ch.GiveName = testNames(srv)
	if hook != nil {
		hook(srv)
	}
	logInHere(t, srv)
	tcp, unix, err := srv.Listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, tcp, unix) }()
	sock := &http.Client{Timeout: 20 * time.Second, Transport: loggedIn{state: r.cfg.StatePath(), socket: true, rt: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", r.cfg.SocketPath())
	}}}}
	l := &live{t: t, s: srv, cfg: r.cfg, work: r.work, base: "http://" + tcp.Addr().String(), web: stateClient(r.cfg.StatePath()), sock: sock}
	stop := sync.OnceFunc(func() { cancel(); <-done; srv.Close(); m.Close() })
	t.Cleanup(stop)
	return l, stop
}

// asWeb is method path (/v1/…) by login of this node on l: the status, the answer into out.
func asWeb(l *live, login, method, path string, body, out any) int {
	l.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, l.base+path, rd)
	req.Header.Set("Authorization", "Bearer "+l.s.webToken)
	req.Header.Set(HeaderLogin, login)
	req.Header.Set(satori.HeaderPlatform, l.s.self)
	resp, err := l.web.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil {
		json.Unmarshal(raw, out)
	}
	return resp.StatusCode
}

// Whose turn it is outlives a restart while the turn goes on (origin.go): a guest's own open
// question is still its own after one restart and after two, and it answers it then; a non-guest
// one's turn in a channel shared with the guest still acts as not a guest; once a turn is over
// nothing of it is kept, and a turn with none kept in such a channel counts as a guest's.
func TestOriginAcrossRestarts(t *testing.T) {
	t.Parallel()
	r := newRestartRig(t)
	l, stop := r.up()
	a := l.create(200, "socket", api.NewSession{Cwd: atHost(r.work)})
	var ms api.ChannelMembers
	l.want(200, "socket", "POST", "/v1/internal/channels/"+a+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	agent := ""
	for _, m := range ms.Members {
		if m.Session != "" {
			agent = m.Session
		}
	}
	l.want(200, "socket", "PUT", "/v1/internal/channels/"+a+"/people", api.People{People: []string{l.s.self + "/*"}}, nil)
	kumo := l.addPanel("kumo")
	info, err := l.s.gate().CreateWebLogin("guest")
	if err != nil {
		t.Fatal(err)
	}
	l.s.joined(webapp.Joined{Endpoint: info})
	guest := info.ID
	l.nameLogin(a, guest)
	nick := "@" + l.s.ch.Name(agent)
	asked := func(l *live) api.Ask {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if st, err := l.s.m.State(agent); err == nil && len(st.Asks) > 0 {
				return st.Asks[0]
			}
			if time.Now().After(end) {
				t.Fatal("no ask")
			}
		}
	}
	idle := func(l *live) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if st, err := l.s.m.State(agent); err == nil && len(st.Asks) == 0 && st.Status == api.StatusIdle && len(st.Queue) == 0 {
				return
			}
			if time.Now().After(end) {
				st, _ := l.s.m.State(agent)
				t.Fatalf("not idle: %s asks %d queue %d", st.Status, len(st.Asks), len(st.Queue))
			}
		}
	}
	// Back after a restart: the agent taken up, the ask there again.
	back := func(l *live) {
		t.Helper()
		handshaken(t, l.s, agent)
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if st, err := l.s.m.State(agent); err == nil && st.Live && len(st.Asks) == 1 && st.Asks[0].Card != nil {
				return
			}
			if time.Now().After(end) {
				t.Fatal("the ask not back")
			}
		}
	}
	hers := func(l *live) bool {
		t.Helper()
		var ns api.Needs
		asWeb(l, guest, "GET", "/v1/internal/needs", nil, &ns)
		return len(ns.Pending) == 1 && ns.Pending[0].Session == agent
	}

	// Her own question, across two restarts: hers, and answered by her.
	if code := asWeb(l, guest, "POST", "/v1/message.create", map[string]any{"channel_id": a, "content": nick + " please QUESTION"}, nil); code != 200 {
		t.Fatalf("said: %d", code)
	}
	q := asked(l)
	if !hers(l) {
		t.Fatal("her question not hers")
	}
	for range 2 {
		stop()
		l, stop = r.up()
		back(l)
		if !hers(l) {
			o, _ := l.s.originOf(agent)
			t.Fatalf("her question not hers after a restart (the turn's: %+v)", o)
		}
	}
	for _, b := range []string{"#0.1", "#1.0", "#submit"} {
		if code := asWeb(l, guest, "POST", "/v1/internal/button", map[string]any{"id": "ask:" + agent + ":" + q.RequestID + b}, nil); code != 200 {
			t.Fatalf("she answers it after two restarts (%s): %d", b, code)
		}
	}
	idle(l)
	for end := time.Now().Add(10 * time.Second); r.st.Kept(originKey(agent)) != "" || r.st.Kept(askOriginKey(agent, q.RequestID)) != ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the turn and its ask over, still kept: %q %q", r.st.Kept(originKey(agent)), r.st.Kept(askOriginKey(agent, q.RequestID)))
		}
	}

	// One not a guest's turn (waiting on its question) across a restart: still not a guest.
	if code := asWeb(l, kumo, "POST", "/v1/message.create", map[string]any{"channel_id": a, "content": nick + " please QUESTION"}, nil); code != 200 {
		t.Fatalf("said: %d", code)
	}
	p := asked(l)
	stop()
	l, stop = r.up()
	back(l)
	if o, ok := l.s.originOf(agent); !ok || o.Login != kumo || !l.s.nonGuestID(o) {
		t.Fatalf("the non-guest's turn after a restart: %+v %v", o, ok)
	}
	if code := l.do("agent-in:"+agent, "GET", "/v1/internal/settings", nil, nil); code != 200 {
		t.Fatalf("its agent's ir after a restart: %d", code)
	}
	if hers(l) {
		t.Fatal("the non-guest's question hers")
	}
	for _, b := range []string{"#0.1", "#1.0", "#submit"} {
		if code := asWeb(l, kumo, "POST", "/v1/internal/button", map[string]any{"id": "ask:" + agent + ":" + p.RequestID + b}, nil); code != 200 {
			t.Fatalf("the non-guest answers it (%s): %d", b, code)
		}
	}
	idle(l)
	stop()
}

// noteOrigin: a turn of c's (by an agent's ir, via: of that session's turn's) goes on in session
// id now, as if a message of theirs began it, till its end.
func (s *Server) noteOrigin(c caller, id, via string) {
	o := s.originFor(c, via)
	s.turns.mu.Lock()
	s.turns.init()
	s.turns.turn[id] = &turnOf{base: &o}
	s.turns.last[id] = o
	s.turns.mu.Unlock()
	s.keepOrigin(originKey(id), &o)
}

func TestOriginHostTermWakeAcrossRestart(t *testing.T) {
	t.Parallel()
	r := newRestartRig(t)
	l, stop := r.up()
	ch := l.create(200, "socket", api.NewSession{Cwd: atHost(r.work)})
	var ms api.ChannelMembers
	l.want(200, "socket", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	sid := ""
	for _, m := range ms.Members {
		if m.Session != "" {
			sid = m.Session
		}
	}
	wait := func(what string, cond func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !cond(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	nick := "@" + l.s.ch.Name(sid)
	l.want(200, "socket", "POST", "/v1/message.create", map[string]any{"channel_id": ch, "content": nick + " please QUESTION"}, nil)
	var ask api.Ask
	wait("ask and route", func() bool {
		if l.s.route.Now(sid) == "" {
			return false
		}
		st, err := l.s.m.State(sid)
		if err != nil || len(st.Asks) == 0 {
			return false
		}
		ask = st.Asks[0]
		return true
	})
	var sc api.TermScreen
	l.want(200, "agent-in:"+sid, "POST", "/v1/internal/terms/run", api.TermRun{Line: "echo step 30/48; sleep 600", Wait: 1}, &sc)
	if !sc.Running || sc.Term == "" {
		t.Fatalf("expected running host terminal, got %+v", sc)
	}
	termID := sc.Term
	for _, b := range []string{"#0.1", "#1.0", "#submit"} {
		l.want(200, "socket", "POST", "/v1/internal/button", map[string]any{"id": "ask:" + sid + ":" + ask.RequestID + b}, nil)
	}
	wait("turn end", func() bool { return l.s.route.Now(sid) == "" })
	led, ok := r.st.SessionLedger(sid)
	if !ok || led.Back == nil || led.Back.Terminal != termID {
		t.Fatalf("missing back ledger before restart: %+v", led)
	}
	resumeInput := led.Back.ResumeInput
	stop()

	led.Back.CheckAt = 1
	if err := r.st.PutSessionLedger(sid, led); err != nil {
		t.Fatal(err)
	}
	l, stop = r.up()
	defer stop()
	if kept := r.st.Kept(restartTermsKey); kept != "" {
		t.Fatalf("saved terms not cleared at startup: %q", kept)
	}
	wait("agent woken after restart", func() bool {
		gotSess, state, accepted := r.st.InputOf(resumeInput)
		return accepted && gotSess == sid && state == "sent"
	})
	var after api.TermScreen
	l.want(200, "agent-in:"+sid, "GET", "/v1/internal/terms/"+termID+"/screen?now", nil, &after)
	if after.Running || after.Exit != nil || !strings.Contains(after.Text, "step 30/48") || after.Error != restartCutOff {
		t.Fatalf("unexpected screen after restart: %+v", after)
	}
	l.waitSaid("socket", ch, "Command in "+termID+" ended")
}

func TestOriginComputerTermWakeAcrossRestart(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fixedAddr := ln.Addr().String()
	ln.Close()

	r := newRestartRig(t)
	r.cfg.Listen = fixedAddr
	var hb *remote.Hub
	l, stop := r.upWith(func(s *Server) {
		hb = &remote.Hub{}
		s.Remote = hb
		s.WatchMachines()
	})
	owner := l.addPanel("owner")
	if code, _, e := l.pairFrom("", api.PairRequest{Name: "box", OS: "linux", MachineID: "box-hash"}); code != 200 {
		t.Fatalf("pair: %d %+v", code, e)
	}
	nd := l.pending()
	l.s.asks.take(nd.ID)
	tok, err := l.s.pairAllowed(nd, owner)
	if err != nil {
		t.Fatal(err)
	}
	boxID := tok.app.ID
	exe, err := executor.New(executor.Options{
		URL:       "ws" + strings.TrimPrefix(l.base, "http") + "/v1/internal/exec",
		Token:     tok.token,
		State:     t.TempDir(),
		Logf:      t.Logf,
		MachineID: "box-hash",
		Home:      t.TempDir(),
		Shell:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ectx, ecancel := context.WithCancel(context.Background())
	edone := make(chan struct{})
	go func() { _ = exe.Run(ectx); close(edone) }()
	t.Cleanup(func() { ecancel(); <-edone; exe.Close() })

	wait := func(what string, cond func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !cond(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	wait("computer online", func() bool {
		mc := hb.Machine(boxID)
		if mc == nil {
			return false
		}
		_, ok := mc.Hello()
		return ok
	})

	ch := l.create(200, "socket", api.NewSession{Cwd: atHost(r.work)})
	var ms api.ChannelMembers
	l.want(200, "socket", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	sid := ""
	for _, m := range ms.Members {
		if m.Session != "" {
			sid = m.Session
		}
	}
	l.want(200, "socket", "PUT", "/v1/internal/channels/"+ch+"/people", api.People{People: []string{l.s.self + "/*"}}, nil)
	nick := "@" + l.s.ch.Name(sid)
	if code := asWeb(l, owner, "POST", "/v1/message.create", map[string]any{"channel_id": ch, "content": nick + " please QUESTION"}, nil); code != 200 {
		t.Fatalf("said: %d", code)
	}
	var ask api.Ask
	wait("ask and route", func() bool {
		if l.s.route.Now(sid) == "" {
			return false
		}
		st, err := l.s.m.State(sid)
		if err != nil || len(st.Asks) == 0 {
			return false
		}
		ask = st.Asks[0]
		return true
	})

	flag := filepath.Join(t.TempDir(), "done.flag")
	line := "echo one; while [ ! -e " + flag + " ]; do sleep 0.05; done; echo two; exit 4"
	var sc api.TermScreen
	l.want(200, "agent-in:"+sid, "POST", "/v1/internal/terms/run", api.TermRun{Computer: boxID, Line: line, Wait: 1}, &sc)
	if !sc.Running || sc.Term == "" {
		t.Fatalf("expected running computer terminal, got %+v", sc)
	}
	termID := sc.Term
	for _, b := range []string{"#0.1", "#1.0", "#submit"} {
		if code := asWeb(l, owner, "POST", "/v1/internal/button", map[string]any{"id": "ask:" + sid + ":" + ask.RequestID + b}, nil); code != 200 {
			t.Fatalf("answer %s: %d", b, code)
		}
	}
	wait("turn end", func() bool { return l.s.route.Now(sid) == "" })
	led, ok := r.st.SessionLedger(sid)
	if !ok || led.Back == nil || led.Back.Terminal != termID {
		t.Fatalf("missing back ledger before restart: %+v", led)
	}
	resumeInput := led.Back.ResumeInput

	// First restart without Remote attached verifies 409 offline and kept waiting ledger.
	stop()
	exe.Drop()
	led.Back.CheckAt = 1
	if err := r.st.PutSessionLedger(sid, led); err != nil {
		t.Fatal(err)
	}
	l, stop = r.upWith(nil)
	if code := asWeb(l, owner, "GET", "/v1/internal/terms/"+termID, nil, nil); code != 409 {
		t.Fatalf("GET /v1/internal/terms/%s as owner while offline: %d, want 409", termID, code)
	}
	l.s.relay.WaitBacks()
	if cur, ok := r.st.SessionLedger(sid); !ok || cur.Back == nil {
		t.Fatalf("waiting ledger dropped while computer offline: %+v", cur)
	}

	// Second restart with Remote attached lets executor reconnect and finish normally.
	stop()
	l, stop = r.upWith(func(s *Server) {
		hb = &remote.Hub{}
		s.Remote = hb
		s.WatchMachines()
	})
	defer stop()
	wait("computer reconnect", func() bool {
		mc := hb.Machine(boxID)
		if mc == nil {
			return false
		}
		_, ok := mc.Hello()
		return ok
	})
	wait("terminal reattached", func() bool {
		t := l.s.terms.Get(termID)
		return t != nil && t.Backend() != nil
	})
	if err := os.WriteFile(flag, []byte("go"), 0o600); err != nil {
		t.Fatal(err)
	}
	wait("computer command exited", func() bool {
		t := l.s.terms.Get(termID)
		if t == nil {
			return false
		}
		ended, _, _ := t.Ended()
		return ended
	})
	if cur, ok := r.st.SessionLedger(sid); ok && cur.Back != nil {
		cur.Back.CheckAt = 1
		if err := r.st.PutSessionLedger(sid, cur); err != nil {
			t.Fatal(err)
		}
	}
	l.s.relay.WaitBacks()
	wait("agent woken after computer exit", func() bool {
		gotSess, state, accepted := r.st.InputOf(resumeInput)
		return accepted && gotSess == sid && state == "sent"
	})
	var after api.TermScreen
	l.want(200, "agent-in:"+sid, "GET", "/v1/internal/terms/"+termID+"/screen?now", nil, &after)
	if after.Running || after.Exit == nil || *after.Exit != 4 || after.Error != "" || !strings.Contains(after.Text, "one") || !strings.Contains(after.Text, "two") {
		t.Fatalf("unexpected screen after computer exit: %+v", after)
	}
}
