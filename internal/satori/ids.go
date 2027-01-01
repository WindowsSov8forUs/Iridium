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

// person: app's logins are people of this node (the pages', the host's logged in), not a Bot.
func (s *Service) person(app string) bool { return app != "" && app == s.node() }

// peer: app is another Iridium (Peers).
func (s *Service) peer(app string) bool {
	p, ok := s.b.(Peers)
	return ok && app != "" && p.Peer(app)
}

type farNodes interface {
	FarNode(session string) string
}

func (s *Service) farNode(session string) string {
	if fn, ok := s.b.(farNodes); ok {
		return fn.FarNode(session)
	}
	return ""
}

// agentID returns the canonical <running-node>/agent:<session> ID for session.
func (s *Service) agentID(session string) string {
	return ident.RoutedAgentOf(s.node(), session, s.farNode)
}

// sessionOf resolves id when it is a local agent or a far agent routed to its running node.
func (s *Service) sessionOf(id string) (string, bool) {
	return ident.RoutedSession(s.node(), id, s.farNode)
}

// loginID is the user id of login of app: a node's "<app>/<login>", a Bot's (its own app)
// "<node>/bot:<id>".
func (s *Service) loginID(app, login string) string { return ident.LoginID(s.node(), app, login) }

// appLogin is the app and login id is the user id of at this node (loginID's other way): this
// node's person (the node's app), a Bot of it, a linked Iridium's person, Bot or agent (that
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

// callerUser is c as Satori's user: its login's whole ID.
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
