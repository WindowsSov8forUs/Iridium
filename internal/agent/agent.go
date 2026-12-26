// Package agent is the agent-agnostic face of a driver (Rhodium §6.1, trimmed to the plan): the
// operations the session host calls and the events a driver reports. A driver speaks one agent's
// protocol over the holder's files and knows nothing of sessions, stores or pages.
package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// State is where the agent's turn is. A turn begins when it leaves idle and ends when it is back.
type State string

const (
	Idle       State = "idle"
	Running    State = "running"
	Waiting    State = "waiting" // on an ask
	Compacting State = "compacting"
)

// Message is one message for the agent. ID is what the agent's record names it by, where it
// keeps one (Claude: the user frame's uuid), so the host can tell its own inputs in transcripts.
// Human: from a person, not from another agent.
//
// Text is what the agent is given, made by the assembly layer (assemble.Message: who it is from
// and the words), never a string of a caller's own.
type Message struct {
	ID    string
	Text  assemble.Injection
	Human bool
	// WaitAck asks Send to wait until the agent runtime acknowledges receipt of a mid-turn steer
	// message before returning, so a calling MCP tool does not return before the agent ingests it.
	WaitAck bool
	// Images accompany the text, which also names the files for later use.
	Images []Image
}

// WaitAckTimeout bounds how long Send waits for a driver's mid-turn steer acknowledgement.
const WaitAckTimeout = 5 * time.Second

// WaitAck waits until any non-nil channel in chans closes, ctx is cancelled, or WaitAckTimeout elapses.
func WaitAck(ctx context.Context, chans ...<-chan struct{}) {
	var a, b <-chan struct{}
	for _, ch := range chans {
		if ch == nil {
			continue
		}
		if a == nil {
			a = ch
		} else if b == nil {
			b = ch
			break
		}
	}
	if a == nil {
		return
	}
	timer := time.NewTimer(WaitAckTimeout)
	defer timer.Stop()
	select {
	case <-a:
	case <-b:
	case <-ctx.Done():
	case <-timer.C:
	}
}

// Image is an image the agent sees: its bytes within the agent's limits, and their media type
// (image/png, image/jpeg, image/gif, image/webp).
type Image struct {
	MediaType string
	Data      []byte
}

// SpawnOptions say how to launch the agent for a session.
type SpawnOptions struct {
	Session string // the session's id
	Resume  bool   // the agent has the session on record: resume it, else start it under this id
	// AgentSession is the agent's own id for the session where the agent makes it (Codex's
	// thread, which Started reports); empty: none yet.
	AgentSession string
	Cwd          string
	Env          []string // the environment to start from; the driver drops what a parent session hands down
	Program      string   // absolute, or a bare name looked up on Env's PATH
	// SystemPromptFile is appended to the agent's system prompt, re-read at every resume.
	// WriteSystemPrompt writes it.
	SystemPromptFile string
	Model            string
	Mode             string // the approval mode; empty: the agent's default
	Effort           string // the thinking effort; empty: the agent's default
	Ultracode        *bool  // Claude's ultracode; nil: never set, the user's own settings hold
	Preset           string // the agent preset (dsh's tools and prompt); empty: the agent's default
	// Attach: a key the session was started with pressed (api.NewSession.Attach: a button's id of
	// its channel's StartKeys), given on its first launch alone; empty: none.
	Attach string
	// Catalog: the models the agent offers where it runs, as it registers them (dsh: its
	// providers'); nil, or an error: the driver's own idea.
	Catalog func() (Catalog, error)
	// Host: where the agent runs, its host composes its launch from its own settings (an
	// executor's agent.prepare: dsh's DSH Desktop, docs/exec.md "dsh 插件"); nil: the driver does.
	Host *Host
	// Persona: the session has a persona of Iridium's (its profile's, in the system prompt): a
	// host's own personas give way to it.
	Persona bool
	// History: Iridium keeps the session's record itself (agents.Info.OwnRecord) and has none of
	// it yet, as for one taken up from the agent's own store: the agent is to give its history
	// again, as Record events (agy: session/load rather than session/resume).
	History bool
	// Probe: started only to say what it offers (its hello: models), with no turn, and stopped
	// (session.ProbeModels): no system prompt (SystemPromptFile ""), and what of the user's own
	// would run as it starts is kept from running where the agent lets it (Claude's hooks).
	Probe bool
}

// Host is an agent's host composing its launch or serving it in-process.
type Host struct {
	// Inproc: the session runs inside the host's own process (e.g. @dsh-desktop over streams):
	// no --profile sdk, no --patch files, no child process.
	Inproc bool
	// Presets are the agent presets it registers, and its default.
	Presets func() ([]Preset, string, error)
	// Prepare is what a launch of preset (system: Iridium's system prompt) takes: files where the
	// agent runs, in order (dsh: --patch files); in, the preset (with system) is in them.
	Prepare func(preset, system string) (files []string, in bool, err error)
	// Argv, Package, Scope, Version: its own agent, run in place of the one found here (an
	// executor on this computer; nil Argv: the usual one).
	Argv           []string
	Package, Scope string
	Version        string
}

// Catalog is the models an agent registers where it runs (dsh: each provider's, Value
// "<provider>/<model>"), and the one a session that names none runs (Default, a Value).
type Catalog struct {
	Models  []Model
	Default string
}

// Preset is an agent preset dsh registers (a @deepseek-ai/dsh-agent-preset row): its id, the
// name and description it publishes (the shipped ones publish none: dsh's app has their copy),
// and its child plugin rows, a YAML entry list at indent 0.
type Preset struct {
	ID          string
	Name        string
	Description string
	Plugins     string
}

// Writer writes one line to the agent's stdin (through the holder's pipe).
type Writer func(line []byte) error

// Driver is one session's connection to its agent processes, one at a time. Feed is called from
// one goroutine; the rest may be called from any. What only some agents can do is declared in
// their Caps (agents.Info.Caps); a driver embeds Base, which says ErrUnsupported for the rest.
type Driver interface {
	Spawn(o SpawnOptions) (hold.Spec, error)
	// Attach connects the driver to agent process proc (up by one each start) and does the
	// handshake. replay: the process was started by an earlier daemon, whose output is fed again
	// with Feed(…, true) first.
	Attach(w Writer, proc int)
	// Feed is one whole line of the attached process's output. replay: an earlier daemon saw it;
	// it only brings state back and is never answered.
	Feed(line []byte, replay bool)
	// ReplayInput is one whole line an earlier daemon wrote to the attached process's stdin
	// (Caps.ReplayInput), delivered before output at or after its recorded out.log offset.
	ReplayInput(line []byte)
	// Detach: the process ended. Requests waiting on it fail.
	Detach()
	Send(ctx context.Context, m Message) error
	Interrupt(ctx context.Context) error
	Answer(ctx context.Context, a api.Answer) error
	SetModel(ctx context.Context, model string) error
	SetMode(ctx context.Context, mode string) error
	Context(ctx context.Context) (*api.Context, error)
	Quota(ctx context.Context) (*Usage, error)
	State() State
	// RunsItself says whether text is one the driver runs itself rather than writes as words
	// (Codex's and pi's /compact): the agent's record keeps no line of it.
	RunsItself(text string) bool
	// SetEffort sets the thinking effort of the running process (Caps.Effort).
	SetEffort(ctx context.Context, level string) error
	// SetUltracode turns Claude's ultracode on or off on the running process, the effort level
	// as it was (Caps.Ultracode).
	SetUltracode(ctx context.Context, on bool) error
	// Applied reads what the running process applies (Caps.Applied). It writes a request: never
	// call it on replay.
	Applied(ctx context.Context) (Applied, error)
	// StopTask stops one background task alone (Caps.StopTask).
	StopTask(ctx context.Context, id string) error
	// Balance is the account's money (Caps.Balance).
	Balance(ctx context.Context) ([]api.Balance, error)
}

// Event is what a driver reports, through the emit func it was made with. Emit is never called
// with the driver's lock held, but must not block for long.
type Event interface{ event() }

// AutoDenied begins the tool result Claude writes for a call its auto mode classifier denied: the
// CLI answers the model itself, nothing is asked (session/release.go).
const AutoDenied = "Permission for this action was denied by the Claude Code auto mode classifier"

type (
	// TurnStart: the agent left idle. Input: the message that began the turn, if the driver can tell.
	TurnStart struct{ Input string }
	// TurnEnd: back to idle. Reply: its last assistant message. Background: tasks still run, and
	// one ending wakes the agent for another turn. CompactOnly: the turn only compacted. Queued:
	// the inputs sent to the agent that it has yet to take (Claude's queue): the next turn's.
	TurnEnd struct {
		Reply       string
		Background  bool
		CompactOnly bool
		Queued      []string
	}
	// TurnFailed: the turn going on ends in an error (an API's: no balance, a key refused, a
	// limit), Why its words; told before its TurnEnd. Claude's is in its record (api_error).
	TurnFailed  struct{ Why string }
	StateChange struct{ State State }
	// TextDelta is text the agent is writing; MessageDone seals the draft with the whole message.
	TextDelta   struct{ Text string }
	MessageDone struct{ Text string }
	// ThinkingDelta is a piece of what the agent is thinking, as it comes (shown while it thinks;
	// the whole thought comes in its record); Text "": it thinks, and says nothing of it.
	ThinkingDelta struct{ Text string }
	// TextDropped: the text being written came to nothing: its message was cut off and begun
	// again (Claude's, a new message_start), none of the draft in it.
	TextDropped struct{}
	// ToolDraft: the agent began to write tool call ID (Name); ToolDraftDelta is its input's JSON
	// as it comes, in pieces. ToolStart follows with the whole call.
	ToolDraft      struct{ ID, Name string }
	ToolDraftDelta struct{ JSON string }
	ToolStart      struct {
		ID, Name string
		Input    any
		ParentID string // the enclosing tool call, if this is a subcall
	}
	// ToolDone: call ID has its result. Denied: Claude's auto mode classifier turned it down (the
	// result is AutoDenied's), its reason as the classifier gave it, or "denied" for none.
	ToolDone    struct{ ID, Name, Denied string }
	AskOpen     struct{ Ask api.Ask }
	AskCancel   struct{ RequestID string }
	PendingAsks struct {
		Asks  []api.Ask
		Known bool // false: the agent cannot say, so any ask not answered yet is stale
	}
	Tasks struct{ Tasks []api.Task }
	// Taken: the agent took the input into its conversation (or turned it down for good). Runs:
	// it runs on its own within the turn, after the last one's result (Claude's message queued
	// mid-turn): the use from here on is its.
	Taken struct {
		InputID string
		Runs    bool
	}
	// Started: the agent named its session and model (Claude: system/init, each turn), and the
	// effort level it runs at, if it says (Codex, pi; "" for Claude, read with Applied).
	Started struct{ Session, Model, Effort string }
	// Cleared: the agent went on in a conversation of a new id, Session, in the same process
	// (Claude's own /clear, /reset, /new): what it says from then on is not the session's.
	Cleared struct{ Session string }
	// Hello: the handshake's answer.
	Hello struct {
		Version  string
		Mode     string
		Models   []Model
		Commands []Command
		// Account, Plan: the login the agent runs under (Claude: e-mail, subscriptionType).
		Account, Plan string
	}
	// TurnUsage is what a turn used that was not told before, and, where known, the session totals
	// before and after it. Part: the turn goes on, and more comes (each answer's, or what a read
	// of the totals adds); told where the agent's output says it, so output fed again tells the
	// same parts.
	// Models optionally breaks down multi-model turns or subagent calls by their actual model.
	// CostUSD: the turn's own cost, where the agent prices each answer but keeps no totals by
	// model (pi); nil if not known.
	TurnUsage struct {
		Tokens  Tokens
		Models  map[string]ModelUsage
		Context int // tokens the last request carried
		Before  *Usage
		Total   *Usage
		CostUSD *float64
		Part    bool
	}
	// ProviderQuotas reports the providers whose quota the agent just read.
	ProviderQuotas struct {
		Providers []ProviderQuota `json:"providers"`
	}
	// QuotaHit: the agent was refused for its quota until ResetsAt (ms), or told it may go on.
	QuotaHit struct {
		Exhausted bool
		ResetsAt  int64
	}
	Compacted struct {
		Before, After int
		Failed        bool
	}
	ProtocolError struct{ Reason, Detail string }
	// Record: a piece of the conversation now whole (a message, a thought, a call, its result),
	// for the record Iridium keeps itself of an agent that keeps none it can read
	// (agents.Info.OwnRecord: agy). Off and Time are the session layer's to set. Before the
	// MessageDone of the same message, which tells the page the record has it.
	Record struct {
		Entry transcript.Entry
		// Sent: what Iridium itself wrote to the agent (a prompt as it went out), not from its
		// output: recorded even where the output read so far was recorded already.
		Sent bool
	}
	// GiveUp: the process can do nothing for the session (Codex could not open its thread): the host
	// stops it, and Why is the session's error.
	GiveUp struct{ Why string }
)

func (TurnStart) event()      {}
func (TurnEnd) event()        {}
func (TurnFailed) event()     {}
func (StateChange) event()    {}
func (TextDelta) event()      {}
func (ThinkingDelta) event()  {}
func (MessageDone) event()    {}
func (TextDropped) event()    {}
func (ToolDraft) event()      {}
func (ToolDraftDelta) event() {}
func (ToolStart) event()      {}
func (ToolDone) event()       {}
func (AskOpen) event()        {}
func (AskCancel) event()      {}
func (PendingAsks) event()    {}
func (Tasks) event()          {}
func (Taken) event()          {}
func (Started) event()        {}
func (Cleared) event()        {}
func (Hello) event()          {}
func (TurnUsage) event()      {}
func (ProviderQuotas) event() {}
func (QuotaHit) event()       {}
func (Compacted) event()      {}
func (ProtocolError) event()  {}
func (Record) event()         {}
func (GiveUp) event()         {}

// Model is a model the agent offers. Resolved: the full id Value runs (Claude's resolvedModel);
// Efforts: the effort levels it takes; NoEffort: it takes none. Neither: the agent does not say.
type Model struct {
	Value       string   `json:"value"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Resolved    string   `json:"resolved,omitempty"`
	Efforts     []string `json:"efforts,omitempty"`
	NoEffort    bool     `json:"noEffort,omitempty"`
	// EffortNames: the agent's names of its efforts, by id (dsh's providers name theirs).
	EffortNames map[string]string `json:"effortNames,omitempty"`
	// Group: what the model is listed under (dsh: its provider's name).
	Group string `json:"group,omitempty"`
	// Default: the one the agent runs when none is set (Codex's isDefault, dsh's default).
	Default bool `json:"default,omitempty"`
	// Context: its context window in tokens, where the agent's catalog says it (dsh); 0 not known.
	Context int `json:"context,omitempty"`
}

type Command struct {
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	ArgumentHint string `json:"argumentHint,omitempty"`
}

type Tokens struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cacheRead"`
	CacheWrite int `json:"cacheWrite"`
}

func (t Tokens) Sub(o Tokens) Tokens {
	return Tokens{t.Input - o.Input, t.Output - o.Output, t.CacheRead - o.CacheRead, t.CacheWrite - o.CacheWrite}
}

// ModelUsage is one model's share of a session's use.
type ModelUsage struct {
	Tokens
	CostUSD float64 `json:"costUsd"`
}

// ProviderQuota is one provider's read. Partial has the same meaning as in Usage.
type ProviderQuota struct {
	Provider string            `json:"provider"`
	PlanType string            `json:"planType,omitempty"`
	Partial  bool              `json:"partial,omitempty"`
	Windows  []api.QuotaWindow `json:"windows,omitempty"`
	Balance  []api.Balance     `json:"balance,omitempty"`
	Credits  *api.QuotaCredits `json:"credits,omitempty"`
}

// Usage is a session's use so far, by model, as the agent counts it (Claude: across resumes),
// and its quota windows where the agent reads them.
type Usage struct {
	QuotaProvider string                `json:"-"` // Provider owning Windows for multi-provider drivers.
	CostUSD       float64               `json:"costUsd"`
	Models        map[string]ModelUsage `json:"models"`
	Windows       []api.QuotaWindow     `json:"windows,omitempty"`
	Credits       *api.QuotaCredits     `json:"credits,omitempty"`
	// Partial: Windows may be fewer than the account has (Claude: get_usage answered from its
	// last reply's rate-limit headers or a snapshot, without its list of limits); one missing is
	// kept as last read (MergeQuota). Else one missing is not there. A window of a partial read
	// that was not so just now says since when in its At: a time, or AgeUnknown.
	Partial bool `json:"partial,omitempty"`
	// Plan: the plan as the read says it (Claude: subscription_type); "" not said.
	Plan string `json:"plan,omitempty"`
}

// Since is what was used between before and u, by model; before may be nil (nothing yet).
func (u *Usage) Since(before *Usage) map[string]ModelUsage {
	out := map[string]ModelUsage{}
	for m, now := range u.Models {
		var was ModelUsage
		if before != nil {
			was = before.Models[m]
		}
		d := ModelUsage{Tokens: now.Tokens.Sub(was.Tokens), CostUSD: now.CostUSD - was.CostUSD}
		if d != (ModelUsage{}) {
			out[m] = d
		}
	}
	return out
}

// What a parent Claude or Codex session or a Herdr pane hands down (Rhodium src/agents.ts). Left
// in, the agent would think it runs inside that session, and hooks would report it as that pane.
// Every CLAUDE_CODE_ variable goes but the crash-resume switch, which the driver sets itself;
// CLAUDE_JOB_DIR too, the parent's job directory (Claude 2.1.318 hands it down; Rhodium's list
// predates it). IRIDIUM_SESSION and RHODIUM_SLOT go too: Iridium sets its own.
var parentSession = regexp.MustCompile(`^(CLAUDECODE|CLAUDE_CODE_.*|CLAUDE_PID|CLAUDE_EFFORT|CLAUDE_JOB_DIR|CODEX_(THREAD_ID|SESSION_ID|CI|VERSION|APPLY_PATCH_PRESERVE_LINE_ENDINGS)|AI_AGENT|HERDR_.*|IRIDIUM_SESSION|OPENCODE_IRIDIUM_SESSION|DSH_IRIDIUM_(URL|TOKEN|SESSION)|RHODIUM_SLOT)$`)

// CleanEnv is env without what a parent session hands down.
func CleanEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if k == "CLAUDE_CODE_RESUME_INTERRUPTED_TURN" || !parentSession.MatchString(k) {
			out = append(out, kv)
		}
	}
	return out
}

// claudeKeys: Claude's keys, subscription and settings (ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN,
// ANTHROPIC_BASE_URL, CLAUDE_CODE_OAUTH_TOKEN, CLAUDE_CONFIG_DIR...), which no agent but Claude
// may see (Rhodium src/agents.ts): pi's bundled Anthropic SDK would read them.
var claudeKeys = regexp.MustCompile(`^(ANTHROPIC_|CLAUDE)`)

// ForeignEnv is CleanEnv for an agent other than Claude: Claude's keys go too.
func ForeignEnv(env []string) []string {
	out := CleanEnv(env)[:0:0]
	for _, kv := range CleanEnv(env) {
		if k, _, _ := strings.Cut(kv, "="); !claudeKeys.MatchString(k) {
			out = append(out, kv)
		}
	}
	return out
}

// SetEnv sets k=v in env, replacing any k there.
func SetEnv(env []string, k, v string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if _, ok := cutKey(kv, k); !ok {
			out = append(out, kv)
		}
	}
	return append(out, k+"="+v)
}

// UnsetEnv is env without k.
func UnsetEnv(env []string, k string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if _, ok := cutKey(kv, k); !ok {
			out = append(out, kv)
		}
	}
	return out
}

// GetEnv is k's value in env.
func GetEnv(env []string, k string) string {
	v := ""
	for _, kv := range env {
		if s, ok := cutKey(kv, k); ok {
			v = s
		}
	}
	return v
}

// ErrNoProgram: the agent's program is not there, as for a few seconds while it updates itself.
var ErrNoProgram = fault.New(fault.NotInstalled, "agent program not found")

// HashBytes returns a short 12-hex-digit fingerprint of parts (used for driver tool contracts).
func HashBytes(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:6])
}
