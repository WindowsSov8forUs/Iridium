package relay

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/store/storetest"
)

// The relay between fakes of its seams: the sessions (fakeSessions: states, records, what each is
// given), Satori's events (told: each told, in order), the rest of Iridium (fakeHost); the
// channels' log and the calls over a store of their own.

// sent is what an agent was given: its input's words and the call they came with.
type sent struct {
	id, input, text string
	call            session.Call
	steer           bool
}

type fakeSessions struct {
	sessions.Sessions // what the relay does not ask is not there
	mu                sync.Mutex
	states            map[string]*api.SessionState
	blocks            map[string][]api.Block
	sent              []sent
	early             []string         // the sessions started ahead (Prestart)
	fail              map[string]error // a session SendAs refuses
	sendHook          func(ctx context.Context, id string) error
	// upload: what a file put where a far session runs does there, whole (UploadPart's pieces
	// put together).
	upload func(id, name string, data []byte) (api.FileRef, error)
	parts  []byte
	// reading: sessions whose record is not read to now yet (InTurn not known).
	reading  map[string]bool
	msgReads map[string]int
}

// InTurn: a fake's state is as the test set it, its record read (relay.SettleMissed settles it
// at once).
func (f *fakeSessions) InTurn(id string) (in, read bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.states[id]
	return ok && st.Status == api.StatusRunning, !f.reading[id]
}

// UploadPart keeps the pieces; at the last, upload is given them.
func (f *fakeSessions) UploadPart(_ context.Context, id, upload, name string, size, offset int64, data []byte, sum string) (api.Upload, error) {
	f.mu.Lock()
	if upload == "" {
		f.parts = nil
	}
	f.parts = append(f.parts, data...)
	whole := f.parts
	f.mu.Unlock()
	if sum == "" {
		return api.Upload{ID: "u"}, nil
	}
	got, err := f.upload(id, name, whole)
	if err != nil {
		return api.Upload{}, err
	}
	return api.Upload{ID: "u", File: &got}, nil
}

func (f *fakeSessions) State(id string) (*api.SessionState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.states[id]
	if !ok {
		return nil, session.ErrNotFound
	}
	c := *st
	return &c, nil
}

// End: as its state says (a fake's record is read as it is set).
func (f *fakeSessions) End(id string) (int64, error) {
	st, err := f.State(id)
	if err != nil {
		return 0, err
	}
	return st.End, nil
}

func (f *fakeSessions) Messages(id string, before, after int64, view api.RecordView) (api.MessagePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.msgReads == nil {
		f.msgReads = map[string]int{}
	}
	f.msgReads[id]++
	if after > 0 {
		return api.MessagePage{End: after}, nil
	}
	return api.MessagePage{Blocks: slices.Clone(f.blocks[id]), End: int64(len(f.blocks[id]) * 10)}, nil
}

func (f *fakeSessions) Full(id, at string) (string, error) { return "", nil }

func (f *fakeSessions) SendAs(ctx context.Context, id, want, text string, call session.Call, steer bool, _ ...agent.Image) (string, bool, error) {
	f.mu.Lock()
	hook := f.sendHook
	f.mu.Unlock()
	if hook != nil {
		if err := hook(ctx, id); err != nil {
			return "", false, err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail[id]; err != nil {
		return "", false, err
	}
	f.sent = append(f.sent, sent{id: id, input: want, text: text, call: call, steer: steer})
	return want, false, nil
}

func (f *fakeSessions) SendIfRunning(context.Context, string, string, assemble.Injection, ...agent.Image) (bool, error) {
	return false, nil
}

func (f *fakeSessions) Prestart(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.early = append(f.early, id)
	return nil
}

func (f *fakeSessions) started() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.early)
}

func (f *fakeSessions) Requeue(context.Context, string, []string) error { return nil }

// IsCommand: /compact is every agent's command.
func (f *fakeSessions) IsCommand(_, text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text)+" ", "/compact ")
}

// given is what session id was given, in order.
func (f *fakeSessions) given(id string) []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []sent
	for _, s := range f.sent {
		if s.id == id {
			out = append(out, s)
		}
	}
	return out
}

// told is one thing told out (Events), in order: what (Live's typ, "whole", "gone", "note",
// "input", "said", "asked", "askover", "failed"), the message.
type told struct {
	what string
	kind string
	m    channel.Message
}

// fakeEvents writes into the log as package satori does and keeps what was told.
type fakeEvents struct {
	log *channel.Service
	mu  sync.Mutex
	all []told
}

func (e *fakeEvents) add(what, kind string, m channel.Message) {
	e.mu.Lock()
	e.all = append(e.all, told{what, kind, m})
	e.mu.Unlock()
}

func (e *fakeEvents) Happened(ch string, by satori.User, text, origin string, ev *channel.Event) int64 {
	m, _, err := e.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: by.ID, Name: by.Name, Kind: channel.KindEvent, Text: text, Origin: origin}, D: channel.Data{Event: ev}})
	if err != nil {
		return 0
	}
	e.add("note", "", m)
	return m.Seq
}

func (e *fakeEvents) Input(ch, id, text string, from satori.User, origin string, of ...channel.Data) (int64, bool) {
	d := append(of, channel.Data{})[0]
	kind := channel.KindUser
	if d.Sent {
		kind = channel.KindSaid
	}
	m, isNew, err := e.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: from.ID, Name: from.Name, Kind: kind, Text: text, Ref: id, Origin: origin}, D: d})
	if err != nil {
		return 0, false
	}
	if isNew {
		e.add("input", "", m)
	}
	return m.Seq, isNew
}

func (e *fakeEvents) Said(ch, session, text, origin string, d channel.Data) (channel.Message, bool) {
	d.Session = session
	m, _, err := e.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: ident.AgentOf(testNode, session), Kind: channel.KindSaid, Text: text, Origin: origin}, D: d})
	if err != nil {
		return channel.Message{}, false
	}
	e.add("said", "", m)
	return m, true
}

func (e *fakeEvents) Live(typ string, m channel.Message, _ bool, _ string) { e.add(typ, "", m) }
func (e *fakeEvents) Whole(m channel.Message, kind, _ string)              { e.add("whole", kind, m) }
func (e *fakeEvents) Gone(m channel.Message, _ string)                     { e.add("gone", "", m) }

func (e *fakeEvents) Asked(ch, session string, a api.Ask, origin string) (int64, bool) {
	m, isNew, err := e.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: ident.AgentOf(testNode, session), Kind: channel.KindAsk, Text: a.Tool, Ref: "ask:" + session + ":" + a.RequestID, Origin: origin}})
	if err != nil {
		return 0, false
	}
	e.add("asked", "", m)
	return m.Seq, isNew
}

func (e *fakeEvents) AskOver(session, request string) {
	for _, ch := range e.log.Of(session) {
		if m, ok := e.log.ByRef(ch, "ask:"+session+":"+request); ok {
			e.add("askover", request, m)
		}
	}
}

func (e *fakeEvents) Failed(chs []string, session, text, origin string) {
	for _, ch := range chs {
		e.add("failed", text, channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Text: text}})
	}
}

// since is what was told from the n-th on.
func (e *fakeEvents) since(n int) []told {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.all[min(n, len(e.all)):])
}

func (e *fakeEvents) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.all)
}

// fakeHost is the rest of Iridium: every agent with ir, no hints, names as given.
type fakeHost struct {
	mu    sync.Mutex
	names []string          // "<ch> <seq> <text>" each Names
	far   map[string]bool   // sessions another Iridium runs
	heard []string          // "<ch> <seq> <member>" each Heard
	known map[string]string // members' names by whole ID (NameOf)
	// openers: who opened each session (Opener); none, not known.
	openers map[string]gate.Identity
	// people: the persons' names "@name" calls (NamesPerson).
	people []string
	// pairs: logins bound across a Link, each to its others (Pairs).
	pairs map[string][]string
	// turns: whose each session's turn going on is (JoinedOrigin: it stays theirs); none, the
	// input's.
	turns    map[string]gate.Identity
	statuses []string
	archived map[string][]deliver.Agent
	// agents: a status tag's targets that are agents (PlanStatus), by name; each is woken.
	agents map[string]bool
	// goesOn: each session's channel its work goes on in past its turn (GoesOn).
	goesOn     map[string]string
	inputState func(session, input string) (string, error)
	noted      map[string]gate.Identity
}

func (h *fakeHost) HasIR(string) bool                 { return true }
func (h *fakeHost) TakeHints(string) ([]string, bool) { return nil, false }
func (h *fakeHost) ChannelName(ch string) string      { return "room " + ch }
func (h *fakeHost) Title(ch string) string            { return ch }
func (h *fakeHost) Mask(text string) string           { return text }
func (h *fakeHost) EndpointName(id string) string     { return id }
func (h *fakeHost) IrNode(ir string) string           { return "node-" + ir }
func (h *fakeHost) Drives(string) string              { return "" }
func (h *fakeHost) Far(id string) (string, bool) {
	if h.far[id] {
		return "east", true
	}
	return "", false
}
func (h *fakeHost) FarCounts(string) (bool, bool)       { return false, false }
func (h *fakeHost) FarGone(string) (string, bool, bool) { return "", false, false }
func (h *fakeHost) ArchivedAgents(ch string) []deliver.Agent {
	return h.archived[ch]
}
func (h *fakeHost) OwnName() string                    { return "here" }
func (h *fakeHost) Same(string) (string, string, bool) { return "", "", false }
func (h *fakeHost) Pairs() map[string][]string         { return h.pairs }
func (h *fakeHost) NameOf(id string) string            { return h.known[id] }
func (h *fakeHost) TriggerWords([]api.Trigger) string  { return "" }
func (h *fakeHost) OnText(ts []api.Trigger) string {
	var b strings.Builder
	for _, t := range ts {
		b.WriteString("\n[woken] " + t.Text)
	}
	return b.String()
}
func (h *fakeHost) InputState(_ context.Context, sid, input string) (string, error) {
	h.mu.Lock()
	fn := h.inputState
	h.mu.Unlock()
	if fn == nil {
		return "unknown", nil
	}
	return fn(sid, input)
}

func (h *fakeHost) NoteInput(_ string, input string, o gate.Identity) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.noted == nil {
		h.noted = map[string]gate.Identity{}
	}
	if _, had := h.noted[input]; had {
		return false
	}
	h.noted[input] = o
	return true
}
func (h *fakeHost) UnnoteInput(input string) {
	h.mu.Lock()
	delete(h.noted, input)
	h.mu.Unlock()
}
func (h *fakeHost) CallBy(c session.Call, o *gate.Identity) session.Call {
	if o != nil {
		c.Who = o.ID()
	}
	return c
}
func (h *fakeHost) Person(author string) (gate.Identity, bool) {
	if author == api.SystemID || strings.Contains(author, ":") {
		return gate.Identity{}, false
	}
	return web(strings.TrimPrefix(author, testNode+"/")), true
}
func (h *fakeHost) Opener(id string) (gate.Identity, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	o, ok := h.openers[id]
	return o, ok
}
func (h *fakeHost) SaidOrigin(string) (gate.Identity, bool) { return gate.Identity{}, false }
func (h *fakeHost) OriginOfInput(string, string, string) (gate.Identity, bool) {
	return gate.Identity{}, false
}
func (h *fakeHost) JoinedOrigin(id string, o gate.Identity) gate.Identity {
	h.mu.Lock()
	defer h.mu.Unlock()
	if x, ok := h.turns[id]; ok {
		return x
	}
	return o
}
func (h *fakeHost) TurnPermLine(string, gate.Identity) string { return "" }
func (h *fakeHost) Unnames(string, int64, []string)           {}
func (h *fakeHost) NamesPerson(text string) bool {
	return slices.ContainsFunc(h.people, func(n string) bool { return strings.Contains(text, "@"+n) })
}
func (h *fakeHost) Spawned(string) *api.Spawned { return nil }
func (h *fakeHost) TellIn(string, string) bool  { return true }
func (h *fakeHost) ReadsChanged(string)         {}
func (h *fakeHost) PlanStatus(ch, sess, _ string, st satori.TurnStatus) StatusPlan {
	to := ""
	if len(st.Waits) > 0 {
		to = st.Waits[0].Name
	}
	plan := StatusPlan{Apply: func(int64) {
		h.mu.Lock()
		h.statuses = append(h.statuses, fmt.Sprintf("%s|%s|%s|%s", ch, sess, st.Need, to))
		h.mu.Unlock()
	}}
	if st.Need == "" && len(st.Waits) == 0 {
		return plan
	}
	var targets []channel.WaitWho
	var wake []string
	for _, w := range st.Waits {
		if h.agents[w.Name] {
			woken := true
			targets = append(targets, channel.WaitWho{ID: testNode + "/agent:" + w.Name, Name: w.Name, Kind: "agent", Woken: &woken, Text: w.Wait})
			wake = append(wake, w.Name)
		} else if w.Name != "" {
			targets = append(targets, channel.WaitWho{Name: w.Name, Kind: "person", Text: w.Wait})
		}
	}
	plan.Wait, plan.Agents = &channel.WaitNote{Text: st.Need, Targets: targets}, wake
	return plan
}
func (h *fakeHost) HandoffNeed(ch, sess string, seq int64, previous, need string) {
	h.mu.Lock()
	h.statuses = append(h.statuses, fmt.Sprintf("%s|%s|%s|fallback", ch, sess, need))
	h.mu.Unlock()
}
func (h *fakeHost) Embed(_, text string) string { return text }
func (h *fakeHost) WaitsChanged(string)         {}
func (h *fakeHost) GoesOn(sess, ch string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.goesOn == nil {
		h.goesOn = map[string]string{}
	}
	h.goesOn[sess] = ch
}

// goingOn is the channel session's work goes on past its turn in, as last told (GoesOn).
func (h *fakeHost) goingOn(sess string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.goesOn[sess]
}
func (h *fakeHost) Heard(ch string, seq int64, _, member, _ string, _ Link) {
	h.mu.Lock()
	h.heard = append(h.heard, fmt.Sprintf("%s %d %s", ch, seq, member))
	h.mu.Unlock()
}

func (h *fakeHost) Names(ch string, seq int64, text, _ string) []string {
	h.mu.Lock()
	h.names = append(h.names, fmt.Sprintf("%s %d %s", ch, seq, text))
	h.mu.Unlock()
	return nil
}

// testNode is the rig's node ID: its people "n1/<login>", its agents "n1/agent:<session>".
const testNode = "n1"

// web is login of this node as the gate makes it.
func web(login string) gate.Identity {
	return gate.Identity{App: testNode, Login: login, Self: testNode}
}

type rig struct {
	t   *testing.T
	st  *store.Store
	log *channel.Service
	ss  *fakeSessions
	ev  *fakeEvents
	h   *fakeHost
	rt  *route.Router
	r   *Relay
}

func newRig(t *testing.T) *rig {
	t.Helper()
	st, err := store.Open(storetest.SeededAs(t, filepath.Join(t.TempDir(), "iridium.db"), testNode))
	if err != nil {
		t.Fatal(err)
	}
	ss := &fakeSessions{states: map[string]*api.SessionState{}, blocks: map[string][]api.Block{}, fail: map[string]error{}}
	log := channel.New(st, ss, t.Logf)
	g := &rig{t: t, st: st, log: log, ss: ss, ev: &fakeEvents{log: log}, h: &fakeHost{}, rt: route.New(st)}
	g.r = New(Deps{Log: log, Sessions: ss, Route: g.rt, Store: st, Events: g.ev, Host: g.h, Logf: t.Logf})
	t.Cleanup(func() { g.r.Close(); st.Close() })
	return g
}

// session makes session id, its record of n blocks.
func (g *rig) session(id string, n int) {
	g.ss.mu.Lock()
	defer g.ss.mu.Unlock()
	g.ss.states[id] = &api.SessionState{Session: api.Session{ID: id, Agent: api.AgentClaude}, End: int64(n * 10)}
	for i := range n {
		g.ss.blocks[id] = append(g.ss.blocks[id], api.Block{At: fmt.Sprintf("%d.0", i*10), Kind: api.BlockKindUser, Text: fmt.Sprintf("m%d", i)})
	}
}

// channel makes channel ch with before messages of a person, and agents (sessions) in it, each
// by its nick (the session's id).
func (g *rig) channel(ch string, before int, agents ...string) {
	g.t.Helper()
	if err := g.log.Create(store.Channel{ID: ch, Cwd: "/w/" + ch}); err != nil {
		g.t.Fatal(err)
	}
	for i := range before {
		if _, _, err := g.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: "n1/u1", Name: "u1", Kind: channel.KindUser, Text: fmt.Sprintf("m%d", i)}}); err != nil {
			g.t.Fatal(err)
		}
	}
	for _, a := range agents {
		if _, ok := g.ss.states[a]; !ok {
			g.session(a, 0)
		}
		if _, err := g.log.Join(ch, a, nil, a, false); err != nil {
			g.t.Fatal(err)
		}
	}
}

// called has turn of session id answer a call of channel ch (its message seq): the call made, the
// input taken by that turn.
func (g *rig) called(id, turn, ch string, seq int64) {
	g.t.Helper()
	in := session.NewInputID()
	if _, err := g.rt.Add(route.Call{Session: id, Input: in, Channel: ch, Seq: seq}); err != nil {
		g.t.Fatal(err)
	}
	g.r.Notice(session.Notice{Session: id, Kind: session.NoticeTaken, Turn: turn, Text: in})
}

// patience is how long a test waits for what comes at once, before it is taken not to come.
const patience = 30 * time.Second

// notice tells the relay n of session id in turn, and waits till it is handled.
func (g *rig) notice(id, turn string, n session.Notice) {
	n.Session, n.Turn = id, turn
	g.r.Notice(n)
	g.r.Settled(patience)
	// What the notice queued for its turns (answers) is done too: an agent's next notice comes
	// after, as a real one's does.
	for deadline := time.Now().Add(patience); g.r.Answering(id) && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
}

// wait waits till ok, at most patience.
func (g *rig) wait(what string, ok func() bool) {
	g.t.Helper()
	for deadline := time.Now().Add(patience); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			g.t.Fatalf("waiting for %s", what)
		}
	}
}

// person is a person's post in channel ch.
func person(ch, text string) Post {
	return Post{Channel: ch, Text: text, Given: text, From: session.From(testNode, "Alice"), User: satori.User{ID: "n1/u1", Name: "Alice"},
		Member: "n1/u1", By: "n1/u1", Origin: web("u1"), May: func(string) error { return nil }}
}
