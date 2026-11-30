package server

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/session"
)

// TestChannelCallWaitsForItsTurn's second half with the end of the quota turn held back: the
// next message is given as that turn is over, its end not yet told.
func TestQuotaTurnEndHeld(t *testing.T) {
	t.Parallel()
	var held atomic.Value
	held.Store("")
	var armed atomic.Bool
	at, hold := make(chan struct{}, 1), make(chan struct{})
	s, cfg, work := setupWith(t, func(o *session.Options) {
		o.OnEvent = func(id string, e agent.Event) {
			if _, end := e.(agent.TurnEnd); end && id == held.Load() && armed.CompareAndSwap(true, false) {
				at <- struct{}{}
				<-hold
			}
		}
	})
	l := serveLive(t, s, cfg, work, nil)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	second := ms.Members[len(ms.Members)-1].Session
	l.idle(second)
	held.Store(second)
	armed.Store(true)
	if code, _ := l.send("web", second, api.Send{Text: "more of its own QUOTA"}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	select {
	case <-at:
	case <-time.After(10 * time.Second):
		t.Fatal("no end")
	}
	code, r := l.send("web", ch, api.Send{Text: "@claude2 once it is back"})
	close(hold)
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	l.waitSaid("web", ch, " @claude2 ", fmt.Sprintf("ok: #%d: @claude2 once it is back", r.Seq))
	for _, m := range l.said("web", ch) {
		if strings.Contains(m, "hit your limit") || strings.Contains(m, "more of its own") {
			t.Errorf("another turn's reply said in the channel: %s", m)
		}
	}
}
