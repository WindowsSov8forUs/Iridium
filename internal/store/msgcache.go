package store

import (
	"maps"
	"slices"
	"sync"
)

// msgCache keeps, by channel, what the session list asks of each channel's messages every time
// it is built: its newest messages (ChannelMessages with no bounds, channel.Latest's)
// and when it was last written in (ChannelTouched). A query each, for each of hundreds of
// channels, each build: most of a build's time (2026-12-05). A write in a channel drops that
// channel's (changed); one whose channel is not known, all of them (changedAll). A read keeps
// what it read only if nothing was written meanwhile: a write is told after it is committed, so
// a read that began before it does not keep the older rows.
type msgCache struct {
	mu       sync.Mutex
	all      uint64            // changedAll's
	gen      map[string]uint64 // changed's, by channel
	tail     map[string]tailEntry
	at       map[string]atEntry
	timeline map[string]map[int]timelineEntry
}

type tailEntry struct {
	all, gen uint64
	limit    int
	rows     []ChannelMessage
}

type atEntry struct {
	all, gen uint64
	at       int64
}

type timelineEntry struct {
	all, gen uint64
	data     ChannelTimeline
}

// changed: something in channel was written.
func (c *msgCache) changed(channel string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen == nil {
		c.gen = map[string]uint64{}
	}
	c.gen[channel]++
	delete(c.tail, channel)
	delete(c.at, channel)
	delete(c.timeline, channel)
}

// changedAll: something was written in channels not known.
func (c *msgCache) changedAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.all++
	c.tail, c.at, c.timeline = nil, nil, nil
}

// version is channel's as a read begins.
func (c *msgCache) version(channel string) (all, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.all, c.gen[channel]
}

func (c *msgCache) allVersion() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.all
}

func (c *msgCache) snapshotVersions() (uint64, map[string]uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.all, maps.Clone(c.gen)
}

func (c *msgCache) getTail(channel string, limit int) ([]ChannelMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.tail[channel]
	if !ok || e.all != c.all || e.gen != c.gen[channel] {
		return nil, false
	}
	// The sidebar asks for 20 and the chat for a full page. A short
	// result already contains the entire channel, regardless of the limit.
	if len(e.rows) == e.limit && limit > e.limit {
		return nil, false
	}
	return slices.Clone(e.rows[max(0, len(e.rows)-limit):]), true
}

func (c *msgCache) putTail(channel string, limit int, all, gen uint64, rows []ChannelMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if all != c.all || gen != c.gen[channel] {
		return // written meanwhile
	}
	// A smaller concurrent read may finish after a larger one.
	if old, ok := c.tail[channel]; ok && old.limit >= limit {
		return
	}
	if c.tail == nil {
		c.tail = map[string]tailEntry{}
	}
	c.tail[channel] = tailEntry{all: all, gen: gen, limit: limit, rows: slices.Clone(rows)}
}

func (c *msgCache) getAt(channel string) (int64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.at[channel]
	if !ok || e.all != c.all || e.gen != c.gen[channel] {
		return 0, false
	}
	return e.at, true
}

func (c *msgCache) putAt(channel string, all, gen uint64, at int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if all != c.all || gen != c.gen[channel] {
		return
	}
	if c.at == nil {
		c.at = map[string]atEntry{}
	}
	c.at[channel] = atEntry{all: all, gen: gen, at: at}
}

func cloneTimeline(tl ChannelTimeline) ChannelTimeline {
	out := ChannelTimeline{
		End:     tl.End,
		Total:   tl.Total,
		Buckets: make([]TimelineBucket, len(tl.Buckets)),
	}
	for i, b := range tl.Buckets {
		b.Senders = slices.Clone(b.Senders)
		out.Buckets[i] = b
	}
	return out
}

func (c *msgCache) getTimeline(channel string, tzOffsetMin int) (ChannelTimeline, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	byTZ, ok := c.timeline[channel]
	if !ok {
		return ChannelTimeline{}, false
	}
	e, ok := byTZ[tzOffsetMin]
	if !ok || e.all != c.all || e.gen != c.gen[channel] {
		return ChannelTimeline{}, false
	}
	return cloneTimeline(e.data), true
}

func (c *msgCache) putTimeline(channel string, tzOffsetMin int, all, gen uint64, tl ChannelTimeline) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if all != c.all || gen != c.gen[channel] {
		return
	}
	if c.timeline == nil {
		c.timeline = map[string]map[int]timelineEntry{}
	}
	byTZ := c.timeline[channel]
	if byTZ == nil {
		byTZ = map[int]timelineEntry{}
		c.timeline[channel] = byTZ
	}
	byTZ[tzOffsetMin] = timelineEntry{all: all, gen: gen, data: cloneTimeline(tl)}
}
