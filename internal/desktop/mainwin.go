package desktop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
)

// The main window (otae-c, 霓虹, 2026-11-26; docs/app.md "主窗口"): a rail of the Iridiums at its
// left, as Discord's servers (rail.go), the page of the one chosen at its right. Each Iridium's
// page is a web view of its own (a pane: pane.go), made as it is first shown and kept as another
// is shown: its connections, where it was scrolled, what was typed. The app's own page
// (web/src/appwin) is a pane too, the home: who one is (the first start, no rail then), 添加服务器
// (the rail's +), 本机与授权 (the rail's foot, ⌘,). There is no small window of the app's own
// any more (the picker).
//
// There may be several such windows (kumo #185, 2026-12-15): an Iridium's icon dragged out of the
// rail and let go outside the window opens another, showing it; each has the whole rail and
// switches as the first does, its pages its own (the same Iridium open in two is two pages). The
// one used last (u.main) is the one the tray, the hub, the menus and ⌘1–9 show things in. There
// are no windows of one Iridium alone any more.

// mainWin is the main window. Its fields are u.mu's, but draw: the main thread's.
type mainWin struct {
	win   *mygo.Window
	home  *pane            // the app's own page
	panes map[string]*pane // each Iridium's page here, by address
	shown string           // the Iridium shown; "": the home
	// lastShown is the server shown before opening the home pane (#console), so clicking
	// the rail button again returns straight to it.
	lastShown   string
	railOut     atomic.Bool // the rail stands beside the page (drawIn)
	view        string      // the home's part: who, add, console
	focusServer string      // server detail requested before the home page's first hello
	// hiddenAt, lastURL, evictTimer: background server WebView LRU eviction (u.mu's).
	hiddenAt   map[string]time.Time
	lastURL    map[string]string
	evictTimer *time.Timer
	closed     bool
	// incoming: the Iridium coming in, its page drawn under the one shown till it has drawn
	// what it is to show (bringIn); settled: told so.
	incoming string
	settled  chan struct{}
	goneAt   time.Time // when a page here last lost its web process (remake)
	seq      int       // each switch's number: one overtaken by a later one is not finished

	draw mainDraw // what the window draws (main thread only)
	// covered: the Iridiums whose cover has been drawn (main thread only): one's first starts
	// unseen, and comes only if its page takes longer than coverDelay.
	covered map[string]bool
	// veil: till when the page is covered in its own paper as the rail moves (main thread only).
	veil time.Time
	edit railEdit // a name being given in the rail (main thread only)
	// focusPage: restore the page's keyboard focus once the rail is idle (main thread).
	focusPage bool
	// torn: an icon let go outside the window, in tests (tearOut); nil: another window opens.
	torn func(address string, at mui.Point)
	// told: what its pages were told of its keys (pageChrome; toldMu's), toldAny once told.
	// lights: a Mac's own buttons as last shown (winChrome; main thread), 3 as it is made.
	frame   Frame // where it is and how large (u.mu's): kept for the next start (keepWindows)
	toldMu  sync.Mutex
	told    pageChrome
	toldAny bool
	lights  int
	// handle: its NSWindow (a Mac; main thread).
	handle uintptr
}

// mainDraw is what the main window draws, set on the main thread (win.Update).
type mainDraw struct {
	page *mygo.WebView // the page shown
	zoom float32       // the pages' zoom: their points to the window's
	rail *railState    // nil: no rail (no Iridium in the list)
	// cover: the Iridium shown, as the rail has it, over its page while that loads (loading),
	// faded out once it has drawn; nil: the app's own page.
	cover    *railItem
	loading  bool
	starting bool    // the Iridium shown answered 503 starting (update restart)
	stuck    bool    // the page shown still loading after loadPatience: the cover offers retry
	unseen   bool    // the window is minimized or hidden: the cover is still
	retry    func()  // loads it again (main thread)
	sideW    float32 // the pages' sidebar, in the window's points: its skeleton on the cover
	// under: the page coming in (incoming), drawn beneath the one shown so that it draws.
	under *mygo.WebView
}

// homeName is the home's page's name (u.names).
const homeName = "home"

// mainWindow is the window used last, made (and shown) if there is none: where and as large as
// a window was last.
func (u *ui) mainWindow() *mainWin {
	u.mu.Lock()
	m := u.main
	u.mu.Unlock()
	if m != nil {
		return m
	}
	c, _ := loadConfig()
	f := defaultFrame
	if len(c.Windows) > 0 {
		f = c.Windows[0].Frame.or(defaultFrame)
	}
	return u.newMain(f)
}

// openWindow opens another window on address, its top left at at (on the screen), as large as the
// one used last: an icon dragged out of the rail and let go there (railIcon), the only way to
// another window (kumo #229).
func (u *ui) openWindow(address string, at mygo.Point) {
	f := defaultFrame
	u.mu.Lock()
	front := u.main
	u.mu.Unlock()
	if front != nil {
		f.W, f.H = front.win.Size()
	}
	f.X, f.Y = at.X, at.Y
	if m := u.newMain(f); m != nil {
		u.switchToIn(m, address, address+"/")
	}
}

// newMain makes a window with a rail (made the one used last), at f.
func (u *ui) newMain(f Frame) *mainWin {
	c, _ := loadConfig()
	m := &mainWin{panes: map[string]*pane{}, lights: 3, frame: f}
	opts := lit(mygo.WindowOptions{
		Title: "Iridium", Width: f.W, Height: f.H, X: f.X, Y: f.Y, MinWidth: 420, MinHeight: 480,
		Content: m.content(u),
	})
	if runtime.GOOS != "darwin" {
		opts.AutoHideMenuBar = true // the menu only for its keys (bridge.go menuBar)
	}
	if !onScreen(mygo.Rectangle{X: opts.X, Y: opts.Y, Width: opts.Width, Height: opts.Height}) {
		opts.X, opts.Y = 0, 0 // mygo centres it
		if wa := mygo.Screen.PrimaryDisplay().WorkArea; wa.Width > 0 {
			opts.Width, opts.Height = min(opts.Width, wa.Width), min(opts.Height, wa.Height)
		}
	}
	w := mygo.NewWindow(opts)
	if runtime.GOOS != "darwin" && len(u.icon) > 0 {
		_ = w.SetIcon(u.icon)
	}
	if isPhone {
		phonePaper(w, c)
	}
	m.win = w
	u.watchDock(w)
	view := "add"
	if len(c.Servers) == 0 {
		view = firstView
	}
	m.view = view
	home, err := u.newHome(w, c, view)
	if err != nil {
		appLog()("main window: %v", err)
		w.Close()
		return nil
	}
	m.home = home
	u.mu.Lock()
	u.main = m
	u.mains = append(u.mains, m)
	u.wins = append(u.wins, w)
	u.win = w
	u.mu.Unlock()
	go u.keepWindows()
	w.OnFocus(func() {
		// Give a closing rail menu time to report its choice. The next frame checks
		// whether the press that brought the window forward is still in progress.
		time.AfterFunc(80*time.Millisecond, func() {
			w.Update(func() { m.focusPage = true })
		})
		if u.setFront(m) {
			go u.keepWindows() // which is in front, for the next start
		}
		u.mu.Lock()
		at := m.shown
		u.mu.Unlock()
		if at != "" {
			go updateConfig(func(c *Config) {
				if c.server(at) != nil {
					c.Current = at
				}
			})
		}
	})
	w.OnClosed(func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		m.closed = true
		if m.evictTimer != nil {
			m.evictTimer.Stop()
			m.evictTimer = nil
		}
		u.wins = slices.DeleteFunc(u.wins, func(x *mygo.Window) bool { return x == w })
		for _, x := range u.panes {
			if x.win == w {
				x.stopRecovery()
				delete(u.shows, x.name)
				delete(u.names, x.page())
			}
		}
		delete(u.names, m.home.page())
		u.panes = slices.DeleteFunc(u.panes, func(x *pane) bool { return x.win == w })
		u.mains = slices.DeleteFunc(u.mains, func(x *mainWin) bool { return x == m })
		// Closing cancels only the pending navigation, not the server startup.
		if u.waiting == m {
			u.waiting = nil
		}
		if u.main == m {
			u.main = nil
			if n := len(u.mains); n > 0 {
				u.main = u.mains[n-1]
			}
		}
		go u.keepWindows()
		if u.win == w {
			u.win = nil
			if n := len(u.wins); n > 0 {
				u.win = u.wins[n-1]
			}
		}
	})
	u.keepFrame(w, func(f Frame) {
		u.mu.Lock()
		m.frame = f
		u.mu.Unlock()
		u.keepWindows()
	})
	followMax(w, func() []*mygo.Page { return u.pagesIn(w) })
	u.railRefresh()
	w.Focus()
	return m
}

// newHome is the app's own page in w, at part view.
func (u *ui) newHome(w *mygo.Window, c Config, view string) (*pane, error) {
	v, err := w.NewWebView(mygo.WebViewOptions{URL: themed("/#" + view), Page: pageOptions("", railKeys(c), c.Zoom)})
	if err != nil {
		return nil, err
	}
	p := &pane{name: homeName, win: w}
	p.loading.Store(true)
	p.view.Store(v)
	u.guard(v.Page(), "")
	u.named(v.Page(), homeName)
	return p, nil
}

// mainOf is the window with a rail w is; nil: none.
func (u *ui) mainOf(w *mygo.Window) *mainWin {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, m := range u.mains {
		if m.win == w {
			return m
		}
	}
	return nil
}

// keepWindows keeps the windows with a rail as they are now (Config.Windows), for the next start:
// each one's frame and the Iridium it shows, and which is in front. Not as the app quits (its
// windows closing then are all opened again), nor as the last one is closed (it opens again where
// it was). Many run at once (a window opened, focused, moved): each looks at the windows under
// the file's lock, so the last written is the latest. Lock order: cfgMu (updateConfig), then
// u.mu; nothing holding u.mu calls updateConfig.
func (u *ui) keepWindows() {
	_, _ = updateConfig(func(c *Config) {
		u.mu.Lock()
		quitting := u.quitting
		var ws []WinPlace
		front := 0
		for i, m := range u.mains {
			ws = append(ws, WinPlace{Frame: m.frame, Server: m.shown})
			if m == u.main {
				front = i
			}
		}
		u.mu.Unlock()
		if quitting || len(ws) == 0 {
			return
		}
		if keptHook != nil {
			keptHook()
		}
		c.Windows, c.FrontWindow = ws, front
	})
}

// keptHook, in tests, runs as keepWindows has looked at the windows, before it writes them (the
// file's lock held, not u.mu).
var keptHook func()

// setFront makes m the window used last: in front, what the tray, the hub and the menus show
// things in; changed: it was not before.
func (u *ui) setFront(m *mainWin) (changed bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !slices.Contains(u.mains, m) {
		return false
	}
	changed = u.main != m
	u.main = m
	if slices.Contains(u.wins, m.win) {
		u.win = m.win
	}
	return changed
}

// showServer shows address in the main window, at link ("": as its page is; its first page if
// it has none yet): in its window of its own if it has one.
func (u *ui) showServer(address, link string) { u.showServerThen(address, link, nil) }

// settleWait: how long a page coming in is waited for to say it has drawn (one of before never
// says).
const settleWait = 500 * time.Millisecond

// bringIn draws p (address's page, made and loaded before) under the page shown, has before do
// what it is to do there (a row to go to), and waits till it says it has drawn that (ir:settled),
// or settleWait: shown then, it is shown as it is to be, not as it was left and then changed
// (otae-c, 2026-12-07: a favorite of another Iridium pressed, its page flashed as it went).
func (u *ui) bringIn(m *mainWin, address string, p *pane, before func(*mygo.Page)) {
	ch := make(chan struct{}, 1)
	u.mu.Lock()
	m.incoming, m.settled = address, ch
	u.mu.Unlock()
	u.railRefresh()
	if before != nil {
		before(p.page())
	}
	reply(p.page(), map[string]any{"settle": true})
	t0 := time.Now()
	select {
	case <-ch:
		appLog()("switch %s: drawn in %v", address, time.Since(t0).Round(time.Millisecond))
	case <-time.After(settleWait):
		appLog()("switch %s: not drawn in %v", address, settleWait)
	}
	u.mu.Lock()
	if m.incoming == address {
		m.incoming, m.settled = "", nil
	}
	u.mu.Unlock()
}

// settledIn: pg has drawn what it was to (web/src/irapp.ts settle).
func (u *ui) settledIn(pg *mygo.Page) {
	if p := u.paneOf(pg); p != nil {
		u.painted(p)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, m := range u.mains {
		if m.settled == nil {
			continue
		}
		if p := m.panes[m.incoming]; p != nil && p.view.Load() != nil && p.page() == pg {
			select {
			case m.settled <- struct{}{}:
			default:
			}
		}
	}
}

// showServerThen shows address in the window used last (link: loaded there); before: done in its
// page first, as it comes in under the one shown (bringIn), when that is loaded already.
func (u *ui) showServerThen(address, link string, before func(*mygo.Page)) {
	if m := u.mainWindow(); m != nil {
		u.showServerIn(m, address, link, before)
	}
}

// showServerIn is showServerThen in m.
func (u *ui) showServerIn(m *mainWin, address, link string, before func(*mygo.Page)) {
	u.mu.Lock()
	p := m.panes[address]
	savedURL := m.lastURL[address]
	u.mu.Unlock()
	if p == nil {
		if link == "" {
			if savedURL != "" {
				link = savedURL
			} else {
				link = address + "/"
			}
		}
		p = &pane{}
		if err := u.newPane(p, m.win, address, link); err != nil {
			appLog()("pane %s: %v", address, err)
			return
		}
		u.mu.Lock()
		m.panes[address] = p
		if m.lastURL == nil {
			m.lastURL = map[string]string{}
		}
		m.lastURL[address] = cleanPaneURL(link, address+"/")
		u.mu.Unlock()
	} else if link != "" {
		u.mu.Lock()
		if m.lastURL == nil {
			m.lastURL = map[string]string{}
		}
		m.lastURL[address] = cleanPaneURL(link, address+"/")
		p.stopRecovery()
		p.failed.Store(false)
		p.empty.Store(false)
		u.mu.Unlock()
		if err := p.page().LoadURL(themed(link)); err != nil {
			u.paneFailed(p, address, false)
		}
	} else {
		n := p.loads.Load()
		if p.dead(address, p.page().URL()) {
			u.recoverPane(p, address, n, p.page().LoadURL)
			u.showPane(m, address, p)
			return
		}
		u.mu.Lock()
		in := m.shown != address && !p.loading.Load()
		u.mu.Unlock()
		// Restarting for an update: its page may be the daemon's starting one, which never says
		// it has drawn. Shown at once, not after settleWait.
		u.side.Lock()
		in = in && !u.side.sides[address].Starting
		u.side.Unlock()
		if in {
			// Waited for off the caller's thread (some are the main one, which draws it).
			u.mu.Lock()
			m.seq++
			mine := m.seq
			u.mu.Unlock()
			go func() {
				u.bringIn(m, address, p, before)
				u.mu.Lock()
				last := m.seq == mine
				u.mu.Unlock()
				if last {
					u.showPane(m, address, p)
				}
			}()
			return
		}
		if before != nil {
			before(p.page())
		}
	}
	u.showPane(m, address, p)
}

// showPane makes address's page p the one the main window shows.
func (u *ui) showPane(m *mainWin, address string, p *pane) {
	u.mu.Lock()
	m.seq++ // a switch still waiting is overtaken
	prev := m.shown
	m.shown = address
	m.lastShown = address
	delete(m.hiddenAt, address)
	if prev != "" && prev != address {
		u.markHiddenLocked(m, prev)
	}
	u.mu.Unlock()
	u.evictHiddenPanes(m)
	_, _ = updateConfig(func(c *Config) { c.Current = address })
	u.keepWindows()
	c, _ := loadConfig()
	title := "Iridium"
	if s := c.server(address); s != nil {
		title = windowTitle(s.Title)
	}
	m.win.SetTitle(title)
	u.railRefresh()
	m.win.Restore()
	m.win.Show()
	m.win.Focus()
	p.view.Load().Focus()
	u.redraw()
}

// openConsole opens 应用设置 (#console) in the window used last.
func (u *ui) openConsole() {
	u.openConsoleServer("")
}

// openConsoleServer is openConsole at targetServer's card of 权限配置 ("": as it opens).
func (u *ui) openConsoleServer(targetServer string) {
	if m := u.mainWindow(); m != nil {
		u.showHomeWith(m, "console", targetServer)
	}
}

// openUpdates opens 应用设置 at its 更新, and looks for one.
func (u *ui) openUpdates() {
	if m := u.mainWindow(); m != nil {
		u.showHomeWith(m, "console", "update")
		go u.upd.check(true)
	}
}

// openConsoleIn shows #console in m with first-frame ConsoleState pre-injected.
func (u *ui) openConsoleIn(m *mainWin) {
	u.showHomeWith(m, "console", "")
}

// toggleConsoleIn toggles #console in m: if already there, returns to the server shown
// before (or the current/first logged-in server in the rail).
func (u *ui) toggleConsoleIn(m *mainWin) {
	u.mu.Lock()
	inConsole := m.shown == "" && m.view == "console"
	prev := m.lastShown
	u.mu.Unlock()
	if !inConsole {
		u.openConsoleIn(m)
		return
	}
	c, _ := loadConfig()
	if target := u.consoleBackTarget(c, prev); target != "" {
		u.showServerIn(m, target, "", nil)
	} else {
		u.showHomeIn(m, firstView)
	}
}

func (u *ui) consoleBackTarget(c Config, prev string) string {
	ok := func(a string) bool {
		if a == "" {
			return false
		}
		s := c.server(a)
		if s == nil {
			return false
		}
		if s.Local && loopback(s.URL) {
			st, _ := u.here.get()
			return st != "未运行" && u.here.currentServerError() != ServerErrorDatabaseNewer
		}
		return s.LoggedIn
	}
	switch {
	case ok(prev):
		return prev
	case ok(c.current()):
		return c.current()
	default:
		if target := u.nextShown(""); target != "" && ok(target) {
			return target
		}
		for _, s := range c.Servers {
			if ok(s.URL) {
				return s.URL
			}
		}
		return ""
	}
}

// showHome shows the app's own page in the window used last, at part view (who, add, console).
func (u *ui) showHome(view string) {
	if m := u.mainWindow(); m != nil {
		u.showHomeIn(m, view)
	}
}

// showHomeIn is showHome in m.
func (u *ui) showHomeIn(m *mainWin, view string) {
	u.showHomeWith(m, view, "")
}

func (u *ui) showHomeWith(m *mainWin, view, focusServer string) {
	u.mu.Lock()
	m.seq++ // a switch still waiting is overtaken
	prev := m.shown
	m.shown, m.view = "", view
	waiting := m.home.loading.Load()
	if waiting {
		m.focusServer = focusServer
	}
	if prev != "" {
		m.lastShown = prev
		u.markHiddenLocked(m, prev)
	}
	u.mu.Unlock()
	u.evictHiddenPanes(m)
	go u.keepWindows()
	if !waiting {
		c, _ := loadConfig()
		reply(m.home.page(), u.homeView(c, view, focusServer))
	}
	m.win.SetTitle("Iridium")
	u.railRefresh()
	m.win.Restore()
	m.win.Show()
	m.win.Focus()
	m.home.view.Load().Focus()
}

// homeHello restores this window's view if the rail was pressed before the
// page subscribed or a reload landed on the original login URL.
func (u *ui) homeHello(w *mygo.Window, c Config) map[string]any {
	if m := u.mainOf(w); m != nil {
		u.mu.Lock()
		m.home.loading.Store(false)
		shown, view, focus := m.shown, m.view, m.focusServer
		m.focusServer = ""
		u.mu.Unlock()
		if shown == "" {
			return u.homeView(c, view, focus)
		}
	}
	return u.pageState(c)
}

func (u *ui) homeView(c Config, view, focusServer string) map[string]any {
	if view != "console" {
		msg := u.pageState(c)
		msg["view"] = view
		if u.here.currentServerError() == "" {
			if _, err := u.here.get(); err != nil && !errors.Is(err, ErrDatabaseNewer) {
				if local := c.local(); local != nil {
					ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
					up := answers(ctx, local.URL)
					cancel()
					if up {
						u.here.set(localRunning, nil)
						msg = u.pageState(c)
						msg["view"] = view
						return msg
					}
				}
				msg["error"] = "未能启动：" + err.Error()
			}
		}
		return msg
	}
	msg := map[string]any{"view": view, "theme": c.Theme, "lang": c.Lang, "console": u.consoleState(c), "roster": u.rosterView()}
	if focusServer != "" {
		msg["focusServer"] = focusServer
	}
	return msg
}

const (
	// maxHiddenPanes: keep at most the 2 most recently hidden background server WebViews per window.
	maxHiddenPanes = 2
	// hiddenPaneTTL: destroy any hidden background server WebView after 5 minutes out of sight.
	hiddenPaneTTL = 5 * time.Minute
)

// markHiddenLocked records address as hidden now in m (u.mu held).
func (u *ui) markHiddenLocked(m *mainWin, address string) {
	if address == "" || m.panes[address] == nil {
		return
	}
	if m.hiddenAt == nil {
		m.hiddenAt = map[string]time.Time{}
	}
	m.hiddenAt[address] = time.Now()
}

// cleanPaneURL strips app-injected look query params while keeping the server's path and hash.
func cleanPaneURL(raw, fallback string) string {
	if raw == "" || originOf(raw) != originOf(fallback) {
		return fallback
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fallback
	}
	q := parsed.Query()
	q.Del("theme")
	q.Del("fun")
	q.Del("lang")
	q.Del("sw")
	parsed.RawQuery = q.Encode()
	return parsed.String()
}

// evictHiddenPanes enforces the background server WebView LRU cap (maxHiddenPanes) and TTL
// (hiddenPaneTTL) for m, scheduling a single on-demand timer for the next earliest expiry.
func (u *ui) evictHiddenPanes(m *mainWin) {
	type victim struct {
		addr string
		p    *pane
	}
	type hiddenEntry struct {
		addr string
		at   time.Time
	}

	now := time.Now()
	var victims []victim

	u.mu.Lock()
	if m.closed {
		if m.evictTimer != nil {
			m.evictTimer.Stop()
			m.evictTimer = nil
		}
		u.mu.Unlock()
		return
	}
	for addr := range m.hiddenAt {
		if addr == m.shown || addr == m.incoming || m.panes[addr] == nil {
			delete(m.hiddenAt, addr)
		}
	}
	var hidden []hiddenEntry
	for addr := range m.panes {
		if addr == m.shown || addr == m.incoming {
			continue
		}
		at, ok := m.hiddenAt[addr]
		if !ok {
			if m.hiddenAt == nil {
				m.hiddenAt = map[string]time.Time{}
			}
			at = now
			m.hiddenAt[addr] = at
		}
		hidden = append(hidden, hiddenEntry{addr: addr, at: at})
	}
	slices.SortFunc(hidden, func(a, b hiddenEntry) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		return cmp.Compare(a.addr, b.addr)
	})
	var kept []hiddenEntry
	for i, h := range hidden {
		expired := now.Sub(h.at) >= hiddenPaneTTL
		overCap := len(hidden)-i > maxHiddenPanes
		if expired || overCap {
			if p := m.panes[h.addr]; p != nil {
				victims = append(victims, victim{addr: h.addr, p: p})
				delete(m.panes, h.addr)
			}
			delete(m.hiddenAt, h.addr)
		} else {
			kept = append(kept, h)
		}
	}
	if m.evictTimer != nil {
		m.evictTimer.Stop()
		m.evictTimer = nil
	}
	if len(kept) > 0 {
		wait := max(hiddenPaneTTL-now.Sub(kept[0].at), time.Millisecond)
		m.evictTimer = time.AfterFunc(wait, func() { u.evictHiddenPanes(m) })
	}
	u.mu.Unlock()

	for _, v := range victims {
		if wv := v.p.view.Load(); wv != nil {
			if pg := wv.Page(); pg != nil {
				cur := cleanPaneURL(pg.URL(), v.addr+"/")
				u.mu.Lock()
				if m.panes[v.addr] == nil {
					if m.lastURL == nil {
						m.lastURL = map[string]string{}
					}
					m.lastURL[v.addr] = cur
				}
				u.mu.Unlock()
			}
		}
		u.dropPane(v.p)
	}
}

// homePage is the app's own page in the window used last; nil: no window.
func (u *ui) homePage() *mygo.Page {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.main == nil || u.main.home == nil || u.main.home.view.Load() == nil {
		return nil
	}
	return u.main.home.page()
}

// homePages are the app's own pages, one in each window.
func (u *ui) homePages() []*mygo.Page {
	u.mu.Lock()
	defer u.mu.Unlock()
	var ps []*mygo.Page
	for _, m := range u.mains {
		if m.home != nil && m.home.view.Load() != nil {
			ps = append(ps, m.home.page())
		}
	}
	return ps
}

// newPane makes p an Iridium's page in w, at link.
func (u *ui) newPane(p *pane, w *mygo.Window, address, link string) error {
	localCookie(address, appLog()) // this computer's: its window the host's (localcookie.go)
	c, _ := loadConfig()
	u.mu.Lock()
	u.nwin++
	name := fmt.Sprintf("w%d", u.nwin)
	u.mu.Unlock()
	p.loading.Store(true)
	v, err := w.NewWebView(mygo.WebViewOptions{
		URL: themed(link),
		// The theme's paper till the page paints: WebView2's own white flashed as a page was
		// shown at night (otae-c, 2026-12-07).
		BackgroundColor: paperOf(c),
		// Trusted: this pane's Iridium, no other (Wails took any origin's message and looked).
		Page: pageOptions(originOf(address), css(pageCSS)+pageJS+railKeys(c), c.Zoom),
	})
	if err != nil {
		return err
	}
	p.name, p.win = name, w
	p.view.Store(v)
	u.guard(v.Page(), originOf(address))
	u.named(v.Page(), name)
	// A page that says nothing of being drawn (an Iridium of before): uncovered a while after its
	// document is ready. None at all after loadPatience: the cover offers 重试 (Neon-ir #629).
	u.bePatient(p)
	u.mu.Lock()
	if u.shows == nil {
		u.shows = map[string]string{}
	}
	u.shows[name] = address
	u.panes = append(u.panes, p)
	u.mu.Unlock()
	pg := v.Page()
	pg.OnDidFailLoad(func(*mygo.LoadError) { u.paneFailed(p, address, false) })
	pg.OnDidNavigate(func(raw string) {
		if originOf(raw) != originOf(address) {
			return
		}
		u.mu.Lock()
		p.stopRecovery()
		p.failed.Store(false)
		p.empty.Store(false)
		if p.loading.Load() {
			u.bePatient(p)
		} else if !signInPage(raw) {
			u.coverAgain(p)
		}
		u.mu.Unlock()
	})
	pg.OnDOMReady(func() {
		n := p.loads.Load()
		time.AfterFunc(1200*time.Millisecond, func() {
			if p.loads.Load() == n && originOf(pg.URL()) == originOf(address) {
				u.paintLoad(p, n, false)
			}
		})
	})
	return nil
}

// dropPane forgets p and closes its page (its window stays).
func (u *ui) dropPane(p *pane) {
	v := p.view.Load()
	u.mu.Lock()
	p.stopRecovery()
	u.panes = slices.DeleteFunc(u.panes, func(x *pane) bool { return x == p })
	delete(u.shows, p.name)
	if v != nil {
		delete(u.names, v.Page())
	}
	u.mu.Unlock()
	if v != nil {
		v.Destroy()
	}
}

// pagesIn are the pages in w: its home's and every pane's.
func (u *ui) pagesIn(w *mygo.Window) []*mygo.Page {
	u.mu.Lock()
	defer u.mu.Unlock()
	var ps []*mygo.Page
	for _, m := range u.mains {
		if m.win == w {
			ps = append(ps, m.home.page())
		}
	}
	for _, p := range u.panes {
		if p.win == w {
			ps = append(ps, p.page())
		}
	}
	return ps
}

// leave takes address out of every window (logged out there, removed, hidden): its pages closed;
// where it is shown, the next in the rail is shown instead, else the home.
func (u *ui) leave(address string) {
	u.mu.Lock()
	ms := slices.Clone(u.mains)
	u.mu.Unlock()
	for _, m := range ms {
		u.mu.Lock()
		p := m.panes[address]
		delete(m.panes, address)
		delete(m.hiddenAt, address)
		delete(m.lastURL, address)
		if m.lastShown == address {
			m.lastShown = ""
		}
		shown := m.shown == address
		u.mu.Unlock()
		if shown {
			if next := u.nextShown(address); next != "" {
				u.showServerIn(m, next, "", nil)
			} else {
				u.showHomeIn(m, "add")
			}
		} else {
			u.evictHiddenPanes(m)
		}
		if p != nil {
			u.dropPane(p)
		}
	}
	u.railRefresh()
}

// nextShown is the Iridium shown after address leaves a window: the one after it in the rail,
// else the one before, logged in to; "": none.
func (u *ui) nextShown(address string) string {
	c, _ := loadConfig()
	list := u.railOrder(c)
	at := slices.Index(list, address)
	ok := func(a string) bool {
		s := c.server(a)
		return a != address && s != nil && (s.LoggedIn || s.Local && loopback(s.URL))
	}
	for i := at + 1; i < len(list); i++ {
		if ok(list[i]) {
			return list[i]
		}
	}
	for i := at - 1; i >= 0; i-- {
		if ok(list[i]) {
			return list[i]
		}
	}
	return ""
}

// railOrder is the Iridiums in the rail's order: the list's, this computer's among the others
// where it was added or dragged to (kumo, 2026-12-15), left out while its server is off.
func (u *ui) railOrder(c Config) []string {
	var list []string
	for _, s := range c.Servers {
		if !s.Local || c.serverOn() {
			list = append(list, s.URL)
		}
	}
	return list
}

// railPick is the rail's n-th Iridium (from 0) pressed: ⌘1–9.
func (u *ui) railPick(n int) {
	c, _ := loadConfig()
	if list := u.railOrder(c); n >= 0 && n < len(list) {
		u.switchTo(list[n])
	}
}

// railStep shows the Iridium after the one shown (back: before), round: Ctrl+Tab, Ctrl+Shift+Tab.
func (u *ui) railStep(back bool) {
	c, _ := loadConfig()
	list := u.railOrder(c)
	if len(list) == 0 {
		return
	}
	u.mu.Lock()
	at := ""
	if u.main != nil {
		at = u.main.shown
	}
	u.mu.Unlock()
	i := slices.Index(list, at)
	d := 1
	if back {
		d = len(list) - 1
	}
	if i < 0 {
		i = 0
		if back {
			i = len(list) - 1
		}
	} else {
		i = (i + d) % len(list)
	}
	u.switchTo(list[i])
}

// reorder puts address where onto is in the list (the rail dragged: one dropped on another takes
// its place, the others moving up or down one), kept in app.json. This computer's moves as any.
func (u *ui) reorder(address, onto string) {
	_, _ = updateConfig(func(c *Config) { c.reorder(address, onto) })
	u.redraw()
}

func (c *Config) reorder(address, onto string) {
	at := func(a string) int { return slices.IndexFunc(c.Servers, func(s Server) bool { return s.URL == a }) }
	i, j := at(address), at(onto)
	if i < 0 || j < 0 || i == j {
		return
	}
	s := c.Servers[i]
	c.Servers = slices.Insert(slices.Delete(c.Servers, i, i+1), j, s)
}

// loadPatience: how long a page loads before its cover offers to load it again.
const loadPatience = 6 * time.Second

// bePatient: p's page, loading, is stuck if it still is after loadPatience.
func (u *ui) bePatient(p *pane) {
	n := p.loads.Add(1)
	time.AfterFunc(loadPatience, func() {
		if p.loads.Load() == n && p.loading.Load() && !p.stuck.Swap(true) {
			u.railRefresh()
		}
	})
}

// coverAgain covers p, drawn before, whose page has begun anew by itself or by ⌘R, unless it draws
// within coverDelay: an updated Iridium's page is blank till its new files are here. u.mu held.
func (u *ui) coverAgain(p *pane) {
	u.bePatient(p)
	n := p.loads.Load()
	time.AfterFunc(coverDelay, func() {
		u.mu.Lock()
		blank := p.loads.Load() == n && p.drawn != n
		if blank {
			p.loading.Store(true)
			p.stuck.Store(false)
		}
		u.mu.Unlock()
		if blank {
			u.railRefresh()
		}
	})
}

// signInPage: is raw a sign-in page (/_ir/...), which goes over to the next by itself (gate.js)?
func signInPage(raw string) bool { return strings.HasPrefix(pathOf(raw), "/_ir/") }

// retryLoad loads p's page again, from its cover's 重试.
func (u *ui) retryLoad(p *pane) {
	if p.view.Load() == nil {
		return
	}
	u.mu.Lock()
	address := u.shows[p.name]
	n := p.loads.Load()
	u.mu.Unlock()
	if address != "" && p.dead(address, p.page().URL()) {
		go u.recoverPane(p, address, n, p.page().LoadURL)
		return
	}
	p.loading.Store(true)
	p.stuck.Store(false)
	u.bePatient(p)
	p.page().Reload()
	u.railRefresh()
}

// painted: p's page has drawn (it said so, ir:painted, or its time is up): the cover over it fades.
func (u *ui) painted(p *pane) { u.paintLoad(p, p.loads.Load(), true) }

// Only the matching DOM-ready fallback may stand in for the page's own signal.
func (u *ui) paintLoad(p *pane, n int64, confirmed bool) {
	u.mu.Lock()
	if p.loads.Load() != n || !confirmed && (p.failed.Load() || p.empty.Load()) {
		u.mu.Unlock()
		return
	}
	p.stopRecovery()
	p.recoverFails = 0
	p.failed.Store(false)
	p.empty.Store(false)
	p.stuck.Store(false)
	p.drawn = n
	changed := p.loading.Swap(false)
	u.mu.Unlock()
	if changed {
		u.railRefresh()
	}
}

// paneOf is the pane whose page pg is; nil: none (the app's own page).
func (u *ui) paneOf(pg *mygo.Page) *pane {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, p := range u.panes {
		if p.view.Load() != nil && p.page() == pg {
			return p
		}
	}
	return nil
}

// paperOf is the pages' paper (web/src/styles.css --paper) in the theme c has.
func paperOf(c Config) string {
	if railDark(c) {
		return "#121212"
	}
	return "#fdfdfd"
}

// paintPaper puts every page's ground in the theme's paper (a theme chosen).
func (u *ui) paintPaper() {
	c, _ := loadConfig()
	u.mu.Lock()
	var vs []*mygo.WebView
	if u.main != nil {
		if v := u.main.home.view.Load(); v != nil {
			vs = append(vs, v)
		}
		if isPhone {
			phonePaper(u.main.win, c)
		}
	}
	if u.hub != nil {
		if v := u.hub.view.Load(); v != nil {
			vs = append(vs, v)
		}
	}
	for _, p := range u.panes {
		if v := p.view.Load(); v != nil {
			vs = append(vs, v)
		}
	}
	u.mu.Unlock()
	for _, v := range vs {
		_ = v.SetBackgroundColor(paperOf(c))
	}
}
