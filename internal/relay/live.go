package relay

import (
	"context"
	"crypto/sha256"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

// Messages as they are written (docs/satori.md "边写边发与工作行"): what an agent says in a turn a channel's
// message woke is a message of that channel (docs/route.md: routeOf says which) from the moment it
// begins to write it (message-created, _data.writing), changed as it grows (message-updated, the
// whole of it each time) and once more when it is whole. What it does after is that message's
// work (<iridium:work>), changed with each call; an agent that calls a tool before it said
// anything in its turn has a message of no words that carries it. A turn no call woke writes in
// no channel: it is its record's alone. These go to the connections that asked for them
// (Identify.Live); the others are told each message once, whole, as before.

// noticeWritten: the relay's own, to itself: what an agent wrote since it was last told is
// told now (the pieces come faster than they are worth telling).
const noticeWritten session.NoticeKind = "relay:written"

// writeEvery is how often at most a message being written is told again.
const writeEvery = 120 * time.Millisecond

// thinkEvery: what an agent thinks is told at most this often (each time its message's work is
// written down).
const thinkEvery = time.Second

// noticeThought: the relay's own, to itself: what an agent thought since it was last told is
// told now.
const noticeThought session.NoticeKind = "relay:thought"

// noticeSaid: the relay's own, to itself: what an agent said has been whole for goesOnAfter.
const noticeSaid session.NoticeKind = "relay:said"

// goesOnAfter: a turn still going this long after its agent's last words is at work again, though
// nothing is told of it yet (a long call is told only once it is written whole).
const goesOnAfter = time.Second

// thoughtMax: how much of what an agent thinks is told, in runes.
const thoughtMax = 160

// saying is what an agent is at in its turn.
type saying struct {
	// turn: the turn it is of (session.Notice.Turn); ch: the channel its words are written in
	// (routeOf), "" not known yet or none.
	turn, ch string
	// seq: the message being written, 0 none; text, what there is of it; told, when it was
	// last told; due, a noticeWritten is on its way.
	seq  int64
	text strings.Builder
	told time.Time
	due  bool
	// carrier: the message of this turn that carries the work now (the last it said, or one of
	// no words), 0 none yet.
	carrier int64
	resumed int64 // carrier whose steps may have continued during a restart
	// last: the words of the last message it said in this turn; saidAt, when it was whole.
	last   string
	saidAt time.Time
	// A tool can close the draft before its whole-message notice arrives.
	toolDraft bool
	// TurnEnd is a fallback. Codex may report an earlier final answer after
	// later commentary. Keep just the fingerprints for this turn.
	said map[[32]byte]bool
	// pre: the message made as its turn began, of no words and no work yet: its first words are
	// that message's, or its first work; neither come, it is taken away again. greet: its turn
	// began where it was not known yet where it was called: pre is made once that is known.
	pre   int64
	greet bool
	// ats: how many <at>s of the message being written were looked at (prestart); early, the
	// sessions its turn started ahead.
	ats   int
	early map[string]bool
	// input: the input that began its turn (session.Notice.Input), "" none told.
	input string
	// from: how far its record went when the message that carries the work began (or its turn,
	// for one of no words): where that work's steps begin, whatever of them the record has by
	// the time the first is told. hasFrom: whether from has been set (0 is valid for a new record).
	from    int64
	hasFrom bool
	// thinking: it thinks now, since thinkAt (ms); thought, the end of what it thought so far;
	// thoughtTold, when that was last told; thoughtDue, a noticeThought is on its way.
	thinking    bool
	thinkAt     int64
	thought     string
	thoughtTold time.Time
	thoughtDue  bool
}

func (r *Relay) sayingOf(id string) *saying {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.live[id]
	if st == nil {
		st = &saying{}
		r.live[id] = st
	}
	return st
}

// turnOf is what id's agent is at in turn: anew where it was at another (one going on from
// before this process, whose start was not told). turn "": whichever it is at.
func (r *Relay) turnOf(id, turn, origin string) *saying {
	r.mu.Lock()
	st := r.live[id]
	r.mu.Unlock()
	if st != nil && turn != "" && st.turn != "" && st.turn != turn {
		r.rest(id, origin)
	}
	fresh := st == nil
	st = r.sayingOf(id)
	if fresh {
		r.resumeWork(id, turn, st)
	}
	if st.turn == "" {
		st.turn = turn
	}
	return st
}

// A holder continuing its turn emits no new TurnStart. Its process-local
// turn ID has changed, but the router still knows the outstanding call.
// SettleLive cleared Running without stamping an end or duration.
func (r *Relay) resumeWork(id, turn string, st *saying) {
	if r.log == nil || r.route == nil {
		return
	}
	call, ok := r.route.Missed(id)
	if !ok || call.Ir != "" || !r.log.In(call.Channel, id) {
		return
	}
	current, ok := r.route.Of(id, turn)
	if !ok || current.ID != call.ID {
		return
	}
	var before int64
	for {
		page, err := r.log.List(call.Channel, before, -1, 100)
		if err != nil || len(page) == 0 {
			return
		}
		for i := len(page) - 1; i >= 0; i-- {
			m := page[i]
			if m.Seq <= call.Seq {
				return
			}
			if m.D.Session != id || (m.Kind != channel.KindSaid && m.Kind != channel.KindWork) || m.D.Sent {
				continue
			}
			w := m.D.Work
			if w == nil || w.Running || w.To != 0 || w.Ms != 0 || m.D.Final {
				return
			}
			if m.Kind == channel.KindSaid && (!call.Spoke || m.D.To != call.Line) {
				return
			}
			st.ch, st.input, st.from, st.hasFrom = call.Channel, call.Input, w.From, true
			if m.Kind == channel.KindWork && w.Steps == 0 {
				st.pre = m.Seq
				return
			}
			st.carrier, st.resumed, st.last = m.Seq, m.Seq, m.Text
			return
		}
		before = page[0].Seq
	}
}

// where is the channel what id's agent writes in its turn is written in (routeOf); "" none.
// Once cached in st.ch, membership is still checked on each use so leaving mid-turn stops further
// auto-delivery while keeping st.ch intact for rest() to settle any earlier work card.
func (r *Relay) where(id string, st *saying) string {
	if r.log == nil {
		return ""
	}
	if st.ch == "" {
		st.ch = r.routeOf(id, st.turn)
		return st.ch
	}
	if !r.log.In(st.ch, id) {
		return ""
	}
	return st.ch
}

// endOf is how far session id's record goes now, read now (not State's End, as last looked at:
// behind what its agent wrote since): where what its agent does next begins.
func (r *Relay) endOf(id string) int64 {
	end, _ := r.ss.End(id)
	return end
}

// toolFrom is where a tool call begins in session id's record when st.from was not set before it
// (a turn running across a restart, or a tool call after a steered message): the call itself if
// the record already ends with it, else the record's end now.
func (r *Relay) toolFrom(id, tool string) int64 {
	end := r.endOf(id)
	if end == 0 {
		return 0
	}
	p, err := r.ss.Messages(id, -1, -1, api.RecordView{})
	if err != nil || len(p.Blocks) == 0 {
		return end
	}
	if last := p.Blocks[len(p.Blocks)-1]; last.Kind == api.BlockKindTool && (tool == "" || last.Name == tool) && last.Result == nil {
		if line, _, _ := strings.Cut(last.At, "."); line != "" {
			if n, err := strconv.ParseInt(line, 10, 64); err == nil {
				return n
			}
		}
	}
	return end
}

// settle: the work message seq of st's channel carries is done, at id's record's end.
func (r *Relay) settle(id string, st *saying, seq int64, origin string) {
	r.settleAt(id, st, seq, r.endOf(id), origin)
}

// settleAt ends the work on message seq of channel ch with To capped at to (endOf(id) when to
// is 0; none, left open, when it is below).
func (r *Relay) settleAt(id string, st *saying, seq, to int64, origin string) {
	ch := st.ch
	if seq == 0 || ch == "" {
		return
	}
	cur, ok := r.log.Get(ch, seq)
	if !ok || cur.D.Work == nil || (!cur.D.Work.Running && st.resumed != seq) {
		return
	}
	switch {
	case to < 0:
		to = 0 // left open
	case to == 0:
		to = r.endOf(id)
	}
	var n, agents int
	var last string
	var counted bool
	if st.resumed == seq && to > cur.D.Work.From {
		n, agents, last, counted = r.countCalls(id, cur.D.Work.From, to, true)
	}
	if m, ok := r.log.SetWork(ch, seq, func(w *channel.Work) {
		if counted {
			if w.Steps != n || w.Tool != last {
				w.Tools = ""
			}
			w.Steps, w.Agents, w.Tool = n, agents, last
		}
		w.Running = false
		w.Thinking, w.Thought = 0, ""
		if w.At != 0 {
			w.Ms = max(time.Now().UnixMilli()-w.At, 1)
		}
		w.To = to
	}); ok {
		r.out.Live("message-updated", m, false, origin)
	}
}

// Normally only inspect the latest page. On restart, replay may have
// skipped a whole page of notifications. Walk backwards to the original
// boundary and never replace a count with a partial result.
func (r *Relay) countCalls(id string, from, to int64, recovered bool) (n, agents int, last string, ok bool) {
	before := int64(-1)
	for {
		p, err := r.ss.Messages(id, before, -1, api.RecordView{Brief: recovered})
		if err != nil || (before >= 0 && p.Start >= before) || (recovered && before < 0 && p.End < to) {
			return 0, 0, "", false
		}
		for i := len(p.Blocks) - 1; i >= 0; i-- {
			b := p.Blocks[i]
			if b.Kind != api.BlockKindTool {
				continue
			}
			line, _, _ := strings.Cut(b.At, ".")
			at, err := strconv.ParseInt(line, 10, 64)
			if err == nil && at >= from && at < to && (before < 0 || at < before) {
				if n == 0 {
					last = b.Name
				}
				n++
				agents += sendsAgent(b.Name)
			}
		}
		if p.Start <= from {
			return n, agents, last, true
		}
		if !recovered || !p.More {
			return 0, 0, "", false
		}
		before = p.Start
	}
}

// unwritten: fewer than steps tool calls are in session id's record in [from, to) as far as its
// latest page shows; a turn longer than that page is taken as written.
func (r *Relay) unwritten(id string, from, to int64, steps int) bool {
	if from <= 0 || steps <= 0 {
		return false
	}
	n, _, _, ok := r.countCalls(id, from, to, false)
	return ok && n < steps
}

// opened is a work a turn left with no end (rest): the message of channel ch that carries it.
type opened struct {
	ch  string
	seq int64
}

// closeOpen: session id's record went on to line before (its next input is written there): the
// work its last turn left with no end ends there, its steps the calls its record has by then. A
// call its agent never writes (Claude's, cut short while it was still being written: the whole
// message goes) is none of them; a work of no calls left is none, and a message of nothing but it
// is taken away (kumo, 2026-12-06: 已派出 1 个子代理, opened to nothing).
func (r *Relay) closeOpen(id string, before int64, origin string) {
	r.mu.Lock()
	o, ok := r.open[id]
	delete(r.open, id)
	r.mu.Unlock()
	if !ok || r.log == nil {
		return
	}
	cur, ok := r.log.Get(o.ch, o.seq)
	if !ok || cur.D.Work == nil || cur.D.Work.Running || cur.D.Work.To != 0 || before < cur.D.Work.From {
		return
	}
	n, agents, last, counted := r.countCalls(id, cur.D.Work.From, before, false)
	if counted && n == 0 && cur.Kind == channel.KindWork {
		r.gone(o.ch, o.seq, origin)
		return
	}
	if m, ok := r.log.SetWork(o.ch, o.seq, func(w *channel.Work) {
		if counted {
			if w.Steps != n || w.Tool != last {
				w.Tools = ""
			}
			w.Steps, w.Agents, w.Tool = n, agents, last
		}
		w.To = before
	}); ok {
		r.out.Live("message-updated", m, false, origin)
	}
}

// userRecorded: id's agent genuinely accepted a user message (input, its block's id) into its
// transcript at [before, after). When the agent already had an active carrier in this turn,
// settle that carrier strictly before the user block and open a fresh pre-message starting at
// after so subsequent work/words appear directly below the user's message in the channel it was
// called in (kumo, 2026-11-25). The input that began the turn is no such message: its record read
// only after the agent began to answer (a turn's first words and call come fast), it split the
// turn's work in two (kumo, 2026-12-08: "1 步" / "1 步" where one line said "2 步").
func (r *Relay) userRecorded(id string, st *saying, input string, before, after int64, origin string) {
	if r.log == nil {
		return
	}
	ch := r.where(id, st)
	if st.carrier == 0 || st.seq != 0 || input != "" && input == st.input {
		if after > 0 {
			st.from, st.hasFrom = after, true
			if ch != "" && st.carrier == 0 && st.pre != 0 {
				_, _ = r.log.SetWork(ch, st.pre, func(w *channel.Work) {
					if w.Steps == 0 {
						w.From = after
					}
				})
			}
		}
		return
	}
	r.settleAt(id, st, st.carrier, before, origin)
	st.carrier = 0
	if after > 0 {
		st.from, st.hasFrom = after, true
	} else {
		st.from, st.hasFrom = r.endOf(id), true
	}
	if ch != "" && st.pre == 0 {
		m, err := r.log.BeginWork(ch, id, channel.Work{Running: true, At: time.Now().UnixMilli(), From: st.from})
		if err == nil && m.Seq != 0 {
			st.pre = m.Seq
			r.out.Live("message-created", m, false, origin)
		}
	}
}

// writing: session id's agent wrote piece of a message.
func (r *Relay) writing(id string, st *saying, piece, origin string) {
	if r.log == nil || piece == "" {
		return
	}
	st.toolDraft = false
	st.text.WriteString(piece)
	ch := r.where(id, st)
	if ch == "" {
		return // written in no channel: its record's alone
	}
	shown := satori.StripPendingStatusTail(st.text.String())
	if st.seq == 0 {
		if strings.TrimSpace(shown) == "" {
			return // nothing to show yet
		}
		st.from, st.hasFrom = r.endOf(id), true
		st.thinking = false
		pre := st.pre
		m, err := r.log.Begin(ch, id, shown, true, pre)
		if err != nil || m.Seq == 0 {
			r.logf("relay: channel %s of %s: %v", ch, id, err)
			st.text.Reset()
			return
		}
		// It speaks again: what it did since it last spoke is done. Told after the new words: a
		// page takes the old line's "thinking" away as they come, never before, or it is shorter
		// for a moment and all of it drops and comes back up.
		r.begun(st, pre, m, origin)
		r.settle(id, st, st.carrier, origin)
		st.seq, st.carrier, st.told, st.ats = m.Seq, m.Seq, time.Now(), 0
		r.prestart(id, st, shown)
		return
	}
	if time.Since(st.told) >= writeEvery {
		r.written(id, origin)
		return
	}
	if !st.due {
		st.due = true
		time.AfterFunc(writeEvery, func() { r.queue(session.Notice{Session: id, Kind: noticeWritten}) })
	}
}

// unwrite: what id's agent was writing came to nothing (its message begun again): the message
// made of it goes; the work that follows is a message's of its own.
func (r *Relay) unwrite(id string, st *saying, origin string) {
	seq := st.seq
	st.seq = 0
	st.text.Reset()
	if seq == 0 || st.ch == "" || r.log == nil {
		return
	}
	if st.carrier == seq {
		st.carrier = 0
	}
	r.gone(st.ch, seq, origin)
}

// written tells what there is now of the message id's agent is writing.
func (r *Relay) written(id, origin string) {
	r.mu.Lock()
	st := r.live[id]
	r.mu.Unlock()
	if st == nil {
		return
	}
	st.due = false
	if st.seq == 0 || r.where(id, st) == "" {
		return
	}
	shown := satori.StripPendingStatusTail(st.text.String())
	m, ok := r.log.Writing(st.ch, st.seq, shown)
	if !ok {
		return
	}
	st.told = time.Now()
	r.out.Live("message-updated", m, true, origin)
	r.prestart(id, st, shown)
}

// prestart starts the agents that the message id's agent is writing calls (shown: what there is of
// it), as soon as an <at> of one is whole: an agent stopped as idle takes many seconds to start,
// and the message may take as long to write (kumo, 2026-12-29). They are given nothing till it is
// whole (passOn): one whose words change, or are never said, was started for nothing.
func (r *Relay) prestart(id string, st *saying, shown string) {
	// An inline code span not closed yet may turn out to hold the <at>: not looked at before.
	line := strings.LastIndexByte(shown, '\n') + 1
	if strings.Count(shown[line:], "`")%2 == 1 {
		shown = shown[:strings.LastIndexByte(shown, '`')]
	}
	n := len(satori.Ats(shown))
	if n <= st.ats {
		return
	}
	st.ats = n
	if _, stopped := r.stoppedBy.Load(id); stopped {
		return
	}
	ch := st.ch
	list, _ := r.Agents(ch)
	// As passOn will wake them: none past the limit of turns of words alone.
	wake, _, _, _ := r.wakes(shown, deliver.From{Member: r.agentID(id), Session: id}, r.Chain.Of(ch, id), list, nil)
	for _, to := range wake {
		if st.early[to] {
			continue
		}
		if st.early == nil {
			st.early = map[string]bool{}
		}
		st.early[to] = true
		r.passes.start(func(ctx context.Context) {
			ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()
			// A Link's older Iridium has no such call: its agent starts as it is given the message.
			if err := r.ss.Prestart(ctx, to); err != nil && !errors.Is(err, sessions.ErrOlder) {
				r.logf("relay: channel %s: starting %s ahead: %v", ch, to, err)
			}
		})
	}
}

// say: id's agent said text, whole: the message it was writing is that, or (an agent that says
// its words whole) a message is made of it now. It is held: what the agent does next tells
// whether it was its reply.
func (r *Relay) say(id string, st *saying, text, origin string) {
	ch := r.where(id, st)
	if ch == "" {
		if st.seq != 0 {
			r.log.DiscardDraft(st.ch, st.seq)
		}
		st.seq, st.last = 0, text
		st.text.Reset()
		return
	}
	clean, status := satori.ExtractStatus(text)
	resumed := st.resumed != 0 && st.resumed == st.carrier &&
		(strings.TrimSpace(st.last) == strings.TrimSpace(text) || (clean != "" && strings.TrimSpace(st.last) == strings.TrimSpace(clean)))
	buttons := replyButtons(status.Buttons)
	var waitNote *channel.WaitNote
	if status.Has {
		waitNote = r.applyStatus(ch, id, st.turn, st.seq, clean, status, strings.TrimSpace(clean) == "" && len(buttons) == 0)
	}
	r.requestSecrets(id, st.turn, ch, status)
	if strings.TrimSpace(clean) == "" && waitNote == nil && len(buttons) == 0 {
		if st.seq != 0 {
			seq := st.seq
			st.seq = 0
			if st.carrier == seq {
				st.carrier = 0
			}
			r.gone(ch, seq, origin)
		}
		st.last = text
		st.text.Reset()
		return
	}
	var m channel.Message
	switch {
	case st.seq != 0:
		got, ok := r.log.Wrote(ch, st.seq, clean)
		if !ok {
			st.seq = 0
			st.text.Reset()
			return
		}
		m = got
		if waitNote != nil || len(buttons) > 0 {
			if rev, ok := r.log.Revise(ch, m.Seq, nil, func(d *channel.Data) {
				d.Wait = waitNote
				d.Buttons = buttons
			}); ok {
				m = rev
			}
		}
		r.out.Live("message-updated", m, false, origin)
	default:
		st.from, st.hasFrom = r.endOf(id), true
		st.thinking = false
		pre := st.pre
		got, err := r.log.Begin(ch, id, clean, false, pre)
		if err != nil || got.Seq == 0 {
			r.logf("relay: channel %s of %s: %v", ch, id, err)
			return
		}
		m = got
		if waitNote != nil || len(buttons) > 0 {
			if rev, ok := r.log.Revise(ch, m.Seq, nil, func(d *channel.Data) {
				d.Wait = waitNote
				d.Buttons = buttons
			}); ok {
				m = rev
			}
		}
		r.begun(st, pre, m, origin) // before the old line's end, as in writing
		r.settle(id, st, st.carrier, origin)
	}
	if st.said == nil {
		st.said = make(map[[32]byte]bool)
	}
	key := sha256.Sum256([]byte(strings.TrimSpace(text)))
	repeated := st.said[key] || resumed
	st.said[key] = true
	st.seq, st.carrier, st.last, st.saidAt = 0, m.Seq, text, time.Now()
	st.text.Reset()
	time.AfterFunc(goesOnAfter, func() { r.queue(session.Notice{Session: id, Kind: noticeSaid}) })
	r.flush(id, "progress", origin)
	r.mu.Lock()
	r.held[id] = held{m, st.turn}
	r.mu.Unlock()

	// A complete message can delegate immediately. Only final vs progress
	// presentation needs to wait for another notice. Never route a draft.
	if !repeated && m.Kind == channel.KindSaid && !m.D.Sent && (len(satori.Ats(m.Text)) > 0 || m.D.Wait != nil) {
		if _, stopped := r.stoppedBy.Load(id); !stopped {
			r.passOn(m, id)
		}
	}
}

// Keep the most recent channel updates for readers without record access.
// A name containing a separator breaks the suffix instead of shifting step numbers.
func toolTrail(prev, name string) string {
	if name == "" || len(name) > 4096 || strings.ContainsAny(name, " \t\r\n") {
		return ""
	}
	if prev == "" {
		return name
	}
	trail := prev + " " + name
	for len(trail) > 4096 || strings.Count(trail, " ") >= 128 {
		_, trail, _ = strings.Cut(trail, " ")
	}
	return trail
}

// step: id's agent calls tool.
func (r *Relay) step(id string, st *saying, tool, origin string) {
	if r.log == nil {
		return
	}
	ch := r.where(id, st)
	if ch == "" {
		return
	}
	now := time.Now().UnixMilli()
	st.thinking = false
	if !st.hasFrom {
		st.from, st.hasFrom = r.toolFrom(id, tool), true
	}
	if st.carrier == 0 && st.pre != 0 {
		st.carrier, st.pre = st.pre, 0
	}
	if st.carrier == 0 {
		m, err := r.log.BeginWork(ch, id, channel.Work{Steps: 1, Tool: tool, Tools: toolTrail("", tool), Running: true, At: now, From: st.from, Agents: sendsAgent(tool)})
		if err != nil || m.Seq == 0 {
			r.logf("relay: channel %s of %s: %v", ch, id, err)
			return
		}
		st.carrier = m.Seq
		r.out.Live("message-created", m, false, origin)
		return
	}
	m, ok := r.log.SetWork(ch, st.carrier, func(w *channel.Work) {
		if w.Steps == 0 {
			w.At, w.From = now, st.from
		}
		w.Steps++
		w.Tools = toolTrail(w.Tools, tool)
		w.Agents += sendsAgent(tool)
		w.Tool, w.Running, w.Ms, w.To = tool, true, 0, 0
		w.Thinking, w.Thought = 0, ""
	})
	if ok {
		r.out.Live("message-updated", m, true, origin)
	}
}

// thinking: session id's agent thought piece ("" it thinks, says nothing of what): the work of
// the message that carries its work now (or of the one made as its turn began) says so, and the
// end of what it thinks, at most once a thinkEvery.
func (r *Relay) thinking(id string, st *saying, piece, origin string) {
	if r.log == nil || r.where(id, st) == "" {
		return
	}
	if piece == "" && st.thinking {
		return
	}
	if !st.thinking {
		st.thinking, st.thinkAt, st.thought, st.thoughtTold = true, time.Now().UnixMilli(), "", time.Time{}
	}
	st.thought = thoughtTail(st.thought + piece)
	if time.Since(st.thoughtTold) >= thinkEvery {
		r.thought(id, origin)
		return
	}
	if !st.thoughtDue {
		st.thoughtDue = true
		time.AfterFunc(thinkEvery, func() { r.queue(session.Notice{Session: id, Kind: noticeThought}) })
	}
}

// stillAt: id's agent said its last words a while ago and its turn is not over: the message says it
// is at work (thinking, as nothing else is known), so its line and stop key are there while it
// writes a long call (kumo, 2026-12-22: no stop key for 37 seconds).
func (r *Relay) stillAt(id, origin string) {
	r.mu.Lock()
	st := r.live[id]
	r.mu.Unlock()
	if st == nil || r.log == nil || st.seq != 0 || st.carrier == 0 || st.thinking || time.Since(st.saidAt) < goesOnAfter {
		return
	}
	if m, ok := r.log.Get(st.ch, st.carrier); !ok || m.D.Work != nil {
		return
	}
	r.thinking(id, st, "", origin)
}

// thought tells what id's agent is thinking now, on the message that carries its work.
func (r *Relay) thought(id, origin string) {
	r.mu.Lock()
	st := r.live[id]
	r.mu.Unlock()
	if st == nil {
		return
	}
	st.thoughtDue = false
	seq := st.carrier
	if seq == 0 {
		seq = st.pre
	}
	if !st.thinking || seq == 0 || r.where(id, st) == "" {
		return
	}
	st.thoughtTold = time.Now()
	at, line := st.thinkAt, thoughtLine(st.thought)
	m, ok := r.log.SetWork(st.ch, seq, func(w *channel.Work) {
		if !w.Running {
			w.Running, w.Ms, w.To = true, 0, 0
		}
		if w.Steps == 0 && w.At == 0 {
			w.At, w.From = at, st.from
		}
		w.Thinking, w.Thought = at, line
	})
	if ok {
		r.out.Live("message-updated", m, true, origin)
	}
}

// thoughtTail is the end of what an agent thought that is kept to tell: enough for its last
// paragraph to begin in it, mostly.
func thoughtTail(t string) string {
	if r := []rune(t); len(r) > 2000 {
		return string(r[len(r)-2000:])
	}
	return t
}

// thoughtLine is what is told of what an agent thought: its last paragraph that has words, on
// one line, from its start (it reads as it begins, and stays as it grows), cut if long.
func thoughtLine(t string) string {
	paras := strings.Split(strings.TrimSpace(t), "\n\n")
	last := ""
	for i := len(paras) - 1; i >= 0 && last == ""; i-- {
		last = strings.Join(strings.Fields(strings.ReplaceAll(paras[i], "**", "")), " ")
	}
	if r := []rune(last); len(r) > thoughtMax {
		return string(r[:thoughtMax-1]) + "…"
	}
	return last
}

// rest: id's agent is at nothing (its turn ended, was cut short, or another begins): what it
// was writing is as far as it got, its work done.
func (r *Relay) rest(id, origin string) {
	if r.log == nil {
		return
	}
	r.mu.Lock()
	st := r.live[id]
	delete(r.live, id)
	r.mu.Unlock()
	if st == nil || st.ch == "" {
		return
	}
	if st.seq != 0 {
		clean, status := satori.ExtractStatus(r.host.Embed(id, st.text.String()))
		buttons := replyButtons(status.Buttons)
		var waitNote *channel.WaitNote
		if status.Has {
			waitNote = r.applyStatus(st.ch, id, st.turn, st.seq, clean, status, strings.TrimSpace(clean) == "" && len(buttons) == 0)
		}
		r.requestSecrets(id, st.turn, st.ch, status)
		if strings.TrimSpace(clean) == "" && waitNote == nil && len(buttons) == 0 {
			r.gone(st.ch, st.seq, origin)
		} else if m, ok := r.log.Wrote(st.ch, st.seq, clean); ok {
			if waitNote != nil || len(buttons) > 0 {
				if rev, ok := r.log.Revise(st.ch, m.Seq, nil, func(d *channel.Data) {
					d.Wait = waitNote
					d.Buttons = buttons
				}); ok {
					m = rev
				}
			}
			r.out.Live("message-updated", m, false, origin)
		}
	}
	// The turn over at a tool call (stopped, interrupted): its agent may write that call to its
	// record only after, past where it ends now. Then the work's end is left open: the page reads
	// from its From as many calls as its Steps (kumo, 2026-12-06: a stopped turn's step not shown).
	// Its next input, once written, is where it ends (closeOpen).
	to := r.endOf(id)
	if cur, ok := r.log.Get(st.ch, st.carrier); ok && st.carrier != 0 {
		if w := cur.D.Work; w != nil && w.Running && w.Tool != "" && r.unwritten(id, w.From, to, w.Steps) {
			to = -1
			r.mu.Lock()
			r.open[id] = opened{st.ch, st.carrier}
			r.mu.Unlock()
		}
	}
	r.settleAt(id, st, st.carrier, to, origin)
	if st.pre != 0 {
		r.gone(st.ch, st.pre, origin)
	}
}

// greet: id's agent begins a turn: a message of its at once where it was called, of no words
// yet, that says it is at it (kumo, 2026-11-24: nothing told a person their words were taken till
// the agent wrote its first). What it first says or does is that message's. Where it was called
// is not known yet (the input that woke it not taken yet), it is made once it is (Taken).
func (r *Relay) greet(id string, st *saying, origin string) {
	if r.log == nil || st.pre != 0 || st.carrier != 0 || st.seq != 0 {
		st.greet = false
		return
	}
	ch := r.where(id, st)
	if st.greet = ch == ""; st.greet {
		return
	}
	st.from, st.hasFrom = r.endOf(id), true
	m, err := r.log.BeginWork(ch, id, channel.Work{Running: true, At: time.Now().UnixMilli(), From: st.from})
	if err != nil || m.Seq == 0 {
		return
	}
	st.pre = m.Seq
	r.out.Live("message-created", m, false, origin)
}

// begun: m is the message st's agent begins to say: the one made as its turn began (pre), now
// with words, or another, and then that one is not needed.
func (r *Relay) begun(st *saying, pre int64, m channel.Message, origin string) {
	st.pre = 0
	if pre != 0 && m.Seq == pre {
		r.out.Live("message-updated", m, false, origin)
		return
	}
	if pre != 0 {
		r.gone(st.ch, pre, origin)
	}
	r.out.Live("message-created", m, false, origin)
}

// gone takes message seq of channel ch away, one made as a turn began that came to nothing.
func (r *Relay) gone(ch string, seq int64, origin string) {
	m, ok := r.log.Get(ch, seq)
	if !ok {
		return
	}
	r.log.Forget(ch, seq)
	r.out.Gone(m, origin)
}

// sendsAgent is 1 where a call of tool sends a subagent off (Claude's Agent, Task before it).
func sendsAgent(tool string) int {
	if tool == "Agent" || tool == "Task" {
		return 1
	}
	return 0
}
