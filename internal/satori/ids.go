package satori

import (
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
)

// Who is who by ID (docs/node.md "身份"): this node's own ID (Identity.Node), its people a login
// of that app, its agents "<node>/agent:<session>".

// node is this Iridium's node ID.
func (s *Service) node() string { return s.b.Node() }

// person: app's logins are people of this node (the pages', the host's logged in), not a bot.
func (s *Service) person(app string) bool { return app != "" && app == s.node() }

// peer: app is another Iridium (Peers).
func (s *Service) peer(app string) bool {
	p, ok := s.b.(Peers)
	return ok && app != "" && p.Peer(app)
}

// nodeApp: app is a node, this one or a linked Iridium: its logins' user ids are whole,
// "<app>/<login>".
func (s *Service) nodeApp(app string) bool { return s.person(app) || s.peer(app) }

// sessionOf is the session of this node id is the agent of, if it is one.
func (s *Service) sessionOf(id string) (string, bool) { return ident.LocalSession(s.node(), id) }

// loginID is the user id of login of app: a node's "<app>/<login>", a bot's
// "<node>/<app>/<login>".
func (s *Service) loginID(app, login string) string {
	return ident.Known{Self: s.node(), Linked: s.peer}.LoginID(app, login)
}

// appLogin is the app and login id is the user id of at this node (loginID's other way): this
// node's person (the node's app), a bot's login, a linked Iridium's person or agent (that
// Iridium's app here); a wildcard's "*" for its login. False: an agent of this node, a word.
func (s *Service) appLogin(id string) (app, login string, ok bool) {
	return ident.AppLogin(s.node(), id)
}

// userID is login of app as a user's id: loginID; the host's "local".
func (s *Service) userID(app, login string) string {
	if app == api.HostID {
		return login
	}
	return s.loginID(app, login)
}

// callerUser is c as Satori's user: its login's whole ID; to c itself, its own (ownUser).
func (s *Service) callerUser(c Caller) *User {
	return &User{ID: s.userID(c.App, c.Login), Name: c.LoginName}
}

// fromUser is the user id an input of a record came from (api.Block's FromTerminal, FromLogin):
// its login's whole ID, else its app's ID; the host and Iridium's own as they are.
func (s *Service) fromUser(terminal, login string) string {
	switch {
	case terminal == "" || terminal == api.HostID || terminal == api.SystemID:
		if login != "" {
			return login
		}
		return terminal
	case strings.Contains(terminal, "/"): // a whole ID cut at its last "/" (api.SplitSender)
		return api.Sender(terminal, login)
	case login != "":
		return s.loginID(terminal, login)
	}
	return terminal
}
