// Package satori is Satori with ir (docs/satori.md): apps talk to Iridium
// in the Satori protocol. An app (platform: its ID) speaks as one of its logins (user.id) to the
// sessions (channels), grouped by the web's folder groups (guilds). HTTP POST /v1/{resource}.{method}
// forwards to Iridium's own logic through Backend; the WebSocket /v1/events carries what the
// sessions say as events, kept in memory 24 hours for a resume by sn.
package satori

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Request headers naming the login a request speaks as.
const (
	HeaderPlatform = "Satori-Platform"
	HeaderUser     = "Satori-User-ID"
)

// MaxBody limits the request before a Link expands card portraits.
const MaxBody = 1 << 20

// MaxCardBody bounds a Link transfer after card IDs expand into inline portraits.
const MaxCardBody = 16 << 20

// PortraitBytes counts only the images a Link may add to an invitation.
// All other bytes, including glyphs, still count towards MaxBody.
func PortraitBytes(avatar, templateAvatar string) int {
	var n int
	for _, image := range []string{avatar, templateAvatar} {
		if strings.HasPrefix(image, "data:image/") {
			n += len(image)
		}
	}
	return n
}

type cardBodyKey struct{}

// ReadCardBody reads a linked message.create or channel.create once. The
// server entry needs the sender and the service needs the same checked body.
func ReadCardBody(w http.ResponseWriter, r *http.Request, method string) (*http.Request, []byte, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxCardBody))
	if err != nil {
		return r, nil, err
	}
	if len(body) > MaxBody {
		type portraits struct {
			Avatar         string `json:"avatar"`
			TemplateAvatar string `json:"templateAvatar"`
		}
		var req struct {
			Data struct {
				portraits
				Members struct {
					Agents []portraits `json:"agents"`
				} `json:"members"`
			} `json:"_data"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			return r, nil, err
		}
		size := len(body)
		if method == "channel.create" {
			size -= PortraitBytes(req.Data.Avatar, req.Data.TemplateAvatar)
		}
		for _, a := range req.Data.Members.Agents {
			size -= PortraitBytes(a.Avatar, a.TemplateAvatar)
		}
		if size > MaxBody {
			return r, nil, &http.MaxBytesError{Limit: MaxBody}
		}
	}
	return r.WithContext(context.WithValue(r.Context(), cardBodyKey{}, body)), body, nil
}

// Adapter is login.adapter.
const Adapter = "iridium"

// Features are login.features: the APIs served.
var Features = []string{"message.create", "message.get", "message.list", "message.update", "message.delete", "channel.get", "channel.list", "channel.create", "channel.update", "channel.delete",
	"guild.get", "guild.list", "guild.member.get", "guild.member.list", "login.get", "user.get", "upload.create",
	"reaction.create", "reaction.delete", "reaction.clear", "reaction.list"}

// Caller is who a request comes from: an app (by its TOKEN) and, past the headers, its login.
type Caller struct {
	App, AppName     string
	Login, LoginName string
	// Only: the connection is this login's alone (a person's browser, the host's page): its
	// event stream carries this login's events only.
	Only bool
	// Direct: the caller came over the socket or as a session (irCaller): its speaker is Login,
	// without Satori-Platform or Satori-User-ID headers.
	Direct bool
	// Self: the backend's own caller the request came as, when it knows more than the above (the
	// host's ir on the socket, an agent's ir); opaque here.
	Self any
	// AgentSession: when an agent's ir made this call, its session ID (for audit attribution on
	// delegated approval answers).
	AgentSession string
}

// LoginInfo is an approved login of an app: its name and face (a data: URL; "" none).
type LoginInfo struct {
	ID, Name, Avatar string
}

// SendResult is what a message sent did (message.create's _data): its input's
// id, whether it waits in the queue, and the session it went to (another one after /clear).
type SendResult = api.SendReply

// SendOpts are what Iridium's own extension of message.create (its "_data") may add: attachments
// by ref, the words as plain text (Text, in place of content, escaped here), and files by their
// path at the host (Paths, the backend's to take or refuse: ir on the socket).
type SendOpts struct {
	Attachments []string `json:"attachments,omitempty"`
	Caller      string   `json:"caller,omitempty"`
	Text        *string  `json:"text,omitempty"`
	Paths       []string `json:"paths,omitempty"`
	// ID: the input id the sender chose (api.Send's), for a send it may try again.
	ID string `json:"id,omitempty"`
	// Quote: the message it answers, from its <quote id="…"/> (api.Send's).
	Quote int64 `json:"-"`
	// Choice: the message whose quick-action <button> was clicked, from <choice of="…"/> or _data.choice.
	Choice int64 `json:"choice,omitempty"`
	// Members: who to bring into the channel before the words are said there (kumo, 2026-12-07:
	// the empty channel's cards, invited with the words sent): channel.create's own _data.members,
	// its agents each joining as POST …/members has them, each told as guild-member-added; then
	// the words, calling them.
	Members *api.ChannelSetup `json:"members,omitempty"`
	// Seen: another Iridium's agent's words (docs/link.md "重新设计"): the newest message of the
	// channel it has read there, which it is held to (docs/channels.md "发送检查").
	Seen int64 `json:"seen,omitempty"`
}

// Resolver is a Backend that takes a session's id as a caller may write it: whole or the start
// of one (docs/api.md "会话 ID"). Without it ids are taken as they are.
type Resolver interface {
	Resolve(ctx context.Context, c Caller, id string) (string, error)
}

// AskSeer is a Backend that lets c answer session's asks where it does not see the session
// itself: in a channel the session's agent is in, which c sees and may act in (docs/channels.md
// "提问").
type AskSeer interface {
	SeesAsk(c Caller, session string) bool
}

// Identity is who calls: the apps, their logins and TOKENs, the people (docs/route.md "接缝").
type Identity interface {
	// Who is the app a request comes with (its TOKEN, through the gate) and the login it named, if
	// approved (Satori-User-ID, checked before); ok false: not an app's TOKEN.
	Who(r *http.Request) (c Caller, ok bool)
	// AppByToken is the app whose TOKEN tok is (IDENTIFY's token).
	AppByToken(r *http.Request, tok string) (c Caller, ok bool)
	// Logins are app's approved logins, oldest first.
	Logins(app string) []LoginInfo
	// LoginsIn are those of them among channel ch's people.
	LoginsIn(app, ch string) []LoginInfo
	// Track ends a connection of app (closeFn) when the app is removed or its TOKEN replaced.
	Track(r *http.Request, app string, closeFn func()) (untrack func())
	// User is someone by ID: an app, a person, the host.
	User(id string) (User, bool)
	// Node is this Iridium's node ID (docs/node.md "身份"): the app of its people.
	Node() string
}

// Channels are the channels as Satori acts on them (docs/route.md "接缝"): what is posted in one
// goes to internal/relay, which wakes whom it calls; what is said there Satori reads from the
// channels' log (Service.Channels) and tells out as it is written.
type Channels interface {
	// Post says text with attachments (file refs of the channel) in channel ch as c. A person's
	// command to a session (/clear, the agent's own) is the one post that names a session, in no
	// channel.
	Post(ctx context.Context, c Caller, ch, text string, refs []string, o SendOpts) (SendResult, error)
	// Create makes channel req as c (channel.create): its id.
	Create(ctx context.Context, c Caller, req api.NewSession) (string, error)
	// Patch changes channel ch as c may (a rename, archiving it, its place in the list).
	Patch(ctx context.Context, c Caller, ch string, p api.SessionPatch) error
	// Upload stores a file for channel ch: its ref; File is the path of file ref of ch, if c may
	// take it.
	Upload(c Caller, ch, name string, size int64, body io.Reader) (string, error)
	File(c Caller, ch, ref string) (string, error)
	// EditGiven changes message seq of channel ch (its words were old) where it waits in the
	// queues of the agents it was given to, each under an input of its own; nil takes it back.
	// How many queues had it.
	EditGiven(c Caller, ch string, seq int64, old string, text *string) (int, error)
	// Unqueue takes back input, a command said in channel ch to one of its agents ("@nick
	// /compact": no message of the channel), while it waits in that agent's queue: false where
	// none of ch's agents has it waiting.
	Unqueue(c Caller, ch, input string) (bool, error)
	// Settled waits, at most for wait, till what the agents said before it is written in the
	// channels (internal/relay): message.list and message.get read it whole.
	Settled(wait time.Duration)
}

// Records are the sessions as Satori reads them: an agent's record (internal/block.list,
// block.get, block.outline), its asks and keys, its queue; an agent as a user. The list's rows
// are read here too, the channels' among them (api.Session.Channel): a channel's method takes only
// those (Service.channel).
type Records interface {
	// Sessions lists the rows; Session is one (an error Fault calls not there, if not).
	Sessions(ctx context.Context, c Caller) ([]api.Session, error)
	Session(id string) (*api.SessionState, error)
	// Sees: c may see row id. What it may not see is not there for it. SeesListed is Sees of a
	// row of the list, by its row: a list asks it of every row, and Sees makes each one's whole
	// state for it (otae, 2026-11-25: a page of the list in 10 s).
	Sees(c Caller, id string) bool
	SeesListed(c Caller, ss api.Session) bool
	// Guest: c is a guest login (访客): the work it reads says the agent thinks, not what.
	Guest(c Caller) bool
	// Messages is a page of session id's record (Manager.Messages), its blocks' files named; Full
	// the whole text of the block at at.
	Messages(id string, before, after int64, view api.RecordView) (api.MessagePage, error)
	Full(id, at string) (string, error)
	// Answer answers an ask's card as c.
	Answer(ctx context.Context, c Caller, a api.CardAnswer) error
	// Press gives button id, attached to session sid's page from source from, pressed by c, back
	// to where it came from; app: an app's, for its interaction/button.
	Press(ctx context.Context, c Caller, sid, from, id string) (app string, err error)
}

// Backend is what the protocol needs of Iridium; the server implements it. Errors go out as
// Fault says.
type Backend interface {
	Identity
	Channels
	Records

	// Workspaces are the web's folder groups.
	Workspaces() ([]api.Workspace, error)
	// SeesGuild: c may see folder group w (its scope has the folder, or leads there).
	SeesGuild(c Caller, w api.Workspace) bool
	// Watch follows keys and their replacements on an event stream (Iridium's own, op STATE): what the
	// pages show beyond chat (the session list, a session's whole state, drafts), till ctx ends.
	Watch(ctx context.Context, r *http.Request, c Caller, changes <-chan Watch, emit func(kind string, data []byte) error) error
	// Marks are the folders marked by hand; MarkFolder marks the folder of path (as grouped) as c.
	Marks() []api.FolderMark
	MarkFolder(c Caller, path string, p api.FolderPatch) error
	// ServeFile serves the file at path.
	ServeFile(w http.ResponseWriter, r *http.Request, path string)
	// Mask masks the credentials' values in text.
	Mask(text string) string
	// LinkFiles is the files text links (ir:<id>) that are still given.
	LinkFiles(text string) []api.FileRef
	// LinkKinds is what the files text links are, by their names, still given or not.
	LinkKinds(text string) []api.FileKind
	// Fault is how an error from the above goes out: its status and code.
	Fault(err error) *fault.Kind
	// Tell is err, of c's call of method, as it goes out: a refusal told for c (why, and who
	// can grant it); another error as it is.
	Tell(c Caller, method string, err error) error
}

// Keep is how long events wait in the outbox for a resume; KeepMax how many at most.
var (
	Keep    = 24 * time.Hour
	KeepMax = 10000
)

// Restrictor is a Backend that keeps some callers from some people, and some channels from what
// an agent in them does elsewhere (docs/access.md "成员").
type Restrictor interface {
	// SeesUser: c may know of user id (a login's, an app's, the host's, "agent:<session>").
	SeesUser(c Caller, id string) bool
	// TellIn: an ask or error of session's agent is told in channel ch, one it is in.
	TellIn(session, ch string) bool
}

// seesUser is Restrictor's SeesUser, true for a Backend that is none.
func (s *Service) seesUser(c Caller, id string) bool {
	r, ok := s.b.(Restrictor)
	return !ok || r.SeesUser(c, id)
}

// RecordGuard is a Backend that keeps some records from some callers: an agent's ir does not
// read the record of another agent it shares a channel with (docs/channels.md "读别的 agent 的记录").
type RecordGuard interface {
	MayReadRecord(c Caller, session string) bool
}

// Service serves /v1/ and tells what is written in the channels as events.
type Service struct {
	names namedCache // Named, a moment kept (mentions.go)
	b     Backend
	logf  func(string, ...any)
	out   *outbox

	ch  channels
	gs  guilds
	log *channel.Service // what was said in the channels (Channels)
	// sorting: one page of the channels' messages is put in the index at a time (kinds.go).
	sorting sync.Mutex

	mu    sync.Mutex
	picks map[string]map[int][]string // an ask's card: the options pressed so far, by group
	words map[string]map[int]string   // an ask's card: own words so far, by group
}

// Happened writes an event into channel ch (kind event: docs/channels.md "事件"), done by by (a
// member: a login's user, "<node>/agent:<session>", "<node>/script:<name>"; ID "" none: a timer, Iridium on
// its own), text its words for one that reads words alone, and tells those who see it (_data.kind
// "event", the user its doer); an app not Iridium's own is told a member's change in its place
// (memberEvent). ev: what it tells of, for a page to say in its own words (_data.event).
func (s *Service) Happened(ch string, by User, text, origin string, ev *channel.Event) int64 {
	m, isNew, err := s.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: by.ID, Name: by.Name, Kind: channel.KindEvent, Text: text, Origin: origin}, D: channel.Data{Event: ev}})
	if err != nil || !isNew {
		return 0
	}
	s.tell(m, channel.KindEvent, origin)
	s.memberEvent(m)
	return m.Seq
}

// Channels gives the service the channels' log: what message.list reads and the events are of.
func (s *Service) Channels(l *channel.Service) { s.log = l }

// New starts the service.
func New(b Backend, logf func(string, ...any)) *Service {
	if logf == nil {
		logf = log.Printf
	}
	return &Service{b: b, logf: logf, out: newOutbox(logf), picks: map[string]map[int][]string{}, words: map[string]map[int]string{}}
}

// Close stops the service: nothing reads its Keeper any more.
func (s *Service) Close() {
	s.out.closed.Store(true)
	s.out.mu.Lock()
	loaded := s.out.loaded
	s.out.mu.Unlock()
	if loaded != nil {
		<-loaded
	}
}

// Error is a refusal: its status, code and why.
type Error struct {
	Status        int
	Code, Message string
}

func (e *Error) Error() string { return e.Message }

// Fault: its cause as registered; one another Iridium sent that is not, by its status.
func (e *Error) Fault() *fault.Kind {
	if k := fault.Find(e.Code); k != nil {
		return k.At(e.Status)
	}
	return fault.OfStatus(e.Status)
}

func refuse(k *fault.Kind, msg string) error {
	return &Error{Status: k.Status, Code: k.Code, Message: msg}
}

func bad(msg string) error { return refuse(fault.BadRequest, msg) }

// ErrNoSession is a channel not there (or not to be seen).
var errNoSession = refuse(fault.NoSuchSession, "no such session")

type errorBody struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Service) fail(w http.ResponseWriter, err error) {
	var e *Error
	if !errors.As(err, &e) {
		k := s.b.Fault(err)
		e = &Error{Status: k.Status, Code: k.Code, Message: err.Error()}
		if k.Is(fault.Internal) {
			s.logf("satori: %v", err)
		}
	}
	if e.Status == http.StatusServiceUnavailable && e.Code == "node_updating" {
		w.Header().Set("Retry-After", "1")
	}
	reply(w, e.Status, errorBody{Code: e.Code, Message: e.Message})
}

type method func(s *Service, ctx context.Context, c Caller, body []byte) (any, error)

var methods = map[string]method{
	"message.create":    (*Service).messageCreate,
	"message.get":       (*Service).messageGet,
	"message.list":      (*Service).messageList,
	"message.update":    (*Service).messageUpdate,
	"message.delete":    (*Service).messageDelete,
	"channel.get":       (*Service).channelGet,
	"channel.list":      (*Service).channelList,
	"channel.create":    (*Service).channelCreate,
	"channel.update":    (*Service).channelUpdate,
	"channel.delete":    (*Service).channelDelete,
	"guild.get":         (*Service).guildGet,
	"guild.list":        (*Service).guildList,
	"guild.member.get":  (*Service).guildMemberGet,
	"guild.member.list": (*Service).guildMemberList,
	"login.get":         (*Service).loginGet,
	"user.get":          (*Service).userGet,
	"upload.create":     nil, // multipart: served on its own
	"reaction.create":   (*Service).reactionCreate,
	"reaction.delete":   (*Service).reactionDelete,
	"reaction.clear":    (*Service).reactionClear,
	"reaction.list":     (*Service).reactionList,
}

// ServeHTTP serves /v1/: the API, the event stream, meta, the proxy and the internal routes.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	switch {
	case path == "events":
		s.serveEvents(w, r)
		return
	case strings.HasPrefix(path, "proxy/"):
		// Escaped: a session or ref of another Iridium's is "<node>%2F<id>" in it (nodefiles.go).
		s.serveProxy(w, r, strings.TrimPrefix(r.URL.EscapedPath(), "/v1/proxy/"))
		return
	case path == "meta":
		if r.Method != http.MethodPost {
			s.fail(w, refuse(fault.Method, "use POST"))
			return
		}
		c, ok := s.b.Who(r)
		if !ok {
			s.fail(w, notApp)
			return
		}
		ls := s.logins(c.App, nil)
		if c.Only {
			ls = slices.DeleteFunc(ls, func(l Login) bool {
				return l.User == nil || l.User.ID != c.Login && l.User.ID != s.loginID(c.App, c.Login)
			})
			// One no app here lists: an agent's ir in a turn of a linked Iridium's person (that
			// Iridium's app, the person's login there), who speaks as it all the same (speaker).
			if len(ls) == 0 && c.Login != "" {
				ls = []Login{s.loginOf(c.App, LoginInfo{ID: c.Login, Name: cmp.Or(c.LoginName, c.Login)}, 1, true)}
			}
		}
		reply(w, http.StatusOK, Meta{Logins: ls, ProxyURLs: []string{}})
		return
	case strings.HasPrefix(path, "internal/"):
		s.serveInternal(w, r, strings.TrimPrefix(path, "internal/"))
		return
	}
	m, known := methods[path]
	if !known {
		s.fail(w, refuse(fault.NoSuchAPI, "no API "+path))
		return
	}
	if r.Method != http.MethodPost {
		s.fail(w, refuse(fault.Method, "use POST"))
		return
	}
	c, err := s.speaker(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	// A refusal told for c (Backend.Tell).
	fail := func(err error) { s.fail(w, s.b.Tell(c, path, err)) }
	if path == "upload.create" {
		out, err := s.uploadCreate(r, c)
		if err != nil {
			fail(err)
			return
		}
		reply(w, http.StatusOK, out)
		return
	}
	body, checked := r.Context().Value(cardBodyKey{}).([]byte)
	if !checked {
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
		if err != nil {
			s.fail(w, bad("the body: "+err.Error()))
			return
		}
	}
	// The ids it names, written whole (or the call refused: 422 bad_id).
	if body, err = s.inputIDs(path, body); err != nil {
		fail(err)
		return
	}
	// Another Iridium's channel or group: asked there.
	if raw, done, err := s.forward(r.Context(), c, path, body); done {
		if err != nil {
			fail(err)
			return
		}
		reply(w, http.StatusOK, raw)
		return
	}
	out, err := m(s, r.Context(), c, body)
	if err != nil {
		fail(err)
		return
	}
	reply(w, http.StatusOK, out)
}

var notApp = refuse(fault.NoLogin, "an app's TOKEN, or a person's login")

// speaker is the login a request speaks as: Satori-Platform the app's ID, Satori-User-ID its login.
// A Bot's TOKEN alone says both: its headers may be left out, and name no other.
func (s *Service) speaker(r *http.Request) (Caller, error) {
	c, ok := s.b.Who(r)
	if !ok {
		return c, notApp
	}
	if !c.Direct {
		bot := ident.IsBotLogin(c.App)
		if p := r.Header.Get(HeaderPlatform); !samePlatform(p, c.App) && (!bot || p != "") {
			return c, refuse(fault.LoginMismatch, fmt.Sprintf("%s is %s or this app's ID (%s)", HeaderPlatform, Platform, c.App))
		}
		if u := r.Header.Get(HeaderUser); u != c.Login && (!bot || u != "" && u != s.loginID(c.App, c.Login)) {
			return c, refuse(fault.LoginMismatch, HeaderUser+" names the login")
		}
	}
	if c.Login == "" {
		return c, refuse(fault.LoginMismatch, HeaderUser+" names the login")
	}
	if c.LoginName == "" {
		c.LoginName = c.Login
		for _, l := range s.b.Logins(c.App) {
			if l.ID == c.Login {
				c.LoginName = l.Name
			}
		}
	}
	return c, nil
}

// Num is a count a request gives as a JSON number or as a string of one: `ir api`'s k=v sends
// every value as a string (message.list limit=20, otae, 2026-11-30: refused as not an int).
type Num int

func (n *Num) UnmarshalJSON(b []byte) error {
	v := strings.TrimSpace(string(b))
	if v == "null" {
		return nil
	}
	if strings.HasPrefix(v, `"`) {
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		if v = strings.TrimSpace(v); v == "" {
			*n = 0
			return nil
		}
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return fmt.Errorf("not a whole number: %s", b)
	}
	*n = Num(i)
	return nil
}

// Token is a page's token (next): a string, or a number given as JSON's (next:=12).
type Token string

func (t *Token) UnmarshalJSON(b []byte) error {
	v := strings.TrimSpace(string(b))
	switch {
	case v == "null":
		return nil
	case strings.HasPrefix(v, `"`):
		return json.Unmarshal(b, (*string)(t))
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return fmt.Errorf("not a token: %s", b)
	}
	*t = Token(n.String())
	return nil
}

func decode(body []byte, v any) error {
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, v); err != nil {
		return bad("the body: " + err.Error())
	}
	return nil
}

// Satori permits unrelated extensions. Refuse obsolete card selections
// before either create method can start an agent without its instructions or face.
func decodeCreate(body []byte, v any) error {
	type card struct {
		Role  *json.RawMessage `json:"role"`
		Decor *json.RawMessage `json:"decor"`
	}
	var fields struct {
		Data struct {
			card
			Members struct {
				Agents []card `json:"agents"`
			} `json:"members"`
		} `json:"_data"`
	}
	if err := decode(body, &fields); err != nil {
		return err
	}
	retired := func(c card) bool { return c.Role != nil || c.Decor != nil }
	if retired(fields.Data.card) || slices.ContainsFunc(fields.Data.Members.Agents, retired) {
		return bad("role and decor are no longer supported. Upgrade the node or refresh the page, then choose a template or appearance again.")
	}
	return decode(body, v)
}

// logins are app's approved logins as Satori's Login, sn by place unless sns gives one.
func (s *Service) logins(app string, sns map[string]int64) []Login {
	out := []Login{}
	for i, l := range s.b.Logins(app) {
		sn := int64(i + 1)
		if v, ok := sns[l.ID]; ok {
			sn = v
		}
		out = append(out, s.loginOf(app, l, sn, true))
	}
	return out
}

// Platform is what every login says it is on (kumo, 2026-11-16: as QQ's say qq), not the app's
// ID; Satori-Platform may say either.
const Platform = "iridium"

// Peers is a Backend that knows which apps are other Iridiums (docs/link.md): each is told a
// channel's events once, as the app, and reads its own logins' ids whole.
type Peers interface {
	Peer(app string) bool
}

// PeerEvents describes a channel once to a peer, which authorizes its own logins.
type PeerEvents interface {
	PeerAudience(Caller, string) *Audience
}

// Users is a Backend that says who a user is that is no agent of this Iridium's (a Bot, another
// Iridium's person or agent among them): its name now, its face, a bot or not, and whose it is
// (_data: node, agent, runs). Not known: false, the user as kept.
type Users interface {
	UserOf(id string) (User, bool)
}

// own: c is one of Iridium's own: a page (the web layer), ir and an agent's ir (Self), another Iridium.
// It is told a channel's events as its messages (_data.kind "event"); another app (a Bot) never
// sees them, and is told a member's change as an internal event in their place (memberEvent).
func (s *Service) own(c Caller) bool {
	return s.person(c.App) || c.Self != nil || s.peer(c.App)
}

// samePlatform: what Satori-Platform says names app.
func samePlatform(p, app string) bool { return p == app || p == Platform }

// loginOf is login l of app as Satori says it. A Bot's name and face are Iridium's to say, as a
// platform's (kumo, 2026-12-02); its face, a data: URL, only where the login is told whole (READY,
// login.get, login-* events), not in each event.
//
// A Bot's id is its whole one, the same as in what it writes (docs/node.md "身份"); a person's,
// the login within its app, as its page names it.
func (s *Service) loginOf(app string, l LoginInfo, sn int64, full bool) Login {
	u := &User{ID: l.ID, Name: l.Name}
	if ident.IsBotLogin(app) {
		u.ID = s.loginID(app, l.ID)
	}
	if !s.person(app) {
		u.IsBot = true
		if full {
			u.Avatar = l.Avatar
		}
	}
	out := Login{SN: sn, Platform: Platform, User: u}
	if full {
		on := StatusOnline
		out.Status, out.Adapter, out.Features = &on, Adapter, slices.Clone(Features)
	}
	return out
}

func (s *Service) loginGet(_ context.Context, c Caller, _ []byte) (any, error) {
	sn := int64(1)
	for i, l := range s.b.Logins(c.App) {
		if l.ID == c.Login {
			sn = int64(i + 1)
		}
	}
	l := LoginInfo{ID: c.Login, Name: c.LoginName}
	for _, x := range s.b.Logins(c.App) {
		if x.ID == c.Login {
			l = x
		}
	}
	return s.loginOf(c.App, l, sn, true), nil
}

func (s *Service) userGet(_ context.Context, c Caller, body []byte) (any, error) {
	var req struct {
		UserID string `json:"user_id"`
	}
	if err := decode(body, &req); err != nil {
		return nil, err
	}
	if req.UserID == "" {
		return nil, bad("user_id")
	}
	if u, ok := agentUser(api.Agent(req.UserID)); ok {
		return u, nil
	}
	// An agent as a channel's member: its session, if c sees it.
	if id, ok := s.sessionOf(req.UserID); ok {
		if _, err := s.channel(c, id); err != nil && !s.seesUser(c, req.UserID) {
			return nil, refuse(fault.NoSuchUser, "no user "+req.UserID)
		}
		return *s.agentOf(id), nil
	}
	if !s.seesUser(c, req.UserID) {
		return nil, refuse(fault.NoSuchUser, "no user "+req.UserID)
	}
	for _, l := range s.b.Logins(c.App) {
		if l.ID == req.UserID || s.loginID(c.App, l.ID) == req.UserID {
			return User{ID: s.loginID(c.App, l.ID), Name: l.Name}, nil
		}
	}
	if u, ok := s.b.User(req.UserID); ok {
		return u, nil
	}
	return nil, refuse(fault.NoSuchUser, "no user "+req.UserID)
}
