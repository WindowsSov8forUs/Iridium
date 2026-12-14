package server

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
)

func ptr[T any](v T) *T { return &v }

// An agent's ir lists the secrets' names, never a value, in a turn of one who may (the host, a
// login not a guest: docs/api.md "凭据"), as it does in the host's; in a guest's turn, none.
func TestAgentListsSecretNames(t *testing.T) {
	t.Parallel()
	l := start(t)
	const val = "listed-fixture-value"
	l.want(200, "web", "PUT", "/v1/internal/secrets/LISTED", api.SetSecret{Value: val}, nil)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session != "" })
	if i < 0 {
		t.Fatalf("members: %+v", ms.Members)
	}
	ag, nick := ms.Members[i].Session, ms.Members[i].Shown
	kumo, guest := l.addPanel("kumo"), l.addGuest("visitor")
	l.nameLogin(ch, guest)
	// login's turn (HOLD: it goes on till the next word), the agent's ir listing in it, the turn ended.
	listIn := func(login string) (int, string) {
		t.Helper()
		say := func(text string) {
			if code := l.satAs(login, "message.create", map[string]any{"channel_id": ch, "content": "@" + nick + " " + text}, nil); code != 200 {
				t.Fatalf("%s says %s: %d", login, text, code)
			}
		}
		say("HOLD")
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if o, ok := l.s.actsAs(ag); ok && o.ID() == l.s.personID(login) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s's turn not seen", login)
			}
		}
		var raw string
		code := l.do("agent-in:"+ag, "GET", "/v1/internal/secrets", nil, &raw)
		say("done")
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			l.s.turns.mu.Lock()
			on := l.s.turns.turn[ag] != nil
			l.s.turns.mu.Unlock()
			if !on {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s's turn never ended", login)
			}
		}
		return code, raw
	}
	if code, raw := listIn(kumo); code != 200 || !strings.Contains(raw, "LISTED") || strings.Contains(raw, val) {
		t.Fatalf("in a non-guest's turn: %d %s", code, raw)
	}
	if code, _ := listIn(guest); code != 403 {
		t.Fatalf("in a guest's turn: %d", code)
	}
}

// The credentials: stored from the page, a person's ir, an agent's ir through a panel; used by ir
// run alone, as their scopes and confirmations say; masked in what carries transcripts.
func TestSecrets(t *testing.T) {
	t.Parallel()
	l := start(t)
	const val = "ghp_s3cretvalue42"

	// The page (本机 here) stores one; listing never gives the value.
	var info api.SecretInfo
	l.want(200, "web", "PUT", "/v1/internal/secrets/GITHUB_TOKEN", api.SetSecret{Value: val, Note: ptr("push to kumo/foo")}, &info)
	if info.Name != "GITHUB_TOKEN" || info.Scope != api.ScopeAll || info.Note != "push to kumo/foo" {
		t.Fatalf("stored: %+v", info)
	}
	l.want(400, "web", "PUT", "/v1/internal/secrets/lower", api.SetSecret{Value: "x"}, nil)
	l.want(400, "web", "PUT", "/v1/internal/secrets/NEW_ONE", api.SetSecret{}, nil) // no value
	var raw string
	raw = l.wantRaw(200, "agent", "GET", "/v1/internal/secrets", nil)
	if strings.Contains(raw, val) || !strings.Contains(raw, "GITHUB_TOKEN") {
		t.Fatalf("list: %s", raw)
	}

	// Credentials are the host's and this node's logins not guests' to list and set, the host's to
	// delete (decision 14; TestAccessTableFolders): an app does none of it.
	var tok api.Token
	tok = l.newApp("bot")
	bot := tok.Token
	l.want(403, bot, "PUT", "/v1/internal/secrets/BOT_KEY", api.SetSecret{Value: "abcdefgh"}, nil)
	l.want(403, bot, "GET", "/v1/internal/secrets", nil, nil)
	l.want(403, bot, "DELETE", "/v1/internal/secrets/GITHUB_TOKEN", nil, nil)
	l.want(200, "web", "PUT", "/v1/internal/secrets/BOT_KEY", api.SetSecret{Value: "abcdefgh"}, nil)
	l.want(200, "web", "DELETE", "/v1/internal/secrets/BOT_KEY", nil, nil)

	// An agent's ir: a confirmation, whose panel types the value; the agent learns only the outcome.
	var p api.Pending
	l.want(202, "agent", "PUT", "/v1/internal/secrets/NAS_PASSWORD", api.SetSecret{Note: ptr("mount the NAS"), Value: "ignored"}, &p)
	if p.Need.Kind != api.NeedSecretSet || p.Need.Name != "NAS_PASSWORD" || p.Need.Note != "mount the NAS" || p.Need.Session != "caller-session" || p.Need.Replace {
		t.Fatalf("pending: %+v", p.Need)
	}
	l.want(422, "web", "POST", "/v1/internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: true}, nil) // no value typed
	var rep string
	rep = l.wantRaw(200, "web", "POST", "/v1/internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: true, Value: "nas-pass-123"})
	if strings.Contains(rep, "nas-pass-123") || !strings.Contains(rep, `"allowed"`) {
		t.Fatalf("answer: %s", rep)
	}
	rep = l.wantRaw(200, "agent", "GET", "/v1/internal/needs/"+p.Need.ID, nil)
	if strings.Contains(rep, "nas-pass-123") || !strings.Contains(rep, `"allowed"`) {
		t.Fatalf("state: %s", rep)
	}

	// Values over the socket only.
	use := api.UseSecrets{Names: []string{"GITHUB_TOKEN", "NAS_PASSWORD"}, Command: "git push {{GITHUB_TOKEN}}"}
	l.want(403, "web", "POST", "/v1/internal/secrets/use", use, nil)
	var vals api.SecretValues
	l.want(200, "socket", "POST", "/v1/internal/secrets/use", use, &vals)
	if vals.Values["GITHUB_TOKEN"] != val || vals.Values["NAS_PASSWORD"] != "nas-pass-123" {
		t.Fatalf("values: %+v", vals)
	}
	// An agent in a session 本机 opened: at once.
	l.want(200, "agent", "POST", "/v1/internal/secrets/use", use, &vals)
	var list api.Secrets
	l.want(200, "web", "GET", "/v1/internal/secrets", nil, &list)
	if len(list.Uses) != 4 || list.Uses[0].Command != "git push {{GITHUB_TOKEN}}" || list.Secrets[0].Uses != 2 || list.Secrets[0].LastUse == nil {
		t.Fatalf("uses: %+v", list)
	}

	// A turn an app started, in a channel that names it: as a guest's turn (kumo, 2026-12-04:
	// every app limited): each use asks, "this session" does not hold.
	its := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", its, "ok: first")
	agent := l.agentOf(its)
	l.nameIn(its, tok.App.ID)
	every := onFrom("*")
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+its+"/members/"+ident.AgentOf(l.s.self, agent), api.MemberPatch{On: &every}, nil)
	if code, _ := l.send(bot, its, api.Send{Text: "token " + val + " here"}); code != 200 {
		t.Fatalf("the app speaks: %d", code)
	}
	l.waitReply("web", its, "ok: token [secret:GITHUB_TOKEN] here") // masked already
	in := "agent-in:" + agent
	one := api.UseSecrets{Names: []string{"GITHUB_TOKEN"}, Command: "gh auth"}
	l.want(202, in, "POST", "/v1/internal/secrets/use", one, &p)
	if p.Need.Kind != api.NeedSecretUse || p.Need.Session != agent || p.Need.Command != "gh auth" || len(p.Need.Secrets) != 1 || !p.Need.Always {
		t.Fatalf("use pending: %+v", p.Need)
	}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: true}, nil)
	once := one
	once.Confirm = p.Need.ID
	l.want(200, in, "POST", "/v1/internal/secrets/use", once, &vals)
	l.want(202, in, "POST", "/v1/internal/secrets/use", once, &p) // spent
	if !p.Need.Always {
		t.Fatalf("a turn of an app, not every time: %+v", p.Need)
	}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: true, ForSession: true}, nil)
	l.want(202, in, "POST", "/v1/internal/secrets/use", one, nil)

	// Every time: any session asks, and "this session" does not hold.
	l.want(200, "web", "PUT", "/v1/internal/secrets/GITHUB_TOKEN", api.SetSecret{Always: ptr(true)}, nil)
	l.want(202, "agent", "POST", "/v1/internal/secrets/use", one, &p)
	if !p.Need.Always {
		t.Fatalf("always: %+v", p.Need)
	}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: true, ForSession: true}, nil)
	l.want(202, "agent", "POST", "/v1/internal/secrets/use", one, nil)
	l.want(200, "socket", "POST", "/v1/internal/secrets/use", one, nil) // a person at the machine: at once

	// No "owner" scope any more.
	l.want(400, "web", "PUT", "/v1/internal/secrets/NAS_PASSWORD", api.SetSecret{Scope: "owner"}, nil)
	// Some workspaces: the session is in none.
	l.want(200, "web", "PUT", "/v1/internal/secrets/NAS_PASSWORD", api.SetSecret{Scope: api.ScopeWorkspaces, Workspaces: []int64{99}}, nil)
	l.want(403, in, "POST", "/v1/internal/secrets/use", api.UseSecrets{Names: []string{"NAS_PASSWORD"}}, nil)
	l.want(422, "agent", "POST", "/v1/internal/secrets/use", api.UseSecrets{Names: []string{"NOPE"}}, nil)
	// Storing one is not saying who may use it.
	l.want(403, bot, "PUT", "/v1/internal/secrets/NAS_PASSWORD", api.SetSecret{Scope: api.ScopeAll}, nil)

	// What carries the transcript masks the value: the page of messages (the channel's as Satori's
	// messages, its agent's as blocks), the state, the list, the stream. The agent's record is read
	// on a timer of its own, after the channel has its words: each waited for until it has them
	// masked, never with the value.
	masked := func(what string, get func() string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			raw := get()
			if strings.Contains(raw, val) {
				t.Fatalf("%s not masked: %.400s", what, raw)
			}
			if strings.Contains(raw, "[secret:GITHUB_TOKEN]") {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s without the masked words: %.400s", what, raw)
			}
		}
	}
	for _, call := range []struct {
		method string
		body   map[string]any
	}{
		{"message.list", map[string]any{"channel_id": its}},
		{"internal/block.list", map[string]any{"channel_id": agent, "_data": map[string]any{"blocks": true}}},
		{"channel.list", map[string]any{"_data": map[string]any{"all": true}}},
	} {
		masked(call.method, func() string { l.wantSat(200, "web", call.method, call.body, &raw); return raw })
	}
	for _, id := range []string{its, agent} {
		masked("the state of "+id, func() string { return l.wantRaw(200, "web", "GET", "/v1/internal/sessions/"+id, nil) })
	}
	// GET /v1/internal/sessions/{agent} reads h.said directly under h.mu, which readRecord updates
	// just before h.publish() writes the new state into the hub (under -tags oneconn, Overlay waits
	// on the single DB connection). Check every state frame for leaks and wait until the updated
	// masked state arrives on the stream.
	func() {
		stream := watchStates(t, l.base, nil, "session:"+agent)
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case st, ok := <-stream:
				if !ok {
					t.Fatal("the stream closed before the masked state")
				}
				if st.Type != "state" {
					continue
				}
				ev := string(st.Data)
				if strings.Contains(ev, val) {
					t.Fatalf("stream not masked: %.400s", ev)
				}
				if strings.Contains(ev, "[secret:GITHUB_TOKEN]") {
					return
				}
			case <-deadline.C:
				t.Fatal("stream without the masked words")
			}
		}
	}()

	// Deleting is a person's at the host, never an agent's; then it is masked no more.
	l.want(403, "agent", "DELETE", "/v1/internal/secrets/GITHUB_TOKEN", nil, nil)
	l.want(200, "socket", "DELETE", "/v1/internal/secrets/GITHUB_TOKEN", nil, nil)
	l.want(422, "socket", "DELETE", "/v1/internal/secrets/GITHUB_TOKEN", nil, nil)
	l.wantSat(200, "web", "internal/block.list", map[string]any{"channel_id": agent, "_data": map[string]any{"blocks": true}}, &raw)
	if !strings.Contains(raw, val) {
		t.Fatalf("still masked after delete: %.300s", raw)
	}
}

// wantRaw is want, giving the reply's body as is.
func (l *live) wantRaw(code int, as, method, path string, body any) string {
	l.t.Helper()
	var raw string
	if got := l.do(as, method, path, body, &raw); got != code {
		l.t.Fatalf("%s %s as %.8s: %d, want %d: %s", method, path, as, got, code, raw)
	}
	return raw
}
