//go:build linux

package icu

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"
	"log"
	"math"
	"math/bits"
	"slices"
	"strings"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/composite"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/shape"
	x "github.com/jezek/xgb/xproto"
)

// One connection per script. DISPLAY and XAUTHORITY belong to the host,
// never to the remote caller. No probing other users' displays.
type xDesktop struct {
	c                          *xgb.Conn
	setup                      *x.SetupInfo
	screen                     *x.ScreenInfo
	root                       x.Window
	stack, clients, title, pid x.Atom
	active                     x.Atom
	composite, shape           bool
	hasRandr                   bool
	env                        map[string]string
	marker                     x.Window
	overlay                    *xPointer
	overlayTried               bool
	mpx                        *xMPX
	mpxTried                   bool
	noMPX                      string // why none was made, when it is the desktop's doing
}

type xPopup struct {
	id     x.Window
	x, y   int
	w, h   int
	visual x.Visualid
}

var silenceXGBOnce sync.Once

func NewNativeBackend() (Backend, error) {
	env := desktopEnv()
	if env["DISPLAY"] == "" {
		if env["WAYLAND_DISPLAY"] != "" {
			return newWaylandBackend()
		}
		return nil, errors.New("no X11 or Wayland display; run inside an X11/VNC or Wayland session")
	}
	silenceXGBOnce.Do(func() {
		xgb.Logger = log.New(io.Discard, "", 0)
	})
	c, err := dialX(env)
	if err != nil {
		return nil, fmt.Errorf("open X11 display: %w", err)
	}
	s := x.Setup(c)
	if c.DefaultScreen < 0 || c.DefaultScreen >= len(s.Roots) {
		c.Close()
		return nil, errors.New("invalid X11 screen")
	}
	b := &xDesktop{c: c, setup: s, screen: s.DefaultScreen(c), env: env}
	b.root = b.screen.Root
	for name, a := range map[string]*x.Atom{"_NET_CLIENT_LIST_STACKING": &b.stack, "_NET_CLIENT_LIST": &b.clients, "_NET_WM_NAME": &b.title, "_NET_WM_PID": &b.pid, "_NET_ACTIVE_WINDOW": &b.active} {
		atom, err := x.InternAtom(c, false, uint16(len(name)), name).Reply()
		if err != nil {
			c.Close()
			return nil, err
		}
		*a = atom.Atom
	}
	if composite.Init(c) == nil {
		v, err := composite.QueryVersion(c, 0, 4).Reply()
		b.composite = err == nil && v != nil && (v.MajorVersion > 0 || v.MinorVersion >= 2)
	}
	if shape.Init(c) == nil {
		v, err := shape.QueryVersion(c).Reply()
		b.shape = err == nil && v != nil && (v.MajorVersion > 1 || v.MinorVersion >= 1)
	}
	if randr.Init(c) == nil {
		v, err := randr.QueryVersion(c, 1, 3).Reply()
		b.hasRandr = err == nil && v != nil && (v.MajorVersion > 1 || v.MinorVersion >= 3)
	}
	return b, nil
}

func (b *xDesktop) ensureMPX() *xMPX {
	if !b.mpxTried {
		b.mpxTried = true
		var qt errQt6
		if m, err := openXMPX(b.c, b.root); err == nil {
			b.mpx = m
		} else if errors.As(err, &qt) {
			b.noMPX = qt.Error()
		}
	}
	return b.mpx
}

func (b *xDesktop) Close() error {
	b.closePointer()
	if b.mpx != nil {
		b.mpx.Close()
		b.mpx = nil
	}
	b.c.Close()
	return nil
}

func (b *xDesktop) Permissions() Permissions {
	p := Permissions{ScreenRecording: true, Accessibility: true}
	if a, err := openATSPI(); err != nil {
		p.Hint = noATSPI + ": covered windows of most apps take no input, and nothing is read back from controls; install at-spi2-core and log in again"
	} else {
		a.Close()
	}
	return p
}

func (b *xDesktop) Displays() ([]Display, error) {
	if b.hasRandr {
		if ds := b.randrDisplays(); len(ds) > 0 {
			return ds, nil
		}
	}
	g, err := x.GetGeometry(b.c, x.Drawable(b.root)).Reply()
	if err != nil {
		return nil, err
	}
	return []Display{{ID: uint32(b.root), Main: true, LogicalW: float64(g.Width), LogicalH: float64(g.Height), PixelW: int(g.Width), PixelH: int(g.Height), Scale: 1}}, nil
}

func (b *xDesktop) randrDisplays() []Display {
	var crtcs []randr.Crtc
	var cfgTS x.Timestamp
	if res, err := randr.GetScreenResourcesCurrent(b.c, b.root).Reply(); err == nil && res != nil {
		crtcs, cfgTS = res.Crtcs, res.ConfigTimestamp
	} else if res2, err := randr.GetScreenResources(b.c, b.root).Reply(); err == nil && res2 != nil {
		crtcs, cfgTS = res2.Crtcs, res2.ConfigTimestamp
	} else {
		return nil
	}
	var primary randr.Output
	if p, err := randr.GetOutputPrimary(b.c, b.root).Reply(); err == nil && p != nil {
		primary = p.Output
	}
	var out []Display
	for _, crtc := range crtcs {
		ci, err := randr.GetCrtcInfo(b.c, crtc, cfgTS).Reply()
		if err != nil || ci == nil || ci.Width == 0 || ci.Height == 0 || len(ci.Outputs) == 0 {
			continue
		}
		isMain := false
		for _, o := range ci.Outputs {
			if o == primary {
				isMain = true
				break
			}
		}
		out = append(out, Display{
			Index:    len(out),
			ID:       uint32(crtc),
			Main:     isMain,
			OriginX:  float64(ci.X),
			OriginY:  float64(ci.Y),
			LogicalW: float64(ci.Width),
			LogicalH: float64(ci.Height),
			PixelW:   int(ci.Width),
			PixelH:   int(ci.Height),
			Scale:    1,
		})
	}
	if len(out) > 0 {
		hasMain := false
		for _, d := range out {
			if d.Main {
				hasMain = true
				break
			}
		}
		if !hasMain {
			out[0].Main = true
		}
	}
	return out
}

func (b *xDesktop) prop(id x.Window, atom x.Atom) []byte {
	r, err := x.GetProperty(b.c, false, id, atom, x.AtomAny, 0, 4096).Reply()
	if err != nil || r == nil {
		return nil
	}
	return r.Value
}

func (b *xDesktop) window(id x.Window) (Window, error) {
	attr := x.GetWindowAttributes(b.c, id)
	geom := x.GetGeometry(b.c, x.Drawable(id))
	pos := x.TranslateCoordinates(b.c, id, b.root, 0, 0)
	a, ae := attr.Reply()
	g, ge := geom.Reply()
	xy, pe := pos.Reply()
	if ae != nil || ge != nil || pe != nil || a == nil || g == nil || xy == nil || !xy.SameScreen || a.Class != x.WindowClassInputOutput {
		return Window{}, fmt.Errorf("X11 window %d unavailable", id)
	}
	w := Window{ID: uint32(id), Offscreen: a.MapState != x.MapStateViewable, OriginX: float64(xy.DstX), OriginY: float64(xy.DstY), LogicalW: float64(g.Width), LogicalH: float64(g.Height), PixelW: int(g.Width), PixelH: int(g.Height), Scale: 1}
	if pid := b.prop(id, b.pid); len(pid) == 4 {
		w.PID = int32(xgb.Get32(pid))
	}
	return w, nil
}

func (b *xDesktop) Windows() ([]Window, error)    { return b.list(false) }
func (b *xDesktop) AllWindows() ([]Window, error) { return b.list(true) }

func (b *xDesktop) list(all bool) ([]Window, error) {
	// EWMH lists client IDs, not the decoration frames created by a WM.
	// When _NET_CLIENT_LIST_STACKING is not yet populated (e.g. fresh xfwm4 session),
	// order _NET_CLIENT_LIST (or reparented ICCCM client children) by root QueryTree Z-order.
	var ids []x.Window
	for data := b.prop(b.root, b.stack); len(data) >= 4; data = data[4:] {
		ids = append(ids, x.Window(xgb.Get32(data)))
	}
	if len(ids) == 0 {
		known := map[x.Window]bool{}
		for data := b.prop(b.root, b.clients); len(data) >= 4; data = data[4:] {
			known[x.Window(xgb.Get32(data))] = true
		}
		tree, err := x.QueryTree(b.c, b.root).Reply()
		if err != nil {
			return nil, err
		}
		for _, top := range tree.Children {
			if known[top] {
				ids = append(ids, top)
				continue
			}
			if len(known) > 0 {
				if sub, err := x.QueryTree(b.c, top).Reply(); err == nil && sub != nil {
					for _, ch := range sub.Children {
						if known[ch] {
							ids = append(ids, ch)
						}
					}
				}
				continue
			}
			ids = append(ids, top)
		}
	}
	slices.Reverse(ids)
	var out []Window
	for _, id := range ids {
		if ownPointer(id) {
			continue
		}
		w, err := b.window(id)
		if err != nil || (!all && w.Offscreen) {
			continue
		}
		cls := strings.TrimRight(string(b.prop(id, x.AtomWmClass)), "\x00")
		if _, name, ok := strings.Cut(cls, "\x00"); ok {
			cls = name
		}
		w.App = cls
		w.Title = string(b.prop(id, b.title))
		if w.Title == "" {
			w.Title = string(b.prop(id, x.AtomWmName))
		}
		if w.Title == "" && w.App == "" && w.LogicalW <= 1 && w.LogicalH <= 1 {
			continue
		}
		out = append(out, w)
	}
	return out, nil
}

func sameX11Client(a, b, resourceMask uint32) bool {
	return resourceMask != 0 && (a&^resourceMask) == (b&^resourceMask)
}

// clientPopups returns viewable override-redirect top-level windows (GTK/Qt/Chromium
// context menus, dropdowns, combobox popups) owned by w in bottom-to-top stacking order.
func (b *xDesktop) clientPopups(w Window) []xPopup {
	tree, err := x.QueryTree(b.c, b.root).Reply()
	if err != nil || tree == nil || len(tree.Children) == 0 {
		return nil
	}
	type attrReq struct {
		id     x.Window
		cookie x.GetWindowAttributesCookie
	}
	reqs := make([]attrReq, 0, len(tree.Children))
	for _, cid := range tree.Children {
		if cid == 0 || ownPointer(cid) || uint32(cid) == w.ID {
			continue
		}
		reqs = append(reqs, attrReq{id: cid, cookie: x.GetWindowAttributes(b.c, cid)})
	}
	mask := b.setup.ResourceIdMask
	var out []xPopup
	for _, req := range reqs {
		a, err := req.cookie.Reply()
		if err != nil || a == nil || !a.OverrideRedirect || a.MapState != x.MapStateViewable || a.Class != x.WindowClassInputOutput {
			continue
		}
		owned := sameX11Client(uint32(req.id), w.ID, mask)
		if !owned {
			if tf := b.prop(req.id, x.AtomWmTransientFor); len(tf) >= 4 && xgb.Get32(tf) == w.ID {
				owned = true
			}
		}
		if !owned && w.PID > 0 {
			if pid := b.prop(req.id, b.pid); len(pid) == 4 && int32(xgb.Get32(pid)) == w.PID {
				owned = true
			}
		}
		if !owned {
			continue
		}
		g, err := x.GetGeometry(b.c, x.Drawable(req.id)).Reply()
		if err != nil || g == nil || g.Width <= 1 || g.Height <= 1 {
			continue
		}
		out = append(out, xPopup{
			id:     req.id,
			x:      int(g.X),
			y:      int(g.Y),
			w:      int(g.Width),
			h:      int(g.Height),
			visual: a.Visual,
		})
	}
	return out
}

func (b *xDesktop) Capture(ctx context.Context, d Display) (image.Image, error) {
	return b.captureRegion(ctx, x.Drawable(b.root), int16(d.OriginX), int16(d.OriginY), d.PixelW, d.PixelH, b.screen.RootVisual)
}

func (b *xDesktop) captureWindowPixmap(ctx context.Context, id x.Window, width, height int, visual x.Visualid, checkCovered bool) (*image.RGBA, error) {
	drawable := x.Drawable(id)
	if b.composite {
		pix, err := x.NewPixmapId(b.c)
		if err != nil {
			return nil, err
		}
		// A compositor may already own the backing pixmap. Only request
		// redirection ourselves when the window has none.
		if err = composite.NameWindowPixmapChecked(b.c, id, pix).Check(); err != nil {
			if err = composite.RedirectWindowChecked(b.c, id, composite.RedirectAutomatic).Check(); err == nil {
				err = composite.NameWindowPixmapChecked(b.c, id, pix).Check()
			}
		}
		if err == nil {
			defer x.FreePixmap(b.c, pix)
			drawable = x.Drawable(pix)
		}
	}
	if checkCovered && drawable == x.Drawable(id) {
		w, werr := b.window(id)
		wins, err := b.Windows()
		if werr == nil && err == nil {
			for _, other := range wins {
				if other.ID == uint32(id) {
					break
				}
				if other.OriginX < w.OriginX+w.LogicalW && other.OriginX+other.LogicalW > w.OriginX && other.OriginY < w.OriginY+w.LogicalH && other.OriginY+other.LogicalH > w.OriginY {
					return nil, fmt.Errorf("window %d is covered and has no XComposite pixmap", id)
				}
			}
		}
	}
	img, err := b.capture(ctx, drawable, width, height, visual)
	if err != nil {
		return nil, err
	}
	rgba, ok := img.(*image.RGBA)
	if !ok {
		rgba = image.NewRGBA(img.Bounds())
		draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	}
	return rgba, nil
}

func (b *xDesktop) CaptureWindow(ctx context.Context, w Window) (image.Image, error) {
	if w.Offscreen {
		return nil, fmt.Errorf("window %d is unmapped; restore it before capture", w.ID)
	}
	id := x.Window(w.ID)
	a, err := x.GetWindowAttributes(b.c, id).Reply()
	if err != nil {
		return nil, err
	}
	rgba, err := b.captureWindowPixmap(ctx, id, int(w.LogicalW), int(w.LogicalH), a.Visual, true)
	if err != nil {
		return nil, err
	}
	// Overlay any viewable override-redirect popups (context menus, dropdowns) owned
	// by the bound client so single-window screenshots see menu reactions and labels.
	if w.Beyond != (Size{}) {
		wide := image.NewRGBA(image.Rect(0, 0, rgba.Rect.Dx()+w.Beyond.W, rgba.Rect.Dy()+w.Beyond.H))
		draw.Draw(wide, rgba.Rect, rgba, image.Point{}, draw.Src)
		rgba = wide
	}
	wx, wy := int(math.Round(w.OriginX)), int(math.Round(w.OriginY))
	winRect := image.Rect(wx, wy, wx+rgba.Bounds().Dx(), wy+rgba.Bounds().Dy())
	for _, p := range b.clientPopups(w) {
		if image.Rect(p.x, p.y, p.x+p.w, p.y+p.h).Intersect(winRect).Empty() {
			continue
		}
		if pImg, err := b.captureWindowPixmap(ctx, p.id, p.w, p.h, p.visual, false); err == nil && pImg != nil {
			compositePopupImage(rgba, wx, wy, pImg, p.x, p.y)
		}
	}
	return rgba, nil
}

// Reach is how far past its right and bottom edges the menus and lists of w go, as far as the
// screen does.
func (b *xDesktop) Reach(w Window) Size {
	wx, wy := int(math.Round(w.OriginX)), int(math.Round(w.OriginY))
	own := image.Rect(wx, wy, wx+int(w.LogicalW), wy+int(w.LogicalH))
	all := own
	for _, p := range b.clientPopups(w) { // bottom to top: a submenu after its menu
		if r := image.Rect(p.x, p.y, p.x+p.w, p.y+p.h); r.Overlaps(all) {
			all = all.Union(r)
		}
	}
	all.Max.X, all.Max.Y = min(all.Max.X, int(b.screen.WidthInPixels)), min(all.Max.Y, int(b.screen.HeightInPixels))
	return Size{W: max(0, all.Max.X-own.Max.X), H: max(0, all.Max.Y-own.Max.Y)}
}

func (b *xDesktop) capture(ctx context.Context, src x.Drawable, width, height int, visual x.Visualid) (image.Image, error) {
	return b.captureRegion(ctx, src, 0, 0, width, height, visual)
}

func (b *xDesktop) captureRegion(ctx context.Context, src x.Drawable, ox, oy int16, width, height int, visual x.Visualid) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if width < 1 || height < 1 || int64(width)*int64(height) > 64<<20 {
		return nil, fmt.Errorf("invalid X11 image size %dx%d", width, height)
	}
	restore := func() {}
	if src == x.Drawable(b.root) {
		restore = b.hidePointers()
	}
	defer restore()
	reply, err := x.GetImage(b.c, x.ImageFormatZPixmap, src, ox, oy, uint16(width), uint16(height), ^uint32(0)).Reply()
	if err != nil {
		return nil, fmt.Errorf("capture X11 drawable: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var format x.Format
	for _, f := range b.setup.PixmapFormats {
		if f.Depth == reply.Depth {
			format = f
			break
		}
	}
	for _, depth := range b.screen.AllowedDepths {
		for _, v := range depth.Visuals {
			if v.VisualId == visual {
				return decodeXImage(reply.Data, width, height, format, v, b.setup.ImageByteOrder)
			}
		}
	}
	return nil, fmt.Errorf("unknown X11 visual %d", visual)
}

// ZPixmap rows include server padding. TrueColor masks define channel order,
// independent of the byte order and depth of the VNC server.
func decodeXImage(data []byte, width, height int, f x.Format, v x.VisualInfo, order byte) (*image.RGBA, error) {
	pad, n := int(f.ScanlinePad)/8, int(f.BitsPerPixel)/8
	if pad == 0 || n < 2 || n > 4 || v.Class != x.VisualClassTrueColor || v.RedMask == 0 || v.GreenMask == 0 || v.BlueMask == 0 {
		return nil, fmt.Errorf("unsupported X11 visual %d at %d bpp", v.VisualId, f.BitsPerPixel)
	}
	stride := (width*n + pad - 1) / pad * pad
	if len(data) < stride*height {
		return nil, errors.New("short X11 image")
	}
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	red, green, blue := bits.TrailingZeros32(v.RedMask), bits.TrailingZeros32(v.GreenMask), bits.TrailingZeros32(v.BlueMask)
	for y := 0; y < height; y++ {
		row := data[y*stride:]
		dst := out.Pix[y*out.Stride:]
		for i := 0; i < width; i++ {
			var p uint32
			if order == x.ImageOrderLSBFirst {
				for j := n - 1; j >= 0; j-- {
					p = p<<8 | uint32(row[i*n+j])
				}
			} else {
				for j := 0; j < n; j++ {
					p = p<<8 | uint32(row[i*n+j])
				}
			}
			dst[i*4+0] = byte(((p & v.RedMask) >> red) * 255 / (v.RedMask >> red))
			dst[i*4+1] = byte(((p & v.GreenMask) >> green) * 255 / (v.GreenMask >> green))
			dst[i*4+2] = byte(((p & v.BlueMask) >> blue) * 255 / (v.BlueMask >> blue))
			dst[i*4+3] = 255
		}
	}
	return out, nil
}
