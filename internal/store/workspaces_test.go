package store

import (
	"path/filepath"
	"testing"
)

func TestWorkspaces(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ws, err := s.CreateWorkspace("w", "/w")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWorkspace("w2", "/w"); err != ErrWorkspacePath {
		t.Errorf("same folder: %v", err)
	}
	if err := s.Move("a", ws); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.AssignIfNew("a", 0); ok {
		t.Errorf("assigned again")
	}
	if ok, _ := s.AssignIfNew("b", 0); !ok {
		t.Errorf("b not assigned")
	}
	if n, _ := s.Adopt(ws, []string{"a", "b", "c"}); n != 2 {
		t.Errorf("adopted %d, want b and c", n)
	}
	if err := s.DeleteWorkspace(ws, false); err != nil {
		t.Fatal(err)
	}
	a, _ := s.Assignments()
	// All in none by hand, moved there or not: discovery leaves them; the folder marked.
	if len(a) != 3 || a["a"].Workspace != 0 || !a["a"].Manual || a["b"].Workspace != 0 || !a["b"].Manual {
		t.Errorf("after delete: %+v", a)
	}
	if u, _ := s.Ungrouped(); len(u) != 1 || u[0] != (Ungrouped{Path: "/w"}) {
		t.Errorf("ungrouped: %+v", u)
	}
	o, _ := s.Overlays()
	if o["a"].Workspace != 0 {
		t.Errorf("overlay: %+v", o["a"])
	}
	if err := s.DeleteWorkspace(ws, false); err != ErrNoWorkspace {
		t.Errorf("delete twice: %v", err)
	}
	if err := s.Regrouped("/w"); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.Ungrouped(); len(u) != 0 {
		t.Errorf("ungrouped after regrouped: %+v", u)
	}
	if err := s.UpdateWorkspace(ws, new("x"), nil); err != ErrNoWorkspace {
		t.Errorf("rename gone: %v", err)
	}
	// Grouped by discovery: only one in none not moved there by you.
	ws2, _ := s.CreateWorkspace("w2", "/w2")
	if ok, _ := s.AssignAuto("b", ws2); ok {
		t.Error("b, in none since its group was removed, grouped")
	}
	if ok, _ := s.AssignIfNew("e", 0); !ok {
		t.Error("e not assigned")
	}
	if ok, _ := s.AssignAuto("e", ws2); !ok {
		t.Error("e not grouped")
	}
	if ok, _ := s.AssignAuto("e", ws); ok {
		t.Error("e grouped twice")
	}
	if ok, _ := s.AssignAuto("d", ws2); !ok {
		t.Error("d, new, not grouped")
	}
	s.Move("c", 0)
	if ok, _ := s.AssignAuto("c", ws2); ok {
		t.Error("c, moved to none by you, grouped")
	}
}

func TestWorkspaceMigration86(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "db")
	atSchema(t, path, 85, func(exec func(string, ...any)) {
		exec("INSERT INTO workspaces(id,name,path,sort,created_at,creator,hidden,flat) VALUES(8,'project','/project',3,42,'owner',1,1)")
		exec("INSERT INTO assignments(session,workspace,manual,at) VALUES ('room',8,1,27),('loose',NULL,1,33)")
	})
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ws, err := db.Workspaces()
	if err != nil || len(ws) != 1 || ws[0].ID != 8 || ws[0].Name != "project" || ws[0].Path != "/project" || !ws[0].Flat {
		t.Fatalf("groups after upgrade: %+v %v", ws, err)
	}
	a, err := db.Assignments()
	if err != nil || len(a) != 2 || a["room"] != (Assignment{8, true}) || a["loose"] != (Assignment{0, true}) {
		t.Fatalf("assignments after upgrade: %+v %v", a, err)
	}
	for _, name := range []string{"a", "b"} {
		if _, err := db.CreateWorkspace(name, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.UpdateWorkspace(8, nil, new("")); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteWorkspace(8, false); err != nil {
		t.Fatal(err)
	}
	if marks, err := db.Ungrouped(); err != nil || len(marks) != 0 {
		t.Fatalf("unbound group left a folder mark: %+v %v", marks, err)
	}
}
