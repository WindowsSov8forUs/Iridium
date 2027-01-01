package icu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"

	"github.com/kumoSleeping/iridium/icu/uimark"
)

// A scrolled area is shown whole, in a picture of its own: what passes by as it scrolls is laid
// together, set in columns and marked S1, S2, … A mark there names a place in the content, in
// view or not: an action on one first scrolls the area till the place is in view, and finds it
// there by its picture.

const (
	maxViews   = 16               // views of one area looked through
	maxSurvey  = 25 * time.Second // and the time that takes
	longScroll = 8                // ticks from which a scroll may pass more than is seen
	sheetW     = 1600
	sheetH     = 1600
	maxSheets  = 3
	leastScale = 0.62 // text any smaller is not read
	sheetGap   = 14
	sheetHead  = 22
	reachSteps = 10
)

// Pages is the content of a scrolled area as far as it was seen, in pixels of the output
// picture of its window.
type pages struct {
	win     Window
	area    image.Rectangle // of the window's picture
	long    rows            // the content
	size    image.Point
	marks   []Mark  // in the content's own pixels
	at      int     // the content's row at the top of the area, as last seen
	perTick float64 // how far one tick moves it
	wheelAt Point   // where the wheel turned
	left    int     // parts there was no room for
}

var pageMark = regexp.MustCompile(`^#?[sS]\d+`)

// Picture is one of several a script answers with, before its last.
type Picture struct {
	Caption string `json:"caption"`
	Path    string `json:"path,omitempty"` // where Memory does not keep it
	Marked  []byte `json:"-"`
	Size    Size   `json:"size"`
	Marks   []Mark `json:"-"`
}

// Pictures are those of this invocation besides Frame, in the order they came to be.
func (e *Engine) Pictures() []Picture { return e.pictures }

type view struct {
	off int
	img *image.RGBA // the area alone
}

// roller turns the wheel over one area and tells how far it went.
type roller struct {
	e       *Engine
	in      Input
	disp    Display
	win     *Window
	bg      bool
	at      ResolvedTarget // where the wheel turns
	cur     *image.RGBA    // the window now, as the output picture has it
	area    image.Rectangle
	off     int // since the first view
	perTick float64
	method  string
	full    image.Image // cur as it was taken
}

func (r *roller) look(ctx context.Context) (*image.RGBA, error) {
	img, err := r.e.captureActive(ctx, r.disp, r.win, r.bg)
	if err != nil {
		return nil, err
	}
	r.full = img
	return ResizeMaxWidthFast(img, r.e.opts.MaxWidth), nil
}

// rest waits till the area stands still. ran is false when it never moved.
func (r *roller) rest(ctx context.Context) (ran bool, err error) {
	from, last := r.cur, r.cur
	start := time.Now()
	still := 0
	tick, dead := 50*time.Millisecond, 450*time.Millisecond
	if r.e.now {
		tick, dead = time.Millisecond, 3*time.Millisecond
	}
	area := r.area
	if area.Empty() {
		area = from.Rect
	}
	for {
		if err := sleepCtx(ctx, tick); err != nil {
			return ran, err
		}
		img, err := r.look(ctx)
		if err != nil {
			return ran, err
		}
		if r.e.order != nil {
			r.e.order.KeepOrder()
		}
		if differs(last, img, area) {
			ran, still = true, 0
		} else {
			still++
		}
		last, r.cur = img, img
		spent := time.Since(start)
		if ran && still >= 2 || !ran && spent > dead || spent > 1500*time.Millisecond {
			return ran, nil
		}
	}
}

// differs reports more than a caret's or a scroll bar's worth of change in area.
func differs(a, b *image.RGBA, area image.Rectangle) bool {
	area = area.Intersect(a.Rect).Intersect(b.Rect)
	n := 0
	for y := area.Min.Y; y < area.Max.Y; y += 2 {
		p, q := a.Pix[a.PixOffset(area.Min.X, y):], b.Pix[b.PixOffset(area.Min.X, y):]
		for i := 4; i < area.Dx()*4; i += 12 {
			if absInt(int(p[i])-int(q[i])) > pixelDeltaThresh {
				n++
			}
		}
	}
	return n*1000 > area.Dx()*area.Dy()/6*2
}

func (r *roller) send(ctx context.Context, ticks int) error {
	// A big step at once is cut short to a page by some apps (Gecko), so it goes in parts.
	const part = 3
	for left := ticks; left != 0; {
		n := min(max(left, -part), part)
		left -= n
		done := false
		if ds, ok := r.in.(DirectScroller); ok {
			m, ok, err := ds.ScrollNamed(r.at.Screen, 0, n)
			if err != nil {
				return err
			}
			if done = ok; ok && m != "" {
				r.method = m
			}
		}
		if !done {
			if err := r.in.Scroll(r.at.Screen, 0, n); err != nil {
				return err
			}
			r.method = inputMethodOf(r.in, "scroll")
		}
		if left != 0 && !r.e.now {
			if err := sleepCtx(ctx, 12*time.Millisecond); err != nil {
				return err
			}
		}
	}
	return nil
}

// turn scrolls by ticks (negative: down) and reports how far the content went, in pixels.
// known is false when it moved and how far cannot be told.
func (r *roller) turn(ctx context.Context, ticks int) (by int, known bool, err error) {
	prev := r.cur
	if err := r.send(ctx, ticks); err != nil {
		return 0, false, err
	}
	ran, err := r.rest(ctx)
	if err != nil || !ran {
		return 0, true, err
	}
	if r.area.Empty() {
		area, ok := scrolledArea(prev, r.cur, image.Pt(r.at.OutPt.X, r.at.OutPt.Y))
		if !ok {
			return 0, false, nil
		}
		r.area = area
	}
	guess := int(-float64(ticks) * r.perTick)
	a := align(rowsOf(prev, r.area), rowsOf(r.cur, r.area), guess)
	if !a.ok || a.at == 0 && a.share < 0.9 { // much of it changed, and only what never moves agrees
		return guess, false, nil
	}
	if a.at != 0 && absInt(ticks) > 0 && r.perTick == 0 {
		r.perTick = math.Abs(float64(a.at)) / math.Abs(float64(ticks))
	}
	r.off += a.at
	return a.at, true, nil
}

func (r *roller) view() view {
	return view{off: r.off, img: CropImage(r.cur, r.area)}
}

// ScrollPages scrolls the area at target and shows, in a picture of its own, all that passed.
// all looks through the whole of it, from its first row to its last, and leaves it where it was.
func (e *Engine) ScrollPages(ctx context.Context, target string, dy int, all bool) (StepResult, error) {
	st, res, disp, win, in, baseThumb, _, _, intercepted, err := e.approach(ctx, target, false, false)
	if err != nil {
		return StepResult{}, err
	}
	if intercepted != nil {
		return *intercepted, nil
	}
	defer in.Done()
	r := &roller{e: e, in: in, disp: disp, win: win, bg: win != nil, at: res}
	if r.cur, err = r.look(ctx); err != nil {
		return StepResult{}, err
	}
	first := r.cur
	views, note, err := r.run(ctx, dy, all)
	if err != nil {
		return StepResult{}, err
	}
	in.Done()
	act := buildTargetAction("scroll", target, res, nil)
	out, err := e.waitAndCommit(ctx, disp, win, win != nil, st, before{thumb: baseThumb}, act, r.method)
	if err != nil {
		return out, err
	}
	if len(views) > 0 && r.area.Dy() > 0 {
		lo, hi := span(views)
		// Two pictures one has seen anyway need no third.
		if all || hi-lo > 2*r.area.Dy() {
			p := e.layOut(ctx, r, views, res.OutPt)
			at := align(p.long, rowsOf(r.cur, r.area), r.off-lo)
			if at.ok {
				p.at = at.at
			}
			p.win = *win0(win, disp)
			e.setPages(p)
			if p.left > 0 {
				note += fmt.Sprintf("; its last %d parts are not pictured, scroll on for them", p.left)
			}
			note = strings.TrimSpace(fmt.Sprintf("the scrolled content is pictured by itself, marks S1-S%d%s", len(p.marks), note))
		}
	}
	if all {
		moved := differs(first, r.cur, r.area)
		out.Changed = &moved
	}
	out.Note = note
	if d, ok := in.(Doubter); ok && r.method == "x11_sendevent" {
		addNote(&out.Note, d.Unheard())
	}
	return out, nil
}

func win0(w *Window, d Display) *Window {
	if w != nil {
		return w
	}
	return &Window{OriginX: d.OriginX, OriginY: d.OriginY}
}

func span(vs []view) (lo, hi int) {
	lo, hi = math.MaxInt, math.MinInt
	for _, v := range vs {
		lo, hi = min(lo, v.off), max(hi, v.off+v.img.Rect.Dy())
	}
	return lo, hi
}

func (r *roller) run(ctx context.Context, dy int, all bool) (views []view, note string, err error) {
	start := time.Now()
	dir := -1
	if dy > 0 {
		dir = 1
	}
	left := absInt(dy)
	// The first turns are small: they tell where the area is and how far a tick goes.
	const feel = 3
	if all {
		n, known, err := r.turn(ctx, -feel)
		if err != nil {
			return nil, "", err
		}
		if n == 0 && r.area.Empty() {
			if n, known, err = r.turn(ctx, feel); err != nil {
				return nil, "", err
			}
		}
		if r.area.Empty() {
			return nil, "nothing scrolls there", nil
		}
		if !known {
			return nil, "what moved there is no content that scrolls", nil
		}
		origin := rowsOf(r.cur, r.area)
		back := r.off // from where it was
		// Up to its first row; how far is found again in the content.
		for i := 0; i < maxViews*2; i++ {
			prev := r.cur
			if err := r.send(ctx, max(int(3*float64(r.area.Dy())/max(r.perTick, 1)), feel)); err != nil {
				return nil, "", err
			}
			if ran, err := r.rest(ctx); err != nil {
				return nil, "", err
			} else if !ran || !differs(prev, r.cur, r.area) {
				break
			}
		}
		r.off = 0
		views = []view{r.view()}
		end, err := r.down(ctx, start, -1, -1, &views)
		if err != nil {
			return nil, "", err
		}
		if !end {
			note = "; there is more below"
		}
		// Back to where the person or the page had it.
		lo, hi := span(views)
		long := stack(views, lo, hi, r.area.Dx())
		if a := align(rowsOf(long, long.Rect), origin, r.off); a.ok {
			want := a.at + lo - back
			if err := r.to(ctx, want); err != nil {
				return nil, "", err
			}
			// A tick may be too long a step to be back at the very top.
			if want-lo < max(int(r.perTick/2), 4) && r.off > lo {
				if err := r.rush(ctx, 2); err != nil {
					return nil, "", err
				}
				r.off = lo
			}
		} else {
			note += "; it is at its end now"
		}
		return views, note, nil
	}

	for left > 0 && r.area.Empty() {
		before := r.cur
		n := min(left, feel)
		by, known, err := r.turn(ctx, dir*n)
		if err != nil {
			return nil, "", err
		}
		left -= n
		if r.area.Empty() {
			if by == 0 && known {
				return nil, "", nil // at its end, or nothing scrolls
			}
			continue
		}
		views = append(views, view{off: 0, img: CropImage(before, r.area)}, r.view())
	}
	if left > 0 {
		if _, err := r.down(ctx, start, dir, left, &views); err != nil {
			return nil, "", err
		}
	}
	return views, "", nil
}

// down scrolls on in dir, view by view, till ticks are used up (negative: to the end).
// end is false when there is more.
func (r *roller) down(ctx context.Context, start time.Time, dir, ticks int, views *[]view) (end bool, err error) {
	for ticks != 0 {
		if len(*views) >= maxViews || time.Since(start) > maxSurvey {
			if ticks > 0 { // asked to go on: the rest at once
				return false, r.rush(ctx, dir*ticks)
			}
			return false, nil
		}
		n := max(int(0.72*float64(r.area.Dy())/max(r.perTick, 1)), 1)
		if ticks > 0 {
			n = min(n, ticks)
		}
		by, known, err := r.turn(ctx, dir*n)
		if err != nil {
			return false, err
		}
		if known && by == 0 {
			return true, nil
		}
		if !known {
			// Content that made itself anew: it is laid on whole.
			r.off -= dir * r.area.Dy()
		}
		*views = append(*views, r.view())
		if ticks > 0 {
			ticks -= n
		}
	}
	return false, nil
}

func (r *roller) rush(ctx context.Context, ticks int) error {
	if err := r.send(ctx, ticks); err != nil {
		return err
	}
	_, err := r.rest(ctx)
	return err
}

// to brings the content's offset to off, by what the turns before told of a tick.
func (r *roller) to(ctx context.Context, off int) error {
	for range 6 {
		n := int(math.Round(float64(r.off-off) / max(r.perTick, 1)))
		if n == 0 {
			return nil
		}
		lim := max(int(0.72*float64(r.area.Dy())/max(r.perTick, 1)), 1)
		if absInt(n) > lim {
			// Far: at once, and the way told by the count alone.
			if err := r.send(ctx, n); err != nil {
				return err
			}
			if _, err := r.rest(ctx); err != nil {
				return err
			}
			r.off -= int(float64(n) * r.perTick)
			continue
		}
		by, known, err := r.turn(ctx, n)
		if err != nil {
			return err
		}
		if !known || by == 0 {
			return nil
		}
	}
	return nil
}

// stack lays the views over each other into the one content they are of.
func stack(views []view, lo, hi, w int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, hi-lo))
	done := make([]bool, hi-lo)
	// Topmost first: what sticks to the top lies over rows the view above shows clear.
	views = slices.Clone(views)
	slices.SortStableFunc(views, func(a, b view) int { return a.off - b.off })
	for _, v := range views {
		h := v.img.Rect.Dy()
		for y := range h {
			if o := v.off - lo + y; !done[o] {
				done[o] = true
				copy(out.Pix[o*out.Stride:][:w*4], v.img.Pix[y*v.img.Stride:][:w*4])
			}
		}
	}
	return out
}

// layOut sets the content in columns, over as many pictures as it is still read in.
func (e *Engine) layOut(_ context.Context, r *roller, views []view, wheelAt Point) *pages {
	lo, hi := span(views)
	long := stack(views, lo, hi, r.area.Dx())
	p := &pages{area: r.area, long: rowsOf(long, long.Rect), size: long.Rect.Size(), perTick: r.perTick, at: r.off - lo, wheelAt: wheelAt}

	// Margins without anything take no room.
	x0, x1 := inked(long)
	w := x1 - x0
	const room = float64(sheetH - sheetHead - sheetGap)
	scale, cols := 0.0, 1
	for sheets := 1; sheets <= maxSheets && scale == 0; sheets++ {
		for n := 1; n <= 5; n++ {
			widest := min(1, float64((sheetW-sheetGap*(n+1))/n)/float64(w))
			// A cut before a line of text costs a column up to a sixth.
			s := min(widest, room*float64(n*sheets)/float64(p.size.Y)*0.9)
			if p.size.Y < int(room/widest) {
				s = widest
			}
			if s >= leastScale && s > scale {
				scale, cols = s, n
			}
		}
	}
	if scale == 0 { // more than the pictures hold: their marks still do, the way there is told
		scale = min(1, float64(sheetW-2*sheetGap)/float64(w))
		scale = min(scale, max(leastScale, room*maxSheets/float64(p.size.Y)))
	}
	colH := int(float64(sheetH-sheetHead-sheetGap) / scale)

	var cuts []image.Rectangle // of the content, one a column
	for y := 0; y < p.size.Y; {
		end := y + colH
		if end >= p.size.Y {
			end = p.size.Y
		} else {
			end = blankNear(p.long, end, colH/6)
		}
		cuts = append(cuts, image.Rect(x0, y, x1, end))
		y = end
	}
	total := len(cuts)
	for s := 0; s < maxSheets && s*cols < total; s++ {
		part := cuts[s*cols : min((s+1)*cols, total)]
		e.pictures = append(e.pictures, e.sheet(p, long, part, scale, s*cols, total))
	}
	p.left = max(0, total-maxSheets*cols)
	return p
}

// inked is the span of columns with anything on them, with a margin.
func inked(img *image.RGBA) (x0, x1 int) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	x0, x1 = w, 0
	for y := 0; y < h; y += 2 {
		row := img.Pix[y*img.Stride:][:w*4]
		first := int(luma(row[0], row[1], row[2]))
		for x := 0; x < w; x += 2 {
			if absInt(int(luma(row[x*4], row[x*4+1], row[x*4+2]))-first) > pixelDeltaThresh {
				x0, x1 = min(x0, x), max(x1, x)
			}
		}
	}
	if x0 >= x1 {
		return 0, w
	}
	return max(0, x0-12), min(w, x1+12)
}

// blankNear is a row without ink at most back before y, so that no line of text is cut.
func blankNear(r rows, y, back int) int {
	for c := y; c > max(y-back, 1); c-- {
		if !r.ink[c] && !r.ink[c-1] {
			return c
		}
	}
	return y
}

var (
	sheetInk   = color.RGBA{14, 22, 38, 255}
	sheetTints = [2]color.RGBA{Zones[4].Color, Zones[0].Color}
)

func (e *Engine) sheet(p *pages, long *image.RGBA, cuts []image.Rectangle, scale float64, from, total int) Picture {
	px := func(v int) int { return int(math.Round(float64(v) * scale)) }
	colW, h := px(cuts[0].Dx()), 0
	for _, c := range cuts {
		h = max(h, px(c.Dy()))
	}
	dst := image.NewRGBA(image.Rect(0, 0, sheetGap+len(cuts)*(colW+sheetGap), sheetHead+h+sheetGap))
	draw.Draw(dst, dst.Rect, image.NewUniform(sheetInk), image.Point{}, draw.Src)
	var shown []Mark
	for i, c := range cuts {
		at := image.Pt(sheetGap+i*(colW+sheetGap), sheetHead)
		tile := image.NewRGBA(image.Rect(0, 0, colW, px(c.Dy())))
		xdraw.CatmullRom.Scale(tile, tile.Rect, long, c, draw.Src, nil)
		tint := ZoneSpec{Name: "S", Color: sheetTints[(from+i)%2]}
		var zm []ZonedMark
		for _, r := range uimark.Detect(tile, 100000) {
			id := len(p.marks) + 1
			label := fmt.Sprintf("S%d", id)
			zm = append(zm, ZonedMark{Zone: tint, Label: label, Rect: r})
			inv := func(q image.Point) image.Point {
				return image.Pt(c.Min.X+int(float64(q.X)/scale), c.Min.Y+int(float64(q.Y)/scale))
			}
			box := image.Rectangle{Min: inv(r.Min), Max: inv(r.Max)}
			mid := box.Min.Add(box.Size().Div(2))
			p.marks = append(p.marks, Mark{ID: id, Zone: "S", Label: label, Box: rectFromImage(box), Center: Point{mid.X, mid.Y}, RawBox: rectFromImage(box)})
			o := r.Add(at)
			om := o.Min.Add(o.Size().Div(2))
			shown = append(shown, Mark{ID: id, Zone: "S", Label: label, Box: rectFromImage(o), Center: Point{om.X, om.Y}})
		}
		overlayMarks(tile, zm)
		draw.Draw(dst, tile.Rect.Add(at), tile, image.Point{}, draw.Src)
		drawTag(dst, image.Pt(at.X, 4), fmt.Sprintf("%d/%d", from+i+1, total), tint.Color)
	}
	caption := "the scrolled content"
	switch n := len(cuts); {
	case n > 1:
		caption += fmt.Sprintf(", parts %d-%d of %d, read down each column", from+1, from+n, total)
	case total > 1:
		caption += fmt.Sprintf(", part %d of %d", from+1, total)
	}
	pic := Picture{
		Caption: caption,
		Size:    Size{W: dst.Rect.Dx(), H: dst.Rect.Dy()}, Marks: shown,
	}
	e.encoded(&pic, dst)
	return pic
}

// encoded writes img into pic, or into a file of the session where nothing is kept in memory.
func (e *Engine) encoded(pic *Picture, img *image.RGBA) {
	if e.opts.Memory != nil {
		var b bytes.Buffer
		if encodeImage(&b, img, e.opts.Format, e.opts.Quality) == nil {
			pic.Marked = b.Bytes()
		}
		return
	}
	seq := 0
	if e.lastState != nil {
		seq = e.lastState.Seq
	}
	// Named like the numbered frames, so that it goes when they do.
	path := filepath.Join(e.opts.SessionDir, fmt.Sprintf("%04d-marked.%d.%s", seq, len(e.pictures)+1, e.opts.Format))
	if EncodeImage(img, path, e.opts.Format, e.opts.Quality) == nil {
		pic.Path = path
	}
}

// commitQuiet makes img the session's current picture without encoding it, and leaves the
// marks of the script's own picture as they are.
func (e *Engine) commitQuiet(disp Display, win *Window, img image.Image, st *FrameState) (StepResult, error) {
	skip := e.skipEncode
	e.skipEncode = true
	defer func() { e.skipEncode = skip }()
	return e.commitFrame(disp, win, win != nil, img, image.Rectangle{}, "", st, &ActionRecord{Op: "scroll"}, "", nil, "scrolled", false, "", 0)
}

func (e *Engine) setPages(p *pages) {
	e.pages = p
	if e.opts.Memory != nil {
		e.opts.Memory.pages = p
	}
}

func (e *Engine) lastPages() *pages {
	if e.pages == nil && e.opts.Memory != nil {
		e.pages = e.opts.Memory.pages
	}
	return e.pages
}

var errNoPages = errors.New("no picture of scrolled content yet; scroll ZONE --all makes one")

// reach scrolls the area till the place target names in its content is in view, and returns
// where that is in the window's picture. The session's frame is then of the window as it is now.
func (e *Engine) reach(ctx context.Context, target string) (Point, error) {
	p := e.lastPages()
	if p == nil {
		return Point{}, errNoPages
	}
	whole := &FrameState{OutSize: Size{W: p.size.X, H: p.size.Y}, CropPx: Rect{X2: p.size.X, Y2: p.size.Y}, Marks: p.marks,
		Display: Display{LogicalW: float64(p.size.X), LogicalH: float64(p.size.Y), PixelW: p.size.X, PixelH: p.size.Y, Scale: 1}}
	res, err := ResolveTarget(whole, target, nil)
	if err != nil {
		return Point{}, err
	}
	want := res.OutPt

	st, err := e.loadState()
	if err != nil {
		return Point{}, err
	}
	disp, win, err := e.resolveContextSpace(ctx, st)
	if err != nil {
		return Point{}, err
	}
	if (win == nil) != (p.win.ID == 0) || win != nil && (win.ID != p.win.ID || win.PID != p.win.PID) {
		return Point{}, fmt.Errorf("%s is of another window than the one last shot", target)
	}
	r := &roller{e: e, disp: disp, win: win, bg: win != nil, area: p.area, perTick: p.perTick}
	if r.cur, err = r.look(ctx); err != nil {
		return Point{}, err
	}
	if !p.area.In(r.cur.Rect) {
		return Point{}, fmt.Errorf("the window's size changed; scroll ZONE --all again")
	}
	defer func() {
		if r.in != nil {
			r.in.Done()
		}
	}()
	h := p.area.Dy()
	stuck := 0
	for range reachSteps {
		now := rowsOf(r.cur, p.area)
		if y, ok := p.placeIn(now, want); ok && y >= min(10, h/8) && y < h-min(10, h/8) || ok && stuck > 0 {
			out := Point{X: p.area.Min.X + want.X, Y: p.area.Min.Y + y}
			_, err := e.commitQuiet(disp, win, r.full, st)
			return out, err
		}
		a := align(p.long, now, p.at)
		if a.ok {
			p.at = a.at
		} else if stuck > 0 {
			break
		}
		if stuck > 1 {
			break
		}
		if r.in == nil {
			if st == nil {
				return Point{}, errNoPages
			}
			r.at = fromOutPoint(st, p.wheelAt)
			if r.in, err = e.inputFor(st, win, &r.at.Screen); err != nil {
				return Point{}, err
			}
			if err := r.in.Move(r.at.Screen); err != nil {
				return Point{}, err
			}
			e.showPointer(r.at.Screen, false)
		}
		ticks := int(math.Round(float64(p.at-(want.Y-h/2)) / max(p.perTick, 1)))
		if ticks == 0 {
			break
		}
		if err := r.send(ctx, ticks); err != nil {
			return Point{}, err
		}
		ran, err := r.rest(ctx)
		if err != nil {
			return Point{}, err
		}
		if !ran {
			stuck++
		}
		p.at -= int(float64(ticks) * p.perTick)
	}
	return Point{}, fmt.Errorf("%s was not found by scrolling: its content has changed; scroll ZONE --all shows it as it is now", target)
}

// placeIn finds a point of the content in the view, by the rows around it, and makes sure that
// its line is the one pictured.
func (p *pages) placeIn(now rows, want Point) (int, bool) {
	const around = 48
	from, to := max(0, want.Y-around), min(p.long.len(), want.Y+around)
	band := p.long.part(from, to)
	ink := 0
	for _, i := range band.ink {
		if i {
			ink++
		}
	}
	whole := align(p.long, now, p.at)
	at := want.Y - whole.at
	allowed := 0.3
	if ink >= alignMinRows && (!whole.ok || whole.share < 0.85) {
		// Part of the content is another now: the lines around tell. Rows of a list look alike,
		// so without the rest of the view to go by the line itself has to agree closely.
		a := alignIn(now, band, from-whole.at, -band.len()/2, now.len()-band.len()/2)
		if !a.ok {
			return 0, false
		}
		if y := a.at + want.Y - from; !whole.ok || absInt(y-at) > 6 {
			at, allowed = y, 0.06
		}
	} else if !whole.ok {
		return 0, false
	}
	if at < 0 || at >= now.len() {
		return 0, false
	}
	w := float64(max(p.size.X, 1))
	if d, ok := lineDiff(p.long, now, want.Y, at, float64(want.X)/w, 60/w); ok && d > allowed {
		return 0, false
	}
	return at, true
}
