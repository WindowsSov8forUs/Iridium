package store

import (
	"database/sql"
	"errors"
)

// CLI 补发统计 (docs/term.md "底下" 六; internal/cliusage): a CLI agent (Claude Code, Codex, pi)
// a person runs in a web terminal is counted from its transcript, after the fact, to whoever gave
// it its prompt. Its rows are usage rows of source SourceCLI; cli_cursor says how far each
// transcript is read.

// SourceCLI is Usage.Source of a row counted from a CLI agent's transcript.
const SourceCLI = "cli"

// cliUsageSchema is migration 66 (store.go schema).
const cliUsageSchema = `ALTER TABLE usage ADD COLUMN source TEXT NOT NULL DEFAULT '';
	ALTER TABLE usage ADD COLUMN term TEXT NOT NULL DEFAULT '';
	CREATE INDEX usage_cli ON usage (session, at) WHERE source = 'cli';
	CREATE TABLE cli_cursor (
		path    TEXT PRIMARY KEY,
		session TEXT NOT NULL,
		agent   TEXT NOT NULL,
		term    TEXT NOT NULL DEFAULT '',
		machine TEXT NOT NULL DEFAULT '',
		who     TEXT NOT NULL DEFAULT '',
		since   INTEGER NOT NULL DEFAULT 0,
		offset  INTEGER NOT NULL DEFAULT 0,
		head    TEXT NOT NULL DEFAULT '',
		last    TEXT NOT NULL DEFAULT '',
		at      INTEGER NOT NULL DEFAULT 0
	);`

// CLICursor is how far one transcript of a CLI agent run in a web terminal is read.
type CLICursor struct {
	Path    string // the transcript file
	Session string // the agent's own session id
	Agent   string
	Term    string // the terminal it ran in, t-xxxx
	Machine string // the computer ("": this one)
	Who     string // the last one its turns were counted to: for lines read once the terminal is gone
	Since   int64  // the process's start (ms): lines before it are not this run's
	Offset  int64  // bytes read, whole lines only
	Head    string // sha256 of its first min(4 KB, Offset) bytes: another file under the path starts over
	Last    string // where the reading stands within the agent's format (JSON, cliusage)
	At      int64  // when it was last read (ms)
}

// CLICursors are the cursors read since at (ms).
func (s *Store) CLICursors(since int64) ([]CLICursor, error) {
	rows, err := s.db.Query(`SELECT path, session, agent, term, machine, who, since, offset, head, last, at FROM cli_cursor WHERE at >= ?`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CLICursor
	for rows.Next() {
		var c CLICursor
		if err := rows.Scan(&c.Path, &c.Session, &c.Agent, &c.Term, &c.Machine, &c.Who, &c.Since, &c.Offset, &c.Head, &c.Last, &c.At); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetCLICursor writes c, and the usage it counted (AddCLIUsage) with it, in one transaction: a
// line is counted once or not at all, whenever Iridium stops.
func (s *Store) SetCLICursor(c CLICursor, us ...Usage) error {
	if c.At == 0 {
		c.At = now()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, u := range us {
		if err := addCLIUsage(tx, u); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO cli_cursor (path, session, agent, term, machine, who, since, offset, head, last, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (path) DO UPDATE SET session = excluded.session, agent = excluded.agent, term = excluded.term, machine = excluded.machine,
			who = excluded.who, since = excluded.since, offset = excluded.offset, head = excluded.head, last = excluded.last, at = excluded.at`,
		c.Path, c.Session, c.Agent, c.Term, c.Machine, c.Who, c.Since, c.Offset, c.Head, c.Last, c.At); err != nil {
		return err
	}
	return tx.Commit()
}

// DropCLICursors forgets the cursors not read since at (ms).
func (s *Store) DropCLICursors(before int64) error {
	_, err := s.db.Exec(`DELETE FROM cli_cursor WHERE at < ?`, before)
	return err
}

// addCLIUsage adds u (Source SourceCLI) to the row of its turn (its session, At, model and
// terminal), made if there is none: a turn read in several pieces is one row, counted to whom its
// first piece was.
func addCLIUsage(tx *sql.Tx, u Usage) error {
	if u.Source != SourceCLI {
		return errors.New("store: a CLI usage row is of source cli")
	}
	var id int64
	err := tx.QueryRow(`SELECT id FROM usage WHERE source = 'cli' AND session = ? AND at = ? AND model = ? AND term = ? LIMIT 1`, u.Session, u.At, u.Model, u.Term).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.Exec(`INSERT INTO usage (at, terminal, via, session, machine, channel, agent, model, input, output, cache_read, cache_write, cost_usd, source, term) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			u.At, u.Terminal, u.Via, u.Session, u.Machine, u.Channel, u.Agent, u.Model, u.Input, u.Output, u.CacheRead, u.CacheWrite, u.CostUSD, u.Source, u.Term)
		return err
	case err != nil:
		return err
	}
	_, err = tx.Exec(`UPDATE usage SET input = input + ?, output = output + ?, cache_read = cache_read + ?, cache_write = cache_write + ?,
		cost_usd = CASE WHEN ? IS NULL THEN cost_usd ELSE IFNULL(cost_usd, 0) + ? END WHERE id = ?`,
		u.Input, u.Output, u.CacheRead, u.CacheWrite, u.CostUSD, u.CostUSD, id)
	return err
}
