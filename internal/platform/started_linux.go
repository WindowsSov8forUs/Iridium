package platform

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const locksLimit = 1 << 30 // 1073741824 (2^30); unenforced on Linux >= 2.4.25

func readLocksLimit() (cur unix.Rlimit, finite bool, err error) {
	if err := unix.Getrlimit(unix.RLIMIT_LOCKS, &cur); err != nil {
		return unix.Rlimit{}, false, err
	}
	return cur, cur.Max != unix.RLIM_INFINITY, nil
}

// MarkStarted marks this process and all descendants irreversibly by lowering RLIMIT_LOCKS
// (unless its hard limit is already finite) and verifying the finite limit via getrlimit(2).
func MarkStarted() error {
	cur, finite, err := readLocksLimit()
	if err != nil {
		return fmt.Errorf("read RLIMIT_LOCKS: %w", err)
	}
	if finite {
		return nil
	}
	next := unix.Rlimit{Cur: locksLimit, Max: locksLimit}
	if cur.Cur != unix.RLIM_INFINITY && cur.Cur < next.Cur {
		next.Cur = cur.Cur
	}
	if err := unix.Setrlimit(unix.RLIMIT_LOCKS, &next); err != nil {
		return fmt.Errorf("set RLIMIT_LOCKS: %w", err)
	}
	if _, finite, err = readLocksLimit(); err != nil {
		return fmt.Errorf("verify RLIMIT_LOCKS: %w", err)
	}
	if !finite {
		return errors.New("RLIMIT_LOCKS hard limit remained unlimited")
	}
	return nil
}

// parseLocksMayBeStarted returns false only when the "Max file locks" line is present
// and its hard limit field equals "unlimited".
func parseLocksMayBeStarted(limits string) bool {
	for line := range strings.SplitSeq(limits, "\n") {
		if rest, ok := strings.CutPrefix(line, "Max file locks"); ok {
			f := strings.Fields(rest)
			return len(f) < 2 || f[1] != "unlimited"
		}
	}
	return true
}

// MayBeStarted reports whether pid may have been launched after MarkStarted: false only when
// /proc/<pid>/limits is read and its RLIMIT_LOCKS hard limit is still unlimited.
func MayBeStarted(pid int) bool {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/limits")
	if err != nil {
		return true
	}
	return parseLocksMayBeStarted(string(raw))
}
