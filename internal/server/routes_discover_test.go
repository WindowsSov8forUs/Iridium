package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/session"
)

func TestWorkspacesAndFolders(t *testing.T) {
	t.Parallel()
	// The session manager's discovery is this index: a session made goes in its group at once.
	var d *discover.Index
	s, _, work := setupWith(t, func(o *session.Options) {
		empty := t.TempDir()
		d = discover.New(discover.Options{ClaudeDir: o.Config.ClaudeHome, CodexHome: empty, PiSessions: empty, DshHome: empty, Store: o.Store, Hub: o.Hub, Procs: discover.ProcFS{Root: empty}, Logf: t.Logf, Settle: 10 * time.Millisecond})
		o.Discovery = d
	})
	root := filepath.Dir(work)
	d.SetOnChange(s.m.Refresh)
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s.Discover, s.Folders = d, discover.DefaultFolders(root)
	srv := httptest.NewServer(s.Handler(false))
	defer srv.Close()
	c, base := srv.Client(), srv.URL

	// The picker: folders only, sorted, no hidden ones; a new folder.
	os.MkdirAll(filepath.Join(work, "Zed"), 0o700)
	os.MkdirAll(filepath.Join(work, "alpha"), 0o700)
	os.MkdirAll(filepath.Join(work, ".git"), 0o700)
	os.WriteFile(filepath.Join(work, "README"), nil, 0o600)
	var fl api.Folders
	if code := call(t, c, "GET", base+"/v1/internal/folders?path="+work, nil, &fl); code != 200 || !slices.Equal(fl.Folders, []string{"alpha", "Zed"}) || fl.Parent != root {
		t.Fatalf("folders: %d %+v", code, fl)
	}
	var made api.FolderReply
	if code := call(t, c, "POST", base+"/v1/internal/folders", api.NewFolder{Path: work, Name: "proj"}, &made); code != 200 || made.Path != filepath.Join(work, "proj") {
		t.Fatalf("new folder: %d %+v", code, made)
	}
	if code := call(t, c, "POST", base+"/v1/internal/folders", api.NewFolder{Path: work, Name: "proj"}, nil); code != http.StatusConflict {
		t.Errorf("new folder twice: %d", code)
	}
	if code := call(t, c, "GET", base+"/v1/internal/folders?path=/", nil, nil); code != http.StatusForbidden {
		t.Errorf("outside the home: %d", code)
	}

	// Groups: none made by hand (the user, 2026-11-08); a channel made with an agent in a folder
	// makes its group, which is renamed and listed. The channel and its agent's session are each
	// a row, both in the group.
	if code := call(t, c, "POST", base+"/v1/internal/workspaces", map[string]string{"path": made.Path}, nil); code != http.StatusNotFound {
		t.Errorf("a workspace made by hand: %d", code)
	}
	created, code := createAt(t, c, base, api.NewSession{Agent: api.AgentClaude, Cwd: made.Path, Text: "hi"})
	if code != 200 {
		t.Fatalf("new session: %d", code)
	}
	agent := agentAt(t, c, base, created)
	var list []api.Workspace
	var sessions []api.Session
	grouped := func() bool {
		if len(list) != 1 || len(sessions) != 2 {
			return false
		}
		ids := []string{sessions[0].ID, sessions[1].ID}
		return slices.Contains(ids, created) && slices.Contains(ids, agent) && sessions[0].Workspace == list[0].ID && sessions[1].Workspace == list[0].ID
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		list, _ = d.Workspaces()
		sessions = sessionsAt(t, c, base)
		if grouped() {
			break
		}
	}
	if !grouped() || list[0].Name != "proj" || list[0].Path != made.Path {
		t.Fatalf("the channel's and its agent's group: %+v %+v", list, sessions)
	}
	if code := call(t, c, "PATCH", base+"/v1/internal/guilds/"+strconv.FormatInt(list[0].ID, 10), api.GuildPatch{Name: new("Project"), Position: new(0)}, nil); code != 200 {
		t.Errorf("rename: %d", code)
	}
	list, _ = d.Workspaces()
	if len(list) != 1 || list[0].Name != "Project" {
		t.Errorf("workspaces: %+v", list)
	}
	// Opened on the page: the agent's session is a person's; its channel is no session.
	sessions = sessionsAt(t, c, base)
	if len(sessions) != 2 {
		t.Fatalf("rows: %+v", sessions)
	}
	for _, row := range sessions {
		switch row.ID {
		case agent:
			if !row.Own || row.Bare {
				t.Errorf("a session opened on the page not own: %+v", row)
			}
		case created:
			if !row.Bare || row.Own {
				t.Errorf("the channel as listed: %+v", row)
			}
		default:
			t.Errorf("a row of neither: %+v", row)
		}
	}
	yes, name := true, "named"
	if code := patchAt(t, c, base, created, api.SessionPatch{Pinned: &yes, Name: &name}); code != 200 {
		t.Fatalf("patch: %d", code)
	}
	if code := patchAt(t, c, base, "00000000-0000-4000-8000-000000000000", api.SessionPatch{Pinned: &yes}); code != http.StatusUnprocessableEntity {
		t.Errorf("patch of no session: %d", code)
	}
}

// A session on disk from before Iridium watched is the archive: listed archived. Restored, it
// is shown; archived again, it stays so till its transcript grows.
func TestArchiveFound(t *testing.T) {
	t.Parallel()
	var d *discover.Index
	var cfg config.Config
	s, cfg, work := setupWith(t, func(o *session.Options) {
		empty := t.TempDir()
		d = discover.New(discover.Options{ClaudeDir: o.Config.ClaudeHome, CodexHome: empty, PiSessions: empty, DshHome: empty, Store: o.Store, Hub: o.Hub, Procs: discover.ProcFS{Root: empty}, Logf: t.Logf, Settle: 10 * time.Millisecond})
		o.Discovery = d
	})
	id := "77777777-7777-4777-8777-777777777777"
	dir := filepath.Join(cfg.ClaudeHome, "projects", "-old")
	os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, id+".jsonl")
	os.WriteFile(path, []byte(`{"type":"user","message":{"role":"user","content":"long ago"},"cwd":"`+work+`"}`+"\n"), 0o600)
	past := time.Now().Add(-time.Hour)
	os.Chtimes(path, past, past)
	d.SetOnChange(s.m.Refresh)
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s.Discover = d
	srv := httptest.NewServer(s.Handler(false))
	defer srv.Close()
	c, base := srv.Client(), srv.URL
	archived := func() bool {
		t.Helper()
		l := sessionsAt(t, c, base)
		for _, x := range l {
			if x.ID == id {
				return x.Archived
			}
		}
		t.Fatalf("%s not listed: %+v", id, l)
		return false
	}
	if !archived() {
		t.Fatal("an old session is shown")
	}
	no, yes := false, true
	if code := patchAt(t, c, base, id, api.SessionPatch{Archived: &no}); code != 200 || archived() {
		t.Fatalf("restore: %d", code)
	}
	if code := patchAt(t, c, base, id, api.SessionPatch{Archived: &yes}); code != 200 || !archived() {
		t.Fatalf("archive: %d", code)
	}
	d.Scan()
	if !archived() {
		t.Fatal("back with no growth")
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"again"}]}}` + "\n")
	f.Close()
	d.Scan()
	if archived() {
		t.Fatal("it grew: shown again")
	}
}
