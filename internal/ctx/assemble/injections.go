package assemble

import (
	"slices"
	"strings"
)

// What Iridium gives agents, each as an Injection. An error is a fragment missing or its slots
// not matching: a broken build, which the tests catch.

// System is what is appended to a hosted agent's system prompt (plan "ir"), made anew at each
// start of its process.
func System(w Where) (Injection, error) {
	return build(KindSystem, systemPieces(w)...)
}

// Input is words that are not Iridium's, as they are: a person's or an app's message, with
// what names it (the input's id). A driver gets them through Message; alone they are for a
// test of one.
func Input(s string, refs ...Ref) Injection {
	in, _ := build(KindMessage, words(s, refs...)) // words alone cannot fail
	return in
}

// Message is the line an agent gets for message input from a sender: "[tag] " and the words
// (the terminal's ID for a sender without a tag); a slash command alone, as typed.
func Message(tag, terminal, said, input string) (Injection, error) {
	var refs []Ref
	if input != "" {
		refs = []Ref{{Kind: "input", ID: input}}
	}
	return build(KindMessage, messagePieces(tag, terminal, words(said, refs...), isCommand(said))...)
}

// Attachment is the line a message gets for a file that came with it: its path where the
// agent runs, in inline code.
func Attachment(path string) (Injection, error) {
	return build(KindMessage, text(idMessageAttach, "path", path))
}

// Denied is what the agent's call is answered with after a no to ask: the words that came
// with it, or Iridium's for none.
func Denied(message, ask string) (Injection, error) {
	return build(KindToolResult, deniedPieces(message, ask)...)
}

// TitleNowOf is the line put after a channel's message now and then (every few turns, and after
// a compaction): the title of channel ch as it is, so that the agent sees it beside the work at
// hand and renames the channel when the subject has moved on (kumo, 2026-11-26). "": none yet.
func TitleNowOf(title, ch string) (Injection, error) {
	if title == "" {
		return build(KindMessage, text(idTitleNoneOf, "channel", ch))
	}
	return build(KindMessage, text(idTitleNowOf, "title", title, "channel", ch))
}

// SecretStored is the line put after the next message a session's agent is given, once, when a
// person stored a credential from that session's composer (its draft then says {{NAME}} in the
// value's place; kumo, 2026-12-01): its name, what shows of its value (glimpse: its first four
// characters and last two, as the page shows it, never the value), its note if it has one, and
// how to use it.
func SecretStored(name, glimpse, note string) (Injection, error) {
	if note = strings.Join(strings.Fields(note), " "); note != "" {
		note = " — " + note // one line: the page takes it off the words by its line (transcript)
	}
	return build(KindMessage, text(idSecretStored, "name", name, "glimpse", glimpse, "note", note, "placeholder", "{{"+name+"}}"))
}

// Then is in with more after it, as one: in's kind.
func (in Injection) Then(more Injection) Injection {
	return Injection{kind: in.kind, parts: append(slices.Clone(in.parts), more.parts...)}
}
