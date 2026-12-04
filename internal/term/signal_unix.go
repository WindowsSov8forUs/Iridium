//go:build !windows

package term

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// SignalName is a signal's name (SIGTERM).
func SignalName(s syscall.Signal) string {
	if n := unix.SignalName(s); n != "" {
		return n
	}
	return s.String()
}
