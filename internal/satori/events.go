package satori

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unique"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
)

// Events (decisions 26, 30): what the agents say goes out as message-created (_data.kind
// progress: a message mid-turn, once another came; reply: the turn's last; ask; error), an ask
// closing as message-updated, a button pressed as interaction/button. Each is kept in the outbox,
// in memory, Keep long; sn is its place there, counting on from the start time in ms, so one from
// before a restart is below what follows. An event goes to each login of the app that sees its
// session, all with its sn. Drafts, states and the like are not sent (Iridium's own ops, 6 and up,
// are left for them).

// Heartbeat: IDENTIFY must come within IdentifyWithin; a connection silent for DeadAfter (the app
// pings every 10 seconds) is closed.
var (
	IdentifyWithin = 10 * time.Second
	DeadAfter      = 60 * time.Second
)

type entry struct {
	sn      int64
	at      time.Time
	session string
	ev      Event         // login left out; a message's content without its files
	files   []api.FileRef // a message's files, written in for each login
	of      string        // the session those files are of; "": session
	// app, login: an event for that login alone, whoever sees what session; login "*":
	// for the app, once a connection (a button it attached pressed); about: one about that login
	// (login-*), for every connection of the app (a login's own: its own only).
	app, login string
	about      bool
	// to: whom of the connections it is for: all, those that take messages live (Identify.Live)
	// or those that do not. passing: one of a message as it changes, of use only till the next:
	// not kept across a restart, and the one before it of the same message is dropped.
	to      int
	passing bool
	avatar  unique.Handle[string] // keeps this login avatar shared while the event is retained
}

const (
	toAll = iota
	toLive
	toWhole
)

type outbox struct {
	mu   sync.Mutex
	seq  int64
	list eventQueue
	wake chan struct{}
	// keep: where the events are kept across a restart (Service.Keep), dropped: when the old
	// ones were last dropped there.
	keep    Keeper
	dropped time.Time
	// loaded: closed once the events of before the start, numbered up to old, are in list
	// (Service.Keep); nil: there were none. closed ends reading them.
	loaded chan struct{}
	old    int64
	closed atomic.Bool
	logf   func(string, ...any)
}

func newOutbox(logf func(string, ...any)) *outbox {
	return &outbox{seq: time.Now().UnixMilli(), wake: make(chan struct{}), logf: logf}
}

func (o *outbox) add(e entry) entry {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.seq++
	e.sn, e.ev.SN = o.seq, o.seq
	if e.passing && e.ev.Message != nil {
		for i := o.list.n - 1; i >= 0 && i >= o.list.n-64; i-- {
			if l := o.list.at(i); l.passing && l.session == e.session && l.ev.Message != nil && l.ev.Message.ID == e.ev.Message.ID {
				o.list.remove(i)
				break
			}
		}
	}
	o.list.push(e)
	if !e.passing {
		o.store(e, o.logf)
	}
	for o.list.n > 0 && time.Since(o.list.at(0).at) > Keep {
		o.list.pop()
	}
	close(o.wake)
	o.wake = make(chan struct{})
	return e
}

// lockWith locks o with the events of before the start in its list, where what is asked for,
// after sn, is among them.
func (o *outbox) lockWith(sn int64) {
	o.mu.Lock()
	if o.loaded != nil && sn < o.old {
		o.mu.Unlock()
		<-o.loaded
		o.mu.Lock()
	}
}

// after is what came after sn, and a channel closed when more comes.
func (o *outbox) after(sn int64) ([]entry, <-chan struct{}) {
	o.lockWith(sn)
	defer o.mu.Unlock()
	i := o.list.n
	for i > 0 {
		e := o.list.at(i - 1)
		if e.sn <= sn || time.Since(e.at) > Keep {
			break
		}
		i--
	}
	var out []entry
	if i < o.list.n {
		out = make([]entry, o.list.n-i)
		for j := range out {
			out[j] = *o.list.at(i + j)
		}
	}
	return out, o.wake
}

func (o *outbox) last() int64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.seq
}

// message is the latest message kept with id in session id.
func (o *outbox) message(session, id string) (entry, bool) {
	o.lockWith(0)
	defer o.mu.Unlock()
	for i := o.list.n - 1; i >= 0; i-- {
		e := *o.list.at(i)
		if e.session == session && e.ev.Message != nil && e.ev.Message.ID == id {
			return e, true
		}
	}
	return entry{}, false
}

// render is e as login of app sees it: its files written in; for an app's, its mentions as <at>
// (mentions.go).
func (s *Service) render(e entry, app, login string) Event {
	ev := e.ev
	ev.Audience = nil
	if ev.Message != nil {
		m := *ev.Message
		var cev *channel.Event
		if d, ok := m.Data.(LogData); ok && d.Kind == channel.KindEvent {
			cev = d.Event
		}
		m.Content = nodeFiles(s.forApp(app, e.session, m.Content, cev), app, login)
		m.Content += fileElements(app, login, cmp.Or(e.of, e.session), e.files)
		m.Content = s.unthought(Caller{App: app, Login: login}, m.Content)
		ev.Message = &m
	}
	return ev
}

// Asked writes ask a of session's agent in channel ch, one it is told in (internal/relay: each it
// is in): one card, answered from any of them, closing in all. noted: the channel's message of it
// is new, under number seq.
func (s *Service) Asked(ch, session string, a api.Ask, origin string) (seq int64, noted bool) {
	st, err := s.b.Session(session)
	if err != nil {
		return 0, false
	}
	m := s.askMessage(st.Session, a)
	m.Channel, m.Guild = nil, nil
	m.CreatedAt = time.Now().UnixMilli()
	m.User = s.agentOf(session)
	l, noted := s.noteIn(ch, session, channel.KindAsk, Plain(Parse(m.Content), nil), m.ID, origin)
	if noted {
		// What it asked, kept past its close: drawn as a line of the conversation then.
		if r, ok := s.log.Revise(ch, l.Seq, nil, func(d *channel.Data) { d.Asked = s.askedOf(st.Session.ID, a) }); ok {
			l = r
		}
	}
	mc := m
	s.emitTo(toWhole, false, s.channelSession(ch), "", Event{Type: "message-created", Message: &mc, User: mc.User}, nil, "ask", origin)
	// To a page: the channel's own message of it, under its number, with the ask itself: the page
	// puts it in place of its composer till it is over.
	if noted || l.Seq != 0 {
		lm := m
		lm.ID = strconv.FormatInt(l.Seq, 10)
		d := logData(l)
		d.Ask = s.askData(st.ID, a)
		lm.Data = d
		s.emitTo(toLive, false, s.channelSession(ch), "", Event{Type: "message-created", Message: &lm, User: lm.User}, nil, "ask", origin)
	}
	return l.Seq, noted
}

// AskEscalated records that agentSession escalated open permission ask request of session to
// people, updating the open ask message in every channel it is shown in.
func (s *Service) AskEscalated(session, request, agentSession, reason string) {
	if s.log == nil {
		return
	}
	card := cardID(session, request)
	now := time.Now().UnixMilli()
	for _, ch := range s.askChannels(session) {
		l, ok := s.log.ByRef(ch, card)
		if !ok {
			continue
		}
		esc := api.AskEscalated{
			By:     s.agentID(agentSession),
			Name:   "@" + s.log.ShownIn(ch, agentSession),
			Reason: reason,
			At:     now,
		}
		m, ok := s.log.Revise(ch, l.Seq, nil, func(d *channel.Data) { x := esc; d.Escalated = &x })
		if !ok {
			continue
		}
		d := logData(m)
		d.Ask = s.openAskData(card, m.D.Escalated)
		lm := Message{ID: strconv.FormatInt(m.Seq, 10), Content: s.logContent(m), User: s.authorOf(m, nil), Member: s.memberOf(m), CreatedAt: m.At, UpdatedAt: now, Data: d}
		s.emitTo(toLive, false, s.channelSession(ch), "", Event{Type: "message-updated", Message: &lm, User: lm.User}, nil, "ask", "")
	}
}

// AskOver closes ask request of session's agent where it was told.
func (s *Service) AskOver(session, request string) {
	card := cardID(session, request)
	s.forget(card)
	chs := s.askedIn(session, card)
	for _, ch := range chs {
		ss := s.channelSession(ch)
		e, ok := s.out.message(ss.ID, card)
		if !ok {
			continue
		}
		m := *e.ev.Message
		m.Content = closedContent(m.Content)
		m.UpdatedAt = time.Now().UnixMilli()
		s.emitTo(toWhole, false, ss, "", Event{Type: "message-updated", Message: &m, User: m.User}, nil, "ask", "")
	}
	// To a page: its message of the ask, over (no ask with it).
	for _, ch := range chs {
		l, ok := s.log.ByRef(ch, card)
		if !ok {
			continue
		}
		ss := s.channelSession(ch)
		lm := Message{ID: strconv.FormatInt(l.Seq, 10), Content: s.logContent(l), User: s.authorOf(l, nil), Member: s.memberOf(l), CreatedAt: l.At, UpdatedAt: time.Now().UnixMilli(), Data: logData(l)}
		s.emitTo(toLive, false, ss, "", Event{Type: "message-updated", Message: &lm, User: lm.User}, nil, "ask", "")
	}
}

// Failed says session's agent's error text in channels chs, as its message of kind error.
func (s *Service) Failed(chs []string, session, text, origin string) {
	s.tellError(session, chs, text, origin)
}

// tellError says session's agent's error text in channels, as its message of kind error.
func (s *Service) tellError(session string, channels []string, text string, origin string) {
	for _, ch := range channels {
		m := Message{ID: "error:" + session + ":" + fmt.Sprint(time.Now().UnixNano()), Content: Escape(s.b.Mask(text)), CreatedAt: time.Now().UnixMilli()}
		m.User = s.agentOf(session)
		if l, ok := s.noteIn(ch, session, channel.KindError, text, "", origin); ok {
			m.ID = strconv.FormatInt(l.Seq, 10)
		}
		s.emit(s.channelSession(ch), Event{Type: "message-created", Message: &m, User: m.User}, nil, "error", origin)
	}
}

// askChannels are the channels session's agent's asks and errors are told in: each it is in
// (docs/channels.md "提问").
func (s *Service) askChannels(session string) []string {
	var out []string
	if s.log != nil {
		out = slices.Clone(s.log.Of(session))
	}
	if r, ok := s.b.(Restrictor); ok {
		out = slices.DeleteFunc(out, func(ch string) bool { return !r.TellIn(session, ch) })
	}
	return out
}

// askedIn are the channels session's ask card was told in, by their logs: the turn it was asked in
// may be over as it is answered, and askChannels says where one would be told now.
func (s *Service) askedIn(session, card string) []string {
	if s.log == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(s.log.Of(session)), func(ch string) bool {
		_, ok := s.log.ByRef(ch, card)
		return !ok
	})
}

// channelSession is channel ch as a session's state has it, for its events.
func (s *Service) channelSession(ch string) api.Session {
	if st, err := s.b.Session(ch); err == nil {
		return st.Session
	}
	return api.Session{ID: ch}
}

// emit keeps an event of session ss in the outbox, for the connections to send.
func (s *Service) emit(ss api.Session, ev Event, files []api.FileRef, kind string, origin ...string) {
	s.emitOf(ss, "", ev, files, kind, origin...)
}

// emitOf is emit for a message whose files are session of's (the agent that said it; "": ss's).
func (s *Service) emitOf(ss api.Session, of string, ev Event, files []api.FileRef, kind string, origin ...string) {
	ev.Timestamp = time.Now().UnixMilli()
	ev.Channel = s.channelMasked(ss)
	ev.Guild = s.guildOf(ss)
	ev.XType = "iridium"
	ev.XData = &EventData{Kind: kind}
	if len(origin) > 0 {
		ev.XData.Origin = origin[0]
	}
	if kind == "" {
		ev.XData = nil
		ev.XType = ""
	}
	s.add(ss, entry{at: time.Now(), session: ss.ID, of: of, ev: ev, files: files})
}

// emitTo is emitOf for some of the connections only (toLive, toWhole); passing as entry's.
func (s *Service) emitTo(to int, passing bool, ss api.Session, of string, ev Event, files []api.FileRef, kind, origin string) {
	ev.Timestamp = time.Now().UnixMilli()
	ev.Channel = s.channelMasked(ss)
	ev.Guild = s.guildOf(ss)
	ev.XType = "iridium"
	ev.XData = &EventData{Kind: kind, Origin: origin}
	s.add(ss, entry{at: time.Now(), session: ss.ID, of: of, ev: ev, files: files, to: to, passing: passing})
}

// add keeps e, an event of ss, in the outbox.
func (s *Service) add(ss api.Session, e entry) {
	s.out.add(e)
}

// sees: c sees what e is of: its session, or the folder group a guild-* event tells of (Guilds).
func (s *Service) sees(c Caller, e entry) bool {
	if w, ok := guildEvent(e); ok {
		return s.b.SeesGuild(c, w)
	}
	return s.b.Sees(c, e.session)
}

// hears: login c of an app (not the page's nor the host's) is told e, a message's event (its
// message, its reactions, a button pressed), only in a channel it is one of the people of (kumo,
// 2026-12-02: as on a platform, a bot hears the groups it is in); everything else as it sees.
func (s *Service) hears(c Caller, e entry) bool {
	if s.person(c.App) {
		return true
	}
	t := e.ev.Type
	if t != "internal" && !strings.HasPrefix(t, "message-") && !strings.HasPrefix(t, "reaction-") && !strings.HasPrefix(t, "interaction/") {
		return true
	}
	m, ok := s.b.(MemberSeer)
	return !ok || m.Member(c, e.session)
}

// conn is one app's event stream.
type conn struct {
	ws   *websocket.Conn
	wmu  sync.Mutex
	app  string
	only string // a login's own connection: its events only
	self any    // Caller.Self for a login's own connection (e.g. an agent turn's session)
	live bool   // Identify.Live
	// own: one of Iridium's own (Service.own): told events as messages, not member events.
	own bool
	// peer: another Iridium linked here (Peers): each event once, as the app, not once a login
	// (its logins are its agents and people, docs/link.md "重新设计"); its users' IDs whole.
	peer     bool
	prefixes *LivePrefixes
	sns      map[string]int64
	next     int64
}

func (cn *conn) send(ctx context.Context, op int, body any) error {
	b, err := json.Marshal(struct {
		Op   int `json:"op"`
		Body any `json:"body,omitempty"`
	}{op, body})
	if err != nil {
		return err
	}
	cn.wmu.Lock()
	defer cn.wmu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, writeWithin(len(b)))
	defer cancel()
	return cn.ws.Write(wctx, websocket.MessageText, b)
}

// writeWithin is how long a frame of n bytes may take to be written: 10 s, and as long as it
// takes at slowLink beside (otae-c, 2026-12-06: a list of 3000 rows, 1.8 MB, took more than 10 s
// on a slow link: the stream was dropped as it was written, opened again and the list sent whole
// again, never once whole). A peer gone is found by its reads (DeadAfter), not by this.
func writeWithin(n int) time.Duration {
	return 10*time.Second + time.Duration(n)*time.Second/slowLink
}

// slowLink: the slowest link a frame's write is waited for at, bytes a second (256 kbit/s).
const slowLink = 32 << 10

// hears: e is for this connection as one of Iridium's own or not (Service.own): an event of a
// channel as its message to the former; a member's change (memberEvent) to the latter.
func (cn *conn) hears(e entry) bool {
	if e.ev.Type == "internal" {
		return !cn.own
	}
	return cn.own || e.ev.XData == nil || e.ev.XData.Kind != channel.KindEvent
}

// sn is login's login.sn on this connection.
func (cn *conn) sn(login string) int64 {
	if v, ok := cn.sns[login]; ok {
		return v
	}
	cn.next++
	cn.sns[login] = cn.next
	return cn.next
}

// serveEvents is the WebSocket /v1/events: IDENTIFY (its token the app's TOKEN, unless the
// upgrade came with it; sn to resume), READY with the app's logins, PING/PONG, then EVENTs.
func (s *Service) serveEvents(w http.ResponseWriter, r *http.Request) {
	// Compressed where the peer can: a state is sent whole (the list, megabytes of JSON with a
	// few thousand rows, a tenth of that compressed), and a slow link carries it in seconds, not
	// minutes (otae-c, 2026-12-06). Each message on its own: the writers are pooled, not kept.
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, CompressionMode: websocket.CompressionNoContextTakeover})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c, authed := s.b.Who(r)
	cn := &conn{ws: ws, sns: map[string]int64{}}
	var id Identify
	ictx, icancel := context.WithTimeout(ctx, IdentifyWithin)
	for {
		_, b, err := ws.Read(ictx)
		if err != nil {
			icancel()
			return
		}
		var sig Signal
		if json.Unmarshal(b, &sig) != nil {
			icancel()
			ws.Close(4000, "invalid message")
			return
		}
		if sig.Op == OpPing {
			_ = cn.send(ctx, OpPong, struct{}{})
			continue
		}
		if sig.Op != OpIdentify {
			icancel()
			ws.Close(4000, "IDENTIFY first")
			return
		}
		if len(sig.Body) > 0 && json.Unmarshal(sig.Body, &id) != nil {
			icancel()
			ws.Close(4000, "invalid message")
			return
		}
		break
	}
	icancel()
	if id.Token != "" {
		tc, ok := s.b.AppByToken(r, id.Token)
		// A TOKEN in IDENTIFY wins over what the browser brought along (a cookie, the host's
		// page); only an app's own Authorization must agree with it.
		if !ok || (authed && !c.Only && tc.App != c.App) {
			ws.Close(4004, "invalid token")
			return
		}
		c, authed = tc, true
	}
	if !authed {
		ws.Close(4004, "invalid token")
		return
	}
	cn.app = c.App
	cn.live = id.Live
	cn.own = s.own(c)
	if p, ok := s.b.(Peers); ok && !c.Only {
		cn.peer = p.Peer(c.App)
		if cn.peer && id.Live && id.Deltas {
			cn.prefixes = &LivePrefixes{}
		}
	}
	if c.Only {
		cn.only = c.Login
		cn.self = c.Self
	}
	defer s.b.Track(r, c.App, cancel)()
	cursor := fullSN(s.out.last(), snSlots-1)
	if id.SN > 0 {
		cursor = min(id.SN, cursor)
	}
	ready := Ready{Logins: []Login{}, ProxyURLs: []string{}}
	for _, l := range cn.logins(s.b.Logins(c.App)) {
		ready.Logins = append(ready.Logins, s.loginOf(c.App, l, cn.sn(l.ID), true))
	}
	if err := cn.send(ctx, OpReady, ready); err != nil {
		return
	}
	go s.deliver(ctx, cancel, cn, cursor)
	// One watch per connection. A replacement does not cancel a frame in flight.
	var changes chan Watch
	watch := func(w Watch) {
		w.Rows = id.Rows
		if !c.Only {
			return
		}
		if changes == nil {
			if len(w.Keys) == 0 {
				return
			}
			changes = make(chan Watch, 1)
			go func() {
				defer cancel()
				_ = s.b.Watch(ctx, r, c, changes, func(kind string, data []byte) error {
					return cn.send(ctx, OpState, State{Type: kind, Data: data})
				})
			}()
		}
		select {
		case changes <- w:
		case <-ctx.Done():
		}
	}
	watch(Watch{Keys: id.Watch})
	for {
		rctx, rcancel := context.WithTimeout(ctx, DeadAfter)
		_, b, err := ws.Read(rctx)
		rcancel()
		if err != nil {
			return
		}
		var sig Signal
		if json.Unmarshal(b, &sig) != nil {
			continue
		}
		switch sig.Op {
		case OpPing:
			if cn.send(ctx, OpPong, struct{}{}) != nil {
				return
			}
		case OpWatch:
			var wb Watch
			if json.Unmarshal(sig.Body, &wb) == nil {
				watch(wb)
			}
		}
	}
}

// logins is ls, or of them only the connection's own login.
func (cn *conn) logins(ls []LoginInfo) []LoginInfo {
	if cn.only == "" {
		return ls
	}
	return slices.DeleteFunc(ls, func(l LoginInfo) bool { return l.ID != cn.only })
}

// deliver sends the outbox from after done (an sn as sent: fullSN) on: each event to each login
// that sees its session, with an sn of its own.
func (s *Service) deliver(ctx context.Context, cancel func(), cn *conn, done int64) {
	defer cancel()
	for {
		es, wake := s.out.after(done/snSlots - 1)
		if len(es) > 0 {
			logins := cn.logins(s.b.Logins(cn.app))
			for _, e := range es {
				if (e.to == toLive && !cn.live) || (e.to == toWhole && cn.live) || !cn.hears(e) {
					done = max(done, fullSN(e.sn, snSlots-1))
					continue
				}
				k := 0
				send := func(l LoginInfo, ev Event) bool {
					sn := fullSN(e.sn, k)
					k++
					if sn <= done {
						return true
					}
					ev.SN = sn
					if cn.prefixes != nil {
						ev = cn.prefixes.compact(ev, e.passing)
					}
					if err := cn.send(ctx, OpEvent, ev); err != nil {
						return false
					}
					done = sn
					return true
				}
				switch {
				case e.about:
					if e.app == cn.app && (cn.only == "" || cn.only == e.login) {
						ev := e.ev
						lg := *ev.Login
						lg.SN = cn.sn(e.login)
						ev.Login = &lg
						if !send(LoginInfo{ID: e.login}, ev) {
							return
						}
					}
				case e.app != "" && e.login == "*":
					if e.app == cn.app && len(logins) > 0 {
						l := logins[0]
						ev := s.render(e, cn.app, l.ID)
						lg := s.loginOf(cn.app, l, cn.sn(l.ID), false)
						ev.Login = &lg
						if !send(l, ev) {
							return
						}
					}
				case cn.peer:
					// Another Iridium: once, as its app, where it sees the channel.
					left := e.app == cn.app && e.login == "" && e.ev.Type == "guild-member-removed"
					if e.app == "" || left {
						var l LoginInfo
						if len(logins) > 0 {
							l = logins[0]
						}
						if c := (Caller{App: cn.app}); left || s.sees(c, e) && s.hears(c, e) {
							ev := s.render(e, cn.app, l.ID)
							if p, ok := s.b.(PeerEvents); ok && ev.Channel != nil {
								ev.Audience = p.PeerAudience(c, e.session)
							}
							if l.ID != "" {
								lg := s.loginOf(cn.app, l, cn.sn(l.ID), false)
								ev.Login = &lg
							}
							if !send(l, ev) {
								return
							}
						}
					}
				default:
					for _, l := range logins {
						if e.app != "" {
							if e.app != cn.app || e.login != l.ID {
								continue
							}
						} else if c := (Caller{App: cn.app, Login: l.ID, LoginName: l.Name, Self: cn.self}); !s.sees(c, e) || !s.hears(c, e) {
							continue
						}
						ev := s.render(e, cn.app, l.ID)
						lg := s.loginOf(cn.app, l, cn.sn(l.ID), false)
						ev.Login = &lg
						if !send(l, ev) {
							return
						}
					}
				}
				done = max(done, fullSN(e.sn, snSlots-1))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		}
	}
}
