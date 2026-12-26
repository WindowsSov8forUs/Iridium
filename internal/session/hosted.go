package session

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/axnotice"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/harness"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/storage"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// Files the daemon keeps in a hold directory beside the holder's.
const (
	fileMeta   = "session.json"     // meta: what the session is
	fileProc   = "proc.json"        // procMeta: the agent process last started
	filePrompt = "system-prompt.md" // appended to the agent's system prompt
	fileStop   = "stop"             // the daemon asked the agent to stop: its exit is no crash
	fileSeen   = "seen.json"        // seenMeta: how far the daemon had read the agent's output
	fileSaid   = "said.json"        // saidMeta: its title and last words, as its record said them
)

type meta struct {
	// Pi writes records under the directory where the conversation began.
	PiDir   string    `json:"piDir,omitempty"`
	ID      string    `json:"id"`
	Agent   api.Agent `json:"agent"`
	Cwd     string    `json:"cwd"`
	Created int64     `json:"created"`
	Model   string    `json:"model,omitempty"`
	Mode    string    `json:"mode,omitempty"`
	// AgentID: the agent's own id for the session, where the agent makes it (Codex's thread).
	AgentID string `json:"agentId,omitempty"`
	// Launcher: the session that opened it (ir new from inside one), by Iridium's id.
	Launcher string `json:"launcher,omitempty"`
	// Machine: the executor it runs at, by terminal ID (docs/exec.md); "": here. Cwd is its path there.
	Machine string `json:"machine,omitempty"`
}

// agentID is the id the agent's records name the session by.
func (mt meta) agentID() string {
	if info, ok := agents.Get(mt.Agent); ok && info.OwnID {
		return mt.AgentID
	}
	return mt.ID
}

// findTranscript is the session's transcript file, "" if the agent wrote none yet.
func (h *Hosted) findTranscript() (string, error) {
	h.mu.Lock()
	mt := h.meta
	h.mu.Unlock()
	info, ok := agents.Get(mt.Agent)
	if !ok {
		return "", fmt.Errorf("no agent %s", mt.Agent)
	}
	where := agents.Where{ID: mt.agentID(), Cwd: cmp.Or(mt.PiDir, mt.Cwd), Env: h.m.agentEnv(), ClaudeHome: h.m.o.Config.ClaudeDir(), Record: filepath.Join(h.dir, transcript.OwnFile)}
	if info.OwnRecord {
		return info.Find(where) // here, wherever the agent runs
	}
	if mt.Machine != "" {
		return h.mirroredTranscript(), nil // ran at another computer: what was mirrored of it
	}
	return info.Find(where)
}

// seenMeta: the daemon had read process Proc's output up to Offset in out.log. What comes after
// it a daemon taken up there has not seen: it is handled as it comes, not replayed.
type seenMeta struct {
	Proc       int   `json:"proc"`
	Offset     int64 `json:"offset"`
	LastActive int64 `json:"lastActive,omitempty"`
	// Parts: that daemon counted a turn's use as it went (agent.TurnUsage.Part), not at its end
	// alone: what the running turn used up to Offset is counted.
	Parts bool `json:"parts,omitempty"`
}

// procMeta: proc goes up by one each start; outStart is where its output begins in out.log.
// Via names the local executor (remote.Hub machine ID) when a session on this computer runs
// through a local host process rather than the OS launcher directly.
type procMeta struct {
	Proc     int    `json:"proc"`
	OutStart int64  `json:"outStart"`
	InStart  int64  `json:"inStart,omitempty"`
	Started  int64  `json:"started"`
	Via      string `json:"via,omitempty"`
	Tools    string `json:"tools,omitempty"`
	// Opening: an agent that makes its session's id (agents.Info.OwnID) has not opened the session
	// yet (its Hello). A daemon taking the process up cannot go on with the handshake: it starts
	// the agent again (adopt).
	Opening bool `json:"opening,omitempty"`
}

// Hosted is one session Iridium hosts.
type Hosted struct {
	m    *Manager
	meta meta
	id   string
	dir  string
	unit string
	drv  agent.Driver

	removed   atomic.Bool // retired by permanent deletion
	unread    atomic.Bool // found ended as this daemon began, its record not read yet (endedBefore)
	left      *left       // as the daemon before left it (left.go), till taken up (adopt)
	startMu   sync.Mutex  // one start at a time
	pubMu     sync.Mutex  // serializes state snapshot + hub.Set so older publishes cannot overwrite newer ones
	replaying atomic.Bool
	// caught: the driver caught up with what an earlier daemon saw (the replay is over): what
	procStarted int64
	// it says of the turn going on is so.
	caught atomic.Bool
	// shownMu: one at a time for what looks at the shown marker and then sets it (ended's note
	// of the size against a bringing back); hidSeq: up by one each time it is archived, so that
	// a showing asked before that (shownLater) is not done after it.
	shownMu sync.Mutex
	hidSeq  atomic.Int64
	// hidProc: the process archiving stopped, one just starting too (0: none): its turns, as it
	// ends, are not activity that brings it back; the turn it ran when archived may be told only
	// after (its output read behind its transcript).
	hidProc atomic.Int64
	// fed: where in out.log the line the driver is fed ends, for the record Iridium keeps itself
	// (agents.Info.OwnRecord); recorded: where its last line's output ended when this daemon
	// first wrote to it (-1: none yet; unknown until then): nothing up to there is written again.
	fed      atomic.Int64
	recMu    sync.Mutex
	via      atomic.Value // string: local executor machine ID for the active proc ("" = local OS launcher); read under h.mu too
	recorded *int64

	// keepParts: the daemon before counted no parts of a turn (seenMeta.Parts); parts: those of
	// the running turn, replayed, counted once caught up. Only the read loop touches them.
	keepParts bool
	parts     []agent.TurnUsage

	mu         sync.Mutex
	newSession bool // never started: its usage so far is nothing
	// unborn: its agent has no session of it yet (none on record at its last launch, no turn
	// since): its start keys are Iridium's to show, their pick (kept under pickKey) given at launch.
	unborn    bool
	pick      string
	in        *hold.Input
	proc      int
	procTools string
	live      bool
	starting  bool
	// exit: how the last process ended, as its holder said; nil if it did not, or while one starts or
	// runs. stopFile: fileStop was there then. ran: the model its last turn ran. For Manager.Left.
	exit       *hold.Exit
	stopFile   bool
	ran        string
	stopAsked  bool
	stopAt     time.Time // when a stop was first asked of this process; stopStep: how far it was pressed (reap)
	stopStep   int
	turn       agent.State // where the agent's turn is
	turnSince  time.Time   // when turn became what it is
	useAsked   time.Time   // when quotaLoop last asked it for its totals
	turnEnds   int         // turns this process ended (not replayed): an interrupt's watch tells its turn from the next
	asks       []api.Ask
	tasks      []api.Task
	model      string
	mode       string
	errText    string
	failed     string // why the driver gave the process up: the error once it has ended
	lastActive time.Time
	// shownAt is the list time. Giving an input also postpones idle reaping
	// (lastActive) but does not change the list time until its turn starts.
	shownAt  time.Time
	lastFrom string // who sent the last message: whose turn an agent's own turn is counted to
	// lastLogin: the login of lastFrom's it came from, if one said (store.Input.Login).
	lastLogin string
	lastVia   string // the session whose agent sent it, if one did
	// lastRead: lastFrom was read from the store, as a restart left it unknown (restoreLastLocked).
	lastRead  bool
	compact   bool   // the last message was /compact: the compaction that follows was asked for
	turnFrom  string // who began the running turn
	turnLogin string // the login of turnFrom's that began it, if one said
	turnInput string // the input that began it ("" none: its agent's own): the channel it is for (Options.For)
	turnVia   string // the session whose agent began it, if one did
	// goesOn: the channel its last turn ended in with <iridium:working/>, its own work going on
	// past it (api.Session.Background); "" none (Manager.GoesOn).
	goesOn string
	// selfTurn: the running turn its agent began itself, no ended task's said whose yet (payer.go).
	selfTurn bool
	// taskFrom: by background task, whose turn it began in; taskEnded, whose the task that ended
	// last was, till a turn takes it (payer.go).
	taskFrom  map[string]source
	taskEnded *source
	// counts is what waits to be written of its use, in order; the first is being written (count).
	countMu sync.Mutex
	counts  []func()
	draftN  int
	// thinkN counts the stretches of thought told as drafts (api.DraftEvent Thinking); thinking:
	// one goes on now, begun at thinkAt (ms).
	thinkN     int
	thinking   bool
	thinkAt    int64
	toolDraft  string        // the tool call draft draftN is being written as, if one is
	toolName   string        // its tool's name
	ready      chan struct{} // closed once the process said its use so far (attached)
	file       *transcript.File
	recordUsed time.Time // last transcript access, independent of sidebar and agent activity
	end        int64
	hasUserAt  bool
	lastUserAt int64
	// mirroredAt: when the transcript's mirror was last brought up to date (remote.go).
	mirroredAt time.Time
	said       cached

	qmu     sync.Mutex   // one queue decision or release at a time; before mu
	queue   []api.Queued // under mu
	qimages map[string][]agent.Image

	modelWait  string // Pick is pending while Model still describes the running agent.
	restartDue bool   // restart the agent at the turn's end, for its new mode
	restarting bool   // stopped to start again: no pause, no crash
	// quiet: this start is a restart for a setting (model, effort, mode, preset), shown idle, not
	// starting: nothing was sent (the user, 2026-11-06). quietNext: the next start is one.
	quiet, quietNext bool
	// clearedTo: its agent cleared itself and went on as this conversation (clearedInside);
	// next: the session it goes on in, once taken up, for the open page to follow.
	clearedTo, next string

	effort    string
	preset    string // the agent preset set for it (dsh); "": the agent's default
	effortNow string // the level the agent says it runs at
	// effortPick: a level a person picked (Create's, SetEffort's), kept as the model's it runs
	// (EffortKey) once that is known; the level the agent says it runs at is never kept.
	effortPick  string
	ultracode   *bool         // set for it (Claude); nil: never set
	applied     agent.Applied // what the process said it applies, last read; none once it ends
	appliedRead bool          // the process answered get_settings, Known or not (none: ultracode cannot be had)
	setMu       sync.Mutex    // one effort or ultracode change at a time: each writes back the other
	models      []agent.Model
	// modelsAt, modelsMark: when the process said them (its Hello), and its agent's login mark as
	// it was launched (launchMark); zero and "" for one taken up as the daemon started.
	modelsAt      time.Time
	modelsMark    string
	launchMark    string
	commands      []agent.Command
	account, plan string
	rules         []store.AllowRule
	rel           *released // manual mode for a while (release.go)
	turnAt        time.Time // when the running or last turn began
	turnFailed    string    // why this turn failed, as its agent said (agent.TurnFailed); "" it did not
	deniedTold    bool      // this turn's agent was told a denied step may be confirmed (assemble.AutoDenied)
	// internalIDs and internalTexts track mid-turn internal injections (SendIfRunning: tool images,
	// auto-denied hints) so their user blocks do not emit NoticeUserRecorded and split the channel's
	// work carrier as if a human had interjected mid-turn.
	internalIDs   map[string]struct{}
	internalTexts map[string]int

	hadTurn      bool // the agent has the running turn: its end is told when the process ends
	turnSeen     bool // a turn began since this process started
	awaitingTurn bool // a prompt was sent while Idle on a !MidTurnInput driver; awaiting non-Idle/end

	// idleSaid: its launcher was last told the agent idles between turns (tellIdle), since
	// idleAt; givenAt: when it was last given a message (writeLine).
	idleSaid        bool
	idleAt, givenAt time.Time

	// endUntold: the agent went idle, the end of its turn not yet told (its TurnEnd is the next
	// event). heldTaken: inputs given meanwhile, which that turn never took: told taken
	// (NoticeTaken) after its end, as the turn they begin is the next (a channel's message given
	// then had its call closed by the end before, its answer said nowhere). untaken: inputs given
	// since the last turn's end that the agent has not said it took (Taken, or the turn it began):
	// as a turn ends, the next turn's too. The driver's own list (TurnEnd.Queued) is of when the
	// turn ended, not of when that is heard here: one given in between is on neither. noteMu: an
	// input told taken and the events' notices, one at a time, in the order they are made.
	endUntold bool
	heldTaken []string
	untaken   []string
	noteMu    sync.Mutex

	ctxSum   *api.ContextSummary
	tokens   api.InputTokens // the input its recorded turns read (store.SessionInput)
	ctxAsked time.Time       // when the context was last asked for: within a turn, at most every ctxEvery
	tail     *api.BlockTail
	tailFrom int64
	tailAt   time.Time
	lamp     api.Status // the status last told to the watchers
	modelWas string     // the model (else the one picked) last told to the watchers
}

// cached is what was read of the transcript at a size.
type cached struct {
	size  int64
	title string
	last  *api.LastSaid
}

// ranAs: model, as a session names it, is what it ran as last: none named, the default, or a
// family of which last is one (Claude's "opus": "claude-opus-5-5"; "opus[1m]" too).
func ranAs(model, last string) bool {
	if model == "" || model == "default" || model == last {
		return true
	}
	family, _, _ := strings.Cut(strings.ToLower(model), "[")
	return !strings.ContainsAny(family, "-/.") && slices.Contains(strings.FieldsFunc(strings.ToLower(last), func(r rune) bool { return r == '-' || r == '/' || r == '.' }), family)
}

func (m *Manager) newHosted(mt meta) *Hosted {
	h := m.bareHosted(mt)
	h.loadQueue()
	h.setStored(h.readStored())
	return h
}

// leftHosted is newHosted for a session the daemon before left (Options.Left): nothing is read.
func (m *Manager) leftHosted(l *left) *Hosted {
	h := m.bareHosted(l.Meta)
	h.left = l
	h.setStored(l.Stored)
	return h
}

func (m *Manager) bareHosted(mt meta) *Hosted {
	h := &Hosted{m: m, meta: mt, id: mt.ID, dir: filepath.Join(m.holdRoot(), mt.ID), unit: m.o.UnitPrefix + mt.ID, model: mt.Model, mode: mt.Mode, lastActive: time.UnixMilli(mt.Created), shownAt: time.UnixMilli(mt.Created), turn: agent.Idle}
	h.drv = m.newDriver(mt.Agent, mt.ID, h.onEvent)
	h.qimages = map[string][]agent.Image{}
	return h
}

func (h *Hosted) readStored() stored {
	var s stored
	db := h.m.o.Store
	s.Settings, _ = db.Settings(h.id)
	s.Ran = db.LastModel(h.id)
	s.Rules, _ = db.Rules(h.id)
	s.Pick = db.Kept(pickKey(h.id))
	if c := h.savedContext(); c != nil {
		s.Context = &api.ContextSummary{Used: c.Used, Max: c.Max, At: c.At}
	}
	if in, cr, cw, err := db.SessionInput(h.id); err == nil {
		s.Tokens = api.InputTokens{Input: in, CacheRead: cr, CacheWrite: cw}
	}
	return s
}

func (h *Hosted) setStored(s stored) {
	st := s.Settings
	h.effort, h.ultracode, h.preset = st.Effort, st.Ultracode, st.Preset
	h.meta.Model = cmp.Or(st.Model, h.meta.Model)
	h.meta.Mode = cmp.Or(st.Mode, h.meta.Mode)
	h.model, h.mode = h.meta.Model, h.meta.Mode
	// One that names no model, or a family of them (Claude's opus): the one it last ran (its
	// usage), not nothing or the family's name until it runs again (its name, its model's face;
	// the user, 2026-11-16: a group's Claude, and sessions of opus, showed the logo).
	if s.Ran != "" && ranAs(h.model, s.Ran) {
		h.model = s.Ran
	}
	h.ran, h.rules, h.pick, h.ctxSum, h.tokens = s.Ran, s.Rules, s.Pick, s.Context, s.Tokens
}

func (h *Hosted) logf(format string, a ...any) {
	h.m.o.Logf("session %s: "+format, append([]any{h.id}, a...)...)
}

func (h *Hosted) isLive() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.live
}

// SetCwd changes the next launch and the session facts used by the next input.
// Serialize with launch so its prompt and process always use the same directory.
func (m *Manager) SetCwd(ctx context.Context, id, cwd string) error {
	h, err := m.settable(ctx, id)
	if err != nil {
		return err
	}
	h.startMu.Lock()
	defer h.startMu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	mt := h.meta
	if mt.Machine != "" {
		return ErrOtherComputer
	}
	if mt.Cwd == cwd {
		return nil
	}
	if mt.Agent == api.AgentPi && mt.PiDir == "" {
		file, err := transcript.FindPi(transcript.PiSessions(m.agentEnv(), mt.Cwd), mt.ID)
		if err != nil {
			return err
		}
		if file != "" || h.live {
			mt.PiDir = mt.Cwd
		}
	}
	mt.Cwd = cwd
	if err := writeJSON(filepath.Join(h.dir, fileMeta), mt); err != nil {
		return err
	}
	h.meta.Cwd, h.meta.PiDir = cwd, mt.PiDir
	return nil
}

// firstStart makes the session available during launch. Keep a concurrent send
// from starting it again between a failed launch and its removal.
func (h *Hosted) firstStart(ctx context.Context) error {
	h.startMu.Lock()
	defer h.startMu.Unlock()
	m := h.m
	m.mu.Lock()
	m.hosted[h.id] = h
	m.mu.Unlock()
	if err := h.startLocked(ctx, h.archives()); err != nil && err != errHidden {
		// AgentRows can already list this ID. Serialize retirement with
		// restore's removed check and ShowAll before create hides the name.
		h.shownMu.Lock()
		h.pubMu.Lock()
		h.retireLocked()
		if h.dir == filepath.Join(m.holdRoot(), h.id) {
			if unlock, ok := tryHoldDirLock(h.dir); ok {
				unlock()
				_ = os.RemoveAll(h.dir)
			}
		}
		h.pubMu.Unlock()
		h.shownMu.Unlock()
		m.publishList()
		return err
	}
	return nil
}

// retireLocked removes a failed or purged session from the manager and its
// published states. The caller holds startMu, shownMu and pubMu, in that order.
func (h *Hosted) retireLocked() {
	h.removed.Store(true)
	h.hidSeq.Add(1)
	m := h.m
	m.mu.Lock()
	delete(m.hosted, h.id)
	m.mu.Unlock()
	for _, id := range h.keys() {
		m.o.Hub.Delete("session:" + id)
		m.o.Hub.Delete("context:" + id)
	}
}

// start starts the session's agent unless it runs: through a holder in its own unit, resuming
// the session if the agent has it on record. One asked to stop is not running: the next starts
// once it has ended. asked: hidSeq as what it starts for was asked; archived since, it is stopped
// as it is up (stopHidden): errHidden, and what it was started for is not given.
func (h *Hosted) start(ctx context.Context, asked int64) error {
	h.startMu.Lock()
	defer h.startMu.Unlock()
	return h.startLocked(ctx, asked)
}

func (h *Hosted) startLocked(ctx context.Context, asked int64) error {
	if h.removed.Load() {
		return ErrNotFound
	}
	if _, locked := h.m.maintaining.Load(h.meta.Agent); locked && h.meta.Machine == "" {
		return errMaintaining
	}
	if err := h.stopped(ctx); err != nil {
		return err
	}
	h.mu.Lock()
	if h.live {
		h.mu.Unlock()
		return nil
	}
	h.starting, h.errText = true, ""
	h.quiet, h.quietNext = h.quietNext, false
	h.next = "" // its own conversation again, resumed
	h.exit = nil
	h.proc++
	proc := h.proc
	h.mu.Unlock()
	h.publish()
	err := h.launch(ctx, proc)
	if err != nil {
		h.mu.Lock()
		h.starting, h.errText = false, err.Error()
		h.mu.Unlock()
		h.publish()
		return err
	}
	if h.stopHidden(ctx, asked, proc) {
		return errHidden
	}
	return nil
}

func (h *Hosted) launch(ctx context.Context, proc int) error {
	m := h.m
	if h.meta.Machine != "" {
		return ErrOtherComputer
	}
	// Its folder gone (deleted, moved): no agent there; the row goes to the archive for it.
	if err := m.goneAtStart(h.meta.Cwd); err != nil {
		return err
	}
	// The login it starts with: the models it says are that one's.
	mark := m.LoginMark(h.meta.Agent)
	h.mu.Lock()
	h.launchMark = mark
	h.mu.Unlock()
	// Determine if a local session should run via a local executor (e.g. an in-process host
	// connected over loopback WS) before checking/starting the holder unit.
	via := ""
	if m.o.Remote != nil {
		if lh, ok := channelOf[harness.LocalHost](m, h.meta.Agent); ok {
			id, err := lh.LocalExecutor(ctx, h.ref())
			if err == nil {
				via = id
			} else {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if !m.hasProgram(h.meta.Agent) {
					return err
				}
				h.logf("local executor failed: %v. Using %s", err, m.program(h.meta.Agent))
			}
		}
	}
	h.via.Store(via)
	// The last unit may still be ending (its ExecStopPost running): systemd takes no second one
	// of the name meanwhile.
	for i := 0; ; i++ {
		st, err := h.launcher().State(ctx, h.unit)
		if err != nil {
			return err
		}
		if !st.Exists {
			break
		}
		if i == 100 {
			return fmt.Errorf("unit %s is still there", h.unit)
		}
		time.Sleep(100 * time.Millisecond)
	}
	found, err := h.findTranscript()
	if err != nil {
		return err
	}
	prompt := filepath.Join(h.dir, filePrompt)
	self := m.self(h.id)
	self.Session, self.Lang, self.Dir, self.Agent, self.Auto = h.id, m.tuned().Lang, h.meta.Cwd, string(h.meta.Agent), h.meta.Agent == api.AgentClaude
	if self.OS == "" && !self.Remote {
		self.OS = runtime.GOOS
	}
	system := assemble.System(self)
	if err := agent.WriteSystemPrompt(prompt, system); err != nil {
		return err
	}
	m.given(h.id, "", system)
	// An agent whose record Iridium keeps resumes the session it named (Started) whether or not
	// the record has it yet; where it has none (one taken up from the agent's store), the agent
	// gives the history again.
	resume, history := found != "", false
	if info, _ := agents.Get(h.meta.Agent); info.OwnRecord && h.meta.agentID() != "" {
		resume, history = true, found == ""
	}
	h.mu.Lock()
	o := agent.SpawnOptions{Persona: self.Persona != "", Session: h.id, Resume: resume, History: history, AgentSession: h.meta.agentID(), Cwd: h.meta.Cwd, Env: m.githubEnv(m.agentEnv()), Program: m.o.Config.Programs[string(h.meta.Agent)], SystemPromptFile: prompt,
		Model: h.meta.Model, Mode: cmp.Or(h.meta.Mode, m.defaultMode(h.meta.Agent)), Effort: h.effort, Ultracode: h.ultracode, Preset: h.preset}
	h.turnSeen = false
	h.unborn = !resume
	if h.unborn {
		o.Attach = h.launchPickLocked()
	}
	h.mu.Unlock()
	if via != "" {
		var err error
		if o.Env, err = h.issueLocalIRToken(o.Env); err != nil {
			return err
		}
	}
	if l, ok := channelOf[harness.Launcher](m, h.meta.Agent); ok {
		if err := l.Prepare(m.ctx, h.ref(), &o); err != nil {
			return err
		}
	}
	// An agent updating itself is gone for a few seconds: wait for it (Rhodium §4.2).
	var spec hold.Spec
	for wait := time.Now().Add(30 * time.Second); ; {
		spec, err = h.drv.Spawn(o)
		if !errors.Is(err, agent.ErrNoProgram) || time.Now().After(wait) {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		return err
	}
	spec.StopGraceMS = int(m.o.Config.StopGrace.D().Milliseconds())
	spec.Tmp = filepath.Join(m.tmpRoot(), tmpName(h.id))
	if found != "" && storage.Native(h.meta.Agent, h.discoveredAs(), found) {
		if unlock, ok := tryHoldDirLock(h.dir); ok {
			cleanStoppedHoldFiles(h.dir, true)
			unlock()
		}
	}
	tools := agents.ToolsHash(h.meta.Agent)
	info, _ := agents.Get(h.meta.Agent)
	var pm procMeta
	in, err := hold.Launch(ctx, hold.LaunchOptions{
		Launcher:    h.launcher(),
		Unit:        h.unit,
		Exe:         m.o.Exe,
		Dir:         h.dir,
		Spec:        spec,
		Work:        platform.WorkAgent,
		For:         m.person(h.id),
		StopTimeout: 2*m.o.Config.StopGrace.D() + 10*time.Second,
		Wait:        holderWait,
		WaitInput:   true,
		BeforeStart: func() error {
			_ = os.Remove(filepath.Join(h.dir, fileStop))
			pm = procMeta{Proc: proc, OutStart: hold.OutSize(h.dir), InStart: hold.InSize(h.dir), Started: time.Now().UnixMilli(), Via: via, Tools: tools, Opening: info.OwnID}
			return writeJSON(filepath.Join(h.dir, fileProc), pm)
		},
	})
	if err != nil {
		return err
	}
	ready := make(chan struct{})
	h.mu.Lock()
	h.in, h.procTools, h.procStarted, h.live, h.lastActive, h.stopAsked, h.ready = in, tools, pm.Started, true, time.Now(), false, ready
	h.stopAt, h.stopStep = time.Time{}, 0
	h.shownAt = h.lastActive
	h.mu.Unlock()
	h.drv.Attach(in.WriteLine, proc)
	h.caught.Store(true)
	if !m.addWG(1) {
		return m.ctx.Err()
	}
	go h.loop(proc, pm.OutStart, pm.OutStart, nil, ready)
	h.logf("started (%s, process %d)", map[bool]string{true: "resumed", false: "new"}[o.Resume], proc)
	// Its context begins again from the system prompt (docs/inputs.md "账"): the channels' ledgers
	// of it are cleared; one that resumed keeping the system prompt it began with (Kept) is told
	// what changed since in Iridium's words.
	m.notify(Notice{Session: h.id, Kind: NoticeStarted, Kept: o.Resume && info.KeepsPrompt})
	return nil
}

// adopt takes up a session an earlier daemon hosted: if its holder still runs, the output seen
// before is fed again to bring the driver's state back, and initialize is sent again.
func (h *Hosted) adopt() error {
	if l := h.left; l != nil {
		h.proc = l.Proc
		h.via.Store(l.Via)
		h.ended(&l.Exit, true)
		h.left = nil
		return nil
	}
	var pm procMeta
	b, err := os.ReadFile(filepath.Join(h.dir, fileProc))
	if err == nil {
		err = json.Unmarshal(b, &pm)
	}
	if err != nil {
		return nil // never started
	}
	h.proc = pm.Proc
	h.via.Store(pm.Via)
	// Ended (its holder said so) before its unit is asked after: most an earlier daemon hosted
	// have, and asking systemd of each took seconds of a restart (2026-12-05).
	e, _ := hold.ReadExit(h.dir)
	if e != nil {
		h.ended(e, true)
		return nil
	}
	st, err := h.launcher().State(h.m.ctx, h.unit)
	if err != nil {
		return err
	}
	if !st.Exists {
		h.ended(e, true)
		return nil
	}
	in := hold.NewInput(h.dir)
	ready := make(chan struct{})
	// Taken up, not active: the list's time is when its transcript was last written, which only
	// the conversation does (not out.log: the handshake taking it up writes there).
	shown := h.shownAt
	if path, err := h.findTranscript(); err == nil && path != "" {
		if st, err := os.Stat(path); err == nil && st.ModTime().After(shown) {
			shown = st.ModTime()
		}
	}
	replay := hold.OutSize(h.dir)
	active := time.Now()
	var seen seenMeta
	if b, err := os.ReadFile(filepath.Join(h.dir, fileSeen)); err == nil && json.Unmarshal(b, &seen) == nil &&
		seen.Proc == pm.Proc && seen.Offset >= pm.OutStart && seen.Offset <= replay {
		replay = seen.Offset
		h.keepParts = !seen.Parts
		if seen.LastActive > 0 {
			active = time.UnixMilli(seen.LastActive)
		}
	}
	var inRep *hold.InReplay
	if info, ok := agents.Get(h.meta.Agent); ok && info.Caps.ReplayInput {
		inRep = hold.OpenInReplay(h.dir, pm.InStart, hold.InSize(h.dir), pm.OutStart)
	}
	h.mu.Lock()
	h.in, h.procTools, h.procStarted, h.live, h.lastActive, h.ready = in, pm.Tools, pm.Started, true, active, ready
	h.shownAt = shown
	h.mu.Unlock()
	if d, ok := h.drv.(interface {
		RestoreQuotaCommand(agent.SpawnOptions) error
	}); ok {
		if err := d.RestoreQuotaCommand(agent.SpawnOptions{Program: h.m.o.Config.Programs[string(h.meta.Agent)], Env: h.m.agentEnv()}); err != nil {
			h.logf("restoring quota command: %v", err)
		}
	}
	h.drv.Attach(in.WriteLine, pm.Proc)
	if !h.m.addWG(1) {
		return h.m.ctx.Err()
	}
	go h.loop(pm.Proc, pm.OutStart, replay, inRep, ready)
	h.logf("taken up (process %d)", pm.Proc)
	if pm.Opening {
		h.logf("its session was not open yet: starting its agent again")
		go h.restart()
	}
	return nil
}

// openedLocked: the running process opened its session (procMeta.Opening); with h.mu held.
func (h *Hosted) openedLocked() {
	path := filepath.Join(h.dir, fileProc)
	var pm procMeta
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &pm)
	}
	if err == nil && pm.Opening && pm.Proc == h.proc {
		pm.Opening = false
		err = writeJSON(path, pm)
	}
	if err != nil {
		h.logf("saving that its session is open: %v", err)
	}
}

// Wait for the initial quota read before the first input. Claude also learns the
// session's starting totals from that response as it reads the output log.
func (h *Hosted) attached(ready chan struct{}) {
	defer close(ready)
	// Independent quota commands need not delay the first prompt.
	if info, _ := agents.Get(h.meta.Agent); info.DirectQuota != nil {
		h.m.goTrack(h.refreshQuota)
		return
	}
	ctx, cancel := context.WithTimeout(h.m.ctx, 10*time.Second)
	defer cancel()
	u, err := h.drv.Quota(ctx)
	if err != nil {
		h.m.goTrack(h.refreshQuota) // a balance instead (dsh), not waited for
		return
	}
	if len(u.Windows) > 0 {
		h.setQuota("", u, nil)
	}
}

// notifyCaught publishes the tasks reconstructed during replay, in order with live notices.
func (h *Hosted) notifyCaught() {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	h.mu.Lock()
	ids := h.taskIDsLocked()
	h.mu.Unlock()
	h.m.notify(Notice{Session: h.id, Kind: NoticeCaught, TaskIDs: ids})
}

// taskIDsLocked snapshots the running tasks for a notice with h.mu held.
func (h *Hosted) taskIDsLocked() []string {
	ids := make([]string, len(h.tasks))
	for i, task := range h.tasks {
		ids[i] = task.ID
	}
	return ids
}

// loop feeds the agent's output to the driver as it comes, from outStart; lines before replay
// an earlier daemon saw. It ends with the process.
func (h *Hosted) loop(proc int, outStart, replay int64, inRep *hold.InReplay, ready chan struct{}) {
	defer h.m.wg.Done()
	defer inRep.Close()
	// A driver restoring earlier prompt IDs can report its model before it
	// has matched all replies. Keep new prompts out of that pending set.
	if inRep == nil {
		go h.attached(ready)
	}
	tail := hold.NewTail(filepath.Join(h.dir, hold.FileOutLog), outStart, agents.MaxLine)
	defer tail.Close()
	feed := func() (int, bool) {
		n := 0
		err := tail.ReadLines(func(l hold.Line) {
			n++
			inRep.DrainTo(l.Off, h.drv.ReplayInput)
			if l.Data == nil {
				h.logf("skipping a line of %d bytes at %d", l.Len, l.Off)
				return
			}
			if n, ok := skippedLine(l.Data); ok {
				h.fed.Store(l.Off + l.Len)
				h.skipped(n, l.Off < replay)
				return
			}
			h.replaying.Store(l.Off < replay)
			h.fed.Store(l.Off + l.Len)
			if l.Off >= replay {
				axnotice.ToolResults(l.Data)
			}
			h.drv.Feed(l.Data, l.Off < replay)
		})
		inRep.DrainTo(tail.Offset(), h.drv.ReplayInput)
		h.replaying.Store(false)
		if err != nil {
			h.logf("reading out.log: %v", err)
		}
		return n, err == nil
	}
	// How far the output was read, saved now and then and as the daemon goes (seenMeta).
	// Saved too once the output is quiet: a turn's end read and not saved would be read again as
	// new by the next daemon, after a crash, and its usage counted twice.
	var saved time.Time
	savedAt := int64(-1)
	save := func() {
		off := tail.Offset()
		h.mu.Lock()
		active := h.lastActive.UnixMilli()
		h.mu.Unlock()
		if err := writeJSON(filepath.Join(h.dir, fileSeen), seenMeta{Proc: proc, Offset: off, LastActive: active, Parts: true}); err != nil {
			h.logf("saving how far out.log was read: %v", err)
		}
		saved, savedAt = time.Now(), off
	}
	// Caught up with what an earlier daemon saw: a message sent meanwhile, queued behind the turn
	// the replay had running, goes now if that turn ended (a replayed end releases nothing).
	caught := h.caught.Load()
	told := false // NoticeCaught, once caught and nothing more to read now
	var looked, read time.Time
	for {
		n, readOK := feed()
		if !caught && readOK && tail.Offset() >= replay {
			caught = true
			h.mu.Lock()
			inTurn := h.hadTurn
			from, login, model, input := h.turnFrom, h.turnLogin, cmp.Or(h.model, h.meta.Model), h.turnInput
			h.mu.Unlock()
			for _, u := range h.parts {
				h.recordUsage(u, from, login, model, input)
			}
			h.keepParts, h.parts = false, nil
			if inTurn {
				h.m.goesOn(h.id)
			}
			h.caught.Store(true)
			if inRep != nil {
				go h.attached(ready)
			}
			h.tellIdle()
			h.mu.Lock()
			idle := h.live && h.turn == agent.Idle
			h.mu.Unlock()
			if idle && replay > outStart {
				go func() {
					ctx, cancel := context.WithTimeout(h.m.ctx, time.Minute)
					defer cancel()
					h.release(ctx, false)
				}()
			}
		}
		if time.Since(read) > h.m.o.ReadEvery {
			h.readTranscript()
			read = time.Now()
		}
		if n > 0 {
			if time.Since(saved) > time.Second {
				save()
			}
			continue
		}
		// At EOF the daemon can let go of both files. The holder stays live:
		// WriteLine reopens the pipe, and Read notices output even without input.
		if caught && readOK {
			h.mu.Lock()
			idle, in := h.idleLocked(), h.in
			h.mu.Unlock()
			if idle {
				in.CloseIdle()
				tail.Close()
			}
		}
		if tail.Offset() != savedAt {
			save()
		}
		if caught && !told {
			told = true
			h.notifyCaught()
		}
		e, _ := hold.ReadExit(h.dir)
		if e == nil && time.Since(looked) > 2*time.Second {
			// A holder gone without an exit file: its ExecStopPost did not run.
			looked = time.Now()
			if st, err := h.launcher().State(h.m.ctx, h.unit); err == nil && !st.Exists {
				if e, _ = hold.ReadExit(h.dir); e == nil {
					e = &hold.Exit{From: "holder"}
				}
			}
		}
		if e != nil {
			feed()
			h.exited(proc, e)
			return
		}
		select {
		case <-h.m.ctx.Done():
			save()
			return
		case <-time.After(h.m.o.Poll):
		}
	}
}

// exited: process proc ended as e says.
func (h *Hosted) exited(proc int, e *hold.Exit) {
	h.mu.Lock()
	if proc != h.proc {
		h.mu.Unlock()
		return
	}
	in := h.in
	h.in = nil
	h.mu.Unlock()
	if in != nil {
		in.Close()
	}
	h.drv.Detach()
	h.endUsage()
	h.ended(e, false)
	h.logf("agent process %d ended: %s", proc, describe(e))
}

// ended sets the state of a session whose agent is not running; e: how it ended, if known. An
// end the daemon did not ask for, other than a clean exit, is an error. boot: found ended as
// this daemon takes up what an earlier one hosted (adopt), not seen ending by this one.
func (h *Hosted) ended(e *hold.Exit, boot bool) {
	var stopFile bool
	if h.left != nil {
		stopFile = h.left.Stopped
	} else {
		_, err := os.Stat(filepath.Join(h.dir, fileStop))
		stopFile = err == nil
	}
	h.mu.Lock()
	h.exit, h.stopFile = e, stopFile
	// Ended with its executor (an update's restart there) while told idle, and given nothing
	// since: nothing was cut, no crash; the next message starts it again.
	idleEnd := e != nil && e.From == "holder" && h.idleSaid && h.idleAt.After(h.givenAt)
	asked := h.stopAsked || stopFile || idleEnd
	h.live, h.starting, h.stopAsked = false, false, false
	hadTasks := len(h.tasks) > 0
	h.turn, h.asks, h.tasks, h.goesOn, h.awaitingTurn = agent.Idle, nil, nil, "", false
	if !h.restarting {
		if h.modelWait != "" {
			h.model = h.meta.Model
		}
		h.modelWait = ""
		h.restartDue = false
	}
	h.taskFrom, h.taskEnded, h.selfTurn = nil, nil, false
	var withdrawn []Notice
	if hadTasks {
		withdrawn = append(withdrawn, Notice{Session: h.id, Kind: NoticeTasks})
	}
	h.errText = ""
	// What the process applied went with it: the next one is asked again.
	h.applied, h.appliedRead = agent.Applied{}, false
	// The next process says the session's use so far when it attaches.
	h.newSession = false
	hadTurn := h.hadTurn
	h.hadTurn = false
	var taken []Notice
	h.takenLocked(func(n Notice) { n.Session = h.id; taken = append(taken, n) })
	h.untaken = nil
	if e != nil && !asked && (e.From == "holder" || e.Signal != nil || (e.Code != nil && *e.Code != 0)) {
		h.errText = describe(e) + errTail(h.dir)
	}
	if h.failed != "" {
		h.errText, h.failed = h.failed, ""
	}
	errText := h.errText
	restarting := h.restarting
	h.mu.Unlock()
	h.m.notify(withdrawn...)
	if !restarting {
		h.pause()
	}
	if boot {
		// Ended before this daemon: its record read after the daemon serves (Manager.Start),
		// listed meanwhile as it was last (said.json).
		if h.left != nil {
			h.setSaid(h.left.Said)
		} else {
			h.loadSaid()
		}
		h.m.endedBefore(h)
	} else {
		h.endedRead(true)
	}
	if errText != "" {
		h.m.notify(Notice{Session: h.id, Kind: NoticeError, Text: errText})
	}
	if hadTurn {
		h.mu.Lock()
		waiting := h.waitingLocked()
		h.mu.Unlock()
		h.m.notify(Notice{Session: h.id, Kind: NoticeEnded, Waiting: waiting})
	}
	h.m.notify(taken...)
}

// takenLocked tells taken (note) the inputs given while the agent's turn was over and its end
// not yet told, now that it is (or another came first); with h.mu held.
func (h *Hosted) takenLocked(note func(Notice)) {
	for _, id := range h.heldTaken {
		note(Notice{Kind: NoticeTaken, Text: id})
	}
	h.heldTaken, h.endUntold = nil, false
}

// tookLocked: the agent says it took input id (untaken); with h.mu held.
func (h *Hosted) tookLocked(id string) {
	h.untaken = slices.DeleteFunc(h.untaken, func(x string) bool { return x == id })
}

func (h *Hosted) stop(ctx context.Context) error {
	return h.requestStop(ctx, false)
}

// An idle-only stop must commit the stop request under the same locks
// that exclude input delivery and changes to the current turn.
func (h *Hosted) requestStop(ctx context.Context, idleOnly bool) error {
	if idleOnly {
		if !h.qmu.TryLock() {
			return errors.New("session receiving input")
		}
		defer h.qmu.Unlock()
	}
	h.mu.Lock()
	if idleOnly && !h.maintenanceIdleLocked() {
		h.mu.Unlock()
		return errors.New("session became busy")
	}
	// The launcher can finish before the holder reports the exit. An archive
	// reaching the same child twice only needs one stop request.
	if !h.live || h.stopAsked {
		h.mu.Unlock()
		return nil
	}
	proc := h.proc
	h.stopAsked = true
	if h.stopAt.IsZero() {
		h.stopAt = time.Now()
	}
	busy := h.turn != agent.Idle || len(h.tasks) > 0
	h.mu.Unlock()
	h.logf("stop asked (process %d, %s)", proc, map[bool]string{true: "at work", false: "idle"}[busy])
	if info, _ := agents.Get(h.meta.Agent); busy && info.Caps.Totals {
		// What it used goes with the process: told first, as its answer is read (TurnUsage.Part).
		uctx, cancel := context.WithTimeout(ctx, stopUseWait)
		if _, err := h.drv.Quota(uctx); err != nil {
			h.logf("reading its use before the stop: %v", err)
		}
		cancel()
	}
	err := os.WriteFile(filepath.Join(h.dir, fileStop), nil, 0o600)
	if err == nil {
		err = h.launcher().Stop(ctx, h.unit)
	}
	if err != nil {
		// A failed request can be retried for the same process.
		h.mu.Lock()
		if h.proc == proc {
			h.stopAsked = false
		}
		h.mu.Unlock()
	}
	return err
}

// stopUseWait: how long a stop waits for what the running turn used.
const stopUseWait = 3 * time.Second

// stopped waits till a process asked to stop has ended, or ctx does. Written to meanwhile, it
// took the input with it: a far agent archived and brought back at once lost its first message.
func (h *Hosted) stopped(ctx context.Context) error {
	for {
		h.mu.Lock()
		ending := h.live && h.stopAsked
		h.mu.Unlock()
		if !ending {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the agent did not stop: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// How long a process asked to stop may go on before it is killed, and then before it is taken as
// ended: vars for the tests.
var (
	stopKillAfter = 2 * time.Minute
	stopEndAfter  = 4 * time.Minute
)

// pressStop sees to a stop that was asked and not followed: killed after a while, then taken as
// ended, each once and said in the log. Before, a process that would not end (one at another
// computer that no longer had it) was asked to stop every time the idle ones were looked for,
// for good. Not while its computer is away: the stop reaches it when it is back.
func (h *Hosted) pressStop(ctx context.Context) {
	h.mu.Lock()
	at, step, live := h.stopAt, h.stopStep, h.live
	h.mu.Unlock()
	if !live || at.IsZero() || h.offline() {
		return
	}
	switch since := time.Since(at); {
	case step == 0 && since > stopKillAfter:
		h.setStopStep(1)
		h.logf("asked to stop %s ago and still there: killing it", since.Round(time.Second))
		if err := h.launcher().Kill(ctx, h.unit, "KILL", false); err != nil {
			h.logf("killing it: %v", err)
		}
	case step == 1 && since > stopEndAfter:
		h.setStopStep(2)
		why := "the agent process did not end when stopped, then killed: taken as ended"
		h.logf("%s", why)
		if l, ok := h.launcher().(interface{ End(name, why string) }); ok {
			l.End(h.unit, why)
			return
		}
		if e, _ := hold.ReadExit(h.dir); e == nil {
			b, _ := json.Marshal(hold.Exit{From: "holder"})
			if err := os.WriteFile(filepath.Join(h.dir, hold.FileExit), append(b, '\n'), 0o600); err != nil {
				h.logf("writing the exit file: %v", err)
			}
		}
	}
}

func (h *Hosted) setStopStep(n int) {
	h.mu.Lock()
	h.stopStep = n
	h.mu.Unlock()
}

// stopPending: a stop was asked of the process that runs now.
func (h *Hosted) stopPending() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.live && !h.stopAt.IsZero()
}

// waitingLocked are the inputs that wait in the queue; with h.mu held.
func (h *Hosted) waitingLocked() []string {
	var out []string
	for _, q := range h.queue {
		out = append(out, q.ID)
	}
	return out
}

// givenFor: a message given counts the agent at work this long, whatever it says (tellIdle).
const givenFor = 30 * time.Second

// tellIdle tells a launcher that takes it (an executor's, remote.Launcher) whether the agent
// idles between turns, as it changes: caught up, running, no turn, no ask, no task of its own,
// not starting, and given no message within givenFor (which its turn may not have begun yet).
// Ending it then loses nothing, and its executor need not wait for it to restart into an update.
func (h *Hosted) tellIdle() {
	l, ok := h.launcher().(interface{ Idle(unit string, idle bool) })
	if !ok {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	idle := h.caught.Load() && h.idleLocked() && time.Since(h.givenAt) >= givenFor
	if idle == h.idleSaid {
		return
	}
	h.idleSaid = idle
	if idle {
		h.idleAt = time.Now()
	}
	l.Idle(h.unit, idle) // under h.mu: told in the order it changed
}

// idleSince: whether the agent runs with nothing to do, and since when.
func (h *Hosted) idleSince() (bool, time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.caught.Load() && h.idleLocked(), h.lastActive
}

// toolsStale reports whether a live, idle process was started with an outdated driver tool
// contract (hooks, MCP servers, extensions, or static allow rules) and has been idle long enough
// to stop cleanly so the next turn resumes with the current contract.
func (h *Hosted) toolsStale() bool {
	want := agents.ToolsHash(h.meta.Agent)
	if want == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.caught.Load() && h.idleLocked() && len(h.queue) == 0 &&
		h.procTools != want && time.Since(h.givenAt) >= givenFor && time.Since(h.lastActive) >= givenFor
}

func (h *Hosted) idleLocked() bool {
	return h.live && !h.starting && h.turn == agent.Idle && len(h.asks) == 0 && len(h.tasks) == 0
}

// onEvent is the driver's emit.
func (h *Hosted) onEvent(e agent.Event) {
	replay := h.replaying.Load()
	if f := h.m.o.OnEvent; f != nil && !replay {
		f(h.id, e)
	}
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	var notes []Notice
	note := func(n Notice) {
		if !replay {
			n.Session = h.id
			notes = append(notes, n)
		}
	}
	// What is done later starts once this event's notices are out: the next queued input is not
	// told given (NoticeTaken) before the turn's end it follows.
	var laters []func()
	later := func(f func()) {
		if !replay {
			laters = append(laters, f)
		}
	}
	defer func() {
		for _, f := range laters {
			go f()
		}
	}()
	h.mu.Lock()
	proc := h.proc
	list := false  // whether the session list changes
	ended := false // a turn ended: its use is closed before the next event's is counted
	switch e := e.(type) {
	case agent.TextDelta, agent.MessageDone, agent.ToolDraft, agent.TurnEnd, agent.Compacted:
		h.thinking = false // it writes, calls, or is done: what it thought is over
	case agent.ToolStart:
		if e.ParentID == "" {
			h.thinking = false
		}
	}
	switch e := e.(type) {
	case agent.ThinkingDelta:
		begun := !h.thinking
		if begun {
			h.thinking, h.thinkAt = true, time.Now().UnixMilli()
			h.thinkN++
		}
		n, at := h.thinkN, h.thinkAt
		h.mu.Unlock()
		if !replay && (begun || e.Text != "") {
			h.m.o.Hub.Think(h.id, proc, n, at, e.Text)
			h.m.notify(Notice{Session: h.id, Kind: NoticeThinking, Text: e.Text})
		}
		return
	case agent.TextDelta:
		n := h.draftN
		h.mu.Unlock()
		if !replay {
			h.m.o.Hub.Draft(h.id, proc, n, e.Text)
			h.m.notify(Notice{Session: h.id, Kind: NoticeWriting, Text: e.Text})
		}
		return
	case agent.Record:
		h.mu.Unlock()
		if !replay || e.Sent {
			before, after, wrote := h.record(e.Entry, e.Sent)
			if !replay && wrote && e.Entry.Kind == string(api.BlockKindUser) && !h.consumeInternalInput(e.Entry.ID, e.Entry.Text) {
				h.m.notify(Notice{Session: h.id, Kind: NoticeUserRecorded, Text: e.Entry.ID, Before: before, After: after})
			}
		}
		return
	case agent.MessageDone:
		n := h.draftN
		h.draftN++ // seals the draft: the transcript has it now
		h.mu.Unlock()
		if !replay {
			h.m.o.Hub.Seal(h.id, proc, n)
		}
		note(Notice{Kind: NoticeMessage, Text: transcript.WithoutNameLines(e.Text)})
		h.m.notify(notes...)
		return
	case agent.TextDropped:
		// What it was writing came to nothing: its draft ends, and the message made of it goes.
		n := h.draftN
		h.draftN++
		h.mu.Unlock()
		if !replay {
			h.m.o.Hub.Seal(h.id, proc, n)
			h.m.notify(Notice{Session: h.id, Kind: NoticeUnwritten})
		}
		return
	case agent.ToolDraft:
		// A call being written: a draft of its own, its input JSON as the text.
		n := h.draftN
		h.toolDraft, h.toolName = e.ID, e.Name
		h.mu.Unlock()
		if !replay {
			h.m.o.Hub.DraftTool(h.id, proc, n, e.ID, e.Name, "")
		}
		return
	case agent.ToolDraftDelta:
		n, id, name := h.draftN, h.toolDraft, h.toolName
		h.mu.Unlock()
		if id != "" && !replay {
			h.m.o.Hub.DraftTool(h.id, proc, n, id, name, e.JSON)
		}
		return
	case agent.ToolStart:
		// The call whole: its draft is sealed, the transcript has it now.
		sealed := -1
		if e.ParentID == "" && h.toolDraft != "" {
			sealed = h.draftN
			h.draftN++
			h.toolDraft = ""
		}
		// A long turn's context grows with each call: read it in the turn too, not only at its end.
		due := !replay && time.Since(h.ctxAsked) >= ctxEvery
		if due {
			h.ctxAsked = time.Now()
		}
		h.mu.Unlock()
		if sealed >= 0 && !replay {
			h.m.o.Hub.Seal(h.id, proc, sealed)
		}
		if due {
			later(h.refreshContext)
		}
		note(Notice{Kind: NoticeTool, Tool: e.Name, ToolParent: e.ParentID})
		h.m.notify(notes...)
		return
	case agent.TurnStart:
		h.tookLocked(e.Input)
		// At work before its start is told: who hears of it may send at once (a command, which
		// waits for the turn's end), and its StateChange comes only once all have heard.
		if h.turn == agent.Idle {
			h.turn, h.turnSince = agent.Running, time.Now()
		}
		h.turnBegunLocked(e.Input, replay) // whose it is (payer.go)
		h.draftN++
		h.toolDraft = ""
		if !replay {
			h.lastActive = time.Now()
			h.shownAt = h.lastActive
			h.awaitingTurn = false
		}
		h.hadTurn, h.turnSeen, h.unborn = true, true, false
		if !replay && h.pick != "" {
			// Given at its launch; its agent's own key has the say from now on.
			h.pick = ""
			go func(id string) { _ = h.m.o.Store.Keep(pickKey(id), "") }(h.id)
		}
		if !replay {
			h.turnAt = time.Now()
			h.turnFailed, h.deniedTold, h.awaitingTurn = "", false, false
		}
		if hid := h.hidProc.Load(); !replay && (hid == 0 || hid != int64(proc)) {
			h.shownLater() // activity: out of the archive
		}
		h.takenLocked(note) // given as the turn before went idle: this turn's
		note(Notice{Kind: NoticeTurnStart, From: h.turnFrom, Via: h.turnVia, Input: e.Input})
	case agent.ToolDone:
		// A step auto mode denied: the agent is told, once a turn, a person may confirm it, into
		// the running turn, or with its next input (kumo, 2026-12-06).
		if replay || e.Denied == "" || h.deniedTold {
			break
		}
		h.deniedTold = true
		later(func() {
			line := assemble.AutoDenied(h.id)
			ctx, cancel := context.WithTimeout(h.m.ctx, 30*time.Second)
			defer cancel()
			in := assemble.Of(assemble.IridiumPart(assemble.Iridium{Events: []string{line}}))
			if ok, err := h.m.SendIfRunning(ctx, h.id, "", in); !ok || err != nil {
				h.m.Hint(h.id, "denied", line)
			}
		})
	case agent.Taken:
		h.tookLocked(e.InputID)
		h.hadTurn = true
		// A message that runs on its own in the turn: its use is counted to who sent it.
		if e.Runs {
			if from, login, tag, ok := h.m.o.Store.Source(e.InputID); ok {
				h.setTurnLocked(source{from, login, viaOf(tag)}, e.InputID, replay)
			}
		}
	case agent.StateChange:
		if h.turn != e.State {
			h.turnSince = time.Now()
		}
		switch {
		case replay:
		case e.State == agent.Idle && h.turn != agent.Idle:
			h.endUntold = true // its TurnEnd comes next
		case e.State != agent.Idle:
			h.takenLocked(note)
			h.givenAt = time.Time{} // what it was given, it took: idle again at its turn's end
			h.awaitingTurn = false
		}
		h.turn = e.State
		if !replay {
			h.lastActive = time.Now()
			h.shownAt = h.lastActive
			h.awaitingTurn = false
		}
		list = true
	case agent.TurnEnd:
		if !replay {
			// In the log: a session shown at work after this is one stuck here, not in its agent.
			h.logf("turn ended (process %d)", proc)
			h.turnEnds++
		}
		if !replay {
			h.lastActive = time.Now()
			h.shownAt = h.lastActive
			h.awaitingTurn = false
		}
		h.hadTurn = false
		h.internalIDs, h.internalTexts = nil, nil
		h.turnOverLocked(replay) // payer.go
		if replay {
			h.parts = nil
		}
		ended = !replay
		list = true
		h.ctxAsked = time.Now()
		later(h.refreshContext)
		// The quota is not read with the turn: quotaLoop reads it on its own, each minute (the user,
		// 2026-11-06).
		if !replay && h.modelWait == "turn_end" {
			if h.meta.Agent == api.AgentCodex {
				h.model, h.modelWait = cmp.Or(h.meta.Model, h.model), ""
			} else {
				h.modelWait, h.restartDue = "restarting", true
			}
		}
		if !replay && h.restartDue {
			// A mode that switches only with a restart (pi): now, then what waited goes.
			h.restartDue = false
			later(h.restart)
		} else if !replay {
			// What waited goes as the next turn; paused ones stay.
			later(func() {
				ctx, cancel := context.WithTimeout(h.m.ctx, time.Minute)
				defer cancel()
				h.release(ctx, false)
			})
		}
		if !replay {
			if mode := h.releaseOverLocked(); mode != "" {
				later(func() { h.restoreMode(mode) })
			}
		}
		failed := h.turnFailed
		h.turnFailed = ""
		// Sent to its agent, which has yet to take them (an interrupt ends the turn with a message
		// in Claude's queue, which begins the next with no idle between): not this turn's, told
		// taken again after its end, as the next one's.
		left := h.untaken
		h.untaken = nil // named once: one its agent dropped is over with the next turn
		for _, id := range e.Queued {
			if !slices.Contains(left, id) {
				left = append(left, id)
			}
		}
		note(Notice{Kind: NoticeTurnEnd, Text: transcript.WithoutNameLines(e.Reply), Background: e.Background, Waiting: append(h.waitingLocked(), left...), Failed: failed})
		h.heldTaken = left
		h.takenLocked(note) // given after its last words: the next turn's
	case agent.TurnFailed:
		h.logf("turn failed: %s", e.Why)
		h.turnFailed = failedWords(e.Why)
		if !replay {
			h.awaitingTurn = false
		}
	case agent.AskOpen:
		e.Ask = restoreAskShadow(e.Ask)
		if !replay && e.Ask.Kind == "permission" && h.allowedLocked(e.Ask) {
			id := e.Ask.RequestID
			later(func() { h.allow(id) })
			break
		}
		if !slices.ContainsFunc(h.asks, func(a api.Ask) bool { return a.RequestID == e.Ask.RequestID }) {
			h.reasonLocked(&e.Ask)
			h.asks = append(h.asks, e.Ask)
		}
		list = true
		ask := e.Ask
		note(Notice{Kind: NoticeAsk, Ask: &ask, From: h.turnFrom, Via: h.turnVia})
	case agent.AskCancel:
		if slices.ContainsFunc(h.asks, func(a api.Ask) bool { return a.RequestID == e.RequestID }) {
			note(Notice{Kind: NoticeAskDone, RequestID: e.RequestID}) // else a rule answered it
		}
		h.asks = slices.DeleteFunc(h.asks, func(a api.Ask) bool { return a.RequestID == e.RequestID })
		list = true
	case agent.PendingAsks:
		// What was shown with one already here (an approval's reason) stays with it.
		pend := slices.Clone(e.Asks)
		for i := range pend {
			if j := slices.IndexFunc(h.asks, func(a api.Ask) bool { return a.RequestID == pend[i].RequestID }); j >= 0 && pend[i].Description == "" {
				pend[i].Description = h.asks[j].Description
			}
		}
		h.asks = pend
		list = true
		later(h.allowMatching)
	case agent.Tasks:
		h.tasks = e.Tasks
		h.tasksLocked(e.Tasks, replay) // whose each is (payer.go)
		note(Notice{Kind: NoticeTasks, TaskIDs: h.taskIDsLocked()})
	case agent.Started:
		// One that names no model (Codex's thread that says none) runs the one known: its turns'
		// usage rows name it, not nothing (the usage page priced none of them).
		h.model = cmp.Or(e.Model, h.model)
		if h.modelWait == "restarting" {
			h.modelWait = ""
		}
		if e.Effort != "" {
			h.effortNow = e.Effort
		}
		later(h.ranLocked())
		// An agent that makes the session's id (Codex's thread) names it here: kept, so the next
		// start resumes it and its transcript is found.
		if info, ok := agents.Get(h.meta.Agent); ok && info.OwnID && e.Session != "" && e.Session != h.meta.AgentID {
			h.meta.AgentID = e.Session
			h.file, h.end, h.said = nil, 0, cached{}
			if err := writeJSON(filepath.Join(h.dir, fileMeta), h.meta); err != nil {
				h.logf("saving the agent's id: %v", err)
			}
		}
	case agent.Cleared:
		// Replayed too: a process taken up that cleared itself is still split from its session.
		if e.Session != h.clearedTo {
			h.clearedTo = e.Session
			go h.m.clearedInside(h, h.proc, e.Session)
		}
	case agent.Hello:
		h.starting = false
		h.mode = e.Mode
		if replay {
			h.dropRelLocked() // the hello the process is taken up with says where it is
		} else {
			h.helloReleaseLocked(proc, e.Mode) // a new process: in the session's own mode
			h.openedLocked()
		}
		h.models, h.commands = e.Models, e.Commands
		h.modelsAt, h.modelsMark = time.Time{}, ""
		if !replay {
			h.modelsAt, h.modelsMark = time.Now(), h.launchMark
		}
		h.account, h.plan = e.Account, e.Plan
		list = true
		// The model and the level in use, before a turn names them (Claude).
		later(func() { h.readApplied(proc) })
		if h.turn == agent.Idle {
			// Taken up idle with messages waiting: they go now.
			later(func() {
				ctx, cancel := context.WithTimeout(h.m.ctx, time.Minute)
				defer cancel()
				h.release(ctx, false)
			})
		}
	case agent.TurnUsage:
		from, login, model, input := h.turnFrom, h.turnLogin, cmp.Or(h.model, h.meta.Model), h.turnInput
		if h.newSession && e.Before == nil {
			e.Before = &agent.Usage{}
		}
		h.newSession = false
		h.mu.Unlock()
		switch {
		case !replay:
			h.recordUsage(e, from, login, model, input)
		case h.keepParts && e.Part:
			h.parts = append(h.parts, e)
		default:
			h.parts = nil // counted with the turn's end
		}
		return
	case agent.ProviderQuotas:
		h.mu.Unlock()
		if !replay {
			for _, q := range e.Providers {
				h.setQuota(q.Provider, &agent.Usage{Windows: q.Windows, Credits: q.Credits, Plan: q.PlanType, Partial: q.Partial}, q.Balance)
			}
		}
		return
	case agent.QuotaHit:
		resets := int64(-1)
		if e.Exhausted {
			resets = max(0, e.ResetsAt)
		}
		note(Notice{Kind: NoticeQuota, Resets: resets})
	case agent.Compacted:
		if !e.Failed {
			later(h.refreshContext)
			note(Notice{Kind: NoticeCompacted, Asked: h.compact})
			h.compact = false
		}
	case agent.ProtocolError:
		h.logf("protocol: %s: %s", e.Reason, e.Detail)
	case agent.GiveUp:
		if !replay {
			h.failed = e.Why
			h.logf("stopping its agent: %s", e.Why)
			go func() {
				if err := h.stop(h.m.ctx); err != nil {
					h.logf("stopping: %v", err)
				}
			}()
		}
	}
	h.mu.Unlock()
	if ended {
		h.endUsage()
	}
	h.publish()
	if list {
		h.m.publishList()
	}
	h.m.notify(notes...)
}

// transcript is the session's transcript file, once the agent wrote one.
func (h *Hosted) transcript() *transcript.File {
	h.mu.Lock()
	f := h.file
	h.recordUsed = time.Now()
	h.mu.Unlock()
	if f != nil {
		return f
	}
	path, err := h.findTranscript()
	if err != nil || path == "" {
		return nil
	}
	info, _ := agents.Get(h.meta.Agent)
	f = transcript.OpenAs(path, info.Format, h.m.o.Store.Sender)
	h.mu.Lock()
	if h.file != nil {
		f = h.file
		h.mu.Unlock()
		return f
	}
	h.file = f
	from, end := h.tailFrom, h.end
	h.mu.Unlock()
	// A cold record still knows its end. Rebuild the carried blocks only when
	// the record itself is read, never just to list the session.
	if end > 0 {
		tail := h.readTail(f, from, end)
		h.mu.Lock()
		restored := h.file == f && h.end == end && h.tail == nil
		if restored {
			h.tail = tail
		}
		h.mu.Unlock()
		if restored {
			h.publish()
		}
	}
	return f
}

// readTranscript notes how far the transcript goes, and what was last said: when it grew, the
// page fetches what came after its end.
func (h *Hosted) readTranscript() { h.readRecord(true) }

// readRecord is readTranscript; list: the list is asked to be built again when it grew.
func (h *Hosted) readRecord(list bool) {
	f := h.transcript()
	if f == nil {
		return
	}
	size, err := f.Size()
	if err != nil {
		return
	}
	h.mu.Lock()
	grew := size != h.end
	old := h.end
	h.end = size
	running := h.turn != agent.Idle
	agentKind := h.meta.Agent
	stale := h.said.size != size
	h.mu.Unlock()
	if !grew {
		return
	}
	h.updateTail(f, old, size)
	// For file-tailed harnesses (Claude, Codex, pi, dsh), detect user blocks genuinely appended
	// to the transcript while a turn is running so satori splits the carrier at the exact moment
	// the harness accepted a steered message (matching TranscriptView). OwnRecord harnesses (agy)
	// emit NoticeUserRecorded synchronously in case agent.Record above.
	if old > 0 && size > old && running && !h.replaying.Load() {
		if info, ok := agents.Get(agentKind); !ok || !info.OwnRecord {
			if p, err := f.After(old); err == nil {
				h.notifyTailUsers(p.Blocks, old, size)
			}
		}
	}
	if stale {
		title, _ := f.Title()
		last, _ := f.LastSaid()
		h.mu.Lock()
		h.said = cached{size: size, title: title, last: last}
		// Listed by when it last did something: what its record last said is that, though no turn
		// was seen since this daemon began (it starts at the session's making, and taking it up
		// or replaying its output is not activity): a session not spoken to since a restart read
		// "21天" and sorted by its making (kumo, 2026-12-01).
		if last != nil && last.At > h.shownAt.UnixMilli() {
			h.shownAt = time.UnixMilli(last.At)
		}
		h.mu.Unlock()
	}
	h.publish()
	if list {
		h.m.publishList()
	}
}

// endedRead is what an ended session's record says read (list: as readRecord), it noted as
// seen if archived, its state told, and what it said kept for the next daemon's list.
func (h *Hosted) endedRead(list bool) {
	h.readRecord(list)
	h.endedHidden()
	h.publish()
	h.saveSaid()
}

// readEndedBefore is endedRead for a session found ended as this daemon began (readEnded),
// unless it was started since: a live one's record is its own to read, and what an ended one
// notes (hidden, said.json) is not so of it. Its start waits for the read. False: not read here,
// started since or read as it was opened (readOpened), or unchanged.
func (h *Hosted) readEndedBefore() bool {
	h.startMu.Lock()
	defer h.startMu.Unlock()
	return h.readUnreadLocked()
}

// readOpened is readEndedBefore for a session whose record is opened before readEnded comes to
// it: its state then has its end and its tail. Only tried, never waited for: startMu is held as
// it is started, and what is told of that (NoticeStarted) may open its record on that very
// goroutine; held by either, its state is told once its record is read.
func (h *Hosted) readOpened() {
	if h.unread.Load() && h.startMu.TryLock() {
		defer h.startMu.Unlock()
		h.readUnreadLocked()
	}
}

// readUnreadLocked reads h's record as an ended one's, once, and says whether it did; startMu held.
func (h *Hosted) readUnreadLocked() bool {
	if !h.unread.Swap(false) || h.isLive() || h.unchanged() {
		return false
	}
	h.endedRead(false)
	return true
}

// unchanged: h's record is as long as it was as said.json was kept, so that what was read of it then
// is still so. It is not read for that: a record read is indexed whole (transcript.File), and those
// of some 500 ended sessions were 2 GB off the disk at each start, for minutes, which put out of the
// cache the small files the next start reads (2026-12-25). It is as one let go of (trimRecord): its
// end known, its tail made as it is opened.
func (h *Hosted) unchanged() bool {
	h.mu.Lock()
	end := h.end
	h.mu.Unlock()
	if end == 0 {
		return false
	}
	path, err := h.findTranscript()
	if err != nil || path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.Size() == end
}

// saidMeta: a session's title and last words as its record said them, its record's size then;
// kept as it ends, so the next daemon lists it so before it reads the record again.
type saidMeta struct {
	Size  int64         `json:"size"`
	Title string        `json:"title,omitempty"`
	Last  *api.LastSaid `json:"last,omitempty"`
}

func (h *Hosted) saveSaid() {
	h.mu.Lock()
	sm := saidMeta{Size: h.said.size, Title: h.said.title, Last: h.said.last}
	h.mu.Unlock()
	if sm.Size == 0 {
		return
	}
	if err := writeJSON(filepath.Join(h.dir, fileSaid), sm); err != nil {
		h.logf("said: %v", err)
	}
}

// loadSaid lists h as said.json has it, its record's end as it was then, till that is looked at.
func (h *Hosted) loadSaid() {
	var sm saidMeta
	b, err := os.ReadFile(filepath.Join(h.dir, fileSaid))
	if err != nil || json.Unmarshal(b, &sm) != nil {
		return
	}
	h.setSaid(sm)
}

func (h *Hosted) setSaid(sm saidMeta) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.said, h.end = cached{size: sm.Size, title: sm.Title, last: sm.Last}, sm.Size
	if sm.Last != nil && sm.Last.At > h.shownAt.UnixMilli() {
		h.shownAt = time.UnixMilli(sm.Last.At)
	}
}

func blockLine(at string) int64 {
	s, _, _ := strings.Cut(at, ".")
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return -1
	}
	return n
}

// notifyTailUsers emits NoticeUserRecorded for the newest unseen user block appended at >= old.
func (h *Hosted) notifyTailUsers(blocks []api.Block, old, size int64) {
	idx := -1
	var before int64
	for i, b := range blocks {
		if b.Kind != api.BlockKindUser {
			continue
		}
		if line := blockLine(b.At); line >= old {
			if h.consumeInternalInput(b.ID, b.Text) {
				continue
			}
			idx, before = i, line
		}
	}
	if idx < 0 {
		return
	}
	h.mu.Lock()
	if h.hasUserAt && before <= h.lastUserAt {
		h.mu.Unlock()
		return
	}
	h.hasUserAt, h.lastUserAt = true, before
	h.mu.Unlock()
	after := size
	for j := idx + 1; j < len(blocks); j++ {
		if line := blockLine(blocks[j].At); line > before {
			after = line
			break
		}
	}
	h.m.notify(Notice{Session: h.id, Kind: NoticeUserRecorded, Text: blocks[idx].ID, Before: before, After: after})
}

func (h *Hosted) markInternalInput(id, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id != "" {
		if h.internalIDs == nil {
			h.internalIDs = map[string]struct{}{}
		}
		h.internalIDs[id] = struct{}{}
	}
	if key := strings.TrimSpace(text); key != "" {
		if h.internalTexts == nil {
			h.internalTexts = map[string]int{}
		}
		h.internalTexts[key]++
	}
}

func (h *Hosted) unmarkInternalInput(id, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id != "" {
		delete(h.internalIDs, id)
	}
	if key := strings.TrimSpace(text); key != "" {
		if n := h.internalTexts[key]; n <= 1 {
			delete(h.internalTexts, key)
		} else {
			h.internalTexts[key] = n - 1
		}
	}
}

func (h *Hosted) consumeInternalInput(id, text string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	matched := false
	if id != "" {
		if _, ok := h.internalIDs[id]; ok {
			delete(h.internalIDs, id)
			matched = true
		}
	}
	if key := strings.TrimSpace(text); key != "" {
		if n := h.internalTexts[key]; n > 0 {
			if n == 1 {
				delete(h.internalTexts, key)
			} else {
				h.internalTexts[key] = n - 1
			}
			matched = true
		}
	}
	return matched
}

func (h *Hosted) status() api.Status {
	switch {
	case h.starting && !h.quiet:
		return api.StatusStarting
	case !h.live && h.errText != "":
		return api.StatusError
	case !h.live:
		return api.StatusIdle
	case len(h.asks) > 0:
		return api.StatusWaiting
	case h.turn == agent.Compacting:
		return api.StatusCompacting
	case h.turn != agent.Idle:
		return api.StatusRunning
	}
	return api.StatusIdle
}

// summary is h's row; archived: it carries no shown marker.
func (h *Hosted) summary(o store.Overlay, archived bool) api.Session {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.summaryLocked(o, archived)
}

func (h *Hosted) summaryLocked(o store.Overlay, archived bool) api.Session {
	s := api.Session{
		ID: h.id, Agent: h.meta.Agent, Cwd: h.meta.Cwd, Name: o.Name, Title: h.titleLocked(),
		Status: h.status(), Hosted: true, Live: h.live,
		Pinned: o.Pinned, Archived: archived, Workspace: o.Workspace, Color: api.Color(o.Color), Order: o.Order,
		Launcher: h.meta.Launcher, Last: h.said.last, UpdatedAt: h.shownAt.UnixMilli(), CreatedAt: h.meta.Created,
		Computer: h.meta.Machine, Offline: h.offline(),
	}
	if s.Status == api.StatusCompacting && !h.turnSince.IsZero() {
		s.CompactingSince = h.turnSince.UnixMilli()
	}
	// At rest, its work going on: lit for the channel it said so in (the list's and the state's
	// WorkChannel are set only for one not at rest).
	if s.Status == api.StatusIdle && h.goesOn != "" {
		s.Background, s.WorkChannel = true, h.goesOn
	}
	s.Own = ownOf(s, o)
	return s
}

// titleLocked is h's title: as its record says, or, its agent a channel's member, its agent's
// name (SetMemberTitle); h.mu held.
func (h *Hosted) titleLocked() string {
	if f := h.m.titled.Load(); f != nil {
		if name, ok := (*f)(h.id); ok {
			return cmp.Or(name, agents.ModelName(api.SessionState{Session: api.Session{Agent: h.meta.Agent}, Model: h.model}))
		}
	}
	return h.said.title
}

func (h *Hosted) state(o store.Overlay, archived bool) api.SessionState {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := api.SessionState{Session: h.summaryLocked(o, archived), Asks: slices.Clone(h.asks), Tasks: slices.Clone(h.tasks), Model: h.model, Mode: h.mode, End: h.end, Proc: h.proc, Error: h.errText,
		Effort: h.effort, Queue: slices.Clone(h.queue), Context: h.ctxSum, Tail: h.tail}
	// The channel it works for, as its list row says it: an Iridium it runs for lights that one alone.
	if work := h.m.working.Load(); work != nil && s.Status != api.StatusIdle {
		s.WorkChannel = (*work)(h.id)
	}
	if holders := h.m.turnHolders.Load(); holders != nil && s.Status != api.StatusIdle {
		s.TurnHolders, s.TurnRevoked = (*holders)(h.id)
	}
	h.m.markGone(&s.Session, false)
	if h.tokens != (api.InputTokens{}) {
		t := h.tokens
		s.Tokens = &t
	}
	s.ModelWait = h.modelWait
	s.Pick, s.EffortNow, s.Next, s.Preset = h.meta.Model, h.effortNow, h.next, h.preset
	if len(h.models) > 0 {
		s.Models = apiModels(h.models)
		settingsDefault(s.Models, h.applied.Default)
	}
	h.m.channelState(h.refLocked(), &s)
	api.NameModel(&s)
	if h.caps().Ultracode {
		u := &api.Ultracode{Available: true}
		if h.ultracode != nil {
			u.On = *h.ultracode
		}
		if a := h.applied; a.Known {
			u.On, u.Active, u.Available = a.Ultracode, a.UltracodeOn, a.UltracodeAvailable
		} else if h.appliedRead {
			u.Available = false // a CLI without get_settings: the driver refuses it
		}
		s.Ultracode = u
		s.Attached = append([]api.Attached{ultracodeAttached(u)}, s.Attached...)
	} else if keys := h.startKeysLocked(&s); keys != nil {
		s.Attached = append(keys, s.Attached...)
	}
	for _, c := range h.commandsLocked() {
		s.Commands = append(s.Commands, api.Command{Name: c.Name, Description: c.Description, ArgumentHint: c.ArgumentHint})
	}
	if info, ok := agents.Get(h.meta.Agent); ok {
		s.Modes = info.Caps.Modes
		if info.Caps.Effort {
			s.Efforts = info.Caps.Efforts
		}
	}
	for i := range s.Asks {
		s.Asks[i].Card = CardOf(h.id, s.Asks[i])
	}
	if s.Asks == nil {
		s.Asks = []api.Ask{}
	}
	if s.Queue == nil {
		s.Queue = []api.Queued{}
	}
	if s.Tasks == nil {
		s.Tasks = []api.Task{}
	}
	return s
}

func (h *Hosted) publish() {
	h.tellIdle()
	h.pubMu.Lock()
	if h.removed.Load() {
		h.pubMu.Unlock()
		return
	}
	s := h.state(h.m.o.Store.Overlay(h.id), !h.shown())
	h.m.o.Hub.Set("session:"+h.id, s)
	h.mu.Lock()
	changed := s.Status != h.lamp
	h.lamp = s.Status
	model := cmp.Or(s.Model, s.Pick)
	runsAs := model != h.modelWas
	h.modelWas = model
	h.mu.Unlock()
	h.pubMu.Unlock()
	if changed && !h.replaying.Load() {
		h.m.notify(Notice{Session: h.id, Kind: NoticeStatus, Status: s.Status})
	}
	if runsAs {
		h.m.notify(Notice{Session: h.id, Kind: NoticeModel})
	}
}

// Commands are the session's commands: those every agent has here (Iridium's /clear, and what
// the page or the driver does for any agent), then the others its agent's last handshake named.
// The common ones have no description: who shows them says it in its own language.
func (m *Manager) Commands(id string) ([]agent.Command, error) {
	h, err := m.get(id)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.commandsLocked(), nil
}

// commandsLocked is Commands; h.mu held.
func (h *Hosted) commandsLocked() []agent.Command {
	info, _ := agents.Get(h.meta.Agent)
	caps := info.Caps
	names := []string{"clear", "compact", "context"}
	if caps.Quota {
		names = append(names, "usage")
	}
	names = append(names, "model")
	if caps.Effort {
		names = append(names, "effort")
	}
	names = append(names, "mode")
	var out []agent.Command
	for _, n := range names {
		c := agent.Command{Name: n}
		if i := slices.IndexFunc(h.commands, func(a agent.Command) bool { return strings.TrimPrefix(a.Name, "/") == n }); i >= 0 && n != "clear" {
			c.ArgumentHint = h.commands[i].ArgumentHint
		}
		out = append(out, c)
	}
	for _, c := range h.commands {
		c.Name = strings.TrimPrefix(c.Name, "/")
		if !slices.Contains(names, c.Name) {
			out = append(out, c)
		}
	}
	return out
}

func describe(e *hold.Exit) string {
	if e == nil {
		return "unknown"
	}
	s := e.From
	if e.Code != nil {
		s += fmt.Sprintf(" exited %d", *e.Code)
	}
	if e.Signal != nil {
		s += " killed by " + *e.Signal
	}
	return s
}

// errTail is the last lines of err.log, for a crash's error.
func errTail(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, hold.FileErrLog))
	if err != nil || len(b) == 0 {
		return ""
	}
	if len(b) > 2000 {
		b = b[len(b)-2000:]
	}
	lines := strings.Split(strings.TrimSpace(string(bytes.ToValidUTF8(b, nil))), "\n")
	if len(lines) > 5 {
		lines = lines[len(lines)-5:]
	}
	return ": " + strings.Join(lines, " / ")
}

// readApplied asks process proc what it applies (agent.Caps.Applied: Claude's get_settings) and keeps
// it: the model in use, as a full id, the level, ultracode. Not on replay: it writes a request.
func (h *Hosted) readApplied(proc int) {
	if !h.caps().Applied {
		return
	}
	ctx, cancel := context.WithTimeout(h.m.ctx, 15*time.Second)
	defer cancel()
	a, err := h.drv.Applied(ctx)
	if err != nil {
		h.logf("reading the settings applied: %v", err)
		return
	}
	h.mu.Lock()
	// Its process ended meanwhile (ended cleared what it applied): its answer went with it.
	if h.proc != proc || !h.live {
		h.mu.Unlock()
		return
	}
	h.appliedRead = true
	if !a.Known {
		h.mu.Unlock()
		h.publish()
		return
	}
	h.applied = a
	if a.Model != "" {
		h.model = a.Model
	}
	if a.Effort != "" {
		h.effortNow = a.Effort
	}
	ran := h.ranLocked()
	h.mu.Unlock()
	ran()
	h.publish()
}

// RanKey is where the model the sessions of kind at machine last ran is kept (Store.Kept), for
// what a new one of an agent that names no default is expected to run.
func RanKey(kind api.Agent, machine string) string { return "ran:" + string(kind) + ":" + machine }

// EffortKey is where the level last picked for model (the id the agent runs it as) of kind at
// machine is kept: the effort a new session of that model is offered (AgentChoices.Picked). Per
// model (otae, 2026-11-30: Fable set to medium made every later Opus start at medium); the
// "ran-effort:<kind>:<machine>" kept before, an unset session's own level, is not read.
func EffortKey(kind api.Agent, machine, model string) string {
	return "effort:" + string(kind) + ":" + machine + ":" + model
}

// ranLocked keeps, when run, the model h runs now as its kind's last (RanKey), and a level a
// person picked for it since (effortPick) as that model's (EffortKey).
func (h *Hosted) ranLocked() func() {
	st, kind, machine, model, pick := h.m.o.Store, h.meta.Agent, h.meta.Machine, h.model, ""
	if model != "" && model != "default" {
		pick, h.effortPick = h.effortPick, ""
	}
	return func() {
		if st == nil || !api.KnownModel(model) {
			return
		}
		if key := RanKey(kind, machine); st.Kept(key) != model {
			_ = st.Keep(key, model)
		}
		if key := EffortKey(kind, machine, model); pick != "" && st.Kept(key) != pick {
			_ = st.Keep(key, pick)
		}
	}
}

// holderWait is how long a holder just started has to open its input pipe.
var holderWait = 10 * time.Second

// waitHolder waits for the holder of unit to read its input (in), or to have ended (its exit file,
// read after). Neither within holderWait: its unit still there, nothing (slow, it goes on as
// before); gone, an error saying how it was run and where what it wrote is (Launcher.Where), for
// one that never came up (2026-12-16: a container's ir took hold as one of
// its own commands and ended, and only "no holder reads the input pipe" was said, later).
func waitHolder(ctx context.Context, in *hold.Input, dir string, l platform.Launcher, unit string) error {
	return hold.WaitInput(ctx, in, dir, l, unit, holderWait)
}
