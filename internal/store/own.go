package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/search"
)

// The sessions that were their own channel (docs/route.md "升级"): a session started before
// 2026-12-05 was spoken to in the channel of its own id. An agent is a member of a channel that
// is no session's, and a session's own channel only keeps its record. MoveOwn makes the old ones
// as the new, once, as the daemon first starts with it: for each a channel of a new id, with what
// was said to the session and by it, the session its member.

// OwnInfo is what the sessions know of a session that the database does not: the name it goes
// by where nobody named it, the folder it runs in and the computer.
type OwnInfo struct {
	Name, Cwd, Machine string
}

// OwnDefaults are the rows a channel nobody changed has (channel.Service.Members), as written:
// Everyone the member everyone is, PersonRow a person's subscriptions, AgentOn the agent's.
type OwnDefaults struct {
	Everyone, PersonRow, AgentOn string
}

// OwnMoved is one session moved: the channel made for it; Moved the messages that are the
// channel's now as they were (people's, Iridium's, other agents'), Copied its agent's own (a copy
// in the channel, the session's marked as said there), Kept its agent's words said in another
// channel, which stay; Named: it had a name of its own.
type OwnMoved struct {
	Session string `json:"session"`
	Channel string `json:"channel"`
	Moved   int    `json:"moved"`
	Copied  int    `json:"copied"`
	Kept    int    `json:"kept"`
	Named   bool   `json:"named"`
}

// OwnReport is what the move did. Backup: the copy of the database made before it. Skipped: the
// channels looked at and left, by why. Rows: how many rows each table has more (or fewer) than
// before. Named: "table.column", the rows that still name a moved session by its id after it
// (where the session is meant, they are right to; where its channel was, they are what the move
// misses). Failed: the checks that did not hold; none: every message of every moved session is in
// its channel under the number it had, as it was. With one failed nothing was moved.
type OwnReport struct {
	Backup  string         `json:"backup"`
	Ms      int64          `json:"ms"`
	Moved   []OwnMoved     `json:"moved"`
	Skipped map[string]int `json:"skipped"`
	Rows    map[string]int `json:"rows"`
	Named   map[string]int `json:"named"`
	Failed  []string       `json:"failed"`
}

// ownKey is where the channel a session was moved to is kept: once moved, not moved again, and
// what named the session as a channel is led to it.
func ownKey(session string) string { return "own:" + session }

// ownDone is where it is kept that the move was made (when): it is made once.
const ownDone = "moved:own"

// MoveOwn moves every session that is its own channel to a channel of a new id (newID), once: a
// database it was made in (or that had none to move) is left alone, and nil is given. info is
// asked for what the database does not say of a session, before anything is written. The
// database is copied beside itself first (<its file>.own.bak, 0600, in place of one left by a
// move that failed); the move is one transaction, kept only if every check holds: with one that
// does not (the report says which, and an error is given), or any error, the database is as it
// was, and the next start tries again.
func (s *Store) MoveOwn(d OwnDefaults, newID func() string, info func(session string) OwnInfo) (*OwnReport, error) {
	defer s.facesChanged()
	defer s.msgs.changedAll()
	if s.Kept(ownDone) != "" {
		return nil, nil
	}
	began := time.Now()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { tx.Rollback() }()
	ids, err := ownCandidates(tx)
	if err != nil {
		return nil, err
	}
	infos := map[string]OwnInfo{}
	for _, id := range ids {
		if why, err := ownSkip(tx, id); err != nil {
			return nil, err
		} else if why == "" {
			infos[id] = OwnInfo{}
		}
	}
	done := func() error {
		if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, ownDone, strconv.FormatInt(now(), 10)); err != nil {
			return err
		}
		return tx.Commit()
	}
	if len(infos) == 0 {
		return nil, done() // none to move (a new database): no copy of it either
	}
	// Asked, and the copy made, with no transaction open: neither waits on the other.
	if err := tx.Rollback(); err != nil {
		return nil, err
	}
	if info != nil {
		for id := range infos {
			infos[id] = info(id)
		}
	}
	rep := &OwnReport{Backup: s.path + ".own.bak"}
	if err := copyTo(s.db, rep.Backup); err != nil {
		return rep, fmt.Errorf("a copy before the move: %w", err)
	}
	if tx, err = s.db.Begin(); err != nil {
		return rep, err
	}
	if err := moveOwn(tx, rep, d, newID, func(id string) OwnInfo { return infos[id] }); err != nil {
		return rep, err
	}
	rep.Ms = time.Since(began).Milliseconds()
	if len(rep.Failed) > 0 {
		return rep, fmt.Errorf("%d checks did not hold: nothing was moved", len(rep.Failed))
	}
	return rep, done()
}

// ownTables are the tables that name a channel in a column of theirs, where a moved session's
// id is its channel's from then on.
var ownTables = []struct{ table, column string }{
	{"channel_reactions", "channel"}, {"channel_recalls", "channel"}, {"channel_reads", "channel"},
	{"channel_ats", "channel"}, {"channel_scripts", "channel"}, {"script_runs", "channel"},
	{"favorites", "channel"}, {"login_channels", "channel"}, {"memories", "channel"},
	{"usage", "channel"}, {"injections", "channel"}, {"profile_told", "channel"},
	{"channel_messages", "said_in"},
	// What the list keeps of a row: the row is the channel's.
	{"names", "session"}, {"pins", "session"}, {"assignments", "session"}, {"session_colors", "session"},
	{"session_order", "session"}, {"session_at", "session"},
	// A plugin's chat bound to it: bound to where it is spoken to.
	{"chat_pointers", "session"}, {"chat_seen", "session"},
}

// moveOwn moves every session that is its own channel, in tx, and fills rep.
func moveOwn(tx *sql.Tx, rep *OwnReport, d OwnDefaults, newID func() string, info func(string) OwnInfo) error {
	rep.Skipped, rep.Rows, rep.Named = map[string]int{}, map[string]int{}, map[string]int{}
	before, err := tableRows(tx)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE TEMP TABLE own_map (session TEXT PRIMARY KEY, channel TEXT NOT NULL)`); err != nil {
		return err
	}
	defer tx.Exec(`DROP TABLE IF EXISTS own_map`)
	ids, err := ownCandidates(tx)
	if err != nil {
		return err
	}
	// Which are moved is said of them all as they are now, before any is: a session started for
	// another's own channel is that one's member whichever of the two comes first.
	var move []string
	for _, id := range ids {
		why, err := ownSkip(tx, id)
		if err != nil {
			return err
		}
		if why != "" {
			rep.Skipped[why]++
			continue
		}
		move = append(move, id)
	}
	for _, id := range move {
		m, sum, err := moveOne(tx, id, newID(), info(id), d)
		if err != nil {
			return fmt.Errorf("session %s: %w", id, err)
		}
		rep.Moved = append(rep.Moved, m)
		if err := checkOne(tx, m, sum, rep); err != nil {
			return err
		}
	}
	if err := moveRest(tx); err != nil {
		return err
	}
	after, err := tableRows(tx)
	if err != nil {
		return err
	}
	for t, n := range after {
		if n != before[t] {
			rep.Rows[t] = n - before[t]
		}
	}
	return ownNamed(tx, rep)
}

// ownCandidates are the channels that are no channel of their own and have something: a message,
// or their session's agent as a member written down.
func ownCandidates(tx *sql.Tx) ([]string, error) {
	return strs(tx, `SELECT channel FROM (
			SELECT DISTINCT channel FROM channel_messages
			UNION SELECT channel FROM channel_members WHERE member = 'agent:' || channel)
		WHERE channel NOT IN (SELECT id FROM channels) ORDER BY channel`)
}

// ownSkip is why channel id is left as it is; "": it is a session's own with a conversation in
// it, to be moved. One with another session's agent in it is that, said in or not: an agent is in
// no session's own channel after the move.
func ownSkip(tx *sql.Tx, id string) (string, error) {
	var done, session, said, people, others, shown int
	var spawned sql.NullString
	err := tx.QueryRow(`SELECT
			EXISTS (SELECT 1 FROM meta WHERE key = ?2 AND value != ''),
			EXISTS (SELECT 1 FROM channel_members WHERE channel = ?1 AND member = ?3)
				OR EXISTS (SELECT 1 FROM channel_messages WHERE channel = ?1 AND author = ?3),
			EXISTS (SELECT 1 FROM channel_messages WHERE channel = ?1 AND gone = 0 AND said_in = ''),
			EXISTS (SELECT 1 FROM channel_messages WHERE channel = ?1 AND gone = 0 AND kind = 'user'),
			EXISTS (SELECT 1 FROM channel_members WHERE channel = ?1 AND member LIKE 'agent:%' AND member != ?3),
			(SELECT COUNT(*) FROM shown WHERE session = ?1),
			(SELECT value FROM meta WHERE key = ?4)`,
		id, ownKey(id), oldAgentMember(id), "spawned:"+id).Scan(&done, &session, &said, &people, &others, &shown, &spawned)
	if err != nil {
		return "", err
	}
	switch {
	case done == 1:
		return "moved before", nil
	case session == 0:
		return "no session's (its agent neither a member nor an author in it)", nil
	case others == 1:
		return "", nil
	case said == 0:
		return "nothing said in it", nil
	}
	// Started for a channel and still in it, nobody having spoken in its own: a member, whose own
	// channel is its record already.
	var sp struct {
		Channel string `json:"channel"`
	}
	if spawned.Valid && json.Unmarshal([]byte(spawned.String), &sp) == nil && sp.Channel != "" && sp.Channel != id && people == 0 {
		var in int
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM channel_members WHERE channel = ? AND member = ?)`, sp.Channel, oldAgentMember(id)).Scan(&in); err != nil {
			return "", err
		}
		if in == 1 {
			return "a channel's member already", nil
		}
	}
	return "", nil
}

// ownRow is a message of a session's own channel as moveOne reads it.
type ownRow struct {
	rowid, seq                          int64
	author, name, kind, text, data, ref string
	origin                              string
	hop, at, edited                     int64
	gone                                bool
	saidIn                              string
}

// sumOf is what a message is to the check: its number, who said it, its kind, its words, when,
// whether it is gone.
func sumOf(r ownRow) uint64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%d\x00%s\x00%s\x00%s\x00%d\x00%t", r.seq, r.author, r.kind, r.text, r.at, r.gone)
	return h.Sum64()
}

// moveOne moves session's conversation to channel ch, made for it. sum: its messages that are
// the channel's after it, summed (sumOf), for checkOne.
func moveOne(tx *sql.Tx, session, ch string, info OwnInfo, d OwnDefaults) (OwnMoved, uint64, error) {
	m := OwnMoved{Session: session, Channel: ch}
	agent := oldAgentMember(session)
	var name, creator sql.NullString
	var created, last, joined sql.NullInt64
	var triggers sql.NullString
	var members int
	if err := tx.QueryRow(`SELECT
			(SELECT name FROM names WHERE session = ?1),
			(SELECT terminal FROM openers WHERE session = ?1),
			(SELECT MIN(at) FROM channel_messages WHERE channel = ?1),
			(SELECT MAX(seq) FROM channel_messages WHERE channel = ?1),
			(SELECT triggers FROM channel_members WHERE channel = ?1 AND member = ?2),
			(SELECT joined_at FROM channel_members WHERE channel = ?1 AND member = ?2),
			(SELECT COUNT(*) FROM channel_members WHERE channel = ?1)`, session, agent).
		Scan(&name, &creator, &created, &last, &triggers, &joined, &members); err != nil {
		return m, 0, err
	}
	m.Named = name.String != ""
	if !created.Valid {
		created.Int64 = now()
	}
	if _, err := tx.Exec(`INSERT INTO channels (id, name, cwd, machine, creator, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		ch, firstOf(name.String, info.Name), info.Cwd, info.Machine, creator.String, created.Int64); err != nil {
		return m, 0, err
	}
	// Its members: the people as they are in the session's own (a copy: its own keeps its rows,
	// as a member's own has them), the other agents moved, and the session itself, which wakes
	// on what it woke on.
	if members == 0 {
		if _, err := tx.Exec(`INSERT INTO channel_members (channel, member, triggers, seen, joined_at) VALUES (?, ?, ?, 0, ?)`,
			ch, d.Everyone, d.PersonRow, created.Int64); err != nil {
			return m, 0, err
		}
	}
	for _, q := range []string{
		`INSERT INTO channel_members (channel, member, triggers, seen, joined_at)
			SELECT ?2, member, triggers, seen, joined_at FROM channel_members WHERE channel = ?1 AND member NOT LIKE 'agent:%' ORDER BY joined_at, rowid`,
		`UPDATE channel_members SET channel = ?2 WHERE channel = ?1 AND member LIKE 'agent:%' AND member != ?3`,
	} {
		if _, err := tx.Exec(q, session, ch, agent); err != nil {
			return m, 0, err
		}
	}
	if !triggers.Valid {
		triggers.String = d.AgentOn
	}
	if !joined.Valid {
		joined.Int64 = created.Int64
	}
	if _, err := tx.Exec(`INSERT INTO channel_members (channel, member, triggers, seen, joined_at) VALUES (?, ?, ?, ?, ?)`,
		ch, agent, triggers.String, last.Int64, joined.Int64); err != nil {
		return m, 0, err
	}

	rows, err := tx.Query(`SELECT rowid, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone, said_in
		FROM channel_messages WHERE channel = ? ORDER BY seq`, session)
	if err != nil {
		return m, 0, err
	}
	var all []ownRow
	for rows.Next() {
		var r ownRow
		if err := rows.Scan(&r.rowid, &r.seq, &r.author, &r.name, &r.kind, &r.text, &r.data, &r.ref, &r.origin, &r.hop, &r.at, &r.edited, &r.gone, &r.saidIn); err != nil {
			rows.Close()
			return m, 0, err
		}
		all = append(all, r)
	}
	if err := rows.Close(); err != nil {
		return m, 0, err
	}
	var sum uint64
	// from: where in the agent's record what led to its words began: past the last words of the
	// turn before (Data.From of what an agent says in a channel).
	var from int64
	for _, r := range all {
		switch {
		case r.author != agent:
			// A person's, Iridium's, another agent's: the channel's, the row itself (its place in
			// the search index with it). A person's words name no record: they are no session's.
			data := r.data
			if r.kind == "user" {
				data = withoutRecord(data, session)
			}
			if _, err := tx.Exec(`UPDATE channel_messages SET channel = ?, data = ? WHERE rowid = ?`, ch, data, r.rowid); err != nil {
				return m, 0, err
			}
			m.Moved++
		case r.saidIn != "":
			// Said in another channel: that channel's, and its own keeps the copy.
			m.Kept++
			continue
		default:
			// The agent's own: a copy in the channel under the number it had; the words and the
			// work of its record are marked as said there, an ask and an error stay as both.
			data, ref := r.data, r.ref
			if r.kind == "said" || r.kind == "work" {
				at, final := blockOf(r.data)
				data = asSaidThere(r.data, r.kind == "said", from, at)
				if final && at >= 0 {
					from = at + 1
				}
				if ref != "" {
					ref = "own:" + session + ":" + strconv.FormatInt(r.seq, 10)
				}
			}
			res, err := tx.Exec(`INSERT INTO channel_messages (`+messageCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				ch, r.seq, r.author, r.name, r.kind, r.text, data, ref, r.origin, r.hop, r.at, r.edited, r.gone)
			if err != nil {
				return m, 0, err
			}
			if !r.gone {
				id, _ := res.LastInsertId()
				if _, err := tx.Exec(`INSERT INTO channel_fts (rowid, terms) VALUES (?, ?)`, id, search.Terms(indexed(r.text, data))); err != nil {
					return m, 0, err
				}
			}
			if r.kind == "said" || r.kind == "work" {
				if _, err := tx.Exec(`UPDATE channel_messages SET said_in = ? WHERE rowid = ?`, ch, r.rowid); err != nil {
					return m, 0, err
				}
			}
			m.Copied++
		}
		sum += sumOf(r)
	}

	// The list's row is the channel's: shown as the session was (archived with it). The session
	// is its member, and as any member not in the archive itself, or the channel brought back
	// would wake no one. At another computer the channel has who opened it, as one made there has.
	sp, _ := json.Marshal(map[string]string{"channel": ch})
	for _, q := range []string{
		`INSERT INTO shown (agent, session, shown, size, quiet_until, at)
			SELECT '', ?2, COALESCE(MAX(shown), 1), 0, 0, COALESCE(MAX(at), ?3) FROM shown WHERE session = ?1`,
		`UPDATE shown SET shown = 1, quiet_until = 0 WHERE session = ?1 AND shown = 0`,
		`INSERT OR IGNORE INTO openers (session, terminal, at) SELECT ?2, terminal, at FROM openers WHERE session = ?1 AND ?4 != ''`,
		`INSERT INTO meta (key, value) VALUES ('own:' || ?1, ?2) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		// It is one started for the channel. Started for another before and in it still (with a
		// conversation of its own beside; that channel may be a session's own, moved before this
		// one): where it was started stays as written. No longer in it: started for this one, by
		// whom it was.
		`INSERT INTO meta (key, value) VALUES ('spawned:' || ?1, ?5) ON CONFLICT (key) DO UPDATE
			SET value = CASE WHEN json_valid(meta.value) THEN json_set(meta.value, '$.channel', ?2) ELSE excluded.value END
			WHERE NOT json_valid(meta.value) OR NOT EXISTS (SELECT 1 FROM channel_members
				WHERE member = 'agent:' || ?1 AND channel NOT IN (?1, ?2) AND channel IN (json_extract(meta.value, '$.channel'),
					(SELECT channel FROM own_map WHERE session = json_extract(meta.value, '$.channel'))))`,
	} {
		if _, err := tx.Exec(q, session, ch, created.Int64, info.Machine, string(sp)); err != nil {
			return m, 0, err
		}
	}
	_, err = tx.Exec(`INSERT INTO own_map (session, channel) VALUES (?, ?)`, session, ch)
	return m, sum, err
}

// firstOf is the first of them that is not empty.
func firstOf(of ...string) string {
	for _, s := range of {
		if s != "" {
			return s
		}
	}
	return ""
}

// withoutRecord is a person's message's data without the place in session's record it had.
func withoutRecord(data, session string) string {
	if data == "" || !strings.Contains(data, `"block"`) {
		return data
	}
	var d map[string]json.RawMessage
	if json.Unmarshal([]byte(data), &d) != nil {
		return data
	}
	if string(d["session"]) == strconv.Quote(session) {
		delete(d, "session")
	}
	delete(d, "block")
	if len(d) == 0 {
		return ""
	}
	b, err := json.Marshal(d)
	if err != nil {
		return data
	}
	return string(b)
}

// blockOf is the line of its record a message's block is at (-1: none) and whether it is its
// turn's last words.
func blockOf(data string) (at int64, final bool) {
	var d struct {
		Block string `json:"block"`
		Final bool   `json:"final"`
	}
	if data == "" || json.Unmarshal([]byte(data), &d) != nil {
		return -1, false
	}
	line, _, _ := strings.Cut(d.Block, ".")
	n, err := strconv.ParseInt(line, 10, 64)
	if d.Block == "" || err != nil {
		return -1, d.Final
	}
	return n, d.Final
}

// asSaidThere is the data of the agent's message as the channel's copy has it (channel.Data of
// what an agent says where it is a member): sent there, no block of its own; words name the
// stretch of the record that led to them, from the turn's beginning to their own line.
func asSaidThere(data string, words bool, from, at int64) string {
	d := map[string]json.RawMessage{}
	if data != "" && json.Unmarshal([]byte(data), &d) != nil {
		return data
	}
	if len(d) == 0 {
		return data // a message taken back: nothing of it is left
	}
	delete(d, "block")
	d["sent"] = json.RawMessage("true")
	if words && at >= 0 {
		d["from"] = json.RawMessage(strconv.FormatInt(from, 10))
		d["to"] = json.RawMessage(strconv.FormatInt(at, 10))
	}
	b, err := json.Marshal(d)
	if err != nil {
		return data
	}
	return string(b)
}

// checkOne: every message of the session's that is the channel's now is there under its number
// as it was, and nothing a person said is left in the session's own.
func checkOne(tx *sql.Tx, m OwnMoved, sum uint64, rep *OwnReport) error {
	rows, err := tx.Query(`SELECT seq, author, kind, text, at, gone FROM channel_messages WHERE channel = ?`, m.Channel)
	if err != nil {
		return err
	}
	defer rows.Close()
	var got uint64
	n := 0
	for rows.Next() {
		var r ownRow
		if err := rows.Scan(&r.seq, &r.author, &r.kind, &r.text, &r.at, &r.gone); err != nil {
			return err
		}
		got += sumOf(r)
		n++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if n != m.Moved+m.Copied || got != sum {
		rep.Failed = append(rep.Failed, fmt.Sprintf("session %s: channel %s has %d messages, %d were to be there, or one is not as it was", m.Session, m.Channel, n, m.Moved+m.Copied))
	}
	var left, others int
	if err := tx.QueryRow(`SELECT
			(SELECT COUNT(*) FROM channel_messages WHERE channel = ?1 AND author != ?2),
			(SELECT COUNT(*) FROM channel_messages WHERE channel = ?1 AND author = ?2 AND said_in = '' AND kind IN ('said', 'work'))`,
		m.Session, oldAgentMember(m.Session)).Scan(&left, &others); err != nil {
		return err
	}
	if left != 0 || others != 0 {
		rep.Failed = append(rep.Failed, fmt.Sprintf("session %s: %d messages of others and %d unmarked of its agent left in its own channel", m.Session, left, others))
	}
	return nil
}

// channelInData finds a channel named in a message's data ("channel":"<id>": a forward's, a
// quote's of another channel).
var channelInData = regexp.MustCompile(`"channel":"([^"]+)"`)

// moveRest: whatever names a moved session as a channel names its channel (own_map), in the
// tables that name channels, the keys kept by channel, and the messages' data.
func moveRest(tx *sql.Tx) error {
	have := map[string]bool{}
	tables, err := strs(tx, `SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		return err
	}
	for _, t := range tables {
		have[t] = true
	}
	for _, t := range ownTables {
		if !have[t.table] {
			continue // a table of an older database, dropped since
		}
		q := fmt.Sprintf(`UPDATE OR REPLACE %[1]s SET %[2]s = (SELECT channel FROM own_map WHERE session = %[1]s.%[2]s) WHERE %[2]s IN (SELECT session FROM own_map)`, t.table, t.column)
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("%s.%s: %w", t.table, t.column, err)
		}
	}
	// The name is the channel's own column; the row of names stays the list's (whose it is: auto).
	// The channel's card and its pictures ("g:<id>", "b:g:<id>"); the agent's ("c:<id>") stay.
	for _, t := range []string{"profiles", "avatars"} {
		for _, p := range []string{"g:", "b:g:"} {
			q := fmt.Sprintf(`UPDATE OR REPLACE %[1]s SET key = ?1 || (SELECT channel FROM own_map WHERE session = substr(%[1]s.key, ?2))
				WHERE substr(key, 1, ?2 - 1) = ?1 AND substr(key, ?2) IN (SELECT session FROM own_map)`, t)
			if _, err := tx.Exec(q, p, len(p)+1); err != nil {
				return fmt.Errorf("%s: %w", t, err)
			}
		}
	}
	// Kept by channel: who was archived out of it ("archived:<channel>/<member>"); where a
	// session was started ("spawned:<session>": its channel) and is called ("calls:<session>").
	type kv struct{ key, value string }
	var kept []kv
	rows, err := tx.Query(`SELECT key, value FROM meta WHERE key LIKE 'archived:%' OR key LIKE 'spawned:%' OR key LIKE 'calls:%'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var r kv
		if err := rows.Scan(&r.key, &r.value); err != nil {
			rows.Close()
			return err
		}
		kept = append(kept, r)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	to := map[string]string{}
	if err := each(tx, `SELECT session, channel FROM own_map`, func(s, c string) { to[s] = c }); err != nil {
		return err
	}
	inJSON := func(v string) string {
		return channelInData.ReplaceAllStringFunc(v, func(m string) string {
			if c, ok := to[channelInData.FindStringSubmatch(m)[1]]; ok {
				return `"channel":"` + c + `"`
			}
			return m
		})
	}
	for _, r := range kept {
		key, value := r.key, r.value
		if rest, ok := strings.CutPrefix(key, "archived:"); ok {
			if ch, member, ok := strings.Cut(rest, "/"); ok && to[ch] != "" {
				key = "archived:" + to[ch] + "/" + member
			}
		} else if id, ok := strings.CutPrefix(key, "spawned:"); ok && to[id] != "" && strings.Contains(value, `"channel":"`+to[id]+`"`) {
			continue // written by moveOne
		} else {
			value = inJSON(value)
		}
		if key == r.key && value == r.value {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM meta WHERE key = ?`, r.key); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES (?, ?)`, key, value); err != nil {
			return err
		}
	}
	// A message that names a channel in its data (a forward): the moved ones by their new ids.
	type msg struct {
		rowid int64
		data  string
	}
	var msgs []msg
	mrows, err := tx.Query(`SELECT rowid, data FROM channel_messages WHERE data LIKE '%"channel":"%'`)
	if err != nil {
		return err
	}
	for mrows.Next() {
		var r msg
		if err := mrows.Scan(&r.rowid, &r.data); err != nil {
			mrows.Close()
			return err
		}
		if d := inJSON(r.data); d != r.data {
			msgs = append(msgs, msg{r.rowid, d})
		}
	}
	if err := mrows.Close(); err != nil {
		return err
	}
	for _, r := range msgs {
		if _, err := tx.Exec(`UPDATE channel_messages SET data = ? WHERE rowid = ?`, r.data, r.rowid); err != nil {
			return err
		}
	}
	return nil
}

// ownNamed fills rep.Named: by "table.column", the rows whose column is a moved session's id
// still. The tables that name channels have none, or the move missed them (told as failed).
func ownNamed(tx *sql.Tx, rep *OwnReport) error {
	tables, err := strs(tx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'channel_fts%' ORDER BY name`)
	if err != nil {
		return err
	}
	channels := map[string]bool{}
	for _, t := range ownTables {
		channels[t.table+"."+t.column] = true
	}
	for _, t := range tables {
		cols, err := strs(tx, fmt.Sprintf(`SELECT name FROM pragma_table_info('%s') WHERE type LIKE 'TEXT%%'`, t))
		if err != nil {
			return err
		}
		for _, c := range cols {
			var n int
			if err := tx.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM "%s" WHERE "%s" IN (SELECT session FROM own_map)`, t, c)).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			rep.Named[t+"."+c] = n
			if channels[t+"."+c] {
				rep.Failed = append(rep.Failed, fmt.Sprintf("%s.%s: %d rows name a moved session where its channel is meant", t, c, n))
			}
		}
	}
	return nil
}

// tableRows is how many rows each table has.
func tableRows(tx *sql.Tx) (map[string]int, error) {
	tables, err := strs(tx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'channel_fts_%'`)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, t := range tables {
		var n int
		if err := tx.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM "%s"`, t)).Scan(&n); err != nil {
			return nil, err
		}
		out[t] = n
	}
	return out, nil
}

// strs is q's one column of text.
func strs(tx interface {
	Query(string, ...any) (*sql.Rows, error)
}, q string, args ...any) ([]string, error) {
	rows, err := tx.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// each calls f with q's two columns of text, row by row.
func each(tx *sql.Tx, q string, f func(a, b string)) error {
	rows, err := tx.Query(q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			return err
		}
		f(a, b)
	}
	return rows.Err()
}

// Text is the report as a person reads it.
func (r OwnReport) Text() string {
	var b strings.Builder
	var moved, copied, kept, unnamed int
	for _, m := range r.Moved {
		moved, copied, kept = moved+m.Moved, copied+m.Copied, kept+m.Kept
		if !m.Named {
			unnamed++
		}
	}
	fmt.Fprintf(&b, "copy made before the move: %s (%d ms in all)\n", r.Backup, r.Ms)
	fmt.Fprintf(&b, "sessions moved to a channel: %d (%d with no name of their own)\n", len(r.Moved), unnamed)
	fmt.Fprintf(&b, "messages: %d moved, %d copied (the agents' own), %d kept (said in another channel)\n", moved, copied, kept)
	section := func(title string, m map[string]int) {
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
	section("left as they are", r.Skipped)
	section("rows more than before, by table", r.Rows)
	section("rows that name a moved session by its id still", r.Named)
	if len(r.Failed) == 0 {
		b.WriteString("checks: all hold\n")
	} else {
		fmt.Fprintf(&b, "checks failed: %d\n", len(r.Failed))
		for i, f := range r.Failed {
			if i == 50 {
				fmt.Fprintf(&b, "  … %d more\n", len(r.Failed)-i)
				break
			}
			fmt.Fprintf(&b, "  %s\n", f)
		}
	}
	return b.String()
}

// greeted is how the words an agent added to a channel is asked for a greeting with go on, after
// who added it (server.greet).
const greeted = "邀请你加入了这个频道。"

// greetedDone is where it is kept that DropGreeted ran (when): once.
const greetedDone = "dropped:greeted"

// DropGreeted removes the channels the move of the old sessions (MoveOwn) made for the agents that
// had been added to a channel (kumo, 2026-12-05: they should not be): such a session's first
// words were the greeting it was asked for, it never was a conversation of its own, and the
// channel made for it is a copy of its record under the greeting as a name. One is removed if
// only its agent and the record's own lines (the terminal's) are in it and nothing was said
// there since the move; its messages go with it. The session, its record and what it said in
// the channels it is in stay. One a person spoke in stays, without the greeting as its name.
// Once, after the move; the database is copied beside itself first (<its file>.greeted.bak).
// n: how many were removed.
func (s *Store) DropGreeted() (n int, err error) {
	defer s.msgs.changedAll()
	moved, _ := strconv.ParseInt(s.Kept(ownDone), 10, 64)
	if moved == 0 || s.Kept(greetedDone) != "" {
		return 0, nil
	}
	like := "%" + greeted + "%"
	const which = `FROM meta m JOIN channels c ON c.id = m.value WHERE m.key LIKE 'own:%'
		AND (c.name LIKE ?1 OR (SELECT text FROM channel_messages WHERE channel = c.id ORDER BY seq LIMIT 1) LIKE ?1)
		AND NOT EXISTS (SELECT 1 FROM channel_messages WHERE channel = c.id
			AND (at > ?2 OR author NOT IN ('terminal', 'agent:' || substr(m.key, 5))))`
	if err := s.db.QueryRow(`SELECT COUNT(*) `+which, like, moved).Scan(&n); err != nil {
		return 0, err
	}
	var named int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM channels WHERE name LIKE ?`, like).Scan(&named); err != nil {
		return 0, err
	}
	if n > 0 || named > 0 {
		if err := copyTo(s.db, s.path+".greeted.bak"); err != nil {
			return 0, fmt.Errorf("a copy before it: %w", err)
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`CREATE TEMP TABLE greeted_gone AS SELECT m.key AS key, c.id AS channel ` + which,
		`DELETE FROM channel_fts WHERE rowid IN (SELECT rowid FROM channel_messages WHERE channel IN (SELECT channel FROM greeted_gone))`,
		`DELETE FROM channel_messages WHERE channel IN (SELECT channel FROM greeted_gone)`,
		`DELETE FROM channel_members WHERE channel IN (SELECT channel FROM greeted_gone)`,
		`DELETE FROM shown WHERE session IN (SELECT channel FROM greeted_gone)`,
		`DELETE FROM channels WHERE id IN (SELECT channel FROM greeted_gone)`,
		`DELETE FROM meta WHERE key IN (SELECT key FROM greeted_gone)`,
		`DROP TABLE greeted_gone`,
		`UPDATE channels SET name = '' WHERE name LIKE ?1`,
	} {
		if _, err := tx.Exec(q, like, moved); err != nil {
			return 0, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, greetedDone, strconv.FormatInt(now(), 10)); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}
