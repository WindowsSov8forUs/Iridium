package relay

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/ctx/ledger"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Timing 5 (docs/inputs.md "五个时机"): Iridium's events that wake an agent to go on with the
// work it was cut short at, in the channel it was called in: its quota back, Iridium restarted
// while it worked. Each is Iridium's words (tell), with a call of the message it was at, so that
// what it says goes there as for any call.

// QuotaMargin is how long after its quota comes back an agent is told so.
var QuotaMargin = time.Minute

// backs are the timers of the sessions waiting for their quota (ledger.Session.Back).
type backs struct {
	mu     sync.Mutex
	of     map[string]*time.Timer
	closed bool
}

// goOn wakes session id's agent with event ev to go on with its work for message seq of channel
// ch, which input after gave it: a call of that message, given Iridium's words as from who sent
// that input.
func (r *Relay) goOn(id, ch string, seq int64, after, ev string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := r.tell(ctx, id, &route.Call{Channel: ch, Seq: seq}, after, ev); err != nil {
		r.logf("relay: channel %s: waking %s to go on: %v", ch, id, err)
	}
}

// quotaNotice: session n.Session's agent, one this Iridium runs (ownHome), was refused for its
// quota till n.Resets, or (-1) let go on. Refused in a turn of a call here, the call is kept in
// its ledger and it is woken to go on there once the quota is back (QuotaMargin after); let go
// on, nothing waits. One another Iridium runs waits there.
func (r *Relay) quotaNotice(n session.Notice) {
	id := n.Session
	r.lmu.Lock()
	defer r.lmu.Unlock()
	l, had := r.ledger.SessionLedger(id)
	if n.Resets < 0 {
		if had && l.Back != nil {
			l.Back = nil
			r.putLedger(id, l)
		}
		r.backs.stop(id)
		return
	}
	if n.Resets == 0 {
		return // when it comes back is not said: not waited for
	}
	c, ok := r.route.Of(id, n.Turn, nil)
	if !ok || c.Ir != "" || !r.log.In(c.Channel, id) {
		return
	}
	if !had {
		f, ok := r.facts.Session(id)
		if !ok {
			return
		}
		l = snapshot(f, ledger.Session{
			BaseSystem:  assemble.SystemHash(f.Self),
			BasePersona: assemble.Hash(f.Self.Persona),
			ToldUpdate:  assemble.UpdateHash(f.Self),
		})
	}
	l.Back = &ledger.Back{Channel: c.Channel, Seq: c.Seq, Input: c.Input, At: n.Resets}
	r.putLedger(id, l)
	r.waitBack(id, n.Resets)
}

// WaitBacks has each session whose ledger waits for its quota woken once it is back (at start).
func (r *Relay) WaitBacks() {
	for _, id := range r.ledger.Backs() {
		if l, ok := r.ledger.SessionLedger(id); ok && l.Back != nil {
			r.waitBack(id, l.Back.At)
		}
	}
}

// waitBack has session id woken at at (ms), QuotaMargin after.
func (r *Relay) waitBack(id string, at int64) {
	b := &r.backs
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	if t := b.of[id]; t != nil {
		t.Stop()
	}
	if b.of == nil {
		b.of = map[string]*time.Timer{}
	}
	b.of[id] = time.AfterFunc(time.Until(time.UnixMilli(at))+QuotaMargin, func() { r.quotaBack(id) })
}

func (b *backs) stop(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t := b.of[id]; t != nil {
		t.Stop()
		delete(b.of, id)
	}
}

func (b *backs) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for _, t := range b.of {
		t.Stop()
	}
	b.of = nil
}

// backAgain: how soon a session still in the turn its quota refused is asked again.
const backAgain = 2 * time.Second

// quotaBack: session id's quota is back. At rest, still in the channel, it is woken to go on
// there; at work again (called meanwhile), or gone from there, it is not.
func (r *Relay) quotaBack(id string) {
	r.backs.mu.Lock()
	delete(r.backs.of, id)
	r.backs.mu.Unlock()
	l, ok := r.ledger.SessionLedger(id)
	if !ok || l.Back == nil {
		return
	}
	b := *l.Back
	st, err := r.ss.State(id)
	// Still at work in the very turn refused (its quota told before that turn's end, the margin
	// short): asked again a little later, not taken for a call meanwhile.
	if err == nil && busy(st.Status) && len(st.Asks) == 0 {
		if ins, _ := r.st.Injections(id, 1); len(ins) > 0 && ins[0].Input == b.Input {
			r.waitBack(id, time.Now().Add(backAgain-QuotaMargin).UnixMilli())
			return
		}
	}
	r.lmu.Lock()
	if cur, ok := r.ledger.SessionLedger(id); ok {
		cur.Back = nil
		r.putLedger(id, cur)
	}
	r.lmu.Unlock()
	if err != nil || busy(st.Status) || len(st.Asks) > 0 || !r.log.In(b.Channel, id) {
		return
	}
	r.goOn(id, b.Channel, b.Seq, b.Input, assemble.QuotaBack(cmp.Or(r.host.ChannelName(b.Channel), b.Channel)))
}

// busy: an agent of status s is at work (or one needs it): no wake-up of Iridium's goes in.
func busy(s api.Status) bool {
	return slices.Contains([]api.Status{api.StatusRunning, api.StatusCompacting, api.StatusStarting, api.StatusWaiting}, s)
}

// cutShort: the turn of session id that took call c was cut short by Iridium's restart: its
// process is gone, and its record since c has neither its words nor an end of its own (a stop, an
// API's error).
func (r *Relay) cutShort(id string, c route.Call) bool {
	st, err := r.ss.State(id)
	if err != nil || st.Live || busy(st.Status) || st.Status == api.StatusError {
		return false
	}
	p, err := r.ss.Messages(id, -1, c.Line, api.RecordView{})
	if err != nil {
		return false
	}
	for i := len(p.Blocks) - 1; i >= 0; i-- {
		b := p.Blocks[i]
		switch {
		case b.Kind == api.BlockKindSystem && (b.Event == api.SystemEventInterrupted || b.Event == api.SystemEventAPIError):
			return false
		case b.Kind == api.BlockKindSystem:
			continue
		}
		return true
	}
	return true
}

// callerOf is call c's sender as session id's agent is woken to go on with it: who sent input
// after (the input of the call it was cut short at), else the last input given to it, so that
// the turn is theirs (its usage counted to them; docs/inputs.md, timing 5); Iridium only where
// neither is known, or Iridium sent it: then counted as the turn it goes on with was (its
// payer), else to its opener, else Iridium's own (payerOf). Who, Name: theirs too (Host.CallBy), for
// another Iridium that runs it.
func (r *Relay) callerOf(id string, c route.Call, after string, origin *gate.Identity) session.Call {
	call := session.Call{Channel: c.Channel, Seq: c.Seq, From: FromIridium}
	terminal, login, tag, ok := "", "", "", false
	if after != "" {
		terminal, login, tag, ok = r.st.Source(after)
	}
	if !ok {
		terminal, login, tag, ok = r.st.LastSource(id)
	}
	if !ok || iridiums(terminal) {
		if origin != nil {
			return r.host.CallBy(call, origin)
		}
		if p := r.st.Payer(after); after != "" && p != "" {
			call.Who = p
			return call
		}
		p := r.payerOf(id, nil)
		return r.host.CallBy(call, &p)
	}
	if tag == terminal {
		tag = "" // none of its own (store.Source gives the terminal in its place)
	}
	call.From = session.FromLogin(terminal, login, tag)
	return r.host.CallBy(call, &gate.Identity{App: terminal, Login: login})
}

func (r *Relay) putLedger(id string, l ledger.Session) {
	if err := r.ledger.PutSessionLedger(id, l); err != nil {
		r.logf("relay: keeping the ledger of %s: %v", id, err)
	}
}
