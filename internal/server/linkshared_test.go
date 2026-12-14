package server

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// A shares folder groups with B over its link (docs/link.md "共享"): none at first; one shared,
// B lists the channels in it (Satori's channel.list, "<node>/<id>") and reads them; a group not
// shared is not there for B; an archived channel is shared no more; taken back, none again.
func TestLinkSharedGroups(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	_, node := pairBoth(t, a, b)
	ga, err := a.s.st.CreateWorkspace("ga", a.work+"/ga")
	if err != nil {
		t.Fatal(err)
	}
	gb, err := a.s.st.CreateWorkspace("gb", a.work+"/gb")
	if err != nil {
		t.Fatal(err)
	}
	inA := a.create(200, "socket", api.NewSession{Cwd: atHost(a.work)})
	inB := a.create(200, "socket", api.NewSession{Cwd: atHost(a.work)})
	a.s.st.Assign(inA, ga, true)
	a.s.st.Assign(inB, gb, true)
	a.wantSat(200, "socket", "message.create", map[string]any{"channel_id": inA, "content": "words in ga"}, nil)
	links := a.s.links.List()
	if len(links) != 1 || len(links[0].Groups) != 0 {
		t.Fatalf("A's links: %+v", links)
	}
	link := links[0].ID
	remote := func() []string {
		t.Helper()
		var cl satori.List[satori.Channel]
		b.wantSat(200, "web", "channel.list", nil, &cl)
		var out []string
		for _, c := range cl.Data {
			if strings.HasPrefix(c.ID, node+"/") {
				out = append(out, c.ID)
			}
		}
		return out
	}
	// Read as the page does, once B has received the new scope. The
	// provider's PATCH response and the access stream travel independently.
	changes := watchStates(t, b.base, nil, "channels")
	awaitScope := func(groups ...int64) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case _, open := <-changes:
				if !open {
					t.Fatal("channel stream ended")
				}
				if v, ok := b.s.receivedAccess.Load(node); ok && slices.Equal(v.(api.LinkAccess).Groups, groups) {
					return
				}
			case <-deadline:
				t.Fatalf("no channel update for new scope %v", groups)
			}
		}
	}
	// Nothing shared by default: nothing listed, nothing read.
	if got := remote(); len(got) != 0 {
		t.Fatalf("shared by default: %+v", got)
	}
	b.wantSat(422, "web", "message.list", map[string]any{"channel_id": node + "/" + inA}, nil)

	// A group not there is refused; one there is kept.
	a.want(400, "socket", "PATCH", "/v1/internal/serverlinks/"+link, api.ServerLinkPatch{Groups: &[]int64{gb + 100}}, nil)
	a.want(422, "socket", "PATCH", "/v1/internal/serverlinks/nolink", api.ServerLinkPatch{Groups: &[]int64{ga}}, nil)
	var v api.ServerLink
	a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+link, api.ServerLinkPatch{Groups: &[]int64{ga, ga}}, &v)
	if !slices.Equal(v.Groups, []int64{ga}) {
		t.Fatalf("kept: %+v", v.Groups)
	}

	awaitScope(ga)
	// B: ga's channel, read; gb's, nowhere.
	if got := remote(); !slices.Equal(got, []string{node + "/" + inA}) {
		t.Fatalf("shared: %+v", got)
	}
	var ml satori.BidiList[satori.Message]
	b.wantSat(200, "web", "message.list", map[string]any{"channel_id": node + "/" + inA}, &ml)
	if !slices.ContainsFunc(ml.Data, func(m satori.Message) bool { return m.Content == "words in ga" }) {
		t.Fatalf("read: %+v", ml.Data)
	}
	b.wantSat(422, "web", "message.list", map[string]any{"channel_id": node + "/" + inB}, nil)
	// An agent of B (its turn the host's) reads what B's people do.
	agentB := "agent-in:" + b.create(200, "socket", api.NewSession{Cwd: atHost(b.work)})
	b.wantSat(200, agentB, "message.list", map[string]any{"channel_id": node + "/" + inA}, nil)
	// No such Iridium.
	b.wantSat(422, "web", "message.list", map[string]any{"channel_id": "nobody/" + inA}, nil)

	// An archived one is shared no more.
	a.s.st.Assign(inB, ga, true)
	archived := true
	a.wantSat(200, "socket", "channel.update", patchBody(inB, api.SessionPatch{Archived: &archived}), nil)
	if got := remote(); len(got) != 1 {
		t.Fatalf("archived listed: %+v", got)
	}

	// Taken back: none again.
	a.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+link, api.ServerLinkPatch{Groups: &[]int64{}}, &v)
	awaitScope()
	if got := remote(); len(got) != 0 || len(v.Groups) != 0 {
		t.Fatalf("taken back: %+v %+v", got, v.Groups)
	}
}
