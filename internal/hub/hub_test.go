package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

type event struct {
	name string
	data string
}

// stream serves sub into a pipe and gives the events as they are read.
func stream(t *testing.T, s *Sub) (<-chan event, *io.PipeReader) {
	t.Helper()
	r, w := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); r.Close(); s.Close() })
	go serve(s, ctx, w, func() {})
	out := make(chan event, 1000)
	go func() {
		sc := bufio.NewScanner(r)
		var e event
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				e.name = line[len("event: "):]
			case strings.HasPrefix(line, "data: "):
				e.data = line[len("data: "):]
			case line == "" && e.name != "":
				out <- e
				e = event{}
			}
		}
	}()
	return out, r
}

func next(t *testing.T, ch <-chan event, within time.Duration) (event, bool) {
	t.Helper()
	select {
	case e := <-ch:
		return e, true
	case <-time.After(within):
		return event{}, false
	}
}

func state(t *testing.T, e event) api.StateEvent {
	t.Helper()
	var s api.StateEvent
	if e.name != "state" || json.Unmarshal([]byte(e.data), &s) != nil {
		t.Fatalf("not a state event: %+v", e)
	}
	return s
}

func TestSnapshotThenChanges(t *testing.T) {
	t.Parallel()
	h := New()
	h.Set("list", []int{1})
	h.Provide = func(key string) (any, bool) { return map[string]string{"made": key}, key == "quota" }
	ch, _ := stream(t, h.Subscribe([]string{"list", "session:x", "quota"}))
	got := map[string]string{}
	for range 3 {
		e, ok := next(t, ch, time.Second)
		if !ok {
			t.Fatal("no snapshot")
		}
		s := state(t, e)
		b, _ := json.Marshal(s.Value)
		got[s.Key] = string(b)
	}
	if got["list"] != "[1]" || got["session:x"] != "null" || got["quota"] != `{"made":"quota"}` {
		t.Fatalf("snapshot: %v", got)
	}
	// The same value again is no change; changes to states not wanted are not sent.
	h.Set("list", []int{1})
	h.Set("session:y", 1)
	if e, ok := next(t, ch, 400*time.Millisecond); ok {
		t.Fatalf("sent an unchanged state or one not wanted: %+v", e)
	}
	// Ten changes in a burst: the first at once, then only the last.
	for i := range 10 {
		h.Set("list", []int{i})
	}
	var last api.StateEvent
	n := 0
	for {
		e, ok := next(t, ch, 500*time.Millisecond)
		if !ok {
			break
		}
		last = state(t, e)
		n++
	}
	if n < 1 || n > 2 {
		t.Errorf("%d events for a burst of 10", n)
	}
	if b, _ := json.Marshal(last.Value); string(b) != "[9]" {
		t.Errorf("last value %s", b)
	}
}

func draftOf(t *testing.T, e event) api.DraftEvent {
	t.Helper()
	var d api.DraftEvent
	if e.name != "draft" || json.Unmarshal([]byte(e.data), &d) != nil {
		t.Fatalf("not a draft event: %+v", e)
	}
	return d
}

// A tool call being written: its draft starts with the call, its input JSON joined as it comes.
func TestDraftTool(t *testing.T) {
	h := New()
	ch, _ := stream(t, h.Subscribe([]string{"session:a"}))
	next(t, ch, time.Second) // the snapshot
	h.DraftTool("a", 1, 2, "toolu_1", "Bash", "")
	h.DraftTool("a", 1, 2, "toolu_1", "Bash", `{"command":"ir se`)
	h.DraftTool("a", 1, 2, "toolu_1", "Bash", `nd ab \"hi\""}`)
	h.Seal("a", 1, 2)
	// The pieces come in one event or several (a slow stream sends as they come): together they
	// are the call's arguments, the last one done.
	var text string
	for {
		e, ok := next(t, ch, time.Second)
		if !ok {
			t.Fatalf("no draft after %q", text)
		}
		d := draftOf(t, e)
		// The seal alone (the pieces went before it) carries no tool: it only ends draft N.
		lone := d.Done && d.Text == "" && d.Tool == nil
		if d.N != 2 || !lone && (d.Tool == nil || d.Tool.ID != "toolu_1" || d.Tool.Name != "Bash") {
			t.Fatalf("tool draft %+v", d)
		}
		text += d.Text
		if d.Done {
			break
		}
	}
	if text != `{"command":"ir send ab \"hi\""}` {
		t.Fatalf("tool draft text %q", text)
	}
}

// A new WATCH may arrive before the first batch is written. Keep queued
// changes and the draft of a retained session; drop the abandoned session's.
func TestSetKeysPending(t *testing.T) {
	h := New()
	sub := h.Subscribe([]string{"list", "session:a", "session:b"})
	h.Set("list", "latest")
	h.Draft("b", 1, 1, "gone")
	h.Draft("a", 1, 1, "here")
	sub.SetKeys([]string{"list", "session:a", "session:c"})
	h.Seal("a", 1, 1)
	ch, _ := stream(t, sub)
	e, _ := next(t, ch, time.Second)
	if d := draftOf(t, e); d.Session != "a" || d.Text != "here" || !d.Done {
		t.Fatalf("draft after WATCH: %+v", d)
	}
	for _, k := range []string{"list", "session:a", "session:c"} {
		e, _ := next(t, ch, time.Second)
		if st := state(t, e); st.Key != k || k == "list" && st.Value != "latest" {
			t.Fatalf("want %s, got %+v", k, st)
		}
	}
}

// A stream that opens after a call's first piece still hears its pieces as the call's, not words.
func TestDraftToolMidway(t *testing.T) {
	h := New()
	h.DraftTool("a", 1, 2, "toolu_1", "Bash", `{"command":"ir se`)
	ch, _ := stream(t, h.Subscribe([]string{"session:a"}))
	next(t, ch, time.Second) // the snapshot
	h.DraftTool("a", 1, 2, "toolu_1", "Bash", `nd ab"}`)
	e, ok := next(t, ch, time.Second)
	if !ok {
		t.Fatal("no draft")
	}
	if d := draftOf(t, e); d.Tool == nil || d.Tool.ID != "toolu_1" || d.Text != `nd ab"}` {
		t.Fatalf("midway draft %+v", d)
	}
}

// A state due takes the drafts pending with it, ahead of it, even within DraftEvery.
func TestDraftsBeforeState(t *testing.T) {
	t.Parallel()
	h := New()
	ch, _ := stream(t, h.Subscribe([]string{"session:a"}))
	next(t, ch, time.Second) // the snapshot
	time.Sleep(Coalesce)
	h.Draft("a", 1, 0, "one")
	if e, ok := next(t, ch, time.Second); !ok || draftOf(t, e).Text != "one" {
		t.Fatalf("first draft %+v", e)
	}
	h.Draft("a", 1, 0, " two")
	h.Set("session:a", map[string]int{"end": 1})
	e, ok := next(t, ch, time.Second)
	if !ok {
		t.Fatal("nothing")
	}
	if d := draftOf(t, e); d.Text != " two" {
		t.Fatalf("draft %+v", d)
	}
	e, ok = next(t, ch, time.Second)
	if !ok || state(t, e).Key != "session:a" {
		t.Fatalf("state %+v", e)
	}
}

// serve writes s as text, one "event:"/"data:" pair a line pair, until ctx ends or a write fails: "state" events
// (api.StateEvent) and "draft" events (api.DraftEvent), and a comment every Ping. flush pushes
// what was written to the reader.
func serve(s *Sub, ctx context.Context, w io.Writer, flush func()) error {
	return s.Run(ctx, func(event string, data []byte) error {
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
			return err
		}
		return nil
	}, func() error {
		if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
			return err
		}
		flush()
		return nil
	}, flush)
}

// What an agent thinks is a draft of its own: its pieces join each other, never words of the same
// number, and each says when that stretch of thought began.
func TestThink(t *testing.T) {
	h := New()
	ch, _ := stream(t, h.Subscribe([]string{"session:a"}))
	next(t, ch, time.Second) // the snapshot
	h.Think("a", 1, 1, 5000, "Let me ")
	h.Think("a", 1, 1, 5000, "look.")
	h.Draft("a", 1, 1, "Hi")
	var thought, words string
	for thought != "Let me look." || words != "Hi" {
		e, ok := next(t, ch, time.Second)
		if !ok {
			t.Fatalf("thought %q, words %q", thought, words)
		}
		d := draftOf(t, e)
		switch {
		case d.Thinking && d.At == 5000 && d.N == 1:
			thought += d.Text
		case !d.Thinking && d.At == 0 && d.N == 1:
			words += d.Text
		default:
			t.Fatalf("draft %+v", d)
		}
	}
}
