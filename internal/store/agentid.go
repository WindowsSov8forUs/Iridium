package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/search"
)

// AgentIDReport summarizes what UpgradeFarAgentIDs changed.
type AgentIDReport struct {
	Backup  string
	Changed int64
	Rows    map[string]int64
	Ms      int64
}

// UpgradeFarAgentIDs rewrites legacy <self>/agent:<farSid> IDs to <running-node>/agent:<farSid>
// across all tables in one SQLite transaction, incrementally rebuilding channel_fts for changed
// message text/data. Before writing any row it copies the database to <path>.pre-agent-id.bak
// (if not already present). Safe to re-run (idempotent).
func (s *Store) UpgradeFarAgentIDs() (AgentIDReport, error) {
	return s.upgradeFarAgentIDs(nil)
}

func (s *Store) upgradeFarAgentIDs(afterRewrite func(*sql.Tx) error) (AgentIDReport, error) {
	start := time.Now()
	rep := AgentIDReport{Rows: map[string]int64{}}
	self := s.Node()
	if self == "" {
		return rep, nil
	}
	farMap, err := s.farAgentMap(self)
	if err != nil {
		return rep, err
	}
	if len(farMap) == 0 {
		return rep, nil
	}
	prefix := ident.AgentOf(self, "")
	pairs := make([]string, 0, len(farMap)*2)
	for sid, app := range farMap {
		pairs = append(pairs, ident.AgentOf(self, sid), ident.AgentOf(app, sid))
	}
	repl := strings.NewReplacer(pairs...)

	need, err := s.hasFarAgentIDs(prefix, repl)
	if err != nil {
		return rep, err
	}
	if !need {
		rep.Ms = time.Since(start).Milliseconds()
		return rep, nil
	}

	if s.path != "" && s.path != ":memory:" {
		bak := s.path + ".pre-agent-id.bak"
		if _, statErr := os.Stat(bak); errors.Is(statErr, os.ErrNotExist) {
			if err := copyTo(s.db, bak); err != nil {
				return rep, fmt.Errorf("backup %s: %w", bak, err)
			}
		} else if statErr != nil {
			return rep, statErr
		}
		rep.Backup = bak
	}

	defer func() {
		if rep.Changed > 0 {
			s.accessChanged()
			s.loginsChanged()
			s.bindsChanged()
			s.facesChanged()
			s.shownChanged()
			s.msgs.changedAll()
			s.unread.mu.Lock()
			s.unread.loaded, s.unread.byReader, s.unread.byChan, s.unread.chans = false, nil, nil, nil
			s.unread.mu.Unlock()
			s.voices.mu.Lock()
			s.voices.of = nil
			s.voices.mu.Unlock()
		}
	}()

	err = s.Tx(func(tx *sql.Tx) error {
		if err := rewriteFarAgentMessages(tx, prefix, repl, rep.Rows); err != nil {
			return err
		}
		tables, err := strs(tx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'channel_fts%' ORDER BY name`)
		if err != nil {
			return err
		}
		for _, t := range tables {
			cols, err := strs(tx, `SELECT name FROM pragma_table_info(?) WHERE type LIKE 'TEXT%'`, t)
			if err != nil {
				return err
			}
			for _, c := range cols {
				if t == "channel_messages" && (c == "author" || c == "origin" || c == "text" || c == "data") {
					continue
				}
				n, err := rewriteFarAgentColumn(tx, t, c, prefix, repl)
				if err != nil {
					return fmt.Errorf("%s.%s: %w", t, c, err)
				}
				if n > 0 {
					rep.Rows[t+"."+c] += n
				}
			}
		}
		if afterRewrite != nil {
			if err := afterRewrite(tx); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		rep.Changed = 0
		rep.Rows = map[string]int64{}
		return rep, err
	}
	for _, n := range rep.Rows {
		rep.Changed += n
	}
	rep.Ms = time.Since(start).Milliseconds()
	return rep, nil
}

func (s *Store) farAgentMap(self string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT key, value FROM meta WHERE key LIKE 'far:%' AND value <> ''`)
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
		sid := strings.TrimPrefix(k, "far:")
		if sid == "" {
			continue
		}
		var r struct {
			App string `json:"app"`
		}
		if json.Unmarshal([]byte(v), &r) != nil || r.App == "" || r.App == self {
			continue
		}
		out[sid] = r.App
	}
	return out, rows.Err()
}

func (s *Store) hasFarAgentIDs(prefix string, repl *strings.Replacer) (bool, error) {
	tables, err := strs(s.db, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'channel_fts%' ORDER BY name`)
	if err != nil {
		return false, err
	}
	for _, t := range tables {
		cols, err := strs(s.db, `SELECT name FROM pragma_table_info(?) WHERE type LIKE 'TEXT%'`, t)
		if err != nil {
			return false, err
		}
		for _, c := range cols {
			where := fmt.Sprintf(`instr("%s", ?) > 0`, c)
			if t == "meta" && c == "value" {
				where = `key NOT GLOB 'github:*' AND key NOT GLOB 'far:*' AND ` + where
			}
			rows, err := s.db.Query(fmt.Sprintf(`SELECT "%s" FROM "%s" WHERE %s`, c, t, where), prefix)
			if err != nil {
				return false, err
			}
			found := false
			for rows.Next() {
				var v string
				if err := rows.Scan(&v); err != nil {
					rows.Close()
					return false, err
				}
				if repl.Replace(v) != v {
					found = true
					break
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return false, err
			}
			if found {
				return true, nil
			}
		}
	}
	return false, nil
}

func rewriteFarAgentMessages(tx *sql.Tx, prefix string, repl *strings.Replacer, counts map[string]int64) error {
	rows, err := tx.Query(`SELECT rowid, author, origin, text, data, gone FROM channel_messages
		WHERE instr(author, ?1) > 0 OR instr(origin, ?1) > 0 OR instr(text, ?1) > 0 OR instr(data, ?1) > 0`, prefix)
	if err != nil {
		return err
	}
	type msgRow struct {
		id                         int64
		author, origin, text, data string
		gone                       bool
		authorChg, originChg       bool
		textChg, dataChg           bool
	}
	var changed []msgRow
	for rows.Next() {
		var r msgRow
		if err := rows.Scan(&r.id, &r.author, &r.origin, &r.text, &r.data, &r.gone); err != nil {
			rows.Close()
			return err
		}
		na, no, nt, nd := repl.Replace(r.author), repl.Replace(r.origin), repl.Replace(r.text), repl.Replace(r.data)
		r.authorChg, r.originChg, r.textChg, r.dataChg = na != r.author, no != r.origin, nt != r.text, nd != r.data
		if r.authorChg || r.originChg || r.textChg || r.dataChg {
			r.author, r.origin, r.text, r.data = na, no, nt, nd
			changed = append(changed, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range changed {
		if _, err := tx.Exec(`UPDATE channel_messages SET author = ?, origin = ?, text = ?, data = ? WHERE rowid = ?`,
			r.author, r.origin, r.text, r.data, r.id); err != nil {
			return err
		}
		if r.authorChg {
			counts["channel_messages.author"]++
		}
		if r.originChg {
			counts["channel_messages.origin"]++
		}
		if r.textChg {
			counts["channel_messages.text"]++
		}
		if r.dataChg {
			counts["channel_messages.data"]++
		}
		if r.textChg || r.dataChg {
			if _, err := tx.Exec(`DELETE FROM channel_fts WHERE rowid = ?`, r.id); err != nil {
				return err
			}
			if !r.gone {
				if _, err := tx.Exec(`INSERT INTO channel_fts (rowid, terms) VALUES (?, ?)`, r.id, search.Terms(indexed(r.text, r.data))); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func rewriteFarAgentColumn(tx *sql.Tx, table, col, prefix string, repl *strings.Replacer) (int64, error) {
	where := fmt.Sprintf(`instr("%s", ?) > 0`, col)
	if table == "meta" && col == "value" {
		where = `key NOT GLOB 'github:*' AND key NOT GLOB 'far:*' AND ` + where
	}
	type edit struct {
		rowid int64
		val   string
	}
	rows, err := tx.Query(fmt.Sprintf(`SELECT rowid, "%s" FROM "%s" WHERE %s`, col, table, where), prefix)
	if err != nil {
		return 0, err
	}
	var edits []edit
	for rows.Next() {
		var e edit
		if err := rows.Scan(&e.rowid, &e.val); err != nil {
			rows.Close()
			return 0, err
		}
		if nv := repl.Replace(e.val); nv != e.val {
			edits = append(edits, edit{rowid: e.rowid, val: nv})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(edits) == 0 {
		return 0, nil
	}
	updSQL := fmt.Sprintf(`UPDATE OR IGNORE "%s" SET "%s" = ? WHERE rowid = ?`, table, col)
	delSQL := fmt.Sprintf(`DELETE FROM "%s" WHERE rowid = ?`, table)
	var changed int64
	for _, e := range edits {
		if table == "channel_reads" && col == "reader" {
			var ch string
			var seq int64
			if err := tx.QueryRow(`SELECT channel, seq FROM channel_reads WHERE rowid = ?`, e.rowid).Scan(&ch, &seq); err != nil {
				return changed, err
			}
			res, err := tx.Exec(updSQL, e.val, e.rowid)
			if err != nil {
				return changed, err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				if _, err := tx.Exec(`UPDATE channel_reads SET seq = MAX(seq, ?) WHERE channel = ? AND reader = ?`, seq, ch, e.val); err != nil {
					return changed, err
				}
				if _, err := tx.Exec(delSQL, e.rowid); err != nil {
					return changed, err
				}
			}
			changed++
			continue
		}
		res, err := tx.Exec(updSQL, e.val, e.rowid)
		if err != nil {
			return changed, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if _, err := tx.Exec(delSQL, e.rowid); err != nil {
				return changed, err
			}
		}
		changed++
	}
	return changed, nil
}
