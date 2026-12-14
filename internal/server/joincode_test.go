package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/remote"
)

// A join code (docs/exec.md "接入码"): a person makes one in person, a computer pairing with it
// is that person's at once with no need asked and takes its TOKEN by its request, once; the code
// works once; a name taken is refused at once (409 name_taken), the code not spent, the same
// machine's too (every pairing a new app); an agent, an app, and anything but a computer get
// nothing by it.
func TestJoinCode(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.Remote = &remote.Hub{}
		s.WatchMachines()
	})
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo", Bash: true}, &inv)
	kumo := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad"}, &inv)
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
	listed := func(b *browser) []api.App {
		t.Helper()
		var as api.Apps
		if b == nil {
			l.want(200, "socket", "GET", "/v1/internal/apps", nil, &as)
		} else if st := b.do("GET", "/v1/internal/apps", nil, &as); st != 200 {
			t.Fatalf("apps: %d", st)
		}
		return as.Apps
	}
	join := func(owner *browser, c, name, machine string) (api.App, string) {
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
		apps := listed(owner)
		i := slices.IndexFunc(apps, func(a api.App) bool { return a.ID == info.ID })
		if i < 0 {
			t.Fatalf("%s not listed to its owner", info.ID)
		}
		return apps[i], got.Token
	}

	c := code(kumo)
	box, tok := join(kumo, c, "box", "box-hash")
	if box.Owner == nil || box.Owner.ID != me.Login || box.Type != api.TypeComputer || box.Name != "box" {
		t.Fatalf("kumo's computer: %+v %+v", box, box.Owner)
	}
	// Another login does not see kumo's personal computer.
	if slices.ContainsFunc(listed(pad), func(a api.App) bool { return a.ID == box.ID }) {
		t.Fatalf("kumo's personal computer leaked to pad")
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
	// A name taken, the same machine's too: refused at once, nothing made, the code kept for
	// another name.
	if err := l.s.st.SetMachine(box.ID, mustJSON(keptComputer{Computer: api.Computer{OS: "linux", Agents: []api.ExecAgent{}}, MachineID: "box-hash"})); err != nil {
		t.Fatal(err)
	}
	if _, err := l.s.gate().SetType(box.ID, api.TypeComputer); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"box", "BOX"} {
		if st, _, e := l.pairFrom("", api.PairRequest{Name: name, OS: "linux", MachineID: "box-hash", JoinCode: c}); st != 409 || e.Code != "name_taken" {
			t.Fatalf("by a taken name %q: %d %+v", name, st, e)
		}
	}
	if _, ok := l.s.gate().ByToken(tok); !ok {
		t.Fatal("the computer by the name lost its TOKEN")
	}
	// Taken between the check and the app made (a race): 409 as well, the code not spent.
	rec := httptest.NewRecorder()
	l.s.pairByCode(rec, api.PairRequest{Name: "box", OS: "linux", JoinCode: c}, "test", time.Now())
	var raced api.Error
	if _ = json.Unmarshal(rec.Body.Bytes(), &raced); rec.Code != 409 || raced.Code != "name_taken" {
		t.Fatalf("a lost race: %d %s", rec.Code, rec.Body)
	}
	again, _ := join(kumo, c, "box2", "box-hash")
	if again.ID == box.ID || again.Name != "box2" {
		t.Fatalf("by another name: %+v, was %+v", again, box)
	}
	// A guest's is the guest's.
	two, _ := join(pad, code(pad), "pad-box", "pad-hash")
	if two.Owner == nil || two.Owner.ID != padMe.Login {
		t.Fatalf("the guest's: %+v %+v", two, two.Owner)
	}
	// At the host in person: the owner's. An agent makes none.
	var hc api.JoinCode
	l.want(200, "socket", "POST", "/v1/internal/computers/code", nil, &hc)
	if h, _ := join(nil, hc.Code, "hosted", "h-hash"); h.Owner == nil || h.Owner.ID != l.s.meID() {
		t.Fatalf("made at the host: %+v", h.Owner)
	}
	l.want(403, "agent", "POST", "/v1/internal/computers/code", nil, nil)
}
