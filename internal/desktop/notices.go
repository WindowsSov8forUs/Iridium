package desktop

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/macapp"
	"github.com/kumoSleeping/iridium/internal/macright"
	"github.com/kumoSleeping/iridium/internal/osnotice"
)

// What waits on this person, told by the system's own notifications (docs/app.md "系统通知"): a
// request to answer, a channel's note for them, a mention, the rights macOS lacks. Each server's
// side says what stands; noticeBoard keeps what is to be up, and one goroutine (run) has
// the system show it, and take it away once it is answered, read or gone, wherever that was.

// noticeCenter is the system's notifications (osnotice.Center).
type noticeCenter interface {
	Allowed() bool
	Show(osnotice.Notice) error
	Remove(id string) error
}

// noticeTarget is what a notification is about, whole in its ID: one pressed after the app was
// quit and started again still opens it. Channel: it opens that, at message Seq; none: ID is a
// request, or the rights (no Server).
type noticeTarget struct {
	Server  string `json:"s,omitempty"`
	ID      string `json:"i,omitempty"`
	Channel string `json:"c,omitempty"`
	Seq     int64  `json:"n,omitempty"`
}

// channel is the channel t is in, whatever the message.
func (t noticeTarget) channel() noticeTarget {
	return noticeTarget{Server: t.Server, Channel: t.Channel}
}

const noticePrefix = "ir."

func (t noticeTarget) id() string {
	b, _ := json.Marshal(t)
	return noticePrefix + base64.RawURLEncoding.EncodeToString(b)
}

func noticeOf(id string) (t noticeTarget, ok bool) {
	raw, ok := strings.CutPrefix(id, noticePrefix)
	if !ok {
		return t, false
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	return t, err == nil && json.Unmarshal(b, &t) == nil && t != noticeTarget{}
}

// alert is one thing to be told of.
type alert struct {
	to                noticeTarget
	title, from, text string
	faces             []string // where its face may be had, the first that is: a path at its server, or a data: URL
	keys              []osnotice.Key
	stay              bool
	// backlog: shown though it stood already as its server's first side came (a request); else that
	// is old news. here: the channel it is seen in, not told of while that is in front.
	backlog bool
	here    string

	acting bool // answered, not known yet how that went
	failed bool // the answer did not go through
	up     bool // the system has it, as it is
}

// apart is between two things on a line of a notification: a gap, never a dot (docs/前端设计规范.md).
const apart = "\u2003"

func (a alert) notice(face []byte) osnotice.Notice {
	text := a.text
	if a.failed {
		text = say("操作失败") + apart + text
	}
	return osnotice.Notice{ID: a.to.id(), Group: a.to.Server, Title: a.title, Subtitle: a.from, Body: text, Face: face, Keys: a.keys, Stay: a.stay}
}

// alerts is everything of server's side to be told of, as reminders has it (approvals: its
// requests and notes; mentions).
func (s *sideState) alerts(server Server, approvals, mentions bool) []alert {
	addr := server.URL
	side := s.sides[addr].Side
	node := cmp.Or(side.NodeName, serverName(server))
	var out []alert
	if approvals {
		for _, r := range side.Requests {
			agent := r.Agent
			if r.NodeName != "" && agent != "" {
				agent = r.NodeName + "/" + agent
			}
			a := alert{to: noticeTarget{Server: addr, ID: r.ID}, title: cmp.Or(r.Name, r.Agent, node), from: node,
				text:  cmp.Or(trayRequest{SideRequest: r}.description(), say("需要确认")),
				faces: []string{r.Face}, stay: true, backlog: true}
			if agent != "" && agent != a.title {
				a.from += apart + agent
			}
			if i := slices.IndexFunc(side.Needs, func(row api.SideRow) bool { return row.ID == r.Channel }); i >= 0 {
				a.faces = append(a.faces, rowFaces(side.Needs[i])...)
			}
			a.keys = []osnotice.Key{{ID: "open", Label: say("打开")}}
			if r.Allow != "" && r.Deny != "" {
				a.keys = []osnotice.Key{{ID: "allow", Label: say("批准"), Quiet: true}, {ID: "deny", Label: say("拒绝"), Quiet: true}}
			}
			out = append(out, a)
		}
		for _, row := range side.Needs {
			if row.Needs == "" || !row.NeedsMe {
				continue
			}
			a := alert{to: noticeTarget{Server: addr, Channel: row.ID, ID: row.Needs}, title: cmp.Or(row.Title, say("未命名")), from: node,
				text: row.Needs, faces: rowFaces(row), here: row.ID}
			if row.Last != nil && row.Last.Nick != "" && row.Last.Nick != row.Title {
				a.from += apart + row.Last.Nick
			}
			out = append(out, a)
		}
	}
	if mentions {
		for _, m := range side.Mentions {
			if m.Channel == "" {
				continue
			}
			a := alert{to: noticeTarget{Server: addr, Channel: m.Channel, Seq: m.Seq}, title: say("未命名"), from: node,
				text: cmp.Or(strings.Join(strings.Fields(m.Text), " "), say("提及")), here: m.Channel}
			if m.Sender != "" {
				a.from += apart + m.Sender
			}
			for _, rows := range [][]api.SideRow{side.Unread, side.Needs, side.Done, side.Favs} {
				if i := slices.IndexFunc(rows, func(row api.SideRow) bool { return row.ID == m.Channel }); i >= 0 {
					a.title, a.faces = cmp.Or(rows[i].Title, a.title), rowFaces(rows[i])
					break
				}
			}
			out = append(out, a)
		}
	}
	for i := range out {
		out[i].faces = append(out[i].faces, server.Face)
	}
	return out
}

func rowFaces(r api.SideRow) []string { return append([]string{r.Face}, r.Faces...) }

// noticeBoard is what is to be up, in order, and what each server's side has told already.
type noticeBoard struct {
	mu     sync.Mutex
	center noticeCenter // nil: none yet, or the system has none
	told   map[string]map[noticeTarget]bool
	marks  map[noticeTarget]int64 // the last mention told of in each channel (its target with no Seq)
	want   []alert
	gone   []string // the IDs to take away
	wake   chan struct{}
	rights struct { // the rights macOS lacks, as told of last (rights.go)
		text string
		at   time.Time
	}
}

// stir has run look again; before run, nothing: it looks as it starts.
func (b *noticeBoard) stir() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// side takes the whole of what stands at server, the empty one too when the last is gone: what is
// new is to be up, what stands no more is to go. live: what is told of now; stands: all of it,
// also what a reminder is off for, which is not told of later. shown: the channels in front.
func (b *noticeBoard) side(server string, live, stands []alert, shown map[string]bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	told := b.told[server]
	now := make(map[noticeTarget]bool, len(stands))
	for _, a := range stands {
		now[a.to] = true
	}
	if b.told == nil {
		b.told, b.marks = map[string]map[noticeTarget]bool{}, map[noticeTarget]int64{}
	}
	b.told[server] = now
	b.drop(func(a alert) bool {
		return a.to.Server == server && !slices.ContainsFunc(live, func(l alert) bool { return l.to == a.to })
	})
	for _, a := range live {
		if told[a.to] || told == nil && !a.backlog || a.here != "" && shown[a.here] || a.to.Seq > 0 && a.to.Seq <= b.marks[a.to.channel()] {
			continue
		}
		b.want = append(b.want, a)
	}
	for _, a := range stands {
		if at := a.to.channel(); a.to.Seq > b.marks[at] {
			b.marks[at] = a.to.Seq
		}
	}
	b.stir()
}

// drop takes away those f says (b held).
func (b *noticeBoard) drop(f func(alert) bool) {
	b.want = slices.DeleteFunc(b.want, func(a alert) bool {
		if !f(a) {
			return false
		}
		if a.up {
			b.gone = append(b.gone, a.to.id())
		}
		return true
	})
}

// forget drops all of server's, logged out of or removed.
func (b *noticeBoard) forget(server string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.told, server)
	maps.DeleteFunc(b.marks, func(at noticeTarget, _ int64) bool { return at.Server == server })
	b.drop(func(a alert) bool { return a.to.Server == server })
	b.stir()
}

// put has a up, in the place of the one before about the same thing.
func (b *noticeBoard) put(a alert) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.want = slices.DeleteFunc(b.want, func(w alert) bool { return w.to == a.to })
	b.want = append(b.want, a)
	b.stir()
}

// done drops the one about to: opened, answered, gone.
func (b *noticeBoard) done(to noticeTarget) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.drop(func(a alert) bool { return a.to == to })
	b.stir()
}

// act marks the one about to as being answered, which takes it off the screen.
func (b *noticeBoard) act(to noticeTarget) {
	b.set(to, func(a *alert) { a.acting, a.up = true, false })
}

// failed has the one about to up again, saying so, if it still stands.
func (b *noticeBoard) failed(to noticeTarget) {
	b.set(to, func(a *alert) { a.acting, a.failed = false, true })
}

func (b *noticeBoard) set(to noticeTarget, f func(*alert)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if i := slices.IndexFunc(b.want, func(a alert) bool { return a.to == to }); i >= 0 {
		f(&b.want[i])
		b.stir()
	}
}

// again has run look again: the person may have let the app show notifications.
func (b *noticeBoard) again() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stir()
}

// next is what the system is to do now: take the notification gone away, or show a; neither:
// nothing. Not allowed, what is to be up waits till it is.
func (b *noticeBoard) next(allowed bool) (gone string, a *alert) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.gone) > 0 {
		gone, b.gone = b.gone[0], b.gone[1:]
		return gone, nil
	}
	for i := range b.want {
		if allowed && !b.want[i].up && !b.want[i].acting {
			b.want[i].up = true
			w := b.want[i]
			return "", &w
		}
	}
	return "", nil
}

// run has center show what is to be up and take away what is not, one after the other; face reads
// an alert's.
func (b *noticeBoard) run(center noticeCenter, face func(alert) []byte) {
	b.mu.Lock()
	b.center, b.wake = center, make(chan struct{}, 1)
	wake := b.wake
	b.stir()
	b.mu.Unlock()
	for range wake {
		allowed := center.Allowed()
		for {
			gone, a := b.next(allowed)
			var err error
			switch {
			case a != nil:
				err = center.Show(a.notice(face(*a)))
			case gone != "":
				err = center.Remove(gone)
			}
			if err != nil {
				appLog()("notification: %v", err)
			}
			if a == nil && gone == "" {
				break
			}
		}
	}
}

// quit takes away, as the app quits, what is answered with it running alone: the rest opens it.
func (b *noticeBoard) quit() {
	b.mu.Lock()
	center := b.center
	var ids []string
	for _, a := range b.want {
		if a.up && a.to.Channel == "" {
			ids = append(ids, a.to.id())
		}
	}
	b.want = nil
	b.mu.Unlock()
	for _, id := range ids {
		_ = center.Remove(id)
	}
}

// allowed: does the person let the app show notifications? there: the system has them, and a page
// of its settings for that.
func (b *noticeBoard) allowed() (ok, there bool) {
	b.mu.Lock()
	center := b.center
	b.mu.Unlock()
	if center == nil || noticePage() == "" && !isPhone {
		return false, false
	}
	return center.Allowed(), true
}

// startNotices has the system show what is to be told of, once it may: the first time, macOS asks
// the person.
func (u *ui) startNotices() {
	p, err := configPath()
	if err != nil {
		appLog()("notifications: %v", err)
		return
	}
	app := osnotice.App{ID: macapp.ID, Name: "Iridium", Icon: macapp.Icon, Dir: filepath.Join(filepath.Dir(p), "notices")}
	if isPhone {
		app.Icon, _ = assets.ReadFile("assets/tray.png")
		app.Asks, app.Told, app.Kept, app.KeptText, app.Voice = say("审批"), say("提醒"), say("后台运行"), say("后台运行中，接收通知"), say("语音中")
	}
	center, err := osnotice.Open(app, u.noticePressed, u.notices.again)
	if err != nil {
		appLog()("notifications: %v", err)
		return
	}
	u.keepUp()
	u.notices.run(center, u.alertFace)
}

// noticeFaces fetches a face not had yet: a notification waits for it no longer than this.
var noticeFaces = &http.Client{Timeout: 3 * time.Second}

// alertFace is the first of a's faces there is; nil: none.
func (u *ui) alertFace(a alert) []byte {
	for _, f := range a.faces {
		if !strings.HasPrefix(f, "data:") {
			if a.to.Server == "" || f == "" {
				continue
			}
			f = u.face(apiSite{hc: noticeFaces, base: a.to.Server, cookie: u.cookies(a.to.Server)}, a.to.Server, f)
		}
		if _, b64, ok := strings.Cut(f, ";base64,"); ok {
			if b, err := base64.StdEncoding.DecodeString(b64); err == nil {
				return b
			}
		}
	}
	return nil
}

// noticePressed does what a notification, pressed, is for; key: its button, "" itself.
func (u *ui) noticePressed(id, key string) {
	to, ok := noticeOf(id)
	if !ok {
		return
	}
	if to == rightsNotice {
		u.notices.done(to)
		u.giveRight("")
		return
	}
	if c, _ := loadConfig(); c.server(to.Server) == nil {
		return
	}
	if to.Channel != "" {
		u.notices.done(to)
		u.openRowAt(to.Server, to.Channel, "", to.Seq)
		return
	}
	r, stands := u.currentRequest(to.Server, to.ID)
	switch {
	case key == "allow" || key == "deny":
		r.ID, r.address = to.ID, to.Server
		u.notices.act(to)
		u.decideRequest(r, key == "allow", func(err error) {
			if err != nil {
				appLog()("notification answer %s: %v", to.Server, err)
				u.notices.failed(to)
			}
		})
	case stands:
		u.notices.done(to)
		u.openRequest(r)
	default:
		u.notices.done(to)
		u.showServer(to.Server, "")
	}
}

// sideAlerts tells of what the side of the server at address has now, as its reminders and 勿扰
// are.
func (u *ui) sideAlerts(address string) {
	c, _ := loadConfig()
	s := c.server(address)
	if s == nil {
		return
	}
	u.side.Lock()
	if !u.side.sides[address].Up {
		u.side.Unlock()
		return
	}
	live := u.side.alerts(*s, c.reminds(s.ApprovalReminder), c.reminds(s.MentionReminder))
	stands := u.side.alerts(*s, true, true)
	u.side.Unlock()
	// Which page is in front takes u.mu: not under the side's lock.
	shown := map[string]bool{}
	for _, a := range live {
		if a.here != "" && !shown[a.here] {
			shown[a.here] = u.focusedChannel(address, a.here)
		}
	}
	u.notices.side(address, live, stands, shown)
}

// reminds: does what a server's reminder is for notify, 勿扰 and all?
func (c Config) reminds(reminder string) bool {
	return !c.DoNotDisturb && reminder != "badge" && reminder != "silent"
}

// notifies: does anything of a server logged in to?
func (c Config) notifies() bool {
	return slices.ContainsFunc(c.Servers, func(s Server) bool {
		return s.LoggedIn && (c.reminds(s.ApprovalReminder) || c.reminds(s.MentionReminder))
	})
}

// everySideAlerts is sideAlerts for every server: a reminder or 勿扰 changed.
func (u *ui) everySideAlerts(c Config) {
	for _, s := range c.Servers {
		u.sideAlerts(s.URL)
	}
	go u.keepUp()
}

// focusedChannel: is channel at server the one in front of the person?
func (u *ui) focusedChannel(server, channel string) bool {
	w := mygo.FocusedWindow()
	if w == nil || phoneAway.Load() {
		return false
	}
	u.mu.Lock()
	var p *mygo.Page
	for _, m := range u.mains {
		if w == m.win && m.shown == server && m.panes[server] != nil {
			p = m.panes[server].page()
		}
	}
	u.mu.Unlock()
	if p == nil {
		return false
	}
	raw, err := url.Parse(p.URL())
	if err != nil {
		return false
	}
	route, _, _ := strings.Cut(raw.EscapedFragment(), "?")
	id, err := url.PathUnescape(strings.TrimPrefix(route, "/s/"))
	return err == nil && strings.HasPrefix(route, "/s/") && id == channel
}

// noticeRight is the right to show notifications, given as those macOS has for Computer Use are
// (grant_darwin.go) and not one of them.
const noticeRight macright.Key = "notice"

// noticePage is the address of the page of the system's settings where the app's notifications are
// on or off; "": it has none (Android's is opened by phone.NoticeSettings).
func noticePage() string {
	return map[string]string{
		"darwin":  "x-apple.systempreferences:com.apple.Notifications-Settings.extension?id=" + macapp.ID,
		"windows": "ms-settings:notifications",
	}[runtime.GOOS]
}
