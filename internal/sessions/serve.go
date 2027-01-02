package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/version"
)

// PeerMay are the calls another Iridium may make of a session this one runs for it: what a
// person in its channel does with the agent there, or the channel itself.
var PeerMay = map[string]bool{
	"State": true, "End": true, "Where": true, "Messages": true, "Raw": true, "Full": true, "Image": true,
	"InTurn": true, "AskKind": true, "IsCommand": true, "RunsItself": true, "SessionPresets": true, "FileRead": true, "UploadPart": true, "Quota": true, "Usage": true,
	"SendAs": true, "SendIfRunning": true, "Prestart": true, "EditQueued": true, "DeleteQueued": true, "Requeue": true,
	"Continue": true, "Steer": true, "Interrupt": true, "Stop": true, "StopTask": true,
	"Answer": true, "AnswerCard": true, "Press": true,
	"SetModel": true, "SetEffort": true, "SetPreset": true, "SetUltracode": true,
	// What works here works the same across a Link.
	"SetMode": true, "Rules": true, "ClearRules": true, "Injections": true, "Shell": true, "ShellRead": true, "ShellStop": true,
	"PatchAgent": true, "Card": true, "Face": true, "InputState": true, "RevokeTurn": true,
}

// Open is what another Iridium asks a session of: the login shared with it (a role, a kind of
// agent behind it), the one to carry on (revive), what is set for it there.
type Open struct {
	Login  string `json:"login"`
	Resume string `json:"resume,omitempty"`
	// Only: Resume or nothing (ErrNotFound), never one made anew.
	Only bool `json:"only,omitempty"`
	// Channel: where it is a member there (this Iridium's list of what it runs for others).
	Channel string `json:"channel,omitempty"`
	// ChannelID: the calling node's channel ID, keying per-channel state here per peer channel.
	ChannelID string   `json:"channelId,omitempty"`
	UsedNicks []string `json:"usedNicks,omitempty"`
	// UsedColors is a set of tags, without the channel's member IDs.
	UsedColors map[api.Color]bool `json:"usedColors,omitempty"`
	// New: one made anew, as that Iridium starts a session of its own (its role, model, effort,
	// mode, preset, key, persona, name): made here as one of this one's is, of the kind the login
	// is, but for what is of that Iridium's place alone. Its Cwd: the folder it is made in here,
	// within a folder of a group shared with that one, refused outside them; none,
	// the one the login was shared with. Its Avatar: a glyph, or the image that Iridium made of
	// what it was given (a data: URL). Nil: a start of the kind as it is.
	New *api.NewSession `json:"new,omitempty"`
}

// Peer is the other Iridium as this one serves it.
type Peer interface {
	// CheckCall authorizes the call and returns the peer scoped to that call alone.
	CheckCall(Msg) (Peer, error)
	// Drives: session id is one it drives here: one this Iridium runs for it, or one of this
	// Iridium's own its agent put in a channel of it (docs/link.md "加入").
	Drives(id string) bool
	// Theirs: turn of session id ("" the one it is at now), or its input input, is its: a call of
	// it began it, or none did and it drives the session (relay.Whose). Of a session's turns
	// only its own are told it, and its own asks and waiting inputs; its asks alone it answers.
	Theirs(id, turn, input string) bool
	// Open makes, or finds again, the session it asks for: its ID.
	Open(ctx context.Context, o Open) (string, error)
	// Close: it has done with session id.
	Close(ctx context.Context, id string) error
	// Choices: what a session of the login shared with it may be started with (its models,
	// efforts), asked before it is opened.
	Choices(ctx context.Context, login string) (api.AgentChoices, error)
	// PeerSessions lists the agent sessions this Iridium runs and offers on this Link.
	PeerSessions(ctx context.Context) ([]api.Session, error)
	// PeerUsage is the usage here of that Iridium's own (its people, agents and bots' logins,
	// and it as no one: GET internal/usage?app=<it>), as ask says; docs/link.md "用量".
	PeerUsage(ctx context.Context, ask UsageAsk) (api.Usage, error)
	// PeerQuota is the cached quota of the agents offered to this peer. Offset is seconds east of UTC.
	PeerQuota(ctx context.Context, offset int) (api.Quota, error)
	// PeerSync: that Iridium turns 同步更新 with it on or off (docs/link.md), here as there: the
	// way the Iridium a Link was dialed to reaches the one that dialed (it has no link of its own).
	PeerSync(ctx context.Context, on bool) error
	// PeerGitHub reads one local login's GitHub binding (and token when withToken is true) for a
	// linked peer node (single-hop, never recurses).
	PeerGitHub(ctx context.Context, login string, withToken bool) (api.GitHubPeer, error)
	// Decline: that Iridium takes no more of group (an ID here) this one shares with it: taken
	// out of what this Link shares, as its Admin would (docs/link.md "不接受此共享"). Not shared:
	// nothing to do.
	Decline(ctx context.Context, group int64) error
	// From is where what it gives session id in call c comes from here (session.From): its
	// words are its own, whoever said them there; whose the call is there (c.Who) the login of it
	// they came by, its use counted to (docs/link.md "用量").
	From(id string, c session.Call) string
	// Ir names it as a session.Call's Ir: the link's ID here.
	Ir() string
	// Greeted: its hello, its node ID and what it takes beyond the calls (Hello.Node, Takes),
	// before any call of its is answered. An error ends the connection, said as its reason:
	// ErrRenamed (this Iridium's app of it renamed to its node ID), or why it is refused.
	Greeted(h Hello) error
	// AskFor is whose turn raised ask request of session id, as it names its caller (its
	// session.Call's Who): told it with the ask (api.Ask.For), so that the ask goes to that one
	// there; "" none of its.
	AskFor(id, request string) string
	// Reports is the turn whose call held for its tasks the turn session id's agent began itself
	// (turn) reports on: told it with the turn's start (session.Notice.Reports), so that the turn
	// is whose that one was there; "" none.
	Reports(id, turn string) string
	// Embed is text, said by session id's agent, with the files it shows by path as links of
	// this Iridium: told it so, that it reads them from here (FileRead).
	Embed(id, text string) string
	// EmbedSaid is Embed of words it read in the record of session id, run for it: said while
	// nobody told it of them (this Iridium's restart), so not linked yet. Words not in the
	// record's last page are given back as they are.
	EmbedSaid(ctx context.Context, id, text string) (string, error)
}

// PeerCalls are the calls of Peer another Iridium may make, made by their names as those of
// Sessions are (none is written out here); every other is refused. Each checks at its entry what
// it is of: a session, run for that Iridium.
// OwnershipPeer is optionally implemented by Peer to handle opaque
// SyncOwnership and SyncSession payloads without coupling sessions to ownership.
type OwnershipPeer interface {
	SyncOwnership(ctx context.Context, raw json.RawMessage) (json.RawMessage, error)
	SyncSession(ctx context.Context, raw json.RawMessage) (json.RawMessage, error)
	ArchiveFromHome(ctx context.Context, raw json.RawMessage) (json.RawMessage, error)
	ClearSession(ctx context.Context, raw json.RawMessage) (json.RawMessage, error)
}

var PeerCalls = map[string]bool{
	"Open": true, "Close": true, "Choices": true, "PeerSessions": true, "PeerUsage": true, "PeerQuota": true, "PeerSync": true, "PeerGitHub": true, "Decline": true, "EmbedSaid": true,
}

var (
	peerType     = reflect.TypeOf((*Peer)(nil)).Elem()
	sessionsType = reflect.TypeOf((*Sessions)(nil)).Elem()
	ctxType      = reflect.TypeOf((*context.Context)(nil)).Elem()
	errType      = reflect.TypeOf((*error)(nil)).Elem()
)

// Methods are the calls that cross: those of Sessions but Watch, which is the pushes, and those
// of Peer another Iridium may make (PeerCalls).
func Methods() []string {
	var out []string
	for i := range sessionsType.NumMethod() {
		if n := sessionsType.Method(i).Name; n != "Watch" {
			out = append(out, n)
		}
	}
	for i := range peerType.NumMethod() {
		if n := peerType.Method(i).Name; PeerCalls[n] {
			out = append(out, n)
		}
	}
	out = append(out, "InputState", "RevokeTurn", "SyncOwnership", "SyncSession", "ArchiveFromHome", "ClearSession")
	return out
}

// Feed is the notices of this Iridium's sessions, for each connection that watches some.
type Feed struct {
	mu       sync.Mutex
	n        int
	taps     map[int]func(session.Notice)
	inFlight map[[2]string]int
}

// NewFeed is the notices of local's sessions.
func NewFeed(local Sessions) *Feed {
	f := &Feed{taps: map[int]func(session.Notice){}}
	local.Watch(func(n session.Notice) {
		f.mu.Lock()
		fs := make([]func(session.Notice), 0, len(f.taps))
		for _, t := range f.taps {
			fs = append(fs, t)
		}
		f.mu.Unlock()
		for _, t := range fs {
			t(n)
		}
	})
	return f
}

func (f *Feed) tap(t func(session.Notice)) (stop func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	n := f.n
	f.taps[n] = t
	return func() {
		f.mu.Lock()
		delete(f.taps, n)
		f.mu.Unlock()
	}
}

func (f *Feed) beginInput(id, input string) {
	if f == nil || id == "" || input == "" {
		return
	}
	f.mu.Lock()
	if f.inFlight == nil {
		f.inFlight = map[[2]string]int{}
	}
	f.inFlight[[2]string{id, input}]++
	f.mu.Unlock()
}

func (f *Feed) endInput(id, input string) {
	if f == nil || id == "" || input == "" {
		return
	}
	key := [2]string{id, input}
	f.mu.Lock()
	if f.inFlight[key] <= 1 {
		delete(f.inFlight, key)
	} else {
		f.inFlight[key]--
	}
	f.mu.Unlock()
}

func (f *Feed) inFlightInput(id, input string) bool {
	if f == nil || id == "" || input == "" {
		return false
	}
	f.mu.Lock()
	n := f.inFlight[[2]string{id, input}]
	f.mu.Unlock()
	return n > 0
}

// pieces tells the notices of the sessions a peer watches in order, what an agent writes and thinks
// (many pieces a second) joined, at most one a hub.DraftEvery: what its agent does next goes only
// after all it wrote before.
type pieces struct {
	tell func(session.Notice)
	mu   sync.Mutex
	of   map[string]*session.Notice // by session: what is joined, not told yet
}

func (p *pieces) add(n session.Notice) {
	p.mu.Lock()
	defer p.mu.Unlock()
	was := p.of[n.Session]
	piece := n.Kind == session.NoticeWriting || n.Kind == session.NoticeThinking
	if was != nil && piece && was.Kind == n.Kind && was.Turn == n.Turn {
		was.Text += n.Text
		return
	}
	p.flush(n.Session, was)
	if !piece {
		p.tell(n)
		return
	}
	if p.of == nil {
		p.of = map[string]*session.Notice{}
	}
	now := &n
	p.of[n.Session] = now
	time.AfterFunc(hub.DraftEvery, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.flush(now.Session, now)
	})
}

// flush tells n of session id, if it is still what waits there. Caller holds mu.
func (p *pieces) flush(id string, n *session.Notice) {
	if n == nil || p.of[id] != n {
		return
	}
	delete(p.of, id)
	p.tell(*n)
}

// Serve is A's side of the connection c to peer p till it or ctx ends: its calls answered by
// local, what happens in the sessions it watches told it (notices from feed; states and drafts
// from h, as A's own pages get them). This one's hello says node, its node ID. Its hello, of this
// connection's version (Wire), comes first (after a Sub at most) and within HelloWait; else it is
// refused (ErrPeerOld).
func Serve(ctx context.Context, c Conn, local Sessions, feed *Feed, h *hub.Hub, p Peer, node string, logf func(string, ...any)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	gives := []string{TakesIr, GivesChannelUsage, GivesHTTPFiles, GivesAgentID, GivesOwnership}
	if err := c.Write(ctx, Msg{Hello: &Hello{Node: node, Methods: Methods(), Gives: gives, OwnIDs: true, Wire: WireNow, Version: version.Version}}); err != nil {
		return err
	}
	var mu sync.Mutex
	watched := map[string]bool{}
	allows := func(n session.Notice) bool {
		mu.Lock()
		w := watched[n.Session]
		mu.Unlock()
		return w && p.Drives(n.Session) && tells(p, n)
	}
	tell := func(n session.Notice) {
		// Recheck watch, hold, and turn ownership right before writing so delayed
		// coalesced writing/thinking notices cannot slip out after revocation.
		if !allows(n) {
			return
		}
		if err := c.Write(ctx, Msg{S: n.Session, Notice: &n}); err != nil {
			cancel()
		}
	}
	said := pieces{tell: tell}
	stopTap := feed.tap(func(n session.Notice) {
		if !allows(n) {
			return
		}
		if n.Ask != nil {
			a := *n.Ask
			a.For = p.AskFor(n.Session, a.RequestID)
			n.Ask = &a
		}
		if n.Kind == session.NoticeTurnStart && n.Input == "" {
			n.Reports = p.Reports(n.Session, n.Turn)
		}
		if n.Kind == session.NoticeMessage || n.Kind == session.NoticeTurnEnd {
			n.Text = p.Embed(n.Session, n.Text)
		}
		said.add(n)
	})
	defer stopTap()
	// Stop senders between batches, keeping pending deltas for retained sessions.
	sub := h.Subscribe(nil)
	defer sub.Close()
	stopWatch := func() {}
	defer func() {
		cancel()
		stopWatch()
	}()
	watch := func(ids []string) {
		var keys []string
		w := map[string]bool{}
		for _, id := range ids {
			w[id] = true
			keys = append(keys, "session:"+id, "context:"+id)
		}
		mu.Lock()
		watched = w
		mu.Unlock()
		stopWatch()
		sub.SetKeys(keys)
		wctx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		stopWatch = func() {
			stop()
			<-done
		}
		go func() {
			defer close(done)
			err := sub.Run(wctx, func(event string, data []byte) error {
				// Finish a frame already being written with the connection's context.
				// Cancelling a WebSocket write would close the whole connection.
				if err := ctx.Err(); err != nil {
					return err
				}
				switch event {
				case "state":
					var st api.StateEvent
					if json.Unmarshal(data, &st) != nil {
						return nil
					}
					_, id, _ := strings.Cut(st.Key, ":")
					if !p.Drives(id) {
						return nil
					}
					if strings.HasPrefix(st.Key, "session:") {
						data = withAskFor(p, id, data)
					}
					return c.Write(ctx, Msg{S: id, State: data})
				case "draft":
					var d api.DraftEvent
					if json.Unmarshal(data, &d) != nil || !p.Drives(d.Session) || !p.Theirs(d.Session, "", "") {
						return nil
					}
					return c.Write(ctx, Msg{S: d.Session, Draft: &d})
				}
				return nil
			}, func() error { return nil }, func() {})
			if err != nil {
				cancel()
			}
		}()
	}
	if err := greeted(ctx, c, p, watch); err != nil {
		return err
	}
	if a, ok := p.(interface{ WatchAccess(context.Context, Conn) }); ok {
		go a.WatchAccess(ctx, c)
	}
	if o, ok := p.(interface{ WatchOwnership(context.Context, Conn) }); ok {
		go o.WatchOwnership(ctx, c)
	}
	for {
		m, err := c.Read(ctx)
		if err != nil {
			return err
		}
		switch {
		case m.Hello != nil:
			if err := greeting(m.Hello); err != nil {
				return refuse(c, err)
			}
			if err := p.Greeted(*m.Hello); err != nil {
				return refuse(c, err)
			}
		case m.Sub != nil:
			watch(*m.Sub)
		case m.M != "":
			var inSID, inID string
			if m.M == "SendAs" && len(m.A) >= 2 {
				_ = json.Unmarshal(m.A[0], &inSID)
				_ = json.Unmarshal(m.A[1], &inID)
				if inSID != "" && inID != "" {
					feed.beginInput(inSID, inID)
				}
			}
			go func() {
				if inSID != "" && inID != "" {
					defer feed.endInput(inSID, inID)
				}
				out := Msg{ID: m.ID, part: partFor(c)}
				r, err := answer(ctx, local, feed, p, m, out.part)
				out.R = r
				if err != nil {
					out = Msg{ID: m.ID, E: errOf(err)}
				}
				if err := c.Write(ctx, out); err != nil {
					logf("sessions: answering %s: %v", m.M, err)
				}
			}()
		}
	}
}

// greeted reads c till its hello (of this connection's version, Wire), a Sub before it
// watched: p is told it. A call before it, a hello without, or none within HelloWait is an
// older Iridium: refused.
func greeted(ctx context.Context, c Conn, p Peer, watch func([]string)) error {
	hctx, cancel := context.WithTimeout(ctx, HelloWait)
	defer cancel()
	for {
		m, err := c.Read(hctx)
		switch {
		case err != nil && ctx.Err() == nil && hctx.Err() != nil:
			return refuse(c, fmt.Errorf("%w (no hello in %s)", ErrPeerOld, HelloWait))
		case err != nil:
			return err
		case m.Hello != nil:
			if err := greeting(m.Hello); err != nil {
				return refuse(c, err)
			}
			if err := p.Greeted(*m.Hello); err != nil {
				return refuse(c, err)
			}
			return nil
		case m.M != "":
			return refuse(c, ErrPeerOld)
		case m.Sub != nil:
			watch(*m.Sub)
		}
	}
}

// answer is call m of p's, made of local if p may: a call of Peer's own (PeerCalls) by its name,
// each checking at its entry what it is of; else one of Sessions' (PeerMay) of a session p drives
// (Drives).
func answer(ctx context.Context, local Sessions, feed *Feed, p Peer, m Msg, reply *binaryPart) ([]json.RawMessage, error) {
	p, err := p.CheckCall(m)
	if err != nil {
		return nil, err
	}
	if m.M == "SyncOwnership" || m.M == "SyncSession" || m.M == "ArchiveFromHome" || m.M == "ClearSession" {
		op, ok := p.(OwnershipPeer)
		if !ok {
			return nil, fmt.Errorf("%w: %s is not supported", session.ErrBadRequest, m.M)
		}
		if len(m.A) != 1 {
			return nil, fmt.Errorf("%w: %s: expected 1 argument", session.ErrBadRequest, m.M)
		}
		var out json.RawMessage
		var err error
		switch m.M {
		case "SyncOwnership":
			out, err = op.SyncOwnership(ctx, m.A[0])
		case "SyncSession":
			out, err = op.SyncSession(ctx, m.A[0])
		case "ArchiveFromHome":
			out, err = op.ArchiveFromHome(ctx, m.A[0])
		case "ClearSession":
			out, err = op.ClearSession(ctx, m.A[0])
		}
		if err != nil {
			return nil, err
		}
		return []json.RawMessage{out}, nil
	}
	if PeerCalls[m.M] {
		return call(ctx, reflect.ValueOf(p), peerType, m.M, m.A, m.part, reply)
	}
	if !PeerMay[m.M] {
		return nil, fmt.Errorf("%w: %s is not for another Iridium", session.ErrBadRequest, m.M)
	}
	id, err := sessionOf(m)
	if err != nil {
		return nil, err
	}
	if !p.Drives(id) {
		return nil, session.ErrNotFound // none of its: as if there were none
	}
	if m.M == "InputState" {
		if len(m.A) < 2 {
			return nil, fmt.Errorf("%w: InputState: missing input", session.ErrBadRequest)
		}
		var input string
		if err := json.Unmarshal(m.A[1], &input); err != nil || input == "" {
			return nil, fmt.Errorf("%w: InputState: bad input", session.ErrBadRequest)
		}
		state := "unknown"
		if feed.inFlightInput(id, input) {
			state = "pending"
		} else if c, ok := p.(interface{ InputState(id, input string) string }); ok {
			state = c.InputState(id, input)
		}
		b, _ := json.Marshal(state)
		return []json.RawMessage{b}, nil
	}
	if m.M == "RevokeTurn" {
		if len(m.A) < 2 {
			return nil, fmt.Errorf("%w: RevokeTurn: missing keys", session.ErrBadRequest)
		}
		var keys []string
		if err := json.Unmarshal(m.A[1], &keys); err != nil {
			return nil, fmt.Errorf("%w: RevokeTurn: bad keys", session.ErrBadRequest)
		}
		if r, ok := p.(interface {
			RevokeTurn(id string, keys []string)
		}); ok {
			r.RevokeTurn(id, keys)
		}
		return nil, nil
	}
	if (m.M == "Answer" || m.M == "AnswerCard") && !p.Theirs(id, "", "") {
		return nil, session.ErrNotFound // an ask of a turn not its own
	}
	// A peer from before record views asks for an ordinary page.
	if m.M == "Messages" && len(m.A) == 3 {
		m.A = append(m.A, json.RawMessage("{}"))
	}
	// Its usage: of the turns it called alone (localSessions.Usage).
	if m.M == "Usage" && len(m.A) > 1 {
		var ask UsageAsk
		if err := json.Unmarshal(m.A[1], &ask); err != nil {
			return nil, fmt.Errorf("%w: Usage: %v", session.ErrBadRequest, err)
		}
		ask.Ir = p.Ir()
		m.A[1], _ = json.Marshal(ask)
	}
	// What another Iridium sends: its words from it (From), its call of that Iridium (Ir), the
	// channel and message there as it says.
	if (m.M == "SendAs") && len(m.A) > 3 {
		var call session.Call
		if err := json.Unmarshal(m.A[3], &call); err != nil {
			return nil, fmt.Errorf("%w: SendAs: its call: %v", session.ErrBadRequest, err)
		}
		call.From, call.Ir = p.From(id, call), p.Ir()
		m.A[3], _ = json.Marshal(call)
	}
	r, err := call(ctx, reflect.ValueOf(local), sessionsType, m.M, m.A, m.part, reply)
	if m.M == "State" && len(r) > 0 {
		r[0] = stateAskFor(p, id, r[0])
	}
	return r, err
}

// tells: notice n is told p: of the session itself (its context, its process, its model), an
// ask withdrawn, all; else what is of its own turns (Theirs: an input taken, the input's; an ask,
// the turn's at it now).
func tells(p Peer, n session.Notice) bool {
	switch n.Kind {
	case session.NoticeCompacted, session.NoticeStarted, session.NoticeModel, session.NoticeAskDone:
		return true
	case session.NoticeTaken:
		return p.Theirs(n.Session, "", n.Text)
	}
	return p.Theirs(n.Session, n.Turn, "")
}

// withAskFor is ev, a state event of session here (api.StateEvent), as stateAskFor has it; as it
// is where that changes nothing.
func withAskFor(p Peer, here string, ev []byte) []byte {
	if !asksOrWaits(ev) {
		return ev
	}
	var e struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	if json.Unmarshal(ev, &e) != nil {
		return ev
	}
	v := stateAskFor(p, here, e.Value)
	if bytes.Equal(v, e.Value) {
		return ev
	}
	e.Value = v
	b, err := json.Marshal(e)
	if err != nil {
		return ev
	}
	return b
}

// stateAskFor is st, a state of session here (api.SessionState), of p's (Theirs) alone: its asks,
// each with its For, where the turn at it now is p's; the inputs waiting that are p's.
func stateAskFor(p Peer, here string, st json.RawMessage) json.RawMessage {
	var x api.SessionState
	if !asksOrWaits(st) || json.Unmarshal(st, &x) != nil {
		return st
	}
	if !p.Theirs(here, "", "") {
		x.Asks = nil
	}
	for i := range x.Asks {
		x.Asks[i].For = p.AskFor(here, x.Asks[i].RequestID)
	}
	x.Queue = slices.DeleteFunc(x.Queue, func(q api.Queued) bool { return !p.Theirs(here, "", q.ID) })
	b, err := json.Marshal(x)
	if err != nil {
		return st
	}
	return b
}

// asksOrWaits: a state (or its event), JSON, has an ask or an input waiting.
func asksOrWaits(st []byte) bool {
	return bytes.Contains(st, []byte(`"requestId"`)) || bytes.Contains(st, []byte(`"queue":[{`))
}

// sessionOf is the session call m is of: its first argument, or the one its card names.
func sessionOf(m Msg) (string, error) {
	if len(m.A) == 0 {
		return "", fmt.Errorf("%w: no session", session.ErrBadRequest)
	}
	if m.M == "AnswerCard" {
		var a api.CardAnswer
		if json.Unmarshal(m.A[0], &a) != nil {
			return "", fmt.Errorf("%w: no card", session.ErrBadRequest)
		}
		if id, ok := CardSession(a.Card); ok {
			return id, nil
		}
		return "", fmt.Errorf("%w: no card %q", session.ErrBadRequest, a.Card)
	}
	var id string
	if json.Unmarshal(m.A[0], &id) != nil {
		return "", fmt.Errorf("%w: no session", session.ErrBadRequest)
	}
	return id, nil
}

// CardSession is the session card is of ("ask:<session>:<request>").
func CardSession(card string) (string, bool) {
	rest, ok := strings.CutPrefix(card, "ask:")
	id, _, ok2 := strings.Cut(rest, ":")
	return id, ok && ok2 && id != ""
}

// Call makes call method of s with args (JSON, in order; its context, ctx): what it gave, all
// but its error, as JSON. Any method of Sessions, by its name: none is written out here.
func Call(ctx context.Context, s Sessions, method string, args []json.RawMessage) ([]json.RawMessage, error) {
	if method == "Watch" {
		return nil, fmt.Errorf("%w: no call %s", session.ErrBadRequest, method)
	}
	return call(ctx, reflect.ValueOf(s), sessionsType, method, args, nil, nil)
}

// call makes call method of v, a value of interface t, with args (JSON, in order; its context
// ctx): what it gave, all but its error, as JSON.
func call(ctx context.Context, v reflect.Value, t reflect.Type, method string, args []json.RawMessage, input, reply *binaryPart) ([]json.RawMessage, error) {
	if _, ok := t.MethodByName(method); !ok {
		return nil, fmt.Errorf("%w: no call %s", session.ErrBadRequest, method)
	}
	fn := v.MethodByName(method)
	ft := fn.Type()
	in := make([]reflect.Value, 0, ft.NumIn())
	i := 0
	for k := range ft.NumIn() {
		pt := ft.In(k)
		if pt == ctxType {
			in = append(in, reflect.ValueOf(ctx))
			continue
		}
		v := reflect.New(pt)
		if i < len(args) {
			if err := input.decode(i, args[i], v.Interface()); err != nil {
				return nil, fmt.Errorf("%w: %s: argument %d: %v", session.ErrBadRequest, method, i, err)
			}
		} else if !(ft.IsVariadic() && k == ft.NumIn()-1) {
			return nil, fmt.Errorf("%w: %s takes more", session.ErrBadRequest, method)
		}
		in = append(in, v.Elem())
		i++
	}
	var out []reflect.Value
	if ft.IsVariadic() {
		out = fn.CallSlice(in)
	} else {
		out = fn.Call(in)
	}
	var r []json.RawMessage
	for j, o := range out {
		if ft.Out(j) == errType {
			if !o.IsNil() {
				return nil, o.Interface().(error)
			}
			continue
		}
		b, err := reply.encode(len(r), o.Interface())
		if err != nil {
			return nil, err
		}
		r = append(r, b)
	}
	return r, nil
}

// missing are the methods of Sessions hello does not say it answers, sorted.
func missing(h Hello) []string {
	has := map[string]bool{}
	for _, m := range h.Methods {
		has[m] = true
	}
	var out []string
	for _, m := range Methods() {
		if !has[m] {
			out = append(out, m)
		}
	}
	sort.Strings(out)
	return out
}

var errClosed = errors.New("the connection ended") // internal: the connection ends
