package session

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/store"
)

// again closes the manager, as the daemon goes (the holders and agents stay), and starts a new
// one on the same state.
func (r *rig) again() {
	r.t.Helper()
	r.m.Close()
	r.start(r.options())
}

// An ask open when the daemon goes is open after it comes back: the agent says so when it is
// asked again (Claude: initialize's pending_permission_requests), and answering its card ends
// the turn.
func TestAskAfterRestart(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	id, err := r.m.Create(context.Background(), api.NewSession{Cwd: r.cwd, Text: "please ASK"}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the ask", func(s *api.SessionState) bool { return s.Status == api.StatusWaiting })
	dir := filepath.Join(r.m.holdRoot(), id)
	r.again()
	// Past the replayed output and the new handshake both: all the agent wrote is read.
	waitFor(t, "the new handshake", func() bool {
		b, _ := os.ReadFile(filepath.Join(dir, hold.FileOutLog))
		var seen seenMeta
		s, _ := os.ReadFile(filepath.Join(dir, fileSeen))
		return bytes.Count(b, []byte("pending_permission_requests")) == 2 && json.Unmarshal(s, &seen) == nil && seen.Offset == hold.OutSize(dir)
	})
	s := r.waitState(id, "the ask again", func(s *api.SessionState) bool { return s.Live && len(s.Asks) == 1 })
	if s.Status != api.StatusWaiting || s.Asks[0].Card == nil || s.Asks[0].Card.Kind != "permission" {
		t.Fatalf("after the restart: %+v", s)
	}
	if err := r.m.AnswerCard(context.Background(), api.CardAnswer{Card: s.Asks[0].Card.ID, Option: OptionAllow}); err != nil {
		t.Fatal(err)
	}
	s = r.waitState(id, "the reply", func(s *api.SessionState) bool {
		return s.Last != nil && s.Last.Text == "ok: please ASK" && s.Status == api.StatusIdle
	})
	if len(s.Asks) != 0 {
		t.Errorf("asks after the answer: %+v", s.Asks)
	}
}

// The context and the quota as last read come back after a restart, with their age: for a
// session whose agent was stopped, and for one taken up running.
func TestContextAndQuotaAfterRestart(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	stopped, _ := r.m.Create(context.Background(), api.NewSession{Cwd: r.cwd, Text: "one"}, "网页")
	running, _ := r.m.Create(context.Background(), api.NewSession{Cwd: r.cwd, Text: "two"}, "网页")
	for _, id := range []string{stopped, running} {
		r.waitState(id, "the context", func(s *api.SessionState) bool {
			return s.Context != nil && s.Context.Max == 1000 && s.Status == api.StatusIdle
		})
	}
	waitFor(t, "the quota", func() bool {
		q := r.m.Quota()
		return len(q.Agents) == 1 && len(q.Agents[0].Windows) == 1 && q.Agents[0].Live
	})
	before := r.m.Quota().Agents[0]
	ctxAt, _ := r.m.State(stopped)
	if err := r.m.Stop(context.Background(), stopped); err != nil {
		t.Fatal(err)
	}
	r.waitState(stopped, "stopped", func(s *api.SessionState) bool { return !s.Live })
	r.waitState(running, "running", func(s *api.SessionState) bool { return s.Live })
	// The running one's agent stops meanwhile too: no process of the account, the quota not live.
	r.m.Close()
	if err := r.l.Stop(context.Background(), "iridium-test-"+running); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent gone", func() bool { st, _ := r.l.State(context.Background(), "iridium-test-"+running); return !st.Exists })
	r.start(r.options())

	for _, id := range []string{stopped, running} {
		s, err := r.m.State(id)
		if err != nil {
			t.Fatal(err)
		}
		if s.Live || s.Context == nil || s.Context.Used != 100 || s.Context.Max != 1000 || s.Context.At == 0 {
			t.Fatalf("%s: state's context after the restart: live %v %+v", id, s.Live, s.Context)
		}
		var c api.Context
		if err := json.Unmarshal(r.hub.Get("context:"+id), &c); err != nil || c.Used != 100 || len(c.Categories) == 0 || c.At == 0 {
			t.Fatalf("%s: context:<id> after the restart: %s", id, r.hub.Get("context:"+id))
		}
	}
	if s, _ := r.m.State(stopped); s.Context.At != ctxAt.Context.At {
		t.Errorf("the context's age is lost: %d, was %d", s.Context.At, ctxAt.Context.At)
	}
	q := r.m.Quota()
	if len(q.Agents) != 1 {
		t.Fatalf("quota after the restart: %+v", q)
	}
	a := q.Agents[0]
	if a.Live || a.At != before.At || a.Account != "user@example.com" || len(a.Windows) != 1 || a.Windows[0].Percent != 10 {
		t.Fatalf("quota after the restart: %+v, before %+v", a, before)
	}

	// A process of the account again: the quota is live.
	if _, err := r.m.Send(context.Background(), running, "three", "网页"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the quota live", func() bool {
		q := r.m.Quota()
		return len(q.Agents) == 1 && q.Agents[0].Live
	})
}

// ended is a new session that was told text, answered it, and whose agent was then stopped.
func (r *rig) ended(text string) string {
	r.t.Helper()
	id, err := r.m.Create(context.Background(), api.NewSession{Cwd: r.cwd, Text: text}, "网页")
	if err != nil {
		r.t.Fatal(err)
	}
	r.waitState(id, "the reply", func(s *api.SessionState) bool {
		return s.Status == api.StatusIdle && s.Last != nil && s.Last.Text == "ok: "+text && s.Context != nil
	})
	if err := r.m.Stop(context.Background(), id); err != nil {
		r.t.Fatal(err)
	}
	r.waitState(id, "the stop", func(s *api.SessionState) bool { return !s.Live })
	return id
}

// The record of a session found ended is read again only if it is not as long as it was: what it
// said meanwhile (its agent run outside Iridium) is seen, one unchanged is read as it is opened.
func TestEndedUnchangedNotRead(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	same, grew := r.ended("same"), r.ended("grew")
	was, err := r.m.State(same)
	if err != nil {
		t.Fatal(err)
	}
	h, err := r.m.get(grew)
	if err != nil {
		t.Fatal(err)
	}
	record, err := h.findTranscript()
	if err != nil {
		t.Fatal(err)
	}
	r.m.Close()
	b, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfter(bytes.TrimSpace(b), []byte("\n"))
	more := bytes.ReplaceAll(lines[len(lines)-1], []byte("ok: grew"), []byte("ok: more"))
	if err := os.WriteFile(record, slices.Concat(bytes.TrimSpace(b), []byte("\n"), more, []byte("\n")), 0o600); err != nil {
		t.Fatal(err)
	}

	r.start(r.options())
	s := r.waitState(grew, "what was said meanwhile", func(s *api.SessionState) bool { return s.Last != nil && s.Last.Text == "ok: more" })
	if s.Tail == nil || s.Tail.End != s.End {
		t.Errorf("grew: end %d, tail %+v", s.End, s.Tail)
	}
	waitFor(t, "the other looked at", func() bool { _, known := r.m.InTurn(same); return known })
	if s, err = r.m.State(same); err != nil || s.End != was.End || s.Tail != nil || s.Title != was.Title || s.Last == nil || *s.Last != *was.Last {
		t.Errorf("unchanged: %+v, was %+v, %v", s, was, err)
	}
	if n := len(r.messages(same)); n != 2 {
		t.Errorf("unchanged, opened: %d messages", n)
	}
	if s, err = r.m.State(same); err != nil || s.Tail == nil || len(s.Tail.Blocks) != 2 {
		t.Errorf("unchanged, opened: tail %+v, %v", s.Tail, err)
	}
}

// The records of the sessions found ended are read once the daemon serves (Options.Serving): one
// with a call still open, or opened, is read before; one started before is not taken for ended.
func TestEndedReadOnceServing(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	called, opened, started, left := r.ended("called"), r.ended("opened"), r.ended("started"), r.ended("left")
	if _, err := r.store.AddCall(store.Call{Session: called, Channel: "c", Seq: 1, Open: true}); err != nil {
		t.Fatal(err)
	}
	r.m.Close()
	// Nothing kept of what they said: known only by reading their records.
	for _, id := range []string{called, opened, started, left} {
		if err := os.Remove(filepath.Join(r.cfg.StatePath(), "hold", id, fileSaid)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}

	o := r.options()
	serving := make(chan struct{})
	o.Serving = serving
	r.start(o, func(n Notice) {
		if n.Kind == NoticeStarted { // told as it is started: its record opened there waits for nothing
			_, _ = r.m.Messages(n.Session, -1, -1)
		}
	})
	waitFor(t, "the called one read", func() bool { _, read := r.m.InTurn(called); return read })
	if s, err := r.m.State(called); err != nil || s.End == 0 {
		t.Fatalf("called: %+v, %v", s, err)
	}
	r.messages(opened)
	s, err := r.m.State(opened)
	if err != nil || s.End == 0 || s.Tail == nil || s.Tail.End != s.End || len(s.Tail.Blocks) != 2 || s.Tail.Blocks[1].Text != "ok: opened" {
		t.Fatalf("opened: %+v, tail %+v, %v", s, s.Tail, err)
	}
	if _, err := r.m.Send(context.Background(), started, "again", "网页"); err != nil {
		t.Fatal(err)
	}
	r.waitState(started, "the reply", func(s *api.SessionState) bool { return s.Last != nil && s.Last.Text == "ok: again" })
	if s, err := r.m.State(left); err != nil || s.End != 0 {
		t.Fatalf("read before the daemon served: %+v, %v", s, err)
	}

	close(serving)
	waitFor(t, "the records read", func() bool {
		_, a := r.m.InTurn(opened)
		_, b := r.m.InTurn(left)
		return a && b
	})
	if s, err := r.m.State(left); err != nil || s.End == 0 {
		t.Errorf("not read once the daemon served: %+v, %v", s, err)
	}
	if s, err := r.m.State(started); err != nil || !s.Live || s.Last == nil || s.Last.Text != "ok: again" {
		t.Errorf("started before, taken for ended: %+v, %v", s, err)
	}
}

// A daemon that goes before it served (its start failed) is not held by what waits for that.
func TestCloseBeforeServing(t *testing.T) {
	t.Parallel()
	r := newRig(t, func(_ *config.Config, o *Options) { o.Serving = make(chan struct{}) })
	closed := make(chan struct{})
	go func() { r.m.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("Close waits for Serving")
	}
}
