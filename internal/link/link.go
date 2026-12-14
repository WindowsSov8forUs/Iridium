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
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// Local is what a link needs of this Iridium (the server).
type Local interface {
	// Peer is B as an app here, named name: app (its ID, kept from before) if it is still there,
	// else a new one, whose TOKEN nobody is given.
	Peer(app, name string) (string, error)
	// Origin is this Iridium's own address as others reach it ("" none). Back makes B (app here,
	// from before, or name) an app with a TOKEN of its own here, logins approved as its logins:
	// the app and that TOKEN, for B to link back with.
	Origin() string
	Back(app, name string, logins []api.PairLogin) (id, token string, err error)
	// Face is this Iridium's own face, an image (nil none set).
	Face() []byte
	// PeerFace gives app, B as an app here, B's own face.
	PeerFace(app string, img []byte) error
	// Node is this Iridium's node ID (docs/node.md "身份"): its app at B has it for its ID.
	Node() string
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

// Manager runs the links kept at a path: each its event stream from B, from Start till Close.
type Manager struct {
	InitAccess func(Link, string) error
	// OnAccess runs after a link is initialized with access grants, with m.mu unlocked.
	OnAccess func(string)

	path  string
	local Local
	logf  func(string, ...any)
	hc    *http.Client

	backMu sync.Mutex // serializes issuing and saving the reverse TOKEN before sending it
	mu     sync.Mutex
	links         []Link
	legacyMasters map[string]string
	legacyDirty   bool
	status map[string]*status // by link: how it stands now (not kept)
	faces  map[string]string  // by link and whose: the face last carried over (its hash; not kept)
	run    map[string]func()  // by link: stops its runner
	ctx    context.Context
	stop   context.CancelFunc
	wg     sync.WaitGroup
	// OnTokens, if set, is told when the TOKENs kept change (the server masks them).
	OnTokens func()
	// OnChange, if set, is told when what List says of a link changed (its pairing, its stream
	// up or down, a login's state at B).
	OnChange func()
	// onEvent is told each event of each stream (Client.OnEvent).
	onEvent func(app string, ev satori.Event)
	// peers: the connection with each Iridium linked (peer.go); tr, hc's transport, on it.
	peers peers
	tr    *http.Transport
}

// changed tells OnChange.
func (m *Manager) changed() {
	if m.OnChange != nil {
		m.OnChange()
	}
}

type status struct {
	streaming bool
	err       string
	taken     bool              // B not an app here: its name another's (ErrNameTaken)
	logins    map[string]string // offered login: its state at B
	made      map[string]string // logins made at B as they spoke (Client.Register): what was carried
}

// New is the links kept at path (a file in the state directory; "" none kept), not running.
func New(path string, local Local, logf func(string, ...any)) (*Manager, error) {
	if logf == nil {
		logf = log.Printf
	}
	ls, legacyMasters, legacyDirty, err := load(path)
	m := &Manager{path: path, local: local, logf: logf, links: ls, legacyMasters: legacyMasters, legacyDirty: legacyDirty, status: map[string]*status{}, faces: map[string]string{}, run: map[string]func(){}}
	m.tr = m.transport()
	m.hc = &http.Client{Timeout: 30 * time.Second, Transport: m.tr}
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
	m.closePeers()
	m.wg.Wait()
	m.mu.Lock()
	m.stop, m.run = nil, map[string]func(){}
	m.mu.Unlock()
}

// Restart stops every link and runs them again from what is kept: a daemon's restart, as far as
// the links go; each dials B anew and resumes from the event it had last.
func (m *Manager) Restart() {
	m.Close()
	if ls, masters, dirty, err := load(m.path); err == nil && m.path != "" {
		m.mu.Lock()
		m.links, m.legacyMasters, m.legacyDirty = ls, masters, dirty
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
	m.wg.Go(func() { m.dial(ctx, id) })
}

// List is the links as given out: no TOKEN.
func (m *Manager) List() []View {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []View{}
	for _, l := range m.links {
		v := l.view()
		v.Connected = l.App != "" && m.PeerUp(l.App)
		if st := m.status[l.ID]; st != nil {
			v.Taken = st.taken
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

// Add keeps l (Check's) and runs it: its view. A link there was to the same address is replaced
// by it: B as an app here stays the new link's (linked again, B is the same Iridium: not a second
// app of its name).
func (m *Manager) Add(l Link) (View, error) {
	l.On = !l.ReceiveOnly
	if l.All {
		l.Groups = nil
	}
	if err := m.initialize(l, ""); err != nil {
		return View{}, err
	}
	m.mu.Lock()
	was := slices.Clone(m.links)
	// The same address; for one with none (it dials in), the same Iridium.
	if i := slices.IndexFunc(m.links, func(o Link) bool {
		return o.URL == l.URL && (l.URL != "" || o.App == l.App) || l.App != "" && o.App == l.App && (l.ReceiveOnly || o.ReceiveOnly)
	}); i >= 0 {
		old := m.links[i]
		if l.App == "" {
			l.App = old.App
		}
		if l.App == old.App {
			l.SN = old.SN
			if old.ReceiveOnly {
				l.ID = old.ID
			} else if l.ReceiveOnly {
				// A new incoming pairing renews the transport, not our independent offer.
				old.Token, old.URL = l.Token, l.URL
				l = old
			}
		}
		if stop := m.run[old.ID]; stop != nil {
			stop()
		}
		delete(m.run, old.ID)
		delete(m.status, old.ID)
		m.links = slices.Delete(slices.Clone(m.links), i, i+1)
	}
	m.links = append(m.links, l)
	err := save(m.path, m.links)
	if err != nil {
		m.links = was
		m.mu.Unlock()
		return View{}, err
	}
	m.startLocked(l.ID)
	m.mu.Unlock()
	if m.OnTokens != nil {
		m.OnTokens()
	}
	if m.OnAccess != nil && !l.ReceiveOnly && l.App != "" && l.Token != "" {
		m.OnAccess(l.ID)
	}
	return l.view(), nil
}

// Remove stops link id and forgets it (its TOKEN with it). B's app here stays, an app as any.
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

// Stop stops each link whose Iridium is app here, till RenameApp or Resume dials it again.
func (m *Manager) Stop(app string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.links {
		if app != "" && l.App == app {
			if stop := m.run[l.ID]; stop != nil {
				stop()
			}
			delete(m.run, l.ID)
		}
	}
}

// Resume dials again each link whose Iridium is app here that Stop stopped (app not renamed).
func (m *Manager) Resume(app string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.links {
		if app != "" && l.App == app && m.run[l.ID] == nil {
			m.startLocked(l.ID)
		}
	}
}

// RenameApp makes each link whose Iridium is app old here that of app next (its app renamed to
// its node ID, docs/node.md "身份"), kept; each such link is dropped and dialed again, nothing of
// how it stood before kept. Ok: one was.
func (m *Manager) RenameApp(old, next string) (bool, error) {
	m.mu.Lock()
	var ids []string
	was := slices.Clone(m.links)
	for i := range m.links {
		if old != "" && m.links[i].App == old {
			m.links[i].App = next
			ids = append(ids, m.links[i].ID)
		}
	}
	if len(ids) == 0 {
		m.mu.Unlock()
		m.closePeer(old)
		return false, nil
	}
	if err := save(m.path, m.links); err != nil {
		m.links = was
		m.mu.Unlock()
		return false, err
	}
	for _, id := range ids {
		if stop := m.run[id]; stop != nil {
			stop()
		}
		delete(m.run, id)
		delete(m.status, id)
		for _, k := range []string{id + " own", id + " peer"} {
			delete(m.faces, k)
		}
		m.startLocked(id)
	}
	m.mu.Unlock()
	// Canceling the local runner closes its outbound connection, but not one the peer dialed.
	m.closePeer(old)
	m.changed()
	return true, nil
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
		if l.BackToken != "" {
			out[l.ID+"_back"] = l.BackToken
		}
	}
	return out
}

// Get is link id as kept now (its TOKEN with it: never given out).
func (m *Manager) Get(id string) (Link, bool) { return m.get(id) }

// SetGroups makes gs (CheckGroups') the folder groups link id shares with B.
func (m *Manager) SetGroups(id string, gs []int64) error {
	return m.SetScope(id, api.ServerLinkPatch{Groups: &gs})
}

func (m *Manager) initialize(l Link, who string) error {
	if l.ReceiveOnly || l.App == "" || l.Token == "" || m.InitAccess == nil {
		return nil
	}
	return m.InitAccess(l, who)
}

func (m *Manager) UpgradeAccess() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.links {
		l := &m.links[i]
		if l.ReceiveOnly {
			continue
		}
		l.On = true
		if err := m.initialize(*l, ""); err != nil {
			return err
		}
	}
	return save(m.path, m.links)
}

// DropMasters migrates any legacy "master" entries from links.json via grant,
// then rewrites links.json without the removed master/masterName fields.
func (m *Manager) DropMasters(grant func(id, who string) error) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	masters := map[string]string{}
	for id, who := range m.legacyMasters {
		masters[id] = who
	}
	dirty := m.legacyDirty
	if m.path != "" {
		if b, err := os.ReadFile(m.path); err == nil {
			diskMasters, diskDirty := readLegacyMasters(b)
			if diskDirty {
				dirty = true
			}
			for id, who := range diskMasters {
				masters[id] = who
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
	}
	migrated := 0
	for id, who := range masters {
		if grant != nil {
			if err := grant(id, who); err != nil {
				return migrated, err
			}
		}
		migrated++
	}
	m.legacyMasters = nil
	m.legacyDirty = false
	if !dirty {
		return 0, nil
	}
	return migrated, save(m.path, m.links)
}

// Outgoing excludes transports used only to reach an incoming Link.
func (m *Manager) Outgoing(id string) (Link, bool) {
	l, ok := m.get(id)
	return l, ok && !l.ReceiveOnly
}

func (m *Manager) SetScope(id string, p api.ServerLinkPatch) error {
	var offered []Offer
	if p.Offered != nil {
		var err error
		offered, err = CheckOffers(*p.Offered)
		if err != nil {
			return err
		}
	}
	return m.edit(id, func(l *Link) {
		if p.Offered != nil {
			l.Offered = offered
		}

		if p.On != nil {
			l.On = *p.On
		}
		if p.Groups != nil {
			l.All = false
			l.Groups = slices.Clone(*p.Groups)
		}
		if p.All != nil {
			l.All = *p.All
		}
		if l.All {
			l.Groups = nil
		}
	})
}

func (m *Manager) AllowReturn(id string, scope Link) error {
	return m.edit(id, func(l *Link) {
		l.ReceiveOnly = false
		l.On, l.All, l.Groups, l.Offered = true, scope.All, scope.Groups, scope.Offered
	})
}

func (m *Manager) edit(id string, change func(*Link)) error {
	var err error
	if !m.change(id, false, func(l *Link) {
		was := *l
		change(l)
		if err = save(m.path, m.links); err != nil {
			*l = was
		}
	}) {
		return ErrNoLink
	}
	if err == nil {
		m.changed()
	}
	return err
}

// get is link id as kept now.
func (m *Manager) get(id string) (Link, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.links {
		if l.ID == id {
			l.Offered, l.Groups = slices.Clone(l.Offered), slices.Clone(l.Groups)
			return l, true
		}
	}
	return Link{}, false
}

// change changes link id by f and keeps it (keep: written to the file now).
func (m *Manager) change(id string, keep bool, f func(l *Link)) bool {
	return m.changeInit(id, keep, "", f)
}

func (m *Manager) changeInit(id string, keep bool, who string, f func(l *Link)) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.links {
		if m.links[i].ID == id {
			l := m.links[i]
			ready := l.App != "" && l.Token != ""
			f(&m.links[i])
			if !ready {
				if err := m.initialize(m.links[i], who); err != nil {
					m.links[i] = l
					m.logf("link access: %v", err)
					return false
				}
			}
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
	was := fmt.Sprint(st.streaming, st.err, st.taken, st.logins)
	f(st)
	same := was == fmt.Sprint(st.streaming, st.err, st.taken, st.logins)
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
	m.wg.Go(func() { m.drivePeer(ctx, id) })
	wait := time.Second
	for ctx.Err() == nil {
		next := m.peerNext()
		if m.Online(id) && m.backOwed(ctx, id) {
			up, err := m.stream(ctx, id)
			if ctx.Err() != nil {
				break
			}
			m.state(id, func(st *status) {
				st.streaming = false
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
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		case <-next: // their connection up: B is back
			wait = time.Second / 2
		}
		wait = min(wait*2, BackoffMax)
	}
	// Where it got to, kept as it stops.
	m.change(id, true, func(*Link) {})
}

// ---- pairing ----

// PairEvery is how often a pairing waiting for a person at B is asked after.
var PairEvery = 2 * time.Second

// Pair asks B to pair link id again, one whose pairing ended (denied, expired, refused): by the
// name as, given (refused as taken there, say), else the one it asked by.
func (m *Manager) Pair(id, as string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.links, func(l Link) bool { return l.ID == id })
	if i < 0 {
		return ErrNoLink
	}
	l := &m.links[i]
	if l.ReceiveOnly {
		return ErrNoLink
	}
	if l.Token != "" || l.Pair == nil || l.Pair.State == "" {
		return bad("link %s is paired, or its pairing waits", id)
	}
	was := *l
	l.Pair = nil
	if as != "" {
		l.As = as
	}
	if err := save(m.path, m.links); err != nil {
		*l = was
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
	req := api.PairRequest{Name: l.As, Type: "iridium", Program: "Iridium", Back: m.local.Origin(), Node: m.local.Node()}
	for _, o := range l.Offered {
		req.Logins = append(req.Logins, api.PairLogin{ID: o.Login, Name: o.Login})
	}
	var got api.Pairing
	var payload any = req
	if l.By != nil {
		origin := req.Back
		req.Back = ""
		payload = struct {
			api.PairRequest
			V      int            `json:"v"`
			By     *api.PairLogin `json:"by"`
			Origin string         `json:"origin,omitempty"`
			Back   *api.LinkScope `json:"back,omitempty"`
		}{req, 2, l.By, origin, l.Requested}
	}
	err := m.open(ctx, http.MethodPost, l.URL+"/v1/internal/pair", payload, &got)
	var old *apiError
	if l.By != nil && errors.As(err, &old) && old.Status == 400 && strings.Contains(old.Msg, "unknown field") {
		req.Back = m.local.Origin()
		err = m.open(ctx, http.MethodPost, l.URL+"/v1/internal/pair", req, &got)
	}
	var e *apiError
	switch {
	case errors.As(err, &e) && e.Code != "too_many_pending" && e.Status >= 400 && e.Status < 500:
		m.change(l.ID, true, func(l *Link) { l.Pair = &Pair{State: "refused", Error: e.Error(), Refusal: e.Code} })
		m.changed()
		return nil
	case err != nil:
		return err
	case got.Request == "":
		return errors.New("B gave no pairing request: not an Iridium at " + l.URL + "?")
	}
	if got.Confirm != "" {
		got.Confirm = l.URL + "/_ir/link?code=" + url.QueryEscape(got.Code)
	}
	m.change(l.ID, true, func(l *Link) { l.Pair = &Pair{Request: got.Request, Code: got.Code, Confirm: got.Confirm} })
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
		confirmer := ""
		if st.Master != nil {
			confirmer = st.Master.ID
		}
		initialized := m.changeInit(l.ID, true, confirmer, func(l *Link) {
			l.Token, l.Pair, l.Back = st.Token, nil, st.Back
			l.Requested = nil
			// B's own name, not its address's host; one named here as it was made, or B an app
			// here already, keeps the name it has.
			if n := strings.TrimSpace(st.Name); n != "" && l.App == "" && !l.Named {
				l.Name = n
			}
			l.BackOwed = st.LinkBack
			// B as an app here by its node ID (Local.Peer makes it so).
			if l.App == "" && ident.ValidNode(st.Node) {
				l.App = st.Node
			}
		})
		if initialized && m.OnAccess != nil {
			m.OnAccess(l.ID)
		}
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
	resp, err := (&http.Client{Timeout: m.hc.Timeout}).Do(req)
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
	ws, _, err := websocket.Dial(ctx, wsURL(l.addr())+"/v1/events", &websocket.DialOptions{
		HTTPClient: m.hc, HTTPHeader: http.Header{"Authorization": {"Bearer " + l.Token}}})
	if err != nil {
		return false, fmt.Errorf("dial %s: %w", l.addr(), err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(16 << 20)
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Its messages as they are written (Identify.Live): B's channel streams here as one's own does
	// (docs/link.md "边写边显示"); a B before it tells them whole, as before.
	if err := send(sctx, ws, satori.OpIdentify, satori.Identify{Token: l.Token, SN: l.SN, Live: true}); err != nil {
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
	m.state(id, func(st *status) { st.streaming, st.err, st.made = true, "", nil })
	go m.driveSessions(sctx, id)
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
		}
		// Of a channel B shares: the server's (Client.OnEvent).
		if !strings.HasPrefix(ev.Type, "login-") {
			m.event(id, ev)
		}
		// How far it got, kept in memory; written with what it wrote, and as it stops.
		m.change(id, false, func(l *Link) { l.SN = max(l.SN, ev.SN) })
	}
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

// backOwed hands B the TOKEN it links back with. A lost answer is retried with the
// same TOKEN, since B may already have saved it. A definitive refusal ends the handoff.
func (m *Manager) backOwed(ctx context.Context, id string) bool {
	l, err := m.prepareBack(ctx, id)
	if err != nil {
		m.logf("link %s: preparing B's TOKEN here: %v", id, err)
		return false
	}
	if l.BackToken == "" {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"token": l.BackToken})
	err = m.sendB(ctx, l, http.MethodPost, "/v1/internal/pair/back", "application/json", body)
	var e *apiError
	if err != nil && !(errors.As(err, &e) && e.Status >= 400 && e.Status < 500) {
		m.logf("link %s: B's TOKEN here not handed over yet: %v", id, err)
		return false
	}
	if err != nil {
		m.logf("link %s: B did not take its TOKEN here: %v", id, err)
	} else {
		m.logf("link %s: B links back as %d logins", id, len(l.Back))
	}
	m.change(id, true, func(l *Link) { l.BackOwed, l.Back, l.BackToken = false, nil, "" })
	if m.OnTokens != nil {
		m.OnTokens()
	}
	m.changed()
	return true
}

// prepareBack saves the credential before sending it, so a restart can retry the same handoff.
func (m *Manager) prepareBack(ctx context.Context, id string) (Link, error) {
	m.backMu.Lock()
	defer m.backMu.Unlock()
	l, ok := m.get(id)
	if !ok || !l.BackOwed || l.Token == "" {
		return Link{}, nil
	}
	if l.BackToken != "" {
		return l, nil
	}
	if err := ctx.Err(); err != nil {
		return Link{}, err
	}
	app, tok, err := m.local.Back(l.App, l.Name, l.Back)
	m.peerTaken(id, err)
	if err != nil {
		m.state(id, func(st *status) { st.err = "B as an app here: " + err.Error() })
		return Link{}, err
	}
	if !m.change(id, false, func(current *Link) {
		was := *current
		if current.App == l.App {
			current.App = app
		}
		current.BackToken = tok
		if err = save(m.path, m.links); err != nil {
			*current = was
		}
		l = *current
	}) || err != nil {
		return Link{}, err
	}
	if m.OnTokens != nil {
		m.OnTokens()
	}
	return l, nil
}

// peerTaken keeps whether B was not made an app here as its name is another's (err, Local.Peer's):
// said on the link's row till B is one.
func (m *Manager) peerTaken(id string, err error) {
	m.state(id, func(st *status) {
		was := st.taken
		if st.taken = errors.Is(err, ErrNameTaken); st.taken {
			st.err = "B as an app here: " + err.Error()
		} else if was {
			st.err = ""
		}
	})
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

// Faces carries this Iridium's faces over the links that are up again: one of them changed.
func (m *Manager) Faces() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop == nil || m.ctx.Err() != nil {
		return
	}
	for id, st := range m.status {
		if st.streaming {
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
	// Never its name: what it is called at B is B's to choose (docs/link.md "名字").
	if img := m.local.Face(); len(img) > 0 && m.faceNew(id+" own", img) {
		body, _ := json.Marshal(map[string]string{"avatar": base64.StdEncoding.EncodeToString(img)})
		if err := m.put(ctx, l, "/v1/internal/me/profile", "application/json", body); err != nil {
			m.faceLost(id + " own")
			m.logf("link %s: this Iridium's face at B: %v", id, err)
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
	m.peerTaken(id, err)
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

// Image is the image at ref of link id's Iridium (B), as image has it: a face B names of its own
// (one who called there: docs/link.md "用量"). None there: nil.
func (m *Manager) Image(ctx context.Context, id, ref string) ([]byte, error) {
	l, ok := m.get(id)
	if !ok || l.Token == "" {
		return nil, errors.New("no such link")
	}
	return m.image(ctx, l, ref)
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.addr()+ref, nil)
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
	req, err := http.NewRequestWithContext(ctx, method, l.addr()+path, bytes.NewReader(body))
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.addr()+"/v1/"+method, bytes.NewReader(b))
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
