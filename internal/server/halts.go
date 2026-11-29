package server

import "sync"

// halts are why each session's last turn failed, as its agent told it (session.Notice.Failed:
// every agent but Claude, whose record has it): kept till its next turn begins. (Who stopped a
// turn is stoppedBy.)
type halts struct {
	mu sync.Mutex
	// failed: session: why its turn failed, as its agent told it.
	failed map[string]string
}

// fail: session id's turn just over failed, why ("" it did not).
func (h *halts) fail(id, why string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if why == "" {
		delete(h.failed, id)
		return
	}
	if h.failed == nil {
		h.failed = map[string]string{}
	}
	h.failed[id] = why
}

// why is why session id's last turn failed, as its agent told it; "" it did not, or it is not told.
func (h *halts) why(id string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.failed[id]
}

// over: session id's next turn began.
func (h *halts) over(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.failed, id)
}
