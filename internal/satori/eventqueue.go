package satori

// eventQueue grows with demand. Once full, a new event reuses the oldest slot.
type eventQueue struct {
	slots   []entry
	head, n int
}

func (q *eventQueue) at(i int) *entry { return &q.slots[(q.head+i)%len(q.slots)] }

func (q *eventQueue) pop() {
	q.slots[q.head] = entry{}
	q.head = (q.head + 1) % len(q.slots)
	q.n--
}

func (q *eventQueue) push(e entry) {
	if q.n == KeepMax {
		q.pop()
	}
	if q.n == len(q.slots) {
		slots := make([]entry, min(KeepMax, max(16, 2*q.n)))
		n := copy(slots, q.slots[q.head:])
		copy(slots[n:], q.slots[:q.head])
		q.slots, q.head = slots, 0
	}
	*q.at(q.n) = e
	q.n++
}

// remove drops a superseded live update in the last 64 events.
func (q *eventQueue) remove(i int) {
	for ; i+1 < q.n; i++ {
		*q.at(i) = *q.at(i + 1)
	}
	q.n--
	*q.at(q.n) = entry{}
}
