package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// memberIDs are channel ch's agents' sessions.
func (l *live) memberIDs(ch string) []string {
	l.t.Helper()
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	var out []string
	for _, m := range ms.Members {
		if m.Session != "" {
			out = append(out, m.Session)
		}
	}
	return out
}

// What channel.create makes of an agent (kumo, 2026-12-05: no session is a channel): a channel
// that is no session's, the agent started for it as its first member and woken by what its maker
// says, its first words given to it as a channel's turn. One an agent starts from inside its
// session (kumo, 2026-12-04: a channel of its own, not put into the one it works for) has that
// agent in it too, its launcher kept. An agent that cannot be started: no channel.
func TestCreateWithAgentIsAChannel(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.make(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	ids := l.memberIDs(ch)
	if len(ids) != 1 || ids[0] == ch {
		t.Fatalf("the channel's agents: %v (the channel %s)", ids, ch)
	}
	agent := ids[0]
	l.waitSaid("web", ch, "ok: #", "first")
	if _, own := l.s.ch.Own(ch); !own {
		t.Errorf("not a channel of its own")
	}
	for _, ss := range l.sessions("web") {
		switch ss.ID {
		case ch:
			if !ss.Bare || ss.Agent != "" {
				t.Errorf("the channel as listed: %+v", ss)
			}
		case agent:
			if ss.Spawned == nil || ss.Spawned.Channel != ch {
				t.Errorf("its agent as listed: %+v %+v", ss, ss.Spawned)
			}
		}
	}
	// Given as a channel's turn: the channel's context with it.
	rows, err := l.s.st.Injections(agent, 0)
	if err != nil || !slices.ContainsFunc(rows, func(in store.Injection) bool {
		return in.Channel == ch && in.Seq == 1 && strings.Contains(in.Record, "prompts:channel.context.open")
	}) {
		t.Errorf("what it was given first: %v %+v", err, rows)
	}
	// Its maker's words wake it, unnamed.
	l.send("web", ch, api.Send{Text: "again"})
	l.waitSaid("web", ch, "ok: #", "again")

	child := l.make(200, "agent-in:"+agent, api.NewSession{Agent: api.AgentClaude, Cwd: l.work})
	kids := l.memberIDs(child)
	if len(kids) != 2 || kids[1] != agent || kids[0] == child || kids[0] == agent {
		t.Fatalf("the started one's channel: %v, want a new agent and %s", kids, agent)
	}
	if ids := l.memberIDs(ch); !slices.Equal(ids, []string{agent}) {
		t.Errorf("the starter's channel: %v, want %s alone", ids, agent)
	}
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+child+"/members", nil, &ms)
	if i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session == agent }); i < 0 || len(ms.Members[i].On) != 0 || ms.Members[i].Nick == "" {
		t.Errorf("the one that started it as a member: %+v", ms.Members)
	}
	for _, ss := range l.sessions("web") {
		if ss.ID == kids[0] && ss.Launcher != agent {
			t.Errorf("the started one's launcher: %q, want %s", ss.Launcher, agent)
		}
	}
	// Not started: no channel left behind.
	before := len(l.s.ch.Owns())
	l.make(400, "web", api.NewSession{Agent: "nope", Cwd: l.work})
	if n := len(l.s.ch.Owns()); n != before {
		t.Errorf("%d channels after an agent that was not started, %d before", n, before)
	}
}

// One an agent starts with words and a name (channel.create data.name): called by the name
// (kumo, 2026-11-16: not claude2), the words said to it in the new channel by the agent that
// started it, its answer said there.
func TestStartedIsSpokenToInItsChannel(t *testing.T) {
	t.Parallel()
	l := start(t)
	parent := l.make(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitSaid("web", parent, "ok: #", "first")
	starter := l.memberIDs(parent)[0]
	// As Satori's channel.create gives it (data.name as Name).
	c := caller{Identity: localIdentity, socket: true, agent: true, session: starter}
	id, err := l.s.createAs(context.Background(), c, api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "say hi", Name: "子会话 helper"})
	if err != nil {
		t.Fatal(err)
	}
	ids := l.memberIDs(id)
	if len(ids) != 2 || ids[1] != starter {
		t.Fatalf("its agents: %v", ids)
	}
	if nick := l.s.ch.Nick(ids[0]); nick != "子会话helper" {
		t.Errorf("its nick: %q", nick)
	}
	l.waitSaid("web", id, "@子会话helper say hi")
	l.waitSaid("web", id, "ok: #", "say hi")
	for _, w := range l.said("web", parent) {
		if strings.Contains(w, "say hi") {
			t.Errorf("said in the starter's channel too: %q", w)
		}
	}
}

// An agent's ask is told in every channel it is in; in one with an app (or a guest) among its
// people, only where it was called (docs/channels.md "提问"). An app there hears it and its error,
// and does not answer it (a tool approval: one not a guest answers it); it closes everywhere.
func TestAskInEveryChannel(t *testing.T) {
	t.Parallel()
	l := start(t)
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": l.work}}, &made)
	room := made.ID
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	agent, nick := ms.Members[len(ms.Members)-1].Session, ms.Members[len(ms.Members)-1].Nick
	// An app, one of the channel's people: it hears the channels it is in (kumo, 2026-12-02).
	bot := l.newApp("bot")
	l.want(200, "web", "PUT", "/v1/internal/channels/"+room+"/people", api.People{People: []string{"ir_web/*", "local/*", bot.App.ID + "/*"}}, nil)
	var me satori.Meta
	l.sat(bot.Token, "meta", nil, &me) // its login
	w := l.satoriDial(nil)
	w.send(satori.OpIdentify, satori.Identify{Token: bot.Token})
	var ready satori.Ready
	if op, err := w.read(&ready); op != satori.OpReady || err != nil {
		t.Fatalf("READY: %d %v", op, err)
	}

	if code, _ := l.send("web", room, api.Send{Text: "@" + nick + " please ASK"}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	ask := w.event(func(ev satori.Event) bool {
		return ev.Type == "message-created" && ev.XData != nil && ev.XData.Kind == "ask" && ev.Channel != nil && ev.Channel.ID == room
	})
	card := ask.Message.ID
	if !strings.HasPrefix(card, "ask:"+agent+":") {
		t.Fatalf("the ask in the room: %+v", ask.Message)
	}
	// Noted in both channels, under the same card.
	if _, ok := l.s.ch.ByRef(room, card); !ok {
		t.Errorf("the ask is not noted in the room")
	}
	if _, ok := l.s.ch.ByRef(agent, card); !ok {
		t.Errorf("the ask is not noted in the agent's own channel")
	}
	var m satori.Message
	l.wantSat(200, bot.Token, "message.get", map[string]any{"channel_id": room, "message_id": card}, &m)
	if !strings.Contains(m.Content, "#allow") {
		t.Errorf("message.get of the ask in the room: %+v", m)
	}

	// Its errors are told where its asks are: in the room too.
	l.s.sat.Notice(session.Notice{Session: agent, Kind: session.NoticeError, Text: "API Error: 402 Insufficient Balance"})
	w.event(func(ev satori.Event) bool {
		return ev.Type == "message-created" && ev.XData != nil && ev.XData.Kind == "error" && ev.Channel != nil && ev.Channel.ID == room
	})

	// The app answers no tool approval; one not a guest does, and the app hears it closed.
	if code := l.sat(bot.Token, "internal/button", map[string]any{"id": card + "#allow"}, nil); code == 200 {
		t.Fatalf("a tool approval answered by an app")
	}
	l.wantSat(200, "web", "internal/button", map[string]any{"id": card + "#allow"}, nil)
	w.event(func(ev satori.Event) bool {
		return ev.Type == "message-updated" && ev.Message != nil && ev.Message.ID == card && ev.Channel != nil && ev.Channel.ID == room
	})
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var st api.SessionState
		if l.want(200, "web", "GET", "/v1/internal/sessions/"+agent, nil, &st); len(st.Asks) == 0 && st.Status == api.StatusIdle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still asking: %+v", st.Asks)
		}
	}
}

// A turn ended in an error is said short: the usual ones by name, else its first line.
func TestErrorWords(t *testing.T) {
	for in, want := range map[string]string{
		"API Error: 402 Insufficient Balance (request_id: x)": "余额不足",
		"401 Unauthorized":                  "认证失败",
		"Error: rate limit exceeded, retry": "请求太频繁",
		"the process crashed\nstack trace":  "the process crashed",
		"":                                  "",
	} {
		if got := errorWords(in); got != want {
			t.Errorf("errorWords(%q) = %q, want %q", in, got, want)
		}
	}
}
