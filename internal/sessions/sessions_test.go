package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/version"
)

// pipe is two Conns, each reading what the other writes.
type pipe struct {
	in, out chan Msg
	gone    chan struct{} // closed: B's end hangs up
	deaf    chan struct{} // closed: half-open, no pong either way
	pings   *atomic.Int64 // pings either way
}

// nodeA, nodeB: the node IDs of A and B, as their hellos say them.
const nodeA, nodeB = "aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb"

func pipes() (*pipe, *pipe) {
	a, b := make(chan Msg, 64), make(chan Msg, 64)
	deaf, pings := make(chan struct{}), new(atomic.Int64)
	return &pipe{in: a, out: b, gone: make(chan struct{}), deaf: deaf, pings: pings},
		&pipe{in: b, out: a, gone: make(chan struct{}), deaf: deaf, pings: pings}
}

func (p *pipe) Ping(ctx context.Context) error {
	p.pings.Add(1)
	select {
	case <-p.deaf:
		<-ctx.Done()
		return ctx.Err()
	default:
		return nil
	}
}

func (p *pipe) Read(ctx context.Context) (Msg, error) {
	select {
	case <-p.gone:
		return Msg{}, errClosed
	case m := <-p.in:
		// As over the wire: JSON both ways.
		b, _ := json.Marshal(m)
		var out Msg
		return out, json.Unmarshal(b, &out)
	case <-ctx.Done():
		return Msg{}, ctx.Err()
	}
}

func (p *pipe) Write(ctx context.Context, m Msg) error {
	select {
	case p.out <- m:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// fake is a Sessions of one session, "s1": what it was asked, kept.
type fake struct {
	Sessions // the rest: not asked
	mu       sync.Mutex
	effort   string
	sent     []string
	images   int
	call     session.Call
	line     string
	mode     string
	patched  AgentPatch
	rules    []api.AllowRule
	watch    []func(session.Notice)
}

func (f *fake) State(id string) (*api.SessionState, error) {
	if id != "s1" {
		return nil, session.ErrNotFound
	}
	return &api.SessionState{Session: api.Session{ID: id, Agent: api.AgentClaude}, Effort: f.effort}, nil
}
func (*fake) Messages(id string, before, after int64, view api.RecordView) (api.MessagePage, error) {
	if id != "s1" || before != -1 || after != 10 || view != (api.RecordView{}) {
		return api.MessagePage{}, session.ErrBadRequest
	}
	return api.MessagePage{Start: 10, End: 20, Blocks: []api.Block{{At: "10.0", Kind: api.BlockKindAssistant, Text: "hello"}}}, nil
}
func (f *fake) SetEffort(ctx context.Context, id, e string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.effort = e
	return nil
}
func (f *fake) SendAs(ctx context.Context, id, want, text string, call session.Call, steer bool, images ...agent.Image) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, text)
	f.call = call
	f.images = len(images)
	return want, true, nil
}
func (f *fake) SendIfRunning(ctx context.Context, id, want string, line assemble.Injection) (bool, error) {
	f.line = line.String()
	return true, nil
}
func (f *fake) Interrupt(ctx context.Context, id string) error {
	return &access.Denied{Reason: "not yours"}
}
func (f *fake) Quota(ctx context.Context, id string, refresh bool) (*api.AgentQuota, error) {
	return &api.AgentQuota{Agent: api.AgentClaude, Account: "a", Live: refresh}, nil
}
func (f *fake) Usage(ctx context.Context, id string, ask UsageAsk) (api.Usage, error) {
	return api.Usage{Days: make([]string, ask.Days), Rows: []api.UsageRow{{Day: ask.By, Terminal: id, Input: 7}}}, nil
}
func (f *fake) Watch(w func(session.Notice)) { f.watch = append(f.watch, w) }
func (f *fake) PatchAgent(ctx context.Context, id string, p AgentPatch) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.patched = p
	return nil
}
func (f *fake) SetMode(ctx context.Context, id, mode string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mode = mode
	return nil
}
func (f *fake) Rules(ctx context.Context, id string) ([]api.AllowRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rules, nil
}
func (f *fake) ClearRules(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rules = nil
	return nil
}
func (f *fake) Injections(ctx context.Context, id string) ([]api.Injection, error) {
	return nil, nil
}
func (f *fake) Shell(ctx context.Context, id, line, cwd string) (api.ShellStarted, error) {
	return api.ShellStarted{Run: "sh-1", Cwd: cwd}, nil
}
func (f *fake) ShellRead(ctx context.Context, id, run string, from int64) (api.ShellOutput, error) {
	if run != "sh-1" {
		return api.ShellOutput{}, session.ErrNoRun
	}
	return api.ShellOutput{Data: "out", Next: from + 3, Done: true}, nil
}
func (f *fake) ShellStop(ctx context.Context, id, run string) error {
	if run != "sh-1" {
		return session.ErrNoRun
	}
	return nil
}

// none is this Iridium's own, with no session.
type none struct{ fake }

func (n *none) State(id string) (*api.SessionState, error) { return nil, session.ErrNotFound }

type peer struct {
	owns    map[string]bool
	greeted chan Hello
}

func (p peer) Drives(id string) bool              { return p.owns[id] }
func (p peer) Theirs(id string, _, _ string) bool { return p.owns[id] }
func (p peer) Open(ctx context.Context, o Open) (string, error) {
	return "s1", nil
}
func (p peer) Close(ctx context.Context, id string) error { return nil }
func (p peer) Choices(ctx context.Context, login string) (api.AgentChoices, error) {
	if login != "claude" {
		return api.AgentChoices{}, session.ErrNotFound
	}
	return api.AgentChoices{Models: []api.Model{{Value: "opus"}}, Efforts: []string{"high"}}, nil
}
func (p peer) PeerSessions(context.Context) ([]api.Session, error)    { return nil, nil }
func (p peer) PeerUsage(context.Context, UsageAsk) (api.Usage, error) { return api.Usage{}, nil }
func (p peer) From(_ string, c session.Call) string                   { return session.FromLogin("app", c.Who, "link") }
func (p peer) Ir() string                                             { return "l1" }
func (p peer) Greeted(h Hello) error {
	if p.greeted != nil {
		p.greeted <- h
	}
	return nil
}
func (p peer) AskFor(id, request string) string {
	if request == "r-theirs" {
		return "otae"
	}
	return ""
}

func TestRemote(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	local := &fake{rules: []api.AllowRule{{Tool: "Bash", Pattern: "ls *"}}}
	feed := NewFeed(local)
	h := hub.New()
	a, b := pipes()
	greeted := make(chan Hello, 4)
	go Serve(ctx, a, local, feed, h, peer{owns: map[string]bool{"s1": true}, greeted: greeted}, nodeA, t.Logf)

	r := NewRouter(&none{})
	rm := r.Remote("appA")
	rm.Takes, rm.Node = []string{TakesIr}, nodeB
	rm.Name = func() string { return "Bravo" }
	var mu sync.Mutex
	var notices []session.Notice
	states := map[string]json.RawMessage{}
	var drafts []api.DraftEvent
	r.Watch(func(n session.Notice) { mu.Lock(); notices = append(notices, n); mu.Unlock() })
	rm.OnState = func(k string, v json.RawMessage) { mu.Lock(); states[k] = v; mu.Unlock() }
	rm.OnDraft = func(d api.DraftEvent) { mu.Lock(); drafts = append(drafts, d); mu.Unlock() }
	done := make(chan error, 1)
	go func() { done <- rm.Attach(ctx, b) }()
	for !rm.Online() {
		time.Sleep(time.Millisecond)
	}

	// What B takes and its own name, told A as it connects, before anything else.
	if h := <-greeted; len(h.Takes) != 1 || h.Takes[0] != TakesIr || h.Name != "Bravo" {
		t.Fatalf("greeted: %+v", h)
	}
	// Asked by ID: not that Iridium's before Put.
	if _, err := r.State("s1"); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("not put: %v", err)
	}
	// What a login's session may start with, asked before there is one.
	if c, err := rm.Choices(ctx, "claude"); err != nil || len(c.Models) != 1 || c.Models[0].Value != "opus" {
		t.Fatalf("choices: %+v %v", c, err)
	}
	if _, err := rm.Choices(ctx, "nobody"); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("choices of none: %v", err)
	}
	id, err := rm.Open(ctx, Open{Login: "claude"})
	if err != nil || id != "s1" {
		t.Fatalf("open: %q %v", id, err)
	}
	r.Put(id, "appA")
	if r.Far(id) != "appA" {
		t.Fatal("not far")
	}
	if err := r.SetEffort(ctx, id, "high"); err != nil {
		t.Fatal(err)
	}
	st, err := r.State(id)
	if err != nil || st.Effort != "high" || st.Node != "appA" {
		t.Fatalf("state: %+v %v", st, err)
	}
	// Three-argument calls from older peers must still return the full page.
	var page api.MessagePage
	if err := rm.call(ctx, "Messages", []any{&page}, id, -1, 10); err != nil || page.Brief || len(page.Blocks) != 1 || page.Blocks[0].Text != "hello" {
		t.Fatalf("legacy Messages: %+v %v", page, err)
	}
	// Its account's quota is where it runs.
	if q, err := r.Quota(ctx, id, true); err != nil || q == nil || q.Account != "a" || !q.Live {
		t.Fatalf("quota: %+v %v", q, err)
	}
	// So is its usage: asked of it there, by what B names it, its days and buckets whole.
	if u, err := r.Usage(ctx, id, UsageAsk{Days: 7, By: "hour"}); err != nil || len(u.Days) != 7 || len(u.Rows) != 1 || u.Rows[0].Day != "hour" || u.Rows[0].Terminal != id || u.Rows[0].Input != 7 {
		t.Fatalf("usage: %+v %v", u, err)
	}
	// Variadic and an Injection cross whole.
	// The call crosses: its channel and message as B says, its source and Iridium as A names B.
	call := session.Call{Ir: "forged", Channel: "c1", Seq: 7, From: "x", Who: "u1", Name: "Ann", Computers: []api.CallComputer{{OS: "linux"}, {Name: "box", OS: "windows", Offline: true}}}
	if in, q, err := r.SendAs(ctx, id, "i1", "hi", call, false, agent.Image{MediaType: "image/png", Data: []byte{1}}); err != nil || in != "i1" || !q || local.images != 1 {
		t.Fatalf("send: %q %v %v %d", in, q, err, local.images)
	}
	if want := (session.Call{Ir: "l1", Channel: "c1", Seq: 7, From: session.FromLogin("app", "u1", "link"), Who: "u1", Name: "Ann", Computers: call.Computers}); !reflect.DeepEqual(local.call, want) {
		t.Fatalf("call: %+v", local.call)
	}
	if ok, err := r.SendIfRunning(ctx, id, "i2", assemble.Input("line")); err != nil || !ok || local.line != "line" {
		t.Fatalf("line: %v %v %q", ok, err, local.line)
	}
	// Peer's other methods are no calls: not on the list, refused there (asked as if they were).
	notCalls := []string{"Owns", "From", "Greeted", "Nothing"}
	rm.mu.Lock()
	rm.hello.Methods = append(slices.Clone(rm.hello.Methods), notCalls...)
	rm.mu.Unlock()
	for _, m := range notCalls {
		if err := rm.call(ctx, m, nil, "s1"); !errors.Is(err, session.ErrBadRequest) {
			t.Fatalf("%s called", m)
		}
	}
	// Errors are of their kind again.
	if err := r.Interrupt(ctx, id); !access.IsDenied(err) {
		t.Fatalf("denied: %v", err)
	}
	// Its mode, rules, command lines: as at A.
	if err := r.SetMode(ctx, id, "plan"); err != nil || local.mode != "plan" {
		t.Fatalf("mode: %v %q", err, local.mode)
	}
	if l, err := r.Rules(ctx, id); err != nil || len(l) != 1 || l[0].Pattern != "ls *" {
		t.Fatalf("rules: %+v %v", l, err)
	}
	if err := r.ClearRules(ctx, id); err != nil || len(local.rules) != 0 {
		t.Fatalf("rules cleared: %v %+v", err, local.rules)
	}
	// A command line: its run named here by the session, read and stopped there.
	sh, err := r.Shell(ctx, id, "ls", "/tmp")
	if err != nil || sh.Cwd != "/tmp" || sh.Run != id+"~sh-1" {
		t.Fatalf("shell: %+v %v", sh, err)
	}
	if got, ok := r.FarRun(sh.Run); !ok || got != id {
		t.Fatalf("run's session: %q %v", got, ok)
	}
	if _, ok := r.FarRun("sh-1"); ok {
		t.Fatal("a run here taken for one there")
	}
	if out, err := r.ShellRead(ctx, "", sh.Run, 2); err != nil || out.Data != "out" || out.Next != 5 || !out.Done {
		t.Fatalf("shell read: %+v %v", out, err)
	}
	if _, err := r.ShellRead(ctx, id, id+"~sh-2", 0); !errors.Is(err, session.ErrNoRun) {
		t.Fatalf("another run: %v", err)
	}
	// The run says its session: asked by it alone (GET internal/shell/{run}).
	if err := r.ShellStop(ctx, "", sh.Run); err != nil {
		t.Fatal(err)
	}
	if err := rm.ShellStop(ctx, "s2", sh.Run); !errors.Is(err, session.ErrNoRun) {
		t.Fatalf("a run of another session: %v", err)
	}
	// The agent's own ask is none of B's.
	if _, err := r.AskApproval(ctx, id, "x"); !errors.Is(err, session.ErrBadRequest) {
		t.Fatalf("approval asked from afar: %v", err)
	}
	// Its name and colour: changed there (PatchAgent), its state told again at once; not of a
	// session not run for it.
	name, color := "Kai", api.Color("red")
	if err := rm.PatchAgent(ctx, "s2", AgentPatch{Name: &name}); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("patched not its: %v", err)
	}
	if err := rm.PatchAgent(ctx, id, AgentPatch{Name: &name, Color: &color}); err != nil {
		t.Fatal(err)
	}
	if got := local.patched; got.Name == nil || *got.Name != "Kai" || got.Color == nil || *got.Color != "red" {
		t.Fatalf("patched: %+v", got)
	}
	mu.Lock()
	told := states["session:"+id] != nil
	mu.Unlock()
	if !told {
		t.Fatal("its state not told again")
	}
	// Archived here, kept where this one keeps its own (SetArchived, read by Here): as it was
	// last said once that Iridium is none of its; back, asked of it again (Open with it as
	// Resume).
	var amu sync.Mutex
	kept := map[string]bool{}
	rm.SetArchived = func(id string, on bool) error { amu.Lock(); kept[id] = on; amu.Unlock(); return nil }
	rm.Here = func(st *api.SessionState) { amu.Lock(); st.Archived = kept[st.ID]; amu.Unlock() }
	if err := r.Archive(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if st, err := r.State(id); err != nil || !st.Archived {
		t.Fatalf("archived: %+v %v", st, err)
	}
	r.Put("s3", "appA")
	rm.Seed(api.SessionState{Session: api.Session{ID: "s3"}})
	if _, err := r.State("s3"); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("none there, not archived: %v", err)
	}
	amu.Lock()
	kept["s3"] = true
	amu.Unlock()
	if st, err := r.State("s3"); err != nil || !st.Archived || st.Offline {
		t.Fatalf("archived, none there: %+v %v", st, err)
	}
	if err := r.Archive(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if st, err := r.State(id); err != nil || st.Archived {
		t.Fatalf("back: %+v %v", st, err)
	}
	r.Drop("s3")
	rm.Here, rm.SetArchived = nil, nil
	// An Iridium before them answers none: older.
	rm.mu.Lock()
	was := rm.hello.Methods
	rm.hello.Methods = slices.DeleteFunc(slices.Clone(was), func(m string) bool { return m == "PatchAgent" })
	rm.mu.Unlock()
	if err := rm.PatchAgent(ctx, id, AgentPatch{Name: &name}); !errors.Is(err, ErrOlder) {
		t.Fatalf("older: %v", err)
	}
	rm.mu.Lock()
	rm.hello.Methods = was
	rm.mu.Unlock()
	// A session not run for it: none.
	r.Put("s2", "appA")
	if err := r.SetEffort(ctx, "s2", "low"); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("not its: %v", err)
	}
	r.Drop("s2")

	// What happens in it comes: its state (the whole of it as it is watched), a notice, what its
	// agent writes.
	mu.Lock()
	delete(states, "session:"+id) // PatchAgent and Archive already told earlier states.
	mu.Unlock()
	h.Set("session:"+id, api.SessionState{Session: api.Session{ID: id}, Effort: "max"})
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		ok := states["session:"+id] != nil
		mu.Unlock()
		if ok || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, w := range local.watch {
		w(session.Notice{Session: id, Kind: session.NoticeTurnStart})
		w(session.Notice{Session: "other", Kind: session.NoticeTurnStart})
	}
	h.Draft(id, 1, 1, "hel")
	for {
		mu.Lock()
		ok := len(notices) > 0 && states["session:"+id] != nil && len(drafts) > 0
		mu.Unlock()
		if ok || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	if len(notices) != 1 || notices[0].Session != id {
		t.Fatalf("notices: %+v", notices)
	}
	var pushed api.SessionState
	json.Unmarshal(states["session:"+id], &pushed)
	if pushed.Effort != "max" || pushed.Node != "appA" {
		t.Fatalf("pushed: %+v", pushed)
	}
	if drafts[0].Text != "hel" {
		t.Fatalf("drafts: %+v", drafts)
	}
	mu.Unlock()

	// Gone: its last state, offline; calls refused at once.
	close(b.gone)
	<-done
	if st, err := r.State(id); err != nil || !st.Offline || st.Effort != "max" {
		t.Fatalf("offline: %+v %v", st, err)
	}
	if err := r.SetEffort(ctx, id, "low"); !errors.Is(err, ErrOffline) {
		t.Fatalf("offline call: %v", err)
	}
}

// stateCounter counts outgoing State RPCs on the real subscription/call path.
type stateCounter struct {
	Conn
	calls atomic.Int32
	turns atomic.Int32 // InTurn RPCs
}

func (c *stateCounter) Write(ctx context.Context, m Msg) error {
	if m.M == "State" {
		c.calls.Add(1)
	}
	if m.M == "InTurn" {
		c.turns.Add(1)
	}
	return c.Conn.Write(ctx, m)
}

func TestRemoteStateCache(t *testing.T) {
	r := NewRemote("peer")
	r.Takes, r.Node = []string{TakesIr}, nodeB
	r.Follow([]string{"s1", "s2"})
	var workspace atomic.Int64
	r.Here = func(st *api.SessionState) { st.Workspace = workspace.Load() }
	pushed := make(chan struct{}, 1)
	r.OnState = func(key string, value json.RawMessage) {
		var st api.SessionState
		if key == "session:s2" && json.Unmarshal(value, &st) == nil && !st.Offline {
			pushed <- struct{}{}
		}
	}
	connect := func(owns map[string]bool) (*hub.Hub, *stateCounter) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		h := hub.New()
		a, b := pipes()
		wire := &stateCounter{Conn: b}
		local := &fake{}
		greeted := make(chan Hello, 1)
		done := make(chan struct{})
		served := make(chan error, 1)
		go func() {
			served <- Serve(ctx, a, local, NewFeed(local), h, peer{owns: owns, greeted: greeted}, nodeA, t.Logf)
		}()
		go func() { defer close(done); _ = r.Attach(ctx, wire) }()
		t.Cleanup(func() { cancel(); <-done })
		select {
		case <-greeted:
		case err := <-served:
			t.Fatalf("handshake: %v", err)
		}
		return h, wire
	}
	missing := func(id string) {
		t.Helper()
		if _, err := r.State(id); !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("State(%s): %v", id, err)
		}
		if _, ok := r.Where(id); ok {
			t.Fatalf("Where(%s) found a missing session", id)
		}
	}
	h, first := connect(map[string]bool{"s2": true})
	// One the peer does not know has no turn, and that is known: asked once, by InTurn itself,
	// then answered as State's absence is, with no State asked for it.
	for range 20 {
		if in, known := r.InTurn("s3"); in || !known {
			t.Fatalf("InTurn of a missing session: %v, %v", in, known)
		}
	}
	missing("s3")
	if n, st := first.turns.Load(), first.calls.Load(); n != 1 || st != 0 {
		t.Fatalf("a missing session asked 20 times: %d InTurn RPCs, %d State RPCs, want 1 and 0", n, st)
	}
	missing("s1")
	if in, known := r.InTurn("s1"); in || !known || first.turns.Load() != 1 {
		t.Fatalf("InTurn after State's absence: %v, %v; %d InTurn RPCs", in, known, first.turns.Load())
	}
	missing("s2")
	if n := first.calls.Load(); n != 2 {
		t.Fatalf("two missing sessions: %d State RPCs, want 2", n)
	}
	if _, err := r.Open(t.Context(), Open{Resume: "s1"}); err != nil {
		t.Fatal(err)
	}
	missing("s1")
	if n := first.calls.Load(); n != 3 {
		t.Fatalf("after Open: %d State RPCs, want 3", n)
	}

	h.Set("session:s2", api.SessionState{Session: api.Session{ID: "s2"}, Effort: "high"})
	select {
	case <-pushed:
	case <-time.After(5 * time.Second):
		t.Fatal("missing state push")
	}
	if st, err := r.State("s2"); err != nil || st.Effort != "high" || first.calls.Load() != 3 {
		t.Fatalf("after push: %+v, %v; %d State RPCs", st, err, first.calls.Load())
	}

	_, second := connect(map[string]bool{"s1": true})
	st, err := r.State("s1")
	if err != nil {
		t.Fatal(err)
	}
	st.Effort = "changed by reader"
	workspace.Store(7)
	if st, err = r.State("s1"); err != nil || st.Workspace != 7 || st.Effort != "" {
		t.Fatalf("cache hit with current overlay: %+v, %v", st, err)
	}
	if row, ok := r.Where("s1"); !ok || row.ID != "s1" || second.calls.Load() != 1 {
		t.Fatalf("after reconnect: %+v, %v; %d State RPCs", row, ok, second.calls.Load())
	}
	missing("s2") // the previous connection's pushed state is no longer authoritative
}

// attachStatePeer leaves replies under the test's control, including a peer
// that accepts a request and stays connected without answering it.
func attachStatePeer(t *testing.T, r *Remote) *pipe {
	t.Helper()
	a, b := pipes()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = r.Attach(ctx, b) }()
	t.Cleanup(func() { cancel(); <-done })
	a.out <- Msg{Hello: &Hello{Gives: []string{TakesIr}, Methods: []string{"State", "SetEffort"}, Node: nodeA, Wire: WireNow}}
	<-a.in // subscription
	<-a.in // hello
	return a
}

// A link gone half-open (no answers, no pongs): a read is answered within PongWait, with the
// last state offline; the calls waiting fail then too, and the next connection is used at once.
func TestRemoteHalfOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := NewRemote("peer")
		a := attachStatePeer(t, r)
		r.Seed(api.SessionState{Session: api.Session{ID: "s1", Title: "saved"}})
		close(a.deaf)
		start := time.Now()
		write := make(chan error, 1)
		go func() { write <- r.SetEffort(t.Context(), "s1", "high") }()
		st, err := r.State("s1")
		if err != nil || st.Title != "saved" || !st.Offline || time.Since(start) != PongWait {
			t.Fatalf("unanswered State: %+v, %v after %v", st, err, time.Since(start))
		}
		if err := <-write; !errors.Is(err, ErrOffline) || time.Since(start) != PongWait {
			t.Fatalf("call waiting as the link went: %v after %v", err, time.Since(start))
		}
		if r.Online() {
			t.Fatal("still online")
		}
		if row, ok := r.Where("s1"); !ok || !row.Offline || row.Title != "saved" {
			t.Fatalf("Where offline: %+v, %v", row, ok)
		}
		if st, err := r.State("unknown"); st != nil || !errors.Is(err, ErrOffline) || time.Since(start) != PongWait {
			t.Fatalf("unknown offline: %+v, %v", st, err)
		}

		next := attachStatePeer(t, r) // that Iridium dials again
		go func() {
			m := <-next.in
			b, _ := json.Marshal(api.SessionState{Session: api.Session{ID: "s1", Title: "fresh"}})
			next.out <- Msg{ID: m.ID, R: []json.RawMessage{b}}
		}()
		if st, err := r.State("s1"); err != nil || st.Title != "fresh" || st.Offline {
			t.Fatalf("after dialing again: %+v, %v", st, err)
		}
	})
}

// A peer that pongs but is slow to answer is waited for, its link kept.
func TestRemoteSlowPeer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := NewRemote("peer")
		a := attachStatePeer(t, r)
		r.Seed(api.SessionState{Session: api.Session{ID: "s1", Title: "saved"}})
		const slow = 20 * time.Second // well past PongWait, within callTimeout
		go func() {
			m := <-a.in
			time.Sleep(slow)
			b, _ := json.Marshal(api.SessionState{Session: api.Session{ID: "s1", Title: "slow"}})
			a.out <- Msg{ID: m.ID, R: []json.RawMessage{b}}
		}()
		start := time.Now()
		st, err := r.State("s1")
		if err != nil || st.Title != "slow" || st.Offline || time.Since(start) != slow {
			t.Fatalf("slow State: %+v, %v after %v", st, err, time.Since(start))
		}
		if a.pings.Load() == 0 {
			t.Fatal("the link was not checked")
		}
		if st, err := r.State("s1"); err != nil || st.Title != "slow" || st.Offline {
			t.Fatalf("cached: %+v, %v", st, err)
		}
		time.Sleep(PingEvery) // and pinged again, idle
		if n := a.pings.Load(); n < 2 || !r.Online() {
			t.Fatalf("after %d pings: online %v", n, r.Online())
		}
	})
}

// slowHello is a Conn whose Sub is followed by a call of r's, begun before the hello is written.
type slowHello struct {
	Conn
	early func()
}

func (c *slowHello) Write(ctx context.Context, m Msg) error {
	if m.Sub != nil && c.early != nil {
		early := c.early
		c.early = nil
		defer func() {
			early()
			time.Sleep(50 * time.Millisecond) // the call has the connection now
		}()
	}
	return c.Conn.Write(ctx, m)
}

// A call made as the connection is taken goes after this Iridium's hello: that Iridium refuses
// one that speaks before it (ErrPeerOld), and the link was cut as an Iridium started.
func TestRemoteHelloBeforeCalls(t *testing.T) {
	r := NewRemote("peer")
	r.Takes, r.Node = []string{TakesIr}, nodeB
	a, b := pipes()
	local := &fake{}
	greeted := make(chan Hello, 1)
	served := make(chan error, 1)
	go func() {
		served <- Serve(t.Context(), a, local, NewFeed(local), hub.New(), peer{greeted: greeted}, nodeA, t.Logf)
	}()
	called := make(chan error, 1)
	wire := &slowHello{Conn: b, early: func() {
		go func() { _, err := r.State("s1"); called <- err }()
	}}
	go func() { _ = r.Attach(t.Context(), wire) }()
	select {
	case <-greeted:
	case err := <-served:
		t.Fatalf("refused: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("no hello")
	}
	select {
	case err := <-called:
		if !errors.Is(err, session.ErrNotFound) {
			t.Fatalf("the call made early: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call made early never answered")
	}
}

// Each hello says its connection's version (Wire): one older (none) is an older Iridium's,
// refused (ErrPeerOld), and B's calls of it say so while it is offline. B, told A's hello (its
// node ID, its release), renames its app of it (OnHello: ErrRenamed), says its own hello all the
// same, for A to do as much, and ends the connection.
func TestHelloNode(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	local := &fake{}
	// A says no Wire: B refuses it.
	a, b := pipes()
	if err := a.Write(ctx, Msg{Hello: &Hello{Methods: Methods(), Gives: []string{TakesIr}, Node: nodeA}}); err != nil {
		t.Fatal(err)
	}
	r := NewRemote("peer")
	r.Takes, r.Node = []string{TakesIr}, nodeB
	if err := r.Attach(ctx, b); !errors.Is(err, ErrPeerOld) {
		t.Fatalf("A's hello of an older connection: %v", err)
	}
	if _, err := r.State("s1"); !errors.Is(err, ErrOffline) || !errors.Is(err, ErrPeerOld) {
		t.Fatalf("a call of the Iridium refused: %v", err)
	}
	// Both say theirs: B is told A's, renames, says its own and ends.
	a, b = pipes()
	served, greeted := make(chan error, 1), make(chan Hello, 1)
	go func() {
		served <- Serve(ctx, a, local, NewFeed(local), hub.New(), peer{greeted: greeted}, nodeA, t.Logf)
	}()
	r = NewRemote("peer")
	r.Takes, r.Node = []string{TakesIr}, nodeB
	told := make(chan Hello, 1)
	r.OnHello = func(h Hello) error { told <- h; return ErrRenamed }
	if err := r.Attach(ctx, b); !errors.Is(err, ErrRenamed) || r.Online() {
		t.Fatalf("renamed: %v, online %v", err, r.Online())
	}
	if h := <-told; h.Node != nodeA || h.Version != version.Version {
		t.Fatalf("A's hello: %+v", h)
	}
	select {
	case h := <-greeted:
		if h.Node != nodeB || h.Version != version.Version {
			t.Fatalf("B's hello: %+v", h)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("B's hello not told A as it renamed")
	}
}
