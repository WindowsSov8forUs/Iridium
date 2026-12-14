// Package ledger is what Iridium keeps of what it told an agent's session (docs/inputs.md "账"),
// so that each input gives only what is new: two layers, as the words are two. Never shown to the
// agent. The Iridium that runs a session keeps its session's ledger; the Iridium a channel is on
// keeps that channel's ledger of each agent in it. Kept in the store: agents outlive an Iridium's
// restart through their holders, and so does what they were told.
package ledger

// Session is a session's ledger: the system-prompt hash its process started with (BaseSystem),
// the <update> digest hash currently live in its uncompacted context (ToldUpdate), the persona
// hash in its system prompt (BasePersona), what it was last told of itself, and how often it was
// asked for a name and a colour.
type Session struct {
	Dir string `json:"cwd,omitempty"`
	// BaseSystem is the hash of the instruction sections in the session's process system prompt
	// (refreshed on non-KeepsPrompt restarts; pinned for KeepsPrompt drivers).
	// ToldUpdate is the hash of the <update> digest live in the uncompacted context (cleared on
	// compaction so the next turn re-injects <update>).
	// BasePersona is the persona hash in the process system prompt, so KeepsPrompt sessions whose
	// role changed later get <role> re-injected after compaction.
	BaseSystem  string `json:"baseSystem,omitempty"`
	ToldUpdate  string `json:"toldUpdate,omitempty"`
	BasePersona string `json:"basePersona,omitempty"`
	// Prompt is the legacy integer prompt revision kept only for pre-0.2.113 name compatibility.
	Prompt int `json:"prompt,omitempty"`
	// What it knows of itself: its name, model, mode; the hash of its persona as given.
	// (A role's name was kept as "role" before 0.2.113: a session is no role's now.)
	Name    string `json:"name,omitempty"`
	Model   string `json:"model,omitempty"`
	Mode    string `json:"mode,omitempty"`
	Persona string `json:"persona,omitempty"`
	// Color: the colour it was last told it has ("" none); nil in a ledger of before an agent had
	// one (what it knew is not known: no change told). Not in its system prompt: kept apart from
	// what a start gives it anew.
	Color *string `json:"color,omitempty"`
	// Calls: how many times it was called; NameAt: the call it was last asked for a name or a
	// colour at (0 never; its nick's before 0.2.113).
	Calls  int `json:"calls,omitempty"`
	NameAt int `json:"nickAt,omitempty"`
	// Notes: lines waiting for its next <iridium> (a plain @ that called no one).
	Notes []string `json:"notes,omitempty"`
	// Back: the work its quota cut short, to go on with once the quota is back (docs/inputs.md,
	// timing 5); nil none.
	Back *Back `json:"back,omitempty"`
	// Work: the work channel of its last turn a call began ("" none yet), to tell it when the
	// next one's is another (docs/inputs.md "五个时机"); Compacted: its context's compactions
	// not told yet.
	Work      string `json:"work,omitempty"`
	Compacted int    `json:"compacted,omitempty"`
	// Computers: by person (a login of this node), the hash of the line it was told of the
	// computers that person's turns may use (docs/inputs.md "电脑"): told again where it differs,
	// and after a compaction, which clears it.
	Computers map[string]string `json:"computers,omitempty"`
}

// Back is work a quota cut short: the call it was at (Channel, message Seq; 0 a turn it began
// itself; Input, the input that call gave, whose sender the turn that goes on is counted to), and
// when the quota comes back (ms).
type Back struct {
	Channel string `json:"channel"`
	Seq     int64  `json:"seq,omitempty"`
	Input   string `json:"input,omitempty"`
	At      int64  `json:"at"`
}

// Channel is a channel's ledger of one agent: the members table it was given (its hash), the
// channel's name, how often it was asked for a title. How far it has read is the member's own
// (channel_members.seen), kept apart.
type Channel struct {
	// Proc: the agent's process it was given to (api.SessionState.Proc): one started since has
	// none of it (docs/inputs.md "账": a restart clears the channels' ledgers).
	Proc int `json:"proc,omitempty"`
	// Members: the hash of the members table's rows of the channel's own; Extra: the authors
	// given in it besides (a person of everyone's row who spoke), by ID, their names.
	Members string            `json:"members,omitempty"`
	Extra   map[string]string `json:"extra,omitempty"`
	Name    string            `json:"name,omitempty"`
	// Guild: the <guild> given, as written (assemble.Guild's fields joined).
	Guild   string `json:"guild,omitempty"`
	Calls   int    `json:"calls,omitempty"`
	TitleAt int    `json:"titleAt,omitempty"`
}

// Ledger keeps the ledgers (internal/store's Store).
type Ledger interface {
	SessionLedger(session string) (Session, bool)
	PutSessionLedger(session string, l Session) error
	ChannelLedger(session, channel string) (Channel, bool)
	PutChannelLedger(session, channel string, l Channel) error
	// ResetChannels clears session's channel ledgers (its context was compacted, its process
	// restarted): the next call gives the members and the channel again.
	ResetChannels(session string) error
	// Backs are the sessions whose ledger has work to go on with once their quota is back.
	Backs() []string
}

// TodoEvery is how many calls apart a to-do (a name, a channel's title) is asked again, till done.
const TodoEvery = 10

// Due: a to-do last asked at call at (0 never) is due again at call now.
func Due(at, now int) bool { return at == 0 || now-at >= TodoEvery }
