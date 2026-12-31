// Package relay is Iridium's middle layer (docs/route.md "三层"): whom a channel's message wakes
// (its members and their triggers, package deliver), what each is given (docs/inputs.md: words written by package ctx/assemble, held to a ledger),
// the call kept of it (package route) and how it is handed to the agent (sessions.Sessions:
// queued, steered in, a turn of its own). On the way back the sessions' notices come here: what
// an agent writes in a turn is written in the channel its turn was called from (route.Of), and
// told out as Satori's events (Events). Agents and sessions know no channel; Satori knows no
// session as a channel. The server only wires the layers together.
package relay

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/activity"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/ledger"
	"github.com/kumoSleeping/iridium/internal/deliver"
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
	Writing(ch string, seq int64, text string) (channel.Message, bool)
	DiscardDraft(ch string, seq int64)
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
	Input(ch, id, text string, from satori.User, origin string, of ...channel.Data) (seq int64, isNew bool)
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
	// told in; AskOver closes it where it was told; Failed writes its error in channels chs.
	Asked(ch, session string, a api.Ask, origin string) (seq int64, noted bool)
	AskOver(session, request string)
	Failed(chs []string, session, text, origin string)
}

// Store is what the relay keeps in the store: what each agent was given (its injections), and
// what it reads of a channel's overlay, scripts and roles.
type Store interface {
	Injections(session string, limit int) ([]store.Injection, error)
	InjectionOf(session, input string) (store.Injection, bool)
	AddInjection(in store.Injection) error
	RemoveInjection(session, input string) error
	Overlay(id string) store.Overlay
	Scripts(ch string) ([]store.Script, error)
	// Source is who sent input id; Payer is whom its turn is counted to.
	Source(id string) (terminal, login, tag string, ok bool)
	InputOf(id string) (session, state string, ok bool)
	InputCall(session, input string) (store.Call, bool)
	TurnCalls(session, turn string) ([]store.Call, error)
	Payer(id string) string
	// Node is this Iridium's node ID (docs/node.md "身份"): its agents "<node>/agent:<session>".
	Node() string
}

func (r *Relay) farNode(id string) string {
	if r.host == nil {
		return ""
	}
	app, _ := r.host.Far(id)
	return app
}

// agentID returns the canonical <running-node>/agent:<session> ID for session.
func (r *Relay) agentID(id string) string {
	return ident.RoutedAgentOf(r.st.Node(), id, r.farNode)
}

// sessionOf resolves id when it is a local agent or a far agent routed to its running node.
func (r *Relay) sessionOf(id string) (string, bool) {
	return ident.RoutedSession(r.st.Node(), id, r.farNode)
}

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
	FarCounts(session string) (counts, far bool)
	FarGone(session string) (cwd string, gone, far bool)
	// ArchivedAgents returns channel ch's agents confirmed archived (in its archived list or still seated, excluding gone/unknown).
	ArchivedAgents(ch string) []deliver.Agent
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
	NoteInput(session, input string, o gate.Identity) bool
	UnnoteInput(input string)
	SaidOrigin(session string) (gate.Identity, bool)
	OriginOfInput(session, input, turn string) (gate.Identity, bool)
	// JoinedOrigin is whose session's turn going on is once an input of o's joins it (its own,
	// as ir acts in it); none going on, o's: the turn it begins.
	JoinedOrigin(session string, o gate.Identity) gate.Identity
	// TurnPermLine returns a short note when a Restricted speaker interjects into a running turn
	// that holds higher-privilege permissions; "" when no note is needed (#277, #320).
	TurnPermLine(session string, speaker gate.Identity) string
	// Opener is the person who opened session (or whose agent started it), if known.
	Opener(session string) (gate.Identity, bool)
	// Same is the one person author is with another login, bound across a Link (docs/link.md
	// "账号绑定"): the ID it is one by here and the name it shows; ok false: no pair.
	Same(author string) (one, name string, ok bool)
	// Pairs are the logins bound across Links, each to the others of its bound set.
	Pairs() map[string][]string
	// NameOf is the name a member (a whole ID: an agent, a person of this Iridium or another)
	// goes by now; "": none known. What is said is kept with it on each <at id> that has none.
	NameOf(id string) string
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
	// Resolve the targets before delivery. Apply only accepted messages.
	PlanStatus(ch, session, body string, st satori.TurnStatus) StatusPlan
	// HandoffNeed asks a person about a failed handoff. A later attempt at the
	// same message can update or clear just that request.
	HandoffNeed(ch, session string, seq int64, previous, need string)
	// GoesOn notes that session's agent's own work goes on past its turn, as it said in channel
	// ch (<iridium:working/>): its lamp stays lit; "" not, or no more (session.Manager.GoesOn).
	GoesOn(session, ch string)
	// WaitsChanged notifies that session's waiting ir sh commands changed (SessionState.Waits).
	WaitsChanged(session string)
	// Embed is text, said by session's agent, with the files it shows by path
	// (![caption](/path)) as file links, copied now (docs/api.md "文件链接").
	Embed(session, text string) string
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
	Chain         Chains
	deferredSweep sync.Map // offline held calls to recheck at the next online snapshot
	startup       sync.Map // sessions awaiting their first online state at the startup sweep
	answers       answers
	passes        passes
	goneOn        goOns
	halts         halts
	backs         backs
	waits         sync.Map // session ID -> []api.Wait
	// stoppedBy: who stopped each session's turn (a satori.User), till its calls are closed (closeCalls).
	stoppedBy sync.Map

	unansweredMu sync.Mutex
	unanswered   map[string][]unansweredSend

	// RequireTurnMark: when true, an agent finishing a work-channel reply for a person after
	// calling at least one tool without explicitly marking the channel status (<iridium:done/>,
	// <iridium:working/> or <at ... wait="..."/>) is sent back once to mark it before stopping.
	RequireTurnMark bool
	HasGrant        func(id, turn string) bool
	RequestSecret   func(id, turn, ch, name, note string)
	GrantCanResume  func(id, turn, grant, outcome string) bool
	GrantEvent      func(computer, channel, outcome string) string
	ApprovalEvent   func(kind api.NeedKind, channel, outcome string) string
	CredentialEvent func(name, executor, channel string) string
	CanContinue     func(id string, back ledger.Back) bool
	ReturnResult    func(ctx context.Context, ir string, result ContinuationResult) bool
	TermEvent       func(terminals []string, channel string, gone bool) string
	CheckTerminal   func(id string, back ledger.Back) TerminalState
	EndGrants       func(id, turn, channel string, seq int64)
	MayResumeGrant  func(id string, back ledger.Back) (ready, waiting bool)
	markMu          sync.Mutex
	// marked, passedOn, usedTool are by "session\x00turn" (markKey): a turn's end, closed behind
	// the next turn's first notices (answers), takes its own marks, never the next one's.
	marked     map[string]map[string]bool // channels whose status the turn marked
	passedOn   map[string]map[string]bool // channels the turn handed off to another agent
	usedTool   map[string]bool            // the turn called at least one tool
	markTurn   map[string]string          // session -> its turn going on
	markNudged map[string]bool            // "session\x00ch\x00seq" already nudged once
	// markAwaiting: "session\x00ch" whose turn may answer with its status tag alone (awaitTag)
	markAwaiting map[string]*channel.WaitNote
	goesOn       map[string]string // session -> channel its current turn's last status said working in ("" another status)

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
		marked: map[string]map[string]bool{}, passedOn: map[string]map[string]bool{}, usedTool: map[string]bool{}, markTurn: map[string]string{}, markNudged: map[string]bool{}, markAwaiting: map[string]*channel.WaitNote{}, goesOn: map[string]string{},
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
	r.passes.close()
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
// (need="" for completion, or need="<one short line>" for remaining work or user input).
func (r *Relay) MarkChannelState(session, ch string) {
	if session == "" || ch == "" {
		return
	}
	r.markMu.Lock()
	defer r.markMu.Unlock()
	k := r.markKey(session)
	if r.marked[k] == nil {
		r.marked[k] = map[string]bool{}
	}
	r.marked[k][ch] = true
}

// markKey is session's turn going on as the marks are kept by (markMu held).
func (r *Relay) markKey(session string) string { return session + "\x00" + r.markTurn[session] }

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

// StatusPlan separates resolving a handoff from changing the channel's need.
type StatusPlan struct {
	Wait    *channel.WaitNote
	Agents  []string
	Missing []string
	Apply   func(seq int64)
}

// applyStatus applies status, said by sender in its turn in ch, and is the wait its message says.
// alone: the tag without words or buttons; one that says again what stands (saysAgain) leaves it,
// and makes no message.
func (r *Relay) applyStatus(ch, sender, turn string, seq int64, body string, status satori.TurnStatus, alone bool) *channel.WaitNote {
	plan := r.host.PlanStatus(ch, sender, body, status)
	if alone && r.saysAgain(sender, ch, plan.Wait) {
		if plan.Wait == nil {
			r.MarkChannelState(sender, ch)
		} else {
			r.markStatus(sender, ch, turn, status)
		}
		return nil
	}
	r.markStatus(sender, ch, turn, status)
	plan.Apply(seq)
	return plan.Wait
}

// markStatus records that session id declared channel ch's turn-end state st (MarkChannelState),
// and whether its own work goes on past the turn (<iridium:working/>): its lamp lit as it says
// so, till a status said otherwise or its turn's end with none (turnStatusEnded).
func (r *Relay) markStatus(id, ch, turn string, st satori.TurnStatus) {
	if id == "" || ch == "" {
		return
	}
	r.MarkChannelState(id, ch)
	on := ""
	if st.Working {
		on = ch
	}
	r.markMu.Lock()
	r.goesOn[id] = on
	turn = cmp.Or(turn, r.markTurn[id])
	r.markMu.Unlock()
	if turn != "" && st.Has && !st.Working && st.Need == "" && len(st.Waits) == 0 {
		if c, ok := r.route.Of(id, turn); ok && c.Channel == ch {
			r.CancelContinuations(id, turn)
		}
	}
	r.host.GoesOn(id, on)
}

// turnStatusEnded: session id's turn ended, its last words said: its work goes on past it only
// where the last status it said in it was <iridium:working/> (kumo, 2026-12-15); a turn of plain
// words, done or wait puts its lamp out.
func (r *Relay) turnStatusEnded(id string) {
	r.markMu.Lock()
	on := r.goesOn[id]
	delete(r.goesOn, id)
	r.markMu.Unlock()
	r.host.GoesOn(id, on)
}

// beginTurnMarks: turn of session began. The marks of the turn before stay for its end
// (closeCalls, perhaps not done yet); older ones go.
func (r *Relay) beginTurnMarks(session, turn string) {
	r.markMu.Lock()
	keep := r.markKey(session)
	for _, m := range []map[string]map[string]bool{r.marked, r.passedOn} {
		for k := range m {
			if strings.HasPrefix(k, session+"\x00") && k != keep {
				delete(m, k)
			}
		}
	}
	for k := range r.usedTool {
		if strings.HasPrefix(k, session+"\x00") && k != keep {
			delete(r.usedTool, k)
		}
	}
	r.markTurn[session] = turn
	delete(r.goesOn, session)
	r.markMu.Unlock()
}

func (r *Relay) noteUsedTool(session string) {
	if session == "" {
		return
	}
	r.markMu.Lock()
	r.usedTool[r.markKey(session)] = true
	r.markMu.Unlock()
}

func (r *Relay) notePassedOn(session, ch string) {
	if session == "" || ch == "" {
		return
	}
	r.markMu.Lock()
	k := r.markKey(session)
	if r.passedOn[k] == nil {
		r.passedOn[k] = map[string]bool{}
	}
	r.passedOn[k][ch] = true
	r.markMu.Unlock()
}

// takeTurnMarks takes the marks of turn of session.
func (r *Relay) takeTurnMarks(session, turn string) (marked, passed map[string]bool, usedTool bool) {
	k := session + "\x00" + turn
	r.markMu.Lock()
	marked, passed, usedTool = r.marked[k], r.passedOn[k], r.usedTool[k]
	delete(r.marked, k)
	delete(r.passedOn, k)
	delete(r.usedTool, k)
	r.markMu.Unlock()
	return marked, passed, usedTool
}

// awaitTag: session's next turn in ch may answer with its status tag alone, which leaves no line
// of a silence (closeCalls); was: the wait its last message there says (waitSaid), nil none.
func (r *Relay) awaitTag(session, ch string, was *channel.WaitNote) {
	r.markMu.Lock()
	r.markAwaiting[session+"\x00"+ch] = was
	r.markMu.Unlock()
}

func (r *Relay) takeMarkAwaiting(session, ch string) bool {
	key := session + "\x00" + ch
	r.markMu.Lock()
	_, ok := r.markAwaiting[key]
	delete(r.markAwaiting, key)
	r.markMu.Unlock()
	return ok
}

func (r *Relay) onePerson(id string) string {
	if r.host != nil {
		if one, _, ok := r.host.Same(id); ok && one != "" {
			return one
		}
	}
	return id
}

// waitSaid is the wait session id's last message in ch says, while at least one of its person
// targets has yet to speak there since; nil none.
func (r *Relay) waitSaid(ch, id string) *channel.WaitNote {
	rows, err := r.log.List(ch, 0, -1, 50)
	if err != nil {
		return nil
	}
	me := ident.AgentOf(r.st.Node(), id)
	var spoke []string
	var choices []int64
	for _, m := range slices.Backward(rows) {
		switch {
		case m.Gone:
		case m.Kind == channel.KindUser:
			if p := r.onePerson(m.Author); p != "" {
				spoke = append(spoke, p)
			}
			if m.D.Choice > 0 {
				choices = append(choices, m.D.Choice)
			}
		case m.Kind == channel.KindSaid && m.Author == me:
			if m.D.Wait == nil {
				return nil
			}
			if slices.Contains(choices, m.Seq) {
				return nil
			}
			var people []string
			for _, t := range m.D.Wait.Targets {
				if t.Kind != "agent" && t.ID != "" {
					people = append(people, r.onePerson(t.ID))
				}
			}
			if len(people) == 0 {
				if len(spoke) > 0 {
					return nil
				}
				return m.D.Wait
			}
			for _, p := range people {
				if !slices.Contains(spoke, p) {
					return m.D.Wait
				}
			}
			return nil
		}
	}
	return nil
}

// saysAgain: session id's tag alone, its wait now (nil: done), in a turn that may answer so
// (awaitTag) and used no tool: nothing was done since its last message there, so what that waits
// for stands, unless the tag names another.
func (r *Relay) saysAgain(id, ch string, now *channel.WaitNote) bool {
	r.markMu.Lock()
	was, used := r.markAwaiting[id+"\x00"+ch], r.usedTool[r.markKey(id)]
	r.markMu.Unlock()
	switch {
	case was == nil || used:
		return false
	case now == nil:
		return !was.Working
	}
	return was.Working == now.Working && slices.EqualFunc(was.Targets, now.Targets, func(a, b channel.WaitWho) bool {
		return a.ID == b.ID && a.Name == b.Name
	})
}

func (r *Relay) tryStartMarkNudge(session, ch string, seq int64) bool {
	nudgeKey := fmt.Sprintf("%s\x00%s\x00%d", session, ch, seq)
	r.markMu.Lock()
	defer r.markMu.Unlock()
	if r.markNudged[nudgeKey] {
		return false
	}
	r.markNudged[nudgeKey] = true
	r.markAwaiting[session+"\x00"+ch] = nil
	return true
}

// Lock holds session's agent for one message at a time: each is given what it has not seen,
// once, and its turn's end is not looked at between.
func (r *Relay) Lock(session string) func() { return r.Chain.lock(session) }

// FromIridium is who Iridium's own lines to an agent are from.
var FromIridium = session.From(api.SystemID, "Iridium")
