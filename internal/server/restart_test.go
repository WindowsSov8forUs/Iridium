package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/store/storetest"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

// daemon is one run of the daemon on a state that outlives it.
type daemon struct {
	base string
	stop func()
	srv  *Server
}

func runDaemon(t *testing.T, cfg config.Config, st *store.Store, l *platform.Direct) *daemon {
	t.Helper()
	h := hub.New()
	var srv *Server
	m, err := session.New(session.Options{Config: cfg, Store: st, Hub: h, Launcher: l, Exe: os.Args[0], UnitPrefix: "iridium-test-", Logf: t.Logf, Poll: 10 * time.Millisecond, ReadEvery: 20 * time.Millisecond, Tag: func(id string) string { return srv.Tag(id) }})
	if err != nil {
		t.Fatal(err)
	}
	// As the daemon does (cmd/iridium): the old sessions moved before any is taken up.
	m.Load()
	AfterLoad(cfg, m, t.Logf)
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	srv = New(cfg, m, h, t.Logf)
	srv.relay.RequireTurnMark = false // The restart fixture echoes messages without calling ir, as in start.
	srv.Home = filepath.Join(cfg.StateDir, "home") // the scratch folder made there
	logInHere(t, srv)
	tcp, unix, err := srv.Listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, tcp, unix) }()
	d := &daemon{base: "http://" + tcp.Addr().String(), srv: srv}
	d.stop = func() { cancel(); <-done; srv.Close(); m.Close() }
	return d
}

// After a restart, over HTTP: the open ask of a channel's agent is back with its card and POST
// /v1/internal/button ends the turn, its reply said in the channel; the context and the quota
// come back as last read, on GET and on the stream.
func TestRestartOverHTTP(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0o700)
	cfg := config.Default()
	cfg.Listen = "127.0.0.1:0"
	cfg.StateDir = filepath.Join(root, "state")
	cfg.Socket = filepath.Join(root, "run", "ir.sock")
	cfg.ClaudeHome = filepath.Join(root, "claude")
	cfg.Programs = testagent.Programs(t, bin)
	work := filepath.Join(root, "work")
	os.MkdirAll(work, 0o700)
	os.MkdirAll(cfg.StateDir, 0o700)
	st, err := store.Open(storetest.Seeded(t, filepath.Join(cfg.StateDir, "iridium.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	l := &platform.Direct{}
	t.Cleanup(func() { testagent.KillAll(l, "iridium-test-") })
	c := stateClient(cfg.StatePath())
	state := func(base, id string) api.SessionState {
		var s api.SessionState
		if code := call(t, c, "GET", base+"/v1/internal/sessions/"+id, nil, &s); code != 200 {
			t.Fatalf("state: %d", code)
		}
		return s
	}
	wait := func(base, id, what string, ok func(api.SessionState) bool) api.SessionState {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if s := state(base, id); ok(s) {
				return s
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s: %+v", what, state(base, id))
			}
		}
	}

	d := runDaemon(t, cfg, st, l)
	created, _ := createAt(t, c, d.base, api.NewSession{Agent: api.AgentClaude, Cwd: atHost(work), Text: "first"})
	// The channel made, and its agent's session: the ask, the context and the state are the
	// session's; what is said to it is said in the channel.
	ch := created
	id := agentAt(t, c, d.base, ch)
	before := wait(d.base, id, "the context", func(s api.SessionState) bool { return s.Context != nil && s.Status == api.StatusIdle })
	_, sent := sendAt(t, c, d.base, ch, api.Send{Text: "please ASK"})
	if sent.Seq == 0 {
		t.Fatalf("not said in the channel: %+v", sent)
	}
	wait(d.base, id, "the ask", func(s api.SessionState) bool { return s.Status == api.StatusWaiting })
	d.stop()

	d = runDaemon(t, cfg, st, l)
	defer d.stop()
	// Past the replayed output and the new handshake both: an ask answered before the handshake
	// is told open again by it (session.TestAskAfterRestart waits the same).
	time.Sleep(300 * time.Millisecond)
	s := wait(d.base, id, "the ask again", func(s api.SessionState) bool { return s.Live && len(s.Asks) == 1 && s.Asks[0].Card != nil })
	if s.Context == nil || s.Context.At != before.Context.At || s.Context.Used != before.Context.Used {
		t.Errorf("context after the restart: %+v, before %+v", s.Context, before.Context)
	}

	// The stream's first state: the context's parts, as last read; the quota as asked for.
	got := map[string]json.RawMessage{}
	states := watchStates(t, d.base, nil, "context:"+id)
	for deadline := time.After(5 * time.Second); len(got) < 1; {
		select {
		case st := <-states:
			var e struct {
				Key   string          `json:"key"`
				Value json.RawMessage `json:"value"`
			}
			json.Unmarshal(st.Data, &e)
			got[e.Key] = e.Value
		case <-deadline:
			t.Fatalf("states after the restart: %d", len(got))
		}
	}
	var cx api.Context
	var q api.Quota
	json.Unmarshal(got["context:"+id], &cx)
	if code := call(t, c, "GET", d.base+"/v1/internal/quota", nil, &q); code != 200 {
		t.Fatalf("quota: %d", code)
	}
	if cx.Used != 100 || len(cx.Categories) == 0 || cx.At != before.Context.At {
		t.Errorf("context:<id> after the restart: %s", got["context:"+id])
	}
	if len(q.Agents) != 1 || len(q.Agents[0].Windows) != 1 || q.Agents[0].At == 0 {
		t.Errorf("quota after the restart: %+v", q)
	}

	if code := answerAt(t, c, d.base, api.CardAnswer{Card: s.Asks[0].Card.ID, Option: "allow"}); code != 200 {
		t.Fatalf("answer: %d", code)
	}
	// The fake agent answers "ok: " and what it was given: the words under their number in the
	// channel. Its reply is the session's last words, and is said in the channel.
	reply := "ok: #" + itoa(sent.Seq) + ": please ASK"
	wait(d.base, id, "the reply", func(s api.SessionState) bool {
		return s.Last != nil && strings.HasPrefix(s.Last.Text, reply) && s.Status == api.StatusIdle
	})
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var said satori.BidiList[satori.Message]
		satAt(t, c, d.base, "message.list", map[string]any{"channel_id": ch}, &said)
		if slices.ContainsFunc(said.Data, func(m satori.Message) bool {
			return m.User != nil && m.User.ID == ident.AgentOf(d.srv.self, id) && strings.HasPrefix(m.Content, reply)
		}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the reply not said in the channel: %+v", said.Data)
		}
	}
}
