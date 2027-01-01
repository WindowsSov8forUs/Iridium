//go:build darwin

package icu

import (
	"errors"
	"math"
	"slices"
	"time"

	"github.com/ebitengine/purego/objc"
)

// A menu is a window of its app at this level, open only as long as the app tracks it: it has
// the person's keyboard meanwhile, and its window stands before theirs. So one is closed before
// the action that opened it ends, and opened again for a press in it. Items are pressed through
// accessibility: a tracking menu does not hear posted pointer events.
const cgPopUpMenuLevel = 101

var _ MenuInput = (*darwinInput)(nil)

// popups are pid's windows at the menu level, the front one first.
func (b *darwinBackend) popups(pid int32) []Window {
	wins, err := b.listWindows(cgWindowListOptionOnScreenOnly, cgPopUpMenuLevel, 1, 1)
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(wins, func(w Window) bool { return w.PID != pid })
}

// Reach is how far past its right and bottom edges the open menus of w go.
func (b *darwinBackend) Reach(w Window) (past Size) {
	for _, m := range b.popups(w.PID) {
		past.W = max(past.W, int(math.Ceil(m.OriginX+m.LogicalW-w.OriginX-w.LogicalW)))
		past.H = max(past.H, int(math.Ceil(m.OriginY+m.LogicalH-w.OriginY-w.LogicalH)))
	}
	return past
}

func (b *darwinInput) KeepMenus() { b.keeping = true }

// awaitMenu gives the menu a right press asks for the moment it takes to open: the window let
// go before that would close it.
func (b *darwinInput) awaitMenu() {
	for end := time.Now().Add(250 * time.Millisecond); len(b.popups(b.window.PID)) == 0 && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
}

func (b *darwinInput) menusKept() bool { return b.keeping && len(b.popups(b.window.PID)) > 0 }

// openMenus are where the app's menus are: its windows at their level that hold one. With
// cancel, each is told to go.
func (b *darwinInput) openMenus(cancel bool) []Rect {
	wins := b.popups(b.window.PID)
	if len(wins) == 0 {
		return nil
	}
	s := b.openAXSession()
	if s == nil {
		return nil
	}
	defer s.close()
	var out []Rect
	for _, w := range wins {
		if menu := s.over(FloatPoint{X: w.OriginX + w.LogicalW/2, Y: w.OriginY + w.LogicalH/2}, "AXMenu"); menu != 0 {
			if cancel {
				s.perform(menu, "AXCancel")
			}
			out = append(out, Rect{X1: int(w.OriginX), Y1: int(w.OriginY), X2: int(math.Ceil(w.OriginX + w.LogicalW)), Y2: int(math.Ceil(w.OriginY + w.LogicalH))})
		}
	}
	return out
}

// over is the element at pt, or the nearest one holding it, that has one of roles.
func (s *axSession) over(pt FloatPoint, roles ...string) uintptr {
	var el uintptr
	if s.ax.elementAtPosition(s.app, float32(pt.X), float32(pt.Y), &el) != 0 {
		return 0
	}
	s.hold(el)
	for depth := 0; el != 0 && depth < 4; depth++ {
		if slices.Contains(roles, s.role(el)) {
			return el
		}
		el = s.attr(el, "AXParent")
	}
	return 0
}

func (b *darwinInput) Menus(wait time.Duration) []Rect {
	for end := time.Now().Add(wait); ; time.Sleep(20 * time.Millisecond) {
		if m := b.openMenus(false); len(m) > 0 || !time.Now().Before(end) {
			return m
		}
	}
}

func (b *darwinInput) PressItem(pt FloatPoint, opening bool) (bool, error) {
	s := b.openAXSession()
	if s == nil {
		return false, errors.New(NoAccessRight)
	}
	defer s.close()
	el := s.over(pt, "AXMenuItem")
	if el == 0 {
		return false, errors.New("no menu item there")
	}
	if v := s.attr(el, "AXEnabled"); v != 0 && !objc.Send[bool](objc.ID(v), objc.RegisterName("boolValue")) {
		return false, errors.New("that menu item is greyed out")
	}
	kids := s.attr(el, "AXChildren")
	sub := kids != 0 && s.wapi.cfArrayGetCount(kids) > 0
	if opening && !sub {
		return false, nil
	}
	n := len(b.popups(b.window.PID))
	// An item that brings up a dialog may not answer in time, and has been pressed all the same.
	if !s.perform(el, "AXPress") && len(b.popups(b.window.PID)) >= n {
		return false, errors.New("that menu item could not be pressed")
	}
	if sub {
		for end := time.Now().Add(time.Second); len(b.popups(b.window.PID)) <= n && time.Now().Before(end); {
			time.Sleep(20 * time.Millisecond)
		}
	}
	return sub, nil
}

// Shut closes the menus and lets the window go. Through accessibility: an Esc posted to the
// app is heard by what is in its window too, a web page's own handlers.
func (b *darwinInput) Shut() {
	if !b.keeping {
		return
	}
	b.keeping = false
	for range 3 {
		if len(b.openMenus(true)) == 0 {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	b.Done()
}
