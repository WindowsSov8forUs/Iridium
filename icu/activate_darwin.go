//go:build darwin

package icu

import (
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/ebitengine/purego/objc"
)

// AppKit's own application-activated (subtype 1) and -deactivated (2)
// event, posted to one window's process alone through public API, as
// Bridge's background computer use does (bridge.surf, EYHN/kwwk, MIT): the
// window becomes key inside its app without a raise, so it takes pointer
// events as a key window would, while the person's front app stays front.
//
// Made of CGEvent alone: NSEvent's CGEvent registers this process with
// LaunchServices as an instance of its app. Iridium.app's service, registered,
// had an icon in the Dock, and opening the app brought the service to the front
// ("not responding") in place of a window (kumo, 2026-12-22).
func (b *darwinInput) postActivation(active bool) bool {
	ev := b.cg.eventCreate(0)
	if ev == 0 {
		return false
	}
	defer b.cg.cfRelease(ev)
	subtype := int64(2)
	if active {
		subtype = 1
	}
	b.cg.eventSetType(ev, 13) // NSEventTypeAppKitDefined
	b.cg.eventSetLocation(ev, cgPoint{Y: b.cg.displayBounds(b.cg.mainDisplayID()).H})
	b.cg.eventSetIntField(ev, 83, subtype)
	b.cg.eventSetIntField(ev, 51, int64(b.window.ID))
	b.post(ev)
	return true
}

// keyWithoutRaise readies a background window for a press. It reports
// whether it did; Done posts the deactivation once the gesture is over.
func (b *darwinInput) keyWithoutRaise() bool {
	if frontPID() == b.window.PID || !b.postActivation(true) {
		return false
	}
	// AppKit updates its key-window routing before the first event arrives.
	time.Sleep(50 * time.Millisecond)
	return true
}

// frontPID is the active application, read without activating anything.
func frontPID() int32 {
	if _, err := loadVDispAPI(); err != nil {
		return 0
	}
	ws := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
	app := ws.Send(objc.RegisterName("frontmostApplication"))
	return objc.Send[int32](app, objc.RegisterName("processIdentifier"))
}

// fronts is, for each app acted in now, the active one from before.
var fronts struct {
	sync.Mutex
	of map[int32]int32
}

// frontBefore is the active application as an action in pid begins. One that only came to the
// front by another session's action in it is not the person's.
func frontBefore(pid int32) int32 {
	front := frontPID()
	fronts.Lock()
	defer fronts.Unlock()
	if f, ok := fronts.of[front]; ok {
		front = f
	}
	if fronts.of == nil {
		fronts.of = map[int32]int32{}
	}
	fronts.of[pid] = front
	return front
}

func frontKept(pid int32) {
	fronts.Lock()
	defer fronts.Unlock()
	delete(fronts.of, pid)
}

// restoreFrontIfStolen returns foreground status to origFront when a background
// target process (targetPID != origFront) activated itself in response to a
// synthetic accessibility or window event. Never overrides a manual switch to
// any third application (cur != targetPID).
func restoreFrontIfStolen(origFront, targetPID int32) {
	if origFront <= 0 || targetPID <= 0 || origFront == targetPID {
		return
	}
	if frontPID() != targetPID {
		return
	}
	giveFront(origFront)
}

// giveFront makes pid the active application, by accessibility: NSRunningApplication's
// activateWithOptions: registers this process, as postActivation says.
func giveFront(pid int32) {
	ax, err := loadAXAPI()
	if err != nil {
		return
	}
	vapi, err := loadVDispAPI()
	if err != nil {
		return
	}
	app := vapi.axCreateApplication(pid)
	if app == 0 {
		return
	}
	cg, err := loadCG()
	if err != nil {
		return
	}
	defer cg.cfRelease(app)
	ax.setTimeout(app, 1)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	name := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), "AXFrontmost")
	yes := objc.ID(objc.GetClass("NSNumber")).Send(objc.RegisterName("numberWithBool:"), true)
	vapi.axSetAttr(app, uintptr(name), uintptr(yes))
}

// windowsAbove are the windows in front of the one, front first; none when it is not on the
// screen.
func (b *darwinBackend) windowsAbove(id uint32) []Window {
	wins, err := b.Windows()
	if err != nil {
		return nil
	}
	i := slices.IndexFunc(wins, func(w Window) bool { return w.ID == id })
	return wins[:max(i, 0)]
}

// KeepOrder puts back in front the windows its own did come before by itself. An app that
// takes itself for active may bring its window forward (Zen, at Enter in the address bar):
// WindowServer puts it right behind the front app's window, and before everything when the
// front app has just closed its own (kumo's Mac, 2026-12-25). The front app is then still
// another, so frontPID tells nothing. With the window's app in front, the person went there.
func (b *darwinInput) KeepOrder() {
	// A menu brings its window forward: the order is set back once it is closed.
	if len(b.above) == 0 || frontPID() == b.window.PID || b.menusKept() {
		return
	}
	now, err := b.Windows()
	if err != nil {
		return
	}
	back := passed(b.above, now, b.window)
	for _, w := range slices.Backward(back) {
		b.raise(w)
	}
	if len(back) > 0 {
		b.raises++
		if b.raises >= 3 {
			b.above = nil // it will not be held; no tug of war on the person's screen
		}
	}
}

// raise brings a window forward through accessibility, its app not activated: before all
// when its app is in front or the front app shows no window, else behind the front one's.
func (b *darwinInput) raise(w Window) {
	in := *b
	in.window = w
	s := in.openAXSession()
	if s == nil {
		return
	}
	defer s.close()
	if s.targetWin != 0 {
		s.perform(s.targetWin, "AXRaise")
	}
}
