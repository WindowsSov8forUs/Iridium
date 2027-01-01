// Package session hosts agent sessions: each runs through a holder (package hold) started by
// the platform's launcher, spoken to by its agent's driver, its history read from the agent's
// own transcript. It carries each session's small state to the hub and reaps idle agents.
package session

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/agentlogin"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/ghenv"
	"github.com/kumoSleeping/iridium/internal/harness"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/store"
)

// UnitPrefix names the holders' units; tests use iridium-test-.
const UnitPrefix = "iridium-hold-"

type Options struct {
	Config config.Config
	Store  *store.Store
	// LoginHome: the home the agents' logins and settings are read in (LoginMark): the user's
	// for the daemon; "": none read, every mark "" (a test reads nothing of this computer's
	// unless it gives a folder of its own).
	LoginHome string
	// LoginEnv: with LoginHome, the agents' environment (agentEnv: CLAUDE_CONFIG_DIR,
	// CODEX_HOME…) points them elsewhere too; the daemon's, not a test's.
	LoginEnv bool
	Hub      *hub.Hub
	Launcher platform.Launcher
	// Remote: the executors sessions may run at (docs/exec.md); nil: none.
	Remote *remote.Hub
	// Channels: the harnesses' own code, by agent (internal/harness); bound to the manager.
	Channels   harness.Set
	Exe        string // the binary that runs `hold`; "" is this one
	UnitPrefix string // "" is UnitPrefix
	Logf       func(string, ...any)
	ReapEvery  time.Duration // how often idle agents are looked for; 0 is 30s
	Poll       time.Duration // how often a live agent's out.log is read; 0 is 50ms
	ReadEvery  time.Duration // how often a live agent's transcript is looked at; 0 is 500ms
	// ClearPoll: how often a session whose agent cleared itself is looked at, for its process
	// quiet and then gone (clearedInside); 0 is half a second.
	ClearPoll time.Duration
	// OnEvent, tests only: told each event of a hosted session's agent, live, before the session
	// takes it; it may hold it there (a turn's end held back after its last words).
	OnEvent func(session string, e agent.Event)
	// Tag names an interactive terminal (by ID) in the source tag "[name] "; nil or "" is the ID.
	Tag func(terminal string) string
	// Owner is the person a session's turn is for (its ID, as usage is kept by), down the chain of
	// agents to the first person; "" if none is known. A turn Iridium began (a channel's relay,
	// a greeting, a recovery) has its usage counted to that person, not to the host (kumo,
	// 2026-11-26). via: the app that person came by, where not Iridium's own (a computer's ir
	// speaking as its owner, an app's login; kumo, 2026-12-03), "" else. nil: none.
	Owner func(session string) (who, via string)
	// Person is who (an ID, as Opener has it) as a managed service's owner is written
	// (prochost.Spec.Owner), so that one person's agents and services are known as one's. nil: as it is.
	Person func(who string) string
	// For is the channel a session's turn is for, by the input that began it ("" none): where its
	// agent was called, "" for a turn that answers no call; the turn's usage says it (kumo,
	// 2026-12-04: what a channel cost). nil: none said.
	For func(session, input string) string
	// Wired, if set, is closed once Owner and For can answer (cmd/iridium: once the server is made,
	// after the sessions are taken up and their turns go on): a turn's usage is written after it,
	// never counted to no one for having ended before (kumo, 2026-12-06). nil: they can at once.
	Wired <-chan struct{}
	// Serving, if set, is closed once the daemon serves (cmd/iridium: server.Front.Ready): the
	// records of the sessions found ended are read after it (readEnded), not beside what the start
	// itself reads, but for those a call is still open of. nil: at once.
	Serving <-chan struct{}
	// Left: the ended sessions the daemon before left for this start (left.go); one not among them,
	// or whose directory is gone, is as its files say.
	Left Left
	// QuotaEvery: how often running agents' quota windows are read, on their own, not with a turn
	// (the user, 2026-11-06); 0 is a minute.
	QuotaEvery time.Duration

	beforeEndedRead func(*Hosted) // tests': readEnded comes to it
}

var (
	ErrNotFound = fault.New(fault.NoSuchSession, "no such session")
	ErrNotLive  = fault.New(fault.NotLive, "the session's agent is not running")
)

type Manager struct {
	locations atomic.Pointer[StorageLocations]

	o      Options
	att    attachments // what is attached to sessions' pages (attach.go)
	hints  hints       // Iridium's lines waiting for an agent's next message (hints.go)
	shell  shells      // command lines run at sessions' machines (shell.go)
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// ghOnce, ghExe, ghShim: GitHub in the agents' environment (githubEnv).
	ghOnce        sync.Once
	ghExe, ghShim string

	mu     sync.Mutex
	hosted map[string]*Hosted
	loaded bool // Load was done

	// Serialize quota updates through the rename of quota.json so an older snapshot cannot win.
	quotaMu sync.Mutex
	quota   map[string]keptQuota // by quotaKey

	wmu      sync.Mutex
	watchers []func(Notice)
	turns    Turns // the notices' turns (notify), with wmu held

	// The list's builder (publishList): asked is how many times it was asked for, built how many
	// of those asks a published list answers; running: its goroutine runs; ended: when its last
	// build ended. listCond tells SettleList a build ended.
	listMu      sync.Mutex
	listCond    *sync.Cond
	listAsked   uint64
	listBuilt   uint64
	listRunning bool
	listUrgent  bool
	listWake    chan struct{}
	listEnded   time.Time
	listed      atomic.Pointer[[]api.Session] // the list last published
	listHeld    bool                          // no build till released (Start's taking up)

	// ended0: the sessions an earlier daemon hosted that Start found ended (adopt), read after
	// it (readEnded).
	ended0 []*Hosted

	maintaining sync.Map // api.Agent -> struct{} while replacing a local program
	probeMu     sync.Mutex
	probes      map[string]*modelProbe // ProbeModels', by agent and machine
	// marker: LoginMark's, made at its first use (its key kept in the store).
	markerOnce sync.Once
	marker     *agentlogin.Marker
	// quotaProbes: RefreshQuota's, by agent and machine.
	quotaProbes map[string]*modelProbe
	probing     map[string]bool // the probes' units running now
	// probeNow: the probes' clock (tests); nil: time.Now.
	probeNow func() time.Time

	tune          atomic.Pointer[Tunables] // tune.go
	limiting      sync.Mutex               // one LimitWork at a time
	annotate      atomic.Pointer[Annotate] // carry.go
	uploads       atomic.Pointer[func(string, int64) string]
	chanOf        atomic.Pointer[func(string) ([]api.ChannelAgent, []string)]
	spawned       atomic.Pointer[func([]api.Session)]
	remoteHeld    atomic.Pointer[func() map[string]bool]
	named         atomic.Pointer[func(string) string]                    // SetNamed
	faced         atomic.Pointer[func(string, *api.SessionState) string] // SetFaced
	working       atomic.Pointer[func(string) string]                    // SetWorking
	onQuota       atomic.Pointer[func(api.AgentQuota)]                   // SetOnQuota
	turnHolders   atomic.Pointer[func(string) ([]api.TurnHolder, bool)]  // SetTurnHolders
	waits         atomic.Pointer[func(string) []api.Wait]                // SetWaits
	cleared       atomic.Pointer[func(old, next string)]
	created       atomic.Pointer[func(ctx context.Context, id string, req api.NewSession) (func(), error)]
	selfOf        atomic.Pointer[func(id string) assemble.Self]
	chans         atomic.Pointer[channelRows]
	chanLast      atomic.Pointer[func(string, *api.LastSaid) (*api.LastSaid, bool)]
	memberOf      atomic.Pointer[func(session, channel string) bool]
	titled        atomic.Pointer[func(string) (string, bool)] // SetMemberTitle
	remote        atomic.Pointer[remote.Hub]
	computerNames atomic.Pointer[func(id string) string]
	nodeOnline    atomic.Pointer[func(id string) bool]

	wgMu sync.Mutex // leaf mutex guarding m.cancel() vs m.wg.Add()
	gone goneState  // the folders found gone (gone.go)
}

func New(o Options) (*Manager, error) {
	if o.Exe == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		o.Exe = exe
	}
	if o.UnitPrefix == "" {
		o.UnitPrefix = UnitPrefix
	}
	if o.Logf == nil {
		o.Logf = log.Printf
	}
	if o.ReapEvery == 0 {
		o.ReapEvery = 30 * time.Second
	}
	if o.ClearPoll == 0 {
		o.ClearPoll = 500 * time.Millisecond
	}
	if o.Poll == 0 {
		o.Poll = 50 * time.Millisecond
	}
	if o.ReadEvery == 0 {
		o.ReadEvery = 500 * time.Millisecond
	}
	if o.QuotaEvery == 0 {
		o.QuotaEvery = time.Minute
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{o: o, ctx: ctx, cancel: cancel, hosted: map[string]*Hosted{}, quota: map[string]keptQuota{}, listWake: make(chan struct{}, 1)}
	m.listCond = sync.NewCond(&m.listMu)
	var locations StorageLocations
	if o.Store != nil && json.Unmarshal([]byte(o.Store.Kept(locationsKey)), &locations) == nil {
		m.locations.Store(&locations)
	}
	if o.Store != nil {
		calls, err := o.Store.OpenCalls()
		if err != nil {
			o.Logf("session: the turns going on: %v", err)
		}
		for _, c := range calls {
			// One held for its background tasks is of a turn that is over.
			if c.Turn != "" && !c.Held {
				m.turns.Before(c.Session, c.Turn)
			}
		}
	}
	m.Tune(TunablesOf(o.Config))
	o.Hub.Provide = m.provide
	if o.Remote != nil {
		m.remote.Store(o.Remote)
		o.Remote.Dir = m.HoldDir
		o.Remote.Changed = m.machineChanged
		o.Remote.Handle(eventAttach, m.onAttach)
	}
	m.dropStaleColors()
	m.PublishGuilds()
	for _, c := range o.Channels {
		c.Bind(host{m})
	}
	return m, nil
}

func (m *Manager) holdRoot() string { return HoldRoot(m.o.Config.StatePath()) }

// Store is the database the manager keeps its inputs and usage in.
func (m *Manager) Store() *store.Store { return m.o.Store }

// UnitConfig returns the local holder launcher, executable path, and unit prefix.
func (m *Manager) UnitConfig() (platform.Launcher, string, string) {
	return m.o.Launcher, m.o.Exe, m.o.UnitPrefix
}

// LiveAgent describes one currently running local hosted agent process.
type LiveAgent struct {
	ID        string
	Name      string
	Agent     string
	Unit      string
	Dir       string
	StartedAt int64
	Busy      bool
	Starting  bool
}

// LiveAgents returns all currently running local hosted agent processes.
func (m *Manager) LiveAgents() []LiveAgent {
	m.mu.Lock()
	hs := make([]*Hosted, 0, len(m.hosted))
	for _, h := range m.hosted {
		hs = append(hs, h)
	}
	m.mu.Unlock()
	named := m.named.Load()
	out := make([]LiveAgent, 0, len(hs))
	for _, h := range hs {
		if h.meta.Machine != "" {
			continue
		}
		h.mu.Lock()
		live := h.live
		busy := h.turn != agent.Idle || h.starting || len(h.tasks) > 0 || len(h.asks) > 0
		starting := h.starting
		startedAt := h.procStarted
		h.mu.Unlock()
		if !live {
			continue
		}
		name := string(h.meta.Agent)
		if named != nil {
			if n := (*named)(h.id); n != "" {
				name = n
			}
		}
		out = append(out, LiveAgent{
			ID:        h.id,
			Name:      name,
			Agent:     string(h.meta.Agent),
			Unit:      h.unit,
			Dir:       h.dir,
			StartedAt: startedAt,
			Busy:      busy,
			Starting:  starting,
		})
	}
	return out
}

// Load makes the sessions an earlier daemon hosted known, none of them taken up: nothing of
// theirs is read or written yet. Start does it where it was not done: a daemon does it apart
// for what is to be done of them before any agent is heard (the server's MoveOwn).
func (m *Manager) Load() {
	m.mu.Lock()
	done := m.loaded
	m.loaded = true
	m.mu.Unlock()
	if done {
		return
	}
	before := make(map[string]*left, len(m.o.Left))
	for i := range m.o.Left {
		before[m.o.Left[i].Meta.ID] = &m.o.Left[i]
	}
	m.o.Left = nil
	dirs, _ := os.ReadDir(m.holdRoot())
	readAtOnce(dirs, func(d fs.DirEntry) {
		if d.Type().IsRegular() {
			return
		}
		var h *Hosted
		if l := before[d.Name()]; l != nil {
			h = m.leftHosted(l)
		} else if h = m.load(d.Name()); h == nil {
			return
		}
		m.mu.Lock()
		m.hosted[h.id] = h
		m.mu.Unlock()
	})
}

// readAt is how many sessions a start reads at once: each has small files of its own, and from a
// disk whose cache no longer holds them they were 31 s of a start of 40 read one session after
// another (486 sessions, 2026-12-24).
const readAt = 16

// readAtOnce calls f with each of xs, readAt of them at once, and returns once all are done.
func readAtOnce[T any](xs []T, f func(T)) {
	next := make(chan T)
	var wg sync.WaitGroup
	for range min(readAt, len(xs)) {
		wg.Go(func() {
			for x := range next {
				f(x)
			}
		})
	}
	for _, x := range xs {
		next <- x
	}
	close(next)
	wg.Wait()
}

// load is the session whose directory in holdRoot is name; nil for one with no meta (a shell's, a
// probe's).
func (m *Manager) load(name string) *Hosted {
	p := filepath.Join(m.holdRoot(), name, fileMeta)
	var mt meta
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(b, &mt)
	}
	if err != nil || mt.ID != name {
		m.o.Logf("session: skipping %s: %v", p, err)
		return nil
	}
	return m.newHosted(mt)
}

// Start takes up the sessions an earlier daemon hosted, whose holders may still run, and starts
// reaping idle agents.
func (m *Manager) Start() error {
	if err := os.MkdirAll(m.holdRoot(), 0o700); err != nil {
		return err
	}
	m.loadQuota()
	m.sweepShellDirs()
	m.leftProbes()
	m.Load()
	vis := m.visibility()
	m.holdList() // built once, after them all
	readAtOnce(m.all(), func(h *Hosted) {
		h.adoptShown(vis)
		if err := h.adopt(); err != nil {
			m.o.Logf("session %s: %v", h.id, err)
		}
	})
	m.releaseList()
	m.PublishGuilds()
	if m.addWG(3) {
		go m.reap()
		go m.quotaLoop()
		go m.readEnded()
	}
	m.SettleList() // the list is there before anything is served
	return nil
}

// Close stops reading the agents' output. The holders and their agents keep running.
func (m *Manager) Close() {
	// Under listMu + leaf wgMu: any wg.Add comes strictly before cancel or not at all,
	// never beside wg.Wait, and wgMu is a pure leaf lock so it can never invert with g.mu/probeMu/h.mu.
	m.listMu.Lock()
	m.wgMu.Lock()
	m.cancel()
	m.wgMu.Unlock()
	m.listMu.Unlock()
	m.wg.Wait()
}

func (m *Manager) addWG(n int) bool {
	m.wgMu.Lock()
	defer m.wgMu.Unlock()
	if m.ctx.Err() != nil {
		return false
	}
	m.wg.Add(n)
	return true
}

// goTrack starts fn tracked by m.wg unless Close has already cancelled m.ctx.
func (m *Manager) goTrack(fn func()) bool {
	if !m.addWG(1) {
		return false
	}
	go func() {
		defer m.wg.Done()
		fn()
	}()
	return true
}

func (m *Manager) get(id string) (*Hosted, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.hosted[id]
	if h == nil {
		return nil, ErrNotFound
	}
	return h, nil
}

// markKey is the key of this Iridium's login marks (agentlogin), kept in the store; a new one
// each start without a store (tests).
const markKey = "agentlogin:key"

// LoginMark is agent a's login and settings here as they are now (agentlogin.Mark): models said
// under another are not a's now. "" for an agent whose login is not known, and for every agent
// with no LoginHome (nothing read).
func (m *Manager) LoginMark(a api.Agent) string {
	if mk := m.loginMarker(); mk != nil {
		return mk.Mark(a)
	}
	return ""
}

// AccountMark is the account agent a is logged in to here now (agentlogin.Account), its other
// settings aside: whose quota is shown (Quota). "" where not known, as LoginMark.
func (m *Manager) AccountMark(a api.Agent) string {
	if mk := m.loginMarker(); mk != nil {
		return mk.Account(a)
	}
	return ""
}

// loginMarker is the marks' maker, made at its first use; nil with no LoginHome.
func (m *Manager) loginMarker() *agentlogin.Marker {
	if m.o.LoginHome == "" {
		return nil
	}
	m.markerOnce.Do(func() {
		var key []byte
		if st := m.o.Store; st != nil {
			key, _ = hex.DecodeString(st.Kept(markKey))
		}
		if len(key) < 32 {
			key = make([]byte, 32)
			_, _ = rand.Read(key)
			if st := m.o.Store; st != nil {
				if err := st.Keep(markKey, hex.EncodeToString(key)); err != nil {
					m.o.Logf("session: keeping the login marks' key: %v", err)
				}
			}
		}
		w := agentlogin.Where{Home: m.o.LoginHome, Programs: maps.Clone(m.o.Config.Programs)}
		if m.o.LoginEnv {
			w.Env = m.agentEnv()
		} else if m.o.Config.Path != "" {
			w.Env = []string{"PATH=" + m.o.Config.Path}
		}
		m.marker = agentlogin.NewMarker(key, w)
	})
	return m.marker
}

// AgentModel reads the model for a list row without loading a transcript or
// requesting an agent's full state.
func (m *Manager) AgentModel(id string) string {
	h, err := m.get(id)
	if err != nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return cmp.Or(h.model, h.meta.Model)
}

// ModelsSaid is when hosted session id's process said the models it has (SessionState.Models),
// and the login mark of its agent as it started (LoginMark). Zero and "": not known (none said,
// taken up as the daemon started, run at another computer).
func (m *Manager) ModelsSaid(id string) (time.Time, string) {
	h, err := m.get(id)
	if err != nil {
		return time.Time{}, ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.modelsAt, h.modelsMark
}

// MachineOf is hosted session id's computer: "" here, else the app ID of the computer it ran at
// by an Iridium before (ErrOtherComputer); ok false for a session Iridium does not host.
func (m *Manager) MachineOf(id string) (machine string, ok bool) {
	h, err := m.get(id)
	if err != nil {
		return "", false
	}
	return h.meta.Machine, true
}

// InTurn: hosted session id's agent has a turn going on (begun, not ended); known false for a
// session Iridium does not host (now), or one whose earlier output is still being read again.
func (m *Manager) InTurn(id string) (in, known bool) {
	h, err := m.get(id)
	if err != nil || !h.caught.Load() {
		return false, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hadTurn, true
}

// TurnFrom is who began hosted session id's latest turn: the terminal, and the session whose agent
// sent the message that began it, if one did. ok is false for a session Iridium does not host, or
// one with no turn yet.
func (m *Manager) TurnFrom(id string) (from, via string, ok bool) {
	h, err := m.get(id)
	if err != nil {
		return "", "", false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.turnFrom, h.turnVia, h.turnFrom != ""
}

// AgentID is the agent's own id for hosted session id where it is another (Codex's thread, made
// after Iridium's id); "" otherwise. Discovery lists the session under it.
func (m *Manager) AgentID(id string) string {
	h, err := m.get(id)
	if err != nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if a := h.meta.agentID(); a != id {
		return a
	}
	return ""
}

// Hosts reports whether Iridium hosts the session its agent knows as id (its own id, or the
// agent's under another of Iridium's): its turns are counted by its driver (cliusage leaves it).
func (m *Manager) Hosts(id string) bool {
	if _, err := m.get(id); err == nil {
		return true
	}
	return m.byAgentID(id) != nil
}

// byAgentID is the hosted session whose agent knows it as id under another id of Iridium's.
func (m *Manager) byAgentID(id string) *Hosted {
	m.mu.Lock()
	hosted := make([]*Hosted, 0, len(m.hosted))
	for _, h := range m.hosted {
		hosted = append(hosted, h)
	}
	m.mu.Unlock()
	for _, h := range hosted {
		h.mu.Lock()
		a := h.meta.agentID()
		h.mu.Unlock()
		if a == id && h.id != id {
			return h
		}
	}
	return nil
}

// discoveredAs is the id discovery lists hosted session h under: the agent's own.
func (h *Hosted) discoveredAs() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if a := h.meta.agentID(); a != "" {
		return a
	}
	return h.id
}

// Create starts a hosted session in req.Cwd and, if req.Text is given, sends it as the first
// message from `from`. Only a started session has an ID, even if that first message fails.
func (m *Manager) Create(ctx context.Context, req api.NewSession, from string) (string, error) {
	return m.create(ctx, req, from, "", nil, req.Caller == "")
}

// create is Create, the session named name (else after its folder); prep, if any, runs on the
// new id before its agent starts. byHand: put in req.Workspace as you put it (Own, if it has a
// launcher); else as discovery would, so one an agent started (ir new --workspace) still hangs
// under it.
func (m *Manager) create(ctx context.Context, req api.NewSession, from, name string, prep func(id string) error, byHand bool) (string, error) {
	if req.Agent == "" {
		req.Agent = api.AgentClaude
	}
	info, ok := agents.Get(req.Agent)
	if !ok {
		return "", fmt.Errorf("agent %s is not supported yet", req.Agent)
	}
	if req.Computer != "" {
		return "", fmt.Errorf("%w: agents run on Iridium's own computer", ErrBadRequest)
	}
	if m.Missing(req.Agent) {
		// Not installed: say so at once, not after the wait for an agent updating itself (start).
		return "", fmt.Errorf("%w: %s (%s is not on PATH)", ErrNotInstalled, info.Name, m.program(req.Agent))
	}
	if req.Mode != "" && !slices.Contains(info.Caps.Modes, req.Mode) {
		return "", fmt.Errorf("%s has no approval mode %q (%s)", info.Name, req.Mode, strings.Join(info.Caps.Modes, ", "))
	}
	if st, err := os.Stat(req.Cwd); err != nil || !st.IsDir() || !filepath.IsAbs(req.Cwd) {
		return "", fmt.Errorf("not a directory: %q", req.Cwd)
	}
	cwd := filepath.Clean(req.Cwd)
	if _, err := m.o.Store.Workspace(req.Workspace); req.Workspace != 0 && err != nil {
		return "", err
	}
	mt := meta{ID: newUUID(), Agent: req.Agent, Cwd: cwd, Created: time.Now().UnixMilli(), Model: req.Model, Mode: req.Mode, Launcher: req.Caller}
	if h := m.byAgentID(req.Caller); req.Caller != "" && h != nil {
		mt.Launcher = h.id // a hosted Codex session calls itself by its thread
	}
	if req.Effort != "" {
		if len(info.Caps.Efforts) > 0 && !slices.Contains(info.Caps.Efforts, req.Effort) {
			return "", fmt.Errorf("%s has no effort %q (%s)", info.Name, req.Effort, strings.Join(info.Caps.Efforts, ", "))
		}
		if err := m.o.Store.UpdateSettings(mt.ID, func(s *store.Settings) { s.Effort = req.Effort }); err != nil {
			return "", err
		}
	}
	if req.Preset != "" {
		if _, err := m.checkPreset(ctx, req.Agent, req.Preset); err != nil {
			return "", err
		}
		if err := m.o.Store.UpdateSettings(mt.ID, func(s *store.Settings) { s.Preset = req.Preset }); err != nil {
			return "", err
		}
	}
	if err := m.startPick(mt.ID, req.Agent, req.Attach); err != nil {
		return "", err
	}
	if prep != nil {
		if err := prep(mt.ID); err != nil {
			return "", err
		}
	}
	// A newly assigned name must count as taken as soon as its write commits, even
	// while a concurrent start is still preparing its own card.
	h := m.newHosted(mt)
	if _, err := m.o.Store.ShowAll(h.showKeys()); err != nil {
		return "", err
	}
	published := false
	var undo func()
	defer func() {
		if published {
			return
		}
		if undo != nil {
			undo()
		}
		if err := m.o.Store.ReleaseUnpublishedName(mt.ID); err != nil {
			h.logf("releasing failed start's name: %v", err)
		}
		if err := h.hide(0); err != nil {
			h.logf("releasing failed start: %v", err)
		}
	}()
	if f := m.created.Load(); f != nil {
		var err error
		undo, err = (*f)(ctx, mt.ID, req)
		if err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(h.dir, 0o700); err != nil {
		return "", err
	}
	m.nameNew(mt.ID, name)
	h.newSession, h.unborn = true, true
	h.effortPick = req.Effort // picked as it was started: its model's once it says which
	if req.Workspace != 0 {
		if err := m.o.Store.Assign(mt.ID, req.Workspace, byHand); err != nil {
			return "", err
		}
	} else {
		m.intoGroup(mt.ID, mt.Cwd, req.Caller)
	}
	if err := writeJSON(filepath.Join(h.dir, fileMeta), mt); err != nil {
		return "", err
	}
	if req.Opener != "" {
		if err := m.o.Store.SetOpener(mt.ID, req.Opener); err != nil {
			h.logf("its opener: %v", err)
		}
	}
	if err := h.firstStart(ctx); err != nil {
		// Load discovers hosted sessions by this file, including archived ones.
		if e := os.Remove(filepath.Join(h.dir, fileMeta)); e != nil && !os.IsNotExist(e) {
			h.logf("removing failed session metadata: %v", e)
		}
		return "", err
	}
	published = true
	if strings.TrimSpace(req.Text) != "" {
		if _, _, err := m.SendAs(ctx, mt.ID, req.Input, req.Text, FromTag(from), false); err != nil {
			return mt.ID, err
		}
	}
	return mt.ID, nil
}

// tagOf is the name terminal goes by in source tags now (Options.Tag), else its ID.
func (m *Manager) tagOf(terminal string) string {
	if m.o.Tag != nil {
		if t := m.o.Tag(terminal); t != "" {
			return t
		}
	}
	return terminal
}

const fromSep = "\x1f"

// From is a sender for Send and Create whose agent sees it by tag rather than by the terminal's
// own name (a plugin's "[QQ·张三]"): the terminal's ID still counts the message and its usage.
func From(terminal, tag string) string {
	if tag == "" {
		return terminal
	}
	return terminal + fromSep + tag
}

// FromDevice is from (From's, FromLogin's, or a terminal alone) with the device it was sent from,
// a person's browser (api.Device): kept with the message for the badge on its avatar.
func FromDevice(from, device string) string {
	if device == "" {
		return from
	}
	t, rest, _ := strings.Cut(from, fromSep)
	tag, login, _ := strings.Cut(rest, fromSep)
	login, _, _ = strings.Cut(login, fromSep)
	return t + fromSep + tag + fromSep + login + fromSep + device
}

// FromLogin is From for a login of an app (not a person): its message counted to the app, the
// login kept with it.
func FromLogin(terminal, login, tag string) string {
	if login == "" {
		return From(terminal, tag)
	}
	return terminal + fromSep + tag + fromSep + login
}

// FromParts is from (From's, FromLogin's, FromDevice's) split: the terminal's ID, the tag the
// agent sees, the login of the app it came by ("" none).
func FromParts(from string) (terminal, tag, login string) {
	terminal, rest, _ := strings.Cut(from, fromSep)
	tag, login, _ = strings.Cut(rest, fromSep)
	login, _, _ = strings.Cut(login, fromSep)
	return terminal, tag, login
}

// viaOf is the session a message's tag says its agent sent it from ("ir:<session>"), else "".
func viaOf(tag string) string {
	id, _ := strings.CutPrefix(tag, "ir:")
	if id == tag {
		return ""
	}
	return id
}

// source splits a sender into the terminal's ID, the tag the agent sees, the login of the app it
// came from (if one) and the device (FromDevice).
func (m *Manager) source(from string) (terminal, tag, login, device string) {
	if t, g, ok := strings.Cut(from, fromSep); ok {
		g, login, _ = strings.Cut(g, fromSep)
		login, device, _ = strings.Cut(login, fromSep)
		if g == "" {
			g = m.tagOf(t)
		}
		return t, g, login, device
	}
	return from, m.tagOf(from), "", ""
}

// StopTask stops one background task of the session's agent (api.Task.Stop); its turn and its
// other tasks go on.
func (m *Manager) StopTask(ctx context.Context, id, task string) error {
	h, err := m.get(id)
	if err != nil {
		return err
	}
	h.mu.Lock()
	live := h.live
	h.mu.Unlock()
	if !live {
		return ErrNotLive
	}
	if !h.caps().StopTask {
		return fmt.Errorf("%w: its agent stops no task alone", ErrBadRequest)
	}
	return h.drv.StopTask(ctx, task)
}

// GoesOn notes whether the session's agent's own work goes on past its turn (api.Session.Background):
// ch, the channel it said so in (<iridium:working/>); "" not, or no more. Its lamp is lit by it
// while at rest. Not hosted here: nothing.
func (m *Manager) GoesOn(id, ch string) {
	h, err := m.get(id)
	if err != nil {
		return
	}
	h.mu.Lock()
	same := h.goesOn == ch
	h.goesOn = ch
	h.mu.Unlock()
	if same {
		return
	}
	h.publish()
	m.publishList()
}

// Interrupt stops the running turn; the agent stays. Its work going on past a turn is stopped
// with it: its lamp goes out (GoesOn).
func (m *Manager) Interrupt(ctx context.Context, id string) error {
	h, err := m.get(id)
	if err != nil {
		return err
	}
	m.GoesOn(id, "")
	h.mu.Lock()
	live := h.live
	h.mu.Unlock()
	if !live {
		return ErrNotLive
	}
	h.pause()
	// The turn as it was asked to stop, before the agent had a chance to answer.
	h.mu.Lock()
	proc, ends := h.proc, h.turnEnds
	h.mu.Unlock()
	h.logf("interrupt asked (process %d)", proc)
	if err := h.drv.Interrupt(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	// An interrupt its agent does not answer (the turn over there already, its end never told
	// here) leaves the session at work with nothing more to press: its process is stopped
	// instead, after a while. The session stays; the next message starts it again. A turn that
	// ended meanwhile answered it: one at work now is the next (a message that waited, run at
	// once), not this one stuck (kumo, 2026-11-22: stopped so in the middle of its next turn).
	// One whose answer did not come in time is such an interrupt too, not a failed one: written,
	// its receipt held back with the agent's output (an executor before v0.2.90 kept a line of
	// over 1 MiB, a picture read, till the process ended), every press of the stop key timed out
	// and nothing stopped it (WindowsSov8, 2026-12-01, a Claude at another computer).
	wait := interruptWait
	go func() {
		select {
		case <-m.ctx.Done():
			return
		case <-time.After(wait):
		}
		h.mu.Lock()
		stuck := h.live && h.proc == proc && h.turnEnds == ends && h.turn != agent.Idle && len(h.asks) == 0
		h.mu.Unlock()
		if !stuck {
			return
		}
		h.logf("interrupted %s ago and still in its turn: stopping its agent", wait)
		if err := h.stop(m.ctx); err != nil {
			h.logf("%v", err)
		}
	}()
	return nil
}

// interruptWait: how long an interrupted turn may go on before its process is stopped; a var for
// the tests.
var interruptWait = 30 * time.Second

// Prestart starts the session's agent where it is not running, giving it nothing: what is given to
// it next waits for no start (start holds startMu). One archived is not brought back for it.
func (m *Manager) Prestart(ctx context.Context, id string) error {
	h, err := m.get(id)
	if err != nil {
		return err
	}
	h.shownMu.Lock()
	asked, shown := h.hidSeq.Load(), h.shown()
	h.shownMu.Unlock()
	if !shown {
		return nil
	}
	return h.start(ctx, asked)
}

// Stop ends the session's agent: its stdin closes, and it exits once it has written its
// transcript. The session stays; the next message starts the agent again.
func (m *Manager) Stop(ctx context.Context, id string) error {
	h, err := m.get(id)
	if err != nil {
		return err
	}
	h.pause()
	return h.stop(ctx)
}

// HeldKey is the prefix of the kept notes of sessions held by linked Iridiums:
// "held:<session>/<whose>", its value HeldOwn ("own") for a session of this node's own that joined
// whose's channel, or HeldPeer ("peer") for a session started here for a linked Iridium.
const (
	HeldKey  = "held:"
	HeldOwn  = "own"
	HeldPeer = "peer"
)

func HeldPrefix(id string) string       { return HeldKey + id + "/" }
func HeldKeyOf(id, whose string) string { return HeldKey + id + "/" + whose }

func ParseHeldKey(key string) (id, whose string, ok bool) {
	rest, has := strings.CutPrefix(key, HeldKey)
	if !has {
		return "", "", false
	}
	i := strings.LastIndexByte(rest, '/')
	if i <= 0 || i == len(rest)-1 {
		return "", "", false
	}
	return rest[:i], rest[i+1:], true
}

func ParseHeldValue(val string) (forPeer, ok bool) {
	switch val {
	case HeldOwn:
		return false, true
	case HeldPeer:
		return true, true
	default:
		return false, false
	}
}

// List is the hosted sessions and channels, pinned first, then the most recent:
// by the key one was dragged to, else its last activity.
func (m *Manager) List(ctx context.Context) ([]api.Session, error) {
	return m.list(ctx, false)
}

// AgentRows includes sessions hosted for a peer, without building channel
// previews or attaching the credentials and records of individual sessions.
func (m *Manager) AgentRows(ctx context.Context) ([]api.Session, error) {
	return m.list(ctx, true)
}

func (m *Manager) list(ctx context.Context, agentsOnly bool) ([]api.Session, error) {
	over, err := m.o.Store.Overlays()
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	hosted := make([]*Hosted, 0, len(m.hosted))
	for _, h := range m.hosted {
		hosted = append(hosted, h)
	}
	m.mu.Unlock()
	vis := m.visibility()
	out := make([]api.Session, 0, len(hosted))
	seen := map[string]bool{}
	// One started for another Iridium's channel (HeldPeer) and in no channel here is no row
	// here: the channel it works in is that Iridium's (docs/link.md "会话接口"). A session of this
	// node's own (HeldOwn) stays listed here even when it joins a peer's channel.
	remoteHeld := m.remoteHeld.Load()
	var remoteOnly map[string]bool
	if !agentsOnly && remoteHeld != nil {
		remoteOnly = (*remoteHeld)()
	}
	held := map[string]bool{}
	if !agentsOnly && remoteHeld == nil {
		heldRows, _ := m.o.Store.KeptUnder(HeldKey)
		for k, v := range heldRows {
			if id, _, ok := ParseHeldKey(k); ok {
				if forPeer, vok := ParseHeldValue(v); vok && forPeer {
					held[id] = true
				}
			}
		}
	}
	chanOf := m.chanOf.Load()
	for _, h := range hosted {
		as := h.discoveredAs()
		if !agentsOnly && remoteOnly[h.id] {
			continue
		}
		if held[h.id] {
			var in []string
			if chanOf != nil {
				_, in = (*chanOf)(h.id)
			}
			if len(in) == 0 {
				seen[h.id], seen[as] = true, true
				continue
			}
		}
		out = append(out, h.summary(over[h.id], !h.shownIn(vis)))
		seen[h.id], seen[as] = true, true
	}
	// And the channels (SetChannels).
	if !agentsOnly {
		for _, s := range m.channels(over) {
			if !seen[s.ID] {
				o := over[s.ID]
				s.Name, s.Pinned, s.Workspace, s.Color, s.Order = o.Name, o.Pinned, o.Workspace, api.Color(o.Color), o.Order
				s.Archived = !vis.Shown(string(s.Agent), s.ID)
				m.parentOf(&s)
				s.Own = ownOf(s, o)
				out = append(out, s)
			}
		}
	}
	if agentsOnly {
		for i := range out {
			m.markGone(&out[i], false)
		}
		return out, nil
	}
	work := m.working.Load()
	for i := range out {
		m.channelLast(&out[i])
		if work != nil && out[i].Status != api.StatusIdle {
			out[i].WorkChannel = (*work)(out[i].ID)
		}
	}
	// Those whose folder is gone, archived for it (gone.go).
	m.markGoneList(out)
	slices.SortFunc(out, listOrder)
	m.markChannels(out)
	// Who opened each (store "openers"): none recorded, none said.
	if openers, err := m.o.Store.Openers(); err == nil {
		for i := range out {
			out[i].Opener = openers[out[i].ID]
		}
	}
	return out, nil
}

// listOrder is the list's order: pinned first, then by sortKey, newest first; sessions alike in
// both by id. Without the last, those alike (a parent's subagents, sessions of one moment) came in
// the order of a map's walk, a new one each time: the list was another and sent to every page
// again some times a second, half a megabyte each (otae-c, 2026-11-19: a long channel stalled
// for a quarter of a second each time).
func listOrder(a, b api.Session) int {
	if a.Pinned != b.Pinned {
		if a.Pinned {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(sortKey(b), sortKey(a)); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

// sortKey is what a session is sorted by in the list: where it was dragged to, else when it
// last worked.
func sortKey(s api.Session) float64 {
	if s.Order != 0 {
		return s.Order
	}
	return float64(s.UpdatedAt)
}

// State is the open session's carried state.
func (m *Manager) State(id string) (*api.SessionState, error) {
	m.TouchFolder(m.ctx, id)
	h, err := m.get(id)
	if err != nil {
		st, err := m.foreignState(id, nil)
		if err == nil {
			if st.Computer == "" {
				m.warmModels(st.Agent)
			}
		}
		return st, err
	}
	if h.meta.Machine == "" {
		m.warmModels(h.meta.Agent)
	}
	s := h.state(m.o.Store.Overlay(id), !h.shown())
	return &s, nil
}

// End is how far session id's record goes now, read now: State's End is as far as it was last
// looked at (a live agent's now and then, Options.ReadEvery), behind what its agent wrote since.
// No record yet: 0.
func (m *Manager) End(id string) (int64, error) {
	f, err := m.readable(id)
	if err != nil || f == nil {
		return 0, err
	}
	return f.Size()
}

// Messages is a page of the session's transcript: the latest (before and after < 0), the one
// before an offset, or what came after one; its blocks carry the files they name (SetAnnotate),
// for every reader of it: a page, a channel taking in what the agent said.
func (m *Manager) Messages(id string, before, after int64) (api.MessagePage, error) {
	p, err := m.Raw(id, before, after)
	if a := m.annotate.Load(); err == nil && a != nil {
		(*a)(id, "", p.Blocks)
	}
	return p, err
}

// Raw is Messages without the files the blocks name: what the files service reads to find them.
func (m *Manager) Raw(id string, before, after int64) (api.MessagePage, error) {
	if h, err := m.get(id); err == nil {
		h.readOpened()
	}
	f, err := m.readable(id)
	if err != nil {
		return api.MessagePage{}, err
	}
	if f == nil {
		return api.MessagePage{Blocks: []api.Block{}}, nil
	}
	switch {
	case after >= 0:
		return f.After(after)
	case before >= 0:
		return f.Before(before)
	}
	return f.Latest()
}

// Full is the whole text of the block at at.
func (m *Manager) Full(id, at string) (string, error) {
	f, err := m.readable(id)
	if err != nil {
		return "", err
	}
	if f == nil {
		return "", ErrNotFound
	}
	return f.Full(at)
}

// The list as the pages carry it (kumo, 2026-12-18): in two, the sessions archived apart. They
// are most of it (1 567 of 2 336 on the main instance) and seldom change, and a state is sent
// whole as it changes: the whole list again at each line an agent wrote. "list" stays whole, for
// what reads it here.
const (
	LiveKey     = "live"
	ArchivedKey = "archived"
)

// SplitArchived is l in two: those not archived, those archived, each in its order.
func SplitArchived(l []api.Session) (live, archived []api.Session) {
	live, archived = make([]api.Session, 0, len(l)), []api.Session{}
	for _, s := range l {
		if s.Archived {
			archived = append(archived, s)
		} else {
			live = append(live, s)
		}
	}
	return live, archived
}

// provide makes a state the hub has not been given yet.
func (m *Manager) provide(key string) (any, bool) {
	switch {
	case key == "list", key == LiveKey, key == ArchivedKey:
		l, err := m.List(m.ctx)
		if err != nil {
			return nil, false
		}
		live, archived := SplitArchived(l)
		return map[string][]api.Session{"list": l, LiveKey: live, ArchivedKey: archived}[key], true
	case strings.HasPrefix(key, "session:"):
		s, err := m.State(strings.TrimPrefix(key, "session:"))
		if err != nil {
			return nil, true
		}
		return s, true
	case strings.HasPrefix(key, "context:"):
		c, err := m.Context(strings.TrimPrefix(key, "context:"))
		if err != nil || c == nil {
			return nil, true
		}
		return c, true
	}
	return nil, false
}

// PublishList sends every stream the list again (a chat moved to another session). It does not
// wait for it: SettleList does.
func (m *Manager) PublishList() { m.publishList() }

// PublishListNow publishes the session list immediately, bypassing any remaining listGap sleep.
func (m *Manager) PublishListNow() {
	m.listMu.Lock()
	m.listAsked++
	m.listUrgent = true
	if m.listWake != nil {
		select {
		case m.listWake <- struct{}{}:
		default:
		}
	}
	if m.listRunning || m.listHeld || !m.addWG(1) {
		m.listMu.Unlock()
		return
	}
	m.listRunning = true
	m.listMu.Unlock()
	go m.buildLists()
}

// PublishHosted sends fresh snapshots for the hosted sessions and settles the list after the
// server installs its state callbacks. It does not refresh transcripts found by discovery.
func (m *Manager) PublishHosted() {
	for _, h := range m.all() {
		h.publish()
	}
	m.PublishList()
	m.SettleList()
}

// listGap is the least time between two builds of the list: what changes meanwhile (another
// channel's words, half a second apart) is built once after it, not once each.
var listGap = 150 * time.Millisecond

// publishList asks for the session list to be built and published again, and returns at once:
// one goroutine builds it, so a slower earlier build cannot overwrite a newer list in the hub,
// and what was asked meanwhile is one build after it. The caller (a request making a channel, a
// session's output loop) does not wait for a build, nor become the one that builds while others
// keep asking (12.9 s for a channel to open beside one with words coming, 2026-12-05; an agent's
// words and turn ends held for minutes, 2026-12-06).
func (m *Manager) publishList() {
	m.listMu.Lock()
	defer m.listMu.Unlock()
	m.listAsked++
	if m.listRunning || m.listHeld || !m.addWG(1) {
		return
	}
	m.listRunning = true
	go m.buildLists()
}

// buildLists builds the list while it is asked for, at most once each listGap.
func (m *Manager) buildLists() {
	defer m.wg.Done()
	m.listMu.Lock()
	for m.listBuilt < m.listAsked && m.ctx.Err() == nil {
		if !m.listUrgent {
			if wait := listGap - time.Since(m.listEnded); wait > 0 {
				m.listMu.Unlock()
				timer := time.NewTimer(wait)
				select {
				case <-m.ctx.Done():
					timer.Stop()
				case <-m.listWake:
					timer.Stop()
				case <-timer.C:
				}
				m.listMu.Lock()
				continue
			}
		}
		m.listUrgent = false
		asked := m.listAsked
		m.listMu.Unlock()
		l, err := m.List(m.ctx)
		if err != nil {
			if m.ctx.Err() == nil {
				m.o.Logf("session: list: %v", err)
			}
		} else {
			m.listed.Store(&l)
			m.o.Hub.Set("list", l)
			live, archived := SplitArchived(l)
			m.o.Hub.Set(LiveKey, live)
			m.o.Hub.Set(ArchivedKey, archived) // the same bytes as before: not sent again
		}
		m.listMu.Lock()
		m.listBuilt, m.listEnded = asked, time.Now()
		m.listCond.Broadcast()
	}
	m.listRunning = false
	m.listCond.Broadcast()
	m.listMu.Unlock()
}

// Listed is the list as it was last published (nil before the first): what each row of it says
// without a session's state made for it, a moment old.
func (m *Manager) Listed() []api.Session {
	if l := m.listed.Load(); l != nil {
		return *l
	}
	return nil
}

// holdList keeps the list from being built till releaseList: what is asked meanwhile is one
// build after.
func (m *Manager) holdList() {
	m.listMu.Lock()
	m.listHeld = true
	m.listMu.Unlock()
}

func (m *Manager) releaseList() {
	m.listMu.Lock()
	m.listHeld = false
	m.listMu.Unlock()
	m.publishList()
}

// endedBefore: h, taken up, had ended before this daemon: read after it serves, or as its record
// is opened (readOpened).
func (m *Manager) endedBefore(h *Hosted) {
	h.unread.Store(true)
	m.mu.Lock()
	m.ended0 = append(m.ended0, h)
	m.mu.Unlock()
}

// readEnded reads the records of the sessions that had ended before this daemon (endedBefore),
// once it serves (Options.Serving), the list built once after them all: 600 records read, and the
// list built after each, were most of a minute before the daemon served (2026-12-05). Those a call
// is still open of come first, not waiting for that: a reply cut short (the computer restarted) is
// said, and gone on with, once its record is read (NoticeCaught), and a message sent to it before
// that would have it at work, its reply missed.
func (m *Manager) readEnded() {
	defer m.wg.Done()
	m.mu.Lock()
	hs := m.ended0
	m.ended0 = nil
	m.mu.Unlock()
	if m.o.Serving != nil {
		calls, err := m.o.Store.OpenCalls()
		if err != nil {
			m.o.Logf("session: the open calls: %v", err)
		}
		var called, rest []*Hosted
		for _, h := range hs {
			if slices.ContainsFunc(calls, func(c store.Call) bool { return c.Session == h.id }) {
				called = append(called, h)
			} else {
				rest = append(rest, h)
			}
		}
		m.readEach(called, "with a call open", false)
		select {
		case <-m.o.Serving:
		case <-m.ctx.Done():
			return
		}
		hs = rest
	}
	m.readEach(hs, "once serving", m.o.Serving != nil)
	m.publishList()
}

// readEach reads each of hs's records that changed as readEnded does, till the daemon goes; which
// says in the log which of them these are. yield: after each, what is asked of the daemon
// meanwhile goes first (yieldRead).
func (m *Manager) readEach(hs []*Hosted, which string, yield bool) {
	began, n := time.Now(), 0
	for _, h := range hs {
		if m.ctx.Err() != nil {
			return
		}
		if m.o.beforeEndedRead != nil {
			m.o.beforeEndedRead(h)
		}
		at := time.Now()
		read := h.readEndedBefore()
		if read {
			n++
		}
		h.caught.Store(true)
		h.notifyCaught()
		if read && yield {
			m.yieldRead(time.Since(at))
		}
	}
	if len(hs) > 0 {
		m.o.Logf("session: read the records of %d of %d ended sessions %s in %s, the others unchanged", n, len(hs), which, time.Since(began).Round(time.Millisecond))
	}
}

// yieldRead waits after a record read in took, before the next: as long again, so that they take
// half a processor at the most, then while the database's connections are in demand; half a second
// in all at the most, so that they are all read in the end on a machine that stays busy.
func (m *Manager) yieldRead(took time.Duration) {
	const look, most = 25 * time.Millisecond, 500 * time.Millisecond
	until := time.Now().Add(most)
	waits := m.o.Store.Conns().Waits
	for wait := min(took, most); ; wait = look {
		select {
		case <-time.After(wait):
		case <-m.ctx.Done():
			return
		}
		c := m.o.Store.Conns()
		if c.InUse <= c.Max/4 && c.Waits == waits || !time.Now().Before(until) {
			return
		}
		waits = c.Waits
	}
}

// SettleList waits till the list published answers every ask made before it was called (or the
// manager is closed).
func (m *Manager) SettleList() {
	m.listMu.Lock()
	defer m.listMu.Unlock()
	want := m.listAsked
	for m.listBuilt < want && m.listRunning {
		m.listCond.Wait()
	}
}

// reap stops agents idle for longer than their session's idle reap, or the config's: no turn,
// no ask, no background task.
func (m *Manager) reap() {
	defer m.wg.Done()
	t := time.NewTicker(m.o.ReapEvery)
	defer t.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
		}
		m.reapOnce()
	}
}

// reapOnce is one look of reap at every hosted session.
func (m *Manager) reapOnce() {
	m.sweepShells()
	m.mu.Lock()
	hosted := make([]*Hosted, 0, len(m.hosted))
	for _, h := range m.hosted {
		hosted = append(hosted, h)
	}
	m.mu.Unlock()
	now := time.Now()
	for _, h := range hosted {
		if !h.isLive() {
			h.trimRecord(now)
			h.trimOutLog(now)
			continue
		}
		after := m.tuned().IdleReap
		if st, err := m.o.Store.Settings(h.id); err == nil && st.IdleReap != nil {
			after = *st.IdleReap
		}
		// One asked to stop already (here, or by a person) is not asked again each time: it is
		// pressed (killed, then taken as ended), each said once.
		if h.stopPending() {
			h.pressStop(m.ctx)
			continue
		}
		if h.toolsStale() {
			m.o.Logf("session %s: agent tools outdated, stopping idle process to refresh on next turn", h.id)
			if err := h.stop(m.ctx); err != nil {
				m.o.Logf("session %s: %v", h.id, err)
			}
			continue
		}
		if idle, since := h.idleSince(); after > 0 && idle && time.Since(since) > after {
			m.o.Logf("session %s: idle since %s, stopping its agent", h.id, since.Format(time.TimeOnly))
			if err := h.stop(m.ctx); err != nil {
				m.o.Logf("session %s: %v", h.id, err)
			}
		}
	}
}

// ErrNotInstalled: a new session's agent program is not there.
var ErrNotInstalled = harness.ErrNotInstalled

// program is the program agent a runs: the config's, else its own name.
func (m *Manager) program(a api.Agent) string {
	return cmp.Or(m.o.Config.Programs[string(a)], string(a))
}

func (m *Manager) hasProgram(a api.Agent) bool {
	_, err := agent.LookPath(m.program(a), m.agentEnv())
	return err == nil
}

// Missing: agent a's program is not on the agents' PATH, nor provided here otherwise.
func (m *Manager) Missing(a api.Agent) bool {
	if m.hasProgram(a) {
		return false
	}
	p, ok := channelOf[harness.Provider](m, a)
	return !ok || !p.ProvidedHere()
}

// agentEnv is what agents start from: the daemon's environment, with the config's PATH and,
// where the config moves Claude's directory, CLAUDE_CONFIG_DIR. The driver drops what a parent
// session hands down.
func (m *Manager) agentEnv() []string {
	env := os.Environ()
	if p := m.o.Config.Path; p != "" {
		env = agent.SetEnv(env, "PATH", p)
	} else {
		env = agent.SetEnv(env, "PATH", withHomeBin(agent.GetEnv(env, "PATH")))
	}
	if root := m.StorageLocations().GoCache; root != "" {
		tmp := filepath.Join(root, "tmp")
		_ = os.MkdirAll(tmp, 0o700)
		env = agent.SetEnv(env, "GOCACHE", filepath.Join(root, "build"))
		env = agent.SetEnv(env, "GOMODCACHE", filepath.Join(root, "modules"))
		env = agent.SetEnv(env, "GOTMPDIR", tmp)
	}
	if m.o.Config.ClaudeHome != "" {
		env = agent.SetEnv(env, "CLAUDE_CONFIG_DIR", m.o.Config.ClaudeHome)
	}
	return env
}

// withHomeBin is path with ~/.local/bin after it, where Claude Code's own installer (and pipx,
// uv) put the agents, when that folder is there and path lacks it: a service installed over ssh
// or by su keeps a PATH without it (the test instance, 2026-12-07: Claude not found).
func withHomeBin(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || runtime.GOOS == "windows" {
		return path
	}
	bin := filepath.Join(home, ".local", "bin")
	if st, err := os.Stat(bin); err != nil || !st.IsDir() || slices.Contains(filepath.SplitList(path), bin) {
		return path
	}
	if path == "" {
		return bin
	}
	return path + string(filepath.ListSeparator) + bin
}

// ShellEnv is what a command line at Iridium's own computer starts from: as its agents.
func (m *Manager) ShellEnv() []string { return m.agentEnv() }

// GithubEnv adds git's credential helper and Iridium's gh shim to env (githubEnv).
func (m *Manager) GithubEnv(env []string) []string { return m.githubEnv(env) }

// githubEnv is env with GitHub as the turn's person (ghenv): git's helper, Iridium's gh, and
// beside it ir, this binary: first on the agents' PATH, whatever the PATH it was started with
// (an Iridium run as root in a container, its binary in a folder of its own: agents wrote
// export PATH=… before each ir, kumo 2026-12-16). Only from the iridium binary itself, named
// iridium or ir (a test's binary is no ir).
func (m *Manager) githubEnv(env []string) []string {
	m.ghOnce.Do(func() {
		exe, err := os.Executable()
		if err != nil {
			return
		}
		if b := strings.TrimSuffix(strings.ToLower(filepath.Base(exe)), ".exe"); b != "ir" && !strings.HasPrefix(b, "iridium") {
			return
		}
		m.ghExe = exe
		if dir := filepath.Join(m.o.Config.StatePath(), "bin"); ghenv.Shim(dir, exe) {
			linkTo(filepath.Join(dir, "ir"), exe)
			m.ghShim = dir
		}
	})
	return ghenv.Env(env, m.ghExe, m.ghShim)
}

// linkTo makes p a link to exe, unless it is one already.
func linkTo(p, exe string) bool {
	if cur, err := os.Readlink(p); err == nil && cur == exe {
		return true
	}
	_ = os.Remove(p)
	return os.Symlink(exe, p) == nil
}

// caps is what the session's driver can do (agents.CapsOf).
func (h *Hosted) caps() agent.Caps { return agents.CapsOf(h.meta.Agent) }

func (m *Manager) newDriver(a api.Agent, session string, emit func(agent.Event)) agent.Driver {
	return agents.NewDriver(a, session, emit, m.o.Logf)
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	// A name of its own: two writers of one file must not share a temporary file.
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	return os.Rename(f.Name(), path)
}

// NewInputID is an input id for a sender that chose none (SendAs).
func NewInputID() string { return newUUID() }

// NewChannelID is a new id for a channel: as a session's.
func NewChannelID() string { return newUUID() }

// SourceTag is the name the agent sees a message from `from` under (Send's "[name] ").
func (m *Manager) SourceTag(from string) string {
	_, tag, _, _ := m.source(from)
	return tag
}
