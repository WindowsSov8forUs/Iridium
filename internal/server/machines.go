package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/update"
	"github.com/kumoSleeping/iridium/internal/version"
)

// The computers of the apps that run agents or command lines (docs/exec.md "握手"; no machines
// apart from apps): what each executor last said of itself (kept in the store,
// so one away is listed too), whether it is connected now, which of its agents are turned off.
// GET /v1/internal/apps lists them with their apps; the pages fetch it again on the carried "terminals".

// WatchMachines follows the executors' coming and going: what they say is kept, the pages hear.
// Called once, after Remote is set and before serving.
func (s *Server) WatchMachines() {
	if s.Remote == nil {
		return
	}
	s.m.SetRemote(s.Remote)
	// Found by its app's name now, not the one it connected with (an app renamed since).
	s.Remote.SetNameOf(func(id string) string {
		if info, ok := s.gate().Endpoint(id); ok {
			return info.Name
		}
		return ""
	})
	prev := s.Remote.Changed
	s.Remote.Changed = func(id string) {
		if prev != nil {
			prev(id)
		}
		s.m.PublishGuilds()
		s.machineSeen(id)
		s.placesChanged(id) // its people at other nodes read it again (binds.go)
	}
	s.watchDenials()
	s.terminalsChanged()
	go s.watchLatency()
}

// SlowRTT: a round trip above it is a slow connection (the page's yellow lamp).
const SlowRTT = 300 * time.Millisecond

// seenRTT is a machine's round trip as the pages were last told it, on that connection.
type seenRTT struct {
	c   *wire.Conn
	rtt time.Duration
}

// watchLatency tells the pages again when a machine's round trip has moved enough to show (tellRTT).
// The heartbeat measures it every wire.PingEvery; the page shows it by the group's lamp.
func (s *Server) watchLatency() {
	told, at := map[string]seenRTT{}, time.Time{}
	for range time.Tick(10 * time.Second) {
		now := map[string]seenRTT{}
		for _, id := range s.Remote.Online() {
			if mc := s.Remote.Machine(id); mc != nil {
				if c, err := mc.Conn(); err == nil && c.RTT() != 0 {
					now[id] = seenRTT{c, c.RTT()}
				}
			}
		}
		if tellRTT(told, now, time.Since(at)) {
			told, at = now, time.Now()
			s.terminalsChanged()
		}
	}
}

// LatencyTold: a round trip that only moved is told no sooner after the last telling. Each has
// every page read all the apps again, and a Mac on Wi-Fi moves three times a minute (2026-12-23).
const LatencyTold = time.Minute

// tellRTT: whether the pages are told the round trips now, since after the last telling: a
// connection's first and one crossing SlowRTT (the lamp's colour) at once, one that moved by a
// quarter and LatencyStep in its time.
func tellRTT(told, now map[string]seenRTT, since time.Duration) bool {
	for id, n := range now {
		was := told[id]
		if was.c != n.c || (was.rtt > SlowRTT) != (n.rtt > SlowRTT) || since >= LatencyTold && latencyMoved(was.rtt, n.rtt) {
			return true
		}
	}
	return false
}

// LatencyStep: a round trip changed by less is not told again.
const LatencyStep = 20 * time.Millisecond

func latencyMoved(was, now time.Duration) bool {
	if (was > SlowRTT) != (now > SlowRTT) {
		return true
	}
	d := now - was
	if d < 0 {
		d = -d
	}
	return d >= LatencyStep && d*4 >= was
}

// machineSeen keeps what executor id said, if it is connected, and tells the pages. One gone
// with its app (Drop) is not found: nothing to keep.
func (s *Server) machineSeen(id string) {
	var hi *wire.Hello
	ok := false
	if mc := s.Remote.Find(id); mc != nil {
		hi, ok = mc.Hello()
	}
	if ok && hi != nil {
		m := keptComputer{Computer: api.Computer{OS: hi.OS, Arch: hi.Arch, Program: hi.Program, Home: hi.Home, Sep: hi.Sep, Agents: []api.ExecAgent{}, Shell: hi.ShellOn(), CU: slices.Contains(hi.Caps, wire.CapCU), Link: hi.Link, ShellModOff: hi.ShellModOff, CUModOff: hi.CUModOff, Roots: hi.Roots, Grant: slices.Contains(hi.Caps, wire.CapGrant), GrantFiles: slices.Contains(hi.Caps, wire.CapGrantFiles)}, MachineID: hi.MachineID}
		if b, err := json.Marshal(m); err == nil {
			if err := s.st.SetMachine(id, b); err != nil {
				s.logf("server: keeping machine %s: %v", id, err)
			}
		}
		// An executor says hello as a computer: its app is one (named among the computers).
		if info, ok := s.gate().Endpoint(id); ok && info.Kind == gate.KindChannel && !info.Host() && !isNode(info) && info.Type != api.TypeComputer {
			if _, err := s.gate().SetType(id, api.TypeComputer); err != nil {
				s.logf("server: computer %s: its type: %v", id, err)
			}
		}
		s.onComputerConnected(id)
	}
	s.terminalsChanged()
}

// machineOf is where the machine a linked Iridium runs at is kept, by its app's ID, as it says it
// each time it connects (revive.MachineHeader).
const machineOf = "machine-of:"

// nodesAtComputers is, for each computer another linked Iridium runs at too, that Iridium's app: one
// machine is one row where machines are picked (docs/access.md). It only joins two rows on the page;
// each keeps its own roster and no right is read from it.
func (s *Server) nodesAtComputers(apps []gate.EndpointInfo) map[string]string {
	said, err := s.st.KeptUnder(machineOf)
	if err != nil || len(said) == 0 {
		return nil
	}
	at := map[string]string{} // by machine; "" several
	for _, e := range apps {
		m := said[machineOf+e.ID]
		if m == "" || e.Type != linkAppType {
			continue
		}
		if _, two := at[m]; two {
			at[m] = ""
		} else {
			at[m] = e.ID
		}
	}
	rows, err := s.st.Machines()
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, r := range rows {
		var k keptComputer
		if json.Unmarshal(r.Info, &k) == nil && k.MachineID != "" && at[k.MachineID] != "" {
			out[r.Terminal] = at[k.MachineID]
		}
	}
	return out
}

// The machine hash is kept for session migration (revive.go) and nodesAtComputers, never for login
// ownership.
type keptComputer struct {
	api.Computer
	MachineID string `json:"machineId,omitempty"`
}

// computers is the computer of each app that has one, by its ID: as it last said, the agents
// turned off there marked, whether it is connected.
func (s *Server) computers() map[string]*api.Computer {
	out := map[string]*api.Computer{}
	if s.st == nil {
		return out
	}
	rows, err := s.st.Machines()
	if err != nil {
		s.logf("server: machines: %v", err)
		return out
	}
	for _, r := range rows {
		var k keptComputer
		if json.Unmarshal(r.Info, &k) != nil {
			continue
		}
		m := k.Computer
		m.SeenAt = r.At
		m.Stale = staleExecutor(m.Program, version.Version)
		// Its agents are its own Iridium's (what one kept before said of them is not shown).
		m.Agents = []api.ExecAgent{}
		m.Online, m.Latency = false, 0
		if s.Remote != nil {
			if mc := s.Remote.Find(r.Terminal); mc != nil {
				_, m.Online = mc.Hello()
				if c, err := mc.Conn(); err == nil && m.Online {
					m.Latency = c.RTT().Milliseconds()
				}
			}
		}
		out[r.Terminal] = &m
	}
	return out
}

// staleExecutor is the release of program (a hello's: "<name> <version>") when it is one of
// Iridium's executors (iridium, ir-app, ir-computer) of an older release than host (this one's);
// "" else.
// One older than v0.2.90 holds back a line of over 1 MiB of an agent's output (relay.go unhold);
// one older than v0.2.91 with no terminal never restarts into its update (QGI, 2026-12-01).
func staleExecutor(program, host string) string {
	name, v, ok := strings.Cut(program, " ")
	if !ok || (name != "iridium" && name != "ir-app" && name != "ir-computer") {
		return ""
	}
	// The hello carries only the remote version. Without its base we cannot
	// label a hash beta stale; the executor checks the host against its own base.
	if !version.IsRelease(host) || !version.IsTagged(v) || !update.Newer(host, v) {
		return ""
	}
	return v
}

// pairedBefore: app a paired before app b (by the ID, paired alike).
func (s *Server) pairedBefore(a, b string) bool {
	ia, _ := s.gate().Endpoint(a)
	ib, _ := s.gate().Endpoint(b)
	if !ia.CreatedAt.Equal(ib.CreatedAt) {
		return ia.CreatedAt.Before(ib.CreatedAt)
	}
	return a < b
}

// hostComputer is the host's own computer: this system, the agents found here, command lines
// on (a person's $ and agents' ir sh run here).
func (s *Server) hostComputer() *api.Computer {
	home, _ := os.UserHomeDir()
	m := &api.Computer{OS: runtime.GOOS, Arch: runtime.GOARCH, Home: home, Sep: string(filepath.Separator), Agents: []api.ExecAgent{},
		Online: true, SeenAt: time.Now().UnixMilli(), Shell: true, CU: s.cu.usable(), Program: "iridium " + version.Version}
	if s.m == nil {
		return m
	}
	for _, a := range agents.Describe() {
		if !s.m.Missing(a.Agent) {
			ea := api.ExecAgent{Agent: string(a.Agent)}
			if st, ok := s.m.AgentComputerState(a.Agent); ok {
				ea.Sync = st.Sync
				ea.PathNeeded = st.PathNeeded
				ea.Path = st.Path
				if st.Version != "" {
					ea.Version = st.Version
				}
			}
			m.Agents = append(m.Agents, ea)
		}
	}
	return m
}

// TerminalsChanged notifies connected web clients that computer/app state changed.
func (s *Server) TerminalsChanged() { s.terminalsChanged() }

// computerOf is app id's computer; nil if it has none.
func (s *Server) computerOf(id string) *api.Computer { return s.computers()[id] }

// isComputer reports whether app info is a computer: it paired as one, or its executor has
// connected.
func (s *Server) isComputer(info gate.EndpointInfo) bool {
	return info.Kind == gate.KindChannel && !info.Host() && info.Type == api.TypeComputer
}

func (s *Server) machineRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/machines/{m}/access", s.machineAccess)
	mux.HandleFunc("PUT /v1/internal/machines/{m}/access/{who}", s.machineAccess)
	mux.HandleFunc("DELETE /v1/internal/machines/{m}/access/{who}", s.machineAccess)
	mux.HandleFunc("PUT /v1/internal/machines/{m}/master", s.machineAccess)
	mux.HandleFunc("PUT /v1/internal/apps/{id}/owner", s.approverOr(s.owns("id"), s.putOwner))
	mux.HandleFunc("POST /v1/internal/computers/{id}/grant", s.ownerOnly(s.postGrant))
	mux.HandleFunc("DELETE /v1/internal/computers/nodes/{node}", s.dropComputerNode)
	mux.HandleFunc("PUT /v1/internal/computers/local/{agent}/config", s.bashPerson(s.putAgentConfig)) // local: api.HostID
	mux.HandleFunc("GET /v1/internal/external/sessions", s.bashPerson(s.searchExternal))
	mux.HandleFunc("POST /v1/internal/external/adopt", s.bashPerson(s.adoptExternal))
}

// putOwner is PUT /v1/internal/apps/{id}/owner: PUT machines/{id}/master by the login's name
// (transferComputer); a computer is never no one's (clear: no login named).
func (s *Server) putOwner(w http.ResponseWriter, r *http.Request) {
	info, ok := s.computerInfo(r.PathValue("id"))
	if !ok {
		refuse(w, fault.NoSuchComputer, "no such computer")
		return
	}
	var req api.SetOwner
	if !readJSON(w, r, &req) {
		return
	}
	list, err := s.st.AccessList(info.ID)
	if err != nil {
		s.error(w, r, err)
		return
	}
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	s.transferMaster(w, r, callerOf(r), roster{MachineAccess: list, machine: info.ID, node: s.self}, req.Login)
}
