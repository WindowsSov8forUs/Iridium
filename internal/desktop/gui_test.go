package desktop

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestIsServer(t *testing.T) {
	c := Config{Servers: []Server{{URL: "https://ir.kumo.ltd"}, {URL: "http://127.0.0.1:7811"}}}
	for o, want := range map[string]bool{
		"https://ir.kumo.ltd": true, "https://IR.kumo.ltd": true, "http://ir.kumo.ltd": false, "https://ir.kumo.ltd.evil.com": false,
		"http://127.0.0.1:7811": true, "http://127.0.0.1:7810": false, "mygo://localhost": false, "": false, "null": false,
	} {
		if got := isServer(c, o); got != want {
			t.Errorf("isServer(%q) = %v", o, got)
		}
	}
}

// An Iridium's page loads with the app's theme, 风味装饰, language and sidebar width (otae-c, 2026-12-07); no
// language chosen: none said, the page its own.
func TestThemedLook(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	if got := themed("https://ir.example.com/#/s/1"); got != "https://ir.example.com/?theme=auto&fun=0#/s/1" {
		t.Fatalf("none: %s", got)
	}
	saveConfig(Config{Theme: "dark", Fun: true, Lang: "en", SidebarW: 300})
	if got := themed("https://ir.example.com/?a=1"); got != "https://ir.example.com/?a=1&theme=dark&fun=1&lang=en&sw=300" {
		t.Fatalf("set: %s", got)
	}
}

// paneIn picks the shown pane in the main window (home or active server) and the matching pane
// in an away window, instead of always returning the first server added.
func TestPaneIn(t *testing.T) {
	mainW, awayW, otherW := &mygo.Window{}, &mygo.Window{}, &mygo.Window{}
	home := &pane{name: homeName, win: mainW}
	first := &pane{name: "w1", win: mainW}
	second := &pane{name: "w2", win: mainW}
	away := &pane{name: "w3", win: awayW}
	u := &ui{
		main: &mainWin{
			win:   mainW,
			home:  home,
			panes: map[string]*pane{"https://a.example": first, "https://b.example": second},
			shown: "https://b.example",
		},
		panes: []*pane{first, second, away},
	}
	if got := u.paneIn(mainW); got != second {
		t.Fatalf("shown second: got %v, want second", got)
	}
	u.main.shown = ""
	if got := u.paneIn(mainW); got != home {
		t.Fatalf("shown home: got %v, want home", got)
	}
	if got := u.paneIn(awayW); got != away {
		t.Fatalf("away window: got %v, want away", got)
	}
	if got := u.paneIn(otherW); got != nil {
		t.Fatalf("other window: got %v, want nil", got)
	}
}

func findMenuItem(items []*mygo.MenuItem, accel string) *mygo.MenuItem {
	for _, it := range items {
		if it.Accelerator == accel {
			return it
		}
		if sub := findMenuItem(it.Submenu, accel); sub != nil {
			return sub
		}
	}
	return nil
}

// Zoom menu shortcuts apply the same zoom factor to every open server pane (and home),
// regardless of which server is currently shown, and persist the updated zoom.
func TestZoomMenuAllPanes(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	home := &pane{name: homeName}
	first := &pane{name: "w1"}
	second := &pane{name: "w2"}
	away := &pane{name: "w3"}
	u := &ui{
		main: &mainWin{
			home:  home,
			panes: map[string]*pane{"https://a.example": first, "https://b.example": second},
			shown: "https://b.example",
		},
		panes: []*pane{first, second, away},
	}

	type call struct {
		pane *pane
		zoom float64
	}
	ch := make(chan call, 16)
	was := zoomPane
	zoomPane = func(p *pane, z float64) { ch <- call{p, z} }
	t.Cleanup(func() { zoomPane = was })

	menu := u.menuBar()
	trigger := func(accel string, want float64) {
		t.Helper()
		it := findMenuItem(menu.Items(), accel)
		if it == nil || it.Click == nil {
			t.Fatalf("missing menu item for %s", accel)
		}
		it.Click(it, nil)
		seen := map[*pane]float64{}
		for range 4 {
			select {
			case c := <-ch:
				seen[c.pane] = c.zoom
			case <-time.After(2 * time.Second):
				t.Fatalf("%s: timed out waiting for all panes (got %d)", accel, len(seen))
			}
		}
		for _, p := range []*pane{home, first, second, away} {
			if got := seen[p]; got != want {
				t.Fatalf("%s: pane %s zoom = %v, want %v", accel, p.name, got, want)
			}
		}
		c, err := loadConfig()
		if err != nil || c.Zoom != want {
			t.Fatalf("%s: saved zoom = %v (err %v), want %v", accel, c.Zoom, err, want)
		}
	}

	trigger("CmdOrCtrl+=", 1.1)
	trigger("CmdOrCtrl+Plus", 1.2)
	trigger("CmdOrCtrl+-", 1.1)
	trigger("CmdOrCtrl+0", 1.0)
}
