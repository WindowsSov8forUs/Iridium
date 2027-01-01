package server

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Another Iridium's settings from here (docs/link.md "管对方的设置"): the page asks this one, which
// asks that one over the Link as the login that does it. Who its Link row there makes a Member is a
// Member to the settings' routes there: what a Member does in that Iridium's own page, it does here.

// settingsRoots are the settings' routes, by the first part of the path after /v1/internal/.
var settingsRoots = []string{"actors", "agents", "apps", "changelog", "computers", "face", "github", "guilds", "invites", "machines", "me", "name", "needs", "nodes", "personas", "phones", "public", "quota", "templates", "appearances", "model-uses", "secrets", "serverlinks", "settings", "storage", "update", "usage"}

func settingsPath(path string) bool {
	for _, blocked := range []string{"phones/run", "phones/input", "phones/stream"} {
		if path == blocked || strings.HasPrefix(path, blocked+"/") {
			return false
		}
	}
	first, _, _ := strings.Cut(path, "/")
	return slices.Contains(settingsRoots, first) && !slices.Contains(strings.Split(path, "/"), "..")
}

// headerSettings: the request is of the sender's page of this Iridium's settings, from its person
// ("person") or an agent in a turn of theirs ("agent").
const headerSettings = "X-Iridium-Settings"

// nodeSettings is internal/nodes/{node}/settings/{path...}: internal/{path} of that Iridium, by
// the same method. JSON alone, its faces read through here (nodeFaceURL).
func (s *Server) nodeSettings(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.actsInPerson(c) && !s.hasBoundPeerActor(c) {
		s.forbid(w, r, &access.Denied{What: "a linked Iridium's settings", Need: access.NeedRule, Rule: "a login of this Iridium, or an agent in a turn of one or of a visitor bound to one (not a Bot, script, or revoked turn)"})
		return
	}
	path := r.PathValue("path")
	if !settingsPath(path) || r.Method == http.MethodGet && strings.HasSuffix(path, "/avatar") {
		refuse(w, fault.NotFound, "not one of the settings' routes: "+path)
		return
	}
	app, err := s.nodeRef(r.PathValue("node"))
	if err == nil && app == "" {
		err = errNoNode
	}
	if placeError(w, err) {
		return
	}
	if err := s.checkHop(c, app); err != nil {
		s.forbid(w, r, err)
		return
	}
	by := "person"
	if c.byAgent() {
		by = "agent"
	}
	r.Header.Set(headerSettings, by)
	_, esc, _ := strings.Cut(r.URL.EscapedPath(), "/settings/")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.nodeSent(w, r, app, "/v1/internal/"+esc, func(n nodeIDs, raw []byte) []byte {
		var v any
		if json.Unmarshal(raw, &v) != nil {
			return raw
		}
		n.faces(v)
		out, err := json.Marshal(v)
		if err != nil {
			return raw
		}
		return out
	})
}

// settingsMember is r's caller as a Member here, where r is of a linked Iridium's page of these
// settings and its person's Link row makes them one (Admin with Bash). An agent there is the person
// its turn is for, whose rights those are, and by an agent still: a person's own acts are refused it.
func (s *Server) settingsMember(r *http.Request) (caller, bool) {
	by := r.Header.Get(headerSettings)
	path, ok := strings.CutPrefix(r.URL.Path, "/v1/internal/")
	if by == "" || !ok || !settingsPath(path) {
		return caller{}, false
	}
	c := callerOf(r)
	if c.byAgent() || c.Login == "" || !s.isLinkCaller(c) {
		return caller{}, false
	}
	s.recordFarTurn(c)
	hs, _ := s.holders(c)
	for _, h := range hs {
		who, ok := s.turnIdentity(h)
		if !ok || who.App != c.App || who.Login == "" || who.Login == gate.HostID || who.Login == unknownOrigin {
			continue
		}
		who.Name = s.peerLoginName(who.App, who.Login, h)
		m := h
		m.Identity, m.linkFor = who, ""
		if s.may(m, store.Host, access.NeedAdmin) == nil && s.may(m, store.Host, access.NeedBash) == nil {
			m.member, m.agent = true, by == "agent"
			return m, true
		}
	}
	return caller{}, false
}

// canHost is what c may do on this host: its row, or a settingsMember's of its Link.
func (s *Server) canHost(c caller) store.Access {
	if c.member {
		a, _ := s.rights(c, store.Host)
		return a
	}
	return s.can(c.Identity, store.Host)
}

// loginHere is the login of this node c is, whose computers, Bots and credentials are c's own: a
// person's, or the one bound to a settingsMember (docs/link.md "账号绑定"); "" none.
func (s *Server) loginHere(c caller) string {
	if !c.member {
		return c.Login
	}
	b, _ := s.boundOf(c.ID())
	_, login, _ := ident.Login(b.Here)
	return login
}

// loginFor is the login of this node what a settingsMember makes here is kept by (a Bot's, a
// computer's and a credential's owner, who a Link is made by): the one bound to it, else the Master.
func (s *Server) loginFor(c caller) string { return cmp.Or(s.loginHere(c), s.hostMasterLogin()) }

// guildsGet is GET internal/guilds: the folder groups as the stream carries them ("guilds").
func (s *Server) guildsGet(w http.ResponseWriter, r *http.Request) {
	g, err := s.m.Guilds()
	if err != nil {
		s.error(w, r, err)
		return
	}
	reply(w, http.StatusOK, g)
}
