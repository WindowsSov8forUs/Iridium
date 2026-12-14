package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/harness"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// ErrElsewhere: another process runs the session, so it is read-only here.
var ErrElsewhere = errors.New("the session runs elsewhere")

// ErrSubagent: the session is a subagent's, which only its parent talks to: read-only here.
var ErrSubagent = errors.New("a subagent's session is read-only; talk to its parent")

// Finder is what a Discovery may do besides listing: give one session it found, with its
// transcript where it can be read; and say whether a session is free to resume, that is no
// process but Iridium's own uses it.
type Finder interface {
	Found(id string) (api.Session, *transcript.File, bool)
	Free(id string) error
}

func (m *Manager) finder() Finder {
	f, _ := m.o.Discovery.(Finder)
	return f
}

// found is session id as discovery found it, if Iridium does not host it; else the channel of
// that id. That one is asked for alone: listing them all to find it cost two
// queries a channel, for every session of a list and every block of a page (otae, 2026-11-25:
// the daemon at 350% CPU, no list in 150 s).
func (m *Manager) found(id string) (api.Session, *transcript.File, bool) {
	if s, tf, ok := m.discovered(id); ok {
		return s, tf, true
	}
	if b := m.chans.Load(); b != nil && b.one != nil {
		if s, ok := b.one(id); ok {
			return s, nil, true
		}
	}
	return api.Session{}, nil, false
}

// discovered is session id as discovery found it on disk.
func (m *Manager) discovered(id string) (api.Session, *transcript.File, bool) {
	if f := m.finder(); f != nil {
		return f.Found(id)
	}
	return api.Session{}, nil, false
}

// Called is what session id goes by: the name it was given, else its title; "" for one not known.
// What State says of it, without making its state.
func (m *Manager) Called(id string) string {
	var title string
	if h, err := m.get(id); err == nil {
		h.mu.Lock()
		title = h.titleLocked()
		h.mu.Unlock()
	} else if s, _, ok := m.found(id); ok {
		title = s.Title
	} else {
		return ""
	}
	return cmp.Or(m.o.Store.Named(id), title)
}

// Where is where session id is, as State says it (its id, computer and folder): what says who
// sees it, without making its state; false for one not known.
func (m *Manager) Where(id string) (api.Session, bool) {
	if h, err := m.get(id); err == nil {
		h.mu.Lock()
		defer h.mu.Unlock()
		return api.Session{ID: h.id, Computer: h.meta.Machine, Cwd: h.meta.Cwd}, true
	}
	if s, _, ok := m.found(id); ok {
		return api.Session{ID: s.ID, Computer: s.Computer, Cwd: s.Cwd}, true
	}
	return api.Session{}, false
}

// Told is what State says of session id that the database does not (its title, folder and
// computer), its title read from its record now: of one not taken up yet (Load), State has none.
func (m *Manager) Told(id string) (title, cwd, machine string) {
	h, err := m.get(id)
	if err != nil {
		s, _, _ := m.found(id)
		return s.Title, s.Cwd, s.Computer
	}
	if f := h.transcript(); f != nil {
		title, _ = f.Title()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return title, h.meta.Cwd, h.meta.Machine
}

// HasIR: session id's agent has an ir that reaches Iridium: one Iridium hosts. Not one another
// Iridium runs: its ir reaches that Iridium, where this channel is not.
func (m *Manager) HasIR(id string) bool {
	_, err := m.get(id)
	return err == nil
}

// SetChannels has all list the channels (docs/channels.md), each as a row with no agent (Channel):
// listed, named, pinned, grouped and archived as the sessions found on disk are; one is the one
// of an id, if there is one.
func (m *Manager) SetChannels(all func() []api.Session, one func(id string) (api.Session, bool)) {
	m.chans.Store(&channelRows{all: all, one: one})
}

// channelRows is how the channels are read (SetChannels).
type channelRows struct {
	all func() []api.Session
	one func(id string) (api.Session, bool)
}

// SetChannelLast has f give the last words a session is listed with when its channel says them
// rather than its record (record: the record's): one with other agents in it, where people and
// the others speak too (kumo, 2026-11-16); one whose last words were taken back (docs/channels.md
// "撤回"). ok false: its record's; nil: none.
func (m *Manager) SetChannelLast(f func(id string, record *api.LastSaid) (*api.LastSaid, bool)) {
	m.chanLast.Store(&f)
}

// channelLast puts in s's last words as its channel has them, and when.
func (m *Manager) channelLast(s *api.Session) {
	f := m.chanLast.Load()
	if f == nil {
		return
	}
	last, ok := (*f)(s.ID, s.Last)
	if !ok {
		return
	}
	s.Last = last
	if last != nil {
		s.UpdatedAt = max(s.UpdatedAt, last.At)
	}
}

func (m *Manager) channels() []api.Session {
	if b := m.chans.Load(); b != nil && b.all != nil {
		return b.all()
	}
	return nil
}

// ListChannel puts a new channel in the list: shown, and in its folder's group (the caller's, if
// that holds the folder).
func (m *Manager) ListChannel(id, machine, cwd, caller string, workspace int64) error {
	if _, err := m.o.Store.Show("", id); err != nil {
		return err
	}
	if workspace != 0 {
		if err := m.o.Store.Assign(id, workspace, true); err != nil {
			return err
		}
	} else {
		m.intoGroup(id, place.Key(place.Place{App: machine, Path: cwd}), caller)
	}
	m.RefreshSoon([]string{id})
	return nil
}

// Known: Iridium hosts session id, or found it on disk.
func (m *Manager) Known(id string) bool {
	if _, err := m.get(id); err == nil {
		return true
	}
	_, _, ok := m.found(id)
	return ok
}

// take is the hosted session of id, taking up one found on disk if no process uses it: from then
// on Iridium hosts it, resuming the agent's own session (--resume). One Iridium hosts that runs
// elsewhere now is not started either.
func (m *Manager) take(ctx context.Context, id string) (*Hosted, error) {
	f := m.finder()
	h, err := m.get(id)
	if err != nil {
		// A hosted Codex session named by its thread.
		if a := m.byAgentID(id); a != nil {
			h, err = a, nil
		}
	}
	if err == nil {
		// Free by the id the agent's processes and locks know it by (Codex: the thread).
		if as := h.discoveredAs(); f != nil && !h.isLive() {
			if err := f.Free(as); err != nil {
				return nil, fmt.Errorf("%w: %v", ErrElsewhere, err)
			}
		}
		return h, nil
	}
	if f == nil {
		return nil, err
	}
	s, _, ok := f.Found(id)
	if !ok {
		return nil, ErrNotFound
	}
	if s.Subagent {
		return nil, ErrSubagent
	}
	if err := f.Free(id); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrElsewhere, err)
	}
	// Every agent resumes a session by its id; one that makes its own (Codex's thread) by that,
	// the hosted one's id too.
	info, ok := agents.Get(s.Agent)
	if !ok {
		return nil, fmt.Errorf("resuming a %s session is not supported yet", s.Agent)
	}
	if s.Computer != "" {
		return nil, ErrOtherComputer
	}
	if st, err := os.Stat(s.Cwd); err != nil || !st.IsDir() || !filepath.IsAbs(s.Cwd) {
		return nil, fmt.Errorf("its folder is gone: %q", s.Cwd)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if h := m.hosted[id]; h != nil {
		return h, nil // taken meanwhile
	}
	mt := meta{ID: id, Agent: s.Agent, Cwd: s.Cwd, Created: time.Now().UnixMilli()}
	if info.OwnID {
		mt.AgentID = id // the agent's own id to resume (Codex's thread)
	}
	h = m.newHosted(mt)
	if err := os.MkdirAll(h.dir, 0o700); err != nil {
		return nil, err
	}
	if err := writeJSON(filepath.Join(h.dir, fileMeta), mt); err != nil {
		return nil, err
	}
	h.said = cached{title: s.Title, last: s.Last}
	if s.UpdatedAt > 0 {
		h.lastActive = time.UnixMilli(s.UpdatedAt)
		h.shownAt = h.lastActive
	}
	m.hosted[id] = h
	m.o.Logf("session %s: taken up from disk", id)
	return h, nil
}

// elsewhere marks a hosted session whose agent Iridium is not running but another process is;
// as: the id discovery finds it under. Discovery alone is asked: a channel is no hosted session,
// and runs nowhere.
func (m *Manager) elsewhere(s api.Session, as string) api.Session {
	if s.Live {
		return s
	}
	if f, _, ok := m.discovered(as); ok && f.Status == api.StatusElsewhere {
		s.Status, s.Live, s.Needs = api.StatusElsewhere, true, f.Needs
	}
	return s
}

// foreignState is the carried state of a session found on disk that Iridium does not host:
// read-only, no asks, no tasks; End is how far its transcript goes.
func (m *Manager) foreignState(id string, over map[string]store.Overlay) (*api.SessionState, error) {
	s, f, ok := m.found(id)
	if !ok {
		return nil, ErrNotFound
	}
	o := over[id]
	if over == nil {
		o = m.o.Store.Overlay(id)
	}
	s.Name, s.Pinned, s.Workspace, s.Color = o.Name, o.Pinned, o.Workspace, api.Color(o.Color)
	// Its own marker alone, as a hosted one's is read (shown): not every marker for one session.
	r, ok, _ := m.o.Store.ShownRow(string(s.Agent), s.ID)
	s.Archived = !(ok && r.Shown)
	m.markGone(&s, s.Channel && m.channelBusy(s.ID))
	m.parentOf(&s)
	s.Own = ownOf(s, o)
	st := &api.SessionState{Session: s, Asks: []api.Ask{}, Tasks: []api.Task{}}
	if f != nil {
		st.End, _ = f.Size()
	}
	m.channelState(harness.Ref{ID: id, As: id, Agent: s.Agent, Machine: s.Computer, Cwd: s.Cwd, Found: true, Status: s.Status}, st)
	api.NameModel(st)
	return st, nil
}

// parentOf names a subagent's parent, and a session's launcher, by Iridium's id: a hosted Codex
// session's thread is not.
func (m *Manager) parentOf(s *api.Session) {
	switch {
	case s.Subagent && s.Parent != "":
		if h := m.byAgentID(s.Parent); h != nil {
			s.Parent, s.Launcher = h.id, h.id
		}
	case s.Launcher != "":
		if h := m.byAgentID(s.Launcher); h != nil {
			s.Launcher = h.id
		}
	}
}

// readable is the session's transcript, hosted or found on disk; nil if there is none (yet) or
// it cannot be read. One found at another machine is mirrored here first (fetcher).
func (m *Manager) readable(id string) (*transcript.File, error) {
	if h, err := m.get(id); err == nil {
		return h.transcript(), nil
	}
	s, f, ok := m.found(id)
	if !ok {
		return nil, ErrNotFound
	}
	if fe, can := m.o.Discovery.(fetcher); can && s.Computer != "" {
		ctx, cancel := context.WithTimeout(m.ctx, time.Minute)
		defer cancel()
		if err := fe.Fetch(ctx, id); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// fetcher is a Discovery that mirrors a session found at another machine when it is read.
type fetcher interface {
	Fetch(ctx context.Context, id string) error
}

// Refresh is discovery telling what changed: the list again, and the state of each session
// named, hosted or not.
func (m *Manager) Refresh(ids []string) {
	m.publishList()
	m.publishStates(ids)
}

// RefreshSoon is Refresh with the list made again apart, after: what asked (a channel made, kumo
// 2026-11-26: the "+" waited on the whole list made twice, most of a second, more while
// discovery was busy) is answered at once; the sessions' own states are set first.
func (m *Manager) RefreshSoon(ids []string) {
	m.publishStates(ids)
	m.publishList()
}

// publishStates sets the carried state of each session of ids.
func (m *Manager) publishStates(ids []string) {
	over, _ := m.o.Store.Overlays()
	for _, id := range ids {
		// Closing: no more. Discovery's first look names every session found (1192 here, each
		// record read whole), and the daemon starting again for an update waited for all of
		// them before it ended, its sockets held and what was asked waiting (34 s; 2026-12-05).
		if m.ctx.Err() != nil {
			return
		}
		if h, err := m.get(id); err == nil {
			h.publish()
			continue
		}
		if st, err := m.foreignState(id, over); err == nil {
			m.o.Hub.Set("session:"+id, st)
		} else {
			m.o.Hub.Delete("session:" + id)
		}
	}
}

// intoGroup puts a new session in its folder's group at once (the deepest group holding its
// folder): not left in none till discovery sees its transcript. Without discovery, the caller's.
func (m *Manager) intoGroup(id, cwd, caller string) {
	g, ok := m.o.Discovery.(grouper)
	if !ok {
		if caller == "" {
			return
		}
		if prefer := m.o.Store.Overlay(caller).Workspace; prefer != 0 {
			if _, err := m.o.Store.AssignIfNew(id, prefer); err != nil {
				m.o.Logf("session %s: %v", id, err)
			}
		}
		return
	}
	if ws := g.GroupFor(cwd); ws != 0 {
		if _, err := m.o.Store.AssignAuto(id, ws); err != nil {
			m.o.Logf("session %s: %v", id, err)
		}
	}
}
