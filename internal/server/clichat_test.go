package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/remote"
)

// A computer's own TOKEN is its executor's alone (kumo, 2026-12-04): a person's computer's
// speaks for nobody, on the chat's routes as on any other. What a terminal's login (ir login)
// may use is the chat's routes (chatRoute).
func TestComputerTokenSpeaksForNobody(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.Remote = &remote.Hub{Self: "host-hash"}
		s.WatchMachines()
	})
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo"}, &inv)
	enter(l, inv.URL)
	kumo, ok := l.s.gate().Find("kumo")
	if !ok {
		t.Fatal("no login kumo")
	}
	if code, _, e := l.pairFrom("", api.PairRequest{Name: "mac", OS: "linux", Home: "/home/x", MachineID: "mac-hash"}); code != 200 {
		t.Fatalf("pair: %d %+v", code, e)
	}
	nd := l.pending()
	l.s.asks.take(nd.ID)
	mac, err := l.s.pairAllowed(nd, api.NeedAnswer{Allow: true}, kumo.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range [][2]string{{"POST", "/v1/meta"}, {"POST", "/v1/channel.list"}, {"GET", "/v1/internal/me"}, {"GET", "/v1/internal/needs"}} {
		var e api.Error
		if code := l.do(mac.Token, p[0], p[1], map[string]any{}, &e); code != http.StatusForbidden || e.Code != "no_permission" {
			t.Errorf("%s %s by kumo's computer's TOKEN: %d %+v", p[0], p[1], code, e)
		}
	}
	if code := l.doWith(mac.Token, "POST", "/v1/channel.list", map[string]any{}, nil, http.Header{HeaderLogin: {kumo.ID}}); code != http.StatusForbidden {
		t.Errorf("naming its owner: %d", code)
	}

	for p, want := range map[string]bool{
		"POST /v1/message.create": true, "POST /v1/meta": true, "GET /v1/events": true,
		"GET /v1/internal/me": true, "PUT /v1/internal/sessions/x/model": true, "POST /v1/internal/channels/x/members": true,
		"GET /v1/internal/needs": false, "POST /v1/internal/needs/x": false, "POST /v1/internal/invites": false,
		"PUT /v1/internal/public": false, "GET /v1/internal/secrets": false, "POST /v1/internal/computers/code": false,
		"POST /v1/internal/computers/x/shell": false, "GET /": false,
	} {
		var method, path string
		for i := range p {
			if p[i] == ' ' {
				method, path = p[:i], p[i+1:]
			}
		}
		if got := chatRoute(httptest.NewRequest(method, path, nil)); got != want {
			t.Errorf("chatRoute(%s) = %v", p, got)
		}
	}
}
