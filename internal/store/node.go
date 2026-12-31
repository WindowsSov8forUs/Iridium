package store

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/search"
)

// NodeKey keeps this Iridium's node ID (docs/node.md "身份"): made once, never changed.
const NodeKey = "server:node"

// Node is this Iridium's node ID (read as the store opens: loadNode): its people are
// "<node>/<login>", its agents "<node>/agent:<session>".
func (s *Store) Node() string { return s.node }

// loadNode reads this node's ID, made (gate.NewID(10)) and kept first where there is none: a new
// database, or one before 0.2.126.
func (s *Store) loadNode() error {
	if _, err := s.db.Exec(`INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value WHERE value = ''`,
		NodeKey, gate.NewID(10)); err != nil {
		return fmt.Errorf("this node's ID: %w", err)
	}
	if err := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, NodeKey).Scan(&s.node); err != nil || s.node == "" {
		return fmt.Errorf("this node's ID: %q %v", s.node, err)
	}
	return nil
}

// FarApp returns the node ID that runs session if meta keeps a far:<session> row for it.
func (s *Store) FarApp(session string) string {
	if session == "" || s.db == nil {
		return ""
	}
	var raw string
	if err := s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, "far:"+session).Scan(&raw); err != nil || raw == "" {
		return ""
	}
	var r struct {
		App string `json:"app"`
	}
	if json.Unmarshal([]byte(raw), &r) != nil {
		return ""
	}
	return r.App
}

// AgentID returns the canonical <running-node>/agent:<session> ID for session.
func (s *Store) AgentID(session string) string {
	return ident.RoutedAgentOf(s.Node(), session, s.FarApp)
}

// SessionOfMember is the session of this node member is, if it is one's local agent.
// Kept strictly for local name-pool checks; channel membership uses routed resolution.
func (s *Store) SessionOfMember(member string) (string, bool) {
	return ident.LocalSession(s.Node(), member)
}

// oldAgentMember is the member session's agent was before 0.2.126 ("agent:<session>"): what the
// migrations of the schema before it read.
func oldAgentMember(session string) string { return "agent:" + session }

// RenameApp names app old next everywhere this database names it, in one transaction: every text
// column of every table where a value is old, or begins "<old>/" (notIDs, the words, left); the
// keys that name it after their prefix ("u:", "login:", "usagename:", "usageface:", "linkfor:",
// "github:", "remote:", "shares:"…: then old, or "<old>/…"); JSON values (meta, a message's
// data) that are old or begin "<old>/"; and the <at id> of what was said, its words else as
// they are. Rows: how many each
// "table.column" had changed. A row whose new key is taken already is replaced.
func (s *Store) RenameApp(old, next string) (map[string]int64, error) {
	if old == next {
		return nil, nil
	}
	if old == "" || next == "" || strings.ContainsAny(old+next, "/: ") {
		return nil, fmt.Errorf("rename app %q to %q: not an app's ID", old, next)
	}
	return s.rewriteID(old, next, nil)
}

// RewriteMemberID replaces every reference to full member ID old with next in one transaction,
// leaving channel_members.member alone (caller drops bogus member rows via leaveAll). Used by
// upgrade 0.2.125-own-agent-logins.
func (s *Store) RewriteMemberID(old, next string) (map[string]int64, error) {
	if old == next {
		return nil, nil
	}
	if old == "" || next == "" || strings.ContainsAny(old+next, " \"") {
		return nil, fmt.Errorf("rewrite member %q to %q: bad ID", old, next)
	}
	return s.rewriteID(old, next, map[string]bool{"channel_members.member": true})
}

func (s *Store) rewriteID(old, next string, skip map[string]bool) (map[string]int64, error) {
	defer s.accessChanged()
	defer s.loginsChanged()
	defer s.bindsChanged()
	defer s.facesChanged()
	defer s.shownChanged()
	rows := map[string]int64{}
	if err := s.Tx(func(tx *sql.Tx) error { return s.renameID(tx, old, next, skip, rows, false) }); err != nil {
		return nil, err
	}
	s.msgs.changedAll()
	return rows, nil
}

// notIDs are the columns that hold words, never an ID: RenameApp leaves them.
var notIDs = map[string]bool{"name": true, "nick": true, "text": true, "intro": true, "persona": true, "background": true,
	"note": true, "out": true, "err": true, "head": true, "last": true, "command": true, "pattern": true, "tool": true,
	"path": true, "cwd": true, "passkeys": true, "token_hash": true, "hash": true, "avatar_version": true, "version": true,
	"record": true}

// renameID rewrites old to next across all ID columns, meta/profiles/avatars keys, and message
// <at id> tags in tx, skipping any "table.column" in skip. A dry run rolls back the key changes
// without opening secrets.
func (s *Store) renameID(tx *sql.Tx, old, next string, skip map[string]bool, rows map[string]int64, dry bool) error {
	renameFn := func(id string) string {
		if rest, ok := strings.CutPrefix(id, old); ok && (rest == "" || rest[0] == '/') {
			return next + rest
		}
		return id
	}
	if !dry {
		if err := s.resealMovedGitHubs(tx, renameFn); err != nil {
			return err
		}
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
			if notIDs[c] || skip[t+"."+c] {
				continue
			}
			// A GitHub binding's fields describe the external account, not an Iridium identity.
			jsonWhere := `instr("%[2]s", '"' || ?1 || '"') > 0 OR instr("%[2]s", '"' || ?1 || '/') > 0`
			if t == "meta" && c == "value" {
				jsonWhere = `key NOT GLOB 'github:*' AND (` + jsonWhere + `)`
			}
			// Whole values and "<old>/…": where the row is there under next already (a rename
			// run again, or a row written under old meanwhile), next's stays and old's goes.
			for _, q := range []string{
				`UPDATE OR IGNORE "%[1]s" SET "%[2]s" = ?2 WHERE "%[2]s" = ?1`,
				`UPDATE OR IGNORE "%[1]s" SET "%[2]s" = ?2 || substr("%[2]s", length(?1) + 1) WHERE substr("%[2]s", 1, length(?1) + 1) = ?1 || '/'`,
				`DELETE FROM "%[1]s" WHERE "%[2]s" = ?1 OR substr("%[2]s", 1, length(?1) + 1) = ?1 || '/'`,
				// JSON that names it as a value ("app":"<old>", a member "<old>/…").
				`UPDATE "%[1]s" SET "%[2]s" = replace(replace("%[2]s", '"' || ?1 || '"', '"' || ?2 || '"'), '"' || ?1 || '/', '"' || ?2 || '/')
					WHERE ` + jsonWhere,
			} {
				res, err := tx.Exec(fmt.Sprintf(q, t, c), old, next)
				if err != nil {
					return fmt.Errorf("%s.%s: %w", t, c, err)
				}
				if n, _ := res.RowsAffected(); n > 0 {
					rows[t+"."+c] += n
				}
			}
		}
	}
	// Keys "<prefix>:<old>", "<prefix>:<old>/…" and "<prefix>:<old>:…" (meta, profiles, avatars; a
	// node's faces kept, "nodeface:<old>:<path>").
	for _, t := range []string{"meta", "profiles", "avatars"} {
		named := `instr(key, ':') > 0 AND (substr(key, instr(key, ':') + 1) = ?1 OR substr(key, instr(key, ':') + 1, length(?1) + 1) IN (?1 || '/', ?1 || ':'))`
		for _, q := range []string{
			`UPDATE OR IGNORE %[1]s SET key = substr(key, 1, instr(key, ':')) || ?2 || substr(key, instr(key, ':') + length(?1) + 1) WHERE ` + named,
			`DELETE FROM %[1]s WHERE ` + named,
		} {
			res, err := tx.Exec(fmt.Sprintf(q, t), old, next)
			if err != nil {
				return fmt.Errorf("%s.key: %w", t, err)
			}
			if n, _ := res.RowsAffected(); n > 0 {
				rows[t+".key"] += n
			}
		}
	}
	// What was said: its <at id> of old, or of one of old's ("<old>/…").
	n, err := rewriteMessages(tx, `instr(text, '<at id="' || ?1 || '"') > 0 OR instr(text, '<at id="' || ?1 || '/') > 0`, []any{old}, renameFn, nil)
	if err != nil {
		return fmt.Errorf("channel_messages.text: %w", err)
	}
	if n > 0 {
		rows["channel_messages.text"] += n
	}
	return nil
}

// ---- 0.2.126-node-ids ----

// oldWebApp is the built-in app of the pages before 0.2.126: its ID now this node's own.
const oldWebApp = "ir_web"

// NodeIDsReport is what NodeIDs changed: rows by "table.column", and the copy made before.
type NodeIDsReport struct {
	Node    string
	Backup  string
	Changed map[string]int64
}

// idCols are the columns that hold an identity, each a whole value (docs/node.md "身份"): app,
// one where a login of a bot was kept as its bot, by the app's bare ID (gate.Identity.ID before
// 0.2.126): its login's ID now, "<self>/<app>/<login>" (the bot's only login).
var idCols = []struct {
	table, column string
	app           bool
}{
	{"channel_members", "member", false},
	{"channel_messages", "author", false},
	{"channel_messages", "origin", true},
	{"channel_reads", "reader", false},
	{"channel_ats", "reader", false},
	{"channel_reactions", "member", false},
	{"channel_recalls", "by", false},
	{"channels", "creator", false},
	{"channels", "named_by", false},
	{"favorites", "member", false},
	{"favorite_names", "member", false},
	{"favorite_colors", "member", false},
	{"hidden_groups", "member", false},
	{"template_uses", "login", false},
	{"appearance_uses", "login", false},
	{"inputs", "terminal", false}, // a bot's with its login apart: botInputs
	{"inputs", "payer", true},
	{"usage", "terminal", true},
	{"usage", "via", false}, // an app, by its ID
	{"openers", "terminal", true},
	{"permissions", "terminal", true},
	{"secrets", "by", true},
	{"secrets", "master", false},
	{"access", "who", false},
	{"secret_uses", "terminal", true},
	{"cli_cursor", "who", true},
	{"workspaces", "creator", false},
}

// NodeIDs is the upgrade 0.2.126-node-ids (docs/node.md "身份"): this node's ID made if there is
// none; the app ir_web and its logins made the node's (RenameApp); this node's identities written
// whole in what has a shape: members and wildcards, authors, readers, reactions, creators, on's
// from, scripts' makers, usage, inputs, openers, permissions and their "by", secrets, favorites,
// role uses, the keys and values of meta and profiles that name one, and the <at id> of what was
// said. A bare login of ir_web (one removed too: a 16-letter ID no app or bot's login has) is
// "<node>/<login>"; "agent:<s>" "<node>/agent:<s>"; "script:<n>" "<node>/script:<n>"; a bot's
// "<app>/<login>" "<node>/<app>/<login>", its "<app>/*" "<node>/<app>/*" and, where a login of
// it was kept as the bot ("<app>": idCols' app), its only login's "<node>/<app>/<login>"; an
// input a bot's login gave, by that ID (botInputs). Another Iridium's ("<its app>/…") and the
// apps as such (usage's via) stay; memories are not read. The database is copied beside itself first (<file>.v0.2.126.bak) when anything is to
// change; all of it is one transaction. Run again, it changes nothing.
func (s *Store) NodeIDs() (*NodeIDsReport, error) {
	defer s.accessChanged()
	defer s.loginsChanged()
	defer s.facesChanged()
	defer s.shownChanged()
	self := s.Node()
	rep := &NodeIDsReport{Node: self, Changed: map[string]int64{}}
	n, err := s.nodeIDsTx(self, rep, true)
	if err != nil || n == 0 {
		return rep, err
	}
	rep.Backup = s.path + ".v0.2.126.bak"
	if err := copyTo(s.db, rep.Backup); err != nil {
		return nil, fmt.Errorf("a copy before it: %w", err)
	}
	rep.Changed = map[string]int64{}
	if _, err := s.nodeIDsTx(self, rep, false); err != nil {
		return nil, err
	}
	s.msgs.changedAll()
	return rep, nil
}

// nodeIDsTx is NodeIDs' rename and rewrite, in one transaction; dry: counted, rolled back.
func (s *Store) nodeIDsTx(self string, rep *NodeIDsReport, dry bool) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var total int64
	add := func(key string, n int64) {
		if n > 0 {
			rep.Changed[key] += n
			total += n
		}
	}
	renamed := map[string]int64{}
	if err := s.renameID(tx, oldWebApp, self, nil, renamed, dry); err != nil {
		return 0, err
	}
	for k, n := range renamed {
		add(k+" (ir_web)", n)
	}
	w, err := newIDWriter(tx, self)
	if err != nil {
		return 0, err
	}
	n, err := w.botInputs(tx)
	if err != nil {
		return 0, err
	}
	add("inputs.terminal (a bot's)", n)
	for _, c := range idCols {
		n, err := rewriteColumn(tx, c.table, c.column, func(v string) string { return w.id(v, c.app) })
		if err != nil {
			return 0, err
		}
		add(c.table+"."+c.column, n)
	}
	// What wakes a member (on's from), a script's, an archived member's.
	for _, c := range []struct{ table, column string }{{"channel_members", "triggers"}, {"channel_scripts", "triggers"}} {
		n, err := rewriteColumn(tx, c.table, c.column, w.triggers)
		if err != nil {
			return 0, err
		}
		add(c.table+"."+c.column, n)
	}
	for _, col := range []string{"made", "changed"} {
		n, err := rewriteColumn(tx, "channel_scripts", col, func(v string) string { return w.jsonField(v, "member") })
		if err != nil {
			return 0, err
		}
		add("channel_scripts."+col, n)
	}
	n, err = rewriteColumn(tx, "permissions", "rules", w.byFields)
	if err != nil {
		return 0, err
	}
	add("permissions.rules", n)
	// Keys that name one: a person's card ("u:<member>"), a bot login's face ("login:<app>/<login>"),
	// the usage names and faces, a GitHub binding ("github:<id>"), an archived member
	// ("archived:<channel>/<member>").
	if !dry {
		if err := s.resealMovedGitHubs(tx, func(member string) string { return w.id(member, true) }); err != nil {
			return 0, err
		}
	}
	for _, t := range []string{"profiles", "avatars", "meta"} {
		n, err := rewriteKeys(tx, t, w.key)
		if err != nil {
			return 0, err
		}
		add(t+".key", n)
	}
	for _, p := range []string{"origin:", "askorigin:", "turnsource:"} {
		n, err := rewriteMeta(tx, p, w.origin)
		if err != nil {
			return 0, err
		}
		add("meta.value ("+p+")", n)
	}
	n, err = rewriteMeta(tx, "archived:", w.archived)
	if err != nil {
		return 0, err
	}
	add("meta.value (archived:)", n)
	// What was said: its <at id> (text), the members its events name (data).
	n, err = w.messages(tx)
	if err != nil {
		return 0, err
	}
	add("channel_messages.text/data", n)
	if dry {
		return total, nil
	}
	return total, tx.Commit()
}

// idWriter writes the identities of node self whole.
type idWriter struct {
	self   string
	logins map[string]bool   // logins of the pages (ir_web, or self: run again)
	bots   map[string]bool   // apps that are no node: bots, computers
	named  map[string]bool   // first segments of IDs kept ("<app>/…"): apps, a removed one's too
	nodes  map[string]bool   // other Iridiums linked here
	others map[string]bool   // a bot's login, by its own ID
	only   map[string]string // a bot that has one login: that login
}

// oldBotID is the ID login of bot app had from 0.2.126 till a Bot was a login of the node itself
// (UpgradeBotUsers).
func oldBotID(node, app, login string) string { return node + "/" + app + "/" + login }

var bareLogin = regexp.MustCompile(`^[a-z2-7]{16}$`)

// sessionID: what an agent's session ID may be, not a placeholder ("agent:<会话>", "agent:…").
var sessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{7,}$`)

func newIDWriter(tx *sql.Tx, self string) (*idWriter, error) {
	w := &idWriter{self: self, logins: map[string]bool{}, bots: map[string]bool{}, named: map[string]bool{}, nodes: map[string]bool{}, others: map[string]bool{}, only: map[string]string{}}
	// A removed Link's words keep its app's ID (their origin; revoking an app leaves what it said):
	// an app's, never a login's (an Iridium's ID as one of this node's people).
	for _, c := range idCols {
		rows, err := tx.Query(`SELECT DISTINCT "` + c.column + `" FROM "` + c.table + `" WHERE "` + c.column + `" LIKE '%/%'`)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", c.table, c.column, err)
		}
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				rows.Close()
				return nil, err
			}
			first, _, _ := strings.Cut(v, "/")
			w.named[first] = true
		}
		rows.Close()
	}
	rows, err := tx.Query(`SELECT id, type FROM apps`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, typ string
		if err := rows.Scan(&id, &typ); err != nil {
			rows.Close()
			return nil, err
		}
		switch {
		case id == oldWebApp || id == self:
		case typ == gate.TypeIridium:
			w.nodes[id] = true
		default:
			w.bots[id] = true
		}
	}
	rows.Close()
	rows, err = tx.Query(`SELECT app, id FROM logins`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	count := map[string]int{}
	for rows.Next() {
		var app, id string
		if err := rows.Scan(&app, &id); err != nil {
			return nil, err
		}
		if app == oldWebApp || app == self {
			w.logins[id] = true
		} else {
			w.others[id] = true
		}
		if w.bots[app] {
			count[app]++
			w.only[app] = id
		}
	}
	for app, n := range count {
		if n != 1 {
			delete(w.only, app)
		}
	}
	return w, rows.Err()
}

// botInputs writes each input a bot's login gave (the bot's bare ID, its login apart) by that
// login's ID, as one is given now (the server's loginFrom).
func (w *idWriter) botInputs(tx *sql.Tx) (int64, error) {
	rows, err := tx.Query(`SELECT rowid, terminal, login FROM inputs WHERE login <> ''`)
	if err != nil {
		return 0, fmt.Errorf("inputs: %w", err)
	}
	type change struct {
		id int64
		v  string
	}
	var cs []change
	for rows.Next() {
		var id int64
		var t, l string
		if err := rows.Scan(&id, &t, &l); err != nil {
			rows.Close()
			return 0, err
		}
		if w.bots[t] {
			cs = append(cs, change{id, oldBotID(w.self, t, l)})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, c := range cs {
		if _, err := tx.Exec(`UPDATE inputs SET terminal = ?, login = '' WHERE rowid = ?`, c.v, c.id); err != nil {
			return 0, fmt.Errorf("inputs: %w", err)
		}
	}
	return int64(len(cs)), nil
}

// login: v is a bare login of the pages: one there, or one removed (an ID no app has, nor a bot's
// login, nor any ID kept begins with).
func (w *idWriter) login(v string) bool {
	if w.logins[v] {
		return true
	}
	return bareLogin.MatchString(v) && v != w.self && !w.bots[v] && !w.nodes[v] && !w.others[v] && !w.named[v]
}

// id is identity v written whole (v as it is: whole already, another Iridium's, a word); app: a
// bot there by its bare ID is one of its logins, kept as the bot (its only login's ID).
func (w *idWriter) id(v string, app bool) string {
	switch {
	case v == "" || v == ident.Everyone || v == ident.AnyAgent:
		return v
	case strings.HasPrefix(v, ident.AgentPrefix):
		if s := v[len(ident.AgentPrefix):]; sessionID.MatchString(s) {
			return ident.AgentOf(w.self, s)
		}
		return v
	case strings.HasPrefix(v, ident.ScriptPrefix):
		if v != ident.ScriptPrefix {
			return w.self + "/" + v
		}
		return v
	}
	first, rest, two := strings.Cut(v, "/")
	switch {
	case !two:
		if app && w.only[v] != "" {
			return oldBotID(w.self, v, w.only[v])
		}
		if w.login(v) {
			return ident.PersonOf(w.self, v)
		}
		return v
	case first == oldWebApp:
		return w.self + "/" + rest
	case w.bots[first] && rest != "" && !strings.Contains(rest, "/"):
		return w.self + "/" + v
	}
	return v
}

// triggers is a member's on (JSON), its message.from written whole.
func (w *idWriter) triggers(v string) string {
	if !strings.Contains(v, `"from"`) {
		return v
	}
	var on []map[string]json.RawMessage
	if json.Unmarshal([]byte(v), &on) != nil {
		return v
	}
	changed := false
	for _, t := range on {
		var m map[string]json.RawMessage
		if json.Unmarshal(t["message"], &m) != nil || m == nil {
			continue
		}
		var from []string
		if json.Unmarshal(m["from"], &from) != nil {
			continue
		}
		for i, f := range from {
			if x := w.id(f, false); x != f {
				from[i], changed = x, true
			}
		}
		m["from"], _ = json.Marshal(from)
		t["message"], _ = json.Marshal(m)
	}
	if !changed {
		return v
	}
	return marshalKeep(on, v)
}

// jsonField is object v (JSON) with its string field k written whole.
func (w *idWriter) jsonField(v, k string) string {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(v), &m) != nil || m == nil {
		return v
	}
	var x string
	if json.Unmarshal(m[k], &x) != nil {
		return v
	}
	y := w.id(x, false)
	if y == x {
		return v
	}
	m[k], _ = json.Marshal(y)
	return marshalKeep(m, v)
}

// byFields is v (JSON) with each "by" in it written whole (a permission's rules: who allowed what).
func (w *idWriter) byFields(v string) string {
	if !strings.Contains(v, `"by"`) {
		return v
	}
	var x any
	if json.Unmarshal([]byte(v), &x) != nil {
		return v
	}
	changed := false
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case map[string]any:
			for k, e := range t {
				if s, ok := e.(string); ok && k == "by" {
					if y := w.id(s, true); y != s {
						t[k], changed = y, true
					}
					continue
				}
				walk(e)
			}
		case []any:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(x)
	if !changed {
		return v
	}
	return marshalKeep(x, v)
}

// origin is an identity kept as JSON (origin:, askorigin:, turnsource:): its app ("from") ir_web
// this node.
func (w *idWriter) origin(v string) string {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(v), &m) != nil || m == nil {
		return v
	}
	changed := false
	for _, k := range []string{"app", "from"} {
		var x string
		if json.Unmarshal(m[k], &x) == nil && x == oldWebApp {
			m[k], _ = json.Marshal(w.self)
			changed = true
		}
	}
	if !changed {
		return v
	}
	return marshalKeep(m, v)
}

// archived is an archived member's row (JSON): its on's from written whole.
func (w *idWriter) archived(v string) string {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(v), &m) != nil || m == nil || m["on"] == nil {
		return v
	}
	on := w.triggers(string(m["on"]))
	if on == string(m["on"]) {
		return v
	}
	m["on"] = json.RawMessage(on)
	return marshalKeep(m, v)
}

// key is a key that names an identity, written whole: "u:<member>", "login:<app>/<login>" (a bot's),
// "usagename:"/"usageface:<id>", "github:<id>", "archived:<channel>/<member>".
func (w *idWriter) key(k string) string {
	for _, p := range []string{"u:", "b:u:", "usagename:", "usageface:", "github:"} {
		if rest, ok := strings.CutPrefix(k, p); ok {
			return p + w.id(rest, true)
		}
	}
	if rest, ok := strings.CutPrefix(k, "login:"); ok {
		if app, _, two := strings.Cut(rest, "/"); two && w.bots[app] {
			return "login:" + w.self + "/" + rest
		}
		return k
	}
	if rest, ok := strings.CutPrefix(k, "archived:"); ok {
		if ch, m, two := strings.Cut(rest, "/"); two {
			return "archived:" + ch + "/" + w.id(m, false)
		}
	}
	return k
}

var atID = regexp.MustCompile(`<at id="([^"]*)"`)

// messages writes whole the <at id> of what was said and the members its events name.
func (w *idWriter) messages(tx *sql.Tx) (int64, error) {
	return rewriteMessages(tx, `instr(text, '<at id="') > 0
		OR (kind = 'event' AND (instr(data, '"member"') > 0 OR instr(data, '"added"') > 0 OR instr(data, '"removed"') > 0))`, nil,
		func(id string) string { return w.id(id, false) }, w.eventMembers)
}

// rewriteMessages rewrites the messages where says (with args): each <at id> of its text by at,
// its data by data (nil: as it is); those changed indexed anew.
func rewriteMessages(tx *sql.Tx, where string, args []any, at func(string) string, data func(string) string) (int64, error) {
	rows, err := tx.Query(`SELECT rowid, text, data, gone FROM channel_messages WHERE `+where, args...)
	if err != nil {
		return 0, err
	}
	type row struct {
		id         int64
		text, data string
		gone       bool
	}
	var changed []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.text, &r.data, &r.gone); err != nil {
			rows.Close()
			return 0, err
		}
		text := atID.ReplaceAllStringFunc(r.text, func(m string) string {
			return `<at id="` + at(atID.FindStringSubmatch(m)[1]) + `"`
		})
		d := r.data
		if data != nil {
			d = data(r.data)
		}
		if text != r.text || d != r.data {
			r.text, r.data = text, d
			changed = append(changed, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, r := range changed {
		if _, err := tx.Exec(`UPDATE channel_messages SET text = ?, data = ? WHERE rowid = ?`, r.text, r.data, r.id); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(`DELETE FROM channel_fts WHERE rowid = ?`, r.id); err != nil {
			return 0, err
		}
		if r.gone {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO channel_fts (rowid, terms) VALUES (?, ?)`, r.id, search.Terms(indexed(r.text, r.data))); err != nil {
			return 0, err
		}
	}
	return int64(len(changed)), nil
}

// eventMembers is a message's data (JSON) with the members its event names (member, added,
// removed) written whole.
func (w *idWriter) eventMembers(v string) string {
	if !strings.Contains(v, `"event"`) {
		return v
	}
	var d map[string]json.RawMessage
	if json.Unmarshal([]byte(v), &d) != nil || d == nil {
		return v
	}
	var ev map[string]json.RawMessage
	if json.Unmarshal(d["event"], &ev) != nil || ev == nil {
		return v
	}
	changed := false
	var m string
	if json.Unmarshal(ev["member"], &m) == nil && m != "" {
		if x := w.id(m, false); x != m {
			ev["member"], _ = json.Marshal(x)
			changed = true
		}
	}
	for _, k := range []string{"added", "removed"} {
		var l []string
		if json.Unmarshal(ev[k], &l) != nil || len(l) == 0 {
			continue
		}
		c := false
		for i, x := range l {
			if y := w.id(x, false); y != x {
				l[i], c = y, true
			}
		}
		if c {
			ev[k], _ = json.Marshal(l)
			changed = true
		}
	}
	if !changed {
		return v
	}
	d["event"], _ = json.Marshal(ev)
	return marshalKeep(d, v)
}

// marshalKeep is x as JSON, or was if it does not marshal.
func marshalKeep(x any, was string) string {
	b, err := json.Marshal(x)
	if err != nil {
		return was
	}
	return string(b)
}

// rewriteColumn writes each value of table.column anew as f says; how many rows changed.
func rewriteColumn(tx *sql.Tx, table, column string, f func(string) string) (int64, error) {
	rows, err := tx.Query(fmt.Sprintf(`SELECT rowid, "%s" FROM "%s" WHERE "%s" IS NOT NULL AND "%s" <> ''`, column, table, column, column))
	if err != nil {
		return 0, fmt.Errorf("%s.%s: %w", table, column, err)
	}
	type change struct {
		id int64
		v  string
	}
	var cs []change
	for rows.Next() {
		var id int64
		var v string
		if err := rows.Scan(&id, &v); err != nil {
			rows.Close()
			return 0, err
		}
		if x := f(v); x != v {
			cs = append(cs, change{id, x})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, c := range cs {
		if _, err := tx.Exec(fmt.Sprintf(`UPDATE OR REPLACE "%s" SET "%s" = ? WHERE rowid = ?`, table, column), c.v, c.id); err != nil {
			return 0, fmt.Errorf("%s.%s: %w", table, column, err)
		}
	}
	return int64(len(cs)), nil
}

// rewriteKeys writes each key of table (meta, profiles, avatars) anew as f says.
func rewriteKeys(tx *sql.Tx, table string, f func(string) string) (int64, error) {
	return rewriteColumn(tx, table, "key", f)
}

// rewriteMeta writes the values of meta's keys that begin with prefix anew as f says.
func rewriteMeta(tx *sql.Tx, prefix string, f func(string) string) (int64, error) {
	rows, err := tx.Query(`SELECT key, value FROM meta WHERE substr(key, 1, ?) = ? AND value <> ''`, len(prefix), prefix)
	if err != nil {
		return 0, err
	}
	changed := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return 0, err
		}
		if x := f(v); x != v {
			changed[k] = x
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for k, v := range changed {
		if _, err := tx.Exec(`UPDATE meta SET value = ? WHERE key = ?`, v, k); err != nil {
			return 0, err
		}
	}
	return int64(len(changed)), nil
}

// ---- 0.2.127-rename-leftovers ----

// leftID is an ID as a member or a wake-up names it, "<app>/<rest>" (in JSON, quoted).
var leftID = regexp.MustCompile(`^([a-z2-7]{16})/(.+)$|"([a-z2-7]{16})/([^"]+)"`)

// RenameLeftovers is the upgrade 0.2.127-rename-leftovers: an app 0.2.126 renamed to its node ID
// (RenameApp) was left under its old ID in what wakes a member (on's from), its faces kept, and a
// login written under it as it was renamed. Its old ID is read from what wakes: an "<old>/<rest>"
// there of no app is the linked Iridium's that has a login <rest> (its logins were renamed with
// it), one only; that rename is run again. What was said under an app removed before (an author)
// wakes no one, and stays. It answers the renames, old ID to new.
func (s *Store) RenameLeftovers() (map[string]string, error) {
	defer s.accessChanged()
	defer s.loginsChanged()
	out := map[string]string{}
	err := s.Tx(func(tx *sql.Tx) error {
		apps, err := strs(tx, `SELECT id FROM apps`)
		if err != nil {
			return err
		}
		known := map[string]bool{s.Node(): true}
		for _, a := range apps {
			known[a] = true
		}
		rests := map[string]map[string]bool{}
		for _, q := range []string{`SELECT member FROM channel_members`, `SELECT triggers FROM channel_members`, `SELECT approvers FROM channel_members`, `SELECT triggers FROM channel_scripts`} {
			vs, err := strs(tx, q)
			if err != nil {
				return err
			}
			for _, v := range vs {
				for _, m := range leftID.FindAllStringSubmatch(v, -1) {
					app, rest := cmp.Or(m[1], m[3]), cmp.Or(m[2], m[4])
					if known[app] || rest == "*" {
						continue
					}
					if rests[app] == nil {
						rests[app] = map[string]bool{}
					}
					rests[app][rest] = true
				}
			}
		}
		for old, rs := range rests {
			nodes := map[string]bool{}
			for r := range rs {
				ns, err := strs(tx, `SELECT l.app FROM logins l JOIN apps a ON a.id = l.app WHERE l.id = ? AND a.type = ?`, r, gate.TypeIridium)
				if err != nil {
					return err
				}
				for _, n := range ns {
					nodes[n] = true
				}
			}
			if len(nodes) != 1 {
				continue
			}
			for n := range nodes {
				if err := s.renameID(tx, old, n, nil, map[string]int64{}, false); err != nil {
					return err
				}
				out[old] = n
			}
		}
		return nil
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	s.facesChanged()
	s.shownChanged()
	s.msgs.changedAll()
	return out, nil
}
