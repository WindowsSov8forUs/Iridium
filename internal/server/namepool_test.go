package server

import (
	"database/sql"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

// onlyNames leaves keep alone free in l's pool, every other built-in name held by a different active session.
func onlyNames(t *testing.T, l *live, keep ...string) {
	t.Helper()
	var pool api.NamePool
	l.want(200, "socket", "GET", "/v1/internal/utils/names", nil, &pool)
	err := l.s.st.Tx(func(tx *sql.Tx) error {
		for i, e := range pool.Entries {
			if !e.Builtin || slices.Contains(keep, e.Name) {
				continue
			}
			id := "pool-" + strconv.Itoa(i)
			if _, err := tx.Exec(`INSERT INTO shown(agent,session,shown,size,quiet_until,at) VALUES ('claude',?,1,0,0,0)`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO agent_names(session,name) VALUES (?,?)`, id, e.Name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// createFault is channel.create of n as as, answered with code: the error's code.
func (l *live) createFault(code int, as string, n api.NewSession) string {
	l.t.Helper()
	var e api.Error
	l.wantSat(code, as, "channel.create", createBody(n), &e)
	return e.Code
}

func TestNamePoolRoutesAndLowWaterAlert(t *testing.T) {
	l := start(t)

	// The built-in names are served via GET /v1/internal/utils/names.
	var pool api.NamePool
	l.want(200, "socket", "GET", "/v1/internal/utils/names", nil, &pool)
	if pool.Total == 0 || pool.Free == 0 || pool.Node == "" || !pool.Entries[0].Builtin {
		t.Fatalf("initial pool: node=%q total=%d free=%d", pool.Node, pool.Total, pool.Free)
	}
	onlyNames(t, l, "Sakura")

	var added api.NamePoolAddResult
	l.want(200, "socket", "POST", "/v1/internal/utils/names", api.NamePoolAdd{Names: []string{"FallbackStar", "Sakura", "bad name"}}, &added)
	if added.Added != 1 || added.Free != 2 || added.Node != pool.Node || !slices.Equal(added.Invalid, []string{"bad name"}) {
		t.Fatalf("add: %+v", added)
	}

	// Creating a channel agent draws a free name; few being left, it is asked to add names, and
	// not to name itself.
	l.s.ch.GiveName = nil
	create := func() string {
		return l.agentOf(l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work)}))
	}
	first := create()
	if got := l.s.ch.Name(first); got != "FallbackStar" && got != "Sakura" {
		t.Fatalf("drawn %q", got)
	}
	led, ok := l.s.st.SessionLedger(first)
	if !ok || !slices.ContainsFunc(led.Notes, func(s string) bool {
		return strings.Contains(s, "--node "+pool.Node) && !strings.Contains(s, "PATCH internal/self")
	}) {
		t.Fatalf("expected low-pool note on session ledger, got: ok=%v notes=%v", ok, led.Notes)
	}

	// Built-in names stay; the added one goes. With none free the new agent gets no name and the
	// notice that it has no name.
	var rm api.NamePoolRemoveResult
	l.want(200, "socket", "DELETE", "/v1/internal/utils/names", api.NamePoolRemove{Names: []string{"FallbackStar", "sakura"}}, &rm)
	if rm.Removed != 1 || !slices.Equal(rm.Builtin, []string{"sakura"}) || rm.Total != pool.Total {
		t.Fatalf("remove: %+v", rm)
	}
	create()
	empty := create()
	if got := l.s.ch.Name(empty); got != "" {
		t.Fatalf("empty pool: %q", got)
	}
	ledEmpty, ok := l.s.st.SessionLedger(empty)
	if !ok || !slices.ContainsFunc(ledEmpty.Notes, func(s string) bool {
		return strings.Contains(s, "no free name") && strings.Contains(s, "--node "+pool.Node) && !strings.Contains(s, "PATCH internal/self")
	}) {
		t.Fatalf("expected empty-pool note on session ledger, got: ok=%v notes=%v", ok, ledEmpty.Notes)
	}
}

// The same nickname can address different agents in different channels.
func TestChannelNicknames(t *testing.T) {
	t.Parallel()
	l := start(t)
	create := func(name string) string {
		return l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Nick: name, Cwd: atHost(l.work)})
	}
	x, y := create("Taro"), create("Mina")
	a, b := l.agentOf(x), l.agentOf(y)
	alice := ident.AgentOf(l.s.self, a)
	bob := ident.AgentOf(l.s.self, b)
	members := func(ch string) string { return "/v1/internal/channels/" + ch + "/members" }
	for _, as := range []string{"web", "agent-in:" + a} {
		for _, name := range []string{"Taro", "", "NewName"} {
			path := "/v1/internal/members/" + url.PathEscape(alice)
			if as != "web" {
				path = "/v1/internal/self"
			}
			var refused api.Error
			l.want(400, as, "PATCH", path, api.ProfilePatch{Name: &name, Persona: new("partial")}, &refused)
			if refused.Code != "bad_request" || !strings.Contains(refused.Message, "nickname") || l.s.st.Profile(store.ChannelProfileKey(a)).Persona != "" {
				t.Fatal(refused)
			}
		}
	}
	bot := l.newBot("TeaBot")
	l.nameIn(x, bot.App.ID)
	l.want(409, "web", "PATCH", members(x)+"/"+alice, api.MemberPatch{Nick: new("teabot")}, nil)
	var ms api.ChannelMembers
	l.want(200, "web", "PATCH", members(x)+"/"+alice, api.MemberPatch{Nick: new("Sakura")}, &ms)
	l.want(200, "agent-in:"+b, "PATCH", members(y)+"/self", api.MemberPatch{Nick: new("Sakura")}, nil)
	var profile api.MemberCard
	l.want(200, "web", "GET", "/v1/internal/members/taro", nil, &profile)
	if profile.Session != a || profile.AgentName != "Taro" || l.s.ch.ShownIn(y, b) != "Sakura" {
		t.Fatal(profile)
	}
	var pool api.NamePool
	l.want(200, "web", "GET", "/v1/internal/utils/names", nil, &pool)
	if !slices.ContainsFunc(pool.Entries, func(e api.NamePoolEntry) bool { return e.Name == "Sakura" && !e.Active }) {
		t.Fatal("channel nickname occupied the node name pool")
	}
	l.want(409, "web", "POST", members(x), api.NewMember{Session: b, Nick: "SAKURA"}, nil)
	l.want(200, "web", "POST", members(x), api.NewMember{Session: b, Nick: "Review"}, nil)
	before, _ := l.s.memberRow(x, bob)
	l.want(409, "agent-in:"+b, "PATCH", members(x)+"/self", api.MemberPatch{Nick: new("taro"), On: &[]api.Trigger{}}, nil)
	after, _ := l.s.memberRow(x, bob)
	if before.Triggers != after.Triggers || after.Nick != "Review" {
		t.Fatal(after)
	}
	l.want(200, "web", "PATCH", members(x)+"/"+alice, api.MemberPatch{Nick: new("")}, nil)
	if l.s.ch.ShownIn(x, a) != "Taro" || l.s.ch.ShownIn(y, b) != "Sakura" {
		t.Fatal("reset leaked across channels")
	}
}

// Attaching a standalone session names it once. A requested nickname belongs
// to that channel, even when it accompanies the first attachment.
func TestFirstChannelName(t *testing.T) {
	t.Parallel()
	l := start(t)
	l.s.ch.GiveName = nil
	id, err := l.s.m.Create(t.Context(), api.NewSession{Agent: api.AgentClaude, Cwd: l.work}, "web")
	if err != nil {
		t.Fatal(err)
	}
	join := func(n string) string {
		ch := l.create(200, "web", api.NewSession{Cwd: atHost(l.work)})
		l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Session: id, Nick: n}, nil)
		return ch
	}
	a := join("FirstAlias")
	base := l.s.ch.Name(id)
	b := join("SecondAlias")
	if base == "" || base == "FirstAlias" || l.s.ch.Name(id) != base || l.s.ch.ShownIn(a, id) != "FirstAlias" || l.s.ch.ShownIn(b, id) != "SecondAlias" {
		t.Fatalf("name after joining: %q", base)
	}
}

func TestLinkedChannelNickname(t *testing.T) {
	t.Parallel()
	host, room := start(t), start(t)
	_, node := pairBoth(t, host, room)
	ch := room.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(room.work), Nick: "Caller"})
	var ms api.ChannelMembers
	path := "/v1/internal/channels/" + ch + "/members"
	room.want(200, "web", "POST", path, api.NewMember{Agent: api.AgentClaude, Node: node, Nick: "Guest"}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.AgentName == "Guest" })
	if i < 0 {
		t.Fatal(ms.Members)
	}
	guest := ms.Members[i]
	room.want(200, "web", "PATCH", path+"/"+url.PathEscape(guest.Member), api.MemberPatch{Nick: new("Review")}, nil)
	room.want(409, "web", "PATCH", path+"/"+ident.AgentOf(room.s.self, room.s.ch.Agents(ch)[0]), api.MemberPatch{Nick: new("guest")}, nil)
	far := "/v1/internal/channels/" + url.PathEscape(room.s.self+"/"+ch) + "/members/self"
	host.want(200, "agent-in:"+guest.Session, "PATCH", far, api.MemberPatch{Nick: new("Remote")}, nil)
	if room.s.ch.ShownIn(ch, guest.Session) != "Remote" || host.s.ch.Name(guest.Session) != "Guest" {
		t.Fatal("nickname missing or changed the remote name")
	}
	host.want(200, "agent-in:"+guest.Session, "PATCH", far, api.MemberPatch{Nick: new("")}, nil)
	if room.s.ch.ShownIn(ch, guest.Session) != "Guest" {
		t.Fatal("clearing did not restore the remote name")
	}
}

// Reusing a picture or a template never claims its name.
func TestIndependentAgentIdentity(t *testing.T) {
	l := start(t)
	l.s.ch.GiveName = nil
	onlyNames(t, l, "Hina", "Sakura")
	var tpl api.Template
	var face api.Appearance
	l.want(200, "web", "POST", "/v1/internal/templates", api.NewTemplate{Name: "Hina", Persona: "review changes"}, &tpl)
	l.want(200, "web", "POST", "/v1/internal/appearances", api.NewAppearance{Name: "Hina", Avatar: "🧁"}, &face)
	var pool api.NamePool
	l.want(200, "web", "GET", "/v1/internal/utils/names", nil, &pool)
	if pool.Free != 2 {
		t.Fatal("cards reserved a name")
	}
	req := api.NewSession{Cwd: atHost(l.work), Agent: api.AgentClaude, Model: "haiku", Template: tpl.ID, Appearance: face.ID, Nick: "Hina"}
	first := l.agentOf(l.create(200, "web", req))
	if got := l.createFault(409, "web", req); got != "nick_taken" {
		t.Fatal(got)
	}
	req.Nick = ""
	second := l.agentOf(l.create(200, "web", req))
	for id, want := range map[string]string{first: "Hina", second: "Sakura"} {
		a := l.s.selfText(id)
		if a.Name != want || a.Role != "Hina" || a.Persona != "review changes" || len(a.Color) != 7 || l.s.st.Profile(store.ChannelProfileKey(id)).FaceAppearance != face.ID {
			t.Fatalf("unexpected card %+v", a)
		}
	}
}

// A partial local grant can preview a linked model without naming the
// local channel. A shared channel can reach both its host and that host's peers.
func TestHandPreviewsAtRuntime(t *testing.T) {
	t.Parallel()
	entry, host, peer := start(t), start(t), start(t)
	node, ch, _ := remoteRoom(t, host, entry)
	target := pairBothNamed(t, peer, host, "Channel", "Peer")
	onlyNames(t, host, "Hina")
	onlyNames(t, peer, "Sakura")
	login := entry.addGuest("picker")
	group, err := entry.s.st.AddWorkspace("local", entry.work)
	if err != nil {
		t.Fatal(err)
	}
	if err := entry.s.setHostAccess(login, store.Access{Guilds: []int64{group}}); err != nil {
		t.Fatal(err)
	}
	preview := func(user, query, want string) api.Color {
		t.Helper()
		var name api.NamePreview
		var color api.ColorPreview
		if status := entry.asLogin(entry.s.webToken, user, "GET", "/v1/internal/name-preview?"+query, nil, &name); status != 200 || name.Name != want {
			t.Fatalf("name at %s: %d %+v", query, status, name)
		}
		if status := entry.asLogin(entry.s.webToken, user, "GET", "/v1/internal/color-preview?"+query, nil, &color); status != 200 || color.Color == "" {
			t.Fatalf("colour at %s: %d %+v", query, status, color)
		}
		return color.Color
	}
	preview(login, "node="+node, "Hina")
	via := node + "/" + ch
	preview(entry.s.meID(), "channel="+url.QueryEscape(via), "Hina")
	color := preview(entry.s.meID(), "channel="+url.QueryEscape(via)+"&node="+target, "Sakura")
	var ms api.ChannelMembers
	entry.want(200, "web", "POST", "/v1/internal/channels/"+url.PathEscape(via)+"/members", api.NewMember{Agent: api.AgentClaude, Node: target, PreviewNick: "sakura", PreviewColor: color}, &ms)
	id := host.agentOf(ch)
	if peer.s.ch.Name(id) != "Sakura" || peer.s.agentColors.Get(id) != color {
		t.Fatalf("preview changed: %s %s", peer.s.ch.Name(id), peer.s.agentColors.Get(id))
	}
}

// A preview is a preference. An explicit name is a claim.
func TestHandPreviewTaken(t *testing.T) {
	t.Parallel()
	l := start(t)
	l.s.ch.GiveName = nil
	onlyNames(t, l, "Hina", "Sakura")
	var name api.NamePreview
	var color api.ColorPreview
	l.want(200, "web", "GET", "/v1/internal/name-preview?exclude=sakura", nil, &name)
	l.want(200, "web", "GET", "/v1/internal/color-preview", nil, &color)
	if name.Name != "Hina" || color.Color == "" {
		t.Fatalf("preview: %+v %+v", name, color)
	}
	l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Nick: name.Name})
	ch := l.create(200, "web", api.NewSession{Cwd: atHost(l.work)})
	path := "/v1/internal/channels/" + ch + "/members"
	card := api.NewMember{Agent: api.AgentClaude, Nick: name.Name, PreviewNick: name.Name, PreviewColor: color.Color}
	var refusal api.Error
	l.want(409, "web", "POST", path, card, &refusal)
	if refusal.Code != "nick_taken" {
		t.Fatal(refusal)
	}
	card.Nick = ""
	var ms api.ChannelMembers
	l.want(200, "web", "POST", path, card, &ms)
	id := l.agentOf(ch)
	m, ok := l.s.memberRow(ch, ident.AgentOf(l.s.self, id))
	if !ok || l.s.ch.Name(id) != "Sakura" || l.s.agentColors.Get(id) != color.Color || !slices.ContainsFunc(m.On(), func(on api.Trigger) bool { return on.Message != nil && slices.Contains(on.Message.From, ms.Me) }) {
		t.Fatalf("redrawn lead: %+v", m)
	}
	card.Nick = "HandNick"
	l.want(200, "web", "POST", path, card, &ms)
	for _, m := range ms.Members {
		if m.Session != "" && m.Session != id {
			if assigned := l.s.agentColors.Get(m.Session); m.Shown != "HandNick" || assigned == color.Color || assigned == "" {
				t.Fatalf("second agent: %+v", m)
			}
			return
		}
	}
	t.Fatal("missing second agent")
}

// A linked login that can start an offered agent needs to avoid names in
// use, including those held by sessions it cannot see.
func TestNamePoolForLinkedAgent(t *testing.T) {
	t.Parallel()
	provider, viewer := start(t), start(t)
	_, node := pairBoth(t, provider, viewer)
	link, ok := provider.s.links.Of(viewer.s.self)
	if !ok {
		t.Fatal("missing Link")
	}
	login := viewer.addGuest("picker")
	if err := viewer.s.setHostAccess(login, store.Access{All: true}); err != nil {
		t.Fatal(err)
	}
	grant := store.Access{Harness: []string{"claude"}}
	if err := provider.s.st.ChangeAccess("link:"+link, viewer.s.personID(login), "", &grant); err != nil {
		t.Fatal(err)
	}
	var tpl api.Template
	provider.want(200, "web", "POST", "/v1/internal/templates", api.NewTemplate{Name: "Reviewer", Persona: "Check the draft"}, &tpl)
	provider.create(200, "web", api.NewSession{Agent: api.AgentCodex, Model: "fake-model", Cwd: atHost(provider.work), Nick: "Hina", Template: tpl.ID})
	var full api.NamePool
	provider.want(200, "web", "GET", "/v1/internal/utils/names", nil, &full)
	j := slices.IndexFunc(full.Entries, func(e api.NamePoolEntry) bool { return e.Name == "Hina" })
	if j < 0 {
		t.Fatal("missing name in full list")
	}
	if e := full.Entries[j]; !e.Active || e.Agent != api.AgentCodex || e.Model != "fake-model" || e.Role != "Reviewer" {
		t.Fatalf("full list missing holder details: %+v", e)
	}
	path := "/v1/internal/utils/names?node=" + url.QueryEscape(node)
	var pool struct {
		Entries []map[string]json.RawMessage `json:"entries"`
	}
	if code := viewer.asLogin(viewer.s.webToken, login, "GET", path, nil, &pool); code != 200 {
		t.Fatalf("offered agent: GET names = %d", code)
	}
	i := slices.IndexFunc(pool.Entries, func(e map[string]json.RawMessage) bool { return string(e["name"]) == `"Hina"` })
	if i < 0 || string(pool.Entries[i]["active"]) != "true" {
		t.Fatal("the private session's name was available")
	}
	for field := range pool.Entries[i] {
		switch field {
		case "name", "builtin", "usedEver", "active":
		default:
			t.Fatalf("unexpected holder details: %s", field)
		}
	}

	// Withdraw the login's Harness: GET names is refused.
	provider.want(200, "socket", "PUT", grantPath("link:"+link, viewer.s.personID(login)), map[string]any{"harness": []string{}}, nil)
	if code := viewer.asLogin(viewer.s.webToken, login, "GET", path, nil, nil); code != 403 {
		t.Fatalf("no harness: GET names = %d, want 403", code)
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

func TestRestoreReusedAgentName(t *testing.T) {
	for _, route := range []string{"session", "channel"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			l := start(t)
			l.s.ch.GiveName = nil
			onlyNames(t, l, "Rin", "Sakura")
			create := func() string {
				return l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Nick: "Rin", Cwd: atHost(l.work)})
			}
			ch := create()
			id := l.agentOf(ch)
			session := "/v1/internal/sessions/" + id
			room := "/v1/internal/channels/" + ch
			member := url.PathEscape(ident.AgentOf(l.s.self, id))
			if route == "channel" {
				l.want(200, "web", "DELETE", room+"/members/"+member+"?archive=1", nil, nil)
			} else {
				l.want(200, "web", "PATCH", session, api.SessionPatch{Archived: new(true)}, nil)
			}
			other := l.agentOf(create())
			if route == "channel" {
				l.want(200, "web", "POST", room+"/archived/"+member, nil, nil)
			} else {
				l.want(200, "web", "PATCH", session, api.SessionPatch{Archived: new(false)}, nil)
				// In Phase 3, session-list restore keeps the agent in archivedOf until brought back.
				l.want(200, "web", "POST", room+"/archived/"+member, nil, nil)
			}
			var ms api.ChannelMembers
			l.want(200, "web", "GET", room+"/members", nil, &ms)
			if !slices.ContainsFunc(ms.Members, func(m api.ChannelMember) bool {
				return m.Session == id && m.AgentName == "Sakura" && m.Shown == "Sakura"
			}) || l.s.ch.Name(other) != "Rin" {
				t.Fatalf("restored roster: %+v, current owner %q", ms.Members, l.s.ch.Name(other))
			}
		})
	}
	// An existing nickname can collide with the original name or with a
	// replacement drawn on the peer. Only the returning member needs an alias.
	for _, tc := range []struct {
		name           string
		remote, redraw bool
	}{
		{"local nickname", false, false},
		{"linked nickname", true, false},
		{"linked redraw", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			room := start(t)
			runtime, node := room, ""
			if tc.remote {
				runtime = start(t)
				_, node = pairBoth(t, runtime, room)
			}
			if tc.redraw {
				onlyNames(t, runtime, "Rin", "Sakura")
			}
			ch := room.create(200, "web", api.NewSession{Agent: api.AgentClaude, Nick: "Keeper", Cwd: atHost(room.work)})
			keeper := room.agentOf(ch)
			path := "/v1/internal/channels/" + ch
			member := func(id string) string { return url.PathEscape(ident.AgentOf(room.s.self, id)) }
			var ms api.ChannelMembers
			room.want(200, "web", "POST", path+"/members", api.NewMember{Agent: api.AgentClaude, Node: node, Nick: "Rin"}, &ms)
			i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.AgentName == "Rin" })
			if i < 0 {
				t.Fatal("missing Rin")
			}
			id := ms.Members[i].Session
			room.want(200, "web", "DELETE", path+"/members/"+member(id)+"?archive=1", nil, nil)
			want := "Rin"
			var other string
			if tc.redraw {
				other = runtime.agentOf(runtime.create(200, "web", api.NewSession{Agent: api.AgentClaude, Nick: "Rin", Cwd: atHost(runtime.work)}))
				want = "Sakura"
			}
			room.want(200, "web", "PATCH", path+"/members/"+member(keeper), api.MemberPatch{Nick: &want}, nil)
			ms = api.ChannelMembers{}
			room.want(200, "web", "POST", path+"/archived/"+member(id), nil, &ms)
			nick := room.s.ch.ShownIn(ch, id)
			if runtime.s.ch.Name(id) != want || room.s.ch.ShownIn(ch, keeper) != want || (other != "" && runtime.s.ch.Name(other) != "Rin") {
				t.Fatalf("name or existing nickname changed: %+v", ms.Members)
			}
			if nick == "" || strings.EqualFold(nick, want) || strings.EqualFold(nick, "Keeper") || !slices.ContainsFunc(ms.Members, func(m api.ChannelMember) bool {
				return m.Session == id && m.AgentName == want && m.Nick == nick && m.Shown == nick
			}) {
				t.Fatalf("missing distinct nickname: %+v", ms.Members)
			}
		})
	}

}

// The hosting node may be out of names when a peer resumes a session.
func TestPeerCloseReleasesNameForReuse(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	a.s.ch.GiveName = nil // use production name_pool auto-assignment on A

	// Leave A's pool a single known name.
	onlyNames(t, a, "SolePeerName")
	a.want(200, "socket", "POST", "/v1/internal/utils/names", api.NamePoolAdd{Names: []string{"SolePeerName"}}, nil)
	var pool api.NamePool

	rm, _ := pairBoth(t, a, b)
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "first"})
	b.waitReply("web", ch, "ok: first")
	own := b.agentOf(ch)

	// Pull first remote agent from A; it draws SolePeerName from A's pool.
	var ms api.ChannelMembers
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session != "" && m.Session != own })
	if i < 0 {
		t.Fatalf("members after first add: %+v", ms.Members)
	}
	far1 := ms.Members[i].Session
	if got := a.s.ch.Name(far1); got != "SolePeerName" {
		t.Fatalf("far1 name on A = %q, want SolePeerName", got)
	}
	a.want(200, "socket", "GET", "/v1/internal/utils/names", nil, &pool)
	if pool.Free != 0 {
		t.Fatalf("pool while far1 active: %+v", pool)
	}

	// Remove far1 from B's last channel: linkPeer.Close must archive far1 on A and release SolePeerName.
	b.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+url.PathEscape(ident.AgentOf(b.s.self, far1)), nil, nil)
	st1, err := a.s.m.State(far1)
	if err != nil || !st1.Archived {
		t.Fatalf("far1 on A after Close: archived=%v err=%v", st1.Archived, err)
	}
	a.want(200, "socket", "GET", "/v1/internal/utils/names", nil, &pool)
	if pool.Free != 1 {
		t.Fatalf("pool after far1 closed: active=%d free=%d", pool.Active, pool.Free)
	}
	b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "solepeername"}, nil)
	resumed, err := rm.Open(t.Context(), sessions.Open{Resume: far1, Login: string(api.AgentClaude), ChannelID: ch})
	if err != nil || resumed != far1 {
		t.Fatalf("resume far1: resumed=%q err=%v", resumed, err)
	}
	st1, err = a.s.m.State(far1)
	if err != nil || st1.Archived {
		t.Fatalf("far1 on A after resume: archived=%v err=%v", st1.Archived, err)
	}
	if got := a.s.ch.Name(far1); got != "" {
		t.Fatalf("expected an unnamed agent when the pool was exhausted, got %q", got)
	}
}

// TestUpgradeArchiveReleasedPeerSessions verifies the one-shot upgrade step for #172 archives
// already-leaked drove-only peer sessions while leaving held or local-channel sessions untouched.
func TestUpgradeArchiveReleasedPeerSessions(t *testing.T) {
	t.Parallel()
	l := start(t)

	// 1. Leaked peer session: droveKey set, no heldKey, no local channel, shown=1, holds a name.
	if _, err := l.s.st.Show(string(api.AgentClaude), "peer-leaked"); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.SetAgentCalled("peer-leaked", "LeakedPoolName"); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.Keep(droveKey("peer-leaked", "peerB"), "1"); err != nil {
		t.Fatal(err)
	}

	// 2. Still-held peer session: droveKey + heldKey set, must stay shown=1.
	if _, err := l.s.st.Show(string(api.AgentClaude), "peer-held"); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.SetAgentCalled("peer-held", "HeldPoolName"); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.Keep(droveKey("peer-held", "peerB"), "1"); err != nil {
		t.Fatal(err)
	}
	if err := l.s.st.Keep(heldKey("peer-held", "peerC"), session.HeldPeer); err != nil {
		t.Fatal(err)
	}

	if err := l.s.upgradeArchiveReleasedPeerSessions(); err != nil {
		t.Fatalf("upgradeArchiveReleasedPeerSessions: %v", err)
	}

	active, err := l.s.st.ActiveNames()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range active {
		names = append(names, a.Name)
	}
	if slices.Contains(names, "LeakedPoolName") {
		t.Fatalf("expected LeakedPoolName to be freed, active=%v", names)
	}
	if !slices.Contains(names, "HeldPoolName") {
		t.Fatalf("expected HeldPoolName to remain active, active=%v", names)
	}
	// Idempotent on second run.
	if err := l.s.upgradeArchiveReleasedPeerSessions(); err != nil {
		t.Fatalf("second upgradeArchiveReleasedPeerSessions: %v", err)
	}
}
