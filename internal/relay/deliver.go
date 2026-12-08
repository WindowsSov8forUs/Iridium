package relay

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Agents are channel ch's agents as the rules see them (those that count: one whose session
// is in the archive is given nothing), and every agent's member row, its name and what calls it
// there with it (channel.Service.Named).
func (r *Relay) Agents(ch string) ([]deliver.Agent, map[string]channel.Member) {
	ms, _ := r.log.Named(ch)
	var out []deliver.Agent
	by := map[string]channel.Member{}
	for _, m := range ms {
		if m.Agent() {
			by[m.Session] = m
			if r.Counts(m.Session) {
				out = append(out, deliver.Agent{Session: m.Session, Call: m.Shown(), On: m.On()})
			}
		}
	}
	return out, by
}

// BehindMax is how many messages an agent may not have seen of a channel and still speak in it
// with ir; with more, or with one that names it, it is told to read them first. Only people's
// words and agents' replies count (Weighs), not the lines an agent writes on its way (kumo,
// 2026-12-07: 97 unseen, most of them two agents' progress, refused a message). A backstop: an
// agent is told to read a channel before it speaks there (<rules>); ten, so two quick speakers
// do not trip it.
const BehindMax = 10

// BehindError refuses an agent's ir: what it has not seen of the channel, as it is told.
type BehindError struct{ Text string }

func (e *BehindError) Error() string { return e.Text }

// ErrNoMention refuses an agent's ir: its words mention, by <at>, no member of the channel
// (docs/inputs.md "@"); its error lists the members' names.
var ErrNoMention = errors.New("no such member")

// Wakes are the agents of ch a message with words text wakes (deliver.Route), said by from,
// whose turn (an agent's, a script's) stands at l in the channel's run. Whom it names is read from
// its mentions (named: an agent's <at> elements alone, a person's plain "@name" too); a person's
// that names people and no agent wakes none. A person's
// begins a run and wakes whom the rules give it; past MaxHops in a row, or MaxIdle of words
// alone, nobody is woken. limit: someone was to be woken and nobody is, for the limit reached (0:
// none was).
func (r *Relay) Wakes(text string, from deliver.From, l Link, list []deliver.Agent) (wake, named []string, texts map[string][]api.Trigger, limit int) {
	d := deliver.Route(text, r.named(text, from.Session == "", list), from, list)
	// A person's words that name a person and no agent are said to that person: no agent's
	// subscription wakes it (kumo, 2026-12-07: "@麻婆豆腐 …" woke the agent that hears kumo).
	if from.Session == "" && !from.Quiet && len(d.Named) == 0 && len(d.Wake) > 0 && r.host.NamesPerson(text) {
		return nil, nil, nil, 0
	}
	if !Passes(from) || len(d.Wake) == 0 || (l.Hop < deliver.MaxHops && l.Idle < deliver.MaxIdle) {
		return d.Wake, d.Named, d.Texts, 0
	}
	if l.Hop >= deliver.MaxHops {
		return nil, d.Named, nil, deliver.MaxHops
	}
	return nil, d.Named, nil, -deliver.MaxIdle
}

// errTooFar refuses an agent's ir: limit agents in a row passed the message on (a negative
// limit: that many with words alone).
func errTooFar(limit int) error {
	if limit < 0 {
		return fmt.Errorf("%w: agents have woken one another %d times in a row with words alone; paused till a person goes on (继续)", session.ErrBadRequest, -limit)
	}
	return fmt.Errorf("%w: agents have woken one another %d times in a row; paused till a person goes on (继续)", session.ErrBadRequest, limit)
}

// Stopped says in channel ch that message seq was not passed on: limit agents in a row had (a
// negative limit: that many with words alone). A person goes on with 继续 (goOn).
func (r *Relay) Stopped(ch string, seq int64, limit int, origin string) {
	text, ev := fmt.Sprintf("已连续协作 %d 轮，已暂停 #%d", limit, seq), &channel.Event{Type: "stopped", Seq: seq, Count: limit}
	if limit < 0 {
		text, ev.Count, ev.Reason = fmt.Sprintf("已连续 %d 轮只有对话，已暂停 #%d", -limit, seq), -limit, "idle"
	}
	r.out.Happened(ch, satori.User{}, text, origin, ev)
}

// irGiven keeps what session's ir was answered with in channel ch (what was said there since it
// last read it, a send refused): it is in the agent's context as much as a message is.
func (r *Relay) irGiven(session, ch string, in assemble.Injection) {
	b, err := json.Marshal(in.Record())
	if err != nil {
		return
	}
	if err := r.st.AddInjection(store.Injection{Session: session, Channel: ch, Record: string(b)}); err != nil {
		r.logf("relay: channel %s: keeping what %s's ir was answered: %v", ch, session, err)
	}
}

// titleFor: channel ch's title is agent me's to give (session to) as it gets message said, and
// it has none: to one agent only, the first the message names (any it reaches, named by none);
// not at a greeting, not once people named it (kumo, 2026-11-26).
func (r *Relay) titleFor(ch, said string, person bool, list []deliver.Agent, me channel.Member) bool {
	if at := r.named(said, person, list); len(at) > 0 && at[0] != me.Session {
		return false
	}
	o := r.st.Overlay(ch)
	if o.Name != "" {
		return false
	}
	t := r.host.Title(ch)
	return t == "" || t == ch
}

// WhoOf is the name a message's author is given by (docs/inputs.md): an agent's, its name in the
// channel (unique in it); a command's, its name; a person's, their name; "" none (an event by no
// one).
func WhoOf(m channel.Message, by map[string]channel.Member) string {
	if id, ok := store.SessionOfMember(m.Author); ok {
		if a, ok := by[id]; ok {
			return a.Shown()
		}
		return "agent"
	}
	if name, ok := strings.CutPrefix(m.Author, "script:"); ok {
		return cmp.Or(m.D.Script, name)
	}
	return cmp.Or(m.Name, m.Author)
}

// Reaction is an emoji put on message Seq (its words Text) by Who: what an agent that receives
// Who is given (docs/channels.md "表情").
type Reaction struct {
	Seq int64
	// Who: the reacting one's name; By: its member ID.
	Who, By, Emoji string
	Text           string
}

// Delivery is a message of a channel given to an agent: message Seq of Channel (Said: its words
// as the agent gets them) to the agent of session To, with what the channel said since the agent
// last read it. Input: the id of the input it was sent as ("" none); From: who it is from, as
// sessions.Sessions.SendAs takes it; Link: where the turn it begins stands in the channel's run;
// React: what is given is a reaction to message Seq, not the message, with what was said since
// the agent last read the channel, all of it, before or after Seq (docs/channels.md "表情");
// Origin: whose the turn it begins is (nil no one's).
type Delivery struct {
	Channel, To string
	Seq         int64
	Said, Input string
	From        string
	Images      []agent.Image
	Link        Link
	React       *Reaction
	Origin      *gate.Identity
	// Greet: the agent was just added to the channel (Seq: its join), by By (the inviter's
	// name; "" none): asked in its <iridium> to greet those there (assemble.Greet), no message
	// calling it; a greeting is no work to title the channel by (kumo, 2026-12-07: Iridium
	// writes no message in a channel).
	Greet bool
	By    string
	// Own: Said is Iridium's own words (a subscription's wake, a time's): given in its <iridium>
	// as an event's line, the channel's words up to Seq with no message calling it.
	Own bool
}

// Deliver gives d to its agent (docs/inputs.md, timing 2): Iridium's words of its session where
// there are any, then the channel's words, each only what its ledger lacks; whether it waits in
// its queue.
func (r *Relay) Deliver(ctx context.Context, d Delivery) (bool, error) {
	ch, to, seq := d.Channel, d.To, d.Seq
	// One at a time for an agent: each is given what it has not seen, once.
	defer r.Chain.lock(to)()
	list, by := r.Agents(ch)
	me, ok := by[to]
	if !ok {
		return false, channel.ErrNoMember
	}
	// The message that calls it: by whom, the words as it gets them, what it answers.
	t := r.tableOfCh(ch)
	call := assemble.Msg{Seq: seq}
	person := true
	if m, ok := r.log.Get(ch, seq); ok {
		call.Author, call.From, person = WhoOf(m, by), m.Author, isPerson(m.Author)
		if d.React == nil {
			call.Quote = m.D.Quote
		}
	}
	said := satori.ForwardWords(d.Said)
	call.Body = agentWords(said, person, t)
	before := seq
	if d.React != nil {
		// A reaction: by whom, on which message, the emoji; all it has not seen before it.
		call = assemble.Msg{Author: cmp.Or(t.byID[d.React.By], d.React.Who), From: d.React.By, Quote: d.React.Seq, Body: assemble.Escape(d.React.Emoji)}
		before = 0
	}
	o := wordsOf{Before: before, Calling: &call}
	// Iridium's own words: in its <iridium>; the channel's up to Seq (a join, a time's line) with
	// no message calling it.
	var evs []string
	switch {
	case d.Greet:
		o, evs = wordsOf{Before: seq + 1}, []string{assemble.Greet(d.By)}
	case d.Own:
		o, evs = wordsOf{Before: seq + 1}, []string{d.Said}
	}
	if d.React == nil && !d.Greet {
		o.Title = r.titleFor(ch, d.Said, person, list, me)
	}
	cw, cl, upTo, _, _, err := r.channelWords(ch, me, by, list, o)
	if err != nil {
		return false, err
	}
	// At work for another channel: it joins that turn, whose words stay there (route.Of); the
	// line before this channel's words says so, and how to answer here.
	work := workAt{Channel: ch, New: true}
	if now := r.workNow(to); now != "" {
		work = workAt{Channel: now}
		if now != ch && r.host.HasIR(to) {
			evs = append(evs, assemble.JoinedFrom(r.channelName(ch), ch, r.channelName(now)))
		}
	}
	// The computers of the person the turn acts as (ir sh): joining one going on, the lesser of
	// its and this input's.
	if d.Origin != nil {
		o := r.host.JoinedOrigin(to, *d.Origin)
		work.For = &o
	}
	iw, keep := r.iridiumWords(to, true, work, evs...)
	in := assemble.Of(r.compose.Iridium(iw), r.compose.Channel(cw))
	id := session.NewInputID()
	var givenAt int64
	r.log.Given(func(at int64) { givenAt = at })
	if rec, err := json.Marshal(in.Record()); err == nil {
		if err := r.st.AddInjection(store.Injection{Session: to, Channel: ch, Input: id, Seq: seq, At: givenAt, Record: string(rec)}); err != nil {
			r.logf("relay: channel %s: keeping what %s was given: %v", ch, to, err)
		}
	}
	// Whose it is, noted before it is given: the turn it begins or joins is (at most) theirs. None:
	// no one's (a subscription's event, a script's words), as a turn the agent begins itself.
	if d.Origin != nil {
		r.host.NoteInput(to, id, *d.Origin)
	}
	// At work: it joins the turn, whatever channel it is at work for (kumo, 2026-12-07: each
	// message says its channel; it was queued till that turn's end, 2026-12-05). Its words stay
	// in the channel that began the turn (route.Of); this channel it answers with message.create.
	// The turn is whose both are (the lesser, server turnOrigin): a guest's call joining makes it
	// a guest's.
	const steer = true
	var line int64 // where its record is as it is given this
	if st, err := r.ss.State(to); err == nil {
		line = st.End
	}
	// The call made before it is given: the turn that takes it is told as it is (route.Watch).
	c, err := r.route.Add(route.Call{Session: to, Input: id, Channel: ch, Seq: seq, Line: line, React: d.React != nil})
	if err != nil {
		r.logf("relay: channel %s: keeping the call of %s: %v", ch, to, err)
	}
	// Iridium's own words: counted to the newest person's message it is given, else (payerOf)
	// the one it says it is for, its opener, else Iridium's own (system).
	payer := d.Origin
	if iridiums(d.From) && d.React == nil {
		person := d.Origin
		if p, ok := r.newestPerson(ch, me.Seen, seq); ok {
			person = &p
		}
		p := r.payerOf(to, person)
		payer = &p
	}
	_, queued, err := r.ss.SendAs(ctx, to, id, in.String(), r.host.CallBy(session.Call{Channel: ch, Seq: seq, From: d.From}, payer), steer, d.Images...)
	if err != nil {
		r.route.Drop(c)
		r.host.UnnoteInput(id)
		// Not given: not kept as given.
		if err := r.st.RemoveInjection(to, id); err != nil {
			r.logf("relay: channel %s: forgetting what %s was not given: %v", ch, to, err)
		}
		return false, err
	}
	keep()
	if err := r.ledger.PutChannelLedger(to, ch, cl); err != nil {
		r.logf("relay: channel %s: keeping the ledger of %s: %v", ch, to, err)
	}
	if d.React != nil {
		r.seen(ch, to, upTo)
	} else {
		r.seen(ch, to, seq)
	}
	r.Chain.pass(ch, to, d.Link)
	return queued, nil
}

// fileLine is a line that names a file by its path ("[附件] `path`", an agent's "[文件] `path`").
var fileLine = regexp.MustCompile("^\\[(?:附件|文件|file|attachment)\\] `([^`]+)`$")

// fileNames is text, said earlier, as an agent is given it among what it has not read (kumo,
// 2026-11-16): its files by their names alone, not their paths, so that one it was not
// called by does not go and read them; message.get has them whole. The message that calls an
// agent keeps them (deliverTo's said).
func fileNames(text string, files []api.FileRef) string {
	var names []string
	var kept []string
	for _, l := range strings.Split(text, "\n") {
		if m := fileLine.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			names = append(names, filepath.Base(m[1]))
			continue
		}
		kept = append(kept, l)
	}
	for _, f := range files {
		if n := cmp.Or(f.Name, filepath.Base(f.Path)); n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	out := strings.TrimSpace(strings.Join(kept, "\n"))
	if len(names) == 0 {
		return out
	}
	return strings.TrimSpace(out + "\n（附件：" + strings.Join(names, "、") + "）")
}

// Counts: session's agent, a member of a channel, is one it gives messages to: unless its
// session is in the archive (it is passed over until it is shown again) or gone.
func (r *Relay) Counts(session string) bool {
	st, err := r.ss.State(session)
	return err == nil && !st.Archived
}

// seen: session's agent was given channel ch up to message seq; the pages are told.
func (r *Relay) seen(ch, session string, seq int64) {
	r.log.Seen(ch, session, seq)
	r.host.ReadsChanged(ch)
}

// ScriptTriggers are what script x is set off by.
func ScriptTriggers(x store.Script) []api.Trigger {
	var on []api.Trigger
	_ = json.Unmarshal([]byte(x.Triggers), &on)
	if on == nil {
		on = []api.Trigger{}
	}
	return on
}
