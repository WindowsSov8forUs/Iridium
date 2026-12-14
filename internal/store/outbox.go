package store

import "time"

// VisitOutbox walks the newest events first, stopping as soon as the reader
// has enough usable events. The reader must not call back into the store.
func (s *Store) VisitOutbox(plugin string, since time.Time, visit func([]byte) bool) error {
	rows, err := s.db.Query("SELECT data FROM outbox WHERE plugin = ? AND at >= ? ORDER BY seq DESC", plugin, since.UnixMilli())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return err
		}
		if !visit(data) {
			break
		}
	}
	return rows.Err()
}
