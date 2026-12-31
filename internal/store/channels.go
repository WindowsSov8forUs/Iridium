package store

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kumoSleeping/iridium/internal/search"
)

// Channels (docs/channels.md): a channel is where people and agents talk. It keeps what was said,
// each message under its number (seq, from 1, never reused), and who is in it. An agent's own
// record (its thinking, its tool calls) is not here: only what it said where it was called
// (docs/route.md). The schema below is migration 32's as it was; later ones changed it.
const channelsSchema = `CREATE TABLE IF NOT EXISTS channel_members (
		channel   TEXT NOT NULL,
		member    TEXT NOT NULL,
		nick      TEXT NOT NULL DEFAULT '',
		recv      TEXT NOT NULL DEFAULT '',
		seen      INTEGER NOT NULL DEFAULT 0,
		joined_at INTEGER NOT NULL,
		PRIMARY KEY (channel, member)
	);
	CREATE INDEX IF NOT EXISTS channel_members_member ON channel_members (member);
	CREATE TABLE IF NOT EXISTS channel_messages (
		channel   TEXT NOT NULL,
		seq       INTEGER NOT NULL,
		author    TEXT NOT NULL,
		name      TEXT NOT NULL DEFAULT '',
		kind      TEXT NOT NULL,
		text      TEXT NOT NULL,
		data      TEXT NOT NULL DEFAULT '',
		ref       TEXT NOT NULL DEFAULT '',
		origin    TEXT NOT NULL DEFAULT '',
		hop       INTEGER NOT NULL DEFAULT 0,
		at        INTEGER NOT NULL,
		edited_at INTEGER NOT NULL DEFAULT 0,
		gone      INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (channel, seq)
	);
	CREATE UNIQUE INDEX IF NOT EXISTS channel_messages_ref ON channel_messages (channel, ref) WHERE ref != '';
	CREATE TABLE IF NOT EXISTS channel_sync (
		session TEXT PRIMARY KEY,
		record  TEXT NOT NULL DEFAULT '',
		offset  INTEGER NOT NULL DEFAULT 0
	);`

// ChannelMember is one member of a channel: a subscription. Member: "agent:<session>", an app's
// login "<app>/<login>", all of an app's "<app>/*", or everyone "*". Triggers: an agent's
// subscriptions, what wakes it beside what names it (api.Trigger, as JSON); a person's, "all".
// Seen: the number of the last message it has been given (an agent) or has read (a person).
type ChannelMember struct {
	Channel  string
	Member   string
	Triggers string
	Seen     int64
	Joined   int64
	// Nick is the name chosen for the agent in this channel. Empty uses its own name.
	Nick string
	// Approvers: JSON list of full member IDs that receive this agent's permission asks
	// (docs/channels.md "审批转发"); "" default.
	Approvers string
}

// ChannelMessage is one message of a channel. Kind: "user" (a person's), "said" (an agent's
// words), "ask", "error", "event" (something that happened: who joined…; "note" before 0.2.118). Data: JSON, the kind's own (files, who is
// named, the activity). Ref: where it is from, unique in the channel: an input's id, a block of
// an agent's work "w:<session>:<n>", an ask's card. Origin: who began the chain it is in.
type ChannelMessage struct {
	Channel string
	Seq     int64
	Author  string
	Name    string
	Kind    string
	Text    string
	Data    string
	Ref     string
	Origin  string
	At      int64
	Edited  int64
	Gone    bool
}

const messageCols = `channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone`

func scanMessage(r interface{ Scan(...any) error }) (ChannelMessage, error) {
	var m ChannelMessage
	var hop int // a column nothing writes any more
	err := r.Scan(&m.Channel, &m.Seq, &m.Author, &m.Name, &m.Kind, &m.Text, &m.Data, &m.Ref, &m.Origin, &hop, &m.At, &m.Edited, &m.Gone)
	return m, err
}

// AddChannelMessage appends m to its channel under the next number, which it returns. One with
// a Ref the channel already has is not added again: added false, the number it has.
func (s *Store) AddChannelMessage(m ChannelMessage) (seq int64, added bool, err error) {
	if m.At == 0 {
		m.At = now()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	defer s.msgs.changed(m.Channel) // after the commit
	if m.Ref != "" {
		err := tx.QueryRow(`SELECT seq FROM channel_messages WHERE channel = ? AND ref = ?`, m.Channel, m.Ref).Scan(&seq)
		if err == nil {
			return seq, false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, false, err
		}
	}
	if err := tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) + 1 FROM channel_messages WHERE channel = ?`, m.Channel).Scan(&seq); err != nil {
		return 0, false, err
	}
	res, err := tx.Exec(`INSERT INTO channel_messages (`+messageCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
		m.Channel, seq, m.Author, m.Name, m.Kind, m.Text, m.Data, m.Ref, m.Origin, 0, m.At)
	if err != nil {
		return 0, false, err
	}
	if id, err := res.LastInsertId(); err == nil {
		if _, err := tx.Exec(`INSERT INTO channel_fts (rowid, terms) VALUES (?, ?)`, id, search.Terms(indexed(m.Text, m.Data))); err != nil {
			return 0, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	if m.Kind == "user" && m.Author != "" {
		s.voices.add(m.Channel, m.Author)
	}
	return seq, true, nil
}

// indexed is what a message is found by: its words, and the files and programs its data names
// (the paths its agent changed, what it ran).
func indexed(text, data string) string {
	if data == "" || !strings.Contains(data, `"activity"`) {
		return text
	}
	var d struct {
		Activity struct {
			Cmds  map[string]int `json:"cmds"`
			Files []struct {
				Path string `json:"path"`
			} `json:"files"`
		} `json:"activity"`
	}
	if json.Unmarshal([]byte(data), &d) != nil {
		return text
	}
	var b strings.Builder
	b.WriteString(text)
	for _, f := range d.Activity.Files {
		b.WriteString("\n" + f.Path)
	}
	for c := range d.Activity.Cmds {
		b.WriteString("\n" + c)
	}
	return b.String()
}

// reindex writes message seq of channel into the index again, as it is now.
func (s *Store) reindex(channel string, seq int64) error {
	var id int64
	var text, data string
	var gone bool
	if err := s.db.QueryRow(`SELECT rowid, text, data, gone FROM channel_messages WHERE channel = ? AND seq = ?`, channel, seq).Scan(&id, &text, &data, &gone); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM channel_fts WHERE rowid = ?`, id); err != nil || gone {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO channel_fts (rowid, terms) VALUES (?, ?)`, id, search.Terms(indexed(text, data)))
	return err
}

// indexChannelMessages indexes every message there is (the migration that made the index).
func indexChannelMessages(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT rowid, text, data FROM channel_messages WHERE gone = 0`)
	if err != nil {
		return err
	}
	type row struct {
		id         int64
		text, data string
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.text, &r.data); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range all {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO channel_fts (rowid, terms) VALUES (?, ?)`, r.id, search.Terms(indexed(r.text, r.data))); err != nil {
			return err
		}
	}
	return nil
}

// SearchChannelMessages are the messages of channel that have all of words (search.Query), the
// latest limit of them, in order; none for words with no term.
func (s *Store) SearchChannelMessages(channel, words string, before, after int64, limit int) ([]ChannelMessage, error) {
	q := search.Query(words)
	out := []ChannelMessage{}
	if q == "" {
		return out, nil
	}
	if limit <= 0 {
		limit = 50
	}
	// Its page as ChannelMessages has one: the first after after, else the latest before before.
	at, order := "m.seq < ?", "DESC"
	if after >= 0 {
		at, order, before = "m.seq > ?", "ASC", after
	} else if before <= 0 {
		before = 1 << 62
	}
	rows, err := s.db.Query(`SELECT * FROM (SELECT m.channel, m.seq, m.author, m.name, m.kind, m.text, m.data, m.ref, m.origin, m.hop, m.at, m.edited_at, m.gone
		FROM channel_fts f JOIN channel_messages m ON m.rowid = f.rowid
		WHERE f.terms MATCH ? AND m.channel = ? AND m.gone = 0 AND `+at+` ORDER BY m.seq `+order+` LIMIT ?) ORDER BY seq`, q, channel, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ChannelMessage is message seq of channel; false if there is none.
func (s *Store) ChannelMessage(channel string, seq int64) (ChannelMessage, bool, error) {
	return s.oneMessage(`SELECT `+messageCols+` FROM channel_messages WHERE channel = ? AND seq = ?`, channel, seq)
}

// ChannelMessageByRef is the message of channel that is from ref; false if there is none.
func (s *Store) ChannelMessageByRef(channel, ref string) (ChannelMessage, bool, error) {
	if ref == "" {
		return ChannelMessage{}, false, nil
	}
	return s.oneMessage(`SELECT `+messageCols+` FROM channel_messages WHERE channel = ? AND ref = ?`, channel, ref)
}

func (s *Store) oneMessage(q string, args ...any) (ChannelMessage, bool, error) {
	m, err := scanMessage(s.db.QueryRow(q, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return ChannelMessage{}, false, nil
	}
	return m, err == nil, err
}

// ChannelMessages are up to limit messages of channel in order: those after seq `after` (after
// >= 0), else the last ones before seq `before` (before <= 0: the latest). Gone ones are left out.
func (s *Store) ChannelMessages(channel string, before, after int64, limit int) ([]ChannelMessage, error) {
	if limit <= 0 {
		limit = 100
	}
	if before > 0 || after >= 0 {
		return s.channelMessages(channel, before, after, limit)
	}
	// The newest: what the list asks of every channel each time it is built (msgcache.go).
	if rows, ok := s.msgs.getTail(channel, limit); ok {
		return rows, nil
	}
	all, gen := s.msgs.version(channel)
	rows, err := s.channelMessages(channel, before, after, limit)
	if err == nil {
		s.msgs.putTail(channel, limit, all, gen, rows)
	}
	return rows, err
}

func (s *Store) channelMessages(channel string, before, after int64, limit int) ([]ChannelMessage, error) {
	var rows *sql.Rows
	var err error
	if after >= 0 {
		rows, err = s.db.Query(`SELECT `+messageCols+` FROM channel_messages WHERE channel = ? AND seq > ? AND gone = 0 ORDER BY seq LIMIT ?`, channel, after, limit)
	} else {
		if before <= 0 {
			before = 1 << 62
		}
		rows, err = s.db.Query(`SELECT * FROM (SELECT `+messageCols+` FROM channel_messages WHERE channel = ? AND seq < ? AND gone = 0 ORDER BY seq DESC LIMIT ?) ORDER BY seq`, channel, before, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChannelMessage{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MessagesWithFiles are every channel's messages that name files (their data has files), not
// gone, in order: for a one-time look over them (server/upgrade.go).
func (s *Store) MessagesWithFiles() ([]ChannelMessage, error) {
	rows, err := s.db.Query(`SELECT ` + messageCols + ` FROM channel_messages WHERE gone = 0 AND data LIKE '%"files":%' ORDER BY channel, seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelMessage
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MessagesWithText are every channel's messages whose text has words in it, not gone, in order:
// for a one-time look over them (server/upgrade.go).
func (s *Store) MessagesWithText(words string) ([]ChannelMessage, error) {
	rows, err := s.db.Query(`SELECT `+messageCols+` FROM channel_messages WHERE gone = 0 AND instr(text, ?) > 0 ORDER BY channel, seq`, words)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelMessage
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetChannelMessageText changes message seq's text as written then (no edit of its sender's:
// server/upgrade.go), its index too.
func (s *Store) SetChannelMessageText(channel string, seq int64, text string) error {
	defer s.msgs.changed(channel)
	if _, err := s.db.Exec(`UPDATE channel_messages SET text = ? WHERE channel = ? AND seq = ?`, text, channel, seq); err != nil {
		return err
	}
	return s.reindex(channel, seq)
}

// AskMessages are every channel's messages of kind ask (channel.KindAsk), not gone, in order:
// for a one-time look over them (server/upgrade.go).
func (s *Store) AskMessages() ([]ChannelMessage, error) {
	rows, err := s.db.Query(`SELECT ` + messageCols + ` FROM channel_messages WHERE gone = 0 AND kind = 'ask' ORDER BY channel, seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelMessage
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ChannelMessagesWithFile are channel's messages, not gone, whose data names a file by ref
// (data's files, "ref":"<ref>"), the newest limit of them, in order.
func (s *Store) ChannelMessagesWithFile(channel, ref string, limit int) ([]ChannelMessage, error) {
	if limit <= 0 {
		limit = 50
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace
	rows, err := s.db.Query(`SELECT * FROM (SELECT `+messageCols+` FROM channel_messages WHERE channel = ? AND gone = 0 AND data LIKE ? ESCAPE '\'
		ORDER BY seq DESC LIMIT ?) ORDER BY seq`, channel, `%"ref":"`+esc(ref)+`"%`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelMessage
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ChannelEnd is the number of channel's last message (gone or not); 0 if it has none.
func (s *Store) ChannelEnd(channel string) (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM channel_messages WHERE channel = ?`, channel).Scan(&n)
	return n, err
}

// ChannelLastBy is the number of the last message author said in channel; 0 if none.
func (s *Store) ChannelLastBy(channel, author string) int64 {
	var n int64
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM channel_messages WHERE channel = ? AND author = ?`, channel, author).Scan(&n)
	return n
}

// ChannelLastUser is the last non-recalled user message in channel, or 0 if none.
func (s *Store) ChannelLastUser(channel string) int64 {
	var seq int64
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM channel_messages WHERE channel = ? AND kind = 'user' AND gone = 0`, channel).Scan(&seq)
	return seq
}

// ChannelAuthors are those who said something in channel (its people's words, not its agents'
// work), each once.
func (s *Store) ChannelAuthors(channel string) ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT author FROM channel_messages WHERE channel = ? AND kind = 'user'`, channel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ChannelHasKind: channel has a message of kind that is not gone.
func (s *Store) ChannelHasKind(channel, kind string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT 1 FROM channel_messages WHERE channel = ? AND kind = ? AND gone = 0 LIMIT 1`, channel, kind).Scan(&n)
	return n == 1
}

// EditChannelMessage changes message seq's text.
func (s *Store) EditChannelMessage(channel string, seq int64, text string) error {
	defer s.msgs.changed(channel)
	if _, err := s.db.Exec(`UPDATE channel_messages SET text = ?, edited_at = ? WHERE channel = ? AND seq = ?`, text, now(), channel, seq); err != nil {
		return err
	}
	return s.reindex(channel, seq)
}

// EditedChannelMessages are the messages of channel up to seq whose sender changed their words
// (channel.Amend: an "edited" in their data), not gone.
func (s *Store) EditedChannelMessages(channel string, seq int64) ([]ChannelMessage, error) {
	rows, err := s.db.Query(`SELECT `+messageCols+` FROM channel_messages WHERE channel = ? AND seq <= ? AND gone = 0 AND data LIKE '%"edited":%' ORDER BY seq`, channel, seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelMessage
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// EditedChannels are the channels some message was changed in by its sender.
func (s *Store) EditedChannels() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT DISTINCT channel FROM channel_messages WHERE gone = 0 AND data LIKE '%"edited":%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var ch string
		if err := rows.Scan(&ch); err != nil {
			return nil, err
		}
		out[ch] = true
	}
	return out, rows.Err()
}

// SetChannelMessageData changes message seq's data.
func (s *Store) SetChannelMessageData(channel string, seq int64, data string) error {
	defer s.msgs.changed(channel)
	_, err := s.db.Exec(`UPDATE channel_messages SET data = ? WHERE channel = ? AND seq = ?`, data, channel, seq)
	return err
}

// DropChannelMessage takes message seq back: its number stays, its words go.
func (s *Store) DropChannelMessage(channel string, seq int64) error {
	defer s.msgs.changed(channel)
	if _, err := s.db.Exec(`UPDATE channel_messages SET gone = 1, text = '', data = '', edited_at = ? WHERE channel = ? AND seq = ?`, now(), channel, seq); err != nil {
		return err
	}
	return s.reindex(channel, seq)
}

// ForgetChannelMessage is DropChannelMessage for one that was never sent: what it was from may
// be said again, as a new message.
func (s *Store) ForgetChannelMessage(channel string, seq int64) error {
	defer s.msgs.changed(channel)
	if _, err := s.db.Exec(`UPDATE channel_messages SET gone = 1, text = '', data = '', ref = '', edited_at = ? WHERE channel = ? AND seq = ?`, now(), channel, seq); err != nil {
		return err
	}
	return s.reindex(channel, seq)
}

// ---- members ----

const memberCols = `channel, member, triggers, seen, joined_at, nick, approvers`

// ChannelMembers are channel's members as written down, in the order they joined; none for a
// channel nobody has changed (its members are then the default: channel.Service.Members).
func (s *Store) ChannelMembers(channel string) ([]ChannelMember, error) {
	return s.members(`SELECT `+memberCols+` FROM channel_members WHERE channel = ? ORDER BY joined_at, rowid`, channel)
}

// AllChannelMembers are every channel's members as written.
func (s *Store) AllChannelMembers() ([]ChannelMember, error) {
	return s.members(`SELECT ` + memberCols + ` FROM channel_members ORDER BY joined_at, rowid`)
}

func (s *Store) members(q string, args ...any) ([]ChannelMember, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelMember
	for rows.Next() {
		var m ChannelMember
		if err := rows.Scan(&m.Channel, &m.Member, &m.Triggers, &m.Seen, &m.Joined, &m.Nick, &m.Approvers); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// PutChannelMember adds m to its channel (its nick with it), or changes what wakes it and its approvers.
func (s *Store) PutChannelMember(m ChannelMember) error {
	return s.JoinChannelMember(&m, false, NickScope{})
}

// JoinChannelMember checks the nickname and writes the membership in one transaction.
// A restore can assign a free channel nickname without changing the agent’s base name.
func (s *Store) JoinChannelMember(m *ChannelMember, fromArchive bool, scope NickScope) error {
	return s.JoinChannelMemberWith(m, fromArchive, scope, nil)
}

// JoinChannelMemberWith runs inTx (if non-nil) inside the same SQLite
// transaction as inserting the channel membership row (decisions.md / #3410).
func (s *Store) JoinChannelMemberWith(m *ChannelMember, fromArchive bool, scope NickScope, inTx func(*sql.Tx) error) error {
	if m.Joined == 0 {
		m.Joined = now()
	}
	err := s.Tx(func(tx *sql.Tx) error {
		nick, err := s.resolveChannelNick(tx, m.Channel, m.Member, m.Nick, scope, fromArchive)
		if err != nil {
			return err
		}
		m.Nick = nick
		_, err = tx.Exec(`INSERT INTO channel_members (channel, member, triggers, seen, joined_at, nick, approvers) VALUES (?, ?, ?, ?, ?, ?, ?)
          ON CONFLICT (channel, member) DO UPDATE SET triggers = excluded.triggers, approvers = excluded.approvers`,
			m.Channel, m.Member, m.Triggers, m.Seen, m.Joined, m.Nick, m.Approvers)
		if err != nil {
			return err
		}
		if inTx != nil {
			return inTx(tx)
		}
		return nil
	})
	if err == nil && m.Nick != "" {
		s.nameRevision.Add(1)
	}
	return err
}

// RemoveChannelMember takes member out of channel; false if it was not in it.
func (s *Store) RemoveChannelMember(channel, member string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM channel_members WHERE channel = ? AND member = ?`, channel, member)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetChannelSeen moves member's read position in channel up to seq (never back).
func (s *Store) SetChannelSeen(channel, member string, seq int64) error {
	_, err := s.db.Exec(`UPDATE channel_members SET seen = MAX(seen, ?) WHERE channel = ? AND member = ?`, seq, channel, member)
	return err
}

// MoveAgent makes what was session old's the session next's, which goes on in its place (a
// session cleared): old's place in the channels it is in (its nick in each), its name, its face, its profile,
// and where it was started (kept under "spawned:"); next is marked as going on from
// old (session_before).
func (s *Store) MoveAgent(old, next string) error {
	defer s.facesChanged()
	oldID, nextID := s.AgentID(old), s.AgentID(next)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []struct {
		q    string
		args []any
	}{
		{`UPDATE OR REPLACE channel_members SET member = ? WHERE member = ?`, []any{nextID, oldID}},
		{`UPDATE channel_members SET approvers = replace(approvers, ?, ?) WHERE instr(approvers, ?) > 0`, []any{`"` + oldID + `"`, `"` + nextID + `"`, `"` + oldID + `"`}},
		{`UPDATE OR REPLACE agent_names SET session = ? WHERE session = ?`, []any{next, old}},
		{`UPDATE OR REPLACE avatars SET key = ? WHERE key = ?`, []any{"c:" + next, "c:" + old}},
		{`UPDATE OR REPLACE avatars SET key = ? WHERE key = ?`, []any{SessionTemplateProfileKey(next), SessionTemplateProfileKey(old)}},
		{`UPDATE OR REPLACE meta SET key = ? WHERE key = ?`, []any{"spawned:" + next, "spawned:" + old}},
		{`UPDATE OR REPLACE profiles SET key = ? WHERE key = ?`, []any{"c:" + next, "c:" + old}},
		{`UPDATE OR REPLACE profiles SET key = ? WHERE key = ?`, []any{SessionTemplateProfileKey(next), SessionTemplateProfileKey(old)}},
		{`UPDATE OR REPLACE packs_worn SET who = ? WHERE who = ?`, []any{nextID, oldID}},
		{`UPDATE OR REPLACE avatars SET key = ? WHERE key = ?`, []any{"b:c:" + next, "b:c:" + old}},
		{`UPDATE OR REPLACE profile_told SET session = ? WHERE session = ?`, []any{next, old}},
		{`INSERT OR REPLACE INTO session_before (session, before, at) VALUES (?, ?, ?)`, []any{next, old, now()}},
	} {
		if _, err := tx.Exec(q.q, q.args...); err != nil {
			return err
		}
	}
	if err := moveOwnershipTx(tx, old, next, oldID, nextID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.clearing.Delete(old)
	return nil
}

// RenameSession names session old next everywhere this database names it, in one transaction:
// every text column of every table, wherever old is in it. A session's ID is no other thing's,
// so each place it is in names it: a row keyed by it (its name, pin, group, colour, order, name
// in channels, settings, inputs, usage…), a member "agent:<id>" (in a channel, a reaction, a
// read position), a key "c:<id>" (its card, face, memories), a message's author, data (its
// session, card, files), ref ("b:<id>:…") and words, a meta row's key and value (far:,
// far-state:, spawned:…). The messages changed are indexed anew. A row whose new key is taken
// already fails it whole: nothing is changed. Rows: how many each "table.column" had changed.
// For a session another Iridium runs that this one knew by an ID of its own before 0.2.108
// (server openPending).
func (s *Store) RenameSession(old, next string) (map[string]int64, error) {
	defer s.facesChanged()
	defer s.shownChanged()
	if old == next {
		return nil, nil
	}
	if len(old) < 16 || len(next) < 16 {
		return nil, fmt.Errorf("rename session %q to %q: not a session's ID", old, next)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// A meta row of no value is none (Kept): gone first, so that one under the new ID is not in
	// the way.
	if _, err := tx.Exec(`DELETE FROM meta WHERE value = '' AND (instr(key, ?1) > 0 OR instr(key, ?2) > 0)`, old, next); err != nil {
		return nil, err
	}
	ids, err := strs(tx, `SELECT rowid FROM channel_messages WHERE instr(text, ?1) > 0 OR instr(data, ?1) > 0`, old)
	if err != nil {
		return nil, err
	}
	tables, err := strs(tx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'channel_fts%' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	rows := map[string]int64{}
	for _, t := range tables {
		cols, err := strs(tx, `SELECT name FROM pragma_table_info(?) WHERE type LIKE 'TEXT%'`, t)
		if err != nil {
			return nil, err
		}
		for _, c := range cols {
			res, err := tx.Exec(fmt.Sprintf(`UPDATE "%s" SET "%s" = replace("%s", ?1, ?2) WHERE instr("%s", ?1) > 0`, t, c, c, c), old, next)
			if err != nil {
				return nil, fmt.Errorf("%s.%s: %w", t, c, err)
			}
			if n, _ := res.RowsAffected(); n > 0 {
				rows[t+"."+c] = n
			}
		}
	}
	for _, id := range ids {
		var text, data string
		var gone bool
		if err := tx.QueryRow(`SELECT text, data, gone FROM channel_messages WHERE rowid = ?`, id).Scan(&text, &data, &gone); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM channel_fts WHERE rowid = ?`, id); err != nil {
			return nil, err
		}
		if gone {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO channel_fts (rowid, terms) VALUES (?, ?)`, id, search.Terms(indexed(text, data))); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.msgs.changedAll()
	return rows, nil
}

// RewindChannelSeen moves member's read position in channel back to seq, if it is past it:
// what it was to be given after that was taken back.
func (s *Store) RewindChannelSeen(channel, member string, seq int64) error {
	_, err := s.db.Exec(`UPDATE channel_members SET seen = MIN(seen, ?) WHERE channel = ? AND member = ?`, seq, channel, member)
	return err
}

// ---- how far people have read ----

// ChannelRead is how far Reader (a login, "<app>/<login>"), who goes by Name, has read Channel:
// Seq, the number of the last message read, at At (ms).
type ChannelRead struct {
	Channel string
	Reader  string
	Name    string
	Seq     int64
	At      int64
}

// SetChannelRead moves reader's place in channel up to seq (never back); moved: it did.
func (s *Store) SetChannelRead(channel, reader, name string, seq int64) (moved bool, err error) {
	res, err := s.db.Exec(`INSERT INTO channel_reads (channel, reader, name, seq, at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (channel, reader) DO UPDATE SET seq = excluded.seq, name = excluded.name, at = excluded.at WHERE excluded.seq > channel_reads.seq`,
		channel, reader, name, seq, now())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		s.unread.noteRead(channel, reader, seq)
	}
	return n > 0, nil
}

// ChannelReadOf is how far reader has read channel: 0, not at all.
func (s *Store) ChannelReadOf(channel, reader string) (int64, error) {
	var seq int64
	err := s.db.QueryRow(`SELECT seq FROM channel_reads WHERE channel = ? AND reader = ?`, channel, reader).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return seq, err
}

// ChannelReads are how far each person has read channel, the first to read first.
func (s *Store) ChannelReads(channel string) ([]ChannelRead, error) {
	rows, err := s.db.Query(`SELECT channel, reader, name, seq, at FROM channel_reads WHERE channel = ? ORDER BY rowid`, channel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelRead
	for rows.Next() {
		var r ChannelRead
		if err := rows.Scan(&r.Channel, &r.Reader, &r.Name, &r.Seq, &r.At); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Unread is how much of a channel a reader has not read: how far it has (Read), the channel's last
// message (End), and how many words after Read were not its own (N: a person's or an agent's,
// "user" and "said", none taken back). Mine: the last a person said in it is the reader's own,
// so what came since answers it (收件箱's 已完成).
type Unread struct {
	Channel      string
	Read, End, N int64
	Mine         bool
}

// UnreadOf is, for each channel reader has read part of, how much it has not (channel_reads; a
// channel it never read is not in it). mine: the authors that are reader itself (its member, its
// login's ID: a person's words are written under either).
func (s *Store) UnreadOf(reader string, mine ...string) ([]Unread, error) {
	return s.unreadOfCached(reader, mine...)
}

func (s *Store) unreadOfSQL(reader string, mine ...string) ([]Unread, error) {
	not := append([]string{reader}, mine...)
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(not)), ", ")
	args := []any{}
	for range 2 {
		for _, a := range not {
			args = append(args, a)
		}
	}
	args = append(args, reader)
	rows, err := s.db.Query(`SELECT r.channel, r.seq,
		(SELECT COALESCE(MAX(m.seq), 0) FROM channel_messages m WHERE m.channel = r.channel),
		(SELECT COUNT(*) FROM channel_messages m WHERE m.channel = r.channel AND m.seq > r.seq AND m.gone = 0
			AND m.kind IN ('user', 'said') AND m.author NOT IN (`+marks+`)),
		COALESCE((SELECT m.author IN (`+marks+`) FROM channel_messages m WHERE m.channel = r.channel AND m.gone = 0
			AND m.kind = 'user' ORDER BY m.seq DESC LIMIT 1), 0)
		FROM channel_reads r WHERE r.reader = ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Unread
	for rows.Next() {
		var u Unread
		if err := rows.Scan(&u.Channel, &u.Read, &u.End, &u.N, &u.Mine); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SetChannelReadsToEnd moves reader's place in each of channels to its last message, in one
// transaction (mark all read): the channels that moved. One with no message stays as it is.
func (s *Store) SetChannelReadsToEnd(reader, name string, channels []string) ([]string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	type movedRead struct {
		ch  string
		seq int64
	}
	var moved []string
	var movedReads []movedRead
	at := now()
	for _, ch := range channels {
		var end sql.NullInt64
		if err := tx.QueryRow(`SELECT MAX(seq) FROM channel_messages WHERE channel = ?`, ch).Scan(&end); err != nil {
			return nil, err
		}
		if !end.Valid {
			continue
		}
		res, err := tx.Exec(`INSERT INTO channel_reads (channel, reader, name, seq, at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (channel, reader) DO UPDATE SET seq = excluded.seq, name = excluded.name, at = excluded.at WHERE excluded.seq > channel_reads.seq`,
			ch, reader, name, end.Int64, at)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			moved = append(moved, ch)
			movedReads = append(movedReads, movedRead{ch: ch, seq: end.Int64})
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	for _, mr := range movedReads {
		s.unread.noteRead(mr.ch, reader, mr.seq)
	}
	return moved, nil
}

// ---- faces ----

// PutAvatar keeps image (as stored: gate.MakeAvatar) under key, with its version.
func (s *Store) PutAvatar(key string, image []byte, version string) error {
	defer s.facesChanged()
	_, err := s.db.Exec(`INSERT INTO avatars (key, image, large, version, at) VALUES (?, ?, NULL, ?, ?)
		ON CONFLICT (key) DO UPDATE SET image = excluded.image, large = NULL, version = excluded.version, at = excluded.at`, key, image, version, now())
	return err
}

// PutAvatarLarge keeps both the 128px image and the 512px large image (nil/NULL when empty or
// identical to image) under key.
func (s *Store) PutAvatarLarge(key string, image, large []byte, version string) error {
	var big any
	if len(large) > 0 && !bytes.Equal(large, image) {
		big = large
	}
	defer s.facesChanged()
	_, err := s.db.Exec(`INSERT INTO avatars (key, image, large, version, at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET image = excluded.image, large = excluded.large, version = excluded.version, at = excluded.at`, key, image, big, version, now())
	return err
}

// DeleteAvatar takes the image under key away.
func (s *Store) DeleteAvatar(key string) error {
	defer s.facesChanged()
	_, err := s.db.Exec(`DELETE FROM avatars WHERE key = ?`, key)
	return err
}

// DeleteAvatarsPrefix takes away every image whose key starts with prefix.
func (s *Store) DeleteAvatarsPrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	res, err := s.db.Exec(`DELETE FROM avatars WHERE substr(key, 1, ?) = ?`, len(prefix), prefix)
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			s.facesChanged()
		}
	}
	return err
}

// Avatar is the image kept under key and its version; ok false if none.
func (s *Store) Avatar(key string) (image []byte, version string, ok bool, err error) {
	err = s.db.QueryRow(`SELECT image, version FROM avatars WHERE key = ?`, key).Scan(&image, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, nil
	}
	return image, version, err == nil, err
}

// AvatarSize returns the large image (falling back to image when none is stored) or the 128px image.
func (s *Store) AvatarSize(key string, large bool) (image []byte, version string, ok bool, err error) {
	if !large {
		return s.Avatar(key)
	}
	err = s.db.QueryRow(`SELECT coalesce(large, image), version FROM avatars WHERE key = ?`, key).Scan(&image, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, nil
	}
	return image, version, err == nil, err
}

// AvatarPair reads both small and large images (large nil when absent) and version under key.
func (s *Store) AvatarPair(key string) (small, large []byte, version string, ok bool, err error) {
	err = s.db.QueryRow(`SELECT image, large, version FROM avatars WHERE key = ?`, key).Scan(&small, &large, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, "", false, nil
	}
	return small, large, version, err == nil, err
}

func (s *Store) sessionTexts(q string) (map[string]string, error) {
	rows, err := s.db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, v string
		if err := rows.Scan(&id, &v); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

// oldNicks: the table of the nicks of before 0.2.113 is there (the upgrade 0.2.113-names drops it).
func (s *Store) oldNicks() bool {
	var n int
	_ = s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'agent_nicks'`).Scan(&n)
	return n > 0
}

// OldNicks are the nicks agents had before 0.2.113 (none once NicksToNames ran): the upgrades
// 0.2.111-nicks and 0.2.113-names read them.
func (s *Store) OldNicks() (map[string]string, error) {
	if !s.oldNicks() {
		return map[string]string{}, nil
	}
	return s.sessionTexts(`SELECT session, nick FROM agent_nicks`)
}

// ForgetOldNick takes session's nick of before 0.2.113 back (the upgrade 0.2.111-nicks).
func (s *Store) ForgetOldNick(session string) error {
	if !s.oldNicks() {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM agent_nicks WHERE session = ?`, session)
	return err
}

// KeepOldNick keeps nick as an Iridium before 0.2.113 kept session's (its table made again if
// gone): the tests of the upgrades that read them.
func (s *Store) KeepOldNick(session, nick string) error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS agent_nicks (session TEXT PRIMARY KEY, nick TEXT NOT NULL)`); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT OR REPLACE INTO agent_nicks (session, nick) VALUES (?, ?)`, session, nick)
	return err
}

// NicksToNames makes each nick of before 0.2.113 its agent's name, where it has none, and drops
// the nicks' table (the upgrade 0.2.113-names); n: how many.
func (s *Store) NicksToNames() (n int64, err error) {
	if !s.oldNicks() {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT OR IGNORE INTO agent_names (session, name) SELECT session, nick FROM agent_nicks WHERE nick != ''`)
	if err != nil {
		return 0, err
	}
	n, _ = res.RowsAffected()
	if _, err := tx.Exec(`DROP TABLE agent_nicks`); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

// nicksOfSessions gives each agent the nick it had as a member (the migration that made the
// nicks the sessions'): the first it had, with hex digits of its id after it where another has it.
func nicksOfSessions(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT member, nick FROM channel_members WHERE member LIKE 'agent:%' AND nick != '' ORDER BY joined_at, rowid`)
	if err != nil {
		return err
	}
	type row struct{ session, nick string }
	var all []row
	for rows.Next() {
		var member, nick string
		if err := rows.Scan(&member, &nick); err != nil {
			rows.Close()
			return err
		}
		all = append(all, row{strings.TrimPrefix(member, "agent:"), nick})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	taken, has := map[string]bool{}, map[string]bool{}
	for _, r := range all {
		if has[r.session] {
			continue
		}
		nick := r.nick
		// Taken: hex digits of its session's id after it, never a number (kumo, 2026-11-17).
		id := strings.Map(func(c rune) rune {
			if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
				return c
			}
			return -1
		}, strings.ToLower(strings.TrimPrefix(r.session, "session-")))
		for n := 4; taken[strings.ToLower(nick)]; n++ {
			if n > len(id) {
				id += fmt.Sprintf("%x", sha256.Sum256([]byte(id)))
			}
			nick = r.nick + "-" + id[:n]
		}
		taken[strings.ToLower(nick)], has[r.session] = true, true
		if _, err := tx.Exec(`INSERT OR IGNORE INTO agent_nicks (session, nick) VALUES (?, ?)`, r.session, nick); err != nil {
			return err
		}
	}
	return nil
}

// ---- channels ----

// Channel is a channel: a row here, its agents members of it. Cwd, Machine: the folder it is
// listed in. Creator: who made it.
type Channel struct {
	ID      string
	Name    string
	Cwd     string
	Machine string
	Creator string
	Created int64
	// NamedBy: who last gave it its name (agent:<session>, or a person's ID); "" not known.
	NamedBy string
	// Needs: its "needs you" marks, newest first: one per setter.
	Needs []ChannelNeed
	// NeedSeq: channel end seq at the last explicit mark/done; kept across user-reply auto-clear.
	NeedSeq int64
}

// ChannelNeed is a channel's one-line "needs you" note, when an agent stopped with a request
// unfinished: By the session whose turn set it ("" a person's, or one from before 0.3.0); For the
// member IDs it targets (trigger + speakers since the previous mark), empty unscoped; Seq the
// channel's end when it was set, or the original message for a failed handoff.
type ChannelNeed struct {
	By   string
	Need string
	For  []string
	Seq  int64
}

// PutChannel writes c, in place of the one with its id.
func (s *Store) PutChannel(c Channel) error {
	if c.Created == 0 {
		c.Created = now()
	}
	return s.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO channels (id, name, cwd, machine, creator, created_at, named_by, need_seq) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, cwd = excluded.cwd, machine = excluded.machine, named_by = excluded.named_by, need_seq = excluded.need_seq`,
			c.ID, c.Name, c.Cwd, c.Machine, c.Creator, c.Created, c.NamedBy, c.NeedSeq); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM channel_needs WHERE channel = ?`, c.ID); err != nil {
			return err
		}
		// Newest first, as rowid keeps them among one seq (Channels).
		for _, n := range c.Needs {
			needFor := ""
			if len(n.For) > 0 {
				b, _ := json.Marshal(n.For)
				needFor = string(b)
			}
			if _, err := tx.Exec(`INSERT INTO channel_needs (channel, by, need, need_for, seq) VALUES (?, ?, ?, ?, ?)`, c.ID, n.By, n.Need, needFor, n.Seq); err != nil {
				return err
			}
		}
		return nil
	})
}

// Channels are the channels of their own, oldest first.
func (s *Store) Channels() ([]Channel, error) {
	needs := map[string][]ChannelNeed{}
	nrows, err := s.db.Query(`SELECT channel, by, need, need_for, seq FROM channel_needs ORDER BY channel, seq DESC, rowid`)
	if err != nil {
		return nil, err
	}
	for nrows.Next() {
		var ch, needFor string
		var n ChannelNeed
		if err := nrows.Scan(&ch, &n.By, &n.Need, &needFor, &n.Seq); err != nil {
			nrows.Close()
			return nil, err
		}
		if needFor != "" {
			_ = json.Unmarshal([]byte(needFor), &n.For)
		}
		needs[ch] = append(needs[ch], n)
	}
	nrows.Close()
	if err := nrows.Err(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, name, cwd, machine, creator, created_at, named_by, need_seq FROM channels ORDER BY created_at, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		var c Channel
		if err := rows.Scan(&c.ID, &c.Name, &c.Cwd, &c.Machine, &c.Creator, &c.Created, &c.NamedBy, &c.NeedSeq); err != nil {
			return nil, err
		}
		c.Needs = needs[c.ID]
		out = append(out, c)
	}
	return out, rows.Err()
}

// ChannelUserSpeakersAfter returns distinct non-recalled person authors who spoke in channel
// after afterSeq, in chronological order.
func (s *Store) ChannelUserSpeakersAfter(channel string, afterSeq int64) ([]string, error) {
	rows, err := s.db.Query(`SELECT author FROM channel_messages WHERE channel = ? AND seq > ? AND kind = 'user' AND gone = 0 AND author != '' ORDER BY seq ASC`, channel, afterSeq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out, rows.Err()
}

// ChannelLastSaidBeforeLastUser returns the seq of the latest non-recalled agent reply strictly
// before the latest non-recalled person message in channel (0 if none). Used as the baseline on
// an existing channel whose need_seq has never been initialized so historical speakers from older
// rounds are not pulled into the first need-user mark.
func (s *Store) ChannelLastSaidBeforeLastUser(channel string) int64 {
	var seq int64
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM channel_messages
		WHERE channel = ? AND kind = 'said' AND gone = 0
		  AND seq < (SELECT COALESCE(MAX(seq), 0) FROM channel_messages WHERE channel = ? AND kind = 'user' AND gone = 0)`,
		channel, channel).Scan(&seq)
	return seq
}

// ChannelAuthorName returns the most recent display name recorded for author in channel, if any.
func (s *Store) ChannelAuthorName(channel, author string) string {
	var name string
	_ = s.db.QueryRow(`SELECT name FROM channel_messages WHERE channel = ? AND author = ? AND name != '' ORDER BY seq DESC LIMIT 1`, channel, author).Scan(&name)
	return name
}

// ChannelTouched is when channel's last real (non-event, non-work, non-recalled) message was said
// (ms); 0 if it has none. Work-only status rows do not bump the sidebar sort order while agents work.
// Looked for from the newest back: the latest time of them all took every message of the channel,
// of each channel as the list is first built.
func (s *Store) ChannelTouched(channel string) int64 {
	if at, ok := s.msgs.getAt(channel); ok {
		return at
	}
	all, gen := s.msgs.version(channel)
	var at int64
	err := s.db.QueryRow(`SELECT at FROM channel_messages WHERE channel = ? AND kind NOT IN ('event', 'work') AND gone = 0 ORDER BY seq DESC LIMIT 1`, channel).Scan(&at)
	if err == nil || errors.Is(err, sql.ErrNoRows) { // none: its 0 is kept too
		s.msgs.putAt(channel, all, gen, at)
	}
	return at
}

// DeleteChannel removes channel id's row and its members; what was said in it stays.
func (s *Store) DeleteChannel(id string) error {
	if _, err := s.db.Exec(`DELETE FROM channel_members WHERE channel = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM channel_needs WHERE channel = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM channels WHERE id = ?`, id)
	return err
}

// ---- what an agent was given ----

// Injection is what session's agent was given once (assemble.Record as JSON): for message Seq
// of Channel, written to it as Input.
type Injection struct {
	ID      int64
	Session string
	Channel string
	Input   string
	Seq     int64
	At      int64
	Record  string
}

// AddInjection keeps in; all injections of a session are kept without a row-count cap.
func (s *Store) AddInjection(in Injection) error {
	if in.At == 0 {
		in.At = now()
	}
	_, err := s.db.Exec(`INSERT INTO injections (session, channel, input, seq, at, record) VALUES (?, ?, ?, ?, ?, ?)`,
		in.Session, in.Channel, in.Input, in.Seq, in.At, in.Record)
	return err
}

// InjectionOf is what session was given as input, if it is kept.
func (s *Store) InjectionOf(session, input string) (Injection, bool) {
	var in Injection
	err := s.db.QueryRow(`SELECT id, session, channel, input, seq, at, record FROM injections WHERE session = ? AND input = ? ORDER BY id DESC LIMIT 1`, session, input).
		Scan(&in.ID, &in.Session, &in.Channel, &in.Input, &in.Seq, &in.At, &in.Record)
	return in, err == nil
}

// SetInjectionRecord puts record in place of injection id's.
func (s *Store) SetInjectionRecord(id int64, record string) error {
	_, err := s.db.Exec(`UPDATE injections SET record = ? WHERE id = ?`, record, id)
	return err
}

// RemoveInjection drops what session was to be given as input: it was not given.
func (s *Store) RemoveInjection(session, input string) error {
	_, err := s.db.Exec(`DELETE FROM injections WHERE session = ? AND input = ?`, session, input)
	return err
}

// Injections are session's latest limit injections, newest first.
// InjectionChannel is the channel input of session was given from; ok false: none (it was no
// channel's message).
func (s *Store) InjectionChannel(session, input string) (string, bool) {
	var ch string
	err := s.db.QueryRow(`SELECT channel FROM injections WHERE session = ? AND input = ? ORDER BY id DESC LIMIT 1`, session, input).Scan(&ch)
	return ch, err == nil && ch != ""
}

func (s *Store) Injections(session string, limit int) ([]Injection, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if limit > 0 {
		rows, err = s.db.Query(`SELECT id, session, channel, input, seq, at, record FROM injections WHERE session = ? ORDER BY id DESC LIMIT ?`, session, limit)
	} else {
		rows, err = s.db.Query(`SELECT id, session, channel, input, seq, at, record FROM injections WHERE session = ? ORDER BY id DESC`, session)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Injection{}
	for rows.Next() {
		var in Injection
		if err := rows.Scan(&in.ID, &in.Session, &in.Channel, &in.Input, &in.Seq, &in.At, &in.Record); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// ---- kept by name ----

// Kept is the value kept under key (the meta table); "" if none.
func (s *Store) Kept(key string) string {
	var v string
	_ = s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	return v
}

// KeptUnder is what is kept under the keys that begin with prefix, by key.
func (s *Store) KeptUnder(prefix string) (map[string]string, error) {
	// Seek to the prefix in the primary key index. All matches are contiguous
	// in SQLite's binary order, even for prefixes containing LIKE wildcards.
	rows, err := s.db.Query(`SELECT key, value FROM meta WHERE key >= ? ORDER BY key`, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(k, prefix) {
			break
		}
		out[k] = v
	}
	return out, rows.Err()
}

// ForgetKeptUnder deletes what is kept under the keys that begin with prefix; how many.
func (s *Store) ForgetKeptUnder(prefix string) (int, error) {
	res, err := s.db.Exec(`DELETE FROM meta WHERE substr(key, 1, ?) = ?`, len(prefix), prefix)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ForgetKept deletes key from meta.
func (s *Store) ForgetKept(key string) error {
	if key == "master" {
		defer s.accessChanged()
	}
	_, err := s.db.Exec(`DELETE FROM meta WHERE key = ?`, key)
	return err
}

// Keep keeps value under key, in place of what was there.
func (s *Store) Keep(key, value string) error {
	if key == "master" {
		defer s.accessChanged()
	}
	return s.upsert(`INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
}

// KeepFirst records a binding once and reports whether this call created it.
func (s *Store) KeepFirst(key, value string) (bool, error) {
	r, err := s.db.Exec(`INSERT OR IGNORE INTO meta (key, value) VALUES (?, ?)`, key, value)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n > 0, err
}

// liveMessage says a message is marked as being written or as carrying work that runs
// (channel.Data). It is channel_messages_live's own condition: SQLite takes a partial index only
// where the query says the same.
const liveMessage = `data LIKE '%"writing":true%' OR data LIKE '%"running":true%'`

const settleLive = `UPDATE channel_messages SET data = json_remove(data, '$.writing', '$.work.running') WHERE ` + liveMessage

// SettleLiveMessages unmarks every message that is live (liveMessage): after a restart nothing is.
func (s *Store) SettleLiveMessages() error {
	defer s.msgs.changedAll()
	_, err := s.db.Exec(settleLive)
	return err
}

// SetChannelMessageKind changes message seq's kind (an agent's message of no words that got its
// words: channel.KindWork to KindSaid).
func (s *Store) SetChannelMessageKind(channel string, seq int64, kind string) error {
	defer s.msgs.changed(channel)
	if _, err := s.db.Exec(`UPDATE channel_messages SET kind = ? WHERE channel = ? AND seq = ?`, kind, channel, seq); err != nil {
		return err
	}
	return s.reindex(channel, seq)
}
