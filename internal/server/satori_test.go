package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// satoriCall posts body to /v1/path with an app's TOKEN as login (Satori's headers, the platform
// its ID): the status, the reply into out, the error.
func (l *live) satoriCall(tok api.Token, login, path string, body, out any) (int, api.Error) {
	l.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", l.base+"/v1/"+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	req.Header.Set(satori.HeaderPlatform, tok.App.ID)
	if login != "" {
		req.Header.Set(satori.HeaderUser, login)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var e api.Error
	json.Unmarshal(raw, &e)
	if out != nil && resp.StatusCode == 200 {
		json.Unmarshal(raw, out)
	}
	return resp.StatusCode, e
}

type satoriWS struct {
	t *testing.T
	c *websocket.Conn
}

func (l *live) satoriDial(header http.Header) *satoriWS {
	l.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(l.base, "http")+"/v1/events", &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(func() { c.CloseNow() })
	return &satoriWS{t: l.t, c: c}
}

func (w *satoriWS) send(op int, body any) {
	b, _ := json.Marshal(map[string]any{"op": op, "body": body})
	if err := w.c.Write(context.Background(), websocket.MessageText, b); err != nil {
		w.t.Fatal(err)
	}
}

func (w *satoriWS) read(out any) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, b, err := w.c.Read(ctx)
	if err != nil {
		return -1, err
	}
	var sig satori.Signal
	json.Unmarshal(b, &sig)
	if out != nil {
		json.Unmarshal(sig.Body, out)
	}
	return sig.Op, nil
}

// event waits for the next event that ok takes.
func (w *satoriWS) event(ok func(satori.Event) bool) satori.Event {
	w.t.Helper()
	for {
		var ev satori.Event
		op, err := w.read(&ev)
		if err != nil {
			w.t.Fatalf("no event: %v", err)
		}
		if op == satori.OpEvent && ok(ev) {
			return ev
		}
	}
}

// Satori with ir against a real daemon: the login by header (a new one waits), the events over the
// WebSocket by the app's TOKEN, a message into a session and its reply, an ask answered by its
// button (a tool approval by one not a guest, a question by the app), an upload, and the app
// removed closing its stream.
func TestSatori(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, cfg config.Config, work string) {
		empty := t.TempDir()
		s.Discover = discover.New(discover.Options{ClaudeDir: cfg.ClaudeHome, CodexHome: empty, PiSessions: empty, DshHome: empty, Store: s.st, Hub: s.hub, Procs: discover.ProcFS{Root: empty}, Logf: t.Logf})
	})
	app := l.newApp("bridge")

	// A login the first time: login_pending, as anywhere; allowed, it speaks.
	if code, e := l.satoriCall(app, "alice", "login.get", nil, nil); code != 403 || e.Code != "login_pending" {
		t.Fatalf("a new login: %d %+v", code, e)
	}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+l.pending().ID, api.NeedAnswer{Allow: true}, nil)
	var lg satori.Login
	if code, e := l.satoriCall(app, "alice", "login.get", nil, &lg); code != 200 || lg.Platform != satori.Platform || lg.User.ID != "alice" {
		t.Fatalf("login.get: %d %+v %+v", code, e, lg)
	}
	// The platform is the app's ID; no login, no say; the host and a bad TOKEN are no apps.
	other := app
	other.App.ID = "someone-else"
	if code, e := l.satoriCall(other, "alice", "login.get", nil, nil); code != 403 || e.Code != "no_such_login" {
		t.Errorf("another platform: %d %+v", code, e)
	}
	if code, e := l.satoriCall(app, "", "login.get", nil, nil); code != 403 || e.Code != "no_such_login" {
		t.Errorf("no login: %d %+v", code, e)
	}
	// The host's page speaks Satori too, as the person it is logged in as; "local" is no login.
	var raw string
	if code := l.do("web", "POST", "/v1/login.get", nil, &raw); code != 403 || !strings.Contains(raw, "no_such_login") {
		t.Errorf("the host unnamed: %d %s", code, raw)
	}
	hreq, _ := http.NewRequest("POST", l.base+"/v1/login.get", strings.NewReader("{}"))
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set(satori.HeaderPlatform, "local")
	hreq.Header.Set(satori.HeaderUser, "local")
	if resp, err := l.web.Do(hreq); err != nil || resp.StatusCode != 403 {
		t.Errorf("the host as local/local: %v %v", resp, err)
	} else {
		resp.Body.Close()
	}
	hreq, _ = http.NewRequest("POST", l.base+"/v1/login.get", strings.NewReader("{}"))
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set(satori.HeaderPlatform, l.s.self)
	hreq.Header.Set(satori.HeaderUser, l.s.meID())
	if resp, err := l.web.Do(hreq); err != nil || resp.StatusCode != 200 {
		t.Errorf("the host as its person: %v %v", resp, err)
	} else {
		var hl satori.Login
		json.NewDecoder(resp.Body).Decode(&hl)
		resp.Body.Close()
		if hl.Platform != satori.Platform || hl.User == nil || hl.User.ID != l.s.meID() {
			t.Errorf("the host's login: %+v", hl)
		}
	}
	// Iridium's own API under /v1/internal/.
	if code := l.do("web", "GET", "/v1/internal/agents", nil, nil); code != 200 {
		t.Errorf("/v1/internal/agents: %d", code)
	}
	if code, _ := l.satoriCall(api.Token{App: app.App, Token: "ir_nope"}, "alice", "login.get", nil, nil); code != 401 {
		t.Errorf("a bad TOKEN: %d", code)
	}
	if code, e := l.satoriCall(app, "alice", "nothing.here", nil, nil); code != 404 || e.Code != "no_such_api" {
		t.Errorf("no API: %d %+v", code, e)
	}

	// The app one of its people: an app hears the channels it is in (kumo, 2026-12-02).
	created := l.create(200, "socket", api.NewSession{Agent: "claude", Cwd: atHost(l.work), Members: &api.ChannelSetup{People: []string{l.s.self + "/*", l.s.appMember(app.App.ID)}, On: onFrom("*")}})
	id := created
	if code, e := l.satoriCall(app, "alice", "channel.get", map[string]string{"channel_id": "nope"}, nil); code != 422 || e.Code != "no_such_session" {
		t.Errorf("no session: %d %+v", code, e)
	}
	var ch satori.Channel
	if code, _ := l.satoriCall(app, "alice", "channel.get", map[string]string{"channel_id": id}, &ch); code != 200 || ch.ID != id {
		t.Errorf("channel.get: %d %+v", code, ch)
	}

	// The stream: no header, the TOKEN in IDENTIFY.
	w := l.satoriDial(nil)
	w.send(satori.OpIdentify, satori.Identify{Token: app.Token})
	var ready satori.Ready
	if op, err := w.read(&ready); op != satori.OpReady || err != nil || len(ready.Logins) != 1 || ready.Logins[0].User.ID != "alice" {
		t.Fatalf("READY: %d %v %+v", op, err, ready)
	}
	w.send(satori.OpPing, nil)
	if op, _ := w.read(nil); op != satori.OpPong {
		t.Fatalf("PONG: %d", op)
	}

	var sent []satori.Message
	if code, e := l.satoriCall(app, "alice", "message.create", map[string]string{"channel_id": id, "content": "hello &amp; bye"}, &sent); code != 200 || len(sent) != 1 || sent[0].ID == "" {
		t.Fatalf("message.create: %d %+v %+v", code, e, sent)
	}
	var said *satori.Event // the person's own message, as the others see it
	reply := w.event(func(ev satori.Event) bool {
		if ev.XData != nil && ev.XData.Kind == "user" {
			said = &ev
		}
		return ev.Type == "message-created" && ev.XData != nil && ev.XData.Kind == "reply"
	})
	if said == nil || said.Message.ID != sent[0].ID || said.User.ID != "alice" || said.Message.Content != "hello &amp; bye" {
		t.Fatalf("the person's message: %+v", said)
	}
	// Its _data as message.list has it: the input it was sent as, for a page hearing it live.
	if d, ok := said.Message.Data.(map[string]any); !ok || d["input"] == nil || d["input"] == "" {
		t.Errorf("the person's message has no input: %+v", said.Message.Data)
	}
	// The reply is its agent's, a session of its own: what it was given, the words under their
	// number.
	agent := l.agentOf(id)
	if !regexp.MustCompile(`^ok: #\d+: hello &amp; bye$`).MatchString(reply.Message.Content) || reply.Channel.ID != id || reply.Login.User.ID != "alice" || reply.User.ID != ident.AgentOf(l.s.self, agent) || reply.XData.Origin != l.s.loginID(app.App.ID, "alice") {
		t.Fatalf("the reply: %+v %+v %+v %+v %+v", reply, reply.Message, reply.Channel, reply.User, reply.XData)
	}
	if strings.HasPrefix(reply.Message.ID, "live:") {
		t.Errorf("the reply's id is not its block's: %s", reply.Message.ID)
	}
	var m satori.Message
	if code, e := l.satoriCall(app, "alice", "message.get", map[string]string{"channel_id": id, "message_id": reply.Message.ID}, &m); code != 200 || m.Content != reply.Message.Content {
		t.Errorf("message.get: %d %+v %+v", code, e, m)
	}
	// message.create's id finds the message it became.
	if code, e := l.satoriCall(app, "alice", "message.get", map[string]string{"channel_id": id, "message_id": sent[0].ID}, &m); code != 200 || m.User == nil || m.User.ID != "alice" || m.Channel == nil {
		t.Errorf("message.get by its input: %d %+v %+v", code, e, m)
	}
	// channel.update renames it: not the app's to do (kumo, 2026-12-04: every app limited).
	if code, e := l.satoriCall(app, "alice", "channel.update", map[string]any{"channel_id": id, "data": map[string]string{"name": "renamed"}}, nil); code != 403 {
		t.Fatalf("channel.update by the app: %d %+v", code, e)
	}
	if code := l.patch("socket", id, api.SessionPatch{Name: new("renamed")}); code != 200 {
		t.Fatalf("channel.update: %d", code)
	}
	var chn satori.Channel
	if l.satoriCall(app, "alice", "channel.get", map[string]string{"channel_id": id}, &chn); chn.Name != "renamed" {
		t.Errorf("channel.get after channel.update: %+v", chn)
	}
	var page satori.BidiList[satori.Message]
	l.satoriCall(app, "alice", "message.list", map[string]string{"channel_id": id}, &page)
	if n := len(page.Data); n < 2 || page.Data[n-1].ID != reply.Message.ID || page.Data[n-2].User == nil || page.Data[n-2].User.ID != "alice" || page.Data[n-2].User.Name != "bridge" {
		t.Errorf("message.list: %+v", page.Data)
	}

	// An ask: its buttons; the one pressed answers it, and the turn goes on. A tool approval is
	// not the app's to answer: one not a guest does.
	l.satoriCall(app, "alice", "message.create", map[string]string{"channel_id": id, "content": "please ASK"}, nil)
	ask := w.event(func(ev satori.Event) bool {
		return ev.XData != nil && ev.XData.Kind == "ask" && ev.Type == "message-created"
	})
	if !strings.Contains(ask.Message.Content, `#allow"`) {
		t.Fatalf("the ask: %+v", ask.Message)
	}
	if code, e := l.satoriCall(app, "alice", "internal/button", map[string]string{"id": ask.Message.ID + "#allow"}, nil); code != 403 {
		t.Fatalf("a tool approval pressed by the app: %d %+v", code, e)
	}
	l.wantSat(200, "web", "internal/button", map[string]any{"id": ask.Message.ID + "#allow"}, nil)
	asked := regexp.MustCompile(`^ok: #\d+: please ASK$`)
	var gotBtn, gotUpd, gotReply bool
	for !(gotBtn && gotUpd && gotReply) {
		w.event(func(ev satori.Event) bool {
			if ev.Type == "interaction/button" && ev.Button != nil && ev.Button.ID == ask.Message.ID+"#allow" {
				gotBtn = true
				return true
			}
			if ev.Type == "message-updated" && ev.Message != nil && ev.Message.ID == ask.Message.ID {
				gotUpd = true
				return true
			}
			if ev.XData != nil && ev.XData.Kind == "reply" && ev.Message != nil && asked.MatchString(ev.Message.Content) {
				gotReply = true
				return true
			}
			return false
		})
	}

	// Two questions, one of many choices: the presses add up, submit answers.
	l.satoriCall(app, "alice", "message.create", map[string]string{"channel_id": id, "content": "QUESTION"}, nil)
	q := w.event(func(ev satori.Event) bool {
		return ev.XData != nil && ev.XData.Kind == "ask" && ev.Type == "message-created"
	})
	for _, b := range []string{"#0.1", "#1.0", "#1.2", "#submit"} {
		if code, e := l.satoriCall(app, "alice", "internal/button", map[string]string{"id": q.Message.ID + b}, nil); code != 200 {
			t.Fatalf("press %s: %d %+v\n%s", b, code, e, q.Message.Content)
		}
	}
	got := w.event(func(ev satori.Event) bool { return ev.XData != nil && ev.XData.Kind == "reply" })
	if !strings.Contains(got.Message.Content, "answers") || !strings.Contains(got.Message.Content, "Blue") {
		t.Errorf("answered: %q\n%s", got.Message.Content, q.Message.Content)
	}

	// A file: uploaded for the session, sent with a message, fetched through the proxy.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.WriteField("channel_id", id)
	fw, _ := mw.CreateFormFile("doc", "note.txt")
	fw.Write([]byte("the note"))
	mw.Close()
	req, _ := http.NewRequest("POST", l.base+"/v1/upload.create", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+app.Token)
	req.Header.Set(satori.HeaderPlatform, app.App.ID)
	req.Header.Set(satori.HeaderUser, "alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var up map[string]string
	json.NewDecoder(resp.Body).Decode(&up)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(up["doc"], "internal:"+app.App.ID+"/alice/files/"+id+"/") {
		t.Fatalf("upload.create: %d %v", resp.StatusCode, up)
	}
	req, _ = http.NewRequest("GET", l.base+"/v1/proxy/"+up["doc"], nil)
	req.Header.Set("Authorization", "Bearer "+app.Token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(b) != "the note" {
		t.Errorf("proxy: %d %q", resp.StatusCode, b)
	}
	if code, e := l.satoriCall(app, "alice", "message.create", map[string]string{"channel_id": id, "content": `read <file src="` + up["doc"] + `"/>`}, nil); code != 200 {
		t.Fatalf("with the file: %d %+v", code, e)
	}
	got = w.event(func(ev satori.Event) bool { return ev.XData != nil && ev.XData.Kind == "reply" })
	if !strings.Contains(got.Message.Content, "note.txt") {
		t.Errorf("the reply to the file: %q", got.Message.Content)
	}

	// Removed: its stream closes.
	l.want(200, "socket", "DELETE", "/v1/internal/apps/bridge", nil, nil)
	for {
		if _, err := w.read(nil); err != nil {
			break
		}
	}
}

// Switching chats updates the subscription without another snapshot of the sidebar.
// Each newly requested key is also a barrier: earlier keys would have arrived first.
func TestWatchKeep(t *testing.T) {
	t.Parallel()
	l := start(t)
	open := func() *satoriWS {
		w := l.satoriDial(nil)
		w.send(satori.OpIdentify, satori.Identify{Watch: []string{"list", "session:a"}})
		if op, err := w.read(nil); err != nil || op != satori.OpReady {
			t.Fatalf("READY: %d %v", op, err)
		}
		return w
	}
	w := open()
	next := func(key string) {
		t.Helper()
		var frame satori.State
		op, err := w.read(&frame)
		if err != nil || op != satori.OpState || frame.Type != "state" {
			t.Fatalf("want state %s, got op %d, %v", key, op, err)
		}
		var st api.StateEvent
		if err := json.Unmarshal(frame.Data, &st); err != nil || st.Key != key || st.Ignored != "" {
			t.Fatalf("want %s, got %s (ignored %q), %v", key, st.Key, st.Ignored, err)
		}
	}
	watch := func(keys ...string) { w.send(satori.OpWatch, satori.Watch{Keys: keys}) }
	next("list")
	next("session:a")
	watch("list", "session:b")
	next("session:b")
	l.s.hub.Set("session:a", api.SessionState{Session: api.Session{ID: "a"}})
	l.s.hub.Set("list", []api.Session{{ID: "changed"}})
	next("list")
	watch("list", "session:a")
	next("session:a")
	// Repeating the same keys sends nothing. After clearing them even
	// the old keys are new again.
	watch("list", "session:a")
	watch("list", "session:c")
	next("session:c")
	watch()
	watch("list", "session:d")
	next("list")
	next("session:d")
	w.c.CloseNow()
	w = open()
	next("list")
	next("session:a")
}

// watchStates opens Satori's stream at base as header says (none: the host's own page), asks for
// keys in IDENTIFY and gives every STATE (op 7) as it comes; the channel closes with the stream.
func watchStates(t *testing.T, base string, header http.Header, keys ...string) <-chan satori.State {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dctx, dcancel := context.WithTimeout(ctx, 5*time.Second)
	defer dcancel()
	c, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(base, "http")+"/v1/events", &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	b, _ := json.Marshal(map[string]any{"op": satori.OpIdentify, "body": satori.Identify{Watch: keys}})
	if err := c.Write(dctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	out := make(chan satori.State, 1000)
	go func() {
		defer close(out)
		for {
			_, b, err := c.Read(ctx)
			if err != nil {
				return
			}
			var sig satori.Signal
			if json.Unmarshal(b, &sig) != nil || sig.Op != satori.OpState {
				continue
			}
			var st satori.State
			json.Unmarshal(sig.Body, &st)
			out <- st
		}
	}()
	return out
}

// firstState is the first "state" on ch, as its JSON.
func firstState(t *testing.T, ch <-chan satori.State) string {
	t.Helper()
	for deadline := time.After(5 * time.Second); ; {
		select {
		case st, ok := <-ch:
			if !ok {
				t.Fatal("the stream closed before a state")
			}
			if st.Type == "state" {
				return string(st.Data)
			}
		case <-deadline:
			t.Fatal("no state on the stream")
		}
	}
}
