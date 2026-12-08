package assemble

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "write the golden files")

// golden: got is testdata/name.golden, or is written there with -update.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (go test -run %s -update)", err, t.Name())
	}
	if string(want) != got {
		t.Errorf("%s:\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

// typicalSelf is a typical agent: Claude with ir at the host, no nick yet (it goes by its
// model's name), one memory.
var typicalSelf = Self{Session: "2a13937e-0000-4000-8000-000000000001", Name: "Opus 5.5", Ir: "Kumo", Machine: "kumo-linux", OS: "linux",
	Dir: "/home/k/ir", Lang: "zh", IR: true, Auto: true, Memory: []Memory{{At: 1764000000000, From: "ir 问题 #12", Text: "kumo wants short UI copy"}}}

// A typical agent's first time, for reviewers to read whole (testdata/typical.*.golden), and its
// next call in the same channel.
func TestTypicalGolden(t *testing.T) {
	t.Parallel()
	golden(t, "typical.system", System(typicalSelf).String())
	first := Of(IridiumPart(Iridium{TodoName: true}), ChannelPart(Channel{ID: "88baf9d5-0000-4000-8000-000000000002", Name: "ir 问题", Pull: true, TodoTitle: false,
		Members: []Member{{Name: "kumo", ID: "kumo"}, {Name: "Opus 5.5", ID: "agent:2a13937e-0000-4000-8000-000000000001"}, {Name: "Haku", ID: "agent:5f3c0000-0000-4000-8000-000000000003"}},
		Msgs:    []Msg{{Seq: 2, Author: "kumo", Body: "CI is red since this morning"}, {Seq: 3, Author: "kumo", Body: `<at name="Opus 5.5"/> why does the build fail?`}}}))
	golden(t, "typical.first", first.String())
	next := Of(IridiumPart(Iridium{}), ChannelPart(Channel{ID: "88baf9d5-0000-4000-8000-000000000002", Pull: true,
		Msgs: []Msg{{Seq: 7, Author: "kumo", Body: `<at name="Opus 5.5"/> and the lint?`}}}))
	golden(t, "typical.next", next.String())
	t.Logf("system %d, first %d, next %d characters", Chars(System(typicalSelf).String()), Chars(first.String()), Chars(next.String()))
}

// An agent invited by kumo (testdata/greet.golden): asked to greet in its <iridium>, its join
// among the channel's words; and the next time, who joined, left and was renamed meanwhile
// among the messages (testdata/events.golden), for reviewers to read whole.
func TestEventsGolden(t *testing.T) {
	t.Parallel()
	const ch = "88baf9d5-0000-4000-8000-000000000002"
	greet := Of(IridiumPart(Iridium{Events: []string{Greet("kumo")}}), ChannelPart(Channel{ID: ch, Name: "ir 问题", Pull: true,
		Members: []Member{{Name: "kumo", ID: "kumo"}, {Name: "Haku", ID: "agent:5f3c0000-0000-4000-8000-000000000003"}, {Name: "Mio", ID: "agent:2a13937e-0000-4000-8000-000000000001"}},
		Msgs: []Msg{{Seq: 2, Author: "kumo", Body: "CI is red since this morning"}, {Seq: 3, Event: &Event{Type: "join", By: "kumo", Nick: "Mio"}}}}))
	golden(t, "greet", greet.String())
	next := Of(IridiumPart(Iridium{}), ChannelPart(Channel{ID: ch, Pull: true,
		Msgs: []Msg{{Seq: 5, Event: &Event{Type: "join", By: "kumo", Nick: "Rin"}}, {Seq: 6, Event: &Event{Type: "rename", By: "Rin", Nick: "Rina", From: "Rin"}},
			{Seq: 7, Event: &Event{Type: "leave", By: "kumo", Nick: "Haku"}}, {Seq: 8, Author: "kumo", Body: `<at name="Mio"/> and the lint?`}}}))
	golden(t, "events", next.String())
	if Greet("") != "You were added to this channel: greet everyone in a sentence or two, saying who you are." {
		t.Errorf("no inviter: %q", Greet(""))
	}
}

// Where an agent's output goes, for reviewers to read whole (testdata/work.golden): compacted,
// its turn's channel another than its last's, a call of another channel joining its turn; and its
// ir into its own work channel answered (testdata/posted.golden).
func TestWorkChannelGolden(t *testing.T) {
	t.Parallel()
	const ch, other = "88baf9d5-0000-4000-8000-000000000002", "4c0ffee0-0000-4000-8000-000000000004"
	work := Of(IridiumPart(Iridium{Events: []string{Compacted("ir 问题"), WorkMoved("ir 问题", "release", other), JoinedFrom("release", other, "ir 问题")}}),
		ChannelPart(Channel{ID: other, Pull: true, Msgs: []Msg{{Seq: 9, Author: "kumo", Body: `<at name="Mio"/> tag it?`}}}))
	golden(t, "work", work.String())
	posted := PostedInWork(Of(ChannelPart(Channel{ID: ch, Pull: true, Msgs: []Msg{{Seq: 8, Author: "kumo", Body: "and the lint?"}}})))
	golden(t, "posted", posted.String())
	if got := PostedInWork(Injection{}).String(); got != "This is your work channel; you need not post here with this command." {
		t.Errorf("nothing unseen: %q", got)
	}
}

// The computers of the person a turn is for, for reviewers to read whole (testdata/computers.golden):
// by the names ir sh takes, each one's system, one not connected said so; with the events after
// it, the line a call of another channel ends with last. None: said so.
func TestComputersGolden(t *testing.T) {
	t.Parallel()
	const ch = "88baf9d5-0000-4000-8000-000000000002"
	line := ComputersLine("kumo", []Computer{{Name: "host", OS: "linux"}, {Name: "kumodeMacBoo", OS: "darwin"}, {Name: "kumo-win", OS: "windows", Offline: true}, {Name: "box"}})
	got := Of(IridiumPart(Iridium{Computers: line, Events: []string{Compacted("ir 问题")}}),
		ChannelPart(Channel{ID: ch, Pull: true, Msgs: []Msg{{Seq: 9, Author: "kumo", Body: `<at name="Mio"/> run it on the Mac`}}}))
	golden(t, "computers", got.String())
	if got := ComputersLine("a<b", nil); got != "a&lt;b has no computer joined here." {
		t.Errorf("none: %q", got)
	}
}
