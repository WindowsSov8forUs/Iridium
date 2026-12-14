package discover

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/pathsafe"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// classify puts each session shown for the first time in a folder group (a workspace; the
// user, 2026-11-08: a group is only a folder), once: a subagent its launcher's; else the group of
// the deepest folder holding it; else a new group of its own folder, or of the outermost folder
// of the sessions seen in this same look that holds it. The home folder and / hold only sessions
// right in them, so one session there does not swallow every project. Hidden ones (the archive)
// wait for their first activity. Oldest first, so a launcher seen in the same look is put
// somewhere before the sessions it started. A session in none (made before groups were folders,
// or its group deleted) is put in one too, unless you moved it there. A session at another
// computer goes in a group of its folder there only if one was made by hand (kumo, 2026-12-08: a
// group is this server's, bound to a folder at a computer by hand alone); else it stays in none.
// A dsh session in none of DSH Desktop's workspaces there (loose: its 未分组) stays in none, not
// listed (the user, 2026-11-10).
// A group is never moved into another, nor its sessions (kumo, 2026-11-30; it was stored once, a
// group made later swallowing those already in its folder); every group is drawn at the top
// (2026-12-01). A folder whose group was removed, and those below it, get no group again: their
// sessions stay in none, till a group is made there by hand (otae, kumo, 2026-12-08).
func (x *Index) classify() {
	assigned, err := x.o.Store.Assignments()
	if err != nil {
		x.o.Logf("discover: %v", err)
		return
	}
	vis, err := x.o.Store.Visibility()
	if err != nil {
		x.o.Logf("discover: %v", err)
		return
	}
	roots := map[int64]string{}
	if ws, err := x.o.Store.Workspaces(); err == nil {
		roots = x.rootsOf(ws)
	}
	marks, err := x.o.Store.Ungrouped()
	if err != nil {
		x.o.Logf("discover: %v", err)
		return
	}
	type fresh struct {
		id, cwd, launcher string
		sub               bool
		remote            bool // at another computer
		at                time.Time
	}
	var news []fresh
	x.mu.Lock()
	for id, e := range x.entries {
		if x.loose(e) {
			continue
		}
		a, ok := assigned[id]
		if (!ok || a.Workspace == 0 && !a.Manual) && e.cwd != "" && vis.Shown(string(e.agent), id) {
			news = append(news, fresh{id: id, cwd: place.Key(place.Place{App: e.machine, Path: e.cwd}), launcher: x.launcherOf(e), sub: e.sub, remote: e.machine != "", at: e.mtime})
		}
	}
	x.mu.Unlock()
	slices.SortFunc(news, func(a, b fresh) int { return a.at.Compare(b.at) })
	for _, n := range news {
		ws := int64(0)
		// A subagent goes with its parent wherever it works.
		if a, ok := assigned[n.launcher]; ok && n.sub && n.launcher != "" && a.Workspace != 0 {
			ws = a.Workspace
		}
		if ws == 0 {
			ws = x.groupOf(n.cwd, roots)
			if x.ungrouped(n.cwd, roots[ws], marks) {
				continue // in a folder whose group was removed: in none
			}
		}
		if ws == 0 && n.remote {
			continue // at another computer, no group made there by hand: in none
		}
		if ws == 0 {
			// The outermost folder of this look's sessions holding it: made before those in its
			// subfolders are put, so they go in it.
			dir := n.cwd
			for _, o := range news {
				if !o.remote && len(o.cwd) < len(dir) && x.holds(o.cwd, n.cwd) {
					dir = o.cwd
				}
			}
			w, err := x.groupFor(dir)
			if err != nil {
				x.o.Logf("discover: a group for %s: %v", n.cwd, err)
				continue
			}
			ws, roots[w.ID] = w.ID, w.Path
		}
		ok, err := x.o.Store.AssignAuto(n.id, ws)
		if err != nil {
			x.o.Logf("discover: %v", err)
			return
		}
		if ok {
			assigned[n.id] = store.Assignment{Workspace: ws}
			x.Changed(n.id)
		}
	}
}

// holds: a group of folder root holds a session in cwd. The home folder and / hold only their own;
// so does another machine's home, or a drive's root there.
func (x *Index) holds(root, cwd string) bool {
	if root == "" || cwd == "" {
		return false
	}
	if root == "/" || root == x.o.Home || x.remoteTop(root) || x.isFlat(root) {
		return cwd == root
	}
	return within(cwd, root)
}

// rootsOf is each group's folder, by ID; it notes those split, for holds.
func (x *Index) rootsOf(ws []store.Workspace) map[int64]string {
	roots, flat := map[int64]string{}, map[string]bool{}
	for _, w := range ws {
		roots[w.ID] = w.Path
		if w.Flat {
			flat[w.Path] = true
		}
	}
	x.flatMu.Lock()
	x.flat = flat
	x.flatMu.Unlock()
	return roots
}

// isFlat: root is the folder of a group split (by 按子文件夹拆开, gone 2026-12-01), which holds
// only its own; those split before are kept so.
func (x *Index) isFlat(root string) bool {
	x.flatMu.Lock()
	defer x.flatMu.Unlock()
	return x.flat[root]
}

// remoteTop: root ("<machine>:<path>") is that machine's home or a root of its file system.
func (x *Index) remoteTop(root string) bool {
	machine, p, ok := strings.Cut(root, ":")
	if !ok || strings.HasPrefix(root, "/") {
		return false
	}
	if p == "/" || len(p) <= 3 && strings.HasSuffix(strings.TrimSuffix(p, "/"), ":") { // "/", "C:", "C:/"
		return true
	}
	if x.hub != nil {
		if mc := x.hub.Find(machine); mc != nil {
			if hi, _ := mc.Hello(); hi != nil && hi.Home != "" {
				return root == place.Key(place.Place{App: machine, Path: hi.Home})
			}
		}
	}
	// Not connected now: a folder where homes are.
	return homeLike.MatchString(p)
}

// scratch: root is a computer's scratch folder (api.ScratchDir in its home; the server's
// scratchAt), here or at another machine ("<machine>:<path>").
func (x *Index) scratch(root string) bool {
	machine, p, ok := strings.Cut(root, ":")
	if !ok || strings.HasPrefix(root, "/") || filepath.IsAbs(root) {
		return x.o.Home != "" && root == filepath.Join(x.o.Home, api.ScratchDir)
	}
	if x.hub != nil {
		if mc := x.hub.Find(machine); mc != nil {
			if hi, _ := mc.Hello(); hi != nil && hi.Home != "" {
				return root == place.Key(place.Place{App: machine, Path: remote.Join(hi.Sep, hi.Home, api.ScratchDir)})
			}
		}
	}
	// Not connected now: Iridium in a folder where homes are.
	home, ok := strings.CutSuffix(strings.TrimSuffix(p, "/"), "/"+api.ScratchDir)
	return ok && homeLike.MatchString(home)
}

// homeLike: a home folder on Windows, macOS or Linux, '/'-separated.
var homeLike = regexp.MustCompile(`^(?:[A-Za-z]:/Users/[^/]+|/Users/[^/]+|/home/[^/]+|/root)/?$`)

// ungrouped: cwd is in a folder whose group was removed (marks), or below it, deeper than root, the
// folder of the group holding it now ("" none): no group is made for it, nor is it put in that one.
func (x *Index) ungrouped(cwd, root string, marks []store.Ungrouped) bool {
	for _, m := range marks {
		if len(m.Path) > len(root) && (cwd == m.Path || !m.Only && within(cwd, m.Path)) {
			return true
		}
	}
	return false
}

// groupOf is the group of the deepest folder holding cwd; 0 if none does.
func (x *Index) groupOf(cwd string, roots map[int64]string) int64 {
	best, depth := int64(0), -1
	for ws, root := range roots {
		if x.holds(root, cwd) && len(root) > depth {
			best, depth = ws, len(root)
		}
	}
	return best
}

// GroupFor is the group a session in cwd goes in as it is made (the session manager, before its
// transcript is there): the deepest holding it; else a new group of cwd. 0 if it cannot be had,
// or cwd is in a folder whose group was removed (classify). At another computer ("<computer>:
// <path>"): only a group made there by hand holds it; none is made (kumo, 2026-12-08).
func (x *Index) GroupFor(cwd string) int64 {
	ws, err := x.o.Store.Workspaces()
	if err != nil {
		x.o.Logf("discover: %v", err)
		return 0
	}
	marks, err := x.o.Store.Ungrouped()
	if err != nil {
		x.o.Logf("discover: %v", err)
		return 0
	}
	roots := x.rootsOf(ws)
	id := x.groupOf(cwd, roots)
	if x.ungrouped(cwd, roots[id], marks) {
		return 0
	}
	if id != 0 || machineOf(cwd) != "" {
		return id
	}
	w, err := x.groupFor(cwd)
	if err != nil {
		x.o.Logf("discover: a group for %s: %v", cwd, err)
		return 0
	}
	return w.ID
}

// HolderOf is the group a folder cwd is listed under now (the deepest holding it), made none of:
// 0 if none holds it. cwd at another machine: "<machine>:<path>".
func (x *Index) HolderOf(cwd string) int64 {
	ws, err := x.o.Store.Workspaces()
	if err != nil {
		return 0
	}
	return x.groupOf(cwd, x.rootsOf(ws))
}

// groupFor makes the group of folder cwd, named as the folder; the one there if it is.
func (x *Index) groupFor(cwd string) (store.Workspace, error) {
	cwd = place.Key(place.Place{Path: cwd})
	id, err := x.o.Store.CreateWorkspace(oneLine(filepath.Base(cwd)), cwd)
	if errors.Is(err, store.ErrWorkspacePath) {
		ws, err := x.o.Store.Workspaces()
		if err != nil {
			return store.Workspace{}, err
		}
		for _, w := range ws {
			if w.Path == cwd {
				return w, nil
			}
		}
		return store.Workspace{}, store.ErrWorkspacePath
	}
	if err != nil {
		return store.Workspace{}, err
	}
	x.Changed()
	return store.Workspace{ID: id, Name: filepath.Base(cwd), Path: cwd}, nil
}

// within: folder key (place.Key) path is key dir or below it, at the same computer.
func within(path, dir string) bool {
	p, d := place.FromKey(path), place.FromKey(dir)
	return p.App == d.App && pathsafe.Within(p.Path, d.Path)
}

// ---- workspaces ----

func (x *Index) Workspaces() ([]api.Workspace, error) {
	ws, err := x.o.Store.Workspaces()
	if err != nil {
		return nil, err
	}
	keys, err := x.o.Store.GroupOrder()
	if err != nil {
		return nil, err
	}
	gone, err := x.o.Store.GoneFolders()
	if err != nil {
		x.o.Logf("discover: gone folders: %v", err)
	}
	out := make([]api.Workspace, 0, len(ws))
	faces, err := x.o.Store.Faces()
	if err != nil {
		return nil, err
	}
	for _, w := range ws {
		g := x.workspace(w, gone)
		if v := faces.Versions[store.GuildAvatarKey(w.ID)]; v != "" {
			g.Avatar = fmt.Sprintf("/v1/internal/guilds/%d/avatar?v=%s", w.ID, v)
		}
		out = append(out, g)
	}
	// In the order they were dragged to; those never dragged after them, as made.
	rank := func(w api.Workspace) int {
		if i := slices.Index(keys, groupKey(w.ID)); i >= 0 {
			return i
		}
		return len(keys)
	}
	slices.SortStableFunc(out, func(a, b api.Workspace) int { return rank(a) - rank(b) })
	return out, nil
}

// goneGroup: the folder of the group of path is gone (session/gone.go looks), at this computer
// or at one connected now: a computer not connected is 已断开, never gone.
func (x *Index) goneGroup(gone map[store.GoneFolder]int64, path string) bool {
	p := place.FromKey(path)
	if gone[store.GoneFolder{Computer: p.App, Path: p.Path}] == 0 {
		return false
	}
	return p.App == "" || x.connected(p.App)
}

// connected: computer id is connected now; none with no executors to know (no hub).
func (x *Index) connected(id string) bool {
	if x.hub == nil {
		return false
	}
	mc := x.hub.Find(id)
	if mc == nil {
		return false
	}
	_, ok := mc.Hello()
	return ok
}

// workspace is group w as the API gives it: at another computer, that computer, its name and
// whether it is connected; its folder gone by gone (Store.GoneFolders; nil none).
func (x *Index) workspace(w store.Workspace, gone map[store.GoneFolder]int64) api.Workspace {
	if w.Path == "" {
		return api.Workspace{ID: w.ID, Name: w.Name, Color: api.Color(w.Color)}
	}
	out := api.Workspace{ID: w.ID, Name: w.Name, Path: w.Path, Color: api.Color(w.Color), Only: x.onlyOwn(w), Scratch: x.scratch(w.Path), Gone: x.goneGroup(gone, w.Path)}
	if p := place.FromKey(w.Path); p.App != "" {
		out.Computer, out.ComputerName, out.Folder = p.App, x.computerName(p.App), p.Path
		// Its computer not connected (none known without executors): 已断开.
		out.Offline = x.hub != nil && !x.connected(p.App)
	}
	return out
}

// computerName is computer id's name now, as the server names its app (SetNames); "" unknown.
func (x *Index) computerName(id string) string {
	if f := x.computerNames.Load(); f != nil {
		return (*f)(id)
	}
	return ""
}

// SetNames tells the index the name of each computer joined here (by its app ID; "" none), for
// its groups (api.Workspace.ComputerName), and lists them again.
func (x *Index) SetNames(f func(id string) string) {
	x.computerNames.Store(&f)
	x.Changed()
}

// onlyOwn: group w holds only the sessions right in its folder (/, a home, one split; holds).
func (x *Index) onlyOwn(w store.Workspace) bool {
	return w.Path == "/" || w.Path == x.o.Home || x.remoteTop(w.Path) || w.Flat
}

// groupKey is a group's key in the stored order.
func groupKey(id int64) string { return "w" + strconv.FormatInt(id, 10) }

// CreateWorkspace makes the group of folder path by hand (POST internal/guilds): absolute here, or
// "<computer>:<path with />" at a computer (place.Key; the one way a group is made there); name ""
// is the folder's name. It takes no session already grouped. A folder whose group was removed is
// grouped again from now on.
func (x *Index) CreateWorkspace(path, name string, color ...api.Color) (api.Workspace, error) {
	var c api.Color
	if len(color) > 0 {
		c = color[0]
		if !validColor(c) {
			return api.Workspace{}, ErrColor
		}
	}
	at := place.FromKey(path)
	if at.App == "" && path != "" {
		path = filepath.Clean(path)
		at.Path = path
	}
	if name = oneLine(name); name == "" {
		if path == "" {
			return api.Workspace{}, errors.New("a group needs a name")
		}
		name = folderName(at.Path)
	}
	id, err := x.o.Store.CreateWorkspace(name, path)
	if err != nil {
		return api.Workspace{}, err
	}
	if c != "" {
		if err := x.o.Store.SetWorkspaceColor(id, string(c)); err != nil {
			return api.Workspace{}, err
		}
		if path != "" && filepath.IsAbs(path) {
			if err := x.o.Store.SetFolderColor(path, string(c)); err != nil {
				return api.Workspace{}, err
			}
		}
	}
	if path != "" {
		if err := x.o.Store.Regrouped(path); err != nil {
			return api.Workspace{}, err
		}
	}
	x.Changed()
	return x.workspace(store.Workspace{ID: id, Name: name, Path: path, Color: string(c)}, nil), nil
}

// folderName is the last name of folder p ('/' or '\'-separated); p itself at a root.
func folderName(p string) string {
	t := strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(t, `/\`); i >= 0 && i < len(t)-1 {
		return t[i+1:]
	}
	if t == "" {
		return p
	}
	return t
}

func (x *Index) UpdateWorkspace(id int64, name, path *string) error {
	if name != nil {
		n := oneLine(*name)
		if n == "" {
			return errors.New("a group needs a name")
		}
		name = &n
	}
	if err := x.o.Store.UpdateWorkspace(id, name, path); err != nil {
		return err
	}
	if path != nil && *path != "" {
		if err := x.o.Store.Regrouped(*path); err != nil {
			return err
		}
	}
	x.Changed()
	return nil
}

// SetWorkspaceColor tags group id with colour c ("" clears it) and syncs its local folder mark if bound.
func (x *Index) SetWorkspaceColor(id int64, c api.Color) error {
	if !validColor(c) {
		return ErrColor
	}
	w, err := x.o.Store.Workspace(id)
	if err != nil {
		return err
	}
	if err := x.o.Store.SetWorkspaceColor(id, string(c)); err != nil {
		return err
	}
	if w.Path != "" && filepath.IsAbs(w.Path) {
		if err := x.o.Store.SetFolderColor(filepath.Clean(w.Path), string(c)); err != nil {
			return err
		}
	}
	x.Changed()
	return nil
}

// validGroupKey checks that k is a non-zero local group key ("w<id>") or a linked node's group key ("w<node>/<id>").
func validGroupKey(k string) bool {
	rest, ok := strings.CutPrefix(k, "w")
	if !ok || rest == "" {
		return false
	}
	if node, id, remote := strings.Cut(rest, "/"); remote {
		if node == "" || strings.ContainsAny(node, "/ \t\n\r") {
			return false
		}
		n, err := strconv.ParseInt(id, 10, 64)
		return err == nil && n > 0
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	return err == nil && n > 0
}

// SetGroupOrder persists the sidebar group order (local "w<id>" and linked "w<node>/<id>" keys)
// and publishes the updated carried guilds state.
func (x *Index) SetGroupOrder(keys []string) error {
	const maxGroupOrder = 512
	if len(keys) > maxGroupOrder {
		return errors.New("too many group keys")
	}
	seen := make(map[string]bool, len(keys))
	clean := make([]string, 0, len(keys))
	for _, k := range keys {
		if !validGroupKey(k) {
			return fmt.Errorf("bad group key %q", k)
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		clean = append(clean, k)
	}
	if err := x.o.Store.SetGroupOrder(clean); err != nil {
		return err
	}
	x.publishGuilds()
	return nil
}

// MoveGroup puts group id at position among the groups (0 first, as Workspaces lists them),
// preserving any linked node group keys already recorded in group_order.
func (x *Index) MoveGroup(id int64, position int) error {
	ws, err := x.Workspaces()
	if err != nil {
		return err
	}
	localKeys := make(map[string]bool, len(ws))
	found := false
	for _, w := range ws {
		if w.ID == id {
			found = true
		}
		localKeys[groupKey(w.ID)] = true
	}
	if !found {
		return store.ErrNoWorkspace
	}
	stored, err := x.o.Store.GroupOrder()
	if err != nil {
		return err
	}
	target := groupKey(id)
	keys := make([]string, 0, len(ws)+len(stored))
	seen := make(map[string]bool, len(ws)+len(stored))
	for _, k := range stored {
		if k == target || seen[k] {
			continue
		}
		if strings.Contains(k, "/") || localKeys[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	for _, w := range ws {
		k := groupKey(w.ID)
		if k == target || seen[k] {
			continue
		}
		seen[k] = true
		keys = append(keys, k)
	}
	keys = slices.Insert(keys, max(0, min(position, len(keys))), target)
	if err := x.o.Store.SetGroupOrder(keys); err != nil {
		return err
	}
	x.publishGuilds()
	return nil
}

// Marks are the folders marked by hand: colour, pin, the key it was dragged to.
func (x *Index) Marks() ([]api.FolderMark, error) {
	st := x.o.Store
	order, err := st.FolderOrder()
	if err != nil {
		return nil, err
	}
	pinned, err := st.FolderPins()
	if err != nil {
		return nil, err
	}
	colors, err := st.FolderColors()
	if err != nil {
		return nil, err
	}
	m := map[string]*api.FolderMark{}
	at := func(p string) *api.FolderMark {
		if m[p] == nil {
			m[p] = &api.FolderMark{Path: p}
		}
		return m[p]
	}
	for p, o := range order {
		at(p).Order = o
	}
	for _, p := range pinned {
		at(p).Pinned = true
	}
	for p, c := range colors {
		at(p).Color = api.Color(c)
	}
	out := make([]api.FolderMark, 0, len(m))
	for _, f := range m {
		out = append(out, *f)
	}
	slices.SortFunc(out, func(a, b api.FolderMark) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// MarkFolder marks the folder of path (as grouped) as p says, and carries it.
func (x *Index) MarkFolder(path string, p api.FolderPatch) error {
	if path == "" || len(path) > 4096 {
		return errors.New("no folder path")
	}
	if p.Color != nil {
		if !validColor(*p.Color) {
			return ErrColor
		}
		if !filepath.IsAbs(path) {
			return errors.New("a colour goes on a folder here (an absolute path)")
		}
	}
	st := x.o.Store
	if p.Order != nil {
		if err := st.SetFolderOrder(path, *p.Order); err != nil {
			return err
		}
	}
	if p.Pinned != nil {
		if err := st.SetFolderPinned(path, *p.Pinned); err != nil {
			return err
		}
	}
	if p.Color != nil {
		clean := filepath.Clean(path)
		if err := st.SetFolderColor(clean, string(*p.Color)); err != nil {
			return err
		}
		if err := st.SetWorkspaceColorByPath(clean, string(*p.Color)); err != nil {
			return err
		}
	}
	x.publishGuilds()
	return nil
}

// Guilds is the carried state "guilds".
func (x *Index) Guilds() (api.Guilds, error) {
	ws, err := x.Workspaces()
	if err != nil {
		return api.Guilds{}, err
	}
	marks, err := x.Marks()
	if err != nil {
		return api.Guilds{}, err
	}
	order, err := x.o.Store.GroupOrder()
	if err != nil {
		return api.Guilds{}, err
	}
	return api.Guilds{Guilds: ws, Folders: marks, Order: order}, nil
}

func (x *Index) publishGuilds() {
	if x.o.Hub == nil {
		return
	}
	g, err := x.Guilds()
	if err != nil {
		x.o.Logf("discover: guilds: %v", err)
		return
	}
	x.o.Hub.Set("guilds", g)
}

// DeleteWorkspace removes a group: its sessions go to none (未分组, Satori's loose) and stay
// there, and its folder, and those below it, get no group again till one is made there by hand
// (classify; otae, kumo, 2026-12-08). A group of / or a home, which held only its own, marks
// only its own.
func (x *Index) DeleteWorkspace(id int64) error {
	before, err := x.o.Store.Assignments()
	if err != nil {
		return err
	}
	ws, err := x.o.Store.Workspaces()
	if err != nil {
		return err
	}
	only := false
	if i := slices.IndexFunc(ws, func(w store.Workspace) bool { return w.ID == id }); i >= 0 {
		only = x.onlyOwn(ws[i])
	}
	if err := x.o.Store.DeleteWorkspace(id, only); err != nil {
		return err
	}
	var ids []string
	for sid, a := range before {
		if a.Workspace == id {
			ids = append(ids, sid)
		}
	}
	x.Changed(ids...)
	x.Changed()
	return nil
}

// ErrNoName: an agent's name for its session that is nothing once cleaned.
var ErrNoName = errors.New("no name")

// Patch changes what lies over session id: its name, pin, colour, workspace (archiving is the session
// manager's: it is the shown marker's, and stops a hosted agent). A move sticks.
func (x *Index) Patch(id string, p api.SessionPatch) error {
	st := x.o.Store
	if p.Color != nil && !validColor(*p.Color) {
		return ErrColor
	}
	if p.Workspace != nil {
		if err := st.Move(id, *p.Workspace); err != nil {
			return err
		}
	}
	if p.Name != nil && p.ByAgent {
		name := transcript.CleanName(*p.Name)
		if name == "" {
			return ErrNoName
		}
		if err := st.SetAgentName(id, name); err != nil {
			return err
		}
	} else if p.Name != nil {
		if err := st.SetName(id, oneLine(*p.Name)); err != nil {
			return err
		}
	}
	if p.Pinned != nil {
		if err := st.SetPinned(id, *p.Pinned); err != nil {
			return err
		}
	}
	if p.Color != nil {
		if err := st.SetColor(id, string(*p.Color)); err != nil {
			return err
		}
	}
	if p.Order != nil {
		if err := st.SetOrder(id, *p.Order); err != nil {
			return err
		}
	}
	x.Changed(id)
	return nil
}

// machineOf is the computer of a group's path: "" for this one's (absolute here, a Windows drive
// too), else the "<computer>" of "<computer>:<path>" (place.Key).
func machineOf(path string) string {
	return place.FromKey(path).App
}
