package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
)

// Reactions wake the agents that receive their author (docs/channels.md "表情"): the channel's
// first agent, woken by its maker, gets the line as a channel's turn; with another agent, one
// subscribed to the reacting agent gets the line and the channel's context, the reacting agent
// nothing. A message taken back is gone for everyone, and the agent it was given is told its
// number the next time it is called.
func TestReactionsAndRecall(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)

	l.wantSat(200, "web", "reaction.create", map[string]any{"channel_id": ch, "message_id": "1", "emoji": "👍"}, nil)
	l.waitSaid("web", ch, "@claude ", "ok: #1 [", "reacted 👍 to: first]")

	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "guest"}, &ms)
	guest := ms.Members[len(ms.Members)-1].Session
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+guest, map[string]any{"on": onFrom("agent:" + first)}, nil)
	l.wantSat(200, "agent-in:"+first, "reaction.create", map[string]any{"channel_id": ch, "message_id": "1", "emoji": "🎉"}, nil)
	l.waitSaid("web", ch, "@guest ", "reacted 🎉 to: first]", "channel-context")

	_, sr := l.send("web", ch, api.Send{Text: "secret plan"})
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: secret plan", sr.Seq))
	l.wantSat(200, "web", "message.delete", map[string]any{"channel_id": ch, "message_id": fmt.Sprint(sr.Seq)}, nil)
	all := l.waitSaid("web", ch, "iridium", "撤回了一条消息")
	for _, m := range all {
		if strings.HasPrefix(m, fmt.Sprintf("%d ", sr.Seq)) {
			t.Errorf("still there: %s", m)
		}
	}
	l.wantSat(422, "web", "reaction.create", map[string]any{"channel_id": ch, "message_id": fmt.Sprint(sr.Seq), "emoji": "👍"}, nil)
	_, next := l.send("web", ch, api.Send{Text: "and now"})
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: and now", next.Seq))
	// Told that it is gone, with what it was next given: that, or what the guest said before it
	// (each wakes the other here), so looked for in what it was given, not in one answer of its
	// (three runs in ten had it told a turn before "and now", and failed).
	told := 0
	rows, err := l.s.st.Injections(first, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range rows {
		var rec assemble.Record
		if json.Unmarshal([]byte(in.Record), &rec) != nil {
			continue
		}
		for _, p := range rec.Parts {
			if strings.HasSuffix(p.Source, "channel.context.recalled") && p.Values["seqs"] == fmt.Sprintf("#%d", sr.Seq) {
				told++
			}
		}
	}
	if told != 1 {
		t.Errorf("told %d times that #%d is gone, want once", told, sr.Seq)
	}
}

// A person changes their own message once it was said (message.update; kumo 2026-12-01: 编辑):
// for everyone, marked edited; not another's; the agent given it before is told how it reads now
// with what it is next given, once.
func TestEditOwnMessage(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	// Two agents: what is said is given with the channel's context (as TestReactionsAndRecall).
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "guest"}, &ms)
	_, sr := l.send("web", ch, api.Send{Text: "meet at 3"})
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: meet at 3", sr.Seq))

	id := fmt.Sprint(sr.Seq)
	l.wantSat(200, "web", "message.update", map[string]any{"channel_id": ch, "message_id": id, "_data": map[string]any{"text": "meet at 4"}}, nil)
	var m struct {
		Content string `json:"content"`
		Data    struct {
			Edited int64 `json:"edited"`
		} `json:"_data"`
	}
	l.wantSat(200, "web", "message.get", map[string]any{"channel_id": ch, "message_id": id}, &m)
	if !strings.Contains(m.Content, "meet at 4") || m.Data.Edited == 0 {
		t.Fatalf("not changed: %+v", m)
	}
	// Not another's: an agent's ir is no person, and the message is not its.
	l.wantSat(422, "agent-in:"+first, "message.update", map[string]any{"channel_id": ch, "message_id": id, "_data": map[string]any{"text": "meet at 5"}}, nil)

	_, next := l.send("web", ch, api.Send{Text: "and now"})
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: and now", next.Seq))
	told := 0
	rows, err := l.s.st.Injections(first, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range rows {
		var rec assemble.Record
		if json.Unmarshal([]byte(in.Record), &rec) != nil {
			continue
		}
		for _, p := range rec.Parts {
			if strings.HasSuffix(p.Source, "channel.context.edited") && p.Values["seq"] == id {
				told++
				if !strings.Contains(rec.Text, "#"+id+" now reads: meet at 4\n") {
					t.Errorf("told without its words now: %s", rec.Text)
				}
			}
		}
	}
	if told != 1 {
		t.Errorf("told %d times that #%s changed, want once", told, id)
	}
}
