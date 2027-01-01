package icu

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
)

// ResolvedTarget holds a resolved click target in output, raw pixel, and logical screen spaces.
type ResolvedTarget struct {
	OutPt   Point
	PixelPt Point
	Screen  FloatPoint
}

// ResolveTarget parses target syntax against the current FrameState:
//   - "E12", "#E12", "12"              -> center of mark E12 (or numeric mark #12)
//   - "E12:top-right" (etc.)           -> anchor inside mark E12
//   - "E12-E13" or "E12-E13:0.3"       -> point between two marks (default ratio 0.5)
//   - "E12+20,-5"                      -> offset (dx, dy) in output pixels from mark center
//   - "A".."F"                         -> center of zone A..F (ideal for `scroll E -5`)
//   - "@x,y" or "x,y"                  -> raw output-image pixel coordinate
//   - "%x,y"                           -> normalized 0..1000 coordinate on current output image
//   - "here"                           -> session pointer position
func ResolveTarget(st *FrameState, raw string, cursor *FloatPoint) (ResolvedTarget, error) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ResolvedTarget{}, fmt.Errorf("empty target")
	}
	if strings.EqualFold(t, "here") {
		if cursor == nil {
			return ResolvedTarget{}, fmt.Errorf("no virtual pointer yet; specify a target such as %%500,500")
		}
		outPt, pxPt := screenToPoints(st, *cursor)
		return ResolvedTarget{OutPt: outPt, PixelPt: pxPt, Screen: *cursor}, nil
	}
	if st == nil || st.OutSize.W <= 0 || st.OutSize.H <= 0 {
		return ResolvedTarget{}, fmt.Errorf("no screenshot state yet; run `ir cu shot` first")
	}

	// Single zone letter A..F -> center of that zone on the current output image.
	if z, ok := ParseZoneName(t); ok {
		zr := ZoneRect(image.Rect(0, 0, st.OutSize.W, st.OutSize.H), z, 0)
		c := zr.Min.Add(zr.Size().Div(2))
		return fromOutPoint(st, clampOut(st, Point{X: c.X, Y: c.Y})), nil
	}

	// Normalized 0..1000 coordinate: %x,y
	if strings.HasPrefix(t, "%") {
		x, y, err := parsePairFloat(t[1:])
		if err != nil {
			return ResolvedTarget{}, fmt.Errorf("invalid normalized target %q: %w", raw, err)
		}
		if x < 0 || x > 1000 || y < 0 || y > 1000 {
			return ResolvedTarget{}, fmt.Errorf("normalized target %q out of 0..1000 range", raw)
		}
		ox := int(math.Round(x / 1000.0 * float64(st.OutSize.W-1)))
		oy := int(math.Round(y / 1000.0 * float64(st.OutSize.H-1)))
		return fromOutPoint(st, Point{X: ox, Y: oy}), nil
	}

	// Direct output-image pixel coordinate: @x,y, or x,y
	x, y, err := parsePairInt(strings.TrimPrefix(t, "@"))
	if err == nil || strings.HasPrefix(t, "@") {
		if err != nil {
			return ResolvedTarget{}, fmt.Errorf("invalid pixel target %q: %w", raw, err)
		}
		return fromOutPoint(st, clampOut(st, Point{X: x, Y: y})), nil
	}

	// Offset from a mark: e.g. E12+20,-5 or 12-10,15 (contains comma)
	if strings.Contains(t, ",") {
		return resolveMarkOffset(st, t, raw)
	}

	// Strip optional leading '#'.
	s := strings.TrimPrefix(t, "#")

	// Between two marks: E12-E13, 12-15, or E12-E13:0.3
	if dash := strings.IndexByte(s, '-'); dash > 0 {
		leftRef := s[:dash]
		rightPart := strings.TrimPrefix(s[dash+1:], "#")
		ratio := 0.5
		if colon := strings.IndexByte(rightPart, ':'); colon >= 0 {
			r, err := strconv.ParseFloat(rightPart[colon+1:], 64)
			if err != nil || r < 0 || r > 1 {
				return ResolvedTarget{}, fmt.Errorf("invalid ratio in %q (must be 0..1)", raw)
			}
			ratio = r
			rightPart = rightPart[:colon]
		}
		a, err1 := findMarkRef(st, leftRef)
		b, err2 := findMarkRef(st, rightPart)
		if err1 == nil && err2 == nil {
			ox := int(math.Round(float64(a.Center.X)*(1-ratio) + float64(b.Center.X)*ratio))
			oy := int(math.Round(float64(a.Center.Y)*(1-ratio) + float64(b.Center.Y)*ratio))
			return fromOutPoint(st, clampOut(st, Point{X: ox, Y: oy})), nil
		}
	}

	// Single mark with optional anchor: E12 or E12:top-right or 12:left
	anchor := "center"
	ref := s
	if colon := strings.IndexByte(s, ':'); colon >= 0 {
		ref = s[:colon]
		anchor = strings.ToLower(strings.TrimSpace(s[colon+1:]))
	}
	m, err := findMarkRef(st, ref)
	if err != nil {
		return ResolvedTarget{}, fmt.Errorf("invalid target %q: %w (expected e.g. E12, E12-E13, E12+20,-5, A..F, @x,y, %%x,y, or here)", raw, err)
	}
	pt, err := markAnchor(m, anchor)
	if err != nil {
		return ResolvedTarget{}, err
	}
	return fromOutPoint(st, clampOut(st, pt)), nil
}

func resolveMarkOffset(st *FrameState, t, raw string) (ResolvedTarget, error) {
	s := strings.TrimPrefix(t, "#")
	sep := -1
	for i := 1; i < len(s); i++ {
		if s[i] == '+' || s[i] == '-' {
			sep = i
			break
		}
	}
	if sep <= 0 {
		return ResolvedTarget{}, fmt.Errorf("invalid offset target %q (use e.g. E12+20,-5)", raw)
	}
	m, err := findMarkRef(st, s[:sep])
	if err != nil {
		return ResolvedTarget{}, fmt.Errorf("invalid mark in %q: %w", raw, err)
	}
	dx, dy, err := parsePairInt(s[sep:])
	if err != nil {
		return ResolvedTarget{}, fmt.Errorf("invalid offset in %q: %w", raw, err)
	}
	return fromOutPoint(st, clampOut(st, Point{X: m.Center.X + dx, Y: m.Center.Y + dy})), nil
}

// findMarkRef matches either a zone label ("E12", case-insensitive) or a 1-based numeric ID ("12").
func findMarkRef(st *FrameState, ref string) (Mark, error) {
	r := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(ref, "#")))
	if r == "" {
		return Mark{}, fmt.Errorf("empty mark reference")
	}
	for _, m := range st.Marks {
		if m.Label != "" && strings.ToUpper(m.Label) == r {
			return m, nil
		}
	}
	if id, err := strconv.Atoi(r); err == nil {
		return findMark(st, id)
	}
	return Mark{}, fmt.Errorf("mark %q not found in current frame (%d marks)", ref, len(st.Marks))
}

func findMark(st *FrameState, id int) (Mark, error) {
	if id < 1 || id > len(st.Marks) {
		return Mark{}, fmt.Errorf("mark #%d out of range (current frame has %d marks)", id, len(st.Marks))
	}
	m := st.Marks[id-1]
	if m.ID == id {
		return m, nil
	}
	for _, x := range st.Marks {
		if x.ID == id {
			return x, nil
		}
	}
	return Mark{}, fmt.Errorf("mark #%d not found", id)
}

func markAnchor(m Mark, anchor string) (Point, error) {
	b := m.Box
	cx, cy := m.Center.X, m.Center.Y
	switch anchor {
	case "", "center", "c":
		return Point{X: cx, Y: cy}, nil
	case "top", "t":
		return Point{X: cx, Y: b.Y1 + max(1, b.height()/6)}, nil
	case "bottom", "b":
		return Point{X: cx, Y: b.Y2 - max(1, b.height()/6)}, nil
	case "left", "l":
		return Point{X: b.X1 + max(1, b.width()/6), Y: cy}, nil
	case "right", "r":
		return Point{X: b.X2 - max(1, b.width()/6), Y: cy}, nil
	case "top-left", "tl":
		return Point{X: b.X1 + max(1, b.width()/6), Y: b.Y1 + max(1, b.height()/6)}, nil
	case "top-right", "tr":
		return Point{X: b.X2 - max(1, b.width()/6), Y: b.Y1 + max(1, b.height()/6)}, nil
	case "bottom-left", "bl":
		return Point{X: b.X1 + max(1, b.width()/6), Y: b.Y2 - max(1, b.height()/6)}, nil
	case "bottom-right", "br":
		return Point{X: b.X2 - max(1, b.width()/6), Y: b.Y2 - max(1, b.height()/6)}, nil
	default:
		return Point{}, fmt.Errorf("unknown anchor %q (use center, top, bottom, left, right, top-left, top-right, bottom-left, bottom-right)", anchor)
	}
}

func parsePairInt(s string) (int, int, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("expected x,y")
	}
	x, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, 0, err
	}
	y, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return 0, 0, err
	}
	return x, y, nil
}

func parsePairFloat(s string) (float64, float64, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("expected x,y")
	}
	x, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	if err != nil {
		return 0, 0, err
	}
	y, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err != nil {
		return 0, 0, err
	}
	return x, y, nil
}

func clampOut(st *FrameState, p Point) Point {
	p.X = min(max(p.X, 0), max(0, st.OutSize.W-1))
	p.Y = min(max(p.Y, 0), max(0, st.OutSize.H-1))
	return p
}

// fromOutPoint maps an output-image coordinate back through CropPx and Display/Window scale
// into both full-screen raw pixel coordinates and OS logical screen coordinates.
func fromOutPoint(st *FrameState, out Point) ResolvedTarget {
	cropW := max(1, st.CropPx.width())
	cropH := max(1, st.CropPx.height())
	outW := max(1, st.OutSize.W)
	outH := max(1, st.OutSize.H)

	pxX := float64(st.CropPx.X1) + (float64(out.X)+0.5)*float64(cropW)/float64(outW)
	pxY := float64(st.CropPx.Y1) + (float64(out.Y)+0.5)*float64(cropH)/float64(outH)

	scaleX, scaleY, originX, originY := activeSpace(st)
	screenX := originX + pxX/scaleX
	screenY := originY + pxY/scaleY

	return ResolvedTarget{
		OutPt:   out,
		PixelPt: Point{X: int(math.Round(pxX)), Y: int(math.Round(pxY))},
		Screen:  FloatPoint{X: math.Round(screenX*10) / 10, Y: math.Round(screenY*10) / 10},
	}
}

func screenToPoints(st *FrameState, sc FloatPoint) (Point, Point) {
	if st == nil || st.OutSize.W <= 0 || st.OutSize.H <= 0 {
		return Point{}, Point{}
	}
	scaleX, scaleY, originX, originY := activeSpace(st)
	pxX := (sc.X - originX) * scaleX
	pxY := (sc.Y - originY) * scaleY

	cropW := max(1, st.CropPx.width())
	cropH := max(1, st.CropPx.height())
	ox := int(math.Round((pxX - float64(st.CropPx.X1)) * float64(st.OutSize.W) / float64(cropW)))
	oy := int(math.Round((pxY - float64(st.CropPx.Y1)) * float64(st.OutSize.H) / float64(cropH)))
	return Point{X: ox, Y: oy}, Point{X: int(math.Round(pxX)), Y: int(math.Round(pxY))}
}

func activeSpace(st *FrameState) (scaleX, scaleY, originX, originY float64) {
	if st.Window != nil && st.Window.LogicalW > 0 && st.Window.LogicalH > 0 {
		pw := max(1, st.Window.PixelW)
		ph := max(1, st.Window.PixelH)
		sx := float64(pw) / (st.Window.LogicalW + float64(st.Window.Beyond.W))
		sy := float64(ph) / (st.Window.LogicalH + float64(st.Window.Beyond.H))
		ox, oy := st.Window.OriginX, st.Window.OriginY
		// When a macOS context menu or fullscreen unified toolbar expands one axis of the
		// captured bitmap while kCGWindowBounds LogicalW/LogicalH stays at the content rect,
		// using the uniform Retina scale (min of the two axes) preserves exact 1:1 point scale.
		if sx > 0 && sy > 0 && math.Abs(sx-sy)/maxFloat(sx, sy) > 0.03 {
			u := math.Min(sx, sy)
			sx, sy = u, u
			// In macOS fullscreen with a detached NSToolbarFullScreenWindow (e.g. djay Pro),
			// kCGWindowBounds reports the content rect flush with the display bottom (Y=90, H=1022
			// on a 1112pt screen) while CaptureWindow includes the 52pt toolbar above it (Y=38..90).
			capH := float64(ph) / u
			extraH := capH - st.Window.LogicalH
			if extraH > 2 && st.Display.LogicalW > 0 && st.Display.LogicalH > 0 &&
				math.Abs(st.Window.LogicalW-st.Display.LogicalW) <= 4 &&
				math.Abs((oy+st.Window.LogicalH)-(st.Display.OriginY+st.Display.LogicalH)) <= 4 &&
				oy-extraH >= st.Display.OriginY-2 {
				oy -= extraH
			}
		}
		return sx, sy, ox, oy
	}
	return float64(max(1, st.Display.PixelW)) / maxFloat(1, st.Display.LogicalW),
		float64(max(1, st.Display.PixelH)) / maxFloat(1, st.Display.LogicalH),
		st.Display.OriginX, st.Display.OriginY
}

// fromPixelPoint maps a full-image raw pixel coordinate into output and logical screen coordinates.
func fromPixelPoint(st *FrameState, px Point) ResolvedTarget {
	scaleX, scaleY, originX, originY := activeSpace(st)
	screenX := originX + float64(px.X)/scaleX
	screenY := originY + float64(px.Y)/scaleY

	cropW := max(1, st.CropPx.width())
	cropH := max(1, st.CropPx.height())
	ox := int(math.Round(float64(px.X-st.CropPx.X1) * float64(st.OutSize.W) / float64(cropW)))
	oy := int(math.Round(float64(px.Y-st.CropPx.Y1) * float64(st.OutSize.H) / float64(cropH)))
	return ResolvedTarget{
		OutPt:   clampOut(st, Point{X: ox, Y: oy}),
		PixelPt: px,
		Screen:  FloatPoint{X: math.Round(screenX*10) / 10, Y: math.Round(screenY*10) / 10},
	}
}

// WindowCaptureBounds returns the logical screen origin and dimensions represented by a
// captured window bitmap of (pixelW x pixelH), accounting for macOS fullscreen unified
// toolbars captured above kCGWindowBounds.OriginY.
func WindowCaptureBounds(w Window, disp Display, pixelW, pixelH int) (originX, originY, logicalW, logicalH float64) {
	if w.LogicalW <= 0 || w.LogicalH <= 0 {
		return w.OriginX, w.OriginY, w.LogicalW, w.LogicalH
	}
	if pixelW <= 0 || pixelH <= 0 {
		return w.OriginX, w.OriginY, w.LogicalW, w.LogicalH
	}
	st := &FrameState{
		Display: disp,
		Window: &Window{
			OriginX: w.OriginX, OriginY: w.OriginY,
			LogicalW: w.LogicalW, LogicalH: w.LogicalH,
			PixelW: pixelW, PixelH: pixelH, Beyond: w.Beyond,
		},
	}
	sx, sy, ox, oy := activeSpace(st)
	if sx <= 0 || sy <= 0 {
		return w.OriginX, w.OriginY, w.LogicalW, w.LogicalH
	}
	return ox, oy, float64(pixelW) / sx, float64(pixelH) / sy
}

// TopWindowAt returns the topmost window in wins (assumed sorted front-to-back) containing pt.
func TopWindowAt(wins []Window, pt FloatPoint) *Window {
	return topWindowAt(wins, pt)
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
