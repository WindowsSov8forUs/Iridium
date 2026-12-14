package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/session"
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
	// A turn that what joins it does not end (HOLD's ends 50ms after "later" joins it, and the
	// commands waiting for it go before they are looked at).
	ch, _ := createAt(p.t, pageClient(p.s), p.base, api.NewSession{Agent: api.AgentClaude, Cwd: atHost(p.work), Text: "one BUSY"})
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
	other, _ := createAt(p.t, pageClient(p.s), p.base, api.NewSession{Cwd: atHost(p.work)})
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

// A message said to an agent at work waits in the agent (Claude's queue); the turn interrupted,
// it begins the next one with no idle between. That turn is the message's: what its agent's ir
// asks then is asked for who said it, where it was said (kumo, 2026-12-09: the turn was taken for
// one the agent began itself, and its ir sh at the Iridium that called it was answered here).
func TestInterruptedQueuedCall(t *testing.T) {
	t.Parallel()
	p := newHTTPRig(t)
	ch, _ := createAt(p.t, pageClient(p.s), p.base, api.NewSession{Agent: api.AgentClaude, Cwd: atHost(p.work), Text: "one BUSY"})
	id := agentAt(p.t, pageClient(p.s), p.base, ch)
	var first string
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if c, ok := p.s.route.WorkChannel(id); ok && c.Turn != "" {
			first = c.Turn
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
	code, later := sendAt(p.t, pageClient(p.s), p.base, ch, api.Send{Text: "@" + nick + " two BUSY LATER"})
	if code != 200 || later.Seq == 0 {
		t.Fatalf("said: %d %+v", code, later)
	}
	if code := p.do("POST", "/v1/internal/sessions/"+id+"/interrupt", nil, nil); code != 200 {
		t.Fatalf("interrupt: %d", code)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		c, ok := p.s.route.WorkChannel(id)
		if ok && c.Turn != first && c.Channel == ch && c.Seq == later.Seq {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the next turn's call: %+v %v (the first turn %s)", c, ok, first)
		}
	}
	p.do("POST", "/v1/internal/sessions/"+id+"/interrupt", nil, nil)
}

// Interrupted with a message waiting in the agent's queue and a command waiting in Iridium's:
// the agent's is told taken again after the turn's end, as the next turn's; Iridium's, never
// given till then, is told taken once, as it is let go.
func TestInterruptedBothQueues(t *testing.T) {
	t.Parallel()
	p := newHTTPRig(t)
	var mu sync.Mutex
	taken := map[string][]string{} // input: the turns it was told taken in
	ended := map[string]bool{}     // turns whose NoticeTurnEnd arrived
	p.s.ss.Watch(func(n session.Notice) {
		switch n.Kind {
		case session.NoticeTaken:
			mu.Lock()
			taken[n.Text] = append(taken[n.Text], n.Turn)
			mu.Unlock()
		case session.NoticeTurnEnd:
			mu.Lock()
			ended[n.Turn] = true
			mu.Unlock()
		}
	})
	ch, _ := createAt(p.t, pageClient(p.s), p.base, api.NewSession{Agent: api.AgentClaude, Cwd: atHost(p.work), Text: "one BUSY"})
	id := agentAt(p.t, pageClient(p.s), p.base, ch)
	var first string
	for deadline := time.Now().Add(10 * time.Second); first == ""; time.Sleep(10 * time.Millisecond) {
		if c, ok := p.s.route.WorkChannel(id); ok {
			first = c.Turn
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
	if code != 200 || !cmd.Queued || cmd.Input == "" {
		t.Fatalf("the command: %d %+v", code, cmd)
	}
	if code, later := sendAt(p.t, pageClient(p.s), p.base, ch, api.Send{Text: "@" + nick + " three LATER"}); code != 200 || later.Seq == 0 {
		t.Fatalf("said: %d %+v", code, later)
	}
	if code := p.do("POST", "/v1/internal/sessions/"+id+"/interrupt", nil, nil); code != 200 {
		t.Fatalf("interrupt: %d", code)
	}
	// The interrupt held back what waited in Iridium's queue: let go, once the next turn is over.
	// Wait for that second turn's own NoticeTurnEnd, not just StatusIdle: right after the first
	// turn ends, later has already been re-taken for the next turn while status is still idle.
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var st api.SessionState
		p.do("GET", "/v1/internal/sessions/"+id, nil, &st)
		mu.Lock()
		nextDone := false
		for _, ts := range taken {
			if len(ts) == 2 && ended[ts[1]] {
				nextDone = true
			}
		}
		mu.Unlock()
		if nextDone && st.Status == api.StatusIdle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the next turn not over: %s %v (ended %v)", st.Status, taken, ended)
		}
	}
	p.do("POST", "/v1/internal/sessions/"+id+"/continue", nil, nil)
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		mu.Lock()
		got := len(taken[cmd.Input])
		mu.Unlock()
		if got > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the command never given")
		}
	}
	time.Sleep(300 * time.Millisecond) // one told twice would be by now
	mu.Lock()
	defer mu.Unlock()
	if ts := taken[cmd.Input]; len(ts) != 1 || ts[0] == first {
		t.Errorf("the command told taken: %v (the first turn %s)", ts, first)
	}
	again := 0
	for in, ts := range taken {
		if in != cmd.Input && len(ts) == 2 && ts[0] == first && ts[1] != first {
			again++
		} else if in != cmd.Input && len(ts) != 1 {
			t.Errorf("%s told taken: %v", in, ts)
		}
	}
	if again != 1 {
		t.Errorf("told taken again as the next turn's: %d inputs, %v", again, taken)
	}
}
