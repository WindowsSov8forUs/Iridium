package desktop

import (
	"path/filepath"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

func TestSettingsTargetServer(t *testing.T) {
	c := Config{
		Current: "https://b.example",
		Servers: []Server{
			{URL: "http://127.0.0.1:7810", Local: true},
			{URL: "https://a.example", LoggedIn: false},
			{URL: "https://b.example", LoggedIn: true},
			{URL: "https://c.example", LoggedIn: true},
		},
	}
	u := &ui{
		main: &mainWin{shown: "https://c.example"},
	}
	if got := u.settingsTargetServer(c, "https://b.example"); got != "https://c.example" {
		t.Fatalf("shown server should win: got %q", got)
	}
	u.main.shown = ""
	if got := u.settingsTargetServer(c, "https://c.example"); got != "https://c.example" {
		t.Fatalf("preferred server should win when main shows home: got %q", got)
	}
	if got := u.settingsTargetServer(c, ""); got != "https://b.example" {
		t.Fatalf("current server fallback: got %q", got)
	}
	c.Current = "https://a.example"
	if got := u.settingsTargetServer(c, ""); got != "http://127.0.0.1:7810" {
		t.Fatalf("railOrder fallback: got %q", got)
	}
	onlyUnauth := Config{Servers: []Server{{URL: "https://a.example", LoggedIn: false}}}
	if got := u.settingsTargetServer(onlyUnauth, ""); got != "" {
		t.Fatalf("unauthenticated servers should return empty: got %q", got)
	}
}

func TestHelloIncludesAppSettingsState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("IR_APP_CONFIG", filepath.Join(home, "app.json"))
	c := Config{
		Theme:        "dark",
		HideLocal:    true,
		HideDock:     true,
		DoNotDisturb: true,
		Zoom:         1.2,
		Shortcuts:    Shortcuts{Global: "Ctrl+Space", Digits: "alt"},
		Servers: []Server{
			{URL: "http://127.0.0.1:7810", Local: true},
			{
				URL: "https://beta.example", Title: "Beta", LoggedIn: true, Name: "kumo",
				AlwaysAllow: true, ApprovalReminder: "badge", MentionReminder: "silent",
				Computer: "devbox",
			},
		},
	}
	u := &ui{}
	h := u.hello(c, "https://beta.example")
	if h["hideLocal"] != true || h["hideDock"] != true || h["dnd"] != true || h["zoom"] != 1.2 {
		t.Fatalf("missing desktop settings fields in hello: %+v", h)
	}
	sc, ok := h["shortcuts"].(Shortcuts)
	if !ok || sc.Global != "Ctrl+Space" || sc.Digits != "alt" {
		t.Fatalf("shortcuts in hello: %#v", h["shortcuts"])
	}
	servers := h["servers"].([]map[string]any)
	if len(servers) != 2 {
		t.Fatalf("servers len = %d", len(servers))
	}
	beta := servers[1]
	if beta["title"] != "Beta" || beta["alwaysAllow"] != true || beta["approvalReminder"] != "badge" || beta["mentionReminder"] != "silent" || beta["computer"] != "devbox" {
		t.Fatalf("server fields in hello: %+v", beta)
	}
}

func TestHubStateAndMenuShortcuts(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	c := Config{
		Theme: "light",
		Lang:  "zh",
		Servers: []Server{
			{URL: "https://beta.example", Title: "Beta", LoggedIn: true},
		},
	}
	u := &ui{
		side: sideState{sides: map[string]sideAt{
			"https://beta.example": {
				Up:   true,
				Side: api.Side{Favs: []api.SideRow{{ID: "f1", Title: "Pinned"}}},
			},
		}},
	}
	st := u.hubState(c, "favorites")
	if st["tab"] != "favorites" || st["theme"] != "light" {
		t.Fatalf("hubState header: %+v", st)
	}
	srvs := st["servers"].([]sideServer)
	if len(srvs) != 1 || srvs[0].Side == nil || len(srvs[0].Side.Favs) != 1 || srvs[0].Side.Favs[0].ID != "f1" {
		t.Fatalf("hubState servers: %+v", srvs)
	}

	menu := u.menuBar()
	if findMenuItem(menu.Items(), "CmdOrCtrl+,") == nil {
		t.Fatal("missing CmdOrCtrl+, menu entry for App Settings")
	}
	if findMenuItem(menu.Items(), "CmdOrCtrl+Shift+I") == nil {
		t.Fatal("missing CmdOrCtrl+Shift+I menu entry for standalone Hub")
	}
}
