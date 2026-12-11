package server

import (
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A person speaks while the agent is writing its reply, and the words join its turn (kumo,
// 2026-12-06, #1379: the reply stopped at its first words, the next ones came minutes later,
// two of them twice). Each reply is said once, whole, where it was written: the first above
// the words said meanwhile, the second below them; none is left being written.
func TestReplyInterjectedWhileWriting(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{
		Cwd: atHost(l.work),
		Members: &api.ChannelSetup{
			Agents: []api.NewMember{{Agent: api.AgentClaude, Nick: "worker", On: onFrom("*")}},
		},
	})
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	var worker string
	for _, m := range ms.Members {
		if m.Session != "" {
			worker = m.Session
		}
	}
	if worker == "" {
		t.Fatalf("no worker: %+v", ms)
	}
	const turn = "t-interject"
	if _, err := l.s.route.Add(route.Call{Session: worker, Turn: turn, Channel: ch, Seq: 1, Input: "in-1"}); err != nil {
		t.Fatal(err)
	}
	note := func(n session.Notice) { n.Session, n.Turn = worker, turn; l.s.relay.Notice(n) }
	note(session.Notice{Kind: session.NoticeTurnStart})
	note(session.Notice{Kind: session.NoticeWriting, Text: "不建议整"})
	agentRows := func() (above, below []channel.Message, steerSeq int64) {
		rows, _ := l.s.ch.List(ch, 0, -1, 100)
		for _, m := range rows {
			if m.Author == l.s.personID("kumo") && m.Text == "还是说能隔离？" {
				steerSeq = m.Seq
				continue
			}
			if m.Author != ident.AgentOf(l.s.self, worker) || m.Kind != channel.KindSaid {
				continue
			}
			if steerSeq == 0 {
				above = append(above, m)
			} else {
				below = append(below, m)
			}
		}
		return
	}
	waitCond := func(desc string, fn func() bool) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
			if fn() {
				return
			}
		}
		above, below, _ := agentRows()
		t.Fatalf("timed out waiting for %s: above %+v, below %+v", desc, above, below)
	}
	waitCond("the reply shown as it is written", func() bool {
		above, _, _ := agentRows()
		return len(above) == 1 && above[0].D.Writing
	})
	// A person speaks meanwhile; it is given to the agent and joins its turn.
	steer, _, err := l.s.ch.Say(channel.Message{
		ChannelMessage: store.ChannelMessage{Channel: ch, Author: l.s.personID("kumo"), Kind: channel.KindUser, Text: "还是说能隔离？"},
	})
	if err != nil {
		t.Fatal(err)
	}
	const in2 = "in-2"
	if _, err := l.s.route.Add(route.Call{Session: worker, Turn: turn, Channel: ch, Seq: steer.Seq, Input: in2}); err != nil {
		t.Fatal(err)
	}
	note(session.Notice{Kind: session.NoticeWriting, Text: "个隔离。"})
	note(session.Notice{Kind: session.NoticeMessage, Text: "不建议整个隔离。"})
	note(session.Notice{Kind: session.NoticeUserRecorded, Text: in2, Before: 400, After: 480})
	note(session.Notice{Kind: session.NoticeWriting, Text: "能隔离。"})
	note(session.Notice{Kind: session.NoticeMessage, Text: "能隔离。"})
	note(session.Notice{Kind: session.NoticeTurnEnd})
	waitCond("each reply once, whole, on its side of the words said meanwhile", func() bool {
		above, below, _ := agentRows()
		return len(above) == 1 && above[0].Text == "不建议整个隔离。" && !above[0].D.Writing &&
			len(below) == 1 && below[0].Text == "能隔离。" && !below[0].D.Writing
	})
	// And no more of them after a while: nothing said twice.
	time.Sleep(300 * time.Millisecond)
	if above, below, _ := agentRows(); len(above) != 1 || len(below) != 1 {
		t.Fatalf("said twice: above %+v, below %+v", above, below)
	}
}
