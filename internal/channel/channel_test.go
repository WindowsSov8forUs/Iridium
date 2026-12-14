package channel

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kumoSleeping/iridium/internal/activity"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/store/storetest"
)

// records are sessions with a record of one block a line, offsets 10 apart, read 3 at a time
// (the latest: the last 3).
type records struct {
	mu     sync.Mutex
	blocks map[string][]api.Block
}

func (r *records) add(id string, b api.Block) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b.At = fmt.Sprintf("%d.0", len(r.blocks[id])*10)
	r.blocks[id] = append(r.blocks[id], b)
}

func (r *records) State(id string) (*api.SessionState, error) {
	if _, ok := r.blocks[id]; !ok {
		return nil, errors.New("no such session")
	}
	return &api.SessionState{Session: api.Session{ID: id, Agent: api.AgentClaude}, Model: "Opus 5.5"}, nil
}

func (r *records) Messages(id string, before, after int64, view api.RecordView) (api.MessagePage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	bs := r.blocks[id]
	if after < 0 && before < 0 { // the latest
		lo := max(len(bs)-3, 0)
		return api.MessagePage{Blocks: append([]api.Block{}, bs[lo:]...), Start: int64(lo * 10), End: int64(len(bs) * 10)}, nil
	}
	lo := min(int(max(after, 0)+9)/10, len(bs))
	hi := min(lo+3, len(bs))
	return api.MessagePage{Blocks: append([]api.Block{}, bs[lo:hi]...), Start: after, End: int64(hi * 10)}, nil
}

func (r *records) Full(id, at string) (string, error) { return "", errors.New("gone") }

func rig(t *testing.T) (*Service, *records, *store.Store) {
	t.Helper()
	// Its node "n1": its agents "n1/agent:<session>".
	st, err := store.Open(storetest.SeededAs(t, filepath.Join(t.TempDir(), "iridium.db"), "n1"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	r := &records{blocks: map[string][]api.Block{}}
	s := New(st, r, t.Logf)
	return s, r, st
}

// Building a channel preview must work even when the peer cannot answer
// session requests, including before its first snapshot arrives.
type noSessionReads struct {
	Sessions
	t *testing.T
}

func (r noSessionReads) State(id string) (*api.SessionState, error) {
	r.t.Errorf("unexpected live session lookup for %s", id)
	return nil, errors.New("peer unavailable")
}

func TestRemoteAgentNames(t *testing.T) {
	t.Parallel()
	s := New(nil, noSessionReads{t: t}, t.Logf)
	var snapshot *api.SessionState
	s.Far = func(string) (*api.SessionState, bool) { return snapshot, true }
	if got := s.Shown("remote"); got != "agent" {
		t.Fatalf("before the first snapshot: %q", got)
	}
	snapshot = &api.SessionState{Session: api.Session{ID: "remote", Agent: api.AgentClaude}, Model: "Opus 5.5"}
	if got := s.Shown("remote"); got != "Opus 5.5" {
		t.Fatalf("unnamed agent: %q", got)
	}
	snapshot.AgentName = "Ren"
	if got := s.Shown("remote"); got != "Ren" {
		t.Fatalf("named agent: %q", got)
	}
}

func texts(ms []Message) string {
	out := ""
	for _, m := range ms {
		out += fmt.Sprintf("%d:%s:%s ", m.Seq, m.Kind, m.Text)
	}
	return out
}

// What an agent writes in a turn is written in the channel that called it (docs/route.md): the
// message made as its turn began (of no words) takes its first words; written whole, it is no
// longer being written; its turn's last is final. Nothing of it is written in a channel under
// its session's id.
func TestBegin(t *testing.T) {
	s, r, _ := rig(t)
	r.blocks["s1"] = nil
	pre, err := s.BeginWork("room", "s1", Work{Running: true, At: 1})
	if err != nil || pre.Seq != 1 || pre.Kind != KindWork || pre.Author != "n1/agent:s1" || pre.D.Session != "s1" {
		t.Fatalf("begin work: %v %+v", err, pre)
	}
	m, err := s.Begin("room", "s1", "hel", true, pre.Seq)
	if err != nil || m.Seq != pre.Seq || m.Kind != KindSaid || !m.D.Writing || m.D.Work != nil {
		t.Fatalf("its first words: %v %+v", err, m)
	}
	if m, ok := s.Wrote("room", m.Seq, "hello"); !ok || m.Text != "hello" || m.D.Writing {
		t.Errorf("wrote: %v %+v", ok, m)
	}
	// Words of no message made for them: a message of their own, after.
	next, err := s.Begin("room", "s1", "and more", false, 0)
	if err != nil || next.Seq != 2 {
		t.Fatalf("next: %v %+v", err, next)
	}
	if fin := s.Final(next); !fin.D.Final {
		t.Error("not final")
	}
	w, err := s.BeginWork("room", "s1", Work{Steps: 1, Tool: "Bash", Running: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := s.SetWork("room", w.Seq, func(w *Work) { w.Steps++; w.Running = false }); !ok || got.D.Work.Steps != 2 {
		t.Errorf("work: %+v", got)
	}
	s.Forget("room", w.Seq)
	if ms, _ := s.List("room", 0, -1, 0); texts(ms) != "1:said:hello 2:said:and more " {
		t.Errorf("the channel: %s", texts(ms))
	}
	if n := s.End("s1"); n != 0 {
		t.Errorf("written under its session's id: %d", n)
	}
}

// What a person sends is said once; taken back, its number is not used again and the same input
// sent again is a new message.
func TestSay(t *testing.T) {
	s, _, _ := rig(t)
	m, isNew, err := s.Say(Message{ChannelMessage: store.ChannelMessage{Channel: "room", Author: "u1", Kind: KindUser, Text: "q", Ref: "in1"}})
	if err != nil || !isNew || m.Seq != 1 {
		t.Fatalf("said: %v %v %+v", err, isNew, m)
	}
	if _, isNew, _ := s.Say(Message{ChannelMessage: store.ChannelMessage{Channel: "room", Author: "u1", Kind: KindUser, Text: "q", Ref: "in1"}}); isNew {
		t.Error("said twice")
	}
	s.Unsay("room", 1)
	m, isNew, _ = s.Say(Message{ChannelMessage: store.ChannelMessage{Channel: "room", Author: "u1", Kind: KindUser, Text: "q", Ref: "in1"}})
	if !isNew || m.Seq != 2 {
		t.Errorf("after taking back: %v %+v", isNew, m)
	}
}

// What an agent has done since it last spoke is what its record has after its last words.
func TestDoing(t *testing.T) {
	s, r, _ := rig(t)
	r.add("s1", api.Block{Kind: api.BlockKindUser, Text: "go", ID: "in1"})
	r.add("s1", api.Block{Kind: api.BlockKindTool, Name: "Bash", Input: `{"command":"go test ./..."}`, Time: 1000})
	r.add("s1", api.Block{Kind: api.BlockKindAssistant, Text: "fixed", Time: 4000})
	r.add("s1", api.Block{Kind: api.BlockKindTool, Name: "Read", Input: `{"file_path":"/w/a.go"}`, Time: 5000})
	r.add("s1", api.Block{Kind: api.BlockKindTool, Name: "Edit", Input: `{"file_path":"/w/a.go","old_string":"a","new_string":"a\nb"}`, Time: 6000})
	if d := s.Doing("s1"); d.Read != 1 || d.Bash != 0 || len(d.Files) != 1 || d.Files[0].Add != 2 || d.First != 5000 {
		t.Errorf("doing: %+v", d)
	}
	r.add("s1", api.Block{Kind: api.BlockKindAssistant, Text: "read it"})
	if d := s.Doing("s1"); !d.Empty() {
		t.Errorf("after speaking: %+v", d)
	}
}

// Messages are found by their words: Chinese by any two characters in a row, paths by their
// parts, and by the files their agent changed.
func TestSearch(t *testing.T) {
	s, _, _ := rig(t)
	say := func(author, kind, text string, d Data) {
		if _, _, err := s.Say(Message{ChannelMessage: store.ChannelMessage{Channel: "room", Author: author, Kind: kind, Text: text}, D: d}); err != nil {
			t.Fatal(err)
		}
	}
	say("t1", KindUser, "看一下上下文压缩的权限问题", Data{})
	say("n1/agent:s1", KindSaid, "Fixed the Passkey gate.", Data{Session: "s1", Activity: &activity.Activity{Files: []activity.File{{Path: "/w/internal/store/store.go", Add: 1, Del: 1}}}})
	say("n1/agent:s1", KindSaid, "无关的一句", Data{Session: "s1"})
	for words, want := range map[string]string{
		"权限":         "1:user:看一下上下文压缩的权限问题 ",
		"上下文压缩":      "1:user:看一下上下文压缩的权限问题 ",
		"压缩 权限":      "1:user:看一下上下文压缩的权限问题 ",
		"文上":         "",
		"passkey":    "2:said:Fixed the Passkey gate. ",
		"pass":       "2:said:Fixed the Passkey gate. ",
		"store.go":   "2:said:Fixed the Passkey gate. ",
		"gate 权限":    "",
		"句":          "3:said:无关的一句 ",
		`"; DROP --`: "",
	} {
		ms, err := s.Search("room", words, 0)
		if err != nil || texts(ms) != want {
			t.Errorf("%q: %v %q, want %q", words, err, texts(ms), want)
		}
	}
	// Taken back: not found.
	s.Unsay("room", 1)
	if ms, _ := s.Search("room", "权限", 0); len(ms) != 0 {
		t.Errorf("found what was taken back: %s", texts(ms))
	}
}

// A channel index read before the upgrade must reflect its changes immediately.
func TestUpgradeCachedNames(t *testing.T) {
	s, _, st := rig(t)
	for _, id := range []string{"a", "b"} {
		if _, err := st.Show("claude", id); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetAgentCalled("a", "Mio"); err != nil {
		t.Fatal(err)
	}
	if err := st.KeepOldNick("b", "Mio"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.NicksToNames(); err != nil {
		t.Fatal(err)
	}
	if s.Name("a") != "Mio" || s.Name("b") != "Mio" {
		t.Fatal("missing pre-upgrade names")
	}
	if err := st.UpgradeActiveNames(func(id string) int64 {
		if id == "b" {
			return 2
		}
		return 1
	}); err != nil {
		t.Fatal(err)
	}
	if s.Name("a") != "" || s.Name("b") != "Mio" {
		t.Fatalf("after upgrade: %q %q", s.Name("a"), s.Name("b"))
	}
}

// Agent names belong to a node. An explicit channel nickname stays in its channel.
func TestSubscriptions(t *testing.T) {
	s, r, st := rig(t)
	for _, id := range []string{"a", "b", "c"} {
		r.blocks[id] = nil
		if _, err := st.Show("claude", id); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"x", "y"} {
		if err := s.Create(store.Channel{ID: id, Cwd: "/w"}); err != nil {
			t.Fatal(err)
		}
	}
	if s.In("x", "b") || s.In("a", "a") || len(s.Of("b")) != 0 {
		t.Fatalf("before anyone joined")
	}
	if ms, err := s.Members("a"); !errors.Is(err, ErrChannel) || ms != nil {
		t.Errorf("a session's members: %+v %v", ms, err)
	}
	if _, err := s.Join("a", "b", nil, "", false); !errors.Is(err, ErrChannel) {
		t.Errorf("joining a session: %v", err)
	}
	m, err := s.Join("x", "b", nil, "", false)
	if err != nil || m.Nick != "" || m.Triggers != "[]" {
		t.Fatalf("join: %+v %v", m, err)
	}
	// No name yet: shown by its model's, never named by it.
	if ms, err := s.Named("x"); err != nil || len(ms) != 2 || ms[1].Name != "" || ms[1].Called() != "" || ms[1].Shown() != "Opus 5.5" || s.Name("b") != "" || s.Shown("b") != "Opus 5.5" {
		t.Fatalf("named alone: %+v %v", ms, err)
	}
	if _, err := s.Join("x", "b", nil, "", false); !errors.Is(err, ErrMember) {
		t.Errorf("joining twice: %v", err)
	}
	if _, err := s.Join("x", "a", nil, "", false); err != nil {
		t.Fatal(err)
	}
	ms, err := s.Named("x")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 3 || ms[0].Member != Everyone || ms[1].Session != "b" || ms[2].Nick != "" || ms[2].Session != "a" || ms[2].Shown() != "Opus 5.5" {
		t.Fatalf("members: %+v", ms)
	}
	if err := s.SetName("b", "Rin"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetName("a", "rin"); !errors.Is(err, ErrNickTaken) || s.Name("a") != "" {
		t.Fatalf("duplicate name: %v", err)
	}
	if err := s.SetName("a", "Haku"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Join("y", "a", EveryoneOn, "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Join("y", "c", nil, "Rin", false); !errors.Is(err, ErrNickTaken) || s.In("y", "c") {
		t.Fatalf("taking an active name outside its channel: %v", err)
	}
	if _, err := s.Join("y", "c", nil, "Kai", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Join("x", "c", nil, "", false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMemberNick("x", "c", "RIN"); !errors.Is(err, ErrNickTaken) {
		t.Fatalf("taking another name: %v", err)
	}
	if err := s.SetMemberNick("x", "c", "Rin-5"); err != nil {
		t.Fatal(err)
	}
	if err := s.Leave("x", ident.AgentOf(st.Node(), "b")); err != nil {
		t.Fatal(err)
	}
	if s.ShownIn("x", "c") != "Rin-5" {
		t.Fatal("lost explicit nickname")
	}
	if _, err := s.Join("x", "b", nil, "", false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMemberNick("x", "c", ""); err != nil {
		t.Fatal(err)
	}
	// One another Iridium runs: its name is that one's, none set here; its name in a channel
	// here is this one's, as anyone's.
	s.Far = func(id string) (*api.SessionState, bool) {
		if id != "c" {
			return nil, false
		}
		return &api.SessionState{Session: api.Session{ID: "c"}, AgentName: "Haku"}, true
	}
	if s.Name("c") != "Haku" || s.ShownIn("x", "c") != "Haku" || s.ShownIn("y", "c") != "Kai" {
		t.Errorf("another Iridium's: %q %q %q", s.Name("c"), s.ShownIn("x", "c"), s.ShownIn("y", "c"))
	}
	if err := s.SetName("c", "Kai"); !errors.Is(err, ErrFarNick) {
		t.Errorf("set here: %v", err)
	}
	if err := s.SetMemberNick("x", "c", "Mio"); err != nil || s.ShownIn("x", "c") != "Mio" {
		t.Errorf("its name here: %v", err)
	}
	s.Far = nil
	if err := s.Leave("x", ident.AgentOf(s.st.Node(), "c")); err != nil {
		t.Fatal(err)
	}
	// Any agent leaves, the one it was started for too.
	if err := s.Leave("x", ident.AgentOf(s.st.Node(), "b")); err != nil || s.In("x", "b") {
		t.Errorf("leave: %v", err)
	}
	if err := s.Leave("x", ident.AgentOf(s.st.Node(), "b")); !errors.Is(err, ErrNoMember) {
		t.Errorf("leaving twice: %v", err)
	}

	// A channel made, renamed, taken away.
	if err := s.Create(store.Channel{ID: "room", Name: "Room", Cwd: "/w"}); err != nil {
		t.Fatal(err)
	}
	if c, ok := s.Channel("room"); !ok || c.Name != "Room" || s.In("room", "room") {
		t.Fatalf("channel: %+v %v", c, ok)
	}
	if ms, err := s.Members("room"); err != nil || len(ms) != 1 || ms[0].Member != Everyone || len(s.Agents("room")) != 0 {
		t.Errorf("a new channel's members: %+v, %v", ms, err)
	}
	if _, err := s.Join("room", "a", nil, "", false); err != nil || fmt.Sprint(s.Agents("room")) != "[a]" {
		t.Errorf("joining a channel: %v %v", err, s.Agents("room"))
	}
	if _, _, err := s.Say(Message{ChannelMessage: store.ChannelMessage{Channel: "room", Author: "web", Kind: KindUser, Text: "hi"}}); err != nil || s.End("room") != 1 {
		t.Errorf("say: %v", err)
	}
	if err := s.Update("a", new("A"), "", nil); !errors.Is(err, ErrChannel) {
		t.Errorf("renaming a session: %v", err)
	}
	if err := s.Remove("room"); err != nil || fmt.Sprint(s.Of("a")) != "[x y]" {
		t.Errorf("remove: %v %v", err, s.Of("a"))
	}
	if _, ok := s.Channel("room"); ok {
		t.Errorf("still there")
	}
	// Reading the store anew gives the same.
	s2 := New(st, r, t.Logf)
	if s2.Name("b") != "Rin" || fmt.Sprint(s2.Of("a")) != "[x y]" || s2.ShownIn("y", "a") != "Haku" {
		t.Errorf("read anew: %q %v", s2.Name("b"), s2.Of("a"))
	}
}

// A row's subscriptions as it keeps them (a person's "all"), and checked as they are set: the
// event names from before them as theirs now.
func TestTriggersOf(t *testing.T) {
	for raw, want := range map[string]string{
		"all":                              `[{"message":{"from":["*"]}}]`,
		"[]":                               `[]`,
		"":                                 `[]`,
		`[{"event":["join"],"text":"hi"}]`: `[{"event":["join"],"text":"hi"}]`,
	} {
		if got := EncodeTriggers(TriggersOf(raw)); got != want {
			t.Errorf("%q: %s, want %s", raw, got, want)
		}
	}
	on, err := CleanOn([]api.Trigger{{Event: []string{"people", "join"}}, {Message: &api.MessageTrigger{Words: []string{" a ", "a"}}}}, "n1/agent:me")
	if err != nil || EncodeTriggers(on) != `[{"event":["join"]},{"message":{"words":["a"]}}]` {
		t.Fatalf("%s %v", EncodeTriggers(on), err)
	}
	// "agent:*" is every agent; a script has a command, an agent none (kumo, 2026-12-07).
	if on, err := CleanOn([]api.Trigger{{Message: &api.MessageTrigger{From: []string{"agent:*"}}}}, "n1/agent:me"); err != nil || len(on) != 1 {
		t.Errorf("agent:*: %v", err)
	}
	if on, err := CleanOn([]api.Trigger{{Command: "/go"}, {Event: []string{"people"}}}, "n1/script:x"); err != nil || EncodeTriggers(on) != `[{"command":"go"},{"event":["join"]}]` {
		t.Errorf("a script's: %s %v", EncodeTriggers(on), err)
	}
	for _, gone := range []string{"leave", "rename", "wake", "error", "ask", "recv", "script", "on"} {
		for _, self := range []string{"n1/agent:me", "n1/script:x"} {
			_, err := CleanOn([]api.Trigger{{Event: []string{"join", gone}}}, self)
			if !errors.Is(err, ErrOn) || !strings.Contains(err.Error(), `{event: ["join"]}`) || strings.Contains(err.Error(), "{command}") != (self == "n1/script:x") {
				t.Errorf("%s of %s: %v", gone, self, err)
			}
		}
	}
	if _, err := CleanOn([]api.Trigger{{Command: "go"}}, "n1/agent:me"); !errors.Is(err, ErrOn) || !strings.Contains(err.Error(), "{cron}") {
		t.Errorf("an agent's command: %v", err)
	}
	for _, bad := range [][]api.Trigger{
		{{Event: []string{"joinn"}}},
		{{Message: &api.MessageTrigger{From: []string{"n1/agent:me"}}}},
		{{Cron: "61 * * * *"}},
		{{Cron: "0 9 * * *", Command: "x"}},
		{{}},
	} {
		if _, err := CleanOn(bad, "n1/agent:me"); !errors.Is(err, ErrOn) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

// A member that leaves is no longer among those whose words wake the others of the channel; a
// subscription that named it alone goes with it (one of no sender left would be from anyone).
// What was left so before is swept once (UnsubscribeGone).
func TestLeaveUnsubscribes(t *testing.T) {
	s, _, st := rig(t)
	if err := s.Create(store.Channel{ID: "x"}); err != nil {
		t.Fatal(err)
	}
	a, b, c := ident.AgentOf(s.st.Node(), "a"), ident.AgentOf(s.st.Node(), "b"), ident.AgentOf(s.st.Node(), "c")
	for _, id := range []string{"a", "b", "c"} {
		if _, err := s.Join("x", id, nil, "", false); err != nil {
			t.Fatal(err)
		}
	}
	on := []api.Trigger{
		{Message: &api.MessageTrigger{From: []string{b, "ir_web/kumo", c}}},
		{Message: &api.MessageTrigger{From: []string{b}, Words: []string{"hey"}}},
		{Message: &api.MessageTrigger{Words: []string{"all"}}},
	}
	if _, err := s.Change("x", a, nil, &on, nil); err != nil {
		t.Fatal(err)
	}
	froms := func() string {
		ms, _ := s.Members("x")
		out := ""
		for _, m := range ms {
			if m.Member == a {
				for _, t := range m.On() {
					out += fmt.Sprint(t.Message.From, t.Message.Words, " ")
				}
			}
		}
		return out
	}
	if err := s.Leave("x", b); err != nil {
		t.Fatal(err)
	}
	if got, want := froms(), fmt.Sprint([]string{"ir_web/kumo", c}, []string(nil), " ", []string(nil), []string{"all"}, " "); got != want {
		t.Fatalf("after b left: %s, want %s", got, want)
	}
	// Left so before: the row gone, the others' subscriptions as they were.
	if _, err := st.RemoveChannelMember("x", c); err != nil {
		t.Fatal(err)
	}
	s.Reread()
	if n, err := s.UnsubscribeGone(); err != nil || n != 1 {
		t.Fatalf("swept: %d %v", n, err)
	}
	if got, want := froms(), fmt.Sprint([]string{"ir_web/kumo"}, []string(nil), " ", []string(nil), []string{"all"}, " "); got != want {
		t.Fatalf("after the sweep: %s, want %s", got, want)
	}
}
