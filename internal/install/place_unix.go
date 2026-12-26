//go:build !windows

package install

import (
	"os"
	"path/filepath"
)

const exeName = "iridium"

// swap puts the new binary tmp in dst's place.
func swap(tmp, dst string) error { return os.Rename(tmp, dst) }

func link(dst, bin string) error {
	if bin == "" {
		return nil
	}
	ir := filepath.Join(bin, "ir")
	if fi, err := os.Lstat(ir); err == nil && fi.Mode()&os.ModeSymlink == 0 {
		return nil
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return err
	}
	tmp := ir + ".new"
	os.Remove(tmp)
	if err := os.Symlink(dst, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, ir)
}

// PlaceApp and UninstallApp are Windows desktop operations.
func PlaceApp(launch bool) error                { return os.ErrInvalid }
func UninstallApp(purge bool) error             { return os.ErrInvalid }
func UninstallAppAs(purge, allUsers bool) error { return os.ErrInvalid }
func CleanupManagedInstall(bool, bool) error    { return os.ErrInvalid }
func CompleteManagedSetup(string, bool) error   { return os.ErrInvalid }
func IsManagedDir(string) bool                  { return false }
func ManagedAllUsers(string) bool               { return false }

// ProgramDir and ProgramPath keep the existing Unix default.
func ProgramDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "opt", "iridium")
}

func ProgramPath() string {
	p := filepath.Join(ProgramDir(), exeName)
	if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
		return p
	}
	return ""
}

func newerProgramPath() string { return ProgramPath() }
