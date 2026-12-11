package link

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

// fakeLocal is a Local that does nothing.
type fakeLocal struct{}

func (fakeLocal) Peer(app, name string) (string, error) { return "app", nil }
func (fakeLocal) Origin() string                        { return "" }
func (fakeLocal) Node() string                          { return "linklinklinklink" }
func (fakeLocal) Back(string, string, []api.PairLogin) (string, string, error) {
	return "app", "tok", nil
}
func (fakeLocal) Face() []byte                  { return nil }
func (fakeLocal) PeerFace(string, []byte) error { return nil }

// The links kept: 0600, TOKEN and all, read back as written; given out with no TOKEN.
func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", FileName)
	m, err := New(path, fakeLocal{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	l, err := Check(NewLink{URL: "http://127.0.0.1:1", Token: "ir_TOPSECRETTOKEN", Offered: []OfferState{{Agent: api.AgentClaude}}})
	if err != nil {
		t.Fatal(err)
	}
	told := 0
	m.OnTokens = func() { told++ }
	v, err := m.Add(l)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the file: %v %v", fi, err)
	}
	for _, x := range []any{v, m.List()} {
		b, _ := json.Marshal(x)
		if strings.Contains(string(b), "TOPSECRET") || strings.Contains(strings.ToLower(string(b)), "token") {
			t.Errorf("given out: %s", b)
		}
	}
	if m.Tokens()[l.ID] != "ir_TOPSECRETTOKEN" || told != 1 {
		t.Errorf("tokens: %v, told %d", m.Tokens(), told)
	}
	again, err := New(path, fakeLocal{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.List(); len(got) != 1 || got[0].ID != l.ID || got[0].Offered[0].Login != "claude" {
		t.Errorf("read back: %+v", got)
	}
	if k, ok := again.get(l.ID); !ok || k.Token != "ir_TOPSECRETTOKEN" {
		t.Errorf("kept: %+v", k)
	}
	if err := m.Remove("nosuch"); !errors.Is(err, ErrNoLink) {
		t.Errorf("remove none: %v", err)
	}
	if err := m.Remove(l.ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "TOPSECRET") || told != 2 {
		t.Errorf("after removing: %s, told %d", b, told)
	}
}

// upgradedOffers are the links kept as kept (from before 0.2.114), read as they are, then made over
// once by UpgradeOffers (server upgrade 0.2.121-link-offers) and kept so.
func upgradedOffers(t *testing.T, kept string) *Manager {
	t.Helper()
	path := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(path, []byte(kept), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := New(path, fakeLocal{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	var was file
	if err := json.Unmarshal([]byte(kept), &was); err != nil {
		t.Fatal(err)
	}
	if got := m.List(); len(got) != 1 || len(got[0].Offered) != len(was.Links[0].Offered) {
		t.Fatalf("read as kept: %+v", got)
	}
	if n, err := m.UpgradeOffers(); n != 1 || err != nil {
		t.Fatalf("upgrade: %d %v", n, err)
	}
	if n, err := m.UpgradeOffers(); n != 0 || err != nil {
		t.Fatalf("again: %d %v", n, err)
	}
	again, err := New(path, fakeLocal{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := again.List(), m.List(); len(a) != len(b) || len(a[0].Offered) != len(b[0].Offered) {
		t.Fatalf("not kept: %+v, %+v", a, b)
	}
	return again
}

// An offer's login is its kind, one each: one named apart (a role's name, Fable) is its kind, kept
// ones too (0.2.114).
func TestOffersByKind(t *testing.T) {
	l, err := Check(NewLink{URL: "http://127.0.0.1:1", Offered: []OfferState{{Login: "Fable", Agent: api.AgentClaude}, {Agent: api.AgentPi}}})
	if err != nil || len(l.Offered) != 2 || l.Offered[0].Login != "claude" || l.Offered[1].Login != "pi" {
		t.Fatalf("%+v %v", l.Offered, err)
	}
	if _, err := Check(NewLink{URL: "http://127.0.0.1:1", Offered: []OfferState{{Agent: api.AgentClaude}, {Login: "Fable", Agent: api.AgentClaude}}}); !errors.Is(err, ErrBad) {
		t.Errorf("claude twice: %v", err)
	}
	m := upgradedOffers(t, `{"links": [{"id": "l1", "url": "http://127.0.0.1:1", "offered": [{"login": "claude", "agent": "claude"}, {"login": "克劳德大小姐", "agent": "claude"}, {"login": "Fable", "agent": "claude", "cwd": "/x"}, {"login": "色色肥鱼", "agent": "pi", "cwd": "/y"}]}]}`)
	got := m.List()
	if len(got) != 1 || len(got[0].Offered) != 2 || got[0].Offered[0].Login != "claude" || got[0].Offered[1].Login != "pi" || got[0].Offered[1].Cwd != "/y" {
		t.Errorf("kept before: %+v", got)
	}
}
