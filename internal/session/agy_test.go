package session

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/testagent"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// agy keeps no record Iridium can read: Iridium keeps it, from the driver, in the session's hold
// directory. A stop and a new message resume agy's session (no second one opened); a new daemon
// taken up writes nothing twice. Not in parallel: its daemon restart beside the others' turns
// made their timing flaky.
func TestAgyRecord(t *testing.T) {
	t.Run("echo", func(t *testing.T) { agyRecord(t) })
	// agy 1.5.10 says no prompt back: the record has it as it went out, after a restart too.
	t.Run("no echo", func(t *testing.T) {
		t.Setenv(testagent.AgyNoEcho, "1")
		agyRecord(t)
	})
}

func agyRecord(t *testing.T) {
	r := newRig(t, nil)
	id, err := r.m.Create(context.Background(), api.NewSession{Agent: api.AgentAgy, Cwd: r.cwd, Text: "hello"}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	s := r.waitState(id, "the reply", func(s *api.SessionState) bool {
		return s.Status == api.StatusIdle && s.Last != nil && s.Last.Text == "ok"
	})
	if !s.Live || s.Model != "fake-flash" || s.Mode != "auto" || s.Title != "hello" {
		t.Errorf("state: %+v", s)
	}
	b := r.messages(id)
	if len(b) != 2 || b[0].Kind != api.BlockKindUser || b[0].Text != "hello" || b[0].From != "网页" || b[1].Text != "ok" {
		t.Fatalf("blocks: %+v", b)
	}
	dir := filepath.Join(r.cfg.StatePath(), "hold", id)
	if _, err := os.Stat(filepath.Join(dir, transcript.OwnFile)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the usage row", func() bool { u, _ := r.store.UsageSince(0); return len(u) == 1 })

	if err := r.m.Stop(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the stop", func(s *api.SessionState) bool { return !s.Live })
	if _, err := r.m.Send(context.Background(), id, "two", "网页"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second reply", func() bool { return len(r.messages(id)) >= 4 })
	in, _ := os.ReadFile(filepath.Join(dir, hold.FileInLog))
	if n := strings.Count(string(in), `"method":"session/new"`); n != 1 || !strings.Contains(string(in), `"method":"session/resume"`) {
		t.Errorf("session/new %d times; in.log %s", n, in)
	}
	if b := r.messages(id); len(b) != 4 {
		out, _ := os.ReadFile(filepath.Join(dir, hold.FileOutLog))
		rec, _ := os.ReadFile(filepath.Join(dir, transcript.OwnFile))
		t.Fatalf("blocks after resume: %+v\nin %s\nout %s\nrecord %s", b, in, out, rec)
	}

	r.m.Close() // the daemon goes; the holder and agy stay
	time.Sleep(300 * time.Millisecond)
	r.start(r.options())
	r.waitState(id, "the session taken up", func(s *api.SessionState) bool { return s.Live && s.Model == "fake-flash" })
	if _, err := r.m.Send(context.Background(), id, "three", "网页"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the third reply", func() bool { return len(r.messages(id)) >= 6 })
	time.Sleep(100 * time.Millisecond)
	if b := r.messages(id); len(b) != 6 || b[4].Text != "three" {
		t.Errorf("blocks after the restart: %+v", b)
	}
}

// Live 2026-11-26: a message sent while agy writes a code block has the running prompt answered
// at once, the block still being written. The record keeps the message whole (not cut inside a
// word and its fence) and has the new one after it, where the model's next step begins; the
// user's block is told recorded (NoticeUserRecorded) only then, so a channel splits there.
func TestAgyJoinedMidMessage(t *testing.T) {
	t.Setenv(testagent.AgyNoEcho, "1")
	r := newRig(t, nil)
	var mu sync.Mutex
	var notes []Notice
	r.m.Watch(func(n Notice) {
		mu.Lock()
		notes = append(notes, n)
		mu.Unlock()
	})
	id, err := r.m.Create(context.Background(), api.NewSession{Agent: api.AgentAgy, Cwd: r.cwd, Text: testagent.AgySteer + " write it"}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the turn", func(s *api.SessionState) bool { return s.Status == api.StatusRunning })
	time.Sleep(200 * time.Millisecond) // the block's start written
	if _, _, err := r.m.SendWith(context.Background(), id, "@Neon also check", "网页", true); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the reply", func(s *api.SessionState) bool {
		return s.Status == api.StatusIdle && s.Last != nil && s.Last.Text == "ok"
	})
	var got []string
	for _, b := range r.messages(id) {
		if b.Kind == api.BlockKindUser || b.Kind == api.BlockKindAssistant {
			got = append(got, string(b.Kind)+":"+b.Text)
		}
	}
	want := []string{"user:" + testagent.AgySteer + " write it", "assistant:Here:\n```go\nfunc main() {}\n```", "user:@Neon also check", "assistant:ok"}
	if !slices.Equal(got, want) {
		t.Fatalf("blocks %q, want %q", got, want)
	}
	mu.Lock()
	defer mu.Unlock()
	var seq []string
	for _, n := range notes {
		if n.Session == id && (n.Kind == NoticeUserRecorded || n.Kind == NoticeMessage) {
			seq = append(seq, string(n.Kind)+":"+n.Text)
		}
	}
	// The second user block is told recorded after the whole message, never between its halves.
	if len(seq) < 3 || seq[len(seq)-3] != string(NoticeMessage)+":Here:\n```go\nfunc main() {}\n```" || !strings.HasPrefix(seq[len(seq)-2], string(NoticeUserRecorded)+":") {
		t.Fatalf("notices %q", seq)
	}
}

// Live 2026-12-13: a daemon restarts mid-turn and takes up a running agy process, then a user
// steers a new message into the turn. agy answers the earlier daemon's prompt with end_turn and
// usage immediately; the turn must not end prematurely (which closed the new call as silent).
func TestAgyTakenUpSteer(t *testing.T) {
	t.Setenv(testagent.AgyNoEcho, "1")
	r := newRig(t, nil)
	id, err := r.m.Create(context.Background(), api.NewSession{Agent: api.AgentAgy, Cwd: r.cwd, Text: testagent.AgySteer + " write it"}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the turn", func(s *api.SessionState) bool { return s.Status == api.StatusRunning })
	time.Sleep(200 * time.Millisecond) // the first chunk is written to out.log

	// Restart the daemon while the first prompt is still in flight.
	r.m.Close()
	time.Sleep(300 * time.Millisecond)
	r.start(r.options())
	r.waitState(id, "taken up running", func(s *api.SessionState) bool {
		return s.Live && s.Model == "fake-flash" && s.Status == api.StatusRunning
	})

	var mu sync.Mutex
	var turnEnds int
	var notes []Notice
	r.m.Watch(func(n Notice) {
		if n.Session != id {
			return
		}
		mu.Lock()
		if n.Kind == NoticeTurnEnd {
			turnEnds++
		}
		notes = append(notes, n)
		mu.Unlock()
	})

	if _, _, err := r.m.SendWith(context.Background(), id, "@Neon also check", "网页", true); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the reply", func(s *api.SessionState) bool {
		return s.Status == api.StatusIdle && s.Last != nil && s.Last.Text == "ok"
	})
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	gotEnds := turnEnds
	var seq []string
	for _, n := range notes {
		if n.Kind == NoticeUserRecorded || n.Kind == NoticeMessage {
			seq = append(seq, string(n.Kind)+":"+n.Text)
		}
	}
	mu.Unlock()
	if gotEnds != 1 {
		t.Fatalf("NoticeTurnEnd count = %d, want 1 (premature turn end on steered taken-up session)", gotEnds)
	}
	var got []string
	for _, b := range r.messages(id) {
		if b.Kind == api.BlockKindUser || b.Kind == api.BlockKindAssistant {
			got = append(got, string(b.Kind)+":"+b.Text)
		}
	}
	want := []string{"user:" + testagent.AgySteer + " write it", "assistant:Here:\n```go\nfunc main() {}\n```", "user:@Neon also check", "assistant:ok"}
	if !slices.Equal(got, want) {
		t.Fatalf("blocks %q, want %q", got, want)
	}
	if len(seq) < 3 || seq[len(seq)-3] != string(NoticeMessage)+":Here:\n```go\nfunc main() {}\n```" || !strings.HasPrefix(seq[len(seq)-2], string(NoticeUserRecorded)+":") {
		t.Fatalf("notices %q", seq)
	}
}
