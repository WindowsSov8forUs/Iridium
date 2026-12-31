// Package channel is the channels (docs/channels.md): where people and agents talk. A channel
// keeps what was said in it, a message a number, and who is in it (members.go); an agent's own
// record (its thinking, its tool calls) stays the agent's. What a person said is written as it is
// sent (Say); what an agent writes in a turn a channel's message called is written there as it
// writes it (Begin, BeginWork: docs/route.md), and nowhere else.
package channel

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/ident"

	"github.com/kumoSleeping/iridium/internal/activity"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/cron"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// Kinds of message.
const (
	KindUser  = "user"  // a person's words
	KindSaid  = "said"  // an agent's words: of a turn a call woke, or sent with ir (Data.Sent)
	KindAsk   = "ask"   // an agent asks: a question, an approval, a plan
	KindError = "error" // an agent's process ended badly
	// KindEvent: something that happened in the channel (who joined, a rename, a message not
	// passed on: Data.Event), done by its Author (a member; "" none: a timer, Iridium itself).
	// "note" before 0.2.118 (store migration 75), its author Iridium's then.
	KindEvent = "event"
	// KindWork: an agent at work that has said nothing yet in its turn: no words, its Data.Work
	// alone (docs/satori.md "边写边发与工作行"). Agents are not given it; a page draws it as a line.
	KindWork = "work"
)

// PersonRow is what a person member's row keeps where an agent's keeps its subscriptions.
const PersonRow = "all"

// EveryoneOn is the subscription of every person's words (a person's row, PersonRow, has it).
var EveryoneOn = []api.Trigger{{Message: &api.MessageTrigger{From: []string{Everyone}}}}

// TriggersOf are the subscriptions a member's row keeps (docs/channels.md "订阅事件"): an
// agent's, what wakes it beside what names it; a person's (PersonRow), every person's words.
func TriggersOf(raw string) []api.Trigger {
	if raw == PersonRow {
		return slices.Clone(EveryoneOn)
	}
	var on []api.Trigger
	if json.Unmarshal([]byte(raw), &on) != nil || on == nil {
		return []api.Trigger{}
	}
	return on
}

// EncodeTriggers is on as a row keeps it.
func EncodeTriggers(on []api.Trigger) string {
	if on == nil {
		on = []api.Trigger{}
	}
	b, _ := json.Marshal(on)
	return string(b)
}

// ErrOn: a subscription is none there may be.
var ErrOn = fault.New(fault.BadOn, "on")

// errFrom: an entry of a message subscription's from is none of the senders there are.
var errFrom = fault.New(fault.BadRequest, "from")

// cleanFrom checks set's entries and drops those twice: each a whole ID (docs/node.md "身份") or
// a wildcard; self (an agent's own member) may not be one. "agent:*" is every agent's turn's last
// words (api.AnyAgent).
func cleanFrom(set []string, self string) ([]string, error) {
	out := []string{}
	for _, e := range set {
		e = strings.TrimSpace(e)
		ok := (ident.KindOf(e) != ident.None || ident.Wildcard(e)) && e != self
		if !ok {
			return nil, errFrom
		}
		if !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out, nil
}

// TextMax is the most an event's Text may be, in characters.
const TextMax = 2000

// OnKinds says what an on may have, for a refusal: an agent's (self "<node>/agent:…") message,
// cron and event join; a command's command too (kumo, 2026-12-07).
func OnKinds(self string) string {
	if ident.IsAgent(self) {
		return `an agent's on: {message: {from, words}}, {cron}, {event: ["join"]}`
	}
	return `a command's on: {message: {from, words}}, {command}, {cron}, {event: ["join"]}`
}

// CleanOn is the package's CleanOn, the senders of each message subscription read and
// normalized first (ParseID): one written short refuses it.
func (s *Service) CleanOn(on []api.Trigger, self string) ([]api.Trigger, error) {
	norm, err := s.parseFrom(on)
	if err != nil {
		return nil, err
	}
	return CleanOn(norm, self)
}

// parseFrom reads and normalizes the senders of on's message subscriptions (ParseID)
// without mutating the caller's slice.
func (s *Service) parseFrom(on []api.Trigger) ([]api.Trigger, error) {
	if s.ParseID == nil {
		return on, nil
	}
	out := make([]api.Trigger, len(on))
	for i, t := range on {
		out[i] = t
		if t.Message == nil {
			continue
		}
		m := *t.Message
		if len(m.From) > 0 {
			from := make([]string, len(m.From))
			for j, e := range m.From {
				got, err := s.ParseID(e)
				if err != nil {
					return nil, err
				}
				from[j] = got
			}
			m.From = from
		}
		out[i].Message = &m
	}
	return out, nil
}

// CleanOn checks the subscriptions of self (an agent's member, a script's: what it may not
// subscribe to of its own; "" none), each of one kind: Message (from as cleanFrom, words
// trimmed and each once), Command (a name; a script's only), Cron (as cron reads it), Event
// (of api.Events; "people" is join's old name). What else there was (leave, rename, wake,
// error, ask; a command on an agent) is refused, naming what is left.
func CleanOn(on []api.Trigger, self string) ([]api.Trigger, error) {
	out := make([]api.Trigger, 0, len(on))
	agent := ident.IsAgent(self)
	for i, t := range on {
		at := func(f string, a ...any) error {
			return fmt.Errorf("%w[%d].%s", ErrOn, i, fmt.Sprintf(f, a...))
		}
		kinds := 0
		if t.Message != nil {
			kinds++
			from, err := cleanFrom(t.Message.From, self)
			if err != nil {
				return nil, at(`message.from: a list of "*" (every person), "<node>/*", "<node>/<login>", "<node>/<app>/*", "<node>/<app>/<login>", "<node>/agent:<session>", "agent:*" (every agent), not its own`)
			}
			var words []string
			for _, w := range t.Message.Words {
				if w = strings.TrimSpace(w); w != "" && !slices.Contains(words, w) {
					words = append(words, w)
				}
			}
			t.Message = &api.MessageTrigger{Words: words}
			if len(from) > 0 {
				t.Message.From = from
			}
		}
		if t.Command != "" {
			kinds++
			if agent {
				return nil, at("command: an agent has none; %s", OnKinds(self))
			}
			t.Command = strings.TrimPrefix(strings.TrimSpace(t.Command), "/")
			if !deliver.ValidNick(t.Command) {
				return nil, at("command: a name, letters, digits, _ and -")
			}
		}
		if t.Cron != "" {
			kinds++
			t.Cron = strings.Join(strings.Fields(t.Cron), " ")
			if _, err := cron.Parse(t.Cron); err != nil {
				return nil, at("cron: %v", err)
			}
		}
		if len(t.Event) > 0 {
			kinds++
			var evs []string
			for _, e := range t.Event {
				if e = strings.TrimSpace(e); e == "people" {
					e = "join"
				}
				if !slices.Contains(api.Events, e) {
					return nil, at("event %q: none such; %s", e, OnKinds(self))
				}
				if !slices.Contains(evs, e) {
					evs = append(evs, e)
				}
			}
			t.Event = evs
		}
		if kinds != 1 {
			return nil, at("each one kind; %s", OnKinds(self))
		}
		t.Text = strings.TrimSpace(t.Text)
		if utf8.RuneCountInString(t.Text) > TextMax {
			return nil, at("text: at most %d characters", TextMax)
		}
		out = append(out, t)
	}
	return out, nil
}

// Everyone is the member that is every login of every app: a channel nobody chose the people
// of has it, and whoever sees the channel may speak in it.
const Everyone = "*"

// Sessions is what the channels ask of the sessions (session.Manager).
type Sessions interface {
	State(id string) (*api.SessionState, error)
	Messages(id string, before, after int64, view api.RecordView) (api.MessagePage, error)
	Full(id, at string) (string, error)
}

// Data is a message's own, by its kind.
type Data struct {
	// Session: the agent's session the message is from (its files are that session's); Block,
	// its place in that record (messages from before docs/route.md).
	Session string        `json:"session,omitempty"`
	Block   string        `json:"block,omitempty"`
	Files   []api.FileRef `json:"files,omitempty"`
	// From, To: for what an agent said (in its turn, or with ir), the stretch of its own record
	// (Session's) that led to it: the lines it spans. From nil: not known where it began (0 is a
	// place: a session called first, its record empty then).
	From *int64 `json:"from,omitempty"`
	To   int64  `json:"to,omitempty"`
	// Final: the last thing the agent said in its turn.
	Final bool `json:"final,omitempty"`
	// Sent: an agent's words said with ir, not in its turn: given to whom they name as they were
	// sent, not once more as said.
	Sent bool `json:"sent,omitempty"`
	// Quote: the message it answers.
	Quote int64 `json:"quote,omitempty"`
	// Choice: the message whose quick-action <button> was clicked unmodified.
	Choice int64 `json:"choice,omitempty"`
	// Card: an ask's card id.
	Card string `json:"card,omitempty"`
	// Answer: an ask's, once a person answered it: who and what (kumo, 2026-11-27: each said by
	// whom, in the conversation). None: open still, or over unanswered.
	Answer *Answer `json:"answer,omitempty"`
	// Asked: an ask's, what it asked, kept past its close (the ask itself goes with it): drawn
	// as a line in the conversation once answered or over.
	Asked *Asked `json:"asked,omitempty"`
	// Escalated: an agent approver escalated this permission ask to people (still open until a
	// person answers).
	Escalated *api.AskEscalated `json:"escalated,omitempty"`
	// Event: what a line of Iridium's own tells of (a member joined, left…), for a page to say
	// in its own words; the message's text says it too.
	Event *Event `json:"event,omitempty"`
	// Activity: what the agent did between the last thing it said and this.
	Activity *activity.Activity `json:"activity,omitempty"`
	// Device: the device a person's browser sent it from (api.Device), for the badge on its
	// avatar; "" not known.
	Device string `json:"device,omitempty"`
	// Script: the script of the channel's IR that said it (its author "script:<name>").
	Script string `json:"script,omitempty"`
	// Writing: the agent is writing it now: its text is what there is so far (docs/satori.md "边写边发与工作行").
	Writing bool `json:"writing,omitempty"`
	// Work: what the agent did after saying it (or, of a KindWork, before it said anything),
	// counted live.
	Work *Work `json:"work,omitempty"`
	// Far: an agent's words of another Iridium, carried here live by its app's login before
	// 0.2.108 (the mirrors, docs/link.md): drawn as an agent's are, not as a person's bubble.
	// Nothing makes one now.
	Far bool `json:"far,omitempty"`
	// Edited: when its sender last changed its words once it was said (ms; Amend).
	Edited int64 `json:"edited,omitempty"`
	// Wait: turn-end wait/handoff status attached to this message (<at ... wait="..."/>), or
	// that its work goes on in the background (<iridium:working/>, Working).
	Wait *WaitNote `json:"wait,omitempty"`
	// Buttons: quick-action buttons attached below this message (<button type="send|secret">).
	Buttons []Button `json:"buttons,omitempty"`
}

// WaitWho is one target (person or agent) of a message's WaitNote.
type WaitWho struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name"`
	Kind   string `json:"kind,omitempty"` // "person" or "agent"
	Avatar string `json:"avatar,omitempty"`
	Color  string `json:"color,omitempty"`
	// Woken: an agent target was woken; false, it was not (messages of 2026-12-15, when an agent's
	// status tag woke only an agent that listed it). Nil for a person.
	Woken *bool `json:"woken,omitempty"`
	// Text: this target's own <iridium:next> summary, when given.
	Text string `json:"text,omitempty"`
}

// WaitNote is the wait/handoff footer attached to an agent's reply (<at ... wait="..."/>).
// Working: the agent's own background work goes on (<iridium:working/>) and it reports by itself;
// nobody is waited on, no text, no targets.
type WaitNote struct {
	Text    string    `json:"text"`
	Targets []WaitWho `json:"targets,omitempty"`
	Working bool      `json:"working,omitempty"`
}

// Button is a quick-action button attached below an agent's reply.
type Button struct {
	Type  string `json:"type"`
	Label string `json:"label"`
	Text  string `json:"text,omitempty"`
	Name  string `json:"name,omitempty"`
	Note  string `json:"note,omitempty"`
}

// Answer is how an ask was answered: By, the member who did (a login's id), Name as it was
// then; Option, the option's id (allow, deny, always…; "" for words alone); Label, what was
// chosen in words, as its key said it; At (ms).
type Answer struct {
	By     string `json:"by,omitempty"`
	Name   string `json:"name,omitempty"`
	Option string `json:"option,omitempty"`
	Label  string `json:"label,omitempty"`
	At     int64  `json:"at"`
}

// Asked is what an ask asked: its kind (permission, plan, question, manual), its tool, its
// card's first line under the title (a command, a path, a reason, a question).
type Asked struct {
	Kind    string `json:"kind,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// Work is what an agent does after a message of its turn, as the message carries it: Steps
// calls so far, Tool the last one's name, Running while its turn goes on and it has not spoken
// again; At when the first began (ms), Ms how long they took once done. From, To: the lines of
// the agent's own record (Data.Session's) they span, To 0 while running.
type Work struct {
	Steps int    `json:"steps,omitempty"`
	Tool  string `json:"tool,omitempty"`
	// Tools is a bounded suffix of the names already announced on this channel.
	// It carries no arguments, outputs, or transcript text.
	Tools   string `json:"tools,omitempty"`
	Running bool   `json:"running,omitempty"`
	At      int64  `json:"at,omitempty"`
	Ms      int64  `json:"ms,omitempty"`
	From    int64  `json:"from,omitempty"`
	To      int64  `json:"to,omitempty"`
	// Agents: how many of the steps sent a subagent off (the harness's own: Claude's Agent tool).
	Agents int `json:"agents,omitempty"`
	// Thinking: the agent thinks now, since then (ms), and Thought is the end of what it thinks,
	// one line; both go as it writes, calls a tool or is done (otae-c, 2026-12-07).
	Thinking int64  `json:"thinking,omitempty"`
	Thought  string `json:"thought,omitempty"`
}

// Event is something that happened to a channel, kept as a line of it. Type: "join" (an agent
// joined: Member, Nick, Name), "leave" (Member, Nick), "rename" (Member, Nick its new one, From
// its old), "on" (Member, Nick, On: its subscriptions now; "recv" before them, Recv its receive set), "people" (Added, Removed: member strings; Everyone:
// now everyone), "undelivered" (Seq not given to Nick; Reason: its registered cause, internal/fault's
// code, such as node_offline or peer_old), "stopped" (Seq not passed on: too many
// agents in a row with words alone), "silent" (Member, Nick was called for Seq and said nothing in the channel;
// Reason: why, when its turn ended in an error: 余额不足, 额度用完, quota_grace, quota_limit, an API's words…; Resets: ms when quota resets, 0 omitted; Tier/Limit: for quota_limit), "recall" (Seq was
// taken back by Member: recall.go). Who did it is the line's author (its id: a member, an app's
// login), not kept here; By, who did it by name, is in lines before 0.2.118 alone (none written
// since), read by a page that has no author for them.
type Event struct {
	Type      string        `json:"type"`
	Member    string        `json:"member,omitempty"`
	Nick      string        `json:"nick,omitempty"`
	Name      string        `json:"name,omitempty"`
	From      string        `json:"from,omitempty"`
	Recv      []string      `json:"recv,omitempty"`
	On        []api.Trigger `json:"on,omitempty"`
	Approvers []string      `json:"approvers,omitempty"`
	Added     []string      `json:"added,omitempty"`
	Removed   []string      `json:"removed,omitempty"`
	Everyone  bool          `json:"everyone,omitempty"`
	Seq       int64         `json:"seq,omitempty"`
	// Count: for "stopped", how many turns in a row it came to (Reason "idle": of words alone;
	// none: of any kind, in lines before 2026-12-24 alone).
	Count  int    `json:"count,omitempty"`
	Reason string `json:"reason,omitempty"`
	Resets int64  `json:"resets,omitempty"`
	Tier   string `json:"tier,omitempty"`
	Limit  *int   `json:"limit,omitempty"`
	By     string `json:"by,omitempty"`
	// What: for "profile" (a card changed: Member's, or the channel's when there is none), the
	// fields that did: "name", "avatar".
	What []string `json:"what,omitempty"`
}

// Message is a channel's message with its data read.
type Message struct {
	store.ChannelMessage
	D Data
}

func read(m store.ChannelMessage) Message {
	out := Message{ChannelMessage: m}
	if m.Data != "" {
		_ = json.Unmarshal([]byte(m.Data), &out.D)
	}
	return out
}

func (d Data) encode() string {
	if d.Session == "" && d.Block == "" && d.From == nil && d.To == 0 && len(d.Files) == 0 && !d.Final && !d.Sent && d.Quote == 0 && d.Choice == 0 && d.Card == "" && d.Escalated == nil && d.Activity == nil && d.Event == nil && d.Script == "" && !d.Writing && d.Work == nil && d.Edited == 0 && !d.Far {
		return ""
	}
	b, _ := json.Marshal(d)
	return string(b)
}

// Member is a member of a channel. Session: the agent's session, if it is one; Nick (its row's),
// its name in this channel ("" its own name); Name, the name it chose ("" none yet); Display,
// what it is shown as having none, its model's name or its kind's (Named alone fills it; never
// a name: docs/channels.md "称呼").
type Member struct {
	store.ChannelMember
	Session string
	Name    string
	Display string
}

func (m Member) Agent() bool { return m.Session != "" }

// Called is an agent member's name in the channel (Satori's guild.member.nick): its nick there,
// else its own name; "" while it has neither.
func (m Member) Called() string { return cmp.Or(m.Nick, m.Name) }

// Shown is what an agent member is shown as in the channel: Called, else Display.
func (m Member) Shown() string { return cmp.Or(m.Called(), m.Display, "agent") }

// On are an agent member's subscriptions.
func (m Member) On() []api.Trigger { return TriggersOf(m.Triggers) }

// Approvers are who receives an agent member's permission asks; nil for default.
func (m Member) Approvers() []string { return ApproversOf(m.ChannelMember.Approvers) }

// ApproversOf decodes a channel_members.approvers column.
func ApproversOf(raw string) []string {
	if raw == "" {
		return nil
	}
	var out []string
	if json.Unmarshal([]byte(raw), &out) != nil || len(out) == 0 {
		return nil
	}
	return out
}

// EncodeApprovers encodes an approvers list for channel_members.approvers ("" for empty/default).
func EncodeApprovers(a []string) string {
	if len(a) == 0 {
		return ""
	}
	b, _ := json.Marshal(a)
	return string(b)
}

type draftKey struct {
	channel string
	seq     int64
}

type Service struct {
	st   *store.Store
	ss   Sessions
	logf func(string, ...any)

	// OnRecall, if set, is told a channel before a message of it is taken back (Recall): who
	// keeps which channels have such must know before the store does, or one asking between
	// is told there is none.
	OnRecall func(channel string)
	// OnPeople, if set, is told channel's people as they were and as they are, after SetPeople
	// changed them.
	OnPeople func(channel string, before, after []string)
	// OnAgentJoined, OnAgentLeft, and OnAgentMoved notify ownership after membership commits.
	OnAgentJoined func(channel, session string)
	OnAgentLeft   func(channel, session string)
	OnAgentMoved  func(old, next string)

	// GiveName supplies deterministic names in tests. NameOnJoin gives an
	// unnamed standalone session its initial name when it first joins.
	GiveName   func(session string, taken func(name string) bool) string
	NameOnJoin func(channel, session string) error
	// PeopleNames returns just the logins and bots visible in this channel.
	PeopleNames func(channel string) ([]string, error)
	// Far, if set, is session's last state as the other Iridium that runs it said it (nil: none
	// yet), ok if one does: its name is that Iridium's (docs/link.md).
	Far func(session string) (st *api.SessionState, ok bool)
	// FarNode returns the running node ID for a mounted remote session ("" if local or unknown).
	FarNode func(session string) string
	// ParseID, if set, reads an id taken as input (a person of people, a sender of an on's from):
	// whole, or a wildcard; one written short an error that is ident.ErrShort, naming the whole
	// form (docs/node.md "身份").
	ParseID func(id string) (string, error)
	// OnePerson, if set, normalizes a person author or member ID to its canonical person ID here
	// (bound accounts and bare app names mapped to one ID).
	OnePerson func(id string) string

	mu    sync.Mutex
	locks map[string]*sync.Mutex // a channel's message is changed by one at a time

	drafts sync.Map // draftKey -> the latest streamed text

	jmu sync.Mutex // serialize joins and nickname changes

	// rmu: a message taken back (Recall) whole, its time stamped and written, and the giving of a
	// channel's messages to an agent stamped with what was taken back looked at then (Given), one
	// at a time. recalling: tests, told in Recall as it holds rmu.
	rmu       sync.RWMutex
	recalling func()

	// The members as written, all of them, read once and again after a change (members.go).
	imu   sync.Mutex
	index *index

	added      atomic.Pointer[func(Message)] // OnAdded
	listNotify atomic.Pointer[func(Message)] // OnList
}

// OnList has f told whenever a channel's visible message text is created or updated (words
// promoted from KindWork, finalized by Wrote, settled by Revise, or edited) so the sidebar's
// last-message preview stays current.
func (s *Service) OnList(f func(Message)) { s.listNotify.Store(&f) }

func (s *Service) notifyList(m Message) {
	if f := s.listNotify.Load(); f != nil {
		(*f)(m)
	}
}

// OnAdded has f told each message as it is added to a channel (not one said a second time).
// It is called where the message is written, maybe under a session's lock: it must not wait.
func (s *Service) OnAdded(f func(Message)) { s.added.Store(&f) }

// index is every membership written: a channel's rows, the channels each session is a member
// of, the agents' names, and the channels (rows of the channels table). A row of an id that is
// no channel (a session's, from before 2026-12-06) is no membership.
type index struct {
	nameRevision uint64
	rows         map[string][]store.ChannelMember
	of           map[string][]string
	names        map[string]string
	chans        map[string]store.Channel
}

func (s *Service) members() *index {
	s.imu.Lock()
	defer s.imu.Unlock()
	revision := s.st.NameRevision()
	if s.index != nil && s.index.nameRevision == revision {
		return s.index
	}
	ix := &index{nameRevision: revision, rows: map[string][]store.ChannelMember{}, of: map[string][]string{}, names: map[string]string{}, chans: map[string]store.Channel{}}
	chs, err := s.st.Channels()
	if err != nil {
		s.logf("channel: the channels: %v", err)
		return ix
	}
	for _, c := range chs {
		ix.chans[c.ID] = c
	}
	all, err := s.st.AllChannelMembers()
	if err != nil {
		s.logf("channel: the members: %v", err)
		return ix
	}
	for _, r := range all {
		if _, ok := ix.chans[r.Channel]; !ok {
			continue
		}
		ix.rows[r.Channel] = append(ix.rows[r.Channel], r)
		if id, ok := s.sessionOf(r.Member); ok {
			ix.of[id] = append(ix.of[id], r.Channel)
		}
	}
	if ix.names, err = s.st.AgentNames(); err != nil {
		s.logf("channel: the names: %v", err)
		ix.names = map[string]string{}
		return ix
	}
	s.index = ix
	return ix
}

// Subscribers are the agents of every channel that have subscriptions, as written.
func (s *Service) Subscribers() []Member {
	ix := s.members()
	var out []Member
	for _, rows := range ix.rows {
		for _, r := range rows {
			id, ok := s.sessionOf(r.Member)
			if !ok || r.Triggers == "" || r.Triggers == "[]" {
				continue
			}
			out = append(out, Member{ChannelMember: r, Session: id, Name: s.Name(id)})
		}
	}
	return out
}

// Reread: the members (the names too) were written past the service (an upgrade): read them
// again.
func (s *Service) Reread() { s.changed() }

// changed: the members were written; read them again.
func (s *Service) changed() {
	s.imu.Lock()
	s.index = nil
	s.imu.Unlock()
}

func New(st *store.Store, ss Sessions, logf func(string, ...any)) *Service {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Service{st: st, ss: ss, logf: logf, locks: map[string]*sync.Mutex{}}
}

func (s *Service) lock(ch string) func() {
	s.mu.Lock()
	l := s.locks[ch]
	if l == nil {
		l = &sync.Mutex{}
		s.locks[ch] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// Channel is channel id: a row of the channels table.
func (s *Service) Channel(id string) (store.Channel, bool) {
	c, ok := s.members().chans[id]
	return c, ok
}

// Channels are every channel, oldest first.
func (s *Service) Channels() []store.Channel {
	ix := s.members()
	out := make([]store.Channel, 0, len(ix.chans))
	for _, c := range ix.chans {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b store.Channel) int {
		return cmp.Or(cmp.Compare(a.Created, b.Created), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// Of are the channels session's agent is a member of, in the order it joined them.
func (s *Service) Of(session string) []string { return s.members().of[session] }

// AgentSessions are every session whose agent is a member of any channel.
func (s *Service) AgentSessions() []string {
	ix := s.members()
	out := make([]string, 0, len(ix.of))
	for id := range ix.of {
		out = append(out, id)
	}
	return out
}

// In: session's agent is a member of channel (its row agent:<session> there).
func (s *Service) In(channel, session string) bool {
	return session != "" && slices.Contains(s.Of(session), channel)
}

func (s *Service) farNode(session string) string {
	if s.FarNode != nil {
		return s.FarNode(session)
	}
	return s.st.FarApp(session)
}

func (s *Service) agentID(session string) string {
	return ident.RoutedAgentOf(s.st.Node(), session, s.farNode)
}

func (s *Service) sessionOf(member string) (string, bool) {
	return ident.RoutedSession(s.st.Node(), member, s.farNode)
}

// far is session's last state as the other Iridium that runs it said it, ok if one does.
func (s *Service) far(session string) (*api.SessionState, bool) {
	if s.Far == nil {
		return nil, false
	}
	return s.Far(session)
}

// Members are channel's members; ErrChannel if channel is none. One whose people nobody set
// has everyone.
func (s *Service) Members(channel string) ([]Member, error) {
	ix := s.members()
	if _, ok := ix.chans[channel]; !ok {
		return nil, ErrChannel
	}
	rows := ix.rows[channel]
	if len(rows) == 0 {
		rows = []store.ChannelMember{{Channel: channel, Member: Everyone, Triggers: PersonRow}}
	}
	out := make([]Member, len(rows))
	for i, r := range rows {
		out[i] = Member{ChannelMember: r}
		if id, ok := s.sessionOf(r.Member); ok {
			out[i].Session, out[i].Name = id, s.Name(id)
		}
	}
	return out, nil
}

// Agents are the sessions of channel's agents, in the order they joined.
func (s *Service) Agents(channel string) []string {
	ms, _ := s.Members(channel)
	var out []string
	for _, m := range ms {
		if m.Agent() {
			out = append(out, m.Session)
		}
	}
	return out
}

// Say appends m, a message said now, to its channel. One with a Ref the channel has is not said
// twice.
func (s *Service) Say(m Message) (Message, bool, error) {
	if m.Channel == "" {
		return Message{}, false, errors.New("channel: a message of no channel")
	}
	return s.add(m)
}

func (s *Service) add(m Message) (Message, bool, error) {
	m.Data = m.D.encode()
	if m.At == 0 {
		m.At = time.Now().UnixMilli()
	}
	seq, added, err := s.st.AddChannelMessage(m.ChannelMessage)
	if err != nil {
		return Message{}, false, err
	}
	if !added {
		old, _, err := s.st.ChannelMessage(m.Channel, seq)
		return read(old), false, err
	}
	m.Seq = seq
	if f := s.added.Load(); f != nil {
		(*f)(m)
	}
	return m, true, nil
}

// Doing is what session's agent has done since it last spoke, as its record has it: the tool
// calls after the last words it wrote (activity.Activity), the first one's time First.
func (s *Service) Doing(session string) activity.Activity {
	var did activity.Activity
	p, err := s.ss.Messages(session, -1, -1, api.RecordView{})
	if err != nil {
		return did
	}
	var calls []api.Block
	for i := len(p.Blocks) - 1; i >= 0; i-- {
		b := p.Blocks[i]
		if b.Kind == api.BlockKindAssistant && strings.TrimSpace(b.Text) != "" || b.Kind == api.BlockKindUser {
			break
		}
		if b.Kind == api.BlockKindTool {
			calls = append(calls, b)
		}
	}
	for i := len(calls) - 1; i >= 0; i-- {
		b := calls[i]
		did.Add(activity.Call{Name: b.Name, Input: s.input(session, b), Failed: b.Result != nil && b.Result.Error, At: b.Time})
	}
	return did
}

// input is a tool call's whole input.
func (s *Service) input(session string, b api.Block) string {
	if b.Length > len([]rune(b.Input)) {
		if full, err := s.ss.Full(session, b.At); err == nil {
			return full
		}
	}
	return b.Input
}

// Given: text is what an agent was given by Iridium (docs/inputs.md: Iridium's words, a
// channel's), or, before 0.2.112, the words under their number with the channel's context, or an
// overheard live message.
func Given(text string) bool {
	return strings.HasPrefix(text, "<iridium>") || strings.HasPrefix(text, "<channel ") ||
		(strings.HasPrefix(text, "#") && strings.Contains(text, "\n<channel-context")) ||
		strings.HasPrefix(text, "<channel-overhear>")
}

// Final marks message seq as the last its agent said in the turn.
func (s *Service) Final(m Message) Message {
	if m.D.Final || m.Seq == 0 {
		return m
	}
	unlock := s.lock(m.Channel)
	defer unlock()
	m.D.Final = true
	// Read again: it may have been found in the record meanwhile.
	if cur, ok, err := s.st.ChannelMessage(m.Channel, m.Seq); err == nil && ok {
		c := read(cur)
		c.D.Final = true
		m = c
	}
	if err := s.st.SetChannelMessageData(m.Channel, m.Seq, m.D.encode()); err != nil {
		s.logf("channel %s: marking %d: %v", m.Channel, m.Seq, err)
	}
	return m
}

// List is a page of channel's messages (store.ChannelMessages).
func (s *Service) List(channel string, before, after int64, limit int) ([]Message, error) {
	rows, err := s.st.ChannelMessages(channel, before, after, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Message, len(rows))
	for i, r := range rows {
		out[i] = read(r)
	}
	return out, nil
}

// Latest is the last thing someone said in the channel, including the words streamed so far.
// Messages with no previewable content (e.g. a trailing <iridium:working/> with no words, files,
// or wait text) are skipped so the channel preview does not turn blank.
func (s *Service) Latest(channel string) (Message, bool) {
	rows, err := s.st.ChannelMessages(channel, 0, -1, 20)
	if err != nil {
		return Message{}, false
	}
	for i := len(rows) - 1; i >= 0; i-- {
		m := read(rows[i])
		if m.Kind != KindUser && m.Kind != KindSaid {
			continue
		}
		m = s.WithDraft(m)
		if hasPreview(m) {
			return m, true
		}
	}
	return Message{}, false
}

func hasPreview(m Message) bool {
	return strings.TrimSpace(m.Text) != "" || len(m.D.Files) > 0 || (m.D.Wait != nil && strings.TrimSpace(m.D.Wait.Text) != "")
}

// Search are channel's messages that have all of words, the latest limit of them, in order.
func (s *Service) Search(channel, words string, before, after int64, limit int) ([]Message, error) {
	rows, err := s.st.SearchChannelMessages(channel, words, before, after, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Message, len(rows))
	for i, r := range rows {
		out[i] = read(r)
	}
	return out, nil
}

// WithFile are channel's messages that carry file ref (their data's files), the newest limit.
func (s *Service) WithFile(channel, ref string, limit int) ([]Message, error) {
	rows, err := s.st.ChannelMessagesWithFile(channel, ref, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Message, 0, len(rows))
	for _, r := range rows {
		if m := read(r); slices.ContainsFunc(m.D.Files, func(f api.FileRef) bool { return f.Ref == ref }) {
			out = append(out, m)
		}
	}
	return out, nil
}

// Get is message seq of channel.
func (s *Service) Get(channel string, seq int64) (Message, bool) {
	m, ok, err := s.st.ChannelMessage(channel, seq)
	if err != nil || !ok || m.Gone {
		return Message{}, false
	}
	return read(m), true
}

// ByRef is the message of channel that is from ref (an input's id, an ask's card).
func (s *Service) ByRef(channel, ref string) (Message, bool) {
	m, ok, err := s.st.ChannelMessageByRef(channel, ref)
	if err != nil || !ok || m.Gone {
		return Message{}, false
	}
	return read(m), true
}

// End is the number of channel's last message.
func (s *Service) End(channel string) int64 {
	n, _ := s.st.ChannelEnd(channel)
	return n
}

// Edit changes the words of message seq; Drop takes it back.
func (s *Service) Edit(channel string, seq int64, text string) error {
	if err := s.st.EditChannelMessage(channel, seq, text); err != nil {
		return err
	}
	if m, ok := s.Get(channel, seq); ok {
		s.notifyList(m)
	}
	return nil
}

func (s *Service) Drop(channel string, seq int64) error {
	defer s.lock(channel)()
	if err := s.st.DropChannelMessage(channel, seq); err != nil {
		return err
	}
	s.DiscardDraft(channel, seq)
	return nil
}

// Unsay takes back a message that was not sent after all: gone, and the same input sent again
// is a new message.
func (s *Service) Unsay(channel string, seq int64) {
	if err := s.st.ForgetChannelMessage(channel, seq); err != nil {
		s.logf("channel %s: taking %d back: %v", channel, seq, err)
	}
}

// Same: a block's (cut) text and what the agent said are the same message.
func Same(a, b string) bool {
	norm := func(t string) string {
		r := []rune(strings.TrimSpace(transcript.WithoutNameLines(t)))
		if len(r) > 200 {
			r = r[:200]
		}
		return string(r)
	}
	return a != "" && b != "" && norm(a) == norm(b)
}

// Begin: session's agent says text in channel ch, where its turn was called (docs/route.md): a
// message of it now; writing: it is still writing it, text what there is so far. pre: the
// message made for it as its turn began (BeginWork), of no words yet: these words are its.
func (s *Service) Begin(ch, session, text string, writing bool, pre int64) (Message, error) {
	if pre != 0 {
		unlock := s.lock(ch)
		m, ok := s.words(ch, pre, text, writing)
		unlock()
		if ok {
			s.notifyList(m)
			return m, nil
		}
	}
	m, _, err := s.add(Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: s.agentID(session), Kind: KindSaid, Text: text},
		D: Data{Session: session, Writing: writing}})
	return m, err
}

// words gives message seq of ch, one of no words (KindWork), its words: an agent's words from
// now (KindSaid), text, being written or whole; the work it carried so far stays where it did
// some. With the channel's lock held.
func (s *Service) words(ch string, seq int64, text string, writing bool) (Message, bool) {
	m, ok := s.Get(ch, seq)
	if !ok || m.Kind != KindWork {
		return Message{}, false
	}
	if err := s.st.SetChannelMessageKind(ch, seq, KindSaid); err != nil {
		s.logf("channel %s: message %d: %v", ch, seq, err)
		return Message{}, false
	}
	m.Kind = KindSaid
	if err := s.st.EditChannelMessage(ch, seq, text); err != nil {
		s.logf("channel %s: message %d: %v", ch, seq, err)
	}
	m.Text = text
	m.D.Writing = writing
	if m.D.Work != nil && m.D.Work.Steps == 0 {
		m.D.Work = nil
	}
	if err := s.st.SetChannelMessageData(ch, seq, m.D.encode()); err != nil {
		s.logf("channel %s: message %d: %v", ch, seq, err)
	}
	return m, true
}

// Writing keeps the text shown by a live update available when a reader reloads the channel.
func (s *Service) Writing(ch string, seq int64, text string) (Message, bool) {
	defer s.lock(ch)()
	m, ok := s.Get(ch, seq)
	if !ok || !m.D.Writing {
		return Message{}, false
	}
	s.drafts.Store(draftKey{ch, seq}, text)
	m.Text = text
	return m, true
}

// WithDraft gives a channel reader the text streamed so far.
func (s *Service) WithDraft(m Message) Message {
	if !m.D.Writing {
		return m
	}
	if text, ok := s.drafts.Load(draftKey{m.Channel, m.Seq}); ok {
		m.Text = text.(string)
		return m
	}
	// Wrote may have saved the whole message and cleared the draft since m was read.
	if current, ok := s.Get(m.Channel, m.Seq); ok {
		return current
	}
	return m
}

// DiscardDraft releases the streamed text of a finished or abandoned message.
func (s *Service) DiscardDraft(ch string, seq int64) {
	s.drafts.Delete(draftKey{ch, seq})
}

// Forget takes message seq of ch away as one never said (a message made as a turn began, of a
// turn that said and did nothing).
func (s *Service) Forget(ch string, seq int64) {
	defer s.lock(ch)()
	if err := s.st.ForgetChannelMessage(ch, seq); err != nil {
		s.logf("channel %s: message %d: %v", ch, seq, err)
	}
	s.DiscardDraft(ch, seq)
}

// Wrote: message seq of channel ch is written whole, text its words.
func (s *Service) Wrote(ch string, seq int64, text string) (Message, bool) {
	unlock := s.lock(ch)
	m, ok := s.Get(ch, seq)
	if !ok {
		s.DiscardDraft(ch, seq)
		unlock()
		return Message{}, false
	}
	if m.Text != text {
		if err := s.st.EditChannelMessage(ch, seq, text); err != nil {
			s.logf("channel %s: message %d: %v", ch, seq, err)
		}
		m.Text = text
	}
	if m.D.Writing {
		m.D.Writing = false
		if err := s.st.SetChannelMessageData(ch, seq, m.D.encode()); err != nil {
			s.logf("channel %s: message %d: %v", ch, seq, err)
		}
	}
	s.DiscardDraft(ch, seq)
	unlock()
	s.notifyList(m)
	return m, true
}

// BeginWork: session's agent is at work in its turn, called in channel ch, and has said nothing
// in it: a message of no words there that carries the work.
func (s *Service) BeginWork(ch, session string, w Work) (Message, error) {
	m, _, err := s.add(Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: s.agentID(session), Kind: KindWork,
		Ref: fmt.Sprintf("w:%s:%d", session, time.Now().UnixNano())}, D: Data{Session: session, Work: &w}})
	return m, err
}

// SetWork changes the work message seq of channel ch carries: f is given what it has (never
// nil) and changes it.
func (s *Service) SetWork(ch string, seq int64, f func(*Work)) (Message, bool) {
	defer s.lock(ch)()
	m, ok := s.Get(ch, seq)
	if !ok {
		return Message{}, false
	}
	if m.D.Work == nil {
		m.D.Work = &Work{}
	}
	f(m.D.Work)
	if err := s.st.SetChannelMessageData(ch, seq, m.D.encode()); err != nil {
		s.logf("channel %s: message %d: %v", ch, seq, err)
	}
	return m, true
}

// SettleLive: nothing is being written and no work runs: what a stop of Iridium left marked so
// is as it was left. Once, as it starts.
func (s *Service) SettleLive() {
	if err := s.st.SettleLiveMessages(); err != nil {
		s.logf("channel: settling what was live: %v", err)
	}
	s.drafts.Clear()
}

// Revise changes message seq of channel ch: its words, where text is not nil; its data, by f
// (nil: as it is).
func (s *Service) Revise(ch string, seq int64, text *string, f func(*Data)) (Message, bool) {
	unlock := s.lock(ch)
	m, ok := s.Get(ch, seq)
	if !ok {
		unlock()
		return Message{}, false
	}
	if text != nil && m.Text != *text {
		if err := s.st.EditChannelMessage(ch, seq, *text); err != nil {
			s.logf("channel %s: message %d: %v", ch, seq, err)
		}
		m.Text = *text
	}
	if f != nil {
		f(&m.D)
	}
	if f != nil {
		if err := s.st.SetChannelMessageData(ch, seq, m.D.encode()); err != nil {
			s.logf("channel %s: message %d: %v", ch, seq, err)
		}
	}
	unlock()
	if text != nil {
		s.notifyList(m)
	}
	return m, true
}
