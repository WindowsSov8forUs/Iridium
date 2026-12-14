package desktop

import (
	"cmp"
	"fmt"
	"runtime"
	"slices"
	"sync"

	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
)

// Native corner approval popup: rendered directly by the desktop app with mygo/ui from the
// background "side" stream (side.Requests) and answered via standard server APIs (sendDecision).
// The server web app has zero knowledge of this window (no /#/approve route, no approvalRequests).

const approveW, approveH = 360, 212

// approvalQueue tracks pending approvals per Iridium so one native corner popup opens at a time.
type approvalQueue struct {
	mu     sync.Mutex
	seen   map[string]map[string]bool // by Iridium: approval IDs already popped up
	queue  []string                   // Iridiums waiting their turn
	win    *mygo.Window
	at     string // the Iridium currently displayed
	busy   requestKey
	failed requestKey
}

// approvalsSaid updates the queue from background side.Requests for server.
func (u *ui) approvalsSaid(server string, ids []string) {
	c, _ := loadConfig()
	suppress := c.DoNotDisturb
	if s := c.server(server); s != nil && (s.ApprovalReminder == "badge" || s.ApprovalReminder == "silent") {
		suppress = true
	}
	fresh, showing := u.approving.note(server, ids, suppress)
	if showing {
		u.refreshApprovalWindow()
	}
	if fresh && !suppress {
		go u.nextApproval()
	}
}

// applyReminderPolicy closes the active popup if DND or the server's reminder policy mutes it.
func (u *ui) applyReminderPolicy(c Config) {
	u.approving.mu.Lock()
	w, at := u.approving.win, u.approving.at
	u.approving.mu.Unlock()
	if w == nil {
		return
	}
	muted := c.DoNotDisturb
	if s := c.server(at); s != nil && (s.ApprovalReminder == "badge" || s.ApprovalReminder == "silent") {
		muted = true
	}
	if muted {
		go w.Close()
	}
}

// note tracks which approval IDs have been seen/popped up for server. When suppress is true, new
// IDs are marked seen without queueing a popup so turning off DND later won't flood old prompts.
func (q *approvalQueue) note(server string, ids []string, suppress bool) (fresh, showing bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.seen == nil {
		q.seen = map[string]map[string]bool{}
	}
	seen := q.seen[server]
	now := map[string]bool{}
	waits := false
	for _, id := range ids {
		v, had := seen[id]
		v = v || q.at == server || suppress
		now[id] = v
		fresh = fresh || !had
		waits = waits || !v
	}
	q.seen[server] = now
	if len(ids) == 0 {
		q.queue = slices.DeleteFunc(q.queue, func(s string) bool { return s == server })
	} else if waits && q.at != server && !slices.Contains(q.queue, server) {
		q.queue = append(q.queue, server)
	}
	return fresh, q.win != nil && q.at == server
}

// take dequeues the next Iridium waiting for a corner popup, or "" if one is already open.
func (q *approvalQueue) take() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.win != nil || q.at != "" || len(q.queue) == 0 {
		return ""
	}
	server := q.queue[0]
	q.queue = q.queue[1:]
	for id := range q.seen[server] {
		q.seen[server][id] = true
	}
	q.at = server
	q.busy, q.failed = requestKey{}, requestKey{}
	return server
}

func (q *approvalQueue) setWindow(win *mygo.Window) {
	q.mu.Lock()
	q.win = win
	q.mu.Unlock()
}

func (q *approvalQueue) clearWindow(win *mygo.Window) {
	q.mu.Lock()
	if q.win == win {
		q.win, q.at = nil, ""
		q.busy, q.failed = requestKey{}, requestKey{}
	}
	q.mu.Unlock()
}

func (u *ui) refreshApprovalWindow() {
	u.approving.mu.Lock()
	w, server := u.approving.win, u.approving.at
	u.approving.mu.Unlock()
	if w == nil {
		return
	}
	if len(u.liveRequests(server)) == 0 {
		go w.Close()
		return
	}
	w.Invalidate()
}

// nextApproval opens the native corner popup for the next Iridium waiting its turn.
func (u *ui) nextApproval() {
	server := u.approving.take()
	if server == "" {
		return
	}
	if len(u.liveRequests(server)) == 0 {
		u.approving.clearWindow(nil)
		go u.nextApproval()
		return
	}
	x, y := approveCorner(approveW, approveH)
	win := mygo.NewWindow(approveWindowOpts(x, y, mui.View(func(c *mui.Context) { u.approveView(c, server) })))
	win.OnClose(func(*mygo.CloseEvent) {
		u.approving.clearWindow(win)
		go u.nextApproval()
	})
	u.approving.setWindow(win)
	// Show without activating so typing or pressing Enter in another window never hits Allow by mistake.
	win.ShowInactive()
	appLog()("approvals of %s: native corner window", server)
}

func approveWindowOpts(x, y int, content mygo.Content) mygo.WindowOptions {
	return mygo.WindowOptions{
		Title: "Iridium", Content: content,
		Width: approveW, Height: approveH, X: x, Y: y,
		Hidden: true, DisableResize: true, AlwaysOnTop: true, DisableMaximize: true, DisableMinimize: true,
		Frameless: true, CornerRadius: 12,
	}
}

func (u *ui) approveView(c *mui.Context, server string) {
	cfg, _ := loadConfig()
	pal := railDay
	if railDark(cfg) {
		pal = railNight
	}
	c.SetTheme(pal.theme())

	reqs := u.liveRequests(server)
	if len(reqs) == 0 {
		return
	}
	sLabel := hostOf(server)
	if s := cfg.server(server); s != nil {
		sLabel = serverName(*s)
	}
	r := trayRequest{SideRequest: reqs[0], address: server, server: sLabel}

	u.approving.mu.Lock()
	busy, failed := u.approving.busy, u.approving.failed
	win := u.approving.win
	u.approving.mu.Unlock()

	key := requestKey{r.address, r.ID}
	isBusy := busy != (requestKey{})

	root := mui.Column(c).Fill().Background(pal.paper).Border(1, pal.edge).Radius(12).Padding(14, 16).Gap(10).TextColor(pal.ink)
	root.Children(func() {
		// Header: server · channel/agent + remaining count
		mui.Row(c).FillWidth().AlignItems(mui.Center).Gap(6).Children(func() {
			mui.Box(c).Size(7, 7).Radius(3.5).Background(pal.warn).Shrink(0)
			title := cmp.Or(r.Name, r.Agent, sLabel)
			mui.Text(c, title).FontSize(13).Bold().SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if more := len(reqs) - 1; more > 0 {
				mui.Text(c, fmt.Sprintf(say("还有 %d 项"), more)).FontSize(11).TextColor(pal.ink3).NoWrap()
			}
		})

		// Subline: server name & agent
		meta := sLabel
		if r.Agent != "" && r.Agent != r.Name {
			meta = sLabel + " · " + r.Agent
		}
		mui.Text(c, meta).FontSize(11).TextColor(pal.ink3).SingleLine().Ellipsis("…")

		// Summary body
		desc := cmp.Or(r.description(), say("需要确认"))
		mui.Column(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			mui.Text(c, desc).FontSize(12.5).TextColor(pal.ink2)
		})

		if failed == key {
			mui.Text(c, say("操作失败")).FontSize(11).TextColor(pal.err)
		}

		// Footer actions: Choice-style (left plain words, right lifted white card; no black button)
		mui.Row(c).FillWidth().AlignItems(mui.Center).Gap(8).Children(func() {
			viewLabel := say("查看 ›")
			if r.Allow == "" {
				viewLabel = say("去处理 ›")
			}
			openBtn := mui.ButtonBase(c.Key("open")).Height(32).PaddingX(8).Radius(8).Center().Label(viewLabel)
			if openBtn.Hovered() {
				openBtn.Background(pal.picked)
			}
			openBtn.Children(func() {
				mui.Text(c, viewLabel).FontSize(12).TextColor(pal.ink3)
			})
			if openBtn.Clicked() {
				go func() {
					if win != nil {
						win.Close()
					}
					u.openRequest(r)
				}()
			}

			mui.Spacer(c).Grow(1)

			if r.Allow != "" {
				denyBtn := mui.ButtonBase(c.Key("deny")).Height(34).PaddingX(14).Radius(10).Center().Label(say("拒绝")).Disabled(isBusy)
				if denyBtn.Hovered() {
					denyBtn.Background(pal.picked)
				}
				denyBtn.Children(func() {
					mui.Text(c, say("拒绝")).FontSize(12.5).TextColor(pal.ink3)
				})
				if !isBusy && denyBtn.Clicked() {
					u.approveDecide(r, false)
				}

				allowBtn := mui.ButtonBase(c.Key("allow")).Height(34).PaddingX(16).Radius(10).Center().Background(pal.picked).Border(1, pal.edge).Label(say("批准")).Disabled(isBusy)
				allowBtn.Children(func() {
					mui.Text(c, say("批准")).FontSize(12.5).Bold().TextColor(pal.ink)
				})
				if !isBusy && allowBtn.Clicked() {
					u.approveDecide(r, true)
				}
			}
		})
	})
}

func (u *ui) approveDecide(r trayRequest, allow bool) {
	key := requestKey{r.address, r.ID}
	u.approving.mu.Lock()
	if u.approving.busy != (requestKey{}) {
		u.approving.mu.Unlock()
		return
	}
	u.approving.busy, u.approving.failed = key, requestKey{}
	w := u.approving.win
	u.approving.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
	u.decideRequest(r, allow, func(err error) {
		u.approving.mu.Lock()
		u.approving.busy = requestKey{}
		if err != nil {
			u.approving.failed = key
		}
		u.approving.mu.Unlock()
		u.refreshApprovalWindow()
	})
}

// approveCorner places a w by h window in the notification corner of the primary display work area.
func approveCorner(w, h int) (x, y int) {
	wa := mygo.Screen.PrimaryDisplay().WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		return 0, 0
	}
	return cornerIn(wa, w, h, runtime.GOOS)
}

func cornerIn(wa mygo.Rectangle, w, h int, goos string) (x, y int) {
	const gap = 12
	x = wa.X + wa.Width - w - gap
	y = wa.Y + gap
	if goos == "windows" {
		y = wa.Y + wa.Height - h - gap
	}
	return max(x, wa.X), max(y, wa.Y)
}
