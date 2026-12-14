package desktop

import (
	"net/url"
	"sync/atomic"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
)

// Windows on Iridiums are the app's own (kumo, otae-c, 2026-11-26: several Iridiums in one
// window, a rail of them at its left as Discord's; docs/app.md "一个窗口多台服务器"): a window
// of native UI (mygo's Content) showing the page of one of its panes, each an Iridium's page in
// a web view (mygo.WebView). A pane not shown keeps its page: its connections, where it was
// scrolled, what was typed in it. Window things (focus, close, its frame, maximised) are the
// window's; page things (replies, reload, ⌘W, downloads) the pane's page's.
//
// Step one: one pane a window, the window as it was.

// pane is an Iridium's page in a window.
type pane struct {
	name string                       // w1, w2…: its Iridium is u.shows[name]
	win  *mygo.Window                 // the window it is in
	view atomic.Pointer[mygo.WebView] // its page, once made
	// loading: its page not drawn yet (made, not "painted"): the main window covers it (cover).
	loading atomic.Bool
	// stuck: loading still after loadPatience: the cover offers 重试 (retry). loads counts its
	// loads, each one's patience its own.
	stuck atomic.Bool
	loads atomic.Int64
}

func (p *pane) page() *mygo.Page { return p.view.Load().Page() }

// content is the window's UI: the pane's page, the whole of it.
func (p *pane) content() mygo.Content {
	return mui.View(func(c *mui.Context) {
		if v := p.view.Load(); v != nil { // none in a frame drawn before it is made
			mui.WebView(c, v).Fill()
		}
	})
}

// paneIn is the pane window w currently shows: the main window's shown Iridium (or its home),
// else an away window's pane; nil: none.
func (u *ui) paneIn(w *mygo.Window) *pane {
	if w == nil {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if m := u.main; m != nil && m.win == w {
		if m.shown != "" {
			return m.panes[m.shown]
		}
		return m.home
	}
	if u.hub != nil && u.hub.win == w {
		return u.hub
	}
	for _, p := range u.panes {
		if p.win == w {
			return p
		}
	}
	return nil
}

// pageIn is the page window w shows: its shown pane's, else w's own (ask); nil: none.
func (u *ui) pageIn(w *mygo.Window) *mygo.Page {
	if w == nil {
		return nil
	}
	if p := u.paneIn(w); p != nil {
		if v := p.view.Load(); v != nil {
			return v.Page()
		}
		return nil
	}
	return w.Page()
}

// everyPane is every open pane, the main window's home first.
func (u *ui) everyPane() []*pane {
	u.mu.Lock()
	defer u.mu.Unlock()
	var ps []*pane
	if u.main != nil && u.main.home != nil {
		ps = append(ps, u.main.home)
	}
	if u.hub != nil {
		ps = append(ps, u.hub)
	}
	ps = append(ps, u.panes...)
	return ps
}

// paneOn is the pane on address (u.shows); nil: none. u.mu held.
func (u *ui) paneOn(address string) *pane {
	for _, p := range u.panes {
		if u.shows[p.name] == address {
			return p
		}
	}
	return nil
}

// toServerPages gives m to every page of server; false: none open.
func (u *ui) toServerPages(server string, m map[string]any) bool {
	u.mu.Lock()
	var ps []*mygo.Page
	for _, p := range u.panes {
		if u.shows[p.name] == server {
			ps = append(ps, p.page())
		}
	}
	u.mu.Unlock()
	for _, p := range ps {
		reply(p, m)
	}
	return len(ps) > 0
}

// openOutOfSight makes server's page in the main window without showing it.
func (u *ui) openOutOfSight(server string) {
	c, _ := loadConfig()
	if s := c.server(server); s == nil || !(s.LoggedIn || s.Local && loopback(s.URL)) {
		return
	}
	m := u.mainWindow()
	if m == nil {
		return
	}
	u.mu.Lock()
	have := m.panes[server] != nil
	u.mu.Unlock()
	if have || u.awayWindow(server) != nil {
		return
	}
	p := &pane{}
	if err := u.newPane(p, m.win, server, server+"/"); err != nil {
		return
	}
	u.mu.Lock()
	m.panes[server] = p
	u.mu.Unlock()
}

// chatLink is the address of a chat on server.
func chatLink(server, id string) string {
	return server + "/#/s/" + url.PathEscape(id)
}

// openAwayAt shows server at link in its window of its own, made if it has none.
func (u *ui) openAwayAt(server, link string) {
	if w := u.awayWindow(server); w != nil {
		if p := u.pageIn(w); p != nil {
			_ = p.LoadURL(themed(link))
		}
		w.Show()
		w.Focus()
		return
	}
	_, _ = updateConfig(func(c *Config) { c.setAway(server, true, Frame{}) })
	u.newWindow(server, link)
	u.leave(server)
}
