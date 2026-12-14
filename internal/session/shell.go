package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/cmdline"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// A command line run at a session's machine and folder, without its agent (docs/api.md "命令"):
// one holder each, in a hold directory "sh-<id>", started by the machine's launcher like an
// agent's, so an executor runs it the same way and its output comes back the same way. An agent's
// ir sh where no terminal opens runs to its end as a Run (RunLine): through run at an executor
// that speaks it (wire.CapRun), else such a holder.

var (
	ErrNoShell = errors.New("command lines do not run on that machine")
	ErrNoRun   = errors.New("no such run")
	// ErrNoPS: a PowerShell line asked of a Windows computer whose Iridium is from before ir ps
	// (no wire.CapRunPS): it would run it by cmd.exe.
	ErrNoPS = errors.New("its Iridium is older: no PowerShell lines")
)

// shellKeep: how long an ended run's output stays to be read.
const shellKeep = 10 * time.Minute

// ShellWait: how long a command line or a terminal at a computer not connected waits for it to
// come back.
var ShellWait = 10 * time.Second

// shellRead: the most of a run's output one read gives.
const shellRead = 64 << 10

type shellRun struct {
	dir, unit string
	computer  string // the computer's app ID it runs at, "" this one
	launcher  platform.Launcher
	ended     time.Time // when its end was seen; zero while it runs
}

type shells struct {
	mu   sync.Mutex
	runs map[string]*shellRun
}

var cdLine = regexp.MustCompile(`^cd(?:\s+(.*))?$`)

// ShellComputer is computer id at hub, connected and letting command lines run there, and what it
// said when it connected. Just gone, it may be back in a moment (a proxy's cut, a Mac waking): it
// is waited for, ShellWait at most. ErrOffline: not there, or not back; ErrNoShell: its owner keeps
// command lines off it. Every command line and terminal at a computer finds it so.
func ShellComputer(ctx context.Context, hub *remote.Hub, id string) (*remote.Machine, *wire.Hello, error) {
	if id == "" || hub == nil {
		return nil, nil, ErrOffline
	}
	mc := hub.Find(id)
	if mc == nil {
		return nil, nil, ErrOffline
	}
	hi, ok := mc.Await(ctx, ShellWait)
	if !ok {
		return nil, nil, ErrOffline
	}
	if !hi.ShellOn() {
		return nil, nil, ErrNoShell
	}
	return mc, hi, nil
}

// shellPlace is how a command line runs at a machine: its connection (nil: this one), launcher,
// environment, OS and home.
type shellPlace struct {
	mc       *remote.Machine
	launcher platform.Launcher
	env      []string
	os, home string
}

// shellAt is how a command line runs at machine ("" this one).
func (m *Manager) shellAt(ctx context.Context, machine string) (shellPlace, error) {
	if machine == "" {
		home, _ := os.UserHomeDir()
		return shellPlace{launcher: m.o.Launcher, env: m.agentEnv(), os: runtime.GOOS, home: home}, nil
	}
	mc, hi, err := ShellComputer(ctx, m.o.Remote, machine)
	if err != nil {
		return shellPlace{}, err
	}
	return shellPlace{mc: mc, launcher: mc.Launcher(), env: hi.Env, os: hi.OS, home: hi.Home}, nil
}

// Shell runs line at session id's machine, in cwd ("" the session's folder); "cd <dir>" runs
// nothing and answers the folder, once it is one there.
func (m *Manager) Shell(ctx context.Context, id, line, cwd string) (api.ShellStarted, error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return api.ShellStarted{}, errors.New("no command")
	}
	st, err := m.State(id)
	if err != nil {
		return api.ShellStarted{}, err
	}
	if cwd == "" {
		cwd = st.Session.Cwd
	}
	p, err := m.shellAt(ctx, st.Session.Computer)
	if err != nil {
		return api.ShellStarted{}, err
	}
	if c := cdLine.FindStringSubmatch(line); c != nil {
		dir := shellJoin(p.os, p.home, cwd, strings.Trim(strings.TrimSpace(c[1]), `"'`))
		if err := p.isDir(ctx, dir); err != nil {
			return api.ShellStarted{}, err
		}
		return api.ShellStarted{Cwd: dir}, nil
	}
	return m.startShell(ctx, st.Session.Computer, p.launcher, p.env, shellArgv(p.os, "", line, false), cwd)
}

// Run is a command line running, read to its end: what it writes as it writes it, then how it
// ended (Next); Stop ends it. *remote.Run at an executor that speaks run, a holder's run else.
type Run interface {
	ID() string
	Next(ctx context.Context) (remote.RunEvent, error)
	Stop(ctx context.Context) error
}

var _ Run = (*remote.Run)(nil)

// RunLine runs line at machine ("" this one) by shell with (cmdline's: "" its own), in cwd (""
// its home), to be read to its end (ir sh where no terminal opens; ir cmd, ir ps).
func (m *Manager) RunLine(ctx context.Context, machine, with, line, cwd string) (Run, error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil, errors.New("no command")
	}
	p, err := m.shellAt(ctx, machine)
	if err != nil {
		return nil, err
	}
	if err := cmdline.Fits(p.os, with); err != nil {
		return nil, err
	}
	if with == cmdline.PS && p.mc != nil && p.mc.Has(wire.CapRun) && !p.mc.Has(wire.CapRunPS) {
		return nil, ErrNoPS
	}
	sep := "/"
	if p.os == "windows" {
		sep = `\`
	}
	cwd = remote.Native(sep, p.home, cwd)
	if p.mc != nil && p.mc.Has(wire.CapRun) {
		r, err := p.mc.Run(ctx, with, line, cwd, nil)
		if err != nil {
			return nil, err
		}
		m.o.Logf("shell: running a command line at %s (%s)", machine, r.ID())
		return r, nil
	}
	st, err := m.startShell(ctx, machine, p.launcher, p.env, shellArgv(p.os, with, line, p.mc == nil), cwd)
	if err != nil {
		return nil, err
	}
	return &heldRun{m: m, id: st.Run}, nil
}

// heldRun is a holder's run (startShell) read as a Run: its output as ShellRead gives it.
type heldRun struct {
	m    *Manager
	id   string
	from int64
	exit *wire.RunExit // its end, once seen: given after its last output
	over bool          // its end was given
}

func (r *heldRun) ID() string { return r.id }

func (r *heldRun) Next(ctx context.Context) (remote.RunEvent, error) {
	for wait := 100 * time.Millisecond; ; wait = min(wait*3/2, time.Second) {
		switch {
		case r.over:
			return remote.RunEvent{}, io.EOF
		case r.exit != nil:
			r.over = true
			return remote.RunEvent{Exit: r.exit}, nil
		}
		o, err := r.m.ShellRead(r.id, r.from)
		if err != nil {
			return remote.RunEvent{}, err
		}
		r.from = o.Next
		if o.Done {
			r.exit = &wire.RunExit{Run: r.id, Code: o.Code, Error: o.Err}
			if o.Signal != "" {
				r.exit.Signal = &o.Signal
			}
		}
		if o.Data != "" {
			return remote.RunEvent{Data: o.Data}, nil
		}
		if r.exit != nil {
			continue
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return remote.RunEvent{}, ctx.Err()
		}
	}
}

func (r *heldRun) Stop(ctx context.Context) error { return r.m.ShellStop(ctx, r.id) }

// startShell starts argv in cwd with launcher (at computer, "" this one): a holder of its own.
func (m *Manager) startShell(ctx context.Context, computer string, launcher platform.Launcher, env []string, argv []string, cwd string) (api.ShellStarted, error) {
	m.sweepShells()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	run := "sh-" + hex.EncodeToString(b)
	unit := m.o.UnitPrefix + run
	dir := m.HoldDir(unit)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return api.ShellStarted{}, err
	}
	spec := hold.Spec{Argv: argv, Env: env, Cwd: cwd, StopGraceMS: 2000}
	if err := hold.Prepare(dir, spec); err != nil {
		return api.ShellStarted{}, err
	}
	u := platform.Unit{
		Name:        unit,
		Argv:        []string{m.o.Exe, "hold", dir},
		StopPost:    []string{m.o.Exe, "hold", "--stop-post", dir},
		StopTimeout: 10 * time.Second,
	}
	if err := launcher.Start(ctx, u); err != nil {
		_ = os.RemoveAll(dir)
		return api.ShellStarted{}, err
	}
	m.shell.mu.Lock()
	if m.shell.runs == nil {
		m.shell.runs = map[string]*shellRun{}
	}
	m.shell.runs[run] = &shellRun{dir: dir, unit: unit, launcher: launcher, computer: computer}
	m.shell.mu.Unlock()
	m.o.Logf("shell: running a command line (%s)", run)
	return api.ShellStarted{Run: run, Cwd: cwd}, nil
}

// isDir: dir is a folder at p.
func (p shellPlace) isDir(ctx context.Context, dir string) error {
	if p.mc == nil {
		fi, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s: not a folder", dir)
		}
		return nil
	}
	st, err := p.mc.Stat(ctx, dir)
	if err != nil {
		return err
	}
	if st.Type != "dir" {
		return fmt.Errorf("%s: not a folder", dir)
	}
	return nil
}

// shellArgv: a POSIX shell with its stderr in its stdout, or on Windows cmd.exe or PowerShell as
// with says (cmdline's; whose stderr comes at the end, with the exit). here: it runs on this
// computer, where pwsh is looked for on the PATH; elsewhere Windows PowerShell, which every
// Windows has. Which shell fits the system is the caller's to see (terms/run): sh on Windows is
// cmd.exe here, as it was, for the session's $.
func shellArgv(osName, with, line string, here bool) []string {
	if osName == "windows" {
		ps := "powershell.exe"
		if with == cmdline.PS && here {
			ps = cmdline.PowerShell(func(name string) string { p, _ := exec.LookPath(name); return p })
		}
		return cmdline.Windows(with, line, ps)
	}
	return []string{"/bin/sh", "-c", "exec 2>&1\n" + line}
}

// shellJoin is where "cd to" goes from cwd at a machine of osName: ~ is home, a relative path is
// under cwd.
func shellJoin(osName, home, cwd, to string) string {
	if osName == "windows" {
		switch {
		case to == "" || to == "~":
			return home
		case strings.HasPrefix(to, `~\`) || strings.HasPrefix(to, "~/"):
			return winClean(home + `\` + to[2:])
		case len(to) >= 2 && to[1] == ':', strings.HasPrefix(to, `\\`):
			return winClean(to)
		case strings.HasPrefix(to, `\`) || strings.HasPrefix(to, "/"):
			if len(cwd) >= 2 && cwd[1] == ':' {
				return winClean(cwd[:2] + to)
			}
			return winClean(to)
		}
		return winClean(cwd + `\` + to)
	}
	switch {
	case to == "" || to == "~":
		return home
	case strings.HasPrefix(to, "~/"):
		return path.Join(home, to[2:])
	case strings.HasPrefix(to, "/"):
		return path.Clean(to)
	}
	return path.Join(cwd, to)
}

// winClean cleans a Windows path with / or \ (path.Clean on its / form), keeping a drive's root.
func winClean(p string) string {
	q := path.Clean(strings.ReplaceAll(p, `\`, "/"))
	if len(q) == 2 && q[1] == ':' {
		q += "/"
	}
	return strings.ReplaceAll(q, "/", `\`)
}

// RunComputer is the computer run runs at (its app's ID, "" this one); false: no run of that
// name here.
func (m *Manager) RunComputer(run string) (string, bool) {
	m.shell.mu.Lock()
	defer m.shell.mu.Unlock()
	r := m.shell.runs[run]
	if r == nil {
		return "", false
	}
	return r.computer, true
}

// ShellRead is run's output from offset from.
func (m *Manager) ShellRead(run string, from int64) (api.ShellOutput, error) {
	m.shell.mu.Lock()
	r := m.shell.runs[run]
	m.shell.mu.Unlock()
	if r == nil {
		return api.ShellOutput{}, ErrNoRun
	}
	// The exit is looked at before the output, so output read after it is all there is.
	e, _ := hold.ReadExit(r.dir)
	f, err := os.Open(filepath.Join(r.dir, hold.FileOutLog))
	var data []byte
	if err == nil {
		defer f.Close()
		if _, err = f.Seek(from, io.SeekStart); err == nil {
			data, _ = io.ReadAll(io.LimitReader(f, shellRead))
		}
	}
	out := api.ShellOutput{Data: string(data), Next: from + int64(len(data))}
	if e != nil && len(data) < shellRead {
		out.Done, out.Code = true, e.Code
		if e.Signal != nil {
			out.Signal = *e.Signal
		}
		if b, _ := os.ReadFile(filepath.Join(r.dir, hold.FileErrLog)); len(b) > 0 {
			out.Err = string(b[max(0, len(b)-4096):])
		}
		m.shell.mu.Lock()
		if r.ended.IsZero() {
			r.ended = time.Now()
		}
		m.shell.mu.Unlock()
	}
	return out, nil
}

// ShellStop ends run, and what it started.
func (m *Manager) ShellStop(ctx context.Context, run string) error {
	m.shell.mu.Lock()
	r := m.shell.runs[run]
	m.shell.mu.Unlock()
	if r == nil {
		return ErrNoRun
	}
	if e, _ := hold.ReadExit(r.dir); e != nil {
		return nil
	}
	return r.launcher.Stop(ctx, r.unit)
}

// sweepShells forgets the runs that ended a while ago, and their directories.
func (m *Manager) sweepShells() {
	m.shell.mu.Lock()
	defer m.shell.mu.Unlock()
	for id, r := range m.shell.runs {
		if r.ended.IsZero() {
			if e, _ := hold.ReadExit(r.dir); e != nil {
				r.ended = time.Now() // ended unread
			}
			continue
		}
		if time.Since(r.ended) > shellKeep {
			_ = os.RemoveAll(r.dir)
			delete(m.shell.runs, id)
		}
	}
}

// sweepShellDirs removes the runs an earlier daemon left that have ended.
func (m *Manager) sweepShellDirs() {
	dirs, _ := filepath.Glob(filepath.Join(m.holdRoot(), "sh-*"))
	for _, d := range dirs {
		if e, _ := hold.ReadExit(d); e != nil {
			_ = os.RemoveAll(d)
		}
	}
}
