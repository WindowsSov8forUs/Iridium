package term

import (
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kumoSleeping/iridium/internal/axnotice"
	"github.com/kumoSleeping/iridium/internal/pty"
	"github.com/kumoSleeping/iridium/internal/webterm"
)

// linger: how long after its program ends a terminal is still read, for what that left running
// in it, before it is closed.
var linger = 2 * time.Second

// grace: how long Stop waits after the hangup before it ends the program for good.
var grace = 2 * time.Second

// Argv is what runs in a terminal: line by sh, or with no line the shell env names ($SHELL), as
// a login's.
func Argv(env []string, line string) []string {
	if line != "" {
		return []string{"/bin/sh", "-c", line}
	}
	sh := "/bin/sh"
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "SHELL="); ok && v != "" {
			sh = v
		}
	}
	return []string{sh, "-l"}
}

// Env is env for a program in terminal id: TERM says what the terminal is, IRIDIUM_TERM which one
// it is (a CLI agent run in it is counted to who typed to it, internal/cliusage); for an agent's
// command line, nothing pages (a pager would wait for keys nobody types).
func Env(env []string, id string, agent bool) []string {
	set := map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor", EnvTerm: id}
	if agent {
		set["PAGER"], set["GIT_PAGER"], set["MANPAGER"] = "cat", "cat", "cat"
	}
	out := make([]string, 0, len(env)+len(set))
	for _, kv := range env {
		// One it inherited is not this terminal's.
		if k, _, _ := strings.Cut(kv, "="); set[k] == "" && k != EnvTerm {
			out = append(out, kv)
		}
	}
	for _, k := range []string{"TERM", "COLORTERM", EnvTerm, "PAGER", "GIT_PAGER", "MANPAGER"} {
		if v := set[k]; v != "" {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// EnvTerm names, in a terminal's environment, the terminal its programs run in.
const EnvTerm = "IRIDIUM_TERM"

type local struct {
	p    *pty.PTY
	line bool // it runs a command line, no person's shell
	stop sync.Once
	done chan struct{}
}

// Local runs argv on this computer as terminal t's program, in dir ("" this user's home) with
// env: pty.ErrUnsupported where there are no pseudo-terminals.
func Local(t *Terminal, argv, env []string, dir string) error {
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	cols, rows := t.Size()
	p, err := pty.Start(argv, env, dir, cols, rows)
	if err != nil {
		return err
	}
	startLocal(t, p)
	return nil
}

// LocalWeb is Local for a person's own shell in a web terminal, started via package webterm.
func LocalWeb(t *Terminal, argv, env []string, dir string) error {
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	cols, rows := t.Size()
	p, err := pty.StartBy(webterm.Start, argv, env, dir, cols, rows)
	if err != nil {
		return err
	}
	startLocal(t, p)
	return nil
}

func startLocal(t *Terminal, p *pty.PTY) {
	l := &local{p: p, line: t.Line != "", done: make(chan struct{})}
	t.Start(l)
	go l.run(t)
}

func (l *local) run(t *Terminal) {
	read := make(chan struct{})
	go func() {
		defer close(read)
		var output axnotice.Output
		buf := make([]byte, 32<<10)
		for {
			n, err := l.p.Read(buf)
			if n > 0 {
				if t.Agent {
					output.Observe(buf[:n])
				}
				t.Feed(-1, buf[:n], false)
			}
			if err != nil {
				return
			}
		}
	}()
	ps, st, err := l.p.WaitExit()
	close(l.done)
	select {
	case <-read:
	case <-time.After(linger):
	}
	_ = l.p.Close()
	select {
	case <-read:
	case <-time.After(time.Second):
	}
	if st != nil {
		if st.Signal > 0 {
			t.End(Exit{Signal: strings.TrimPrefix(SignalName(syscall.Signal(st.Signal)), "SIG")})
			return
		}
		code := st.Code
		t.End(Exit{Code: &code})
		return
	}
	t.End(ExitOf(ps, err))
}

// ExitOf is how a process ended, from its state.
func ExitOf(ps *os.ProcessState, err error) Exit {
	if ps == nil {
		x := Exit{}
		if err != nil {
			x.Error = err.Error()
		}
		return x
	}
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return Exit{Signal: strings.TrimPrefix(SignalName(ws.Signal()), "SIG")}
	}
	code := ps.ExitCode()
	return Exit{Code: &code}
}

func (l *local) Write(p []byte) error {
	_, err := l.p.Write(p)
	return err
}

func (l *local) Resize(cols, rows int) error { return l.p.Resize(cols, rows) }

// Pid is its program's process (Terminal.Pid).
func (l *local) Pid() int { return l.p.Pid() }

func (l *local) waitDone() <-chan struct{} { return l.done }

func (l *local) Stop() {
	l.stop.Do(func() {
		l.p.Hangup()
		go func() {
			select {
			case <-l.done:
			case <-time.After(grace):
				l.p.Kill(l.line)
			}
		}()
	})
}
