package store

import (
	"database/sql"
	"encoding/json"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"

	"github.com/kumoSleeping/iridium/internal/transcript"
)

// copiesSaidElsewhere is migration 60's step (docs/relay.md steps 1 and 2): what an agent wrote
// went into its session's own channel first and was said where it was called after; the copies
// its own channel kept from before SaidIn was written are found and marked, and those of the
// sessions started for a channel, in whose own nobody else ever spoke, dropped.
//
// A copy is found by what was said elsewhere: a message of another channel by the session's agent
// (author "agent:<session>", its Data.Session the same) names the stretch of the agent's record
// that led to it (Data.From, Data.To, lines); the message of its own channel with the same words
// whose block lies in that stretch is the copy, the nearest the stretch's end, each one copy of
// one. A twin never settled (its ref "t:<session>:<n>", work with no words) names its own message.
// Only the agent's own words and work in its own channel are ever marked or dropped.
//
// Memory: what was said elsewhere is read once, a few numbers and a hash of its words each; a
// session's own channel is read one at a time.
func copiesSaidElsewhere(tx *sql.Tx) error {
	said, err := saidElsewhere(tx)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(said))
	for id := range said {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	mark, err := tx.Prepare(`UPDATE channel_messages SET said_in = ? WHERE channel = ? AND seq = ? AND said_in = ''`)
	if err != nil {
		return err
	}
	defer mark.Close()
	for _, id := range ids {
		if err := markCopies(tx, mark, id, said[id]); err != nil {
			return err
		}
	}
	return dropMemberCopies(tx)
}

// relayed is a message an agent said in another channel: where (there), the stretch of its record
// that led to it (from, nil: not known; to, 0: not known), its words' hash; or (twin, above 0) the
// number of the message of its own channel it is a twin of.
type relayed struct {
	there string
	from  *int64
	to    int64
	words uint64
	twin  int64
}

// saidElsewhere is, by session, what its agent said in channels other than its own.
func saidElsewhere(tx *sql.Tx) (map[string][]relayed, error) {
	rows, err := tx.Query(`SELECT author, channel, kind, ref, text,
			CASE WHEN json_valid(data) THEN json_extract(data, '$.session') END,
			CASE WHEN json_valid(data) THEN json_extract(data, '$.from') END,
			CASE WHEN json_valid(data) THEN json_extract(data, '$.to') END
		FROM channel_messages
		WHERE gone = 0 AND kind IN ('said', 'work') AND author LIKE 'agent:%' AND channel != substr(author, 7)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]relayed{}
	for rows.Next() {
		var author, there, kind, ref, text string
		var session sql.NullString
		var from, to sql.NullInt64
		if err := rows.Scan(&author, &there, &kind, &ref, &text, &session, &from, &to); err != nil {
			return nil, err
		}
		id, _ := SessionOfMember(author)
		if id == "" || session.String != id {
			continue
		}
		r := relayed{there: there, to: to.Int64}
		if from.Valid {
			r.from = new(from.Int64)
		}
		if n, ok := strings.CutPrefix(ref, "t:"+id+":"); ok {
			r.twin, _ = strconv.ParseInt(n, 10, 64)
		}
		if kind == "said" {
			r.words = wordsHash(text)
		}
		if r.twin > 0 || (r.words != 0 && (r.from != nil || r.to > 0)) {
			out[id] = append(out[id], r)
		}
	}
	return out, rows.Err()
}

// wordsHash is words as channel.Same compares them (their first 200 characters, without the
// title lines), hashed; 0 for none.
func wordsHash(text string) uint64 {
	r := []rune(strings.TrimSpace(transcript.WithoutNameLines(text)))
	if len(r) == 0 {
		return 0
	}
	if len(r) > 200 {
		r = r[:200]
	}
	h := fnv.New64a()
	h.Write([]byte(string(r)))
	return max(h.Sum64(), 1)
}

// ownWords is a message of a session's own channel by its agent, not marked yet: its number, the
// line of its record its block is at (-1: none), its words' hash.
type ownWords struct {
	seq   int64
	line  int64
	words uint64
	used  bool
}

// markCopies marks the copies in session id's own channel of what said has.
func markCopies(tx *sql.Tx, mark *sql.Stmt, id string, said []relayed) error {
	var bare int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM channels WHERE id = ?`, id).Scan(&bare); err != nil || bare > 0 {
		return err // no session's own channel
	}
	rows, err := tx.Query(`SELECT seq, text, CASE WHEN json_valid(data) THEN json_extract(data, '$.block') END
		FROM channel_messages WHERE channel = ? AND author = ? AND kind IN ('said', 'work') AND gone = 0 AND said_in = ''`, id, AgentMember(id))
	if err != nil {
		return err
	}
	var own []ownWords
	bySeq := map[int64]int{}
	byWords := map[uint64][]int{}
	for rows.Next() {
		var o ownWords
		var text string
		var block sql.NullString
		if err := rows.Scan(&o.seq, &text, &block); err != nil {
			rows.Close()
			return err
		}
		o.line, o.words = -1, wordsHash(text)
		if line, _, _ := strings.Cut(block.String, "."); block.Valid && line != "" {
			if n, err := strconv.ParseInt(line, 10, 64); err == nil {
				o.line = n
			}
		}
		bySeq[o.seq] = len(own)
		if o.words != 0 && o.line >= 0 {
			byWords[o.words] = append(byWords[o.words], len(own))
		}
		own = append(own, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range said {
		pick := -1
		if r.twin > 0 {
			if i, ok := bySeq[r.twin]; ok && !own[i].used {
				pick = i
			}
		} else {
			for _, i := range byWords[r.words] {
				o := own[i]
				if o.used || (r.from != nil && o.line < *r.from) || (r.to > 0 && o.line > r.to) {
					continue
				}
				// The nearest the stretch's end (its start, with no end known).
				if pick < 0 || (r.to > 0 && o.line > own[pick].line) || (r.to == 0 && o.line < own[pick].line) {
					pick = i
				}
			}
		}
		if pick < 0 {
			continue
		}
		own[pick].used = true
		if _, err := mark.Exec(r.there, id, own[pick].seq); err != nil {
			return err
		}
	}
	return nil
}

// dropMemberCopies drops (as taken back: their numbers stay, their words go) the words and work
// in the own channel of each session started for a channel and in it still, where nobody but its
// agent ever spoke: each is what its agent said where it was called, and nothing reads them there
// any more. One with a call open (its last words may be said yet, missed.go) is left as it is.
func dropMemberCopies(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT substr(key, 9), value FROM meta WHERE substr(key, 1, 8) = 'spawned:'`)
	if err != nil {
		return err
	}
	type member struct{ id, channel string }
	var all []member
	for rows.Next() {
		var id, v string
		if err := rows.Scan(&id, &v); err != nil {
			rows.Close()
			return err
		}
		var sp struct {
			Channel string `json:"channel"`
		}
		if json.Unmarshal([]byte(v), &sp) == nil && id != "" && sp.Channel != "" && sp.Channel != id {
			all = append(all, member{id, sp.Channel})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, m := range all {
		agent := AgentMember(m.id)
		var in, bare, others int
		var calls string
		if err := tx.QueryRow(`SELECT
				(SELECT COUNT(*) FROM channel_members WHERE channel = ? AND member = ?),
				(SELECT COUNT(*) FROM channels WHERE id = ?),
				(SELECT COUNT(*) FROM (SELECT 1 FROM channel_messages WHERE channel = ? AND author != ? AND kind IN ('user', 'said') LIMIT 1)),
				COALESCE((SELECT value FROM meta WHERE key = ?), '')`,
			m.channel, agent, m.id, m.id, agent, "calls:"+m.id).Scan(&in, &bare, &others, &calls); err != nil {
			return err
		}
		if in == 0 || bare > 0 || others > 0 || (calls != "" && calls != "[]" && calls != "null") {
			continue
		}
		const copies = `channel = ? AND author = ? AND kind IN ('said', 'work') AND gone = 0`
		if _, err := tx.Exec(`DELETE FROM channel_fts WHERE rowid IN (SELECT rowid FROM channel_messages WHERE `+copies+`)`, m.id, agent); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE channel_messages SET gone = 1, text = '', data = '' WHERE `+copies, m.id, agent); err != nil {
			return err
		}
	}
	return nil
}
