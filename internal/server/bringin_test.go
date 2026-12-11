package server

import (
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// Words sent with members (message.create's _data.members; kumo, 2026-12-07: the empty channel's
// cards): the agents come in first, each told as guild-member-added and said in a line of
// Iridium's, then the words, kept as they were typed (kumo, 2026-12-08: never "@pi hello"). The
// channel's first agent hears its inviter's words; another wakes by @ alone. The same input id
// sent again brings none in twice.
func TestWordsBringMembersIn(t *testing.T) {
	t.Parallel()
	l := start(t)
	var tok api.Token
	l.want(200, "socket", "POST", "/v1/internal/apps", api.NewApp{Name: "koishi"}, &tok)
	bot := l.botOf(tok.App.ID)
	w := l.satoriDial(nil)
	w.send(satori.OpIdentify, satori.Identify{Token: tok.Token})
	var ready satori.Ready
	if op, err := w.read(&ready); op != satori.OpReady || err != nil {
		t.Fatalf("READY: %d %v", op, err)
	}
	room := l.create(200, "socket", api.NewSession{Cwd: atHost(l.work), Members: &api.ChannelSetup{People: []string{l.s.self + "/*", l.s.loginID(tok.App.ID, bot)}}})
	const id = "0a1b2c3d-0000-4000-8000-000000000001"
	body := map[string]any{"channel_id": room, "content": "hello", "_data": map[string]any{"id": id, "members": api.ChannelSetup{Agents: []api.NewMember{{Agent: api.AgentClaude}, {Agent: api.AgentClaude}}}}}
	l.wantSat(200, "web", "message.create", body, nil)
	var seen []string
	w.event(func(ev satori.Event) bool {
		if ev.Channel == nil || ev.Channel.ID != room {
			return false
		}
		switch {
		case ev.Type == "guild-member-added" && ev.User != nil && strings.HasPrefix(ev.User.ID, l.s.self+"/agent:"):
			if ev.Member == nil || ev.Member.User == nil || ev.Member.User.ID != ev.User.ID {
				t.Fatalf("guild-member-added: member %+v", ev.Member)
			}
			seen = append(seen, "added")
		case ev.Type == "message-created" && ev.XData != nil && ev.XData.Kind == "user":
			if ev.Message == nil || ev.Message.Content != "hello" {
				t.Fatalf("the words changed: %+v", ev.Message)
			}
			seen = append(seen, "words")
			return true
		}
		return false
	})
	if strings.Join(seen, " ") != "added added words" { // next: the bot is the join line's doer, not told its own doing
		t.Fatalf("events: %v", seen)
	}
	l.waitReply("web", room, "ok: hello")
	// Kept in that order: both join lines, then the words as typed; only the first answers them.
	said := l.said("web", room)
	var order []string
	for _, x := range said {
		switch f := strings.SplitN(x, " ", 3); {
		case strings.HasPrefix(f[1], "event:"):
			order = append(order, "join")
		case strings.HasPrefix(f[1], "@"):
			order = append(order, "reply")
		default:
			order = append(order, f[2])
		}
	}
	if strings.Join(order, "|") != "join|join|hello|reply" {
		t.Fatalf("said: %q", said)
	}
	ags := l.s.ch.Agents(room)
	if len(ags) != 2 {
		t.Fatalf("%d agents in it, want 2", len(ags))
	}
	ms, _ := l.s.ch.Members(room)
	heard := 0
	for _, m := range ms {
		if m.Agent() && len(channel.TriggersOf(m.Triggers)) != 0 {
			heard++
		}
	}
	if heard != 1 {
		t.Fatalf("%d agents hear their inviter's words, want the first alone: %+v", heard, ms)
	}
	// Sent again (the page lost the answer): no agent brought in twice.
	l.wantSat(200, "web", "message.create", body, nil)
	if n := len(l.s.ch.Agents(room)); n != 2 {
		t.Fatalf("%d agents in it, want 2", n)
	}
	// People are PUT …/people's, not the words'.
	bad := map[string]any{"channel_id": room, "content": "x", "_data": map[string]any{"members": api.ChannelSetup{People: []string{"*"}}}}
	l.wantSat(400, "web", "message.create", bad, nil)
}
