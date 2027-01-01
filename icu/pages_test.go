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

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// scroller is a window with a list that scrolls between a fixed header and a fixed sidebar.
type scroller struct {
	fakeWindowBackend
	page   *image.RGBA
	pane   image.Rectangle
	off    int
	clicks []image.Point // in the page
	open   int           // the menu over the pane; 0: none
	insert int           // rows put in at the top since
}

const rowH = 40

func listPage(n int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 600, n*rowH))
	draw.Draw(img, img.Rect, image.White, image.Point{}, draw.Src)
	for i := range n {
		y := i * rowH
		draw.Draw(img, image.Rect(0, y+rowH-1, 600, y+rowH), image.NewUniform(color.RGBA{220, 220, 220, 255}), image.Point{}, draw.Src)
		d := font.Drawer{Dst: img, Src: image.Black, Face: basicfont.Face7x13, Dot: fixed.P(20, y+24)}
		d.DrawString(fmt.Sprintf("gpu-%02d  A10  %d.%02d", i, 400+i*37%91, i*53%100))
		// The same button in every row, flat inside.
		draw.Draw(img, image.Rect(480, y+8, 560, y+32), image.NewUniform(color.RGBA{60, 110, 220, 255}), image.Point{}, draw.Src)
	}
	return img
}

func newScroller(rows int) *scroller {
	s := &scroller{page: listPage(rows), pane: image.Rect(200, 60, 800, 500)}
	s.display = Display{Main: true, LogicalW: 800, LogicalH: 500, PixelW: 800, PixelH: 500, Scale: 1}
	s.wins = []Window{{ID: 7, PID: 70, App: "List", LogicalW: 800, LogicalH: 500}}
	return s
}

func (s *scroller) CaptureWindow(context.Context, Window) (image.Image, error) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 500))
	draw.Draw(img, img.Rect, image.NewUniform(color.RGBA{240, 240, 245, 255}), image.Point{}, draw.Src)
	for i := range 6 {
		d := font.Drawer{Dst: img, Src: image.Black, Face: basicfont.Face7x13, Dot: fixed.P(20, 100+i*50)}
		d.DrawString(fmt.Sprintf("Section %c%d", 'A'+i, i*7))
	}
	d := font.Drawer{Dst: img, Src: image.Black, Face: basicfont.Face7x13, Dot: fixed.P(220, 35)}
	d.DrawString("Name   Type   Price   (fixed header)")
	draw.Draw(img, s.pane, s.page, image.Pt(0, s.off), draw.Src)
	if s.open > 0 {
		draw.Draw(img, image.Rect(150, 80, 420, 320), image.NewUniform(color.RGBA{255, 250, 210, 255}), image.Point{}, draw.Src)
		d := font.Drawer{Dst: img, Src: image.Black, Face: basicfont.Face7x13, Dot: fixed.P(170, 110)}
		d.DrawString(fmt.Sprintf("Menu %d of the section", s.open))
	}
	return img, nil
}

func (s *scroller) Input(Window, *Cursor) (Input, error) { return s, nil }

func (s *scroller) Scroll(pt FloatPoint, _, dy int) error {
	if image.Pt(int(pt.X), int(pt.Y)).In(s.pane) {
		s.off = min(max(s.off-dy*30, 0), max(s.page.Rect.Dy()-s.pane.Dy(), 0))
	}
	return nil
}

func (s *scroller) MouseButton(pt FloatPoint, _ Button, down bool, _ int) error {
	if !down {
		return nil
	}
	p := image.Pt(int(pt.X), int(pt.Y))
	switch {
	case p.In(s.pane):
		s.clicks = append(s.clicks, p.Sub(s.pane.Min).Add(image.Pt(0, s.off)))
	case p.X < 200 && p.Y > 80:
		s.open = 1 + (p.Y-85)/50
	}
	return nil
}

func (s *scroller) PressKey(_ []Modifier, k KeyCode) error {
	if k == "esc" {
		s.open = 0
	}
	return nil
}

func scrollerEngine(t *testing.T, s *scroller) (*Engine, context.Context) {
	t.Helper()
	e, err := NewEngine(s, Options{Memory: &MemorySession{}, Format: "png", MaxWidth: 1600, NoOverlay: true})
	if err != nil {
		t.Fatal(err)
	}
	e.now = true
	ctx := context.Background()
	if _, err := e.ShotWindow(ctx, "List"); err != nil {
		t.Fatal(err)
	}
	return e, ctx
}

// The whole of a list is pictured from its middle and left there, and a mark in the picture is
// clicked where its row is, also where every row has the same button and rows came in above.
func TestScrolledContent(t *testing.T) {
	s := newScroller(60)
	s.off = 700
	e, ctx := scrollerEngine(t, s)
	e.BeginScript()
	if _, err := e.ScrollPages(ctx, "500,300", 0, true); err != nil {
		t.Fatal(err)
	}
	p := e.pages
	if p == nil || absInt(p.size.Y-s.page.Rect.Dy()) > 2 {
		t.Fatalf("content pictured: %+v, want %d high", p.size, s.page.Rect.Dy())
	}
	if absInt(s.off-700) > 45 {
		t.Fatalf("left at %d, was at 700", s.off)
	}
	if len(e.Pictures()) == 0 {
		t.Fatal("no picture")
	}
	button := func(row int) string {
		for _, m := range p.marks {
			if c := m.Center; c.X > 480 && c.Y/rowH == row {
				return m.Label
			}
		}
		t.Fatalf("no mark on the button of row %d", row)
		return ""
	}
	hit := func(row int) {
		t.Helper()
		res, err := e.Click(ctx, button(row), Press{})
		if err != nil || res.Interrupted {
			t.Fatalf("row %d: %v %+v", row, err, res)
		}
		if c := s.clicks[len(s.clicks)-1]; c.X < 480 || c.X > 560 || c.Y/rowH-s.insert != row {
			t.Fatalf("row %d: clicked %v", row, c)
		}
	}
	for _, row := range []int{55, 2, 30, 59, 0} {
		hit(row)
	}
	// Three rows more above all.
	s.insert = 3
	grown := listPage(63)
	draw.Draw(grown, image.Rect(0, 3*rowH, 600, 63*rowH), s.page, image.Point{}, draw.Src)
	draw.Draw(grown, image.Rect(0, 0, 470, 3*rowH), image.NewUniform(color.RGBA{250, 230, 230, 255}), image.Point{}, draw.Src)
	s.page = grown
	hit(40)
	// Another list altogether: nothing is clicked.
	other := listPage(63)
	for y := range 63 {
		d := font.Drawer{Dst: other, Src: image.Black, Face: basicfont.Face7x13, Dot: fixed.P(200, y*rowH+24)}
		d.DrawString(fmt.Sprintf("another %d %d thing here", y*y, y*31))
		draw.Draw(other, image.Rect(0, y*rowH, 180, y*rowH+30), image.White, image.Point{}, draw.Src)
	}
	s.page = other
	n := len(s.clicks)
	if res, err := e.Click(ctx, button(20), Press{}); err == nil && !res.Interrupted || len(s.clicks) != n {
		t.Fatalf("clicked in another list: %v %v", err, s.clicks[n:])
	}
}

func TestScrollStopsAndShortScrolls(t *testing.T) {
	s := newScroller(2000) // no end in sight
	e, ctx := scrollerEngine(t, s)
	res, err := e.ScrollPages(ctx, "500,300", 0, true)
	if err != nil || !strings.Contains(res.Note, "more below") || s.off > 100 {
		t.Fatalf("endless list: %v %q at %d", err, res.Note, s.off)
	}
	e.pages, e.pictures = nil, nil
	if _, err := e.Scroll(ctx, "500,300", 0, -10); err != nil || s.off != 300 || len(e.pictures) > 0 {
		t.Fatalf("10 ticks: %v at %d, %d pictures", err, s.off, len(e.pictures))
	}
	if _, err := e.Scroll(ctx, "500,300", 0, -60); err != nil || s.off != 2100 || len(e.pictures) == 0 {
		t.Fatalf("60 ticks: %v at %d, %d pictures", err, s.off, len(e.pictures))
	}
}

// Things clicked in one line each bring a picture; one that a menu lies over is found again
// once the menu is closed, and a mark of an earlier picture is told from one in force.
func TestClickEach(t *testing.T) {
	s := newScroller(20)
	e, ctx := scrollerEngine(t, s)
	mark := func(section int) string {
		for _, m := range e.lastState.Marks {
			if y := 100 + section*50; m.Center.X < 130 && absInt(m.Center.Y-y+4) < 14 {
				return m.Label
			}
		}
		t.Fatalf("no mark on section %d in %v", section, e.lastState.Marks)
		return ""
	}
	marks := []string{mark(0), mark(3), mark(5)}
	e.BeginScript()
	res, err := e.ClickEach(ctx, marks, Press{})
	e.EndScript()
	if err != nil || res.Interrupted || s.open != 6 {
		t.Fatalf("%v %+v open=%d", err, res, s.open)
	}
	if n := len(e.Pictures()); n != 2 || strings.Count(res.Note, "\n") != 2 {
		t.Fatalf("%d pictures before the last\n%s", n, res.Note)
	}
	if first := e.Pictures()[0]; len(first.Marks) == 0 || !strings.HasPrefix(first.Marks[0].Label, "1") {
		t.Fatalf("marks of picture 1: %v", first.Marks)
	}
	// A mark of picture 1 that is still there is clicked; one of its menu is not.
	labels := func(in func(Mark) bool) string {
		i := slices.IndexFunc(e.Pictures()[0].Marks, in)
		if i < 0 {
			t.Fatal("no such mark in picture 1")
		}
		return e.Pictures()[0].Marks[i].Label
	}
	menu := labels(func(m Mark) bool { return m.Center.X > 160 && m.Center.X < 330 && absInt(m.Center.Y-106) < 12 })
	e.BeginScript()
	s.open = 0
	n := len(s.clicks)
	if got, err := e.Click(ctx, menu, Press{}); err != nil || !got.Interrupted || len(s.clicks) != n {
		t.Fatalf("a menu no longer there was clicked: %v %+v", err, got)
	}
	// A place given by coordinates is not clicked into the menu the click before opened.
	if _, err := e.ShotWindow(ctx, "List"); err != nil {
		t.Fatal(err)
	}
	s.clicks = nil
	first := mark(0)
	e.BeginScript()
	res, err = e.ClickEach(ctx, []string{first, "@300,150"}, Press{})
	e.EndScript()
	if err != nil || s.open != 0 || len(s.clicks) != 1 || !strings.Contains(res.Note, "@300,150: after Esc ") {
		t.Fatalf("%v open=%d clicks=%v\n%s", err, s.open, s.clicks, res.Note)
	}
}
