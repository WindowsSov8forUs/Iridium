package desktop

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/macapp"
	"github.com/kumoSleeping/iridium/internal/phone"
	"github.com/kumoSleeping/iridium/internal/procmon"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/update"
	"github.com/kumoSleeping/iridium/internal/macright"
	"github.com/kumoSleeping/iridium/internal/version"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

//go:embed assets
var assets embed.FS

// ui is the windowed app: one window on the Iridium shown, a tray icon with the joins' states and
// the app's own controls.
type ui struct {
	win   *mygo.Window
	tray  *mygo.Tray
	joins *Joins
	icon  []byte // the windows' own (Linux, Windows; a Mac's is its bundle's)

	here        localState // this computer's own Iridium (local.go)
	cookieWatch sync.Once  // the window's cookie looked at again while the app runs (recookie)

	upd         *selfUpdate                 // the app's own update (selfupdate.go)
	notices     noticeBoard                 // the system's notifications (notices.go)
	side        sideState                   // cross-server inbox/favorites state (side.go)
	todo        trayTodoState               // tray todo badge count and icon state (traytodo.go)
	pageCookies func(address string) string // nil: defaultPageCookies (mygo.Cookies.List)

	mu        sync.Mutex
	waiting   *mainWin              // show this computer's Iridium here once it runs, if still open
	main      *mainWin              // the window with a rail used last (mainwin.go); nil: none open
	mains     []*mainWin            // every window with a rail
	hub       *pane                 // standalone mixed Inbox & Favorites window (hub.go); nil: closed
	wins      []*mygo.Window        // the windows (with a rail, the hub's), the one in front (win) among them
	panes     []*pane               // the Iridiums' pages in them (pane.go)
	shows     map[string]string     // each pane's (by name) Iridium, as its page says
	names     map[*mygo.Page]string // each page's name (picker, ask, w1…): mygo's have none
	lamps     map[string]railLamps  // what each Iridium's page last said for the rail (rail.go)
	nameNote  map[string]string     // why this computer's name was last not taken at an Iridium (its 名字 row)
	crowned   map[string]bool       // the Iridiums whose page has the servers over its list (phone.go)
	toldMarks map[string]railLamps  // what the pages were last told of each (tellMarks)
	toldTodo  int                   // and of all together
	nwin      int
	toldReady bool // the Iridiums' pages told an update is ready (updateChanged)
	quitting  bool // the app quits: its windows of their own are opened again at the next start
	// starting: startWindows at work. One more meanwhile (the Dock's icon pressed, the app opened
	// again, as it starts) opens none: each saw no window yet and opened every kept one, all
	// kept twice for the next start.
	starting bool
	facesAt  time.Time // when the faces were fetched last (syncFacesSoon)

	hubMu       sync.Mutex
	hubDue      bool
	settingsMu  sync.Mutex
	settingsDue map[string]settingsIntent
	console     consoleMem
	proc        *procmon.Registry
	procStop    context.CancelFunc
}

type settingsIntent struct {
	tab    string
	server string
	at     time.Time
}

func gui(o Options) int {
	logf := appLog()
	if runtime.GOOS != "darwin" {
		loginEnv(logf) // before GTK, which takes variables of its own (GTK_IM_MODULE) as it starts
	}
	// The app's own pages: web/src/appwin, built into assets/ui (npm run build:app).
	page, _ := fs.Sub(assets, "assets/ui")
	icon, _ := assets.ReadFile("assets/icon.png")
	if runtime.GOOS == "darwin" {
		// On a Mac icon's grid, room around the square (sign/icons.go): the Dock's is this one.
		icon = macapp.Icon
	}
	u := &ui{icon: icon}
	u.initProcmon()
	beta := func() bool {
		c, err := loadConfig()
		return err == nil && c.betaOn()
	}
	u.upd = newSelfUpdate(update.Options{Beta: beta, Schema: store.Schema()}, version.Tagged(), u.updateChanged, u.restartApp, logf)
	u.joins = &Joins{Logf: logf, View: true, Record: &Record{Kind: "window"}}
	u.joins.Record.save(nil)
	// What the runtime is asked for more of this computer comes here to be answered (askfile.go).
	go answerAsks(context.Background(), func(ctx context.Context, server, by string, items []executor.Item) []bool {
		if len(items) == 1 && items[0].Kind == "text" {
			return []bool{u.ask(ctx, server, items[0].Value)}
		}
		return u.askEach(ctx, server, by, items)
	})
	go u.follow()
	go smallFaces()
	// The name keys the single-instance lock, as Wails's UniqueID did.
	mygo.App.SetName("Iridium")
	mygo.App.SetVersion(version.Short(version.Version))
	mygo.App.SetLanguages("en", "zh-Hans", "zh-Hant")
	mygo.SetFrontend(&frontendFS{FS: page})
	// What a page sends (window._wails.invoke, kept by the preload: bridge.go) comes as one bound
	// method; mygo answers only the app's own pages and each window's own Iridium (TrustedOrigins).
	mygo.BindAs("IRApp", &bridge{u: u, logf: logf})
	// A second start (the app opened again) shows this one's window.
	if !mygo.App.RequestSingleInstanceLock() {
		return 0
	}
	if runtime.GOOS == "darwin" {
		// Beside the window, which opened only once the shell was done: seconds, with nvm and conda in
		// its files (StarFreedomX, 2026-12-24).
		envReading.Store(true)
		envRead.Go(func() {
			defer envReading.Store(false)
			loginEnv(logf)
		})
	}
	mygo.App.OnNotificationClick(func(id string) { go u.noticePressed(id, "") })
	mygo.App.OnSecondInstance(func([]string, string) {
		go func() {
			u.show()
			if u.upd != nil {
				u.upd.check(false)
			}
		}()
	})
	// The last window closed: the app stays, in the tray (a listener keeps it from quitting).
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		u.mu.Lock()
		u.quitting = true
		u.mu.Unlock()
	})
	mygo.App.OnQuitCanceled(func() {
		u.mu.Lock()
		u.quitting = false
		u.mu.Unlock()
	})
	// MyGo does not remove tray icons itself on quit. Without NIM_DELETE the shell keeps a
	// ghost icon until the pointer passes over it, so repeated launches fill the tray.
	// Close and Relaunch both pass through OnWillQuit, before the event loop stops.
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		u.mu.Lock()
		t := u.tray
		u.tray = nil
		u.mu.Unlock()
		if t != nil {
			t.Destroy()
		}
		trayFly.Lock()
		trayFly.win = nil
		trayFly.Unlock()
	})
	offNetwork := mygo.Network.OnChanged(func(status mygo.NetworkStatus) {
		if status.Online {
			go u.wakePanes("")
		}
	})
	mygo.App.OnQuit(func() {
		offNetwork()
		u.mu.Lock()
		u.quitting = true
		u.mu.Unlock()
		done := make(chan struct{})
		go func() {
			defer close(done)
			if u.procStop != nil {
				u.procStop()
			}
			u.joins.Stop()
			u.sideSync()
			u.notices.quit()
		}()
		select {
		case <-done:
		case <-time.After(1500 * time.Millisecond):
			logf("quit: cleanup timed out after 1.5s")
		}
	}) // the window's record; the runtime runs on

	// Link needs the local server even on upgrades from remote-only or stopped
	// configurations, unless the user explicitly chose off or link-only mode in #console / ir server.
	c, err := loadConfig()
	wantLocal := !o.NoServer && c.ServerMode != "off" && c.ServerMode != "link"
	if o.NoServer {
		c, err = setServer(false)
	} else if wantLocal && (runtime.GOOS != "darwin" || c.local() == nil) {
		c, err = setServer(true)
	}
	if err != nil {
		logf("local startup: %v", err)
		c, _ = loadConfig()
	}
	takeLang(c.Lang)
	// The menu bar, with the zoom keys (⌘= or ⌘+ larger, ⌘- smaller, ⌘0 as it was; Ctrl on
	// Windows and Linux), kept for the next start (kumo, 2026-11-20). A Mac's is the app's (kumo,
	// 2026-11-22): ⌘, the control page, ⌘W closes the window (the app stays in the menu bar), ⌘Q
	// quits, ⌘H hides, ⌘M minimises, ⌃⌘F full screen; Edit's for ⌘C ⌘V ⌘A ⌘Z in the pages, which a
	// Mac's web view gets only through it. On Windows and Linux the menu is a window's, kept out of
	// sight (WindowOptions.AutoHideMenuBar): only its keys are wanted there.
	mygo.App.SetMenu(u.menuBar())
	// The Dock's icon pressed with no window shown: the window again.
	mygo.App.OnActivate(func(visible bool) {
		if !visible {
			go u.show()
		}
	})
	mygo.App.WhenReady(func() {
		quietInput()
		dropToPage()
		if cfg, _ := loadConfig(); cfg.Shortcuts.Global != "" {
			if err := mygo.GlobalShortcut.Register(cfg.Shortcuts.Global, func() { go u.show() }); err != nil {
				logf("global shortcut: %v", err)
			}
		}
		go u.startWindows()
		go u.startNotices()
		// A screen taken away: the windows on it come back to the main one.
		mygo.Screen.OnDisplaysChanged(func() { go u.keepOnScreen() })
		u.syncTray(c)
		u.drawMenu(c)
		// 登录时打开 is gone (kumo, 2026-11-23: what runs at login is the runtime, a service of its
		// own): a login item left from before is taken away, once, there being no switch for it.
		go dropLoginItem()
	})
	if updated, uerr := updateConfig(func(cfg *Config) { enableLoggedInStandby(cfg) }); uerr == nil {
		c = updated
	}
	u.joins.Sync(c)
	go u.codeWanted()
	if err == nil && (c.serverOn() || (wantLocal && runtime.GOOS == "darwin")) {
		addr := ""
		if l := c.local(); l != nil {
			addr = l.URL
		}
		go u.startLocal(addr, logf)
	}
	go u.syncRuntime(logf)
	u.followAsks()
	go u.upd.run()
	go u.probe()
	go u.syncFaces()
	// Faces changed there (a server's avatar set anew) had in a while, not at the next start.
	go func() {
		for range time.Tick(10 * time.Minute) {
			u.syncFaces()
		}
	}()
	go u.sideSync()
	defer u.watchRights()()
	if c, err := loadConfig(); err == nil {
		mygo.Theme.SetSource(themeSource(c.Theme))
	}
	if err := mygo.App.Run(); err != nil {
		logf("%v", err)
		return 1
	}
	return 0
}

// themeSource is the look the app's windows and every page in them have from its first paint
// (WebView2's and WebKit's prefers-color-scheme): the theme chosen (Config.Theme), none chosen
// the system's. ?theme= (themed) reaches only the loads the app makes: a page loaded again by
// itself (a reload, an update, a login's way back) drew the system's light on Windows, the dark
// chosen coming only later (Daiyousei, 2026-12-18).
func themeSource(theme string) mygo.ThemeSource {
	switch theme {
	case "dark":
		return mygo.ThemeDark
	case "light":
		return mygo.ThemeLight
	}
	return mygo.ThemeSystem
}

// themed is address with the theme chosen on an Iridium's page (Config.Theme) for its first
// paint (theme.js ?theme=, which keeps it there too); none chosen: auto, the system's.
func themed(address string) string {
	c, _ := loadConfig()
	if c.Theme != "dark" && c.Theme != "light" {
		// None chosen yet: the system's, here and on every Iridium's page (kumo, 2026-11-22: a
		// page's own old choice on this computer gives way, so nothing flashes).
		c.Theme = "auto"
	}
	base, frag, _ := strings.Cut(address, "#")
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	out := base + sep + "theme=" + c.Theme + "&fun=" + map[bool]string{true: "1", false: "0"}[c.Fun]
	if c.Lang == "zh" || c.Lang == "en" {
		out += "&lang=" + c.Lang
	}
	if c.SidebarW > 0 {
		out += "&sw=" + strconv.Itoa(c.SidebarW)
	}
	if frag != "" {
		out += "#" + frag
	}
	return out
}

// lookOf is the app's look as a page takes it (web/src/irapp.ts Look).
func lookOf(c Config) map[string]any {
	theme := c.Theme
	if theme != "dark" && theme != "light" {
		theme = "auto"
	}
	l := map[string]any{"theme": theme, "fun": c.Fun, "lang": c.Lang}
	if c.Tint != "" {
		l["tint"] = c.Tint
	}
	l["frame"] = c.FaceRim // "" too: the theme's, every page the same
	l["railTint"] = c.railTint()
	if c.SidebarW > 0 {
		l["sidebarW"] = c.SidebarW
	}
	return l
}

// loopback: is address on this computer's loopback (no public address: no login)?
func loopback(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// recookie sets this computer's window's cookies for address if they are not set so yet, its pages
// loaded again with them, and its stream of sides started again (it read as no one).
func (u *ui) recookie(address string, logf func(string, ...any)) {
	if !localCookie(address, logf) {
		return
	}
	logf("local window: its cookie set again: %s's pages loaded again", address)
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
	u.sideRestart(address)
}

// startLocal has this computer's Iridium running (localState.ensure) and, the window waiting for
// it, shows it.
func (u *ui) startLocal(address string, logf func(string, ...any)) {
	u.redraw()
	envRead.Wait()
	c0, err := setServer(true)
	if err == nil {
		if l := c0.local(); l != nil {
			address = l.URL
		}
		err = u.here.ensure(context.Background(), address, logf)
	} else {
		u.here.set("未运行", err)
	}
	if errors.Is(err, errBusy) {
		// Already being started (the app's own start): that one, as it ends, shows it if waited
		// for. Taken as a failure, the window picked never came (2026-11-22).
		return
	}
	if err != nil {
		logf("local: %v", err)
	}
	// Its window's cookie, now that it answers: its pages made before load again with it. Looked
	// at again as long as the app runs: not had at its start (its socket not answering then: a
	// server of before held the address), the window was no one there, its 设置 empty and its
	// 收藏 out of every other page, till the app started again (otae-c #541).
	if err == nil {
		u.recookie(address, logf)
	}
	u.cookieWatch.Do(func() {
		u.here.mu.Lock()
		u.here.started = func(a string) { u.recookie(a, logf) }
		u.here.mu.Unlock()
	})
	u.redraw()
	u.mu.Lock()
	waiting := u.waiting
	if err == nil {
		u.waiting = nil
	}
	u.mu.Unlock()
	c, _ := loadConfig()
	if err == nil && waiting != nil && c.current() == address && c.serverOn() {
		u.switchToIn(waiting, address, "")
		return
	}
	if err != nil && waiting != nil && c.current() == address {
		u.showHomeIn(waiting, "who")
	}
	// The app's own page says how it went.
	st := u.pageState(c)
	if err != nil && !errors.Is(err, ErrDatabaseNewer) {
		st["error"] = "未能启动：" + err.Error()
	}
	reply(u.homePage(), st)
}

// useLocal puts this computer's Iridium in the list (asked from a page: kumo, 2026-11-22, the
// top right adds and switches) and shows it once it runs.
func (u *ui) useLocal(logf func(string, ...any)) error {
	addr, err := localAddress()
	if err != nil {
		return err
	}
	if _, err := updateConfig(func(c *Config) { c.setLocal(addr, true); c.NoServer = false }); err != nil {
		return err
	}
	u.switchTo(addr)
	return nil
}

// localStatus is this computer's Iridium's state, short.
func (u *ui) localStatus() string {
	st, _ := u.here.get()
	if st == "" {
		st = localStarting
	}
	return st
}

// show brings the app forward: the window in front; with none, the main window again, on the
// Iridium used last.
func (u *ui) show() {
	u.mu.Lock()
	w := u.win
	u.mu.Unlock()
	if w == nil {
		u.startWindows()
		return
	}
	w.Restore()
	w.Show()
	w.Focus()
}

// showFromMenuBar keeps an open Hub on its current tab and filter.
func (u *ui) showFromMenuBar() {
	u.mu.Lock()
	var w *mygo.Window
	if u.hub != nil {
		w = u.hub.win
	} else if u.main != nil {
		w = u.main.win
	}
	u.mu.Unlock()
	if w == nil {
		u.openMainWindow()
		return
	}
	w.Restore()
	w.Show()
	w.Focus()
}

// openMainWindow opens a window on the last-used server, else the first in the rail, else the
// app's home page.
func (u *ui) openMainWindow() { u.openMainIn(nil) }

// openMainIn is openMainWindow in m (nil: the window used last, made if none).
func (u *ui) openMainIn(m *mainWin) {
	c, _ := loadConfig()
	if len(c.Servers) == 0 {
		if m != nil {
			u.showHomeIn(m, firstView)
		} else {
			u.showHome(firstView)
		}
		return
	}
	// Restoring a window is not a request to undo an explicit server stop.
	at := c.current()
	if s := c.server(at); s == nil || s.Local && !c.serverOn() {
		at = ""
		if list := u.railOrder(c); len(list) > 0 {
			at = list[0]
		}
	}
	switch {
	case at == "" && m != nil:
		u.showHomeIn(m, "add")
	case at == "":
		u.showHome("add")
	default:
		u.switchToIn(m, at, "")
	}
}

// startWindows opens the windows as the app starts (or comes back with none open): those left
// open last time (Config.Windows), in their order, each where it was and on the Iridium it
// showed, the one used last (Config.FrontWindow) in front; none kept, one on the Iridium used
// last, else the first in the rail; with none in the list, the app's first page (who one is).
func (u *ui) startWindows() {
	u.mu.Lock()
	if u.starting {
		u.mu.Unlock()
		return
	}
	u.starting = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.starting = false
		u.mu.Unlock()
	}()
	c, _ := loadConfig()
	if len(c.Servers) == 0 {
		u.showHome(firstView)
		return
	}
	u.mu.Lock()
	none := len(u.mains) == 0
	u.mu.Unlock()
	if none && len(c.Windows) > 0 {
		u.restoreWindows(c, u.newMain, u.showKept)
		return
	}
	u.openMainWindow()
}

// restoreWindows opens c.Windows in their order (open: a window at a frame), each showing its own
// Iridium (show), and brings the one used last to the front.
func (u *ui) restoreWindows(c Config, open func(Frame) *mainWin, show func(*mainWin, string)) {
	var ms []*mainWin
	for _, wp := range c.Windows {
		if m := open(wp.Frame.or(defaultFrame)); m != nil {
			show(m, wp.Server)
			ms = append(ms, m)
		}
	}
	if len(ms) == 0 {
		return
	}
	front := ms[min(max(c.FrontWindow, 0), len(ms)-1)]
	u.setFront(front)
	if front.win != nil {
		front.win.Focus()
	}
}

// showKept shows address in m as it was kept (Config.Windows): itself, if it is still one to show;
// else as a window opened anew (openMainIn).
func (u *ui) showKept(m *mainWin, address string) {
	c, _ := loadConfig()
	if s := c.server(address); s != nil && !(s.Local && !c.serverOn()) {
		u.switchToIn(m, address, "")
		return
	}
	u.openMainIn(m)
}

// message is what a page sends (window._wails.invoke). The address page (the app's own) adds an
// Iridium; an Iridium's own page (its origin one in the list) may ask what the app is, switch to
// another in the list, add one (with a dialog of this computer's: joining is this computer's
// to allow), and log in from the browser. Anything else, from any other origin, is dropped: a
// page is never trusted for what only a person here allows.
func (u *ui) message(p *mygo.Page, msg, origin string, logf func(string, ...any)) {
	c, _ := loadConfig()
	server := serverOf(c, origin)
	verb, arg, _ := strings.Cut(strings.TrimPrefix(msg, "ir:"), ":")
	if !strings.HasPrefix(msg, "ir:") {
		return
	}
	if verb == "jserror" {
		// Only the empty-root signal from this server starts a recovery.
		if server != "" && strings.HasPrefix(arg, "empty page: ") {
			// A queued report may belong to the document before a login redirect.
			current := p.URL()
			if pn := u.paneOf(p); pn != nil && originOf(current) == originOf(server) && pathOf(current) == pathOf(strings.TrimPrefix(arg, "empty page: ")) {
				u.paneFailed(pn, server, true)
			}
			return
		}
		if len(arg) > 2000 {
			arg = arg[:2000]
		}
		logf("page %q: %s", origin, arg)
		return
	}
	logf("message %s from %q", verb, origin)
	if name := u.nameOf(p); server != "" && name != "control" && name != "ask" && name != homeName {
		u.mu.Lock()
		{
			if u.shows == nil {
				u.shows = map[string]string{}
			}
			u.shows[name] = server
		}
		u.mu.Unlock()
	}
	if verb == "rail" {
		// Ctrl+Tab, Ctrl+Shift+Tab in a page of a window with a rail (railKeysJS): its rail's.
		m := u.mainOf(p.Window())
		if m != nil && (ownPage(origin) || server != "") {
			u.setFront(m)
			go u.railStep(arg == "prev")
		}
		return
	}
	if server == "" {
		// Not an Iridium's page: the app's own login page (assets), or nothing.
		if ownPage(origin) {
			u.local(p, verb, arg)
		}
		return
	}
	switch verb {
	case "confirm-link":
		go confirmDesktopLink(c, server, arg, u.cookies)
	case "join-server":
		// Re-enable 0-privilege keepalive standby for this server from Settings › Account direct-connect.
		target := server
		if target == "" {
			target = arg
		}
		if target != "" {
			if c2, err := updateConfig(func(c *Config) {
				if s := c.server(target); s != nil && !s.Local {
					s.Standby = true
					s.StandbyOff = false
					s.Asked = time.Now().UnixMilli()
				}
			}); err == nil {
				u.joins.Sync(c2)
				u.tellAppState(c2)
			}
			go u.codeWanted()
		}
	case "right":
		if arg == "" || slices.Contains(macright.Keys, macright.Key(arg)) {
			u.giveRight(macright.Key(arg))
		}
	case "cancel-download":
		// Stop an active download started from this page (bridge.go cancelDownload).
		cancelDownload(p, arg)
	case "win":
		u.winKey(p, arg)
	case "title":
		// The name an Iridium goes by here, the app's alone (kumo, 2026-11-22): JSON {url,title}
		// from App Settings or plain string for this server's own top bar.
		if strings.HasPrefix(arg, "{") {
			var t struct{ URL, Title string }
			if json.Unmarshal([]byte(arg), &t) == nil && t.URL != "" {
				u.retitle(t.URL, t.Title)
			}
		} else {
			u.retitle(server, arg)
		}
		c, _ := loadConfig()
		u.tellAppState(c)
	case "status":
		// What the rail shows of it (web/src/railstatus.ts): running, asks, unread.
		// Approvals are handled natively via background side.Requests (side.go -> sideAlerts).
		var l railLamps
		if json.Unmarshal([]byte(arg), &l) == nil {
			u.mu.Lock()
			if u.lamps == nil {
				u.lamps = map[string]railLamps{}
			}
			changed := u.lamps[server] != l
			u.lamps[server] = l
			u.mu.Unlock()
			if changed {
				u.railRefresh()
			}
		}
	case "bind-browser":
		// Server page requests opening a one-time passkey enrollment link in the system browser.
		go func() {
			if originOf(arg) == "" {
				reply(p, map[string]bool{"bindOpen": false})
				return
			}
			if err := mygo.Shell.OpenExternal(arg); err != nil {
				appLog()("bind-browser: %v", err)
				reply(p, map[string]bool{"bindOpen": false})
			}
		}()
	case "bound":
		// Passkey bound via system browser: nothing extra required in client config.
	case "open":
		// Server page requests opening an external HTTPS URL (e.g. Cloudflare login link) in the system browser.
		if strings.HasPrefix(arg, "https://") || strings.HasPrefix(arg, "http://") {
			go func() { _ = mygo.Shell.OpenExternal(arg) }()
		}
	case "theme":
		// The day or night chosen on an Iridium's page (auto: the system's), the app's own pages
		// and every Iridium's after it the same (kumo, 2026-11-22).
		if arg == "dark" || arg == "light" || arg == "auto" {
			if _, err := updateConfig(func(c *Config) { c.Theme = arg }); err != nil {
				logf("theme %s: %v", arg, err)
			}
			mygo.Theme.SetSource(themeSource(arg))
			u.railRefresh()
			go u.tellTheme(p, arg)
			go u.paintPaper()
		}
	case "sidebarw":
		// The sidebar dragged wider or narrower on a page: the app's, every page after it.
		if n, err := strconv.Atoi(arg); err == nil && n >= 120 && n <= 2000 {
			_, _ = updateConfig(func(c *Config) { c.SidebarW = n })
			ps := u.everyPage(p)
			go func() {
				for _, q := range ps {
					reply(q, map[string]any{"sidebarW": n})
				}
			}()
		}
	case "settled":
		// A page coming in has drawn what it is to show (bringIn).
		u.settledIn(p)
	case "painted":
		// The page has drawn (web/src/irapp.ts painted): the cover over it fades.
		if pn := u.paneOf(p); pn != nil {
			u.painted(pn)
		}
	case "preview":
		// A colour turned to on a page's wheel (web/src/irapp.ts previewLook): on the rail at once.
		u.previewLook(arg)
	case "fun", "lang", "tint", "railtint", "frame":
		// 风味装饰, the language, 颜色 or 头像框 chosen on an Iridium's page: the app's, every page
		// after it.
		u.setLook(p, verb, arg)
	case "look":
		// A page shown again (web/src/irapp.ts takeLook): the app's look as it is now, for what
		// it was told while hidden and did not take (otae-c #156, #450).
		c, _ := loadConfig()
		reply(p, map[string]any{"look": lookOf(c)})
	case "me":
		// Who the window is there, for the app's own page.
		var me struct{ Name, Avatar string }
		if json.Unmarshal([]byte(arg), &me) == nil && len(me.Avatar) < 512<<10 && (me.Avatar == "" || strings.HasPrefix(me.Avatar, "data:image/")) {
			_, _ = updateConfig(func(c *Config) {
				if s := c.server(server); s != nil {
					s.LoggedIn, s.Name, s.Avatar = true, me.Name, smallFace(me.Avatar)
					s.Ask = nil // logged in: what was applied for is had
				}
			})
			u.redraw()
		}
	case "download":
		// A download link pressed on the phone, whose web view takes none (phoneJS).
		if isPhone && originOf(arg) == originOf(server) {
			go u.phoneDownload(p, arg)
		}
	case "home":
		// Legacy app button on older pages: open App Settings in the web settings surface.
		if isPhone {
			go u.showHome("add") // its servers
			return
		}
		go u.openAppSettings("")
	case "needlogin":
		// The Iridium's login page, in the app: the app's own instead (its passkey is in the browser).
		// Its window is given up (a window shows an Iridium's page only); the picker logs in, at
		// once: the window gone and nothing more looked like a crash, the login only at the next
		// press (QGI, 2026-11-23, an Iridium first opened in a new app).
		if _, err := updateConfig(func(c *Config) {
			c.Current = server
			if s := c.server(server); s != nil {
				s.LoggedIn = false
				s.Standby = false
				s.KeepAlive = false
			}
		}); err == nil {
			go func() {
				u.gone(server)
				u.showHome("add")
				if hp := u.homePage(); hp != nil {
					if s := c.server(server); s != nil && s.Name != "" {
						u.login(hp, server) // a login of before, ended
					} else {
						u.reach(hp, server)
					}
				}
			}()
		}
	case "hello":
		// arg: what the page can do ("joincode" from every Iridium since v0.2.96; one before it
		// paired by a card there, set here, none is left), "servers" (it has them over its list).
		u.setCrowned(server, slices.Contains(strings.Fields(arg), "servers"))
		reply(p, u.hello(c, server))
		u.tellChrome(p)
		u.settingsGreeted(p, server)
	case "joincode":
		// The page, logged in there, got its login a join code (POST internal/computers/code):
		// this computer comes in as that login's own, nobody asked (kumo, 2026-12-04). The code is
		// that Iridium's own to give and to take; whether this computer joins it at all stays the
		// person's here: only while its join, turned on here, has nothing to come in by.
		if s := c.server(server); s != nil && c.wantsCode(*s) && joinCodeLike(arg) {
			if c, err := updateConfig(func(c *Config) {
				if e := c.server(server); e != nil && c.wantsCode(*e) {
					e.Code = arg
				}
			}); err == nil {
				u.joins.Sync(c)
				u.redraw()
			}
		}
	case "switch":
		for _, s := range c.Servers {
			if s.URL == arg {
				u.switchTo(arg)
			}
		}
	case "add":
		if arg == "" {
			go u.showHome("add")
			return
		}
		go u.add(p, arg, true)
	case "hub":
		go u.openHub("")
	case "console":
		go u.openConsole()
	case "local":
		// This computer's own Iridium, in the list and shown.
		if err := u.useLocal(logf); err != nil {
			h := u.hello(c, server)
			h["error"] = err.Error()
			reply(p, h)
		}
	case "remove":
		stopLogin(arg)
		u.dropAsk(arg)
		if c, err := updateConfig(func(c *Config) { c.remove(arg) }); err == nil {
			u.joins.Sync(c)
			u.gone(arg)
			u.redraw()
			u.tellAppState(c)
		}
	case "set":
		go u.set(p, server, arg)
	case "pickroot":
		to := server
		if arg != "" && c.server(arg) != nil {
			to = arg
		}
		go u.pickRoot(p, to, server)
	case "restart":
		// A plain app restart must not initiate a download or stop the local server.
		if v := u.upd.view(); v.Phase == "" || v.Phase == "failed" {
			u.upd.relaunch()
		}
	case "update":
		switch arg {
		case "restart":
			u.upd.restart()
		case "refresh":
			// The local server may have replaced the binary since the last check.
			go u.upd.check(false)
		default:
			go u.checkUpdate(p, func() map[string]any { c, _ := loadConfig(); return u.hello(c, server) })
		}
	case "beta":
		if !version.Tagged() || (arg != "on" && arg != "off") {
			return
		}
		on := arg == "on"
		if c, err := updateConfig(func(c *Config) { c.Beta = &on }); err == nil {
			u.tellAppState(c)
			go u.upd.check(true)
		}
	case "server":
		// This computer's own Iridium on or off (ir server): the runtime follows the settings.
		if err := SetServer(arg == "on"); err == nil {
			if c, _ := loadConfig(); c.local() != nil {
				if arg == "on" {
					if st, _ := u.here.get(); st != localRunning {
						u.here.set(localStarting, nil)
					}
					go u.startLocal(c.local().URL, logf)
				} else {
					u.leave(c.local().URL)
				}
			}
		}
		c, _ := loadConfig()
		u.tellAppState(c)
		u.redraw()
	case "zoom":
		step := 0
		if arg == "in" {
			step = 1
		} else if arg == "out" {
			step = -1
		}
		u.zoomAll(step, func() { c, _ := loadConfig(); u.tellAppState(c) })
	case "dnd":
		go func() {
			u.setDND(arg == "on")
			c, _ := loadConfig()
			u.tellAppState(c)
		}()
	case "hidedock":
		if c, err := updateConfig(func(c *Config) { c.HideDock = arg == "on" }); err == nil {
			go u.syncDock()
			u.tellAppState(c)
		}
	case "railtilt":
		if arg != "left" && arg != "straight" && arg != "right" {
			return
		}
		if c, err := updateConfig(func(c *Config) { c.RailTilt = arg }); err == nil {
			u.railRefresh()
			u.tellAppState(c)
		}
	case "railat":
		// Where the rail is in the windows (kumo #185, #303): left, top.
		if arg != "left" && arg != "top" {
			return
		}
		if c, err := updateConfig(func(c *Config) { c.RailAt = arg }); err == nil {
			u.veilPages()
			u.railRefresh()
			u.tellAppState(c)
		}
	case "menubar":
		if runtime.GOOS == "darwin" {
			u.setMenuBar(arg)
		}
	case "shortcuts":
		go u.setShortcut(p, arg)
	case "reminders":
		go u.reminders(p, arg)
	case "computer":
		go u.renameComputer(arg)
	}
}

func (u *ui) renameComputer(arg string) {
	var n struct{ URL, Name string }
	if json.Unmarshal([]byte(arg), &n) != nil || n.URL == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := RenameAt(ctx, n.URL, n.Name)
	u.mu.Lock()
	if u.nameNote == nil {
		u.nameNote = map[string]string{}
	}
	switch {
	case errors.Is(err, join.ErrNameTaken):
		u.nameNote[n.URL] = "已被占用"
	case errors.Is(err, join.ErrBadName):
		u.nameNote[n.URL] = "不能用"
	case err != nil:
		u.nameNote[n.URL] = "未改：" + err.Error()
	default:
		delete(u.nameNote, n.URL)
	}
	u.mu.Unlock()
	c, _ := loadConfig()
	u.tellAppState(c)
}

// local answers the app's own pages (web/src/appwin: who, add, console, ask, hub).
func (u *ui) local(p *mygo.Page, verb, arg string) {
	state := u.pageState
	switch verb {
	case "askstate":
		st := askState()
		c, _ := loadConfig()
		st["theme"] = c.Theme
		reply(p, st)
	case "answer":
		answerAsk(arg)
	case "askheight":
		resizeAsk(arg)
	case "hub":
		u.hubAsk(p, arg)
	case "back":
		if m := u.mainOf(p.Window()); m != nil {
			go u.back(m)
		}
	case "console":
		if arg == "" {
			if m := u.mainOf(p.Window()); m != nil {
				go u.showHomeIn(m, "console")
			} else {
				go u.showHome("console")
			}
		} else {
			u.consoleAction(p, arg)
		}
	case "add":
		if m := u.mainOf(p.Window()); m != nil {
			go u.showHomeIn(m, "add")
		} else {
			go u.showHome("add")
		}
	case "theme":
		if arg == "dark" || arg == "light" || arg == "auto" {
			if c, err := updateConfig(func(c *Config) { c.Theme = arg }); err == nil {
				mygo.Theme.SetSource(themeSource(arg))
				u.railRefresh()
				go u.tellTheme(p, arg)
				go u.paintPaper()
				u.pushConsole(p, c)
			}
		}
	case "preview":
		u.previewLook(arg)
	case "fun", "lang", "tint", "railtint", "frame":
		u.setLook(p, verb, arg)
		c, _ := loadConfig()
		u.pushConsole(p, c)
	case "zoom":
		step := 0
		if arg == "in" {
			step = 1
		} else if arg == "out" {
			step = -1
		}
		u.zoomAll(step, func() {
			c, _ := loadConfig()
			u.tellAppState(c)
			u.pushConsole(p, c)
		})
	case "railat":
		if arg == "left" || arg == "top" {
			if c, err := updateConfig(func(c *Config) { c.RailAt = arg }); err == nil {
				u.veilPages()
				u.railRefresh()
				u.tellAppState(c)
				u.pushConsole(p, c)
			}
		}
	case "railtilt":
		if arg == "left" || arg == "straight" || arg == "right" {
			if c, err := updateConfig(func(c *Config) { c.RailTilt = arg }); err == nil {
				u.railRefresh()
				u.tellAppState(c)
				u.pushConsole(p, c)
			}
		}
	case "server":
		// AddField's "添加此电脑" key turns this computer's local server back on.
		if err := SetServer(arg == "on"); err == nil {
			if c, _ := loadConfig(); c.local() != nil {
				if arg == "on" {
					if st, _ := u.here.get(); st != localRunning {
						u.here.set(localStarting, nil)
					}
					go u.startLocal(c.local().URL, appLog())
				} else {
					u.leave(c.local().URL)
				}
			}
		}
		c, _ := loadConfig()
		u.redraw()
		reply(p, state(c))
		u.pushConsole(p, c)
	case "dnd":
		go func() {
			u.setDND(arg == "on")
			c, _ := loadConfig()
			u.tellAppState(c)
			u.pushConsole(p, c)
		}()
	case "hidedock":
		if c, err := updateConfig(func(c *Config) { c.HideDock = arg == "on" }); err == nil {
			go u.syncDock()
			u.tellAppState(c)
			u.pushConsole(p, c)
		}
	case "menubar":
		if runtime.GOOS == "darwin" {
			u.setMenuBar(arg)
			c, _ := loadConfig()
			u.pushConsole(p, c)
		}
	case "shortcuts":
		go u.setShortcut(p, arg)
	case "reminders":
		go u.reminders(p, arg)
	case "computer":
		go u.renameComputer(arg)
	case "set":
		go u.set(p, "", arg)
	case "pickroot":
		c, _ := loadConfig()
		if arg != "" && c.server(arg) != nil {
			go u.pickRoot(p, arg, "")
		}
	case "open-updates":
		go u.openUpdates()
	case "restart":
		if v := u.upd.view(); v.Phase == "" || v.Phase == "failed" {
			u.upd.relaunch()
		}
	case "beta":
		if version.Tagged() && (arg == "on" || arg == "off") {
			on := arg == "on"
			if c, err := updateConfig(func(c *Config) { c.Beta = &on }); err == nil {
				u.tellAppState(c)
				u.pushConsole(p, c)
				go u.upd.check(true)
			}
		}
	case "title":
		var t struct{ URL, Title string }
		if json.Unmarshal([]byte(arg), &t) == nil && t.URL != "" {
			u.retitle(t.URL, t.Title)
			go u.tellTitle(t.URL)
		}
		c, _ := loadConfig()
		reply(p, state(c))
		u.pushConsole(p, c)
	case "win":
		u.winKey(p, arg)
	case "clipboard":
		// Its text field's ⌘V (web/src/appwin/bridge.ts): this page only, the app's own.
		text := mygo.Clipboard.ReadText()
		reply(p, map[string]string{"clipboard": text})
	case "copy":
		mygo.Clipboard.WriteText(arg)
	case "hello":
		c, _ := loadConfig()
		if u.nameOf(p) == homeName {
			reply(p, u.homeHello(p.Window(), c))
		} else {
			reply(p, state(c))
		}
		u.tellChrome(p)
		go u.upd.check(false)
		go func() {
			if c, changed := refreshFaces(c); changed {
				reply(p, state(c))
				u.railRefresh()
				u.hubRefresh()
				u.pushAllConsoles(c)
			}
		}()
	case "update":
		switch arg {
		case "restart":
			u.upd.restart()
		case "refresh":
			go u.upd.check(false)
		default:
			go func() {
				u.upd.check(true)
				c, _ := loadConfig()
				h := state(c)
				if h["update"] == "" && h["updatePct"] == nil && h["updating"] == nil && h["updateError"] == nil {
					h["notice"] = "已是最新"
					u.setConsoleUpdateNotice("已是最新", 6*time.Second)
				}
				reply(p, h)
				u.pushConsole(p, c)
			}()
		}
	case "open":
		go u.switchTo(arg)
	case "local":
		if err := u.useLocal(appLog()); err != nil {
			reply(p, map[string]string{"error": err.Error()})
			return
		}
		c, _ := loadConfig()
		reply(p, state(c))
	case "remove":
		stopLogin(arg)
		u.dropAsk(arg)
		if c, err := updateConfig(func(c *Config) { c.remove(arg) }); err == nil {
			u.joins.Sync(c)
			u.gone(arg)
			u.redraw()
			reply(p, state(c))
			u.pushConsole(p, c)
		}
	case "enter-local":
		// First-launch browser-shell entry: start and open this computer's own Iridium;
		// account setup and onboarding happen inside the server's web page.
		if err := u.useLocal(appLog()); err != nil {
			reply(p, map[string]string{"error": err.Error()})
			return
		}
		c, _ := loadConfig()
		reply(p, state(c))
	case "login-page":
		go func() {
			if err := reopenLogin(); err != nil {
				appLog()("login: %v", err)
			}
		}()
	case "login":
		go u.login(p, arg)
	case "reach":
		go u.reach(p, arg)
	case "connect":
		go u.connect(p, arg)
	case "withdraw":
		u.dropAsk(arg)
	case "enter":
		go u.enterAsked(p, arg)
	case "people":
		// A share received: its Iridium stays in the list only where the window is logged in.
		if c, err := updateConfig(func(c *Config) {
			if s := c.server(arg); s != nil && s.Ask != nil && s.Ask.Way == webapp.AskShare && !s.LoggedIn {
				c.remove(arg)
			}
		}); err == nil {
			u.redraw()
			reply(p, state(c))
			u.rosterPeople("")
		}
	}
}

// login logs the window in to arg (an address, or an invite link) from the system's browser: arg
// put in the list first if it is not there, w (the picker) told the code to check and, once the
// person allows it, that it is done; the Iridium is then opened. An issued link is opened in the
// window itself (joinInApp), no browser.
func (u *ui) login(p *mygo.Page, arg string) {
	state := u.pageState
	// An invite link (…/_ir/join…): its Iridium's address, the invite registered in the
	// browser on the way to the app's login (kumo, 2026-11-22: pasted, handled).
	invite := ""
	if o, ok := inviteOrigin(arg); ok {
		invite, arg = strings.TrimSpace(arg), o
	}
	a, err := normalize(arg)
	if err != nil {
		reply(p, map[string]string{"error": "地址无效"})
		return
	}
	if isPhone && strings.HasPrefix(a, "http://") {
		// Android lets no web view load one unless the app's manifest says so, which MyGo's cannot.
		reply(p, map[string]string{"error": "仅支持 https 地址"})
		return
	}
	c, _ := loadConfig()
	// One in the list and logged in, typed or pasted again: opened, its login kept. Logged in
	// anew it asked for the browser's allow again (StarFreedomX, 2026-11-23).
	if s := c.server(a); s != nil && invite == "" && (s.LoggedIn || s.Local && loopback(s.URL)) {
		st := state(c)
		st["done"] = a
		reply(p, st)
		u.switchTo(a)
		return
	}
	if c, err = u.list(c, a); err != nil {
		reply(p, map[string]string{"error": err.Error()})
		return
	}
	reply(p, state(c))
	name := machineName()
	if s := c.server(a); s != nil {
		name = s.computerName()
	}
	open := openLogin
	if invite != "" {
		me := ""
		// An issued link needs no passkey (since 2026-12-02): the window opens it itself, no
		// browser (kumo, 2026-12-07); an Iridium from before that does not offer it, the browser.
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		link, ok, err := joinInApp(ctx, a, invite, name, me)
		cancel()
		if err != nil {
			reply(p, map[string]string{"error": err.Error(), "server": a})
			return
		}
		if ok {
			stopLogins()
			invalidatePageCookies(a)
			c, _ := loadConfig()
			st := state(c)
			st["done"] = a
			reply(p, st)
			u.openIn(a, link) // logged in, the page says who it is ("me")
			return
		}
		open = func(appURL string) error { return openLogin(inviteFor(invite, appURL, me)) }
	}
	// The browser's page stands over a phone's app: put away once it is allowed, and as an Iridium
	// from before offers numbers there, the one to pick being on the page under it.
	front := func() {
		if isPhone {
			if err := phone.Front(); err != nil {
				appLog()("front: %v", err)
			}
		}
	}
	browserLogin(a, name, open, func(m map[string]string) {
		m["server"] = a
		reply(p, m)
		if m["number"] != "" {
			front()
		}
	}, func(link, who string) {
		front()
		u.entered(p, a, link, who)
	})
}

// list has a, an address typed here by the person, in the list, shown; joined only by its switch.
func (u *ui) list(c Config, a string) (Config, error) {
	if c.server(a) != nil {
		return c, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := isIridium(ctx, a); err != nil {
		return c, err
	}
	c, err := updateConfig(func(c *Config) { c.add(a) })
	if err == nil {
		u.joins.Sync(c)
		u.redraw()
	}
	return c, err
}

// reach is an address typed or a server pressed: one with no login here is shown on page p with
// its two ways in (登录, 申请连接); an invite link, or one logged in to, goes on as login does.
func (u *ui) reach(p *mygo.Page, arg string) {
	c, _ := loadConfig()
	a, err := normalize(arg)
	s := c.server(a)
	_, invite := inviteOrigin(arg)
	// On a phone an http address is refused by login.
	if invite || err != nil || s != nil && (s.LoggedIn || s.Local) || isPhone && strings.HasPrefix(a, "http://") {
		u.login(p, arg)
		return
	}
	if c, err = u.list(c, a); err != nil {
		reply(p, map[string]string{"error": err.Error()})
		return
	}
	if fresh, changed := refreshFaces(c); changed {
		c = fresh
		u.railRefresh()
	}
	u.pick(p, c, a)
}

// pick shows server a on page p: its two ways in, or how its application stands.
func (u *ui) pick(p *mygo.Page, c Config, a string) {
	st := u.pageState(c)
	st["pick"] = a
	reply(p, st)
}

// entered opens a, just let in as who, by link; page p's wait is over.
func (u *ui) entered(p *mygo.Page, a, link, who string) {
	if c, _ := loadConfig(); c.server(a) == nil {
		reply(p, u.pageState(c)) // removed as it was allowed: not opened
		return
	}
	_, _ = updateConfig(func(c *Config) {
		if s := c.server(a); s != nil {
			s.LoggedIn = true
			if !s.Local && !s.StandbyOff {
				s.Standby = true
			}
			if who != "" {
				s.Name = who
			}
		}
		c.Current = a
	})
	invalidatePageCookies(a)
	go u.syncFaces() // its face in the rail now, not at the next start (otae-c #577)
	// The page's wait is over: its spinner and its code go (kumo, 2026-11-22: it spun
	// on after the login, and the next 添加服务器 began spinning at once).
	c, _ := loadConfig()
	st := u.pageState(c)
	st["done"] = a
	reply(p, st)
	go func() {
		u.showServer(a, link)
		// Once its page is there: else a second one was made out of sight at its first page, not
		// logged in yet, and asked for a login again.
		u.codeWanted()
	}()
}

// pageState is what the app's own page shows: the Iridiums in the list, with who the window is at
// each, this computer's own with its state.
func (u *ui) pageState(c Config) map[string]any {
	list := []map[string]any{}
	rec, _ := RuntimeRecord()
	u.mu.Lock()
	notes := maps.Clone(u.nameNote)
	u.mu.Unlock()
	for _, s := range c.Servers {
		roots := s.Roots
		if roots == nil {
			roots = []string{}
		}
		e := map[string]any{"url": s.URL, "host": hostOf(s.URL), "loggedIn": s.LoggedIn, "name": s.Name, "title": s.Title, "avatar": s.Avatar, "face": s.Face,
			"joined": !s.Off && !s.Local, "shell": !s.NoShell, "roots": roots, "said": rec.Joins[s.URL],
			"computer": s.computerName(), "nameNote": notes[s.URL], "alwaysAllow": s.AlwaysAllow,
			"approvalReminder": s.ApprovalReminder, "mentionReminder": s.MentionReminder}
		if a := s.Ask; a != nil {
			e["ask"] = map[string]any{"name": a.Name, "way": a.Way, "code": a.Code, "state": a.State, "given": a.Given}
		}
		if l, ok := rec.Links[s.URL]; ok {
			e["link"] = l // none: not joined yet, or no runtime; the row says 连接中
		}
		if s.Local {
			e["local"], e["status"] = true, u.localStatus()
			if loopback(s.URL) {
				e["loggedIn"] = true // no login on loopback
			}
		}
		list = append(list, e)
	}
	m := map[string]any{"os": runtime.GOOS, "servers": list, "current": c.current(), "theme": c.Theme, "hasLocal": c.local() != nil,
		"server": c.serverOn(), "beta": c.betaOn(), "hideDock": c.HideDock, "dnd": c.DoNotDisturb,
		"shortcuts": c.Shortcuts.effective(), "hostName": machineName(),
		"fun": c.Fun, "lang": c.Lang, "zoom": zoomOf(c), "version": version.Short(version.Version)}
	if se := u.here.currentServerError(); se != "" {
		m["serverError"] = se
	}
	return u.upd.view().fields(m)
}

// checkUpdate looks for the app's update now (检查更新), page p told what came of it: its state
// (st, the page's kind of it) again, 已是最新 where nothing was found; never left looking.
func (u *ui) checkUpdate(p *mygo.Page, st func() map[string]any) {
	u.upd.check(true)
	h := st()
	if h["update"] == "" && h["updatePct"] == nil {
		h["notice"] = "已是最新"
	}
	reply(p, h)
}

// hello is what an Iridium's page learns of the app: that it is in it, the Iridiums in its
// list, and the desktop app's settings state for the injected App Settings page.
func (u *ui) hello(c Config, server string) map[string]any {
	name := machineName()
	if s := c.server(server); s != nil && !s.Local {
		name = s.computerName()
	}
	rec, _ := RuntimeRecord()
	u.mu.Lock()
	notes := maps.Clone(u.nameNote)
	u.mu.Unlock()
	// Each Iridium in the list, with this computer as joined to it: its state, what it may do here.
	marks := u.marks(c)
	list := []map[string]any{}
	for _, s := range c.Servers {
		status := "未接入"
		if s.Local {
			status = u.localStatus()
		} else if !s.Off {
			if u.joins != nil {
				status = brief(u.joins.Status(s.URL))
			} else {
				status = brief(rec.Joins[s.URL])
			}
		}
		roots := s.Roots
		if roots == nil {
			roots = []string{}
		}
		loggedIn := s.LoggedIn || (s.Local && loopback(s.URL))
		e := map[string]any{
			"url": s.URL, "host": hostOf(s.URL), "current": s.URL == server, "local": s.Local,
			"loggedIn": loggedIn, "title": s.Title, "name": s.Name, "avatar": s.Avatar, "face": s.Face,
			"joined": !s.Off && !s.Local, "given": s.given(), "standby": c.isStandby(s),
			"status": status, "shell": !s.NoShell, "cu": c.icuEnabled() && s.CU, "agent": c.AgentOn && s.Link, "roots": roots,
			"modShell": !c.ShellModOff, "modCU": c.icuEnabled(), "modAgent": c.AgentOn,
			"said": rec.Joins[s.URL], "computer": s.computerName(), "nameNote": notes[s.URL],
			"alwaysAllow": s.AlwaysAllow, "approvalReminder": s.ApprovalReminder, "mentionReminder": s.MentionReminder,
			// wants: its join is on with nothing to come in by; its page gets it a join code.
			"wants": c.wantsCode(s),
			"asks":  marks[s.URL].Asks, "running": marks[s.URL].Running,
		}
		if l, ok := rec.Links[s.URL]; ok {
			e["link"] = l
		}
		list = append(list, e)
	}
	title := ""
	if s := c.server(server); s != nil {
		title = s.Title
	}
	out := map[string]any{
		"app": "ir-app", "version": version.Short(version.Version), "name": name, "hostName": machineName(),
		"servers": list, "hasLocal": c.local() != nil, "server": c.serverOn(),
		"hideDock": c.HideDock, "dnd": c.DoNotDisturb,
		"canRestart": !isPhone,
		"railTilt":   c.railTilt(), "railAt": c.railAt(), "menuBarIcon": !c.HideMenuBarIcon, "menuBarBadge": c.MenuBarBadge,
		"zoom": zoomOf(c), "shortcuts": c.Shortcuts.effective(),
		"title": title, "os": runtime.GOOS, "todo": u.todoCount(),
		// The app's own key is the rail's (mainwin.go): the page draws none (web/src/appkey.tsx).
		// On a phone it has the servers itself; one from before has not, and its key opens them.
		"rail": !isPhone || u.isCrowned(server),
	}
	if rights := consoleRights(); len(rights) > 0 {
		out["rights"] = rights
	}
	if version.Tagged() {
		out["beta"] = c.betaOn()
	}
	if u.upd != nil {
		return u.upd.view().fields(out)
	}
	return out
}

// tellAppState pushes the latest desktop state to open server pages and local 应用设置 pages.
func (u *ui) tellAppState(c Config) {
	u.mu.Lock()
	type target struct {
		p      *mygo.Page
		server string
	}
	var targets []target
	for _, pn := range u.panes {
		if pn.view.Load() != nil {
			if srv := u.shows[pn.name]; srv != "" {
				targets = append(targets, target{pn.page(), srv})
			}
		}
	}
	u.mu.Unlock()
	for _, t := range targets {
		reply(t.p, u.hello(c, t.server))
	}
	u.pushAllConsoles(c)
}

// settingsTargetServer picks the best server pane to host the popped-up web Settings surface.
func (u *ui) settingsTargetServer(c Config, preferred string) string {
	ready := func(a string) bool {
		s := c.server(a)
		return s != nil && (s.LoggedIn || s.Local && loopback(s.URL))
	}
	// Prefer the currently focused window's server when already viewing one.
	if w := mygo.FocusedWindow(); w != nil {
		u.mu.Lock()
		var active string
		for _, m := range u.mains {
			if m.win == w {
				active = m.shown
			}
		}
		u.mu.Unlock()
		if ready(active) {
			return active
		}
	}
	u.mu.Lock()
	shown := ""
	if u.main != nil {
		shown = u.main.shown
	}
	u.mu.Unlock()
	if ready(shown) {
		return shown
	}
	if preferred != "" && ready(preferred) {
		return preferred
	}
	if cur := c.current(); ready(cur) {
		return cur
	}
	for _, a := range u.railOrder(c) {
		if ready(a) {
			return a
		}
	}
	for _, s := range c.Servers {
		if ready(s.URL) {
			return s.URL
		}
	}
	return ""
}

// openAppSettings opens 应用设置 (#console), at targetServer's card of 权限配置 when one is named.
func (u *ui) openAppSettings(targetServer string) {
	u.openConsoleServer(targetServer)
}

// openServerSettings brings address forward and tells its web page to open Settings at tab
// (and optional app-settings server subpage).
func (u *ui) openServerSettings(address, tab, targetServer string) {
	intent := map[string]any{"tab": tab}
	if targetServer != "" {
		intent["server"] = targetServer
	}
	payload := map[string]any{"openSettings": intent}

	u.settingsMu.Lock()
	if u.settingsDue == nil {
		u.settingsDue = map[string]settingsIntent{}
	}
	u.settingsDue[address] = settingsIntent{tab: tab, server: targetServer, at: time.Now()}
	u.settingsMu.Unlock()

	u.showServerThen(address, "", func(p *mygo.Page) {
		if pn := u.paneOf(p); pn != nil && pn.loading.Load() {
			return // delivered as soon as ir:hello arrives
		}
		u.settingsMu.Lock()
		delete(u.settingsDue, address)
		u.settingsMu.Unlock()
		reply(p, payload)
	})
}

// settingsGreeted delivers a pending openSettings intent once address's web page sends ir:hello.
func (u *ui) settingsGreeted(p *mygo.Page, address string) {
	u.settingsMu.Lock()
	it, ok := u.settingsDue[address]
	delete(u.settingsDue, address)
	u.settingsMu.Unlock()
	if !ok || time.Since(it.at) >= 30*time.Second {
		return
	}
	intent := map[string]any{"tab": it.tab}
	if it.server != "" {
		intent["server"] = it.server
	}
	reply(p, map[string]any{"openSettings": intent})
}

// terms are what a page may ask to change of this computer for its Iridium: narrowing is done at
// once; widening (joining it, command lines on, a folder more) only once the person here allows it
// in a dialog of this computer's.
type terms struct {
	URL    string   `json:"url"` // the Iridium they are for; "": the page's own
	Joined *bool    `json:"joined"`
	Shell  *bool    `json:"shell"`
	Roots  []string `json:"roots"` // the folders kept: only fewer (a folder more is pickroot's)
	All    bool     `json:"all"`   // every folder again
	// Link: enable/disable Agent Link for this server (widening requires native confirmation).
	Link *bool `json:"link"`
	// AlwaysAllow: automatically approve requests from this server.
	AlwaysAllow *bool `json:"alwaysAllow"`
}

func (u *ui) set(p *mygo.Page, server, arg string) {
	var t terms
	if json.Unmarshal([]byte(arg), &t) != nil {
		return
	}
	page := server
	if t.URL != "" {
		server = t.URL
	}
	c, _ := loadConfig()
	s := c.server(server)
	if s == nil {
		return
	}
	var wider []string
	if t.Joined != nil && *t.Joined && s.Off {
		wider = append(wider, fmt.Sprintf(say("让这台电脑接入 %s"), hostOf(server)))
	}
	if t.Shell != nil && *t.Shell && s.NoShell {
		wider = append(wider, fmt.Sprintf(say("允许 %s 在这台电脑上执行命令"), hostOf(server)))
	}
	if t.All && len(s.Roots) > 0 {
		wider = append(wider, fmt.Sprintf(say("允许 %s 访问这台电脑的全部文件夹"), hostOf(server)))
	}
	if t.Link != nil && *t.Link && !(c.AgentOn && s.Link) {
		wider = append(wider, fmt.Sprintf(say("允许 %s 使用这台设备的 Agent（Link）"), hostOf(server)))
	}
	if t.AlwaysAllow != nil && *t.AlwaysAllow && !s.AlwaysAllow {
		wider = append(wider, fmt.Sprintf(say("以后自动允许 %s 的全部请求"), hostOf(server)))
	}
	if t.Roots != nil {
		// Only folders it had: a page cannot name a new one.
		for _, r := range t.Roots {
			if !slices.Contains(s.Roots, r) {
				return
			}
		}
		if len(s.Roots) > 0 && len(t.Roots) == 0 {
			return // none left would be all: that is no narrowing
		}
	}
	if len(wider) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		ok := u.confirm(ctx, strings.Join(wider, "\n"))
		cancel()
		if !ok {
			if page == "" {
				u.pushConsole(p, c)
			} else {
				reply(p, u.hello(c, page))
			}
			return
		}
	}
	c, err := updateConfig(func(c *Config) {
		s := c.server(server)
		if s == nil {
			return
		}
		if t.Joined != nil {
			s.Off = !*t.Joined
		}
		if t.Shell != nil {
			s.NoShell = !*t.Shell
		}
		if t.Roots != nil {
			s.Roots = t.Roots
		}
		if t.All {
			s.Roots = nil
		}
		if t.Link != nil {
			s.Link = *t.Link
			if *t.Link {
				c.AgentOn = true
				s.StandbyOff = false
			}
		}
		if t.AlwaysAllow != nil {
			s.AlwaysAllow = *t.AlwaysAllow
		}
	})
	if err != nil {
		return
	}
	u.joins.Sync(c)
	u.redraw()
	u.tellAppState(c)
	if page == "" {
		u.pushConsole(p, c)
	}
}

// pickRoot: a folder for server, chosen by the person here in this computer's own picker (the
// choosing is the allowing): one more, or, with all of them open, the only one from now on.
func (u *ui) pickRoot(p *mygo.Page, server, page string) {
	dir, err := pickFolder(fmt.Sprintf(say("允许 %s 访问的文件夹"), hostOf(server)))
	if err != nil || dir == "" {
		return
	}
	c, err := updateConfig(func(c *Config) {
		if s := c.server(server); s != nil && !slices.Contains(s.Roots, dir) {
			s.Roots = append(s.Roots, dir)
		}
	})
	if err != nil {
		return
	}
	u.joins.Sync(c)
	u.tellAppState(c)
	if page == "" {
		u.pushConsole(p, c)
	}
}

// add checks that address is an Iridium, then (asked by a page, with this computer's dialog)
// puts it in the list and shows it. Joining requires a separate grant.
func (u *ui) add(p *mygo.Page, address string, ask bool) {
	a, err := normalize(address)
	if err != nil {
		reply(p, map[string]string{"error": "地址无效"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := isIridium(ctx, a); err != nil {
		reply(p, map[string]string{"error": err.Error()})
		return
	}
	if ask && !u.confirm(ctx, fmt.Sprintf("添加 %s？", hostOf(a))) {
		reply(p, map[string]string{"error": "已取消"})
		return
	}
	c, err := updateConfig(func(c *Config) { c.add(a) })
	if err != nil {
		reply(p, map[string]string{"error": err.Error()})
		return
	}
	u.joins.Sync(c)
	u.redraw()
	u.switchTo(c.current())
}

func (u *ui) switchTo(address string) { u.switchToAt(address, "") }

// switchToAt shows address as the rail pressed does, its page at link ("": as it is): loaded
// there only if it is up and logged in to; else as switchTo, link dropped.
func (u *ui) switchToAt(address, link string) { u.switchToIn(nil, address, link) }

// switchToIn is switchToAt in m (nil: the window used last).
func (u *ui) switchToIn(m *mainWin, address, link string) {
	home := func(view string) {
		if m != nil {
			u.showHomeIn(m, view)
		} else {
			u.showHome(view)
		}
	}
	c, _ := loadConfig()
	s := c.server(address)
	if s == nil {
		return
	}
	if s.Local {
		if u.here.currentServerError() == ServerErrorDatabaseNewer {
			_, _ = updateConfig(func(c *Config) { c.Current = address })
			home("who")
			if hp := u.homePage(); hp != nil {
				c2, _ := loadConfig()
				reply(hp, u.pageState(c2))
			}
			return
		}
		if st, _ := u.here.get(); st != localRunning {
			// Not running yet: start it in the background and switch to it once up.
			_, _ = updateConfig(func(c *Config) {
				if l := c.local(); l != nil {
					c.Current = l.URL
				} else {
					c.Current = address
				}
				c.NoServer = false
			})
			if m == nil {
				m = u.mainWindow()
			}
			u.mu.Lock()
			u.waiting = m
			hasShown := m != nil && m.shown != ""
			u.mu.Unlock()
			u.here.set(localStarting, nil)
			if m != nil && !hasShown {
				home("who")
			}
			go u.startLocal(address, appLog())
			return
		}
	}
	if !s.LoggedIn && !(s.Local && loopback(s.URL)) {
		home("add") // logged in to there
		if hp := u.homePage(); hp != nil {
			u.pick(hp, c, address)
		}
		return
	}
	if m != nil {
		u.showServerIn(m, address, link, nil)
		return
	}
	u.openIn(address, link)
}

// serverOf is the Iridium in the list whose origin (scheme://host[:port]) origin is; "": none.
func serverOf(c Config, origin string) string {
	if origin == "" {
		return ""
	}
	o, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	for _, s := range c.Servers {
		if su, err := url.Parse(s.URL); err == nil && su.Scheme == o.Scheme && strings.EqualFold(su.Host, o.Host) {
			return s.URL
		}
	}
	return ""
}

func isServer(c Config, origin string) bool { return serverOf(c, origin) != "" }

// ask asks the person here, in a dialog of this computer's, never on a page: an Iridium asking
// for more than it was given (docs/exec.md "放开").
func (u *ui) ask(ctx context.Context, server, q string) bool {
	return u.confirm(ctx, askWords(server, q))
}

// askWords is a question from the Iridium at server put to the person here: which Iridium asks
// first (otae, 2026-11-30: a dialog said what, not for whom).
func askWords(server, q string) string {
	if h := hostOf(server); h != "" {
		q = h + "：" + q
	}
	return q + "。允许？"
}

// confirm is a question to the person here, in a dialog of this computer's: allowed or not.
func (u *ui) confirm(ctx context.Context, q string) bool {
	answer := make(chan bool, 1)
	go func() {
		r, err := mygo.Dialog.Message(mygo.MessageOptions{Type: mygo.MessageQuestion, Title: "Iridium", Message: q,
			Buttons: []string{say("允许"), say("拒绝")}, DefaultButton: 0, CancelButton: 1})
		answer <- err == nil && r.Button == 0
	}()
	select {
	case a := <-answer:
		return a
	case <-ctx.Done():
		return false
	}
}

// redraw builds the tray's menu again: each Iridium with its state, which is shown, the app's own.
//
// What it reads (the settings, the runtime's record) is read off the main thread, and only the menu
// is built on it: read there, every window of the app stood still for it, some 150 ms each time
// (kumo, 2026-11-22: 两边都同时卡一下).
func (u *ui) redraw() {
	go func() {
		t0 := time.Now()
		c, _ := loadConfig()
		st := u.pageState(c)
		for _, hp := range u.homePages() {
			reply(hp, st)
		}
		u.tellAppState(c)
		u.hubRefresh()
		u.railRefresh()
		u.sideSync()
		u.codeWanted()
		t1 := time.Now()
		u.drawMenu(c)
		if d := time.Since(t1); d > 30*time.Millisecond {
			appLog()("redraw: the menu took %v (state %v)", d, t1.Sub(t0))
		}
	}()
}

// drawMenu builds the tray's menu and gives it to the tray: mygo's menus are made whole, not
// cleared and added to.
func (u *ui) drawMenu(c Config) {
	u.mu.Lock()
	t := u.tray
	u.mu.Unlock()
	if t == nil {
		return // the app not ready yet: WhenReady draws it
	}
	if runtime.GOOS == "darwin" {
		return
	}
	if runtime.GOOS != "linux" {
		u.refreshTrayPanel(c)
		return
	}
	type item = mygo.MenuItem
	click := func(f func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) { f() }
	}
	// Short (otae-c, 2026-12-07: it was too long; #1091: the Iridiums listed there said nothing the
	// rail does not): 打开 Iridium, 设置… (授权操作, 此电脑's service and whether the rail lists it are
	// there); the update; 退出. The version is in 设置.
	var m []*item
	m = append(m, u.captureMenuItems()...)
	if n := u.todoN(); n > 0 {
		m = append(m, &item{ID: "todo", Label: fmt.Sprintf("%s %d", say("待办"), n), Click: click(func() { go u.openInbox() })}, mygo.Separator())
	}
	m = append(m,
		&item{Label: say("打开 Iridium"), Click: click(func() { go u.show() })},
		&item{Label: say("收件箱与收藏…"), Click: click(func() { go u.openHub("") })},
		&item{Label: say("应用设置…"), Click: click(func() { go u.openAppSettings("") })},
	)
	switch v := u.upd.view(); v.Phase {
	case "ready":
		m = append(m, &item{Label: fmt.Sprintf(say("重启以更新到 %s"), version.Short(v.Version)), Click: click(u.upd.restart)})
	case "downloading":
		m = append(m, &item{Label: fmt.Sprintf(say("下载中 %d%%"), v.Pct), Disabled: true})
	case "failed":
		m = append(m, &item{Label: say("更新失败"), Click: click(func() { go u.upd.check(true) })})
	default:
		m = append(m, &item{Label: say("检查更新…"), Click: click(func() { go u.openUpdates() })})
	}
	m = append(m, mygo.Separator(), &item{Label: say("退出"), Click: click(mygo.App.Quit)})
	t.SetMenu(mygo.NewMenu(m))
}

func hostOf(address string) string {
	if p, err := url.Parse(address); err == nil && p.Host != "" {
		return p.Host
	}
	return address
}

const appLogMaxBytes = 4 << 20 // 4 MiB active + 4 MiB .1 = <= 8 MiB total

func openAppLog(path string) (func(string, ...any), io.Closer) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		if w, err := hold.NewBoundedWriter(path, appLogMaxBytes); err == nil {
			return log.New(w, "", log.LstdFlags).Printf, w
		}
	}
	return log.Printf, nil
}

var appLogOnce = sync.OnceValue(func() func(string, ...any) {
	if p, err := configPath(); err == nil {
		fn, _ := openAppLog(filepath.Join(filepath.Dir(p), "app.log"))
		return fn
	}
	return log.Printf
})

// appLog is the app's log: one bounded file descriptor beside its config (<= 8 MiB on disk).
func appLog() func(string, ...any) { return appLogOnce() }

// brief is a join's last word as the tray's menu says it: a state, short; the whole line is in
// the log.
func brief(line string) string {
	switch {
	case line == "":
		return "连接中"
	case strings.HasPrefix(line, "已连接"), strings.HasPrefix(line, "可访问"):
		return "已连接"
	case strings.HasPrefix(line, "配对码"):
		code, _, _ := strings.Cut(strings.TrimPrefix(line, "配对码 "), "：")
		return "配对码 " + code
	case strings.Contains(line, "runs here"):
		return "已由其他程序接入"
	case strings.HasPrefix(line, "已断开"):
		return "已断开" // its address and why are in the log
	case strings.HasPrefix(line, "连接中"):
		return line
	case strings.Contains(line, "没开配对"):
		return "未开配对"
	}
	if r := []rune(line); len(r) > 16 {
		return string(r[:16]) + "…"
	}
	return line
}

// pageCSS is put in every page the window shows: the page itself never scrolls or bounces (only
// what is in it: kumo, 2026-11-20, the whole page went with the wheel). No title bar above it on
// any system (kumo, 2026-11-22): the window's keys are the page's own (chrome.go).
const pageCSS = "html,body{overflow:hidden!important;overscroll-behavior:none!important}"

// pageJS is put in every page the window shows: its errors, and a page still empty some seconds
// after it loaded, go to the app's log (ir:jserror), there being no console to read in the app;
// and the window's frame (frameJS).
var pageJS = frameJS() + `(function(){
var q=[];function send(m){m=String(m).slice(0,2000);var w=window._wails;if(w&&w.invoke){try{w.invoke("ir:jserror:"+m)}catch(e){}}else{q.push(m)}}
setInterval(function(){var w=window._wails;while(q.length&&w&&w.invoke){w.invoke("ir:jserror:"+q.shift())}},1000);
addEventListener("error",function(e){var t=e.target;if(t&&t!==window&&t.tagName){var u=String(t.currentSrc||t.src||t.href||"");if(/\/avatar\?|cloudflareinsights/.test(u))return;send("load failed: "+t.tagName.toLowerCase()+" "+u.slice(0,200));return}
var m=e.message||"";if(m==="Script error."||/^ResizeObserver loop/.test(m))return;send((e.message||"error")+" @ "+(e.filename||"")+":"+(e.lineno||"")+(e.error&&e.error.stack?"\n"+e.error.stack:""))},true);
addEventListener("unhandledrejection",function(e){var r=e.reason;send("unhandled: "+(r&&(r.stack||r.message)||r))});
var ce=console.error;console.error=function(){try{send("console.error: "+Array.prototype.map.call(arguments,String).join(" "))}catch(e){}return ce.apply(console,arguments)};
function checkDoc(now){if(/^\/(_ir|v1)(\/|$)/.test(location.pathname))return;if(document.querySelector('meta[name="ir-starting"]'))return;var r=document.getElementById("root");if(!r){if(document.querySelector("header svg")&&document.querySelector("circle.arc"))return;send("empty page: "+location.href);return}if(!now&&!r.children.length)send("empty page: "+location.href)}
addEventListener("load",function(){setTimeout(function(){checkDoc(true)},100);setTimeout(function(){checkDoc(false)},6000)});
})();`

// probe does what IRIDIUM_APP_PROBE lists, 3 seconds apart, for looking at the app's windows from
// outside (a screenshot): picker, open (the Iridium used last).
func (u *ui) probe() {
	steps := os.Getenv("IRIDIUM_APP_PROBE")
	if steps == "" {
		return
	}
	for _, step := range strings.Split(steps, ",") {
		time.Sleep(3 * time.Second)
		switch step {
		case "picker", "add":
			u.showHome("add")
		case "local":
			u.openAppSettings("")
		case "open":
			c, _ := loadConfig()
			u.switchTo(c.current())
		}
	}
}

func (u *ui) captureMenuItems() []*mygo.MenuItem {
	caps := queryAllCaptures(context.Background())
	if len(caps.Active) == 0 {
		return nil
	}
	type item = mygo.MenuItem
	click := func(f func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) { f() }
	}
	m := []*item{
		{Label: fmt.Sprintf("%s (%d)", say("正在捕捉屏幕"), len(caps.Active)), Disabled: true},
	}
	for _, cap := range caps.Active {
		id := cap.ID
		m = append(m, &item{
			Label: say("断开") + " · " + captureLine(cap),
			Click: click(func() {
				go func() {
					stopCaptures(context.Background(), api.CUCaptureStop{ID: id})
					u.redraw()
				}()
			}),
		})
	}
	m = append(m,
		&item{
			Label: say("全部断开"),
			Click: click(func() {
				go func() {
					stopCaptures(context.Background(), api.CUCaptureStop{All: true})
					u.redraw()
				}()
			}),
		},
		mygo.Separator(),
	)
	return m
}

// trayClick handles a click on the tray's icon (macOS, Windows) on the main thread.
// On macOS, both clicks bring the Hub forward when it is open, otherwise the main window.
// On Windows, a plain click with no window open shows the app; otherwise it opens the tray panel.
func (u *ui) trayClick(t *mygo.Tray, right bool) {
	if runtime.GOOS == "darwin" {
		go u.showFromMenuBar()
		return
	}
	u.mu.Lock()
	open := len(u.wins) > 0
	u.mu.Unlock()
	if !right && !open {
		go u.show()
		return
	}
	u.showTrayPanel(t)
}
