package assemble

import (
	"strings"

	"github.com/kumoSleeping/iridium/internal/prompts"
)

// Self is what a hosted agent's system prompt is made of (docs/inputs.md "三种话"): who it is,
// where its driver runs, what it has, and its role's words.
type Self struct {
	// Session: its session's id; ID: its user id, "<node>/agent:<session>" (docs/node.md "身份");
	// Name: the name it chose ("" none yet; docs/channels.md "称呼").
	Session, ID, Name string
	// Ir: the Iridium that runs it, by name; Machine: the computer its driver runs at, OS that
	// computer's system ("linux", "darwin", "windows"), Dir its driver directory.
	Ir, Machine, OS, Dir string
	// Lang: the user's language as the web settings set it ("zh", "en"; "" not known).
	// Agent: the driver kind ("claude", "pi", "dsh", "agy", "codex").
	Lang, Agent string
	// Remote: at another machine than Iridium's own (an executor's); IR: it has ir; Auto: its agent
	// has Claude's auto mode, whose classifier may deny a step.
	Remote, IR, Auto bool
	// Persona: its role's words, as written ("" none).
	Persona string
}

// SystemSections are the system prompt's sections, in order.
var SystemSections = []string{"self", "rules", "ir", "role"}

// Has: the system prompt of s has section name.
func (s Self) Has(name string) bool {
	switch name {
	case "ir":
		return s.IR
	case "role":
		return s.Persona != ""
	}
	return true
}

var systems = map[string]string{"linux": "Linux", "darwin": "macOS", "windows": "Windows"}
var languages = map[string]string{"zh": "Chinese", "en": "English"}

// view is s as the templates read it.
type view struct {
	Self
	Language string
}

func (s Self) view() view {
	v := view{Self: s, Language: languages[s.Lang]}
	if o := systems[s.OS]; o != "" {
		v.OS = o
	}
	return v
}

// Section is section name of the system prompt of s ("" where s has none).
func (s Self) Section(name string) string {
	if !s.Has(name) {
		return ""
	}
	return prompts.Must(name, s.view())
}

// System is the system prompt of s, made at each start of its agent's process, whole: no limit
// on its length, only its sections' sizes counted (Record; kumo, 2026-12-07).
func System(s Self) Injection {
	p := Part{Kind: KindSystem}
	for _, name := range SystemSections {
		p.Sections = append(p.Sections, Section{Name: name, Text: s.Section(name)})
	}
	p.Open, p.Close = "", ""
	// Each section on its own lines.
	var keep []Section
	for _, sec := range p.Sections {
		if sec.Text != "" {
			sec.Text += "\n"
			keep = append(keep, sec)
		}
	}
	p.Sections = keep
	return Of(p)
}

// SystemHash names the instruction sections of s (rules, ir): what changes on an
// Iridium release, independent of the agent's name, directory or role.
func SystemHash(s Self) string {
	var parts []string
	for _, name := range []string{"rules", "ir"} {
		if t := s.Section(name); t != "" {
			parts = append(parts, t)
		}
	}
	return prompts.Hash(strings.Join(parts, "\n"))
}

// oneLine is s with its runs of space and newlines one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
