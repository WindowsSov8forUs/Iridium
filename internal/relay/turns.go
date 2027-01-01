package relay

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

// turnBegan: a turn of session's agent began. Its old calls (kept from before this process,
// their input given by then) were for a turn that ended while nobody listened: what this turn
// says is not their answer. Each is closed as one nothing was said for.
func (r *Relay) turnBegan(id, turn string) {
	unlock := r.Chain.lock(id)
	over := r.route.CloseOld(id)
	unlock()
	r.closeCalls(id, over, true)
	r.halts.over(id, turn)
}

// turnEnded: turn of session id's agent ended (also one cut short, its process gone). The calls
// it took are over; the others, still queued or given after (a message steered in as the turn
// ended, which the next turn takes), stay open for the turn that takes them. What it wrote was
// written where it was called as it wrote it (docs/route.md); a call it said nothing for leaves
// a line in its channel.
//
// Background tasks of its own that go on past the turn (a subagent, a command) keep the call it
// took open (route.Router.Ended): the agent begins a turn itself as one ends, and what it writes
// then is its answer too. background: tasks of its agent went on as it ended.
func (r *Relay) turnEnded(id, turn string, background bool) {
	running := r.tasksOf(id)
	// Not while it is being given a message: that call is made once the message is its.
	unlock := r.Chain.lock(id)
	over, wait := r.route.Ended(id, turn, running, background)
	unlock()
	waiting := r.route.Queued(id)
	held := r.showBackground(id) || r.waitingContinuation(id, turn)
	r.closeCalls(id, over, held || wait || len(waiting) > 0)
	if wait {
		r.sweepLater(id)
	}
	// A call that waited for this turn (another channel's, deliverAs): its own turn now, whether
	// this one ended by itself or was stopped. A stop pauses what waits in the queue; it was of
	// this turn, not of the message that waited behind it.
	if len(waiting) > 0 {
		go func() {
			if err := r.ss.Requeue(context.Background(), id, waiting); err != nil {
				r.logf("relay: %s: the calls that waited for its turn: %v", id, err)
			}
		}()
	}
}

// showBackground derives the work channel from the actual outstanding
// calls, including those recovered after restart. An explicit working
// status from an older driver remains valid when it reports no tasks.
func (r *Relay) showBackground(id string) bool {
	for _, c := range slices.Backward(r.route.Open(id)) {
		if c.Held && c.Ir == "" && r.log.In(c.Channel, id) {
			r.host.GoesOn(id, c.Channel)
			return true
		}
	}
	return false
}

// tasksOf are the background tasks of session id's agent that run now.
func (r *Relay) tasksOf(id string) []string {
	st, err := r.ss.State(id)
	if err != nil {
		return nil
	}
	return taskIDs(st.Tasks)
}

func taskIDs(tasks []api.Task) []string {
	out := make([]string, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, t.ID)
	}
	return out
}

// tasksChanged: a session's background tasks changed (session.NoticeTasks). With a call held for
// them, and none of its tasks left, the call is waited out. Not done here: the notice is told on
// the session's own goroutine.
func (r *Relay) tasksChanged(n session.Notice) {
	if n.Kind != session.NoticeTasks || !r.route.Holds(n.Session) {
		return
	}
	id := n.Session
	r.answers.add(id, func() {
		if r.route.Lapsed(id, r.tasksOf(id)) {
			r.sweepLater(id)
		}
	})
}

// sweepLater has session id's held calls looked at once heldGrace is over (sweepHeld), in its
// turn of answers.
func (r *Relay) sweepLater(id string) {
	time.AfterFunc(HeldGrace, func() { r.answers.add(id, func() { r.sweepHeld(id) }) })
}

// sweepHeld closes session id's held calls whose tasks are all over and that no turn of the
// agent's own came for: one stopped, its process gone, one whose end the agent said nothing of.
// With a turn going on, that turn's end settles them (turnEnded).
func (r *Relay) sweepHeld(id string) {
	st, err := r.ss.State(id)
	if err != nil || st.Offline {
		r.deferredSweep.Store(id, true)
		return
	}
	if busy(st.Status) || len(st.Asks) != 0 {
		return
	}
	running := taskIDs(st.Tasks)
	unlock := r.Chain.lock(id)
	over := r.route.Sweep(id, running)
	unlock()
	if len(over) > 0 {
		r.lmu.Lock()
		l, _ := r.ledger.SessionLedger(id)
		r.afterTerminal(id, l.Back)
		r.lmu.Unlock()
	}
	r.closeCalls(id, over, true)
}

// routeOf is the channel what session id's agent writes in turn is written in:
// that of the call the turn answers (route.Router.Of), where its agent is in it still; "" none.
func (r *Relay) routeOf(id, turn string) string {
	c, ok := r.route.Of(id, turn)
	// Another Iridium's call (c.Ir): that Iridium writes its words, in its channel.
	if !ok || c.Ir != "" || !r.log.In(c.Channel, id) {
		return ""
	}
	return c.Channel
}

// stretch is m, words session's agent says in its turn where it was called,
// with the stretch of its record that led to them (channel.Data.From, To): from where it was
// called, or last spoke there, to its record's end now. Its calls there have it spoke.
func (r *Relay) stretch(m channel.Message, turn string) channel.Message {
	id, ok := r.sessionOf(m.Author)
	if !ok || m.Kind != channel.KindSaid || m.D.Sent {
		return m
	}
	to := r.endOf(id)
	from := r.route.Spoke(id, turn, m.Channel, to)
	if got, ok := r.log.Revise(m.Channel, m.Seq, nil, func(d *channel.Data) { d.From, d.To = from, to }); ok {
		return got
	}
	return m
}

// closeCalls closes calls over of session id, whose turn ended (turnEnded): each it said nothing
// for is told in its channel; one whose turn was stopped (by a person, another agent) as stopped,
// not as said nothing. When RequireTurnMark is set, a completed reply to a person that did not
// explicitly mark the channel status (need="" or need="...") is sent back once to mark it.
func (r *Relay) closeCalls(id string, over []route.Call, busyAfter bool) {
	done := map[string]bool{}
	// The marks of the turn that took them (a call kept from before has none).
	turn := ""
	for _, c := range over {
		if c.Turn != "" {
			turn = c.Turn
			break
		}
	}
	marked, passed, usedTool := r.takeTurnMarks(id, turn)
	// Stopped by someone: said so, by whom, not as a silence (kumo, 2026-11-28).
	var by any
	stopped := false
	if len(over) > 0 {
		by, stopped = r.stoppedBy.LoadAndDelete(id)
	}
	qMark := r.halts.quotaOf(id, turn)
	okChs := map[string]int64{}
	recordOK := func(ch string, seq int64) {
		if prev, ok := okChs[ch]; !ok || seq > prev {
			okChs[ch] = seq
		}
	}
	var nudge *route.Call
	for i := range over {
		c := over[i]
		if c.Ir != "" || !r.log.In(c.Channel, id) {
			continue
		}
		if c.Spoke {
			_ = r.takeMarkAwaiting(id, c.Channel)
			rawErr := r.halts.why(id)
			spokenErr := rawErr != "" && r.halts.spokenErr(id)
			why := ""
			if qMark.hit && qMark.limit {
				why = session.QuotaStopReason(qMark.grace)
			} else if rawErr != "" {
				if qMark.hit {
					why = "额度用完"
				} else {
					why = errorWords(r.host.Mask(rawErr))
				}
			}
			if !stopped && why == "" && !qMark.hit {
				recordOK(c.Channel, c.Seq)
				if nudge == nil && !busyAfter && r.RequireTurnMark && usedTool && !c.React && c.Seq > 0 && !marked[c.Channel] && !passed[c.Channel] {
					if m, ok := r.log.Get(c.Channel, c.Seq); ok && m.Kind == channel.KindUser {
						if r.turnError(id) == "" && !r.otherAgentWorking(c.Channel, id) {
							cc := c
							nudge = &cc
						}
					}
				}
			}
			if stopped || why == "" || spokenErr || done[c.Channel] {
				continue
			}
			done[c.Channel] = true
			nick := r.log.ShownIn(c.Channel, id)
			ev := channel.Event{Type: "silent", Member: r.agentID(id), Nick: nick, Seq: c.Seq, Reason: why}
			words := silentWords(why, qMark, c.Seq, &ev)
			r.out.Happened(c.Channel, satori.User{}, "@"+nick+" "+words, "", &ev)
			continue
		}
		if done[c.Channel] {
			continue
		}
		done[c.Channel] = true
		wasAwaiting := r.takeMarkAwaiting(id, c.Channel)
		nick := r.log.ShownIn(c.Channel, id)
		// Its turn ended in an error (no balance left, a key refused): the channel is told why
		// (kumo, 2026-11-15: not a bare 无回复), as its agent told it, or its record has it.
		why, words := cmp.Or(errorWords(r.host.Mask(r.halts.why(id))), r.turnError(id)), ""
		if qMark.hit {
			if qMark.limit {
				why = session.QuotaStopReason(qMark.grace)
			} else {
				why = "额度用完"
			}
		}
		// Asked for its status tag, or told a command ended, and answered with the tag alone.
		if !stopped && why == "" && wasAwaiting && marked[c.Channel] {
			if !qMark.hit {
				recordOK(c.Channel, c.Seq)
			}
			continue
		}
		// Called by another agent and nothing to say: nothing is told either (kumo, 2026-11-16);
		// only one a person called, one stopped, or one whose turn failed, leaves its line.
		if !stopped && why == "" && (c.React || r.agentSaid(c.Channel, c.Seq)) {
			continue
		}
		ev := channel.Event{Type: "silent", Member: r.agentID(id), Nick: nick, Seq: c.Seq, Reason: why}
		var stopper satori.User
		switch {
		case stopped:
			stopper, _ = by.(satori.User)
			ev.Reason = "stopped"
			words = fmt.Sprintf("已被 %s 停止（#%d）", stopper.Name, c.Seq)
		case why != "":
			words = silentWords(why, qMark, c.Seq, &ev)
		default:
			words = fmt.Sprintf("无回复（#%d）", c.Seq)
		}
		r.out.Happened(c.Channel, stopper, "@"+nick+" "+words, "", &ev)
		// Started by another agent for this channel: that one is told too, unless it stopped it.
		if sp := r.host.Spawned(id); sp != nil && sp.By != "" && sp.By != id && slices.Contains(r.log.Agents(c.Channel), sp.By) && !(stopped && stopper.ID == r.agentID(sp.By)) {
			r.tellSilent(sp.By, id, nick, c)
		}
	}
	r.clearQuotaBacks(id, turn, okChs)
	if nudge != nil && r.tryStartMarkNudge(id, nudge.Channel, nudge.Seq) {
		chName := cmp.Or(r.host.ChannelName(nudge.Channel), nudge.Channel)
		ev := assemble.MarkRequired(nudge.Channel, chName)
		c := *nudge
		go r.goOn(id, c.Channel, c.Seq, c.Input, ev)
	}
}

func (r *Relay) otherAgentWorking(ch, me string) bool {
	for _, a := range r.log.Agents(ch) {
		if a != me && r.workNow(a) == ch {
			return true
		}
	}
	return false
}

// tellSilent tells session by, which started session id for c's channel, that id said nothing
// there for c: an event, in Iridium's words (Tell).
func (r *Relay) tellSilent(by, id, nick string, c route.Call) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := r.Tell(ctx, by, assemble.Silent(nick, cmp.Or(r.host.ChannelName(c.Channel), c.Channel), c.Seq)); err != nil {
		r.logf("relay: channel %s: telling %s that %s said nothing: %v", c.Channel, by, id, err)
	}
}

// Tell gives session to's agent Iridium's words with events evs (docs/inputs.md, timing 5): what
// else its ledger says it lacks, then the events. A session another Iridium runs is given the
// events alone; that one adds its own.
func (r *Relay) Tell(ctx context.Context, to string, evs ...string) error {
	return r.tell(ctx, to, nil, "", evs...)
}

// tell is Tell; with c, the call of a channel's message its turn goes on with (goOn): made as it
// is given, under the same lock, so that the turn that takes it answers there, and sent as from
// who sent input after, the one that call goes on after (callerOf).
func (r *Relay) tell(ctx context.Context, to string, c *route.Call, after string, evs ...string) error {
	defer r.Chain.lock(to)()
	turn := ""
	if c != nil {
		if prev, ok := r.st.InputCall(to, after); ok {
			turn, after = prev.Turn, r.firstInput(prev)
		}
	}
	return r.tellLocked(ctx, to, c, after, turn, "", true, false, evs...)
}

func (r *Relay) tellLocked(ctx context.Context, to string, c *route.Call, after, turn, forcedPayer string, steer, continuation bool, evs ...string) error {
	// Going on with c: a turn of its channel; else the turn it is at, if any.
	work := workAt{Channel: r.workNow(to)}
	if c != nil {
		work = workAt{Channel: c.Channel, New: true}
	}
	h := r.home(to)
	w, keep := h.words(to, false, work, evs)
	if w.Empty() {
		return nil
	}
	id := session.NewInputID()
	if c != nil && c.Input != "" {
		id = c.Input
	}
	from := session.FromTag(FromIridium)
	if c == nil {
		p := r.payerOf(to, nil) // no channel's words: its opener's, else Iridium's own
		from = r.host.CallBy(from, &p)
	}
	var undoCall route.Call
	var createdOrigin bool
	if c != nil {
		c.Session, c.Input, c.Line = to, id, r.endOf(to)
		made, createdCall, err := r.route.AddOrKeep(*c)
		if err != nil {
			return fmt.Errorf("keeping the call of %s: %w", to, err)
		}
		if createdCall {
			undoCall = made
		}
		origin, hasOrigin := r.host.OriginOfInput(to, after, turn)
		if !hasOrigin && forcedPayer != "" {
			origin, hasOrigin = r.host.Person(forcedPayer)
		}
		if !hasOrigin && c.Seq > 0 && after == "" && turn == "" {
			if m, ok := r.log.Get(c.Channel, c.Seq); ok {
				origin, hasOrigin = r.host.Person(m.Author)
			}
		}
		var origPtr *gate.Identity
		if hasOrigin {
			origPtr = &origin
			createdOrigin = r.host.NoteInput(to, id, origin)
		}
		from = r.callerOf(to, *c, after, origPtr)
		if forcedPayer != "" && (!hasOrigin || from.Who == "") {
			from.Who = forcedPayer
		}
	}
	from.Continuation = continuation
	in, text := h.give(w, session.CallTell, &from)
	addedInj := false
	if rec, err := json.Marshal(in.Record()); err == nil {
		if _, had := r.st.InjectionOf(to, id); !had {
			if err := r.st.AddInjection(store.Injection{Session: to, Input: id, Record: string(rec)}); err != nil {
				r.logf("relay: keeping what %s was told: %v", to, err)
			} else {
				addedInj = true
			}
		}
	}
	if _, _, err := r.ss.SendAs(ctx, to, id, text.String(), from, steer); err != nil {
		if errors.Is(err, sessions.ErrUnanswered) {
			var ch string
			var seq int64
			if c != nil {
				ch, seq = c.Channel, c.Seq
			}
			r.noteUnanswered(unansweredSend{session: to, input: id, channel: ch, seq: seq, err: err})
			return err
		}
		r.UndoSend(Sent{Session: to, Input: id, Call: undoCall, Origin: createdOrigin, Injection: addedInj}, err)
		return err
	}
	keep()
	return nil
}

// agentSaid: message seq of channel ch is an agent's words.
func (r *Relay) agentSaid(ch string, seq int64) bool {
	m, ok := r.log.Get(ch, seq)
	if !ok {
		return false
	}
	return ident.IsAgent(m.Author)
}

// turnError is why session id's last turn ended in an error, in a few words: its process ended
// badly (its state's error), or the turn's last block is the API's error. "" for none.
func (r *Relay) turnError(id string) string {
	if st, err := r.ss.State(id); err == nil && st.Status == api.StatusError && st.Error != "" {
		return errorWords(r.host.Mask(st.Error))
	}
	p, err := r.ss.Messages(id, -1, -1, api.RecordView{})
	if err != nil {
		return ""
	}
	for i := len(p.Blocks) - 1; i >= 0; i-- {
		b := p.Blocks[i]
		switch {
		case b.Kind == api.BlockKindSystem && b.Event == api.SystemEventAPIError:
			return errorWords(r.host.Mask(b.Text))
		case b.Kind == api.BlockKindUser, b.Kind == api.BlockKindAssistant && strings.TrimSpace(b.Text) != "":
			return ""
		}
	}
	return ""
}

// shortFirstLine mirrors session.failedWords: first non-empty line, capped at 500 runes.
func shortFirstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if r := []rune(l); len(r) > 500 {
				l = string(r[:500]) + "…"
			}
			return l
		}
	}
	return ""
}

func (r *Relay) matchesSpoken(failed, spoken string) bool {
	if failed == "" || spoken == "" {
		return false
	}
	f := shortFirstLine(failed)
	fm := shortFirstLine(r.host.Mask(failed))
	s := shortFirstLine(spoken)
	sm := shortFirstLine(r.host.Mask(spoken))
	return (f != "" && (f == s || f == sm)) || (fm != "" && (fm == s || fm == sm))
}

func silentWords(why string, q quotaMark, seq int64, ev *channel.Event) string {
	if q.hit && q.limit && (why == "quota_grace" || why == "quota_limit") {
		ev.Reason = why
		if !q.grace {
			ev.Tier = q.tier
			ev.Limit = q.cap
		}
		label := session.FormatQuotaStopText(q.grace, q.tier, q.cap)
		if q.resets > 0 {
			ev.Resets = q.resets
			return fmt.Sprintf("%s，%s 恢复（#%d）", label, formatResetTime(q.resets, time.Now()), seq)
		}
		return fmt.Sprintf("%s（#%d）", label, seq)
	}
	if why == "额度用完" {
		if q.resets > 0 {
			ev.Resets = q.resets
			return fmt.Sprintf("%s，%s 恢复（#%d）", why, formatResetTime(q.resets, time.Now()), seq)
		}
		return fmt.Sprintf("%s（#%d）", why, seq)
	}
	return fmt.Sprintf("出错：%s（#%d）", why, seq)
}

func formatResetTime(ms int64, now time.Time) string {
	t := time.UnixMilli(ms).In(now.Location())
	_, offset := t.Zone()
	zone := "UTC"
	if offset != 0 {
		sign := "+"
		if offset < 0 {
			sign = "-"
			offset = -offset
		}
		h, m := offset/3600, (offset%3600)/60
		if m != 0 {
			zone = fmt.Sprintf("UTC%s%d:%02d", sign, h, m)
		} else {
			zone = fmt.Sprintf("UTC%s%d", sign, h)
		}
	}
	if t.Year() == now.Year() && t.Month() == now.Month() && t.Day() == now.Day() {
		return fmt.Sprintf("%s %s", t.Format("15:04"), zone)
	}
	return fmt.Sprintf("%s %s", t.Format("01-02 15:04"), zone)
}

// hasHTTPCode reports whether code appears as a standalone status code token, not embedded in a
// longer number, decimal, timestamp, UUID segment, #seq reference, path, amount, percentage, or host:port.
func hasHTTPCode(low, code string) bool {
	isWord := func(b byte) bool {
		return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || b == '_' || b == '-'
	}
	isDigit := func(b byte) bool { return b >= '0' && b <= '9' }
	for off := 0; off < len(low); {
		i := strings.Index(low[off:], code)
		if i < 0 {
			return false
		}
		start := off + i
		end := start + len(code)
		okBefore := true
		if start > 0 {
			prev := low[start-1]
			switch {
			case isWord(prev), prev == '#', prev == '/', prev == '$':
				okBefore = false
			case prev == '.', prev == ',':
				okBefore = !(start >= 2 && isDigit(low[start-2]))
			case prev == ':':
				if start >= 2 && isDigit(low[start-2]) {
					okBefore = false
				}
			}
		}
		okAfter := true
		if end < len(low) {
			next := low[end]
			switch {
			case isWord(next), next == '/', next == '%':
				okAfter = false
			case next == '.', next == ',':
				okAfter = !(end+1 < len(low) && isDigit(low[end+1]))
			}
		}
		if okBefore && okAfter {
			return true
		}
		off = start + 1
	}
	return false
}

// errorWords is an error said short: the usual ones by name (an API's 402, 401, 429), else its
// first line, at most 80 characters.
func errorWords(text string) string {
	low := strings.ToLower(text)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(low, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("usage_limit_reached", "usage limit", "usage_limit_exceeded"):
		return "额度用完"
	case hasHTTPCode(low, "402") || has("insufficient balance", "insufficient_quota", "余额不足", "credit balance"):
		return "余额不足"
	case hasHTTPCode(low, "401") || has("unauthorized", "invalid api key", "authentication", "invalid_api_key"):
		return "认证失败"
	case hasHTTPCode(low, "429") || has("rate limit", "too many requests", "rate_limit"):
		return "请求太频繁"
	}
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if r := []rune(line); len(r) > 80 {
		line = string(r[:80]) + "…"
	}
	return line
}

// answers is, for each agent, what is done of its turns in order: its turn's start and end
// closing calls (Notice), a missed reply said (missed), one at a time.
type answers struct {
	mu     sync.Mutex
	of     map[string][]func()
	closed bool
	wg     sync.WaitGroup
}

// close drops what waits and waits a little for what is being done (Relay.Close).
func (a *answers) close() {
	a.mu.Lock()
	a.closed = true
	for k := range a.of {
		a.of[k] = a.of[k][:min(1, len(a.of[k]))] // the one being done, if any
	}
	a.mu.Unlock()
	done := make(chan struct{})
	go func() { a.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

// Answering: what is done of session's turns is not all done yet.
func (r *Relay) Answering(session string) bool {
	r.answers.mu.Lock()
	defer r.answers.mu.Unlock()
	return len(r.answers.of[session]) > 0
}

// add queues do for session's agent; the first queued starts the one that does them.
func (a *answers) add(session string, do func()) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	if a.of == nil {
		a.of = map[string][]func(){}
	}
	a.of[session] = append(a.of[session], do)
	first := len(a.of[session]) == 1
	if first {
		a.wg.Add(1)
	}
	a.mu.Unlock()
	if first {
		go a.run(session)
	}
}

// run does what is queued for session's agent, in order, until none is left. The queue is gone
// as the last is done, under the same lock: an add that finds none starts the next run, and is
// never taken by this one too (it let go of an emptied queue before it left once; the add between
// started a second run, both did the same one, and the second sliced an empty queue: a panic).
func (a *answers) run(session string) {
	defer a.wg.Done()
	for {
		a.mu.Lock()
		do := a.of[session][0]
		a.mu.Unlock()
		do()
		a.mu.Lock()
		rest := a.of[session][1:]
		if len(rest) == 0 {
			delete(a.of, session)
			a.mu.Unlock()
			return
		}
		a.of[session] = rest
		a.mu.Unlock()
	}
}

type quotaMark struct {
	hit    bool
	limit  bool
	grace  bool
	tier   string
	cap    *int
	turn   string
	resets int64 // ms; 0 unknown
}

// halts are why each session's last turn failed, as its agent told it (session.Notice.Failed:
// every agent but Claude, whose record has it): kept till its next turn begins. (Who stopped a
// turn is stoppedBy.)
type halts struct {
	mu sync.Mutex
	// failed: session: why its turn failed, as its agent told it.
	failed map[string]string
	// spoken: session: whether failed's first line was already written as the turn's final reply.
	spoken map[string]bool
	// quota: session: whether this turn reported quota exhaustion and its reset time.
	quota map[string]quotaMark
}

func (h *halts) quotaHit(id, turn string, resets int64, limit, grace bool, tier string, capPct *int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if resets < 0 {
		delete(h.quota, id)
		return
	}
	if h.quota == nil {
		h.quota = map[string]quotaMark{}
	}
	var capCopy *int
	if capPct != nil {
		v := *capPct
		capCopy = &v
	}
	h.quota[id] = quotaMark{hit: true, limit: limit, grace: grace, tier: tier, cap: capCopy, turn: turn, resets: resets}
}

func (h *halts) quotaOf(id, turn string) quotaMark {
	h.mu.Lock()
	defer h.mu.Unlock()
	q, ok := h.quota[id]
	if !ok || !q.hit {
		return quotaMark{}
	}
	if q.turn != "" && turn != "" && q.turn != turn {
		return quotaMark{}
	}
	return q
}

// fail: session id's turn just over failed, why ("" it did not); spoken: whether that failure was already sent as its reply.
func (h *halts) fail(id, why string, spoken bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if why == "" {
		delete(h.failed, id)
		delete(h.spoken, id)
		return
	}
	if h.failed == nil {
		h.failed = map[string]string{}
	}
	if h.spoken == nil {
		h.spoken = map[string]bool{}
	}
	h.failed[id] = why
	h.spoken[id] = spoken
}

// why is why session id's last turn failed, as its agent told it; "" it did not, or it is not told.
func (h *halts) why(id string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.failed[id]
}

func (h *halts) spokenErr(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.spoken[id]
}

// over: session id's next turn began.
func (h *halts) over(id, turn string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.failed, id)
	delete(h.spoken, id)
	if q, ok := h.quota[id]; ok && (turn == "" || q.turn != turn) {
		delete(h.quota, id)
	}
}

// A turn that ended while no daemon listened (kumo, 2026-11-25: an update as an agent wrote its
// last words): the output it was read from is replayed into the record with no notice, so its
// end closed no call and its last words were written nowhere. The agent had answered; the
// channel it was called in never had it.
//
// Each session that still has a call from before this process (route.Router.Olds) is settled as
// soon as its record is read to now (session.NoticeCaught; one read so already, at once): at rest,
// the last thing its record has it say since it was called is said there as its reply, unless the
// channel has those words of it already, and the call closed.

// Missed settles the sessions with a call kept from before this process (SettleMissed), as the
// daemon starts; ctx is the daemon's.
func (r *Relay) Missed(ctx context.Context) {
	r.SettleMissed()
	r.WaitBacks()
}

// caught: session n.Session's record is read to now (session.NoticeCaught): settled, if a call
// from before this process waits on it (SettleMissed). Not here: the notice is told on the
// session's own goroutine.
func (r *Relay) caught(n session.Notice) {
	if n.Kind != session.NoticeCaught {
		return
	}
	if _, waits := r.startup.Load(n.Session); !waits {
		return
	}
	id := n.Session
	r.answers.add(id, func() {
		if st, err := r.ss.State(id); err == nil {
			r.ObserveState(*st)
		}
	})
}

// ObserveState: session st.ID is as st says (its record read to now: caught, SettleMissed; for one
// another Iridium runs, each state it says). At rest with tasks running, its latest call kept from before this process is
// held for them (route.Router.HoldOld), as its turn's end, missed, would have held it; its last
// words of that turn, the record up to st.End, are said there. So before the turn that reports
// a task begins. Settled as SettleMissed does at the first state it is online in since that
// looked at it. Reading the record goes on the answers queue: a link's reader stays free.
//
// For a session of this one's, no sooner than its record is read to now (caught): a turn's end
// the replay reads tells nothing (a replayed end releases nothing), and no tasks notice follows a
// turn's end, so one that ended its turn with tasks running is at rest with them only once read.
func (r *Relay) ObserveState(st api.SessionState) {
	if st.Offline {
		return
	}
	id := st.ID
	if _, pending := r.deferredSweep.LoadAndDelete(id); pending {
		r.sweepLater(id)
	}
	_, settle := r.startup.LoadAndDelete(id)
	running := taskIDs(st.Tasks)
	if settle {
		r.route.SeedTasks(id, running)
	}
	// At work still, or waiting on an ask it raised: its turn goes on, its end closes the call.
	if len(st.Asks) != 0 || busy(st.Status) {
		return
	}
	r.reconcileUnanswered(st)
	var held route.Call
	if st.Status == api.StatusIdle {
		held, _ = r.route.HoldOld(id, running)
	}
	if !settle && held.ID == 0 {
		return
	}
	r.route.Stale(id, running)
	r.showBackground(id)
	end := int64(-1)
	if st.Status == api.StatusIdle && st.End > 0 {
		end = st.End
	}
	if held.ID != 0 {
		// Its turn's last words are the held call's alone: the other old calls close.
		over := r.route.CloseOld(id)
		r.answers.add(id, func() {
			r.recoverReply(held, end)
			r.closeCalls(id, over, true)
		})
	}
	if r.route.Lapsed(id, running) {
		r.sweepLater(id)
	}
	if r.route.HasOld(id) {
		r.answers.add(id, func() { r.missed(id, end) })
	}
}

// SettleMissed marks each session with a call kept from before this process to be settled
// (ObserveState) at the first state it is whole and online in: its record read to now, at once if
// so already (sessions.Sessions.InTurn known), else at its NoticeCaught; one another Iridium runs,
// at the first state it says.
func (r *Relay) SettleMissed() {
	for _, id := range r.route.Olds() {
		r.startup.Store(id, true)
		if _, read := r.ss.InTurn(id); !read {
			continue
		}
		if st, err := r.ss.State(id); err == nil {
			r.ObserveState(*st)
		}
	}
}

// missed says session id's missed reply where it was called, and closes its old calls; in its
// turn of answers.
func (r *Relay) missed(id string, end int64) {
	unlock := r.Chain.lock(id)
	c, ok := r.route.Missed(id)
	unlock()
	resume := false
	if ok && c.Ir == "" && r.log.In(c.Channel, id) {
		resume = !r.recoverReply(c, end) && r.cutShort(id, c)
	}
	r.answers.add(id, func() {
		unlock := r.Chain.lock(id)
		if resume {
			r.lmu.Lock()
			l := r.continuationLedger(id)
			saved := r.enqueueBack(id, l, c, 0, true)
			r.lmu.Unlock()
			if !saved {
				unlock()
				return
			}
		}
		over := r.route.CloseOld(id)
		unlock()
		if resume {
			over = slices.DeleteFunc(over, func(o route.Call) bool { return o.Channel == c.Channel })
		}
		r.closeCalls(id, over, true)
	})
}

// recoverReply publishes at most one missing reply. end is the record boundary from the
// idle snapshot, or -1 when settling an ended call at the current record end.
func (r *Relay) recoverReply(c route.Call, end int64) bool {
	if c.Ir != "" || !r.log.In(c.Channel, c.Session) {
		return false
	}
	text, to, ok := r.lastSaid(c.Session, c.Line, end)
	if !ok {
		return false
	}
	clean, status := satori.ExtractStatus(r.host.Embed(c.Session, text))
	buttons := replyButtons(status.Buttons)
	// Check before applying a handoff: recovering it twice must not wake its target twice.
	if r.saidThere(c, clean, status, buttons) {
		if c.Turn != "" && status.Has && !status.Working && status.Need == "" && len(status.Waits) == 0 {
			r.CancelContinuations(c.Session, c.Turn)
		}
		if c.Held {
			r.route.Recovered(c, to)
		}
		return true
	}
	var waitNote *channel.WaitNote
	if status.Has {
		waitNote = r.applyStatus(c.Channel, c.Session, c.Turn, c.Seq, clean, status, strings.TrimSpace(clean) == "" && len(buttons) == 0)
	}
	r.requestSecrets(c.Session, c.Turn, c.Channel, status)
	if strings.TrimSpace(clean) == "" && waitNote == nil && len(buttons) == 0 {
		if c.Held {
			r.route.Recovered(c, to)
		}
		return true
	}
	r.logf("relay: channel %s: %s's reply to #%d, written while nobody listened, said now", c.Channel, c.Session, c.Seq)
	from := &c.Line
	if !c.Held {
		from = r.route.Spoke(c.Session, "", c.Channel, to)
	}
	if m, ok := r.out.Said(c.Channel, c.Session, clean, "", channel.Data{Final: true, From: from, To: to, Wait: waitNote, Buttons: buttons}); ok {
		if c.Held {
			r.route.Recovered(c, to)
		}
		r.routeSaid(m)
		r.passOn(m, c.Session)
	}
	return true
}

// lastSaid is the last words session's agent wrote in its record from line from on, whole, and
// how far the record goes now; with end (not -1), before line end, and end.
func (r *Relay) lastSaid(session string, from, end int64) (text string, to int64, ok bool) {
	off := from
	for end < 0 || off < end {
		p, err := r.ss.Messages(session, -1, off, api.RecordView{})
		if err != nil {
			return "", 0, false
		}
		for _, b := range p.Blocks {
			if b.Kind != api.BlockKindAssistant || strings.TrimSpace(b.Text) == "" {
				continue
			}
			if end >= 0 && p.End > end {
				line, _, _ := strings.Cut(b.At, ".")
				at, err := strconv.ParseInt(line, 10, 64)
				if err != nil || at >= end {
					continue
				}
			}
			text, ok = b.Text, true
			if b.Length > len([]rune(b.Text)) {
				if full, err := r.ss.Full(session, b.At); err == nil {
					text = full
				}
			}
		}
		to = max(to, p.End)
		if end >= 0 && to >= end {
			return text, end, ok
		}
		if p.End <= off || len(p.Blocks) == 0 {
			return text, to, ok
		}
		off = p.End
	}
	return text, end, ok
}

// Match only replies to this call, including a reply made entirely of controls.
func (r *Relay) saidThere(c route.Call, text string, status satori.TurnStatus, buttons []channel.Button) bool {
	rows, err := r.log.List(c.Channel, 0, -1, 30)
	if err != nil {
		return true // not known: not said twice
	}
	me := r.agentID(c.Session)
	for _, m := range rows {
		if m.Seq <= c.Seq || m.Gone || m.Kind != channel.KindSaid || m.Author != me || m.D.Sent || m.D.Writing {
			continue
		}
		if m.Text != text && !channel.Same(m.Text, text) {
			continue
		}
		if !slices.Equal(m.D.Buttons, buttons) {
			continue
		}
		if w := m.D.Wait; w != nil {
			if w.Text != status.Need || w.Working != status.Working {
				continue
			}
		} else if status.Need != "" || status.Working {
			continue
		}
		return true
	}
	return false
}
