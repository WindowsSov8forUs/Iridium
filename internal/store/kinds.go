package store

import (
	"encoding/json"
	"strings"

	"github.com/kumoSleeping/iridium/internal/search"
)

// kindsSchema is the index 聊天记录 is narrowed by (kumo, 2027-01-02; docs/channels.md "聊天记录"):
// what each message is and carries, in bits, and whose it is. satori reckons a message's (kinds.go),
// which takes its links' files; a message written again loses its row and is reckoned again. A change
// of what a bit means empties the table in a migration of its own.
const kindsSchema = `CREATE TABLE IF NOT EXISTS channel_kinds (
		channel TEXT NOT NULL,
		seq     INTEGER NOT NULL,
		bits    INTEGER NOT NULL,
		who     TEXT NOT NULL,
		PRIMARY KEY (channel, seq)
	) WITHOUT ROWID;
	CREATE TRIGGER IF NOT EXISTS channel_kinds_changed AFTER UPDATE OF channel, seq, author, name, kind, text, data, gone ON channel_messages BEGIN
		DELETE FROM channel_kinds WHERE channel = OLD.channel AND seq = OLD.seq;
	END;
	CREATE TRIGGER IF NOT EXISTS channel_kinds_deleted AFTER DELETE ON channel_messages BEGIN
		DELETE FROM channel_kinds WHERE channel = OLD.channel AND seq = OLD.seq;
	END;`

// MessageKind is a message's row of the index: its bits (none: it is gone), and whose it is.
type MessageKind struct {
	Seq  int64
	Bits int
	Who  string
}

// UnsortedMessages are messages of channel the index has not, gone ones too, at most limit.
func (s *Store) UnsortedMessages(channel string, limit int) ([]ChannelMessage, error) {
	rows, err := s.db.Query(`SELECT `+messageCols+` FROM channel_messages WHERE channel = ?1 AND seq IN (
		SELECT m.seq FROM channel_messages m WHERE m.channel = ?1 AND NOT EXISTS (SELECT 1 FROM channel_kinds k WHERE k.channel = ?1 AND k.seq = m.seq) LIMIT ?2)`, channel, limit)
	if err != nil {
		return nil, err
	}
	return messageRows(rows)
}

// SortMessages puts ms in the index, each as kind has it; one written again since it was read is
// left for the next time.
func (s *Store) SortMessages(ms []ChannelMessage, kind func(ChannelMessage) MessageKind) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range ms {
		k := kind(m)
		if _, err := tx.Exec(`INSERT OR REPLACE INTO channel_kinds (channel, seq, bits, who) SELECT channel, seq, ?, ? FROM channel_messages
			WHERE channel = ? AND seq = ? AND gone = ? AND text = ? AND data = ?`, k.Bits, k.Who, m.Channel, m.Seq, m.Gone, m.Text, m.Data); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MessageChannels are the channels with messages.
func (s *Store) MessageChannels() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT channel FROM channel_messages`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var ch string
		if err := rows.Scan(&ch); err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

// KindFilter is what messages are picked by in the index, all of it together.
type KindFilter struct {
	// All of these bits; of Any, where it has one, at least one.
	All, Any int
	// Who: one of these; nil, anyone.
	Who []string
	// Words: all of them in it (search.Query); "", any.
	Words string
	// Among: in each of these.
	Among [][]int64
}

// picks is f on channel as a condition of channel_kinds; "" when nothing can be picked.
func (f KindFilter) picks(channel string) (string, []any) {
	q, args := `channel = ? AND bits != 0 AND bits & ? = ?`, []any{channel, f.All, f.All}
	in := func(v any) {
		b, _ := json.Marshal(v)
		q, args = q+`(SELECT value FROM json_each(?))`, append(args, string(b))
	}
	if f.Any != 0 {
		q, args = q+` AND bits & ? != 0`, append(args, f.Any)
	}
	if f.Who != nil {
		q += ` AND who IN `
		in(f.Who)
	}
	for _, seqs := range f.Among {
		if len(seqs) == 0 {
			return "", nil
		}
		q += ` AND seq IN `
		in(seqs)
	}
	if strings.TrimSpace(f.Words) != "" {
		words := search.Query(f.Words)
		if words == "" {
			return "", nil
		}
		q += ` AND seq IN (SELECT m.seq FROM channel_fts f JOIN channel_messages m ON m.rowid = f.rowid WHERE f.terms MATCH ? AND m.channel = ?)`
		args = append(args, words, channel)
	}
	return q, args
}

// Kinds are the rows of channel's index f picks, in order.
func (s *Store) Kinds(channel string, f KindFilter) ([]MessageKind, error) {
	q, args := f.picks(channel)
	if q == "" {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT seq, bits, who FROM channel_kinds WHERE `+q+` ORDER BY seq`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MessageKind
	for rows.Next() {
		var k MessageKind
		if err := rows.Scan(&k.Seq, &k.Bits, &k.Who); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// KindAuthors are those whose messages channel's index has.
func (s *Store) KindAuthors(channel string) ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT who FROM channel_kinds WHERE channel = ?`, channel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var w string
		if err := rows.Scan(&w); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// CountKinds is how many messages of channel f picks.
func (s *Store) CountKinds(channel string, f KindFilter) (n int, err error) {
	q, args := f.picks(channel)
	if q == "" {
		return 0, nil
	}
	err = s.db.QueryRow(`SELECT COUNT(*) FROM channel_kinds WHERE `+q, args...).Scan(&n)
	return n, err
}

// KindMessages are the messages of channel f picks, paged as ChannelMessages.
func (s *Store) KindMessages(channel string, f KindFilter, before, after int64, limit int) ([]ChannelMessage, error) {
	q, args := f.picks(channel)
	if q == "" {
		return nil, nil
	}
	at, order := ` AND seq < ?`, `DESC`
	if after >= 0 {
		at, order, before = ` AND seq > ?`, `ASC`, after
	} else if before <= 0 {
		before = 1 << 62
	}
	rows, err := s.db.Query(`SELECT `+messageCols+` FROM channel_messages WHERE channel = ? AND gone = 0 AND seq IN (
		SELECT seq FROM channel_kinds WHERE `+q+at+` ORDER BY seq `+order+` LIMIT ?) ORDER BY seq`, append(append([]any{channel}, args...), before, limit)...)
	if err != nil {
		return nil, err
	}
	return messageRows(rows)
}
