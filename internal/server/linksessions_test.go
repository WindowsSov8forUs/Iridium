package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// pairLink links a to b (a offers claude as login claude): b's app for a, once a has dialed b's
// sessions connection.
func pairLink(t *testing.T, a, b *live) *sessions.Remote {
	t.Helper()
	return pairLinkTo(t, a, b, b.base)
}

func pairLinkTo(t *testing.T, a, b *live, targetURL string) *sessions.Remote {
	t.Helper()
	var made serverlink.View
	a.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{Name: "Bee", URL: targetURL, As: "east",
		Users: []api.MachineMember{{Who: b.s.self + "/*", All: true, Harness: []string{"*"}}}}, &made)
	deadline := time.Now().Add(10 * time.Second)
	for {
		var ns api.Needs
		b.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
		i := slices.IndexFunc(ns.Pending, func(n api.Need) bool { return n.Kind == api.NeedAppJoin && n.Name == "east" })
		if i >= 0 {
			b.want(200, "socket", "POST", "/v1/internal/needs/"+ns.Pending[i].ID, api.NeedAnswer{Allow: true}, nil)
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no pairing need at B")
		}
		time.Sleep(20 * time.Millisecond)
	}
	for {
		var apps api.Apps
		b.want(200, "socket", "GET", "/v1/internal/apps", nil, &apps)
		// A as an app at B: the one paired as east (B may have other Iridiums linked already).
		for _, x := range apps.Apps {
			if x.Type == "iridium" && x.Name == "east" {
				if rm := b.s.far.Remote(x.ID); rm.Online() {
					return rm
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("A never served B its sessions")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// B asks A for a session of what A shares, and makes it one of its own Sessions: its state is
// A's, at A; what B sets is set there; its owner's settings are not B's to set.
func TestLinkSessions(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	rm := pairLink(t, a, b)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := rm.Open(ctx, sessions.Open{Login: "nobody"}); !errors.Is(err, session.ErrBadRequest) {
		t.Fatalf("a login not shared: %v", err)
	}
	// What it may start with, asked of a: its kind's here (the fake agent lists none till probed).
	if _, err := rm.Choices(ctx, "claude"); err != nil {
		t.Fatalf("choices: %v", err)
	}
	if _, err := rm.Choices(ctx, "nobody"); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("choices of none: %v", err)
	}
	id, err := rm.Open(ctx, sessions.Open{Login: "claude", New: &api.NewSession{Effort: "low"}})
	if err != nil {
		t.Fatal(err)
	}
	b.s.far.Put(id, rm.App)
	st, err := b.s.ss.State(id)
	if err != nil || st.Node != rm.App || st.Agent != api.AgentClaude || st.Effort != "low" {
		t.Fatalf("B's state of it: %+v %v", st, err)
	}
	if err := b.s.ss.SetEffort(ctx, id, "high"); err != nil {
		t.Fatal(err)
	}
	if st, _ := a.s.ss.State(id); st.Effort != "high" {
		t.Fatalf("set at A: %q", st.Effort)
	}
	// Its mode, rules, a command line: set at A as for a session of B's own.
	b.want(200, "web", "PUT", "/v1/internal/sessions/"+id+"/mode", api.SetMode{Mode: "plan"}, nil)
	if st, _ := a.s.ss.State(id); st.Mode != "plan" {
		t.Fatalf("mode at A: %q", st.Mode)
	}
	var rules []api.AllowRule
	b.want(200, "web", "GET", "/v1/internal/sessions/"+id+"/rules", nil, &rules)
	b.want(200, "web", "DELETE", "/v1/internal/sessions/"+id+"/rules", nil, nil)
	var sh api.ShellStarted
	b.want(200, "web", "POST", "/v1/internal/sessions/"+id+"/shell", api.ShellRun{Line: "echo far-$((40+2))"}, &sh)
	if !strings.HasPrefix(sh.Run, id+"~") {
		t.Fatalf("run: %+v", sh)
	}
	var said strings.Builder
	for from, deadline := int64(0), time.Now().Add(10*time.Second); ; time.Sleep(20 * time.Millisecond) {
		var out api.ShellOutput
		b.want(200, "web", "GET", "/v1/internal/shell/"+url.PathEscape(sh.Run)+"?from="+strconv.FormatInt(from, 10), nil, &out)
		said.WriteString(out.Data)
		from = out.Next
		if out.Done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the run at A did not end: %q", said.String())
		}
	}
	if !strings.Contains(said.String(), "far-42") {
		t.Fatalf("what it wrote: %q", said.String())
	}
	b.want(200, "web", "DELETE", "/v1/internal/shell/"+url.PathEscape(sh.Run), nil, nil)
	b.want(422, "web", "GET", "/v1/internal/shell/"+url.PathEscape(id+"~sh-none"), nil, nil)
	// None of A's own: as if there were none.
	own, err := a.s.m.Create(ctx, api.NewSession{Agent: api.AgentClaude, Cwd: t.TempDir()}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	b.s.far.Put(own, rm.App)
	if _, err := b.s.ss.State(own); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("A's own session seen from B: %v", err)
	}
	if _, err := b.s.ss.Messages(own, -1, -1, api.RecordView{Brief: true}); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("A's own record summarized for B: %v", err)
	}
	// Its page's state at B is A's, as it changes there.
	b.s.far.Drop(own)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var got api.SessionState
		b.want(200, "socket", "GET", "/v1/internal/sessions/"+id, nil, &got)
		if got.Effort == "high" && got.Node == rm.App {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("B's page: %+v", got)
		}
	}
}

// Another Iridium's agent added to a channel here: its session made there and none here (its
// face, a file here, made here and kept there alone); called, it answers in the channel as an
// agent of this one's does; out of every channel, that Iridium is told it is done with.
func TestFarMember(t *testing.T) {
	t.Parallel()
	b, a := startWith(t, withStartedDiscover(t)), start(t)
	rm := pairLink(t, a, b)
	var group api.Workspace
	b.want(200, "web", "POST", "/v1/internal/guilds", api.NewGuild{Name: "project", Path: atHost(b.work)}, &group)
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Workspace: group.ID, Text: "first"})
	b.waitReply("web", ch, "ok: first")
	own := b.agentOf(ch)
	attachedFiles(t, b.work)
	var ms api.ChannelMembers
	b.want(200, "socket", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "helper", Avatar: "./shot.png"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session != "" && m.Session != own })
	if i < 0 {
		t.Fatalf("members: %+v", ms.Members)
	}
	far, nick := ms.Members[i].Session, ms.Members[i].Shown
	if ms.Members[i].Node != rm.App {
		t.Fatalf("not at A: %+v", ms.Members[i])
	}
	if _, err := b.s.m.State(far); err == nil {
		t.Fatal("a session of B's own behind it")
	}
	if r, ok := b.s.farOf(far); !ok || r.App != rm.App || r.Login != "claude" {
		t.Fatalf("not kept as A's: %+v", r)
	}
	if st, err := a.s.m.State(far); err != nil || st.Cwd != filepath.Join(a.s.Home, api.ScratchDir) {
		t.Fatalf("remote working directory: %+v %v", st, err)
	}
	face := store.ChannelProfileKey(far)
	if _, v, ok, err := a.s.st.Avatar(face); !ok || err != nil || v == "" {
		t.Fatalf("its face at A: %v %v", ok, err)
	}
	if _, _, ok, _ := b.s.st.Avatar(face); ok {
		t.Fatal("its face kept at B")
	}
	if st, err := b.s.ss.State(far); err != nil || st.Face == "" || ms.Members[i].Avatar != agentFaceURL(far, st.Face) {
		t.Fatalf("its face's version at B: member=%q state=%+v %v", ms.Members[i].Avatar, st, err)
	}
	// A keeps B's call as its own too: the turn that took it is B's (route.Call.Ir).
	turns := make(chan string, 4)
	a.s.ss.Watch(func(n session.Notice) {
		if n.Session == far && n.Kind == session.NoticeTaken {
			turns <- n.Turn
		}
	})
	b.send("web", ch, api.Send{Text: "@" + nick + " ping"})
	b.waitSaid("web", ch, "ok: #", `<at name="`+nick+`" platform="east"/> ping`)
	if given := a.givenWith(far, "ping"); !strings.Contains(given, atHost(b.work)) {
		t.Fatalf("missing channel folder in remote input: %q", given)
	}
	cs, err := a.s.st.TurnCalls(far, <-turns)
	if err != nil || len(cs) != 1 || cs[0].Ir == "" || cs[0].Channel != ch || cs[0].Seq == 0 {
		t.Fatalf("A's call: %+v %v", cs, err)
	}
	if ls := a.s.links.List(); len(ls) != 1 || cs[0].Ir != ls[0].ID {
		t.Fatalf("not B's link: %q", cs[0].Ir)
	}
	// Only summaries cross the link for folded work. A detail requested
	// by its position must not bring the rest of the page back with it.
	p, err := b.s.ss.Messages(far, -1, -1, api.RecordView{Brief: true})
	if err != nil || !p.Brief || len(p.Blocks) < 2 {
		t.Fatalf("remote brief page: %+v %v", p, err)
	}
	for _, x := range p.Blocks {
		if x.Text != "" && x.Text != "…" {
			t.Fatalf("record body crossed the link: %+v", x)
		}
	}
	at := p.Blocks[0].At
	detail, err := b.s.ss.Messages(far, -1, 0, api.RecordView{At: at})
	if err != nil || len(detail.Blocks) != 1 || detail.Blocks[0].At != at || detail.Blocks[0].Text == "" {
		t.Fatalf("requested %s: %+v %v", at, detail, err)
	}
	// A file it names is asked of A, never looked for here.
	b.want(422, "web", "GET", "/v1/internal/sessions/"+far+"/files/nope", nil, nil)
	// One A gives is served here as a file here is: sandboxed, never sniffed; what may run script
	// (SVG, XML, HTML, a type A says none of) never inline unless sandboxed.
	for name, body := range map[string]string{
		"x.svg":  `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		"x.xml":  `<x:script xmlns:x="http://www.w3.org/1999/xhtml">alert(1)</x:script>`,
		"x.html": `<script>alert(1)</script>`,
		"noext":  `<html><script>alert(1)</script></html>`,
		"x.png":  "\x89PNG\r\n\x1a\n",
	} {
		p := filepath.Join(a.work, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		l, err := a.s.files.Link(far, p)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := b.web.Get(b.base + "/v1/internal/sessions/" + far + "/files/" + strings.TrimPrefix(l.Link, "ir:"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		h := resp.Header
		inline := strings.HasPrefix(h.Get("Content-Disposition"), "inline")
		if resp.StatusCode != 200 || !strings.HasSuffix(h.Get("Content-Security-Policy"), "; sandbox") || h.Get("X-Content-Type-Options") != "nosniff" ||
			inline != (name == "x.svg" || name == "x.png") || strings.Contains(h.Get("Content-Type"), "html") && inline {
			t.Fatalf("%s from A: %d %v", name, resp.StatusCode, h)
		}
	}
	// Stopped, then called in a message still being written here (relay prestart): started at A.
	if err := b.s.ss.Stop(context.Background(), far); err != nil {
		t.Fatal(err)
	}
	live := func(want bool) func() bool {
		return func() bool { st, err := a.s.m.State(far); return err == nil && st.Live == want }
	}
	waitUntil(t, 10*time.Second, "stopped at A", live(false))
	if err := b.s.ss.Prestart(context.Background(), far); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, "started ahead at A", live(true))
	// Out of its sole channel: channel-owned far agent archives at A and stays
	// in ch's archived list on B; a standalone session leaving is detached completely.
	b.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(b.s.self, far), nil, nil)
	waitUntil(t, 5*time.Second, "archived at A", func() bool {
		st, err := a.s.m.State(far)
		return err == nil && st.Archived
	})
	if len(b.s.archivedOf(ch)) != 1 {
		t.Fatalf("expected far agent in archived list, got %+v", b.s.archivedOf(ch))
	}
	ownSID, err := a.s.m.Create(context.Background(), api.NewSession{Agent: api.AgentClaude, Cwd: a.work}, "网页")
	if err != nil {
		t.Fatal(err)
	}
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Session: ownSID, Node: rm.App}, nil)
	b.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(b.s.self, ownSID), nil, nil)
	if b.s.far.Far(ownSID) != "" {
		t.Fatal("standalone session still routed there")
	}
	// A late snapshot from the old stream cannot restore detached state.
	rm.OnState("context:"+ownSID, []byte(`{"used":17}`))
	for _, key := range []string{"session:" + ownSID, "context:" + ownSID} {
		if got := b.s.hub.Get(key); string(got) != "null" {
			t.Fatalf("still carrying %s", key)
		}
	}
	if a.s.heldBy(b.s.self, far) {
		t.Fatal("A still runs it for B")
	}
}

func TestFarMemberCards(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	_, node := pairBoth(t, a, b)
	if lid, ok := a.s.links.Of(b.s.self); ok {
		for _, who := range []string{b.s.self + "/*", b.s.personID("local"), b.s.personID(b.s.meID())} {
			if err := a.s.st.ChangeAccess("link:"+lid, who, "", &store.Access{Admin: who != b.s.self+"/*", Bash: who != b.s.self+"/*", All: true, Harness: []string{"claude"}}); err != nil {
				t.Fatal(err)
			}
		}
		a.s.publishLinkAccess(lid)
	}
	var role api.Template
	b.want(200, "web", "POST", "/v1/internal/templates", api.NewTemplate{Name: "Review", Persona: "quiet"}, &role)
	var app api.Appearance
	b.want(200, "web", "POST", "/v1/internal/appearances", api.NewAppearance{Name: "Cake", Avatar: "🧁"}, &app)
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "first"})
	b.waitReply("web", ch, "ok: first")
	own := b.agentOf(ch)
	var ms api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: node, Template: role.ID, Appearance: app.ID, Model: "haiku", Nick: "sora-1"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session != "" && m.Session != own })
	if i < 0 || ms.Members[i].Node != node {
		t.Fatalf("members: %+v", ms.Members)
	}
	far := ms.Members[i].Session
	st, err := a.s.m.State(far)
	if err != nil || st.Pick != "haiku" {
		t.Fatalf("its model at A: %+v %v", st, err)
	}
	if p := a.s.st.Profile(store.ChannelProfileKey(far)); p.Persona != "quiet" || p.Avatar != "🧁" {
		t.Fatalf("its persona at A: %q", p.Persona)
	}
	// Its card at B is A's, where it runs (sessions.Sessions.Card): read, changed, kept as a role.
	member := ident.AgentOf(b.s.self, far)
	var card api.MemberCard
	b.want(200, "web", "GET", "/v1/internal/members/"+member, nil, &card)
	if card.Persona != "quiet" || card.Role != role.Name {
		t.Fatalf("its card at B: %+v", card.Profile)
	}
	loud, name, glyph := "loud", "Sora", "🌸"
	b.want(400, "web", "PATCH", "/v1/internal/members/"+member+"?channel="+ch, api.ProfilePatch{Name: &name, Persona: &loud, Avatar: &glyph}, nil)
	if p := a.s.st.Profile(store.ChannelProfileKey(far)); p.Persona != "quiet" || p.Avatar != "🧁" {
		t.Fatalf("partial profile edit: %+v", p)
	}
	b.want(200, "web", "PATCH", "/v1/internal/members/"+member+"?channel="+ch, api.ProfilePatch{Persona: &loud, Avatar: &glyph}, nil)
	if p := a.s.st.Profile(store.ChannelProfileKey(far)); p.Persona != "loud" || p.Avatar != glyph || a.s.ch.Name(far) != "sora-1" {
		t.Fatalf("its card at A: %+v %q", p, a.s.ch.Name(far))
	}
	if p := b.s.st.Profile(store.ChannelProfileKey(far)); p != (store.Profile{}) {
		t.Fatalf("a card of it kept at B: %+v", p)
	}
	b.want(200, "web", "GET", "/v1/internal/members/"+member, nil, &card)
	if card.Persona != "loud" || !strings.Contains(card.Avatar, "?v=g") {
		t.Fatalf("its card at B: %+v", card.Profile)
	}
	resp, err := b.web.Get(b.base + card.Avatar)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("its face at B: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var kept api.Template
	b.want(200, "web", "POST", "/v1/internal/templates", api.NewTemplate{Session: far}, &kept)
	if kept.Persona != "loud" {
		t.Fatal(kept)
	}
	var kindUses map[string]int64
	b.want(200, "web", "GET", "/v1/internal/model-uses?used=kinds", nil, &kindUses)
	if kindUses[node+"/claude"] <= 0 {
		t.Fatalf("far kind uses at B: %+v", kindUses)
	}
	// A second login that never started A's role or kind sees neither usage timestamp.
	otherInfo, err := b.s.newPerson()
	if err != nil {
		t.Fatal(err)
	}
	otherTok, _, err := b.s.web().LocalDevice(otherInfo.ID, "second")
	if err != nil {
		t.Fatal(err)
	}
	otherHdr := http.Header{"Cookie": {(&http.Cookie{Name: webapp.LocalLoginCookie, Value: otherTok}).String()}}
	var otherKindUses map[string]int64
	if code := b.doWith("bare-web", "GET", "/v1/internal/model-uses?used=kinds", nil, &otherKindUses, otherHdr); code != 200 {
		t.Fatalf("other login kind uses: %d", code)
	}
	if otherKindUses[node+"/claude"] != 0 {
		t.Fatalf("other login saw caller's kind use: %+v", otherKindUses)
	}
}

// A file said to an agent A runs for B is put into its uploads at A (sessions.PutFile) as it is
// given: it names A's path, whose bytes are the file's; B's path never reaches it (docs/link.md
// "会话接口").
func TestFarMemberFiles(t *testing.T) {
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
	data := []byte("%PDF-1.4\n% a file of B's\n")
	var u api.Upload
	b.want(200, "web", "POST", "/v1/internal/sessions/"+ch+"/uploads", api.NewUpload{Name: "X.pdf", Size: int64(len(data))}, &u)
	put, err := b.s.files.Put(u.ID, 0, bytes.NewReader(data), int64(len(data)))
	if err != nil || put.Received != int64(len(data)) {
		t.Fatalf("put: %+v %v", put, err)
	}
	sum := sha256.Sum256(data)
	b.want(200, "web", "POST", "/v1/internal/uploads/"+u.ID+"/complete", api.CompleteUpload{Sha256: hex.EncodeToString(sum[:])}, &u)
	if u.File == nil || !strings.HasPrefix(u.File.Path, b.work) {
		t.Fatalf("B's upload: %+v", u)
	}
	b.send("web", ch, api.Send{Text: "@" + nick + " read it", Attachments: []string{u.File.Ref}})
	var given string
	for deadline := time.Now().Add(10 * time.Second); given == "" && time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
		p, _ := a.s.ss.Messages(far, 0, 0, api.RecordView{})
		for _, bl := range p.Blocks {
			if bl.Kind == api.BlockKindUser && strings.Contains(bl.Text, "read it") {
				given = bl.Text
			}
		}
	}
	m := regexp.MustCompile("\\[附件\\] `([^`]+)`").FindStringSubmatch(given)
	// Its folder group's folder is told as B's (kumo, 2026-12-09); the file is not.
	if m == nil || strings.Contains(given, u.File.Path) || strings.HasPrefix(m[1], b.work) {
		t.Fatalf("given at A:\n%s", given)
	}
	if got, err := os.ReadFile(m[1]); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("A's file %s: %q %v", m[1], got, err)
	}
	if st, err := a.s.ss.State(far); err != nil || !strings.HasPrefix(m[1], filepath.Join(st.Cwd, ".iridium", "uploads")) {
		t.Fatalf("not in its uploads at A: %s (%+v %v)", m[1], st, err)
	}
}

// A file of an agent A runs for B larger than one piece (sessions.ReadFile, PutFile) crosses whole:
// A's served at B whole and by its ranges, B's put into its uploads at A.
func TestFarFilesLarge(t *testing.T) {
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
	far := ms.Members[i].Session
	big := make([]byte, 2*sessions.MaxFolderRead+7) // three pieces
	for i := range big {
		big[i] = byte(i / 1000)
	}

	// A's, at B.
	p := filepath.Join(a.work, "big.bin")
	if err := os.WriteFile(p, big, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := a.s.files.Link(far, p)
	if err != nil {
		t.Fatal(err)
	}
	url := b.base + "/v1/internal/sessions/" + far + "/files/" + strings.TrimPrefix(l.Link, "ir:")
	resp, err := b.web.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || !bytes.Equal(got, big) {
		t.Fatalf("A's file at B: %d, %d bytes, %v", resp.StatusCode, len(got), err)
	}
	from := int64(sessions.MaxFolderRead - 10)
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, from+19))
	if resp, err = b.web.Do(req); err != nil {
		t.Fatal(err)
	}
	got, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(got, big[from:from+20]) {
		t.Fatalf("a range of it: %d %v", resp.StatusCode, got)
	}

	// B's, at A.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	put, err := sessions.PutFile(ctx, b.s.ss, far, "big.bin", bytes.NewReader(big), int64(len(big)))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(put.Path); err != nil || !bytes.Equal(got, big) {
		t.Fatalf("B's file at A, %s: %d bytes, %v", put.Path, len(got), err)
	}
}

// A session B named by its own ID before 0.2.108 (A made another for it, and took B's ID for it
// on every call): after the upgrade 0.2.121-far-ids, A answers B's next Open by its own ID, and B
// renames every record of it to that one (its far row and last state, its place in the channel,
// name, card, overlay, messages); calls go by it, and A takes no other ID for it.
func TestFarIDs(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	rm := pairLink(t, a, b)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "first"})
	b.waitReply("web", ch, "ok: first")
	own := b.agentOf(ch)
	var ms api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "helper"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session != "" && m.Session != own })
	if i < 0 {
		t.Fatalf("members: %+v", ms.Members)
	}
	x, nick := ms.Members[i].Session, ms.Members[i].Shown
	b.send("web", ch, api.Send{Text: "@" + nick + " ping"})
	b.waitSaid("web", ch, "ok: #", `<at name="`+nick+`" platform="east"/> ping`)
	if err := b.s.st.SetProfile(store.ChannelProfileKey(x), store.Profile{Avatar: "#2f4f6f"}); err != nil {
		t.Fatal(err)
	}
	if err := b.s.st.SetName(x, "Helper there"); err != nil {
		t.Fatal(err)
	}
	b.s.keepFarState(api.SessionState{Session: api.Session{ID: x, Agent: api.AgentClaude}})
	// As 0.2.108 left it: B names it by an ID of its own, A keeps that it is x. Its states from A
	// stop first (a call made after them: each told before its answer is had).
	b.s.far.Drop(x)
	if _, err := rm.Choices(ctx, "claude"); err != nil {
		t.Fatal(err)
	}
	const bid = "0a0a0a0a-1111-2222-3333-444444444444"
	if _, err := b.s.ch.ReID(x, bid); err != nil {
		t.Fatal(err)
	}
	b.s.far.Put(bid, rm.App)
	whose := a.s.remoteHolder(x)
	a.s.st.Keep(drivesKey(whose, bid), x)
	a.s.st.Keep(heldKey(x, whose), session.HeldPeer)
	// A takes no ID but its own (no Alias).
	if err := b.s.ss.SetEffort(ctx, bid, "max"); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("called by B's ID: %v", err)
	}

	if err := b.s.upgradeFarIDs(); err != nil {
		t.Fatal(err)
	}
	if r, _ := b.s.farOf(bid); !r.Pending {
		t.Fatal("not asked again")
	}
	b.s.openPending(rm)

	if _, ok := b.s.farOf(bid); ok {
		t.Fatal("B's ID still kept")
	}
	if r, ok := b.s.farOf(x); !ok || r.Pending || r.App != rm.App || r.Login != "claude" {
		t.Fatalf("far row: %+v %v", r, ok)
	}
	if b.s.far.Far(x) != rm.App || b.s.far.Far(bid) != "" {
		t.Fatalf("routed: %q %q", b.s.far.Far(x), b.s.far.Far(bid))
	}
	if v := b.s.st.Kept(farStatePrefix + x); !strings.Contains(v, x) || b.s.st.Kept(farStatePrefix+bid) != "" {
		t.Fatalf("last state: %s", v)
	}
	if !slices.Contains(b.s.ch.Of(x), ch) || len(b.s.ch.Of(bid)) > 0 {
		t.Fatalf("in: %v %v", b.s.ch.Of(x), b.s.ch.Of(bid))
	}
	if p := b.s.st.Profile(store.ChannelProfileKey(x)); p.Avatar != "#2f4f6f" {
		t.Fatalf("card: %+v", p)
	}
	if o := b.s.st.Overlay(x); o.Name != "Helper there" {
		t.Fatalf("overlay: %+v", o)
	}
	msgs, err := b.s.st.ChannelMessages(ch, 0, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	named := 0
	for _, m := range msgs {
		if strings.Contains(m.Author+m.Data+m.Ref+m.Text, bid) {
			t.Fatalf("names B's ID still: %+v", m)
		}
		if strings.Contains(m.Author, x) {
			named++
		}
	}
	if named == 0 {
		t.Fatalf("no message of it: %+v", msgs)
	}
	// A's own record of whose it is names it by its one ID now (its ir goes to B by it).
	if peer, ok := a.s.heldValue(whose, x); !ok || !peer {
		t.Fatalf("A's held row: peer=%v ok=%v", peer, ok)
	}
	// Called by its one ID: in the channel, and set at A.
	b.send("web", ch, api.Send{Text: "@" + nick + " pong"})
	b.waitSaid("web", ch, "ok: #", `<at name="`+nick+`" platform="east"/> pong`)
	if err := b.s.ss.SetEffort(ctx, x, "max"); err != nil {
		t.Fatal(err)
	}
	if st, _ := a.s.ss.State(x); st.Effort != "max" {
		t.Fatalf("at A: %q", st.Effort)
	}
	// Asked by B's old ID, A answers its own; one A never ran for it is not carried on anew.
	if got, err := rm.Open(ctx, sessions.Open{Login: "claude", Resume: bid, Only: true}); err != nil || got != x {
		t.Fatalf("opened by B's ID: %q %v", got, err)
	}
	if _, err := rm.Open(ctx, sessions.Open{Login: "claude", Resume: "nope", Only: true}); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("made anew: %v", err)
	}
}

// waitFarTurn waits until A routes id's ir to B (WorkChannel) and B has noted the turn's origin
// from A's NoticeTurnStart (turns.turn), so Satori /v1/meta and the following call at B see the
// same speaker identity.
func waitFarTurn(t *testing.T, a, b *live, id string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		c, ok := a.s.route.WorkChannel(id)
		b.s.turns.mu.Lock()
		seen := b.s.turns.turn[id] != nil
		b.s.turns.mu.Unlock()
		if ok && c.Ir != "" && seen {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("far turn for %s not seen on both nodes (at A: %v %+v, at B: %v)", id, ok, c, seen)
		}
	}
}

// An agent run here for another Iridium (B), in a turn B called: its ir is B's, as an agent of
// B's own is, in B's channels it is a member of; another Iridium's TOKEN names only its own.
func TestFarAgentIr(t *testing.T) {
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
	far, nick := ms.Members[i].Session, ms.Members[i].Shown
	// Out of a turn of B's: here, where B's channel is none.
	a.wantSat(422, "agent-in:"+far, "message.create", map[string]any{"channel_id": ch, "content": "lost"}, nil)
	b.send("web", ch, api.Send{Text: "@" + nick + " HOLD"})
	waitFarTurn(t, a, b, far)
	var sent []map[string]any
	a.wantSat(200, "agent-in:"+far, "message.create", map[string]any{"channel_id": ch, "content": "from its ir"}, &sent)
	b.waitSaid("web", ch, "@"+b.s.ch.Shown(far), "from its ir") // its model's name, as A tells it now
	// A build it ran at A: the channel's folder is at B, said once in this turn.
	var away api.RanAway
	a.want(200, "agent-in:"+far, "POST", "/v1/internal/self/ran-away", nil, &away)
	if !strings.Contains(away.Line, "folder is on host@"+b.s.ownName()+".") {
		t.Fatalf("a build at A: %q", away.Line)
	}
	away = api.RanAway{}
	if a.want(200, "agent-in:"+far, "POST", "/v1/internal/self/ran-away", nil, &away); away.Line != "" {
		t.Fatalf("said again: %q", away.Line)
	}
	// B's own agent runs where the folder is: nothing.
	b.send("web", ch, api.Send{Text: "@" + b.s.ch.Shown(own) + " HOLD"})
	waitUntil(t, 10*time.Second, "a turn of B's own", func() bool { _, ok := b.s.route.WorkChannel(own); return ok })
	if b.want(200, "agent-in:"+own, "POST", "/v1/internal/self/ran-away", nil, &away); away.Line != "" {
		t.Fatalf("B's own: %q", away.Line)
	}
	// What it reads is B's channel too.
	var page struct {
		Data []struct {
			Content string `json:"content"`
		} `json:"data"`
	}
	a.wantSat(200, "agent-in:"+far, "message.list", map[string]any{"channel_id": ch}, &page)
	if !slices.ContainsFunc(page.Data, func(m struct {
		Content string `json:"content"`
	}) bool {
		return strings.Contains(m.Content, "from its ir")
	}) {
		t.Fatalf("read at A: %+v", page.Data)
	}
	// What it asks of itself is B's too: its channels there.
	var self api.Self
	a.want(200, "agent-in:"+far, "GET", "/v1/internal/self", nil, &self)
	if !slices.ContainsFunc(self.Channels, func(m api.MeChannel) bool { return m.Channel == ch }) {
		t.Fatalf("its self at A: %+v", self.Channels)
	}
	// A channel of B's it is in is B's to change: it adds no one at A, and leaves at B (kumo,
	// 2026-12-09: refused at A, "not for a guest", and it stayed).
	defer func() {
		a.want(200, "agent-in:"+far, "DELETE", "/v1/internal/channels/"+ch+"/members/self", nil, nil)
		if b.s.ch.In(ch, far) {
			t.Error("still in B's channel")
		}
	}()
	// B tells it it has ir: A sends it on (Hello.Gives).
	if !(relayHost{b.s}).HasIR(far) {
		t.Error("B takes the agent A runs for it as one with no ir")
	}
	// A's TOKEN at B names no session but one B keeps as A's.
	hdr := http.Header{HeaderSession: {own}}
	var tok string
	for _, x := range a.s.links.Tokens() {
		tok = x
	}
	if !strings.HasPrefix(tok, "ir_") {
		t.Fatal("no TOKEN of A's for B")
	}
	if code := b.doWith(tok, "POST", "/v1/message.create", map[string]any{"channel_id": ch, "content": "forged"}, nil, hdr); code == 200 {
		t.Fatal("A spoke as B's own agent")
	}
}

// In a turn called at B, A's agent reads and speaks in another channel it joined at B.
func TestFarAgentChannelLookup(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	newRoom := func(name string) string {
		t.Helper()
		var room satori.Channel
		r.b.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]string{"name": name}, "_data": map[string]string{"cwd": place.Join(place.At("", r.b.s.ownName()), r.b.work)}}, &room)
		return room.ID
	}
	room, private := newRoom("second"), newRoom("private")
	r.b.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Session: r.far}, nil)
	r.call(r.guest)
	defer r.done(r.guest)
	as := "agent-in:" + r.far
	const path = "/v1/internal/sessions/"
	for _, arg := range []string{room, room[:8]} {
		var st api.SessionState
		r.a.want(200, as, "GET", path+arg, nil, &st)
		if !st.Channel || st.ID != room {
			t.Fatalf("B's channel %s: got %q", arg, st.ID)
		}
	}
	for _, arg := range []string{r.far, r.far[:8]} {
		var st api.SessionState
		r.a.want(200, as, "GET", path+arg, nil, &st)
		if st.ID != r.far || st.Node != "" {
			t.Fatalf("A's session %s: got %q at node %q", arg, st.ID, st.Node)
		}
	}
	r.a.wantSat(200, as, "message.create", map[string]string{"channel_id": room[:8], "content": "in the second channel"}, nil)
	r.b.waitSaid("web", room, "in the second channel")
	for _, arg := range []string{private, "missing-channel"} {
		var e api.Error
		r.a.want(422, as, "GET", path+arg, nil, &e)
		if e.Code != "no_such_session" {
			t.Fatalf("guest lookup %s: %+v", arg, e)
		}
	}
}

// An agent running at A for B asks about a teammate at B. The suffix,
// method and body go to the same node as the ID, with B's access checks.
func TestFarAgentSessionRoutes(t *testing.T) {
	t.Parallel()
	r := newFarRig(t)
	ids := r.b.memberIDs(r.ch)
	at := slices.IndexFunc(ids, func(id string) bool { return id != r.far })
	if at < 0 {
		t.Fatal("no teammate")
	}
	peer := ids[at]
	other, err := r.b.s.m.Create(t.Context(), api.NewSession{Agent: api.AgentClaude, Cwd: r.b.work}, "web")
	if err != nil {
		t.Fatal(err)
	}
	const base = "/v1/internal/sessions/"
	r.call(r.kumo)
	defer r.done(r.kumo)
	for _, sub := range []string{"commands", "presets", "injections", "quota", "rules"} {
		if code, _ := r.ir("GET", base+peer[:8]+"/"+sub, nil); code != 200 {
			t.Errorf("B's %s: HTTP %d", sub, code)
		}
	}
	// The same bare ID exists only on B. Naming A explicitly must not
	// silently substitute B's session, even on a subroute.
	if code, _ := r.ir("GET", base+url.PathEscape(r.a.s.self+"/"+peer)+"/commands", nil); code != 422 {
		t.Errorf("explicit local session: HTTP %d", code)
	}
	if code, _ := r.ir("PUT", base+peer+"/effort", api.SetEffort{Effort: "high"}); code != 200 {
		t.Errorf("teammate at B: HTTP %d", code)
	}
	if st, err := r.b.s.ss.State(peer); err != nil || st.Effort != "high" {
		t.Errorf("teammate's effort was not set at B: %v", err)
	}
	if code, _ := r.ir("PUT", base+other+"/effort", api.SetEffort{Effort: "high"}); code != 403 {
		t.Errorf("unrelated session at B: HTTP %d", code)
	}
}

// An ask of a turn another Iridium's person woke goes to that person there, never to this one's
// host (kumo, 2026-12-08): A takes the input as B's person's (linkOrigin) and tells B whose the
// ask is (Ask.For); B lists it for that person alone; at A it needs no one. Named by its agent's
// name, never by the channel's words it was first given.
func TestFarAskOrigin(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	rm := pairLink(t, a, b)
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
	b.send("web", ch, api.Send{Text: "@" + nick + " please ASK"})
	var ap api.Approvals
	for end := time.Now().Add(15 * time.Second); len(ap.Pending) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no approval at B")
		}
		b.want(200, "web", "GET", "/v1/internal/approvals", nil, &ap)
	}
	got := ap.Pending[0]
	if got.Session != far || got.Ask == nil || got.Ask.Kind != "permission" || got.Ask.Card == nil || got.Name != "helper" {
		t.Fatalf("B's approval: %+v %+v", got, got.Ask)
	}
	// At A: B's person's, as B's app here names them; none of A's own.
	ls := a.s.links.List()
	if len(ls) != 1 {
		t.Fatalf("links: %+v", ls)
	}
	whose := linkPeer{s: a.s, l: serverlink.Link{ID: ls[0].ID, App: ls[0].App}}.whose()
	o, ok := a.s.askOriginOf(far, got.Ask.RequestID)
	if !ok || o.App != whose || o.Login == "" || o.Host() {
		t.Fatalf("whose at A: %+v %v", o, ok)
	}
	if got.Ask.For != o.Login {
		t.Fatalf("told B %q, A has %q", got.Ask.For, o.Login)
	}
	for _, as := range []string{"socket", "web"} {
		var mine api.Approvals
		a.want(200, as, "GET", "/v1/internal/approvals", nil, &mine)
		if len(mine.Pending) != 0 {
			t.Fatalf("A's %s told: %+v", as, mine.Pending)
		}
		var ns api.Needs
		a.want(200, as, "GET", "/v1/internal/needs", nil, &ns)
		if slices.ContainsFunc(ns.Pending, func(n api.Need) bool { return n.Session == far }) {
			t.Fatalf("A's %s needs it: %+v", as, ns.Pending)
		}
	}
	// Not another person's there, who may answer it too.
	other := b.addPanel("other")
	var theirs api.Approvals
	if code := b.asLogin(b.s.webToken, other, "GET", "/v1/internal/approvals", nil, &theirs); code != 200 || len(theirs.Pending) != 0 {
		t.Fatalf("another told at B: %d %+v", code, theirs.Pending)
	}
	// Answered at B: gone at A.
	if code := b.answer("web", api.CardAnswer{Card: got.Ask.Card.ID, Option: session.OptionDeny}); code != 200 {
		t.Fatalf("answered: %d", code)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if st, err := a.s.ss.State(far); err == nil && len(st.Asks) == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("still asked at A")
		}
	}
	// A turn its agent begins itself after a restart (no input seen): still B's person's.
	a.s.turns.mu.Lock()
	delete(a.s.turns.last, far)
	a.s.turns.mu.Unlock()
	if o, ok := a.s.selfBegun(far); !ok || o.App != whose || o.Host() {
		t.Fatalf("its own turn at A: %+v %v", o, ok)
	}
	// Its title at A is its agent's name, not "please ASK".
	if st, err := a.s.ss.State(far); err != nil || st.Title != "helper" {
		t.Fatalf("its title at A: %q %v", st.Title, err)
	}
}

// Another Iridium's agent in a channel here, as one of this one's: renamed there, its state carrying both name and colour here; archived
// out of the channel and brought back, that Iridium carrying it on for this one again.
func TestFarAgentCard(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	rm := pairLink(t, a, b)
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "first"})
	b.waitReply("web", ch, "ok: first")
	own := b.agentOf(ch)
	var ms api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "helper"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session != "" && m.Session != own })
	if i < 0 {
		t.Fatalf("members: %+v", ms.Members)
	}
	far := ms.Members[i].Session
	member := ident.AgentOf(b.s.self, far)

	// A runs it for B. Both managers can find it, and the opener on B
	// is the login that invited it, not the host on A.
	var me api.Me
	b.want(200, "web", "GET", "/v1/internal/me", nil, &me)
	if got := b.s.st.Opener(far); got == "" || got != me.ID {
		t.Fatalf("opener %q, want %q", got, me.ID)
	}
	for _, node := range []*live{a, b} {
		var rows []api.ManagedAgent
		node.want(200, "web", "GET", "/v1/internal/agents/managed", nil, &rows)
		hasFar := slices.ContainsFunc(rows, func(row api.ManagedAgent) bool { return row.ID == far })
		if node == a && !hasFar {
			t.Fatalf("managed at running node %s missing %s: %+v", node.s.self, far, rows)
		}
		if node == b && hasFar {
			t.Fatalf("managed at channel node %s leaked remote %s: %+v", node.s.self, far, rows)
		}
	}

	// B owns the channel nickname. A keeps the original identity.
	name := "Kaede"
	b.want(400, "web", "PATCH", "/v1/internal/members/"+member+"?channel="+ch, api.ProfilePatch{Name: &name}, nil)
	b.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+member, api.MemberPatch{Nick: &name}, nil)
	if a.s.ch.Name(far) != "helper" || b.s.ch.Name(far) != "helper" || b.s.ch.ShownIn(ch, far) != name {
		t.Fatalf("name at A %q, here %q (%q in the channel)", a.s.ch.Name(far), b.s.ch.Name(far), b.s.ch.ShownIn(ch, far))
	}
	// The two hosting nodes supply distinct automatic colours to the same channel.
	var initial api.Profile
	b.want(200, "web", "GET", "/v1/internal/members/"+member, nil, &initial)
	local := b.s.st.SessionColor(own)
	if len(local) != 7 || len(initial.Color) != 7 || string(initial.Color) == local {
		t.Fatalf("initial colours: local %q, linked %q", local, initial.Color)
	}
	if st, err := b.s.ss.State(far); err != nil || st.Color != initial.Color || a.s.st.SessionColor(far) != string(initial.Color) || b.s.st.SessionColor(far) != "" {
		t.Fatalf("linked colour: state %+v, profile %q, err %v", st, initial.Color, err)
	}

	// Archived out of the channel: A is done with it; kept here, listed as archived.
	b.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+member+"?archive=1", nil, &ms)
	if b.s.far.Far(far) != rm.App || a.s.remoteHolder(far) != "" {
		t.Fatalf("A not done with it, or forgotten here: %q %q", b.s.far.Far(far), a.s.remoteHolder(far))
	}
	if st, err := b.s.ss.State(far); err != nil || !st.Archived {
		t.Fatalf("archived here: %+v %v", st, err)
	}
	if len(ms.Archived) != 1 || ms.Archived[0].Session != far || ms.Archived[0].Node != rm.App || ms.Archived[0].Agent != api.AgentClaude {
		t.Fatalf("archived: %+v", ms.Archived)
	}
	checkSnapshot := func() {
		t.Helper()
		var saved api.SessionState
		if err := json.Unmarshal([]byte(b.s.st.Kept(farStatePrefix+far)), &saved); err != nil || !saved.Archived || len(saved.In) != 0 {
			t.Fatalf("archived snapshot: archived=%v in=%v err=%v", saved.Archived, saved.In, err)
		}
	}
	checkSnapshot()
	// Brought back: run for B again, in the channel under the name it had.
	ms = api.ChannelMembers{}
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/archived/"+member, nil, &ms)
	if b.s.far.Far(far) != rm.App || a.s.remoteHolder(far) == "" || !b.s.ch.In(ch, far) || len(ms.Archived) != 0 {
		t.Fatalf("not back: %q %q %v %+v", b.s.far.Far(far), a.s.remoteHolder(far), b.s.ch.In(ch, far), ms.Archived)
	}
	if r, ok := b.s.farOf(far); !ok || r.App != rm.App || r.Login != "claude" {
		t.Fatalf("not kept as A's: %+v", r)
	}
	nick := b.s.ch.ShownIn(ch, far)
	b.send("web", ch, api.Send{Text: "@" + nick + " back"})
	b.waitSaid("web", ch, "ok: #", `<at name="`+nick+`" platform="east"/> back`)
	// An old archived subscription must not keep the peer alive.
	old := b.create(200, "web", api.NewSession{Cwd: atHost(b.work)})
	b.want(200, "web", "POST", "/v1/internal/channels/"+old+"/members", api.NewMember{Session: far}, nil)
	on := true
	for _, id := range []string{old, ch} {
		b.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{id}, Archived: &on}, nil)
	}
	waitCond(t, "channel archive releases peer and archives both memberships", func() bool {
		return !b.s.ch.In(old, far) && len(b.s.archivedOf(old)) == 1 && !b.s.ch.In(ch, far) && a.s.remoteHolder(far) == ""
	})
	checkSnapshot()
}

// An agent of A puts itself in a channel of B's (docs/link.md "加入"): a member there as one A
// runs for B is, B driving it by the one way (far:, Sessions over the link). A's turns and B's
// never mix (排队): a call of B's waits for A's turn's end and begins the next; what A's turn
// writes and asks is none of B's. Out of B's last channel, it is A's own again, its agent left as
// it is.
func TestLinkJoinItself(t *testing.T) {
	t.Parallel()
	a, b := start(t), start(t)
	pairBoth(t, a, b)
	g, err := b.s.st.AddWorkspace("g", b.work+"/g")
	if err != nil {
		t.Fatal(err)
	}
	var made satori.Channel
	b.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": atHost(b.work)}}, &made)
	b.s.st.Assign(made.ID, g, true)
	room := url.PathEscape(b.s.self + "/" + made.ID) // as A names it

	home := a.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(a.work), Text: "first"})
	a.waitReply("web", home, "ok: first")
	sid := a.agentOf(home)
	a.want(200, "agent-in:"+sid, "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Session: sid}, nil)
	if !b.s.ch.In(made.ID, sid) || b.s.far.Far(sid) != a.s.self {
		t.Fatalf("not B's member: in %v, run at %q", b.s.ch.In(made.ID, sid), b.s.far.Far(sid))
	}
	missing := session.NewInputID()
	a.want(422, "agent-in:"+sid, "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Session: missing}, nil)
	if b.s.ch.In(made.ID, missing) || b.s.far.Far(missing) != "" {
		t.Fatalf("missing session joined B: in %v, run at %q", b.s.ch.In(made.ID, missing), b.s.far.Far(missing))
	}
	guest := b.addGuest("guest")
	b.want(200, "socket", "PUT", grantPath(store.Host, b.s.personID(guest)), api.MachineGrant{Guilds: []int64{g}, Harness: []string{"codex"}}, nil)
	lid, ok := a.s.links.Of(b.s.self)
	if !ok {
		t.Fatal("missing Link on A")
	}
	a.want(200, "socket", "PUT", grantPath("link:"+lid, b.s.personID(guest)), api.MachineGrant{Harness: []string{"codex"}}, nil)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if gr, known := b.s.receivedGrant(caller{Identity: b.s.webWho(guest, "")}, a.s.self); known && slices.Equal(gr.Harness, []string{"codex"}) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("guest Link Harness on A not synced to B")
		}
	}
	var denyOut map[string]any
	if code := b.satAs(guest, "message.create", map[string]any{"channel_id": made.ID, "content": `<at id="` + ident.AgentOf(b.s.self, sid) + `"/> forbidden`}, &denyOut); code != http.StatusForbidden {
		t.Fatalf("codex-only member calling self-joined claude: got %d, want 403", code)
	}

	// A's turn, at an ask: B sees none of it, answers none.
	a.send("web", home, api.Send{Text: "mine ASK"})
	var ask api.Ask
	for end := time.Now().Add(15 * time.Second); ask.Card == nil; time.Sleep(20 * time.Millisecond) {
		if st, err := a.s.ss.State(sid); err == nil && len(st.Asks) > 0 {
			ask = st.Asks[0]
		}
		if time.Now().After(end) {
			t.Fatal("no ask at A")
		}
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st, err := b.s.ss.State(sid)
		if err == nil && st.Status == api.StatusWaiting {
			if len(st.Asks) != 0 {
				t.Fatalf("A's ask at B: %+v", st.Asks)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("A's state not at B: %+v %v", st, err)
		}
	}
	if err := b.s.ss.AnswerCard(t.Context(), api.CardAnswer{Card: ask.Card.ID, Option: session.OptionAllow}); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("answered from B: %v", err)
	}
	// B's person calls it meanwhile: it waits, and runs once A's turn is over, said in B's room.
	b.wantSat(200, "web", "message.create", map[string]any{"channel_id": made.ID, "content": `<at id="` + ident.AgentOf(b.s.self, sid) + `"/> theirs`}, nil)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if st, err := a.s.ss.State(sid); err == nil && len(st.Queue) == 1 && len(st.Asks) == 1 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("B's call not queued at A")
		}
	}
	if code := a.answer("web", api.CardAnswer{Card: ask.Card.ID, Option: session.OptionAllow}); code != 200 {
		t.Fatalf("answered at A: %d", code)
	}
	a.waitSaid("web", home, "mine")
	b.waitSaid("web", made.ID, "theirs")
	for _, m := range b.said("web", made.ID) {
		if strings.Contains(m, "mine") {
			t.Fatalf("A's turn said in B's room: %q", m)
		}
	}
	for _, m := range a.said("web", home) {
		if strings.Contains(m, "theirs") {
			t.Fatalf("B's turn said in A's channel: %q", m)
		}
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if st, err := b.s.ss.State(sid); err == nil && st.Status == api.StatusIdle && st.WorkChannel == "" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("still lit at B")
		}
	}

	// B's people take it out, never archive it: it was not started for B's room.
	b.want(403, "web", "DELETE", "/v1/internal/channels/"+made.ID+"/members/"+url.PathEscape(ident.AgentOf(b.s.self, sid))+"?archive=1", nil, nil)
	// It leaves: B's no more, its agent going on at A.
	a.want(200, "agent-in:"+sid, "DELETE", "/v1/internal/channels/"+room+"/members/self", nil, nil)
	for end := time.Now().Add(10 * time.Second); a.s.heldBy(b.s.self, sid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("still B's at A")
		}
	}
	if st, err := a.s.ss.State(sid); err != nil || st.Archived || !a.s.ch.In(home, sid) {
		t.Fatalf("at A after: %+v %v", st, err)
	}
}

// B missed the end of A's turn. An idle state pushed from A must recover the original
// channel before a turn reporting the task arrives: B's own sweep (relay.Missed) was at its start,
// before the call was kept from before again here.
func TestFarStateRecoversBackgroundCall(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	rm := pairLink(t, a, b)
	ch := b.create(200, "web", api.NewSession{Cwd: atHost(b.work)})
	b.want(200, "socket", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "helper"}, nil)
	far := b.agentOf(ch)
	// Make the record at A, leaving B's destination channel without the first reply.
	other, sent := b.callIn("web", far, "prepare BGSTAY")
	b.waitHeld(far, 1)
	a.waitReply("socket", far, fmt.Sprintf("ok: #%d: prepare BGSTAY", sent.Seq))
	st, err := a.s.m.State(far)
	if err != nil || len(st.Tasks) != 1 {
		t.Fatalf("source task: %+v, %v", st, err)
	}
	task := st.Tasks[0].ID
	b.settled(far)
	c := b.held(far)[0]
	b.s.route.Drop(c)
	c.Channel, c.Held, c.Spoke, c.Tasks, c.Line = ch, false, false, nil, 0
	if _, err := b.s.route.Add(c); err != nil {
		t.Fatal(err)
	}
	b.reopenCalls()
	if err := rm.SetEffort(t.Context(), far, "high"); err != nil {
		t.Fatal(err)
	}
	b.waitSaid("web", ch, "ok:", "prepare BGSTAY")
	if got := b.waitHeld(far, 1); got != task {
		t.Fatalf("held for %q, want %q", got, task)
	}
	b.stopTask(far, task)
	b.waitSaid("web", ch, "report: "+task)
	b.noCalls(far)
	if n := b.count(ch, "prepare BGSTAY"); n != 1 {
		t.Errorf("first reply posted %d times", n)
	}
	if n := b.count(other, "report: "+task); n != 0 {
		t.Errorf("task report also reached the other channel %d times", n)
	}
}

// The record of an agent A runs in B's channel (kumo #261): B's people in the channel read it,
// whatever A's Link gives B's people.
func TestFarRecordByChannel(t *testing.T) {
	t.Parallel()
	b, a := startWith(t, withStartedDiscover(t)), start(t)
	rm := pairLink(t, a, b)
	var group api.Workspace
	b.want(200, "web", "POST", "/v1/internal/guilds", api.NewGuild{Name: "project", Path: atHost(b.work)}, &group)
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Workspace: group.ID, Text: "first"})
	b.waitReply("web", ch, "ok: first")
	own := b.agentOf(ch)
	var ms api.ChannelMembers
	b.want(200, "socket", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "helper"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session != "" && m.Session != own })
	if i < 0 {
		t.Fatalf("members: %+v", ms.Members)
	}
	far, nick := ms.Members[i].Session, ms.Members[i].Shown
	b.send("web", ch, api.Send{Text: "@" + nick + " ping"})
	b.waitSaid("web", ch, "ok: #", "ping")
	// A gives B's people nothing on its Link: the record is read all the same.
	l := a.s.links.List()[0]
	if err := a.s.st.ChangeAccess("link:"+l.ID, l.App+"/*", "", nil); err != nil {
		t.Fatal(err)
	}
	if p := b.page("web", far); len(p.Blocks) == 0 {
		t.Fatalf("its record: %+v", p)
	}
}

// unwaited is more than anything takes here that does not wait for another Iridium's answer: a call
// to one that never answers is given longer (30 s, sessions' callTimeout).
const unwaited = 20 * time.Second

// hangingStateConn is another Iridium that answers a session's State once released.
type hangingStateConn struct {
	ctx           context.Context
	hello         *sessions.Hello
	in            chan sessions.Msg
	ready         chan struct{}
	readyOnce     sync.Once
	release       chan struct{}
	stateAsked    chan string
	sendAs        chan string
	sendAsStarted chan string
	holdSendAs    chan struct{}
	sendAsMissing map[string]bool
	replies       map[string]api.SessionState
	mu            sync.Mutex
	closed        bool
	wg            sync.WaitGroup
}

func (c *hangingStateConn) startBg(fn func()) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.wg.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.wg.Done()
		fn()
	}()
}

func (c *hangingStateConn) closeWait() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.wg.Wait()
}

func (c *hangingStateConn) Read(ctx context.Context) (sessions.Msg, error) {
	if h := c.hello; h != nil {
		c.hello = nil
		return sessions.Msg{Hello: h}, nil
	}
	select {
	case m := <-c.in:
		return m, nil
	case <-ctx.Done():
		return sessions.Msg{}, ctx.Err()
	}
}

func (c *hangingStateConn) Ping(context.Context) error { return nil }

func (c *hangingStateConn) Write(_ context.Context, m sessions.Msg) error {
	if m.Hello != nil {
		c.readyOnce.Do(func() { close(c.ready) })
	}
	if m.M == "State" {
		var id string
		if len(m.A) > 0 {
			_ = json.Unmarshal(m.A[0], &id)
		}
		select {
		case c.stateAsked <- id:
		default:
		}
		msgID := m.ID
		c.startBg(func() {
			select {
			case <-c.release:
			case <-c.ctx.Done():
				return
			}
			reply := sessions.Msg{ID: msgID}
			if st, ok := c.replies[id]; ok {
				raw, _ := json.Marshal(st)
				reply.R = []json.RawMessage{raw}
			} else {
				reply.E = &sessions.Err{Code: "not_found", Text: session.ErrNotFound.Error()}
			}
			select {
			case c.in <- reply:
			case <-c.ctx.Done():
			}
		})
	}
	if m.M == "End" {
		select {
		case c.in <- sessions.Msg{ID: m.ID, R: []json.RawMessage{json.RawMessage("0")}}:
		case <-c.ctx.Done():
		}
		return nil
	}
	if m.M == "InTurn" {
		inTurn, _ := json.Marshal(false)
		known, _ := json.Marshal(true)
		select {
		case c.in <- sessions.Msg{ID: m.ID, R: []json.RawMessage{inTurn, known}}:
		case <-c.ctx.Done():
		}
		return nil
	}
	if m.M == "SendAs" {
		var id string
		if len(m.A) > 0 {
			_ = json.Unmarshal(m.A[0], &id)
		}
		select {
		case c.sendAs <- id:
		default:
		}
		if c.sendAsStarted != nil {
			select {
			case c.sendAsStarted <- id:
			default:
			}
		}
		sendReply := func() {
			reply := sessions.Msg{ID: m.ID}
			if c.sendAsMissing[id] {
				reply.E = &sessions.Err{Code: "not_found", Text: session.ErrNotFound.Error()}
			} else {
				inID, _ := json.Marshal(session.NewInputID())
				queued, _ := json.Marshal(false)
				reply.R = []json.RawMessage{inID, queued}
			}
			select {
			case c.in <- reply:
			case <-c.ctx.Done():
			}
		}
		if c.holdSendAs != nil {
			c.startBg(func() {
				select {
				case <-c.holdSendAs:
				case <-c.ctx.Done():
					return
				}
				sendReply()
			})
		} else {
			sendReply()
		}
	}
	return nil
}

func postSocketTimeout(t *testing.T, l *live, timeout time.Duration, path string, body any, out any) (int, error) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://ir"+path, r)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := l.sock.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(data, out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

func memberBySession(ms []api.ChannelMember, id string) (api.ChannelMember, bool) {
	i := slices.IndexFunc(ms, func(m api.ChannelMember) bool { return m.Session == id })
	if i < 0 {
		return api.ChannelMember{}, false
	}
	return ms[i], true
}

func waitUntil(t *testing.T, timeout time.Duration, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if fn() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func sendMessageTimeout(t *testing.T, l *live, timeout time.Duration, ch, text string) (int, error) {
	t.Helper()
	var m satori.Meta
	l.do("web", "POST", "/v1/meta", map[string]any{}, &m)
	if len(m.Logins) == 0 || m.Logins[0].User == nil {
		return 0, fmt.Errorf("missing web login meta: %+v", m)
	}
	lg := m.Logins[0]
	b, _ := json.Marshal(map[string]any{"channel_id": ch, "_data": map[string]any{"text": text}})
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.base+"/v1/message.create", bytes.NewReader(b))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(satori.HeaderPlatform, lg.Platform)
	req.Header.Set(satori.HeaderUser, lg.User.ID)
	resp, err := l.web.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.ReadAll(resp.Body)
	return resp.StatusCode, nil
}

func TestInviteLocalAgentWhileRemoteStateHangs(t *testing.T) {
	t.Parallel()
	l := start(t)
	peer, _, err := l.s.gate().CreateApp("east", linkAppType)
	if err != nil {
		t.Fatal(err)
	}
	var group api.Workspace
	l.want(200, "web", "POST", "/v1/internal/guilds", api.NewGuild{Name: "project", Path: atHost(l.work)}, &group)
	chWithFar := l.create(200, "web", api.NewSession{Workspace: group.ID})
	chLocalOnly := l.create(200, "web", api.NewSession{Workspace: group.ID})

	farKnown := session.NewInputID()
	farBlank := session.NewInputID()
	farHidden := session.NewInputID()
	farFresh := session.NewInputID()
	farHiddenSub := session.NewInputID()
	farMissing := session.NewInputID()
	if err := l.s.keepFar(farKnown, farRow{App: peer.ID, Login: "claude"}); err != nil {
		t.Fatal(err)
	}
	knownState := api.SessionState{
		Session:   api.Session{ID: farKnown, Agent: api.AgentClaude, Node: peer.ID, Color: api.Color("blue")},
		Face:      "vknown",
		AgentName: "KnownFar",
	}
	rm := l.s.far.Remote(peer.ID)
	rm.Seed(knownState)
	l.s.seedFarShown(knownState)
	if _, err := l.s.ch.Join(chWithFar, farKnown, nil, "", false); err != nil {
		t.Fatal(err)
	}

	blankState := api.SessionState{
		Session:   api.Session{ID: farBlank, Agent: api.AgentClaude},
		Face:      "vblank1",
		AgentName: "Haruka",
		Model:     "claude-sonnet-4-5",
	}
	ctx, cancel := context.WithCancel(context.Background())
	conn := &hangingStateConn{
		ctx:           ctx,
		hello:         &sessions.Hello{Node: peer.ID, Methods: sessions.Methods(), OwnIDs: true, Wire: sessions.WireNow},
		in:            make(chan sessions.Msg, 8),
		ready:         make(chan struct{}),
		release:       make(chan struct{}),
		stateAsked:    make(chan string, 8),
		sendAs:        make(chan string, 32),
		sendAsMissing: map[string]bool{farMissing: true},
		replies: map[string]api.SessionState{
			farKnown:   knownState,
			farBlank:   blankState,
			farFresh:   {Session: api.Session{ID: farFresh, Agent: api.AgentClaude}, AgentName: "Fresh"},
			farMissing: {Session: api.Session{ID: farMissing, Agent: api.AgentClaude}, AgentName: "Missing"},
		},
	}
	attachDone := make(chan error, 1)
	go func() { attachDone <- rm.Attach(ctx, conn) }()
	t.Cleanup(func() {
		cancel()
		<-attachDone
		conn.closeWait()
	})
	select {
	case <-conn.ready:
	case <-time.After(unwaited):
		t.Fatal("remote stub failed to connect")
	}

	// Register farBlank after OnConnect completes so stateAsked proves the invite path warms on demand.
	if err := l.s.keepFar(farBlank, farRow{App: peer.ID, Login: "claude"}); err != nil {
		t.Fatal(err)
	}
	rm.Follow([]string{farKnown, farBlank})
	if _, err := l.s.ch.Join(chWithFar, farBlank, nil, "", false); err != nil {
		t.Fatal(err)
	}

	// While remote State hangs, inviting with Text and sending an ordinary message do not wait for it.
	var ms api.ChannelMembers
	code, err := postSocketTimeout(t, l, unwaited, "/v1/internal/channels/"+chWithFar+"/members", api.NewMember{
		Agent: api.AgentClaude,
		Text:  "please check in",
		On:    []api.Trigger{{Message: &api.MessageTrigger{}}},
	}, &ms)
	if err != nil || code != http.StatusOK {
		t.Errorf("invite into chWithFar while remote State hangs: code=%d err=%v", code, err)
	} else {
		var agents int
		for _, m := range ms.Members {
			if m.Session != "" {
				agents++
			}
		}
		if agents != 3 {
			t.Errorf("chWithFar agent count = %d, want 3 (%+v)", agents, ms.Members)
		}
		if m, ok := memberBySession(ms.Members, farKnown); !ok || m.Shown != "KnownFar" || m.Nick != "KnownFar" || !strings.Contains(m.Avatar, "v=vknown") {
			t.Errorf("farKnown member = %+v (ok=%v)", m, ok)
		}
		if m, ok := memberBySession(ms.Members, farBlank); !ok || m.Node != peer.ID {
			t.Errorf("farBlank member = %+v (ok=%v)", m, ok)
		}
	}
	select {
	case got := <-conn.stateAsked:
		if got != farBlank {
			t.Errorf("background State asked for %s, want %s", got, farBlank)
		}
	case <-time.After(unwaited):
		t.Errorf("expected background State warm request for farBlank")
	}

	if err := l.s.keepFar(farHidden, farRow{App: peer.ID, Login: "claude"}); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.Hide("claude", farHidden, 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := l.s.ch.Join(chWithFar, farHidden, nil, "", false); err != nil {
		t.Fatal(err)
	}
	agentsList, _ := l.s.relay.Agents(chWithFar)
	var gotIDs []string
	for _, a := range agentsList {
		gotIDs = append(gotIDs, a.Session)
	}
	if !slices.Contains(gotIDs, farKnown) || !slices.Contains(gotIDs, farBlank) || slices.Contains(gotIDs, farHidden) {
		t.Fatalf("relay.Agents(chWithFar) = %v, want +%s +%s -%s", gotIDs, farKnown, farBlank, farHidden)
	}

	l.waitSaid("web", chWithFar, "ok: #", "please check in")
	code, err = sendMessageTimeout(t, l, unwaited, chWithFar, "ordinary hello")
	if err != nil || code != http.StatusOK {
		t.Errorf("send message into chWithFar while remote State hangs: code=%d err=%v", code, err)
	}
	l.waitSaid("web", chWithFar, "ok: #", "ordinary hello")

	var msLocal api.ChannelMembers
	code, err = postSocketTimeout(t, l, unwaited, "/v1/internal/channels/"+chLocalOnly+"/members", api.NewMember{Agent: api.AgentClaude}, &msLocal)
	if err != nil || code != http.StatusOK {
		t.Errorf("invite into chLocalOnly while remote State hangs: code=%d err=%v", code, err)
	}
	if t.Failed() {
		return
	}

	if got := l.s.facesSaid()[farKnown]; got != "vknown" {
		t.Fatalf("facesSaid[%s] = %q, want %q", farKnown, got, "vknown")
	}

	// Releasing State completes background warming and notifies faces/members for the first state arrival.
	close(conn.release)
	waitUntil(t, unwaited, "farBlank warmed in faces and members", func() bool {
		if l.s.facesSaid()[farBlank] != "vblank1" {
			return false
		}
		var cur api.ChannelMembers
		l.want(200, "socket", "GET", "/v1/internal/channels/"+chWithFar+"/members", nil, &cur)
		m, ok := memberBySession(cur.Members, farBlank)
		return ok && m.Shown == "Haruka" && m.Nick == "Haruka" && m.Model == "claude-sonnet-4-5" && strings.Contains(m.Avatar, "v=vblank1")
	})

	// Subsequent pushed state updates face and name in both facesSaid and members.
	updated := knownState
	updated.Face = "vknown2"
	updated.AgentName = "RenamedFar"
	val, _ := json.Marshal(updated)
	ev, _ := json.Marshal(map[string]any{"key": "session:" + farKnown, "value": json.RawMessage(val)})
	conn.in <- sessions.Msg{S: farKnown, State: ev}
	waitUntil(t, unwaited, "farKnown update in faces and members", func() bool {
		if l.s.facesSaid()[farKnown] != "vknown2" {
			return false
		}
		var cur api.ChannelMembers
		l.want(200, "socket", "GET", "/v1/internal/channels/"+chWithFar+"/members", nil, &cur)
		m, ok := memberBySession(cur.Members, farKnown)
		return ok && m.Shown == "RenamedFar" && m.Nick == "RenamedFar" && strings.Contains(m.Avatar, "v=vknown2")
	})

	// With State normal: uncached farFresh receives SendAs; locally hidden farHiddenSub does not;
	// farMissing is excluded by Counts after its first ErrNotFound without another undelivered notice.
	msgOn := []api.Trigger{{Message: &api.MessageTrigger{}}}
	for _, id := range []string{farFresh, farHiddenSub, farMissing} {
		if err := l.s.keepFar(id, farRow{App: peer.ID, Login: "claude"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.s.st.Hide("claude", farHiddenSub, 0, 0); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{farFresh, farHiddenSub, farMissing} {
		if _, err := l.s.ch.Join(chWithFar, id, msgOn, "", false); err != nil {
			t.Fatal(err)
		}
	}
	drainSendAs := func(wantFresh, wantMissing int, what string) {
		t.Helper()
		var freshN, missingN int
		waitUntil(t, unwaited, what, func() bool {
			for {
				select {
				case id := <-conn.sendAs:
					switch id {
					case farFresh:
						freshN++
					case farMissing:
						missingN++
					case farHiddenSub:
						t.Errorf("locally archived %s must not receive SendAs", farHiddenSub)
					}
				default:
					return freshN >= wantFresh && missingN >= wantMissing
				}
			}
		})
		if freshN != wantFresh || missingN != wantMissing {
			t.Fatalf("%s: SendAs counts fresh=%d missing=%d, want %d/%d", what, freshN, missingN, wantFresh, wantMissing)
		}
	}
	code, err = sendMessageTimeout(t, l, unwaited, chWithFar, "first normal")
	if err != nil || code != http.StatusOK {
		t.Fatalf("first normal send: code=%d err=%v", code, err)
	}
	drainSendAs(1, 1, "first normal SendAs")
	l.waitSaid("web", chWithFar, "未送达")
	waitUntil(t, unwaited, "farMissing marked absent", func() bool {
		return rm.Absent(farMissing)
	})
	undeliveredBefore := 0
	for _, m := range l.said("web", chWithFar) {
		if strings.Contains(m, "未送达") {
			undeliveredBefore++
		}
	}
	code, err = sendMessageTimeout(t, l, unwaited, chWithFar, "second normal")
	if err != nil || code != http.StatusOK {
		t.Fatalf("second normal send: code=%d err=%v", code, err)
	}
	l.waitSaid("web", chWithFar, "ok: #", "second normal")
	drainSendAs(1, 0, "second normal SendAs")
	undeliveredAfter := 0
	for _, m := range l.said("web", chWithFar) {
		if strings.Contains(m, "未送达") {
			undeliveredAfter++
		}
	}
	if undeliveredAfter != undeliveredBefore {
		t.Fatalf("unexpected undelivered notice after farMissing excluded: before=%d after=%d", undeliveredBefore, undeliveredAfter)
	}
}

func TestRemoteWakeDoesNotBlockLocalAgentAndKeepsKindCheck(t *testing.T) {
	t.Parallel()
	l := start(t)
	s := l.s
	group, err := s.st.AddWorkspace("proj", filepath.Join(l.work, "proj"))
	if err != nil {
		t.Fatal(err)
	}

	attachStub := func(name string, replies map[string]api.SessionState, holdState, holdSendAs bool) (string, *hangingStateConn, func(), func()) {
		peer, _, err := s.gate().CreateApp(name, linkAppType)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		relState := make(chan struct{})
		var stateOnce sync.Once
		openState := func() { stateOnce.Do(func() { close(relState) }) }
		if !holdState {
			openState()
		}
		var holdSend chan struct{}
		var sendOnce sync.Once
		openSend := func() {}
		if holdSendAs {
			holdSend = make(chan struct{})
			openSend = func() { sendOnce.Do(func() { close(holdSend) }) }
		}
		conn := &hangingStateConn{
			ctx:           ctx,
			hello:         &sessions.Hello{Node: peer.ID, Methods: sessions.Methods(), OwnIDs: true, Wire: sessions.WireNow},
			in:            make(chan sessions.Msg, 16),
			ready:         make(chan struct{}),
			release:       relState,
			stateAsked:    make(chan string, 16),
			sendAs:        make(chan string, 16),
			sendAsStarted: make(chan string, 16),
			holdSendAs:    holdSend,
			replies:       replies,
		}
		rm := s.far.Remote(peer.ID)
		done := make(chan error, 1)
		go func() { done <- rm.Attach(ctx, conn) }()
		t.Cleanup(func() {
			openState()
			openSend()
			cancel()
			<-done
			conn.closeWait()
		})
		select {
		case <-conn.ready:
		case <-time.After(unwaited):
			t.Fatalf("stub %s failed to connect", name)
		}
		return peer.ID, conn, openState, openSend
	}

	// Scenario A: remote State hangs (SendAs open); remote is joined BEFORE local agent.
	chA := l.create(200, "web", api.NewSession{Workspace: group, Cwd: atHost(l.work)})
	farA := session.NewInputID()
	peerA, connA, openStateA, _ := attachStub("stub-east", map[string]api.SessionState{
		farA: {Session: api.Session{ID: farA, Agent: api.AgentClaude}, AgentName: "RemoteA"},
	}, true, false)
	if err := s.keepFar(farA, farRow{App: peerA, Login: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ch.Join(chA, farA, nil, "remotea", false); err != nil {
		t.Fatal(err)
	}
	l.want(200, "socket", "POST", "/v1/internal/channels/"+chA+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "locala"}, nil)
	sendADone := make(chan struct {
		code int
		err  error
	}, 1)
	go func() {
		code, err := sendMessageTimeout(t, l, unwaited, chA, "@remotea @locala pingA")
		sendADone <- struct {
			code int
			err  error
		}{code, err}
	}()
	// Local agent must reply immediately while remote State is still blocked.
	select {
	case got := <-connA.stateAsked:
		if got != farA {
			t.Fatalf("scenario A: stateAsked = %s, want %s", got, farA)
		}
	case <-time.After(unwaited):
		t.Fatal("scenario A: remote State never asked")
	}
	l.waitSaid("web", chA, "pingA")
	l.waitSaid("web", chA, "ok: #", "pingA")
	openStateA()
	if res := <-sendADone; res.err != nil || res.code != http.StatusOK {
		t.Fatalf("scenario A send: code=%d err=%v", res.code, res.err)
	}

	// Kind check stays enforced while remote State hangs (both cached and uncached claude sessions).
	farCached := session.NewInputID()
	farUncached := session.NewInputID()
	farUnknown := session.NewInputID()
	farRole := session.NewInputID()
	peerKind, connKind, openStateKind, _ := attachStub("stub-kind", map[string]api.SessionState{
		farCached:   {Session: api.Session{ID: farCached, Agent: api.AgentClaude}, AgentName: "CachedA"},
		farUncached: {Session: api.Session{ID: farUncached, Agent: api.AgentClaude}, AgentName: "UncachedA"},
		farUnknown:  {Session: api.Session{ID: farUnknown, Agent: api.AgentClaude}, AgentName: "UnknownA"},
		farRole:     {Session: api.Session{ID: farRole, Agent: api.AgentCodex}, AgentName: "RoleCodex"},
	}, true, false)
	guest := l.addGuest("guest")
	l.want(200, "socket", "PUT", grantPath(store.Host, s.personID(guest)), api.MachineGrant{Guilds: []int64{group}, Harness: []string{"codex"}}, nil)
	if err := s.keepFar(farCached, farRow{App: peerKind, Login: "claude"}); err != nil {
		t.Fatal(err)
	}
	cachedSt := api.SessionState{Session: api.Session{ID: farCached, Agent: api.AgentClaude, Node: peerKind}, AgentName: "CachedA"}
	s.far.Remote(peerKind).Seed(cachedSt)
	s.seedFarShown(cachedSt)
	if _, err := s.ch.Join(chA, farCached, nil, "cacheda", false); err != nil {
		t.Fatal(err)
	}
	if err := s.keepFar(farUncached, farRow{App: peerKind, Login: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ch.Join(chA, farUncached, nil, "uncacheda", false); err != nil {
		t.Fatal(err)
	}
	for _, nick := range []string{"cacheda", "uncacheda"} {
		httpDone := make(chan int, 1)
		go func() {
			var out map[string]any
			httpDone <- l.satAs(guest, "message.create", map[string]any{"channel_id": chA, "content": "@" + nick + " forbidden"}, &out)
		}()
		select {
		case code := <-httpDone:
			if code != http.StatusForbidden {
				t.Fatalf("@%s as codex-only member: got %d, want 403", nick, code)
			}
		case <-time.After(unwaited):
			t.Fatalf("@%s as codex-only member blocked while remote State hangs", nick)
		}
	}
	for {
		select {
		case got := <-connKind.sendAs:
			if got == farCached || got == farUncached {
				t.Fatalf("disallowed member sent SendAs to %s", got)
			}
		default:
			goto checkedNoSendAs
		}
	}
checkedNoSendAs:
	openStateKind()
	if err := s.keepFar(farUnknown, farRow{App: peerKind}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ch.Join(chA, farUnknown, nil, "unknowna", false); err != nil {
		t.Fatal(err)
	}
	var unknownOut map[string]any
	if code := l.satAs(guest, "message.create", map[string]any{"channel_id": chA, "content": "@unknowna forbidden"}, &unknownOut); code != http.StatusForbidden {
		t.Fatalf("@unknowna as codex-only member: got %d, want 403", code)
	}
	for {
		select {
		case got := <-connKind.sendAs:
			if got == farUnknown {
				t.Fatalf("disallowed member sent SendAs to %s", got)
			}
		default:
			goto checkedUnknown
		}
	}
checkedUnknown:
	if err := s.keepFar(farRole, farRow{App: peerKind, Login: "Reviewer"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ch.Join(chA, farRole, nil, "rolecodex", false); err != nil {
		t.Fatal(err)
	}
	var roleOut map[string]any
	if code := l.satAs(guest, "message.create", map[string]any{"channel_id": chA, "content": "@rolecodex allowed"}, &roleOut); code != http.StatusOK {
		t.Fatalf("@rolecodex as codex-only member: got %d, want 200", code)
	}

	// Scenario B: State open, SendAs blocked; remote is joined BEFORE local agent.
	chB := l.create(200, "web", api.NewSession{Workspace: group, Cwd: atHost(l.work)})
	farB := session.NewInputID()
	peerB, connB, _, openSendB := attachStub("stub-west", map[string]api.SessionState{
		farB: {Session: api.Session{ID: farB, Agent: api.AgentClaude}, AgentName: "RemoteB"},
	}, false, true)
	if err := s.keepFar(farB, farRow{App: peerB, Login: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ch.Join(chB, farB, nil, "remoteb", false); err != nil {
		t.Fatal(err)
	}
	l.want(200, "socket", "POST", "/v1/internal/channels/"+chB+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "localb"}, nil)
	sendBDone := make(chan struct {
		code int
		err  error
	}, 1)
	go func() {
		code, err := sendMessageTimeout(t, l, unwaited, chB, "@remoteb @localb pingB")
		sendBDone <- struct {
			code int
			err  error
		}{code, err}
	}()
	select {
	case <-connB.sendAsStarted:
	case <-time.After(unwaited):
		t.Fatal("scenario B: remote SendAs never started")
	}
	l.waitSaid("web", chB, "pingB")
	l.waitSaid("web", chB, "ok: #", "pingB")
	openSendB()
	if res := <-sendBDone; res.err != nil || res.code != http.StatusOK {
		t.Fatalf("scenario B send: code=%d err=%v", res.code, res.err)
	}
}

// A channel is read while the Iridium of one of its agents does not answer: that agent's messages
// are under the name it said last, asked for of no one.
func TestChannelReadWhileRemoteStateHangs(t *testing.T) {
	t.Parallel()
	l := start(t)
	peer, _, err := l.s.gate().CreateApp("east", linkAppType)
	if err != nil {
		t.Fatal(err)
	}
	ch := l.create(200, "web", api.NewSession{Cwd: atHost(l.work)})
	far := session.NewInputID()
	if err := l.s.keepFar(far, farRow{App: peer.ID, Login: "claude"}); err != nil {
		t.Fatal(err)
	}
	st := api.SessionState{Session: api.Session{ID: far, Agent: api.AgentClaude, Node: peer.ID}, AgentName: "KnownFar"}
	rm := l.s.far.Remote(peer.ID)
	rm.Seed(st)
	l.s.seedFarShown(st)
	if _, err := l.s.ch.Join(ch, far, nil, "", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.s.ch.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: ident.AgentOf(l.s.self, far), Kind: channel.KindSaid, Text: "from afar"}, D: channel.Data{Session: far}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	conn := &hangingStateConn{
		ctx:        ctx,
		hello:      &sessions.Hello{Node: peer.ID, Methods: sessions.Methods(), OwnIDs: true, Wire: sessions.WireNow},
		in:         make(chan sessions.Msg, 8),
		ready:      make(chan struct{}),
		release:    make(chan struct{}),
		stateAsked: make(chan string, 8),
		sendAs:     make(chan string, 8),
	}
	attachDone := make(chan error, 1)
	go func() { attachDone <- rm.Attach(ctx, conn) }()
	t.Cleanup(func() {
		cancel()
		<-attachDone
		conn.closeWait()
	})
	select {
	case <-conn.ready:
	case <-time.After(unwaited):
		t.Fatal("remote stub failed to connect")
	}
	read := make(chan []string, 1)
	go func() { read <- l.said("web", ch) }()
	select {
	case all := <-read:
		if !slices.ContainsFunc(all, func(m string) bool { return strings.Contains(m, "KnownFar") && strings.Contains(m, "from afar") }) {
			t.Fatalf("the far agent's message: %q", all)
		}
	case <-time.After(unwaited):
		t.Fatal("the channel is not read while the far agent's Iridium does not answer")
	}
}
