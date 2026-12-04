package server

import (
	"errors"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
)

// fakeJoins is the settings the runtime follows, in memory.
type fakeJoins struct {
	mu   sync.Mutex
	list []api.Joined
}

func (f *fakeJoins) List() ([]api.Joined, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.list), nil
}

func (f *fakeJoins) Join(address string) (api.Joined, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	j := api.Joined{URL: address, Host: address[len("https://"):], Status: "配对码 ABC-DEF：在 " + address + " 的网页上核对后允许"}
	f.list = append(f.list, j)
	return j, nil
}

func (f *fakeJoins) Leave(address string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.list)
	f.list = slices.DeleteFunc(f.list, func(j api.Joined) bool { return j.URL == address })
	if len(f.list) == n {
		return errors.New("not joined")
	}
	return nil
}

// This computer as a computer of other Iridiums (joined.go): a person in person joins and leaves
// at once; an agent asks, and a person here allows it; a guest and its agents do neither.
func TestJoined(t *testing.T) {
	t.Parallel()
	fj := &fakeJoins{}
	l := startWith(t, func(s *Server, _ config.Config, _ string) { s.Joins = fj })
	var list []api.Joined
	l.want(200, "socket", "GET", "/v1/internal/joined", nil, &list)
	if len(list) != 0 {
		t.Fatalf("joined to none: %+v", list)
	}
	for _, bad := range []string{"", "https://other.example.com/x", "http://other.example.com", "ftp://x", "https://a b"} {
		l.want(400, "socket", "POST", "/v1/internal/joined", api.NewJoined{Address: bad}, nil)
	}
	var j api.Joined
	l.want(200, "socket", "POST", "/v1/internal/joined", api.NewJoined{Address: "Other.example.com/"}, &j)
	if j.URL != "https://other.example.com" || j.Host != "other.example.com" {
		t.Fatalf("joined: %+v", j)
	}

	// An agent: a need, the same one asked again; allowed by a person, done.
	agent := http.Header{"X-Iridium-Agent": {"1"}}
	var p, again api.Pending
	if code := l.doWith("socket", "POST", "/v1/internal/joined", api.NewJoined{Address: "https://b.example.com"}, &p, agent); code != 202 || p.Need.Kind != api.NeedComputerJoin || p.Need.Name != "https://b.example.com" {
		t.Fatalf("an agent's join: %d %+v", code, p)
	}
	if code := l.doWith("socket", "POST", "/v1/internal/joined", api.NewJoined{Address: "b.example.com"}, &again, agent); code != 202 || again.Need.ID != p.Need.ID {
		t.Fatalf("asked again: %d %+v", code, again)
	}
	l.want(200, "socket", "GET", "/v1/internal/joined", nil, &list)
	if len(list) != 1 {
		t.Fatalf("joined before the answer: %+v", list)
	}
	// Not the agent's own to allow.
	if code := l.doWith("socket", "POST", "/v1/internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: true}, nil, agent); code != http.StatusForbidden {
		t.Fatalf("the agent allowing its own need: %d", code)
	}
	var r api.NeedReply
	l.want(200, "socket", "POST", "/v1/internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: true}, &r)
	if r.State != "allowed" {
		t.Fatalf("allowed: %+v", r)
	}
	l.doWith("socket", "GET", "/v1/internal/joined", nil, &list, agent)
	if len(list) != 2 || list[1].Host != "b.example.com" || list[1].Status == "" {
		t.Fatalf("joined after: %+v", list)
	}

	// Leaving: an agent asks, denied: still joined; a person, at once.
	if code := l.doWith("socket", "DELETE", "/v1/internal/joined/b.example.com", nil, &p, agent); code != 202 || p.Need.Kind != api.NeedComputerLeave {
		t.Fatalf("an agent's leave: %d %+v", code, p)
	}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+p.Need.ID, api.NeedAnswer{Allow: false}, &r)
	l.want(200, "socket", "GET", "/v1/internal/joined", nil, &list)
	if r.State != "denied" || len(list) != 2 {
		t.Fatalf("denied: %+v %+v", r, list)
	}
	l.want(200, "socket", "DELETE", "/v1/internal/joined/B.example.com", nil, nil)
	l.want(422, "socket", "DELETE", "/v1/internal/joined/b.example.com", nil, nil)
	l.want(200, "socket", "GET", "/v1/internal/joined", nil, &list)
	if len(list) != 1 || list[0].Host != "other.example.com" {
		t.Fatalf("after leaving: %+v", list)
	}
}

// With nothing that joins here (the daemon alone): said so.
func TestJoinedNone(t *testing.T) {
	t.Parallel()
	l := start(t)
	var e api.Error
	if code := l.do("socket", "GET", "/v1/internal/joined", nil, &e); code != 422 || e.Code != "no_runtime" {
		t.Fatalf("%d %+v", code, e)
	}
}
