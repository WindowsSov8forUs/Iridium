package icu

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestResolveTarget(t *testing.T) {
	st := &FrameState{
		Display: Display{
			Index:    0,
			OriginX:  100,
			OriginY:  50,
			LogicalW: 1280,
			LogicalH: 720,
			PixelW:   2560,
			PixelH:   1440,
			Scale:    2.0,
		},
		CropPx:  Rect{X1: 0, Y1: 0, X2: 2560, Y2: 1440},
		OutSize: Size{W: 1280, H: 720},
		Marks: []Mark{
			{ID: 1, Box: Rect{X1: 100, Y1: 100, X2: 200, Y2: 140}, Center: Point{X: 150, Y: 120}},
			{ID: 2, Box: Rect{X1: 300, Y1: 100, X2: 400, Y2: 140}, Center: Point{X: 350, Y: 120}},
		},
	}

	// Single mark center.
	r, err := ResolveTarget(st, "1", nil)
	if err != nil {
		t.Fatalf("resolve 1: %v", err)
	}
	if r.OutPt != (Point{X: 150, Y: 120}) {
		t.Fatalf("got out=%v want (150,120)", r.OutPt)
	}
	if r.Screen.X < 250 || r.Screen.X > 251 || r.Screen.Y < 170 || r.Screen.Y > 171 {
		t.Fatalf("unexpected logical screen coords: %v", r.Screen)
	}

	// Between two marks (midpoint).
	r, err = ResolveTarget(st, "1-2", nil)
	if err != nil {
		t.Fatalf("resolve 1-2: %v", err)
	}
	if r.OutPt != (Point{X: 250, Y: 120}) {
		t.Fatalf("got out=%v want (250,120)", r.OutPt)
	}

	// Between two marks with ratio.
	r, err = ResolveTarget(st, "#1-#2:0.25", nil)
	if err != nil {
		t.Fatalf("resolve 1-2:0.25: %v", err)
	}
	if r.OutPt != (Point{X: 200, Y: 120}) {
		t.Fatalf("got out=%v want (200,120)", r.OutPt)
	}

	// Anchor inside mark.
	r, err = ResolveTarget(st, "1:top-right", nil)
	if err != nil {
		t.Fatalf("resolve 1:top-right: %v", err)
	}
	if r.OutPt.X <= 150 || r.OutPt.Y >= 120 {
		t.Fatalf("expected top-right quadrant, got %v", r.OutPt)
	}

	// Offset from mark.
	r, err = ResolveTarget(st, "1+25,-10", nil)
	if err != nil {
		t.Fatalf("resolve offset: %v", err)
	}
	if r.OutPt != (Point{X: 175, Y: 110}) {
		t.Fatalf("got out=%v want (175,110)", r.OutPt)
	}

	// Normalized %500,500.
	r, err = ResolveTarget(st, "%500,500", nil)
	if err != nil {
		t.Fatalf("resolve normalized: %v", err)
	}
	if r.OutPt.X < 638 || r.OutPt.X > 641 || r.OutPt.Y < 358 || r.OutPt.Y > 361 {
		t.Fatalf("got out=%v want near (640,360)", r.OutPt)
	}

	// Direct pixel @10,20.
	r, err = ResolveTarget(st, "@10,20", nil)
	if err != nil {
		t.Fatalf("resolve @10,20: %v", err)
	}
	if r.OutPt != (Point{X: 10, Y: 20}) {
		t.Fatalf("got out=%v want (10,20)", r.OutPt)
	}

	// Zoomed crop maps back accurately to full-screen logical coordinates.
	stZoom := *st
	stZoom.CropPx = Rect{X1: 1280, Y1: 720, X2: 2560, Y2: 1440}
	stZoom.OutSize = Size{W: 640, H: 360}
	r, err = ResolveTarget(&stZoom, "@0,0", nil)
	if err != nil {
		t.Fatalf("resolve zoomed: %v", err)
	}
	if r.PixelPt.X < 1280 || r.PixelPt.X > 1282 || r.PixelPt.Y < 720 || r.PixelPt.Y > 722 {
		t.Fatalf("zoomed pixel mismatch: %v", r.PixelPt)
	}
}

func TestParseKeyCombo(t *testing.T) {
	mods, key, err := parseKeyComboForOS("mod+shift+p", "darwin")
	if err != nil || key != "p" || len(mods) != 2 || mods[0] != ModMeta || mods[1] != ModShift {
		t.Fatalf("darwin mod+shift+p -> (%v, %q, %v)", mods, key, err)
	}
	mods, key, err = parseKeyComboForOS("mod+c", "linux")
	if err != nil || key != "c" || len(mods) != 1 || mods[0] != ModCtrl {
		t.Fatalf("linux mod+c -> (%v, %q, %v)", mods, key, err)
	}
	mods, key, err = parseKeyComboForOS("cmd++", "darwin")
	if err != nil || key != "=" || len(mods) != 1 || mods[0] != ModMeta {
		t.Fatalf("darwin cmd++ -> (%v, %q, %v)", mods, key, err)
	}
	if _, _, err := parseKeyComboForOS("cmd", "darwin"); err == nil {
		t.Fatal("expected modifier-only combo to fail")
	}
}

type fakeBackend struct {
	mu      sync.Mutex
	frames  []image.Image
	idx     int
	cursor  FloatPoint
	target  Window
	events  []string
	mods    []Modifier
	pressed bool // a Presser: Press reports a control under the point
	display Display
}

func (f *fakeBackend) Permissions() Permissions {
	return Permissions{ScreenRecording: true, Accessibility: true}
}

func (f *fakeBackend) Displays() ([]Display, error) {
	return []Display{f.display}, nil
}

func (f *fakeBackend) Capture(_ context.Context, _ Display) (image.Image, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	img := f.frames[min(f.idx, len(f.frames)-1)]
	if f.idx+1 < len(f.frames) {
		f.idx++
	}
	return img, nil
}

func (f *fakeBackend) Input(w Window, _ *Cursor) (Input, error) {
	f.target = w
	if f.pressed {
		return fakePresser{f}, nil
	}
	return f, nil
}

func (f *fakeBackend) Point(FloatPoint, bool) {}

func (f *fakeBackend) Done() {}

func (f *fakeBackend) Hold(mods []Modifier) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(mods) > 0 {
		f.mods = mods
	}
}

type fakePresser struct{ *fakeBackend }

func (f fakePresser) Press(pt FloatPoint) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cursor = pt
	f.events = append(f.events, "ax_press")
	return true, nil
}

func (f *fakeBackend) Move(pt FloatPoint) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cursor = pt
	f.events = append(f.events, "move")
	return nil
}

func (f *fakeBackend) DragMove(pt FloatPoint, _ Button) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cursor = pt
	f.events = append(f.events, "drag")
	return nil
}

func (f *fakeBackend) MouseButton(pt FloatPoint, btn Button, down bool, clickState int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cursor = pt
	f.events = append(f.events, string(btn))
	return nil
}

func (f *fakeBackend) Scroll(_ FloatPoint, _, _ int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, "scroll")
	return nil
}

func (f *fakeBackend) TypeText(_ string, _ bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, "type")
	return nil
}

func (f *fakeBackend) PressKey(_ []Modifier, _ KeyCode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, "key")
	return nil
}

func (f *fakeBackend) PinchZoom(_ FloatPoint, _ int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, "pinch")
	return nil
}

type fakeWindowBackend struct {
	fakeBackend
	wins []Window
}

func (f *fakeWindowBackend) Windows() ([]Window, error) {
	return append([]Window(nil), f.wins...), nil
}

func (f *fakeWindowBackend) CaptureWindow(ctx context.Context, _ Window) (image.Image, error) {
	return f.Capture(ctx, f.display)
}

func makeUIImage(w, h int, bg color.RGBA, boxes []image.Rectangle) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	for _, r := range boxes {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if x == r.Min.X || x == r.Max.X-1 || y == r.Min.Y || y == r.Max.Y-1 {
					img.SetRGBA(x, y, color.RGBA{20, 20, 20, 255})
				} else {
					img.SetRGBA(x, y, color.RGBA{70, 140, 255, 255})
				}
			}
		}
	}
	return img
}

func TestEngineShotClickZoomWait(t *testing.T) {
	dir := t.TempDir()
	frame1 := makeUIImage(800, 500, color.RGBA{245, 245, 245, 255}, []image.Rectangle{
		image.Rect(60, 60, 180, 100),
		image.Rect(240, 60, 360, 100),
	})
	frame2 := makeUIImage(800, 500, color.RGBA{30, 35, 45, 255}, []image.Rectangle{
		image.Rect(100, 140, 300, 200),
	})

	fb := &fakeBackend{
		// frame1 for shot, frame1 for pre-action guard check, then frame2 after click settles.
		frames: []image.Image{frame1, frame1, frame2, frame2, frame2, frame2},
		display: Display{
			Index:    0,
			Main:     true,
			LogicalW: 400,
			LogicalH: 250,
			PixelW:   800,
			PixelH:   500,
			Scale:    2.0,
		},
	}

	eng, err := NewEngine(fb, Options{
		SessionDir: dir,
		Format:     "jpg",
		MaxWidth:   800,
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	shot, err := eng.Shot(ctx, 0)
	if err != nil {
		t.Fatalf("Shot: %v", err)
	}
	if shot.MarksCount < 2 {
		t.Fatalf("expected at least 2 marks, got %d", shot.MarksCount)
	}
	if shot.Raw != "" {
		t.Fatalf("expected Raw to be omitted by default, got %q", shot.Raw)
	}
	if _, err := os.Stat(shot.Marked); err != nil {
		t.Fatalf("marked image missing: %v", err)
	}

	// Click midpoint between marks 1 and 2; screen changes from light to dark and settles quickly.
	clickRes, err := eng.Click(ctx, "1-2", Press{})
	if err != nil {
		t.Fatalf("Click 1-2: %v", err)
	}
	if clickRes.Interrupted {
		t.Fatalf("unexpected intercept: %+v", clickRes)
	}
	if clickRes.Changed == nil || !*clickRes.Changed {
		t.Fatalf("expected changed=true, got %+v", clickRes)
	}
	if clickRes.SettledReason != "settled" {
		t.Fatalf("expected settled, got %q", clickRes.SettledReason)
	}

	// Zoom around mark 1 from cached full-res raw.
	zoomRes, err := eng.Zoom("1", 320)
	if err != nil {
		t.Fatalf("Zoom: %v", err)
	}
	if zoomRes.CropPx.width() > 320 {
		t.Fatalf("expected cropped width <= 320, got %+v", zoomRes.CropPx)
	}
	if _, err := os.Stat(filepath.Join(dir, "state.json")); err != nil {
		t.Fatalf("state.json missing: %v", err)
	}
}

func TestScreenTargetChangeAndSessionPointer(t *testing.T) {
	dir := t.TempDir()
	frame1 := makeUIImage(800, 500, color.RGBA{245, 245, 245, 255}, []image.Rectangle{
		image.Rect(60, 60, 180, 100),
	})
	frameChanged := makeUIImage(800, 500, color.RGBA{20, 20, 30, 255}, []image.Rectangle{
		image.Rect(200, 200, 340, 260),
	})

	// 1. Coarse whole-screen switch on backend without window list -> must intercept with screen_changed_before_action.
	fb := &fakeBackend{
		frames:  []image.Image{frame1, frameChanged},
		display: Display{Index: 0, Main: true, LogicalW: 400, LogicalH: 250, PixelW: 800, PixelH: 500, Scale: 2},
	}
	eng, err := NewEngine(fb, Options{SessionDir: dir, Format: "jpg", MaxWidth: 800})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	ctx := context.Background()
	if _, err := eng.Shot(ctx, 0); err != nil {
		t.Fatalf("Shot: %v", err)
	}
	res, err := eng.Click(ctx, "1", Press{})
	if err != nil {
		t.Fatalf("Click: %v", err)
	}
	if !res.Interrupted || res.InterruptReason != "screen_changed_before_action" {
		t.Fatalf("expected screen_changed_before_action intercept, got %+v", res)
	}
	if len(fb.events) != 0 {
		t.Fatalf("expected 0 injected events when intercepted, got %v", fb.events)
	}

	// The app's own page goes on changing around the target.
	frameLive := makeUIImage(800, 500, color.RGBA{245, 245, 245, 255}, nil)
	draw.Draw(frameLive, frameLive.Rect, frame1, image.Point{}, draw.Src)
	draw.Draw(frameLive, image.Rect(0, 300, 800, 500), image.NewUniform(color.RGBA{20, 20, 30, 255}), image.Point{}, draw.Src)

	// 1b. Cross-app guard via WindowBackend: same-app live updates pass; another app covering target intercepts.
	fbWin := &fakeWindowBackend{
		fakeBackend: fakeBackend{
			frames:  []image.Image{frame1, frameLive, frameLive, frameLive, frameLive},
			display: Display{Index: 0, Main: true, LogicalW: 400, LogicalH: 250, PixelW: 800, PixelH: 500, Scale: 2},
		},
		wins: []Window{{ID: 10, PID: 100, App: "Iridium", OriginX: 0, OriginY: 0, LogicalW: 400, LogicalH: 250}},
	}
	engWin, err := NewEngine(fbWin, Options{SessionDir: t.TempDir(), Format: "jpg", MaxWidth: 800})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	if _, err := engWin.Shot(ctx, 0); err != nil {
		t.Fatalf("Shot: %v", err)
	}
	// Same app still on top even though pixels changed wildly -> MUST allow in-app click.
	engWin.now = true
	resSame, err := engWin.Click(ctx, "1", Press{})
	if err != nil {
		t.Fatalf("in-app click: %v", err)
	}
	if resSame.Interrupted {
		t.Fatalf("in-app live update should NOT intercept click, got %+v", resSame)
	}
	// Another app pops up over the target -> MUST intercept without clicking.
	fbWin.wins = []Window{
		{ID: 20, PID: 200, App: "OtherApp", OriginX: 0, OriginY: 0, LogicalW: 400, LogicalH: 250},
		{ID: 10, PID: 100, App: "Iridium", OriginX: 0, OriginY: 0, LogicalW: 400, LogicalH: 250},
	}
	evBefore := len(fbWin.events)
	resCross, err := engWin.Click(ctx, "1", Press{})
	if err != nil {
		t.Fatalf("cross-app click: %v", err)
	}
	if !resCross.Interrupted || resCross.InterruptReason != "app_changed_before_action:Iridium->OtherApp" {
		t.Fatalf("expected cross-app intercept, got %+v", resCross)
	}
	if len(fbWin.events) != evBefore {
		t.Fatalf("expected 0 injected events on cross-app intercept, got %v", fbWin.events[evBefore:])
	}

	// A separate invocation must resolve "here" from the session even after
	// another controller moves to a different point.
	pointer := fbWin.cursor
	fbWin.cursor = FloatPoint{X: 2, Y: 3}
	resumed, err := NewEngine(fbWin, engWin.opts)
	if err != nil {
		t.Fatal(err)
	}
	here, err := resumed.Resolve("here")
	if err != nil || here.Screen != pointer {
		t.Fatalf("here=%+v want %+v err=%v", here.Screen, pointer, err)
	}

}

func drawPatternButton(img *image.RGBA, x, y int) {
	// Distinct 60x26 widget with border, left icon circle, and right bar so NCC locks uniquely.
	for dy := -13; dy <= 13; dy++ {
		for dx := -30; dx <= 30; dx++ {
			c := color.RGBA{235, 240, 250, 255}
			if dx == -30 || dx == 30 || dy == -13 || dy == 13 {
				c = color.RGBA{40, 60, 120, 255}
			} else if (dx+16)*(dx+16)+dy*dy <= 36 {
				c = color.RGBA{20, 150, 110, 255}
			} else if dx >= -2 && dx <= 22 && dy >= -3 && dy <= 3 {
				c = color.RGBA{220, 70, 50, 255}
			}
			img.SetRGBA(x+dx, y+dy, c)
		}
	}
}

func TestVisualRetargetOnScrollDrift(t *testing.T) {
	// Frame 1: button at (240, 320). Frame 2: scrolled up by 140px to (240, 180).
	f1 := makeUIImage(800, 500, color.RGBA{248, 248, 248, 255}, nil)
	drawPatternButton(f1, 240, 320)

	f2 := makeUIImage(800, 500, color.RGBA{248, 248, 248, 255}, nil)
	drawPatternButton(f2, 240, 180)

	tr := TrackTarget(f1, f2, Point{X: 240, Y: 320})
	if !tr.Found || !tr.Shifted {
		t.Fatalf("expected shifted match, got %+v", tr)
	}
	if absInt(tr.NewPx.X-240) > 2 || absInt(tr.NewPx.Y-180) > 2 {
		t.Fatalf("retarget missed: got %v want (240,180) (delta=%v score=%.2f)", tr.NewPx, tr.DeltaPx, tr.Score)
	}

	// End-to-end Engine.Click follows the scrolled button automatically.
	fb := &fakeWindowBackend{
		fakeBackend: fakeBackend{
			frames:  []image.Image{f1, f2, f2, f2, f2},
			display: Display{Index: 0, Main: true, LogicalW: 400, LogicalH: 250, PixelW: 800, PixelH: 500, Scale: 2},
		},
		wins: []Window{{ID: 1, PID: 100, App: "Iridium", OriginX: 0, OriginY: 0, LogicalW: 400, LogicalH: 250}},
	}
	eng, err := NewEngine(fb, Options{SessionDir: t.TempDir(), Format: "jpg", MaxWidth: 800})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	ctx := context.Background()
	shot, err := eng.Shot(ctx, 0)
	if err != nil || shot.MarksCount == 0 {
		t.Fatalf("Shot failed: count=%d err=%v", shot.MarksCount, err)
	}
	eng.now = true
	res, err := eng.Click(ctx, "1", Press{})
	if err != nil {
		t.Fatalf("Click: %v", err)
	}
	if res.Interrupted {
		t.Fatalf("expected retargeted click, not intercept: %+v", res)
	}
	if res.Action == nil || !res.Action.Retargeted || res.Action.RetargetDelta == nil || absInt(res.Action.RetargetDelta.Y+140) > 4 {
		t.Fatalf("expected Retargeted dy~-140, got %+v", res.Action)
	}
	// Logical screen Y should be ~90 (180px / 2x scale), not 160 (320px / 2x).
	if res.Action.Screen.Y < 86 || res.Action.Screen.Y > 94 {
		t.Fatalf("expected retargeted logical Y ~90, got %.1f", res.Action.Screen.Y)
	}

	// Button scrolled completely off-screen -> must intercept cleanly with target_scrolled_away.
	fGone := makeUIImage(800, 500, color.RGBA{248, 248, 248, 255}, nil)
	fbGone := &fakeWindowBackend{
		fakeBackend: fakeBackend{
			frames:  []image.Image{f1, fGone},
			display: Display{Index: 0, Main: true, LogicalW: 400, LogicalH: 250, PixelW: 800, PixelH: 500, Scale: 2},
		},
		wins: []Window{{ID: 1, PID: 100, App: "Iridium", OriginX: 0, OriginY: 0, LogicalW: 400, LogicalH: 250}},
	}
	engGone, err := NewEngine(fbGone, Options{SessionDir: t.TempDir(), Format: "jpg", MaxWidth: 800})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	if _, err := engGone.Shot(ctx, 0); err != nil {
		t.Fatalf("Shot: %v", err)
	}
	resGone, err := engGone.Click(ctx, "1", Press{})
	if err != nil {
		t.Fatalf("Click gone: %v", err)
	}
	if !resGone.Interrupted || resGone.InterruptReason != "target_scrolled_away" {
		t.Fatalf("expected target_scrolled_away intercept, got %+v", resGone)
	}
	if len(fbGone.events) != 0 {
		t.Fatalf("expected 0 mouse events when target scrolled away, got %v", fbGone.events)
	}
}

func TestZonedMarkingZoomAndDirectWindowClick(t *testing.T) {
	// Place one clear button inside each of the 6 zones (3x2 on 900x600).
	frame := makeUIImage(900, 600, color.RGBA{245, 245, 245, 255}, []image.Rectangle{
		image.Rect(80, 100, 180, 140),  // A (col 0, row 0)
		image.Rect(400, 100, 500, 140), // B (col 1, row 0)
		image.Rect(700, 100, 800, 140), // C (col 2, row 0)
		image.Rect(80, 400, 180, 440),  // D (col 0, row 1)
		image.Rect(400, 400, 500, 440), // E (col 1, row 1)
		image.Rect(700, 400, 800, 440), // F (col 2, row 1)
	})

	fb := &fakeWindowBackend{
		fakeBackend: fakeBackend{
			frames:  []image.Image{frame, frame, frame, frame, frame},
			display: Display{Index: 0, Main: true, LogicalW: 900, LogicalH: 600, PixelW: 900, PixelH: 600, Scale: 1},
		},
		wins: []Window{{ID: 42, PID: 100, App: "Iridium", OriginX: 0, OriginY: 0, LogicalW: 900, LogicalH: 600}},
	}
	dir := t.TempDir()
	eng, err := NewEngine(fb, Options{SessionDir: dir, Format: "jpg", MaxWidth: 900})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	ctx := context.Background()
	shot, err := eng.ShotWindow(ctx, "Iridium")
	if err != nil {
		t.Fatalf("ShotWindow: %v", err)
	}
	for _, z := range []string{"A", "B", "C", "D", "E", "F"} {
		if shot.Zones[z] < 1 {
			t.Fatalf("expected >=1 mark in zone %s, got zones=%v", z, shot.Zones)
		}
	}

	// Zone label resolution and bare zone center resolution.
	resE1, err := eng.Resolve("e1")
	if err != nil {
		t.Fatalf("Resolve e1: %v", err)
	}
	if resE1.PixelPt.X < 395 || resE1.PixelPt.X > 505 || resE1.PixelPt.Y < 395 || resE1.PixelPt.Y > 445 {
		t.Fatalf("unexpected E1 coords: %+v", resE1)
	}
	resZoneE, err := eng.Resolve("E")
	if err != nil {
		t.Fatalf("Resolve E: %v", err)
	}
	if resZoneE.PixelPt.X < 440 || resZoneE.PixelPt.X > 460 || resZoneE.PixelPt.Y < 440 || resZoneE.PixelPt.Y > 460 {
		t.Fatalf("unexpected zone E center: %+v", resZoneE)
	}

	// Zooming zone E crops with 8% overlap and maps zoomed E1 back to original screen coords.
	zres, err := eng.Zoom("E", 0)
	if err != nil {
		t.Fatalf("Zoom E: %v", err)
	}
	if zres.ZoomZone != "E" {
		t.Fatalf("expected ZoomZone=E, got %q", zres.ZoomZone)
	}
	if zres.CropPx.X1 >= 300 || zres.CropPx.X2 <= 600 || zres.CropPx.Y1 >= 300 {
		t.Fatalf("expected 8%% overlap beyond [300..600, 300..600], got %+v", zres.CropPx)
	}
	zE1, err := eng.Resolve("E1")
	if err != nil {
		t.Fatalf("Resolve zoomed E1: %v", err)
	}
	if zE1.Screen.X < 395 || zE1.Screen.X > 505 || zE1.Screen.Y < 395 || zE1.Screen.Y > 445 {
		t.Fatalf("zoomed E1 screen mapping drifted: %+v", zE1)
	}

	// Direct main-display click after ShotWindow must succeed without forcing a virtual display.
	eng.now = true
	cres, err := eng.Click(ctx, "E1", Press{})
	if err != nil {
		t.Fatalf("direct main-display window click should succeed: %v", err)
	}
	if cres.Interrupted {
		t.Fatalf("unexpected intercept on direct window click: %+v", cres)
	}

	// NoZones mode returns flat numeric labels with no zone breakdown.
	engFlat, err := NewEngine(fb, Options{SessionDir: t.TempDir(), Format: "jpg", MaxWidth: 900, NoZones: true})
	if err != nil {
		t.Fatalf("NewEngine flat: %v", err)
	}
	flatShot, err := engFlat.Shot(ctx, 0)
	if err != nil {
		t.Fatalf("flat Shot: %v", err)
	}
	if len(flatShot.Zones) != 0 || flatShot.MarksCount < 6 {
		t.Fatalf("expected flat marks without zones, got count=%d zones=%v", flatShot.MarksCount, flatShot.Zones)
	}
}

func TestFovealROIDetectsSmallLocalChange(t *testing.T) {
	// A tiny 24x16 counter/checkbox flip on a 1200x800 canvas is only 0.04% of total pixels
	// (below global 0.20% threshold), yet must be caught immediately via foveal ROI diff.
	f1 := makeUIImage(1200, 800, color.RGBA{245, 245, 245, 255}, nil)
	f2 := makeUIImage(1200, 800, color.RGBA{245, 245, 245, 255}, []image.Rectangle{
		image.Rect(588, 392, 612, 408),
	})
	baseThumb, _, _ := Thumbnail(f1)
	roiPt := Point{X: 600, Y: 400}
	baseROI := ROIThumbnail(f1, &roiPt)

	res, err := watch(context.Background(), func(context.Context) (image.Image, error) { return f2, nil },
		before{thumb: baseThumb, roi: baseROI, at: &roiPt}, actPace)
	if err != nil {
		t.Fatalf("watch: %v", err)
	}
	if !res.changed || res.reason != "settled" {
		t.Fatalf("expected foveal ROI to catch small change and settle, got %+v", res)
	}
}

// Two typed letters are a change, a caret's blink is not.
func TestTypedLettersAreAChange(t *testing.T) {
	bg := color.RGBA{245, 245, 245, 255}
	blank := makeUIImage(1200, 800, bg, nil)
	if !typedChange(blank, makeUIImage(1200, 800, bg, []image.Rectangle{image.Rect(100, 100, 106, 110), image.Rect(108, 100, 114, 110)})) {
		t.Fatal("two letters not seen")
	}
	if typedChange(blank, makeUIImage(1200, 800, bg, []image.Rectangle{image.Rect(100, 100, 102, 116)})) {
		t.Fatal("a caret taken for typing")
	}
}

func TestActiveSpaceOverflowMenuScale(t *testing.T) {
	// Simulates a 1710x1022 2x Retina window whose screencapture expanded vertically to 2284px
	// because a context menu overflowed below the bottom edge.
	st := &FrameState{
		Window: &Window{
			OriginX: 0, OriginY: 90,
			LogicalW: 1710, LogicalH: 1022,
			PixelW: 3420, PixelH: 2284,
		},
		CropPx:  Rect{X1: 0, Y1: 0, X2: 3420, Y2: 2284},
		OutSize: Size{W: 1600, H: 1069},
	}
	sx, sy, _, _ := activeSpace(st)
	if sx < 1.99 || sx > 2.01 || sy < 1.99 || sy > 2.01 {
		t.Fatalf("expected uniform 2.0 scale on overflow capture, got sx=%.3f sy=%.3f", sx, sy)
	}
}

func TestDragPreservesWindowBinding(t *testing.T) {
	frame := makeUIImage(800, 500, color.RGBA{245, 245, 245, 255}, []image.Rectangle{
		image.Rect(80, 100, 180, 140),
		image.Rect(400, 100, 500, 140),
	})
	fb := &fakeWindowBackend{
		fakeBackend: fakeBackend{
			frames:  []image.Image{frame, frame, frame, frame},
			display: Display{Index: 0, Main: true, LogicalW: 800, LogicalH: 500, PixelW: 800, PixelH: 500, Scale: 1},
		},
		wins: []Window{{ID: 77, PID: 200, App: "Safari", OriginX: 50, OriginY: 40, LogicalW: 800, LogicalH: 500}},
	}
	eng, err := NewEngine(fb, Options{SessionDir: t.TempDir(), Format: "jpg", MaxWidth: 800})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	ctx := context.Background()
	if _, err := eng.ShotWindow(ctx, "Safari"); err != nil {
		t.Fatalf("ShotWindow: %v", err)
	}
	eng.now = true
	res, err := eng.Drag(ctx, []string{"%150,240", "%550,240"}, Press{})
	if err != nil {
		t.Fatalf("Drag: %v", err)
	}
	if !res.Background || res.Window == nil || res.Window.ID != 77 {
		t.Fatalf("Drag dropped --window binding: bg=%v win=%+v", res.Background, res.Window)
	}
}

func TestCoveredWindowReceivesOnlyItsOwnInput(t *testing.T) {
	frame := makeUIImage(800, 500, color.RGBA{245, 245, 245, 255}, []image.Rectangle{
		image.Rect(80, 100, 180, 140),
	})
	fb := &fakeWindowBackend{
		fakeBackend: fakeBackend{
			frames:  []image.Image{frame, frame, frame, frame},
			display: Display{Index: 0, Main: true, LogicalW: 1200, LogicalH: 800, PixelW: 1200, PixelH: 800, Scale: 1},
		},
		// Frontmost window (index 0) is Iridium covering Zen (index 1) at the scroll target.
		wins: []Window{
			{ID: 100, PID: 10, App: "Iridium", OriginX: 0, OriginY: 0, LogicalW: 1000, LogicalH: 700},
			{ID: 200, PID: 20, App: "Zen", OriginX: 100, OriginY: 50, LogicalW: 800, LogicalH: 500},
		},
	}
	eng, err := NewEngine(fb, Options{SessionDir: t.TempDir(), Format: "jpg", MaxWidth: 800})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	ctx := context.Background()
	if _, err := eng.ShotWindow(ctx, "Zen"); err != nil {
		t.Fatalf("ShotWindow: %v", err)
	}
	eng.now = true
	res, err := eng.Scroll(ctx, "E", 0, -10)
	if err != nil || res.Interrupted || fb.target.ID != 200 || fb.target.PID != 20 || !slices.Contains(fb.events, "scroll") {
		t.Fatalf("scroll to covered window: target=%+v events=%v err=%v", fb.target, fb.events, err)
	}
	// A new window from the same app must not inherit a bound gesture.
	fb.wins[1].ID = 201
	fb.events = nil
	eng.now = true
	if _, err = eng.Click(ctx, "here", Press{}); err == nil || len(fb.events) != 0 {
		t.Fatalf("input went to replacement window: events=%v err=%v", fb.events, err)
	}
}

func TestFullscreenUnifiedToolbarOriginOffset(t *testing.T) {
	// Reproduces djay Pro on macOS Retina (1710x1112 display, 38pt notch menu bar, 52pt fullscreen toolbar):
	// kCGWindowBounds reports OriginY=90, LogicalH=1022 (90+1022=1112), while CaptureWindow includes
	// the 52pt toolbar starting at Y=38 (3420x2148 = 1710x1074 logical).
	disp := Display{Index: 0, Main: true, OriginX: 0, OriginY: 0, LogicalW: 1710, LogicalH: 1112, PixelW: 3420, PixelH: 2224, Scale: 2}
	st := &FrameState{
		Display: disp,
		Window: &Window{
			ID: 168988, PID: 61542, App: "djay Pro",
			OriginX: 0, OriginY: 90, LogicalW: 1710, LogicalH: 1022,
			PixelW: 3420, PixelH: 2148, Scale: 2,
		},
		CropPx:  Rect{X1: 0, Y1: 0, X2: 3420, Y2: 2148},
		OutSize: Size{W: 1600, H: 1005},
	}
	// A22 (+ button at pixel=(422, 606)) must resolve to screen Y ~341 (38 + 303), not 393 (90 + 303).
	got := fromPixelPoint(st, Point{X: 422, Y: 606})
	if math.Abs(got.Screen.Y-341.0) > 1.0 || math.Abs(got.Screen.X-211.0) > 1.0 {
		t.Fatalf("fullscreen toolbar target drifted: got screen=%v, want ~(211, 341)", got.Screen)
	}

	// Normal non-fullscreen window with downward-overflowing context menu keeps its original OriginY.
	normal := &FrameState{
		Display: disp,
		Window: &Window{
			ID: 42, PID: 100, App: "Finder",
			OriginX: 200, OriginY: 160, LogicalW: 800, LogicalH: 500,
			PixelW: 1600, PixelH: 1240, Scale: 2,
		},
		CropPx:  Rect{X1: 0, Y1: 0, X2: 1600, Y2: 1240},
		OutSize: Size{W: 800, H: 620},
	}
	gotNormal := fromPixelPoint(normal, Point{X: 100, Y: 200})
	if math.Abs(gotNormal.Screen.Y-260.0) > 0.5 {
		t.Fatalf("normal window downward overflow altered OriginY: got %v, want Y=260", gotNormal.Screen)
	}
}

// scriptFrame is a page with a box ticked or not and two buttons, the second
// pushed down with what appears above it. gone leaves the second out.
func scriptFrame(extra, gone bool) *image.RGBA {
	img := makeUIImage(800, 500, color.RGBA{248, 248, 248, 255}, []image.Rectangle{image.Rect(60, 60, 180, 90)})
	drawPatternButton(img, 240, 200)
	y := 300
	if extra {
		y = 360
		// New, and before the second button in the numbering.
		for dy := range 24 {
			for dx := range 90 {
				img.SetRGBA(60+dx, 270+dy, color.RGBA{30, 60, 60, 255})
			}
		}
	}
	if !gone {
		// Unlike the first: a bar on the left.
		drawPatternButton(img, 240, y)
		for dy := -8; dy <= 8; dy++ {
			for dx := -26; dx <= -4; dx++ {
				img.SetRGBA(240+dx, y+dy, color.RGBA{90, 20, 160, 255})
			}
		}
	}
	return img
}

// A mark in a script is the one in the picture its author saw, though a step
// before it numbered the marks anew.
func TestScriptMarksKeepTheirMeaning(t *testing.T) {
	ctx := context.Background()
	before, after, gone := scriptFrame(false, false), scriptFrame(true, false), scriptFrame(true, true)
	start := func(then image.Image) (*Engine, *fakeBackend, map[string]string) {
		fb := &fakeBackend{
			frames:  []image.Image{before, before, then},
			display: Display{Main: true, LogicalW: 400, LogicalH: 250, PixelW: 800, PixelH: 500, Scale: 2},
		}
		eng, err := NewEngine(fb, Options{Memory: &MemorySession{}, Format: "jpg", MaxWidth: 800})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := eng.Shot(ctx, 0); err != nil {
			t.Fatal(err)
		}
		at := map[string]string{}
		for _, m := range eng.lastState.Marks {
			for name, y := range map[string]int{"box": 75, "first": 200, "second": 300} {
				if at[name] == "" && absInt(m.Center.Y-y) <= 6 && m.Center.X < 300 { // the button's, not its bar's
					at[name] = m.Label
				}
			}
		}
		if len(at) != 3 {
			t.Fatalf("marks %v", at)
		}
		eng.now = true
		eng.BeginScript()
		if _, err := eng.Click(ctx, at["box"], Press{}); err != nil {
			t.Fatal(err)
		}
		return eng, fb, at
	}

	eng, fb, at := start(after)
	if m, err := findMarkRef(eng.lastState, at["second"]); err == nil && absInt(m.Center.Y-360) <= 6 {
		t.Fatal("the marks were not numbered anew: nothing is tested")
	}
	if res, err := eng.Click(ctx, at["second"], Press{}); err != nil || res.Interrupted {
		t.Fatalf("%+v, %v", res, err)
	}
	if fb.cursor.X < 105 || fb.cursor.X > 135 || absInt(int(fb.cursor.Y)-180) > 7 {
		t.Fatalf("clicked %v, want the second button at (120, 180)", fb.cursor)
	}
	// What the script clicked before is still there, and a pixel stays a pixel.
	if res, err := eng.Click(ctx, at["box"], Press{}); err != nil || res.Interrupted {
		t.Fatalf("%+v, %v", res, err)
	}
	if _, err := eng.Click(ctx, "640,480", Press{}); err != nil || absInt(int(fb.cursor.X)-320) > 1 || absInt(int(fb.cursor.Y)-240) > 1 {
		t.Fatalf("640,480 clicked %v, %v", fb.cursor, err)
	}

	eng, fb, at = start(gone)
	n := len(fb.events)
	res, err := eng.Click(ctx, at["second"], Press{})
	if err != nil || !res.Interrupted || res.InterruptReason != "target_scrolled_away" || len(fb.events) != n {
		t.Fatalf("a button that is gone: %+v, %v, events %v", res, err, fb.events[n:])
	}
	// The next script is about the picture that one returned.
	eng.EndScript()
	eng.BeginScript()
	if eng.shown != eng.lastState {
		t.Fatal("the next script is not bound to the last picture")
	}
}

func TestSiblingWindowOpenedNoteAndToastFilter(t *testing.T) {
	mainWin := Window{ID: 100, PID: 42, App: "DingTalk", Title: "钉钉", LogicalW: 1200, LogicalH: 800}
	frame := makeUIImage(1200, 800, color.RGBA{245, 245, 248, 255}, []image.Rectangle{
		image.Rect(100, 100, 220, 140),
	})
	fb := &fakeWindowBackend{
		fakeBackend: fakeBackend{
			frames:  []image.Image{frame},
			display: Display{Main: true, LogicalW: 1440, LogicalH: 900, PixelW: 1440, PixelH: 900, Scale: 1},
		},
		wins: []Window{mainWin},
	}
	eng, err := NewEngine(fb, Options{Memory: &MemorySession{}, Format: "jpg", MaxWidth: 1600})
	if err != nil {
		t.Fatal(err)
	}
	eng.now = true
	ctx := context.Background()
	if _, err := eng.ShotWindow(ctx, "100"); err != nil {
		t.Fatal(err)
	}

	// Simulate clicking a contact that spawns both an interactive profile popup (776x642)
	// and a small untitled toast banner (380x70). Only the interactive popup should be reported.
	fb.wins = []Window{
		{ID: 102, PID: 42, App: "DingTalk", Title: "", LogicalW: 380, LogicalH: 70},
		{ID: 101, PID: 42, App: "DingTalk", Title: "Form", LogicalW: 776, LogicalH: 642},
		mainWin,
	}
	res, err := eng.Click(ctx, "%150,150", Press{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Note != "note: opened window 101 (Form, 776x642); shot --window 101 shows it" {
		t.Fatalf("unexpected note: %q", res.Note)
	}
}

type reachingBackend struct {
	fakeWindowBackend
	past Size
}

func (f *reachingBackend) Reach(Window) Size { return f.past }

func (f *reachingBackend) CaptureWindow(_ context.Context, w Window) (image.Image, error) {
	return makeUIImage(200+w.Beyond.W, 100+w.Beyond.H, color.RGBA{245, 245, 245, 255}, []image.Rectangle{image.Rect(20, 20, 90, 50)}), nil
}

// A picture that reaches past its window keeps its pixels where the screen has them.
func TestPictureBeyondWindow(t *testing.T) {
	fb := &reachingBackend{past: Size{W: 100, H: 60}}
	fb.display = Display{Main: true, LogicalW: 900, LogicalH: 600, PixelW: 900, PixelH: 600, Scale: 1}
	fb.wins = []Window{{ID: 7, PID: 1, App: "Menu", OriginX: 300, OriginY: 200, LogicalW: 200, LogicalH: 100}}
	eng, err := NewEngine(fb, Options{Memory: &MemorySession{}, Format: "png", MaxWidth: 900})
	if err != nil {
		t.Fatal(err)
	}
	shot, err := eng.ShotWindow(context.Background(), "Menu")
	if err != nil {
		t.Fatal(err)
	}
	if shot.Out != (Size{W: 300, H: 160}) {
		t.Fatalf("picture is %+v, want 300x160", shot.Out)
	}
	for range 2 { // again from the picture stored
		at, err := eng.Resolve("@250,130")
		if err != nil {
			t.Fatal(err)
		}
		if at.Screen != (FloatPoint{X: 550.5, Y: 330.5}) {
			t.Fatalf("screen point = %+v, want the middle of pixel 550,330", at.Screen)
		}
	}
}
