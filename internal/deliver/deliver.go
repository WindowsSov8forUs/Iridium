// Package deliver decides who a message said in a channel wakes (docs/channels.md "投递"): pure
// rules over the message's words, who said it and the channel's agents. It sends nothing.
package deliver

import (
	"slices"
	"strings"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/ident"

	"github.com/kumoSleeping/iridium/internal/api"
)

// MaxHops is how many times in a row agents (and the scripts they set off) may wake one another
// since a person last spoke, by naming or by a subscription alike: a backstop, far past what
// work handed on among agents comes to, with a person away (kumo, 2026-11-26; 4 from 2026-11-23,
// which stopped a run of work one led). Reached, the channel says it is paused and a person may
// go on (继续).
const MaxHops = 30

// MaxIdle is how many times in a row agents may wake one another with turns of words alone, no
// tool called: talk going round (thanks back and forth, asking again), paused as MaxHops is.
const MaxIdle = 4

// Agent is an agent of the channel: the session it is, what calls it there (Call: "@" and its
// name in the channel, docs/channels.md "称呼"), and its subscriptions (On): what of the messages that name nobody wakes it (Fires).
// "@" and its user id (IDCall) calls it too.
type Agent struct {
	Session string
	// Member: its user id, "<node>/agent:<session>" (IDCall).
	Member   string
	Call     string
	Platform string
	On       []api.Trigger
}

// Mention identifies a name in a channel. An empty platform is the local node.
type Mention struct{ Name, ID, Platform string }

// Matches finds all members named by an address. An omitted platform searches
// across nodes. An explicit empty platform selects only local members.
func Matches(members []Mention, name, platform string, qualified bool) []Mention {
	var out []Mention
	for _, m := range members {
		if strings.EqualFold(m.Name, name) && (!qualified || strings.EqualFold(m.Platform, platform)) {
			out = append(out, m)
		}
	}
	return out
}

// IDCall is the words that call agent a by its user id, "<node>/agent:<session>": as Satori's
// <at id="<node>/agent:<session>"/> is written in words (satori.AtWords).
func IDCall(a Agent) string { return a.Member }

// Called are the sessions of agents that text calls ("@" and an agent's Call, or its IDCall:
// Mentions), each once, in the order named.
func Called(text string, agents []Agent) []string {
	by := map[string]string{}
	var names []string
	for _, a := range agents {
		for _, n := range []string{a.Call, IDCall(a)} {
			if l := strings.ToLower(n); n != "" && by[l] == "" {
				by[l] = a.Session
				names = append(names, n)
			}
		}
	}
	var out []string
	for _, n := range Mentions(text, names) {
		if s := by[strings.ToLower(n)]; !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// From is who said a message: Member, as a subscription's from names it ("<node>/agent:<session>",
// a login "<node>/<login>"); Session, an agent's. Quiet: it wakes only whom it names, nobody by a receive
// subscription (a script's words; an agent's words on its way, not its turn's last).
type From struct {
	Member  string
	Session string
	Quiet   bool
}

// Decision is what a message does. Wake: the sessions it is delivered to, in the channel's
// order; Named: the sessions of the agents it names (itself aside); Texts: for a session its on woke, the entries
// that did and have words for it (Trigger.Text).
type Decision struct {
	Wake  []string
	Named []string
	Texts map[string][]api.Trigger
}

// The two names that call more than one (the user, 2026-11-13): "@全体成员", everyone in the
// channel, and "@全体Agent", its agents. For the agents both are the same: each is woken as if
// named. No nick may be one of them.
const (
	AllMembers = "全体成员"
	AllAgents  = "全体Agent"
)

// Reserved: n is one of the names that call more than one, whatever its case.
func Reserved(n string) bool {
	return strings.EqualFold(n, AllMembers) || strings.EqualFold(n, AllAgents)
}

// Route decides for a message with words text, said by from, that names the agents of sessions
// named (the middle layer reads its mentions: docs/inputs.md "@"). One that names agents wakes
// them alone; one that names nobody wakes the agents one of whose subscriptions it fires (Fires),
// unless it is quiet. Each is woken once, whatever woke it. The sender is never woken by its own
// words. How many in a row may pass a message on (MaxHops) is counted by the channel.
func Route(text string, named []string, from From, agents []Agent) Decision {
	var d Decision
	for _, s := range named {
		if (s != from.Session || from.Session == "") && !slices.Contains(d.Named, s) && slices.ContainsFunc(agents, func(a Agent) bool { return a.Session == s }) {
			d.Named = append(d.Named, s)
		}
	}
	for _, a := range agents {
		if from.Session != "" && a.Session == from.Session {
			continue
		}
		if len(d.Named) > 0 {
			if slices.Contains(d.Named, a.Session) {
				d.Wake = append(d.Wake, a.Session)
			}
		} else if !from.Quiet && from.Member != "" {
			fired, texts := false, []api.Trigger(nil)
			for _, t := range a.On {
				if _, ok := Fires(t, from.Member, text); ok {
					fired = true
					if t.Text != "" && !slices.ContainsFunc(texts, func(x api.Trigger) bool { return x.Text == t.Text }) {
						texts = append(texts, t)
					}
				}
			}
			if fired {
				d.Wake = append(d.Wake, a.Session)
				if len(texts) > 0 {
					if d.Texts == nil {
						d.Texts = map[string][]api.Trigger{}
					}
					d.Texts[a.Session] = texts
				}
			}
		}
	}
	return d
}

// Fires: subscription t is set off by a message of sender (a login "<app>/<login>", an agent
// "<node>/agent:<session>": its turn's last words, a script "<node>/script:<name>") with words text. A message
// subscription: the sender is one of its from (Receives; none: anyone) and the words have one
// of its words (case not minded; none: any). A command one: a person's "/<command>", args the
// words after it.
func Fires(t api.Trigger, sender, text string) (args string, ok bool) {
	switch {
	case t.Message != nil:
		if len(t.Message.From) > 0 && !Receives(t.Message.From, sender) {
			return "", false
		}
		if len(t.Message.Words) == 0 {
			return "", true
		}
		low := strings.ToLower(text)
		return "", slices.ContainsFunc(t.Message.Words, func(w string) bool { return strings.Contains(low, strings.ToLower(w)) })
	case t.Command != "":
		if ident.IsAgent(sender) {
			return "", false
		}
		return CommandArgs(strings.TrimSpace(text), t.Command)
	}
	return "", false
}

// CommandArgs: body is "/<command>" alone or with words after a space; args, those words.
func CommandArgs(body, command string) (string, bool) {
	rest, ok := strings.CutPrefix(body, "/")
	if !ok || command == "" {
		return "", false
	}
	word, args, _ := strings.Cut(rest, " ")
	word, more, _ := strings.Cut(word, "\n")
	if !strings.EqualFold(word, command) {
		return "", false
	}
	return strings.TrimSpace(strings.TrimSpace(more) + " " + args), true
}

// Reacts are the agents a reaction by from is given (docs/channels.md "表情"): those with a
// message subscription of from's words, of no words in particular; never from itself. A reaction names
// nobody: @ in an emoji calls no one.
func Reacts(from From, agents []Agent) []string {
	var out []string
	for _, a := range agents {
		if from.Session != "" && a.Session == from.Session {
			continue
		}
		if from.Member != "" && slices.ContainsFunc(a.On, func(t api.Trigger) bool {
			return t.Message != nil && len(t.Message.Words) == 0 && (len(t.Message.From) == 0 || Receives(t.Message.From, from.Member))
		}) {
			out = append(out, a.Session)
		}
	}
	return out
}

// Receives: set (a subscription's from) has sender ("<node>/agent:<session>", a login
// "<node>/<login>", "<node>/<app>/<login>"): "*" is every person, not an agent (of any node);
// "agent:*" every agent; "<node>/*" that node's people; "<node>/<app>/*" that bot's logins.
func Receives(set []string, sender string) bool {
	agent := ident.IsAgent(sender)
	for _, e := range set {
		switch {
		case e == sender:
			return true
		case agent:
			if e == api.AnyAgent {
				return true
			}
		case e == "*":
			return true
		case strings.HasSuffix(e, "/*") && ident.Matches(e, sender):
			return true
		}
	}
	return false
}

// ValidNick: a nick is letters, digits, "_" and "-", at most 32 of them, so that "@nick"
// stands out of any words; not one of the names that call more than one.
func ValidNick(n string) bool { return NickSyntax(n) && !Reserved(n) }

// NickSyntax checks the spelling. Reserved names are handled as conflicts on assignment.
func NickSyntax(n string) bool {
	if n == "" || len([]rune(n)) > 32 {
		return false
	}
	for _, r := range n {
		if !nickRune(r) {
			return false
		}
	}
	return true
}

func nickRune(r rune) bool {
	return r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// Mentions are the names (of those given, as given, each once, in the order named) that text
// calls: "@name" standing by itself (not inside a word, an address or a longer name), outside
// code (a fenced block, an inline span) and outside quoted lines ("> "). Case does not matter.
// A name may have what a nick may not (a space, a dot: a model's name; a colon: an agent's
// user id), so the longest that fits is the one named (web/src/chat/channel/lib.ts nickSpans).
func Mentions(text string, names []string) []string {
	if len(names) == 0 || !strings.Contains(text, "@") {
		return nil
	}
	type name struct {
		low  []rune
		name string
	}
	var all []name
	for _, n := range names {
		if n != "" {
			all = append(all, name{[]rune(strings.ToLower(n)), n})
		}
	}
	slices.SortStableFunc(all, func(a, b name) int { return len(b.low) - len(a.low) })
	var out []string
	seen := map[string]bool{}
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced || strings.HasPrefix(t, ">") {
			continue
		}
		rs := []rune(strings.ToLower(line))
		code := false
		for i := 0; i < len(rs); i++ {
			if rs[i] == '`' {
				code = !code
			}
			if code || rs[i] != '@' || (i > 0 && (nickRune(rs[i-1]) || rs[i-1] == '@' || rs[i-1] == '/' || rs[i-1] == '.')) {
				continue
			}
			for _, n := range all {
				end := i + 1 + len(n.low)
				if end <= len(rs) && slices.Equal(rs[i+1:end], n.low) && (end == len(rs) || !nickRune(rs[end])) {
					if l := string(n.low); !seen[l] {
						seen[l] = true
						out = append(out, n.name)
					}
					i = end - 1
					break
				}
			}
		}
	}
	return out
}
