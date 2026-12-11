package relay

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// whats are the kinds of what was told, "<what>[:kind]#<seq>" each.
func whats(l []told) string {
	var out []string
	for _, t := range l {
		w := t.what
		if t.kind != "" {
			w += ":" + t.kind
		}
		out = append(out, w+"#"+strconv.FormatInt(t.m.Seq, 10))
	}
	return strings.Join(out, " ")
}

func askOf(request, kind string) *api.Ask {
	return &api.Ask{RequestID: request, Kind: kind, Tool: "Bash"}
}

// What an agent writes in a turn a channel called it for is one message of that channel from its
// start: made as its turn begins (no words, at work), its words as it writes them, its calls that
// message's work; said whole on its way (progress), and the work done as the turn ends. Its
// number never changes; a nested call is no step.
func TestLiveMessage(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 2, "s1")
	g.called("s1", "t1", "c1", 2)
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnStart, From: "app1"})
	at := g.ev.since(0)
	if len(at) != 1 || at[0].what != "message-created" || at[0].m.Seq != 3 || at[0].m.D.Work == nil || !at[0].m.D.Work.Running || at[0].m.Author != "n1/agent:s1" {
		t.Fatalf("its turn begun: %s %+v", whats(at), at)
	}
	n := g.ev.count()
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeWriting, Text: "I will "})
	if l := g.ev.since(n); len(l) != 1 || l[0].what != "message-updated" || l[0].m.Seq != 3 || l[0].m.Text != "I will " {
		t.Fatalf("its words: %s", whats(l))
	}
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeMessage, Text: "I will look."})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Read"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "nested", ToolParent: "call-read"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnEnd})
	whole := 0
	for _, x := range g.ev.since(0) {
		if x.m.Seq != 3 {
			t.Fatalf("a second message: %s", whats(g.ev.since(0)))
		}
		if x.what == "whole" {
			whole++
			if x.kind != "progress" || x.m.Text != "I will look." {
				t.Errorf("said whole: %+v", x)
			}
		}
	}
	if whole != 1 {
		t.Errorf("said whole %d times: %s", whole, whats(g.ev.since(0)))
	}
	m, _ := g.log.Get("c1", 3)
	if m.Text != "I will look." || m.D.Work == nil || m.D.Work.Running || m.D.Work.Steps != 2 || m.D.Work.Tool != "Read" {
		t.Fatalf("the message: %q %+v", m.Text, m.D.Work)
	}
}

// An agent that calls a tool before it says anything: a message of no words carries the work;
// what it says then is the next message.
func TestLiveWorkFirst(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 2, "s1")
	g.called("s1", "t1", "c1", 2)
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnStart})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	if l := g.ev.since(0); len(l) != 2 || l[1].what != "message-updated" || l[1].m.Seq != 3 || l[1].m.D.Work.Steps != 1 || l[1].m.D.Work.Tool != "Bash" {
		t.Fatalf("work first: %s", whats(l))
	}
	n := g.ev.count()
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeWriting, Text: "Done."})
	l := g.ev.since(n)
	if len(l) != 2 || l[0].what != "message-updated" || l[0].m.Seq != 3 || l[0].m.D.Work.Running {
		t.Fatalf("work done: %s", whats(l))
	}
	if l[1].what != "message-created" || l[1].m.Seq != 4 || l[1].m.Text != "Done." {
		t.Fatalf("words: %s %q", whats(l), l[1].m.Text)
	}
}

// A turn that says and does nothing: the message made as it began is taken away again, and its
// call gets a line that it said nothing.
func TestLiveNothing(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 2, "s1")
	g.called("s1", "t1", "c1", 2)
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnStart})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnEnd})
	l := g.ev.since(0)
	if len(l) < 2 || l[0].what != "message-created" || l[1].what != "gone" || l[1].m.Seq != l[0].m.Seq {
		t.Fatalf("%s", whats(l))
	}
	g.wait("its silence told", func() bool {
		ms, _ := g.log.List("c1", 0, -1, 10)
		return len(ms) == 3 && ms[2].Kind == channel.KindEvent && strings.Contains(ms[2].Text, "@s1 无回复（#2）")
	})
}

// A message steered in and taken (NoticeUserRecorded) settles the work before it at its line and
// opens a new message below it; a tool call before it is taken stays on the old one.
func TestLiveUserRecordedSplitsCarrier(t *testing.T) {
	g := newRig(t)
	g.session("s1", 10)
	g.channel("c1", 2, "s1")
	g.called("s1", "t1", "c1", 2)
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnStart, From: "app1"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeWriting, Text: "Working on it."})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeMessage, Text: "Working on it."})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Read"})
	if _, _, err := g.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: "c1", Author: "n1/u1", Name: "u1", Kind: channel.KindUser, Text: "status?"}}); err != nil {
		t.Fatal(err)
	}
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	if m, _ := g.log.Get("c1", 3); m.D.Work == nil || m.D.Work.Steps != 2 {
		t.Fatalf("a step before the steer was taken split off: %+v", m.D.Work)
	}
	n := g.ev.count()
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeUserRecorded, Before: 250, After: 310})
	l := g.ev.since(n)
	if len(l) != 2 || l[0].m.Seq != 3 || l[0].m.D.Work.Running || l[0].m.D.Work.To != 250 {
		t.Fatalf("the old one settled: %s %+v", whats(l), l)
	}
	if l[1].what != "message-created" || l[1].m.Seq <= 4 || !l[1].m.D.Work.Running || l[1].m.D.Work.From != 310 {
		t.Fatalf("the new one: %s %+v", whats(l), l[1].m.D.Work)
	}
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Edit"})
	if m, _ := g.log.Get("c1", l[1].m.Seq); m.D.Work.Steps != 1 || m.D.Work.From != 310 {
		t.Fatalf("the step after: %+v", m.D.Work)
	}
}

// The input that began the turn, its record read only after the agent's first words and call
// (a session's later turns, its record tailed late): no steer; its work stays on one message
// (kumo, 2026-12-08: "1 步" / "1 步" where one line said "2 步").
func TestLiveOwnInputRecordedLate(t *testing.T) {
	g := newRig(t)
	g.session("s1", 10)
	g.channel("c1", 2, "s1")
	g.called("s1", "t1", "c1", 2)
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnStart, Input: "in-1"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeWriting, Text: "Looking first."})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeMessage, Text: "Looking first."})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	n := g.ev.count()
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeUserRecorded, Text: "in-1", Before: 100, After: 160})
	if l := g.ev.since(n); len(l) != 0 {
		t.Fatalf("its own input split its work: %s", whats(l))
	}
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Read"})
	if m, _ := g.log.Get("c1", 3); m.D.Work == nil || m.D.Work.Steps != 2 || !m.D.Work.Running {
		t.Fatalf("one work of two steps: %+v", m.D.Work)
	}
}

// A turn no call woke (words typed in the agent's own terminal): written in no channel, nothing
// told; its record alone has it.
func TestLiveNoCall(t *testing.T) {
	g := newRig(t)
	g.session("s1", 2)
	g.channel("c1", 2, "s2")
	for _, n := range []session.Notice{
		{Kind: session.NoticeTurnStart},
		{Kind: session.NoticeWriting, Text: "on my own"},
		{Kind: session.NoticeMessage, Text: "on my own"},
		{Kind: session.NoticeTool, Tool: "Bash"},
		{Kind: session.NoticeTurnEnd, Text: "done"},
	} {
		g.notice("s1", "t1", n)
	}
	if l := g.ev.since(0); len(l) != 0 {
		t.Errorf("told of a turn no call woke: %s", whats(l))
	}
	if n := g.log.End("c1"); n != 2 {
		t.Errorf("written in a channel: %d", n)
	}
}

// An ask is told in each channel its agent is in, an error too.
func TestAsksAndErrors(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "s1")
	g.channel("c2", 0, "s1")
	g.notice("s1", "", session.Notice{Kind: session.NoticeAsk, Ask: askOf("r1", "permission")})
	var chs []string
	for _, x := range g.ev.since(0) {
		if x.what == "asked" {
			chs = append(chs, x.m.Channel)
		}
	}
	if strings.Join(chs, ",") != "c1,c2" {
		t.Fatalf("asked in: %v", chs)
	}
	n := g.ev.count()
	g.notice("s1", "", session.Notice{Kind: session.NoticeError, Text: "boom"})
	if l := g.ev.since(n); len(l) != 2 || l[0].kind != "boom" {
		t.Errorf("the error: %s", whats(l))
	}
}

// A turn cut short while a call was still being written: Claude never writes that message to its
// record, words or call. Its work's end, left open, is its next input's start, and the calls are
// what the record has by then: none, and the message is its words alone (kumo, 2026-12-06: 已派出
// 1 个子代理, opened to nothing); one written after the turn is its step.
func TestLiveOpenWorkEndsAtNextInput(t *testing.T) {
	for _, written := range []bool{false, true} {
		g := newRig(t)
		g.session("s1", 5)
		g.channel("c1", 2, "s1")
		g.called("s1", "t1", "c1", 2)
		g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnStart})
		g.notice("s1", "t1", session.Notice{Kind: session.NoticeMessage, Text: "Reviewing each."})
		g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Agent"})
		g.notice("s1", "t1", session.Notice{Kind: session.NoticeEnded})
		g.ss.mu.Lock()
		if written {
			g.ss.blocks["s1"] = append(g.ss.blocks["s1"], api.Block{At: "50.0", Kind: api.BlockKindTool, Name: "Agent"})
		}
		g.ss.blocks["s1"] = append(g.ss.blocks["s1"], api.Block{At: "70.0", Kind: api.BlockKindUser, Text: "next"})
		g.ss.states["s1"].End = 80
		g.ss.mu.Unlock()
		g.notice("s1", "t2", session.Notice{Kind: session.NoticeUserRecorded, Before: 70, After: 80})
		ms, _ := g.log.List("c1", 0, -1, 10)
		var said *channel.Message
		for i := range ms {
			if ms[i].Text == "Reviewing each." {
				said = &ms[i]
			}
		}
		if said == nil {
			t.Fatalf("written %v: no message", written)
		}
		w := said.D.Work
		if w == nil || w.Running || w.From != 50 || w.To != 70 {
			t.Fatalf("written %v: %+v", written, w)
		}
		if written && (w.Steps != 1 || w.Agents != 1 || w.Tool != "Agent") || !written && (w.Steps != 0 || w.Agents != 0 || w.Tool != "") {
			t.Fatalf("written %v: steps %+v", written, w)
		}
	}
}

// While its agent thinks, the message that carries its work says so and since when, with the
// start of the last of what it thinks, at most once a second; before its first step and between
// its steps; a step, its words or the turn's end ends it.
func TestLiveThinking(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 2, "s1")
	g.called("s1", "t1", "c1", 2)
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnStart, From: "app1"})
	work := func() *channel.Work {
		m, _ := g.log.Get("c1", 3)
		return m.D.Work
	}
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeThinking, Text: "Planning it.\n\n**Reading** the "})
	if w := work(); w == nil || w.Thinking == 0 || w.Thought != "Reading the" || !w.Running {
		t.Fatalf("thinking: %+v", w)
	}
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeThinking, Text: "files."})
	if w := work(); w.Thought != "Reading the" {
		t.Fatalf("told again within a second: %+v", w)
	}
	g.wait("told a second after", func() bool { return work().Thought == "Reading the files." })
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	if w := work(); w.Steps != 1 || w.Thinking != 0 || w.Thought != "" {
		t.Fatalf("a step ends it: %+v", w)
	}
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeThinking, Text: "Then the config."})
	if w := work(); w.Steps != 1 || w.Thinking == 0 || w.Thought != "Then the config." {
		t.Fatalf("thinking after a step: %+v", w)
	}
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeWriting, Text: "Done."})
	if w := work(); w.Thinking != 0 || w.Thought != "" {
		t.Fatalf("still thinking as it writes: %+v", w)
	}
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeThinking})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnEnd, Text: "Done."})
	if w := work(); w.Running || w.Thinking != 0 {
		t.Fatalf("its turn's end: %+v", w)
	}
}

func TestThoughtLine(t *testing.T) {
	long := strings.Repeat("字", thoughtMax+10)
	for in, want := range map[string]string{
		"":                                 "",
		"One.\n\n**Two** and\nthree\n\n  ": "Two and three",
		"Only one, still being written":    "Only one, still being written",
		"a\n\n" + long:                     strings.Repeat("字", thoughtMax-1) + "…",
	} {
		if got := thoughtLine(in); got != want {
			t.Errorf("thoughtLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// writingIn are the messages of channel ch still being written.
func writingIn(g *rig, ch string) []string {
	ms, _ := g.log.List(ch, 0, -1, 50)
	var out []string
	for _, m := range ms {
		if m.D.Writing {
			out = append(out, strconv.FormatInt(m.Seq, 10)+":"+m.Text)
		}
	}
	return out
}

// Words streamed whose whole message was never told (its line lost, 2026-12-09: #71 "那"
// _data.writing over a long Bash call): its call says they are as written; nothing is left
// being written under the work, nor once the turn ends.
func TestLiveWordsUntoldThenTool(t *testing.T) {
	g := newRig(t)
	g.session("s1", 10)
	g.channel("c1", 2, "s1")
	g.called("s1", "t1", "c1", 2)
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnStart, From: "app1"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeWriting, Text: "那"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeWriting, Text: "边已经跑了一个多小时。"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	m, _ := g.log.Get("c1", 3)
	if m.D.Writing || m.Text != "那边已经跑了一个多小时。" || m.D.Work == nil || m.D.Work.Steps != 1 || !m.D.Work.Running {
		t.Fatalf("under its work: %q writing=%v %+v", m.Text, m.D.Writing, m.D.Work)
	}
	if w := writingIn(g, "c1"); len(w) != 0 {
		t.Fatalf("being written: %q", w)
	}
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnEnd})
	if w := writingIn(g, "c1"); len(w) != 0 {
		t.Fatalf("being written past its turn: %q", w)
	}
}

// Words that came to nothing (their message begun again, with none): the message made of them
// goes; the call after it is a message of no words.
func TestLiveUnwritten(t *testing.T) {
	g := newRig(t)
	g.session("s1", 10)
	g.channel("c1", 2, "s1")
	g.called("s1", "t1", "c1", 2)
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnStart, From: "app1"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeMessage, Text: "Waiting for it."})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeWriting, Text: "那"})
	n := g.ev.count()
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeUnwritten})
	if l := g.ev.since(n); len(l) != 1 || l[0].what != "gone" || l[0].m.Text != "那" {
		t.Fatalf("its draft: %s", whats(l))
	}
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnEnd, Text: "Waiting for it."})
	ms, _ := g.log.List("c1", 0, -1, 50)
	var said []string
	for _, m := range ms[2:] {
		said = append(said, m.Kind+":"+m.Text)
		if m.D.Writing {
			t.Errorf("being written: %d %q", m.Seq, m.Text)
		}
	}
	if strings.Join(said, "|") != channel.KindSaid+":Waiting for it.|"+channel.KindWork+":" {
		t.Errorf("its messages: %q", said)
	}
}

// A turn ending as it writes, its reply the words it said before (its agent's last told): those
// are not said again over what it was writing.
func TestLiveTurnEndNotSaidTwice(t *testing.T) {
	g := newRig(t)
	g.session("s1", 10)
	g.channel("c1", 2, "s1")
	g.called("s1", "t1", "c1", 2)
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnStart, From: "app1"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeMessage, Text: "Waiting for it."})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeWriting, Text: "那"})
	g.notice("s1", "t1", session.Notice{Kind: session.NoticeTurnEnd, Text: "Waiting for it."})
	ms, _ := g.log.List("c1", 0, -1, 50)
	var said []string
	for _, m := range ms[2:] {
		said = append(said, m.Text)
		if m.D.Writing {
			t.Errorf("being written: %d %q", m.Seq, m.Text)
		}
	}
	if strings.Join(said, "|") != "Waiting for it.|那" {
		t.Errorf("its messages: %q", said)
	}
}

// A turn ended while nobody listened, a background task of it running still: its call, kept from
// before this process, is held for that task once its agent is seen at rest with it (SettleMissed),
// as the turn's end would have held it, and its last words of that turn are said there. The turn
// that reports the task, and the one after a task that one started, write there too.
func TestRestartBackgroundReports(t *testing.T) {
	g := newRig(t)
	g.channel("work", 1, "a")
	g.channel("other", 1, "a")
	if _, err := g.rt.Add(route.Call{Session: "a", Channel: "other", Seq: 1, Held: true, Tasks: []string{"old-task"}}); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []string{"other", "work"} {
		if _, err := g.rt.Add(route.Call{Session: "a", Channel: ch, Seq: 1}); err != nil {
			t.Fatal(err)
		}
	}
	g.rt.Reopen()
	state := g.ss.states["a"]
	state.Status = api.StatusIdle
	state.Tasks, state.End = []api.Task{{ID: "build"}}, 10
	// The record has already grown past the state's End when it is read.
	g.ss.blocks["a"] = []api.Block{
		{At: "0.0", Kind: api.BlockKindAssistant, Text: "started the build"},
		{At: "10.0", Kind: api.BlockKindAssistant, Text: "later words"},
	}
	g.r.SettleMissed()
	g.wait("snapshot settled", func() bool { return !g.r.Answering("a") })
	open := g.rt.Open("a")
	if len(open) != 1 || !open[0].Held || !open[0].Spoke || open[0].Line != 10 || !slices.Equal(open[0].Tasks, []string{"build"}) {
		t.Fatalf("restored: %+v", open)
	}
	// Looked at again (another state of it): held still.
	g.ss.mu.Lock()
	state.Tasks = nil
	g.ss.mu.Unlock()
	g.r.SettleMissed()
	g.wait("looked at again", func() bool { return !g.r.Answering("a") })
	g.notice("a", "report", session.Notice{Kind: session.NoticeTurnStart})
	g.ss.mu.Lock()
	state.Tasks = []api.Task{{ID: "verify"}}
	g.ss.mu.Unlock()
	g.notice("a", "report", session.Notice{Kind: session.NoticeTurnEnd, Text: "built; checking", Background: true})
	g.wait("next task held", func() bool {
		cs := g.rt.Open("a")
		return len(cs) == 1 && cs[0].Held && slices.Equal(cs[0].Tasks, []string{"verify"})
	})
	g.ss.mu.Lock()
	state.Tasks = nil
	g.ss.mu.Unlock()
	g.notice("a", "result", session.Notice{Kind: session.NoticeTurnStart})
	g.notice("a", "result", session.Notice{Kind: session.NoticeTurnEnd, Text: "verified"})
	g.wait("call closed", func() bool { return len(g.rt.Open("a")) == 0 })
	for ch, want := range map[string][]string{"work": {"started the build", "built; checking", "verified"}, "other": nil} {
		var got []string
		rows, err := g.log.List(ch, 0, -1, 20)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range rows {
			if m.Kind == channel.KindSaid {
				got = append(got, m.Text)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", ch, got, want)
		}
	}
}

// One another Iridium runs, not connected as SettleMissed looks: the state that one said last is
// no sign the turn ended. Its call waits for the first state that one says connected again.
func TestMissedWaitsForItsIridium(t *testing.T) {
	g := newRig(t)
	g.channel("work", 1, "a")
	if _, err := g.rt.Add(route.Call{Session: "a", Channel: "work", Seq: 1}); err != nil {
		t.Fatal(err)
	}
	g.rt.Reopen()
	g.ss.mu.Lock()
	state := g.ss.states["a"]
	state.Status, state.Offline, state.End = api.StatusIdle, true, 10
	g.ss.blocks["a"] = []api.Block{{At: "0.0", Kind: api.BlockKindAssistant, Text: "done"}}
	g.ss.mu.Unlock()
	g.r.SettleMissed()
	g.wait("looked at", func() bool { return !g.r.Answering("a") })
	if open := g.rt.Open("a"); len(open) != 1 {
		t.Fatalf("closed while its Iridium was away: %+v", open)
	}
	st := *state
	st.Offline = false
	g.r.ObserveState(st)
	g.wait("call closed", func() bool { return len(g.rt.Open("a")) == 0 })
	rows, err := g.log.List("work", 0, -1, 20)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, m := range rows {
		if m.Kind == channel.KindSaid {
			said = append(said, m.Text)
		}
	}
	if !slices.Equal(said, []string{"done"}) {
		t.Errorf("said: %q", said)
	}
}
