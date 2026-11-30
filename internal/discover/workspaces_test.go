package discover

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A session at another machine that discovery put in a group of another machine's (its executor
// paired again: a new terminal ID; or its caller's across machines, as once was) goes to the group
// of its folder at its machine now; one you moved there stays.
func TestRegroupRemote(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	x := New(Options{Store: st, Home: "/home/u", Logf: t.Logf})
	old, err := st.CreateWorkspace("Starmod", "old:C:/Code/Starmod")
	if err != nil {
		t.Fatal(err)
	}
	add := func(id, cwd string) {
		x.entries[id] = &entry{onDisk: onDisk{id: id, agent: api.AgentDsh}, glimpse: glimpse{cwd: cwd}, mtime: time.Now(), machine: "new"}
		if _, err := st.Show(string(api.AgentDsh), id); err != nil {
			t.Fatal(err)
		}
	}
	coord, err := st.CreateWorkspace("coord", "k:/srv/coord")
	if err != nil {
		t.Fatal(err)
	}
	st.SetMachine("k", []byte(`{}`)) // a machine still there
	local, err := st.CreateWorkspace("ir", "/home/u/ir")
	if err != nil {
		t.Fatal(err)
	}
	add("across", `C:\Code\Starmod`)
	if _, err := st.AssignAuto("across", coord); err != nil {
		t.Fatal(err)
	}
	add("here", `C:\Code\Starmod`)
	if _, err := st.AssignAuto("here", local); err != nil {
		t.Fatal(err)
	}
	add("auto", `C:\Code\Starmod`)
	add("moved", `C:\Code\Starmod`)
	add("drive", `C:\`)
	add("deep", `C:\x`)
	if _, err := st.AssignAuto("auto", old); err != nil {
		t.Fatal(err)
	}
	if err := st.Move("moved", old); err != nil {
		t.Fatal(err)
	}
	x.classify()
	a, _ := st.Assignments()
	ws, _ := st.Workspaces()
	path := map[int64]string{}
	for _, w := range ws {
		path[w.ID] = w.Path
	}
	if got := path[a["auto"].Workspace]; got != "new:C:/Code/Starmod" {
		t.Errorf("auto: in %q, want new:C:/Code/Starmod", got)
	}
	for _, id := range []string{"across", "here"} {
		if got := path[a[id].Workspace]; got != "new:C:/Code/Starmod" || a[id].Manual {
			t.Errorf("%s: in %q, want new:C:/Code/Starmod, as discovery put it", id, got)
		}
	}
	if a["moved"].Workspace != old || !a["moved"].Manual {
		t.Errorf("moved: %+v, want left in %d", a["moved"], old)
	}
	// A drive's root there holds only its own, as / here does.
	if got := path[a["deep"].Workspace]; got != "new:C:/x" {
		t.Errorf("deep: in %q, want new:C:/x", got)
	}
}

// A dsh session in none of DSH Desktop's workspaces (its 未分组) stays in none, not grouped; one
// filed under a workspace there is grouped by its folder. One put in a group before stays.
func TestLooseRemote(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	x := New(Options{Store: st, Home: "/home/u", Logf: t.Logf})
	chats, err := st.CreateWorkspace("新聊天", "m:C:/Users/o/Documents/DSH/2026-11-02/新聊天")
	if err != nil {
		t.Fatal(err)
	}
	add := func(id, cwd string, at time.Time) {
		x.entries[id] = &entry{onDisk: onDisk{id: id, agent: api.AgentDsh}, glimpse: glimpse{cwd: cwd}, mtime: at, machine: "m"}
		if _, err := st.Show(string(api.AgentDsh), id); err != nil {
			t.Fatal(err)
		}
	}
	quiet := time.Now().Add(-time.Hour)
	add("old", `C:\Users\o\Documents\DSH\2026-11-02\新聊天`, quiet)
	add("new", `C:\Users\o\Documents\DSH\2026-11-03\新聊天`, quiet)
	add("filed", `C:\Code\Starmod`, quiet)
	if _, err := st.AssignAuto("old", chats); err != nil {
		t.Fatal(err)
	}
	x.filed["m"] = map[string]bool{"filed": true}
	x.classify()
	a, _ := st.Assignments()
	if a["old"].Workspace != chats {
		t.Errorf("old: %+v, want left in %d", a["old"], chats)
	}
	if got, ok := a["new"]; ok && got.Workspace != 0 {
		t.Errorf("new: %+v, want in none", got)
	}
	if a["filed"].Workspace == 0 {
		t.Errorf("filed: %+v, want a group of its folder", a["filed"])
	}
	x.mu.Lock()
	loose := x.loose(x.entries["new"])
	x.mu.Unlock()
	if !loose {
		t.Error("new: its row not loose")
	}
}

// A session made is put in the deepest group holding its folder, its machine's: one at another
// machine is grouped by its own folder there (the page hangs it under its launcher).
func TestGroupForAcrossMachines(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	x := New(Options{Store: st, Home: "/home/u", Logf: t.Logf})
	remoteGroup, _ := st.CreateWorkspace("Starmod", "m:C:/Code/Starmod")
	localGroup, _ := st.CreateWorkspace("ir", "/home/u/ir")
	webGroup, _ := st.CreateWorkspace("web", "/home/u/ir/web")
	if got := x.GroupFor("/home/u/ir/docs"); got != localGroup {
		t.Errorf("here: %d, want %d", got, localGroup)
	}
	if got := x.GroupFor("/home/u/ir/web/src"); got != webGroup {
		t.Errorf("here, in a group inside another: %d, want the deepest, %d", got, webGroup)
	}
	if got := x.GroupFor("m:C:/Code/Starmod/x"); got != remoteGroup {
		t.Errorf("at m: %d, want %d", got, remoteGroup)
	}
	if got := x.GroupFor("m:/home/u/ir/x"); got == localGroup || got == webGroup || got == 0 {
		t.Errorf("at m, at a path a group here has: %d", got)
	}
	if got := x.GroupFor("/srv/other"); got == localGroup || got == 0 {
		t.Errorf("here, elsewhere: %d", got)
	}
}

// nestRig is an index of a store of its own, and a way to show it sessions at machine m (oldest
// first, as added; put in group ws, if not 0).
func nestRig(t *testing.T) (*Index, *store.Store, func(id, cwd string, ws int64)) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	x := New(Options{Store: st, Home: "/home/u", Logf: t.Logf})
	x.filed["m"] = map[string]bool{}
	at := time.Now().Add(-time.Hour)
	add := func(id, cwd string, ws int64) {
		at = at.Add(time.Second)
		x.entries[id] = &entry{onDisk: onDisk{id: id, agent: api.AgentDsh}, glimpse: glimpse{cwd: cwd}, mtime: at, machine: "m"}
		x.filed["m"][id] = true
		if _, err := st.Show(string(api.AgentDsh), id); err != nil {
			t.Fatal(err)
		}
		if ws != 0 {
			if _, err := st.AssignAuto(id, ws); err != nil {
				t.Fatal(err)
			}
		}
	}
	return x, st, add
}

// pathsOf is where each session is, by its group's folder.
func pathsOf(t *testing.T, st *store.Store) map[string]string {
	t.Helper()
	a, err := st.Assignments()
	if err != nil {
		t.Fatal(err)
	}
	ws, _ := st.Workspaces()
	path := map[int64]string{}
	for _, w := range ws {
		path[w.ID] = w.Path
	}
	out := map[string]string{}
	for id, x := range a {
		out[id] = path[x.Workspace]
	}
	return out
}

// A group in another's folder stays a group of its own, with its sessions, as the other is made
// and as discovery looks again (kumo, 2026-11-30: B at A/B was moved into A once A was a group).
// What lies in which is the page's. A new session goes in the deepest group holding it.
func TestNoNest(t *testing.T) {
	x, st, add := nestRig(t)
	b, err := st.CreateWorkspace("B", "m:/p/A/B")
	if err != nil {
		t.Fatal(err)
	}
	add("b1", "/p/A/B", b)
	add("b2", "/p/A/B/sub", b)
	x.classify()
	add("a", "/p/A", 0) // A becomes a group
	x.classify()
	add("deep", "/p/A/B/new", 0)
	add("beside", "/p/A/other", 0)
	for range 3 {
		x.classify()
	}
	got := pathsOf(t, st)
	want := map[string]string{"b1": "m:/p/A/B", "b2": "m:/p/A/B", "a": "m:/p/A", "deep": "m:/p/A/B", "beside": "m:/p/A"}
	for id, p := range want {
		if got[id] != p {
			t.Errorf("%s: in %q, want %q", id, got[id], p)
		}
	}
	if _, err := st.Workspace(b); err != nil {
		t.Errorf("B: %v, want kept", err)
	}
}

// Groups made before (by an older Iridium, or one after another) are left as they are, those in
// another's folder too: nothing moved, none dropped. Sessions seen at once (an executor paired)
// make one group of the outermost folder of theirs holding the others, not one a subfolder; a
// home folder's group holds only its own.
func TestNoNestKept(t *testing.T) {
	x, st, add := nestRig(t)
	group := func(path string) int64 {
		id, err := st.CreateWorkspace(filepath.Base(path), path)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	uc := group("m:C:/Code/Ds_Benchmark/UC")
	hy4 := group("m:C:/Code/Ds_Benchmark/hy4")
	bench := group("m:C:/Code/Ds_Benchmark")
	add("uc", `C:\Code\Ds_Benchmark\UC`, uc)
	add("hy4", `C:\Code\Ds_Benchmark\hy4`, hy4)
	add("bench", `C:\Code\Ds_Benchmark`, bench)
	add("fresh", `C:\Code\Ds_Benchmark\UC\y`, 0)
	x.classify()
	got := pathsOf(t, st)
	for id, p := range map[string]string{"uc": "m:C:/Code/Ds_Benchmark/UC", "hy4": "m:C:/Code/Ds_Benchmark/hy4", "bench": "m:C:/Code/Ds_Benchmark", "fresh": "m:C:/Code/Ds_Benchmark/UC"} {
		if got[id] != p {
			t.Errorf("%s: in %q, want %q", id, got[id], p)
		}
	}
	for _, id := range []int64{uc, hy4, bench} {
		if _, err := st.Workspace(id); err != nil {
			t.Errorf("group %d: %v, want kept", id, err)
		}
	}

	// Seen at once: the subfolders' oldest, their parent's last.
	x, st, add = nestRig(t)
	add("x", `D:\Work\proj\a\x`, 0)
	add("a", `D:\Work\proj\a`, 0)
	add("b", `D:\Work\proj\b`, 0)
	add("proj", `D:\Work\proj`, 0)
	add("home", `C:\Users\o`, 0)
	add("docs", `C:\Users\o\Documents\a`, 0)
	x.classify()
	got = pathsOf(t, st)
	for id, p := range map[string]string{"x": "m:D:/Work/proj", "a": "m:D:/Work/proj", "b": "m:D:/Work/proj", "proj": "m:D:/Work/proj", "home": "m:C:/Users/o", "docs": "m:C:/Users/o/Documents/a"} {
		if got[id] != p {
			t.Errorf("at once, %s: in %q, want %q", id, got[id], p)
		}
	}
}

// A group split at its folder keeps only the sessions right in it; those in its subfolders are
// grouped again by their folders, a subfolder's in its parent's, and the split group swallows them
// no more. One of this machine's you put in a group there stays where you put it; a session in
// that group's folder goes in it, the deepest.
func TestSplitAndFollow(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	x := New(Options{Store: st, Home: "/home/u", Logf: t.Logf})
	filed := map[string]bool{}
	add := func(id, cwd, machine string, agent api.Agent) {
		x.entries[id] = &entry{onDisk: onDisk{id: id, agent: agent}, glimpse: glimpse{cwd: cwd}, mtime: time.Now(), machine: machine}
		if _, err := st.Show(string(agent), id); err != nil {
			t.Fatal(err)
		}
		filed[id] = true
	}
	otc, _ := st.CreateWorkspace("otc", "m:C:/Code/otc")
	add("root", `C:\Code`, "m", api.AgentDsh)
	add("otc", `C:\Code\otc`, "m", api.AgentDsh)
	add("bench", `C:\Code\Ds_Benchmark`, "m", api.AgentDsh)
	add("hy4", `C:\Code\Ds_Benchmark\hy4`, "m", api.AgentDsh)
	add("coord", "/home/u", "", api.AgentClaude)
	x.filed["m"] = filed
	if err := st.Move("coord", otc); err != nil {
		t.Fatal(err)
	}
	x.classify()
	a, _ := st.Assignments()
	code := a["root"].Workspace
	for _, id := range []string{"bench", "hy4"} {
		if a[id].Workspace != code || a[id].Manual {
			t.Errorf("%s: %+v, want in Code's group %d", id, a[id], code)
		}
	}
	if a["otc"].Workspace != otc || a["otc"].Manual {
		t.Errorf("otc: %+v, want in its folder's group %d", a["otc"], otc)
	}
	if a["coord"].Workspace != otc || !a["coord"].Manual {
		t.Errorf("coord: %+v, want left in %d", a["coord"], otc)
	}

	if err := x.SplitWorkspace(code); err != nil {
		t.Fatal(err)
	}
	x.classify()
	a, _ = st.Assignments()
	ws, _ := st.Workspaces()
	path := map[int64]string{}
	for _, w := range ws {
		path[w.ID] = w.Path
	}
	for id, want := range map[string]string{"root": "m:C:/Code", "otc": "m:C:/Code/otc", "bench": "m:C:/Code/Ds_Benchmark", "hy4": "m:C:/Code/Ds_Benchmark"} {
		if got := path[a[id].Workspace]; got != want {
			t.Errorf("%s in %q, want %q", id, got, want)
		}
	}
}

// A subagent goes with its parent, put by hand in a group of another machine, and stays there:
// not taken for one put there by discovery, regrouped (and published) on every look.
func TestSubagentNotStray(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	x := New(Options{Store: st, Home: "/home/u", Logf: t.Logf})
	there, _ := st.CreateWorkspace("Starmod", "m:C:/Code/Starmod")
	for _, e := range []*entry{
		{onDisk: onDisk{id: "p", agent: api.AgentClaude}, glimpse: glimpse{cwd: "/home/u/ir"}, mtime: time.Now()},
		{onDisk: onDisk{id: "s", agent: api.AgentClaude}, glimpse: glimpse{cwd: "/home/u/ir", sub: true, parent: "p"}, mtime: time.Now()},
	} {
		x.entries[e.id] = e
		if _, err := st.Show(string(e.agent), e.id); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Move("p", there); err != nil {
		t.Fatal(err)
	}
	x.classify()
	for i := range 3 {
		x.mu.Lock()
		clear(x.changed)
		x.mu.Unlock()
		x.classify()
		a, _ := st.Assignments()
		x.mu.Lock()
		changed := x.changed["s"]
		x.mu.Unlock()
		if a["s"].Workspace != there || a["s"].Manual || changed {
			t.Errorf("look %d: s %+v, changed %v; want left with its parent in %d", i, a["s"], changed, there)
		}
	}
}

// A group says whether it holds only its own folder (Workspace.only: /, the home folder, a drive's
// root or a home at another machine, one split), so the page finds the group a place is in as
// this groups.
func TestWorkspacesOnly(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	x := New(Options{Store: st, Home: "/home/u", Logf: t.Logf})
	want := map[string]bool{"/": true, "/home/u": true, "/home/u/ir": false, "m:C:/": true, "m:C:/Users/o": true, "m:C:/Code": false, "/srv/split": true}
	for p := range want {
		if _, err := st.CreateWorkspace(filepath.Base(p), p); err != nil {
			t.Fatal(err)
		}
	}
	ws, _ := st.Workspaces()
	for _, w := range ws {
		if w.Path == "/srv/split" {
			if err := st.SplitWorkspace(w.ID, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := x.Workspaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range got {
		if w.Only != want[w.Path] {
			t.Errorf("%s: only %v, want %v", w.Path, w.Only, want[w.Path])
		}
	}
}
