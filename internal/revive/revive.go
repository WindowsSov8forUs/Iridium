// Package revive brings back, once, the agents an Iridium ran at another computer, through
// that computer's executor (before 2026-12-04, when agents came to run only where their
// Iridium is): each such session there becomes one this computer's own Iridium runs for it over
// their link, the same session (its ID, its place in its channels, its record) carried on
// (docs/link.md "复活"; kumo, 2026-12-05). Its code is here and in the few lines that call it,
// each marked "revive": delete them all once every Iridium is past the release that brought it.
package revive

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/kumoSleeping/iridium/internal/computer/join"
)

// MachineHeader is how this computer's Iridium says, dialing another to drive agents there
// (link.AgentsPath), which computer it is (machineid.Hash): the one whose executor ran that
// Iridium's sessions, if any.
const MachineHeader = "X-Iridium-Machine"

// RanFor is whether session id ran on this computer, at its executor, for the Iridium at
// address: its holder's directory is there (join's state for that Iridium). Only such a
// session may that Iridium ask to carry on (link.Open.Resume): no other session of this
// computer is given to it.
func RanFor(address, id string) bool {
	if id == "" || address == "" || filepath.Base(id) != id {
		return false
	}
	base, err := join.BaseDir()
	if err != nil {
		return false
	}
	key := join.Key(address)
	if key == "" {
		return false
	}
	ents, err := os.ReadDir(filepath.Join(base, key, "holds"))
	if err != nil {
		return false
	}
	// A holder's directory is iridium-hold-<session ID>-<a suffix of no "-">.
	for _, e := range ents {
		rest, ok := strings.CutPrefix(e.Name(), "iridium-hold-")
		if !ok || !e.IsDir() {
			continue
		}
		i := strings.LastIndexByte(rest, '-')
		if i > 0 && rest[:i] == id {
			return true
		}
	}
	return false
}
