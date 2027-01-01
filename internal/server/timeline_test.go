package server

import (
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

// GET /v1/internal/channels/{id}/timeline returns chronological buckets with sender harness metadata
// and strips markdown bold, backticks, and image markdown syntax using the shared transcript.Line cleaner.
func TestChannelTimelineGet(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{
		Agent: api.AgentClaude,
		Cwd:   atHost(l.work),
		Text:  "**加粗标题** 检查 `code` 与 ![桌面截图](ir:abc123)",
	})
	l.waitReply("web", ch, "ok:")
	agent := l.agentOf(ch)
	l.idle(agent)
	l.settled(agent)

	var tl api.ChannelTimeline
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/timeline?tz=-480", nil, &tl)
	if tl.Channel != ch {
		t.Fatalf("channel = %q, want %q", tl.Channel, ch)
	}
	if tl.Total < 2 || tl.End < 2 || len(tl.Buckets) != 1 {
		t.Fatalf("unexpected timeline: %+v", tl)
	}
	b := tl.Buckets[0]
	if b.First != 1 || b.Count != tl.Total {
		t.Fatalf("bucket bounds = %+v, total = %d", b, tl.Total)
	}
	for _, bad := range []string{"**", "`", "![", "](ir:"} {
		if strings.Contains(b.Preview, bad) {
			t.Fatalf("preview leaked markdown %q: %q", bad, b.Preview)
		}
	}
	if !strings.Contains(b.Preview, "加粗标题") || !strings.Contains(b.Preview, "桌面截图") {
		t.Fatalf("preview missing cleaned words: %q", b.Preview)
	}
	var sawAgent bool
	for _, snd := range b.Senders {
		if snd.Agent == api.AgentClaude {
			sawAgent = true
		}
	}
	if !sawAgent {
		t.Fatalf("expected claude sender metadata in %+v", b.Senders)
	}
}

func TestPeerRouteMissing(t *testing.T) {
	t.Parallel()
	if !peerRouteMissing(404, []byte("404 page not found\n")) {
		t.Fatal("plain-text 404 from older ServeMux should report peer_old")
	}
	if !peerRouteMissing(405, nil) || !peerRouteMissing(501, nil) {
		t.Fatal("405/501 should report peer_old")
	}
	if peerRouteMissing(404, []byte(`{"code":"not_found","message":"gone"}`)) {
		t.Fatal("JSON fault 404 must not be misclassified as peer_old")
	}
	if peerRouteMissing(422, []byte(`{"code":"no_such_channel","message":"no channel"}`)) {
		t.Fatal("422 no_such_channel must not be misclassified as peer_old")
	}
	if isIPOPeerOldResponse(404, []byte(`{"code":"no_such_phone","message":"gone"}`)) {
		t.Fatal("IPO known fault 404 must not be misclassified as peer_old")
	}
	if !isIPOPeerOldResponse(404, []byte(`{"code":"other_404","message":"unknown"}`)) {
		t.Fatal("IPO unknown 404 code should still report peer_old")
	}
}
