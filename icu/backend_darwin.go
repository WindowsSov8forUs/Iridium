//go:build darwin

package icu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/ebitengine/purego"
	_ "golang.org/x/image/bmp"
)

type cgPoint struct {
	X, Y float64
}

// Flat layout matches Apple's 64-bit CGRect (4 float64s in d0..d3 on arm64).
type cgRect struct {
	X, Y, W, H float64
}

const (
	cgEventLeftMouseDown     = 1
	cgEventLeftMouseUp       = 2
	cgEventRightMouseDown    = 3
	cgEventRightMouseUp      = 4
	cgEventMouseMoved        = 5
	cgEventLeftMouseDragged  = 6
	cgEventRightMouseDragged = 7
	cgEventOtherMouseDown    = 25
	cgEventOtherMouseUp      = 26
	cgEventOtherMouseDragged = 27

	cgMouseButtonLeft   = 0
	cgMouseButtonRight  = 1
	cgMouseButtonCenter = 2

	cgMouseEventClickState = 1
	cgScrollEventUnitLine  = 1

	// Each with the bit of the left key (NX_DEVICELSHIFTKEYMASK and the like), as a
	// keyboard sends it: Flutter reads that bit alone.
	cgFlagMaskShift     uint64 = 0x00020000 | 0x02
	cgFlagMaskControl   uint64 = 0x00040000 | 0x01
	cgFlagMaskAlternate uint64 = 0x00080000 | 0x20
	cgFlagMaskCommand   uint64 = 0x00100000 | 0x08
)

type darwinCG struct {
	windowImage              func(cgRect, uint32, uint32, uint32) uintptr
	windowsImage             func(cgRect, uintptr, uint32) uintptr
	cfArrayCreate            func(alloc uintptr, values *uintptr, count int64, callbacks uintptr) uintptr
	imageWidth               func(uintptr) uintptr
	imageHeight              func(uintptr) uintptr
	createRGB                func() uintptr
	bitmapContext            func(*byte, uintptr, uintptr, uintptr, uintptr, uintptr, uint32) uintptr
	drawImage                func(uintptr, cgRect, uintptr)
	imageRelease             func(uintptr)
	colorSpaceRelease        func(uintptr)
	contextRelease           func(uintptr)
	mainDisplayID            func() uint32
	getActiveDisplayList     func(maxDisplays uint32, activeDisplays *uint32, displayCount *uint32) int32
	displayBounds            func(display uint32) cgRect
	displayCopyMode          func(display uint32) uintptr
	displayModePixelW        func(mode uintptr) uintptr
	displayModePixelH        func(mode uintptr) uintptr
	displayModeRelease       func(mode uintptr)
	preflightScreenCapture   func() bool
	axIsProcessTrusted       func() bool
	setWindowLocation        func(event uintptr, x, y float64)
	eventSetLocation         func(event uintptr, pt cgPoint)
	eventCreate              func(source uintptr) uintptr
	eventSetType             func(event uintptr, kind uint32)
	eventCreateMouseEvent    func(source uintptr, mouseType uint32, pt cgPoint, mouseButton uint32) uintptr
	eventSetIntField         func(event uintptr, field uint32, value int64)
	eventCreateScrollWheel2  func(source uintptr, units uint32, wheelCount uint32, wheel1, wheel2, wheel3 int32) uintptr
	eventCreateKeyboardEvent func(source uintptr, virtualKey uint16, keyDown bool) uintptr
	eventSetFlags            func(event uintptr, flags uint64)
	eventSetUnicodeString    func(event uintptr, stringLength uintptr, unicodeString *uint16)
	eventPostToPID           func(pid int32, event uintptr)
	cfRelease                func(cf uintptr)
}

var (
	cgOnce sync.Once
	cgAPI  *darwinCG
	cgErr  error
)

func loadCG() (*darwinCG, error) {
	cgOnce.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			cgErr = fmt.Errorf("dlopen CoreGraphics: %w", err)
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			cgErr = fmt.Errorf("dlopen CoreFoundation: %w", err)
			return
		}
		as, err := purego.Dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			cgErr = fmt.Errorf("dlopen ApplicationServices: %w", err)
			return
		}

		api := &darwinCG{}
		if sym, err := purego.Dlsym(cg, "CGWindowListCreateImage"); err == nil && sym != 0 {
			purego.RegisterFunc(&api.windowImage, sym)
			purego.RegisterLibFunc(&api.imageWidth, cg, "CGImageGetWidth")
			purego.RegisterLibFunc(&api.imageHeight, cg, "CGImageGetHeight")
			purego.RegisterLibFunc(&api.createRGB, cg, "CGColorSpaceCreateDeviceRGB")
			purego.RegisterLibFunc(&api.bitmapContext, cg, "CGBitmapContextCreate")
			purego.RegisterLibFunc(&api.drawImage, cg, "CGContextDrawImage")
			purego.RegisterLibFunc(&api.imageRelease, cg, "CGImageRelease")
			purego.RegisterLibFunc(&api.colorSpaceRelease, cg, "CGColorSpaceRelease")
			purego.RegisterLibFunc(&api.contextRelease, cg, "CGContextRelease")
		}
		if sym, err := purego.Dlsym(cg, "CGWindowListCreateImageFromArray"); err == nil && sym != 0 {
			purego.RegisterFunc(&api.windowsImage, sym)
			purego.RegisterLibFunc(&api.cfArrayCreate, cf, "CFArrayCreate")
		}
		purego.RegisterLibFunc(&api.mainDisplayID, cg, "CGMainDisplayID")
		purego.RegisterLibFunc(&api.getActiveDisplayList, cg, "CGGetActiveDisplayList")
		purego.RegisterLibFunc(&api.displayBounds, cg, "CGDisplayBounds")
		purego.RegisterLibFunc(&api.displayCopyMode, cg, "CGDisplayCopyDisplayMode")
		purego.RegisterLibFunc(&api.displayModePixelW, cg, "CGDisplayModeGetPixelWidth")
		purego.RegisterLibFunc(&api.displayModePixelH, cg, "CGDisplayModeGetPixelHeight")
		purego.RegisterLibFunc(&api.displayModeRelease, cg, "CGDisplayModeRelease")
		purego.RegisterLibFunc(&api.preflightScreenCapture, cg, "CGPreflightScreenCaptureAccess")
		purego.RegisterLibFunc(&api.axIsProcessTrusted, as, "AXIsProcessTrusted")
		if sym, err := purego.Dlsym(cg, "CGEventSetWindowLocation"); err == nil && sym != 0 {
			purego.RegisterFunc(&api.setWindowLocation, sym)
		}
		purego.RegisterLibFunc(&api.eventSetLocation, cg, "CGEventSetLocation")
		purego.RegisterLibFunc(&api.eventCreate, cg, "CGEventCreate")
		purego.RegisterLibFunc(&api.eventSetType, cg, "CGEventSetType")
		purego.RegisterLibFunc(&api.eventCreateMouseEvent, cg, "CGEventCreateMouseEvent")
		purego.RegisterLibFunc(&api.eventSetIntField, cg, "CGEventSetIntegerValueField")
		purego.RegisterLibFunc(&api.eventCreateScrollWheel2, cg, "CGEventCreateScrollWheelEvent2")
		purego.RegisterLibFunc(&api.eventCreateKeyboardEvent, cg, "CGEventCreateKeyboardEvent")
		purego.RegisterLibFunc(&api.eventSetFlags, cg, "CGEventSetFlags")
		purego.RegisterLibFunc(&api.eventSetUnicodeString, cg, "CGEventKeyboardSetUnicodeString")
		purego.RegisterLibFunc(&api.eventPostToPID, cg, "CGEventPostToPid")
		purego.RegisterLibFunc(&api.cfRelease, cf, "CFRelease")
		cgAPI = api
	})
	return cgAPI, cgErr
}

type darwinBackend struct {
	cg *darwinCG
}

// NewNativeBackend creates the macOS pure-Go backend.
func NewNativeBackend() (Backend, error) {
	cg, err := loadCG()
	if err != nil {
		return nil, err
	}
	return &darwinBackend{cg: cg}, nil
}

func (b *darwinBackend) Permissions() Permissions {
	sr := b.cg.preflightScreenCapture() || screenGivenSince()
	ax := b.cg.axIsProcessTrusted()
	var missing []string
	if !sr {
		missing = append(missing, "Screen Recording")
	}
	if !ax {
		missing = append(missing, "Accessibility")
	}
	hint := ""
	if len(missing) > 0 {
		hint = fmt.Sprintf("Grant %s to this terminal/app in System Settings -> Privacy & Security", strings.Join(missing, " and "))
	}
	return Permissions{
		ScreenRecording: sr,
		Accessibility:   ax,
		Hint:            hint,
	}
}

func (b *darwinBackend) Displays() ([]Display, error) {
	var ids [16]uint32
	var count uint32
	if rc := b.cg.getActiveDisplayList(uint32(len(ids)), &ids[0], &count); rc != 0 {
		return nil, fmt.Errorf("CGGetActiveDisplayList failed: %d", rc)
	}
	mainID := b.cg.mainDisplayID()
	out := make([]Display, 0, count)
	for i := uint32(0); i < count; i++ {
		id := ids[i]
		r := b.cg.displayBounds(id)
		var pw, ph int
		if mode := b.cg.displayCopyMode(id); mode != 0 {
			pw = int(b.cg.displayModePixelW(mode))
			ph = int(b.cg.displayModePixelH(mode))
			b.cg.displayModeRelease(mode)
		}
		if pw <= 0 {
			pw = int(math.Round(r.W))
		}
		if ph <= 0 {
			ph = int(math.Round(r.H))
		}
		scale := 1.0
		if r.W > 0 {
			scale = math.Round(float64(pw)/r.W*100) / 100
		}
		out = append(out, Display{
			Index:    int(i),
			ID:       id,
			Main:     id == mainID,
			OriginX:  r.X,
			OriginY:  r.Y,
			LogicalW: r.W,
			LogicalH: r.H,
			PixelW:   pw,
			PixelH:   ph,
			Scale:    scale,
		})
	}
	return out, nil
}

func screenGivenSince() bool { return ScreenGivenSince != nil && ScreenGivenSince() }

// captureHere: may this process take a picture itself? Screen recording given while it runs, it
// goes on seeing the desktop alone: screencapture, a new process, takes the picture then.
func (b *darwinBackend) captureHere() (bool, error) {
	if b.cg.preflightScreenCapture() {
		return b.cg.windowImage != nil, nil
	}
	if screenGivenSince() {
		return false, nil
	}
	return false, errors.New(NoScreenRight + "; allow this terminal/app in System Settings -> Privacy & Security -> Screen Recording")
}

func (b *darwinBackend) Capture(ctx context.Context, display Display) (image.Image, error) {
	here, err := b.captureHere()
	if err != nil {
		return nil, err
	}
	if !here {
		return b.captureCommand(ctx, "-D", strconv.Itoa(display.Index+1))
	}
	bounds := b.cg.displayBounds(display.ID)
	if bounds.W <= 0 || bounds.H <= 0 {
		return nil, fmt.Errorf("display %d unavailable", display.ID)
	}
	return b.captureImage(ctx, bounds, cgWindowListOptionOnScreenOnly, 0, 0)
}

func (b *darwinBackend) captureImage(ctx context.Context, bounds cgRect, options, id, flags uint32) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	img := b.cg.windowImage(bounds, options, id, flags)
	if img == 0 {
		return nil, fmt.Errorf("CGWindowListCreateImage failed (window %d)", id)
	}
	return b.pixels(ctx, img)
}

// captureWindows pictures the windows of ids as they lie over each other, within bounds.
func (b *darwinBackend) captureWindows(ctx context.Context, bounds cgRect, ids []uintptr) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Without callbacks the array holds the window numbers themselves.
	list := b.cg.cfArrayCreate(0, &ids[0], int64(len(ids)), 0)
	if list == 0 {
		return nil, fmt.Errorf("CFArrayCreate failed")
	}
	defer b.cg.cfRelease(list)
	img := b.cg.windowsImage(bounds, list, 0)
	if img == 0 {
		return nil, fmt.Errorf("CGWindowListCreateImageFromArray failed (%d windows)", len(ids))
	}
	return b.pixels(ctx, img)
}

// pixels is img as Go pixels; it releases img.
func (b *darwinBackend) pixels(ctx context.Context, img uintptr) (image.Image, error) {
	cg := b.cg
	defer cg.imageRelease(img)
	w, h := cg.imageWidth(img), cg.imageHeight(img)
	if w == 0 || h == 0 || w > math.MaxInt/4/h {
		return nil, fmt.Errorf("invalid capture dimensions %dx%d", w, h)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rgb := cg.createRGB()
	if rgb == 0 {
		return nil, fmt.Errorf("CGColorSpaceCreateDeviceRGB failed")
	}
	defer cg.colorSpaceRelease(rgb)

	// Let CoreGraphics convert BGRA (including padded rows) directly into
	// Go's premultiplied RGBA layout. The context borrows Pix until release.
	dst := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	var pin runtime.Pinner
	pin.Pin(&dst.Pix[0])
	defer pin.Unpin()
	const rgba = 4<<12 | 1 // kCGBitmapByteOrder32Big | kCGImageAlphaPremultipliedLast
	bitmap := cg.bitmapContext(&dst.Pix[0], w, h, 8, uintptr(dst.Stride), rgb, rgba)
	if bitmap == 0 {
		return nil, fmt.Errorf("CGBitmapContextCreate failed")
	}
	defer cg.contextRelease(bitmap)
	cg.drawImage(bitmap, cgRect{W: float64(w), H: float64(h)}, img)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return dst, nil
}

// Used on systems without CGWindowListCreateImage, and where captureHere says a new process must.
func (b *darwinBackend) captureCommand(ctx context.Context, args ...string) (image.Image, error) {
	dir, err := os.MkdirTemp("", "ir-cu-cap-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	for _, format := range []string{"bmp", "png"} {
		path := filepath.Join(dir, "frame."+format)
		argv := append([]string{"-x", "-t", format}, args...)
		cmd := exec.CommandContext(ctx, "/usr/sbin/screencapture", append(argv, path)...)
		var out []byte
		if out, err = cmd.CombinedOutput(); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			err = fmt.Errorf("screencapture failed: %w (%s)", err, strings.TrimSpace(string(out)))
			continue
		}
		var f *os.File
		f, err = os.Open(path)
		if err != nil {
			continue
		}
		var frame image.Image
		frame, _, err = image.Decode(f)
		f.Close()
		if err == nil {
			return frame, nil
		}
	}
	return nil, err
}

func (b *darwinBackend) requireAccessibility() error {
	if !b.cg.axIsProcessTrusted() {
		return errors.New(NoAccessRight + "; allow this terminal/app in System Settings -> Privacy & Security -> Accessibility")
	}
	return nil
}

// Each gesture owns its destination. Even if the window disappears halfway
// through a drag, its mouse-up must never be sent to the user's desktop.
type darwinInput struct {
	*darwinBackend
	window       Window
	cursor       *Cursor
	flags        uint64
	last         FloatPoint
	origFront    int32
	lastMethod   string
	primed       bool // the gesture's activation primer is out
	keyed        bool // keyWithoutRaise made the window key; Done undoes it
	dragging     bool
	flutter      bool // see flutterApp
	gecko        bool // see geckoApp
	opened       bool // key-window primer click is out
	keeping      bool // menus are held until Shut
	rightPressed bool
	raises       int      // how often KeepOrder had to
	above        []Window // in front of the window as the action began, front first
	pressedCmd   bool     // PressKey sent a Command shortcut on this gesture
	clickedTop   bool     // MouseButton clicked inside the top titlebar band

	allSelected  bool // the session's last action selected all, unread (SelectAllKeeper)
	leftSelected bool // this one did
}

func (b *darwinBackend) Input(w Window, cursor *Cursor) (Input, error) {
	if err := b.requireAccessibility(); err != nil {
		return nil, err
	}
	if w.ID == 0 || w.PID <= 0 {
		return nil, fmt.Errorf("no window owner at target; take a fresh shot --window ID")
	}
	if b.cg.setWindowLocation == nil {
		return nil, fmt.Errorf("window-directed input unavailable on this macOS version")
	}
	wins, err := b.AllWindows()
	if err != nil {
		return nil, err
	}
	for _, live := range wins {
		if sameFrame(live, w) {
			if live.Offscreen || b.isVirtualDisplayWindow(live) {
				cursor = nil
			}
			return &darwinInput{darwinBackend: b, window: live, cursor: cursor, origFront: frontBefore(live.PID), flutter: flutterApp(live.PID), gecko: geckoApp(live.PID), above: b.windowsAbove(live.ID)}, nil
		}
	}
	return nil, fmt.Errorf("window %d moved or closed; take a fresh screenshot", w.ID)
}

func (b *darwinInput) Point(pt FloatPoint, pressed bool) {
	if b.cursor != nil {
		showPointer(*b.cursor, pt, pressed, b.window.ID)
	}
}

func (b *darwinInput) LastInputMethod() string {
	if b.lastMethod != "" {
		return b.lastMethod
	}
	return "cg_event"
}

func (b *darwinInput) Hold(mods []Modifier) { b.flags = modifierFlags(mods) }

// isVirtualDisplayWindow reports whether w sits on an ir-cu CGVirtualDisplay,
// where spawning the floating main-screen pointer subprocess is invisible and unnecessary.
func (b *darwinBackend) isVirtualDisplayWindow(w Window) bool {
	vapi, err := loadVDispAPI()
	if err != nil || vapi.displayVendorNumber == nil {
		return false
	}
	cx := w.OriginX + w.LogicalW/2
	cy := w.OriginY + w.LogicalH/2
	for _, id := range onlineDisplayIDs(b.cg, vapi) {
		if id == 0 || vapi.displayVendorNumber(id) != virtualDisplayVendorID {
			continue
		}
		db := b.cg.displayBounds(id)
		if cx >= db.X && cx < db.X+db.W && cy >= db.Y && cy < db.Y+db.H {
			return true
		}
	}
	return false
}

// Done ends the gesture: a window made key for it is let go, and any focus
// stolen by a background target process is immediately returned.
func (b *darwinInput) Done() {
	if b.keyed {
		if b.flutter {
			// It hands each key to Dart and back; one still on its way as the app is
			// deactivated is lost.
			time.Sleep(100 * time.Millisecond)
		} else {
			// Let multi-process web views (WKWebView / CEF / Electron) and Qt finish
			// synthesizing click/shortcut responses before applicationDidResignActive.
			time.Sleep(60 * time.Millisecond)
		}
		if b.keeping && b.rightPressed {
			b.awaitMenu()
		}
	}
	if b.menusKept() {
		return // Shut lets the window go
	}
	if b.keyed {
		b.keyed = false
		b.postActivation(false)
	}
	b.KeepOrder()
	restoreFrontIfStolen(b.origFront, b.window.PID)
	frontKept(b.window.PID)
}

// prime readies a background window for its first press: its app becomes active
// inside AppKit without raising.
func (b *darwinInput) prime() {
	if b.primed {
		return
	}
	b.primed = true
	b.keyed = b.keyWithoutRaise()
}

// openWindow makes a background window key inside its own app so views with
// acceptsFirstMouse == false (WKWebView, NSOutlineView/NSTableView, Qt QNSView, CEF)
// and first-responder menu shortcuts do not swallow the real press just to become key.
// Gecko takes an outside (-1,-1) click; standard AppKit windows take a 1px bottom-left
// frame-edge click (1, H-1) intercepted by NSThemeFrame without reaching contentView.
func (b *darwinInput) openWindow() {
	if !b.keyed || b.opened {
		return
	}
	if b.gecko {
		b.opened = true
		for _, kind := range []uint32{cgEventLeftMouseDown, cgEventLeftMouseUp} {
			ev := b.cg.eventCreateMouseEvent(0, kind, cgPoint{X: -1, Y: -1}, cgMouseButtonLeft)
			if ev == 0 {
				return
			}
			b.cg.eventSetIntField(ev, cgMouseEventClickState, 1)
			b.cg.eventSetIntField(ev, 0, 3)
			b.cg.eventSetIntField(ev, 7, 3)
			b.cg.setWindowLocation(ev, -1-b.window.OriginX, -1-b.window.OriginY)
			for _, field := range []uint32{51, 91, 92} {
				b.cg.eventSetIntField(ev, field, int64(b.window.ID))
			}
			b.post(ev)
			b.cg.cfRelease(ev)
		}
		time.Sleep(100 * time.Millisecond)
		return
	}
	if b.window.LogicalW <= 8 || b.window.LogicalH <= 8 {
		return
	}
	b.opened = true
	px := b.window.OriginX + 1
	py := b.window.OriginY + b.window.LogicalH - 1
	for _, kind := range []uint32{cgEventLeftMouseDown, cgEventLeftMouseUp} {
		ev := b.cg.eventCreateMouseEvent(0, kind, cgPoint{X: px, Y: py}, cgMouseButtonLeft)
		if ev == 0 {
			return
		}
		b.cg.eventSetIntField(ev, cgMouseEventClickState, 1)
		b.cg.eventSetIntField(ev, 0, 3)
		b.cg.eventSetIntField(ev, 7, 3)
		b.cg.setWindowLocation(ev, 1, b.window.LogicalH-1)
		for _, field := range []uint32{51, 91, 92} {
			b.cg.eventSetIntField(ev, field, int64(b.window.ID))
		}
		b.post(ev)
		b.cg.cfRelease(ev)
	}
	time.Sleep(35 * time.Millisecond)
}

// Keyboard events are delivered by PID. Do not send a shortcut to a different
// interactive window of the same app, while ignoring non-key toast/notification strips.
func (b *darwinInput) checkKeyboard() error {
	wins, err := b.Windows()
	if err != nil {
		return err
	}
	onscreen := false
	for _, w := range wins {
		if w.PID == b.window.PID && sameFrame(w, b.window) {
			onscreen = true
			break
		}
	}
	if !onscreen {
		return fmt.Errorf("window %d shows on no screen now: keyboard input withheld; take a fresh shot --window %d", b.window.ID, b.window.ID)
	}
	focusedID, standard := b.axKeyboardWindows()
	if focusedID == b.window.ID {
		return nil
	}
	for _, w := range wins {
		if w.PID != b.window.PID {
			continue
		}
		if sameFrame(w, b.window) {
			return nil
		}
		if isTransientToastWindow(w) && w.ID != focusedID {
			continue
		}
		if len(standard) > 0 && !standard[w.ID] {
			continue
		}
		title := w.Title
		if title == "" {
			title = "no title"
		}
		return fmt.Errorf("keys go to the app's first window, which is %d (%s, %.0fx%.0f) and not %d; shot --window %d shows it: a dialog or popup there has to be answered or closed (key esc) first", w.ID, title, w.LogicalW, w.LogicalH, b.window.ID, w.ID)
	}
	return nil
}

// Unheard explains why a background shortcut or titlebar popover trigger may produce no change.
func (b *darwinInput) Unheard() string {
	if frontPID() == b.window.PID {
		return ""
	}
	if b.pressedCmd || b.clickedTop {
		return "note: window is in the background; global search or transient popovers that dismiss when an app is inactive cannot stay open in background mode"
	}
	return ""
}

// WindowServer needs both the global event location and a separate location
// stamp, in the window's own coordinates: a screen point there arrives moved by
// the window's origin (measured on macOS 26.5 and 27.2).
func (b *darwinInput) pointer(ev uintptr, pt FloatPoint) error {
	w := b.window
	if !(pt.X >= w.OriginX && pt.Y >= w.OriginY && pt.X < w.OriginX+w.LogicalW && pt.Y < w.OriginY+w.LogicalH) {
		if sib, ok := b.siblingWindowAt(w.PID, pt); ok {
			w = sib
		} else {
			return fmt.Errorf("target outside window %d", w.ID)
		}
	}
	b.cg.eventSetFlags(ev, b.flags)
	b.cg.eventSetLocation(ev, cgPoint{X: pt.X, Y: pt.Y})
	b.cg.setWindowLocation(ev, pt.X-w.OriginX, pt.Y-w.OriginY)
	// Window number and the two window-under-pointer fields must agree.
	for _, field := range []uint32{51, 91, 92} {
		b.cg.eventSetIntField(ev, field, int64(w.ID))
	}
	b.post(ev)
	b.last = pt
	return nil
}

func (b *darwinInput) post(ev uintptr) {
	b.cg.eventSetIntField(ev, 40, int64(b.window.PID)) // kCGEventTargetUnixProcessID
	b.cg.eventPostToPID(b.window.PID, ev)
}

func (b *darwinInput) postKey(ev uintptr) {
	if b.window.ID != 0 {
		b.cg.eventSetIntField(ev, 51, int64(b.window.ID))
	}
	b.post(ev)
}

func (b *darwinInput) mouse(pt FloatPoint, kind, button uint32, clickState int) error {
	ev := b.cg.eventCreateMouseEvent(0, kind, cgPoint{X: pt.X, Y: pt.Y}, button)
	if ev == 0 {
		return fmt.Errorf("CGEventCreateMouseEvent failed")
	}
	defer b.cg.cfRelease(ev)
	b.cg.eventSetIntField(ev, cgMouseEventClickState, int64(clickState))
	b.cg.eventSetIntField(ev, 3, int64(button))
	// Field 0 marks the phase: 2 a move, 3 the gesture (Cua Driver's recipe).
	// A click carries the window-directed subtype 3; a drag is a plain drag.
	up := kind == cgEventLeftMouseUp || kind == cgEventRightMouseUp || kind == cgEventOtherMouseUp
	switch kind {
	case cgEventMouseMoved:
		b.cg.eventSetIntField(ev, 0, 2)
		b.cg.eventSetIntField(ev, 7, 3)
	case cgEventLeftMouseDragged, cgEventRightMouseDragged, cgEventOtherMouseDragged:
		b.dragging = true
		b.cg.eventSetIntField(ev, 0, 3)
		b.cg.eventSetIntField(ev, 4, int64(math.Round(pt.X)-math.Round(b.last.X)))
		b.cg.eventSetIntField(ev, 5, int64(math.Round(pt.Y)-math.Round(b.last.Y)))
	default:
		b.cg.eventSetIntField(ev, 0, 3)
		if !(up && b.dragging) {
			b.cg.eventSetIntField(ev, 7, 3)
		}
	}
	if up {
		b.dragging = false
	}
	if err := b.pointer(ev, pt); err != nil {
		return err
	}
	switch kind {
	case cgEventMouseMoved, cgEventLeftMouseUp, cgEventRightMouseUp, cgEventOtherMouseUp:
		b.Point(pt, false)
	default:
		b.Point(pt, true)
	}
	return nil
}

func (b *darwinInput) Move(pt FloatPoint) error {
	if b.flutter {
		b.prime()
	}
	return b.mouse(pt, cgEventMouseMoved, cgMouseButtonLeft, 0)
}

func (b *darwinInput) DragMove(pt FloatPoint, btn Button) error {
	switch btn {
	case ButtonRight:
		return b.mouse(pt, cgEventRightMouseDragged, cgMouseButtonRight, 1)
	case ButtonMiddle:
		return b.mouse(pt, cgEventOtherMouseDragged, cgMouseButtonCenter, 1)
	default:
		return b.mouse(pt, cgEventLeftMouseDragged, cgMouseButtonLeft, 1)
	}
}

func (b *darwinInput) MouseButton(pt FloatPoint, btn Button, down bool, clickState int) error {
	kind, button := uint32(cgEventLeftMouseDown), uint32(cgMouseButtonLeft)
	switch btn {
	case ButtonRight:
		kind, button = cgEventRightMouseDown, cgMouseButtonRight
		b.rightPressed = true
	case ButtonMiddle:
		kind, button = cgEventOtherMouseDown, cgMouseButtonCenter
	}
	if down {
		if pt.Y >= b.window.OriginY && pt.Y <= b.window.OriginY+52 {
			b.clickedTop = true
		}
		wasOpened := b.opened
		b.prime()
		b.openWindow()
		if !wasOpened && b.opened {
			// Restore hover over pt now that the window is key (primer moved the pointer away).
			_ = b.mouse(pt, cgEventMouseMoved, cgMouseButtonLeft, 0)
			time.Sleep(15 * time.Millisecond)
		}
	} else {
		kind++ // Each CG mouse-up code follows its down code.
	}
	return b.mouse(pt, kind, button, clickState)
}

func (b *darwinInput) Scroll(pt FloatPoint, dx, dy int) error {
	if b.flutter {
		b.prime()
	}
	remX, remY := dx, dy
	const maxStep = 5
	for step := 0; remX != 0 || remY != 0; step++ {
		if step > 0 {
			time.Sleep(12 * time.Millisecond)
		}
		sx := max(-maxStep, min(maxStep, remX))
		sy := max(-maxStep, min(maxStep, remY))
		if step == 23 {
			sx, sy = remX, remY
		}
		remX -= sx
		remY -= sy
		ev := b.cg.eventCreateScrollWheel2(0, cgScrollEventUnitLine, 2, int32(sy*3), int32(sx*3), 0)
		if ev == 0 {
			return fmt.Errorf("CGEventCreateScrollWheelEvent2 failed")
		}
		err := b.pointer(ev, pt)
		b.cg.cfRelease(ev)
		if err != nil {
			return err
		}
	}
	return nil
}

func (b *darwinInput) ZoomKeys() string { return "cmd" }

func (b *darwinInput) PinchZoom(_ FloatPoint, delta int) error {
	key := KeyCode("=")
	steps := delta
	if delta < 0 {
		key = KeyCode("-")
		steps = -delta
	}
	for i := 0; i < steps; i++ {
		if err := b.PressKey([]Modifier{ModMeta}, key); err != nil {
			return err
		}
		if i+1 < steps {
			time.Sleep(40 * time.Millisecond)
		}
	}
	return nil
}

func (b *darwinInput) TypeText(text string, paste bool) error {
	if text == "" {
		return nil
	}
	if paste || !b.keysHeard(text) {
		if method, ok := b.axWriteFocused(text); ok {
			b.lastMethod = method
			return nil
		}
	}
	if err := b.checkKeyboard(); err != nil {
		return err
	}
	// Only an explicit --paste may temporarily use the system clipboard.
	if paste {
		return b.pasteText(text)
	}
	b.lastMethod = "cg_event"
	return b.typeKeys(text)
}

// typeKeys sends text as key events to the window's process.
func (b *darwinInput) typeKeys(text string) error {
	b.prime()
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	for _, r := range norm {
		vk, shift := darwinRuneKey(r)
		var flags uint64
		if shift {
			flags = cgFlagMaskShift
		}
		units := utf16.Encode([]rune{r})
		down := b.cg.eventCreateKeyboardEvent(0, vk, true)
		up := b.cg.eventCreateKeyboardEvent(0, vk, false)
		if down == 0 || up == 0 {
			if down != 0 {
				b.cg.cfRelease(down)
			}
			if up != 0 {
				b.cg.cfRelease(up)
			}
			return fmt.Errorf("CGEventCreateKeyboardEvent(unicode) failed")
		}
		b.cg.eventSetFlags(down, flags)
		b.cg.eventSetFlags(up, flags)
		b.cg.eventSetUnicodeString(down, uintptr(len(units)), &units[0])
		b.cg.eventSetUnicodeString(up, uintptr(len(units)), &units[0])
		b.postKey(down)
		time.Sleep(5 * time.Millisecond)
		b.postKey(up)
		b.cg.cfRelease(down)
		b.cg.cfRelease(up)
		time.Sleep(5 * time.Millisecond)
	}
	return nil
}

func (b *darwinInput) pasteText(text string) error {
	// Best-effort backup and restore of plain-text clipboard around Cmd+V.
	// Explicitly force UTF-8 locale: under launchd/SSH where LANG is unset, macOS pbcopy
	// silently drops non-ASCII (CJK) bytes unless LC_CTYPE=UTF-8 is present.
	utf8Env := append(os.Environ(), "LC_CTYPE=UTF-8", "LANG=en_US.UTF-8")
	prevCmd := exec.Command("/usr/bin/pbpaste")
	prevCmd.Env = utf8Env
	prev, prevErr := prevCmd.Output()

	cp := exec.Command("/usr/bin/pbcopy")
	cp.Env = utf8Env
	cp.Stdin = strings.NewReader(text)
	if err := cp.Run(); err != nil {
		return fmt.Errorf("pbcopy failed: %w", err)
	}
	time.Sleep(35 * time.Millisecond)
	err := b.PressKey([]Modifier{ModMeta}, KeyCode("v"))
	if err == nil {
		time.Sleep(260 * time.Millisecond)
	}
	if prevErr == nil {
		restore := exec.Command("/usr/bin/pbcopy")
		restore.Env = utf8Env
		restore.Stdin = bytes.NewReader(prev)
		_ = restore.Run()
	}
	return err
}

var darwinKeyCodes = map[KeyCode]uint16{
	"a": 0x00, "s": 0x01, "d": 0x02, "f": 0x03, "h": 0x04, "g": 0x05, "z": 0x06, "x": 0x07,
	"c": 0x08, "v": 0x09, "b": 0x0B, "q": 0x0C, "w": 0x0D, "e": 0x0E, "r": 0x0F, "y": 0x10,
	"t": 0x11, "1": 0x12, "2": 0x13, "3": 0x14, "4": 0x15, "6": 0x16, "5": 0x17, "=": 0x18,
	"9": 0x19, "7": 0x1A, "-": 0x1B, "8": 0x1C, "0": 0x1D, "]": 0x1E, "o": 0x1F, "u": 0x20,
	"[": 0x21, "i": 0x22, "p": 0x23, "enter": 0x24, "l": 0x25, "j": 0x26, "'": 0x27, "k": 0x28,
	";": 0x29, "\\": 0x2A, ",": 0x2B, "/": 0x2C, "n": 0x2D, "m": 0x2E, ".": 0x2F, "tab": 0x30,
	"space": 0x31, "`": 0x32, "backspace": 0x33, "esc": 0x35,
	"f1": 0x7A, "f2": 0x78, "f3": 0x63, "f4": 0x76, "f5": 0x60, "f6": 0x61,
	"f7": 0x62, "f8": 0x64, "f9": 0x65, "f10": 0x6D, "f11": 0x67, "f12": 0x6F,
	"home": 0x73, "pageup": 0x74, "delete": 0x75, "end": 0x77, "pagedown": 0x79,
	"left": 0x7B, "right": 0x7C, "down": 0x7D, "up": 0x7E,
}

var darwinModKeyCodes = map[Modifier]uint16{
	ModMeta:  0x37,
	ModShift: 0x38,
	ModAlt:   0x3A,
	ModCtrl:  0x3B,
}

func modifierFlags(mods []Modifier) uint64 {
	var flags uint64
	for _, m := range mods {
		switch m {
		case ModShift:
			flags |= cgFlagMaskShift
		case ModCtrl:
			flags |= cgFlagMaskControl
		case ModAlt:
			flags |= cgFlagMaskAlternate
		case ModMeta:
			flags |= cgFlagMaskCommand
		}
	}
	return flags
}

func (b *darwinInput) PressKey(mods []Modifier, key KeyCode) error {
	if err := b.checkKeyboard(); err != nil {
		return err
	}
	vk, ok := darwinKeyCodes[key]
	if !ok {
		return fmt.Errorf("unsupported macOS key %q", key)
	}
	b.lastMethod = "cg_event"
	for _, m := range mods {
		if m == ModMeta {
			b.pressedCmd = true
		}
	}
	b.prime()
	b.openWindow()
	flags := modifierFlags(mods)

	// Send modifier keys before the primary key (required by WKWebView/Electron shortcuts like Cmd+V)
	// and always release them in reverse order.
	var held []uint16
	var curFlags uint64
	defer func() {
		for i := len(held) - 1; i >= 0; i-- {
			if ev := b.cg.eventCreateKeyboardEvent(0, held[i], false); ev != 0 {
				b.postKey(ev)
				b.cg.cfRelease(ev)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	for _, m := range mods {
		if mvk, ok := darwinModKeyCodes[m]; ok {
			curFlags |= modifierFlags([]Modifier{m})
			if ev := b.cg.eventCreateKeyboardEvent(0, mvk, true); ev != 0 {
				b.cg.eventSetFlags(ev, curFlags)
				b.postKey(ev)
				b.cg.cfRelease(ev)
				held = append(held, mvk)
				time.Sleep(15 * time.Millisecond)
			}
		}
	}

	down := b.cg.eventCreateKeyboardEvent(0, vk, true)
	up := b.cg.eventCreateKeyboardEvent(0, vk, false)
	if down == 0 || up == 0 {
		if down != 0 {
			b.cg.cfRelease(down)
		}
		if up != 0 {
			b.cg.cfRelease(up)
		}
		return fmt.Errorf("CGEventCreateKeyboardEvent failed for %q", key)
	}
	defer b.cg.cfRelease(down)
	defer b.cg.cfRelease(up)

	b.cg.eventSetFlags(down, flags)
	b.cg.eventSetFlags(up, flags)
	b.postKey(down)
	time.Sleep(35 * time.Millisecond)
	b.postKey(up)
	time.Sleep(15 * time.Millisecond)
	return nil
}
