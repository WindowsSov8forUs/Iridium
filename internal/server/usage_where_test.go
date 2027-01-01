package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

// models are the models of u's rows.
func models(u api.Usage) []string {
	var out []string
	for _, r := range u.Rows {
		out = append(out, r.Model)
	}
	slices.Sort(out)
	return out
}

// The usage where a session another Iridium runs is (its quota bars held down, kumo
// 2026-12-06: this Iridium's showed): asked of that Iridium through Sessions, the turns of the
// sessions it runs for this one there, none of its own; never this Iridium's.
func TestFarUsageWhere(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	rm := pairLink(t, a, b)
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "first"})
	b.waitReply("web", ch, "ok: first")
	own := b.agentOf(ch)
	var ms api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Node: rm.App, Agent: "claude", Nick: "helper"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Node == rm.App })
	if i < 0 {
		t.Fatalf("members: %+v", ms.Members)
	}
	far := ms.Members[i].Session
	aOwn, err := a.s.m.Create(t.Context(), api.NewSession{Agent: api.AgentClaude, Cwd: a.work}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	for _, u := range []struct {
		st *store.Store
		u  store.Usage
	}{
		{a.s.st, store.Usage{At: now, Terminal: "local", Session: far, Agent: "claude", Model: "far-model", Input: 5}},
		{a.s.st, store.Usage{At: now, Terminal: "local", Session: aOwn, Agent: "claude", Model: "a-own-model", Input: 7}},
		{b.s.st, store.Usage{At: now, Terminal: "local", Session: own, Agent: "claude", Model: "b-own-model", Input: 9}},
	} {
		if err := u.st.AddUsage(u.u); err != nil {
			t.Fatal(err)
		}
	}
	var there api.Usage
	b.want(200, "web", "GET", "/v1/internal/usage?days=7&session="+far, nil, &there)
	if got := models(there); !slices.Equal(got, []string{"far-model"}) || len(there.Days) != 7 || there.Rows[0].Input != 5 {
		t.Fatalf("at A, for B: %+v", there)
	}
	// By hour too, as the window's 1 天 asks.
	b.want(200, "web", "GET", "/v1/internal/usage?days=1&by=hour&session="+far, nil, &there)
	if len(there.Days) != 24 || !slices.Equal(models(there), []string{"far-model"}) {
		t.Fatalf("at A by hour: %+v", there)
	}
	// A turn A counted to B's person (linkPeer.From: B's ID for them, by B's app there, B's node)
	// is that person's at B, by no app, named as B names them; B as A names it is no source at B.
	// One of a third node A names: A's name, its face read through A.
	me, bAtA := b.s.personID(b.s.meID()), a.s.remoteHolder(far)
	const third = "cccccccccccccccc"
	carol := third + "/carol"
	if err := a.s.st.Keep(usageNameKey(carol), "Carol"); err != nil {
		t.Fatal(err)
	}
	if err := a.s.st.PutAvatar(a.s.loginAvatarKey(third, "carol"), []byte("face"), "v1"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []store.Usage{
		{At: now, Terminal: me, Via: bAtA, Session: far, Agent: "claude", Model: "called-model", Input: 3},
		{At: now, Terminal: carol, Via: third, Session: far, Agent: "claude", Model: "third-model", Input: 2},
	} {
		if err := a.s.st.AddUsage(u); err != nil {
			t.Fatal(err)
		}
	}
	b.want(200, "web", "GET", "/v1/internal/usage?days=7&session="+far, nil, &there)
	i = slices.IndexFunc(there.Rows, func(r api.UsageRow) bool { return r.Model == "called-model" })
	if i < 0 || bAtA != b.s.self || there.Rows[i].Terminal != me || there.Rows[i].Via != "" || there.Terminals[me].Name != meName || there.Terminals[me].App != b.s.self {
		t.Fatalf("B's person at A, as B has them: %+v", there)
	}
	if _, named := there.Terminals[bAtA]; named {
		t.Fatalf("B as A names it, a source at B: %+v", there.Terminals)
	}
	if w := there.Terminals[carol]; w.Name != "Carol" || !strings.HasPrefix(w.Avatar, "/v1/internal/nodes/"+url.PathEscape(rm.App)+"/avatar?") {
		t.Fatalf("a third node's, as A names them, its face through A: %+v", w)
	}
	// B's own, here as before: none of A's.
	var here api.Usage
	b.want(200, "web", "GET", "/v1/internal/usage", nil, &here)
	if got := models(here); slices.Contains(got, "far-model") || !slices.Contains(got, "b-own-model") {
		t.Fatalf("B's own: %v", got)
	}
	// Not one who manages, no such session, a bucket A does not give.
	b.want(403, b.newBot("bot").Token, "GET", "/v1/internal/usage?session="+far, nil, nil)
	b.want(404, "web", "GET", "/v1/internal/usage?session=nope", nil, nil)
	b.want(400, "web", "GET", "/v1/internal/usage?by=channel&session="+far, nil, nil)
}

// scope=used (#162): the usage of B's own wherever it ran: B's rows but those it ran for A's, and
// what A answers of B's there (B's person's, a bot's login's, B's as no one), named and counted
// by (Via) as B has them; none of A's own or of a third node's. Asked of A for some of B's
// (Only), theirs alone; by another clock (Offset), in its days. A not answering: B's part alone, A in
// Missing.
func TestUsedUsage(t *testing.T) {
	t.Parallel()
	a, b := start(t), start(t)
	rm, _ := pairBoth(t, a, b)
	A, B := a.s.self, b.s.self
	me, bot := b.s.personID(b.s.meID()), b.newBot("bot")
	botLogin := ident.PersonOf(B, bot.App.ID)
	now := time.Now().UnixMilli()
	for _, u := range []struct {
		at                   *live
		terminal, via, model string
	}{
		{a, me, B, "me-at-a"},
		{a, botLogin, B, "bot-at-a"},
		{a, B, "", "b-at-a"},
		{a, a.s.personID(a.s.meID()), "", "a-own"},
		{a, "cccccccccccccccc/carol", "cccccccccccccccc", "third"},
		{b, me, "", "me-here"},
		{b, botLogin, bot.App.ID, "bot-here"},
		{b, ident.PersonOf(A, "x"), A, "a-at-b"},
		{b, A, "", "a-itself-at-b"},
	} {
		if err := u.at.s.st.AddUsage(store.Usage{At: now, Terminal: u.terminal, Via: u.via, Agent: "claude", Model: u.model, Input: 1}); err != nil {
			t.Fatal(err)
		}
	}
	used := []string{"b-at-a", "bot-at-a", "bot-here", "me-at-a", "me-here"}
	var u api.Usage
	for _, q := range []string{"", "&days=1&by=hour", "&days=30&by=weekhour"} {
		b.want(200, "web", "GET", "/v1/internal/usage?scope=used"+q, nil, &u)
		if got := models(u); !slices.Equal(got, used) || len(u.Missing) != 0 {
			t.Fatalf("used%s: %v, missing %v", q, got, u.Missing)
		}
	}
	for _, r := range u.Rows {
		switch r.Model {
		case "me-at-a":
			if r.Terminal != me || r.Via != "" || r.Node != A || u.Terminals[me].Name != meName {
				t.Fatalf("B's person at A, as B has them: %+v %+v", r, u.Terminals[me])
			}
		case "bot-at-a":
			if r.Via != bot.App.ID || r.Node != A {
				t.Fatalf("B's bot's login at A, by the bot: %+v", r)
			}
		}
	}
	b.want(200, "web", "GET", "/v1/internal/usage?scope=agents", nil, &u)
	if got := models(u); !slices.Equal(got, []string{"a-at-b", "a-itself-at-b", "bot-here", "me-here"}) {
		t.Fatalf("agents: %v", got)
	}
	at := time.Now().Add(-30 * time.Hour)
	if err := a.s.st.AddUsage(store.Usage{At: at.UnixMilli(), Terminal: me, Via: B, Agent: "claude", Model: "zoned", Input: 1}); err != nil {
		t.Fatal(err)
	}
	for only, want := range map[string][]string{me: {"me-at-a", "zoned"}, botLogin: {"bot-at-a"}, a.s.personID(a.s.meID()): nil} {
		there, err := rm.PeerUsage(t.Context(), sessions.UsageAsk{Days: 7, Only: []string{only}})
		if got := models(there); err != nil || !slices.Equal(got, want) {
			t.Fatalf("A's of %s: %v %v", only, got, err)
		}
	}
	// 25 hours apart, the two clocks' days differ at any time: each is the asker's.
	for _, off := range []int{-11 * 3600, 14 * 3600} {
		loc := time.FixedZone("", off)
		there, err := rm.PeerUsage(t.Context(), sessions.UsageAsk{Days: 7, Offset: off, Only: []string{me}})
		i := slices.IndexFunc(there.Rows, func(r api.UsageRow) bool { return r.Model == "zoned" })
		if err != nil || i < 0 || there.Rows[i].Day != at.In(loc).Format(time.DateOnly) || there.Days[6] != time.Now().In(loc).Format(time.DateOnly) {
			t.Fatalf("at %+d s: %+v %v", off, there, err)
		}
	}
	for _, q := range []string{"scope=all", "scope=used&node=" + A, "scope=used&app=me", "peer=" + A + "&scope=used", "peer=" + A + "&by=channel", "peer=" + B} {
		b.want(400, "web", "GET", "/v1/internal/usage?"+q, nil, nil)
	}
	var byChan api.Usage
	b.want(200, "web", "GET", "/v1/internal/usage?scope=used&by=channel", nil, &byChan)
	wantByChan := append(slices.Clone(used), "zoned")
	slices.Sort(wantByChan)
	if got := models(byChan); !slices.Equal(got, wantByChan) {
		t.Fatalf("scope=used&by=channel: got %v, want %v", got, wantByChan)
	}
	// A's usage at B (App.Usage): a Member there reads A's own page, both scopes; another B's there
	// alone; given nothing there, none, and the list of apps says so.
	peer := func(want, path string, code int, ms ...string) {
		t.Helper()
		var l api.Apps
		b.want(200, "web", "GET", "/v1/internal/apps", nil, &l)
		i := slices.IndexFunc(l.Apps, func(x api.App) bool { return x.ID == A })
		if i < 0 || l.Apps[i].Usage != want {
			t.Fatalf("A's usage as the apps say it: want %q, %+v", want, l.Apps)
		}
		if code != 200 {
			b.want(code, "web", "GET", path, nil, nil)
			return
		}
		var u api.Usage
		b.want(200, "web", "GET", path, nil, &u)
		if got := models(u); !slices.Equal(got, ms) {
			t.Fatalf("%s: %v, want %v", path, got, ms)
		}
	}
	page, own := "/v1/internal/nodes/"+A+"/settings/usage?days=7", "/v1/internal/usage?peer="+A
	peer(api.PeerUsageAll, page, 200, "a-own", "b-at-a", "bot-at-a", "me-at-a", "third", "zoned")
	peer(api.PeerUsageAll, page+"&scope=used", 200, "a-at-b", "a-itself-at-b", "a-own")
	peer(api.PeerUsageAll, page+"&scope=used&by=channel", 200, "a-at-b", "a-itself-at-b", "a-own")
	given, _ := b.s.receivedAccess.Load(A)
	give := func(g api.MachineMember) {
		la := given.(api.LinkAccess)
		g.Who = me
		la.Users = []api.MachineMember{g}
		b.s.receivedAccess.Store(A, la)
	}
	give(api.MachineMember{All: true, Harness: []string{"*"}})
	peer(api.PeerUsageOwn, own, 200, "b-at-a", "bot-at-a", "me-at-a", "zoned")
	off := b.s.links.List()[0]
	no := false
	if err := b.s.links.SetScope(off.ID, api.ServerLinkPatch{On: &no}); err != nil {
		t.Fatal(err)
	}
	give(api.MachineMember{})
	peer("", own, 403)
	b.s.receivedAccess.Store(A, given)
	b.want(403, bot.Token, "GET", "/v1/internal/usage?peer="+A, nil, nil)
	b.want(422, "web", "GET", "/v1/internal/usage?peer=nope", nil, nil)
	a.s.links.Close()
	for deadline := time.Now().Add(10 * time.Second); rm.Online(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("A never went")
		}
	}
	b.want(200, "web", "GET", "/v1/internal/usage?scope=used", nil, &u)
	if got := models(u); !slices.Equal(got, []string{"bot-here", "me-here"}) || !slices.Equal(u.Missing, []string{A}) || u.Terminals[A].Name == "" {
		t.Fatalf("A gone: %v, missing %v, named %+v", got, u.Missing, u.Terminals[A])
	}
}

// A channel's usage counts the turns other Iridiums ran for it (#1255): A keeps a turn B called
// as for B's channel ("<B as A keeps it>/<channel>", TurnFor), and answers B's ?channel= and
// scope=used&by=channel with those, by B's IDs; a turn of no channel of B's (before A kept it) is
// of none, and A's rows are A's there (Node). by=channel alone is what ran at B.
func TestFarChannelUsage(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	r.call(r.kumo)
	c, _ := r.a.s.route.WorkChannel(r.far)
	whose := r.a.s.callerApp(c.Ir)
	if got := r.a.s.TurnFor(r.far, c.Input); whose == "" || got != whose+"/"+r.ch {
		t.Fatalf("the turn B called, at A: %q (B is %q)", got, whose)
	}
	r.done(r.kumo)
	me, now := r.b.s.personID(r.b.s.meID()), time.Now().UnixMilli()
	for _, u := range []struct {
		st *store.Store
		u  store.Usage
	}{
		{r.a.s.st, store.Usage{At: now, Terminal: me, Via: whose, Session: r.far, Channel: whose + "/" + r.ch, Agent: "claude", Model: "far-here", Input: 4}},
		{r.a.s.st, store.Usage{At: now, Terminal: me, Via: whose, Session: r.far, Channel: whose + "/other", Agent: "claude", Model: "far-other", Input: 3}},
		{r.a.s.st, store.Usage{At: now, Terminal: me, Via: whose, Session: r.far, Agent: "claude", Model: "far-none", Input: 6}},
		{r.b.s.st, store.Usage{At: now, Terminal: me, Session: "b-own", Channel: r.ch, Agent: "claude", Model: "b-here", Input: 1}},
	} {
		if err := u.st.AddUsage(u.u); err != nil {
			t.Fatal(err)
		}
	}
	var one api.Usage
	r.b.want(200, "web", "GET", "/v1/internal/usage?channel="+r.ch, nil, &one)
	far := slices.IndexFunc(one.Rows, func(x api.UsageRow) bool { return x.Model == "far-here" })
	if got := models(one); !slices.Equal(got, []string{"b-here", "far-here"}) || one.Rows[far].Node == "" || len(one.Missing) != 0 {
		t.Fatalf("B's channel: %+v", one)
	}
	var by api.Usage
	r.b.want(200, "web", "GET", "/v1/internal/usage?scope=used&by=channel", nil, &by)
	for _, x := range by.Rows {
		if want := map[string]string{"far-here": r.ch, "b-here": r.ch, "far-other": "other"}[x.Model]; x.Day != want {
			t.Fatalf("by channel, %s: %q", x.Model, x.Day)
		}
	}
	if got := models(by); !slices.Contains(got, "far-here") || !slices.Contains(got, "far-other") || !slices.Contains(got, "far-none") {
		t.Fatalf("by channel: %+v", by)
	}
	var here api.Usage
	r.b.want(200, "web", "GET", "/v1/internal/usage?by=channel", nil, &here)
	if got := models(here); !slices.Contains(got, "b-here") || slices.ContainsFunc(here.Rows, func(x api.UsageRow) bool { return x.Node != "" }) || len(here.Missing) != 0 {
		t.Fatalf("by channel, run at B: %+v", here)
	}
}
