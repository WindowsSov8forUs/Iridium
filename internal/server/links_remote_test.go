package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
)

// A file link of an agent at another computer (docs/api.md "文件链接"): its path a place, a bare
// one at its session's computer; the file is copied here and the link given here, read as any;
// one not there is an error at once, not a picture that never shows.
func TestLinkAtComputer(t *testing.T) {
	t.Parallel()
	const id = "33333333-0000-0000-0000-000000000001"
	const tok = "irs_BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	there := t.TempDir()
	hub := &remote.Hub{}
	var botID string
	s, cfg, work := setupWith(t, func(o *session.Options) {
		o.Remote = hub
		holdDir(t, o.Config.StatePath(), id, `{"id":"`+id+`","agent":"claude","cwd":"`+there+`","created":1,"machine":"pc"}`, map[string]string{})
	})
	l := serveLive(t, s, cfg, work, func(s *Server, _ config.Config, _ string) {
		s.Remote = hub
		s.WatchMachines()
		s.tokenFor = func(got string) (string, string, bool) { return botID, id, got == tok && botID != "" }
	})
	pc := l.newApp("pc")
	l.mine(pc.App.ID)
	botID = pc.App.ID
	exe, err := executor.New(executor.Options{URL: "ws" + strings.TrimPrefix(l.base, "http") + "/v1/internal/exec", Token: pc.Token, State: filepath.Join(t.TempDir(), "state"), Home: there, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = exe.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; exe.Close() })
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, ok := hub.Machine(pc.App.ID).Hello(); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no executor")
		}
	}
	pic := filepath.Join(there, "chart.png")
	if err := os.WriteFile(pic, []byte("\x89PNG\r\n\x1a\nnot really"), 0o644); err != nil {
		t.Fatal(err)
	}
	agent := http.Header{"Authorization": {"Bearer " + tok}}
	info := func(sess string, l2 api.FileLink) api.FileRef {
		t.Helper()
		var f api.FileRef
		l.want(200, "socket", "GET", "/v1/internal/sessions/"+sess+"/files/"+strings.TrimPrefix(l2.Link, "ir:")+"/info", nil, &f)
		return f
	}

	// Its ir at that computer (its session's TOKEN).
	for _, p := range []string{atComputer("pc", pic)} {
		var got api.FileLink
		if code := l.doWith("", "POST", "/v1/internal/links", map[string]string{"path": p}, &got, agent); code != 200 || !strings.HasPrefix(got.Link, "ir:") {
			t.Fatalf("%s: %d %+v", p, code, got)
		}
		if f := info(id, got); f.Name != "chart.png" || f.Size != 18 {
			t.Fatalf("%s: given here as %+v", p, f)
		}
	}
	// The host's ir names the computer.
	var byPlace api.FileLink
	l.want(200, "socket", "POST", "/v1/internal/links", map[string]string{"path": atComputer("pc", pic)}, &byPlace)
	if f := info(id, byPlace); f.Name != "chart.png" {
		t.Fatalf("pc:%s: %+v", pic, f)
	}
	// Changed or gone there, what it showed stays.
	os.Remove(pic)
	if f := info(id, byPlace); f.Size != 18 {
		t.Fatalf("after it went: %+v", f)
	}
	// Not there: said now.
	if code := l.doWith("", "POST", "/v1/internal/links", map[string]string{"path": atComputer("pc", pic)}, nil, agent); code != 422 {
		t.Fatalf("a file not there: %d", code)
	}
	// The computer's own TOKEN, a Bot's: not an agent's ir.
	if code := l.do(pc.Token, "POST", "/v1/internal/links", map[string]string{"path": atComputer("pc", pic)}, nil); code != 403 {
		t.Fatalf("the computer's TOKEN: %d", code)
	}
}

// An agent another Iridium (A) runs for this one (B), in a turn B called: its ir's file link goes
// to B, where the channel shows it, read from A (sessions.TakesLinks); out of such a turn, A's.
func TestFarAgentLink(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	rm := pairLink(t, a, b)
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "first"})
	b.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Node: rm.App, Agent: "claude", Nick: "helper"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Node == rm.App })
	if i < 0 {
		t.Fatalf("members: %+v", ms.Members)
	}
	far, nick := ms.Members[i].Session, ms.Members[i].Shown
	pic := filepath.Join(a.work, "plot.png")
	if err := os.WriteFile(pic, []byte("\x89PNG\r\n\x1a\nplot"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Out of a turn of B's: A's own link.
	var own api.FileLink
	a.want(200, "agent-in:"+far, "POST", "/v1/internal/links", map[string]string{"path": atHost(pic)}, &own)
	b.want(422, "web", "GET", "/v1/internal/sessions/"+ch+"/files/"+strings.TrimPrefix(own.Link, "ir:")+"/info", nil, nil)

	b.send("web", ch, api.Send{Text: "@" + nick + " HOLD"})
	waitFarTurn(t, a, b, far)
	var there api.FileLink
	a.want(200, "agent-in:"+far, "POST", "/v1/internal/links", map[string]string{"path": atHost(pic)}, &there)
	if there.Link == own.Link || !strings.HasPrefix(there.Markdown, "![plot.png](ir:") {
		t.Fatalf("B's link: %+v (A's %s)", there, own.Link)
	}
	ref := strings.TrimPrefix(there.Link, "ir:")
	// B gives it: in the channel, and as the far session's file (not asked of A).
	for _, sess := range []string{ch, far} {
		var f api.FileRef
		b.want(200, "web", "GET", "/v1/internal/sessions/"+sess+"/files/"+ref+"/info", nil, &f)
		if f.Name != "plot.png" || f.Size != 12 {
			t.Fatalf("at B by %s: %+v", sess, f)
		}
	}
	// A file not there: at once, from A.
	a.want(422, "agent-in:"+far, "POST", "/v1/internal/links", map[string]string{"path": atHost(filepath.Join(a.work, "nope.png"))}, nil)
	// At B, a path is not read for A's agent, nor a ref by anyone else.
	var tok string
	for _, x := range a.s.links.Tokens() {
		tok = x
	}
	if code := b.doWith(tok, "POST", "/v1/internal/links", map[string]string{"path": "/@ir/host@east/" + strings.TrimPrefix(pic, "/")}, nil, http.Header{HeaderSession: {far}}); code == 200 {
		t.Fatalf("a path at A, asked of B: %d", code)
	}
	if code := b.do("web", "POST", "/v1/internal/links", map[string]string{"ref": ref}, nil); code == 200 {
		t.Fatal("a ref from the page")
	}
}


func TestForwardOwnNodeRefusedAsNoSuchNode(t *testing.T) {
	t.Parallel()
	l := start(t)
	guest := l.addGuest("visitor")
	var e satori.Error
	code := l.satAs(guest, "message.list", map[string]any{"channel_id": l.s.ownName() + "/ch-1"}, &e)
	if code == http.StatusForbidden || !strings.Contains(e.Message, "is this one") {
		t.Fatalf("Forward(%s/ch-1) = %d %+v, want no_such_node 'is this one'", l.s.ownName(), code, e)
	}
}
