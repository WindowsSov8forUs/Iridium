package server

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/remote"
)

// A join code (docs/exec.md "接入码"): a person makes one in person, a computer pairing with it
// is that person's at once with no need asked and takes its TOKEN by its request, once; the code
// works once; the same machine joining again is the computer it was; a name taken gets a number;
// an agent, an app, and anything but a computer get nothing by it.
func TestJoinCode(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.Remote = &remote.Hub{Self: "host-hash"}
		s.WatchMachines()
	})
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo"}, &inv)
	kumo := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad", Guest: true}, &inv)
	pad := enter(l, inv.URL)
	var me, padMe api.Me
	kumo.do("GET", "/v1/internal/me", nil, &me)
	pad.do("GET", "/v1/internal/me", nil, &padMe)

	code := func(b *browser) string {
		t.Helper()
		var c api.JoinCode
		if st := b.do("POST", "/v1/internal/computers/code", nil, &c); st != 200 || c.Code == "" || c.ExpiresAt == 0 {
			t.Fatalf("code: %d %+v", st, c)
		}
		return c.Code
	}
	// join pairs a computer with a code: its TOKEN's app, as listed.
	state := func(req string) (int, api.PairState) {
		t.Helper()
		resp, err := http.Get(l.base + "/v1/internal/pair/" + req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var st api.PairState
		raw, _ := io.ReadAll(resp.Body)
		_ = json.Unmarshal(raw, &st)
		return resp.StatusCode, st
	}
	listed := func() []api.App {
		t.Helper()
		var as api.Apps
		l.want(200, "socket", "GET", "/v1/internal/apps", nil, &as)
		return as.Apps
	}
	join := func(c, name, machine string) (api.App, string) {
		t.Helper()
		st, p, e := l.pairFrom("", api.PairRequest{Name: name, OS: "linux", MachineID: machine, JoinCode: c})
		if st != 200 || p.Request == "" || p.Code != "" {
			t.Fatalf("pair with a code: %d %+v %+v", st, p, e)
		}
		hs, got := state(p.Request)
		if hs != 200 || got.Status != "allowed" || got.Token == "" {
			t.Fatalf("its request: %d %+v", hs, got.Status)
		}
		if hs, _ := state(p.Request); hs != 422 {
			t.Fatalf("the TOKEN given twice: %d", hs)
		}
		var ns api.Needs
		l.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
		if len(ns.Pending) != 0 {
			t.Fatalf("a need asked: %+v", ns.Pending)
		}
		info, ok := l.s.gate().ByToken(got.Token)
		if !ok {
			t.Fatal("the TOKEN is not one")
		}
		apps := listed()
		i := slices.IndexFunc(apps, func(a api.App) bool { return a.ID == info.ID })
		if i < 0 {
			t.Fatalf("%s not listed", info.ID)
		}
		return apps[i], got.Token
	}

	c := code(kumo)
	box, tok := join(c, "box", "box-hash")
	if box.Owner == nil || box.Owner.ID != me.Login || box.Type != api.TypeComputer || box.Name != "box" {
		t.Fatalf("kumo's computer: %+v %+v", box, box.Owner)
	}
	// Used: not again.
	if st, _, e := l.pairFrom("", api.PairRequest{Name: "other", OS: "linux", JoinCode: c}); st != 403 || e.Code != "bad_code" {
		t.Fatalf("a code twice: %d %+v", st, e)
	}
	if st, _, e := l.pairFrom("", api.PairRequest{Name: "other", OS: "linux", JoinCode: "NOTACODE"}); st != 403 || e.Code != "bad_code" {
		t.Fatalf("no code: %d %+v", st, e)
	}
	// Not a computer: refused, and the code is not spent on it.
	c = code(kumo)
	if st, _, e := l.pairFrom("", api.PairRequest{Name: "bot", Type: "bot", JoinCode: c}); st != 422 || e.Code != "bad_code" {
		t.Fatalf("a bot with a code: %d %+v", st, e)
	}
	// The same machine again: the computer it was, its TOKEN new, the old one void.
	if err := l.s.st.SetMachine(box.ID, mustJSON(keptComputer{Computer: api.Computer{OS: "linux", Agents: []api.ExecAgent{}}, MachineID: "box-hash"})); err != nil {
		t.Fatal(err)
	}
	again, tok2 := join(c, "renamed", "box-hash")
	if again.ID != box.ID || again.Name != "box" || tok2 == tok {
		t.Fatalf("the same machine: %+v, was %+v", again, box)
	}
	if _, ok := l.s.gate().ByToken(tok); ok {
		t.Fatal("the old TOKEN still stands")
	}
	// Another machine by a name taken: a name of its own. A guest's is the guest's.
	two, _ := join(code(pad), "box", "pad-hash")
	if two.ID == box.ID || two.Name != "box-2" || two.Owner == nil || two.Owner.ID != padMe.Login {
		t.Fatalf("the guest's: %+v %+v", two, two.Owner)
	}
	// At the host in person: nobody's. An agent makes none.
	var hc api.JoinCode
	l.want(200, "socket", "POST", "/v1/internal/computers/code", nil, &hc)
	if h, _ := join(hc.Code, "hosted", "h-hash"); h.Owner != nil {
		t.Fatalf("made at the host: %+v", h.Owner)
	}
	l.want(403, "agent", "POST", "/v1/internal/computers/code", nil, nil)
}
