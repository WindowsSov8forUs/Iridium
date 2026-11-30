package server

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/session"
)

// A person's next message given to an agent of a channel after its turn's last words and before
// that turn's end is told (its end held back here, the agent idle): the turn that answers it says
// its words in the channel, not nowhere (the end before closed its call as if it had taken it).
func TestNextMessageAtTurnEnd(t *testing.T) {
	t.Parallel()
	var held atomic.Value // the session whose next turn's end is held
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
	// One of its own first, then asked in: no channel is its home (homeOf), where words with no call
	// open would be said anyway.
	second := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "own"})
	l.waitReply("web", second, "ok: own")
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Session: second}, nil)
	l.idle(second)
	held.Store(second)
	armed.Store(true)
	code, one := l.send("web", ch, api.Send{Text: "@claude2 one"})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	select {
	case <-at:
	case <-time.After(10 * time.Second):
		t.Fatal("its turn did not end")
	}
	// Its last words are written, its end not yet told: the next message comes now.
	code, two := l.send("web", ch, api.Send{Text: "@claude2 two"})
	close(hold)
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	l.waitSaid("web", ch, " @claude2 ", fmt.Sprintf("ok: #%d: @claude2 one", one.Seq))
	l.waitSaid("web", ch, " @claude2 ", fmt.Sprintf("ok: #%d: @claude2 two", two.Seq))
}
