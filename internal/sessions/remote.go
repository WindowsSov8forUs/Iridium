package sessions

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/fault"

	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/version"
)

// callTimeout bounds a call whose context has no deadline.
const callTimeout = 30 * time.Second

// Allow for both nodes restarting in the same update, including session adoption.
const ReconnectGrace = time.Minute

type reconnectWait struct {
	done  chan struct{}
	until time.Time
}

// Recheck even a quiet session: pushes are subscribed by ID and the peer checks
// ownership when it subscribes. A session may have become available since then.
const stateTTL = 15 * time.Second

// That Iridium is pinged every PingEvery, and at once as a State lookup goes out: no pong within
// PongWait (what websocket allows a control frame), and the connection is taken for gone. It is
// closed, its calls fail at once (ErrOffline) and its sessions' states are the last ones, offline,
// till it connects again. A peer slow to answer but still ponging is waited for (callTimeout).
const (
	PingEvery = 30 * time.Second
	PongWait  = 15 * time.Second
)

type stateRead struct {
	done   chan struct{} // non-nil while one caller is asking the peer
	until  time.Time
	err    error // nil or session.ErrNotFound
	closed bool  // this side released it; ignore final pushes until Open or Attach
}

var bg = context.Background()

// Remote is the sessions another Iridium runs for this one (B's side), as Sessions: each call
// made there over the connection it dialed (Attach). Its sessions' states carry App as their
// Iridium: where they are, and not here.
type Remote struct {
	OnAccess    func(api.LinkAccess)
	OnPacks     func(api.Packs)
	OnOwnership func(json.RawMessage)
	Linked      func() bool // the link with that Iridium is up (offErr)
	Holders     func(context.Context) (string, bool, *[]string)
	App         string // that Iridium, as an app here
	// Notify is told each notice of its sessions; OnState, each state of one ({key, value}, the
	// value's Iridium made App); OnDraft, each piece of what one's agent writes. Set before Attach.
	Notify  func(session.Notice)
	OnState func(key string, value json.RawMessage)
	OnDraft func(api.DraftEvent)
	// OnConnect is told each time that Iridium connects, its hello had.
	OnConnect func()
	// Takes is what this Iridium takes of that one beyond the calls (Hello.Takes), told it as it
	// connects.
	Takes []string
	// Name is this Iridium's own name, told that one with Takes (Hello.Name).
	Name func() string
	// Node is this Iridium's node ID, told that one with Takes (Hello.Node).
	Node string
	// OnHello is told that Iridium's hello as it connects (its node ID, Hello.Node; its release),
	// before anything of it is served: an error ends the connection, its reason told it
	// (ErrRenamed: its app here was renamed to its node ID; this Iridium's hello is told it first,
	// for it to do the same). nil: taken.
	OnHello func(h Hello) error
	// Here makes a state of that Iridium's this one's: what this one keeps of the session itself
	// (its name, group, channels here), over that one's. nil: its Iridium alone.
	Here func(st *api.SessionState)
	// Caller completes what a call of session id says of whose it is, before it goes (SendAs):
	// who where it says none, that one's face (session.Call's Who, Name, Face; docs/link.md
	// "用量"). nil: as it is.
	Caller func(id string, c session.Call) session.Call
	// UsageHere makes a usage that Iridium answered this one's to show (Usage, PeerUsage): this
	// one's own as this one names them, the faces of the rest read through it. nil: as that
	// Iridium said it.
	UsageHere func(u *api.Usage)
	// Login is the login of that Iridium's session id was asked of it as (Open's Login), to ask it
	// to carry it on again (Archive). nil: none.
	Login func(id string) string
	// SetArchived keeps session id archived here (on) or not, where this Iridium keeps its own
	// sessions' (Archive); its states say it (Here).
	SetArchived func(id string, on bool) error
	// OnGoesOn is told that whether session id's work goes on past its turn changed (GoesOn): what
	// its last state says did, with none said by that Iridium.
	OnGoesOn func(id string)
	// Waits reports this node's own waiting ir sh commands for session id (merged with the peer's on copies).
	Waits func(id string) []api.Wait

	mu   sync.Mutex
	conn Conn
	// said is closed and cleared once this Iridium's hello is written on conn. A call that
	// already has conn waits for said or for its reply channel to be closed on disconnect.
	said       chan struct{}
	reconnect  *reconnectWait
	ping       chan struct{} // a ping of conn at once (keepAlive)
	hello      Hello
	next       int64
	waiting    map[int64]chan Msg
	watched    []string
	last       map[string]*api.SessionState // immutable snapshots, including seeds for offline use
	reads      map[string]*stateRead        // confirmations on this connection, never seeded
	absent     map[string]bool              // peer confirmed not found; sticky until push, reconnect, call, or recheck
	rechecking map[string]*byte             // single-flight background recheck token per absent session
	goesOn     map[string]goingOn           // sessions whose work goes on past their turn (goeson.go); put on what last says as it is given
	// from: where each input given here came from (SendAs); turnFrom, the turn's going on in
	// each session: its notices say them, not where that Iridium has them from (Peer.From).
	from     map[string]string
	turnFrom map[string]string
	// refused: the last connection was refused as of another version (ErrPeerOld: that Iridium is
	// older; ErrHereOld: this one), till one is not: said with ErrOffline (offline).
	refused error
}

// Gives: that Iridium said it sends what (Hello.Gives), as it last connected.
func (r *Remote) Gives(what string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.hello.Gives, what)
}

// Has reports whether the peer advertised method in its last hello.
func (r *Remote) Has(method string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.hello.Methods, method)
}

// NewRemote is the sessions app's Iridium runs for this one.
func NewRemote(app string) *Remote {
	return &Remote{App: app, waiting: map[int64]chan Msg{}, last: map[string]*api.SessionState{}, reads: map[string]*stateRead{}, absent: map[string]bool{}, rechecking: map[string]*byte{}, goesOn: map[string]goingOn{}, from: map[string]string{}, turnFrom: map[string]string{}}
}

// Attach serves connection c, dialed by that Iridium, till it or ctx ends: its first message is
// its hello. One connection at a time: a new one takes the place of the last.
func (r *Remote) Attach(ctx context.Context, c Conn) (err error) {
	m, err := c.Read(ctx)
	if err != nil {
		return err
	}
	hello := Hello{Takes: r.Takes, Node: r.Node, Wire: WireNow, Version: version.Version}
	if r.Name != nil {
		hello.Name = r.Name()
	}
	if err := greeting(m.Hello); err != nil {
		r.mu.Lock()
		if r.conn == nil {
			r.refused = ErrPeerOld
			r.finishReconnect()
		}
		r.mu.Unlock()
		// This one's hello all the same, first: that Iridium, older, is told this one's release
		// (Hello.Version), which it may follow (同步更新), where it dials alone. The reason told it
		// starts with why (WS.Read on its side reads it), the app after.
		_ = c.Write(ctx, Msg{Hello: &hello})
		return fmt.Errorf("sessions: app %s: %w", r.App, refuse(c, err))
	}
	if r.OnHello != nil {
		if err := r.OnHello(*m.Hello); err != nil {
			if errors.Is(err, ErrRenamed) {
				_ = c.Write(ctx, Msg{Hello: &hello})
			}
			return refuse(c, fmt.Errorf("sessions: app %s: %w", r.App, err))
		}
	}
	said, ping := make(chan struct{}), make(chan struct{}, 1)
	r.mu.Lock()
	r.startReconnect()
	r.dropCalls()
	clear(r.reads)
	clear(r.absent)
	clear(r.rechecking)
	r.cutLocked()
	r.conn, r.hello, r.said, r.ping, r.refused = c, *m.Hello, said, ping, nil
	watched := slices.Clone(r.watched)
	r.mu.Unlock()
	defer func() { r.offline(c, err) }()
	err = c.Write(ctx, Msg{Sub: &watched})
	if err == nil {
		// After the Sub, at once: that Iridium waits for it (HelloWait).
		err = c.Write(ctx, Msg{Hello: &hello})
	}
	if err != nil {
		return err
	}
	r.mu.Lock()
	if r.conn != c {
		r.mu.Unlock()
		return ErrOffline
	}
	close(said)
	r.said = nil
	r.finishReconnect()
	r.mu.Unlock()
	if r.OnConnect != nil {
		go r.OnConnect()
	}
	ctx, gone := context.WithCancelCause(ctx)
	defer gone(nil)
	go keepAlive(ctx, gone, c, ping)
	for {
		m, err := c.Read(ctx)
		if err != nil {
			return cmp.Or(context.Cause(ctx), err)
		}
		switch {
		case m.ID != 0:
			r.mu.Lock()
			ch := r.waiting[m.ID]
			delete(r.waiting, m.ID)
			r.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		case m.Access != nil:
			var a api.LinkAccess
			if r.OnAccess != nil && json.Unmarshal(m.Access, &a) == nil {
				r.OnAccess(a)
			}
		case m.Packs != nil:
			var p api.Packs
			if r.OnPacks != nil && json.Unmarshal(m.Packs, &p) == nil {
				r.OnPacks(p)
			}
		case m.Notice != nil:
			n := r.ours(*m.Notice)
			if r.Notify != nil {
				r.Notify(n)
			}
		case m.State != nil:
			r.state(c, m.State)
		case m.Draft != nil:
			if r.OnDraft != nil {
				r.OnDraft(*m.Draft)
			}
		case m.Ownership != nil:
			if r.OnOwnership != nil {
				r.OnOwnership(m.Ownership)
			}
		}
	}
}

// keepAlive pings c every PingEvery and as asked (ping): one with no pong within PongWait ends
// the connection (gone).
func keepAlive(ctx context.Context, gone context.CancelCauseFunc, c Conn, ping <-chan struct{}) {
	t := time.NewTicker(PingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-ping:
		}
		pctx, cancel := context.WithTimeout(ctx, PongWait)
		err := c.Ping(pctx)
		cancel()
		if err != nil && ctx.Err() == nil {
			gone(fmt.Errorf("no pong within %v: %w", PongWait, err))
			return
		}
	}
}

// ours is notice n as this Iridium's own would be: where its turn came from, here.
func (r *Remote) ours(n session.Notice) session.Notice {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n.Session != "" && (r.reads[n.Session] == nil || !r.reads[n.Session].closed) {
		delete(r.absent, n.Session)
	}
	switch n.Kind {
	case session.NoticeTurnStart:
		delete(r.turnFrom, n.Session)
		if f, ok := r.from[n.Input]; ok {
			r.turnFrom[n.Session] = f
		}
	case session.NoticeTaken:
		if f, ok := r.from[n.Text]; ok {
			r.turnFrom[n.Session] = f
		}
	}
	if n.From != "" {
		n.From = r.turnFrom[n.Session] // none known: no one here's
	}
	if n.Kind == session.NoticeTurnEnd || n.Kind == session.NoticeEnded {
		delete(r.turnFrom, n.Session)
	}
	return n
}

// OwnIDs: that Iridium, connected, answers Open with the ID the session has there (Hello.OwnIDs).
func (r *Remote) OwnIDs() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.conn != nil && r.hello.OwnIDs
}

// end ends the connection of that Iridium, if one is up, saying why (err).
func (r *Remote) end(err error) {
	r.mu.Lock()
	c := r.conn
	r.mu.Unlock()
	if c != nil {
		_ = refuse(c, err)
	}
}

// forget: session id is no session of that Iridium's here any more: its last state goes.
func (r *Remote) forget(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.last, id)
	delete(r.reads, id)
	delete(r.absent, id)
	delete(r.rechecking, id)
	delete(r.goesOn, id)
	delete(r.turnFrom, id)
}

// Online: that Iridium is connected.
func (r *Remote) Online() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.conn != nil
}

// Follow makes ids the sessions whose notices, states and drafts come (all of them, each time).
func (r *Remote) Follow(ids []string) {
	r.mu.Lock()
	r.watched = slices.Clone(ids)
	c := r.conn
	r.mu.Unlock()
	if c != nil {
		_ = c.Write(context.Background(), Msg{Sub: &ids})
	}
}

// state takes a state of A's hub: a session's, made where it is here.
func (r *Remote) state(c Conn, raw json.RawMessage) {
	var ev struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	if json.Unmarshal(raw, &ev) != nil || string(ev.Value) == "null" {
		return // none there yet: what is here stays
	}
	v := ev.Value
	if id, ok := cutPrefix(ev.Key, "session:"); ok {
		var st api.SessionState
		if json.Unmarshal(v, &st) == nil && st.ID != "" {
			r.here(&st)
			r.mu.Lock()
			if r.conn != c || !slices.Contains(r.watched, id) || (r.reads[id] != nil && r.reads[id].closed) {
				r.mu.Unlock()
				return
			}
			r.last[id] = &st
			r.reads[id] = &stateRead{until: time.Now().Add(stateTTL)}
			delete(r.absent, id)
			r.heardLocked(&st)
			said := st
			r.goesOnLocked(&said.Session, said.Proc)
			r.mu.Unlock()
			said.Waits = r.withWaits(id, said.Waits)
			v, _ = json.Marshal(said)
		}
	}
	if r.OnState != nil {
		r.OnState(ev.Key, v)
	}
}

// here makes st, a state of A's, one of B's: at A.
func (r *Remote) here(st *api.SessionState) {
	if r.Here != nil {
		r.Here(st)
	}
	st.Computer, st.Node, st.Offline = "", r.App, false
}

// Seed is session st.ID's last state as kept from before (this Iridium restarted): what it says
// while that Iridium is not connected.
func (r *Remote) Seed(st api.SessionState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last[st.ID] == nil {
		// Work going on is not kept across a restart: the relay finds what still does.
		if st.Background {
			st.Background, st.WorkChannel = false, ""
		}
		st.Waits = nil
		r.last[st.ID] = &st
	}
}

// Last is session id's last state as said here, offline or not; nil none.
func (r *Remote) Last(id string) *api.SessionState {
	r.mu.Lock()
	st := r.last[id]
	if st == nil {
		r.mu.Unlock()
		return nil
	}
	cp := *st
	r.goesOnLocked(&cp.Session, cp.Proc)
	r.mu.Unlock()
	cp.Waits = r.withWaits(id, cp.Waits)
	return &cp
}

// withWaits merges peer waits with this node's own waiting ir sh commands on a new slice.
func (r *Remote) withWaits(id string, base []api.Wait) []api.Wait {
	var local []api.Wait
	if r.Waits != nil {
		local = r.Waits(id)
	}
	if len(base) == 0 && len(local) == 0 {
		return nil
	}
	out := make([]api.Wait, 0, len(base)+len(local))
	seen := make(map[string]bool, len(base)+len(local))
	for _, w := range base {
		if w.ID != "" {
			seen[w.ID] = true
		}
		out = append(out, w)
	}
	for _, w := range local {
		if w.ID != "" && seen[w.ID] {
			continue
		}
		out = append(out, w)
	}
	return out
}

// dropCalls releases the waiters of the connection being replaced or detached, with mu held.
func (r *Remote) dropCalls() {
	for id, ch := range r.waiting {
		close(ch)
		delete(r.waiting, id)
	}
}

// offErr is why that Iridium is not connected: refused as of another version, or its link up and
// this connection alone down, else ErrOffline. r.mu not held (Linked).
func (r *Remote) offErr() error {
	r.mu.Lock()
	refused := r.refused
	r.mu.Unlock()
	switch {
	case refused != nil:
		return fault.Under(fmt.Errorf("%w (%w)", ErrOffline, refused), fault.Of(refused), fmt.Sprintf("%v (%v)", ErrOffline, refused))
	case r.Linked != nil && r.Linked():
		return ErrSessionsDown
	}
	return ErrOffline
}

// startReconnect starts the window only after losing a connection that sent both hellos.
// A replacement failing before its hello leaves the original window in place.
func (r *Remote) startReconnect() {
	if r.readyLocked() {
		r.reconnect = &reconnectWait{done: make(chan struct{}), until: time.Now().Add(ReconnectGrace)}
	}
}

func (r *Remote) readyLocked() bool {
	return r.conn != nil && r.said == nil && r.refused == nil
}

// finishReconnect wakes deliveries when the connection is ready or the peer refused to link.
// Both reconnect helpers run with mu held.
func (r *Remote) finishReconnect() {
	if w := r.reconnect; w != nil {
		r.reconnect = nil
		close(w.done)
	}
}

// offline says each session's last state again when the current connection ends.
func (r *Remote) offline(c Conn, err error) {
	r.mu.Lock()
	if r.conn != c {
		r.mu.Unlock()
		return
	}
	if errors.Is(err, ErrHereOld) {
		r.refused = ErrHereOld
		r.finishReconnect()
	} else {
		r.startReconnect()
	}
	r.conn = nil
	r.dropCalls()
	clear(r.reads)
	r.cutLocked()
	var out []api.SessionState
	for id, st := range r.last {
		cp := *st
		cp.Offline = true
		r.last[id] = &cp
		out = append(out, cp)
	}
	r.mu.Unlock()
	if r.OnState == nil {
		return
	}
	for _, st := range out {
		b, _ := json.Marshal(st)
		r.OnState("session:"+st.ID, b)
	}
}

func cutPrefix(s, p string) (string, bool) {
	if len(s) >= len(p) && s[:len(p)] == p {
		return s[len(p):], true
	}
	return s, false
}

// waitsForReconnect covers the RPCs that deliver a message or one of its attachments.
func waitsForReconnect(method string) bool {
	switch method {
	case "SendAs", "SendIfRunning", "UploadPart":
		return true
	default:
		return false
	}
}

// call makes method there with args; out, what it gave, in order (pointers).
func (r *Remote) call(ctx context.Context, method string, out []any, args ...any) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, callTimeout)
		defer cancel()
	}
	m := Msg{M: method}
	if r.Holders != nil {
		m.Who, m.Limited, m.Holders = r.Holders(ctx)
	}
	var reconnectBy time.Time
	for {
		r.mu.Lock()
		w := r.reconnect
		if !waitsForReconnect(method) || w == nil {
			break
		}
		if reconnectBy.IsZero() {
			reconnectBy = w.until
		}
		if !time.Now().Before(reconnectBy) {
			r.mu.Unlock()
			return r.offErr()
		}
		r.mu.Unlock()
		timer := time.NewTimer(time.Until(reconnectBy))
		select {
		case <-w.done:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
			return cmp.Or(ctx.Err(), r.offErr())
		}
	}
	c := r.conn
	if c == nil {
		r.mu.Unlock()
		return r.offErr()
	}
	if !slices.Contains(r.hello.Methods, method) {
		r.mu.Unlock()
		return fmt.Errorf("%w (no %s)", ErrOlder, method)
	}
	r.next++
	m.ID = r.next
	ch := make(chan Msg, 1)
	r.waiting[m.ID] = ch
	said := r.said
	r.mu.Unlock()
	drop := func() {
		r.mu.Lock()
		delete(r.waiting, m.ID)
		r.mu.Unlock()
	}
	if said != nil {
		select {
		case <-said:
		case <-ch:
			return ErrOffline
		case <-ctx.Done():
			drop()
			return ctx.Err()
		}
	}
	if ctx.Err() != nil {
		drop()
		return ctx.Err()
	}
	m.part = partFor(c)
	for i, a := range args {
		b, err := m.part.encode(i, a)
		if err != nil {
			drop()
			return err
		}
		m.A = append(m.A, b)
	}
	// Never replay a call once writing it has begun: the peer may have accepted it.
	wrote := make(chan error, 1)
	go func() { wrote <- c.Write(ctx, m) }()
	// It goes out whole though this call is given up (WS.Write), which does not wait for that; only
	// the caller's own bytes are its again once they are out.
	gone := ctx.Done()
	if m.part != nil && m.part.data != nil {
		gone = nil
	}
	select {
	case err := <-wrote:
		if err != nil {
			drop()
			return fmt.Errorf("%w: %w", ErrUnanswered, cmp.Or(ctx.Err(), ErrOffline))
		}
	case <-gone:
		drop()
		return fmt.Errorf("%w: %w", ErrUnanswered, ctx.Err())
	}
	select {
	case <-ctx.Done():
		drop()
		return fmt.Errorf("%w: %w", ErrUnanswered, ctx.Err())
	case got, ok := <-ch:
		if !ok {
			return fmt.Errorf("%w: %w", ErrUnanswered, ErrOffline)
		}
		if got.E != nil {
			return got.E.err()
		}
		for i, o := range out {
			if i < len(got.R) {
				if err := got.part.decode(i, got.R[i], o); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

// Open asks that Iridium for a session, as o says: its ID.
func (r *Remote) Open(ctx context.Context, o Open) (string, error) {
	var c Conn
	var read *stateRead
	if o.Only && o.Resume != "" {
		r.mu.Lock()
		c, read = r.conn, r.reads[o.Resume]
		r.mu.Unlock()
	}
	var id string
	err := r.call(ctx, "Open", []any{&id}, o)
	if err == nil {
		r.invalidate(id)
		if o.Resume != "" && o.Resume != id {
			r.invalidate(o.Resume)
		}
	} else if o.Only && o.Resume != "" && errors.Is(err, session.ErrNotFound) {
		r.mu.Lock()
		if r.conn == c && r.reads[o.Resume] == read && (read == nil || !read.closed) {
			r.readLocked(o.Resume, session.ErrNotFound)
		}
		r.mu.Unlock()
	}
	return id, err
}

// Close tells that Iridium this one has done with session id.
func (r *Remote) Close(ctx context.Context, id string) error {
	r.mu.Lock()
	c := r.conn
	r.mu.Unlock()
	err := r.call(ctx, "Close", nil, id)
	if err == nil || errors.Is(err, session.ErrNotFound) {
		r.mu.Lock()
		if r.conn == c {
			r.reads[id] = &stateRead{err: session.ErrNotFound, closed: true}
			r.absent[id] = true
		}
		r.mu.Unlock()
	}
	return err
}

// Choices is what a session of login, shared with this Iridium there, may be started with.
func (r *Remote) Choices(ctx context.Context, login string) (api.AgentChoices, error) {
	var c api.AgentChoices
	err := r.call(ctx, "Choices", []any{&c}, login)
	return c, err
}

// PatchAgent changes its agent's profile there; its state is read again
// at once and told (OnState), what it is called here settled before the caller goes on.
func (r *Remote) PatchAgent(ctx context.Context, id string, p AgentPatch) error {
	if err := r.call(ctx, "PatchAgent", nil, id, p); err != nil {
		return err
	}
	r.told(id)
	return nil
}

// Card, Face: its agent's card there.
func (r *Remote) Card(ctx context.Context, id string) (c AgentCard, err error) {
	err = r.call(ctx, "Card", []any{&c}, id)
	return
}
func (r *Remote) Face(ctx context.Context, id string, size ...string) (img []byte, v string, err error) {
	if len(size) > 0 && size[0] != "" {
		err = r.call(ctx, "Face", []any{&img, &v}, id, size)
		return
	}
	err = r.call(ctx, "Face", []any{&img, &v}, id)
	return
}

// Archive: archived (on), kept so here (SetArchived), its last state what is said of it once
// that Iridium is done with it (Close, the server's, once it is in no channel). Back: that
// Iridium asked to carry it on (Open with it as Resume, by the login it was asked of as: Login).
func (r *Remote) Archive(ctx context.Context, id string, on bool) error {
	return r.ArchiveIn(ctx, id, "", on)
}

// ArchiveIn is Archive scoped to channel ch when unarchiving so the running node
// can verify per-channel recovery eligibility (#4131, #4135).
func (r *Remote) ArchiveIn(ctx context.Context, id, ch string, on bool) error {
	if !on {
		login := ""
		if r.Login != nil {
			login = r.Login(id)
		}
		got, err := r.Open(ctx, Open{Login: login, Resume: id, Only: true, ChannelID: ch})
		if err != nil {
			return err
		}
		if got != id {
			return fmt.Errorf("%w: that Iridium carries it on as %s", session.ErrNotFound, got)
		}
	}
	if r.SetArchived != nil {
		if err := r.SetArchived(id, on); err != nil {
			return err
		}
	}
	r.told(id)
	return nil
}

// told says session id's state as it is now (State) to OnState, as a push.
func (r *Remote) told(id string) {
	st, err := r.localState(r.readState(id, true))
	if err != nil || r.OnState == nil {
		return
	}
	b, _ := json.Marshal(st)
	r.OnState("session:"+id, b)
}

// The calls of Sessions, each made there.

// invalidate makes the first reader after a write ask for its result, even if
// the corresponding hub push has not arrived yet.
func (r *Remote) invalidate(id string) {
	r.mu.Lock()
	delete(r.reads, id)
	delete(r.absent, id)
	r.mu.Unlock()
}

// readState returns an immutable snapshot. Only a confirmed absence or a
// disconnected peer may carry a last-known state alongside the error.
func (r *Remote) readState(id string, refresh bool) (*api.SessionState, error) {
	for {
		r.mu.Lock()
		c, read, last := r.conn, r.reads[id], r.last[id]
		if c == nil {
			r.mu.Unlock()
			return last, r.offErr()
		}
		if read != nil && !refresh {
			if done := read.done; done != nil {
				r.mu.Unlock()
				<-done
				continue
			}
			if read.closed || time.Now().Before(read.until) {
				r.mu.Unlock()
				return last, read.err
			}
		}
		done := make(chan struct{})
		read = &stateRead{done: done}
		r.reads[id] = read
		ping := r.ping
		r.mu.Unlock()

		// Gone half-open, the connection is closed within PongWait, and this read answered
		// offline (keepAlive).
		select {
		case ping <- struct{}{}:
		default:
		}
		var st api.SessionState
		err := r.call(bg, "State", []any{&st}, id)
		if err == nil {
			r.here(&st)
		}
		r.mu.Lock()
		close(done)
		// A push, write, drop or new connection supersedes this lookup.
		if r.reads[id] != read || r.conn != c {
			// A call already in progress may finish for its caller, but must
			// never put a forgotten ID back into the cache.
			if r.conn == c && (r.reads[id] == nil || refresh && err == nil && !r.reads[id].closed) {
				r.mu.Unlock()
				if err == nil {
					return &st, nil
				}
				return last, err
			}
			r.mu.Unlock()
			refresh = false
			continue
		}
		last = r.last[id]
		if err == nil {
			last = &st
			r.last[id] = last
			r.heardLocked(last)
		}
		if err == nil || errors.Is(err, session.ErrNotFound) {
			r.readLocked(id, err)
		} else {
			delete(r.reads, id)
		}
		r.mu.Unlock()
		return last, err
	}
}

// readLocked keeps what the peer answered of id (err: nil, or session.ErrNotFound) for stateTTL.
func (r *Remote) readLocked(id string, err error) {
	r.reads[id] = &stateRead{until: time.Now().Add(stateTTL), err: err}
	if errors.Is(err, session.ErrNotFound) {
		r.absent[id] = true
	} else if err == nil {
		delete(r.absent, id)
	}
}

// Absent reports whether the peer confirmed session id does not exist (sticky across stateTTL).
// Once the cached absence expires, it triggers a single-flight background recheck without blocking.
func (r *Remote) Absent(id string) bool {
	r.mu.Lock()
	if !r.absent[id] {
		r.mu.Unlock()
		return false
	}
	read := r.reads[id]
	var tok *byte
	if r.conn != nil && r.rechecking[id] == nil &&
		(read == nil || (!read.closed && read.done == nil && !time.Now().Before(read.until))) {
		tok = new(byte)
		r.rechecking[id] = tok
	}
	r.mu.Unlock()
	if tok != nil {
		go r.recheckAbsent(id, tok)
	}
	return true
}

func (r *Remote) recheckAbsent(id string, tok *byte) {
	defer func() {
		r.mu.Lock()
		if r.rechecking[id] == tok {
			delete(r.rechecking, id)
		}
		r.mu.Unlock()
	}()
	last, err := r.readState(id, false)
	if err != nil {
		return
	}
	st, err := r.localState(last, nil)
	if err != nil || st == nil || r.OnState == nil {
		return
	}
	if b, err := json.Marshal(st); err == nil {
		r.OnState("session:"+id, b)
	}
}

func (r *Remote) State(id string) (*api.SessionState, error) {
	return r.localState(r.readState(id, false))
}

func (r *Remote) localState(last *api.SessionState, err error) (*api.SessionState, error) {
	offline := errors.Is(err, ErrOffline)
	if last == nil || err != nil && !offline && !errors.Is(err, session.ErrNotFound) {
		return nil, err
	}
	cp := *last
	r.here(&cp)
	cp.Offline = offline
	r.mu.Lock()
	r.goesOnLocked(&cp.Session, cp.Proc)
	r.mu.Unlock()
	cp.Waits = r.withWaits(cp.ID, cp.Waits)
	if err != nil && !offline && !cp.Archived {
		return nil, err
	}
	return &cp, nil
}

// Where reads just the cached row; local archive status matters for a session
// released by the peer. An unknown ID shares State's lookup and absence cache.
func (r *Remote) Where(id string) (api.Session, bool) {
	last, err := r.readState(id, false)
	if last != nil && (err == nil || errors.Is(err, ErrOffline)) {
		row := last.Session
		row.Offline = err != nil
		r.mu.Lock()
		r.goesOnLocked(&row, last.Proc)
		r.mu.Unlock()
		return row, true
	}
	st, err := r.localState(last, err)
	if err != nil {
		return api.Session{}, false
	}
	return st.Session, true
}

// End is how far the record goes there now; an Iridium there from before End (ErrOlder), or
// one not reached: as its state says.
func (r *Remote) End(id string) (end int64, err error) {
	if err = r.call(bg, "End", []any{&end}, id); err == nil {
		return end, nil
	}
	st, err := r.State(id)
	if err != nil {
		return 0, err
	}
	return st.End, nil
}

func (r *Remote) Messages(id string, before, after int64, view api.RecordView) (p api.MessagePage, err error) {
	// Older peers ignore the view and return a page block.list can summarize.
	err = r.call(bg, "Messages", []any{&p}, id, before, after, view)
	return
}
func (r *Remote) Raw(id string, before, after int64) (p api.MessagePage, err error) {
	err = r.call(bg, "Raw", []any{&p}, id, before, after)
	return
}
func (r *Remote) Full(id, at string) (s string, err error) {
	err = r.call(bg, "Full", []any{&s}, id, at)
	return
}
func (r *Remote) Image(ctx context.Context, id, at string, n int) (name string, data []byte, err error) {
	err = r.call(ctx, "Image", []any{&name, &data}, id, at, n)
	return
}

// InTurn: one the peer does not know has no turn, and that is known: kept as State's absence is
// (reads), by whichever asked first, so it is asked once in stateTTL and not each time.
func (r *Remote) InTurn(id string) (in, known bool) {
	r.mu.Lock()
	c, read := r.conn, r.reads[id]
	absent := read != nil && read.done == nil && errors.Is(read.err, session.ErrNotFound) && (read.closed || time.Now().Before(read.until))
	r.mu.Unlock()
	if absent {
		return false, true
	}
	err := r.call(bg, "InTurn", []any{&in, &known}, id)
	if !errors.Is(err, session.ErrNotFound) {
		return in, known
	}
	r.mu.Lock()
	// A push, a lookup or a new connection since has the say.
	if r.conn == c && r.reads[id] == read {
		r.readLocked(id, session.ErrNotFound)
	}
	r.mu.Unlock()
	return false, true
}
func (r *Remote) AskKind(id, request string) (k string) {
	_ = r.call(bg, "AskKind", []any{&k}, id, request)
	return
}
func (r *Remote) IsCommand(id, text string) (ok bool) {
	_ = r.call(bg, "IsCommand", []any{&ok}, id, text)
	return
}
func (r *Remote) RunsItself(id, text string) (ok bool) {
	_ = r.call(bg, "RunsItself", []any{&ok}, id, text)
	return
}
func (r *Remote) Quota(ctx context.Context, id string, refresh bool) (q *api.AgentQuota, err error) {
	err = r.call(ctx, "Quota", []any{&q}, id, refresh)
	return q, err
}
func (r *Remote) Usage(ctx context.Context, id string, ask UsageAsk) (u api.Usage, err error) {
	err = r.call(ctx, "Usage", []any{&u}, id, ask)
	if err == nil && r.UsageHere != nil {
		r.UsageHere(&u)
	}
	return
}

// PeerSessions lists the agent sessions that Iridium runs and offers on this Link.
func (r *Remote) PeerSessions(ctx context.Context) (out []api.Session, err error) {
	err = r.call(ctx, "PeerSessions", []any{&out})
	return out, err
}

// PeerUsage is the usage of this Iridium's own at that one (Peer.PeerUsage), made this one's to
// show as Usage's is (UsageHere).
func (r *Remote) PeerUsage(ctx context.Context, ask UsageAsk) (u api.Usage, err error) {
	err = r.call(ctx, "PeerUsage", []any{&u}, ask)
	if err == nil && r.UsageHere != nil {
		r.UsageHere(&u)
	}
	return
}

// Decline asks that Iridium to share group (an ID there) with this one no more.
func (r *Remote) Decline(ctx context.Context, group int64) error {
	return r.call(ctx, "Decline", nil, group)
}

// PeerSync turns 同步更新 with this peer on or off there (Peer.PeerSync).
func (r *Remote) PeerSync(ctx context.Context, on bool) error {
	return r.call(ctx, "PeerSync", nil, on)
}

// PeerGitHub reads one login's GitHub binding (and token when withToken is true) from this peer.
func (r *Remote) PeerGitHub(ctx context.Context, login string, withToken bool) (g api.GitHubPeer, err error) {
	err = r.call(ctx, "PeerGitHub", []any{&g}, login, withToken)
	return
}

// EmbedSaid is text, read in the record of session id there, with the files it shows by path as
// links of that Iridium (Peer.EmbedSaid).
func (r *Remote) EmbedSaid(ctx context.Context, id, text string) (out string, err error) {
	err = r.call(ctx, "EmbedSaid", []any{&out}, id, text)
	return
}

// PeerQuota reads the quota this peer shares, using the same clock as its usage buckets.
func (r *Remote) PeerQuota(ctx context.Context, offset int) (q api.Quota, err error) {
	err = r.call(ctx, "PeerQuota", []any{&q}, offset)
	return
}

func (r *Remote) SessionPresets(ctx context.Context, id string) (p api.Presets, err error) {
	err = r.call(ctx, "SessionPresets", []any{&p}, id)
	return
}
func (r *Remote) FileRead(ctx context.Context, id, ref string, offset, length int64) (f api.FileRef, b []byte, err error) {
	err = r.call(ctx, "FileRead", []any{&f, &b}, id, ref, offset, length)
	return
}
func (r *Remote) UploadPart(ctx context.Context, id, upload, name string, size, offset int64, data []byte, sum string) (u api.Upload, err error) {
	err = r.call(ctx, "UploadPart", []any{&u}, id, upload, name, size, offset, data, sum)
	return
}

// InputState asks the peer for the delivery state of input ("pending", "accepted", "absent", or "unknown").
func (r *Remote) InputState(ctx context.Context, id, input string) (string, error) {
	var state string
	err := r.call(ctx, "InputState", []any{&state}, id, input)
	return state, err
}

// RevokeTurn tells the peer running session id that the named caller keys revoked their
// permissions from its current turn (#352, #357, #359).
func (r *Remote) RevokeTurn(ctx context.Context, id string, keys []string) error {
	return r.change(ctx, id, "RevokeTurn", nil, id, keys)
}

func (r *Remote) SendAs(ctx context.Context, id, want, text string, call session.Call, steer bool, images ...agent.Image) (input string, queued bool, err error) {
	// The Iridium it runs at names this one itself (Peer.Ir).
	call.Ir = ""
	if r.Caller != nil {
		call = r.Caller(id, call)
	}
	err = r.change(ctx, id, "SendAs", []any{&input, &queued}, id, want, text, call, steer, images)
	if err == nil && input != "" {
		r.mu.Lock()
		if len(r.from) > 1000 {
			clear(r.from)
		}
		r.from[input] = call.From
		r.mu.Unlock()
	}
	return
}
func (r *Remote) SendIfRunning(ctx context.Context, id, want string, line assemble.Injection, images ...agent.Image) (ok bool, err error) {
	if len(images) == 0 {
		err = r.change(ctx, id, "SendIfRunning", []any{&ok}, id, want, line)
		return
	}
	err = r.change(ctx, id, "SendIfRunning", []any{&ok}, id, want, line, images)
	return
}
func (r *Remote) change(ctx context.Context, id, method string, out []any, args ...any) error {
	r.mu.Lock()
	c, read := r.conn, r.reads[id]
	r.mu.Unlock()
	err := r.call(ctx, method, out, args...)
	if err == nil {
		r.invalidate(id)
	} else if method == "SendAs" && errors.Is(err, session.ErrNotFound) {
		r.mu.Lock()
		if r.conn == c && r.reads[id] == read && (read == nil || !read.closed) {
			r.readLocked(id, session.ErrNotFound)
		}
		r.mu.Unlock()
	}
	return err
}

func (r *Remote) Prestart(ctx context.Context, id string) error {
	return r.call(ctx, "Prestart", nil, id)
}
func (r *Remote) EditQueued(id, input, text string) error {
	return r.change(bg, id, "EditQueued", nil, id, input, text)
}
func (r *Remote) DeleteQueued(id, input string) error {
	return r.change(bg, id, "DeleteQueued", nil, id, input)
}
func (r *Remote) Requeue(ctx context.Context, id string, inputs []string) error {
	return r.change(ctx, id, "Requeue", nil, id, inputs)
}
func (r *Remote) Continue(ctx context.Context, id string) error {
	return r.change(ctx, id, "Continue", nil, id)
}
func (r *Remote) Steer(ctx context.Context, id, input string) error {
	return r.change(ctx, id, "Steer", nil, id, input)
}
func (r *Remote) Interrupt(ctx context.Context, id string) error {
	r.GoesOn(id, "") // as Manager.Interrupt
	return r.change(ctx, id, "Interrupt", nil, id)
}
func (r *Remote) Stop(ctx context.Context, id string) error {
	return r.change(ctx, id, "Stop", nil, id)
}
func (r *Remote) StopTask(ctx context.Context, id, task string) error {
	return r.change(ctx, id, "StopTask", nil, id, task)
}
func (r *Remote) Answer(ctx context.Context, id string, a api.Answer) error {
	return r.change(ctx, id, "Answer", nil, id, a)
}
func (r *Remote) AnswerCard(ctx context.Context, a api.CardAnswer) error {
	id, _ := CardSession(a.Card)
	return r.change(ctx, id, "AnswerCard", nil, a)
}
func (r *Remote) Press(ctx context.Context, id, from, button string, u session.PressUser) (app string, err error) {
	err = r.change(ctx, id, "Press", []any{&app}, id, from, button, u)
	return
}
func (r *Remote) SetModel(ctx context.Context, id, model string) error {
	return r.change(ctx, id, "SetModel", nil, id, model)
}
func (r *Remote) SetEffort(ctx context.Context, id, effort string) error {
	return r.change(ctx, id, "SetEffort", nil, id, effort)
}
func (r *Remote) SetPreset(ctx context.Context, id, preset string) error {
	return r.change(ctx, id, "SetPreset", nil, id, preset)
}
func (r *Remote) SetUltracode(ctx context.Context, id string, on bool) error {
	return r.change(ctx, id, "SetUltracode", nil, id, on)
}

func (r *Remote) SetMode(ctx context.Context, id, mode string) error {
	return r.change(ctx, id, "SetMode", nil, id, mode)
}
func (r *Remote) Rules(ctx context.Context, id string) (l []api.AllowRule, err error) {
	err = r.call(ctx, "Rules", []any{&l}, id)
	return
}
func (r *Remote) ClearRules(ctx context.Context, id string) error {
	return r.call(ctx, "ClearRules", nil, id)
}
func (r *Remote) Injections(ctx context.Context, id string) (l []api.Injection, err error) {
	err = r.call(ctx, "Injections", []any{&l}, id)
	return
}

// Shell: its run named as this Iridium names it (farRun), so that what it writes is asked of
// that Iridium by it (Router.FarRun, ShellRead).
func (r *Remote) Shell(ctx context.Context, id, line, cwd string) (st api.ShellStarted, err error) {
	if err = r.call(ctx, "Shell", []any{&st}, id, line, cwd); err == nil && st.Run != "" {
		st.Run = farRun(id, st.Run)
	}
	return
}
func (r *Remote) ShellRead(ctx context.Context, id, run string, from int64) (out api.ShellOutput, err error) {
	at, there, ok := cutRun(run)
	if !ok || at != id {
		return out, session.ErrNoRun
	}
	err = r.call(ctx, "ShellRead", []any{&out}, id, there, from)
	return
}
func (r *Remote) ShellStop(ctx context.Context, id, run string) error {
	at, there, ok := cutRun(run)
	if !ok || at != id {
		return session.ErrNoRun
	}
	return r.call(ctx, "ShellStop", nil, id, there)
}

// AskApproval is the agent's own, asked where it runs: never here.
func (r *Remote) AskApproval(ctx context.Context, id, reason string) (api.ApprovalState, error) {
	return api.ApprovalState{}, fmt.Errorf("%w: AskApproval is the agent's own, asked at the Iridium it runs at", session.ErrBadRequest)
}

// Watch: its notices go to Notify.
func (r *Remote) Watch(f func(session.Notice)) {}

// farRun is run, of session id at the Iridium that runs it, as this one names it:
// "<id>~<run>" (Router.FarRun, cutRun).
func farRun(id, run string) string { return id + "~" + run }

// cutRun is the session and the run there of run (farRun); false: none such.
func cutRun(run string) (id, there string, ok bool) {
	i := strings.LastIndexByte(run, '~')
	if i <= 0 || i == len(run)-1 {
		return "", "", false
	}
	return run[:i], run[i+1:], true
}

var _ Sessions = (*Remote)(nil)

// SyncOwnership sends an opaque ownership handshake payload to running node R.
func (r *Remote) SyncOwnership(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var out json.RawMessage
	err := r.call(ctx, "SyncOwnership", []any{&out}, raw)
	return out, err
}

// SyncSession sends an opaque single-session ownership snapshot to running node R.
func (r *Remote) SyncSession(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var out json.RawMessage
	err := r.call(ctx, "SyncSession", []any{&out}, raw)
	return out, err
}

// ArchiveFromHome asks running node R to whole-archive a session from its home channel.
func (r *Remote) ArchiveFromHome(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var out json.RawMessage
	err := r.call(ctx, "ArchiveFromHome", []any{&out}, raw)
	return out, err
}

// ClearSession asks running node R to /clear a session held by this node.
func (r *Remote) ClearSession(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var out json.RawMessage
	err := r.call(ctx, "ClearSession", []any{&out}, raw)
	return out, err
}
