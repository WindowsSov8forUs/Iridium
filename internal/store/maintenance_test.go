package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReferencedLinkIDsScansMessagesInputsProfilesAndMemories(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, err := s.db.Exec(`INSERT INTO channel_messages (channel, seq, author, kind, text, data, at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"ch-1", 1, "user-1", "user",
		"see ![plot](ir:aaaaaaaaaa) and <img src=\"internal:node/u/files/ch-1/bbbbbbbbbb\"/>",
		`{"files":[{"ref":"cccccccccc","name":"doc.pdf","path":"/tmp/doc.pdf"}]}`,
		1000,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO inputs (id, session, terminal, text, state, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		"in-1", "sess-1", "web", "queued attachment [a](ir:dddddddddd)", "queued", 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO profiles (key, intro, persona, avatar, background, at) VALUES (?, ?, ?, ?, ?, ?)`,
		"c:sess-1", "intro ir:eeeeeeeeee", "persona /links/ffffffffff", "ir:gggggggggg", "", 1000); err != nil {
		t.Fatal(err)
	}

	refs, err := s.ReferencedLinkIDs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"aaaaaaaaaa",
		"bbbbbbbbbb",
		"cccccccccc",
		"dddddddddd",
		"eeeeeeeeee",
		"ffffffffff",
		"gggggggggg",
	} {
		if !refs[want] {
			t.Errorf("expected link ID %q to be referenced, got %v", want, refs)
		}
	}
	if refs["hhhhhhhhhh"] {
		t.Errorf("unexpected unreferenced link ID in %v", refs)
	}
}

// The daemon's own upkeep drops what a stream was sent more than a day ago and gives its room back
// to the disk; the calls and the inputs stay, however old (they are who said each message). A
// database from before it could give room back does so once it was vacuumed (Settings › storage).
func TestAutoMaintain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	now := time.Now()
	ago := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	const day = 24 * time.Hour
	big := strings.Repeat("x", 64<<10)
	exec := func(st *Store, q string, args ...any) {
		t.Helper()
		if _, err := st.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// smaller: the database takes less room after the upkeep, with a megabyte of old rows to drop.
	smaller := func(st *Store) bool {
		t.Helper()
		for range 16 {
			exec(st, `INSERT INTO outbox (plugin, chat, type, data, at) VALUES ('satori', 'c', 'ev', ?, ?)`, big, ago(2*day))
		}
		before, err := st.DBStats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.AutoMaintainAt(ctx, now); err != nil {
			t.Fatal(err)
		}
		after, err := st.DBStats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return after.TotalBytes < before.TotalBytes
	}

	exec(st, `INSERT INTO outbox (plugin, chat, type, data, at) VALUES ('satori', 'c', 'ev', 'keep', ?)`, ago(time.Hour))
	exec(st, `INSERT INTO calls (session, channel, open, at) VALUES ('s1', 'c1', 0, ?), ('s1', 'c1', 0, ?), ('s1', 'c1', 1, ?)`, ago(10*day), ago(2*day), ago(10*day))
	exec(st, `INSERT INTO inputs (id, session, terminal, text, state, created_at) VALUES ('in-old', 's1', 'web', 'old', 'sent', ?), ('in-fresh', 's1', 'web', 'ok', 'sent', ?), ('in-queued', 's1', 'web', 'wait', 'queued', ?)`, ago(45*day), ago(5*day), ago(45*day))
	if !smaller(st) {
		t.Error("the room of the rows dropped not given back")
	}
	for table, want := range map[string]int{"outbox": 1, "calls": 3, "inputs": 3} {
		var n int
		if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d rows left (%v), want %d", table, n, err, want)
		}
	}

	old, err := Open(filepath.Join(dir, "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	exec(old, `PRAGMA auto_vacuum = NONE; VACUUM;`)
	if smaller(old) {
		t.Fatal("the old database is none: it gives room back already")
	}
	if err := old.Vacuum(ctx); err != nil {
		t.Fatal(err)
	}
	if !smaller(old) {
		t.Error("vacuumed, the old database gives no room back")
	}
}

func TestCleanupKeepsActiveSessions(t *testing.T) {
	t.Parallel()
	st, err := Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	now := time.Now().UnixMilli()
	before := now - 24*time.Hour.Milliseconds()
	oldAt := before - 1000

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := st.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO shown (agent, session, shown, size, at) VALUES ('claude', 'local-active', 1, 0, ?), ('claude', 'local-arch', 0, 0, ?), ('codex', 'remote-arch', 0, 0, ?)`, now, now, now)
	exec(`INSERT INTO meta (key, value) VALUES ('far:remote-far', '{"app":"peer"}'), ('far:remote-arch', '{"app":"peer"}')`)
	exec(`INSERT INTO channel_members (channel, member, joined_at) VALUES ('ch1', 'peerA/agent:remote-ch-pref', ?), ('ch1', 'agent:remote-ch-bare', ?), ('ch1', 'peerA/agent:remote-arch', ?)`, now, now, now)
	exec(`INSERT INTO injections (session, input, record, at) VALUES
		('local-active', 'i1', 'keep-local', ?),
		('local-active', 'i2', 'drop-expired', ?),
		('local-arch', 'i3', 'drop-local-arch', ?),
		('remote-far', 'i4', 'keep-far', ?),
		('remote-far', 'i5', 'drop-far-expired', ?),
		('remote-ch-pref', 'i6', 'keep-ch-pref', ?),
		('remote-ch-bare', 'i7', 'keep-ch-bare', ?),
		('remote-arch', 'i8', 'drop-remote-arch', ?),
		('absent', 'i9', 'drop-absent', ?)`,
		now, oldAt, now, now, oldAt, now, now, now, now)
	exec(`INSERT INTO inputs (id, session, terminal, text, state, created_at) VALUES
		('in-local-active-old', 'local-active', 'web', 'keep-local', 'sent', ?),
		('in-local-arch', 'local-arch', 'web', 'drop-local-arch', 'sent', ?),
		('in-local-arch-q', 'local-arch', 'web', 'keep-queued', 'queued', ?),
		('in-remote-far-old', 'remote-far', 'web', 'keep-far', 'sent', ?),
		('in-remote-ch-pref-old', 'remote-ch-pref', 'web', 'keep-ch-pref', 'sent', ?),
		('in-remote-ch-bare-old', 'remote-ch-bare', 'web', 'keep-ch-bare', 'sent', ?),
		('in-remote-arch', 'remote-arch', 'web', 'drop-remote-arch', 'sent', ?),
		('in-absent', 'absent', 'web', 'drop-absent', 'sent', ?)`,
		oldAt, now, oldAt, oldAt, oldAt, oldAt, now, now)

	scan, err := st.ScanMaintenance(ctx, before)
	if err != nil {
		t.Fatal(err)
	}
	if scan.InjectionsCount != 5 || scan.SentInputsCount != 3 {
		t.Fatalf("scan = (inj:%d, inputs:%d), want (5, 3)", scan.InjectionsCount, scan.SentInputsCount)
	}
	delInj, err := st.CleanArchivedInjections(ctx, before)
	if err != nil {
		t.Fatal(err)
	}
	if delInj != scan.InjectionsCount {
		t.Fatalf("CleanArchivedInjections deleted %d, scan reported %d", delInj, scan.InjectionsCount)
	}
	delInp, err := st.CleanTransientAndLegacy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if delInp != scan.SentInputsCount {
		t.Fatalf("CleanTransientAndLegacy deleted %d, scan reported %d", delInp, scan.SentInputsCount)
	}
	listIDs := func(q string) string {
		t.Helper()
		rows, err := st.db.QueryContext(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			got = append(got, id)
		}
		return strings.Join(got, ",")
	}
	if got := listIDs(`SELECT input FROM injections ORDER BY input`); got != "i1,i4,i6,i7" {
		t.Fatalf("remaining injections = %s, want i1,i4,i6,i7", got)
	}
	if got := listIDs(`SELECT id FROM inputs ORDER BY id`); got != "in-local-active-old,in-local-arch-q,in-remote-ch-bare-old,in-remote-ch-pref-old,in-remote-far-old" {
		t.Fatalf("remaining inputs = %s", got)
	}
}
