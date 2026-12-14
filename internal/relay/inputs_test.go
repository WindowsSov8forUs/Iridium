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
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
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

// AgentColors are the colours of ch's agents in self.
func (f facts) AgentColors(ch string) (map[string]string, bool) {
	out := map[string]string{}
	for _, m := range f.r.agentMembers(ch) {
		id := strings.TrimPrefix(m.ID, "n1/agent:")
		if c := f.self[id].Color; c != "" {
			out[id] = c
		}
	}
	return out, true
}

// withFacts gives the rig's relay facts of sessions ids, each by its id as its name, blue, its
// process running (one that is not starts with its system prompt as it is now: nothing to tell).
func (g *rig) withFacts(ids ...string) facts {
	f := facts{logFacts: logFacts{g.r}, self: map[string]SessionFacts{}, comps: map[string][]assemble.Computer{}}
	g.ss.mu.Lock()
	defer g.ss.mu.Unlock()
	for _, id := range ids {
		f.self[id] = SessionFacts{Self: assemble.Self{Session: id, Name: id, IR: true}, Model: "m", Color: "blue"}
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

// Compacted, or its process started anew: the channel's words are given whole again.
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
	// A process started since (however late that is told): its number is not the ledger's.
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
	if got := g.call("c1", "a", "six"); !strings.Contains(got, "<members>") {
		t.Errorf("after a restart:\n%s", got)
	}
}

// Its colour (docs/inputs.md "账"): a person's change told once, as a rename is, however it
// started meanwhile (no system prompt gives it); taken off, told so; its own not told back; none
// told where its ledger is of before agents had one.
func TestColorChanged(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a")
	f := g.withFacts("a")
	g.call("c1", "a", "one")
	color := func(c string) {
		s := f.self["a"]
		s.Color = c
		f.self["a"] = s
	}
	color("green")
	if got := g.call("c1", "a", "two"); !strings.Contains(got, "<iridium>\n<changed reason=\"a person coloured you green\"></changed>\n</iridium>") {
		t.Errorf("coloured:\n%s", got)
	}
	if got := g.call("c1", "a", "three"); strings.Contains(got, "<iridium>") {
		t.Errorf("told twice:\n%s", got)
	}
	// Taken off while it was not running: told all the same.
	color("")
	g.ss.mu.Lock()
	g.ss.states["a"].Live = false
	g.ss.mu.Unlock()
	if got := g.call("c1", "a", "four"); !strings.Contains(got, `<changed reason="a person took your colour; you have none"></changed>`) {
		t.Errorf("taken off:\n%s", got)
	}
	g.ss.mu.Lock()
	g.ss.states["a"].Live = true
	g.ss.mu.Unlock()
	// Its own: not told back.
	color("purple")
	g.r.Lock("a")() // the last call's ledger kept
	g.r.Own("a", "color")
	if got := g.call("c1", "a", "five"); strings.Contains(got, "<changed") {
		t.Errorf("told its own colour:\n%s", got)
	}
	// A ledger of before colours were (none kept): no change told, the colour kept from then on.
	g.r.Lock("a")()
	l, _ := g.r.ledger.SessionLedger("a")
	l.Color = nil
	if err := g.r.ledger.PutSessionLedger("a", l); err != nil {
		t.Fatal(err)
	}
	color("red")
	if got := g.call("c1", "a", "six"); strings.Contains(got, "<changed") {
		t.Errorf("an old ledger told a change:\n%s", got)
	}
	g.r.Lock("a")()
	if l, _ := g.r.ledger.SessionLedger("a"); l.Color == nil || *l.Color != "red" {
		t.Errorf("kept: %v", l.Color)
	}
	color("orange")
	if got := g.call("c1", "a", "seven"); !strings.Contains(got, `<changed reason="a person coloured you orange">`) {
		t.Errorf("after it:\n%s", got)
	}
}

// Mentions (docs/inputs.md "@"): an agent writes <at name/> or Satori's <at id/>, either calls;
// kept as <at id name/>; given as <at name/>. One naming no member is refused with the names there; an
// agent's plain "@b" calls no one, and it is told so with its next input.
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
	for i, text := range []string{`<at name="b"/> by name`, `<at id="n1/agent:b"/> by id`} {
		if err := send(text); err != nil {
			t.Fatal(err)
		}
		g.wait("b given it", func() bool { return len(g.ss.given("b")) > i })
		if got := g.last("b"); !strings.Contains(got, `<author name="a"/><at name="b"/> by`) {
			t.Errorf("given to b:\n%s", got)
		}
	}
	ms, err := g.log.List("c1", 0, -1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) < 1 || !strings.HasPrefix(ms[0].Text, `<at id="n1/agent:b" name="b"/> by name`) {
		t.Errorf("kept as: %+v", ms)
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
	if _, err := g.r.Post(context.Background(), p); !errors.Is(err, ErrNoMention) || !strings.Contains(err.Error(), "n1/agent:d") || !strings.Contains(err.Error(), "n1/agent:e") || !strings.Contains(err.Error(), `platform="east"`) {
		t.Errorf("one name, two members: %v", err)
	}
	// A platform selects a single member for both a message and a command.
	for _, tc := range []struct{ platform, want string }{{"east", "e"}, {"", "d"}, {"west", ""}} {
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
		g.wait("named agent received the message", func() bool { return len(g.ss.given(tc.want)) > 0 })
		if to, _, ok := g.r.Command("c2", at+" /clear", true); !ok || to != tc.want {
			t.Errorf("command for %q: %q, %v", tc.platform, to, ok)
		}
	}
	if d, e := len(g.ss.given("d")), len(g.ss.given("e")); d != 1 || e != 1 {
		t.Errorf("named agents got %d and %d messages", d, e)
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
	s.Self.Persona, s.Color = "a reviewer", ""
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
	if !strings.Contains(got, `<update reason="compacted">`) || !strings.Contains(got, "work channel room node-l1/c8;") || !strings.Contains(got, "<iridium:done/>") || !strings.Contains(got, "To post in room node-l1/c9: message.create channel_id=c9\n") {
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
// with a call of the same message, so that what it says goes there; let go on before, it is not.
func TestQuotaBack(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a")
	g.withFacts("a")
	was := QuotaMargin
	QuotaMargin = 0
	t.Cleanup(func() { QuotaMargin = was })
	refused := func(turn string, resets int64) {
		g.called("a", turn, "c1", 1)
		g.notice("a", turn, session.Notice{Kind: session.NoticeTurnStart})
		g.notice("a", turn, session.Notice{Kind: session.NoticeQuota, Resets: resets})
		g.notice("a", turn, session.Notice{Kind: session.NoticeTurnEnd, Failed: "You've hit your limit"})
	}
	refused("t1", time.Now().Add(100*time.Millisecond).UnixMilli())
	g.wait("woken", func() bool { return len(g.ss.given("a")) > 0 })
	got := g.ss.given("a")[0]
	if !strings.HasPrefix(got.text, "<iridium>\n") || !strings.Contains(got.text, "quota is back") || !strings.Contains(got.text, "room c1") {
		t.Errorf("woken with:\n%s", got.text)
	}
	if open := g.rt.Open("a"); len(open) != 1 || open[0].Channel != "c1" || open[0].Seq != 1 || open[0].Input != got.input {
		t.Errorf("its call: %+v", open)
	}
	if l, _ := g.r.ledger.SessionLedger("a"); l.Back != nil {
		t.Errorf("still waits: %+v", l.Back)
	}

	// Let go on before it is back: nothing waits.
	refused("t2", time.Now().Add(300*time.Millisecond).UnixMilli())
	g.notice("a", "t3", session.Notice{Kind: session.NoticeQuota, Resets: -1})
	n := len(g.ss.given("a"))
	time.Sleep(500 * time.Millisecond)
	if len(g.ss.given("a")) != n {
		t.Errorf("woken though let go on: %+v", g.ss.given("a")[n:])
	}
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
// older base system prompt (running on, or resumed by a driver that keeps its first: Kept) gets
// the compact <update reason="updated"> digest once; one whose process started anew reads the
// current system prompt and gets nothing; after compaction, <update reason="compacted"> is
// re-injected (along with <role> if the persona changed since process start).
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
		return strings.Contains(got, `<update reason="`+reason+`">`) && strings.Contains(got, "\n</update>\n") && strings.Contains(got, "<iridium:done/>")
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
	// Resumed keeping its first (Codex, agy): still gets <update reason="updated">.
	behind()
	g.notice("a", "", session.Notice{Kind: session.NoticeStarted, Kept: true})
	if got := g.call("c1", "a", "five"); !told(got, "updated") {
		t.Errorf("kept:\n%s", got)
	}
	// After compaction: <update reason="compacted"> is re-injected even though ToldUpdate was
	// already current; an edited persona on a Kept session is also restored.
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
	const mine = "u1's computers: mac (macOS)"
	if got := g.call("c1", "a", "one"); !strings.HasPrefix(got, "<iridium>\n"+mine+"\n</iridium>") {
		t.Fatalf("first:\n%s", got)
	}
	if got := g.call("c1", "a", "two"); strings.Contains(got, "computers") {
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
	if got := by("u2", "three"); strings.Contains(got, "computer") || strings.Contains(got, mine) {
		t.Errorf("another person with no computers should omit computers line:\n%s", got)
	}
	if got := g.call("c1", "a", "four"); strings.Contains(got, "computers") {
		t.Errorf("the first person again:\n%s", got)
	}
	// Changed (one joined, one went offline): told again, as they are.
	f.comps["u1"] = []assemble.Computer{{Name: "mac", OS: "darwin", Offline: true}, {Name: "win", OS: "windows"}}
	if got := g.call("c1", "a", "five"); !strings.Contains(got, "u1's computers: mac (macOS, not connected), win (Windows)") {
		t.Errorf("changed:\n%s", got)
	}
	// Compacted: told again at the next input of each person's (omitted when none).
	g.notice("a", "", session.Notice{Kind: session.NoticeCompacted})
	if got := g.call("c1", "a", "six"); !strings.Contains(got, "u1's computers: mac") {
		t.Errorf("after compaction:\n%s", got)
	}
	if got := by("u2", "seven"); strings.Contains(got, "computer") {
		t.Errorf("after compaction, another person with no computers:\n%s", got)
	}
	if got := g.call("c1", "a", "eight"); strings.Contains(got, "computers") {
		t.Errorf("told twice after compaction:\n%s", got)
	}
	// No one's (a subscription's, a script's words): none.
	n := len(g.ss.given("a"))
	if _, err := g.r.Deliver(context.Background(), Delivery{Channel: "c1", To: "a", Seq: 1, Said: "tick", Own: true, From: FromIridium}); err != nil {
		t.Fatal(err)
	}
	g.wait("given", func() bool { return len(g.ss.given("a")) > n })
	if got := g.last("a"); strings.Contains(got, "computer") {
		t.Errorf("no one's:\n%s", got)
	}
	// Joining a turn going on that stays u1's (as ir sh acts in it): u1's computers, as told
	// already; not u2's, which the turn cannot use.
	g.h.mu.Lock()
	g.h.turns = map[string]gate.Identity{"a": web("u1")}
	g.h.mu.Unlock()
	f.comps["u2"] = []assemble.Computer{{Name: "pc", OS: "linux"}}
	if got := by("u2", "nine"); strings.Contains(got, "computer") {
		t.Errorf("joining u1's turn:\n%s", got)
	}
	f.comps["u1"] = []assemble.Computer{{Name: "mac", OS: "darwin"}}
	if got := by("u2", "ten"); !strings.Contains(got, "u1's computers: mac (macOS)") || strings.Contains(got, "pc") {
		t.Errorf("joining u1's turn, u1's changed:\n%s", got)
	}
}

func TestAuthorPlatformInChannelWords(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a", "b")
	self := g.st.Node()
	const farNode = "mtpequv7ss2tfzzv"
	// Set friendly names via fakeHost? fakeHost.EndpointName returns id by default, which is still
	// distinct and deterministic; test both Link (<otherNode>/<login>) and Bot (<self>/<bot>/<login>).
	localPerson := ident.PersonOf(self, "kumo")
	linkPerson := ident.PersonOf(farNode, "kumo2")
	botUser := ident.BotOf(self, "qqbot", "u42")

	seq1 := g.ev.Input("c1", "i1", "local hello", satori.User{ID: localPerson, Name: "kumo"}, "")
	_ = seq1
	g.ev.Input("c1", "i2", "link hello", satori.User{ID: linkPerson, Name: "kumo"}, "")
	g.ev.Input("c1", "i3", "bot hello", satori.User{ID: botUser, Name: "alice"}, "")
	g.ev.Said("c1", "b", "agent hello", "", channel.Data{Final: true})

	// Deliver a calling message from the Link speaker so both history and Calling are checked.
	callSeq := g.ev.Input("c1", "i4", "@a ping from link", satori.User{ID: linkPerson, Name: "kumo"}, "")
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
	if !strings.Contains(got, `<author name="alice" platform="qqbot" id="`+botUser+`"/>bot hello`) {
		t.Errorf("bot speaker missing platform or inline id:\n%s", got)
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
	g.r.Settled(2 * time.Second)
	if len(g.ss.given("a")) != 1 {
		t.Fatalf("no-tool turn should not be nudged, got %d inputs", len(g.ss.given("a")))
	}

	// 2) Turn with inline <iridium:need> strips tag from channel message and records status.
	g.call("c1", "a", "work")
	g.notice("a", "t2", session.Notice{Kind: session.NoticeTurnStart})
	takeLast("t2")
	g.notice("a", "t2", session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	g.notice("a", "t2", session.Notice{Kind: session.NoticeMessage, Text: "Need your pick.\n<iridium:need to=\"kumo\">选方案</iridium:need>"})
	g.notice("a", "t2", session.Notice{Kind: session.NoticeTurnEnd})
	g.r.Settled(2 * time.Second)
	msgs, _ := g.log.List("c1", 0, -1, 10)
	last := msgs[len(msgs)-1]
	if last.Text != "Need your pick." {
		t.Fatalf("status tag not stripped: %q", last.Text)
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
	g.r.Settled(2 * time.Second)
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
