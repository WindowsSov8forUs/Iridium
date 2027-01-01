package icu

import (
	"bytes"
	"cmp"
	"image"
	"image/draw"
	"math"
	"slices"
)

const (
	// Template half-size in downsampled (1x logical) pixels: 48x24px captures the target
	// widget plus a small slice of adjacent context so repeated icons stay distinguishable.
	trackHalfW = 24
	trackHalfH = 12
	// And at most so many times that, where the target itself is flat.
	trackMaxGrow = 6

	// Search window around original position in downsampled pixels (generous vertical
	// corridor for scrolling chat/lists, tighter horizontal corridor).
	trackSearchX = 90
	trackSearchY = 360

	trackMinStdDev   = 8.0  // Skip tracking on flat/blank regions (e.g. empty canvas or whitespace).
	trackSameThresh  = 0.94 // A place scoring so much looks the same.
	trackMatchThresh = 0.84 // And so much, alike.
	trackProxWeight  = 0.05 // Mild distance bonus preferring the nearest match among near-ties.
	trackOff         = 48   // Gray levels off the fitted patch that make a pixel another one,
	trackOffMost     = 3    // and so many such pixels are allowed to the same thing.
	trackLead        = 0.03 // A changed place is still the one when nothing comes this close to it.
	trackPlaces      = 16   // The most places alike that are looked at.
	trackEdge        = 32   // A step in the gray between neighbours that makes an outline.
	trackFaint       = 4    // A difference in the gray that still says something was drawn there.
	trackRim         = 3    // The rim of a changed patch, where a highlight draws its own edge.
)

// TrackResult describes whether a target stayed put, shifted (scrolled), or disappeared.
type TrackResult struct {
	Found   bool
	Skipped bool // True if template was too flat/small to track reliably.
	Shifted bool
	NewPx   Point
	DeltaPx Point
	Score   float64
}

// TrackTarget locates the visual template around origPx from prevImg inside curImg.
// Both images are raw-resolution captures of the same display/window; internally it
// downsamples high-DPI frames (step=2 for Retina/4K) so coarse-to-fine search finishes
// in a few ms in pure Go.
//
// Looking alike is not enough: rows of a list differ by a digit. The target is where it was,
// or at one other place, only when the pixels there are the same; a place changed a little is
// taken only when it is the one it was and nothing else comes close (a caret, a spinner).
func TrackTarget(prevImg, curImg image.Image, origPx Point) TrackResult {
	if prevImg == nil || curImg == nil {
		return TrackResult{Found: true, Skipped: true, NewPx: origPx}
	}
	pb, cb := prevImg.Bounds(), curImg.Bounds()
	if pb.Dx() <= 0 || pb.Dy() <= 0 || cb.Dx() <= 0 || cb.Dy() <= 0 {
		return TrackResult{Found: true, Skipped: true, NewPx: origPx}
	}
	// If image dimensions changed drastically (e.g. window resized), skip pixel tracking.
	if absInt(pb.Dx()-cb.Dx()) > max(32, pb.Dx()/8) || absInt(pb.Dy()-cb.Dy()) > max(32, pb.Dy()/8) {
		return TrackResult{Found: true, Skipped: true, NewPx: origPx}
	}

	step := 1
	if max(pb.Dx(), pb.Dy()) > 1920 {
		step = 2
	}

	prevG := toGrayPlane(prevImg, step)
	curG := toGrayPlane(curImg, step)

	ox := (origPx.X - pb.Min.X) / step
	oy := (origPx.Y - pb.Min.Y) / step

	// The usual case: not a pixel changed where the target could be.
	if reach := trackSearchY + trackMaxGrow*trackHalfH; prevG.w == curG.w && prevG.h == curG.h {
		top, bottom := max(0, oy-reach)*prevG.w, min(prevG.h, oy+reach)*prevG.w
		if top < bottom && bytes.Equal(prevG.pix[top:bottom], curG.pix[top:bottom]) {
			return TrackResult{Found: true, NewPx: origPx, Score: 1}
		}
	}

	// Clamp template inside prevG. A flat target (a blank field, a plain button) says nothing by
	// itself: it is known by what is around it, so the template grows till something is in it.
	var t patch
	var x1, y1 int
	for grow := 1; ; grow++ {
		x1, y1 = max(0, ox-trackHalfW*grow), max(0, oy-trackHalfH*grow)
		tw, th := min(prevG.w, ox+trackHalfW*grow)-x1, min(prevG.h, oy+trackHalfH*grow)-y1
		if tw < 12 || th < 8 || tw > curG.w || th > curG.h {
			return TrackResult{Found: true, Skipped: true, NewPx: origPx}
		}
		if t = cut(prevG, x1, y1, tw, th); t.std >= trackMinStdDev {
			break
		}
		if grow == trackMaxGrow { // a canvas: nothing near to tell a move by
			return TrackResult{Found: true, Skipped: true, NewPx: origPx}
		}
	}
	// A twin in the picture the target is from (the same button on every row, the same word on
	// every section) is told apart by what is beside it: the template widens till it is the only
	// one, without the scroll bar a row ends in.
	twinned := t.twinned(prevG, x1, y1)
	top, bottom := max(0, min(y1, oy-2*trackHalfH)), min(prevG.h, max(y1+t.h, oy+2*trackHalfH))
	for reach, more := 2*trackHalfW, twinned; more; reach *= 2 {
		left, right := max(0, ox-reach), min(prevG.w, ox+reach)
		if right == prevG.w && ox < right-2*trackHalfW {
			right -= trackHalfW
		}
		if right-left > curG.w || bottom-top > curG.h {
			break
		}
		x1, y1 = left, top
		t = cut(prevG, x1, y1, right-left, bottom-top)
		more = reach < prevG.w && t.twinned(prevG, x1, y1)
	}

	// Fast path (<0.1ms): check exact original position first.
	if x1+t.w <= curG.w && y1+t.h <= curG.h {
		if score := t.score(curG, x1, y1); score >= trackSameThresh && !t.differs(curG, x1, y1) {
			return TrackResult{Found: true, NewPx: origPx, Score: round2(score)}
		}
	}

	coarse := downsample2x(curG)
	alike := places(curG, coarse, t, t.halved(downsample2x(prevG), x1, y1), x1, y1)
	var same []trackCand
	for _, c := range alike {
		if !t.differs(curG, c.x, c.y) {
			same = append(same, c)
		}
	}
	var best trackCand
	switch {
	case len(same) == 1:
		best = same[0]
	case len(same) == 0 && !twinned && len(alike) > 0 && !t.apart(alike[0], x1, y1) &&
		(len(alike) == 1 || alike[1].score < alike[0].score-trackLead):
		best = alike[0]
	default:
		score := 0.0
		if len(alike) > 0 {
			score = alike[0].score
		}
		return TrackResult{Found: false, NewPx: origPx, Score: round2(score)}
	}

	dx := (best.x - x1) * step
	dy := (best.y - y1) * step
	newPx := Point{
		X: min(max(origPx.X+dx, cb.Min.X), cb.Max.X-1),
		Y: min(max(origPx.Y+dy, cb.Min.Y), cb.Max.Y-1),
	}
	shifted := absInt(dx) >= 3 || absInt(dy) >= 3
	return TrackResult{
		Found:   true,
		Shifted: shifted,
		NewPx:   newPx,
		DeltaPx: Point{X: dx, Y: dy},
		Score:   round2(best.score),
	}
}

// evened makes a and b as large as each other: a picture reaching past its window, where a menu
// does, shares its top left with one that does not.
func evened(a, b image.Image) (image.Image, image.Image) {
	sa, sb := a.Bounds().Size(), b.Bounds().Size()
	if sa == sb {
		return a, b
	}
	all := image.Rect(0, 0, max(sa.X, sb.X), max(sa.Y, sb.Y))
	pad := func(img image.Image) image.Image {
		out := image.NewRGBA(all)
		draw.Draw(out, all, img, img.Bounds().Min, draw.Src)
		return out
	}
	return pad(a), pad(b)
}

// sameAround reports that what seen had at pt is what cur has there. A highlight or a selection
// keeps the outlines of what it shows; another thing does not. Nor does a panel laid over it,
// which may be as blank at pt as the ground was: a change all round pt with mostly other
// outlines in it.
func sameAround(seen, cur image.Image, pt Point) bool {
	step := 1
	if max(seen.Bounds().Dx(), seen.Bounds().Dy()) > 1920 {
		step = 2
	}
	a, b := toGrayPlane(seen, step), toGrayPlane(cur, step)
	at := image.Pt(pt.X/step, pt.Y/step)
	all := image.Rect(0, 0, min(a.w, b.w), min(a.h, b.h))
	if !at.In(all) {
		return false
	}
	// Less high than the template: the edges of a low button are not what is in it.
	near := image.Rect(-trackHalfW, -trackHalfH+2, trackHalfW, trackHalfH-2).Add(at)
	if other, _ := outlines(a, b, near.Intersect(all)); other > trackOffMost {
		return false
	}
	for _, r := range changedRound(a, b, all, at) {
		if other, kept := outlines(a, b, r.Inset(trackRim)); other > trackOffMost && 2*other > kept {
			return false
		}
	}
	return true
}

// outlines counts the outline pixels of r that one of a and b alone has, and those both have.
// Others no more than a few pixels wide or high, as a caret or an underline are, are none.
func outlines(a, b grayPlane, r image.Rectangle) (other, kept int) {
	var off image.Rectangle
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p, q := a.edge(x, y), b.edge(x, y)
			switch {
			case p && !b.edgeBy(x, y) || q && !a.edgeBy(x, y):
				off = off.Union(image.Rect(x, y, x+1, y+1))
				other++
			case p || q:
				kept++
			}
		}
	}
	if off.Dx() <= 3 || off.Dy() <= 3 {
		other = 0
	}
	return other, kept
}

// edge reports an outline at (x, y): a step in the gray to the right or below.
func (g grayPlane) edge(x, y int) bool {
	v := int(g.pix[y*g.w+x])
	return x+1 < g.w && absInt(int(g.pix[y*g.w+x+1])-v) > trackEdge ||
		y+1 < g.h && absInt(int(g.pix[(y+1)*g.w+x])-v) > trackEdge
}

// edgeBy reports an outline at (x, y) or next to it.
func (g grayPlane) edgeBy(x, y int) bool {
	for ny := max(0, y-1); ny <= min(g.h-1, y+1); ny++ {
		for nx := max(0, x-1); nx <= min(g.w-1, x+1); nx++ {
			if g.edge(nx, ny) {
				return true
			}
		}
	}
	return false
}

// changedRound is the bounds of the patches where a and b differ, within all, that lie all round
// at: left of it, right, above and below.
func changedRound(a, b grayPlane, all image.Rectangle, at image.Point) []image.Rectangle {
	w, h := all.Dx(), all.Dy()
	done := make([]bool, w*h)
	differs := func(x, y int) bool {
		return absInt(int(b.pix[y*b.w+x])-int(a.pix[y*a.w+x])) > trackFaint
	}
	var out []image.Rectangle
	var stack []image.Point
	for i := range done {
		from := image.Pt(i%w, i/w)
		if done[i] || !differs(from.X, from.Y) {
			continue
		}
		done[i] = true
		stack = append(stack[:0], from)
		box := image.Rectangle{Min: from, Max: from}
		var left, right, up, down bool
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			box.Min.X, box.Min.Y = min(box.Min.X, p.X), min(box.Min.Y, p.Y)
			box.Max.X, box.Max.Y = max(box.Max.X, p.X+1), max(box.Max.Y, p.Y+1)
			if p.Y == at.Y {
				left, right = left || p.X <= at.X, right || p.X >= at.X
			}
			if p.X == at.X {
				up, down = up || p.Y <= at.Y, down || p.Y >= at.Y
			}
			for y := max(0, p.Y-1); y <= min(h-1, p.Y+1); y++ {
				for x := max(0, p.X-1); x <= min(w-1, p.X+1); x++ {
					if !done[y*w+x] && differs(x, y) {
						done[y*w+x] = true
						stack = append(stack, image.Pt(x, y))
					}
				}
			}
		}
		if left && right && up && down {
			out = append(out, box)
		}
	}
	return out
}

// patch is a piece of a gray plane, with what NCC needs of it.
type patch struct {
	pix       []byte
	w, h      int
	mean, std float64
}

func cut(g grayPlane, x, y, w, h int) patch {
	pix := extractPatch(g, x, y, w, h)
	mean, variance := patchStats(pix)
	return patch{pix, w, h, mean, math.Sqrt(variance)}
}

// halved is p, cut at (x, y), in the plane of half the size.
func (p patch) halved(coarse grayPlane, x, y int) patch {
	w, h := min(max(4, p.w/2), coarse.w-x/2), min(max(4, p.h/2), coarse.h-y/2)
	return cut(coarse, x/2, y/2, w, h)
}

func (p patch) score(g grayPlane, x, y int) float64 {
	return patchNCC(p.pix, p.mean, p.std, g, x, y, p.w, p.h)
}

// apart says that c is another place than the one at (x, y), not the same a few pixels off.
func (p patch) apart(c trackCand, x, y int) bool {
	return absInt(c.x-x) > p.w/2 || absInt(c.y-y) > p.h/2
}

// twinned says that another place of g, as far off as the target is looked for, holds the same
// thing p does at (x, y).
func (p patch) twinned(g grayPlane, x, y int) bool {
	lo, hi := 0, 0
	for i, v := range p.pix {
		if v < p.pix[lo] {
			lo = i
		}
		if v > p.pix[hi] {
			hi = i
		}
	}
	for cy := max(0, y-trackSearchY); cy <= min(g.h-p.h, y+trackSearchY); cy++ {
		for cx := max(0, x-trackSearchX); cx <= min(g.w-p.w, x+trackSearchX); cx++ {
			if p.apart(trackCand{x: cx, y: cy}, x, y) && p.twin(g, cx, cy, lo, hi) {
				return true
			}
		}
	}
	return false
}

// twin is differs the quick way, for every place of a plane: the ground and the light are taken
// from where p is darkest (lo) and lightest (hi), and most places are out at once.
func (p patch) twin(g grayPlane, x, y, lo, hi int) bool {
	dark := float64(g.pix[(y+lo/p.w)*g.w+x+lo%p.w])
	light := float64(g.pix[(y+hi/p.w)*g.w+x+hi%p.w])
	a := (light - dark) / float64(int(p.pix[hi])-int(p.pix[lo]))
	if !(a >= 0.25 && a <= 4) {
		return false
	}
	b := dark - a*float64(p.pix[lo])
	off := 0
	for row := range p.h {
		line := g.pix[(y+row)*g.w+x:]
		for col, v := range p.pix[row*p.w : (row+1)*p.w] {
			if math.Abs(float64(line[col])-a*float64(v)-b) > trackOff {
				if off++; off > trackOffMost {
					return false
				}
			}
		}
	}
	return true
}

// differs says that g at (x, y) holds another thing than p, and not the same one lit otherwise:
// with the ground and the light fitted (g ≈ a·p + b), pixels are still far off, as those of a
// changed digit are.
func (p patch) differs(g grayPlane, x, y int) bool {
	var sum, cross float64
	for row := range p.h {
		line := g.pix[(y+row)*g.w+x:]
		for col := range p.w {
			c := float64(line[col])
			sum += c
			cross += c * float64(p.pix[row*p.w+col])
		}
	}
	n := float64(len(p.pix))
	mean := sum / n
	a := (cross/n - p.mean*mean) / (p.std * p.std)
	b := mean - a*p.mean
	off := 0
	for row := range p.h {
		line := g.pix[(y+row)*g.w+x:]
		for col := range p.w {
			if math.Abs(float64(line[col])-a*float64(p.pix[row*p.w+col])-b) > trackOff {
				if off++; off > trackOffMost {
					return true
				}
			}
		}
	}
	return false
}

// trackCand is a place in a plane, by its top left corner, and how alike it looks.
type trackCand struct {
	x, y  int
	score float64
}

// places are those of g near (x, y) that look like t, one for each, the likeliest first: a
// coarse pass on the planes of half the size, then the best of it pixel by pixel.
func places(g, coarse grayPlane, t, half patch, x, y int) []trackCand {
	minX, maxX := max(0, x-trackSearchX), min(g.w-t.w, x+trackSearchX)
	minY, maxY := max(0, y-trackSearchY), min(g.h-t.h, y+trackSearchY)
	if minX > maxX || minY > maxY {
		return nil
	}
	far := math.Hypot(trackSearchX, trackSearchY)
	near := func(c trackCand) float64 {
		return c.score - trackProxWeight*math.Hypot(float64(c.x-x), float64(c.y-y))/far
	}
	// keep adds c to list, which holds one place each, the likeliest first.
	keep := func(list []trackCand, c trackCand) []trackCand {
		for i, o := range list {
			if !t.apart(c, o.x, o.y) {
				if near(c) <= near(o) {
					return list
				}
				list = slices.Delete(list, i, i+1)
				break
			}
		}
		i, _ := slices.BinarySearchFunc(list, c, func(a, b trackCand) int { return cmp.Compare(near(b), near(a)) })
		list = slices.Insert(list, i, c)
		return list[:min(len(list), trackPlaces)]
	}

	peaks := []trackCand{{x: x, y: y}}
	// Every point of the coarse plane: thin strokes no longer match a pixel off.
	if half.std >= 3.0 && half.w >= 4 && half.h >= 3 {
		var coarsePeaks []trackCand
		for cy := max(0, minY/2); cy <= min(coarse.h-half.h, maxY/2); cy++ {
			for cx := max(0, minX/2); cx <= min(coarse.w-half.w, maxX/2); cx++ {
				if s := half.score(coarse, cx, cy); s >= 0.45 {
					coarsePeaks = keep(coarsePeaks, trackCand{cx * 2, cy * 2, s})
				}
			}
		}
		peaks = append(peaks, coarsePeaks...)
	}
	var out []trackCand
	for _, c := range peaks {
		best, found := trackCand{}, false
		for cy := max(minY, c.y-2); cy <= min(maxY, c.y+2); cy++ {
			for cx := max(minX, c.x-2); cx <= min(maxX, c.x+2); cx++ {
				at := trackCand{cx, cy, t.score(g, cx, cy)}
				if at.score >= trackMatchThresh && (!found || near(at) > near(best)) {
					best, found = at, true
				}
			}
		}
		if found {
			out = keep(out, best)
		}
	}
	return out
}

type grayPlane struct {
	pix  []byte
	w, h int
}

func toGrayPlane(src image.Image, step int) grayPlane {
	b := src.Bounds()
	w := max(1, (b.Dx()+step-1)/step)
	h := max(1, (b.Dy()+step-1)/step)
	pix := make([]byte, w*h)
	switch m := src.(type) {
	case *image.RGBA:
		for y := 0; y < h; y++ {
			sy := y * step
			row := m.Pix[sy*m.Stride:]
			dst := pix[y*w:]
			for x := 0; x < w; x++ {
				i := x * step * 4
				dst[x] = luma(row[i], row[i+1], row[i+2])
			}
		}
	case *image.NRGBA:
		for y := 0; y < h; y++ {
			sy := y * step
			row := m.Pix[sy*m.Stride:]
			dst := pix[y*w:]
			for x := 0; x < w; x++ {
				i := x * step * 4
				dst[x] = luma(row[i], row[i+1], row[i+2])
			}
		}
	default:
		for y := 0; y < h; y++ {
			sy := b.Min.Y + y*step
			dst := pix[y*w:]
			for x := 0; x < w; x++ {
				sx := b.Min.X + x*step
				r, g, bl, _ := src.At(sx, sy).RGBA()
				dst[x] = luma(byte(r>>8), byte(g>>8), byte(bl>>8))
			}
		}
	}
	return grayPlane{pix: pix, w: w, h: h}
}

func downsample2x(g grayPlane) grayPlane {
	w := max(1, g.w/2)
	h := max(1, g.h/2)
	pix := make([]byte, w*h)
	for y := 0; y < h; y++ {
		r0 := g.pix[(y*2)*g.w:]
		r1 := g.pix[(y*2+1)*g.w:]
		dst := pix[y*w:]
		for x := 0; x < w; x++ {
			i := x * 2
			dst[x] = byte((int(r0[i]) + int(r0[i+1]) + int(r1[i]) + int(r1[i+1]) + 2) / 4)
		}
	}
	return grayPlane{pix: pix, w: w, h: h}
}

func extractPatch(g grayPlane, x, y, w, h int) []byte {
	out := make([]byte, w*h)
	for row := 0; row < h; row++ {
		copy(out[row*w:(row+1)*w], g.pix[(y+row)*g.w+x:(y+row)*g.w+x+w])
	}
	return out
}

func patchStats(p []byte) (mean, variance float64) {
	n := float64(len(p))
	var sum, sumSq float64
	for _, v := range p {
		f := float64(v)
		sum += f
		sumSq += f * f
	}
	mean = sum / n
	variance = sumSq/n - mean*mean
	if variance < 0 {
		variance = 0
	}
	return mean, variance
}

func patchNCC(tmpl []byte, tMean, tStd float64, cur grayPlane, x, y, w, h int) float64 {
	return patchNCCSub(tmpl, tMean, tStd, cur, x, y, w, h, 1)
}

func patchNCCSub(tmpl []byte, tMean, tStd float64, cur grayPlane, x, y, w, h, stride int) float64 {
	var sumC, sumCSq, sumTC float64
	var n int
	for row := 0; row < h; row += stride {
		tOff := row * w
		cOff := (y+row)*cur.w + x
		for col := 0; col < w; col += stride {
			tv := float64(tmpl[tOff+col])
			cv := float64(cur.pix[cOff+col])
			sumC += cv
			sumCSq += cv * cv
			sumTC += tv * cv
			n++
		}
	}
	if n == 0 {
		return 0
	}
	fn := float64(n)
	cMean := sumC / fn
	cVar := sumCSq/fn - cMean*cMean
	if cVar < 1.0 {
		return 0
	}
	cStd := math.Sqrt(cVar)
	// For subsampled pass recompute exact tmpl mean/std? Using full tMean/tStd is accurate within ~1%.
	cov := sumTC/fn - tMean*cMean
	return cov / (tStd * cStd)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
