package store

import (
	"testing"

	"github.com/kumoSleeping/iridium/internal/ident"
)

// A session renamed is named by its new ID in every row that named it, its messages found by
// their words as before; with its new key taken already, nothing is renamed.
func TestRenameSession(t *testing.T) {
	s, _ := open(t)
	const old, next = "0a0a0a0a-1111-2222-3333-444444444444", "0b0b0b0b-5555-6666-7777-888888888888"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.PutChannelMember(ChannelMember{Channel: "ch", Member: ident.AgentOf(s.Node(), old), Triggers: "[]"}))
	must(s.SetAgentName(old, "helper"))
	must(s.SetProfile(ChannelProfileKey(old), Profile{Avatar: "#2f4f6f"}))
	must(s.SetName(old, "Helper"))
	must(s.Keep("far:"+old, `{"app":"east","login":"helper"}`))
	must(s.Keep("far-state:"+old, `{"id":"`+old+`"}`))
	must(s.Keep("link:"+next, "")) // none: not in the way
	if _, _, err := s.AddChannelMessage(ChannelMessage{Channel: "ch", Author: ident.AgentOf(s.Node(), old), Kind: "said", Text: "pong from far",
		Data: `{"session":"` + old + `","card":"ask:` + old + `:r1"}`, Ref: "b:" + old + ":3.0", At: 1}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.RenameSession(old, next)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"channel_members.member", "names.session", "profiles.key", "meta.key", "meta.value",
		"channel_messages.author", "channel_messages.data", "channel_messages.ref"} {
		if rows[c] == 0 {
			t.Errorf("%s: none renamed (%v)", c, rows)
		}
	}
	ms, err := s.ChannelMembers("ch")
	if err != nil || len(ms) != 1 || ms[0].Member != ident.AgentOf(s.Node(), next) {
		t.Fatalf("members: %+v %v", ms, err)
	}
	if s.Profile(ChannelProfileKey(next)).Avatar != "#2f4f6f" || s.Overlay(next).Name != "Helper" {
		t.Fatal("card or name not renamed")
	}
	if s.Kept("far:"+next) == "" || s.Kept("far:"+old) != "" || s.Kept("far-state:"+next) != `{"id":"`+next+`"}` {
		t.Fatal("far rows not renamed")
	}
	msgs, err := s.ChannelMessages("ch", 0, 0, 10)
	if err != nil || len(msgs) != 1 || msgs[0].Author != ident.AgentOf(s.Node(), next) || msgs[0].Ref != "b:"+next+":3.0" ||
		msgs[0].Data != `{"session":"`+next+`","card":"ask:`+next+`:r1"}` {
		t.Fatalf("messages: %+v %v", msgs, err)
	}
	if found, err := s.SearchChannelMessages("ch", "pong", 10); err != nil || len(found) != 1 {
		t.Fatalf("search: %+v %v", found, err)
	}
	// Its new key taken already: nothing renamed.
	must(s.SetAgentName(old, "other"))
	must(s.Keep("far:"+old, `{"app":"east"}`))
	if _, err := s.RenameSession(old, next); err == nil {
		t.Fatal("renamed onto a key taken")
	}
	if s.Kept("far:"+old) == "" {
		t.Fatal("half renamed")
	}
	if _, err := s.RenameSession("short", next); err == nil {
		t.Fatal("renamed what is no session's ID")
	}
}

// Mine: the last a person said in a channel is the reader's (its member or its login), whatever
// agents said since; another person speaking after it, it is not.
func TestUnreadMine(t *testing.T) {
	s, _ := open(t)
	add := func(author, kind string) {
		t.Helper()
		if _, _, err := s.AddChannelMessage(ChannelMessage{Channel: "c", Author: author, Kind: kind, Text: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	mine := func() Unread {
		t.Helper()
		us, err := s.UnreadOf("me", "login:me")
		if err != nil || len(us) != 1 {
			t.Fatal(us, err)
		}
		return us[0]
	}
	add("bob", "user")
	if _, err := s.SetChannelRead("c", "me", "me", 1); err != nil {
		t.Fatal(err)
	}
	if u := mine(); u.Mine || u.N != 0 {
		t.Errorf("nothing said by me: %+v", u)
	}
	add("login:me", "user")
	add("agent:a", "said")
	add("agent:a", "event")
	if u := mine(); !u.Mine || u.N != 1 {
		t.Errorf("answered: %+v", u)
	}
	add("bob", "user")
	if u := mine(); u.Mine || u.N != 2 {
		t.Errorf("another spoke since: %+v", u)
	}
}

// Upgrading releases only duplicated active names and generated nicknames. Archived
// agents can keep their names until they are restored.
func TestUpgradeActiveNames(t *testing.T) {
	s, _ := open(t)
	for _, id := range []string{"recent", "old", "login"} {
		if _, err := s.Show("claude", id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Hide("claude", "archived", 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO agent_names (session, name) VALUES
        ('old','Rin'),('recent','rin'),('archived','Rin'),('login','Mio')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO logins (app,id,name,created_at) VALUES
        (?1,'human','mio',1), (?1,'agent:old','Rin',1), ('east','guest','Rin',1)`, s.Node()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO channel_members (channel,member,nick,nick_given,joined_at) VALUES
        ('c',?1,'Rin-2',1,1), ('c',?2,'Kai-2',0,1), ('d',?1,'KAI-2',0,1)`, ident.AgentOf(s.Node(), "old"), ident.AgentOf(s.Node(), "recent")); err != nil {
		t.Fatal(err)
	}
	if err := s.UpgradeActiveNames(func(id string) int64 {
		return map[string]int64{"old": 10, "recent": 20, "archived": 30}[id]
	}); err != nil {
		t.Fatal(err)
	}
	names, err := s.AgentNames()
	if err != nil || len(names) != 2 || names["recent"] != "rin" || names["archived"] != "Rin" {
		t.Fatalf("names: %v, %v", names, err)
	}
	if ms, err := s.ChannelMembers("d"); err != nil || len(ms) != 1 || ms[0].Nick != "" {
		t.Fatalf("older duplicate nickname: %+v, %v", ms, err)
	}
	ms, err := s.ChannelMembers("c")
	if err != nil || len(ms) != 2 {
		t.Fatalf("members: %v, %v", ms, err)
	}
	for _, m := range ms {
		want := ""
		if m.Member == ident.AgentOf(s.Node(), "recent") {
			want = "Kai-2"
		}
		if m.Nick != want {
			t.Errorf("%s: nick %q, want %q", m.Member, m.Nick, want)
		}
	}
}

func TestInjectionsNoCap(t *testing.T) {
	s, _ := open(t)
	if err := s.AddInjection(Injection{Session: "s1", At: 1, Record: `{"kind":"system","text":"sys"}`}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 250; i++ {
		if err := s.AddInjection(Injection{Session: "s1", Channel: "c1", Input: "in", Seq: int64(i + 1), At: int64(i + 2), Record: `{"kind":"channel","text":"msg"}`}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.Injections("s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 251 {
		t.Fatalf("got %d injections, want 251 (no 200 cap)", len(rows))
	}
	if rows[len(rows)-1].Record != `{"kind":"system","text":"sys"}` {
		t.Fatalf("oldest injection lost system prompt: %+v", rows[len(rows)-1])
	}
	top5, err := s.Injections("s1", 5)
	if err != nil || len(top5) != 5 {
		t.Fatalf("limit 5: %d %v", len(top5), err)
	}
}
