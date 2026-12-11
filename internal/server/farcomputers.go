package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/gate"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/place"
)

// An agent working across a Link (kumo, 2026-12-09, #4334) uses every host in the Link, whoever's
// turn it is, and the computers of the turn's person at that person's Iridium, as it decides.
// Here (A), in a turn another Iridium (B) called: A's host, and B's places as <computer>@<B> (its
// host @<B>), sent on to B (placeCaller); A's computers stay their owners'.

// linkOfWhose is the link of whose a session is run for (linkPeer.whose: its app here, or
// link:<ID>).
func (s *Server) linkOfWhose(whose string) (serverlink.Link, bool) {
	if s.links == nil {
		return serverlink.Link{}, false
	}
	if l, ok := s.links.ByApp(whose); ok {
		return l, true
	}
	if id, ok := strings.CutPrefix(whose, "link:"); ok {
		return s.links.Get(id)
	}
	return serverlink.Link{}, false
}

// callerNode is the node ID of the Iridium link ir is to (its app's here), and its name here;
// one it is no app of (it shares nothing back) by the link's name.
func (s *Server) callerNode(ir string) (app, name string) {
	if s.links != nil {
		if l, ok := s.links.Get(ir); ok {
			if info, ok := s.gate().Endpoint(l.App); ok && l.App != "" && isNode(info) {
				return l.App, info.Name
			}
			return l.App, cmp.Or(l.Name, ir)
		}
	}
	return "", ir
}

// callerApp is the app here of the Iridium link ir is to ("" none).
func (s *Server) callerApp(ir string) string {
	app, _ := s.callerNode(ir)
	return app
}

// isCallerNode: name names the Iridium of link ir, in a turn it called: by its name here, or by
// its own name there (own: what it writes its places with, its hello's).
func (s *Server) isCallerNode(ir, name, own string) bool {
	_, there := s.callerNode(ir)
	return gate.NameKey(name) == gate.NameKey(there) || gate.NameKey(name) == gate.NameKey(own)
}

// callComputers are the places here the call of session id, which another Iridium runs, may use:
// this Iridium's host, whoever's turn it is ("" no one's: a script's, a subscription's), then
// the computers who (a login of this node's) may use, as a turn here is told them (usable). Told
// with each call given to that session (farCaller), which writes them by this one's own name.
func (s *Server) callComputers(id, who string) []api.CallComputer {
	out := []api.CallComputer{{OS: hostOS}}
	info, ok := s.gate().Endpoint(who)
	if !ok || info.Kind != gate.KindPanel {
		return out
	}
	o := s.gate().IdentityOf(info)
	o.Session = id
	c := caller{Identity: o, agent: true, session: id}
	if r, far := s.farOf(id); far {
		c.via = r.App
	}
	return append(out, s.usable(c)...)
}

// usable are the computers c may use, by their names here in order: those its ir may run command
// lines at (usesComputer). The one list a turn is told, here (relayFacts.Computers) and with a
// call given to another Iridium (callComputers).
func (s *Server) usable(c caller) []api.CallComputer {
	var out []api.CallComputer
	for cid, m := range s.computers() {
		info, ok := s.gate().Endpoint(cid)
		if !ok || !s.isComputer(info) || !mayUseComputer(c, info) {
			continue
		}
		out = append(out, api.CallComputer{Name: cmp.Or(info.Name, cid), OS: m.OS, Offline: !m.Online})
	}
	slices.SortFunc(out, func(a, b api.CallComputer) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// callerComputers are the places at the Iridium link ir is to that the person c's turn is for may
// use, as it lists them now (GET internal/apps, asked while ctx goes on): its host, then their
// computers, and its own name, which a place there is written with.
func (s *Server) callerComputers(ctx context.Context, c caller, ir string) (node string, _ []api.CallComputer, _ error) {
	who, _ := s.actsAs(c.session)
	var apps api.Apps
	b, err := s.callerDo(ctx, c.session, ir, http.MethodGet, "/v1/internal/apps", nil)
	if err == nil {
		err = json.Unmarshal(b, &apps)
	}
	if err != nil {
		return "", nil, err
	}
	out := []api.CallComputer{{}}
	for _, a := range apps.Apps {
		switch {
		case a.Host:
			if a.Computer != nil {
				out[0].OS = a.Computer.OS
			}
		case a.Web || a.Computer == nil:
		case a.Owner != nil && (a.Owner.ID == who.Login || slices.Contains(a.Users, who.Login)):
			out = append(out, api.CallComputer{Name: cmp.Or(a.Name, a.ID), OS: a.Computer.OS, Offline: !a.Online})
		}
	}
	return apps.OwnName, out, nil
}

// callerDo is route at the Iridium link ir is to, as session's agent asks it: its answer's body,
// or its refusal (callerRefusal).
func (s *Server) callerDo(ctx context.Context, session, ir, method, route string, body []byte) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		rd = strings.NewReader(string(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://ir"+route, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := &bufWriter{h: http.Header{}}
	if s.ir == nil || !s.ir.Serve(w, req, ir, session) {
		return nil, fmt.Errorf("%w: the Iridium this turn was called from", errOffline)
	}
	if w.code == 0 {
		w.code = http.StatusOK
	}
	if w.code >= 300 {
		return nil, callerRefusal(w.code, w.b.Bytes())
	}
	return w.b.Bytes(), nil
}

// farPlaces says what c may use in its turn Iridium ir called: there, its person's; here, as
// localPlaces says (the host), each as a place is written there; that one asked while ctx, the
// asker's, goes on.
func (s *Server) farPlaces(ctx context.Context, c caller, ir string) string {
	names := s.localPlaces(c)
	if node, l, err := s.callerComputers(ctx, c, ir); err == nil {
		for _, x := range l {
			names = append(names, farLabel(place.At(x.Name, node), x.OS, x.Offline))
		}
	}
	if len(names) == 0 {
		return "None is yours to use"
	}
	return "Yours to use: " + strings.Join(names, ", ")
}

// farLabel is a place's name as listed with its system and state.
func farLabel(name, os string, offline bool) string {
	switch {
	case offline:
		return name + " (not connected)"
	case os == "windows":
		return name + " (Windows: ir cmd, ir ps)"
	}
	return name
}

// farComputersFor is relayFacts.Computers in a turn Iridium ir called, for person o there: what
// they may use there, as that one said with its call of session id given now (the latest open:
// route.Call's Computers), written as there, by its own name (its hello's). Nothing is asked.
func (s *Server) farComputersFor(id, ir string, o gate.Identity) (string, []assemble.Computer, bool) {
	var out []assemble.Computer
	own := s.ir.Name(ir)
	for _, c := range slices.Backward(s.route.Open(id)) {
		if c.Ir != ir {
			continue
		}
		for _, x := range c.Computers {
			out = append(out, assemble.Computer{Name: place.At(x.Name, own), OS: x.OS, Offline: x.Offline})
		}
		break
	}
	return cmp.Or(o.Name, o.Login), out, true
}

// callerGitHub: r is an agent's ir about the GitHub of its turn's person (docs/link.md "能用什么"):
// the bindings, a token. Not what a person does in person (binding one, a pull's card). The
// secrets are no person's but this Iridium's (docs/api.md "凭据"): answered here.
func callerGitHub(r *http.Request) bool {
	p := r.URL.EscapedPath()
	return r.Method == http.MethodGet && (p == "/v1/internal/github" || p == "/v1/internal/github/token")
}

// farRoute serves r, an agent's ir in a turn another Iridium (B) called, where it is about the
// computers and terminals: their lists, B's (and the terminals it opened here); ir sh at a place
// there, sent on, as B writes it; a terminal there, sent on. About the person's GitHub
// (callerGitHub): sent on, B not connected refused, never this one's. Answered: true. Else r
// served here.
func (s *Server) farRoute(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	c := callerOf(r)
	if c.byAgent() && c.session != "" && callerGitHub(r) {
		if call, ok := s.route.WorkChannel(c.session); ok && call.Ir != "" {
			if !s.toCaller(w, r) {
				placeError(w, errOffline)
			}
			return r, true
		}
	}
	ir := s.calledAt(c)
	if ir == "" {
		return r, false
	}
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && p == "/v1/internal/apps":
		s.farApps(w, r, c, ir)
		return r, true
	case r.Method == http.MethodGet && p == "/v1/internal/terms" && !r.URL.Query().Has("node"): // ?node: asked here (nodeTermList)
		s.farTerms(w, r, c, ir)
		return r, true
	case r.Method == http.MethodPost && p == "/v1/internal/terms/run":
		var req api.TermRun
		if !peekJSON(r, &req) {
			return r, false
		}
		at, err := s.placeRef(c, req.Computer)
		if err != nil || at.Kind != placeCaller {
			return r, false // here, or refused here
		}
		req.Computer = at.ID // as written there (callerPlace)
		setJSON(r, req)
		return r, s.farRun(w, r, c, ir)
	case strings.HasPrefix(p, "/v1/internal/terms/"):
		id, _, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/v1/internal/terms/"), "/")
		id, _ = url.PathUnescape(id)
		if _, _, node := s.remoteID(id); node || s.terms != nil && s.terms.Get(id) != nil {
			return r, false // here, or at an Iridium linked here (nodeTerm)
		}
		return r, s.toCaller(w, r)
	}
	return r, false
}

// setJSON makes v r's body.
func setJSON(r *http.Request, v any) {
	b, _ := json.Marshal(v)
	r.Body = io.NopCloser(strings.NewReader(string(b)))
	r.ContentLength = int64(len(b))
	r.Header.Set("Content-Length", strconv.Itoa(len(b)))
}

// farApps is GET internal/apps in c's turn Iridium ir called: B's answer to its person, its host
// and computers named as places are written there (host@<B>, <computer>@<B>, B its own name).
func (s *Server) farApps(w http.ResponseWriter, r *http.Request, c caller, ir string) {
	b, err := s.callerDo(r.Context(), c.session, ir, http.MethodGet, "/v1/internal/apps", nil)
	if callerRefused(w, err) {
		return
	}
	var out api.Apps
	if err != nil || json.Unmarshal(b, &out) != nil {
		out = api.Apps{Apps: []api.App{}, Logins: []api.Login{}, Invites: []api.PendingInvite{}}
	}
	node := out.OwnName
	for i, a := range out.Apps {
		switch {
		case a.Host:
			out.Apps[i].Name = place.At("", node)
		case a.Computer != nil || a.Type == api.TypeComputer:
			out.Apps[i].Name = place.At(a.Name, node)
		}
	}
	reply(w, http.StatusOK, out)
}

// farTerms is GET internal/terms in c's turn Iridium ir called: B's terminals as it lists them to
// the agent, then those it opened here.
func (s *Server) farTerms(w http.ResponseWriter, r *http.Request, c caller, ir string) {
	b, err := s.callerDo(r.Context(), c.session, ir, http.MethodGet, r.URL.RequestURI(), nil)
	if callerRefused(w, err) {
		return
	}
	out := []api.Term{}
	if err == nil {
		_ = json.Unmarshal(b, &out)
	}
	for _, t := range s.terms.List() {
		if t.Session == c.session {
			out = append(out, termInfo(t))
		}
	}
	reply(w, http.StatusOK, out)
}

// farRun sends ir sh at a place there on (toCaller); its "no such computer" says what c may use,
// as written there (farPlaces).
func (s *Server) farRun(w http.ResponseWriter, r *http.Request, c caller, ir string) bool {
	b := &bufWriter{h: http.Header{}}
	r.Header.Del("Accept-Encoding") // its answer read here
	if !s.toCaller(b, r) {
		return false
	}
	var e api.Error
	if b.code == http.StatusUnprocessableEntity && json.Unmarshal(b.b.Bytes(), &e) == nil && e.Code == "no_such_computer" {
		msg, _, _ := strings.Cut(e.Message, ". ")
		refuse(w, b.code, e.Code, msg+". "+s.farPlaces(r.Context(), c, ir))
		return true
	}
	b.to(w)
	return true
}
