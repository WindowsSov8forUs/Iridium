package install

import (
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// COM object methods used below, in IShellLinkW and IPersistFile vtable order.
type shellLink struct {
	query, addRef, release                                            uintptr
	getPath, getIDList, setIDList, getDescription, setDescription     uintptr
	getDir, setDir, getArgs, setArgs, getHotkey, setHotkey            uintptr
	getShow, setShow, getIcon, setIcon, setRelative, resolve, setPath uintptr
}

type persistFile struct {
	query, addRef, release, getClass, dirty, load, save uintptr
}

func hr(result uintptr) error {
	if int32(result) < 0 {
		return fmt.Errorf("shortcut: HRESULT %#x", uint32(result))
	}
	return nil
}

// shortcut saves the minimized console shortcut in the current user's Programs folder.
func shortcut(file, dst string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) {
		return err
	}
	defer windows.CoUninitialize()
	cls, _ := windows.GUIDFromString("{00021401-0000-0000-C000-000000000046}")
	iid, _ := windows.GUIDFromString("{000214F9-0000-0000-C000-000000000046}")
	persist, _ := windows.GUIDFromString("{0000010B-0000-0000-C000-000000000046}")
	var l **shellLink
	r, _, _ := windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance").Call(
		uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&l)))
	if err := hr(r); err != nil {
		return err
	}
	self := uintptr(unsafe.Pointer(l))
	defer syscall.SyscallN((*l).release, self)
	for _, v := range []struct {
		fn uintptr
		s  string
	}{{(*l).setPath, dst}, {(*l).setDir, filepath.Dir(dst)}, {(*l).setIcon, dst}} {
		p, err := windows.UTF16PtrFromString(v.s)
		if err != nil {
			return err
		}
		r, _, _ = syscall.SyscallN(v.fn, self, uintptr(unsafe.Pointer(p)), 0)
		if err := hr(r); err != nil {
			return err
		}
	}
	r, _, _ = syscall.SyscallN((*l).setShow, self, windows.SW_SHOWMINNOACTIVE)
	if err := hr(r); err != nil {
		return err
	}
	var f **persistFile
	r, _, _ = syscall.SyscallN((*l).query, self, uintptr(unsafe.Pointer(&persist)), uintptr(unsafe.Pointer(&f)))
	if err := hr(r); err != nil {
		return err
	}
	defer syscall.SyscallN((*f).release, uintptr(unsafe.Pointer(f)))
	path, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	r, _, _ = syscall.SyscallN((*f).save, uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(path)), 1)
	return hr(r)
}
