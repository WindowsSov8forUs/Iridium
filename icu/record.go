package icu

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	stdDraw "image/draw"
	"io"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/draw"

	"github.com/kumoSleeping/iridium/icu/webm"
)

const (
	recordSide    = 1280 // of the picture, at most
	recordQuality = 24   // webm's: text stays sharp
	recordMost    = 10 * time.Minute

	recordTick   = 200 * time.Millisecond
	recordQuick  = 80 * time.Millisecond  // while the pointer moves
	recordIdle   = 500 * time.Millisecond // while nothing changes
	recordRipple = 500 * time.Millisecond // how long a press leaves its ring

	// recordRoom is what a video may take: it goes back to the caller in one message, of 8 MB at
	// most and a third longer as text. What is left is always enough for a minute at the rate
	// allowed, so a window in constant motion gets fewer pictures as time goes on, never none.
	// A twelfth of it is free of that rate: a new page, a picture to jump to.
	recordRoom = 5 << 20
)

// Recording is a finished video of what a session did.
type Recording struct {
	Video  []byte // WebM, silent
	Length time.Duration
	Steps  []string // each command with the time it began at
}

// recorder films the window a session acts in, with the session's pointer, from record start to
// record stop. It goes on between scripts, so it has a backend of its own.
type recorder struct {
	who    Cursor
	eng    *Engine
	room   int // recordRoom
	began  time.Time
	cancel context.CancelFunc
	wake   chan struct{}
	done   chan struct{} // no more pictures; video and length may be read

	// The recorder's own.
	video  *webm.Writer
	length time.Duration
	raw    image.Image // the last picture taken
	plain  *image.RGBA // and as it is in the video, without the pointer
	in     image.Rectangle
	drawn  pointerLook
	arts   map[artKey]*image.NRGBA

	mu          sync.Mutex
	stoppedNote string
	disp        Display
	win         *Window // nil: the display
	at          *FloatPoint
	down        bool
	pressed     time.Time
	moved       time.Time
	steps       []string
}

// pointerLook is all that the pointer's drawing depends on.
type pointerLook struct {
	shown  bool
	x, y   int
	px     float64
	down   bool
	ripple int // of recordRipple in ms, from 1; 0: none
}

type artKey struct {
	px   float64
	down bool
}

func (e *Engine) getRec() *recorder {
	if m := e.opts.Memory; m != nil {
		m.mu.Lock()
		r := m.rec
		m.mu.Unlock()
		return r
	}
	return e.rec
}

func (e *Engine) setRec(r *recorder) {
	if m := e.opts.Memory; m != nil {
		m.mu.Lock()
		m.rec = r
		m.mu.Unlock()
		return
	}
	e.rec = r
}

// RecordStart films the window or display last shot; the film follows the session to others.
func (e *Engine) RecordStart() (string, error) {
	if e.getRec() != nil {
		return "", errors.New("already recording; record stop ends it")
	}
	st, err := e.loadState()
	if err != nil {
		return "", err
	}
	if st == nil {
		return "", errors.New("shot the window to record first")
	}
	open := e.opts.Open
	if open == nil {
		open = NewNativeBackend
	}
	b, err := open()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), recordMost)
	r := &recorder{
		who: e.opts.Cursor, eng: &Engine{backend: b}, room: recordRoom, began: time.Now(), cancel: cancel,
		wake: make(chan struct{}, 1), done: make(chan struct{}), arts: map[artKey]*image.NRGBA{},
	}
	r.follow(st.Display, st.Window, st.CursorScr)
	// The first picture is of before the next action.
	if _, err := r.film(); err != nil {
		cancel()
		r.close()
		return "", err
	}
	e.setRec(r)
	go r.run(ctx)
	what := "the display"
	if w := st.Window; w != nil {
		what = fmt.Sprintf("window %d (%s)", w.ID, cmp.Or(w.App, w.Title))
	}
	return fmt.Sprintf("recording %s, %d minutes at most; record stop gives the video", what, int(recordMost.Minutes())), nil
}

// RecordStop ends the film, which Recording then returns.
func (e *Engine) RecordStop() (string, error) {
	r := e.getRec()
	if r == nil {
		return "", errors.New("nothing is being recorded; record start begins it")
	}
	e.setRec(nil)
	r.mu.Lock()
	note := r.stoppedNote
	r.mu.Unlock()
	text := ""
	if note != "" {
		text = " (" + note + ")"
	} else if r.finished() {
		text = " (it ended by itself: no film is longer)"
	}
	r.cancel()
	<-r.done
	e.film = &Recording{Video: r.video.Bytes(r.length), Length: r.length, Steps: r.steps}
	w, h := r.video.Size()
	text = fmt.Sprintf("recorded %s, %dx%d, %d KB%s", clock(r.length), w, h, (len(e.film.Video)+1023)/1024, text)
	return strings.Join(append([]string{text}, r.steps...), "\n"), nil
}

// Recording is the video that record stop has made in this script, or nil.
func (e *Engine) Recording() *Recording { return e.film }

// SaveRecording writes a video to a new temporary file.
func SaveRecording(video []byte) (path string, err error) {
	f, err := os.CreateTemp("", "icu-"+time.Now().Format("0102-150405")+"-*.webm")
	if err != nil {
		return "", err
	}
	_, err = f.Write(video)
	return f.Name(), errors.Join(err, f.Close())
}

// Recording reports whether a film is being made.
func (m *MemorySession) Recording() bool {
	m.mu.Lock()
	r := m.rec
	m.mu.Unlock()
	return r != nil && !r.finished()
}

// RecordingTarget returns the window or display currently being filmed, if recording.
func (m *MemorySession) RecordingTarget() (Display, *Window, bool) {
	m.mu.Lock()
	r := m.rec
	m.mu.Unlock()
	if r == nil || r.finished() {
		return Display{}, nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var win *Window
	if r.win != nil {
		c := *r.win
		win = &c
	}
	return r.disp, win, true
}

// StopRecording ends an active recording immediately while keeping the recorded video
// intact so a subsequent record stop still retrieves what was filmed with note.
func (m *MemorySession) StopRecording(note string) bool {
	m.mu.Lock()
	r := m.rec
	m.mu.Unlock()
	if r == nil || r.finished() {
		return false
	}
	r.mu.Lock()
	if r.stoppedNote == "" {
		r.stoppedNote = note
	}
	r.mu.Unlock()
	r.cancel()
	<-r.done
	return true
}

// Close ends what of the session goes on between scripts.
func (m *MemorySession) Close() {
	m.mu.Lock()
	r := m.rec
	m.rec = nil
	m.mu.Unlock()
	if r != nil {
		r.cancel()
	}
}

// NoteStep lists in the film what the session does from now on.
func (e *Engine) NoteStep(line string) {
	r := e.getRec()
	if r == nil || r.finished() {
		return
	}
	if l := []rune(line); len(l) > 80 {
		line = string(l[:79]) + "…"
	}
	r.steps = append(r.steps, clock(time.Since(r.began))+" "+line)
}

// showPointer has the film show the session's pointer at pt.
func (e *Engine) showPointer(pt FloatPoint, down bool) {
	r := e.getRec()
	if r == nil || e.opts.NoOverlay {
		return
	}
	r.mu.Lock()
	now := time.Now()
	r.at, r.moved = &pt, now
	if down && !r.down {
		r.pressed = now
	}
	r.down = down
	r.mu.Unlock()
	r.hurry()
}

// liftPointer: no button is down once a script has ended, however it did.
func (e *Engine) liftPointer() {
	if r := e.getRec(); r != nil {
		r.mu.Lock()
		r.down = false
		r.mu.Unlock()
		r.hurry()
	}
}

// filmFollows points the film at what the session has just seen.
func (e *Engine) filmFollows(d Display, w *Window, pointer *FloatPoint) {
	if r := e.getRec(); r != nil {
		if e.opts.NoOverlay {
			pointer = nil
		}
		r.follow(d, w, pointer)
		r.hurry()
	}
}

func clock(d time.Duration) string {
	s := int(d.Seconds())
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func (r *recorder) follow(d Display, w *Window, pointer *FloatPoint) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.disp, r.win, r.at = d, nil, nil
	if w != nil {
		c := *w
		r.win = &c
	}
	if pointer != nil {
		c := *pointer
		r.at = &c
	}
}

func (r *recorder) finished() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

func (r *recorder) hurry() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *recorder) close() {
	if c, ok := r.eng.backend.(io.Closer); ok {
		_ = c.Close()
	}
}

func (r *recorder) run(ctx context.Context) {
	defer close(r.done)
	defer r.close()
	var owed float64 // bytes beyond the rate allowed
	last, changed := time.Now(), time.Now()
	for {
		r.mu.Lock()
		lively := time.Since(r.moved) < recordRipple+2*recordQuick
		r.mu.Unlock()
		pause := recordTick
		if lively {
			pause = recordQuick
		} else if time.Since(changed) > 2*time.Second {
			pause = recordIdle
		}
		rate := float64(max(r.room-r.video.Len(), 1)) / 60 // a second
		if wait := time.Duration((owed - float64(r.room/12)) / rate * float64(time.Second)); wait > pause {
			pause, lively = wait, true
		}
		r.sleep(ctx, last.Add(pause), !lively)
		ending := ctx.Err() != nil // its last picture is of after the last action
		owed = max(0, owed-rate*time.Since(last).Seconds())
		last = time.Now()
		if n, err := r.film(); err == nil && n > 0 {
			owed += float64(n)
			changed = last
		}
		if ending {
			r.length = time.Since(r.began)
			return
		}
	}
}

// sleep lasts until then, or until the pointer moves, though no shorter than its pictures are apart.
func (r *recorder) sleep(ctx context.Context, then time.Time, early bool) {
	t := time.NewTimer(time.Until(then))
	defer t.Stop()
	wake := r.wake
	if !early {
		wake = nil
	}
	select {
	case <-ctx.Done():
	case <-t.C:
	case <-wake:
	}
}

// film adds what is to be seen now, and returns how much that takes; nothing if it is as before.
func (r *recorder) film() (int, error) {
	r.mu.Lock()
	disp, win := r.disp, r.win
	r.mu.Unlock()
	if win != nil {
		// Where it is now, and of what size.
		wins, err := r.eng.AllWindows()
		if err != nil {
			return 0, err
		}
		found := false
		for _, w := range wins {
			if w.ID == win.ID && w.PID == win.PID {
				win, found = &w, true
				break
			}
		}
		if !found {
			return 0, errors.New("the window is gone")
		}
	}
	at := time.Since(r.began)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, err := r.eng.captureActive(ctx, disp, win, win != nil)
	if err != nil {
		return 0, err
	}
	size := raw.Bounds().Size()
	if size.X <= 0 || size.Y <= 0 {
		return 0, errors.New("the window has no picture")
	}
	if r.video == nil {
		k := min(1, recordSide/float64(max(size.X, size.Y)))
		even := func(n int) int { return max(2, int(math.Round(float64(n)*k/2))*2) }
		r.video = webm.NewWriter(even(size.X), even(size.Y))
	}
	fresh := !samePixels(raw, r.raw)
	if fresh {
		w, h := r.video.Size()
		r.in = fitIn(size, image.Rect(0, 0, w, h))
		r.plain = image.NewRGBA(image.Rect(0, 0, w, h))
		stdDraw.Draw(r.plain, r.plain.Rect, image.Black, image.Point{}, stdDraw.Src)
		if r.in.Size() == size {
			stdDraw.Draw(r.plain, r.in, raw, raw.Bounds().Min, stdDraw.Src)
		} else {
			draw.BiLinear.Scale(r.plain, r.in, raw, raw.Bounds(), draw.Src, nil)
		}
		r.raw = raw
	}
	x, y, width, height := disp.OriginX, disp.OriginY, disp.LogicalW, disp.LogicalH
	if win != nil {
		x, y, width, height = WindowCaptureBounds(*win, disp, size.X, size.Y)
	}
	look := r.look(x, y, width, height)
	if !fresh && look == r.drawn {
		return 0, nil
	}
	r.drawn = look
	frame := &image.RGBA{Pix: bytes.Clone(r.plain.Pix), Stride: r.plain.Stride, Rect: r.plain.Rect}
	r.drawPointer(frame, look)
	return r.video.Add(frame, at, recordQuality), nil
}

// look is the pointer in a picture that shows this part of the screen.
func (r *recorder) look(x, y, width, height float64) (l pointerLook) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.at == nil || width <= 0 || height <= 0 {
		return l
	}
	px := float64(r.in.Dx()) / width
	p := image.Pt(r.in.Min.X+int(math.Round((r.at.X-x)*px)), r.in.Min.Y+int(math.Round((r.at.Y-y)*float64(r.in.Dy())/height)))
	if !p.In(r.in) {
		return l
	}
	// Smaller than life it is hard to see.
	l = pointerLook{shown: true, x: p.X, y: p.Y, px: math.Round(max(px, 1)*20) / 20}
	since := time.Since(r.pressed)
	l.down = r.down || since < 150*time.Millisecond
	if since < recordRipple {
		l.ripple = 1 + int(since.Milliseconds())
	}
	return l
}

func (r *recorder) drawPointer(dst *image.RGBA, l pointerLook) {
	if !l.shown {
		return
	}
	if l.ripple > 0 {
		t := float64(l.ripple) / float64(recordRipple.Milliseconds())
		drawRipple(dst, l.x, l.y, (6+20*math.Sqrt(t))*l.px, 2.5*l.px, 1-t*t, cmp.Or(r.who.Color, 0x2389E2))
	}
	key := artKey{l.px, l.down}
	art := r.arts[key]
	if art == nil {
		k := 1.0
		if l.down {
			k = pointerPressed
		}
		a := pointerArt(r.who, l.px, k)
		art = &image.NRGBA{Pix: a.Pix, Stride: a.Stride, Rect: a.Rect}
		r.arts[key] = art
	}
	tip := image.Pt(l.x-int(math.Round(pointerHotX*l.px)), l.y-int(math.Round(pointerHotY*l.px)))
	stdDraw.Draw(dst, art.Rect.Add(tip), art, image.Point{}, stdDraw.Over)
}

// drawRipple draws a ring of the given radius and width, its edges smooth.
func drawRipple(dst *image.RGBA, cx, cy int, radius, width, alpha float64, hex uint32) {
	n := int(math.Ceil(radius + width))
	c := color.NRGBA{R: uint8(hex >> 16), G: uint8(hex >> 8), B: uint8(hex)}
	ring := image.NewNRGBA(image.Rect(-n, -n, n+1, n+1))
	for y := -n; y <= n; y++ {
		for x := -n; x <= n; x++ {
			c.A = uint8(255 * alpha * artClamp(width/2+0.5-math.Abs(math.Hypot(float64(x), float64(y))-radius), 0, 1))
			ring.SetNRGBA(x, y, c)
		}
	}
	stdDraw.Draw(dst, ring.Rect.Add(image.Pt(cx, cy)), ring, ring.Rect.Min, stdDraw.Over)
}

// fitIn is where a picture of that size goes in to, whole and in the middle.
func fitIn(size image.Point, to image.Rectangle) image.Rectangle {
	k := min(float64(to.Dx())/float64(size.X), float64(to.Dy())/float64(size.Y))
	if k > 1 {
		k = 1
	}
	w, h := min(to.Dx(), int(math.Round(float64(size.X)*k))), min(to.Dy(), int(math.Round(float64(size.Y)*k)))
	// A pixel lost to rounding is no border.
	if to.Dx()-w <= 2 {
		w = to.Dx()
	}
	if to.Dy()-h <= 2 {
		h = to.Dy()
	}
	at := image.Pt((to.Dx()-w)/2, (to.Dy()-h)/2)
	return image.Rectangle{Max: image.Pt(max(w, 1), max(h, 1))}.Add(at)
}

func samePixels(a, b image.Image) bool {
	p, ok := a.(*image.RGBA)
	q, ok2 := b.(*image.RGBA)
	return ok && ok2 && p.Rect == q.Rect && p.Stride == q.Stride && bytes.Equal(p.Pix, q.Pix)
}
