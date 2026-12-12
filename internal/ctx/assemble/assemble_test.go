package assemble

import (
	"fmt"
	"strings"
	"testing"
)

// At most MaxMsgs messages and MaxChars of words, the latest kept; the one that calls the agent
// is not counted and not cut below CallMax.
func TestFit(t *testing.T) {
	t.Parallel()
	var msgs []Msg
	for i := 1; i <= 30; i++ {
		msgs = append(msgs, Msg{Seq: int64(i), Author: "kumo", Body: fmt.Sprintf("message %d", i)})
	}
	out, more := Fit(msgs, false)
	if len(out) != MaxMsgs || more != 10 || out[0].Seq != 11 || out[len(out)-1].Seq != 30 {
		t.Fatalf("20 of 30: %d more %d, from %d", len(out), more, out[0].Seq)
	}
	// Calling: the last is the one that calls; 19 others.
	out, more = Fit(msgs, true)
	if len(out) != MaxMsgs || more != 10 || out[len(out)-1].Seq != 30 {
		t.Fatalf("calling: %d more %d", len(out), more)
	}
	// MaxChars: long ones leave out the earlier.
	long := []Msg{{Seq: 1, Body: strings.Repeat("a", 3000)}, {Seq: 2, Body: strings.Repeat("b", 3000)}, {Seq: 3, Body: strings.Repeat("c", 30000)}}
	out, more = Fit(long, true)
	if len(out) != 2 || more != 1 || out[0].Seq != 2 || out[1].Left != 10000 || Chars(out[1].Body) != CallMax {
		t.Fatalf("chars: %+v more %d", len(out), more)
	}
	// One alone past MaxChars, not the calling one: given cut.
	out, more = Fit(long[:1], false)
	if len(out) != 1 || more != 0 {
		t.Fatalf("alone: %d %d", len(out), more)
	}
	out, _ = Fit([]Msg{{Seq: 1, Body: strings.Repeat("x", 5000)}}, false)
	if out[0].Left != 1000 {
		t.Fatalf("cut: %d left", out[0].Left)
	}
	// Not inside an escape.
	if s, _ := cutBody("ab&amp;cd", 4); s != "ab" {
		t.Fatalf("cut in an escape: %q", s)
	}
}

// The words read back: the channel, its messages, the calling one's words as @name.
func TestMessagesBack(t *testing.T) {
	t.Parallel()
	in := Of(IridiumPart(Iridium{Events: []string{"e"}}), ChannelPart(Channel{ID: "c&1", Name: "x", Members: []Member{{Name: "kumo", ID: "kumo"}},
		Msgs: []Msg{{Seq: 4, Author: "Ha\"ku", Body: "a &lt; b"}, {Seq: 5, Author: "kumo", Quote: 4, Body: `<at name="Mio"/> go &amp; see`}}}))
	text := in.String()
	if ChannelOf(text) != "c&1" {
		t.Fatalf("channel: %q", ChannelOf(text))
	}
	ms := Messages(text)
	if len(ms) != 2 || ms[0].Seq != 4 || ms[0].Who != `Ha"ku` || ms[1].ID != "5" || ms[1].Who != "kumo" {
		t.Fatalf("%+v", ms)
	}
	if w, ok := Calling(text); !ok || w != "@Mio go & see" {
		t.Fatalf("calling: %q %v", w, ok)
	}
	if _, ok := Calling("[kumo] hi"); ok {
		t.Fatal("words of no channel")
	}
	if !Framed(text) || Framed("[kumo] <channel id=\"x\">") {
		t.Fatal("framed")
	}
}

// The computers of the person a turn is for: by the names ir sh takes, each one's system, one not
// connected said so; first in <iridium>, the events after it. None: said so.
func TestComputers(t *testing.T) {
	t.Parallel()
	line := ComputersLine("kumo", []Computer{{Name: "host", OS: "linux"}, {Name: "kumodeMacBoo", OS: "darwin"}, {Name: "kumo-win", OS: "windows", Offline: true}, {Name: "box"}})
	got := Of(IridiumPart(Iridium{Computers: line, Events: []string{Compacted("ir 问题")}})).String()
	want := "<iridium>\nkumo's computers: host (Linux), kumodeMacBoo (macOS), kumo-win (Windows, not connected), box\nYour context was compacted."
	if !strings.HasPrefix(got, want) {
		t.Errorf("got:\n%s", got)
	}
	if got := ComputersLine("a<b", nil); got != "a&lt;b has no computer joined here." {
		t.Errorf("none: %q", got)
	}
}

func TestAuthorPlatformRenderAndParse(t *testing.T) {
	t.Parallel()
	in := Of(ChannelPart(Channel{
		ID: "c1",
		Msgs: []Msg{
			{Seq: 1, Author: "kumo", Body: "local"},
			{Seq: 2, Author: "kumo", Platform: "Kumo-2", Body: "from link"},
			{Seq: 3, Author: `a"b`, Platform: `QQ & "Bot"`, Quote: 2, Body: "from bot"},
		},
	}))
	text := in.String()
	if !strings.Contains(text, `<message id="1"><author name="kumo"/>local</message>`) {
		t.Fatalf("local author unexpectedly got platform:\n%s", text)
	}
	if !strings.Contains(text, `<message id="2"><author name="kumo" platform="Kumo-2"/>from link</message>`) {
		t.Fatalf("link author missing platform:\n%s", text)
	}
	ms := Messages(text)
	if len(ms) != 3 {
		t.Fatalf("parsed %d messages: %+v", len(ms), ms)
	}
	if ms[0].Who != "kumo" || ms[0].Platform != "" || ms[0].Words != "local" {
		t.Errorf("ms[0]: %+v", ms[0])
	}
	if ms[1].Who != "kumo" || ms[1].Platform != "Kumo-2" || ms[1].Words != "from link" {
		t.Errorf("ms[1]: %+v", ms[1])
	}
	if ms[2].Who != `a"b` || ms[2].Platform != `QQ & "Bot"` || ms[2].Words != `<quote id="2"/>from bot` {
		t.Errorf("ms[2]: %+v", ms[2])
	}
}
