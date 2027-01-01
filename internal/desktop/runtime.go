package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/cuhost"
	"github.com/kumoSleeping/iridium/internal/handoff"
	"github.com/kumoSleeping/iridium/internal/install"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/update"
	"github.com/kumoSleeping/iridium/internal/version"
)

// serverEnv carries the server's process ID to the runtime started again in place on a new
// binary (keepsServer), which takes it over.
const serverEnv = "IRIDIUM_RUNTIME_SERVER"

// The runtime (docs/app.md "运行时"): ir as started (ir start), the user's service. It holds what
// the settings (the app's config, app.json) say, followed live as they change (the window's
// switches, ir server, a join made or taken away): this computer's Iridium, a child process (iridium
// serve) while it is on, and the joins to other Iridiums. The window is only a face on it: closing
// or quitting the window leaves both running; ir stop ends them.

// RuntimeOptions are the runtime's.
type RuntimeOptions struct {
	Config string // this computer's Iridium's config file (iridium serve -config)
	Logf   func(string, ...any)
}

// Runtime runs till ctx ends.
func Runtime(ctx context.Context, o RuntimeOptions) int {
	logf := o.Logf
	self, err := update.OwnExe()
	if err != nil {
		logf("runtime: %v", err)
		return 1
	}
	selfFile, _ := openSelf(self)
	if selfFile != nil {
		defer selfFile.Close()
	}
	// The joins follow their Iridiums' release only where no window of the app can be (a server
	// with no screen, an executor alone): elsewhere the app updates the binary itself from GitHub
	// (selfupdate.go, kumo, 2026-11-26), and this loop starts again on it.
	c, _ := loadConfig()
	cuh := cuhost.New()
	cuh.SetEnabled(c.icuEnabled())
	cuh.Ask = AskRights
	j := &Joins{Logf: logf, CUHost: cuh, Record: &Record{Kind: "runtime"}, Update: c.NoServer && !CanShow(), Settings: true}
	j.Ask = func(ctx context.Context, server, q string) bool {
		return askWindow(ctx, server, "", []executor.Item{{Kind: "text", Value: q}})[0]
	}
	j.AskEach = func(ctx context.Context, server, by string, items []executor.Item) []bool {
		return askWindow(ctx, server, by, items)
	}
	j.WidenedCU = func(server string, shell, cu bool, roots []string) {
		_, _ = updateConfig(func(c *Config) {
			if s := c.server(server); s != nil {
				applyWidenedCU(s, shell, cu, roots)
			}
		})
	}
	recordChanged := make(chan struct{}, 1)
	srv := &child{argv: []string{self, "serve", "-config", o.Config}, logf: logf, onChange: func() {
		select {
		case recordChanged <- struct{}{}:
		default:
		}
	}}
	if d, err := runDir(); err == nil && os.MkdirAll(d, 0o700) == nil {
		srv.next = filepath.Join(d, "server.next")
	}
	endRuntimes(logf)
	stopCapSock := serveRuntimeCaptures(ctx, cuh, logf)
	defer stopCapSock()
	handoverFor := func(pid int) func() bool {
		if !c.serverOn() || !version.Tagged() {
			return nil
		}
		return func() bool { return requestHandover(ctx, o.Config, pid) }
	}
	if v := os.Getenv(serverEnv); v != "" {
		_ = os.Unsetenv(serverEnv) // not the next children's
		if pid, err := strconv.Atoi(v); err == nil {
			srv.adopt = pid
			go srv.checkVersion(askUpdate(o.Config, 3*time.Minute), handoverFor(pid), func() { prepareLocalRestart(ctx, o.Config, pid) }, 2*time.Second, time.Minute)
		}
	} else if pid := leftServer(askUpdate(o.Config, 3*time.Minute)); pid != 0 {
		// The runtime before this one ended without a word (the service restarted: schtasks /End
		// leaves its children running), its server going on with nothing to look after it, on its
		// address: taken over as one handed on is (otae-c #498: a server of before ran on for
		// hours, the app's version never came).
		logf("runtime: server %d of a runtime that ended taken over", pid)
		srv.adopt = pid
		go srv.checkVersion(askUpdate(o.Config, 3*time.Minute), handoverFor(pid), func() { prepareLocalRestart(ctx, o.Config, pid) }, 2*time.Second, time.Minute)
	}
	defer srv.stop()
	defer j.Stop()
	j.Record.Exe = self
	j.Record.save(nil)
	LoginPath(ctx, logf) // before the server and the joins, which start with it
	linkChanges := make(chan struct{}, 1)
	go watchPeerLinks(ctx, o.Config, linkChanges, logf)
	var seen time.Time
	exeTime := modTime(self)
	var checkedTime time.Time
	var deferredTime time.Time
	held := false    // replaced by one macOS has not let open: said once
	waiting := false // replaced while processes run here: said once
	for {
		if p, err := configPath(); err == nil {
			if t := modTime(p); !t.Equal(seen) || seen.IsZero() {
				seen = t
				c, err := loadConfig()
				if err != nil {
					logf("runtime: settings: %v", err)
				} else {
					mode := c.effectiveServerMode()
					switch mode {
					case "full":
						srv.setArgv([]string{self, "serve", "-config", o.Config})
						srv.want(true)
					case "link":
						srv.setArgv([]string{self, "serve", "-mode", "link", "-config", o.Config})
						srv.want(true)
					default:
						srv.want(false)
					}
					icuState, icuTarget := cuh.State()
					j.mu.Lock()
					j.Record.Server, j.Record.ServerError, j.Record.ServerMode, j.Record.ServerPID = srv.state(), srv.serverError(), mode, srv.server()
					j.Record.ICUState, j.Record.ICUTarget, j.Record.ICUMemBytes = icuState, icuTarget, cuh.MemoryBytes()
					j.mu.Unlock()
					j.Sync(joinsOf(c))
					select {
					case linkChanges <- struct{}{}:
					default:
					}
				}
			}
		}
		// Replaced by an update: the new one takes over (the joins start again under it), once
		// the agents and command lines its joins started are not at work (a restart ends them, a
		// turn at work cut with them; 2026-12-01): agents idle between turns, as their Iridium
		// says, end with it and are started again at their next message (2026-12-03). One macOS has not let open yet waits till the app is
		// opened once: run now, it would only bring up Gatekeeper's warning and end, and launchd
		// would run it again and again.
		if t := modTime(self); !t.Equal(exeTime) && time.Since(t) > 3*time.Second {
			if unopened(self) {
				if !held {
					logf("runtime: %s replaced by one macOS has not let open yet: this one goes on till the app is opened", self)
					held = true
				}
			} else {
				if !t.Equal(checkedTime) {
					action, seenTime, restored, why := guardReplacement(ctx, self, selfFile, install.DatabaseSchema(o.Config), logf)
					switch action {
					case guardBlock:
						exeTime, checkedTime, deferredTime, held, waiting = seenTime, time.Time{}, time.Time{}, false, false
						if restored {
							srv.blockExe(time.Time{})
						} else {
							srv.blockExe(seenTime)
						}
					case guardAllow:
						srv.blockExe(time.Time{})
						checkedTime, deferredTime = t, time.Time{}
					case guardDefer:
						if !t.Equal(deferredTime) {
							logf("runtime: %s replacement probe failed (%s): deferring handover", self, why)
							deferredTime = t
						}
					}
				}
				if !t.Equal(exeTime) && t.Equal(checkedTime) {
					if n := j.Busy(); n > 0 {
						if !waiting {
							logf("runtime: %s replaced: starting it again once its %d processes at work are done", self, n)
							waiting = true
						}
					} else {
						logf("runtime: %s replaced: starting it again", self)
						j.Stop()
						// The server goes on, taken over by the runtime started again: it starts again on
						// the new binary itself as its update has it, its sockets kept (docs/public.md
						// "更新不断连"). Stopped here as well, the address had nothing behind it for a
						// minute after each update (502; 2026-12-05).
						if pid := srv.server(); pid != 0 {
							reexecKeeping(self, append(withoutEnv(os.Environ(), serverEnv), serverEnv+"="+strconv.Itoa(pid)))
							prepareLocalRestart(ctx, o.Config, pid)
						}
						srv.stop()
						reexec(self)
						exeTime, checkedTime, deferredTime, held, waiting = t, time.Time{}, time.Time{}, false, false
					}
				}
			}
		}
		icuState, icuTarget := cuh.State()
		j.mu.Lock()
		j.Record.Server, j.Record.ServerError, j.Record.ServerPID = srv.state(), srv.serverError(), srv.server()
		j.Record.ICUState, j.Record.ICUTarget, j.Record.ICUMemBytes = icuState, icuTarget, cuh.MemoryBytes()
		j.mu.Unlock()
		j.Save()
		select {
		case <-ctx.Done():
			return 0
		case <-recordChanged:
		case <-time.After(2 * time.Second):
		}
	}
}

// joinsOf is the settings with only the Iridiums joined: never this computer's own.
func joinsOf(c Config) Config {
	out := c
	out.Servers = nil
	for _, s := range c.Servers {
		if !s.Local {
			out.Servers = append(out.Servers, s)
		}
	}
	return out
}

func modTime(p string) time.Time {
	if fi, err := os.Stat(p); err == nil {
		return fi.ModTime()
	}
	return time.Time{}
}

// child is this computer's Iridium as the runtime's child: started while wanted, started again
// (after a pause) if it ends on its own, stopped when not wanted.
type child struct {
	argv     []string
	logf     func(string, ...any)
	onChange func()
	poll     time.Duration // program-file check interval when paused on ExitSchemaNewer (tests override)

	mu          sync.Mutex
	on          bool
	proc        *os.Process
	done        chan struct{}
	wake        chan struct{}
	serverErr   string
	blockedTime time.Time // modTime of an on-disk binary blocked without restoring
	held        bool      // waiting for macOS to let the program open: said once (loop's own)
	adopt       int       // a server to be taken over: the runtime before this one's (serverEnv), or the one it handed over to
	next        string    // where a server handing over says to which process (handoff.NextEnv)
}

func (c *child) changed() {
	if c.onChange != nil {
		c.onChange()
	}
}

func (c *child) serverError() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.serverErr
}

// blockExe records (or clears, when zero) the modTime of an on-disk binary blocked without
// restoring, so child refuses to launch that file while the running server stays unaffected.
func (c *child) blockExe(mt time.Time) {
	c.mu.Lock()
	c.blockedTime = mt
	c.mu.Unlock()
}

func (c *child) blockedExeLocked(exe string) bool {
	if c.blockedTime.IsZero() {
		return false
	}
	mt := modTime(exe)
	if mt.IsZero() {
		return false
	}
	if !mt.Equal(c.blockedTime) {
		c.blockedTime = time.Time{}
		return false
	}
	return true
}

func (c *child) state() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.on:
		return "已关闭"
	case c.serverErr != "":
		return "未运行"
	case c.proc != nil:
		return "运行中"
	}
	return "启动中"
}

// pid is the server's process ID while it runs, else 0.
func (c *child) pid() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.proc == nil {
		return 0
	}
	return c.proc.Pid
}

// server is the server's process ID: the one running, or the one to be taken over; else 0.
func (c *child) server() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.proc != nil {
		return c.proc.Pid
	}
	return c.adopt
}

func (c *child) setArgv(argv []string) {
	c.mu.Lock()
	same := slices.Equal(c.argv, argv)
	wasOn := c.on
	if !same {
		c.argv = slices.Clone(argv)
	}
	c.mu.Unlock()
	if !same && wasOn {
		c.want(false)
		c.want(true)
	}
}

func (c *child) want(on bool) {
	c.mu.Lock()
	was := c.on
	c.on = on
	adopt := 0
	clearErr := false
	if on && !was {
		c.wake = make(chan struct{})
	}
	if !on {
		adopt, c.adopt = c.adopt, 0
		if c.serverErr != "" {
			c.serverErr = ""
			clearErr = true
		}
		if c.wake != nil {
			close(c.wake)
			c.wake = nil
		}
	}
	c.mu.Unlock()
	if clearErr {
		c.changed()
	}
	if on && !was {
		go c.loop()
	}
	if !on {
		// One to be taken over and not yet (just handed over to, or the loop not come to it):
		// ended too, not left running beside the next one started, which would find the
		// daemon's lock taken.
		endPID(adopt)
		c.kill()
	}
}

func (c *child) stop() { c.want(false) }

// endPID asks process pid (0: none) to end, if it runs.
func endPID(pid int) {
	if pid == 0 || !alive(pid) {
		return
	}
	if p, err := os.FindProcess(pid); err == nil {
		terminate(p)
	}
}

func (c *child) kill() {
	c.mu.Lock()
	p, done := c.proc, c.done
	c.mu.Unlock()
	if p == nil {
		return
	}
	terminate(p)
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		_ = p.Kill()
		<-done
	}
}

// start is the server's process: the one taken over, if it runs; else one started now. wait
// waits for it to end.
func (c *child) start() (p *os.Process, wait func() error, err error) {
	if pid := c.adopt; pid != 0 {
		c.adopt = 0
		if p, err := os.FindProcess(pid); err == nil && alive(pid) {
			c.logf("runtime: server %d taken over", pid)
			return p, func() error { _, err := p.Wait(); return err }, nil
		}
	}
	cmd := exec.Command(c.argv[0], c.argv[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if c.next != "" {
		cmd.Env = append(withoutEnv(os.Environ(), handoff.NextEnv), handoff.NextEnv+"="+c.next)
	}
	quiet(cmd)
	cmd, err = startServer(cmd)
	if err != nil {
		return nil, nil, err
	}
	return cmd.Process, cmd.Wait, nil
}

func (c *child) loop() {
	for {
		c.mu.Lock()
		if !c.on || c.proc != nil {
			c.mu.Unlock()
			return
		}
		if c.adopt == 0 && unopened(c.argv[0]) {
			// Replaced by one macOS has not let open: started, it would only bring up the warning.
			c.mu.Unlock()
			if !c.held {
				c.logf("runtime: server: %s not let open by macOS yet: waiting till the app is opened", c.argv[0])
				c.held = true
			}
			time.Sleep(5 * time.Second)
			continue
		}
		if c.adopt == 0 && c.blockedExeLocked(c.argv[0]) {
			exe := c.argv[0]
			blockedAt := c.blockedTime
			c.serverErr = ServerErrorDatabaseNewer
			c.held = false
			c.mu.Unlock()
			c.changed()
			c.logf("runtime: server: %s cannot open newer database: waiting for program update", exe)
			if !c.waitProgramChange(exe, blockedAt) {
				return
			}
			continue
		}
		c.held = false
		p, wait, err := c.start()
		if err != nil {
			c.mu.Unlock()
			c.logf("runtime: server: %v", err)
			time.Sleep(5 * time.Second)
			continue
		}
		done := make(chan struct{})
		c.proc, c.done = p, done
		c.mu.Unlock()
		err = wait()
		close(done)
		// Handed over to another process (Windows: an update's restart is a process of its own):
		// that one taken over, not another started beside it; ended, if not wanted meanwhile.
		nx := 0
		if c.next != "" {
			if n := handoff.ReadNext(c.next, p.Pid); n != 0 && alive(n) {
				nx = n
			}
		}
		c.mu.Lock()
		c.proc = nil
		on := c.on
		if on {
			c.adopt = nx
		}
		c.mu.Unlock()
		if !on {
			endPID(nx)
			return
		}
		if nx != 0 {
			c.logf("runtime: server %d handed over to %d", p.Pid, nx)
			continue
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == ExitSchemaNewer {
			c.mu.Lock()
			c.serverErr = ServerErrorDatabaseNewer
			exe := c.argv[0]
			c.mu.Unlock()
			c.changed()
			c.logf("runtime: server cannot open newer database (%v): waiting for program update", err)
			if !c.waitProgramChange(exe, modTime(exe)) {
				return
			}
			continue
		}
		c.mu.Lock()
		blocked := c.adopt == 0 && c.blockedExeLocked(c.argv[0])
		c.mu.Unlock()
		if blocked {
			continue
		}
		c.logf("runtime: server ended (%v): starting it again", err)
		time.Sleep(2 * time.Second)
	}
}

func (c *child) waitProgramChange(exe string, failedAt time.Time) bool {
	poll := c.poll
	if poll <= 0 {
		poll = 2 * time.Second
	}
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		c.mu.Lock()
		if !c.on {
			c.mu.Unlock()
			return false
		}
		wake := c.wake
		c.mu.Unlock()
		select {
		case <-wake:
			return false
		case <-t.C:
			if mt := modTime(exe); !mt.Equal(failedAt) {
				c.mu.Lock()
				c.serverErr = ""
				if c.blockedTime.Equal(failedAt) {
					c.blockedTime = time.Time{}
				}
				on := c.on
				c.mu.Unlock()
				c.changed()
				return on
			}
		}
	}
}

// requestHandover asks only the inherited server to switch in place, keeping
// its sockets. Retry only a busy updater. Older servers do not have this
// route and keep the original grace period.
func requestHandover(ctx context.Context, path string, pid int) bool {
	cfg, err := config.Load(path)
	if err != nil {
		return false
	}
	hc := socketClient(cfg.SocketPath(), 12*time.Second)
	defer hc.CloseIdleConnections()
	url := "http://ir/v1/internal/update/runtime?pid=" + strconv.Itoa(pid) + "&version=" + version.Version
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		return false
	}
	resp, err := hc.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusServiceUnavailable
}

// prepareLocalRestart asks the local daemon over its unix socket to notify online Link peers and
// reject redials with 503 starting before an update restart tears down the process.
func prepareLocalRestart(ctx context.Context, path string, pid int) {
	cfg, err := config.Load(path)
	if err != nil {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	hc := socketClient(cfg.SocketPath(), 2500*time.Millisecond)
	defer hc.CloseIdleConnections()
	u := "http://ir/v1/internal/update/runtime?prepare=1&pid=" + strconv.Itoa(pid)
	req, err := http.NewRequestWithContext(pctx, http.MethodPost, u, nil)
	if err != nil {
		return
	}
	resp, err := hc.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}

// checkVersion: the server taken over is to run this binary's version once it has started again
// on it (its update does that); one that does not (the binary replaced by other means, the server
// not told) is stopped, and started again on this one. ask is the server's update state, asked
// every so often. Not while its update is going on (the binary put in place, signed, the server
// starting again: the version still the old one's), nor before another version has been said
// for hold: stopped then, the gap an update without one closes came back, and a stop landing
// after the server's restart ended the new one.
func (c *child) checkVersion(ask func() (api.UpdateState, error), handover func() bool, beforeKill func(), every, hold time.Duration) {
	var since time.Time // another version said, no update going on, since
	// Asked till it answers: a server starting again holds what is asked till it serves.
	for end := time.Now().Add(5 * time.Minute); time.Now().Before(end); time.Sleep(every) {
		c.mu.Lock()
		gone := c.proc == nil && c.adopt == 0
		c.mu.Unlock()
		if gone {
			return
		}
		st, err := ask()
		switch {
		case err != nil:
			continue
		case st.Current == version.Version:
			return
		case st.Phase == "restarting":
			since = time.Time{}
			continue
		case since.IsZero():
			since = time.Now()
		}
		if handover != nil && st.Current != "" && (st.Phase == "idle" || st.Phase == "failed") {
			if !handover() {
				handover = nil
			}
			continue
		}
		if time.Since(since) >= hold {
			c.logf("runtime: server taken over runs %s, not %s: starting it again", st.Current, version.Version)
			if beforeKill != nil {
				beforeKill()
			}
			c.kill()
			return
		}
	}
}

// endRuntimes ends the other runtimes running here and waits till they have gone: one runtime
// here, for the joins and this computer's Iridium. On Windows a runtime started again on a new
// binary is a process apart, which the logon task takes as ended: ir start (schtasks /End, /Run)
// left it running and started a second beside it, its joins refused and its server ending again
// and again on the first's lock (otae-c #1148). Their servers go on, taken over (leftServer). Not
// one kept by a service of before (JoinsOnly): that is the server's own process.
func endRuntimes(logf func(string, ...any)) {
	d, err := runDir()
	if err != nil {
		return
	}
	ents, _ := os.ReadDir(d)
	var ended []int
	for _, e := range ents {
		var r Record
		b, err := os.ReadFile(filepath.Join(d, e.Name()))
		if err != nil || json.Unmarshal(b, &r) != nil || r.Kind != "runtime" || r.JoinsOnly || r.PID == 0 || r.PID == os.Getpid() {
			continue
		}
		if !runtimeProcess(r.PID, r.Since) {
			continue
		}
		logf("runtime: another runtime here (%d): ended", r.PID)
		endPID(r.PID)
		ended = append(ended, r.PID)
	}
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if !slices.ContainsFunc(ended, alive) {
			return
		}
	}
}

// leftServer is the server a runtime that ended left running here (0: none): when the answering
// daemon reports its PID over the local socket, adopt it only if it is runtime-managed (never a
// user's foreground `ir serve`); older daemons that omit PID fall back to the ended runtime record.
func leftServer(ask func() (api.UpdateState, error)) int {
	st, err := ask()
	if err != nil {
		return 0
	}
	if st.PID > 0 {
		if st.Managed && st.PID != os.Getpid() && alive(st.PID) {
			return st.PID
		}
		return 0
	}
	d, err := runDir()
	if err != nil {
		return 0
	}
	ents, _ := os.ReadDir(d)
	for _, e := range ents {
		var r Record
		b, err := os.ReadFile(filepath.Join(d, e.Name()))
		if err != nil || json.Unmarshal(b, &r) != nil || r.Kind != "runtime" || r.PID == 0 || r.PID == os.Getpid() {
			continue
		}
		if !alive(r.PID) && r.ServerPID != 0 && alive(r.ServerPID) {
			return r.ServerPID
		}
	}
	return 0
}

// askUpdate asks the server of the config at cfgPath its update state, on its socket.
func askUpdate(cfgPath string, timeout time.Duration) func() (api.UpdateState, error) {
	var hc *http.Client
	return func() (api.UpdateState, error) {
		var st api.UpdateState
		if hc == nil {
			cfg, err := config.Load(cfgPath)
			if err != nil {
				return st, err
			}
			hc = socketClient(cfg.SocketPath(), timeout)
		}
		resp, err := hc.Get("http://ir/v1/internal/update")
		if err != nil {
			return st, err
		}
		defer resp.Body.Close()
		err = json.NewDecoder(resp.Body).Decode(&st)
		return st, err
	}
}

// withoutEnv is env without name's.
func withoutEnv(env []string, name string) []string {
	out := env[:0:0]
	for _, e := range env {
		if !strings.HasPrefix(e, name+"=") {
			out = append(out, e)
		}
	}
	return out
}

// applyWidenedCU updates Server config after an executor grant. When roots is the empty no-fs
// sentinel (files/shell disabled), s.Roots and s.NoShell are preserved intact so re-enabling
// restores the previous folder restriction instead of widening to all folders.
func applyWidenedCU(s *Server, shell, cu bool, roots []string) {
	if executor.IsNoFSRoots(roots) {
		if shell {
			s.Off = false
			s.NoShell = false
			s.CU = cu
			s.StandbyOff = false
			return
		}
		s.Off = true
		s.CU = cu
		s.Standby = true
		s.KeepAlive = true
		s.StandbyOff = false
		return
	}
	s.Off = false
	s.StandbyOff = false
	s.NoShell, s.CU, s.Roots = !shell, cu, roots
}
