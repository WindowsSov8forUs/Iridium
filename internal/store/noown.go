package store

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
)

// No session is a channel (kumo, 2026-12-06; docs/route.md "升级"): what an older Iridium kept
// under a session's id as its own channel is cleared once, by NoOwn, the upgrade of 0.2.111,
// after MoveOwn (0.2.109) moved the conversations of those sessions to channels of their own.

// noOwnTables are the tables whose rows are a channel's, by its id in column channel: an old
// own channel's are deleted.
var noOwnTables = []string{"channel_messages", "channel_members", "channel_reads", "channel_ats", "channel_reactions", "channel_recalls", "calls"}

// noOwnCleared are the columns that name the channel a row was of, beside the row's own
// session: an old own channel's id there is cleared (”).
var noOwnCleared = []struct{ table, column string }{{"usage", "channel"}, {"injections", "channel"}, {"memories", "channel"}}

// noOwnNamed are the columns that name a channel and are left as they are where an old own
// channel's id is in them: a member's favourites and a basic login's channels, the session as
// the list has it; counted.
var noOwnNamed = []struct{ table, column string }{{"favorites", "channel"}, {"login_channels", "channel"}}

// NoOwnReport is what NoOwn did. Backup: the copy of the database made before it. IDs: how many
// session ids it cleared as channels. Deleted: rows deleted, by table ("meta.own", "meta.archived",
// "profiles.g", "avatars.g": the keys of those kinds). Cleared: "table.column", the rows whose
// column named one and is ” now. Moved: the sessions whose log still had a person's words,
// moved to a channel of their own as MoveOwn moves one. Promoted: the cards an old own channel
// had as a channel ("g:<id>", kept by MoveOwn under the channel it made) made that channel's
// own ("c:<channel>"), where it had none. Hidden: the channels MoveOwn made for a session with
// no row of its own in the list, archived (the list kept them out by "own:", which is gone).
// Scripts: the scripts of an old own channel, put on the channel it was moved to or dropped.
// Left: ids used as a channel that are no channel and no session's, left as they are. Named:
// "table.column", rows that name a session id where a channel is meant, left. Schema: what of
// the tables is dropped. Failed: the checks of a move that did not hold; with one, nothing was
// done.
type NoOwnReport struct {
	Backup   string         `json:"backup"`
	Ms       int64          `json:"ms"`
	IDs      int            `json:"ids"`
	Deleted  map[string]int `json:"deleted"`
	Cleared  map[string]int `json:"cleared"`
	Moved    []OwnMoved     `json:"moved"`
	Promoted []string       `json:"promoted"`
	Hidden   []string       `json:"hidden"`
	Scripts  []string       `json:"scripts"`
	Left     []string       `json:"left"`
	Named    map[string]int `json:"named"`
	Schema   []string       `json:"schema"`
	Failed   []string       `json:"failed"`
}

// ErrOwnFirst: NoOwn runs only after MoveOwn, which reads what it drops.
var ErrOwnFirst = fmt.Errorf("the move of the sessions that were their own channel (0.2.109) is not done yet")

// NoOwn clears every session id used as a channel (docs/route.md "升级"): the rows of the
// channels' tables under it (its messages and their place in the search index, members, reads,
// ats, reactions, recalls, calls), the channel it was named by elsewhere (usage, injections,
// memories, profile_told), its card as a channel ("g:"), "own:" and "archived:" keys; a log of
// one that still has a person's words is moved to a channel of its own instead, as MoveOwn
// moves one. Then drops said_in, its index and channel_sync. An id is a session's if
// isSession says so or its agent is a member or an author under it; ids that are neither are
// left and listed. hasRow (nil: none is hidden) says whether a session has a row of its own in
// the list; the channel MoveOwn made for one that has none is archived (not one at another
// computer of a session isSession does not know: that computer may be away). info and d as MoveOwn's.
//
// Run after MoveOwn (ErrOwnFirst before). The database is copied beside itself first (<its
// file>.v0.2.111.bak) when anything is to change but the schema; all of it is one transaction.
// Run again, it finds nothing and returns nil.
func (s *Store) NoOwn(d OwnDefaults, newID func() string, isSession, hasRow func(string) bool, info func(string) OwnInfo) (*NoOwnReport, error) {
	defer s.facesChanged()
	if s.Kept(ownDone) == "" && s.Kept("upgrade:0.2.109-own-channels") == "" {
		return nil, ErrOwnFirst
	}
	began := time.Now()
	rep := &NoOwnReport{Deleted: map[string]int{}, Cleared: map[string]int{}, Named: map[string]int{}}
	ids, left, people, err := s.noOwnIDs(isSession)
	if err != nil {
		return nil, err
	}
	rep.IDs, rep.Left = len(ids), left
	var own, cards int
	if err := s.db.QueryRow(`SELECT
			(SELECT COUNT(*) FROM meta WHERE substr(key, 1, 4) = 'own:'),
			(SELECT COUNT(*) FROM profiles WHERE substr(key, 1, 2) = 'g:' OR substr(key, 1, 4) = 'b:g:')
				+ (SELECT COUNT(*) FROM avatars WHERE substr(key, 1, 2) = 'g:' OR substr(key, 1, 4) = 'b:g:')`).Scan(&own, &cards); err != nil {
		return nil, err
	}
	data := len(ids) > 0 || own > 0 || cards > 0
	if data {
		infos := map[string]OwnInfo{}
		for _, id := range people {
			infos[id] = OwnInfo{}
			if info != nil {
				infos[id] = info(id)
			}
		}
		rep.Backup = s.path + ".v0.2.111.bak"
		if err := copyTo(s.db, rep.Backup); err != nil {
			return rep, fmt.Errorf("a copy before it: %w", err)
		}
		info = func(id string) OwnInfo { return infos[id] }
	}
	tx, err := s.db.Begin()
	if err != nil {
		return rep, err
	}
	defer tx.Rollback()
	if data {
		if err := noOwn(tx, rep, ids, people, d, newID, isSession, hasRow, info); err != nil {
			return rep, err
		}
		if len(rep.Failed) > 0 {
			return rep, fmt.Errorf("%d checks did not hold: nothing was done", len(rep.Failed))
		}
	}
	if err := noOwnSchema(tx, rep); err != nil {
		return rep, err
	}
	if !data && len(rep.Schema) == 0 {
		return nil, nil
	}
	if err := tx.Commit(); err != nil {
		return rep, err
	}
	rep.Ms = time.Since(began).Milliseconds()
	if !data {
		return nil, nil // a new database: its schema alone
	}
	return rep, nil
}

// noOwnIDs are the session ids used as a channel: in a table of channels' rows (noOwnTables, the
// scripts) or a column that names one (noOwnCleared, profile_told), and no row of channels.
// left: those of no session; people: the sessions among ids whose log has a person's words.
func (s *Store) noOwnIDs(isSession func(string) bool) (ids, left, people []string, err error) {
	var from []string
	for _, t := range append(noOwnTables, "channel_scripts", "script_runs", "profile_told") {
		from = append(from, "SELECT channel AS id FROM "+t)
	}
	for _, c := range noOwnCleared {
		from = append(from, fmt.Sprintf("SELECT %s FROM %s", c.column, c.table))
	}
	all, err := strs(s.db, `SELECT id FROM (`+strings.Join(from, " UNION ")+`) WHERE id != '' AND id NOT IN (SELECT id FROM channels) ORDER BY id`)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, id := range all {
		var sig, said int
		if err := s.db.QueryRow(`SELECT
				EXISTS (SELECT 1 FROM channel_members WHERE channel = ?1 AND member = ?2)
					OR EXISTS (SELECT 1 FROM channel_messages WHERE channel = ?1 AND author = ?2)
					OR EXISTS (SELECT 1 FROM usage WHERE channel = ?1 AND session = ?1)
					OR EXISTS (SELECT 1 FROM injections WHERE channel = ?1 AND session = ?1)
					OR EXISTS (SELECT 1 FROM memories WHERE channel = ?1 AND session = ?1)
					OR EXISTS (SELECT 1 FROM profile_told WHERE channel = ?1 AND session = ?1)
					OR EXISTS (SELECT 1 FROM calls WHERE channel = ?1 AND session = ?1),
				EXISTS (SELECT 1 FROM channel_messages WHERE channel = ?1 AND kind = 'user' AND gone = 0
					AND author NOT LIKE 'agent:%' AND author != 'terminal')`, id, oldAgentMember(id)).Scan(&sig, &said); err != nil {
			return nil, nil, nil, err
		}
		if sig == 0 && (isSession == nil || !isSession(id)) {
			left = append(left, id)
			continue
		}
		ids = append(ids, id)
		if said == 1 {
			people = append(people, id)
		}
	}
	return ids, left, people, nil
}

// noOwn does NoOwn's work on the rows, in tx.
func noOwn(tx *sql.Tx, rep *NoOwnReport, ids, people []string, d OwnDefaults, newID func() string, isSession, hasRow func(string) bool, info func(string) OwnInfo) error {
	count := func(key string, res sql.Result) {
		if n, _ := res.RowsAffected(); n > 0 {
			rep.Deleted[key] += int(n)
		}
	}
	exec := func(q string, args ...any) (sql.Result, error) { return tx.Exec(q, args...) }
	if _, err := exec(`CREATE TEMP TABLE noown_ids (id TEXT PRIMARY KEY)`); err != nil {
		return err
	}
	defer tx.Exec(`DROP TABLE IF EXISTS noown_ids`)
	for _, id := range ids {
		if _, err := exec(`INSERT INTO noown_ids (id) VALUES (?)`, id); err != nil {
			return err
		}
	}

	// A person's words still under a session's id (one MoveOwn left, or written after it): the
	// whole log moved to a channel of its own, as MoveOwn moves one, rather than deleted.
	if len(people) > 0 {
		if err := noOwnMove(tx, rep, people, d, newID, info); err != nil || len(rep.Failed) > 0 {
			return err
		}
	}
	own := map[string]string{}
	if err := each(tx, `SELECT substr(key, 5), value FROM meta WHERE substr(key, 1, 4) = 'own:'`, func(s, c string) { own[s] = c }); err != nil {
		return err
	}
	isChannel := func(id string) bool {
		var n int
		_ = tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM channels WHERE id = ?)`, id).Scan(&n)
		return n == 1
	}

	// The scripts of an old own channel: on the channel its session was moved to, if that has
	// none of the name; else dropped, their runs with them.
	type script struct{ ch, name string }
	var scripts []script
	if err := each(tx, `SELECT channel, name FROM channel_scripts WHERE channel IN (SELECT id FROM noown_ids) ORDER BY channel, name`, func(c, n string) { scripts = append(scripts, script{c, n}) }); err != nil {
		return err
	}
	for _, sc := range scripts {
		to := own[sc.ch]
		var taken int
		if to != "" && isChannel(to) {
			if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM channel_scripts WHERE channel = ? AND name = ?)`, to, sc.name).Scan(&taken); err != nil {
				return err
			}
		}
		if to != "" && isChannel(to) && taken == 0 {
			for _, t := range []string{"channel_scripts", "script_runs"} {
				if _, err := exec(`UPDATE `+t+` SET channel = ? WHERE channel = ? AND name = ?`, to, sc.ch, sc.name); err != nil {
					return err
				}
			}
			rep.Scripts = append(rep.Scripts, fmt.Sprintf("%s/%s: on channel %s", sc.ch, sc.name, to))
			continue
		}
		rep.Scripts = append(rep.Scripts, fmt.Sprintf("%s/%s: dropped", sc.ch, sc.name))
	}
	for _, t := range []string{"channel_scripts", "script_runs"} {
		res, err := exec(`DELETE FROM ` + t + ` WHERE channel IN (SELECT id FROM noown_ids)`)
		if err != nil {
			return err
		}
		count(t, res)
	}

	// The channel MoveOwn made for a session with no row of its own (a subagent, one no longer on
	// disk): kept out of the list by "own:" till now; archived. Not one at another computer whose
	// session is not known now: that computer may be away.
	if hasRow != nil {
		var sessions []string
		for s := range own {
			sessions = append(sessions, s)
		}
		sort.Strings(sessions)
		for _, s := range sessions {
			ch := own[s]
			if hasRow(s) || !isChannel(ch) {
				continue
			}
			var machine string
			_ = tx.QueryRow(`SELECT machine FROM channels WHERE id = ?`, ch).Scan(&machine)
			if machine != "" && (isSession == nil || !isSession(s)) {
				continue
			}
			var shown sql.NullInt64
			_ = tx.QueryRow(`SELECT shown FROM shown WHERE agent = '' AND session = ?`, ch).Scan(&shown)
			if shown.Valid && shown.Int64 == 0 {
				continue
			}
			if _, err := exec(`INSERT INTO shown (agent, session, shown, size, quiet_until, at) VALUES ('', ?, 0, 0, 0, ?)
				ON CONFLICT (agent, session) DO UPDATE SET shown = 0, at = excluded.at`, ch, now()); err != nil {
				return err
			}
			rep.Hidden = append(rep.Hidden, fmt.Sprintf("%s (of session %s)", ch, s))
		}
	}

	// A card as a channel ("g:<id>", "b:g:<id>"): MoveOwn kept an old own channel's under the
	// channel it made, where nothing reads it; that channel's own card ("c:") if it has none.
	// The rest (a session's own channel's, set since) go.
	for _, t := range []string{"profiles", "avatars"} {
		var keys []string
		if err := each(tx, `SELECT key, '' FROM `+t+` WHERE substr(key, 1, 2) = 'g:' OR substr(key, 1, 4) = 'b:g:' ORDER BY key`, func(k, _ string) { keys = append(keys, k) }); err != nil {
			return err
		}
		for _, k := range keys {
			pre, id := "", strings.TrimPrefix(k, "g:")
			if rest, ok := strings.CutPrefix(k, "b:g:"); ok {
				pre, id = "b:", rest
			}
			if !isChannel(id) {
				continue
			}
			res, err := exec(`UPDATE OR IGNORE `+t+` SET key = ? WHERE key = ?`, pre+ChannelProfileKey(id), k)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				rep.Promoted = append(rep.Promoted, fmt.Sprintf("%s %s → %s", t, k, pre+ChannelProfileKey(id)))
			}
		}
		res, err := exec(`DELETE FROM ` + t + ` WHERE substr(key, 1, 2) = 'g:' OR substr(key, 1, 4) = 'b:g:'`)
		if err != nil {
			return err
		}
		count(t+".g", res)
	}

	// The rows of the old own channels.
	res, err := exec(`DELETE FROM channel_fts WHERE rowid IN (SELECT rowid FROM channel_messages WHERE channel IN (SELECT id FROM noown_ids))`)
	if err != nil {
		return err
	}
	count("channel_fts", res)
	for _, t := range noOwnTables {
		res, err := exec(`DELETE FROM ` + t + ` WHERE channel IN (SELECT id FROM noown_ids)`)
		if err != nil {
			return err
		}
		count(t, res)
	}
	res, err = exec(`DELETE FROM profile_told WHERE channel IN (SELECT id FROM noown_ids)`)
	if err != nil {
		return err
	}
	count("profile_told", res)
	for _, c := range noOwnCleared {
		res, err := exec(fmt.Sprintf(`UPDATE %[1]s SET %[2]s = '' WHERE %[2]s IN (SELECT id FROM noown_ids)`, c.table, c.column))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			rep.Cleared[c.table+"."+c.column] = int(n)
		}
	}
	// Kept by channel: who was archived out of one ("archived:<channel>/<member>"); and where
	// a session was moved to ("own:<session>"), read by nothing now.
	res, err = exec(`DELETE FROM meta WHERE substr(key, 1, 9) = 'archived:' AND instr(key, '/') > 0
		AND substr(key, 10, instr(key, '/') - 10) IN (SELECT id FROM noown_ids)`)
	if err != nil {
		return err
	}
	count("meta.archived", res)
	res, err = exec(`DELETE FROM meta WHERE substr(key, 1, 4) = 'own:'`)
	if err != nil {
		return err
	}
	count("meta.own", res)
	for _, c := range noOwnNamed {
		var n int
		if err := tx.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM %[1]s WHERE %[2]s IN (SELECT id FROM noown_ids)`, c.table, c.column)).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			rep.Named[c.table+"."+c.column] = n
		}
	}
	return nil
}

// noOwnMove moves the logs of sessions (each with a person's words in it) to channels of their
// own, as MoveOwn's moveOne does, checked as it checks; what names one of them as a channel
// names its channel (moveRest).
func noOwnMove(tx *sql.Tx, rep *NoOwnReport, sessions []string, d OwnDefaults, newID func() string, info func(string) OwnInfo) error {
	// moveOne reads and marks said_in: back for it, if a run before dropped it (dropped again at
	// the end).
	if has, err := hasColumn(tx, "channel_messages", "said_in"); err != nil {
		return err
	} else if !has {
		if _, err := tx.Exec(`ALTER TABLE channel_messages ADD COLUMN said_in TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE TEMP TABLE own_map (session TEXT PRIMARY KEY, channel TEXT NOT NULL)`); err != nil {
		return err
	}
	defer tx.Exec(`DROP TABLE IF EXISTS own_map`)
	check := &OwnReport{}
	for _, id := range sessions {
		m, sum, err := moveOne(tx, id, newID(), info(id), d)
		if err != nil {
			return fmt.Errorf("session %s: %w", id, err)
		}
		rep.Moved = append(rep.Moved, m)
		if err := checkOne(tx, m, sum, check); err != nil {
			return err
		}
	}
	rep.Failed = append(rep.Failed, check.Failed...)
	if len(rep.Failed) > 0 {
		return nil
	}
	return moveRest(tx)
}

// noOwnSchema drops what only the old own channels had: the mark of a message said in another
// channel too (said_in, its index), and how far a session's record was read into its own
// (channel_sync). Neither is read but by MoveOwn and the step of migration 60, done before.
func noOwnSchema(tx *sql.Tx, rep *NoOwnReport) error {
	var idx, sync int
	if err := tx.QueryRow(`SELECT
			EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = 'channel_messages_said_in'),
			EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'channel_sync')`).Scan(&idx, &sync); err != nil {
		return err
	}
	if idx == 1 {
		if _, err := tx.Exec(`DROP INDEX channel_messages_said_in`); err != nil {
			return err
		}
		rep.Schema = append(rep.Schema, "index channel_messages_said_in")
	}
	if has, err := hasColumn(tx, "channel_messages", "said_in"); err != nil {
		return err
	} else if has {
		if _, err := tx.Exec(`ALTER TABLE channel_messages DROP COLUMN said_in`); err != nil {
			return err
		}
		rep.Schema = append(rep.Schema, "column channel_messages.said_in")
	}
	if sync == 1 {
		if _, err := tx.Exec(`DROP TABLE channel_sync`); err != nil {
			return err
		}
		rep.Schema = append(rep.Schema, "table channel_sync")
	}
	return nil
}

// hasColumn: table has column.
func hasColumn(tx *sql.Tx, table, column string) (bool, error) {
	var n int
	err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n)
	return n > 0, err
}

// Text is the report as a person reads it.
func (r NoOwnReport) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "copy made before it: %s (%d ms in all)\n", r.Backup, r.Ms)
	fmt.Fprintf(&b, "session ids cleared as channels: %d\n", r.IDs)
	counts := func(title string, m map[string]int) {
		if len(m) == 0 {
			return
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintf(&b, "%s:\n", title)
		for _, k := range keys {
			fmt.Fprintf(&b, "  %s: %d\n", k, m[k])
		}
	}
	list := func(title string, xs []string) {
		if len(xs) == 0 {
			return
		}
		fmt.Fprintf(&b, "%s: %d\n", title, len(xs))
		for _, x := range xs {
			fmt.Fprintf(&b, "  %s\n", x)
		}
	}
	counts("rows deleted, by table", r.Deleted)
	counts("rows whose channel was cleared", r.Cleared)
	var moved []string
	for _, m := range r.Moved {
		moved = append(moved, fmt.Sprintf("session %s → channel %s: %d messages moved, %d copied, %d kept", m.Session, m.Channel, m.Moved, m.Copied, m.Kept))
	}
	list("sessions with a person's words moved to a channel", moved)
	list("cards made their channel's", r.Promoted)
	list("channels archived (their session has no row)", r.Hidden)
	list("scripts", r.Scripts)
	list("ids used as a channel, of no channel and no session: left", r.Left)
	counts("rows that name a session where a channel is meant: left", r.Named)
	list("dropped", r.Schema)
	if len(r.Failed) == 0 {
		b.WriteString("checks: all hold\n")
	} else {
		list("checks failed", r.Failed)
	}
	return b.String()
}
