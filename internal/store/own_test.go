package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// The move of the sessions that were their own channel (MoveOwn), on rows written by hand: which
// are moved and which left, whichever comes first; what is kept of where a session was started;
// an archived one's channel archived and the session itself not. The messages themselves, on a
// session a daemon wrote, are server's TestOwnSessionMoved.
func TestMoveOwnWhich(t *testing.T) {
	s, _ := open(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	say := func(ch, author, kind, text, saidIn string) {
		n++
		exec(`INSERT INTO channel_messages (channel, seq, author, kind, text, at, said_in) VALUES (?, ?, ?, ?, ?, ?, ?)`, ch, n, author, kind, text, n, saidIn)
	}
	member := func(ch, m string) {
		exec(`INSERT INTO channel_members (channel, member, triggers, send, joined_at) VALUES (?, ?, '[]', '', 1)`, ch, m)
	}
	own := func(id string) { member(id, AgentMember(id)) }
	spawned := func(id, by, ch string) {
		exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, "spawned:"+id, fmt.Sprintf(`{"by":%q,"channel":%q}`, by, ch))
	}
	// m: an old session with a conversation, archived, other agents in it.
	own("m")
	say("m", "ir_web/k", "user", "hello", "")
	say("m", "agent:m", "said", "hi", "")
	exec(`INSERT INTO shown (agent, session, shown, size, quiet_until, at) VALUES ('claude', 'm', 0, 10, 0, 5)`)
	// a, z: started for m's own channel and in it, an error of their own in their own channel,
	// nobody having spoken there: m's members, the one before it in the order and the one after.
	for _, id := range []string{"a", "z"} {
		own(id)
		member("m", AgentMember(id))
		spawned(id, "m", "m")
		say(id, AgentMember(id), "error", "failed", "")
		say(id, AgentMember(id), "said", "said in m", "m")
	}
	// b, y: the same, and a person spoke to them in their own channel: moved, started where
	// they were.
	for _, id := range []string{"b", "y"} {
		own(id)
		member("m", AgentMember(id))
		spawned(id, "m", "m")
		say(id, "ir_web/k", "user", "to you alone", "")
	}
	// gone: started for a channel it is no longer in, a conversation of its own.
	own("gone")
	spawned("gone", "m", "elsewhere")
	say("gone", "ir_web/k", "user", "still there?", "")
	// empty: nothing said in it. crowd: nothing said in it, another agent in it.
	own("empty")
	own("crowd")
	member("crowd", AgentMember("empty"))
	// found: only found on disk, a terminal's words read into the channel of its id.
	say("found", "terminal", "user", "typed", "")

	ids := map[string]string{}
	next := 0
	rep, err := s.MoveOwn(OwnDefaults{Everyone: "*", PersonRow: "all", AgentOn: "[]"}, func() string { next++; return fmt.Sprintf("c%d", next) }, func(id string) OwnInfo { return OwnInfo{Name: "title of " + id} })
	if err != nil || rep == nil || len(rep.Failed) != 0 {
		t.Fatalf("the move: %+v, %v", rep, err)
	}
	for _, m := range rep.Moved {
		ids[m.Session] = m.Channel
	}
	var moved []string
	for _, id := range []string{"a", "b", "crowd", "empty", "found", "gone", "m", "y", "z"} {
		if ids[id] != "" {
			moved = append(moved, id)
		}
		if got := s.OwnChannel(id); got != ids[id] {
			t.Errorf("%s: kept as moved to %q, the report says %q", id, got, ids[id])
		}
	}
	if got := strings.Join(moved, " "); got != "b crowd gone m y" {
		t.Errorf("moved: %s", got)
	}
	if rep.Skipped["a channel's member already"] != 2 || rep.Skipped["nothing said in it"] != 1 || len(rep.Skipped) != 3 {
		t.Errorf("left: %+v", rep.Skipped)
	}
	one := func(q string, args ...any) string {
		t.Helper()
		var v string
		if err := s.db.QueryRow(q, args...).Scan(&v); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return v
	}
	// Where each was started: m's members in m's channel, by m; the one no longer where it was
	// started, in its own, by whom it was; one never started for a channel, in its own.
	for id, want := range map[string]string{
		"a": ids["m"], "z": ids["m"], "b": ids["m"], "y": ids["m"], "gone": ids["gone"], "m": ids["m"], "crowd": ids["crowd"],
	} {
		if got := one(`SELECT json_extract(value, '$.channel') FROM meta WHERE key = ?`, "spawned:"+id); got != want {
			t.Errorf("%s was started for %q, want %q", id, got, want)
		}
	}
	if got := one(`SELECT json_extract(value, '$.by') FROM meta WHERE key = 'spawned:gone'`); got != "m" {
		t.Errorf("gone was started by %q", got)
	}
	// m's channel has m and the four started for it; crowd's the other agent; no agent but its
	// own is left in a session's own channel.
	if got := one(`SELECT group_concat(member, ' ') FROM (SELECT member FROM channel_members WHERE channel = ? AND member LIKE 'agent:%' ORDER BY member)`, ids["m"]); got != "agent:a agent:b agent:m agent:y agent:z" {
		t.Errorf("m's channel: %s", got)
	}
	if got := one(`SELECT group_concat(member, ' ') FROM (SELECT member FROM channel_members WHERE channel = ? AND member LIKE 'agent:%' ORDER BY member)`, ids["crowd"]); got != "agent:crowd agent:empty" {
		t.Errorf("crowd's channel: %s", got)
	}
	if got := one(`SELECT COUNT(*) FROM channel_members WHERE channel NOT IN (SELECT id FROM channels) AND member LIKE 'agent:%' AND member != 'agent:' || channel`); got != "0" {
		t.Errorf("%s agents in a session's own channel that is not theirs", got)
	}
	// Archived: the channel is, the session (its member now) is not.
	for id, want := range map[string]string{"m": "1", ids["m"]: "0", ids["gone"]: "1"} {
		if got := one(`SELECT shown FROM shown WHERE session = ?`, id); got != want {
			t.Errorf("%s is shown %s, want %s", id, got, want)
		}
	}
	if got := one(`SELECT name FROM channels WHERE id = ?`, ids["m"]); got != "title of m" {
		t.Errorf("m's channel is named %q", got)
	}
	// The found one is as it was; a second move does nothing.
	if got := one(`SELECT COUNT(*) FROM channel_messages WHERE channel = 'found'`); got != "1" {
		t.Errorf("the found session has %s messages", got)
	}
	if rep, err := s.MoveOwn(OwnDefaults{}, func() string { t.Error("a second move makes a channel"); return "x" }, nil); rep != nil || err != nil {
		t.Errorf("a second move: %+v, %v", rep, err)
	}
}

// A database with none to move is marked as moved, with no copy of it made.
func TestMoveOwnNone(t *testing.T) {
	s, path := open(t)
	if rep, err := s.MoveOwn(OwnDefaults{}, func() string { return "x" }, nil); rep != nil || err != nil {
		t.Fatalf("the move: %+v, %v", rep, err)
	}
	if s.Kept(ownDone) == "" {
		t.Errorf("not marked as moved")
	}
	if m, _ := filepath.Glob(path + ".own*"); len(m) != 0 {
		t.Errorf("copies made: %v", m)
	}
}
