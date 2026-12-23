package icu

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/icu/uimark"
)

const (
	DefaultLimit    = 0 // 0 = unlimited marks; only cap when caller explicitly sets --limit.
	DefaultMaxWidth = 1600
	DefaultQuality  = 88

	globalTurbulenceDiff = 0.35 // Fallback screen-switch threshold when backend lacks window z-order.
)

// Options configures one Engine instance.
type Options struct {
	Memory     *MemorySession // Keep frames here. SessionDir is then only for virtual display metadata.
	SessionDir string
	Format     string // "auto", "webp", "jpg", "png"
	Quality    int
	Limit      int
	MaxWidth   int
	KeepRaw    bool // Also save unmarked raw image (default false: marked image only).
	NoZones    bool // Disable 6-zone (A-F) color partitioning; use plain numeric marks 1..N.
	NoOverlay  bool // Skip drawing cursor/last-action markers (uimark boxes still drawn).
	Force      bool // Skip visual drift checks, never change the input destination.
}

// MemorySession holds only the current full-resolution capture and the coordinates
// used to act on it. Its owner serializes scripts that use the same screen.
type MemorySession struct {
	state *FrameState
	full  image.Image
}

// SessionSnapshot is a read-only summary of the latest captured target and action
// in a MemorySession, safe for callers to inspect without touching internal state.
type SessionSnapshot struct {
	Seq        int
	Display    Display
	Window     *Window
	OutSize    Size
	LastAction *ActionRecord
	Cursor     *Point
}

// Snapshot returns a shallow copy of the current target and latest action state.
func (m *MemorySession) Snapshot() (SessionSnapshot, bool) {
	if m == nil || m.state == nil {
		return SessionSnapshot{}, false
	}
	st := m.state
	snap := SessionSnapshot{
		Seq:     st.Seq,
		Display: st.Display,
		OutSize: st.OutSize,
	}
	if st.Window != nil {
		w := *st.Window
		snap.Window = &w
	}
	if st.LastAction != nil {
		a := *st.LastAction
		if a.OutPt != nil {
			pt := *a.OutPt
			a.OutPt = &pt
		}
		snap.LastAction = &a
	}
	if st.Cursor != nil {
		c := *st.Cursor
		snap.Cursor = &c
	}
	return snap, true
}

// ImageBytes estimates the retained pixel storage for the server's cache.
func (m *MemorySession) ImageBytes() int {
	if m.full == nil {
		return 0
	}
	b := m.full.Bounds()
	return 4 * b.Dx() * b.Dy()
}

// Frame is the last image encoded by this invocation, separate from the
// full-resolution capture retained for the next command.
type Frame struct {
	Raw, Marked []byte
	Size        Size
	Marks       []Mark
}

// Engine ties Backend, uimark detection, session state, auto-interception, and wait/diff together.
type Engine struct {
	frame         Frame
	pending       bool
	backend       Backend
	opts          Options
	lastFullImg   image.Image
	lastCaptureAt time.Time
	lastState     *FrameState
	skipEncode    bool
	reuseFresh    bool
	held          *held

	// While a script runs, a mark in it means the one in the picture its author
	// saw: the last before the script, or of a shot or zoom in it. Later steps
	// number the marks anew.
	script   bool
	shown    *FrameState
	shownImg image.Image
	touched  []Point // where the script has acted, in raw pixels
}

// BeginScript binds the marks named in a script to the picture last returned.
func (e *Engine) BeginScript() {
	e.script, e.shown, e.shownImg, e.touched = true, nil, nil, nil
	st, err := e.loadState()
	if err != nil || st == nil || e.lastFullImg == nil && st.FullRawPath == "" {
		return
	}
	if img, err := e.loadFullImage(st.FullRawPath); err == nil {
		e.shown, e.shownImg = st, img
	}
}

func (e *Engine) EndScript() { e.script, e.shown, e.shownImg, e.touched = false, nil, nil, nil }

// markShown is where target, a mark, was in the picture the script's author
// saw. ok is false when target is no mark, or that picture is of another window.
func (e *Engine) markShown(st *FrameState, target string) (px Point, ok bool, err error) {
	if e.shown == nil || st == nil || !isMarkTarget(target) {
		return Point{}, false, nil
	}
	a, b := e.shown.Window, st.Window
	if (a == nil) != (b == nil) || a != nil && (a.ID != b.ID || a.PID != b.PID) || a == nil && e.shown.Display.ID != st.Display.ID {
		return Point{}, false, nil
	}
	r, err := ResolveTarget(e.shown, target, nil)
	return r.PixelPt, true, err
}

// follow finds in cur what was at px in the picture the script's author saw.
func (e *Engine) follow(st *FrameState, px Point, cur image.Image) TrackResult {
	tr := TrackTarget(e.shownImg, cur, px)
	if tr.Found {
		return tr
	}
	// What the script itself changed (a field typed in, a box ticked) looks
	// different and is still the same control.
	in := func(b Rect, p Point) bool { return p.X >= b.X1 && p.X < b.X2 && p.Y >= b.Y1 && p.Y < b.Y2 }
	for _, was := range e.shown.Marks {
		if !in(was.RawBox, px) || !slices.ContainsFunc(e.touched, func(p Point) bool { return in(was.RawBox, p) }) {
			continue
		}
		for _, now := range st.Marks {
			if in(now.RawBox, px) && absInt(now.RawBox.height()-was.RawBox.height())*3 <= was.RawBox.height() {
				return TrackResult{Found: true, NewPx: px}
			}
		}
	}
	return tr
}

// resolve is ResolveTarget for the current frame, with a script's marks taken
// from the picture its author saw.
func (e *Engine) resolve(st *FrameState, target string, cursor *FloatPoint) (ResolvedTarget, error) {
	px, ok, err := e.markShown(st, target)
	if err != nil || !ok {
		if err != nil {
			return ResolvedTarget{}, err
		}
		return ResolveTarget(st, target, cursor)
	}
	tr := e.follow(st, px, e.lastFullImg)
	if !tr.Found && !e.opts.Force {
		return ResolvedTarget{}, fmt.Errorf("%s is no longer where the last picture shows it; take a fresh shot", target)
	}
	return fromPixelPoint(st, tr.NewPx), nil
}

// SetScriptFastMode configures fast chained-script execution: skips intermediate disk encoding
// and reuses <250ms fresh captures between immediately back-to-back script steps (cross-app
// OS window z-order checks still run live on every step).
func (e *Engine) SetScriptFastMode(skipEncode, reuseFresh bool) {
	e.skipEncode = skipEncode
	e.reuseFresh = reuseFresh
}

// Frame returns only the image produced by this invocation. An info command
// must never return a previous screenshot from the session.
func (e *Engine) Frame() Frame { return e.frame }

// FlushLastFrame renders an intermediate step when the rest of the script
// produced no screenshot.
func (e *Engine) FlushLastFrame() (string, error) {
	if !e.pending {
		return "", nil
	}
	st := e.lastState
	prior := *st
	prior.Seq--
	prev := &prior
	res, err := e.commitFrame(st.Display, st.Window, st.Background, e.lastFullImg, st.CropPx.toImage(), st.ZoomZone, prev, st.LastAction, "", nil, "flushed", false, "", 0)
	return res.Marked, err
}

func (e *Engine) loadFullImage(path string) (image.Image, error) {
	if e.lastFullImg != nil {
		return e.lastFullImg, nil
	}
	img, err := LoadImageFile(path)
	if err != nil {
		return nil, err
	}
	e.lastFullImg = img
	return img, nil
}

// NewEngine creates an Engine with normalized defaults.
func NewEngine(b Backend, opts Options) (*Engine, error) {
	if opts.Limit < 0 {
		opts.Limit = 0
	}
	if opts.MaxWidth <= 0 {
		opts.MaxWidth = DefaultMaxWidth
	}
	if opts.Quality <= 0 {
		opts.Quality = DefaultQuality
	}
	fmtName, err := ResolveFormat(opts.Format)
	if err != nil {
		return nil, err
	}
	opts.Format = fmtName
	if opts.Memory != nil {
		return &Engine{backend: b, opts: opts, lastState: opts.Memory.state, lastFullImg: opts.Memory.full}, nil
	}
	if opts.SessionDir == "" {
		dir, err := DefaultSessionDir("", "default")
		if err != nil {
			return nil, err
		}
		opts.SessionDir = dir
	}
	return &Engine{backend: b, opts: opts}, nil
}

func (e *Engine) loadState() (*FrameState, error) {
	if e.opts.Memory != nil {
		return e.lastState, nil
	}
	return LoadState(e.opts.SessionDir)
}

// Status reports OS permissions, displays, cursor, and encoder status.
func (e *Engine) Status() (StatusResult, error) {
	displays, err := e.backend.Displays()
	if err != nil {
		return StatusResult{}, err
	}
	st, _ := e.loadState()
	return StatusResult{
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		Permissions: e.backend.Permissions(),
		Displays:    displays,
		Cursor:      e.pointer(st),
		WebPEncoder: FindWebPEncoder(),
		SessionDir:  e.opts.SessionDir,
	}, nil
}

// Windows lists visible application windows for background targeting.
func (e *Engine) Windows() ([]Window, error) {
	wb, ok := e.backend.(WindowBackend)
	if !ok {
		return nil, fmt.Errorf("background window mode is not supported on %s", runtime.GOOS)
	}
	return wb.Windows()
}

// AllWindows includes offscreen windows for discovery by ID. Screen hit
// testing always uses Windows, which preserves on-screen stacking order.
func (e *Engine) AllWindows() ([]Window, error) {
	if wb, ok := e.backend.(interface{ AllWindows() ([]Window, error) }); ok {
		return wb.AllWindows()
	}
	return e.Windows()
}

func (e *Engine) findWindow(query string) (Window, error) {
	if _, numErr := strconv.ParseUint(strings.TrimSpace(query), 10, 32); numErr == nil {
		wins, err := e.AllWindows()
		if err != nil {
			return Window{}, err
		}
		return resolveWindowQuery(wins, query)
	}
	wins, err := e.Windows()
	if err != nil {
		return Window{}, err
	}
	if w, err := resolveWindowQuery(wins, query); err == nil {
		return w, nil
	}
	// Fallback to windows on other macOS Spaces, preferring titled/larger main windows over helper surfaces.
	if all, aerr := e.AllWindows(); aerr == nil && len(all) > len(wins) {
		sorted := make([]Window, len(all))
		copy(sorted, all)
		for i := 0; i < len(sorted); i++ {
			for j := i + 1; j < len(sorted); j++ {
				ti, tj := strings.TrimSpace(sorted[i].Title) != "", strings.TrimSpace(sorted[j].Title) != ""
				ai, aj := sorted[i].LogicalW*sorted[i].LogicalH, sorted[j].LogicalW*sorted[j].LogicalH
				if (!ti && tj) || (ti == tj && aj > ai) {
					sorted[i], sorted[j] = sorted[j], sorted[i]
				}
			}
		}
		if w, err := resolveWindowQuery(sorted, query); err == nil {
			return w, nil
		}
	}
	return resolveWindowQuery(wins, query)
}

// DisplayUp starts (or returns) the session's isolated virtual display.
// Non-positive width and height leave sizing to the platform backend (macOS matches the
// current main display mode).
func (e *Engine) DisplayUp(width, height int, hiDPI, pip bool) (VirtualDisplayInfo, error) {
	vb, ok := e.backend.(VirtualDisplayBackend)
	if !ok {
		return VirtualDisplayInfo{}, fmt.Errorf("virtual display is not supported on %s", runtime.GOOS)
	}
	return vb.StartVirtualDisplay(e.opts.SessionDir, width, height, hiDPI, pip)
}

// DisplayStatus reports whether the session's virtual display is active.
func (e *Engine) DisplayStatus() (VirtualDisplayInfo, error) {
	vb, ok := e.backend.(VirtualDisplayBackend)
	if !ok {
		return VirtualDisplayInfo{}, fmt.Errorf("virtual display is not supported on %s", runtime.GOOS)
	}
	return vb.VirtualDisplayStatus(e.opts.SessionDir)
}

// DisplayDown pulls every window currently on the virtual display back to the main screen,
// then stops the virtual display daemon.
func (e *Engine) DisplayDown() (VirtualDisplayInfo, error) {
	vb, ok := e.backend.(VirtualDisplayBackend)
	if !ok {
		return VirtualDisplayInfo{}, fmt.Errorf("virtual display is not supported on %s", runtime.GOOS)
	}
	if vd, err := vb.VirtualDisplayStatus(e.opts.SessionDir); err == nil && vd.Active && vd.Display != nil {
		if wb, ok := e.backend.(WindowBackend); ok {
			if mainDisp, err := e.pickDisplay(0); err == nil {
				if wins, err := wb.Windows(); err == nil {
					for _, w := range wins {
						if windowOnDisplay(w, *vd.Display) {
							tx, ty, tw, th := mainDisp.OriginX+100, mainDisp.OriginY+80, w.LogicalW, w.LogicalH
							if orig, ok := vd.SavedWindows[w.ID]; ok {
								tx, ty, tw, th = orig.OriginX, orig.OriginY, orig.LogicalW, orig.LogicalH
							}
							_, _ = e.moveWindowAndWait(vb, wb, w, tx, ty, tw, th)
						}
					}
				}
			}
		}
	}
	if err := vb.StopVirtualDisplay(e.opts.SessionDir); err != nil {
		return VirtualDisplayInfo{}, err
	}
	return VirtualDisplayInfo{Active: false}, nil
}

// DisplayMove moves a window (by ID or app/title match) onto the active virtual display
// and remembers its original frame so DisplayPull/DisplayDown can restore it.
func (e *Engine) DisplayMove(query string) (Window, error) {
	vb, ok := e.backend.(VirtualDisplayBackend)
	if !ok {
		return Window{}, fmt.Errorf("virtual display is not supported on %s", runtime.GOOS)
	}
	wb, ok := e.backend.(WindowBackend)
	if !ok {
		return Window{}, fmt.Errorf("window listing is not supported on %s", runtime.GOOS)
	}
	vd, err := vb.VirtualDisplayStatus(e.opts.SessionDir)
	if err != nil {
		return Window{}, err
	}
	if !vd.Active || vd.Display == nil {
		return Window{}, fmt.Errorf("no active virtual display; run `ir cu display up` first")
	}
	win, err := e.findWindow(query)
	if err != nil {
		return Window{}, err
	}
	if vd.SavedWindows == nil {
		vd.SavedWindows = map[uint32]SavedWindowPos{}
	}
	if _, exists := vd.SavedWindows[win.ID]; !exists {
		vd.SavedWindows[win.ID] = SavedWindowPos{
			WindowID: win.ID,
			App:      win.App,
			OriginX:  win.OriginX,
			OriginY:  win.OriginY,
			LogicalW: win.LogicalW,
			LogicalH: win.LogicalH,
		}
		_ = SaveVirtualDisplayMeta(e.opts.SessionDir, &vd)
	}
	padX, padTop, padBottom := 20.0, 44.0, 20.0
	targetW := math.Min(win.LogicalW, vd.Display.LogicalW-padX*2)
	targetH := math.Min(win.LogicalH, vd.Display.LogicalH-padTop-padBottom)
	if targetW < 400 {
		targetW = vd.Display.LogicalW - padX*2
	}
	if targetH < 300 {
		targetH = vd.Display.LogicalH - padTop - padBottom
	}
	tx := vd.Display.OriginX + padX
	ty := vd.Display.OriginY + padTop
	moved, err := e.moveWindowAndWait(vb, wb, win, tx, ty, targetW, targetH)
	if err != nil {
		return Window{}, err
	}
	return moved, nil
}

// DisplayPull moves a window back to its original position on the main display and waits
// until macOS reports the updated coordinates.
func (e *Engine) DisplayPull(query string) (Window, error) {
	vb, ok := e.backend.(VirtualDisplayBackend)
	if !ok {
		return Window{}, fmt.Errorf("virtual display is not supported on %s", runtime.GOOS)
	}
	wb, ok := e.backend.(WindowBackend)
	if !ok {
		return Window{}, fmt.Errorf("window listing is not supported on %s", runtime.GOOS)
	}
	win, err := e.findWindow(query)
	if err != nil {
		return Window{}, err
	}
	mainDisp, err := e.pickDisplay(0)
	if err != nil {
		return Window{}, err
	}
	tx, ty, tw, th := mainDisp.OriginX+100, mainDisp.OriginY+80, win.LogicalW, win.LogicalH
	if vd, err := vb.VirtualDisplayStatus(e.opts.SessionDir); err == nil && vd.SavedWindows != nil {
		if orig, ok := vd.SavedWindows[win.ID]; ok {
			tx, ty, tw, th = orig.OriginX, orig.OriginY, orig.LogicalW, orig.LogicalH
			delete(vd.SavedWindows, win.ID)
			_ = SaveVirtualDisplayMeta(e.opts.SessionDir, &vd)
		}
	}
	return e.moveWindowAndWait(vb, wb, win, tx, ty, tw, th)
}

func (e *Engine) moveWindowAndWait(vb VirtualDisplayBackend, wb WindowBackend, win Window, tx, ty, tw, th float64) (Window, error) {
	if err := vb.MoveWindow(win, tx, ty, tw, th); err != nil {
		return Window{}, err
	}
	deadline := time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		wins, err := wb.Windows()
		if err != nil {
			continue
		}
		for _, w := range wins {
			if w.ID == win.ID && w.PID == win.PID {
				if math.Abs(w.OriginX-tx) <= 40 && math.Abs(w.OriginY-ty) <= 60 {
					return w, nil
				}
				break
			}
		}
	}
	return Window{}, fmt.Errorf("window %d did not reach the requested display; check windows --all", win.ID)
}

func windowOnDisplay(w Window, d Display) bool {
	cx := w.OriginX + w.LogicalW/2
	cy := w.OriginY + w.LogicalH/2
	return cx >= d.OriginX && cx < d.OriginX+d.LogicalW && cy >= d.OriginY && cy < d.OriginY+d.LogicalH
}

// ShotVirtualDisplay captures the session's active virtual display.
func (e *Engine) ShotVirtualDisplay(ctx context.Context) (StepResult, error) {
	vd, err := e.DisplayStatus()
	if err != nil {
		return StepResult{}, err
	}
	if !vd.Active || vd.Display == nil {
		return StepResult{}, fmt.Errorf("no active virtual display; run `ir cu display up` first")
	}
	return e.Shot(ctx, vd.DisplayIndex)
}

// Shot captures displayIndex (full-screen mode), runs uimark detection, writes marked image, and persists state.
func (e *Engine) Shot(ctx context.Context, displayIndex int) (StepResult, error) {
	start := time.Now()
	disp, err := e.pickDisplay(displayIndex)
	if err != nil {
		return StepResult{}, err
	}
	img, err := e.backend.Capture(ctx, disp)
	if err != nil {
		return StepResult{}, err
	}
	prev, _ := e.loadState()
	return e.commitFrame(disp, nil, false, img, image.Rectangle{}, "", prev, nil, "", nil, "", false, "", time.Since(start).Milliseconds())
}

// ShotWindow captures a single window without bringing it to the foreground and binds the session
// to that window. Clicking works directly in place (or transparently on the virtual display if
// the window was explicitly moved there).
func (e *Engine) ShotWindow(ctx context.Context, query string) (StepResult, error) {
	start := time.Now()
	wb, ok := e.backend.(WindowBackend)
	if !ok {
		return StepResult{}, fmt.Errorf("background window mode is not supported on %s", runtime.GOOS)
	}
	win, err := e.findWindow(query)
	if err != nil {
		return StepResult{}, err
	}
	img, err := wb.CaptureWindow(ctx, win)
	if err != nil {
		return StepResult{}, err
	}
	win = refreshWindowMetrics(win, img)
	disp := e.displayForWindow(win)
	prev, _ := e.loadState()
	return e.commitFrame(disp, &win, true, img, image.Rectangle{}, "", prev, nil, "", nil, "", false, "", time.Since(start).Milliseconds())
}

// Zoom crops a 1:1 hi-res region from the cached full-res raw capture, re-runs landmark detection
// on the zoomed patch, and updates state so subsequent labels click cleanly.
// Target may be a zone letter ("A".."F", cropped with 8% boundary overlap) or any mark/point.
func (e *Engine) Zoom(target string, size int) (StepResult, error) {
	start := time.Now()
	if size <= 0 {
		size = 640
	}
	st, err := e.loadState()
	if err != nil {
		return StepResult{}, err
	}
	if st == nil || e.lastFullImg == nil && st.FullRawPath == "" {
		return StepResult{}, fmt.Errorf("no cached raw screenshot; run `ir cu shot` first")
	}
	fullImg, err := e.loadFullImage(st.FullRawPath)
	if err != nil {
		return StepResult{}, fmt.Errorf("load cached raw image: %w", err)
	}
	b := fullImg.Bounds()

	if z, ok := ParseZoneName(target); ok {
		r := ZoneRect(b, z, 0.08)
		center := r.Min.Add(r.Size().Div(2))
		res := fromPixelPoint(st, Point{X: center.X, Y: center.Y})
		act := &ActionRecord{Op: "zoom", Target: z.Name, OutPt: &res.OutPt, Screen: res.Screen}
		return e.commitFrame(st.Display, st.Window, st.Background, fullImg, r, z.Name, st, act, "", nil, "zoom", false, "", time.Since(start).Milliseconds())
	}

	res, err := e.resolve(st, target, e.pointer(st))
	if err != nil {
		return StepResult{}, err
	}
	halfW := size / 2
	halfH := max(1, (size*3)/8)
	r := image.Rect(res.PixelPt.X-halfW, res.PixelPt.Y-halfH, res.PixelPt.X+halfW, res.PixelPt.Y+halfH)
	if r.Min.X < b.Min.X {
		r = r.Add(image.Pt(b.Min.X-r.Min.X, 0))
	}
	if r.Max.X > b.Max.X {
		r = r.Add(image.Pt(b.Max.X-r.Max.X, 0))
	}
	if r.Min.Y < b.Min.Y {
		r = r.Add(image.Pt(0, b.Min.Y-r.Min.Y))
	}
	if r.Max.Y > b.Max.Y {
		r = r.Add(image.Pt(0, b.Max.Y-r.Max.Y))
	}
	r = r.Intersect(b)
	zoomZone := ""
	if !e.opts.NoZones {
		zoomZone = zoneForPoint(b, image.Pt(res.PixelPt.X, res.PixelPt.Y)).Name
	}
	act := &ActionRecord{Op: "zoom", Target: target, OutPt: &res.OutPt, Screen: res.Screen}
	return e.commitFrame(st.Display, st.Window, st.Background, fullImg, r, zoomZone, st, act, "", nil, "zoom", false, "", time.Since(start).Milliseconds())
}

// Resolve translates target syntax into coordinates without performing any input.
func (e *Engine) Resolve(target string) (ResolveResult, error) {
	st, err := e.loadState()
	if err != nil {
		return ResolveResult{}, err
	}
	res, err := e.resolve(st, target, e.pointer(st))
	if err != nil {
		return ResolveResult{}, err
	}
	dispIdx := 0
	if st != nil {
		dispIdx = st.Display.Index
	}
	return ResolveResult{
		Target:  target,
		OutPt:   res.OutPt,
		PixelPt: res.PixelPt,
		Screen:  res.Screen,
		Display: dispIdx,
	}, nil
}

// inputFor resolves a full-screen target against the same window in the
// screenshot and the live window list. A bound window can be covered: its
// screenshot and input are both addressed directly to its owner.
func (e *Engine) inputFor(st *FrameState, win *Window, point *FloatPoint) (Input, error) {
	if win != nil {
		if cdpIn, ok := openCDPInput(context.Background(), *win, nil); ok {
			return cdpIn, nil
		}
		return e.backend.Input(*win, !e.opts.NoOverlay)
	}
	wb, ok := e.backend.(WindowBackend)
	if !ok {
		return e.backend.Input(Window{}, false)
	}
	if st == nil {
		return nil, fmt.Errorf("take a screenshot before sending input")
	}
	if point == nil {
		point = st.CursorScr
		if point == nil {
			return nil, fmt.Errorf("use shot --window ID or click a target first")
		}
	}
	old := topWindowAt(st.WindowsSnap, *point)
	live, err := wb.Windows()
	if err != nil {
		return nil, err
	}
	now := topWindowAt(live, *point)
	if old == nil || now == nil || !sameFrame(*old, *now) {
		return nil, fmt.Errorf("no stable window at target; take a fresh shot --window ID")
	}
	return e.backend.Input(*now, !e.opts.NoOverlay)
}

func sameFrame(a, b Window) bool {
	return a.ID == b.ID && a.PID == b.PID && a.OriginX == b.OriginX && a.OriginY == b.OriginY && a.LogicalW == b.LogicalW && a.LogicalH == b.LogicalH
}

// pointer is where the virtual pointer was left by the session's last action.
func (e *Engine) pointer(st *FrameState) *FloatPoint {
	if st == nil {
		return nil
	}
	return st.CursorScr
}

func (e *Engine) Type(ctx context.Context, text string, paste bool, wait WaitSpec) (StepResult, error) {
	return e.keyboard(ctx, &ActionRecord{Op: "type", Text: text}, wait, func(in Input, pt *FloatPoint) (string, error) {
		if dt, ok := in.(DirectTyper); ok && pt != nil {
			if method, handled, err := dt.TypeAt(*pt, text, paste); err != nil {
				return "", err
			} else if handled {
				if method == "" {
					method = "type"
				}
				return method, nil
			}
		}
		if err := in.TypeText(text, paste); err != nil {
			return "", err
		}
		if r, ok := in.(InputMethodReporter); ok {
			if m := r.LastInputMethod(); m != "" {
				return m, nil
			}
		}
		return "type", nil
	})
}

func (e *Engine) Key(ctx context.Context, combo string, wait WaitSpec) (StepResult, error) {
	mods, key, err := ParseKeyCombo(combo)
	if err != nil {
		return StepResult{}, err
	}
	return e.keyboard(ctx, &ActionRecord{Op: "key", Key: combo}, wait, func(in Input, pt *FloatPoint) (string, error) {
		if dk, ok := in.(DirectKeyer); ok {
			if method, handled, err := dk.KeyAt(pt, mods, key); err != nil {
				return "", err
			} else if handled {
				if method == "" {
					method = "key"
				}
				return method, nil
			}
		}
		if err := in.PressKey(mods, key); err != nil {
			return "", err
		}
		if r, ok := in.(InputMethodReporter); ok {
			if m := r.LastInputMethod(); m != "" {
				return m, nil
			}
		}
		return "key", nil
	})
}

func (e *Engine) keyboard(ctx context.Context, act *ActionRecord, wait WaitSpec, send func(Input, *FloatPoint) (string, error)) (StepResult, error) {
	st, disp, win, baseImg, baseThumb, intercepted, err := e.prepareScreenAction(ctx, true)
	if err != nil {
		return StepResult{}, err
	}
	if intercepted != nil {
		return *intercepted, nil
	}
	in, err := e.inputFor(st, win, nil)
	if err != nil {
		return StepResult{}, err
	}
	defer in.Done()
	pt := st.cursorFor(disp, win)
	keeper, keeps := in.(SelectAllKeeper)
	if keeps {
		keeper.SetAllSelected(st.AllSelected)
	}
	method, err := send(in, pt)
	if err != nil {
		return StepResult{}, err
	}
	if keeps {
		act.AllSelected = keeper.AllSelected()
	}
	if method == "" {
		method = act.Op
	}
	in.Done()
	wait.typedOn = baseImg
	return e.waitAndCommit(ctx, disp, win, win != nil, st, baseThumb, nil, nil, act, method, wait, false, "")
}

// Wait observes the screen without injecting input until change+settle or fixed duration.
func (e *Engine) Wait(ctx context.Context, wait WaitSpec) (StepResult, error) {
	st, disp, win, _, baseThumb, _, err := e.prepareScreenAction(ctx, false)
	if err != nil {
		return StepResult{}, err
	}
	act := &ActionRecord{Op: "wait"}
	return e.waitAndCommit(ctx, disp, win, st != nil && st.Background && win != nil, st, baseThumb, nil, nil, act, "", wait, false, "")
}

func buildTargetAction(op, target string, res ResolvedTarget, track *TrackResult) *ActionRecord {
	act := &ActionRecord{Op: op, Target: target, OutPt: &res.OutPt, Screen: res.Screen}
	if track != nil && track.Shifted {
		act.Retargeted = true
		d := track.DeltaPx
		act.RetargetDelta = &d
		act.RetargetScore = track.Score
	}
	return act
}

func isMarkTarget(raw string) bool {
	t := strings.TrimSpace(raw)
	if t == "" || strings.EqualFold(t, "here") || strings.HasPrefix(t, "@") || strings.HasPrefix(t, "%") {
		return false
	}
	if _, _, err := parsePairInt(t); err == nil {
		return false
	}
	if _, isZone := ParseZoneName(t); isZone {
		return false
	}
	return true
}

func (e *Engine) prepareTargetAction(ctx context.Context, target string, checkGuard, trackDrift bool) (*FrameState, ResolvedTarget, Display, *Window, image.Image, []byte, *TrackResult, *StepResult, error) {
	st, err := e.loadState()
	if err != nil {
		return nil, ResolvedTarget{}, Display{}, nil, nil, nil, nil, nil, err
	}
	disp, win, err := e.resolveContextSpace(st)
	if err != nil {
		return nil, ResolvedTarget{}, Display{}, nil, nil, nil, nil, nil, err
	}
	if st != nil && win != nil {
		copyState := *st
		copyState.CursorScr = st.cursorFor(disp, win)
		copyState.Window = win
		st = &copyState
	}
	var res ResolvedTarget
	px, shown, err := e.markShown(st, target)
	if err == nil && shown {
		res = fromPixelPoint(st, px)
	} else if err == nil {
		res, err = ResolveTarget(st, target, e.pointer(st))
	}
	if err != nil {
		return nil, ResolvedTarget{}, Display{}, nil, nil, nil, nil, nil, err
	}

	baseImg, baseThumb, intercepted, err := e.runPreActionGuard(ctx, disp, win, st, &res.Screen, checkGuard)
	if err != nil {
		return nil, ResolvedTarget{}, Display{}, nil, nil, nil, nil, nil, err
	}
	if intercepted != nil {
		return st, res, disp, win, nil, nil, nil, intercepted, nil
	}

	// Visual scroll-drift retargeting: compare cached raw patch around res.PixelPt against live baseImg.
	var track *TrackResult
	if (trackDrift || shown) && isMarkTarget(target) && baseImg != nil && st != nil && (e.lastFullImg != nil || st.FullRawPath != "") {
		if prevImg, err := e.loadFullImage(st.FullRawPath); err == nil {
			var tr TrackResult
			if shown {
				tr = e.follow(st, px, baseImg)
			} else {
				tr = TrackTarget(prevImg, baseImg, res.PixelPt)
			}
			track = &tr
			if !tr.Found && !e.opts.Force && checkGuard && trackDrift {
				bg := st.Background && win != nil
				changed := true
				ic, err := e.commitFrame(disp, win, bg, baseImg, image.Rectangle{}, "", st, nil, "", &changed, "intercepted", true, "target_scrolled_away", 0)
				if err != nil {
					return nil, ResolvedTarget{}, Display{}, nil, nil, nil, nil, nil, err
				}
				return st, res, disp, win, nil, nil, track, &ic, nil
			}
			if tr.Found && tr.Shifted {
				res = fromPixelPoint(st, tr.NewPx)
			}
		}
	}
	if e.script && !shown {
		px = res.PixelPt
	}
	if e.script {
		e.touched = append(e.touched, px)
	}

	return st, res, disp, win, baseImg, baseThumb, track, nil, nil
}

func (e *Engine) prepareScreenAction(ctx context.Context, checkGuard bool) (*FrameState, Display, *Window, image.Image, []byte, *StepResult, error) {
	st, err := e.loadState()
	if err != nil {
		return nil, Display{}, nil, nil, nil, nil, err
	}
	disp, win, err := e.resolveContextSpace(st)
	if err != nil {
		return nil, Display{}, nil, nil, nil, nil, err
	}
	baseImg, baseThumb, intercepted, err := e.runPreActionGuard(ctx, disp, win, st, nil, checkGuard)
	if err != nil {
		return nil, Display{}, nil, nil, nil, nil, err
	}
	return st, disp, win, baseImg, baseThumb, intercepted, nil
}

// An unbound display capture can change owners before a click.
func (e *Engine) runPreActionGuard(ctx context.Context, disp Display, win *Window, st *FrameState, targetScreen *FloatPoint, checkGuard bool) (image.Image, []byte, *StepResult, error) {
	bg := st != nil && st.Background && win != nil

	hasWindowGuard := bg
	if !bg && checkGuard && !e.opts.Force && targetScreen != nil && st != nil && len(st.WindowsSnap) > 0 {
		if wb, ok := e.backend.(WindowBackend); ok {
			if liveWins, err := wb.Windows(); err == nil && len(liveWins) > 0 {
				hasWindowGuard = true
				prevTop := topWindowAt(st.WindowsSnap, *targetScreen)
				liveTop := topWindowAt(liveWins, *targetScreen)
				if prevTop != nil && (liveTop == nil || liveTop.PID != prevTop.PID) {
					img, err := e.captureActive(ctx, disp, win, bg)
					if err != nil {
						return nil, nil, nil, err
					}
					changed := true
					reason := fmt.Sprintf("app_changed_before_action:%s", prevTop.App)
					if liveTop != nil {
						reason = fmt.Sprintf("app_changed_before_action:%s->%s", prevTop.App, liveTop.App)
					}
					res, err := e.commitFrame(disp, win, bg, img, image.Rectangle{}, "", st, nil, "", &changed, "intercepted", true, reason, 0)
					if err != nil {
						return nil, nil, nil, err
					}
					return nil, nil, &res, nil
				}
			}
		}
	}

	// 3. In chained scripts, reuse a fresh (<250ms) in-memory capture from the immediately
	// preceding step to avoid spawning a redundant screencapture subprocess (cross-app z-order
	// guard above still runs live).
	if e.reuseFresh && e.lastFullImg != nil && time.Since(e.lastCaptureAt) < 250*time.Millisecond && st != nil && len(st.PrevThumb) == thumbW*thumbH {
		return e.lastFullImg, st.PrevThumb, nil, nil
	}
	// Otherwise capture a fresh baseline for post-action wait/diff and visual tracking.
	img, err := e.captureActive(ctx, disp, win, bg)
	if err != nil {
		if st != nil && len(st.PrevThumb) == thumbW*thumbH {
			return nil, st.PrevThumb, nil, nil
		}
		return nil, nil, nil, err
	}
	th, _, _ := Thumbnail(img)
	if checkGuard && !e.opts.Force && !hasWindowGuard && st != nil && len(st.PrevThumb) == thumbW*thumbH {
		if DiffRatio(st.PrevThumb, th) >= globalTurbulenceDiff {
			changed := true
			res, err := e.commitFrame(disp, win, bg, img, image.Rectangle{}, "", st, nil, "", &changed, "intercepted", true, "screen_changed_before_action", 0)
			if err != nil {
				return nil, nil, nil, err
			}
			return nil, nil, &res, nil
		}
	}
	return img, th, nil, nil
}

func topWindowAt(wins []Window, pt FloatPoint) *Window {
	for i := range wins {
		w := &wins[i]
		if pt.X >= w.OriginX && pt.X < w.OriginX+w.LogicalW && pt.Y >= w.OriginY && pt.Y < w.OriginY+w.LogicalH {
			return w
		}
	}
	return nil
}

func (w Window) frame() image.Rectangle {
	return image.Rect(int(math.Round(w.OriginX)), int(math.Round(w.OriginY)), int(math.Round(w.OriginX+w.LogicalW)), int(math.Round(w.OriginY+w.LogicalH)))
}

// covered: do the windows in front of w hide all of it? wins is front to back.
func covered(w Window, wins []Window) bool {
	i := slices.IndexFunc(wins, func(o Window) bool { return o.ID == w.ID })
	return i > 0 && hides(wins[:i], w.frame())
}

// hides: what the first window over r leaves of it, the ones after must hide.
func hides(over []Window, r image.Rectangle) bool {
	for i, o := range over {
		c := r.Intersect(o.frame())
		if c.Empty() {
			continue
		}
		for _, rest := range []image.Rectangle{
			{Min: r.Min, Max: image.Pt(r.Max.X, c.Min.Y)},
			{Min: image.Pt(r.Min.X, c.Max.Y), Max: r.Max},
			{Min: image.Pt(r.Min.X, c.Min.Y), Max: image.Pt(c.Min.X, c.Max.Y)},
			{Min: image.Pt(c.Max.X, c.Min.Y), Max: image.Pt(r.Max.X, c.Max.Y)},
		} {
			if !rest.Empty() && !hides(over[i+1:], rest) {
				return false
			}
		}
		return true
	}
	return false
}

func (e *Engine) resolveContextSpace(st *FrameState) (Display, *Window, error) {
	if st != nil && st.Background && st.Window != nil {
		wins, err := e.AllWindows()
		if err != nil {
			return Display{}, nil, err
		}
		for _, w := range wins {
			if w.ID != st.Window.ID || w.PID != st.Window.PID {
				continue
			}
			if w.LogicalW != st.Window.LogicalW || w.LogicalH != st.Window.LogicalH {
				return Display{}, nil, fmt.Errorf("window %d resized; take a fresh shot --window %d", w.ID, w.ID)
			}
			w.PixelW, w.PixelH, w.Scale = st.Window.PixelW, st.Window.PixelH, st.Window.Scale
			return e.displayForWindow(w), &w, nil
		}
		return Display{}, nil, fmt.Errorf("bound window %d (%s) unavailable; take a fresh shot --window ID", st.Window.ID, st.Window.App)
	}
	idx := 0
	if st != nil {
		idx = st.Display.Index
	}
	disp, err := e.pickDisplay(idx)
	return disp, nil, err
}

func (st *FrameState) cursorFor(d Display, w *Window) *FloatPoint {
	if st == nil || st.CursorScr == nil {
		return nil
	}
	if w == nil && st.Window == nil && st.Display.ID == d.ID {
		return st.CursorScr
	}
	if w == nil || st.Window == nil || w.ID != st.Window.ID || w.PID != st.Window.PID {
		return nil
	}
	return &FloatPoint{X: st.CursorScr.X + w.OriginX - st.Window.OriginX, Y: st.CursorScr.Y + w.OriginY - st.Window.OriginY}
}

func (e *Engine) captureActive(ctx context.Context, disp Display, win *Window, bg bool) (image.Image, error) {
	if bg && win != nil {
		if img, ok, err := cdpCaptureWindow(ctx, *win); err == nil && ok && img != nil {
			return img, nil
		}
		wb, ok := e.backend.(WindowBackend)
		if !ok {
			return nil, fmt.Errorf("background window mode unsupported")
		}
		return wb.CaptureWindow(ctx, *win)
	}
	return e.backend.Capture(ctx, disp)
}

func (e *Engine) waitAndCommit(ctx context.Context, disp Display, win *Window, bg bool, prev *FrameState, baseThumb, baseROI []byte, roiCenter *Point, act *ActionRecord, method string, wait WaitSpec, interrupted bool, interruptReason string) (StepResult, error) {
	captureFn := func(c context.Context) (image.Image, error) {
		img, err := e.captureActive(c, disp, win, bg)
		if err == nil || !bg || win == nil {
			return img, err
		}
		// The action may have resized the window: its picture is taken again at the size it has now.
		wins, werr := e.AllWindows()
		if werr != nil {
			return nil, err
		}
		for _, w := range wins {
			if w.ID == win.ID && w.PID == win.PID && !sameFrame(w, *win) {
				win = &w
				return e.captureActive(c, disp, win, bg)
			}
		}
		return nil, err
	}
	wres, err := WaitForScreenROI(ctx, captureFn, baseThumb, baseROI, roiCenter, wait)
	if err != nil {
		// If the action closed the bound window (e.g. Cmd+Q or close button), report cleanly instead of failing.
		if bg && win != nil {
			if wb, ok := e.backend.(WindowBackend); ok {
				if wins, werr := wb.Windows(); werr == nil {
					stillOpen := false
					for _, w := range wins {
						if w.ID == win.ID {
							stillOpen = true
							break
						}
					}
					if !stillOpen {
						// Do not flush a pre-action frame as the result of closing a window.
						e.pending = false
						e.frame = Frame{}
						seq := 1
						if prev != nil {
							seq = prev.Seq + 1
						}
						changed := true
						return StepResult{
							Seq:           seq,
							Display:       disp.Index,
							Screen:        disp,
							Window:        win,
							Background:    true,
							InputMethod:   method,
							Action:        act,
							Changed:       &changed,
							SettledReason: "window_closed",
						}, nil
					}
				}
			}
		}
		return StepResult{}, err
	}
	changed := wres.Changed
	return e.commitFrame(disp, win, bg, wres.Img, image.Rectangle{}, "", prev, act, method, &changed, wres.SettledReason, interrupted, interruptReason, wres.ElapsedMS)
}

func (e *Engine) displayForWindow(win Window) Display {
	displays, err := e.backend.Displays()
	if err == nil {
		for _, d := range displays {
			if windowOnDisplay(win, d) {
				return d
			}
		}
		if len(displays) > 0 {
			return displays[0]
		}
	}
	d, _ := e.pickDisplay(0)
	return d
}

func (e *Engine) pickDisplay(index int) (Display, error) {
	displays, err := e.backend.Displays()
	if err != nil {
		return Display{}, err
	}
	if len(displays) == 0 {
		return Display{}, fmt.Errorf("no active displays found")
	}
	if index < 0 || index >= len(displays) {
		return Display{}, fmt.Errorf("display %d out of range (0..%d)", index, len(displays)-1)
	}
	return displays[index], nil
}

func (e *Engine) commitFrame(
	disp Display,
	win *Window,
	bg bool,
	fullImg image.Image,
	cropRect image.Rectangle,
	zoomZone string,
	prev *FrameState,
	act *ActionRecord,
	method string,
	changed *bool,
	settledReason string,
	interrupted bool,
	interruptReason string,
	elapsedMS int64,
) (StepResult, error) {
	fb := fullImg.Bounds()
	var winCopy *Window
	if win != nil {
		w := refreshWindowMetrics(*win, fullImg)
		winCopy = &w
	} else if fb.Dx() > 0 && fb.Dy() > 0 {
		disp.PixelW = fb.Dx()
		disp.PixelH = fb.Dy()
		if disp.LogicalW > 0 {
			disp.Scale = math.Round(float64(disp.PixelW)/disp.LogicalW*100) / 100
		}
	}
	if cropRect.Empty() {
		cropRect = fb
	} else {
		cropRect = cropRect.Intersect(fb)
	}

	viewImg := fullImg
	if cropRect != fb {
		viewImg = CropImage(fullImg, cropRect)
	}
	render := !e.skipEncode || interrupted
	var outImg *image.RGBA
	if render {
		outImg = ResizeMaxWidth(viewImg, e.opts.MaxWidth)
	} else {
		outImg = ResizeMaxWidthFast(viewImg, e.opts.MaxWidth)
	}
	ob := outImg.Bounds()

	detStart := time.Now()
	var markedImg *image.RGBA
	var marks []Mark
	var zoneCounts map[string]int
	cropW := max(1, cropRect.Dx())
	cropH := max(1, cropRect.Dy())

	if e.opts.NoZones {
		lim := e.opts.Limit
		if lim <= 0 {
			lim = 100000
		}
		rects := uimark.Detect(outImg, lim)
		if render {
			markedImg = uimark.Overlay(outImg, rects)
		}
		marks = make([]Mark, len(rects))
		for i, r := range rects {
			c := r.Min.Add(r.Size().Div(2))
			marks[i] = Mark{
				ID:     i + 1,
				Label:  fmt.Sprintf("%d", i+1),
				Box:    rectFromImage(r),
				Center: Point{X: c.X, Y: c.Y},
				RawBox: Rect{
					X1: cropRect.Min.X + r.Min.X*cropW/max(1, ob.Dx()),
					Y1: cropRect.Min.Y + r.Min.Y*cropH/max(1, ob.Dy()),
					X2: cropRect.Min.X + r.Max.X*cropW/max(1, ob.Dx()),
					Y2: cropRect.Min.Y + r.Max.Y*cropH/max(1, ob.Dy()),
				},
			}
		}
	} else {
		zmarks := DetectZoned(outImg, e.opts.Limit, zoomZone)
		if render {
			markedImg = OverlayZoned(outImg, zmarks, zoomZone)
		}
		marks = make([]Mark, len(zmarks))
		zoneCounts = make(map[string]int, len(Zones))
		for i, zm := range zmarks {
			r := zm.Rect
			c := r.Min.Add(r.Size().Div(2))
			marks[i] = Mark{
				ID:     i + 1,
				Zone:   zm.Zone.Name,
				Label:  zm.Label,
				Box:    rectFromImage(r),
				Center: Point{X: c.X, Y: c.Y},
				RawBox: Rect{
					X1: cropRect.Min.X + r.Min.X*cropW/max(1, ob.Dx()),
					Y1: cropRect.Min.Y + r.Min.Y*cropH/max(1, ob.Dy()),
					X2: cropRect.Min.X + r.Max.X*cropW/max(1, ob.Dx()),
					Y2: cropRect.Min.Y + r.Max.Y*cropH/max(1, ob.Dy()),
				},
			}
			zoneCounts[zm.Zone.Name]++
		}
	}
	detectMS := time.Since(detStart).Milliseconds()

	seq := 1
	if prev != nil {
		seq = prev.Seq + 1
	}

	st := &FrameState{
		Seq:        seq,
		Display:    disp,
		Window:     winCopy,
		Background: bg,
		ZoomZone:   zoomZone,
		CropPx:     rectFromImage(cropRect),
		OutSize:    Size{W: ob.Dx(), H: ob.Dy()},
		Format:     e.opts.Format,
		Limit:      e.opts.Limit,
		MaxWidth:   e.opts.MaxWidth,
		LastAction: act,
	}
	if act == nil || act.Op == "wait" || act.Op == "zoom" {
		st.AllSelected = prev != nil && prev.AllSelected && prev.Window != nil && winCopy != nil && prev.Window.ID == winCopy.ID
	} else {
		st.AllSelected = act.AllSelected
	}
	if wb, ok := e.backend.(WindowBackend); ok {
		if wins, err := wb.Windows(); err == nil {
			st.WindowsSnap = wins
			if bg && winCopy != nil {
				winCopy.Covered = covered(*winCopy, wins)
			}
		}
	}

	st.CursorScr = prev.cursorFor(disp, winCopy)
	if act != nil && act.OutPt != nil && act.Op != "zoom" {
		p := act.Screen
		st.CursorScr = &p
	}
	var curOut, actOut *Point
	if pos := e.pointer(st); pos != nil {
		op, _ := screenToPoints(st, *pos)
		if image.Pt(op.X, op.Y).In(ob) {
			curOut = &op
			if act != nil && act.OutPt != nil && act.Op != "zoom" {
				act.OutPt = &op
				if act.Op != "scroll" && act.Op != "hover" {
					actOut = &op
				}
			}
		}
	}
	st.Cursor = curOut
	if render && !e.opts.NoOverlay && markedImg != nil {
		DrawMarkers(markedImg, curOut, actOut)
	}

	st.Marks = marks

	th, tw, thH := Thumbnail(fullImg)
	st.PrevThumb, st.PrevThumbW, st.PrevThumbH = th, tw, thH

	if err := e.saveFrame(st, fullImg, outImg, markedImg, cropRect == fb); err != nil {
		return StepResult{}, err
	}
	if cropRect == fb {
		e.lastFullImg = fullImg
		e.lastCaptureAt = time.Now()
	}
	e.lastState = st
	e.pending = !render
	if e.script && (act == nil || act.Op == "zoom") {
		e.shown, e.shownImg, e.touched = st, fullImg, nil
	}

	return StepResult{
		Seq:             seq,
		Display:         disp.Index,
		Screen:          disp,
		Window:          winCopy,
		Background:      bg,
		ZoomZone:        zoomZone,
		Zones:           zoneCounts,
		InputMethod:     method,
		CropPx:          st.CropPx,
		Out:             st.OutSize,
		Raw:             st.RawPath,
		Marked:          st.MarkedPath,
		MarksCount:      len(marks),
		Cursor:          curOut,
		Action:          act,
		Changed:         changed,
		SettledReason:   settledReason,
		Interrupted:     interrupted,
		InterruptReason: interruptReason,
		ElapsedMS:       elapsedMS,
		DetectMS:        detectMS,
	}, nil
}

func (e *Engine) saveFrame(st *FrameState, full image.Image, raw, marked *image.RGBA, fullView bool) error {
	if mem := e.opts.Memory; mem != nil {
		e.frame = Frame{}
		if marked != nil {
			var a, b bytes.Buffer
			if err := encodeImage(&a, marked, st.Format, e.opts.Quality); err != nil {
				return fmt.Errorf("encode marked image: %w", err)
			}
			if e.opts.KeepRaw {
				if err := encodeImage(&b, raw, st.Format, e.opts.Quality); err != nil {
					return fmt.Errorf("encode raw image: %w", err)
				}
			}
			e.frame = Frame{Marked: a.Bytes(), Raw: b.Bytes(), Size: st.OutSize, Marks: st.Marks}
		}
		// Subsequent steps use the action's location, never the typed text.
		if st.LastAction != nil {
			st.LastAction.Text = ""
		}
		mem.state, mem.full = st, full
		return nil
	}

	dir := e.opts.SessionDir
	st.FullRawPath = filepath.Join(dir, "full.jpg")
	if marked != nil {
		rawPath, markedPath, latestRaw, latestMarked := framePaths(dir, st.Seq, st.Format)
		if err := EncodeImage(marked, markedPath, st.Format, e.opts.Quality); err != nil {
			return fmt.Errorf("encode marked image: %w", err)
		}
		_ = copyFile(markedPath, latestMarked)
		st.MarkedPath = markedPath
		if e.opts.KeepRaw {
			if err := EncodeImage(raw, rawPath, st.Format, e.opts.Quality); err != nil {
				return fmt.Errorf("encode raw image: %w", err)
			}
			_ = copyFile(rawPath, latestRaw)
			st.RawPath = rawPath
		}
		if fullView {
			if err := SaveFastCache(full, st.FullRawPath); err != nil {
				return err
			}
		}
		pruneOldFrames(dir)
	}
	return SaveState(dir, st)
}

func resolveWindowQuery(wins []Window, query string) (Window, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return Window{}, fmt.Errorf("empty window query")
	}
	var num uint32
	if _, err := fmt.Sscanf(q, "%d", &num); err == nil && fmt.Sprintf("%d", num) == q {
		for _, w := range wins {
			if w.ID == num {
				return w, nil
			}
		}
		return Window{}, fmt.Errorf("window id %d not found", num)
	}
	ql := strings.ToLower(q)
	for _, w := range wins {
		if strings.ToLower(w.App) == ql {
			return w, nil
		}
	}
	for _, w := range wins {
		if strings.Contains(strings.ToLower(w.App), ql) || strings.Contains(strings.ToLower(w.Title), ql) {
			return w, nil
		}
	}
	return Window{}, fmt.Errorf("no visible window matching %q (use windows --all and select by ID)", query)
}

func refreshWindowMetrics(w Window, img image.Image) Window {
	b := img.Bounds()
	if b.Dx() > 0 && b.Dy() > 0 {
		w.PixelW = b.Dx()
		w.PixelH = b.Dy()
		if w.LogicalW > 0 {
			w.Scale = math.Round(float64(w.PixelW)/w.LogicalW*100) / 100
		}
	}
	return w
}
