package desktop

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/kumoSleeping/iridium/internal/phone"
)

// The pages' side of the app on mygo. An Iridium's page (web/src/irapp.ts) and the app's own
// (web/src/appwin/bridge.ts) speak to the app as they did in Wails: window._wails.invoke("ir:…")
// out, "ir-app" events in. The preload keeps window._wails over mygo's bound method, so pages
// and Iridiums of any version are as they were.

// bridge is the bound service the preload calls (IRApp.Invoke).
type bridge struct {
	u         *ui
	logf      func(string, ...any)
	keys      *deviceKeyStore
	originFn  func(context.Context) string       // test seam; nil uses mygo.CallerPage(ctx).URL()
	confirmFn func(context.Context, string) bool // test seam; nil uses b.u.confirm
}

// Invoke is a page's message: the page and its window are mygo's, from the call; the origin is
// the page's own URL's. mygo has already refused pages it does not trust (the app's own, and each
// window's own Iridium: TrustedOrigins).
func (b *bridge) Invoke(ctx context.Context, msg string) {
	p := mygo.CallerPage(ctx)
	if p == nil || len(msg) > 1<<20 {
		return
	}
	b.u.message(p, msg, originOf(p.URL()), b.logf)
}

// CopyImage is the fallback for WebViews without image clipboard support.
// Only a configured server page can supply the PNG. Never fetch a URL on its behalf.
func (b *bridge) CopyImage(ctx context.Context, encoded string) error {
	p := mygo.CallerPage(ctx)
	c, err := loadConfig()
	if err != nil || p == nil || !isServer(c, originOf(p.URL())) || len(encoded) > 64<<20 {
		return fmt.Errorf("image copy unavailable")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return err
	}
	info, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || int64(info.Width)*int64(info.Height) > 64<<20 {
		return fmt.Errorf("invalid image or dimensions")
	}
	return mygo.Clipboard.WriteImage(data)
}

// Paste reads text from the OS clipboard for app-owned pages (and as a fallback on server pages).
func (b *bridge) Paste(ctx context.Context) (string, error) {
	p := mygo.CallerPage(ctx)
	if p == nil {
		return "", fmt.Errorf("no page")
	}
	return mygo.Clipboard.ReadText(), nil
}

// originOf is scheme://host[:port] of a page's URL; "": none.
func originOf(raw string) string {
	p, err := url.Parse(raw)
	if err != nil || p.Scheme == "" || p.Host == "" {
		return ""
	}
	return p.Scheme + "://" + p.Host
}

// pathOf is a URL's path alone, for the log (no query: whatever a link carries stays out of it).
func pathOf(raw string) string {
	if p, err := url.Parse(raw); err == nil {
		return p.Path
	}
	return ""
}

// railServerOf is the Iridium in the rail (this computer's unless hidden, and the others: railOrder)
// whose origin an http(s) link raw is at; "": none.
func railServerOf(c Config, raw string) string {
	if u, err := url.Parse(raw); err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	a := serverOf(c, originOf(raw))
	if s := c.server(a); s == nil || s.Local && !c.serverOn() {
		return ""
	}
	return a
}

// ownPage: is origin the app's own pages' (mygo's frontend: mygo://localhost, or on Windows
// http://mygo.localhost)?
func ownPage(origin string) bool {
	return origin == "mygo://localhost" || origin == "http://mygo.localhost" || origin == "https://mygo.localhost"
}

// shim is the preload of every window: window._wails.invoke over mygo's bound method, messages
// queued till mygo's bridge is there, and the event the pages wait for (wails:runtime-config-ready)
// once the page has loaded. Only "ir:" messages go: Wails's own (wails:drag) are mygo's CSS here
// (data-app-drag, chrome.go). A phone's replies come by an event of mygo's (told).
var shim = `(function(){
if(window._wails)return;
var q=[],c=[],on=false;
function flush(){var g=window.mygo;if(!g||!g.call)return false;if(!on){on=true;g.on("ir-app",function(d){window.dispatchEvent(new CustomEvent("ir-app",{detail:JSON.parse(d)}))})}while(q.length){g.call("IRApp.Invoke",q.shift()).catch(function(){})}while(c.length){var x=c.shift();g.call.apply(g,["IRApp."+x.m].concat(x.a)).then(x.y,x.n)}return true}
function wait(){if(!flush())setTimeout(wait,50)}
window._wails={invoke:function(m){m=String(m);if(m.indexOf("ir:")!==0)return;q.push(m);wait()}};
window._irAppCall=function(m){var a=Array.prototype.slice.call(arguments,1);return new Promise(function(y,n){c.push({m:String(m),a:a,y:y,n:n});wait()})};
function fire(){window.dispatchEvent(new Event("wails:runtime-config-ready"))}
if(document.readyState==="loading")document.addEventListener("DOMContentLoaded",fire);else fire();
})();` + css(`[data-app-drag]{--app-region:drag}`)

// wheelZoom is put in the pages on Windows: Ctrl and the wheel zoom as 设置's 缩放 does (ir:zoom,
// kept, every page), where WebView2 zoomed the one page alone, the setting not changed (kumo
// #426); a step per notch, a trackpad's small deltas summed. Taken last (the window, bubbling): a
// wheel the page took itself (defaultPrevented: a picture zoomed in its viewer, chat/zoom.tsx)
// is the page's. Not on a Mac: WKWebView zooms nothing by itself, and a pinch is Ctrl and the
// wheel there.
const wheelZoom = `(function(){var zw=0;window.addEventListener("wheel",function(e){if(!e.ctrlKey||e.metaKey||e.defaultPrevented)return;e.preventDefault();zw+=e.deltaMode?e.deltaY*40:e.deltaY;if(Math.abs(zw)<50)return;window._wails.invoke("ir:zoom:"+(zw<0?"in":"out"));zw=0},{passive:false})})();`

// css is JavaScript that puts style in the page as it starts. WebView2 runs the preload before the
// document has its <html> (WebKit after): appended to nothing it threw, and the rest of the preload
// after it never ran (QGI, 2026-11-23: on Windows no window dragged, and no page error was logged).
// So the style waits for the element there.
func css(style string) string {
	b, _ := json.Marshal(style)
	return `(function(){var s=document.createElement("style");s.textContent=` + string(b) +
		`;function put(){var p=document.head||document.documentElement;if(!p)return false;p.appendChild(s);return true}` +
		`if(!put()){var o=new MutationObserver(function(){if(put())o.disconnect()});o.observe(document,{childList:true})}})();`
}

const perPageReplyCap = 64

type pageReplyWorker struct {
	pending []string
}

// replies go to each target page on its own bounded non-blocking worker off the main thread so one
// frozen or disconnected WebView timing out on EvalContext never stalls #console, #hub, #tray, or
// other healthy server panes.
type replyQueue struct {
	mu     sync.Mutex
	pages  map[*mygo.Page]*pageReplyWorker
	evalFn func(p *mygo.Page, js string)
}

var replies replyQueue

// reply hands the page an "ir-app" event with v as its detail.
func reply(p *mygo.Page, v any) { replies.send(p, v) }

// told carries a reply's detail, as JSON, to a phone's pages (shim): MyGo runs a script in a page
// there by way of new Function, which an Iridium's Content-Security-Policy refuses.
var told = mygo.NewEvent[string]("ir-app")

func evalPageJS(p *mygo.Page, js string) {
	if isPhone {
		_ = told.EmitPage(p, js)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = p.EvalContext(ctx, js)
}

func (q *replyQueue) send(p *mygo.Page, v any) {
	if p == nil {
		return
	}
	b, _ := json.Marshal(v)
	js := string(b)
	if !isPhone {
		js = fmt.Sprintf(`window.dispatchEvent(new CustomEvent("ir-app",{detail:%s}))`, b)
	}

	q.mu.Lock()
	if q.pages == nil {
		q.pages = make(map[*mygo.Page]*pageReplyWorker)
	}
	w := q.pages[p]
	if w == nil {
		w = &pageReplyWorker{pending: []string{js}}
		q.pages[p] = w
		q.mu.Unlock()
		go q.drain(p, w)
		return
	}
	if len(w.pending) >= perPageReplyCap {
		copy(w.pending, w.pending[1:])
		w.pending[len(w.pending)-1] = js
	} else {
		w.pending = append(w.pending, js)
	}
	q.mu.Unlock()
}

func (q *replyQueue) drain(p *mygo.Page, w *pageReplyWorker) {
	for {
		q.mu.Lock()
		if len(w.pending) == 0 {
			delete(q.pages, p)
			q.mu.Unlock()
			return
		}
		js := w.pending[0]
		copy(w.pending, w.pending[1:])
		w.pending[len(w.pending)-1] = ""
		w.pending = w.pending[:len(w.pending)-1]
		eval := q.evalFn
		q.mu.Unlock()

		if eval != nil {
			eval(p, js)
		} else {
			evalPageJS(p, js)
		}
	}
}

// nameOf is a page's name (picker, ask, w1…); "": not one of the app's.
func (u *ui) nameOf(p *mygo.Page) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.names[p]
}

// named records p's name.
func (u *ui) named(p *mygo.Page, name string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.names == nil {
		u.names = map[*mygo.Page]string{}
	}
	u.names[p] = name
}

// pickFolder asks the person here for one folder, in this computer's own picker.
func pickFolder(title string) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, Directory: true, CreateDirectories: true})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// menuBar is the app's menu (see gui): on a Mac the menu bar's, elsewhere each window's, hidden.
func (u *ui) menuBar() *mygo.Menu {
	type item = mygo.MenuItem
	click := func(f func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) { f() }
	}
	// The page the keys are for: the one shown in the window a menu says, else in the one in front.
	on := func(f func(*mygo.Page)) func(*mygo.MenuItem, *mygo.Window) {
		return func(it *mygo.MenuItem, w *mygo.Window) {
			given := w != nil
			if w == nil {
				w = mygo.FocusedWindow()
			}
			p := u.pageIn(w)
			appLog()("key %s %s: page %q (given %v)", it.Label, it.Accelerator, u.nameOf(p), given)
			f(p)
		}
	}
	// ⌘W closes the page in front, the window only from its first page; ⌘R, F5 reload (chrome.go).
	closeItem := &item{Label: say("关闭"), Accelerator: "CmdOrCtrl+W", Click: on(u.closePage)}
	view := []*item{
		{Label: say("重新载入"), Accelerator: "CmdOrCtrl+R", Click: on(u.reload)},
		{Label: say("重新载入"), Accelerator: "F5", Hidden: true, Click: on(u.reload)},
		{Label: say("开发者工具"), Accelerator: "F12", Hidden: runtime.GOOS != "darwin", Click: on(devTools)},
		mygo.Separator(),
		{Label: say("放大"), Accelerator: "CmdOrCtrl+=", Click: click(func() { u.zoomAll(+1, nil) })},
		{Label: say("放大"), Accelerator: "CmdOrCtrl+Plus", Hidden: true, Click: click(func() { u.zoomAll(+1, nil) })},
		{Label: say("缩小"), Accelerator: "CmdOrCtrl+-", Click: click(func() { u.zoomAll(-1, nil) })},
		{Label: say("实际大小"), Accelerator: "CmdOrCtrl+0", Click: click(func() { u.zoomAll(0, nil) })},
	}
	// The rail's (mainwin.go): ⌘1–⌘9 (or ⌥1–⌥9 / off, per Shortcuts.Digits);
	// ⌘, 设置 (the app's). Prev/next server shortcuts are handled in pages (shortcuts.js).
	c, _ := loadConfig()
	digits := c.Shortcuts.effective().Digits
	servers := []*item{}
	if digits != "off" {
		mod := "CmdOrCtrl"
		if digits == "alt" {
			mod = "Alt"
		}
		for i := range 9 {
			servers = append(servers, &item{Label: fmt.Sprintf(say("第 %d 台"), i+1), Accelerator: fmt.Sprintf("%s+%d", mod, i+1),
				Click: click(func() { go u.railPick(i) })})
		}
	}
	if len(servers) > 0 {
		view = append(view, mygo.Separator(), &item{Label: say("服务器"), Submenu: servers})
	}
	// The rail put away or brought back (kumo #185), in every window.
	view = append(view, &item{Label: say("显示服务器栏"), Type: mygo.MenuItemCheckbox, Checked: !c.RailHidden,
		Click: click(func() { go u.setRailHidden(!railHiddenNow()) })})
	if runtime.GOOS != "darwin" {
		file := []*item{
			{Label: say("应用设置"), Accelerator: "CmdOrCtrl+,", Click: click(func() { go u.openConsole() })},
			{Label: say("检查更新…"), Click: click(func() { go u.openUpdates() })},
			{Label: say("收件箱与收藏"), Accelerator: "CmdOrCtrl+Shift+I", Click: click(func() { go u.openHub("") })},
			{Label: say("添加服务器…"), Accelerator: "CmdOrCtrl+N", Click: click(func() { go u.showHome("add") })},
			closeItem,
		}
		return mygo.NewMenu([]*item{{Label: say("文件"), Submenu: file}, {Label: say("显示"), Submenu: view}})
	}
	view = append(view, mygo.Separator(), &item{Role: mygo.RoleToggleFullScreen})
	return mygo.NewMenu([]*item{
		{Label: "Iridium", Submenu: []*item{
			{Role: mygo.RoleAbout},
			{Label: say("检查更新…"), Click: click(func() { go u.openUpdates() })}, mygo.Separator(),
			{Label: say("应用设置"), Accelerator: "CmdOrCtrl+,", Click: click(func() { go u.openConsole() })},
			{Label: say("系统授权…"), Click: click(func() { u.giveRight("") })}, mygo.Separator(),
			{Role: mygo.RoleHide}, {Role: mygo.RoleHideOthers}, {Role: mygo.RoleUnhide}, mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Label: say("文件"), Submenu: []*item{
			{Label: say("收件箱与收藏"), Accelerator: "CmdOrCtrl+Shift+I", Click: click(func() { go u.openHub("") })},
			{Label: say("添加服务器…"), Accelerator: "CmdOrCtrl+N", Click: click(func() { go u.showHome("add") })},
			closeItem,
		}},
		{Role: mygo.RoleEditMenu},
		{Label: say("显示"), Submenu: view},
		{Role: mygo.RoleWindowMenu},
	})
}

// devTools opens or closes the web inspector of p (F12).
func devTools(p *mygo.Page) {
	if p != nil {
		go p.ToggleDevTools()
	}
}

// zoomOf is the pages' zoom as kept: 1 when none was.
func zoomOf(c Config) float64 {
	if c.Zoom <= 0 {
		return 1
	}
	return c.Zoom
}

// stepZoom returns the zoom factor one step from cur (+1 larger, -1 smaller, 0 reset),
// clamped to [0.3, 3].
func stepZoom(cur float64, step int) float64 {
	if cur <= 0 {
		cur = 1
	}
	switch {
	case step > 0:
		return min(math.Round((cur+0.1)*10)/10, 3)
	case step < 0:
		return max(math.Round((cur-0.1)*10)/10, 0.3)
	default:
		return 1
	}
}

// zoomPane applies zoom factor z to p's web view; swapped in tests without native web views.
var zoomPane = func(p *pane, z float64) {
	if v := p.view.Load(); v != nil {
		v.Page().SetZoomFactor(z)
	}
}

// zoomAll makes every page of the app's larger (+1), smaller (-1) or as it was (0), from either
// the menu's keys (⌘= ⌘- ⌘0) or 设置's 缩放, kept; then done (if given).
func (u *ui) zoomAll(step int, done func()) {
	var z float64
	if _, err := updateConfig(func(c *Config) {
		z = stepZoom(zoomOf(*c), step)
		c.Zoom = z
	}); err != nil {
		z = stepZoom(1, step)
	}
	ps := u.everyPane()
	go func() {
		for _, p := range ps {
			zoomPane(p, z)
		}
		u.mu.Lock()
		hasUI := u.tray != nil || (u.main != nil && u.main.win != nil)
		u.mu.Unlock()
		if hasUI {
			u.redraw() // the rail's gear kept level with the pages' foot
		}
		if done != nil {
			done()
		}
	}()
}

// pageOptions is a window's page: the shim, and what else is put in it; trusted, besides the app's
// own pages, origin (an Iridium's window: that Iridium).
func pageOptions(origin, extra string, zoom float64) mygo.PageOptions {
	// The web inspector in every build, release ones too (mygo's production builds leave it out):
	// F12 opens it (kumo, 2026-11-26).
	pre := shim + extra
	if runtime.GOOS == "windows" {
		pre += wheelZoom
	}
	o := mygo.PageOptions{PreloadScript: pre, ZoomFactor: zoom, DevTools: mygo.DevToolsEnabled}
	if origin != "" {
		o.TrustedOrigins = []string{origin}
	}
	return o
}

// hideOnClose: w, asked to close, hides (its page keeps its state), unless the app quits.
func (u *ui) hideOnClose(w *mygo.Window) {
	w.OnClose(func(e *mygo.CloseEvent) {
		u.mu.Lock()
		quitting := u.quitting
		u.mu.Unlock()
		if quitting {
			return
		}
		e.PreventDefault()
		go w.Hide()
	})
}

// pageLog is the app's log (appLog), for what has no logf handed to it.
var pageLog = sync.OnceValue(appLog)

// activeDownloads maps each running app-fetched download, keyed by its page and random id, to
// its cancel function so a page can only cancel its own downloads (cancelDownload).
type downloadKey struct {
	page *mygo.Page
	id   string
}

var activeDownloads sync.Map // downloadKey -> context.CancelFunc

// cancelDownload stops an active download started from p; a no-op once it has ended or is unknown.
func cancelDownload(p *mygo.Page, id string) {
	if cancel, ok := activeDownloads.Load(downloadKey{p, id}); ok {
		cancel.(context.CancelFunc)()
	}
}

// downloadNotice is the payload sent to the page's toast (web/src/irapp.ts showDownload). Pct and
// Got are pointers so 0 is still sent and omitted only when unknown.
type downloadNotice struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Pct         *int   `json:"pct,omitempty"`
	Got         *int64 `json:"got,omitempty"`
	Total       int64  `json:"total,omitempty"`
	Cancellable bool   `json:"cancellable,omitempty"`
}

// guard sets up the page of a window on the Iridium at origin ("": the app's own pages):
//
//   - its title stays the window's (the Iridium's name here, retitle), not the page's <title>;
//   - a link to an Iridium in the rail shows it in the main window, its page at that link, as
//     the rail pressed does; a link to another site opens in the browser, the window staying on
//     its Iridium (Wails let the page go there, and did nothing for target=_blank: kumo, 2026-11-23);
//   - a download is saved in Downloads (one from its Iridium fetched by the app, its toast saying
//     how far and letting it be canceled: download.go), then shown in Finder or Explorer (Wails dropped them);
//   - the microphone and the camera are its own Iridium's (voice rooms), nothing else is; no
//     other page gets anything;
//   - its web process gone (killed by the system: WebKit's 8 GB a page, kumo, 2026-11-23, the
//     window white from then on, its keys dead with the page), the page is loaded again, and
//     the log says so. Not one gone again within a minute: that page does not stay up, and the
//     window is left as it is rather than loaded over and over.
func (u *ui) guard(p *mygo.Page, origin string) {
	var gone time.Time
	p.OnRenderProcessGone(func(reason string) {
		if isPhone {
			pageLog()("page %s: web process gone (%s), made again", origin, reason)
			go u.remake(p)
			return
		}
		again := time.Since(gone) < time.Minute
		gone = time.Now()
		pageLog()("page %s: web process gone (%s), reload: %v", origin, reason, !again)
		if !again {
			p.Reload()
		}
	})
	p.OnPageTitleUpdated(func(e *mygo.TitleEvent) { e.PreventDefault() })
	p.OnWillNavigate(func(e *mygo.NavigateEvent) {
		o := originOf(e.URL)
		if !e.UserInitiated || o == "" || o == origin || ownPage(o) {
			return
		}
		c, _ := loadConfig()
		if a := railServerOf(c, e.URL); a != "" {
			e.PreventDefault()
			go u.switchToAt(a, e.URL)
			return
		}
		if l, err := url.Parse(e.URL); err == nil && (l.Scheme == "http" || l.Scheme == "https") {
			e.PreventDefault()
			go func() { _ = mygo.Shell.OpenExternal(e.URL) }()
		}
	})
	// Each download in the log, its end too, and told to the page as it starts, goes and ends (its
	// toast: web/src/irapp.ts; the web view shows none, and a download went on unseen: QGI,
	// 2026-11-23). One from the window's own Iridium the app fetches itself (download.go), saying
	// how far it is and letting the page cancel it; others are the web view's. One that failed
	// goes to the system's browser, whose own download asks what the app could not.
	d := downloads{p}
	p.OnWillDownload(func(e *mygo.DownloadEvent) {
		pageLog()("download %s → %s", pathOf(e.URL), e.Path)
		name := filepath.Base(e.Path)
		if e.Path == "" {
			name = e.SuggestedName
		}
		if origin == "" || e.Path == "" || originOf(e.URL) != origin {
			d.tell(downloadNotice{ID: e.URL, Name: name, State: "start"})
			return
		}
		e.PreventDefault()
		go d.fetch(e.URL, e.Path)
	})
	p.OnDownloadDone(func(l *mygo.Download) {
		switch {
		case l.Err == nil && l.Path != "":
			d.done(l.URL, l.URL, l.Path)
		case l.Err != nil:
			d.failed(l.URL, l.URL, filepath.Base(l.Path), l.Err)
		default:
			d.tell(downloadNotice{ID: l.URL, Name: filepath.Base(l.Path), State: "gone"})
		}
	})
	if isPhone {
		// None made: MyGo's web view opens the link in the browser. Without this MyGo's Go side opens it too.
		p.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
	}
	p.SetPermissionHandler(func(r mygo.PermissionRequest) bool {
		if origin == "" || originOf(r.Origin) != origin { // Android's ends in a slash
			return false
		}
		for _, k := range r.Permissions {
			if k != mygo.PermissionMicrophone && k != mygo.PermissionCamera {
				return false
			}
		}
		return true
	})
}

// downloads are those started from page p, told to it (guard).
type downloads struct{ p *mygo.Page }

func (d downloads) tell(n downloadNotice) { reply(d.p, map[string]any{"download": n}) }

func (d downloads) failed(id, raw, name string, err error) {
	pageLog()("download %s failed: %v; in the browser instead", pathOf(raw), err)
	d.tell(downloadNotice{ID: id, Name: name, State: "failed"})
	if u, err := url.Parse(raw); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		go func() { _ = mygo.Shell.OpenExternal(raw) }()
	}
}

func (d downloads) done(id, raw, path string) {
	pageLog()("download %s done", pathOf(raw))
	d.tell(downloadNotice{ID: id, Name: filepath.Base(path), State: "done"})
	go func() {
		if isPhone { // its share sheet, beside: on many a phone that has nothing that saves
			if err := phone.Save(path); err != nil {
				pageLog()("download not in Downloads: %v", err)
			}
		}
		mygo.Shell.ShowItemInFolder(path)
	}()
}

// fetch saves raw, of p's own Iridium, at path with p's cookies (download.go).
func (d downloads) fetch(raw, path string) {
	name, id := filepath.Base(path), rand.Text()
	key := downloadKey{d.p, id}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	activeDownloads.Store(key, cancel)
	defer activeDownloads.Delete(key)
	d.tell(downloadNotice{ID: id, Name: name, State: "start", Cancellable: true})
	var cs []*http.Cookie
	if list, err := listCookies(mygo.CookieFilter{URL: raw}); err == nil {
		for _, c := range list {
			cs = append(cs, &http.Cookie{Name: c.Name, Value: c.Value})
		}
	}
	err := fetch(ctx, raw, path, cs, func(got, total int64) {
		n := downloadNotice{ID: id, Name: name, State: "progress", Got: &got, Total: total}
		if total > 0 {
			pct := int(float64(got) / float64(total) * 100)
			n.Pct = &pct
		}
		d.tell(n)
	})
	switch {
	case err == nil:
		d.done(id, raw, path)
	case ctx.Err() == context.Canceled:
		pageLog()("download %s canceled", pathOf(raw))
		d.tell(downloadNotice{ID: id, Name: name, State: "canceled"})
	default:
		d.failed(id, raw, name, err)
	}
}
