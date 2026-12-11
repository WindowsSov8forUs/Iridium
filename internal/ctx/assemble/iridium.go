package assemble

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/prompts"
)

// Iridium is what Iridium's words (<iridium>) say to a session's agent this time (docs/inputs.md
// "三种话"): what changed since its ledger, what it is to do, what happened. The middle layer
// chooses them (the ledger); here they are written.
type Iridium struct {
	Changed []Changed
	// Prompt: the system prompt's changed sections as they are now (PromptNow), "" none: for an
	// agent whose process holds an older system prompt (a <changed> says only why).
	Prompt string
	// TodoName: it has no name and is asked to choose one; Avoid, what it is not to begin with
	// (NameStarts). TodoColor: it has no colour and is asked to choose one, with its name where it
	// has none either; Free, the colours it may choose: those no other agent of its work channel
	// has (all six where that is not known or every one is taken).
	TodoName  bool
	Avoid     []string
	TodoColor bool
	Free      []string
	// Computers: the line of the computers the person this turn is for may use (ComputersLine;
	// "" none to tell).
	Computers string
	// Events: lines of what happened (Event), in order.
	Events []string
}

// Todo is what the to-do of a name and a colour is written of (iridium.tmpl todo-name).
type Todo struct {
	Name, Color bool
	Avoid, Free []string
}

// Changed is a change told: why (one formal line), and what it is now ("" none).
type Changed struct {
	Reason string
	Text   string
}

// Empty: nothing to say.
func (w Iridium) Empty() bool {
	return len(w.Changed) == 0 && w.Prompt == "" && !w.TodoName && !w.TodoColor && w.Computers == "" && len(w.Events) == 0
}

// IridiumPart is w written: <iridium> with its sections changed, todo and events; an empty part
// for nothing to say.
func IridiumPart(w Iridium) Part {
	if w.Empty() {
		return Part{Kind: KindIridium}
	}
	p := Part{Kind: KindIridium, Open: "<iridium>", Close: "</iridium>"}
	var changed []string
	for _, c := range w.Changed {
		changed = append(changed, prompts.Must("changed", c))
	}
	p.Sections = append(p.Sections, Section{Name: "changed", Text: strings.Join(changed, "\n")})
	if w.Prompt != "" {
		p.Sections = append(p.Sections, Section{Name: "prompt", Text: prompts.Must("prompt-now", w.Prompt)})
	}
	if w.TodoName || w.TodoColor {
		t := Todo{Name: w.TodoName, Color: w.TodoColor, Free: w.Free}
		if w.TodoName {
			t.Avoid = w.Avoid
		}
		p.Sections = append(p.Sections, Section{Name: "todo", Text: prompts.Must("todo-name", t)})
	}
	p.Sections = append(p.Sections, Section{Name: "computers", Text: w.Computers})
	p.Sections = append(p.Sections, Section{Name: "events", Text: strings.Join(w.Events, "\n")})
	return p
}

// Computer is a computer the person a turn is for may use: by the name ir sh takes (@<name> this
// Iridium's host), its system ("linux", "darwin", "windows"; "" not known), not connected now.
type Computer struct {
	Name, OS string
	Offline  bool
}

// ComputersLine is the line in <iridium> of the computers person (their name) may use, so that
// the agent need not look them up (kumo, 2026-12-08): each by its name, its system, whether it is
// not connected; none, said so.
func ComputersLine(person string, cs []Computer) string {
	var list []string
	for _, c := range cs {
		var about []string
		if o := systems[c.OS]; o != "" {
			about = append(about, o)
		}
		if c.Offline {
			about = append(about, "not connected")
		}
		if len(about) > 0 {
			list = append(list, c.Name+" ("+strings.Join(about, ", ")+")")
		} else {
			list = append(list, c.Name)
		}
	}
	return prompts.Must("computers", map[string]any{"Person": person, "List": list})
}

// PromptChanged is what tells a session the system prompt's section changed since it was given
// one: the reasons of its changes (prompts/changes.json), one <changed> a section. The reasons
// alone, each what changed: the section again whole, in the user's turn, was taken for a message
// and its tool instructions said back in the channel (Codex; kumo, 2026-12-09).
func PromptChanged(cs []prompts.Change) []Changed {
	var out []Changed
	at := map[string]int{}
	for _, c := range cs {
		if i, ok := at[c.Section]; ok {
			out[i].Reason += "; " + c.Reason
			continue
		}
		at[c.Section] = len(out)
		out = append(out, Changed{Reason: c.Reason})
	}
	return out
}

// The changes a person made, as a <changed> tells them: why, and the section now where it has one.
func ChangedName(name string) Changed { return Changed{Reason: prompts.Must("changed-name", name)} }
func ChangedColor(c string) Changed   { return Changed{Reason: prompts.Must("changed-color", c)} }
func ChangedModel(m string) Changed   { return Changed{Reason: prompts.Must("changed-model", m)} }
func ChangedMode(m string) Changed    { return Changed{Reason: prompts.Must("changed-mode", m)} }
func ChangedPersona(s Self) Changed {
	return Changed{Reason: prompts.Must("changed-persona", nil), Text: s.Section("role")}
}
func ChangedMemory(s Self) Changed {
	return Changed{Reason: prompts.Must("changed-memory", nil), Text: s.Section("memory")}
}

// SecretStored is the event of a credential a person stored from the composer (its draft then
// says {{NAME}} in the value's place; kumo, 2026-12-01): its name, what shows of its value
// (glimpse, never the value), its note, how to use it.
func SecretStored(name, glimpse, note string) string {
	if note = oneLine(note); note != "" {
		note = " — " + note
	}
	return prompts.Must("event-secret", map[string]string{"Name": name, "Glimpse": glimpse, "Note": note, "Placeholder": "{{" + name + "}}"})
}

// Silent is the event told the agent that started another (nick): that one was called in channel
// (its name) for message seq and its turn ended with nothing said there.
func Silent(nick, channel string, seq int64) string {
	return prompts.Must("event-silent", map[string]any{"Nick": nick, "Channel": channel, "Seq": seq})
}

// PlainAt is the event told an agent whose reply in channel wrote names as plain @ text, which
// calls no one.
func PlainAt(channel string, names []string) string {
	for i, n := range names {
		names[i] = "@" + n
	}
	return prompts.Must("event-plain-at", map[string]string{"Channel": channel, "Names": strings.Join(names, ", ")})
}

// NameTaken is the event told an agent given a name in channel ch (its name, id) because other
// goes by its own name there: it goes by nick there, and how to choose another.
func NameTaken(chName, ch, other, name, nick string) string {
	return prompts.Must("event-name-taken", map[string]string{"Channel": chName, "ID": ch, "Other": other, "Name": name, "Nick": nick})
}

// Greet is the event told an agent just added to a channel, by (its inviter's name; "" none):
// to greet those there, saying who it is (kumo, 2026-11-16).
func Greet(by string) string { return prompts.Must("event-greet", map[string]string{"By": by}) }

// QuotaBack is the event of the agent's quota come back, its work in channel to go on with.
func QuotaBack(channel string) string { return prompts.Must("event-quota", channel) }

// Resumed is the event of Iridium restarted while the agent worked for channel.
func Resumed(channel string) string { return prompts.Must("event-resumed", channel) }

// Approval is an open permission ask forwarded to an agent approver.
type Approval struct {
	Asker, Channel, Card, Tool, Cwd, Reason, Input string
}

// ApproveRequest is the concise event sent to an agent designated as a permission approver.
func ApproveRequest(a Approval) string { return prompts.Must("event-approve", a) }

// Latest is the number of the system prompt's last change (prompts/changes.json): what one made
// now has.
func Latest() int { return prompts.Latest() }

// ChangedSince are the changes of the system prompt of s after change n, its sections it has.
func ChangedSince(s Self, n int) []Changed { return PromptChanged(prompts.Since(n, s.Has)) }

// PromptNow is the sections of the system prompt of s changed after change n, as they are now,
// in the system prompt's order ("" none): what an agent whose process holds the older one lacks.
func PromptNow(s Self, n int) string {
	changed := map[string]bool{}
	for _, c := range prompts.Since(n, s.Has) {
		changed[c.Section] = true
	}
	var out []string
	for _, name := range SystemSections {
		if t := s.Section(name); changed[name] && t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}

const promptOpen, promptClose = "<prompt-now ", "</prompt-now>"

// TakePrompt takes the system prompt's sections (Iridium's <prompt-now>) out of in, for a driver
// that gives them as the agent's developer instructions rather than in the user's turn: them,
// the block whole ("" none), and in without it. The same block wherever in came from (a channel's
// call, another Iridium's), as text.
func TakePrompt(in Injection) (prompt string, rest Injection) {
	text := in.String()
	i := strings.Index(text, "\n"+promptOpen)
	if !strings.HasPrefix(text, "<iridium>\n") || i < 0 {
		return "", in
	}
	j := strings.Index(text[i:], "\n"+promptClose+"\n")
	if j < 0 {
		return "", in
	}
	j += i + len("\n"+promptClose)
	return text[i+1 : j], Input(text[:i] + text[j:])
}

// NameStarts are the first two letters of the recent names (the latest 25 chosen here), each
// once, sorted: what a name to be chosen does not begin with. Told a letter to begin with, agents
// took its most common name, Mio for M, again and again (kumo, 2026-12-07); kept from a whole
// beginning, its variants go too (Mio, Mika, Miku). A Chinese name is its pinyin (克劳德: Ke;
// kumo, 2026-12-07); one beginning with neither (a digit, kana) is none.
func NameStarts(recent []string) []string {
	latin := func(r rune) bool { return r < unicode.MaxASCII && unicode.IsLetter(r) }
	seen := map[string]bool{}
	var out []string
	for _, n := range recent {
		rs := []rune(n)
		if len(rs) > 0 && unicode.Is(unicode.Han, rs[0]) {
			// Its first character's two letters; one of one letter (阿: A), the next's first too.
			p := hanziStart(rs[0])
			if len(p) == 1 && len(rs) > 1 {
				p += strings.ToLower(hanziStart(rs[1])[:min(1, len(hanziStart(rs[1])))])
			}
			rs = []rune(p)
		}
		if len(rs) == 0 || !latin(rs[0]) {
			continue
		}
		start := string(unicode.ToUpper(rs[0]))
		if len(rs) > 1 && latin(rs[1]) {
			start += string(unicode.ToLower(rs[1]))
		}
		if !seen[start] {
			seen[start] = true
			out = append(out, start)
		}
	}
	slices.Sort(out)
	return out
}

// hanziStart is the first two letters of c's pinyin, the first capital ("" a character not in
// hanzi).
func hanziStart(c rune) string {
	i := strings.IndexRune(hanzi, c)
	if i < 0 {
		return ""
	}
	i = utf8.RuneCountInString(hanzi[:i])
	j, _ := slices.BinarySearch(hanziAt, i+1)
	return hanziRun[j-1]
}

// AutoDenied is the event told an agent (session id) whose step its auto mode denied: a person may
// confirm it (POST internal/sessions/<id>/confirm), rather than the agent stopping to explain.
func AutoDenied(id string) string { return prompts.Must("event-denied", id) }

// Compacted is the event told an agent at its first input after its context was compacted: its
// output in a turn is posted to its work channel (channel, its name), message.create is for the
// others (agents posted their replies there twice).
func Compacted(channel string) string {
	return prompts.Must("event-compacted", map[string]string{"Channel": channel})
}

// WorkMoved is the event told an agent whose turn's work channel (now, its name) is another than
// its last turn's (old, its name; oldID, its id): how to post there.
func WorkMoved(now, old, oldID string) string {
	return prompts.Must("event-work-moved", map[string]string{"New": now, "Old": old, "OldID": oldID})
}

// JoinedFrom is the line before the words of channel from (its name; id, its id) that a call
// from there steered into the agent's running turn, whose work channel is work (its name): its
// output still goes to work; how to answer from.
func JoinedFrom(from, id, work string) string {
	return prompts.Must("event-joined-from", map[string]string{"From": from, "ID": id, "Work": work})
}
