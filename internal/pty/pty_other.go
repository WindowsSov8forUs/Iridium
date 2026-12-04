//go:build !linux && !darwin

package pty

// Start: no pseudo-terminals here.
func Start(argv, env []string, dir string, cols, rows int) (*PTY, error) {
	return nil, ErrUnsupported
}

// Resize does nothing here.
func (p *PTY) Resize(cols, rows int) error { return ErrUnsupported }

// Kill does nothing here.
func (p *PTY) Kill() {}

// Hangup does nothing here.
func (p *PTY) Hangup() {}
