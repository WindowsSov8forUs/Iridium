package server

import (
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Who is who by ID (docs/node.md "身份"): this node's people "<self>/<login>", its agents
// "<self>/agent:<session>", its channels' commands "<self>/script:<name>", its bots' logins
// "<self>/<app>/<login>"; another Iridium's by its node ID, its app's here.

// sessionOf is the session of this node id is the agent of, if it is one (another node's agent,
// "<node>/agent:<s>", is none of this one's sessions).
func (s *Server) sessionOf(id string) (string, bool) { return ident.LocalSession(s.self, id) }

// sessionOfMember is sessionOf's session alone ("" none).
func (s *Server) sessionOfMember(m string) string {
	id, _ := s.sessionOf(m)
	return id
}

// personID is the ID of login of this node.
func (s *Server) personID(login string) string { return ident.PersonOf(s.self, login) }

// loginID is the ID of login of app here: a node's (this one, another Iridium linked here)
// "<app>/<login>", a bot's "<self>/<app>/<login>".
func (s *Server) loginID(app, login string) string {
	return s.known().LoginID(app, login)
}

// appLoginOf is the app and login id is at this node (loginID's other way).
func (s *Server) appLoginOf(id string) (app, login string, ok bool) {
	return ident.AppLogin(s.self, id)
}

// appMember is the member every login of app is together: a node's "<app>/*", a bot's
// "<self>/<app>/*".
func (s *Server) appMember(app string) string {
	if app == s.self || app == gate.HostID || app == "" || s.isNodeApp(app) {
		return app + "/*"
	}
	return ident.BotLogins(s.self, app)
}

// loginFrom is the From (session.From) of what login (none: "") of app, an app's (not this
// node's people), says with tag: by its login's whole ID (a bot's "<self>/<app>/<login>");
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

// known is what parseID asks of this node: its own ID, the Iridiums linked here, its bots, its
// people's logins.
func (s *Server) known() ident.Known {
	return ident.Known{
		Self:   s.self,
		Linked: func(n string) bool { return s.gate() != nil && s.isNodeApp(n) },
		Bot: func(app string) bool {
			if s.gate() == nil {
				return false
			}
			info, ok := s.gate().Endpoint(app)
			return ok && info.Kind == gate.KindChannel && !isNode(info) && app != s.self && !info.Host()
		},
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
func (s *Server) parseID(id string) (string, error) { return s.known().Parse(id) }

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
	if g := s.gate(); g != nil && app == s.self {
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
