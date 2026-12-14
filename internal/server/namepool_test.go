package server

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

func TestNamePoolRoutesAndLowWaterAlert(t *testing.T) {
	l := start(t)

	// Initial seeded pool is served via GET /v1/internal/utils/names.
	var pool api.NamePool
	l.want(200, "socket", "GET", "/v1/internal/utils/names", nil, &pool)
	if pool.Total < 50 || pool.Free < 50 || pool.Node == "" {
		t.Fatalf("initial pool: node=%q total=%d free=%d", pool.Node, pool.Total, pool.Free)
	}

	// Remove all seeded names and add 2 scoped names so drawing triggers low-water warning.
	all := make([]string, len(pool.Entries))
	for i, e := range pool.Entries {
		all[i] = e.Name
	}
	var rm api.NamePoolRemoveResult
	l.want(200, "socket", "DELETE", "/v1/internal/utils/names", api.NamePoolRemove{Names: all}, &rm)
	if rm.Total != 0 || rm.Node != pool.Node {
		t.Fatalf("after clear: %+v", rm)
	}

	var added api.NamePoolAddResult
	l.want(200, "socket", "POST", "/v1/internal/utils/names", api.NamePoolAdd{
		Groups: map[string][]string{
			"*":            {"FallbackStar"},
			"claude/haiku": {"HaikuOnly"},
		},
	}, &added)
	if added.Added != 2 || added.Total != 2 || added.Free != 2 || added.Node != pool.Node {
		t.Fatalf("add groups: %+v", added)
	}

	// Creating a channel agent draws the model-specific name first and queues a low-pool note.
	l.s.assignPoolNameAndColor("sess-auto", api.NewSession{Agent: api.AgentClaude, Model: "claude-haiku-4-5", ForChannel: true})
	if got := l.s.ch.Name("sess-auto"); got != "HaikuOnly" {
		t.Fatalf("expected model-specific name HaikuOnly, got %q", got)
	}
	if got := l.s.st.Overlay("sess-auto").Color; got == "" {
		t.Fatalf("expected auto-assigned color")
	}
	led, ok := l.s.st.SessionLedger("sess-auto")
	if !ok || !slices.ContainsFunc(led.Notes, func(s string) bool {
		return strings.Contains(s, "Name pool") && strings.Contains(s, "is low") && strings.Contains(s, "--node "+pool.Node)
	}) {
		t.Fatalf("expected low-pool note with node hint on session ledger, got: ok=%v notes=%v", ok, led.Notes)
	}
}

// TestNamePoolCrossNodeRouting verifies that a cross-node agent running on A in a turn called by B:
//   - routes `internal/utils/names` without `?node=` to the calling node B (reusing toCaller), and
//   - routes `?node=<A>` via B's Link chain (`nodeSend`) back to A when B's caller has Link Bash.
func TestNamePoolCrossNodeRouting(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	_ = a.s.st.Keep(serverNameKey, "NodeA")
	wantB := b.s.ownName()
	rm, nodeA := pairBoth(t, a, b)

	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "first"})
	b.waitReply("web", ch, "ok: first")
	own := b.agentOf(ch)

	var ms api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "helper"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session != "" && m.Session != own })
	if i < 0 {
		t.Fatalf("members: %+v", ms.Members)
	}
	far, nick := ms.Members[i].Session, ms.Members[i].Shown

	// Start a turn on A called by B's non-guest web user and wait until A holds the live turn.
	b.send("web", ch, api.Send{Text: "@" + nick + " please ASK"})
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var ap api.Approvals
		b.want(200, "web", "GET", "/v1/internal/approvals", nil, &ap)
		if len(ap.Pending) > 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("timed out waiting for cross-node turn on A")
		}
	}

	hasName := func(l *live, target string) bool {
		var p api.NamePool
		l.want(200, "socket", "GET", "/v1/internal/utils/names", nil, &p)
		return slices.ContainsFunc(p.Entries, func(e api.NamePoolEntry) bool { return e.Name == target })
	}

	// 1. Default (no ?node=): agent on A adds to calling node B (no 403!).
	var addB api.NamePoolAddResult
	a.want(200, "agent-in:"+far, "POST", "/v1/internal/utils/names", api.NamePoolAdd{Names: []string{"HarukaB"}}, &addB)
	if addB.Node != wantB || addB.Added != 1 {
		t.Fatalf("default cross-node add: %+v (want node %q)", addB, wantB)
	}
	if !hasName(b, "HarukaB") || hasName(a, "HarukaB") {
		t.Fatalf("expected HarukaB only on B: onB=%v onA=%v", hasName(b, "HarukaB"), hasName(a, "HarukaB"))
	}

	// 2. Explicit ?node=<A>: routes A -> B (toCaller) -> A (nodeSend) and adds to A's pool.
	qA := "?node=" + url.QueryEscape(b.s.nodeName(nodeA))
	var addA api.NamePoolAddResult
	a.want(200, "agent-in:"+far, "POST", "/v1/internal/utils/names"+qA, api.NamePoolAdd{Names: []string{"ChihayaA"}}, &addA)
	if addA.Node != "NodeA" || addA.Added != 1 {
		t.Fatalf("targeted cross-node add: %+v", addA)
	}
	if !hasName(a, "ChihayaA") || hasName(b, "ChihayaA") {
		t.Fatalf("expected ChihayaA only on A: onA=%v onB=%v", hasName(a, "ChihayaA"), hasName(b, "ChihayaA"))
	}

	// 3. Direct ?node=<A> from B's own web caller reads A's pool.
	var viewA api.NamePool
	b.want(200, "web", "GET", "/v1/internal/utils/names"+qA, nil, &viewA)
	if viewA.Node != "NodeA" || !slices.ContainsFunc(viewA.Entries, func(e api.NamePoolEntry) bool { return e.Name == "ChihayaA" }) {
		t.Fatalf("web ?node=A read: node=%q len=%d", viewA.Node, len(viewA.Entries))
	}

	// 4. Targeted DELETE via ?node=<A> removes from A's pool.
	var rmA api.NamePoolRemoveResult
	a.want(200, "agent-in:"+far, "DELETE", "/v1/internal/utils/names"+qA, api.NamePoolRemove{Names: []string{"ChihayaA"}}, &rmA)
	if rmA.Node != "NodeA" || rmA.Removed != 1 || hasName(a, "ChihayaA") {
		t.Fatalf("targeted cross-node remove: %+v onA=%v", rmA, hasName(a, "ChihayaA"))
	}

	// 5. Unknown ?node= returns 422.
	if code := b.do("web", "GET", "/v1/internal/utils/names?node=NoSuchNode", nil, nil); code != 422 {
		t.Fatalf("unknown node status = %d, want 422", code)
	}
}
