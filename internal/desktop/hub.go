package desktop

import (
	"encoding/json"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo"
)

// Standalone mixed Inbox & Favorites window (/#hub): renders all servers' Inbox (needs, done,
// running, pending requests) and Favorites in one dedicated app window fed directly from the
// desktop background "side" detection streams. Server web pages receive zero cross-server
// favorites or inbox injection.

const hubName = "hub"

// hubState builds the payload sent to the standalone Inbox & Favorites window.
func (u *ui) hubState(c Config, tab string) map[string]any {
	theme := c.Theme
	if theme != "dark" && theme != "light" {
		theme = "auto"
	}
	st := map[string]any{
		"os":      runtime.GOOS,
		"theme":   theme,
		"lang":    c.Lang,
		"servers": u.sidePayload(c, u.railOrder(c)),
	}
	if tab != "" {
		st["tab"] = tab
	}
	return st
}

// hubOpen reports whether the standalone Hub window is currently open.
func (u *ui) hubOpen() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.hub != nil && u.hub.win != nil
}

// hubPage returns the standalone Hub window's page if open, else nil.
func (u *ui) hubPage() *mygo.Page {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.hub == nil || u.hub.view.Load() == nil {
		return nil
	}
	return u.hub.page()
}

// hubRefresh pushes the latest multi-server side snapshot to the standalone Hub window if open.
func (u *ui) hubRefresh() {
	p := u.hubPage()
	if p == nil {
		return
	}
	u.hubMu.Lock()
	if u.hubDue {
		u.hubMu.Unlock()
		return
	}
	u.hubDue = true
	u.hubMu.Unlock()
	time.AfterFunc(120*time.Millisecond, func() {
		u.hubMu.Lock()
		u.hubDue = false
		u.hubMu.Unlock()
		p := u.hubPage()
		if p == nil {
			return
		}
		c, _ := loadConfig()
		reply(p, u.hubState(c, ""))
	})
}

// openHub opens (or focuses) the standalone Inbox & Favorites window.
// tab may be "inbox", "favorites", or "" (keep current tab).
func (u *ui) openHub(tab string) {
	u.mu.Lock()
	h := u.hub
	u.mu.Unlock()
	if h != nil && h.win != nil {
		if p := h.view.Load(); p != nil {
			c, _ := loadConfig()
			reply(p.Page(), u.hubState(c, tab))
		}
		h.win.Show()
		h.win.Focus()
		if v := h.view.Load(); v != nil {
			v.Focus()
		}
		return
	}
	c, _ := loadConfig()
	p := &pane{name: hubName}
	opts := bare(mygo.WindowOptions{
		Title: say("收件箱与收藏"), Width: 420, Height: 680, MinWidth: 320, MinHeight: 420,
		Content: p.content(),
	})
	if runtime.GOOS != "darwin" {
		opts.AutoHideMenuBar = true
	}
	if f := c.HubFrame; f.W >= 320 && f.H >= 420 {
		opts.Width, opts.Height, opts.X, opts.Y = f.W, f.H, f.X, f.Y
	}
	if !onScreen(mygo.Rectangle{X: opts.X, Y: opts.Y, Width: opts.Width, Height: opts.Height}) {
		opts.X, opts.Y = 0, 0
		if wa := mygo.Screen.PrimaryDisplay().WorkArea; wa.Width > 0 {
			opts.Width, opts.Height = min(opts.Width, wa.Width), min(opts.Height, wa.Height)
		}
	}
	w := mygo.NewWindow(opts)
	if runtime.GOOS != "darwin" && len(u.icon) > 0 {
		_ = w.SetIcon(u.icon)
	}
	p.win = w
	hash := "hub"
	if tab != "" {
		hash = "hub:" + tab
	}
	v, err := w.NewWebView(mygo.WebViewOptions{
		URL:             themed("/#" + hash),
		BackgroundColor: paperOf(c),
		Page:            pageOptions("", "", c.Zoom),
	})
	if err != nil {
		appLog()("hub window: %v", err)
		w.Close()
		return
	}
	p.view.Store(v)
	guard(v.Page(), "")
	u.named(v.Page(), hubName)
	u.mu.Lock()
	u.hub = p
	u.wins = append(u.wins, w)
	u.win = w
	u.mu.Unlock()
	w.Invalidate()
	u.watchDock(w)
	w.OnFocus(func() {
		if v := p.view.Load(); v != nil {
			v.Focus()
		}
		u.mu.Lock()
		if slices.Contains(u.wins, w) {
			u.win = w
		}
		u.mu.Unlock()
	})
	w.OnClosed(func() {
		u.mu.Lock()
		if u.hub == p {
			u.hub = nil
		}
		delete(u.names, v.Page())
		u.wins = slices.DeleteFunc(u.wins, func(x *mygo.Window) bool { return x == w })
		if u.win == w {
			u.win = nil
			if n := len(u.wins); n > 0 {
				u.win = u.wins[n-1]
			}
		}
		u.mu.Unlock()
		u.railRefresh()
	})
	u.keepFrame(w, func(f Frame) { _, _ = updateConfig(func(c *Config) { c.HubFrame = f }) })
	followMax(w, func() []*mygo.Page {
		if v := p.view.Load(); v != nil {
			return []*mygo.Page{v.Page()}
		}
		return nil
	})
	u.railRefresh()
	w.Show()
	w.Focus()
	v.Focus()
}

// hubAsk handles actions sent from the standalone Inbox & Favorites window (ir:hub:<json>).
func (u *ui) hubAsk(p *mygo.Page, raw string) {
	var a struct {
		Op     string   `json:"op"`
		Server string   `json:"server"`
		ID     string   `json:"id"`
		IDs    []string `json:"ids"`
		Items  []struct {
			Server string `json:"server"`
			ID     string `json:"id"`
		} `json:"items"`
	}
	if json.Unmarshal([]byte(raw), &a) != nil {
		return
	}
	if a.Op == "hello" {
		c, _ := loadConfig()
		reply(p, u.hubState(c, ""))
		return
	}
	if a.Op == "read-all" {
		go func() {
			c, _ := loadConfig()
			for _, it := range a.Items {
				if it.Server != "" && it.ID != "" && c.server(it.Server) != nil {
					u.markChannelRead(it.Server, it.ID)
				}
			}
		}()
		return
	}
	c, _ := loadConfig()
	if a.Server == "" || c.server(a.Server) == nil {
		return
	}
	switch a.Op {
	case "open":
		if a.ID != "" {
			go u.openRow(a.Server, a.ID, "")
		}
	case "away":
		if a.ID != "" {
			go u.openAwayAt(a.Server, chatLink(a.Server, a.ID))
		}
	case "show":
		go u.showServer(a.Server, "")
	case "requests":
		go u.openServerSettings(a.Server, "requests", "")
	case "read":
		if a.ID != "" {
			go u.markChannelRead(a.Server, a.ID)
		}
	case "done":
		if a.ID != "" {
			go u.markChannelDone(a.Server, a.ID)
		}
	case "drop":
		if a.ID != "" {
			go u.favEdit(a.Server, func(have []string) []string {
				out := []string{}
				for _, id := range have {
					if id != a.ID {
						out = append(out, id)
					}
				}
				return out
			})
		}
	case "order":
		if len(a.IDs) > 0 {
			go u.favEdit(a.Server, func(have []string) []string { return favReorder(have, a.IDs) })
		}
	}
}
