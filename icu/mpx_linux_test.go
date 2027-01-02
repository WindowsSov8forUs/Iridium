//go:build linux

package icu

import (
	"errors"
	"strings"
	"testing"

	x "github.com/jezek/xgb/xproto"
)

// Removing a pointer crashes the person's Qt 6 programs, so none is made while one is open.
func TestX11NoMPXWhileQt6(t *testing.T) {
	c := startXvfb(t)
	root := x.Setup(c).DefaultScreen(c).Root
	mpx, err := openXMPX(c, root)
	if err != nil {
		t.Skipf("MPX unavailable on this X server: %v", err)
	}
	mpx.Close()

	// The window a Qt program keeps; this process has no Qt 5.
	w, err := x.NewWindowId(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.CreateWindowChecked(c, 0, w, root, 0, 0, 1, 1, 0, x.WindowClassInputOnly, 0, 0, nil).Check(); err != nil {
		t.Fatal(err)
	}
	name := qtWindow + "demo"
	if err := x.ChangePropertyChecked(c, x.PropModeReplace, w, x.AtomWmName, x.AtomString, 8, uint32(len(name)), []byte(name)).Check(); err != nil {
		t.Fatal(err)
	}
	var qt errQt6
	if mpx, err := openXMPX(c, root); !errors.As(err, &qt) || qt != "demo" {
		mpx.Close()
		t.Fatalf("openXMPX with a Qt program open: %v, want it refused for demo", err)
	}
}

func TestX11MPXCreateAndCleanup(t *testing.T) {
	c := startXvfb(t)
	root := x.Setup(c).DefaultScreen(c).Root

	coreBefore, err := x.QueryPointer(c, root).Reply()
	if err != nil {
		t.Fatalf("QueryPointer before MPX: %v", err)
	}

	mpx, err := openXMPX(c, root)
	if err != nil {
		t.Skipf("MPX unavailable on this X server: %v", err)
	}
	mpx.createdMaster = true
	defer mpx.Close()
	if mpx.masterPtr == 0 || mpx.masterPtr == 2 || mpx.xtestPtr == 0 {
		t.Fatalf("unexpected MPX IDs: master=%d xtestPtr=%d xtestKbd=%d", mpx.masterPtr, mpx.xtestPtr, mpx.xtestKbd)
	}

	// Pick a target coordinate guaranteed to differ from the current core pointer.
	tx, ty := int16(137), int16(149)
	if coreBefore.RootX == tx && coreBefore.RootY == ty {
		tx, ty = 211, 193
	}

	if err := mpx.move(tx, ty); err != nil {
		t.Fatalf("mpx.move: %v", err)
	}
	if mx, my, _, err := mpx.queryPointer(); err != nil {
		t.Fatalf("mpx.queryPointer after move: %v", err)
	} else if mx != tx || my != ty {
		t.Fatalf("MPX pointer at (%d,%d), want (%d,%d)", mx, my, tx, ty)
	}

	if err := mpx.button(tx, ty, 1, true); err != nil {
		t.Fatalf("mpx.button down: %v", err)
	}
	if _, _, btns, err := mpx.queryPointer(); err != nil {
		t.Fatalf("mpx.queryPointer during press: %v", err)
	} else if btns&(1<<1) == 0 {
		t.Fatalf("MPX button 1 not held in XIQueryPointer mask: %#x", btns)
	}

	if err := mpx.button(tx, ty, 1, false); err != nil {
		t.Fatalf("mpx.button up: %v", err)
	}
	if _, _, btns, err := mpx.queryPointer(); err != nil {
		t.Fatalf("mpx.queryPointer after release: %v", err)
	} else if btns&(1<<1) != 0 {
		t.Fatalf("MPX button 1 remained held after release: %#x", btns)
	}

	coreAfter, err := x.QueryPointer(c, root).Reply()
	if err != nil {
		t.Fatalf("QueryPointer after MPX: %v", err)
	}
	if coreAfter.RootX != coreBefore.RootX || coreAfter.RootY != coreBefore.RootY {
		t.Fatalf("MPX moved Virtual core pointer from (%d,%d) to (%d,%d)",
			coreBefore.RootX, coreBefore.RootY, coreAfter.RootX, coreAfter.RootY)
	}

	mpx.Close()

	devs, err := mpx.queryDevices()
	if err != nil {
		t.Fatalf("queryDevices after Close: %v", err)
	}
	for _, d := range devs {
		if strings.HasPrefix(d.name, mpxMasterName+" ") {
			t.Fatalf("leftover MPX device after Close: id=%d name=%q", d.id, d.name)
		}
	}
}
