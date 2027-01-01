//go:build linux

package icu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// waylandBackend supports Linux Wayland sessions without hijacking the user's
// primary seat0 cursor:
//   - AT-SPI2 over D-Bus for clicks and text entry across GNOME, KDE, Sway, and Hyprland.
//   - ext-transient-seat-v1 + zwlr_virtual_pointer_v1 for independent pointer input on wlroots.
//   - Hyprland `hyprctl dispatch sendshortcut` for background keyboard shortcuts.
//   - grim for screen/window capture on wlroots/Hyprland.
type waylandBackend struct {
	sockPath  string
	mu        sync.Mutex
	hyprAddrs map[uint32]string
}

func newWaylandBackend() (Backend, error) {
	sock, err := waylandSocketPath()
	if err != nil {
		return nil, err
	}
	return &waylandBackend{sockPath: sock, hyprAddrs: map[uint32]string{}}, nil
}

func (b *waylandBackend) Permissions() Permissions {
	return Permissions{ScreenRecording: true, Accessibility: true}
}

func (b *waylandBackend) Displays() ([]Display, error) {
	if ds := waylandHyprDisplays(); len(ds) > 0 {
		return ds, nil
	}
	if ds := waylandSwayDisplays(); len(ds) > 0 {
		return ds, nil
	}
	return []Display{{
		Index: 0, ID: 1, Main: true,
		LogicalW: 1920, LogicalH: 1080, PixelW: 1920, PixelH: 1080, Scale: 1,
	}}, nil
}

func waylandHyprDisplays() []Display {
	if hostEnv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		return nil
	}
	out, err := exec.Command("hyprctl", "monitors", "-j").Output()
	if err != nil {
		return nil
	}
	var mons []struct {
		ID      int     `json:"id"`
		X       int     `json:"x"`
		Y       int     `json:"y"`
		Width   int     `json:"width"`
		Height  int     `json:"height"`
		Scale   float64 `json:"scale"`
		Focused bool    `json:"focused"`
	}
	if err := json.Unmarshal(out, &mons); err != nil || len(mons) == 0 {
		return nil
	}
	ds := make([]Display, 0, len(mons))
	for i, m := range mons {
		sc := m.Scale
		if sc <= 0 {
			sc = 1
		}
		ds = append(ds, Display{
			Index: i, ID: uint32(m.ID + 1), Main: m.Focused || i == 0,
			OriginX: float64(m.X), OriginY: float64(m.Y),
			LogicalW: float64(m.Width) / sc, LogicalH: float64(m.Height) / sc,
			PixelW: m.Width, PixelH: m.Height, Scale: sc,
		})
	}
	return ds
}

func waylandSwayDisplays() []Display {
	if hostEnv("SWAYSOCK") == "" {
		return nil
	}
	out, err := exec.Command("swaymsg", "-t", "get_outputs").Output()
	if err != nil {
		return nil
	}
	var outs []struct {
		Active  bool    `json:"active"`
		Focused bool    `json:"focused"`
		Scale   float64 `json:"scale"`
		Rect    struct {
			X, Y, Width, Height int
		} `json:"rect"`
	}
	if err := json.Unmarshal(out, &outs); err != nil {
		return nil
	}
	var ds []Display
	for _, o := range outs {
		if !o.Active || o.Rect.Width <= 0 || o.Rect.Height <= 0 {
			continue
		}
		sc := o.Scale
		if sc <= 0 {
			sc = 1
		}
		ds = append(ds, Display{
			Index: len(ds), ID: uint32(len(ds) + 1), Main: o.Focused || len(ds) == 0,
			OriginX: float64(o.Rect.X), OriginY: float64(o.Rect.Y),
			LogicalW: float64(o.Rect.Width), LogicalH: float64(o.Rect.Height),
			PixelW: int(math.Round(float64(o.Rect.Width) * sc)),
			PixelH: int(math.Round(float64(o.Rect.Height) * sc)),
			Scale:  sc,
		})
	}
	return ds
}

func (b *waylandBackend) Windows() ([]Window, error)    { return b.listWindows(false) }
func (b *waylandBackend) AllWindows() ([]Window, error) { return b.listWindows(true) }

func (b *waylandBackend) listWindows(all bool) ([]Window, error) {
	if wins := b.hyprWindows(all); len(wins) > 0 {
		return wins, nil
	}
	if wins := waylandSwayWindows(all); len(wins) > 0 {
		return wins, nil
	}
	a, err := openATSPI()
	if err != nil {
		return nil, fmt.Errorf("wayland window listing requires Sway, Hyprland, or AT-SPI2: %w", err)
	}
	defer a.Close()
	return a.Windows()
}

func (b *waylandBackend) hyprWindows(all bool) []Window {
	if hostEnv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		return nil
	}
	out, err := exec.Command("hyprctl", "clients", "-j").Output()
	if err != nil {
		return nil
	}
	var clients []struct {
		Address string `json:"address"`
		Mapped  bool   `json:"mapped"`
		Hidden  bool   `json:"hidden"`
		At      [2]int `json:"at"`
		Size    [2]int `json:"size"`
		Class   string `json:"class"`
		Title   string `json:"title"`
		PID     int32  `json:"pid"`
	}
	if err := json.Unmarshal(out, &clients); err != nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var wins []Window
	for i, c := range clients {
		off := !c.Mapped || c.Hidden
		if !all && off {
			continue
		}
		if c.Size[0] < 40 || c.Size[1] < 40 {
			continue
		}
		id := uint32(i + 1)
		if addr := strings.TrimPrefix(c.Address, "0x"); addr != "" {
			if parsed, err := strconv.ParseUint(addr, 16, 64); err == nil && parsed != 0 {
				id = uint32(parsed)
			}
		}
		b.hyprAddrs[id] = c.Address
		wins = append(wins, Window{
			Offscreen: off, ID: id, PID: c.PID, App: c.Class, Title: c.Title,
			OriginX: float64(c.At[0]), OriginY: float64(c.At[1]),
			LogicalW: float64(c.Size[0]), LogicalH: float64(c.Size[1]),
			PixelW: c.Size[0], PixelH: c.Size[1], Scale: 1,
		})
	}
	return wins
}

type swayNode struct {
	ID      uint32                            `json:"id"`
	PID     int32                             `json:"pid"`
	Name    string                            `json:"name"`
	AppID   string                            `json:"app_id"`
	Visible bool                              `json:"visible"`
	Rect    struct{ X, Y, Width, Height int } `json:"rect"`
	Nodes   []swayNode                        `json:"nodes"`
	Float   []swayNode                        `json:"floating_nodes"`
}

func waylandSwayWindows(all bool) []Window {
	if hostEnv("SWAYSOCK") == "" {
		return nil
	}
	out, err := exec.Command("swaymsg", "-t", "get_tree").Output()
	if err != nil {
		return nil
	}
	var root swayNode
	if err := json.Unmarshal(out, &root); err != nil {
		return nil
	}
	var wins []Window
	var walk func(n swayNode)
	walk = func(n swayNode) {
		if n.PID > 0 && n.Rect.Width >= 40 && n.Rect.Height >= 40 && (all || n.Visible) {
			wins = append(wins, Window{
				Offscreen: !n.Visible, ID: n.ID, PID: n.PID, App: n.AppID, Title: n.Name,
				OriginX: float64(n.Rect.X), OriginY: float64(n.Rect.Y),
				LogicalW: float64(n.Rect.Width), LogicalH: float64(n.Rect.Height),
				PixelW: n.Rect.Width, PixelH: n.Rect.Height, Scale: 1,
			})
		}
		for _, c := range n.Nodes {
			walk(c)
		}
		for _, c := range n.Float {
			walk(c)
		}
	}
	walk(root)
	return wins
}

func (b *waylandBackend) Capture(ctx context.Context, d Display) (image.Image, error) {
	geom := fmt.Sprintf("%d,%d %dx%d", int(d.OriginX), int(d.OriginY), int(d.LogicalW), int(d.LogicalH))
	return grimCapture(ctx, geom)
}

func (b *waylandBackend) CaptureWindow(ctx context.Context, w Window) (image.Image, error) {
	if w.Offscreen {
		return nil, fmt.Errorf("wayland window %d is offscreen; capture requires visible surface or CDP", w.ID)
	}
	geom := fmt.Sprintf("%d,%d %dx%d", int(w.OriginX), int(w.OriginY), int(w.LogicalW), int(w.LogicalH))
	return grimCapture(ctx, geom)
}

func grimCapture(ctx context.Context, geom string) (image.Image, error) {
	grim, err := exec.LookPath("grim")
	if err != nil {
		return nil, errors.New("wayland screenshot requires `grim` (wlroots/Sway/Hyprland)")
	}
	args := []string{"-t", "png"}
	if geom != "" {
		args = append(args, "-g", geom)
	}
	args = append(args, "-")
	out, err := exec.CommandContext(ctx, grim, args...).Output()
	if err != nil {
		return nil, fmt.Errorf("grim capture failed: %w", err)
	}
	img, _, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		return nil, fmt.Errorf("decode grim png: %w", err)
	}
	return img, nil
}

func (b *waylandBackend) onePointer() {}

func (b *waylandBackend) Input(w Window, _ *Cursor) (Input, error) {
	b.mu.Lock()
	addr := b.hyprAddrs[w.ID]
	b.mu.Unlock()
	ds, _ := b.Displays()
	var sw, sh uint32 = 1920, 1080
	for _, d := range ds {
		ex := uint32(d.OriginX + d.LogicalW)
		ey := uint32(d.OriginY + d.LogicalH)
		if ex > sw {
			sw = ex
		}
		if ey > sh {
			sh = ey
		}
	}
	return &waylandInput{backend: b, win: w, hyprAddr: addr, screenW: sw, screenH: sh}, nil
}

type waylandInput struct {
	backend    *waylandBackend
	win        Window
	hyprAddr   string
	screenW    uint32
	screenH    uint32
	vptr       *wlTransientPointer
	vptrTried  bool
	vptrErr    error
	lastMethod string
}

func (in *waylandInput) Point(FloatPoint, bool)  {}
func (in *waylandInput) Hold([]Modifier)         {}
func (in *waylandInput) LastInputMethod() string { return in.lastMethod }

func (in *waylandInput) Done() {
	if in.vptr != nil {
		_ = in.vptr.Close()
		in.vptr = nil
	}
}

func (in *waylandInput) ensureTransientPointer() (*wlTransientPointer, error) {
	if !in.vptrTried {
		in.vptrTried = true
		in.vptr, in.vptrErr = openWLTransientPointer(in.backend.sockPath, in.screenW, in.screenH)
	}
	if in.vptr == nil {
		return nil, fmt.Errorf("wayland pointer input requires ext-transient-seat-v1 (Sway/River/Labwc): %v", in.vptrErr)
	}
	return in.vptr, nil
}

func (in *waylandInput) Press(pt FloatPoint) (bool, error) {
	_, ok, err := in.PressNamed(pt)
	return ok, err
}

func (in *waylandInput) PressNamed(pt FloatPoint) (string, bool, error) {
	a, err := openATSPI()
	if err != nil {
		return "", false, nil
	}
	defer a.Close()
	ok, err := a.PressAt(in.win, pt)
	if err != nil || !ok {
		return "", false, nil
	}
	in.lastMethod = "atspi_action"
	return "atspi_action", true, nil
}

func (in *waylandInput) TypeAt(pt FloatPoint, text string, paste bool) (string, bool, error) {
	if paste || text == "" {
		return "", false, nil
	}
	a, err := openATSPI()
	if err != nil {
		return "", false, nil
	}
	defer a.Close()
	ok, err := a.TypeAt(in.win, pt, text)
	if err != nil || !ok {
		return "", false, nil
	}
	in.lastMethod = "atspi_text"
	return "atspi_text", true, nil
}

func (in *waylandInput) Move(pt FloatPoint) error {
	p, err := in.ensureTransientPointer()
	if err != nil {
		return err
	}
	if err := p.MoveAbs(uint32(max(0, int(math.Round(pt.X)))), uint32(max(0, int(math.Round(pt.Y))))); err != nil {
		return err
	}
	in.lastMethod = "wayland_seat"
	return nil
}

func (in *waylandInput) DragMove(pt FloatPoint, _ Button) error { return in.Move(pt) }

func (in *waylandInput) MouseButton(pt FloatPoint, btn Button, down bool, _ int) error {
	p, err := in.ensureTransientPointer()
	if err != nil {
		return err
	}
	if err := p.MoveAbs(uint32(max(0, int(math.Round(pt.X)))), uint32(max(0, int(math.Round(pt.Y))))); err != nil {
		return err
	}
	if err := p.Button(btn, down); err != nil {
		return err
	}
	in.lastMethod = "wayland_seat"
	return nil
}

func (in *waylandInput) Scroll(pt FloatPoint, dx, dy int) error {
	p, err := in.ensureTransientPointer()
	if err != nil {
		return err
	}
	if err := p.MoveAbs(uint32(max(0, int(math.Round(pt.X)))), uint32(max(0, int(math.Round(pt.Y))))); err != nil {
		return err
	}
	if err := p.Scroll(dx, dy); err != nil {
		return err
	}
	in.lastMethod = "wayland_seat"
	return nil
}

func (in *waylandInput) TypeText(_ string, _ bool) error {
	return errors.New("wayland direct keyboard typing unavailable on this surface; click an AT-SPI2 editable field first")
}

func (in *waylandInput) PressKey(mods []Modifier, key KeyCode) error {
	if in.hyprAddr != "" && hostEnv("HYPRLAND_INSTANCE_SIGNATURE") != "" {
		var ms []string
		for _, m := range mods {
			switch m {
			case ModCtrl:
				ms = append(ms, "CTRL")
			case ModShift:
				ms = append(ms, "SHIFT")
			case ModAlt:
				ms = append(ms, "ALT")
			case ModMeta:
				ms = append(ms, "SUPER")
			}
		}
		spec := fmt.Sprintf("%s,%s,address:%s", strings.Join(ms, " "), hyprKeyName(key), in.hyprAddr)
		if err := exec.Command("hyprctl", "dispatch", "sendshortcut", spec).Run(); err != nil {
			return fmt.Errorf("hyprctl sendshortcut: %w", err)
		}
		in.lastMethod = "hyprland_shortcut"
		return nil
	}
	return errors.New("wayland background key shortcuts require Hyprland (`sendshortcut`)")
}

func hyprKeyName(k KeyCode) string {
	switch k {
	case "enter":
		return "Return"
	case "esc":
		return "Escape"
	case "backspace":
		return "BackSpace"
	case "tab":
		return "Tab"
	case "space":
		return "space"
	case "pageup":
		return "Prior"
	case "pagedown":
		return "Next"
	case "left":
		return "Left"
	case "right":
		return "Right"
	case "up":
		return "Up"
	case "down":
		return "Down"
	default:
		return string(k)
	}
}

func (in *waylandInput) ZoomKeys() string { return "ctrl" }

func (in *waylandInput) PinchZoom(pt FloatPoint, delta int) error {
	key := KeyCode("=")
	steps := delta
	if delta < 0 {
		key = "-"
		steps = -delta
	}
	for range steps {
		if err := in.PressKey([]Modifier{ModCtrl}, key); err != nil {
			return err
		}
	}
	return nil
}
