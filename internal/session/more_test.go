package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

var bg = context.Background()

func (r *rig) inLog(id string) string {
	b, _ := os.ReadFile(filepath.Join(r.cfg.StatePath(), "hold", id, hold.FileInLog))
	return string(b)
}

func said(s *api.SessionState, text string) bool { return s.Last != nil && s.Last.Text == text }

// Only the second model in this account offers persistent. A change of model must
// change which levels can be selected, including a switch back to the default.
func TestCodexModelEffort(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	file := filepath.Join(filepath.Dir(r.cfg.Programs["codex"]), testagent.CodexModels)
	if err := os.WriteFile(file, []byte("gpt-6.2-astra\ngpt-6.3-astra:persistent\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	id, err := r.m.Create(ctx, api.NewSession{Agent: api.AgentCodex, Cwd: r.cwd, Model: "gpt-6.3-astra", Effort: "persistent"}, "web")
	if err != nil {
		t.Fatal(err)
	}
	st := r.waitState(id, "Codex models", func(s *api.SessionState) bool { return len(s.Models) > 0 })
	if st.EffortNow != "persistent" {
		t.Fatalf("started at %q", st.EffortNow)
	}
	for _, model := range []string{"gpt-6.2-astra", ""} {
		if err := r.m.SetModel(ctx, id, model); err != nil {
			t.Fatal(err)
		}
		if err := r.m.SetEffort(ctx, id, "persistent"); !errors.Is(err, ErrBadRequest) {
			t.Fatalf("model %q: expected rejection of persistent, got %v", model, err)
		}
	}
	if err := r.m.SetModel(ctx, id, "gpt-6.3-astra"); err != nil {
		t.Fatal(err)
	}
	if err := r.m.SetEffort(ctx, id, "persistent"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.m.Send(ctx, id, "hello", "web"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "Codex turn/start", func() bool {
		for line := range strings.Lines(r.inLog(id)) {
			_, frame, _ := strings.Cut(line, " ")
			var msg struct {
				Method string
				Params struct{ Model, Effort string }
			}
			if json.Unmarshal([]byte(frame), &msg) == nil && msg.Method == "turn/start" {
				if msg.Params.Model != "gpt-6.3-astra" || msg.Params.Effort != "persistent" {
					t.Fatalf("turn/start: %+v", msg.Params)
				}
				return true
			}
		}
		return false
	})
	h, err := r.m.get(id)
	if err != nil {
		t.Fatal(err)
	}
	turn := func(method string) {
		h.mu.Lock()
		thread := h.meta.AgentID
		h.mu.Unlock()
		b, _ := json.Marshal(map[string]any{"method": method, "params": map[string]any{"threadId": thread, "turn": map[string]string{"id": "running"}}})
		h.drv.Feed(b, false)
	}
	turn("turn/started")
	if err := r.m.SetModel(ctx, id, "gpt-6.2-astra"); err != nil {
		t.Fatal(err)
	}
	st, err = r.m.State(id)
	if err != nil || st.Pick != "gpt-6.2-astra" || st.Model != "gpt-6.3-astra" || st.ModelWait != "turn_end" {
		t.Fatalf("during turn: model=%q pick=%q wait=%q err=%v", st.Model, st.Pick, st.ModelWait, err)
	}
	turn("turn/completed")
	st, err = r.m.State(id)
	if err != nil || st.Model != "gpt-6.2-astra" || st.ModelWait != "" {
		t.Fatalf("after turn: model=%q wait=%q err=%v", st.Model, st.ModelWait, err)
	}
}

// A launch-only model chosen during a turn must not replace the running
// model until the new process reports it.
func TestDshModelWait(t *testing.T) {
	r := newRig(t, nil)
	const id = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	const old = "deepseek-official/deepseek-flash"
	const next = "deepseek-official/deepseek-v4-pro"
	h := r.m.newHosted(meta{ID: id, Agent: api.AgentDsh, Cwd: r.cwd, Model: old})
	h.live, h.turn = true, agent.Running
	r.m.mu.Lock()
	r.m.hosted[id] = h
	r.m.mu.Unlock()
	h.show()
	if err := r.m.SetModel(t.Context(), id, next); err != nil {
		t.Fatal(err)
	}
	st, err := r.m.State(id)
	if err != nil {
		t.Fatal(err)
	}
	if st.Model != old || st.Pick != next || st.ModelWait != "turn_end" {
		t.Fatalf("during turn: %q %q %q", st.Model, st.Pick, st.ModelWait)
	}
	h.ended(nil, false)
	st, err = r.m.State(id)
	if err != nil {
		t.Fatal(err)
	}
	if st.Model != next || st.Pick != next || st.ModelWait != "" {
		t.Fatalf("stopped: model=%q pick=%q wait=%q", st.Model, st.Pick, st.ModelWait)
	}
}

// A message sent while a turn runs waits for it, then goes as the next turn; one can be steered
// into the running turn, edited or deleted meanwhile.
func TestQueue(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	id, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "one HOLD"}, "网页")
	r.waitState(id, "the turn", func(s *api.SessionState) bool { return s.Status == api.StatusRunning })
	a, queued, err := r.m.SendWith(bg, id, "two", "网页", false)
	if err != nil || !queued {
		t.Fatalf("queued %v: %v", queued, err)
	}
	b, _, _ := r.m.SendWith(bg, id, "three", "网页", false)
	c, _, _ := r.m.SendWith(bg, id, "gone", "网页", false)
	s, _ := r.m.State(id)
	if len(s.Queue) != 3 || s.Queue[0].ID != a || s.Queue[0].From != "网页" || s.Queue[0].Paused {
		t.Fatalf("queue: %+v", s.Queue)
	}
	if err := r.m.EditQueued(id, b, "three, edited"); err != nil {
		t.Fatal(err)
	}
	if err := r.m.DeleteQueued(id, c); err != nil {
		t.Fatal(err)
	}
	if err := r.m.DeleteQueued(id, c); err != store.ErrNoInput {
		t.Errorf("deleted twice: %v", err)
	}
	// Steered, "two" joins the HOLD turn and ends it; the edited "three" waits for its end. HOLD,
	// not WAIT: WAIT's half second ran out under load before "two" was steered.
	if err := r.m.Steer(bg, id, a); err != nil {
		t.Fatal(err)
	}
	s = r.waitState(id, "the next turn", func(s *api.SessionState) bool { return said(s, "ok: three, edited") && s.Status == api.StatusIdle })
	if len(s.Queue) != 0 {
		t.Errorf("queue after: %+v", s.Queue)
	}
	var texts []string
	for _, b := range r.messages(id) {
		texts = append(texts, b.Text)
	}
	if got := strings.Join(texts, "|"); got != "one HOLD|two|ok: one HOLD|ok: two|three, edited|ok: three, edited" {
		t.Errorf("blocks: %s", got)
	}
	if strings.Contains(r.inLog(id), "gone") {
		t.Error("a deleted message was sent")
	}
	// Steer: true joins at once. "four HOLD" goes straight too: the fake writes its transcript
	// ahead of out.log, so the turn above may not have ended for the driver yet, and a plain send
	// would wait in the queue behind it. HOLD runs until "five" joins it, on a slow machine too.
	r.m.SendWith(bg, id, "four HOLD", "网页", true)
	r.waitState(id, "the turn", func(s *api.SessionState) bool { return s.Status == api.StatusRunning })
	if _, queued, err := r.m.SendWith(bg, id, "five", "网页", true); queued || err != nil {
		t.Errorf("steer: queued %v, %v", queued, err)
	}
	// "five" is the fifth message: no title goes after it here (a channel's title is put after a
	// channel's message, by the server); the user's block is the words alone.
	r.waitState(id, "the joined reply", func(s *api.SessionState) bool { return said(s, "ok: five") })
	if strings.Contains(r.inLog(id), "title:") {
		t.Errorf("a title after five: %s", r.inLog(id))
	}
	if b := r.messages(id); !slices.ContainsFunc(b, func(b api.Block) bool { return b.Text == "five" }) {
		t.Errorf("five's block: %+v", b[len(b)-4:])
	}
	if b := r.messages(id); b[len(b)-2].Text != "ok: four HOLD" {
		t.Errorf("five did not join four's turn: %+v", b[len(b)-4:])
	}
}

// Idle with paused messages, the next message releases them first, in their order: nothing
// continues a paused queue but going on (kumo, 2026-11-19).
func TestPausedGoFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	id, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "one HOLD"}, "网页")
	r.waitState(id, "the turn", func(s *api.SessionState) bool { return s.Status == api.StatusRunning })
	r.m.SendWith(bg, id, "two", "网页", false)
	r.m.SendWith(bg, id, "three", "网页", false)
	if err := r.m.Interrupt(bg, id); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the queue paused", func(s *api.SessionState) bool {
		return s.Status == api.StatusIdle && len(s.Queue) == 2 && s.Queue[0].Paused && s.Queue[1].Paused
	})
	// As the server sends: it would join a running turn; there is none.
	if _, queued, err := r.m.SendWith(bg, id, "four", "网页", true); err != nil || queued {
		t.Fatalf("the next message: queued %v, %v", queued, err)
	}
	if s, _ := r.m.State(id); len(s.Queue) != 0 {
		t.Errorf("queue after the next message: %+v", s.Queue)
	}
	if q, _ := r.store.Queued(id); len(q) != 0 {
		t.Errorf("stored: %+v", q)
	}
	r.waitState(id, "the last reply", func(s *api.SessionState) bool { return said(s, "ok: four") && s.Status == api.StatusIdle })
	var got []string
	for _, b := range r.messages(id) {
		if b.Text == "two" || b.Text == "three" || b.Text == "four" {
			got = append(got, b.Text)
		}
	}
	if strings.Join(got, "|") != "two|three|four" {
		t.Errorf("order: %q", got)
	}
	in := r.inLog(id)
	if two, three, four := strings.Index(in, "two"), strings.Index(in, "three"), strings.Index(in, "four"); two < 0 || two > three || three > four {
		t.Errorf("written to the agent out of order: %d %d %d", two, three, four)
	}
}

func TestSettings(t *testing.T) {
	t.Parallel()
	r := newRig(t, func(c *config.Config, _ *Options) { c.Modes = map[string]string{"claude": "acceptEdits"} })
	id, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "hi"}, "网页")
	s := r.waitState(id, "the reply", func(s *api.SessionState) bool { return said(s, "ok: hi") })
	if s.Mode != "acceptEdits" || len(s.Models) != 2 || len(s.Modes) != 6 || len(s.Efforts) != 5 {
		t.Fatalf("state: mode %q models %v modes %v efforts %v", s.Mode, s.Models, s.Modes, s.Efforts)
	}
	// The commands every session has, for the palette, without words (the page says them in its
	// language); the agent's argument hint kept.
	var names []string
	for _, c := range s.Commands {
		names = append(names, c.Name)
	}
	if strings.Join(names, " ") != "clear compact context usage model effort mode" || s.Commands[1] != (api.Command{Name: "compact", ArgumentHint: "<instructions>"}) {
		t.Fatalf("commands: %+v", s.Commands)
	}
	// The default mode changed while it runs: the next new session takes it.
	tu := r.m.Tuned()
	tu.Modes = map[string]string{"claude": "plan"}
	r.m.Tune(tu)
	id2, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "hi"}, "网页")
	if s2 := r.waitState(id2, "the reply", func(s *api.SessionState) bool { return said(s, "ok: hi") }); s2.Mode != "plan" {
		t.Fatalf("tuned default mode: %q", s2.Mode)
	}
	if err := r.m.SetModel(bg, id, "haiku"); err != nil {
		t.Fatal(err)
	}
	if err := r.m.SetMode(bg, id, "plan"); err != nil {
		t.Fatal(err)
	}
	if err := r.m.SetEffort(bg, id, "high"); err != nil {
		t.Fatal(err)
	}
	if err := r.m.SetMode(bg, id, "nope"); err == nil {
		t.Error("set an unknown mode")
	}
	in := r.inLog(id)
	for _, want := range []string{`"model":"haiku","subtype":"set_model"`, `"mode":"plan","subtype":"set_permission_mode"`, `"settings":{"effortLevel":"high","ultracode":false},"subtype":"apply_flag_settings"`} {
		if !strings.Contains(in, want) {
			t.Errorf("in.log lacks %s", want)
		}
	}
	s, _ = r.m.State(id)
	if s.Mode != "plan" || s.Effort != "high" {
		t.Errorf("state: %+v", s)
	}
	// Remembered: the next process starts with them.
	r.m.Stop(bg, id)
	s = r.waitState(id, "the stop", func(s *api.SessionState) bool { return !s.Live })
	// What the process applied went with it: haiku's "cannot" no longer holds the switch.
	if s.Ultracode == nil || !s.Ultracode.Available || s.Ultracode.Active || s.Ultracode.On {
		t.Errorf("stopped: %+v", s.Ultracode)
	}
	r.m.Send(bg, id, "again", "网页")
	r.waitState(id, "the second reply", func(s *api.SessionState) bool { return said(s, "ok: again") })
	spec, _ := os.ReadFile(filepath.Join(r.cfg.StatePath(), "hold", id, hold.FileSpec))
	for _, want := range []string{`"--model","haiku"`, `"--permission-mode","plan"`, `"--effort","high"`} {
		if !strings.Contains(string(spec), want) {
			t.Errorf("spec lacks %s: %s", want, spec)
		}
	}
}

// "Always allow" remembers the tool and pattern; the next matching ask is answered by itself.
func TestAlwaysAllow(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	var mu sync.Mutex
	var notes []Notice
	r.m.Watch(func(n Notice) { mu.Lock(); notes = append(notes, n); mu.Unlock() })
	id, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "please ASKASK"}, "网页")
	s := r.waitState(id, "the ask", func(s *api.SessionState) bool { return s.Status == api.StatusWaiting })
	card := s.Asks[0].Card
	if card == nil || card.Kind != "permission" || card.Summary[0] != "ls" || len(card.Options) != 3 || card.Options[2].ID != OptionAlways {
		t.Fatalf("card: %+v", card)
	}
	if err := r.m.AnswerCard(bg, api.CardAnswer{Card: card.ID, Option: OptionAlways}); err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the reply", func(s *api.SessionState) bool { return said(s, "ok: please ASKASK") })
	if rules, _ := r.m.Rules(id); len(rules) != 1 || rules[0] != (api.AllowRule{Tool: "Bash", Pattern: "ls *"}) {
		t.Errorf("rules: %+v", rules)
	}
	mu.Lock()
	asks := 0
	for _, n := range notes {
		if n.Kind == NoticeAsk {
			asks++
		}
	}
	mu.Unlock()
	if asks != 1 {
		t.Errorf("%d asks told; the second should have been answered by the rule", asks)
	}
	if err := r.m.AnswerCard(bg, api.CardAnswer{Card: card.ID, Option: OptionAllow}); err == nil {
		t.Error("answered a card no longer open")
	}
}

func TestRuleMatches(t *testing.T) {
	t.Parallel()
	ask := func(tool, cmd string) api.Ask {
		return api.Ask{Kind: "permission", Tool: tool, Input: map[string]any{"command": cmd, "file_path": cmd}}
	}
	for _, c := range []struct {
		rule store.AllowRule
		ask  api.Ask
		want bool
	}{
		{store.AllowRule{Tool: "Bash", Pattern: "git status *"}, ask("Bash", "git status -s"), true},
		{store.AllowRule{Tool: "Bash", Pattern: "git status *"}, ask("Bash", "git status; rm -rf ~"), false},
		{store.AllowRule{Tool: "Bash", Pattern: "git status *"}, ask("Bash", "git log"), false},
		{store.AllowRule{Tool: "Bash", Pattern: "npm test:*"}, ask("Bash", "npm test -- -v"), true},
		{store.AllowRule{Tool: "Bash", Pattern: "ls *"}, ask("Bash", "ls -la | sh"), false},
		{store.AllowRule{Tool: "Edit", Pattern: ""}, ask("Edit", "/a/b"), true},
		{store.AllowRule{Tool: "Edit", Pattern: "/a/*"}, ask("Edit", "/a/b/c"), true},
		{store.AllowRule{Tool: "Edit", Pattern: "/a/*"}, ask("Write", "/a/b"), false},
	} {
		if got := ruleMatches(c.rule, c.ask); got != c.want {
			t.Errorf("%+v on %v: %v", c.rule, c.ask.Input, got)
		}
	}
}

// An agent naming its session or a channel it is in (ir api channel.update channel_id=<id>
// data.name=…, the older ir rename) is never asked about; anything chained to it is, and so is
// self, which ir takes no more.
func TestRenamesOnly(t *testing.T) {
	t.Parallel()
	in := func(ch string) bool { return ch == "s1" || ch == "c1" }
	for cmd, want := range map[string]bool{
		`ir rename "会话命名"`:      true,
		`ir rename x`:           true,
		`ir rename`:             false,
		`ir rename x; rm -rf ~`: false,
		`ir rename x && ls`:     false,
		`ir rename $(cat f)`:    false,
		`ir rename x > f`:       false,
		"ir rename x\nls":       false,
		`ir ls`:                 false,
		`irx rename x`:          false,
		`ir api channel.update channel_id=s1 data.name="会话 命名"`:                true,
		`ir api channel.update data.name=x channel_id=c1`:                      true,
		`ir api channel.update channel_id=s1`:                                  false,
		`ir api channel.update channel_id=1a2b data.name=x`:                    false,
		`ir api channel.update channel_id=self data.name=x`:                    false,
		`ir api channel.update data.name=x`:                                    false,
		`ir api channel.update channel_id=s1 channel_id=x data.name=x`:         false,
		`ir api channel.update channel_id=s1 data.name=x _data.archived:=true`: false,
		`ir api channel.update channel_id=s1 data.name=x && rm -rf ~`:          false,
		`ir api message.create channel_id=s1 data.name=x`:                      false,
	} {
		if got := renamesOnly(api.Ask{Kind: "permission", Tool: "Bash", Input: map[string]any{"command": cmd}}, in); got != want {
			t.Errorf("%q: %v", cmd, got)
		}
	}
	if renamesOnly(api.Ask{Kind: "question", Input: map[string]any{"command": "ir rename x"}}, in) {
		t.Error("a question")
	}
}

// A message under an id its sender chose, sent again (the answer lost on the way), is the same
// message: written once, answered as it went; the id is the block's, so the page finds it.
func TestSendAsOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	id, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "one"}, "网页")
	r.waitState(id, "the first turn", func(s *api.SessionState) bool { return said(s, "ok: one") && s.Status == api.StatusIdle })
	const want = "0b6c1f7e-3a54-4d2b-9a8e-5f1c2d3e4f50"
	for i := range 2 {
		in, queued, err := r.m.SendAs(bg, id, want, "two", FromTag("网页"), false)
		if err != nil || in != want || queued {
			t.Fatalf("send %d: %q queued %v: %v", i, in, queued, err)
		}
	}
	r.waitState(id, "the reply", func(s *api.SessionState) bool { return said(s, "ok: two") && s.Status == api.StatusIdle })
	n := 0
	for _, b := range r.messages(id) {
		if b.Kind == api.BlockKindUser && b.Text == "two" {
			n++
			if b.ID != want {
				t.Errorf("block id %q", b.ID)
			}
		}
	}
	if n != 1 {
		t.Errorf("two written %d times", n)
	}
	if _, _, err := r.m.SendAs(bg, id, "not-a-uuid", "three", FromTag("网页"), false); !errors.Is(err, ErrBadRequest) {
		t.Errorf("a bad id: %v", err)
	}
	other, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd}, "网页")
	if _, _, err := r.m.SendAs(bg, other, want, "two", FromTag("网页"), false); !errors.Is(err, ErrBadRequest) {
		t.Errorf("another session's id: %v", err)
	}
}

// A retry leaves the session archived. A fresh input resumes it even if
// another session has since taken its name.
func TestSendArchived(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	first := NewInputID()
	id, err := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "one", Input: first}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "first turn", func(s *api.SessionState) bool { return said(s, "ok: one") && s.Status == api.StatusIdle })
	if err := r.store.SetAgentCalled(id, "Rin"); err != nil {
		t.Fatal(err)
	}
	if err := r.m.SetArchived(bg, id, true); err != nil {
		t.Fatal(err)
	}
	stopped := r.waitState(id, "archived", func(s *api.SessionState) bool { return s.Archived && !s.Live })
	other, err := r.m.Create(bg, api.NewSession{Cwd: r.cwd}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.store.SetAgentCalled(other, "rin"); err != nil {
		t.Fatal(err)
	}
	if got, queued, err := r.m.SendAs(bg, id, first, "one", FromTag("网页"), false); err != nil || got != first || queued {
		t.Fatalf("retry: %q, queued %v, %v", got, queued, err)
	}
	if st, err := r.m.State(id); err != nil || !st.Archived || st.Live || st.Proc != stopped.Proc {
		t.Fatalf("session after retry: %+v %v", st, err)
	}
	next := NewInputID()
	if got, queued, err := r.m.SendAs(bg, id, next, "two", FromTag("网页"), false); err != nil || got != next || queued {
		t.Fatalf("fresh input: %q, queued %v, %v", got, queued, err)
	}
	if names, err := r.store.AgentNames(); err != nil || names[id] != "" || names[other] != "rin" {
		t.Fatalf("names on send: %v, %v", names, err)
	}
	r.waitState(id, "resumed", func(s *api.SessionState) bool { return !s.Archived && said(s, "ok: two") })
}

// Saying something in a channel the agent is in is never asked about: one command, nothing
// chained to it, its words an argument or a quoted here-document.
func TestSpeaksOnly(t *testing.T) {
	t.Parallel()
	in := func(ch string) bool { return ch == "s1" || ch == "c1" }
	for cmd, want := range map[string]bool{
		`ir api message.create channel_id=c1 content="done, see the file"`:               true,
		`ir api message.create channel_id=s1 _data.text=ok`:                              true,
		`ir api message.create content="@claude2 look" channel_id=c1`:                    true,
		"ir api message.create channel_id=c1 content='words; $(rm -rf ~) `x` | y\nmore'": true, // single quotes: the shell reads none of it
		"ir api message.create channel_id=c1 content='it'\\''s fine'":                    true,
		"ir api message.create channel_id=c1 content=\"多行\n正文\"":                         true,
		"ir api message.create channel_id=c1 content=你好":                                 true,
		"ir api message.create channel_id=c1 content=\"$(rm -rf ~)\"":                    false, // double quotes substitute
		"ir api message.create channel_id=c1 content=\"a `x`\"":                          false,
		"ir api message.create channel_id=c1 content='open":                              false,
		"ir api message.create channel_id=c1 content='a'\nrm x":                          false, // a line end outside quotes runs another
		"ir api message.create channel_id=c1 content=*":                                  false,
		"ir api message.create channel_id=c1 _data.text=@- <<'IR'\nwords\nIR":            false, // no k=@- any more
		`ir api message.create channel_id=c1 content@=/etc/passwd`:                       false, // a file's words: asked about
		`ir api message.create channel_id=c1 content:=@/etc/passwd`:                      false,
		"ir api message.create channel_id=c1 content='x' > /tmp/f":                       false,
		`ir api message.create channel_id=c2 content=hello`:                              false, // not a channel it is in
		`ir api message.create channel_id=c1 content=hello && rm -rf ~`:                  false,
		`ir api message.create channel_id=c1 content=$(cat ~/.ssh/id_rsa)`:               false,
		`ir api message.create channel_id=c1 content=hi _data.paths:=["/etc/passwd"]`:    false,
		`ir api message.create channel_id=c1 content=hi --wait`:                          false,
		`ir api message.create channel_id=c1 @body.json`:                                 false,
		`ir api message.create channel_id=c1`:                                            false,
		`ir api message.create channel_id=c1 channel_id=c2 content=x`:                    false,
		`ir api message.create content=x`:                                                false,
		`ir api channel.create channel_id=c1 content=x`:                                  false,
		"ir api message.create channel_id=c1 content=a\nrm -rf ~":                        false,
	} {
		if got := speaksOnly(api.Ask{Kind: "permission", Tool: "Bash", Input: map[string]any{"command": cmd}}, in); got != want {
			t.Errorf("%q: %v", cmd, got)
		}
	}
	if speaksOnly(api.Ask{Kind: "question", Input: map[string]any{"command": "ir api message.create channel_id=c1 content=x"}}, in) {
		t.Error("a question")
	}
}

func TestMarksNeedOnly(t *testing.T) {
	t.Parallel()
	in := func(ch string) bool { return ch == "c1" || ch == "nodeA/c2" }
	for cmd, want := range map[string]bool{
		`ir api PATCH internal/channels/c1 need=""`:               true,
		`ir api PATCH internal/channels/c1 need=`:                 true,
		`ir api PATCH internal/channels/c1 need="confirm deploy"`: true,
		`ir api PATCH internal/channels/c1 need='等确认方案'`:          true,
		`ir api PATCH internal/channels/nodeA/c2 need="check"`:    true,
		`ir api PATCH internal/channels/other need=""`:            false,
		`ir api PATCH internal/channels/c1 name="x"`:              false,
		`ir api PATCH internal/channels/c1 need="ok" name="x"`:    false,
		`ir api POST internal/channels/c1 need=""`:                false,
		`ir api PATCH internal/channels/c1 need="" && rm -rf /`:   false,
		`ir api PATCH internal/channels/c1 need="$(whoami)"`:      false,
		`ir api PATCH internal/channels/c1/members need=""`:       false,
	} {
		if got := marksNeedOnly(api.Ask{Kind: "permission", Tool: "Bash", Input: map[string]any{"command": cmd}}, in); got != want {
			t.Errorf("%q: got %v, want %v", cmd, got, want)
		}
	}
	if marksNeedOnly(api.Ask{Kind: "question", Input: map[string]any{"command": `ir api PATCH internal/channels/c1 need=""`}}, in) {
		t.Error("question should not match marksNeedOnly")
	}
}

// Reacting to a message of a channel the agent is in is never asked about either (docs/channels.md
// "表情"): one command, its channel, its message's number and one emoji, nothing else.
func TestReactsOnly(t *testing.T) {
	t.Parallel()
	in := func(ch string) bool { return ch == "s1" || ch == "c1" }
	for cmd, want := range map[string]bool{
		`ir api reaction.create channel_id=c1 message_id=12 emoji=👍`:           true,
		`ir api reaction.create emoji_id=🎉 channel_id=s1 message_id=3`:         true,
		`ir api reaction.create channel_id=c1 message_id=12 emoji='❤️'`:        true,
		`ir api reaction.create channel_id=c2 message_id=12 emoji=👍`:           false, // not a channel it is in
		`ir api reaction.create channel_id=c1 message_id=x emoji=👍`:            false,
		`ir api reaction.create channel_id=c1 message_id=12`:                   false,
		`ir api reaction.create channel_id=c1 message_id=12 emoji=👍 user_id=x`: false,
		`ir api reaction.create channel_id=c1 message_id=12 emoji=👍; rm -rf ~`: false,
		`ir api reaction.delete channel_id=c1 message_id=12 emoji=👍`:           false,
	} {
		if got := reactsOnly(api.Ask{Kind: "permission", Tool: "Bash", Input: map[string]any{"command": cmd}}, in); got != want {
			t.Errorf("%q: %v", cmd, got)
		}
	}
}
