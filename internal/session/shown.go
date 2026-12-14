package session

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/store"
)

// The shown marker (store/shown.go; the user's decision, 2026-11-05): a hosted session carries
// one from the moment Iridium makes it, and again whenever its agent begins a turn or is sent a
// message. Archiving takes it off and stops the agent, as idle reaping does.

// visibility is every marker; none on a store error (all hidden would be wrong, all shown too:
// the list is the store's to say).
func (m *Manager) visibility() store.Visibility {
	v, err := m.o.Store.Visibility()
	if err != nil {
		m.o.Logf("session: shown markers: %v", err)
		return store.Visibility{}
	}
	return v
}

// keys are the ids session h's marker may be under: Iridium's, and the agent's own where it is
// another (Codex's thread).
func (h *Hosted) keys() []string {
	if as := h.discoveredAs(); as != h.id {
		return []string{h.id, as}
	}
	return []string{h.id}
}

// shownIn says whether h carries the marker under either of its ids.
func (h *Hosted) shownIn(v store.Visibility) bool {
	for _, k := range h.keys() {
		if v.Shown(string(h.meta.Agent), k) {
			return true
		}
	}
	return false
}

// shown says whether h carries the marker now, asking the store of its own ids only.
func (h *Hosted) shown() bool {
	for _, k := range h.keys() {
		if r, ok, err := h.m.o.Store.ShownRow(string(h.meta.Agent), k); err == nil && ok && r.Shown {
			return true
		}
	}
	return false
}

func (h *Hosted) showKeys() []store.ShowKey {
	var keys []store.ShowKey
	for _, id := range h.keys() {
		keys = append(keys, store.ShowKey{Agent: string(h.meta.Agent), Session: id})
	}
	return keys
}

// show sets the marker on activity, reporting whether the session came out of the archive.
func (h *Hosted) show() bool {
	changed, err := h.m.o.Store.ShowAll(h.showKeys())
	if err != nil {
		h.logf("showing it: %v", err)
	}
	return changed
}

// restore sets all markers before publishing any restored session. Take the
// locks in ID order so two overlapping trees can be restored concurrently.
func (m *Manager) restore(ids []string) error {
	var keys []store.ShowKey
	var hosted []*Hosted
	for _, id := range ids {
		h, err := m.get(id)
		if err != nil {
			h = m.byAgentID(id)
		}
		if h != nil {
			hosted = append(hosted, h)
			keys = append(keys, h.showKeys()...)
		} else if s, _, ok := m.found(id); ok {
			keys = append(keys, store.ShowKey{Agent: string(s.Agent), Session: id})
		} else {
			return ErrNotFound
		}
	}
	slices.SortFunc(hosted, func(a, b *Hosted) int { return cmp.Compare(a.id, b.id) })
	hosted = slices.Compact(hosted)
	for _, h := range hosted {
		h.shownMu.Lock()
	}
	_, err := m.o.Store.ShowAll(keys)
	for _, h := range hosted {
		if err == nil {
			h.hidProc.Store(0)
		}
		h.shownMu.Unlock()
	}
	if err != nil {
		return err
	}
	m.Refresh(ids)
	return nil
}

// shownLater: activity of h's. The marker is set, and if that brought it back from the archive,
// its state and the list say so.
func (h *Hosted) shownLater() {
	seq := h.hidSeq.Load()
	go func() {
		h.shownMu.Lock()
		// Archived since this was asked: that is the later word (a session archived right as its
		// first message went came back out of the archive).
		changed := h.hidSeq.Load() == seq && h.show()
		h.shownMu.Unlock()
		if changed {
			h.publish()
			h.m.publishList()
		}
	}()
}

// ArchiveBatch archives or restores all ids in one store transaction and one list refresh,
// stopping live hosted agents concurrently instead of serially.
func (m *Manager) ArchiveBatch(ctx context.Context, ids []string, on bool) error {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(ids))
	uniq := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" && !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	if len(uniq) == 0 {
		return nil
	}
	if !on {
		return m.restore(uniq)
	}
	type hostedItem struct {
		h     *Hosted
		live  bool
		proc  int
		quiet int64
	}
	var hosted []hostedItem
	hostedSeen := make(map[string]bool)
	items := make([]store.HideItem, 0, len(uniq))
	quietHorizon := time.Now().Add(2*m.o.Config.StopGrace.D() + 15*time.Second).UnixMilli()
	for _, id := range uniq {
		h, err := m.get(id)
		if err != nil {
			h = m.byAgentID(id)
		}
		if h != nil {
			if hostedSeen[h.id] {
				continue
			}
			hostedSeen[h.id] = true
			h.mu.Lock()
			live, proc := h.live, h.proc
			h.mu.Unlock()
			quiet := int64(0)
			if live {
				quiet = quietHorizon
			}
			size := int64(0)
			if f := h.transcript(); f != nil {
				size, _ = f.Size()
			}
			hosted = append(hosted, hostedItem{h: h, live: live, proc: proc, quiet: quiet})
			for _, k := range h.keys() {
				items = append(items, store.HideItem{Agent: string(h.meta.Agent), Session: k, Size: size, QuietUntil: quiet})
			}
			continue
		}
		s, f, ok := m.found(id)
		if !ok {
			return ErrNotFound
		}
		size, _ := m.sizeOf(id)
		if f != nil && s.Computer == "" {
			size, _ = f.Size()
		}
		items = append(items, store.HideItem{Agent: string(s.Agent), Session: id, Size: size})
	}
	// Lock hosted sessions in ID order so overlapping batch archives cannot deadlock.
	slices.SortFunc(hosted, func(a, b hostedItem) int { return cmp.Compare(a.h.id, b.h.id) })
	for _, it := range hosted {
		it.h.shownMu.Lock()
	}
	for _, it := range hosted {
		it.h.hidSeq.Add(1)
		if it.live {
			it.h.hidProc.Store(int64(it.proc))
		}
	}
	err := m.o.Store.HideAll(items)
	for _, it := range hosted {
		if err == nil {
			it.h.mu.Lock()
			it.h.recordUsed = time.Time{}
			it.h.mu.Unlock()
		}
		it.h.shownMu.Unlock()
	}
	if err != nil {
		return err
	}
	m.Refresh(uniq)
	var live []*Hosted
	for _, it := range hosted {
		if it.live {
			live = append(live, it.h)
		}
	}
	if len(live) == 0 {
		return nil
	}
	const stopWorkers = 8
	sem := make(chan struct{}, stopWorkers)
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var stopErr error
	for _, h := range live {
		m.o.Logf("session %s: archived, stopping its agent", h.id)
		wg.Add(1)
		sem <- struct{}{}
		go func(h *Hosted) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := h.stop(ctx); err != nil {
				errMu.Lock()
				if stopErr == nil {
					stopErr = err
				}
				errMu.Unlock()
			}
		}(h)
	}
	wg.Wait()
	return stopErr
}

// SetArchived archives session id (on: its marker taken off, how far its transcript goes noted,
// a hosted one's agent stopped) or brings it back from the archive (its marker set).
func (m *Manager) SetArchived(ctx context.Context, id string, on bool) error {
	return m.ArchiveBatch(ctx, []string{id}, on)
}

// hide takes h's marker off under each of its ids, noting its transcript's size.
func (h *Hosted) hide(quietUntil int64) error {
	size := int64(0)
	if f := h.transcript(); f != nil {
		size, _ = f.Size()
	}
	for _, k := range h.keys() {
		if err := h.m.o.Store.Hide(string(h.meta.Agent), k, size, quietUntil); err != nil {
			return err
		}
	}
	// An archived record is eligible at the next sweep unless read again.
	h.mu.Lock()
	h.recordUsed = time.Time{}
	h.mu.Unlock()
	return nil
}

// endedHidden: h's agent ended while h is archived: what it wrote ending is noted as seen.
func (h *Hosted) endedHidden() {
	// With a bringing back kept out meanwhile: seen hidden, then brought back, it was hidden again.
	h.shownMu.Lock()
	defer h.shownMu.Unlock()
	if h.shown() {
		return
	}
	if err := h.hide(0); err != nil {
		h.logf("noting its size: %v", err)
	}
}

// sizeOf is how long discovery saw session id's transcript; false if it did not.
func (m *Manager) sizeOf(id string) (int64, bool) {
	if s, ok := m.o.Discovery.(interface{ Size(string) (int64, bool) }); ok {
		return s.Size(id)
	}
	return 0, false
}

// adoptShown: a session an earlier daemon hosted, taken up. It is Iridium's, so shown, unless
// a marker says otherwise.
func (h *Hosted) adoptShown(v store.Visibility) {
	a := string(h.meta.Agent)
	for _, k := range h.keys() {
		if _, ok := v.Row(a, k); ok {
			return
		}
	}
	h.show()
}
