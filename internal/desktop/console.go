package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/computer/join"
	"github.com/kumoSleeping/iridium/internal/macright"
	"github.com/kumoSleeping/iridium/internal/version"
)

// ConsoleProcSample mirrors procmon.Sample for #console telemetry.
type ConsoleProcSample struct {
	At           int64   `json:"at"`
	CPUPercent   float64 `json:"cpuPercent"`
	MemBytes     uint64  `json:"memBytes"`
	ReadBPS      uint64  `json:"readBps"`
	WriteBPS     uint64  `json:"writeBps"`
	PhysReadBPS  uint64  `json:"physReadBps,omitempty"`
	PhysWriteBPS uint64  `json:"physWriteBps,omitempty"`
	Procs        int     `json:"procs"`
}

// ConsoleProcTarget mirrors procmon.TargetSnapshot.
type ConsoleProcTarget struct {
	ID        string              `json:"id"`
	Name      string              `json:"name"`
	Kind      string              `json:"kind"`
	State     string              `json:"state"`
	AutoStart bool                `json:"autoStart,omitempty"`
	Restart   string              `json:"restart,omitempty"`
	Cron      string              `json:"cron,omitempty"`
	Latest    ConsoleProcSample   `json:"latest"`
	History   []ConsoleProcSample `json:"history"`
}

// ConsoleProcSnapshot mirrors procmon.Snapshot.
type ConsoleProcSnapshot struct {
	At      int64               `json:"at"`
	Total   ConsoleProcSample   `json:"total"`
	History []ConsoleProcSample `json:"history"`
	Targets []ConsoleProcTarget `json:"targets"`
}

type ConsoleShellMod struct {
	On       bool     `json:"on"`
	Exec     bool     `json:"exec"`
	AllRoots bool     `json:"allRoots"`
	Roots    []string `json:"roots"`
}

type ConsoleICUMod struct {
	On           bool            `json:"on"`
	ActiveWindow string          `json:"activeWindow,omitempty"`
	Captures     []api.CUCapture `json:"captures,omitempty"`
	// Rights are macOS's, each had or not; none elsewhere.
	Rights []ConsoleRight `json:"rights,omitempty"`
}

type ConsoleRight struct {
	Key  macright.Key `json:"key"`
	Name string       `json:"name"` // as System Settings calls it
	OK   bool         `json:"ok"`
}

type ConsoleAgentMod struct {
	On bool `json:"on"`
}

type ConsoleWebMod struct {
	On        bool   `json:"on"`
	Running   bool   `json:"running"`
	Addr      string `json:"addr,omitempty"`
	PublicURL string `json:"publicUrl,omitempty"`
}

type ConsoleMods struct {
	Shell ConsoleShellMod `json:"shell"`
	ICU   ConsoleICUMod   `json:"icu"`
	Agent ConsoleAgentMod `json:"agent"`
	Web   ConsoleWebMod   `json:"web"`
}

type ConsoleShortcuts struct {
	Global   string `json:"global,omitempty"`
	Previous string `json:"previous"`
	Next     string `json:"next"`
	Digits   string `json:"digits"`
}

type ConsoleUpdate struct {
	Available  string `json:"available,omitempty"`
	Updating   bool   `json:"updating,omitempty"`
	Pct        *int   `json:"pct,omitempty"`
	Error      string `json:"error,omitempty"`
	Notice     string `json:"notice,omitempty"`
	CanRestart bool   `json:"canRestart,omitempty"`
	Beta       *bool  `json:"beta,omitempty"`
}

type ConsolePrefs struct {
	Theme        string           `json:"theme"`
	Fun          bool             `json:"fun"`
	Lang         string           `json:"lang"`
	Tint         string           `json:"tint"`
	RailTint     string           `json:"railTint"`
	FaceRim      string           `json:"faceRim"`
	Zoom         float64          `json:"zoom"`
	RailAt       string           `json:"railAt"`
	RailTilt     string           `json:"railTilt"`
	DND          bool             `json:"dnd"`
	HideDock     bool             `json:"hideDock"`
	MenuBarIcon  bool             `json:"menuBarIcon"`
	MenuBarBadge string           `json:"menuBarBadge"`
	Shortcuts    ConsoleShortcuts `json:"shortcuts"`
	Update       ConsoleUpdate    `json:"update"`
}

type ConsolePeer struct {
	URL              string   `json:"url"`
	Name             string   `json:"name"`
	Title            string   `json:"title,omitempty"`
	Host             string   `json:"host,omitempty"`
	Face             string   `json:"face,omitempty"`
	RTT              int      `json:"rtt,omitempty"`
	Online           bool     `json:"online,omitempty"`
	LoggedIn         bool     `json:"loggedIn,omitempty"`
	UserName         string   `json:"userName,omitempty"`
	UserAvatar       string   `json:"userAvatar,omitempty"`
	Computer         string   `json:"computer,omitempty"`
	NameNote         string   `json:"nameNote,omitempty"`
	AlwaysAllow      bool     `json:"alwaysAllow,omitempty"`
	Roots            []string `json:"roots"`
	ApprovalReminder string   `json:"approvalReminder,omitempty"`
	MentionReminder  string   `json:"mentionReminder,omitempty"`
	// Given: this computer is given to it, by its parts that are on (Shell, ICU, Agent).
	Given bool `json:"given,omitempty"`
	// Standby: 0-privilege keepalive connection is active without Shell/ICU/Agent granted.
	Standby bool `json:"standby,omitempty"`
	Shell   bool `json:"shell"`
	Exec  bool `json:"exec"`
	ICU   bool `json:"icu"`
	Agent bool `json:"agent"`
}

// ConsoleState is the payload pushed to mygo://localhost (#console).
type ConsoleState struct {
	Host      string               `json:"host"`
	Version   string               `json:"version"`
	OS        string               `json:"os,omitempty"`
	RuntimeUp bool                 `json:"runtimeUp"`
	Theme     string               `json:"theme,omitempty"`
	Lang      string               `json:"lang,omitempty"`
	Mod       ConsoleMods          `json:"mod"`
	Peers     []ConsolePeer        `json:"peers"`
	Proc      *ConsoleProcSnapshot `json:"proc,omitempty"`
	Prefs     *ConsolePrefs        `json:"prefs,omitempty"`
	// Notices: may the app show notifications ("on", "off")? "": the system does not say.
	Notices string `json:"notices,omitempty"`
}

// consoleMem holds transient console UI state and the procmon telemetry provider.
// Module and per-peer toggles are persisted directly in app.json (Config) so the runtime
// service and future starts follow them identically.
type consoleMem struct {
	mu          sync.Mutex
	rosters     map[string]RosterPlace // 权限配置's cards, by address (members.go)
	rosterSeq   int
	asks        []rosterAsk // rows waiting to be written, in order
	granting    bool        // one of them is
	rereading   bool        // rosterReread's read goes on
	node        nodeState
	noticeText  string
	noticeUntil time.Time
	procFn      func() *ConsoleProcSnapshot
}

func localAddrHost(c Config) string {
	if l := c.local(); l != nil {
		if u, err := url.Parse(l.URL); err == nil && u.Host != "" {
			return u.Host
		}
	}
	return "127.0.0.1:7810"
}

func deriveShellSummary(c Config) (execOn, allRoots bool, roots []string) {
	execOn = true
	allRoots = true
	roots = []string{}
	all := !slices.ContainsFunc(c.Servers, Server.given)
	for _, s := range c.Servers {
		if s.Local || !all && !s.given() {
			continue
		}
		if s.NoShell {
			execOn = false
		}
		if len(s.Roots) > 0 {
			allRoots = false
			for _, r := range s.Roots {
				if !slices.Contains(roots, r) {
					roots = append(roots, r)
				}
			}
		}
	}
	return execOn, allRoots, roots
}

// joined: this computer is connected to the Iridium at address.
func (r Record) joined(address string) bool {
	return r.Links[address].Up || strings.HasPrefix(r.Joins[address], "已连接") || strings.HasPrefix(r.Joins[address], "可访问")
}

// consoleState builds the current ConsoleState for #console (pre-injected on open and pushed on updates).
func (u *ui) consoleState(c Config) ConsoleState {
	u.console.mu.Lock()
	publicURL := u.console.node.PublicURL
	procFn := u.console.procFn
	notice := ""
	if time.Now().Before(u.console.noticeUntil) {
		notice = u.console.noticeText
	}
	u.console.mu.Unlock()

	u.mu.Lock()
	notes := maps.Clone(u.nameNote)
	u.mu.Unlock()

	rec, running := RuntimeRecord()
	execOn, allRoots, roots := deriveShellSummary(c)
	caps := queryAllCaptures(context.Background())
	icuWin := ""
	if len(caps.Active) > 0 {
		icuWin = cmp.Or(caps.Active[0].Target, say("运行中"))
	} else if running && rec.ICUState == "running" {
		icuWin = rec.ICUTarget
	}

	mod := ConsoleMods{
		Shell: ConsoleShellMod{
			On:       !c.ShellModOff,
			Exec:     execOn,
			AllRoots: allRoots,
			Roots:    roots,
		},
		ICU: ConsoleICUMod{
			On:           c.icuEnabled(),
			ActiveWindow: icuWin,
			Captures:     caps.Active,
			Rights:       consoleRights(),
		},
		Agent: ConsoleAgentMod{
			On: c.linkWanted(),
		},
		Web: ConsoleWebMod{
			On:        c.serverOn(),
			Running:   c.serverOn() && u.localStatus() == localRunning,
			Addr:      localAddrHost(c),
			PublicURL: publicURL,
		},
	}

	peers := make([]ConsolePeer, 0, len(c.Servers))
	for _, s := range c.Servers {
		if s.Local {
			continue
		}
		link := rec.Links[s.URL]
		online := rec.joined(s.URL)
		rtt := int(link.RTT)
		if !online {
			rtt = 0
		}
		peerRoots := s.Roots
		if peerRoots == nil {
			peerRoots = []string{}
		} else {
			peerRoots = slices.Clone(peerRoots)
		}
		peers = append(peers, ConsolePeer{
			URL:              s.URL,
			Name:             s.label(),
			Title:            s.Title,
			Host:             hostOf(s.URL),
			Face:             s.Face,
			RTT:              rtt,
			Online:           online,
			LoggedIn:         s.LoggedIn,
			UserName:         s.Name,
			UserAvatar:       s.Avatar,
			Computer:         s.computerName(),
			NameNote:         notes[s.URL],
			AlwaysAllow:      s.AlwaysAllow,
			Roots:            peerRoots,
			ApprovalReminder: cmp.Or(s.ApprovalReminder, "notification"),
			MentionReminder:  cmp.Or(s.MentionReminder, "notification"),
			Given:            s.given(),
			Standby:          s.Standby && s.LoggedIn && !s.given(),
			Shell:            !s.Off && !c.ShellModOff,
			Exec:             !s.NoShell,
			ICU:              c.icuEnabled() && s.CU,
			Agent:            c.AgentOn && s.Link,
		})
	}

	var proc *ConsoleProcSnapshot
	if procFn != nil {
		proc = procFn()
	}

	theme := c.Theme
	if theme != "dark" && theme != "light" {
		theme = "auto"
	}
	sc := c.Shortcuts.effective()
	upd := ConsoleUpdate{CanRestart: !isPhone}
	if version.Tagged() {
		beta := c.betaOn()
		upd.Beta = &beta
	}
	if u.upd != nil {
		v := u.upd.view()
		switch v.Phase {
		case "ready":
			upd.Available = version.Short(v.Version)
		case "downloading":
			pct := v.Pct
			upd.Pct = &pct
		case "applying":
			upd.Updating = true
			if v.Pct >= 0 {
				pct := v.Pct
				upd.Pct = &pct
			}
		case "failed":
			upd.Error = v.Error
		default:
			upd.Notice = notice
		}
	} else if notice != "" {
		upd.Notice = notice
	}

	prefs := &ConsolePrefs{
		Theme:        theme,
		Fun:          c.Fun,
		Lang:         c.Lang,
		Tint:         c.Tint,
		RailTint:     c.railTint(),
		FaceRim:      c.FaceRim,
		Zoom:         zoomOf(c),
		RailAt:       c.railAt(),
		RailTilt:     c.railTilt(),
		DND:          c.DoNotDisturb,
		HideDock:     c.HideDock,
		MenuBarIcon:  !c.HideMenuBarIcon,
		MenuBarBadge: cmp.Or(c.MenuBarBadge, "number"),
		Shortcuts: ConsoleShortcuts{
			Global:   sc.Global,
			Previous: sc.Previous,
			Next:     sc.Next,
			Digits:   sc.Digits,
		},
		Update: upd,
	}

	notices := ""
	if ok, there := u.notices.allowed(); there {
		notices = map[bool]string{true: "on", false: "off"}[ok]
	}

	return ConsoleState{
		Host:      join.MachineName(),
		Version:   version.Short(version.Version),
		OS:        runtime.GOOS,
		RuntimeUp: running,
		Theme:     theme,
		Lang:      c.Lang,
		Mod:       mod,
		Peers:     peers,
		Proc:      proc,
		Prefs:     prefs,
		Notices:   notices,
	}
}

func (u *ui) pushConsole(p *mygo.Page, c Config) {
	if p == nil {
		return
	}
	reply(p, map[string]any{
		"console": u.consoleState(c),
		"theme":   c.Theme,
		"lang":    c.Lang,
	})
}

func (u *ui) pushAllConsoles(c Config) {
	for _, hp := range u.openConsolePages() {
		if p := hp.page(); p != nil {
			u.pushConsole(p, c)
		}
	}
}

func (u *ui) setConsoleUpdateNotice(text string, d time.Duration) {
	u.console.mu.Lock()
	u.console.noticeText = text
	u.console.noticeUntil = time.Now().Add(d)
	u.console.mu.Unlock()
}

// consoleAction handles ir:console:* messages from mygo://localhost/#console.
func (u *ui) consoleAction(p *mygo.Page, arg string) {
	sub, body, _ := strings.Cut(arg, ":")
	switch sub {
	case "hello":
		c, _ := loadConfig()
		u.pushConsole(p, c)
		reply(p, map[string]any{"roster": u.rosterView()})
		u.tellChrome(p)
		go u.rosterRefresh()
	case "right":
		u.giveRight(macright.Key(body))
	case "pickfolder":
		go u.consolePickFolder(p)
	case "mod":
		go u.consoleSetMod(p, body)
	case "every":
		go u.consoleEvery(body)
	case "give":
		go u.consoleGive(p, body)
	case "roster":
		go u.rosterRefresh()
	case "grant":
		u.rosterGrant(p, body)
	case "people":
		go u.rosterPeople(body)
	case "public":
		go u.openPublic()
	case "proc":
		go u.consoleProc(p, body)
	case "cu-stop":
		go u.consoleCUStop(p, body)
	}
}

func (u *ui) consolePickFolder(p *mygo.Page) {
	dir, err := pickFolder(say("选择开放给远端的文件夹"))
	if err != nil || dir == "" {
		return
	}
	if c2, err := updateConfig(func(cfg *Config) {
		for i := range cfg.Servers {
			if !cfg.Servers[i].Local {
				if !slices.Contains(cfg.Servers[i].Roots, dir) {
					cfg.Servers[i].Roots = append(cfg.Servers[i].Roots, dir)
				}
			}
		}
	}); err == nil {
		u.joins.Sync(c2)
		u.pushConsole(p, c2)
		return
	}
	c, _ := loadConfig()
	u.pushConsole(p, c)
}

// consoleSetMod changes one of the parts (setModule), or how far 终端与文件 goes: held by Link, all
// of it; by Computer Use, command lines.
func (u *ui) consoleSetMod(p *mygo.Page, body string) {
	var req struct {
		Mod      string   `json:"mod"`
		On       *bool    `json:"on"`
		Exec     *bool    `json:"exec"`
		AllRoots *bool    `json:"allRoots"`
		Roots    []string `json:"roots"`
	}
	if json.Unmarshal([]byte(body), &req) != nil {
		return
	}
	c, _ := loadConfig()
	switch req.Mod {
	case modShell, modICU, modLink:
		c2, err := updateConfig(func(cfg *Config) {
			if req.On != nil {
				cfg.setModule(req.Mod, *req.On)
			}
			if req.Mod != modShell {
				return
			}
			held := cfg.heldBy(modShell)
			for i := range cfg.Servers {
				s := &cfg.Servers[i]
				if s.Local {
					continue
				}
				if req.Exec != nil && held == "" {
					s.NoShell = !*req.Exec
				}
				if held == "Link" {
					continue
				}
				if req.AllRoots != nil && *req.AllRoots {
					s.Roots = nil
				} else if req.Roots != nil {
					s.Roots = slices.Clone(req.Roots)
				}
			}
		})
		if err != nil {
			break
		}
		u.joins.Sync(c2)
		c = c2
		go u.rosterRefresh()
	case "web":
		if req.On == nil {
			return
		}
		if *req.On {
			if err := SetServer(true); err == nil {
				if c2, _ := loadConfig(); c2.local() != nil {
					if st, _ := u.here.get(); st != localRunning {
						u.here.set(localStarting, nil)
					}
					go u.startLocal(c2.local().URL, appLog())
				}
			}
		} else {
			mode := "off"
			if c.linkWanted() {
				mode = "link"
			}
			if err := SetServerMode(mode); err == nil {
				if l := c.local(); l != nil {
					u.leave(l.URL)
				}
			}
		}
		c, _ = loadConfig()
	default:
		return
	}
	u.redraw()
	u.tellAppState(c)
}

// consoleEvery sets what the page has once for every Iridium of the rail: this computer's name,
// 以后都允许 (allowed here first), how a request and a mention are told.
func (u *ui) consoleEvery(body string) {
	var req struct {
		Computer    *string `json:"computer"`
		AlwaysAllow *bool   `json:"alwaysAllow"`
		Approval    string  `json:"approval"`
		Mention     string  `json:"mention"`
	}
	if json.Unmarshal([]byte(body), &req) != nil {
		return
	}
	c, _ := loadConfig()
	if req.Computer != nil {
		for _, s := range c.Servers {
			if !s.Local {
				b, _ := json.Marshal(map[string]string{"url": s.URL, "name": *req.Computer})
				u.renameComputer(string(b))
			}
		}
		return
	}
	if req.AlwaysAllow != nil && *req.AlwaysAllow {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		ok := u.confirm(ctx, say("以后自动允许所有服务器的全部请求"))
		cancel()
		if !ok {
			u.tellAppState(c)
			return
		}
	}
	c, err := updateConfig(func(c *Config) {
		for i := range c.Servers {
			s := &c.Servers[i]
			if s.Local {
				continue
			}
			if req.AlwaysAllow != nil {
				s.AlwaysAllow = *req.AlwaysAllow
			}
			if slices.Contains([]string{"notification", "badge", "silent"}, req.Approval) {
				s.ApprovalReminder = req.Approval
			}
			if slices.Contains([]string{"notification", "badge", "silent"}, req.Mention) {
				s.MentionReminder = req.Mention
			}
		}
	})
	if err != nil {
		return
	}
	u.everySideAlerts(c)
	u.redraw()
	u.tellAppState(c)
}

// consoleGive gives this computer to an Iridium of the rail, by the parts that are on, or takes
// it back.
func (u *ui) consoleGive(p *mygo.Page, body string) {
	var req struct {
		URL string `json:"url"`
		On  bool   `json:"on"`
	}
	if json.Unmarshal([]byte(body), &req) != nil {
		return
	}
	c, err := updateConfig(func(c *Config) {
		if s := c.server(req.URL); s != nil && !s.Local {
			if req.On {
				c.give(s)
			} else {
				s.takeBack()
			}
		}
	})
	if err != nil {
		return
	}
	u.joins.Sync(c)
	u.redraw()
	u.tellAppState(c)
	u.rosterRefresh()
}

func (u *ui) consoleCUStop(p *mygo.Page, body string) {
	var req api.CUCaptureStop
	if json.Unmarshal([]byte(body), &req) != nil {
		return
	}
	stopCaptures(context.Background(), req)
	c, _ := loadConfig()
	u.pushConsole(p, c)
	u.redraw()
}
