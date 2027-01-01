//go:build darwin

package icu

import (
	"context"
	"fmt"
	"image"
	"math"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	cgWindowListOptionIncludingWindow  = 1 << 3
	cgWindowImageBoundsIgnoreFraming   = 1 << 0
	cgWindowListOptionOnScreenOnly     = 1 << 0
	cgWindowListExcludeDesktopElements = 1 << 4
	cfStringEncodingUTF8               = 0x08000100
	cfNumberSInt32Type                 = 3
	cfNumberSInt64Type                 = 4
	cfNumberFloat32Type                = 5
	cfNumberFloat64Type                = 6
)

type darwinWinAPI struct {
	windowListCopyInfo     func(option uint32, relativeToWindow uint32) uintptr
	rectMakeWithDict       func(dict uintptr, rect *cgRect) bool
	cfBooleanGetValue      func(boolean uintptr) bool
	cfArrayGetCount        func(arr uintptr) int64
	cfArrayGetValueAtIndex func(arr uintptr, idx int64) uintptr
	cfDictGetValue         func(dict uintptr, key uintptr) uintptr
	cfStringCreateUTF8     func(alloc uintptr, cstr *byte, encoding uint32) uintptr
	cfStringGetCString     func(str uintptr, buf *byte, bufSize int64, encoding uint32) bool
	cfStringGetLength      func(str uintptr) int64
	cfNumberGetValue       func(num uintptr, theType int64, valuePtr unsafe.Pointer) bool
}

var (
	winOnce sync.Once
	winAPI  *darwinWinAPI
	winErr  error
)

func loadWinAPI() (*darwinWinAPI, error) {
	winOnce.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			winErr = err
			return
		}
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			winErr = err
			return
		}
		api := &darwinWinAPI{}
		purego.RegisterLibFunc(&api.windowListCopyInfo, cg, "CGWindowListCopyWindowInfo")
		purego.RegisterLibFunc(&api.rectMakeWithDict, cg, "CGRectMakeWithDictionaryRepresentation")
		purego.RegisterLibFunc(&api.cfBooleanGetValue, cf, "CFBooleanGetValue")
		purego.RegisterLibFunc(&api.cfArrayGetCount, cf, "CFArrayGetCount")
		purego.RegisterLibFunc(&api.cfArrayGetValueAtIndex, cf, "CFArrayGetValueAtIndex")
		purego.RegisterLibFunc(&api.cfDictGetValue, cf, "CFDictionaryGetValue")
		purego.RegisterLibFunc(&api.cfStringCreateUTF8, cf, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&api.cfStringGetCString, cf, "CFStringGetCString")
		purego.RegisterLibFunc(&api.cfStringGetLength, cf, "CFStringGetLength")
		purego.RegisterLibFunc(&api.cfNumberGetValue, cf, "CFNumberGetValue")
		winAPI = api
	})
	return winAPI, winErr
}

func (b *darwinBackend) cfStr(api *darwinWinAPI, s string) uintptr {
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	buf := append([]byte(s), 0)
	return api.cfStringCreateUTF8(0, &buf[0], cfStringEncodingUTF8)
}

func (b *darwinBackend) goStr(api *darwinWinAPI, cf uintptr) string {
	if cf == 0 {
		return ""
	}
	var stack [1024]byte
	if api.cfStringGetCString(cf, &stack[0], int64(len(stack)), cfStringEncodingUTF8) {
		n := 0
		for n < len(stack) && stack[n] != 0 {
			n++
		}
		return string(stack[:n])
	}
	if api.cfStringGetLength == nil {
		return ""
	}
	u16 := api.cfStringGetLength(cf)
	if u16 <= 0 {
		return ""
	}
	big := make([]byte, int(u16)*4+4)
	if !api.cfStringGetCString(cf, &big[0], int64(len(big)), cfStringEncodingUTF8) {
		return ""
	}
	n := 0
	for n < len(big) && big[n] != 0 {
		n++
	}
	return string(big[:n])
}

func (b *darwinBackend) cfInt64(api *darwinWinAPI, cf uintptr) (int64, bool) {
	if cf == 0 {
		return 0, false
	}
	var v int64
	if api.cfNumberGetValue(cf, cfNumberSInt64Type, unsafe.Pointer(&v)) {
		return v, true
	}
	var v32 int32
	if api.cfNumberGetValue(cf, cfNumberSInt32Type, unsafe.Pointer(&v32)) {
		return int64(v32), true
	}
	return 0, false
}

func (b *darwinBackend) cfFloat64(api *darwinWinAPI, cf uintptr) (float64, bool) {
	if cf == 0 {
		return 0, false
	}
	var v float64
	if api.cfNumberGetValue(cf, cfNumberFloat64Type, unsafe.Pointer(&v)) {
		return v, true
	}
	var v32 float32
	if api.cfNumberGetValue(cf, cfNumberFloat32Type, unsafe.Pointer(&v32)) {
		return float64(v32), true
	}
	if i, ok := b.cfInt64(api, cf); ok {
		return float64(i), true
	}
	return 0, false
}

func isOverlayHelperWindow(app, title string) bool {
	if strings.TrimSpace(title) != "" {
		return false
	}
	a := strings.ToLower(strings.TrimSpace(app))
	return a == "cua driver" || a == "cua-driver"
}

// Windows lists visible layer-0 application windows in z-order via CoreGraphics.
func (b *darwinBackend) Windows() ([]Window, error) {
	return b.listWindows(cgWindowListOptionOnScreenOnly, 0, 80, 60)
}

func (b *darwinBackend) AllWindows() ([]Window, error) { return b.listWindows(0, 0, 80, 60) }

// siblingWindowAt finds an onscreen layer-0 auxiliary bar/toolbar window (such as macOS
// fullscreen NSToolbarFullScreenWindow, typically 52pt tall) belonging to pid at pt.
func (b *darwinBackend) siblingWindowAt(pid int32, pt FloatPoint) (Window, bool) {
	wins, err := b.listWindows(cgWindowListOptionOnScreenOnly, 0, 24, 24)
	if err != nil {
		return Window{}, false
	}
	for _, w := range wins {
		if w.PID == pid && pt.X >= w.OriginX && pt.Y >= w.OriginY && pt.X < w.OriginX+w.LogicalW && pt.Y < w.OriginY+w.LogicalH {
			return w, true
		}
	}
	return Window{}, false
}

func (b *darwinBackend) listWindows(options uint32, level int64, minW, minH float64) ([]Window, error) {
	api, err := loadWinAPI()
	if err != nil {
		return nil, err
	}
	arr := api.windowListCopyInfo(options|cgWindowListExcludeDesktopElements, 0)
	if arr == 0 {
		return nil, fmt.Errorf("CGWindowListCopyWindowInfo returned null")
	}
	defer b.cg.cfRelease(arr)

	kOnscreen := b.cfStr(api, "kCGWindowIsOnscreen")
	kNumber := b.cfStr(api, "kCGWindowNumber")
	kPID := b.cfStr(api, "kCGWindowOwnerPID")
	kOwner := b.cfStr(api, "kCGWindowOwnerName")
	kName := b.cfStr(api, "kCGWindowName")
	kLayer := b.cfStr(api, "kCGWindowLayer")
	kBounds := b.cfStr(api, "kCGWindowBounds")
	kAlpha := b.cfStr(api, "kCGWindowAlpha")
	defer func() {
		for _, k := range []uintptr{kOnscreen, kNumber, kPID, kOwner, kName, kLayer, kBounds, kAlpha} {
			if k != 0 {
				b.cg.cfRelease(k)
			}
		}
	}()

	n := api.cfArrayGetCount(arr)
	var out []Window
	for i := int64(0); i < n; i++ {
		dict := api.cfArrayGetValueAtIndex(arr, i)
		if dict == 0 {
			continue
		}
		layer, _ := b.cfInt64(api, api.cfDictGetValue(dict, kLayer))
		if layer != level {
			continue
		}
		if alpha, ok := b.cfFloat64(api, api.cfDictGetValue(dict, kAlpha)); ok && alpha <= 0.01 {
			continue
		}
		id, ok := b.cfInt64(api, api.cfDictGetValue(dict, kNumber))
		if !ok || id <= 0 {
			continue
		}
		pid, _ := b.cfInt64(api, api.cfDictGetValue(dict, kPID))
		app := b.goStr(api, api.cfDictGetValue(dict, kOwner))
		title := b.goStr(api, api.cfDictGetValue(dict, kName))
		if isOverlayHelperWindow(app, title) {
			continue
		}
		var r cgRect
		if bDict := api.cfDictGetValue(dict, kBounds); bDict == 0 || !api.rectMakeWithDict(bDict, &r) {
			continue
		}
		if r.W < minW || r.H < minH {
			continue
		}
		on := api.cfDictGetValue(dict, kOnscreen)
		out = append(out, Window{
			Offscreen: options == 0 && (on == 0 || !api.cfBooleanGetValue(on)),
			ID:        uint32(id),
			PID:       int32(pid),
			App:       app,
			Title:     title,
			Layer:     int(layer),
			OriginX:   r.X,
			OriginY:   r.Y,
			LogicalW:  r.W,
			LogicalH:  r.H,
		})
	}
	return out, nil
}

// CaptureWindow captures a window by CGWindowID, with its open menus, without raising it.
func (b *darwinBackend) CaptureWindow(ctx context.Context, win Window) (image.Image, error) {
	here, err := b.captureHere()
	if err != nil {
		return nil, err
	}
	menus := b.popups(win.PID)
	if !here {
		id := win.ID
		if len(menus) > 0 {
			id = menus[0].ID // a menu is pictured with the window under it
		}
		return b.captureCommand(ctx, "-o", "-l", fmt.Sprint(id))
	}
	if len(menus) > 0 && b.cg.windowsImage != nil {
		ids := make([]uintptr, 0, len(menus)+1)
		for _, m := range menus {
			ids = append(ids, uintptr(m.ID))
		}
		bounds := cgRect{X: win.OriginX, Y: win.OriginY, W: win.LogicalW + float64(win.Beyond.W), H: win.LogicalH + float64(win.Beyond.H)}
		return b.captureWindows(ctx, bounds, append(ids, uintptr(win.ID)))
	}
	// CGRectNull lets WindowServer determine the exact window bounds.
	bounds := cgRect{X: math.Inf(1), Y: math.Inf(1)}
	return b.captureImage(ctx, bounds, cgWindowListOptionIncludingWindow, win.ID, cgWindowImageBoundsIgnoreFraming)
}
