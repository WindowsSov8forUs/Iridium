package link

// One connection with each Iridium linked (kumo #988, 2026-12-11; docs/link.md "连接"): a WebSocket,
// either side's to dial, carrying yamux streams, each a plain HTTP connection either way. What a
// link does of the other one goes on a stream of it where it is up; the other side's requests come
// in on streams too, served as that Iridium's app's (PeerServer). Its being up is the one way to
// tell whether that Iridium is reached.
//
// Both may dial at once: of two connections the one dialed by the smaller node ID is kept, on both
// sides alike; one dialed again by the same side takes the place of its last.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
)

// PeerPath is where an Iridium dials another for their connection.
const PeerPath = "/v1/internal/link/peer"

// PeerDialerHeader gives both ends the same node ID for choosing between simultaneous dials.
// The receiver still authenticates the connection as the TOKEN's app.
const PeerDialerHeader = "X-Iridium-Peer-Dialer"

// PeerServer is this Iridium serving the requests another one (app here) sends on their
// connection: l gives each stream as a connection, till it ends.
type PeerServer interface {
	ServePeer(app string, l net.Listener)
}

// peerKeepAlive: how often yamux pings a connection (a proxy between closes one silent too long).
var peerKeepAlive = 15 * time.Second

type peerConn struct {
	s      *yamux.Session
	dialer string // the node ID of the side that dialed it
}

// peers is the connections, by the other Iridium's app here.
type peers struct {
	mu    sync.Mutex
	conns map[string]*peerConn
	// next is closed as a connection comes up (and made anew): what waits to dial that Iridium
	// again dials at once (dial, driveSessions).
	next chan struct{}
}

// peerNext is closed as the next connection comes up.
func (m *Manager) peerNext() <-chan struct{} {
	m.peers.mu.Lock()
	defer m.peers.mu.Unlock()
	if m.peers.next == nil {
		m.peers.next = make(chan struct{})
	}
	return m.peers.next
}

// peerDial opens an HTTP stream to the Link named by the transport address (Link.addr).
func (m *Manager) peerDial(ctx context.Context, _, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	id, ok := strings.CutSuffix(host, peerHost)
	if err != nil || !ok {
		return nil, ErrOffline
	}
	l, ok := m.get(id)
	if !ok || l.App == "" {
		return nil, ErrOffline
	}
	return m.PeerDial(ctx, l.App)
}

// transport serves requests to paired Iridiums exclusively over their peer connections.
func (m *Manager) transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = m.peerDial
	t.ForceAttemptHTTP2 = false
	return t
}

func yamuxConfig(logf func(string, ...any)) *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.KeepAliveInterval = peerKeepAlive
	cfg.LogOutput = nil
	cfg.Logger = yamuxLog{logf}
	return cfg
}

type yamuxLog struct{ logf func(string, ...any) }

func (l yamuxLog) Print(v ...any)                 { l.logf("link: connection: %v", v...) }
func (l yamuxLog) Printf(format string, v ...any) { l.logf("link: connection: "+format, v...) }
func (l yamuxLog) Println(v ...any)               { l.logf("link: connection: %v", v...) }

// AttachPeer serves c, a connection with Iridium app here dialed by the node dialer, till it ends
// or another takes its place: client, this side dialed it. Its streams in are served (PeerServer).
func (m *Manager) AttachPeer(app, dialer string, c net.Conn, client bool) error {
	cfg := yamuxConfig(m.logf)
	var s *yamux.Session
	var err error
	if client {
		s, err = yamux.Client(c, cfg)
	} else {
		s, err = yamux.Server(c, cfg)
	}
	if err != nil {
		c.Close()
		return err
	}
	pc := &peerConn{s: s, dialer: dialer}
	m.peers.mu.Lock()
	if m.peers.conns == nil {
		m.peers.conns = map[string]*peerConn{}
	}
	was := m.peers.conns[app]
	if was != nil && !was.s.IsClosed() && was.dialer != dialer && was.dialer < dialer {
		// The one already up wins: this goes.
		m.peers.mu.Unlock()
		s.Close()
		return nil
	}
	m.peers.conns[app] = pc
	next := m.peers.next
	m.peers.next = make(chan struct{})
	m.peers.mu.Unlock()
	if was != nil {
		was.s.Close()
	}
	if next != nil {
		close(next)
	}
	// Idle streams on the last connection go: the next request takes this one.
	m.tr.CloseIdleConnections()
	m.changed()
	if srv, ok := m.local.(PeerServer); ok {
		go srv.ServePeer(app, s)
	}
	<-s.CloseChan()
	m.peers.mu.Lock()
	if m.peers.conns[app] == pc {
		delete(m.peers.conns, app)
	}
	m.peers.mu.Unlock()
	m.tr.CloseIdleConnections()
	m.changed()
	return nil
}

// PeerUp: a connection with Iridium app here is up.
func (m *Manager) PeerUp(app string) bool {
	return m.PeerGone(app) != nil
}

// Peers tells f each connection up: the other Iridium (its app here), and the node that dialed it.
func (m *Manager) Peers(f func(app, dialer string)) {
	m.peers.mu.Lock()
	defer m.peers.mu.Unlock()
	for app, pc := range m.peers.conns {
		if !pc.s.IsClosed() {
			f(app, pc.dialer)
		}
	}
}

// PeerDial opens a stream to Iridium app here, on their connection (ErrOffline: none up).
func (m *Manager) PeerDial(ctx context.Context, app string) (net.Conn, error) {
	m.peers.mu.Lock()
	pc := m.peers.conns[app]
	m.peers.mu.Unlock()
	if pc == nil || pc.s.IsClosed() {
		return nil, ErrOffline
	}
	c, err := pc.s.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOffline, err)
	}
	return c, nil
}

// drivePeer keeps a connection with link id's Iridium up till ctx ends: while one is up (either
// side's) it waits for its end; else it dials, again less and less often as that fails. An
// Iridium with no such route (older) is asked again once a minute.
func (m *Manager) drivePeer(ctx context.Context, id string) {
	said := ""
	for wait := time.Second; ctx.Err() == nil; {
		l, ok := m.get(id)
		if !ok || l.URL == "" {
			return // none to dial: it dials in
		}
		if gone := m.PeerGone(l.App); gone != nil {
			select {
			case <-ctx.Done():
			case <-gone:
			}
			wait = time.Second
			continue
		}
		ws, resp, err := websocket.Dial(ctx, wsURL(l.URL)+PeerPath, &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": {"Bearer " + l.Token}, PeerDialerHeader: {m.local.Node()}}})
		switch {
		case err == nil:
			ws.SetReadLimit(-1)
			if l.App == "" {
				// A manually supplied TOKEN has no pairing response naming the peer.
				var app string
				app, err = m.local.Peer("", l.Name)
				m.peerTaken(id, err)
				if err != nil {
					ws.CloseNow()
					wait = min(wait*2, BackoffMax)
					break
				}
				if !m.change(id, true, func(l *Link) { l.App = app }) {
					ws.CloseNow()
					return
				}
				l.App = app
			}
			said, wait = "", time.Second
			_ = m.AttachPeer(l.App, m.local.Node(), websocket.NetConn(ctx, ws, websocket.MessageBinary), true)
			continue
		case resp != nil && resp.StatusCode == http.StatusNotFound:
			wait = time.Minute // an older Iridium: offline until it upgrades
		default:
			wait = min(wait*2, BackoffMax)
		}
		if ctx.Err() == nil && err.Error() != said {
			said = err.Error()
			m.logf("link %s: connection: %v", id, err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// PeerGone is closed as the connection with Iridium app up now ends; nil: none up.
func (m *Manager) PeerGone(app string) <-chan struct{} {
	if m == nil {
		return nil
	}
	m.peers.mu.Lock()
	defer m.peers.mu.Unlock()
	if pc := m.peers.conns[app]; pc != nil && !pc.s.IsClosed() {
		return pc.s.CloseChan()
	}
	return nil
}

// closePeer ends a connection by its local app ID, regardless of which side dialed it.
func (m *Manager) closePeer(app string) {
	m.peers.mu.Lock()
	pc := m.peers.conns[app]
	m.peers.mu.Unlock()
	if pc != nil {
		pc.s.Close()
	}
}

// closePeers ends every connection (Close).
func (m *Manager) closePeers() {
	m.peers.mu.Lock()
	cs := make([]*peerConn, 0, len(m.peers.conns))
	for _, pc := range m.peers.conns {
		cs = append(cs, pc)
	}
	m.peers.mu.Unlock()
	for _, pc := range cs {
		pc.s.Close()
	}
}
