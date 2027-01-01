// Package ident reads what an identity's ID is (docs/node.md "身份"): one place, the same for this
// node and any other. An ID is the same string everywhere (store, APIs, Satori, a Link both ways):
//
//	<node>/<login>            a person, a login of node (this Iridium, or one linked here)
//	<node>/agent:<session>    an agent
//	<node>/script:<name>      a channel's command, as an author
//	<node>/bot:<id>           a Bot: a login of node as a person is, a program speaking as it
//
// The wildcards are words, not IDs: "*" every person (no agent, no Bot), "agent:*" every agent,
// "<node>/*" that node's people. "local" (the host's way in, not logged in) and "system" (Iridium
// itself) never leave this node and are no node's.
package ident

import (
	"strings"

	"github.com/kumoSleeping/iridium/internal/fault"
)

const (
	// Everyone is every person (no agent).
	Everyone = "*"
	// AnyAgent is every agent.
	AnyAgent = "agent:*"
	// AgentPrefix begins the part after the node of an agent's ID.
	AgentPrefix = "agent:"
	// Host is this machine's own way in as no one; System, Iridium's own words. Both as they are.
	Host   = "local"
	System = "system"
	// ScriptPrefix begins the part after the node of a command's ID.
	ScriptPrefix = "script:"
	// BotPrefix begins a Bot's login, the part after the node of its ID.
	BotPrefix = "bot:"
)

// Kind is what an ID is.
type Kind int

const (
	None   Kind = iota // no identity: a wildcard, "local", "system", a short form
	Person             // "<node>/<login>"
	Agent              // "<node>/agent:<session>"
	Script             // "<node>/script:<name>"
	Bot                // "<node>/bot:<id>"
)

// Split cuts id at its first "/": the node and the rest, both not empty.
func Split(id string) (node, rest string, ok bool) {
	node, rest, ok = strings.Cut(id, "/")
	if !ok || node == "" || rest == "" {
		return "", "", false
	}
	return node, rest, true
}

// ValidNode: n is written as a node ID is (16 letters of base32, lower case: gate.NewID(10)).
func ValidNode(n string) bool {
	if len(n) != 16 {
		return false
	}
	for _, r := range n {
		if !(r >= 'a' && r <= 'z' || r >= '2' && r <= '7') {
			return false
		}
	}
	return true
}

// Node is id's node ("" for none: a wildcard of all, "local", "system", a short form).
func Node(id string) string {
	n, _, _ := Split(id)
	return n
}

// KindOf is what id is, by its form alone.
func KindOf(id string) Kind {
	_, rest, ok := Split(id)
	if !ok || strings.ContainsAny(id, " \n") {
		return None
	}
	switch {
	case strings.HasPrefix(rest, AgentPrefix):
		if s := rest[len(AgentPrefix):]; s != "" && s != "*" && !strings.Contains(s, "/") {
			return Agent
		}
		return None
	case strings.HasPrefix(rest, ScriptPrefix):
		if s := rest[len(ScriptPrefix):]; s != "" && !strings.Contains(s, "/") {
			return Script
		}
		return None
	case strings.Contains(rest, "/") || rest == "*" || rest == BotPrefix:
		return None
	case IsBotLogin(rest):
		return Bot
	}
	return Person
}

// IsBotLogin: login (of any node) is a Bot's.
func IsBotLogin(login string) bool {
	return len(login) > len(BotPrefix) && strings.HasPrefix(login, BotPrefix)
}

// IsAgent: id is an agent's, of any node.
func IsAgent(id string) bool { return KindOf(id) == Agent }

// IsPerson: id is a person's (a login of a node), of any node.
func IsPerson(id string) bool { return KindOf(id) == Person }

// PersonOf is the ID of login of node.
func PersonOf(node, login string) string { return node + "/" + login }

// AgentOf is the ID of session's agent at node.
func AgentOf(node, session string) string { return node + "/" + AgentPrefix + session }

// ScriptOf is the ID of a channel's command name at node.
func ScriptOf(node, name string) string { return node + "/" + ScriptPrefix + name }

// People is the wildcard of node's people.
func People(node string) string { return node + "/*" }

// Session is the session id names and its node, if id is an agent's.
func Session(id string) (node, session string, ok bool) {
	if KindOf(id) != Agent {
		return "", "", false
	}
	node, rest, _ := Split(id)
	return node, rest[len(AgentPrefix):], true
}

// LocalSession is the session of this node (self) id names, if it is an agent's of self.
func LocalSession(self, id string) (string, bool) {
	n, s, ok := Session(id)
	if !ok || n != self {
		return "", false
	}
	return s, true
}

// RoutedAgentOf returns the canonical <running-node>/agent:<session> ID for session,
// using farNode(session) when non-empty and falling back to self.
func RoutedAgentOf(self, session string, farNode func(string) string) string {
	if farNode != nil {
		if app := farNode(session); app != "" {
			return AgentOf(app, session)
		}
	}
	return AgentOf(self, session)
}

// RoutedSession resolves id when it is either a local agent of self or a far agent whose
// running node from farNode(sid) matches id's node prefix.
func RoutedSession(self, id string, farNode func(string) string) (string, bool) {
	node, sid, ok := Session(id)
	if !ok {
		return "", false
	}
	if node == self {
		return sid, true
	}
	if farNode == nil {
		return "", false
	}
	app := farNode(sid)
	return sid, app != "" && app == node
}

// ScriptName is the command id names and its node, if id is a command's.
func ScriptName(id string) (node, name string, ok bool) {
	if KindOf(id) != Script {
		return "", "", false
	}
	node, rest, _ := Split(id)
	return node, rest[len(ScriptPrefix):], true
}

// Login is the login of a node id names and its node, if id is a person's.
func Login(id string) (node, login string, ok bool) {
	if KindOf(id) != Person {
		return "", "", false
	}
	node, login, _ = Split(id)
	return node, login, true
}

// BotLogin is the Bot's login id names ("bot:<id>") and its node, if id is a Bot's.
func BotLogin(id string) (node, login string, ok bool) {
	if KindOf(id) != Bot {
		return "", "", false
	}
	return Split(id)
}

// AppLogin is the app and login id names at node self (the app the login speaks by there): a
// person of self (self's own app), a Bot of self (its own app, by its login), another node's
// person, Bot or agent (that node's app: "<node>/<login>", "<node>/agent:<session>"); a wildcard
// of people its login "*". False: an agent or command of self, a word.
func AppLogin(self, id string) (app, login string, ok bool) {
	node, rest, ok := Split(id)
	switch {
	case !ok:
		return "", "", false
	case node != self:
		return node, rest, true
	case strings.HasPrefix(rest, AgentPrefix) || strings.HasPrefix(rest, ScriptPrefix) || strings.Contains(rest, "/"):
		return "", "", false
	case IsBotLogin(rest):
		return rest, rest, true
	}
	return self, rest, true
}

// LoginID is the ID of login of app at node self (AppLogin's other way): of a node (self, or
// another linked here) "<app>/<login>", a Bot's of self "<self>/bot:<id>".
func LoginID(self, app, login string) string {
	if IsBotLogin(app) {
		return PersonOf(self, app)
	}
	return PersonOf(app, login)
}

// Wildcard: id is one of the wildcards ("*", "agent:*", "<node>/*").
func Wildcard(id string) bool {
	if id == Everyone || id == AnyAgent {
		return true
	}
	_, rest, ok := Split(id)
	return ok && rest == "*"
}

// Matches: wildcard or ID set names id: "*" every person (no agent, no Bot), "agent:*" every
// agent, "<node>/*" node's people; any other, id itself.
func Matches(set, id string) bool {
	switch {
	case set == id:
		return true
	case set == AnyAgent:
		return IsAgent(id)
	case set == Everyone:
		return IsPerson(id)
	}
	node, ok := strings.CutSuffix(set, "/*")
	return ok && Wildcard(set) && IsPerson(id) && Node(id) == node
}

// ErrShort: an ID taken as input is not written whole. Error says the whole form.
var ErrShort = fault.New(fault.BadID, "bad_id")

// ShortError is an ID written short (docs/node.md "身份"): Full, the form it is written in whole.
type ShortError struct {
	ID   string
	Full string
}

func (e *ShortError) Error() string {
	return "id " + quote(e.ID) + " is not written whole: write " + quote(e.Full)
}

func (e *ShortError) Unwrap() error { return ErrShort }

func quote(s string) string { return "\"" + s + "\"" }

// Known is what Parse asks of this node: its own ID (Self) and whether a name is a login of it
// (Login).
type Known struct {
	Self  string
	Login func(login string) bool
}

// Parse reads id taken as input (a member, a sender in an on's from, an <at id>, a user_id): a
// short form that has a whole one (agent:x, script:x, a bare login of this node, a Bot's or a
// person's, ir_web/…) a *ShortError naming the whole form; any other as it is (a whole ID, a
// wildcard; one of no node here, or no ID at all, left to what takes it: an <at id> that names
// no one names no one).
func (k Known) Parse(id string) (string, error) {
	id = strings.TrimSpace(id)
	short := func(full string) error { return &ShortError{ID: id, Full: full} }
	switch {
	case id == AnyAgent:
		return id, nil
	case strings.HasPrefix(id, AgentPrefix) || strings.HasPrefix(id, ScriptPrefix) || IsBotLogin(id):
		return "", short(k.Self + "/" + id)
	}
	node, rest, ok := Split(id)
	switch {
	case !ok:
		if id != "" && id != Everyone && id != Host && id != System && !strings.Contains(id, "/") && k.Login != nil && k.Login(id) {
			return "", short(PersonOf(k.Self, id))
		}
	case node == "ir_web":
		return "", short(k.Self + "/" + rest)
	}
	return id, nil
}
