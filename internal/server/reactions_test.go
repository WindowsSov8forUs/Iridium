package server

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
)

// Reactions wake the agents that receive their author (docs/channels.md "表情"): the channel's
// first agent, woken by its maker, gets the line as a channel's turn; with another agent, one
// subscribed to the reacting agent gets it as a message quoting the one reacted to, the reacting
// agent nothing. A message taken back is gone for everyone (an agent is not told: kumo,
// 2026-12-06, docs/inputs.md).
func TestReactionsAndRecall(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	firstTag := "@" + l.s.ch.ShownIn(ch, first) + " "

	l.wantSat(200, "web", "reaction.create", map[string]any{"channel_id": ch, "message_id": "1", "emoji": "👍"}, nil)
	l.waitSaid("web", ch, firstTag, "ok: 👍")

	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "guest"}, &ms)
	guest := ms.Members[len(ms.Members)-1].Session
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, guest), map[string]any{"on": onFrom(ident.AgentOf(l.s.self, first))}, nil)
	l.wantSat(200, "agent-in:"+first, "reaction.create", map[string]any{"channel_id": ch, "message_id": "1", "emoji": "🎉"}, nil)
	l.waitSaid("web", ch, "@guest ", "ok: 🎉")

	_, sr := l.send("web", ch, api.Send{Text: "secret plan"})
	l.waitSaid("web", ch, firstTag, fmt.Sprintf("ok: #%d: secret plan", sr.Seq))
	l.wantSat(200, "web", "message.delete", map[string]any{"channel_id": ch, "message_id": fmt.Sprint(sr.Seq)}, nil)
	all := l.waitSaid("web", ch, "event:", "撤回了一条消息")
	for _, m := range all {
		if strings.HasPrefix(m, fmt.Sprintf("%d ", sr.Seq)) {
			t.Errorf("still there: %s", m)
		}
	}
	l.wantSat(422, "web", "reaction.create", map[string]any{"channel_id": ch, "message_id": fmt.Sprint(sr.Seq), "emoji": "👍"}, nil)
	_, next := l.send("web", ch, api.Send{Text: "and now"})
	l.waitSaid("web", ch, firstTag, fmt.Sprintf("ok: #%d: and now", next.Seq))
}

// A person changes their own message once it was said (message.update; kumo 2026-12-01: 编辑):
// for everyone, marked edited; not another's. An agent given it before is not told (kumo,
// 2026-12-06, docs/inputs.md).
func TestEditOwnMessage(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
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
}
