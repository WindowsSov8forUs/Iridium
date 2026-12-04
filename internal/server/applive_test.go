package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// An app's login writes a message live (docs/link.md "实时"): a message of the channel from its
// first words, changed as it grows, with the work it carries; sent once whole, the same message,
// to the agent it names; its work may change after. One of no words and no work is taken away.
func TestAppWritesLive(t *testing.T) {
	t.Parallel()
	l := start(t)
	var room0 satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": l.work}}, &room0)
	room := room0.ID
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	agent, nick := ms.Members[len(ms.Members)-1].Session, ms.Members[len(ms.Members)-1].Nick
	var bot api.Token
	l.want(200, "socket", "POST", "/v1/internal/apps", api.NewApp{Name: "bot"}, &bot)
	l.nameIn(room, bot.App.ID)
	type row struct {
		id, content string
		d           satori.LogData
	}
	rows := func() []row {
		t.Helper()
		var page satori.BidiList[satori.Message]
		l.wantSat(200, "socket", "message.list", map[string]any{"channel_id": room, "limit": 200}, &page)
		var out []row
		for _, m := range page.Data {
			var d satori.LogData
			if raw, err := json.Marshal(m.Data); err == nil {
				_ = json.Unmarshal(raw, &d)
			}
			out = append(out, row{m.ID, m.Content, d})
		}
		return out
	}
	one := func(id string) row {
		t.Helper()
		for _, r := range rows() {
			if r.id == id {
				return r
			}
		}
		t.Fatalf("no message %s: %+v", id, rows())
		return row{}
	}

	// A person's page may not: the mark is an app's login's.
	if code := l.sat("web", "message.create", map[string]any{"channel_id": room, "content": "x", "_data": map[string]any{"writing": true}}, nil); code != 400 {
		t.Errorf("a page writes live: %d", code)
	}
	// It begins: a message, being written; the agent it names is not given it yet.
	var made []satori.Message
	l.wantSat(200, bot.Token, "message.create", map[string]any{"channel_id": room, "content": "@" + nick + " hel", "_data": map[string]any{"writing": true}}, &made)
	if len(made) != 1 || made[0].ID == "" {
		t.Fatalf("made: %+v", made)
	}
	id := made[0].ID
	if r := one(id); !r.d.Writing || !strings.Contains(r.content, "hel") {
		t.Fatalf("begun: %+v", r)
	}
	// It grows, and carries work.
	l.wantSat(200, bot.Token, "message.update", map[string]any{"channel_id": room, "message_id": id,
		"content": "@" + nick + ` hello<iridium:work steps="2" running="true" tool="Bash" from="77"/>`, "_data": map[string]any{"writing": true}}, nil)
	if r := one(id); !r.d.Writing || !strings.Contains(r.content, `steps="2"`) || !strings.Contains(r.content, `tool="Bash"`) || strings.Contains(r.content, `from="77"`) {
		t.Fatalf("grown: %+v", r)
	}
	var st api.SessionState
	l.want(200, "web", "GET", "/v1/internal/sessions/"+agent, nil, &st)
	if st.Status != api.StatusIdle || len(st.Queue) != 0 {
		t.Fatalf("the agent was given words still being written: %+v", st.Session)
	}
	// Whole: sent, the same message; the agent answers.
	l.wantSat(200, bot.Token, "message.update", map[string]any{"channel_id": room, "message_id": id,
		"content": "@" + nick + ` hello there<iridium:work steps="2" running="true" tool="Bash" from="77"/>`}, nil)
	l.waitSaid("web", room, "ok:", "hello there")
	l.idle(agent)
	r := one(id)
	if r.d.Writing || !strings.Contains(r.content, "hello there") || !strings.Contains(r.content, `steps="2"`) || r.d.Kind != "user" {
		t.Fatalf("sent: %+v", r)
	}
	n := 0
	for _, x := range rows() {
		if strings.Contains(x.content, "hello there") && x.d.Kind == "user" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("said %d times: %+v", n, rows())
	}
	// Its work goes on, and ends.
	l.wantSat(200, bot.Token, "message.update", map[string]any{"channel_id": room, "message_id": id,
		"content": "@" + nick + ` hello there<iridium:work steps="5" tool="Read" ms="900" from="77"/>`}, nil)
	if r := one(id); !strings.Contains(r.content, `steps="5"`) || strings.Contains(r.content, "running") || r.d.Edited != 0 {
		t.Fatalf("work done: %+v", r)
	}
	// Other words for it are an edit, as anyone's own.
	l.wantSat(200, bot.Token, "message.update", map[string]any{"channel_id": room, "message_id": id, "content": "other words"}, nil)
	if r := one(id); !strings.Contains(r.content, "other words") || r.d.Edited == 0 {
		t.Fatalf("edited: %+v", r)
	}

	// One of no words: at work, then nothing said and nothing done: taken away.
	made = nil
	l.wantSat(200, bot.Token, "message.create", map[string]any{"channel_id": room, "content": `<iridium:work steps="0" running="true"/>`, "_data": map[string]any{"writing": true}}, &made)
	if len(made) != 1 {
		t.Fatalf("made: %+v", made)
	}
	if r := one(made[0].ID); !r.d.Writing || !strings.Contains(r.content, "running") {
		t.Fatalf("at work: %+v", r)
	}
	l.wantSat(200, bot.Token, "message.update", map[string]any{"channel_id": room, "message_id": made[0].ID, "content": ""}, nil)
	for _, x := range rows() {
		if x.id == made[0].ID {
			t.Fatalf("not taken away: %+v", x)
		}
	}
	// One of no words that did something stays, its work done.
	made = nil
	l.wantSat(200, bot.Token, "message.create", map[string]any{"channel_id": room, "content": `<iridium:work steps="1" running="true" tool="Bash"/>`, "_data": map[string]any{"writing": true}}, &made)
	l.wantSat(200, bot.Token, "message.update", map[string]any{"channel_id": room, "message_id": made[0].ID, "content": `<iridium:work steps="3" running="true" tool="Bash"/>`}, nil)
	if r := one(made[0].ID); r.d.Writing || !strings.Contains(r.content, `steps="3"`) || strings.Contains(r.content, "running") {
		t.Fatalf("work alone: %+v", r)
	}
}
