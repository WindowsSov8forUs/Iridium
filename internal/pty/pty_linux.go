package pty

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// open opens a new pseudo-terminal: its own end, and the name of the program's.
func open() (*os.File, string, error) {
	f, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", err
	}
	n := 0
	err = control(f, func(fd int) error {
		var err error
		if n, err = unix.IoctlGetInt(fd, unix.TIOCGPTN); err != nil {
			return err
		}
		return unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0)
	})
	if err != nil {
		f.Close()
		return nil, "", err
	}
	return f, "/dev/pts/" + strconv.Itoa(n), nil
}
