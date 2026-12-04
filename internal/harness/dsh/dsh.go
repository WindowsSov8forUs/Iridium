// Package dsh is dsh's own channel (internal/harness): what Iridium does for dsh alone. DSH
// Desktop holding a session at an executor's machine (held.go: its live state, a message given to
// its agent, a setting set there), the models dsh offers where it runs (catalog.go), its agent
// presets (presets.go), what a launch there gets from Desktop (launch.go), and the pictures its
// sessions' records name by attachment (image.go). The core asks it
// through harness's capabilities and never names dsh; it speaks to the dsh plugin at an executor
// (dsh-remote-iridium, github.com/otae-1204/dsh-remote-iridium) in held.* and dsh.* (docs/exec.md "远端 DSH").
package dsh

import (
	"context"
	"encoding/json"
	"os"
	"sync"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/harness"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// Options are what the channel needs besides its Host.
type Options struct {
	Remote   *remote.Hub // nil: no executors served
	StateDir string      // where verified Desktop install paths are persisted
	Headless *Headless   // optional override; if nil and StateDir != "", created automatically
	Logf     func(string, ...any)

	// EnsureHeadless, when set, overrides Headless.Ensure for tests.
	EnsureHeadless func(ctx context.Context) (string, bool)

	// Discovery hooks for this computer's "sync new sessions" and on-demand session adopt.
	GetSync func() bool
	SetSync func(on bool)
	Adopt   func(ctx context.Context, s DesktopSession) error

	// Optional event hooks (called off the WS reader goroutine).
	OnWorkspaces func(params json.RawMessage)
	OnSessions   func(params json.RawMessage)
	OnConfig     func(cfg DesktopConfigEvent)
}

// Channel is dsh's channel.
type Channel struct {
	o    Options
	ctx  context.Context
	stop context.CancelFunc

	hostMu sync.Mutex
	host   harness.Host

	headless *Headless
	localMu  sync.Mutex
	localUp  map[string]bool // local CapInproc machine ID -> headless flag

	presetMu sync.Mutex
	presets  *presetList   // nil: none kept
	catalog  *catalogEntry // nil: never asked

	keyMu sync.Mutex
	keys  map[string][]api.Attached // what desktop.config last told (keys.go), by executor id

	imageMu    sync.Mutex
	images     map[string][]byte // pictures read (image.go), by sha256
	imageOrder []string          // their sums, oldest first
	imageBytes int
}

var (
	_ harness.Stater          = (*Channel)(nil)
	_ harness.Launcher        = (*Channel)(nil)
	_ harness.LocalHost       = (*Channel)(nil)
	_ harness.Provider        = (*Channel)(nil)
	_ harness.Models          = (*Channel)(nil)
	_ harness.Presets         = (*Channel)(nil)
	_ harness.Syncer          = (*Channel)(nil)
	_ harness.ComputerStater  = (*Channel)(nil)
	_ harness.SessionSearcher = (*Channel)(nil)
	_ harness.StartKeyer      = (*Channel)(nil)
)

// New is dsh's channel; it registers event handlers on o.Remote for DSH Desktop updates.
func New(o Options) *Channel {
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	ctx, stop := context.WithCancel(context.Background())
	c := &Channel{o: o, ctx: ctx, stop: stop, localUp: map[string]bool{}}
	if o.Headless != nil {
		c.headless = o.Headless
	} else if o.StateDir != "" && o.Remote != nil {
		c.headless = NewHeadless(HeadlessOptions{
			Find: func() (string, bool) {
				inst, ok := DiscoverDesktop(DesktopDiscoverOptions{
					StateDir:   o.StateDir,
					ManualPath: LoadManualDesktopPath(o.StateDir),
				})
				return inst.Exe, ok
			},
			Home: transcript.DshHome(os.Environ()),
			Yield: func(ctx context.Context) error {
				mc := o.Remote.LocalHeadless(CapInproc)
				if mc == nil {
					return nil
				}
				_, err := desktopFreeze(ctx, mc)
				return err
			},
			Busy: c.localHeadlessBusy,
			Logf: o.Logf,
		})
	}
	if o.Remote != nil {
		o.Remote.Handle(eventDesktopModelsChanged, c.onModelsChanged)
		o.Remote.Handle(eventDesktopPresetsChanged, c.onPresetsChanged)
		o.Remote.Handle(eventDesktopWorkspacesChanged, c.onWorkspacesChanged)
		o.Remote.Handle(eventDesktopSessionsChanged, c.onSessionsChanged)
		o.Remote.Handle(eventDesktopConfig, c.onDesktopConfig)
		o.Remote.OnChanged(c.onMachineChanged)
	}
	return c
}

func (c *Channel) localHeadlessBusy() bool {
	h := c.h()
	if h == nil {
		return false
	}
	for _, id := range h.Sessions(api.AgentDsh) {
		if r, ok := h.Ref(id); ok && r.Live {
			return true
		}
	}
	return false
}

func (c *Channel) onMachineChanged(id string) {
	if c.o.Remote == nil {
		return
	}
	mc := c.o.Remote.Machine(id)
	if mc == nil {
		return
	}
	hi, online := mc.Hello()
	if !online {
		c.dropKeys(id)
	}
	if !mc.IsLocal() {
		return
	}
	if online && mc.Has(CapInproc) {
		c.localMu.Lock()
		_, seen := c.localUp[id]
		c.localUp[id] = hi.Headless
		c.localMu.Unlock()
		if !seen && c.headless != nil {
			go c.headless.Hello(hi.Headless)
		}
		if c.o.StateDir != "" {
			if ai, ok := mc.HostAgent(string(api.AgentDsh)); ok && len(ai.Argv) > 0 {
				if inst, ok := DesktopInstallFromArgv("", ai.Argv); ok {
					inst.Source = "hello"
					go func() { _ = SaveDesktopInstall(c.o.StateDir, inst) }()
				}
			}
		}
		return
	}
	c.localMu.Lock()
	wasHeadless, existed := c.localUp[id]
	if existed {
		delete(c.localUp, id)
	}
	c.localMu.Unlock()
	if existed && c.headless != nil {
		go c.headless.Bye(wasHeadless)
	}
}

// here: executor id is one on this computer (DSH Desktop's door, the headless fallback's). What
// any other says is not taken: dsh is driven on Iridium's own computer alone (kumo, 2026-12-04).
func (c *Channel) here(id string) bool {
	if c.o.Remote == nil {
		return false
	}
	mc := c.o.Remote.Machine(id)
	return mc != nil && mc.IsLocal()
}

func (c *Channel) onModelsChanged(id string, params json.RawMessage) {
	if !c.here(id) {
		return
	}
	var rep DesktopModelsReply
	if len(params) > 0 && json.Unmarshal(params, &rep) == nil && len(rep.Models) > 0 {
		c.putCatalog(rep.toCatalog())
		go c.refreshSessions()
		return
	}
	c.invalidateCatalog()
	go func() {
		if _, err := c.catalogNow(c.ctx, true); err == nil {
			c.refreshSessions()
		}
	}()
}

func (c *Channel) onPresetsChanged(id string, _ json.RawMessage) {
	if !c.here(id) {
		return
	}
	c.presetMu.Lock()
	c.presets = nil
	c.presetMu.Unlock()
}

func (c *Channel) onWorkspacesChanged(id string, params json.RawMessage) {
	if c.o.OnWorkspaces != nil && c.here(id) {
		go c.o.OnWorkspaces(params)
	}
}

func (c *Channel) onSessionsChanged(id string, params json.RawMessage) {
	if c.o.OnSessions != nil && c.here(id) {
		go c.o.OnSessions(params)
	}
}

func (c *Channel) onDesktopConfig(id string, params json.RawMessage) {
	var cfg DesktopConfigEvent
	if json.Unmarshal(params, &cfg) != nil || !c.here(id) {
		return
	}
	if c.putKeys(id, cfg.Keys) {
		// The sessions not started yet show the keys as now told.
		if h := c.h(); h != nil {
			go func() {
				for _, id := range h.Sessions(api.AgentDsh) {
					h.ShowAgain(id)
				}
			}()
		}
	}
	if c.o.StateDir != "" {
		go c.persistDesktopPath(cfg)
	}
	if c.o.OnConfig != nil {
		go c.o.OnConfig(cfg)
	}
}

func (c *Channel) persistDesktopPath(cfg DesktopConfigEvent) {
	var inst DesktopInstall
	switch {
	case cfg.Exe != "" && cfg.HostEntry != "":
		inst = DesktopInstall{
			Exe:        cfg.Exe,
			HostEntry:  cfg.HostEntry,
			RuntimeDir: cfg.RuntimeDir,
			Scope:      cfg.Scope,
			Source:     "hello",
		}
	case cfg.DesktopPath != "":
		if resolved, ok := ResolveDesktopRoot(cfg.DesktopPath); ok {
			inst = resolved
			inst.Source = "hello"
		}
	}
	if inst.Valid() {
		_ = SaveDesktopInstall(c.o.StateDir, inst)
	}
}

func (c *Channel) Agent() api.Agent { return api.AgentDsh }

// Bind is the core the channel asks.
func (c *Channel) Bind(h harness.Host) {
	c.hostMu.Lock()
	c.host = h
	c.hostMu.Unlock()
}

// Close stops what the channel does in the background.
func (c *Channel) Close() {
	c.stop()
	if c.headless != nil {
		c.headless.Close()
	}
}

// h is the host; nil before Bind.
func (c *Channel) h() harness.Host {
	c.hostMu.Lock()
	defer c.hostMu.Unlock()
	return c.host
}

// ours: r is a dsh session.
func ours(r harness.Ref) bool { return r.Agent == api.AgentDsh }

// spawnPresets is a launch's Presets, as the page lists them.
func (c *Channel) spawnPresets(ctx context.Context) func() ([]agent.Preset, string, error) {
	return func() ([]agent.Preset, string, error) { return c.Presets(ctx) }
}
