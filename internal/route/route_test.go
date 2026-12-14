package route

import (
	"slices"
	"sync"
	"testing"

	"github.com/kumoSleeping/iridium/internal/session"
)

// fake is a Store in memory. inputs: by input id, its state in the queue ("sent" once given).
type fake struct {
	mu     sync.Mutex
	n      int64
	calls  []Call
	inputs map[string]string
}

func (f *fake) AddCall(c Call) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	c.ID = f.n
	f.calls = append(f.calls, c)
	return c.ID, nil
}

func (f *fake) SetCall(c Call) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.calls {
		if f.calls[i].ID == c.ID {
			f.calls[i] = c
		}
	}
	return nil
}

func (f *fake) DropCall(id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = slices.DeleteFunc(f.calls, func(c Call) bool { return c.ID == id })
	return nil
}

func (f *fake) OpenCalls() ([]Call, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Call
	for _, c := range f.calls {
		if c.Open {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fake) TurnCalls(session, turn string) ([]Call, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Call
	for _, c := range f.calls {
		if c.Session == session && c.Turn == turn && turn != "" {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fake) InputOf(id string) (string, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.inputs[id]
	return "s", st, ok
}

func newFake() *fake { return &fake{inputs: map[string]string{}} }

// begin: turn of s begins and takes input ("" none: one its agent began itself).
func begin(r *Router, turn, input string) {
	r.Watch(session.Notice{Session: "s", Kind: session.NoticeTurnStart, Turn: turn})
	if input != "" {
		r.Watch(session.Notice{Session: "s", Kind: session.NoticeTaken, Turn: turn, Text: input})
	}
}

func add(t *testing.T, r *Router, c Call) Call {
	t.Helper()
	c.Session = "s"
	got, err := r.Add(c)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// A call is bound to the turn that took its input, made before or after it was taken; that
// turn's words go where it was called, closed or not; a turn that took no call's input has no
// place, its agent's own has its home.
func TestOf(t *testing.T) {
	r := New(newFake())
	r.Home = func(s string) string { return "home" }
	add(t, r, Call{Channel: "a", Seq: 1, Input: "i1"})
	begin(r, "T1", "i1")
	if c, ok := r.Of("s", "T1"); !ok || c.Channel != "a" || c.Turn != "T1" {
		t.Fatalf("T1: %+v %v", c, ok)
	}
	// Taken before its call was made (the input given as SendAs returned).
	begin(r, "T2", "i2")
	add(t, r, Call{Channel: "b", Seq: 2, Input: "i2"})
	if c, ok := r.Of("s", "T2"); !ok || c.Channel != "b" {
		t.Fatalf("T2: %+v %v", c, ok)
	}
	if c, ok := r.WorkChannel("s"); !ok || c.Channel != "b" {
		t.Fatalf("working: %+v %v", c, ok)
	}
	// Closed: its words told late still go there.
	r.Ended("s", "T1", nil, false)
	if c, ok := r.Of("s", "T1"); !ok || c.Channel != "a" || c.Open {
		t.Fatalf("T1 closed: %+v %v", c, ok)
	}
	// A turn that took an input no call was made for: nowhere.
	begin(r, "T3", "typed")
	if c, ok := r.Of("s", "T3"); ok {
		t.Fatalf("T3: %+v", c)
	}
	// One its agent began itself: home, as a call of no message.
	begin(r, "T4", "")
	if c, ok := r.Of("s", "T4"); !ok || c.Channel != "home" || c.Seq != 0 {
		t.Fatalf("T4: %+v %v", c, ok)
	}
	r.Home = nil
	if _, ok := r.Of("s", "T4"); ok {
		t.Fatal("T4 with no home")
	}
}

// The calls open as a process ends are read back by the next; those whose input was given are
// old: a turn not begun in this process (one going on from before) answers the latest, a turn
// begun in it none, and they close as it begins.
func TestOld(t *testing.T) {
	f := newFake()
	f.inputs["i1"], f.inputs["i2"] = "sent", "queued"
	r := New(f)
	add(t, r, Call{Channel: "a", Seq: 1, Input: "i1", Line: 10})
	add(t, r, Call{Channel: "b", Seq: 2, Input: "i2"})
	r = New(f)
	if c, ok := r.Missed("s"); !ok || c.Channel != "a" {
		t.Fatalf("missed: %+v %v", c, ok)
	}
	if olds := r.Olds(); !slices.Equal(olds, []string{"s"}) {
		t.Fatalf("olds: %v", olds)
	}
	if c, ok := r.Of("s", "before"); !ok || c.Channel != "a" {
		t.Fatalf("a turn from before: %+v %v", c, ok)
	}
	if q := r.Queued("s"); !slices.Equal(q, []string{"i2"}) {
		t.Fatalf("queued: %v", q)
	}
	begin(r, "N1", "")
	if c, ok := r.Of("s", "N1"); ok {
		t.Fatalf("a turn of this process: %+v", c)
	}
	if over := r.CloseOld("s"); len(over) != 1 || over[0].Channel != "a" {
		t.Fatalf("closed: %+v", over)
	}
	if open := r.Open("s"); len(open) != 1 || open[0].Channel != "b" {
		t.Fatalf("open: %+v", open)
	}
}

// Spoke: the stretch of the record since it was called there or last spoke there; only the
// turn's calls are spoken for. From line 0 is a line; where it was not called, nothing.
func TestSpoke(t *testing.T) {
	f := newFake()
	r := New(f)
	add(t, r, Call{Channel: "c1", Seq: 1, Input: "i1", Line: 0})
	begin(r, "T1", "i1")
	add(t, r, Call{Channel: "c1", Seq: 4, Input: "i2", Line: 20})
	begin(r, "T2", "i2")
	if from := r.Spoke("s", "T2", "c1", 30); from == nil || *from != 20 {
		t.Fatalf("T2 from %v", from)
	}
	if from := r.Spoke("s", "T1", "c1", 40); from == nil || *from != 0 {
		t.Fatalf("T1 from %v", from)
	}
	if from := r.Spoke("s", "T2", "c1", 50); from == nil || *from != 30 {
		t.Fatalf("T2 again from %v", from)
	}
	if from := r.Spoke("s", "", "c2", 60); from != nil {
		t.Fatalf("not called there: from %v", from)
	}
	// Kept: a new process reads where each was.
	r = New(f)
	if from := r.Spoke("s", "", "c1", 70); from == nil || *from != 40 {
		t.Fatalf("after a restart: from %v", from)
	}
	for _, c := range r.Open("s") {
		if !c.Spoke || c.Line != 70 {
			t.Fatalf("not spoken: %+v", c)
		}
	}
}

// A turn's end closes the calls it took and those of turns before it, not one the next turn took
// already (an input given as it ended), nor one still waiting in the queue.
func TestEndedNotTheNext(t *testing.T) {
	f := newFake()
	f.inputs["i3"] = "queued"
	r := New(f)
	add(t, r, Call{Channel: "a", Seq: 1, Input: "i1"})
	begin(r, "T1", "i1")
	add(t, r, Call{Channel: "a", Seq: 2, Input: "i2"})
	r.Take("s", "T2", "i2")
	add(t, r, Call{Channel: "a", Seq: 3, Input: "i3"})
	over, _ := r.Ended("s", "T1", nil, false)
	if len(over) != 1 || over[0].Seq != 1 {
		t.Fatalf("over: %+v", over)
	}
	if open := r.Open("s"); len(open) != 2 || open[0].Seq != 2 || open[1].Seq != 3 {
		t.Fatalf("open: %+v", open)
	}
	if f.calls[0].Open {
		t.Fatalf("not kept closed: %+v", f.calls[0])
	}
	// Dropped: not given after all.
	r.Drop(r.Open("s")[1])
	if open := r.Open("s"); len(open) != 1 || len(f.calls) != 2 {
		t.Fatalf("dropped: %+v %+v", open, f.calls)
	}
}

// Held calls, turn by turn: one a turn took stays open while tasks begun in it run, and the turns
// its agent begins itself report on it.
func TestHeld(t *testing.T) {
	f := newFake()
	r := New(f)
	run := func(ts ...string) {
		r.Watch(session.Notice{Session: "s", Kind: session.NoticeTasks, TaskIDs: ts})
	}
	held := func(i int) Call { return r.Open("s")[i] }
	add(t, r, Call{Channel: "a", Seq: 1, Input: "i1", Ir: "far", Spoke: true})
	begin(r, "T1", "i1")
	// The turn that took it ends with a task running: held, nothing over.
	over, wait := r.Ended("s", "T1", []string{"t1"}, false)
	if len(over) != 0 || wait || !held(0).Held || !slices.Equal(held(0).Tasks, []string{"t1"}) {
		t.Fatalf("held: over %v wait %v calls %+v", over, wait, r.Open("s"))
	}
	if !r.Holds("s") {
		t.Fatal("holds none")
	}
	r.Watch(session.Notice{Session: "s", Kind: session.NoticeTurnEnd, Turn: "T1"})
	if c, ok := r.WorkChannel("s"); ok {
		t.Fatalf("at rest with a held call: %+v", c)
	}
	// A turn that took an input answers no held call; one of the agent's own does.
	run("t1")
	begin(r, "T2", "typed")
	if c, ok := r.WorkChannel("s"); ok {
		t.Fatalf("typed input inherited a held call: %+v", c)
	}
	if c, ok := r.Of("s", "T2"); ok {
		t.Fatalf("a turn with an input answers the held call %+v", c)
	}
	r.Ended("s", "T2", []string{"t1"}, false)
	run()
	begin(r, "T3", "")
	if c, ok := r.WorkChannel("s"); !ok || c.Ir != "far" {
		t.Fatalf("report lost its caller: %+v %v", c, ok)
	}
	if c, ok := r.Of("s", "T3"); !ok || c.Channel != "a" {
		t.Fatalf("its own turn answers %+v %v", c, ok)
	}
	if over, _ := r.Ended("s", "T3", []string{"t1"}, false); len(over) != 0 {
		t.Fatalf("its own turn, the task on: over %+v", over)
	}
	// Another call taken, its turn with a task of its own.
	add(t, r, Call{Channel: "b", Seq: 2, Input: "i2"})
	run("t1")
	begin(r, "T4", "i2")
	if c, ok := r.Of("s", "T4"); !ok || c.Channel != "b" {
		t.Fatalf("the turn that took the second answers %+v %v", c, ok)
	}
	over, wait = r.Ended("s", "T4", []string{"t1", "t2"}, false)
	if len(over) != 0 || wait || !slices.Equal(held(1).Tasks, []string{"t2"}) || !slices.Equal(held(0).Tasks, []string{"t1"}) {
		t.Fatalf("two held: over %v calls %+v", over, r.Open("s"))
	}
	// A third, with no task of its own: over as its turn ends, the held ones kept.
	add(t, r, Call{Channel: "b", Seq: 3, Input: "i3"})
	begin(r, "T5", "i3")
	over, _ = r.Ended("s", "T5", []string{"t1", "t2"}, false)
	if len(over) != 1 || over[0].Seq != 3 || len(r.Open("s")) != 2 {
		t.Fatalf("the third: over %+v calls %+v", over, r.Open("s"))
	}
	// The first's task over: the agent's own turn answers the first, not the later held one.
	run("t2")
	begin(r, "T6", "")
	if c, ok := r.WorkChannel("s"); !ok || c.Ir != "far" || c.Channel != "a" {
		t.Fatalf("report for t1 routed to %+v %v", c, ok)
	}
	if c, ok := r.Of("s", "T6"); !ok || c.Channel != "a" {
		t.Fatalf("with t1 over its own turn answers %+v %v", c, ok)
	}
	// That turn starts a task of its own: the call it answered waits for it.
	over, wait = r.Ended("s", "T6", []string{"t2", "t3"}, false)
	if len(over) != 0 || wait || !slices.Equal(held(0).Tasks, []string{"t3"}) {
		t.Fatalf("a task begun in its own turn: over %v calls %+v", over, r.Open("s"))
	}
	// t2 over within a turn that took an input: its call is waited out, not closed.
	add(t, r, Call{Channel: "c", Seq: 4, Input: "i4"})
	begin(r, "T7", "i4")
	over, wait = r.Ended("s", "T7", []string{"t3"}, false)
	if len(over) != 1 || over[0].Seq != 4 || !wait || len(r.Open("s")) != 2 {
		t.Fatalf("over in another turn: over %+v wait %v calls %+v", over, wait, r.Open("s"))
	}
	// Known already: not due again.
	if r.Lapsed("s", []string{"t3"}) {
		t.Fatal("due twice")
	}
	// The agent's own turn ends: the one with no task left is over, the other kept.
	begin(r, "T8", "")
	over, _ = r.Ended("s", "T8", []string{"t3"}, false)
	if len(over) != 1 || over[0].Channel != "b" || len(r.Open("s")) != 1 {
		t.Fatalf("its own turn's end: over %+v calls %+v", over, r.Open("s"))
	}
	// t3 over while it rests: due once, swept.
	if !r.Lapsed("s", nil) || r.Lapsed("s", nil) {
		t.Fatal("a held call with no task left is due once")
	}
	if over := r.Sweep("s", nil); len(over) != 1 || len(r.Open("s")) != 0 {
		t.Fatalf("swept: over %+v calls %+v", over, r.Open("s"))
	}

	// Tasks ran as the turn ended and none does by the time it is looked at: held all the same,
	// waited out; the agent's own turn then answers it and closes it.
	add(t, r, Call{Channel: "a", Seq: 5, Input: "i5"})
	begin(r, "T9", "i5")
	over, wait = r.Ended("s", "T9", nil, true)
	if len(over) != 0 || !wait || !held(0).Held {
		t.Fatalf("late: over %v wait %v calls %+v", over, wait, r.Open("s"))
	}
	run()
	begin(r, "T10", "")
	if c, ok := r.Of("s", "T10"); !ok || c.Seq != 5 {
		t.Fatalf("late: its own turn answers %+v %v", c, ok)
	}
	if over, _ = r.Ended("s", "T10", nil, false); len(over) != 1 {
		t.Fatalf("late: over %+v", over)
	}
	// A call not yet taken is no turn's: kept, never held.
	f.inputs["i6"] = "queued"
	add(t, r, Call{Channel: "a", Seq: 6, Input: "i6"})
	begin(r, "T11", "other")
	over, _ = r.Ended("s", "T11", []string{"t9"}, false)
	if len(over) != 0 || held(0).Held {
		t.Fatalf("not taken: over %v calls %+v", over, r.Open("s"))
	}
}

// Held calls from before this process with their tasks over meanwhile are old: the missed reply
// is looked for them.
func TestStale(t *testing.T) {
	f := newFake()
	r := New(f)
	add(t, r, Call{Channel: "a", Seq: 1, Held: true, Tasks: []string{"gone"}})
	add(t, r, Call{Channel: "a", Seq: 2, Held: true, Tasks: []string{"on"}})
	r = New(f)
	if _, ok := r.Missed("s"); ok {
		t.Fatal("a held call is missed")
	}
	r.Stale("s", []string{"on"})
	if c, ok := r.Missed("s"); !ok || c.Seq != 1 || c.Held {
		t.Fatalf("stale: %+v %v", c, ok)
	}
}

// Two messages wait in the agent as its turn is interrupted, and one still as the next is
// interrupted too: each end lets go of what its turn did not take, the turn that begins next
// takes it, and what that turn took is over with it.
func TestInterruptedTwice(t *testing.T) {
	f := newFake()
	f.inputs["x"], f.inputs["y"] = "sent", "sent"
	r := New(f)
	add(t, r, Call{Channel: "a", Seq: 1, Input: "i1"})
	begin(r, "T1", "i1")
	add(t, r, Call{Channel: "a", Seq: 2, Input: "x"})
	add(t, r, Call{Channel: "b", Seq: 3, Input: "y"})
	taken := func(turn string, inputs ...string) {
		for _, in := range inputs {
			r.Watch(session.Notice{Session: "s", Kind: session.NoticeTaken, Turn: turn, Text: in})
		}
	}
	end := func(turn string, waiting ...string) []Call {
		r.Watch(session.Notice{Session: "s", Kind: session.NoticeTurnEnd, Turn: turn, Waiting: waiting})
		over, _ := r.Ended("s", turn, nil, false)
		return over
	}
	taken("T1", "x", "y") // sent as T1 ran: told taken then
	if over := end("T1", "x", "y"); len(over) != 1 || over[0].Input != "i1" {
		t.Fatalf("over with T1: %+v", over)
	}
	taken("T2", "x", "y") // told again after the end: the next turn's
	r.Watch(session.Notice{Session: "s", Kind: session.NoticeTurnStart, Turn: "T2"})
	if c, ok := r.WorkChannel("s"); !ok || c.Channel != "a" || c.Seq != 2 {
		t.Fatalf("T2 works for: %+v %v", c, ok)
	}
	if over := end("T2", "y"); len(over) != 1 || over[0].Input != "x" {
		t.Fatalf("over with T2: %+v", over)
	}
	taken("T3", "y")
	r.Watch(session.Notice{Session: "s", Kind: session.NoticeTurnStart, Turn: "T3"})
	if c, ok := r.WorkChannel("s"); !ok || c.Channel != "b" || c.Seq != 3 {
		t.Fatalf("T3 works for: %+v %v", c, ok)
	}
	if over := end("T3"); len(over) != 1 || over[0].Input != "y" {
		t.Fatalf("over with T3: %+v", over)
	}
}

// A turn going on across a restart, its id new since (session.Turns), works for the call it
// took before: told none yet, and as it goes on, another Iridium's call (Ir) still the turn's,
// where its ir goes (server.calledAt). One begun in this process works for none of them; an old
// call taken by no turn (its input given, no take seen) makes no turn its own.
func TestWorkAcrossRestart(t *testing.T) {
	f := newFake()
	f.inputs["i1"] = "sent"
	r := New(f)
	add(t, r, Call{Channel: "a", Seq: 1, Input: "i1", Ir: "far"})
	begin(r, "T1", "i1")
	r.Reopen()
	if c, ok := r.WorkChannel("s"); !ok || c.Ir != "far" || c.Channel != "a" {
		t.Fatalf("told nothing since: %+v %v", c, ok)
	}
	r.Watch(session.Notice{Session: "s", Kind: session.NoticeTool, Turn: "R1"})
	if c, ok := r.WorkChannel("s"); !ok || c.Ir != "far" {
		t.Fatalf("going on as R1: %+v %v", c, ok)
	}
	// Over: closed with it, nothing left to work for.
	r.Watch(session.Notice{Session: "s", Kind: session.NoticeTurnEnd, Turn: "R1"})
	r.Ended("s", "R1", nil, false)
	if c, ok := r.WorkChannel("s"); ok {
		t.Fatalf("at rest: %+v", c)
	}

	f2 := newFake()
	f2.inputs["i1"] = "sent"
	r = New(f2)
	add(t, r, Call{Channel: "a", Seq: 1, Input: "i1", Ir: "far"})
	begin(r, "T1", "i1")
	r.Reopen()
	begin(r, "N1", "")
	if c, ok := r.WorkChannel("s"); ok {
		t.Fatalf("a turn of this process: %+v", c)
	}

	f3 := newFake()
	f3.inputs["i1"] = "sent"
	r = New(f3)
	add(t, r, Call{Channel: "a", Seq: 1, Input: "i1", Ir: "far"})
	r.Reopen()
	if c, ok := r.WorkChannel("s"); ok {
		t.Fatalf("taken by no turn: %+v", c)
	}

	// After replay only t2 is still running. The report is for the earlier call, a.
	r = New(newFake())
	a := add(t, r, Call{Channel: "a", Seq: 1, Ir: "far", Turn: "T1", Held: true, Tasks: []string{"t1"}})
	add(t, r, Call{Channel: "b", Seq: 2, Turn: "T2", Held: true, Tasks: []string{"t2"}})
	r.Reopen()
	r.Watch(session.Notice{Session: "s", Kind: session.NoticeCaught, TaskIDs: []string{"t2"}})
	if c, ok := r.WorkChannel("s"); ok {
		t.Fatalf("at rest after reopening a held call: %+v", c)
	}
	begin(r, "N1", "")
	if c, ok := r.Of("s", "N1"); !ok || c.ID != a.ID {
		t.Errorf("reply after restart: %+v %v", c, ok)
	}
	if c, ok := r.WorkChannel("s"); !ok || c.ID != a.ID || c.Ir != "far" {
		t.Fatalf("work channel after restart: %+v %v", c, ok)
	}
}
