package server

import (
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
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

// An agent's ask is told in every channel it is in; in one with an app (or a guest) among its
// people, only where it was called (docs/channels.md "提问"). An app there hears it and its error,
// and does not answer it (a tool approval: one not a guest answers it); it closes everywhere.
func TestAskInEveryChannel(t *testing.T) {
	t.Parallel()
	l := start(t)
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": atHost(l.work)}}, &made)
	room := made.ID
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	agent, nick := ms.Members[len(ms.Members)-1].Session, ms.Members[len(ms.Members)-1].Nick
	// An app, one of the channel's people: it hears the channels it is in (kumo, 2026-12-02).
	bot := l.newApp("bot")
	l.want(200, "web", "PUT", "/v1/internal/channels/"+room+"/people", api.People{People: []string{l.s.self + "/*", l.s.appMember(bot.App.ID)}}, nil)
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
	// Noted in the room, and under the agent's own id nowhere (docs/route.md).
	if _, ok := l.s.ch.ByRef(room, card); !ok {
		t.Errorf("the ask is not noted in the room")
	}
	if _, ok := l.s.ch.ByRef(agent, card); ok {
		t.Errorf("the ask is noted under the agent's own id")
	}
	var m satori.Message
	l.wantSat(200, bot.Token, "message.get", map[string]any{"channel_id": room, "message_id": card}, &m)
	if !strings.Contains(m.Content, "#allow") {
		t.Errorf("message.get of the ask in the room: %+v", m)
	}

	// Its errors are told where its asks are: in the room too.
	l.s.relay.Notice(session.Notice{Session: agent, Kind: session.NoticeError, Text: "API Error: 402 Insufficient Balance"})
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
