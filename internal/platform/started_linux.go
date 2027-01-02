package platform

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Two hard limits of RLIMIT_LOCKS, which Linux enforces no more (since 2.4.25): a hard limit is
// inherited, and no process without privileges raises it again. What this Iridium starts has
// startedLimit; what its web terminals' starter starts, which is a person's, webTerminalLimit.
const (
	startedLimit     = 1 << 30
	webTerminalLimit = startedLimit + 1
)

func lowerLocks(to uint64) error {
	var cur unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_LOCKS, &cur); err != nil {
		return fmt.Errorf("read RLIMIT_LOCKS: %w", err)
	}
	if cur.Max > to { // RLIM_INFINITY is the greatest
		if err := unix.Setrlimit(unix.RLIMIT_LOCKS, &unix.Rlimit{Cur: min(cur.Cur, to), Max: to}); err != nil {
			return fmt.Errorf("set RLIMIT_LOCKS: %w", err)
		}
		if err := unix.Getrlimit(unix.RLIMIT_LOCKS, &cur); err != nil {
			return fmt.Errorf("verify RLIMIT_LOCKS: %w", err)
		}
	}
	if cur.Max > to {
		return errors.New("RLIMIT_LOCKS hard limit was not lowered")
	}
	return nil
}

// MarkStarted marks this process, and all it starts from now on, as this Iridium's.
func MarkStarted() error { return lowerLocks(startedLimit) }

// MarkWebTerminal marks this process, and all it starts, as a person's web terminal's. An error
// where it is marked as started by Iridium already (or lowered below webTerminalLimit).
func MarkWebTerminal() error {
	if err := lowerLocks(webTerminalLimit); err != nil {
		return err
	}
	var cur unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_LOCKS, &cur); err != nil {
		return err
	}
	if cur.Max != webTerminalLimit {
		return fmt.Errorf("RLIMIT_LOCKS is %d already", cur.Max)
	}
	return nil
}

// Origin is where a process comes from, as its mark says.
type Origin int

const (
	OriginUnknown     Origin = iota // an agent's, maybe
	OriginOutside                   // not started by an Iridium
	OriginWebTerminal               // from a person's web terminal
)

func parseOrigin(limits string) Origin {
	for line := range strings.SplitSeq(limits, "\n") {
		rest, ok := strings.CutPrefix(line, "Max file locks")
		if !ok {
			continue
		}
		if f := strings.Fields(rest); len(f) >= 2 {
			switch f[1] {
			case "unlimited":
				return OriginOutside
			case strconv.Itoa(webTerminalLimit):
				return OriginWebTerminal
			}
		}
		break
	}
	return OriginUnknown
}

// OriginOf reads pid's mark.
func OriginOf(pid int) Origin {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/limits")
	if err != nil {
		return OriginUnknown
	}
	return parseOrigin(string(raw))
}
