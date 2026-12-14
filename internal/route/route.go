// Package route is where an agent's words go (docs/route.md). The agent carries no channel and
// no binding; Iridium alone keeps which message of which channel woke which turn of it (a call,
// store.Call), and what the agent writes in a turn is written in the channel that turn's call
// came from. A turn no call woke (words typed in the agent's own terminal) stays in its record.
package route

import (
	"slices"
	"sync"

	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Call is one wake (store.Call).
type Call = store.Call

// Store keeps the calls: store.Store, or a fake in tests.
type Store interface {
	AddCall(c Call) (int64, error)
	SetCall(c Call) error
	DropCall(id int64) error
	OpenCalls() ([]Call, error)
	TurnCalls(session, turn string) ([]Call, error)
	// InputOf is input id's session and its state in the queue ("sent" once given); ok false:
	// no such input kept.
	InputOf(id string) (session, state string, ok bool)
}

// Router keeps the calls open, in memory as in its Store, and says where each turn's words go.
type Router struct {
	st Store
	// Home, if set, is the channel session's agent was started for, where what it writes in a
	// turn it began itself goes when no call is open for it (a wake-up it set itself); "" none.
	Home func(session string) string
	// Logf, if set, is told what could not be kept.
	Logf func(string, ...any)

	mu   sync.Mutex
	open map[string][]Call // by session, in the order made
	// took: by session, the turns that took an input lately (newest last); a turn not among them
	// is one its agent began itself.
	took map[string][]string
	// pending: inputs taken before their call was made (by input), the turn that took each.
	pending map[string]string
	// begun: by session, the turns told to begin in this process (Watch): the calls kept from
	// before it (old) are not theirs.
	begun map[string][]string
	// old: the calls read from the Store as this process began, their input given by then (by ID).
	old map[int64]bool
	// idle: held calls observed in this process (by ID). False while tasks run, true while
	// waiting for their report. An absent entry is eligible for restart settlement.
	idle map[int64]bool
	// now: by session, the turn going on.
	now map[string]string
	// WorkChannel can be called with the session locked, so it cannot ask for its state.
	running map[string][]string
}

// kept is how many turns of each session are kept in took and begun.
const kept = 16

// New is a Router of the calls st keeps open: those whose input their agent had been given by
// now are old (the turn that took them may have ended while nobody listened).
func New(st Store) *Router {
	r := &Router{st: st}
	r.Reopen()
	return r
}

// Reopen forgets what this process knows of the calls and reads the open ones from the Store, as
// a new process does: each is old (Olds) unless held for its tasks.
func (r *Router) Reopen() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.open, r.took, r.pending = map[string][]Call{}, map[string][]string{}, map[string]string{}
	r.begun, r.old, r.idle, r.now = map[string][]string{}, map[int64]bool{}, map[int64]bool{}, map[string]string{}
	r.running = map[string][]string{}
	cs, err := r.st.OpenCalls()
	if err != nil {
		r.logf("route: the calls: %v", err)
	}
	for _, c := range cs {
		// One held for its tasks is no turn's leftover: they may run on past this process.
		if !c.Held && !r.waits(c, nil) {
			r.old[c.ID] = true
		}
		r.open[c.Session] = append(r.open[c.Session], c)
	}
}

func (r *Router) logf(f string, a ...any) {
	if r.Logf != nil {
		r.Logf(f, a...)
	}
}

// Watch takes each notice of the sessions (sessions.Sessions.Watch), before those who write what
// the agents say: an input taken binds its call to the turn that took it.
func (r *Router) Watch(n session.Notice) {
	switch n.Kind {
	case session.NoticeTurnStart:
		r.mu.Lock()
		r.begun[n.Session] = last(append(r.begun[n.Session], n.Turn))
		r.now[n.Session] = n.Turn
		r.mu.Unlock()
	case session.NoticeCaught, session.NoticeTasks:
		r.mu.Lock()
		// Even an empty notice takes precedence over the startup snapshot (SeedTasks).
		r.running[n.Session] = n.TaskIDs
		r.mu.Unlock()
	case session.NoticeTaken:
		r.Take(n.Session, n.Turn, n.Text)
	case session.NoticeTurnEnd, session.NoticeEnded:
		r.mu.Lock()
		delete(r.now, n.Session)
		// What the turn did not take after all (it waits in its agent still): no turn's till the
		// next takes it, so this one's end leaves its call open.
		cs := r.open[n.Session]
		for i := range cs {
			if cs[i].Turn == n.Turn && cs[i].Input != "" && slices.Contains(n.Waiting, cs[i].Input) {
				cs[i].Turn = ""
				r.save(cs[i])
			}
		}
		r.mu.Unlock()
	case session.NoticeMessage, session.NoticeWriting, session.NoticeTool:
		if n.Turn != "" {
			r.mu.Lock()
			r.now[n.Session] = n.Turn
			r.mu.Unlock()
		}
	}
}

// SeedTasks fills in a NoticeCaught that preceded the relay's subscription. A notice
// received while the session state was being read already has the newer task list.
func (r *Router) SeedTasks(session string, running []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, seen := r.running[session]; !seen {
		r.running[session] = running
	}
}

// Now is the turn session's agent is at now; "" at rest.
func (r *Router) Now(session string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.now[session]
}

// WorkChannel returns the call Of selects for a turn that took a call (even across a
// restart) or a turn the agent began to report on a held call. It returns false at rest
// or when the agent starts a turn with no held call, even if it has a home channel.
func (r *Router) WorkChannel(session string) (Call, bool) {
	r.mu.Lock()
	turn := r.now[session]
	took := turn != "" && slices.Contains(r.took[session], turn)
	if !took && !slices.Contains(r.begun[session], turn) {
		took = slices.ContainsFunc(r.open[session], func(c Call) bool { return r.old[c.ID] && !c.Held && c.Turn != "" })
	}
	if !took && turn != "" {
		took = slices.ContainsFunc(r.open[session], func(c Call) bool { return c.Held })
	}
	r.mu.Unlock()
	if !took {
		return Call{}, false
	}
	return r.Of(session, turn)
}

// workCall is the latest of cs (in the order they were made) that turn took in the channel of
// the first it took.
func workCall(cs []Call, turn string) (Call, bool) {
	i := slices.IndexFunc(cs, func(c Call) bool { return c.Turn == turn })
	if i < 0 {
		return Call{}, false
	}
	ch := cs[i].Channel
	for j := len(cs) - 1; j > i; j-- {
		if cs[j].Turn == turn && cs[j].Channel == ch {
			return cs[j], true
		}
	}
	return cs[i], true
}

func last(l []string) []string { return l[max(0, len(l)-kept):] }

// Take: turn of session's agent took input (session.NoticeTaken). Its call, if it has one, is
// that turn's.
func (r *Router) Take(session, turn, input string) {
	if turn == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Contains(r.took[session], turn) {
		r.took[session] = last(append(r.took[session], turn))
	}
	cs := r.open[session]
	for i := range cs {
		if cs[i].Input == input && input != "" {
			cs[i].Turn = turn
			r.save(cs[i])
			return
		}
	}
	if input != "" {
		r.pending[input] = turn
	}
}

// Add makes a call: c's message is given to its session's agent now, as c.Input. Where its input
// was taken already, it is that turn's.
func (r *Router) Add(c Call) (Call, error) {
	c.Open = true
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.pending[c.Input]; ok && c.Input != "" {
		c.Turn = t
		delete(r.pending, c.Input)
	}
	id, err := r.st.AddCall(c)
	if err != nil {
		return c, err
	}
	c.ID = id
	r.open[c.Session] = append(r.open[c.Session], c)
	return c, nil
}

// Drop forgets call c: its message was not given after all.
func (r *Router) Drop(c Call) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.open[c.Session] = slices.DeleteFunc(r.open[c.Session], func(x Call) bool { return x.ID == c.ID })
	if err := r.st.DropCall(c.ID); err != nil {
		r.logf("route: call %d: %v", c.ID, err)
	}
}

// save keeps c as it is now; with r.mu held.
func (r *Router) save(c Call) {
	if err := r.st.SetCall(c); err != nil {
		r.logf("route: call %d: %v", c.ID, err)
	}
}

// waits: call c's input still waits in its session's queue (waiting: those a turn's end named),
// so no turn has taken it yet.
func (r *Router) waits(c Call, waiting []string) bool {
	if c.Input == "" || c.Turn != "" {
		return false
	}
	if slices.Contains(waiting, c.Input) {
		return true
	}
	_, state, ok := r.st.InputOf(c.Input)
	return ok && state != "sent"
}

// given: call c's input was given to its agent: a turn took it, or it is from before this
// process (old), held for its tasks, from before calls had an input, or its input is no longer
// kept (not waiting either).
func (r *Router) given(c Call) bool {
	if c.Turn != "" || r.old[c.ID] || c.Held || c.Input == "" {
		return true
	}
	_, _, ok := r.st.InputOf(c.Input)
	return !ok
}

// Of is the call turn of session's agent answers: where what it writes in that turn is written.
// The latest call that turn took; else, for a turn going on from before this process (not begun
// in it), the latest of the calls kept from then; else, for a turn its agent began itself (it
// took no input: a background task of its ended, a wake-up it set), the held call it reports on
// (Report), or its home channel (Home) as a call of no message. False: none, its words stay in
// its record.
func (r *Router) Of(session, turn string) (Call, bool) {
	r.mu.Lock()
	cs := slices.Clone(r.open[session])
	begun := slices.Contains(r.begun[session], turn)
	self := !slices.Contains(r.took[session], turn)
	running := r.running[session]
	r.mu.Unlock()
	if turn != "" {
		// Its words go to the channel that began it (its work channel), the latest call there: a
		// call of another channel that joined it (relay.Deliver) is answered with message.create.
		if c, ok := workCall(cs, turn); ok {
			return c, true
		}
		// Its calls closed meanwhile (words of it told late).
		if done, err := r.st.TurnCalls(session, turn); err == nil && len(done) > 0 {
			if c, ok := workCall(done, turn); ok {
				return c, true
			}
			return done[len(done)-1], true
		}
	}
	if !begun {
		r.mu.Lock()
		for i := len(cs) - 1; i >= 0; i-- {
			if r.old[cs[i].ID] && !cs[i].Held {
				r.mu.Unlock()
				return cs[i], true
			}
		}
		r.mu.Unlock()
	}
	if !self {
		return Call{}, false
	}
	if i := report(cs, running); i >= 0 {
		return cs[i], true
	}
	if r.Home != nil {
		if ch := r.Home(session); ch != "" {
			return Call{Session: session, Turn: turn, Channel: ch}, true
		}
	}
	return Call{}, false
}

// report is which of cs, held calls among them, a turn the agent began itself answers: the
// latest with a task that is over (running: those going on now),
// else the latest held; -1 with none held.
func report(cs []Call, running []string) int {
	at, n := -1, 0
	for i := range cs {
		if cs[i].Held {
			at, n = i, n+1
		}
	}
	if n < 2 {
		return at
	}
	for i := len(cs) - 1; i >= 0; i-- {
		if cs[i].Held && slices.ContainsFunc(cs[i].Tasks, func(t string) bool { return !slices.Contains(running, t) }) {
			return i
		}
	}
	return at
}

// Spoke: session's agent said something in channel in turn ("": with ir, of no turn known), its
// record at line to by then. It gives the line the stretch that led to it began at (nil: no call
// there; 0 is a line, that of a session called before its record had any), and the next begins at
// to. The calls there of another turn (one that ended, its end not looked at yet) are not spoken
// for.
func (r *Router) Spoke(session, turn, channel string, to int64) (from *int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cs := r.open[session]
	for i := range cs {
		c := &cs[i]
		if turn != "" && c.Turn != "" && c.Turn != turn && !c.Held && !r.old[c.ID] {
			continue
		}
		if c.Channel == channel {
			if from == nil || c.Line < *from {
				from = new(c.Line)
			}
			c.Spoke, c.Line = true, to
			r.save(*c)
		}
	}
	return from
}

// CloseOld closes session's old calls (kept from before this process, their input given by
// then), and gives them back: a turn of its agent began, and they were for one that ended while
// nobody listened (what this turn says is not their answer), or their missed reply was said.
func (r *Router) CloseOld(session string) []Call {
	return r.Close(session, func(c Call) bool { return r.old[c.ID] })
}

// Ended: turn of session's agent ended, running the background tasks that go on past it;
// background: tasks went on as it ended (late: none does now, over before this was looked at).
// The calls it took are over and given back, as are those from before this process and those
// of turns that ended before; one it took stays open, held, while tasks begun for it run:
// those running that no held call waits for are the latest taken call's (or, of a turn its
// agent began itself, the held call it answered). A held call with none left is over as a turn
// of the agent's own ends; as another ends it is waited out (wait: Sweep is due), the turn that
// reports it may yet come.
func (r *Router) Ended(session, turn string, running []string, background bool) (over []Call, wait bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	self := !slices.Contains(r.took[session], turn)
	late := background && len(running) == 0
	cs := r.open[session]
	answered := -1
	if self {
		answered = report(cs, running)
	}
	// Taken by this turn, or by one before it (its end not told); not by the next (an input
	// given as this one ended), nor waiting in the queue still.
	order := r.took[session]
	at := slices.Index(order, turn)
	took := func(c Call) bool {
		switch {
		case c.Held:
			return false
		case c.Turn == turn:
			return true
		case c.Turn != "":
			p := slices.Index(order, c.Turn)
			return p < 0 || (at >= 0 && p < at)
		}
		return r.given(c)
	}
	free := slices.Clone(running)
	fresh := -1
	for i := range cs {
		c := &cs[i]
		switch {
		case c.Held:
			// Of and Open can still be reading the previous task list.
			c.Tasks = slices.DeleteFunc(slices.Clone(c.Tasks), func(t string) bool { return !slices.Contains(running, t) })
			free = slices.DeleteFunc(free, func(t string) bool { return slices.Contains(c.Tasks, t) })
		case took(*c):
			fresh = i
		}
	}
	if (len(free) > 0 || late) && fresh >= 0 {
		cs[fresh].Held, cs[fresh].Tasks = true, free
	} else if len(free) > 0 && answered >= 0 {
		cs[answered].Tasks = append(cs[answered].Tasks, free...)
	}
	var stay []Call
	for _, c := range cs {
		switch {
		case c.Held && len(c.Tasks) > 0:
			r.idle[c.ID] = false
			stay = append(stay, c)
		case c.Held && (!self || late):
			wait = wait || !r.idle[c.ID]
			r.idle[c.ID] = true
			stay = append(stay, c)
		case c.Held || took(c):
			over = append(over, c)
			continue
		default:
			stay = append(stay, c)
			continue
		}
		r.save(c)
	}
	r.open[session] = stay
	r.closed(over)
	return over, wait
}

// closed keeps calls over as closed; with r.mu held.
func (r *Router) closed(over []Call) {
	for i := range over {
		over[i].Open = false
		delete(r.old, over[i].ID)
		delete(r.idle, over[i].ID)
		r.save(over[i])
	}
}

// Close closes those of session's open calls that closes says are over, and gives them back.
func (r *Router) Close(session string, closes func(Call) bool) []Call {
	r.mu.Lock()
	defer r.mu.Unlock()
	var over, stay []Call
	for _, c := range r.open[session] {
		if closes(c) {
			over = append(over, c)
		} else {
			stay = append(stay, c)
		}
	}
	r.open[session] = stay
	r.closed(over)
	return over
}

// Lapsed: one of session's held calls has none of its tasks among running, and was not known
// so before: Sweep is due.
func (r *Router) Lapsed(session string, running []string) (due bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.open[session] {
		if c.Held && !r.idle[c.ID] && !slices.ContainsFunc(c.Tasks, func(t string) bool { return slices.Contains(running, t) }) {
			r.idle[c.ID], due = true, true
		}
	}
	return due
}

// Sweep closes session's held calls being waited out (Lapsed, Ended) whose tasks are none of
// running: one stopped, its process gone, one whose end the agent said nothing of.
func (r *Router) Sweep(session string, running []string) []Call {
	return r.Close(session, func(c Call) bool {
		return c.Held && r.idle[c.ID] && !slices.ContainsFunc(c.Tasks, func(t string) bool { return slices.Contains(running, t) })
	})
}

// Holds: session has a call held for its background tasks.
func (r *Router) Holds(session string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.open[session], func(c Call) bool { return c.Held })
}

// Queued are the inputs of session's open calls that wait in its queue still: no turn took them.
func (r *Router) Queued(session string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, c := range r.open[session] {
		if !c.Held && r.waits(c, nil) {
			out = append(out, c.Input)
		}
	}
	return out
}

// Current is the channel session's agent works for now: that of its latest open call; "" none.
func (r *Router) Current(session string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	cs := r.open[session]
	if len(cs) == 0 {
		return ""
	}
	return cs[len(cs)-1].Channel
}

// In: session's agent has a call open in channel ch.
func (r *Router) In(session, ch string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.open[session], func(c Call) bool { return c.Channel == ch })
}

// Olds are the sessions with a call kept from before this process, or one held for background
// tasks, which may have ended meanwhile (missed replies).
func (r *Router) Olds() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for id, cs := range r.open {
		if slices.ContainsFunc(cs, func(c Call) bool { return r.old[c.ID] || c.Held }) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// Stale makes session's held calls with none of their tasks among running old ones: kept from
// before this process, their tasks over while nobody listened, and so the turn that told of them.
func (r *Router) Stale(session string, running []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cs := r.open[session]
	for i := range cs {
		c := &cs[i]
		if _, observed := r.idle[c.ID]; !c.Held || observed {
			continue
		}
		if slices.ContainsFunc(c.Tasks, func(t string) bool { return slices.Contains(running, t) }) {
			r.idle[c.ID] = false
			continue
		}
		c.Held, c.Tasks = false, nil
		r.old[c.ID] = true
		r.save(*c)
	}
}

// Missed is session's latest old call (kept from before this process, not held): the one a reply
// written while nobody listened answers.
func (r *Router) Missed(session string) (Call, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c := r.latestOldLocked(session); c != nil {
		return *c, true
	}
	return Call{}, false
}

func (r *Router) latestOldLocked(session string) *Call {
	if len(r.old) != 0 {
		cs := r.open[session]
		for i := len(cs) - 1; i >= 0; i-- {
			if r.old[cs[i].ID] && !cs[i].Held {
				return &cs[i]
			}
		}
	}
	return nil
}

// HasOld reports whether session has a call whose turn may have ended during restart.
func (r *Router) HasOld(session string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.latestOldLocked(session) != nil
}

// HoldOld: session's agent is at rest with tasks running, and its latest old call (Missed) is
// held for those of them no held call waits for: the turn that took it ended as they ran, its
// end missed (Ended). False: none such, or a turn began in this process (it closes the old ones).
func (r *Router) HoldOld(session string, tasks []string) (Call, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.latestOldLocked(session)
	if c == nil || len(r.begun[session]) != 0 {
		return Call{}, false
	}
	free := slices.Clone(tasks)
	for _, held := range r.open[session] {
		if held.Held {
			free = slices.DeleteFunc(free, func(id string) bool { return slices.Contains(held.Tasks, id) })
		}
	}
	if len(free) == 0 {
		return Call{}, false
	}
	c.Held, c.Tasks = true, free
	delete(r.old, c.ID)
	r.idle[c.ID] = false
	r.save(*c)
	return *c, true
}

// Recovered advances just the recovered call. Live words may already have moved it further.
func (r *Router) Recovered(call Call, to int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cs := r.open[call.Session]
	for i := range cs {
		if c := &cs[i]; c.ID == call.ID {
			c.Spoke, c.Line = true, max(c.Line, to)
			r.save(*c)
			return
		}
	}
}

// CloseAnswered closes session's open calls that are not held: its agent ended its turn itself
// with nothing to say (ir's interrupt of its own session).
func (r *Router) CloseAnswered(session string) []Call {
	return r.Close(session, func(c Call) bool { return !c.Held })
}

// Open are session's open calls, in the order made.
func (r *Router) Open(session string) []Call {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.open[session])
}
