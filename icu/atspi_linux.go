//go:build linux

package icu

import (
	"context"
	"errors"
	"math"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/godbus/dbus/v5"
)

const (
	atspiBusName      = "org.a11y.Bus"
	atspiBusPath      = dbus.ObjectPath("/org/a11y/bus")
	atspiRegistryName = "org.a11y.atspi.Registry"
	atspiRootPath     = dbus.ObjectPath("/org/a11y/atspi/accessible/root")

	atspiIfaceAccessible   = "org.a11y.atspi.Accessible"
	atspiIfaceComponent    = "org.a11y.atspi.Component"
	atspiIfaceAction       = "org.a11y.atspi.Action"
	atspiIfaceEditableText = "org.a11y.atspi.EditableText"
	atspiIfaceText         = "org.a11y.atspi.Text"
	atspiIfaceValue        = "org.a11y.atspi.Value"

	atspiCoordScreen uint32 = 0
	atspiCoordWindow uint32 = 1
)

// atspiRef is the D-Bus (so) struct identifying one accessible object.
type atspiRef struct {
	Bus  string
	Path dbus.ObjectPath
}

type atspiClient struct {
	conn *dbus.Conn
	// An app that is stuck, or a bus without a registry, answers after 25 s or never: what
	// accessibility has not done by then is left to the pointer and the keys.
	ctx    context.Context
	cancel context.CancelFunc
}

const atspiLimit = 1500 * time.Millisecond

func newATSPI(conn *dbus.Conn) *atspiClient {
	ctx, cancel := context.WithTimeout(context.Background(), atspiLimit)
	return &atspiClient{conn: conn, ctx: ctx, cancel: cancel}
}

// allow gives what follows so long in place of the usual limit.
func (a *atspiClient) allow(d time.Duration) {
	a.cancel()
	a.ctx, a.cancel = context.WithTimeout(context.Background(), d)
}

// noATSPI is said where the desktop has no accessibility service.
const noATSPI = "this desktop has no accessibility service (at-spi2-core)"

func (a *atspiClient) call(ref atspiRef, method string, args ...any) *dbus.Call {
	return a.conn.Object(ref.Bus, ref.Path).CallWithContext(a.ctx, method, 0, args...)
}

func (a *atspiClient) property(ref atspiRef, name string) (dbus.Variant, error) {
	var v dbus.Variant
	i := strings.LastIndexByte(name, '.')
	err := a.call(ref, "org.freedesktop.DBus.Properties.Get", name[:i], name[i+1:]).Store(&v)
	return v, err
}

var (
	atspiWakeOnce sync.Once
)

func wakeATSPISession(session *dbus.Conn) {
	atspiWakeOnce.Do(func() {
		obj := session.Object(atspiBusName, atspiBusPath)
		// Wake lazy Chromium/Electron/GTK accessibility trees.
		// Ignore errors: at-spi2-core 2.62+ removed ScreenReaderEnabled in favor of desktop settings.
		_ = obj.Call("org.freedesktop.DBus.Properties.Set", 0, "org.a11y.Status", "IsEnabled", dbus.MakeVariant(true)).Err
		_ = obj.Call("org.freedesktop.DBus.Properties.Set", 0, "org.a11y.Status", "ScreenReaderEnabled", dbus.MakeVariant(true)).Err
	})
}

func openATSPI() (*atspiClient, error) {
	addr := strings.TrimSpace(hostEnv("AT_SPI_BUS_ADDRESS"))
	if addr == "" {
		session, err := dbus.SessionBusPrivate()
		if bus := hostEnv("DBUS_SESSION_BUS_ADDRESS"); bus != "" && bus != os.Getenv("DBUS_SESSION_BUS_ADDRESS") {
			session, err = dbus.Dial(bus) // the desktop's own bus, not this process's
		}
		if err != nil {
			return nil, err
		}
		if err := session.Auth(nil); err != nil {
			_ = session.Close()
			return nil, err
		}
		if err := session.Hello(); err != nil {
			_ = session.Close()
			return nil, err
		}
		defer session.Close()

		wakeATSPISession(session)

		if err := session.Object(atspiBusName, atspiBusPath).Call("org.a11y.Bus.GetAddress", 0).Store(&addr); err != nil {
			return nil, err
		}
	}
	if addr == "" {
		return nil, errors.New("empty AT-SPI2 bus address")
	}
	a11y, err := dbus.Dial(addr)
	if err != nil {
		return nil, err
	}
	if err := a11y.Auth(nil); err != nil {
		_ = a11y.Close()
		return nil, err
	}
	if err := a11y.Hello(); err != nil {
		_ = a11y.Close()
		return nil, err
	}
	return newATSPI(a11y), nil
}

func (a *atspiClient) Close() error {
	if a != nil && a.conn != nil {
		a.cancel()
		return a.conn.Close()
	}
	return nil
}

func (a *atspiClient) getChildren(ref atspiRef) ([]atspiRef, error) {
	var children []atspiRef
	if err := a.call(ref, atspiIfaceAccessible+".GetChildren").Store(&children); err != nil {
		return nil, err
	}
	return children, nil
}

func (a *atspiClient) getParent(ref atspiRef) (atspiRef, bool) {
	v, err := a.property(ref, atspiIfaceAccessible+".Parent")
	if err != nil {
		return atspiRef{}, false
	}
	switch p := v.Value().(type) {
	case atspiRef:
		if p.Bus == "" || p.Path == "" || p.Path == "/org/a11y/atspi/null" {
			return atspiRef{}, false
		}
		return p, true
	case []any:
		if len(p) == 2 {
			bus, ok1 := p[0].(string)
			path, ok2 := p[1].(dbus.ObjectPath)
			if ok1 && ok2 && bus != "" && path != "" && path != "/org/a11y/atspi/null" {
				return atspiRef{Bus: bus, Path: path}, true
			}
		}
	}
	return atspiRef{}, false
}

func (a *atspiClient) getName(ref atspiRef) string {
	v, err := a.property(ref, atspiIfaceAccessible+".Name")
	if err != nil {
		return ""
	}
	s, _ := v.Value().(string)
	return s
}

func (a *atspiClient) getRoleName(ref atspiRef) string {
	var role string
	if err := a.call(ref, atspiIfaceAccessible+".GetRoleName").Store(&role); err != nil {
		return ""
	}
	return strings.ToLower(role)
}

func (a *atspiClient) getInterfaces(ref atspiRef) []string {
	var ifaces []string
	_ = a.call(ref, atspiIfaceAccessible+".GetInterfaces").Store(&ifaces)
	return ifaces
}

func (a *atspiClient) hasInterface(ref atspiRef, want string) bool {
	for _, s := range a.getInterfaces(ref) {
		if s == want {
			return true
		}
	}
	return false
}

func (a *atspiClient) busPID(busName string) int32 {
	var pid uint32
	if err := a.conn.BusObject().CallWithContext(a.ctx, "org.freedesktop.DBus.GetConnectionUnixProcessID", 0, busName).Store(&pid); err != nil {
		return 0
	}
	return int32(pid)
}

type atspiExtents struct {
	X, Y, W, H int32
}

func (a *atspiClient) getExtents(ref atspiRef, coord uint32) (atspiExtents, bool) {
	var ext atspiExtents
	if err := a.call(ref, atspiIfaceComponent+".GetExtents", coord).Store(&ext); err != nil {
		return atspiExtents{}, false
	}
	return ext, true
}

func (a *atspiClient) accessibleAtPoint(ref atspiRef, x, y int32, coord uint32) (atspiRef, bool) {
	var out atspiRef
	if err := a.call(ref, atspiIfaceComponent+".GetAccessibleAtPoint", x, y, coord).Store(&out); err != nil {
		return atspiRef{}, false
	}
	if out.Bus == "" || out.Path == "" || out.Path == "/org/a11y/atspi/null" {
		return atspiRef{}, false
	}
	return out, true
}

// Windows lists accessible top-level application frames via AT-SPI2.
// Used on Wayland where X11 EWMH window lists are unavailable.
func (a *atspiClient) Windows() ([]Window, error) {
	apps, err := a.getChildren(atspiRef{Bus: atspiRegistryName, Path: atspiRootPath})
	if err != nil {
		return nil, err
	}
	var out []Window
	var seq uint32 = 1
	for _, app := range apps {
		appName := a.getName(app)
		pid := a.busPID(app.Bus)
		wins, err := a.getChildren(app)
		if err != nil {
			continue
		}
		for _, w := range wins {
			ext, ok := a.getExtents(w, atspiCoordScreen)
			if !ok || ext.W < 40 || ext.H < 40 {
				// On Wayland, screen extents may be (0,0,W,H) or window-relative.
				ext, ok = a.getExtents(w, atspiCoordWindow)
				if !ok || ext.W < 40 || ext.H < 40 {
					continue
				}
			}
			out = append(out, Window{
				ID:       seq,
				PID:      pid,
				App:      appName,
				Title:    a.getName(w),
				OriginX:  float64(ext.X),
				OriginY:  float64(ext.Y),
				LogicalW: float64(ext.W),
				LogicalH: float64(ext.H),
				PixelW:   int(ext.W),
				PixelH:   int(ext.H),
				Scale:    1,
			})
			seq++
		}
	}
	return out, nil
}

// findWindow locates the AT-SPI2 top-level window matching win (by PID and
// best match on title or geometry).
func (a *atspiClient) findWindow(win Window) (atspiRef, bool) {
	apps, err := a.getChildren(atspiRef{Bus: atspiRegistryName, Path: atspiRootPath})
	if err != nil {
		return atspiRef{}, false
	}
	var fallback atspiRef
	for _, app := range apps {
		if win.PID > 0 {
			if pid := a.busPID(app.Bus); pid != 0 && pid != win.PID {
				continue
			}
		} else if win.App != "" && !strings.EqualFold(a.getName(app), win.App) {
			continue
		}
		wins, err := a.getChildren(app)
		if err != nil {
			continue
		}
		for _, w := range wins {
			title := a.getName(w)
			if win.Title != "" && title == win.Title {
				return w, true
			}
			if ext, ok := a.getExtents(w, atspiCoordScreen); ok {
				if math.Abs(float64(ext.W)-win.LogicalW) <= 8 && math.Abs(float64(ext.H)-win.LogicalH) <= 8 {
					return w, true
				}
			}
			if fallback.Bus == "" {
				fallback = w
			}
		}
	}
	return fallback, fallback.Bus != ""
}

// deepestAtPoint walks down via GetAccessibleAtPoint to the deepest child under pt.
func (a *atspiClient) deepestAtPoint(winRef atspiRef, win Window, pt FloatPoint) (atspiRef, bool) {
	sx, sy := int32(math.Round(pt.X)), int32(math.Round(pt.Y))
	wx, wy := int32(math.Round(pt.X-win.OriginX)), int32(math.Round(pt.Y-win.OriginY))

	coord := atspiCoordScreen
	cx, cy := sx, sy
	cur, ok := a.accessibleAtPoint(winRef, cx, cy, coord)
	if !ok {
		coord = atspiCoordWindow
		cx, cy = wx, wy
		cur, ok = a.accessibleAtPoint(winRef, cx, cy, coord)
		if !ok {
			return atspiRef{}, false
		}
	}
	for depth := 0; depth < 16; depth++ {
		next, ok := a.accessibleAtPoint(cur, cx, cy, coord)
		if !ok || (next.Bus == cur.Bus && next.Path == cur.Path) {
			break
		}
		cur = next
	}
	return cur, true
}

var atspiWholeRoles = map[string]bool{
	"application": true, "frame": true, "window": true, "dialog": true,
	"panel": true, "filler": true, "scroll pane": true, "document web": true,
	"document frame": true, "viewport": true, "layered pane": true,
}

var atspiTextRoles = map[string]bool{
	"entry": true, "text": true, "password text": true, "combo box": true,
}

var atspiControlRoles = map[string]bool{
	"push button": true, "toggle button": true, "check box": true, "radio button": true,
	"link": true, "menu item": true, "check menu item": true, "radio menu item": true,
	"menu": true, "page tab": true, "list item": true, "tree item": true, "table cell": true,
}

// PressAt invokes the primary AT-SPI2 Action on the control under pt in win.
func (a *atspiClient) PressAt(win Window, pt FloatPoint) (bool, error) {
	winRef, ok := a.findWindow(win)
	if !ok {
		return false, nil
	}
	el, ok := a.deepestAtPoint(winRef, win, pt)
	if !ok {
		return false, nil
	}
	limit := win.LogicalW * win.LogicalH / 4
	cur := el
	var candidate atspiRef
	var candAction int32 = -1
	for depth := 0; depth < 6; depth++ {
		role := a.getRoleName(cur)
		if atspiTextRoles[role] || atspiOptionRoles[role] && a.ofDropdown(cur) {
			return false, nil
		}
		if atspiWholeRoles[role] {
			break
		}
		if ext, ok := a.getExtents(cur, atspiCoordScreen); ok && ext.W > 0 && ext.H > 0 {
			if float64(ext.W)*float64(ext.H) > limit {
				break
			}
		}
		if a.hasInterface(cur, atspiIfaceAction) {
			if idx, ok := a.pickAction(cur); ok {
				if atspiControlRoles[role] {
					candidate, candAction = cur, idx
					break
				}
				if candidate.Bus == "" {
					candidate, candAction = cur, idx
				}
			}
		}
		parent, ok := a.getParent(cur)
		if !ok {
			break
		}
		cur = parent
	}
	if candidate.Bus == "" || candAction < 0 {
		return false, nil
	}
	if a.hasInterface(candidate, atspiIfaceComponent) {
		_ = a.call(candidate, atspiIfaceComponent+".ScrollTo", atspiAnywhere).Err
	}
	var done bool
	if err := a.call(candidate, atspiIfaceAction+".DoAction", candAction).Store(&done); err != nil || !done {
		return false, nil
	}
	return true, nil
}

var atspiOptionRoles = map[string]bool{"menu item": true, "list item": true, "option": true, "menu": true, "list box": true}

// ofDropdown: an action on a native dropdown of a page, or on an option of it, ends Firefox's
// page process (153.6 ESR, 2026-12-29). The pointer and the keys do not.
func (a *atspiClient) ofDropdown(ref atspiRef) bool {
	_, ok := a.up(ref, 4, func(_ atspiRef, role string) bool { return role == "combo box" })
	return ok
}

type atspiActionDesc struct {
	Name        string
	Description string
	KeyBinding  string
}

func (a *atspiClient) pickAction(ref atspiRef) (int32, bool) {
	var actions []atspiActionDesc
	if err := a.call(ref, atspiIfaceAction+".GetActions").Store(&actions); err == nil && len(actions) > 0 {
		for i, act := range actions {
			n := strings.ToLower(act.Name)
			if n == "click" || n == "press" || n == "activate" || n == "toggle" || n == "jump" || n == "open" {
				return int32(i), true
			}
		}
		return 0, true
	}
	v, err := a.property(ref, atspiIfaceAction+".NActions")
	if err == nil {
		if n, ok := v.Value().(int32); ok && n > 0 {
			return 0, true
		}
	}
	return -1, false
}

// TypeAt writes text directly into the AT-SPI2 EditableText control under pt,
// solving GTK/Qt/Chromium/Wayland background typing without keyboard events.
func (a *atspiClient) TypeAt(win Window, pt FloatPoint, text string) (bool, error) {
	if text == "" {
		return false, nil
	}
	winRef, ok := a.findWindow(win)
	if !ok {
		return false, nil
	}
	el, ok := a.deepestAtPoint(winRef, win, pt)
	if !ok {
		return false, nil
	}
	cur, ok := a.up(el, 6, func(ref atspiRef, _ string) bool { return a.hasInterface(ref, atspiIfaceEditableText) })
	if !ok {
		return false, nil
	}
	before, readable := a.text(cur)
	pos := int32(-1)
	if v, err := a.property(cur, atspiIfaceText+".CaretOffset"); err == nil {
		pos, _ = v.Value().(int32)
	}
	if pos < 0 {
		pos = int32(utf8.RuneCountInString(before))
	}
	// What is selected is typed over.
	var n int32
	if a.call(cur, atspiIfaceText+".GetNSelections").Store(&n) == nil && n > 0 {
		var from, to int32
		if a.call(cur, atspiIfaceText+".GetSelection", int32(0)).Store(&from, &to) == nil && to > from {
			var done bool
			if a.call(cur, atspiIfaceEditableText+".DeleteText", from, to).Store(&done) == nil && done {
				pos = from
				before, readable = a.text(cur)
			}
		}
	}
	var done bool
	if err := a.call(cur, atspiIfaceEditableText+".InsertText", pos, text, int32(len(text))).Store(&done); err != nil || !done {
		return false, nil
	}
	if !readable {
		return true, nil
	}
	// Firefox answers yes and writes nothing: then the keys do it.
	for deadline := time.Now().Add(300 * time.Millisecond); ; time.Sleep(25 * time.Millisecond) {
		if now, ok := a.text(cur); ok && now != before {
			return true, nil
		}
		if time.Now().After(deadline) {
			return false, nil
		}
	}
}

// up is ref, or the nearest of the few above it, that is as ok says, not past a page or window.
func (a *atspiClient) up(ref atspiRef, most int, ok func(ref atspiRef, role string) bool) (atspiRef, bool) {
	for range most {
		role := a.getRoleName(ref)
		if ok(ref, role) {
			return ref, true
		}
		if atspiWholeRoles[role] {
			break
		}
		parent, has := a.getParent(ref)
		if !has {
			break
		}
		ref = parent
	}
	return atspiRef{}, false
}

func (a *atspiClient) text(ref atspiRef) (string, bool) {
	var s string
	err := a.call(ref, atspiIfaceText+".GetText", int32(0), int32(-1)).Store(&s)
	return s, err == nil
}

// atspiAnywhere scrolls no more than it takes to have the thing in view.
const atspiAnywhere = uint32(6)

// The states of AT-SPI used here, by their bit.
const (
	atspiChecked    = 4
	atspiFocused    = 12
	atspiHorizontal = 14
	atspiPressed    = 20
	atspiSelected   = 23
)

func (a *atspiClient) has(ref atspiRef, state int) bool {
	var bits []uint32
	if a.call(ref, atspiIfaceAccessible+".GetState").Store(&bits) != nil || len(bits) <= state/32 {
		return false
	}
	return bits[state/32]>>(state%32)&1 == 1
}

var atspiCheckRoles = map[string]bool{
	"check box": true, "radio button": true, "toggle button": true, "switch": true,
	"check menu item": true, "radio menu item": true,
}

// at is the window's element under pt.
func (a *atspiClient) at(win Window, pt FloatPoint) (atspiRef, bool) {
	w, ok := a.findWindow(win)
	if !ok {
		return atspiRef{}, false
	}
	return a.deepestAtPoint(w, win, pt)
}

// ReadAt tells what the control under pt holds.
func (a *atspiClient) ReadAt(win Window, pt FloatPoint) (Control, bool) {
	el, ok := a.at(win, pt)
	if !ok {
		return Control{}, false
	}
	var role string
	el, ok = a.up(el, 4, func(_ atspiRef, r string) bool {
		role = r
		return atspiTextRoles[r] || atspiCheckRoles[r]
	})
	switch {
	case !ok:
		return Control{}, false
	case atspiCheckRoles[role]:
		on := map[bool]string{true: "on", false: "off"}
		return Control{Kind: "check", Value: on[a.has(el, atspiChecked) || role == "toggle button" && a.has(el, atspiPressed)]}, true
	case role == "combo box":
		opts, at := a.options(el)
		if at >= 0 {
			return Control{Kind: "choice", Value: opts[at].name}, true
		}
		v, ok := a.text(el)
		return Control{Kind: "choice", Value: v}, ok && v != ""
	}
	v, ok := a.text(el)
	return Control{Kind: "field", Value: v, Secret: role == "password text"}, ok
}

type atspiOption struct {
	ref  atspiRef
	name string
}

// options are those of a dropdown, and which is chosen (-1: not told).
func (a *atspiClient) options(box atspiRef) (opts []atspiOption, chosen int) {
	chosen = -1
	var walk func(ref atspiRef, depth int)
	walk = func(ref atspiRef, depth int) {
		kids, err := a.getChildren(ref)
		if err != nil || depth > 3 {
			return
		}
		for _, k := range kids {
			switch a.getRoleName(k) {
			case "menu item", "list item", "option", "check menu item", "radio menu item":
				if a.has(k, atspiSelected) {
					chosen = len(opts)
				}
				opts = append(opts, atspiOption{k, strings.TrimSpace(a.getName(k))})
			default:
				walk(k, depth+1)
			}
		}
	}
	walk(box, 0)
	return opts, chosen
}

// FindText looks through the window's content for an element that says text, the shortest that
// does, brings it into view and tells its middle on the screen.
func (a *atspiClient) FindText(win Window, text string, near FloatPoint) (FloatPoint, bool) {
	best, ok := a.saying(win, text, near)
	if !ok { // an app builds its tree once first asked for it
		time.Sleep(600 * time.Millisecond)
		if best, ok = a.saying(win, text, near); !ok {
			return FloatPoint{}, false
		}
	}
	_ = a.call(best, atspiIfaceComponent+".ScrollTo", atspiAnywhere).Err
	time.Sleep(150 * time.Millisecond)
	e, ok := a.getExtents(best, atspiCoordScreen)
	return FloatPoint{X: float64(e.X) + float64(e.W)/2, Y: float64(e.Y) + float64(e.H)/2}, ok && e.W > 0
}

func (a *atspiClient) saying(win Window, text string, near FloatPoint) (best atspiRef, ok bool) {
	root, ok := a.findWindow(win)
	if !ok {
		return best, false
	}
	want := strings.ToLower(strings.TrimSpace(text))
	least := math.MaxFloat64
	left := 6000
	queue := []atspiRef{root}
	for len(queue) > 0 && left > 0 && a.ctx.Err() == nil {
		ref := queue[0]
		queue = queue[1:]
		kids, err := a.getChildren(ref)
		if err != nil {
			continue
		}
		for _, k := range kids {
			left--
			says := a.getName(k)
			if says == "" {
				says, _ = a.text(k)
			}
			if low := strings.ToLower(strings.TrimSpace(says)); strings.Contains(low, want) {
				if e, ok := a.getExtents(k, atspiCoordScreen); ok && e.W > 0 && e.H > 0 {
					d := float64(len(low)-len(want))*1000 + math.Abs(float64(e.Y)-near.Y) + math.Abs(float64(e.X)-near.X)
					if d < least {
						least, best = d, k
					}
				}
			}
			queue = append(queue, k)
		}
	}
	return best, best.Bus != ""
}

// Scroll moves what is under pt by ticks without the pointer: by the scroll bar of what holds it
// (GTK), or else by asking the thing there to be elsewhere (a page in Firefox). It reports
// whether anything moved.
func (a *atspiClient) Scroll(win Window, pt FloatPoint, dx, dy int) bool {
	el, ok := a.at(win, pt)
	if !ok {
		return false
	}
	return a.turnBars(el, dx, dy) || a.carry(el, dx, dy)
}

// turnBars turns the scroll bars of the nearest thing around ref that has one to turn.
func (a *atspiClient) turnBars(ref atspiRef, dx, dy int) (moved bool) {
	for range 12 {
		kids, _ := a.getChildren(ref)
		if len(kids) > 16 {
			kids = nil // a list's rows: bars are beside one or two things, and asking each takes too long
		}
		for _, k := range kids {
			if a.getRoleName(k) != "scroll bar" {
				continue
			}
			ticks := dy
			if a.has(k, atspiHorizontal) {
				ticks = dx
			}
			if ticks != 0 && a.turnBar(k, ticks) {
				moved = true
			}
		}
		parent, ok := a.getParent(ref)
		if moved || !ok {
			break
		}
		ref = parent
	}
	return moved
}

func (a *atspiClient) turnBar(bar atspiRef, ticks int) bool {
	number := func(name string) float64 {
		v, err := a.property(bar, atspiIfaceValue+"."+name)
		n, ok := v.Value().(float64)
		if err != nil || !ok {
			return math.NaN()
		}
		return n
	}
	at, lo, hi := number("CurrentValue"), number("MinimumValue"), number("MaximumValue")
	// A tick of the wheel is three steps, of lines or of pixels as the bar counts.
	step := 3 * number("MinimumIncrement")
	if !(step > 0) {
		step = 50
	}
	to := max(lo, min(hi, at-float64(ticks)*step)) // ticks below zero go down, where values grow
	if math.IsNaN(to) || to == at {
		return false
	}
	return a.call(bar, "org.freedesktop.DBus.Properties.Set", atspiIfaceValue, "CurrentValue", dbus.MakeVariant(to)).Err == nil
}

// carry asks the thing at ref to be so many ticks from where it is: a page scrolls to have it there.
func (a *atspiClient) carry(ref atspiRef, dx, dy int) bool {
	const tick = 50
	was, ok := a.getExtents(ref, atspiCoordScreen)
	if !ok {
		return false
	}
	var done bool
	if a.call(ref, atspiIfaceComponent+".ScrollToPoint", atspiCoordScreen, was.X+int32(dx*tick), was.Y+int32(dy*tick)).Store(&done) != nil || !done {
		return false
	}
	for range 5 { // the page's own process moves it a moment later
		time.Sleep(40 * time.Millisecond)
		if now, ok := a.getExtents(ref, atspiCoordScreen); ok && now != was {
			return true
		}
	}
	return false
}
