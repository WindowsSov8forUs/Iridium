package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/handoff"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// Background detection of 收件箱 and 收藏 across the Iridiums: the app reads each Iridium's own
// carried state "side" (api.Side) over its event stream with that page's cookies, fetches row
// faces once each as small data: URLs, drives native alerts/tray todo/rail badges, and feeds the
// standalone Inbox/Favorites hub window (hub.go). Nothing is injected into server web pages.

// sideState is what a ui instance has of each Iridium's side.
type sideState struct {
	sync.Mutex
	runs  map[string]context.CancelFunc // by address: its stream, while it should be read
	sides map[string]sideAt
	faces map[string]string // by the face's whole URL: a data: URL ("" none or not had)
	asked map[string]bool   // faces being fetched
	// failed: when a face's fetch last failed: asked again after faceRetry, not at every side.
	failed map[string]time.Time
}

type sideAt struct {
	Side api.Side
	Up   bool // its stream is up now
}

// init makes sideState's maps (s held).
func (s *sideState) init() {
	if s.runs == nil {
		s.runs, s.sides, s.faces, s.asked = map[string]context.CancelFunc{}, map[string]sideAt{}, map[string]string{}, map[string]bool{}
		s.failed = map[string]time.Time{}
	}
}

// sideRetry: how long a stream that ended waits before it is opened again, at most.
const sideRetry = 30 * time.Second

// sideSync reads the side of every Iridium logged in to (this computer's too), and no other; one
// this computer is not lent to (授权操作 off) as well: that switch is the computer's, not the rail's
// (otae-c, 2026-12-07: the test instance's own favorites were gone from its page).
func (u *ui) sideSync() {
	u.mu.Lock()
	quitting := u.quitting
	u.mu.Unlock()
	want := map[string]bool{}
	if !quitting {
		c, _ := loadConfig()
		for _, s := range c.Servers {
			if s.Local || s.LoggedIn {
				want[s.URL] = true
			}
		}
	}
	var removed []string
	u.side.Lock()
	u.side.init()
	for addr, stop := range u.side.runs {
		if !want[addr] {
			stop()
			delete(u.side.runs, addr)
			delete(u.side.sides, addr)
			removed = append(removed, addr)
		}
	}
	for addr := range want {
		if u.side.runs[addr] == nil {
			ctx, stop := context.WithCancel(context.Background())
			u.side.runs[addr] = stop
			go u.sideRun(ctx, addr)
		}
	}
	u.side.Unlock()
	if quitting {
		return
	}
	for _, addr := range removed {
		u.mentions.forget(addr)
		u.dropNotices(addr, true)
	}
	u.hubRefresh()
	u.todoTell()
}

// sideRestart opens address's stream again at once (its cookies changed: it read as another).
func (u *ui) sideRestart(address string) {
	u.side.Lock()
	u.side.init()
	if stop := u.side.runs[address]; stop != nil {
		stop()
		delete(u.side.runs, address)
	}
	u.side.Unlock()
	u.dropNotices(address, false)
	u.sideSync()
}

// sideRun reads address's side till ctx ends, its stream opened again as it ends.
func (u *ui) sideRun(ctx context.Context, address string) {
	wait := time.Second
	for ctx.Err() == nil {
		began := time.Now()
		err := u.sideStream(ctx, address)
		u.side.Lock()
		if ctx.Err() != nil {
			u.side.Unlock()
			return
		}
		if at, ok := u.side.sides[address]; ok && at.Up {
			at.Up = false
			u.side.sides[address] = at
		}
		u.side.Unlock()
		u.dropNotices(address, false)
		u.hubRefresh()
		if err == handoff.ErrStarting || time.Since(began) > time.Minute {
			wait = time.Second
		}
		appLog()("side %s: %v (again in %v)", address, err, wait)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, sideRetry)
	}
}

// defaultPageCookies reads the cookie header address's pages send it from mygo's cookie store.
func defaultPageCookies(address string) string {
	list, err := mygo.Cookies.List(mygo.CookieFilter{URL: address})
	if err != nil {
		return ""
	}
	var parts []string
	for _, c := range list {
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}

func (u *ui) cookies(address string) string {
	if u.pageCookies != nil {
		return u.pageCookies(address)
	}
	return defaultPageCookies(address)
}

func wsOf(u string) string {
	if rest, ok := strings.CutPrefix(u, "https://"); ok {
		return "wss://" + rest
	}
	return "ws://" + strings.TrimPrefix(u, "http://")
}

// sideStream is one connection of address's stream: "side" watched, each told as it comes.
func (u *ui) sideStream(ctx context.Context, address string) error {
	h := http.Header{"Origin": {address}}
	if ck := u.cookies(address); ck != "" {
		h.Set("Cookie", ck)
	}
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	ws, resp, err := websocket.Dial(dctx, wsOf(address)+"/v1/events", &websocket.DialOptions{HTTPHeader: h, CompressionMode: websocket.CompressionDisabled})
	cancel()
	if err != nil {
		if handoff.Starting(resp) {
			return handoff.ErrStarting
		}
		return err
	}
	defer ws.CloseNow()
	ws.SetReadLimit(8 << 20)
	send := func(op int, body any) error {
		b, _ := json.Marshal(map[string]any{"op": op, "body": body})
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return ws.Write(wctx, websocket.MessageText, b)
	}
	if err := send(satori.OpIdentify, satori.Identify{Watch: []string{"side"}}); err != nil {
		return err
	}
	go u.syncFacesSoon() // up: its face too (one added, or changed there while it was down)
	go func() {
		t := time.NewTicker(25 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if send(satori.OpPing, struct{}{}) != nil {
					ws.CloseNow()
					return
				}
			}
		}
	}()
	for {
		rctx, rcancel := context.WithTimeout(ctx, time.Minute)
		_, b, err := ws.Read(rctx)
		rcancel()
		if err != nil {
			return err
		}
		var sig struct {
			Op   int `json:"op"`
			Body struct {
				Type string          `json:"type"`
				Data json.RawMessage `json:"data"`
			} `json:"body"`
		}
		if json.Unmarshal(b, &sig) != nil || sig.Op != satori.OpState || sig.Body.Type != "state" {
			continue
		}
		var st struct {
			Key   string   `json:"key"`
			Value api.Side `json:"value"`
		}
		if json.Unmarshal(sig.Body.Data, &st) != nil || st.Key != "side" {
			continue
		}
		appLog()("side %s: %d favs, %d needs, %d done, %d running", address, len(st.Value.Favs), len(st.Value.Needs), len(st.Value.Done), len(st.Value.Running))
		u.side.Lock()
		u.side.init()
		u.side.sides[address] = sideAt{Side: st.Value, Up: true}
		u.side.Unlock()
		u.sideFaces(address, st.Value)
		u.sideAlerts(address, st.Value)
		u.hubRefresh()
		u.todoTell()
		u.railRefresh()
		if cfg, err := loadConfig(); err == nil {
			u.refreshTrayPanel(cfg)
		}
	}
}

// sideFaces fetches the faces of address's rows not had yet.
func (u *ui) sideFaces(address string, s api.Side) {
	var urls []string
	add := func(f string) {
		// Only fetch paths on this server with this server's cookies.
		if strings.HasPrefix(f, "/") && !strings.HasPrefix(f, "//") {
			urls = append(urls, address+f)
		}
	}
	for _, r := range s.Requests {
		add(r.Face)
	}
	for _, rows := range [][]api.SideRow{s.Needs, s.Done, s.Running, s.Favs} {
		for _, r := range rows {
			add(r.Face)
			for _, f := range r.Faces {
				add(f)
			}
		}
	}
	u.side.Lock()
	u.side.init()
	var todo []string
	for _, x := range urls {
		if _, had := u.side.faces[x]; !had && !u.side.asked[x] && time.Since(u.side.failed[x]) > faceRetry {
			u.side.asked[x] = true
			todo = append(todo, x)
		}
	}
	u.side.Unlock()
	if len(todo) == 0 {
		return
	}
	go func() {
		ck := u.cookies(address)
		for _, x := range todo {
			data := fetchFace(x, ck)
			u.side.Lock()
			if data != "" {
				u.side.faces[x] = data
				delete(u.side.failed, x)
			} else {
				u.side.failed[x] = time.Now() // a timeout, a server down: not blank for good
			}
			delete(u.side.asked, x)
			u.side.Unlock()
			if card, n := u.approving.front(); n > 0 && data != "" && card.key.server == address {
				path := strings.TrimPrefix(x, address)
				if card.Row.Face == path || slices.Contains(card.Row.Faces, path) {
					mygo.RunOnMain(u.refreshApprovalWindow)
				}
			}
		}
		u.hubRefresh()
	}()
}

var faceClient = &http.Client{Timeout: 15 * time.Second}

// faceRetry: how long a face whose fetch failed waits before it is asked again.
const faceRetry = time.Minute

// fetchFace is the face at raw, small, as a data: URL; "" none.
func fetchFace(raw, cookie string) string {
	req, err := http.NewRequest(http.MethodGet, raw, nil)
	if err != nil {
		return ""
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	res, err := faceClient.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return ""
	}
	img, _, err := gate.MakeAvatar(b)
	if err != nil {
		return ""
	}
	mime := "image/jpeg"
	if strings.HasPrefix(string(img), "\x89PNG") {
		mime = "image/png"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(img)
}

// sideServer is an Iridium's side as the standalone hub window reads it.
type sideServer struct {
	URL   string    `json:"url"`
	Title string    `json:"title"`
	Face  string    `json:"face,omitempty"`
	Local bool      `json:"local,omitempty"`
	Up    bool      `json:"up"`             // its stream is up
	Out   bool      `json:"out,omitempty"`  // not logged in to
	Side  *api.Side `json:"side,omitempty"` // none had yet
}

// sidePayload is every Iridium's side in order, the faces in it as data: URLs.
func (u *ui) sidePayload(c Config, order []string) []sideServer {
	u.side.Lock()
	defer u.side.Unlock()
	var out []sideServer
	for _, addr := range order {
		s := c.server(addr)
		if s == nil {
			continue
		}
		title := s.label()
		if s.Local && s.Title == "" {
			title = say("此电脑")
		}
		x := sideServer{URL: addr, Title: title, Face: s.Face, Local: s.Local, Out: !s.Local && !s.LoggedIn}
		if at, ok := u.side.sides[addr]; ok {
			x.Up = at.Up
			side := at.Side
			for _, rows := range []*[]api.SideRow{&side.Needs, &side.Done, &side.Running, &side.Favs} {
				*rows = u.side.withFaces(addr, *rows)
			}
			x.Side = &side
		}
		out = append(out, x)
	}
	return out
}

// withFaces is rows with their faces as data: URLs (s held); one not had yet: none.
func (s *sideState) withFaces(addr string, rows []api.SideRow) []api.SideRow {
	out := make([]api.SideRow, len(rows))
	for i, r := range rows {
		out[i] = s.withFace(addr, r)
	}
	return out
}

func (s *sideState) withFace(addr string, r api.SideRow) api.SideRow {
	if r.Face != "" {
		r.Face = s.faces[addr+r.Face]
	}
	if len(r.Faces) > 0 {
		fs := make([]string, len(r.Faces))
		for j, f := range r.Faces {
			if f != "" {
				fs[j] = s.faces[addr+f]
			}
		}
		r.Faces = fs
	}
	return r
}

// favReorder is have with the ones of ids among them put in ids' order, in the places those held.
func favReorder(have, ids []string) []string {
	shown := map[string]bool{}
	for _, id := range ids {
		shown[id] = true
	}
	out := make([]string, 0, len(have))
	next := 0
	for _, id := range have {
		if !shown[id] {
			out = append(out, id)
			continue
		}
		for next < len(ids) && !slices.Contains(have, ids[next]) {
			next++
		}
		if next < len(ids) {
			out = append(out, ids[next])
			next++
		}
	}
	return out
}

// openRow shows address at row id: its page in the window used last, if it has one, told to go there
// and to show view (the sidebar's 收件箱 or 收藏, where it was pressed); else opened there.
func (u *ui) openRow(address, id, view string) { u.openRowAt(address, id, view, 0) }

func (u *ui) openRowAt(address, id, view string, seq int64) {
	u.mu.Lock()
	var p *mygo.Page
	if m := u.main; m != nil && m.panes[address] != nil && !m.panes[address].loading.Load() {
		p = m.panes[address].page()
	}
	u.mu.Unlock()
	if p == nil {
		link := chatLink(address, id)
		if seq > 0 {
			link += fmt.Sprintf("?at=%d", seq)
		}
		u.showServer(address, link)
		return
	}
	msg := map[string]any{"goto": id, "view": view}
	if seq > 0 {
		msg["seq"] = seq
	}
	u.showServerThen(address, "", func(p *mygo.Page) { reply(p, msg) })
}

// favEdit changes the caller's favorites at address (its page's cookies): what it has, then
// what edit makes of it.
func (u *ui) favEdit(address string, edit func([]string) []string) {
	ck := u.cookies(address)
	call := func(method string, body any, out any) error {
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = strings.NewReader(string(b))
		}
		req, err := http.NewRequest(method, address+"/v1/internal/favorites", r)
		if err != nil {
			return err
		}
		req.Header.Set("Origin", address)
		req.Header.Set("Content-Type", "application/json")
		if ck != "" {
			req.Header.Set("Cookie", ck)
		}
		res, err := faceClient.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("%s favorites: %s", method, res.Status)
		}
		return json.NewDecoder(res.Body).Decode(out)
	}
	var have api.Favorites
	if err := call(http.MethodGet, nil, &have); err != nil {
		appLog()("side %s: %v", address, err)
		return
	}
	if err := call(http.MethodPut, api.Favorites{Channels: edit(have.Channels)}, &have); err != nil {
		appLog()("side %s: %v", address, err)
	}
}

// markChannelRead marks channel id on address read to its end using that server's cookies.
func (u *ui) markChannelRead(address, id string) {
	ck := u.cookies(address)
	body, _ := json.Marshal(api.Read{Seq: 1 << 40})
	req, err := http.NewRequest(http.MethodPost, address+"/v1/internal/channels/"+url.PathEscape(id)+"/read", strings.NewReader(string(body)))
	if err != nil {
		return
	}
	req.Header.Set("Origin", address)
	req.Header.Set("Content-Type", "application/json")
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	res, err := faceClient.Do(req)
	if err != nil {
		appLog()("side %s read %s: %v", address, id, err)
		return
	}
	res.Body.Close()
}

// markChannelDone clears channel id's need-user mark on address using that server's cookies.
func (u *ui) markChannelDone(address, id string) {
	ck := u.cookies(address)
	req, err := http.NewRequest(http.MethodPatch, address+"/v1/internal/channels/"+url.PathEscape(id), strings.NewReader(`{"need":""}`))
	if err != nil {
		return
	}
	req.Header.Set("Origin", address)
	req.Header.Set("Content-Type", "application/json")
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	res, err := faceClient.Do(req)
	if err != nil {
		appLog()("side %s done %s: %v", address, id, err)
		return
	}
	res.Body.Close()
}
