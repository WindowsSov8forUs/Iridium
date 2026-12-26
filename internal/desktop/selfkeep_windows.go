//go:build windows

package desktop

import (
	"os"

	"golang.org/x/sys/windows"
)

// openSelf holds a read-only handle to this running binary with full sharing so Windows updates
// can still rename the on-disk file aside (internal/install/place_windows.go). Never reads .prev.
func openSelf(self string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(self)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		p,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), self), nil
}
