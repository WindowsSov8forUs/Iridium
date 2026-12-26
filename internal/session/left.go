package session

import (
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/store"
)

// What a daemon ending for an update leaves the one started in its place (cmd/iridium, left.go), so
// that it opens no file and asks the store nothing for the sessions whose agent has ended: most a
// daemon has, some five small files and five queries each, 15 s of a start of 24 where the disk's
// cache held none of them (StarFX-GServ, 528 sessions, 2026-12-25). Those whose agent runs, or
// with a message waiting, are not among them: they are read, as every one is after a crash.

// Left are sessions a daemon left (Manager.Left, Options.Left).
type Left []left

// left is an ended session as its directory and the store have it, not what the daemon made of
// that: the next one is of another version, and may make another thing of it. The file they are
// in is not read where the fields are others; one whose meaning changes takes another name.
type left struct {
	Meta    meta      // session.json
	Proc    int       // proc.json
	Via     string    // proc.json
	Exit    hold.Exit // the holder's exit file
	Stopped bool      // the stop file is there
	Said    saidMeta  // said.json
	Stored  stored
}

// stored is what the store, and context.json, have of a session as it is made known.
type stored struct {
	Settings store.Settings
	Ran      string // the model its last turn ran (store.LastModel)
	Rules    []store.AllowRule
	Pick     string // its start key (pickKey)
	Context  *api.ContextSummary
	Tokens   api.InputTokens
}

// Left is what this daemon, its manager closed, leaves of its ended sessions, from memory: reading
// it again would only move the wait to before the restart.
func (m *Manager) Left() Left {
	var out Left
	for _, h := range m.all() {
		via, _ := h.via.Load().(string)
		h.mu.Lock()
		if h.exit != nil && !h.live && !h.starting && !h.restarting && len(h.queue) == 0 && !h.removed.Load() {
			out = append(out, left{
				Meta: h.meta, Proc: h.proc, Via: via, Exit: *h.exit, Stopped: h.stopFile,
				Said: saidMeta{Size: h.said.size, Title: h.said.title, Last: h.said.last},
				Stored: stored{
					Settings: store.Settings{Model: h.meta.Model, Mode: h.meta.Mode, Effort: h.effort, Ultracode: h.ultracode, Preset: h.preset},
					Ran:      h.ran, Rules: h.rules, Pick: h.pick, Context: h.ctxSum, Tokens: h.tokens,
				},
			})
		}
		h.mu.Unlock()
	}
	return out
}
