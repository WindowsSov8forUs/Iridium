//go:build windows

package install

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const exeName = "iridium.exe"

// swap puts the new binary tmp in dst's place. A running dst cannot be replaced, only renamed:
// it is moved aside (an update removes it later, as it does its own).
func swap(tmp, dst string) error {
	err := os.Rename(tmp, dst)
	if err == nil {
		return nil
	}
	old := dst + ".old." + strconv.FormatInt(time.Now().UnixNano(), 10)
	if rerr := os.Rename(dst, old); rerr != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Rename(old, dst)
		return err
	}
	return nil
}

// link writes bin\ir.cmd, which runs dst as ir (a link needs rights a user rarely has), and puts
// bin on the user's Path, for terminals opened from now on and the agents.
func link(dst, bin string) error {
	if bin == "" {
		return nil
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return err
	}
	cmd := "@\"" + dst + "\" ir %*\r\n"
	file := filepath.Join(bin, "ir.cmd")
	if b, _ := os.ReadFile(file); string(b) != cmd {
		if err := os.WriteFile(file, []byte(cmd), 0o755); err != nil {
			return err
		}
	}
	return userPath(bin, true)
}

// userPath preserves the type, quoting and order of all other Path entries.
func userPath(dir string, add bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	cur, typ, err := k.GetStringValue("Path")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	var parts []string
	for _, entry := range strings.Split(cur, ";") {
		if strings.EqualFold(filepath.Clean(strings.Trim(entry, "\"")), filepath.Clean(dir)) {
			if add {
				return nil
			}
			continue
		}
		if cur != "" {
			parts = append(parts, entry)
		}
	}
	if add {
		parts = append(parts, dir)
	}
	v := strings.Join(parts, ";")
	if cur == v {
		return nil
	}
	if typ == registry.EXPAND_SZ {
		err = k.SetExpandStringValue("Path", v)
	} else {
		err = k.SetStringValue("Path", v)
	}
	if err == nil {
		// WM_SETTINGCHANGE, with SMTO_ABORTIFHUNG.
		windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW").Call(0xffff, 0x1a, 0, uintptr(unsafe.Pointer(syscall.StringToUTF16Ptr("Environment"))), 2, 1000, 0)
	}
	return err
}
