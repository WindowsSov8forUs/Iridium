package icu

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"slices"
	"strings"
	"testing"
	"time"
)

// menuBackend is a window whose right press opens a menu that cannot be left open, as a Mac's.
// The window is at (300,200) on screen, the menu at (100,50)-(220,150) in it.
type menuBackend struct {
	fakeWindowBackend
	open bool
	done []string // what happened to the menu
}

func (f *menuBackend) CaptureWindow(context.Context, Window) (image.Image, error) {
	// Rows under the menu too: a menu gone from a blank ground would be waited on as a load.
	img := makeUIImage(400, 300, color.RGBA{250, 250, 250, 255}, []image.Rectangle{image.Rect(20, 220, 90, 250), image.Rect(105, 60, 215, 75), image.Rect(105, 90, 200, 105), image.Rect(105, 120, 210, 135)})
	if f.open {
		panel := makeUIImage(120, 100, color.RGBA{200, 200, 200, 255}, []image.Rectangle{image.Rect(10, 15, 90, 35), image.Rect(10, 55, 70, 75)})
		draw.Draw(img, image.Rect(100, 50, 220, 150), panel, image.Point{}, draw.Src)
	}
	return img, nil
}

func (f *menuBackend) Input(Window, *Cursor) (Input, error) { return menuInput{f}, nil }

type menuInput struct{ *menuBackend }

func (in menuInput) MouseButton(pt FloatPoint, btn Button, down bool, n int) error {
	if btn == ButtonRight && !down {
		in.open, in.done = true, append(in.done, fmt.Sprintf("open at %d,%d", int(pt.X), int(pt.Y)))
	}
	return nil
}
func (in menuInput) KeepMenus() {}
func (in menuInput) Menus(time.Duration) []Rect {
	if !in.open {
		return nil
	}
	return []Rect{{X1: 400, Y1: 250, X2: 520, Y2: 350}}
}
func (in menuInput) PressItem(pt FloatPoint, _ bool) (bool, error) {
	in.open, in.done = false, append(in.done, fmt.Sprintf("item at %d,%d", int(pt.X), int(pt.Y)))
	return false, nil
}
func (in menuInput) Shut() {
	if in.open {
		in.open, in.done = false, append(in.done, "shut")
	}
}

// A menu left open is pictured and closed; a press in the picture of it opens it again first,
// and Esc only takes it out of the picture.
func TestHeldMenu(t *testing.T) {
	fb := &menuBackend{}
	fb.display = Display{Main: true, LogicalW: 900, LogicalH: 600, PixelW: 900, PixelH: 600, Scale: 1}
	fb.wins = []Window{{ID: 7, PID: 1, App: "Menu", OriginX: 300, OriginY: 200, LogicalW: 400, LogicalH: 300}}
	eng, err := NewEngine(fb, Options{Memory: &MemorySession{}, Format: "png", MaxWidth: 900})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := eng.ShotWindow(ctx, "Menu"); err != nil {
		t.Fatal(err)
	}
	right := func() {
		t.Helper()
		res, err := eng.Click(ctx, "@150,60", Press{Button: ButtonRight})
		if err != nil || !strings.Contains(res.Note, "a menu is open") || eng.lastState.Menu == nil || fb.open {
			t.Fatalf("right press: %v note=%q menu=%+v open=%v", err, res.Note, eng.lastState.Menu, fb.open)
		}
	}
	right()
	fb.done = nil
	if _, err := eng.Click(ctx, "@150,75", Press{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"open at 450,260", "item at 450,275"}; !slices.Equal(fb.done, want) || eng.lastState.Menu != nil {
		t.Fatalf("press in the menu: %v menu=%+v", fb.done, eng.lastState.Menu)
	}
	right()
	fb.done, fb.events = nil, nil
	res, err := eng.Keys(ctx, []string{"esc"})
	if err != nil || eng.lastState.Menu != nil || len(fb.done) != 0 || slices.Contains(fb.events, "key") || res.Changed == nil || !*res.Changed {
		t.Fatalf("Esc: %v menu=%+v done=%v events=%v changed=%v", err, eng.lastState.Menu, fb.done, fb.events, res.Changed)
	}
}
