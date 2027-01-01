package satori

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/store/storetest"
)

var errGone = errors.New("gone")

// fake is a Backend: apps by TOKEN (and by the X-App header, as the gate would), sessions with a
// transcript of one block a line (offsets 10 apart), pages of 3.
type fake struct {
	mu       sync.Mutex
	peers    map[string]bool      // apps that are other Iridiums (Peers)
	users    map[string]User      // who an app's login is (Users), by its id
	named    map[string][]Mention // the names words may call in a channel (Namer)
	tokens   map[string]string    // TOKEN: app
	logins   map[string][]LoginInfo
	sessions map[string]*api.SessionState
	blocks   map[string][]api.Block
	sent     []string
	answers  []api.CardAnswer
	presses  []string        // a button attached to a session's page: "<session> <from> <id>"
	hidden   map[string]bool // sessions no login sees
	created  []api.NewSession
	patches  []api.SessionPatch
	marks    map[string]api.FolderMark
	edits    []string        // "<channel> <seq> <text>", "-" for a drop (EditGiven)
	waiting  map[string]bool // "<channel> <seq>": still waiting in a queue
}

func newFake() *fake {
	return &fake{
		tokens:   map[string]string{"ir_good": "app1", "ir_other": "app2"},
		logins:   map[string][]LoginInfo{"app1": {{ID: "u1", Name: "Alice"}, {ID: "u2", Name: "Bob"}}},
		sessions: map[string]*api.SessionState{},
		blocks:   map[string][]api.Block{},
		hidden:   map[string]bool{},
	}
}

// addBlock writes b at the end of session id's record.
func (f *fake) addBlock(id string, b api.Block) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b.At = fmt.Sprintf("%d.0", len(f.blocks[id])*10)
	f.blocks[id] = append(f.blocks[id], b)
}

func (f *fake) addSession(id string, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[id] = &api.SessionState{Session: api.Session{ID: id, Agent: api.AgentClaude, Cwd: "/w/" + id, UpdatedAt: int64(len(f.sessions))}}
	for i := range n {
		kind := api.BlockKindUser
		if i%2 == 1 {
			kind = api.BlockKindAssistant
		}
		f.blocks[id] = append(f.blocks[id], api.Block{At: fmt.Sprintf("%d.0", i*10), Kind: kind, Text: fmt.Sprintf("m%d", i), Time: time.Now().UnixMilli()})
	}
}

// addChannel makes channel id, a row of the list that is no session (Channel).
func (f *fake) addChannel(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[id] = &api.SessionState{Session: api.Session{ID: id, Channel: true, Cwd: "/w/" + id, UpdatedAt: int64(len(f.sessions))}}
}

func (f *fake) Who(r *http.Request) (Caller, bool) {
	app := r.Header.Get("X-App")
	if app == "" {
		return Caller{}, false
	}
	c := Caller{App: app, AppName: app + "-name"}
	if l := r.Header.Get(HeaderUser); l != "" {
		for _, x := range f.Logins(app) {
			if x.ID == l {
				c.Login = l
			}
		}
	}
	return c, true
}

// Node: the tests' node (testNode).
func (f *fake) Node() string { return testNode }

// testNode is the node ID the tests' Iridium has.
const testNode = "n1"

func (f *fake) Peer(app string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.peers[app]
}

func (f *fake) UserOf(id string) (User, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[id]
	return u, ok
}

func (f *fake) Named(session string) []Mention {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.named[session]
}

func (f *fake) AppByToken(_ *http.Request, tok string) (Caller, bool) {
	app, ok := f.tokens[tok]
	return Caller{App: app}, ok
}

func (f *fake) Logins(app string) []LoginInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]LoginInfo(nil), f.logins[app]...)
}

func (f *fake) LoginsIn(app, _ string) []LoginInfo { return f.Logins(app) }

func (f *fake) Track(r *http.Request, app string, closeFn func()) func() { return func() {} }

func (f *fake) User(id string) (User, bool) {
	if id == "app2" {
		return User{ID: id, Name: "other"}, true
	}
	return User{}, false
}

func (f *fake) Sessions(context.Context, Caller) ([]api.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []api.Session
	for _, s := range f.sessions {
		out = append(out, s.Session)
	}
	return out, nil
}

func (f *fake) Session(id string) (*api.SessionState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[id]
	if !ok {
		return nil, session.ErrNotFound
	}
	c := *s
	return &c, nil
}

func (f *fake) SeesGuild(Caller, api.Workspace) bool { return true }

func (f *fake) Patch(_ context.Context, _ Caller, _ string, p api.SessionPatch) error {
	f.mu.Lock()
	f.patches = append(f.patches, p)
	f.mu.Unlock()
	return nil
}

func (f *fake) Marks() []api.FolderMark {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []api.FolderMark
	for _, m := range f.marks {
		out = append(out, m)
	}
	return out
}

func (f *fake) MarkFolder(_ Caller, path string, p api.FolderPatch) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.marks == nil {
		f.marks = map[string]api.FolderMark{}
	}
	m := f.marks[path]
	m.Path = path
	if p.Color != nil {
		m.Color = *p.Color
	}
	if p.Pinned != nil {
		m.Pinned = *p.Pinned
	}
	if p.Order != nil {
		m.Order = *p.Order
	}
	f.marks[path] = m
	return nil
}

// EditGiven changes message seq of channel ch where it waits (f.waiting: "<ch> <seq>"), as one
// queue had it.
func (f *fake) EditGiven(_ Caller, ch string, seq int64, _ string, text *string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.waiting[fmt.Sprint(ch, " ", seq)] {
		return 0, nil
	}
	t := "-"
	if text != nil {
		t = *text
	}
	f.edits = append(f.edits, fmt.Sprint(ch, " ", seq, " ", t))
	return 1, nil
}

// Unqueue takes back command input of channel ch where it waits (f.waiting: "<ch> <input>").
func (f *fake) Unqueue(_ Caller, ch, input string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.waiting[ch+" "+input] {
		return false, nil
	}
	delete(f.waiting, ch+" "+input)
	f.edits = append(f.edits, ch+" "+input+" -")
	return true, nil
}

func (f *fake) Settled(time.Duration) {}

// Create starts session "new<n>" in req.Cwd, its launcher req.Caller.
func (f *fake) Create(_ context.Context, _ Caller, req api.NewSession) (string, error) {
	f.mu.Lock()
	f.created = append(f.created, req)
	id := fmt.Sprintf("new%d", len(f.created))
	f.mu.Unlock()
	f.addSession(id, 0)
	f.mu.Lock()
	ss := f.sessions[id]
	ss.Cwd, ss.Launcher, ss.Workspace = req.Cwd, req.Caller, req.Workspace
	f.mu.Unlock()
	return id, nil
}

func (f *fake) Workspaces() ([]api.Workspace, error) {
	return []api.Workspace{{ID: 7, Name: "proj", Path: "/w"}}, nil
}

func (f *fake) Sees(c Caller, id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.hidden[id]
}

func (f *fake) SeesListed(c Caller, ss api.Session) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.hidden[ss.ID]
}

func (f *fake) Guest(c Caller) bool { return c.Login == "u2" } // Bob, a guest

func (f *fake) Messages(id string, before, after int64, view api.RecordView) (api.MessagePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	bs := f.blocks[id]
	size := int64(len(bs) * 10)
	if after >= 0 {
		lo := min(int(after+9)/10, len(bs))
		hi := min(lo+3, len(bs))
		end := size
		if hi < len(bs) {
			end = int64(hi * 10)
		}
		return api.MessagePage{Blocks: append([]api.Block{}, bs[lo:hi]...), Start: after, End: end, More: lo > 0}, nil
	}
	hi := len(bs)
	if before >= 0 {
		hi = min(int(before+9)/10, len(bs))
	}
	lo := max(hi-3, 0)
	return api.MessagePage{Blocks: append([]api.Block{}, bs[lo:hi]...), Start: int64(lo * 10), End: int64(hi * 10), More: lo > 0}, nil
}

func (f *fake) Full(id, at string) (string, error) { return "", errGone }

func (f *fake) Watch(ctx context.Context, _ *http.Request, _ Caller, changes <-chan Watch, emit func(string, []byte) error) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case w := <-changes:
			for _, k := range w.Keys {
				if err := emit("state", []byte(`{"key":"`+k+`","value":1}`)); err != nil {
					return err
				}
			}
		}
	}
}

func (f *fake) Post(_ context.Context, c Caller, id, text string, refs []string, _ SendOpts) (SendResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, c.Login+": "+text+" "+strings.Join(refs, ","))
	return SendResult{Input: "in1", Session: id}, nil
}

func (f *fake) Answer(_ context.Context, c Caller, a api.CardAnswer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = append(f.answers, a)
	return nil
}

func (f *fake) Press(_ context.Context, c Caller, sid, from, id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.presses = append(f.presses, sid+" "+from+" "+id)
	if strings.HasPrefix(from, "a:") {
		return strings.TrimPrefix(from, "a:"), nil
	}
	return "", nil
}

func (f *fake) Upload(c Caller, id, name string, size int64, body io.Reader) (string, error) {
	b, _ := io.ReadAll(body)
	if int64(len(b)) != size {
		return "", fmt.Errorf("size %d, got %d", size, len(b))
	}
	return "ref" + name, nil
}

func (f *fake) File(c Caller, id, ref string) (string, error) { return "", errGone }

func (f *fake) ServeFile(w http.ResponseWriter, r *http.Request, path string) {}

func (f *fake) Mask(t string) string { return strings.ReplaceAll(t, "SECRET", "******") }

func (f *fake) LinkFiles(string) []api.FileRef { return nil }
func (f *fake) LinkKinds(string) []api.FileKind { return nil }

func (f *fake) Tell(c Caller, method string, err error) error { return err }

func (f *fake) Fault(err error) *fault.Kind {
	if errors.Is(err, session.ErrNotFound) {
		return fault.NoSuchSession
	}
	return fault.Internal
}

// fakeSessions is the fake as the channels read the sessions.
type fakeSessions struct{ *fake }

func (f fakeSessions) State(id string) (*api.SessionState, error) { return f.Session(id) }

// logFor gives s a channels' log of its own, over f's sessions.
func logFor(t *testing.T, s *Service, f *fake) {
	t.Helper()
	st := storetest.Open(t, filepath.Join(t.TempDir(), "iridium.db"))
	s.Channels(channel.New(st, fakeSessions{f}, t.Logf))
}

type rig struct {
	t   *testing.T
	f   *fake
	s   *Service
	srv *httptest.Server
}

// called makes session id one of channel ch's members: a channel of the fake's, before messages
// said in it first.
func (r *rig) called(id, ch string, before int) {
	r.t.Helper()
	if r.f.sessions[id] == nil {
		r.f.addSession(id, 0)
	}
	if r.f.sessions[ch] == nil {
		r.channel(ch)
		for i := range before {
			if _, _, err := r.s.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: "u1", Kind: channel.KindUser, Text: fmt.Sprintf("m%d", i)}}); err != nil {
				r.t.Fatal(err)
			}
		}
	}
	if _, err := r.s.log.Join(ch, id, nil, "", false); err != nil {
		r.t.Fatal(err)
	}
}

// channel makes channel ch, in the list and in the log.
func (r *rig) channel(ch string) {
	r.t.Helper()
	r.f.addChannel(ch)
	if err := r.s.log.Create(store.Channel{ID: ch, Cwd: "/w/" + ch}); err != nil {
		r.t.Fatal(err)
	}
}

func newRig(t *testing.T) *rig {
	f := newFake()
	s := New(f, t.Logf)
	logFor(t, s, f)
	srv := httptest.NewServer(s)
	t.Cleanup(func() { srv.Close(); s.Close() })
	r := &rig{t: t, f: f, s: s, srv: srv}
	return r
}

// call posts body to /v1/path as app (platform) speaking as login: status, reply.
func (r *rig) call(app, platform, login, path string, body any, out any) (int, errorBody) {
	r.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", r.srv.URL+"/v1/"+path, bytes.NewReader(b))
	if app != "" {
		req.Header.Set("X-App", app)
	}
	req.Header.Set(HeaderPlatform, platform)
	if login != "" {
		req.Header.Set(HeaderUser, login)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var e errorBody
	json.Unmarshal(raw, &e)
	if out != nil && resp.StatusCode == 200 {
		if err := json.Unmarshal(raw, out); err != nil {
			r.t.Fatalf("%s: %v: %s", path, err, raw)
		}
	}
	return resp.StatusCode, e
}

func (r *rig) as(login, path string, body, out any) (int, errorBody) {
	return r.call("app1", "app1", login, path, body, out)
}

// Errors: 404 only for an API there is not; what is not there is 422; who speaks, 403.
func TestErrors(t *testing.T) {
	r := newRig(t)
	r.f.addSession("s1", 2)
	r.channel("c1")
	for _, c := range []struct {
		app, platform, login, path string
		body                       any
		status                     int
		code                       string
	}{
		{"app1", "app1", "u1", "nope.get", nil, 404, "no_such_api"},
		{"app1", "app1", "u1", "guild.approve", nil, 404, "no_such_api"},
		{"", "app1", "u1", "channel.get", nil, 403, "no_login"},
		{"app1", "app2", "u1", "channel.get", nil, 403, "login_mismatch"},
		{"app1", "app1", "", "channel.get", nil, 403, "login_mismatch"},
		{"app1", "app1", "stranger", "channel.get", nil, 403, "login_mismatch"},
		{"app1", "app1", "u1", "channel.get", map[string]string{"channel_id": "nope"}, 422, "no_such_session"},
		{"app1", "app1", "u1", "channel.get", map[string]string{}, 400, "bad_request"},
		{"app1", "app1", "u1", "message.get", map[string]string{"channel_id": "c1", "message_id": "99.0"}, 422, "no_such_message"},
		{"app1", "app1", "u1", "message.list", map[string]string{"channel_id": "c1", "direction": "after"}, 400, "bad_request"},
		// A session is no channel (kumo, 2026-12-06).
		{"app1", "app1", "u1", "message.list", map[string]string{"channel_id": "s1"}, 422, "no_such_channel"},
		{"app1", "app1", "u1", "message.get", map[string]string{"channel_id": "s1", "message_id": "1"}, 422, "no_such_channel"},
		{"app1", "app1", "u1", "channel.get", map[string]string{"channel_id": "s1"}, 422, "no_such_channel"},
		{"app1", "app1", "u1", "guild.get", map[string]string{"guild_id": "x"}, 422, "no_such_guild"},
		{"app1", "app1", "u1", "user.get", map[string]string{"user_id": "x"}, 422, "no_such_user"},
		{"app1", "app1", "u1", "message.create", map[string]string{"channel_id": "c1", "content": " "}, 400, "bad_request"},
	} {
		if status, e := r.call(c.app, c.platform, c.login, c.path, c.body, nil); status != c.status || e.Code != c.code {
			t.Errorf("%s as %s/%s on %s: %d %+v, want %d %s", c.path, c.app, c.login, c.platform, status, e, c.status, c.code)
		}
	}
	resp, _ := http.Get(r.srv.URL + "/v1/channel.get")
	if resp.StatusCode != 405 {
		t.Errorf("GET: %d", resp.StatusCode)
	}
	resp.Body.Close()
	r.f.hidden["c1"] = true
	if status, e := r.as("u1", "channel.get", map[string]string{"channel_id": "c1"}, nil); status != 422 || e.Code != "no_such_session" {
		t.Errorf("a session not seen: %d %+v", status, e)
	}
}

func TestResources(t *testing.T) {
	r := newRig(t)
	r.f.addSession("s1", 7)
	r.f.addSession("s2", 0)
	r.f.sessions["s2"].Workspace = 7
	r.channel("c1")
	r.channel("c2")
	r.f.sessions["c2"].Workspace = 7
	r.f.sessions["c2"].Name = "named"

	var lg Login
	if r.as("u2", "login.get", nil, &lg); lg.Platform != Platform || lg.User == nil || lg.User.ID != "u2" || lg.SN != 2 || *lg.Status != StatusOnline {
		t.Errorf("login.get: %+v", lg)
	}
	// An app's login is a bot whose name and face the backend says (kumo, 2026-12-02): here its
	// login's name, no face.
	if u := lg.User; u == nil || u.Name != "Bob" || u.Avatar != "" || !u.IsBot {
		t.Errorf("login.get's user: %+v", lg.User)
	}
	// Satori-Platform: the app's ID, or iridium; nothing else.
	var again Login
	if code, e := r.call("app1", Platform, "u2", "login.get", nil, &again); code != 200 || again.User == nil || again.User.ID != "u2" {
		t.Errorf("login.get as iridium: %d %+v", code, e)
	}
	if code, _ := r.call("app1", "qq", "u2", "login.get", nil, nil); code != 403 {
		t.Errorf("login.get as qq: %d", code)
	}
	var meta Meta
	r.call("app1", "", "", "meta", nil, &meta)
	if len(meta.Logins) != 2 || meta.ProxyURLs == nil {
		t.Errorf("meta: %+v", meta)
	}
	var gl List[Guild]
	if r.as("u1", "guild.list", nil, &gl); len(gl.Data) != 2 || gl.Data[0].ID != "7" || gl.Data[1].ID != Loose ||
		gl.Data[0].Data == nil || gl.Data[0].Data.Path != "/w" || gl.Data[1].Data != nil {
		t.Errorf("guilds: %+v", gl)
	}
	var cl List[Channel]
	// Its folder first, then the channel; a session is none.
	if r.as("u1", "channel.list", map[string]string{"guild_id": "7"}, &cl); len(cl.Data) != 2 || cl.Data[0].ID != "folder:/w/c2" || cl.Data[0].Type != ChannelCategory ||
		cl.Data[1].ID != "c2" || cl.Data[1].Name != "named" || cl.Data[1].Data == nil || cl.Data[1].Data.ID != "c2" {
		t.Errorf("channels of 7: %+v", cl)
	}
	if r.as("u1", "channel.list", map[string]string{"guild_id": Loose}, &cl); len(cl.Data) != 2 || cl.Data[1].Name != "c1" {
		t.Errorf("loose channels: %+v", cl)
	}
	var u User
	if r.as("u1", "user.get", map[string]string{"user_id": "claude"}, &u); !u.IsBot || u.Name == "" {
		t.Errorf("an agent: %+v", u)
	}
	if r.as("u1", "user.get", map[string]string{"user_id": "u2"}, &u); u.Name != "Bob" {
		t.Errorf("a login: %+v", u)
	}

	// The agent's record, paged back from the latest; a block's place is its id.
	var page BidiList[Message]
	r.as("u1", "internal/block.list", map[string]string{"channel_id": "s1"}, &page)
	if len(page.Data) != 3 || page.Data[0].ID != "40.0" || page.Prev != "40" || page.Next != "40" {
		t.Fatalf("latest blocks: %+v", page)
	}
	prev := page.Prev
	page = BidiList[Message]{}
	r.as("u1", "internal/block.list", map[string]any{"channel_id": "s1", "next": prev, "order": "desc"}, &page)
	if len(page.Data) != 3 || page.Data[0].ID != "30.0" || page.Data[2].ID != "10.0" || page.Prev != "10" {
		t.Errorf("blocks before 40, desc: %+v", page)
	}
	page = BidiList[Message]{}
	r.as("u1", "internal/block.list", map[string]any{"channel_id": "s1", "next": "10", "direction": "after", "limit": 2}, &page)
	if len(page.Data) != 2 || page.Data[0].ID != "10.0" || page.Next != "30" || page.Prev != "30" {
		t.Errorf("blocks after 10, 2: %+v", page)
	}
	page = BidiList[Message]{}
	r.as("u1", "internal/block.list", map[string]any{"channel_id": "s1", "next": "30", "direction": "around"}, &page)
	if len(page.Data) != 6 || page.Prev != "" || page.Next != "60" {
		t.Errorf("blocks around 30: %+v", page)
	}
	var m Message
	if r.as("u1", "internal/block.get", map[string]string{"channel_id": "s1", "message_id": "30.0"}, &m); m.Content != "m3" || m.Channel.ID != "s1" {
		t.Errorf("block.get: %+v", m)
	}

	// The channel's messages: what was said, a message's number its id. A channel s1's agent is
	// in, what it and a person said there.
	r.called("s1", "c1", 0)
	for i := range 7 {
		author := "u1"
		if i%2 == 1 {
			author = "n1/agent:s1"
		}
		r.s.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: "c1", Author: author, Kind: channel.KindUser, Text: fmt.Sprintf("m%d", i)}})
	}
	page = BidiList[Message]{}
	r.as("u1", "message.list", map[string]string{"channel_id": "c1"}, &page)
	if len(page.Data) != 7 || page.Data[0].ID != "1" || page.Data[6].ID != "7" || page.Prev != "" || page.XData.Start != 1 || page.XData.End != 7 {
		t.Fatalf("latest: %+v", page)
	}
	if u := page.Data[1].User; u == nil || u.ID != "n1/agent:s1" || !u.IsBot || u.XData == nil || u.XData.Runs == "" || u.XData.Agent != "claude" || u.XData.Node != "" {
		t.Errorf("the agent's: %+v", page.Data[1].User)
	}
	page = BidiList[Message]{}
	r.as("u1", "message.list", map[string]any{"channel_id": "c1", "limit": 3}, &page)
	if len(page.Data) != 3 || page.Data[0].ID != "5" || page.Prev != "5" || page.Next != "5" || !page.XData.More {
		t.Fatalf("latest 3: %+v", page)
	}
	page = BidiList[Message]{}
	r.as("u1", "message.list", map[string]any{"channel_id": "c1", "next": "5", "limit": 3, "order": "desc"}, &page)
	if len(page.Data) != 3 || page.Data[0].ID != "4" || page.Data[2].ID != "2" || page.Prev != "2" {
		t.Errorf("before 5, desc: %+v", page)
	}
	page = BidiList[Message]{}
	r.as("u1", "message.list", map[string]any{"channel_id": "c1", "next": "1", "direction": "after", "limit": 2}, &page)
	if len(page.Data) != 2 || page.Data[0].ID != "2" || page.Next != "3" || page.Prev != "3" {
		t.Errorf("after 1, 2: %+v", page)
	}
	// As ir api's k=v sends them: the count a string; a token given as a number.
	for _, req := range []map[string]any{{"channel_id": "c1", "next": "1", "direction": "after", "limit": "2"}, {"channel_id": "c1", "next": 1, "direction": "after", "limit": 2}} {
		page = BidiList[Message]{}
		if status, e := r.as("u1", "message.list", req, &page); status != 200 || len(page.Data) != 2 || page.Data[0].ID != "2" || page.Next != "3" {
			t.Errorf("after 1, 2, given %v: %d %v %+v", req, status, e, page)
		}
	}
	if status, _ := r.as("u1", "message.list", map[string]any{"channel_id": "c1", "limit": "two"}, nil); status != 400 {
		t.Errorf("limit not a number: %d", status)
	}
	page = BidiList[Message]{}
	if r.as("u1", "internal/block.list", map[string]any{"channel_id": "s1", "next": 10, "direction": "after", "limit": "2"}, &page); len(page.Data) != 2 || page.Data[0].ID != "10.0" {
		t.Errorf("blocks after 10, 2, as strings: %+v", page)
	}
	page = BidiList[Message]{}
	r.as("u1", "message.list", map[string]any{"channel_id": "c1", "next": "3", "direction": "around", "limit": 2}, &page)
	if len(page.Data) != 4 || page.Data[0].ID != "1" || page.Data[3].ID != "4" || page.Prev != "" || page.Next != "4" {
		t.Errorf("around 3: %+v", page)
	}
	m = Message{}
	if r.as("u1", "message.get", map[string]string{"channel_id": "c1", "message_id": "4"}, &m); m.Content != "m3" || m.Channel.ID != "c1" {
		t.Errorf("message.get: %+v", m)
	}
	if r.as("u1", "user.get", map[string]string{"user_id": "n1/agent:s1"}, &u); !u.IsBot || u.ID != "n1/agent:s1" {
		t.Errorf("an agent of a channel: %+v", u)
	}

	// Sent as the login; a file of this login's in this session is an attachment.
	var sent []Message
	r.as("u1", "message.create", map[string]string{"channel_id": "c1", "content": `hi &amp; <img src="internal:app1/u1/files/c1/r9"/><img src="internal:app1/u2/files/c1/r8"/>`}, &sent)
	if len(sent) != 1 || sent[0].ID != "in1" || len(r.f.sent) != 1 || r.f.sent[0] != "u1: hi & internal:app1/u2/files/c1/r8 r9" {
		t.Errorf("message.create: %+v %q", sent, r.f.sent)
	}
	// A session is no channel: not even a command is said to it (docs/channels.md "叫起谁").
	if status, e := r.as("u1", "message.create", map[string]string{"channel_id": "s1", "content": "/compact"}, nil); status != 422 || e.Code != "no_such_channel" || len(r.f.sent) != 1 {
		t.Errorf("message.create to a session: %d %+v", status, e)
	}
}

func TestUpload(t *testing.T) {
	r := newRig(t)
	r.f.addChannel("s1")
	r.f.addSession("s2", 0)
	var body bytes.Buffer
	body.WriteString("--b\r\nContent-Disposition: form-data; name=\"channel_id\"\r\n\r\ns1\r\n" +
		"--b\r\nContent-Disposition: form-data; name=\"pic\"; filename=\"a.png\"\r\nContent-Type: image/png\r\n\r\nPNGDATA\r\n--b--\r\n")
	req, _ := http.NewRequest("POST", r.srv.URL+"/v1/upload.create", &body)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	req.Header.Set("X-App", "app1")
	req.Header.Set(HeaderPlatform, "app1")
	req.Header.Set(HeaderUser, "u1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]string
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != 200 || out["pic"] != "internal:app1/u1/files/s1/refa.png" {
		t.Fatalf("upload.create: %d %v", resp.StatusCode, out)
	}
	// The proxy: only internal: URLs of the app's own logins.
	for path, want := range map[string]int{
		"/v1/proxy/https://example.com/x":            403,
		"/v1/proxy/internal:app2/u1/files/s1/x":      404,
		"/v1/proxy/internal:app1/nobody/files/s1/x":  404,
		"/v1/proxy/internal:app1":                    400,
		"/v1/proxy/internal:app1/u1/files/s1/refnot": 404,
	} {
		req, _ := http.NewRequest("GET", r.srv.URL+path, nil)
		req.Header.Set("X-App", "app1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: %d, want %d", path, resp.StatusCode, want)
		}
	}
	// Into a session's id: none (a session is no channel).
	var into bytes.Buffer
	into.WriteString("--b\r\nContent-Disposition: form-data; name=\"channel_id\"\r\n\r\ns2\r\n" +
		"--b\r\nContent-Disposition: form-data; name=\"pic\"; filename=\"a.png\"\r\nContent-Type: image/png\r\n\r\nPNGDATA\r\n--b--\r\n")
	req, _ = http.NewRequest("POST", r.srv.URL+"/v1/upload.create", &into)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	req.Header.Set("X-App", "app1")
	req.Header.Set(HeaderPlatform, "app1")
	req.Header.Set(HeaderUser, "u1")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("upload.create into a session: %d, want 422", resp.StatusCode)
	}
}

// ws is a Satori connection in a test.
type ws struct {
	t *testing.T
	c *websocket.Conn
}

func (r *rig) dial(header http.Header) *ws {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(r.srv.URL, "http")+"/v1/events", &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { c.CloseNow() })
	return &ws{t: r.t, c: c}
}

func (w *ws) send(op int, body any) {
	w.t.Helper()
	b, _ := json.Marshal(map[string]any{"op": op, "body": body})
	if err := w.c.Write(context.Background(), websocket.MessageText, b); err != nil {
		w.t.Fatal(err)
	}
}

// next reads the next signal, its body into out.
func (w *ws) next(out any) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, b, err := w.c.Read(ctx)
	if err != nil {
		return -1, err
	}
	var sig Signal
	json.Unmarshal(b, &sig)
	if out != nil {
		json.Unmarshal(sig.Body, out)
	}
	return sig.Op, nil
}

func (w *ws) want(op int, out any) {
	w.t.Helper()
	got, err := w.next(out)
	if err != nil || got != op {
		w.t.Fatalf("op %d (%v), want %d", got, err, op)
	}
}

// IDENTIFY with the TOKEN, READY with the logins; PING, PONG; a bad TOKEN is closed 4004.
func TestHandshake(t *testing.T) {
	r := newRig(t)
	w := r.dial(nil)
	w.send(OpPing, nil)
	w.want(OpPong, nil)
	w.send(OpIdentify, Identify{Token: "ir_good"})
	var ready Ready
	w.want(OpReady, &ready)
	if len(ready.Logins) != 2 || ready.Logins[0].Platform != Platform || ready.Logins[1].User.ID != "u2" || ready.Logins[1].SN != 2 || ready.ProxyURLs == nil {
		t.Fatalf("READY: %+v", ready)
	}
	w.send(OpPing, nil)
	w.want(OpPong, nil)

	for _, id := range []Identify{{Token: "ir_bad"}, {}} {
		w := r.dial(nil)
		w.send(OpIdentify, id)
		if _, err := w.next(nil); websocket.CloseStatus(err) != 4004 {
			t.Errorf("IDENTIFY %+v: %v", id, err)
		}
	}
	// Come in with the TOKEN already (the gate's): IDENTIFY need not repeat it, nor name another.
	w = r.dial(http.Header{"X-App": {"app1"}})
	w.send(OpIdentify, nil)
	w.want(OpReady, &ready)
	w = r.dial(http.Header{"X-App": {"app1"}})
	w.send(OpIdentify, Identify{Token: "ir_other"})
	if _, err := w.next(nil); websocket.CloseStatus(err) != 4004 {
		t.Errorf("another app's TOKEN: %v", err)
	}
	// IDENTIFY first.
	w = r.dial(nil)
	w.send(OpEvent, nil)
	if _, err := w.next(nil); websocket.CloseStatus(err) != 4000 {
		t.Errorf("no IDENTIFY: %v", err)
	}
}

// What the agent says comes as message-created to each login (each with an sn of its own),
// progress and reply; resumed by sn, what was missed comes again, even between two logins.
func TestEventsAndResume(t *testing.T) {
	r := newRig(t)
	r.f.addSession("s1", 2)
	r.called("s1", "c1", 2)
	w := r.dial(nil)
	w.send(OpIdentify, Identify{Token: "ir_good"})
	w.want(OpReady, nil)

	// What its turn says, as internal/relay writes it: message 3 on its way, 4 its last.
	r.s.Said("c1", "s1", "said", "app1", channel.Data{})
	r.s.Said("c1", "s1", "done SECRET", "app1", channel.Data{Final: true})
	var evs []Event
	for range 4 {
		var ev Event
		w.want(OpEvent, &ev)
		evs = append(evs, ev)
	}
	p, rep := evs[0], evs[2]
	if p.Type != "message-created" || p.XData.Kind != "progress" || p.Message.ID != "3" || p.Login.User.ID != "u1" || evs[1].Login.User.ID != "u2" ||
		p.Channel.ID != "c1" || p.Guild.ID != Loose || p.User.ID != "n1/agent:s1" || p.XData.Origin != "app1" || evs[1].SN != p.SN+1 {
		t.Fatalf("progress: %+v %+v %+v", p, p.Message, p.XData)
	}
	if rep.XData.Kind != "reply" || rep.Message.Content != "done ******" || rep.Message.ID != "4" || rep.SN <= p.SN {
		t.Fatalf("reply: %+v %+v", rep, rep.Message)
	}

	// Gone, then back with the last sn it had: what came since, and nothing again.
	w.c.CloseNow()
	r.s.Said("c1", "s1", "later", "", channel.Data{Final: true})
	w = r.dial(nil)
	w.send(OpIdentify, Identify{Token: "ir_good", SN: evs[3].SN})
	w.want(OpReady, nil)
	var ev Event
	w.want(OpEvent, &ev)
	if ev.Message == nil || ev.Message.Content != "later" || ev.SN <= rep.SN {
		t.Fatalf("resumed: %+v", ev)
	}
	w.c.CloseNow()
	w = r.dial(nil)
	w.send(OpIdentify, Identify{Token: "ir_good", SN: p.SN}) // u1 had it, u2 not yet
	w.want(OpReady, nil)
	if w.want(OpEvent, &ev); ev.SN != evs[1].SN || ev.Login.User.ID != "u2" {
		t.Fatalf("resumed between two logins: %+v", ev)
	}
	// message.get finds what was said live, kept with its events.
	var m Message
	if status, e := r.as("u1", "message.get", map[string]string{"channel_id": "c1", "message_id": rep.Message.ID}, &m); status != 200 || m.Content != "done ******" {
		t.Errorf("message.get of a live one: %d %+v %+v", status, e, m)
	}
	// Without sn: only what comes from now on.
	w2 := r.dial(nil)
	w2.send(OpIdentify, Identify{Token: "ir_good"})
	w2.want(OpReady, nil)
	r.called("s2", "c2", 0)
	r.f.mu.Lock()
	r.f.hidden["c1"] = true // a channel the logins do not see: nothing of it
	r.f.mu.Unlock()
	r.s.Failed([]string{"c1"}, "s1", "unseen", "")
	r.s.Failed([]string{"c2"}, "s2", "boom", "")
	w2.want(OpEvent, &ev)
	if ev.XData.Kind != "error" || ev.Message.Content != "boom" {
		t.Errorf("error: %+v", ev)
	}
}

// An ask: a message with its buttons; pressed, answered; closed, its message updated.
func TestAskButtons(t *testing.T) {
	r := newRig(t)
	r.f.addSession("s1", 0)
	r.called("s1", "c1", 0)
	ask := api.Ask{RequestID: "r1", Kind: "permission", Tool: "Bash", Input: map[string]any{"command": "ls"}}
	r.f.sessions["s1"].Asks = []api.Ask{ask}
	w := r.dial(nil)
	w.send(OpIdentify, Identify{Token: "ir_good"})
	w.want(OpReady, nil)
	page := r.dial(nil)
	page.send(OpIdentify, Identify{Token: "ir_good", Live: true})
	page.want(OpReady, nil)
	r.s.Asked("c1", "s1", ask, "")
	var ev Event
	w.want(OpEvent, &ev)
	w.want(OpEvent, nil)
	card := "ask:s1:r1"
	var live struct {
		Type    string
		Message struct {
			Data struct {
				Card string
				Ask  api.Ask
			} `json:"_data"`
		}
	}
	page.want(OpEvent, &live)
	if live.Type != "message-created" || live.Message.Data.Card != card || live.Message.Data.Ask.Card == nil || live.Message.Data.Ask.Card.ID != card {
		t.Fatalf("live ask: %+v", live)
	}
	if ev.Message.ID != card || ev.XData.Kind != "ask" || !strings.Contains(ev.Message.Content, `<button type="action" id="ask:s1:r1#allow" theme="primary">允许</button>`) ||
		!strings.Contains(ev.Message.Content, `<button type="input" id="ask:s1:r1#deny" text="ask:s1:r1#deny ">`) {
		t.Fatalf("the ask: %+v", ev.Message)
	}
	var m Message
	if r.as("u1", "message.get", map[string]string{"channel_id": "c1", "message_id": card}, &m); m.ID != card {
		t.Errorf("message.get of the ask: %+v", m)
	}

	if status, e := r.call("app1", "app1", "u2", "internal/button", map[string]string{"id": card + "#nope"}, nil); status != 422 || e.Code != "no_such_button" {
		t.Errorf("no such button: %d %+v", status, e)
	}
	if status, e := r.call("app1", "app1", "u2", "internal/button", map[string]string{"id": card + "#allow"}, nil); status != 200 {
		t.Fatalf("press: %d %+v", status, e)
	}
	if len(r.f.answers) != 1 || r.f.answers[0].Card != card || r.f.answers[0].Option != "allow" {
		t.Fatalf("answered: %+v", r.f.answers)
	}
	// Who answered and how, on the ask's message in the channel, with what it asked.
	if l, ok := r.s.log.ByRef("c1", card); !ok || l.D.Answer == nil || l.D.Answer.By != "u2" || l.D.Answer.Option != "allow" || l.D.Answer.Label != "允许" {
		t.Errorf("the answer kept: %v %+v", ok, l.D.Answer)
	} else if a := l.D.Asked; a == nil || a.Kind != "permission" || a.Tool != "Bash" || a.Summary != "ls" {
		t.Errorf("what it asked: %+v", a)
	}
	w.want(OpEvent, &ev)
	if ev.Type != "interaction/button" || ev.Button.ID != card+"#allow" || ev.User.ID != "app1/u2" {
		t.Fatalf("interaction/button: %+v by %+v", ev, ev.User)
	}
	w.want(OpEvent, nil)
	r.s.AskOver("s1", "r1")
	w.want(OpEvent, &ev)
	if ev.Type != "message-updated" || ev.Message.ID != card || strings.Contains(ev.Message.Content, "<button") || !strings.Contains(ev.Message.Content, "已结束") {
		t.Fatalf("message-updated: %+v", ev.Message)
	}

	// An input button's text begins a message: the answer, in words.
	sent := len(r.f.sent)
	var out []Message
	if status, e := r.as("u1", "message.create", map[string]string{"channel_id": "c1", "content": card + "#deny not that"}, &out); status != 200 || len(out) != 0 {
		t.Fatalf("typed: %d %+v", status, e)
	}
	if a := r.f.answers[len(r.f.answers)-1]; a.Option != "deny" || a.Message != "not that" || len(r.f.sent) != sent {
		t.Errorf("typed answer: %+v", a)
	}

	// Two questions: the presses add up till submit.
	q := api.Ask{RequestID: "r2", Kind: "question", Input: map[string]any{"questions": []any{
		map[string]any{"question": "A?", "options": []any{map[string]any{"label": "a1"}, map[string]any{"label": "a2"}}},
		map[string]any{"question": "B?", "multiSelect": true, "options": []any{map[string]any{"label": "b1"}, map[string]any{"label": "b2"}}},
	}}}
	r.f.sessions["s1"].Asks = []api.Ask{q}
	card = "ask:s1:r2"
	for _, b := range []string{"#0.1", "#1.0", "#1.1", "#1.0"} {
		if status, e := r.as("u1", "internal/button", map[string]string{"id": card + b}, nil); status != 200 {
			t.Fatalf("press %s: %d %+v", b, status, e)
		}
	}
	n := len(r.f.answers)
	r.as("u1", "internal/button", map[string]string{"id": card + "#submit"}, nil)
	if len(r.f.answers) != n+1 || strings.Join(r.f.answers[n].Choices, ",") != "0.1,1.1" {
		t.Errorf("submitted: %+v", r.f.answers[n:])
	}
}

// Reject the complete request even when only a later invite refers to an old card.
func TestRetiredCardsOnCreate(t *testing.T) {
	r := newRig(t)
	r.channel("s1")
	for _, key := range []string{"role", "decor"} {
		old := map[string]string{"agent": "claude", key: "old-card"}
		hand := map[string]any{"members": map[string]any{"agents": []map[string]string{{"agent": "claude"}, old}}}
		for _, req := range []struct {
			method string
			data   any
		}{
			{"channel.create", old},
			{"channel.create", hand},
			{"message.create", hand},
		} {
			body := map[string]any{"_data": req.data}
			if req.method == "message.create" {
				body["channel_id"] = "s1"
				body["content"] = "hello"
			}
			if status, e := r.as("u1", req.method, body, nil); status != 400 || e.Code != "bad_request" || !strings.Contains(e.Message, "refresh") {
				t.Errorf("%s with %s: %d %+v", req.method, key, status, e)
			}
		}
	}
	if len(r.f.sent) != 0 || len(r.f.created) != 0 {
		t.Fatalf("sent %v, created %v", r.f.sent, r.f.created)
	}
}

// message.create: <message> elements each a message of its own; a data: URL stored as an upload.
func TestCreateSplitAndDataURL(t *testing.T) {
	r := newRig(t)
	r.channel("s1")
	var out []Message
	content := `<message>one</message><message>two <img src="data:image/png;base64,aGk=" title="a.png"/></message>`
	if status, e := r.as("u1", "message.create", map[string]string{"channel_id": "s1", "content": content}, &out); status != 200 || len(out) != 2 {
		t.Fatalf("message.create: %d %+v %+v", status, e, out)
	}
	r.f.mu.Lock()
	sent := slices.Clone(r.f.sent)
	r.f.mu.Unlock()
	if len(sent) != 2 || sent[0] != "u1: one " || sent[1] != "u1: two refa.png" {
		t.Fatalf("sent: %q", sent)
	}
}

// A folder group removed: its channels, in none now, go out as channel-updated in loose.
func TestGroupRemovedChannelsLoose(t *testing.T) {
	r := newRig(t)
	r.f.addSession("s1", 0)
	s1 := r.f.sessions["s1"].Session
	s1.Workspace = 7
	r.s.Sessions([]api.Session{s1})
	w := r.dial(nil)
	w.send(OpIdentify, Identify{Token: "ir_good"})
	w.want(OpReady, nil)
	s1.Workspace = 0
	r.s.Sessions([]api.Session{s1})
	var ev Event
	w.want(OpEvent, &ev)
	if ev.Type != "channel-updated" || ev.Channel == nil || ev.Channel.ID != "s1" || ev.Guild == nil || ev.Guild.ID != Loose {
		t.Fatalf("event: %+v", ev)
	}
}

// Sessions coming, renamed and archived go out as channel events; a login approved, as
// login-added to its app; what was kept, kept across a restart.
func TestChannelLoginEventsKept(t *testing.T) {
	r := newRig(t)
	k := &memKeeper{}
	r.s.Keep(k)
	r.f.addSession("s1", 0)
	s1 := r.f.sessions["s1"].Session
	r.s.Sessions([]api.Session{s1}) // where it starts: nothing
	w := r.dial(nil)
	w.send(OpIdentify, Identify{Token: "ir_good"})
	w.want(OpReady, nil)
	r.f.addSession("s2", 0)
	s2 := r.f.sessions["s2"].Session
	r.s.Sessions([]api.Session{s1, s2})
	renamed := s1
	renamed.Name = "new name"
	r.s.Sessions([]api.Session{renamed, s2})
	gone := s2
	gone.Archived = true
	r.s.Sessions([]api.Session{renamed, gone})
	var types []string
	for range 6 { // each to two logins
		var ev Event
		w.want(OpEvent, &ev)
		types = append(types, ev.Type+":"+ev.Channel.ID)
	}
	want := []string{"channel-added:s2", "channel-added:s2", "channel-updated:s1", "channel-updated:s1", "channel-removed:s2", "channel-removed:s2"}
	if !slices.Equal(types, want) {
		t.Fatalf("channel events: %v", types)
	}
	r.s.LoginEvent("app1", "login-added", LoginInfo{ID: "u3", Name: "Cy"})
	var ev Event
	if w.want(OpEvent, &ev); ev.Type != "login-added" || ev.Login == nil || ev.Login.User.ID != "u3" || ev.Login.Platform != Platform {
		t.Fatalf("login-added: %+v", ev)
	}
	// Kept: a new service finds them.
	if len(k.kept) != 4 {
		t.Fatalf("kept %d", len(k.kept))
	}
	s2nd := New(r.f, t.Logf)
	logFor(t, s2nd, r.f)
	defer s2nd.Close()
	s2nd.Keep(k)
	if es, _ := s2nd.out.after(0); len(es) != 4 || es[3].ev.Type != "login-added" || s2nd.out.last() < es[3].sn {
		t.Fatalf("after a restart: %d", len(es))
	}
}

// What was kept before a start is read beside it: the numbers go on from the newest at once, an
// event of now goes out meanwhile, and who asks for the ones of before waits for them all.
func TestKeptReadBesideTheStart(t *testing.T) {
	r := newRig(t)
	k := &memKeeper{}
	r.s.Keep(k)
	for _, id := range []string{"u1", "u2", "u3"} {
		r.s.LoginEvent("app1", "login-added", LoginInfo{ID: id, Name: id})
	}
	held := &heldKeeper{memKeeper: k, reads: 1, release: make(chan struct{})}
	s := New(r.f, t.Logf)
	logFor(t, s, r.f)
	defer s.Close()
	s.Keep(held)
	before := s.out.last()
	s.LoginEvent("app1", "login-added", LoginInfo{ID: "u4", Name: "u4"})
	if es, _ := s.out.after(before); len(es) != 1 || es[0].sn != before+1 {
		t.Fatalf("while the old ones are read: %d events after %d", len(es), before)
	}
	got := make(chan []entry)
	go func() { es, _ := s.out.after(0); got <- es }()
	select {
	case es := <-got:
		t.Fatalf("%d events given before the old ones were read", len(es))
	case <-time.After(50 * time.Millisecond):
	}
	close(held.release)
	es := <-got
	var who []string
	for i, e := range es {
		who = append(who, e.ev.Login.User.ID)
		if i > 0 && e.sn <= es[i-1].sn {
			t.Errorf("out of order: %d after %d", e.sn, es[i-1].sn)
		}
	}
	if !slices.Equal(who, []string{"u1", "u2", "u3", "u4"}) {
		t.Fatalf("events: %v", who)
	}
}

// heldKeeper holds each read after the first few till release.
type heldKeeper struct {
	*memKeeper
	reads   int
	release chan struct{}
}

func (k *heldKeeper) Kept(since time.Time, visit func([]byte) bool) error {
	if k.reads--; k.reads < 0 {
		<-k.release
	}
	return k.memKeeper.Kept(since, visit)
}

type memKeeper struct {
	mu   sync.Mutex
	kept [][]byte
}

func (k *memKeeper) Keep(_, _ string, b []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.kept = append(k.kept, b)
	return nil
}

func (k *memKeeper) Kept(_ time.Time, visit func([]byte) bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, b := range slices.Backward(k.kept) {
		if !visit(b) {
			break
		}
	}
	return nil
}

func (k *memKeeper) Drop(time.Time) error { return nil }

// channel.create starts a session: its folder group, name and parent from Satori's fields, the
// agent's start from _data; the channel back is the session, its parent its launcher.
func TestChannelCreate(t *testing.T) {
	r := newRig(t)
	r.f.addSession("boss", 0)
	var ch Channel
	if code, e := r.call("app1", "app1", "u1", "channel.create", map[string]any{
		"guild_id": "7", "data": map[string]any{"name": "worker", "parent_id": "boss"},
		"_data": map[string]any{"agent": "claude", "cwd": "/w/x", "text": "hi"},
	}, &ch); code != 200 {
		t.Fatalf("channel.create: %d %+v", code, e)
	}
	got := r.f.created[0]
	if got.Agent != api.AgentClaude || got.Cwd != "/w/x" || got.Text != "hi" || got.Workspace != 7 || got.Caller != "boss" {
		t.Errorf("started %+v", got)
	}
	if ch.ID != "new1" || ch.ParentID != "boss" || ch.Data == nil || ch.Data.Cwd != "/w/x" {
		t.Errorf("channel %+v", ch)
	}
	if len(r.f.patches) != 1 || r.f.patches[0].Name == nil || *r.f.patches[0].Name != "worker" {
		t.Errorf("name: %+v", r.f.patches)
	}
	for _, c := range []struct {
		body map[string]any
		code int
	}{
		{map[string]any{"guild_id": "99", "_data": map[string]any{"agent": "claude", "cwd": "/w"}}, 422},
	} {
		if code, _ := r.call("app1", "app1", "u1", "channel.create", c.body, nil); code != c.code {
			t.Errorf("%v: %d, want %d", c.body, code, c.code)
		}
	}
	if len(r.f.created) != 1 {
		t.Errorf("started %d", len(r.f.created))
	}
}

// The folders channels are in are category channels, their parent; a folder's marks and a
// channel's place change by channel.update, a session's not (it is no channel); a message of a
// channel still waiting in a queue changes by message.update; a session's queue is no channel's.
func TestFoldersPlacesAndQueue(t *testing.T) {
	r := newRig(t)
	r.f.addSession("a", 0)
	r.f.addSession("b", 0)
	r.f.mu.Lock()
	r.f.sessions["b"].Launcher = "a"
	r.f.sessions["a"].Queue = []api.Queued{{ID: "in1", Text: "later"}}
	// "c 1": message 1 of c; "c cmd1": a command said in c, waiting for its agent.
	r.f.waiting = map[string]bool{"c 1": true, "c cmd1": true}
	r.f.mu.Unlock()
	r.channel("c")
	var cl List[Channel]
	r.call("app1", "app1", "u1", "channel.list", nil, &cl)
	var kinds []string
	parent := map[string]string{}
	for _, c := range cl.Data {
		kinds = append(kinds, fmt.Sprint(c.Type, " ", c.ID))
		parent[c.ID] = c.ParentID
	}
	// The channels alone and their folders: a session is no channel.
	if !slices.Equal(kinds, []string{"2 folder:/w/c", "0 c"}) || parent["c"] != "folder:/w/c" {
		t.Fatalf("channels: %v %v", kinds, parent)
	}
	up := func(body map[string]any) int {
		code, _ := r.call("app1", "app1", "u1", "channel.update", body, nil)
		return code
	}
	if code := up(map[string]any{"channel_id": "folder:/w/a", "_data": map[string]any{"color": "red", "pinned": true}}); code != 200 || r.f.marks["/w/a"].Color != "red" || !r.f.marks["/w/a"].Pinned {
		t.Errorf("a folder marked: %d %+v", code, r.f.marks)
	}
	var raw json.RawMessage
	r.call("app1", "app1", "u1", "channel.get", map[string]any{"channel_id": "folder:/w/a"}, &raw)
	if !strings.Contains(string(raw), `"_data":{"path":"/w/a","color":"red","pinned":true}`) {
		t.Errorf("the folder: %s", raw)
	}
	for body, code := range map[string]int{
		`{"channel_id":"folder:/w/a","data":{"name":"x"}}`:         400,
		`{"channel_id":"folder:/nowhere","_data":{"color":"red"}}`: 422,
		`{"channel_id":"b","_data":{"pinned":true}}`:               422, // a session is no channel
	} {
		var m map[string]any
		json.Unmarshal([]byte(body), &m)
		if got := up(m); got != code {
			t.Errorf("%s: %d, want %d", body, got, code)
		}
	}
	r.f.patches = nil
	if up(map[string]any{"channel_id": "c", "_data": map[string]any{"pinned": true, "order": 5}}); len(r.f.patches) != 1 ||
		!*r.f.patches[0].Pinned || *r.f.patches[0].Order != 5 {
		t.Errorf("pinned, put: %+v", r.f.patches)
	}
	// Two of another's words in the channel: the first still waits in a queue, the second not.
	for _, text := range []string{"later", "now"} {
		if _, _, err := r.s.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: "c", Author: "u2", Kind: channel.KindUser, Text: text}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		method string
		body   map[string]any
		code   int
		err    string
	}{
		{"message.update", map[string]any{"channel_id": "c", "message_id": "1", "content": "sooner &amp; better"}, 200, ""},
		{"message.update", map[string]any{"channel_id": "c", "message_id": "1", "content": " "}, 400, "bad_request"},
		{"message.update", map[string]any{"channel_id": "c", "message_id": "2", "content": "x"}, 422, "no_such_message"},
		{"message.update", map[string]any{"channel_id": "c", "message_id": "9", "content": "x"}, 422, "no_such_message"},
		// A session's queue is no channel's: changed or taken back through the channel's message.
		{"message.update", map[string]any{"channel_id": "a", "message_id": "in1", "content": "x"}, 422, "no_such_channel"},
		{"message.delete", map[string]any{"channel_id": "a", "message_id": "in1"}, 422, "no_such_channel"},
		// A command said in the channel, by the id message.create gave it: out of the queue while
		// it waits there; once taken (or in no queue), none.
		{"message.delete", map[string]any{"channel_id": "c", "message_id": "cmd1"}, 200, ""},
		{"message.delete", map[string]any{"channel_id": "c", "message_id": "cmd1"}, 422, "no_such_message"},
		{"message.delete", map[string]any{"channel_id": "c", "message_id": "cmd9"}, 422, "no_such_message"},
	} {
		if code, e := r.call("app1", "app1", "u1", c.method, c.body, nil); code != c.code || e.Code != c.err {
			t.Errorf("%s %v: %d %s, want %d %s", c.method, c.body, code, e.Code, c.code, c.err)
		}
	}
	if !slices.Equal(r.f.edits, []string{"c 1 sooner & better", "c cmd1 -"}) {
		t.Errorf("edits: %q", r.f.edits)
	}
	if m, _ := r.s.log.Get("c", 1); m.Text != "sooner & better" {
		t.Errorf("the channel's message: %q", m.Text)
	}
}

// A brief page is still subject to the record's visibility and masking.
// Older record owners can send ordinary blocks even for a brief request.
func TestBlockListBrief(t *testing.T) {
	r := newRig(t)
	r.f.addSession("s1", 0)
	r.f.addBlock("s1", api.Block{Kind: api.BlockKindThinking, Text: "**Check** SECRET\n" + strings.Repeat("x", 200)})
	r.f.addBlock("s1", api.Block{Kind: api.BlockKindTool, ID: "c", Name: "Bash", Input: `{"command":"echo SECRET"}`, Result: &api.Result{At: "20.0", Error: true, Text: "private output"}})
	req := map[string]any{"channel_id": "s1", "_data": map[string]bool{"brief": true}}
	var p BidiList[Message]
	if code, _ := r.as("u1", "internal/block.list", req, &p); code != 200 || len(p.Data) != 0 || p.XData == nil || !p.XData.Brief || len(p.XData.Blocks) != 2 {
		t.Fatalf("brief response: %d %+v", code, p)
	}
	x := p.XData.Blocks[1]
	th := p.XData.Blocks[0].Text
	if !strings.HasPrefix(th, "**Check** ****** ") || !strings.HasSuffix(th, "…") || len([]rune(th)) > 160 || !strings.Contains(x.Input, "echo ******") || x.Result == nil || !x.Result.Error || x.Result.Text != "" {
		t.Fatalf("brief bodies: %+v", p.XData.Blocks)
	}
	r.f.mu.Lock()
	r.f.hidden["s1"] = true
	r.f.mu.Unlock()
	if code, _ := r.as("u1", "internal/block.list", req, nil); code != 422 {
		t.Fatalf("hidden record: %d", code)
	}
}

// A result on its call's line (Codex's) is in its call's block on the page; block.get finds it
// by its own id all the same.
func TestBlockGetPairedResult(t *testing.T) {
	r := newRig(t)
	r.f.addSession("s1", 2)
	r.f.addBlock("s1", api.Block{Kind: api.BlockKindTool, ID: "call1", Name: "exec_command", Input: "{}"})
	r.f.mu.Lock()
	call := &r.f.blocks["s1"][2]
	call.Result = &api.Result{At: "20.1", Text: "the output"}
	r.f.mu.Unlock()
	var m Message
	if code, e := r.as("u1", "internal/block.get", map[string]string{"channel_id": "s1", "message_id": "20.1"}, &m); code != 200 || m.ID != "20.1" || !strings.Contains(m.Content, "the output") || !strings.Contains(m.Content, "call1") {
		t.Errorf("block.get of a paired result: %d %+v %+v", code, e, m)
	}
	if code, _ := r.as("u1", "internal/block.get", map[string]string{"channel_id": "s1", "message_id": "20.2"}, nil); code != 422 {
		t.Errorf("block.get of nothing: %d", code)
	}
}

// Who an author, a reactor, a member is that is no agent here, the Backend says (Users): a login
// of another Iridium's app (docs/link.md "谁") its node (_data.node), its own name and face (not
// the name kept with its words: "ir_web" once), its agent a bot of the kind and model its Iridium
// told; Satori reads none of it from the id. Another app's login, not known, is as kept.
func TestAuthorNode(t *testing.T) {
	r := newRig(t)
	r.f.mu.Lock()
	r.f.peers = map[string]bool{"node1": true}
	r.f.users = map[string]User{
		"node1/agent:far": {ID: "node1/agent:far", Name: "Kaede", Avatar: "/face/k", IsBot: true, XData: &UserData{Node: "node1", Agent: "codex", Runs: "Codex Luna"}},
		"node1/kumo":      {ID: "node1/kumo", Name: "Kumo", Avatar: "/face/u", XData: &UserData{Node: "node1"}},
	}
	r.f.mu.Unlock()
	r.called("s1", "c1", 0)
	for _, author := range []string{"node1/agent:far", "node1/kumo", "n1/app2/u9"} {
		r.s.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: "c1", Author: author, Name: "ir_web", Kind: channel.KindUser, Text: author}})
	}
	var page BidiList[Message]
	r.as("u1", "message.list", map[string]string{"channel_id": "c1"}, &page)
	if len(page.Data) != 3 {
		t.Fatalf("messages: %+v", page.Data)
	}
	for i, want := range []string{"node1", "node1", ""} {
		u := page.Data[i].User
		if u == nil || u.ID != page.Data[i].Content {
			t.Fatalf("author %d: %+v", i, u)
		}
		got := ""
		if u.XData != nil {
			got = u.XData.Node
		}
		if got != want {
			t.Errorf("%s: node %q, want %q", u.ID, got, want)
		}
		if agent := i == 0; u.IsBot != agent || agent && (u.XData.Agent != "codex" || u.XData.Runs != "Codex Luna") || !agent && u.XData != nil && u.XData.Agent != "" {
			t.Errorf("%s: bot %v, kind %+v", u.ID, u.IsBot, u.XData)
		}
		if name, face := []string{"Kaede", "Kumo", "ir_web"}[i], []string{"/face/k", "/face/u", ""}[i]; u.Name != name || u.Avatar != face {
			t.Errorf("%s: name %q face %q, want %q %q", u.ID, u.Name, u.Avatar, name, face)
		}
	}
	// Its agent as who put a reaction on, and as an event's member: so too.
	if _, err := r.s.log.React("c1", 1, "👍", "node1/agent:far", "Kaede"); err != nil {
		t.Fatal(err)
	}
	var m Message
	r.as("u1", "message.get", map[string]any{"channel_id": "c1", "message_id": "1"}, &m)
	raw, _ := json.Marshal(m.Data)
	var d LogData
	_ = json.Unmarshal(raw, &d)
	if len(d.Reactions) != 1 || len(d.Reactions[0].Users) != 1 {
		t.Fatalf("reactions: %s", raw)
	}
	if u := d.Reactions[0].Users[0]; u.ID != "node1/agent:far" || !u.IsBot || u.XData == nil || u.XData.Node != "node1" || u.XData.Agent != "codex" {
		t.Errorf("who reacted: %s", raw)
	}
	if u := r.s.reactor(store.Reaction{Member: "node1/agent:far", Name: "Kaede"}); !u.IsBot || u.XData == nil || u.XData.Agent != "codex" {
		t.Errorf("reaction.list's: %+v", u)
	}
	if u := r.s.memberUser("node1/agent:far"); u == nil || !u.IsBot || u.XData == nil || u.XData.Node != "node1" || u.XData.Agent != "codex" {
		t.Errorf("as a member: %+v", u)
	}
}

// A channel whose folder is gone (api.Session.Gone, archived for it) goes out as channel-removed,
// and channel-added when it is back; channel.get still gives it, its _data saying gone.
func TestGoneChannelEvents(t *testing.T) {
	r := newRig(t)
	r.channel("s1")
	s1 := r.f.sessions["s1"].Session
	r.s.Sessions([]api.Session{s1})
	w := r.dial(nil)
	w.send(OpIdentify, Identify{Token: "ir_good"})
	w.want(OpReady, nil)
	gone := s1
	gone.Gone, gone.Archived = true, true
	r.f.mu.Lock()
	r.f.sessions["s1"].Session = gone
	r.f.mu.Unlock()
	r.s.Sessions([]api.Session{gone})
	r.s.Sessions([]api.Session{s1})
	var types []string
	for range 4 { // each to two logins
		var ev Event
		w.want(OpEvent, &ev)
		types = append(types, ev.Type+":"+ev.Channel.ID)
	}
	if want := []string{"channel-removed:s1", "channel-removed:s1", "channel-added:s1", "channel-added:s1"}; !slices.Equal(types, want) {
		t.Fatalf("channel events: %v", types)
	}
	var c struct {
		Data api.Session `json:"_data"`
	}
	if status, e := r.as("u1", "channel.get", map[string]string{"channel_id": "s1"}, &c); status != 200 || !c.Data.Gone || !c.Data.Archived {
		t.Fatalf("channel.get, gone: %d %+v %+v", status, e, c.Data)
	}
}
