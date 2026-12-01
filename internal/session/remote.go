package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/harness"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// Sessions whose agent runs at an executor (docs/exec.md): its holder is relayed into the hold
// directory (remote.Launcher), its transcript mirrored into remote/ there.

// fileRemoteTranscript: where the session's transcript is at the executor, and its mirror here.
const fileRemoteTranscript = "remote-transcript.json"

// fileIRToken: the SHA-256 of the session's own TOKEN, which the ir at its executor sends
// (docs/exec.md "远端的 ir"); a new one each start of its process.
const fileIRToken = "remote-ir-token"

// IRTokenPrefix marks a session's TOKEN, apart from a channel's.
const IRTokenPrefix = "irs_"

type remoteTranscript struct {
	Path  string `json:"path"`  // there
	Local string `json:"local"` // the mirror here
}

// ErrOffline: the session's executor is not connected.
var ErrOffline = harness.ErrOffline

// HoldDir is the hold directory of a holder unit (remote.Hub's Dir).
func (m *Manager) HoldDir(unit string) string {
	return filepath.Join(m.holdRoot(), strings.TrimPrefix(unit, m.o.UnitPrefix))
}

// machine is the executor the session runs at; nil for this machine.
func (h *Hosted) machine() *remote.Machine {
	if h.meta.Machine == "" || h.m.o.Remote == nil {
		return nil
	}
	return h.m.o.Remote.Machine(h.meta.Machine)
}

// viaMachine is the local executor currently running a local session's proc; nil for OS launcher.
func (h *Hosted) viaMachine() *remote.Machine {
	if h.meta.Machine != "" || h.m.o.Remote == nil {
		return nil
	}
	via, _ := h.via.Load().(string)
	if via == "" {
		return nil
	}
	return h.m.o.Remote.Machine(via)
}

// offline: the session runs at an executor not connected now.
func (h *Hosted) offline() bool {
	mc := h.machine()
	if mc == nil {
		mc = h.viaMachine()
	}
	if mc == nil {
		return false
	}
	_, ok := mc.Hello()
	return !ok
}

func (h *Hosted) launcher() platform.Launcher {
	if mc := h.machine(); mc != nil {
		return mc.Launcher()
	}
	if mc := h.viaMachine(); mc != nil {
		return mc.Launcher()
	}
	return h.m.o.Launcher
}

// issueLocalIRToken generates a fresh per-session irs_ token for a local session executed inside a
// local host process; the executor sets IRIDIUM_URL from its own loopback connection address.
func (h *Hosted) issueLocalIRToken(env []string) ([]string, error) {
	tok := IRTokenPrefix + base64.RawURLEncoding.EncodeToString(randomBytes(32))
	if err := os.WriteFile(filepath.Join(h.dir, fileIRToken), []byte(tokenHash(tok)), 0o600); err != nil {
		return nil, err
	}
	return agent.SetEnv(env, "IRIDIUM_TOKEN", tok), nil
}

// groupPath is the folder the session is grouped by: its cwd, or for one at an executor
// "<machine>:<cwd with />", a path no folder here holds.
func groupPath(machine, cwd string) string { return remote.GroupPath(machine, cwd) }

// remoteFor is the executor a new session asks for, by terminal ID or name, checked: connected,
// the agent installed there, cwd a directory there.
func (m *Manager) remoteFor(ctx context.Context, machine string, info agents.Info, cwd string) (*remote.Machine, error) {
	if m.o.Remote == nil {
		return nil, fmt.Errorf("no machine %q", machine)
	}
	mc := m.o.Remote.Find(machine)
	if mc == nil {
		return nil, fmt.Errorf("no machine %q", machine)
	}
	hi, ok := mc.Hello()
	if !ok {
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
	if !remote.IsAbs(hi.Sep, cwd) {
		return nil, fmt.Errorf("not a directory: %q", cwd)
	}
	st, err := mc.Stat(ctx, cwd)
	if err != nil || st.Type != "dir" {
		return nil, fmt.Errorf("not a directory: %q", cwd)
	}
	return mc, nil
}

// ErrAgentOff: the agent is turned off at that app (its page in 应用管理): not started there.
var ErrAgentOff = errors.New("turned off at that app")

// agentOff is ErrAgentOff (wrapped) if agent a is turned off at app machine.
func (m *Manager) agentOff(machine string, a api.Agent) error {
	if m.o.Store == nil {
		return nil
	}
	off, err := m.o.Store.AgentsOff(machine)
	if err != nil {
		return err
	}
	if slices.Contains(off, string(a)) {
		return fmt.Errorf("%w: %s", ErrAgentOff, a)
	}
	return nil
}

// remoteSpawn makes o an agent's launch at mc: its environment, its program and files there.
func (h *Hosted) remoteSpawn(mc *remote.Machine, o *agent.SpawnOptions) error {
	hi, ok := mc.Hello()
	if !ok {
		return ErrOffline
	}
	ai, ok := mc.Agent(string(h.meta.Agent))
	if !ok {
		return fmt.Errorf("%w: %s is not at the machine", agent.ErrNoProgram, h.meta.Agent)
	}
	if err := h.m.agentOff(mc.ID(), h.meta.Agent); err != nil {
		return err
	}
	ctx := h.m.ctx
	info, _ := agents.Get(h.meta.Agent)
	o.Env, o.Program = info.RemoteEnv(hi.Env, ai.Home), ""
	// Its ir (an executor that puts one there): this start's own TOKEN, the last one's void.
	if hi.IRClient {
		tok := IRTokenPrefix + base64.RawURLEncoding.EncodeToString(randomBytes(32))
		if err := os.WriteFile(filepath.Join(h.dir, fileIRToken), []byte(tokenHash(tok)), 0o600); err != nil {
			return err
		}
		o.Env = agent.SetEnv(o.Env, "IRIDIUM_TOKEN", tok)
		if origin := h.m.o.Config.Public.Origin; origin != "" {
			o.Env = agent.SetEnv(o.Env, "IRIDIUM_URL", origin)
		}
	}
	o.Remote = &agent.Remote{
		Argv: ai.Argv, Version: ai.Version, Scope: ai.Scope, Scratch: hi.Scratch,
		Join: func(elem ...string) string { return remote.Join(hi.Sep, elem...) },
		ReadFile: func(path string) ([]byte, error) {
			c, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return mc.ReadFile(c, path, 16<<20)
		},
		WriteFile: func(path string, data []byte) error {
			c, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return mc.WriteFile(c, path, data, true)
		},
	}
	return nil
}

// findRemoteTranscript finds the session's transcript at its executor and mirrors it: the
// mirror's path, "" if the agent wrote none yet. Away, the mirror there is.
func (h *Hosted) findRemoteTranscript(mc *remote.Machine) (string, error) {
	var rt remoteTranscript
	_ = readJSONFile(filepath.Join(h.dir, fileRemoteTranscript), &rt)
	hi, ok := mc.Hello()
	ai, has := mc.Agent(string(h.meta.Agent))
	if !ok || !has {
		return rt.Local, nil
	}
	info, _ := agents.Get(h.meta.Agent)
	if info.FindRemote == nil {
		return "", fmt.Errorf("%s does not run at another machine", info.Name)
	}
	ctx, cancel := context.WithTimeout(h.m.ctx, 30*time.Second)
	defer cancel()
	list := func(kind string) func(dir string) ([]string, error) {
		return func(dir string) ([]string, error) {
			ents, err := mc.List(ctx, dir)
			if wire.IsCode(err, wire.CodeNotFound) {
				return nil, nil
			}
			var names []string
			for _, e := range ents {
				if e.Type == kind {
					names = append(names, e.Name)
				}
			}
			return names, err
		}
	}
	path, err := info.FindRemote(agents.RemoteWhere{
		ID: h.meta.agentID(), Cwd: h.meta.Cwd, Home: ai.Home, User: hi.Home, Env: info.RemoteEnv(hi.Env, ai.Home),
		Join: func(elem ...string) string { return remote.Join(hi.Sep, elem...) },
		List: list("file"), Dirs: list("dir"),
	})
	if err != nil || path == "" {
		return rt.Local, err
	}
	if path != rt.Path {
		rt = remoteTranscript{Path: path, Local: filepath.Join(h.dir, "remote", remote.Base(hi.Sep, path))}
		if err := writeJSON(filepath.Join(h.dir, fileRemoteTranscript), rt); err != nil {
			return "", err
		}
	}
	if err := mc.Mirror(ctx, rt.Path, rt.Local); err != nil {
		if _, serr := os.Stat(rt.Local); serr == nil {
			h.logf("mirroring the transcript: %v", err)
			return rt.Local, nil
		}
		return "", err
	}
	return rt.Local, nil
}

// syncRemote brings the transcript's mirror up to date, at most every second.
func (h *Hosted) syncRemote() {
	mc := h.machine()
	if mc == nil {
		return
	}
	h.mu.Lock()
	due := time.Since(h.mirroredAt) >= time.Second
	if due {
		h.mirroredAt = time.Now()
	}
	h.mu.Unlock()
	if !due {
		return
	}
	var rt remoteTranscript
	if readJSONFile(filepath.Join(h.dir, fileRemoteTranscript), &rt) != nil {
		return // found when first read (transcript)
	}
	if _, ok := mc.Hello(); !ok {
		return
	}
	ctx, cancel := context.WithTimeout(h.m.ctx, 10*time.Second)
	defer cancel()
	if err := mc.Mirror(ctx, rt.Path, rt.Local); err != nil && !errors.Is(err, wire.ErrOffline) {
		h.logf("mirroring the transcript: %v", err)
	}
}

// machineChanged: an executor came or went; its sessions' lamps say so. Gone, what it attached
// goes with it (it attaches it again when it is back).
func (m *Manager) machineChanged(id string) {
	if mc := m.o.Remote.Find(id); mc != nil {
		if _, online := mc.Hello(); !online {
			m.Unattach(FromMachine(id))
		} else {
			// Connected again: its models asked for anew, the probes a daemon left there stopped.
			m.probesAgain(mc.ID())
			m.leftProbes(mc.ID())
		}
	}
	m.mu.Lock()
	var hs []*Hosted
	for _, h := range m.hosted {
		if h.meta.Machine == id {
			hs = append(hs, h)
		}
	}
	m.mu.Unlock()
	for _, h := range hs {
		h.publish()
	}
	if len(hs) > 0 {
		m.publishList()
	}
}

func readJSONFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// SessionToken is the session whose own TOKEN tok is (an ir at its executor or in a local
// in-process agent), and that executor ("local" for a session on this computer), as the gate asks
// (gate.Config.SessionToken); ok false for none.
func (m *Manager) SessionToken(tok string) (machine, session string, ok bool) {
	if !strings.HasPrefix(tok, IRTokenPrefix) {
		return "", "", false
	}
	want := tokenHash(tok)
	m.mu.Lock()
	list := make([]*Hosted, 0, len(m.hosted))
	for _, h := range m.hosted {
		list = append(list, h)
	}
	m.mu.Unlock()
	for _, h := range list {
		b, err := os.ReadFile(filepath.Join(h.dir, fileIRToken))
		if err == nil && subtle.ConstantTimeCompare(b, []byte(want)) == 1 {
			if h.meta.Machine == "" {
				return "local", h.id, true
			}
			return h.meta.Machine, h.id, true
		}
	}
	return "", "", false
}

func tokenHash(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}
