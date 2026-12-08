package relay

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Channels of other Iridiums (docs/link.md "重新设计"): their ids here are "<node>/<id>", their
// words and members there; an agent here is in one as a login of this Iridium's app there. Words
// there that name it wake it as its own channel's do (DeliverThere); what it writes in a turn such
// a channel began is said there (Remoter.SayThere), none of it kept here.

// Remoter is a Host with channels of other Iridiums: There, ch is one; SayThere says text in
// channel ch there as session's agent, words of its turn that channel called (done when said).
type Remoter interface {
	There(ch string) bool
	SayThere(session, ch, text string)
}

// There is a message of another Iridium's channel that names an agent here (Channel: the
// channel's id here, Name its name, Ir the Iridium it is on, by name): message Seq, said by Author
// (by name; From its user ID here), Said its words (Satori's content), to the agent of session
// To. Src: who it is from, as sessions.Sessions.SendAs takes it; Origin: whose the turn it begins
// is. Payer: whom here its turn is counted to where Origin is no one here (that Iridium's person:
// the one who linked it, payable, else as payerOf); nil, Origin. Self: the name the agent goes by
// there (its login's), what the words that name it call it.
type There struct {
	Channel, Name, Ir string
	To, Self          string
	Seq               int64
	Author, From      string
	Said              string
	Src               string
	Origin            *gate.Identity
	Payer             *gate.Identity
}

// DeliverThere gives d to its agent as a message of its own channel that names it is given
// (Deliver), the channel's words being the message alone (what else was said there is read
// there: message.list): it begins a turn, that channel its work channel, or joins the one it is
// at, told so and how to answer there (event-joined-from). Whether it waits in its queue.
func (r *Relay) DeliverThere(ctx context.Context, d There) (bool, error) {
	to := d.To
	defer r.Chain.lock(to)()
	self := cmp.Or(d.Self, "agent")
	t := tableOf([]assemble.Member{{Name: d.Author, ID: d.From}, {Name: self, ID: store.AgentMember(to)}})
	call := assemble.Msg{Seq: d.Seq, Author: d.Author, From: d.From, Body: agentWords(satori.ForwardWords(d.Said), true, t)}
	var evs []string
	work := workAt{Channel: d.Channel, New: true}
	if now := r.workNow(to); now != "" {
		work = workAt{Channel: now}
		if now != d.Channel && r.host.HasIR(to) {
			evs = append(evs, assemble.JoinedFrom(cmp.Or(d.Name, d.Channel), d.Channel, r.channelName(now)))
		}
	}
	// Another Iridium's person has no computers here (Facts.Computers): none told. Joining a turn
	// going on, the computers of the one it acts as then.
	if d.Origin != nil {
		o := r.host.JoinedOrigin(to, *d.Origin)
		work.For = &o
	}
	iw, keep := r.iridiumWords(to, true, work, evs...)
	msgs, _ := assemble.Fit([]assemble.Msg{call}, true)
	cw := assemble.Channel{ID: d.Channel, Name: d.Name, Ir: d.Ir, Msgs: msgs, Pull: r.host.HasIR(to)}
	in := assemble.Of(r.compose.Iridium(iw), r.compose.Channel(cw))
	id := session.NewInputID()
	if rec, err := json.Marshal(in.Record()); err == nil {
		if err := r.st.AddInjection(store.Injection{Session: to, Channel: d.Channel, Input: id, Seq: d.Seq, At: time.Now().UnixMilli(), Record: string(rec)}); err != nil {
			r.logf("relay: channel %s: keeping what %s was given: %v", d.Channel, to, err)
		}
	}
	if d.Origin != nil {
		r.host.NoteInput(to, id, *d.Origin)
	}
	var line int64
	if st, err := r.ss.State(to); err == nil {
		line = st.End
	}
	c, err := r.route.Add(route.Call{Session: to, Input: id, Channel: d.Channel, Seq: d.Seq, Line: line})
	if err != nil {
		r.logf("relay: channel %s: keeping the call of %s: %v", d.Channel, to, err)
	}
	by := d.Origin
	if d.Payer != nil {
		p := r.payerOf(to, d.Payer)
		by = &p
	}
	sc := r.host.CallBy(session.Call{Channel: d.Channel, Seq: d.Seq, From: d.Src}, by)
	sc.Pays = d.Payer != nil
	_, queued, err := r.ss.SendAs(ctx, to, id, in.String(), sc, true)
	if err != nil {
		r.route.Drop(c)
		r.host.UnnoteInput(id)
		if err := r.st.RemoveInjection(to, id); err != nil {
			r.logf("relay: channel %s: forgetting what %s was not given: %v", d.Channel, to, err)
		}
		return false, err
	}
	keep()
	return queued, nil
}

// thereOf is call c's channel where it is another Iridium's (Remoter.There): what the turn writes
// is said there; "" none.
func (r *Relay) thereOf(c route.Call) string {
	if rm, ok := r.host.(Remoter); ok && c.Ir == "" && rm.There(c.Channel) {
		return c.Channel
	}
	return ""
}

// sayThere says text, words session id's agent wrote in its turn, in channel ch of another
// Iridium (Remoter.SayThere): in the order said, with the rest of its turns' answers, not on the
// notices' own goroutine (it waits for the other Iridium).
func (r *Relay) sayThere(id, ch, text string) {
	if rm, ok := r.host.(Remoter); ok && strings.TrimSpace(text) != "" {
		r.answers.add(id, func() { rm.SayThere(id, ch, text) })
	}
}
