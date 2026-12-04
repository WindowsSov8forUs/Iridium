package server

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// An agent invited into a channel is started, and the list told, before it joins: from the
// first list that has it, it is one started for that channel and in it (the page draws no row
// for such a one), never a session of its own for the moment between (kumo, 2026-12-04: a row
// came into the sidebar and went).
func TestInvitedNeverListedAlone(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	stop, done := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var alone []api.Session
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			list, _ := l.s.m.List(context.Background())
			for _, ss := range list {
				if ss.ID != ch && (ss.Spawned == nil || ss.Spawned.Channel != ch || !slices.Contains(ss.In, ch)) {
					mu.Lock()
					alone = append(alone, ss)
					mu.Unlock()
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()
	for range 3 {
		l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, nil)
	}
	time.Sleep(50 * time.Millisecond)
	close(stop)
	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(alone) > 0 {
		t.Errorf("listed %d times not as the channel's: first %s spawned %+v in %v", len(alone), alone[0].ID, alone[0].Spawned, alone[0].In)
	}
}
