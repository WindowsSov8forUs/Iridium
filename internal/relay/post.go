package relay

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

// Post is a message said in a channel (Satori's message.create, a person's, an app's login's, an
// agent's ir), its sayer's rights checked already.
type Post struct {
	Channel string
	// Text: its words as written; Given, as the agents it wakes get them (its files named);
	// Images, the images it carries to them; Files, its files as the page draws them.
	Text, Given string
	Images      []agent.Image
	Files       []api.FileRef
	// ID: the input id it is sent as ("": one is made); Quote: the message it answers;
	// Choice: the message whose quick-action <button> was clicked.
	ID     string
	Quote  int64
	Choice int64
	// From: who it is from as the agents get it (session.From); User: its author as told;
	// Member: the member that says it (a person's, an app's login's).
	From   string
	User   satori.User
	Member string
	// Session: the session whose agent's ir says it ("" none); By: who says it (the run's
	// origin); Origin: whose the turns it begins are; Device: the device it was said from.
	Session string
	By      string
	Origin  gate.Identity
	Device  string
	// May: its sayer may wake agent (named, subscribed).
	May func(agent string) error
	// BeforeWake runs after the message is written to the channel and before routing/delivery,
	// so agents invited alongside words (message.create _data.members) land after the message
	// and are still woken by it.
	BeforeWake func()
}

// Post says p in its channel and gives it to the agents it wakes. An agent speaking with ir is
// held to what it has seen of the channel (docs/channels.md "发送检查"): with too much unseen, or
// one naming it, it is refused (BehindError) and given what it missed. A person needs the right
// to wake each agent the message names; one that would merely receive everything is passed over
// without it.
func (r *Relay) Post(ctx context.Context, p Post) (api.SendReply, error) {
	ch := p.Channel
	list, _ := r.Agents(ch)
	// An agent speaking through ir continues the current run.
	sender, lk := "", Link{Origin: p.By}
	if p.Session != "" && r.log.In(ch, p.Session) {
		sender, lk = p.Session, r.Chain.Of(ch, p.Session)
		lk.Origin = cmp.Or(lk.Origin, p.By)
	}
	u := p.User
	unseen := ""
	var given int64 // how far the sender has been given the channel
	text, words := p.Text, p.Given
	var plan StatusPlan
	clean, status := satori.ExtractStatus(text)
	if status.Has || len(status.Buttons) > 0 {
		text = clean
		words, _ = satori.ExtractStatus(words)
	}
	if status.Has {
		plan = r.host.PlanStatus(ch, sender, text, status)
		if len(plan.Missing) > 0 {
			return api.SendReply{}, fmt.Errorf("%w: unresolved handoff %s. Choose a member by ID or platform: %s", ErrNoMention, strings.Join(plan.Missing, ", "), r.tableOfCh(ch).choices(plan.Missing...))
		}
	}
	waitNote, wakeAgents, buttons := plan.Wait, plan.Agents, replyButtons(status.Buttons)
	turn := r.route.Now(sender)
	commit := func(seq int64) {
		if status.Has {
			r.markStatus(sender, ch, turn, status)
			plan.Apply(seq)
		}
	}
	if strings.Contains(text, "<at") {
		t := r.tableOfCh(ch)
		if err := t.checkAts(text, sender != ""); err != nil {
			return api.SendReply{}, err
		}
		text, words = satori.WithIDs(text, t.rows), satori.WithIDs(words, t.rows)
		text, words = satori.WithNames(text, r.host.NameOf), satori.WithNames(words, r.host.NameOf)
	}
	if sender != "" {
		u = satori.User{ID: ident.AgentOf(r.st.Node(), sender)}
		_, by := r.Agents(ch)
		me := by[sender]
		// What it has not seen is given to it now (docs/inputs.md, timing 4): with the refusal,
		// or with the answer once the message is sent. Its place moves as far as what it is
		// given, no further.
		cw, _, upTo, count, named, err := r.channelWords(ch, me, by, list, wordsOf{Only: true})
		if err != nil {
			return api.SendReply{}, err
		}
		if named || count > BehindMax {
			in := assemble.Behind(cw, count, named)
			r.irGiven(sender, ch, in)
			r.seen(ch, sender, upTo)
			return api.SendReply{}, &BehindError{in.String()}
		}
		var in assemble.Injection
		if len(cw.Msgs) > 0 {
			in = assemble.Of(r.compose.Channel(cw))
		}
		// Into its own work channel in its turn, where its output is posted by itself: said, and
		// told so (agents posted their replies there twice).
		if r.workNow(sender) == ch {
			in = assemble.PostedInWork(in)
		}
		if !in.Empty() {
			unseen = in.String()
			r.irGiven(sender, ch, in)
		}
		given = upTo
	}
	// Answering a message (<quote>): kept with it, and given to whom it wakes; it calls no one
	// (docs/channels.md "叫起谁": only the @ in the words do).
	var quote, choice int64
	if p.Quote > 0 {
		q, ok := r.log.Get(ch, p.Quote)
		if !ok {
			return api.SendReply{}, fmt.Errorf("%w: quote: no message %d in the channel", session.ErrBadRequest, p.Quote)
		}
		quote = q.Seq
	}
	if p.Choice > 0 {
		q, ok := r.log.Get(ch, p.Choice)
		if !ok {
			return api.SendReply{}, fmt.Errorf("%w: choice: no message %d in the channel", session.ErrBadRequest, p.Choice)
		}
		choice = q.Seq
	}
	if (status.Has || len(status.Buttons) > 0) && strings.TrimSpace(text) == "" &&
		len(p.Files) == 0 && len(p.Images) == 0 && waitNote == nil && len(buttons) == 0 {
		commit(0)
		r.requestSecrets(sender, turn, ch, status)
		return api.SendReply{}, nil
	}
	who := deliver.From{Member: p.Member, Session: sender, Quiet: sender != ""}
	if sender != "" {
		who.Member = ident.AgentOf(r.st.Node(), sender)
	}
	var wake []string
	var texts map[string][]api.Trigger
	route := func() error {
		routed, named, ts, paused := r.wakes(text, who, lk, list, wakeAgents)
		if paused {
			return errPaused()
		}
		texts = ts
		if ident.IsAgent(who.Member) && waitNote != nil {
			for t, x := range handTexts(list, who.Member, text, waitNote, wakeAgents) {
				if texts == nil {
					texts = map[string][]api.Trigger{}
				}
				texts[t] = x
			}
		}
		wake = wake[:0]
		for _, t := range routed {
			if err := p.May(t); err != nil && sender == "" {
				if slices.Contains(named, t) {
					return err
				}
				continue
			}
			wake = append(wake, t)
		}
		return nil
	}
	if p.BeforeWake == nil {
		if err := route(); err != nil {
			return api.SendReply{}, err
		}
	}
	id := p.ID
	if id == "" {
		id = session.NewInputID()
	}
	// An agent's words are an agent's (kind "said"), marked as sent.
	of := channel.Data{Quote: quote, Choice: choice, Sent: sender != "", Wait: waitNote, Buttons: buttons}
	// Its files, as the page draws them (the words given to the agents name them already).
	of.Files = p.Files
	if sender != "" {
		// Where it is from: the stretch of the agent's own record since it was called here.
		of.Session, of.To = sender, r.endOf(sender)
		of.From = r.route.Spoke(sender, "", ch, of.To)
	}
	of.Device = p.Device
	if strings.TrimSpace(words) == "" && waitNote != nil {
		words = waitNote.Text
	}
	seq, isNew := r.out.Input(ch, id, text, u, lk.Origin, of)
	if seq == 0 {
		return api.SendReply{}, errors.New("the channel did not take the message")
	}
	if !isNew {
		return api.SendReply{Input: id, Seq: seq, Said: true}, nil
	}
	r.requestSecrets(sender, turn, ch, status)
	// The logins it names have a mark (ats.go).
	author := ""
	if sender == "" {
		author = p.Member
	}
	marked := r.host.Names(ch, seq, text, author)
	from := p.From
	// Said: a person's begins a new run.
	if sender == "" {
		lk = r.Chain.Person(ch, p.By)
		go r.host.Heard(ch, seq, p.Text, p.Member, u.Name, lk)
	} else {
		// An agent's words reach the others under the name it goes by, as routeSaid gives them,
		// not its ir's tag (a session's id: kumo, 2026-11-16).
		from = session.From(api.SystemID, "@"+r.log.ShownIn(ch, sender))
	}
	if p.BeforeWake != nil {
		p.BeforeWake()
		list, _ = r.Agents(ch)
		if err := route(); err != nil {
			r.log.Unsay(ch, seq)
			r.host.Unnames(ch, seq, marked)
			return api.SendReply{}, err
		}
	}
	out := api.SendReply{Input: id, Seq: seq, Said: true, Unseen: unseen}
	var firstErr error
	var failed []string
	why := map[string]error{} // each failed one's error
	sent := 0
	// The turn it begins is the sender's doing: the woken agent's ir acts as that login, the
	// channel's own agent's only when it is the one woken (origin.go).
	origin := p.Origin
	next := r.Chain.Reach(who, lk)
	outcomes := deliverParallel(len(wake), func(i int) (bool, error) {
		t := wake[i]
		said := words
		if strings.TrimSpace(p.Given) == "" && waitNote != nil {
			said = targetText(waitNote, ident.AgentOf(r.st.Node(), t))
		}
		return r.Deliver(ctx, Delivery{Channel: ch, To: t, Seq: seq, Said: said + r.host.OnText(texts[t]), Input: id, From: from, Images: p.Images, Link: next, Origin: &origin})
	})
	for i, t := range wake {
		queued, err := outcomes[i].queued, outcomes[i].err
		if err != nil {
			r.logf("relay: channel %s: message %d to %s: %v", ch, seq, t, err)
			if errors.Is(err, sessions.ErrUnanswered) {
				sent++
				out.Queued = true
				continue
			}
			firstErr = cmp.Or(firstErr, err)
			failed = append(failed, t)
			why[t] = err
			continue
		}
		sent++
		out.Queued = out.Queued || queued
	}
	if sent == 0 && firstErr != nil {
		r.UndoSend(Sent{Channel: ch, Seq: seq, Marked: marked}, firstErr)
		return api.SendReply{}, firstErr
	}
	commit(seq)
	if len(wakeAgents) > 0 {
		r.handoffResult(ch, seq, sender, lk.Origin, waitNote, wake, failed)
	}
	if sender != "" {
		// Sent: it has what came back with the answer, and its own words where they follow.
		if seq == given+1 {
			given = seq
		}
		r.seen(ch, sender, given)
	}
	// Some got it, some not: said in the channel, where everyone sees whom it did not reach.
	active, by := r.Agents(ch)
	for _, t := range failed {
		r.undelivered(ch, seq, by[t].Shown(), why[t], lk.Origin)
	}
	r.noteArchived(ch, seq, text, sender, who, lk.Origin, active)
	return out, nil
}

// Command is the command text gives one agent of channel ch, if it is one (docs/channels.md
// "叫起谁"): "@<what calls it> /<command>" (its nick, its name, its user id; an <at> of it), the
// mention of exactly one of its agents and then the command, by a person (person); or
// "/<command>" alone where the channel has one agent. A command is /clear or one of the agent's
// own (its driver's: sessions.IsCommand). to: the agent's session; cmd: the command, the mention
// left out. It is not said in the channel, and wakes no one else: it goes to that agent alone.
// Several agents named, or words before the command: no command.
func (r *Relay) Command(ch, text string, person bool) (to, cmd string, ok bool) {
	list, _ := r.Agents(ch)
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "<at ") {
		// Resolve the address before reading the command, so a duplicate
		// display name cannot redirect a command intended for another node.
		members := r.tableOfCh(ch).rows
		text = satori.MapAts(text, func(e satori.Element) string {
			if id := e.Attr("id"); id != "" {
				return "@" + id
			}
			if found := e.Targets(members); len(found) == 1 {
				return "@" + found[0].ID
			}
			return satori.String([]satori.Element{e})
		})
	}
	agents := r.log.Agents(ch)
	switch {
	case strings.HasPrefix(text, "/"):
		if len(agents) != 1 {
			return "", "", false
		}
		to, cmd = agents[0], text
	case strings.HasPrefix(text, "@") && person:
		// The longest of the agents' calls the words begin with, a space after it.
		long := 0
		for _, a := range list {
			for _, call := range []string{a.Call, deliver.IDCall(a)} {
				end := 1 + len(call)
				if call == "" || len(text) <= end || len(call) <= long || !strings.EqualFold(text[1:end], call) {
					continue
				}
				if c, _ := utf8.DecodeRuneInString(text[end:]); !unicode.IsSpace(c) {
					continue
				}
				if rest := strings.TrimSpace(text[end:]); strings.HasPrefix(rest, "/") {
					to, cmd, long = a.Session, rest, len(call)
				}
			}
		}
		if to == "" {
			return "", "", false
		}
	default:
		return "", "", false
	}
	return to, cmd, r.IsCommand(to, cmd)
}

// IsCommand: text is /clear or a command of session id's agent, which goes straight to it.
func (r *Relay) IsCommand(id, text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), "/") && (session.IsClear(text) || r.ss.IsCommand(id, text))
}

// goOns are the messages paused at deliver.MaxIdle (stopped) and those a person went on with
// (done), by "<channel> <seq>": once each.
type goOns struct {
	mu      sync.Mutex
	stopped map[string]bool
	done    map[string]bool
}

func (r *Relay) noteStopped(ch string, seq int64) {
	if ch == "" || seq <= 0 {
		return
	}
	key := fmt.Sprintf("%s %d", ch, seq)
	r.goneOn.mu.Lock()
	if r.goneOn.stopped == nil {
		r.goneOn.stopped = map[string]bool{}
	}
	r.goneOn.stopped[key] = true
	r.goneOn.mu.Unlock()
}

// pausedState reports whether message seq of channel ch was paused by Stopped and whether it has
// already been resumed by GoOn, consulting the channel log across daemon restarts when needed.
func (r *Relay) pausedState(ch string, seq int64) (stopped, resumed bool) {
	key := fmt.Sprintf("%s %d", ch, seq)
	r.goneOn.mu.Lock()
	stopped = r.goneOn.stopped[key]
	resumed = r.goneOn.done[key]
	r.goneOn.mu.Unlock()
	if stopped && resumed {
		return true, true
	}
	const page = 500
	for cursor := seq; ; {
		msgs, err := r.log.List(ch, 0, cursor, page)
		if err != nil || len(msgs) == 0 {
			break
		}
		for _, msg := range msgs {
			if msg.Seq > cursor {
				cursor = msg.Seq
			}
			if msg.D.Event == nil || msg.D.Event.Seq != seq {
				continue
			}
			switch msg.D.Event.Type {
			case "stopped":
				stopped = true
			case "resumed":
				resumed = true
			}
		}
		if (stopped && resumed) || len(msgs) < page {
			break
		}
	}
	if stopped || resumed {
		r.goneOn.mu.Lock()
		if stopped {
			if r.goneOn.stopped == nil {
				r.goneOn.stopped = map[string]bool{}
			}
			r.goneOn.stopped[key] = true
		}
		if resumed {
			if r.goneOn.done == nil {
				r.goneOn.done = map[string]bool{}
			}
			r.goneOn.done[key] = true
		}
		r.goneOn.mu.Unlock()
	}
	return stopped, resumed
}

// ErrNotAgents: what a person went on with is no paused agent message of the channel.
var ErrNotAgents = fault.New(fault.NoSuchMessage, "seq: an agent's paused message of the channel")

// ErrGoneOn: what a person went on with was gone on with already.
var ErrGoneOn = fault.New(fault.AlreadyGoneOn, "already gone on with")

// GoOn: a person (by, as a chain's origin; who, as a member; origin, whose the resumed turns are;
// may, which agents they may wake) goes on where agents passing message seq of channel ch on were
// paused (继续; kumo, 2026-11-26): the run begins anew as their speaking begins it, and the
// message paused is passed on under the caller's own permissions. Once for each message.
func (r *Relay) GoOn(ch string, seq int64, by string, who satori.User, origin gate.Identity, may func(agent string) error) error {
	m, ok := r.log.Get(ch, seq)
	sender, agent := r.sessionOf(m.Author)
	if !ok || !agent || m.Kind != channel.KindSaid {
		return ErrNotAgents
	}
	stopped, already := r.pausedState(ch, m.Seq)
	if !stopped {
		return ErrNotAgents
	}
	if already {
		return ErrGoneOn
	}
	var allowed map[string]bool
	if may != nil {
		list, _ := r.Agents(m.Channel)
		whoFrom := deliver.From{Member: m.Author, Session: sender}
		waitAgents := r.waitAgentSessions(m, sender, list)
		routed, named, _, _ := r.wakes(m.Text, whoFrom, Link{Origin: by}, list, waitAgents)
		allowed = make(map[string]bool, len(routed))
		var firstDenied error
		for _, t := range routed {
			if err := may(t); err != nil {
				if slices.Contains(named, t) || slices.Contains(waitAgents, t) {
					return err
				}
				if firstDenied == nil {
					firstDenied = err
				}
				continue
			}
			allowed[t] = true
		}
		if len(routed) > 0 && len(allowed) == 0 && firstDenied != nil {
			return firstDenied
		}
	}
	key := fmt.Sprintf("%s %d", ch, m.Seq)
	r.goneOn.mu.Lock()
	again := r.goneOn.done[key]
	if !again {
		if r.goneOn.done == nil {
			r.goneOn.done = map[string]bool{}
		}
		r.goneOn.done[key] = true
	}
	r.goneOn.mu.Unlock()
	if again {
		return ErrGoneOn
	}
	r.Chain.Person(ch, by)
	r.out.Happened(ch, who, fmt.Sprintf("%s 已继续 #%d", who.Name, m.Seq), by, &channel.Event{Type: "resumed", Seq: m.Seq})
	r.passOnWith(m, sender, &origin, allowed)
	return nil
}

// routeSaid: an agent said m in its turn, in the channel that called it (docs/route.md).
// Notify people immediately. Only the final words go to listening scripts.
func (r *Relay) routeSaid(m channel.Message) {
	sender, ok := r.sessionOf(m.Author)
	// What it sent with ir was given to whom it names as it was sent.
	if !ok || m.Kind != channel.KindSaid || m.D.Sent {
		return
	}
	if _, by := r.Agents(m.Channel); by[sender].Seen+1 == m.Seq {
		r.seen(m.Channel, sender, m.Seq)
	}
	r.host.Names(m.Channel, m.Seq, m.Text, "")
	if m.D.Final {
		go r.host.Heard(m.Channel, m.Seq, m.Text, m.Author, r.log.Shown(sender), r.Chain.Of(m.Channel, sender))
		// A plain "@name" of a member calls no one: it is told so with its next input
		// (docs/inputs.md "@"), by the Iridium that runs it.
		if names := plainAts(m.Text, r.tableOfCh(m.Channel)); len(names) > 0 {
			name, _ := r.facts.ChannelName(m.Channel)
			r.home(sender).note(sender, assemble.PlainAt(cmp.Or(name, m.Channel), names))
		}
	}
}

func targetText(note *channel.WaitNote, member string) string {
	if note == nil {
		return ""
	}
	for _, t := range note.Targets {
		if t.ID == member && t.Text != "" {
			return t.Text
		}
	}
	return note.Text
}

// handTexts are, for each agent of wake (woken by sender's status tag, said with body text and
// that target's own summary in note), the entries of its wake list that did, with words for it
// (deliver.Lists), as OnText gives them.
func handTexts(list []deliver.Agent, sender, body string, note *channel.WaitNote, wake []string) map[string][]api.Trigger {
	var out map[string][]api.Trigger
	for _, a := range list {
		if !slices.Contains(wake, a.Session) {
			continue
		}
		said := body
		if sum := targetText(note, a.Member); sum != "" {
			said = body + "\n" + sum
		}
		if ts, _ := deliver.Lists(a, sender, said); len(ts) > 0 {
			if out == nil {
				out = map[string][]api.Trigger{}
			}
			out[a.Session] = ts
		}
	}
	return out
}

// Secret buttons declare an approval request. The native card owns the
// value entry and the continuation of the call that asked for it.
func (r *Relay) requestSecrets(id, turn, ch string, status satori.TurnStatus) {
	if r.RequestSecret == nil || id == "" || turn == "" ||
		status.Has && !status.Working && status.Need == "" && len(status.Waits) == 0 {
		return
	}
	if _, stopped := r.stoppedBy.Load(id); stopped {
		return
	}
	for _, b := range status.Buttons {
		if b.Type == "secret" {
			r.RequestSecret(id, turn, ch, b.Name, b.Note)
		}
	}
}

func replyButtons(bs []satori.ReplyButton) []channel.Button {
	if len(bs) == 0 {
		return nil
	}
	var out []channel.Button
	for _, b := range bs {
		if b.Type == "send" {
			out = append(out, channel.Button{Type: b.Type, Label: b.Label, Text: b.Text})
		}
	}
	return out
}

func (r *Relay) waitAgentSessions(m channel.Message, sender string, list []deliver.Agent) []string {
	if m.D.Wait == nil {
		return nil
	}
	var out []string
	for _, t := range m.D.Wait.Targets {
		if t.Kind != "agent" || t.ID == "" {
			continue
		}
		sess, ok := r.sessionOf(t.ID)
		if !ok || sess == "" || sess == sender {
			continue
		}
		if !slices.ContainsFunc(list, func(a deliver.Agent) bool { return a.Session == sess }) {
			continue
		}
		if !slices.Contains(out, sess) {
			out = append(out, sess)
		}
	}
	return out
}

// handoffResult records receipt per target. A successful inline mention
// must not mask a failed handoff to another agent.
func (r *Relay) handoffResult(ch string, seq int64, sender, origin string, note *channel.WaitNote, attempted, failed []string) {
	if note == nil || !slices.ContainsFunc(note.Targets, func(w channel.WaitWho) bool { return w.Kind == "agent" }) {
		return
	}
	var previous, missing []string
	m, ok := r.log.Revise(ch, seq, nil, func(d *channel.Data) {
		if d.Wait == nil {
			return
		}
		for i := range d.Wait.Targets {
			w := &d.Wait.Targets[i]
			if w.Kind != "agent" {
				continue
			}
			if w.Woken != nil && !*w.Woken {
				previous = append(previous, w.Name)
			}
			id, _ := r.sessionOf(w.ID)
			woke := slices.Contains(attempted, id) && !slices.Contains(failed, id)
			w.Woken = &woke
			if !woke {
				missing = append(missing, w.Name)
			}
		}
	})
	if !ok {
		return
	}
	r.out.Live("message-updated", m, false, origin)
	if len(previous) != 0 || len(missing) != 0 {
		need := func(names []string) string {
			if len(names) == 0 {
				return ""
			}
			return "未唤醒 " + strings.Join(names, "、") + "。" + note.Text
		}
		r.host.HandoffNeed(ch, sender, m.Seq, need(previous), need(missing))
	}
}

// passOn gives what agent sender said (m) to the agents it wakes in its channel of several; past
// the limit, to nobody, and the channel says it is paused.
func (r *Relay) passOn(m channel.Message, sender string) {
	r.passOnWith(m, sender, nil, nil)
}

func (r *Relay) passOnWith(m channel.Message, sender string, overrideOrigin *gate.Identity, allowed map[string]bool) {
	list, by := r.Agents(m.Channel)
	lk := r.Chain.Of(m.Channel, sender)
	who := deliver.From{Member: m.Author, Session: sender}
	if overrideOrigin == nil {
		r.noteArchived(m.Channel, m.Seq, m.Text, sender, who, lk.Origin, list)
	}
	if len(list) < 2 {
		r.handoffResult(m.Channel, m.Seq, sender, lk.Origin, m.D.Wait, nil, nil)
		return
	}
	waitAgents := r.waitAgentSessions(m, sender, list)
	wake, _, _, paused := r.wakes(m.Text, who, lk, list, waitAgents)
	if paused {
		r.Stopped(m.Channel, m.Seq, lk.Origin)
		r.handoffResult(m.Channel, m.Seq, sender, lk.Origin, m.D.Wait, nil, nil)
		return
	}
	if allowed != nil {
		wake = slices.DeleteFunc(wake, func(t string) bool { return !allowed[t] })
	}
	if len(wake) == 0 {
		if len(waitAgents) == 0 {
			r.handoffResult(m.Channel, m.Seq, sender, lk.Origin, m.D.Wait, nil, nil)
		}
		return
	}
	r.notePassedOn(sender, m.Channel)
	from := session.From(api.SystemID, "@"+by[sender].Shown())
	// A resumed handoff runs under the caller who chose Continue; an automatic handoff continues
	// under the sender turn's origin (the host falls back where none is recorded: SaidOrigin).
	var o gate.Identity
	if overrideOrigin != nil {
		o = *overrideOrigin
	} else if orig, ok := r.host.SaidOrigin(sender); ok {
		o = orig
	}
	saidText := m.Text
	if strings.TrimSpace(saidText) == "" && m.D.Wait != nil {
		saidText = m.D.Wait.Text
	}
	var texts map[string][]api.Trigger
	if m.D.Wait != nil {
		texts = handTexts(list, m.Author, m.Text, m.D.Wait, waitAgents)
	}
	next := r.Chain.Reach(who, lk)
	r.passes.start(func(baseCtx context.Context) {
		outcomes := deliverParallel(len(wake), func(i int) (bool, error) {
			if err := baseCtx.Err(); err != nil {
				return false, err
			}
			ctx, cancel := context.WithTimeout(baseCtx, 60*time.Second)
			defer cancel()
			t := wake[i]
			said := saidText
			if strings.TrimSpace(m.Text) == "" && m.D.Wait != nil {
				said = targetText(m.D.Wait, by[t].Member)
			}
			return r.Deliver(ctx, Delivery{Channel: m.Channel, To: t, Seq: m.Seq, Said: said + r.host.OnText(texts[t]), From: from, Link: next, Origin: &o})
		})
		if baseCtx.Err() != nil {
			return
		}
		var failed []string
		for i, t := range wake {
			if err := outcomes[i].err; err != nil {
				r.logf("relay: channel %s: message %d to %s: %v", m.Channel, m.Seq, t, err)
				if errors.Is(err, sessions.ErrUnanswered) {
					continue
				}
				failed = append(failed, t)
				r.undelivered(m.Channel, m.Seq, by[t].Shown(), err, lk.Origin)
			}
		}
		r.handoffResult(m.Channel, m.Seq, sender, lk.Origin, m.D.Wait, wake, failed)
	})
}

// passes tracks in-flight passOnWith deliveries so Relay.Close waits up to 5s before canceling and draining them.
type passes struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	closed bool
	wg     sync.WaitGroup
}

func (p *passes) start(fn func(context.Context)) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	if p.ctx == nil {
		p.ctx, p.cancel = context.WithCancel(context.Background())
	}
	ctx := p.ctx
	p.wg.Add(1)
	p.mu.Unlock()
	go func() {
		defer p.wg.Done()
		fn(ctx)
	}()
}

func (p *passes) close() {
	p.mu.Lock()
	p.closed = true
	cancel := p.cancel
	p.mu.Unlock()
	done := make(chan struct{})
	go func() { p.wg.Wait(); close(done) }()
	select {
	case <-done:
		if cancel != nil {
			cancel()
		}
		return
	case <-time.After(5 * time.Second):
	}
	if cancel != nil {
		cancel()
	}
	select {
	case <-done:
	case <-time.After(time.Second):
	}
}

type deliverOutcome struct {
	queued bool
	err    error
}

func deliverParallel(n int, fn func(i int) (bool, error)) []deliverOutcome {
	res := make([]deliverOutcome, n)
	if n <= 1 {
		for i := range n {
			res[i].queued, res[i].err = fn(i)
		}
		return res
	}
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res[i].queued, res[i].err = fn(i)
		}()
	}
	wg.Wait()
	return res
}

// RelayOf is what block b of session's record was given as by a channel (satori.Relayer): the
// messages of the channel's words in it (docs/inputs.md: <channel> with its <message>s, the one
// that called the agent last), each as it was written there, not read again from the channel. Who
// said each is looked up by its number only for the id of its author. None for a block that gives
// no channel's messages (Iridium's words alone, one given before 0.2.112).
func (r *Relay) RelayOf(session string, b api.Block) (satori.Relay, bool) {
	if !assemble.Framed(b.Text) {
		return satori.Relay{}, false
	}
	ch := assemble.ChannelOf(b.Text)
	given := assemble.Messages(b.Text)
	if ch == "" || len(given) == 0 {
		return satori.Relay{}, false
	}
	_, by := r.Agents(ch)
	out := satori.Relay{Channel: ch, Name: r.host.ChannelName(ch), Seq: given[len(given)-1].Seq}
	for _, g := range given {
		u := satori.User{Name: g.Who}
		if cm, ok := r.log.Get(ch, g.Seq); ok && g.Seq > 0 {
			u.ID = cm.Author
			if u.Name == "" {
				u.Name = WhoOf(cm, by)
			}
		}
		out.Msgs = append(out.Msgs, satori.RelayMsg{ID: g.ID, User: u, Text: assemble.Plain(g.Words)})
	}
	return out, true
}

// EditGiven changes message seq of channel ch where it waits in the queues of the agents it
// was given to: each got it under an input of its own, which the injection kept of it names.
// Taken back (text nil), the agent was never given it: its call is closed, what it was given is
// forgotten, and its place in the channel is where it was before. may: the editor may wake
// that agent. How many queues had it.
func (r *Relay) EditGiven(ch string, seq int64, old string, text *string, may func(agent string) error) (int, error) {
	n := 0
	for _, id := range r.log.Agents(ch) {
		st, err := r.ss.State(id)
		if err != nil {
			continue
		}
		rows, err := r.st.Injections(id, 0)
		if err != nil {
			return n, err
		}
		for _, in := range rows {
			if in.Channel != ch || in.Seq != seq {
				continue
			}
			i := slices.IndexFunc(st.Queue, func(q api.Queued) bool { return q.ID == in.Input })
			if i < 0 {
				continue
			}
			if err := may(id); err != nil {
				return n, err
			}
			if text != nil {
				if err := r.ss.EditQueued(id, in.Input, givenWith(st.Queue[i].Text, seq, old, *text)); err != nil {
					return n, err
				}
				n++
				continue
			}
			if err := r.ss.DeleteQueued(id, in.Input); err != nil {
				return n, err
			}
			n++
			r.route.Close(id, func(c route.Call) bool { return c.Input == in.Input })
			if err := r.st.RemoveInjection(id, in.Input); err != nil {
				r.logf("relay: channel %s: forgetting what %s was not given: %v", ch, id, err)
			}
			var rec assemble.Record
			if json.Unmarshal([]byte(in.Record), &rec) == nil {
				r.log.Unseen(ch, id, firstGiven(rec, seq)-1)
				r.host.ReadsChanged(ch)
			}
		}
	}
	return n, nil
}

// Unqueue takes back input, a command said in channel ch to one of its agents (Command: no
// message of the channel; message.create named it by its input) while it still waits in that
// agent's queue. may: the caller may wake that agent. The agent it waited for; "" where none of
// ch's agents has it waiting (taken already, or no such command).
func (r *Relay) Unqueue(ch, input string, may func(agent string) error) (string, error) {
	if input == "" {
		return "", nil
	}
	for _, id := range r.log.Agents(ch) {
		st, err := r.ss.State(id)
		if err != nil || !slices.ContainsFunc(st.Queue, func(q api.Queued) bool { return q.ID == input && q.Channel == ch && q.Seq == 0 }) {
			continue
		}
		if err := may(id); err != nil {
			return "", err
		}
		if err := r.ss.DeleteQueued(id, input); err != nil {
			return "", err
		}
		r.host.UnnoteInput(input)
		return id, nil
	}
	return "", nil
}

// givenWith is given, what an agent gets for message seq of a channel (its words, the calling
// message last), with the words text in old's place in that message.
func givenWith(given string, seq int64, old, text string) string {
	head := fmt.Sprintf(`<message id="%d">`, seq)
	at := strings.LastIndex(given, head)
	if at < 0 {
		return given
	}
	end := strings.Index(given[at:], "</message>")
	if end < 0 {
		return given
	}
	msg := given[at : at+end]
	if cAt := strings.Index(msg, `<choice of="`); cAt >= 0 {
		if cEnd := strings.Index(msg[cAt:], "/>"); cEnd >= 0 {
			rest := msg[cAt+len(`<choice of="`) : cAt+cEnd]
			if qEnd := strings.IndexByte(rest, '"'); qEnd > 0 {
				msg = msg[:cAt] + `<quote id="` + rest[:qEnd] + `"/>` + msg[cAt+cEnd+2:]
			}
		}
	}
	oldW, newW := assemble.Escape(old), assemble.Escape(text)
	if i := strings.LastIndex(msg, oldW); oldW != "" && i >= 0 {
		msg = msg[:i] + newW + msg[i+len(oldW):]
	} else {
		after := 0
		for _, tag := range []string{`<author `, `<quote `} {
			if k := strings.Index(msg[after:], tag); k >= 0 {
				if endTag := strings.Index(msg[after+k:], "/>"); endTag >= 0 {
					after += k + endTag + 2
				}
			}
		}
		if after > 0 {
			msg = msg[:after] + newW
		}
	}
	return given[:at] + msg + given[at+end:]
}

// firstGiven is the number of the first message record rec gives: where what the agent was given
// for message seq began.
func firstGiven(rec assemble.Record, seq int64) int64 {
	first := seq
	for _, g := range assemble.Messages(rec.Text) {
		if g.Seq > 0 {
			first = min(first, g.Seq)
		}
	}
	return first
}

// undelivered says in channel ch that message seq did not reach nick, and why (err): its Reason the
// registered cause (fault.Kind.Code) the page has words for, "" none.
func (r *Relay) undelivered(ch string, seq int64, nick string, err error, origin string) {
	reason := ""
	if k := fault.Of(err); k != nil && !k.Told {
		reason = k.Code
	}
	r.out.Happened(ch, satori.User{}, fmt.Sprintf("未送达 #%d → @%s：%s", seq, nick, strings.TrimSpace(err.Error())), origin, &channel.Event{Type: "undelivered", Seq: seq, Nick: nick, Reason: reason})
}
