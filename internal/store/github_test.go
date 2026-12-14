package store

import (
	"path/filepath"
	"testing"
)

func wantGitHub(t *testing.T, s *Store, member, login, token string) {
	t.Helper()
	g, got, ok, err := s.GitHubToken(member)
	if err != nil || !ok || g.Member != member || g.Login != login || got != token {
		t.Fatalf("binding for %s: login %q, found %t, token matches %t, error %v", member, g.Login, ok, got == token, err)
	}
}

// 0.2.126 renamed a local binding without resealing it. Repair that row, without
// rewriting a newly bound account or claiming a token from a different identity.
func TestResealGitHub(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	member, rebound := s.Node()+"/old", s.Node()+"/new"
	if err := s.PutGitHub(GitHub{Member: "old", Login: "first"}, "old-token"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutGitHub(GitHub{Member: rebound, Login: "second"}, "new-token"); err != nil {
		t.Fatal(err)
	}
	legacy := s.Kept(githubKey + "old")
	if err := s.DeleteGitHub("old"); err != nil {
		t.Fatal(err)
	}
	other := []string{"peer/old", s.Node() + "/bot/old", s.Node() + "/wrong"}
	for _, id := range append([]string{member}, other...) {
		if err := s.Keep(githubKey+id, legacy); err != nil {
			t.Fatal(err)
		}
	}
	reboundValue := s.Kept(githubKey + rebound)
	for _, want := range []int{1, 0} {
		if n, err := s.ResealGitHub(); err != nil || n != want {
			t.Fatalf("resealed %d, want %d: %v", n, want, err)
		}
		wantGitHub(t, s, member, "first", "old-token")
		if s.Kept(githubKey+rebound) != reboundValue {
			t.Fatal("a rebound account changed")
		}
		for _, id := range other {
			if s.Kept(githubKey+id) != legacy {
				t.Errorf("changed binding for %s", id)
			}
		}
	}
}
