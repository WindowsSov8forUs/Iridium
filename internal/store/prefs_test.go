package store

import (
	"path/filepath"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

// A member's settings for the page are its own, and kept across a restart.
func TestPrefs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iridium.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if p := s.Prefs("web/a"); p != (api.Prefs{}) {
		t.Fatalf("none set: %+v", p)
	}
	must(t, s.SetPrefs("web/a", api.Prefs{Sidebar: api.SidebarFlat}))
	if p := s.Prefs("web/b"); p != (api.Prefs{}) {
		t.Fatalf("another's: %+v", p)
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if p := s.Prefs("web/a"); p.Sidebar != api.SidebarFlat {
		t.Fatalf("after a restart: %+v", p)
	}
}
