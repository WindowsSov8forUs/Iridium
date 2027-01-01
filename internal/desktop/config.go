package desktop

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/version"
)

// Server is an Iridium the app knows: its page in the window when it is the one shown, this
// computer joined to it while it is on.
type Server struct {
	URL string `json:"url"`
	// Local: this computer's own Iridium (local.go), never joined: it is this computer.
	Local bool `json:"local,omitempty"`
	Off   bool `json:"off,omitempty"` // not joined (still shown when chosen)
	// What it may do here (docs/exec.md): no command lines; only these folders ("": all);
	// CU: allow Computer Use over this lightweight join; Link: offer local Agents via headless Link.
	NoShell bool     `json:"noShell,omitempty"`
	CU      bool     `json:"cu,omitempty"`
	Link    bool     `json:"link,omitempty"`
	Roots   []string `json:"roots,omitempty"`
	// Standby: keep a 0-privilege keepalive connection while LoggedIn so this computer appears
	// in the server's Link list and can receive local-confirmed capability requests. StandbyOff
	// records explicit disconnect/removal so future logins do not silently reconnect.
	Standby    bool `json:"standby,omitempty"`
	// KeepAlive: entered 0-privilege standby after disabling files via the web UI on a paired server
	// (distinct from Standby so pre-upgrade signed-out servers with Standby=true, LoggedIn=false stay off).
	KeepAlive  bool `json:"keepAlive,omitempty"`
	StandbyOff bool `json:"standbyOff,omitempty"`
	// LoggedIn: the window was logged in to it (its cookie there); till its page says otherwise,
	// it is opened at once, not the app's login page.
	LoggedIn bool `json:"loggedIn,omitempty"`
	// Who the window is there (its page tells, irapp.ts), for the app's own page: name, face (a
	// data: URL).
	Name   string `json:"name,omitempty"`
	Avatar string `json:"avatar,omitempty"`
	// Title: the name it goes by in this app (kumo, 2026-11-22: one person, several Iridiums, a
	// window each), given at the top left of its page; its windows' titles, the picker's row, the
	// tray's. The app's alone: the Iridium knows nothing of it. "": its address.
	Title string `json:"title,omitempty"`
	// Face: the Iridium's own (GET /v1/internal/face, a data: URL), what stands for it in the list.
	Face string `json:"face,omitempty"`
	// Proxy: this computer's iridium is fetched through this Iridium when it follows its release
	// (ir join --proxy), not from GitHub.
	Proxy bool `json:"proxy,omitempty"`
	// AlwaysAllow: what this Iridium asks for here is allowed, not asked (the panel's 以后都允许).
	AlwaysAllow bool `json:"alwaysAllow,omitempty"`
	// Computer: this computer's name at this Iridium, what it pairs by (kumo, 2026-12-06: one name
	// each, taken there or not); "": the host name (join.MachineName). Not Name, who the window
	// is there.
	Computer string `json:"computer,omitempty"`
	// Code: a join code of this Iridium, to come in by (the line its page gave, or its page in
	// the app's window, logged in): used once, then gone from here. Card: with no code, it pairs
	// by a card a person there allows (an agent here asked to join it).
	Code string `json:"code,omitempty"`
	Card bool   `json:"card,omitempty"`
	// Ask: the application of one with no login there (connectask.go).
	Ask *ConnectAsk `json:"ask,omitempty"`
	// Asked: when a join to it was last asked for (Join, Rejoin; Unix ms): one that stopped
	// (declined, its name refused) is tried again for it, the rest unchanged.
	Asked int64 `json:"asked,omitempty"`
	// Local desktop reminder policies for this server:
	// ApprovalReminder, MentionReminder: "" / "notification" (the system's notification and the
	// badge), "badge", "silent"
	ApprovalReminder string `json:"approvalReminder,omitempty"`
	MentionReminder  string `json:"mentionReminder,omitempty"`
}

// Config is the app's own, kept on this computer: what it joins and how. What an Iridium may do
// here is said here, never by the Iridium (docs/app.md "安全").
type Config struct {
	Servers []Server `json:"servers"`
	Current string   `json:"current,omitempty"` // the one in the window
	// Name: this computer's one name everywhere, before each Iridium had its own (Server.Computer):
	// read once into each of them (loadConfig), then gone.
	Name string `json:"name,omitempty"`

	Theme string `json:"theme,omitempty"` // "dark" or "light", as the Iridium's page last was
	// Fun and Lang: 风味装饰 and the language, the app's alone as the theme is, every Iridium's
	// page in it the same (otae-c, 2026-12-07); Lang "": each page its own (the browser's).
	Fun  bool   `json:"fun,omitempty"`
	Lang string `json:"lang,omitempty"`
	// Tint: 颜色 (web/src/tint.ts), the pages' dock key, grip and line, the app's as Fun is: "ink"
	// 黑白, "wave" 流动, a tag's colour; "": never chosen, each page its own.
	Tint string `json:"tint,omitempty"`
	// FaceRim: 头像框 (web/src/frame.ts, kumo #507), the rim round the Iridium shown in the rail: ""
	// the theme's (white by day, black at night), else a tag's colour (railFrame).
	FaceRim string `json:"faceRim,omitempty"`
	// RailTint: 侧栏 (web/src/railtint.ts, kumo #564), the rail's own ground, apart from 颜色 so
	// that every look of before can be had again: "ink" 黑白, as it was (light by day, dark at night),
	// "" or "wave" 流动 (railTint), a tag's colour (tint.go railGround).
	RailTint string `json:"railTint,omitempty"`
	Beta     *bool  `json:"beta,omitempty"` // nil follows the running build until the user chooses a channel
	// SidebarW: the pages' sidebar width, the app's alone (otae-c, 2026-12-07: it was each
	// Iridium's, and changed as one switched); 0: each page its own.
	SidebarW int `json:"sidebarW,omitempty"`
	// LoginItemGone: the login item a former 登录时打开 left was taken away (dropLoginItem).
	LoginItemGone bool    `json:"loginItemGone,omitempty"`
	Zoom          float64 `json:"zoom,omitempty"` // the window's, as last set (⌘= ⌘- ⌘0); 0: 1
	// Frame: the one window's place and size, before Windows: read once into its first.
	Frame Frame `json:"frame,omitzero"`
	// Windows: the windows with a rail as last left open (kumo #185), in the order they were made:
	// each one's place and size and the Iridium it showed, opened again at the next start.
	Windows []WinPlace `json:"windows,omitempty"`
	// FrontWindow: which of Windows was used last, in front at the next start.
	FrontWindow int   `json:"frontWindow,omitempty"`
	HubFrame    Frame `json:"hubFrame,omitzero"` // the standalone inbox/favorites window's place and size
	// Imported records addresses already handled for legacy --join flags.
	// Later starts must respect the user's current grants.
	Imported []string `json:"imported,omitempty"`
	// NoServer: no full web Iridium of this computer's own (ir server off, ir start --no-server).
	NoServer     bool     `json:"noServer,omitempty"`
	ServerMode   string   `json:"serverMode,omitempty"` // "", "off", "link", "full"
	ShellModOff  bool     `json:"shellModOff,omitempty"`
	ICUOn        *bool    `json:"icuOn,omitempty"`
	AgentOn      bool     `json:"agentOn,omitempty"`
	// PickedAgents: the kinds a Link offered, before each member's row said it (access.harness):
	// read once (migratePicked), then gone.
	PickedAgents []string `json:"pickedAgents,omitempty"`
	DoNotDisturb    bool      `json:"doNotDisturb,omitempty"`
	HideDock        bool      `json:"hideDock,omitempty"`
	HideMenuBarIcon bool      `json:"hideMenuBarIcon,omitempty"`
	MenuBarBadge    string    `json:"menuBarBadge,omitempty"` // "" / "number", "dot", or "off"
	RailTilt        string    `json:"railTilt,omitempty"`     // left, straight, right (default)
	RailAt          string    `json:"railAt,omitempty"`       // where the rail is: left (""), top
	RailHidden      bool      `json:"railHidden,omitempty"`   // the rail put away, a key at the window's top left to bring it back
	HubPinned       bool      `json:"hubPinned,omitempty"`
	Shortcuts       Shortcuts `json:"shortcuts,omitzero"`
	// RailMixed: the rail is the list in its order, this computer's where it was added or dragged
	// to (kumo, 2026-12-15). A file from before had the rail put it first whatever the list said:
	// read once, it is moved there (migrateRail), as it was seen.
	RailMixed         bool `json:"railMixed,omitempty"`
	JoinGrantsChecked bool `json:"joinGrantsChecked,omitempty"`
}

func (c Config) betaOn() bool {
	if c.Beta != nil {
		return *c.Beta
	}
	return version.IsBeta(version.Version)
}

var cfgMu sync.Mutex

// configPath is the app's file: in the user's config directory, or IR_APP_CONFIG (tests).
func configPath() (string, error) {
	if p := os.Getenv("IR_APP_CONFIG"); p != "" {
		return p, nil
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "Iridium", "app.json"), nil
}

func loadConfig() (Config, error) {
	var c Config
	p, err := configPath()
	if err != nil {
		return c, err
	}
	b, err := readAppFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		c.RailMixed = true
		c.JoinGrantsChecked = true
		setRailTintCache(c.railTint())
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	c.migrateName()
	c.migrateRail()
	c.migrateJoinGrants()
	c.migrateFrame()
	c.migratePicked()
	c.migrateReminders()
	if c.RailAt == "right" { // no rail at the right (kumo #303): at the left
		c.RailAt = ""
	}
	setRailTintCache(c.railTint())
	return c, nil
}

// Versions without the executor saved pages without their join permissions.
// A retained pairing alone cannot authorize shell or file access. Check once:
// a later explicit grant with unrestricted access also omits noShell and roots.
func (c *Config) migrateJoinGrants() {
	if c.JoinGrantsChecked {
		return
	}
	for i := range c.Servers {
		s := &c.Servers[i]
		if s.Local || s.Off || s.NoShell || len(s.Roots) != 0 || s.Asked != 0 || slices.Contains(c.Imported, s.URL) {
			continue
		}
		s.Off = true
		// The same versions dropped Imported. A service's old --join
		// must not undo this decision on its next start.
		c.Imported = append(c.Imported, s.URL)
	}
	c.JoinGrantsChecked = true
}

// migrateFrame makes the one frame of before the first window's; the next save leaves it out.
func (c *Config) migrateFrame() {
	if len(c.Windows) == 0 && c.Frame.W > 0 {
		c.Windows = []WinPlace{{Frame: c.Frame, Server: c.Current}}
	}
	c.Frame = Frame{}
}

// migratePicked: a Link with no kind picked offered nothing: off; else what each member may use is
// its own row's, and the list is gone.
func (c *Config) migratePicked() {
	if c.PickedAgents != nil && len(c.PickedAgents) == 0 {
		c.AgentOn = false
	}
	c.PickedAgents = nil
}

// migrateReminders: requests popped up in a window of the app's own before; the system's
// notifications tell of them.
func (c *Config) migrateReminders() {
	for i := range c.Servers {
		if c.Servers[i].ApprovalReminder == "popup" {
			c.Servers[i].ApprovalReminder = ""
		}
	}
}

// WinPlace is a window with a rail as it was left: where, how large, showing which Iridium ("":
// the app's own page).
type WinPlace struct {
	Frame  Frame  `json:"frame,omitzero"`
	Server string `json:"server,omitempty"`
}

// migrateRail puts this computer's Iridium first in a list from before RailMixed, where the rail
// showed it; the next save keeps it so, and from then on the list's order is the rail's.
func (c *Config) migrateRail() {
	if c.RailMixed {
		return
	}
	c.RailMixed = true
	if i := slices.IndexFunc(c.Servers, func(s Server) bool { return s.Local }); i > 0 {
		l := c.Servers[i]
		c.Servers = slices.Insert(slices.Delete(c.Servers, i, i+1), 0, l)
	}
}

// migrateName gives the one name of before (Name) to each Iridium that has none of its own; the
// next save leaves it out.
func (c *Config) migrateName() {
	if c.Name == "" {
		return
	}
	for i := range c.Servers {
		if !c.Servers[i].Local && c.Servers[i].Computer == "" {
			c.Servers[i].Computer = c.Name
		}
	}
	c.Name = ""
}

// computerName is this computer's name at s: its own, else the host name.
func (s Server) computerName() string { return cmp.Or(s.Computer, machineName()) }

func saveConfig(c Config) error {
	p, err := configPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := replaceAppFile(tmp, p); err != nil {
		return err
	}
	setRailTintCache(c.railTint())
	return nil
}

// update changes the config on disk under its lock.
func updateConfig(f func(*Config)) (Config, error) {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	c, err := loadConfig()
	if err != nil {
		return c, err
	}
	f(&c)
	return c, saveConfig(c)
}

// exists: has the app's file been written yet? Not: the app's first start.
func configExists() bool {
	p, err := configPath()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

// setLocal has this computer's Iridium at address in the list, after the others when it is new
// (the rail is the list's order: the one added first is first); shown says it is the one in the
// window. An address it had before (its public address turned on or off) is replaced in place.
func (c *Config) setLocal(address string, shown bool) {
	if l := c.local(); l != nil {
		if c.Current == l.URL {
			c.Current = address
		}
		l.URL = address
		// Another entry at that address would be the same one twice: 移除 on either took both.
		c.Servers = slices.DeleteFunc(c.Servers, func(s Server) bool { return !s.Local && s.URL == address })
	} else {
		c.Servers = append(slices.DeleteFunc(c.Servers, func(s Server) bool { return s.URL == address }), Server{URL: address, Local: true})
	}
	if shown {
		c.Current = address
	}
}

// local is this computer's own Iridium in the list; nil: not there.
func (c *Config) local() *Server {
	for i := range c.Servers {
		if c.Servers[i].Local {
			return &c.Servers[i]
		}
	}
	return nil
}

// add puts address in the list (once), not joined, and makes it the one shown.
func (c *Config) add(address string) {
	if !slices.ContainsFunc(c.Servers, func(s Server) bool { return s.URL == address }) {
		// Shown, not joined: joining is its own switch (kumo, 2026-11-22: only looking at others
		// runs nothing here).
		s := Server{URL: address, Off: true}
		// Set once for them all (应用设置 通知).
		if i := slices.IndexFunc(c.Servers, func(s Server) bool { return !s.Local }); i >= 0 {
			s.ApprovalReminder, s.MentionReminder = c.Servers[i].ApprovalReminder, c.Servers[i].MentionReminder
		}
		c.Servers = append(c.Servers, s)
	}
	c.Current = address
}

// current is the address shown in the window: the chosen one, else the first.
func (c *Config) current() string {
	if c.Current != "" && slices.ContainsFunc(c.Servers, func(s Server) bool { return s.URL == c.Current }) {
		return c.Current
	}
	if len(c.Servers) > 0 {
		return c.Servers[0].URL
	}
	return ""
}

// normalize is an address as join takes it.
func normalize(s string) (string, error) { return join.Address(s) }

// label is s as the app's lists say it: its name here, else its address.
func (s Server) label() string {
	if s.Title != "" {
		return s.Title
	}
	return hostOf(s.URL)
}

func (c *Config) remove(address string) {
	c.Servers = slices.DeleteFunc(c.Servers, func(s Server) bool { return s.URL == address })
	if c.Current == address {
		c.Current = ""
	}
}

// server is address's entry, for changing in place; nil: not in the list.
func (c *Config) server(address string) *Server {
	for i := range c.Servers {
		if c.Servers[i].URL == address {
			return &c.Servers[i]
		}
	}
	return nil
}

// Frame is a window's place and size.
type Frame struct {
	X, Y, W, H int
}

// defaultFrame is a window's first size, in the middle of the main screen.
var defaultFrame = Frame{W: 1260, H: 800}

// or is f, or d where f is too small for a window with a rail.
func (f Frame) or(d Frame) Frame {
	if f.W < 420 || f.H < 480 {
		return d
	}
	return f
}
