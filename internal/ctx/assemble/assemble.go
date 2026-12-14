// Package assemble is the assembly layer of what Iridium gives an agent (docs/inputs.md): it
// renders the templates of internal/prompts with what is known into an Injection, kept as parts
// and sections so that what each costs is seen. Three kinds of text are Iridium's:
//
//   - the system prompt (System): <self>, <glossary>, <rules>, <ir>, <role>;
//   - Iridium's words (IridiumPart): <iridium> with <changed>, <todo> and events, of the session;
//   - a channel's words (ChannelPart): <channel> with <members>, <todo>, <more>, <work> and the
//     messages, of one channel.
//
// What goes when (the timings, the ledger) is the middle layer's (internal/relay); handing it
// over the drivers'. An Injection is made only here: its fields are unexported, so code elsewhere
// cannot hand an agent a string of its own. Words that are not Iridium's (a person's message, the
// words that come with a no) go in through Input and Message, marked as such.
package assemble

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/prompts"
)

// Kind is what a part of an Injection is.
type Kind string

const (
	KindSystem  Kind = "system"  // the system prompt
	KindIridium Kind = "iridium" // Iridium's words: <iridium>
	KindChannel Kind = "channel" // a channel's words: <channel>
	// KindMessage: words that are not Iridium's (a direct message with its sender's tag, a
	// command), and the lines that go with them.
	KindMessage    Kind = "message"
	KindToolResult Kind = "tool-result" // what a tool call of the agent's is answered with
)

// Section is a named piece of a part: its name and its text.
type Section struct {
	Name string
	Text string
}

// Part is one kind of text in an Injection: its open and close (a block's tags, "" none) and its
// sections between, each on a line of its own.
type Part struct {
	Kind        Kind
	Open, Close string
	Sections    []Section
}

// String is the part's text.
func (p Part) String() string {
	var lines []string
	if p.Open != "" {
		lines = append(lines, p.Open)
	}
	for _, s := range p.Sections {
		if s.Text != "" {
			lines = append(lines, s.Text)
		}
	}
	if p.Close != "" {
		lines = append(lines, p.Close)
	}
	if p.Open == "" && p.Close == "" {
		return strings.Join(lines, "")
	}
	return strings.Join(lines, "\n")
}

// Injection is text for an agent, in parts. The zero Injection is empty.
type Injection struct {
	parts []Part
}

// Of is an Injection of parts, in order; empty parts are left out.
func Of(parts ...Part) Injection {
	var in Injection
	for _, p := range parts {
		if p.String() != "" {
			in.parts = append(in.parts, p)
		}
	}
	return in
}

// Kind is its first part's kind ("" empty).
func (in Injection) Kind() Kind {
	if len(in.parts) == 0 {
		return ""
	}
	return in.parts[0].Kind
}

// Parts are its parts (a copy).
func (in Injection) Parts() []Part { return append([]Part(nil), in.parts...) }

// String is the exact text given to the agent: its parts, each on lines of its own; words that
// are not Iridium's and what follows them as they are.
func (in Injection) String() string {
	var b strings.Builder
	for i, p := range in.parts {
		if i > 0 && (p.Kind != KindMessage || in.parts[i-1].Kind != KindMessage) {
			b.WriteByte('\n')
		}
		b.WriteString(p.String())
	}
	return b.String()
}

// Then is in with more after it, as one.
func (in Injection) Then(more Injection) Injection {
	return Injection{parts: append(append([]Part(nil), in.parts...), more.parts...)}
}

// Empty: nothing in it.
func (in Injection) Empty() bool { return in.String() == "" }

// Chars is how many characters s has: what an injection's size is counted in.
func Chars(s string) int { return utf8.RuneCountInString(s) }

// SectionSize is a section as it is kept: its name and how many characters it has.
type SectionSize struct {
	Name  string `json:"name"`
	Chars int    `json:"chars"`
}

// PartSize is a part as it is kept: its kind, its sections' sizes, its own (tags too).
type PartSize struct {
	Kind     Kind          `json:"kind"`
	Sections []SectionSize `json:"sections,omitempty"`
	Chars    int           `json:"chars"`
}

// Record is an Injection as it is kept (the injections table; docs/inputs.md "记账"): each part's
// kind and sections with their sizes, the whole size and the whole text as the agent got it.
type Record struct {
	Kind  Kind       `json:"kind"`
	Parts []PartSize `json:"parts"`
	Chars int        `json:"chars"`
	Text  string     `json:"text,omitempty"`
}

// Record is what to keep of it.
func (in Injection) Record() Record {
	r := Record{Kind: in.Kind(), Text: in.String()}
	for _, p := range in.parts {
		ps := PartSize{Kind: p.Kind, Chars: Chars(p.String())}
		for _, s := range p.Sections {
			if s.Text != "" {
				ps.Sections = append(ps.Sections, SectionSize{Name: s.Name, Chars: Chars(s.Text)})
			}
		}
		r.Parts = append(r.Parts, ps)
	}
	r.Chars = Chars(r.Text)
	return r
}

// wire is an Injection as it crosses to another Iridium (internal/sessions).
type wire struct {
	Parts []wirePart `json:"parts,omitempty"`
}

type wirePart struct {
	Kind     Kind          `json:"kind"`
	Open     string        `json:"open,omitempty"`
	Close    string        `json:"close,omitempty"`
	Sections []wireSection `json:"sections,omitempty"`
	// Text: a part of an Iridium before 0.2.112, which kept no sections.
	Text string `json:"text,omitempty"`
}

type wireSection struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

func (in Injection) MarshalJSON() ([]byte, error) {
	var w wire
	for _, p := range in.parts {
		wp := wirePart{Kind: p.Kind, Open: p.Open, Close: p.Close}
		for _, s := range p.Sections {
			wp.Sections = append(wp.Sections, wireSection(s))
		}
		w.Parts = append(w.Parts, wp)
	}
	return json.Marshal(w)
}

func (in *Injection) UnmarshalJSON(b []byte) error {
	var w wire
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*in = Injection{}
	for _, wp := range w.Parts {
		p := Part{Kind: wp.Kind, Open: wp.Open, Close: wp.Close}
		for _, s := range wp.Sections {
			p.Sections = append(p.Sections, Section(s))
		}
		if wp.Text != "" && len(p.Sections) == 0 {
			p.Sections = []Section{{Name: "text", Text: wp.Text}}
		}
		if p.Kind == "" {
			p.Kind = KindMessage
		}
		in.parts = append(in.parts, p)
	}
	return nil
}

// words is a part of words that are not Iridium's.
func words(kind Kind, name, s string) Part {
	return Part{Kind: kind, Sections: []Section{{Name: name, Text: s}}}
}

// Input is words that are not Iridium's, as they are: a person's or an app's message. A driver
// gets them through Message; alone they are for a test of one.
func Input(s string) Injection { return Of(words(KindMessage, "words", s)) }

// Message is the line an agent gets for a direct message from a sender: "[tag] " and the words
// (the terminal's ID for a sender without a tag); a slash command alone, as typed; a channel's or
// Iridium's words (Framed) as they are.
func Message(tag, terminal, said string) Injection {
	if strings.HasPrefix(said, "/") || Framed(said) {
		return Input(said)
	}
	if tag == "" {
		tag = terminal
	}
	return Of(Part{Kind: KindMessage, Sections: []Section{{Name: "tag", Text: prompts.Must("tag", tag)}, {Name: "words", Text: said}}})
}

// Framed: text is Iridium's words or a channel's (it begins with <iridium> or <channel …>), given
// to the agent as it is, no sender's tag before it.
func Framed(text string) bool {
	return strings.HasPrefix(text, "<iridium>") || strings.HasPrefix(text, "<channel ")
}

// Attachment is the line a message gets for a file that came with it: its path where the agent
// runs, in inline code.
func Attachment(path string) string { return prompts.Must("attachment", path) }

// AttachmentNot is the line for a file that came with a message and is not where the agent runs:
// its name, and why it did not go there (a file of a channel of another Iridium's, too large, an
// Iridium too old to take it).
func AttachmentNot(name, why string) string {
	return prompts.Must("attachment-not", struct{ Name, Why string }{name, why})
}

// Denied is what the agent's call is answered with after a no to an ask: the words that came with
// it, or Iridium's for none.
func Denied(message string) Injection {
	if message != "" {
		return Of(words(KindToolResult, "words", message))
	}
	return Of(words(KindToolResult, "denied", prompts.Must("denied", nil)))
}

// ParseFramed splits a framed <iridium>/<channel> text back into PartSize entries with section
// character counts, for records received as plain text across an older Link.
func ParseFramed(text string) ([]PartSize, bool) {
	rest := strings.TrimSpace(text)
	if !Framed(rest) {
		return nil, false
	}
	var parts []PartSize
	for rest != "" {
		switch {
		case strings.HasPrefix(rest, "<iridium>\n") || rest == "<iridium>\n</iridium>":
			end := strings.Index(rest, "</iridium>")
			if end < 0 {
				return nil, false
			}
			block := rest[:end+len("</iridium>")]
			body := strings.TrimPrefix(block, "<iridium>\n")
			body = strings.TrimSuffix(body, "</iridium>")
			body = strings.TrimSuffix(body, "\n")
			parts = append(parts, parseIridiumBlock(block, body))
			rest = strings.TrimPrefix(rest[end+len("</iridium>"):], "\n")
		case strings.HasPrefix(rest, "<channel "):
			end := strings.Index(rest, "</channel>")
			if end < 0 {
				return nil, false
			}
			block := rest[:end+len("</channel>")]
			nl := strings.IndexByte(block, '\n')
			if nl < 0 {
				return nil, false
			}
			body := strings.TrimSuffix(block[nl+1:], "</channel>")
			body = strings.TrimSuffix(body, "\n")
			parts = append(parts, parseChannelBlock(block, body))
			rest = strings.TrimPrefix(rest[end+len("</channel>"):], "\n")
		default:
			if len(parts) == 0 {
				return nil, false
			}
			parts = append(parts, PartSize{Kind: KindMessage, Sections: []SectionSize{{Name: "words", Chars: Chars(rest)}}, Chars: Chars(rest)})
			rest = ""
		}
	}
	return parts, len(parts) > 0
}

func parseIridiumBlock(block, body string) PartSize {
	p := PartSize{Kind: KindIridium, Chars: Chars(block)}
	var changed, prompt, todo, computers, events []string
	lines := strings.Split(body, "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if l == "" {
			continue
		}
		switch {
		case strings.HasPrefix(l, "<changed"):
			if strings.Contains(l, "</changed>") || strings.HasSuffix(l, "/>") {
				changed = append(changed, l)
			} else {
				buf := []string{l}
				for i+1 < len(lines) {
					i++
					buf = append(buf, lines[i])
					if strings.Contains(lines[i], "</changed>") {
						break
					}
				}
				changed = append(changed, strings.Join(buf, "\n"))
			}
		case strings.HasPrefix(l, "<update "), strings.HasPrefix(l, "<prompt-now"):
			closeTag := "</update>"
			if strings.HasPrefix(l, "<prompt-now") {
				closeTag = "</prompt-now>"
			}
			buf := []string{l}
			if !strings.Contains(l, closeTag) {
				for i+1 < len(lines) {
					i++
					buf = append(buf, lines[i])
					if strings.Contains(lines[i], closeTag) {
						break
					}
				}
			}
			prompt = append(prompt, strings.Join(buf, "\n"))
		case strings.HasPrefix(l, "<todo>"):
			buf := []string{l}
			if !strings.Contains(l, "</todo>") {
				for i+1 < len(lines) {
					i++
					buf = append(buf, lines[i])
					if strings.Contains(lines[i], "</todo>") {
						break
					}
				}
			}
			todo = append(todo, strings.Join(buf, "\n"))
		case strings.Contains(l, "'s computers: ") || strings.HasPrefix(l, "computers: "):
			computers = append(computers, l)
		default:
			events = append(events, l)
		}
	}
	add := func(name string, xs []string) {
		if len(xs) > 0 {
			p.Sections = append(p.Sections, SectionSize{Name: name, Chars: Chars(strings.Join(xs, "\n"))})
		}
	}
	add("changed", changed)
	add("prompt", prompt)
	add("todo", todo)
	add("computers", computers)
	add("events", events)
	return p
}

func parseChannelBlock(block, body string) PartSize {
	p := PartSize{Kind: KindChannel, Chars: Chars(block)}
	var guild, members, todo, more, messages []string
	lines := strings.Split(body, "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if l == "" {
			continue
		}
		switch {
		case strings.HasPrefix(l, "<guild ") && len(messages) == 0:
			guild = append(guild, l)
		case l == "<members>" && len(messages) == 0:
			buf := []string{l}
			for i+1 < len(lines) {
				i++
				buf = append(buf, lines[i])
				if lines[i] == "</members>" {
					break
				}
			}
			members = append(members, strings.Join(buf, "\n"))
		case strings.HasPrefix(l, "<todo>") && len(messages) == 0:
			buf := []string{l}
			if !strings.Contains(l, "</todo>") {
				for i+1 < len(lines) {
					i++
					buf = append(buf, lines[i])
					if strings.Contains(lines[i], "</todo>") {
						break
					}
				}
			}
			todo = append(todo, strings.Join(buf, "\n"))
		case strings.HasPrefix(l, "<more ") && len(messages) == 0:
			more = append(more, l)
		default:
			messages = append(messages, l)
		}
	}
	add := func(name string, xs []string) {
		if len(xs) > 0 {
			p.Sections = append(p.Sections, SectionSize{Name: name, Chars: Chars(strings.Join(xs, "\n"))})
		}
	}
	add("guild", guild)
	add("members", members)
	add("todo", todo)
	add("more", more)
	add("messages", messages)
	return p
}
