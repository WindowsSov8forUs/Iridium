//go:build linux || darwin

package pty

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// Start runs argv in a new pseudo-terminal of cols by rows, in dir with env: the program leads a
// session of its own whose terminal that is.
func Start(argv, env []string, dir string, cols, rows int) (*PTY, error) {
	f, name, err := open()
	if err != nil {
		return nil, err
	}
	tty, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		f.Close()
		return nil, err
	}
	defer tty.Close()
	// Once the program's end is open: macOS forgets a size given before.
	_ = resize(f, cols, rows)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env, cmd.Dir = env, dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		f.Close()
		return nil, err
	}
	return &PTY{f: f, cmd: cmd}, nil
}

// Resize says the terminal is cols by rows now; the program in front hears of it (SIGWINCH).
func (p *PTY) Resize(cols, rows int) error {
	return resize(p.f, cols, rows)
}

// control runs fn on f's descriptor, leaving f as it is (File.Fd would make its reads ones that
// Close cannot end).
func control(f *os.File, fn func(fd int) error) error {
	c, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	if err := c.Control(func(fd uintptr) { ferr = fn(int(fd)) }); err != nil {
		return err
	}
	return ferr
}

func resize(f *os.File, cols, rows int) error {
	return control(f, func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
	})
}

// Hangup tells the terminal's first group it is closing (SIGHUP), as a closed window does.
func (p *PTY) Hangup() {
	if p.cmd.Process != nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGHUP)
	}
}

// Kill ends every process of the terminal's session's first group, for good.
func (p *PTY) Kill() {
	if p.cmd.Process != nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	}
}
