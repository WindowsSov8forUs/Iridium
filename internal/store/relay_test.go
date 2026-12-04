package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// Migration 60 (docs/relay.md steps 1, 2): in a session's own channel, what its agent said in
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
	ag := AgentMember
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
			if m.SaidIn != c.saidIn || m.Gone != c.gone || (c.gone && (m.Text != "" || m.Data != "" || m.Ref == "")) || (!c.gone && m.Text == "" && m.Kind != "work") {
				t.Errorf("%s %d: %+v, want %+v", c.ch, c.seq, m, c.want)
			}
		}
		if found, _ := s.SearchChannelMessages(member, "copy", 10, true); len(found) != 0 {
			t.Errorf("found in the member's own still: %+v", found)
		}
		if found, _ := s.SearchChannelMessages(mixed, "answer", 10, false); len(found) != 1 || found[0].Seq != 5 {
			t.Errorf("found in the mixed one's own: %+v", found)
		}
		if found, _ := s.SearchChannelMessages(mixed, "answer", 10, true); len(found) != 2 {
			t.Errorf("found in the mixed one's own, all: %+v", found)
		}
		if !s.ChannelMarked(mixed) || !s.ChannelOwnWords(mixed) || s.ChannelMarked(spoken) || s.ChannelOwnWords(member) {
			t.Errorf("marked, own words: the mixed one's %v %v, the spoken one's marked %v, the member's own words %v",
				s.ChannelMarked(mixed), s.ChannelOwnWords(mixed), s.ChannelMarked(spoken), s.ChannelOwnWords(member))
		}
		// A new message of the member's own channel gets the next number, never one of before.
		if seq, _, err := s.AddChannelMessage(ChannelMessage{Channel: member, Author: ag(member), Kind: "said", Text: "new", Ref: "b:s-member:99.0"}); err != nil || seq < 6 {
			t.Errorf("next number in the member's own: %d %v", seq, err)
		} else if err := s.DropChannelMessage(member, seq); err != nil {
			t.Fatal(err)
		}
	}
	check()
	// Again: nothing more is marked or dropped.
	if err := s.Tx(copiesSaidElsewhere); err != nil {
		t.Fatal(err)
	}
	check()
}

// How long migration 60 takes on a database of about 300 000 messages (IRIDIUM_MIGRATION_TIMING=1
// go test -run TestMigrateCopiesTiming -v ./internal/store): 200 sessions of 1000 messages each
// in their own channel, half of them answering in 30 channels of 3000 messages, 40 of them
// started for one.
func TestMigrateCopiesTiming(t *testing.T) {
	if os.Getenv("IRIDIUM_MIGRATION_TIMING") == "" {
		t.Skip("IRIDIUM_MIGRATION_TIMING=1 to run")
	}
	path := filepath.Join(t.TempDir(), "iridium.db")
	db := openAt(t, path, v59)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	ins, err := tx.Prepare(`INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone)
		VALUES (?, ?, ?, '', ?, ?, ?, ?, '', 0, ?, 0, 0)`)
	if err != nil {
		t.Fatal(err)
	}
	fts, err := tx.Prepare(`INSERT INTO channel_fts (rowid, terms) VALUES (?, ?)`)
	if err != nil {
		t.Fatal(err)
	}
	put := func(ch string, seq int64, author, kind, text, data, ref string) {
		res, err := ins.Exec(ch, seq, author, kind, text, data, ref, seq)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		if _, err := fts.Exec(id, search.Terms(text)); err != nil {
			t.Fatal(err)
		}
	}
	const sessions, own, rooms, roomSize = 200, 1000, 30, 3000
	filler := strings.Repeat("the quick brown fox jumps over the lazy dog ", 6)
	roomSeq := make([]int64, rooms)
	n := 0
	for i := range sessions {
		id := fmt.Sprintf("session-%04d", i)
		ag := AgentMember(id)
		member := i < 40
		room := fmt.Sprintf("room-%02d", i%rooms)
		if member {
			if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, "spawned:"+id, `{"channel":"`+room+`"}`); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(`INSERT INTO channel_members (channel, member, triggers, send, seen, joined_at) VALUES (?, ?, '[]', '', 0, 1)`, room, ag); err != nil {
				t.Fatal(err)
			}
		}
		for j := int64(1); j <= own; j++ {
			line := j * 10
			text := fmt.Sprintf("%d %d %s", i, j, filler)
			if j%2 == 1 && !member {
				put(id, j, "ir_web/u", "user", text, "", fmt.Sprintf("in-%d-%d", i, j))
			} else {
				put(id, j, ag, "said", text, fmt.Sprintf(`{"session":%q,"block":"%d.0","activity":{"bash":3,"cmds":{"go test":2}}}`, id, line), fmt.Sprintf("b:%s:%d.0", id, line))
			}
			n++
			// Half the sessions answered in a room: each of their words said there too.
			if (member || i%2 == 0) && j%2 == 0 && roomSeq[i%rooms] < roomSize {
				roomSeq[i%rooms]++
				put(room, roomSeq[i%rooms], ag, "said", text, fmt.Sprintf(`{"session":%q,"from":%d,"to":%d,"sent":true}`, id, line-5, line+5), fmt.Sprintf("in-r-%d-%d", i, j))
				n++
			}
		}
	}
	for r := range rooms {
		for roomSeq[r] < roomSize {
			roomSeq[r]++
			put(fmt.Sprintf("room-%02d", r), roomSeq[r], "ir_web/u", "user", filler, "", fmt.Sprintf("in-p-%d-%d", r, roomSeq[r]))
			n++
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	// What the copy before the migration (backup) takes alone.
	at := time.Now()
	if _, err := db.Exec(`VACUUM INTO ?`, filepath.Join(t.TempDir(), "copy.db")); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(path)
	t.Logf("a copy of the database (%d MB): %v", fi.Size()>>20, time.Since(at))
	db.Close()
	at = time.Now()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	took := time.Since(at)
	defer s.Close()
	var marked, gone int
	s.db.QueryRow(`SELECT COUNT(*) FROM channel_messages WHERE said_in != ''`).Scan(&marked)
	s.db.QueryRow(`SELECT COUNT(*) FROM channel_messages WHERE gone = 1`).Scan(&gone)
	t.Logf("%d messages: opened and migrated (with the copy before) in %v; %d marked, %d dropped", n, took, marked, gone)
	at = time.Now()
	if err := s.Tx(copiesSaidElsewhere); err != nil {
		t.Fatal(err)
	}
	t.Logf("the step alone, again: %v", time.Since(at))
}
