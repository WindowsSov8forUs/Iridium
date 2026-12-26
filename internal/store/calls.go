package store

import (
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Call is one wake of an agent (docs/route.md): message Seq of channel Channel, of Iridium Ir
// ("" this one), was given to session Session's agent as input Input, and turn Turn of it took
// that input ("" not yet). Line: how far its record went then, where what it does for the call
// begins. React: what it was given is a reaction, not words. Spoke: it said something there
// since. Held: the turn that took it ended with background tasks of the agent still running,
// Tasks those it waits for. Open till the turn that took it is over. Computers: what a call of
// another Iridium said its person may use there (session.Call), read as its input is given: in
// memory alone.
type Call struct {
	ID      int64
	Session string
	Turn    string
	Input   string
	Ir      string
	Channel string
	Seq     int64
	Line    int64
	React   bool
	Spoke   bool
	Held    bool
	Tasks   []string
	Open    bool
	At      int64

	Computers []api.CallComputer
	Peers     []string
}

const callCols = `id, session, turn, input, ir, channel, seq, line, react, spoke, held, tasks, open, at`

func scanCall(r interface{ Scan(...any) error }) (Call, error) {
	var c Call
	var tasks string
	err := r.Scan(&c.ID, &c.Session, &c.Turn, &c.Input, &c.Ir, &c.Channel, &c.Seq, &c.Line, &c.React, &c.Spoke, &c.Held, &tasks, &c.Open, &c.At)
	if tasks != "" {
		_ = json.Unmarshal([]byte(tasks), &c.Tasks)
	}
	return c, err
}

func tasksOf(c Call) string {
	if len(c.Tasks) == 0 {
		return ""
	}
	b, _ := json.Marshal(c.Tasks)
	return string(b)
}

// callsKept is how many closed calls are kept for each session (the latest).
const callsKept = 200

// AddCall keeps c, a new call: its ID.
func (s *Store) AddCall(c Call) (int64, error) {
	if c.At == 0 {
		c.At = now()
	}
	res, err := s.db.Exec(`INSERT INTO calls (session, turn, input, ir, channel, seq, line, react, spoke, held, tasks, open, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Session, c.Turn, c.Input, c.Ir, c.Channel, c.Seq, c.Line, c.React, c.Spoke, c.Held, tasksOf(c), c.Open, c.At)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// SetCall keeps call c as it is now (by its ID). One closed, those of its session closed before
// the latest callsKept go.
func (s *Store) SetCall(c Call) error {
	if _, err := s.db.Exec(`UPDATE calls SET turn = ?, line = ?, spoke = ?, held = ?, tasks = ?, open = ? WHERE id = ?`,
		c.Turn, c.Line, c.Spoke, c.Held, tasksOf(c), c.Open, c.ID); err != nil {
		return err
	}
	if c.Open {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM calls WHERE session = ? AND open = 0 AND id NOT IN
		(SELECT id FROM calls WHERE session = ? AND open = 0 ORDER BY id DESC LIMIT ?)`, c.Session, c.Session, callsKept)
	return err
}

// DropCall forgets call id: a wake that did not happen after all (its input never given).
func (s *Store) DropCall(id int64) error {
	_, err := s.db.Exec(`DELETE FROM calls WHERE id = ?`, id)
	return err
}

// OpenCalls are every session's open calls, in the order they were made. +id: ordered by id itself,
// SQLite reads every call there was, a second of a start from a cold disk, for the few in calls_open.
func (s *Store) OpenCalls() ([]Call, error) {
	return s.calls(`SELECT ` + callCols + ` FROM calls WHERE open = 1 ORDER BY +id`)
}

// TurnCalls are the calls turn of session took, open or not, in the order they were made.
func (s *Store) TurnCalls(session, turn string) ([]Call, error) {
	if turn == "" {
		return nil, nil
	}
	return s.calls(`SELECT `+callCols+` FROM calls WHERE session = ? AND turn = ? ORDER BY id`, session, turn)
}

// InputCall is the call made for input of session, open or not; false: none.
func (s *Store) InputCall(session, input string) (Call, bool) {
	if input == "" {
		return Call{}, false
	}
	cs, err := s.calls(`SELECT `+callCols+` FROM calls WHERE session = ? AND input = ? ORDER BY id DESC LIMIT 1`, session, input)
	if err != nil || len(cs) == 0 {
		return Call{}, false
	}
	return cs[0], true
}

func (s *Store) calls(q string, args ...any) ([]Call, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Call
	for rows.Next() {
		c, err := scanCall(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// callsOfMeta is migration 65's step: the calls kept in meta as "calls:<session>" (a JSON list of
// each session's open ones, before 0.2.111) are rows of calls, open, of no turn known.
func callsOfMeta(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT key, value FROM meta WHERE key LIKE 'calls:%' ORDER BY key`)
	if err != nil {
		return err
	}
	type kept struct {
		Channel string   `json:"channel"`
		Seq     int64    `json:"seq"`
		Spoke   bool     `json:"spoke"`
		From    int64    `json:"from"`
		Input   string   `json:"input"`
		React   bool     `json:"react"`
		Held    bool     `json:"held"`
		Tasks   []string `json:"tasks"`
	}
	var add []Call
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return err
		}
		var cs []kept
		if v == "" || json.Unmarshal([]byte(v), &cs) != nil {
			continue
		}
		for _, c := range cs {
			if c.Channel == "" {
				continue
			}
			add = append(add, Call{Session: strings.TrimPrefix(k, "calls:"), Input: c.Input, Channel: c.Channel, Seq: c.Seq, Line: c.From,
				React: c.React, Spoke: c.Spoke, Held: c.Held, Tasks: c.Tasks, Open: true, At: now()})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range add {
		if _, err := tx.Exec(`INSERT INTO calls (session, input, channel, seq, line, react, spoke, held, tasks, open, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?)`,
			c.Session, c.Input, c.Channel, c.Seq, c.Line, c.React, c.Spoke, c.Held, tasksOf(c), c.At); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`DELETE FROM meta WHERE key LIKE 'calls:%'`)
	return err
}
