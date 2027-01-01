package server

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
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

// helloPrefix keeps the same across a restart: till B connects again, an agent's ir in a turn B
// called still goes back to B (or is told B is not reached), never on its own way as this host.
const helloPrefix = "link-hello:"

func (x linkIr) said(ir string) sessions.Hello {
	if h, ok := x.hello.Load(ir); ok {
		return h.(sessions.Hello)
	}
	var hi sessions.Hello
	if x.s.st == nil || ir == "" || json.Unmarshal([]byte(x.s.st.Kept(helloPrefix+ir)), &hi) != nil {
		return sessions.Hello{}
	}
	h, _ := x.hello.LoadOrStore(ir, hi)
	return h.(sessions.Hello)
}

func (x linkIr) Takes(ir, what string) bool { return slices.Contains(x.said(ir).Takes, what) }

func (x linkIr) Name(ir string) string { return x.said(ir).Name }

func (x linkIr) Serve(w http.ResponseWriter, r *http.Request, ir, id string) bool {
	if !x.Takes(ir, sessions.TakesIr) || x.s.links == nil {
		return false
	}
	l, ok := x.s.links.Get(ir)
	if !ok {
		return false
	}
	c := callerOf(r)
	hops := joinHops(x.s.nextHops(c))
	if c.linkCommand != nil && c.linkCommand.Callback != "" && c.linkCommand.App == linkWhose(l) && c.linkCommand.Session == id {
		termID := c.commandTerm
		r2 := r.Clone(r.Context())
		r2.Header = r.Header.Clone()
		r2.Header.Set(serverlink.CallbackHeader, c.linkCommand.Callback)
		if hops != "" {
			r2.Header.Set(serverlink.HopsHeader, hops)
		}
		return x.s.links.Forward(w, r2, ir, id, func() bool {
			if termID == "" || x.s.terms == nil {
				return false
			}
			t := x.s.terms.Get(termID)
			if t == nil || t.LinkCommand != c.linkCommand {
				return false
			}
			ended, _, _ := t.Ended()
			return !ended && x.s.usesWhole(c, store.Host)
		})
	}
	if !x.s.peerDrives(linkWhose(l), id) {
		return false
	}
	turn := x.s.route.Now(id)
	r2 := r.Clone(r.Context())
	r2.Header = r.Header.Clone()
	r2.Header.Del(serverlink.CallbackHeader)
	if hops != "" {
		r2.Header.Set(serverlink.HopsHeader, hops)
	}
	return x.s.links.Forward(w, r2, ir, id, func() bool {
		return turn != "" && x.s.route.Now(id) == turn && x.s.calledIr(id) == ir && x.s.peerDrives(linkWhose(l), id)
	})
}

func (x linkIr) Greeted(ir string, h sessions.Hello) {
	x.hello.Store(ir, h)
	if x.s.st == nil {
		return
	}
	b, err := json.Marshal(sessions.Hello{Takes: h.Takes, Name: h.Name})
	if err == nil && x.s.st.Kept(helloPrefix+ir) != string(b) {
		err = x.s.st.Keep(helloPrefix+ir, string(b))
	}
	if err != nil {
		x.s.logf("server: keeping %s%s: %v", helloPrefix, ir, err)
	}
}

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
// (calledIr) that takes its ir (sessions.TakesIr): where its ir goes (toCaller), and its
// computers are (placeCaller). "": this one.
func (s *Server) calledAt(c caller) string {
	if c.session == "" || !c.byAgent() || s.ir == nil {
		return ""
	}
	if c.linkCommand != nil {
		if c.linkCommand.Callback == "" {
			return ""
		}
		if l, ok := s.linkOfWhose(c.linkCommand.App); ok && s.ir.Takes(l.ID, sessions.TakesIr) {
			return l.ID
		}
		return ""
	}
	ir := cmp.Or(c.calledBy, s.calledIr(c.session))
	if ir == "" || !s.ir.Takes(ir, sessions.TakesIr) {
		return ""
	}
	return ir
}

// calledIr is the Iridium (a link's ID; "" this one) session id's agent's ir is for now: the one
// that called the turn it is at (route.Router.WorkChannel: one a turn took, or the call held for
// tasks a turn it began itself reports on); in a turn it began itself with no call held (a
// wake-up it set: ScheduleWakeup, a cron, /loop), the one it is run for (drives), which decides
// whose that turn is as for one of its own (kumo, 2026-12-15: 远端和本地一样). At rest: this one.
func (s *Server) calledIr(id string) string {
	if call, ok := s.route.WorkChannel(id); ok {
		return call.Ir
	}
	if s.route.Now(id) == "" {
		return ""
	}
	return s.drives(id)
}

// drives is the link of the Iridium session id is run here for (session.DrivenKey), as a call's
// Ir: "" none, it is this one's own.
func (s *Server) drives(id string) string {
	if whose := s.remoteHolder(id); whose != "" {
		if l, ok := s.linkOfWhose(whose); ok {
			return l.ID
		}
	}
	return ""
}

// callerSelf: r is one of Iridium's own routes an agent's ir asks of itself in the channels it is
// in, sent on with its Satori calls (toCaller): GET internal/self, POST internal/self/ran-away, POST
// internal/sessions/<id>/interrupt (the ids, the nicks, the channel's prompt gave it are that
// Iridium's), what changes internal/apps (their list there is that Iridium's: farApps) and
// internal/pair (a Bot connected), and internal/utils/names (the calling node's pool by default,
// resolving any ?node= against the calling node's links). Not PATCH internal/self: its nick and its card are this
// Iridium's, which runs it (docs/link.md); the other shows what this one gives.
func callerSelf(r *http.Request) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, "/v1/internal/")
	if !ok {
		return false
	}
	if rest == "self" {
		return r.Method == http.MethodGet
	}
	if rest == "self/ran-away" {
		return r.Method == http.MethodPost
	}
	if rest == "apps" || strings.HasPrefix(rest, "apps/") {
		return r.Method != http.MethodGet
	}
	if rest == "pair" || strings.HasPrefix(rest, "pair/") {
		return true
	}
	if rest == "computers/connect" {
		return r.Method == http.MethodPost
	}
	if rest == "utils/names" || rest == "utils/names/groups" {
		return r.Method == http.MethodGet || r.Method == http.MethodPost || r.Method == http.MethodDelete
	}
	id, ok := strings.CutPrefix(rest, "sessions/")
	id, ok2 := strings.CutSuffix(id, "/interrupt")
	return ok && ok2 && id != "" && !strings.Contains(id, "/") && r.Method == http.MethodPost
}

// callerTarget leaves membership moves on the running node until
// nodeMembersAt has checked whether this is a self or teammate move.
func (s *Server) callerTarget(w http.ResponseWriter, r *http.Request) bool {
	const prefix = "/v1/internal/"
	rest, ok := strings.CutPrefix(r.URL.EscapedPath(), prefix)
	kind, tail, target := strings.Cut(rest, "/")
	if !ok || !target || kind != "channels" && kind != "sessions" {
		return false
	}
	c := callerOf(r)
	ir := s.calledAt(c)
	if ir == "" && !s.viaLink(c) {
		return false
	}
	id, sub := pathArg(tail)
	if id == "" {
		return false
	}
	at, _ := s.turnTarget(ir, id, s.isHere)
	if at == idViaCaller && kind == "channels" && (r.Method == http.MethodPost && sub == "members" || r.Method == http.MethodDelete && strings.HasPrefix(sub, "members/")) {
		return false
	}
	return s.serveTarget(w, r, at)
}

// isHere: id is a channel or a session here (one here but not reached now, ErrOffline, is here);
// else the Iridium that called the turn is asked (callerTarget).
func (s *Server) isHere(id string) bool {
	if s.ch != nil {
		if _, here := s.ch.Channel(id); here {
			return true
		}
	}
	_, err := s.ss.State(id)
	return !errors.Is(err, session.ErrNotFound)
}

// idAt identifies an agent request's destination. For mixed IDs, prefer
// a missing link (reject), then local, direct, via the caller, and finally a bare caller ID.
type idAt int

const (
	idUnlinked  idAt = iota // a forwarded target with no direct connection
	idHere                  // this node
	idNode                  // a peer reached from this node
	idViaCaller             // a peer to be reached from the calling node
	idCaller                // a bare ID on the calling node
)

func preferTarget(a, b idAt) idAt {
	for _, at := range [...]idAt{idUnlinked, idHere, idNode, idViaCaller} {
		if a == at || b == at {
			return at
		}
	}
	return idCaller
}

// idAtOf is where id (from a URL path or a Satori request body) lives: this Iridium (stripping
// any "<this node>/" prefix), another Iridium linked here (remoteID), or the Iridium that called
// the turn (idCaller). here reports whether a bare id exists on this Iridium (nil when bare ids
// are not unique across nodes, e.g. guild_id). Shared by path and body routing.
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

// turnTarget chooses the authority for an agent request, independently of
// whether the running node also has its own connection to the named node.
func (s *Server) turnTarget(ir, id string, here func(string) bool) (idAt, string) {
	at, local := s.idAtOf(id, here)
	if at == idHere {
		return at, local
	}
	node, _, cut := strings.Cut(id, "/")
	if ir != "" {
		if at == idNode && node != s.callerApp(ir) {
			return idViaCaller, id
		}
	} else if cut && ident.ValidNode(node) {
		// At the calling node, reject a missing direct Link before resolving
		// a channel or reading an upload. Keep the target's own errors intact.
		if _, ok := s.linkOfWhose(node); !ok {
			return idUnlinked, id
		}
	}
	return at, local
}

func (s *Server) serveTarget(w http.ResponseWriter, r *http.Request, at idAt) bool {
	switch at {
	case idUnlinked:
		target := ""
		if seg, _ := pathArg(strings.TrimPrefix(r.URL.EscapedPath(), "/v1/internal/")); seg != "" {
			arg, _ := pathArg(strings.TrimPrefix(r.URL.EscapedPath(), "/v1/internal/"+seg+"/"))
			if node, _, cut := strings.Cut(arg, "/"); cut {
				target = node
			}
		}
		s.forbid(w, r, s.thirdHopErr(target, s.effectiveHops(callerOf(r))))
	case idViaCaller:
		if !s.toCaller(w, r) {
			placeError(w, s.callerDown(callerOf(r)))
		}
	case idCaller:
		return s.toCaller(w, r)
	default:
		return false
	}
	return true
}

// pathArg reads just the first escaped segment so "<node>%2F<id>" stays whole.
func pathArg(path string) (string, string) {
	seg, tail, _ := strings.Cut(path, "/")
	id, err := url.PathUnescape(seg)
	if err != nil {
		return "", ""
	}
	return id, tail
}

// routeSatori applies the same target choice to JSON and upload queries.
// A local ID wins and has the running node's own prefix removed.
func (s *Server) routeSatori(w http.ResponseWriter, r *http.Request) bool {
	c := callerOf(r)
	ir := s.calledAt(c)
	if ir == "" && !s.viaLink(c) {
		return false
	}
	if r.Method != http.MethodPost {
		return s.toCaller(w, r)
	}
	if r.URL.Path == "/v1/upload.create" {
		id := r.URL.Query().Get("channel_id")
		if id == "" {
			return s.toCaller(w, r)
		}
		at, local := s.turnTarget(ir, id, s.isHere)
		if at == idNode {
			// Keep multipart bytes intact. The destination reads the channel
			// from the query before consulting the form's channel_id.
			node, ch, _ := strings.Cut(id, "/")
			s.forwardNodeUpload(w, r, node, r.URL.Path+"?channel_id="+url.QueryEscape(ch), false)
			return true
		}
		if at != idHere {
			return s.serveTarget(w, r, at)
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
		return s.toCaller(w, r)
	}
	target, changed := idCaller, false
	check := func(obj map[string]json.RawMessage, key string, here func(string) bool) {
		var id string
		if json.Unmarshal(obj[key], &id) != nil || id == "" {
			return
		}
		at, local := s.turnTarget(ir, id, here)
		target = preferTarget(target, at)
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
	if target != idHere {
		return s.serveTarget(w, r, target)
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
// computers, their class; a turn with words A gave it (farSelf), as its TOKEN says. Its
// session's either way: what it may do is that session's, a member of the channels it is in;
// via says it runs at A, not here.
func (s *Server) linkAgent(id gate.Identity, sid, callback string) (caller, bool) {
	info, ok := s.gate().Endpoint(id.App)
	if !ok || info.Kind != gate.KindChannel || info.Type != linkAppType {
		return caller{}, false
	}
	if callback != "" {
		o, ok := s.lookupLinkCallback(id.App, sid, callback)
		if !ok {
			return caller{}, false
		}
		c := caller{Identity: o, agent: true, session: sid, via: id.App}
		c.Identity.Session = sid
		return c, true
	}
	if r, ok := s.farOf(sid); ok && r.App == id.App {
		c := caller{Identity: id, agent: true, session: sid, via: id.App}
		// A login of the node running the agent can itself have started this turn.
		if o, ok := s.actsAs(sid); ok && (o.App != id.App || o.Login != "") {
			c.Identity = o
		}
		c.Identity.Session = sid
		return c, true
	}
	return caller{}, false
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
