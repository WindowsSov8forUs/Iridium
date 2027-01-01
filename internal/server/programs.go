package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/installer"
	"github.com/kumoSleeping/iridium/internal/update"
)

// Host Harness installation and maintenance belong to this host's Master (or the local host)
// in person; non-Master admins and cross-Link callers are refused.
func (s *Server) maintenance(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := callerOf(r)
		if !s.inPerson(c) || !s.isMasterCaller(c) {
			s.forbid(w, r, errHarnessMasterOnly)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	}
}

var errHarnessMasterOnly = fault.New(fault.Forbidden, "only Master may manage Harness")

type addonKey struct {
	agent api.Agent
	id    string
}

type programJobs struct {
	mu          sync.Mutex
	engine      *installer.Engine
	rows        map[api.Agent]programState
	addonLatest map[addonKey]string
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

// decorateLocked is row as answered: each addon from npm with the newer version last looked up.
func (p *programJobs) decorateLocked(row programState) programState {
	if len(row.Addons) == 0 {
		return row
	}
	addons := slices.Clone(row.Addons)
	for i := range addons {
		a := &addons[i]
		a.Newer = ""
		if a.Installed && a.Other == "" && a.Version != "" {
			if latest := p.addonLatest[addonKey{row.Agent, a.ID}]; update.Newer(latest, a.Version) {
				a.Newer = latest
			}
		}
	}
	row.Addons = addons
	return row
}

func (p *programJobs) setAddonLatest(a api.Agent, id, latest string) {
	p.mu.Lock()
	if p.addonLatest == nil {
		p.addonLatest = map[addonKey]string{}
	}
	p.addonLatest[addonKey{a, id}] = latest
	p.mu.Unlock()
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
		row = p.decorateLocked(row)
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
	if req.Action == "addon-check" {
		if !installer.SupportsAddon(req.Agent, req.Addon) {
			refuse(w, fault.BadRequest, "unknown addon")
			return
		}
		p := &s.programs
		p.mu.Lock()
		row, ok := p.rows[req.Agent]
		if !ok {
			row = s.startProgramLocked(programRequest{Agent: req.Agent, Action: "detect"})
		}
		engine := p.engine
		p.mu.Unlock()
		if row.Running != "" {
			refuse(w, fault.Busy, "operation in progress")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		latest, err := engine.LatestAddon(ctx, req.Agent, req.Addon)
		cancel()
		if err != nil {
			refuse(w, fault.UpdateFailed, err.Error())
			return
		}
		p.setAddonLatest(req.Agent, req.Addon, latest)
		p.mu.Lock()
		out := p.decorateLocked(p.rows[req.Agent])
		p.mu.Unlock()
		busy, idle := s.m.ProgramUse(req.Agent)
		out.Busy, out.Idle = busy, len(idle)
		reply(w, http.StatusOK, out)
		return
	}
	addonAction := req.Action == "addon-install" || req.Action == "addon-remove" || req.Action == "addon-upgrade"
	if addonAction {
		if !installer.SupportsAddon(req.Agent, req.Addon) {
			refuse(w, fault.BadRequest, "unknown addon")
			return
		}
	} else if req.Addon != "" || !installer.Valid(req.Agent) || !slices.Contains([]string{"check", "upgrade", "reinstall", "install", "uninstall"}, req.Action) {
		refuse(w, fault.BadRequest, "unknown program or action")
		return
	}
	p := &s.programs
	p.mu.Lock()
	if p.rows[req.Agent].Running != "" {
		p.mu.Unlock()
		refuse(w, fault.Busy, "operation in progress")
		return
	}
	row := p.decorateLocked(s.startProgramLocked(req))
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
		var (
			wg       sync.WaitGroup
			cliLat   string
			cliErr   error
			addonMu  sync.Mutex
			addonErr error
		)
		wg.Go(func() {
			cliLat, cliErr = p.engine.Latest(check, row.Info)
		})
		for _, ad := range row.Addons {
			if !ad.Installed || ad.Other != "" {
				continue
			}
			id := ad.ID
			wg.Go(func() {
				lat, e := p.engine.LatestAddon(check, a, id)
				if e != nil {
					addonMu.Lock()
					addonErr = errors.Join(addonErr, e)
					addonMu.Unlock()
					return
				}
				p.setAddonLatest(a, id, lat)
			})
		}
		wg.Wait()
		done()
		if cliErr == nil {
			row.Latest = cliLat
		}
		err = errors.Join(cliErr, addonErr)
		if err == nil {
			row.Checked = time.Now().UnixMilli()
		}
	default:
		publish("preflight")
		previous := row.Changed
		var run func() error
		var target string
		if req.Action == "addon-upgrade" {
			addon := row.Addon(req.Addon)
			if row.Path == "" || addon == nil || addon.Other != "" {
				err = errors.New("unavailable or externally managed addon")
				break
			}
			if !addon.Installed || addon.Version == "" {
				err = errors.New("unsupported addon action or installation state")
				break
			}
			publish("registry")
			check, done := context.WithTimeout(ctx, 15*time.Second)
			target, err = p.engine.LatestAddon(check, a, req.Addon)
			done()
			if err != nil {
				break
			}
			p.setAddonLatest(a, req.Addon, target)
			if !update.Newer(target, addon.Version) {
				break
			}
			// The published row shares its addons, and polls read them: set on a copy.
			row.Addons = slices.Clone(row.Addons)
			row.Addon(req.Addon).Newer = target
		}
		run, err = p.engine.Plan(ctx, row.Info, req.Action, req.Addon)
		if err != nil {
			break
		}
		if req.Addon != "" {
			// Only new sessions load the addon. Leave running and idle sessions alone.
			publish("execute")
			err = run()
			for _, key := range []string{choicesKey(a, ""), choicesMarkKey(a, "")} {
				_ = s.st.ForgetKept(key)
			}
			s.m.ResetProbe(a)
			row.Changed = time.Now().UnixMilli()
			publish("verify")
			inspect()
			addon := row.Addon(req.Addon)
			if err == nil {
				if req.Action == "addon-upgrade" {
					if addon == nil || !addon.Installed || addon.Version == "" || update.Newer(target, addon.Version) {
						got := ""
						if addon != nil {
							got = addon.Version
						}
						err = fmt.Errorf("addon version after upgrade is %q, want %s", got, target)
					}
				} else if addon == nil || addon.Installed != (req.Action == "addon-install") {
					err = fmt.Errorf("unexpected addon state after %s", req.Action)
				}
			}
			if err == nil && (req.Action == "addon-install" || req.Action == "addon-upgrade") {
				s.warmChoices(a)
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
		s.m.ResetProbe(a)
		if row.Changed != previous {
			publish("verify")
			inspect()
			s.invalidateInstalledOffers()
			s.publishAllLinkAccess()
			if err == nil && (row.Path == "") != (req.Action == "uninstall") {
				err = fmt.Errorf("unexpected executable after %s: %s", req.Action, row.Path)
			}
			if err == nil && req.Action != "uninstall" {
				s.warmChoices(a)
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
