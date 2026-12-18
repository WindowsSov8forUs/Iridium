package desktop

import (
	"cmp"
	"encoding/base64"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
)

// The main window's rail (otae-c, 霓虹, 2026-11-26; docs/app.md "主窗口"): the Iridiums at its
// left, as Discord's servers, drawn by the app itself (mygo's native UI): its tooltips and menus
// show over the page beside it, which a page of 60 points could not. The Iridiums in the list's
// order, this computer's among them where it was added or dragged to, no line between (kumo,
// 2026-12-15; hidden: Config.HideLocal); + (添加服务器) after them; 设置 (the app's) at its foot.
// On a Mac the system's three buttons are over its top (chrome.go lit). An Iridium's icon is its
// face (Server.Face), else its name's first letter (Ir for this computer's):
//   - resting: a circle; pointed at, it rounds into a square, its name beside it;
//   - shown (in this window): a rounded square on the picked paper surface;
//   - not logged in to: faded, grey, a dashed ring;
//   - bottom right: the number of pending requests or a green dot while something runs.
// Pressed, it is shown in this window; dragged, it moves in the list (app.json); dragged out and
// let go outside the window, another window shows it (kumo #185); its menu: 授权操作, 改名,
// 重新载入, 移除.

const (
	railIcon = 40
	railSlot = 48
)

// railTopH is the rail's height at the window's top (Config.RailAt top): a Mac's three buttons
// (lit, 16 down) at its middle.
const railTopH = 48

// slot is the room an icon of r takes: across a rail at the left or right, along one at the top.
func (r *railState) slot() (w, h float32) {
	if r.at == "top" {
		return railSlot, railTopH
	}
	return railW, railSlot
}

// railTint is 侧栏 (Config.RailTint): 流动 till one is chosen (kumo, 2026-12-15).
func (c Config) railTint() string { return cmp.Or(c.RailTint, "wave") }

// railAt is where the rail is in the windows (an app's setting, kumo #185, #303): left (the
// default) or top.
func (c Config) railAt() string {
	if c.RailAt == "top" {
		return "top"
	}
	return "left"
}

// railW is the rail's width, in points (railWidth).
var railW = railWidth(runtime.GOOS)

// railWidth is the rail's width on goos: 60; on a Mac 68, the system's three buttons across its
// top (lit) as far from either side as a title bar has them from the window's edge.
func railWidth(goos string) float32 {
	if goos == "darwin" {
		return 68
	}
	return 60
}

// railItem is an Iridium in the rail, as drawn.
type railItem struct {
	url, label, letter string
	face               mui.ImageSource // nil: none
	local, loggedIn    bool
	running            bool
	asks               int
}

// railLamps is what an Iridium's page says for the rail (web/src/railstatus.ts): something
// running, sessions waiting on you, something unread. None said (an Iridium from before, or its
// page not loaded yet): nothing lit.
type railLamps struct {
	Running bool `json:"running"`
	Asks    int  `json:"asks"`
	Unread  bool `json:"unread"`
}

func (c Config) railTilt() string {
	switch c.RailTilt {
	case "straight", "left":
		return c.RailTilt
	default:
		return "right"
	}
}

// railState is the rail as drawn: its Iridiums, which is shown, and the colors.
type railState struct {
	at      string  // where it is: left, top (Config.RailAt)
	hidden  bool    // put away (Config.RailHidden): a key at the window's top left brings it back
	tilt    float32 // degrees for the selected server photo
	items   []railItem
	shown   string // the Iridium shown; "": the app's own page
	view    string // the app's own page's part, shown
	hubOpen bool   // the standalone Inbox & Favorites window is open
	todo    int    // total pending todo items across all servers
	pal     railPalette
	tint    string  // 侧栏 (Config.RailTint, tint.go)
	frame   string  // 头像框 (Config.FaceRim, railFrame)
	zoom    float32 // the pages': the gear kept level with their sidebar's foot
}

// railEdit is a name being given in the rail (改名), main thread only.
type railEdit struct {
	url     string
	open    bool
	text    string
	focused bool // the field took the keyboard (from the page beside it)
}

// railPalette: web/src/styles.css's greys (--paper, --ink…), day and night.
type railPalette struct {
	bg, edge, ink, ink2, ink3, fill, fill2, paper, plus, warn mui.Color
	// The menus' (web/src/styles.css): a menu's ground (--glass-thick-solid), its item under the
	// pointer (--picked, with --picked-in's hairline and shadow), a removal's red (--err).
	menu, picked, err mui.Color
	dark              bool
}

var (
	railDay = railPalette{bg: mui.Hex("#f7f7f7"), edge: mui.RGBA(0, 0, 0, 0.08), ink: mui.Hex("#1b1b1b"),
		ink2: mui.Hex("#585858"), ink3: mui.Hex("#808080"), fill: mui.Hex("#ebebeb"), fill2: mui.Hex("#e4e4e4"),
		paper: mui.Hex("#fdfdfd"), plus: mui.Hex("#2e8a55"), warn: mui.Hex("#d9902a"),
		menu: mui.Hex("#fdfdfd"), picked: mui.Hex("#ffffff"), err: mui.Hex("#ea3d38")}
	railNight = railPalette{bg: mui.Hex("#0c0c0c"), edge: mui.RGBA(255, 255, 255, 0.09), ink: mui.Hex("#ebebeb"),
		ink2: mui.Hex("#b7b7b7"), ink3: mui.Hex("#8f8f8f"), fill: mui.Hex("#232323"), fill2: mui.Hex("#2a2a2a"),
		paper: mui.Hex("#121212"), plus: mui.Hex("#4fb57a"), warn: mui.Hex("#e0a03c"),
		menu: mui.Hex("#1e1e1e"), picked: mui.Hex("#2a2a2a"), err: mui.Hex("#f45a51"), dark: true}
)

// faces are the Iridiums' faces decoded, by their data: URL.
var faces struct {
	sync.Mutex
	m map[string]mui.ImageSource
}

// faceImage is a data: URL's image; nil: none, or not one.
func faceImage(data string) mui.ImageSource {
	if data == "" {
		return nil
	}
	faces.Lock()
	defer faces.Unlock()
	if img, ok := faces.m[data]; ok {
		return img
	}
	var img mui.ImageSource
	if _, b64, ok := strings.Cut(data, ";base64,"); ok {
		if raw, err := base64.StdEncoding.DecodeString(b64); err == nil {
			img, _ = mui.DecodeImage(raw)
		}
	}
	if faces.m == nil {
		faces.m = map[string]mui.ImageSource{}
	}
	faces.m[data] = img
	return img
}

// letterOf is a name's first letter, as an icon shows it.
func letterOf(s string) string {
	s = strings.TrimSpace(s)
	r, _ := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return "?"
	}
	return string(unicode.ToUpper(r))
}

// railRefresh draws every window's rail again from the list as it is now (off the main thread).
// veilFor is how long a page stays covered as the rail moves (veilPages), veilOut its fade.
const veilFor, veilOut = 450 * time.Millisecond, 200 * time.Millisecond

// veilPages covers every main window's page in its own paper as the rail moves between the left
// and the top, till the page is laid out again at its new size and told its new room: unveiled,
// it shook through each of them (kumo #524). It fades once that is done.
func (u *ui) veilPages() {
	u.mu.Lock()
	ms := slices.Clone(u.mains)
	u.mu.Unlock()
	for _, m := range ms {
		if m.win == nil {
			continue
		}
		m.win.Update(func() { m.veil = time.Now().Add(veilFor) })
		time.AfterFunc(veilFor, func() { m.win.Invalidate() })
	}
}

func (u *ui) railRefresh() {
	go func() {
		u.mu.Lock()
		ms := slices.Clone(u.mains)
		u.mu.Unlock()
		if len(ms) == 0 {
			return
		}
		c, _ := loadConfig()
		u.refreshTrayPanel(c)
		for _, m := range ms {
			if m.win != nil {
				u.railRefreshIn(m, c)
			}
		}
	}()
}

// railRefreshIn draws m's rail and what it shows again, c the list as it is now.
func (u *ui) railRefreshIn(m *mainWin, c Config) {
	{
		u.mu.Lock()
		shown, view := m.shown, m.view
		var page *mygo.WebView
		if p := m.panes[shown]; shown != "" && p != nil {
			page = p.view.Load()
		} else {
			page = m.home.view.Load()
		}
		// Said by a page still there: one closed (its window, logged out) says nothing any more.
		lamps := map[string]railLamps{}
		for _, a := range u.shows {
			if l, ok := u.lamps[a]; ok {
				lamps[a] = l
			}
		}
		u.mu.Unlock()
		var rail *railState
		if len(c.Servers) > 0 {
			rail = &railState{at: c.railAt(), hidden: c.RailHidden, shown: shown, view: view, hubOpen: u.hubOpen(), todo: u.todoN(), pal: railDay}
			rail.tint, rail.frame = previewed(c.railTint(), c.FaceRim)
			if c.railTint() == "wave" {
				u.waveRail()
			}
			rail.tilt = map[string]float32{"left": -8, "straight": 0, "right": 6}[c.railTilt()]
			if railDark(c) {
				rail.pal = railNight
			}
			u.side.Lock()
			sides := map[string]sideAt{}
			for k, v := range u.side.sides {
				sides[k] = v
			}
			u.side.Unlock()
			for _, a := range u.railOrder(c) {
				s := c.server(a)
				it := railItem{url: a, label: s.label(), local: s.Local, loggedIn: s.LoggedIn || s.Local && loopback(s.URL), face: faceImage(s.Face)}
				it.letter = letterOf(it.label)
				if s.Local {
					it.letter, it.label = "Ir", say("此电脑")
					if s.Title != "" {
						it.label = s.Title
					}
				}
				if l, ok := lamps[a]; ok && it.loggedIn {
					it.running, it.asks = l.Running, max(l.Asks, 0)
				}
				if at, ok := sides[a]; ok && at.Up && it.loggedIn && at.Side.Badge != nil {
					b := at.Side.Badge
					it.running = it.running || b.Running
					if s.ApprovalReminder != "silent" {
						it.asks = max(it.asks, b.Approvals)
					}
				}
				if s.ApprovalReminder == "silent" {
					it.asks = 0
				}
				rail.items = append(rail.items, it)
			}
		}
		zoom := float32(1)
		if c.Zoom > 0 {
			zoom = float32(c.Zoom)
		}
		var cover *railItem
		loading, stuck := false, false
		var retry func()
		if rail != nil {
			rail.zoom = zoom
			for i := range rail.items {
				if rail.items[i].url == shown {
					cover = &rail.items[i]
				}
			}
		}
		var under *mygo.WebView
		u.mu.Lock()
		if p := m.panes[shown]; p != nil && rail != nil {
			loading, stuck = p.loading.Load(), p.stuck.Load()
			retry = func() { u.retryLoad(p) }
		}
		if p := m.panes[m.incoming]; m.incoming != "" && m.incoming != shown && p != nil {
			under = p.view.Load()
		}
		u.mu.Unlock()
		sw := float32(c.SidebarW)
		if sw <= 0 {
			sw = 292 // web/src/sidebar.tsx WIDTH.start
		}
		m.win.Update(func() {
			m.draw = mainDraw{page: page, zoom: zoom, rail: rail, cover: cover, loading: loading, stuck: stuck, retry: retry, under: under, sideW: sw * zoom}
		})
	}
}

// theme is the main window's theme in p's colors: the rail's menus (railMenu) and popovers drawn
// as the pages' are, ink on paper, the item under the pointer lifted, not the theme's blue.
func (p railPalette) theme() *mui.Theme {
	t := mui.LightTheme()
	if p.dark {
		t = mui.DarkTheme()
	}
	t.Background, t.Border, t.Text, t.TextMuted = p.menu, p.edge, p.ink, p.ink3
	t.Accent, t.AccentText, t.Danger = p.picked, p.ink, p.err
	return t
}

// railPickedSurface applies the lifted paper card style (matching web g-picked: hairline + soft
// shadow) used by active rail items, rail keys, and highlighted menu rows.
func railPickedSurface(el mui.Element, p railPalette) {
	hair, near, far := mui.RGBA(0, 0, 0, 0.1), mui.RGBA(0, 0, 0, 0.06), mui.RGBA(0, 0, 0, 0.08)
	if p.dark {
		hair, near, far = mui.RGBA(255, 255, 255, 0.08), mui.RGBA(0, 0, 0, 0.3), mui.RGBA(0, 0, 0, 0)
	}
	el.Background(p.picked).Shadow(0, 0, 0, 0.5, hair).Shadow(0, 1, 2, 0, near).Shadow(0, 2, 5, -2, far)
}

// railMenu is the look of a rail item's menu (web/src/ui.tsx MENU_ITEM in a PopSurface): 8 points
// round, 6 inside, the float's shadow; rows 32 high, 6 round, the one under the pointer lifted as
// the pages' (g-picked-in).
func railMenu(p railPalette) mui.PopoverMenuOptions {
	floatNear, floatFar := mui.RGBA(0, 0, 0, 0.05), mui.RGBA(0, 0, 0, 0.08)
	if p.dark {
		floatNear, floatFar = mui.RGBA(0, 0, 0, 0.25), mui.RGBA(0, 0, 0, 0.35)
	}
	return mui.PopoverMenuOptions{
		Panel: func(panel mui.Element) {
			panel.Radius(8).Padding(6).Background(p.menu).Border(1, p.edge).
				NoShadow().Shadow(0, 2, 6, 0, floatNear).Shadow(0, 12, 32, 0, floatFar)
		},
		Item: func(item mui.Element) {
			item.Height(32).Padding(0, 10).Radius(6)
			if item.Highlighted() {
				railPickedSurface(item, p)
			}
		},
	}
}

// coverDelay: how long a page is given to draw before its cover comes.
const coverDelay = 150 * time.Millisecond

// coverView is drawn over an Iridium's page while it loads (otae-c, 2026-12-07: a page not drawn
// yet was the web view's own ground, white, or black), as Neon-ir drew it (#629, otae-c #630): at
// the left the page's sidebar, sketched where it will be, the Iridium's face and name at its head
// and faint rows breathing below; in the rest the Iridium's round face in the home page's code band
// (its rows flowing, fading out from the face), its name, address, a thin light going along a line
// and 连接中, which turns to 重试 when the page is stuck. The code band here is the one exception to
// "only the game draws one" (otae-c #791, 2026-12-08). The ground fades by g, what is on it by o;
// it moves whatever the system asks of motion, as the pages do (web/src/motion.ts).
// tall: the page in the portrait layout, a phone's (web/src/app.tsx): no sidebar there, the pane
// alone, the window's width, its top bar's [Ir] Iridium at its left after inset (AppLead), the
// rest as the cover's own at the right (kumo #330).
func coverView(c *mui.Context, d mainDraw, g, o float32, p railPalette, tall bool, inset float32) {
	it := d.cover
	ground := p.paper.Alpha(g)
	if tall {
		mui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Background(ground).AlignItems(mui.Stretch).Children(func() {
			coverBar(c, inset, o, p)
			mui.Column(c).Grow(1).MinHeight(0).AlignItems(mui.Center).Justify(mui.Center).Children(func() {
				coverMain(c, d, o, p, p.paper.Alpha(o))
			})
		})
		return
	}
	mui.Row(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Background(ground).AlignItems(mui.Stretch).Children(func() {
		coverSide(c, it, o, d.sideW, p)
		mui.Column(c).Grow(1).MinWidth(0).AlignItems(mui.Center).Justify(mui.Center).Children(func() {
			coverMain(c, d, o, p, p.paper.Alpha(o))
		})
	})
}

// coverFace is it's face, size wide, round when round, else a rounded square.
func coverFace(c *mui.Context, it *railItem, size float32, round bool, o float32, p railPalette) {
	r := size / 2
	if !round {
		r = size * 0.27
	}
	face := mui.Column(c).Size(size, size).Shrink(0).Radius(r).Clip().AlignItems(mui.Center).Justify(mui.Center).Opacity(o)
	if it.face == nil {
		face.Background(p.fill2).TextColor(p.ink2)
	}
	face.Children(func() {
		switch {
		case it.face != nil:
			mui.Image(c, it.face).Size(size, size)
		case it.local:
			mui.Icon(c, irLetters).Size(size, size)
		default:
			mui.Text(c, it.letter).FontSize(size * 0.38).Bold()
		}
	})
}

// coverBar is the portrait page's top bar as it has it with nothing open (web/src/app.tsx Empty):
// Iridium's mark and name, the link's dot; 48 high, the mark 14 in from inset.
func coverBar(c *mui.Context, inset, o float32, p railPalette) {
	mui.Row(c).Height(48).Shrink(0).AlignItems(mui.Center).Gap(8).PaddingStart(14 + inset).Children(func() {
		mui.Column(c).Size(18, 18).Shrink(0).Radius(18 * 14 / 64).Background(p.ink.Alpha(o)).AlignItems(mui.Center).Justify(mui.Center).Children(func() {
			mui.Icon(c, irLetters).Size(18, 18).TextColor(p.paper.Alpha(o))
		})
		mui.Text(c, "Iridium").FontSize(16).Bold().TextColor(p.ink.Alpha(o)).NoWrap()
		mui.Box(c).Size(6, 6).Radius(3).Background(p.ink3.Alpha(0.6 * o)).Shrink(0).MarginStart(2)
	})
}

// coverSide is the sidebar's sketch: its head (the face, the name, two buttons), two groups of
// rows (a face, two lines), and the one signed in at its foot; the rows breathe.
func coverSide(c *mui.Context, it *railItem, o, sideW float32, p railPalette) {
	col := mui.Column(c).Width(sideW).Shrink(0).Padding(0, 14, 14, 14).BorderEndWidth(1).BorderColor(p.edge.Alpha(o))
	breath := 0.6 + 0.4*col.Loop("breath", 1800*time.Millisecond, mui.Bounce(mui.EaseInOut))
	bar := p.ink.Alpha(0.06 * o * breath)
	col.Children(func() {
		// The head as the page has it (web/src/sidebar.tsx head): Iridium's mark, the name the app
		// gives the Iridium, the link's dot; inbox and + at the right.
		mui.Row(c).Height(48).AlignItems(mui.Center).Gap(8).Margin(0, -6, 0, 2).Children(func() {
			mui.Column(c).Size(18, 18).Shrink(0).Radius(18 * 14 / 64).Background(p.ink.Alpha(o)).AlignItems(mui.Center).Justify(mui.Center).Children(func() {
				mui.Icon(c, irLetters).Size(18, 18).TextColor(p.paper.Alpha(o))
			})
			mui.Text(c, it.label).FontSize(15).Bold().TextColor(p.ink.Alpha(o)).NoWrap().Shrink(1)
			mui.Box(c).Size(6, 6).Radius(3).Background(p.ink3.Alpha(0.6 * o)).Shrink(0)
			mui.Box(c).Grow(1)
			for _, ic := range []*mui.SVG{coverInbox, iconPlus} {
				mui.Column(c).Size(32, 32).Shrink(0).AlignItems(mui.Center).Justify(mui.Center).Children(func() {
					mui.Icon(c, ic).Size(17, 17).TextColor(p.ink3.Alpha(o))
				})
			}
		})
		line := func(w, h float32) { mui.Box(c).Size(max(w, 8), h).Radius(h / 2).Background(bar) }
		group := func(key string, rows []float32) {
			mui.Row(c.Key(key)).Height(30).AlignItems(mui.Center).Gap(8).Margin(14, 0, 2, 2).Children(func() {
				mui.Box(c).Size(14, 14).Radius(4).Background(bar)
				line(sideW*0.2, 9)
			})
			for i, w := range rows {
				mui.Row(c.Key(key + fmt.Sprint(i))).Height(50).AlignItems(mui.Center).Gap(12).PaddingX(2).Children(func() {
					mui.Box(c).Size(34, 34).Radius(17).Background(bar).Shrink(0)
					mui.Column(c).Gap(7).Children(func() {
						line((sideW-80)*w, 10)
						line((sideW-80)*w*0.62, 8)
					})
				})
			}
		}
		group("a", []float32{0.9, 0.7, 0.98})
		group("b", []float32{0.84, 0.66})
		mui.Box(c).Grow(1)
		mui.Row(c).Height(48).AlignItems(mui.Center).Gap(10).PaddingX(2).Children(func() {
			mui.Box(c).Size(28, 28).Radius(14).Background(bar)
			line(sideW*0.3, 9)
		})
	})
}

const (
	bandW, bandH = float32(600), float32(440) // the code band's box, the face at its middle
	bandFace     = float32(76)                // the face in it
	bandHole     = float32(48)                // the face's plate: the band starts at its edge
	bandRow      = float32(16.5)              // a row's height
)

// coverBandGlyphs are the home page's code band's (web/src/splash/engine.ts GLYPHS, WORDS).
const coverBandGlyphs = "abcdefghijklmnopqrstuvwxyz0123456789{}[]()<>=+-*/&|!?:;.,_#$%@~^"

var coverBandWords = []string{"mygo", "satori", "iridium"}

// coverBand is each row's text (twice its length, it loops) and speed (cells a second, the sign
// its way), made once.
var coverBand = sync.OnceValue(func() (rows []struct {
	text  []string
	speed float32
}) {
	r := rand.New(rand.NewPCG(7, 11))
	n := int(math.Ceil(float64(bandH / bandRow)))
	for i := range n {
		var t []string
		for len(t) < 72 {
			if r.IntN(9) == 0 {
				for _, ch := range coverBandWords[r.IntN(len(coverBandWords))] {
					t = append(t, string(ch))
				}
				continue
			}
			t = append(t, string(coverBandGlyphs[r.IntN(len(coverBandGlyphs))]))
		}
		sign := float32(1)
		if i%2 == 1 {
			sign = -1
		}
		rows = append(rows, struct {
			text  []string
			speed float32
		}{t, sign * (0.9 + r.Float32()*2.1)})
	}
	return rows
})

// coverMain is the rest of the cover: the face in the code band, the name, address, and the
// light going along its line (连接中), or 重试.
func coverMain(c *mui.Context, d mainDraw, o float32, p railPalette, ground mui.Color) {
	it := d.cover
	box := mui.Box(c).Size(bandW, bandH).Clip()
	t := box.Loop("flow", 10*time.Minute, mui.Linear) * 600 // seconds
	cx, cy := bandW/2, bandH/2-36                           // the face's middle; the words go below it
	ink := p.ink
	box.Draw(func(pt *mui.Painter, r mui.Rect) {
		if o < 0.01 {
			return // the ground alone, so far
		}
		ten, _ := pt.MeasureText(0, mui.Span{Text: "0000000000", Font: "monospace", Size: 12, LetterSpacing: 3.6})
		cell := ten / 10
		if cell <= 0 {
			return
		}
		cols := int(r.W/cell) + 2
		spans := make([]mui.Span, cols)
		for i, row := range coverBand() {
			y := float32(i)*bandRow + 2
			off := row.speed * t
			start := int(math.Floor(float64(off)))
			frac := off - float32(start)
			x0 := r.X - frac*cell
			n := len(row.text)
			for k := range cols {
				x := x0 + float32(k)*cell + cell/2 - r.X
				dx, dy := x-cx, (y+bandRow/2-cy)*1.3
				dist := float32(math.Hypot(float64(dx), float64(dy)))
				a := 1 - (dist-bandHole)/(bandW/2-bandHole)
				a = min(max(a, 0), 1)
				a = a * a * 0.17
				// Fainter under the words below the face, so they read: softly, out to an ellipse
				// round them, no edge to it (otae-c #654: a box's edges looked a filter laid on).
				ex, ey := dx/150, (y+bandRow/2-(cy+bandHole+50))/62
				if e := float32(math.Sqrt(float64(ex*ex + ey*ey))); e < 1 {
					k := min(max((e-0.3)/0.7, 0), 1)
					a *= 0.25 + 0.75*k*k*(3-2*k)
				}
				col, g := ink.Alpha(a*o), row.text[((start+k)%n+n)%n]
				if col.A == 0 {
					g = " " // a span whose color is clear is in the theme's text color: white at night (otae-c #647)
				}
				spans[k] = mui.Span{Text: g, Font: "monospace", Size: 12, LetterSpacing: 3.6, Color: col}
			}
			pt.RichText(x0, r.Y+y, 0, spans...)
		}
	})
	box.Children(func() {
		// The face, on a plate of the ground with a hairline round it.
		plate := bandHole * 2
		mui.Column(c).Absolute().Left(cx-plate/2).Top(cy-plate/2).Size(plate, plate).Radius(plate/2).
			Background(ground).Border(1, p.edge.Alpha(o)).AlignItems(mui.Center).Justify(mui.Center).Children(func() {
			coverFace(c, it, bandFace, true, o, p)
		})
		mui.Column(c).Absolute().Left(0).Right(0).Top(cy + bandHole + 14).AlignItems(mui.Center).Gap(4).Children(func() {
			mui.Text(c, it.label).FontSize(17).Bold().TextColor(p.ink.Alpha(o))
			if h := hostOf(it.url); h != it.label {
				mui.Text(c, h).FontSize(12).Font("monospace").TextColor(p.ink3.Alpha(o))
			}
			mui.Box(c).Height(12)
			if d.stuck {
				b := mui.Row(c).Height(26).PaddingX(14).Radius(13).Border(1, p.edge.Alpha(o)).AlignItems(mui.Center).Cursor(mui.CursorPointer)
				if b.Hovered() {
					b.Background(p.fill.Alpha(o))
				}
				if b.Clicked() && d.retry != nil {
					d.retry()
				}
				b.Children(func() { mui.Text(c, say("重试")).FontSize(12).TextColor(p.ink2.Alpha(o)) })
				return
			}
			const w, glint = float32(128), float32(44)
			line := mui.Box(c).Size(w, 2).Radius(1).Background(p.ink.Alpha(0.08 * o)).Clip()
			at := line.Loop("glint", 1400*time.Millisecond, mui.EaseInOut)
			line.Children(func() {
				mui.Box(c).Absolute().Top(0).Left(-glint+(w+glint)*at).Size(glint, 2).LinearGradient(mui.LinearGradient{
					Angle: 90, Stops: []mui.GradientStop{{Color: p.ink.Alpha(0), At: 0}, {Color: p.ink.Alpha(0.6 * o), At: 0.5}, {Color: p.ink.Alpha(0), At: 1}},
				})
			})
			mui.Box(c).Height(6)
			mui.Text(c, say("连接中")).FontSize(12).TextColor(p.ink3.Alpha(o))
		})
	})
}

// railDark: is the rail drawn at night (the Iridiums' pages' theme, Config.Theme; auto: the
// system's)?
func railDark(c Config) bool {
	switch c.Theme {
	case "dark":
		return true
	case "light":
		return false
	}
	return mygo.Theme.IsDark()
}

// content is the main window's UI: the rail, and the page shown beside it.
func (m *mainWin) content(u *ui) mygo.Content {
	return mui.View(func(c *mui.Context) { m.drawIn(c, u) })
}

// drawIn draws m: its rail where it is (unless hidden), the page shown beside it, the window's
// keys as winChrome has them.
func (m *mainWin) drawIn(c *mui.Context, u *ui) {
	{
		d := m.draw
		if d.rail != nil {
			// The rail's menus and its popovers in the pages' look, not the theme's blue.
			c.SetTheme(d.rail.pal.theme())
		}
		// No rail (nothing in the list): as one hidden, with nothing to bring back.
		at, hidden := "left", true
		if d.rail != nil {
			at, hidden = d.rail.at, d.rail.hidden
		}
		shown := d.rail != nil && !hidden
		// The page's size, in its pixels: its layout (portrait) as it has it.
		w, h := c.Size()
		if shown && at == "top" {
			h -= railTopH + 1
		} else if shown {
			w -= railW + 1
		}
		z := d.zoom
		if z <= 0 {
			z = 1
		}
		tall := portrait(w/z, h/z)
		ch := chromeFor(runtime.GOOS, at, hidden, tall)
		ch.Expand = ch.Expand && d.rail != nil
		if m.win != nil && runtime.GOOS == "darwin" {
			if m.handle == 0 {
				m.handle = m.win.NativeHandle()
			}
			if ch.Lights != m.lights {
				m.lights = ch.Lights
				showLights(m.handle, ch.Lights)
			}
		}
		// What stands over the page's top bar's left end: a Mac's own buttons, the rail's key.
		inset := float32(0)
		if ch.OverPage {
			inset = lightsRoom(ch.Lights, c.TitleBar())
		}
		keyX := max(inset, 8)
		if ch.Expand {
			inset = keyX + expandSize + 8
		}
		u.setChrome(m, pageChrome{Keys: ch.Keys, Inset: inset / z})
		lit := ch.Lights > 0 && !ch.OverPage
		defer func() {
			if ch.Expand {
				m.expandKey(c, u, d.rail, keyX)
			}
		}()
		var root mui.Element
		if at == "top" {
			root = mui.Column(c).Fill().AlignItems(mui.Stretch)
		} else {
			root = mui.Row(c).Fill().AlignItems(mui.Stretch)
		}
		root.Children(func() {
			if shown {
				m.railView(c, u, d.rail, lit)
			}
			if d.page != nil {
				area := mui.Box(c).Grow(1).MinWidth(0)
				// The cover's fade, kept by the page's box: once gone, nothing of it is over the
				// page, which takes the pointer again (otae-c, 2026-12-07: an empty box left over it
				// took every press).
				o, g := float32(0), float32(0)
				if d.cover != nil && d.rail != nil {
					key := "cover:" + d.cover.url
					// The ground at once, while the page loads: a web view just made is white a moment
					// before its own ground takes (otae-c #641, dark: white, then black, then the
					// cover). It goes as the page has drawn.
					gk := "ground:" + d.cover.url
					if d.loading {
						area.Jump(gk, 1)
					}
					g = area.AnimateTo(gk, map[bool]float32{true: 1, false: 0}[d.loading], mui.Animation{Duration: 180 * time.Millisecond, NonMotion: true})
					// What is on it comes only if the page has not drawn within coverDelay (otae-c #604).
					if m.covered == nil {
						m.covered = map[string]bool{}
					}
					if !m.covered[d.cover.url] {
						m.covered[d.cover.url] = true
						area.Jump(key, 0)
					}
					a := mui.Animation{Duration: 180 * time.Millisecond, NonMotion: true}
					target := float32(0)
					if d.loading {
						target, a.Delay = 1, coverDelay
					}
					o = area.AnimateTo(key, target, a)
				}
				area.Children(func() {
					// The page coming in beneath, drawing (bringIn); the one shown over it.
					if d.under != nil {
						mui.WebView(c.Key(d.under), d.under).Absolute().Left(0).Top(0).Right(0).Bottom(0)
					}
					mui.WebView(c.Key(d.page), d.page).Absolute().Left(0).Top(0).Right(0).Bottom(0)
					if g >= 0.01 || o >= 0.01 {
						coverView(c, d, g, o, d.rail.pal, tall, inset)
					}
					// The rail moving: the page under its own paper at once, fading once it is
					// laid out again (veilPages).
					if d.rail != nil {
						veiled := time.Now().Before(m.veil)
						if veiled {
							area.Jump("veil", 1)
						}
						if v := area.AnimateTo("veil", map[bool]float32{true: 1, false: 0}[veiled], mui.Animation{Duration: veilOut, NonMotion: true}); v >= 0.01 {
							mui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Background(d.rail.pal.paper.Alpha(v))
						}
					}
				})
			}
		})
	}
}

var (
	// coverInbox: lucide's inbox, paired with iconPlus for the sidebar head's keys.
	coverInbox = mui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/></svg>`))
	// irLetters: web/src/ui.tsx IrMark's "Ir", in the text's color, on the 64 of its square.
	irLetters = mui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64"><path d="M20 18h6v28h-6zM32 28h5.6v3.2c1.4-2.4 3.6-3.6 6.4-3.6v5.8c-3.8 0-6.2 1.6-6.2 6V46H32z" fill="currentColor"/></svg>`))
	// iconRailLeft, iconRailTop: lucide's panel-left-open, panel-top-open, the rail's key as it
	// is hidden.
	iconRailLeft = mui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="18" x="3" y="3" rx="2"/><path d="M9 3v18"/><path d="m14 9 3 3-3 3"/></svg>`))
	iconRailTop  = mui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="18" x="3" y="3" rx="2"/><path d="M3 9h18"/><path d="m9 14 3 3 3-3"/></svg>`))
	iconPlus     = mui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12h14"/><path d="M12 5v14"/></svg>`))
	// iconSettings: lucide SlidersHorizontal, visually distinct from the web sidebar's server Settings gear (#462-4.1).
	iconSettings = mui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="21" x2="14" y1="4" y2="4"/><line x1="10" x2="3" y1="4" y2="4"/><line x1="21" x2="12" y1="12" y2="12"/><line x1="8" x2="3" y1="12" y2="12"/><line x1="21" x2="16" y1="20" y2="20"/><line x1="12" x2="3" y1="20" y2="20"/><line x1="14" x2="14" y1="2" y2="6"/><line x1="8" x2="8" y1="10" y2="14"/><line x1="16" x2="16" y1="18" y2="22"/></svg>`))
)

// pageFoot is the height of an Iridium's page's sidebar foot (web/src/sidebar.tsx Foot, h-14), at
// zoom 1: the gear's middle is level with its middle (otae-c, 2026-12-07: it sat higher).
const pageFoot = 56

// railView draws the rail, its gear level with the page's foot beside it.
// lit: a Mac's own buttons over it (winChrome), its first Iridium after them.
func (m *mainWin) railView(c *mui.Context, u *ui, r *railState, lit bool) {
	p := r.body()
	z := r.zoom
	if z <= 0 {
		z = 1
	}
	foot := max(0, pageFoot*z/2-railSlot/2)
	b := c.TitleBar()
	var bar mui.Element
	switch r.at {
	case "top":
		// A Mac's three buttons at its left end (lit): its first Iridium after them.
		left := float32(10)
		if lit && b.Left > 0 {
			left = b.Left + 10
		}
		bar = mui.Row(c).Height(railTopH).Background(p.bg).AlignItems(mui.Center).Padding(0, 10, 0, left).Gap(4)
		railGround(bar, r, 90)
	default:
		// A Mac's three buttons over its top (lit): its first Iridium below them; none in full
		// screen.
		top := float32(10)
		if lit && b.Bottom > 0 {
			top = b.Bottom + 10
		}
		bar = mui.Column(c).Width(railW).Background(p.bg).AlignItems(mui.Center).Padding(top, 0, foot, 0).Gap(4)
		railGround(bar, r, 180)
	}
	bar.DragWindow().Children(func() {
		for _, it := range r.items {
			m.railIcon(c.Key(it.url), u, r, it)
		}
		m.railKey(c.Key("add"), u, r, iconPlus, say("添加服务器"), "add")
		mui.Spacer(c).Grow(1)
		m.railHubKey(c.Key("hub"), u, r)
		m.railActionKey(c.Key("settings"), r, iconSettings, say("APP 设置"), false, func() {
			go func() {
				intent := map[string]any{"tab": "app", "toggle": true}
				if !m.sendToShown(u, r.shown, map[string]any{"openSettings": intent}) {
					u.openAppSettings("")
				}
			}()
		})
	})
	if r.at == "top" {
		mui.Box(c).Height(1).Background(p.edge)
	} else {
		mui.Box(c).Width(1).Background(p.edge)
	}
}

// Only the visible server gets repeat presses. A loading page still needs the
// usual openAppSettings path, which delivers the intent after ir:hello.
func (m *mainWin) sendToShown(u *ui, address string, message map[string]any) bool {
	u.mu.Lock()
	p := m.panes[address]
	ready := address != "" && address == m.shown && p != nil && !p.loading.Load()
	u.mu.Unlock()
	if ready {
		reply(p.page(), message)
	}
	return ready
}

// viewSize is c's view's size.
func viewSize(c *mui.Context) mui.Point {
	w, h := c.Size()
	return mui.Point{X: w, Y: h}
}

// outside: is at (in a view of size) past its edges?
func outside(at, size mui.Point) bool {
	return at.X < 0 || at.Y < 0 || at.X > size.X || at.Y > size.Y
}

// tearOut opens another window on address, its icon let go at at (m's coordinates) outside m:
// its top left about where it was let go.
func (m *mainWin) tearOut(u *ui, address string, at mui.Point) {
	if m.torn != nil {
		m.torn(address, at)
		return
	}
	go func() {
		b := m.win.ContentBounds()
		p := mygo.Point{X: b.X + int(at.X) - int(railW)/2, Y: b.Y + int(at.Y) - railSlot/2}
		u.openWindow(address, p)
	}()
}

// railIcon draws an Iridium in the rail.
func (m *mainWin) railIcon(c *mui.Context, u *ui, r *railState, it railItem) {
	p := r.body()
	shown := r.shown == it.url
	sw, sh := r.slot()
	slot := mui.Box(c).Size(sw, sh)
	hover := slot.Hovered()
	// Only the selected photo tilts. The hit target and status badges stay level.
	localMark := it.local && it.face == nil
	radius, angle := float32(railIcon/2), float32(0)
	switch {
	case shown:
		radius, angle = 7, r.tilt
		if localMark {
			radius = 12
		}
	case localMark:
		radius = 12
	}
	radius = slot.Animate("r", radius, 140*time.Millisecond)
	angle = slot.Animate("tilt", angle, 190*time.Millisecond)
	top := (sh - railIcon) / 2
	left := (sw - railIcon) / 2
	slot.Children(func() {
		size := float32(railIcon)
		if shown || localMark {
			card := mui.Box(c).Absolute().Left(left).Top(top).Size(railIcon, railIcon).Radius(radius).Rotate(angle)
			// The one shown on its plate, a face's rim in 头像框 (kumo #491, #507).
			railPickedSurface(card, r.pal)
			if !localMark {
				card.Background(railFrame(r))
				size -= 4
			}
		}
		inset := (railIcon - size) / 2
		icon := mui.Column(c).Absolute().Left(left+inset).Top(top+inset).Size(size, size).Radius(radius - inset).Rotate(angle).Clip().
			AlignItems(mui.Center).Justify(mui.Center)
		if it.face == nil {
			fg := p.ink2
			switch {
			case localMark: // on its white card
				fg = r.pal.ink
			case shown:
				icon.Background(r.pal.picked)
				fg = r.pal.ink
			case hover:
				icon.Background(p.fill2)
				fg = p.ink
			default:
				icon.Background(p.fill)
			}
			icon.TextColor(fg)
		} else {
			icon.Background(p.paper)
		}
		if !it.loggedIn {
			icon.Opacity(0.45)
		}
		icon.Children(func() {
			if it.face != nil {
				img := mui.Image(c, it.face).Size(size, size)
				if !it.loggedIn {
					img.Grayscale()
				}
			} else if it.local {
				// Iridium's mark (web/src/ui.tsx IrMark), its letters alone: the icon is its ground.
				mui.Icon(c, irLetters).Size(railIcon, railIcon)
			} else {
				size := float32(16)
				if utf8.RuneCountInString(it.letter) > 1 {
					size = 14
				}
				mui.Text(c, it.letter).FontSize(size).Bold()
			}
		})
		if !it.loggedIn {
			mui.Box(c).Absolute().Left(left-3).Top(top-3).Size(railIcon+6, railIcon+6).Radius(radius+3).
				Border(1.2, p.ink3).BorderStyle(mui.BorderDashed)
		}
		if it.running && it.asks == 0 {
			mui.Box(c).Absolute().Left(left+railIcon-10).Top(top+railIcon-10).Size(12, 12).Radius(6).
				Background(p.plus).Border(2.5, p.bg)
		}
		if it.asks > 0 {
			n := "9+"
			if it.asks < 10 {
				n = string(rune('0' + it.asks))
			}
			mui.Column(c).Absolute().Left(left+railIcon-12).Top(top+railIcon-12).MinWidth(17).Height(17).Radius(9).
				PaddingX(4).Background(p.warn).Border(2.5, p.bg).AlignItems(mui.Center).Justify(mui.Center).
				Children(func() { mui.Text(c, n).FontSize(10).Bold().TextColor(mui.Hex("#ffffff")) })
		}
	})
	label := it.label
	if !it.loggedIn {
		label += " · " + say("未登录")
	}
	railTip(c, slot, label, r)
	slot.Label(label).Cursor(mui.CursorPointer).Drag(it.url)
	if from, ok := mui.Drop[string](slot); ok && from != it.url {
		go u.reorder(from, it.url)
	}
	// Let go outside the window: another window, showing it (kumo #185).
	if at, ok := slot.DragMissed(); ok && it.loggedIn && outside(at, viewSize(c)) {
		m.tearOut(u, it.url, at)
	}
	if slot.Clicked() {
		u.setFront(m)
		go func() {
			if shown && m.sendToShown(u, it.url, map[string]any{"goHome": true}) {
				return
			}
			u.switchTo(it.url)
		}()
	}
	url := it.url
	// Drawn in the window as the pages' menus (otae-c, 2026-12-03: the system's on Windows).
	slot.PopoverMenu(func(menu *mui.Menu) {
		if menu.Item(say("授权操作")).Disabled(it.local || !it.loggedIn).Chosen() {
			go u.openAppSettings(url)
		}
		if menu.Item(say("改名")).Chosen() {
			m.edit = railEdit{url: url, open: true, text: strings.TrimSuffix(it.label, " · "+say("未登录"))}
			m.editing.Store(true)
			if it.local && it.label == say("此电脑") {
				m.edit.text = ""
			}
		}
		if menu.Item(say("重新载入")).Disabled(!it.loggedIn).Chosen() {
			go u.reloadServer(url)
		}
		if menu.Item(say("收起服务器栏")).Chosen() {
			go u.setRailHidden(true)
		}
		menu.Separator()
		if it.local {
			if menu.Item(say("在左侧栏隐藏")).Chosen() {
				go u.hideLocal(true)
			}
		} else if menu.Item(say("移除")).Danger().Chosen() {
			go u.removeServer(url, it.label)
		}
	}, railMenu(r.pal))
	if m.edit.url == it.url {
		mui.Popover(c, slot, &m.edit.open, func() {
			in := mui.TextInput(c, &m.edit.text).Width(200).AutoFocus().Placeholder(it.label)
			if !m.edit.focused {
				// The page had the keyboard: AutoFocus alone left it there.
				m.edit.focused = true
				in.Focus()
			}
			if in.Submitted() {
				m.edit.open = false
				name, url := m.edit.text, it.url
				go func() { u.retitle(url, name); u.railRefresh(); u.tellTitle(url) }()
			}
		})
		if !m.edit.open {
			m.edit = railEdit{}
			m.editing.Store(false)
		}
	}
}

// expandSize is the rail's key at the window's top left, the rail hidden: as large as the pages'
// top bar keys (32), in the middle of their 48.
const expandSize = 32

// expandKey draws the key bringing the hidden rail back (kumo #185), at x from the window's left:
// at the top bar's left end, as the pages' [Ir] of their sidebar shut (docs/前端设计规范.md
// 侧栏收起). The rail put away and brought back is the app's (Config.RailHidden).
func (m *mainWin) expandKey(c *mui.Context, u *ui, r *railState, x float32) {
	p := r.body()
	icon := iconRailLeft
	if r.at == "top" {
		icon = iconRailTop
	}
	label := say("展开服务器栏")
	key := mui.Column(c.Key("expand")).Absolute().Left(x).Top((48-expandSize)/2).Size(expandSize, expandSize).Radius(6).
		AlignItems(mui.Center).Justify(mui.Center).TextColor(p.ink2)
	if key.Hovered() {
		railPickedSurface(key, r.pal)
		key.TextColor(r.pal.ink)
	}
	key.Children(func() { mui.Icon(c, icon).Size(17, 17) })
	mui.TooltipBase(c, key, func(tip mui.Element) {
		tip.AttachTo(key, mui.AnchorBottom, mui.AnchorTop).MarginY(4)
		tip.Padding(5, 9).Radius(7).Background(p.ink).TextColor(p.paper)
		tip.Children(func() { mui.Text(c, label).FontSize(12).Bold() })
	})
	key.Label(label).Cursor(mui.CursorPointer)
	if key.Clicked() {
		go u.setRailHidden(false)
	}
}

// setRailHidden puts the rail away in every window, or brings it back (Config.RailHidden).
func (u *ui) setRailHidden(on bool) {
	if c, err := updateConfig(func(c *Config) { c.RailHidden = on }); err == nil {
		u.railRefresh()
		u.tellAppState(c)
		go mygo.App.SetMenu(u.menuBar()) // 显示服务器栏 checked as it is
	}
}

// railHiddenNow: is the rail put away now?
func railHiddenNow() bool {
	c, _ := loadConfig()
	return c.RailHidden
}

// railKeysJS is put in the pages of the main window: Ctrl+Tab shows the next Iridium in the rail,
// Ctrl+Shift+Tab the one before (ir:rail:next, prev). GTK keeps Ctrl+Tab from a menu's keys.
const railKeysJS = `addEventListener("keydown",function(e){if(e.ctrlKey&&!e.metaKey&&!e.altKey&&e.key==="Tab"){e.preventDefault();e.stopPropagation();var w=window._wails;if(w&&w.invoke)w.invoke("ir:rail:"+(e.shiftKey?"prev":"next"))}},true);`

// railKey draws a rail key that opens a view of the app's own page (+ 添加服务器).
func (m *mainWin) railKey(c *mui.Context, u *ui, r *railState, icon *mui.SVG, label, view string) {
	on := r.shown == "" && r.view == view
	m.railActionKey(c, r, icon, label, on, func() { go u.showHome(view) })
}

// railActionKey draws a rail button with tooltip and click action.
func (m *mainWin) railActionKey(c *mui.Context, r *railState, icon *mui.SVG, label string, on bool, run func()) {
	p := r.body()
	sw, sh := r.slot()
	slot := mui.Box(c).Size(sw, sh)
	hover := slot.Hovered()
	radius := slot.Animate("r", map[bool]float32{true: 12, false: railIcon / 2}[on || hover], 140*time.Millisecond)
	left := (sw - railIcon) / 2
	top := (sh - railIcon) / 2
	slot.Children(func() {
		key := mui.Column(c).Absolute().Left(left).Top(top).Size(railIcon, railIcon).Radius(radius).
			AlignItems(mui.Center).Justify(mui.Center).TextColor(p.ink2)
		switch {
		case on:
			railPickedSurface(key, r.pal)
			key.TextColor(r.pal.ink)
		case hover:
			key.Background(p.fill).TextColor(p.ink)
		}
		key.Children(func() { mui.Icon(c, icon).Size(18, 18) })
	})
	railTip(c, slot, label, r)
	slot.Label(label).Cursor(mui.CursorPointer)
	if slot.Clicked() {
		run()
	}
}

// railHubKey draws the rail button for the standalone mixed Inbox & Favorites window, with an
// amber badge when pending todo items exist across servers.
func (m *mainWin) railHubKey(c *mui.Context, u *ui, r *railState) {
	p := r.body()
	on := r.hubOpen
	sw, sh := r.slot()
	slot := mui.Box(c).Size(sw, sh)
	hover := slot.Hovered()
	radius := slot.Animate("r", map[bool]float32{true: 12, false: railIcon / 2}[on || hover], 140*time.Millisecond)
	left := (sw - railIcon) / 2
	top := (sh - railIcon) / 2
	slot.Children(func() {
		key := mui.Column(c).Absolute().Left(left).Top(top).Size(railIcon, railIcon).Radius(radius).
			AlignItems(mui.Center).Justify(mui.Center).TextColor(p.ink2)
		switch {
		case on:
			railPickedSurface(key, r.pal)
			key.TextColor(r.pal.ink)
		case hover:
			key.Background(p.fill).TextColor(p.ink)
		}
		key.Children(func() { mui.Icon(c, coverInbox).Size(18, 18) })
		if r.todo > 0 {
			n := "9+"
			if r.todo < 10 {
				n = string(rune('0' + r.todo))
			}
			mui.Column(c).Absolute().Left(left+railIcon-12).Top(top+railIcon-12).MinWidth(17).Height(17).Radius(9).
				PaddingX(4).Background(p.warn).Border(2.5, p.bg).AlignItems(mui.Center).Justify(mui.Center).
				Children(func() { mui.Text(c, n).FontSize(10).Bold().TextColor(mui.Hex("#ffffff")) })
		}
	})
	label := say("收件箱与收藏")
	railTip(c, slot, label, r)
	slot.Label(label).Cursor(mui.CursorPointer)
	if slot.Clicked() {
		go u.openHub("")
	}
}

// railTip is a name shown beside what the pointer rests on in the rail, over the page beside it
// (at its right, or below as the rail is at the window's left or top): ink, the paper's color for
// its letters.
func railTip(c *mui.Context, at mui.Element, label string, r *railState) {
	p := r.pal
	mui.TooltipBase(c, at, func(tip mui.Element) {
		if r.at == "top" {
			tip.AttachTo(at, mui.AnchorBottom, mui.AnchorTop).MarginY(2)
		} else {
			tip.AttachTo(at, mui.AnchorEnd, mui.AnchorStart).MarginStart(2)
		}
		tip.Padding(5, 9).Radius(7).Background(p.ink).TextColor(p.paper)
		tip.Children(func() { mui.Text(c, label).FontSize(12).Bold() })
	})
}

// syncFaces fetches each Iridium's face in the background and refreshes the rail and favorites if
// any changed (since the app opens straight into an Iridium without opening the built-in page).
func (u *ui) syncFaces() {
	u.mu.Lock()
	u.facesAt = time.Now()
	u.mu.Unlock()
	c, _ := loadConfig()
	if _, changed := refreshFaces(c); changed {
		u.railRefresh()
		u.hubRefresh()
		u.redraw()
	}
}

// syncFacesSoon is syncFaces unless done in the last 20 s: as an Iridium's stream comes up (one
// added, logged in to, or back), its face had then, not at the app's next start (otae-c #577: a
// server added kept its letter in the rail).
func (u *ui) syncFacesSoon() {
	u.mu.Lock()
	recent := time.Since(u.facesAt) < 20*time.Second
	u.mu.Unlock()
	if !recent {
		u.syncFaces()
	}
}

// reloadServer loads address's page again, wherever it is.
func (u *ui) reloadServer(address string) {
	go u.syncFaces()
	u.mu.Lock()
	var ps []*mygo.Page
	for _, p := range u.panes {
		if u.shows[p.name] == address {
			ps = append(ps, p.page())
		}
	}
	u.mu.Unlock()
	for _, p := range ps {
		p.Reload()
	}
}

// removeServer takes address out of the list once the person says so here (as 移除 in the app's
// page, pressed twice there).
func (u *ui) removeServer(address, label string) {
	u.mu.Lock()
	var parent *mygo.Window
	if u.main != nil {
		parent = u.main.win
	}
	u.mu.Unlock()
	r, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: parent, Type: mygo.MessageWarning, Message: fmt.Sprintf(say("移除 %s？"), label),
		Detail: say("断开该服务器的接入，保留已有 Link。"), Buttons: []string{say("移除"), say("取消")}, DefaultButton: 1, CancelButton: 1,
		DestructiveButtons: []int{0}})
	if err != nil || r.Button != 0 {
		return
	}
	if c, err := updateConfig(func(c *Config) { c.remove(address) }); err == nil {
		u.joins.Sync(c)
		u.gone(address)
		u.redraw()
	}
}

// hideLocal hides this computer's Iridium in the rail (on), or shows it again.
func (u *ui) hideLocal(on bool) {
	_, _ = updateConfig(func(c *Config) { c.HideLocal = on })
	if on {
		c, _ := loadConfig()
		if l := c.local(); l != nil {
			u.leave(l.URL)
		}
	}
	u.redraw()
}

// tellTheme tells every page open but from (whose choice it is) the day or night chosen: an
// Iridium's page reads it from its address once, as it loads (themed), and one loaded before
// stayed as it was beside a rail of the new one (otae-c, 2026-12-03). {"theme"} alone: a page
// from before this does nothing with it (web/src/irapp.ts).
func (u *ui) tellTheme(from *mygo.Page, theme string) {
	for _, p := range u.everyPage(from) {
		reply(p, map[string]string{"theme": theme})
	}
}

// setLook keeps 风味装饰 (verb fun, arg "1" or "0") or the language (lang: zh, en; "" each page
// its own) as the app's, and tells every page open but from: its own pages, every Iridium's.
func (u *ui) setLook(from *mygo.Page, verb, arg string) {
	var v any
	switch {
	case verb == "fun":
		on := arg == "1" || arg == "on"
		_, _ = updateConfig(func(c *Config) { c.Fun = on })
		v = on
	case verb == "tint" && validTint(arg) && arg != "":
		_, _ = updateConfig(func(c *Config) { c.Tint = arg })
		v = arg
	case verb == "railtint" && validTint(arg):
		_, _ = updateConfig(func(c *Config) { c.RailTint = arg })
		v = arg
		u.railRefresh()
	case verb == "frame" && (arg == "" || validTint(arg) && arg != "ink" && arg != "wave"):
		_, _ = updateConfig(func(c *Config) { c.FaceRim = arg })
		v = arg
		u.railRefresh()
	case verb == "lang" && (arg == "zh" || arg == "en" || arg == ""):
		_, _ = updateConfig(func(c *Config) { c.Lang = arg })
		v = arg
		// The rail, the tray and the menus in it too (words.go).
		takeLang(arg)
		go mygo.App.SetMenu(u.menuBar())
		u.redraw()
	default:
		return
	}
	ps := u.everyPage(from)
	go func() {
		for _, p := range ps {
			reply(p, map[string]any{verb: v})
		}
	}()
}

// everyPage is every page open, the app's own first, but from.
func (u *ui) everyPage(from *mygo.Page) []*mygo.Page {
	var ps []*mygo.Page
	for _, p := range u.everyPane() {
		if v := p.view.Load(); v != nil {
			if pg := v.Page(); pg != from {
				ps = append(ps, pg)
			}
		}
	}
	return ps
}

// tellTitle tells address's pages the name it goes by here, given in the rail.
func (u *ui) tellTitle(address string) {
	c, _ := loadConfig()
	u.mu.Lock()
	var ps []*mygo.Page
	for _, p := range u.panes {
		if u.shows[p.name] == address {
			ps = append(ps, p.page())
		}
	}
	u.mu.Unlock()
	for _, p := range ps {
		reply(p, u.hello(c, address))
	}
}
