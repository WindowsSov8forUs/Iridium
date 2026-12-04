package link

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// Local is what a link needs of this Iridium (the server).
type Local interface {
	// Peer is B as an app here, named name: app (its ID, kept from before) if it is still there,
	// else a new one, whose TOKEN nobody is given.
	Peer(app, name string) (string, error)
	// Exists: channel here is there, not archived.
	Exists(here string) bool
	// Mirror makes a channel here named name, for B's channel: app among its people beside the
	// default ones, a session of o in it, woken only by what names it. Its ID.
	Mirror(ctx context.Context, app, name string, o Offer) (string, error)
	// Nick is what the agent in channel here is called by ("" none in it).
	Nick(here string) string
	// Speak says text in channel here as user (its ID and name at B) of app: a login of app
	// here, made if new. id: the input's own ID, the same for the same message of B.
	Speak(ctx context.Context, app, here, user, name, text, id string) error
	// Stop stops the turn of the agent in channel here, asked by user (its ID and name at B) of
	// app: as that login may here.
	Stop(ctx context.Context, app, here, user, name string) error
	// Answer answers the ask that is message seq of channel here, as user (its ID and name at
	// B) of app may here: by this Iridium's own rules of who answers what.
	Answer(ctx context.Context, app, here string, seq int64, user, name string, ans api.CardAnswer) error
	// Origin is this Iridium's own address as others reach it ("" none). Back makes B (app here,
	// from before, or name) an app with a TOKEN of its own here, logins approved as its logins:
	// the app and that TOKEN, for B to link back with.
	Origin() string
	Back(app, name string, logins []api.PairLogin) (id, token string, err error)
	// Face is this Iridium's own face, an image (nil none set); OfferFace, the face of what o
	// offers (its role's; nil none).
	Face() []byte
	OfferFace(o Offer) []byte
	// PeerFace gives app, B as an app here, B's own face; UserFace gives user (its ID at B), a
	// login of app here, the face it has at B.
	PeerFace(app string, img []byte) error
	UserFace(app, user string, img []byte) error
	// Follow tells f each message of a channel here from after sn on, as it begins, changes and
	// is said, till ctx ends.
	Follow(ctx context.Context, sn int64, f func(Said))
	// Last is the sn Follow hears from now on with.
	Last() int64
}

// Said is a message of a channel here, as Follow tells it, live (as a page hears it: from when
// it begins, as it changes): its event's sn, the channel, the message's number there, who said it
// (Satori's user id: agent:<session> for an agent), what it is (the event's _data.kind: said or
// work while live, progress or reply once said, user…) and its content.
type Said struct {
	SN      int64
	Channel string
	ID      string
	Author  string
	Kind    string
	Content string
	// Type: "created", "updated" (the whole of it as it is now) or "deleted". Writing: its
	// words are still being written. Input: what it was sent as (an agent's words on their way
	// to the channel: "t:…"). Passing: one of a message as it changes, another follows soon.
	Type    string
	Writing bool
	Input   string
	Passing bool
	// Of an ask (Kind "ask"): Ask, the ask itself while it is open (api.Ask); Asked, what it
	// asked, and Answer, how it went (channel.Asked, channel.Answer); ForApp and ForUser, whose
	// turn raised it: a login of that app here, the user it is at that app's own Iridium.
	Ask, Asked, Answer json.RawMessage
	ForApp, ForUser    string
}

// Heartbeats.
var (
	// PingEvery: the app's PING (B closes a stream silent for 60 s).
	PingEvery = 10 * time.Second
	// DeadAfter: nothing from B for this long, the stream is dialed again.
	DeadAfter = 45 * time.Second
	// AskAgain: how often a login B has not approved yet is asked for again.
	AskAgain = 30 * time.Second
	// BackoffMax: the longest wait between dials.
	BackoffMax = 30 * time.Second
)

// Manager runs the links kept at a path: each its event stream from B and its hearing of the
// mirrors here, from Start till Close.
type Manager struct {
	path  string
	local Local
	logf  func(string, ...any)
	hc    *http.Client

	mu     sync.Mutex
	links  []Link
	status map[string]*status   // by link: how it stands now (not kept)
	faces  map[string]string    // by link and whose: the face last carried over (its hash; not kept)
	faceAt map[string]time.Time // by link and user of B: when B was last asked for its face
	run    map[string]func()    // by link: stops its runner
	ctx    context.Context
	stop   context.CancelFunc
	wg     sync.WaitGroup
	// OnTokens, if set, is told when the TOKENs kept change (the server masks them).
	OnTokens func()
	// OnChange, if set, is told when what List says of a link changed (its pairing, its stream
	// up or down, a login's state at B).
	OnChange func()
}

// changed tells OnChange.
func (m *Manager) changed() {
	if m.OnChange != nil {
		m.OnChange()
	}
}

type status struct {
	connected bool
	err       string
	logins    map[string]string // offered login: its state at B
}

// New is the links kept at path (a file in the state directory; "" none kept), not running.
func New(path string, local Local, logf func(string, ...any)) (*Manager, error) {
	if logf == nil {
		logf = log.Printf
	}
	ls, err := load(path)
	m := &Manager{path: path, local: local, logf: logf, links: ls, status: map[string]*status{}, faces: map[string]string{}, faceAt: map[string]time.Time{}, run: map[string]func(){},
		hc: &http.Client{Timeout: 30 * time.Second}}
	return m, err
}

// Start runs every link kept.
func (m *Manager) Start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop != nil {
		return
	}
	m.ctx, m.stop = context.WithCancel(context.Background())
	for _, l := range m.links {
		m.startLocked(l.ID)
	}
}

// Close stops every link and waits for them.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.stop != nil {
		m.stop()
	}
	m.mu.Unlock()
	m.wg.Wait()
	m.mu.Lock()
	m.stop, m.run = nil, map[string]func(){}
	m.mu.Unlock()
}

// Restart stops every link and runs them again from what is kept: a daemon's restart, as far as
// the links go; each dials B anew and resumes from the event it had last.
func (m *Manager) Restart() {
	m.Close()
	if ls, err := load(m.path); err == nil && m.path != "" {
		m.mu.Lock()
		m.links = ls
		m.mu.Unlock()
	}
	m.Start()
}

func (m *Manager) startLocked(id string) {
	if m.stop == nil {
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.run[id] = cancel
	m.status[id] = &status{logins: map[string]string{}}
	m.wg.Add(2)
	go func() { defer m.wg.Done(); m.dial(ctx, id) }()
	go func() { defer m.wg.Done(); m.follow(ctx, id) }()
}

// List is the links as given out: no TOKEN.
func (m *Manager) List() []View {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []View{}
	for _, l := range m.links {
		v := l.view()
		if st := m.status[l.ID]; st != nil {
			v.Connected = st.connected
			if v.Error == "" {
				v.Error = st.err
			}
			for i := range v.Offered {
				v.Offered[i].State = st.logins[v.Offered[i].Login]
			}
		}
		out = append(out, v)
	}
	return out
}

// Add keeps l (Check's) and runs it: its view. What this Iridium says from now on is what it
// hears of the mirrors.
func (m *Manager) Add(l Link) (View, error) {
	l.Local = m.local.Last()
	m.mu.Lock()
	m.links = append(m.links, l)
	err := save(m.path, m.links)
	if err != nil {
		m.links = m.links[:len(m.links)-1]
		m.mu.Unlock()
		return View{}, err
	}
	m.startLocked(l.ID)
	m.mu.Unlock()
	if m.OnTokens != nil {
		m.OnTokens()
	}
	return l.view(), nil
}

// Remove stops link id and forgets it (its TOKEN with it). The mirrors here and B's app stay, as
// channels and an app as any.
func (m *Manager) Remove(id string) error {
	m.mu.Lock()
	i := slices.IndexFunc(m.links, func(l Link) bool { return l.ID == id })
	if i < 0 {
		m.mu.Unlock()
		return ErrNoLink
	}
	if stop := m.run[id]; stop != nil {
		stop()
	}
	delete(m.run, id)
	delete(m.status, id)
	m.links = slices.Delete(slices.Clone(m.links), i, i+1)
	err := save(m.path, m.links)
	m.mu.Unlock()
	if m.OnTokens != nil {
		m.OnTokens()
	}
	return err
}

// Tokens are the TOKENs kept, by link: the server masks them wherever it shows text.
func (m *Manager) Tokens() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for _, l := range m.links {
		if l.Token != "" {
			out[l.ID] = l.Token
		}
	}
	return out
}

// get is link id as kept now.
func (m *Manager) get(id string) (Link, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.links {
		if l.ID == id {
			l.Offered = slices.Clone(l.Offered)
			l.Mirrors = slices.Clone(l.Mirrors)
			return l, true
		}
	}
	return Link{}, false
}

// change changes link id by f and keeps it (keep: written to the file now).
func (m *Manager) change(id string, keep bool, f func(l *Link)) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.links {
		if m.links[i].ID == id {
			f(&m.links[i])
			if keep {
				if err := save(m.path, m.links); err != nil {
					m.logf("link %s: %v", id, err)
				}
			}
			return true
		}
	}
	return false
}

// state sets how link id stands.
func (m *Manager) state(id string, f func(st *status)) {
	m.mu.Lock()
	st := m.status[id]
	if st == nil {
		m.mu.Unlock()
		return
	}
	was := fmt.Sprint(st.connected, st.err, st.logins)
	f(st)
	same := was == fmt.Sprint(st.connected, st.err, st.logins)
	m.mu.Unlock()
	if !same {
		m.changed()
	}
}

// ---- B's events ----

// dial keeps link id's event stream from B up till ctx ends: IDENTIFY with the sn kept, PING
// every PingEvery, dialed again with a growing wait when it drops.
func (m *Manager) dial(ctx context.Context, id string) {
	if !m.paired(ctx, id) {
		return
	}
	wait := time.Second
	for ctx.Err() == nil {
		m.backOwed(ctx, id)
		up, err := m.stream(ctx, id)
		if ctx.Err() != nil {
			break
		}
		m.state(id, func(st *status) {
			st.connected = false
			if err != nil {
				st.err = err.Error()
			}
		})
		if err != nil {
			m.logf("link %s: %v", id, err)
		}
		if up {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, BackoffMax)
	}
	// Where it got to, kept as it stops.
	m.change(id, true, func(*Link) {})
}

// ---- pairing ----

// PairEvery is how often a pairing waiting for a person at B is asked after.
var PairEvery = 2 * time.Second

// Pair asks B to pair link id again, one whose pairing ended (denied, expired, refused).
func (m *Manager) Pair(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.links, func(l Link) bool { return l.ID == id })
	if i < 0 {
		return ErrNoLink
	}
	l := &m.links[i]
	if l.Token != "" || l.Pair == nil || l.Pair.State == "" {
		return bad("link %s is paired, or its pairing waits", id)
	}
	l.Pair = nil
	if err := save(m.path, m.links); err != nil {
		return err
	}
	if stop := m.run[id]; stop != nil {
		stop()
	}
	m.startLocked(id)
	return nil
}

// paired gets link id its TOKEN, one that has none: it asks B to pair (the offered logins with
// it), keeps the code B gives for a person here to read to one there, and asks after it till a
// person at B answers. False: ctx ended, or the pairing ended without a TOKEN (kept so: Pair).
func (m *Manager) paired(ctx context.Context, id string) bool {
	wait := time.Second
	for ctx.Err() == nil {
		l, ok := m.get(id)
		if !ok {
			return false
		}
		if l.Token != "" {
			return true
		}
		if l.Pair != nil && l.Pair.State != "" {
			return false
		}
		var err error
		pause := PairEvery
		if l.Pair == nil {
			err = m.pairAsk(ctx, l)
			pause = 0
		} else {
			err = m.pairAfter(ctx, l)
		}
		if ctx.Err() != nil {
			return false
		}
		if err != nil {
			m.state(id, func(st *status) { st.err = err.Error() })
			m.logf("link %s: pairing: %v", id, err)
			pause, wait = wait, min(wait*2, BackoffMax)
		} else {
			m.state(id, func(st *status) { st.err = "" })
			wait = time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
	return false
}

// pairAsk asks B to pair l: what B answers kept (the request and its code), or that it refused.
// An error: B not reached, or busy (asked again).
func (m *Manager) pairAsk(ctx context.Context, l Link) error {
	req := api.PairRequest{Name: l.As, Type: "iridium", Program: "Iridium", Back: m.local.Origin()}
	for _, o := range l.Offered {
		req.Logins = append(req.Logins, api.PairLogin{ID: o.Login, Name: o.Login})
	}
	var got api.Pairing
	err := m.open(ctx, http.MethodPost, l.URL+"/v1/internal/pair", req, &got)
	var e *apiError
	switch {
	case errors.As(err, &e) && e.Code != "too_many_pending" && e.Status >= 400 && e.Status < 500:
		m.change(l.ID, true, func(l *Link) { l.Pair = &Pair{State: "refused", Error: e.Error()} })
		m.changed()
		return nil
	case err != nil:
		return err
	case got.Request == "":
		return errors.New("B gave no pairing request: not an Iridium at " + l.URL + "?")
	}
	m.change(l.ID, true, func(l *Link) { l.Pair = &Pair{Request: got.Request, Code: got.Code} })
	m.changed()
	return nil
}

// pairAfter asks how l's pairing stands at B: allowed, its TOKEN kept (given once); ended, kept so.
func (m *Manager) pairAfter(ctx context.Context, l Link) error {
	var st api.PairState
	err := m.open(ctx, http.MethodGet, l.URL+"/v1/internal/pair/"+url.PathEscape(l.Pair.Request), nil, &st)
	var e *apiError
	if errors.As(err, &e) && e.Code == "no_such_request" {
		st, err = api.PairState{Status: "expired"}, nil
	}
	if err != nil {
		return err
	}
	switch st.Status {
	case "allowed":
		if st.Token == "" {
			return errors.New("B allowed the pairing and gave no TOKEN")
		}
		m.change(l.ID, true, func(l *Link) { l.Token, l.Pair, l.Back = st.Token, nil, st.Back })
		m.changed()
		if m.OnTokens != nil {
			m.OnTokens()
		}
	case "denied", "expired":
		m.change(l.ID, true, func(l *Link) { l.Pair = &Pair{State: st.Status} })
		m.changed()
	}
	return nil
}

// open calls B at u with no TOKEN (its pairing routes): its answer into out.
func (m *Manager) open(ctx context.Context, method, u string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := m.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		return &apiError{Status: resp.StatusCode, Code: e.Code, Msg: e.Message}
	}
	return json.Unmarshal(raw, out)
}

// stream is one connection of link id's event stream, till it drops or ctx ends; up: it got as
// far as READY.
func (m *Manager) stream(ctx context.Context, id string) (up bool, err error) {
	l, ok := m.get(id)
	if !ok {
		return false, ErrNoLink
	}
	ws, _, err := websocket.Dial(ctx, wsURL(l.URL)+"/v1/events", &websocket.DialOptions{
		HTTPClient: m.hc, HTTPHeader: http.Header{"Authorization": {"Bearer " + l.Token}}})
	if err != nil {
		return false, fmt.Errorf("dial %s: %w", l.URL, err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(16 << 20)
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := send(sctx, ws, satori.OpIdentify, satori.Identify{Token: l.Token, SN: l.SN}); err != nil {
		return false, err
	}
	rctx, rcancel := context.WithTimeout(sctx, DeadAfter)
	_, b, err := ws.Read(rctx)
	rcancel()
	if err != nil {
		if s := websocket.CloseStatus(err); s == 4004 {
			return false, errors.New("B refused the TOKEN")
		}
		return false, err
	}
	var sig satori.Signal
	var ready satori.Ready
	if json.Unmarshal(b, &sig) != nil || sig.Op != satori.OpReady || json.Unmarshal(sig.Body, &ready) != nil {
		return false, errors.New("no READY from B")
	}
	own := map[string]bool{}
	for _, lg := range ready.Logins {
		if lg.User != nil {
			own[lg.User.ID] = true
		}
	}
	m.state(id, func(st *status) { st.connected, st.err = true, "" })
	// Its offered logins asked for (B approves a new one once), then again while they wait.
	ask := make(chan struct{}, 1)
	ask <- struct{}{}
	go func() {
		t := time.NewTicker(PingEvery)
		defer t.Stop()
		last := time.Time{}
		for {
			select {
			case <-sctx.Done():
				return
			case <-ask:
				m.askLogins(sctx, id)
				m.showFaces(sctx, id, true)
				last = time.Now()
			case <-t.C:
				if send(sctx, ws, satori.OpPing, struct{}{}) != nil {
					cancel()
					return
				}
				if time.Since(last) >= AskAgain && m.waiting(id) {
					m.askLogins(sctx, id)
					m.showFaces(sctx, id, false)
					last = time.Now()
				}
			}
		}
	}()
	for {
		rctx, rcancel := context.WithTimeout(sctx, DeadAfter)
		_, b, err := ws.Read(rctx)
		rcancel()
		if err != nil {
			if ctx.Err() != nil {
				return true, nil
			}
			return true, fmt.Errorf("stream: %w", err)
		}
		var sig satori.Signal
		if json.Unmarshal(b, &sig) != nil || sig.Op != satori.OpEvent {
			continue
		}
		var ev satori.Event
		if json.Unmarshal(sig.Body, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "login-added", "login-updated":
			if ev.Login != nil && ev.Login.User != nil {
				own[ev.Login.User.ID] = true
			}
			select {
			case ask <- struct{}{}:
			default:
			}
		case "message-created":
			m.heard(sctx, id, ev, own)
		case "interaction/button":
			m.pressed(sctx, id, ev)
		}
		// How far it got, kept in memory; written with what it wrote, and as it stops.
		m.change(id, false, func(l *Link) { l.SN = max(l.SN, ev.SN) })
	}
}

// heard writes ev, a message of B's channel as one of the offered logins hears it, into that
// channel's mirror here (made the first time): not one of this app's own logins' (what this
// Iridium said there), not one written before (Mirror.Heard).
func (m *Manager) heard(ctx context.Context, id string, ev satori.Event, own map[string]bool) {
	if ev.Login == nil || ev.Login.User == nil || ev.Channel == nil || ev.Message == nil || ev.User == nil {
		return
	}
	login, ch := ev.Login.User.ID, ev.Channel.ID
	l, ok := m.get(id)
	if !ok {
		return
	}
	o, offered := l.offer(login)
	if !offered || own[ev.User.ID] {
		return
	}
	if _, ok := l.offer(ev.User.ID); ok {
		return
	}
	if kind := kindOf(ev); kind != "" && kind != "user" && kind != "progress" && kind != "reply" {
		return // asks, errors, B's own lines: not in this path
	}
	n, err := strconv.ParseInt(ev.Message.ID, 10, 64)
	if err != nil || n <= 0 {
		return
	}
	mir := l.mirror(ch, login)
	if mir != nil && n <= mir.Heard {
		return
	}
	app, err := m.local.Peer(l.App, l.Name)
	if err != nil {
		m.logf("link %s: B as an app here: %v", id, err)
		return
	}
	if app != l.App {
		m.change(id, true, func(l *Link) { l.App = app })
	}
	here := ""
	if mir != nil && m.local.Exists(mir.Here) {
		here = mir.Here
	}
	if here == "" {
		mctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		name := ev.Channel.Name
		if name == "" {
			name = l.Name
		}
		here, err = m.local.Mirror(mctx, app, name, o)
		cancel()
		if err != nil {
			m.logf("link %s: a channel here for %s: %v", id, ch, err)
			return
		}
		m.logf("link %s: B's channel %s as %s hears it is %s here", id, ch, login, here)
		m.change(id, true, func(l *Link) {
			if mm := l.mirror(ch, login); mm != nil {
				mm.Here, mm.Sent = here, 0
				return
			}
			l.Mirrors = append(l.Mirrors, Mirror{Channel: ch, Login: login, Here: here})
		})
	}
	text := FromB(ev.Message.Content, login, m.local.Nick(here))
	if strings.TrimSpace(text) != "" {
		m.userFace(ctx, l, login, app, ev.User.ID)
		name := ev.User.Name
		if name == "" {
			name = ev.User.ID
		}
		if err := m.local.Speak(ctx, app, here, ev.User.ID, name, text, inputID(id, ch, login, n)); err != nil {
			m.logf("link %s: B's message %s/%d here: %v", id, ch, n, err)
			return
		}
	}
	m.change(id, true, func(l *Link) {
		if mm := l.mirror(ch, login); mm != nil {
			mm.Heard = max(mm.Heard, n)
		}
		l.SN = max(l.SN, ev.SN)
	})
}

// pressed: someone at B pressed a button of a message one of the offered logins wrote there
// (B's internal/button "far:…"): "stop" stops that login's agent in the channel's mirror here,
// as the one who pressed it may here.
func (m *Manager) pressed(ctx context.Context, id string, ev satori.Event) {
	if ev.Login == nil || ev.Login.User == nil || ev.Channel == nil || ev.Button == nil || ev.User == nil {
		return
	}
	l, ok := m.get(id)
	if !ok || l.App == "" {
		return
	}
	mir := l.mirror(ev.Channel.ID, ev.Login.User.ID)
	if mir == nil || !m.local.Exists(mir.Here) {
		return
	}
	name := ev.User.Name
	if name == "" {
		name = ev.User.ID
	}
	switch ev.Button.ID {
	case "stop":
		sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := m.local.Stop(sctx, l.App, mir.Here, ev.User.ID, name); err != nil {
			m.logf("link %s: %s stops the agent of %s: %v", id, ev.User.ID, mir.Here, err)
		}
	case "answer":
		// Its message at B, the ask's here.
		if ev.Message == nil || ev.XData == nil || ev.XData.Answer == nil {
			return
		}
		for n, b := range mir.Asks {
			if b != ev.Message.ID {
				continue
			}
			sctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			if err := m.local.Answer(sctx, l.App, mir.Here, n, ev.User.ID, name, *ev.XData.Answer); err != nil {
				m.logf("link %s: %s answers ask %s/%d: %v", id, ev.User.ID, mir.Here, n, err)
			}
			return
		}
	}
}

func kindOf(ev satori.Event) string {
	if ev.XData == nil {
		return ""
	}
	return ev.XData.Kind
}

// inputID is the input's ID for B's message n of channel ch as login heard it by link id: a UUID
// of them, the same each time.
func inputID(id, ch, login string, n int64) string {
	h := sha256.Sum256([]byte(id + "\x00" + ch + "\x00" + login + "\x00" + strconv.FormatInt(n, 10)))
	x := hex.EncodeToString(h[:16])
	return x[0:8] + "-" + x[8:12] + "-" + x[12:16] + "-" + x[16:20] + "-" + x[20:32]
}

// waiting: one of link id's logins is not approved at B yet.
func (m *Manager) waiting(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.status[id]
	if st == nil {
		return false
	}
	for _, v := range st.logins {
		if v != "ok" {
			return true
		}
	}
	return false
}

// askLogins speaks at B as each offered login of link id not approved there yet (login.get): a
// new one is a login B's people approve once (login_pending); each one's state kept.
func (m *Manager) askLogins(ctx context.Context, id string) {
	l, ok := m.get(id)
	if !ok {
		return
	}
	for _, o := range l.Offered {
		m.mu.Lock()
		st := m.status[id]
		done := st != nil && st.logins[o.Login] == "ok"
		m.mu.Unlock()
		if done {
			continue
		}
		state := "ok"
		if err := m.call(ctx, l, o.Login, "login.get", map[string]any{}, nil); err != nil {
			state = err.Error()
			var e *apiError
			if errors.As(err, &e) && e.Code == "login_pending" {
				state = "pending"
			}
		}
		m.state(id, func(st *status) { st.logins[o.Login] = state })
	}
}

// backOwed hands B the TOKEN it links back with, where link id's pairing was allowed with logins
// B offers here in turn (docs/link.md "双向"): B is made an app here with a TOKEN, those logins
// approved, and told it over this link's own TOKEN. B not reached: owed still, tried at the next
// dial; B refusing it (it forgot what it offered: restarted since): not owed any more.
func (m *Manager) backOwed(ctx context.Context, id string) {
	l, ok := m.get(id)
	if !ok || len(l.Back) == 0 || l.Token == "" {
		return
	}
	app, tok, err := m.local.Back(l.App, l.Name, l.Back)
	if err != nil {
		m.logf("link %s: B as an app with a TOKEN here: %v", id, err)
		return
	}
	if app != l.App {
		m.change(id, true, func(l *Link) { l.App = app })
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"token": tok})
	err = m.sendB(ctx, l, http.MethodPost, "/v1/internal/pair/back", "application/json", body)
	var e *apiError
	if err != nil && !(errors.As(err, &e) && e.Status >= 400 && e.Status < 500) {
		m.logf("link %s: B's TOKEN here not handed over yet: %v", id, err)
		return
	}
	if err != nil {
		m.logf("link %s: B did not take its TOKEN here: %v", id, err)
	} else {
		m.logf("link %s: B links back as %d logins", id, len(l.Back))
	}
	m.change(id, true, func(l *Link) { l.Back = nil })
	m.changed()
}

// ---- faces ----

// A link carries faces both ways (kumo, 2026-12-05): this Iridium's own face is its app's at B,
// and an offered role's face its login's there; B's own face is its app's here, and the face of
// one who speaks at B that login's here. Each is carried once, and again when it changes.

// faceNew: img is not what was last carried over as key (and is from now on).
func (m *Manager) faceNew(key string, img []byte) bool {
	sum := sha256.Sum256(img)
	h := hex.EncodeToString(sum[:8])
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.faces[key] == h {
		return false
	}
	m.faces[key] = h
	return true
}

// faceLost: key was not carried over after all (tried again the next time).
func (m *Manager) faceLost(key string) {
	m.mu.Lock()
	delete(m.faces, key)
	m.mu.Unlock()
}

// PeerOf is the app here that the Iridium is whose channel is mirrored as channel here ("" here
// is no mirror): what that Iridium, linked back, is not to hear again (it would mirror its own
// channel's mirror, and so on).
func (m *Manager) PeerOf(here string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.links {
		if l.App != "" && slices.ContainsFunc(l.Mirrors, func(x Mirror) bool { return x.Here == here }) {
			return l.App
		}
	}
	return ""
}

// Faces carries this Iridium's faces over the links that are up again: one of them changed.
func (m *Manager) Faces() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop == nil || m.ctx.Err() != nil {
		return
	}
	for id, st := range m.status {
		if st.connected {
			m.wg.Go(func() { m.showFaces(m.ctx, id, false) })
		}
	}
}

// showFaces carries over what link id's stream being up lets it: this Iridium's face and its
// approved logins' to B, and (peer) B's own face to its app here.
func (m *Manager) showFaces(ctx context.Context, id string, peer bool) {
	l, ok := m.get(id)
	if !ok || l.Token == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if img := m.local.Face(); len(img) > 0 && m.faceNew(id+" own", img) {
		body, _ := json.Marshal(map[string]string{"avatar": base64.StdEncoding.EncodeToString(img)})
		if err := m.put(ctx, l, "/v1/internal/me/profile", "application/json", body); err != nil {
			m.faceLost(id + " own")
			m.logf("link %s: this Iridium's face at B: %v", id, err)
		}
	}
	for _, o := range l.Offered {
		m.mu.Lock()
		st := m.status[id]
		approved := st != nil && st.logins[o.Login] == "ok"
		m.mu.Unlock()
		img := m.local.OfferFace(o)
		key := id + " login " + o.Login
		if !approved || len(img) == 0 || !m.faceNew(key, img) {
			continue
		}
		if err := m.put(ctx, l, "/v1/internal/me/logins/"+url.PathEscape(o.Login)+"/avatar", http.DetectContentType(img), img); err != nil {
			m.faceLost(key)
			m.logf("link %s: %s's face at B: %v", id, o.Login, err)
		}
	}
	if !peer {
		return
	}
	// B's own, which it gives anyone (a server's face); none set there, none here.
	img, err := m.image(ctx, l, "/v1/internal/face")
	if err != nil || len(img) == 0 || !m.faceNew(id+" peer", img) {
		return
	}
	app, err := m.local.Peer(l.App, l.Name)
	if err == nil {
		if app != l.App {
			m.change(id, true, func(l *Link) { l.App = app })
		}
		err = m.local.PeerFace(app, img)
	}
	if err != nil {
		m.faceLost(id + " peer")
		m.logf("link %s: B's face here: %v", id, err)
	}
}

// faceAgain: how long the face of one who speaks at B is taken as it was, before B is asked again.
const faceAgain = time.Hour

// userFace gives user, one who spoke at B as login hears it, the face it has there (B's user.get:
// its address there, with its version in it) as that login's of app here: asked once, and again
// an hour on; taken over when its address is another.
func (m *Manager) userFace(ctx context.Context, l Link, login, app, user string) {
	key := l.ID + " user " + user
	m.mu.Lock()
	at, asked := m.faceAt[key]
	if !asked || time.Since(at) >= faceAgain {
		m.faceAt[key] = time.Now()
	}
	m.mu.Unlock()
	if asked && time.Since(at) < faceAgain {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var u satori.User
	if err := m.call(ctx, l, login, "user.get", map[string]any{"user_id": user}, &u); err != nil || u.Avatar == "" {
		return
	}
	if !m.faceNew(key, []byte(u.Avatar)) {
		return
	}
	img, err := m.image(ctx, l, u.Avatar)
	if err == nil && len(img) > 0 {
		err = m.local.UserFace(app, user, img)
	}
	if err != nil {
		m.faceLost(key)
		m.logf("link %s: %s's face here: %v", l.ID, user, err)
	}
}

// maxFace is the most of an image taken from B.
const maxFace = 4 << 20

// image is the image at ref of B: a path there (asked with the TOKEN), or a data: URL. An
// address elsewhere is not asked: B names only what is its own. None there: nil.
func (m *Manager) image(ctx context.Context, l Link, ref string) ([]byte, error) {
	if rest, ok := strings.CutPrefix(ref, "data:"); ok {
		head, data, _ := strings.Cut(rest, ",")
		if !strings.HasSuffix(head, ";base64") || len(data) > maxFace*4/3+4 {
			return nil, errors.New("a data: URL not an image in base64")
		}
		return base64.StdEncoding.DecodeString(data)
	}
	if !strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "//") {
		return nil, errors.New("not an address of B's own")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.URL+ref, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+l.Token)
	resp, err := m.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &apiError{Status: resp.StatusCode}
	}
	img, err := io.ReadAll(io.LimitReader(resp.Body, maxFace+1))
	if err == nil && len(img) > maxFace {
		err = errors.New("too large")
	}
	return img, err
}

// put sends body to path of B as link l's app.
func (m *Manager) put(ctx context.Context, l Link, path, ct string, body []byte) error {
	return m.sendB(ctx, l, http.MethodPut, path, ct, body)
}

// sendB sends body to path of B as link l's app, by method.
func (m *Manager) sendB(ctx context.Context, l Link, method, path, ct string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, method, l.URL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer "+l.Token)
	resp, err := m.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Code    string `json:"code"`
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		return &apiError{Status: resp.StatusCode, Code: cmp.Or(e.Code, e.Error), Msg: e.Message}
	}
	return nil
}

// apiError is a refusal by B.
type apiError struct {
	Status int
	Code   string
	Msg    string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("B: %d %s %s", e.Status, e.Code, e.Msg)
}

// call calls B's Satori method as login of link l: its answer into out.
func (m *Manager) call(ctx context.Context, l Link, login, method string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.URL+"/v1/"+method, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+l.Token)
	req.Header.Set(satori.HeaderPlatform, satori.Platform)
	req.Header.Set(satori.HeaderUser, login)
	resp, err := m.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		return &apiError{Status: resp.StatusCode, Code: e.Code, Msg: e.Message}
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func send(ctx context.Context, ws *websocket.Conn, op int, body any) error {
	b, err := json.Marshal(map[string]any{"op": op, "body": body})
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return ws.Write(wctx, websocket.MessageText, b)
}

// wsURL is an http(s) address as ws(s).
func wsURL(u string) string {
	if rest, ok := strings.CutPrefix(u, "https://"); ok {
		return "wss://" + rest
	}
	return "ws://" + strings.TrimPrefix(u, "http://")
}

// ---- back to B ----

// carried is a message of a mirror as it is at B: B's message for it, what it was last given,
// whether its words are sent there.
type carried struct {
	b       string
	content string
	sent    bool
}

// follow hears the mirrors of link id here till ctx ends: what an agent says in one (its words
// in a turn, as they are written, and the work it does) is a message of B's channel by the login
// it is offered as, from when it begins: written there live (B's message.create with
// _data.writing, message.update as it grows), sent once it is whole here, its work changed after
// (docs/link.md "实时"). Nothing else goes back: not what B's people said (written here from B),
// not errors or Iridium's lines.
func (m *Manager) follow(ctx context.Context, id string) {
	l, ok := m.get(id)
	if !ok {
		return
	}
	from := l.Local
	if from == 0 {
		from = m.local.Last()
	}
	live := map[string]*carried{} // "here seq": Follow's goroutine's alone
	m.local.Follow(ctx, from, func(s Said) {
		if !s.Passing {
			m.change(id, false, func(l *Link) { l.Local = max(l.Local, s.SN) })
		}
		if !strings.HasPrefix(s.Author, "agent:") {
			return
		}
		switch s.Kind {
		case "said", "work", "progress", "reply", "ask":
		default:
			return
		}
		l, ok := m.get(id)
		if !ok {
			return
		}
		mir := l.mirrorHere(s.Channel)
		if mir == nil {
			return
		}
		n, err := strconv.ParseInt(s.ID, 10, 64)
		if err != nil || n <= 0 {
			return
		}
		if s.Kind == "ask" {
			m.asked(ctx, l, *mir, n, s)
			return
		}
		key := s.Channel + " " + s.ID
		c := live[key]
		ch, login := mir.Channel, mir.Login
		if s.Type == "deleted" {
			if c != nil {
				delete(live, key)
				if err := m.callB(ctx, l, login, "message.delete", map[string]any{"channel_id": ch, "message_id": c.b}); err != nil {
					m.logf("link %s: message %s/%d taken back at B's channel %s: %v", id, s.Channel, n, ch, err)
				}
			}
			return
		}
		if c == nil && n <= mir.Sent {
			return // said there before (a restart): what it does after is not followed
		}
		words, work, running := ToBLive(s.Content)
		// Whole here: its words written, and said in the mirror as the agent's (a message still
		// "t:…" is its words on their way there); one of no words, when its work is over.
		whole := !s.Writing && !strings.HasPrefix(s.Input, "t:")
		if words == "" {
			whole = !running
		}
		content := words + work
		if c == nil {
			if content == "" {
				return
			}
			var made []satori.Message
			err := m.callB(ctx, l, login, "message.create", map[string]any{"channel_id": ch, "content": content, "_data": map[string]any{"writing": true}}, &made)
			if err != nil || len(made) == 0 || made[0].ID == "" {
				m.logf("link %s: message %s/%d to B's channel %s: %v", id, s.Channel, n, ch, err)
				return
			}
			// It speaks again: what it said before in this channel has its work done by now.
			for k, o := range live {
				if o.sent && strings.HasPrefix(k, s.Channel+" ") {
					delete(live, k)
				}
			}
			c = &carried{b: made[0].ID, content: content}
			live[key] = c
			if !whole {
				return
			}
		}
		if c.sent && words == "" {
			return // B keeps its words; without them here there is nothing to say of it
		}
		if c.content == content && (c.sent || !whole) {
			return
		}
		err = m.callB(ctx, l, login, "message.update", map[string]any{"channel_id": ch, "message_id": c.b, "content": content,
			"_data": map[string]any{"writing": !whole && !c.sent}})
		if err != nil {
			m.logf("link %s: message %s/%d at B's channel %s: %v", id, s.Channel, n, ch, err)
			var e *apiError
			if errors.As(err, &e) && e.Status < 500 {
				delete(live, key) // B has it no more
			}
			return
		}
		c.content = content
		if whole && !c.sent {
			c.sent = true
			m.change(id, true, func(l *Link) {
				if mm := l.mirrorHere(s.Channel); mm != nil {
					mm.Sent = max(mm.Sent, n)
				}
			})
		}
		// Sent, it may still be given work (the agent's next calls are this message's): kept
		// till that is over, or it speaks again.
		if c.sent && work != "" && !running {
			delete(live, key)
		}
		if len(live) > 256 {
			clear(live)
		}
	})
}

// asked carries an ask of the agent of mirror mir (message n here) to B: open, a message of B's
// channel by its login with the ask itself (B's message.create with _data.ask: a page there
// draws its card), for the one of B's people whose turn raised it, if it is one's; over, that
// message says how it went (message.update with _data.answer). Its answer comes back as B's
// interaction/button "answer" (pressed).
func (m *Manager) asked(ctx context.Context, l Link, mir Mirror, n int64, s Said) {
	b, open := mir.Asks[n]
	switch {
	case s.Type == "created" && len(s.Ask) > 0 && !open:
		data := map[string]any{"ask": s.Ask}
		if len(s.Asked) > 0 {
			data["asked"] = s.Asked
		}
		if s.ForApp == l.App && s.ForUser != "" {
			data["for"] = s.ForUser
		}
		var made []satori.Message
		err := m.callB(ctx, l, mir.Login, "message.create", map[string]any{"channel_id": mir.Channel, "content": satori.Escape(satori.Plain(satori.Parse(s.Content), nil)), "_data": data}, &made)
		if err != nil || len(made) == 0 || made[0].ID == "" {
			m.logf("link %s: ask %s/%d to B's channel %s: %v", l.ID, s.Channel, n, mir.Channel, err)
			return
		}
		m.change(l.ID, true, func(l *Link) {
			if mm := l.mirrorHere(s.Channel); mm != nil {
				if mm.Asks == nil {
					mm.Asks = map[int64]string{}
				}
				mm.Asks[n] = made[0].ID
			}
		})
	case s.Type != "created" && len(s.Ask) == 0 && open:
		data := map[string]any{}
		if len(s.Answer) > 0 {
			data["answer"] = s.Answer
		}
		if err := m.callB(ctx, l, mir.Login, "message.update", map[string]any{"channel_id": mir.Channel, "message_id": b, "_data": data}); err != nil {
			m.logf("link %s: ask %s/%d over at B's channel %s: %v", l.ID, s.Channel, n, mir.Channel, err)
		}
		// How it went may be told after it is over (the one who answered, noted once the agent
		// took the answer): kept till then; one no one answered, till many came after it.
		m.change(l.ID, true, func(l *Link) {
			mm := l.mirrorHere(s.Channel)
			if mm == nil {
				return
			}
			if len(s.Answer) > 0 {
				delete(mm.Asks, n)
			}
			for len(mm.Asks) > 32 {
				delete(mm.Asks, slices.Min(slices.Collect(maps.Keys(mm.Asks))))
			}
		})
	}
}

// callB is call, tried again a few times where B did not answer (not where it refused).
func (m *Manager) callB(ctx context.Context, l Link, login, method string, body any, out ...any) error {
	var err error
	for try := 0; ; try++ {
		var o any
		if len(out) > 0 {
			o = out[0]
		}
		err = m.call(ctx, l, login, method, body, o)
		if err == nil || ctx.Err() != nil || try >= 3 {
			return err
		}
		var e *apiError
		if errors.As(err, &e) && e.Status < 500 {
			return err // refused: not again
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(try+1) * 2 * time.Second):
		}
	}
}
