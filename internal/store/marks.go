package store

import "database/sql"

// Marks (kumo, 2027-01-02; docs/channels.md "书签"): the messages of a channel a person marked to
// find again; theirs alone, the same on each of their devices.
const marksSchema = `CREATE TABLE IF NOT EXISTS channel_marks (
		channel TEXT NOT NULL,
		seq     INTEGER NOT NULL,
		member  TEXT NOT NULL,
		at      INTEGER NOT NULL,
		PRIMARY KEY (channel, member, seq)
	);`

// SetMark marks message seq of channel for member, or takes the mark off.
func (s *Store) SetMark(channel string, seq int64, member string, on bool) error {
	if !on {
		_, err := s.db.Exec(`DELETE FROM channel_marks WHERE channel = ? AND member = ? AND seq = ?`, channel, member, seq)
		return err
	}
	_, err := s.db.Exec(`INSERT OR IGNORE INTO channel_marks (channel, seq, member, at) VALUES (?, ?, ?, ?)`, channel, seq, member, now())
	return err
}

// Marks are the messages of channel member marked.
func (s *Store) Marks(channel, member string) (map[int64]bool, error) {
	rows, err := s.db.Query(`SELECT seq FROM channel_marks WHERE channel = ? AND member = ?`, channel, member)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var n int64
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
	}
	return out, rows.Err()
}

// ChannelChoices are the messages of channel that pick an option of another (their data's
// choice), in order.
func (s *Store) ChannelChoices(channel string) ([]ChannelMessage, error) {
	rows, err := s.db.Query(`SELECT `+messageCols+` FROM channel_messages WHERE channel = ? AND gone = 0 AND data LIKE '%"choice":%' ORDER BY seq`, channel)
	if err != nil {
		return nil, err
	}
	return messageRows(rows)
}

func messageRows(rows *sql.Rows) ([]ChannelMessage, error) {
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
