package agent

import (
	"context"
	"errors"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Caps is what an agent's driver can do beyond what every driver does, declared once in its
// registry row (agents.Info.Caps). The host reads these, never the driver's type: a driver
// answers ErrUnsupported (Base's) for what its caps leave out.
type Caps struct {
	// Modes are its approval modes, as SetMode and SpawnOptions.Mode take them; DefaultMode is
	// the one an empty mode means: for every agent the one that approves by itself (Claude auto,
	// Codex auto, pi auto without the approval extension).
	Modes       []string
	DefaultMode string
	// ModeSwitch: when a mode set on a running agent takes effect: "now", "next turn", or
	// "restart" (SetMode fails; the agent takes it at its next start).
	ModeSwitch string
	// Efforts are the thinking efforts SetEffort and SpawnOptions.Effort take (a model may take
	// fewer; the driver says so).
	Efforts []string
	// ModelEfforts: its efforts are each model's (dsh: as its catalog says; pi: as each model
	// takes them); Efforts, if any, all it has.
	ModelEfforts bool
	// Effort: SetEffort works on a running process (or says ErrRestart: it takes the level at
	// its next start).
	Effort bool
	// Ultracode: its sessions can turn ultracode on (Claude): SetUltracode works on a running
	// process.
	Ultracode bool
	// Applied: Applied reads what the running process applies (Claude's get_settings).
	Applied bool
	// StopTask: StopTask stops one background task alone (api.Task.Stop).
	StopTask bool
	// Balance: its account has money rather than quota windows, read with Balance (dsh: the
	// DeepSeek account's balance).
	Balance bool
	// Quota: Quota gives quota windows (an account's limits).
	Quota bool
	// ContextBreakdown: Context gives categories, not only a total.
	ContextBreakdown bool
	// ReplayInput: when taking up an earlier daemon's process, the host replays recorded stdin
	// lines from in.log (Driver.ReplayInput) interleaved at their out.log offsets.
	ReplayInput bool
}

// ErrUnsupported: the driver cannot do this (its Caps leave it out).
var ErrUnsupported = errors.New("the agent cannot do this")

// Base is what a driver embeds for the methods of Driver its Caps leave out: each says
// ErrUnsupported, RunsItself false. A driver overrides what it does.
type Base struct{}

func (Base) ReplayInput([]byte)                             {}
func (Base) RunsItself(string) bool                         { return false }
func (Base) SetEffort(context.Context, string) error        { return ErrUnsupported }
func (Base) SetUltracode(context.Context, bool) error       { return ErrUnsupported }
func (Base) Applied(context.Context) (Applied, error)       { return Applied{}, ErrUnsupported }
func (Base) StopTask(context.Context, string) error         { return ErrUnsupported }
func (Base) Balance(context.Context) ([]api.Balance, error) { return nil, ErrUnsupported }

// Applied is what a running process says it applies now (Claude's get_settings): the model it
// runs (a full id), its effort level, and ultracode: asked for (Ultracode), asked for and in effect
// (UltracodeOn), whether the model can take it. Default: the model its settings name, which a
// session given no model runs (Claude's own "default" entry names the account's, not this one).
// Known: it said; an older CLI says nothing.
type Applied struct {
	Model, Effort, Default                     string
	Ultracode, UltracodeOn, UltracodeAvailable bool
	Known                                      bool
}

// ErrNoUltracode: the process's model cannot take ultracode now.
var ErrNoUltracode = errors.New("the model cannot use ultracode")

// ErrNoDefaultModel means the driver has no model to select for the default alias.
var ErrNoDefaultModel = errors.New("no default model")

// ErrRestart: the running process cannot take the change (dsh's model and effort are its
// process's); the host keeps the setting and restarts the agent with it, now if idle, else when
// the turn ends.
var ErrRestart = errors.New("the change takes effect only with a restart")
