package server

import (
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/remote"
)

// The computers a person's turn is told (docs/inputs.md "电脑", kumo 2026-12-08): those its ir
// may use, each person their own, by name, with its system, one not connected said so; none for
// no one, another Iridium's person, an app.
func TestComputersOfPerson(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.Remote = &remote.Hub{}
		s.WatchMachines()
	})
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	kumo, err := l.s.gate().CreateWebLogin("kumo")
	if err != nil {
		t.Fatal(err)
	}
	otae, err := l.s.gate().CreateWebLogin("otae")
	if err != nil {
		t.Fatal(err)
	}
	pair := func(req api.PairRequest, pairer string) api.App {
		t.Helper()
		if code, _, e := l.pairFrom("", req); code != 200 {
			t.Fatalf("pair: %d %+v", code, e)
		}
		nd := l.pending()
		l.s.asks.take(nd.ID)
		tok, err := l.s.pairAllowed(nd, pairer)
		if err != nil {
			t.Fatal(err)
		}
		if err := l.s.st.SetMachine(tok.App.ID, mustJSON(keptComputer{Computer: api.Computer{OS: req.OS, Home: req.Home, Sep: "/", Agents: []api.ExecAgent{}}, MachineID: req.MachineID})); err != nil {
			t.Fatal(err)
		}
		if _, err := l.s.gate().SetType(tok.App.ID, api.TypeComputer); err != nil {
			t.Fatal(err)
		}
		return tok.App
	}
	pair(api.PairRequest{Name: "kumodeMacBoo", OS: "darwin", Home: "/Users/kumo", MachineID: "mac-hash"}, kumo.ID)
	pair(api.PairRequest{Name: "kumo-win", OS: "windows", Home: `C:\Users\kumo`, MachineID: "win-hash"}, kumo.ID)
	pair(api.PairRequest{Name: "otae-pc", OS: "linux", Home: "/home/otae", MachineID: "otae-hash"}, otae.ID)

	f := relayFacts{l.s}
	line := func(o gate.Identity) (string, bool) {
		who, cs, ok := f.Computers("s1", o)
		return assemble.ComputersLine(who, cs), ok
	}
	if got, ok := line(l.s.webWho(kumo.ID, "")); !ok || got != "kumo's computers: "+atRef("kumo-win")+" (Windows, not connected), "+atRef("kumodeMacBoo")+" (macOS, not connected)" {
		t.Errorf("kumo: %v %q", ok, got)
	}
	if got, ok := line(l.s.webWho(otae.ID, "Otae")); !ok || got != "otae's computers: "+atRef("otae-pc")+" (Linux, not connected)" {
		t.Errorf("otae: %v %q", ok, got)
	}
	// No one, an app's login, a person of another Iridium (its node's login): nothing to tell.
	for _, o := range []gate.Identity{gate.HostIdentity, {App: api.SystemID}, {App: "node-east", Login: "kumo", Name: "kumo"}} {
		if who, cs, ok := f.Computers("s1", o); ok {
			t.Errorf("%+v told %s %+v", o, who, cs)
		}
	}
}
