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
	// ID: the input id it is sent as ("": one is made); Quote: the message it answers.
	ID    string
	Quote int64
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
	// An agent of the channel speaking through ir: the run goes on, and it wakes only whom it names.
	sender, lk := "", Link{Origin: p.By}
	if p.Session != "" && r.log.In(ch, p.Session) {
		sender, lk = p.Session, r.Chain.Of(ch, p.Session)
		lk.Origin = cmp.Or(lk.Origin, p.By)
	}
	u := p.User
	unseen := ""
	var given int64 // how far the sender has been given the channel
	text, words := p.Text, p.Given
	if clean, status := satori.ExtractStatus(text); status.Has {
		text = clean
		words, _ = satori.ExtractStatus(words)
		if sender != "" {
			r.MarkChannelState(sender, ch)
		}
		r.host.ApplyTurnStatus(ch, sender, status.Need, status.To)
		if strings.TrimSpace(text) == "" && len(p.Files) == 0 && len(p.Images) == 0 {
			return api.SendReply{}, nil
		}
	}
	if strings.Contains(text, "<at") {
		t := r.tableOfCh(ch)
		if err := t.checkAts(text, sender != ""); err != nil {
			return api.SendReply{}, err
		}
		text, words = satori.WithIDs(text, t.rows), satori.WithIDs(words, t.rows)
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
	var quote int64
	if p.Quote > 0 {
		q, ok := r.log.Get(ch, p.Quote)
		if !ok {
			return api.SendReply{}, fmt.Errorf("%w: quote: no message %d in the channel", session.ErrBadRequest, p.Quote)
		}
		quote = q.Seq
	}
	// An agent's words said with ir wake only whom they name (those subscribed to it, only its
	// turn's last: routeSaid).
	who := deliver.From{Member: p.Member, Session: sender, Quiet: sender != ""}
	if sender != "" {
		who.Member = ident.AgentOf(r.st.Node(), sender)
	}
	var wake []string
	var texts map[string][]api.Trigger
	route := func() error {
		routed, named, ts, limit := r.Wakes(text, who, lk, list)
		if limit != 0 {
			return errTooFar(limit)
		}
		texts = ts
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
	of := channel.Data{Quote: quote, Sent: sender != ""}
	// Its files, as the page draws them (the words given to the agents name them already).
	of.Files = p.Files
	if sender != "" {
		// Where it is from: the stretch of the agent's own record since it was called here.
		of.Session, of.To = sender, r.endOf(sender)
		of.From = r.route.Spoke(sender, "", ch, of.To)
	}
	of.Device = p.Device
	seq := r.out.Input(ch, id, text, u, lk.Origin, of)
	if seq == 0 {
		return api.SendReply{}, errors.New("the channel did not take the message")
	}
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
	for _, t := range wake {
		queued, err := r.Deliver(ctx, Delivery{Channel: ch, To: t, Seq: seq, Said: words + r.host.OnText(texts[t]), Input: id, From: from, Images: p.Images, Link: r.Chain.Reach(who, lk), Origin: &origin})
		if err != nil {
			r.logf("relay: channel %s: message %d to %s: %v", ch, seq, t, err)
			firstErr = cmp.Or(firstErr, err)
			failed = append(failed, t)
			why[t] = err
			continue
		}
		sent++
		out.Queued = out.Queued || queued
	}
	if sent == 0 && firstErr != nil {
		r.log.Unsay(ch, seq)
		r.host.Unnames(ch, seq, marked)
		return api.SendReply{}, firstErr
	}
	if sender != "" {
		// Sent: it has what came back with the answer, and its own words where they follow.
		if seq == given+1 {
			given = seq
		}
		r.seen(ch, sender, given)
	}
	// Some got it, some not: said in the channel, where everyone sees whom it did not reach.
	_, by := r.Agents(ch)
	for _, t := range failed {
		r.undelivered(ch, seq, by[t].Shown(), why[t], lk.Origin)
	}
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

// goOns are the messages a person went on with (GoOn), by channel and number: once each.
type goOns struct {
	mu   sync.Mutex
	done map[string]bool
}

// ErrNotAgents: what a person went on with is no agent's words of the channel.
var ErrNotAgents = errors.New("seq: an agent's message of the channel")

// ErrGoneOn: what a person went on with was gone on with already.
var ErrGoneOn = errors.New("already gone on with")

// GoOn: a person (by, as a chain's origin; who, as a member) goes on where agents passing message seq of channel ch on
// were paused (继续; kumo, 2026-11-26): the run begins anew as their speaking begins it, and the
// message paused is passed on as it was to be. Once for each message.
func (r *Relay) GoOn(ch string, seq int64, by string, who satori.User) error {
	m, ok := r.log.Get(ch, seq)
	sender, agent := r.sessionOf(m.Author)
	if !ok || !agent || m.Kind != channel.KindSaid {
		return ErrNotAgents
	}
	key := fmt.Sprintf("%s %d", ch, m.Seq)
	r.goneOn.mu.Lock()
	again := r.goneOn.done[key]
	if r.goneOn.done == nil {
		r.goneOn.done = map[string]bool{}
	}
	r.goneOn.done[key] = true
	r.goneOn.mu.Unlock()
	if again {
		return ErrGoneOn
	}
	r.Chain.Person(ch, by)
	r.out.Happened(ch, who, fmt.Sprintf("%s 已继续 #%d", who.Name, m.Seq), by, &channel.Event{Type: "resumed", Seq: m.Seq})
	r.passOn(m, sender)
	return nil
}

// routeSaid: an agent said m in its turn, in the channel that called it (docs/route.md). Its
// place there goes past its own words where they follow what it was given; the agents it names
// are given it, and with its turn's last words (Final) those subscribed to it; after too many
// agents in a row, nobody is, and the channel says so.
func (r *Relay) routeSaid(m channel.Message) {
	sender, ok := r.sessionOf(m.Author)
	// What it sent with ir was given to whom it names as it was sent.
	if !ok || m.Kind != channel.KindSaid || m.D.Sent {
		return
	}
	if _, by := r.Agents(m.Channel); by[sender].Seen+1 == m.Seq {
		r.seen(m.Channel, sender, m.Seq)
	}
	// The logins it names (ats.go), once it is on its way to the agents it names: what is said
	// after it is told after this returns.
	defer r.host.Names(m.Channel, m.Seq, m.Text, "")
	if m.D.Final {
		go r.host.Heard(m.Channel, m.Seq, m.Text, m.Author, r.log.Shown(sender), r.Chain.Of(m.Channel, sender))
		// A plain "@name" of a member calls no one: it is told so with its next input
		// (docs/inputs.md "@"), by the Iridium that runs it.
		if names := plainAts(m.Text, r.tableOfCh(m.Channel)); len(names) > 0 {
			name, _ := r.facts.ChannelName(m.Channel)
			r.home(sender).note(sender, assemble.PlainAt(cmp.Or(name, m.Channel), names))
		}
	}
	r.passOn(m, sender)
}

// passOn gives what agent sender said (m) to the agents it wakes in its channel of several; past
// the limit, to nobody, and the channel says it is paused.
func (r *Relay) passOn(m channel.Message, sender string) {
	list, by := r.Agents(m.Channel)
	if len(list) < 2 {
		return
	}
	lk := r.Chain.Of(m.Channel, sender)
	// Its turn's last words (Final) wake those subscribed to it too, and the scripts listening;
	// what it says on its way, only whom it names.
	who := deliver.From{Member: m.Author, Session: sender, Quiet: !m.D.Final}
	wake, _, texts, limit := r.Wakes(m.Text, who, lk, list)
	if limit != 0 {
		r.Stopped(m.Channel, m.Seq, limit, lk.Origin)
		return
	}
	if len(wake) == 0 {
		return
	}
	r.notePassedOn(sender, m.Channel)
	from := session.From(api.SystemID, "@"+by[sender].Shown())
	// Its turn goes on for whom the sender's turn it was said in was for.
	o, ok := r.host.SaidOrigin(sender)
	if !ok {
		o = gate.HostIdentity
	}
	go func() {
		for _, t := range wake {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			_, err := r.Deliver(ctx, Delivery{Channel: m.Channel, To: t, Seq: m.Seq, Said: m.Text + r.host.OnText(texts[t]), From: from, Link: r.Chain.Reach(who, lk), Origin: &o})
			cancel()
			if err != nil {
				r.logf("relay: channel %s: message %d to %s: %v", m.Channel, m.Seq, t, err)
				r.undelivered(m.Channel, m.Seq, by[t].Shown(), err, lk.Origin)
				continue
			}
		}
	}()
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
	oldW, newW := assemble.Escape(old), assemble.Escape(text)
	if i := strings.LastIndex(msg, oldW); oldW != "" && i >= 0 {
		msg = msg[:i] + newW + msg[i+len(oldW):]
	} else if j := strings.Index(msg, "/>"); j >= 0 {
		msg = msg[:j+2] + newW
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

// undelivered says in channel ch that message seq did not reach nick, and why (err): its Reason
// where its Iridium and this one refused each other as of their versions ("peer_old": that one is
// older, "here_old": this one; docs/link.md "版本"), which the page says.
func (r *Relay) undelivered(ch string, seq int64, nick string, err error, origin string) {
	reason := ""
	switch {
	case errors.Is(err, sessions.ErrPeerOld):
		reason = "peer_old"
	case errors.Is(err, sessions.ErrHereOld):
		reason = "here_old"
	}
	r.out.Happened(ch, satori.User{}, fmt.Sprintf("未送达 #%d → @%s：%s", seq, nick, strings.TrimSpace(err.Error())), origin, &channel.Event{Type: "undelivered", Seq: seq, Nick: nick, Reason: reason})
}
