package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"regexp"
	"time"

	"github.com/kumoSleeping/iridium/internal/ident"
)

// DBStats reports SQLite page allocation and reclaimable freelist bytes.
type DBStats struct {
	PageCount     int64
	PageSize      int64
	FreelistCount int64
	TotalBytes    int64
	FreelistBytes int64
	AutoVacuum    int
}

// MaintenanceScan summarizes reclaimable database rows by cleanup category.
type MaintenanceScan struct {
	OutboxCount         int64
	OutboxBytes         int64
	SentInputsCount     int64
	SentInputsBytes     int64
	ClosedCallsCount    int64
	ClosedCallsBytes    int64
	LegacyRowsCount     int64
	InjectionsCount     int64
	InjectionsBytes     int64
	ArchivedFTSChannels int64
	ArchivedFTSMessages int64
	ArchivedFTSBytes    int64
}

var msgLinkRef = regexp.MustCompile(`ir:([a-z2-7]{10})|"(?:id|ref)":"([a-z2-7]{10})"|/(?:links|files(?:/[^/"'\s<>]+)?)/([a-z2-7]{10})`)

// activeSessionSQL reports whether the session identified by SQL expression col is active:
// explicitly shown (shown=1), or lacking any shown marker while still tracked by far:<id> or
// present in channel_members (matched by session ID regardless of any <node>/ prefix).
// Sessions explicitly marked archived (shown=0, local or remote) are not active.
func activeSessionSQL(col string) string {
	return `(
		EXISTS (SELECT 1 FROM shown s WHERE s.session = ` + col + ` AND s.shown = 1)
		OR (
			NOT EXISTS (SELECT 1 FROM shown s WHERE s.session = ` + col + `)
			AND (
				EXISTS (SELECT 1 FROM meta m WHERE m.key = 'far:' || ` + col + ` AND m.value <> '')
				OR EXISTS (
					SELECT 1 FROM channel_members cm
					WHERE cm.member = 'agent:' || ` + col + `
					   OR (INSTR(cm.member, '/agent:') > 0 AND SUBSTR(cm.member, INSTR(cm.member, '/agent:') + 7) = ` + col + `)
				)
			)
		)
	)`
}

// DBStats reads SQLite page_count, page_size, and freelist_count without modifying the database.
func (s *Store) DBStats(ctx context.Context) (DBStats, error) {
	var st DBStats
	if err := s.db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&st.PageCount); err != nil {
		return st, err
	}
	if err := s.db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&st.PageSize); err != nil {
		return st, err
	}
	if err := s.db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&st.FreelistCount); err != nil {
		return st, err
	}
	_ = s.db.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&st.AutoVacuum)
	st.TotalBytes = st.PageCount * st.PageSize
	st.FreelistBytes = st.FreelistCount * st.PageSize
	return st, nil
}

// ScanMaintenance collects read-only counts and byte estimates for manual DB cleanup queue items.
func (s *Store) ScanMaintenance(ctx context.Context, beforeMs int64) (MaintenanceScan, error) {
	var out MaintenanceScan
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(LENGTH(CAST(data AS BLOB))), 0) FROM outbox`).Scan(&out.OutboxCount, &out.OutboxBytes); err != nil {
		return out, err
	}
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(LENGTH(CAST(text AS BLOB))), 0)
		FROM inputs i
		WHERE i.state = 'sent'
		  AND (i.created_at < ? OR NOT EXISTS (SELECT 1 FROM shown s WHERE s.session = i.session AND s.shown = 1))`,
		beforeMs).Scan(&out.SentInputsCount, &out.SentInputsBytes); err != nil {
		return out, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(LENGTH(CAST(tasks AS BLOB)) + 160), 0) FROM calls WHERE open = 0`).Scan(&out.ClosedCallsCount, &out.ClosedCallsBytes); err != nil {
		return out, err
	}
	for _, tbl := range []string{"permissions", "session_at"} {
		var n int64
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+tbl).Scan(&n); err == nil {
			out.LegacyRowsCount += n
		}
	}
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(LENGTH(CAST(record AS BLOB))), 0)
		FROM injections i
		WHERE i.at < ? OR NOT `+activeSessionSQL("i.session"),
		beforeMs).Scan(&out.InjectionsCount, &out.InjectionsBytes); err != nil {
		return out, err
	}
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT m.channel), COUNT(*), COALESCE(SUM(LENGTH(CAST(f.terms AS BLOB))), 0)
		FROM channel_fts f
		JOIN channel_messages m ON m.rowid = f.rowid
		JOIN shown s ON s.agent = '' AND s.session = m.channel
		WHERE s.shown = 0`).Scan(&out.ArchivedFTSChannels, &out.ArchivedFTSMessages, &out.ArchivedFTSBytes); err != nil {
		return out, err
	}
	return out, nil
}

// ReferencedLinkIDs scans channel_messages, inputs, and profiles for ir:<id>,
// FileRef ("ref":"<id>"), /links/<id>, and /files/.../<id> references so logical orphan attachment
// copies can be identified without deleting active references.
func (s *Store) ReferencedLinkIDs(ctx context.Context) (map[string]bool, error) {
	refs := map[string]bool{}
	collect := func(src string) {
		if src == "" {
			return
		}
		for _, m := range msgLinkRef.FindAllStringSubmatch(src, -1) {
			if id := firstNonEmpty(m[1], m[2], m[3]); id != "" {
				refs[id] = true
			}
		}
	}
	scanOne := func(q string) error {
		rows, err := s.db.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a string
			if err := rows.Scan(&a); err != nil {
				return err
			}
			collect(a)
		}
		return rows.Err()
	}
	scanTwo := func(q string) error {
		rows, err := s.db.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a, b string
			if err := rows.Scan(&a, &b); err != nil {
				return err
			}
			collect(a)
			collect(b)
		}
		return rows.Err()
	}
	scanFour := func(q string) error {
		rows, err := s.db.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a, b, c, d string
			if err := rows.Scan(&a, &b, &c, &d); err != nil {
				return err
			}
			collect(a)
			collect(b)
			collect(c)
			collect(d)
		}
		return rows.Err()
	}
	if err := scanTwo(`SELECT text, data FROM channel_messages`); err != nil {
		return nil, err
	}
	if err := scanOne(`SELECT text FROM inputs`); err != nil {
		return nil, err
	}
	if err := scanFour(`SELECT intro, persona, avatar, background FROM profiles`); err != nil {
		return nil, err
	}
	return refs, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// CleanTransientAndLegacy deletes outbox rows, expired/inactive sent inputs, closed calls,
// and rows from retired legacy tables (permissions, session_at) in a single transaction.
func (s *Store) CleanTransientAndLegacy(ctx context.Context, beforeMs int64) (int64, error) {
	var total int64
	err := s.Tx(func(tx *sql.Tx) error {
		stmts := []struct {
			q        string
			args     []any
			optional bool
		}{
			{`DELETE FROM outbox`, nil, false},
			{`DELETE FROM inputs WHERE state = 'sent' AND (created_at < ? OR NOT EXISTS (SELECT 1 FROM shown s WHERE s.session = inputs.session AND s.shown = 1))`, []any{beforeMs}, false},
			{`DELETE FROM calls WHERE open = 0`, nil, false},
			{`DELETE FROM permissions`, nil, true},
			{`DELETE FROM session_at`, nil, true},
		}
		for _, st := range stmts {
			res, err := tx.ExecContext(ctx, st.q, st.args...)
			if err != nil {
				if st.optional {
					continue
				}
				return err
			}
			n, _ := res.RowsAffected()
			total += n
		}
		return nil
	})
	return total, err
}

// CleanArchivedInjections deletes injection records older than beforeMs or belonging to
// archived/absent sessions.
func (s *Store) CleanArchivedInjections(ctx context.Context, beforeMs int64) (int64, error) {
	var total int64
	err := s.Tx(func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			DELETE FROM injections
			WHERE at < ? OR NOT `+activeSessionSQL("injections.session"),
			beforeMs)
		if err != nil {
			return err
		}
		total, _ = res.RowsAffected()
		return nil
	})
	return total, err
}

// CleanArchivedFTS removes FTS5 index entries for archived channels while preserving
// every row in channel_messages untouched.
func (s *Store) CleanArchivedFTS(ctx context.Context) (int64, error) {
	var total int64
	err := s.Tx(func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			DELETE FROM channel_fts
			WHERE rowid IN (
				SELECT m.rowid FROM channel_messages m
				JOIN shown s ON s.agent = '' AND s.session = m.channel
				WHERE s.shown = 0
			)`)
		if err != nil {
			return err
		}
		total, _ = res.RowsAffected()
		return nil
	})
	return total, err
}

// DropArchive checks every alias under the same transaction as staging the
// files. A concurrent restore, subscription or peer hold vetoes the deletion.
func (s *Store) DropArchive(agent string, ids map[string]int64, heldPrefix string, keepNative bool, stage func() error) error {
	if len(ids) == 0 {
		return errors.New("missing archive")
	}
	defer s.shownChanged()
	return s.Tx(func(tx *sql.Tx) error {
		for id, at := range ids {
			var marked int
			err := tx.QueryRow(`SELECT count(*) FROM shown WHERE agent=? AND session=? AND shown=0 AND at=? AND quiet_until<=?`, agent, id, at, now()).Scan(&marked)
			if err != nil {
				return err
			}
			if marked != 1 {
				return errors.New("archive changed")
			}
			var used bool
			err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM channel_members WHERE member=?) OR EXISTS(SELECT 1 FROM meta WHERE key GLOB ? AND value!='') OR EXISTS(SELECT 1 FROM shown WHERE session=? AND shown=1)`, ident.AgentOf(s.Node(), id), heldPrefix+id+"/*", id).Scan(&used)
			if err != nil {
				return err
			}
			if used {
				return errors.New("session in use")
			}
			if !keepNative {
				if _, err := tx.Exec("DELETE FROM shown WHERE agent=? AND session=? AND shown=0", agent, id); err != nil {
					return err
				}
			}
		}
		return stage()
	})
}

// Vacuum runs outside a transaction; SQLite may require twice the file size
// in free space for the new database and rollback journal.
func (s *Store) Vacuum(ctx context.Context) error {
	st, err := os.Stat(s.path)
	if err != nil {
		return err
	}
	free, err := freeSpace(s.path)
	if err != nil {
		return err
	}
	if free < uint64(st.Size())*2+(64<<20) {
		return fmt.Errorf("insufficient disk space: %d bytes free", free)
	}
	if _, err := s.db.ExecContext(ctx, "PRAGMA auto_vacuum = INCREMENTAL"); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "VACUUM")
	return err
}

// AutoMaintain prunes the outbox and the quota readings (inputs stay: they are who said each message), runs a passive WAL checkpoint, and reclaims up to
// 4096 freelist pages (~16 MiB) via non-blocking incremental_vacuum when incremental mode is active.
func (s *Store) AutoMaintain(ctx context.Context) error {
	return s.AutoMaintainAt(ctx, time.Now())
}

// AutoMaintainAt runs AutoMaintain relative to now.
func (s *Store) AutoMaintainAt(ctx context.Context, nowRef time.Time) error {
	outboxBefore := nowRef.Add(-24 * time.Hour).UnixMilli()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM outbox WHERE at < ?`, outboxBefore); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM quota_readings WHERE at < ?`, nowRef.Add(-quotaReadingsKeep).UnixMilli()); err != nil {
		return err
	}
	_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`)
	var mode int
	if err := s.db.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&mode); err == nil && mode == 2 {
		if _, err := s.db.ExecContext(ctx, `PRAGMA incremental_vacuum(4096)`); err != nil {
			return err
		}
	}
	return nil
}
