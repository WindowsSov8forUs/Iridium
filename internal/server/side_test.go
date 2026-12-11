package server

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
)

// A channel whose unread answers me is in my 已完成, one I favoured in my 收藏, and both are
// in the state "side" a stream gets as well as in GET.
func TestSide(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 1}, nil)
	l.want(200, "web", "PUT", "/v1/internal/favorites", api.Favorites{Channels: []string{ch}}, nil)
	ids := func(rs []api.SideRow) []string {
		var out []string
		for _, r := range rs {
			out = append(out, r.ID)
		}
		return out
	}
	var side api.Side
	deadline := time.Now().Add(5 * time.Second)
	for {
		l.want(200, "web", "GET", "/v1/internal/side", nil, &side)
		if slices.Contains(ids(side.Done), ch) || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !slices.Contains(ids(side.Done), ch) {
		t.Fatalf("done: %+v", side)
	}
	if got := ids(side.Favs); !slices.Equal(got, []string{ch}) {
		t.Errorf("favs: %v", got)
	}
	for _, r := range side.Done {
		if r.ID == ch && (r.Unread < 1 || r.Title == "" && !r.Untitled || r.Lamp == "") {
			t.Errorf("row: %+v", r)
		}
	}
	// The state, as the stream would carry it to this login.
	deadline = time.Now().Add(5 * time.Second)
	for {
		var all map[string]api.Side
		if b := l.s.hub.Get(sideKey); b != nil && jsonInto(b, &all) && len(all) > 0 {
			found := false
			for _, v := range all {
				found = found || slices.Contains(ids(v.Favs), ch)
			}
			if found {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("state side never had the favorite")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func jsonInto(b []byte, v any) bool { return json.Unmarshal(b, v) == nil }

// The host (this computer's window, ir on the socket as no one) is none of the logins: its stream
// has its own all the same, and its change (a favorite) is sent on as theirs are, not read once.
func TestSideHost(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("socket", ch, "ok: first")
	host := caller{Identity: gate.HostIdentity, socket: true}
	favs := func() []api.SideRow {
		var side api.Side
		jsonInto(l.s.sideFor(host, l.s.hub.Get(sideKey)), &side)
		return side.Favs
	}
	for deadline := time.Now().Add(5 * time.Second); l.s.hub.Get(sideKey) == nil || string(l.s.hub.Get(sideKey)) == "null"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no side")
		}
	}
	if got := favs(); len(got) != 0 {
		t.Fatalf("favs before: %+v", got)
	}
	// Favoured: the state itself moves (a stream is sent only what moved).
	l.want(200, "bare", "PUT", "/v1/internal/favorites", api.Favorites{Channels: []string{ch}}, nil)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var all map[string]api.Side
		if jsonInto(l.s.hub.Get(sideKey), &all) && len(all[l.s.readerOf(host)].Favs) == 1 && all[l.s.readerOf(host)].Favs[0].ID == ch {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("host's side never had the favorite: %s", l.s.hub.Get(sideKey))
		}
	}
	if got := favs(); len(got) != 1 || got[0].ID != ch {
		t.Fatalf("host's stream: %+v", got)
	}
}

// A guest's local login (this machine's way in as that login) keeps the host's rights: what it
// favoured and sees there is in its 收藏, in GET and as its stream carries it, not left out as the
// login alone would not see it (otae-c #524: this computer's 收藏 read as empty).
func TestSideLocalGuest(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("socket", ch, "ok: first")
	l.want(200, "socket", "PUT", "/v1/internal/favorites", api.Favorites{Channels: []string{ch}}, nil)
	var me api.Me
	l.want(200, "socket", "GET", "/v1/internal/me", nil, &me)
	if _, err := l.s.st.SetLoginGuest(me.Login, true); err != nil {
		t.Fatal(err)
	}
	l.s.guests.mu.Lock()
	delete(l.s.guests.logins, me.Login)
	l.s.guests.mu.Unlock()
	has := func(s api.Side) bool { return len(s.Favs) == 1 && s.Favs[0].ID == ch }
	var side api.Side
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		side = api.Side{}
		if l.want(200, "socket", "GET", "/v1/internal/side", nil, &side); has(side) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET: %+v", side)
		}
	}
	local := caller{Identity: gate.Identity{App: me.App, Login: me.Login, Name: me.Name, Local: true}}
	l.s.hub.Set("favorites", l.s.favoritesSeq.Add(1)) // worked out again
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		side = api.Side{}
		if jsonInto(l.s.sideFor(local, l.s.hub.Get(sideKey)), &side) && has(side) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stream: %+v", side)
		}
	}
}

// 运行中 is what I set going (otae-c #1024): a channel at work for a turn of mine, or a subagent's
// of one, not one at work for another's, which is not in 已完成 either.
func TestSideRunningMine(t *testing.T) {
	t.Parallel()
	l := start(t)
	host := caller{Identity: gate.HostIdentity, socket: true}
	other := caller{Identity: l.s.webWho("kumo", "kumo")}
	now := time.Now().UnixMilli()
	list := []api.Session{
		{ID: "mine", Agent: api.AgentClaude, Channel: true, Status: api.StatusRunning, UpdatedAt: now},
		{ID: "theirs", Agent: api.AgentClaude, Channel: true, Status: api.StatusRunning, UpdatedAt: now},
		{ID: "kid", Agent: api.AgentClaude, Channel: true, Status: api.StatusIdle, UpdatedAt: now},
		{ID: "kid-sub", Agent: api.AgentClaude, Subagent: true, Parent: "kid", Status: api.StatusRunning, UpdatedAt: now},
	}
	in := sideInput{list: list, byID: mapOf(list)}
	l.s.noteOrigin(host, "mine", "")
	l.s.noteOrigin(other, "theirs", "")
	l.s.noteOrigin(host, "kid", "")
	ids := func(rs []api.SideRow) []string {
		out := []string{}
		for _, r := range rs {
			out = append(out, r.ID)
		}
		slices.Sort(out)
		return out
	}
	side := l.s.sideIn(l.s.personOf(host), in)
	if got := ids(side.Running); !slices.Equal(got, []string{"kid", "mine"}) {
		t.Errorf("host's running: %v", got)
	}
	if got := ids(side.Done); len(got) != 0 {
		t.Errorf("host's done: %v", got)
	}
}

// A message unread naming me puts its channel in my 需要你 (otae-c #1042), not lit as asked; one to
// everyone does not.
func TestSideAtMe(t *testing.T) {
	t.Parallel()
	l := start(t)
	host := caller{Identity: gate.HostIdentity, socket: true}
	p := l.s.personOf(host)
	now := time.Now().UnixMilli()
	list := []api.Session{
		{ID: "named", Agent: api.AgentClaude, Channel: true, Status: api.StatusIdle, UpdatedAt: now},
		{ID: "all", Agent: api.AgentClaude, Channel: true, Status: api.StatusIdle, UpdatedAt: now},
	}
	if err := l.s.st.AddChannelAt("named", p.member, 3, false); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.AddChannelAt("all", p.member, 3, true); err != nil {
		t.Fatal(err)
	}
	side := l.s.sideIn(p, sideInput{list: list, byID: mapOf(list)})
	if len(side.Needs) != 1 || side.Needs[0].ID != "named" || side.Needs[0].Asked || !side.Needs[0].Mine || side.Needs[0].At != "me" {
		t.Fatalf("needs: %+v", side.Needs)
	}
}

// A channel's row carries its agents' marks for where they have no face (otae-c #1046: another
// Iridium's favorite of an agent with no face of its own showed the people mark).
func TestSideRowAgents(t *testing.T) {
	t.Parallel()
	l := start(t)
	p := l.s.personOf(caller{Identity: gate.HostIdentity, socket: true})
	list := []api.Session{
		{ID: "one", Channel: true, Agents: []api.ChannelAgent{{Session: "a1"}}},
		{ID: "two", Channel: true, Agents: []api.ChannelAgent{{Session: "a1"}, {Session: "a2", Agent: api.AgentClaude}}},
		{ID: "a1", Agent: api.AgentCodex, In: []string{"one", "two"}},
	}
	in := sideInput{list: list, byID: mapOf(list)}
	if r := l.s.sideRow(p, in, "one", api.StatusIdle, nil, nil); r.Agent != api.AgentCodex || r.Face != "" {
		t.Errorf("one: %+v", r)
	}
	if r := l.s.sideRow(p, in, "two", api.StatusIdle, nil, nil); !slices.Equal(r.Agents, []api.Agent{api.AgentCodex, api.AgentClaude}) || len(r.Faces) != 2 {
		t.Errorf("two: %+v", r)
	}
}

// A visible request keeps a folded channel only for its origin. A second agent can keep
// the same channel for someone else without making it appear twice in their inbox.
func TestSideWaitingOwners(t *testing.T) {
	t.Parallel()
	l := start(t)
	host := caller{Identity: gate.HostIdentity, socket: true}
	other := caller{Identity: l.s.webWho(l.addPanel("other"), "other")}
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	asker := l.agentOf(ch)
	list := []api.Session{
		{ID: "room", Channel: true, Agents: []api.ChannelAgent{{Session: asker}, {Session: "worker"}}},
		{ID: "elsewhere", Channel: true, Agents: []api.ChannelAgent{{Session: "worker"}}},
		{ID: asker, WorkChannel: "room", Status: api.StatusWaiting},
		{ID: "worker", WorkChannel: "room", Status: api.StatusIdle},
	}
	in := sideInput{list: list, byID: mapOf(list)}
	l.s.noteOrigin(other, asker, "")
	l.s.noteOrigin(host, "worker", "")
	check := func(who caller, want bool) {
		t.Helper()
		side := l.s.sideIn(l.s.personOf(who), in)
		if len(side.Needs) != 1 || side.Needs[0].ID != "room" || !side.Needs[0].Asked || side.Needs[0].Mine != want || len(side.Running) != 0 {
			t.Fatalf("login %q, want mine=%v: %+v", who.Login, want, side)
		}
	}
	check(host, false)
	check(other, true)
	list[3].Status = api.StatusRunning
	in.byID = mapOf(list)
	check(host, true)
	check(other, true)

	// A standing request belongs to whoever raised it, even after the turn's origin changes.
	list[3].Status = api.StatusIdle
	in.byID = mapOf(list)
	in.needs = []api.Need{{Kind: api.NeedAsk, ID: "ask:" + asker + ":q", Session: asker}}
	l.s.keepOrigin(askOriginKey(asker, "q"), &host.Identity)
	check(host, true)
	check(other, false)
	l.s.keepOrigin(askOriginKey(asker, "q"), &other.Identity)
	l.s.noteOrigin(host, asker, "")
	check(host, false)
	check(other, true)
}
