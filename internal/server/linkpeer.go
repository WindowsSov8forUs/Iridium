package server

// The connection with each Iridium linked (internal/link peer.go; docs/link.md "连接"): dialed
// here by another Iridium with its own TOKEN, or dialed there by this one; another Iridium's
// requests on it served as its app's, by the same core the TCP address has.

import (
	"errors"
	"net"
	"net/http"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
)

func (s *Server) peerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/internal/link/peer", s.linkPeerAccept)    // link.PeerPath
	mux.HandleFunc("POST /v1/internal/link/direct", s.linkDirect)     // link.DirectPath
	mux.HandleFunc("POST /v1/internal/link/updating", s.linkUpdating) // link.UpdatingPath
}

// peerApp authenticates a control request that arrived exclusively over an open yamux peer
// connection (ServePeer injects gate.AsApp).
func (s *Server) peerApp(w http.ResponseWriter, r *http.Request) (string, bool) {
	peer := gate.PeerApp(r)
	c := callerOf(r)
	info, ok := s.gate().Endpoint(peer)
	if peer == "" || c.App != peer || c.byAgent() || c.Host() || c.Web() || !ok || !isNode(info) || s.links == nil {
		s.forbid(w, r, errLinkToken)
		return "", false
	}
	return peer, true
}

// linkUpdating records that the linked peer on this authenticated yamux connection is about to
// restart for an update (docs/link.md "对端更新中的重连与提示").
func (s *Server) linkUpdating(w http.ResponseWriter, r *http.Request) {
	peer, ok := s.peerApp(w, r)
	if !ok {
		return
	}
	s.links.MarkUpdating(peer)
	w.WriteHeader(http.StatusNoContent)
}

// linkDirect handles direct-link offers and ask-for-offer notices sent exclusively over an
// authenticated node-to-node peer connection (docs/link.md "连接").
func (s *Server) linkDirect(w http.ResponseWriter, r *http.Request) {
	peer, ok := s.peerApp(w, r)
	if !ok {
		return
	}
	var msg serverlink.DirectMsg
	if !readJSON(w, r, &msg) {
		return
	}
	err := s.links.HandleDirect(peer, msg)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, serverlink.ErrDirectOff):
		refuse(w, fault.DirectOff, err.Error())
	default:
		refuse(w, fault.BadRequest, err.Error())
	}
}

// linkPeerAccept is GET internal/link/peer: another Iridium, by its own TOKEN alone, makes its
// connection with this one, served till it ends.
func (s *Server) linkPeerAccept(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	info, ok := s.gate().Endpoint(c.App)
	if c.agent || c.App == "" || c.Host() || !ok || info.Kind != gate.KindChannel || info.Type != linkAppType || s.links == nil {
		s.forbid(w, r, errLinkToken)
		return
	}
	if s.restarting.Load() {
		startingJSON(w)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(-1)
	// Use the dialer's node ID on both sides, even before its app here is renamed to it.
	dialer := r.Header.Get(serverlink.PeerDialerHeader)
	if !ident.ValidNode(dialer) {
		dialer = c.App
	}
	if err := s.links.AttachPeer(c.App, dialer, websocket.NetConn(r.Context(), ws, websocket.MessageBinary), false); err != nil {
		s.logf("server: connection of app %s: %v", c.App, err)
	}
}

// ServePeer serves the requests Iridium app sends on its connection with this one (l: each
// stream as a connection), as that app's (gate.AsApp), by the core the TCP address has.
func (x linkLocal) ServePeer(app string, l net.Listener) {
	s := x.s
	core := s.peerCore.Load()
	// Authentication can race an app rename. Do not serve a connection attached after it.
	info, ok := s.gate().Endpoint(app)
	if core == nil || !ok || !isNode(info) {
		l.Close()
		return
	}
	h := *core
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, gate.AsApp(r, app))
	})}
	_ = srv.Serve(l)
}
