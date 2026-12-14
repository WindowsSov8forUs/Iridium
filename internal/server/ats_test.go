package server

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/store/storetest"
)

func TestNamedIn(t *testing.T) {
	t.Parallel()
	names := []string{"Ann", "Ann Lee", "全体成员", "bo.b"}
	for text, want := range map[string]string{
		"hi @ann":               "ann",
		"hi @Ann Lee, look":     "ann lee",
		"@Anna":                 "",
		"mail a@ann":            "",
		"`@ann`":                "",
		"> @ann\nwell":          "",
		"```\n@ann\n```\n@全体成员": "全体成员",
		"@bo.b and @ann":        "ann,bo.b",
	} {
		got := namedIn(text, names)
		var keys []string
		for _, n := range []string{"ann", "ann lee", "bo.b", "全体成员"} {
			if got[n] {
				keys = append(keys, n)
			}
		}
		if s := strings.Join(keys, ","); s != want {
			t.Errorf("%q names %q, want %q", text, s, want)
		}
	}
}

// The Link reader refreshes mentions on a grant change. It cannot also
// answer a session lookup, so only local channel membership is available.
func TestMentionVisibilityWithoutSessions(t *testing.T) {
	t.Parallel()
	st := storetest.Open(t, filepath.Join(t.TempDir(), "iridium.db"))
	s := &Server{self: st.Node(), st: st, ch: channel.New(st, nil, t.Logf)}
	p := person{app: s.self, login: "ann", member: s.personID("ann")}
	if err := s.ch.Create(store.Channel{ID: "room"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ch.SetPeople("room", []string{p.member}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddChannelAt("room", p.member, 3, false); err != nil {
		t.Fatal(err)
	}
	if got := s.atsOf(p)["room"].Seq; got != 3 {
		t.Fatalf("visible mention: got %d, want 3", got)
	}
	if err := s.ch.SetPeople("room", []string{s.personID("bob")}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.atsOf(p)["room"]; ok {
		t.Error("mention still visible after losing channel access")
	}
}

// A login a message names has a mark on the channel till it reads that far: by name, by all the
// members, by an answer to its message, from a person or an agent; never for its own words.
func TestChannelAts(t *testing.T) {
	t.Parallel()
	l := start(t)
	bot := l.newApp("bot")
	if ok, err := l.s.st.AddApprovedLogin(bot.App.ID, "ann", "Ann", time.Now()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	// Two logins: each goes by its own name (an app's one login goes by the app's, kumo #270).
	if ok, err := l.s.st.AddApprovedLogin(bot.App.ID, "cat", "Cat", time.Now()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	host := meName
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	l.nameIn(ch, bot.App.ID) // an app's logins are where it is named
	every := onFrom("*")
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, first), api.MemberPatch{On: &every}, nil)
	ats := func(as string) api.ChannelAt {
		t.Helper()
		var out api.ChannelAts
		code := 0
		if as == "ann" {
			code = l.asLogin(bot.Token, "ann", "GET", "/v1/internal/ats", nil, &out)
		} else {
			code = l.do(as, "GET", "/v1/internal/ats", nil, &out)
		}
		if code != 200 {
			t.Fatalf("ats of %s: %d", as, code)
		}
		return out[ch]
	}
	read := func(as string, seq int64) {
		t.Helper()
		code := 0
		if as == "ann" {
			code = l.asLogin(bot.Token, "ann", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: seq}, nil)
		} else {
			code = l.do(as, "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: seq}, nil)
		}
		if code != 200 {
			t.Fatalf("read as %s: %d", as, code)
		}
	}
	// settle reads the channel whole as each of them, till no mark of something said a moment
	// ago (the agent says the words back) comes after.
	settle := func(as ...string) {
		t.Helper()
		for quiet := 0; quiet < 5; time.Sleep(50 * time.Millisecond) {
			quiet++
			for _, a := range as {
				if ats(a).Seq != 0 {
					read(a, 1<<40)
					quiet = 0
				}
			}
		}
	}
	say := func(content string) int64 {
		t.Helper()
		var ms []satori.Message
		if code, e := l.satoriCall(bot, "ann", "message.create", map[string]any{"channel_id": ch, "content": content}, &ms); code != 200 || len(ms) == 0 {
			t.Fatalf("ann says %q: %d %+v", content, code, e)
		}
		n, _ := strconv.ParseInt(ms[len(ms)-1].ID, 10, 64)
		return n
	}

	// By name: hers, not the author's. The agent named too: words naming a person alone are hers,
	// and wake no agent.
	code, r := l.send("web", ch, api.Send{Text: `<at id="` + ident.AgentOf(l.s.self, first) + `"/> ping @ann, here`})
	if code != 200 || r.Seq == 0 {
		t.Fatalf("send: %d %+v", code, r)
	}
	l.waitReply("web", ch, `ok: ping <at name="Ann" platform="bot"/>, here`)
	// The agent's own words name her too, once they are told as its reply: a moment after its
	// turn's end is seen. Waited for, so that it is not after she has read (below).
	told := false
	for deadline := time.Now().Add(10 * time.Second); !told && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		for q := r.Seq + 1; q <= l.s.ch.End(ch); q++ {
			if m, ok := l.s.ch.Get(ch, q); ok && m.Author == ident.AgentOf(l.s.self, first) && m.D.Final {
				told = true
			}
		}
	}
	if !told {
		t.Fatalf("the agent's reply to #%d was not told as its turn's last", r.Seq)
	}
	time.Sleep(100 * time.Millisecond)
	if a := ats("ann"); a.Seq != r.Seq || a.Everyone {
		t.Errorf("named: %+v, want #%d", a, r.Seq)
	}
	if a := ats("web"); a.Seq != 0 {
		t.Errorf("the author has a mark: %+v", a)
	}
	if a := ats("agent-in:" + first); a.Seq != 0 {
		t.Errorf("an agent has a mark: %+v", a)
	}
	if b := string(l.s.hub.Get("ats")); !strings.Contains(b, bot.App.ID+"/ann") {
		t.Errorf("the state: %s", b)
	}
	// Read short of it: still there; read that far: gone.
	read("ann", r.Seq-1)
	if a := ats("ann"); a.Seq != r.Seq {
		t.Errorf("read short of it: %+v", a)
	}
	read("ann", 1<<40)
	if a := ats("ann"); a.Seq != 0 {
		t.Errorf("read: %+v", a)
	}

	// All the members: everyone but who said it; the agent's own words name as a person's do.
	all := say("@全体成员 look")
	l.waitReply("web", ch, `ok: <at type="all"/> look`)
	if a := ats("web"); a.Seq != all || !a.Everyone {
		t.Errorf("all the members: %+v, want #%d", a, all)
	}
	// The agent's words reach the channel a moment after its turn's end is seen.
	for deadline := time.Now().Add(5 * time.Second); ats("ann").Seq == 0 && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	if a := ats("ann"); a.Seq <= all || !a.Everyone {
		t.Errorf("her own words named her, or the agent's did not: %+v (hers #%d)", a, all)
	}
	// Named after that: the first one's place, no longer everyone's alone.
	say("and @" + host + " above all")
	if a := ats("web"); a.Seq != all || a.Everyone {
		t.Errorf("named after all were: %+v", a)
	}
	// Hers to the owner alone: no agent is woken by it.
	settle("web", "ann")

	// An answer to her message does not name her (kumo, 2026-11-21: a quote is no @); <at id>
	// does.
	var sent []satori.Message
	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": fmt.Sprintf(`<quote id="%d"/>about that`, all)}, &sent)
	if len(sent) == 0 {
		t.Fatal("nothing sent")
	}
	if a := ats("ann"); a.Seq != 0 {
		t.Errorf("answered: %+v, want none", a)
	}
	l.waitSaid("web", ch, "ok: ", "about that")
	settle("ann")
	code, r = l.send("web", ch, api.Send{Text: `see <at id="ann"/>`})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	if a := ats("ann"); a.Seq != r.Seq || a.Everyone {
		t.Errorf("<at id>: %+v, want #%d", a, r.Seq)
	}
}

// An agent speaks in the channels its session is a member of (kumo, 2026-12-04): another
// session's agent is refused, whoever its turn acts for, and told how to join; it joins by itself
// (kumo, 2026-12-06: its turn a non-guest's); in, its words are its own (not the login's its turn
// acts for, kumo 2026-11-21) and wake whom they name.
func TestAgentSpeaksWhereItIs(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, nil)
	elsewhere := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "elsewhere"})
	l.waitReply("web", elsewhere, "ok: elsewhere")
	other := l.agentOf(elsewhere)
	as := "agent-in:" + other
	var raw string
	if code := l.sat(as, "message.create", map[string]any{"channel_id": ch, "content": "a letter"}, &raw); code != 403 || !strings.Contains(raw, "no member of channel "+ch) ||
		!strings.Contains(raw, "ir api POST internal/channels/"+ch+"/members session="+other) {
		t.Fatalf("from outside: %d %s", code, raw)
	}
	// It joins as it was told, by itself.
	var ms api.ChannelMembers
	l.want(200, as, "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Session: other}, &ms)
	if !slices.ContainsFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session == other }) || !ms.Joined {
		t.Fatalf("joined: %+v", ms)
	}
	var sent []satori.Message
	l.wantSat(200, as, "message.create", map[string]any{"channel_id": ch, "content": `<at name="claude"/> a letter`}, &sent)
	if len(sent) != 1 {
		t.Fatalf("sent: %+v", sent)
	}
	var got satori.Message
	l.wantSat(200, as, "message.get", map[string]any{"channel_id": ch, "message_id": sent[0].ID}, &got)
	if got.User == nil || got.User.ID != ident.AgentOf(l.s.self, other) {
		t.Fatalf("in the log as: %+v", got.User)
	}
	l.waitSaid("web", ch, fmt.Sprintf("ok: #%s: <at name=\"claude\"/> a letter", sent[0].ID))
	// Done there, it takes itself out, and is outside again.
	l.want(200, as, "DELETE", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, other), nil, nil)
	if code := l.sat(as, "message.create", map[string]any{"channel_id": ch, "content": "again"}, &raw); code != 403 {
		t.Fatalf("out of it again: %d %s", code, raw)
	}
}

// An agent of a non-guest's turn manages a channel it sees without being in it (kumo,
// 2026-12-06): renames it, archives it, joins it; it speaks there once in. A guest's agent
// gains none of it: in a channel its guest enters, it is refused as before.
func TestAgentManagesWhatItSees(t *testing.T) {
	t.Parallel()
	w := newAccessWorld(t)
	l := w.l
	as := "agent-in:" + w.helperC
	if l.s.ch.In(w.delH, w.helperC) {
		t.Fatal("in it from the start")
	}
	l.wantSat(200, as, "channel.update", map[string]any{"channel_id": w.delH, "data": map[string]any{"name": "x"}}, nil)
	l.wantSat(200, as, "channel.delete", map[string]any{"channel_id": w.delH}, nil)
	if st, err := l.s.ss.State(w.delH); err != nil || !st.Archived {
		t.Fatalf("archived by an agent not in it: %+v %v", st, err)
	}
	if l.s.ch.In(w.delH, w.helperC) {
		t.Fatal("managing it made it a member")
	}
	// B: read, not spoken in, till it joins.
	var raw string
	if code := l.sat(as, "message.create", map[string]any{"channel_id": w.b, "content": "hi"}, &raw); code != 403 || !strings.Contains(raw, "members session="+w.helperC) {
		t.Fatalf("from outside: %d %s", code, raw)
	}
	l.want(200, as, "POST", "/v1/internal/channels/"+w.b+"/members", api.NewMember{Session: w.helperC}, nil)
	l.wantSat(200, as, "message.create", map[string]any{"channel_id": w.b, "content": "hi"}, nil)
	// In both of its channels at once: no limit to how many.
	if in := l.s.ch.Of(w.helperC); !slices.Contains(in, w.b) || !slices.Contains(in, w.c) {
		t.Fatalf("its channels: %v", in)
	}

	// The guest given B as well: its agent (of A) sees B, and neither joins it nor manages it.
	l.nameLogin(w.b, w.guest)
	asA := "agent-in:" + w.helperA
	var got api.SessionState
	l.want(200, asA, "GET", "/v1/internal/sessions/"+w.b, nil, &got)
	if code := l.do(asA, "POST", "/v1/internal/channels/"+w.b+"/members", api.NewMember{Session: w.helperA}, &raw); code != 403 || !strings.Contains(raw, "a person of the channel adds it") {
		t.Fatalf("a guest's agent joins: %d %s", code, raw)
	}
	l.wantSat(403, asA, "channel.update", map[string]any{"channel_id": w.b, "data": map[string]any{"name": "y"}}, nil)
	l.wantSat(403, asA, "channel.delete", map[string]any{"channel_id": w.b}, nil)
	if l.s.ch.In(w.b, w.helperA) {
		t.Fatal("a guest's agent in B")
	}
}
