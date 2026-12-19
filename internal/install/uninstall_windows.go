package install

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// installedImage excludes other copies, helper programs and everything under state.
func installedImage(prefix, path string) bool {
	if !strings.EqualFold(filepath.Dir(path), prefix) {
		return false
	}
	name := strings.ToLower(filepath.Base(path))
	if name == exeName || name == exeName+".prev" {
		return true
	}
	suffix, ok := strings.CutPrefix(name, exeName+".old.")
	if !ok {
		return false
	}
	_, err := strconv.ParseUint(suffix, 10, 64)
	return err == nil
}

// stopImage checks and terminates the same process handle, even if a PID is reused.
func stopImage(prefix string, pid uint32) error {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return nil
	} // Already gone or owned by another user.
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil || !installedImage(prefix, windows.UTF16ToString(buf[:n])) {
		return nil
	}
	if err := windows.TerminateProcess(h, 0); err != nil {
		return err
	}
	status, err := windows.WaitForSingleObject(h, 5000)
	if err != nil {
		return err
	}
	if status != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("waiting for process %d", pid)
	}
	return nil
}

// stopApp leaves the uninstaller itself and any other installation running.
func stopApp(prefix string) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snap)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for err = windows.Process32First(snap, &p); err == nil; err = windows.Process32Next(snap, &p) {
		if p.ProcessID == windows.GetCurrentProcessId() || !strings.HasPrefix(strings.ToLower(windows.UTF16ToString(p.ExeFile[:])), exeName) {
			continue
		}
		if e := stopImage(prefix, p.ProcessID); e != nil {
			return e
		}
	}
	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil
	}
	return err
}

// UninstallApp removes only the current user's desktop installation.
func UninstallApp(purge bool) error {
	prefix, err := appDir()
	if err != nil {
		return err
	}
	link, err := startMenuLink()
	if err != nil {
		return err
	}
	return uninstallApp(prefix, link, "iridium", purge)
}

func uninstallApp(prefix, link, unit string, purge bool) error {
	_, task, err := appTask(unit)
	if err != nil {
		return err
	}
	if task != "" && installedImage(prefix, task) {
		// Stop only verified process handles, never an arbitrary task by name.
		if _, err := runTask("/Delete", "/TN", unit, "/F"); err != nil {
			return err
		}
		if err := os.Remove(unitFile(unit)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := stopApp(prefix); err != nil {
		return err
	}
	if err := userPath(prefix, false); err != nil {
		return err
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, uninstallKey); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	for _, p := range []string{link, filepath.Join(prefix, "ir.cmd")} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if purge {
		user, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		for _, dir := range []string{filepath.Join(user, "Iridium"), filepath.Join(prefix, "state"), filepath.Join(prefix, "join")} {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		}
	}
	return removeImages(prefix)
}

// updateFile recognizes only the installer's and updater's top-level side files.
func updateFile(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case exeName + ".trial", exeName + ".refused", exeName + ".next":
		return true
	}
	return strings.HasPrefix(name, ".iridium-install-") || strings.HasPrefix(name, ".iridium-update-")
}

// Windows keeps the running image locked. Rename it before scheduling deletion
// so a reinstall at the original path cannot be removed by the delayed command.
func removeImages(prefix string) error {
	entries, err := os.ReadDir(prefix)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(prefix, e.Name())
		if e.IsDir() || (!installedImage(prefix, path) && !updateFile(e.Name())) {
			continue
		}
		if !strings.EqualFold(path, self) {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	if installedImage(prefix, self) {
		name := exeName + ".old." + strconv.Itoa(os.Getpid())
		if err := os.Rename(self, filepath.Join(prefix, name)); err != nil {
			return err
		}
		system, err := windows.GetSystemDirectory()
		if err != nil {
			return err
		}
		// Only a generated numeric filename reaches cmd. Never recursively
		// remove the install directory: it contains user data.
		line := "for /L %i in (1,1,10) do @if exist Iridium\\" + name + " (del /q Iridium\\" + name + " 2>nul & if exist Iridium\\" + name + " %SystemRoot%\\System32\\ping.exe -n 2 127.0.0.1 >nul)"
		cmd := exec.Command(filepath.Join(system, "cmd.exe"))
		cmd.Dir = filepath.Dir(prefix)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, CmdLine: "cmd.exe /d /c (" + line + ") & rd Iridium 2>nul"}
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	if err := os.Remove(prefix); err != nil && !errors.Is(err, windows.ERROR_DIR_NOT_EMPTY) {
		return err
	}
	return nil
}
