//go:build linux

// Package webterm starts the shells of this Iridium's own web terminals from a process that keeps
// a mark of its own (platform.MarkWebTerminal), so that what leaves its terminal (tmux, screen,
// nohup) is still known to come from one, and no agent can take that mark (docs/node.md "本机").
package webterm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kumoSleeping/iridium/internal/platform"
)

// Arg is the argument of "iridium hold" that runs the starter (Main).
const Arg = "--web-terminals"

// envFD names, for the daemon that takes over in place (Keep), the descriptor of its starter.
const envFD = "IRIDIUM_WEBTERM_FD"

type ask struct {
	Argv []string `json:"argv"`
	Env  []string `json:"env"`
	Dir  string   `json:"dir"`
}

// answer: the shell's pid first, then, in a second one, how it ended.
type answer struct {
	PID  int    `json:"pid,omitempty"`
	Code int    `json:"code,omitempty"`
	Sig  int    `json:"sig,omitempty"`
	Err  string `json:"err,omitempty"`
}

var ctl struct {
	sync.Mutex
	f *os.File
	c *net.UnixConn
}

func init() {
	v := os.Getenv(envFD)
	if v == "" {
		return
	}
	os.Unsetenv(envFD)
	if n, err := strconv.Atoi(v); err == nil && n > 2 {
		syscall.CloseOnExec(n)
		_ = adopt(os.NewFile(uintptr(n), "webterm"))
	}
}

func adoptConn(f *os.File) (*net.UnixConn, error) {
	c, err := net.FileConn(f) // a duplicate, close-on-exec and non-blocking for deadlines
	if err != nil {
		return nil, err
	}
	u, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return nil, errors.New("not a unix socket")
	}
	return u, nil
}

func adopt(f *os.File) error {
	u, err := adoptConn(f)
	if err != nil {
		f.Close()
		return err
	}
	ctl.f, ctl.c = f, u
	return nil
}

func pair(kind int) (a, b *os.File, err error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, kind|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	return os.NewFile(uintptr(fds[0]), "webterm"), os.NewFile(uintptr(fds[1]), "webterm"), nil
}

// Open starts the starter, unless the daemon before left one. Call before platform.MarkStarted:
// after it this process cannot give the web-terminal mark any more.
func Open(exe string) error {
	ctl.Lock()
	defer ctl.Unlock()
	if ctl.c != nil {
		return nil
	}
	ours, theirs, err := pair(unix.SOCK_SEQPACKET)
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "hold", Arg)
	cmd.ExtraFiles = []*os.File{theirs}
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		theirs.Close()
		ours.Close()
		return err
	}
	// Close our copy before waiting for ack so the read sees EOF if the starter exits.
	theirs.Close()
	go func() { _ = cmd.Wait() }()
	u, err := adoptConn(ours)
	if err != nil {
		ours.Close()
		_ = cmd.Process.Kill()
		return err
	}
	// Confirm the starter lowered its own limit to webTerminalLimit before returning.
	_ = u.SetReadDeadline(time.Now().Add(5 * time.Second))
	var ack [1]byte
	if n, rerr := u.Read(ack[:]); rerr != nil || n != 1 {
		u.Close()
		ours.Close()
		_ = cmd.Process.Kill()
		if rerr != nil {
			return rerr
		}
		return errors.New("starter exited before ready")
	}
	_ = u.SetReadDeadline(time.Time{})
	ctl.f, ctl.c = ours, u
	return nil
}

// Keep is env for the daemon that takes this process over in place, the starter left to it. No child
// may start from here on: it would hold the starter's socket (syscall.ForkLock is kept across exec).
func Keep(env []string) []string {
	ctl.Lock()
	defer ctl.Unlock()
	if ctl.f == nil {
		return env
	}
	syscall.ForkLock.Lock()
	fd := ctl.f.Fd()
	if _, err := unix.FcntlInt(fd, unix.F_SETFD, 0); err != nil {
		syscall.ForkLock.Unlock()
		return env
	}
	return append(env[:len(env):len(env)], envFD+"="+strconv.Itoa(int(fd)))
}

// Start has the starter run argv with env in dir, tty its terminal: its pid, and wait for its end.
func Start(argv, env []string, dir string, tty *os.File) (pid int, wait func() (code, sig int, err error), err error) {
	ctl.Lock()
	c := ctl.c
	ctl.Unlock()
	if c == nil {
		return 0, nil, errors.New("no starter")
	}
	ours, theirs, err := pair(unix.SOCK_STREAM)
	if err != nil {
		return 0, nil, err
	}
	_, _, err = c.WriteMsgUnix([]byte{1}, unix.UnixRights(int(tty.Fd()), int(theirs.Fd())), nil)
	theirs.Close()
	if err != nil {
		ours.Close()
		return 0, nil, err
	}
	conn, err := net.FileConn(ours)
	ours.Close()
	if err != nil {
		return 0, nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	dec := json.NewDecoder(conn)
	var a answer
	if err = json.NewEncoder(conn).Encode(ask{argv, env, dir}); err == nil {
		err = dec.Decode(&a)
	}
	if err == nil && a.Err != "" {
		err = errors.New(a.Err)
	}
	if err != nil {
		conn.Close()
		return 0, nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return a.PID, func() (int, int, error) {
		defer conn.Close()
		var end answer
		if err := dec.Decode(&end); err != nil {
			return 0, 0, fmt.Errorf("the terminals' starter is gone: %w", err)
		}
		return end.Code, end.Sig, nil
	}, nil
}

// Main is the starter: its daemon's socket is descriptor 3; it ends with the last daemon that holds it.
func Main() int {
	syscall.CloseOnExec(3)
	if err := platform.MarkWebTerminal(); err != nil {
		fmt.Fprintln(os.Stderr, "web terminals:", err)
		return 1
	}
	fc, err := net.FileConn(os.NewFile(3, "webterm"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "web terminals:", err)
		return 1
	}
	c, ok := fc.(*net.UnixConn)
	if !ok {
		return 1
	}
	defer c.Close()
	if _, err := c.Write([]byte{1}); err != nil {
		return 1
	}
	for {
		b, oob := make([]byte, 1), make([]byte, unix.CmsgSpace(8))
		n, on, _, _, err := c.ReadMsgUnix(b, oob)
		if err != nil || n == 0 {
			return 0
		}
		msgs, _ := unix.ParseSocketControlMessage(oob[:on])
		var fds []int
		for _, m := range msgs {
			got, _ := unix.ParseUnixRights(&m)
			fds = append(fds, got...)
		}
		if len(fds) != 2 {
			for _, fd := range fds {
				_ = unix.Close(fd)
			}
			continue
		}
		go run(os.NewFile(uintptr(fds[0]), "tty"), os.NewFile(uintptr(fds[1]), "ask"))
	}
}

func run(tty, conn *os.File) {
	defer conn.Close()
	defer tty.Close()
	enc := json.NewEncoder(conn)
	var q ask
	if err := json.NewDecoder(conn).Decode(&q); err != nil || len(q.Argv) == 0 {
		if !errors.Is(err, io.EOF) {
			_ = enc.Encode(answer{Err: "bad ask"})
		}
		return
	}
	cmd := exec.Command(q.Argv[0], q.Argv[1:]...)
	cmd.Env, cmd.Dir = q.Env, q.Dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		_ = enc.Encode(answer{Err: err.Error()})
		return
	}
	_ = tty.Close()
	_ = enc.Encode(answer{PID: cmd.Process.Pid})
	err := cmd.Wait()
	ps := cmd.ProcessState
	if ps == nil {
		msg := "shell wait failed"
		if err != nil {
			msg = err.Error()
		}
		_ = enc.Encode(answer{Err: msg})
		return
	}
	if st, ok := ps.Sys().(syscall.WaitStatus); ok && st.Signaled() {
		_ = enc.Encode(answer{Sig: int(st.Signal())})
		return
	}
	_ = enc.Encode(answer{Code: ps.ExitCode()})
}
