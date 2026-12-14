package sessions

import (
	"context"
	"runtime"
	"testing"
	"testing/synctest"

	"github.com/kumoSleeping/iridium/internal/hub"
)

// A long-lived peer replaces its subscription whenever a session joins or leaves.
// Stopped senders must drain before the connection itself is closed.
func TestReplaceSubscriptions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		a, b := pipes()
		local := &fake{}
		h := hub.New()
		go Serve(ctx, a, local, NewFeed(local), h, peer{owns: map[string]bool{"s1": true}}, nodeA, t.Logf)
		<-b.in
		b.out <- Msg{Hello: &Hello{Node: nodeB, Wire: WireNow}}
		synctest.Wait()
		before := runtime.NumGoroutine()
		for range 8 {
			go func() {
				for range 64 {
					b.out <- Msg{Sub: &[]string{}}
				}
			}()
		}
		synctest.Wait()
		b.out <- Msg{Sub: &[]string{"s1"}}
		synctest.Wait()
		if n := runtime.NumGoroutine() - before; n > 8 {
			t.Errorf("after 512 replacements, %d additional goroutines", n)
		}
		if len(b.in) != 2 {
			t.Fatalf("latest subscription: got %d snapshots, want session and context", len(b.in))
		}
	})
}
