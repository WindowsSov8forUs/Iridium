package server

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/installer"
)

// Host package installation and permanent storage cleanup belong to Admin[Bash] (or the local
// host) in person, or an agent in a turn of theirs (inPerson).
func (s *Server) maintenance(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r)
		if !s.adminBash(c) {
			s.forbid(w, r, errAdminBashOnly)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	}
}

type programJobs struct {
	mu     sync.Mutex
	engine *installer.Engine
	rows   map[api.Agent]programState
}
type programState struct {
	installer.Info
	Busy    int      `json:"busy"`
	Idle    int      `json:"idle"`
	Running string   `json:"running,omitempty"`
	Log     []string `json:"log,omitempty"`
	Error   string   `json:"error,omitempty"`
	Changed int64    `json:"changed,omitempty"`
	Checked int64    `json:"checked,omitempty"`
}
type programRequest struct {
	Agent    api.Agent `json:"agent"`
	Action   string    `json:"action"`
	Addon    string    `json:"addon,omitempty"`
	StopIdle bool      `json:"stopIdle"`
}

func (s *Server) programList(w http.ResponseWriter, r *http.Request) {
	var rows []programState
	for _, info := range agents.All() {
		a := info.Agent
		p := &s.programs
		p.mu.Lock()
		row, ok := p.rows[a]
		if !ok {
			row = s.startProgramLocked(programRequest{Agent: a, Action: "detect"})
		}
		p.mu.Unlock()
		busy, idle := s.m.ProgramUse(a)
		row.Busy, row.Idle = busy, len(idle)
		rows = append(rows, row)
	}
	reply(w, 200, rows)
}

func (s *Server) programAction(w http.ResponseWriter, r *http.Request) {
	var req programRequest
	if !readJSON(w, r, &req) {
		return
	}
	addonAction := req.Action == "addon-install" || req.Action == "addon-remove"
	if addonAction {
		if !installer.SupportsAddon(req.Agent, req.Addon) {
			fail(w, 400, "unknown addon")
			return
		}
	} else if req.Addon != "" || !installer.Valid(req.Agent) || !slices.Contains([]string{"check", "upgrade", "reinstall", "install", "uninstall"}, req.Action) {
		fail(w, 400, "unknown program or action")
		return
	}
	p := &s.programs
	p.mu.Lock()
	if p.rows[req.Agent].Running != "" {
		p.mu.Unlock()
		fail(w, 409, "operation in progress")
		return
	}
	row := s.startProgramLocked(req)
	p.mu.Unlock()
	reply(w, 202, row)
}

func (s *Server) startProgramLocked(req programRequest) programState {
	p := &s.programs
	if p.engine == nil {
		home, _ := s.hostHome()
		p.engine = installer.New(home, s.m.ShellEnv())
	}
	if p.rows == nil {
		p.rows = map[api.Agent]programState{}
	}
	row := p.rows[req.Agent]
	row.Agent = req.Agent
	row.Running = req.Action
	row.Error = ""
	row.Log = nil
	p.rows[req.Agent] = row
	s.listWG.Go(func() { s.runProgram(req, row) })
	return row
}

func (s *Server) runProgram(req programRequest, row programState) {
	p := &s.programs
	ctx, cancel := context.WithTimeout(s.lctx, 5*time.Minute)
	defer cancel()
	a := req.Agent
	publish := func(stage string) {
		if stage != "" {
			row.Log = append(slices.Clone(row.Log), stage)
		}
		p.mu.Lock()
		p.rows[a] = row
		p.mu.Unlock()
	}
	inspect := func() {
		latest := row.Latest
		row.Info = p.engine.Inspect(ctx, a, s.m.Program(a))
		row.Latest = latest
	}
	inspect()
	var err error
	switch req.Action {
	case "detect":
	case "check":
		publish("registry")
		check, done := context.WithTimeout(ctx, 15*time.Second)
		row.Latest, err = p.engine.Latest(check, row.Info)
		done()
		if err == nil {
			row.Checked = time.Now().UnixMilli()
		}
	default:
		publish("preflight")
		previous := row.Changed
		var run func() error
		run, err = p.engine.Plan(ctx, row.Info, req.Action, req.Addon)
		if err != nil {
			break
		}
		if req.Addon != "" {
			// Only new sessions load the addon. Leave running and idle sessions alone.
			publish("execute")
			err = run()
			publish("verify")
			inspect()
			addon := row.Addon(req.Addon)
			if err == nil && (addon == nil || addon.Installed != (req.Action == "addon-install")) {
				err = fmt.Errorf("unexpected addon state after %s", req.Action)
			}
			break
		}
		err = s.m.Maintain(ctx, a, req.StopIdle, func() error {
			publish("execute")
			err := run()
			for _, key := range []string{choicesKey(a, ""), choicesMarkKey(a, "")} {
				_ = s.st.ForgetKept(key)
			}
			row.Changed = time.Now().UnixMilli()
			return err
		})
		if row.Changed != previous {
			publish("verify")
			inspect()
			if err == nil && (row.Path == "") != (req.Action == "uninstall") {
				err = fmt.Errorf("unexpected executable after %s: %s", req.Action, row.Path)
			}
		}
	}
	row.Running = ""
	if err != nil {
		row.Error = err.Error()
		publish("failed")
		return
	}
	if req.Action == "detect" {
		publish("")
	} else {
		publish("done")
	}
}
