package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/harness"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// A session of this computer may run through a local executor (a host process connected by this
// computer's own door), its holder relayed into the hold directory
// (remote.Launcher). No session runs at another computer (kumo, 2026-12-04): one that did, by an
// Iridium before, keeps its record as it was mirrored here and is not started again.

// fileRemoteTranscript: where the transcript of a session that ran at another computer was
// there, and its mirror here.
const fileRemoteTranscript = "remote-transcript.json"

// fileIRToken: the SHA-256 of the session's own TOKEN, which the ir in its host process sends; a
// new one each start of its process.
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

// ErrOtherComputer: the session ran at another computer, by an Iridium before this one: its
// record stays, its agent is not started again.
var ErrOtherComputer = errors.New("this session ran at another computer; agents run on Iridium's own computer now")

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

// offline: the session runs through a local executor not connected now.
func (h *Hosted) offline() bool {
	mc := h.viaMachine()
	if mc == nil {
		return false
	}
	_, ok := mc.Hello()
	return !ok
}

func (h *Hosted) launcher() platform.Launcher {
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

// mirroredTranscript is the record of a session that ran at another computer, as it was last
// mirrored here; "" for none.
func (h *Hosted) mirroredTranscript() string {
	var rt remoteTranscript
	_ = readJSONFile(filepath.Join(h.dir, fileRemoteTranscript), &rt)
	if rt.Local == "" {
		return ""
	}
	if _, err := os.Stat(rt.Local); err != nil {
		return ""
	}
	return rt.Local
}

// machineChanged: an executor came or went. A local one (this computer's own door): the lamps
// of the sessions that run through it say so, and gone, what it attached goes with it (it
// attaches it again when it is back). Another computer, connected: what an Iridium before this
// one left running there of a session's agent is stopped, nothing attending to it any more.
func (m *Manager) machineChanged(id string) {
	mc := m.o.Remote.Find(id)
	online := false
	if mc != nil {
		if _, online = mc.Hello(); !online {
			m.Unattach(FromMachine(id))
		}
	}
	m.mu.Lock()
	var hs, left []*Hosted
	for _, h := range m.hosted {
		if via, _ := h.via.Load().(string); via == id && h.meta.Machine == "" {
			hs = append(hs, h)
		}
		if h.meta.Machine == id && online {
			left = append(left, h)
		}
	}
	m.mu.Unlock()
	for _, h := range hs {
		h.publish()
	}
	if len(hs) > 0 {
		m.publishList()
	}
	for _, h := range left {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
			defer cancel()
			if st, err := mc.Launcher().State(ctx, h.unit); err == nil && st.Exists {
				h.logf("ran at another computer: what is left of its agent there is stopped")
				_ = mc.Launcher().Stop(ctx, h.unit)
			}
		}()
	}
}

func readJSONFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// SessionToken is the session whose own TOKEN tok is (the ir of an agent in a local host
// process), as the gate asks (gate.Config.SessionToken): machine is "local"; ok false for none.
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
		if h.meta.Machine != "" {
			continue // ran at another computer: the TOKEN it had there is no session's now
		}
		b, err := os.ReadFile(filepath.Join(h.dir, fileIRToken))
		if err == nil && subtle.ConstantTimeCompare(b, []byte(want)) == 1 {
			return "local", h.id, true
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

// skippedLine: line is the relay's in place of a line of the agent's output held back by an
// executor before v0.2.90 and left out (remote.SkippedType); n its length.
func skippedLine(line []byte) (n int64, ok bool) {
	if !bytes.HasPrefix(line, []byte(`{"type":"`+remote.SkippedType+`"`)) {
		return 0, false
	}
	var v struct {
		Bytes int64 `json:"bytes"`
	}
	if json.Unmarshal(line, &v) != nil {
		return 0, false
	}
	return v.Bytes, true
}

// skipped: a line of n bytes of the agent's output was left out (skippedLine), not its driver's
// to read. The record Iridium keeps itself (agy's) says so where the line would have been: a
// step's result missing with nothing said otherwise; the others' records are their agents' own,
// the line whole in them.
func (h *Hosted) skipped(n int64, replay bool) {
	if !replay {
		h.logf("a line of %d bytes of its output left out at the executor (one before v0.2.90)", n)
	}
	if info, ok := agents.Get(h.meta.Agent); ok && info.OwnRecord {
		h.record(transcript.Entry{Kind: string(api.BlockKindSystem), Event: string(api.SystemEventSkipped), Text: strconv.FormatInt(n, 10)}, false)
	}
}
