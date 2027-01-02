// Package pty runs a program in a pseudo-terminal: pure Go, on Linux and macOS (docs/term.md).
// Elsewhere Start answers ErrUnsupported.
package pty

import (
	"errors"
	"os"
	"os/exec"
)

// ErrUnsupported: no pseudo-terminals on this system.
var ErrUnsupported = errors.New("no pseudo-terminal on this system")

// ExitStatus reports how a shell started through a starter process ended.
type ExitStatus struct {
	Code   int
	Signal int // >0 if ended by a signal
}

// PTY is a program running in a pseudo-terminal: what it writes is read from it, what is written
// to it is typed to the program.
type PTY struct {
	f        *os.File // the terminal's own end
	cmd      *exec.Cmd
	pid      int
	waitExit func() (*os.ProcessState, *ExitStatus, error)
}

// Read reads what the program wrote; an error once it and what it started are gone.
func (p *PTY) Read(b []byte) (int, error) { return p.f.Read(b) }

// Write types b to the program.
func (p *PTY) Write(b []byte) (int, error) { return p.f.Write(b) }

// Wait waits for the program's end: its state, as exec.Cmd.Wait's.
func (p *PTY) Wait() (*os.ProcessState, error) {
	err := p.cmd.Wait()
	return p.cmd.ProcessState, err
}

// WaitExit waits for the shell's end, returning ExitStatus when started via StartBy.
func (p *PTY) WaitExit() (*os.ProcessState, *ExitStatus, error) {
	if p.waitExit != nil {
		return p.waitExit()
	}
	ps, err := p.Wait()
	return ps, nil, err
}

// Pid is the program's process, which leads the terminal's session.
func (p *PTY) Pid() int {
	if p.pid > 0 {
		return p.pid
	}
	if p.cmd != nil && p.cmd.Process != nil {
		return p.cmd.Process.Pid
	}
	return 0
}

// Close ends the terminal: the programs in it hear a hangup, as when a window is closed.
func (p *PTY) Close() error { return p.f.Close() }
