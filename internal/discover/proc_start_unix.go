//go:build !windows

package discover

import "os"

// ProcessStart identifies a running process even when its PID can be reused.
func ProcessStart(pid int) (uint64, error) {
	s, err := defaultProcs().Stat(pid)
	if err != nil {
		return 0, err
	}
	if s.exited {
		return 0, os.ErrNotExist
	}
	return s.Start, nil
}
