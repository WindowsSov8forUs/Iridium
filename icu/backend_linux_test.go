//go:build linux

package icu

import (
	"bufio"
	"context"
	"fmt"
	"image"
	"image/color"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jezek/xgb"
	x "github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

// A VNC display can advertise a different depth and stride than the client.
// The image must still have the same pixels at the same click coordinates.
func TestX11WindowPixels(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rgb        [3]uint32
		bpp, order byte
		raw        []byte
	}{
		{"RGB565 with row padding", [3]uint32{0xf800, 0x7e0, 31}, 16, x.ImageOrderLSBFirst, []byte{0, 248, 12, 13, 31, 0, 14, 15}},
		{"BGRX", [3]uint32{0xff0000, 0xff00, 0xff}, 32, x.ImageOrderLSBFirst, []byte{0, 0, 255, 23, 255, 0, 0, 25}},
		{"big endian RGB", [3]uint32{0xff0000, 0xff00, 0xff}, 24, x.ImageOrderMSBFirst, []byte{255, 0, 0, 21, 0, 0, 255, 25}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := x.Format{BitsPerPixel: tc.bpp, ScanlinePad: 32}
			v := x.VisualInfo{Class: x.VisualClassTrueColor, RedMask: tc.rgb[0], GreenMask: tc.rgb[1], BlueMask: tc.rgb[2]}
			got, err := decodeXImage(tc.raw, 1, 2, f, v, tc.order)
			if err != nil {
				t.Fatal(err)
			}
			if got := got.RGBAAt(0, 0); got != (color.RGBA{R: 255, A: 255}) {
				t.Fatalf("pixel(0,0) = %+v, want red", got)
			}
			if got := got.RGBAAt(0, 1); got != (color.RGBA{B: 255, A: 255}) {
				t.Fatalf("pixel(0,1) = %+v, want blue", got)
			}
		})
	}
}

func TestSameX11ClientAndCompositePopup(t *testing.T) {
	const mask = uint32(0x001fffff)
	if !sameX11Client(0x02400001, 0x0240009a, mask) {
		t.Fatal("expected windows from same X11 client base to match")
	}
	if sameX11Client(0x02400001, 0x02600001, mask) {
		t.Fatal("expected windows from different X11 client bases not to match")
	}

	dst := image.NewRGBA(image.Rect(0, 0, 100, 80))
	for i := 0; i < len(dst.Pix); i += 4 {
		dst.Pix[i+2] = 255 // solid blue parent
		dst.Pix[i+3] = 255
	}
	popup := image.NewRGBA(image.Rect(0, 0, 40, 50))
	for i := 0; i < len(popup.Pix); i += 4 {
		popup.Pix[i+0] = 255 // solid red popup
		popup.Pix[i+3] = 255
	}

	if !compositePopupImage(dst, 100, 200, popup, 170, 250) {
		t.Fatal("expected overlapping popup to composite")
	}
	if got := dst.RGBAAt(10, 10); got != (color.RGBA{B: 255, A: 255}) {
		t.Fatalf("untouched parent pixel = %+v, want blue", got)
	}
	if got := dst.RGBAAt(80, 60); got != (color.RGBA{R: 255, A: 255}) {
		t.Fatalf("overlaid popup pixel = %+v, want red", got)
	}
}

// startXvfb runs an X server of its own for the test, which the backend then uses.
func startXvfb(t *testing.T) *xgb.Conn {
	t.Helper()
	xvfbPath, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("Xvfb not installed")
	}
	// The server picks a free display itself and tells it; ended by SIGTERM it
	// takes its lock file away, so runs never use the numbers up.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cmd := exec.Command(xvfbPath, "-displayfd", "3", "-screen", "0", "800x600x24", "-nolisten", "tcp", "+extension", "Composite")
	cmd.ExtraFiles = []*os.File{w}
	err = cmd.Start()
	w.Close()
	if err != nil {
		t.Fatalf("start Xvfb: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	})
	_ = r.SetReadDeadline(time.Now().Add(20 * time.Second))
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatalf("Xvfb told no display: %v", err)
	}
	testDisp := ":" + strings.TrimSpace(line)
	clientConn, err := xgb.NewConnDisplay(testDisp)
	if err != nil {
		t.Fatalf("connect to Xvfb %s: %v", testDisp, err)
	}
	t.Cleanup(clientConn.Close)

	t.Setenv("DISPLAY", testDisp)
	t.Setenv("XAUTHORITY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	return clientConn
}

func TestX11PopupOverlayAndIsolatedClick(t *testing.T) {
	clientConn := startXvfb(t)
	sc := x.Setup(clientConn).DefaultScreen(clientConn)
	root := sc.Root

	parentID, err := x.NewWindowId(clientConn)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.CreateWindowChecked(
		clientConn, sc.RootDepth, parentID, root,
		100, 120, 240, 180, 0,
		x.WindowClassInputOutput, sc.RootVisual,
		x.CwBackPixel|x.CwEventMask,
		[]uint32{0x0000ff, x.EventMaskExposure},
	).Check(); err != nil {
		t.Fatal(err)
	}
	_ = x.ChangePropertyChecked(clientConn, x.PropModeReplace, parentID, x.AtomWmName, x.AtomString, 8, uint32(len("PopupHost")), []byte("PopupHost")).Check()
	if err := x.MapWindowChecked(clientConn, parentID).Check(); err != nil {
		t.Fatal(err)
	}

	popupID, err := x.NewWindowId(clientConn)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.CreateWindowChecked(
		clientConn, sc.RootDepth, popupID, root,
		160, 170, 90, 70, 0,
		x.WindowClassInputOutput, sc.RootVisual,
		x.CwBackPixel|x.CwOverrideRedirect|x.CwEventMask,
		[]uint32{0xff0000, 1, x.EventMaskExposure},
	).Check(); err != nil {
		t.Fatal(err)
	}
	if err := x.MapWindowChecked(clientConn, popupID).Check(); err != nil {
		t.Fatal(err)
	}

	// Park Virtual core pointer at (25, 35) to verify 0px movement.
	if err := x.WarpPointerChecked(clientConn, x.WindowNone, root, 0, 0, 0, 0, 25, 35).Check(); err != nil {
		t.Fatal(err)
	}

	nb, err := NewNativeBackend()
	if err != nil {
		t.Fatal(err)
	}
	xb := nb.(*xDesktop)
	defer xb.Close()

	winMeta, err := xb.window(parentID)
	if err != nil {
		t.Fatal(err)
	}
	img, err := xb.CaptureWindow(context.Background(), winMeta)
	if err != nil {
		t.Fatal(err)
	}
	rgba := img.(*image.RGBA)
	if got := rgba.RGBAAt(10, 10); got.B < 200 || got.R > 20 {
		t.Fatalf("parent region pixel = %+v, want blue", got)
	}
	if got := rgba.RGBAAt(80, 70); got.R < 200 || got.B > 20 {
		t.Fatalf("override-redirect popup pixel was not overlaid onto CaptureWindow: got %+v, want red", got)
	}

	in, err := xb.Input(winMeta, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Done()
	clickPt := FloatPoint{X: 190, Y: 195}
	if err := in.MouseButton(clickPt, ButtonLeft, true, 1); err != nil {
		t.Fatal(err)
	}
	if err := in.MouseButton(clickPt, ButtonLeft, false, 1); err != nil {
		t.Fatal(err)
	}
	if got := in.(*xInput).LastInputMethod(); got != "mpx_xtest" {
		t.Fatalf("LastInputMethod = %q, want mpx_xtest", got)
	}

	coreNow, err := x.QueryPointer(clientConn, root).Reply()
	if err != nil {
		t.Fatal(err)
	}
	if coreNow.RootX != 25 || coreNow.RootY != 35 {
		t.Fatalf("Virtual core pointer moved from (25,35) to (%d,%d)", coreNow.RootX, coreNow.RootY)
	}

	// A menu going past the window's right and bottom edges is pictured whole.
	menuID, err := x.NewWindowId(clientConn)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.CreateWindowChecked(clientConn, sc.RootDepth, menuID, root, 300, 260, 100, 90, 0,
		x.WindowClassInputOutput, sc.RootVisual, x.CwBackPixel|x.CwOverrideRedirect, []uint32{0x00ff00, 1}).Check(); err != nil {
		t.Fatal(err)
	}
	if err := x.MapWindowChecked(clientConn, menuID).Check(); err != nil {
		t.Fatal(err)
	}
	winMeta.Beyond = xb.Reach(winMeta)
	if winMeta.Beyond != (Size{W: 60, H: 50}) {
		t.Fatalf("Reach = %+v, want 60x50", winMeta.Beyond)
	}
	wide, err := xb.CaptureWindow(context.Background(), winMeta)
	if err != nil {
		t.Fatal(err)
	}
	if got := wide.Bounds().Size(); got != image.Pt(300, 230) {
		t.Fatalf("picture is %v, want 300x230", got)
	}
	if got := wide.(*image.RGBA).RGBAAt(280, 215); got.G < 200 || got.R > 20 || got.B > 20 {
		t.Fatalf("menu pixel past the window = %+v, want green", got)
	}
	if err := x.UnmapWindowChecked(clientConn, menuID).Check(); err != nil {
		t.Fatal(err)
	}

	xin := in.(*xInput)
	if got := xin.popupWindowAt(190, 195); got != popupID {
		t.Fatalf("popupWindowAt(190,195) = %d, want popupID %d", got, popupID)
	}
	if w, lx, ly, err := xin.at(190, 195); err != nil || w != popupID || lx != 30 || ly != 25 {
		t.Fatalf("xin.at(190,195) = (win=%d, %d, %d, %v), want (win=%d, 30, 25, nil)", w, lx, ly, err, popupID)
	}
}

func TestFindARGB32Visual(t *testing.T) {
	scr := &x.ScreenInfo{
		AllowedDepths: []x.DepthInfo{
			{
				Depth: 24,
				Visuals: []x.VisualInfo{
					{VisualId: 0x21, Class: x.VisualClassTrueColor, RedMask: 0xff0000, GreenMask: 0x00ff00, BlueMask: 0x0000ff},
				},
			},
			{
				Depth: 32,
				Visuals: []x.VisualInfo{
					{VisualId: 0x77, Class: x.VisualClassTrueColor, RedMask: 0xff0000, GreenMask: 0x00ff00, BlueMask: 0x0000ff},
				},
			},
		},
	}
	if _, ok := findARGB32Visual(scr, []x.Format{{Depth: 24, BitsPerPixel: 32}}); ok {
		t.Fatal("expected missing depth-32 format to return ok=false")
	}
	vis, ok := findARGB32Visual(scr, []x.Format{{Depth: 32, BitsPerPixel: 32}})
	if !ok || vis.VisualId != 0x77 {
		t.Fatalf("findARGB32Visual = (%#x, %v), want (0x77, true)", vis.VisualId, ok)
	}
}

// Pointing at the pointer shows a patch of its covered window; holding it shows the window; letting go shows what was there.
func TestX11HoldPointerShowsItsWindow(t *testing.T) {
	if _, err := exec.LookPath("xfwm4"); err != nil {
		t.Skip("xfwm4 not installed")
	}
	c := startXvfb(t)
	wm := exec.Command("dbus-run-session", "--", "xfwm4", "--compositor=on", "--vblank=off")
	wm.Env = append(os.Environ(), "HOME="+t.TempDir(), "XDG_CONFIG_HOME="+t.TempDir())
	wm.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // ended together: its bus outlives it alone
	if err := wm.Start(); err != nil {
		t.Skipf("start xfwm4: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-wm.Process.Pid, syscall.SIGKILL); _, _ = wm.Process.Wait() })
	if err := xtest.Init(c); err != nil {
		t.Fatal(err)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("no %s", what)
			}
		}
	}
	until("compositor", func() bool { return hasX11Compositor(c, 0) })

	sc := x.Setup(c).DefaultScreen(c)
	window := func(at image.Rectangle, rgb uint32) x.Window {
		id, _ := x.NewWindowId(c)
		if err := x.CreateWindowChecked(c, sc.RootDepth, id, sc.Root, int16(at.Min.X), int16(at.Min.Y), uint16(at.Dx()), uint16(at.Dy()), 0,
			x.WindowClassInputOutput, sc.RootVisual, x.CwBackPixel|x.CwOverrideRedirect|x.CwEventMask, []uint32{rgb, 1, x.EventMaskButtonPress}).Check(); err != nil {
			t.Fatal(err)
		}
		x.MapWindow(c, id)
		return id
	}
	pixel := func(px, py int) uint32 {
		r, err := x.GetImage(c, x.ImageFormatZPixmap, x.Drawable(sc.Root), int16(px), int16(py), 1, 1, ^uint32(0)).Reply()
		if err != nil {
			t.Fatal(err)
		}
		return xgb.Get32(r.Data) & 0xffffff
	}
	const green, red, blue = 0x00ff00, 0xff0000, 0x0000ff
	target := window(image.Rect(100, 100, 500, 400), green)
	window(image.Rect(80, 80, 600, 500), red)
	until("covering window", func() bool { return pixel(300, 200) == red })

	nb, err := NewNativeBackend()
	if err != nil {
		t.Fatal(err)
	}
	b := nb.(*xDesktop)
	defer b.Close()
	meta, err := b.window(target)
	if err != nil {
		t.Fatal(err)
	}
	in, err := b.Input(meta, &Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	in.Point(FloatPoint{X: 250, Y: 250}, false)
	until("pointer", func() bool { return pixel(254, 260) != red })

	fake := func(kind byte, detail byte, px, py int16) {
		xtest.FakeInput(c, kind, detail, 0, sc.Root, px, py, 0)
	}
	under := func() x.Window {
		r, err := x.QueryPointer(c, sc.Root).Reply()
		if err != nil {
			t.Fatal(err)
		}
		return r.Child
	}
	fake(x.MotionNotify, 0, 254, 260)
	until("patch of the covered window", func() bool { return pixel(250, 230) == green })
	if under() == b.overlay.win {
		t.Fatal("the pointer took the mouse during an action")
	}
	in.Done()
	until("pointer taking the mouse", func() bool { return under() == b.overlay.win })
	fake(x.MotionNotify, 0, 700, 550)
	until("screen without the patch", func() bool { return pixel(250, 230) == red })
	fake(x.MotionNotify, 0, 254, 260)
	until("pointer taking the mouse again", func() bool { return under() == b.overlay.win })

	fake(x.ButtonPress, 1, 0, 0)
	until("picture of the covered window", func() bool { return pixel(400, 300) == green })
	if got := pixel(550, 450); got == red {
		t.Fatal("the covering window is still there beside the shown one")
	}
	fake(x.MotionNotify, 0, 700, 550) // still held, off the pointer: the picture stays, and follows its window
	x.ChangeWindowAttributes(c, target, x.CwBackPixel, []uint32{blue})
	x.ClearArea(c, false, target, 0, 0, 0, 0)
	until("picture of the window as it is now", func() bool { return pixel(400, 300) == blue })
	fake(x.ButtonRelease, 1, 0, 0)
	until("screen as it was", func() bool { return pixel(400, 300) == red && pixel(550, 450) == red })
	if under() == b.overlay.win {
		t.Fatal("the pointer keeps the mouse away from it")
	}
}

// Two scripts press in windows of their own at once, each with its own input devices and
// pointer, and neither pointer is in a picture either takes.
func TestX11TwoScriptsAtOnce(t *testing.T) {
	c := startXvfb(t)
	sc := x.Setup(c).DefaultScreen(c)
	const presses = 15
	type hand struct {
		win x.Window
		b   *xDesktop
		at  FloatPoint
	}
	var hands [2]hand
	for i := range hands {
		id, _ := x.NewWindowId(c)
		left := int16(50 + i*350)
		if err := x.CreateWindowChecked(c, sc.RootDepth, id, sc.Root, left, 100, 300, 300, 0, x.WindowClassInputOutput, sc.RootVisual,
			x.CwBackPixel|x.CwEventMask, []uint32{0x00ff00, x.EventMaskButtonPress}).Check(); err != nil {
			t.Fatal(err)
		}
		x.MapWindow(c, id)
		nb, err := NewNativeBackend()
		if err != nil {
			t.Fatal(err)
		}
		defer nb.(*xDesktop).Close()
		hands[i] = hand{id, nb.(*xDesktop), FloatPoint{X: float64(left) + 100, Y: 200}}
	}
	if _, err := x.GetInputFocus(c).Reply(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i, h := range hands {
		wg.Go(func() {
			who := &Cursor{ID: fmt.Sprint(i), Name: fmt.Sprint("agent ", i), Color: 0xff0000}
			for range presses {
				w, err := h.b.window(h.win)
				if err != nil {
					t.Error(err)
					return
				}
				in, err := h.b.Input(w, who)
				if err != nil {
					t.Error(err)
					return
				}
				for _, down := range []bool{true, false} {
					if err := in.MouseButton(h.at, ButtonLeft, down, 1); err != nil {
						t.Error(err)
					}
				}
				if m := in.(*xInput).LastInputMethod(); m != "mpx_xtest" {
					t.Errorf("pressed by %s", m)
				}
				in.Done()
			}
		})
	}
	wg.Wait()
	got := map[x.Window]int{}
	for deadline := time.Now().Add(10 * time.Second); got[hands[0].win]+got[hands[1].win] < 2*presses && time.Now().Before(deadline); {
		ev, _ := c.PollForEvent()
		e, ok := ev.(x.ButtonPressEvent)
		if !ok {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		if e.EventX != 100 || e.EventY != 100 {
			t.Errorf("pressed at (%d,%d) of its window, want (100,100)", e.EventX, e.EventY)
		}
		got[e.Event]++
	}
	if got[hands[0].win] != presses || got[hands[1].win] != presses {
		t.Errorf("presses %v", got)
	}
	if n := len(xMarkers()); n != 2 {
		t.Fatalf("%d pointers", n)
	}
	d, err := hands[0].b.Displays()
	if err != nil {
		t.Fatal(err)
	}
	img, err := hands[0].b.Capture(t.Context(), d[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hands {
		if r, g, _, _ := img.At(int(h.at.X)+4, int(h.at.Y)+8).RGBA(); r != 0 || g == 0 {
			t.Errorf("a pointer is in the picture at %v", h.at)
		}
	}
}
