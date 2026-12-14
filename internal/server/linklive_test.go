package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
)

// A turn of A's agent in A's channel streams at B as a channel of B's own does (docs/link.md
// "边写边显示"): B's link takes A's messages live; B's page has the message as it is written, its
// ids B's (its author "<node>/agent:<session>", of that node), then whole with its work; an app of
// B's that takes messages whole has it once, whole, its work left out; it is counted once.
func TestLinkRemoteLive(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	node, room, _ := remoteRoom(t, a, b)
	here := node + "/" + room
	a.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "Mio"}, nil)
	var ms api.ChannelMembers
	a.want(200, "web", "GET", "/v1/internal/channels/"+room+"/members", nil, &ms)
	worker := ""
	for _, m := range ms.Members {
		if m.Session != "" {
			worker = m.Session
		}
	}
	if worker == "" {
		t.Fatalf("no agent in room: %+v", ms)
	}
	page, app := follow(t, b, true), followEvents(t, b)
	const turn = "t-live"
	if _, err := a.s.route.Add(route.Call{Session: worker, Turn: turn, Channel: room, Seq: 1, Input: "in-1"}); err != nil {
		t.Fatal(err)
	}
	note := func(n session.Notice) { n.Session, n.Turn = worker, turn; a.s.relay.Notice(n) }
	note(session.Notice{Kind: session.NoticeTurnStart})
	note(session.Notice{Kind: session.NoticeWriting, Text: "Hello"})

	// As it is written, at B's page.
	var seq string
	writing := func(e satori.Event) bool {
		d, _ := e.Message.Data.(map[string]any)
		w, _ := d["writing"].(bool)
		return w
	}
	for deadline := time.After(15 * time.Second); seq == ""; {
		select {
		case e := <-page:
			if e.Message == nil || e.Channel == nil || e.Channel.ID != here || !writing(e) {
				continue
			}
			if u := e.Message.User; u == nil || u.ID != node+"/agent:"+worker || u.XData == nil || u.XData.Node != node {
				t.Fatalf("its author at B: %+v", u)
			}
			if !strings.Contains(e.Message.Content, "Hello") {
				t.Fatalf("written so far: %q", e.Message.Content)
			}
			seq = e.Message.ID
		case <-deadline:
			t.Fatal("nothing written at B's page")
		}
	}
	note(session.Notice{Kind: session.NoticeWriting, Text: " there"})
	note(session.Notice{Kind: session.NoticeMessage, Text: "Hello there"})
	note(session.Notice{Kind: session.NoticeTurnEnd})

	// Whole, at B's page: updated, not written any more.
	for deadline := time.After(15 * time.Second); ; {
		select {
		case e := <-page:
			if e.Message == nil || e.Message.ID != seq || e.Type != "message-updated" || writing(e) || !strings.HasPrefix(e.Message.Content, "Hello there") {
				continue
			}
		case <-deadline:
			t.Fatal("never whole at B's page")
		}
		break
	}
	// To an app: once, made whole; nothing as it was written, no work.
	time.Sleep(500 * time.Millisecond)
	var told []satori.Event
	for len(app) > 0 {
		if e := <-app; e.Message != nil && e.Message.ID == seq {
			told = append(told, e)
		}
	}
	if len(told) != 1 || told[0].Type != "message-created" || told[0].Message.Content != "Hello there" {
		t.Fatalf("told an app: %+v", told)
	}
	// Counted once.
	if u, ok := b.s.remoteUnread(node, here, mustSeq(t, seq)-1, nil); !ok || u.N != 1 || u.End != mustSeq(t, seq) {
		t.Fatalf("unread: %+v %v", u, ok)
	}
}

// A person at B can answer A's permission prompt directly from its first live event.
func TestLinkRemoteLiveAsk(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	node, room, _ := remoteRoom(t, a, b)
	here := node + "/" + room
	a.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "Mio"}, nil)
	worker := a.agentOf(room)
	page := follow(t, b, true)
	b.wantSat(200, "web", "message.create", map[string]string{"channel_id": here, "content": "@Mio please ASK"}, nil)
	for deadline := time.After(10 * time.Second); ; {
		select {
		case ev, ok := <-page:
			if !ok {
				t.Fatal("event stream closed")
			}
			if ev.Type != "message-created" || ev.Channel == nil || ev.Channel.ID != here || ev.Message == nil {
				continue
			}
			data, _ := ev.Message.Data.(map[string]any)
			if data["kind"] != "ask" {
				continue
			}
			raw, err := json.Marshal(data["ask"])
			if err != nil {
				t.Fatal(err)
			}
			var ask api.Ask
			if err := json.Unmarshal(raw, &ask); err != nil {
				t.Fatal(err)
			}
			want := session.AskCardID(worker, ask.RequestID)
			if ask.RequestID == "" || ask.Card == nil || ask.Card.ID != want || data["card"] != want {
				t.Fatalf("forwarded ask: %+v, message card %v", ask, data["card"])
			}
			b.wantSat(200, "web", "internal/button", map[string]string{"channel_id": here, "id": ask.Card.ID, "option": session.OptionAllow}, nil)
			if msg, ok := a.s.ch.ByRef(room, want); !ok || msg.D.Answer == nil || msg.D.Answer.Option != session.OptionAllow {
				t.Fatalf("answer recorded at A: %+v", msg.D.Answer)
			}
			return
		case <-deadline:
			t.Fatal("no live ask in the remote channel")
		}
	}
}

// A group renamed or moved at A, or a channel of it renamed, reaches B as it is done
// (docs/link.md "改名"): guild-updated, channel-updated, their ids B's, what B knows of A's groups
// brought up to date; a group A does not share with B, nothing.
func TestLinkRemoteGuildEvents(t *testing.T) {
	t.Parallel()
	b, a := start(t), startWith(t, withStartedDiscover(t))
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
	a.s.st.Assign(made.ID, g, true)
	link := a.s.links.List()[0]
	a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+link.ID, api.ServerLinkPatch{Groups: &[]int64{g}}, nil)
	here, gHere, hHere := node+"/"+made.ID, fmt.Sprint(node, "/", g), fmt.Sprint(node, "/", h)
	// What B knows of A's groups: read once.
	var gl satori.List[satori.Guild]
	b.wantSat(200, "web", "guild.list", nil, &gl)
	page := follow(t, b, true)
	await := func(what string, ok func(e satori.Event) bool) satori.Event {
		t.Helper()
		for deadline := time.After(15 * time.Second); ; {
			select {
			case e := <-page:
				if e.Type == "guild-added" || e.Type == "guild-updated" || e.Type == "guild-removed" {
					if e.Guild != nil && e.Guild.ID == hHere {
						t.Fatalf("a group not shared, told: %+v", e)
					}
				}
				if ok(e) {
					return e
				}
			case <-deadline:
				t.Fatalf("no %s at B", what)
			}
		}
	}
	renamed := func(id, name string) func(e satori.Event) bool {
		return func(e satori.Event) bool {
			return strings.HasPrefix(e.Type, "guild-") && e.Guild != nil && e.Guild.ID == id && e.Guild.Name == name
		}
	}
	a.want(200, "web", "PATCH", fmt.Sprint("/v1/internal/guilds/", h), api.GuildPatch{Name: ptr("h1")}, nil)
	a.want(200, "web", "PATCH", fmt.Sprint("/v1/internal/guilds/", g), api.GuildPatch{Name: ptr("g1")}, nil)
	await("g1", renamed(gHere, "g1"))
	a.want(200, "web", "PATCH", fmt.Sprint("/v1/internal/guilds/", g), api.GuildPatch{Name: ptr("g2")}, nil)
	e := await("g2", renamed(gHere, "g2"))
	if e.Type != "guild-updated" || e.Guild.Data == nil || e.Guild.Data.Node != node || e.Guild.Data.Path != "" {
		t.Fatalf("renamed at B: %s %+v", e.Type, e.Guild.Data)
	}
	var known []satori.Guild
	b.s.remotes.update(b.s, node, func(n *remoteNode) { known = slices.Clone(n.Guilds) })
	if i := slices.IndexFunc(known, func(x satori.Guild) bool { return x.ID == gHere }); i < 0 || known[i].Name != "g2" {
		t.Fatalf("known at B: %+v", known)
	}
	_, _, image := attachedFiles(t, a.work)
	a.want(200, "web", "PUT", fmt.Sprint("/v1/internal/guilds/", g, "/avatar"), map[string]string{"avatar": base64.StdEncoding.EncodeToString(image)}, nil)
	face := await("guild avatar", func(e satori.Event) bool {
		return e.Type == "guild-updated" && e.Guild != nil && e.Guild.ID == gHere && e.Guild.Avatar != ""
	}).Guild
	if face.Data == nil || face.Avatar != face.Data.Avatar || !strings.HasPrefix(face.Avatar, "/v1/internal/nodes/") {
		t.Fatalf("remote guild avatar: %+v", face)
	}
	b.want(200, "web", "GET", face.Avatar, nil, nil)
	// Its channel renamed: channel-updated, by its id at B.
	a.wantSat(200, "web", "channel.update", map[string]any{"channel_id": made.ID, "data": map[string]any{"name": "hall"}}, nil)
	await("channel-updated", func(e satori.Event) bool {
		return e.Type == "channel-updated" && e.Channel != nil && e.Channel.ID == here && e.Channel.Name == "hall"
	})
}

// withStartedDiscover is withDiscover, running: what it finds told as it changes (the hub's
// "guilds" among it).
func withStartedDiscover(t *testing.T) func(*Server, config.Config, string) {
	return func(s *Server, cfg config.Config, _ string) {
		empty := t.TempDir()
		x := discover.New(discover.Options{ClaudeDir: cfg.ClaudeHome, CodexHome: empty, PiSessions: empty, DshHome: empty, Store: s.st, Hub: s.hub, Procs: discover.ProcFS{Root: empty}, Logf: t.Logf, Settle: 10 * time.Millisecond})
		if err := x.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(x.Close)
		s.Discover = x
	}
}
