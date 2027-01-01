package icu

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"
)

// Press is one mouse press: its button, one or two clicks, the modifiers held
// with it and how long the button stays down.
type Press struct {
	Button Button
	Count  int
	Mods   []Modifier
	Hold   time.Duration
}

// MaxHold caps how long one press keeps a button down.
const MaxHold = 10 * time.Second

func (p *Press) normalize() error {
	if p.Button == "" {
		p.Button = ButtonLeft
	}
	if p.Count == 0 {
		p.Count = 1
	}
	if p.Count < 1 || p.Count > 2 {
		return fmt.Errorf("click count must be 1 or 2")
	}
	if p.Hold < 0 || p.Hold > MaxHold {
		return fmt.Errorf("hold must be 0..%gs", MaxHold.Seconds())
	}
	if p.Hold > 0 && p.Count > 1 {
		return fmt.Errorf("hold applies to a single click")
	}
	return nil
}

func (p Press) op() string {
	switch {
	case p.Count == 2:
		return "double_click"
	case p.Button == ButtonRight:
		return "right_click"
	case p.Button == ButtonMiddle:
		return "middle_click"
	case p.Hold > 0:
		return "long_press"
	}
	return "click"
}

// held is a button pressed by down and not yet released by up. It keeps the
// input of its window: the release always goes where the press went.
type held struct {
	in  Input
	btn Button
	at  FloatPoint
}

const glideFrame = 16 * time.Millisecond

// glideDuration grows with distance so a short hop is quick and a long one
// stays easy to follow.
func glideDuration(dist float64) time.Duration {
	ms := 160 + dist*0.4
	return time.Duration(math.Min(ms, 520)) * time.Millisecond
}

// glidePath is a slightly bowed ease-out curve from a to b, b excluded. Every pointer
// action waits for it, so it takes half the time a drag does.
func glidePath(a, b FloatPoint) []FloatPoint {
	dist := math.Hypot(b.X-a.X, b.Y-a.Y)
	if dist < 2 {
		return nil
	}
	n := max(int(glideDuration(dist)/2/glideFrame), 4)
	bow := math.Min(dist*0.08, 40)
	cx := (a.X+b.X)/2 - (b.Y-a.Y)/dist*bow
	cy := (a.Y+b.Y)/2 + (b.X-a.X)/dist*bow
	out := make([]FloatPoint, 0, n-1)
	for i := 1; i < n; i++ {
		t := float64(i) / float64(n)
		t = 1 - (1-t)*(1-t)*(1-t)
		u := 1 - t
		out = append(out, FloatPoint{X: u*u*a.X + 2*u*t*cx + t*t*b.X, Y: u*u*a.Y + 2*u*t*cy + t*t*b.Y})
	}
	return out
}

// dragPath is a straight eased line from a to b, b included: a drag must
// follow the line the person asked for. An initial ~6pt hysteresis step ensures
// AppKit/UIKit/GTK drag recognizers cross their drag threshold cleanly before sweeping.
func dragPath(a, b FloatPoint) []FloatPoint {
	dist := math.Hypot(b.X-a.X, b.Y-a.Y)
	n := max(int(glideDuration(dist)/glideFrame), 8)
	out := make([]FloatPoint, 0, n+1)
	if dist > 12 {
		step := 6.0 / dist
		out = append(out, FloatPoint{X: a.X + (b.X-a.X)*step, Y: a.Y + (b.Y-a.Y)*step})
	}
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		t = t * t * (3 - 2*t)
		out = append(out, FloatPoint{X: a.X + (b.X-a.X)*t, Y: a.Y + (b.Y-a.Y)*t})
	}
	return out
}

func inputMethodOf(in Input, fallback string) string {
	if r, ok := in.(InputMethodReporter); ok {
		if m := r.LastInputMethod(); m != "" {
			return m
		}
	}
	return fallback
}

// glide shows the virtual pointer travelling from where it was left to pt. It
// sends no event; the action follows once it arrives.
func (e *Engine) glide(ctx context.Context, in Input, from *FloatPoint, to FloatPoint) error {
	if e.opts.NoOverlay || from == nil {
		return nil
	}
	for _, p := range glidePath(*from, to) {
		in.Point(p, false)
		e.showPointer(p, false)
		if err := sleepCtx(ctx, glideFrame); err != nil {
			return err
		}
	}
	return nil
}

// dragTo moves a pressed button along a line, each step a drag event.
func (e *Engine) dragTo(ctx context.Context, in Input, btn Button, from, to FloatPoint) error {
	pts := dragPath(from, to)
	for i, p := range pts {
		pause := glideFrame
		if i == 0 && len(pts) > 1 {
			pause = 25 * time.Millisecond
		}
		if err := sleepCtx(ctx, pause); err != nil {
			return err
		}
		if err := in.DragMove(p, btn); err != nil {
			return err
		}
		e.showPointer(p, true)
	}
	return nil
}

// approach resolves a pointer action's target and brings the virtual pointer there.
func (e *Engine) approach(ctx context.Context, target string, checkGuard, trackDrift bool) (*FrameState, ResolvedTarget, Display, *Window, Input, []byte, []byte, *TrackResult, *StepResult, error) {
	st, res, disp, win, baseImg, baseThumb, track, intercepted, err := e.prepareTargetAction(ctx, target, checkGuard, trackDrift)
	if err != nil || intercepted != nil {
		return st, res, disp, win, nil, nil, nil, track, intercepted, err
	}
	in, err := e.inputFor(st, win, &res.Screen)
	if err != nil {
		return nil, res, disp, win, nil, nil, nil, nil, nil, err
	}
	if err = e.glide(ctx, in, e.pointer(st), res.Screen); err != nil {
		in.Done()
		return nil, res, disp, win, nil, nil, nil, nil, nil, err
	}
	if err = in.Move(res.Screen); err != nil {
		in.Done()
		return nil, res, disp, win, nil, nil, nil, nil, nil, err
	}
	e.showPointer(res.Screen, false)
	return st, res, disp, win, in, baseThumb, ROIThumbnail(baseImg, &res.PixelPt), track, nil, nil
}

// Click presses a plain left click through the accessibility tree where the
// window offers a control there, and otherwise sends the mouse events to the
// window alone. Neither moves the person's pointer.
func (e *Engine) Click(ctx context.Context, target string, p Press) (StepResult, error) {
	if err := p.normalize(); err != nil {
		return StepResult{}, err
	}
	if e.held != nil {
		return StepResult{}, fmt.Errorf("a button is down; up first")
	}
	if st, seen, res, ok := e.inMenu(target); ok {
		return e.pick(ctx, st, seen, res, buildTargetAction(p.op(), target, res, nil), false)
	}
	st, res, disp, win, in, baseThumb, roi, track, intercepted, err := e.approach(ctx, target, true, true)
	if err != nil {
		return StepResult{}, err
	}
	if intercepted != nil {
		return *intercepted, nil
	}
	defer in.Done()
	if m, ok := in.(MenuInput); ok {
		m.KeepMenus()
		defer m.Shut()
	}
	act := buildTargetAction(p.op(), target, res, track)
	e.showPointer(res.Screen, true)
	method, err := e.press(ctx, in, res.Screen, p)
	if err != nil {
		return StepResult{}, err
	}
	in.Done()
	e.showPointer(res.Screen, false)
	out, err := e.waitAndCommit(ctx, disp, win, win != nil, st, before{thumb: baseThumb, roi: roi, at: &res.PixelPt}, act, method)
	if err == nil {
		if st != nil && st.Menu != nil && out.Changed != nil && !*out.Changed {
			// The menu the last picture shows is gone from this one.
			*out.Changed, out.SettledReason = true, "settled"
		}
		err = e.keepMenu(in, &out, res.Screen, p.Button, nil)
	}
	if err == nil && out.Changed != nil && !*out.Changed && !strings.Contains(out.Note, openedNote) {
		if d, ok := in.(Doubter); ok {
			addNote(&out.Note, d.Unheard())
		}
	}
	if err == nil && p.Button == ButtonLeft {
		if rd, ok := in.(StateReader); ok && !out.Interrupted && out.SettledReason != "window_closed" {
			// A field clicked says nothing new; a switch or a dropdown does.
			if c, ok := rd.ReadControl(&res.Screen, false); ok && c.Kind != "field" {
				out.State = c.String()
			}
		}
	}
	return out, err
}

// press presses p at pt: by accessibility where it is a plain click or a menu is asked of a
// control that offers it, and with the mouse otherwise. It reports how.
func (e *Engine) press(ctx context.Context, in Input, pt FloatPoint, p Press) (method string, err error) {
	method = "mouse"
	handled := false
	if p.Button == ButtonLeft && p.Count == 1 && p.Hold == 0 && len(p.Mods) == 0 {
		if np, ok := in.(NamedPresser); ok {
			var m string
			if m, handled, err = np.PressNamed(pt); err != nil {
				return "", err
			}
			if handled {
				method = m
				if method == "" {
					method = "ax_press"
				}
			}
		} else if pr, ok := in.(Presser); ok {
			if handled, err = pr.Press(pt); err != nil {
				return "", err
			}
			if handled {
				method = "ax_press"
			}
		}
	} else if p.Button == ButtonRight && p.Count == 1 && p.Hold == 0 && len(p.Mods) == 0 {
		if cm, ok := in.(ContextMenuer); ok {
			var m string
			if m, handled, err = cm.ContextMenu(pt); err != nil {
				return "", err
			}
			if handled {
				method = m
				if method == "" {
					method = "ax_menu"
				}
			}
		}
	}
	if !handled {
		if err = pressAt(ctx, in, pt, p); err != nil {
			return "", err
		}
		if r, ok := in.(InputMethodReporter); ok {
			if m := r.LastInputMethod(); m != "" {
				method = m
			}
		}
	}
	return method, nil
}

func pressAt(ctx context.Context, in Input, pt FloatPoint, p Press) error {
	in.Hold(p.Mods)
	defer in.Hold(nil)
	down := 55 * time.Millisecond
	if p.Hold > 0 {
		down = p.Hold
	}
	for i := 1; i <= p.Count; i++ {
		if err := sleepCtx(ctx, 35*time.Millisecond); err != nil {
			return err
		}
		if err := in.MouseButton(pt, p.Button, true, i); err != nil {
			return err
		}
		waitErr := sleepCtx(ctx, down)
		if err := in.MouseButton(pt, p.Button, false, i); err != nil {
			return err
		}
		if waitErr != nil {
			return waitErr
		}
	}
	return nil
}

func (e *Engine) Hover(ctx context.Context, target string) (StepResult, error) {
	if st, seen, res, ok := e.inMenu(target); ok {
		return e.pick(ctx, st, seen, res, buildTargetAction("hover", target, res, nil), true)
	}
	st, res, disp, win, in, baseThumb, roi, track, intercepted, err := e.approach(ctx, target, false, true)
	if err != nil {
		return StepResult{}, err
	}
	if intercepted != nil {
		return *intercepted, nil
	}
	in.Done()
	method := "mouse"
	if r, ok := in.(InputMethodReporter); ok {
		if m := r.LastInputMethod(); m != "" {
			method = m
		}
	}
	act := buildTargetAction("hover", target, res, track)
	return e.waitAndCommit(ctx, disp, win, win != nil, st, before{thumb: baseThumb, roi: roi, at: &res.PixelPt}, act, method)
}

// Drag presses at the first target, passes every middle one in order and
// releases at the last. The release goes to the same window even when the
// gesture is cancelled.
func (e *Engine) Drag(ctx context.Context, targets []string, p Press) (StepResult, error) {
	if len(targets) < 2 {
		return StepResult{}, fmt.Errorf("drag needs a start and an end")
	}
	if err := p.normalize(); err != nil {
		return StepResult{}, err
	}
	if p.Count != 1 {
		return StepResult{}, fmt.Errorf("drag presses once")
	}
	if e.held != nil {
		return StepResult{}, fmt.Errorf("a button is down; up first")
	}
	st, from, disp, win, in, baseThumb, _, track, intercepted, err := e.approach(ctx, targets[0], true, true)
	if err != nil {
		return StepResult{}, err
	}
	if intercepted != nil {
		return *intercepted, nil
	}
	defer in.Done()
	var path []ResolvedTarget
	for _, t := range targets[1:] {
		r, err := e.resolve(st, t, &from.Screen)
		if err != nil {
			return StepResult{}, err
		}
		path = append(path, r)
	}
	in.Hold(p.Mods)
	defer in.Hold(nil)
	if err := sleepCtx(ctx, 35*time.Millisecond); err != nil {
		return StepResult{}, err
	}
	if err := in.MouseButton(from.Screen, p.Button, true, 1); err != nil {
		return StepResult{}, err
	}
	e.showPointer(from.Screen, true)
	last := from.Screen
	release := func() { _ = in.MouseButton(last, p.Button, false, 1) }
	if err := sleepCtx(ctx, max(p.Hold, 50*time.Millisecond)); err != nil {
		release()
		return StepResult{}, err
	}
	for i, r := range path {
		if err := e.dragTo(ctx, in, p.Button, last, r.Screen); err != nil {
			release()
			return StepResult{}, err
		}
		last = r.Screen
		// Dwell briefly at waypoints and the drop target so AppKit/SwiftUI/Catalyst
		// processes draggingEntered:/draggingUpdated: before mouse-up arrives.
		dwell := 60 * time.Millisecond
		if i == len(path)-1 {
			dwell = 110 * time.Millisecond
		}
		if err := sleepCtx(ctx, dwell); err != nil {
			release()
			return StepResult{}, err
		}
		if i == len(path)-1 {
			_ = in.DragMove(last, p.Button)
		}
	}
	if err := in.MouseButton(last, p.Button, false, 1); err != nil {
		return StepResult{}, err
	}
	e.showPointer(last, false)
	end := path[len(path)-1]
	method := inputMethodOf(in, "mouse")
	act := buildTargetAction("drag", targets[0], end, track)
	act.Target2 = targets[len(targets)-1]
	return e.waitAndCommit(ctx, disp, win, win != nil, st, before{thumb: baseThumb}, act, method)
}

// Down presses a button at target and keeps it down for move and up in the
// same script. Release lets it go if the script ends first.
func (e *Engine) Down(ctx context.Context, target string, p Press) (StepResult, error) {
	if err := p.normalize(); err != nil {
		return StepResult{}, err
	}
	if p.Count != 1 {
		return StepResult{}, fmt.Errorf("down presses once")
	}
	if e.held != nil {
		return StepResult{}, fmt.Errorf("a button is down; up first")
	}
	st, res, disp, win, in, baseThumb, roi, track, intercepted, err := e.approach(ctx, target, true, true)
	if err != nil {
		return StepResult{}, err
	}
	if intercepted != nil {
		return *intercepted, nil
	}
	in.Hold(p.Mods)
	if err := sleepCtx(ctx, 35*time.Millisecond); err != nil {
		return StepResult{}, err
	}
	if err := in.MouseButton(res.Screen, p.Button, true, 1); err != nil {
		return StepResult{}, err
	}
	e.held = &held{in: in, btn: p.Button, at: res.Screen}
	e.showPointer(res.Screen, true)
	if err := sleepCtx(ctx, p.Hold); err != nil {
		return StepResult{}, err
	}
	act := buildTargetAction("down", target, res, track)
	return e.waitAndCommit(ctx, disp, win, win != nil, st, before{thumb: baseThumb, roi: roi, at: &res.PixelPt}, act, inputMethodOf(in, "mouse"))
}

// Move drags the button that is down to target and stays there for so long, as a folder
// that opens under a drag asks; it hovers there when none is down.
func (e *Engine) Move(ctx context.Context, target string, stay time.Duration) (StepResult, error) {
	if e.held == nil {
		return e.Hover(ctx, target)
	}
	return e.dragHeld(ctx, "move", target, stay, false)
}

// Up releases the button that is down, at target when given.
func (e *Engine) Up(ctx context.Context, target string) (StepResult, error) {
	if e.held == nil {
		return StepResult{}, fmt.Errorf("no button is down")
	}
	return e.dragHeld(ctx, "up", target, 0, true)
}

func (e *Engine) dragHeld(ctx context.Context, op, target string, stay time.Duration, release bool) (StepResult, error) {
	h := e.held
	st, res, disp, win, _, baseThumb, _, intercepted, err := e.prepareTargetAction(ctx, cmpTarget(target), false, false)
	if err != nil {
		return StepResult{}, err
	}
	if intercepted != nil {
		return *intercepted, nil
	}
	if target != "" {
		if err := e.dragTo(ctx, h.in, h.btn, h.at, res.Screen); err != nil {
			return StepResult{}, err
		}
		h.at = res.Screen
		if err := sleepCtx(ctx, stay); err != nil {
			return StepResult{}, err
		}
	}
	method := inputMethodOf(h.in, "mouse")
	if release {
		e.held = nil
		h.in.Hold(nil)
		err := h.in.MouseButton(h.at, h.btn, false, 1)
		h.in.Done()
		if err != nil {
			return StepResult{}, err
		}
		e.showPointer(h.at, false)
	}
	act := buildTargetAction(op, cmpTarget(target), res, nil)
	return e.waitAndCommit(ctx, disp, win, win != nil, st, before{thumb: baseThumb}, act, method)
}

// cmpTarget is target, or the pointer's own place when none is given.
func cmpTarget(target string) string {
	if target == "" {
		return "here"
	}
	return target
}

// Release lets go, when a script ends, of a button still down and of the app it acted in.
func (e *Engine) Release() {
	defer e.endTurn()
	defer e.liftPointer()
	if h := e.held; h != nil {
		e.held = nil
		h.in.Hold(nil)
		_ = h.in.MouseButton(h.at, h.btn, false, 1)
		h.in.Done()
	}
}

func (e *Engine) Scroll(ctx context.Context, target string, dx, dy int) (StepResult, error) {
	if dx == 0 && dy == 0 {
		return StepResult{}, fmt.Errorf("at least one of --dx or --dy must be non-zero")
	}
	if dx == 0 && absInt(dy) >= longScroll {
		return e.ScrollPages(ctx, target, dy, false)
	}
	st, res, disp, win, in, baseThumb, _, _, intercepted, err := e.approach(ctx, target, false, false)
	if err != nil {
		return StepResult{}, err
	}
	if intercepted != nil {
		return *intercepted, nil
	}
	defer in.Done()
	method := "scroll"
	scrolled := false
	if ds, ok := in.(DirectScroller); ok {
		var m string
		if m, scrolled, err = ds.ScrollNamed(res.Screen, dx, dy); err != nil {
			return StepResult{}, err
		}
		if scrolled && m != "" {
			method = m
		}
	}
	if !scrolled {
		if err = in.Scroll(res.Screen, dx, dy); err != nil {
			return StepResult{}, err
		}
		if r, ok := in.(InputMethodReporter); ok {
			if m := r.LastInputMethod(); m != "" {
				method = m
			}
		}
	}
	in.Done()
	act := buildTargetAction("scroll", target, res, nil)
	out, err := e.waitAndCommit(ctx, disp, win, win != nil, st, before{thumb: baseThumb}, act, method)
	// A wheel that was only sent is told whatever changed: it may not have been what scrolled.
	if d, ok := in.(Doubter); ok && err == nil && method == "x11_sendevent" {
		addNote(&out.Note, d.Unheard())
	}
	return out, err
}

func (e *Engine) Pinch(ctx context.Context, target string, delta int) (StepResult, error) {
	if delta == 0 {
		return StepResult{}, fmt.Errorf("--delta must be non-zero")
	}
	st, res, disp, win, in, baseThumb, _, _, intercepted, err := e.approach(ctx, target, false, false)
	if err != nil {
		return StepResult{}, err
	}
	if intercepted != nil {
		return *intercepted, nil
	}
	defer in.Done()
	if err = in.PinchZoom(res.Screen, delta); err != nil {
		return StepResult{}, err
	}
	in.Done()
	act := buildTargetAction("pinch", target, res, nil)
	out, err := e.waitAndCommit(ctx, disp, win, win != nil, st, before{thumb: baseThumb}, act, "pinch")
	if z, ok := in.(KeyZoomer); ok && err == nil {
		if mod := z.ZoomKeys(); mod != "" {
			key := "="
			if delta < 0 {
				key = "-"
			}
			addNote(&out.Note, fmt.Sprintf("note: sent as %s+%s, which zooms the whole app or page, not the place; a browser keeps that for the site until %s+0", mod, key, mod))
		}
	}
	return out, err
}
