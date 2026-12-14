// Package ident reads what an identity's ID is (docs/node.md "身份"): one place, the same for this
// node and any other. An ID is the same string everywhere (store, APIs, Satori, a Link both ways):
//
//	<node>/<login>            a person, a login of node (this Iridium, or one linked here)
//	<node>/agent:<session>    an agent
//	<node>/script:<name>      a channel's command, as an author
//	<node>/<app>/<login>      a bot's login
//
// The wildcards are words, not IDs: "*" every person (no agent), "agent:*" every agent,
// "<node>/*" that node's people, "<node>/<app>/*" that bot's logins. "local" (the host's way in,
// not logged in) and "system" (Iridium itself) never leave this node and are no node's.
package ident

import (
	"errors"
	"strings"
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
)

// Kind is what an ID is.
type Kind int

const (
	None   Kind = iota // no identity: a wildcard, "local", "system", a short form
	Person             // "<node>/<login>"
	Agent              // "<node>/agent:<session>"
	Script             // "<node>/script:<name>"
	Bot                // "<node>/<app>/<login>"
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
	}
	app, login, two := strings.Cut(rest, "/")
	switch {
	case !two:
		if rest == "*" {
			return None
		}
		return Person
	case app == "" || login == "" || login == "*" || strings.Contains(login, "/"):
		return None
	}
	return Bot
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

// BotOf is the ID of login of bot app at node.
func BotOf(node, app, login string) string { return node + "/" + app + "/" + login }

// People is the wildcard of node's people.
func People(node string) string { return node + "/*" }

// BotLogins is the wildcard of bot app's logins at node.
func BotLogins(node, app string) string { return node + "/" + app + "/*" }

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

// BotLogin is the bot app and login id names and its node, if id is a bot's login.
func BotLogin(id string) (node, app, login string, ok bool) {
	if KindOf(id) != Bot {
		return "", "", "", false
	}
	node, rest, _ := Split(id)
	app, login, _ = strings.Cut(rest, "/")
	return node, app, login, true
}

// AppLogin is the app and login id names at node self (the app the login speaks by there): a
// person of self (self's own app), a bot's login of self ("<self>/<app>/<login>": app), another
// node's person or agent (that node's app: "<node>/<login>", "<node>/agent:<session>"); a
// wildcard of people its login "*". False: an agent or command of self, a word.
func AppLogin(self, id string) (app, login string, ok bool) {
	node, rest, ok := Split(id)
	if !ok {
		return "", "", false
	}
	if node != self {
		return node, rest, true
	}
	if strings.HasPrefix(rest, AgentPrefix) || strings.HasPrefix(rest, ScriptPrefix) {
		return "", "", false
	}
	if a, l, two := strings.Cut(rest, "/"); two {
		return a, l, a != "" && l != ""
	}
	return self, rest, true
}

// Wildcard: id is one of the wildcards ("*", "agent:*", "<node>/*", "<node>/<app>/*").
func Wildcard(id string) bool {
	if id == Everyone || id == AnyAgent {
		return true
	}
	node, rest, ok := Split(id)
	if !ok || node == "" {
		return false
	}
	if rest == "*" {
		return true
	}
	app, login, two := strings.Cut(rest, "/")
	return two && app != "" && login == "*" && !strings.HasPrefix(app, AgentPrefix) && !strings.HasPrefix(app, ScriptPrefix)
}

// Matches: wildcard or ID set names id (a person's, a bot's login, an agent's): "*" every person
// and bot login (no agent), "agent:*" every agent, "<node>/*" node's people, "<node>/<app>/*"
// that bot's logins; any other, id itself.
func Matches(set, id string) bool {
	switch {
	case set == id:
		return true
	case set == AnyAgent:
		return IsAgent(id)
	case set == Everyone:
		k := KindOf(id)
		return k == Person || k == Bot
	}
	prefix, ok := strings.CutSuffix(set, "/*")
	if !ok || !Wildcard(set) {
		return false
	}
	rest, ok := strings.CutPrefix(id, prefix+"/")
	if !ok {
		return false
	}
	if strings.Contains(prefix, "/") { // "<node>/<app>/*": that bot's logins
		return KindOf(id) == Bot && !strings.Contains(rest, "/")
	}
	return KindOf(id) == Person // "<node>/*": that node's people
}

// ErrShort: an ID taken as input is not written whole. Error says the whole form.
var ErrShort = errors.New("bad_id")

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

// Known is what Parse asks of this node: its own ID (Self), whether a node is one linked here
// (Linked), and whether a name is a bot app here (Bot) or a login of this node (Login).
type Known struct {
	Self   string
	Linked func(node string) bool
	Bot    func(app string) bool
	Login  func(login string) bool
}

func (k Known) node(n string) bool { return n == k.Self || k.Linked != nil && k.Linked(n) }

// LoginID is the ID of login of app at node k.Self (AppLogin's other way): of a node (this one,
// or another linked here) "<app>/<login>"; a bot's "<self>/<app>/<login>".
func (k Known) LoginID(app, login string) string {
	if k.node(app) {
		return PersonOf(app, login)
	}
	return BotOf(k.Self, app, login)
}

// Parse reads id taken as input (a member, a sender in an on's from, an <at id>, a user_id): a
// short form that has a whole one (agent:x, script:x, a bare login of this node, ir_web/…, a
// bot's "<app>/<login>") a *ShortError naming the whole form; any other as it is (a whole ID, a
// wildcard; one of no node here, or no ID at all, left to what takes it: an <at id> that names
// no one names no one).
func (k Known) Parse(id string) (string, error) {
	id = strings.TrimSpace(id)
	short := func(full string) error { return &ShortError{ID: id, Full: full} }
	switch {
	case id == AnyAgent:
		return id, nil
	case strings.HasPrefix(id, AgentPrefix) || strings.HasPrefix(id, ScriptPrefix):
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
	case !k.node(node) && k.Bot != nil && k.Bot(node):
		return "", short(k.Self + "/" + id)
	}
	return id, nil
}
