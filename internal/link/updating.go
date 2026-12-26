package link

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/sessions"
)

// UpdatingPath is the peer-only route a node calls on its open yamux peer connections right before
// restarting for an update (docs/link.md "对端更新中的重连与提示").
const UpdatingPath = "/v1/internal/link/updating"

// updatingGrace is the single window a peer stays marked as updating before falling back to
// offline. Shared with sessions.ReconnectGrace; overridable in tests.
var updatingGrace = sessions.ReconnectGrace

const updatingNotifyTimeout = 1500 * time.Millisecond

type updatingEntry struct {
	until time.Time
	timer *time.Timer
}

// MarkUpdating marks linked peer app as restarting for an update for one updatingGrace window.
// Both the active peer notice (POST /v1/internal/link/updating) and passive drivePeer fallback
// (handoff.Starting 503) funnel through this single setter.
func (m *Manager) MarkUpdating(app string) {
	m.markUpdatingUntil(app, time.Now().Add(updatingGrace))
}

func (m *Manager) markUpdatingUntil(app string, until time.Time) {
	if !until.After(time.Now()) {
		return
	}
	m.peers.mu.Lock()
	if m.peers.updating == nil {
		m.peers.updating = map[string]*updatingEntry{}
	}
	if old := m.peers.updating[app]; old != nil && old.timer != nil {
		old.timer.Stop()
	}
	entry := &updatingEntry{until: until}
	entry.timer = time.AfterFunc(time.Until(until), func() {
		m.expireUpdating(app, entry)
	})
	m.peers.updating[app] = entry
	pc := m.peers.conns[app]
	offline := pc == nil || pc.s.IsClosed()
	m.peers.mu.Unlock()
	if offline {
		m.changed()
	}
}

func (m *Manager) expireUpdating(app string, entry *updatingEntry) {
	m.peers.mu.Lock()
	if m.peers.updating[app] != entry {
		m.peers.mu.Unlock()
		return
	}
	delete(m.peers.updating, app)
	m.peers.mu.Unlock()
	m.changed()
}

// clearUpdatingLocked drops app's updating window while m.peers.mu is held.
func (m *Manager) clearUpdatingLocked(app string) {
	if old := m.peers.updating[app]; old != nil {
		if old.timer != nil {
			old.timer.Stop()
		}
		delete(m.peers.updating, app)
	}
}

// PeerUpdating reports whether app is currently disconnected within its update-restart window.
func (m *Manager) PeerUpdating(app string) bool {
	m.peers.mu.Lock()
	defer m.peers.mu.Unlock()
	if pc := m.peers.conns[app]; pc != nil && !pc.s.IsClosed() {
		return false
	}
	e := m.peers.updating[app]
	return e != nil && time.Now().Before(e.until)
}

// UpdatingDeadlines returns unexpired updating deadlines to persist across a local restart.
func (m *Manager) UpdatingDeadlines() map[string]time.Time {
	now := time.Now()
	m.peers.mu.Lock()
	defer m.peers.mu.Unlock()
	var out map[string]time.Time
	for app, e := range m.peers.updating {
		if e != nil && e.until.After(now) {
			if out == nil {
				out = make(map[string]time.Time)
			}
			out[app] = e.until
		}
	}
	return out
}

// RestoreUpdating restores unexpired updating deadlines saved before a local restart.
func (m *Manager) RestoreUpdating(until map[string]time.Time) {
	for app, end := range until {
		m.markUpdatingUntil(app, end)
	}
}

// NotifyUpdating tells every currently connected peer over its open yamux session that this node
// is about to restart for an update, then stops outbound redials and closes those peer connections
// so peers transition immediately instead of hanging on keep-alive timeouts or accepting a redial
// from the shutting-down process.
func (m *Manager) NotifyUpdating(ctx context.Context) {
	var apps []string
	m.Peers(func(app, _ string) {
		apps = append(apps, app)
	})
	if len(apps) > 0 {
		nctx, cancel := context.WithTimeout(ctx, updatingNotifyTimeout)
		var wg sync.WaitGroup
		for _, app := range apps {
			wg.Go(func() {
				req, err := http.NewRequestWithContext(nctx, http.MethodPost, "http://"+app+peerAppHost+UpdatingPath, bytes.NewReader([]byte("{}")))
				if err != nil {
					return
				}
				req.Header.Set("Content-Type", "application/json")
				resp, err := m.hc.Do(req)
				if err != nil {
					return
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			})
		}
		wg.Wait()
		cancel()
	}
	m.Close()
}
