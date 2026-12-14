package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/discover"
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
	var made serverlink.View
	a.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{Name: "Bee", URL: b.base, As: "east",
		Offered: []serverlink.OfferState{{Login: "claude", Agent: api.AgentClaude}}}, &made)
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
	// Out of the channel: A is told, and it is forgotten here.
	b.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(b.s.self, far), nil, nil)
	if b.s.far.Far(far) != "" {
		t.Fatal("still routed there")
	}
	// A late snapshot from the old stream cannot restore detached state.
	rm.OnState("context:"+far, []byte(`{"used":17}`))
	for _, key := range []string{"session:" + far, "context:" + far} {
		if got := b.s.hub.Get(key); string(got) != "null" {
			t.Fatalf("still carrying %s", key)
		}
	}
	if a.s.heldBy(b.s.self, far) {
		t.Fatal("A still runs it for B")
	}
}

// One of A's roles added in a channel of B's own, as B's + panel adds it: listed at B as A lists
// it (GET internal/roles?node=), started at A as a session of A's own started as that role is (its
// model, copy of its persona). A role of a kind A does not share: refused there. Its
// card and its face read and changed from B are A's, none kept at B.
func TestFarMemberRole(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	_, node := pairBoth(t, a, b)
	var role, other api.Role
	a.want(200, "web", "POST", "/v1/internal/roles", api.NewRole{Role: api.Role{Name: "Sora", Agent: api.AgentClaude, Model: "haiku", Persona: "quiet"}}, &role)
	a.want(200, "web", "POST", "/v1/internal/roles", api.NewRole{Role: api.Role{Name: "Kai", Agent: api.AgentCodex}}, &other)
	var roles []api.Role
	b.want(200, "web", "GET", "/v1/internal/roles?node="+url.QueryEscape(node), nil, &roles)
	if !slices.ContainsFunc(roles, func(r api.Role) bool { return r.ID == role.ID && r.Model == "haiku" }) {
		t.Fatalf("A's roles at B: %+v", roles)
	}
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "first"})
	b.waitReply("web", ch, "ok: first")
	own := b.agentOf(ch)
	var ms api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: node, Role: role.ID, Nick: "sora-1"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session != "" && m.Session != own })
	if i < 0 || ms.Members[i].Node != node {
		t.Fatalf("members: %+v", ms.Members)
	}
	far := ms.Members[i].Session
	st, err := a.s.m.State(far)
	if err != nil || st.Pick != "haiku" {
		t.Fatalf("its model at A: %+v %v", st, err)
	}
	if p := a.s.st.Profile(store.ChannelProfileKey(far)); p.Persona != "quiet" {
		t.Fatalf("its persona at A: %q", p.Persona)
	}
	if code := b.do("web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: node, Role: other.ID}, nil); code != 400 {
		t.Fatalf("a role of a kind not shared: %d", code)
	}

	// Its card at B is A's, where it runs (sessions.Sessions.Card): read, changed, kept as a role.
	member := ident.AgentOf(b.s.self, far)
	var card api.MemberCard
	b.want(200, "web", "GET", "/v1/internal/members/"+member, nil, &card)
	if card.Persona != "quiet" {
		t.Fatalf("its card at B: %+v", card.Profile)
	}
	loud, name, glyph := "loud", "Sora", "🌸"
	b.want(200, "web", "PATCH", "/v1/internal/members/"+member+"?channel="+ch, api.ProfilePatch{Name: &name, Persona: &loud, Avatar: &glyph}, nil)
	if p := a.s.st.Profile(store.ChannelProfileKey(far)); p.Persona != "loud" || p.Avatar != glyph || a.s.ch.Name(far) != "Sora" {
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
	var kept api.Role
	b.want(200, "web", "POST", "/v1/internal/roles", api.NewRole{Session: far}, &kept)
	if kept.Persona != "loud" || kept.Model != "haiku" {
		t.Fatalf("its role kept at B: %+v", kept)
	}

	// Local caller's recent use of A's role and kind is overlaid on GET internal/roles?node= and
	// returned by GET internal/roles?used=kinds, isolated per caller.
	var afterRoles []api.Role
	b.want(200, "web", "GET", "/v1/internal/roles?node="+url.QueryEscape(node), nil, &afterRoles)
	roleIdx := slices.IndexFunc(afterRoles, func(r api.Role) bool { return r.ID == role.ID })
	otherIdx := slices.IndexFunc(afterRoles, func(r api.Role) bool { return r.ID == other.ID })
	if roleIdx < 0 || afterRoles[roleIdx].Used <= 0 || (otherIdx >= 0 && afterRoles[otherIdx].Used != 0) {
		t.Fatalf("overlaid role uses at B: %+v", afterRoles)
	}
	var kindUses map[string]int64
	b.want(200, "web", "GET", "/v1/internal/roles?used=kinds", nil, &kindUses)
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
	// Opening a peer role by its Name (not ID) still normalizes to canonical ID on write so
	// GET internal/roles?node= overlays Used via the single ID key.
	var namedRole api.Role
	a.want(200, "web", "POST", "/v1/internal/roles", api.NewRole{Name: "Mio", Agent: api.AgentClaude, Persona: "calm"}, &namedRole)
	var byName api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Node: node, Agent: "claude", Role: namedRole.Name}, &byName)
	var afterByName []api.Role
	b.want(200, "web", "GET", "/v1/internal/roles?node="+url.QueryEscape(node), nil, &afterByName)
	namedAfter := slices.IndexFunc(afterByName, func(r api.Role) bool { return r.ID == namedRole.ID })
	if namedAfter < 0 || afterByName[namedAfter].Used <= 0 {
		t.Fatalf("peer role opened by name did not record canonical ID usage: %+v", afterByName)
	}

	var otherRoles []api.Role
	if code := b.doWith("bare-web", "GET", "/v1/internal/roles?node="+url.QueryEscape(node), nil, &otherRoles, otherHdr); code != 200 {
		t.Fatalf("other login roles: %d", code)
	}
	if i := slices.IndexFunc(otherRoles, func(r api.Role) bool { return r.ID == role.ID }); i < 0 || otherRoles[i].Used != 0 {
		t.Fatalf("other login saw caller's role use: %+v", otherRoles)
	}
	var otherKindUses map[string]int64
	if code := b.doWith("bare-web", "GET", "/v1/internal/roles?used=kinds", nil, &otherKindUses, otherHdr); code != 200 {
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

// A file of an agent A runs for B crosses in pieces (sessions.ReadFile, PutFile), of any size:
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
	big := make([]byte, 37<<20+7)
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

// Another Iridium's agent in a channel here, as one of this one's: renamed and coloured there, as the person here, its state saying them here; archived
// out of the channel and brought back, that Iridium carrying it on for this one again.
func TestFarAgentCard(t *testing.T) {
	t.Parallel()
	indexed := func(s *Server, cfg config.Config, _ string) {
		empty := t.TempDir()
		s.Discover = discover.New(discover.Options{ClaudeDir: cfg.ClaudeHome, CodexHome: empty, PiSessions: empty, DshHome: empty, Store: s.st, Hub: s.hub, Procs: discover.ProcFS{Root: empty}, Logf: t.Logf})
	}
	b, a := startWith(t, indexed), startWith(t, indexed)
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
		if !slices.ContainsFunc(rows, func(row api.ManagedAgent) bool {
			return row.ID == far && (node == a || len(row.In) == 1 && row.In[0].ID == ch)
		}) {
			t.Fatalf("managed at %s: %+v", node.s.self, rows)
		}
	}

	// Its name: set at A, where it is; here at once.
	name := "Kaede"
	b.want(200, "web", "PATCH", "/v1/internal/members/"+member+"?channel="+ch, api.ProfilePatch{Name: &name}, nil)
	if a.s.ch.Name(far) != "Kaede" || b.s.ch.Name(far) != "Kaede" || b.s.ch.ShownIn(ch, far) != "Kaede" {
		t.Fatalf("name at A %q, here %q (%q in the channel)", a.s.ch.Name(far), b.s.ch.Name(far), b.s.ch.ShownIn(ch, far))
	}
	taken := "Other"
	a.addPanel(taken)
	b.want(409, "web", "PATCH", "/v1/internal/members/"+member, api.ProfilePatch{Name: &taken}, nil)
	bad := "no spaces allowed"
	if code := b.do("web", "PATCH", "/v1/internal/members/"+member, api.ProfilePatch{Name: &bad}, nil); code != 400 {
		t.Fatalf("a name that is none: %d", code)
	}
	// Its colour: its card's and its row's tag, kept at A alone, said here as A says it.
	red, blue := api.ColorRed, api.ColorBlue
	b.want(200, "web", "PATCH", "/v1/internal/members/"+member, api.ProfilePatch{Color: &red}, nil)
	var card api.Profile
	b.want(200, "web", "GET", "/v1/internal/members/"+member, nil, &card)
	if a.s.st.Overlay(far).Color != string(red) || b.s.st.Overlay(far).Color != "" || card.Color != red {
		t.Fatalf("colour at A %q, here %q, its card %q", a.s.st.Overlay(far).Color, b.s.st.Overlay(far).Color, card.Color)
	}
	b.want(200, "web", "PATCH", "/v1/internal/sessions/"+far, api.SessionPatch{Color: &blue}, nil)
	if a.s.st.Overlay(far).Color != string(blue) {
		t.Fatalf("row's colour at A: %q", a.s.st.Overlay(far).Color)
	}
	if st, err := b.s.ss.State(far); err != nil || st.Color != blue {
		t.Fatalf("B's state: %+v %v", st, err)
	}
	// Set at A (its agent's own): here as its state says it.
	green := api.ColorGreen
	if err := a.s.patch(context.Background(), far, api.SessionPatch{Color: &green}); err != nil {
		t.Fatal(err)
	}
	a.s.m.Refresh([]string{far})
	farColor := func() api.Color { st, _ := b.s.ss.State(far); return st.Color }
	for deadline := time.Now().Add(10 * time.Second); farColor() != green; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("A's colour here: %q", farColor())
		}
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
	g, err := b.s.st.CreateWorkspace("g", b.work+"/g")
	if err != nil {
		t.Fatal(err)
	}
	var made satori.Channel
	b.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": atHost(b.work)}}, &made)
	b.s.st.Assign(made.ID, g, true)
	link := b.s.links.List()[0]
	b.want(200, "socket", "PATCH", "/v1/internal/serverlinks/"+link.ID, api.ServerLinkPatch{Groups: &[]int64{g}}, nil)
	room := url.PathEscape(b.s.self + "/" + made.ID) // as A names it

	home := a.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(a.work), Text: "first"})
	a.waitReply("web", home, "ok: first")
	sid := a.agentOf(home)
	a.want(200, "agent-in:"+sid, "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Session: sid}, nil)
	if !b.s.ch.In(made.ID, sid) || b.s.far.Far(sid) != a.s.self {
		t.Fatalf("not B's member: in %v, run at %q", b.s.ch.In(made.ID, sid), b.s.far.Far(sid))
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
