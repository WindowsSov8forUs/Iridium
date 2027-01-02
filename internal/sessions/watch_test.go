package sessions

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/session"

	"github.com/kumoSleeping/iridium/internal/hub"
)

// A peer replaces its subscription whenever a session joins or leaves: the last one holds, a
// session it has already is not sent again, and what its agent was writing meanwhile comes whole.
func TestReplaceSubscriptions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		a, b := pipes()
		local := &fake{}
		h := hub.New()
		go Serve(ctx, a, local, NewFeed(local), h, peer{owns: map[string]bool{"s1": true, "s2": true}}, nodeA, t.Logf)
		<-b.in
		b.out <- Msg{Hello: &Hello{Node: nodeB, Wire: WireNow}}
		synctest.Wait()
		for range 3 {
			b.out <- Msg{Sub: &[]string{}}
		}
		b.out <- Msg{Sub: &[]string{"s1"}}
		synctest.Wait()
		if len(b.in) != 2 {
			t.Fatalf("latest subscription: got %d snapshots, want session and context", len(b.in))
		}
		<-b.in
		<-b.in
		// Keep the draft waiting to be batched and snapshot only the new session.
		h.Draft("s1", 1, 1, "hello")
		synctest.Wait()
		<-b.in
		h.Draft("s1", 1, 1, " world")
		h.Seal("s1", 1, 1)
		b.out <- Msg{Sub: &[]string{"s1", "s2"}}
		synctest.Wait()
		var text string
		var done bool
		var snapshots int
		for len(b.in) > 0 {
			m := <-b.in
			if m.Draft != nil && m.S == "s1" {
				text += m.Draft.Text
				done = m.Draft.Done
			} else if m.State != nil && m.S == "s2" {
				snapshots++
			} else {
				t.Fatalf("unexpected replay: %+v", m)
			}
		}
		if text != " world" || !done || snapshots != 2 {
			t.Fatalf("draft %q done=%v new snapshots=%d", text, done, snapshots)
		}
	})
}

func TestRemoteAbsentAcrossTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attach := func(r *Remote) (*pipe, context.CancelFunc, chan struct{}) {
			a, b := pipes()
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() { defer close(done); _ = r.Attach(ctx, b) }()
			a.out <- Msg{Hello: &Hello{Gives: []string{TakesIr}, Methods: []string{"State", "SendAs"}, Node: nodeA, Wire: WireNow}}
			<-a.in // sub
			<-a.in // hello
			return a, cancel, done
		}
		sendNotFound := func(r *Remote, a *pipe) {
			t.Helper()
			errCh := make(chan error, 1)
			go func() {
				_, _, err := r.SendAs(t.Context(), "s1", "", "hi", session.Call{}, false)
				errCh <- err
			}()
			call := <-a.in
			if call.M != "SendAs" {
				t.Fatalf("call.M = %q, want SendAs", call.M)
			}
			a.out <- Msg{ID: call.ID, E: &Err{Code: codeNotFound, Text: session.ErrNotFound.Error()}}
			if err := <-errCh; err == nil {
				t.Fatal("SendAs succeeded, want ErrNotFound")
			}
		}

		r := NewRemote("peer")
		var onStateCount int
		r.OnState = func(key string, _ json.RawMessage) {
			if key == "session:s1" {
				onStateCount++
			}
		}
		r.Follow([]string{"s1"})
		a, cancel, done := attach(r)
		defer func() {
			if cancel != nil {
				cancel()
				<-done
			}
		}()

		// 1. SendAs ErrNotFound marks s1 absent.
		sendNotFound(r, a)
		if !r.Absent("s1") {
			t.Fatal("expected Absent=true after SendAs ErrNotFound")
		}

		// 2. After TTL expires, repeated Absent calls stay true without blocking and send 1 background State.
		time.Sleep(stateTTL + time.Second)
		if !r.Absent("s1") || !r.Absent("s1") {
			t.Fatal("expected sticky Absent=true after TTL expiry")
		}
		synctest.Wait()
		if got := len(a.in); got != 1 {
			t.Fatalf("queued calls after two Absent checks = %d, want 1", got)
		}
		recheck1 := <-a.in
		if recheck1.M != "State" {
			t.Fatalf("recheck1.M = %q, want State", recheck1.M)
		}
		a.out <- Msg{ID: recheck1.ID, E: &Err{Code: codeNotFound, Text: session.ErrNotFound.Error()}}
		synctest.Wait()
		if !r.Absent("s1") {
			t.Fatal("expected Absent=true to stay after ErrNotFound recheck")
		}

		// 3. Next expired recheck sees s1 back, clears Absent, and calls OnState.
		time.Sleep(stateTTL + time.Second)
		if !r.Absent("s1") {
			t.Fatal("expected Absent=true before recovery recheck completes")
		}
		synctest.Wait()
		recheck2 := <-a.in
		if recheck2.M != "State" {
			t.Fatalf("recheck2.M = %q, want State", recheck2.M)
		}
		rawSt, _ := json.Marshal(api.SessionState{Session: api.Session{ID: "s1"}, AgentName: "Back"})
		a.out <- Msg{ID: recheck2.ID, R: []json.RawMessage{rawSt}}
		synctest.Wait()
		if r.Absent("s1") {
			t.Fatal("expected Absent=false after State recheck succeeded")
		}
		if onStateCount != 1 {
			t.Fatalf("OnState count = %d, want 1", onStateCount)
		}

		// 4. State push clears Absent.
		sendNotFound(r, a)
		if !r.Absent("s1") {
			t.Fatal("expected Absent=true before push")
		}
		ev, _ := json.Marshal(map[string]any{"key": "session:s1", "value": json.RawMessage(rawSt)})
		a.out <- Msg{S: "s1", State: ev}
		synctest.Wait()
		if r.Absent("s1") {
			t.Fatal("expected Absent=false after State push")
		}

		// 5. Reconnect clears Absent.
		sendNotFound(r, a)
		if !r.Absent("s1") {
			t.Fatal("expected Absent=true before reconnect")
		}
		oldCancel, oldDone := cancel, done
		a, cancel, done = attach(r)
		oldCancel()
		<-oldDone
		if r.Absent("s1") {
			t.Fatal("expected Absent=false after reconnect")
		}
	})
}

// What an agent of another Iridium writes and thinks is told as it comes, joined, and always
// before what it does next: its channel showed none of it till its message was whole.
func TestPiecesInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		a, b := pipes()
		local := &fake{}
		feed := NewFeed(local)
		go Serve(ctx, a, local, feed, hub.New(), peer{owns: map[string]bool{"s1": true}}, nodeA, t.Logf)
		<-b.in
		b.out <- Msg{Hello: &Hello{Node: nodeB, Wire: WireNow}}
		b.out <- Msg{Sub: &[]string{"s1"}}
		synctest.Wait()
		told := func() (out []string) {
			for len(b.in) > 0 {
				if m := <-b.in; m.Notice != nil {
					out = append(out, string(m.Notice.Kind)+":"+m.Notice.Text+m.Notice.Tool)
				}
			}
			return out
		}
		told()
		note := func(k session.NoticeKind, text string) {
			for _, w := range local.watch {
				w(session.Notice{Session: "s1", Turn: "t1", Kind: k, Text: text})
			}
		}
		note(session.NoticeThinking, "a")
		note(session.NoticeThinking, "b")
		note(session.NoticeWriting, "c")
		note(session.NoticeWriting, "d")
		time.Sleep(hub.DraftEvery)
		synctest.Wait()
		// Written, and its agent at a long call: nothing more comes of it for a while.
		if got, want := told(), []string{"thinking:ab", "writing:cd"}; !slices.Equal(got, want) {
			t.Fatalf("as it writes: %q, want %q", got, want)
		}
		note(session.NoticeWriting, "e")
		note(session.NoticeMessage, "cde")
		time.Sleep(hub.DraftEvery)
		synctest.Wait()
		if got, want := told(), []string{"writing:e", "message:cde"}; !slices.Equal(got, want) {
			t.Fatalf("as it is whole: %q, want %q", got, want)
		}
	})
}

type holdPeer struct {
	peer
	mu     sync.Mutex
	holds  bool
	theirs bool
}

func (p *holdPeer) set(holds, theirs bool) {
	p.mu.Lock()
	p.holds = holds
	p.theirs = theirs
	p.mu.Unlock()
}

func (p *holdPeer) Drives(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return id == "s1" && p.holds
}

func (p *holdPeer) Theirs(id string, _, _ string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return id == "s1" && p.theirs
}

// Subscribing before holding a session keeps watching it: notices, states, and drafts are
// gated by Drives at push time, so losing and regaining hold requires no re-subscribe.
func TestWatchChecksHoldOnPush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		a, b := pipes()
		local := &fake{}
		h := hub.New()
		hp := &holdPeer{theirs: true}
		go Serve(ctx, a, local, NewFeed(local), h, hp, nodeA, t.Logf)
		<-b.in
		b.out <- Msg{Hello: &Hello{Node: nodeB, Wire: WireNow}}
		b.out <- Msg{Sub: &[]string{"s1"}}
		synctest.Wait()

		drain := func() (notices, states, drafts int) {
			for len(b.in) > 0 {
				m := <-b.in
				if m.Notice != nil {
					notices++
				}
				if m.State != nil {
					states++
				}
				if m.Draft != nil {
					drafts++
				}
			}
			return
		}
		emit := func(seq int, text string) {
			for _, w := range local.watch {
				w(session.Notice{Session: "s1", Turn: "t1", Kind: session.NoticeMessage, Text: text})
			}
			h.Set("session:s1", api.SessionState{Session: api.Session{ID: "s1"}, AgentName: text})
			h.Draft("s1", 1, seq, text)
			time.Sleep(max(hub.DraftEvery, hub.Coalesce))
			synctest.Wait()
		}

		// 1. Not held at subscribe time (even with Theirs=true): nothing pushed.
		emit(1, "drop-before")
		if n, st, d := drain(); n != 0 || st != 0 || d != 0 {
			t.Fatalf("while not held (initial): got notices=%d states=%d drafts=%d, want 0/0/0", n, st, d)
		}

		// 2. Becomes holder without re-subscribing: all three push kinds arrive.
		hp.set(true, true)
		emit(2, "deliver")
		if n, st, d := drain(); n != 1 || st != 1 || d != 1 {
			t.Fatalf("after regaining hold: got notices=%d states=%d drafts=%d, want 1/1/1", n, st, d)
		}

		// 3. Loses hold again (even with Theirs=true): nothing pushed.
		hp.set(false, true)
		emit(3, "drop-after")
		if n, st, d := drain(); n != 0 || st != 0 || d != 0 {
			t.Fatalf("after losing hold: got notices=%d states=%d drafts=%d, want 0/0/0", n, st, d)
		}
	})
}

// Writing and thinking notices wait up to hub.DraftEvery to coalesce. Recheck watch, hold,
// and turn ownership right before sending so losing any of them during the delay drops the notice.
func TestDelayedNoticeRechecksHoldAndTurn(t *testing.T) {
	for _, tc := range []struct {
		name      string
		kind      session.NoticeKind
		dropWatch bool
		dropHold  bool
		dropTurn  bool
		want      int
	}{
		{"writing kept", session.NoticeWriting, false, false, false, 1},
		{"writing loses hold", session.NoticeWriting, false, true, false, 0},
		{"thinking loses hold", session.NoticeThinking, false, true, false, 0},
		{"writing loses turn", session.NoticeWriting, false, false, true, 0},
		{"thinking loses turn", session.NoticeThinking, false, false, true, 0},
		{"writing unwatched", session.NoticeWriting, true, false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				a, b := pipes()
				local := &fake{}
				hp := &holdPeer{holds: true, theirs: true}
				go Serve(ctx, a, local, NewFeed(local), hub.New(), hp, nodeA, t.Logf)
				<-b.in
				b.out <- Msg{Hello: &Hello{Node: nodeB, Wire: WireNow}}
				b.out <- Msg{Sub: &[]string{"s1"}}
				synctest.Wait()

				for _, w := range local.watch {
					w(session.Notice{Session: "s1", Turn: "t1", Kind: tc.kind, Text: "part"})
				}
				synctest.Wait()
				if tc.dropWatch {
					b.out <- Msg{Sub: &[]string{}}
					synctest.Wait()
				}
				if tc.dropHold {
					hp.set(false, true)
				}
				if tc.dropTurn {
					hp.set(true, false)
				}
				time.Sleep(hub.DraftEvery)
				synctest.Wait()

				got := 0
				for len(b.in) > 0 {
					if m := <-b.in; m.Notice != nil {
						got++
					}
				}
				if got != tc.want {
					t.Fatalf("got %d delayed notices, want %d", got, tc.want)
				}
			})
		})
	}
}
