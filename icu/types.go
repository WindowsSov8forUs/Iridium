// Package cu implements a lightweight, vision-first computer-use engine built on
// top of icu/uimark's pure-Go color landmark detector.
package icu

import (
	"context"
	"errors"
	"image"
	"runtime"
)

// Supported reports whether this build has a native capture and input backend.
func Supported() bool {
	return runtime.GOOS == "darwin" || runtime.GOOS == "windows" ||
		runtime.GOOS == "linux" && (hostEnv("DISPLAY") != "" || hostEnv("WAYLAND_DISPLAY") != "")
}

// Button identifies a mouse button.
type Button string

const (
	ButtonLeft   Button = "left"
	ButtonRight  Button = "right"
	ButtonMiddle Button = "middle"
)

// Display describes one physical/logical screen.
type Display struct {
	Index    int     `json:"index"`
	ID       uint32  `json:"id"`
	Main     bool    `json:"main"`
	OriginX  float64 `json:"origin_x"`
	OriginY  float64 `json:"origin_y"`
	LogicalW float64 `json:"logical_w"`
	LogicalH float64 `json:"logical_h"`
	PixelW   int     `json:"pixel_w"`
	PixelH   int     `json:"pixel_h"`
	Scale    float64 `json:"scale"`
}

// Permissions reports OS-level privacy grants required for computer use.
type Permissions struct {
	ScreenRecording bool   `json:"screen_recording"`
	Accessibility   bool   `json:"accessibility"`
	Hint            string `json:"hint,omitempty"`
}

// What the error of an action or a capture begins with where macOS has not given the right it needs.
const (
	NoAccessRight = "accessibility permission not granted"
	NoScreenRight = "screen recording permission not granted"
)

// ScreenGivenSince, set by the program icu is in, reports whether macOS has given it screen
// recording since this process was first told no: the system goes on telling it so.
var ScreenGivenSince func() bool

// Point is an integer coordinate.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// FloatPoint is a logical screen coordinate.
type FloatPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Size is a width/height pair.
type Size struct {
	W int `json:"w"`
	H int `json:"h"`
}

// Rect is an integer rectangle in [x1, y1, x2, y2] form.
type Rect struct {
	X1 int `json:"x1"`
	Y1 int `json:"y1"`
	X2 int `json:"x2"`
	Y2 int `json:"y2"`
}

func rectFromImage(r image.Rectangle) Rect {
	return Rect{X1: r.Min.X, Y1: r.Min.Y, X2: r.Max.X, Y2: r.Max.Y}
}

func (r Rect) toImage() image.Rectangle {
	return image.Rect(r.X1, r.Y1, r.X2, r.Y2)
}

func (r Rect) width() int  { return r.X2 - r.X1 }
func (r Rect) height() int { return r.Y2 - r.Y1 }

// Mark is one numbered visual landmark detected on the current viewport.
// Label is zone-prefixed (e.g. "A3", "E12"); ID is its 1-based index.
type Mark struct {
	ID     int    `json:"id"`
	Zone   string `json:"zone,omitempty"`
	Label  string `json:"label,omitempty"`
	Box    Rect   `json:"box"`
	Center Point  `json:"center"`
	RawBox Rect   `json:"raw_box"`
}

// ActionRecord records the most recent executed action for audit and overlay display.
type ActionRecord struct {
	Op            string     `json:"op"`
	Target        string     `json:"target,omitempty"`
	Target2       string     `json:"target2,omitempty"`
	Text          string     `json:"text,omitempty"`
	Key           string     `json:"key,omitempty"`
	OutPt         *Point     `json:"out_pt,omitempty"`
	Screen        FloatPoint `json:"screen,omitempty"`
	Retargeted    bool       `json:"retargeted,omitempty"`
	RetargetDelta *Point     `json:"retarget_delta,omitempty"`
	RetargetScore float64    `json:"retarget_score,omitempty"`
	AllSelected   bool       `json:"all_selected,omitempty"` // a select-all whose selection could not be read back
}

// Window describes one application window for background targeting.
type Window struct {
	Offscreen bool    `json:"offscreen,omitempty"`
	Covered   bool    `json:"covered,omitempty"` // told of a captured window only: nothing of it shows, others are in front
	ID        uint32  `json:"id"`
	PID       int32   `json:"pid"`
	App       string  `json:"app"`
	Title     string  `json:"title,omitempty"`
	Layer     int     `json:"layer"`
	OriginX   float64 `json:"origin_x"`
	OriginY   float64 `json:"origin_y"`
	LogicalW  float64 `json:"logical_w"`
	LogicalH  float64 `json:"logical_h"`
	PixelW    int     `json:"pixel_w,omitempty"`
	PixelH    int     `json:"pixel_h,omitempty"`
	Scale     float64 `json:"scale,omitempty"`
	// Beyond is how far the picture reaches past the window's right and bottom edges, where a
	// menu or a list of its own does.
	Beyond Size `json:"beyond,omitzero"`
}

// FrameState is persisted in session state.json so subsequent commands can
// resolve box IDs, zoom into the cached raw screenshot, and compare diffs.
type FrameState struct {
	Seq         int           `json:"seq"`
	Display     Display       `json:"display"`
	Window      *Window       `json:"window,omitempty"`
	WindowsSnap []Window      `json:"windows_snap,omitempty"`
	Background  bool          `json:"background,omitempty"`
	ZoomZone    string        `json:"zoom_zone,omitempty"`
	CropPx      Rect          `json:"crop_px"`
	OutSize     Size          `json:"out_size"`
	Format      string        `json:"format"`
	Limit       int           `json:"limit"`
	MaxWidth    int           `json:"max_width"`
	RawPath     string        `json:"raw_path"`
	MarkedPath  string        `json:"marked_path"`
	FullRawPath string        `json:"full_raw_path"`
	Marks       []Mark        `json:"marks"`
	Cursor      *Point        `json:"cursor,omitempty"`
	CursorScr   *FloatPoint   `json:"virtual_cursor,omitempty"`
	LastAction  *ActionRecord `json:"last_action,omitempty"`
	FocusMoved  bool          `json:"focus_moved,omitempty"`  // Tab took the focus from where was clicked last
	AllSelected bool          `json:"all_selected,omitempty"` // ActionRecord.AllSelected, kept until the next input
	Restless    Rect          `json:"restless,omitzero"`      // the part of the window that moves all the time
	Loading     bool          `json:"loading,omitempty"`      // the picture is of a page still loading
	Clean       bool          `json:"clean,omitempty"`        // ruler-only picture without detected box marks
	Menu        *HeldMenu     `json:"menu,omitempty"`         // a menu the picture shows that is closed again
	PrevThumb   []byte        `json:"prev_thumb,omitempty"`
	PrevThumbW  int           `json:"prev_thumb_w,omitempty"`
	PrevThumbH  int           `json:"prev_thumb_h,omitempty"`
}

// StatusResult is returned by `ir-cu status`.
type StatusResult struct {
	OS          string      `json:"os"`
	Arch        string      `json:"arch"`
	Permissions Permissions `json:"permissions"`
	Displays    []Display   `json:"displays"`
	Cursor      *FloatPoint `json:"cursor,omitempty"`
	WebPEncoder string      `json:"webp_encoder,omitempty"`
	SessionDir  string      `json:"session_dir"`
}

// StepResult is the JSON output of shot, zoom, click, hover, drag, scroll, pinch, type, key, and wait.
type StepResult struct {
	Seq             int            `json:"seq"`
	Display         int            `json:"display"`
	Screen          Display        `json:"screen"`
	Window          *Window        `json:"window,omitempty"`
	Background      bool           `json:"background,omitempty"`
	ZoomZone        string         `json:"zoom_zone,omitempty"`
	Zones           map[string]int `json:"zones,omitempty"`
	InputMethod     string         `json:"input_method,omitempty"`
	CropPx          Rect           `json:"crop_px"`
	Out             Size           `json:"out"`
	Raw             string         `json:"raw,omitempty"`
	Marked          string         `json:"marked"`
	MarksCount      int            `json:"marks_count"`
	Cursor          *Point         `json:"cursor,omitempty"`
	Action          *ActionRecord  `json:"action,omitempty"`
	Changed         *bool          `json:"changed,omitempty"`
	SettledReason   string         `json:"settled_reason,omitempty"`
	Interrupted     bool           `json:"interrupted,omitempty"`
	InterruptReason string         `json:"interrupt_reason,omitempty"`
	State           string         `json:"state,omitempty"` // what the control acted on says of itself now
	Note            string         `json:"note,omitempty"`
	ElapsedMS       int64          `json:"elapsed_ms"`
	DetectMS        int64          `json:"detect_ms"`
}

// ResolveResult is returned by `ir-cu resolve <target>`.
type ResolveResult struct {
	Target  string     `json:"target"`
	OutPt   Point      `json:"out_pt"`
	PixelPt Point      `json:"pixel_pt"`
	Screen  FloatPoint `json:"screen"`
	Display int        `json:"display"`
}

// ErrNotOnKeyboard is TypeText's error for text the keyboard layout has no keys for: it can be
// pasted, which replaces the clipboard.
var ErrNotOnKeyboard = errors.New("not on the keyboard layout")

// Backend abstracts OS-specific capture and input injection.
type Backend interface {
	Permissions() Permissions
	Displays() ([]Display, error)
	Capture(ctx context.Context, display Display) (image.Image, error)
	Input(window Window, cursor *Cursor) (Input, error) // cursor: the pointer shown; nil: none
}

// Cursor is whose virtual pointer it is. Each has one of its own on the screen.
type Cursor struct {
	ID    string
	Name  string // shown beside it; "": none
	Color uint32 // 0xRRGGBB; 0: the pointer's own
}

// Input retains the destination window for the entire gesture. It never
// moves the person's own pointer.
type Input interface {
	// Point shows the virtual pointer at pt (pressed or not) without sending an event.
	Point(pt FloatPoint, pressed bool)
	// Hold sets the modifiers carried by the following pointer events.
	Hold(mods []Modifier)
	// Done ends the gesture, undoing what was set up for it.
	Done()
	Move(pt FloatPoint) error
	DragMove(pt FloatPoint, btn Button) error
	MouseButton(pt FloatPoint, btn Button, down bool, clickState int) error
	Scroll(pt FloatPoint, dx, dy int) error
	TypeText(text string, paste bool) error
	PressKey(mods []Modifier, key KeyCode) error
	PinchZoom(pt FloatPoint, delta int) error
}

// Presser is implemented by inputs that can press the control under a point
// through the accessibility tree, without any pointer event. It reports false
// when no pressable control is there.
type Presser interface {
	Press(pt FloatPoint) (bool, error)
}

// NamedPresser extends Presser to report the specific accessibility or
// framework channel used (e.g. "ax_press", "uia_invoke", "atspi_action", "cdp").
type NamedPresser interface {
	PressNamed(pt FloatPoint) (method string, ok bool, err error)
}

// ContextMenuer is optionally implemented by inputs that can open a control's
// context menu through accessibility when doing so will not steal foreground focus.
type ContextMenuer interface {
	ContextMenu(pt FloatPoint) (method string, ok bool, err error)
}

// DirectTyper is optionally implemented by inputs that can write text directly
// into an editable control at pt (e.g. AXValue/AXSelectedText, UIA ValuePattern,
// AT-SPI2 EditableText, or CDP) when keyboard messages are ignored or blocked.
type DirectTyper interface {
	TypeAt(pt FloatPoint, text string, paste bool) (method string, ok bool, err error)
}

// DirectKeyer is optionally implemented by inputs that can execute standard
// editing shortcuts (e.g. Cmd+V / Cmd+A on background macOS windows) directly
// on an accessibility text control without raising or relying on inactive menus.
type DirectKeyer interface {
	KeyAt(pt *FloatPoint, mods []Modifier, key KeyCode) (method string, ok bool, err error)
}

// SelectAllKeeper is optionally implemented by inputs that act on a text control
// which takes a select-all without telling its selection back (Gecko in the
// background). The session hands the select-all on to its next keyboard action.
type SelectAllKeeper interface {
	SetAllSelected(bool)
	AllSelected() bool
}

// KeyZoomer is an input whose pinch may have been the zoom keys, which zoom the whole app or
// page and not the place: ZoomKeys says the modifier of those sent, "" where a wheel zoomed.
type KeyZoomer interface{ ZoomKeys() string }

// DirectScroller is optionally implemented by inputs that can scroll through
// accessibility or a framework channel (e.g. UIA ScrollPattern or CDP).
type DirectScroller interface {
	ScrollNamed(pt FloatPoint, dx, dy int) (method string, ok bool, err error)
}

// InputMethodReporter optionally reports the concrete input channel used by
// the most recent pointer or keyboard action on this Input.
type InputMethodReporter interface {
	LastInputMethod() string
}

// Control is what a control says of itself through accessibility.
type Control struct {
	Kind   string // "field", "check", "choice"
	Value  string // of a field its text, of a choice the option chosen, of a check "on" or "off"
	Secret bool   // a password field: its text is told by nobody
	Other  bool   // the field in focus is not the one at the place asked for
}

// StateReader is optionally implemented by inputs that can read the control at pt; with focus
// set, the field in keyboard focus where the app tells it. ok is false where accessibility
// tells nothing.
type StateReader interface {
	ReadControl(pt *FloatPoint, focus bool) (c Control, ok bool)
}

// Chooser is optionally implemented by inputs that can pick an option of a native dropdown by
// its name. handled is false when there is no such dropdown at pt.
type Chooser interface {
	Choose(ctx context.Context, pt FloatPoint, option string) (method string, handled bool, err error)
}

// TextFinder is optionally implemented by inputs that can find a text in the bound window
// through accessibility and scroll it into view. at is its middle on the screen.
type TextFinder interface {
	FindText(text string, near FloatPoint) (at FloatPoint, ok bool)
}

// Doubter is optionally implemented by inputs that know when a click that changed nothing may
// never have been heard.
type Doubter interface{ Unheard() string }

// WindowOrder is optionally implemented by inputs to a window in the background whose app
// may bring it in front by itself. KeepOrder puts the windows it covered back in front of
// it; it is called after the action too, while its effect is watched.
type WindowOrder interface{ KeepOrder() }

// WindowBackend is optionally implemented by OS backends that can list and capture
// individual windows without raising them.
type WindowBackend interface {
	Windows() ([]Window, error)
	CaptureWindow(ctx context.Context, win Window) (image.Image, error)
}

// Reacher is a window backend whose menus and lists may go past their window: Reach says how
// far past its right and bottom edges they do, and CaptureWindow pictures as far as
// Window.Beyond says.
type Reacher interface{ Reach(win Window) Size }

// VirtualDisplayBackend is implemented by the macOS backend: a virtual display of its own
// (CGVirtualDisplay) that windows can be moved onto.
type VirtualDisplayBackend interface {
	StartVirtualDisplay(sessionDir string, width, height int, hiDPI, pip bool) (VirtualDisplayInfo, error)
	VirtualDisplayStatus(sessionDir string) (VirtualDisplayInfo, error)
	StopVirtualDisplay(sessionDir string) error
	MoveWindow(win Window, x, y, w, h float64) error
}
