package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// irSatori is ir api: a Satori method on the socket, as the host's ir ("socket") or an agent's in
// a session ("agent-in:<id>"), speaking as login (platform/user; "" for no headers).
func (l *live) irSatori(as, login, method string, body, out any) (int, string) {
	l.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", "http://ir/v1/"+method, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if p, u, ok := strings.Cut(login, "/"); ok {
		req.Header.Set(satori.HeaderPlatform, p)
		req.Header.Set(satori.HeaderUser, u)
	}
	if id, ok := strings.CutPrefix(as, "agent-in:"); ok {
		req.Header.Set(HeaderAgent, "1")
		req.Header.Set(HeaderSession, id)
	}
	resp, err := l.sock.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil {
		json.Unmarshal(raw, out)
	}
	return resp.StatusCode, string(raw)
}

// ir speaks Satori on the socket (ir api): the host's ir as the person it is logged in as, an
// agent's as the login its session's turn is for; channels carry Iridium's own in _data; channel.update
// archives and brings back; an agent's name never covers one a person gave.
func TestSatoriOnSocket(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, cfg config.Config, work string) {
		empty := t.TempDir()
		s.Discover = discover.New(discover.Options{ClaudeDir: cfg.ClaudeHome, CodexHome: empty, PiSessions: empty, DshHome: empty, Store: s.st, Hub: s.hub, Procs: discover.ProcFS{Root: empty}, Logf: t.Logf})
	})
	made := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "one"})
	l.waitReply("web", made, "ok: one")

	// Who ir is: meta names the one login it speaks as.
	var meta satori.Meta
	if code, raw := l.irSatori("socket", "", "meta", nil, &meta); code != 200 || len(meta.Logins) != 1 ||
		meta.Logins[0].Platform != satori.Platform || meta.Logins[0].User == nil || meta.Logins[0].User.ID != l.s.meID() {
		t.Fatalf("meta: %d %s", code, raw)
	}
	me := satori.Platform + "/" + l.s.meID()
	// Socket and session callers take their speaker directly from Who(r), ignoring Satori headers.
	if code, raw := l.irSatori("socket", "local/local", "channel.list", nil, nil); code != 200 {
		t.Fatalf("socket with mismatched headers: %d %s", code, raw)
	}
	if code, raw := l.irSatori("socket", "", "channel.list", nil, nil); code != 200 {
		t.Fatalf("socket without headers: %d %s", code, raw)
	}
	if code := l.doWith("socket", "GET", "/v1/internal/me", nil, nil, http.Header{satori.HeaderPlatform: {"other"}, satori.HeaderUser: {"other"}}); code != 200 {
		t.Fatalf("socket /v1/internal/me with mismatched headers: %d", code)
	}

	var list satori.List[satori.Channel]
	if code, raw := l.irSatori("socket", me, "channel.list", nil, &list); code != 200 {
		t.Fatalf("channel.list: %d %s", code, raw)
	}
	var ch *satori.Channel
	for i := range list.Data {
		if list.Data[i].ID == made {
			ch = &list.Data[i]
		}
	}
	// The channel, which is no session's: its folder, its last words, and its agent (a session
	// of its own) named in it.
	agent := l.agentOf(made)
	if ch == nil || ch.Data == nil || !ch.Data.Channel || ch.Data.Cwd != l.work || ch.Data.Last == nil ||
		len(ch.Data.Agents) != 1 || ch.Data.Agents[0].Agent != api.AgentClaude || ch.Data.Agents[0].Session != agent {
		t.Fatalf("channel: %+v %+v", ch, ch.Data)
	}

	// message.create from the host's ir: said in the channel, and given to its agent as words
	// (Satori's content decoded), under their number.
	if code, raw := l.irSatori("socket", me, "message.create", map[string]any{"channel_id": made, "content": "two &lt; three"}, nil); code != 200 {
		t.Fatalf("message.create: %d %s", code, raw)
	}
	l.waitReply("web", made, "ok: two &lt; three")
	// Its state's last words follow the channel's a moment later (the list is built apart).
	var ast api.SessionState
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		l.want(200, "web", "GET", "/v1/internal/sessions/"+agent, nil, &ast)
		if ast.Last != nil && regexp.MustCompile(`^ok: #\d+: two < three$`).MatchString(ast.Last.Text) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("what its agent was given: %+v", ast.Last)
		}
	}

	// Archived: out of the list, but for _data.all; and back.
	yes, no := true, false
	l.irSatori("socket", me, "channel.update", map[string]any{"channel_id": made, "_data": map[string]any{"archived": yes}}, nil)
	listed := func(all bool) bool {
		var lst satori.List[satori.Channel]
		l.irSatori("socket", me, "channel.list", map[string]any{"_data": map[string]any{"all": all}}, &lst)
		for _, c := range lst.Data {
			if c.ID == made {
				return true
			}
		}
		return false
	}
	if listed(false) || !listed(true) {
		t.Fatalf("archived: listed %v, all %v", listed(false), listed(true))
	}
	l.irSatori("socket", me, "channel.update", map[string]any{"channel_id": made, "_data": map[string]any{"archived": no}}, nil)
	if !listed(false) {
		t.Fatal("not back")
	}

	// An agent renames a channel a person named (kumo, 2026-12-06), and who named it is kept.
	l.irSatori("socket", me, "channel.update", map[string]any{"channel_id": made, "data": map[string]any{"name": "Mine"}}, nil)
	if code, raw := l.irSatori("agent-in:"+agent, me, "channel.update", map[string]any{"channel_id": made, "data": map[string]any{"name": "Agent's"}}, nil); code != 200 {
		t.Fatalf("agent over a person's name of the channel: %d %s", code, raw)
	}
	var st api.SessionState
	// A channel's name is its row's title.
	l.want(200, "socket", "GET", "/v1/internal/sessions/"+made, nil, &st)
	if c, _ := l.s.ch.Channel(made); st.Title != "Agent's" || c.Name != "Agent's" || c.NamedBy != ident.AgentOf(l.s.self, agent) {
		t.Fatalf("name: %q %q by %q", st.Title, c.Name, c.NamedBy)
	}
	// A session is no channel: its row is named by PATCH internal/sessions/{id}.
	if code, raw := l.irSatori("socket", me, "channel.update", map[string]any{"channel_id": agent, "data": map[string]any{"name": "Mine too"}}, nil); code != 422 {
		t.Fatalf("channel.update of a session: %d %s", code, raw)
	}
	mine := "Mine too"
	l.want(200, "socket", "PATCH", "/v1/internal/sessions/"+agent, api.SessionPatch{Name: &mine}, nil)
	theirs := "Agent's"
	if code := l.do("agent-in:"+agent, "PATCH", "/v1/internal/sessions/"+agent, api.SessionPatch{Name: &theirs}, nil); code != 409 {
		t.Fatalf("agent over a person's name: %d", code)
	}
	l.want(200, "socket", "GET", "/v1/internal/sessions/"+agent, nil, &st)
	if st.Name != "Mine too" {
		t.Fatalf("its session's name: %q", st.Name)
	}
}
