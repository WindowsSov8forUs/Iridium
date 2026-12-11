package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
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
	me, bAtA := b.s.personID(b.s.meID()), a.s.drivenFor(far)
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
	b.want(403, b.newApp("bot").Token, "GET", "/v1/internal/usage?session="+far, nil, nil)
	b.want(404, "web", "GET", "/v1/internal/usage?session=nope", nil, nil)
	b.want(400, "web", "GET", "/v1/internal/usage?by=channel&session="+far, nil, nil)
}
