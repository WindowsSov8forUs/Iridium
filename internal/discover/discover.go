// Package discover finds the sessions on disk (plan "会话", "数据"): every agent's transcripts,
// Claude's registry of live processes (~/.claude/sessions/<pid>.json) and the agents running
// now (/proc). The list is the disk's; the index of it is kept in memory, built at start, kept
// up by inotify and a light periodic look. Read-only: it never writes an agent's files.
//
// A session is in the list only while it carries a shown marker (shown.go): activity sets it.
// Each session shown for the first time is put in a workspace, once (the store remembers): the
// workspace of the session that started it; else the one that holds a session of the same
// folder, or of the nearest folder above, or is that folder; else none (未归类). One the user
// moved stays.
package discover

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// ErrBusy: another process uses the session, so Iridium must not resume it.
var ErrBusy = errors.New("the session runs elsewhere")

type Options struct {
	ClaudeDir  string // ~/.claude
	CodexHome  string // $CODEX_HOME, else ~/.codex
	PiSessions string // ~/.pi/agent/sessions
	DshHome    string // $DSH_HOME, else ~/.dsh
	AgyHome    string // ~/.gemini/antigravity-cli
	Store      *store.Store
	Hub        *hub.Hub // given the carried state "guilds"; may be nil
	Procs      Procs    // nil: the system's (/proc on Linux, sysctl on macOS)
	UID        int      // whose processes count; -1: this process's
	Logf       func(string, ...any)
	// OnChange is told which sessions' rows may have changed, nil for the list as a whole
	// (workspaces). Called at most once per Settle.
	// Home: the user's home folder; a group of it (or of /) holds only the sessions right in it.
	Home     string
	OnChange func(ids []string)
	Rescan   time.Duration // how often the directories are looked at whole; 0 is a minute
	ProcScan time.Duration // how often /proc is looked at; 0 is 3s
	Settle   time.Duration // changes are told together after this; 0 is 200ms
	// State: Iridium's state directory, where what other machines' dsh has is kept (remote.go);
	// RemoteScan: how often what is kept of machines whose app is gone is dropped, 0 is 30s.
	State      string
	RemoteScan time.Duration
}

// Defaults are the agents' own places, as the config and the environment say.
func Defaults(cfg config.Config) Options {
	home, _ := os.UserHomeDir()
	o := Options{
		Home:       home,
		ClaudeDir:  cfg.ClaudeDir(),
		CodexHome:  filepath.Join(home, ".codex"),
		PiSessions: filepath.Join(home, ".pi", "agent", "sessions"),
		DshHome:    filepath.Join(home, ".dsh"),
		AgyHome:    filepath.Join(home, ".gemini", "antigravity-cli"),
		State:      cfg.StatePath(),
		UID:        -1,
	}
	if d := os.Getenv("CODEX_HOME"); d != "" {
		o.CodexHome = d
	}
	if d := os.Getenv("PI_CODING_AGENT_DIR"); d != "" {
		o.PiSessions = filepath.Join(d, "sessions")
	}
	if d := os.Getenv("PI_CODING_AGENT_SESSION_DIR"); d != "" {
		o.PiSessions = d
	}
	if d := os.Getenv("DSH_HOME"); d != "" {
		o.DshHome = d
	}
	return o
}

// entry is one transcript in the index.
type entry struct {
	onDisk
	glimpse
	size  int64
	mtime time.Time
	// machine: the executor whose dsh session it is (remote.go), "" for this one's; there: the
	// transcript's path there, path its mirror here.
	machine, there string
}

// running is an agent process of a session.
type running struct {
	pid      int
	start    uint64
	agent    api.Agent
	launcher string // the session that started it, if known
	ours     bool   // Iridium hosts it: IRIDIUM_SESSION is its own id; or a local executor's own process (Hub.LocalPIDs) holds it
	name     string // Claude: the name the user gave it
	needs    string // Claude: what it waits on you for in its terminal, if it does
	term     string // the web terminal it runs in (IRIDIUM_TERM, else a terminal's process above it); "" none
}

type Index struct {
	o      Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	w      *fsnotify.Watcher
	kick   chan struct{} // look at /proc now

	scanMu sync.Mutex // one scan at a time

	mu        sync.Mutex
	entries   map[string]*entry  // by session id
	running   map[string]running // by session id
	launchers map[string]string  // every launcher seen, by session id, kept after it exits
	files     map[string]*transcript.File
	changed   map[string]bool
	notifying bool // a batch has left changed but OnChange has not finished
	whole     bool // the list as a whole changed
	regroup   bool // the groups alone changed (a computer came or went: Workspace.Offline)

	// computerNames: each computer's name by its app ID (SetNames).
	computerNames atomic.Pointer[func(id string) string]

	namesMu sync.Mutex
	names   map[string]string // Codex's thread names
	namesAt time.Time
	dshKeys map[string]string

	aliasMu sync.Mutex
	alias   func(hosted string) string

	// The web terminals' CLI agents (SetCLI): the terminals' processes, and who is told of them.
	cliMu    sync.Mutex
	termPIDs func() map[int]string
	onCLI    func([]CLI)

	flatMu sync.Mutex
	flat   map[string]bool // the folders of groups split (SplitWorkspace), as rootsOf last read them

	sinceOnce sync.Once
	since     int64 // when Iridium began watching (ms)

	// Other machines' dsh (remote.go).
	hub *remote.Hub
	// hosts: hostPIDs as a test says (nil: the hub's).
	hosts     func() map[int]bool
	remoteMu  sync.Mutex
	remotes   map[string]*dshAt      // by machine
	scanLocks map[string]*sync.Mutex // by machine
	fetchMu   sync.Mutex
	fetched   map[string]time.Time // by session
	// open: the sessions open in each machine's own dsh (DSH Desktop), as it last said; x.mu.
	open map[string]map[string]bool
	// busy: of those, the ones whose agent there runs now; x.mu.
	busy map[string]map[string]bool
	// filed: the sessions in one of DSH Desktop's workspaces at each machine, as its registry
	// last read had them (none for a machine whose registry is not known); x.mu.
	filed map[string]map[string]bool

	// This computer's DSH Desktop (dshsync.go).
	syncMu sync.Mutex
	sync   *syncState
	reg    localRegistry
}

// SetAlias tells the index the agent's own id of a session Iridium hosts under another (Codex's
// thread: Iridium's id is made before Codex makes the thread), "" for none: a process whose
// IRIDIUM_SESSION is the hosted id runs that agent session as Iridium's own. f must not call the
// index.
func (x *Index) SetAlias(f func(hosted string) string) {
	x.aliasMu.Lock()
	x.alias = f
	x.aliasMu.Unlock()
}

func (x *Index) aliasOf(hosted string) string {
	x.aliasMu.Lock()
	f := x.alias
	x.aliasMu.Unlock()
	if f == nil || hosted == "" {
		return ""
	}
	return f(hosted)
}

func New(o Options) *Index {
	if o.Procs == nil {
		o.Procs = defaultProcs()
	}
	if o.UID < 0 {
		o.UID = os.Getuid()
	}
	if o.Logf == nil {
		o.Logf = log.Printf
	}
	if o.Rescan == 0 {
		o.Rescan = time.Minute
	}
	if o.ProcScan == 0 {
		o.ProcScan = 3 * time.Second
	}
	if o.Settle == 0 {
		o.Settle = 200 * time.Millisecond
	}
	if o.RemoteScan == 0 {
		o.RemoteScan = 30 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Index{
		o: o, ctx: ctx, cancel: cancel, kick: make(chan struct{}, 1),
		entries: map[string]*entry{}, running: map[string]running{}, launchers: map[string]string{},
		files: map[string]*transcript.File{}, changed: map[string]bool{},
		dshKeys: map[string]string{},
		remotes: map[string]*dshAt{}, scanLocks: map[string]*sync.Mutex{}, fetched: map[string]time.Time{},
		open: map[string]map[string]bool{}, busy: map[string]map[string]bool{}, filed: map[string]map[string]bool{},
	}
}

// SetOnChange sets Options.OnChange; before Start.
func (x *Index) SetOnChange(f func(ids []string)) { x.o.OnChange = f }

// Start builds the index, then keeps it up until Close.
func (x *Index) Start() error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		x.o.Logf("discover: no inotify, looking every %s: %v", x.o.Rescan, err)
	}
	x.w = w
	x.dropStaleColors()
	if x.hub != nil && x.o.State != "" {
		x.loadRemote()
	}
	x.Scan()
	x.publishGuilds()
	x.wg.Add(2)
	go x.loop()
	go x.settle()
	if x.hub != nil && x.o.State != "" {
		x.wg.Add(1)
		go x.remoteLoop()
	}
	return nil
}

func (x *Index) Close() {
	x.cancel()
	if x.w != nil {
		x.w.Close()
	}
	x.wg.Wait()
}

// Scan looks at every directory and /proc now, and classifies what is new.
func (x *Index) Scan() {
	x.scanMu.Lock()
	defer x.scanMu.Unlock()
	// Watching begins with the first look, whether or not it finds anything: a transcript
	// written after it is activity, however long until a look finds it.
	x.watchingSince()
	x.scanDisk()
	x.scanProcs()
	x.classify()
}

// watch adds dir to inotify's, quietly: a directory gone or past the limit is still looked at
// by the periodic scan.
func (x *Index) watch(dir string) {
	if x.w != nil {
		_ = x.w.Add(dir)
	}
}

func (x *Index) loop() {
	defer x.wg.Done()
	rescan := time.NewTicker(x.o.Rescan)
	defer rescan.Stop()
	procs := time.NewTicker(x.o.ProcScan)
	defer procs.Stop()
	var events <-chan fsnotify.Event
	var errs <-chan error
	if x.w != nil {
		events, errs = x.w.Events, x.w.Errors
	}
	// Changed files and directories, looked at together a moment later: a turn writes many lines.
	dirty := map[string]bool{}
	var soon <-chan time.Time
	for {
		select {
		case <-x.ctx.Done():
			return
		case <-rescan.C:
			x.Scan()
		case <-procs.C:
			x.procsOnly()
		case <-x.kick:
			x.procsOnly()
		case err := <-errs:
			x.o.Logf("discover: inotify: %v", err)
		case ev := <-events:
			dirty[ev.Name] = true
			if soon == nil {
				soon = time.After(100 * time.Millisecond)
			}
		case <-soon:
			soon = nil
			paths := dirty
			dirty = map[string]bool{}
			x.touched(paths)
		}
	}
}

func (x *Index) procsOnly() {
	x.scanMu.Lock()
	defer x.scanMu.Unlock()
	x.scanProcs()
	x.classify()
}

// touched looks again at what inotify said changed: Claude's registry means /proc; a transcript,
// that file; a new directory, its files.
func (x *Index) touched(paths map[string]bool) {
	x.scanMu.Lock()
	defer x.scanMu.Unlock()
	procs := false
	dirs := map[string]bool{} // true: a directory made, whose own may be made already
	for p := range paths {
		if filepath.Dir(p) == filepath.Join(x.o.ClaudeDir, "sessions") {
			procs = true
			continue
		}
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			dirs[p] = true
		} else if d := filepath.Dir(p); !dirs[d] {
			dirs[d] = false
		}
	}
	fresh := false
	for d, made := range dirs {
		fresh = x.scanDir(d, made) || fresh
	}
	// A new session's launcher is known from its process: look at /proc before classifying it.
	if procs || fresh {
		x.scanProcs()
	}
	x.classify()
}

// ---- the directories ----

type source struct {
	dirs  func() []string
	files func(dir string) []onDisk
	roots func() []string // the directories above dirs, watched for new ones
}

func (x *Index) sources() []source {
	return []source{
		{x.claudeDirs, x.claudeIn, func() []string { return []string{filepath.Join(x.o.ClaudeDir, "projects")} }},
		{x.codexDirs, x.codexIn, func() []string {
			root := filepath.Join(x.o.CodexHome, "sessions")
			out := []string{root}
			for _, y := range subdirs(root) {
				out = append(out, y)
				out = append(out, subdirs(y)...)
			}
			return out
		}},
		{x.piDirs, x.piIn, func() []string { return []string{x.o.PiSessions} }},
		{x.dshDirs, x.dshIn, func() []string { return []string{filepath.Join(x.o.DshHome, "sessions")} }},
		{x.agyDirs, x.agyIn, func() []string {
			if x.o.AgyHome == "" {
				return nil
			}
			return []string{x.o.AgyHome}
		}},
	}
}

// scanDisk looks at every directory: transcripts new or changed are read again, gone ones go.
func (x *Index) scanDisk() {
	x.watch(filepath.Join(x.o.ClaudeDir, "sessions"))
	seen := map[string]bool{}
	for _, s := range x.sources() {
		for _, r := range s.roots() {
			x.watch(r)
		}
		for _, d := range s.dirs() {
			x.watch(d)
			for _, f := range s.files(d) {
				seen[f.id] = true
				x.look(f)
			}
			// dsh keeps each session in a directory of its own.
			if strings.HasPrefix(d, filepath.Join(x.o.DshHome, "sessions")+"/") {
				for _, sd := range subdirs(d) {
					x.watch(sd)
				}
			}
		}
	}
	x.mu.Lock()
	for id, e := range x.entries {
		if !seen[id] && e.machine == "" {
			delete(x.entries, id)
			delete(x.files, id)
			x.changed[id] = true
		}
	}
	x.mu.Unlock()
}

// scanDir looks at one directory inotify named: one of the agents' session directories, or one
// above them (a new day of Codex's, a new project). made: dir was just made, so session
// directories in it (Claude's <id>/subagents/, made at once) are looked at too, not yet watched.
// True if a session is new.
func (x *Index) scanDir(dir string, made bool) (fresh bool) {
	for _, s := range x.sources() {
		if roots := s.roots(); slices.Contains(roots, dir) {
			for _, r := range roots {
				x.watch(r)
			}
			for _, d := range s.dirs() {
				x.watch(d)
				for _, f := range s.files(d) {
					fresh = x.look(f) || fresh
				}
			}
			return fresh
		}
		matched := false
		for _, d := range s.dirs() {
			// dsh: a file in <project>/<session>/ is that project's.
			if d == dir || made && strings.HasPrefix(d, dir+"/") || filepath.Dir(dir) == d && strings.HasPrefix(d, filepath.Join(x.o.DshHome, "sessions")+"/") {
				matched = true
				x.watch(d)
				x.watch(dir)
				seen := map[string]bool{}
				for _, f := range s.files(d) {
					seen[f.path] = true
					fresh = x.look(f) || fresh
				}
				x.mu.Lock()
				for id, e := range x.entries {
					if e.machine == "" && (filepath.Dir(e.path) == d || filepath.Dir(filepath.Dir(e.path)) == d) && !seen[e.path] {
						if _, err := os.Stat(e.path); err != nil {
							delete(x.entries, id)
							delete(x.files, id)
							x.changed[id] = true
						}
					}
				}
				x.mu.Unlock()
			}
		}
		if matched {
			return fresh
		}
	}
	return false
}

// look reads a transcript again if it changed since the last look; true if it is new.
func (x *Index) look(f onDisk) bool {
	st, err := os.Stat(f.path)
	if err != nil {
		return false
	}
	x.mu.Lock()
	e := x.entries[f.id]
	same := e != nil && e.path == f.path && e.size == st.Size() && e.mtime.Equal(st.ModTime())
	x.mu.Unlock()
	if same {
		return false
	}
	// The same session in two files (a project folder copied under another path, the user's,
	// 2026-11-09): the one written last is it. Else each look would swap them, its folder and
	// time with them, and the longer one would bring it back from the archive.
	if e != nil && e.path != f.path {
		if o, err := os.Stat(e.path); err == nil && !newer(st.ModTime(), f.path, o.ModTime(), e.path) {
			return false
		}
	}
	g := x.glance(f)
	if e != nil && e.path == f.path && g.cwd == "" {
		g.cwd = e.cwd // read before; the head does not change
	}
	x.mu.Lock()
	x.entries[f.id] = &entry{onDisk: f, glimpse: g, size: st.Size(), mtime: st.ModTime()}
	x.changed[f.id] = true
	x.mu.Unlock()
	// A dsh session nothing was said in (DSH Desktop's new one, its settings alone) is no
	// activity: it shows once something is.
	if !x.desktopKept(f, g, st.ModTime(), e == nil) && !(f.agent == api.AgentDsh && g.last == nil && g.title == "") {
		x.activity(f.agent, f.id, st.Size(), st.ModTime(), e != nil && e.path == f.path && st.Size() > e.size)
	}
	return e == nil
}

// newer says whether a file of path a, changed at ta, comes before one of path b at tb: the
// later, or on the same time the path sorted last, so that the choice is the same every look.
func newer(ta time.Time, a string, tb time.Time, b string) bool {
	if !ta.Equal(tb) {
		return ta.After(tb)
	}
	return a > b
}

// ---- what is told ----

func (x *Index) settle() {
	defer x.wg.Done()
	t := time.NewTicker(x.o.Settle)
	defer t.Stop()
	for {
		select {
		case <-x.ctx.Done():
			return
		case <-t.C:
		}
		// A scan updates both the index and the shown markers. Hand its batch
		// to the list publisher only after both are visible.
		x.scanMu.Lock()
		x.mu.Lock()
		whole, regroup := x.whole, x.regroup
		ids := make([]string, 0, len(x.changed))
		for id := range x.changed {
			ids = append(ids, id)
		}
		x.changed, x.whole, x.regroup = map[string]bool{}, false, false
		notify := (len(ids) > 0 || whole) && x.o.OnChange != nil
		x.notifying = notify
		x.mu.Unlock()
		x.scanMu.Unlock()
		if whole || regroup {
			x.publishGuilds()
		}
		if notify {
			slices.Sort(ids)
			x.o.OnChange(ids)
			x.mu.Lock()
			x.notifying = false
			x.mu.Unlock()
		}
	}
}

// ListPending reports index changes that the session list publisher has not yet handled.
func (x *Index) ListPending() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.whole || len(x.changed) != 0 || x.notifying
}

// Changed says the list as a whole changed (workspaces): it is told at the next settle.
func (x *Index) Changed(ids ...string) {
	x.mu.Lock()
	for _, id := range ids {
		x.changed[id] = true
	}
	if len(ids) == 0 {
		x.whole = true
	}
	x.mu.Unlock()
}

// regrouped says the groups changed, not the sessions: they are told at the next settle.
func (x *Index) regrouped() {
	x.mu.Lock()
	x.regroup = true
	x.mu.Unlock()
}

// Sessions is every session found on disk, as the list has it; the overlay (names, pins,
// workspaces) is the session manager's to add.
func (x *Index) Sessions(context.Context) ([]api.Session, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := make([]api.Session, 0, len(x.entries))
	for _, e := range x.entries {
		out = append(out, x.row(e))
	}
	return out, nil
}

// loose: e is a dsh session at another machine in none of DSH Desktop's workspaces there (its
// 未分组), as far as its registry is known; a subagent never is. x.mu held.
func (x *Index) loose(e *entry) bool {
	filed, known := x.filed[e.machine]
	return e.machine != "" && known && !e.sub && !filed[e.id]
}

func (x *Index) row(e *entry) api.Session {
	s := api.Session{
		ID: e.id, Agent: e.agent, Cwd: e.cwd, Title: e.title, Status: api.StatusIdle,
		Last: e.last, UpdatedAt: e.mtime.UnixMilli(), Launcher: x.launcherOf(e),
		Subagent: e.sub, Parent: e.parent, Call: e.call, Done: e.sub && e.done, Workflow: e.flow,
	}
	if e.machine != "" {
		s.Computer, s.Offline = e.machine, true
		if x.hub == nil {
			// no executors served: what was found there before, away
		} else if mc := x.hub.Find(e.machine); mc != nil { // nil: not connected since Iridium started
			_, online := mc.Hello()
			s.Offline = !online
		}
		// Running in DSH Desktop there; one Desktop only has loaded (its writer lock held till it
		// quits) is not "elsewhere" once its agent is idle (the user, 2026-11-09): HeldElsewhere.
		if x.open[e.machine][e.id] && (x.busy[e.machine] == nil || x.busy[e.machine][e.id]) {
			s.Status, s.Live = api.StatusElsewhere, true
		}
		s.Loose = x.loose(e)
	}
	if r, ok := x.running[e.id]; ok && !r.ours {
		s.Status, s.Live, s.Needs = api.StatusElsewhere, true, r.needs
		if r.name != "" {
			s.Title = r.name
		}
	}
	return s
}

// launcherOf is the session that started e: a subagent's parent, else the one seen starting its
// process. x.mu is held.
func (x *Index) launcherOf(e *entry) string {
	if e.sub && e.parent != "" {
		return e.parent
	}
	return x.launchers[e.id]
}

// Found is session id as the list has it, and its transcript, read through the index in its
// agent's format (none for dsh's, for now); false if it is not on disk.
func (x *Index) Found(id string) (api.Session, *transcript.File, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	e := x.entries[id]
	if e == nil {
		return api.Session{}, nil, false
	}
	var f *transcript.File
	// One whose record Iridium keeps (agy) has none until it is taken up.
	if info, ok := agents.Get(e.agent); ok && !info.OwnRecord {
		if f = x.files[id]; f == nil || f.Path() != e.path {
			f = transcript.OpenAs(e.path, info.Format, x.o.Store.Sender)
			x.files[id] = f
		}
	}
	return x.row(e), f, true
}

// Free is nil when no process uses session id but Iridium's own, so Iridium may resume it:
// /proc is looked at afresh; Claude's registry must not have a live process of it; dsh's
// session lock and Codex's writer lock must be free.
func (x *Index) Free(id string) error {
	x.scanMu.Lock()
	x.scanProcs()
	x.scanMu.Unlock()
	x.mu.Lock()
	r, live := x.running[id]
	e := x.entries[id]
	x.mu.Unlock()
	if e != nil && e.machine != "" {
		// Open in DSH Desktop (dsh.open) is shown, not a bar: Desktop loads sessions it only shows
		// too, and one it did not hold before the executor came back was refused for good (the
		// user, 2026-11-08). dsh there holds its own writer lock: a resume it refuses says so.
		return nil
	}
	if live && !r.ours {
		return fmt.Errorf("%w (process %d)", ErrBusy, r.pid)
	}
	if live && x.hostPIDs()[r.pid] {
		return nil // held by a local executor that runs it in itself (DSH Desktop): driven through it
	}
	for _, c := range x.claudeRegistry() {
		if c.SessionID == id && x.alive(c) {
			return fmt.Errorf("%w (process %d)", ErrBusy, c.PID)
		}
	}
	var lock string
	switch {
	case e != nil && e.agent == api.AgentDsh:
		lock = filepath.Join(filepath.Dir(e.path), "session.lock")
	case e != nil && e.agent == api.AgentCodex:
		lock = filepath.Join(x.o.CodexHome, "thread-writer-locks", id+".lock")
	}
	if lock != "" && locked(lock) {
		return fmt.Errorf("%w (its lock is held)", ErrBusy)
	}
	return nil
}
