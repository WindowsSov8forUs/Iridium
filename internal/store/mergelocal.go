package store

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// The host's "local" split by what it meant (docs/node.md "升级", 0.2.115): a person, one login
// of ir_web's (the person, 0.2.116 till 2026-12-07; now the first person there, or one made for
// it); Iridium's own words, "system"; both, where the rows cannot tell, that person.
// A place keeps none ("" is this node already: channels.machine, usage.machine). What another
// Iridium or a computer said is theirs and stays (inputs.login, "usagename:<app>/local"): read as
// that side's (an alias).

// hostID and systemID are the stored IDs (gate.HostID, api.SystemID; not imported: the store is
// below them). noteUser is Iridium's lines' author before 0.2.115 (satori.NoteUser then).
const (
	hostID      = "local"
	systemID    = "system"
	noteUser    = "iridium"
	oldIridium  = "Iridium" // the terminal of Iridium's own lines before 0.2.115 (api.SourceIridium)
	everyoneRow = "*"
)

// hostMembers are the host as a channel's member, a reader, a favorite's: "local/*" (the host's
// one way, its app's all) and "local/local".
var hostMembers = []string{hostID + "/*", hostID + "/" + hostID}

// MergeReport is what MergeLocal changed, by "table.column (to)", and what it left.
type MergeReport struct {
	Person  string
	Changed map[string]int64
	// Dropped: host rows whose person's row was there already, or that the channel's people
	// covered (everyone, all of ir_web) with nothing of their own; by table.
	Dropped map[string]int64
}

// Total is how many rows it changed or dropped.
func (r *MergeReport) Total() int64 {
	var n int64
	for _, v := range r.Changed {
		n += v
	}
	for _, v := range r.Dropped {
		n += v
	}
	return n
}

func (r *MergeReport) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "local split into %s:", r.Person)
	for _, part := range []struct {
		what string
		m    map[string]int64
	}{{"changed", r.Changed}, {"dropped", r.Dropped}} {
		keys := make([]string, 0, len(part.m))
		for k, n := range part.m {
			if n > 0 {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, " %s %s %d;", part.what, k, part.m[k])
		}
	}
	return b.String()
}

// MergeLocal splits the host's "local" in the stored rows (docs/node.md "升级"): the person into
// the person's login (into, its ID), Iridium's own words into "system". One transaction; run
// again, it changes nothing. intoName is the person's name now, for the rows that keep a name.
func (s *Store) MergeLocal(into, intoName string) (*MergeReport, error) {
	if into == "" || into == hostID {
		return nil, fmt.Errorf("merge local: no one to merge into")
	}
	rep := &MergeReport{Person: into, Changed: map[string]int64{}, Dropped: map[string]int64{}}
	// A step of 0.2.115 (server upgrade.go): what it reads and writes is as kept before 0.2.126.
	err := s.Tx(func(tx *sql.Tx) error { return mergeLocal(tx, rep, into, intoName, oldWebApp) })
	if err != nil {
		return nil, err
	}
	return rep, nil
}

func mergeLocal(tx *sql.Tx, rep *MergeReport, into, intoName, webApp string) error {
	member := webApp + "/" + into
	exec := func(key string, dropped bool, q string, args ...any) error {
		res, err := tx.Exec(q, args...)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		n, _ := res.RowsAffected()
		if dropped {
			rep.Dropped[key] += n
		} else {
			rep.Changed[key] += n
		}
		return nil
	}
	hm := "('" + hostMembers[0] + "', '" + hostMembers[1] + "')"

	// A channel's people: the host's row goes where the person is one already (its own row, or
	// everyone, or all of ir_web) and it has nothing of its own (what wakes it is a person's
	// default, no nick); else it becomes the person's.
	if err := exec("channel_members", true, `DELETE FROM channel_members WHERE member IN `+hm+` AND (
			EXISTS (SELECT 1 FROM channel_members o WHERE o.channel = channel_members.channel AND o.member = ?)
			OR (triggers IN ('', 'all') AND nick = '' AND EXISTS (SELECT 1 FROM channel_members o
				WHERE o.channel = channel_members.channel AND o.member IN (?, ?))))`,
		member, everyoneRow, webApp+"/*"); err != nil {
		return err
	}
	// Both host rows in one channel: the one written first stays.
	if err := exec("channel_members", true, `DELETE FROM channel_members WHERE member = ? AND EXISTS (
			SELECT 1 FROM channel_members o WHERE o.channel = channel_members.channel AND o.member = ?)`,
		hostMembers[1], hostMembers[0]); err != nil {
		return err
	}
	if err := exec("channel_members.member (person)", false, `UPDATE channel_members SET member = ? WHERE member IN `+hm, member); err != nil {
		return err
	}
	// What wakes an agent, from whom: the host's entries are the person's.
	for _, m := range hostMembers {
		if err := exec("channel_members.triggers (person)", false, `UPDATE channel_members SET triggers = replace(triggers, ?, ?) WHERE instr(triggers, ?) > 0`,
			`"`+m+`"`, `"`+member+`"`, `"`+m+`"`); err != nil {
			return err
		}
	}

	// How far it read, its @ marks: the farther of the person's and the host's.
	for _, t := range []struct{ table, col string }{{"channel_reads", "reader"}, {"channel_ats", "reader"}} {
		if err := exec(t.table+"."+t.col+" (person)", false, `UPDATE `+t.table+` SET seq = MAX(seq, (SELECT MAX(h.seq) FROM `+t.table+` h
				WHERE h.channel = `+t.table+`.channel AND h.`+t.col+` IN `+hm+`))
			WHERE `+t.col+` = ? AND EXISTS (SELECT 1 FROM `+t.table+` h WHERE h.channel = `+t.table+`.channel AND h.`+t.col+` IN `+hm+`)`,
			member); err != nil {
			return err
		}
		if err := exec(t.table, true, `DELETE FROM `+t.table+` WHERE `+t.col+` IN `+hm+` AND EXISTS (
				SELECT 1 FROM `+t.table+` o WHERE o.channel = `+t.table+`.channel AND o.`+t.col+` = ?)`, member); err != nil {
			return err
		}
		if err := exec(t.table, true, `DELETE FROM `+t.table+` WHERE `+t.col+` = ? AND EXISTS (
				SELECT 1 FROM `+t.table+` o WHERE o.channel = `+t.table+`.channel AND o.`+t.col+` = ?)`, hostMembers[1], hostMembers[0]); err != nil {
			return err
		}
		if err := exec(t.table+"."+t.col+" (person)", false, `UPDATE `+t.table+` SET `+t.col+` = ? WHERE `+t.col+` IN `+hm, member); err != nil {
			return err
		}
	}
	if err := exec("channel_reads.name (person)", false, `UPDATE channel_reads SET name = ? WHERE reader = ? AND name IN ('Iridium', '主机', '本机')`, intoName, member); err != nil {
		return err
	}

	// Favorites and reactions are the person's; one it has already, the host's goes.
	for _, t := range []struct{ table, col string }{{"favorites", "member"}, {"channel_reactions", "member"}} {
		if err := exec(t.table+"."+t.col+" (person)", false, `UPDATE OR IGNORE `+t.table+` SET `+t.col+` = ? WHERE `+t.col+` IN `+hm, member); err != nil {
			return err
		}
		if err := exec(t.table, true, `DELETE FROM `+t.table+` WHERE `+t.col+` IN `+hm); err != nil {
			return err
		}
	}

	// Messages: the host's are a person's (its window, its ir, its page), the person's; Iridium's
	// own lines (the author "iridium"; migration 75 made them events by no one) none's. A turn's
	// origin likewise.
	if err := exec("channel_messages.author (person)", false, `UPDATE channel_messages SET author = ?,
			name = CASE WHEN name IN ('Iridium', '主机', '本机', '') THEN ? ELSE name END WHERE author = ?`, into, intoName, hostID); err != nil {
		return err
	}
	if err := exec("channel_messages.author (system)", false, `UPDATE channel_messages SET author = '' WHERE author IN (?, ?)`, systemID, noteUser); err != nil {
		return err
	}
	if err := exec("channel_messages.origin (person)", false, `UPDATE channel_messages SET origin = ? WHERE origin = ?`, into, hostID); err != nil {
		return err
	}
	if err := exec("channel_recalls.by (person)", false, `UPDATE channel_recalls SET by = ? WHERE by IN (?, ?, ?)`, into, hostID, hostMembers[0], hostMembers[1]); err != nil {
		return err
	}
	for _, col := range []string{"creator", "named_by"} {
		if err := exec("channels."+col+" (person)", false, `UPDATE channels SET `+col+` = ? WHERE `+col+` = ?`, into, hostID); err != nil {
			return err
		}
	}

	// What was given to the agents: Iridium's relays and lines (the tag Iridium, "@<agent>", a
	// turn resumed; the terminal Iridium) are system's; the rest the host gave, the person's.
	if err := exec("inputs.terminal (system)", false, `UPDATE inputs SET terminal = ? WHERE terminal = ?
			OR (terminal = ? AND (tag IN ('Iridium', 'quota-resume') OR substr(tag, 1, 1) = '@'))`, systemID, oldIridium, hostID); err != nil {
		return err
	}
	if err := exec("inputs.terminal (person)", false, `UPDATE inputs SET terminal = ? WHERE terminal = ?`, into, hostID); err != nil {
		return err
	}
	// Usage: a turn Iridium began is a person's (kumo, 2026-12-07), as repayIridium finds it; the
	// rest the host began, the person's.
	if err := repayIridium(tx, rep, into); err != nil {
		return err
	}
	for _, t := range []string{"usage", "openers", "secret_uses"} {
		if err := exec(t+".terminal (person)", false, `UPDATE `+t+` SET terminal = ? WHERE terminal = ?`, into, hostID); err != nil {
			return err
		}
	}

	// The host's rules: the person's where it has none of its own. Who set Claude's rules: that person.
	if err := exec("permissions.terminal (person)", false, `UPDATE OR IGNORE permissions SET terminal = ? WHERE terminal = ?`, into, hostID); err != nil {
		return err
	}
	if err := exec("permissions", true, `DELETE FROM permissions WHERE terminal = ?`, hostID); err != nil {
		return err
	}
	if err := exec("permissions.rules (person)", false, `UPDATE permissions SET rules = replace(rules, '"by":"local"', ?) WHERE instr(rules, '"by":"local"') > 0`, `"by":"`+into+`"`); err != nil {
		return err
	}

	// The host's GitHub, the person's where it has none.
	if err := exec("meta github (person)", false, `UPDATE OR IGNORE meta SET key = ? WHERE key = ?`, "github:"+into, "github:"+hostID); err != nil {
		return err
	}
	if err := exec("meta", true, `DELETE FROM meta WHERE key = ?`, "github:"+hostID); err != nil {
		return err
	}
	// A script last changed by the host: by the person.
	for _, col := range []string{"made", "changed"} {
		for _, m := range hostMembers {
			if err := exec("channel_scripts."+col+" (person)", false, `UPDATE channel_scripts SET `+col+` = replace(`+col+`, ?, ?) WHERE instr(`+col+`, ?) > 0`,
				`"member":"`+m+`"`, `"member":"`+member+`"`, `"member":"`+m+`"`); err != nil {
				return err
			}
		}
	}
	return nil
}

// LocalLeft counts the rows that still name the host, by "table.column": what MergeLocal leaves
// on purpose (another side's, a place) and what it missed.
func (s *Store) LocalLeft() (map[string]int64, error) {
	out := map[string]int64{}
	checks := []struct{ key, q string }{
		{"channel_members.member", `SELECT COUNT(*) FROM channel_members WHERE member IN ('local/*', 'local/local')`},
		{"channel_reads.reader", `SELECT COUNT(*) FROM channel_reads WHERE reader IN ('local/*', 'local/local', 'local')`},
		{"channel_messages.author", `SELECT COUNT(*) FROM channel_messages WHERE author IN ('local', 'iridium')`},
		{"channel_messages.origin", `SELECT COUNT(*) FROM channel_messages WHERE origin = 'local'`},
		{"channels.creator", `SELECT COUNT(*) FROM channels WHERE creator = 'local' OR named_by = 'local'`},
		{"inputs.terminal", `SELECT COUNT(*) FROM inputs WHERE terminal IN ('local', 'Iridium')`},
		{"usage.terminal", `SELECT COUNT(*) FROM usage WHERE terminal IN ('local', 'Iridium', 'system')`},
		{"openers.terminal", `SELECT COUNT(*) FROM openers WHERE terminal = 'local'`},
		{"permissions", `SELECT COUNT(*) FROM permissions WHERE terminal = 'local' OR instr(rules, '"by":"local"') > 0`},
		{"inputs.login (another side's)", `SELECT COUNT(*) FROM inputs WHERE login = 'local'`},
	}
	for _, c := range checks {
		var n int64
		if err := s.db.QueryRow(c.q).Scan(&n); err != nil {
			return nil, fmt.Errorf("%s: %w", c.key, err)
		}
		if n > 0 {
			out[c.key] = n
		}
	}
	return out, nil
}

// repayIridium counts each usage row a turn Iridium began wrote to a person, as session.payer
// does now (kumo, 2026-12-07). The turn's input is the last one given to its session before the
// row. It is Iridium's if the input is one of Iridium's own (inputs.terminal system, by now), or
// the message it was given for is a line of Iridium's (a greeting, a wake-up: written as from the
// one who invited it before 0.2.115). Such a row is counted to: for an agent's words passed on,
// the person whose run it was (the message's origin); the newest person's message of that channel
// after what the session was given there before; else, as it was, a person's row; else its
// session's opener; else the person. A row of the host's whose turn a person's input began is left
// (the person's).
func repayIridium(tx *sql.Tx, rep *MergeReport, into string) error {
	type row struct {
		id       int64
		terminal string
		session  string
		at       int64
	}
	rs, err := tx.Query(`SELECT id, terminal, session, at FROM usage ORDER BY session, at, id`)
	if err != nil {
		return fmt.Errorf("usage: %w", err)
	}
	var rows []row
	for rs.Next() {
		var r row
		if err := rs.Scan(&r.id, &r.terminal, &r.session, &r.at); err != nil {
			rs.Close()
			return fmt.Errorf("usage: %w", err)
		}
		rows = append(rows, r)
	}
	rs.Close()
	if err := rs.Err(); err != nil {
		return fmt.Errorf("usage: %w", err)
	}
	// Each session's inputs, in the order they were given.
	type given struct {
		id, terminal, tag string
		at                int64
	}
	ins := map[string][]given{}
	is, err := tx.Query(`SELECT id, session, terminal, tag, COALESCE(sent_at, created_at) AS t FROM inputs ORDER BY session, t, rowid`)
	if err != nil {
		return fmt.Errorf("inputs: %w", err)
	}
	for is.Next() {
		var g given
		var session string
		if err := is.Scan(&g.id, &session, &g.terminal, &g.tag, &g.at); err != nil {
			is.Close()
			return fmt.Errorf("inputs: %w", err)
		}
		ins[session] = append(ins[session], g)
	}
	is.Close()
	if err := is.Err(); err != nil {
		return fmt.Errorf("inputs: %w", err)
	}
	// began is the input that began the turn session wrote a row of at at, after its row before
	// at after: the first given between them; none, the last given before (a turn its agent
	// began itself goes on from it).
	began := func(session string, after, at int64) (g given) {
		for _, x := range ins[session] {
			if x.at > at {
				break
			}
			if x.at > after {
				return x
			}
			g = x
		}
		return g
	}
	// person is who author (a message's) is, as usage counts: the host's, the person; none for
	// Iridium's, an agent's, a script's.
	person := func(author string) string {
		switch {
		case author == hostID:
			return into
		case author == "" || author == systemID || author == noteUser || author == oldIridium || strings.Contains(author, ":"):
			return ""
		}
		return author
	}
	var last row
	for _, r := range rows {
		after := int64(-1)
		if last.session == r.session {
			after = last.at
		}
		last = r
		hosts := r.terminal == hostID || r.terminal == oldIridium || r.terminal == systemID
		g := began(r.session, after, r.at)
		input, terminal, tag := g.id, g.terminal, g.tag
		own := terminal == systemID || terminal == oldIridium
		var ch, author, origin string
		var seq int64
		if input != "" && tx.QueryRow(`SELECT i.channel, i.seq, m.author, m.origin FROM injections i
				JOIN channel_messages m ON m.channel = i.channel AND m.seq = i.seq WHERE i.session = ? AND i.input = ? AND i.channel != ''`,
			r.session, input).Scan(&ch, &seq, &author, &origin) != nil {
			ch = ""
		}
		called := ch != "" && person(author) == "" && !strings.HasPrefix(author, "agent:")
		if !own && !called && (!hosts || r.terminal == hostID && input != "") {
			continue // a person's turn: theirs (the host's, the person's)
		}
		who := ""
		if ch != "" {
			if strings.HasPrefix(tag, "@") {
				who = person(origin)
			}
			if who == "" {
				var before int64
				_ = tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM injections WHERE session = ? AND channel = ? AND seq < ?`, r.session, ch, seq).Scan(&before)
				ms, err := tx.Query(`SELECT author FROM channel_messages WHERE channel = ? AND seq > ? AND seq <= ? AND kind = 'user'
						ORDER BY seq DESC`, ch, before, seq)
				if err != nil {
					return fmt.Errorf("usage: %w", err)
				}
				for ms.Next() && who == "" {
					var a string
					if ms.Scan(&a) == nil {
						who = person(a)
					}
				}
				ms.Close()
			}
		}
		if who == "" && !hosts {
			continue // as it was: whose turn it joined, who invited it
		}
		if who == "" {
			var op string
			_ = tx.QueryRow(`SELECT terminal FROM openers WHERE session = ?`, r.session).Scan(&op)
			who = person(op)
		}
		if who == "" {
			who = into
		}
		if who == r.terminal {
			continue
		}
		via := ""
		if app, _, ok := strings.Cut(who, "/"); ok {
			via = app
		}
		if _, err := tx.Exec(`UPDATE usage SET terminal = ?, via = ? WHERE id = ?`, who, via, r.id); err != nil {
			return fmt.Errorf("usage: %w", err)
		}
		rep.Changed["usage.terminal (payer)"]++
	}
	return nil
}
