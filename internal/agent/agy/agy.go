// Package agy is the Antigravity CLI driver: one `agy acp` per session (the Agent Client Protocol
// over stdio, newline-delimited JSON-RPC 2.0; agy 1.5.9), held by the holder, turned into the
// agent package's operations and events.
//
// agy makes the session's id (session/new) and the driver reports it with Started; a later start
// resumes it with session/resume, which gives no history again, and sets the model, its thinking
// level and the mode again: agy goes back to its own default for them. Iridium's system prompt goes
// in at session/new only (agy keeps the one a session began with).
//
// For hosted sessions the driver records the ACP stream, including the input ids: it
// hands each piece of the conversation over as a Record once it is whole, for the record Iridium
// keeps itself (transcript.Own). A session taken up from agy's store, of which Iridium has no
// record yet, is opened with session/load, whose history, replayed, is recorded the same way.
//
// A message sent while a turn runs joins it: agy answers the running prompt at once (end_turn, no
// usage) and runs the new one after; the turn ends with the answer to the last prompt.
//
// Approval modes: agy's own default, accept-edits and plan, and auto, which is agy's default with
// every permission it asks answered allow by the driver itself (agy's --dangerously-skip-permissions
// is a process's, so a switch to it would need a restart).
package agy

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/passthrough"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// MaxLine: longer output lines are skipped with a protocol error.
const MaxLine = 64 << 20

// Version is what Iridium tells agy it is (clientInfo).
const Version = "0.1.0"

// autoCompactMin is the minimum prior context (tokens) before a sharp usage_update drop is
// treated as an automatic compaction (agy ACP emits no explicit auto-compaction event).
const autoCompactMin = 50000

// ToolsHash fingerprints the MCP tool contract attached at session open/resume.
func ToolsHash() string {
	return agent.HashBytes([]byte(passthrough.Server), []byte("ir _file mcp"), []byte(passthrough.ToolsFingerprint()), []byte(strings.Join(passthrough.EnvVars, ",")))
}

// Modes: auto (agy's default, every ask allowed by the driver), then agy's own.
var Modes = []string{"auto", "default", "accept-edits", "plan"}

// DefaultMode is the mode an empty one means: auto, asking nothing, as for every agent.
const DefaultMode = "auto"

// DefaultModel is the model a session that names none runs (agy's own default is Gemini 4 Argon;
// Hydrogen, the user, 2026-11-16), where the account has it.
const DefaultModel = "gemini-4-hydrogen"

// Efforts are the thinking levels agy has (agy --help: --effort); each model takes some.
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

// agyMode is agy's mode for one of Iridium's.
func agyMode(mode string) string {
	if mode == "auto" {
		return "default"
	}
	return mode
}

var (
	ErrNotAttached = errors.New("agy: no agent process attached")
	errReplaced    = errors.New("agy: the agent process ended")
	// ErrSignedOut: agy has no login (session/new answers "Authentication required").
	ErrSignedOut = errors.New("agy is not signed in: run agy in a terminal once and sign in with Google")
)

type Options struct {
	Emit func(agent.Event)
	// Session is Iridium's session ID, used to locate remote passthrough shadows across restarts.
	Session string
	// IDPrefix starts every request id the driver makes; default "ir-" and a random part. A
	// prompt's id is its input's, so its answer names the input after a restart.
	IDPrefix string
	Logf     func(format string, a ...any)
	// Home is agy's directory (~/.gemini/antigravity-cli): its login, read for the account and
	// the quota. Empty: the user's.
	Home string
}

// open is what a process just spawned opens.
type open struct {
	cwd, session, prompt string
	history              bool // session/load: the history comes again, to be recorded
	files                bool
	mcpEnv               []map[string]string
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("agy: %s (%d)", e.Message, e.Code) }

type reply struct {
	result json.RawMessage
	err    error
}

// tool is a call begun and not yet done.
type tool struct {
	name  string
	input any
}

type pendingAsk struct {
	id    json.RawMessage // agy's request id, as sent
	allow string          // its options' ids
	deny  string
	ask   api.Ask
}

// Driver is one session's agy driver. See agent.Driver.
type Driver struct {
	agent.Base
	agent.Emitter

	home      string
	irSession string

	mu       sync.Mutex
	w        agent.Writer
	proc     int
	pending  map[string]chan reply
	want     *open
	ready    chan struct{} // closed once the session is open, or failed to (readyErr)
	readyErr error
	version  string
	usage    []string // agy's argv and env as Spawn runs it here, for /usage (Usage); nil at an executor
	usageEnv []string
	session  string
	model    string // agy's model (a configOptions value), as it last said
	effort   string // its thinking level
	pick     struct{ model, effort string }
	mode     string
	models   []agent.Model
	commands []agent.Command
	plan     string
	state    agent.State
	starting bool // a prompt went out while idle; its message has not come back yet
	loading  bool // session/load replays the history: recorded, nothing else
	// waiting: inputs sent and not yet in the conversation, oldest first; outstanding: prompts
	// sent by this daemon not yet answered. acked: per-outstanding prompt channel closed once agy
	// answers that prompt (for a mid-turn steer, agy answers the previous outstanding prompt as
	// soon as it ingests the new prompt).
	waiting     []string
	outstanding []string
	acked       map[string]chan struct{}
	// toolImages holds mid-turn injected images keyed by tool name ("icu"/"see") so the matching
	// completed MCP tool call records them as its transcript thumbnails.
	toolImages map[string][][]agent.Image
	// echoes: the texts of prompts recorded as they went out whose echo is still to come; agy
	// before 1.5.10 says each prompt back (user_message_chunk), 1.5.10 no longer does.
	echoes []string
	// joined: prompts sent while a turn was already running, held until the running prompt ends
	// or their echo arrives so we do not cut a message being streamed in half.
	joined []joinedPrompt
	// due: how many of joined agy took in (it answered the prompt before them, end_turn at once)
	// while a message or thought was still being written. agy answers at once, as the prompt
	// arrives, not where the model reads it: that is at its next step, so they are recorded where
	// what is being written ends, not inside it (a word or a code fence cut in two).
	due int
	// autoAllow: in-flight auto-permission response writes; Send waits for them before writing
	// session/prompt so agy does not refuse a mid-turn prompt while waiting for a permission.
	autoAllow []chan struct{}
	// inFlight: prompt payloads currently outstanding, kept so a mid-turn prompt refused solely
	// because agy is still processing an auto-allowed permission can be retried once.
	inFlight map[string]inflightPrompt
	// sent: a prompt that begins a turn, being written: agy says nothing of a turn before it has
	// it, so whatever it says next finds it in the conversation first (its answer may come before
	// Send has the lock again).
	sent    struct{ id, text string }
	asks    []pendingAsk
	tools   map[string]tool
	text    strings.Builder // the message being written
	thought strings.Builder // the thought being written
	reply   string
	title   string
	context int
	window  int
	// compacting: the /compact sent (its id), from when and the context then: agy says nothing
	// of a compaction but the prompt's answer (agy 1.5.10), so the turn is one until that.
	compacting struct {
		id     string
		since  time.Time
		before int
	}
}

type joinedPrompt struct {
	id, text string
}

type inflightPrompt struct {
	session string
	blocks  []map[string]any
	retries int
}

func New(o Options) *Driver {
	if o.Home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			o.Home = filepath.Join(h, ".gemini", "antigravity-cli")
		}
	}
	d := &Driver{home: o.Home, irSession: o.Session, mode: DefaultMode}
	d.Init(&d.mu, "agy", o.Emit, o.IDPrefix, o.Logf)
	d.reset()
	return d
}

func (d *Driver) reset() {
	d.pending = map[string]chan reply{}
	d.acked = map[string]chan struct{}{}
	d.toolImages = map[string][][]agent.Image{}
	d.ready = make(chan struct{})
	d.tools = map[string]tool{}
	d.state = agent.Idle
	d.starting, d.loading = false, false
	d.waiting, d.outstanding, d.asks, d.echoes, d.joined, d.autoAllow = nil, nil, nil, nil, nil, nil
	d.due = 0
	d.inFlight = map[string]inflightPrompt{}
	d.sent.id, d.sent.text = "", ""
	d.text.Reset()
	d.thought.Reset()
	d.reply = ""
}

// resetLocked forgets the process: its requests fail, its asks are gone, the turn is over.
func (d *Driver) resetLocked() {
	for id, ch := range d.pending {
		ch <- reply{err: errReplaced}
		delete(d.pending, id)
	}
	for id, ch := range d.acked {
		close(ch)
		delete(d.acked, id)
	}
	select {
	case <-d.ready:
	default:
		d.readyErr = errReplaced
		close(d.ready)
	}
	d.readyErr = nil
	d.session, d.model, d.effort, d.version = "", "", "", ""
	d.context, d.window, d.title = 0, 0, ""
	d.reset()
}

// SplitEffort splits "model:effort"; either may be empty.
func SplitEffort(s string) (model, effort string) {
	if i := strings.LastIndexByte(s, ':'); i >= 0 && slices.Contains(Efforts, s[i+1:]) {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// Spawn gives the holder's spec: `agy acp`, without Claude's keys or a parent session's variables,
// its self-update off (a protocol that moves under a running session), IRIDIUM_SESSION set.
func (d *Driver) Spawn(o agent.SpawnOptions) (hold.Spec, error) {
	env := agent.ForeignEnv(o.Env)
	argv, err := o.Command("agy", env)
	if err != nil {
		return hold.Spec{}, err
	}
	mode := cmp.Or(o.Mode, DefaultMode)
	if !slices.Contains(Modes, mode) {
		return hold.Spec{}, fmt.Errorf("agy: no approval mode %q (%s)", mode, strings.Join(Modes, ", "))
	}
	// The prompt is read here and goes in the protocol, wherever agy runs.
	prompt := ""
	if o.SystemPromptFile != "" {
		b, err := os.ReadFile(o.SystemPromptFile)
		if err != nil {
			return hold.Spec{}, err
		}
		prompt = string(b)
	}
	env = agent.SetEnv(env, "AGY_CLI_DISABLE_AUTO_UPDATE", "1")
	usageEnv := slices.Clone(env)
	env = agent.SetEnv(env, "IRIDIUM_SESSION", o.Session)
	env = agent.SetEnv(env, "IRIDIUM_AGENT", "agy")
	w := &open{cwd: o.Cwd, prompt: prompt, files: !o.Probe && o.Session != "", mcpEnv: mcpEnvOf(env)}
	if o.Resume {
		w.session, w.history = o.AgentSession, o.History
	}
	model, effort := SplitEffort(o.Model)
	d.mu.Lock()
	d.want, d.mode = w, mode
	d.irSession = cmp.Or(o.Session, d.irSession)
	d.pick.model, d.pick.effort = model, cmp.Or(effort, o.Effort)
	d.usage, d.usageEnv = argv, usageEnv
	d.mu.Unlock()
	return hold.Spec{Argv: append(argv, "acp"), Env: env, Cwd: o.Cwd}, nil
}

// Attach connects agent process proc. One just spawned gets the handshake and its session; one an
// earlier daemon started has both, and its output fed again brings them back.
func (d *Driver) Attach(w agent.Writer, proc int) {
	d.mu.Lock()
	if proc != d.proc {
		d.resetLocked()
	}
	d.w, d.proc = w, proc
	want := d.want
	d.want = nil
	ready := d.ready
	if want == nil {
		select {
		case <-ready:
		default:
			close(ready)
		}
	}
	d.mu.Unlock()
	if want != nil {
		go d.open(proc, want, ready)
	}
}

// opened is what session/new, /resume and /load answer.
type opened struct {
	SessionID string `json:"sessionId"`
	Models    *struct {
		Available []struct {
			ID   string `json:"modelId"`
			Name string `json:"name"`
		} `json:"availableModels"`
		Current string `json:"currentModelId"`
	} `json:"models"`
	Modes *struct {
		Current string `json:"currentModeId"`
	} `json:"modes"`
	Config []configOption `json:"configOptions"`
	Meta   *struct {
		Antigravity *struct {
			Tier *struct {
				Name string `json:"name"`
			} `json:"tier"`
		} `json:"antigravity"`
	} `json:"_meta"`
}

type configOption struct {
	ID      string `json:"id"`
	Current string `json:"currentValue"`
	Options []struct {
		Value string `json:"value"`
		Name  string `json:"name"`
	} `json:"options"`
}

func (o *opened) option(id string) *configOption {
	for i := range o.Config {
		if o.Config[i].ID == id {
			return &o.Config[i]
		}
	}
	return nil
}

// catalog is the models agy offers, each with the levels it takes: its availableModels are each a
// model at a level ("gemini-4-argon-high"), its model option the models.
func (o *opened) catalog() []agent.Model {
	mo := o.option("model")
	if mo == nil || o.Models == nil {
		return nil
	}
	def := ""
	var out []agent.Model
	for _, opt := range mo.Options {
		m := agent.Model{Value: opt.Value, Name: opt.Name}
		for _, a := range o.Models.Available {
			if lvl, ok := strings.CutPrefix(a.ID, opt.Value+"-"); ok && slices.Contains(Efforts, lvl) {
				m.Efforts = append(m.Efforts, lvl)
				if a.ID == o.Models.Current {
					def = opt.Value
				}
			} else if a.ID == opt.Value && a.ID == o.Models.Current {
				def = opt.Value
			}
		}
		slices.SortFunc(m.Efforts, func(a, b string) int { return slices.Index(Efforts, a) - slices.Index(Efforts, b) })
		m.NoEffort = len(m.Efforts) == 0
		out = append(out, m)
	}
	// Iridium's default, where agy has it, in place of agy's own.
	if slices.ContainsFunc(out, func(m agent.Model) bool { return m.Value == DefaultModel }) {
		def = DefaultModel
	}
	for i := range out {
		out[i].Default = out[i].Value == def
	}
	return out
}

// open does the handshake, opens the session and sets it as the session wants it.
func (d *Driver) open(proc int, w *open, ready chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var o opened
	err := func() error {
		r, err := d.call(ctx, "initialize", map[string]any{
			"protocolVersion":    1,
			"clientInfo":         map[string]string{"name": "iridium", "title": "Iridium", "version": Version},
			"clientCapabilities": map[string]any{"fs": map[string]bool{"readTextFile": false, "writeTextFile": false}, "terminal": false},
		})
		if err != nil {
			return err
		}
		var hello struct {
			Info struct {
				Version string `json:"version"`
			} `json:"agentInfo"`
		}
		_ = json.Unmarshal(r, &hello)
		d.mu.Lock()
		d.version = hello.Info.Version
		d.mu.Unlock()
		mcpServers := []any{}
		if w.files {
			envList := w.mcpEnv
			if envList == nil {
				envList = []map[string]string{}
			}
			mcpServers = append(mcpServers, map[string]any{
				"name":    passthrough.Server,
				"command": "ir",
				"args":    []string{"_file", "mcp"},
				"env":     envList,
			})
		}
		params := map[string]any{"cwd": w.cwd, "mcpServers": mcpServers}
		switch {
		case w.session != "" && w.history:
			d.mu.Lock()
			d.loading = true
			d.mu.Unlock()
			params["sessionId"] = w.session
			r, err = d.call(ctx, "session/load", params)
			d.mu.Lock()
			d.sealLocked()
			d.loading = false
			d.mu.Unlock()
		case w.session != "":
			params["sessionId"] = w.session
			r, err = d.call(ctx, "session/resume", params)
		default:
			if w.prompt != "" {
				params["_meta"] = map[string]any{"antigravity": map[string]any{"systemPrompt": map[string]any{"append": w.prompt}}}
			}
			r, err = d.call(ctx, "session/new", params)
		}
		if err != nil {
			return err
		}
		if err := json.Unmarshal(r, &o); err != nil {
			return fmt.Errorf("agy: opening the session: %w", err)
		}
		o.SessionID = cmp.Or(o.SessionID, w.session)
		d.mu.Lock()
		d.learnLocked(&o)
		model, effort, mode := d.pick.model, d.pick.effort, d.mode
		// None named: Iridium's default, where the account has it.
		if model == "" && slices.ContainsFunc(d.models, func(m agent.Model) bool { return m.Value == DefaultModel }) {
			model = DefaultModel
			d.pick.model = model
		}
		d.mu.Unlock()
		// agy goes back to its own default model, level and mode at every start.
		if model != "" && model != d.modelNow() {
			if err := d.setOption(ctx, "model", model); err != nil {
				d.Logf("agy: model %s: %v", model, err)
			}
		}
		if effort != "" {
			if err := d.SetEffort(ctx, effort); err != nil {
				d.Logf("agy: level %s: %v", effort, err)
			}
		}
		return d.setOption(ctx, "mode", agyMode(mode))
	}()
	// The commands come right after the session opens.
	time.Sleep(300 * time.Millisecond)
	d.mu.Lock()
	if d.proc != proc || d.ready != ready {
		d.mu.Unlock()
		return
	}
	d.readyErr = err
	if d.session != "" {
		d.EmitLocked(agent.Started{Session: d.session, Model: d.model, Effort: d.effort})
	}
	d.EmitLocked(agent.Hello{Version: d.version, Mode: d.mode, Models: d.models, Commands: d.commands, Account: d.account(), Plan: d.plan})
	if err != nil {
		why := "agy did not open the session: " + err.Error()
		var re *rpcError
		if errors.As(err, &re) && re.Code == -32000 && strings.Contains(strings.ToLower(re.Message), "auth") {
			why = ErrSignedOut.Error()
		}
		d.EmitLocked(agent.GiveUp{Why: why})
	}
	close(ready)
	d.DrainLocked()
}

// learnLocked takes in what opening the session said.
func (d *Driver) learnLocked(o *opened) {
	if o.SessionID != "" {
		d.session = o.SessionID
	}
	if c := o.catalog(); c != nil {
		d.models = c
	}
	if mo := o.option("model"); mo != nil {
		d.model = mo.Current
	}
	if lo := o.option("thought_level"); lo != nil {
		d.effort = lo.Current
	}
	if o.Meta != nil && o.Meta.Antigravity != nil && o.Meta.Antigravity.Tier != nil {
		d.plan = o.Meta.Antigravity.Tier.Name
	}
}

// defaultModel is the model the list marks default (models): Iridium's where agy has it, else
// agy's own; "" before agy has said its models.
func (d *Driver) defaultModel() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range d.models {
		if m.Default {
			return m.Value
		}
	}
	return ""
}

func (d *Driver) modelNow() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.model
}

// account is the e-mail agy is signed in with, from its login file; with d.mu held.
func (d *Driver) account() string {
	t, err := readLogin(d.home)
	if err != nil {
		return ""
	}
	return t.Email
}

func (d *Driver) Detach() {
	d.mu.Lock()
	d.resetLocked()
	d.w = nil
	d.DrainLocked()
}

func (d *Driver) State() agent.State {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state
}

func (d *Driver) busy() bool { return d.starting || d.state != agent.Idle }

// waitReady waits for the session to open.
func (d *Driver) waitReady(ctx context.Context) error {
	d.mu.Lock()
	ready := d.ready
	d.mu.Unlock()
	select {
	case <-ready:
	case <-ctx.Done():
		return ctx.Err()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.readyErr != nil {
		return d.readyErr
	}
	if d.w == nil {
		return ErrNotAttached
	}
	if d.session == "" {
		return errors.New("agy: no session open")
	}
	return nil
}

// Send writes a prompt under the input's id, its pictures with it. One while a turn runs joins
// the turn: agy runs it after the one running.
func (d *Driver) Send(ctx context.Context, m agent.Message) error {
	text := m.Text.String()
	if m.ID == "" || (text == "" && len(m.Images) == 0) {
		return errors.New("agy: a message needs an id and text")
	}
	if err := d.waitReady(ctx); err != nil {
		return err
	}
	blocks := []map[string]any{}
	if text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	for _, im := range m.Images {
		blocks = append(blocks, map[string]any{"type": "image", "data": base64.StdEncoding.EncodeToString(im.Data), "mimeType": im.MediaType})
	}
	// Wait for any in-flight auto-permission answers to be written to agy before sending a
	// prompt, avoiding agy's "waiting for a permission or question answer" rejection.
	for {
		d.mu.Lock()
		var wait chan struct{}
		if len(d.autoAllow) > 0 {
			wait = d.autoAllow[0]
		}
		d.mu.Unlock()
		if wait == nil {
			break
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	d.mu.Lock()
	if d.w == nil {
		d.mu.Unlock()
		return ErrNotAttached
	}
	if !d.busy() {
		d.starting = true
		d.sent.id, d.sent.text = m.ID, text
	}
	var prevAck, selfAck chan struct{}
	if d.busy() && len(d.outstanding) > 0 {
		prevAck = d.acked[d.outstanding[len(d.outstanding)-1]]
	}
	selfAck = make(chan struct{})
	d.acked[m.ID] = selfAck
	var stashedTag string
	if !m.Human && m.WaitAck && len(m.Images) > 0 {
		stashedTag = toolTagForInject(text)
		d.toolImages[stashedTag] = append(d.toolImages[stashedTag], slices.Clone(m.Images))
	}
	d.waiting = append(d.waiting, m.ID)
	d.outstanding = append(d.outstanding, m.ID)
	ch := make(chan reply, 1)
	d.pending[m.ID] = ch
	session := d.session
	d.inFlight[m.ID] = inflightPrompt{session: session, blocks: blocks}
	d.mu.Unlock()
	if err := d.write(request(m.ID, "session/prompt", map[string]any{"sessionId": session, "prompt": blocks})); err != nil {
		d.mu.Lock()
		if d.sent.id == m.ID {
			d.sent.id, d.sent.text = "", ""
		}
		delete(d.pending, m.ID)
		delete(d.inFlight, m.ID)
		d.waiting = slices.DeleteFunc(d.waiting, func(id string) bool { return id == m.ID })
		d.outstanding = slices.DeleteFunc(d.outstanding, func(id string) bool { return id == m.ID })
		d.closeAckedLocked(m.ID)
		if !m.Human && m.WaitAck && len(m.Images) > 0 {
			if q := d.toolImages[stashedTag]; len(q) > 0 {
				d.toolImages[stashedTag] = q[:len(q)-1]
			}
		}
		if d.state == agent.Idle {
			d.starting = false
		}
		d.mu.Unlock()
		return err
	}
	go func() { <-ch }() // the answer ends the turn in feed
	d.mu.Lock()
	if d.sent.id == m.ID {
		d.sent.id, d.sent.text = "", ""
	}
	if slices.Contains(d.waiting, m.ID) { // not already taken by its echo, or what came after it
		d.tookLocked(m.ID, text)
	}
	d.DrainLocked()
	if m.WaitAck && prevAck != nil {
		agent.WaitAck(ctx, prevAck, selfAck)
	}
	return nil
}

// tookLocked: prompt id is out, so in the conversation: recorded and told taken now, not at its
// echo (agy 1.5.10 has none). One sent while a turn already runs is held in joined until the
// running prompt finishes or its echo arrives so a message being streamed is not cut in half.
func (d *Driver) tookLocked(id, text string) {
	if d.state == agent.Idle {
		d.sealLocked()
		d.take1(id)
		d.reply = ""
		if strings.TrimSpace(text) == "/compact" {
			// Shown as a compaction (its rule), not as your /compact.
			d.compacting.id, d.compacting.since, d.compacting.before = id, time.Now(), d.context
			d.move(agent.Compacting, id)
			return
		}
		d.move(agent.Running, id)
		if text != "" {
			d.EmitLocked(agent.Record{Entry: transcript.Entry{Kind: string(api.BlockKindUser), Text: text, ID: id}, Sent: true})
			d.echoes = append(d.echoes, text)
		}
		return
	}
	d.take1(id)
	if text != "" {
		d.joined = append(d.joined, joinedPrompt{id: id, text: text})
		d.echoes = append(d.echoes, text)
	}
}

// flushJoinedLocked records a prompt held in joined (the first when text is "", else the first
// matching text).
func (d *Driver) flushJoinedLocked(text string) {
	if len(d.joined) == 0 {
		return
	}
	i := 0
	if text != "" {
		i = slices.IndexFunc(d.joined, func(j joinedPrompt) bool { return j.text == text })
		if i < 0 {
			return
		}
	}
	j := d.joined[i]
	d.joined = slices.Delete(d.joined, i, i+1)
	d.EmitLocked(agent.Record{Entry: transcript.Entry{Kind: string(api.BlockKindUser), Text: j.text, ID: j.id}, Sent: true})
}

// Interrupt cancels the turn: agy answers the prompt "cancelled". What it still asks is void.
func (d *Driver) Interrupt(ctx context.Context) error {
	if err := d.waitReady(ctx); err != nil {
		return err
	}
	d.mu.Lock()
	asks := d.asks
	d.asks = nil
	session := d.session
	for _, a := range asks {
		d.EmitLocked(agent.AskCancel{RequestID: a.ask.RequestID})
	}
	d.DrainLocked()
	for _, a := range asks {
		_ = d.write(map[string]any{"jsonrpc": "2.0", "id": a.id, "result": map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}})
	}
	return d.write(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]string{"sessionId": session}})
}

// Answer answers a permission ask: allow (always too: Iridium keeps the rule), or deny.
func (d *Driver) Answer(ctx context.Context, a api.Answer) error {
	d.mu.Lock()
	i := slices.IndexFunc(d.asks, func(p pendingAsk) bool { return p.ask.RequestID == a.RequestID })
	if i < 0 {
		d.mu.Unlock()
		return fmt.Errorf("agy: no open ask %s", a.RequestID)
	}
	p := d.asks[i]
	if a.Kind != "" && a.Kind != p.ask.Kind {
		d.mu.Unlock()
		return fmt.Errorf("agy: ask %s is a %s, not a %s", a.RequestID, p.ask.Kind, a.Kind)
	}
	if d.w == nil {
		d.mu.Unlock()
		return ErrNotAttached
	}
	d.asks = slices.Delete(d.asks, i, i+1)
	proc := d.proc
	d.mu.Unlock()
	option := p.deny
	if a.Allow || a.Always {
		option = p.allow
	}
	if err := d.write(map[string]any{"jsonrpc": "2.0", "id": p.id, "result": map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": option}}}); err != nil {
		d.mu.Lock()
		if d.proc == proc {
			d.asks = append(d.asks, p)
		}
		d.mu.Unlock()
		return err
	}
	d.mu.Lock()
	if len(d.asks) == 0 && d.state == agent.Waiting {
		d.move(agent.Running, "")
	}
	d.EmitLocked(agent.AskCancel{RequestID: a.RequestID})
	d.DrainLocked()
	return nil
}

// SetModel switches the model, maybe "model:level"; the level set goes back on where the new
// model takes it (agy's levels are each model's).
func (d *Driver) SetModel(ctx context.Context, model string) error {
	name, level := SplitEffort(model)
	if err := d.waitReady(ctx); err != nil {
		return err
	}
	// None named (the session layer says "default"): the one the list marks default. agy has no
	// such id ("Unknown model ID: default" since 1.5.10), so picking Hydrogen did nothing.
	if name == "" || name == "default" {
		name = d.defaultModel()
		if name == "" {
			return agent.ErrNoDefaultModel
		}
	}
	if err := d.setOption(ctx, "model", name); err != nil {
		return err
	}
	d.mu.Lock()
	d.pick.model = name
	level = cmp.Or(level, d.pick.effort)
	d.EmitLocked(agent.Started{Session: d.session, Model: d.model, Effort: d.effort})
	d.DrainLocked()
	if level == "" || !d.takes(name, level) {
		return nil
	}
	return d.SetEffort(ctx, level)
}

// takes: model takes level, as the catalog says (one it does not know: yes).
func (d *Driver) takes(model, level string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range d.models {
		if m.Value == model {
			return slices.Contains(m.Efforts, level)
		}
	}
	return true
}

// SetEffort sets the thinking level, if the model takes it.
func (d *Driver) SetEffort(ctx context.Context, level string) error {
	d.mu.Lock()
	model := d.model
	d.mu.Unlock()
	if !d.takes(model, level) {
		return fmt.Errorf("agy: %s takes no thinking level %q", model, level)
	}
	if err := d.setOption(ctx, "thought_level", level); err != nil {
		return err
	}
	d.mu.Lock()
	d.pick.effort = level
	d.EmitLocked(agent.Started{Session: d.session, Model: d.model, Effort: d.effort})
	d.DrainLocked()
	return nil
}

// SetMode switches at once: agy's mode, auto being its default.
func (d *Driver) SetMode(ctx context.Context, mode string) error {
	if !slices.Contains(Modes, mode) {
		return fmt.Errorf("agy: no approval mode %q (%s)", mode, strings.Join(Modes, ", "))
	}
	if err := d.waitReady(ctx); err != nil {
		return err
	}
	if err := d.setOption(ctx, "mode", agyMode(mode)); err != nil {
		return err
	}
	d.mu.Lock()
	d.mode = mode
	// Asks open when auto comes on are allowed now.
	var allow []pendingAsk
	if mode == "auto" {
		allow = slices.Clone(d.asks)
	}
	d.mu.Unlock()
	for _, p := range allow {
		_ = d.Answer(ctx, api.Answer{RequestID: p.ask.RequestID, Allow: true})
	}
	return nil
}

// setOption sets one of the session's config options; what agy answers is taken in.
func (d *Driver) setOption(ctx context.Context, id, value string) error {
	d.mu.Lock()
	session := d.session
	d.mu.Unlock()
	r, err := d.call(ctx, "session/set_config_option", map[string]any{"sessionId": session, "configId": id, "value": value})
	if err != nil {
		return err
	}
	var o opened
	if json.Unmarshal(r, &o) == nil {
		d.mu.Lock()
		d.configLocked(o.Config)
		d.mu.Unlock()
	}
	return nil
}

// configLocked takes in the config options agy says it has now.
func (d *Driver) configLocked(opts []configOption) {
	for _, c := range opts {
		switch c.ID {
		case "model":
			d.model = c.Current
		case "thought_level":
			d.effort = c.Current
		}
	}
}

// Context is what agy last said of the context: tokens used of its size; no breakdown.
func (d *Driver) Context(ctx context.Context) (*api.Context, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.window == 0 {
		return nil, errors.New("agy: no context usage until the next answer")
	}
	return &api.Context{Used: d.context, Max: d.window, At: time.Now().UnixMilli()}, nil
}

// Quota is the account's quota windows, once the session is open: agy's own /usage (Usage), or
// where that fails retrieveUserQuotaSummary (Windows); none where agy runs at an executor (its
// login is there) or neither answers. Each turn's tokens come with
// TurnUsage; agy keeps no totals.
func (d *Driver) Quota(ctx context.Context) (*agent.Usage, error) {
	// After the handshake: the account the windows are kept under is known by then. A process
	// taken up knows its session once its output fed again has said it.
	for {
		err := d.waitReady(ctx)
		if err == nil {
			break
		}
		d.mu.Lock()
		opening := d.readyErr == nil && d.w != nil && d.session == ""
		d.mu.Unlock()
		if !opening {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	u := &agent.Usage{Models: map[string]agent.ModelUsage{}}
	d.mu.Lock()
	version, argv, env := d.version, d.usage, d.usageEnv
	d.mu.Unlock()
	if argv == nil { // a process an earlier daemon started: agy as found here
		env = agent.SetEnv(agent.ForeignEnv(os.Environ()), "AGY_CLI_DISABLE_AUTO_UPDATE", "1")
		if p, err := agent.LookPath("agy", env); err == nil {
			argv = []string{p}
		}
	}
	ws, err := Usage(ctx, argv, env)
	if err != nil || len(ws) == 0 {
		if err != nil {
			d.Logf("agy: quota: %v", err)
		}
		if ws, err = Windows(ctx, d.home, version); err != nil {
			d.Logf("agy: quota: %v", err)
			return u, nil
		}
	}
	u.Windows = ws
	return u, nil
}

// ---- requests ----

func request(id, method string, params any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
}

// call sends a request and waits for its answer; agy's error is an error.
func (d *Driver) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	d.mu.Lock()
	if d.w == nil {
		d.mu.Unlock()
		return nil, ErrNotAttached
	}
	id := d.NextID()
	ch := make(chan reply, 1)
	d.pending[id] = ch
	d.mu.Unlock()
	drop := func() {
		d.mu.Lock()
		delete(d.pending, id)
		d.mu.Unlock()
	}
	if err := d.write(request(id, method, params)); err != nil {
		drop()
		return nil, err
	}
	select {
	case r := <-ch:
		return r.result, r.err
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
}

func (d *Driver) write(v any) error {
	d.mu.Lock()
	w := d.w
	d.mu.Unlock()
	if w == nil {
		return ErrNotAttached
	}
	line, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w(line)
}

// ---- output ----

type frame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

func idText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// Feed handles one line of output. replay: an earlier daemon saw it; never answered.
func (d *Driver) Feed(line []byte, replay bool) {
	d.mu.Lock()
	answer := d.feed(line, replay)
	w := d.w
	var done chan struct{}
	if answer != nil && w != nil {
		done = make(chan struct{})
		d.autoAllow = append(d.autoAllow, done)
	}
	d.DrainLocked()
	if answer != nil && w != nil {
		go func() {
			defer func() {
				d.mu.Lock()
				d.autoAllow = slices.DeleteFunc(d.autoAllow, func(c chan struct{}) bool { return c == done })
				d.mu.Unlock()
				close(done)
			}()
			_ = w(answer)
		}()
	}
}

func (d *Driver) feed(line []byte, replay bool) []byte {
	if len(line) > MaxLine {
		d.EmitLocked(agent.ProtocolError{Reason: "line_too_long", Detail: fmt.Sprintf("%d bytes, skipped", len(line))})
		return nil
	}
	line = bytes.TrimSpace(line)
	var f frame
	if len(line) == 0 || line[0] != '{' || json.Unmarshal(line, &f) != nil {
		d.EmitLocked(agent.ProtocolError{Reason: "bad_line", Detail: string(line[:min(len(line), 200)])})
		return nil
	}
	// What agy says now comes after the prompt that begins a turn, still being written by Send.
	if id := d.sent.id; id != "" && !replay && !d.loading {
		text := d.sent.text
		d.sent.id, d.sent.text = "", ""
		if slices.Contains(d.waiting, id) {
			d.tookLocked(id, text)
		}
	}
	switch {
	case f.Method != "" && len(f.ID) > 0:
		return d.serverRequest(&f, replay)
	case f.Method != "":
		if f.Method == "session/update" {
			d.update(f.Params, replay)
		} else {
			d.Note(f.Method)
		}
	case len(f.ID) > 0:
		d.response(&f, replay)
	}
	return nil
}

// stopped is a prompt's answer.
type stopped struct {
	StopReason string `json:"stopReason"`
	Usage      *struct {
		Input      int `json:"inputTokens"`
		Output     int `json:"outputTokens"`
		CacheRead  int `json:"cachedReadTokens"`
		CacheWrite int `json:"cachedWriteTokens"`
	} `json:"usage"`
}

// ReplayInput restores session/prompt request ids an earlier daemon wrote to stdin before
// out.log at or after their offset is replayed, so responses to those prompts are matched in
// outstanding instead of falling back to the heuristic for unknown ids.
func (d *Driver) ReplayInput(line []byte) {
	var f struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.Unmarshal(line, &f) != nil || f.Method != "session/prompt" || len(f.ID) == 0 {
		return
	}
	id := idText(f.ID)
	if id == "" {
		return
	}
	d.mu.Lock()
	if !slices.Contains(d.outstanding, id) {
		d.outstanding = append(d.outstanding, id)
		d.acked[id] = make(chan struct{})
	}
	d.mu.Unlock()
}

func (d *Driver) closeAckedLocked(id string) {
	if ch, ok := d.acked[id]; ok {
		close(ch)
		delete(d.acked, id)
	}
}

func toolTagForInject(text string) string {
	switch {
	case strings.Contains(text, "icu image attached") || strings.Contains(text, "icu:"):
		return passthrough.ToolICU
	case strings.Contains(text, "see image attached") || strings.Contains(text, "see:"):
		return passthrough.ToolSee
	default:
		return ""
	}
}

func (d *Driver) takeToolImagesLocked(name string) json.RawMessage {
	q := d.toolImages[name]
	key := name
	if len(q) == 0 {
		q = d.toolImages[""]
		key = ""
	}
	if len(q) == 0 {
		return nil
	}
	imgs := q[0]
	if len(q) == 1 {
		delete(d.toolImages, key)
	} else {
		d.toolImages[key] = q[1:]
	}
	out := make([]map[string]string, 0, len(imgs))
	for _, im := range imgs {
		if len(im.Data) == 0 {
			continue
		}
		out = append(out, map[string]string{
			"type":     "image",
			"data":     base64.StdEncoding.EncodeToString(im.Data),
			"mimeType": im.MediaType,
		})
	}
	if len(out) == 0 {
		return nil
	}
	b, _ := json.Marshal(out)
	return b
}

// response: an answer to a request. A prompt's ends the turn when it answers the last prompt sent;
// one of an earlier daemon's whose id was not restored from in.log ends the turn only when no
// prompt sent since is still outstanding and it carries usage or is not end_turn.
func (d *Driver) response(f *frame, replay bool) {
	id := idText(f.ID)
	if ch, ok := d.pending[id]; ok {
		delete(d.pending, id)
		var err error
		if f.Error != nil {
			err = f.Error
		}
		ch <- reply{result: f.Result, err: err}
	}
	if f.Error != nil {
		if i := slices.Index(d.outstanding, id); i >= 0 {
			// In auto mode, a mid-turn prompt may arrive right before agy processes our
			// auto-allow response to session/request_permission. Retry it shortly instead of
			// dropping the user's message.
			if !replay && d.mode == "auto" && strings.Contains(f.Error.Message, "waiting for a permission") {
				if p, ok := d.inFlight[id]; ok && p.retries < 3 {
					p.retries++
					d.inFlight[id] = p
					proc := d.proc
					go func() {
						time.Sleep(150 * time.Millisecond)
						d.mu.Lock()
						if d.proc != proc || d.w == nil || !slices.Contains(d.outstanding, id) {
							d.mu.Unlock()
							return
						}
						d.pending[id] = make(chan reply, 1)
						d.mu.Unlock()
						_ = d.write(request(id, "session/prompt", map[string]any{"sessionId": p.session, "prompt": p.blocks}))
					}()
					return
				}
			}
			delete(d.inFlight, id)
			// A prompt refused: it never joins the conversation.
			d.outstanding = slices.Delete(d.outstanding, i, i+1)
			d.closeAckedLocked(id)
			d.take1(id)
			if !replay {
				d.EmitLocked(agent.ProtocolError{Reason: "unexpected", Detail: "agy refused a message: " + f.Error.Message})
			}
			if len(d.outstanding) == 0 && d.starting && d.state == agent.Idle {
				d.starting = false
			}
			// The prompt of the turn going on failed (an API's error): the turn is over, and why
			// is told (it stayed running before, its words only in the log).
			if !replay && len(d.outstanding) == 0 && d.state != agent.Idle {
				d.sealLocked()
				d.EmitLocked(agent.TurnFailed{Why: f.Error.Message})
				d.settled()
			}
		}
		return
	}
	delete(d.inFlight, id)
	var s stopped
	if json.Unmarshal(f.Result, &s) != nil || s.StopReason == "" {
		// Opening the session, as fed again: what it says comes back.
		if replay {
			var o opened
			if json.Unmarshal(f.Result, &o) == nil && o.SessionID != "" && o.Config != nil {
				d.learnLocked(&o)
				d.EmitLocked(agent.Started{Session: d.session, Model: d.model, Effort: d.effort})
				d.EmitLocked(agent.Hello{Version: d.version, Mode: d.mode, Models: d.models, Account: d.account(), Plan: d.plan})
			}
		}
		return
	}
	compacted := id != "" && id == d.compacting.id
	if compacted {
		d.compactedLocked(s.StopReason)
	}
	last := false
	if i := slices.Index(d.outstanding, id); i >= 0 {
		d.outstanding = slices.Delete(d.outstanding, i, i+1)
		d.closeAckedLocked(id)
		last = len(d.outstanding) == 0
	} else {
		last = len(d.outstanding) == 0 && (s.Usage != nil || s.StopReason != "end_turn")
	}
	if u := s.Usage; u != nil {
		d.EmitLocked(agent.TurnUsage{Tokens: agent.Tokens{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}, Context: d.context})
	}
	if !last {
		if compacted && d.state == agent.Compacting {
			d.move(agent.Running, "") // one sent while it compacted runs now
		}
		// One joined the turn (agy 1.5.10 says no more of it). It comes in where what is being
		// written ends (sealLocked), at once if nothing is.
		if !replay && len(d.joined) > d.due {
			d.due++
			if d.text.Len() == 0 && d.thought.Len() == 0 {
				d.sealLocked()
			}
		}
		return
	}
	d.sealLocked()
	if s.StopReason == "cancelled" {
		d.record(transcript.Entry{Kind: string(api.BlockKindSystem), Event: string(api.SystemEventInterrupted), Text: "Interrupted"})
	}
	if !replay {
		d.echoes = nil // a turn fed again ends while one sent now runs: its echo is still to come
	}
	d.settled()
}

// settled: the turn is over. What is still asked or running is void.
func (d *Driver) settled() {
	clear(d.toolImages)
	for _, a := range d.asks {
		d.EmitLocked(agent.AskCancel{RequestID: a.ask.RequestID})
	}
	d.asks = nil
	for id, t := range d.tools {
		d.EmitLocked(agent.ToolDone{ID: id, Name: t.name})
	}
	d.tools = map[string]tool{}
	for len(d.joined) > 0 {
		d.flushJoinedLocked("")
	}
	d.starting = false
	if d.state == agent.Idle {
		return
	}
	only := d.state == agent.Compacting
	d.state = agent.Idle
	d.EmitLocked(agent.StateChange{State: agent.Idle})
	d.EmitLocked(agent.TurnEnd{Reply: d.reply, CompactOnly: only})
	d.reply = ""
}

// compactedLocked: the /compact's answer came, how it stopped: a compaction recorded, or one
// that failed (interrupted).
func (d *Driver) compactedLocked(stop string) {
	c := d.compacting
	d.compacting.id = ""
	if stop != "end_turn" {
		d.EmitLocked(agent.Compacted{Failed: true})
		return
	}
	d.record(transcript.Entry{Kind: string(api.BlockKindSystem), Event: string(api.SystemEventCompact),
		Compact: &api.Compaction{Before: c.before, Ms: time.Since(c.since).Milliseconds()}})
	d.EmitLocked(agent.Compacted{Before: c.before})
	d.context = 0 // known again with the next answer
}

// serverRequest: agy asks. A permission is put to you, or allowed at once in auto; one fed again
// was answered already, unless it is still open (a tool_call_update says when it is no longer).
// Anything else agy may ask (files, terminals) Iridium said it does not do.
func (d *Driver) serverRequest(f *frame, replay bool) []byte {
	if f.Method != "session/request_permission" {
		d.Note("request/" + f.Method)
		if replay {
			return nil
		}
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": f.ID, "error": map[string]any{"code": -32601, "message": "Iridium does not do " + f.Method}})
		return b
	}
	var p struct {
		ToolCall update `json:"toolCall"`
		Options  []struct {
			ID   string `json:"optionId"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(f.Params, &p)
	pa := pendingAsk{id: f.ID}
	for _, o := range p.Options {
		switch {
		case strings.HasPrefix(o.Kind, "allow") && (pa.allow == "" || o.Kind == "allow_once"):
			pa.allow = o.ID
		case strings.HasPrefix(o.Kind, "reject") && (pa.deny == "" || o.Kind == "reject_once"):
			pa.deny = o.ID
		}
	}
	name, input := toolOf(&p.ToolCall)
	pa.ask = api.Ask{RequestID: idText(f.ID), Kind: "permission", Tool: name, Input: input, ToolUseID: p.ToolCall.ToolCallID, Description: p.ToolCall.Title}
	if d.mode == "auto" && !replay {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": f.ID, "result": map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": cmp.Or(pa.allow, "allow")}}})
		return b
	}
	if d.mode == "auto" {
		return nil // answered by the daemon that saw it
	}
	d.asks = append(d.asks, pa)
	d.EmitLocked(agent.AskOpen{Ask: pa.ask})
	if d.state == agent.Running {
		d.move(agent.Waiting, "")
	}
	return nil
}

// update is one session/update's.
type update struct {
	Kind    string          `json:"sessionUpdate"`
	Content json.RawMessage `json:"content"`
	// tool_call, tool_call_update; Title too session_info_update's
	ToolCallID string          `json:"toolCallId"`
	Name       string          `json:"name"`
	Title      string          `json:"title"`
	Status     string          `json:"status"`
	RawInput   json.RawMessage `json:"rawInput"`
	RawOutput  json.RawMessage `json:"rawOutput"`
	ToolKind   string          `json:"kind"` // read, edit, execute…
	Locations  []struct {
		Path string `json:"path"`
	} `json:"locations"`
	// usage_update
	Used int `json:"used"`
	Size int `json:"size"`
	// available_commands_update
	Commands []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"availableCommands"`
	// config_option_update, current_mode_update
	Config []configOption `json:"configOptions"`
	Mode   string         `json:"currentModeId"`
}

// piece is one content block: text, image, or a diff of a file.
type piece struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Data     string          `json:"data"`
	MimeType string          `json:"mimeType"`
	Content  json.RawMessage `json:"content"`
	Path     string          `json:"path"`
	OldText  *string         `json:"oldText"`
	NewText  string          `json:"newText"`
}

func (d *Driver) update(raw json.RawMessage, replay bool) {
	var p struct {
		Update update `json:"update"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	u := &p.Update
	live := !replay && !d.loading
	switch u.Kind {
	case "user_message_chunk":
		var c piece
		_ = json.Unmarshal(u.Content, &c)
		if live {
			// A prompt's echo: recorded as it went out already; a picture's is not recorded.
			if c.Type != "text" {
				return
			}
			if len(d.echoes) > 0 && d.echoes[0] == c.Text {
				d.echoes = d.echoes[1:]
				d.sealLocked() // a prompt joined: it comes in here
				d.flushJoinedLocked(c.Text)
				return
			}
		}
		d.sealLocked()
		input := ""
		if !d.loading {
			if len(d.waiting) > 0 && !replay {
				input = d.waiting[0]
			}
			d.take1(input)
			if d.state == agent.Idle {
				d.reply = ""
				d.move(agent.Running, input)
			}
		}
		if c.Type == "text" {
			d.record(transcript.Entry{Kind: string(api.BlockKindUser), Text: c.Text, ID: input})
		}
	case "agent_message_chunk":
		if d.thought.Len() > 0 {
			d.sealLocked()
		}
		var c piece
		_ = json.Unmarshal(u.Content, &c)
		if c.Type != "text" || c.Text == "" {
			return
		}
		d.started()
		d.text.WriteString(c.Text)
		if live {
			d.EmitLocked(agent.TextDelta{Text: c.Text})
		}
	case "agent_thought_chunk":
		if d.text.Len() > 0 {
			d.sealLocked()
		}
		var c piece
		_ = json.Unmarshal(u.Content, &c)
		if c.Type == "text" && c.Text != "" {
			d.started()
			d.thought.WriteString(c.Text)
			if live {
				d.EmitLocked(agent.ThinkingDelta{Text: c.Text})
			}
		}
	case "tool_call":
		d.sealLocked()
		d.started()
		d.toolBegun(u, live)
	case "tool_call_update":
		if _, ok := d.tools[u.ToolCallID]; !ok && u.Name != "" && u.Status != "" {
			d.sealLocked()
			d.started()
			d.toolBegun(u, live) // only its update was said (a history replayed)
		}
		switch u.Status {
		case "completed", "failed":
			t, ok := d.tools[u.ToolCallID]
			if !ok {
				return
			}
			delete(d.tools, u.ToolCallID)
			d.withdrawFor(u.ToolCallID)
			text := resultOf(u)
			pic := imagesOf(u)
			if live && pic == nil && (t.name == passthrough.ToolICU || t.name == passthrough.ToolSee) {
				pic = d.takeToolImagesLocked(t.name)
			}
			if live && pic == nil {
				text, pic = readResult(u, t, text, d.irSession)
			}
			if live && pic == nil {
				pic = offloadedImagesOf(text)
			}
			d.record(transcript.Entry{Kind: string(api.BlockKindResult), ID: u.ToolCallID, Text: text, Error: u.Status == "failed", Content: pic})
			if !d.loading {
				d.EmitLocked(agent.ToolDone{ID: u.ToolCallID, Name: t.name})
			}
		case "in_progress":
			d.withdrawFor(u.ToolCallID) // allowed: no longer asked
		}
	case "usage_update":
		prev := d.context
		d.context, d.window = u.Used, u.Size
		if live && d.compacting.id == "" && prev >= autoCompactMin && u.Used > 0 && u.Used*10 <= prev*6 {
			d.record(transcript.Entry{Kind: string(api.BlockKindSystem), Event: string(api.SystemEventCompact),
				Compact: &api.Compaction{Before: prev, After: u.Used}})
			d.EmitLocked(agent.Compacted{Before: prev, After: u.Used})
		}
	case "session_info_update":
		if u.Title != "" && u.Title != d.title {
			d.title = u.Title
			d.record(transcript.Entry{Kind: transcript.OwnTitle, Text: u.Title})
		}
	case "available_commands_update":
		d.commands = d.commands[:0:0]
		for _, c := range u.Commands {
			d.commands = append(d.commands, agent.Command{Name: c.Name, Description: c.Description})
		}
	case "config_option_update":
		model, effort := d.model, d.effort
		d.configLocked(u.Config)
		if d.model != model {
			d.context = 0 // model switch may change token counting; never treat as auto-compaction
		}
		if d.model != model || d.effort != effort {
			d.EmitLocked(agent.Started{Session: d.session, Model: d.model, Effort: d.effort})
		}
	case "current_mode_update":
		// agy's own: auto is its default, kept as Iridium's.
		if u.Mode != "" && u.Mode != agyMode(d.mode) {
			d.mode = u.Mode
		}
	default:
		d.Note("update/" + u.Kind)
	}
}

// started: agy writes, so a turn runs (one an earlier daemon began, its prompt's message not seen).
func (d *Driver) started() {
	if !d.loading && d.state == agent.Idle {
		d.reply = ""
		d.move(agent.Running, "")
	}
}

func (d *Driver) toolBegun(u *update, live bool) {
	name, input := toolOf(u)
	d.tools[u.ToolCallID] = tool{name: name, input: input}
	in, _ := json.Marshal(input)
	d.record(transcript.Entry{Kind: string(api.BlockKindTool), ID: u.ToolCallID, Name: name, Input: in})
	if live {
		d.EmitLocked(agent.ToolStart{ID: u.ToolCallID, Name: name, Input: input})
	}
}

// withdrawFor: an ask open for call id is answered (the call runs, or ran).
func (d *Driver) withdrawFor(id string) {
	d.asks = slices.DeleteFunc(d.asks, func(a pendingAsk) bool {
		if a.ask.ToolUseID != id {
			return false
		}
		d.EmitLocked(agent.AskCancel{RequestID: a.ask.RequestID})
		return true
	})
	if len(d.asks) == 0 && d.state == agent.Waiting {
		d.move(agent.Running, "")
	}
}

// sealLocked: the thought or the message being written is whole: recorded, and a message told.
func (d *Driver) sealLocked() {
	if d.thought.Len() > 0 {
		d.record(transcript.Entry{Kind: string(api.BlockKindThinking), Text: d.thought.String()})
		d.thought.Reset()
	}
	if d.text.Len() > 0 {
		text := d.text.String()
		d.text.Reset()
		d.record(transcript.Entry{Kind: string(api.BlockKindAssistant), Text: text})
		if !d.loading {
			d.reply = text
			d.EmitLocked(agent.MessageDone{Text: text})
		}
	}
	for ; d.due > 0 && len(d.joined) > 0; d.due-- {
		d.flushJoinedLocked("")
	}
	d.due = 0
}

func (d *Driver) record(e transcript.Entry) { d.EmitLocked(agent.Record{Entry: e}) }

// take1: the input is out of agy's queue: in the conversation, or turned down.
func (d *Driver) take1(id string) {
	if i := slices.Index(d.waiting, id); i >= 0 {
		d.waiting = slices.Delete(d.waiting, i, i+1)
	}
	if id != "" {
		d.EmitLocked(agent.Taken{InputID: id})
	}
	if d.state == agent.Idle {
		d.starting = len(d.waiting) > 0
	}
}

func (d *Driver) move(s agent.State, input string) {
	was := d.state
	if s == was {
		return
	}
	d.state = s
	if was == agent.Idle {
		d.starting = false
		d.EmitLocked(agent.TurnStart{Input: input})
	}
	d.EmitLocked(agent.StateChange{State: s})
}

func mcpEnvOf(env []string) []map[string]string {
	out := []map[string]string{}
	for _, k := range passthrough.EnvVars {
		if v := agent.GetEnv(env, k); v != "" {
			out = append(out, map[string]string{"name": k, "value": v})
		}
	}
	return out
}

// Subagent reads a child with the same tool names and arguments as ACP.
func Subagent(path string) *transcript.File {
	return transcript.OpenAgySubagent(path, func(name string, in json.RawMessage) (string, any) {
		return toolOf(&update{Name: name, RawInput: in})
	})
}
