package session

import (
	"cmp"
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
// ir sh at an executor that speaks run (wire.CapRun) runs through that instead, its output
// streamed (MachineShell).

var (
	ErrNoShell = errors.New("command lines do not run on that machine")
	ErrNoRun   = errors.New("no such run")
	// ErrNoPS: a PowerShell line asked of a Windows computer whose Iridium is from before ir ps
	// (no wire.CapRunPS): it would run it by cmd.exe.
	ErrNoPS = errors.New("its Iridium is older: no PowerShell lines")
)

// shellKeep: how long an ended run's output stays to be read.
const shellKeep = 10 * time.Minute

// shellWait: how long ir sh waits for a machine not connected to come back.
var shellWait = 10 * time.Second

// shellRead: the most of a run's output one read gives.
const shellRead = 64 << 10

type shellRun struct {
	dir, unit string
	launcher  platform.Launcher
	ended     time.Time // when its end was seen; zero while it runs
}

type shells struct {
	mu   sync.Mutex
	runs map[string]*shellRun
}

var cdLine = regexp.MustCompile(`^cd(?:\s+(.*))?$`)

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
	machine := st.Session.Computer
	launcher, env, osName, home, err := m.shellAt(machine)
	if err != nil {
		return api.ShellStarted{}, err
	}
	if c := cdLine.FindStringSubmatch(line); c != nil {
		dir := shellJoin(osName, home, cwd, strings.Trim(strings.TrimSpace(c[1]), `"'`))
		if err := m.isDir(ctx, machine, dir); err != nil {
			return api.ShellStarted{}, err
		}
		return api.ShellStarted{Cwd: dir}, nil
	}
	return m.startShell(ctx, launcher, env, shellArgv(osName, "", line, false), cwd)
}

// MachineShell runs line at machine by shell with (cmdline's: "" its own), in cwd ("" its home),
// for an agent (ir sh, ir cmd, ir ps): only at a machine whose owner lets command lines run there
// (Shell). With stream, at an executor that speaks run (wire.CapRun) it runs so, and its Run is
// given (read it till it ends); else it runs as a holder, read with ShellRead.
func (m *Manager) MachineShell(ctx context.Context, machine, with, line, cwd string, stream bool) (api.ShellStarted, *remote.Run, error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return api.ShellStarted{}, nil, errors.New("no command")
	}
	if machine == "" || m.o.Remote == nil {
		return api.ShellStarted{}, nil, ErrOffline
	}
	mc := m.o.Remote.Find(machine)
	if mc == nil {
		return api.ShellStarted{}, nil, ErrOffline
	}
	// Just gone, it may be back in a moment (a proxy's cut, a Mac waking): wait a little for it.
	hi, ok := mc.Hello()
	for wait := time.Now().Add(shellWait); !ok && time.Now().Before(wait) && ctx.Err() == nil; hi, ok = mc.Hello() {
		time.Sleep(250 * time.Millisecond)
	}
	if !ok {
		return api.ShellStarted{}, nil, ErrOffline
	}
	if !hi.ShellOn() {
		return api.ShellStarted{}, nil, ErrNoShell
	}
	if err := cmdline.Fits(hi.OS, with); err != nil {
		return api.ShellStarted{}, nil, err
	}
	if with == cmdline.PS && mc.Has(wire.CapRun) && !mc.Has(wire.CapRunPS) {
		return api.ShellStarted{}, nil, ErrNoPS
	}
	cwd = cmp.Or(cwd, hi.Home)
	if stream && mc.Has(wire.CapRun) {
		r, err := mc.Run(ctx, with, line, cwd, nil)
		if err != nil {
			return api.ShellStarted{}, nil, err
		}
		m.o.Logf("shell: running a command line at %s (%s)", machine, r.ID())
		return api.ShellStarted{Run: r.ID(), Cwd: cwd}, r, nil
	}
	st, err := m.startShell(ctx, mc.Launcher(), hi.Env, shellArgv(hi.OS, with, line, false), cwd)
	return st, nil, err
}

// HostShell runs line at the host by shell with (as MachineShell's), in cwd ("" its home), for an
// agent that is not there (ir sh, ir cmd, ir ps at "host"): a holder, read with ShellRead.
func (m *Manager) HostShell(ctx context.Context, with, line, cwd string) (api.ShellStarted, error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return api.ShellStarted{}, errors.New("no command")
	}
	launcher, env, osName, home, err := m.shellAt("")
	if err != nil {
		return api.ShellStarted{}, err
	}
	if err := cmdline.Fits(osName, with); err != nil {
		return api.ShellStarted{}, err
	}
	return m.startShell(ctx, launcher, env, shellArgv(osName, with, line, true), cmp.Or(cwd, home))
}

// startShell starts argv in cwd with launcher: a holder of its own.
func (m *Manager) startShell(ctx context.Context, launcher platform.Launcher, env []string, argv []string, cwd string) (api.ShellStarted, error) {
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
	m.shell.runs[run] = &shellRun{dir: dir, unit: unit, launcher: launcher}
	m.shell.mu.Unlock()
	m.o.Logf("shell: running a command line (%s)", run)
	return api.ShellStarted{Run: run, Cwd: cwd}, nil
}

// shellAt is how a command line runs at machine ("" this one): its launcher, environment, OS
// and home.
func (m *Manager) shellAt(machine string) (platform.Launcher, []string, string, string, error) {
	if machine == "" {
		home, _ := os.UserHomeDir()
		return m.o.Launcher, m.agentEnv(), runtime.GOOS, home, nil
	}
	if m.o.Remote == nil {
		return nil, nil, "", "", ErrOffline
	}
	mc := m.o.Remote.Find(machine)
	if mc == nil {
		return nil, nil, "", "", ErrOffline
	}
	hi, ok := mc.Hello()
	if !ok {
		return nil, nil, "", "", ErrOffline
	}
	if !hi.ShellOn() {
		return nil, nil, "", "", ErrNoShell
	}
	return mc.Launcher(), hi.Env, hi.OS, hi.Home, nil
}

func (m *Manager) isDir(ctx context.Context, machine, dir string) error {
	if machine == "" {
		fi, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s: not a folder", dir)
		}
		return nil
	}
	mc := m.o.Remote.Find(machine)
	if mc == nil {
		return ErrOffline
	}
	st, err := mc.Stat(ctx, dir)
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
