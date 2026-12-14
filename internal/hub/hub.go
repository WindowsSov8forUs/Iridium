// Package hub carries small states to the pages' event streams (plan "实时数据（携带）"). A page
// opens one stream and names the states it wants; it gets each whole at once, then whole again
// whenever it changes, never a patch, at most once per Coalesce per state. A slow reader skips
// the states in between: it is sent only the latest. Drafts, the text an agent is writing, are the
// one thing sent as deltas, batched per DraftEvery; they are never dropped, only joined. A draft's
// seal (done) follows its last piece. When a state is due the drafts pending go first, ahead of it:
// a state that carries a block never overtakes the text drafted before it.
package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

const (
	Coalesce   = 250 * time.Millisecond
	DraftEvery = 100 * time.Millisecond
	Ping       = 15 * time.Second
)

type Hub struct {
	mu     sync.Mutex
	states map[string][]byte // key: JSON of its value
	subs   map[*Sub]struct{}
	// Provide, if set, makes a state no one has set yet, the first time a stream asks for it.
	Provide func(key string) (any, bool)
}

func New() *Hub { return &Hub{states: map[string][]byte{}, subs: map[*Sub]struct{}{}} }

// Set replaces state key with v, for every stream that wants it. A value equal to the last one
// is no change, and nothing is sent.
func (h *Hub) Set(key string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("hub: state %s: %v", key, err))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if bytes.Equal(h.states[key], b) {
		return
	}
	h.states[key] = b
	for s := range h.subs {
		s.mark(key)
	}
}

// Delete drops state key; streams that want it get null.
func (h *Hub) Delete(key string) { h.Set(key, nil) }

// Get is state key's JSON, null if there is none.
func (h *Hub) Get(key string) []byte {
	h.mu.Lock()
	b, ok := h.states[key]
	provide := h.Provide
	h.mu.Unlock()
	if ok {
		return b
	}
	if provide != nil {
		if v, ok := provide(key); ok {
			if b, err := json.Marshal(v); err == nil {
				// Kept without telling the streams: the one asking is about to send it.
				h.mu.Lock()
				if old, ok := h.states[key]; ok {
					b = old // set meanwhile
				} else {
					h.states[key] = b
				}
				h.mu.Unlock()
				return b
			}
		}
	}
	return []byte("null")
}

// Draft appends text to draft n of session's agent process proc, for the streams that want the
// session ("session:<id>").
func (h *Hub) Draft(session string, proc, n int, text string) {
	key := "session:" + session
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.wants[key] {
			s.draft(api.DraftEvent{Session: session, Proc: proc, N: n, Text: text})
		}
	}
}

// DraftTool appends text, a piece of its input's JSON, to draft n of session's process proc, the
// tool call id, name being written (text "" as it starts). Every piece says its call: a stream
// opened mid-call, or a chat opened then, would take the rest for the agent's words.
func (h *Hub) DraftTool(session string, proc, n int, id, name, text string) {
	key := "session:" + session
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.wants[key] {
			s.draft(api.DraftEvent{Session: session, Proc: proc, N: n, Text: text, Tool: &api.DraftTool{ID: id, Name: name}})
		}
	}
}

// Think appends text to stretch n of what session's agent process proc is thinking, begun at at
// (ms), for the streams that want the session (api.DraftEvent Thinking).
func (h *Hub) Think(session string, proc, n int, at int64, text string) {
	key := "session:" + session
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.wants[key] {
			s.draft(api.DraftEvent{Session: session, Proc: proc, N: n, Text: text, Thinking: true, At: at})
		}
	}
}

// Seal says draft n of session's process proc is whole: no more text comes to it.
func (h *Hub) Seal(session string, proc, n int) {
	key := "session:" + session
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.wants[key] {
			s.draft(api.DraftEvent{Session: session, Proc: proc, N: n, Done: true})
		}
	}
}

// Sub is one stream.
type Sub struct {
	// MinInterval limits repeat sends of a state. Set before Run.
	MinInterval time.Duration

	h      *Hub
	keys   []string
	wants  map[string]bool
	mu     sync.Mutex
	dirty  map[string]bool
	drafts []api.DraftEvent
	wake   chan struct{}
	// Run keeps its pacing across changes to the keys of this stream.
	sent    map[string]time.Time
	drafted time.Time
	// Filter, if set before Serve, gives what this stream may see of a state's JSON (a terminal
	// that sees only some sessions gets only those in "list").
	Filter func(key string, value []byte) []byte
	// Drafts, if set before Serve, says whether this stream gets draft d (each piece of it, its
	// seal too).
	Drafts func(d api.DraftEvent) bool
}

// Subscribe opens a stream for keys. Every key is due at once: the whole state on connect, and
// on every reconnect, which is a new stream.
func (h *Hub) Subscribe(keys []string) *Sub {
	s := &Sub{MinInterval: Coalesce, h: h, wake: make(chan struct{}, 1), sent: map[string]time.Time{}}
	if len(keys) > 0 {
		s.SetKeys(keys)
	}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

// SetKeys replaces the keys between calls to Run. Publishers hold the hub
// lock when checking wants and queuing changes. Keep pending states and
// drafts for retained keys; new keys start with a snapshot.
func (s *Sub) SetKeys(keys []string) {
	wants := make(map[string]bool, len(keys))
	dirty := make(map[string]bool)
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	for _, k := range keys {
		wants[k] = true
		if !s.wants[k] || s.dirty[k] {
			dirty[k] = true
		}
	}
	for k := range s.sent {
		if !wants[k] {
			delete(s.sent, k)
		}
	}
	s.drafts = slices.DeleteFunc(s.drafts, func(d api.DraftEvent) bool { return !wants["session:"+d.Session] })
	s.keys, s.wants, s.dirty = keys, wants, dirty
}

func (s *Sub) Close() {
	s.h.mu.Lock()
	delete(s.h.subs, s)
	s.h.mu.Unlock()
}

func (s *Sub) mark(key string) {
	if !s.wants[key] {
		return
	}
	s.mu.Lock()
	s.dirty[key] = true
	s.mu.Unlock()
	s.poke()
}

func (s *Sub) draft(d api.DraftEvent) {
	if s.Drafts != nil && !s.Drafts(d) {
		return
	}
	s.mu.Lock()
	if n := len(s.drafts); n > 0 && s.drafts[n-1].Session == d.Session && s.drafts[n-1].Proc == d.Proc && s.drafts[n-1].N == d.N && s.drafts[n-1].Thinking == d.Thinking {
		s.drafts[n-1].Text += d.Text
		s.drafts[n-1].Done = s.drafts[n-1].Done || d.Done
		if d.Tool != nil {
			s.drafts[n-1].Tool = d.Tool
		}
	} else {
		s.drafts = append(s.drafts, d)
	}
	s.mu.Unlock()
	s.poke()
}

func (s *Sub) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run serves the subscription: each "state" (api.StateEvent) and "draft" (api.DraftEvent) to
// emit, ping every Ping, flush after each batch.
func (s *Sub) Run(ctx context.Context, emit func(event string, data []byte) error, pinged func() error, flush func()) error {
	ping := time.NewTicker(Ping)
	defer ping.Stop()
	for {
		now := time.Now()
		next := time.Duration(-1)
		soonest := func(d time.Duration) {
			if next < 0 || d < next {
				next = d
			}
		}
		var due []string
		var drafts []api.DraftEvent
		s.mu.Lock()
		for _, k := range s.keys {
			if !s.dirty[k] {
				continue
			}
			if wait := s.sent[k].Add(s.MinInterval).Sub(now); wait > 0 {
				soonest(wait)
				continue
			}
			delete(s.dirty, k)
			due = append(due, k)
		}
		if len(s.drafts) > 0 {
			if wait := s.drafted.Add(DraftEvery).Sub(now); wait > 0 && len(due) == 0 {
				soonest(wait)
			} else {
				drafts, s.drafts, s.drafted = s.drafts, nil, now
			}
		}
		s.mu.Unlock()

		for _, d := range drafts {
			b, _ := json.Marshal(d)
			if err := emit("draft", b); err != nil {
				return err
			}
		}
		for _, k := range due {
			// The value now, not when it was marked: anything set since is in it.
			v := s.h.Get(k)
			if s.Filter != nil {
				v = s.Filter(k, v)
			}
			if err := emit("state", []byte(fmt.Sprintf("{\"key\":%q,\"value\":%s}", k, v))); err != nil {
				return err
			}
			s.sent[k] = now
		}
		if len(drafts) > 0 || len(due) > 0 {
			flush()
		}

		var timer <-chan time.Time
		if next >= 0 {
			timer = time.After(next)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.wake:
		case <-timer:
		case <-ping.C:
			if err := pinged(); err != nil {
				return err
			}
		}
	}
}
