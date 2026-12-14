package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kumoSleeping/iridium/internal/gate"
)

// A database as 0.2.125 left it: the pages' people logins of ir_web, by their bare IDs; agents
// "agent:<session>"; a bot's logins "<app>/<login>"; another Iridium's ("<its app>/<login>").
const (
	fxBot    = "botapp"
	fxPeer   = "peerpeerpeerpeer"
	fxKumo   = "kumokumokumokumo"
	fxGone   = "zzzzzzzzzzzzzzzz" // a login of ir_web removed since, by its ID alone
	fxOtae   = "otaeotaeotaeotae"
	fxDesk   = "deskdeskdeskdesk" // a computer, kumo's, shared with otae
	fxOldApp = "c35atpp4mfxxxmov" // a Link removed since: its person's words, by it (origin)
	fxAgent  = "agent:sess-0001aa"
	fxAgent2 = "agent:sess-0002bb"
)

func nodeFixture(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	for _, q := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO apps (id, name, type, created_at) VALUES ('ir_web', 'ir_web', '', 1), (?, 'koishi', '', 1), (?, 'otae', ?, 1)`, []any{fxBot, fxPeer, gate.TypeIridium}},
		{`INSERT INTO logins (app, id, name, created_at) VALUES ('ir_web', ?, 'kumo', 1), (?, 'u1', 'Uno', 1), (?, 'p1', 'P', 1), ('ir_web', ?, 'otae', 1)`, []any{fxKumo, fxBot, fxPeer, fxOtae}},
		{`INSERT INTO apps (id, name, type, owner, created_at) VALUES (?, 'desk', ?, ?, 1)`, []any{fxDesk, gate.TypeComputer, fxKumo}},
		{`INSERT INTO meta (key, value) VALUES (?, ?)`, []any{"computerUsers:" + fxDesk, `["` + fxOtae + `"]`}},
		{`INSERT INTO channels (id, creator, created_at) VALUES ('c1', ?, 1)`, []any{fxKumo}},
		{`INSERT INTO channel_members (channel, member, triggers, joined_at) VALUES ('c1', ?, ?, 1), ('c1', 'ir_web/*', '', 1),
			('c1', ?, '', 1), ('c1', ?, '', 1), ('c1', ?, '', 1), ('c1', '*', '', 1), ('c1', 'agent:*', '', 1)`,
			[]any{fxAgent, `[{"message":{"from":["ir_web/*","` + fxAgent2 + `","*"]}}]`, fxBot + "/*", fxKumo, fxPeer + "/p1"}},
		{`INSERT INTO channel_messages (channel, seq, author, kind, text, origin, at) VALUES
			('c1', 1, ?, 'said', ?, '', 1), ('c1', 2, ?, 'said', 'hi', ?, 1), ('c1', 3, ?, 'said', 'yo', '', 1),
			('c1', 4, ?, 'said', 'p', ?, 1), ('c1', 5, ?, 'said', 'gone', '', 1), ('c1', 6, ?, 'said', 'old', ?, 1)`,
			[]any{fxKumo, `<at id="` + fxAgent + `"/> look, <at id="agent:<会话>"/> as written`, fxBot + "/u1", fxBot, fxAgent, fxPeer + "/p1", fxPeer, fxGone, fxOldApp + "/hizev6sebkwmhnvi", fxOldApp}},
		{`INSERT INTO usage (at, terminal, via, session, agent, model, input, output, cache_read, cache_write) VALUES
			(1, ?, ?, 's', 'claude', 'm', 1, 1, 0, 0), (1, ?, '', 's', 'claude', 'm', 1, 1, 0, 0), (1, ?, ?, 's', 'claude', 'm', 1, 1, 0, 0)`,
			[]any{fxBot + "/u1", fxBot, fxKumo, fxPeer + "/p1", fxPeer}},
		{`INSERT INTO inputs (id, session, terminal, login, text, state, created_at) VALUES ('i1', 's', ?, '', 'x', 'sent', 1), ('i2', 's', ?, 'u1', 'y', 'sent', 1)`, []any{fxKumo, fxBot}},
		{`INSERT INTO openers (session, terminal, at) VALUES ('s', ?, 1)`, []any{fxBot}},
		{`INSERT INTO meta (key, value) VALUES (?, 'Uno'), (?, 'P'), (?, '{"app":"ir_web","login":"` + fxKumo + `"}')`,
			[]any{"usagename:" + fxBot + "/u1", "usagename:" + fxPeer + "/p1", "origin:s"}},
		{`INSERT INTO profiles (key, at) VALUES (?, 1), (?, 1)`, []any{"u:" + fxAgent, "u:" + fxKumo}},
		{`INSERT INTO avatars (key, image, version, at) VALUES (?, x'00', 'v', 1), (?, x'00', 'v', 1)`, []any{"login:" + fxBot + "/u1", "login:" + fxPeer + "/p1"}},
	} {
		if _, err := s.db.Exec(q.q, q.args...); err != nil {
			t.Fatalf("%s: %v", q.q, err)
		}
	}
	return s
}

func (s *Store) value(t *testing.T, q string, args ...any) string {
	t.Helper()
	var v string
	if err := s.db.QueryRow(q, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return v
}

func (s *Store) any(t *testing.T, q string, args ...any) bool {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM (`+q+`)`, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n > 0
}

// The upgrade 0.2.126-node-ids: ir_web made this node, each identity of it written whole, another
// Iridium's and the words as they are; a copy made before; run again, nothing changes.
func TestNodeIDs(t *testing.T) {
	s := nodeFixture(t)
	self := s.Node()
	if !gateID(self) {
		t.Fatalf("node %q", self)
	}
	rows := func() map[string]string {
		out := map[string]string{}
		for _, tb := range []string{"apps", "logins", "channels", "channel_members", "channel_messages", "usage", "inputs", "meta", "profiles", "avatars"} {
			out[tb] = s.value(t, `SELECT COUNT(*) FROM "`+tb+`"`)
		}
		return out
	}
	if err := s.PutGitHub(GitHub{Member: fxKumo, Login: "octocat"}, "test-token"); err != nil {
		t.Fatal(err)
	}
	// A binding already unreadable under its old key: this token was sealed for a different member.
	unreadable := s.Kept(githubKey + fxKumo)
	if err := s.Keep(githubKey+fxOtae, unreadable); err != nil {
		t.Fatal(err)
	}
	before := rows()
	rep, err := s.NodeIDs()
	if err != nil {
		t.Fatal(err)
	}
	if rep.Node != self || rep.Backup == "" || len(rep.Changed) == 0 {
		t.Fatalf("report: %+v", rep)
	}
	if _, err := os.Stat(rep.Backup); err != nil {
		t.Fatalf("no copy before it: %v", err)
	}
	for tb, n := range rows() {
		if before[tb] != n {
			t.Errorf("%s: %s rows, %s before", tb, n, before[tb])
		}
	}
	agent, agent2, kumo, bot := self+"/"+fxAgent, self+"/"+fxAgent2, self+"/"+fxKumo, self+"/"+fxBot
	for _, c := range []struct{ q, want string }{
		{`SELECT COUNT(*) FROM apps WHERE id = 'ir_web'`, "0"},
		{`SELECT name FROM apps WHERE id = '` + self + `'`, "ir_web"},
		{`SELECT app FROM logins WHERE id = '` + fxKumo + `'`, self},
		{`SELECT creator FROM channels WHERE id = 'c1'`, kumo},
		{`SELECT author FROM channel_messages WHERE seq = 1`, kumo},
		{`SELECT text FROM channel_messages WHERE seq = 1`, `<at id="` + agent + `"/> look, <at id="agent:<会话>"/> as written`},
		{`SELECT author || ' ' || origin FROM channel_messages WHERE seq = 2`, bot + "/u1 " + bot + "/u1"},
		{`SELECT author FROM channel_messages WHERE seq = 3`, agent},
		{`SELECT author || ' ' || origin FROM channel_messages WHERE seq = 4`, fxPeer + "/p1 " + fxPeer},
		{`SELECT author FROM channel_messages WHERE seq = 5`, self + "/" + fxGone},
		{`SELECT author || ' ' || origin FROM channel_messages WHERE seq = 6`, fxOldApp + "/hizev6sebkwmhnvi " + fxOldApp},
		{`SELECT triggers FROM channel_members WHERE member = '` + agent + `'`, `[{"message":{"from":["` + self + `/*","` + agent2 + `","*"]}}]`},
		{`SELECT terminal || ' ' || via FROM usage WHERE terminal LIKE '%/u1'`, bot + "/u1 " + fxBot},
		{`SELECT terminal FROM usage WHERE via = ''`, kumo},
		{`SELECT terminal || ' ' || via FROM usage WHERE terminal LIKE '%/p1'`, fxPeer + "/p1 " + fxPeer},
		{`SELECT terminal FROM inputs WHERE id = 'i1'`, kumo},
		{`SELECT terminal || ' ' || login FROM inputs WHERE id = 'i2'`, bot + "/u1 "},
		{`SELECT terminal FROM openers WHERE session = 's'`, bot + "/u1"},
		{`SELECT value FROM meta WHERE key = 'usagename:` + bot + `/u1'`, "Uno"},
		{`SELECT value FROM meta WHERE key = 'usagename:` + fxPeer + `/p1'`, "P"},
		{`SELECT json_extract(value, '$.app') FROM meta WHERE key = 'origin:s'`, self},
		// A computer's owner and whom it is shared with: logins of this node by their bare IDs, as
		// the gate keeps them.
		{`SELECT owner FROM apps WHERE id = '` + fxDesk + `'`, fxKumo},
		{`SELECT value FROM meta WHERE key = 'computerUsers:` + fxDesk + `'`, `["` + fxOtae + `"]`},
		{`SELECT COUNT(*) FROM profiles WHERE key IN ('u:` + agent + `', 'u:` + kumo + `')`, "2"},
		{`SELECT COUNT(*) FROM avatars WHERE key IN ('login:` + bot + `/u1', 'login:` + fxPeer + `/p1')`, "2"},
	} {
		if got := s.value(t, c.q); got != c.want {
			t.Errorf("%s: %q, want %q", c.q, got, c.want)
		}
	}
	members := map[string]bool{}
	rs, err := s.db.Query(`SELECT member FROM channel_members WHERE channel = 'c1'`)
	if err != nil {
		t.Fatal(err)
	}
	for rs.Next() {
		var m string
		rs.Scan(&m)
		members[m] = true
	}
	rs.Close()
	for _, m := range []string{agent, self + "/*", bot + "/*", kumo, fxPeer + "/p1", "*", "agent:*"} {
		if !members[m] {
			t.Errorf("member %s not there: %v", m, members)
		}
	}
	// The words that name one: found by it in search.
	if !s.any(t, `SELECT rowid FROM channel_fts WHERE rowid = (SELECT rowid FROM channel_messages WHERE seq = 1)`) {
		t.Error("the message rewritten not indexed")
	}
	wantGitHub(t, s, kumo, "octocat", "test-token")
	otae := self + "/" + fxOtae
	if s.Kept(githubKey+otae) != unreadable {
		t.Fatal("the unreadable binding did not move intact")
	}
	if _, _, _, err := s.GitHubToken(otae); err == nil {
		t.Fatal("expected the unreadable binding to still report an error")
	}
	binding := s.Kept(githubKey + kumo)
	again, err := s.NodeIDs()
	if err != nil || again.Backup != "" || len(again.Changed) != 0 {
		t.Fatalf("run again: %+v %v", again, err)
	}
	if s.Kept(githubKey+kumo) != binding {
		t.Fatal("running the upgrade again changed the binding")
	}
}

func gateID(s string) bool {
	if len(s) != 16 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '2' && r <= '7') {
			return false
		}
	}
	return true
}

// RenameApp names an app anew everywhere: its members, authors, usage, the keys of its logins'
// usage names, faces and cards, and the <at id> of what was said ("<old>/…"), the words else
// as they are.
func TestRenameApp(t *testing.T) {
	s := nodeFixture(t)
	if _, err := s.NodeIDs(); err != nil {
		t.Fatal(err)
	}
	const next = "nextnextnextnext"
	if _, err := s.db.Exec(`INSERT INTO channel_messages (channel, seq, author, kind, text, at) VALUES ('c1', 7, ?, 'said', ?, 1)`,
		s.Node()+"/"+fxKumo, `<at id="`+fxPeer+`/p1"/> and <at id="`+fxPeer+`"/>, not <at id="`+fxPeer+`x/p1"/>; `+fxPeer+`/p1 as said`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO meta (key, value) VALUES (?, 'ref'), (?, '{"id":"p1"}')`, "usageface:"+fxPeer+"/p1", "linkfor:"+fxPeer+"/p1"); err != nil {
		t.Fatal(err)
	}
	// What wakes an agent here (on's from), and a face of that node's kept here.
	if _, err := s.db.Exec(`INSERT INTO channel_members (channel, member, triggers, joined_at) VALUES ('c1', ?, ?, 1)`,
		s.Node()+"/agent:sess-0003cc", `[{"message":{"from":["`+fxPeer+`/p1"]}}]`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO avatars (key, image, version, at) VALUES (?, x'00', 'v', 1)`, "nodeface:"+fxPeer+":/v1/internal/channels/c9/avatar"); err != nil {
		t.Fatal(err)
	}
	// The external GitHub login may have the same name as the app.
	if err := s.PutGitHub(GitHub{Member: fxPeer + "/p1", Login: fxPeer}, "peer-token"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.RenameApp(fxPeer, next)
	if err != nil {
		t.Fatal(err)
	}
	wantGitHub(t, s, next+"/p1", fxPeer, "peer-token")
	if rows["channel_messages.text"] != 1 {
		t.Errorf("rows: %v", rows)
	}
	for _, c := range []struct{ q, want string }{
		{`SELECT COUNT(*) FROM apps WHERE id = '` + fxPeer + `'`, "0"},
		{`SELECT COUNT(*) FROM logins WHERE app = '` + next + `' AND id = 'p1'`, "1"},
		{`SELECT COUNT(*) FROM channel_members WHERE member = '` + next + `/p1'`, "1"},
		{`SELECT author || ' ' || origin FROM channel_messages WHERE seq = 4`, next + "/p1 " + next},
		{`SELECT text FROM channel_messages WHERE seq = 7`, `<at id="` + next + `/p1"/> and <at id="` + next + `"/>, not <at id="` + fxPeer + `x/p1"/>; ` + fxPeer + `/p1 as said`},
		{`SELECT terminal || ' ' || via FROM usage WHERE terminal LIKE '%/p1'`, next + "/p1 " + next},
		{`SELECT value FROM meta WHERE key = 'usagename:` + next + `/p1'`, "P"},
		{`SELECT value FROM meta WHERE key = 'usageface:` + next + `/p1'`, "ref"},
		{`SELECT COUNT(*) FROM meta WHERE key = 'linkfor:` + next + `/p1'`, "1"},
		{`SELECT COUNT(*) FROM avatars WHERE key = 'login:` + next + `/p1'`, "1"},
		{`SELECT COUNT(*) FROM meta WHERE key LIKE '%` + fxPeer + `%'`, "0"},
		{`SELECT triggers FROM channel_members WHERE member = '` + s.Node() + `/agent:sess-0003cc'`, `[{"message":{"from":["` + next + `/p1"]}}]`},
		{`SELECT COUNT(*) FROM avatars WHERE key = 'nodeface:` + next + `:/v1/internal/channels/c9/avatar'`, "1"},
	} {
		if got := s.value(t, c.q); got != c.want {
			t.Errorf("%s: %q, want %q", c.q, got, c.want)
		}
	}
	if !s.any(t, `SELECT rowid FROM channel_fts WHERE rowid = (SELECT rowid FROM channel_messages WHERE seq = 7)`) {
		t.Error("the message renamed not indexed")
	}
	// Run again, once a request let in as old wrote a login of it meanwhile: next's rows stay as
	// they are (approved), old's go.
	if _, err := s.db.Exec(`UPDATE logins SET approved_at = 5 WHERE app = ? AND id = 'p1'`, next); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO logins (app, id, name, created_at) VALUES (?, 'p1', 'p1', 9)`, fxPeer); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameApp(fxPeer, next); err != nil {
		t.Fatal(err)
	}
	if got := s.value(t, `SELECT group_concat(app || ' ' || IFNULL(approved_at, 0)) FROM logins WHERE id = 'p1'`); got != next+" 5" {
		t.Errorf("logins p1 after a second rename: %q", got)
	}
}

// The upgrade 0.2.127-rename-leftovers: an app renamed to its node ID left under its old ID in
// what wakes (on's from), a face kept and a login written as it was renamed; its new ID is the
// linked Iridium that has the login named after it. An author of an app removed before stays.
func TestRenameLeftovers(t *testing.T) {
	s := nodeFixture(t)
	if _, err := s.NodeIDs(); err != nil {
		t.Fatal(err)
	}
	const old, gone = "oldoldoldoldoldo", "gonegonegonegone"
	for _, q := range []struct {
		q    string
		args []any
	}{
		{`UPDATE logins SET approved_at = 5 WHERE app = ? AND id = 'p1'`, []any{fxPeer}},
		{`INSERT INTO logins (app, id, name, created_at) VALUES (?, 'p1', 'p1', 9)`, []any{old}},
		{`INSERT INTO channel_members (channel, member, triggers, joined_at) VALUES ('c1', ?, ?, 1)`, []any{s.Node() + "/agent:sess-0003cc", `[{"message":{"from":["` + old + `/p1"]}}]`}},
		{`INSERT INTO avatars (key, image, version, at) VALUES (?, x'00', 'v', 1)`, []any{"nodeface:" + old + ":/v1/internal/channels/c9/avatar"}},
		{`INSERT INTO channel_messages (channel, seq, author, kind, text, at) VALUES ('c1', 8, ?, 'said', 'before', 1)`, []any{gone + "/p1"}},
	} {
		if _, err := s.db.Exec(q.q, q.args...); err != nil {
			t.Fatalf("%s: %v", q.q, err)
		}
	}
	got, err := s.RenameLeftovers()
	if err != nil || len(got) != 1 || got[old] != fxPeer {
		t.Fatalf("renames: %v, %v", got, err)
	}
	for _, c := range []struct{ q, want string }{
		{`SELECT triggers FROM channel_members WHERE member = '` + s.Node() + `/agent:sess-0003cc'`, `[{"message":{"from":["` + fxPeer + `/p1"]}}]`},
		{`SELECT group_concat(app || ' ' || IFNULL(approved_at, 0)) FROM logins WHERE id = 'p1'`, fxPeer + " 5"},
		{`SELECT COUNT(*) FROM avatars WHERE key = 'nodeface:` + fxPeer + `:/v1/internal/channels/c9/avatar'`, "1"},
		{`SELECT author FROM channel_messages WHERE seq = 8`, gone + "/p1"},
	} {
		if v := s.value(t, c.q); v != c.want {
			t.Errorf("%s: %q, want %q", c.q, v, c.want)
		}
	}
	if again, err := s.RenameLeftovers(); err != nil || len(again) != 0 {
		t.Fatalf("run again: %v, %v", again, err)
	}
}

// A warm list must reflect identity changes and removal of a designated Master.
func TestAccessIdentityChanges(t *testing.T) {
	s, _ := open(t)
	const machine = "link:desk"
	must(t, s.ChangeAccess(machine, "old/person", "", &Access{Bash: true}))
	must(t, s.Keep("master", s.Node()+"/owner"))
	if !grantsOf(t, s, machine).Users["old/person"].Bash || grantsOf(t, s, Host).Master == "" {
		t.Fatal("missing initial rights")
	}
	_, err := s.RenameApp("old", "new")
	must(t, err)
	if m := grantsOf(t, s, machine); m.Users["old/person"].Bash || !m.Users["new/person"].Bash {
		t.Error("rename left stale grants")
	}
	if m := grantsOf(t, s, Host); m.Master != s.Node()+"/owner" {
		t.Error("unrelated rename changed Master")
	}
	must(t, s.ForgetKept("master"))
	if grantsOf(t, s, Host).Master != "" {
		t.Error("removed Master still has access")
	}
	_, err = s.db.Exec(`INSERT INTO apps(id,name,type,created_at,owner) VALUES('bot','bot','bot',1,'owner')`)
	must(t, err)
	if grantsOf(t, s, "bot").Master != "" {
		t.Error("a Bot owner became a machine Master")
	}
}
