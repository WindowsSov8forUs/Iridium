package pty

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// open opens a new pseudo-terminal: its own end, and the name of the program's.
func open() (*os.File, string, error) {
	f, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", err
	}
	name := make([]byte, 128)
	err = control(f, func(fd int) error {
		for _, c := range []struct {
			req uintptr
			arg uintptr
		}{{unix.TIOCPTYGRANT, 0}, {unix.TIOCPTYUNLK, 0}, {unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0]))}} {
			if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), c.req, c.arg); e != 0 {
				return os.NewSyscallError("ioctl", e)
			}
		}
		return nil
	})
	if err != nil {
		f.Close()
		return nil, "", err
	}
	if i := bytes.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	return f, string(name), nil
}
