// Package sessions is what the server asks of one agent session, wherever it is: this Iridium's
// own (session.Manager), or another's over a link. The server holds a Sessions and never asks
// which: the one place that decides is what is given it.
package sessions

import (
	"context"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Sessions is every operation on one session, by its ID (a card's names its session).
type Sessions interface {
	// Reading it.
	State(id string) (*api.SessionState, error)
	// End is how far its record goes now, read now; State's End is as last looked at, which
	// lags what its agent wrote since (a live one's is looked at now and then).
	End(id string) (int64, error)
	// Where is its row, cheaply (no record read): whether there is one, whose, where.
	Where(id string) (api.Session, bool)
	Messages(id string, before, after int64, view api.RecordView) (api.MessagePage, error)
	Raw(id string, before, after int64) (api.MessagePage, error)
	Full(id, at string) (string, error)
	Image(ctx context.Context, id, at string, n int) (name string, data []byte, err error)
	InTurn(id string) (in, known bool)
	AskKind(id, request string) string
	IsCommand(id, text string) bool
	RunsItself(id, text string) bool
	SessionPresets(ctx context.Context, id string) (api.Presets, error)
	// FileRead is a file its record names (ref, as the page has it): what it is, and at most
	// length bytes (MaxFolderRead) of it from offset, fewer at its end; a file of any size, read
	// in pieces (ReadFile).
	FileRead(ctx context.Context, id, ref string, offset, length int64) (api.FileRef, []byte, error)
	// UploadPart puts a file into its uploads where it runs, a piece a call, as its page's upload
	// does (files.Service CreateUpload, Put, Complete; UploadDir): data (at most MaxFolderRead)
	// at offset of a file named name of size bytes. upload "" begins one, its ID in what it
	// gives; the last piece, given sum (its sha256, hex), ends it, what it is there (its path
	// there) in its File. A file of a channel's given to an agent another Iridium runs
	// (docs/link.md "会话接口"), as large as an upload there may be (PutFile).
	UploadPart(ctx context.Context, id, upload, name string, size, offset int64, data []byte, sum string) (api.Upload, error)
	// Quota is the account its agent runs under where it runs: its windows or balance as last
	// read (refresh: read now first, at most 20 s); nil, none read.
	Quota(ctx context.Context, id string, refresh bool) (*api.AgentQuota, error)
	// Usage is the tokens used where its agent runs, as GET internal/usage has them, its days
	// and buckets as ask says: there, those of the sessions run for the one it runs for
	// (another Iridium: its own alone), else those at the computer it runs at.
	Usage(ctx context.Context, id string, ask UsageAsk) (api.Usage, error)

	// Speaking to it, its queue, its turn.
	// SendAs gives it text under input id want ("": one is made) for call: the channel's message
	// that woke it and where (session.Call; its From the words' source tag).
	SendAs(ctx context.Context, id, want, text string, call session.Call, steer bool, images ...agent.Image) (input string, queued bool, err error)
	SendIfRunning(ctx context.Context, id, want string, line assemble.Injection) (bool, error)
	EditQueued(id, input, text string) error
	DeleteQueued(id, input string) error
	Requeue(ctx context.Context, id string, inputs []string) error
	Continue(ctx context.Context, id string) error
	Steer(ctx context.Context, id, input string) error
	Interrupt(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	StopTask(ctx context.Context, id, task string) error
	Answer(ctx context.Context, id string, a api.Answer) error
	AnswerCard(ctx context.Context, a api.CardAnswer) error
	Press(ctx context.Context, id, from, button string, u session.PressUser) (app string, err error)

	// Its settings.
	SetModel(ctx context.Context, id, model string) error
	SetEffort(ctx context.Context, id, effort string) error
	SetPreset(ctx context.Context, id, preset string) error
	SetUltracode(ctx context.Context, id string, on bool) error

	// Its approval mode, its "always allow" rules, a command line in its folder and what it
	// writes (run: as Shell gave it).
	SetMode(ctx context.Context, id, mode string) error
	Rules(ctx context.Context, id string) ([]api.AllowRule, error)
	ClearRules(ctx context.Context, id string) error
	Injections(ctx context.Context, id string) ([]api.Injection, error)
	Shell(ctx context.Context, id, line, cwd string) (api.ShellStarted, error)
	ShellRead(ctx context.Context, id, run string, from int64) (api.ShellOutput, error)
	ShellStop(ctx context.Context, id, run string) error
	// The agent's own ask (POST internal/sessions/<id>/confirm), made where it runs: never
	// asked over a link.
	AskApproval(ctx context.Context, id, reason string) (api.ApprovalState, error)

	// Its agent: its name, its colour, its persona and its face, where it runs (its state says
	// the name, the colour and the face's version).
	PatchAgent(ctx context.Context, id string, p AgentPatch) error
	// Its agent's card where it runs (docs/channels.md "资料"): its persona, its own face.
	Card(ctx context.Context, id string) (AgentCard, error)
	// Face is the face its agent is drawn with where it runs: its own, else its model's; its
	// version as its state's Face. None: session.ErrNotFound.
	Face(ctx context.Context, id string) (img []byte, version string, err error)
	// Archive archives it (on) or brings it back: where it runs, as the manager does; one another
	// Iridium runs, marked here, that one told it is done with it (Peer.Close, once it is in no
	// channel) and asked to carry it on again (Open with it as Resume).
	Archive(ctx context.Context, id string, on bool) error

	// Watch is told every notice of every session from now on, in order per session.
	Watch(f func(session.Notice))
}

// AgentPatch is what is changed of a session's agent (PatchAgent): its name ("": none), its
// colour ("": none); nil, as it is.
type AgentPatch struct {
	Name  *string    `json:"name,omitempty"`
	Color *api.Color `json:"color,omitempty"`
	// Persona: its persona, as kept (trimmed, at most api.PersonaMax); Avatar: its face.
	Persona *string `json:"persona,omitempty"`
	Avatar  *Avatar `json:"avatar,omitempty"`
}

// Avatar is a face given to an agent (AgentPatch), as the one who gives it has made it: a glyph
// (an emoji or a colour), or an image made a face (gate.MakeAvatar) and its version; neither,
// none of its own. Model: the face of its model's sessions too.
type Avatar struct {
	Glyph   string `json:"glyph,omitempty"`
	Image   []byte `json:"image,omitempty"`
	Version string `json:"version,omitempty"`
	Model   bool   `json:"model,omitempty"`
}

// AgentCard is a session's agent's card where it runs (Card): its persona; its own face, a glyph
// (Glyph) or an image, its version (Face: a glyph's too; "" none of its own).
type AgentCard struct {
	Persona string `json:"persona,omitempty"`
	Glyph   string `json:"glyph,omitempty"`
	Face    string `json:"face,omitempty"`
}

// UsageAsk is what Usage and PeerUsage are asked for: the last Days days (1 to 366), By as GET
// internal/usage takes it ("": by day; hour, weekhour; channel, PeerUsage alone), by the asker's
// clock (Offset: its zone's seconds east of UTC now). Only (PeerUsage): the rows counted to these
// alone, the asker's own by their whole IDs; none: all of its own. Channel (PeerUsage): the turns
// for that channel of the asker's alone, by its ID there; with By channel, the rows' days are the
// asker's channels' IDs. Asked of one that gives GivesChannelUsage alone.
type UsageAsk struct {
	Days    int      `json:"days"`
	By      string   `json:"by,omitempty"`
	Offset  int      `json:"offset,omitempty"`
	Only    []string `json:"only,omitempty"`
	Channel string   `json:"channel,omitempty"`
	// Ir: the Iridium that asks (Peer.Ir), as the one that runs the session answers it: of a
	// session that one joined, the turns it called alone. Set there, never by the one asking.
	Ir string `json:"ir,omitempty"`
}
