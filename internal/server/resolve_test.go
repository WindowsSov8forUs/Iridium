package server

import (
	"slices"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// A channel message schedules listSoon (debounced 200ms before PublishList): channel.list called
// during that window must read live instead of returning the stale published list.
func TestPublishedSessionsListSoon(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Cwd: atHost(l.work), Text: "first"})

	// Settle the initial publish and clear any initial debounce timer so m.Listed() holds "first".
	l.s.listMu.Lock()
	if l.s.listTimer != nil {
		l.s.listTimer.Stop()
		l.s.listTimer = nil
	}
	l.s.listMu.Unlock()
	l.s.m.PublishList()
	l.s.m.SettleList()
	if l.s.listPending() {
		t.Fatal("listPending before new message")
	}

	// Post a new message: channelAdded triggers listSoon(), leaving listPending() true during
	// the debounce window before PublishList() runs.
	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": "fresh words"}, nil)
	if !l.s.listPending() {
		t.Fatal("expected listSoon timer to be pending")
	}

	var cl satori.List[satori.Channel]
	l.wantSat(200, "web", "channel.list", nil, &cl)
	i := slices.IndexFunc(cl.Data, func(c satori.Channel) bool { return c.ID == ch })
	if i < 0 || cl.Data[i].Data == nil || cl.Data[i].Data.Last == nil || cl.Data[i].Data.Last.Text != "fresh words" {
		t.Fatalf("channel.list during listSoon debounce returned stale row: %+v", cl.Data)
	}
}

// A Link caller reuses published session rows but still sees fresh workspace
// assignments overlaid from the store so group-grant checks never read stale workspaces.
func TestSessionRowsLinkOverlaysWorkspace(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	_, room, _ := remoteRoom(t, a, b)

	// Settle a's published list so m.Listed() holds the current workspace assignment.
	a.s.listMu.Lock()
	if a.s.listTimer != nil {
		a.s.listTimer.Stop()
		a.s.listTimer = nil
	}
	a.s.listMu.Unlock()
	a.s.m.PublishList()
	a.s.m.SettleList()

	// Create a second workspace and reassign the channel directly in a's store without waiting for PublishList.
	otherID, err := a.s.st.CreateWorkspace("other", t.TempDir())
	if err != nil {
		t.Fatalf("workspace: %v", err)
	}
	if err := a.s.st.Assign(room, otherID, true); err != nil {
		t.Fatalf("assign: %v", err)
	}
	links := a.s.links.List()
	if len(links) == 0 {
		t.Fatal("missing link on peer")
	}
	linkCaller := caller{Identity: a.s.callerAs(satori.Caller{App: links[0].App}).Identity}
	rows, err := a.s.sessionRows(t.Context(), linkCaller)
	if err != nil {
		t.Fatalf("sessionRows: %v", err)
	}
	i := slices.IndexFunc(rows, func(r api.Session) bool { return r.ID == room })
	if i < 0 || rows[i].Workspace != otherID {
		t.Fatalf("expected overlaid workspace %d for %s, got %+v", otherID, room, rows)
	}
}
