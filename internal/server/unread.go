package server

import (
	"context"
	"maps"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
)

// Unread, the same on each of a login's devices (otae, 2026-11-30: read on one, still unread on
// another): the carried state "unread", every login's by its member, a stream carrying its
// caller's alone (unreadFor). For each channel it has read part of (channel_reads, readPost): how
// far, the channel's end, how many words since were not its own. Told as it reads (readPost,
// readsPost) and, gathered, as what is said moves a channel's end (channelListChanged). A channel
// it never read is not in it: the page counts those itself, as it did all of them before.

// unreadDelay: how long unreadSoon gathers.
const unreadDelay = 300 * time.Millisecond

type unreadState struct {
	// Guarded by Server.unreadMu: initialized on cold start and incrementally patched per channel.
	cache   map[string]api.ChannelUnreads
	persons map[string]bool
	// left: cache is as the server before left it (unreadAsLeft), to be counted anew.
	left bool

	// Gathers dirty channel IDs (or all=true for a full refresh) over unreadDelay.
	mu        sync.Mutex
	scheduled bool
	all       bool
	channels  map[string]struct{}
}

// personOf is c as a login whose words and places are kept (readerOf's member).
func (s *Server) personOf(c caller) person {
	id := ""
	if c.Login != "" {
		id = s.loginID(c.App, c.Login)
	}
	return person{member: s.readerOf(c), app: c.App, login: c.Login, id: id, name: c.Name, local: c.Local}
}

func personMine(p person) []string {
	var mine []string
	for _, a := range []string{p.login, p.id} {
		if a != "" && a != p.member {
			mine = append(mine, a)
		}
	}
	return mine
}

// unreadOf is p's unread, by channel: those it still sees.
func (s *Server) unreadOf(p person) api.ChannelUnreads { return s.unreadIn(p, s.listedRows()) }

// listedRows is the list last published, by ID.
func (s *Server) listedRows() map[string]api.Session {
	l := s.m.Listed()
	rows := make(map[string]api.Session, len(l))
	for _, r := range l {
		rows[r.ID] = r
	}
	return rows
}

// unreadIn is p's unread, by channel: those it still sees, as rows (listedRows) say them; a
// channel no row is (made since, or none of the list's) as Where says it.
func (s *Server) unreadIn(p person, rows map[string]api.Session) api.ChannelUnreads {
	out := api.ChannelUnreads{}
	mine := personMine(p)
	reads, err := s.st.UnreadOf(p.member, mine...)
	if err != nil {
		s.logf("server: unread of %s: %v", p.member, err)
		return out
	}
	c := s.personCaller(p)
	for _, r := range reads {
		// Another Iridium's channel: as its words have come here (linkremote.go).
		if app, _, remote := s.remoteID(r.Channel); remote {
			if s.remoteVisible(c, app, r.Channel) {
				if u, ok := s.remoteUnread(app, r.Channel, r.Read, append(mine, p.member)); ok {
					out[r.Channel] = u
				}
			}
			continue
		}
		st, ok := rows[r.Channel]
		if !ok {
			st, ok = s.ss.Where(r.Channel)
		}
		if !ok || !s.seenBy(c, st) {
			continue
		}
		out[r.Channel] = api.ChannelUnread{Read: min(r.Read, r.End), End: r.End, N: r.N, Mine: r.Mine}
	}
	return out
}

func cloneAllUnreads(src map[string]api.ChannelUnreads) map[string]api.ChannelUnreads {
	out := make(map[string]api.ChannelUnreads, len(src))
	for member, m := range src {
		if len(m) > 0 {
			out[member] = maps.Clone(m)
		}
	}
	return out
}

// unreadChanged tells the pages every login's unread (the carried state "unread"), initializing
// or refreshing the full in-memory map.
func (s *Server) unreadChanged() {
	s.unreadMu.Lock()
	defer s.unreadMu.Unlock()
	s.unreadChangedAllLocked()
}

// unreadAsLeft tells the pages the unread the server before left, till ServeOn has it counted anew:
// counting reads the end of every channel read, seconds from a cold disk.
func (s *Server) unreadAsLeft(all map[string]api.ChannelUnreads) {
	s.unreadMu.Lock()
	defer s.unreadMu.Unlock()
	known := map[string]bool{}
	for _, p := range s.persons() {
		known[p.member] = true
	}
	maps.DeleteFunc(all, func(member string, _ api.ChannelUnreads) bool { return !known[member] })
	s.unread.cache, s.unread.persons, s.unread.left = all, known, true
	s.hub.Set("unread", cloneAllUnreads(all))
}

func (s *Server) unreadChangedAllLocked() {
	all := map[string]api.ChannelUnreads{}
	known := map[string]bool{}
	rows := s.listedRows()
	for _, p := range s.persons() {
		known[p.member] = true
		if u := s.unreadIn(p, rows); len(u) > 0 {
			all[p.member] = u
		}
	}
	s.unread.cache = all
	s.unread.persons = known
	s.hub.Set("unread", cloneAllUnreads(all))
}

// unreadChangedChannels incrementally recomputes only the specified channel IDs across known
// logins, keeping all other channels' unread entries in memory untouched.
func (s *Server) unreadChangedChannels(channels []string) {
	s.unreadMu.Lock()
	defer s.unreadMu.Unlock()
	if s.unread.cache == nil {
		s.unreadChangedAllLocked()
		return
	}
	people := s.persons()
	if len(people) != len(s.unread.persons) {
		s.unreadChangedAllLocked()
		return
	}
	for _, p := range people {
		if !s.unread.persons[p.member] {
			s.unreadChangedAllLocked()
			return
		}
	}
	rows := s.listedRows()
	for _, ch := range channels {
		app, _, isRemote := s.remoteID(ch)
		var st api.Session
		var hasLocal bool
		if !isRemote {
			st, hasLocal = rows[ch]
			if !hasLocal {
				st, hasLocal = s.ss.Where(ch)
			}
		}
		for _, p := range people {
			mine := personMine(p)
			r, hasRead, err := s.st.UnreadChannel(ch, p.member, mine...)
			if err != nil {
				s.logf("server: unread of %s in %s: %v", p.member, ch, err)
				continue
			}
			if !hasRead {
				if cur := s.unread.cache[p.member]; cur != nil {
					delete(cur, ch)
					if len(cur) == 0 {
						delete(s.unread.cache, p.member)
					}
				}
				continue
			}
			c := s.personCaller(p)
			var u api.ChannelUnread
			keep := false
			if isRemote {
				if s.remoteVisible(c, app, ch) {
					u, keep = s.remoteUnread(app, ch, r.Read, append(mine, p.member))
				}
			} else if hasLocal && s.seenBy(c, st) {
				u = api.ChannelUnread{Read: min(r.Read, r.End), End: r.End, N: r.N, Mine: r.Mine}
				keep = true
			}
			if keep {
				cur := s.unread.cache[p.member]
				if cur == nil {
					cur = api.ChannelUnreads{}
					s.unread.cache[p.member] = cur
				}
				cur[ch] = u
			} else if cur := s.unread.cache[p.member]; cur != nil {
				delete(cur, ch)
				if len(cur) == 0 {
					delete(s.unread.cache, p.member)
				}
			}
		}
	}
	s.hub.Set("unread", cloneAllUnreads(s.unread.cache))
}

// unreadSoon gathers unread updates for unreadDelay before publishing. Passing one or more
// channel IDs refreshes only those channels incrementally; passing none schedules a full refresh.
func (s *Server) unreadSoon(channels ...string) {
	s.unread.mu.Lock()
	if len(channels) == 0 {
		s.unread.all = true
	} else if !s.unread.all {
		if s.unread.channels == nil {
			s.unread.channels = map[string]struct{}{}
		}
		for _, ch := range channels {
			if ch != "" {
				s.unread.channels[ch] = struct{}{}
			}
		}
	}
	if s.unread.scheduled {
		s.unread.mu.Unlock()
		return
	}
	s.unread.scheduled = true
	s.unread.mu.Unlock()

	time.AfterFunc(unreadDelay, func() {
		s.unread.mu.Lock()
		all := s.unread.all
		var chs []string
		if !all && len(s.unread.channels) > 0 {
			chs = make([]string, 0, len(s.unread.channels))
			for ch := range s.unread.channels {
				chs = append(chs, ch)
			}
		}
		s.unread.all = false
		s.unread.channels = nil
		s.unread.scheduled = false
		s.unread.mu.Unlock()

		if s.closed.Load() { // a server closed meanwhile (its store may be too) tells nothing
			return
		}
		if all {
			s.unreadChanged()
		} else if len(chs) > 0 {
			s.unreadChangedChannels(chs)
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
	reply(w, http.StatusOK, s.unreadOf(s.personOf(c)))
}

// readsPost is POST /v1/internal/reads (全部已读): every channel the caller sees read to its end,
// in one transaction; what named it there is no mark any more; the pages told once. A person's
// alone, as readPost.
func (s *Server) readsPost(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if c.byAgent() {
		s.forbid(w, r, &access.Denied{What: "setting an agent's read place", Rule: "an agent has read what it was given"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	list, err := s.m.List(ctx)
	if err != nil {
		s.error(w, r, err)
		return
	}
	var chs []string
	for _, st := range list {
		if s.seenBy(c, st) {
			chs = append(chs, st.ID)
		}
	}
	moved, err := s.st.SetChannelReadsToEnd(s.memberOf(c), s.satoriUser(c).Name, chs)
	if err != nil {
		s.error(w, r, err)
		return
	}
	for _, ch := range moved {
		s.readsChanged(ch)
	}
	had := false
	for _, ch := range chs {
		if h, err := s.st.ClearChannelAts(ch, s.readerOf(c), math.MaxInt64); err == nil && h {
			had = true
		}
	}
	if had {
		s.atsChanged()
	}
	if len(moved) > 0 {
		s.unreadChangedChannels(moved)
	}
	if moved == nil {
		moved = []string{}
	}
	reply(w, http.StatusOK, api.ReadsDone{Channels: moved})
}
