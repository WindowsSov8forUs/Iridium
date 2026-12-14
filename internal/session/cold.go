package session

import "time"

const recordIdle = 30 * time.Minute

// trimRecord releases the index, the blocks and the Hub's serialized copy.
// Keep end, tailFrom and said for an unchanged list and a lazy read on reopen.
func (h *Hosted) trimRecord(now time.Time) {
	h.pubMu.Lock()
	defer h.pubMu.Unlock()
	// Draft filters can read session state under the hub lock. Take mu inside
	// the callback in the same order and check again for a concurrent start.
	h.m.o.Hub.EvictUnwatched("session:"+h.id, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.live || h.starting || h.restarting || !h.caught.Load() || len(h.tasks) > 0 || len(h.asks) > 0 {
			return false
		}
		if h.file == nil || now.Sub(h.recordUsed) < recordIdle {
			return false
		}
		h.file, h.tail = nil, nil
		return true
	}, "context:"+h.id)
}
