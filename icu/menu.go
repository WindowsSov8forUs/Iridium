package icu

import (
	"context"
	"errors"
	"image"
	"slices"
	"time"
)

// MenuInput is an input whose window's menus cannot be left open: a Mac's has the person's
// keyboard and brings its window forward. An action that leaves one open pictures it, notes
// it and closes it; a press in the picture of it opens it again.
type MenuInput interface {
	// KeepMenus holds the menus a press opens until Shut.
	KeepMenus()
	// Menus are where the open menus are on screen, waiting so long for one to come.
	Menus(wait time.Duration) []Rect
	// PressItem presses the menu item at pt, and reports that this opened a submenu. With
	// opening, an item that has none is left alone.
	PressItem(pt FloatPoint, opening bool) (sub bool, err error)
	// Shut closes the menus.
	Shut()
}

// HeldMenu is a menu an action left open: how it was opened, and where its windows were.
type HeldMenu struct {
	At     FloatPoint   `json:"at"` // the press that opened it
	Button Button       `json:"button"`
	Path   []FloatPoint `json:"path,omitempty"` // the items that opened its submenus
	Areas  []Rect       `json:"areas"`          // on screen
}

const heldNote = "note: a menu is open: click or hover its items as usual; any other action closes it"

// keepMenu notes the menus in holds, which the picture just taken shows, and closes them.
func (e *Engine) keepMenu(in Input, out *StepResult, at FloatPoint, button Button, path []FloatPoint) error {
	m, ok := in.(MenuInput)
	if !ok {
		return nil
	}
	defer m.Shut()
	areas := m.Menus(0)
	if len(areas) == 0 || e.lastState == nil {
		return nil
	}
	e.lastState.Menu = &HeldMenu{At: at, Button: button, Path: path, Areas: areas}
	addNote(&out.Note, heldNote)
	if e.opts.Memory == nil {
		return SaveState(e.opts.SessionDir, e.lastState)
	}
	return nil
}

// inMenu is the picture with a menu that target is a place in. A mark is of the picture the
// script's author saw; coordinates are of the latest.
func (e *Engine) inMenu(target string) (st *FrameState, seen image.Image, res ResolvedTarget, ok bool) {
	st, err := e.loadState()
	if e.script && e.shown != nil && isMarkTarget(target) {
		st, seen = e.shown, e.shownImg
	}
	if err != nil || st == nil || st.Menu == nil {
		return nil, nil, res, false
	}
	res, err = ResolveTarget(st, target, e.pointer(st))
	at := image.Pt(int(res.Screen.X), int(res.Screen.Y))
	if err != nil || !slices.ContainsFunc(st.Menu.Areas, func(r Rect) bool { return at.In(r.toImage()) }) {
		return nil, nil, res, false
	}
	if seen == nil {
		if seen, err = e.loadFullImage(st.FullRawPath); err != nil {
			return nil, nil, res, false
		}
	}
	return st, seen, res, true
}

// pick presses the item at res in the menu of st: the menu is opened again as it was, its
// submenus too, and the item pressed if it still shows what seen did. With opening, only an
// item that has a submenu is.
func (e *Engine) pick(ctx context.Context, st *FrameState, seen image.Image, res ResolvedTarget, act *ActionRecord, opening bool) (StepResult, error) {
	menu := st.Menu
	disp, win, err := e.resolveContextSpace(ctx, st)
	if err != nil {
		return StepResult{}, err
	}
	if win == nil {
		return StepResult{}, errors.New("that menu's window is gone; take a fresh shot")
	}
	in, err := e.inputFor(st, win, &menu.At)
	if err != nil {
		return StepResult{}, err
	}
	m, ok := in.(MenuInput)
	if !ok {
		in.Done()
		return StepResult{}, errors.New("that menu is closed; open it again")
	}
	// What the press does is told against the window as it is, without the menu: a menu gone
	// from a blank ground would be waited on as a page still loading.
	bare, err := e.captureActive(withCaptureNotBefore(ctx, time.Now()), disp, win, true)
	if err != nil {
		in.Done()
		return StepResult{}, err
	}
	m.KeepMenus()
	defer m.Shut()
	if _, err = e.press(ctx, in, menu.At, Press{Button: menu.Button, Count: 1}); err != nil {
		return StepResult{}, err
	}
	in.Done()
	if len(m.Menus(time.Second)) == 0 {
		return StepResult{}, errors.New("the menu did not open again; take a fresh shot")
	}
	for _, q := range menu.Path {
		if _, err := m.PressItem(q, true); err != nil {
			return StepResult{}, err
		}
	}
	cur, err := e.captureActive(withCaptureNotBefore(ctx, time.Now()), disp, win, true)
	if err != nil {
		return StepResult{}, err
	}
	if was, now := evened(seen, cur); !sameAround(was, now, res.PixelPt) {
		return StepResult{}, errors.New("the menu shows another thing there now; take a fresh shot")
	}
	sub, err := m.PressItem(res.Screen, opening)
	if err != nil {
		return StepResult{}, err
	}
	e.showPointer(res.Screen, false)
	thumb, _, _ := Thumbnail(bare)
	out, err := e.waitAndCommit(ctx, disp, win, true, st, before{img: bare, thumb: thumb}, act, "ax_menu")
	if err != nil {
		return StepResult{}, err
	}
	if !sub && !opening && out.Changed != nil && !*out.Changed {
		// The menu the last picture shows is gone from this one.
		*out.Changed, out.SettledReason = true, "settled"
	}
	path := menu.Path
	if sub {
		path = append(slices.Clip(path), res.Screen)
	}
	return out, e.keepMenu(in, &out, menu.At, menu.Button, path)
}
