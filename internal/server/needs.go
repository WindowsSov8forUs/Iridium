package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/hub"
	"github.com/kumoSleeping/iridium/internal/store"
)

// NeedTTL is how long a need waits for a person; KeepAnswered how long its outcome stays for the
// asker to read.
const (
	NeedTTL      = 10 * time.Minute
	KeepAnswered = 10 * time.Minute
)

// needs are what waits for a person (docs/api.md "需要"): apps asking to pair or for other
// permissions, logins speaking the first time, and what agents' ir asked for that a person must
// give (plan "ir": the token never enters the agent's conversation). Only pending Computer
// requests survive a restart here. Other kinds may depend on process-local
// pairing or secret state and must not be replayed.
type needs struct {
	hub                *hub.Hub
	grants             *store.Store
	logf               func(string, ...any)
	mu                 sync.Mutex
	all                map[string]*need
	expired            []api.Need
	onGrantExpired     func(api.Need)
	bindApproval       func(api.Need) api.Need
	onApprovalResolved func(api.Need, string) bool
	// more: the needs kept elsewhere (needs_more.go: sessions' asks), carried with these.
	more func() []api.Need
	// applied: the applications waiting, and whether one may be allowed (connectask.go).
	applied     func() ([]api.Need, bool)
	escalatedAt func() int64
	pub         sync.Mutex // one publish at a time: the last one set carries the latest
	pmu         sync.Mutex
	// poking: a publish poke started runs; again: poked meanwhile, run once more.
	poking, again bool
	wake          chan struct{}
}

type need struct {
	c     api.Need
	state api.NeedState
	done  chan struct{} // closed once answered or expired
	ended time.Time
}

func newNeeds(h *hub.Hub) *needs {
	cs := &needs{hub: h, all: map[string]*need{}, wake: make(chan struct{}, 1)}
	cs.publish()
	return cs
}

func (cs *needs) rearmLocked() {
	if cs.wake == nil {
		return
	}
	select {
	case cs.wake <- struct{}{}:
	default:
	}
}

func (cs *needs) nextDeadlineLocked() (time.Time, bool) {
	var earliest time.Time
	for _, c := range cs.all {
		var at time.Time
		switch c.state.State {
		case "pending":
			at = time.UnixMilli(c.c.ExpiresAt)
		case "answering":
			continue
		default:
			at = c.ended.Add(KeepAnswered + time.Millisecond)
		}
		if earliest.IsZero() || at.Before(earliest) {
			earliest = at
		}
	}
	return earliest, !earliest.IsZero()
}

type savedGrant struct {
	api.Need
	Turn  string `json:"turn,omitempty"`
	Input string `json:"input,omitempty"`
}

const grantPrefix = "pending-computer-grant:"

// Restore only unanswered cards. A decision is never inferred from a restart,
// and the original deadline and the current owner's checks still apply.
func (cs *needs) restoreGrants(st *store.Store, logf func(string, ...any)) {
	defer cs.publish()
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.grants, cs.logf = st, logf
	rows, err := st.KeptUnder(grantPrefix)
	if err != nil {
		logf("server: restoring grant requests: %v", err)
		return
	}
	now := time.Now().UnixMilli()
	for k, v := range rows {
		var n savedGrant
		if json.Unmarshal([]byte(v), &n) != nil || n.Kind != api.NeedComputerGrant || n.ID == "" || k != grantPrefix+n.ID || n.Computer == "" || n.Session == "" {
			if err := st.ForgetKept(k); err != nil {
				logf("server: retiring stale grant request: %v", err)
			}
			continue
		}
		n.GrantTurn, n.GrantInput = n.Turn, n.Input
		cs.all[n.ID] = pendingNeed(n.Need)
	}
	cs.pruneLocked(time.UnixMilli(now))
	cs.rearmLocked()
}

func pendingNeed(c api.Need) *need {
	return &need{c: c, state: api.NeedState{ID: c.ID, Kind: c.Kind, State: "pending", Name: c.Name}, done: make(chan struct{})}
}

// Retire before a decision can trigger a device-side action.
func (cs *needs) retireGrant(c api.Need) bool {
	if cs.grants != nil && c.Kind == api.NeedComputerGrant {
		if err := cs.grants.ForgetKept(grantPrefix + c.ID); err != nil {
			cs.logf("server: retiring grant request: %v", err)
			return false
		}
	}
	return true
}

func (cs *needs) add(kind api.NeedKind, name, asker, session string) api.Need {
	return cs.addNeed(api.Need{Kind: kind, Name: name, Asker: asker, Session: session})
}

// addNeed adds c, given its ID and times.
func (cs *needs) addNeed(c api.Need) api.Need {
	n, _ := cs.addUnless(nil, c)
	return n
}

func (cs *needs) addUnless(match func(api.Need) bool, c api.Need) (api.Need, bool) {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	now := time.Now()
	c.ID, c.CreatedAt, c.ExpiresAt = hex.EncodeToString(b), now.UnixMilli(), now.Add(NeedTTL).UnixMilli()
	if cs.bindApproval != nil {
		c = cs.bindApproval(c)
	}
	cs.mu.Lock()
	expired := cs.pruneLocked(now)
	if match != nil {
		for _, o := range cs.all {
			live := o.state.State == "pending" || o.state.State == "answering"
			if live && match(o.c) {
				old := o.c
				cs.mu.Unlock()
				if expired {
					cs.publish()
				}
				return old, false
			}
		}
	}
	if c.Kind == api.NeedComputerGrant && cs.grants != nil {
		data, err := json.Marshal(savedGrant{c, c.GrantTurn, c.GrantInput})
		if err == nil {
			err = cs.grants.Keep(grantPrefix+c.ID, string(data))
		}
		if err != nil {
			cs.logf("server: saving grant request: %v", err)
		}
	}
	cs.keepApproval(c, "")
	cs.all[c.ID] = pendingNeed(c)
	cs.rearmLocked()
	cs.mu.Unlock()
	cs.publish()
	return c, true
}

// A later speaker cannot adopt a pending task. Keep its original turn
// until the decision and the enqueue of its continuation are both complete.
func (cs *needs) grantTurns(id string) []string {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	var turns []string
	for _, n := range cs.all {
		if n.c.Session == id && n.c.GrantTurn != "" && (n.state.State == "answering" || n.state.State == "pending" && time.Now().UnixMilli() < n.c.ExpiresAt) {
			turns = append(turns, n.c.GrantTurn)
		}
	}
	return turns
}

func (cs *needs) grantCanResume(id, turn, grant, outcome string) bool {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	n := cs.all[grant]
	if n == nil && outcome == "allowed" {
		// Stored credential-use continuations address the process-local card by
		// its independent receipt ID. The one-use confirmation never went to disk.
		for _, c := range cs.all {
			if c.c.Kind == api.NeedSecretUse && c.c.ResumeID == grant {
				n = c
				break
			}
		}
	}
	if n == nil || n.c.Session != id || n.c.GrantTurn != turn {
		return false
	}
	if n.c.ResumeID != "" {
		return n.state.State == outcome
	}
	return outcome == "expired" && n.state.State == "expired" || outcome != "expired" && n.state.State == "answering"
}

func (cs *needs) cancelGrants(id string, matches func(api.Need) bool) {
	cs.mu.Lock()
	changed := false
	for _, n := range cs.all {
		if n.c.Session != id || n.c.GrantTurn == "" || !matches(n.c) {
			continue
		}
		switch n.state.State {
		case "pending":
			if !cs.retireGrant(n.c) {
				continue
			}
			n.state.State, n.ended = "expired", time.Now()
			close(n.done)
			changed = true
		}
		cs.forgetApproval(n.c.ResumeID)
		n.c.GrantTurn, n.c.GrantInput = "", ""
	}
	if changed {
		cs.rearmLocked()
	}
	cs.mu.Unlock()
	if changed {
		cs.poke()
	}
}

// pruneLocked expires what waited too long and forgets what was answered long ago.
func (cs *needs) pruneLocked(now time.Time) bool {
	changed := false
	for id, c := range cs.all {
		switch {
		case c.state.State == "pending" && now.UnixMilli() >= c.c.ExpiresAt:
			if !cs.retireGrant(c.c) {
				continue
			}
			if c.c.GrantTurn != "" {
				cs.keepApproval(c.c, "expired")
				cs.expired = append(cs.expired, c.c)
			}
			c.state.State, c.ended = "expired", now
			close(c.done)
			changed = true
		case c.state.State != "pending" && c.state.State != "answering" && now.Sub(c.ended) > KeepAnswered:
			delete(cs.all, id)
		}
	}
	return changed
}

func (cs *needs) pending() api.Needs {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	out := api.Needs{Pending: []api.Need{}}
	for _, c := range cs.all {
		if c.state.State == "pending" {
			out.Pending = append(out.Pending, c.c)
		}
	}
	slices.SortFunc(out.Pending, func(a, b api.Need) int { return int(a.CreatedAt - b.CreatedAt) })
	return out
}

// everything is the pending needs and the more ones, oldest first.
func (cs *needs) everything() api.Needs {
	out := cs.pending()
	byAge := func(a, b api.Need) int { return int(a.CreatedAt - b.CreatedAt) }
	if cs.more != nil {
		out.Pending = append(out.Pending, cs.more()...)
	}
	if cs.applied != nil {
		if l, open := cs.applied(); open {
			out.Pending = append(out.Pending, l...)
		} else {
			out.Applied = l
			slices.SortStableFunc(out.Applied, byAge)
		}
	}
	slices.SortStableFunc(out.Pending, byAge)
	if cs.escalatedAt != nil {
		out.EscalatedAt = cs.escalatedAt()
	}
	return out
}

func (cs *needs) publish() {
	cs.pub.Lock()
	cs.hub.Set("needs", cs.everything())
	cs.mu.Lock()
	expired := cs.expired
	cs.expired = nil
	cs.mu.Unlock()
	cs.pub.Unlock()
	for _, n := range expired {
		if n.Kind == api.NeedComputerGrant && cs.onGrantExpired != nil {
			cs.onGrantExpired(n)
		} else {
			cs.finishApproval(n, "expired")
		}
	}
}

func (cs *needs) expire(ctx context.Context) {
	var timer *time.Timer
	var timerC <-chan time.Time
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
		}
		timerC = nil
	}
	defer stopTimer()

	arm := func() {
		for {
			now := time.Now()
			cs.mu.Lock()
			changed := cs.pruneLocked(now) || len(cs.expired) > 0
			at, ok := cs.nextDeadlineLocked()
			cs.mu.Unlock()
			if changed {
				cs.publish()
			}
			if !ok {
				stopTimer()
				return
			}
			d := at.Sub(time.Now())
			if d <= 0 {
				if !changed {
					d = time.Second
				} else {
					continue
				}
			}
			if timer == nil {
				timer = time.NewTimer(d)
			} else {
				timer.Stop()
				timer.Reset(d)
			}
			timerC = timer.C
			return
		}
	}

	arm()
	for {
		select {
		case <-cs.wake:
			arm()
		case <-timerC:
			arm()
		case <-ctx.Done():
			return
		}
	}
}

// poke publishes soon, off the caller's goroutine (a session's notice): pokes meanwhile make one
// more publish.
func (cs *needs) poke() {
	cs.pmu.Lock()
	if cs.poking {
		cs.again = true
		cs.pmu.Unlock()
		return
	}
	cs.poking = true
	cs.pmu.Unlock()
	go func() {
		for {
			cs.publish()
			cs.pmu.Lock()
			if !cs.again {
				cs.poking = false
				cs.pmu.Unlock()
				return
			}
			cs.again = false
			cs.pmu.Unlock()
		}
	}()
}

// Status checks also need the original request after it has been answered.
func (cs *needs) lookup(id string, pending bool) (api.Need, bool) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	n := cs.all[id]
	if n == nil || pending && (n.state.State != "pending" || time.Now().UnixMilli() >= n.c.ExpiresAt) {
		return api.Need{}, false
	}
	return n.c, true
}

// take claims pending need id for answering: no one else answers it meanwhile.
func (cs *needs) take(id string) (api.Need, bool) {
	cs.mu.Lock()
	expired := cs.pruneLocked(time.Now())
	c := cs.all[id]
	ok := c != nil && c.state.State == "pending" && cs.retireGrant(c.c)
	var request api.Need
	if ok {
		c.state.State = "answering"
		request = c.c
		cs.rearmLocked()
	}
	cs.mu.Unlock()
	if expired {
		cs.publish()
	}
	return request, ok
}

// finish ends need id as st says.
func (cs *needs) finish(id string, st api.NeedState) {
	var approval api.Need
	cs.mu.Lock()
	c := cs.all[id]
	if c != nil && c.state.State == "answering" {
		c.state, c.ended = st, time.Now()
		approval = c.c
		cs.keepApproval(approval, st.State)
		close(c.done)
		cs.rearmLocked()
	}
	cs.mu.Unlock()
	cs.finishApproval(approval, st.State)
	cs.publish()
}

// wait is how need id stands, after waiting up to d for an answer.
func (cs *needs) wait(ctx context.Context, id string, d time.Duration) (api.NeedState, bool) {
	cs.mu.Lock()
	if cs.pruneLocked(time.Now()) {
		defer cs.publish()
	}
	c := cs.all[id]
	cs.mu.Unlock()
	if c == nil {
		return api.NeedState{}, false
	}
	if d > 0 {
		left := time.Until(time.UnixMilli(c.c.ExpiresAt))
		t := time.NewTimer(min(d, max(left, 0)+50*time.Millisecond))
		select {
		case <-c.done:
		case <-t.C:
		case <-ctx.Done():
		}
		t.Stop()
	}
	cs.mu.Lock()
	expired := cs.pruneLocked(time.Now())
	st := c.state
	cs.mu.Unlock()
	if expired {
		cs.publish()
	}
	if st.State == "answering" {
		st.State = "pending"
	}
	return st, true
}

// find is the first pending need match takes.
func (cs *needs) find(match func(api.Need) bool) (api.Need, bool) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	now := time.Now().UnixMilli()
	for _, c := range cs.all {
		if c.state.State == "pending" && now < c.c.ExpiresAt && match(c.c) {
			return c.c, true
		}
	}
	return api.Need{}, false
}

// count is how many pending needs match takes.
func (cs *needs) count(match func(api.Need) bool) int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	n, now := 0, time.Now().UnixMilli()
	for _, c := range cs.all {
		if c.state.State == "pending" && now < c.c.ExpiresAt && match(c.c) {
			n++
		}
	}
	return n
}

// drop forgets pending need id: what asked it asked again.
func (cs *needs) drop(id string) {
	cs.mu.Lock()
	if c := cs.all[id]; c != nil && c.state.State == "pending" {
		cs.retireGrant(c.c)
		c.state.State, c.ended = "expired", time.Now()
		close(c.done)
		cs.rearmLocked()
	}
	cs.mu.Unlock()
	cs.publish()
}
