// Package api holds the types of Iridium's HTTP API (docs/api.md): requests, replies, the carried
// states of the event stream and the message blocks. The web app's TypeScript types are generated
// from this package alone, so it imports nothing of Iridium's own.
package api

//go:generate go run github.com/gzuidhof/tygo@v0.2.21 generate --config ../../tygo.yaml

// Agent is the kind of agent: claude, codex, pi, dsh, agy (Antigravity CLI).
type Agent string

const (
	AgentClaude Agent = "claude"
	AgentCodex  Agent = "codex"
	AgentPi     Agent = "pi"
	AgentDsh    Agent = "dsh"
	AgentAgy    Agent = "agy"
)

// AgentInfo is what an agent Iridium hosts can do (GET /v1/internal/agents).
type AgentInfo struct {
	Agent Agent  `json:"agent"`
	Name  string `json:"name"`
	// Modes: its approval modes, in the order the mode key cycles them; DefaultMode is an empty
	// mode's. ModeSwitch: when a switch takes effect: now | next turn | restart.
	Modes       []string `json:"modes"`
	DefaultMode string   `json:"defaultMode"`
	ModeSwitch  string   `json:"modeSwitch"`
	// ContextBreakdown: its context comes in categories. Quota: it reports quota windows.
	ContextBreakdown bool `json:"contextBreakdown"`
	Quota            bool `json:"quota"`
	// Ultracode: its sessions can turn ultracode on (Claude).
	Ultracode bool `json:"ultracode"`
	// Presets: its sessions take an agent preset (dsh: the tools and prompt a session runs with),
	// at launch: a switch restarts the agent. Which, a session's: GET /v1/internal/sessions/{id}/presets.
	Presets bool `json:"presets,omitempty"`
	// Missing: its program is not on the daemon's PATH (not installed): a new session is refused.
	Missing bool `json:"missing,omitempty"`
}

// Presets are the agent presets a session may run with: those its agent registers where it runs
// (dsh's registry), by its order, and Default, a session's that names none.
type Presets struct {
	Presets []Preset `json:"presets"`
	Default string   `json:"default"`
}

// Preset is an agent preset: Name and Description, those it publishes (the shipped ones publish
// none: the page has their copy).
type Preset struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// Color is a colour tag a session or a folder is given from its menu (the user, 2026-11-06).
type Color string

const (
	ColorRed    Color = "red"
	ColorOrange Color = "orange"
	ColorYellow Color = "yellow"
	ColorGreen  Color = "green"
	ColorBlue   Color = "blue"
	ColorPurple Color = "purple"
)

// Colors is every colour tag, in the menu's order.
var Colors = []Color{ColorRed, ColorOrange, ColorYellow, ColorGreen, ColorBlue, ColorPurple}

// Status is a session's lamp (plan "风格"). idle shows none.
type Status string

const (
	StatusIdle       Status = "idle"
	StatusStarting   Status = "starting"
	StatusRunning    Status = "running"
	StatusCompacting Status = "compacting"
	StatusWaiting    Status = "waiting" // needs you: an ask is open
	StatusError      Status = "error"   // its last process ended badly
	StatusElsewhere  Status = "elsewhere"
)

// Session is one row of the session list.
type Session struct {
	ID    string `json:"id"`
	Agent Agent  `json:"agent"`
	Cwd   string `json:"cwd"`
	// Name: what it was renamed to, else empty. Title: the opening of its first message.
	Name   string `json:"name,omitempty"`
	Title  string `json:"title,omitempty"`
	Status Status `json:"status"`
	// CompactingSince: while it compacts, when that began (ms): every page counts from it.
	CompactingSince int64 `json:"compactingSince,omitempty"`
	// Hosted: Iridium runs (or ran) it through a holder. Live: an agent process runs now.
	Hosted    bool  `json:"hosted"`
	Live      bool  `json:"live"`
	Pinned    bool  `json:"pinned,omitempty"`
	Archived  bool  `json:"archived,omitempty"`
	Workspace int64 `json:"workspace,omitempty"` // 0: none
	// Color: the colour tag it was given in its menu, if any.
	Color Color `json:"color,omitempty"`
	// Order: the key it was dragged to in the list (ms, as UpdatedAt), sorted by in place of
	// UpdatedAt; 0 none.
	Order float64 `json:"order,omitempty"`
	// Launcher: the session that started this one (its ir new), if known.
	Launcher string `json:"launcher,omitempty"`
	// Opener: the app or login that opened it through Iridium (its terminal ID, "local" the
	// host); empty for one Iridium did not open. The page's list tells yours from another's by it.
	Opener string `json:"opener,omitempty"`
	// Own: a person opened it (docs/exec.md "远端工作区"): with a Launcher, it was taken out from
	// under it (its placement is by hand, SessionPatch.Detach); without, Iridium opened it through
	// a create (the page's "+", ir new in a shell, a Bot's, /clear). Never a subagent. A session
	// with a Launcher and not Own hangs under it on the page; a group at another machine is listed
	// while it holds an Own session not archived.
	Own bool `json:"own,omitempty"`
	// Subagent: an Agent tool's subtask (Claude) or a subagent's thread (Codex), listed as a
	// session of its own, read-only; Parent: the session that started it; Call: the id of the
	// tool call in Parent's record that started it (Claude's Agent tool), when known.
	Subagent bool   `json:"subagent,omitempty"`
	Parent   string `json:"parent,omitempty"`
	Call     string `json:"call,omitempty"`
	// Bare: a channel that is no session's (docs/channels.md): no agent of its own, no record;
	// what is said in it is its messages. Listed as a session is, in its folder.
	Bare bool `json:"bare,omitempty"`
	// DM: a channel of two people (docs/channels.md "私聊"). Grantable: one a guest may be
	// given (PUT …/guest takes these alone): a channel of its own, not two people's.
	DM        bool `json:"dm,omitempty"`
	Grantable bool `json:"grantable,omitempty"`
	// Agents: of a session whose channel has several agents (docs/channels.md), all of them in
	// the order they joined, itself first. In: the channels it is in beside its own. Spawned:
	// where it was started, if for a channel.
	Agents  []ChannelAgent `json:"agents,omitempty"`
	In      []string       `json:"in,omitempty"`
	Spawned *Spawned       `json:"spawned,omitempty"`
	// Done: a subagent that has finished (Claude: its transcript ends with its final answer, or it was stopped); the
	// sidebar shows a subagent only while it works.
	Done bool `json:"done,omitempty"`
	// Needs: elsewhere, and its agent waits on you there (Claude: an ask or a question open in its
	// terminal), what for in the agent's words; the lamp is amber.
	Needs string `json:"needs,omitempty"`
	// Workflow: the run a workflow's agent is of (Claude's subagents/workflows/<run>/), the
	// workflow's name and the agent's phase in it, as far as they are known.
	Workflow  *SessionWorkflow `json:"workflow,omitempty"`
	Last      *LastSaid        `json:"last,omitempty"`
	UpdatedAt int64            `json:"updatedAt"` // ms since the epoch
	// CreatedAt: when Iridium started it (ms), for one it hosts.
	CreatedAt int64 `json:"createdAt,omitempty"`
	// Machine: the executor it runs at (its terminal ID; docs/exec.md), empty for this machine.
	// Offline: that executor is not connected now.
	Machine string `json:"machine,omitempty"`
	Offline bool   `json:"offline,omitempty"`
	// Loose: a dsh session at another machine in none of DSH Desktop's workspaces there (its 未分组):
	// in no group, and not listed unless Own or hung under its launcher.
	Loose bool `json:"loose,omitempty"`
}

// LastSaid is the last thing said in a session, on one line, at most 200 characters.
type LastSaid struct {
	Role string `json:"role"` // user | assistant
	Text string `json:"text"`
	From string `json:"from,omitempty"` // the user message's source, as Iridium wrote it
	// FromTerminal: the ID of the app or login that sent it, where the transcript says (not Codex's
	// or pi's glance): the page tells it by this, a name being unique only in its scope.
	FromTerminal string `json:"fromTerminal,omitempty"`
	At           int64  `json:"at,omitempty"`
	// Nick: an agent's words in a channel listed with what was said in it (one of no agent of
	// its own, or with other agents in it), who said them (its nick).
	Nick string `json:"nick,omitempty"`
}

// SessionState is the carried state "session:<id>": the open session.
type SessionState struct {
	Session `tstype:",extends"`
	Asks    []Ask  `json:"asks"`
	Tasks   []Task `json:"tasks"`
	Model   string `json:"model,omitempty"`
	Mode    string `json:"mode,omitempty"` // the approval (permission) mode
	// End: how far the transcript has been read; GET messages?after=<your end> for new blocks.
	End int64 `json:"end"`
	// Proc: the agent process's number, up by one at each start; drafts of another are stale.
	Proc  int    `json:"proc"`
	Error string `json:"error,omitempty"` // why its last process ended badly
	// Pick: the model set for it ("": none, the agent's own; never "default", NameModel). Model is
	// the one in use, often a full id (Claude: as get_settings or the turn's init name it); before
	// the agent names it, what was set, else the one Models marks Default.
	Pick string `json:"pick,omitempty"`
	// Effort: the thinking effort set for it; EffortNow: the level the agent says it runs at (set
	// or not). Models, Modes, Efforts: what the agent offers.
	Effort    string   `json:"effort,omitempty"`
	EffortNow string   `json:"effortNow,omitempty"`
	Models    []Model  `json:"models,omitempty"`
	Modes     []string `json:"modes,omitempty"`
	Efforts   []string `json:"efforts,omitempty"`
	// Preset: the agent preset set for it ("": the agent's default; see AgentInfo.Presets).
	Preset string `json:"preset,omitempty"`
	// Queue: messages waiting for the turn to end, oldest first (docs/api.md "待发队列").
	Queue []Queued `json:"queue"`
	// Context: how full its context window was when last read; context:<id> has the parts.
	Context *ContextSummary `json:"context,omitempty"`
	// Tokens: what its turns read so far, as recorded (GET /v1/internal/usage counts the same rows);
	// absent before its first.
	Tokens *InputTokens `json:"tokens,omitempty"`
	// Tail: the newest blocks, when they are few and small; else the page fetches after its end.
	Tail *BlockTail `json:"tail,omitempty"`
	// Commands: the slash commands its agent offers, as its last handshake named them.
	Commands []Command `json:"commands,omitempty"`
	// Ultracode: Claude's ultracode; absent for an agent without it. Attached has its key.
	Ultracode *Ultracode `json:"ultracode,omitempty"`
	// Attached: what is attached to its page (Claude's UltraCode, a plugin's).
	Attached []Attached `json:"attached,omitempty"`
	// Next: its agent cleared itself (Claude's own /clear) and the conversation goes on in this
	// session; this one is archived, as it was before. The page open on it follows.
	Next string `json:"next,omitempty"`
}

// Ultracode is a Claude session's ultracode. On: asked for (what the switch shows); Active: asked
// for and in effect; Available: its model can take it (true till the process says).
type Ultracode struct {
	On        bool `json:"on"`
	Active    bool `json:"active"`
	Available bool `json:"available"`
}

// Command is a slash command an agent offers (the composer's palette), without its slash.
type Command struct {
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	ArgumentHint string `json:"argumentHint,omitempty"`
}

// Ask is a question, a plan to confirm or a tool to approve, open until answered or withdrawn.
type Ask struct {
	RequestID   string `json:"requestId"`
	Kind        string `json:"kind"` // question | plan | permission | manual (ManualAsk)
	Tool        string `json:"tool"`
	Input       any    `json:"input" tstype:"unknown"`
	ToolUseID   string `json:"toolUseId,omitempty"`
	Description string `json:"description,omitempty"`
	// Pattern: what "always allow for this session" allows (Claude: its own rule suggestion,
	// such as "git status *"); empty: every call of Tool.
	Pattern string `json:"pattern,omitempty"`
	// Card: the ask as the confirmation panel and plugins show it.
	Card *Card `json:"card,omitempty"`
}

// Task is a background task of the agent's. While one runs the session is not reaped.
type Task struct {
	ID          string `json:"id"`
	Type        string `json:"type,omitempty"` // Claude: local_bash, local_agent...
	Description string `json:"description,omitempty"`
	// Since: when it began (ms), where the agent says: the page counts from it, not from when it
	// first saw the task.
	Since int64 `json:"since,omitempty"`
	// Call: the id of the tool call that started it (Claude's), which a subagent's session names
	// as its Call: the page opens that session's record from it.
	Call string `json:"call,omitempty"`
	// Steps, Now: a subagent's tool calls so far and what it is at, as its last progress says.
	Steps int    `json:"steps,omitempty"`
	Now   string `json:"now,omitempty"`
	// Stop: POST …/tasks/{task}/stop stops it alone (Claude's stop_task).
	Stop bool `json:"stop,omitempty"`
}

// Context is the carried state "context:<id>": how full the context window is.
type Context struct {
	Used       int               `json:"used"`
	Max        int               `json:"max,omitempty"`
	Categories []ContextCategory `json:"categories,omitempty"`
	At         int64             `json:"at"`
}

type ContextCategory struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Tokens int    `json:"tokens"`
	Kind   string `json:"kind"` // used | buffer | free | deferred
}

// Quota is GET /v1/internal/quota: each agent's account as last read, its quota windows or its
// balance.
type Quota struct {
	Agents []AgentQuota `json:"agents"`
}

// AgentQuota is one agent and account's windows. Live: a process of that agent and account runs,
// so they are kept fresh; else they are the last read, and At says how old.
type AgentQuota struct {
	Agent   Agent  `json:"agent"`
	Account string `json:"account,omitempty"` // the login the agent reports (Claude: e-mail)
	// Machine: the executor whose login they are (its terminal ID; docs/exec.md), empty for this
	// machine's. A session at another machine runs under that machine's login, which may be another
	// account, and Codex reports none: its windows are that machine's, not shared with this one's.
	Machine string        `json:"machine,omitempty"`
	Plan    string        `json:"plan,omitempty"` // Claude: subscriptionType
	Windows []QuotaWindow `json:"windows"`
	Balance []Balance     `json:"balance,omitempty"` // dsh: the DeepSeek account's money, by currency
	At      int64         `json:"at"`                // when they were read
	Live    bool          `json:"live"`
}

// Balance is an account's money in one currency (DeepSeek's /user/balance): Total is Granted (given)
// and ToppedUp (paid) together.
type Balance struct {
	Currency string  `json:"currency"` // CNY | USD
	Total    float64 `json:"total"`
	Granted  float64 `json:"granted"`
	ToppedUp float64 `json:"toppedUp"`
}

type QuotaWindow struct {
	Group    string  `json:"group"`           // Claude: session (5 hours) | weekly (7 days)
	Model    string  `json:"model,omitempty"` // the one model it is for, if any
	Percent  float64 `json:"percent"`
	ResetsAt int64   `json:"resetsAt,omitempty"`
}

// Block is a piece of a conversation as the page shows it (Rhodium §7.7): the server reads each
// agent's transcript and gives blocks, so the page never reads an agent's own format.
//
// At is where it is: the byte offset of its transcript line, a dot, its place among that line's
// blocks. Text, Input and a result's Text are cut to 2000 characters, with Length the whole's;
// GET block?at= gives the whole.
type Block struct {
	At   string    `json:"at"`
	Time int64     `json:"time,omitempty"`
	Kind BlockKind `json:"kind"`
	Text string    `json:"text,omitempty"`
	// Length: the whole text's length in characters, where Text (or Input) is cut.
	Length int `json:"length,omitempty"`
	// user: From is the source Iridium wrote the message with, its prefix taken off; ID its uuid.
	// FromTerminal is the ID of the interactive terminal that sent it (its avatar, its kind).
	From         string `json:"from,omitempty"`
	FromTerminal string `json:"fromTerminal,omitempty"`
	// FromLogin: the login of that app it came from, if one (ir_web's logins are FromTerminal).
	FromLogin string `json:"fromLogin,omitempty"`
	// FromDevice: the device a browser of ir_web sent it from (the passkey it logged in with),
	// for the badge on its avatar; "" not known (that login's device now).
	FromDevice Device `json:"fromDevice,omitempty"`
	ID         string `json:"id,omitempty"` // tool, result: the call's id
	// tool: Name, Input as JSON, and Result when it is on the same page.
	Name   string  `json:"name,omitempty"`
	Input  string  `json:"input,omitempty"`
	Result *Result `json:"result,omitempty"`
	Error  bool    `json:"error,omitempty"` // result
	// result: the pictures it gave the model.
	Images []Image `json:"images,omitempty"`
	// system: what happened. Compact: a compaction's figures, as far as the agent records them.
	Event   SystemEvent `json:"event,omitempty"`
	Compact *Compaction `json:"compact,omitempty"`
	// Files the block names that exist: user and assistant text, a Write call's file.
	Files []FileRef `json:"files,omitempty"`
}

// Compaction is what a compaction did: Auto, the agent's own (the context ran full) rather than
// a /compact; the context before and after it in tokens, and how long it took; 0 is not recorded.
type Compaction struct {
	Auto   bool  `json:"auto,omitempty"`
	Before int   `json:"before,omitempty"`
	After  int   `json:"after,omitempty"`
	Ms     int64 `json:"ms,omitempty"`
}

type BlockKind string

const (
	BlockKindUser      BlockKind = "user"
	BlockKindAssistant BlockKind = "assistant"
	BlockKindThinking  BlockKind = "thinking"
	BlockKindTool      BlockKind = "tool"
	BlockKindResult    BlockKind = "result" // a result whose call is on another page
	BlockKindSystem    BlockKind = "system"
)

type SystemEvent string

const (
	SystemEventCompact      SystemEvent = "compact"
	SystemEventAPIError     SystemEvent = "api_error"
	SystemEventLocalCommand SystemEvent = "local_command"
	SystemEventInterrupted  SystemEvent = "interrupted" // you stopped the turn
	SystemEventUnreadable   SystemEvent = "unreadable"  // a line that is not a JSON object
	SystemEventIridium      SystemEvent = "iridium"     // Iridium's own line, such as a recovery prompt
	// SystemEventSkipped: a line of the agent's output left out, too long for an executor before
	// v0.2.90 (internal/remote relay.go unheld); Text its length in bytes.
	SystemEventSkipped SystemEvent = "skipped"
	// SystemEventTask: a background task told the session it ended (Claude's task-notification:
	// a workflow, a background agent); Text is its summary, with how many agents and how long.
	SystemEventTask SystemEvent = "task"
)

// SessionWorkflow is the workflow run a subagent works in.
type SessionWorkflow struct {
	Run   string `json:"run"`
	Name  string `json:"name,omitempty"`
	Phase string `json:"phase,omitempty"`
}

// SourceIridium is the source of what Iridium itself writes to an agent (recovery prompts,
// "继续"): the page shows those as a faint line of its own, not as your words.
const SourceIridium = "Iridium"

// Result is a tool call's result: its text, and the pictures it gave the model.
type Result struct {
	At     string  `json:"at"`
	Time   int64   `json:"time,omitempty"`
	Text   string  `json:"text"`
	Length int     `json:"length,omitempty"`
	Error  bool    `json:"error,omitempty"`
	Images []Image `json:"images,omitempty"`
}

// Image is a picture a tool's result gave the agent's model, as the agent's record keeps it: the
// one the model was given, never the file as it is now. GET image?at=<its result's at>&n=<its
// place in Images> gives it.
type Image struct {
	Mime string `json:"mime,omitempty"`
	// W, H: its size in pixels, where the record or the picture's header tells; the page keeps
	// its place before it has loaded.
	W int `json:"w,omitempty"`
	H int `json:"h,omitempty"`
	// Unsent: the record says the model was not given it (pi, for a model without pictures).
	Unsent bool `json:"unsent,omitempty"`
	// Where the server finds it, never sent: its bytes in the record (Data, base64; only where
	// the record is read again whole), a handle of the agent's own that its channel reads
	// (Handle: dsh's attachment), or on a later line of the record (Later: Codex's, the output of
	// the script that showed it).
	Data   string `json:"-"`
	Handle string `json:"-"`
	Later  bool   `json:"-"`
}

// MessagePage is up to 20 messages (things you or the agent said) with the blocks between them.
// Start: before=<start> for the page before; End: after=<end> for what came after. More: there
// is more before Start.
type MessagePage struct {
	Blocks []Block `json:"blocks"`
	Start  int64   `json:"start"`
	End    int64   `json:"end"`
	More   bool    `json:"more"`
}

// FullText is a block's whole text.
type FullText struct {
	Text string `json:"text"`
}

// NewSession starts a hosted session. Cwd must exist; none (and no session of the caller's at
// that computer to go from): the computer's scratch folder, ~/Iridium, made if not there (kumo,
// 2026-12-03). Text, if any, is its first message.
type NewSession struct {
	Agent  Agent  `json:"agent"`
	Cwd    string `json:"cwd"`
	Text   string `json:"text,omitempty"`
	Model  string `json:"model,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Effort string `json:"effort,omitempty"`
	Preset string `json:"preset,omitempty"`
	// Attach: a key it starts with pressed (AgentChoices.Attached: one button's id there, as
	// "claude.ultracode", "omd.ultra.workflow"); before its first message a press of the keys
	// shown changes it.
	Attach string `json:"attach,omitempty"`
	// Workspace: the workspace it goes in (0: as discovery classifies its folder; the caller's if
	// that holds it).
	Workspace int64 `json:"workspace,omitempty"`
	// Caller is the session that ran ir new (from IRIDIUM_SESSION, CLAUDE_CODE_SESSION_ID,
	// CODEX_THREAD_ID…): the new session's Launcher, which it hangs under on the page.
	Caller string `json:"caller,omitempty"`
	// Machine: the executor to run it at (a terminal ID or name; docs/exec.md); empty: here. Cwd
	// is then a path there.
	Machine string `json:"machine,omitempty"`
	// Members: the channel it begins as has more than itself and everyone (docs/channels.md):
	// more agents, started in the same folder; its people chosen.
	Members *ChannelSetup `json:"members,omitempty"`
	// Role: start it as this role (its id or name): the role's agent, model, preset and card,
	// where the fields above say nothing; its effort and mode are these fields' or the agent's
	// own. Nick, Persona, Avatar: its card (ProfilePatch), over the role's.
	Role    string `json:"role,omitempty"`
	Nick    string `json:"nick,omitempty"`
	Persona string `json:"persona,omitempty"`
	Avatar  string `json:"avatar,omitempty"`
	// RemoteRole: start it as this role of the Iridium of its own that the computer Machine runs
	// (its id there; GET internal/computers/{id}/roles): asked of that computer as it starts, its
	// agent, model, preset, name, persona and face taken as Role's are. Not with Role.
	RemoteRole string `json:"remoteRole,omitempty"`
	// Name: the name channel.create gives it (its data.name), for one an agent starts to be
	// called by in its channel when it gives no Nick. Not of the JSON: set by the Satori side.
	Name string `json:"-"`
	// ForChannel: started directly for a shared channel (not of the JSON; set by the server).
	ForChannel bool `json:"-"`
	// JoinTo: the channel it is started for and joins once it is there (not of the JSON; set by
	// the server): it is listed as in it from the first, not as a session of its own for the
	// moment between.
	JoinTo string `json:"-"`
	// Input: the id Text is given under (not of the JSON; set by the server, which notes whose
	// it is first); "": one is made.
	Input string `json:"-"`
}

// Send gives the session a message: a new turn when idle; while a turn runs it joins that turn
// (kumo, 2026-11-19: no choice of waiting for its end). Only a command waits.
type Send struct {
	Text string `json:"text"`
	// Attachments are file refs of the session (uploads, attached paths): their paths are written
	// into the message, and images go to the agent as images too.
	Attachments []string `json:"attachments,omitempty"`
	Caller      string   `json:"caller,omitempty"` // as NewSession's
	// ID is the input id the sender chose (a lowercase UUID): sent again, the same message, not
	// written twice. None: one is made.
	ID string `json:"id,omitempty"`
	// Quote: the number of the channel's message it answers (Satori's <quote id/>). It calls no
	// one: the agents its words name are given it.
	Quote int64 `json:"quote,omitempty"`
}

type SendReply struct {
	Input  string `json:"input"`            // the message's id (Claude: its uuid)
	Queued bool   `json:"queued,omitempty"` // it waits in the queue
	// Seq: the message's number in its channel.
	Seq int64 `json:"seq,omitempty"`
	// Said: said in a channel of several agents (docs/channels.md), given to those it wakes: no
	// input of the channel's own session to wait for. Unseen: for an agent that said it with ir,
	// what was said there since it last read the channel, as text.
	Said   bool   `json:"said,omitempty"`
	Unseen string `json:"unseen,omitempty"`
	// Session: /clear went on in this session, the old one left as it was (no input then).
	Session string `json:"session,omitempty"`
	// Command: the agent runs it as a command of its own (Codex's, pi's /compact): no words of
	// it come in the transcript.
	Command bool `json:"command,omitempty"`
	// Desktop: given to DSH Desktop's own agent of the session (it holds the session there; no
	// input here): the turn runs in Desktop, its words come in the mirrored transcript.
	Desktop bool `json:"desktop,omitempty"`
}

// ManualAsk is Claude asking a person to switch it to manual approval for a while (POST
// internal/sessions/<id>/manual; docs/api.md "临时切换至 manual"): why, in a line; Steps: approved,
// how many steps asked of a person manual mode lasts at most (1 to 3, 3 if none).
type ManualAsk struct {
	Reason string `json:"reason"`
	Steps  int    `json:"steps,omitempty"`
}

// ApprovalAsk is POST internal/sessions/{id}/approval: Claude, a step its auto mode denied, is
// put in manual mode for that step alone, Reason shown with it to the person asked.
type ApprovalAsk struct {
	Reason string `json:"reason"`
}

// ApprovalState answers it: State "manual" (the next step not allowed by a rule is asked of a
// person; answered, or the turn over, the mode is Prev again).
type ApprovalState struct {
	State string `json:"state"`
	Prev  string `json:"prev,omitempty"`
}

// ManualState is how a ManualAsk stands: pending (Until: when the wait ends, ms); approved (manual
// mode till the turn ends, or Steps steps are answered); refused; expired (no answer in time, or the turn ended
// first). The ask is an Ask of kind "manual", RequestID its id.
type ManualState struct {
	RequestID string `json:"requestId"`
	State     string `json:"state"`
	Steps     int    `json:"steps"`
	Until     int64  `json:"until,omitempty"`
}

// Answer answers an ask. permission: Allow (and Message if not); question: Answers, by question
// text, the label chosen; plan: Allow (approve), Message if not.
type Answer struct {
	RequestID string            `json:"requestId"`
	Kind      string            `json:"kind"`
	Allow     bool              `json:"allow,omitempty"`
	Message   string            `json:"message,omitempty"`
	Answers   map[string]string `json:"answers,omitempty"`
	// Always: allow, and from now on allow the ask's Pattern of its tool in this session.
	Always bool `json:"always,omitempty"`
}

// Error is every failed request's body: Message for a person; Code, what went wrong, for a
// program (decision 8: 401 only for a TOKEN that is not valid; any other refusal 403 with its
// code, such as too_many_pending, login_pending, no_permission; decision 28: 422 for what is not
// there, such as no_such_need). NameError: bad_name's, which rule the name broke.
type Error struct {
	Code      string `json:"code,omitempty"`
	Message   string `json:"message"`
	NameError string `json:"nameError,omitempty"`
}

// Text is what to tell a person of the refusal: its message, else its code.
func (e Error) Text() string {
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

// MaxWatch is how many states one event stream carries at most: the page's own, the open
// channel's agents' (their sessions and contexts; a channel's agents are not limited, this only
// bounds a stream). Those past it are not carried.
const MaxWatch = 512

// StateEvent is the event stream's "state" event: a carried state, whole. Value is null for one
// that does not exist (a session gone).
type StateEvent struct {
	Key   string `json:"key"`
	Value any    `json:"value" tstype:"unknown"`
	// Ignored: the stream does not carry Key, and says why once, as it opens: "unknown" (no such
	// state) or "forbidden" (not for this terminal). The rest of the stream goes on.
	Ignored string `json:"ignored,omitempty"`
}

// DraftEvent is the event stream's "draft" event: text the agent is writing, appended to draft N
// of process Proc. A new N starts a new draft; the one before is sealed. Not stored anywhere: the
// transcript has the finished text.
type DraftEvent struct {
	Session string `json:"session"`
	Proc    int    `json:"proc"`
	N       int    `json:"n"`
	Text    string `json:"text"`
	// Done: the draft is whole, no more text comes to it; its words come in the transcript.
	Done bool `json:"done,omitempty"`
	// Tool: a tool call being written, not words (user 2026-11-06: no blank while a long command
	// is written): Text is its input's JSON so far, cut anywhere. Sent with every piece, so a
	// stream opened mid-call knows it; sealed as the call is whole, the transcript then has it by its ID.
	Tool *DraftTool `json:"tool,omitempty"`
}

// DraftTool is the call a tool draft is: its ID, as the transcript's tool block has it, and the
// tool's name.
type DraftTool struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
