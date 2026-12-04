package server

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

// oldSession is the id of the session testdata/own has: one that is its own channel, as the
// daemon before 2026-12-05 left it; foundSession, one Iridium only found on disk.
const (
	oldSession   = "ee7582c5-9ff1-4194-be61-047fb11ee34c"
	foundSession = "agent-a0b1c2d3e4f5a6b7c"
)

// putOldSession puts testdata/own into the state at cfg (its database at path, not yet used by
// any daemon): the session's rows as that daemon wrote them, what the manager keeps of a hosted
// session on disk (in folder work), and its agent's record where its agent looks for it.
func putOldSession(t *testing.T, cfg config.Config, path, work string) {
	t.Helper()
	rows, err := os.ReadFile("testdata/own/rows.sql")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(string(rows)); err != nil {
		t.Fatal(err)
	}
	record, err := os.ReadFile("testdata/own/record.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range map[string][]byte{
		filepath.Join(cfg.StateDir, "hold", oldSession, "session.json"):                                    fmt.Appendf(nil, `{"id":%q,"agent":"claude","cwd":%q,"created":1796416216742}`, oldSession, work),
		filepath.Join(cfg.ClaudeHome, "projects", strings.ReplaceAll(work, "/", "-"), oldSession+".jsonl"): record,
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// rowsOf is every row of every table of the database at path, as text.
func rowsOf(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	names, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'channel_fts_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for names.Next() {
		var n string
		names.Scan(&n)
		tables = append(tables, n)
	}
	names.Close()
	var b strings.Builder
	for _, table := range tables {
		rows, err := db.Query(`SELECT rowid, * FROM ` + table + ` ORDER BY rowid`)
		if err != nil {
			t.Fatal(table, err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			for i := range vals {
				vals[i] = new(any)
			}
			rows.Scan(vals...)
			fmt.Fprintf(&b, "%s", table)
			for _, v := range vals {
				fmt.Fprintf(&b, "\x00%v", *v.(*any))
			}
			b.WriteString("\n")
		}
		rows.Close()
	}
	return b.String()
}

// A session that is its own channel, in the state a daemon starts on, is moved as it starts
// (docs/relay.md "旧会话"): its conversation is a channel's of a new id, every message under the
// number it had; the session is that channel's member, with a record of its own and no row in the
// list; what a person says in the channel next wakes it and is answered there. The database as it
// was is kept beside it, the report in the state folder. A second start moves nothing. A move one
// of whose checks does not hold leaves the database as it was.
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
	defer st.Close()
	putOldSession(t, cfg, path, work)
	old := oldSession
	l := &platform.Direct{}
	t.Cleanup(func() { testagent.KillAll(l, "iridium-test-") })
	c := &http.Client{Timeout: 10 * time.Second}
	// said waits for a message of channel ch with these parts, and gives the channel's messages.
	said := func(ch string, parts ...string) []store.ChannelMessage {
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
	before := said(old, "Here is what I found")
	if len(before) != 5 {
		t.Fatalf("the old session shows %d messages: %+v", len(before), before)
	}
	report, backup := filepath.Join(cfg.StateDir, "iridium.own.txt"), path+".own.bak"

	// A check that does not hold (the channel made for it has a message already: the id given
	// for it is the found session's): an error, the checks that failed told, nothing moved.
	was := rowsOf(t, path)
	d0 := store.OwnDefaults{Everyone: channel.Everyone, PersonRow: channel.PersonRow, AgentOn: channel.EncodeTriggers(channel.EveryoneOn)}
	rep, err := st.MoveOwn(d0, func() string { return foundSession }, nil)
	if err == nil || rep == nil || len(rep.Failed) == 0 {
		t.Fatalf("a move into a channel that has messages: %+v, %v", rep, err)
	}
	if now := rowsOf(t, path); now != was {
		t.Errorf("a move that failed changed the database:\n%s\nwas\n%s", now, was)
	}
	if st.OwnChannel(old) != "" {
		t.Errorf("a move that failed is kept")
	}

	// The daemon started on it.
	d := runDaemon(t, cfg, st, l)
	ch := st.OwnChannel(old)
	if ch == "" || ch == old {
		t.Fatalf("the channel it was moved to: %q", ch)
	}
	text, err := os.ReadFile(report)
	if err != nil || !strings.Contains(string(text), "sessions moved to a channel: 1 (0 with no name of their own)") || !strings.Contains(string(text), "checks: all hold") ||
		!strings.Contains(string(text), "no session's") {
		t.Errorf("the report: %v\n%s", err, text)
	}
	t.Logf("\n%s", text)
	if info, err := os.Stat(backup); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the copy made before: %v %v", info, err)
	} else if rowsOf(t, backup) != was {
		t.Errorf("the copy made before is not the database as it was")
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
	// The session Iridium only found is as it was.
	if ms, err := st.ShownChannelMessages(foundSession, 0, 0, 1000); err != nil || len(ms) != 1 || st.OwnChannel(foundSession) != "" {
		t.Errorf("the found session: %+v (%v), moved to %q", ms, err, st.OwnChannel(foundSession))
	}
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
	now := said(ch, "ok: #", "third")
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
	d.stop()

	// A second start: nothing moved, no copy made, no report written.
	for _, p := range []string{report, backup} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	channels := func() string {
		all, err := st.Channels()
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, s := range all {
			ids = append(ids, s.ID)
		}
		return strings.Join(ids, " ")
	}
	had, shown := channels(), len(now)
	d = runDaemon(t, cfg, st, l)
	defer d.stop()
	for _, p := range []string{report, backup} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("a second start wrote %s (%v)", p, err)
		}
	}
	if got := channels(); got != had || st.OwnChannel(old) != ch {
		t.Errorf("a second start: channels %q (were %q), the session's %q (was %q)", got, had, st.OwnChannel(old), ch)
	}
	if ms, err := st.ShownChannelMessages(ch, 0, 0, 1000); err != nil || len(ms) != shown {
		t.Errorf("a second start: %d messages in the channel, %d before (%v)", len(ms), shown, err)
	}
}

// The move, tried on a copy of a database with no daemon (IR_OWN_DB: the file; it is only read):
// the copy, in a folder of this test's, is opened as a daemon opens it, and what the daemon does
// of it as it starts is done (the copy before, the move, its checks); the report is printed. No
// session is known here, so a channel made for a session nobody named has no name and no folder;
// what was moved and the checks are as the daemon's. Room for three times the database is needed
// where the test's folders are made (TMPDIR).
func TestMoveOwnOnCopy(t *testing.T) {
	src := os.Getenv("IR_OWN_DB")
	if src == "" {
		t.Skip("IR_OWN_DB: a copy of a database to try the sessions' move on")
	}
	cfg := config.Default()
	cfg.StateDir = t.TempDir()
	path := filepath.Join(cfg.StateDir, "iridium.db")
	for _, end := range []string{"", "-wal"} {
		in, err := os.Open(src + end)
		if err != nil {
			if end != "" {
				continue
			}
			t.Fatal(err)
		}
		out, err := os.OpenFile(path+end, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, err = io.Copy(out, in)
			out.Close()
		}
		in.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m, err := session.New(session.Options{Config: cfg, Store: st, Hub: hub.New(), Launcher: &platform.Direct{}, Exe: os.Args[0], UnitPrefix: "iridium-test-", Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.Load()
	MoveOwn(cfg, m, t.Logf)
	text, err := os.ReadFile(filepath.Join(cfg.StateDir, "iridium.own.txt"))
	if err != nil {
		t.Fatalf("no report (nothing to move, or moved before): %v", err)
	}
	t.Logf("\n%s", text)
	if !strings.Contains(string(text), "checks: all hold") {
		t.Errorf("the move was not made")
	}
}

// No session is a channel: what a person says to a session is said in a channel made for it,
// with the session as its member, and answered there. A session Iridium only found on this
// computer is taken up so (it was resumed as a channel of its own before 2026-12-05): the answer
// names the channel, what is said to the session next goes to the same one, and its own command
// (/clear) goes to it in no channel. No agent joins a session's own channel, and a channel is no
// agent to add to another.
func TestSpokenToSession(t *testing.T) {
	t.Parallel()
	// The session manager's discovery is this index, as the daemon's is.
	var ix *discover.Index
	srv, cfg, work := setupWith(t, func(o *session.Options) {
		empty := t.TempDir()
		ix = discover.New(discover.Options{ClaudeDir: o.Config.ClaudeHome, CodexHome: empty, PiSessions: empty, DshHome: empty, Store: o.Store, Hub: o.Hub, Procs: discover.ProcFS{Root: empty}, Logf: t.Logf, Settle: 10 * time.Millisecond})
		o.Discovery = ix
	})
	st := srv.st
	// A record Iridium did not write: a session of this folder, found.
	const found = "0c7a52d1-3e6b-4f0a-9d1c-5b2e8a4f6c3d"
	record, err := os.ReadFile("testdata/own/record.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	rec := strings.ReplaceAll(strings.ReplaceAll(string(record), "/the/folder/the/old/session/was/in", work), oldSession, found)
	p := filepath.Join(cfg.ClaudeHome, "projects", strings.ReplaceAll(work, "/", "-"), found+".jsonl")
	os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
	ix.SetOnChange(srv.m.Refresh)
	if err := ix.Start(); err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	srv.Discover = ix
	web := httptest.NewServer(srv.Handler(false))
	defer web.Close()
	d := struct{ base string }{web.URL}
	c := web.Client()
	row := func(id string) (api.Session, bool) {
		for _, s := range sessionsAt(t, c, d.base) {
			if s.ID == id {
				return s, true
			}
		}
		return api.Session{}, false
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		if s, ok := row(found); ok && !s.Hosted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the session is not found: %+v", sessionsAt(t, c, d.base))
		}
	}
	// said waits for words of the session's agent in channel ch with these parts.
	said := func(ch, by string, parts ...string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(30 * time.Millisecond) {
			ms, err := st.ShownChannelMessages(ch, 0, 0, 1000)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ms {
				ok := m.Kind == channel.KindSaid && m.Author == store.AgentMember(by) && !strings.Contains(m.Data, `"writing"`)
				for _, p := range parts {
					ok = ok && strings.Contains(m.Text, p)
				}
				if ok {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("no words of %s with %q in %s: %+v", by, parts, ch, ms)
			}
		}
	}
	post := func(path string, body string) int {
		req, _ := http.NewRequest("POST", d.base+path, strings.NewReader(body))
		req.Header.Set("Satori-Platform", "local")
		req.Header.Set("Satori-User-ID", "local")
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}

	// Spoken to: a channel is made for it in its folder, it is that channel's member, and it
	// answers there, given the words as a channel's turn.
	code, r := sendAt(t, c, d.base, found, api.Send{Text: "hello again"})
	ch := r.Session
	if code != 200 || ch == "" || ch == found {
		t.Fatalf("spoken to: %d %+v", code, r)
	}
	said(ch, found, "ok: #", "hello again")
	if a := agentAt(t, c, d.base, ch); a != found {
		t.Errorf("the channel's agent is %s", a)
	}
	if s, ok := row(ch); !ok || !s.Bare || s.Cwd != work {
		t.Errorf("the channel made for it: %+v", s)
	}
	if s, ok := row(found); !ok || !s.Hosted || s.Spawned == nil || s.Spawned.Channel != ch {
		t.Errorf("the session, its member: %+v %+v", s, s.Spawned)
	}
	if st.OwnChannel(found) != ch {
		t.Errorf("the channel kept for it: %q", st.OwnChannel(found))
	}
	// Its own channel is its record: what it held before, nothing of what was said in the
	// channel made for it.
	ms, err := st.ShownChannelMessages(found, 0, 0, 1000)
	if err != nil || len(ms) == 0 {
		t.Errorf("its own channel, its record from before: %+v (%v)", ms, err)
	}
	for _, m := range ms {
		if strings.Contains(m.Text, "hello again") {
			t.Errorf("its own channel shows what was said in the channel made for it: %+v", m)
		}
	}
	// Spoken to again: the same channel.
	if code, r := sendAt(t, c, d.base, found, api.Send{Text: "and once more"}); code != 200 || r.Session != ch {
		t.Fatalf("spoken to again: %d %+v, the channel %s", code, r, ch)
	}
	said(ch, found, "ok: #", "and once more")

	// No agent joins a session's own channel; a channel is no agent of another.
	if code := post("/v1/internal/channels/"+found+"/members", `{"agent":"claude"}`); code != 400 {
		t.Errorf("an agent added to a session: %d", code)
	}
	other, _ := createAt(t, c, d.base, api.NewSession{Cwd: work})
	if code := post("/v1/internal/channels/"+other+"/members", `{"session":"`+ch+`"}`); code != 400 {
		t.Errorf("a channel added to a channel as an agent: %d", code)
	}

	// Its own command goes to it in no channel: cleared, the session it goes on in is the
	// channel's member in its place, and no other channel is made.
	before := len(sessionsAt(t, c, d.base))
	code, r = sendAt(t, c, d.base, found, api.Send{Text: "/clear"})
	if code != 200 || !r.Command || r.Session == "" || r.Session == found || r.Session == ch {
		t.Fatalf("cleared: %d %+v", code, r)
	}
	if a := agentAt(t, c, d.base, ch); a != r.Session {
		t.Errorf("the channel's agent after the clear is %s, not %s", a, r.Session)
	}
	if now := len(sessionsAt(t, c, d.base)); now != before+1 {
		t.Errorf("%d rows after the clear, %d before: one more, the new session", now, before)
	}
}
