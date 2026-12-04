package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/update"
	"github.com/kumoSleeping/iridium/internal/version"
)

// The computers of the apps that run agents or command lines (docs/exec.md "握手"; draft 二「带
// Agent」: no machines apart from apps): what each executor last said of itself (kept in the store,
// so one away is listed too), whether it is connected now, which of its agents are turned off.
// GET /v1/internal/apps lists them with their apps; the pages fetch it again on the carried "terminals".

// WatchMachines follows the executors' coming and going: what they say is kept, the pages hear.
// Called once, after Remote is set and before serving.
func (s *Server) WatchMachines() {
	if s.Remote == nil {
		return
	}
	// Found by its app's name now, not the one it connected with (an app renamed since).
	s.Remote.NameOf = func(id string) string {
		if info, ok := s.gate().Endpoint(id); ok {
			return info.Name
		}
		return ""
	}
	prev := s.Remote.Changed
	s.Remote.Changed = func(id string) {
		if prev != nil {
			prev(id)
		}
		s.machineSeen(id)
	}
	s.watchDenials()
	s.terminalsChanged()
	go s.watchLatency()
}

// SlowRTT: a round trip above it is a slow connection (the page's yellow lamp).
const SlowRTT = 300 * time.Millisecond

// watchLatency tells the pages again when a machine's round trip has moved enough to show: its
// first one on a connection, crossing SlowRTT, or by a quarter and LatencyStep at once. The
// heartbeat measures it every wire.PingEvery; the page shows it by the group's lamp.
func (s *Server) watchLatency() {
	type seen struct {
		c   *wire.Conn
		rtt time.Duration
	}
	last := map[string]seen{}
	for range time.Tick(10 * time.Second) {
		changed := false
		online := s.Remote.Online()
		for id := range last {
			if !slices.Contains(online, id) {
				delete(last, id)
			}
		}
		for _, id := range online {
			mc := s.Remote.Machine(id)
			if mc == nil {
				continue
			}
			c, err := mc.Conn()
			if err != nil || c.RTT() == 0 {
				continue
			}
			if was, now := last[id], c.RTT(); was.c != c || latencyMoved(was.rtt, now) {
				last[id], changed = seen{c, now}, true
			}
		}
		if changed {
			s.terminalsChanged()
		}
	}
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
		m := keptComputer{Computer: api.Computer{OS: hi.OS, Arch: hi.Arch, Program: hi.Program, Home: hi.Home, Sep: hi.Sep, Agents: []api.ExecAgent{}, Shell: hi.ShellOn(), Roots: hi.Roots, Grant: slices.Contains(hi.Caps, wire.CapGrant)}, MachineID: hi.MachineID}
		for _, a := range hi.Agents {
			// Only what Iridium runs at an executor.
			if info, ok := agents.Get(api.Agent(a.Agent)); ok && info.FindRemote != nil {
				m.Agents = append(m.Agents, api.ExecAgent{Agent: a.Agent, Version: a.Version})
			}
		}
		if b, err := json.Marshal(m); err == nil {
			if err := s.st.SetMachine(id, b); err != nil {
				s.logf("server: keeping machine %s: %v", id, err)
			}
		}
		if strings.HasPrefix(hi.Program, desktopProgram) {
			s.ownByApp(id, hi.MachineID)
		}
	}
	s.terminalsChanged()
}

// desktopProgram is how the desktop app's executor says itself in its hello, before its version
// (desktop.prog).
const desktopProgram = "ir-app "

// ownByApp makes computer id, the desktop app's on machine, the login that app is logged in as
// (webapp.Web.AppOn), whoever allowed its pairing: a computer belongs to a person, not a guest or
// guest (kumo, 2026-12-02). With none logged in there, it stays whose it was.
func (s *Server) ownByApp(id, machine string) bool {
	w := s.web()
	if w == nil || machine == "" {
		return false
	}
	login := w.AppOn(machine)
	if login == "" {
		return false
	}
	if info, ok := s.gate().Endpoint(id); !ok || info.Owner == login {
		return false
	}
	if _, err := s.gate().SetOwner(id, login); err != nil {
		s.logf("server: %s's owner, the desktop app's login %s: %v", id, login, err)
		return false
	}
	s.logf("server: %s is %s's, the login its desktop app is on", id, login)
	return true
}

// appLoggedIn: the desktop app on machine logged in as login (webapp.Config.OnAppDevice): the
// computer it joined as already is that login's.
func (s *Server) appLoggedIn(login, machine string) {
	if s.st == nil {
		return
	}
	rows, err := s.st.Machines()
	if err != nil {
		s.logf("server: machines: %v", err)
		return
	}
	changed := false
	for _, r := range rows {
		var k keptComputer
		if json.Unmarshal(r.Info, &k) == nil && k.MachineID == machine && strings.HasPrefix(k.Program, desktopProgram) && s.ownByApp(r.Terminal, machine) {
			changed = true
		}
	}
	if changed {
		s.terminalsChanged()
	}
}

// keptComputer is what the store keeps of an executor: the API's Computer and the machine its
// hello said (a hash, never listed), by which apps on one computer are told (Computer.Under).
type keptComputer struct {
	api.Computer
	MachineID string `json:"machineId,omitempty"`
}

// computers is the computer of each app that has one, by its ID: as it last said, the agents
// turned off there marked, whether it is connected.
// Apps on one computer (one machine) are its connections: the host's own under the host, others
// under the one that paired first (Under).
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
	self := ""
	if s.Remote != nil {
		self = s.Remote.Self
	}
	first := map[string]string{} // machine: the app that paired first there
	machineOf := map[string]string{}
	for _, r := range rows {
		var k keptComputer
		if json.Unmarshal(r.Info, &k) != nil || k.MachineID == "" {
			continue
		}
		machineOf[r.Terminal] = k.MachineID
		if was, ok := first[k.MachineID]; !ok || s.pairedBefore(r.Terminal, was) {
			first[k.MachineID] = r.Terminal
		}
	}
	for _, r := range rows {
		var k keptComputer
		if json.Unmarshal(r.Info, &k) != nil {
			continue
		}
		m := k.Computer
		if id := machineOf[r.Terminal]; id != "" {
			switch {
			case id == self:
				m.Under = api.HostID
			case first[id] != r.Terminal:
				m.Under = first[id]
			}
		}
		m.SeenAt = r.At
		m.Stale = staleExecutor(m.Program, version.Version)
		off, _ := s.st.AgentsOff(r.Terminal)
		for i := range m.Agents {
			m.Agents[i].Off = slices.Contains(off, m.Agents[i].Agent)
			if s.m != nil {
				if st, ok := s.m.AgentComputerState(api.Agent(m.Agents[i].Agent), r.Terminal); ok {
					m.Agents[i].Sync = st.Sync
				}
			}
		}
		if m.Agents == nil {
			m.Agents = []api.ExecAgent{}
		}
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
	if !version.IsRelease(host) || !version.IsRelease(v) || !update.Newer(host, v) {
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
		Online: true, SeenAt: time.Now().UnixMilli(), Shell: true, Program: "iridium " + version.Version}
	if s.m == nil {
		return m
	}
	for _, a := range agents.Describe() {
		if !s.m.Missing(a.Agent) {
			ea := api.ExecAgent{Agent: string(a.Agent)}
			if st, ok := s.m.AgentComputerState(a.Agent, ""); ok {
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
	return info.Kind == gate.KindChannel && !info.Host() && (info.Type == api.TypeComputer || s.st != nil && s.st.HasMachine(info.ID))
}

// putAgents turns agents app {id} carries off or on (PUT /v1/internal/apps/{id}/agents): the ones listed
// off, the rest on. One turned off is not started there, nor offered for new sessions; its sessions
// running go on.
func (s *Server) putAgents(w http.ResponseWriter, r *http.Request) {
	info, ok := s.gate().Find(r.PathValue("id"))
	if !ok || info.Kind != gate.KindChannel || info.Host() {
		refuse(w, http.StatusUnprocessableEntity, "no_such_app", "no such app")
		return
	}
	var req api.AppAgents
	if !readJSON(w, r, &req) {
		return
	}
	off := cleanAgents(req.Off)
	if _, err := s.st.SetAgentsOff(info.ID, off); err != nil {
		s.error(w, err)
		return
	}
	s.logf("server: %s turned off %v at %s", callerOf(r).Name, off, info.Name)
	s.terminalsChanged()
	reply(w, http.StatusOK, api.AppAgents{Off: off})
}

// cleanAgents is a list of agents' names within bounds: short, no repeats, a few.
func cleanAgents(in []string) []string {
	out := []string{}
	for _, a := range in {
		a = truncRunes(strings.TrimSpace(a), 32)
		if a != "" && !slices.Contains(out, a) && len(out) < 16 {
			out = append(out, a)
		}
	}
	return out
}

// agentOff is a refusal if agent a is turned off at app id.
func (s *Server) agentOff(id string, a api.Agent) error {
	if off, _ := s.st.AgentsOff(id); slices.Contains(off, string(a)) {
		name := id
		if info, ok := s.gate().Endpoint(id); ok {
			name = info.Name
		}
		return &access.Denied{Reason: fmt.Sprintf("%s is turned off at %s", a, name)}
	}
	return nil
}

func (s *Server) machineRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /v1/internal/apps/{id}/agents", s.approver(s.putAgents))
	mux.HandleFunc("PUT /v1/internal/apps/{id}/owner", s.approverOr(s.owns("id"), s.putOwner))
	mux.HandleFunc("POST /v1/internal/computers/{id}/grant", s.approverOr(s.owns("id"), s.postGrant))
	mux.HandleFunc("GET /v1/internal/computers/{id}/{agent}/workspaces", s.nonGuestOnly(s.agentWorkspaces))
	mux.HandleFunc("POST /v1/internal/computers/{id}/{agent}/sync", s.nonGuestOnly(s.agentSync))
	mux.HandleFunc("PUT /v1/internal/computers/{id}/{agent}/config", s.approver(s.putAgentConfig))
	mux.HandleFunc("GET /v1/internal/external/sessions", s.panelOnly(s.searchExternal))
	mux.HandleFunc("POST /v1/internal/external/adopt", s.panelOnly(s.adoptExternal))
	// The routes' names before 0.2.60 (machines/{id}/…), answered as computers/{id}/… still.
	mux.Handle("/v1/internal/machines/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/v1/internal/computers/" + strings.TrimPrefix(r.URL.Path, "/v1/internal/machines/")
		r2.URL.RawPath = ""
		mux.ServeHTTP(w, r2)
	}))
}

// putOwner is PUT /v1/internal/apps/{id}/owner: whose computer app {id} is (api.SetOwner).
func (s *Server) putOwner(w http.ResponseWriter, r *http.Request) {
	info, ok := s.gate().Find(r.PathValue("id"))
	if !ok || !s.isComputer(info) {
		refuse(w, http.StatusUnprocessableEntity, "no_such_computer", "no such computer")
		return
	}
	var req api.SetOwner
	if !readJSON(w, r, &req) {
		return
	}
	login := ""
	switch c := callerOf(r); {
	case req.Clear:
	case req.Login != "":
		for _, e := range s.gate().Access().Endpoints {
			if e.Kind == gate.KindPanel && (e.ID == req.Login || strings.EqualFold(e.Name, req.Login)) {
				login = e.ID
				break
			}
		}
		if login == "" {
			refuse(w, http.StatusUnprocessableEntity, "no_such_login", "no such login of ir_web")
			return
		}
		// One who keeps its own computer only (ownComputer) gives it to nobody else.
		if !s.mayApprove(c) && login != c.Login {
			forbid(w, errApprove)
			return
		}
	case c.Web():
		login = c.ID()
	default:
		refuse(w, http.StatusUnprocessableEntity, "no_login", "name the login it is (login), or clear")
		return
	}
	if _, err := s.gate().SetOwner(info.ID, login); err != nil {
		s.gateDone(w, err)
		return
	}
	s.logf("server: %s made %s's owner %q", callerOf(r).Name, info.Name, login)
	s.terminalsChanged()
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}
