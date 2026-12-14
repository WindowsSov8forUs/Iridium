package desktop

import (
	_ "embed"
	"encoding/json"
	"runtime"
	"sync"

	"github.com/egoist/mygo"
)

//go:embed shortcuts.js
var keyHandler string

func railKeys(c Config) string {
	b, _ := json.Marshal(c.Shortcuts.effective())
	return ";(" + keyHandler + ")(" + string(b) + ");"
}

// Shortcuts are local to this installation. Empty step/digit preferences use the defaults.
type Shortcuts struct {
	Global   string `json:"global,omitempty"`
	Previous string `json:"previous,omitempty"`
	Next     string `json:"next,omitempty"`
	Digits   string `json:"digits,omitempty"`
}

func (k Shortcuts) effective() Shortcuts {
	if k.Previous == "" {
		k.Previous = "Ctrl+Shift+Tab"
	}
	if k.Next == "" {
		k.Next = "Ctrl+Tab"
	}
	if k.Digits == "" {
		k.Digits = "primary"
	}
	return k
}

var shortcutLock sync.Mutex

func (u *ui) setShortcut(p *mygo.Page, arg string) {
	shortcutLock.Lock()
	defer shortcutLock.Unlock()
	var req struct{ Key, Value string }
	if json.Unmarshal([]byte(arg), &req) != nil || len(req.Value) > 96 {
		return
	}
	c, _ := loadConfig()
	old := c.Shortcuts.effective()
	next := old
	switch req.Key {
	case "global":
		next.Global = req.Value
	case "previous":
		next.Previous = req.Value
	case "next":
		next.Next = req.Value
	case "digits":
		if req.Value != "off" && req.Value != "primary" && req.Value != "alt" {
			return
		}
		next.Digits = req.Value
	default:
		return
	}
	next = next.effective()
	used := map[string]bool{}
	if next.Digits != "off" {
		mod := "Ctrl"
		if runtime.GOOS == "darwin" {
			mod = "Cmd"
		}
		if next.Digits == "alt" {
			mod = "Alt"
		}
		for _, n := range "123456789" {
			used[mod+"+"+string(n)] = true
		}
	}
	for _, key := range []string{next.Previous, next.Next, next.Global} {
		if key == "" {
			continue
		}
		if used[key] {
			reply(p, map[string]bool{"shortcutError": true})
			return
		}
		used[key] = true
	}
	if next.Global != old.Global && next.Global != "" {
		if err := mygo.GlobalShortcut.Register(next.Global, func() { go u.show() }); err != nil {
			reply(p, map[string]bool{"shortcutError": true})
			return
		}
	}
	updated, err := updateConfig(func(c *Config) { c.Shortcuts = next })
	if err != nil {
		if next.Global != old.Global && next.Global != "" {
			mygo.GlobalShortcut.Unregister(next.Global)
		}
		reply(p, map[string]bool{"shortcutError": true})
		return
	}
	if next.Global != old.Global && old.Global != "" {
		mygo.GlobalShortcut.Unregister(old.Global)
	}
	if next.Digits != old.Digits || next.Previous != old.Previous || next.Next != old.Next {
		mygo.App.SetMenu(u.menuBar())
	}
	for _, page := range u.everyPage(nil) {
		reply(page, map[string]any{"shortcuts": next})
	}
	u.tellAppState(updated)
}

func (u *ui) reminders(p *mygo.Page, arg string) {
	var req struct{ URL, Kind, Value string }
	if json.Unmarshal([]byte(arg), &req) != nil {
		return
	}
	c, err := updateConfig(func(c *Config) {
		s := c.server(req.URL)
		if s == nil {
			return
		}
		switch req.Kind {
		case "approval":
			if req.Value == "popup" || req.Value == "badge" || req.Value == "silent" {
				s.ApprovalReminder = req.Value
			}
		case "mention":
			if req.Value == "notification" || req.Value == "badge" || req.Value == "silent" {
				s.MentionReminder = req.Value
			}
		}
	})
	if err == nil {
		u.applyReminderPolicy(c)
		u.railRefresh()
		u.drawMenu(c)
		u.tellAppState(c)
	}
}

func (u *ui) setDND(on bool) {
	c, err := updateConfig(func(c *Config) { c.DoNotDisturb = on })
	if err == nil {
		u.applyReminderPolicy(c)
		u.drawMenu(c)
	}
}

func (u *ui) watchDock(w *mygo.Window) {
	if runtime.GOOS != "darwin" {
		return
	}
	w.OnShow(func() { mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular) })
	w.OnHide(func() { go u.syncDock() })
	w.OnClosed(func() { go u.syncDock() })
}

func (u *ui) syncDock() {
	if runtime.GOOS != "darwin" {
		return
	}
	c, _ := loadConfig()
	policy := mygo.ActivationPolicyRegular
	if c.HideDock {
		u.mu.Lock()
		ws := append([]*mygo.Window{}, u.wins...)
		u.mu.Unlock()
		policy = mygo.ActivationPolicyAccessory
		for _, win := range ws {
			if !win.IsDestroyed() && win.IsVisible() {
				policy = mygo.ActivationPolicyRegular
				break
			}
		}
	}
	mygo.App.SetActivationPolicy(policy)
}
