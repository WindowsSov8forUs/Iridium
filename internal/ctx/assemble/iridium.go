package assemble

import (
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/prompts"
)

// Iridium is what Iridium's words (<iridium>) say to a session's agent this time (docs/inputs.md
// "三种话"): what changed since its ledger, what happened. The middle layer
// chooses them (the ledger); here they are written.
type Iridium struct {
	Changed []Changed
	// Update: compact active-rules <update> digest (UpdateBlock), "" none: sent when the process
	// holds an older system prompt or right after compaction.
	Update string
	// Computers: the line of the computers the person this turn is for may use (ComputersLine;
	// "" none to tell).
	Computers string
	// Events: lines of what happened (Event), in order.
	Events []string
}

// Update is the data for the compact <update> digest template (iridium.tmpl update).
type Update struct {
	Reason    string
	Agent     string
	IR        bool
	Channel   string
	ChannelID string
}

// Changed is a change told: why (one formal line), and what it is now ("" none).
type Changed struct {
	Cwd    string
	Reason string
	Text   string
}

// Empty: nothing to say.
func (w Iridium) Empty() bool {
	return len(w.Changed) == 0 && w.Update == "" && w.Computers == "" && len(w.Events) == 0
}

// IridiumPart is w written: <iridium> with its sections changed, prompt, computers and events; an empty
// part for nothing to say.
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
	if w.Update != "" {
		p.Sections = append(p.Sections, Section{Name: "prompt", Text: w.Update})
	}
	p.Sections = append(p.Sections, Section{Name: "computers", Text: w.Computers})
	p.Sections = append(p.Sections, Section{Name: "events", Text: strings.Join(w.Events, "\n")})
	return p
}

// Computer is a Link host or Lite Bash connection the person a turn is for may use.
type Computer struct {
	Name, OS string
	Link     bool // true: host@<node> Link host; false: Lite Bash connection
	Offline  bool
}

// ComputersLine renders the Link hosts and Lite Bash connections person may use, so that the agent
// need not look them up (kumo, 2026-12-08): each by its name, its system, whether it is files-only
// or not connected; empty when cs is empty.
func ComputersLine(person string, cs []Computer) string {
	if len(cs) == 0 {
		return ""
	}
	var links, liteBash []string
	for _, c := range cs {
		var about []string
		if o := systems[c.OS]; o != "" {
			about = append(about, o)
		}
		if c.Offline {
			about = append(about, "not connected")
		}
		item := c.Name
		if len(about) > 0 {
			item += " (" + strings.Join(about, ", ") + ")"
		}
		if c.Link {
			links = append(links, item)
		} else {
			liteBash = append(liteBash, item)
		}
	}
	return prompts.Must("computers", map[string]any{"Person": person, "Links": links, "LiteBash": liteBash})
}

// The changes a person made, as a <changed> tells them: why, and the section now where it has one.
func ChangedName(name string) Changed { return Changed{Reason: prompts.Must("changed-name", name)} }
func ChangedColor(c string) Changed   { return Changed{Reason: prompts.Must("changed-color", c)} }
func ChangedModel(m string) Changed   { return Changed{Reason: prompts.Must("changed-model", m)} }
func ChangedMode(m string) Changed    { return Changed{Reason: prompts.Must("changed-mode", m)} }
func ChangedPersona(s Self) Changed {
	return Changed{Reason: prompts.Must("changed-persona", nil), Text: s.Section("role")}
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

// MarkRequired is the event sent back to an agent whose turn in a work channel ended without
// explicitly marking the channel status via <iridium:done/>, <iridium:working/> or <at ... wait="..."/>.
func MarkRequired(channelID, channelName string) string {
	return prompts.Must("event-mark-required", map[string]string{"ID": channelID, "Name": channelName})
}

// NamePoolLow notifies an agent that the node's automatic name pool is running low or empty.
func NamePoolLow(node string, left int, empty bool) string {
	return prompts.Must("event-name-pool-low", map[string]any{"Node": node, "Left": left, "Empty": empty})
}

// Greet is the event told an agent just added to a channel, by (its inviter's name; "" none):
// to greet those there, saying who it is (kumo, 2026-11-16).
func Greet(by string) string { return prompts.Must("event-greet", map[string]string{"By": by}) }

// ComputerGrant is the device's outcome for a task's access request.
func ComputerGrant(computer, channel, outcome string) string {
	name := "event-computer-denied"
	if outcome == "allowed" {
		name = "event-computer-granted"
	}
	return prompts.Must(name, map[string]string{"Computer": computer, "Channel": channel, "Outcome": outcome})
}

// NeedResolved tells the agent only the kind and outcome of an approval.
func NeedResolved(kind api.NeedKind, channel, outcome string) string {
	name := "approval"
	switch kind {
	case api.NeedComputerGrant:
		name = "Lite Bash access"
	case api.NeedSecretSet:
		name = "credential storage"
	case api.NeedSecretUse:
		name = "credential use"
	case api.NeedAppMake:
		name = "app creation"
	case api.NeedAppToken:
		name = "app token renewal"
	case api.NeedComputerJoin:
		name = "Lite Bash join"
	}
	return prompts.Must("event-need-resolved", map[string]string{"Approval": name, "Channel": channel, "Outcome": outcome})
}

// CredentialSaved identifies the resource available to the original task.
func CredentialSaved(name, host, channel string) string {
	return prompts.Must("event-credential-saved", map[string]string{"Name": name, "Host": host, "Channel": channel})
}

// TerminalEnded is delivered when the agent's command terminal has exited.
func TerminalEnded(terminal, channel string) string {
	return prompts.Must("event-terminal-ended", map[string]string{"Terminal": terminal, "Channel": channel})
}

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

// UpdateBlock renders the compact <update> digest for reason ("updated" or "compacted").
func UpdateBlock(u Update) string { return prompts.Must("update", u) }

// UpdateHash names the active-rules <update> digest for s, independent of reason and channel.
func UpdateHash(s Self) string {
	return prompts.Hash(UpdateBlock(Update{Agent: s.Agent, IR: s.IR}))
}

const updateOpen, updateClose = "<update ", "</update>"

// TakePrompt takes Iridium's <update> block out of in, for a driver that gives it as developer
// instructions rather than in the user's turn (Codex): the block whole ("" none), and in without
// it. If removing the block leaves an empty <iridium> wrapper, that wrapper is stripped too; if
// nothing else remains in the input, the block stays in the turn.
func TakePrompt(in Injection) (prompt string, rest Injection) {
	text := in.String()
	i := strings.Index(text, "\n"+updateOpen)
	if !strings.HasPrefix(text, "<iridium>\n") || i < 0 {
		return "", in
	}
	j := strings.Index(text[i:], "\n"+updateClose+"\n")
	if j < 0 {
		return "", in
	}
	j += i + len("\n"+updateClose)
	rem := text[:i] + text[j:]
	if rem == "<iridium>\n</iridium>" {
		return "", in
	}
	rem = strings.TrimPrefix(rem, "<iridium>\n</iridium>\n")
	return text[i+1 : j], Input(rem)
}

// AutoDenied is the event told an agent (session id) whose step its auto mode denied: a person may
// confirm it (POST internal/sessions/<id>/confirm), rather than the agent stopping to explain.
func AutoDenied(id string) string { return prompts.Must("event-denied", id) }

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
