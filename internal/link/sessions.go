package link

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/machineid"
	"github.com/kumoSleeping/iridium/internal/revive"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

// SessionsServer is this Iridium serving another's calls of the sessions it runs for it
// (internal/sessions), over the connection it dials there.
type SessionsServer interface {
	ServeSessions(ctx context.Context, l Link, c sessions.Conn) error
}

// KeepAlive: how often the connection is pinged, so that no proxy between takes it for idle
// (one closed every two minutes without, 2026-12-05). No pong within sessions.PongWait: gone,
// dialed again.
var KeepAlive = 30 * time.Second

// Offer is what l shares as login.
func (l Link) Offer(login string) (Offer, bool) { return l.offer(login) }

// driveSessions keeps the sessions connection of link id up till ctx ends. A B with no such
// route (older), or one refused as of another version (sessions.ErrPeerOld, ErrHereOld), is asked
// again less and less often, up to once a minute (each second, it filled both sides' logs); a
// failure is logged once, till it is another or the connection was made.
func (m *Manager) driveSessions(ctx context.Context, id string) {
	srv, ok := m.local.(SessionsServer)
	if !ok {
		return
	}
	said := ""
	for wait := time.Second; ctx.Err() == nil; wait = min(wait*2, time.Minute) {
		l, ok := m.get(id)
		if !ok {
			return
		}
		ws, _, err := websocket.Dial(ctx, wsURL(l.addr())+sessions.Path, &websocket.DialOptions{
			HTTPClient: m.hc, HTTPHeader: http.Header{"Authorization": {"Bearer " + l.Token}, revive.MachineHeader: {machineid.Hash()}}})
		if err == nil {
			ws.SetReadLimit(64 << 20)
			cctx, cancel := context.WithCancel(ctx)
			go func() {
				t := time.NewTicker(KeepAlive)
				defer t.Stop()
				for {
					select {
					case <-cctx.Done():
						return
					case <-t.C:
						pctx, pcancel := context.WithTimeout(cctx, sessions.PongWait)
						if ws.Ping(pctx) != nil {
							pcancel()
							cancel()
							return
						}
						pcancel()
					}
				}
			}()
			err = srv.ServeSessions(cctx, l, &sessions.WS{C: ws})
			cancel()
			ws.CloseNow()
			if !errors.Is(err, sessions.ErrPeerOld) && !errors.Is(err, sessions.ErrHereOld) {
				wait, said = time.Second, ""
			}
		}
		if ctx.Err() == nil && err != nil && err.Error() != said {
			said = err.Error()
			m.logf("link %s: serving sessions to B: %v", id, err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		case <-m.peerNext(): // their connection up: B is back
			wait = time.Second / 2
		}
	}
}
