package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/store/storetest"
)

func TestPayer(t *testing.T) {
	m := &Manager{o: Options{Owner: func(id string) (string, string) {
		switch id {
		case "s1":
			return "kumo", ""
		case "s3": // kumo's ir at the computer pc
			return "kumo", "pc"
		case "s4": // a login of the app bot
			return "bot/u1", "bot"
		case "s5": // run for another Iridium, the app ir2 here
			return "ir2", ""
		}
		return "", ""
	}}}
	for _, c := range []struct{ id, from, login, want, via string }{
		{"s1", "alice", "", "alice", ""},          // a person's own message: theirs
		{"s1", api.HostID, "", "kumo", ""},        // a channel's relay: the person it is for
		{"s1", api.SourceIridium, "", "kumo", ""}, // Iridium's own prompt
		{"s1", "", "", "kumo", ""},                // no one known
		{"s2", api.HostID, "", api.HostID, ""},    // no person known: as it was
		{"s3", api.HostID, "", "kumo", "pc"},      // a relay for one who spoke by a computer
		{"s3", "kumo", "", "kumo", "pc"},          // their own message, by it
		{"s3", "alice", "", "alice", ""},          // another's message: theirs alone
		{"s4", "bot", "u1", "bot/u1", "bot"},      // an app's message: its login's, by it
		{"s5", "ir2", "kumo", "ir2/kumo", "ir2"},  // another Iridium's call: its caller's, by it
		{"s5", "ir2", "", "ir2", ""},              // one whose caller it did not say: its own
		{"s5", "", "", "ir2", ""},                 // its agent's own turn: that Iridium's
	} {
		if got, via := m.payer(c.id, c.from, c.login, ""); got != c.want || via != c.via {
			t.Errorf("payer(%q, %q, %q) = %q, %q, want %q, %q", c.id, c.from, c.login, got, via, c.want, c.via)
		}
	}
	if got, _ := (&Manager{}).payer("s1", api.HostID, "", ""); got != api.HostID {
		t.Errorf("no Owner: %q", got)
	}
	// An input of Iridium's own counted to a person as it was given (store.Input.Payer).
	st, err := store.Open(storetest.Seeded(t, filepath.Join(t.TempDir(), "iridium.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m.o.Store = st
	for id, p := range map[string]string{"i1": "mapo", "i2": "bot/u2", "i3": ""} {
		if err := st.AddInput(store.Input{ID: id, Session: "s1", Terminal: api.SourceIridium, Text: "hello?", State: "sent", Payer: p}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.AddInput(store.Input{ID: "i4", Session: "s1", Terminal: "ir2", Login: "kumo", Text: "hello?", State: "sent", Payer: "mapo"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ input, from, want, via string }{
		{"i1", api.SourceIridium, "mapo", ""},
		{"i2", api.SourceIridium, "bot/u2", "bot"},
		{"i3", api.SourceIridium, "kumo", ""}, // none said: the person its turn is for
		{"i1", "alice", "alice", ""},          // a person's turn it joined: theirs
		{"i4", "ir2", "mapo", ""},             // another Iridium's person's, paid for here (Call.Pays)
		{"i4", "alice", "alice", ""},          // not its turn: as ever
	} {
		if got, via := m.payer("s1", c.from, "", c.input); got != c.want || via != c.via {
			t.Errorf("payer(s1, %q, input %s) = %q, %q, want %q, %q", c.from, c.input, got, via, c.want, c.via)
		}
	}
}

// usageOf waits for n usage rows and gives them.
func (r *rig) usageOf(n int) []store.Usage {
	r.t.Helper()
	var u []store.Usage
	waitFor(r.t, fmt.Sprintf("%d usage rows", n), func() bool { u, _ = r.store.UsageSince(0); return len(u) >= n })
	return u
}

// A turn going on as the daemon goes, ending while it is down, is counted to whoever began it:
// the new daemon replays its start (no input said: the driver learns that from what Iridium
// wrote) and reads its end and usage as new (kumo, 2026-12-06: 来源不明 after each update).
func TestUsageOfATurnAcrossARestart(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	id, _ := r.m.Create(context.Background(), api.NewSession{Cwd: r.cwd, Text: "first"}, "alice")
	r.waitState(id, "the reply", func(s *api.SessionState) bool { return s.Status == api.StatusIdle && s.Last != nil })
	r.usageOf(1)
	// Till released, once the daemon is closed.
	release := filepath.Join(t.TempDir(), "release")
	if _, err := r.m.Send(context.Background(), id, release+" UNTIL", "bob"); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the turn", func(s *api.SessionState) bool { return s.Status == api.StatusRunning })
	r.m.Close()
	os.WriteFile(release, nil, 0o600)
	waitFor(t, "the turn's end in out.log", func() bool {
		b, _ := os.ReadFile(filepath.Join(r.cfg.StatePath(), "hold", id, hold.FileOutLog))
		return strings.Count(string(b), `"type":"result"`) == 2
	})
	r.start(r.options())
	u := r.usageOf(2)
	if u[0].Terminal != "alice" || u[1].Terminal != "bob" {
		t.Fatalf("rows of %q, %q; want alice, bob", u[0].Terminal, u[1].Terminal)
	}
	// A turn its agent begins itself after the restart: the last message's.
	r.again()
	if _, err := r.m.Send(context.Background(), id, "x BGREPORT", "carol"); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the report", func(s *api.SessionState) bool { return s.Last != nil && strings.HasPrefix(s.Last.Text, "report:") })
	for _, row := range r.usageOf(4)[2:] {
		if row.Terminal != "carol" {
			t.Errorf("row of %q, want carol", row.Terminal)
		}
	}
}

// Till the server that says whose a turn is is made (Options.Wired), a turn's usage waits: one
// that ends as the daemon starts is never counted to no one.
func TestUsageWaitsForWired(t *testing.T) {
	t.Parallel()
	wired := make(chan struct{})
	var early atomic.Bool
	r := newRig(t, func(_ *config.Config, o *Options) {
		o.Wired = wired
		o.Owner = func(string) (string, string) {
			select {
			case <-wired:
			default:
				early.Store(true)
			}
			return "kumo", ""
		}
		o.For = func(string, string) string {
			select {
			case <-wired:
			default:
				early.Store(true)
			}
			return "ch"
		}
	})
	id, _ := r.m.Create(context.Background(), api.NewSession{Cwd: r.cwd, Text: "hello"}, api.SourceIridium)
	r.waitState(id, "the reply", func(s *api.SessionState) bool { return s.Status == api.StatusIdle && s.Last != nil })
	time.Sleep(100 * time.Millisecond)
	if u, _ := r.store.UsageSince(0); len(u) != 0 {
		t.Fatalf("usage before the server: %+v", u)
	}
	close(wired)
	u := r.usageOf(1)
	if u[0].Terminal != "kumo" || u[0].Channel != "ch" || early.Load() {
		t.Fatalf("row %+v (asked early: %v)", u[0], early.Load())
	}
}

// A task with no known payer still starts a reporting turn when it finishes.
func TestBackgroundReportWithoutSource(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	id, err := r.m.Create(t.Context(), api.NewSession{Cwd: r.cwd, Text: "build BGSTAY"}, "")
	if err != nil {
		t.Fatal(err)
	}
	st := r.waitState(id, "waiting for the build", func(st *api.SessionState) bool {
		return st.Status == api.StatusIdle && len(st.Tasks) == 1
	})
	start := make(chan Notice, 1)
	r.m.Watch(func(n Notice) {
		if n.Session == id && n.Kind == NoticeTurnStart {
			start <- n
		}
	})
	if err := r.m.StopTask(t.Context(), id, st.Tasks[0].ID); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-start:
		if n.From != "" || n.Input != "" || !n.Background {
			t.Fatalf("report start: %+v", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no reporting turn")
	}
}
