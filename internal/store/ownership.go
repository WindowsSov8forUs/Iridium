package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// ownershipSchema is schema migration 126 (docs/schema.md): running-node
// authoritative ownership rows. Intentionally has no legacy_orphan column
// (#3365, #3390).
const ownershipSchema = `CREATE TABLE IF NOT EXISTS session_ownership (
	session               TEXT PRIMARY KEY,
	for_channel           INTEGER NOT NULL DEFAULT 0,
	home                  TEXT NOT NULL DEFAULT '',
	created_by            TEXT NOT NULL DEFAULT '',
	remote_runs_in        TEXT NOT NULL DEFAULT '[]',
	remote_recoverable_in TEXT NOT NULL DEFAULT '[]',
	rev                   INTEGER NOT NULL DEFAULT 0
);`

// Meta key prefixes for channel-node ownership sync state. Only this file
// accesses them (enforced by internal/ownership/boundary_test.go).
const (
	farSeqPrefix       = "far-seq:"
	farDirtyPrefix     = "far-dirty:"
	farOwnershipPrefix = "far-ownership:"
)

// OwnershipSeat mirrors a remote channel seat stored in remote_runs_in JSON.
type OwnershipSeat struct {
	Channel  string `json:"channel"`
	Name     string `json:"name,omitempty"`
	Archived bool   `json:"archived"`
	JoinedAt int64  `json:"joinedAt"`
}

// OwnershipRecord is one row in session_ownership.
type OwnershipRecord struct {
	Session             string
	ForChannel          bool
	Home                string
	CreatedBy           string
	RemoteRunsIn        []OwnershipSeat
	RemoteRecoverableIn []string
	Rev                 int64
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// GetOwnership reads one session_ownership row.
func (s *Store) GetOwnership(session string) (OwnershipRecord, bool, error) {
	if session == "" {
		return OwnershipRecord{}, false, nil
	}
	var rec OwnershipRecord
	var fc int
	var runsRaw, recRaw string
	err := s.db.QueryRow(
		`SELECT session, for_channel, home, created_by, remote_runs_in, remote_recoverable_in, rev FROM session_ownership WHERE session = ?`,
		session,
	).Scan(&rec.Session, &fc, &rec.Home, &rec.CreatedBy, &runsRaw, &recRaw, &rec.Rev)
	if errors.Is(err, sql.ErrNoRows) {
		return OwnershipRecord{}, false, nil
	}
	if err != nil {
		return OwnershipRecord{}, false, err
	}
	rec.ForChannel = fc != 0
	if runsRaw != "" {
		if err := json.Unmarshal([]byte(runsRaw), &rec.RemoteRunsIn); err != nil {
			rec.RemoteRunsIn = nil
		}
	}
	if recRaw != "" {
		if err := json.Unmarshal([]byte(recRaw), &rec.RemoteRecoverableIn); err != nil {
			rec.RemoteRecoverableIn = nil
		}
	}
	if rec.RemoteRunsIn == nil {
		rec.RemoteRunsIn = []OwnershipSeat{}
	}
	if rec.RemoteRecoverableIn == nil {
		rec.RemoteRecoverableIn = []string{}
	}
	return rec, true, nil
}

// PutOwnership upserts one session_ownership row.
func (s *Store) PutOwnership(rec OwnershipRecord) error {
	runs := rec.RemoteRunsIn
	if runs == nil {
		runs = []OwnershipSeat{}
	}
	recov := rec.RemoteRecoverableIn
	if recov == nil {
		recov = []string{}
	}
	runsRaw, err := json.Marshal(runs)
	if err != nil {
		return err
	}
	recRaw, err := json.Marshal(recov)
	if err != nil {
		return err
	}
	return s.upsert(
		`INSERT INTO session_ownership (session, for_channel, home, created_by, remote_runs_in, remote_recoverable_in, rev)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (session) DO UPDATE SET
		   for_channel = excluded.for_channel,
		   home = excluded.home,
		   created_by = excluded.created_by,
		   remote_runs_in = excluded.remote_runs_in,
		   remote_recoverable_in = excluded.remote_recoverable_in,
		   rev = excluded.rev`,
		rec.Session, boolToInt(rec.ForChannel), rec.Home, rec.CreatedBy, string(runsRaw), string(recRaw), rec.Rev,
	)
}

// SeedOwnership inserts initial backfill rows without overwriting existing ones.
func (s *Store) SeedOwnership(records []OwnershipRecord) (int, error) {
	if len(records) == 0 {
		return 0, nil
	}
	inserted := 0
	err := s.Tx(func(tx *sql.Tx) error {
		for _, rec := range records {
			runs := rec.RemoteRunsIn
			if runs == nil {
				runs = []OwnershipSeat{}
			}
			recov := rec.RemoteRecoverableIn
			if recov == nil {
				recov = []string{}
			}
			runsRaw, err := json.Marshal(runs)
			if err != nil {
				return err
			}
			recRaw, err := json.Marshal(recov)
			if err != nil {
				return err
			}
			res, err := tx.Exec(
				`INSERT OR IGNORE INTO session_ownership (session, for_channel, home, created_by, remote_runs_in, remote_recoverable_in, rev)
				 VALUES (?, ?, ?, ?, ?, ?, ?)`,
				rec.Session, boolToInt(rec.ForChannel), rec.Home, rec.CreatedBy, string(runsRaw), string(recRaw), rec.Rev,
			)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			inserted += int(n)
		}
		return nil
	})
	return inserted, err
}

// DeleteOwnership removes one session_ownership row.
func (s *Store) DeleteOwnership(session string) error {
	if session == "" {
		return nil
	}
	return retryBusy(func() error {
		_, err := s.db.Exec(`DELETE FROM session_ownership WHERE session = ?`, session)
		return err
	})
}

// ListOwnership returns every session_ownership row sorted by session ID.
func (s *Store) ListOwnership() ([]OwnershipRecord, error) {
	rows, err := s.db.Query(
		`SELECT session, for_channel, home, created_by, remote_runs_in, remote_recoverable_in, rev FROM session_ownership ORDER BY session`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OwnershipRecord
	for rows.Next() {
		var rec OwnershipRecord
		var fc int
		var runsRaw, recRaw string
		if err := rows.Scan(&rec.Session, &fc, &rec.Home, &rec.CreatedBy, &runsRaw, &recRaw, &rec.Rev); err != nil {
			return nil, err
		}
		rec.ForChannel = fc != 0
		if runsRaw != "" {
			_ = json.Unmarshal([]byte(runsRaw), &rec.RemoteRunsIn)
		}
		if recRaw != "" {
			_ = json.Unmarshal([]byte(recRaw), &rec.RemoteRecoverableIn)
		}
		if rec.RemoteRunsIn == nil {
			rec.RemoteRunsIn = []OwnershipSeat{}
		}
		if rec.RemoteRecoverableIn == nil {
			rec.RemoteRecoverableIn = []string{}
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// InsertNewOwnershipTx writes the initial row for a brand-new channel agent
// inside JoinChannelMemberWith's SQLite transaction so seat and ownership
// commit atomically.
func (s *Store) InsertNewOwnershipTx(tx *sql.Tx, session, home, createdBy string) error {
	if session == "" {
		return nil
	}
	_, err := tx.Exec(
		`INSERT INTO session_ownership (session, for_channel, home, created_by, remote_runs_in, remote_recoverable_in, rev)
		 VALUES (?, 1, ?, ?, '[]', '[]', 1)
		 ON CONFLICT (session) DO UPDATE SET
		   for_channel = 1,
		   home = CASE WHEN session_ownership.home = '' THEN excluded.home ELSE session_ownership.home END,
		   created_by = CASE WHEN session_ownership.created_by = '' THEN excluded.created_by ELSE session_ownership.created_by END,
		   rev = session_ownership.rev + 1`,
		session, home, createdBy,
	)
	return err
}

// moveOwnershipTx re-keys session_ownership from old to next and carries
// created_by references forward within MoveAgent's SQLite transaction so a
// crash mid-/clear cannot leave next without home or break child linkage.
func moveOwnershipTx(tx *sql.Tx, old, next, oldAgentID, nextAgentID string) error {
	if _, err := tx.Exec(
		`UPDATE OR REPLACE session_ownership SET session = ?, rev = rev + 1 WHERE session = ?`,
		next, old,
	); err != nil {
		return err
	}
	if oldAgentID != "" && nextAgentID != "" && oldAgentID != nextAgentID {
		if _, err := tx.Exec(
			`UPDATE session_ownership SET created_by = ?, rev = rev + 1 WHERE created_by = ?`,
			nextAgentID, oldAgentID,
		); err != nil {
			return err
		}
	}
	return nil
}

// deleteOwnershipTx deletes session_ownership and far sync metadata inside
// DropArchive's SQLite transaction so permanent deletion is atomic.
func deleteOwnershipTx(tx *sql.Tx, sid string) error {
	if sid == "" {
		return nil
	}
	if _, err := tx.Exec(`DELETE FROM session_ownership WHERE session = ?`, sid); err != nil {
		return err
	}
	return deleteFarSyncStateTx(tx, sid)
}

func deleteFarSyncStateTx(tx *sql.Tx, sid string) error {
	return clearFarSyncStateTx(tx, sid, false)
}

func clearFarSyncStateTx(tx *sql.Tx, sid string, keepSeq bool) error {
	prefixes := []string{farSeqPrefix, farOwnershipPrefix}
	if keepSeq {
		prefixes = []string{farOwnershipPrefix}
	}
	for _, p := range prefixes {
		if err := txKeep(tx, p+sid, ""); err != nil {
			return err
		}
	}
	rows, err := tx.Query(`SELECT key, value FROM meta WHERE key LIKE ?`, farDirtyPrefix+"%")
	if err != nil {
		return err
	}
	type dirtyRow struct{ key, val string }
	var dirty []dirtyRow
	for rows.Next() {
		var dr dirtyRow
		if err := rows.Scan(&dr.key, &dr.val); err != nil {
			rows.Close()
			return err
		}
		dirty = append(dirty, dr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, dr := range dirty {
		var list []string
		if json.Unmarshal([]byte(dr.val), &list) != nil {
			continue
		}
		idx := slices.Index(list, sid)
		if idx < 0 {
			continue
		}
		list = slices.Delete(list, idx, idx+1)
		if len(list) == 0 {
			if err := txKeep(tx, dr.key, ""); err != nil {
				return err
			}
			continue
		}
		b, err := json.Marshal(list)
		if err != nil {
			return err
		}
		if err := txKeep(tx, dr.key, string(b)); err != nil {
			return err
		}
	}
	return nil
}

func txKept(tx *sql.Tx, key string) (string, error) {
	var v string
	err := tx.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func txKeep(tx *sql.Tx, key, val string) error {
	if val == "" {
		_, err := tx.Exec(`DELETE FROM meta WHERE key = ?`, key)
		return err
	}
	_, err := tx.Exec(`INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, val)
	return err
}

// FarSeq returns the current monotonic sync seq for remote session sid on this channel node.
func (s *Store) FarSeq(sid string) (int64, error) {
	raw := s.Kept(farSeqPrefix + sid)
	if raw == "" {
		return 0, nil
	}
	return strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
}

// BumpFarSeq increments far-seq:<sid> atomically and returns the new seq.
func (s *Store) BumpFarSeq(sid string) (int64, error) {
	var next int64
	err := s.Tx(func(tx *sql.Tx) error {
		raw, err := txKept(tx, farSeqPrefix+sid)
		if err != nil {
			return err
		}
		var cur int64
		if raw != "" {
			if cur, err = strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err != nil {
				cur = 0
			}
		}
		next = cur + 1
		return txKeep(tx, farSeqPrefix+sid, strconv.FormatInt(next, 10))
	})
	return next, err
}

// MarkFarDirty adds sid to peer's unacked set (far-dirty:<peer>).
func (s *Store) MarkFarDirty(peer, sid string) error {
	if peer == "" || sid == "" {
		return nil
	}
	return s.Tx(func(tx *sql.Tx) error {
		raw, err := txKept(tx, farDirtyPrefix+peer)
		if err != nil {
			return err
		}
		var list []string
		if raw != "" {
			_ = json.Unmarshal([]byte(raw), &list)
		}
		if slices.Contains(list, sid) {
			return nil
		}
		list = append(list, sid)
		slices.Sort(list)
		b, err := json.Marshal(list)
		if err != nil {
			return err
		}
		return txKeep(tx, farDirtyPrefix+peer, string(b))
	})
}

// ClearFarDirty removes sid from far-dirty:<peer> ONLY if its current seq is <= ackSeq.
func (s *Store) ClearFarDirty(peer, sid string, ackSeq int64) error {
	if peer == "" || sid == "" {
		return nil
	}
	return s.Tx(func(tx *sql.Tx) error {
		seqRaw, err := txKept(tx, farSeqPrefix+sid)
		if err != nil {
			return err
		}
		var cur int64
		if seqRaw != "" {
			cur, _ = strconv.ParseInt(strings.TrimSpace(seqRaw), 10, 64)
		}
		if cur > ackSeq {
			return nil
		}
		raw, err := txKept(tx, farDirtyPrefix+peer)
		if err != nil || raw == "" {
			return err
		}
		var list []string
		if json.Unmarshal([]byte(raw), &list) != nil {
			return nil
		}
		idx := slices.Index(list, sid)
		if idx < 0 {
			return nil
		}
		list = slices.Delete(list, idx, idx+1)
		if len(list) == 0 {
			return txKeep(tx, farDirtyPrefix+peer, "")
		}
		b, err := json.Marshal(list)
		if err != nil {
			return err
		}
		return txKeep(tx, farDirtyPrefix+peer, string(b))
	})
}

// FarDirty returns all session IDs currently marked dirty for peer.
func (s *Store) FarDirty(peer string) ([]string, error) {
	raw := s.Kept(farDirtyPrefix + peer)
	if raw == "" {
		return nil, nil
	}
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, err
	}
	return list, nil
}

// GetFarOwnershipRaw reads the JSON blob stored under far-ownership:<sid>.
func (s *Store) GetFarOwnershipRaw(sid string) (json.RawMessage, bool, error) {
	raw := s.Kept(farOwnershipPrefix + sid)
	if raw == "" {
		return nil, false, nil
	}
	return json.RawMessage(raw), true, nil
}

// PutFarOwnershipRaw stores the JSON blob under far-ownership:<sid>.
func (s *Store) PutFarOwnershipRaw(sid string, raw json.RawMessage) error {
	return s.Keep(farOwnershipPrefix+sid, string(raw))
}

// ListFarOwnershipRaw returns all far-ownership:<sid> entries keyed by session ID.
func (s *Store) ListFarOwnershipRaw() (map[string]json.RawMessage, error) {
	rows, err := s.KeptUnder(farOwnershipPrefix)
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(rows))
	for k, v := range rows {
		sid := strings.TrimPrefix(k, farOwnershipPrefix)
		if sid != "" && v != "" {
			out[sid] = json.RawMessage(v)
		}
	}
	return out, nil
}

// DeleteFarSyncState removes far-seq:, far-detached:, far-ownership:, and any
// far-dirty:* entries referencing sid.
func (s *Store) DeleteFarSyncState(sid string) error {
	if sid == "" {
		return nil
	}
	return s.Tx(func(tx *sql.Tx) error {
		return clearFarSyncStateTx(tx, sid, false)
	})
}

// ClearFarSnapshot removes far-ownership: and far-dirty:* entries for sid while
// keeping far-seq: monotonic so a cleared session later restored and re-joined
// is not dropped by peerLastSeq (#3819).
func (s *Store) ClearFarSnapshot(sid string) error {
	if sid == "" {
		return nil
	}
	return s.Tx(func(tx *sql.Tx) error {
		return clearFarSyncStateTx(tx, sid, true)
	})
}
