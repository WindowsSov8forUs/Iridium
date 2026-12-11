package server

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// oldApp makes l's app of the Iridium node old, as one paired before 0.2.126 has it (an ID of its
// own), its links stopped: its records, the gate's, links.json's, nothing of node kept in memory.
func oldApp(t *testing.T, l *live, node, old string) {
	t.Helper()
	if _, err := l.s.st.RenameApp(node, old); err != nil {
		t.Fatal(err)
	}
	if err := l.s.gate().Reload(); err != nil {
		t.Fatal(err)
	}
	if ok, err := l.s.links.RenameApp(node, old); !ok || err != nil {
		t.Fatalf("its link: %v %v", ok, err)
	}
	l.s.forgetApp(node, old)
}

// Two Iridiums linked before 0.2.126, each the other's app by an ID of its own: the first time
// they connect, each renames its app of the other to the other's node ID, as the hellos of the
// sessions connection say them (docs/node.md "身份"), and links again by it. A person's and an
// agent's ID are one string on both sides then; what one shared before the rename (a channel,
// the words said there) is kept, once, by the new ID, and nothing by the old.
func TestLinkRenamedToNodes(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	nodeA, room, _ := remoteRoom(t, a, b)
	nodeB := b.s.self
	if nodeA != a.s.self {
		t.Fatalf("A at B: %s, not %s", nodeA, a.s.self)
	}
	a.wantSat(200, "web", "message.create", map[string]any{"channel_id": room, "content": "before"}, nil)
	here := nodeA + "/" + room
	listed := func(text string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var cl satori.List[satori.Channel]
			b.wantSat(200, "web", "channel.list", nil, &cl)
			if i := slices.IndexFunc(cl.Data, func(c satori.Channel) bool { return c.ID == here }); i >= 0 && cl.Data[i].Data != nil &&
				cl.Data[i].Data.Last != nil && cl.Data[i].Data.Last.Text == text {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s at B, saying %q: %+v", here, text, cl.Data)
			}
		}
	}
	listed("before")

	// As before 0.2.126: each the other's app by an ID of its own, kept so while they are apart;
	// B lists A's channel by it, the words said there before.
	a.s.links.Close()
	b.s.links.Close()
	oldA, oldB := gate.NewID(10), gate.NewID(10)
	oldApp(t, b, nodeA, oldA)
	oldApp(t, a, nodeB, oldB)
	var cl satori.List[satori.Channel]
	b.wantSat(200, "web", "channel.list", nil, &cl)
	if !slices.ContainsFunc(cl.Data, func(c satori.Channel) bool { return c.ID == oldA+"/"+room }) {
		t.Fatalf("A's channel at B, by A's old app: %+v", cl.Data)
	}

	// Connected: each renamed to the other's node ID, linked again by it.
	a.s.links.Start()
	b.s.links.Start()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		la, lb := a.s.links.List(), b.s.links.List()
		if len(la) == 1 && la[0].App == nodeB && la[0].Connected && len(lb) == 1 && lb[0].App == nodeA && lb[0].Connected &&
			b.s.far.Remote(nodeA).Online() && a.s.far.Remote(nodeB).Online() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not linked again by the node IDs: A's %+v, B's %+v", la, lb)
		}
	}
	for _, x := range []struct {
		l         *live
		node, old string
	}{{a, nodeB, oldB}, {b, nodeA, oldA}} {
		if info, ok := x.l.s.gate().Endpoint(x.node); !ok || !isNode(info) {
			t.Errorf("no app %s: %+v", x.node, info)
		}
		if _, ok := x.l.s.gate().Endpoint(x.old); ok {
			t.Errorf("app %s still there", x.old)
		}
		if n := x.l.s.st.Kept("remote:" + x.old); n != "" {
			t.Errorf("what %s shared, kept by its old ID: %s", x.old, n)
		}
	}
	b.s.remotes.mu.Lock()
	_, stale := b.s.remotes.nodes[oldA]
	b.s.remotes.mu.Unlock()
	if stale {
		t.Error("what A shared, in memory by its old app")
	}

	// What A shared before: listed once, by A's node ID; nothing by the old one.
	listed("before")
	b.wantSat(200, "web", "channel.list", nil, &cl)
	if n := len(slices.DeleteFunc(slices.Clone(cl.Data), func(c satori.Channel) bool { return c.ID != here })); n != 1 ||
		slices.ContainsFunc(cl.Data, func(c satori.Channel) bool { return strings.HasPrefix(c.ID, oldA+"/") }) {
		t.Fatalf("A's channels at B: %+v", cl.Data)
	}

	// One string on both sides: B's person, and B's agent, as each speaks in A's channel.
	var me api.Me
	b.want(200, "web", "GET", "/v1/internal/me", nil, &me)
	var sent []satori.Message
	b.wantSat(200, "web", "message.create", map[string]any{"channel_id": here, "content": "hi after"}, &sent)
	agent := b.create(200, "socket", api.NewSession{Cwd: atHost(b.work)})
	b.wantSat(200, "agent-in:"+agent, "message.list", map[string]any{"channel_id": here}, nil)
	b.wantSat(200, "agent-in:"+agent, "message.create", map[string]any{"channel_id": here, "content": "agent after"}, nil)
	ms, _ := a.s.ch.List(room, 0, -1, 100)
	author := func(text string) string {
		k := slices.IndexFunc(ms, func(m channel.Message) bool { return m.Text == text })
		if k < 0 {
			t.Fatalf("%q not said at A: %+v", text, ms)
		}
		return ms[k].Author
	}
	if got := author("hi after"); got != me.ID || ident.Node(me.ID) != nodeB || len(sent) != 1 || sent[0].User == nil || sent[0].User.ID != me.ID {
		t.Errorf("B's person: %q at A, %q at B", got, me.ID)
	}
	if got, want := author("agent after"), ident.AgentOf(nodeB, agent); got != want {
		t.Errorf("B's agent: %q at A, %q at B", got, want)
	}
}
