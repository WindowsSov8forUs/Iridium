//go:build !linux && !darwin

package pty

import "os"

// Start: no pseudo-terminals here.
func Start(argv, env []string, dir string, cols, rows int) (*PTY, error) {
	return nil, ErrUnsupported
}

// Resize does nothing here.
func (p *PTY) Resize(cols, rows int) error { return ErrUnsupported }

// Kill does nothing here.
func (p *PTY) Kill(bool) {}

// Hangup does nothing here.
func (p *PTY) Hangup() {}

// StartBy: no pseudo-terminals here.
func StartBy(func(argv, env []string, dir string, tty *os.File) (int, func() (code, sig int, err error), error), []string, []string, string, int, int) (*PTY, error) {
	return nil, ErrUnsupported
}
