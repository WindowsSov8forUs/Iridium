package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	mui "github.com/egoist/mygo/ui"
)

// railTester draws m's rail of items alone, 400 by 600.
func railTester(m *mainWin, u *ui, items ...railItem) *mui.Tester {
	r := &railState{items: items, pal: railDay, zoom: 1}
	return mui.NewTester(func(c *mui.Context) {
		mui.Row(c).Fill().Children(func() { m.railView(c, u, r, false) })
	}, 400, 600)
}

// An icon dragged out of the rail and let go outside the window opens another window on it
// (kumo #185); let go inside, on nothing, nothing opens.
func TestRailTearOut(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	var torn []string
	m := &mainWin{panes: map[string]*pane{}, torn: func(a string, _ mui.Point) { torn = append(torn, a) }}
	u := &ui{}
	tt := railTester(m, u,
		railItem{url: "https://a.example", label: "a", letter: "A", loggedIn: true},
		railItem{url: "https://b.example", label: "b", letter: "B", loggedIn: true})
	tt.Frame()
	a, ok := tt.Find("a")
	if !ok {
		t.Fatalf("no icon: %v", tt.Texts())
	}
	drag := func(x, y float32) {
		tt.Press(a.X+10, a.Y+10)
		tt.Move(a.X+30, a.Y+30)
		tt.Move(x, y)
		tt.Release(x, y)
		tt.Frame()
		tt.Frame()
	}
	drag(300, 500) // inside, on nothing
	if len(torn) != 0 {
		t.Fatalf("let go inside: %v", torn)
	}
	drag(600, 200) // past the right edge
	if !slices.Equal(torn, []string{"https://a.example"}) {
		t.Fatalf("let go outside: %v", torn)
	}
}

// A press that activates the window can still be dragging when the page asks
// for focus. Keep the release on the rail even when the pointer has left it.
func TestRailDragOnActivation(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	var torn []string
	m := &mainWin{torn: func(a string, _ mui.Point) { torn = append(torn, a) }}
	m.draw.rail = &railState{pal: railDay, zoom: 1, items: []railItem{
		{url: "https://a.example", label: "a", letter: "A", loggedIn: true},
		{url: "https://b.example", label: "b", letter: "B", loggedIn: true},
	}}
	u := &ui{}
	tt := mui.NewTester(func(c *mui.Context) { m.drawIn(c, u) }, 400, 600)
	tt.SetFocused(false)
	tt.SetFocused(true)
	a, ok := tt.Find("a")
	if !ok {
		t.Fatalf("no icon: %v", tt.Texts())
	}
	tt.Press(a.X+10, a.Y+10)
	m.focusPage = true
	tt.Frame()
	if !m.focusPage {
		t.Fatal("page took focus before the press became a drag")
	}
	tt.Move(500, 200)
	if !m.focusPage {
		t.Fatal("page took focus while dragging outside the rail")
	}
	tt.Release(500, 200)
	if m.focusPage || !slices.Equal(torn, []string{"https://a.example"}) {
		t.Fatalf("after release: focus pending %v, torn %v", m.focusPage, torn)
	}
}

// The rail where the app's setting has it (kumo #185, #303): down the left (the default) or along
// the top, its Iridiums in a row there; one kept at the right (no more) is at the left.
func TestRailAt(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	if got := (Config{}).railAt(); got != "left" {
		t.Fatalf("default: %s", got)
	}
	if got := (Config{RailAt: "sideways"}).railAt(); got != "left" {
		t.Fatalf("unknown: %s", got)
	}
	path := filepath.Join(t.TempDir(), "app.json")
	t.Setenv("IR_APP_CONFIG", path)
	if err := os.WriteFile(path, []byte(`{"servers":[],"railAt":"right"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, _ := loadConfig(); c.RailAt != "" || c.railAt() != "left" {
		t.Fatalf("right of before: %q", c.RailAt)
	}
	u := &ui{}
	for _, at := range []string{"left", "top"} {
		m := &mainWin{panes: map[string]*pane{}}
		m.draw = mainDraw{rail: &railState{at: at, pal: railDay, zoom: 1, items: []railItem{
			{url: "https://a.example", label: "a", letter: "A", loggedIn: true},
			{url: "https://b.example", label: "b", letter: "B", loggedIn: true}}}}
		tt := mui.NewTester(func(c *mui.Context) { m.drawIn(c, u) }, 800, 600)
		tt.Frame()
		a, okA := tt.Find("a")
		b, okB := tt.Find("b")
		if !okA || !okB {
			t.Fatalf("%s: %v", at, tt.Texts())
		}
		switch at {
		case "left":
			if b.Y <= a.Y {
				t.Fatalf("left: %+v %+v", a, b)
			}
		case "top":
			if b.X <= a.X {
				t.Fatalf("top: %+v %+v", a, b)
			}
		}
	}
}

// Where a window's keys are (kumo #185): as the system has them, a Mac's at its top left in the
// portrait layout too (kumo #427); the rail hidden, its key at the top left; at the top and hidden
// in the portrait layout, that key and close alone.
func TestChromeFor(t *testing.T) {
	type c = winChrome
	for _, x := range []struct {
		goos, at         string
		hidden, portrait bool
		want             winChrome
	}{
		{"darwin", "left", false, false, c{Lights: 3}},
		{"darwin", "left", false, true, c{Lights: 3}},
		{"darwin", "top", false, false, c{Lights: 3}},
		{"darwin", "top", false, true, c{Lights: 3}},
		{"darwin", "left", true, false, c{Lights: 3, OverPage: true, Expand: true}},
		{"darwin", "left", true, true, c{Lights: 3, OverPage: true, Expand: true}},
		{"darwin", "top", true, false, c{Lights: 3, OverPage: true, Expand: true}},
		{"darwin", "top", true, true, c{Lights: 1, OverPage: true, Expand: true}},
		{"windows", "left", false, false, c{Keys: "right"}},
		{"windows", "left", false, true, c{Keys: "right"}},
		{"windows", "top", false, true, c{Keys: "right"}},
		{"linux", "left", true, true, c{Keys: "right", Expand: true}},
		{"linux", "top", true, false, c{Keys: "right", Expand: true}},
		{"linux", "top", true, true, c{Keys: "close", Expand: true}},
		{"android", "left", true, true, c{}},
	} {
		if got := chromeFor(x.goos, x.at, x.hidden, x.portrait); got != x.want {
			t.Errorf("%s rail %s hidden %v portrait %v: %+v, want %+v", x.goos, x.at, x.hidden, x.portrait, got, x.want)
		}
	}
}

// The rail hidden, its icons are gone and a key stands there to bring it back.
func TestRailHidden(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	draw := func(hidden bool) *mui.Tester {
		m := &mainWin{panes: map[string]*pane{}}
		m.draw = mainDraw{zoom: 1, rail: &railState{at: "left", hidden: hidden, pal: railDay, zoom: 1,
			items: []railItem{{url: "https://a.example", label: "a", letter: "A", loggedIn: true}}}}
		tt := mui.NewTester(func(c *mui.Context) { m.drawIn(c, &ui{}) }, 1000, 700)
		tt.Frame()
		return tt
	}
	for _, hidden := range []bool{false, true} {
		tt := draw(hidden)
		_, icon := tt.Find("a")
		_, key := tt.Find(say("展开服务器栏"))
		if icon == hidden || key != hidden {
			t.Fatalf("hidden %v: its icons %v, the key %v", hidden, icon, key)
		}
	}
}

// The windows with a rail left open are kept, each its own frame and the Iridium it shows, and
// opened again at the next start; not as the app quits (its windows closing then), nor as the
// last is closed. The one frame of before is the first window's.
func TestKeepWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.json")
	t.Setenv("IR_APP_CONFIG", path)
	old := `{"servers":[{"url":"https://a.example"}],"current":"https://a.example","frame":{"X":10,"Y":20,"W":900,"H":700}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ := loadConfig()
	if want := []WinPlace{{Frame: Frame{X: 10, Y: 20, W: 900, H: 700}, Server: "https://a.example"}}; !slices.Equal(c.Windows, want) || c.Frame != (Frame{}) {
		t.Fatalf("from before: %+v %+v", c.Windows, c.Frame)
	}
	one := &mainWin{frame: Frame{X: 1, Y: 2, W: 800, H: 600}, shown: "https://a.example"}
	two := &mainWin{frame: Frame{X: 300, Y: 40, W: 500, H: 900}, shown: "https://b.example"}
	u := &ui{mains: []*mainWin{one, two}}
	u.keepWindows()
	c, _ = loadConfig()
	if want := []WinPlace{{Frame: one.frame, Server: one.shown}, {Frame: two.frame, Server: two.shown}}; !slices.Equal(c.Windows, want) {
		t.Fatalf("kept: %+v", c.Windows)
	}
	b, _ := os.ReadFile(path)
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil || top["frame"] != nil {
		t.Fatalf("the frame of before kept: %s", b)
	}
	// Quitting: the windows closing are not taken out.
	u.quitting, u.mains = true, []*mainWin{one}
	u.keepWindows()
	if c, _ = loadConfig(); len(c.Windows) != 2 {
		t.Fatalf("quitting: %+v", c.Windows)
	}
	// The last closed: kept as it was.
	u.quitting, u.mains = false, nil
	u.keepWindows()
	if c, _ = loadConfig(); len(c.Windows) != 2 {
		t.Fatalf("last closed: %+v", c.Windows)
	}
	// One closed of two: the other alone.
	u.mains = []*mainWin{two}
	u.keepWindows()
	if c, _ = loadConfig(); len(c.Windows) != 1 || c.Windows[0].Server != "https://b.example" {
		t.Fatalf("one closed: %+v", c.Windows)
	}
	if (Frame{W: 100, H: 100}).or(defaultFrame) != defaultFrame || (Frame{W: 900, H: 700}).or(defaultFrame) != (Frame{W: 900, H: 700}) {
		t.Fatal("or")
	}
}

// The portrait layout is the pages' (web/src/ui.tsx PHONE): read from there, the rule here
// agrees at its edges; the query changed in its form fails here, to be changed with it.
func TestPortraitIsPhone(t *testing.T) {
	b, err := os.ReadFile("../../web/src/ui.tsx")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`export const PHONE = "\(max-width: (\d+)px\), \(max-width: (\d+)px\) and \(max-aspect-ratio: (\d+)/(\d+)\)";`).FindStringSubmatch(string(b))
	if m == nil {
		t.Fatal("web/src/ui.tsx PHONE is not the query portrait() follows: change both")
	}
	n := func(i int) float32 { v, _ := strconv.Atoi(m[i]); return float32(v) }
	narrow, mid, rw, rh := n(1), n(2), n(3), n(4)
	for _, x := range []struct {
		w, h float32
		want bool
	}{
		{narrow, 10, true}, {narrow + 1, 10, false},
		{mid, mid * rh / rw, true}, {mid, mid*rh/rw - 1, false},
		{mid + 1, 10000, false}, {narrow + 1, 10000, true},
	} {
		if got := portrait(x.w, x.h); got != x.want {
			t.Errorf("%v×%v: portrait %v, PHONE says %v", x.w, x.h, got, x.want)
		}
	}
}

// Two starts in a row open the windows kept in their order, each where it was and on its own
// Iridium, the one used last in front; what is kept after is what was kept before.
func TestRestoreWindowsTwice(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	kept := []WinPlace{
		{Frame: Frame{X: 10, Y: 20, W: 900, H: 700}, Server: "https://a.example"},
		{Frame: Frame{X: 400, Y: 60, W: 600, H: 800}, Server: "https://b.example"},
		{Frame: Frame{X: 50, Y: 500, W: 1000, H: 600}, Server: "https://c.example"},
	}
	if err := saveConfig(Config{RailMixed: true, Current: "https://a.example", Windows: kept, FrontWindow: 1}); err != nil {
		t.Fatal(err)
	}
	for start := range 2 {
		u := &ui{}
		open := func(f Frame) *mainWin {
			m := &mainWin{frame: f}
			u.mu.Lock()
			u.mains, u.main = append(u.mains, m), m // as newMain: the one made last in front
			u.mu.Unlock()
			return m
		}
		show := func(m *mainWin, address string) {
			u.mu.Lock()
			m.shown = address
			u.mu.Unlock()
		}
		c, _ := loadConfig()
		u.restoreWindows(c, open, show)
		if u.main != u.mains[1] {
			t.Fatalf("start %d: in front %+v", start, u.main)
		}
		u.keepWindows()
		c, _ = loadConfig()
		if !slices.Equal(c.Windows, kept) || c.FrontWindow != 1 {
			t.Fatalf("start %d: kept %+v front %d", start, c.Windows, c.FrontWindow)
		}
	}
}

// The rail has a key for the app's update once one is ready, which restarts the app on it; none while
// it is up to date.
func TestRailUpdateKey(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	restarted := make(chan struct{}, 1)
	u := &ui{upd: &selfUpdate{disk: "v1.3.0", relaunch: func() { restarted <- struct{}{} }}}
	draw := func(upd updView) *mui.Tester {
		m := &mainWin{panes: map[string]*pane{}}
		r := &railState{at: "left", upd: upd, pal: railDay, zoom: 1, items: []railItem{
			{url: "https://a.example", label: "a", letter: "A", loggedIn: true},
		}}
		tt := mui.NewTester(func(c *mui.Context) {
			mui.Row(c).Fill().Children(func() { m.railView(c, u, r, false) })
		}, 600, 600)
		tt.Frame()
		return tt
	}
	key := say("重启以更新到 v1.3.0")
	if _, ok := draw(updView{}).Find(key); ok {
		t.Fatal("a key for an update while up to date")
	}
	if err := draw(updView{Phase: "ready", Version: "v1.3.0"}).Click(key); err != nil {
		t.Fatal(err)
	}
	select {
	case <-restarted:
	case <-time.After(10 * time.Second):
		t.Fatal("pressed, not restarted")
	}
}

func TestConsoleBackTarget(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	c := Config{
		Current: "https://cur.example",
		Servers: []Server{
			{URL: "http://127.0.0.1:7810", Local: true},
			{URL: "https://prev.example", LoggedIn: true},
			{URL: "https://cur.example", LoggedIn: true},
			{URL: "https://out.example", LoggedIn: false},
		},
	}
	if err := saveConfig(c); err != nil {
		t.Fatal(err)
	}
	u := &ui{}
	if got := u.consoleBackTarget(c, "https://prev.example"); got != "https://prev.example" {
		t.Fatalf("valid prev: got %q", got)
	}
	if got := u.consoleBackTarget(c, "https://out.example"); got != "https://cur.example" {
		t.Fatalf("logged-out prev falls back to current: got %q", got)
	}
	if got := u.consoleBackTarget(c, ""); got != "https://cur.example" {
		t.Fatalf("empty prev falls back to current: got %q", got)
	}
	c.Current = "https://out.example"
	if err := saveConfig(c); err != nil {
		t.Fatal(err)
	}
	if got := u.consoleBackTarget(c, "https://gone.example"); got != "http://127.0.0.1:7810" {
		t.Fatalf("fallback to first valid server: got %q", got)
	}
	u.here.set("未运行", ErrDatabaseNewer)
	if got := u.consoleBackTarget(c, "http://127.0.0.1:7810"); got != "https://prev.example" {
		t.Fatalf("database-newer local must be skipped: got %q", got)
	}
	onlyLocal := Config{Current: "http://127.0.0.1:7810", Servers: []Server{{URL: "http://127.0.0.1:7810", Local: true}}}
	if got := u.consoleBackTarget(onlyLocal, "http://127.0.0.1:7810"); got != "" {
		t.Fatalf("only dead local server should return empty: got %q", got)
	}
}
