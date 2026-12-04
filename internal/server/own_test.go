package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

// A session that is its own channel, moved in a copy of the database (docs/relay.md "旧会话"),
// and the daemon run on that copy: its conversation is a channel's of a new id, every message
// under the number it had; the session is that channel's member, with a record of its own and no
// row in the list; what a person says in the channel next wakes it and is answered there. The
// database the copy was made of is as it was.
func TestOwnSessionMoved(t *testing.T) {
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
	path := filepath.Join(cfg.StateDir, "iridium.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	l := &platform.Direct{}
	t.Cleanup(func() { testagent.KillAll(l, "iridium-test-") })
	c := &http.Client{Timeout: 10 * time.Second}
	// said waits for a message of channel ch with these parts, and gives the channel's messages.
	said := func(st *store.Store, ch string, parts ...string) []store.ChannelMessage {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(30 * time.Millisecond) {
			ms, err := st.ShownChannelMessages(ch, 0, 0, 1000)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ms {
				ok := m.Kind == channel.KindSaid && !strings.Contains(m.Data, `"writing"`)
				for _, p := range parts {
					ok = ok && strings.Contains(m.Text, p)
				}
				if ok {
					return ms
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("no message with %q in %s: %+v", parts, ch, ms)
			}
		}
	}
	line := func(m store.ChannelMessage) string {
		return fmt.Sprintf("#%d %s %s %q", m.Seq, m.Author, m.Kind, m.Text)
	}

	d := runDaemon(t, cfg, st, l)
	old, _ := ownAt(t, d.srv, c, d.base, api.NewSession{Agent: api.AgentClaude, Cwd: work, Text: "first"})
	said(st, old, "ok: first")
	sendAt(t, c, d.base, old, api.Send{Text: "again FASTSTREAM"})
	before := said(st, old, "Here is what I found")
	if err := st.SetName(old, "an old chat"); err != nil {
		t.Fatal(err)
	}
	d.stop()

	// The rehearsal: on a copy, the database itself untouched.
	copied := filepath.Join(cfg.StateDir, "iridium.rehearsal.db")
	rep, err := st.RehearseOwn(copied, store.OwnDefaults{Everyone: channel.Everyone, PersonRow: channel.PersonRow, AgentOn: channel.EncodeTriggers(channel.EveryoneOn)},
		session.NewChannelID, func(string) store.OwnInfo { return store.OwnInfo{Cwd: work} })
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("\n%s", rep.Text())
	if len(rep.Failed) != 0 || len(rep.Moved) != 1 || rep.Moved[0].Session != old || !rep.Moved[0].Named {
		t.Fatalf("the report: %+v", rep)
	}
	if st.OwnChannel(old) != "" {
		t.Errorf("the database itself has the move")
	}
	if ms, err := st.ShownChannelMessages(old, 0, 0, 1000); err != nil || len(ms) != len(before) {
		t.Errorf("the database itself: %d messages of the session, %d before (%v)", len(ms), len(before), err)
	}
	if info, err := os.Stat(copied); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the copy's mode: %v %v", info, err)
	}
	st.Close()

	// The daemon on the copy.
	if err := os.Rename(copied, path); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path + "-wal", path + "-shm"} {
		os.Remove(p)
	}
	st, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ch := st.OwnChannel(old)
	if ch == "" || ch == old || ch != rep.Moved[0].Channel {
		t.Fatalf("the channel it was moved to: %q", ch)
	}
	after, err := st.ShownChannelMessages(ch, 0, 0, 1000)
	if err != nil || len(after) != len(before) {
		t.Fatalf("%d messages in the channel, %d in the session before (%v)", len(after), len(before), err)
	}
	for i := range before {
		if line(before[i]) != line(after[i]) || before[i].At != after[i].At {
			t.Errorf("message %d: %s, was %s", i, line(after[i]), line(before[i]))
		}
	}
	if own, err := st.ShownChannelMessages(old, 0, 0, 1000); err != nil || len(own) != 0 {
		t.Errorf("the session's own channel shows %d messages still (%v): %+v", len(own), err, own)
	}

	d = runDaemon(t, cfg, st, l)
	defer d.stop()
	list := sessionsAt(t, c, d.base)
	var room, agent *api.Session
	for i := range list {
		switch list[i].ID {
		case ch:
			room = &list[i]
		case old:
			agent = &list[i]
		}
	}
	if room == nil || !room.Bare || room.Title != "an old chat" || room.Cwd != work {
		t.Errorf("the channel as listed: %+v", room)
	}
	if agent == nil || agent.Spawned == nil || agent.Spawned.Channel != ch {
		t.Errorf("the session as listed: %+v", agent)
	}
	if !(satoriBackend{d.srv}).Aside(old) {
		t.Errorf("the session is a channel to ir and the apps still")
	}
	var ms api.ChannelMembers
	if code := call(t, c, "GET", d.base+"/v1/internal/channels/"+ch+"/members", nil, &ms); code != 200 {
		t.Fatalf("members: %d", code)
	}
	in := false
	for _, m := range ms.Members {
		in = in || m.Session == old
	}
	if !in {
		t.Errorf("the session is no member of its channel: %+v", ms.Members)
	}
	// Spoken to in the channel: answered there, as a channel's turn.
	if code, _ := sendAt(t, c, d.base, ch, api.Send{Text: "third"}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	now := said(st, ch, "ok: #", "third")
	if len(now) <= len(after) || now[len(after)].Kind != channel.KindUser || now[len(after)].Seq <= after[len(after)-1].Seq {
		t.Errorf("after it was spoken to: %+v", now[len(after):])
	}
	// What it wrote for that is marked as said there, a moment after it is said.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		own, err := st.ShownChannelMessages(old, 0, 0, 1000)
		if err == nil && len(own) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the session's own channel shows %d messages (%v): %+v", len(own), err, own)
		}
	}
}
