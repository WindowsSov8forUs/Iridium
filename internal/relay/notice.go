package relay

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
)

// The way back (docs/route.md "一条路"): each session's notice, stamped with its turn, comes to
// Notice. The calls learn which turn took which input (route.Watch) at once, on the session's
// own goroutine; the rest is done in order on the relay's: what the agent writes is written in
// the channel its turn was called from (live.go) and told out (Events); a turn's start and end
// close the calls it answered (turns.go); its asks and errors are told in the channels it is in.

// notices are the notices not handled yet, handled one at a time in order (work).
type notices struct {
	mu    sync.Mutex
	queue []session.Notice
	wake  chan struct{}
	// noticed, handled: how many notices came and were handled; caught is closed (and made anew)
	// as more are handled (Settled).
	noticed, handled uint64
	caught           chan struct{}
	stop, done       chan struct{}
	once             sync.Once
}

func (q *notices) init() {
	q.wake, q.caught, q.stop, q.done = make(chan struct{}, 1), make(chan struct{}), make(chan struct{}), make(chan struct{})
}

func (q *notices) close() {
	q.once.Do(func() { close(q.stop) })
	<-q.done
}

// held is an agent's last message of its turn, not told whole yet, and the turn.
type held struct {
	m    channel.Message
	turn string
}

// Notice takes a session's notice (sessions.Sessions.Watch). It does not wait.
func (r *Relay) Notice(n session.Notice) {
	// The turn that takes each input known before what the agent writes is (route.Watch).
	if r.route != nil {
		r.route.Watch(n)
	}
	r.queue(n)
	// Each agent turn's tools counted: turns of words alone passed on are paused (deliver.MaxIdle).
	r.Chain.saw(n)
	// A call held for its agent's background tasks is let go once they are over.
	r.tasksChanged(n)
	// A call from before this process settled once its session is read to now.
	r.caught(n)
}

// queue has n handled in its turn on the relay's goroutine.
func (r *Relay) queue(n session.Notice) {
	q := &r.notices
	q.mu.Lock()
	q.queue = append(q.queue, n)
	q.noticed++
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (r *Relay) work() {
	q := &r.notices
	defer close(q.done)
	for {
		q.mu.Lock()
		l := q.queue
		q.queue = nil
		q.mu.Unlock()
		for _, n := range l {
			r.handle(n)
		}
		if len(l) > 0 {
			q.mu.Lock()
			q.handled += uint64(len(l))
			close(q.caught)
			q.caught = make(chan struct{})
			q.mu.Unlock()
		}
		select {
		case <-q.stop:
			return
		case <-q.wake:
		}
	}
}

// Settled waits, at most for wait, until the notices that came before it are handled: what a
// turn that ended said is in the channels' log then (a reply read right after its turn's end was
// only its first piece, or missing: TestSendJoinsTurn on a loaded box). Never from the notices'
// own goroutine.
func (r *Relay) Settled(wait time.Duration) {
	q := &r.notices
	timer := time.NewTimer(wait)
	defer timer.Stop()
	q.mu.Lock()
	want := q.noticed
	for q.handled < want {
		caught := q.caught
		q.mu.Unlock()
		select {
		case <-caught:
		case <-timer.C:
			return
		case <-q.done:
			return
		}
		q.mu.Lock()
	}
	q.mu.Unlock()
}

func (r *Relay) handle(n session.Notice) {
	r.mu.Lock()
	held := r.held[n.Session]
	origin := r.origin[n.Session]
	r.mu.Unlock()
	switch n.Kind {
	case session.NoticeTurnStart:
		r.mu.Lock()
		delete(r.held, n.Session)
		r.origin[n.Session] = n.From
		r.mu.Unlock()
		r.resetTurnMarks(n.Session)
		r.rest(n.Session, origin)
		// Told the turn began first: the calls of before this process it does not answer are
		// closed before this turn's first message is made.
		id := n.Session
		r.answers.add(id, func() { r.turnBegan(id) })
		st := r.turnOf(n.Session, n.Turn, n.From)
		st.input = n.Input
		if r.log != nil {
			r.greet(n.Session, st, n.From)
		}
	case session.NoticeTaken:
		// Where it was called is known now, if it was not as its turn began.
		r.mu.Lock()
		st := r.live[n.Session]
		r.mu.Unlock()
		if st != nil && st.greet && st.turn == n.Turn {
			r.greet(n.Session, st, origin)
		}
	case session.NoticeUserRecorded:
		r.closeOpen(n.Session, n.Before, origin)
		r.userRecorded(n.Session, r.turnOf(n.Session, n.Turn, origin), n.Text, n.Before, n.After, origin)
	case session.NoticeWriting:
		r.writing(n.Session, r.turnOf(n.Session, n.Turn, origin), n.Text, origin)
	case session.NoticeUnwritten:
		r.unwrite(n.Session, r.turnOf(n.Session, n.Turn, origin), origin)
	case noticeWritten:
		r.written(n.Session, origin)
	case session.NoticeThinking:
		r.thinking(n.Session, r.turnOf(n.Session, n.Turn, origin), n.Text, origin)
	case noticeThought:
		r.thought(n.Session, origin)
	case session.NoticeMessage:
		r.say(n.Session, r.turnOf(n.Session, n.Turn, origin), n.Text, origin)
	case session.NoticeTool:
		// The channel's work lists transcript rows, not subcalls made inside a row's tool.
		if n.ToolParent == "" {
			r.noteUsedTool(n.Session)
			st := r.turnOf(n.Session, n.Turn, origin)
			// Words its agent never told whole (their message lost on the way) are as written
			// once it calls a tool: said, never left being written over the work that follows.
			if st.seq != 0 {
				r.say(n.Session, st, st.text.String(), origin)
			}
			r.flush(n.Session, "progress", origin)
			r.step(n.Session, st, n.Tool, origin)
		}
	case session.NoticeTurnEnd:
		// Its reply as the turn's end gives it, where it was not heard said (an agent that tells
		// its last words only so). The words it said last are never said again over a message
		// it was writing after them: that one is as far as it got (rest).
		if st := r.turnOf(n.Session, n.Turn, origin); n.Text != "" && !channel.Same(n.Text, held.m.Text) && !channel.Same(n.Text, st.last) {
			r.say(n.Session, st, n.Text, origin)
		}
		r.flush(n.Session, "reply", origin)
		r.rest(n.Session, origin)
		// Its turn failed (an API's error, as its agent told it): the channels it was called in
		// are told by who called it there (closeCalls), where it said nothing.
		r.ended(n.Session, n.Turn, n.Background, n.Failed)
	case session.NoticeEnded:
		r.rest(n.Session, origin)
		// Cut short: nothing was its reply.
		r.ended(n.Session, n.Turn, false, "")
	case session.NoticeAsk:
		if n.Ask == nil {
			return
		}
		st, err := r.ss.State(n.Session)
		if err != nil {
			return
		}
		// Told in every channel it is in (docs/channels.md "提问"): one card, answered from any
		// of them, closing in all.
		chs := r.askChannels(n.Session)
		seqs := make(map[string]int64, len(chs))
		for _, ch := range chs {
			seq, _ := r.out.Asked(ch, n.Session, *n.Ask, n.From)
			seqs[ch] = seq
		}
		if n.Ask.Kind == "permission" {
			r.dispatchApprovals(n.Session, st.Cwd, *n.Ask, chs, seqs)
		}
	case session.NoticeCompacted, session.NoticeStarted:
		r.lifeNotice(n)
	case session.NoticeQuota:
		r.home(n.Session).quota(n)
	case session.NoticeAskDone:
		r.out.AskOver(n.Session, n.RequestID, r.askChannels(n.Session))
	case session.NoticeError:
		// Told where its asks are (kumo, 2026-11-15): each channel it is in, so those who called
		// it see why it stopped.
		r.out.Failed(r.askChannels(n.Session), n.Session, n.Text, origin)
	}
}

// ended: turn of session id ended, after its reply was said (background: tasks of its agent went
// on as it ended; failed: why it failed, "" it did not). A turn cut short by its process ending
// is told too. Its start and end are done in order, so that the calls it closes are closed one
// at a time.
func (r *Relay) ended(id, turn string, background bool, failed string) {
	r.answers.add(id, func() {
		r.halts.fail(id, failed)
		r.turnEnded(id, turn, background)
	})
}

// askChannels are the channels session's agent's asks and errors are told in: each it is in
// (docs/channels.md "提问") that Host.TellIn lets them be told in.
func (r *Relay) askChannels(session string) []string {
	if r.log == nil {
		return nil
	}
	out := slices.Clone(r.log.Of(session))
	return slices.DeleteFunc(out, func(ch string) bool { return !r.host.TellIn(session, ch) })
}

// dispatchApprovals wakes any agent explicitly listed in asker's approvers for a permission ask,
// delivering the channel's unseen context and a concise untrusted-input event (no hidden channel).
func (r *Relay) dispatchApprovals(asker, cwd string, ask api.Ask, chs []string, seqs map[string]int64) {
	if r.log == nil || len(chs) == 0 {
		return
	}
	targetChs := chs
	if work := r.workNow(asker); work != "" && slices.Contains(chs, work) {
		targetChs = []string{work}
	}
	inputText := formatAskInput(ask.Input)
	cardID := session.AskCardID(asker, ask.RequestID)
	sent := map[string]bool{}
	for _, ch := range targetChs {
		ms, err := r.log.Named(ch)
		if err != nil {
			continue
		}
		var me channel.Member
		found := false
		byMember := make(map[string]channel.Member, len(ms))
		for _, m := range ms {
			byMember[m.Member] = m
			if m.Agent() && m.Session == asker {
				me, found = m, true
			}
		}
		if !found {
			continue
		}
		for _, entry := range me.Approvers() {
			if !ident.IsAgent(entry) {
				continue
			}
			target, ok := byMember[entry]
			if !ok || !target.Agent() || target.Session == asker || sent[target.Session] || !r.Counts(target.Session) {
				continue
			}
			sent[target.Session] = true
			said := assemble.ApproveRequest(assemble.Approval{
				Asker:   me.Shown(),
				Channel: r.channelName(ch),
				Card:    cardID,
				Tool:    ask.Tool,
				Cwd:     cwd,
				Reason:  ask.Description,
				Input:   inputText,
			})
			seq := seqs[ch]
			go func(ch, to string, seq int64, said string) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				if _, err := r.Deliver(ctx, Delivery{
					Channel: ch,
					To:      to,
					Seq:     seq,
					Said:    said,
					From:    FromIridium,
					Own:     true,
				}); err != nil {
					r.logf("relay: channel %s: approval to %s: %v", ch, to, err)
				}
			}(ch, target.Session, seq, said)
		}
	}
}

func formatAskInput(in any) string {
	if in == nil {
		return ""
	}
	var s string
	if m, ok := in.(map[string]any); ok {
		if cmd, ok := m["command"].(string); ok && cmd != "" {
			s = cmd
		}
	}
	if s == "" {
		if b, err := json.Marshal(in); err == nil && string(b) != "null" {
			s = string(b)
		}
	}
	const maxRunes = 2000
	if r := []rune(s); len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return s
}

// flush tells what session's agent said last, as kind (reply: the last of its turn): whole to
// all, and where it was called, given on to whom it wakes (routeSaid).
func (r *Relay) flush(session, kind, origin string) {
	r.mu.Lock()
	h, ok := r.held[session]
	delete(r.held, session)
	r.mu.Unlock()
	m := h.m
	if !ok || m.Seq == 0 {
		return
	}
	if kind == "reply" {
		m = r.log.Final(m)
	} else if cur, ok := r.log.Get(m.Channel, m.Seq); ok {
		m = cur
	}
	m = r.stretch(m, h.turn)
	r.out.Whole(m, kind, origin)
	if m.Kind == channel.KindSaid && !m.D.Sent {
		r.routeSaid(m)
	}
}
