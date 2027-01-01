package icu

import (
	"context"
	"fmt"
	"image"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// One command may click several things one after another and answer with a picture of what
// each brought. They are choices beside each other, as the picture its author saw shows them:
// one no longer there is passed over, and the rest still tried.

const maxEach = 8

// pastPic is a picture given before the last one of a reply. Its marks are named with its
// number before them (1E12), so that none can be taken for one of the picture in force.
type pastPic struct {
	st    *FrameState
	img   *image.Gray
	after string // the target whose click brought it
}

var pastMark = regexp.MustCompile(`^#?(\d+)([A-Fa-f]\d.*)$`)

// ofPast splits 1E12 into the mark and the picture it is of.
func (e *Engine) ofPast(target string) (mark string, pic *pastPic, err error) {
	m := pastMark.FindStringSubmatch(strings.TrimSpace(target))
	if m == nil {
		return target, nil, nil
	}
	n, _ := strconv.Atoi(m[1])
	var past []pastPic
	if e.opts.Memory != nil {
		past = e.opts.Memory.past
	}
	if n < 1 || n > len(past) || past[n-1].st == nil {
		return "", nil, fmt.Errorf("%s: the last reply had no picture %d with such marks", target, n)
	}
	return m[2], &past[n-1], nil
}

func grayOf(img image.Image) *image.Gray {
	g := toGrayPlane(img, 1)
	return &image.Gray{Pix: g.pix, Stride: g.w, Rect: image.Rect(0, 0, g.w, g.h)}
}

// keepPicture puts the frame just made among the pictures answered with: whole, or, where it
// differs from the one before in a part only, that part; 0: it does not differ.
func (e *Engine) keepPicture(after string, before image.Image) (n int) {
	caption := "after " + after
	st, full := e.lastState, e.lastFullImg
	n = len(e.pictures) + 1
	maxW := e.opts.MaxWidth
	if st != nil && st.OutSize.W > 0 {
		maxW = st.OutSize.W
	}
	out := ResizeMaxWidth(full, maxW)
	area := out.Rect
	if before != nil {
		part, ok := changedPart(ResizeMaxWidth(before, maxW), out, restlessOut(st, out.Rect.Dx()))
		if part.Empty() {
			return 0
		}
		if ok {
			area = part
			caption += ", the part that changed"
		}
	}
	pic := Picture{Caption: caption}
	var zm []ZonedMark
	for _, m := range st.Marks {
		box := m.Box.toImage()
		if !box.In(area) {
			continue
		}
		z, _ := ParseZoneName(m.Zone)
		zm = append(zm, ZonedMark{Zone: z, Label: fmt.Sprintf("%d%s", n, m.Label), Rect: box.Sub(area.Min)})
		m.Label = fmt.Sprintf("%d%s", n, m.Label)
		pic.Marks = append(pic.Marks, m)
	}
	img := CropImage(out, area)
	overlayMarks(img, zm)
	pic.Size = Size{W: area.Dx(), H: area.Dy()}
	e.encoded(&pic, img)
	e.pictures = append(e.pictures, pic)
	for len(e.past) < n-1 {
		e.past = append(e.past, pastPic{}) // pictures of scrolled content, with marks of their own
	}
	if e.opts.Memory != nil {
		e.past = append(e.past, pastPic{st: st, img: grayOf(full), after: after})
	}
	return n
}

// changedPart is where b differs from a, with a margin; ok is false where that is most of it.
// It is empty where they are the same.
func changedPart(a, b *image.RGBA, but image.Rectangle) (part image.Rectangle, ok bool) {
	if a.Rect != b.Rect {
		return b.Rect, false
	}
	for _, r := range diffAreas(a, b, but) {
		part = part.Union(r)
	}
	if part.Empty() {
		return part, false
	}
	part = part.Inset(-24)
	// A sliver says little without what is around it.
	part = part.Union(image.Rect(0, 0, 320, 200).Add(part.Min)).Intersect(b.Rect)
	return part, rectArea(part)*2 < rectArea(b.Rect)
}

// overlaid reports that target is a place, not a mark, and what the picture the script's author
// saw had there is not there now.
func (e *Engine) overlaid(target string) bool {
	if isMarkTarget(target) || strings.EqualFold(strings.TrimSpace(target), "here") ||
		e.shownImg == nil || e.lastFullImg == nil || e.lastState == nil {
		return false
	}
	r, err := ResolveTarget(e.lastState, target, e.pointer(e.lastState))
	return err == nil && !sameAround(e.shownImg, e.lastFullImg, r.PixelPt)
}

// differsFromSeen reports whether the window looks other than in the picture the marks are of.
func (e *Engine) differsFromSeen() bool {
	if e.shownImg == nil || e.lastFullImg == nil {
		return false
	}
	part, _ := changedPart(ResizeMaxWidthFast(e.shownImg, e.opts.MaxWidth), ResizeMaxWidthFast(e.lastFullImg, e.opts.MaxWidth), image.Rectangle{})
	return !part.Empty()
}

// ClickEach clicks targets in order, each found again by its looks, and keeps a picture of what
// every one of them brought.
func (e *Engine) ClickEach(ctx context.Context, targets []string, p Press) (StepResult, error) {
	if len(targets) > maxEach {
		return StepResult{}, fmt.Errorf("click at most %d targets in one line", maxEach)
	}
	if !e.script {
		e.BeginScript()
		defer e.EndScript()
	}
	start := time.Now()
	var last StepResult
	var lines []string
	did, any := 0, false
	var kept image.Image // the picture given last, the whole of it
	skip := e.skipEncode
	defer func() { e.skipEncode = skip }()
	e.skipEncode = true
	type got struct {
		line    string
		res     StepResult
		st      *FrameState
		img     image.Image
		changed bool
	}
	var gots []got
	// told is a step's line with the notes of its click under it.
	told := func(line, note string) string {
		if note != "" {
			line += "\n  " + strings.ReplaceAll(note, "\n", "\n  ")
		}
		return line
	}
	for i, t := range targets {
		var res StepResult
		var err error
		esc := ""
		// What the click before opened lies over the next, most likely: Esc closes a menu or a card.
		dismiss := func() bool {
			if !e.differsFromSeen() {
				return false
			}
			kept, kerr := e.Keys(ctx, []string{"esc"})
			if kerr == nil {
				esc, last = "after Esc ", kept
			}
			return kerr == nil
		}
		// A place given by coordinates has no looks of its own to be found by: where what the
		// picture had there is not there now, it is not clicked.
		if len(gots) > 0 && e.overlaid(t) && !(dismiss() && !e.overlaid(t)) {
			lines = append(lines, fmt.Sprintf("%s: %spassed over, something else is there now", t, esc))
			continue
		}
		res, err = e.Click(ctx, t, p)
		if err == nil && res.Interrupted && len(gots) > 0 && dismiss() {
			res, err = e.Click(ctx, t, p)
		}
		if err != nil {
			if ctx.Err() != nil {
				return res, err
			}
			if last.Seq == 0 && i == len(targets)-1 {
				return res, err
			}
			lines = append(lines, fmt.Sprintf("%s: %v", t, err))
			continue
		}
		last = res
		if res.Interrupted {
			lines = append(lines, told(fmt.Sprintf("%s: %spassed over, it is not to be seen any more", t, esc), res.Note))
			continue
		}
		did++
		changed := res.Changed == nil || *res.Changed
		any = any || changed
		g := got{line: t + ": " + esc, res: res, st: e.lastState, img: e.lastFullImg, changed: changed}
		gots = append(gots, g)
		lines = append(lines, "") // told below
	}
	if did > 0 {
		// The last frame answers by itself; those before it get a picture each.
		now, nowImg := e.lastState, e.lastFullImg
		k := 0
		for i := range lines {
			if lines[i] != "" {
				continue
			}
			g := gots[k]
			line := g.line
			switch {
			case k == len(gots)-1 && g.st == now:
				line += "the last picture"
			default:
				e.lastState, e.lastFullImg = g.st, g.img
				if n := e.keepPicture(strings.TrimSpace(targets[i]), kept); n > 0 {
					line += fmt.Sprintf("picture %d", n)
					kept = g.img
				} else {
					line += "no change, no picture"
				}
			}
			if g.res.State != "" {
				line += ", " + g.res.State
			}
			lines[i] = told(line+", method="+g.res.InputMethod, g.res.Note)
			k++
		}
		e.lastState, e.lastFullImg = now, nowImg
	}
	if last.Seq == 0 {
		return last, fmt.Errorf("none of them was clicked: %s", strings.Join(lines, "; "))
	}
	if did > 0 && did < len(targets) {
		lines = append([]string{fmt.Sprintf("clicked %d of %d", did, len(targets))}, lines...)
	}
	last.Interrupted, last.InterruptReason = did == 0, map[bool]string{true: "target_scrolled_away"}[did == 0]
	last.Changed = &any
	last.Note = strings.Join(lines, "\n")
	last.ElapsedMS = time.Since(start).Milliseconds()
	return last, nil
}
