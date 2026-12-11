package relay

import (
	"sync"

	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Link is where a session's turn stands in a channel's run: the agents passing what is said
// there on to each other since a person last spoke in it. Origin: that person; Epoch: which run
// of the channel (a person speaking begins the next); Hop: how many agents (or scripts) in a row
// passed it on to reach this turn.
type Link struct {
	Origin string
	Epoch  int64
	Hop    int
	// Idle: how many of those in a row were turns of words alone (deliver.MaxIdle).
	Idle int
}

// run is a channel's run now, and where each of its agents' turns stands in it.
type run struct {
	origin string
	epoch  int64
	at     map[string]Link
}

// Chains are the channels' runs: counted by channel, so that what agents pass on in one never
// counts in another, and begun anew by a person speaking, so that no count outlives it.
type Chains struct {
	mu    sync.Mutex
	runs  map[string]*run
	locks map[string]*sync.Mutex // a session is given one message at a time
	// tools: how many tools each session's agent has called in its turn now (saw).
	tools map[string]int
}

// saw counts the tools of each agent's turn: none called, what it passes on is words alone.
func (c *Chains) saw(n session.Notice) {
	if n.Kind != session.NoticeTurnStart && n.Kind != session.NoticeTool {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tools == nil {
		c.tools = map[string]int{}
	}
	if n.Kind == session.NoticeTurnStart {
		c.tools[n.Session] = 0
	} else {
		c.tools[n.Session]++
	}
}

// Reach is the link of what from passes on, from where its turn stands (l): an agent's or a
// script's one more in the run; an agent's turn of words alone one more idle, one with a tool
// called none.
func (c *Chains) Reach(from deliver.From, l Link) Link {
	if !Passes(from) {
		return l
	}
	l.Hop++
	if from.Session != "" {
		c.mu.Lock()
		worked := c.tools[from.Session] > 0
		c.mu.Unlock()
		if worked {
			l.Idle = 0
		} else {
			l.Idle++
		}
	}
	return l
}

func (c *Chains) lock(session string) func() {
	c.mu.Lock()
	if c.locks == nil {
		c.locks = map[string]*sync.Mutex{}
	}
	l := c.locks[session]
	if l == nil {
		l = &sync.Mutex{}
		c.locks[session] = l
	}
	c.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// run is channel ch's run; with c.mu held.
func (c *Chains) run(ch string) *run {
	if c.runs == nil {
		c.runs = map[string]*run{}
	}
	r := c.runs[ch]
	if r == nil {
		r = &run{at: map[string]Link{}}
		c.runs[ch] = r
	}
	return r
}

// Person: a person (origin) spoke in channel ch: a new run begins, every count at nothing. The
// link of what that person said.
func (c *Chains) Person(ch, origin string) Link {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.run(ch)
	r.origin, r.epoch, r.at = origin, r.epoch+1, map[string]Link{}
	return Link{Origin: origin, Epoch: r.epoch}
}

// Of is where session's turn stands in channel ch's run now ("": no agent's, a script's).
func (c *Chains) Of(ch, session string) Link {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.run(ch)
	l := r.at[session]
	l.Origin, l.Epoch = r.origin, r.epoch
	return l
}

// pass: a message of channel ch reached session's agent with link l. What agents pass on
// never shortens the count its receiver stands at (two lines crossing would else go on past
// the limit); one of a run that is over (a person spoke since) counts for nothing.
func (c *Chains) pass(ch, session string, l Link) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.run(ch)
	if l.Epoch != r.epoch {
		return
	}
	cur := r.at[session]
	if l.Hop >= cur.Hop {
		cur.Hop, cur.Idle = l.Hop, l.Idle
	}
	r.at[session] = Link{Hop: cur.Hop, Idle: cur.Idle}
}

// Passes: from is an agent or a script, which go on a run a person began (a person begins one).
func Passes(from deliver.From) bool {
	return from.Session != "" || ident.KindOf(from.Member) == ident.Script
}
