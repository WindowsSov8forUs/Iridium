package desktop

import (
	"cmp"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/phone"
	"github.com/kumoSleeping/iridium/internal/update"
	"github.com/kumoSleeping/iridium/internal/version"
)

// The Android app (docs/app.md "安卓"): the pages of the Iridiums in the list and the app's own page,
// one at a time, nothing of this device's served: no Iridium of its own, no runtime, no joins, no
// tray, no menus, and no process started, which Android kills an app for. A newer APK is only looked
// for: pressed, it opens in the browser, installed by the person. The rail stands at the left of a
// page as wide as a computer's (a foldable open); over a phone's list the page has it
// (web/src/serverrail.tsx), told there how many wait at each (hello).

// phoneMain is gui on a phone.
func phoneMain() int {
	logf := appLog()
	page, _ := fs.Sub(assets, "assets/ui")
	u := &ui{joins: &Joins{Logf: logf, View: true}}
	beta := func() bool {
		c, err := loadConfig()
		return err == nil && c.betaOn()
	}
	u.upd = newSelfUpdate(update.Options{Beta: beta}, version.Tagged(), u.updateChanged, func() {}, logf)
	u.upd.onDisk = func() string { return "" } // it would run the binary
	u.upd.open = func(v string) error { return phone.Browse(apkURL(v)) }
	mygo.App.SetName("Iridium")
	mygo.App.SetVersion(version.Short(version.Version))
	mygo.App.SetLanguages("en", "zh-Hans", "zh-Hant")
	mygo.SetFrontend(&frontendFS{FS: page})
	mygo.BindAs("IRApp", &bridge{u: u, logf: logf})
	mygo.App.OnWindowAllClosed(func() {})
	mygo.Network.OnChanged(func(status mygo.NetworkStatus) {
		if status.Online {
			go u.wakePanes("")
		}
	})
	mygo.App.OnNotificationClick(func(id string) { go u.noticePressed(id, "") })
	mygo.App.OnDidResignActive(func() { phoneAway.Store(true) })
	mygo.App.OnDidBecomeActive(func() {
		phoneAway.Store(false)
		go u.keepUp() // the system's settings may have been changed meanwhile
		go u.upd.checkAfter(updateAgain)
	})
	c, _ := loadConfig()
	takeLang(c.Lang)
	mygo.App.WhenReady(func() {
		go u.startWindows()
		go u.followAsks()
		go u.startNotices()
		go u.syncFaces()
		go u.sideSync()
		go u.upd.run()
	})
	mygo.Theme.SetSource(themeSource(c.Theme))
	if err := mygo.App.Run(); err != nil {
		logf("%v", err)
		return 1
	}
	return 0
}

// apkURL is release v's APK (.github/workflows/release.yml).
func apkURL(v string) string {
	repo, _ := update.GitHubRepo(update.DefaultSource)
	return "https://github.com/" + repo + "/releases/download/" + url.PathEscape(v) + "/iridium-app-android-arm64.apk"
}

// phonePaper puts the window's ground, and what shows under the system's bars, in the pages' paper.
func phonePaper(w *mygo.Window, c Config) {
	_ = w.SetBackgroundColor(paperOf(c))
	go func() {
		if err := phone.Paper(paperOf(c)); err != nil {
			appLog()("paper: %v", err)
		}
	}()
}

// phoneAway: the app is not in front of the person, though its window still counts as focused.
var phoneAway atomic.Bool

// keepUp has the system keep the app running out of sight while an Iridium has something to notify
// of: Android stops one it does not keep, and with it the streams (side.go).
func (u *ui) keepUp() {
	if !isPhone {
		return
	}
	c, _ := loadConfig()
	if err := phone.Keep(c.notifies()); err != nil {
		appLog()("keep running: %v", err)
	}
}

// firstView is the app's own page's part with no Iridium in the list: who one is; on a phone, which
// has no Iridium of its own to open, the address of one.
var firstView = map[bool]string{true: "add", false: "who"}[isPhone]

// machineName is this computer's name where none was given: its host's; a phone's, localhost to
// itself, is its model.
var machineName = func() string {
	if isPhone {
		return phoneName()
	}
	return join.MachineName()
}

var phoneName = sync.OnceValue(func() string {
	m, err := phone.Model()
	if err != nil {
		appLog()("model: %v", err)
	}
	return cmp.Or(strings.TrimSpace(m), "Android")
})

// listCookies are the cookies f chooses; a phone's by f.URL alone, their names and values only.
func listCookies(f mygo.CookieFilter) ([]mygo.Cookie, error) {
	if !isPhone {
		return mygo.Cookies.List(f)
	}
	h, err := phone.Cookies(f.URL)
	if err != nil {
		return nil, err
	}
	return cookiesOf(h), nil
}

// cookiesOf is a Cookie header's cookies.
func cookiesOf(header string) (out []mygo.Cookie) {
	list, _ := http.ParseCookie(header)
	for _, c := range list {
		out = append(out, mygo.Cookie{Name: c.Name, Value: c.Value})
	}
	return out
}

// phoneJS: a link that downloads, pressed, is told to the app, whose web view takes no downloads.
const phoneJS = `addEventListener("click",function(e){var a=e.target.closest&&e.target.closest("a[download]");if(!a||e.defaultPrevented||new URL(a.href).origin!==location.origin)return;e.preventDefault();window._wails.invoke("ir:download:"+a.href+"#"+encodeURIComponent(a.download))});`

// phoneDownload fetches raw (its fragment the file's name) and hands it to the system's share sheet.
func (u *ui) phoneDownload(p *mygo.Page, raw string) {
	raw, name := downloadName(raw)
	dir := filepath.Join(os.TempDir(), "downloads")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		pageLog()("download: %v", err)
		return
	}
	downloads{p}.fetch(raw, filepath.Join(dir, name))
}

// downloadName is what a download pressed on a phone is of, and the name to save it by.
func downloadName(raw string) (link, name string) {
	link, frag, _ := strings.Cut(raw, "#")
	name, _ = url.PathUnescape(frag)
	name = filepath.Base(filepath.Clean("/" + name))
	if name == "/" {
		name = "download"
		if l, err := url.Parse(link); err == nil {
			if b := filepath.Base(l.Path); b != "." && b != "/" {
				name = b
			}
		}
	}
	return link, name
}

// shutJS shuts what is open over the page, the last opened first, as Esc does: a menu, a card, a
// preview, the list pulled up over a chat. A window that is a step of the page's own
// (web/src/route.ts over) is not one: the page goes back from it.
const shutJS = `(function(){var open=[].filter.call(document.querySelectorAll("[role=dialog][data-open],[role=alertdialog][data-open],[role=menu][data-open],[role=listbox][data-open]"),function(e){return e.getClientRects().length});var at=open.pop();if(at&&!open.length&&/^#\/(settings|usage|link)/.test(location.hash))return false;if(!at&&document.querySelector(".phone-sheet:not([inert])"))at=document.body;if(!at)return false;if(at.contains(document.activeElement)&&at!==document.body)at=document.activeElement;at.dispatchEvent(new KeyboardEvent("keydown",{key:"Escape",code:"Escape",bubbles:true,cancelable:true}));return true})()`

// back is the system's back key: what is open over the page shuts (shutJS), else the page shown
// goes back a step of its own; from its first page, or with none, the app goes to the background. The app's own page goes back to the Iridium shown
// before it, on a computer too (应用设置's keys back).
func (u *ui) back(m *mainWin) {
	if isPhone {
		if did, err := phone.Ask(shutJS); err != nil {
			appLog()("back: %v", err)
		} else if did == "true" {
			return
		}
	}
	u.mu.Lock()
	shown, view, p, prev := m.shown, m.view, m.panes[m.shown], m.lastShown
	u.mu.Unlock()
	c, _ := loadConfig()
	switch {
	case !isPhone && shown == "" && view == "console":
		u.toggleConsoleIn(m)
		return
	case shown == "" && len(c.Servers) > 0:
		if to := u.consoleBackTarget(c, prev); to != "" {
			u.showServerIn(m, to, "", nil)
			return
		}
	case p != nil && !atFirst(p.page().URL()):
		if p.page().CanGoBack() {
			p.page().GoBack()
			return
		}
		// Made again at a chat (remake), it has no step before it: its list.
		if p.page().LoadURL(originOf(p.page().URL())+"/#/") == nil {
			return
		}
	}
	if err := phone.Leave(); err != nil {
		appLog()("back: %v", err)
	}
}

// atFirst: is an Iridium's page at its list, nothing open (web/src/route.ts: #/)?
func atFirst(raw string) bool {
	l, err := url.Parse(raw)
	return err == nil && l.Path == "/" && (l.Fragment == "" || l.Fragment == "/")
}

// setCrowned keeps whether server's page has the servers over its list.
func (u *ui) setCrowned(server string, on bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.crowned == nil {
		u.crowned = map[string]bool{}
	}
	u.crowned[server] = on
}

func (u *ui) isCrowned(server string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.crowned[server]
}

// tellMarks tells the pages what runs and waits at each Iridium, and in all (hello), if it changed.
func (u *ui) tellMarks(c Config) {
	now, todo := u.marks(c), u.todoCount()
	u.mu.Lock()
	same := maps.Equal(now, u.toldMarks) && todo == u.toldTodo
	u.toldMarks, u.toldTodo = now, todo
	u.mu.Unlock()
	if !same {
		u.tellAppState(c)
	}
}

// remake puts a new page in the place of pg, whose web process is gone: the system ends it to free
// memory while the app is in the background, and Android's web view does not come back from that by
// loading again, as others do. All of the app's pages have the one process: each comes here, one
// not shown made again only as it is shown.
func (u *ui) remake(pg *mygo.Page) {
	m := u.mainOf(pg.Window())
	if m == nil {
		return
	}
	u.mu.Lock()
	again := time.Since(m.goneAt) < time.Minute && time.Since(m.goneAt) > 2*time.Second
	m.goneAt = time.Now()
	u.mu.Unlock()
	if again {
		time.Sleep(10 * time.Second) // a page that brings it down each time: not at once
	}
	if u.nameOf(pg) == homeName {
		c, _ := loadConfig()
		u.mu.Lock()
		old, view := m.home, m.view
		u.mu.Unlock()
		home, err := u.newHome(m.win, c, view)
		if err != nil {
			appLog()("home: %v", err)
			return
		}
		u.mu.Lock()
		m.home = home
		u.mu.Unlock()
		u.railRefresh()
		u.dropPane(old)
		return
	}
	p, at := u.paneOf(pg), pg.URL()
	if p == nil {
		return
	}
	u.mu.Lock()
	address := u.shows[p.name]
	if m.panes[address] != p {
		u.mu.Unlock()
		return
	}
	delete(m.panes, address)
	delete(m.hiddenAt, address)
	if m.lastURL == nil {
		m.lastURL = map[string]string{}
	}
	m.lastURL[address] = cleanPaneURL(at, address+"/")
	shown := m.shown == address
	u.mu.Unlock()
	if shown {
		u.showServerIn(m, address, "", nil)
	}
	u.dropPane(p)
}
