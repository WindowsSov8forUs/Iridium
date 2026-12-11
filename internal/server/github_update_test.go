package server

import (
	"testing"

	"github.com/kumoSleeping/iridium/internal/store"
)

// UpdateGitHubTokens returns only approved local non-guest logins' GitHub tokens, earliest bound
// first; guest logins and remote members are never used by the updater.
func TestUpdateGitHubTokens(t *testing.T) {
	l := start(t)

	owner := l.s.personID(l.s.meID())
	guestLogin, err := l.s.gate().CreateWebLogin("upd-guest")
	if err != nil {
		t.Fatal(err)
	}
	admin2, err := l.s.gate().CreateWebLogin("upd-admin2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.s.st.SetLoginGuest(admin2.ID, false); err != nil {
		t.Fatal(err)
	}
	l.s.guestChanged(admin2.ID)

	if err := l.s.st.PutGitHub(store.GitHub{Member: owner, Login: "owner", At: 100}, "tok-owner"); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.PutGitHub(store.GitHub{Member: l.s.personID(guestLogin.ID), Login: "guest", At: 200}, "tok-guest"); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.PutGitHub(store.GitHub{Member: l.s.personID(admin2.ID), Login: "admin2", At: 300}, "tok-admin2"); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.PutGitHub(store.GitHub{Member: "other-node/someone", Login: "remote", At: 50}, "tok-remote"); err != nil {
		t.Fatal(err)
	}

	got := l.s.UpdateGitHubTokens()
	want := []string{"tok-owner", "tok-admin2"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("UpdateGitHubTokens() = %v, want %v", got, want)
	}

	if err := l.s.st.DeleteGitHub(owner); err != nil {
		t.Fatal(err)
	}
	got = l.s.UpdateGitHubTokens()
	if len(got) != 1 || got[0] != "tok-admin2" {
		t.Fatalf("after unbind owner: %v, want [tok-admin2]", got)
	}
}
