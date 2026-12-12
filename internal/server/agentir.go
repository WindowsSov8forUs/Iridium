package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

// An agent's ir goes to the Iridium its turn's call came from (docs/route.md "接缝"): this one,
// or, for a session this one runs for another (B) in a turn B called, B, through the link to it.
// B says it takes it (sessions.TakesIr), as it connects.

// irAt is where an agent's ir goes when its turn's call is another Iridium's (route.Call.Ir).
type irAt interface {
	// Serve serves r at Iridium ir (a link's ID here) as the agent of session (its ID here).
	// False: that Iridium takes none (not linked now); nothing written.
	Serve(w http.ResponseWriter, r *http.Request, ir, session string) bool
	// Takes: Iridium ir takes what (sessions.TakesIr, TakesLinks), as its hello said.
	Takes(ir, what string) bool
	// Name is Iridium ir's own name, which it writes its places with, as its hello said ("" none
	// said).
	Name(ir string) string
	// Greeted: Iridium ir's hello, as it connects.
	Greeted(ir string, h sessions.Hello)
}

// linkIr is irAt over the links: B's answer, sent on with this Iridium's TOKEN for B.
type linkIr struct {
	s *Server
	// hello: by link ID, B's hello as it last connected (sessions.Hello: what it takes of this
	// Iridium, its own name).
	hello *sync.Map
}

func (x linkIr) Takes(ir, what string) bool {
	h, _ := x.hello.Load(ir)
	hi, _ := h.(sessions.Hello)
	return slices.Contains(hi.Takes, what)
}

func (x linkIr) Name(ir string) string {
	h, _ := x.hello.Load(ir)
	hi, _ := h.(sessions.Hello)
	return hi.Name
}

func (x linkIr) Serve(w http.ResponseWriter, r *http.Request, ir, id string) bool {
	if !x.Takes(ir, sessions.TakesIr) || x.s.links == nil {
		return false
	}
	// B's ID for it: "<whose>/<B's ID>" (session.DrivenKey).
	_, there, ok := strings.Cut(x.s.st.Kept(session.DrivenKey+id), "/")
	if !ok || there == "" {
		return false
	}
	return x.s.links.Forward(w, r, ir, there)
}

func (x linkIr) Greeted(ir string, h sessions.Hello) { x.hello.Store(ir, h) }

// Greeted: B's hello, its node ID, what it takes of this Iridium and its own name
// (sessions.Peer): B's app here renamed to its node ID where it is not yet (peerNode:
// sessions.ErrRenamed, the link dialed again by it).
func (p linkPeer) Greeted(h sessions.Hello) error {
	p.s.stood(p.l.App, &h, nil)
	if err := p.s.peerNode(p.l.App, h.Node); err != nil {
		return err
	}
	p.s.ir.Greeted(p.l.ID, h)
	return nil
}

// toCaller serves r where its agent's turn was called (irAt), when that is another Iridium:
// a Satori call of an agent's ir (or one about itself: callerSelf; or one about the terminals
// and computers there: farRoute), in a turn of a call from there. False: served here.
func (s *Server) toCaller(w http.ResponseWriter, r *http.Request) bool {
	c := callerOf(r)
	ir := s.calledAt(c)
	return ir != "" && s.ir.Serve(w, r, ir, c.session)
}

// calledAt is the Iridium (a link's ID) that called c's turn, an agent's, when another one
// (route.Call.Ir) that takes its ir (sessions.TakesIr): where its ir goes (toCaller), and its
// computers are (placeCaller). "": this one.
func (s *Server) calledAt(c caller) string {
	if c.session == "" || !c.byAgent() || s.ir == nil {
		return ""
	}
	call, ok := s.route.WorkChannel(c.session)
	if !ok || call.Ir == "" || !s.ir.Takes(call.Ir, sessions.TakesIr) {
		return ""
	}
	return call.Ir
}

// callerSelf: r is one of Iridium's own routes an agent's ir asks of itself in the channels it is
// in, sent on with its Satori calls (toCaller): GET internal/self, POST
// internal/sessions/<id>/interrupt (the ids, the nicks, the channel's prompt gave it are that
// Iridium's). Not PATCH internal/self: its nick and its card are this Iridium's, which runs it
// (docs/link.md); the other shows what this one gives.
func callerSelf(r *http.Request) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, "/v1/internal/")
	if !ok {
		return false
	}
	if rest == "self" {
		return r.Method == http.MethodGet
	}
	id, ok := strings.CutPrefix(rest, "sessions/")
	id, ok2 := strings.CutSuffix(id, "/interrupt")
	return ok && ok2 && id != "" && !strings.Contains(id, "/") && r.Method == http.MethodPost
}

// callerChannel: r is about a channel (internal/channels/<id>/…) that is none here, nor a session
// here (its face), nor another Iridium's linked here: one of the Iridium that called the turn,
// whose ids the channel's prompt gave its agent; sent on with its Satori calls (toCaller), that
// one deciding as for an agent of its own (its members: it leaves, adds one, sets what wakes it).
func (s *Server) callerChannel(r *http.Request) bool {
	return s.calledAt(callerOf(r)) != "" && s.pathIDAt(r, "/v1/internal/channels/", s.isHere) == idCaller
}

// callerSession matches a session or channel state read which only the calling node can
// answer. withSessionArg has already resolved local prefixes and reported ambiguities.
func (s *Server) callerSession(r *http.Request) bool {
	rest, _ := strings.CutPrefix(r.URL.EscapedPath(), "/v1/internal/sessions/")
	return r.Method == http.MethodGet && !strings.Contains(rest, "/") && s.calledAt(callerOf(r)) != "" &&
		s.pathIDAt(r, "/v1/internal/sessions/", s.isHere) == idCaller
}

// isHere: id is a channel or a session here (one here but not reached now, ErrOffline, is here);
// else the Iridium that called the turn is asked (callerChannel, callerSession).
func (s *Server) isHere(id string) bool {
	if s.ch != nil {
		if _, here := s.ch.Channel(id); here {
			return true
		}
	}
	_, err := s.ss.State(id)
	return !errors.Is(err, session.ErrNotFound)
}

// idAt is where an id an agent's ir names in a turn another Iridium called is (pathIDAt).
type idAt int

const (
	idHere   idAt = iota // this Iridium's, or none: served here
	idNode               // "<node>/<id>", of an Iridium linked here (remoteID): served here, asked there
	idCaller             // neither: the calling Iridium's, whose ids its prompt gave (toCaller)
)

// idAtOf is where id (from a URL path or a Satori request body) lives: this Iridium (stripping
// any "<this node>/" prefix), another Iridium linked here (remoteID), or the Iridium that called
// the turn (idCaller). here reports whether a bare id exists on this Iridium (nil when bare ids
// are not unique across nodes, e.g. guild_id). The one parse shared by pathIDAt and routeSatori.
func (s *Server) idAtOf(id string, here func(id string) bool) (idAt, string) {
	if id == "" {
		return idHere, ""
	}
	if !strings.HasPrefix(id, satori.FolderPrefix) {
		if node, rest, ok := strings.Cut(id, "/"); ok && node != "" && rest != "" && s.isSelf(node) {
			return idHere, rest
		}
	}
	if _, _, node := s.remoteID(id); node {
		return idNode, id
	}
	if here != nil && here(id) {
		return idHere, id
	}
	return idCaller, id
}

// pathIDAt is where the id in r's path after prefix is: its first segment as escaped, unescaped
// ("<node>%2F<id>" whole), resolved by idAtOf.
func (s *Server) pathIDAt(r *http.Request, prefix string, here func(id string) bool) idAt {
	rest, ok := strings.CutPrefix(r.URL.EscapedPath(), prefix)
	seg, _, _ := strings.Cut(rest, "/")
	id, err := url.PathUnescape(seg)
	if !ok || err != nil || id == "" {
		return idHere
	}
	at, _ := s.idAtOf(id, here)
	return at
}

// routeSatori routes a Satori call in a turn another Iridium called, and when kept here strips
// any "<this node>/" prefix from r's JSON body (or upload.create's query channel_id) so the
// local Satori handler serves it here. Returns true when the call goes to the calling Iridium
// (toCaller): when it names no id here or at a node linked here (idAtOf: channel_id,
// _data.channel_id, and a node-prefixed guild_id; bare guild_id and upload.create without query
// channel_id go to the caller).
func (s *Server) routeSatori(r *http.Request) (toCaller bool) {
	if s.calledAt(callerOf(r)) == "" {
		return false
	}
	if r.Method != http.MethodPost {
		return true
	}
	if r.URL.Path == "/v1/upload.create" {
		id := r.URL.Query().Get("channel_id")
		if id == "" {
			return true
		}
		at, local := s.idAtOf(id, s.isHere)
		if at == idCaller {
			return true
		}
		if local != id {
			q := r.URL.Query()
			q.Set("channel_id", local)
			r.URL.RawQuery = q.Encode()
		}
		return false
	}
	var m map[string]json.RawMessage
	if !peekJSON(r, &m) || m == nil {
		return true
	}
	stay, changed := false, false
	check := func(obj map[string]json.RawMessage, key string, here func(string) bool) {
		var id string
		if json.Unmarshal(obj[key], &id) != nil || id == "" {
			return
		}
		at, local := s.idAtOf(id, here)
		if at != idCaller {
			stay = true
		}
		if local != id {
			obj[key], _ = json.Marshal(local)
			changed = true
		}
	}
	check(m, "channel_id", s.isHere)
	check(m, "guild_id", nil)
	var d map[string]json.RawMessage
	if raw, has := m["_data"]; has && json.Unmarshal(raw, &d) == nil && d != nil {
		before := changed
		check(d, "channel_id", s.isHere)
		if changed != before {
			m["_data"], _ = json.Marshal(d)
		}
	}
	if !stay {
		return true
	}
	if changed {
		setJSON(r, m)
	}
	return false
}

// linkAgent is the caller of a request another Iridium (A) sent on for the agent of session id,
// one A runs for this one (irAt at A): A's own TOKEN (id, a linked Iridium's app), and the
// session one this one keeps as that app's. As a local agent's ir is (withAgent, socketHandler):
// the person here its turn is for (actsAs; kumo, 2026-12-09: 谁叫的给谁, 远端和本地一样), their
// computers, their class; a turn of that app's own (farSelf: one A began), as its TOKEN says. Its
// session's either way: what it may do is that session's, a member of the channels it is in;
// via says it runs at A, not here.
func (s *Server) linkAgent(id gate.Identity, sid string) (caller, bool) {
	info, ok := s.gate().Endpoint(id.App)
	if !ok || info.Kind != gate.KindChannel || info.Type != linkAppType {
		return caller{}, false
	}
	if r, ok := s.farOf(sid); !ok || r.App != id.App {
		return caller{}, false
	}
	c := caller{Identity: id, agent: true, session: sid, via: id.App}
	if o, ok := s.actsAs(sid); ok && o.App != id.App {
		c.Identity = o
	}
	c.Identity.Session = sid
	return c, true
}

// peekJSON reads r's JSON body into v and puts it back for what serves r. False: none read.
func peekJSON(r *http.Request, v any) bool {
	if r.Body == nil {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	r.Body = io.NopCloser(bytes.NewReader(b))
	return err == nil && json.Unmarshal(b, v) == nil
}
