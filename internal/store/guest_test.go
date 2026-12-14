package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kumoSleeping/iridium/internal/gate"
)

func grantsOf(t *testing.T, s *Store, machine string) MachineAccess {
	t.Helper()
	m, err := s.AccessList(machine)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
func atSchema(t *testing.T, path string, version int, fill func(exec func(q string, args ...any))) {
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
	for v := 0; v < version; v++ {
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
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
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
	atSchema(t, path, 50, func(exec func(string, ...any)) {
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
		if a := grantsOf(t, s, Host).Users[s.Node()+"/"+id]; !a.Admin || !a.Bash {
			t.Errorf("%s: %+v", id, a)
		}
	}
	// 61: an app is no guest, whatever it was given before: the column is gone.
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info('apps') WHERE name IN ('guest', 'trusted')`).Scan(&n); err != nil || n != 0 {
		t.Errorf("apps' columns of what it was given: %d (%v)", n, err)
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
	if _, ok := grantsOf(t, s, Host).Users[s.Node()+"/"+info.ID]; ok {
		t.Fatal("new login granted access")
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
	who := s.Node() + "/" + info.ID
	must(t, s.ChangeAccess(Host, who, "", &Access{Bash: true}))
	must(t, g2.Revoke(info.ID))
	if _, ok := grantsOf(t, s, Host).Users[who]; ok {
		t.Fatal("removed login still has access")
	}
}

func TestAccessFrom84(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iridium.db")
	atSchema(t, path, 84, func(exec func(string, ...any)) {
		exec(`INSERT INTO meta VALUES(?,?)`, NodeKey, "here")
		exec(`INSERT INTO logins(app,id,name,created_at,guest) VALUES('here','owner','owner',1,0),('here','reader','reader',2,1),('other','owner','remote',3,0)`)
		exec(`INSERT INTO login_guilds VALUES ('reader',7),('reader',8),('owner',9)`)
		exec(`INSERT INTO login_channels VALUES ('reader','room'),('reader','named')`)
		exec(`INSERT INTO channel_members(channel,member,joined_at,seen) VALUES ('room','*',1,1),('named','here/reader',1,21)`)
		exec(`INSERT INTO apps(id,name,type,created_at,owner) VALUES ('desk','desk','computer',1,'owner')`)
		exec(`INSERT INTO meta VALUES('computerUsers:desk','["reader","reader","owner","*","missing"]')`)
	})
	s, err := Open(path)
	must(t, err)
	defer s.Close()
	host := grantsOf(t, s, Host)
	if a := host.Users["here/owner"]; len(host.Users) != 2 || host.Master != "" || !a.Admin || !a.Bash || len(a.Guilds) != 0 {
		t.Fatalf("host: %+v", host)
	}
	if a := host.Users["here/reader"]; a.Admin || a.Bash || !slices.Equal(a.Guilds, []int64{7, 8}) {
		t.Fatalf("reader: %+v", a)
	}
	if _, err := os.Stat(path + ".v84.bak"); err != nil {
		t.Fatal(err)
	}
	var n, read int
	must(t, s.db.QueryRow(`SELECT count(*),max(seen) FROM channel_members WHERE member='here/reader'`).Scan(&n, &read))
	if n != 2 || read != 21 {
		t.Fatalf("explicit channels: %d, seen %d", n, read)
	}
	must(t, s.UpgradeComputerAccess())
	must(t, s.UpgradeComputerAccess())
	desk := grantsOf(t, s, "desk")
	if a := desk.Users["here/reader"]; desk.Master != "here/owner" || len(desk.Users) != 1 || !a.Bash || a.Admin || len(a.Guilds) != 0 || s.Kept("computerUsers:desk") != "" {
		t.Fatalf("desk: %+v", desk)
	}
}

// The daemon upgrades unredeemed invitations before opening the web store.
func TestPendingInviteAccess(t *testing.T) {
	s, _ := open(t)
	for id, raw := range map[string]string{"full": `{"guest":false}`, "narrow": `{"guest":true,"guilds":[7]}`, "new": `{"admin":true}`} {
		_, err := s.db.Exec(`INSERT INTO invites(id,hash,name,setup,perms,login,created_at,expires_at) VALUES(?,?,?,0,?,'',1,9e18)`, id, "h"+id, id, raw)
		must(t, err)
	}
	must(t, s.UpgradeInviteAccess())
	must(t, s.UpgradeInviteAccess())
	st, err := s.Web().Load()
	must(t, err)
	grants := map[string]Access{}
	for _, i := range st.Invites {
		var grant Access
		must(t, json.Unmarshal(i.Perms, &grant))
		grants[i.ID] = grant
	}
	if !grants["full"].Bash || grants["full"].Admin || grants["narrow"].Bash || !slices.Equal(grants["narrow"].Guilds, []int64{7}) || !grants["new"].Admin {
		t.Fatalf("pending grants: %+v", grants)
	}
}
