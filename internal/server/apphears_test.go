package server

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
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

	open := l.create(200, "socket", api.NewSession{Agent: "claude", Cwd: l.work, Members: &api.ChannelSetup{People: []string{"*"}, On: onFrom("*")}})
	room := l.create(200, "socket", api.NewSession{Agent: "claude", Cwd: l.work, Members: &api.ChannelSetup{People: []string{"ir_web/*", "local/*", tok.App.ID + "/" + bot}, On: onFrom("*")}})
	added := w.event(func(ev satori.Event) bool { return strings.HasPrefix(ev.Type, "guild-member-") })
	if added.Type != "guild-member-added" || added.Channel == nil || added.Channel.ID != room || added.User == nil || added.User.ID != bot || added.Guild == nil {
		t.Fatalf("added: %+v", added)
	}

	// Said where everyone reads, then in its room: only the room's comes.
	if code, _ := l.send("web", open, api.Send{Text: "not for bots"}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	agent := l.agentOf(room)
	nick := l.s.ch.Nick(agent)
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
	want := `<at id="` + bot + `" name="koishi"/> hi <at id="agent:` + agent + `" name="` + nick + `"/> and <at type="all"/>, not ` + "`@koishi` nor x@koishi"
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
	if slices.ContainsFunc(page.Data, func(m satori.Message) bool { return strings.Contains(m.Content, "<at") }) {
		t.Fatalf("message.list to the page: %+v", page.Data)
	}

	// Out of the room's people: guild-member-removed.
	l.want(200, "web", "PUT", "/v1/internal/channels/"+room+"/people", api.People{People: []string{"ir_web/*"}}, nil)
	gone := w.event(func(ev satori.Event) bool { return strings.HasPrefix(ev.Type, "guild-member-") })
	if gone.Type != "guild-member-removed" || gone.Channel.ID != room || gone.User.ID != bot {
		t.Fatalf("removed: %+v", gone)
	}
}

// An agent woken by an app in its channel brings a new agent into that channel, as a guest's
// does: the new one's own channel is not the app's (its people do not name it), and the app sees
// it only as a member of the channel it is in (kumo, 2026-12-04: every app limited).
func TestAppTurnLaunch(t *testing.T) {
	t.Parallel()
	l := start(t)
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": l.work}}, &made)
	room := made.ID
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	agent, nick := ms.Members[len(ms.Members)-1].Session, ms.Members[len(ms.Members)-1].Nick
	bot := l.newApp("bot")
	l.nameIn(room, bot.App.ID)
	if code, _ := l.send(bot.Token, room, api.Send{Text: "@" + nick + " hi"}); code != 200 {
		t.Fatalf("the app wakes the agent: %d", code)
	}
	l.waitSaid("web", agent, "@"+nick+" hi")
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

// Two bots, each an app made by hand with its login bot, in one channel (kumo #270): each reads
// as its app, by name and by user ("<app>/bot"; its own app sees "bot"); "@<app name>" ats the one
// named; an app renamed is its authors' name from then on.
func TestTwoBotsInOneChannel(t *testing.T) {
	t.Parallel()
	l := start(t)
	var k, n api.Token
	l.want(200, "socket", "POST", "/v1/internal/apps", api.NewApp{Name: "koishi"}, &k)
	l.want(200, "socket", "POST", "/v1/internal/apps", api.NewApp{Name: "nonebot"}, &n)
	dial := func(tok api.Token) *satoriWS {
		w := l.satoriDial(nil)
		w.send(satori.OpIdentify, satori.Identify{Token: tok.Token})
		if op, err := w.read(nil); op != satori.OpReady || err != nil {
			t.Fatalf("READY: %d %v", op, err)
		}
		return w
	}
	// Each login's ID is Iridium's own (kumo, 2026-12-04): never the same two.
	if k.Login == "" || k.Login == n.Login || k.Login == "bot" {
		t.Fatalf("the logins made: %q %q", k.Login, n.Login)
	}
	kw, nw := dial(k), dial(n)
	room := l.create(200, "socket", api.NewSession{Agent: "claude", Cwd: l.work, Members: &api.ChannelSetup{People: []string{"ir_web/*", "local/*", k.App.ID + "/*", n.App.ID + "/*"}, On: onFrom("*")}})

	// koishi speaks: nonebot hears koishi, by its app's user.
	if code, e := l.satoriCall(k, k.Login, "message.create", map[string]any{"channel_id": room, "content": "from koishi"}, nil); code != 200 {
		t.Fatalf("koishi says: %d %+v", code, e)
	}
	user := func(ev satori.Event) bool {
		return ev.Type == "message-created" && ev.Channel != nil && ev.Channel.ID == room && ev.XData != nil && ev.XData.Kind == "user"
	}
	got := nw.event(user)
	if got.Message.User == nil || got.Message.User.ID != k.App.ID+"/"+k.Login || got.Message.User.Name != "koishi" {
		t.Fatalf("koishi as nonebot hears it: %+v", got.Message.User)
	}
	if own := kw.event(user); own.Message.User == nil || own.Message.User.ID != k.Login {
		t.Fatalf("koishi's own words, as it hears them: %+v", own.Message.User)
	}

	// The page names nonebot: nonebot is at, as itself; koishi hears another's at.
	if code, _ := l.send("web", room, api.Send{Text: "@nonebot hi"}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	if ev := nw.event(user); ev.Message.Content != `<at id="`+n.Login+`" name="nonebot"/> hi` {
		t.Fatalf("to nonebot: %s", ev.Message.Content)
	}
	if ev := kw.event(user); ev.Message.Content != `<at id="`+n.App.ID+"/"+n.Login+`" name="nonebot"/> hi` {
		t.Fatalf("to koishi: %s", ev.Message.Content)
	}

	// The page reads koishi's words as koishi's, then as its new name's.
	author := func() *satori.User {
		var page struct{ Data []satori.Message }
		l.wantSat(200, "web", "message.list", map[string]any{"channel_id": room}, &page)
		for _, m := range page.Data {
			if strings.Contains(m.Content, "from koishi") {
				return m.User
			}
		}
		t.Fatal("koishi's words not listed")
		return nil
	}
	if u := author(); u.ID != k.App.ID+"/"+k.Login || u.Name != "koishi" {
		t.Fatalf("on the page: %+v", u)
	}
	var raw string
	if code := l.doWith("socket", "PUT", "/v1/internal/apps/koishi/profile", map[string]string{"name": "kbot"}, &raw, http.Header{"Content-Type": {"application/json"}}); code != 200 {
		t.Fatalf("rename: %d %s", code, raw)
	}
	if u := author(); u.Name != "kbot" {
		t.Fatalf("renamed: %+v", u)
	}
	var as api.Apps
	l.want(200, "socket", "GET", "/v1/internal/apps", nil, &as)
	if i := slices.IndexFunc(as.Logins, func(x api.Login) bool { return x.App == k.App.ID }); i < 0 || as.Logins[i].Name != "kbot" {
		t.Fatalf("the list: %+v", as.Logins)
	}
}
