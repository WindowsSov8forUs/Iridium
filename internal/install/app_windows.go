package install

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/kumoSleeping/iridium/internal/version"
)

const uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\Iridium`

// appDir is the per-user binary directory. Its state and join subdirectories are data.
func appDir() (string, error) {
	root := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(root) {
		return "", errors.New("LOCALAPPDATA must be an absolute path")
	}
	return filepath.Join(root, "Iridium"), nil
}

func startMenuLink() (string, error) {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Programs, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Iridium.lnk"), nil
}

// PlaceApp is shared by the downloaded desktop program and install --place.
func PlaceApp(launch bool) error {
	prefix, err := appDir()
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	lnk, err := startMenuLink()
	if err != nil {
		return err
	}
	installed := strings.EqualFold(filepath.Clean(self), filepath.Join(prefix, exeName))
	if launch && installed && appCurrent(prefix, lnk) {
		return nil
	}
	dst, err := Place(self, prefix, prefix)
	if err != nil {
		return err
	}
	if err := moveTask("iridium", dst); err != nil {
		return err
	}
	if err := registerApp(dst, lnk); err != nil {
		return err
	}
	if launch && !installed {
		cmd := exec.Command(dst, os.Args[1:]...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
		if err := cmd.Start(); err != nil {
			return err
		}
		os.Exit(0)
	}
	return nil
}

// appCurrent avoids repeating shell registration and starting schtasks on normal launches.
func appCurrent(prefix, lnk string) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue("DisplayVersion")
	if err != nil || v != version.Version {
		return false
	}
	for _, file := range []string{lnk, filepath.Join(prefix, "ir.cmd")} {
		if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// registerApp refreshes the current user's Start menu and Installed apps entry.
func registerApp(dst, lnk string) error {
	if err := shortcut(lnk, dst); err != nil {
		return err
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	uninstall := `"` + dst + `" uninstall --app`
	for key, value := range map[string]string{
		"DisplayName": "Iridium", "Publisher": "Iridium", "InstallLocation": filepath.Dir(dst),
		"DisplayIcon": dst + ",0", "UninstallString": uninstall, "QuietUninstallString": uninstall + " --quiet",
	} {
		if err := k.SetStringValue(key, value); err != nil {
			return err
		}
	}
	for _, key := range []string{"NoModify", "NoRepair"} {
		if err := k.SetDWordValue(key, 1); err != nil {
			return err
		}
	}
	if version.Version != "dev" {
		return k.SetStringValue("DisplayVersion", version.Version)
	}
	return nil
}

// runTask calls Task Scheduler without a console even after the GUI detached.
func runTask(args ...string) ([]byte, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "schtasks.exe"), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd.Output()
}

// appTask reads the registered action, not just the copy kept by the installer.
// A task of the same name created by a different program is left alone.
func appTask(unit string) ([]byte, string, error) {
	raw, err := runTask("/Query", "/TN", unit, "/XML")
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil, "", nil
		}
		return nil, "", err
	}
	text := fromUTF16(raw)
	argv := argvOf("windows", text)
	if len(argv) < 2 || (argv[1] != "run" && argv[1] != "serve") || !bytes.Contains(text, []byte("Iridium (written by iridium install)")) {
		return nil, "", nil
	}
	return text, argv[0], nil
}

// moveTask changes only the executable in an existing Iridium logon task.
// Preserve its arguments, account, triggers and currently running process.
func moveTask(unit, dst string) error {
	raw, current, err := appTask(unit)
	if err != nil || current == "" || strings.EqualFold(current, dst) {
		return err
	}
	file := unitFile(unit)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	var path bytes.Buffer
	if err := xml.EscapeText(&path, []byte(dst)); err != nil {
		return err
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	before, rest, ok := strings.Cut(text, "<Command>")
	_, after, end := strings.Cut(rest, "</Command>")
	if !ok || !end {
		return fmt.Errorf("invalid task: %s", file)
	}
	text = before + "<Command>" + path.String() + "</Command>" + after
	text = strings.Replace(text, `encoding="UTF-8"`, `encoding="UTF-16"`, 1)
	tmp, err := os.CreateTemp(filepath.Dir(file), "task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(utf16File(text))
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if _, err = runTask("/Create", "/TN", unit, "/XML", tmp.Name(), "/F"); err != nil {
		return fmt.Errorf("update task %s: %w", unit, err)
	}
	return os.Rename(tmp.Name(), file)
}
