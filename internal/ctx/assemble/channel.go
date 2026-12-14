package assemble

import (
	"strconv"
	"strings"

	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/prompts"
)

// The caps of a channel's words (docs/inputs.md): at most MaxMsgs messages and MaxChars of their
// words, the latest kept, the rest counted in <more>. The message that calls the agent is not cut
// unless it has more than CallMax characters; then the rest is pointed to.
const (
	MaxMsgs  = 20
	MaxChars = 4000
	CallMax  = 20000
)

// Member is a name, its platform and the stable member ID in the channel.
type Member = deliver.Mention

// Msg is a message of a channel as an agent is given it: its number (0: none, a reaction), its
// author by name, the message it answers (0: none), its words as written for an agent (Body:
// escaped, its mentions <at name/>), and Left: how many characters were cut off its end. From:
// its author's member ID, for the members table; not written.
type Msg struct {
	Seq      int64
	Author   string
	Platform string // external Link node or Bot platform name, empty for this node's own members
	AuthorID string // stable member ID emitted inline on a non-agent author's first message in context
	From     string
	Quote    int64
	Body     string
	Left     int
	// Event: not words but something that happened (an <event>; Author, Body, Quote none).
	Event *Event
}

// Event is something that happened in a channel as an agent is given it among the messages
// (docs/inputs.md "事件"): its Type (join, leave, rename: those alone are given), who did it (By,
// by name; "" no one), whom it is of (Nick; From: a rename's old name).
type Event struct{ Type, By, Nick, From, Platform string }

// EventGiven: events of these types are given an agent among a channel's messages; the rest
// are not.
var EventGiven = map[string]bool{"join": true, "leave": true, "rename": true}

// Guild is the folder group a channel is in as an agent is given it: its id and name ("" in
// none) and its folder, written as a place is ("@Kumo-2:~/x", "mac:/Users/k/x").
type Guild struct{ ID, Name, Folder string }

// Channel is what a channel's words (<channel>) say this time (docs/inputs.md "三种话"): the
// middle layer chose what goes (the ledger); here it is written. Name and Members are given only
// where the ledger lacks them or they changed ("": none, nil: none), with NamedBy: who gave the
// name, as the members table names them ("" not known); Ir: the Iridium the channel is on, where
// that is not the one that runs the agent. Guild is given as Members is (nil: none).
type Channel struct {
	ID, Name, NamedBy, Ir string
	Guild                 *Guild
	Members               []Member
	TodoTitle             bool
	More                  int
	Msgs                  []Msg
	// Pull: the agent has ir to read a cut message whole with.
	Pull bool
}

// ChannelPart is c written: <channel> with its sections guild, members, todo, more, messages.
func ChannelPart(c Channel) Part {
	p := Part{Kind: KindChannel, Open: prompts.Must("channel-open", c), Close: prompts.Must("channel-close", nil)}
	if c.Guild != nil {
		p.Sections = append(p.Sections, Section{Name: "guild", Text: prompts.Must("guild", c.Guild)})
	}
	if c.Members != nil {
		p.Sections = append(p.Sections, Section{Name: "members", Text: prompts.Must("members", c.Members)})
	}
	if c.TodoTitle {
		p.Sections = append(p.Sections, Section{Name: "todo", Text: prompts.Must("todo-title", c.ID)})
	}
	if c.More > 0 {
		p.Sections = append(p.Sections, Section{Name: "more", Text: prompts.Must("more", c.More)})
	}
	var msgs []string
	for _, m := range c.Msgs {
		if e := m.Event; e != nil {
			body := prompts.Must("event-"+e.Type, e)
			msgs = append(msgs, prompts.Must("event", map[string]any{"Seq": m.Seq, "Type": e.Type, "By": e.By, "Body": body}))
			continue
		}
		body := m.Body
		if m.Left > 0 {
			body += prompts.Must("cut", map[string]any{"Left": m.Left, "Pull": c.Pull, "Channel": c.ID, "Seq": m.Seq})
		}
		msgs = append(msgs, prompts.Must("message", map[string]any{"Seq": m.Seq, "Author": m.Author, "Platform": m.Platform, "AuthorID": m.AuthorID, "Quote": m.Quote, "Body": body}))
	}
	p.Sections = append(p.Sections, Section{Name: "messages", Text: strings.Join(msgs, "\n")})
	return p
}

// ChannelWords is c as an Injection of its own.
func ChannelWords(c Channel) Injection { return Of(ChannelPart(c)) }

// Behind is what an agent's ir is refused with when it is too far behind channel c, or a message
// it has not seen mentions it: how many, and c's messages.
func Behind(c Channel, count int, named bool) Injection {
	line := words(KindToolResult, "behind", prompts.Must("behind", map[string]any{"Count": count, "Named": named}))
	return Of(line, ChannelPart(c))
}

// Fit chooses of msgs (oldest first, none of them the agent's own) what is given (docs/inputs.md):
// the latest, at most MaxMsgs and MaxChars of words; calling: the last is the message that calls
// the agent, given whole up to CallMax characters and not counted. more: how many are left out.
func Fit(msgs []Msg, calling bool) (out []Msg, more int) {
	var last *Msg
	if calling && len(msgs) > 0 {
		m := msgs[len(msgs)-1]
		m.Body, m.Left = cutBody(m.Body, CallMax)
		last, msgs = &m, msgs[:len(msgs)-1]
	}
	left := MaxChars
	i := len(msgs)
	for i > 0 && len(msgs)-i < MaxMsgs-btoi(last != nil) {
		m := msgs[i-1]
		n := Chars(m.Body)
		if n > left {
			if i == len(msgs) && left > 0 {
				// The latest alone is more than all may be: it is given cut.
				m.Body, m.Left = cutBody(m.Body, left)
				msgs[i-1] = m
				i--
			}
			break
		}
		left -= n
		i--
	}
	out = append(out, msgs[i:]...)
	if last != nil {
		out = append(out, *last)
	}
	return out, i
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// cutBody is body cut to at most max characters, not inside an escape or an element, and how many
// were cut off.
func cutBody(body string, max int) (string, int) {
	r := []rune(body)
	if len(r) <= max {
		return body, 0
	}
	cut := string(r[:max])
	if i := strings.LastIndexAny(cut, "&<"); i >= 0 && !strings.ContainsAny(cut[i:], ";>") {
		cut = cut[:i]
	}
	return cut, len(r) - Chars(cut)
}

// Given is a message of a channel as an agent was given it, read back out of the text (Given): its
// number ("" none), who said it, its words as written for the agent.
type Given struct {
	ID       string
	Seq      int64
	Who      string
	Platform string
	Words    string
}

const channelOpen = `<channel id="`

// ChannelOf is the id of the first channel text gives words of ("" none).
func ChannelOf(text string) string {
	i := strings.Index(text, channelOpen)
	if i < 0 {
		return ""
	}
	rest := text[i+len(channelOpen):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return prompts.Unbody(rest[:end])
}

// Messages are the messages text (an injection's whole text) gives of its channels, in order: the
// one that called the agent last. Their words as given, escapes and all.
func Messages(text string) []Given {
	var out []Given
	for {
		i := strings.Index(text, "<message")
		if i < 0 {
			return out
		}
		text = text[i+len("<message"):]
		head, rest, ok := strings.Cut(text, ">")
		if !ok {
			return out
		}
		var g Given
		if _, id, ok := strings.Cut(head, `id="`); ok {
			g.ID, _, _ = strings.Cut(id, `"`)
			g.Seq, _ = strconv.ParseInt(g.ID, 10, 64)
		}
		if a, ok := strings.CutPrefix(rest, `<author name="`); ok {
			if tag, after, ok := strings.Cut(a, `/>`); ok {
				name, attrs, _ := strings.Cut(tag, `"`)
				g.Who, rest = prompts.Unbody(name), after
				if _, p, ok := strings.Cut(attrs, `platform="`); ok {
					plat, _, _ := strings.Cut(p, `"`)
					g.Platform = prompts.Unbody(plat)
				}
			}
		}
		body, after, ok := strings.Cut(rest, "</message>")
		if !ok {
			return out
		}
		g.Words, text = body, after
		out = append(out, g)
	}
}

// Calling is the words of the message that called the agent in text (its last), as they were
// written, mentions as @name: ok false where text gives no channel's message.
func Calling(text string) (string, bool) {
	ms := Messages(text)
	if len(ms) == 0 || !Framed(text) {
		return "", false
	}
	return Plain(ms[len(ms)-1].Words), true
}

// Plain is words as given to an agent, read back: a quote's mark gone, a mention as @name, a cut
// pointer as written, escapes undone.
func Plain(body string) string {
	var b strings.Builder
	for {
		i := strings.Index(body, "<")
		if i < 0 {
			b.WriteString(body)
			break
		}
		b.WriteString(body[:i])
		tag, rest, ok := strings.Cut(body[i:], ">")
		if !ok {
			b.WriteString(body[i:])
			break
		}
		if n, ok := strings.CutPrefix(tag, `<at name="`); ok {
			n, _, _ = strings.Cut(n, `"`)
			b.WriteString("@" + n)
		} else if strings.HasPrefix(tag, `<at type="all"`) {
			b.WriteString("@全体成员")
		} else if strings.HasPrefix(tag, `<at role="agent"`) {
			b.WriteString("@全体Agent")
		}
		body = rest
	}
	return strings.TrimSpace(prompts.Unbody(b.String()))
}

// Escape is words as a channel's words have them: & and < escaped (Satori).
func Escape(s string) string { return prompts.Body(s) }

// At writes the member's platform on an external or ambiguous name.
func At(name, platform string, qualified bool) string {
	tag := `<at name="` + prompts.Attr(name) + `"`
	if platform != "" || qualified {
		tag += ` platform="` + prompts.Attr(platform) + `"`
	}
	return tag + `/>`
}

// Hash names a text: what a ledger keeps of it.
func Hash(s string) string { return prompts.Hash(s) }

// PostedInWork is what an agent's ir is answered with once it posted in its own work channel in
// its turn (the message is sent all the same): in (what it had not seen there; none, empty), and
// a line that its output is posted there by itself.
func PostedInWork(in Injection) Injection {
	return in.Then(Of(words(KindToolResult, "work-channel", prompts.Must("posted-in-work", nil))))
}
