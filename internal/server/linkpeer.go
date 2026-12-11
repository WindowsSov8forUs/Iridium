package server

// The connection with each Iridium linked (internal/link peer.go; docs/link.md "连接"): dialed
// here by another Iridium with its own TOKEN, or dialed there by this one; another Iridium's
// requests on it served as its app's, by the same core the TCP address has.

import (
	"errors"
	"net"
	"net/http"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/gate"
)

func (s *Server) peerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/link/peer", s.linkPeerAccept) // link.PeerPath
}

// linkPeerAccept is GET internal/link/peer: another Iridium, by its own TOKEN alone, makes its
// connection with this one, served till it ends.
func (s *Server) linkPeerAccept(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	info, ok := s.gate().Endpoint(c.App)
	if c.agent || c.App == "" || c.Host() || !ok || info.Kind != gate.KindChannel || info.Type != linkAppType || s.links == nil {
		forbid(w, errors.New("another Iridium's own TOKEN only"))
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(-1)
	if err := s.links.AttachPeer(c.App, c.App, websocket.NetConn(r.Context(), ws, websocket.MessageBinary), false); err != nil {
		s.logf("server: connection of app %s: %v", c.App, err)
	}
}

// ServePeer serves the requests Iridium app sends on its connection with this one (l: each
// stream as a connection), as that app's (gate.AsApp), by the core the TCP address has.
func (x linkLocal) ServePeer(app string, l net.Listener) {
	s := x.s
	core := s.peerCore.Load()
	if core == nil {
		l.Close()
		return
	}
	h := *core
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, gate.AsApp(r, app))
	})}
	_ = srv.Serve(l)
}
