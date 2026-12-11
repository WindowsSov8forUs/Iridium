package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// A Satori bot pulled into a channel (kumo, 2026-12-02): it is told guild-member-added as its
// login becomes one of the channel's people and guild-member-removed as it stops; it hears the
// messages of the channels it is in, not of one everyone may read; an "@name" of its login, of an
// agent there and @全体成员 reach it as <at>, outside code; the page reads the words as they are.
func TestAppHearsItsChannels(t *testing.T) {
	t.Parallel()
	l := start(t)
	var tok api.Token
	l.want(200, "socket", "POST", "/v1/internal/apps", api.NewApp{Name: "koishi"}, &tok)
	bot := l.botOf(tok.App.ID)
	w := l.satoriDial(nil)
	w.send(satori.OpIdentify, satori.Identify{Token: tok.Token})
	var ready satori.Ready
	if op, err := w.read(&ready); op != satori.OpReady || err != nil || len(ready.Logins) != 1 {
		t.Fatalf("READY: %d %v %+v", op, err, ready)
	}

	open := l.create(200, "socket", api.NewSession{Agent: "claude", Cwd: atHost(l.work), Members: &api.ChannelSetup{People: []string{"*"}, On: onFrom("*")}})
	room := l.create(200, "socket", api.NewSession{Agent: "claude", Cwd: atHost(l.work), Members: &api.ChannelSetup{People: []string{l.s.self + "/*", l.s.loginID(tok.App.ID, bot)}, On: onFrom("*")}})
	added := w.event(func(ev satori.Event) bool { return strings.HasPrefix(ev.Type, "guild-member-") })
	if added.Type != "guild-member-added" || added.Channel == nil || added.Channel.ID != room || added.User == nil || added.User.ID != bot || added.Guild == nil {
		t.Fatalf("added: %+v", added)
	}

	// Said where everyone reads, then in its room: only the room's comes.
	if code, _ := l.send("web", open, api.Send{Text: "not for bots"}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	agent := l.agentOf(room)
	nick := l.s.ch.Name(agent)
	if nick == "" {
		t.Fatalf("the room's agent has no nick")
	}
	if code, _ := l.send("web", room, api.Send{Text: "@koishi hi @" + nick + " and @全体成员, not `@koishi` nor x@koishi"}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	got := w.event(func(ev satori.Event) bool {
		if ev.Type == "message-created" && ev.Channel != nil && ev.Channel.ID == open {
			t.Fatalf("heard a channel it is not in: %+v", ev.Message)
		}
		return ev.Type == "message-created" && ev.Channel != nil && ev.Channel.ID == room && ev.XData != nil && ev.XData.Kind == "user"
	})
	want := `<at id="` + bot + `" name="koishi"/> hi <at id="` + ident.AgentOf(l.s.self, agent) + `" name="` + nick + `"/> and <at type="all"/>, not ` + "`@koishi` nor x@koishi"
	if got.Message.Content != want {
		t.Fatalf("content:\n got %s\nwant %s", got.Message.Content, want)
	}
	// message.list: the app's with <at>, the page's as written.
	var page struct{ Data []satori.Message }
	l.wantSat(200, tok.Token, "message.list", map[string]any{"channel_id": room}, &page)
	if !slices.ContainsFunc(page.Data, func(m satori.Message) bool { return strings.Contains(m.Content, `<at id="`+bot+`"`) }) {
		t.Fatalf("message.list to the app: %+v", page.Data)
	}
	page.Data = nil
	l.wantSat(200, "web", "message.list", map[string]any{"channel_id": room}, &page)
	// (A person's message: an agent's reply mentions with <at> as it wrote them.)
	if slices.ContainsFunc(page.Data, func(m satori.Message) bool {
		return strings.Contains(m.Content, "<at") && fmt.Sprint(m.Data.(map[string]any)["kind"]) == "user"
	}) {
		t.Fatalf("message.list to the page: %+v", page.Data)
	}

	// Out of the room's people: guild-member-removed.
	l.want(200, "web", "PUT", "/v1/internal/channels/"+room+"/people", api.People{People: []string{l.s.self + "/*"}}, nil)
	gone := w.event(func(ev satori.Event) bool { return strings.HasPrefix(ev.Type, "guild-member-") })
	if gone.Type != "guild-member-removed" || gone.Channel.ID != room || gone.User.ID != bot {
		t.Fatalf("removed: %+v", gone)
	}
}

// An agent woken by an app in its channel brings a new agent into that channel, as a guest's
// does: the new one's session is not the app's (its people do not name it), and the app sees
// it only as a member of the channel it is in (kumo, 2026-12-04: every app limited).
func TestAppTurnLaunch(t *testing.T) {
	t.Parallel()
	l := start(t)
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": atHost(l.work)}}, &made)
	room := made.ID
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	agent, nick := ms.Members[len(ms.Members)-1].Session, ms.Members[len(ms.Members)-1].Nick
	bot := l.newApp("bot")
	l.nameIn(room, bot.App.ID)
	if code, _ := l.send(bot.Token, room, api.Send{Text: "@" + nick + " hi"}); code != 200 {
		t.Fatalf("the app wakes the agent: %d", code)
	}
	l.waitSaid("web", agent, `<at name="`+nick+`"/> hi`)
	l.idle(agent)
	if o, ok := l.s.originOf(agent); !ok || o.App != bot.App.ID {
		t.Fatalf("the agent's turn: %+v %v", o, ok)
	}
	l.want(200, "agent-in:"+agent, "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "pal"}, &ms)
	pal := ms.Members[len(ms.Members)-1].Session
	if pal == "" || pal == agent {
		t.Fatalf("members: %+v", ms)
	}
	for _, p := range l.s.ch.People(pal) {
		if strings.HasPrefix(p, bot.App.ID+"/") {
			t.Errorf("the new one's people name the app: %v", l.s.ch.People(pal))
		}
	}
	if code := l.sat(bot.Token, "channel.get", map[string]any{"channel_id": pal}, nil); code == 200 {
		t.Errorf("the app sees the new one's session: %d", code)
	}
	if code := l.sat(bot.Token, "channel.get", map[string]any{"channel_id": room}, nil); code != 200 {
		t.Errorf("the app's channel: %d", code)
	}
}

// botOf is the one login of app (an app made by hand: bot).
func (l *live) botOf(app string) string {
	l.t.Helper()
	ls, err := l.s.st.Logins()
	if err != nil {
		l.t.Fatal(err)
	}
	for _, x := range ls {
		if x.App == app {
			return x.ID
		}
	}
	l.t.Fatalf("no login of %s", app)
	return ""
}
