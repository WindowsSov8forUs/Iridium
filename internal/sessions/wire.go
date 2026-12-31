package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/files"
	"github.com/kumoSleeping/iridium/internal/namepool"
	"github.com/kumoSleeping/iridium/internal/pathsafe"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// The connection between two Iridiums for sessions (docs/link.md "会话接口"): the one that runs
// them (A) dials the one that has them in its channels (B) and serves its calls; B is told what
// happens in the sessions it watches. One Msg a message, each way.

// Path is where A dials B.
const Path = "/v1/internal/link/sessions"

// Msg is one message of the connection.
type Msg struct {
	part    *binaryPart     // a negotiated byte argument or result carried outside JSON
	Limited bool            `json:"limited,omitempty"`
	Who     string          `json:"who,omitempty"`
	Holders *[]string       `json:"holders,omitempty"`
	Access  json.RawMessage `json:"access,omitempty"`
	// Packs (A to B): the appearance packs A's own people and agents have on (api.Packs).
	Packs json.RawMessage `json:"packs,omitempty"`
	// A call (B to A): ID, M the method of Sessions (or Open, Close), A its arguments in order,
	// its context left out. Its reply (A to B): the same ID, R what it gave but its error, or E.
	ID int64             `json:"id,omitempty"`
	M  string            `json:"m,omitempty"`
	A  []json.RawMessage `json:"a,omitempty"`
	R  []json.RawMessage `json:"r,omitempty"`
	E  *Err              `json:"e,omitempty"`
	// Hello (A to B, first): what A answers, what it gives (Gives). B to A, after its first Sub:
	// what B takes of A beyond the calls (Takes). Each says its node ID (Node), and refuses the
	// other's of an older connection (Wire: an older Iridium, ErrPeerOld).
	Hello *Hello `json:"hello,omitempty"`
	// Sub (B to A): the sessions B watches now, all of them (none: an empty list).
	Sub *[]string `json:"sub,omitempty"`
	// What happens in session S (A to B): a notice, a state of A's hub ({key, value}: the
	// session's, its context's), a piece of what its agent writes.
	S         string          `json:"s,omitempty"`
	Notice    *session.Notice `json:"notice,omitempty"`
	State     json.RawMessage `json:"state,omitempty"`
	Draft     *api.DraftEvent `json:"draft,omitempty"`
	Ownership json.RawMessage `json:"ownership,omitempty"`
}

// Hello is what A says first: the methods it answers; and B's answer.
type Hello struct {
	// Node (each's): its node ID (docs/node.md "身份"). The other's app of it is renamed to it
	// where it is not yet (an app paired before 0.2.126, by an ID of its own: Peer.Greeted,
	// Remote.OnHello).
	Node    string   `json:"node,omitempty"`
	Methods []string `json:"methods"`
	// Takes (B's): what B takes of A beyond the calls: TakesIr, TakesLinks.
	Takes []string `json:"takes,omitempty"`
	// Name (B's): B's own name, which it writes its places with (<computer>@<it>): A reads a
	// place in a turn B called by it.
	Name string `json:"name,omitempty"`
	// Gives (A's): what A sends B beyond the calls, where B takes it: TakesIr (an agent's ir in a
	// turn B called goes to B); and what it answers: GivesChannelUsage.
	Gives []string `json:"gives,omitempty"`
	// OwnIDs (A's): Open answers the ID the session has at A, never one B named it by before
	// 0.2.108 (A up to 0.2.120 took that one for its own on every call, Alias). B renames its
	// records of such a one to A's (server openPending). Delete once every Iridium is past
	// 0.2.121.
	OwnIDs bool `json:"own_ids,omitempty"`
	// Wire (each's): the version of what the connection carries (WireNow); one older is refused.
	Wire int `json:"wire,omitempty"`
	// Version (each's): its release (internal/version), shown with its app at the other's (a
	// Link's page, docs/link.md) and followed there where asked (同步更新); never checked.
	Version string `json:"version,omitempty"`
}

// WireNow is the version of what a connection carries: 1, the Iridium's words of a call's input
// as the call's fields (session.Call's Kind, Events), never written in its text.
const WireNow = 1

// HelloWait is how long A waits for B's hello once connected.
var HelloWait = 30 * time.Second

// ErrPeerOld: the other Iridium is older than this one: its hello says no version of what the
// connection carries (Wire), or an older one. It is refused as it connects, never served by
// halves; said with both versions (greeting), never with a release's, which may not be one.
var ErrPeerOld = fault.New(fault.PeerOld, "the other Iridium is older than this one: upgrade it to link with this one")

// ErrHereOld: this Iridium is older than the other one, which refused it as ErrPeerOld (its
// connection closed, the reason saying so: WS.Read).
var ErrHereOld = fault.New(fault.HereOld, "this Iridium is older than the other one: upgrade it to link with that one")

// ErrRenamed: the other Iridium's app here was renamed to its node ID as it said it (Hello.Node):
// the connection ends, and is made again by that ID.
var ErrRenamed = errors.New("the other Iridium's app here renamed to its node ID: connecting again") // internal: it connects again

// greeting is what hello, the other's, says of it: ErrPeerOld where it is of an older Iridium
// (Wire; one of WireNow has all the rest: its node ID, what it gives or takes).
func greeting(h *Hello) error {
	switch {
	case h == nil:
		return ErrPeerOld
	case h.Wire < WireNow:
		return fmt.Errorf("%w (its connection's version %d, this one's %d)", ErrPeerOld, h.Wire, WireNow)
	}
	return nil
}

// refuse ends c, an Iridium too old (ErrPeerOld) or one renamed here (ErrRenamed), saying why
// where c can (a WebSocket's close reason, which that Iridium logs): err.
func refuse(c Conn, err error) error {
	if r, ok := c.(interface{ Refuse(reason string) }); ok {
		r.Refuse(err.Error())
	}
	return err
}

// TakesIr: B takes the ir of an agent A runs for it in a turn B called (route.Call.Ir), sent
// on by A with A's TOKEN for B and the session B's (docs/route.md "接缝").
const TakesIr = "ir"

// GivesChannelUsage: A answers PeerUsage by B's channels (UsageAsk.Channel, By channel): the
// turns B called in each, as A keeps them (#1255). One that does not would answer all of B's.
const GivesChannelUsage = "channelusage"

// GivesHTTPFiles: A serves cross-Link file operations over HTTP /v1/internal/files* authorized
// live by A's own machine access rules (Server.uses).
const GivesHTTPFiles = "httpfiles"

// TakesLinks: B makes the file links of an agent A runs for it in a turn B called (POST
// internal/links with the ref of A's link), reading the file from A by FileRead: the channel's
// Iridium resolves them (docs/link.md "文件链接").
const TakesLinks = "links"

// GivesAgentID: this node writes and reads agent IDs as <running-node>/agent:<session>
// across channels, members, and cards (announced in both Hello.Gives and Hello.Takes).
const GivesAgentID = "agent-id"

// GivesOwnership: this node tracks and syncs running-node agent ownership
// records (internal/ownership). sessions transports payloads opaquely.
const GivesOwnership = "ownership"

// Err is a call's error, by kind, that B makes its own of again (the same status on its pages as
// for a session of its own).
type Err struct {
	Code string `json:"code"`
	Text string `json:"text"`
	// Fault: its registered cause (fault.Kind.Code), finer than Code; none from an older Iridium.
	Fault string `json:"fault,omitempty"`
}

const (
	codeNotFound  = "not_found"
	codeNotLive   = "not_live"
	codeNoBlock   = "no_block"
	codeBad       = "bad_request"
	codeDenied    = "forbidden"
	codeTimeout   = "timeout"
	codeNoFile    = "no_file"
	codeOutside   = "outside"
	codeNotFile   = "not_file"
	codeNoRun     = "no_run"
	codeNoShell   = "no_shell"
	codeTooLarge  = "too_large"
	codeExists    = "exists"
	codeOther     = "error"
	codeNickTaken = "nick_taken"
	codeNoDefault = "no_default_model"
)

func errOf(err error) *Err {
	code := codeOther
	switch {
	case errors.Is(err, agent.ErrNoDefaultModel):
		code = codeNoDefault
	case errors.Is(err, namepool.ErrNickTaken):
		code = codeNickTaken
	case errors.Is(err, session.ErrNotFound):
		code = codeNotFound
	case errors.Is(err, session.ErrNoRun):
		code = codeNoRun
	case errors.Is(err, session.ErrNoShell):
		code = codeNoShell
	case errors.Is(err, transcript.ErrNoBlock):
		code = codeNoBlock
	case errors.Is(err, files.ErrNoRef), errors.Is(err, os.ErrNotExist):
		code = codeNoFile
	case errors.Is(err, files.ErrNotFile):
		code = codeNotFile
	case errors.Is(err, files.ErrTooLarge):
		code = codeTooLarge
	case errors.Is(err, fs.ErrExist), errors.Is(err, files.ErrExists):
		code = codeExists
	case errors.Is(err, pathsafe.ErrDenied), errors.Is(err, pathsafe.ErrOutside):
		code = codeOutside
	case errors.Is(err, session.ErrNotLive), errors.Is(err, session.ErrElsewhere), errors.Is(err, session.ErrOtherComputer), errors.Is(err, session.ErrSubagent):
		code = codeNotLive
	case errors.Is(err, context.DeadlineExceeded):
		code = codeTimeout
	case access.IsDenied(err):
		code = codeDenied
	case errors.Is(err, session.ErrBadRequest):
		code = codeBad
	}
	e := &Err{Code: code, Text: err.Error()}
	if k := fault.Of(err); k != nil {
		e.Fault = k.Code
	}
	return e
}

// err is e as an error of this Iridium's own: what Code stands for (errors.Is), and its cause.
func (e *Err) err() error {
	err := e.base()
	if k := fault.Find(e.Fault); k != nil && !k.Is(fault.Of(err)) {
		return fault.As(k, err)
	}
	return err
}

func (e *Err) base() error {
	switch e.Code {
	case codeNoDefault:
		return agent.ErrNoDefaultModel
	case codeNickTaken:
		if e.Text != "" {
			return fault.Under(namepool.ErrNickTaken, fault.NickTaken, e.Text)
		}
		return namepool.ErrNickTaken
	case codeNotFound:
		return fmt.Errorf("%w (%s)", session.ErrNotFound, e.Text)
	case codeNoBlock:
		return fmt.Errorf("%w (%s)", transcript.ErrNoBlock, e.Text)
	case codeNoFile:
		return fmt.Errorf("%w (%s)", files.ErrNoRef, e.Text)
	case codeOutside:
		return fmt.Errorf("%w (%s)", pathsafe.ErrDenied, e.Text)
	case codeNotFile:
		return fmt.Errorf("%w (%s)", files.ErrNotFile, e.Text)
	case codeNoRun:
		return fmt.Errorf("%w (%s)", session.ErrNoRun, e.Text)
	case codeNoShell:
		return fmt.Errorf("%w (%s)", session.ErrNoShell, e.Text)
	case codeTooLarge:
		return fmt.Errorf("%w (%s)", files.ErrTooLarge, e.Text)
	case codeExists:
		return fmt.Errorf("%w (%s)", fs.ErrExist, e.Text)
	case codeNotLive:
		return fmt.Errorf("%w (%s)", session.ErrNotLive, e.Text)
	case codeTimeout:
		return fmt.Errorf("%w (%s)", context.DeadlineExceeded, e.Text)
	case codeDenied:
		return access.Told(e.Text)
	case codeBad:
		return fmt.Errorf("%w: %s", session.ErrBadRequest, e.Text)
	}
	return errors.New(e.Text)
}

var (
	// ErrOffline: the Iridium the session runs at is not connected.
	ErrOffline = fault.Under(session.ErrNotLive, fault.NodeOffline, "the session's agent is not running: the Iridium it runs at is not connected")
	// ErrSessionsDown: an ErrOffline whose link is up (Remote.Linked): the sessions connection alone
	// is down, slow or connecting again.
	ErrSessionsDown = fault.Under(ErrOffline, fault.NodeSessionsDown, "the session's agent is not reached: the Iridium it runs at is linked, its sessions connection down")
	// ErrOlder: it is, but answers no such call (an older version).
	ErrOlder = fault.Under(session.ErrNotLive, fault.PeerOld, "the session's agent is not running: the Iridium it runs at is of an older version")
	// ErrUnanswered: writing the call to the peer began or succeeded, then no answer came before
	// the context or connection ended; the peer may still accept and run it.
	ErrUnanswered = fault.New(fault.NodeUnanswered, "the call went out, with no answer before it ended")
)

// Conn is the connection's end: messages read one at a time, written from any goroutine. Ping
// is answered (nil) once the other end has pong'd, while a Read is going on.
type Conn interface {
	Read(ctx context.Context) (Msg, error)
	Write(ctx context.Context, m Msg) error
	Ping(ctx context.Context) error
}

// WS carries JSON messages, optionally with a separate byte argument or result.
type WS struct {
	C       *websocket.Conn
	bulk    chan struct{} // serializes binary transfers, never ordinary messages
	pending *Msg          // only the reader accesses pending
}

// Refuse closes the connection, saying why (at most 123 bytes, as a close reason may be).
func (w *WS) Refuse(reason string) {
	if len(reason) > 123 {
		reason = reason[:123]
	}
	_ = w.C.Close(websocket.StatusPolicyViolation, reason)
}

func (w *WS) Read(ctx context.Context) (Msg, error) {
	for {
		var m Msg
		kind, b, err := w.C.Read(ctx)
		if ce := (websocket.CloseError{}); errors.As(err, &ce) && ce.Code == websocket.StatusPolicyViolation && strings.Contains(ce.Reason, ErrPeerOld.Error()) {
			return m, fmt.Errorf("%w (%s)", ErrHereOld, ce.Reason)
		}
		if err != nil {
			return m, err
		}
		if kind == websocket.MessageText {
			return m, json.Unmarshal(b, &m)
		}
		if w.bulk == nil {
			return Msg{}, errors.New("sessions: unexpected binary message")
		}
		if err := w.receivePart(b); err != nil {
			return Msg{}, err
		}
		if len(w.pending.part.data) == cap(w.pending.part.data) {
			m := *w.pending
			w.pending = nil
			return m, nil
		}
	}
}

func (w *WS) Ping(ctx context.Context) error { return w.C.Ping(ctx) }

// frame is the most of a message written as one websocket frame: a ping, or the pong of one,
// goes out between two, where websocket gives its write 5 s (a FileRead piece, 4 MB, is one
// message).
const frame = 32 << 10

// Write sends m. Once it has begun it goes out whole, whatever becomes of ctx: a message cut short
// ends the connection, and with it all that others do over it.
func (w *WS) Write(ctx context.Context, m Msg) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if m.part != nil && len(m.part.data) > 0 {
		return w.writePart(ctx, b, m.part)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// websocket.Conn serializes writers with the call's context.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	mw, err := w.C.Writer(ctx, websocket.MessageText)
	if err != nil {
		return err
	}
	for len(b) > 0 && err == nil {
		n := min(frame, len(b))
		_, err = mw.Write(b[:n])
		b = b[n:]
	}
	if err == nil {
		err = mw.Close()
	}
	if err != nil {
		w.C.CloseNow() // a message cut short: nothing after it can be read
	}
	return err
}
