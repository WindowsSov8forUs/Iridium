package remote

import (
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/remote/wire"

	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/version"
)

// Hub is the executors that connect here, one Machine per terminal (by its ID).
type Hub struct {
	// Dir is a holder unit's hold directory (session.Manager's): where a remote holder's mirror is.
	Dir  func(unit string) string
	Logf func(string, ...any)
	// Changed is called when a machine comes or goes.
	Changed func(id string)
	// Denied is called when an executor turns down a file request (fs.*) for path: ctx is the
	// request's. What it returns is the error the request gets instead (nil: the executor's).
	Denied func(ctx context.Context, machine, method, path string) error
	// LocalProcessStart identifies a loopback executor's process by its OS start time.
	// ErrNotExist confirms the process has gone. Other errors leave its state unknown.
	LocalProcessStart func(pid int) (uint64, error)
	// HoldWait: tests only, in place of the waits of a relay taking output an older executor
	// holds back (relay.go unhold) and of its tick; 0: theirs.
	HoldWait time.Duration

	localMu            sync.Mutex // serializes local reconnects with expiry
	localReconnectWait time.Duration

	mu        sync.Mutex
	nameOf    func(id string) string
	machines  map[string]*Machine
	handlers  map[string][]func(machine string, params json.RawMessage)
	onChanged []func(id string)
}

// Handle registers fn to be called with each event named event from an executor (its machine's
// terminal ID). Multiple handlers may be registered for the same event. Called on the connection's
// reading goroutine: it must not wait on the executor. Set before executors connect.
func (h *Hub) Handle(event string, fn func(machine string, params json.RawMessage)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.handlers == nil {
		h.handlers = map[string][]func(string, json.RawMessage){}
	}
	h.handlers[event] = append(h.handlers[event], fn)
}

// OnChanged registers an additional callback invoked when any machine connects or disconnects.
func (h *Hub) OnChanged(fn func(id string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onChanged = append(h.onChanged, fn)
}

func (h *Hub) notifyChanged(id string) {
	if h.Changed != nil {
		h.Changed(id)
	}
	h.mu.Lock()
	cbs := slices.Clone(h.onChanged)
	h.mu.Unlock()
	for _, fn := range cbs {
		fn(id)
	}
}

func (h *Hub) logf(format string, a ...any) {
	if h.Logf != nil {
		h.Logf(format, a...)
		return
	}
	log.Printf(format, a...)
}

// Machine is the executor of terminal id, connected or not.
func (h *Hub) Machine(id string) *Machine {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.machines == nil {
		h.machines = map[string]*Machine{}
	}
	m := h.machines[id]
	if m == nil {
		m = &Machine{hub: h, id: id, relays: map[string]*relay{}, runs: map[string]*Run{}, terms: map[string]TermSink{}, change: make(chan struct{})}
		h.machines[id] = m
	}
	return m
}

// SetNameOf sets how the hub finds a machine by its app's current name. A nil callback
// uses the name it connected with.
func (h *Hub) SetNameOf(f func(id string) string) {
	h.mu.Lock()
	h.nameOf = f
	h.mu.Unlock()
}

// NameOf returns the app's current name, or "" when none is known.
func (h *Hub) NameOf(id string) string {
	h.mu.Lock()
	f := h.nameOf
	h.mu.Unlock()
	if f == nil {
		return ""
	}
	return f(id)
}

// Find is the machine of app ID or name idOrName (any case) that has connected since this side
// started; nil if none. A name is the app's now (SetNameOf), not the one it connected with: one
// renamed is not found by its old name, nor another by the name it had.
func (h *Hub) Find(idOrName string) *Machine {
	h.mu.Lock()
	ms := make([]*Machine, 0, len(h.machines))
	for _, m := range h.machines {
		ms = append(ms, m)
	}
	nameOf := h.nameOf
	h.mu.Unlock()
	var byName *Machine
	for _, m := range ms {
		m.mu.Lock()
		name, seen := m.name, m.hello != nil
		m.mu.Unlock()
		if m.id == idOrName && (seen || nameOf == nil || nameOf(m.id) != "") {
			return m // an app's, connected or not; not one only looked up by an ID of nothing
		}
		if !seen {
			continue
		}
		if nameOf != nil {
			name = nameOf(m.id)
		}
		if name != "" && strings.EqualFold(name, idOrName) {
			byName = m
		}
	}
	return byName
}

// Online lists the machines connected now, by terminal ID.
func (h *Hub) Online() []string {
	h.mu.Lock()
	ms := make([]*Machine, 0, len(h.machines))
	for _, m := range h.machines {
		ms = append(ms, m)
	}
	h.mu.Unlock()
	var out []string
	for _, m := range ms {
		if _, ok := m.Hello(); ok {
			out = append(out, m.id)
		}
	}
	return out
}

// Serve takes an executor's connection for terminal id (named name), until it ends. A newer
// connection of the same terminal replaces it.
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, id, name string) {
	h.serve(w, r, id, name, false)
}

// ServeLocal takes a local-credential executor connection on this computer (zero pairing): its
// agents are always treated as the host's own (m.local = true). An executor with a TOKEN is
// another computer, whatever machine it says it is on (docs/node.md "名字": no same-machine
// detection).
func (h *Hub) ServeLocal(w http.ResponseWriter, r *http.Request, id, name string) {
	h.serve(w, r, id, name, true)
}

func (h *Hub) serve(w http.ResponseWriter, r *http.Request, id, name string, forceLocal bool) {
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	c := wire.NewConn(ws)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	helloed := make(chan *wire.Hello)
	ready := make(chan struct{})
	var m *Machine
	c.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if method != "hello" {
			return nil, &wire.Error{Code: wire.CodeUnsupported, Message: method}
		}
		var hi wire.Hello
		if err := json.Unmarshal(params, &hi); err != nil {
			return nil, &wire.Error{Code: wire.CodeBadRequest, Message: err.Error()}
		}
		if hi.Protocol != wire.Protocol {
			return nil, &wire.Error{Code: wire.CodeUnsupported, Message: fmt.Sprintf("protocol %d; this side speaks %d", hi.Protocol, wire.Protocol)}
		}
		if hi.Sep != "/" && hi.Sep != `\` {
			return nil, &wire.Error{Code: wire.CodeBadRequest, Message: "sep must be / or \\"}
		}
		select {
		case helloed <- &hi:
		case <-ready:
			return nil, &wire.Error{Code: wire.CodeBadRequest, Message: "already said hello"}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		select {
		case <-ready:
			return wire.HelloReply{Name: name, Version: version.Version}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	c.OnEvent = func(event string, params json.RawMessage) {
		select {
		case <-ready:
			if current, _ := m.Conn(); current == c {
				m.event(event, params)
			}
		default:
		}
	}
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	select {
	case hi := <-helloed:
		states := make(map[string]wire.HoldState, len(hi.Holds))
		for _, st := range hi.Holds {
			states[st.Hold] = st
		}
		if forceLocal {
			process := h.localProcess(hi.PID)
			h.localMu.Lock()
			m = h.matchLocalMachine(process, states)
			if m == nil {
				m = h.Machine(id)
			}
			m.connect(c, hi, states, name, true, process, ready)
			h.localMu.Unlock()
		} else {
			m = h.Machine(id)
			m.connect(c, hi, states, name, false, localProcess{}, ready)
		}
		h.logf("executor %s (%s): connected, %s %s/%s, %d holders", name, m.id, hi.Program, hi.OS, hi.Arch, len(hi.Holds))
		h.notifyChanged(m.id)
	case <-time.After(30 * time.Second):
		h.logf("executor %s: no hello", name)
		cancel()
		<-done
		return
	case <-done:
		return
	}
	err = <-done
	if m.disconnect(c) {
		h.logf("executor %s (%s): gone: %v", name, m.id, err)
	}
}

type localProcess struct {
	pid   int
	start uint64
}

func (h *Hub) localProcess(pid int) localProcess {
	if h.LocalProcessStart != nil && pid > 0 {
		if start, err := h.LocalProcessStart(pid); err == nil && start != 0 {
			return localProcess{pid, start}
		}
	}
	return localProcess{}
}

// matchLocalMachine matches a process identity or, without one, an existing holder. Desktop and
// headless executors can connect at the same time. Called with localMu held.
func (h *Hub) matchLocalMachine(process localProcess, states map[string]wire.HoldState) *Machine {
	if process.pid == 0 && len(states) == 0 {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.machines {
		m.mu.Lock()
		if !m.localExec {
			m.mu.Unlock()
			continue
		}
		if process.pid != 0 && m.process.pid != 0 {
			same := process == m.process
			m.mu.Unlock()
			if same {
				return m
			}
			continue
		}
		for _, r := range m.relays {
			if _, ok := states[r.hold()]; ok {
				m.mu.Unlock()
				return m
			}
		}
		m.mu.Unlock()
	}
	return nil
}

// computerCaps are the optional parts of the protocol another computer is taken to speak: its
// command lines (by PowerShell too), its grant, its files in pieces, and idle-hold notifications.
// What a host of agents adds is this computer's own door's alone.
var computerCaps = []string{wire.CapRun, wire.CapRunPS, wire.CapRunSh, wire.CapGrant, wire.CapGrantOnly, wire.CapGrantFiles, wire.CapWritePart, wire.CapWriteScope, wire.CapTerm, wire.CapIdle, wire.CapCU}

// Drop ends executor id's connection, if it has one: its Bot was revoked. Connecting again, its
// TOKEN is turned away before it gets here.
func (h *Hub) Drop(id string) {
	h.mu.Lock()
	m := h.machines[id]
	h.mu.Unlock()
	if m == nil {
		return
	}
	if c, err := m.Conn(); err == nil {
		c.Close()
	}
	// Forgotten unless something still hangs on it (a session's holder relayed through it).
	h.mu.Lock()
	m.mu.Lock()
	if len(m.relays) == 0 {
		delete(h.machines, id)
	}
	m.mu.Unlock()
	h.mu.Unlock()
}

// Machine is one executor: its connection while there is one, and the holders relayed through it.
type Machine struct {
	hub *Hub
	id  string

	mu      sync.Mutex
	name    string
	conn    *wire.Conn
	hello   *wire.Hello
	relays  map[string]*relay   // by unit
	runs    map[string]*Run     // command lines running there (run), by ID
	terms   map[string]TermSink // who hears of each terminal there, by its ID
	cuSinks map[string]*cuSink  // live preview frame streams (cu.frame), by stream ID
	change  chan struct{}       // closed and replaced when the connection comes or goes
	// local: it is on this computer (ServeLocal); localExec: connected via
	// the local loopback credential file; hostAgents: its agents then.
	local      bool
	localExec  bool
	hostAgents []wire.AgentInfo
	process    localProcess
	// idle: the units whose agents idle between turns, as their sessions say (Launcher.Idle);
	// told to the executor (holds.idle) by one sender at a time: idleSending, and idleAgain,
	// told again once it is done.
	idle        map[string]bool
	idleSending bool
	idleAgain   bool
}

// Local is a connected executor on this computer that has cap. When multiple local connections
// exist (e.g. a real app alongside a yielding headless fallback, or a self-tunnelled remote
// connection alongside local-exec), it prefers direct local-exec and non-headless connections.
func (h *Hub) Local(cap string) *Machine {
	h.mu.Lock()
	ms := make([]*Machine, 0, len(h.machines))
	for _, m := range h.machines {
		ms = append(ms, m)
	}
	h.mu.Unlock()
	var best *Machine
	bestScore := -1
	for _, m := range ms {
		m.mu.Lock()
		local := m.local
		localExec := m.localExec
		hi := m.hello
		online := m.conn != nil
		m.mu.Unlock()
		if !local || !online || !m.Has(cap) {
			continue
		}
		score := 0
		if hi != nil && !hi.Headless {
			score += 2
		}
		if localExec {
			score += 1
		}
		if score > bestScore {
			best, bestScore = m, score
		}
	}
	return best
}

// LocalHeadless is a connected headless executor on this computer that has cap; nil if none.
func (h *Hub) LocalHeadless(cap string) *Machine {
	h.mu.Lock()
	ms := make([]*Machine, 0, len(h.machines))
	for _, m := range h.machines {
		ms = append(ms, m)
	}
	h.mu.Unlock()
	for _, m := range ms {
		m.mu.Lock()
		local := m.local
		hi := m.hello
		online := m.conn != nil
		m.mu.Unlock()
		if local && online && hi != nil && hi.Headless && m.Has(cap) {
			return m
		}
	}
	return nil
}

// LocalPIDs are the processes of the executors connected on this computer that said theirs
// (Hello.PID): agents they run in themselves are Iridium's to drive through them.
func (h *Hub) LocalPIDs() map[int]bool {
	h.mu.Lock()
	ms := make([]*Machine, 0, len(h.machines))
	for _, m := range h.machines {
		ms = append(ms, m)
	}
	h.mu.Unlock()
	out := map[int]bool{}
	for _, m := range ms {
		m.mu.Lock()
		if m.local && m.conn != nil && m.hello != nil && m.hello.PID > 0 {
			out[m.hello.PID] = true
		}
		m.mu.Unlock()
	}
	return out
}

// IsLocal: the executor is this computer's own (ServeLocal).
func (m *Machine) IsLocal() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.local
}

// AgentNames are the agents the executor has: those it runs as a machine's, and on this computer
// its host's own.
func (m *Machine) AgentNames() []string {
	var out []string
	if hi, ok := m.Hello(); ok && hi != nil {
		for _, a := range hi.Agents {
			out = append(out, a.Agent)
		}
	}
	m.mu.Lock()
	for _, a := range m.hostAgents {
		if !slices.Contains(out, a.Agent) {
			out = append(out, a.Agent)
		}
	}
	m.mu.Unlock()
	return out
}

// HostAgent is agent a as an executor on this computer has it (its agents are not taken as a
// machine's: Local's).
func (m *Machine) HostAgent(a string) (wire.AgentInfo, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.hostAgents {
		if x.Agent == a {
			return x, true
		}
	}
	return wire.AgentInfo{}, false
}

// Notify sends the executor event name; an error if it is not connected.
func (m *Machine) Notify(ctx context.Context, name string, params any) error {
	c, err := m.Conn()
	if err != nil {
		return err
	}
	return c.Notify(ctx, name, params)
}

// ID is the machine's terminal ID.
func (m *Machine) ID() string { return m.id }

// wire.Hello is what the executor said when it connected; ok false while it is not.
func (m *Machine) Hello() (*wire.Hello, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hello, m.conn != nil
}

// Await is Hello, waiting up to wait (or till ctx ends) for the machine to connect if it is not.
func (m *Machine) Await(ctx context.Context, wait time.Duration) (*wire.Hello, bool) {
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		change := m.changed()
		if hi, ok := m.Hello(); ok {
			return hi, true
		}
		select {
		case <-change:
		case <-t.C:
			return m.Hello()
		case <-ctx.Done():
			return m.Hello()
		}
	}
}

// Caps are the optional parts of the protocol the executor said it speaks; nil while it is not
// connected.
func (m *Machine) Caps() []string {
	hi, ok := m.Hello()
	if !ok || hi == nil {
		return nil
	}
	return hi.Caps
}

// Has: the executor is connected and speaks cap (one of wire's Cap…).
func (m *Machine) Has(cap string) bool { return slices.Contains(m.Caps(), cap) }

// Agent is agent a as the executor has it; ok false if not connected or not there.
func (m *Machine) Agent(a string) (wire.AgentInfo, bool) {
	hi, ok := m.Hello()
	if !ok {
		return wire.AgentInfo{}, false
	}
	for _, x := range hi.Agents {
		if x.Agent == a {
			return x, true
		}
	}
	return wire.AgentInfo{}, false
}

func (m *Machine) connect(c *wire.Conn, hi *wire.Hello, states map[string]wire.HoldState, name string, localExec bool, process localProcess, ready chan<- struct{}) {
	local := localExec
	var hostAgents []wire.AgentInfo
	if local {
		// The host already discovers its own agents, but also needs them for local launches.
		hostAgents, hi.Agents = hi.Agents, nil
	} else {
		// Another computer: its files and command lines only. Its agents are its own
		// Iridium's to drive, never this one's (kumo, 2026-12-04).
		if len(hi.Agents) > 0 {
			m.hub.logf("executor %s (%s): another computer: its agents are not taken", name, m.id)
		}
		hi.Agents = nil
		// Nor what an agent's host says it can do (session.attach, personas, dsh.inproc):
		// a computer's own parts alone.
		hi.Caps = slices.DeleteFunc(hi.Caps, func(c string) bool { return !slices.Contains(computerCaps, c) })
	}
	m.mu.Lock()
	old := m.conn
	m.name, m.local, m.localExec, m.hostAgents = name, local, localExec, hostAgents
	// A transient lookup error during a holder-based reconnect does not erase its identity.
	if process.pid != 0 {
		m.process = process
	}
	m.conn, m.hello = c, hi
	close(m.change)
	m.change = make(chan struct{})
	relays := make([]*relay, 0, len(m.relays))
	for _, r := range m.relays {
		relays = append(relays, r)
	}
	close(ready)
	m.mu.Unlock()
	if old != nil {
		go old.Close()
	}
	for _, r := range relays {
		r.connected(c, states)
	}
	m.tellIdle()
}

// setIdle: unit's agent idles between turns (idle) or not, as its session says; the executor is
// told if that changes.
func (m *Machine) setIdle(unit string, idle bool) {
	m.mu.Lock()
	if m.idle[unit] == idle {
		m.mu.Unlock()
		return
	}
	if idle {
		if m.idle == nil {
			m.idle = map[string]bool{}
		}
		m.idle[unit] = true
	} else {
		delete(m.idle, unit)
	}
	m.mu.Unlock()
	m.tellIdle()
}

// tellIdle tells the executor, if it takes it (wire.CapIdle), which of its holds idle now
// (wire.EventIdle): those of the idle units relayed through it. In order, never waited for:
// one sender at a time, which tells it again if it changed meanwhile.
func (m *Machine) tellIdle() {
	m.mu.Lock()
	if m.idleSending {
		m.idleAgain = true
		m.mu.Unlock()
		return
	}
	m.idleSending = true
	m.mu.Unlock()
	go func() {
		for {
			m.sendIdle()
			m.mu.Lock()
			if !m.idleAgain {
				m.idleSending = false
				m.mu.Unlock()
				return
			}
			m.idleAgain = false
			m.mu.Unlock()
		}
	}()
}

func (m *Machine) sendIdle() {
	if !m.Has(wire.CapIdle) {
		return
	}
	m.mu.Lock()
	c := m.conn
	var rs []*relay
	for unit := range m.idle {
		if r := m.relays[unit]; r != nil {
			rs = append(rs, r)
		}
	}
	m.mu.Unlock()
	if c == nil {
		return
	}
	holds := []string{}
	for _, r := range rs {
		holds = append(holds, r.hold())
	}
	slices.Sort(holds)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = c.Notify(ctx, wire.EventIdle, wire.IdleEvent{Holds: holds})
}

// disconnect forgets c if it is the machine's connection; false if a newer one replaced it.
func (m *Machine) disconnect(c *wire.Conn) bool {
	m.mu.Lock()
	if m.conn != c {
		m.mu.Unlock()
		return false
	}
	m.conn = nil
	close(m.change)
	m.change = make(chan struct{})
	localExec, change, process := m.localExec, m.change, m.process
	m.mu.Unlock()
	m.hub.notifyChanged(m.id)
	if localExec {
		go m.watchLocalProcess(change, process)
	}
	return true
}

func (m *Machine) watchLocalProcess(change <-chan struct{}, process localProcess) {
	wait := 45 * time.Second
	if process.pid != 0 {
		wait = 5 * time.Second
	}
	if m.hub.localReconnectWait > 0 {
		wait = m.hub.localReconnectWait
	}
	tick := time.NewTicker(wait)
	defer tick.Stop()
	for {
		select {
		case <-change:
			return
		case <-tick.C:
		}
		m.mu.Lock()
		empty := len(m.relays) == 0
		m.mu.Unlock()
		if empty || process.pid == 0 {
			m.expireLocal(change, "local host disconnected")
			return
		}
		start, err := m.hub.LocalProcessStart(process.pid)
		if errors.Is(err, os.ErrNotExist) || (err == nil && start != 0 && start != process.start) {
			m.expireLocal(change, "local executor process exited")
			return
		}
	}
}

func (m *Machine) expireLocal(change <-chan struct{}, why string) {
	h := m.hub
	h.localMu.Lock()
	defer h.localMu.Unlock()
	m.mu.Lock()
	if m.change != change {
		m.mu.Unlock()
		return
	}
	relays := make([]*relay, 0, len(m.relays))
	for _, r := range m.relays {
		relays = append(relays, r)
	}
	m.mu.Unlock()
	for _, r := range relays {
		r.end(hold.Exit{From: "holder"}, why)
	}
	h.mu.Lock()
	if h.machines[m.id] == m {
		delete(h.machines, m.id)
	}
	h.mu.Unlock()
}

// changed is closed when the connection next comes or goes.
func (m *Machine) changed() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.change
}

// wire.Conn is the connection now, or wire.ErrOffline.
func (m *Machine) Conn() (*wire.Conn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn == nil {
		return nil, wire.ErrOffline
	}
	return m.conn, nil
}

// Call is a request to the executor; wire.ErrOffline while it is not connected.
func (m *Machine) Call(ctx context.Context, method string, params, out any) error {
	c, err := m.Conn()
	if err != nil {
		return err
	}
	err = c.Call(ctx, method, params, out)
	if err != nil && m.hub.Denied != nil && strings.HasPrefix(method, "fs.") && wire.IsCode(err, wire.CodeDenied) {
		var p struct{ Path string }
		if b, merr := json.Marshal(params); merr == nil && json.Unmarshal(b, &p) == nil && p.Path != "" {
			if e := m.hub.Denied(ctx, m.id, method, p.Path); e != nil {
				err = e
			}
		}
	}
	return err
}

// event is an event from the executor: ones channels/discovery handle (Hub.Handle), else for the
// relay of its holder.
func (m *Machine) event(name string, params json.RawMessage) {
	m.hub.mu.Lock()
	fns := slices.Clone(m.hub.handlers[name])
	m.hub.mu.Unlock()
	if len(fns) > 0 {
		// An agent's host's events (Hub.Handle): from one on this computer alone. Another
		// computer drives no agent for this Iridium.
		if m.IsLocal() {
			for _, f := range fns {
				f(m.id, params)
			}
		}
		return
	}
	if name == "run.out" || name == "run.exit" {
		m.runEvent(name, params)
		return
	}
	if name == "term.out" || name == "term.exit" {
		m.termEvent(name, params)
		return
	}
	if name == wire.EventCUFrame {
		m.onCUFrame(params)
		return
	}
	var h wire.HoldParams
	if err := json.Unmarshal(params, &h); err != nil || h.Hold == "" {
		return
	}
	m.mu.Lock()
	var r *relay
	for _, x := range m.relays {
		if x.hold() == h.Hold {
			r = x
			break
		}
	}
	m.mu.Unlock()
	if r == nil {
		return
	}
	switch name {
	case "out":
		var e wire.OutEvent
		if json.Unmarshal(params, &e) == nil {
			r.out(e)
		}
	case "exit":
		var e wire.ExitEvent
		if json.Unmarshal(params, &e) == nil {
			r.exit(e)
		}
	}
}

var errStopped = errors.New("relay stopped") // internal: the relay ends

// ErrNoGrant: the executor takes no grant (an older one): what it may do is set where it runs.
var ErrNoGrant = fault.New(fault.NoGrant, "that computer takes no grant from here: its owner restarts it with --shell or --roots")

// Grant asks the executor for p (wire.GrantParams): it asks the person at its terminal for
// anything wider, so it may take as long as they do. Allowed, its hello says what it has now and
// the pages hear. wire's CodeDenied: declined there.
func (m *Machine) Grant(ctx context.Context, p wire.GrantParams) (wire.Grant, error) {
	var g wire.Grant
	c, err := m.Conn()
	if err != nil {
		return g, err
	}
	if !m.Has(wire.CapGrant) {
		return g, ErrNoGrant
	}
	if err := c.Call(ctx, "grant", p, &g); err != nil {
		return g, err
	}
	m.mu.Lock()
	if m.conn == c && m.hello != nil {
		hi := *m.hello
		hi.Shell, hi.Roots = &g.Shell, g.Roots
		if p.CU != nil {
			if g.CU && !slices.Contains(hi.Caps, wire.CapCU) {
				hi.Caps = append(slices.Clone(hi.Caps), wire.CapCU)
			} else if !g.CU {
				hi.Caps = slices.DeleteFunc(slices.Clone(hi.Caps), func(s string) bool { return s == wire.CapCU })
			}
		}
		m.hello = &hi
	}
	m.mu.Unlock()
	if m.hub.Changed != nil {
		m.hub.Changed(m.id)
	}
	return g, nil
}
