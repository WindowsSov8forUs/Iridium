package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

func TestMain(m *testing.M) {
	if code, ok := testagent.Main(); ok {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func setup(t *testing.T) (*Server, config.Config, string) {
	t.Helper()
	return setupWith(t, nil)
}

// setupWith is setup with the session manager's options changed by edit first.
func setupWith(t *testing.T, edit func(*session.Options)) (*Server, config.Config, string) {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0o700)
	cfg := config.Default()
	cfg.Listen = "127.0.0.1:0"
	cfg.StateDir = filepath.Join(root, "state")
	cfg.Socket = filepath.Join(root, "run", "ir.sock")
	cfg.ClaudeHome = filepath.Join(root, "claude")
	cfg.Programs = testagent.Programs(t, bin)
	os.MkdirAll(cfg.StateDir, 0o700)
	st, err := store.Open(filepath.Join(cfg.StateDir, "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := hub.New()
	l := &platform.Direct{}
	var srv *Server
	tag := func(id string) string { return srv.Tag(id) }
	o := session.Options{Config: cfg, Store: st, Hub: h, Launcher: l, Exe: os.Args[0], UnitPrefix: "iridium-test-", Logf: t.Logf, Poll: 10 * time.Millisecond, ReadEvery: 20 * time.Millisecond, Tag: tag}
	if edit != nil {
		edit(&o)
	}
	m, err := session.New(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		m.Close()
		testagent.KillAll(l, "iridium-test-")
	})
	work := filepath.Join(root, "work")
	os.MkdirAll(work, 0o700)
	srv = New(cfg, m, h, t.Logf)
	// Its home in the test's directory: the scratch folder made there, never in the user's.
	srv.Home = filepath.Join(root, "home")
	os.MkdirAll(srv.Home, 0o700)
	// The tests call agents by the numbered nicks (claude2); TestDefaultNick has the others.
	srv.ch.Numbered = true
	t.Cleanup(srv.Close)
	return srv, cfg, work
}

func call(t *testing.T, c *http.Client, method, url string, body any, out any) int {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, r)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func TestGuard(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	h := s.Handler(false)
	for _, c := range []struct {
		method, host, origin string
		want                 int
	}{
		{"GET", "127.0.0.1:7810", "", 200},
		{"GET", "localhost:7810", "", 200},
		{"GET", "evil.example:7810", "", http.StatusMisdirectedRequest},
		{"POST", "127.0.0.1:7810", "http://evil.example", http.StatusForbidden},
		{"POST", "127.0.0.1:7810", "http://127.0.0.1:7810", http.StatusBadRequest}, // let through, then a bad body
	} {
		path := "/v1/internal/roles"
		req := httptest.NewRequest(c.method, "http://"+c.host+path, strings.NewReader("{"))
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != c.want {
			t.Errorf("%s %s origin %q: %d, want %d", c.method, c.host, c.origin, w.Code, c.want)
		}
	}
}

// A turn over HTTP, in a channel with one agent: the stream gives the agent's session's state
// whole and the drafts; the page then fetches the blocks after the end it knew.
func TestTurnOverHTTP(t *testing.T) {
	t.Parallel()
	s, cfg, work := setup(t)
	tcp, unix, err := s.Listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx, tcp, unix) }()
	base := "http://" + tcp.Addr().String()
	c := &http.Client{Timeout: 10 * time.Second}

	created, code := createAt(t, c, base, api.NewSession{Agent: "claude", Cwd: work})
	if code != 200 || created == "" {
		t.Fatalf("create: %d %+v", code, created)
	}
	// The channel made, and its agent's session: the stream, the record and the session's own
	// routes are the agent's, what is said is the channel's.
	ch := created
	id := agentAt(t, c, base, ch)
	if id == ch {
		t.Fatalf("the agent's session is the channel %s", ch)
	}
	if code := call(t, c, "GET", base+"/v1/internal/sessions/nope", nil, nil); code != 422 {
		t.Errorf("unknown session: %d", code)
	}
	// A key the daemon does not know is left out, and the stream says so; the rest goes on.
	states := watchStates(t, base, nil, "list", "bad", "session:"+id)
	events := make(chan [2]string, 100)
	go func() {
		for st := range states {
			events <- [2]string{st.Type, string(st.Data)}
		}
	}()

	if code, sent := sendAt(t, c, base, ch, api.Send{Text: "hello"}); code != 200 || sent.Input == "" {
		t.Fatalf("send: %d", code)
	}
	var draft strings.Builder
	sealed := ""
	var last api.SessionState
	gotList, gotBad := false, false
	for deadline := time.After(10 * time.Second); last.Last == nil || !strings.HasPrefix(last.Last.Text, "ok: #1: hello") || last.Status != api.StatusIdle; {
		select {
		case e := <-events:
			switch e[0] {
			case "draft":
				var d api.DraftEvent
				json.Unmarshal([]byte(e[1]), &d)
				draft.WriteString(d.Text)
				if d.Done {
					sealed = draft.String()
				}
			case "state":
				var se struct {
					Key     string          `json:"key"`
					Value   json.RawMessage `json:"value"`
					Ignored string          `json:"ignored"`
				}
				json.Unmarshal([]byte(e[1]), &se)
				if se.Key == "bad" {
					gotBad = se.Ignored == "unknown"
				} else if se.Key == "list" {
					gotList = true
				} else {
					last = api.SessionState{}
					json.Unmarshal(se.Value, &last)
				}
			}
		case <-deadline:
			t.Fatalf("no reply on the stream; last state %+v", last)
		}
	}
	// What the agent was given is a channel's turn: the words under their number, then the
	// channel's context. The fake agent answers "ok: " and all of it.
	page := pageAt(t, c, base, id)
	if len(page.Blocks) != 2 || page.Blocks[0].From != "Iridium" || !strings.HasPrefix(page.Blocks[0].Text, "#1: hello\n") || !strings.Contains(page.Blocks[0].Text, "<channel-context>") || page.End != last.End {
		t.Fatalf("page: %+v", page)
	}
	reply := "ok: " + page.Blocks[0].Text
	if draft.String() != reply || !gotList || !gotBad || last.End == 0 {
		t.Errorf("draft %q, want %q, list %v, bad key told %v, end %d", draft.String(), reply, gotList, gotBad, last.End)
	}
	// The draft is sealed after its text, before the turn's end is told.
	if sealed != reply {
		t.Errorf("draft sealed at %q", sealed)
	}
	if page.Blocks[1].Text != reply {
		t.Errorf("the reply in the record: %q, want %q", page.Blocks[1].Text, reply)
	}
	var full satori.Message
	if code := satAt(t, c, base, "internal/block.get", map[string]any{"channel_id": id, "message_id": page.Blocks[1].At}, &full); code != 200 || !strings.Contains(full.Content, "ok: #1: hello") {
		t.Errorf("full: %d %+v", code, full)
	}
	if code := satAt(t, c, base, "internal/block.get", map[string]any{"channel_id": id, "message_id": "1.0"}, nil); code != 422 {
		t.Errorf("full at nothing: %d", code)
	}
	// The same API on the unix socket, as the local terminal.
	st, err := os.Stat(cfg.SocketPath())
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("socket: %v %v", st.Mode(), err)
	}
	uc := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", cfg.SocketPath())
	}}}
	if code, _ := sendAt(t, uc, "http://ir", ch, api.Send{Text: "again"}); code != 200 {
		t.Fatalf("send over the socket: %d", code)
	}
	waitAfter := func(end int64) api.MessagePage {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var l struct {
				Data satori.PageData `json:"_data"`
			}
			satAt(t, uc, "http://ir", "internal/block.list", map[string]any{"channel_id": id, "next": itoa(end), "direction": "after", "_data": map[string]any{"blocks": true}}, &l)
			after := api.MessagePage{Blocks: l.Data.Blocks, Start: l.Data.Start, End: l.Data.End}
			if len(after.Blocks) == 2 {
				return after
			}
			if time.Now().After(deadline) {
				t.Fatalf("nothing after %d: %+v", end, after)
			}
		}
	}
	after := waitAfter(page.End)
	// Given under the number it has in the channel (after "hello" and the agent's reply).
	var said satori.BidiList[satori.Message]
	satAt(t, c, base, "message.list", map[string]any{"channel_id": ch}, &said)
	n := ""
	for _, m := range said.Data {
		if m.Content == "again" {
			n = m.ID
		}
	}
	if n == "" || n == "1" {
		t.Fatalf("\"again\" in the channel under %q: %+v", n, said.Data)
	}
	if after.Blocks[0].From != "Iridium" || !strings.HasPrefix(after.Blocks[0].Text, "#"+n+": again") || after.Blocks[1].Text != "ok: "+after.Blocks[0].Text {
		t.Errorf("after, \"again\" being #%s: %+v", n, after.Blocks)
	}
	// An agent's ir in another session: its session is not in this channel, and it does not
	// speak there (kumo, 2026-12-04; a letter from that session before), nor to the agent's
	// session (no channel is made for an agent that speaks to a session).
	for _, to := range []string{ch, id} {
		req, _ := http.NewRequest("POST", "http://ir/v1/message.create", strings.NewReader(`{"channel_id":"`+to+`","_data":{"text":"from a session"}}`))
		req.Header.Set(HeaderAgent, "1")
		req.Header.Set(HeaderSession, "caller-1")
		req.Header.Set(satori.HeaderPlatform, "local")
		req.Header.Set(satori.HeaderUser, "local")
		if resp, err := uc.Do(req); err != nil || resp.StatusCode != 403 {
			t.Fatalf("an agent's send from another session to %s: %v %v", to, resp, err)
		}
	}
	// Ultracode, on the running agent (the fake Claude's model takes it).
	if code := call(t, c, "PUT", base+"/v1/internal/sessions/"+id+"/ultracode", api.SetUltracode{Ultracode: true}, nil); code != 200 {
		t.Errorf("ultracode: %d", code)
	}
	var live api.SessionState
	call(t, c, "GET", base+"/v1/internal/sessions/"+id, nil, &live)
	if live.Ultracode == nil || !live.Ultracode.On {
		t.Errorf("ultracode state: %+v", live.Ultracode)
	}
	// Its key, pressed: off; a button it has not is a bad request.
	if len(live.Attached) != 1 || !strings.Contains(live.Attached[0].Content["en"], " pressed") {
		t.Errorf("attached: %+v", live.Attached)
	}
	press := func(bid string) int {
		b, _ := json.Marshal(map[string]string{"id": bid})
		req, _ := http.NewRequest("POST", base+"/v1/internal/button", bytes.NewReader(b))
		req.Header.Set(satori.HeaderPlatform, "local")
		req.Header.Set(satori.HeaderUser, "local")
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := press("att:" + id + ":ir:claude.ultracode"); code != 200 {
		t.Errorf("the key pressed: %d", code)
	}
	call(t, c, "GET", base+"/v1/internal/sessions/"+id, nil, &live)
	if live.Ultracode == nil || live.Ultracode.On || len(live.Attached) != 1 || strings.Contains(live.Attached[0].Content["en"], " pressed") {
		t.Errorf("after the key: %+v %+v", live.Ultracode, live.Attached)
	}
	if code := press("att:" + id + ":ir:x.other"); code != 400 {
		t.Errorf("an unknown button: %d", code)
	}
	// A second daemon on the same socket is refused.
	if _, _, err := s.Listen(); err == nil {
		t.Error("listened twice on one socket")
	}
	// /clear is Iridium's: the reply names the channel, whose agent goes on in a new session in
	// the old one's place; no input written.
	code, cleared := sendAt(t, c, base, ch, api.Send{Text: "/clear"})
	if code != 200 || cleared.Session != ch || !cleared.Command || cleared.Input != "" {
		t.Fatalf("clear: %d %+v", code, cleared)
	}
	next := agentAt(t, c, base, ch)
	if next == id || next == ch {
		t.Fatalf("clear: the channel's agent is %s still (the channel %s)", next, ch)
	}
	if again := pageAt(t, c, base, next); len(again.Blocks) != 0 {
		t.Errorf("the cleared session has words: %+v", again.Blocks)
	}
	// The old one's agent is stopping already (archived): stop the new one.
	if code := call(t, c, "POST", base+"/v1/internal/sessions/"+next+"/stop", nil, nil); code != 200 {
		t.Errorf("stop: %d", code)
	}
	// Shutting down with the event stream still open ends it at once, and the socket goes. The
	// clients' spare connections go first: one dialed but never used would hold the shutdown.
	c.CloseIdleConnections()
	uc.CloseIdleConnections()
	http.DefaultClient.CloseIdleConnections()
	start := time.Now()
	cancel()
	if err := <-served; err != nil || time.Since(start) > time.Second {
		t.Errorf("shutdown took %v: %v", time.Since(start), err)
	}
	if _, err := os.Stat(cfg.SocketPath()); !os.IsNotExist(err) {
		t.Errorf("socket left: %v", err)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }
