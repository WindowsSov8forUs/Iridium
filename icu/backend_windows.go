//go:build windows

package icu

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"log"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	shcore   = windows.NewLazySystemDLL("shcore.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procSetThreadDpiAwarenessContext = user32.NewProc("SetThreadDpiAwarenessContext")
	procEnumDisplayMonitors          = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW              = user32.NewProc("GetMonitorInfoW")
	procMonitorFromWindow            = user32.NewProc("MonitorFromWindow")
	procEnumWindows                  = user32.NewProc("EnumWindows")
	procIsWindowVisible              = user32.NewProc("IsWindowVisible")
	procIsWindow                     = user32.NewProc("IsWindow")
	procIsIconic                     = user32.NewProc("IsIconic")
	procGetWindow                    = user32.NewProc("GetWindow")
	procGetWindowLongPtrW            = user32.NewProc("GetWindowLongPtrW")
	procGetWindowTextW               = user32.NewProc("GetWindowTextW")
	procGetWindowRect                = user32.NewProc("GetWindowRect")
	procGetWindowThreadProcessId     = user32.NewProc("GetWindowThreadProcessId")
	procGetAncestor                  = user32.NewProc("GetAncestor")
	procGetDC                        = user32.NewProc("GetDC")
	procReleaseDC                    = user32.NewProc("ReleaseDC")
	procPrintWindow                  = user32.NewProc("PrintWindow")
	procGetDpiForWindow              = user32.NewProc("GetDpiForWindow")
	procGetDpiForMonitor             = shcore.NewProc("GetDpiForMonitor")
	procDwmGetWindowAttribute        = dwmapi.NewProc("DwmGetWindowAttribute")
	procCreateCompatibleDC           = gdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection             = gdi32.NewProc("CreateDIBSection")
	procSelectObject                 = gdi32.NewProc("SelectObject")
	procDeleteObject                 = gdi32.NewProc("DeleteObject")
	procDeleteDC                     = gdi32.NewProc("DeleteDC")
	procBitBlt                       = gdi32.NewProc("BitBlt")
	procQueryFullProcessImageNameW   = kernel32.NewProc("QueryFullProcessImageNameW")
)

const (
	gwOwner            = 4
	gaRoot             = 2
	gaRootOwner        = 3
	gwlStyle           = ^uintptr(16 - 1) // -16
	gwlExStyle         = ^uintptr(20 - 1) // -20
	wsExToolWindow     = 0x80
	wsExAppWindow      = 0x40000
	wsExNoActivate     = 0x08000000
	dwmCloaked         = 14
	dwmFrameBounds     = 9
	pwRenderFull       = 2
	srcCopy            = 0x00CC0020
	captureBlt         = 0x40000000
	monitorNearest     = 2
	dpiPerMonitorAware = ^uintptr(4 - 1) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
)

type winRect struct{ Left, Top, Right, Bottom int32 }

func (r winRect) w() int32 { return r.Right - r.Left }
func (r winRect) h() int32 { return r.Bottom - r.Top }

type winPopup struct {
	hwnd windows.HWND
	rect winRect
}

// physical runs f on one OS thread that reads and writes physical pixels:
// every coordinate this backend hands out or takes is a screen pixel, the
// same space as its screenshots, whatever DPI awareness the process has.
func physical(f func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if procSetThreadDpiAwarenessContext.Find() == nil {
		old, _, _ := procSetThreadDpiAwarenessContext.Call(dpiPerMonitorAware)
		if old != 0 {
			defer procSetThreadDpiAwarenessContext.Call(old)
		}
	}
	f()
}

type winBackend struct {
	wgcMu   sync.Mutex
	wgcSess *wgcWindowSession
}

// Close releases any cached Windows.Graphics.Capture session.
func (b *winBackend) Close() error {
	b.wgcMu.Lock()
	defer b.wgcMu.Unlock()
	if b.wgcSess != nil {
		b.wgcSess.Close()
		b.wgcSess = nil
	}
	return nil
}

func (b *winBackend) captureWGC(ctx context.Context, h windows.HWND) (*image.RGBA, error) {
	b.wgcMu.Lock()
	defer b.wgcMu.Unlock()

	now := time.Now()
	notBefore := captureNotBefore(ctx)

	if b.wgcSess != nil {
		sameTarget := b.wgcSess.hwnd == h
		sameSize := sameTarget && b.wgcSess.sameSize()
		img, reopen, devLost, err := b.wgcSess.tryGrabWarm(now, notBefore, sameTarget, sameSize)
		if !reopen {
			if err == nil {
				return img, nil
			}
			dev := b.wgcSess.device()
			b.wgcSess.Close()
			b.wgcSess = nil
			if !devLost {
				return nil, err
			}
			invalidateSharedWGCDevice(dev)
			freshDev, _, derr := acquireSharedWGCDevice()
			if derr != nil {
				return nil, err
			}
			sess, img2, _, oerr := openWGCWindowSession(h, freshDev)
			releaseWGCDeviceRef(freshDev)
			if oerr != nil {
				return nil, oerr
			}
			b.wgcSess = sess
			return img2, nil
		}
		b.wgcSess.Close()
		b.wgcSess = nil
	}
	for attempt := range 2 {
		dev, reused, err := acquireSharedWGCDevice()
		if err != nil {
			return nil, err
		}
		sess, img, devLost, oerr := openWGCWindowSession(h, dev)
		releaseWGCDeviceRef(dev)
		if oerr == nil {
			b.wgcSess = sess
			return img, nil
		}
		if !devLost || !reused || attempt == 1 {
			if devLost {
				invalidateSharedWGCDevice(dev)
			}
			return nil, oerr
		}
		invalidateSharedWGCDevice(dev)
	}
	return nil, fmt.Errorf("WGC open failed")
}

// NewNativeBackend creates the Windows backend: GDI capture and input posted
// to one window, never to the person's own mouse and keyboard.
func NewNativeBackend() (Backend, error) { return &winBackend{}, nil }

// RunPointer is used only by the macOS input backend.
func RunPointer() {}

func (b *winBackend) Permissions() Permissions {
	return Permissions{ScreenRecording: true, Accessibility: true}
}

type monitorInfo struct {
	Size    uint32
	Monitor winRect
	Work    winRect
	Flags   uint32
}

var (
	enumMonitorsMu   sync.Mutex
	enumMonitorsOut  []Display
	enumMonitorsOnce sync.Once
	enumMonitorsCB   uintptr
)

func (b *winBackend) Displays() ([]Display, error) {
	enumMonitorsOnce.Do(func() {
		enumMonitorsCB = windows.NewCallback(func(h, _ uintptr, _ *winRect, _ uintptr) uintptr {
			mi := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
			if r, _, _ := procGetMonitorInfoW.Call(h, uintptr(unsafe.Pointer(&mi))); r != 0 {
				m := mi.Monitor
				enumMonitorsOut = append(enumMonitorsOut, Display{
					Index: len(enumMonitorsOut), ID: uint32(h), Main: mi.Flags&1 != 0,
					OriginX: float64(m.Left), OriginY: float64(m.Top),
					LogicalW: float64(m.w()), LogicalH: float64(m.h()),
					PixelW: int(m.w()), PixelH: int(m.h()), Scale: 1,
				})
			}
			return 1
		})
	})
	enumMonitorsMu.Lock()
	defer enumMonitorsMu.Unlock()
	enumMonitorsOut = enumMonitorsOut[:0]
	physical(func() {
		procEnumDisplayMonitors.Call(0, 0, enumMonitorsCB, 0)
	})
	if len(enumMonitorsOut) == 0 {
		return nil, fmt.Errorf("no display found")
	}
	out := make([]Display, len(enumMonitorsOut))
	copy(out, enumMonitorsOut)
	return out, nil
}

func (b *winBackend) Capture(ctx context.Context, d Display) (image.Image, error) {
	var img *image.RGBA
	var err error
	physical(func() {
		screen, _, _ := procGetDC.Call(0)
		if screen == 0 {
			err = fmt.Errorf("GetDC failed")
			return
		}
		defer procReleaseDC.Call(0, screen)
		img, err = blit(d.PixelW, d.PixelH, func(dc uintptr) bool {
			r, _, _ := procBitBlt.Call(dc, 0, 0, uintptr(d.PixelW), uintptr(d.PixelH), screen, uintptr(int32(d.OriginX)), uintptr(int32(d.OriginY)), srcCopy|captureBlt)
			return r != 0
		})
	})
	return img, err
}

// blit draws into a top-down 32-bit DIB of w x h and returns it as RGBA.
func blit(w, h int, drawFn func(dc uintptr) bool) (*image.RGBA, error) {
	if w < 1 || h < 1 || w*h > 64<<20 {
		return nil, fmt.Errorf("invalid capture size %dx%d", w, h)
	}
	dc, _, _ := procCreateCompatibleDC.Call(0)
	if dc == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(dc)
	bmi := bitmapInfo{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		return nil, fmt.Errorf("CreateDIBSection failed")
	}
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(dc, bmp)
	defer procSelectObject.Call(dc, old)
	if !drawFn(dc) {
		return nil, fmt.Errorf("capture failed")
	}
	src := unsafe.Slice((*byte)(bits), w*h*4)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(src); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = src[i+2], src[i+1], src[i], 255
	}
	return img, nil
}

type bitmapInfo struct {
	Size          uint32
	Width, Height int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPels, YPels  int32
	ClrUsed       uint32
	ClrImportant  uint32
	Colors        [1]uint32
}

func (b *winBackend) Windows() ([]Window, error)    { return b.list(false) }
func (b *winBackend) AllWindows() ([]Window, error) { return b.list(true) }

var (
	enumWindowsMu   sync.Mutex
	enumWindowsAll  bool
	enumWindowsOut  []Window
	enumWindowsOnce sync.Once
	enumWindowsCB   uintptr
)

// list walks top-level windows front to back, as the taskbar shows them.
func (b *winBackend) list(all bool) ([]Window, error) {
	enumWindowsOnce.Do(func() {
		enumWindowsCB = windows.NewCallback(func(h, _ uintptr) uintptr {
			if w, ok := describe(windows.HWND(h)); ok && (enumWindowsAll || !w.Offscreen) {
				enumWindowsOut = append(enumWindowsOut, w)
			}
			return 1
		})
	})
	enumWindowsMu.Lock()
	defer enumWindowsMu.Unlock()
	enumWindowsAll = all
	enumWindowsOut = enumWindowsOut[:0]
	physical(func() {
		procEnumWindows.Call(enumWindowsCB, 0)
	})
	out := make([]Window, len(enumWindowsOut))
	copy(out, enumWindowsOut)
	return out, nil
}

func winClassName(h windows.HWND) string {
	var buf [128]uint16
	n, _, _ := procGetClassNameW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// isBoundOrOwnedPopup reports whether target is bound itself, a descendant of bound,
// an owned popup/dialog of bound (GA_ROOTOWNER), or a visible popup menu (#32768 /
// dropdown / tool popup) belonging to boundPID.
func isBoundOrOwnedPopup(target, bound windows.HWND, boundPID int32) bool {
	if target == 0 || bound == 0 {
		return false
	}
	if target == bound {
		return true
	}
	if root, _, _ := procGetAncestor.Call(uintptr(target), gaRoot); windows.HWND(root) == bound {
		return true
	}
	rootTop := target
	if r, _, _ := procGetAncestor.Call(uintptr(target), gaRoot); r != 0 {
		rootTop = windows.HWND(r)
	}
	rootOwner, _, _ := procGetAncestor.Call(uintptr(rootTop), gaRootOwner)
	owner, _, _ := procGetWindow.Call(uintptr(rootTop), gwOwner)
	ownedByBound := windows.HWND(rootOwner) == bound || windows.HWND(owner) == bound
	var pid uint32
	procGetWindowThreadProcessId.Call(uintptr(rootTop), uintptr(unsafe.Pointer(&pid)))
	samePID := boundPID > 0 && int32(pid) == boundPID
	style, _, _ := procGetWindowLongPtrW.Call(uintptr(rootTop), gwlStyle)
	exStyle, _, _ := procGetWindowLongPtrW.Call(uintptr(rootTop), gwlExStyle)
	return isWinPopupCandidate(winClassName(rootTop), ownedByBound, samePID, style, exStyle)
}

var (
	winPopupEnumMu    sync.Mutex
	winPopupEnumBound windows.HWND
	winPopupEnumPID   int32
	winPopupEnumOut   []winPopup
	winPopupEnumOnce  sync.Once
	winPopupEnumCB    uintptr
)

// winClientPopups returns visible non-cloaked top-level popup/menu HWNDs belonging
// to bound in front-to-back Z-order. Call within physical. Uses a single cached
// Win32 callback so repeated captures never leak Go callback slots (limited to 2000).
func winClientPopups(bound windows.HWND, boundPID int32) []winPopup {
	winPopupEnumOnce.Do(func() {
		winPopupEnumCB = windows.NewCallback(func(h, _ uintptr) uintptr {
			cand := windows.HWND(h)
			if cand == 0 || cand == winPopupEnumBound {
				return 1
			}
			if v, _, _ := procIsWindowVisible.Call(h); v == 0 {
				return 1
			}
			if ic, _, _ := procIsIconic.Call(h); ic != 0 {
				return 1
			}
			var cloaked uint32
			procDwmGetWindowAttribute.Call(h, dwmCloaked, uintptr(unsafe.Pointer(&cloaked)), 4)
			if cloaked != 0 {
				return 1
			}
			if !isBoundOrOwnedPopup(cand, winPopupEnumBound, winPopupEnumPID) {
				return 1
			}
			r, ok := frame(cand)
			if !ok || r.w() <= 1 || r.h() <= 1 {
				return 1
			}
			winPopupEnumOut = append(winPopupEnumOut, winPopup{hwnd: cand, rect: r})
			return 1
		})
	})

	winPopupEnumMu.Lock()
	defer winPopupEnumMu.Unlock()
	winPopupEnumBound = bound
	winPopupEnumPID = boundPID
	winPopupEnumOut = winPopupEnumOut[:0]
	procEnumWindows.Call(winPopupEnumCB, 0)
	if len(winPopupEnumOut) == 0 {
		return nil
	}
	res := make([]winPopup, len(winPopupEnumOut))
	copy(res, winPopupEnumOut)
	return res
}

// describe reads one top-level window. Call within physical.
func describe(h windows.HWND) (Window, bool) {
	if v, _, _ := procIsWindowVisible.Call(uintptr(h)); v == 0 {
		return Window{}, false
	}
	ex, _, _ := procGetWindowLongPtrW.Call(uintptr(h), gwlExStyle)
	owner, _, _ := procGetWindow.Call(uintptr(h), gwOwner)
	if ex&wsExAppWindow == 0 && (ex&wsExToolWindow != 0 || owner != 0) {
		return Window{}, false
	}
	var buf [512]uint16
	n, _, _ := procGetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	title := windows.UTF16ToString(buf[:n])
	r, ok := frame(h)
	if !ok || r.w() < 80 || r.h() < 60 {
		return Window{}, false
	}
	var cloaked uint32
	procDwmGetWindowAttribute.Call(uintptr(h), dwmCloaked, uintptr(unsafe.Pointer(&cloaked)), 4)
	iconic, _, _ := procIsIconic.Call(uintptr(h))
	var pid uint32
	procGetWindowThreadProcessId.Call(uintptr(h), uintptr(unsafe.Pointer(&pid)))
	return Window{
		Offscreen: cloaked != 0 || iconic != 0,
		ID:        uint32(h), PID: int32(pid), App: processName(pid), Title: title,
		OriginX: float64(r.Left), OriginY: float64(r.Top),
		LogicalW: float64(r.w()), LogicalH: float64(r.h()),
		PixelW: int(r.w()), PixelH: int(r.h()), Scale: 1,
	}, true
}

// frame is the window's visible bounds, without the invisible resize border.
func frame(h windows.HWND) (winRect, bool) {
	var r winRect
	if hr, _, _ := procDwmGetWindowAttribute.Call(uintptr(h), dwmFrameBounds, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); hr == 0 && r.w() > 0 {
		return r, true
	}
	ok, _, _ := procGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r)))
	return r, ok != 0
}

func processName(pid uint32) string {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(p)
	var buf [windows.MAX_PATH]uint16
	n := uint32(len(buf))
	if r, _, _ := procQueryFullProcessImageNameW.Call(uintptr(p), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	return strings.TrimSuffix(filepath.Base(windows.UTF16ToString(buf[:n])), ".exe")
}

func captureHWNDPrintWindow(h windows.HWND) (*image.RGBA, winRect, error) {
	var full winRect
	procGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&full)))
	vis, _ := frame(h)
	raw, err := blit(int(full.w()), int(full.h()), func(dc uintptr) bool {
		r, _, _ := procPrintWindow.Call(uintptr(h), dc, pwRenderFull)
		return r != 0
	})
	if err != nil {
		return nil, vis, err
	}
	crop := image.Rect(int(vis.Left-full.Left), int(vis.Top-full.Top), int(vis.Right-full.Left), int(vis.Bottom-full.Top)).Intersect(raw.Bounds())
	if !crop.Empty() && crop != raw.Bounds() {
		out := image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
		draw.Draw(out, out.Bounds(), raw, crop.Min, draw.Src)
		return out, vis, nil
	}
	return raw, vis, nil
}

// CaptureWindow renders one window without raising it. Prefers Windows.Graphics.Capture
// (DWM composition) for non-minimized windows so occluded GPU/Chromium windows render
// cleanly, falling back to PrintWindow(PW_RENDERFULLCONTENT) when WGC is unavailable,
// and composites any visible owned popups/context menus (#32768, dropdowns) on top.
func (b *winBackend) CaptureWindow(ctx context.Context, w Window) (image.Image, error) {
	var img *image.RGBA
	var err error
	physical(func() {
		h := windows.HWND(uintptr(w.ID))
		if iconic, _, _ := procIsIconic.Call(uintptr(h)); iconic != 0 {
			err = fmt.Errorf("window %d is minimized; restore it before capture", w.ID)
			return
		}
		var full winRect
		procGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&full)))
		vis, _ := frame(h)
		var wgcImg *image.RGBA
		var werr error
		now := time.Now()
		if globalWGCBackoff.Allow(w.ID, now) {
			wgcImg, werr = b.captureWGC(ctx, h)
			if werr == nil && wgcImg != nil {
				globalWGCBackoff.RecordSuccess(w.ID)
			} else if globalWGCBackoff.RecordFailure(w.ID, now) {
				log.Printf("icu: windows fast capture failed on window %#x, using PrintWindow for 30s: %v", uintptr(h), werr)
			}
		}
		cloned := false
		if wgcImg != nil {
			crop := winWGCCropRect(wgcImg.Bounds().Dx(), wgcImg.Bounds().Dy(), full.Left, full.Top, full.Right, full.Bottom, vis.Left, vis.Top, vis.Right, vis.Bottom)
			if !crop.Empty() && crop != wgcImg.Bounds() {
				img = image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
				draw.Draw(img, img.Bounds(), wgcImg, crop.Min, draw.Src)
				cloned = true
			} else {
				img = wgcImg // cloned lazily only if an overlapping popup is drawn below
			}
		} else {
			img, vis, err = captureHWNDPrintWindow(h)
			if err != nil {
				return
			}
			cloned = true
		}

		if w.Beyond != (Size{}) {
			wide := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx()+w.Beyond.W, img.Bounds().Dy()+w.Beyond.H))
			draw.Draw(wide, img.Bounds(), img, image.Point{}, draw.Src)
			img, cloned = wide, true
		}
		winRectPx := image.Rect(int(vis.Left), int(vis.Top), int(vis.Left)+img.Bounds().Dx(), int(vis.Top)+img.Bounds().Dy())
		popups := winClientPopups(h, w.PID)
		// Composite in back-to-front order (EnumWindows returned front-to-back).
		for i := len(popups) - 1; i >= 0; i-- {
			p := popups[i]
			pRect := image.Rect(int(p.rect.Left), int(p.rect.Top), int(p.rect.Right), int(p.rect.Bottom))
			if pRect.Intersect(winRectPx).Empty() {
				continue
			}
			if pImg, pVis, perr := captureHWNDPrintWindow(p.hwnd); perr == nil && pImg != nil {
				if !cloned {
					img = CropImage(img, img.Bounds())
					cloned = true
				}
				compositePopupImage(img, int(vis.Left), int(vis.Top), pImg, int(pVis.Left), int(pVis.Top))
			}
		}
	})
	return img, err
}

// Reach is how far past its right and bottom edges the menus, lists and dialogs of w go.
func (b *winBackend) Reach(w Window) (past Size) {
	physical(func() {
		h := windows.HWND(uintptr(w.ID))
		vis, ok := frame(h)
		if !ok {
			return
		}
		own := image.Rect(int(vis.Left), int(vis.Top), int(vis.Right), int(vis.Bottom))
		all := own
		popups := winClientPopups(h, w.PID)
		for i := len(popups) - 1; i >= 0; i-- { // back to front: a submenu after its menu
			p := popups[i].rect
			if r := image.Rect(int(p.Left), int(p.Top), int(p.Right), int(p.Bottom)); r.Overlaps(all) {
				all = all.Union(r)
			}
		}
		const most = 4096 // a popup parked far off is no reason for a huge picture
		past = Size{W: min(most, max(0, all.Max.X-own.Max.X)), H: min(most, max(0, all.Max.Y-own.Max.Y))}
	})
	return past
}

// windowScale converts screen pixels to what the window's own coordinates
// are: 1 for a per-monitor aware window, less for one Windows scales up.
func windowScale(h windows.HWND) float64 {
	wdpi, _, _ := procGetDpiForWindow.Call(uintptr(h))
	mon, _, _ := procMonitorFromWindow.Call(uintptr(h), monitorNearest)
	var mx, my uint32
	if hr, _, _ := procGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&mx)), uintptr(unsafe.Pointer(&my))); hr != 0 || mx == 0 || wdpi == 0 {
		return 1
	}
	return float64(wdpi) / float64(mx)
}
