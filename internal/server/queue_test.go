package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// httpRig is a server on the TCP address, no public origin: every request is the host's.
type httpRig struct {
	t    *testing.T
	s    *Server
	base string
	work string
}

func newHTTPRig(t *testing.T) *httpRig {
	s, _, work := setup(t)
	tcp, unix, err := s.Listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Serve(ctx, tcp, unix); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return &httpRig{t: t, s: s, base: "http://" + tcp.Addr().String(), work: work}
}

func (p *httpRig) do(method, path string, body, out any) int {
	p.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, p.base+path, r)
	resp, err := pageClient(p.s).Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil {
		json.Unmarshal(b, out)
	}
	if resp.StatusCode != 200 {
		p.t.Logf("%s %s: %d %s", method, path, resp.StatusCode, b)
	}
	return resp.StatusCode
}

// The queue over HTTP: of the one agent of a channel. A command named to it in the channel
// ("@nick /compact") waits in its queue for the turn's end, no message of the channel: steered
// in by the session's own route. What waits there for a message of another channel is changed
// and taken back as that message (message.update, message.delete); a session's id is no channel.
func TestQueueRoutes(t *testing.T) {
	t.Parallel()
	p := newHTTPRig(t)
	ch, _ := createAt(p.t, pageClient(p.s), p.base, api.NewSession{Agent: api.AgentClaude, Cwd: p.work, Text: "one HOLD"})
	id := agentAt(p.t, pageClient(p.s), p.base, ch)
	queue := func() []api.Queued {
		var s api.SessionState
		p.do("GET", "/v1/internal/sessions/"+id, nil, &s)
		return s.Queue
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var s api.SessionState
		p.do("GET", "/v1/internal/sessions/"+id, nil, &s)
		if s.Status == api.StatusRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no turn")
		}
	}
	var ms api.ChannelMembers
	p.do("GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	nick := ""
	for _, m := range ms.Members {
		if m.Session == id {
			nick = m.Nick
		}
	}
	code, cmd := sendAt(p.t, pageClient(p.s), p.base, ch, api.Send{Text: "@" + nick + " /compact two"})
	if code != 200 || !cmd.Queued || cmd.Input == "" || cmd.Seq != 0 || cmd.Said {
		t.Fatalf("the command: %d %+v", code, cmd)
	}
	// Another channel it is in: what is said there joins the turn at work for the first (kumo,
	// 2026-12-07); only the command waits. LATER: the fake agent keeps it for after its turn, so
	// HOLD's turn goes on (one taken into it would end it 50ms on) while the queue is looked at.
	other, _ := createAt(p.t, pageClient(p.s), p.base, api.NewSession{Cwd: p.work})
	if code := p.do("POST", "/v1/internal/channels/"+other+"/members", api.NewMember{Session: id}, nil); code != 200 {
		t.Fatalf("joined: %d", code)
	}
	code, later := sendAt(p.t, pageClient(p.s), p.base, other, api.Send{Text: "@" + nick + " later LATER"})
	if code != 200 || later.Queued || later.Seq == 0 {
		t.Fatalf("queued: %d %+v", code, later)
	}
	// Each says what it carries, for a page to draw it as waiting: the channel it was said in, and
	// the number of its message there (none for the command).
	if q := queue(); len(q) != 1 || q[0].ID != cmd.Input || q[0].Channel != ch || q[0].Seq != 0 {
		t.Errorf("what the queue carries: %+v", q)
	}
	seq := strconv.FormatInt(later.Seq, 10)
	// A session's queue is no channel: neither the command nor the message is changed there.
	var e struct {
		Code string `json:"code"`
	}
	for _, body := range []map[string]any{
		{"channel_id": id, "message_id": cmd.Input, "content": "/compact two!"},
		{"channel_id": id, "message_id": seq, "content": "x"},
	} {
		if code := satAt(p.t, pageClient(p.s), p.base, "message.update", body, &e); code != 422 || e.Code != "no_such_channel" {
			t.Errorf("edit at the session %v: %d %+v", body, code, e)
		}
	}
	if code := satAt(p.t, pageClient(p.s), p.base, "message.delete", map[string]any{"channel_id": id, "message_id": cmd.Input}, &e); code != 422 || e.Code != "no_such_channel" {
		t.Errorf("delete at the session: %d %+v", code, e)
	}
	// A command waiting is taken back by the id message.create gave it, in the channel it was
	// said in alone; once out of the queue, it is no message.
	code, cmd2 := sendAt(p.t, pageClient(p.s), p.base, ch, api.Send{Text: "@" + nick + " /compact three"})
	if code != 200 || !cmd2.Queued || len(queue()) != 2 {
		t.Fatalf("the second command: %d %+v %+v", code, cmd2, queue())
	}
	if code := satAt(p.t, pageClient(p.s), p.base, "message.delete", map[string]any{"channel_id": other, "message_id": cmd2.Input}, &e); code != 422 || e.Code != "no_such_message" {
		t.Errorf("the command taken back in another channel: %d %+v", code, e)
	}
	if code := satAt(p.t, pageClient(p.s), p.base, "message.delete", map[string]any{"channel_id": ch, "message_id": cmd2.Input}, nil); code != 200 {
		t.Errorf("the command taken back: %d", code)
	}
	if q := queue(); len(q) != 1 || q[0].ID != cmd.Input {
		t.Errorf("after the command was taken back: %+v", q)
	}
	if code := satAt(p.t, pageClient(p.s), p.base, "message.delete", map[string]any{"channel_id": ch, "message_id": cmd2.Input}, &e); code != 422 || e.Code != "no_such_message" {
		t.Errorf("taken back twice: %d %+v", code, e)
	}
	if code := p.do("POST", "/v1/internal/sessions/"+id+"/queue/"+cmd.Input+"/steer", nil, nil); code != 200 {
		t.Errorf("steer: %d", code)
	}
	if code := p.do("PUT", "/v1/internal/sessions/"+id+"/mode", api.SetMode{Mode: "nope"}, nil); code != 400 {
		t.Errorf("bad mode: %d", code)
	}
	if code := p.do("POST", "/v1/internal/sessions/"+id+"/continue", nil, nil); code != 200 {
		t.Errorf("continue: %d", code)
	}
	var rules []api.AllowRule
	if code := p.do("GET", "/v1/internal/sessions/"+id+"/rules", nil, &rules); code != 200 || rules == nil {
		t.Errorf("rules: %d %v", code, rules)
	}

}

// An ask is answered by its card (internal/button): a card of no session, not an ask's, or an ask
// no longer open is not there.
func TestAnswerCard(t *testing.T) {
	t.Parallel()
	l := start(t)
	// The session of a channel's agent: an ask's card names the session, not the channel.
	a := l.agentOf(l.create(200, "socket", api.NewSession{Agent: api.AgentCodex, Cwd: l.work, Text: "hi"}))
	for _, card := range []string{"ask:other:1", "pick:1", "ask:" + a + ":none"} {
		if code := l.answer("socket", api.CardAnswer{Card: card, Option: "allow"}); code != 422 {
			t.Errorf("%s: %d", card, code)
		}
	}
}
