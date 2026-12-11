package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/ident"
)

func open(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "iridium.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func reopen(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSchemaAndWAL(t *testing.T) {
	s, path := open(t)
	if v, err := s.Version(); err != nil || v != len(schema) {
		t.Fatalf("version %d %v", v, err)
	}
	var mode string
	if err := s.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal mode %q %v", mode, err)
	}
	s.Close()
	// Opening again runs nothing twice.
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s2.Close()
	// A database from a newer binary is refused.
	db, _ := sql.Open("sqlite", path)
	db.Exec(`PRAGMA user_version = 99`)
	db.Close()
	if _, err := Open(path); err == nil {
		t.Fatal("opened a newer schema")
	}
}

// Before an upgrade the database is copied to <db>.v<N>.bak, whole and private; a new database,
// or one up to date, is not; a copy there already is kept, an upgrade that fails leaves one.
func TestBackupBeforeUpgrade(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "iridium.db")
	full := schema
	t.Cleanup(func() { schema = full })
	old := len(full) - 2
	schema = full[:old]
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetName("s1", "kept"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if left, _ := filepath.Glob(filepath.Join(dir, "*.bak*")); len(left) != 0 {
		t.Fatalf("a new database copied: %v", left)
	}

	schema = full
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.SetName("s1", "after")
	s.Close()
	bak := fmt.Sprintf("%s.v%d.bak", path, old)
	fi, err := os.Stat(bak)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("copy: %v %v", fi, err)
	}
	db, _ := sql.Open("sqlite", bak)
	var v int
	var name string
	db.QueryRow(`PRAGMA user_version`).Scan(&v)
	db.QueryRow(`SELECT name FROM names WHERE session = 's1'`).Scan(&name)
	db.Close()
	if v != old || name != "kept" {
		t.Fatalf("copy at version %d with %q", v, name)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.bak.*")); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	// Up to date: nothing more.
	s, _ = Open(path)
	s.Close()
	if all, _ := filepath.Glob(filepath.Join(dir, "*.bak")); len(all) != 1 {
		t.Fatalf("copies %v", all)
	}

	// An upgrade that fails: the copy made, the database left at its version, opened again the
	// copy kept as it is.
	schema = append(full[:len(full):len(full)], `CREATE TABLE broken (`)
	if _, err := Open(path); err == nil {
		t.Fatal("a broken migration opened")
	}
	bak = fmt.Sprintf("%s.v%d.bak", path, len(full))
	before, err := os.Stat(bak)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("a broken migration opened")
	}
	if after, err := os.Stat(bak); err != nil || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("copy replaced: %v", err)
	}
	schema = full
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v, _ := s.Version(); v != len(full) {
		t.Fatalf("version %d", v)
	}
}

func TestOverlays(t *testing.T) {
	s, _ := open(t)
	ws, err := s.AddWorkspace("kumo", "/home/x/kumo")
	if err != nil {
		t.Fatal(err)
	}
	must(t, s.SetName("a", "first"))
	must(t, s.SetPinned("a", true))
	must(t, s.SetPinned("a", true))
	must(t, s.SetColor("a", "blue"))
	must(t, s.SetColor("a", "red"))
	must(t, s.Assign("b", ws, true))
	must(t, s.Assign("b", 0, false)) // discovery does not move what was dragged
	must(t, s.Assign("c", ws, false))
	o, err := s.Overlays()
	if err != nil {
		t.Fatal(err)
	}
	if o["a"] != (Overlay{Name: "first", Pinned: true, Color: "red"}) || o["b"] != (Overlay{Workspace: ws, Manual: true}) || o["c"].Workspace != ws {
		t.Fatalf("overlays: %+v", o)
	}
	must(t, s.SetName("a", ""))
	must(t, s.SetPinned("a", false))
	must(t, s.SetColor("a", ""))
	if o, _ := s.Overlays(); o["a"] != (Overlay{}) {
		t.Fatalf("a: %+v", o["a"])
	}
	reap := 10 * time.Minute
	must(t, s.SetSettings("a", Settings{IdleReap: &reap, Model: "haiku"}))
	if st, err := s.Settings("a"); err != nil || *st.IdleReap != reap || st.Model != "haiku" || st.Mode != "" {
		t.Fatalf("settings: %+v %v", st, err)
	}
	if st, err := s.Settings("none"); err != nil || st.IdleReap != nil {
		t.Fatalf("no settings: %+v %v", st, err)
	}
	// Ultracode: never set, then off (which is not never set).
	if st, _ := s.Settings("a"); st.Ultracode != nil {
		t.Fatalf("ultracode never set: %v", *st.Ultracode)
	}
	must(t, s.UpdateSettings("a", func(st *Settings) { off := false; st.Ultracode = &off }))
	if st, _ := s.Settings("a"); st.Ultracode == nil || *st.Ultracode || st.Model != "haiku" {
		t.Fatalf("ultracode off: %+v", st)
	}
}

func TestInputsUsageOutbox(t *testing.T) {
	s, _ := open(t)
	must(t, s.AddInput(Input{ID: "u1", Session: "a", Terminal: "abcdefghijklmnop", Tag: "mac", Text: "hi", State: "sent"}))
	must(t, s.AddInput(Input{ID: "u2", Session: "a", Terminal: "local", Text: "later", State: "queued", Channel: "c1", Seq: 7}))
	if id, _, tag, ok := s.Source("u1"); !ok || id != "abcdefghijklmnop" || tag != "mac" {
		t.Fatalf("source %q %q %v", id, tag, ok)
	}
	if id, _, tag, ok := s.Source("u2"); !ok || id != "local" || tag != "local" {
		t.Fatalf("source without a tag %q %q %v", id, tag, ok)
	}
	if _, _, _, ok := s.Source("nope"); ok {
		t.Fatal("source of an input never written")
	}
	q, _ := s.Queued("a")
	// What it carries comes back with it (a page draws message 7 of c1 as waiting).
	if len(q) != 1 || q[0].ID != "u2" || q[0].Channel != "c1" || q[0].Seq != 7 {
		t.Fatalf("queued: %+v", q)
	}
	must(t, s.SetInputState("u2", "sent"))
	if q, _ := s.Queued("a"); len(q) != 0 {
		t.Fatalf("queued after sending: %+v", q)
	}

	cost := 0.25
	must(t, s.AddUsage(Usage{Terminal: "网页", Session: "a", Agent: "claude", Model: "claude-haiku-5-5", Input: 1, Output: 2, CostUSD: &cost}))
	must(t, s.AddUsage(Usage{Terminal: "网页", Session: "a", Agent: "pi", Model: "x"}))
	u, _ := s.UsageSince(0)
	if len(u) != 2 || *u[0].CostUSD != 0.25 || u[1].CostUSD != nil {
		t.Fatalf("usage: %+v", u)
	}
	must(t, s.AddUsage(Usage{Terminal: "网页", Session: "a", Agent: "claude", Model: "m", Input: 3, CacheRead: 90, CacheWrite: 6}))
	if in, cr, cw, err := s.SessionInput("a"); err != nil || in != 4 || cr != 90 || cw != 6 {
		t.Fatalf("session input: %d %d %d %v", in, cr, cw, err)
	}
	if in, cr, cw, _ := s.SessionInput("none"); in+cr+cw != 0 {
		t.Fatalf("no rows: %d %d %d", in, cr, cw)
	}
	// The last turn's model: of its rows (one time), the one with the most input, not a side model's.
	must(t, s.AddUsage(Usage{At: 50, Session: "b", Agent: "claude", Model: "claude-opus-5-5", CacheRead: 9000}))
	must(t, s.AddUsage(Usage{At: 90, Session: "b", Agent: "claude", Model: "claude-haiku-5-5", Input: 300}))
	must(t, s.AddUsage(Usage{At: 90, Session: "b", Agent: "claude", Model: "claude-fable-5-2", Input: 20, CacheRead: 8000}))
	if m := s.LastModel("b"); m != "claude-fable-5-2" {
		t.Fatalf("last model: %q", m)
	}
	if m := s.LastModel("none"); m != "" {
		t.Fatalf("no rows, a model: %q", m)
	}

	a, _ := s.Post("bot", "qq:1", "reply", `{}`)
	b, _ := s.Post("bot", "qq:1", "status", `{}`)
	s.Post("other", "x", "reply", `{}`)
	if o, _ := s.OutboxAfter("bot", a); len(o) != 1 || o[0].Seq != b {
		t.Fatalf("outbox: %+v", o)
	}
	must(t, s.PruneOutbox(-time.Second))
	if o, _ := s.OutboxAfter("bot", 0); len(o) != 0 {
		t.Fatalf("pruned: %+v", o)
	}
}

// Writers on several connections do not fail with SQLITE_BUSY: BEGIN IMMEDIATE and the busy timeout.
func TestConcurrentWrites(t *testing.T) {
	s, _ := open(t)
	var wg sync.WaitGroup
	errs := make(chan error, 100)
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 5 {
				errs <- s.Tx(func(tx *sql.Tx) error {
					var n int
					tx.QueryRow(`SELECT COUNT(*) FROM names`).Scan(&n)
					_, err := tx.Exec(`INSERT INTO names (session, name) VALUES (?, ?)`, string(rune('a'+i))+string(rune('a'+j)), "x")
					return err
				})
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// The members' nicks become the sessions' (migration 37): each agent keeps the first it had,
// with hex digits of its id after it where another has it, never a number; the channel's own agent speaks directly, the
// others with ir.
func TestNicksOfSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iridium.db")
	full := schema
	t.Cleanup(func() { schema = full })
	schema = full[:36]
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range [][3]string{{"a", "*", ""}, {"a", "agent:a", "claude"}, {"a", "agent:b", "helper"}, {"x", "agent:x", "Claude"}, {"x", "agent:y", "pi"}} {
		if _, err := s.db.Exec(`INSERT INTO channel_members (channel, member, nick, recv, joined_at) VALUES (?, ?, ?, 'all', ?)`, r[0], r[1], r[2], i+1); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	schema = full
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	nicks, err := s.OldNicks()
	if err != nil || len(nicks) != 4 || nicks["a"] != "claude" || nicks["b"] != "helper" || nicks["x"] != "Claude-e3b0" || nicks["y"] != "pi" {
		t.Fatalf("nicks: %v %v", nicks, err)
	}
	ms, err := s.ChannelMembers("a")
	if err != nil || len(ms) != 3 {
		t.Fatalf("members: %+v %v", ms, err)
	}
	// 0.2.113: the nicks are the agents' names, their table gone; two may have one name.
	if n, err := s.NicksToNames(); err != nil || n != 4 {
		t.Fatalf("names: %d %v", n, err)
	}
	if err := s.SetAgentCalled("z", "HELPER"); err != nil {
		t.Fatal(err)
	}
	names, err := s.AgentNames()
	if err != nil || len(names) != 5 || names["b"] != "helper" || names["z"] != "HELPER" {
		t.Fatalf("names: %v %v", names, err)
	}
	if old, err := s.OldNicks(); err != nil || len(old) != 0 {
		t.Fatalf("the nicks after: %v %v", old, err)
	}
	if n, err := s.NicksToNames(); err != nil || n != 0 {
		t.Fatalf("again: %d %v", n, err)
	}
}

// A cleared session's successor has what was its own: its card, what it remembered;
// and knows which session it went on from (profiles.go).
func TestMoveAgentProfile(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetProfile(ChannelProfileKey("a"), Profile{Persona: "tests", Avatar: "🧪"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMemory(Memory{Owner: ChannelProfileKey("a"), Text: "short answers", Session: "a"}); err != nil {
		t.Fatal(err)
	}
	// Its place in a channel; nothing keyed by its id as a channel (a session is no channel).
	for _, m := range []ChannelMember{{Channel: "room", Member: ident.AgentOf(s.Node(), "a")}, {Channel: "a", Member: "*"}} {
		if err := s.PutChannelMember(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddScript(Script{Channel: "a", Name: "x", Run: "true"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveAgent("a", "b"); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveAgent("b", "c"); err != nil {
		t.Fatal(err)
	}
	if ms, _ := s.ChannelMembers("room"); len(ms) != 1 || ms[0].Member != ident.AgentOf(s.Node(), "c") {
		t.Errorf("its place in the channel: %+v", ms)
	}
	if ms, _ := s.ChannelMembers("c"); len(ms) != 0 {
		t.Errorf("members moved as a channel: %+v", ms)
	}
	if _, ok, _ := s.Script("c", "x"); ok {
		t.Error("a script moved as a channel's")
	}
	if p := s.Profile(ChannelProfileKey("c")); p.Persona != "tests" || p.Avatar != "🧪" || s.Profile(ChannelProfileKey("a")) != (Profile{}) {
		t.Errorf("the card: %+v", p)
	}
	if ms, _ := s.Memories(ChannelProfileKey("c"), 0); len(ms) != 1 || ms[0].Text != "short answers" {
		t.Errorf("the memory: %+v", ms)
	}
	if b := s.Before("c", 3); len(b) != 2 || b[0].Session != "b" || b[1].Session != "a" {
		t.Errorf("before: %+v", b)
	}
	if a, b, c, x := s.Now("a"), s.Now("b"), s.Now("c"), s.Now("x"); a != "c" || b != "c" || c != "c" || x != "x" {
		t.Errorf("now: a %s, b %s, c %s, x %s", a, b, c, x)
	}
	// Kept as a role: a copy of what it remembered goes onto the card, and a copy of the card's
	// into a session started from it; each its own from then on.
	if err := s.PutRole(Role{ID: "r1", Name: "fish", Agent: "dsh", Model: "flash", Effort: "high", Preset: "ptc", Attach: "omd.ultra.workflow"}); err != nil {
		t.Fatal(err)
	}
	if rs, _ := s.Roles(); len(rs) != 1 || rs[0].Model != "flash" || rs[0].Effort != "high" || rs[0].Preset != "ptc" || rs[0].Attach != "omd.ultra.workflow" {
		t.Errorf("the role as kept: %+v", rs)
	}
	if err := s.PutRole(Role{ID: "r2", Name: "Fish", Agent: "dsh"}); err != ErrRoleName {
		t.Errorf("two roles of one name: %v", err)
	}
	// A session started as it: its last use noted, each login's own.
	if u, err := s.RoleUses("p:a/x"); err != nil || len(u) != 0 {
		t.Errorf("never used: %v %v", u, err)
	}
	if err := s.RoleUsed("p:a/x", "r1"); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.RoleUses("p:a/x"); u["r1"] == 0 {
		t.Errorf("used: %v", u)
	}
	if u, _ := s.RoleUses("p:a/y"); len(u) != 0 {
		t.Errorf("another's: %v", u)
	}
	if _, err := s.AddMemory(Memory{Owner: RoleProfileKey("r1"), Text: "old"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMemories(RoleProfileKey("r1"), ChannelProfileKey("c")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMemories(ChannelProfileKey("d"), RoleProfileKey("r1")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMemory(Memory{Owner: ChannelProfileKey("d"), Text: "d's own"}); err != nil {
		t.Fatal(err)
	}
	if ms, _ := s.Memories(RoleProfileKey("r1"), 0); len(ms) != 1 || ms[0].Text != "short answers" || ms[0].Session != "a" {
		t.Errorf("the role's memory: %+v", ms)
	}
	if ms, _ := s.Memories(ChannelProfileKey("d"), 0); len(ms) != 2 || ms[1].Text != "short answers" {
		t.Errorf("d's memory: %+v", ms)
	}
	if ms, _ := s.Memories(ChannelProfileKey("c"), 0); len(ms) != 1 {
		t.Errorf("c's memory: %+v", ms)
	}
	// Named: the first unread one stays; one that names the reader takes the place of "everyone".
	_ = s.AddChannelAt("ch", "web/u", 5, true)
	_ = s.AddChannelAt("ch", "web/u", 7, false)
	if ats, _ := s.ChannelAts("web/u"); len(ats) != 1 || ats[0].Seq != 5 || ats[0].Everyone {
		t.Errorf("named: %+v", ats)
	}
	if had, _ := s.ClearChannelAts("ch", "web/u", 4); had {
		t.Errorf("cleared before it was read")
	}
	if had, _ := s.ClearChannelAts("ch", "web/u", 5); !had {
		t.Errorf("not cleared once read")
	}
}

// An agent's receive set becomes its subscriptions (migration 47): one message subscription of
// those it named, none of none; a person's row as it was.
func TestReceiveSetsBecomeSubscriptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iridium.db")
	full := schema
	t.Cleanup(func() { schema = full })
	schema = full[:46]
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range [][3]string{{"a", "*", "all"}, {"a", "agent:a", `["*"]`}, {"a", "agent:b", `[]`}, {"a", "agent:c", `["agent:a","ir_web/k"]`}, {"a", "agent:d", ""}} {
		if _, err := s.db.Exec(`INSERT INTO channel_members (channel, member, recv, joined_at) VALUES (?, ?, ?, ?)`, r[0], r[1], r[2], i+1); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	schema = full
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ms, err := s.ChannelMembers("a")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, m := range ms {
		got[m.Member] = m.Triggers
	}
	want := map[string]string{"*": "all", "agent:a": `[{"message":{"from":["*"]}}]`, "agent:b": "[]", "agent:c": `[{"message":{"from":["agent:a","ir_web/k"]}}]`, "agent:d": "[]"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s, want %s", k, got[k], v)
		}
	}
}

// Migration 71: a session started as a role keeps a copy of the role's memory as its own; no
// session is a role's after it.
func TestRolesNoLink(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	db := openAt(t, path, 70)
	for _, q := range []string{
		`INSERT INTO roles (id, name, agent, created_at) VALUES ('r1', 'fish', 'dsh', 1)`,
		`INSERT INTO session_roles (session, role) VALUES ('a', 'r1'), ('b', 'r1')`,
		`INSERT INTO memories (owner, text, session, at) VALUES ('r:r1', 'one', 'a', 1), ('r:r1', 'two', 'b', 2), ('c:z', 'z''s', 'z', 3)`,
		`INSERT INTO agent_nicks (session, nick) VALUES ('b', 'Bee')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// a goes by its role's name; b by its nick (the server's step, after).
	if names, _ := s.AgentNames(); names["a"] != "fish" || names["b"] != "" {
		t.Errorf("names: %v", names)
	}
	for _, id := range []string{"a", "b"} {
		if ms, _ := s.Memories(ChannelProfileKey(id), 0); len(ms) != 2 || ms[0].Text != "two" || ms[1].Text != "one" {
			t.Errorf("%s's memory: %+v", id, ms)
		}
	}
	if ms, _ := s.Memories(RoleProfileKey("r1"), 0); len(ms) != 2 {
		t.Errorf("the role's memory: %+v", ms)
	}
	if rs, _ := s.Roles(); len(rs) != 1 || rs[0].Name != "fish" {
		t.Errorf("roles: %+v", rs)
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'session_roles'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("session_roles: %d %v", n, err)
	}
}

// 0.2.113 dropped which role each session was before names were made of it: RoleNamesBack takes
// it from the copy kept before migration 71, else from the role's memory each session holds.
func TestRoleNamesBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	db := openAt(t, path, 70)
	for _, q := range []string{
		`INSERT INTO roles (id, name, agent, created_at) VALUES ('r1', 'fish', 'dsh', 1), ('r2', 'cat', 'dsh', 1), ('r3', 'owl', 'dsh', 1)`,
		`INSERT INTO session_roles (session, role) VALUES ('a', 'r1'), ('b', 'r2'), ('c', 'r3'), ('d', 'r1')`,
		`INSERT INTO memories (owner, text, session, at) VALUES ('r:r1', 'one', 'a', 1), ('r:r2', 'two', 'b', 2), ('c:z', 'z''s', 'z', 3)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	lose := func() {
		// As 0.2.113 left them: d named by hand since, the rest by none.
		if _, err := s.db.Exec(`DELETE FROM agent_names`); err != nil {
			t.Fatal(err)
		}
		if err := s.SetAgentCalled("d", "Dee"); err != nil {
			t.Fatal(err)
		}
	}
	lose()
	if n, err := s.RoleNamesBack(); err != nil || n != 3 {
		t.Fatalf("from the copy: %d %v", n, err)
	}
	if names, _ := s.AgentNames(); names["a"] != "fish" || names["b"] != "cat" || names["c"] != "owl" || names["d"] != "Dee" || names["z"] != "" {
		t.Errorf("from the copy: %v", names)
	}
	// No copy: by memory; c's role remembered nothing, and is not known.
	baks, _ := filepath.Glob(path + ".v*.bak")
	for _, b := range baks {
		if err := os.Remove(b); err != nil {
			t.Fatal(err)
		}
	}
	lose()
	if n, err := s.RoleNamesBack(); err != nil || n != 2 {
		t.Fatalf("by memory: %d %v", n, err)
	}
	if names, _ := s.AgentNames(); names["a"] != "fish" || names["b"] != "cat" || names["c"] != "" || names["d"] != "Dee" {
		t.Errorf("by memory: %v", names)
	}
}
