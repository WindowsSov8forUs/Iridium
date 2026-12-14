package hub

// EvictUnwatched releases a rebuildable state without sending a deletion.
// Subscribe and SetKeys take the same lock, so a reader either retains the
// original state or gets a fresh snapshot from Provide. Release runs under
// the hub lock and must not call back into the hub.
func (h *Hub) EvictUnwatched(key string, release func() bool, related ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.wants[key] {
			return
		}
		for _, k := range related {
			if s.wants[k] {
				return
			}
		}
	}
	if release() {
		delete(h.states, key)
	}
}
