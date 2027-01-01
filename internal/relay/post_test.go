package relay

import (
	"slices"

	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/kumoSleeping/iridium/internal/deliver"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A person's words wake the agent they name, and only it: said in the channel, given to it as the
// channel's words (its plain "@a" as <at name="a"/>, the message last under its number) with the
// channel's call (session.Call), the call kept; the one not named is not given it.
func TestPostWakesNamed(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a", "b")
	out, err := g.r.Post(context.Background(), person("c1", "@a look"))
	if err != nil || out.Seq != 2 || !out.Said {
		t.Fatalf("post: %+v %v", out, err)
	}
	got := g.ss.given("a")
	if len(got) != 1 || got[0].call.Channel != "c1" || got[0].call.Seq != 2 || !strings.HasPrefix(got[0].text, `<channel id="c1"`) || !strings.HasSuffix(got[0].text, `<message id="2"><author name="u1"/><at name="a"/> look</message>`+"\n</channel>") {
		t.Fatalf("given to a: %+v", got)
	}
	if len(g.ss.given("b")) != 0 {
		t.Errorf("given to b too: %+v", g.ss.given("b"))
	}
	if c, ok := g.rt.WorkChannel("a"); ok || c.Channel != "" {
		// Not taken yet by a turn: no turn works on it.
		t.Errorf("working before a turn took it: %+v", c)
	}
	if calls, _ := g.st.OpenCalls(); len(calls) != 1 || calls[0].Session != "a" || calls[0].Channel != "c1" || calls[0].Seq != 2 {
		t.Errorf("the call kept: %+v", calls)
	}
	if m, _ := g.log.Get("c1", 2); m.Kind != channel.KindUser || m.Author != "n1/u1" {
		t.Errorf("said as: %+v", m)
	}
	g.wait("the scripts told", func() bool {
		g.h.mu.Lock()
		defer g.h.mu.Unlock()
		return len(g.h.heard) == 1 && g.h.heard[0] == "c1 2 n1/u1"
	})
}

// A message no agent could take is taken back: not said, and the refusal is the sender's.
func TestPostUndelivered(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a")
	g.ss.fail["a"] = errors.New("gone")
	if _, err := g.r.Post(context.Background(), person("c1", "@a hi")); err == nil {
		t.Fatal("no error")
	}
	if ms, _ := g.log.List("c1", 0, -1, 10); len(ms) != 0 {
		t.Errorf("still said: %+v", ms)
	}
	if calls, _ := g.st.OpenCalls(); len(calls) != 0 {
		t.Errorf("a call kept for what was not given: %+v", calls)
	}
}

// An agent speaking with ir is held to what it has seen: with too much unseen it is refused and
// given what it missed; its place moves past it.
func TestPostBehind(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a")
	for i := range BehindMax + 1 {
		if _, _, err := g.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: "c1", Author: "n1/u1", Name: "u1", Kind: channel.KindUser, Text: fmt.Sprintf("m%d", i)}}); err != nil {
			t.Fatal(err)
		}
	}
	p := person("c1", "hello")
	p.Session = "a"
	_, err := g.r.Post(context.Background(), p)
	var be *BehindError
	if !errors.As(err, &be) || !strings.Contains(be.Text, "m0") {
		t.Fatalf("not refused: %v", err)
	}
	if _, by := g.r.Agents("c1"); by["a"].Seen != int64(BehindMax+1) {
		t.Errorf("its place: %d", by["a"].Seen)
	}
	out, err := g.r.Post(context.Background(), p)
	if err != nil || out.Seq != int64(BehindMax+2) {
		t.Fatalf("after reading: %+v %v", out, err)
	}
	if m, _ := g.log.Get("c1", out.Seq); m.Kind != channel.KindSaid || m.Author != ident.AgentOf(g.st.Node(), "a") || !m.D.Sent {
		t.Errorf("said as: %+v", m)
	}
}

// Another agent's lines on its way do not weigh toward BehindMax: many of them do not refuse an
// agent's ir; as many replies do. They are given to it either way.
func TestPostBehindProgress(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a", "b")
	say := func(final bool, i int) {
		t.Helper()
		m := channel.Message{ChannelMessage: store.ChannelMessage{Channel: "c1", Author: ident.AgentOf(g.st.Node(), "b"), Kind: channel.KindSaid, Text: fmt.Sprintf("w%d", i)}}
		m.D.Session, m.D.Final = "b", final
		if _, _, err := g.log.Say(m); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3 * BehindMax {
		say(false, i)
	}
	p := person("c1", "hello")
	p.Session = "a"
	out, err := g.r.Post(context.Background(), p)
	if err != nil {
		t.Fatalf("refused for lines on the way: %v", err)
	}
	if !strings.Contains(out.Unseen, fmt.Sprintf("w%d<", 3*BehindMax-1)) {
		t.Errorf("not given them: %q", out.Unseen)
	}
	for i := range BehindMax + 1 {
		say(true, i)
	}
	var be *BehindError
	if _, err := g.r.Post(context.Background(), p); !errors.As(err, &be) {
		t.Fatalf("not refused for replies: %v", err)
	}
}

// An agent's last words in its turn are given to the agent its status tag names, whatever its wake
// list (passOn; docs/channels.md "唤醒"), under the sender's nick, with the text of its entry for
// the sender if it has one. An inline mention also wakes its target.
func TestSaidPassesOn(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a", "b", "c")
	g.withFacts("a", "b", "c")
	g.h.agents = map[string]bool{"b": true, "c": true}
	// b's entry for a has a note: given with a's words.
	on := []api.Trigger{{Message: &api.MessageTrigger{From: []string{testNode + "/agent:a"}}, Text: "take it"}}
	if _, err := g.log.Change("c1", testNode+"/agent:b", &on, nil); err != nil {
		t.Fatal(err)
	}
	g.called("a", "t1", "c1", 1)
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: "<at name=\"c\"/> your turn <at name=\"b\"/>\n<at name=\"b\" wait=\"your turn\"/>"})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnEnd})
	g.wait("b given a's words", func() bool { return len(g.ss.given("b")) == 1 })
	got := g.ss.given("b")[0]
	if got.call.Channel != "c1" || !strings.Contains(got.text, `<author name="a"/><at name="c"/> your turn`) || !strings.Contains(got.text, "[woken] take it") || got.call.From != session.From(api.SystemID, "@a") {
		t.Fatalf("given to b: %+v", got)
	}
	// The run counts it once Deliver finishes Chain.pass after SendAs returns.
	g.wait("b's place in the run", func() bool { return g.r.Chain.Of("c1", "b").Hop == 1 })
	g.wait("c named inline", func() bool { return len(g.ss.given("c")) == 1 })
	// c the target, not listing a: woken all the same, with no entry's text.
	g.called("a", "t2", "c1", 1)
	g.notice("a", "t2", session.Notice{Kind: session.NoticeTurnStart})
	g.notice("a", "t2", session.Notice{Kind: session.NoticeMessage, Text: "yours\n<at name=\"c\" wait=\"yours\"/>"})
	g.notice("a", "t2", session.Notice{Kind: session.NoticeTurnEnd})
	g.wait("c given a's words", func() bool { return len(g.ss.given("c")) == 2 })
	if got := g.ss.given("c")[1]; !strings.Contains(got.text, "yours") || strings.Contains(got.text, "[woken]") {
		t.Fatalf("given to c: %+v", got)
	}
}

// A progress mention starts work before the sender calls a tool or finishes.
// An echoed message must not dispatch twice. A new assignment still gets through.
func TestProgressMentionAndHandoff(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a", "b", "c", "d")
	g.withFacts("a", "b", "c", "d")
	g.h.agents = map[string]bool{"b": true}
	g.called("a", "t1", "c1", 1)
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
	const first = `Check the files <at name="a"/> <at name="b"/> <at name="b"/> <at name="d"/>`
	g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: first})
	g.wait("both recipients before a tool or turn end", func() bool { return len(g.ss.given("b")) > 0 && len(g.ss.given("d")) > 0 })
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Read"})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: first})
	const last = `Review the results with <at name="c"/>
<at name="b" wait="review"/>`
	g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: last})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnEnd, Text: last})
	g.wait("new assignment", func() bool { return len(g.ss.given("c")) > 0 && len(g.ss.given("b")) >= 2 })
	if got := g.ss.given("b"); len(got) != 2 || !strings.Contains(got[0].text, "Check the files") || !strings.Contains(got[1].text, "Review the results") {
		t.Fatalf("assignments: %+v", got)
	}
	if len(g.ss.given("a")) != 0 || len(g.ss.given("d")) != 1 || len(g.ss.given("c")) != 1 {
		t.Fatal("duplicate wake")
	}
}

// A message being written starts the agent it calls once its <at> is whole, once a turn, and gives
// it nothing till it is said; an <at> in code calls no one.
func TestPrestartWhileWriting(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a", "b", "c")
	g.withFacts("a", "b", "c")
	g.called("a", "t1", "c1", 1)
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
	write := func(s string) {
		g.notice("a", "t1", session.Notice{Kind: session.NoticeWriting, Text: s})
		g.notice("a", "t1", session.Notice{Kind: noticeWritten})
	}
	write("Write `<at name=\"c\"/>")
	write("` to call. Now <at name=\"b")
	if got := g.ss.started(); len(got) != 0 {
		t.Fatalf("started before an <at> was whole: %v", got)
	}
	write("\"/> look at")
	g.wait("b started ahead", func() bool { return slices.Equal(g.ss.started(), []string{"b"}) })
	write(" the log, <at name=\"b\"/>.")
	if got := g.ss.given("b"); len(got) != 0 {
		t.Fatalf("given a message still being written: %+v", got)
	}
	g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: "Write `<at name=\"c\"/>` to call. Now <at name=\"b\"/> look at the log, <at name=\"b\"/>."})
	g.wait("b given it", func() bool { return len(g.ss.given("b")) == 1 })
	if got := g.ss.started(); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("started: %v", got)
	}
}

// A call a person stopped is told as stopped, by whom, not as said nothing.
func TestStoppedCall(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a")
	g.called("a", "t1", "c1", 1)
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
	g.r.MarkStopped("a", satori.User{ID: "kumo", Name: "kumo"})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeEnded})
	g.wait("the line", func() bool {
		ms, _ := g.log.List("c1", 0, -1, 10)
		for _, m := range ms {
			if ev := m.D.Event; ev != nil && ev.Type == "silent" && ev.Nick == "a" && ev.Seq == 1 && ev.Reason == "stopped" && m.Author == "kumo" {
				return true
			}
		}
		return false
	})
	g.wait("its call closed", func() bool { calls, _ := g.st.OpenCalls(); return len(calls) == 0 })
}

// A command is one agent's (docs/channels.md "叫起谁"): "@nick /command" by a person, the mention
// of exactly one agent, the command after it; "/command" alone in a channel of one agent. Words
// before it, several named, a nick of no agent there, no command of the agent's: none.
func TestCommand(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a", "b")
	g.channel("c2", 0, "a")
	for _, c := range []struct {
		ch, text string
		person   bool
		to, cmd  string
	}{
		{"c1", "@b /compact", true, "b", "/compact"},
		{"c1", "  @B\n/compact now ", true, "b", "/compact now"},
		{"c1", `<at id="n1/agent:a"/> /compact`, true, "a", "/compact"},
		{"c1", "@a /clear", true, "a", "/clear"},
		{"c1", "@b /compact", false, "", ""},
		{"c1", "@a @b /compact", true, "", ""},
		{"c1", "look @b /compact", true, "", ""},
		{"c1", "@z /compact", true, "", ""},
		{"c1", "@b /home/x", true, "", ""},
		{"c1", "@b/compact", true, "", ""},
		{"c1", "/compact", true, "", ""},
		{"c2", "/compact", false, "a", "/compact"},
		{"c2", "@a /compact", true, "a", "/compact"},
	} {
		to, cmd, ok := g.r.Command(c.ch, c.text, c.person)
		if ok != (c.to != "") || ok && (to != c.to || cmd != c.cmd) {
			t.Errorf("%s %q (person %v): %q %q %v, want %q %q", c.ch, c.text, c.person, to, cmd, ok, c.to, c.cmd)
		}
	}
}

// A person's words that name a person and no agent are that person's: an agent that hears every
// person is not woken by them; by words naming none, or naming it too, it is (kumo, 2026-12-07).
func TestPostToPersonWakesNone(t *testing.T) {
	g := newRig(t)
	g.h.people = []string{"mapo"}
	if err := g.log.Create(store.Channel{ID: "c1", Cwd: "/w/c1"}); err != nil {
		t.Fatal(err)
	}
	g.session("a", 0)
	if _, err := g.log.Join("c1", "a", channel.EveryoneOn, "a", false); err != nil {
		t.Fatal(err)
	}
	if _, err := g.r.Post(context.Background(), person("c1", "@mapo the GitHub page")); err != nil {
		t.Fatal(err)
	}
	if got := g.ss.given("a"); len(got) != 0 {
		t.Fatalf("a woken by words to mapo: %+v", got)
	}
	if _, err := g.r.Post(context.Background(), person("c1", "hello")); err != nil {
		t.Fatal(err)
	}
	if got := g.ss.given("a"); len(got) != 1 {
		t.Fatalf("a not woken by words to no one: %+v", got)
	}
	if _, err := g.r.Post(context.Background(), person("c1", "@mapo @a look")); err != nil {
		t.Fatal(err)
	}
	if got := g.ss.given("a"); len(got) != 2 {
		t.Fatalf("a not woken when named too: %+v", got)
	}
}

// An agent's ir into its own work channel in its turn is said, and answered that its output is
// posted there by itself; into another channel, not.
func TestPostInWorkChannel(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a")
	g.channel("c2", 0)
	if _, err := g.log.Join("c2", "a", nil, "a", false); err != nil {
		t.Fatal(err)
	}
	g.called("a", "t1", "c1", 1)
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
	const line = "This is your work channel; you need not post here with this command."
	p := person("c1", "done")
	p.Session = "a"
	out, err := g.r.Post(context.Background(), p)
	if err != nil || out.Seq == 0 || !strings.HasSuffix(out.Unseen, line) {
		t.Fatalf("into its work channel: %+v %v", out, err)
	}
	if m, _ := g.log.Get("c1", out.Seq); m.Text != "done" {
		t.Errorf("not said: %+v", m)
	}
	p.Channel = "c2"
	if out, err := g.r.Post(context.Background(), p); err != nil || strings.Contains(out.Unseen, line) {
		t.Errorf("into another channel: %+v %v", out, err)
	}
}

func TestRejectedPostKeepsNeed(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a", "b")
	g.h.agents = map[string]bool{"b": true}
	g.ss.fail["b"] = errors.New("offline")
	p := person("c1", "requested work\n<at name=\"b\" wait=\"work\"/>")
	p.Session = "a"
	if _, err := g.r.Post(t.Context(), p); err == nil {
		t.Fatal("expected a rejected handoff")
	}
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	if len(g.h.statuses) != 0 {
		t.Fatal("an unsent post changed the channel need")
	}
}

func TestPartialHandoff(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a", "b", "c")
	g.withFacts("a", "b", "c")
	g.h.agents = map[string]bool{"b": true}
	g.ss.fail["b"] = errors.New("offline")
	p := person("c1", "<at name=\"c\"/> FYI\n<at name=\"b\" wait=\"work\"/>")
	p.Session = "a"
	out, err := g.r.Post(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	row, ok := g.log.Get("c1", out.Seq)
	if !ok || row.D.Wait == nil || len(row.D.Wait.Targets) != 1 || len(g.ss.given("c")) != 1 {
		t.Fatal("missing message or inline mention")
	}
	if w := row.D.Wait.Targets[0].Woken; w == nil || *w {
		t.Fatal("failed target shown as awake")
	}
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	if !strings.Contains(strings.Join(g.h.statuses, " "), "fallback") {
		t.Fatal("successful mention hid failed handoff")
	}
}

// A wake list naming one login of a pair bound across a Link is set off by the other login too:
// the one person said it from the other Iridium (docs/link.md "账号绑定").
func TestWakeListBoundPair(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a")
	here, there := testNode+"/kumo", "east/kumo"
	on := []api.Trigger{{Message: &api.MessageTrigger{From: []string{here}}}}
	if _, err := g.log.Change("c1", testNode+"/agent:a", &on, nil); err != nil {
		t.Fatal(err)
	}
	list, _ := g.r.Agents("c1")
	if wake, _, _, _ := g.r.Wakes("hi", deliver.From{Member: there}, Link{}, list); len(wake) != 0 {
		t.Fatalf("woken with no pair: %v", wake)
	}
	g.h.pairs = map[string][]string{here: {there}, there: {here}}
	list, _ = g.r.Agents("c1")
	for _, from := range []string{here, there} {
		if wake, _, _, _ := g.r.Wakes("hi", deliver.From{Member: from}, Link{}, list); !slices.Equal(wake, []string{"a"}) {
			t.Fatalf("%s woke %v, want a", from, wake)
		}
	}
	if wake, _, _, _ := g.r.Wakes("hi", deliver.From{Member: "east/otae"}, Link{}, list); len(wake) != 0 {
		t.Fatalf("another person woke %v", wake)
	}
}

func TestMentionDuringParallelWork(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a", "b")
	g.withFacts("a", "b")
	g.called("a", "t1", "c1", 1)
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
	const text = `<at name="b"/> check the files`
	g.notice("a", "t1", session.Notice{Kind: session.NoticeWriting, Text: text})
	if len(g.ss.given("b")) != 0 {
		t.Fatal("a draft woke b")
	}
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Read"})
	g.wait("tool closes draft", func() bool { return len(g.ss.given("b")) == 1 })
	g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: text})
	g.notice("b", "t2", session.Notice{Kind: session.NoticeTaken, Text: g.ss.given("b")[0].input})
	g.notice("b", "t2", session.Notice{Kind: session.NoticeTurnStart})
	g.notice("b", "t2", session.Notice{Kind: session.NoticeMessage, Text: `<at name="a"/> files checked`})
	g.wait("reply before either turn ends", func() bool { return len(g.ss.given("a")) > 0 })
	const change = `<at name="b"/> cancel the UI task and check only dependencies`
	g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: change})
	g.wait("redirect while both work", func() bool { return len(g.ss.given("b")) >= 2 })
	g.notice("b", "t2", session.Notice{Kind: session.NoticeTurnEnd})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnEnd, Text: change})
	if got := g.ss.given("b"); len(got) != 2 || !strings.Contains(got[1].text, "cancel the UI task") {
		t.Fatal("echo duplicate")
	}
}

func TestProgressMentionLimits(t *testing.T) {
	// Words alone pause; turns at work go on, however many in a row.
	for _, at := range []struct {
		Link
		pauses int
	}{{Link{Idle: deliver.MaxIdle}, 1}, {Link{Hop: 1000}, 0}} {
		g := newRig(t)
		g.channel("c1", 1, "a", "b")
		g.withFacts("a", "b")
		g.called("a", "t1", "c1", 1)
		g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
		at.Epoch = g.r.Chain.Of("c1", "a").Epoch
		g.r.Chain.pass("c1", "a", at.Link)
		for _, text := range []string{`Check <at name="b"/>`, `Check <at name="b"/>`} {
			g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: text})
		}
		if at.pauses == 0 {
			g.wait("b woken", func() bool { return len(g.ss.given("b")) > 0 })
		}
		ms, _ := g.log.List("c1", 0, -1, 20)
		pauses := 0
		for _, m := range ms {
			if ev := m.D.Event; ev != nil && ev.Type == "stopped" {
				pauses++
			}
		}
		if pauses != at.pauses || at.pauses > 0 && len(g.ss.given("b")) != 0 {
			t.Fatalf("at %+v: %d pauses, calls %v", at, pauses, g.ss.given("b"))
		}
	}
}

// An agent named in a turn that outlasts a relay is woken once: the message told again after the
// restart, its status tag with it, wakes no one anew.
func TestMentionAcrossRestart(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a", "b")
	facts := g.withFacts("a", "b")
	g.called("a", "before", "c1", 1)
	const text = "Check <at name=\"b\"/>\n<iridium:working/>"
	g.notice("a", "before", session.Notice{Kind: session.NoticeTurnStart})
	g.notice("a", "before", session.Notice{Kind: session.NoticeMessage, Text: text})
	g.notice("a", "before", session.Notice{Kind: session.NoticeTool, Tool: "Read"})
	g.wait("b woken", func() bool { return len(g.ss.given("b")) == 1 })
	g.r.Close()
	g.rt = route.New(g.st)
	g.r = New(Deps{Log: g.log, Sessions: g.ss, Route: g.rt, Store: g.st, Events: g.ev, Host: g.h, Facts: facts, Logf: t.Logf})
	g.notice("a", "after", session.Notice{Kind: session.NoticeMessage, Text: text})
	g.notice("a", "after", session.Notice{Kind: session.NoticeMessage, Text: "Now <at name=\"b\"/> the rest"})
	g.notice("a", "after", session.Notice{Kind: session.NoticeTurnEnd})
	g.wait("b given what is new", func() bool {
		got := g.ss.given("b")
		return strings.Contains(got[len(got)-1].text, "the rest")
	})
	if got := g.ss.given("b"); len(got) != 2 {
		t.Fatalf("b woken %d times, want for each message once: %+v", len(got), got)
	}
}

// Re-posting the same input ID returns the original message without waking the agent again,
// running BeforeWake, or deleting the original message if routing on the retry would fail.
func TestPostDuplicateInput(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a")
	const inputID = "11111111-1111-1111-1111-111111111111"

	p := person("c1", "@a look")
	p.ID = inputID
	first, err := g.r.Post(context.Background(), p)
	if err != nil || first.Seq != 2 || !first.Said {
		t.Fatalf("first post: %+v %v", first, err)
	}
	if len(g.ss.given("a")) != 1 {
		t.Fatalf("first post woke a %d times, want 1", len(g.ss.given("a")))
	}
	g.wait("heard once", func() bool {
		g.h.mu.Lock()
		defer g.h.mu.Unlock()
		return len(g.h.heard) == 1
	})

	// Retry with the same input ID, with BeforeWake and a failing May so any code running past
	// the !isNew early return would either fire BeforeWake or Unsay the original message.
	beforeWakeRan := false
	dup := person("c1", "@a look")
	dup.ID = inputID
	dup.BeforeWake = func() { beforeWakeRan = true }
	dup.May = func(string) error { return errors.New("route must not run on duplicate") }
	second, err := g.r.Post(context.Background(), dup)
	if err != nil || second.Seq != first.Seq || !second.Said || second.Input != inputID {
		t.Fatalf("duplicate post: %+v %v", second, err)
	}
	if beforeWakeRan {
		t.Fatal("BeforeWake ran on duplicate input")
	}
	if len(g.ss.given("a")) != 1 {
		t.Fatalf("duplicate post woke a %d times, want 1", len(g.ss.given("a")))
	}
	if m, ok := g.log.Get("c1", first.Seq); !ok || m.Text != "@a look" {
		t.Fatalf("original message missing or altered: ok=%v %+v", ok, m)
	}
	if ms, _ := g.log.List("c1", 0, -1, 10); len(ms) != 2 {
		t.Fatalf("message count = %d, want 2", len(ms))
	}
}

func TestGoOnUsesCallerOriginEnforcesMayAndRejectsUnpaused(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a", "b")
	g.withFacts("a", "b")

	// Normal unpaused agent message cannot be resumed via GoOn.
	unpaused, err := g.log.Begin("c1", "a", `Hello <at name="b"/>`, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	g.log.Final(unpaused)
	guestOrigin := gate.Identity{App: testNode, Login: "guest", Name: "Guest", Limited: true}
	guestUser := satori.User{ID: testNode + "/guest", Name: "Guest"}
	if err := g.r.GoOn("c1", unpaused.Seq, guestOrigin.ID(), guestUser, guestOrigin, nil); !errors.Is(err, ErrNotAgents) {
		t.Fatalf("GoOn on unpaused message = %v, want ErrNotAgents", err)
	}

	// Hit the limit of words alone so collaboration pauses on a new agent message.
	g.called("a", "t1", "c1", 1)
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
	limit := Link{Idle: deliver.MaxIdle, Epoch: g.r.Chain.Of("c1", "a").Epoch}
	g.r.Chain.pass("c1", "a", limit)
	g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: `Hand off to <at name="b"/>`})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnEnd})

	ms, _ := g.log.List("c1", 0, -1, 30)
	var pausedSeq int64
	for _, m := range ms {
		if m.D.Event != nil && m.D.Event.Type == "stopped" {
			pausedSeq = m.D.Event.Seq
		}
	}
	if pausedSeq == 0 {
		t.Fatal("expected stopped event")
	}

	// Denied wake check rejects GoOn without consuming the one-shot resume token.
	errDenied := errors.New("guest cannot wake b")
	if err := g.r.GoOn("c1", pausedSeq, guestOrigin.ID(), guestUser, guestOrigin, func(target string) error {
		if target == "b" {
			return errDenied
		}
		return nil
	}); !errors.Is(err, errDenied) {
		t.Fatalf("GoOn when may denies target = %v, want %v", err, errDenied)
	}
	if len(g.ss.given("b")) != 0 {
		t.Fatalf("denied GoOn still delivered to b: %+v", g.ss.given("b"))
	}

	// Allowed GoOn delivers to b under the resuming caller's own guestOrigin (never HostIdentity or sender's Master).
	if err := g.r.GoOn("c1", pausedSeq, guestOrigin.ID(), guestUser, guestOrigin, func(string) error { return nil }); err != nil {
		t.Fatalf("allowed GoOn: %v", err)
	}
	g.wait("b woken by GoOn", func() bool { return len(g.ss.given("b")) == 1 })
	inID := g.ss.given("b")[0].input
	g.h.mu.Lock()
	noted := g.h.noted[inID]
	g.h.mu.Unlock()
	if noted.Host() || noted.Login != "guest" || !noted.Limited {
		t.Fatalf("resumed turn recorded origin = %+v, want restricted guest", noted)
	}
	if err := g.r.GoOn("c1", pausedSeq, guestOrigin.ID(), guestUser, guestOrigin, nil); !errors.Is(err, ErrGoneOn) {
		t.Fatalf("second GoOn = %v, want ErrGoneOn", err)
	}
}

func TestPostChoiceAndAmendDemotesToQuote(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a", "b")
	agentMsg, err := g.log.Begin("c1", "a", "Pick one option", false, 0)
	if err != nil {
		t.Fatal(err)
	}
	g.log.Final(agentMsg)

	p := person("c1", "@b 只做这次额度与记账索引修复")
	p.Choice = agentMsg.Seq
	out, err := g.r.Post(context.Background(), p)
	if err != nil || !out.Said {
		t.Fatalf("post choice: %+v %v", out, err)
	}
	got := g.ss.given("b")
	wantSuffix := fmt.Sprintf(`<message id="%d"><author name="u1"/><choice of="%d" by="a"/><at name="b"/> 只做这次额度与记账索引修复</message>`+"\n</channel>", out.Seq, agentMsg.Seq)
	if len(got) != 1 || !strings.HasSuffix(got[0].text, wantSuffix) {
		t.Fatalf("given to b:\n got %s\nwant suffix %s", got[0].text, wantSuffix)
	}
	saved, ok := g.log.Get("c1", out.Seq)
	if !ok || saved.D.Choice != agentMsg.Seq || saved.D.Quote != 0 {
		t.Fatalf("saved choice message = %+v", saved)
	}

	// Editing a queued or stored choice message demotes Choice -> Quote so modified text is no longer marked as an untouched AI option.
	editedQueue := givenWith(got[0].text, out.Seq, "@b 只做这次额度与记账索引修复", "@b 只做额度修复")
	if strings.Contains(editedQueue, "<choice ") || !strings.Contains(editedQueue, fmt.Sprintf(`<quote id="%d"/>`, agentMsg.Seq)) {
		t.Fatalf("givenWith did not demote choice to quote:\n%s", editedQueue)
	}
	amended, err := g.log.Amend("c1", out.Seq, "@b 只做额度修复")
	if err != nil {
		t.Fatalf("Amend: %v", err)
	}
	if amended.D.Choice != 0 || amended.D.Quote != agentMsg.Seq || amended.D.Edited == 0 {
		t.Fatalf("amended message data = %+v, want Choice=0 Quote=%d", amended.D, agentMsg.Seq)
	}
}

// A message none of the called could be given is taken back, and no call of it is left open.
func TestPostNoneDelivered(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a", "b")
	g.ss.fail["a"] = errors.New("boom a")
	g.ss.fail["b"] = errors.New("boom b")
	if _, err := g.r.Post(context.Background(), person("c1", "@a @b ping")); err == nil {
		t.Fatal("no error, with neither given it")
	}
	if _, ok := g.log.Get("c1", 2); ok {
		t.Fatal("the message is left in the channel")
	}
	if calls, _ := g.st.OpenCalls(); len(calls) != 0 {
		t.Fatalf("calls left open: %+v", calls)
	}
}

// passedOn has a say words calling b and c and passes them on: b's is being sent as it returns, and
// held till release.
func passedOn(t *testing.T, g *rig) (release func()) {
	t.Helper()
	asked, held := make(chan struct{}), make(chan struct{})
	var ask, open sync.Once
	release = func() { open.Do(func() { close(held) }) }
	t.Cleanup(release)
	g.ss.sendHook = func(ctx context.Context, to string) error {
		if to != "b" {
			return nil
		}
		ask.Do(func() { close(asked) })
		select {
		case <-held:
		case <-ctx.Done():
		}
		return ctx.Err()
	}
	g.channel("c1", 1, "a", "b", "c")
	m, _, err := g.log.Say(channel.Message{Channel: "c1", Author: ident.AgentOf(g.st.Node(), "a"), Text: `<at name="b"/> <at name="c"/> both`})
	if err != nil {
		t.Fatal(err)
	}
	g.log.Final(m)
	g.r.passOn(m, "a")
	<-asked
	return release
}

// An agent's words that call two reach the second while the first does not answer.
func TestPassOnBesideAHeldOne(t *testing.T) {
	g := newRig(t)
	release := passedOn(t, g)
	g.wait("c given it while b is held", func() bool { return len(g.ss.given("c")) == 1 })
	release()
	g.wait("b given it", func() bool { return len(g.ss.given("b")) == 1 })
}

// A relay closing lets what is on its way arrive, and what could not be given is told.
func TestCloseWaitsForPassOn(t *testing.T) {
	g := newRig(t)
	g.ss.fail["c"] = errors.New("boom c")
	release := passedOn(t, g)
	closed := make(chan struct{})
	go func() { g.r.Close(); close(closed) }()
	g.wait("closing", func() bool {
		g.r.passes.mu.Lock()
		defer g.r.passes.mu.Unlock()
		return g.r.passes.closed
	})
	release()
	<-closed
	if n := len(g.ss.given("b")); n != 1 {
		t.Fatalf("b was given it %d times", n)
	}
	if !slices.ContainsFunc(g.ev.since(0), func(x told) bool { return strings.Contains(x.m.Text, "未送达") }) {
		t.Fatal("c not given it, and no one told")
	}
}

func TestPostMentionsArchivedAgentFilters(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	const ch = "c1"
	g.channel(ch, 0, "Act")
	g.h.archived = map[string][]deliver.Agent{
		ch: {{Session: "list-arch", Member: "n1/agent:list-arch", Call: "ListArch"}},
	}
	notesSince := func(from int) []string {
		var out []string
		for _, e := range g.ev.since(from) {
			if e.what == "note" {
				out = append(out, e.m.Text)
			}
		}
		return out
	}
	eventLen := func() int {
		g.ev.mu.Lock()
		defer g.ev.mu.Unlock()
		return len(g.ev.all)
	}

	// @all / <at type="all"/> must not produce archived notices.
	n := eventLen()
	if _, err := g.r.Post(t.Context(), person(ch, `<at type="all"/> hi`)); err != nil {
		t.Fatal(err)
	}
	if notes := notesSince(n); len(notes) != 0 {
		t.Fatalf("@all produced unexpected archived notes: %v", notes)
	}

	// Same name as an active agent must not produce a false archived notice.
	g.h.archived[ch] = append(g.h.archived[ch], deliver.Agent{Session: "dup-arch", Member: "n1/agent:dup-arch", Call: "Act"})
	n = eventLen()
	if _, err := g.r.Post(t.Context(), person(ch, "@Act hi")); err != nil {
		t.Fatal(err)
	}
	if notes := notesSince(n); len(notes) != 0 {
		t.Fatalf("active nick clash produced unexpected archived notes: %v", notes)
	}
}
