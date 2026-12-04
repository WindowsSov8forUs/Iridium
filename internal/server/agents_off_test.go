package server

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// A computer with agents pairs; what an older one wants (2026-11-30: no permissions) is read and
// dropped. Its agents are on till turned off in its page; one turned off is marked in the list and
// not started there. One on the host carries none. A bot allowed is a guest, as every app is.
func TestAgentsOffAndHomeScope(t *testing.T) {
	t.Parallel()
	l := startWith(t, func(s *Server, _ config.Config, _ string) {
		s.Remote = &remote.Hub{Self: "host-hash"}
		s.WatchMachines()
	})
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	ask := func(req api.PairRequest) (api.Pairing, api.Need) {
		t.Helper()
		code, p, e := l.pairFrom("", req)
		if code != 200 {
			t.Fatalf("pair: %d %+v", code, e)
		}
		return p, l.pending()
	}
	dsh := []api.ExecAgent{{Agent: "dsh", Version: "0.2.2"}}
	_, nd := ask(api.PairRequest{Name: "lab", OS: "linux", Home: "/home/lab", MachineID: "other", Agents: dsh, Wants: json.RawMessage(`{"agents":["*"],"scope":["lab:/home/lab"]}`)})
	if nd.Pair == nil || nd.Pair.Wants != nil {
		t.Fatalf("what it wants dropped: %+v", nd.Pair)
	}
	// Allowed by another name, dsh off from the start.
	l.want(200, "socket", "POST", "/v1/internal/needs/"+nd.ID, api.NeedAnswer{Allow: true, Name: "lab-pc", AgentsOff: []string{"dsh"}}, nil)
	var as api.Apps
	l.want(200, "socket", "GET", "/v1/internal/apps", nil, &as)
	i := slices.IndexFunc(as.Apps, func(a api.App) bool { return a.Name == "lab-pc" })
	if i < 0 {
		t.Fatalf("the computer listed: %+v", as.Apps)
	}
	if off, _ := l.s.st.AgentsOff(as.Apps[i].ID); !slices.Equal(off, []string{"dsh"}) {
		t.Fatalf("turned off as allowed: %v", off)
	}
	// On the host: no agents; said to be on Iridium's machine, its home another user's or Iridium's.
	_, nd = ask(api.PairRequest{Name: "here", OS: "linux", Home: "/nonexistent/other", MachineID: "host-hash", Agents: dsh})
	if len(nd.Pair.Agents) != 0 || !nd.Pair.OnHost || nd.Pair.HostHome {
		t.Fatalf("an app on the host: %+v", nd.Pair)
	}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+nd.ID, api.NeedAnswer{Allow: false}, nil)
	home, _ := os.UserHomeDir()
	_, nd = ask(api.PairRequest{Name: "here", OS: "linux", Home: home, MachineID: "host-hash"})
	if !nd.Pair.OnHost || !nd.Pair.HostHome {
		t.Fatalf("an app on the host as Iridium's user: %+v", nd.Pair)
	}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+nd.ID, api.NeedAnswer{Allow: false}, nil)
	// What an app says of it itself counts for nothing.
	_, nd = ask(api.PairRequest{Name: "there", OS: "linux", Home: home, MachineID: "other", OnHost: true, HostHome: true})
	if nd.Pair.OnHost || nd.Pair.HostHome {
		t.Fatalf("taken from the app: %+v", nd.Pair)
	}
	l.want(200, "socket", "POST", "/v1/internal/needs/"+nd.ID, api.NeedAnswer{Allow: false}, nil)
	// A bot: a guest though it is allowed (kumo, 2026-12-04: every app limited).
	p, nd := ask(api.PairRequest{Name: "bot", Type: "bot"})
	l.want(200, "socket", "POST", "/v1/internal/needs/"+nd.ID, api.NeedAnswer{Allow: true}, nil)
	var pst api.PairState
	l.public("GET", "/v1/internal/pair/"+p.Request, "", nil, &pst)
	var bot api.Me
	if code := l.public("GET", "/v1/internal/me", pst.Token, nil, &bot); code != 200 || !bot.Guest {
		t.Fatalf("the bot a guest: %d %+v", code, bot)
	}

	// An executor connects: its agents listed, dsh marked off.
	app := l.newApp("box")
	exe, err := executor.New(executor.Options{URL: "ws" + strings.TrimPrefix(l.base, "http") + "/v1/internal/exec", Token: app.Token, State: t.TempDir(), Logf: t.Logf,
		Agents: []wire.AgentInfo{{Agent: "dsh", Version: "0.2.2", Argv: []string{"node", "bin.js"}}}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = exe.Run(ctx); close(done) }()
	defer func() { cancel(); <-done; exe.Close() }()
	box := func() *api.Computer {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var as api.Apps
			l.want(200, "socket", "GET", "/v1/internal/apps", nil, &as)
			for _, a := range as.Apps {
				if a.ID == app.App.ID && a.Computer != nil && a.Online {
					return a.Computer
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("box not online: %+v", as.Apps)
			}
		}
	}
	if c := box(); len(c.Agents) != 1 || c.Agents[0].Off {
		t.Fatalf("on at first: %+v", c.Agents)
	}
	// One on Iridium's machine (its hello says so), with Iridium's home: on the host, as its user;
	// box, of no machine said, neither.
	near := l.newApp("near")
	nexe, err := executor.New(executor.Options{URL: "ws" + strings.TrimPrefix(l.base, "http") + "/v1/internal/exec", Token: near.Token, State: t.TempDir(), Logf: t.Logf, MachineID: "host-hash"})
	if err != nil {
		t.Fatal(err)
	}
	nctx, ncancel := context.WithCancel(context.Background())
	ndone := make(chan struct{})
	go func() { _ = nexe.Run(nctx); close(ndone) }()
	defer func() { ncancel(); <-ndone; nexe.Close() }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var as api.Apps
		l.want(200, "socket", "GET", "/v1/internal/apps", nil, &as)
		i := slices.IndexFunc(as.Apps, func(a api.App) bool { return a.ID == near.App.ID })
		j := slices.IndexFunc(as.Apps, func(a api.App) bool { return a.ID == app.App.ID })
		if i >= 0 && as.Apps[i].OnHost && as.Apps[i].HostHome && j >= 0 && !as.Apps[j].OnHost {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("on the host: %+v", as.Apps)
		}
	}
	// Only who approves turns it off: not an agent, not an app.
	l.want(403, "agent", "PUT", "/v1/internal/apps/box/agents", api.AppAgents{Off: []string{"dsh"}}, nil)
	l.want(403, app.Token, "PUT", "/v1/internal/apps/box/agents", api.AppAgents{Off: []string{"dsh"}}, nil)
	l.want(422, "socket", "PUT", "/v1/internal/apps/nope/agents", api.AppAgents{Off: []string{"dsh"}}, nil)
	var got api.AppAgents
	l.want(200, "socket", "PUT", "/v1/internal/apps/box/agents", api.AppAgents{Off: []string{"dsh", "dsh", " "}}, &got)
	if !slices.Equal(got.Off, []string{"dsh"}) {
		t.Fatalf("set: %+v", got)
	}
	if c := box(); !c.Agents[0].Off {
		t.Fatalf("marked off: %+v", c.Agents)
	}
	var e api.Error
	if l.wantSat(403, "socket", "channel.create", createBody(api.NewSession{Agent: api.AgentDsh, Machine: "box", Cwd: "/"}), &e); !strings.Contains(e.Message, "turned off") {
		t.Fatalf("started though off: %+v", e)
	}
	// On again: no longer refused for being off.
	l.want(200, "socket", "PUT", "/v1/internal/apps/box/agents", api.AppAgents{Off: nil}, nil)
	if c := box(); c.Agents[0].Off {
		t.Fatalf("on again: %+v", c.Agents)
	}
	if code := l.sat("socket", "channel.create", createBody(api.NewSession{Agent: api.AgentDsh, Machine: "box", Cwd: "/"}), nil); code == 403 {
		t.Fatal("refused once on again")
	}
}
