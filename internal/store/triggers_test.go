package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
)

// 63: Web Push's tables, the public links and the members' send are gone; 64: every agent's
// subscriptions a list of them, with the events named as now, the scripts' and the archived
// agents' too; 73 then drops the events but join, and an agent's command (TestMigrateOnTrimmed).
func TestMigrateTriggersNow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iridium.db")
	db := openAt(t, path, 61)
	for _, q := range []string{
		`INSERT INTO channel_members (channel, member, triggers, send, seen, joined_at) VALUES
			('c', '*', 'all', '', 0, 1),
			('c', 'agent:old', '["*","agent:x"]', 'ir', 0, 2),
			('c', 'agent:at', 'at', 'ir', 0, 3),
			('c', 'agent:none', '', 'ir', 0, 4),
			('c', 'agent:events', '[{"event":["recv","people","script","on","join"],"text":"hi"},{"command":"go"}]', 'direct', 0, 5),
			('c', 'agent:now', '[{"event":["wake"]}]', 'ir', 0, 6)`,
		`INSERT INTO channel_scripts (channel, name, run, triggers, enabled, made, changed, created_at, changed_at) VALUES
			('c', 'greet', 'echo hi', '[{"event":["people"]},{"cron":"0 9 * * *"}]', 1, '{}', '{}', 1, 1)`,
		`INSERT INTO meta (key, value) VALUES ('archived:c/agent:gone', '{"at":1,"nick":"gone","on":[{"event":["recv"]}]}'),
			('archived:c/agent:back', '')`,
		`INSERT INTO public_links (session, hash, created_at) VALUES ('s', 'h', 1)`,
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
	ms, err := s.ChannelMembers("c")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, m := range ms {
		got[m.Member] = m.Triggers
	}
	for member, want := range map[string]string{
		"*":            "all",
		"agent:old":    `[{"message":{"from":["*","agent:x"]}}]`,
		"agent:at":     "[]",
		"agent:none":   "[]",
		"agent:events": `[{"event":["join"],"text":"hi"}]`,
		"agent:now":    `[]`,
	} {
		if got[member] != want {
			t.Errorf("%s: %s, not %s", member, got[member], want)
		}
	}
	if x, _, err := s.Script("c", "greet"); err != nil || x.Triggers != `[{"event":["join"]},{"cron":"0 9 * * *"}]` {
		t.Errorf("script: %+v %v", x, err)
	}
	var a struct {
		Nick string
		On   json.RawMessage
	}
	if json.Unmarshal([]byte(s.Kept("archived:c/agent:gone")), &a) != nil || a.Nick != "gone" || string(a.On) != `[]` {
		t.Errorf("archived: %s", s.Kept("archived:c/agent:gone"))
	}
	var n int
	if s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('push_subscriptions', 'push_rules', 'public_links')`).Scan(&n); n != 0 {
		t.Errorf("%d dead tables left", n)
	}
	if s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('channel_members') WHERE name = 'send'`).Scan(&n); n != 0 {
		t.Error("send left")
	}
}

// 73: what an on may have is fewer (kumo, 2026-12-07): the events but join go, and an agent's
// command; a script keeps its command. Each channel that lost some has one line saying what;
// one that lost nothing, none.
func TestMigrateOnTrimmed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iridium.db")
	db := openAt(t, path, 72)
	for _, q := range []string{
		`INSERT INTO agent_names (session, name) VALUES ('nagi', 'Nagi'), ('kept', 'Kept')`,
		`INSERT INTO channel_members (channel, member, triggers, seen, joined_at, nick) VALUES
			('c', 'agent:nagi', '[{"message":{"from":["*"]}},{"event":["join","leave","ask"],"text":"hi"},{"command":"go"},{"event":["error"]}]', 0, 1, ''),
			('c', 'agent:other', '[{"event":["rename"]}]', 0, 2, 'Oto'),
			('c', 'agent:kept', '[{"message":{"from":["agent:*"],"words":["x"]}},{"cron":"0 9 * * *"},{"event":["join"]}]', 0, 3, ''),
			('d', 'agent:kept', '[{"message":{"from":["*"]}}]', 0, 1, '')`,
		`INSERT INTO channel_scripts (channel, name, run, triggers, enabled, made, changed, created_at, changed_at) VALUES
			('c', 'watch', 'true', '[{"command":"w"},{"event":["wake","join"]}]', 1, '{}', '{}', 1, 1),
			('d', 'ok', 'true', '[{"command":"w"},{"cron":"0 9 * * *"}]', 1, '{}', '{}', 1, 1)`,
		`INSERT INTO meta (key, value) VALUES ('archived:e/agent:gone', '{"at":1,"nick":"gone","on":[{"event":["ask"]},{"cron":"1 * * * *"}]}')`,
		`INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone) VALUES ('c', 4, 'u', '', 'user', 'hi', '', '', '', 0, 1, 0, 0)`,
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
	got := map[string]string{}
	for _, ch := range []string{"c", "d"} {
		ms, err := s.ChannelMembers(ch)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range ms {
			got[ch+" "+m.Member] = m.Triggers
		}
	}
	for k, want := range map[string]string{
		"c agent:nagi":  `[{"message":{"from":["*"]}},{"event":["join"],"text":"hi"}]`,
		"c agent:other": `[]`,
		"c agent:kept":  `[{"message":{"from":["agent:*"],"words":["x"]}},{"cron":"0 9 * * *"},{"event":["join"]}]`,
		"d agent:kept":  `[{"message":{"from":["*"]}}]`,
	} {
		if got[k] != want {
			t.Errorf("%s: %s, not %s", k, got[k], want)
		}
	}
	if x, _, err := s.Script("c", "watch"); err != nil || x.Triggers != `[{"command":"w"},{"event":["join"]}]` {
		t.Errorf("script: %+v %v", x, err)
	}
	if x, _, err := s.Script("d", "ok"); err != nil || x.Triggers != `[{"command":"w"},{"cron":"0 9 * * *"}]` {
		t.Errorf("script kept: %+v %v", x, err)
	}
	if v := s.Kept("archived:e/agent:gone"); v != `{"at":1,"nick":"gone","on":[{"cron":"1 * * * *"}]}` {
		t.Errorf("archived: %s", v)
	}
	lines := func(ch string) []ChannelMessage {
		var out []ChannelMessage
		rows, err := s.db.Query(`SELECT `+messageCols+` FROM channel_messages WHERE channel = ? AND kind = 'event' ORDER BY seq`, ch)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			m, err := scanMessage(rows)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, m)
		}
		return out
	}
	c := lines("c")
	if len(c) != 1 || c[0].Seq != 5 || c[0].Author != "" || c[0].Kind != "event" || c[0].Data != `{"event":{"type":"on-trim"}}` ||
		c[0].Text != "已去掉不再支持的唤醒：@Nagi 成员移出时、提问时、发送 /go 时、出错时；@Oto 改名时；命令「watch」唤醒变更时" {
		t.Errorf("c: %+v", c)
	}
	if d := lines("d"); len(d) != 0 {
		t.Errorf("d lost nothing: %+v", d)
	}
	if e := lines("e"); len(e) != 1 || e[0].Seq != 1 || e[0].Text != "已去掉不再支持的唤醒：@gone 提问时" {
		t.Errorf("e: %+v", e)
	}
	var n int
	if s.db.QueryRow(`SELECT COUNT(*) FROM channel_fts WHERE channel_fts MATCH ?`, "watch").Scan(&n); n != 1 {
		t.Errorf("the line is found by its words: %d", n)
	}
}

// 75: Iridium is no member of a channel (kumo, 2026-12-07): its lines (kind note, author
// "system", "iridium" before 0.2.115) are events by no one, their data kept; a command's words,
// said as Iridium, are the command's; everyone else's stay as they were.
func TestMigrateEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iridium.db")
	db := openAt(t, path, 74)
	rows := []struct {
		seq          int64
		author, kind string
		data         string
	}{
		{1, "system", "note", `{"event":{"type":"join","member":"agent:s1","nick":"Mio","by":"kumo"}}`},
		{2, "iridium", "note", ``},
		{3, "system", "user", `{"script":"watch"}`},
		{4, "kumo", "user", ``},
		{5, "agent:s1", "said", ``},
		{6, "system", "user", ``},
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO channel_messages (channel, seq, author, name, kind, text, data, ref, origin, hop, at, edited_at, gone) VALUES ('c', ?, ?, 'Iridium', ?, 'x', ?, '', '', 0, 1, 0, 0)`,
			r.seq, r.author, r.kind, r.data); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	want := []string{
		`1 "" event {"event":{"type":"join","member":"agent:s1","nick":"Mio","by":"kumo"}}`,
		`2 "" event `,
		`3 "script:watch" user {"script":"watch"}`,
		`4 "kumo" user `,
		`5 "agent:s1" said `,
		`6 "" user `,
	}
	got, err := s.db.Query(`SELECT seq, author, kind, data FROM channel_messages WHERE channel = 'c' ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	i := 0
	for ; got.Next(); i++ {
		var seq int64
		var author, kind, data string
		if err := got.Scan(&seq, &author, &kind, &data); err != nil {
			t.Fatal(err)
		}
		if line := fmt.Sprintf("%d %q %s %s", seq, author, kind, data); i >= len(want) || line != want[i] {
			t.Errorf("row %d: %s", i, line)
		}
	}
	if i != len(want) {
		t.Errorf("%d rows", i)
	}
}

// A sender renamed in every subscription kept (the upgrade 0.2.120-wake-web): the agents', the
// scripts', the archived agents'; each once where the new one was there already; the rest as it
// was, a list without it untouched.
func TestFromRenamed(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, q := range []string{
		`INSERT INTO channel_members (channel, member, triggers, seen, joined_at) VALUES
			('c', 'ir_web/*', '', 0, 1),
			('c', 'agent:a', '[{"message":{"from":["ir_web/*"]}}]', 0, 2),
			('c', 'agent:b', '[{"message":{"from":["*","ir_web/*"],"words":["hi"]}},{"cron":"0 9 * * *"}]', 0, 3),
			('c', 'agent:c', '[{"message":{"from":["ir_web/kumo"]}}]', 0, 4)`,
		`INSERT INTO channel_scripts (channel, name, run, triggers, enabled, made, changed, created_at, changed_at) VALUES
			('c', 'greet', 'echo hi', '[{"message":{"from":["ir_web/*"]}}]', 1, '{}', '{}', 1, 1)`,
		`INSERT INTO meta (key, value) VALUES ('archived:c/agent:gone', '{"at":1,"nick":"gone","on":[{"message":{"from":["ir_web/*","agent:*"]}}]}')`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.FromRenamed("ir_web/*", "*")
	if err != nil || n != 4 {
		t.Fatalf("FromRenamed: %d %v", n, err)
	}
	for member, want := range map[string]string{
		"ir_web/*": ``,
		"agent:a":  `[{"message":{"from":["*"]}}]`,
		"agent:b":  `[{"message":{"from":["*"],"words":["hi"]}},{"cron":"0 9 * * *"}]`,
		"agent:c":  `[{"message":{"from":["ir_web/kumo"]}}]`,
	} {
		var got string
		if err := s.db.QueryRow(`SELECT triggers FROM channel_members WHERE channel = 'c' AND member = ?`, member).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %s %v, want %s", member, got, err, want)
		}
	}
	var script string
	if err := s.db.QueryRow(`SELECT triggers FROM channel_scripts WHERE name = 'greet'`).Scan(&script); err != nil || script != `[{"message":{"from":["*"]}}]` {
		t.Errorf("script: %s %v", script, err)
	}
	var kept map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s.Kept("archived:c/agent:gone")), &kept); err != nil || string(kept["on"]) != `[{"message":{"from":["*","agent:*"]}}]` || string(kept["nick"]) != `"gone"` {
		t.Errorf("archived: %s %v", s.Kept("archived:c/agent:gone"), err)
	}
}
