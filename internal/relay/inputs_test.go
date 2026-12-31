package relay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/ctx/ledger"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

// What the relay is given by docs/inputs.md: the channel's words and Iridium's, each only what
// the ledgers lack.

// facts are a rig's Facts with sessions' own: each session in self knows itself.
type facts struct {
	logFacts
	self  map[string]SessionFacts
	comps map[string][]assemble.Computer
}

func (f facts) Session(id string) (SessionFacts, bool) {
	s, ok := f.self[id]
	return s, ok
}

// Computers: each person of this node in comps its computers there, by its login as its name; one
// not there none to tell.
func (f facts) Computers(_ string, o gate.Identity) (string, []assemble.Computer, bool) {
	cs, ok := f.comps[o.Login]
	if !o.Web() || !ok {
		return "", nil, false
	}
	return o.Login, cs, true
}

// withFacts gives the rig's relay facts of sessions ids, each by its id as its name, blue, its
// process running (one that is not starts with its system prompt as it is now: nothing to tell).
func (g *rig) withFacts(ids ...string) facts {
	f := facts{logFacts: logFacts{g.r}, self: map[string]SessionFacts{}, comps: map[string][]assemble.Computer{}}
	g.ss.mu.Lock()
	defer g.ss.mu.Unlock()
	for _, id := range ids {
		f.self[id] = SessionFacts{Self: assemble.Self{Session: id, Name: id, IR: true, Color: "blue"}, Model: "m"}
		g.ss.states[id].Live = true
	}
	g.r.facts = f
	return f
}

// last is the last thing session id was given.
func (g *rig) last(id string) string {
	g.t.Helper()
	got := g.ss.given(id)
	if len(got) == 0 {
		g.t.Fatalf("%s given nothing", id)
	}
	return got[len(got)-1].text
}

// call has a person call agent a in ch with words, and is what a was given.
func (g *rig) call(ch, a, words string) string {
	g.t.Helper()
	n := len(g.ss.given(a))
	if _, err := g.r.Post(context.Background(), person(ch, "@"+a+" "+words)); err != nil {
		g.t.Fatal(err)
	}
	g.wait("given", func() bool { return len(g.ss.given(a)) > n })
	return g.last(a)
}

// The members table and the channel's name are given where the channel's ledger lacks them or
// they changed; the title to-do the first time and again every ledger.TodoEvery calls.
func TestLedgerGivesWhatChanged(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a", "b")
	first := g.call("c1", "a", "one")
	for _, want := range []string{`<channel id="c1" name="room c1">`, "<members>", `<member name="b" id="n1/agent:b"/>`, "<todo>name this channel"} {
		if !strings.Contains(first, want) {
			t.Errorf("first without %q:\n%s", want, first)
		}
	}
	next := g.call("c1", "a", "two")
	if strings.Contains(next, "<members>") || strings.Contains(next, `name="room`) || strings.Contains(next, "<todo>") || !strings.Contains(next, "<at name=\"a\"/> two</message>") {
		t.Errorf("again:\n%s", next)
	}
	// One joins: the table again, whole.
	g.channel("c2", 0)
	g.session("c", 0)
	if _, err := g.log.Join("c1", "c", nil, "c", false); err != nil {
		t.Fatal(err)
	}
	if got := g.call("c1", "a", "three"); !strings.Contains(got, `<member name="c" id="n1/agent:c"/>`) || !strings.Contains(got, `<member name="b" id="n1/agent:b"/>`) {
		t.Errorf("after one joined:\n%s", got)
	}
	// The title is asked again at the tenth call after it was.
	asked := 0
	for i := range 2 * 10 {
		if strings.Contains(g.call("c1", "a", fmt.Sprint("n", i)), "<todo>name this channel") {
			asked++
		}
	}
	if asked != 2 {
		t.Errorf("title asked %d times in 20 calls, want 2", asked)
	}
}

// Compacted: the channel's words are given whole again. Its process started anew: they are not,
// its conversation goes on.
func TestLedgerResets(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a")
	g.call("c1", "a", "one")
	if got := g.call("c1", "a", "two"); strings.Contains(got, "<members>") {
		t.Fatalf("again:\n%s", got)
	}
	g.notice("a", "", session.Notice{Kind: session.NoticeCompacted})
	if got := g.call("c1", "a", "three"); !strings.Contains(got, "<members>") || !strings.Contains(got, `name="room c1"`) {
		t.Errorf("after compaction:\n%s", got)
	}
	g.ss.mu.Lock()
	g.ss.states["a"].Live, g.ss.states["a"].Proc = true, 1
	g.ss.mu.Unlock()
	g.call("c1", "a", "four")
	if got := g.call("c1", "a", "five"); strings.Contains(got, "<members>") {
		t.Fatalf("in one process:\n%s", got)
	}
	g.ss.mu.Lock()
	g.ss.states["a"].Proc = 2
	g.ss.mu.Unlock()
	g.notice("a", "", session.Notice{Kind: session.NoticeStarted})
	if got := g.call("c1", "a", "six"); strings.Contains(got, "<members>") || strings.Contains(got, `name="room c1"`) {
		t.Errorf("after a restart:\n%s", got)
	}
}

func TestAgentColorNotice(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a")
	f := g.withFacts("a")
	g.call("c1", "a", "first")
	set := func(c string) {
		row := f.self["a"]
		row.Self.Color = c
		f.self["a"] = row
	}
	set("green")
	if got := g.call("c1", "a", "after edit"); !strings.Contains(got, "a person coloured you green") {
		t.Fatal(got)
	}
	set("blue")
	g.r.Lock("a")()
	g.r.Own("a", "color")
	if got := g.call("c1", "a", "after own change"); strings.Contains(got, "coloured you") {
		t.Fatal(got)
	}
}

// Mentions (docs/inputs.md "@"): an agent writes <at name/> or Satori's <at id/>, kept as
// <at id name/>, given as <at name/>; it wakes the named agent. One
// naming no member is refused with the names there; an agent's plain "@b" calls no one, and it
// is told so with its next input.
func TestMentions(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a", "b")
	g.withFacts("a", "b")
	send := func(text string) error {
		p := person("c1", text)
		p.Session, p.Member, p.By = "a", "n1/agent:a", "n1/agent:a"
		_, err := g.r.Post(context.Background(), p)
		return err
	}
	if err := send(`<at name="b" platform="west"/> report`); !errors.Is(err, ErrNoMention) || !strings.Contains(err.Error(), `<at name="b" platform=""/>`) || len(g.ss.given("b")) != 0 {
		t.Fatalf("wrong platform should suggest the local member without waking it: %v", err)
	}
	// An <at id> is kept with the name its member goes by (Satori's <at id name>): every reader
	// shows the name without knowing the id.
	g.h.known = map[string]string{"n1/agent:b": "b"}
	for _, text := range []string{`<at name="b"/> by name`, `<at id="n1/agent:b"/> by id`} {
		if err := send(text); err != nil {
			t.Fatal(err)
		}
	}
	ms, err := g.log.List("c1", 0, -1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) < 2 || !strings.HasPrefix(ms[0].Text, `<at id="n1/agent:b" name="b"/> by name`) || !strings.HasPrefix(ms[1].Text, `<at id="n1/agent:b" name="b"/> by id`) {
		t.Errorf("kept as: %+v", ms)
	}
	if got := g.ss.given("b"); len(got) != 2 || !strings.Contains(got[0].text, `<author name="a"/><at name="b"/> by name`) {
		t.Errorf("given to b: %+v", got)
	}
	for _, text := range []string{`<at name="zz"/> hi`, `<at id="n1/agent:zz"/> hi`} {
		if err := send(text); !errors.Is(err, ErrNoMention) {
			t.Errorf("%s: %v", text, err)
		}
	}
	// Two shown by one name (no name of their own yet, one model): <at name/> of it is refused,
	// naming both (docs/channels.md "称呼").
	g.channel("c2", 0, "a")
	for _, id := range []string{"d", "e"} {
		g.session(id, 0)
		if _, err := g.log.Join("c2", id, nil, "", false); err != nil {
			t.Fatal(err)
		}
	}
	shown := g.log.ShownIn("c2", "d")
	if shown == "" || shown != g.log.ShownIn("c2", "e") {
		t.Fatalf("shown: %q %q", shown, g.log.ShownIn("c2", "e"))
	}
	g.h.far = map[string]bool{"e": true}
	p := person("c2", `<at name="`+shown+`"/> which?`)
	p.Session, p.Member, p.By = "a", "n1/agent:a", "n1/agent:a"
	if _, err := g.r.Post(context.Background(), p); !errors.Is(err, ErrNoMention) || !strings.Contains(err.Error(), "n1/agent:d") || !strings.Contains(err.Error(), "east/agent:e") || !strings.Contains(err.Error(), `platform="east"`) {
		t.Errorf("one name, two members: %v", err)
	}
	// A platform selects a single member for both a message and a command.
	for _, tc := range []struct{ platform, want, wantID string }{{"east", "e", "east/agent:e"}, {"", "d", "n1/agent:d"}, {"west", "", ""}} {
		at := `<at name="` + shown + `" platform="` + tc.platform + `"/>`
		p := person("c2", at+" hello")
		p.Session, p.Member, p.By = "a", "n1/agent:a", "n1/agent:a"
		_, err := g.r.Post(context.Background(), p)
		if tc.want == "" {
			if !errors.Is(err, ErrNoMention) {
				t.Fatalf("unknown platform: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if ms, _ := g.log.List("c2", 0, -1, 10); len(ms) == 0 || !strings.Contains(ms[len(ms)-1].Text, `id="`+tc.wantID+`"`) {
			t.Errorf("platform %q: kept as %+v", tc.platform, ms)
		}
		if to, _, ok := g.r.Command("c2", at+" /clear", true); !ok || to != tc.want {
			t.Errorf("command for %q: %q, %v", tc.platform, to, ok)
		}
	}
	if d, e := len(g.ss.given("d")), len(g.ss.given("e")); d != 1 || e != 1 {
		t.Errorf("agents named by an agent got %d and %d messages", d, e)
	}
	// A plain @ in its reply: no one called; its next input says so.
	n := len(g.ss.given("b"))
	g.called("a", "t1", "c1", 1)
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: "@b over to you"})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnEnd})
	if len(g.ss.given("b")) != n {
		t.Errorf("a plain @ called b: %+v", g.ss.given("b")[n:])
	}
	if got := g.call("c1", "a", "next"); !strings.HasPrefix(got, "<iridium>\n") || !strings.Contains(got, "@b") {
		t.Errorf("not told of its plain @:\n%s", got)
	}
}

// At most assemble.MaxMsgs messages: the oldest left out, counted in <more>; the calling one last.
func TestTwentyMessages(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 30, "a")
	got := g.call("c1", "a", "last")
	if n := strings.Count(got, "<message "); n != assemble.MaxMsgs {
		t.Errorf("%d messages:\n%s", n, got)
	}
	if !strings.Contains(got, `<more count="11"/>`) || strings.Contains(got, ">m10</message>") || !strings.Contains(got, ">m11</message>") || !strings.HasSuffix(got, "<at name=\"a\"/> last</message>\n</channel>") {
		t.Errorf("given:\n%s", got)
	}
}

// What another agent said on the way to its reply is not given with the reply, but for a line
// that names the agent or has a file; while its turn goes on its lines are, in the room people's
// words leave.
func TestLinesOnTheWay(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a", "b")
	person := func(text string) { g.ev.Input("c1", "", text, satori.User{ID: "n1/u1", Name: "u1"}, "") }
	lines := func(n int, word string) {
		for i := range n {
			g.ev.Said("c1", "b", fmt.Sprintf("%s %d.", word, i), "", channel.Data{})
		}
	}
	person("use green")
	lines(25, "step")
	g.ev.Said("c1", "b", `<at id="n1/agent:a" name="a"/> leave form.css to me`, "", channel.Data{})
	g.ev.Said("c1", "b", "here it is", "", channel.Data{Files: []api.FileRef{{Name: "shot.png"}}})
	g.ev.Said("c1", "b", "layout done", "", channel.Data{Final: true})
	got := g.call("c1", "a", "go on")
	for _, want := range []string{"use green", "leave form.css to me", "shot.png", "layout done"} {
		if !strings.Contains(got, want) {
			t.Errorf("without %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "step ") || strings.Contains(got, "<more") {
		t.Errorf("lines of a turn that is over:\n%s", got)
	}
	// At work still: the latest of its lines, after a person's words.
	person("make it dark")
	lines(30, "next")
	got = g.call("c1", "a", "where is it")
	if n := strings.Count(got, "<message "); n != assemble.MaxMsgs || !strings.Contains(got, "make it dark") || !strings.Contains(got, "next 29.") || !strings.Contains(got, "next 12.") || strings.Contains(got, "next 11.") {
		t.Errorf("a turn going on, %d messages:\n%s", n, got)
	}
	// Called by its reply: the lines before it are of the turn it ends.
	lines(3, "last")
	m, _ := g.ev.Said("c1", "b", "over to you", "", channel.Data{Final: true})
	c, _, _, _, _, err := g.r.channelWords("c1", member(t, g, "c1", "a"), nil, nil, wordsOf{Before: m.Seq, Calling: &assemble.Msg{Seq: m.Seq, From: m.Author, Body: "over to you"}})
	if err != nil || len(c.Msgs) != 1 || c.Msgs[0].Body != "over to you" {
		t.Errorf("called by its reply: %v %+v", err, c.Msgs)
	}
}

// member is session's row in channel ch.
func member(t *testing.T, g *rig, ch, session string) channel.Member {
	t.Helper()
	ms, err := g.log.Members(ch)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Session == session {
			return m
		}
	}
	t.Fatalf("%s is not in %s", session, ch)
	return channel.Member{}
}

// Across Iridiums (docs/inputs.md "跨 Ir"): an agent another Iridium runs is given the channel's
// words alone, on this one's (ir), its events carried by the call (Kind, Events); the session's
// words that Iridium's (Linked there: one <iridium> with this one's events, its work channel this
// one's as that one names it); its compaction, told here, gives this channel again.
func TestAcrossIridiums(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a")
	f := g.withFacts("a")
	g.h.far = map[string]bool{"a": true}
	got := g.call("c1", "a", "one")
	if strings.Contains(got, "<iridium>") || !strings.HasPrefix(got, `<channel id="c1" name="room c1" ir="here">`) {
		t.Errorf("far:\n%s", got)
	}
	if sent := g.ss.given("a"); sent[len(sent)-1].call.Kind != session.CallWords {
		t.Errorf("far, its call: %+v", sent[len(sent)-1].call)
	}
	// Iridium's words alone: its events on the call, no text; kept here as given all the same
	// (its context window here reads them).
	if err := g.r.Tell(context.Background(), "a", "an event"); err != nil {
		t.Fatal(err)
	}
	sent := g.ss.given("a")
	if last := sent[len(sent)-1]; last.text != "" || last.call.Kind != session.CallTell || len(last.call.Events) != 1 || last.call.Events[0] != "an event" {
		t.Errorf("far, told: %+v", last)
	}
	if kept, err := g.st.Injections("a", 1); err != nil || len(kept) != 1 || !strings.Contains(kept[0].Record, "an event") {
		t.Errorf("far, kept as told: %+v %v", kept, err)
	}
	if got := g.call("c1", "a", "two"); strings.Contains(got, "<members>") {
		t.Errorf("again:\n%s", got)
	}
	g.notice("a", "", session.Notice{Kind: session.NoticeCompacted})
	if got := g.call("c1", "a", "three"); !strings.Contains(got, "<members>") {
		t.Errorf("after its compaction:\n%s", got)
	}
	// The Iridium that runs it, called by link l1 to node node-l1 (its channels c9, c8): its own
	// words with those it is given, in one <iridium> where the call has events (a greet).
	g.h.far = nil
	in := `<channel id="c9" ir="there">x</channel>`
	c9 := session.Call{Ir: "l1", Channel: "c9", Kind: session.CallWords}
	if got, keep := g.r.Linked("a", c9, in, nil, true); got != in {
		t.Errorf("a new one told something: %q", got)
	} else {
		keep()
	}
	s := f.self["a"]
	s.Self.Persona = "a reviewer"
	f.self["a"] = s
	greet := c9
	greet.Events = []string{"kumo invited you to this channel: greet"}
	got, keep := g.r.Linked("a", greet, in, nil, true)
	if strings.Count(got, "<iridium>") != 1 || !strings.Contains(got, "reviewer") || !strings.Contains(got, "kumo invited you") || !strings.HasSuffix(got, "</iridium>\n"+in) {
		t.Errorf("its Iridium's words: %q", got)
	}
	keep()
	if got, _ := g.r.Linked("a", c9, in, nil, true); got != in {
		t.Errorf("told twice: %q", got)
	}
	// Compacted, then called in c8: gets <update reason="compacted"> naming work channel c8
	// (and c8 as l1's ir names it), plus work-moved pointing back to c9.
	g.notice("a", "", session.Notice{Kind: session.NoticeCompacted})
	got, _ = g.r.Linked("a", session.Call{Ir: "l1", Channel: "c8", Kind: session.CallWords}, in, nil, true)
	if !strings.Contains(got, `<update reason="compacted">`) || !strings.Contains(got, "work channel room node-l1/c8;") || !strings.Contains(got, "To post in room node-l1/c9: ir say c9 <<'EOF', the words, then EOF\n") {
		t.Errorf("its work channel: %q", got)
	}
	// A turn it began itself is the one's that drives it, this one (Whose): l1's call waits for
	// its end; at rest it begins one.
	g.notice("a", "t9", session.Notice{Kind: session.NoticeTurnStart})
	if g.r.Joins("a", "l1") || !g.r.Joins("a", "") {
		t.Error("l1's call joins a turn of this one's")
	}
	g.notice("a", "t9", session.Notice{Kind: session.NoticeTurnEnd})
	if !g.r.Joins("a", "l1") {
		t.Error("l1's call waits at rest")
	}
}

// Timing 5, the quota: refused in a turn of a call, the agent is woken once its quota is back,
// not before, with a call of the same message, so that what it says goes there; let go on before,
// it is not.
func TestQuotaBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newRig(t)
		g.channel("c1", 0, "a")
		g.withFacts("a")
		refused := func(turn string) {
			g.called("a", turn, "c1", 1)
			g.notice("a", turn, session.Notice{Kind: session.NoticeTurnStart})
			g.notice("a", turn, session.Notice{Kind: session.NoticeQuota, Resets: time.Now().Add(time.Hour).UnixMilli()})
			g.notice("a", turn, session.Notice{Kind: session.NoticeTurnEnd, Failed: "You've hit your limit"})
		}
		refused("t1")
		time.Sleep(30 * time.Minute)
		synctest.Wait()
		if got := g.ss.given("a"); len(got) != 0 {
			t.Fatalf("woken before its quota is back: %+v", got)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if n := len(g.ss.given("a")); n != 1 {
			t.Fatalf("woken %d times", n)
		}
		got := g.ss.given("a")[0]
		if !strings.HasPrefix(got.text, "<iridium>\n") || !strings.Contains(got.text, "quota is back") || !strings.Contains(got.text, "ir read") || !strings.Contains(got.text, "do not repeat it") || !strings.Contains(got.text, "room c1") {
			t.Errorf("woken with:\n%s", got.text)
		}
		if open := g.rt.Open("a"); len(open) != 1 || open[0].Channel != "c1" || open[0].Seq != 1 || open[0].Input != got.input {
			t.Errorf("its call: %+v", open)
		}

		// Let go on before it is back: nothing waits.
		refused("t2")
		g.notice("a", "t3", session.Notice{Kind: session.NoticeQuota, Resets: -1})
		n := len(g.ss.given("a"))
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		if len(g.ss.given("a")) != n {
			t.Errorf("woken though let go on: %+v", g.ss.given("a")[n:])
		}

		// Quota-exhausted turn that spoke (like agy/Claude) must not cancel its own pending wake.
		g.channel("c2", 1, "a")
		g.called("a", "t4", "c1", 1)
		g.notice("a", "t4", session.Notice{Kind: session.NoticeTurnStart})
		g.notice("a", "t4", session.Notice{Kind: session.NoticeMessage, Text: "quota reached"})
		g.notice("a", "t4", session.Notice{Kind: session.NoticeQuota, Resets: time.Now().Add(time.Hour).UnixMilli()})
		g.notice("a", "t4", session.Notice{Kind: session.NoticeTurnEnd})
		synctest.Wait()
		if l, _ := g.r.ledger.SessionLedger("a"); l.Back == nil || l.Back.Channel != "c1" {
			t.Fatalf("quota turn canceled its own wake: %+v", l.Back)
		}

		// A normal turn in another channel (c2) must not cancel c1's pending quota wake.
		g.called("a", "t5", "c2", 1)
		g.notice("a", "t5", session.Notice{Kind: session.NoticeTurnStart})
		g.notice("a", "t5", session.Notice{Kind: session.NoticeMessage, Text: "done in c2"})
		g.notice("a", "t5", session.Notice{Kind: session.NoticeTurnEnd})
		synctest.Wait()
		if l, _ := g.r.ledger.SessionLedger("a"); l.Back == nil || l.Back.Channel != "c1" {
			t.Fatalf("other channel turn canceled c1 wake: %+v", l.Back)
		}

		// Keep restart, approval, credential, and terminal continuations in c1 intact when a normal turn finishes.
		future := time.Now().Add(2 * time.Hour).UnixMilli()
		l, _ := g.r.ledger.SessionLedger("a")
		extra := []*ledger.Back{
			{Channel: "c1", Seq: 1, Turn: "r1", ResumeInput: "ri-r", At: future, Restart: true},
			{Channel: "c1", Seq: 1, Turn: "g1", ResumeInput: "ri-g", At: future, Grant: "gr1"},
			{Channel: "c1", Seq: 1, Turn: "a1", ResumeInput: "ri-a", At: future, ApprovalKind: "confirm"},
			{Channel: "c1", Seq: 1, Turn: "k1", ResumeInput: "ri-k", At: future, Credential: "cred1"},
			{Channel: "c1", Seq: 1, Turn: "m1", ResumeInput: "ri-m", At: future, Terminal: "t-1"},
			{Channel: "c1", Seq: 1, Turn: "x1", ResumeInput: "ri-x", At: future, Ir: "peer-1"},
		}
		cur := l.Back
		for cur.Next != nil {
			cur = cur.Next
		}
		for _, e := range extra {
			cur.Next = e
			cur = e
		}
		if err := g.r.ledger.PutSessionLedger("a", l); err != nil {
			t.Fatal(err)
		}

		// A normal turn finishing in c1 cancels only the pure quota wake for c1.
		g.called("a", "t6", "c1", 1)
		g.notice("a", "t6", session.Notice{Kind: session.NoticeTurnStart})
		g.notice("a", "t6", session.Notice{Kind: session.NoticeMessage, Text: "recovered in c1"})
		g.notice("a", "t6", session.Notice{Kind: session.NoticeTurnEnd})
		synctest.Wait()
		l, _ = g.r.ledger.SessionLedger("a")
		var kept []string
		for b := l.Back; b != nil; b = b.Next {
			if isQuotaBack(*b) && b.Channel == "c1" {
				t.Fatalf("pure quota wake in c1 was not canceled: %+v", b)
			}
			kept = append(kept, b.Turn)
		}
		for _, want := range []string{"r1", "g1", "a1", "k1", "m1", "x1"} {
			if !slices.Contains(kept, want) {
				t.Fatalf("lost non-quota continuation %s: kept=%v", want, kept)
			}
		}

		// Failing 3 times in the same channel before recovery keeps only the latest pure-quota wait;
		// same-turn re-entry keeps its fixed ResumeInput; another channel's wait and non-quota waits stay.
		n0 := len(g.ss.given("a"))
		failAt := func(turn, ch string, d time.Duration) {
			g.called("a", turn, ch, 1)
			g.notice("a", turn, session.Notice{Kind: session.NoticeTurnStart})
			g.notice("a", turn, session.Notice{Kind: session.NoticeQuota, Resets: time.Now().Add(d).UnixMilli()})
			g.notice("a", turn, session.Notice{Kind: session.NoticeTurnEnd, Failed: "You've hit your limit"})
		}
		failAt("c2q", "c2", 100*time.Minute)
		failAt("f1", "c1", 20*time.Minute)
		failAt("f2", "c1", 30*time.Minute)
		failAt("f3", "c1", 40*time.Minute)
		synctest.Wait()
		var resumeID string
		l, _ = g.r.ledger.SessionLedger("a")
		for b := l.Back; b != nil; b = b.Next {
			if b.Turn == "f3" {
				resumeID = b.ResumeInput
			}
		}
		if resumeID == "" {
			t.Fatalf("missing f3 continuation: %+v", l.Back)
		}
		// Same-turn re-entry updates reset time without changing ResumeInput.
		g.notice("a", "f3", session.Notice{Kind: session.NoticeQuota, Resets: time.Now().Add(42 * time.Minute).UnixMilli()})
		synctest.Wait()
		l, _ = g.r.ledger.SessionLedger("a")
		var c1Quota []string
		kept = nil
		for b := l.Back; b != nil; b = b.Next {
			kept = append(kept, b.Turn)
			if isQuotaBack(*b) && b.Channel == "c1" {
				c1Quota = append(c1Quota, b.Turn)
				if b.ResumeInput != resumeID {
					t.Fatalf("same-turn re-entry changed ResumeInput: got %q want %q", b.ResumeInput, resumeID)
				}
			}
		}
		if !slices.Equal(c1Quota, []string{"f3"}) {
			t.Fatalf("expected only latest c1 pure-quota wait [f3], got %v (all=%v)", c1Quota, kept)
		}
		for _, want := range []string{"c2q", "r1", "g1", "a1", "k1", "m1", "x1"} {
			if !slices.Contains(kept, want) {
				t.Fatalf("dedup dropped unrelated continuation %s: kept=%v", want, kept)
			}
		}

		// Past f1 and f2 reset times (+QuotaMargin): nothing wakes yet.
		time.Sleep(35 * time.Minute)
		synctest.Wait()
		if got := g.ss.given("a"); len(got) != n0 {
			t.Fatalf("superseded waits woke early: %+v", got[n0:])
		}
		// Past f3 reset time (+QuotaMargin): wakes once, then hits quota again for +30m.
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if got := g.ss.given("a"); len(got) != n0+1 {
			t.Fatalf("expected 1 wake at f3 reset, got %d", len(got)-n0)
		}
		failAt("f4", "c1", 30*time.Minute)
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if got := g.ss.given("a"); len(got) != n0+1 {
			t.Fatalf("expected still 1 wake before f4 reset, got %d", len(got)-n0)
		}
		time.Sleep(25 * time.Minute)
		synctest.Wait()
		if got := g.ss.given("a"); len(got) != n0+2 {
			t.Fatalf("expected 1 wake at f4 reset, got %d", len(got)-n0)
		}
		l, _ = g.r.ledger.SessionLedger("a")
		kept = nil
		for b := l.Back; b != nil; b = b.Next {
			kept = append(kept, b.Turn)
		}
		for _, want := range []string{"c2q", "r1", "g1", "a1", "k1", "m1", "x1"} {
			if !slices.Contains(kept, want) {
				t.Fatalf("lost continuation %s after f4 wake: kept=%v", want, kept)
			}
		}

		// A delayed normal turn end (seq 1) must not cancel a newer quota wait (seq 2) registered
		// while the previous turn's finish callback was blocked on the answers queue.
		n1 := len(g.ss.given("a"))
		g.called("a", "prev", "c1", 1)
		g.notice("a", "prev", session.Notice{Kind: session.NoticeTurnStart})
		g.notice("a", "prev", session.Notice{Kind: session.NoticeMessage, Text: "done prev"})
		holdStarted := make(chan struct{})
		release := make(chan struct{})
		g.r.answers.add("a", func() {
			close(holdStarted)
			<-release
		})
		<-holdStarted
		g.notice("a", "prev", session.Notice{Kind: session.NoticeTurnEnd})
		g.called("a", "nextQ", "c1", 2)
		g.notice("a", "nextQ", session.Notice{Kind: session.NoticeQuota, Resets: time.Now().Add(10 * time.Minute).UnixMilli()})
		close(release)
		synctest.Wait()
		l, _ = g.r.ledger.SessionLedger("a")
		foundNext := false
		for b := l.Back; b != nil; b = b.Next {
			if b.Turn == "nextQ" && b.Seq == 2 {
				foundNext = true
			}
		}
		if !foundNext {
			t.Fatalf("delayed prev turn end canceled higher-seq quota wait nextQ: %+v", l.Back)
		}
		// Seq 0 present in chs clears a seq 0 wait while keeping higher-seq waits (seq 2).
		l.Back = &ledger.Back{Channel: "c1", Seq: 0, Turn: "z0", ResumeInput: "ri-z0", At: time.Now().Add(45 * time.Minute).UnixMilli(), Next: l.Back}
		if err := g.r.ledger.PutSessionLedger("a", l); err != nil {
			t.Fatal(err)
		}
		g.r.clearQuotaBacks("a", "turn0", map[string]int64{"c1": 0})
		l, _ = g.r.ledger.SessionLedger("a")
		foundNext = false
		for b := l.Back; b != nil; b = b.Next {
			if b.Turn == "z0" {
				t.Fatalf("seq 0 wait was not cleared by chs[c1]=0")
			}
			if b.Turn == "nextQ" {
				foundNext = true
			}
		}
		if !foundNext {
			t.Fatalf("chs[c1]=0 cleared higher-seq wait nextQ")
		}
		time.Sleep(12 * time.Minute)
		synctest.Wait()
		if got := g.ss.given("a"); len(got) != n1+1 || !strings.Contains(got[n1].text, "room c1") {
			t.Fatalf("expected nextQ (c1) to wake once after prev turn finished, got %+v", got[n1:])
		}
	})
}

// Timing 5, a restart: a call from before it whose turn the restart cut short (its process gone,
// nothing said) is not closed as unanswered; its agent is woken to go on there.
func TestResumedAfterRestart(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a", "b")
	g.withFacts("a", "b")
	g.called("a", "t1", "c1", 1)
	g.called("b", "t2", "c1", 1)
	g.ss.mu.Lock()
	g.ss.states["a"].Live = false
	g.ss.states["b"].Live = true // its process kept by its holder: its turn ended meanwhile
	g.ss.mu.Unlock()
	// The next process.
	facts, ledger := g.r.facts, g.r.ledger
	g.r.Close()
	g.rt = route.New(g.st)
	g.r = New(Deps{Log: g.log, Sessions: g.ss, Route: g.rt, Store: g.st, Events: g.ev, Host: g.h, Facts: facts, Ledger: ledger, Logf: t.Logf})
	g.r.SettleMissed()
	g.wait("woken", func() bool { return len(g.ss.given("a")) > 0 })
	got := g.ss.given("a")[0]
	if !strings.Contains(got.text, "Iridium restarted") || !strings.Contains(got.text, "room c1") {
		t.Errorf("woken with:\n%s", got.text)
	}
	g.wait("b's call closed", func() bool { return len(g.rt.Open("b")) == 0 })
	if open := g.rt.Open("a"); len(open) != 1 || open[0].Seq != 1 || open[0].Input != got.input {
		t.Errorf("its call: %+v", open)
	}
	if len(g.ss.given("b")) != 0 {
		t.Errorf("b woken: %+v", g.ss.given("b"))
	}
}

// Who joined, left or was renamed comes among a channel's messages as <event>, by its doer; the
// rest of the events are not given; none is a message to be behind by (docs/inputs.md "事件").
// A greeting (Delivery.Greet) is asked in <iridium>, no message calling it, the join last.
func TestEventsGiven(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a", "b")
	g.call("c1", "a", "one")
	g.ev.Happened("c1", satori.User{ID: "n1/u1", Name: "Alice"}, "Alice 邀请 @c 加入了频道", "u1", &channel.Event{Type: "join", Member: "n1/agent:c", Nick: "c"})
	g.ev.Happened("c1", satori.User{ID: "n1/agent:b"}, "@b 改名为 @bee", "", &channel.Event{Type: "rename", Member: "n1/agent:b", Nick: "bee", From: "b"})
	g.ev.Happened("c1", satori.User{}, "定时 09:00 → @b", "", &channel.Event{Type: "cron", Member: "n1/agent:b", Nick: "b"})
	g.ev.Happened("c1", satori.User{ID: "n1/u1", Name: "Alice"}, "Alice 将 @c 移出了频道", "u1", &channel.Event{Type: "leave", Member: "n1/agent:c", Nick: "c"})
	got := g.call("c1", "a", "two")
	for _, want := range []string{
		`<event id="2" type="join" by="Alice"><at name="c"/> joined</event>`,
		`<event id="3" type="rename" by="b">b is now <at name="bee"/></event>`,
		`<event id="5" type="leave" by="Alice">c left</event>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("without %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `id="4"`) || strings.Contains(got, "定时") {
		t.Errorf("a time's line given:\n%s", got)
	}
	// The greeting: in <iridium>, by whom; the join last of the channel's words.
	g.session("d", 0)
	if _, err := g.log.Join("c1", "d", nil, "d", false); err != nil {
		t.Fatal(err)
	}
	seq := g.ev.Happened("c1", satori.User{ID: "n1/u1", Name: "Alice"}, "Alice 邀请 @d 加入了频道", "u1", &channel.Event{Type: "join", Member: "n1/agent:d", Nick: "d"})
	if _, err := g.r.Deliver(context.Background(), Delivery{Channel: "c1", To: "d", Seq: seq, Greet: true, By: "Alice", From: FromIridium}); err != nil {
		t.Fatal(err)
	}
	given := g.last("d")
	if !strings.HasPrefix(given, "<iridium>\nAlice invited you to this channel: greet everyone in a sentence or two, saying who you are.\n</iridium>") ||
		!strings.HasSuffix(given, fmt.Sprintf(`<event id="%d" type="join" by="Alice"><at name="d"/> joined</event>`+"\n</channel>", seq)) ||
		strings.Contains(strings.ToLower(given), `name="iridium"`) || strings.Contains(given, "<todo>name this channel") {
		t.Errorf("the greeting:\n%s", given)
	}
}

// A file given whole to an agent another Iridium runs is put where it runs (sessions.PutFile) and
// named by its path there; one that does not go is named with why, never by its path here.
func TestFarFiles(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a")
	g.h.far = map[string]bool{"a": true}
	here, there := t.TempDir(), t.TempDir()
	p := filepath.Join(here, "X.pdf")
	data := []byte("%PDF-1.4 not really")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	g.ss.upload = func(id, name string, b []byte) (api.FileRef, error) {
		at := filepath.Join(there, id+"-"+name)
		return api.FileRef{Name: name, Path: at}, os.WriteFile(at, b, 0o600)
	}
	send := func(words string) string {
		t.Helper()
		n := len(g.ss.given("a"))
		post := person("c1", "@a "+words)
		post.Given += "\n\n" + assemble.Attachment(p)
		post.Files = []api.FileRef{{Name: "X.pdf", Path: p}}
		if _, err := g.r.Post(context.Background(), post); err != nil {
			t.Fatal(err)
		}
		g.wait("given", func() bool { return len(g.ss.given("a")) > n })
		return g.last("a")
	}
	got := send("read this")
	at := filepath.Join(there, "a-X.pdf")
	if b, err := os.ReadFile(at); err != nil || !bytes.Equal(b, data) {
		t.Fatalf("there: %q %v", b, err)
	}
	if !strings.Contains(got, assemble.Attachment(at)) || strings.Contains(got, here) {
		t.Errorf("given:\n%s", got)
	}
	// That Iridium too old to take it: its name, and why.
	g.ss.upload = func(string, string, []byte) (api.FileRef, error) {
		return api.FileRef{}, fmt.Errorf("%w (no UploadPart)", sessions.ErrOlder)
	}
	got = send("and again")
	if !strings.Contains(got, assemble.AttachmentNot("X.pdf", "本机 Iridium 版本过旧")) || strings.Contains(got, here) {
		t.Errorf("given, none put there:\n%s", got)
	}
}

// A running session whose ledger predates cwd tracking learns its baseline
// silently. Only a subsequent move belongs in the input.
func TestCwdFromOldLedger(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a")
	f := g.withFacts("a")
	g.call("c1", "a", "before upgrade")
	call := func(dir, words string) string {
		g.r.Lock("a")() // wait for the preceding input's ledger
		s := f.self["a"]
		s.Self.Dir = dir
		f.self["a"] = s
		return g.call("c1", "a", words)
	}
	if got := call("/project", "first after upgrade"); strings.Contains(got, `<changed cwd=`) {
		t.Fatalf("unexpected cwd notice on upgrade: %s", got)
	}
	if got := call("/next", "after move"); strings.Count(got, `<changed cwd="/next"/>`) != 1 {
		t.Fatalf("expected one cwd notice after move: %s", got)
	}
	if got := call("/next", "same directory"); strings.Contains(got, `<changed cwd=`) {
		t.Fatalf("repeated cwd notice: %s", got)
	}
}

// A release changed the system prompt (docs/inputs.md "账"): an agent whose process holds an
// older base system prompt (running on, or resumed by a driver that keeps its first: Kept) is given
// the instructions whole as they are now, once, and again after a compaction (along with <role> if
// the persona changed since process start); one whose process started anew reads the current system
// prompt: nothing, and after a compaction no instructions, only where its words go.
func TestPromptChanged(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a")
	f := g.withFacts("a")
	g.call("c1", "a", "one")
	behind := func() {
		g.r.Lock("a")()
		l, ok := g.r.ledger.SessionLedger("a")
		if !ok {
			t.Fatal("missing session ledger")
		}
		l.BaseSystem = "older-sys"
		l.ToldUpdate = "older-upd"
		if err := g.r.ledger.PutSessionLedger("a", l); err != nil {
			t.Fatal(err)
		}
	}
	told := func(got, reason string) bool {
		return strings.Contains(got, `<update reason="`+reason+`">`) && strings.Contains(got, "\n</update>\n") && strings.Contains(got, "\n<rules>\n")
	}
	// Running on with outdated base prompt.
	behind()
	if got := g.call("c1", "a", "two"); !told(got, "updated") {
		t.Errorf("running on:\n%s", got)
	}
	if got := g.call("c1", "a", "three"); strings.Contains(got, "<iridium>") {
		t.Errorf("told twice:\n%s", got)
	}
	// Started anew, its system prompt read again (Claude, pi, dsh).
	behind()
	g.notice("a", "", session.Notice{Kind: session.NoticeStarted})
	if got := g.call("c1", "a", "four"); strings.Contains(got, "<update ") {
		t.Errorf("started anew:\n%s", got)
	}
	g.notice("a", "", session.Notice{Kind: session.NoticeCompacted})
	if got := g.call("c1", "a", "four, compacted"); strings.Contains(got, "<rules>") || strings.Contains(got, `<update reason="compacted">`) != f.self["a"].Self.IR {
		t.Errorf("started anew, compacted:\n%s", got)
	}
	// Resumed keeping its first (Codex, agy): still gets <update reason="updated">.
	behind()
	g.notice("a", "", session.Notice{Kind: session.NoticeStarted, Kept: true})
	if got := g.call("c1", "a", "five"); !told(got, "updated") {
		t.Errorf("kept:\n%s", got)
	}
	// A compaction takes what it was given since its first prompt: the instructions, and an
	// edited persona, are given again.
	s := f.self["a"]
	s.Self.Persona = "strict reviewer"
	f.self["a"] = s
	g.call("c1", "a", "six") // persona change delivered once
	g.notice("a", "", session.Notice{Kind: session.NoticeCompacted})
	if got := g.call("c1", "a", "seven"); !told(got, "compacted") || !strings.Contains(got, "<role>\nstrict reviewer\n</role>") {
		t.Errorf("after compaction:\n%s", got)
	}
	if got := g.call("c1", "a", "eight"); strings.Contains(got, "<update ") {
		t.Errorf("compacted update repeated:\n%s", got)
	}
}

// The computers of the person a turn is for (kumo, 2026-12-08): told at that person's first input,
// not again while they are as told; again after a compaction and where they changed; each person
// their own, kept apart; none for an input of no one's.
func TestComputersTold(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a")
	f := g.withFacts("a")
	f.comps["u1"], f.comps["u2"] = []assemble.Computer{{Name: "mac", OS: "darwin"}}, nil
	const mine = "u1's Lite Bash: mac (macOS)"
	if got := g.call("c1", "a", "one"); !strings.HasPrefix(got, "<iridium>\n"+mine+"\n</iridium>") {
		t.Fatalf("first:\n%s", got)
	}
	if got := g.call("c1", "a", "two"); strings.Contains(got, "Lite Bash") {
		t.Errorf("told twice:\n%s", got)
	}
	// Another person's call: theirs (none); the first one's not again after it.
	by := func(login, words string) string {
		t.Helper()
		n := len(g.ss.given("a"))
		p := person("c1", "@a "+words)
		p.Member, p.By, p.Origin = "n1/"+login, "n1/"+login, web(login)
		if _, err := g.r.Post(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		g.wait("given", func() bool { return len(g.ss.given("a")) > n })
		return g.last("a")
	}
	if got := by("u2", "three"); strings.Contains(got, "Lite Bash") || strings.Contains(got, mine) {
		t.Errorf("another person with no computers should omit computers line:\n%s", got)
	}
	if got := g.call("c1", "a", "four"); strings.Contains(got, "Lite Bash") {
		t.Errorf("the first person again:\n%s", got)
	}
	// Changed (one joined, one went offline): told again, as they are.
	f.comps["u1"] = []assemble.Computer{{Name: "mac", OS: "darwin", Offline: true}, {Name: "win", OS: "windows"}}
	if got := g.call("c1", "a", "five"); !strings.Contains(got, "u1's Lite Bash: mac (macOS, not connected), win (Windows)") {
		t.Errorf("changed:\n%s", got)
	}
	// Compacted: told again at the next input of each person's (omitted when none).
	g.notice("a", "", session.Notice{Kind: session.NoticeCompacted})
	if got := g.call("c1", "a", "six"); !strings.Contains(got, "u1's Lite Bash: mac") {
		t.Errorf("after compaction:\n%s", got)
	}
	if got := by("u2", "seven"); strings.Contains(got, "Lite Bash") {
		t.Errorf("after compaction, another person with no computers:\n%s", got)
	}
	if got := g.call("c1", "a", "eight"); strings.Contains(got, "Lite Bash") {
		t.Errorf("told twice after compaction:\n%s", got)
	}
	// No one's (a subscription's, a script's words): none.
	n := len(g.ss.given("a"))
	if _, err := g.r.Deliver(context.Background(), Delivery{Channel: "c1", To: "a", Seq: 1, Said: "tick", Own: true, From: FromIridium}); err != nil {
		t.Fatal(err)
	}
	g.wait("given", func() bool { return len(g.ss.given("a")) > n })
	if got := g.last("a"); strings.Contains(got, "Lite Bash") {
		t.Errorf("no one's:\n%s", got)
	}
	// Joining a turn going on that stays u1's (as ir sh acts in it): u1's computers, as told
	// already; not u2's, which the turn cannot use.
	g.h.mu.Lock()
	g.h.turns = map[string]gate.Identity{"a": web("u1")}
	g.h.mu.Unlock()
	f.comps["u2"] = []assemble.Computer{{Name: "pc", OS: "linux"}}
	if got := by("u2", "nine"); strings.Contains(got, "Lite Bash") {
		t.Errorf("joining u1's turn:\n%s", got)
	}
	f.comps["u1"] = []assemble.Computer{{Name: "mac", OS: "darwin"}}
	if got := by("u2", "ten"); !strings.Contains(got, "u1's Lite Bash: mac (macOS)") || strings.Contains(got, "pc") {
		t.Errorf("joining u1's turn, u1's changed:\n%s", got)
	}
}

func TestAuthorPlatformInChannelWords(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a", "b")
	self := g.st.Node()
	const farNode = "mtpequv7ss2tfzzv"
	// Set friendly names via fakeHost? fakeHost.EndpointName returns id by default, which is still
	// distinct and deterministic; a Bot (<self>/bot:<id>) is of this node, as its people are.
	localPerson := ident.PersonOf(self, "kumo")
	linkPerson := ident.PersonOf(farNode, "kumo2")
	botUser := ident.PersonOf(self, "bot:u42")

	seq1, _ := g.ev.Input("c1", "i1", "local hello", satori.User{ID: localPerson, Name: "kumo"}, "")
	_ = seq1
	g.ev.Input("c1", "i2", "link hello", satori.User{ID: linkPerson, Name: "kumo"}, "")
	g.ev.Input("c1", "i3", "bot hello", satori.User{ID: botUser, Name: "alice"}, "")
	g.ev.Said("c1", "b", "agent hello", "", channel.Data{Final: true})

	// Deliver a calling message from the Link speaker so both history and Calling are checked.
	callSeq, _ := g.ev.Input("c1", "i4", "@a ping from link", satori.User{ID: linkPerson, Name: "kumo"}, "")
	n := len(g.ss.given("a"))
	if _, err := g.r.Deliver(context.Background(), Delivery{
		Channel: "c1", To: "a", Seq: callSeq, Said: "@a ping from link", From: linkPerson,
	}); err != nil {
		t.Fatal(err)
	}
	g.wait("delivered", func() bool { return len(g.ss.given("a")) > n })
	got := g.last("a")
	if !strings.Contains(got, `<author name="kumo" id="`+localPerson+`"/>local hello`) {
		t.Errorf("local person should have inline id on first message and no platform:\n%s", got)
	}
	if !strings.Contains(got, `<author name="b"/>agent hello`) {
		t.Errorf("local agent should not have platform or inline id:\n%s", got)
	}
	if !strings.Contains(got, `<author name="kumo" platform="`+farNode+`" id="`+linkPerson+`"/>link hello`) {
		t.Errorf("link person in history missing platform or inline id:\n%s", got)
	}
	if !strings.Contains(got, `<author name="alice" id="`+botUser+`"/>bot hello`) {
		t.Errorf("a Bot of this node should have its id and no platform:\n%s", got)
	}
	if !strings.Contains(got, `<author name="kumo" platform="`+farNode+`"/>`) || !strings.Contains(got, `ping from link`) || strings.Contains(got, `<author name="kumo" platform="`+farNode+`" id="`+linkPerson+`"/><at`) {
		t.Errorf("link calling message should keep platform and omit duplicate id:\n%s", got)
	}
}

func TestTurnStatusTagsAndToolEnforcement(t *testing.T) {
	g := newRig(t)
	g.r.RequireTurnMark = true
	g.channel("c1", 0, "a")
	takeLast := func(turn string) {
		gs := g.ss.given("a")
		g.notice("a", turn, session.Notice{Kind: session.NoticeTaken, Text: gs[len(gs)-1].input})
	}

	// 1) Pure text turn without tools and without status tag: passes without nudge.
	g.call("c1", "a", "hello")
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
	takeLast("t1")
	g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: "hi there"})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnEnd})
	g.r.Settled(patience)
	if len(g.ss.given("a")) != 1 {
		t.Fatalf("no-tool turn should not be nudged, got %d inputs", len(g.ss.given("a")))
	}

	// 2) Turn with inline <at ... wait="..."/> + <button> strips tags and stores Wait & Buttons.
	g.call("c1", "a", "work")
	g.notice("a", "t2", session.Notice{Kind: session.NoticeTurnStart})
	takeLast("t2")
	g.notice("a", "t2", session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	g.notice("a", "t2", session.Notice{Kind: session.NoticeMessage, Text: "Need your pick.\n<button type=\"send\" text=\"选方案 A\">方案 A</button>\n<at name=\"kumo\" wait=\"选方案\"/>"})
	g.notice("a", "t2", session.Notice{Kind: session.NoticeTurnEnd})
	g.r.Settled(patience)
	msgs, _ := g.log.List("c1", 0, -1, 10)
	last := msgs[len(msgs)-1]
	if last.Text != "Need your pick." {
		t.Fatalf("status tag not stripped: %q", last.Text)
	}
	if last.D.Wait == nil || last.D.Wait.Text != "选方案" {
		t.Fatalf("wait note not stored: %+v", last.D.Wait)
	}
	if len(last.D.Buttons) != 1 || last.D.Buttons[0].Type != "send" || last.D.Buttons[0].Label != "方案 A" || last.D.Buttons[0].Text != "选方案 A" {
		t.Fatalf("buttons not stored: %+v", last.D.Buttons)
	}
	g.h.mu.Lock()
	gotStatuses := slices.Clone(g.h.statuses)
	g.h.mu.Unlock()
	if len(gotStatuses) != 1 || gotStatuses[0] != "c1|a|选方案|kumo" {
		t.Fatalf("statuses: %v", gotStatuses)
	}
	if len(g.ss.given("a")) != 2 {
		t.Fatalf("marked tool turn should not be nudged, got %d inputs", len(g.ss.given("a")))
	}

	// 3) Tool turn without status tag nudges once; replying with pure <iridium:done/> stays silent.
	g.call("c1", "a", "run task")
	g.notice("a", "t3", session.Notice{Kind: session.NoticeTurnStart})
	takeLast("t3")
	g.notice("a", "t3", session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	g.notice("a", "t3", session.Notice{Kind: session.NoticeMessage, Text: "Ran command."})
	g.notice("a", "t3", session.Notice{Kind: session.NoticeTurnEnd})
	g.wait("mark nudge sent", func() bool { return len(g.ss.given("a")) >= 4 })
	if !strings.Contains(g.last("a"), "<iridium:done/>") {
		t.Fatalf("nudge should ask for XML status tag:\n%s", g.last("a"))
	}
	beforeCount := len(func() []channel.Message { ms, _ := g.log.List("c1", 0, -1, 20); return ms }())
	g.notice("a", "t4", session.Notice{Kind: session.NoticeTurnStart})
	takeLast("t4")
	g.notice("a", "t4", session.Notice{Kind: session.NoticeMessage, Text: "<iridium:done/>"})
	g.notice("a", "t4", session.Notice{Kind: session.NoticeTurnEnd})
	g.r.Settled(patience)
	afterMsgs, _ := g.log.List("c1", 0, -1, 20)
	if len(afterMsgs) != beforeCount {
		t.Fatalf("pure <iridium:done/> should not post a channel message, got %q", afterMsgs[len(afterMsgs)-1].Text)
	}
	g.h.mu.Lock()
	gotStatuses = slices.Clone(g.h.statuses)
	g.h.mu.Unlock()
	if len(gotStatuses) != 2 || gotStatuses[1] != "c1|a||" {
		t.Fatalf("statuses after done: %v", gotStatuses)
	}
}

// A tool turn that ends in <iridium:working/> (its background work goes on) is marked: no nudge,
// the tag stripped.
func TestTurnStatusWorking(t *testing.T) {
	g := newRig(t)
	g.r.RequireTurnMark = true
	g.channel("c1", 0, "a")
	g.call("c1", "a", "build it")
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
	gs := g.ss.given("a")
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTaken, Text: gs[len(gs)-1].input})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Agent"})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: "Two subagents are on it.\n<iridium:working/>"})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnEnd})
	g.r.Settled(patience)
	msgs, _ := g.log.List("c1", 0, -1, 10)
	if last := msgs[len(msgs)-1]; last.Text != "Two subagents are on it." {
		t.Fatalf("working tag not stripped: %q", last.Text)
	}
	if n := len(g.ss.given("a")); n != 1 {
		t.Fatalf("a working turn should not be nudged, got %d inputs", n)
	}
	// Its lamp stays lit for c1 past the turn (Host.GoesOn).
	if on := g.h.goingOn("a"); on != "c1" {
		t.Fatalf("goes on in %q, want c1", on)
	}
}

// The lamp a working turn left lit goes out as the agent's next turn ends otherwise: plain
// words, or done.
func TestTurnStatusWorkingEnds(t *testing.T) {
	for _, tc := range []struct{ name, text string }{{"plain", "All done."}, {"done", "All done.\n<iridium:done/>"}} {
		t.Run(tc.name, func(t *testing.T) {
			g := newRig(t)
			g.channel("c1", 0, "a")
			g.call("c1", "a", "build it")
			g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
			gs := g.ss.given("a")
			g.notice("a", "t1", session.Notice{Kind: session.NoticeTaken, Text: gs[len(gs)-1].input})
			g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: "On it.\n<iridium:working/>"})
			g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnEnd})
			g.r.Settled(patience)
			if on := g.h.goingOn("a"); on != "c1" {
				t.Fatalf("after working: %q, want c1", on)
			}
			// Its own turn, as its background work ends.
			g.notice("a", "t2", session.Notice{Kind: session.NoticeTurnStart})
			if on := g.h.goingOn("a"); on != "c1" {
				t.Fatalf("a turn begun: %q, want c1 still", on)
			}
			g.notice("a", "t2", session.Notice{Kind: session.NoticeMessage, Text: tc.text})
			g.notice("a", "t2", session.Notice{Kind: session.NoticeTurnEnd})
			g.r.Settled(patience)
			if on := g.h.goingOn("a"); on != "" {
				t.Fatalf("after %s: %q, want none", tc.name, on)
			}
		})
	}
}
