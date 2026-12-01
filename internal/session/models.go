package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/harness"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/remote"
)

// The models an agent offers where a new one would run, before any session of it ran there
// (kumo, 2026-12-01: a Claude added at another computer had no model to pick): asked of the agent
// itself as a session's start asks it, its process started there with no turn and stopped once it
// said them. Through the same holder a session runs in (hold.start at an executor), so every
// executor that can start the agent can be asked; nothing new on the wire. Only on intent
// (someone about to add one there: the page's + or a computer's key pointed at or pressed), never
// because a page is open; a reading asks nothing (start false).

const (
	probeFor     = 45 * time.Second // the most one runs
	probeKeptFor = 10 * time.Minute // what one said is given again for
)

// probeBackoff is how long after its n-th failure in a row (from 1) a probe of a kind at a computer
// is not run again: 1, 5, then 30 minutes. A success, or the computer connecting again, starts over.
func probeBackoff(n int) time.Duration {
	switch {
	case n <= 1:
		return time.Minute
	case n == 2:
		return 5 * time.Minute
	default:
		return 30 * time.Minute
	}
}

// ErrNoProbe: the agent says its models only in a session of its own (agy: session/new's answer),
// which a probe would leave behind there; known once a session of it ran there.
var ErrNoProbe = errors.New("its models are said only in a session")

// ErrNotProbed: nothing is known of the models, and a reading does not ask.
var ErrNotProbed = errors.New("its models not asked for")

type modelProbe struct {
	done    chan struct{}
	at      time.Time
	fails   int // failures in a row, this one's counted
	models  []api.Model
	efforts []string
	err     error
}

func (m *Manager) now() time.Time {
	if m.probeNow != nil {
		return m.probeNow()
	}
	return time.Now()
}

// ProbeModels are the models agent a offers at machine ("": here) and its efforts, as the agent
// says them: dsh's catalog (harness.Models), else its process started there and asked (Claude's
// initialize, Codex's model/list, pi's get_available_models). start false: what one said lately,
// else ErrNotProbed, nothing started. One at a time a place, what it said given again for a while;
// after a failure, the failure at once till its backoff (probeBackoff) is out. Waits until ctx
// ends; the probe goes on without it, for the next one to ask.
func (m *Manager) ProbeModels(ctx context.Context, a api.Agent, machine string, start bool) ([]api.Model, []string, error) {
	if m.ctx.Err() != nil {
		return nil, nil, m.ctx.Err()
	}
	key := string(a) + "\x00" + machine
	m.probeMu.Lock()
	p := m.probes[key]
	fails := 0
	if p != nil {
		select {
		case <-p.done:
			switch {
			case p.err == nil && m.now().Sub(p.at) <= probeKeptFor:
			case p.err != nil && m.now().Sub(p.at) < probeBackoff(p.fails):
			default:
				if p.err != nil {
					fails = p.fails
				}
				p = nil
			}
		default:
		}
	}
	if p == nil && !start {
		m.probeMu.Unlock()
		return nil, nil, ErrNotProbed
	}
	if p == nil {
		if m.probes == nil {
			m.probes = map[string]*modelProbe{}
		}
		p = &modelProbe{done: make(chan struct{})}
		m.probes[key] = p
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			ctx, cancel := context.WithTimeout(m.ctx, probeFor)
			defer cancel()
			models, efforts, err := m.probeModels(ctx, a, machine)
			if err == nil && len(models) == 0 {
				err = errors.New("it named none")
			}
			if err != nil && !errors.Is(err, ErrNoProbe) && !errors.Is(err, ErrNotInstalled) && !errors.Is(err, ErrOffline) && !errors.Is(err, ErrAgentOff) && m.ctx.Err() == nil {
				m.o.Logf("session: the models of %s at %q: %v", a, machine, err)
			}
			p.at, p.models, p.efforts, p.err = m.now(), models, efforts, err
			if err != nil {
				p.fails = fails + 1
			}
			close(p.done)
		}()
	}
	m.probeMu.Unlock()
	if !start {
		select {
		case <-p.done:
		default:
			return nil, nil, ErrNotProbed // asked for now, not waited for
		}
	}
	select {
	case <-p.done:
		return slices.Clone(p.models), slices.Clone(p.efforts), p.err
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
}

// probesAgain forgets what the probes at machine said (a computer connected again: its agents may
// be other ones now), their backoff with it.
func (m *Manager) probesAgain(machine string) {
	m.probeMu.Lock()
	defer m.probeMu.Unlock()
	for k, p := range m.probes {
		if strings.HasSuffix(k, "\x00"+machine) {
			select {
			case <-p.done:
				delete(m.probes, k)
			default:
			}
		}
	}
}

// probeModels is ProbeModels' asking, once.
func (m *Manager) probeModels(ctx context.Context, a api.Agent, machine string) ([]api.Model, []string, error) {
	info, ok := agents.Get(a)
	if !ok {
		return nil, nil, fmt.Errorf("no agent %q", a)
	}
	efforts := []string{}
	if !info.ModelEfforts {
		efforts = slices.Clone(info.Efforts)
	}
	if mo, ok := channelOf[harness.Models](m, a); ok {
		cat, err := mo.Catalog(ctx, machine)
		if err != nil {
			return nil, nil, err
		}
		out := apiModels(cat.Models)
		for i := range out {
			out[i].Default = out[i].Default || (cat.Default != "" && out[i].Value == cat.Default)
		}
		return out, efforts, nil
	}
	// Those that say their models with no session of theirs left behind: Claude writes no
	// transcript before a turn, nor Codex a rollout, nor pi its session file.
	switch a {
	case api.AgentClaude, api.AgentCodex, api.AgentPi:
	default:
		return nil, nil, ErrNoProbe
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	unit := m.o.UnitPrefix + "models-" + hex.EncodeToString(b)
	dir := m.HoldDir(unit)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(dir)
	m.probeMu.Lock()
	if m.probing == nil {
		m.probing = map[string]bool{}
	}
	m.probing[unit] = true
	m.probeMu.Unlock()
	defer func() {
		m.probeMu.Lock()
		delete(m.probing, unit)
		m.probeMu.Unlock()
	}()
	// A probe (SpawnOptions.Probe): no system prompt, nothing written where it runs, its own
	// approval mode (pi's auto: no extension file), no TOKEN for an ir there.
	o := agent.SpawnOptions{Probe: true, Session: newUUID(), Env: agent.UnsetEnv(m.agentEnv(), "IRIDIUM_TOKEN"), Program: m.o.Config.Programs[string(a)], Mode: info.DefaultMode}
	launcher := m.o.Launcher
	if machine == "" {
		o.Cwd, _ = os.UserHomeDir()
	} else {
		// At the other computer: in its home folder, where one added from a channel runs.
		mc, err := m.probeAt(machine, info)
		if err != nil {
			return nil, nil, err
		}
		hi, _ := mc.Hello()
		ai, _ := mc.Agent(string(a))
		o.Cwd, o.Env, o.Program = hi.Home, agent.UnsetEnv(info.RemoteEnv(hi.Env, ai.Home), "IRIDIUM_TOKEN"), ""
		o.Remote = &agent.Remote{
			Argv: ai.Argv, Version: ai.Version, Scope: ai.Scope, Scratch: hi.Scratch,
			Join: func(elem ...string) string { return remote.Join(hi.Sep, elem...) },
			ReadFile: func(path string) ([]byte, error) {
				return mc.ReadFile(ctx, path, 16<<20)
			},
			WriteFile: func(path string, data []byte) error {
				return mc.WriteFile(ctx, path, data, true)
			},
		}
		launcher = mc.Launcher()
	}
	said := make(chan agent.Hello, 1)
	drv := m.newDriver(a, func(e agent.Event) {
		if h, ok := e.(agent.Hello); ok {
			select {
			case said <- h:
			default:
			}
		}
	})
	spec, err := drv.Spawn(o)
	if err != nil {
		return nil, nil, err
	}
	spec.StopGraceMS = 1000
	if err := hold.Prepare(dir, spec); err != nil {
		return nil, nil, err
	}
	u := platform.Unit{
		Name:        unit,
		Argv:        []string{m.o.Exe, "hold", dir},
		StopPost:    []string{m.o.Exe, "hold", "--stop-post", dir},
		StopTimeout: 10 * time.Second,
	}
	if err := launcher.Start(ctx, u); err != nil {
		return nil, nil, err
	}
	in := hold.NewInput(dir)
	defer func() {
		// Stopped, and its end waited for: its files go with it.
		in.Close()
		stop, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = launcher.Stop(stop, unit)
		for stop.Err() == nil {
			if e, _ := hold.ReadExit(dir); e != nil {
				break
			}
			if st, err := launcher.State(stop, unit); err == nil && !st.Exists {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	for deadline := time.Now().Add(10 * time.Second); !in.Ready(); time.Sleep(20 * time.Millisecond) {
		if e, _ := hold.ReadExit(dir); e != nil || time.Now().After(deadline) || ctx.Err() != nil {
			break
		}
	}
	drv.Attach(in.WriteLine, 1)
	defer drv.Detach()
	tail := hold.NewTail(filepath.Join(dir, hold.FileOutLog), 0, agents.MaxLine)
	defer tail.Close()
	feed := func() {
		lines, _ := tail.Read()
		for _, l := range lines {
			if l.Data != nil {
				drv.Feed(l.Data, false)
			}
		}
	}
	for {
		e, _ := hold.ReadExit(dir)
		feed() // after its end is seen: all it wrote
		select {
		case h := <-said:
			return apiModels(h.Models), efforts, nil
		default:
		}
		if e != nil {
			return nil, nil, fmt.Errorf("it %s before it said them: %s", describe(e), errTail(dir))
		}
		select {
		case <-ctx.Done():
			return nil, nil, fmt.Errorf("it did not say them: %w", ctx.Err())
		case <-time.After(m.o.Poll):
		}
	}
}

// probeAt is the executor machine a probe of agent info runs at: connected, the agent there and
// not turned off, of a version that runs from here.
func (m *Manager) probeAt(machine string, info agents.Info) (*remote.Machine, error) {
	if m.o.Remote == nil {
		return nil, fmt.Errorf("no machine %q", machine)
	}
	mc := m.o.Remote.Find(machine)
	if mc == nil {
		return nil, fmt.Errorf("no machine %q", machine)
	}
	if _, ok := mc.Hello(); !ok {
		return nil, fmt.Errorf("%w: %s", ErrOffline, machine)
	}
	if info.FindRemote == nil {
		return nil, fmt.Errorf("%s does not run at another machine yet", info.Name)
	}
	ai, ok := mc.Agent(string(info.Agent))
	if !ok {
		return nil, fmt.Errorf("%w: %s (not at %s)", ErrNotInstalled, info.Name, machine)
	}
	if err := m.agentOff(mc.ID(), info.Agent); err != nil {
		return nil, err
	}
	if !info.RemoteVersionOK(ai.Version) {
		return nil, fmt.Errorf("%s %s at %s: %s or later is needed", info.Name, ai.Version, machine, info.MinRemote)
	}
	return mc, nil
}

// leftProbes stops and clears the probes an earlier daemon left, ended in the middle of one: those
// here (machine ""), or at machine as it connects (its holder taken up from the directory's
// remote.FileRemote).
func (m *Manager) leftProbes(machine string) {
	dirs, _ := filepath.Glob(filepath.Join(m.holdRoot(), "models-*"))
	for _, dir := range dirs {
		unit := m.o.UnitPrefix + filepath.Base(dir)
		m.probeMu.Lock()
		running := m.probing[unit]
		m.probeMu.Unlock()
		var rm struct {
			Machine string `json:"machine"`
		}
		_ = readJSONFile(filepath.Join(dir, remote.FileRemote), &rm)
		if running || rm.Machine != machine {
			continue
		}
		launcher := m.o.Launcher
		if machine != "" {
			mc := m.o.Remote.Find(machine)
			if mc == nil {
				continue
			}
			launcher = mc.Launcher()
		}
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
			defer cancel()
			_ = launcher.Stop(ctx, unit)
			for ctx.Err() == nil {
				if e, _ := hold.ReadExit(dir); e != nil {
					break
				}
				if st, err := launcher.State(ctx, unit); err == nil && !st.Exists {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			os.RemoveAll(dir)
		}()
	}
}

// apiModels are an agent's models as the API gives them.
func apiModels(ms []agent.Model) []api.Model {
	out := make([]api.Model, 0, len(ms))
	for _, m := range ms {
		out = append(out, api.Model{Value: m.Value, Name: m.Name, Description: m.Description, Resolved: m.Resolved, Efforts: slices.Clone(m.Efforts), NoEffort: m.NoEffort, EffortNames: maps.Clone(m.EffortNames), Group: m.Group, Default: m.Default})
	}
	return out
}
