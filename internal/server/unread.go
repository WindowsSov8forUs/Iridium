package server

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
)

// Unread, the same on each of a login's devices (otae, 2026-11-30: read on one, still unread on
// another): the carried state "unread", every login's by its member, a stream carrying its
// caller's alone (unreadFor). For each channel it has read part of (channel_reads, readPost): how
// far, the channel's end, how many words since were not its own. Told as it reads (readPost,
// readsPost) and, gathered, as what is said moves a channel's end (channelListChanged). A channel
// it never read is not in it: the page counts those itself, as it did all of them before.

// unreadDelay: how long unreadSoon gathers.
const unreadDelay = 300 * time.Millisecond

// personOf is c as a login whose words and places are kept (readerOf's member).
func personOf(c caller) person {
	return person{member: readerOf(c), app: c.App, login: c.Login, id: c.Login, name: c.Name}
}

// unreadOf is p's unread, by channel: those it still sees.
func (s *Server) unreadOf(p person) api.ChannelUnreads {
	out := api.ChannelUnreads{}
	var mine []string
	for _, a := range []string{p.login, p.id} {
		if a != "" && a != p.member {
			mine = append(mine, a)
		}
	}
	rows, err := s.st.UnreadOf(p.member, mine...)
	if err != nil {
		s.logf("server: unread of %s: %v", p.member, err)
		return out
	}
	c := caller{Identity: gate.Identity{App: p.app, Login: p.login, Name: p.name}}
	for _, r := range rows {
		st, err := s.m.State(r.Channel)
		if err != nil || !s.seenBy(c, st.Session) {
			continue
		}
		out[r.Channel] = api.ChannelUnread{Read: min(r.Read, r.End), End: r.End, N: r.N}
	}
	return out
}

// unreadChanged tells the pages every login's unread (the carried state "unread").
func (s *Server) unreadChanged() {
	all := map[string]api.ChannelUnreads{}
	for _, p := range s.persons() {
		if u := s.unreadOf(p); len(u) > 0 {
			all[p.member] = u
		}
	}
	s.hub.Set("unread", all)
}

// unreadSoon tells them in a moment, once for all asked for meanwhile.
func (s *Server) unreadSoon() {
	if s.unreadDue.Swap(true) {
		return
	}
	time.AfterFunc(unreadDelay, func() {
		s.unreadDue.Store(false)
		if !s.closed.Load() { // a server closed meanwhile (its store may be too) tells nothing
			s.unreadChanged()
		}
	})
}

// unreadFor is the state "unread" as c's stream carries it: its own; an agent has none.
func (s *Server) unreadFor(c caller, v []byte) []byte { return s.atsFor(c, v) }

// unreadGet is GET /v1/internal/unread: the caller's.
func (s *Server) unreadGet(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.byAgent() {
		reply(w, http.StatusOK, api.ChannelUnreads{})
		return
	}
	reply(w, http.StatusOK, s.unreadOf(personOf(c)))
}

// readsPost is POST /v1/internal/reads (全部已读): every channel the caller sees read to its end,
// in one transaction; what named it there is no mark any more; the pages told once. A person's
// alone, as readPost.
func (s *Server) readsPost(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.byAgent() {
		forbid(w, errors.New("an agent has read what it was given: its place is not set by hand"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	list, err := s.m.List(ctx)
	if err != nil {
		s.fault(w, err)
		return
	}
	var chs []string
	for _, st := range list {
		if s.seenBy(c, st) {
			chs = append(chs, st.ID)
		}
	}
	moved, err := s.st.SetChannelReadsToEnd(memberOf(c), s.satoriUser(c).Name, chs)
	if err != nil {
		s.fault(w, err)
		return
	}
	for _, ch := range moved {
		s.readsChanged(ch)
	}
	had := false
	for _, ch := range chs {
		if h, err := s.st.ClearChannelAts(ch, readerOf(c), math.MaxInt64); err == nil && h {
			had = true
		}
	}
	if had {
		s.atsChanged()
	}
	s.unreadChanged()
	if moved == nil {
		moved = []string{}
	}
	reply(w, http.StatusOK, api.ReadsDone{Channels: moved})
}
