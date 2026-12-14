package server

import (
	"encoding/json"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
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
	if err := l.s.setHostAccess(me.Login, store.Access{}); err != nil {
		t.Fatal(err)
	}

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

func TestSideRowDistinctFaces(t *testing.T) {
	t.Parallel()
	l := start(t)
	p := l.s.personOf(caller{Identity: gate.HostIdentity, socket: true})
	list := []api.Session{
		{
			ID:      "many",
			Channel: true,
			Agents: []api.ChannelAgent{
				{Session: "s1", Agent: api.AgentClaude},
				{Session: "s2", Agent: api.AgentClaude}, // same hash as s1
				{Session: "r1", Agent: api.AgentClaude, Avatar: "/v1/internal/nodes/otae/avatar?src=%2Fx&v=4033c90a495b"}, // same hash as s1
				{Session: "s3", Agent: api.AgentCodex}, // no face -> logo:codex
				{Session: "s4", Agent: api.AgentCodex}, // dup logo:codex
				{Session: "s5", Agent: api.AgentAgy},
				{Session: "s6", Agent: api.AgentPi},
				{Session: "s7", Agent: api.AgentClaude}, // 5th distinct -> capped at 4
			},
		},
	}
	in := sideInput{
		list: list,
		byID: mapOf(list),
		faces: map[string]string{
			"s1": "4033c90a495b",
			"s2": "4033c90a495b",
			"s3": "",
			"s4": "",
			"s5": "aabbccddeeff",
			"s6": "112233445566",
			"s7": "77889900aabb",
		},
	}
	r := l.s.sideRow(p, in, "many", api.StatusIdle, nil, nil)
	wantAgents := []api.Agent{api.AgentClaude, api.AgentCodex, api.AgentAgy, api.AgentPi}
	wantFaces := []string{
		"/v1/internal/channels/s1/avatar?v=4033c90a495b",
		"",
		"/v1/internal/channels/s5/avatar?v=aabbccddeeff",
		"/v1/internal/channels/s6/avatar?v=112233445566",
	}
	if !slices.Equal(r.Agents, wantAgents) || !slices.Equal(r.Faces, wantFaces) {
		t.Fatalf("got agents=%v faces=%v, want agents=%v faces=%v", r.Agents, r.Faces, wantAgents, wantFaces)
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

// After Close the owner can close the store and the logger. Hold a refresh
// in a session lookup for a channel whose row isn't in the list yet.
type sideLookup struct {
	sessions.Sessions
	reading, resume chan struct{}
}

func (q sideLookup) Where(id string) (api.Session, bool) {
	if id == "unlisted" {
		close(q.reading)
		<-q.resume
	}
	return q.Sessions.Where(id)
}

func TestCloseWaitsForSide(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _, _ := setup(t)
		synctest.Wait()
		q := sideLookup{s.ss, make(chan struct{}), make(chan struct{})}
		s.ss = q
		host := s.readerOf(caller{Identity: gate.HostIdentity})
		if _, err := s.st.SetChannelRead("unlisted", host, "", 1); err != nil {
			t.Fatal(err)
		}
		s.hub.Set("favorites", 1)
		select {
		case <-q.reading:
		case <-time.After(5 * time.Second):
			t.Fatal("side refresh did not look up the channel")
		}
		closed := make(chan struct{})
		go func() { s.Close(); close(closed) }()
		synctest.Wait()
		select {
		case <-closed:
			t.Error("Close returned during a side refresh")
		default:
		}
		close(q.resume)
		<-closed
	})
}

// An agent can mark a channel as needing the user with one short line before stopping;
// the channel enters side.Needs with an amber lamp, and clears either when marked done
// with need="" or when a person sends a new message.
func TestChannelNeedLifecycle(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "hello"})
	l.waitReply("web", ch, "ok: hello")
	ag := l.agentOf(ch)

	var prof api.Profile
	l.want(200, "agent-in:"+ag, "PATCH", "/v1/internal/channels/"+ch, map[string]string{"need": "  confirm\nmigration  "}, &prof)
	if prof.Need != "confirm migration" {
		t.Fatalf("profile need = %q, want %q", prof.Need, "confirm migration")
	}

	waitSide := func(wantNeed string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var side api.Side
			l.want(200, "web", "GET", "/v1/internal/side", nil, &side)
			var found *api.SideRow
			for i := range side.Needs {
				if side.Needs[i].ID == ch {
					found = &side.Needs[i]
					break
				}
			}
			if wantNeed == "" && found == nil {
				return
			}
			if wantNeed != "" && found != nil && found.Needs == wantNeed && found.Asked && found.Mine && found.Lamp == api.StatusWaiting {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		var side api.Side
		l.want(200, "web", "GET", "/v1/internal/side", nil, &side)
		t.Fatalf("side.Needs want %q for %s, got %+v", wantNeed, ch, side.Needs)
	}
	waitSide("confirm migration")

	// Manual mark-done clears the need.
	prof = api.Profile{}
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch, map[string]string{"need": ""}, &prof)
	if prof.Need != "" {
		t.Fatalf("after clear, need = %q", prof.Need)
	}
	waitSide("")

	// Re-mark, then a person's reply clears it automatically.
	prof = api.Profile{}
	l.want(200, "agent-in:"+ag, "PATCH", "/v1/internal/channels/"+ch, map[string]string{"need": "waiting for API key"}, &prof)
	waitSide("waiting for API key")

	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": "here is the key"}, nil)
	l.waitReply("web", ch, "ok: here is the key")
	waitSide("")
}

// Scoped channel need-user: only the turn trigger and people who spoke since the previous mark
// get the amber lamp (Asked/Mine); uninvolved viewers still see the row in side.Needs without
// amber lamp or badge count, along with NeedsNames showing who is needed.
func TestChannelNeedScopedRecipients(t *testing.T) {
	t.Parallel()
	l := start(t)
	alice := l.addPanel("alice")
	bob := l.addPanel("bob")
	carol := l.addPanel("carol")

	// Alice starts the channel; Bob chimes in; Carol stays silent.
	var made struct{ ID string }
	if code := asWeb(l, alice, "POST", "/v1/channel.create", map[string]any{
		"_data": map[string]any{"agent": api.AgentClaude, "cwd": atHost(l.work), "text": "start work"},
	}, &made); code != 200 {
		t.Fatalf("create: %d", code)
	}
	ch := made.ID
	l.waitReply("web", ch, "ok: start work")
	ag := l.agentOf(ch)

	if code := asWeb(l, bob, "POST", "/v1/message.create", map[string]any{"channel_id": ch, "content": "also check staging"}, nil); code != 200 {
		t.Fatalf("bob send: %d", code)
	}
	// Agent marks need: should target Alice (spoke after seq 0) and Bob (trigger + spoke after seq 0), NOT Carol.
	var prof api.Profile
	l.want(200, "agent-in:"+ag, "PATCH", "/v1/internal/channels/"+ch, map[string]string{"need": "confirm deploy"}, &prof)
	aliceID, bobID, carolID := l.s.personID(alice), l.s.personID(bob), l.s.personID(carol)
	if !slices.Contains(prof.NeedFor, aliceID) || !slices.Contains(prof.NeedFor, bobID) || slices.Contains(prof.NeedFor, carolID) {
		t.Fatalf("NeedFor = %v, want alice+bob only", prof.NeedFor)
	}
	if !slices.Contains(prof.NeedNames, "alice") || !slices.Contains(prof.NeedNames, "bob") {
		t.Fatalf("NeedNames = %v, want alice and bob", prof.NeedNames)
	}

	rowFor := func(login string) *api.SideRow {
		var side api.Side
		if code := asWeb(l, login, "GET", "/v1/internal/side", nil, &side); code != 200 {
			t.Fatalf("side %s: %d", login, code)
		}
		for i := range side.Needs {
			if side.Needs[i].ID == ch {
				return &side.Needs[i]
			}
		}
		return nil
	}
	for _, target := range []string{alice, bob} {
		r := rowFor(target)
		if r == nil || !r.Asked || !r.Mine || r.Lamp != api.StatusWaiting || r.Needs != "confirm deploy" {
			t.Fatalf("%s side row = %+v, want waiting/asked/mine", target, r)
		}
	}
	cr := rowFor(carol)
	if cr == nil || cr.Asked || cr.Mine || cr.Lamp == api.StatusWaiting || cr.Needs != "confirm deploy" || len(cr.NeedsNames) < 2 {
		t.Fatalf("carol side row = %+v, want visible non-amber non-mine with NeedsNames", cr)
	}

	// Explicit mark-done advances NeedSeq so next stage starts clean.
	l.want(200, "agent-in:"+ag, "PATCH", "/v1/internal/channels/"+ch, map[string]string{"need": ""}, nil)

	// Stage 2: Carol alone speaks and triggers agent, then agent marks need -> ONLY Carol is targeted.
	if code := asWeb(l, carol, "POST", "/v1/message.create", map[string]any{"channel_id": ch, "content": "@" + l.s.ch.ShownIn(ch, ag) + " stage 2"}, nil); code != 200 {
		t.Fatalf("carol send: %d", code)
	}
	l.waitReply("web", ch, "stage 2")
	prof = api.Profile{}
	l.want(200, "agent-in:"+ag, "PATCH", "/v1/internal/channels/"+ch, map[string]string{"need": "need carol input"}, &prof)
	if !slices.Equal(prof.NeedFor, []string{carolID}) {
		t.Fatalf("stage 2 NeedFor = %v, want [%s]", prof.NeedFor, carolID)
	}
	if cr := rowFor(carol); cr == nil || !cr.Asked || !cr.Mine || cr.Lamp != api.StatusWaiting {
		t.Fatalf("carol stage 2 row = %+v, want waiting/asked/mine", cr)
	}
	if ar := rowFor(alice); ar == nil || ar.Asked || ar.Mine || ar.Lamp == api.StatusWaiting {
		t.Fatalf("alice stage 2 row = %+v, want non-amber non-mine", ar)
	}
}

// On an existing channel that has never been marked before (need_seq == 0), the first need-user
// mark uses the previous agent reply before the latest user message as its baseline so historical
// speakers from older rounds are not pulled into NeedFor.
func TestChannelNeedFirstMarkSkipsOlderRound(t *testing.T) {
	t.Parallel()
	l := start(t)
	alice := l.addPanel("alice")
	bob := l.addPanel("bob")

	var made struct{ ID string }
	if code := asWeb(l, alice, "POST", "/v1/channel.create", map[string]any{
		"_data": map[string]any{"agent": api.AgentClaude, "cwd": atHost(l.work), "text": "older round from alice"},
	}, &made); code != 200 {
		t.Fatalf("create: %d", code)
	}
	ch := made.ID
	l.waitReply("web", ch, "ok: older round from alice")
	ag := l.agentOf(ch)

	// Later, Bob starts a new round while the channel still has need_seq == 0.
	if code := asWeb(l, bob, "POST", "/v1/message.create", map[string]any{
		"channel_id": ch,
		"content":    "@" + l.s.ch.ShownIn(ch, ag) + " bob new round",
	}, nil); code != 200 {
		t.Fatalf("bob send: %d", code)
	}
	l.waitReply("web", ch, "bob new round")

	var prof api.Profile
	l.want(200, "agent-in:"+ag, "PATCH", "/v1/internal/channels/"+ch, map[string]string{"need": "need bob only"}, &prof)
	bobID := l.s.personID(bob)
	if !slices.Equal(prof.NeedFor, []string{bobID}) {
		t.Fatalf("first-mark NeedFor = %v, want [%s] (excluding alice from older round)", prof.NeedFor, bobID)
	}
}

// When RequireTurnMark is enabled, stopping after a tool-using reply to a person without marking
// status (<iridium:done/> or <iridium:need>) sends a single mark-required nudge; pure text turns
// without tool calls pass unmarked, and explicitly marked turns skip the nudge.
func TestChannelTurnMarkEnforcement(t *testing.T) {
	t.Parallel()
	l := start(t)
	l.s.relay.RequireTurnMark = true
	// 1) Pure text turn without tools passes unmarked without nudging.
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "plain chat"})
	l.waitReply("web", ch, "ok: plain chat")
	time.Sleep(150 * time.Millisecond)
	if ms, err := l.s.ch.List(ch, 0, 0, 50); err != nil {
		t.Fatal(err)
	} else {
		for _, m := range ms {
			if m.Kind == "said" && containsStr(m.Text, "stopped without marking its status") {
				t.Fatalf("no-tool turn should not be nudged: %q", m.Text)
			}
		}
	}

	// 2) Tool-using turn without status tag triggers one mark-required nudge.
	ag := l.agentOf(ch)
	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": "unmarked tool turn ASK"}, nil)
	var ask api.Need
	for end := time.Now().Add(10 * time.Second); ask.ID == "" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		var ns api.Needs
		l.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
		for _, n := range ns.Pending {
			if n.Kind == api.NeedAsk && n.Session == ag {
				ask = n
			}
		}
	}
	if ask.ID == "" {
		t.Fatal("expected pending ask for unmarked tool turn")
	}
	l.answer("socket", api.CardAnswer{Card: ask.ID, Option: "allow"})
	l.waitReply("web", ch, "ok: unmarked tool turn ASK")
	l.waitReply("web", ch, "stopped without marking its status")

	// 3) Next message: hold the agent mid-turn, explicitly mark during the turn, then let it finish.
	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": "marked turn HOLD"}, nil)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st, err := l.s.ss.State(ag); err == nil && st.Status == api.StatusRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	l.s.relay.Settled(time.Second)
	l.want(200, "agent-in:"+ag, "PATCH", "/v1/internal/channels/"+ch, map[string]string{"need": ""}, nil)
	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": "release"}, nil)
	l.waitReply("web", ch, "ok: marked turn HOLD")
	time.Sleep(150 * time.Millisecond)
	ms, err := l.s.ch.List(ch, 0, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	nudges := 0
	for _, m := range ms {
		if m.Kind == "said" && len(m.Text) > 0 && containsStr(m.Text, "stopped without marking its status") {
			nudges++
		}
	}
	if nudges != 1 {
		t.Fatalf("nudge count = %d, want 1 (only for unmarked turn)", nudges)
	}
}

// Need-user traces the turn initiator chain across agent-to-agent handoffs (even across channels
// where the initiator never spoke), across Stop Gate continuations (goOn/tell), across multi-guest
// turns (never leaking unknownOrigin), and populates NeedAsk.Origin from the real initiator.
func TestNeedInitiatorChain(t *testing.T) {
	t.Parallel()
	l := start(t)
	alice := l.addPanel("alice")
	aliceID := l.s.personID(alice)

	// 1. Multi-hop cross-channel chain: Alice speaks in ch1 -> wakes agA -> agA messages agB in ch2
	//    (where Alice never spoke) -> agB marks need on ch2 -> NeedFor traces back to Alice.
	var made1, made2 struct{ ID string }
	if code := asWeb(l, alice, "POST", "/v1/channel.create", map[string]any{
		"_data": map[string]any{"agent": api.AgentClaude, "cwd": atHost(l.work), "text": "start chain"},
	}, &made1); code != 200 {
		t.Fatalf("create ch1: %d", code)
	}
	ch1 := made1.ID
	l.waitReply("web", ch1, "ok: start chain")
	agA := l.agentOf(ch1)

	if code := asWeb(l, alice, "POST", "/v1/channel.create", map[string]any{
		"_data": map[string]any{"agent": api.AgentClaude, "cwd": atHost(l.work)},
	}, &made2); code != 200 {
		t.Fatalf("create ch2: %d", code)
	}
	ch2 := made2.ID
	agB := l.agentOf(ch2)

	// agA (acting in Alice's turn) joins ch2 and messages agB in ch2 via <at>.
	l.want(200, "agent-in:"+agA, "POST", "/v1/internal/channels/"+ch2+"/members", map[string]any{"session": agA}, nil)
	atB := `<at name="` + l.s.ch.ShownIn(ch2, agB) + `"/>`
	l.wantSat(200, "agent-in:"+agA, "message.create", map[string]any{
		"channel_id": ch2,
		"content":    atB + " handoff work",
	}, nil)
	l.waitReply("web", ch2, "ok: "+atB+" handoff work")

	var prof api.Profile
	l.want(200, "agent-in:"+agB, "PATCH", "/v1/internal/channels/"+ch2, map[string]string{"need": "confirm handoff"}, &prof)
	if !slices.Equal(prof.NeedFor, []string{aliceID}) {
		t.Fatalf("cross-channel handoff NeedFor = %v, want [%s]", prof.NeedFor, aliceID)
	}

	// 2. Multi-hop NeedAsk.Origin: agA (in Alice's turn) wakes agB with ASK -> Need.Origin is Alice, not "iridium".
	l.wantSat(200, "agent-in:"+agA, "message.create", map[string]any{
		"channel_id": ch2,
		"content":    atB + " please ASK",
	}, nil)
	var ask api.Need
	for end := time.Now().Add(10 * time.Second); ask.ID == "" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		var ns api.Needs
		l.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
		for _, n := range ns.Pending {
			if n.Kind == api.NeedAsk && n.Session == agB {
				ask = n
			}
		}
	}
	if ask.ID == "" {
		t.Fatal("expected pending ask from agB")
	}
	if ask.Origin != aliceID {
		t.Fatalf("multi-hop NeedAsk.Origin = %q, want %q", ask.Origin, aliceID)
	}
	l.answer("socket", api.CardAnswer{Card: ask.ID, Option: "allow"})
	l.waitReply("web", ch2, "ok: "+atB+" please ASK")

	// 3. Multi-guest turn: two guests join one turn -> originOf collapses to unknownOrigin for
	//    permissions, but needRecipients preserves both guests and NEVER leaks unknownOrigin.
	g1 := l.addGuest("guest1")
	g2 := l.addGuest("guest2")
	g1ID := l.s.personID(g1)
	g2ID := l.s.personID(g2)
	if err := l.s.ch.SetPeople(ch2, append(l.s.ch.People(ch2), g1ID, g2ID)); err != nil {
		t.Fatal(err)
	}
	l.s.noteInput(agB, "in-g1", l.s.webWho(g1, "guest1"))
	l.s.noteInput(agB, "in-g2", l.s.webWho(g2, "guest2"))
	l.s.originNotice(session.Notice{Session: agB, Kind: session.NoticeTurnStart, Input: "in-g1"})
	l.s.originNotice(session.Notice{Session: agB, Kind: session.NoticeTaken, Text: "in-g2"})
	// Verify permission origin is fail-closed unknownOrigin while needRecipients keeps both guests.
	if o, ok := l.s.originOf(agB); !ok || o.Login != unknownOrigin {
		t.Fatalf("originOf(agB) = %+v, want unknownOrigin", o)
	}
	got := l.s.needRecipients(caller{agent: true, session: agB}, ch2, l.s.ch.End(ch2))
	if !slices.Contains(got, g1ID) || !slices.Contains(got, g2ID) {
		t.Fatalf("multi-guest needRecipients = %v, want both %s and %s", got, g1ID, g2ID)
	}
	for _, m := range got {
		if containsStr(m, unknownOrigin) {
			t.Fatalf("needRecipients leaked unknownOrigin: %v", got)
		}
	}
	l.s.originNotice(session.Notice{Session: agB, Kind: session.NoticeTurnEnd})

	// 4. Stop Gate continuation (goOn/tell): in a guest channel, a tool-using turn without a
	//    status tag triggers the mark-required nudge and preserves the original human initiator
	//    via NoteInput instead of falling back to unknownOrigin.
	l.s.relay.RequireTurnMark = true
	if code := asWeb(l, g1, "POST", "/v1/message.create", map[string]any{
		"channel_id": ch2,
		"content":    "@" + l.s.ch.ShownIn(ch2, agB) + " guest unmarked turn ASK",
	}, nil); code != 200 {
		t.Fatalf("g1 send: %d", code)
	}
	var ask2 api.Need
	for end := time.Now().Add(10 * time.Second); ask2.ID == "" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		var ns api.Needs
		l.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
		for _, n := range ns.Pending {
			if n.Kind == api.NeedAsk && n.Session == agB {
				ask2 = n
			}
		}
	}
	if ask2.ID == "" {
		t.Fatal("expected pending ask from agB for guest tool turn")
	}
	l.answer("socket", api.CardAnswer{Card: ask2.ID, Option: "allow"})
	l.waitReply("web", ch2, "guest unmarked turn ASK")
	l.waitReply("web", ch2, "stopped without marking its status")
	prof = api.Profile{}
	l.want(200, "agent-in:"+agB, "PATCH", "/v1/internal/channels/"+ch2, map[string]string{"need": "guest confirm"}, &prof)
	if !slices.Contains(prof.NeedFor, g1ID) {
		t.Fatalf("after Stop Gate nudge NeedFor = %v, want %s", prof.NeedFor, g1ID)
	}
	for _, m := range prof.NeedFor {
		if containsStr(m, unknownOrigin) {
			t.Fatalf("after Stop Gate nudge NeedFor leaked unknownOrigin: %v", prof.NeedFor)
		}
	}
}

func containsStr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
