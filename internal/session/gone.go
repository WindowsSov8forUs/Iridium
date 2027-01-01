package session

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A row whose working folder is no longer on disk is archived for that (kumo, 2026-12-08;
// docs/channels.md "路径不存在"), apart from an archive by hand (the shown marker), and comes back
// when the folder does. The folders found gone are kept in the store (gone_folders), so a restart
// does not show them back for a moment; each folder is checked lazily when first listed, when its
// channel or session is entered, when a turn starts, or on manual Recheck, with no background
// polling loop. One whose computer is not connected is 已断开, never gone. A row whose agent works
// is not gone till its turn ends.

// ErrFolderGone: an agent was to start in a folder not on disk.
var ErrFolderGone = fault.New(fault.FolderGone, "路径不存在")

// FolderGoneError is ErrFolderGone with the folder.
type FolderGoneError struct{ Path string }

func (e *FolderGoneError) Error() string   { return "路径不存在：" + e.Path }
func (e *FolderGoneError) Is(t error) bool { return t == ErrFolderGone }

// goneState is what is known of the folders: those gone (since, ms), those looked at since the
// daemon started, those a computer would not say (not served there: never asked again), those to
// look at soon; and the rows the last list had gone.
type goneState struct {
	mu        sync.Mutex
	loaded    bool
	folders   map[store.GoneFolder]int64
	checked   map[store.GoneFolder]bool
	checkedAt map[store.GoneFolder]time.Time
	skip      map[store.GoneFolder]bool
	pending   map[store.GoneFolder]bool
	looking   bool
	rows      map[string]bool // nil before the first list
}

// goneDebounce avoids repeated stat calls on rapid consecutive reads of the same session/channel.
const goneDebounce = 2 * time.Second

// goneLoadLocked reads the folders kept gone, once.
func (m *Manager) goneLoadLocked() {
	g := &m.gone
	if g.loaded {
		return
	}
	g.loaded = true
	g.checked = map[store.GoneFolder]bool{}
	g.checkedAt = map[store.GoneFolder]time.Time{}
	g.skip = map[store.GoneFolder]bool{}
	g.pending = map[store.GoneFolder]bool{}
	f, err := m.o.Store.GoneFolders()
	if err != nil {
		m.o.Logf("session: gone folders: %v", err)
		f = map[store.GoneFolder]int64{}
	}
	g.folders = f
}

// folderOf is the folder row s works in, ok false if none is looked at: another Iridium's, one
// with no folder, one whose computer is not connected now.
func folderOf(s api.Session) (store.GoneFolder, bool) {
	if s.Node != "" || s.Cwd == "" || s.Computer != "" && s.Offline {
		return store.GoneFolder{}, false
	}
	return store.GoneFolder{Computer: s.Computer, Path: s.Cwd}, true
}

// working: a row whose agent is at a turn (or starting one, or waiting on an ask in it).
func working(st api.Status) bool {
	switch st {
	case api.StatusRunning, api.StatusStarting, api.StatusCompacting, api.StatusWaiting:
		return true
	}
	return false
}

// folderGone says whether folder f is known gone; look: one not looked at since the daemon
// started is looked at soon.
func (m *Manager) folderGone(f store.GoneFolder, look bool) bool {
	g := &m.gone
	g.mu.Lock()
	defer g.mu.Unlock()
	m.goneLoadLocked()
	if look && !g.checked[f] && !g.skip[f] && !g.pending[f] {
		g.pending[f] = true
		if !g.looking && m.ctx.Err() == nil {
			g.looking = true
			if !m.goTrack(m.lookPending) {
				g.looking = false
			}
		}
	}
	return g.folders[f] != 0
}

// markGone sets s.Gone (and Archived) if its folder is gone and it is not at work (busy: a
// channel's agent works for it). A row archived by hand is not looked at for it.
func (m *Manager) markGone(s *api.Session, busy bool) {
	f, ok := folderOf(*s)
	if !ok {
		return
	}
	if m.folderGone(f, !s.Archived) && !busy && !working(s.Status) {
		s.Gone, s.Archived = true, true
	}
}

// markGoneList marks the rows of list (List's), and has the state of each row that went or came
// back published again (its page's line, Satori's channel.get).
func (m *Manager) markGoneList(list []api.Session) {
	busy := map[string]bool{}
	for _, s := range list {
		if s.WorkChannel != "" && working(s.Status) {
			busy[s.WorkChannel] = true
		}
	}
	now := map[string]bool{}
	for i := range list {
		m.markGone(&list[i], list[i].Channel && busy[list[i].ID])
		if list[i].Gone {
			now[list[i].ID] = true
		}
	}
	g := &m.gone
	g.mu.Lock()
	was := g.rows
	g.rows = now
	g.mu.Unlock()
	if was == nil { // the first list: no state was published before it
		return
	}
	var changed []string
	for id := range now {
		if !was[id] {
			changed = append(changed, id)
		}
	}
	for id := range was {
		if !now[id] {
			changed = append(changed, id)
		}
	}
	if len(changed) > 0 && m.ctx.Err() == nil {
		slices.Sort(changed)
		m.goTrack(func() {
			m.publishStates(changed)
		})
	}
}

// channelBusy: an agent works for channel id now, as the list last said.
func (m *Manager) channelBusy(id string) bool {
	for _, s := range m.Listed() {
		if s.WorkChannel == id && working(s.Status) {
			return true
		}
	}
	return false
}

// lookPending looks at the folders waiting to be, till none are left.
func (m *Manager) lookPending() {
	g := &m.gone
	for {
		g.mu.Lock()
		var fs []store.GoneFolder
		for f := range g.pending {
			fs = append(fs, f)
		}
		clear(g.pending)
		if len(fs) == 0 || m.ctx.Err() != nil {
			g.looking = false
			g.mu.Unlock()
			return
		}
		g.mu.Unlock()
		m.lookFolders(m.ctx, fs)
	}
}

// lookFolders looks at each folder of fs, keeps what it finds, and has the list, the states and
// the groups made again if any went or came back; true if so.
func (m *Manager) lookFolders(ctx context.Context, fs []store.GoneFolder) bool {
	changed := false
	for _, f := range fs {
		gone, known, skip := m.lookFolder(ctx, f)
		g := &m.gone
		g.mu.Lock()
		m.goneLoadLocked()
		if skip {
			g.skip[f] = true
		}
		if !known {
			g.mu.Unlock()
			continue
		}
		g.checked[f] = true
		g.checkedAt[f] = time.Now()
		was := g.folders[f] != 0
		at := int64(0)
		if gone {
			at = time.Now().UnixMilli()
			if !was {
				g.folders[f] = at
			}
		} else {
			delete(g.folders, f)
		}
		g.mu.Unlock()
		if was != gone {
			changed = true
			if err := m.o.Store.SetGone(f, at); err != nil {
				m.o.Logf("session: keeping folder %s%s gone (%v): %v", where(f), f.Path, gone, err)
			}
			if gone {
				m.o.Logf("session: folder %s%s is gone: its rows go to the archive", where(f), f.Path)
			} else {
				m.o.Logf("session: folder %s%s is back", where(f), f.Path)
			}
		}
	}
	if changed {
		m.publishList()
		m.PublishGuilds()
	}
	return changed
}

func where(f store.GoneFolder) string {
	if f.Computer == "" {
		return ""
	}
	return f.Computer + ":"
}

// lookFolder says whether folder f is gone; known false where it could not be told (its
// computer not connected, an error other than its absence); skip: its computer will not say (not
// a folder it serves), so it is not asked again.
func (m *Manager) lookFolder(ctx context.Context, f store.GoneFolder) (gone, known, skip bool) {
	if f.Computer == "" {
		st, err := os.Stat(f.Path)
		switch {
		case err == nil:
			return !st.IsDir(), true, false
		case errors.Is(err, fs.ErrNotExist):
			return true, true, false
		}
		return false, false, false
	}
	hub := m.remoteHub()
	if hub == nil {
		return false, false, false
	}
	mc := hub.Find(f.Computer)
	if mc == nil {
		return false, false, false
	}
	if _, ok := mc.Hello(); !ok {
		return false, false, false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	st, err := mc.Stat(ctx, f.Path)
	switch {
	case err == nil:
		return st.Type != "dir", true, false
	case wire.IsCode(err, wire.CodeNotFound):
		return true, true, false
	case wire.IsCode(err, wire.CodeDenied), wire.IsCode(err, wire.CodeUnsupported):
		return false, false, true
	}
	return false, false, false
}

// CheckFolders looks at the folder of every row listed (not archived by hand, or gone) and of
// every folder group now; what is kept gone that nothing is in any more is let go. True if a row
// went or came back.
func (m *Manager) CheckFolders(ctx context.Context) bool {
	look := map[store.GoneFolder]bool{}
	held := map[store.GoneFolder]bool{}
	for _, s := range m.Listed() {
		if s.Node != "" || s.Cwd == "" {
			continue
		}
		f := store.GoneFolder{Computer: s.Computer, Path: s.Cwd}
		held[f] = true
		if _, ok := folderOf(s); ok && (!s.Archived || s.Gone) {
			look[f] = true
		}
	}
	if ws, err := m.o.Store.Workspaces(); err == nil {
		for _, w := range ws {
			if w.Path == "" {
				continue
			}
			p := place.FromKey(w.Path)
			f := store.GoneFolder{Computer: p.App, Path: p.Path}
			held[f], look[f] = true, true
		}
	}
	listed := m.Listed() != nil
	g := &m.gone
	g.mu.Lock()
	m.goneLoadLocked()
	var drop []store.GoneFolder
	for f := range g.folders {
		if !held[f] && listed {
			drop = append(drop, f)
			delete(g.folders, f)
		}
	}
	g.mu.Unlock()
	for _, f := range drop {
		if err := m.o.Store.SetGone(f, 0); err != nil {
			m.o.Logf("session: letting folder %s go: %v", f.Path, err)
		}
	}
	fs := make([]store.GoneFolder, 0, len(look))
	for f := range look {
		fs = append(fs, f)
	}
	slices.SortFunc(fs, func(a, b store.GoneFolder) int {
		return cmp.Or(cmp.Compare(a.Computer, b.Computer), cmp.Compare(a.Path, b.Path))
	})
	return m.lookFolders(ctx, fs)
}

// TouchFolder lazily checks the working folder of session or channel id when entered or read,
// debounced so rapid consecutive reads do not repeat stat calls. Local folders are checked
// inline; remote computer folders are queued asynchronously.
func (m *Manager) TouchFolder(ctx context.Context, id string) {
	w, ok := m.Where(id)
	if !ok || w.Cwd == "" {
		return
	}
	f := store.GoneFolder{Computer: w.Computer, Path: w.Cwd}
	now := time.Now()
	g := &m.gone
	g.mu.Lock()
	m.goneLoadLocked()
	if g.skip[f] || now.Sub(g.checkedAt[f]) < goneDebounce {
		g.mu.Unlock()
		return
	}
	g.checkedAt[f] = now
	if f.Computer != "" {
		if !g.pending[f] {
			g.pending[f] = true
			if !g.looking && m.ctx.Err() == nil {
				g.looking = true
				if !m.goTrack(m.lookPending) {
					g.looking = false
				}
			}
		}
		g.mu.Unlock()
		return
	}
	g.mu.Unlock()
	m.lookFolders(ctx, []store.GoneFolder{f})
}

// Recheck looks at the folder of session or channel id now (the page's 重新检查): true if it is
// still gone.
func (m *Manager) Recheck(ctx context.Context, id string) (bool, error) {
	_, gone, err := m.recheck(ctx, id)
	return gone, err
}

func (m *Manager) recheck(ctx context.Context, id string) (string, bool, error) {
	st, err := m.State(id)
	if err != nil {
		return "", false, err
	}
	f, ok := folderOf(st.Session)
	if !ok {
		return "", false, nil
	}
	m.lookFolders(ctx, []store.GoneFolder{f})
	m.SettleList()
	m.publishStates([]string{id})
	return f.Path, m.folderGone(f, false), nil
}

// goneAtStart: the agent of h is to start in a folder not on disk: kept so, and said with the
// folder.
func (m *Manager) goneAtStart(cwd string) error {
	st, err := os.Stat(cwd)
	if err == nil && st.IsDir() || err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	m.lookFolders(m.ctx, []store.GoneFolder{{Path: cwd}})
	return &FolderGoneError{Path: cwd}
}

// GoneSessions returns hosted session IDs that markGone treats as archived
// because their working folder is known gone (without triggering disk lookups).
func (m *Manager) GoneSessions(vis store.Visibility) map[string]bool {
	m.gone.mu.Lock()
	m.goneLoadLocked()
	if len(m.gone.folders) == 0 {
		m.gone.mu.Unlock()
		return nil
	}
	folders := maps.Clone(m.gone.folders)
	m.gone.mu.Unlock()

	m.mu.Lock()
	hosted := make([]*Hosted, 0, len(m.hosted))
	for _, h := range m.hosted {
		hosted = append(hosted, h)
	}
	m.mu.Unlock()

	var out map[string]bool
	for _, h := range hosted {
		if !h.shownIn(vis) {
			continue
		}
		h.mu.Lock()
		f, ok := folderOf(api.Session{Cwd: h.meta.Cwd, Computer: h.meta.Machine, Offline: h.offline()})
		busy := working(h.status())
		h.mu.Unlock()
		if !ok || busy || folders[f] == 0 {
			continue
		}
		if out == nil {
			out = make(map[string]bool)
		}
		out[h.id] = true
	}
	return out
}
