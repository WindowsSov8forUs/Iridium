package api

// CUCap describes the native backend of the node serving the request.
// macOS still checks the user's privacy permissions for each operation.
type CUCap struct {
	Supported bool   `json:"supported"`
	OS        string `json:"os"`
}

// CURun runs a script on the local host or host@<linked node>.
// Session names a series of captures and actions by the same caller.
type CURun struct {
	Computer  string `json:"computer,omitempty"`
	Script    string `json:"script"`
	Session   string `json:"session,omitempty"`
	Format    string `json:"format,omitempty"`
	MaxWidth  int    `json:"maxWidth,omitempty"`
	Quality   int    `json:"quality,omitempty"`
	Raw       bool   `json:"raw,omitempty"`
	NoZones   bool   `json:"noZones,omitempty"`
	NoOverlay bool   `json:"noOverlay,omitempty"`
	Force     bool   `json:"force,omitempty"`
	By        *CUBy  `json:"by,omitempty"` // set by the server, whatever the caller sent
}

// CUBy is who uses a host's Computer Use: named on its screen where macOS has not given Iridium a
// right the call needs.
type CUBy struct {
	Name      string `json:"name,omitempty"`
	Agent     Agent  `json:"agent,omitempty"`
	Color     Color  `json:"color,omitempty"`
	Face      string `json:"face,omitempty"` // where its face is had
	Node      string `json:"node,omitempty"` // its Iridium's name
	At        string `json:"at,omitempty"`   // the address Face is had at; "": this computer's own Iridium
	Session   string `json:"session,omitempty"`
	ChannelID string `json:"channelId,omitempty"`
	Channel   string `json:"channel,omitempty"`
}

// CUResult includes the last frame even if an action was intercepted.
// Changed is absent if no action compared two frames.
type CUResult struct {
	OK           bool        `json:"ok"`
	Text         string      `json:"text"`
	RawBase64    string      `json:"rawBase64,omitempty"`
	MarkedBase64 string      `json:"markedBase64,omitempty"`
	MIME         string      `json:"mime,omitempty"`
	OutW         int         `json:"outW,omitempty"`
	OutH         int         `json:"outH,omitempty"`
	Marks        []CUMark    `json:"marks,omitempty"`
	Pictures     []CUPicture `json:"pictures,omitempty"`    // those before the last, in order
	VideoBase64  string      `json:"videoBase64,omitempty"` // the WebM of a recording that ended
	Changed      *bool       `json:"changed,omitempty"`
	Error        string      `json:"error,omitempty"`
	HostOS       string      `json:"hostOs,omitempty"`
	Target       string      `json:"target,omitempty"`
	WindowID     uint32      `json:"windowId,omitempty"`
	DisplayID    uint32      `json:"displayId,omitempty"`
	ActionOp     string      `json:"actionOp,omitempty"`
	ActionX      float64     `json:"actionX,omitempty"`
	ActionY      float64     `json:"actionY,omitempty"`
	ActionHasPt  bool        `json:"actionHasPt,omitempty"`
}

// CUPicture is one of several pictures a script answers with, before its last.
type CUPicture struct {
	Caption string `json:"caption"`
	Base64  string `json:"base64"`
	MIME    string `json:"mime"`
}

// CUHostInfo describes one host reachable for ICU live preview.
type CUHostInfo struct {
	Host      string `json:"host"`
	Name      string `json:"name"`
	OS        string `json:"os,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Supported bool   `json:"supported"`
	Local     bool   `json:"local,omitempty"`
}

// CUAction is one recorded model action displayed in a channel's live mini-screen.
type CUAction struct {
	Seq     int64   `json:"seq"`
	At      int64   `json:"at"`
	Agent   string  `json:"agent,omitempty"`
	Session string  `json:"session,omitempty"`
	Op      string  `json:"op"`
	Summary string  `json:"summary"`
	OK      bool    `json:"ok"`
	Error   string  `json:"error,omitempty"`
	Host    string  `json:"host,omitempty"`
	Target  string  `json:"target,omitempty"`
	X       float64 `json:"x,omitempty"`
	Y       float64 `json:"y,omitempty"`
	HasPt   bool    `json:"hasPt,omitempty"`
}

// CULiveState is the lightweight ICU activity metadata carried on hub key "cu:<channel>".
// It never carries image bytes; frames travel over the binary GET /v1/internal/cu/stream endpoint.
type CULiveState struct {
	Channel   string     `json:"channel,omitempty"`
	Active    bool       `json:"active"`
	Host      string     `json:"host,omitempty"`
	OS        string     `json:"os,omitempty"`
	Kind      string     `json:"kind,omitempty"`
	LiveCap   bool       `json:"liveCap"`
	WindowID  uint32     `json:"windowId,omitempty"`
	DisplayID uint32     `json:"displayId,omitempty"`
	Target    string     `json:"target,omitempty"`
	OutW      int        `json:"outW,omitempty"`
	OutH      int        `json:"outH,omitempty"`
	Seq       int64      `json:"seq"`
	UpdatedAt int64      `json:"updatedAt,omitempty"`
	Actions   []CUAction `json:"actions,omitempty"`
}

// CUStreamPatch describes one raw JPEG slice inside a binary CU stream packet.
type CUStreamPatch struct {
	X   int `json:"x"`
	Y   int `json:"y"`
	W   int `json:"w"`
	H   int `json:"h"`
	Len int `json:"len"`
}

// CUStreamHeader is the JSON header preceding raw image bytes in GET /v1/internal/cu/stream.
type CUStreamHeader struct {
	Seq       int64           `json:"seq"`
	Kind      string          `json:"kind"` // "full", "patch", "video", "keepalive", "error"
	Key       bool            `json:"key,omitempty"`
	MIME      string          `json:"mime,omitempty"`
	W         int             `json:"w,omitempty"`
	H         int             `json:"h,omitempty"`
	Host      string          `json:"host,omitempty"`
	OS        string          `json:"os,omitempty"`
	Target    string          `json:"target,omitempty"`
	WindowID  uint32          `json:"windowId,omitempty"`
	DisplayID uint32          `json:"displayId,omitempty"`
	FPS       float64         `json:"fps,omitempty"`
	Bytes     int             `json:"bytes,omitempty"`
	Patches   []CUStreamPatch `json:"patches,omitempty"`
	ErrorCode string          `json:"errorCode,omitempty"`
	Error     string          `json:"error,omitempty"`
	Clear     bool            `json:"clear,omitempty"`
}

// CUMark coordinates are pixels of the returned image.
type CUMark struct {
	ID     int     `json:"id"`
	Label  string  `json:"label"`
	Zone   string  `json:"zone,omitempty"`
	Box    CUBox   `json:"box"`
	Center CUPoint `json:"center"`
}

type CUPoint struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type CUBox struct {
	X1 int `json:"x1"`
	Y1 int `json:"y1"`
	X2 int `json:"x2"`
	Y2 int `json:"y2"`
}

// CUInput injects one low-latency interactive input or clipboard action on a host,
// bypassing uimark detection and settle waits for direct human remote control.
type CUInput struct {
	Computer  string   `json:"computer,omitempty"`
	Kind      string   `json:"kind"` // "click", "down", "move", "up", "scroll", "key", "type", "paste", "copy"
	WindowID  uint32   `json:"windowId,omitempty"`
	DisplayID uint32   `json:"displayId,omitempty"`
	X         float64  `json:"x,omitempty"`      // normalized 0..1 across target display/window
	Y         float64  `json:"y,omitempty"`      // normalized 0..1 across target display/window
	Button    string   `json:"button,omitempty"` // "left" (default), "right", "middle"
	Count     int      `json:"count,omitempty"`  // which press of a series this is: 1 (default), or 2, the second of a double click
	DX        int      `json:"dx,omitempty"`     // horizontal wheel ticks
	DY        int      `json:"dy,omitempty"`     // vertical wheel ticks (negative = down, positive = up)
	Key       string   `json:"key,omitempty"`    // key name or combo (e.g. "enter", "backspace", "mod+c")
	Mods      []string `json:"mods,omitempty"`   // optional modifiers ("shift", "ctrl", "alt", "cmd", "mod")
	Text      string   `json:"text,omitempty"`   // text payload for "type" or "paste"
	By        *CUBy    `json:"by,omitempty"`     // as CURun.By
}

// CUInputResult reports the outcome of a direct CUInput action.
type CUInputResult struct {
	OK    bool   `json:"ok"`
	Text  string `json:"text,omitempty"` // populated for kind="copy" (and copy shortcuts when readable)
	Error string `json:"error,omitempty"`
}

// InjectedImage is one compressed image injected into the caller's running turn (used by agy MCP tools).
type InjectedImage struct {
	MIME string `json:"mimeType"`
	Data string `json:"data"`
}

// InjectImages steers images into the calling hosted session's active turn.
type InjectImages struct {
	Tag    string          `json:"tag,omitempty"`
	Text   string          `json:"text,omitempty"`
	Images []InjectedImage `json:"images"`
}

// InjectImagesResult reports whether the running turn accepted the injected images.
type InjectImagesResult struct {
	OK       bool `json:"ok"`
	Injected bool `json:"injected"`
}

// CUStreamAck reports the cumulative bytes processed by a live preview viewer.
type CUStreamAck struct {
	Stream string `json:"stream"`
	Bytes  int64  `json:"bytes"`
}

// CUCapture describes one active local screen capture.
type CUCapture struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // "stream", "script", or "record"
	By     *CUBy  `json:"by,omitempty"`
	Target string `json:"target,omitempty"` // captured window or display label
	Tier   string `json:"tier,omitempty"`   // stream tier: "mini", "large", "high"
	Since  int64  `json:"since"`
}

// CUCaptures lists active local screen captures.
type CUCaptures struct {
	Active []CUCapture `json:"active"`
}

// CUCaptureStop stops one local capture by ID, or all active captures when All is true.
type CUCaptureStop struct {
	ID  string `json:"id,omitempty"`
	All bool   `json:"all,omitempty"`
}
