package agy

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/passthrough"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// The frames below are agy 1.5.9's, as recorded with `agy acp` (2026-11-16), cut down.

const sid = "f6a99e69-97b5-45fb-b14d-fd7b70376d17"

// openedJSON is session/new's answer: the models at each level, the model option, the tier.
const openedJSON = `{"sessionId":"` + sid + `","models":{"availableModels":[{"modelId":"gemini-4-argon-medium","name":"Gemini 4 Argon (Medium)"},{"modelId":"gemini-4-argon-high","name":"Gemini 4 Argon (High)"},{"modelId":"gemini-4-argon-low","name":"Gemini 4 Argon (Low)"},{"modelId":"gemini-3.8-flash-low","name":"Gemini 3.8 Flash (Low)"},{"modelId":"gemini-3.8-flash-high","name":"Gemini 3.8 Flash (High)"},{"modelId":"gemini-pro-orchestrator-g1-pro","name":"Orchestrator (Argon)"},{"modelId":"gpt-oss-120b-medium","name":"GPT-OSS 120B (Medium)"}],"currentModelId":"gemini-4-argon-medium"},"modes":{"currentModeId":"default"},"configOptions":[{"id":"model","currentValue":"gemini-4-argon","options":[{"value":"gemini-4-argon","name":"Gemini 4 Argon"},{"value":"gemini-pro-orchestrator-g1-pro","name":"Orchestrator (Argon)"},{"value":"gemini-3.8-flash","name":"Gemini 3.8 Flash"},{"value":"gpt-oss-120b-medium","name":"GPT-OSS 120B (Medium)"}]},{"id":"thought_level","currentValue":"medium","options":[{"value":"low"},{"value":"medium"},{"value":"high"}]},{"id":"mode","currentValue":"default","options":[{"value":"default"},{"value":"accept-edits"},{"value":"plan"}]}],"_meta":{"antigravity":{"tier":{"name":"Google AI Pro","id":"g1-pro-tier"}}}}`

func config(model, level, mode string) string {
	return `{"configOptions":[{"id":"model","currentValue":"` + model + `"},{"id":"thought_level","currentValue":"` + level + `"},{"id":"mode","currentValue":"` + mode + `"}]}`
}

func upd(u string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sid + `","update":` + u + `}}`
}

type rig struct {
	t   *testing.T
	d   *Driver
	out chan map[string]any
	mu  sync.Mutex
	evs []agent.Event
	// wrote, if set, sees each line the driver writes as it writes it (agy answering at once).
	wrote func(m map[string]any)
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, out: make(chan map[string]any, 64)}
	home := t.TempDir()
	login := `{"token":{"access_token":"x"},"id_token_email":"me@example.com"}`
	if err := os.WriteFile(filepath.Join(home, LoginFile), []byte(login), 0o600); err != nil {
		t.Fatal(err)
	}
	r.d = New(Options{Emit: r.emit, IDPrefix: "t-", Logf: t.Logf, Home: home})
	return r
}

func (r *rig) emit(e agent.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.evs = append(r.evs, e)
}

// take is the events so far, and forgets them.
func (r *rig) take() []agent.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.evs
	r.evs = nil
	return e
}

func (r *rig) write(line []byte) error {
	var m map[string]any
	if err := json.Unmarshal(line, &m); err != nil {
		r.t.Errorf("driver wrote no JSON: %s", line)
	}
	if r.wrote != nil {
		r.wrote(m)
	}
	r.out <- m
	return nil
}

// next is the next line the driver writes, which must be method's (an answer: "").
func (r *rig) next(method string) map[string]any {
	r.t.Helper()
	select {
	case m := <-r.out:
		if got, _ := m["method"].(string); got != method {
			r.t.Fatalf("driver wrote %v, want %q", m, method)
		}
		return m
	case <-time.After(3 * time.Second):
		r.t.Fatalf("driver wrote no %s", method)
	}
	return nil
}

func (r *rig) answer(req map[string]any, result string) {
	id, _ := json.Marshal(req["id"])
	r.d.Feed([]byte(`{"jsonrpc":"2.0","id":`+string(id)+`,"result":`+result+`}`), false)
}

func (r *rig) feed(lines ...string) {
	for _, l := range lines {
		r.d.Feed([]byte(l), false)
	}
}

// open spawns and opens a new session in mode, at flash low.
func (r *rig) open(mode string) {
	r.t.Helper()
	prog := filepath.Join(r.t.TempDir(), "agy")
	if err := os.WriteFile(prog, nil, 0o700); err != nil {
		r.t.Fatal(err)
	}
	prompt := filepath.Join(r.t.TempDir(), "prompt.md")
	_ = os.WriteFile(prompt, []byte("Be brief."), 0o600)
	spec, err := r.d.Spawn(agent.SpawnOptions{Session: "ir-1", Cwd: "/w", Program: prog, Model: "gemini-3.8-flash", Effort: "low", Mode: mode, SystemPromptFile: prompt})
	if err != nil {
		r.t.Fatal(err)
	}
	if !slices.Equal(spec.Argv, []string{prog, "acp"}) || !slices.Contains(spec.Env, "AGY_CLI_DISABLE_AUTO_UPDATE=1") || !slices.Contains(spec.Env, "IRIDIUM_SESSION=ir-1") {
		r.t.Fatalf("spec %v %v", spec.Argv, spec.Env)
	}
	r.d.Attach(r.write, 1)
	init := r.next("initialize")
	r.answer(init, `{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server","version":"1.5.9"}}`)
	nw := r.next("session/new")
	p := nw["params"].(map[string]any)
	meta, _ := json.Marshal(p["_meta"])
	if p["cwd"] != "/w" || string(meta) != `{"antigravity":{"systemPrompt":{"append":"Be brief."}}}` {
		r.t.Fatalf("session/new %v", p)
	}
	r.answer(nw, openedJSON)
	for _, want := range [][2]string{{"model", "gemini-3.8-flash"}, {"thought_level", "low"}, {"mode", agyMode(cmp.Or(mode, DefaultMode))}} {
		c := r.next("session/set_config_option")
		cp := c["params"].(map[string]any)
		if cp["configId"] != want[0] || cp["value"] != want[1] || cp["sessionId"] != sid {
			r.t.Fatalf("set_config_option %v, want %v", cp, want)
		}
		r.answer(c, config("gemini-3.8-flash", map[bool]string{true: "low", false: "medium"}[want[0] != "model"], "default"))
	}
	if err := r.d.waitReady(context.Background()); err != nil {
		r.t.Fatal(err)
	}
	r.opened()
}

// opened waits till the opening's events are delivered: ready is closed before its goroutine
// delivers Started and Hello, and what Send queues meanwhile is left to that goroutine, so a
// take right after a send would find nothing yet (TestNoEcho on a loaded CI box).
func (r *rig) opened() {
	r.t.Helper()
	for end := time.Now().Add(3 * time.Second); ; {
		r.d.mu.Lock()
		done := !r.d.Busy()
		r.d.mu.Unlock()
		if done && len(find[agent.Hello](r.peek())) > 0 {
			return
		}
		if time.Now().After(end) {
			r.t.Fatal("the opening's events were not delivered")
		}
		time.Sleep(time.Millisecond)
	}
}

// peek is the events so far, kept.
func (r *rig) peek() []agent.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.evs)
}

func find[T agent.Event](evs []agent.Event) []T {
	var out []T
	for _, e := range evs {
		if x, ok := e.(T); ok {
			out = append(out, x)
		}
	}
	return out
}

func records(evs []agent.Event) []transcript.Entry {
	var out []transcript.Entry
	for _, r := range find[agent.Record](evs) {
		out = append(out, r.Entry)
	}
	return out
}

func send(t *testing.T, d *Driver, id, text string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := d.Send(ctx, agent.Message{ID: id, Text: assemble.Input(text)}); err != nil {
		t.Fatal(err)
	}
}

func TestOpen(t *testing.T) {
	r := newRig(t)
	r.open("")
	evs := r.take()
	st := find[agent.Started](evs)
	if len(st) == 0 || st[len(st)-1] != (agent.Started{Session: sid, Model: "gemini-3.8-flash", Effort: "low"}) {
		t.Fatalf("Started %v", st)
	}
	h := find[agent.Hello](evs)
	if len(h) != 1 || h[0].Version != "1.5.9" || h[0].Mode != "auto" || h[0].Plan != "Google AI Pro" || h[0].Account != "me@example.com" {
		t.Fatalf("Hello %+v", h)
	}
	byValue := map[string]agent.Model{}
	for _, m := range h[0].Models {
		byValue[m.Value] = m
	}
	if m := byValue["gemini-4-argon"]; !slices.Equal(m.Efforts, []string{"low", "medium", "high"}) || !m.Default {
		t.Errorf("argon %+v", m)
	}
	if m := byValue["gemini-3.8-flash"]; !slices.Equal(m.Efforts, []string{"low", "high"}) || m.Default {
		t.Errorf("flash %+v", m)
	}
	if m := byValue["gpt-oss-120b-medium"]; !m.NoEffort || len(m.Efforts) != 0 {
		t.Errorf("gpt-oss %+v", m)
	}
}

// A turn: the message back, a thought, a command allowed by the driver itself in auto, its
// output past agy's header, the reply, usage.
func TestTurnInAuto(t *testing.T) {
	r := newRig(t)
	r.open("auto")
	r.take()
	send(t, r.d, "in-1", "run echo hi")
	p := r.next("session/prompt")
	if p["id"] != "in-1" {
		t.Fatalf("prompt id %v", p["id"])
	}
	r.feed(
		upd(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"run echo hi"}}`),
		upd(`{"sessionUpdate":"session_info_update","title":"Echo Hi"}`),
		upd(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"I will "}}`),
		upd(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"run it."}}`),
		upd(`{"sessionUpdate":"tool_call","toolCallId":"c1","name":"run_command","args":{"CommandLine":"echo hi"},"status":"in_progress","kind":"execute","title":"echo hi","rawInput":{"CommandLine":"echo hi","WaitMsBeforeAsync":5000,"toolSummary":"Say hi"}}`),
		`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"`+sid+`","toolCall":{"sessionUpdate":"tool_call","toolCallId":"c1","name":"run_command","status":"pending","kind":"execute","title":"echo hi","rawInput":{"CommandLine":"echo hi"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]},"id":"1"}`,
	)
	a := r.next("")
	if a["id"] != "1" || !strings.Contains(mustJSON(a["result"]), `"optionId":"allow"`) {
		t.Fatalf("auto answer %v", a)
	}
	r.feed(
		upd(`{"sessionUpdate":"tool_call_update","toolCallId":"c1","name":"run_command","status":"completed","rawOutput":{"output":"x","exit_code":0},"content":[{"type":"content","content":{"type":"text","text":"Created At: 2026-11-16T09:42:08+01:00\nCompleted At: 2026-11-16T09:42:08+01:00\nCommand exited with code 0.\n\nCommand output:\nhi\r\n"}}]}`),
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"It said "}}`),
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hi."}}`),
		upd(`{"sessionUpdate":"usage_update","used":8874,"size":1048576}`),
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":17550,"outputTokens":85,"cachedReadTokens":100,"cachedWriteTokens":0,"thoughtTokens":28,"totalTokens":17735}},"id":"in-1"}`,
	)
	evs := r.take()
	if tk := find[agent.Taken](evs); len(tk) != 1 || tk[0].InputID != "in-1" {
		t.Errorf("Taken %v", tk)
	}
	if ts := find[agent.TurnStart](evs); len(ts) != 1 || ts[0].Input != "in-1" {
		t.Errorf("TurnStart %v", ts)
	}
	// What it thinks is told as it comes, as well as recorded whole.
	if th := find[agent.ThinkingDelta](evs); len(th) != 2 || th[0].Text+th[1].Text != "I will run it." {
		t.Errorf("ThinkingDelta %v", th)
	}
	if ts := find[agent.ToolStart](evs); len(ts) != 1 || ts[0].Name != "bash" || mustJSON(ts[0].Input) != `{"command":"echo hi","description":"Say hi"}` {
		t.Errorf("ToolStart %+v", ts)
	}
	if len(find[agent.AskOpen](evs)) != 0 {
		t.Error("auto asked")
	}
	if md := find[agent.MessageDone](evs); len(md) != 1 || md[0].Text != "It said hi." {
		t.Errorf("MessageDone %v", md)
	}
	if u := find[agent.TurnUsage](evs); len(u) != 1 || u[0].Tokens != (agent.Tokens{Input: 17550, Output: 85, CacheRead: 100}) || u[0].Context != 8874 {
		t.Errorf("TurnUsage %+v", u)
	}
	if te := find[agent.TurnEnd](evs); len(te) != 1 || te[0].Reply != "It said hi." {
		t.Errorf("TurnEnd %v", te)
	}
	got := records(evs)
	want := []transcript.Entry{
		{Kind: "user", Text: "run echo hi", ID: "in-1"},
		{Kind: "title", Text: "Echo Hi"},
		{Kind: "thinking", Text: "I will run it."},
		{Kind: "tool", ID: "c1", Name: "bash", Input: json.RawMessage(`{"command":"echo hi","description":"Say hi"}`)},
		{Kind: "result", ID: "c1", Text: "hi\n"},
		{Kind: "assistant", Text: "It said hi."},
	}
	if len(got) != len(want) {
		t.Fatalf("records %+v", got)
	}
	for i := range want {
		if g, w := mustJSON(got[i]), mustJSON(want[i]); g != w {
			t.Errorf("record %d = %s, want %s", i, g, w)
		}
	}
	// The record before the message is told whole: the page finds it there.
	ri := slices.IndexFunc(evs, func(e agent.Event) bool { r, ok := e.(agent.Record); return ok && r.Entry.Kind == "assistant" })
	mi := slices.IndexFunc(evs, func(e agent.Event) bool { _, ok := e.(agent.MessageDone); return ok })
	if ri > mi {
		t.Error("MessageDone before its record")
	}
	if r.d.State() != agent.Idle {
		t.Error("not idle")
	}
	if c, err := r.d.Context(context.Background()); err != nil || c.Used != 8874 || c.Max != 1048576 {
		t.Errorf("Context %+v %v", c, err)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// A message sent during a turn joins it: agy answers the running prompt at once without usage,
// and the turn ends with the last one's answer.
func TestJoinsTheTurn(t *testing.T) {
	r := newRig(t)
	r.open("")
	send(t, r.d, "in-1", "count")
	r.next("session/prompt")
	r.feed(upd(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"count"}}`))
	r.take()
	send(t, r.d, "in-2", "then say second")
	r.next("session/prompt")
	if tk := find[agent.Taken](r.take()); len(tk) != 1 || tk[0].InputID != "in-2" {
		t.Errorf("Taken as sent %v", tk)
	}
	r.feed(
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"in-1"}`,
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"1 2 3"}}`),
	)
	if r.d.State() == agent.Idle || len(find[agent.TurnEnd](r.take())) != 0 {
		t.Fatal("the first prompt's answer ended the turn")
	}
	r.feed(
		upd(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"then say second"}}`),
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"second"}}`),
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":5,"outputTokens":2}},"id":"in-2"}`,
	)
	evs := r.take()
	if tk := find[agent.Taken](evs); len(tk) != 0 {
		t.Errorf("Taken again at the echo %v", tk)
	}
	if rec := records(evs); len(rec) != 2 || rec[0].Kind != "assistant" || rec[1].Kind != "assistant" {
		t.Errorf("records %+v", rec) // the echo is not recorded again
	}
	if te := find[agent.TurnEnd](evs); len(te) != 1 || te[0].Reply != "second" {
		t.Errorf("TurnEnd %v", te)
	}
	if md := find[agent.MessageDone](evs); len(md) != 2 || md[0].Text != "1 2 3" {
		t.Errorf("MessageDone %v", md)
	}
}

// agy 1.5.10 says no prompt back: each is recorded and taken as it goes out, joined ones too.
func TestNoEcho(t *testing.T) {
	r := newRig(t)
	r.open("")
	r.take()
	send(t, r.d, "in-1", "count")
	r.next("session/prompt")
	evs := r.take()
	if tk := find[agent.Taken](evs); len(tk) != 1 || tk[0].InputID != "in-1" {
		t.Errorf("Taken %v", tk)
	}
	if ts := find[agent.TurnStart](evs); len(ts) != 1 || ts[0].Input != "in-1" {
		t.Errorf("TurnStart %v", ts)
	}
	rs := find[agent.Record](evs)
	if len(rs) != 1 || !rs[0].Sent || mustJSON(rs[0].Entry) != mustJSON(transcript.Entry{Kind: "user", Text: "count", ID: "in-1"}) {
		t.Fatalf("records %+v", rs)
	}
	r.feed(upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"1 2 3"}}`))
	send(t, r.d, "in-2", "then say second")
	r.next("session/prompt")
	r.feed(
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"in-1"}`,
		upd(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"asked for second"}}`), // the model's next step
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"second"}}`),
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":5,"outputTokens":2}},"id":"in-2"}`,
	)
	evs = r.take()
	var kinds []string
	for _, e := range records(evs) {
		kinds = append(kinds, e.Kind+":"+e.Text)
	}
	if want := []string{"assistant:1 2 3", "user:then say second", "thinking:asked for second", "assistant:second"}; !slices.Equal(kinds, want) {
		t.Errorf("records %v, want %v", kinds, want)
	}
	if tk := find[agent.Taken](evs); len(tk) != 1 || tk[0].InputID != "in-2" {
		t.Errorf("Taken %v", tk)
	}
	if te := find[agent.TurnEnd](evs); len(te) != 1 || te[0].Reply != "second" {
		t.Errorf("TurnEnd %v", te)
	}
	if r.d.State() != agent.Idle {
		t.Error("not idle")
	}
}

// Live 2026-11-26: a prompt sent while agy writes a code block is answered at once (the running
// prompt's end_turn, 170 ms later) with the block still being written. The message
// is not cut there (inside a word and a code fence): it goes on whole, and the prompt is recorded
// at the model's next step (here a tool call), between that message and what follows.
func TestJoinedMidCodeFenceRecordedAtNextStep(t *testing.T) {
	r := newRig(t)
	r.open("")
	r.take()
	send(t, r.d, "in-1", "write it")
	r.next("session/prompt")
	r.take()
	r.feed(upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Here:\n` + "```" + `go\nfunc ma"}}`))
	send(t, r.d, "in-2", "@Neon also check tests")
	r.next("session/prompt")
	r.feed(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":9,"outputTokens":3}},"id":"in-1"}`)
	evs := r.take()
	if md := find[agent.MessageDone](evs); len(md) != 0 {
		t.Fatalf("message cut as the prompt was answered: %+v", md)
	}
	if rs := records(evs); len(rs) != 0 {
		t.Fatalf("recorded inside the message: %+v", rs)
	}
	r.feed(
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"in() {}\n`+"```"+`"}}`),
		upd(`{"sessionUpdate":"tool_call","toolCallId":"c1","name":"run_command","status":"in_progress","kind":"execute","title":"go test","rawInput":{"CommandLine":"go test"}}`),
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":5,"outputTokens":2}},"id":"in-2"}`,
	)
	evs = r.take()
	var kinds []string
	for _, e := range records(evs) {
		kinds = append(kinds, e.Kind+":"+e.Text)
	}
	if want := []string{"assistant:Here:\n```go\nfunc main() {}\n```", "user:@Neon also check tests", "tool:"}; !slices.Equal(kinds, want) {
		t.Fatalf("records %q, want %q", kinds, want)
	}
}

// In default mode a permission is put to you; allowed, agy is told so.
func TestAskAndAnswer(t *testing.T) {
	r := newRig(t)
	r.open("default")
	send(t, r.d, "in-1", "edit")
	r.next("session/prompt")
	r.feed(
		upd(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"edit"}}`),
		upd(`{"sessionUpdate":"tool_call","toolCallId":"c2","name":"edit_file","status":"in_progress","kind":"edit","title":"File a.txt","rawInput":{"Path":"/w/a.txt","Replacement":"there","Target":"world"}}`),
		`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"`+sid+`","toolCall":{"toolCallId":"c2","name":"edit_file","status":"pending","kind":"edit","title":"File a.txt","rawInput":{"Path":"/w/a.txt","Replacement":"there","Target":"world"}},"options":[{"optionId":"allow","kind":"allow_once"},{"optionId":"deny","kind":"reject_once"}]},"id":"7"}`,
	)
	evs := r.take()
	asks := find[agent.AskOpen](evs)
	if len(asks) != 1 || asks[0].Ask.RequestID != "7" || asks[0].Ask.Tool != "edit" || asks[0].Ask.ToolUseID != "c2" || mustJSON(asks[0].Ask.Input) != `{"file_path":"/w/a.txt","new_string":"there","old_string":"world"}` {
		t.Fatalf("AskOpen %+v", asks)
	}
	if r.d.State() != agent.Waiting {
		t.Errorf("state %s", r.d.State())
	}
	if err := r.d.Answer(context.Background(), api.Answer{RequestID: "7", Kind: "permission", Allow: true}); err != nil {
		t.Fatal(err)
	}
	a := r.next("")
	if a["id"] != "7" || mustJSON(a["result"]) != `{"outcome":{"optionId":"allow","outcome":"selected"}}` {
		t.Fatalf("answer %v", a)
	}
	if r.d.State() != agent.Running {
		t.Errorf("state %s", r.d.State())
	}
	// Interrupted: agy is told, the turn ends cancelled.
	if err := r.d.Interrupt(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c := r.next("session/cancel"); c["params"].(map[string]any)["sessionId"] != sid {
		t.Fatalf("cancel %v", c)
	}
	r.feed(`{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"in-1"}`)
	evs = r.take()
	if len(find[agent.TurnEnd](evs)) != 1 {
		t.Error("no TurnEnd")
	}
	if rec := records(evs); len(rec) == 0 || rec[len(rec)-1].Event != string(api.SystemEventInterrupted) {
		t.Errorf("records %+v", rec)
	}
}

// A session taken up from agy's store: session/load, its history replayed recorded, nothing else.
func TestLoadRecordsHistory(t *testing.T) {
	r := newRig(t)
	prog := filepath.Join(t.TempDir(), "agy")
	_ = os.WriteFile(prog, nil, 0o700)
	if _, err := r.d.Spawn(agent.SpawnOptions{Session: "ir-2", Cwd: "/w", Program: prog, Resume: true, AgentSession: sid, History: true}); err != nil {
		t.Fatal(err)
	}
	r.d.Attach(r.write, 1)
	r.answer(r.next("initialize"), `{"protocolVersion":1,"agentInfo":{"version":"1.5.9"}}`)
	ld := r.next("session/load")
	if ld["params"].(map[string]any)["sessionId"] != sid {
		t.Fatalf("load %v", ld)
	}
	r.feed(
		upd(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"hello"}}`),
		upd(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"read it"}}`),
		upd(`{"sessionUpdate":"tool_call","toolCallId":"c1","name":"read_file","status":"in_progress","kind":"read","title":"File a.txt","rawInput":{"Path":"/w/a.txt"}}`),
		upd(`{"sessionUpdate":"tool_call_update","toolCallId":"c1","name":"read_file","status":"completed"}`),
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hi"}}`),
	)
	r.answer(ld, openedJSON) // no Hydrogen in its catalog: agy's own default stays
	r.answer(r.next("session/set_config_option"), config("gemini-4-argon", "medium", "default"))
	if err := r.d.waitReady(context.Background()); err != nil {
		t.Fatal(err)
	}
	evs := r.take()
	for _, e := range evs {
		switch e.(type) {
		case agent.TurnStart, agent.TextDelta, agent.ThinkingDelta, agent.ToolStart, agent.Taken, agent.MessageDone:
			t.Errorf("a history replayed told %T", e)
		}
	}
	var kinds []string
	for _, e := range records(evs) {
		kinds = append(kinds, e.Kind+":"+e.Name+e.Text)
	}
	if want := []string{"user:hello", "thinking:read it", "tool:read", "result:", "assistant:hi"}; !slices.Equal(kinds, want) {
		t.Errorf("records %v, want %v", kinds, want)
	}
}

// A process an earlier daemon started: its output fed again brings the session back; the turn it
// was in ends with an answer that carries usage.
func TestTakenUp(t *testing.T) {
	r := newRig(t)
	r.d.Attach(r.write, 3)
	// The quota asked before the output fed again names the session waits for it.
	quota := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, err := r.d.Quota(ctx)
		quota <- err
	}()
	time.Sleep(200 * time.Millisecond)
	for _, l := range []string{
		`{"jsonrpc":"2.0","result":` + openedJSON + `,"id":"ir-aa-2"}`,
		upd(`{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"go"}}`),
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"work"}}`),
	} {
		r.d.Feed([]byte(l), true)
	}
	evs := r.take()
	if err := <-quota; err != nil {
		t.Errorf("Quota of a process taken up: %v", err)
	}
	if h := find[agent.Hello](evs); len(h) != 1 || h[0].Plan != "Google AI Pro" {
		t.Errorf("Hello %+v", h)
	}
	if st := find[agent.Started](evs); len(st) == 0 || st[0].Session != sid {
		t.Errorf("Started %v", st)
	}
	if r.d.State() != agent.Running {
		t.Fatalf("state %s", r.d.State())
	}
	r.feed(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"x"}`) // one another joined
	if r.d.State() != agent.Running {
		t.Fatal("an answer without usage ended the turn")
	}
	r.feed(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":1}},"id":"y"}`)
	if r.d.State() != agent.Idle {
		t.Fatal("the turn did not end")
	}
}

// Live 2026-12-13: a process taken up mid-turn whose earlier prompt was not in outstanding is
// steered by this daemon; agy 1.5.17 answers the earlier prompt with stopReason end_turn AND
// usage populated. Because the new prompt is still in outstanding, the earlier prompt's answer
// must not end the turn prematurely or split the in-progress message/thought.
func TestTakenUpSteerWithUsageDoesNotEndTurn(t *testing.T) {
	r := newRig(t)
	r.d.Attach(r.write, 3)
	for _, l := range []string{
		`{"jsonrpc":"2.0","result":` + openedJSON + `,"id":"ir-aa-2"}`,
		upd(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking part 1 "}}`),
	} {
		r.d.Feed([]byte(l), true)
	}
	r.take()
	if r.d.State() != agent.Running {
		t.Fatalf("state %s", r.d.State())
	}
	send(t, r.d, "in-2", "steer after restart")
	r.next("session/prompt")
	r.take()

	// Earlier daemon's prompt answers end_turn WITH usage as agy 1.5.17 takes in-2.
	r.feed(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":100,"outputTokens":20}},"id":"old-1"}`)
	evs := r.take()
	if r.d.State() != agent.Running {
		t.Fatalf("earlier prompt's answer ended the turn while in-2 was outstanding: state=%s", r.d.State())
	}
	if te := find[agent.TurnEnd](evs); len(te) != 0 {
		t.Fatalf("unexpected premature TurnEnd: %+v", te)
	}
	if rs := records(evs); len(rs) != 0 {
		t.Fatalf("thought split prematurely: %+v", rs)
	}
	if u := find[agent.TurnUsage](evs); len(u) != 1 || u[0].Tokens.Input != 100 {
		t.Fatalf("TurnUsage %+v", u)
	}

	// The thought finishes, then in-2 is recorded, then the reply arrives and in-2 finishes.
	r.feed(
		upd(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"part 2"}}`),
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"got it"}}`),
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":50,"outputTokens":10}},"id":"in-2"}`,
	)
	evs = r.take()
	if r.d.State() != agent.Idle {
		t.Fatalf("state %s, want idle", r.d.State())
	}
	if te := find[agent.TurnEnd](evs); len(te) != 1 || te[0].Reply != "got it" {
		t.Fatalf("TurnEnd %+v", te)
	}
	var kinds []string
	for _, e := range records(evs) {
		kinds = append(kinds, e.Kind+":"+e.Text)
	}
	if want := []string{"thinking:thinking part 1 part 2", "user:steer after restart", "assistant:got it"}; !slices.Equal(kinds, want) {
		t.Fatalf("records %q, want %q", kinds, want)
	}
}

// When two prompts were sent by an earlier daemon before a restart, ReplayInput restores both
// ids into outstanding so the first prompt's end_turn (even with usage, as in agy 1.5.17) does
// not end the turn before the second finishes.
func TestTakenUpReplayInputTwoPrompts(t *testing.T) {
	r := newRig(t)
	r.d.Attach(r.write, 3)
	r.d.Feed([]byte(`{"jsonrpc":"2.0","result":`+openedJSON+`,"id":"ir-aa-2"}`), true)
	r.d.ReplayInput([]byte(`{"jsonrpc":"2.0","id":"old-1","method":"session/prompt","params":{"sessionId":"` + sid + `","prompt":[{"type":"text","text":"one"}]}}`))
	r.d.Feed([]byte(upd(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"working"}}`)), true)
	r.d.ReplayInput([]byte(`{"jsonrpc":"2.0","id":"old-2","method":"session/prompt","params":{"sessionId":"` + sid + `","prompt":[{"type":"text","text":"two"}]}}`))
	r.take()

	// After restart: old-1 returns end_turn WITH usage; old-2 is still outstanding.
	r.feed(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":100,"outputTokens":10}},"id":"old-1"}`)
	evs := r.take()
	if r.d.State() != agent.Running {
		t.Fatalf("old-1 ended the turn while old-2 was still outstanding: state=%s", r.d.State())
	}
	if te := find[agent.TurnEnd](evs); len(te) != 0 {
		t.Fatalf("unexpected TurnEnd: %+v", te)
	}

	r.feed(
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"done"}}`),
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":20,"outputTokens":5}},"id":"old-2"}`,
	)
	evs = r.take()
	if r.d.State() != agent.Idle {
		t.Fatalf("state %s, want idle", r.d.State())
	}
	if te := find[agent.TurnEnd](evs); len(te) != 1 || te[0].Reply != "done" {
		t.Fatalf("TurnEnd %+v", te)
	}
}

func TestSignedOut(t *testing.T) {
	r := newRig(t)
	prog := filepath.Join(t.TempDir(), "agy")
	_ = os.WriteFile(prog, nil, 0o700)
	if _, err := r.d.Spawn(agent.SpawnOptions{Session: "ir-3", Cwd: "/w", Program: prog}); err != nil {
		t.Fatal(err)
	}
	r.d.Attach(r.write, 1)
	r.answer(r.next("initialize"), `{"protocolVersion":1}`)
	nw := r.next("session/new")
	id, _ := json.Marshal(nw["id"])
	r.feed(`{"jsonrpc":"2.0","id":` + string(id) + `,"error":{"code":-32000,"message":"Authentication required"}}`)
	if err := r.d.waitReady(context.Background()); err == nil {
		t.Fatal("open went well")
	}
	r.opened()
	if g := find[agent.GiveUp](r.take()); len(g) != 1 || g[0].Why != ErrSignedOut.Error() {
		t.Errorf("GiveUp %v", g)
	}
}

func TestToolsAndResults(t *testing.T) {
	for _, c := range []struct{ name, in, wantName, wantIn string }{
		{"run_command", `{"CommandLine":"ls -la","Cwd":"/w","WaitMsBeforeAsync":5000,"toolSummary":"List"}`, "bash", `{"command":"ls -la","cwd":"/w","description":"List"}`},
		{"write_file", `{"Content":"hello\n","Path":"/w/a.txt"}`, "write", `{"content":"hello\n","file_path":"/w/a.txt"}`},
		{"read_file", `{"Path":"/w/a.txt"}`, "read", `{"file_path":"/w/a.txt"}`},
		{"edit_file", `{"Path":"/w/a.txt","Replacement":"there","Target":"world"}`, "edit", `{"file_path":"/w/a.txt","new_string":"there","old_string":"world"}`},
		{"invoke_subagent", `{"Prompt":"Check imports","Role":"Reviewer","TypeName":"self"}`, "spawn_agent", `{"TypeName":"self","agent_path":"Reviewer","prompt":"Check imports"}`},
		{"swarm", `{"action":"models"}`, "swarm", `{"action":"models"}`},
		{"call_mcp_tool", `{"Arguments":{"file_path":"/@ir/host@n/a.go"},"ServerName":"ir","ToolName":"read"}`, "read", `{"file_path":"/@ir/host@n/a.go"}`},
		{"call_mcp_tool", `{"Arguments":{"Path":"x"},"ServerName":"ida","ToolName":"list"}`, "mcp__ida__list", `{"Path":"x"}`},
	} {
		name, in := toolOf(&update{Name: c.name, RawInput: json.RawMessage(c.in)})
		if name != c.wantName || mustJSON(in) != c.wantIn {
			t.Errorf("%s: %s %s, want %s %s", c.name, name, mustJSON(in), c.wantName, c.wantIn)
		}
	}
	failed := resultOf(&update{Content: json.RawMessage(`[{"type":"content","content":{"type":"text","text":"Created At: x\nCommand exited with code 2.\n\nCommand output:\nno\r\n"}}]`)})
	if !strings.HasPrefix(failed, "Created At: x\nCommand exited with code 2.") {
		t.Errorf("a failed command's header went: %q", failed)
	}
	if got := resultOf(&update{RawOutput: json.RawMessage(`{"output":"out"}`)}); got != "out" {
		t.Errorf("raw output %q", got)
	}
}

func init() { Endpoint = "" } // no test asks Google

// retrieveUserQuotaSummary as Antigravity's account gave it (2026-11-16), cut down: two groups, a
// week's and five hours' bucket each.
func TestWindows(t *testing.T) {
	var sum quotaSummary
	raw := `{"groups":[
		{"displayName":"Gemini Models","buckets":[
			{"bucketId":"gemini-weekly","window":"weekly","resetTime":"2026-11-23T06:54:28Z","remainingFraction":0.94489574},
			{"bucketId":"gemini-5h","window":"5h","resetTime":"2026-11-16T11:54:28Z","remainingFraction":0.8071351}]},
		{"displayName":"Claude and GPT models","buckets":[
			{"bucketId":"3p-weekly","window":"weekly","resetTime":"2026-11-20T01:05:02Z","remainingFraction":0.4992128},
			{"bucketId":"3p-5h","window":"5h","resetTime":"2026-11-16T16:43:06Z","remainingFraction":1},
			{"bucketId":"odd","window":"daily","remainingFraction":0.5}]}]}`
	if err := json.Unmarshal([]byte(raw), &sum); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range windowsOf(sum) {
		got = append(got, fmt.Sprintf("%s %s %.0f %d", w.Model, w.Group, w.Percent, w.ResetsAt))
	}
	want := []string{
		fmt.Sprintf("Claude · GPT session 0 %d", time.Date(2026, 11, 16, 16, 43, 6, 0, time.UTC).UnixMilli()),
		fmt.Sprintf("Claude · GPT weekly 50 %d", time.Date(2026, 11, 20, 1, 5, 2, 0, time.UTC).UnixMilli()),
		fmt.Sprintf("Gemini session 19 %d", time.Date(2026, 11, 16, 11, 54, 28, 0, time.UTC).UnixMilli()),
		fmt.Sprintf("Gemini weekly 6 %d", time.Date(2026, 11, 23, 6, 54, 28, 0, time.UTC).UnixMilli()),
	}
	if !slices.Equal(got, want) {
		t.Errorf("windows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// No login whose token has not run out: no quota, and no error to the session.
	Endpoint = "http://127.0.0.1:1"
	defer func() { Endpoint = "" }()
	if _, err := Windows(context.Background(), t.TempDir(), "1.5.9"); err != ErrNoLogin {
		t.Errorf("Windows without a login: %v", err)
	}
}

// agy -p /usage --output-format json as agy 1.5.16 gave it (2026-12-03), cut down: the Gemini
// group retrieveUserQuotaSummary no longer gives, and the other.
const usageJSON = `{"conversation_id":"","status":"SUCCESS","response":"Gemini Models\tWeekly Limit Remaining\t57%\n","num_turns":0,
	"command":{"name":"usage","data":{"description":"Within each group...","groups":[
		{"name":"Gemini Models","description":"Models within this group: Gemini 4 Neon","buckets":[
			{"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.5696427822113037,"reset_time":"2026-12-08T06:21:57Z"},
			{"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.8369152545928955,"reset_time":"2026-12-03T06:18:51Z"}]},
		{"name":"Claude and GPT models","buckets":[
			{"id":"3p-weekly","window":"weekly","remaining_fraction":0.5,"reset_time":"2026-12-06T02:14:47Z"},
			{"id":"3p-5h","window":"5h","remaining_fraction":1,"reset_time":"1970-01-01T00:00:00Z"}]}]}}}`

func TestUsage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for agy")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out.json")
	args := filepath.Join(dir, "args")
	prog := filepath.Join(dir, "agy")
	if err := os.WriteFile(out, []byte(usageJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prog, []byte("#!/bin/sh\necho \"$@\" > "+args+"\ncat "+out+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	Endpoint = "http://127.0.0.1:1"
	defer func() { Endpoint = "" }()
	ws, err := Usage(context.Background(), []string{prog}, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, w := range ws {
		got = append(got, fmt.Sprintf("%s %s %.0f %d", w.Model, w.Group, w.Percent, w.ResetsAt))
	}
	want := []string{
		"Claude · GPT session 0 0",
		fmt.Sprintf("Claude · GPT weekly 50 %d", time.Date(2026, 12, 6, 2, 14, 47, 0, time.UTC).UnixMilli()),
		fmt.Sprintf("Gemini session 16 %d", time.Date(2026, 12, 3, 6, 18, 51, 0, time.UTC).UnixMilli()),
		fmt.Sprintf("Gemini weekly 43 %d", time.Date(2026, 12, 8, 6, 21, 57, 0, time.UTC).UnixMilli()),
	}
	if !slices.Equal(got, want) {
		t.Errorf("windows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if b, _ := os.ReadFile(args); strings.TrimSpace(string(b)) != "-p /usage --output-format json" {
		t.Errorf("agy run with %q", b)
	}
	// An agy whose /usage says no quota (an API key's session exits 2): an error, Windows asked.
	_ = os.WriteFile(out, []byte(`{"status":"ERROR"}`), 0o600)
	if _, err := Usage(context.Background(), []string{prog}, os.Environ()); err == nil {
		t.Error("no groups: no error")
	}
}

// A session that names no model runs Iridium's default, Gemini 4 Hydrogen, and the catalog says
// so where agy has it; agy's own default otherwise.
func TestDefaultModel(t *testing.T) {
	withH := strings.Replace(openedJSON, `{"value":"gemini-4-argon","name":"Gemini 4 Argon"},`, `{"value":"gemini-4-argon","name":"Gemini 4 Argon"},{"value":"gemini-4-hydrogen","name":"Gemini 4 Hydrogen"},`, 1)
	withH = strings.Replace(withH, `{"modelId":"gemini-4-argon-low","name":"Gemini 4 Argon (Low)"},`, `{"modelId":"gemini-4-argon-low","name":"Gemini 4 Argon (Low)"},{"modelId":"gemini-4-hydrogen-xhigh","name":"Gemini 4 Hydrogen (XHigh)"},`, 1)
	var o opened
	if err := json.Unmarshal([]byte(withH), &o); err != nil {
		t.Fatal(err)
	}
	for _, m := range o.catalog() {
		if m.Default != (m.Value == DefaultModel) {
			t.Errorf("%s default %v", m.Value, m.Default)
		}
	}
	r := newRig(t)
	prog := filepath.Join(t.TempDir(), "agy")
	_ = os.WriteFile(prog, nil, 0o700)
	if _, err := r.d.Spawn(agent.SpawnOptions{Session: "ir-4", Cwd: "/w", Program: prog}); err != nil {
		t.Fatal(err)
	}
	r.d.Attach(r.write, 1)
	r.answer(r.next("initialize"), `{"protocolVersion":1}`)
	r.answer(r.next("session/new"), withH)
	c := r.next("session/set_config_option")
	if p := c["params"].(map[string]any); p["configId"] != "model" || p["value"] != DefaultModel {
		t.Fatalf("set_config_option %v", p)
	}
	// The rest answered: else the opening goroutine waits on, and logs after the test ends.
	r.answer(c, config(DefaultModel, "medium", "default"))
	for {
		select {
		case m := <-r.out:
			r.answer(m, config(DefaultModel, "medium", "default"))
			continue
		case <-r.d.ready:
		}
		break
	}
	r.opened()
	// A refreshed catalog without a default cannot resolve the default alias.
	r.d.mu.Lock()
	r.d.models = nil
	r.d.mu.Unlock()
	if err := r.d.SetModel(t.Context(), "default"); err != agent.ErrNoDefaultModel {
		t.Fatalf("no default: %v", err)
	}

}

// agy answers a turn's prompt before Send has the driver again (a fast fake under load, in CI):
// the prompt is still in the record before the answer.
func TestNoEchoAnsweredAtOnce(t *testing.T) {
	r := newRig(t)
	r.open("")
	r.take()
	r.wrote = func(m map[string]any) {
		if m["method"] == "session/prompt" {
			r.feed(
				upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}`),
				`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":5,"outputTokens":2}},"id":"in-1"}`,
			)
		}
	}
	send(t, r.d, "in-1", "hello")
	r.next("session/prompt")
	var kinds []string
	for _, e := range records(r.take()) {
		kinds = append(kinds, e.Kind+":"+e.Text)
	}
	if want := []string{"user:hello", "assistant:ok"}; !slices.Equal(kinds, want) {
		t.Errorf("records %v, want %v", kinds, want)
	}
	if r.d.State() != agent.Idle {
		t.Error("not idle")
	}
}

// A restart replays old calls, then takes live reads from the same process.
// Old paths may already refer to other files. Only snapshot live results.
func TestTakenUpReadImage(t *testing.T) {
	r := newRig(t)
	r.d.Attach(r.write, 3)
	path := filepath.Join(t.TempDir(), "screen.png")
	data := []byte("\x89PNG\r\n\x1a\nscreen")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	start := upd(fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":"p","name":"read_file","kind":"read","rawInput":{"Path":%q}}`, path))
	done := upd(`{"sessionUpdate":"tool_call_update","toolCallId":"p","status":"completed"}`)
	for _, replay := range []bool{true, false} {
		r.d.Feed([]byte(start), true)
		r.d.Feed([]byte(done), replay)
		got := records(r.take())
		if len(got) != 2 || got[1].Kind != "result" {
			t.Fatalf("read records: %+v", got)
		}
		if replay {
			if len(got[1].Content) != 0 {
				t.Fatal("history picked up today's file")
			}
			continue
		}
		raw, err := json.Marshal(got[1])
		if err != nil {
			t.Fatal(err)
		}
		b := transcript.Own(0, raw, -1, nil)
		if len(b) != 1 || len(b[0].Images) != 1 || b[0].Images[0].Data != base64.StdEncoding.EncodeToString(data) {
			t.Fatalf("missing picture after takeover: %+v", b)
		}
	}
}

// A picture agy read: its ACP says the path only, so the file is read where agy runs and kept
// with the result, as pictures does for the page (otae, 2026-11-23); not a text file, a
// failed read, nor one too big.
func TestPictureOfRead(t *testing.T) {
	dir := t.TempDir()
	png := filepath.Join(dir, "a.PNG")
	os.WriteFile(png, []byte("\x89PNG\r\n\x1a\nfake"), 0o600)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi"), 0o600)
	read := func(status, kind, path string) json.RawMessage {
		u := &update{Status: status, ToolKind: kind, RawInput: json.RawMessage(`{"Path":"` + path + `"}`)}
		_, pic := readResult(u, tool{}, "", "")
		return pic
	}
	got := read("completed", "read", png)
	var blocks []map[string]string
	if json.Unmarshal(got, &blocks) != nil || len(blocks) != 1 || blocks[0]["type"] != "image" || blocks[0]["mimeType"] != "image/png" || blocks[0]["data"] != base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfake")) {
		t.Fatalf("the picture: %s", got)
	}
	for _, c := range [][3]string{{"completed", "read", filepath.Join(dir, "a.txt")}, {"failed", "read", png}, {"completed", "execute", png}, {"completed", "read", filepath.Join(dir, "gone.png")}} {
		if b := read(c[0], c[1], c[2]); b != nil {
			t.Errorf("%v: %s", c, b)
		}
	}
	// By the location agy gives, too.
	u := &update{Status: "completed", ToolKind: "read"}
	u.Locations = append(u.Locations, struct {
		Path string `json:"path"`
	}{png})
	if _, pic := readResult(u, tool{}, "", ""); pic == nil {
		t.Errorf("by its location: none")
	}
}

// Remote passthrough reads (mcp_ir_read with /@ir/...) omit output content in ACP updates;
// readResult resolves the session's passthrough shadow for both pictures and text slices,
// and direct ACP image content blocks are kept without touching disk.
func TestRemotePassthroughReadImageAndText(t *testing.T) {
	tmp := t.TempDir()
	for _, k := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(k, tmp)
	}
	const session = "sess-remote-read"
	const imgPath = "/@ir/host@Kumo-2/tmp/zh.png"
	const txtPath = "/@ir/host@Kumo-2/tmp/notes.md"
	pngBytes := []byte("\x89PNG\r\n\x1a\nremote")
	txtBytes := []byte("alpha\nbeta\ngamma\n")

	eng := passthrough.Engine{Session: session, Exchange: func(req passthrough.FileRequest) (passthrough.FileReply, error) {
		if req.Path == imgPath {
			return passthrough.FileReply{Data: pngBytes}, nil
		}
		return passthrough.FileReply{Data: txtBytes}, nil
	}}
	if _, err := eng.Run(passthrough.Request{Op: "read", Path: imgPath}); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Run(passthrough.Request{Op: "read", Path: txtPath, Offset: 2, Limit: 1}); err != nil {
		t.Fatal(err)
	}

	var events []agent.Event
	d := New(Options{Session: session, Emit: func(e agent.Event) { events = append(events, e) }})
	d.Attach(func([]byte) error { return nil }, 1)

	d.Feed([]byte(upd(fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":"img1","name":"mcp_ir_read","kind":"other","rawInput":{"file_path":%q,"toolSummary":"View image"}}`, imgPath))), false)
	d.Feed([]byte(upd(fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":"img1","name":"mcp_ir_read","status":"completed","kind":"other","rawInput":{"file_path":%q,"toolSummary":"View image"}}`, imgPath))), false)
	d.Feed([]byte(upd(fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":"txt1","name":"mcp_ir_read","kind":"other","rawInput":{"file_path":%q,"offset":2,"limit":1}}`, txtPath))), false)
	d.Feed([]byte(upd(fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":"txt1","name":"mcp_ir_read","status":"completed","kind":"other","rawInput":{"file_path":%q,"offset":2,"limit":1}}`, txtPath))), false)
	d.Feed([]byte(upd(fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":"txt2","name":"call_mcp_tool","kind":"other","rawInput":{"ServerName":"ir","ToolName":"read","Arguments":{"file_path":%q,"offset":2,"limit":1}}}`, txtPath))), false)
	d.Feed([]byte(upd(fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":"txt2","name":"call_mcp_tool","status":"completed","kind":"other","rawInput":{"ServerName":"ir","ToolName":"read","Arguments":{"file_path":%q,"offset":2,"limit":1}}}`, txtPath))), false)
	d.Feed([]byte(upd(`{"sessionUpdate":"tool_call","toolCallId":"acp1","name":"mcp_ir_read","kind":"other","rawInput":{"file_path":"/@ir/host@Kumo-2/tmp/missing.png"}}`)), false)
	d.Feed([]byte(upd(`{"sessionUpdate":"tool_call_update","toolCallId":"acp1","status":"completed","content":[{"type":"content","content":{"type":"image","data":"YQ==","mimeType":"image/png"}}]}`)), false)

	recs := records(events)
	var byID = map[string]transcript.Entry{}
	for _, rec := range recs {
		if rec.Kind == string(api.BlockKindResult) {
			byID[rec.ID] = rec
		}
	}
	raw, _ := json.Marshal(byID["img1"])
	imgBlocks := transcript.Own(0, raw, -1, nil)
	if len(imgBlocks) != 1 || len(imgBlocks[0].Images) != 1 || imgBlocks[0].Images[0].Data != base64.StdEncoding.EncodeToString(pngBytes) {
		t.Fatalf("remote image result = %+v", imgBlocks)
	}
	if byID["txt1"].Text != "2: beta" {
		t.Fatalf("remote text slice = %q, want %q", byID["txt1"].Text, "2: beta")
	}
	if byID["txt2"].Text != "2: beta" {
		t.Fatalf("call_mcp_tool text slice = %q, want %q", byID["txt2"].Text, "2: beta")
	}
	raw2, _ := json.Marshal(byID["acp1"])
	acpBlocks := transcript.Own(0, raw2, -1, nil)
	if len(acpBlocks) != 1 || len(acpBlocks[0].Images) != 1 || acpBlocks[0].Images[0].Data != "YQ==" {
		t.Fatalf("inline ACP image = %+v", acpBlocks)
	}
}

func TestReadTextOf(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "sample.go")
	os.WriteFile(src, []byte("package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"), 0o600)
	bin := filepath.Join(dir, "bin.dat")
	os.WriteFile(bin, []byte{0x00, 0x01, 0x02}, 0o600)

	// Sliced read with StartLine/EndLine (as agy read_file passes).
	u := &update{Status: "completed", ToolKind: "read", RawInput: json.RawMessage(`{"Path":"` + src + `","StartLine":3,"EndLine":4}`)}
	got, _ := readResult(u, tool{name: "read"}, "", "")
	want := "3: func main() {\n4: \tprintln(\"hi\")"
	if got != want {
		t.Fatalf("read slice = %q, want %q", got, want)
	}

	// Whole read using location fallback when RawInput omits Path.
	u2 := &update{Status: "completed", ToolKind: "read"}
	u2.Locations = append(u2.Locations, struct {
		Path string `json:"path"`
	}{src})
	if full, _ := readResult(u2, tool{name: "read"}, "", ""); !strings.HasPrefix(full, "1: package main\n") || !strings.HasSuffix(full, "5: }") {
		t.Fatalf("full read = %q", full)
	}

	// Binary or failed read returns empty.
	if b, _ := readResult(&update{Status: "completed", ToolKind: "read", RawInput: json.RawMessage(`{"Path":"` + bin + `"}`)}, tool{name: "read"}, "", ""); b != "" {
		t.Fatalf("binary file should return empty, got %q", b)
	}
	if f, _ := readResult(&update{Status: "failed", ToolKind: "read", RawInput: json.RawMessage(`{"Path":"` + src + `"}`)}, tool{name: "read"}, "", ""); f != "" {
		t.Fatalf("failed read should return empty, got %q", f)
	}
}

// In auto mode, a mid-turn prompt sent right as agy asks for permission waits for the auto-allow
// reply and retries once if agy momentarily rejects it with "waiting for a permission".
func TestAutoPermissionMidTurnPromptRetry(t *testing.T) {
	r := newRig(t)
	r.open("auto")
	r.take()
	send(t, r.d, "in-1", "run tool")
	r.next("session/prompt")

	// Reject the first attempt of in-2 with agy's transient permission-wait error, then accept the retry.
	var mu sync.Mutex
	attempts := 0
	r.wrote = func(m map[string]any) {
		if m["method"] == "session/prompt" && m["id"] == "in-2" {
			mu.Lock()
			attempts++
			n := attempts
			mu.Unlock()
			if n == 1 {
				r.feed(`{"jsonrpc":"2.0","id":"in-2","error":{"code":-32000,"message":"Can't add this prompt while the running prompt is waiting for a permission or question answer."}}`)
			}
		}
	}

	r.feed(`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"` + sid + `","toolCall":{"toolCallId":"c1","name":"run_command","status":"pending","kind":"execute","title":"echo hi","rawInput":{"CommandLine":"echo hi"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]},"id":"perm-1"}`)
	send(t, r.d, "in-2", "follow up")

	// Expect the auto-allow response and two prompt attempts for in-2.
	seenAllow, seenPrompt := 0, 0
	deadline := time.After(3 * time.Second)
	for seenAllow < 1 || seenPrompt < 2 {
		select {
		case m := <-r.out:
			if m["id"] == "perm-1" {
				seenAllow++
			}
			if m["method"] == "session/prompt" && m["id"] == "in-2" {
				seenPrompt++
			}
		case <-deadline:
			t.Fatalf("timed out waiting for auto-allow (%d) and retried prompt (%d)", seenAllow, seenPrompt)
		}
	}
	r.feed(
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"in-1"}`,
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"done"}}`),
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":5,"outputTokens":2}},"id":"in-2"}`,
	)
	if r.d.State() != agent.Idle {
		t.Errorf("state = %s, want idle", r.d.State())
	}
	if errs := find[agent.TurnEnd](r.take()); len(errs) != 1 || errs[0].Reply != "done" {
		t.Errorf("unexpected TurnEnd: %+v", errs)
	}
}

// /compact: agy says nothing of a compaction but the prompt's answer (agy 1.5.10, seen
// 2026-11-27), so the turn is a compaction until it: its rule recorded, not your /compact; one
// sent while it compacts runs after it.
func TestCompact(t *testing.T) {
	r := newRig(t)
	r.open("")
	r.feed(upd(`{"sessionUpdate":"usage_update","used":332394,"size":1048576}`))
	r.take()
	send(t, r.d, "in-1", "/compact")
	r.next("session/prompt")
	if r.d.State() != agent.Compacting {
		t.Fatalf("state %v", r.d.State())
	}
	send(t, r.d, "in-2", "next")
	r.next("session/prompt")
	evs := r.take()
	if ts := find[agent.TurnStart](evs); len(ts) != 1 || ts[0].Input != "in-1" {
		t.Errorf("TurnStart %v", ts)
	}
	r.feed(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"in-1"}`)
	evs = append(evs, r.take()...)
	if c := find[agent.Compacted](evs); len(c) != 1 || c[0].Before != 332394 || c[0].Failed {
		t.Errorf("Compacted %+v", c)
	}
	if r.d.State() != agent.Running || len(find[agent.TurnEnd](evs)) != 0 {
		t.Fatalf("after the compaction: %v", r.d.State())
	}
	r.feed(
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}`),
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":5,"outputTokens":2}},"id":"in-2"}`,
	)
	evs = append(evs, r.take()...)
	rec := records(evs)
	if len(rec) != 3 || rec[0].Event != "compact" || rec[0].Compact == nil || rec[0].Compact.Before != 332394 || rec[1].Text != "next" || rec[2].Text != "ok" {
		t.Errorf("records %s", mustJSON(rec))
	}
	if te := find[agent.TurnEnd](evs); len(te) != 1 || te[0].CompactOnly {
		t.Errorf("TurnEnd %+v", te)
	}

	// Alone, the turn only compacted.
	send(t, r.d, "in-3", "/compact")
	r.next("session/prompt")
	r.feed(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"in-3"}`)
	evs = r.take()
	if te := find[agent.TurnEnd](evs); len(te) != 1 || !te[0].CompactOnly || r.d.State() != agent.Idle {
		t.Errorf("TurnEnd %+v, state %v", te, r.d.State())
	}
	if st := find[agent.StateChange](evs); len(st) == 0 || st[0].State != agent.Compacting {
		t.Errorf("StateChange %+v", st)
	}
}

// Auto-compaction in agy emits no dedicated ACP event; a sharp live drop from a high usage_update
// baseline records and emits Compacted, while a model switch resets the baseline so it does not.
func TestAutoCompact(t *testing.T) {
	r := newRig(t)
	r.open("")
	r.feed(upd(`{"sessionUpdate":"usage_update","used":120000,"size":1048576}`))
	r.take()
	// Minor drop does not trigger.
	r.feed(upd(`{"sessionUpdate":"usage_update","used":90000,"size":1048576}`))
	if c := find[agent.Compacted](r.take()); len(c) != 0 {
		t.Fatalf("minor drop triggered compaction: %+v", c)
	}
	// >=40% drop from >=50k triggers Compacted.
	r.feed(upd(`{"sessionUpdate":"usage_update","used":30000,"size":1048576}`))
	evs := r.take()
	if c := find[agent.Compacted](evs); len(c) != 1 || c[0].Before != 90000 || c[0].After != 30000 {
		t.Fatalf("auto-compaction = %+v, want before=90000 after=30000", c)
	}
	// Model switch clears the baseline so a lower usage_update afterwards is not mistaken for compaction.
	r.feed(upd(`{"sessionUpdate":"usage_update","used":150000,"size":1048576}`))
	r.take()
	r.feed(upd(`{"sessionUpdate":"config_option_update","configOptions":[{"id":"model","currentValue":"other-model","options":[{"value":"other-model","name":"Other"}]}]}`))
	r.feed(upd(`{"sessionUpdate":"usage_update","used":20000,"size":1048576}`))
	if c := find[agent.Compacted](r.take()); len(c) != 0 {
		t.Fatalf("model switch falsely triggered compaction: %+v", c)
	}
}

// When a second prompt is queued while the first is still running, current agy finishes the first
// prompt with its own per-prompt usage before running the second. Both prompts' usage must be
// emitted rather than dropping the earlier prompt's usage when outstanding is still non-empty.
func TestQueuedPromptUsage(t *testing.T) {
	r := newRig(t)
	r.open("")
	r.take()

	send(t, r.d, "in-1", "first")
	r.next("session/prompt")
	send(t, r.d, "in-2", "second")
	r.next("session/prompt")
	r.take()

	r.feed(
		upd(`{"sessionUpdate":"usage_update","used":1200,"size":1048576}`),
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"part1"}}`),
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":100,"outputTokens":20,"cachedReadTokens":500}},"id":"in-1"}`,
	)
	evs := r.take()
	if r.d.State() != agent.Running || len(find[agent.TurnEnd](evs)) != 0 {
		t.Fatalf("after in-1 with in-2 queued: state=%v turnEnds=%v", r.d.State(), find[agent.TurnEnd](evs))
	}
	u1 := find[agent.TurnUsage](evs)
	if len(u1) != 1 || u1[0].Tokens != (agent.Tokens{Input: 100, Output: 20, CacheRead: 500}) || u1[0].Context != 1200 {
		t.Fatalf("first TurnUsage = %+v", u1)
	}

	r.feed(
		upd(`{"sessionUpdate":"usage_update","used":1500,"size":1048576}`),
		upd(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"part2"}}`),
		`{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":30,"outputTokens":10,"cachedReadTokens":200}},"id":"in-2"}`,
	)
	evs = r.take()
	if r.d.State() != agent.Idle || len(find[agent.TurnEnd](evs)) != 1 {
		t.Fatalf("after in-2: state=%v turnEnds=%v", r.d.State(), find[agent.TurnEnd](evs))
	}
	u2 := find[agent.TurnUsage](evs)
	if len(u2) != 1 || u2[0].Tokens != (agent.Tokens{Input: 30, Output: 10, CacheRead: 200}) || u2[0].Context != 1500 {
		t.Fatalf("second TurnUsage = %+v", u2)
	}
}

// WaitAck holds mid-turn Send until agy answers the previous outstanding prompt, and stashes
// injected images so the completed icu/see MCP tool records them as step thumbnails.
func TestSendWaitAckAndToolImages(t *testing.T) {
	r := newRig(t)
	r.open("")
	r.take()

	send(t, r.d, "in-1", "take screenshot")
	r.next("session/prompt")

	// Start an icu MCP tool call (same wire shape as agy's call_mcp_tool).
	r.feed(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S","update":{"sessionUpdate":"tool_call","toolCallId":"tc-icu","name":"call_mcp_tool","title":"MCP Tool icu","status":"in_progress","rawInput":{"ServerName":"ir","ToolName":"icu","Arguments":{"script":"shot"}}}}}`)

	done := make(chan error, 1)
	go func() {
		done <- r.d.Send(t.Context(), agent.Message{
			ID:      "in-2",
			Text:    assemble.Input("<iridium>\nicu image attached\n</iridium>"),
			WaitAck: true,
			Images:  []agent.Image{{MediaType: "image/webp", Data: []byte("RIFF")}},
		})
	}()
	r.next("session/prompt")

	select {
	case err := <-done:
		t.Fatalf("Send(WaitAck) returned before agy answered in-1: %v", err)
	case <-time.After(40 * time.Millisecond):
	}

	r.feed(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"in-1"}`)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Send(WaitAck): %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Send(WaitAck) did not unblock after in-1 end_turn")
	}

	r.take()
	r.feed(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"S","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-icu","status":"completed","content":[{"type":"content","content":{"type":"text","text":"completed=1/1\n[screenshot attached to this turn]"}}]}}}`)
	evs := r.take()
	var gotPic json.RawMessage
	for _, e := range find[agent.Record](evs) {
		if e.Entry.Kind == string(api.BlockKindResult) && e.Entry.ID == "tc-icu" {
			gotPic = e.Entry.Content
		}
	}
	if !strings.Contains(string(gotPic), `"mimeType":"image/webp"`) {
		t.Fatalf("expected injected screenshot attached to icu tool result, got %s", string(gotPic))
	}
}

func TestOffloadedImagesOf(t *testing.T) {
	p := filepath.Join(t.TempDir(), "media_0.png")
	if err := os.WriteFile(p, []byte("PNGDATA"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := offloadedImagesOf("ok\n[Resource offloaded to file://" + p + "]")
	if !strings.Contains(string(got), `"mimeType":"image/png"`) {
		t.Fatalf("expected offloaded image snapshot, got %s", string(got))
	}
}
