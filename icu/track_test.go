package icu

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

// listFrom draws a list from row first on: the same words and button on every row, and a number
// of its own, in seven segments.
func listFrom(first int) *image.RGBA {
	img := makeUIImage(400, 600, color.RGBA{250, 250, 250, 255}, nil)
	ink := image.NewUniform(color.RGBA{30, 30, 30, 255})
	fill := func(r image.Rectangle) { draw.Draw(img, r, ink, image.Point{}, draw.Src) }
	digits := [10]int{0x3f, 0x06, 0x5b, 0x4f, 0x66, 0x6d, 0x7d, 0x07, 0x7f, 0x6f}
	for i := 0; i < 20; i++ {
		y, n := i*28+6, first+i
		for x := 20; x < 70; x += 7 {
			fill(image.Rect(x, y+3, x+3, y+15))
		}
		for place, d := range []int{n / 100 % 10, n / 10 % 10, n % 10} {
			x := 80 + place*10
			for s, r := range []image.Rectangle{
				image.Rect(x, y, x+7, y+2), image.Rect(x+5, y, x+7, y+9), image.Rect(x+5, y+8, x+7, y+18),
				image.Rect(x, y+16, x+7, y+18), image.Rect(x, y+8, x+2, y+18), image.Rect(x, y, x+2, y+9), image.Rect(x, y+8, x+7, y+10),
			} {
				if digits[d]>>s&1 == 1 {
					fill(r)
				}
			}
		}
		fill(image.Rect(300, y+2, 330, y+16))
		draw.Draw(img, image.Rect(304, y+6, 326, y+12), image.NewUniform(color.RGBA{250, 250, 250, 255}), image.Point{}, draw.Src)
	}
	return img
}

// Rows that differ by a digit, and the same button on each: a scrolled list never moves a press
// onto another row.
func TestTrackTellsRowsApart(t *testing.T) {
	row := func(i int) int { return i*28 + 15 }
	shown := listFrom(0)
	number, button := Point{X: 95, Y: row(5)}, Point{X: 315, Y: row(5)}
	for _, c := range []struct {
		name  string
		from  Point
		cur   *image.RGBA
		found bool
		y     int
	}{
		{"unchanged", number, listFrom(0), true, row(5)},
		{"row 005 gone, 065 in its place", number, listFrom(60), false, 0},
		{"row 005 three rows up", number, listFrom(3), true, row(2)},
		{"button one row up, another's button in its place", button, listFrom(1), true, row(4)},
		{"button's row gone", button, listFrom(40), false, 0},
	} {
		tr := TrackTarget(shown, c.cur, c.from)
		if tr.Found != c.found || c.found && absInt(tr.NewPx.Y-c.y) > 1 {
			t.Errorf("%s: found=%v at y=%d, want found=%v y=%d (score %.2f)", c.name, tr.Found, tr.NewPx.Y, c.found, c.y, tr.Score)
		}
	}
}

// A caret that came into a field since the picture leaves it the same field.
func TestTrackTakesACaret(t *testing.T) {
	shown := makeUIImage(800, 500, color.RGBA{248, 248, 248, 255}, nil)
	drawPatternButton(shown, 240, 320)
	cur := makeUIImage(800, 500, color.RGBA{248, 248, 248, 255}, nil)
	drawPatternButton(cur, 240, 320)
	draw.Draw(cur, image.Rect(252, 312, 253, 328), image.NewUniform(color.Black), image.Point{}, draw.Src)
	if tr := TrackTarget(shown, cur, Point{X: 240, Y: 320}); !tr.Found || tr.Shifted {
		t.Fatalf("a caret: %+v", tr)
	}
}
