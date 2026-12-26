//go:build !windows

package desktop

import (
	"os"
	"runtime"
)

// openSelf holds a read-only descriptor to this running binary's own inode so it can be restored
// if replaced on disk before exit. Never reads .prev.
func openSelf(self string) (*os.File, error) {
	if runtime.GOOS == "linux" {
		if f, err := os.Open("/proc/self/exe"); err == nil {
			return f, nil
		}
	}
	return os.Open(self)
}
