package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

// pairBoth pairs a to b both ways (docs/link.md "双向"): a's link to b, and b's back to a, both
// up. rm: a's sessions at b; node: a's app ID at b.
func pairBoth(t *testing.T, a, b *live) (rm *sessions.Remote, node string) {
	t.Helper()
	a.s.linkOrigin = a.base
	rm = pairLink(t, a, b)
	// Paired by node ID (docs/node.md "身份"): each side's app of the other is the other's node.
	if rm.App != a.s.self {
		t.Fatalf("A's app at B is %s, not A's node %s", rm.App, a.s.self)
	}
	if ls := a.s.links.List(); len(ls) != 1 || ls[0].App != b.s.self {
		t.Fatalf("B's app at A is not B's node %s: %+v", b.s.self, ls)
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if id, ok := b.s.linkc.Of(rm.App); ok && b.s.linkc.Online(id) {
			return rm, rm.App
		}
		if time.Now().After(deadline) {
			t.Fatalf("b never linked back to a: %+v", b.s.links.List())
		}
	}
}

// withDiscover gives the server its folder groups (Workspaces), as a daemon has them.
func withDiscover(t *testing.T) func(*Server, config.Config, string) {
	return func(s *Server, cfg config.Config, _ string) {
		empty := t.TempDir()
		s.Discover = discover.New(discover.Options{ClaudeDir: cfg.ClaudeHome, CodexHome: empty, PiSessions: empty, DshHome: empty, Store: s.st, Hub: s.hub, Procs: discover.ProcFS{Root: empty}, Logf: t.Logf})
	}
}

// followEvents is b's events as an app that takes messages whole has them, from now: each event
// as it comes.
func followEvents(t *testing.T, l *live) <-chan satori.Event {
	t.Helper()
	return follow(t, l, false)
}

// follow is followEvents; asLive: as its page has them, messages as they are written.
func follow(t *testing.T, l *live, asLive bool) <-chan satori.Event {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dctx, dcancel := context.WithTimeout(ctx, 5*time.Second)
	defer dcancel()
	c, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(l.base, "http")+"/v1/events", &websocket.DialOptions{HTTPClient: l.web})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	b, _ := json.Marshal(map[string]any{"op": satori.OpIdentify, "body": satori.Identify{Live: asLive}})
	if err := c.Write(dctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	out := make(chan satori.Event, 1000)
	go func() {
		defer close(out)
		for {
			_, b, err := c.Read(ctx)
			if err != nil {
				return
			}
			var sig satori.Signal
			if json.Unmarshal(b, &sig) != nil || sig.Op != satori.OpEvent {
				continue
			}
			var ev satori.Event
			json.Unmarshal(sig.Body, &ev)
			out <- ev
		}
	}()
	return out
}

// Channels across a Link through Satori (docs/link.md "重新设计"): what A shares with B is at B
// as "<A>/<id>", by B's own link to A: listed after B's own, read, spoken in (at A by B's app's
// login of the one who speaks, approved at once, named as it is, "-2" where a channel has the
// name), changed only by who said them; A's events in B's outbox, their ids B's; nothing else of
// A's is there; B's guests have none of it; A gone, its rows stay, offline.
func TestLinkRemoteChannels(t *testing.T) {
	t.Parallel()
	b, a := start(t), startWith(t, withDiscover(t))
	_, node := pairBoth(t, a, b)
	g, err := a.s.st.CreateWorkspace("g", a.work+"/g")
	if err != nil {
		t.Fatal(err)
	}
	h, err := a.s.st.CreateWorkspace("h", a.work+"/h")
	if err != nil {
		t.Fatal(err)
	}
	var made satori.Channel
	a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": atHost(a.work)}}, &made)
	room := made.ID
	a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "hall"}, "_data": map[string]any{"cwd": atHost(a.work)}}, &made)
	hall := made.ID
	other := a.create(200, "socket", api.NewSession{Cwd: atHost(a.work)})
	a.s.st.Assign(room, g, true)
	a.s.st.Assign(hall, g, true)
	a.s.st.Assign(other, h, true)
	// An agent of A's in room goes by Mio.
	a.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "Mio"}, nil)
	link := a.s.links.List()[0]
	a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+link.ID, api.ServerLinkPatch{Groups: &[]int64{g}}, nil)
	whose := link.App // B's app at A
	if whose == "" {
		t.Fatal("B is no app at A")
	}
	a.wantSat(200, "socket", "message.create", map[string]any{"channel_id": room, "content": "hello from A"}, nil)
	here, there := node+"/"+room, node+"/"+other
	events := followEvents(t, b)

	// Listed after B's own: the group shared and its channels, A's rows of them, each saying its
	// node; not the other.
	var gl satori.List[satori.Guild]
	b.wantSat(200, "web", "guild.list", nil, &gl)
	gi := slices.IndexFunc(gl.Data, func(x satori.Guild) bool { return x.ID == fmt.Sprint(node, "/", g) })
	if gi < 0 || gl.Data[gi].Data == nil || gl.Data[gi].Data.Node != node || gl.Data[gi].Data.Path != "" ||
		slices.ContainsFunc(gl.Data, func(x satori.Guild) bool { return x.ID == fmt.Sprint(node, "/", h) || x.ID == node+"/"+satori.Loose }) {
		t.Fatalf("guilds: %+v", gl.Data)
	}
	var cl satori.List[satori.Channel]
	b.wantSat(200, "web", "channel.list", nil, &cl)
	i := slices.IndexFunc(cl.Data, func(c satori.Channel) bool { return c.ID == here })
	if i < 0 || cl.Data[i].Data == nil || cl.Data[i].Data.Node != node || cl.Data[i].Data.Offline || cl.Data[i].Data.Cwd != "" ||
		slices.ContainsFunc(cl.Data, func(c satori.Channel) bool { return c.ID == there }) {
		t.Fatalf("channels: %+v", cl.Data)
	}
	b.wantSat(200, "web", "channel.list", map[string]any{"guild_id": fmt.Sprint(node, "/", g)}, &cl)
	if len(cl.Data) != 2 {
		t.Fatalf("channels of the group: %+v", cl.Data)
	}
	var got satori.Channel
	b.wantSat(200, "web", "channel.get", map[string]any{"channel_id": here}, &got)
	if got.ID != here || got.Name != "room" {
		t.Fatalf("channel: %+v", got)
	}
	// Not shared: none, as one not there; nothing changed there.
	b.wantSat(422, "web", "channel.get", map[string]any{"channel_id": there}, nil)
	b.wantSat(422, "web", "message.list", map[string]any{"channel_id": there}, nil)
	b.wantSat(422, "web", "guild.get", map[string]any{"guild_id": fmt.Sprint(node, "/", h)}, nil)
	b.wantSat(422, "web", "message.create", map[string]any{"channel_id": there, "content": "x"}, nil)
	// Renamed as one not a guest renames it; not one not shared.
	b.wantSat(200, "web", "channel.update", map[string]any{"channel_id": here, "data": map[string]any{"name": "room"}}, nil)
	if code := b.sat("web", "channel.update", map[string]any{"channel_id": there, "data": map[string]any{"name": "x"}}, nil); code < 400 {
		t.Fatalf("a channel not shared renamed from B: %d", code)
	}

	// Read: its words, the channel by its id here, A's people by "<node>/<id>".
	var ml satori.BidiList[satori.Message]
	b.wantSat(200, "web", "message.list", map[string]any{"channel_id": here}, &ml)
	j := slices.IndexFunc(ml.Data, func(m satori.Message) bool { return m.Content == "hello from A" })
	if j < 0 || ml.Data[j].Channel == nil || ml.Data[j].Channel.ID != here || ml.Data[j].User == nil ||
		!strings.HasPrefix(ml.Data[j].User.ID, node+"/") || ml.Data[j].User.XData == nil || ml.Data[j].User.XData.Node != node {
		t.Fatalf("read: %+v", ml.Data)
	}
	hello := ml.Data[j].ID

	// Said by B's person: at A by B's app's login of it, approved at once, named as it is (-2
	// where room has the name: A's own person goes by it too).
	var me api.Me
	b.want(200, "web", "GET", "/v1/internal/me", nil, &me)
	var sent []satori.Message
	b.wantSat(200, "web", "message.create", map[string]any{"channel_id": here, "content": "hi from B"}, &sent)
	// Its author as message.list has it: B's own person, by its id here.
	if len(sent) != 1 || sent[0].ID == "" || sent[0].User == nil || sent[0].User.ID != me.ID || sent[0].User.XData != nil {
		t.Fatalf("sent: %+v %+v %+v %+v", sent, sent[0].User, sent[0].User.XData, me)
	}
	// The channel's members by the channel alone, as the page asks: there, B's person its own.
	var gm satori.List[satori.GuildMember]
	b.wantSat(200, "web", "guild.member.list", map[string]any{"_data": map[string]any{"channel_id": here}}, &gm)
	if !slices.ContainsFunc(gm.Data, func(x satori.GuildMember) bool { return x.User != nil && x.User.ID == me.ID }) ||
		slices.ContainsFunc(gm.Data, func(x satori.GuildMember) bool { return x.User != nil && x.User.ID == node+"/"+me.ID }) {
		t.Fatalf("members by the channel: %+v %+v %+v %s", gm.Data, gm.Data[0].User, gm.Data[1].User, me.ID)
	}
	said := func(ch, text string) channel.Message {
		t.Helper()
		ms, _ := a.s.ch.List(ch, 0, -1, 100)
		k := slices.IndexFunc(ms, func(m channel.Message) bool { return m.Text == text })
		if k < 0 {
			t.Fatalf("%q not said in %s: %+v", text, ch, ms)
		}
		return ms[k]
	}
	m := said(room, "hi from B")
	// By its ID as is: B's person "<B>/<login>", B's app here by B's node ID.
	if m.Author != me.ID || ident.Node(me.ID) != whose || !strings.HasPrefix(m.Name, me.Name) {
		t.Fatalf("at A: %q by %q, want %s (%s)", m.Name, m.Author, me.ID, me.Name)
	}
	if l, found, _ := a.s.st.Login(whose, me.Login); !found || l.ApprovedAt.IsZero() || l.Name != me.Name {
		t.Fatalf("its login at A: %+v %v", l, found)
	}
	// Not removed alone: it goes with the link (kumo, 2026-12-08), by either route.
	a.want(422, "socket", "DELETE", "/v1/internal/apps/"+whose+"/logins/"+me.Login, nil, nil)
	a.want(422, "socket", "DELETE", "/v1/internal/apps/"+strings.ReplaceAll(me.ID, "/", "%2F"), nil, nil)
	if _, found, _ := a.s.st.Login(whose, me.Login); !found {
		t.Fatal("its login at A removed")
	}
	var ns api.Needs
	a.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
	if slices.ContainsFunc(ns.Pending, func(n api.Need) bool { return n.Kind == api.NeedLoginJoin }) {
		t.Fatalf("asked at A: %+v", ns.Pending)
	}
	// Whom it was for, kept at A with its use; named there "<name> · <B>".
	if f, ok := a.s.linkForOf(m.Author); !ok || f.ID != me.ID {
		t.Fatalf("for, at A: %+v %v", f, ok)
	}
	if w, ok := a.s.usageWho(m.Author); !ok || w.Name != me.Name {
		t.Fatalf("its usage name at A: %+v", w)
	}
	// As one of A's own people not a guest: its own words changed, A's not (a
	// person's own alone, as here: not waiting in a queue); A's taken back.
	b.wantSat(422, "web", "message.update", map[string]any{"channel_id": here, "message_id": hello, "content": "changed"}, nil)
	b.wantSat(200, "web", "message.update", map[string]any{"channel_id": here, "message_id": sent[0].ID, "content": "hi from B, again"}, nil)
	said(room, "hi from B, again")
	var gone []satori.Message
	a.wantSat(200, "web", "message.create", map[string]any{"channel_id": room, "content": "take me back"}, &gone)
	b.wantSat(200, "web", "message.delete", map[string]any{"channel_id": here, "message_id": gone[0].ID}, nil)
	if m, ok := a.s.ch.Get(room, mustSeq(t, gone[0].ID)); ok && m.Text == "take me back" {
		t.Fatalf("A's words not taken back from B: %+v", m)
	}

	// Two agents of B: a login each, by their own names; Mio is -2 in room alone.
	agent1 := b.create(200, "socket", api.NewSession{Cwd: atHost(b.work)})
	agent2 := b.agentOf(b.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work)})) // an agent of its kind
	if err := b.s.ch.SetName(agent1, "Mio"); err != nil {
		t.Fatal(err)
	}
	if err := b.s.ch.SetName(agent2, "Ren"); err != nil {
		t.Fatal(err)
	}
	// What Ren runs as is told with its words: said once its process has told its effort, so
	// what A keeps is what its state says after.
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if st, err := b.s.ss.State(agent2); err == nil && cmp.Or(st.Effort, st.EffortNow) != "" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("Ren's effort never told")
		}
	}
	for _, x := range []struct{ agent, ch, text, name string }{
		{agent1, room, "Mio from B", "Mio-2"}, {agent1, hall, "Mio in the hall", "Mio"}, {agent2, room, "Ren from B", "Ren"},
	} {
		b.wantSat(200, "agent-in:"+x.agent, "message.list", map[string]any{"channel_id": node + "/" + x.ch}, nil)
		b.wantSat(200, "agent-in:"+x.agent, "message.create", map[string]any{"channel_id": node + "/" + x.ch, "content": x.text}, nil)
		if m := said(x.ch, x.text); m.Author != whose+"/agent:"+x.agent || m.Name != x.name {
			t.Fatalf("%s at A: %q by %q", x.text, m.Name, m.Author)
		}
	}
	if l, found, _ := a.s.st.Login(whose, "agent:"+agent1); !found || l.Name != "Mio" {
		t.Fatalf("Mio's login at A: %+v", l)
	}
	// Who said it, as each reads it: at A, B's login, of B (_data.node); at B, its own agent,
	// of no node.
	author := func(l *live, ch, text string) *satori.User {
		t.Helper()
		var ml satori.BidiList[satori.Message]
		l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch}, &ml)
		k := slices.IndexFunc(ml.Data, func(m satori.Message) bool { return m.Content == text })
		if k < 0 || ml.Data[k].User == nil {
			t.Fatalf("%q in %s: %+v", text, ch, ml.Data)
		}
		return ml.Data[k].User
	}
	// An agent a bot at A too, of the kind B told as it made its login.
	ren, err := b.s.ss.State(agent2)
	if err != nil {
		t.Fatal(err)
	}
	// Its kind and what it runs as on its login at A, with its name (its profile), not beside.
	runs := satori.SessionName(*ren)
	if l, _, _ := a.s.st.Login(whose, "agent:"+agent2); l.Agent != string(ren.Agent) || l.Runs != runs || runs == "" {
		t.Fatalf("Ren's login at A: %+v, runs %q", l, runs)
	}
	if u := author(a, room, "Ren from B"); u.ID != whose+"/agent:"+agent2 || u.Name != "Ren" || !u.IsBot || u.XData == nil || u.XData.Node != whose || u.XData.Agent != string(ren.Agent) || u.XData.Runs != runs || ren.Agent == "" {
		t.Fatalf("Ren at A: %+v %+v", u, u.XData)
	}
	if u := author(a, room, "hi from B, again"); u.IsBot || u.Name != me.Name || u.XData == nil || u.XData.Node != whose || u.XData.Agent != "" {
		t.Fatalf("B's person at A: %+v %+v", u, u.XData)
	}
	// One of B's pages' logins by its own name at A, not its app's (ir_web): a caller of Satori
	// with no name of its login's.
	if as := b.s.linkLogin(b.s.callerAs(satori.Caller{App: b.s.self, AppName: b.s.self, Login: me.Login})); as.Name != me.Name || as.ID != me.Login {
		t.Fatalf("B's person as a login of B: %+v, want %q", as, me.Name)
	}
	if u := author(b, here, "Ren from B"); u.ID != ident.AgentOf(b.s.self, agent2) || u.XData != nil && u.XData.Node != "" {
		t.Fatalf("Ren at B: %+v %+v", u, u.XData)
	}

	// Said at A: in B's outbox, its ids B's; B's own person's back as its own.
	a.wantSat(200, "socket", "message.create", map[string]any{"channel_id": room, "content": "news from A"}, nil)
	b.wantSat(200, "web", "message.create", map[string]any{"channel_id": here, "content": "mine again"}, nil)
	var news, mine *satori.Event
	for deadline := time.After(15 * time.Second); news == nil || mine == nil; {
		select {
		case e := <-events:
			if e.Type == "message-created" && e.Message != nil {
				switch e.Message.Content {
				case "news from A":
					news = &e
				case "mine again":
					mine = &e
				}
			}
		case <-deadline:
			t.Fatalf("no events at B: %v %v", news, mine)
		}
	}
	if news.Channel == nil || news.Channel.ID != here || news.Guild == nil || news.Guild.ID != fmt.Sprint(node, "/", g) ||
		news.Message.User == nil || !strings.HasPrefix(news.Message.User.ID, node+"/") {
		t.Fatalf("A's event at B: %+v %+v %+v", news.Channel, news.Guild, news.Message.User)
	}
	if mine.Message.User == nil || mine.Message.User.ID != me.ID {
		t.Fatalf("B's own at B: %+v", mine.Message.User)
	}

	// Unread at B: read to "mine again"; A's words since are unread.
	b.want(200, "web", "POST", "/v1/internal/channels/"+url.PathEscape(here)+"/read", api.Read{Seq: mustSeq(t, mine.Message.ID)}, nil)
	a.wantSat(200, "socket", "message.create", map[string]any{"channel_id": room, "content": "more from A"}, nil)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var u api.ChannelUnreads
		b.want(200, "web", "GET", "/v1/internal/unread", nil, &u)
		if x, ok := u[here]; ok && x.N >= 1 && x.End > x.Read {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("unread: %+v", u)
		}
	}

	// As long as one said here may be (satori.MaxBody).
	b.wantSat(200, "web", "message.create", map[string]any{"channel_id": here, "content": strings.Repeat("x", 512<<10)}, nil)

	// B's guests and apps: none of it.
	bot := b.newApp("qq").Token
	b.wantSat(403, bot, "message.list", map[string]any{"channel_id": here}, nil)
	b.wantSat(200, bot, "channel.list", nil, &cl)
	if slices.ContainsFunc(cl.Data, func(c satori.Channel) bool { return strings.HasPrefix(c.ID, node+"/") }) {
		t.Fatalf("listed to an app: %+v", cl.Data)
	}
	guest, err := b.s.gate().CreateWebLogin("visitor")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := (satoriBackend{b.s}).Forward(ctx, satori.Caller{App: b.s.self, Login: guest.ID}, node, "message.list", []byte(`{"channel_id":"`+room+`"}`)); !access.IsDenied(err) {
		t.Fatalf("a guest: %v", err)
	}
	gc := caller{Identity: b.s.webWho(guest.ID, "")}
	req := httptest.NewRequest("GET", "/v1/internal/nodes", nil)
	req = req.WithContext(context.WithValue(gate.NewContext(req.Context(), gc.Identity), callerKey{}, gc))
	rec := httptest.NewRecorder()
	b.s.nodes(rec, req)
	var nl []api.Node
	if json.Unmarshal(rec.Body.Bytes(), &nl); len(nl) != 1 || nl[0].ID != b.s.self {
		t.Fatalf("nodes listed to a guest: %s", rec.Body)
	}

	// A gone: its rows as last known, offline.
	a.stop()
	for deadline := time.Now().Add(15 * time.Second); b.s.nodeOnline(node); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still online")
		}
	}
	b.wantSat(200, "web", "channel.list", nil, &cl)
	i = slices.IndexFunc(cl.Data, func(c satori.Channel) bool { return c.ID == here })
	if i < 0 || cl.Data[i].Data == nil || !cl.Data[i].Data.Offline || cl.Data[i].Data.Node != node {
		t.Fatalf("offline: %+v", cl.Data)
	}
	b.wantSat(200, "web", "guild.list", nil, &gl)
	if gi := slices.IndexFunc(gl.Data, func(x satori.Guild) bool { return x.ID == fmt.Sprint(node, "/", g) }); gi < 0 || !gl.Data[gi].Data.Offline {
		t.Fatalf("offline guilds: %+v", gl.Data)
	}
	b.wantSat(409, "web", "message.list", map[string]any{"channel_id": here}, nil)
}

// A channel another Iridium shares is archived from here as one of its own people not a guest
// archives it (channel.delete); one not shared is none.
func TestLinkRemoteChannelDelete(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	node, room, _ := remoteRoom(t, a, b)
	b.wantSat(200, "web", "channel.delete", map[string]any{"channel_id": node + "/" + room}, nil)
	if st, err := a.s.ss.State(room); err != nil || !st.Archived {
		t.Fatalf("not archived at A: %+v %v", st, err)
	}
	there := a.create(200, "socket", api.NewSession{Cwd: atHost(a.work)})
	if code := b.sat("web", "channel.delete", map[string]any{"channel_id": node + "/" + there}, nil); code < 400 {
		t.Fatalf("a channel not shared archived from B: %d", code)
	}
}

func mustSeq(t *testing.T, id string) int64 {
	t.Helper()
	var n int64
	if _, err := fmt.Sscan(id, &n); err != nil {
		t.Fatalf("not a number: %q", id)
	}
	return n
}

// remoteRoom is channel "room" of A, in a folder group A's link to B shares, B linked both ways:
// node, A's app ID at B; room, its id at A; whose, B's app at A.
func remoteRoom(t *testing.T, a, b *live) (node, room, whose string) {
	t.Helper()
	_, node = pairBoth(t, a, b)
	g, err := a.s.st.CreateWorkspace("g", a.work+"/g")
	if err != nil {
		t.Fatal(err)
	}
	var made satori.Channel
	a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": atHost(a.work)}}, &made)
	a.s.st.Assign(made.ID, g, true)
	link := a.s.links.List()[0]
	a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+link.ID, api.ServerLinkPatch{Groups: &[]int64{g}}, nil)
	return node, made.ID, link.App
}

// What of A's channel B reads through its link (docs/link.md "重新设计"): the faces of A's users,
// their addresses B's (GET internal/nodes/{node}/avatar), kept there to show while A is gone; the
// files A's words name (ir:<node>/<id>), whole, as thumbnails, their info, by the channel's file
// route; none a message there does not name; none of it to an app of B's.
func TestLinkRemoteFacesFiles(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	node, room, _ := remoteRoom(t, a, b)
	here := node + "/" + room
	esc := url.PathEscape

	// An agent of A's in room with a face of its own says a picture A has linked.
	var ms api.ChannelMembers
	a.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "Mio"}, &ms)
	agent := ms.Members[len(ms.Members)-1].Session
	var img bytes.Buffer
	_ = png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 8, 8)))
	a.want(200, "web", "PUT", "/v1/internal/channels/"+agent+"/avatar", map[string]any{"avatar": base64.StdEncoding.EncodeToString(img.Bytes())}, nil)
	link := func(name, body string) string {
		t.Helper()
		p := filepath.Join(a.work, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		l, err := a.s.files.Link("", p)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimPrefix(l.Link, "ir:")
	}
	pic, other := link("pic.png", img.String()), link("other.txt", "not named")
	a.wantSat(200, "agent-in:"+agent, "message.create", map[string]any{"channel_id": room, "content": "see ![a pic](ir:" + pic + ")"}, nil)

	var ml satori.BidiList[satori.Message]
	b.wantSat(200, "web", "message.list", map[string]any{"channel_id": here}, &ml)
	j := slices.IndexFunc(ml.Data, func(m satori.Message) bool { return strings.Contains(m.Content, "see ") })
	if j < 0 || !strings.Contains(ml.Data[j].Content, "ir:"+node+"/"+pic) || ml.Data[j].User == nil {
		t.Fatalf("A's words at B: %+v", ml.Data)
	}
	face := ml.Data[j].User.Avatar
	if !strings.HasPrefix(face, "/v1/internal/nodes/"+esc(node)+"/avatar?") {
		t.Fatalf("A's agent's face at B: %q", face)
	}
	var got string
	if code := b.do("web", "GET", face, nil, &got); code != 200 || got != string(img.Bytes()) && !strings.HasPrefix(got, "\x89PNG") {
		t.Fatalf("its face: %d %d bytes", code, len(got))
	}
	// Its channel's face by the channel's own route, as for one here.
	if code := b.do("web", "GET", "/v1/internal/channels/"+esc(node+"/"+agent)+"/avatar", nil, nil); code != 200 {
		t.Fatalf("its face by the channel's route: %d", code)
	}
	// The room's row (the sidebar's): its agent's face asked of A by its session, read through A.
	var cl satori.List[satori.Channel]
	b.wantSat(200, "web", "channel.list", nil, &cl)
	k := slices.IndexFunc(cl.Data, func(c satori.Channel) bool { return c.ID == here })
	if k < 0 || cl.Data[k].Data == nil {
		t.Fatalf("room's row: %+v", cl.Data)
	}
	ags := cl.Data[k].Data.Agents
	n := slices.IndexFunc(ags, func(x api.ChannelAgent) bool { return x.Session == agent })
	if n < 0 || !strings.HasPrefix(ags[n].Avatar, "/v1/internal/nodes/"+esc(node)+"/avatar?") {
		t.Fatalf("its agents in the row: %+v", ags)
	}
	got = ""
	if code := b.do("web", "GET", ags[n].Avatar, nil, &got); code != 200 || !strings.HasPrefix(got, "\x89PNG") {
		t.Fatalf("its face in the row: %d %d bytes", code, len(got))
	}
	// None but a face's path is asked there.
	if code := b.do("web", "GET", "/v1/internal/nodes/"+esc(node)+"/avatar?src="+url.QueryEscape("/v1/internal/me"), nil, nil); code != 404 {
		t.Fatalf("not a face: %d", code)
	}

	// Its file, by the channel's route here: whole, the thumbnail (none made: whole), its info.
	base := "/v1/internal/sessions/" + esc(here) + "/files/" + esc(node+"/"+pic)
	got = ""
	if code := b.do("web", "GET", base, nil, &got); code != 200 || got != img.String() {
		t.Fatalf("the file: %d %d bytes", code, len(got))
	}
	got = ""
	if code := b.do("web", "GET", base+"/thumb?size=64", nil, &got); code != 200 || !strings.HasPrefix(got, "\x89PNG") && !strings.HasPrefix(got, "\xff\xd8") && !strings.HasPrefix(got, "RIFF") {
		t.Fatalf("its thumbnail: %d %q", code, got[:min(8, len(got))])
	}
	var f api.FileRef
	b.want(200, "web", "GET", base+"/info", nil, &f)
	if f.Ref != node+"/"+pic || f.Path != "ir:"+node+"/"+pic || f.Name != "pic.png" {
		t.Fatalf("info: %+v", f)
	}
	// One the channel's words do not name; one of another node; not a link: none.
	for _, p := range []string{
		"/v1/internal/sessions/" + esc(here) + "/files/" + esc(node+"/"+other),
		"/v1/internal/sessions/" + esc(here) + "/files/" + esc("elsewhere/"+pic),
		"/v1/internal/sessions/" + esc(here) + "/files/" + esc(node+"/notalink"),
	} {
		if code := b.do("web", "GET", p, nil, nil); code == 200 {
			t.Fatalf("%s read", p)
		}
	}
	// At A itself, B's app reads only what A's shared words name.
	if code := b.do("web", "GET", "/v1/internal/sessions/"+esc(here)+"/files/"+esc(node+"/"+other), nil, nil); code != 422 {
		t.Fatalf("not named, at A: %d", code)
	}
	// An app of B's: none of it.
	bot := b.newApp("qq").Token
	for _, p := range []string{base, face} {
		if code := b.do(bot, "GET", p, nil, nil); code != 403 {
			t.Fatalf("%s to an app: %d", p, code)
		}
	}

	// A gone: the face kept shows; the file is not there.
	a.stop()
	for deadline := time.Now().Add(15 * time.Second); b.s.nodeOnline(node); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still online")
		}
	}
	if code := b.do("web", "GET", face, nil, nil); code != 200 {
		t.Fatalf("the face kept: %d", code)
	}
	if code := b.do("web", "GET", base, nil, nil); code != 409 {
		t.Fatalf("the file, A gone: %d", code)
	}
}

// Another Iridium's person takes off reactions as one of this one's people not a guest does:
// its own, another's, every one of a message cleared.
func TestLinkRemoteReactions(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	node, room, _ := remoteRoom(t, a, b)
	here := node + "/" + room
	var sent []satori.Message
	a.wantSat(200, "web", "message.create", map[string]any{"channel_id": room, "content": "react to me"}, &sent)
	msg := sent[0].ID
	var me api.Me
	a.want(200, "web", "GET", "/v1/internal/me", nil, &me)
	a.wantSat(200, "web", "reaction.create", map[string]any{"channel_id": room, "message_id": msg, "emoji": "👍"}, nil)
	b.wantSat(200, "web", "reaction.create", map[string]any{"channel_id": here, "message_id": msg, "emoji": "👍"}, nil)
	count := func() int {
		t.Helper()
		var l satori.List[satori.User]
		a.wantSat(200, "web", "reaction.list", map[string]any{"channel_id": room, "message_id": msg, "emoji": "👍"}, &l)
		return len(l.Data)
	}
	if n := count(); n != 2 {
		t.Fatalf("reactions: %d", n)
	}
	// Its own, by its id as B names it.
	var bme api.Me
	b.want(200, "web", "GET", "/v1/internal/me", nil, &bme)
	b.wantSat(200, "web", "reaction.delete", map[string]any{"channel_id": here, "message_id": msg, "emoji": "👍", "user_id": bme.ID}, nil)
	if n := count(); n != 1 {
		t.Fatalf("its own not taken off: %d", n)
	}
	// As one of A's own people not a guest: A's taken off too, and every one
	// of a message cleared.
	b.wantSat(200, "web", "reaction.delete", map[string]any{"channel_id": here, "message_id": msg, "emoji": "👍", "user_id": me.ID}, nil)
	if n := count(); n != 0 {
		t.Fatalf("A's reaction not taken off from B: %d", n)
	}
	b.wantSat(200, "web", "reaction.create", map[string]any{"channel_id": here, "message_id": msg, "emoji": "👍"}, nil)
	b.wantSat(200, "web", "reaction.clear", map[string]any{"channel_id": here, "message_id": msg}, nil)
	if n := count(); n != 0 {
		t.Fatalf("not cleared from B: %d", n)
	}
}

// How far this side's people and agents have read another Iridium's channel is kept in the store
// (channel_reads by "<node>/<id>"): what is known of that channel read again from where it is
// kept, a person's unread is as it was; an agent is held to where it read after it (here: the
// memory of it) is gone.
func TestLinkRemoteReads(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	node, room, _ := remoteRoom(t, a, b)
	here := node + "/" + room
	events := followEvents(t, b)
	var sent []satori.Message
	a.wantSat(200, "socket", "message.create", map[string]any{"channel_id": room, "content": "one"}, &sent)
	for deadline := time.After(15 * time.Second); ; {
		select {
		case e := <-events:
			if e.Message == nil || e.Message.Content != "one" {
				continue
			}
		case <-deadline:
			t.Fatal("no event at B")
		}
		break
	}
	b.want(200, "web", "POST", "/v1/internal/channels/"+url.PathEscape(here)+"/read", api.Read{Seq: mustSeq(t, sent[0].ID)}, nil)
	a.wantSat(200, "socket", "message.create", map[string]any{"channel_id": room, "content": "two"}, nil)
	unread := func() api.ChannelUnread {
		t.Helper()
		var u api.ChannelUnreads
		b.want(200, "web", "GET", "/v1/internal/unread", nil, &u)
		return u[here]
	}
	for deadline := time.Now().Add(10 * time.Second); unread().N != 1; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("unread: %+v", unread())
		}
	}
	// What was known in memory, gone (as after a restart): the same.
	b.s.remotes.mu.Lock()
	b.s.remotes.nodes = nil
	b.s.remotes.mu.Unlock()
	if u := unread(); u.N != 1 || u.Read != mustSeq(t, sent[0].ID) {
		t.Fatalf("unread, read again: %+v", u)
	}

	// An agent reads the channel: kept, by its member.
	agent := b.create(200, "socket", api.NewSession{Cwd: atHost(b.work)})
	var ml satori.BidiList[satori.Message]
	b.wantSat(200, "agent-in:"+agent, "message.list", map[string]any{"channel_id": here}, &ml)
	if seq, err := b.s.st.ChannelReadOf(here, ident.AgentOf(b.s.self, agent)); err != nil || seq < mustSeq(t, sent[0].ID)+1 {
		t.Fatalf("the agent's read place: %d %v", seq, err)
	}
}

// An <at> of an agent of B in A's channel, by A's person, wakes it at B as its own channel's
// words do (docs/link.md "重新设计"): given the message as of that channel on that Iridium, what
// it says in that turn said in A's channel by its login there, none of it written at B.
func TestLinkRemoteWake(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	node, room, whose := remoteRoom(t, a, b)
	// Who allowed A here: A's people's turns are still counted to them, not to this one.
	otae, err := b.s.gate().CreateWebLogin("otae")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.gate().SetOwner(node, otae.ID); err != nil {
		t.Fatal(err)
	}
	home := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "first"})
	b.waitReply("web", home, "ok: first")
	agent := b.agentOf(home)
	// It has spoken there once: its login at A.
	b.wantSat(200, "agent-in:"+agent, "message.list", map[string]any{"channel_id": node + "/" + room}, nil)
	b.wantSat(200, "agent-in:"+agent, "message.create", map[string]any{"channel_id": node + "/" + room, "content": "here"}, nil)
	at := `<at id="` + whose + `/agent:` + agent + `"/>`
	var sent []satori.Message
	a.wantSat(200, "web", "message.create", map[string]any{"channel_id": room, "content": at + " wake up"}, &sent)
	// Given at B, its answer said at A by its login.
	b.waitSaid("socket", agent, "wake up")
	a.waitSaid("web", room, "ok: #"+sent[0].ID)
	ms, _ := a.s.ch.List(room, 0, -1, 100)
	k := slices.IndexFunc(ms, func(m channel.Message) bool { return strings.HasPrefix(m.Text, "ok: #"+sent[0].ID) })
	if k < 0 || ms[k].Author != whose+"/agent:"+agent {
		t.Fatalf("its answer at A: %+v", ms)
	}
	// Nothing of A's channel is written at B.
	if got, _ := b.s.ch.List(node+"/"+room, 0, -1, 100); len(got) != 0 {
		t.Fatalf("written at B: %+v", got)
	}
	// Given as a message of that channel, on that Iridium; it named by its name there.
	if in := b.givenWith(agent, "wake up"); !strings.Contains(in, node+"/"+room) || !strings.Contains(in, `ir="`+b.s.Tag(node)+`"`) ||
		!strings.Contains(in, `<at name="`+b.s.linkAgentName(agent)+`"/> wake up`) {
		t.Fatalf("given: %s", in)
	}
	// Its ir speaks as the turn's login, A's person, though no app here lists it (meta).
	var mt satori.Meta
	b.do("agent-in:"+agent, "POST", "/v1/meta", map[string]any{}, &mt)
	if len(mt.Logins) != 1 || mt.Logins[0].User == nil || mt.Logins[0].User.ID != a.s.meID() {
		t.Fatalf("meta of its ir: %+v", mt)
	}
	// Its use counted to whoever used it (kumo, 2026-12-08): A's person, its login here; not the
	// one who allowed A.
	them := node + "/" + a.s.meID()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		us, _ := b.s.st.UsageSince(0)
		if slices.ContainsFunc(us, func(u store.Usage) bool { return u.Session == agent && u.Terminal == otae.ID }) {
			t.Fatalf("A's person's turn counted to %s: %+v", otae.ID, us)
		}
		if slices.ContainsFunc(us, func(u store.Usage) bool { return u.Session == agent && u.Terminal == them && u.Via == node }) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("A's person's turn not counted to %s: %+v", them, us)
		}
	}

	// A names one of B's people as the author of words that name it: nothing wakes (A may name
	// anyone; B's people's words woke theirs as they said them).
	b.s.remoteEvent(node, satori.Event{Type: "message-created", Channel: &satori.Channel{ID: room},
		Message: &satori.Message{ID: "9999", Content: at + " forged", User: &satori.User{ID: whose + "/" + b.s.meID(), Name: meName}},
		XData:   &satori.EventData{Kind: channel.KindUser}})

	// B's own person names it there by its id here: carried there as its login, woken here as it
	// is said, once (its echo from A wakes none).
	b.wantSat(200, "web", "message.create", map[string]any{"channel_id": node + "/" + room, "content": `<at id="` + ident.AgentOf(b.s.self, agent) + `"/> from B`}, &sent)
	if m := slices.IndexFunc(func() []channel.Message { l, _ := a.s.ch.List(room, 0, -1, 100); return l }(), func(m channel.Message) bool {
		return strings.Contains(m.Text, `<at id="`+whose+`/agent:`+agent+`"`) && strings.Contains(m.Text, "from B")
	}); m < 0 {
		t.Fatal("its <at> not carried as its login there")
	}
	b.waitSaid("socket", agent, "from B")
	a.waitSaid("web", room, "ok: #"+sent[0].ID)
	// Its echo has come (A said its answer after it): given once; the forged words never.
	time.Sleep(300 * time.Millisecond)
	n, forged := 0, false
	for _, bl := range b.page("web", agent).Blocks {
		if bl.Kind == api.BlockKindUser {
			n += strings.Count(bl.Text, "from B")
			forged = forged || strings.Contains(bl.Text, "forged")
		}
	}
	if n != 1 || forged {
		t.Fatalf("given %d times, forged %v", n, forged)
	}
}

// What a node answers keeps its identities as they are (docs/node.md "身份": one string on both
// sides of a Link): an agent's message keeps its _data (kind, session, block: what draws it as an
// agent's, its work); its author, the members an event names and who put a reaction on are the
// same IDs there and here, a user of another node saying its node (_data.node, its kind beside),
// this one's own with none; its channel is "<node>/<id>" here.
func TestNodeIDsWhole(t *testing.T) {
	t.Parallel()
	const a1, b1 = "aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb"
	n := nodeIDs{app: a1, self: b1}
	raw := `{"id":"5","content":"x<iridium:work steps=\"2\" from=\"10\"/>","channel":{"id":"c1"},"user":{"id":"` + a1 + `/agent:s1","is_bot":true,"_data":{"runs":"Claude","agent":"claude"}},` +
		`"_data":{"kind":"reply","session":"s1","block":"10.0","from":3,"to":9,` +
		`"event":{"type":"people","member":"` + a1 + `/agent:s2","by":"Kumo","added":["` + a1 + `/kumo","*","` + b1 + `/me"]},` +
		`"reactions":[{"emoji":"+1","count":2,"users":[{"id":"` + a1 + `/agent:s1"},{"id":"` + b1 + `/agent:mine","_data":{"node":"` + b1 + `"}}]}]}}`
	var m struct {
		Content string         `json:"content"`
		Channel satori.Channel `json:"channel"`
		User    satori.User    `json:"user"`
		Data    struct {
			Kind      string               `json:"kind"`
			Session   string               `json:"session"`
			Block     string               `json:"block"`
			From      int64                `json:"from"`
			To        int64                `json:"to"`
			Event     channel.Event        `json:"event"`
			Reactions []satori.ReactionSum `json:"reactions"`
		} `json:"_data"`
	}
	if err := json.Unmarshal((&Server{}).fromNode(n, "message.get", json.RawMessage(raw)), &m); err != nil {
		t.Fatal(err)
	}
	if m.User.ID != a1+"/agent:s1" || !m.User.IsBot || m.User.XData == nil || m.User.XData.Node != a1 || m.User.XData.Agent != "claude" || m.User.XData.Runs != "Claude" {
		t.Errorf("author: %+v %+v", m.User, m.User.XData)
	}
	if m.Channel.ID != a1+"/c1" {
		t.Errorf("channel: %+v", m.Channel)
	}
	if d := m.Data; d.Kind != "reply" || d.Session != "s1" || d.Block != "10.0" || d.From != 3 || d.To != 9 || !strings.Contains(m.Content, "<iridium:work") {
		t.Errorf("its own: %+v %q", d, m.Content)
	}
	if e := m.Data.Event; e.Member != a1+"/agent:s2" || e.By != "Kumo" || !slices.Equal(e.Added, []string{a1 + "/kumo", "*", b1 + "/me"}) {
		t.Errorf("event: %+v", e)
	}
	if len(m.Data.Reactions) != 1 || len(m.Data.Reactions[0].Users) != 2 {
		t.Fatalf("reactions: %+v", m.Data.Reactions)
	}
	if u := m.Data.Reactions[0].Users; u[0].ID != a1+"/agent:s1" || u[0].XData == nil || u[0].XData.Node != a1 || u[1].ID != b1+"/agent:mine" || u[1].XData != nil {
		t.Errorf("who reacted: %+v %+v", u[0], u[1])
	}
}

// The record of an agent of a channel A shares, read at B as its work line opens (docs/link.md
// "谁"): block.list and block.get of "<node>/<session>" go to A as the person's login there; A
// answers them of an agent of a channel the link shares alone, its ids made B's; any other
// session is none, any other record method refused.
func TestLinkRemoteRecord(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	node, room, _ := remoteRoom(t, a, b)
	a.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "Mio"}, nil)
	worker := ""
	var ms api.ChannelMembers
	a.want(200, "web", "GET", "/v1/internal/channels/"+room+"/members", nil, &ms)
	for _, m := range ms.Members {
		if m.Session != "" {
			worker = m.Session
		}
	}
	if worker == "" {
		t.Fatalf("no agent in room: %+v", ms)
	}
	if code, _ := a.send("web", room, api.Send{Text: "@Mio look FASTSTREAM"}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	a.waitSaid("web", room, "That is all of it.")
	// An agent of a channel not shared, and one in none.
	var made satori.Channel
	a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "hall"}, "_data": map[string]any{"cwd": atHost(a.work)}}, &made)
	a.want(200, "web", "POST", "/v1/internal/channels/"+made.ID+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "Rio"}, nil)
	hidden := ""
	a.want(200, "web", "GET", "/v1/internal/channels/"+made.ID+"/members", nil, &ms)
	for _, m := range ms.Members {
		if m.Session != "" {
			hidden = m.Session
		}
	}
	lone := a.create(200, "socket", api.NewSession{Cwd: atHost(a.work)})

	rec := node + "/" + worker
	var page satori.BidiList[satori.Message]
	b.wantSat(200, "web", "internal/block.list", map[string]any{"channel_id": rec}, &page)
	call := slices.IndexFunc(page.Data, func(m satori.Message) bool { return strings.Contains(m.Content, "useFlip") })
	if call < 0 || page.XData == nil || page.XData.End == 0 {
		t.Fatalf("its record at B: %+v", page)
	}
	for _, m := range page.Data {
		if m.Channel == nil || m.Channel.ID != rec || m.User != nil && !strings.HasPrefix(m.User.ID, node+"/") && m.User.ID != b.s.personID(b.s.meID()) && m.User.ID != string(api.AgentClaude) {
			t.Fatalf("its ids at B: %+v %+v", m.Channel, m.User)
		}
	}
	var one satori.Message
	b.wantSat(200, "web", "internal/block.get", map[string]any{"channel_id": rec, "message_id": page.Data[call].ID}, &one)
	if one.ID != page.Data[call].ID || one.Channel == nil || one.Channel.ID != rec {
		t.Fatalf("a block at B: %+v", one)
	}
	b.wantSat(200, "web", "internal/block.list", map[string]any{"channel_id": rec, "next": "0", "direction": "after"}, nil)
	// None other.
	for _, id := range []string{hidden, lone, room} {
		b.wantSat(422, "web", "internal/block.list", map[string]any{"channel_id": node + "/" + id}, nil)
		b.wantSat(422, "web", "internal/block.get", map[string]any{"channel_id": node + "/" + id, "message_id": "0"}, nil)
	}
	// Its outline as here.
	b.wantSat(200, "web", "internal/block.outline", map[string]any{"channel_id": rec}, nil)
}

// An agent of a channel another Iridium shares, read here as one of this one's is (docs/link.md
// "谁"; kumo, 2026-12-08: 远端和本地一样): its state at GET internal/sessions/{<node>/<session>},
// what a guest of the channel sees of it (its model, effort, lamp, context; no asks, queue or
// place), its quota at …/quota; any other session of that Iridium's none.
func TestLinkRemoteAgentState(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	node, room, _ := remoteRoom(t, a, b)
	a.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "Mio"}, nil)
	worker := ""
	var ms api.ChannelMembers
	a.want(200, "web", "GET", "/v1/internal/channels/"+room+"/members", nil, &ms)
	for _, m := range ms.Members {
		if m.Session != "" {
			worker = m.Session
		}
	}
	if worker == "" {
		t.Fatalf("no agent in room: %+v", ms)
	}
	var there api.SessionState
	a.want(200, "web", "GET", "/v1/internal/sessions/"+worker, nil, &there)
	lone := a.create(200, "socket", api.NewSession{Cwd: atHost(a.work)})

	rec := node + "/" + worker
	var st api.SessionState
	b.want(200, "web", "GET", "/v1/internal/sessions/"+url.PathEscape(rec), nil, &st)
	if st.ID != rec || st.Node != node || st.Agent != there.Agent || st.AgentName != "Mio" || st.Status == "" || len(st.Efforts) == 0 || st.Cwd != "" || st.Computer != "" {
		t.Fatalf("its state at B: %+v\nthere: %+v", st, there)
	}
	if len(st.Asks) != 0 || len(st.Queue) != 0 || len(st.Tasks) != 0 || st.Tail != nil {
		t.Fatalf("its state at B says more than a guest sees: %+v", st)
	}
	b.want(200, "web", "GET", "/v1/internal/sessions/"+url.PathEscape(rec)+"/quota", nil, nil)
	// None other of A's; what is done to it, done there (TestLinkRemoteActs).
	b.want(422, "web", "GET", "/v1/internal/sessions/"+url.PathEscape(node+"/"+lone), nil, nil)
	b.want(422, "web", "GET", "/v1/internal/sessions/"+url.PathEscape(node+"/"+lone)+"/quota", nil, nil)
	if code := b.do("web", "POST", "/v1/internal/sessions/"+url.PathEscape(node+"/"+lone)+"/stop", nil, nil); code < 400 {
		t.Fatalf("an agent of no channel shared stopped from B: %d", code)
	}
	if code := a.do("web", "GET", "/v1/internal/sessions/"+worker, nil, nil); code != 200 {
		t.Fatalf("A reads its own: %d", code)
	}
}
