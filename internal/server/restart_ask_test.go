package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/store/storetest"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

// A daemon restarted while an agent called in a channel waits on a question it asked: the call is
// not told as one it gave no reply to (「无回复」) while the question is open; once it is answered,
// the agent's reply is said in the channel it was called in.
func TestRestartWithAskOpen(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0o700)
	cfg := config.Default()
	cfg.Listen = "127.0.0.1:0"
	cfg.StateDir = filepath.Join(root, "state")
	cfg.Socket = filepath.Join(root, "run", "ir.sock")
	cfg.ClaudeHome = filepath.Join(root, "claude")
	cfg.Programs = testagent.Programs(t, bin)
	work := filepath.Join(root, "work")
	os.MkdirAll(work, 0o700)
	os.MkdirAll(cfg.StateDir, 0o700)
	st, err := store.Open(storetest.Seeded(t, filepath.Join(cfg.StateDir, "iridium.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	l := &platform.Direct{}
	t.Cleanup(func() { testagent.KillAll(l, "iridium-test-") })
	c := stateClient(cfg.StatePath())
	state := func(base, id string) api.SessionState {
		var s api.SessionState
		call(t, c, "GET", base+"/v1/internal/sessions/"+id, nil, &s)
		return s
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}

	d := runDaemon(t, cfg, st, l)
	// A channel made with no agent, and an agent started for another channel asked into it (not
	// woken there but by its name: its words are said in it by its calls alone).
	var made satori.Channel
	if code := satAt(t, c, d.base, "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": atHost(work)}}, &made); code != 200 {
		t.Fatalf("channel: %d", code)
	}
	ch := made.ID
	home, _ := createAt(t, c, d.base, api.NewSession{Agent: api.AgentClaude, Cwd: atHost(work), Text: "own"})
	agent := agentAt(t, c, d.base, home)
	wait("its first turn", func() bool { s := state(d.base, agent); return s.Status == api.StatusIdle && s.Last != nil })
	if code := call(t, c, "POST", d.base+"/v1/internal/channels/"+ch+"/members", api.NewMember{Session: agent}, nil); code != 200 {
		t.Fatalf("invite: %d", code)
	}
	nick := d.srv.ch.ShownIn(ch, agent)
	_, r := sendAt(t, c, d.base, ch, api.Send{Text: "@" + nick + " QUESTION"})
	if r.Seq == 0 {
		t.Fatal("not sent")
	}
	wait("the question", func() bool { return state(d.base, agent).Status == api.StatusWaiting })
	d.stop()

	d = runDaemon(t, cfg, st, l)
	defer d.stop()
	var card string
	wait("the question again", func() bool {
		s := state(d.base, agent)
		if s.Live && len(s.Asks) == 1 && s.Asks[0].Card != nil {
			card = s.Asks[0].Card.ID
			return true
		}
		return false
	})
	// What runs once the sessions are taken up (relay.Missed), its answers done.
	d.srv.relay.SettleMissed()
	wait("its answers", func() bool { return !d.srv.relay.Answering(agent) })
	silent := func() []string {
		var out []string
		ms, _ := d.srv.ch.Between(ch, 0, 0, 200)
		for _, m := range ms {
			if m.Kind == channel.KindEvent && m.D.Event != nil && m.D.Event.Type == "silent" {
				out = append(out, m.Text)
			}
		}
		return out
	}
	if s := silent(); len(s) != 0 {
		t.Errorf("told it gave no reply, its question open: %v", s)
	}
	// The question answered: its reply is said in the channel it was called in.
	for _, b := range []string{"#0.1", "#1.0", "#submit"} {
		if code := satAt(t, c, d.base, "internal/button", map[string]any{"id": card + b}, nil); code != 200 {
			t.Fatalf("press %s: %d", b, code)
		}
	}
	var said string
	wait("its reply in the channel", func() bool {
		ms, _ := d.srv.ch.Between(ch, 0, 0, 200)
		for _, m := range ms {
			if m.Kind == channel.KindSaid && m.Author == ident.AgentOf(d.srv.self, agent) && strings.Contains(m.Text, "answers") {
				said = m.Text
				return true
			}
		}
		return false
	})
	if s := silent(); len(s) != 0 {
		t.Errorf("told it gave no reply: %v (it said %q)", s, said)
	}
}
