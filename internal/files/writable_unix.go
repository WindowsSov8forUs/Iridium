//go:build !windows

package files

import "syscall"

// writable: this process may make files in folder dir.
func writable(dir string) bool { return syscall.Access(dir, 2|1) == nil }
