package server

import (
	"fmt"
	"net/url"
	"slices"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/store"
)

type recordsPage struct {
	Data []struct {
		ID   string `json:"id"`
		Data struct {
			Marked bool   `json:"marked"`
			Chosen string `json:"chosen"`
		} `json:"_data"`
	} `json:"data"`
	Next  string `json:"next"`
	Data_ struct {
		Count *int `json:"count"`
	} `json:"_data"`
}

// A channel's log narrowed (docs/channels.md "聊天记录"): by what each message has and is, all of it
// together, counted, paged; the marks a person's own.
func TestRecordsNarrowed(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "see https://example.com"})
	l.waitReply("web", ch, "ok: see")
	var me api.Me
	l.want(200, "web", "GET", "/v1/internal/me", nil, &me)
	agent := l.agentOf(ch)
	say := func(text string, d channel.Data) int64 {
		t.Helper()
		d.Session = agent
		m, _, err := l.s.ch.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: ident.AgentOf(l.s.self, agent), Kind: channel.KindSaid, Text: text}, D: d})
		if err != nil {
			t.Fatal(err)
		}
		return m.Seq
	}
	wait := &channel.WaitNote{Text: "pick", Targets: []channel.WaitWho{{ID: me.ID, Name: "me", Kind: "person"}}}
	old := say("an old question", channel.Data{Final: true, Wait: wait})
	_, spoke := l.send("web", ch, api.Send{Text: "never mind"})
	l.waitReply("web", ch, "ok: never mind")
	pic := say("a picture", channel.Data{Final: true, Files: []api.FileRef{{Ref: "r1", Name: "a.png", Kind: api.FileKindImage}}})
	edit := say("on the way", channel.Data{Work: &channel.Work{Steps: 2, Tool: "Bash", Tools: "Edit Bash"}})
	ask := say("which one?", channel.Data{Final: true, Wait: wait, Buttons: []channel.Button{{Type: "send", Label: "A"}}})

	list := func(data map[string]any, more ...any) (p recordsPage, ids []int64) {
		t.Helper()
		body := map[string]any{"channel_id": ch, "_data": data}
		for i := 0; i+1 < len(more); i += 2 {
			body[more[i].(string)] = more[i+1]
		}
		l.wantSat(200, "web", "message.list", body, &p)
		for _, m := range p.Data {
			var n int64
			fmt.Sscan(m.ID, &n)
			ids = append(ids, n)
		}
		return p, ids
	}
	has := func(what string, data map[string]any, want ...int64) {
		t.Helper()
		data["count"] = true
		p, ids := list(data)
		if !slices.Equal(ids, want) || p.Data_.Count == nil || *p.Data_.Count != len(want) {
			t.Errorf("%s: %v (count %v), want %v", what, ids, p.Data_.Count, want)
		}
	}
	has("pictures", map[string]any{"has": []string{"image"}}, pic)
	has("pictures or changes", map[string]any{"has": []string{"image", "change"}}, pic, edit)
	has("changes that are a last reply", map[string]any{"has": []string{"change"}, "is": []string{"reply"}})
	has("links", map[string]any{"has": []string{"link"}, "by": []string{me.ID}}, 1)
	// The older question is over: its person spoke since.
	has("waiting", map[string]any{"is": []string{"wait"}}, ask)
	if _, ids := list(map[string]any{"by": []string{me.ID, ident.AgentOf(l.s.self, agent)}, "is": []string{"said"}}); !slices.Contains(ids, old) || !slices.Contains(ids, spoke.Seq) {
		t.Errorf("either of two: %v", ids)
	}
	// Paged from the newest back.
	p, ids := list(map[string]any{"is": []string{"reply"}}, "limit", 1)
	if !slices.Equal(ids, []int64{ask}) || p.Next == "" {
		t.Fatalf("first page: %v next %q", ids, p.Next)
	}
	if _, ids = list(map[string]any{"is": []string{"reply"}}, "limit", 1, "next", p.Next); !slices.Equal(ids, []int64{pic}) {
		t.Errorf("second page: %v", ids)
	}
	l.wantSat(400, "web", "message.list", map[string]any{"channel_id": ch, "_data": map[string]any{"has": []string{"gif"}}}, nil)

	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": fmt.Sprintf(`<choice of="%d"/>A`, ask)}, nil)
	has("waiting no more", map[string]any{"is": []string{"wait"}})
	has("chosen", map[string]any{"is": []string{"chosen"}}, ask)
	if p, _ := list(map[string]any{"is": []string{"chosen"}}); p.Data[0].Data.Chosen != "A" {
		t.Errorf("what was chosen: %+v", p.Data)
	}

	mark := func(code int, as, method string, n int64) {
		t.Helper()
		l.want(code, as, method, fmt.Sprintf("/v1/internal/channels/%s/marks/%d", ch, n), nil, nil)
	}
	mark(200, "web", "PUT", pic)
	mark(422, "web", "PUT", 9999)
	mark(403, "agent-in:"+agent, "PUT", pic)
	has("marked", map[string]any{"is": []string{"marked"}}, pic)
	if p, _ := list(map[string]any{"has": []string{"image"}}); !p.Data[0].Data.Marked {
		t.Error("not said to be marked")
	}
	// What is taken back is in no list any more; what is written again, in those of what it is now.
	said := say("nothing of note", channel.Data{Final: true})
	has("no file", map[string]any{"has": []string{"file"}})
	if err := l.s.ch.Edit(ch, said, "https://example.org"); err != nil {
		t.Fatal(err)
	}
	has("a link now", map[string]any{"has": []string{"link"}, "by": []string{ident.AgentOf(l.s.self, agent)}}, 2, said)
	if _, err := l.s.ch.Recall(ch, said, me.ID); err != nil {
		t.Fatal(err)
	}
	has("no link any more", map[string]any{"has": []string{"link"}, "by": []string{ident.AgentOf(l.s.self, agent)}}, 2)
	mark(200, "web", "DELETE", pic)
	has("marked no more", map[string]any{"is": []string{"marked"}})
}

// Another Iridium's channel: narrowed and marked there, as its person there.
func TestLinkRemoteRecords(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	node, room, _ := remoteRoom(t, a, b)
	here := node + "/" + room
	var sent []satori.Message
	a.wantSat(200, "web", "message.create", map[string]any{"channel_id": room, "content": "mark me"}, &sent)
	b.want(200, "web", "PUT", "/v1/internal/channels/"+url.PathEscape(here)+"/marks/"+sent[0].ID, nil, nil)
	marked := func(l *live, ch string) int {
		t.Helper()
		var p recordsPage
		l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch, "_data": map[string]any{"is": []string{"marked"}, "count": true}}, &p)
		return *p.Data_.Count
	}
	if n := marked(b, here); n != 1 {
		t.Errorf("B's mark: %d", n)
	}
	if n := marked(a, room); n != 0 {
		t.Errorf("B's mark is A's too: %d", n)
	}
}
