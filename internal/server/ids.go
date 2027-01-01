package server

import (
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Who is who by ID (docs/node.md "身份"): this node's people "<self>/<login>", its Bots
// "<self>/bot:<id>", its agents "<self>/agent:<session>", its channels' commands
// "<self>/script:<name>"; another Iridium's by its node ID, its app's here.

// sessionOf resolves id when it is a local agent or a far agent routed to its running node.
func (s *Server) sessionOf(id string) (string, bool) {
	return ident.RoutedSession(s.self, id, s.farNode)
}

// agentID returns the canonical <running-node>/agent:<session> ID for session.
func (s *Server) agentID(sid string) string {
	return ident.RoutedAgentOf(s.self, sid, s.farNode)
}

// farNode returns the running node ID for a mounted remote session ("" if local or unknown).
func (s *Server) farNode(sid string) string {
	if sid == "" {
		return ""
	}
	if s.far != nil {
		return s.far.Far(sid)
	}
	if s.st != nil {
		return s.st.FarApp(sid)
	}
	return ""
}

// sessionOfMember is sessionOf's session alone ("" none).
func (s *Server) sessionOfMember(m string) string {
	id, _ := s.sessionOf(m)
	return id
}

// personID is the ID of login of this node.
func (s *Server) personID(login string) string { return ident.PersonOf(s.self, login) }

// loginID is the ID of login of app here: a node's (this one, another Iridium linked here)
// "<app>/<login>", a Bot's (its own app) "<self>/bot:<id>".
func (s *Server) loginID(app, login string) string { return ident.LoginID(s.self, app, login) }

// appLoginOf is the app and login id is at this node (loginID's other way).
func (s *Server) appLoginOf(id string) (app, login string, ok bool) {
	return ident.AppLogin(s.self, id)
}

// appMember is the member every login of app is together: a node's "<app>/*"; a Bot, itself.
func (s *Server) appMember(app string) string {
	if ident.IsBotLogin(app) {
		return s.personID(app)
	}
	return ident.People(app)
}

// loginFrom is the From (session.From) of what login (none: "") of app, an app's (not this
// node's people), says with tag: by its login's whole ID (a Bot's "<self>/bot:<id>");
// another node's as that node and its login, as linkCallOrigin reads it; an app's with no login
// as the app.
func (s *Server) loginFrom(app, login, tag string) string {
	if login == "" || app == s.self || s.isNodeApp(app) {
		return session.FromLogin(app, login, tag)
	}
	return session.From(s.loginID(app, login), tag)
}

// memberOf is the member c is as a login (a channel's person, a reader): its login's ID; an app
// with no login, all of its logins (appMember).
func (s *Server) memberOf(c caller) string {
	if c.Login == "" {
		return s.appMember(c.App)
	}
	return s.loginID(c.App, c.Login)
}

// readerOf is the member c's marks are kept under: memberOf (a login however it came: this
// machine's way in as its local login's).
func (s *Server) readerOf(c caller) string { return s.memberOf(c) }

// whoOf is login (none: "") of app as channel.Has asks of it: its ID, an app with no login all
// of its logins (appMember).
func (s *Server) whoOf(app, login string) string {
	if login == "" {
		return s.appMember(app)
	}
	return s.loginID(app, login)
}

// has: login (none: "") of app is one of channel ch's people (channel.Has).
func (s *Server) has(ch, app, login string) bool { return s.ch.Has(ch, s.whoOf(app, login)) }

// scriptMember is the member channel's command name speaks as: "<self>/script:<name>".
func (s *Server) scriptMember(name string) string { return ident.ScriptOf(s.self, name) }

// identity is the identity of login (none: "") of app named name, as the gate makes one.
func (s *Server) identity(app, login, name string) gate.Identity {
	if g := s.gate(); g != nil {
		return g.Who(app, login, name)
	}
	return gate.Identity{App: app, Login: login, Name: name, Self: s.self, Node: app == s.self}
}

// webWho is the identity of login of this node (a person), named name.
func (s *Server) webWho(login, name string) gate.Identity {
	return gate.Identity{App: s.self, Login: login, Name: name, Self: s.self, Node: true}
}

// known is what parseID asks of this node: its own ID and its people's logins.
func (s *Server) known() ident.Known {
	return ident.Known{
		Self: s.self,
		Login: func(l string) bool {
			if s.gate() == nil {
				return false
			}
			info, ok := s.gate().Endpoint(l)
			return ok && info.Kind == gate.KindPanel
		},
	}
}

// parseID reads id taken as input (a member, a sender of an on's from, an <at id>, a user_id): a
// whole ID or a wildcard; a short form an *ident.ShortError naming the whole form (badID: 422
// bad_id).
func (s *Server) parseID(id string) (string, error) {
	got, err := s.known().Parse(id)
	if err != nil {
		return "", err
	}
	if node, sid, ok := ident.Session(got); ok && node == s.self {
		if app := s.farNode(sid); app != "" {
			return ident.AgentOf(app, sid), nil
		}
	}
	return got, nil
}

// identityOf is the identity user id is here: a person of this node or of an Iridium linked here,
// a bot's login; "local" the host. None: an agent, a command, a wildcard, Iridium's own.
func (s *Server) identityOf(id string) (gate.Identity, bool) {
	if id == gate.HostID {
		return gate.HostIdentity, true
	}
	if ident.Wildcard(id) || ident.IsAgent(id) || ident.KindOf(id) == ident.Script {
		return gate.Identity{}, false
	}
	app, login, ok := s.appLoginOf(id)
	if !ok {
		return gate.Identity{}, false
	}
	name := ""
	if g := s.gate(); g != nil && (app == s.self || ident.IsBotLogin(app)) {
		if info, ok := g.Endpoint(login); ok {
			name = info.Name
		}
	}
	return s.identity(app, login, name), true
}

// usageVia is the app a login of app is counted by in usage (Usage.Via), by its ID: another
// node, a bot; a person of this node's none.
func (s *Server) usageVia(app string) string {
	if app == s.self {
		return ""
	}
	return app
}

// Node is this Iridium's node ID (satori.Identity).
func (b satoriBackend) Node() string { return b.s.self }

// ParseID reads an id a Satori call names (satori.IDs): parseID.
func (b satoriBackend) ParseID(id string) (string, error) { return b.s.parseID(id) }

// nameOfID is the name id (a whole ID) goes by here now, for an <at> of it written as words or
// given its name (satori.AtWords, WithNames): an agent by its nick, a person by their name (this
// Iridium's, a bound pair's, another Iridium's login known here); "": none known.
func (s *Server) nameOfID(id string) string {
	if sid, ok := s.sessionOf(id); ok {
		return s.ch.Shown(sid)
	}
	if ident.IsPerson(id) {
		if p, ok := s.personProfile(id); ok {
			return p.Name
		}
	}
	return ""
}
