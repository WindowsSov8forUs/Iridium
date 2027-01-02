//go:build linux

package icu

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/res"
	x "github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

const (
	xiOpQueryPointer    = 40
	xiOpWarpPointer     = 41
	xiOpChangeHierarchy = 43
	xiOpQueryVersion    = 47
	xiOpQueryDevice     = 48

	// XInput 1.x device event offsets relative to XInputExtension FirstEvent.
	// Xorg's ProcXTestFakeInput ignores deviceid on core event types (ButtonPress,
	// MotionNotify, KeyPress) and routes them to Virtual core XTEST pointer; only
	// XInput device event types target a specific XTEST slave device.
	xiDeviceValuator      = 0
	xiDeviceKeyPress      = 1
	xiDeviceKeyRelease    = 2
	xiDeviceButtonPress   = 3
	xiDeviceButtonRelease = 4
	xiDeviceMotionNotify  = 5

	xiUseMasterPointer  = 1
	xiUseMasterKeyboard = 2
	xiUseSlavePointer   = 3
	xiUseSlaveKeyboard  = 4

	xiAddMaster    = 1
	xiRemoveMaster = 2
	xiFloating     = 2 // XI2.h: XIAttachToMaster=1, XIFloating=2

	mpxMasterName = "ir-cu"
)

// errQt6 is why no pointer is made, naming a Qt 6 program that is open: removing the pointer,
// as a script does at its end, crashes every such program on the display.
type errQt6 string

func (app errQt6) Error() string {
	return "no second pointer is made while a Qt 6 program is open (" + string(app) + ")"
}

// qtWindow starts the name of a window every Qt program keeps, named for the program.
const qtWindow = "Qt Selection Owner for "

// qt6Open names a Qt 6 program on the display. Qt 5 is told by its library; one that shows
// neither, Qt linked into the program, counts.
func qt6Open(c *xgb.Conn, root x.Window) (app string, open bool) {
	tree, err := x.QueryTree(c, root).Reply()
	if err != nil {
		return "", false
	}
	names := make([]x.GetPropertyCookie, len(tree.Children))
	for i, w := range tree.Children {
		names[i] = x.GetProperty(c, false, w, x.AtomWmName, x.GetPropertyTypeAny, 0, 64)
	}
	for i, w := range tree.Children {
		v, err := names[i].Reply()
		if err != nil {
			continue
		}
		if app, ok := strings.CutPrefix(string(v.Value), qtWindow); ok && !runsQt5(c, w) {
			return app, true
		}
	}
	return "", false
}

// runsQt5 reports whether the process that made w is seen to have Qt 5's X11 library.
func runsQt5(c *xgb.Conn, w x.Window) bool {
	if res.Init(c) != nil {
		return false
	}
	r, err := res.QueryClientIds(c, 1, []res.ClientIdSpec{{Client: uint32(w), Mask: res.ClientIdMaskLocalClientPID}}).Reply()
	if err != nil || len(r.Ids) == 0 || len(r.Ids[0].Value) == 0 {
		return false
	}
	maps, err := os.ReadFile(fmt.Sprintf("/proc/%d/maps", r.Ids[0].Value[0]))
	return err == nil && bytes.Contains(maps, []byte("/libQt5XcbQpa."))
}

// mpxTaken are the pairs in use by scripts running in this process, by number.
var mpxTaken struct {
	sync.Mutex
	n []int
}

func takeMPX() (n int, name string) {
	mpxTaken.Lock()
	defer mpxTaken.Unlock()
	for slices.Contains(mpxTaken.n, n) {
		n++
	}
	mpxTaken.n = append(mpxTaken.n, n)
	if n == 0 {
		return n, mpxMasterName
	}
	return n, fmt.Sprintf("%s-%d", mpxMasterName, n+1)
}

func freeMPX(n int) {
	mpxTaken.Lock()
	defer mpxTaken.Unlock()
	mpxTaken.n = slices.DeleteFunc(mpxTaken.n, func(o int) bool { return o == n })
}

// xMPX drives a dedicated XInput2 master pointer/keyboard pair through its
// auto-created XTEST slave devices, delivering real non-send_event input
// without /dev/uinput or root and without moving the user's primary cursor.
type xMPX struct {
	c             *xgb.Conn
	root          x.Window
	xiMajor       byte
	xiEventBase   byte
	masterPtr     uint16
	xtestPtr      byte
	xtestKbd      byte
	createdMaster bool
	slot          int // of mpxTaken
	name          string
}

type xiDeviceInfo struct {
	id         uint16
	use        uint16
	attachment uint16
	name       string
}

func openXMPX(c *xgb.Conn, root x.Window) (*xMPX, error) {
	if err := xtest.Init(c); err != nil {
		return nil, err
	}
	xtv, err := xtest.GetVersion(c, 2, 2).Reply()
	if err != nil || xtv == nil || xtv.MajorVersion < 2 || (xtv.MajorVersion == 2 && xtv.MinorVersion < 2) {
		return nil, errors.New("XTEST >= 2.2 unavailable")
	}
	ext, err := x.QueryExtension(c, uint16(len("XInputExtension")), "XInputExtension").Reply()
	if err != nil || ext == nil || !ext.Present {
		return nil, errors.New("XInput2 extension unavailable")
	}
	if ext.FirstEvent < 64 || int(ext.FirstEvent)+xiDeviceMotionNotify > 127 {
		return nil, errors.New("XInput device event base unavailable")
	}
	m := &xMPX{c: c, root: root, xiMajor: ext.MajorOpcode, xiEventBase: ext.FirstEvent}
	if err := m.queryVersion(); err != nil {
		return nil, err
	}
	m.slot, m.name = takeMPX()
	if err := m.ensureMaster(); err != nil {
		freeMPX(m.slot)
		return nil, err
	}
	return m, nil
}

func (m *xMPX) Close() {
	if m == nil || m.masterPtr == 0 {
		return
	}
	if m.createdMaster {
		_ = m.removeMaster(m.masterPtr)
	}
	freeMPX(m.slot)
	m.masterPtr = 0
	m.createdMaster = false
}

func (m *xMPX) queryVersion() error {
	buf := make([]byte, 8)
	buf[0] = m.xiMajor
	buf[1] = xiOpQueryVersion
	xgb.Put16(buf[2:], 2)
	xgb.Put16(buf[4:], 2) // major 2
	xgb.Put16(buf[6:], 2) // minor 2
	cookie := m.c.NewCookie(true, true)
	m.c.NewRequest(buf, cookie)
	rep, err := cookie.Reply()
	if err != nil || len(rep) < 12 {
		return errors.New("XIQueryVersion failed")
	}
	if xgb.Get16(rep[8:]) < 2 {
		return errors.New("XInput2 < 2.0")
	}
	return nil
}

func (m *xMPX) queryDevices() ([]xiDeviceInfo, error) {
	buf := make([]byte, 8)
	buf[0] = m.xiMajor
	buf[1] = xiOpQueryDevice
	xgb.Put16(buf[2:], 2)
	xgb.Put16(buf[4:], 0) // XIAllDevices
	cookie := m.c.NewCookie(true, true)
	m.c.NewRequest(buf, cookie)
	rep, err := cookie.Reply()
	if err != nil || len(rep) < 32 {
		return nil, errors.New("XIQueryDevice failed")
	}
	n := int(xgb.Get16(rep[8:]))
	b := 32
	out := make([]xiDeviceInfo, 0, n)
	for i := 0; i < n && b+12 <= len(rep); i++ {
		id := xgb.Get16(rep[b:])
		use := xgb.Get16(rep[b+2:])
		att := xgb.Get16(rep[b+4:])
		ncls := int(xgb.Get16(rep[b+6:]))
		nlen := int(xgb.Get16(rep[b+8:]))
		b += 12
		if b+nlen > len(rep) {
			break
		}
		name := string(rep[b : b+nlen])
		b += (nlen + 3) &^ 3
		for j := 0; j < ncls && b+4 <= len(rep); j++ {
			clen := int(xgb.Get16(rep[b+2:])) * 4
			if clen < 4 || b+clen > len(rep) {
				b = len(rep)
				break
			}
			b += clen
		}
		out = append(out, xiDeviceInfo{id: id, use: use, attachment: att, name: name})
	}
	return out, nil
}

func (m *xMPX) addMaster(name string) error {
	nameBytes := []byte(name)
	paddedName := (len(nameBytes) + 3) &^ 3
	changeBytes := 8 + paddedName
	totalBytes := 8 + changeBytes
	buf := make([]byte, totalBytes)
	buf[0] = m.xiMajor
	buf[1] = xiOpChangeHierarchy
	xgb.Put16(buf[2:], uint16(totalBytes/4))
	buf[4] = 1 // num_changes
	// XIAddMasterInfo
	xgb.Put16(buf[8:], xiAddMaster)
	xgb.Put16(buf[10:], uint16(changeBytes/4))
	xgb.Put16(buf[12:], uint16(len(nameBytes)))
	buf[14] = 1 // send_core: apps that know no XInput2 (Tk, Java) take their presses as core events
	buf[15] = 1 // enable = true
	copy(buf[16:], nameBytes)

	cookie := m.c.NewCookie(true, false)
	m.c.NewRequest(buf, cookie)
	return cookie.Check()
}

func (m *xMPX) removeMaster(deviceID uint16) error {
	buf := make([]byte, 20)
	buf[0] = m.xiMajor
	buf[1] = xiOpChangeHierarchy
	xgb.Put16(buf[2:], 5)
	buf[4] = 1 // num_changes
	xgb.Put16(buf[8:], xiRemoveMaster)
	xgb.Put16(buf[10:], 3)
	xgb.Put16(buf[12:], deviceID)
	buf[14] = xiFloating
	cookie := m.c.NewCookie(true, false)
	m.c.NewRequest(buf, cookie)
	return cookie.Check()
}

func (m *xMPX) ensureMaster() error {
	find := func() (uint16, byte, byte, bool) {
		devs, err := m.queryDevices()
		if err != nil {
			return 0, 0, 0, false
		}
		var mptr, mkbd uint16
		for _, d := range devs {
			if d.use == xiUseMasterPointer && d.name == m.name+" pointer" {
				mptr = d.id
			}
			if d.use == xiUseMasterKeyboard && d.name == m.name+" keyboard" {
				mkbd = d.id
			}
		}
		if mptr == 0 || mptr == 2 {
			return 0, 0, 0, false
		}
		var xptr, xkbd byte
		for _, d := range devs {
			// Bit 7 (0x80) of deviceid is reserved for MORE_EVENTS in XTestFakeInput.
			if d.id < 2 || d.id > 127 {
				continue
			}
			if d.use == xiUseSlavePointer && d.attachment == mptr && strings.Contains(d.name, "XTEST") {
				xptr = byte(d.id)
			}
			if d.use == xiUseSlaveKeyboard && (d.attachment == mkbd || mkbd == 0) && strings.Contains(d.name, "XTEST") && strings.HasPrefix(d.name, m.name+" ") {
				xkbd = byte(d.id)
			}
		}
		return mptr, xptr, xkbd, xptr != 0
	}

	if mptr, xptr, xkbd, ok := find(); ok {
		m.masterPtr, m.xtestPtr, m.xtestKbd = mptr, xptr, xkbd
		return nil
	}
	if app, open := qt6Open(m.c, m.root); open {
		return errQt6(app)
	}
	if err := m.addMaster(m.name); err != nil {
		return err
	}
	mptr, xptr, xkbd, ok := find()
	if !ok {
		return errors.New("MPX master created without XTEST slave pointer")
	}
	m.masterPtr, m.xtestPtr, m.xtestKbd = mptr, xptr, xkbd
	m.createdMaster = true
	return nil
}

func (m *xMPX) warp(rx, ry int16) error {
	if m == nil || m.masterPtr == 0 || m.masterPtr == 2 {
		return errors.New("MPX master pointer not initialized")
	}
	buf := make([]byte, 36)
	buf[0] = m.xiMajor
	buf[1] = xiOpWarpPointer
	xgb.Put16(buf[2:], 9)
	xgb.Put32(buf[4:], 0)              // src_win = None
	xgb.Put32(buf[8:], uint32(m.root)) // dst_win = root
	xgb.Put32(buf[24:], uint32(int32(rx)<<16))
	xgb.Put32(buf[28:], uint32(int32(ry)<<16))
	xgb.Put16(buf[32:], m.masterPtr)
	cookie := m.c.NewCookie(true, false)
	m.c.NewRequest(buf, cookie)
	return cookie.Check()
}

func (m *xMPX) queryPointer() (rx, ry int16, buttons uint32, err error) {
	if m == nil || m.masterPtr == 0 || m.masterPtr == 2 {
		return 0, 0, 0, errors.New("MPX master pointer not initialized")
	}
	buf := make([]byte, 12)
	buf[0] = m.xiMajor
	buf[1] = xiOpQueryPointer
	xgb.Put16(buf[2:], 3)
	xgb.Put32(buf[4:], uint32(m.root))
	xgb.Put16(buf[8:], m.masterPtr)
	cookie := m.c.NewCookie(true, true)
	m.c.NewRequest(buf, cookie)
	rep, err := cookie.Reply()
	if err != nil || len(rep) < 56 {
		return 0, 0, 0, errors.New("XIQueryPointer failed")
	}
	rx = int16(int32(xgb.Get32(rep[16:])) >> 16)
	ry = int16(int32(xgb.Get32(rep[20:])) >> 16)
	if xgb.Get16(rep[34:]) > 0 && len(rep) >= 60 {
		buttons = xgb.Get32(rep[56:])
	}
	return rx, ry, buttons, nil
}

func (m *xMPX) move(rx, ry int16) error {
	return m.warp(rx, ry)
}

func (m *xMPX) button(rx, ry int16, btn byte, down bool) error {
	if err := m.warp(rx, ry); err != nil {
		return err
	}
	ev := m.xiEventBase + xiDeviceButtonPress
	if !down {
		ev = m.xiEventBase + xiDeviceButtonRelease
	}
	return xtest.FakeInputChecked(m.c, ev, btn, x.TimeCurrentTime, x.WindowNone, 0, 0, m.xtestPtr).Check()
}

func (m *xMPX) key(code x.Keycode, down bool) error {
	if m == nil || m.xtestKbd == 0 {
		return errors.New("MPX XTEST keyboard unavailable")
	}
	ev := m.xiEventBase + xiDeviceKeyPress
	if !down {
		ev = m.xiEventBase + xiDeviceKeyRelease
	}
	return xtest.FakeInputChecked(m.c, ev, byte(code), x.TimeCurrentTime, x.WindowNone, 0, 0, m.xtestKbd).Check()
}
