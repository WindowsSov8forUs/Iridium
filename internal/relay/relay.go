// Package relay is Iridium's middle layer (docs/route.md "三层"): whom a channel's message wakes
// (its members and their triggers, package deliver), what each is given (docs/inputs.md: words written by package ctx/assemble, held to a ledger),
// the call kept of it (package route) and how it is handed to the agent (sessions.Sessions:
// queued, steered in, a turn of its own). On the way back the sessions' notices come here: what
// an agent writes in a turn is written in the channel its turn was called from (route.Of), and
// told out as Satori's events (Events). Agents and sessions know no channel; Satori knows no
// session as a channel. The server only wires the layers together.
package relay

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/activity"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/ledger"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Log is the channels' log (package channel's Service): who is in each channel, what was said
// there, how far each agent has read it.
type Log interface {
	Members(ch string) ([]channel.Member, error)
	Agents(ch string) []string
	Of(session string) []string
	In(ch, session string) bool
	// Named: a channel's members, each agent with what it is shown as where it has no name;
	// Shown, what an agent is shown as (its name, else its model's); ShownIn, in a channel (its
	// name there: docs/channels.md "称呼").
	Named(ch string) ([]channel.Member, error)
	Shown(session string) string
	ShownIn(ch, session string) string
	Channel(id string) (store.Channel, bool)
	Get(ch string, seq int64) (channel.Message, bool)
	ByRef(ch, ref string) (channel.Message, bool)
	List(ch string, before, after int64, limit int) ([]channel.Message, error)
	Between(ch string, after, before int64, limit int) ([]channel.Message, error)
	Seen(ch, session string, seq int64)
	Unseen(ch, session string, seq int64)
	Given(f func(at int64))
	Doing(session string) activity.Activity
	Unsay(ch string, seq int64)
	Revise(ch string, seq int64, text *string, f func(*channel.Data)) (channel.Message, bool)
	// What an agent writes in a turn, as it writes it (live.go).
	Begin(ch, session, text string, writing bool, pre int64) (channel.Message, error)
	BeginWork(ch, session string, w channel.Work) (channel.Message, error)
	Wrote(ch string, seq int64, text string) (channel.Message, bool)
	SetWork(ch string, seq int64, f func(*channel.Work)) (channel.Message, bool)
	Forget(ch string, seq int64)
	Final(m channel.Message) channel.Message
	SettleLive()
}

// Events are the channels' writes told out (Satori's events; package satori's Service): each
// writes into the log as it says and tells those who see the channel.
type Events interface {
	// Happened writes an event into channel ch, done by by (ID "": no one).
	Happened(ch string, by satori.User, text, origin string, ev *channel.Event) int64
	// Input writes what someone wrote in channel ch (an agent's ir words: of's Sent).
	Input(ch, id, text string, from satori.User, origin string, of ...channel.Data) int64
	// Said writes session's agent's words whole in channel ch (a reply written while nobody
	// listened).
	Said(ch, session, text, origin string, d channel.Data) (channel.Message, bool)
	// Live tells m, being written, to the connections that take messages live (typ
	// message-created or message-updated; passing: told again soon); Whole tells m, said, to all
	// (kind progress, reply); Gone, that m is no more.
	Live(typ string, m channel.Message, passing bool, origin string)
	Whole(m channel.Message, kind, origin string)
	Gone(m channel.Message, origin string)
	// Asked writes session's agent's ask in channel ch, a card answered from any channel it is
	// told in; AskOver closes it in channels chs; Failed writes its error in channels chs.
	Asked(ch, session string, a api.Ask, origin string) (seq int64, noted bool)
	AskOver(session, request string, chs []string)
	Failed(chs []string, session, text, origin string)
}

// Store is what the relay keeps in the store: what each agent was given (its injections), and
// what it reads of a channel's overlay, scripts and roles.
type Store interface {
	Injections(session string, limit int) ([]store.Injection, error)
	AddInjection(in store.Injection) error
	RemoveInjection(session, input string) error
	Overlay(id string) store.Overlay
	Scripts(ch string) ([]store.Script, error)
	// Source is who sent input id (its terminal, login, tag); LastSource, the last input given to
	// session's agent; Payer, whom the turn an input of Iridium's own began is counted to.
	Source(id string) (terminal, login, tag string, ok bool)
	LastSource(session string) (terminal, login, tag string, ok bool)
	Payer(id string) string
	// Node is this Iridium's node ID (docs/node.md "身份"): its agents "<node>/agent:<session>".
	Node() string
}

// sessionOf is the session of this node id is the agent of, if it is one.
func (r *Relay) sessionOf(id string) (string, bool) { return ident.LocalSession(r.st.Node(), id) }

// Host is the rest of Iridium the relay asks (the server): an agent's own (its ir, hints, the
// title's turn), names and faces, terminals, profiles, recalls, whose turn is whose, the @-marks,
// the scripts.
type Host interface {
	// HasIR: session's agent has ir; TakeHints, Iridium's events waiting for it, once
	// (session.Manager's).
	HasIR(session string) bool
	TakeHints(session string) ([]string, bool)
	// ChannelName is channel ch's name or title, masked; Title its name or title unmasked, its
	// id if none (session.Manager.Called); Mask masks the credentials' values in text.
	ChannelName(ch string) string
	Title(ch string) string
	Mask(text string) string
	// EndpointName is what an app or a computer goes by now; Far, the app of the other Iridium
	// that runs session, if one does (sessions.Router's answer, asked by home alone); OwnName,
	// this Iridium's name; IrNode, the node ID of the Iridium a call's Ir (a link's ID) is to;
	// Drives, the Iridium session is run here for, as a call's Ir ("" none: this one's own).
	EndpointName(id string) string
	Far(session string) (app string, ok bool)
	OwnName() string
	IrNode(ir string) string
	Drives(session string) string
	// TriggerWords and OnText say a member's triggers as its agent is told them.
	TriggerWords(on []api.Trigger) string
	OnText(ts []api.Trigger) string
	// NoteInput notes whose an input given to session is; UnnoteInput forgets it; SaidOrigin is
	// whose turn session's agent writes in now; OriginOfInput resolves the human initiator of a
	// previous input (or session's last turn) for Iridium-driven continuations (goOn); CallBy is
	// call c with whose it is (origin o: its Who and Name), so another Iridium that runs the
	// session counts its use to them.
	NoteInput(session, input string, o gate.Identity)
	UnnoteInput(input string)
	SaidOrigin(session string) (gate.Identity, bool)
	OriginOfInput(session, input string) (gate.Identity, bool)
	// JoinedOrigin is whose session's turn going on is once an input of o's joins it (the
	// lesser, as ir acts in it); none going on, o's: the turn it begins.
	JoinedOrigin(session string, o gate.Identity) gate.Identity
	// Opener is the person who opened session (or whose agent started it), if known.
	Opener(session string) (gate.Identity, bool)
	// Person is the person a message's author is (its ID as the log has it); not one for
	// Iridium's own lines, a script's, an agent's.
	Person(author string) (gate.Identity, bool)
	CallBy(c session.Call, o *gate.Identity) session.Call
	// Names marks the logins message seq of ch names (author: who wrote it); Unnames takes the
	// marks back.
	Names(ch string, seq int64, text, author string) []string
	Unnames(ch string, seq int64, members []string)
	// NamesPerson: text names a person by "@name" or <at> (not @全体成员), one Iridium knows.
	NamesPerson(text string) bool
	// Heard: message seq of ch was said, the scripts listening there hear it (lk: where its turn
	// stands in the channel's run).
	Heard(ch string, seq int64, text, member, name string, lk Link)
	// Spawned is what session was started for (by whom, for which channel); nil none.
	Spawned(session string) *api.Spawned
	// TellIn: session's asks and errors are told in channel ch, one it is in.
	TellIn(session, ch string) bool
	// ReadsChanged: how far channel ch is read changed.
	ReadsChanged(ch string)
	// ApplyTurnStatus applies an inline <iridium:done/> (need=="") or <iridium:need> status
	// emitted by session (or an external bot when session=="") in channel ch.
	ApplyTurnStatus(ch, session, need, to string)
}

// Relay is the middle layer: New, then Notice each session's notice, Close at the end.
type Relay struct {
	log     Log
	ss      sessions.Sessions
	route   *route.Router
	st      Store
	out     Events
	host    Host
	facts   Facts
	ledger  ledger.Ledger
	compose Composer
	logf    func(string, ...any)
	// lmu: a session ledger read, changed and written back as one (notes kept for its next
	// words, its own changes, what it was given), so that none of them undoes another.
	lmu sync.Mutex

	// Chain: each channel's run of agents passing messages on.
	Chain   Chains
	startup sync.Map // sessions awaiting their first online state at the startup sweep
	answers answers
	goneOn  goOns
	halts   halts
	backs   backs
	// stoppedBy: who stopped each session's turn (a satori.User), till its calls are closed (closeCalls).
	stoppedBy sync.Map

	// RequireTurnMark: when true, an agent finishing a work-channel reply for a person after
	// calling at least one tool without explicitly marking the channel status (<iridium:done/>
	// or <iridium:need>...</iridium:need>) is sent back once to mark it before stopping.
	RequireTurnMark bool
	markMu          sync.Mutex
	marked          map[string]map[string]bool // session -> channel marked during current turn
	passedOn        map[string]map[string]bool // session -> channel handed off to another agent
	usedTool        map[string]bool            // session called at least one tool during current turn
	markNudged      map[string]bool            // "session\x00ch\x00seq" already nudged once
	markAwaiting    map[string]bool            // "session\x00ch" currently in a mark-nudge turn

	notices notices
	// held, origin, live: each session's turn as its notices tell it (live.go); open: the work
	// its last turn left with no end (rest); the worker's.
	mu     sync.Mutex
	held   map[string]held
	origin map[string]string
	live   map[string]*saying
	open   map[string]opened
}

// Deps are the layers the relay is between, and what its words to the agents are made with
// (docs/inputs.md "依赖注入"): Facts from the Satori layer, the Ledger of what each session was
// told, the Composer that writes the words. Without Facts, they are read from the log and the
// host (no session's own); without a Ledger, it is kept in memory; without a Composer, assemble's.
type Deps struct {
	Log      Log
	Sessions sessions.Sessions
	Route    *route.Router
	Store    Store
	Events   Events
	Host     Host
	Facts    Facts
	Ledger   ledger.Ledger
	Composer Composer
	Logf     func(string, ...any)
}

// New is the relay over d. What was being written when the last process ended is settled first.
func New(d Deps) *Relay {
	if d.Logf == nil {
		d.Logf = func(string, ...any) {}
	}
	r := &Relay{log: d.Log, ss: d.Sessions, route: d.Route, st: d.Store, out: d.Events, host: d.Host, facts: d.Facts, ledger: d.Ledger, compose: d.Composer, logf: d.Logf,
		marked: map[string]map[string]bool{}, passedOn: map[string]map[string]bool{}, usedTool: map[string]bool{}, markNudged: map[string]bool{}, markAwaiting: map[string]bool{},
		held: map[string]held{}, origin: map[string]string{}, live: map[string]*saying{}, open: map[string]opened{}}
	if r.facts == nil {
		r.facts = logFacts{r}
	}
	if r.ledger == nil {
		r.ledger = newMemLedger()
	}
	if r.compose == nil {
		r.compose = Assembler{}
	}
	r.notices.init()
	if r.log != nil {
		r.log.SettleLive()
	}
	go r.work()
	return r
}

// Close stops taking notices and waits a little for what is being done.
func (r *Relay) Close() {
	r.backs.close()
	r.answers.close()
	r.notices.close()
}

// heldGrace is how long a held call whose tasks are all over waits for the turn that reports
// them, the agent at rest: that turn begins as the last one ends, when it comes at all.
var HeldGrace = 30 * time.Second

// MarkStopped keeps who stops session id's turn (a member, by the name its lines say), for the
// lines its calls get.
func (r *Relay) MarkStopped(id string, by satori.User) { r.stoppedBy.Store(id, by) }

// Unmark forgets who stopped session id's turn (the stop failed).
func (r *Relay) Unmark(id string) { r.stoppedBy.Delete(id) }

// MarkChannelState records that session id explicitly declared channel ch's turn-end state
// (need="" for done/stage completed, or need="<one short line>" for needs-user).
func (r *Relay) MarkChannelState(session, ch string) {
	if session == "" || ch == "" {
		return
	}
	r.markMu.Lock()
	defer r.markMu.Unlock()
	if r.marked[session] == nil {
		r.marked[session] = map[string]bool{}
	}
	r.marked[session][ch] = true
}

// ClearChannelNudge clears pending turn-mark nudge state for channel ch when a person replies.
func (r *Relay) ClearChannelNudge(ch string) {
	if ch == "" {
		return
	}
	r.markMu.Lock()
	defer r.markMu.Unlock()
	mid := "\x00" + ch + "\x00"
	suf := "\x00" + ch
	for k := range r.markNudged {
		if strings.Contains(k, mid) {
			delete(r.markNudged, k)
		}
	}
	for k := range r.markAwaiting {
		if strings.HasSuffix(k, suf) {
			delete(r.markAwaiting, k)
		}
	}
}

func (r *Relay) resetTurnMarks(session string) {
	r.markMu.Lock()
	delete(r.marked, session)
	delete(r.passedOn, session)
	delete(r.usedTool, session)
	r.markMu.Unlock()
}

func (r *Relay) noteUsedTool(session string) {
	if session == "" {
		return
	}
	r.markMu.Lock()
	r.usedTool[session] = true
	r.markMu.Unlock()
}

func (r *Relay) notePassedOn(session, ch string) {
	if session == "" || ch == "" {
		return
	}
	r.markMu.Lock()
	if r.passedOn[session] == nil {
		r.passedOn[session] = map[string]bool{}
	}
	r.passedOn[session][ch] = true
	r.markMu.Unlock()
}

func (r *Relay) takeTurnMarks(session string) (marked, passed map[string]bool, usedTool bool) {
	r.markMu.Lock()
	marked, passed, usedTool = r.marked[session], r.passedOn[session], r.usedTool[session]
	delete(r.marked, session)
	delete(r.passedOn, session)
	delete(r.usedTool, session)
	r.markMu.Unlock()
	return marked, passed, usedTool
}

func (r *Relay) takeMarkAwaiting(session, ch string) bool {
	key := session + "\x00" + ch
	r.markMu.Lock()
	ok := r.markAwaiting[key]
	delete(r.markAwaiting, key)
	r.markMu.Unlock()
	return ok
}

func (r *Relay) tryStartMarkNudge(session, ch string, seq int64) bool {
	nudgeKey := fmt.Sprintf("%s\x00%s\x00%d", session, ch, seq)
	r.markMu.Lock()
	defer r.markMu.Unlock()
	if r.markNudged[nudgeKey] {
		return false
	}
	r.markNudged[nudgeKey] = true
	r.markAwaiting[session+"\x00"+ch] = true
	return true
}

// Lock holds session's agent for one message at a time: each is given what it has not seen,
// once, and its turn's end is not looked at between.
func (r *Relay) Lock(session string) func() { return r.Chain.lock(session) }

// FromIridium is who Iridium's own lines to an agent are from.
var FromIridium = session.From(api.SystemID, "Iridium")
