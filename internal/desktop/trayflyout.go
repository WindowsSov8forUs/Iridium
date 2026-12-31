package desktop

import (
	"cmp"
	"context"
	"fmt"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/version"
)

// The tray dashboard panel on Windows (4 sections, 320px wide):
//  1. Local server status header (Ir mark, version/update pill, start/stop toggle, public URL copy)
//  2. Todo banner card (amber badge when todoN() > 0)
//  3. Server status list (face, connection/activity status, switch)
//  4. Four-column quick action bar (Open, Add server, App Settings, Quit)
// macOS has no tray panel (clicking the menu bar item brings a window forward);
// Linux keeps the native system menu via t.SetMenu in drawMenu.

const trayPanelW = 320

type trayServerRow struct {
	url      string
	label    string
	letter   string
	face     mui.ImageSource
	local    bool
	loggedIn bool
	active   bool
	status   string
	running  bool
	asks     int
	unread   bool
}

type trayPanelState struct {
	pal         railPalette
	version     string
	update      updView
	localOn     bool
	localStatus string
	localURL    string
	dnd         bool
	todo        int
	captures    []api.CUCapture
	requests    []trayRequest
	servers     []trayServerRow
}

var trayFly struct {
	sync.Mutex
	win    *mygo.Window
	state  trayPanelState
	busy   requestKey
	failed requestKey
}

var (
	iconTrayOpen  = mui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="18" x="3" y="3" rx="2"/><path d="M9 3v18"/></svg>`))
	iconTrayQuit  = mui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 2v10"/><path d="M18.4 6.6a9 9 0 1 1-12.77.04"/></svg>`))
	iconTrayCopy  = mui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect width="14" height="14" x="8" y="8" rx="2" ry="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/></svg>`))
	iconTrayCheck = mui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.25" stroke-linecap="round" stroke-linejoin="round"><path d="M20 6 9 17l-5-5"/></svg>`))
)

// trayFlyoutOpts configures the 320px dashboard flyout anchored to the tray icon.
func trayFlyoutOpts(t *mygo.Tray, content mygo.Content) mygo.FlyoutOptions {
	return mygo.FlyoutOptions{
		Tray: t, Placement: mygo.PlacementTopEnd, Gap: 6, FitContent: true,
		MinWidth: trayPanelW, MaxWidth: trayPanelW,
		Focusable: true, Shadow: true, Hidden: true, CornerRadius: 12,
		Content: content,
	}
}

// buildTrayPanel snapshots the current app, local server, todo, and server list state for the tray dashboard.
func (u *ui) buildTrayPanel(c Config) trayPanelState {
	pal := railDay
	if railDark(c) {
		pal = railNight
	}
	st := trayPanelState{
		pal:      pal,
		version:  version.Short(version.Version),
		dnd:      c.DoNotDisturb,
		todo:     u.todoN(),
		captures: queryAllCaptures(context.Background()).Active,
		requests: u.allRequests(c),
	}
	if u.upd != nil {
		st.update = u.upd.view()
	}
	if l := c.local(); l != nil {
		st.localURL = l.URL
		st.localOn = !c.NoServer
		if c.NoServer {
			st.localStatus = "已停止"
		} else {
			st.localStatus = u.localStatus()
			if st.localStatus == "" {
				st.localStatus = localRunning
			}
		}
	} else {
		st.localStatus = "已停止"
	}

	u.mu.Lock()
	shown := ""
	if u.main != nil {
		shown = u.main.shown
	}
	lamps := map[string]railLamps{}
	for a, l := range u.lamps {
		lamps[a] = l
	}
	u.mu.Unlock()
	if shown == "" {
		shown = c.current()
	}

	sideUp := map[string]bool{}
	u.side.Lock()
	for addr, at := range u.side.sides {
		sideUp[addr] = at.Up
	}
	u.side.Unlock()

	order := u.railOrder(c)
	for _, addr := range order {
		s := c.server(addr)
		if s == nil {
			continue
		}
		label := s.label()
		letter := letterOf(label)
		if s.Local {
			letter = "Ir"
			if s.Title == "" {
				label = say("此电脑")
			}
		}
		loggedIn := s.LoggedIn || s.Local && loopback(s.URL)
		status := ""
		switch {
		case s.Local:
			status = say(st.localStatus)
		case !loggedIn:
			status = say("未登录")
		case c.joinWanted(*s) && u.joins != nil:
			status = say(brief(u.joins.Status(addr)))
		case sideUp[addr]:
			status = say("已连接")
		default:
			status = say("连接中")
		}
		row := trayServerRow{
			url: addr, label: label, letter: letter, face: faceImage(s.Face),
			local: s.Local, loggedIn: loggedIn, active: addr == shown, status: status,
		}
		if l, ok := lamps[addr]; ok && loggedIn {
			row.running, row.asks, row.unread = l.Running, max(l.Asks, 0), l.Unread
		}
		st.servers = append(st.servers, row)
	}
	return st
}

// refreshTrayPanel updates the flyout snapshot when the panel window exists (Windows only).
func (u *ui) refreshTrayPanel(c Config) {
	if runtime.GOOS == "darwin" {
		return
	}
	trayFly.Lock()
	w := trayFly.win
	trayFly.Unlock()
	if w == nil {
		return
	}
	st := u.buildTrayPanel(c)
	trayFly.Lock()
	trayFly.state = st
	w = trayFly.win
	trayFly.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

// showTrayPanel shows the 320px dashboard flyout at t, on the main thread (Windows only).
func (u *ui) showTrayPanel(t *mygo.Tray) {
	if runtime.GOOS == "darwin" {
		return
	}
	c, _ := loadConfig()
	st := u.buildTrayPanel(c)
	trayFly.Lock()
	trayFly.state = st
	w := trayFly.win
	trayFly.Unlock()
	if w == nil {
		w = mygo.NewFlyout(trayFlyoutOpts(t, mui.View(func(ctx *mui.Context) { u.trayPanelView(ctx) })))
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
		trayFly.Lock()
		trayFly.win = w
		trayFly.Unlock()
	} else {
		w.Invalidate()
	}
	atPointer := runtime.GOOS == "windows"
	pt := mygo.Point{}
	if atPointer {
		pt = mygo.Screen.CursorScreenPoint()
		placeAt(w, pt)
	}
	w.Show()
	w.Focus()
	if atPointer {
		go func() {
			time.Sleep(40 * time.Millisecond)
			placeAt(w, pt)
		}()
	}
}

// placeAt centers the Windows tray panel above the click on the pointer's display.
func placeAt(w *mygo.Window, pt mygo.Point) {
	b := w.Bounds()
	if b.Width <= 1 || b.Height <= 1 {
		return
	}
	wa := mygo.Screen.DisplayNearestPoint(pt).WorkArea
	pos := trayFlyoutPos(pt, b.Width, b.Height, wa)
	if pos.X != b.X || pos.Y != b.Y {
		w.SetPosition(pos.X, pos.Y)
	}
}

func trayFlyoutPos(pt mygo.Point, width, height int, wa mygo.Rectangle) mygo.Point {
	const margin, gap = 12, 8
	// Center on any axis too small for both margins.
	fit := func(pos, origin, space int) int {
		if space < 2*margin {
			return origin + space/2
		}
		return max(origin+margin, min(pos, origin+space-margin))
	}
	y := pt.Y - height - gap
	if y < wa.Y+margin {
		y = pt.Y + gap
	}
	return mygo.Point{
		X: fit(pt.X-width/2, wa.X, wa.Width-width),
		Y: fit(y, wa.Y, wa.Height-height),
	}
}

// hideTrayMenu hides the tray dashboard after an action is chosen.
func hideTrayMenu() {
	trayFly.Lock()
	w := trayFly.win
	trayFly.Unlock()
	if w != nil {
		w.Hide()
	}
}

func runTrayAction(fn func()) {
	go func() {
		hideTrayMenu()
		time.Sleep(30 * time.Millisecond)
		fn()
	}()
}

// trayPanelView renders the 320px status dashboard with native approval cards.
func (u *ui) trayPanelView(c *mui.Context) {
	trayFly.Lock()
	st, busy, failed := trayFly.state, trayFly.busy, trayFly.failed
	trayFly.Unlock()
	p := st.pal
	c.SetTheme(p.theme())
	amber := mui.RGBA(todoAmber.R, todoAmber.G, todoAmber.B, 1)

	mui.Column(c).Width(trayPanelW).Background(p.bg).Padding(12).Gap(10).Border(1, p.edge).TextColor(p.ink).Children(func() {
		// 1. Top local status header card
		mui.Column(c.Key("head")).Background(p.paper).Radius(10).Border(1, p.edge).Padding(10, 12).Gap(8).Children(func() {
			mui.Row(c).AlignItems(mui.Center).Gap(8).Children(func() {
				mui.Column(c).Size(24, 24).Radius(6).Background(p.fill2).Border(1, p.edge).AlignItems(mui.Center).Justify(mui.Center).Shrink(0).Children(func() {
					mui.Icon(c, irLetters).Size(16, 16).TextColor(p.ink)
				})
				mui.Text(c, "Iridium").FontSize(14).Bold()
				mui.Spacer(c).Grow(1)
				switch st.update.Phase {
				case "ready":
					pill := mui.Row(c).Height(22).PaddingX(8).Radius(11).Background(p.plus).AlignItems(mui.Center).Cursor(mui.CursorPointer)
					pill.Children(func() {
						mui.Text(c, say("重启更新")+" "+version.Short(st.update.Version)).FontSize(11).Bold().TextColor(mui.Hex("#ffffff"))
					})
					if pill.Clicked() {
						runTrayAction(func() { u.upd.restart() })
					}
				case "downloading":
					mui.Row(c).Height(22).PaddingX(8).Radius(11).Background(p.fill).AlignItems(mui.Center).Children(func() {
						mui.Text(c, fmt.Sprintf(say("下载中 %d%%"), st.update.Pct)).FontSize(11).TextColor(p.ink2)
					})
				case "failed":
					pill := mui.Row(c).Height(22).PaddingX(8).Radius(11).Background(p.fill).AlignItems(mui.Center).Cursor(mui.CursorPointer)
					pill.Children(func() {
						mui.Text(c, say("更新失败")).FontSize(11).TextColor(p.err)
					})
					if pill.Clicked() {
						go u.upd.check(true)
					}
				default:
					mui.Row(c).Height(22).PaddingX(8).Radius(11).Background(p.fill).AlignItems(mui.Center).Children(func() {
						mui.Text(c, st.version).FontSize(11).TextColor(p.ink3)
					})
				}
			})

			mui.Row(c).AlignItems(mui.Center).Gap(6).Children(func() {
				dot := p.ink3
				if st.localOn {
					switch st.localStatus {
					case localRunning:
						dot = p.plus
					case localStarting:
						dot = p.warn
					}
				}
				mui.Box(c).Size(7, 7).Radius(3.5).Background(dot).Shrink(0)
				mui.Text(c, say("本机服务")).FontSize(12).TextColor(p.ink2).NoWrap()
				mui.Text(c, say(st.localStatus)).FontSize(11).TextColor(p.ink3).NoWrap().Shrink(1)
				mui.Spacer(c).Grow(1)
				toggleLabel := say("启动")
				if st.localOn {
					toggleLabel = say("停止")
				}
				btn := mui.Row(c).Height(24).PaddingX(10).Radius(6).Border(1, p.edge).Background(p.fill).AlignItems(mui.Center).Cursor(mui.CursorPointer)
				if btn.Hovered() {
					btn.Background(p.fill2)
				}
				btn.Children(func() {
					mui.Text(c, toggleLabel).FontSize(11).TextColor(p.ink)
				})
				if btn.Clicked() {
					nextOn := !st.localOn
					hasLocal := st.localURL != ""
					go func() {
						if nextOn && !hasLocal {
							_ = u.useLocal(appLog())
						} else if SetServer(nextOn) == nil && nextOn {
							if cfg, _ := loadConfig(); cfg.local() != nil {
								go u.startLocal(cfg.local().URL, appLog())
							}
						}
						u.redraw()
					}()
				}
			})

			// DND toggle row
			mui.Row(c).AlignItems(mui.Center).Gap(6).Children(func() {
				dot := p.ink3
				if st.dnd {
					dot = p.plus
				}
				dndBtn := mui.Row(c).Height(24).PaddingX(8).Radius(6).AlignItems(mui.Center).Gap(6).Cursor(mui.CursorPointer)
				if dndBtn.Hovered() {
					dndBtn.Background(p.picked)
				}
				dndBtn.Children(func() {
					mui.Box(c).Size(6.5, 6.5).Radius(3.5).Background(dot).Shrink(0)
					mui.Text(c, say("勿扰模式")).FontSize(11).TextColor(p.ink2)
				})
				if dndBtn.Clicked() {
					next := !st.dnd
					go u.setDND(next)
				}
			})
		})

		// 1.5 Native pending approval cards (up to 2 shown inline)
		if len(st.requests) > 0 {
			mui.Column(c.Key("approvals")).Background(p.paper).Radius(10).Border(1, p.edge).Padding(8).Gap(6).Children(func() {
				mui.Row(c).PaddingX(4).AlignItems(mui.Center).Children(func() {
					mui.Text(c, say("待审批")).FontSize(11).TextColor(p.ink3)
					mui.Spacer(c).Grow(1)
					if n := len(st.requests) - 2; n > 0 {
						mui.Text(c, fmt.Sprintf(say("还有 %d 条"), n)).FontSize(11).TextColor(p.ink3)
					}
				})
				for _, req := range st.requests[:min(2, len(st.requests))] {
					req := req
					key := requestKey{req.address, req.ID}
					isBusy := busy != (requestKey{})
					mui.Column(c.Key(key)).Padding(8).Radius(8).Border(1, p.edge).Gap(6).Children(func() {
						mui.Row(c).AlignItems(mui.Center).Gap(6).Children(func() {
							mui.Box(c).Size(6.5, 6.5).Radius(3.5).Background(p.warn).Shrink(0)
							mui.Text(c, cmp.Or(req.Name, req.Agent, req.server)).FontSize(12).Bold().SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
							mui.Text(c, req.server).FontSize(10).TextColor(p.ink3).NoWrap()
						})
						if d := req.description(); d != "" {
							mui.Text(c, d).FontSize(11.5).TextColor(p.ink2).SingleLine().Ellipsis("…")
						}
						mui.Row(c).AlignItems(mui.Center).Gap(6).Children(func() {
							viewLabel := say("查看 ›")
							if req.Allow == "" {
								viewLabel = say("去处理 ›")
							}
							vBtn := mui.ButtonBase(c.Key("view")).Height(24).PaddingX(6).Radius(6).Center().Label(viewLabel)
							if vBtn.Hovered() {
								vBtn.Background(p.picked)
							}
							vBtn.Children(func() { mui.Text(c, viewLabel).FontSize(11).TextColor(p.ink3) })
							if vBtn.Clicked() {
								runTrayAction(func() { u.openRequest(req) })
							}
							mui.Spacer(c).Grow(1)
							if failed == key {
								mui.Text(c, say("操作失败")).FontSize(10.5).TextColor(p.err)
							}
							if req.Allow != "" {
								deny := mui.ButtonBase(c.Key("deny")).Height(24).PaddingX(9).Radius(6).Center().Label(say("拒绝")).Disabled(isBusy)
								if deny.Hovered() {
									deny.Background(p.picked)
								}
								deny.Children(func() { mui.Text(c, say("拒绝")).FontSize(11).TextColor(p.ink3) })
								if !isBusy && deny.Clicked() {
									u.trayDecide(req, false)
								}
								allow := mui.ButtonBase(c.Key("allow")).Height(24).PaddingX(10).Radius(6).Center().Background(p.picked).Border(1, p.edge).Label(say("批准")).Disabled(isBusy)
								allow.Children(func() { mui.Text(c, say("批准")).FontSize(11).Bold().TextColor(p.ink) })
								if !isBusy && allow.Clicked() {
									u.trayDecide(req, true)
								}
							}
						})
					})
				}
			})
		}

		// Active screen captures
		if len(st.captures) > 0 {
			mui.Column(c.Key("captures")).Background(p.paper).Radius(10).Border(1, p.edge).Padding(10, 12).Gap(6).Children(func() {
				mui.Row(c).AlignItems(mui.Center).Gap(6).Children(func() {
					mui.Box(c).Size(7, 7).Radius(3.5).Background(p.plus).Shrink(0)
					mui.Text(c, fmt.Sprintf("%s (%d)", say("正在捕捉屏幕"), len(st.captures))).FontSize(12).Bold().TextColor(p.ink)
					mui.Spacer(c).Grow(1)
					allBtn := mui.Row(c).Height(22).PaddingX(8).Radius(6).Border(1, p.edge).Background(p.fill).AlignItems(mui.Center).Cursor(mui.CursorPointer)
					if allBtn.Hovered() {
						allBtn.Background(p.fill2)
					}
					allBtn.Children(func() {
						mui.Text(c, say("全部断开")).FontSize(11).TextColor(p.ink)
					})
					if allBtn.Clicked() {
						go func() {
							stopCaptures(context.Background(), api.CUCaptureStop{All: true})
							u.redraw()
						}()
					}
				})
				for _, cap := range st.captures {
					id := cap.ID
					mui.Row(c.Key("cap-" + id)).AlignItems(mui.Center).Gap(6).Children(func() {
						mui.Text(c, captureLine(cap)).FontSize(11.5).TextColor(p.ink2).NoWrap().Shrink(1)
						mui.Spacer(c).Grow(1)
						btn := mui.Row(c).Height(20).PaddingX(7).Radius(5).Border(1, p.edge).Background(p.fill).AlignItems(mui.Center).Shrink(0).Cursor(mui.CursorPointer)
						if btn.Hovered() {
							btn.Background(p.fill2)
						}
						btn.Children(func() {
							mui.Text(c, say("断开")).FontSize(11).TextColor(p.ink)
						})
						if btn.Clicked() {
							go func() {
								stopCaptures(context.Background(), api.CUCaptureStop{ID: id})
								u.redraw()
							}()
						}
					})
				}
			})
		}

		// 2. Todo banner card
		if st.todo > 0 {
			banner := mui.Row(c.Key("todo")).Height(38).PaddingX(12).Radius(10).
				Background(mui.RGBA(todoAmber.R, todoAmber.G, todoAmber.B, 0.14)).
				Border(1, mui.RGBA(todoAmber.R, todoAmber.G, todoAmber.B, 0.35)).
				AlignItems(mui.Center).Gap(8).Cursor(mui.CursorPointer)
			if banner.Hovered() {
				banner.Background(mui.RGBA(todoAmber.R, todoAmber.G, todoAmber.B, 0.22))
			}
			banner.Children(func() {
				mui.Box(c).Size(8, 8).Radius(4).Background(amber).Shrink(0)
				mui.Text(c, say("待办")).FontSize(13).Bold().TextColor(p.ink)
				mui.Spacer(c).Grow(1)
				count := strconv.Itoa(st.todo)
				if st.todo > 99 {
					count = "99+"
				}
				mui.Row(c).Height(20).MinWidth(20).PaddingX(6).Radius(10).Background(amber).AlignItems(mui.Center).Justify(mui.Center).Shrink(0).Children(func() {
					mui.Text(c, count).FontSize(11).Bold().TextColor(mui.Hex("#ffffff"))
				})
			})
			if banner.Clicked() {
				runTrayAction(func() { u.openInbox() })
			}
		}

		// 3. Server list card
		if len(st.servers) > 0 {
			mui.Column(c.Key("servers")).Background(p.paper).Radius(10).Border(1, p.edge).Padding(6).Gap(2).Children(func() {
				for _, srv := range st.servers {
					srv := srv
					row := mui.Row(c.Key(srv.url)).Height(40).PaddingX(8).Radius(7).AlignItems(mui.Center).Gap(8).Cursor(mui.CursorPointer)
					if row.Hovered() {
						row.Background(p.fill)
					} else if srv.active {
						row.Background(p.fill)
					}
					row.Children(func() {
						av := mui.Column(c).Size(24, 24).Radius(6).Clip().AlignItems(mui.Center).Justify(mui.Center).Shrink(0)
						if srv.face != nil {
							av.Background(p.paper).Children(func() {
								img := mui.Image(c, srv.face).Size(24, 24)
								if !srv.loggedIn {
									img.Grayscale()
								}
							})
						} else if srv.local {
							av.Background(p.fill2).Border(1, p.edge).Children(func() {
								mui.Icon(c, irLetters).Size(15, 15).TextColor(p.ink)
							})
						} else {
							av.Background(p.fill2).Children(func() {
								mui.Text(c, srv.letter).FontSize(11).Bold().TextColor(p.ink2)
							})
						}
						mui.Column(c).Grow(1).Shrink(1).Gap(1).Children(func() {
							name := mui.Text(c, srv.label).FontSize(12).NoWrap()
							if srv.active {
								name.Bold()
							}
							mui.Text(c, srv.status).FontSize(10).TextColor(p.ink3).NoWrap()
						})
						if srv.running {
							mui.Box(c).Size(7, 7).Radius(3.5).Background(p.plus).Shrink(0)
						}
						if srv.asks > 0 {
							n := strconv.Itoa(srv.asks)
							if srv.asks > 9 {
								n = "9+"
							}
							mui.Row(c).Height(16).MinWidth(16).PaddingX(4).Radius(8).Background(p.warn).AlignItems(mui.Center).Justify(mui.Center).Shrink(0).Children(func() {
								mui.Text(c, n).FontSize(10).Bold().TextColor(mui.Hex("#ffffff"))
							})
						} else if srv.unread {
							mui.Box(c).Size(6, 6).Radius(3).Background(p.ink3).Shrink(0)
						}
					})
					if row.Clicked() {
						runTrayAction(func() { u.switchTo(srv.url) })
					}
				}
			})
		}

		// 4. Bottom four-column quick action bar
		actions := []struct {
			key    string
			label  string
			icon   *mui.SVG
			danger bool
			run    func()
		}{
			{"open", say("打开窗口"), iconTrayOpen, false, func() { u.show() }},
			{"add", say("添加服务器"), iconPlus, false, func() { u.showHome("add") }},
			{"settings", say("应用设置"), iconSettings, false, func() { u.openAppSettings("") }},
			{"quit", say("退出"), iconTrayQuit, true, func() { mygo.App.Quit() }},
		}
		mui.Row(c.Key("actions")).Gap(6).Children(func() {
			for _, act := range actions {
				act := act
				tile := mui.Column(c.Key(act.key)).Grow(1).Height(48).Radius(10).Background(p.paper).Border(1, p.edge).
					AlignItems(mui.Center).Justify(mui.Center).Gap(4).Cursor(mui.CursorPointer)
				fg := p.ink2
				if tile.Hovered() {
					tile.Background(p.fill)
					if act.danger {
						fg = p.err
					} else {
						fg = p.ink
					}
				}
				tile.Children(func() {
					mui.Icon(c, act.icon).Size(15, 15).TextColor(fg)
					mui.Text(c, act.label).FontSize(10).TextColor(fg).NoWrap()
				})
				if tile.Clicked() {
					runTrayAction(act.run)
				}
			}
		})
	})
}

func (u *ui) trayDecide(r trayRequest, allow bool) {
	key := requestKey{r.address, r.ID}
	trayFly.Lock()
	if trayFly.busy != (requestKey{}) {
		trayFly.Unlock()
		return
	}
	trayFly.busy, trayFly.failed = key, requestKey{}
	w := trayFly.win
	trayFly.Unlock()
	if w != nil {
		w.Invalidate()
	}
	u.decideRequest(r, allow, func(err error) {
		trayFly.Lock()
		trayFly.busy = requestKey{}
		if err != nil {
			trayFly.failed = key
		}
		trayFly.Unlock()
		if cfg, e := loadConfig(); e == nil {
			u.refreshTrayPanel(cfg)
		}
	})
}
