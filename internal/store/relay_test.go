package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kumoSleeping/iridium/internal/search"
)

// v59 is the schema before the copies of what an agent said elsewhere were marked (migration 60).
const v59 = 59

// relayRows writes a channel's messages into db at v59: each "seq kind author text data ref".
type relayRow struct {
	ch     string
	seq    int64
	kind   string
	author string
	text   string
	data   string
	ref    string
}

func putRelayRows(t *testing.T, db *sql.DB, rows []relayRow) {
	t.Helper()
	for _, r := range rows {
		res, err := db.Exec(`INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone)
			VALUES (?, ?, ?, '', ?, ?, ?, ?, '', 0, ?, 0, 0)`, r.ch, r.seq, r.author, r.kind, r.text, r.data, r.ref, 1000+r.seq)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		if _, err := db.Exec(`INSERT INTO channel_fts (rowid, terms) VALUES (?, ?)`, id, search.Terms(r.text)); err != nil {
			t.Fatal(err)
		}
	}
}

// Migration 60: in a session's own channel, what its agent said in
// another channel too is marked so (the same words, their block in the stretch the other names;
// a twin's own message by its ref), and nothing else is: not the same words outside the stretch,
// not other words in it, not a person's. A session started for a channel and in it still, in
// whose own nobody else ever spoke and with no call open, has its words and work there dropped
// (their numbers kept, their words and index gone), its asks kept; one a person spoke to, one with
// a call open, one that left the channel, and the other channels are as they were. Run again, it
// changes nothing.
func TestMigrateCopiesSaidElsewhere(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iridium.db")
	db := openAt(t, path, v59)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO channels (id, name, cwd, machine, creator, created_at) VALUES ('room', 'room', '/w', '', 'u', 1)`)
	said := func(session, block string) string { return fmt.Sprintf(`{"session":%q,"block":%q}`, session, block) }
	sent := func(session string, from, to int) string {
		return fmt.Sprintf(`{"session":%q,"from":%d,"to":%d,"sent":true}`, session, from, to)
	}
	const mixed, member, spoken, busy, left = "s-mixed", "s-member", "s-spoken", "s-busy", "s-left"
	ag := oldAgentMember
	putRelayRows(t, db, []relayRow{
		// A session of its own conversation that answered in room too.
		{mixed, 1, "user", "ir_web/u", "hello", "", "in-1"},
		{mixed, 2, "said", ag(mixed), "ok hello", said(mixed, "5.0"), "b:s-mixed:5.0"},
		{mixed, 3, "said", ag(mixed), "answer for the room", said(mixed, "12.0"), "b:s-mixed:12.0"},
		{mixed, 4, "work", ag(mixed), "", `{"session":"s-mixed","work":{"steps":2}}`, "w:s-mixed:1"},
		{mixed, 5, "said", ag(mixed), "answer for the room", said(mixed, "30.0"), "b:s-mixed:30.0"},
		{mixed, 6, "said", ag(mixed), "my own words", said(mixed, "40.0"), "b:s-mixed:40.0"},
		{"room", 1, "user", "ir_web/u", "@mixed look", "", "in-2"},
		{"room", 2, "said", ag(mixed), "answer for the room", sent(mixed, 10, 14), "in-3"},
		{"room", 3, "work", ag(mixed), "", `{"session":"s-mixed","sent":true,"work":{"steps":2}}`, "t:s-mixed:4"},
		{"room", 4, "said", ag(mixed), "words sent with ir", sent(mixed, 38, 45), "in-4"},
		// Started for room, nobody else ever spoke in its own.
		{member, 1, "said", ag(member), "copy one", said(member, "3.0"), "b:s-member:3.0"},
		{member, 2, "work", ag(member), "", `{"session":"s-member","work":{"steps":1}}`, "w:s-member:1"},
		{member, 3, "ask", ag(member), "may I?", `{"session":"s-member","card":"ask:s-member:1"}`, "ask:s-member:1"},
		{member, 4, "said", ag(member), "copy two", said(member, "9.0"), "b:s-member:9.0"},
		{member, 5, "note", "iridium", "a line", "", ""},
		{"room", 5, "said", ag(member), "copy one", sent(member, 0, 5), "in-5"},
		// Started for room too, a person spoke to it in its own.
		{spoken, 1, "user", "ir_web/u", "just us", "", "in-6"},
		{spoken, 2, "said", ag(spoken), "ok just us", said(spoken, "2.0"), "b:s-spoken:2.0"},
		// Started for room, a call open.
		{busy, 1, "said", ag(busy), "busy words", said(busy, "2.0"), "b:s-busy:2.0"},
		// Started for room, out of it since.
		{left, 1, "said", ag(left), "left words", said(left, "2.0"), "b:s-left:2.0"},
	})
	for _, id := range []string{member, spoken, busy, left} {
		exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, "spawned:"+id, `{"by":"s-mixed","channel":"room"}`)
		if id != left {
			exec(`INSERT INTO channel_members (channel, member, triggers, send, seen, joined_at) VALUES ('room', ?, '[]', '', 0, 1)`, ag(id))
		}
	}
	exec(`INSERT INTO meta (key, value) VALUES ('calls:s-busy', '[{"channel":"room","seq":1}]')`)
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v, _ := s.Version(); v != len(schema) {
		t.Fatalf("version %d", v)
	}
	if _, err := os.Stat(fmt.Sprintf("%s.v%d.bak", path, v59)); err != nil {
		t.Errorf("no copy before the migration: %v", err)
	}
	type want struct {
		saidIn string
		gone   bool
	}
	check := func() {
		t.Helper()
		for _, c := range []struct {
			ch  string
			seq int64
			want
		}{
			{mixed, 1, want{}}, {mixed, 2, want{}}, {mixed, 3, want{saidIn: "room"}}, {mixed, 4, want{saidIn: "room"}},
			{mixed, 5, want{}}, {mixed, 6, want{}},
			{"room", 1, want{}}, {"room", 2, want{}}, {"room", 3, want{}}, {"room", 4, want{}}, {"room", 5, want{}},
			{member, 1, want{saidIn: "room", gone: true}}, {member, 2, want{gone: true}}, {member, 3, want{}},
			{member, 4, want{gone: true}}, {member, 5, want{}},
			{spoken, 1, want{}}, {spoken, 2, want{}}, {busy, 1, want{}}, {left, 1, want{}},
		} {
			m, ok, err := s.ChannelMessage(c.ch, c.seq)
			if err != nil || !ok {
				t.Fatalf("%s %d: %v %v", c.ch, c.seq, ok, err)
			}
			var saidIn string
			_ = s.db.QueryRow(`SELECT said_in FROM channel_messages WHERE channel = ? AND seq = ?`, c.ch, c.seq).Scan(&saidIn)
			if saidIn != c.saidIn || m.Gone != c.gone || (c.gone && (m.Text != "" || m.Data != "" || m.Ref == "")) || (!c.gone && m.Text == "" && m.Kind != "work") {
				t.Errorf("%s %d: %+v, want %+v", c.ch, c.seq, m, c.want)
			}
		}
		if found, _ := s.SearchChannelMessages(member, "copy", 10); len(found) != 0 {
			t.Errorf("found in the member's own still: %+v", found)
		}
		// A new message of the member's own channel gets the next number, never one of before.
		if seq, _, err := s.AddChannelMessage(ChannelMessage{Channel: member, Author: ag(member), Kind: "said", Text: "new", Ref: "b:s-member:99.0"}); err != nil || seq < 6 {
			t.Errorf("next number in the member's own: %d %v", seq, err)
		} else if err := s.DropChannelMessage(member, seq); err != nil {
			t.Fatal(err)
		}
	}
	check()
	// Again: nothing more is marked or dropped. The busy one's call is in meta as at schema 60
	// (migration 65 made it a row of calls).
	if _, err := s.db.Exec(`INSERT INTO meta (key, value) VALUES ('calls:s-busy', '[{"channel":"room","seq":1}]')`); err != nil {
		t.Fatal(err)
	}
	if err := s.Tx(copiesSaidElsewhere); err != nil {
		t.Fatal(err)
	}
	check()
}
