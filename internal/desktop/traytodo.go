package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"sync"
)

// The tray's 待办 (otae-c #1146, #1148): while something needs me at any of the Iridiums the app
// reads (each one's side: its 需要你 rows and its asks of no row, as the sidebar's 待办 key counts
// them), a row 待办 N at the top of the tray's menu, an amber dot at it, and a dot on the tray's
// icon; pressed, the main window with 待办 open. Nothing needing me: neither.

type trayTodoState struct {
	sync.Mutex
	n      int
	base   []byte // the tray's icon without the dot
	tmpl   bool   // base is a template (the menu bar's, a Mac's): the dot its colour, tinted with it
	dotted bool   // the icon has the dot
}

// todoAmber is --need (web/src/styles.css), oklch(0.78 0.15 72).
var todoAmber = color.NRGBA{242, 166, 53, 255}

// todoN is the count as the tray has it now.
func (u *ui) todoN() int {
	u.todo.Lock()
	defer u.todo.Unlock()
	return u.todo.n
}

// todoCount is what needs me across the Iridiums the app reads.
func (u *ui) todoCount() int {
	u.side.Lock()
	defer u.side.Unlock()
	n := 0
	for _, s := range u.side.sides {
		n += s.Side.Asks
		for _, r := range s.Side.Needs {
			if r.Asked || r.Mine || r.At == "me" {
				n++
			}
		}
	}
	return n
}

// todoTell takes the count again: the menu drawn again and the icon's dot put on or off as it
// changed.
func (u *ui) todoTell() {
	n := u.todoCount()
	u.todo.Lock()
	was := u.todo.n
	u.todo.n = n
	base, tmpl := u.todo.base, u.todo.tmpl
	on := n > 0
	icon := base != nil && u.todo.dotted != on
	if icon {
		u.todo.dotted = on
	}
	u.todo.Unlock()
	u.mu.Lock()
	t := u.tray
	u.mu.Unlock()
	if icon && t != nil {
		img := base
		if on {
			img = dotted(base, tmpl)
		}
		_ = t.SetIcon(img, tmpl)
	}
	if n != was {
		c, _ := loadConfig()
		u.drawMenu(c)
	}
}

// trayIconSet keeps the tray's icon as it was made (no dot): todoTell puts the dot on it.
func (u *ui) trayIconSet(icon []byte, tmpl bool) {
	u.todo.Lock()
	u.todo.base, u.todo.tmpl, u.todo.dotted = icon, tmpl, false
	u.todo.Unlock()
}

// dotted is icon (a PNG) with a dot at its top right, a ring cut out round it so that it stands
// apart from the mark: amber, or on a template (mono) opaque, the menu bar tinting it as the mark.
// icon as it is if it is no PNG.
func dotted(icon []byte, mono bool) []byte {
	src, err := png.Decode(bytes.NewReader(icon))
	if err != nil {
		return icon
	}
	b := src.Bounds()
	out := image.NewNRGBA(b)
	draw.Draw(out, b, src, b.Min, draw.Src)
	w := float64(b.Dx())
	r := w * 0.18   // the dot
	gap := w * 0.06 // the ring cut round it
	cx, cy := w-r-w*0.02, r+w*0.02
	ink := todoAmber
	if mono {
		ink = color.NRGBA{0, 0, 0, 255}
	}
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			px := out.NRGBAAt(b.Min.X+x, b.Min.Y+y)
			// Edges smoothed over a pixel: the dot's, then the ring's.
			dot := math.Max(0, math.Min(1, r-d+0.5))
			cut := math.Max(0, math.Min(1, r+gap-d+0.5))
			if cut == 0 {
				continue
			}
			a := float64(px.A) / 255 * (1 - cut)
			na := dot + a*(1-dot)
			if na == 0 {
				out.SetNRGBA(b.Min.X+x, b.Min.Y+y, color.NRGBA{})
				continue
			}
			mix := func(p, q uint8) uint8 { return uint8(math.Round((float64(q)*dot + float64(p)*a*(1-dot)) / na)) }
			out.SetNRGBA(b.Min.X+x, b.Min.Y+y, color.NRGBA{mix(px.R, ink.R), mix(px.G, ink.G), mix(px.B, ink.B), uint8(math.Round(na * 255))})
		}
	}
	var buf bytes.Buffer
	if png.Encode(&buf, out) != nil {
		return icon
	}
	return buf.Bytes()
}

// openInbox opens the standalone Inbox/Favorites window at the Inbox view.
func (u *ui) openInbox() {
	u.openHub("inbox")
}
