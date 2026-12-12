package relay

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ident"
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

// An agent's last words in its turn are given to the agent they name (passOn; <at name/>, docs/
// inputs.md "@"), under the sender's nick; past MaxHops in a row nobody is, and the channel says it is paused.
func TestSaidPassesOn(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 1, "a", "b")
	g.called("a", "t1", "c1", 1)
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnStart})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeMessage, Text: `<at name="b"/> your turn`})
	g.notice("a", "t1", session.Notice{Kind: session.NoticeTurnEnd})
	g.wait("b given a's words", func() bool { return len(g.ss.given("b")) == 1 })
	got := g.ss.given("b")[0]
	if got.call.Channel != "c1" || !strings.Contains(got.text, `<author name="a"/><at name="b"/> your turn</message>`) || got.call.From != session.From(api.SystemID, "@a") {
		t.Fatalf("given to b: %+v", got)
	}
	// The run counts it once Deliver finishes Chain.pass after SendAs returns.
	g.wait("b's place in the run", func() bool { return g.r.Chain.Of("c1", "b").Hop == 1 })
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
			if m.Kind == channel.KindEvent && m.Text == fmt.Sprintf("@a 已被 kumo 停止（#%d）", 1) {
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
