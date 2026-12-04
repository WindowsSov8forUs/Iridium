package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/store"
)

var bg = context.Background()

func (r *rig) inLog(id string) string {
	b, _ := os.ReadFile(filepath.Join(r.cfg.StatePath(), "hold", id, hold.FileInLog))
	return string(b)
}

func said(s *api.SessionState, text string) bool { return s.Last != nil && s.Last.Text == text }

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

// An interrupt pauses the queue: it goes on continue (or ahead of the next message,
// TestPausedGoFirst), not by itself.
func TestQueuePaused(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	id, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "one HOLD"}, "网页")
	r.waitState(id, "the turn", func(s *api.SessionState) bool { return s.Status == api.StatusRunning })
	r.m.SendWith(bg, id, "two", "网页", false)
	if err := r.m.Interrupt(bg, id); err != nil {
		t.Fatal(err)
	}
	s := r.waitState(id, "the interrupt", func(s *api.SessionState) bool { return s.Status == api.StatusIdle })
	time.Sleep(200 * time.Millisecond)
	s, _ = r.m.State(id)
	if len(s.Queue) != 1 || !s.Queue[0].Paused {
		t.Fatalf("queue: %+v", s.Queue)
	}
	// Paused in the store too: a new daemon finds it so.
	if q, _ := r.store.Queued(id); len(q) != 1 || q[0].State != "paused" {
		t.Errorf("stored: %+v", q)
	}
	if err := r.m.Continue(bg, id); err != nil {
		t.Fatal(err)
	}
	s = r.waitState(id, "the queue sent", func(s *api.SessionState) bool { return said(s, "ok: two") })
	if len(s.Queue) != 0 {
		t.Errorf("queue: %+v", s.Queue)
	}
}

// An interrupt its agent answers, a message that waited in the agent run at once as the next
// turn: that turn is not the interrupted one stuck, its process is not stopped (kumo, 2026-11-22:
// stopped so, the message that waited lost). Not parallel: it shortens interruptWait.
func TestInterruptThenNextTurn(t *testing.T) {
	was := interruptWait
	interruptWait = 200 * time.Millisecond
	defer func() { interruptWait = was }()
	var stopped atomic.Bool
	r := newRig(t, func(_ *config.Config, o *Options) {
		logf := o.Logf
		o.Logf = func(f string, a ...any) {
			if strings.Contains(fmt.Sprintf(f, a...), "still in its turn") {
				stopped.Store(true)
			}
			logf(f, a...)
		}
	})
	id, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "one HOLD"}, "网页")
	r.waitState(id, "the turn", func(s *api.SessionState) bool { return s.Status == api.StatusRunning })
	if _, queued, err := r.m.SendWith(bg, id, "two WAIT LATER", "网页", true); queued || err != nil {
		t.Fatalf("steer: queued %v, %v", queued, err)
	}
	time.Sleep(100 * time.Millisecond) // in the agent's queue
	if err := r.m.Interrupt(bg, id); err != nil {
		t.Fatal(err)
	}
	s := r.waitState(id, "the next turn's reply", func(s *api.SessionState) bool { return said(s, "ok: two WAIT") && s.Status == api.StatusIdle })
	if s.Error != "" {
		t.Errorf("error: %s", s.Error)
	}
	if stopped.Load() {
		t.Error("the next turn was taken for the interrupted one stuck")
	}
}

// An interrupt whose answer does not come in time (its receipt held back with the agent's output,
// as an executor before v0.2.90 held a line of over 1 MiB) is taken, not failed: the turn still
// at work after interruptWait, its process is stopped, and the session is idle (WindowsSov8,
// 2026-12-01: every press timed out, and nothing stopped it). Not parallel: it shortens
// interruptWait.
func TestInterruptUnanswered(t *testing.T) {
	was := interruptWait
	interruptWait = 200 * time.Millisecond
	defer func() { interruptWait = was }()
	var stopped atomic.Bool
	r := newRig(t, func(_ *config.Config, o *Options) {
		logf := o.Logf
		o.Logf = func(f string, a ...any) {
			if strings.Contains(fmt.Sprintf(f, a...), "still in its turn") {
				stopped.Store(true)
			}
			logf(f, a...)
		}
	})
	id, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "one DEAF"}, "网页")
	r.waitState(id, "the turn", func(s *api.SessionState) bool { return s.Status == api.StatusRunning })
	time.Sleep(100 * time.Millisecond) // its init, with the receipt, read
	ctx, cancel := context.WithTimeout(bg, 300*time.Millisecond)
	defer cancel()
	if err := r.m.Interrupt(ctx, id); err != nil {
		t.Fatalf("an interrupt not answered in time: %v", err)
	}
	r.waitState(id, "the turn ended by its process stopped", func(s *api.SessionState) bool { return s.Status != api.StatusRunning })
	if !stopped.Load() {
		t.Error("not stopped as an interrupted turn still at work")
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

// A release asked while the agent was idle (its Hello, a turn's end: run after the event, in a
// goroutine) that comes once a turn has begun leaves the queue to that turn's end: under load the
// Hello's came after the first turn had begun and put what was queued into it.
func TestLateReleaseWaits(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	id, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "one HOLD"}, "网页")
	r.waitState(id, "the turn", func(s *api.SessionState) bool { return s.Status == api.StatusRunning })
	if _, queued, err := r.m.SendWith(bg, id, "two", "网页", false); err != nil || !queued {
		t.Fatalf("queued %v: %v", queued, err)
	}
	h, err := r.m.get(id)
	if err != nil {
		t.Fatal(err)
	}
	h.release(bg, false) // as the Hello's, late
	if s, _ := r.m.State(id); len(s.Queue) != 1 {
		t.Fatalf("released into the running turn: %+v", s.Queue)
	}
	// Steered in, "three" ends the HOLD turn; "two" goes as the next.
	r.m.SendWith(bg, id, "three", "网页", true)
	r.waitState(id, "the queued one's turn", func(s *api.SessionState) bool { return said(s, "ok: two") && s.Status == api.StatusIdle })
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

// The level a person picks is kept as the model's it runs (EffortKey), not its kind's: one picked
// for a model leaves another's alone (otae, 2026-11-30: Fable at medium made Opus start at
// medium); the level the agent says it runs at, none set, is never kept.
func TestPickedEffortPerModel(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	kept := func() map[string]string {
		k, err := r.store.KeptUnder("effort:")
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	def, haiku := EffortKey(api.AgentClaude, "", "fake-model"), EffortKey(api.AgentClaude, "", "fake-haiku")
	// None set: it says it runs at medium, its model is kept as its kind's last, no level.
	id, err := r.m.Create(bg, api.NewSession{Cwd: r.cwd}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	r.waitState(id, "the level it runs at", func(s *api.SessionState) bool { return s.EffortNow == "medium" })
	waitFor(t, "the model it ran", func() bool { return r.store.Kept(RanKey(api.AgentClaude, "")) == "fake-model" })
	if k := kept(); len(k) != 0 {
		t.Fatalf("the agent's own level kept: %v", k)
	}
	// Picked as it is started, for one model: that model's alone.
	if _, err := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Model: "haiku", Effort: "low"}, "网页"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "haiku's level", func() bool { return kept()[haiku] == "low" })
	if k := kept(); len(k) != 1 {
		t.Fatalf("another model's level: %v", k)
	}
	// Picked on a running session: the model it runs, the other's as it was.
	if err := r.m.SetEffort(bg, id, "high"); err != nil {
		t.Fatal(err)
	}
	if k := kept(); k[def] != "high" || k[haiku] != "low" || len(k) != 2 {
		t.Fatalf("levels picked: %v", k)
	}
}

// A new Claude session says the model and the level in use before any turn (get_settings);
// ultracode is set alone, remembered, given to the next start, and refused where the model cannot
// take it.
func TestAppliedAndUltracode(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	id, err := r.m.Create(bg, api.NewSession{Cwd: r.cwd}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	s := r.waitState(id, "the settings applied", func(s *api.SessionState) bool { return s.EffortNow != "" })
	if s.Model != "fake-model" || s.EffortNow != "medium" || s.Effort != "" || s.Pick != "" || s.Ultracode == nil || s.Ultracode.On || !s.Ultracode.Available {
		t.Fatalf("state: model %q effortNow %q effort %q pick %q ultracode %+v", s.Model, s.EffortNow, s.Effort, s.Pick, s.Ultracode)
	}
	if len(s.Models) != 2 || s.Models[0].Resolved != "fake-model" || len(s.Models[0].Efforts) != 5 || !s.Models[1].NoEffort {
		t.Fatalf("models: %+v", s.Models)
	}
	if err := r.m.SetUltracode(bg, id, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.inLog(id), `"settings":{"ultracode":true},"subtype":"apply_flag_settings"`) {
		t.Errorf("in.log: %s", r.inLog(id))
	}
	s = r.waitState(id, "ultracode on", func(s *api.SessionState) bool { return s.Ultracode.On && s.Ultracode.Active })
	// The level set keeps ultracode as it was.
	if err := r.m.SetEffort(bg, id, "high"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.inLog(id), `"settings":{"effortLevel":"high","ultracode":true}`) {
		t.Errorf("in.log: %s", r.inLog(id))
	}
	s = r.waitState(id, "the level applied", func(s *api.SessionState) bool { return s.EffortNow == "high" })
	// A model switch: what it applies is read again; it cannot take ultracode.
	if err := r.m.SetModel(bg, id, "haiku"); err != nil {
		t.Fatal(err)
	}
	s = r.waitState(id, "haiku applied", func(s *api.SessionState) bool { return s.Model == "fake-haiku" })
	if s.Pick != "haiku" || s.Ultracode.Available || s.Ultracode.Active || !s.Ultracode.On {
		t.Errorf("after the switch: pick %q ultracode %+v", s.Pick, s.Ultracode)
	}
	// Its key at the effort track: on, and why it does nothing now.
	if a := s.Attached; len(a) != 1 || a[0].From != FromIR || a[0].Place != "effort" ||
		!strings.Contains(a[0].Content["zh"], ` pressed title="已开，换到能用的模型才生效"`) || strings.Contains(a[0].Content["en"], "disabled") {
		t.Errorf("attached: %+v", a)
	}
	if err := r.m.SetUltracode(bg, id, true); !errors.Is(err, ErrBadRequest) {
		t.Errorf("ultracode on haiku: %v", err)
	}
	if _, err := r.m.Press(bg, id, FromIR, "x.other", PressUser{}); !errors.Is(err, ErrBadRequest) {
		t.Errorf("a button it has not: %v", err)
	}
	if err := r.m.SetUltracode(bg, id, false); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.store.Settings(id); st.Ultracode == nil || *st.Ultracode {
		t.Errorf("stored: %+v", st)
	}
	// Remembered: the next process starts with it, off over the user's own settings.
	r.m.Stop(bg, id)
	r.waitState(id, "the stop", func(s *api.SessionState) bool { return !s.Live })
	r.m.Send(bg, id, "again", "网页")
	r.waitState(id, "the reply", func(s *api.SessionState) bool { return said(s, "ok: again") })
	spec, _ := os.ReadFile(filepath.Join(r.cfg.StatePath(), "hold", id, hold.FileSpec))
	if !strings.Contains(string(spec), `\"ultracode\":false}","--allow-dangerously`) {
		t.Errorf("spec: %s", spec)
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

// A crash mid-turn is not continued: the session stays with its error until the next message.
func TestCrashNotContinued(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	id, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "please crash"}, "网页")
	s := r.waitState(id, "the crash", func(s *api.SessionState) bool { return !s.Live && s.Status == api.StatusError })
	time.Sleep(300 * time.Millisecond)
	if s, _ = r.m.State(id); s.Proc != 1 || s.Live {
		t.Errorf("went on after the crash: %+v", s)
	}
	spec, _ := os.ReadFile(filepath.Join(r.cfg.StatePath(), "hold", id, hold.FileSpec))
	if strings.Contains(string(spec), "CLAUDE_CODE_RESUME_INTERRUPTED_TURN") {
		t.Errorf("spec: %s", spec)
	}
}

// The tail carries the newest small blocks; context and quota are kept, quota per account.
func TestCarried(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	id, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd, Text: "hello"}, "网页")
	s := r.waitState(id, "the tail", func(s *api.SessionState) bool {
		return s.Tail != nil && len(s.Tail.Blocks) > 0 && s.Tail.Blocks[len(s.Tail.Blocks)-1].Text == "ok: hello" && s.Context != nil
	})
	if s.Tail.End != s.End || s.Context.Used != 100 {
		t.Errorf("tail %+v context %+v", s.Tail, s.Context)
	}
	waitFor(t, "the quota", func() bool {
		q := r.m.Quota()
		return len(q.Agents) == 1 && q.Agents[0].Account == "user@example.com" && q.Agents[0].Live
	})
	r.m.Stop(bg, id)
	r.waitState(id, "the stop", func(s *api.SessionState) bool { return !s.Live })
	waitFor(t, "the quota kept, not live", func() bool {
		q := r.m.Quota()
		return len(q.Agents) == 1 && !q.Agents[0].Live && len(q.Agents[0].Windows) == 1
	})
	// A new daemon has both from the disk: TestContextAndQuotaAfterRestart.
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
		in, queued, err := r.m.SendAs(bg, id, want, "two", "网页", false)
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
	if _, _, err := r.m.SendAs(bg, id, "not-a-uuid", "three", "网页", false); !errors.Is(err, ErrBadRequest) {
		t.Errorf("a bad id: %v", err)
	}
	other, _ := r.m.Create(bg, api.NewSession{Cwd: r.cwd}, "网页")
	if _, _, err := r.m.SendAs(bg, other, want, "two", "网页", false); !errors.Is(err, ErrBadRequest) {
		t.Errorf("another session's id: %v", err)
	}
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

// A stop the process does not follow is pressed: killed, then taken as ended, not asked again
// for good.
func TestStopPressed(t *testing.T) {
	kill, end := stopKillAfter, stopEndAfter
	stopKillAfter, stopEndAfter = 0, 0
	t.Cleanup(func() { stopKillAfter, stopEndAfter = kill, end })
	h := &Hosted{}
	if h.stopPending() {
		t.Fatal("pending with nothing asked")
	}
	h.live, h.stopAt = true, time.Now().Add(-time.Hour)
	if !h.stopPending() {
		t.Fatal("not pending")
	}
	h.live = false
	if h.stopPending() {
		t.Fatal("pending once ended")
	}
}
