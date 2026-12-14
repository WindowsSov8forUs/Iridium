package session

import (
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
)

// Call is what woke a session's turn, given with what is sent to it (Manager.SendAs,
// sessions.Sessions.SendAs): the Iridium the call came from (Ir: "" this one; on the Iridium that
// runs the session for another, that link's ID), the channel there and its message's number, and
// where the words come from (From, session.From's tag). The agent is told none of it but the
// labels on its input; Iridium keeps it (docs/route.md). Who, Name: whose the call is where it
// was made (the ID its usage is counted to there, as Options.Owner has it) and that one's name,
// so that another Iridium that runs the session counts its use to them, under this one
// (docs/link.md "用量"); "" none known. Face: Who's face there, an address of that Iridium's own
// with its version (?v=), for the one that runs the session to take and show with the usage; ""
// none. Pays: Who is whom the turn is counted to whoever From is (words of another Iridium's
// person in its channel: a person here, docs/link.md "第二步"); kept here, never sent. Computers:
// the places the turn's person may use where the call is made, its host first.
// ComputersFor names that person when different from Who (docs/link.md "能用什么"). Kind,
// Events: what Iridium made the input of where the call was made, for a session another Iridium
// runs (docs/inputs.md "跨 Ir"): CallWords a channel's words calling it, CallTell Iridium's words
// alone ("" neither: a person's own to the session), and that one's events in them (the greet
// after an invite…); the one that runs it writes them with its own words in one <iridium>.
type Call struct {
	Limited bool   `json:"limited,omitempty"`
	Ir      string `json:"ir,omitempty"`
	Channel string `json:"channel,omitempty"`
	Seq     int64  `json:"seq,omitempty"`
	From    string `json:"from,omitempty"`
	Who     string `json:"who,omitempty"`
	Name    string `json:"name,omitempty"`
	Face    string `json:"face,omitempty"`
	Pays    bool   `json:"-"`

	ComputersFor *CallPerson        `json:"computersFor,omitempty"`
	Computers    []api.CallComputer `json:"computers,omitempty"`

	Kind   string              `json:"kind,omitempty"`
	Events []string            `json:"events,omitempty"`
	Parts  []assemble.PartSize `json:"parts,omitempty"`
}

// CallPerson identifies whose computers the prompt describes. It grants no access.
type CallPerson struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// A Call's Kind.
const (
	CallWords = "words"
	CallTell  = "tell"
)

// FromTag is a Call of no channel: words from from alone.
func FromTag(from string) Call { return Call{From: from} }
