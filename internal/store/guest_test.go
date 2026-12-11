package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/kumoSleeping/iridium/internal/gate"
)

// at50 makes a database at version 50 (before trusted and basic) at path, rows put by fill.
func at50(t *testing.T, path string, fill func(exec func(q string, args ...any))) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for v := 0; v < 50; v++ {
		if _, err := tx.Exec(schema[v]); err != nil {
			t.Fatalf("migration %d: %v", v+1, err)
		}
		if step := steps[v+1]; step != nil {
			if err := step(tx); err != nil {
				t.Fatalf("migration %d: %v", v+1, err)
			}
		}
	}
	fill(func(q string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	})
	if _, err := tx.Exec(`PRAGMA user_version = 50`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// Migrations 51 and 56: every login of this node is not a guest (whatever it was given); an app
// given all, or nothing, is not a guest (no bot goes silent), one given less is; every computer is
// the first login's; an invite that gave less than all goes, the rest make logins not guests; a
// passkey link is left as it was.
func TestMigrateToGuest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iridium.db")
	const all = `{"agents":["*"],"scope":["*"]}`
	at50(t, path, func(exec func(string, ...any)) {
		login := func(app, id string, at int, perms string) {
			exec(`INSERT INTO logins (app, id, name, perms, created_at, approved_at) VALUES (?, ?, ?, ?, ?, ?)`, app, id, id, perms, at, at)
		}
		login("ir_web", "first", 1, "")
		login("ir_web", "second", 2, all)
		login("ir_web", "narrow", 3, `{"agents":["codex"],"scope":["host:/w"]}`)
		app := func(id, typ, perms string) {
			exec(`INSERT INTO apps (id, name, type, perms, created_at) VALUES (?, ?, ?, ?, 1)`, id, id, typ, perms)
		}
		app("old", "", "")                                                 // paired before 0.2
		app("koishi", "bot", all)                                          // given all
		app("spaced", "bot", `{"agents":["codex","*"],"scope":["*","x"]}`) // all among others
		app("broken", "bot", "{not json")                                  // read as all before
		app("narrowagents", "bot", `{"agents":["codex"],"scope":["*"]}`)
		app("narrowscope", "bot", `{"agents":["*"],"scope":["host:/w"]}`)
		app("box", "computer", "")
		app("legacy", "", `{"agents":["*"],"scope":["legacy:/home"]}`)
		exec(`INSERT INTO machines (terminal, info, at) VALUES ('legacy', '{}', 1)`)
		login("koishi", "qq-user", 4, `{"agents":["codex"],"scope":["*"]}`) // an app's login given less
		invite := func(id, perms, login string) {
			exec(`INSERT INTO invites (id, hash, name, setup, perms, login, created_at, expires_at) VALUES (?, ?, '', 0, ?, ?, 1, 9e18)`, id, "h"+id, perms, login)
		}
		invite("plain", "", "")
		invite("allgiven", fmt.Sprintf(`{"_perms":%s}`, all), "")
		invite("narrowgiven", `{"_perms":{"agents":["codex"],"scope":["*"]}}`, "")
		invite("claude", `{"claudeOwner":{"by":"local","at":1}}`, "")
		invite("passkey", "", "first")
	})
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// As a daemon starts (server.BeforeLoad): ir_web made the node's.
	if _, err := s.NodeIDs(); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Version(); v != len(schema) {
		t.Fatalf("version %d", v)
	}
	for _, id := range []string{"first", "second", "narrow"} {
		if g, err := s.LoginGuest(id); err != nil || g {
			t.Errorf("login %s, a guest: %v %v", id, g, err)
		}
	}
	// 61: an app is no guest, whatever it was given before: the column is gone.
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info('apps') WHERE name IN ('guest', 'trusted')`).Scan(&n); err != nil || n != 0 {
		t.Errorf("apps' columns of what it was given: %d (%v)", n, err)
	}
	if ch, err := s.LoginChannels("narrow"); err != nil || len(ch) != 0 {
		t.Errorf("channels of one: %v %v", ch, err)
	}
	st, err := s.Gate().Load()
	if err != nil {
		t.Fatal(err)
	}
	owners := map[string]string{}
	for _, e := range st.Endpoints {
		if e.Kind == gate.KindChannel {
			owners[e.ID] = e.Owner
		}
	}
	if owners["box"] != "first" || owners["legacy"] != "first" || owners["koishi"] != "" || owners["old"] != "" {
		t.Errorf("owners: %v", owners)
	}
	web, err := s.Web().Load()
	if err != nil {
		t.Fatal(err)
	}
	invites := map[string]string{}
	for _, i := range web.Invites {
		invites[i.ID] = string(i.Perms)
	}
	for _, id := range []string{"plain", "allgiven", "claude"} {
		if invites[id] != `{"guest":false}` {
			t.Errorf("invite %s: %q", id, invites[id])
		}
	}
	if _, ok := invites["narrowgiven"]; ok {
		t.Error("an invite that gave less is still there")
	}
	if p, ok := invites["passkey"]; !ok || p != "" {
		t.Errorf("the passkey link: %q %v", p, ok)
	}

	// A new login of this node, as the gate makes one, is a guest till the server says otherwise.
	g, err := gate.New(gate.Config{Self: s.Node(), Store: s.Gate()})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	info, err := g.CreateWebLogin("newcomer")
	if err != nil {
		t.Fatal(err)
	}
	if guest, _ := s.LoginGuest(info.ID); !guest {
		t.Error("a new login, not a guest")
	}
	// An owner set is kept, and read back by a new gate.
	if _, err := g.SetOwner("koishi", info.ID); err != nil {
		t.Fatal(err)
	}
	g2, err := gate.New(gate.Config{Self: s.Node(), Store: s.Gate()})
	if err != nil {
		t.Fatal(err)
	}
	defer g2.Close()
	if e, _ := g2.Endpoint("koishi"); e.Owner != info.ID {
		t.Errorf("the owner after a new gate: %q", e.Owner)
	}
	// A login removed takes its channels.
	if err := s.SetLoginChannels(info.ID, []string{"c1", "c2", "c1"}); err != nil {
		t.Fatal(err)
	}
	if ch, _ := s.LoginChannels(info.ID); len(ch) != 2 {
		t.Errorf("channels: %v", ch)
	}
	if err := g2.Revoke(info.ID); err != nil {
		t.Fatal(err)
	}
	if ch, _ := s.LoginChannels(info.ID); len(ch) != 0 {
		t.Errorf("a removed login's channels: %v", ch)
	}
}
