package server

import (
	"net/url"
	"os"
	"path/filepath"
	"strconv"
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

// POST /v1/internal/terms?channel=<ch> resolves both local and remote channels' bound workspace
// folder on the owning server (single path; never exposes remote paths in noderows, kumo #266).
func TestChannelTermBoundFolder(t *testing.T) {
	t.Parallel()
	a := start(t)
	b := start(t)
	pairBoth(t, a, b)

	localDir := filepath.Join(a.work, "localproj")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var lg api.Workspace
	a.want(200, "web", "POST", "/v1/internal/guilds", map[string]any{
		"name": "LocalProj",
		"path": atHost(localDir),
	}, &lg)
	var lch struct{ ID string }
	a.wantSat(200, "web", "channel.create", map[string]any{
		"guild_id": strconv.FormatInt(lg.ID, 10),
		"data":     map[string]any{"name": "local-ch"},
		"_data":    map[string]any{"cwd": atHost(localDir)},
	}, &lch)

	var localTerm api.Term
	a.want(200, "web", "POST", "/v1/internal/terms?channel="+url.QueryEscape(lch.ID), api.NewTerm{
		Cols: 80,
		Rows: 24,
	}, &localTerm)
	if at := a.s.terms.Get(localTerm.ID); at != nil {
		t.Cleanup(at.Stop)
	} else {
		t.Fatalf("expected local terminal %q running on A", localTerm.ID)
	}
	if localTerm.Cwd != localDir {
		t.Fatalf("local cwd = %q, want %q", localTerm.Cwd, localDir)
	}

	projDir := filepath.Join(b.work, "remoteproj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var g api.Workspace
	b.want(200, "web", "POST", "/v1/internal/guilds", map[string]any{
		"name": "RemoteProj",
		"path": atHost(projDir),
	}, &g)
	var ch struct{ ID string }
	b.wantSat(200, "web", "channel.create", map[string]any{
		"guild_id": strconv.FormatInt(g.ID, 10),
		"data":     map[string]any{"name": "far-ch"},
		"_data":    map[string]any{"cwd": atHost(projDir)},
	}, &ch)

	farID := b.s.self + "/" + ch.ID
	var made api.Term
	a.want(200, "web", "POST", "/v1/internal/terms?channel="+url.QueryEscape(farID), api.NewTerm{
		Computer: b.s.self,
		Cols:     80,
		Rows:     24,
	}, &made)
	localID := strings.TrimPrefix(made.ID, b.s.self+"/")
	if localID == made.ID {
		t.Fatalf("expected peer-prefixed term ID, got %+v", made)
	}
	if bt := b.s.terms.Get(localID); bt != nil {
		t.Cleanup(bt.Stop)
	} else {
		t.Fatalf("expected terminal %q running on peer B", localID)
	}
	if made.Computer != b.s.self {
		t.Fatalf("computer = %q, want %q", made.Computer, b.s.self)
	}
	if made.Cwd != projDir {
		t.Fatalf("cwd = %q, want %q", made.Cwd, projDir)
	}
	if got := a.s.terms.List(); len(got) != 1 || got[0].ID != localTerm.ID {
		t.Fatalf("expected only the prior local terminal on A, got %+v", got)
	}
}

// A login that can see a host-bound channel (All=true) but has no host shell permission (Bash=false)
// must not be routed to the host folder via ?channel= and must be refused opening a host shell.
func TestChannelTermNoHostBash(t *testing.T) {
	t.Parallel()
	l := start(t)
	hostDir := filepath.Join(l.work, "hostonly")
	if err := os.MkdirAll(hostDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var g api.Workspace
	l.want(200, "web", "POST", "/v1/internal/guilds", map[string]any{
		"name": "HostOnly",
		"path": atHost(hostDir),
	}, &g)
	var ch struct{ ID string }
	l.wantSat(200, "web", "channel.create", map[string]any{
		"guild_id": strconv.FormatInt(g.ID, 10),
		"data":     map[string]any{"name": "host-ch"},
		"_data":    map[string]any{"cwd": atHost(hostDir)},
	}, &ch)

	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "guest", All: true}, &inv)
	guest := enter(l, inv.URL)
	var me api.Me
	if code := guest.do("GET", "/v1/internal/me", nil, &me); code != 200 || me.Login == "" {
		t.Fatalf("guest me: %d %+v", code, me)
	}

	guestCaller := caller{Identity: l.s.webWho(me.Login, "guest")}
	if comp, cwd, ok := l.s.channelTermPlace(guestCaller, ch.ID); ok || comp != "" || cwd != "" {
		t.Fatalf("guest without host bash got channelTermPlace = (%q, %q, %v), want denied", comp, cwd, ok)
	}
	if code := guest.do("POST", "/v1/internal/terms?channel="+url.QueryEscape(ch.ID), api.NewTerm{Cols: 80, Rows: 24}, nil); code != 403 {
		t.Fatalf("guest POST terms?channel: got %d, want 403", code)
	}

	hostCaller := caller{Identity: l.s.webWho(l.s.meID(), "web")}
	if comp, cwd, ok := l.s.channelTermPlace(hostCaller, ch.ID); !ok || comp != "" || cwd != hostDir {
		t.Fatalf("host caller channelTermPlace = (%q, %q, %v), want (\"\", %q, true)", comp, cwd, ok, hostDir)
	}
}
