package server

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A message naming its file by another session's reference (its agent's: a picture uploaded
// into it) names it by a link of its own after the upgrade, found under the channel; each step
// is done once.
func TestUpgradeFileRefs(t *testing.T) {
	t.Parallel()
	b := start(t)
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "first"})
	b.waitReply("web", ch, "ok: first")
	agent := b.agentOf(ch)
	f := uploadInto(t, b, agent, "pic.png", []byte("\x89PNG\r\n\x1a\n"))
	if b.s.knownRef(ch, f.Ref) {
		t.Fatal("known under the channel before")
	}
	d, _ := json.Marshal(channel.Data{Files: []api.FileRef{f}})
	seq, _, err := b.s.st.AddChannelMessage(store.ChannelMessage{Channel: ch, Kind: channel.KindUser, Text: "look", Data: string(d)})
	if err != nil {
		t.Fatal(err)
	}
	// As the first start past them: started already, so its marks taken back.
	for _, u := range upgrades {
		_ = b.s.st.Keep(upgradePrefix+u.name, "")
	}
	b.s.upgrade(upgrades)
	m, _, err := b.s.st.ChannelMessage(ch, seq)
	if err != nil {
		t.Fatal(err)
	}
	var got channel.Data
	if json.Unmarshal([]byte(m.Data), &got) != nil || len(got.Files) != 1 || got.Files[0].Ref == f.Ref {
		t.Fatalf("not named anew: %s", m.Data)
	}
	if q, err := b.s.files.Lookup(ch, got.Files[0].Ref); err != nil || !strings.HasSuffix(q, "pic.png") {
		t.Fatalf("lookup: %q %v", q, err)
	}
	for _, u := range upgrades {
		if b.s.st.Kept(upgradePrefix+u.name) == "" {
			t.Fatalf("%s not marked done", u.name)
		}
	}
	// Done: not again, whatever is there now.
	d2, _ := json.Marshal(channel.Data{Files: []api.FileRef{f}})
	seq2, _, _ := b.s.st.AddChannelMessage(store.ChannelMessage{Channel: ch, Kind: channel.KindUser, Text: "again", Data: string(d2)})
	b.s.upgrade(upgrades)
	m2, _, _ := b.s.st.ChannelMessage(ch, seq2)
	if m2.Data != string(d2) {
		t.Fatalf("run again: %s", m2.Data)
	}
}

// An Iridium paired before v0.2.101 has what it shares noted once: its approved logins that are
// no person of its and no seat; one noted already is left as it is.
func TestUpgradeShares(t *testing.T) {
	t.Parallel()
	b := start(t)
	old, _, err := b.s.gate().CreateApp("old", linkAppType)
	if err != nil {
		t.Fatal(err)
	}
	noted, _, err := b.s.gate().CreateApp("noted", linkAppType)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, id := range []string{"claude", "u:1", "local", "seat~1"} {
		if _, err := b.s.st.AddApprovedLogin(old.ID, id, id, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.s.st.AddLogin(old.ID, "codex", "codex", 10, now); err != nil {
		t.Fatal(err)
	}
	b.s.st.AddApprovedLogin(noted.ID, "claude", "claude", now)
	b.s.st.Keep(sharesKey(noted.ID), `["pi"]`)
	b.s.st.Keep(upgradePrefix+"0.2.109-shares", "")
	b.s.upgrade(upgrades)
	if got := b.s.sharesOf(old.ID); len(got) != 1 || got[0] != "claude" {
		t.Fatalf("old: %v", got)
	}
	if got := b.s.sharesOf(noted.ID); len(got) != 1 || got[0] != "pi" {
		t.Fatalf("noted: %v", got)
	}
}

// A usage row from before the rows said where they ran is placed once: where its session is (one
// this Iridium does not host: here).
func TestUpgradeUsageMachine(t *testing.T) {
	t.Parallel()
	s, cfg, _ := setup(t)
	if err := s.st.AddUsage(store.Usage{Terminal: "x", Session: "gone", Agent: "claude", Model: "m", Input: 5}); err != nil {
		t.Fatal(err)
	}
	if err := s.st.AddUsage(store.Usage{Terminal: "x", Session: "far", Machine: "m1", Agent: "claude", Model: "m", Input: 7}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(cfg.StateDir, "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE usage SET machine = NULL WHERE session = 'gone'`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for _, u := range upgrades {
		_ = s.st.Keep(upgradePrefix+u.name, "")
	}
	s.upgrade(upgrades)
	if ids, err := s.st.UsageSessionsUnplaced(); err != nil || len(ids) != 0 {
		t.Fatalf("unplaced: %v %v", ids, err)
	}
	here, err := s.st.UsageBy(0, func(time.Time) string { return "d" }, nil, store.UsageOf{Keep: func(m string) bool { return m == "" }})
	if err != nil || len(here) != 1 || here[0].Input != 5 {
		t.Fatalf("here: %+v %v", here, err)
	}
}

// The use of a session run for another Iridium, counted to "link" before 0.2.111, is that
// Iridium's: the one its session is run for, else the one linked here alone.
func TestUpgradeUsageLink(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	if _, err := s.links.Add(serverlink.Link{ID: "l1", Name: "Bee", URL: "https://bee.example", App: "appB"}); err != nil {
		t.Fatal(err)
	}
	s.st.Keep(oldDrivenPrefix+"run", "appX/run")
	for _, u := range []store.Usage{
		{Terminal: oldLinkUsage, Session: "run", Agent: "claude", Model: "m", Input: 1},
		{Terminal: oldLinkUsage, Session: "done", Agent: "claude", Model: "m", Input: 2},
		{Terminal: "kumo", Session: "own", Agent: "claude", Model: "m", Input: 4},
	} {
		if err := s.st.AddUsage(u); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range upgrades {
		_ = s.st.Keep(upgradePrefix+u.name, "")
	}
	s.upgrade(upgrades)
	got, err := s.st.UsageBy(0, func(time.Time) string { return "d" }, nil, store.UsageOf{})
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]int64{}
	for _, r := range got {
		if r.Via != "" {
			t.Fatalf("by an app: %+v", r)
		}
		by[r.Terminal] += r.Input
	}
	if by["appX"] != 1 || by["appB"] != 2 || by["kumo"] != 4 || by[oldLinkUsage] != 0 {
		t.Fatalf("counted to: %v", by)
	}
}

// The nicks Iridium gave before 0.2.111 (a harness's name or a role's with hex digits of the
// session's own id) are taken back; one chosen stays; one of a session another Iridium runs is
// that Iridium's, taken back here (kumo, 2026-12-06).
func TestUpgradeNicks(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	nicks := map[string]string{
		"b134e2f0-aaaa":    "Claude-b134",
		"session-c54bdf12": "DeepSeek-c54b",
		"d04a1234":         "Neon-d04a",
		"e4446f91-bd02":    "克劳德大小姐-e444",
		"e5556f91-bd02":    "克劳德大小姐-e5556", // more digits of its own, its name taken then
		"f0f0f0f0":         "Fable-fd54",   // digits not of its own id: chosen
		"a1a1a1a1":         "Rin",
		"b2b2b2b2":         "claude2",
		"c3c3c3c3":         "Mio", // run by another Iridium
	}
	for id, nick := range nicks {
		if err := s.st.KeepOldNick(id, nick); err != nil {
			t.Fatal(err)
		}
	}
	s.st.Keep(farPrefix+"c3c3c3c3", `{"app":"appB","login":"claude"}`)
	for _, name := range []string{"0.2.111-nicks", "0.2.113-names"} {
		_ = s.st.Keep(upgradePrefix+name, "")
	}
	s.ch.Far = nil // the store's own, as the step sees it
	s.upgrade(upgrades)
	s.upgrade(gatedUpgrades)
	// And then made names (0.2.113-names).
	got, err := s.st.AgentNames()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"f0f0f0f0": "Fable-fd54", "a1a1a1a1": "Rin", "b2b2b2b2": "claude2"}
	if len(got) != len(want) {
		t.Fatalf("names: %v", got)
	}
	for id, n := range want {
		if got[id] != n {
			t.Errorf("%s: %q, want %q", id, got[id], n)
		}
	}
	if s.ch.Name("a1a1a1a1") != "Rin" || s.ch.Name("b134e2f0-aaaa") != "" {
		t.Errorf("as the channels read them: %q %q", s.ch.Name("a1a1a1a1"), s.ch.Name("b134e2f0-aaaa"))
	}
}

// 0.2.114: another Iridium's logins not a kind of agent go, and leave the channels with the rows
// of apps removed before.
func TestUpgradeLinkLogins(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	info, _, err := s.gate().CreateApp("east", linkAppType)
	if err != nil {
		t.Fatal(err)
	}
	bot, _, err := s.gate().CreateApp("koishi", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range [][2]string{{info.ID, "claude"}, {info.ID, "Fable"}, {info.ID, "Claude"}, {bot.ID, "Fable"}} {
		if _, err := s.st.AddApprovedLogin(l[0], l[1], l[1], time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ch.Create(store.Channel{ID: "x"}); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{info.ID + "/claude", info.ID + "/Fable", info.ID + "/Claude", bot.ID + "/Fable", bot.ID + "/*", "gonegonegone/pi", "gonegonegone/*"} {
		if err := s.st.PutChannelMember(store.ChannelMember{Channel: "x", Member: m}); err != nil {
			t.Fatal(err)
		}
	}
	s.ch.Reread()
	_ = s.st.Keep(upgradePrefix+"0.2.114-link-logins", "")
	s.upgrade(gatedUpgrades)
	ms, _ := s.st.ChannelMembers("x")
	var left []string
	for _, m := range ms {
		left = append(left, m.Member)
	}
	if want := []string{info.ID + "/claude", bot.ID + "/Fable", bot.ID + "/*"}; !slices.Equal(left, want) {
		t.Errorf("members %v, want %v", left, want)
	}
	for _, l := range [][3]string{{info.ID, "claude", "y"}, {info.ID, "Fable", ""}, {info.ID, "Claude", ""}, {bot.ID, "Fable", "y"}} {
		if _, there, _ := s.st.Login(l[0], l[1]); there != (l[2] == "y") {
			t.Errorf("login %s/%s there: %v", l[0], l[1], there)
		}
	}
}

// 0.2.120: a channel made at the page woke its first agent by all of ir_web's logins
// ("ir_web/*"), which 唤醒 has no row for and named as the app (Ir-Web); the step makes each such
// sender everyone's ("*"), the rest as it was. A channel made now is woken by its maker's words:
// a login's its own, no one's (the host's ir, logged in nowhere) everyone's.
func TestUpgradeWakeWeb(t *testing.T) {
	t.Parallel()
	b := start(t)
	ch := b.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work)})
	agent := ident.AgentOf(b.s.self, b.agentOf(ch))
	on := func() string {
		var ms api.ChannelMembers
		b.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
		for _, m := range ms.Members {
			if m.Member == agent {
				return channel.EncodeTriggers(m.On)
			}
		}
		t.Fatalf("no %s in %+v", agent, ms)
		return ""
	}
	if got := on(); !strings.HasPrefix(got, `[{"message":{"from":["`+b.s.self+`/`) || strings.Contains(got, "/*") {
		t.Fatalf("made by the host's ir, logged in: %s", got)
	}
	for c, want := range map[caller]string{
		{Identity: gate.HostIdentity}:              "*",
		{Identity: b.s.identity(b.s.self, "", "")}: "*",
		{Identity: b.s.webWho("kumo", "")}:         b.s.personID("kumo"),
		{Identity: b.s.identity("bot", "", "")}:    b.s.appMember("bot"),
		{Identity: b.s.identity("bot", "u1", "")}:  b.s.loginID("bot", "u1"),
	} {
		if got := b.s.makerOn(c); len(got) != 1 || got[0].Message == nil || !slices.Equal(got[0].Message.From, []string{want}) {
			t.Errorf("made by %+v: %s, want %s", c.Identity, channel.EncodeTriggers(got), want)
		}
	}
	web := "ir_web/*" // as it was before 0.2.126
	old := channel.EncodeTriggers([]api.Trigger{
		{Message: &api.MessageTrigger{From: []string{web}}},
		{Message: &api.MessageTrigger{From: []string{"*", web, "agent:*"}, Words: []string{"hi"}}},
		{Cron: "0 9 * * *"},
	})
	if err := b.s.st.PutChannelMember(store.ChannelMember{Channel: ch, Member: agent, Triggers: old}); err != nil {
		t.Fatal(err)
	}
	b.s.ch.Reread()
	_ = b.s.st.Keep(upgradePrefix+"0.2.120-wake-web", "") // done as it was set up: again
	b.s.upgrade(upgrades)
	want := channel.EncodeTriggers([]api.Trigger{
		{Message: &api.MessageTrigger{From: []string{"*"}}},
		{Message: &api.MessageTrigger{From: []string{"*", "agent:*"}, Words: []string{"hi"}}},
		{Cron: "0 9 * * *"},
	})
	if got := on(); got != want {
		t.Fatalf("after the upgrade: %s, want %s", got, want)
	}
}

// 0.2.121-no-manual-ask: a channel's message of an ask for manual approval is dropped, by its
// request or by what it asked; another ask's stays.
func TestUpgradeNoManualAsk(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	if err := s.ch.Create(store.Channel{ID: "x"}); err != nil {
		t.Fatal(err)
	}
	add := func(ref string, asked *channel.Asked) int64 {
		d, _ := json.Marshal(channel.Data{Asked: asked})
		seq, _, err := s.st.AddChannelMessage(store.ChannelMessage{Channel: "x", Kind: channel.KindAsk, Text: "ask", Ref: ref, Data: string(d)})
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	byRequest := add("ask:s1:manual-1", nil)
	byKind := add("ask:s1:r2", &channel.Asked{Kind: "manual", Summary: "npx"})
	step := add("ask:s1:r3", &channel.Asked{Kind: "permission", Tool: "Bash"})
	_ = s.st.Keep(upgradePrefix+"0.2.121-no-manual-ask", "")
	s.upgrade(upgrades)
	for _, seq := range []int64{byRequest, byKind} {
		if m, ok, _ := s.st.ChannelMessage("x", seq); !ok || !m.Gone {
			t.Errorf("#%d stays: %+v", seq, m)
		}
	}
	if m, ok, _ := s.st.ChannelMessage("x", step); !ok || m.Gone {
		t.Errorf("a step's ask dropped: %+v", m)
	}
}

// 0.2.121-link-offers: a link's offers kept before 0.2.114 (a role's, a login named apart) are
// made over once and kept so; read as they are otherwise.
func TestUpgradeLinkOffers(t *testing.T) {
	t.Parallel()
	s, cfg, _ := setup(t)
	path := filepath.Join(cfg.StatePath(), serverlink.FileName)
	kept := `{"links": [{"id": "l1", "url": "http://127.0.0.1:1", "offered": [{"login": "fish", "role": "r1"}, {"login": "Fable", "agent": "claude", "cwd": "/x"}, {"login": "claude", "agent": "claude"}]}]}`
	if err := os.WriteFile(path, []byte(kept), 0o600); err != nil {
		t.Fatal(err)
	}
	s.openLinks()
	if got := s.links.List(); len(got) != 1 || len(got[0].Offered) != 3 {
		t.Fatalf("read as kept: %+v", got)
	}
	_ = s.st.Keep(upgradePrefix+"0.2.121-link-offers", "")
	s.upgrade(upgrades)
	if s.st.Kept(upgradePrefix+"0.2.121-link-offers") == "" {
		t.Fatal("not marked done")
	}
	if got := s.links.List(); len(got) != 1 || len(got[0].Offered) != 1 || got[0].Offered[0].Login != "claude" || got[0].Offered[0].Cwd != "/x" {
		t.Fatalf("after: %+v", got)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "Fable") || strings.Contains(string(b), "fish") {
		t.Errorf("not kept so: %s", b)
	}
	// Done: not again, whatever is kept now.
	if err := os.WriteFile(path, []byte(kept), 0o600); err != nil {
		t.Fatal(err)
	}
	s.openLinks()
	s.upgrade(upgrades)
	if got := s.links.List(); len(got[0].Offered) != 3 {
		t.Errorf("run again: %+v", got)
	}
}

// Before 0.2.121 a group was made of each folder at another computer a session was in; one is
// made there by hand alone now (kumo, 2026-12-08). A group there holding a channel a person
// opened, not archived, is kept; one holding only an archived one, or one no person opened, or
// nothing, goes, its rows to none (as discovery's: a group made there later takes them). Groups
// here stay.
func TestUpgradeComputerGroups(t *testing.T) {
	t.Parallel()
	b := start(t)
	st := b.s.st
	group := func(path string) int64 {
		id, err := st.CreateWorkspace(filepath.Base(path), path)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	kept, archived, agents, empty, here := group("pc:/w/kept"), group("pc:/w/archived"), group("pc:/w/agents"), group("pc:C:/w/empty"), group(b.work)
	channel := func(id, cwd string, ws int64, opened, hidden bool) {
		if err := b.s.ch.Create(store.Channel{ID: id, Cwd: cwd, Machine: "pc"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Show("", id); err != nil {
			t.Fatal(err)
		}
		if err := st.Assign(id, ws, false); err != nil {
			t.Fatal(err)
		}
		if opened {
			if err := st.SetOpener(id, "ir_web"); err != nil {
				t.Fatal(err)
			}
		}
		if hidden {
			if err := st.Hide("", id, 0, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	channel(session.NewChannelID(), "/w/kept", kept, true, false)
	channel(session.NewChannelID(), "/w/kept", kept, false, false)
	old := session.NewChannelID()
	channel(old, "/w/archived", archived, true, true)
	byAgent := session.NewChannelID()
	channel(byAgent, "/w/agents", agents, false, false)

	_ = st.Keep(upgradePrefix+"0.2.121-computer-groups", "")
	b.s.upgrade(gatedUpgrades)
	for id, want := range map[int64]bool{kept: true, archived: false, agents: false, empty: false, here: true} {
		if _, err := st.Workspace(id); (err == nil) != want {
			t.Errorf("group %d: %v, want kept %v", id, err, want)
		}
	}
	for _, id := range []string{old, byAgent} {
		if o := st.Overlay(id); o.Workspace != 0 || o.Manual {
			t.Errorf("%s: %+v, want in none as discovery's", id, o)
		}
	}
}

// 0.2.121-secret-scope: a secret kept with scope "owner" (before 2026-11-27) is everyone's, kept
// so; one of some folder groups stays theirs.
func TestUpgradeSecretScope(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	if err := s.st.PutSecret(store.Secret{Name: "OLD", Scope: "owner", By: "x"}, "v1"); err != nil {
		t.Fatal(err)
	}
	if err := s.st.PutSecret(store.Secret{Name: "SOME", Scope: string(api.ScopeWorkspaces), Workspaces: []int64{1}, By: "x"}, "v2"); err != nil {
		t.Fatal(err)
	}
	_ = s.st.Keep(upgradePrefix+"0.2.121-secret-scope", "")
	s.upgrade(upgrades)
	for name, want := range map[string]api.SecretScope{"OLD": api.ScopeAll, "SOME": api.ScopeWorkspaces} {
		if sec, err := s.st.Secret(name); err != nil || api.SecretScope(sec.Scope) != want {
			t.Errorf("%s: %+v %v, want %s", name, sec, err, want)
		}
	}
}

// A session another Iridium runs, kept under a role's name from before, is asked for by its
// agent's kind; one kept by its kind stays.
func TestUpgradeFarLoginKind(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	keep := func(k, v string) {
		t.Helper()
		if err := s.st.Keep(k, v); err != nil {
			t.Fatal(err)
		}
	}
	keep(farPrefix+"far-1", `{"app":"other","login":"Neon","pending":true}`)
	keep(farStatePrefix+"far-1", `{"id":"far-1","agent":"agy"}`)
	keep(farPrefix+"far-2", `{"app":"other","login":"claude","kind":"claude"}`)
	keep(farStatePrefix+"far-2", `{"id":"far-2","agent":"claude"}`)
	keep(upgradePrefix+"0.2.124-far-login-kind", "")
	s.upgrade(upgrades)
	for id, want := range map[string]farRow{
		"far-1": {App: "other", Login: "agy", Kind: api.AgentAgy, Pending: true},
		"far-2": {App: "other", Login: "claude", Kind: api.AgentClaude},
	} {
		var r farRow
		if err := json.Unmarshal([]byte(s.st.Kept(farPrefix+id)), &r); err != nil || r != want {
			t.Errorf("%s: %+v %v", id, r, err)
		}
	}
}

// 0.2.123-far-cards: what was kept here of a session another Iridium runs (its card, its face)
// is deleted; a session of this one's keeps its own.
func TestUpgradeFarCards(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	if err := s.st.Keep(farPrefix+"far-1", `{"app":"other"}`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"far-1", "own-1"} {
		key := store.ChannelProfileKey(id)
		if err := s.st.SetProfile(key, store.Profile{Persona: "quiet", Avatar: "🌸"}); err != nil {
			t.Fatal(err)
		}
		if err := s.st.PutAvatar(key, []byte("img"), "v1"); err != nil {
			t.Fatal(err)
		}
	}
	if f, _ := s.st.Faces(); f.Glyphs[store.ChannelProfileKey("far-1")] == "" {
		t.Fatalf("faces before: %+v", f)
	}
	_ = s.st.Keep(upgradePrefix+"0.2.123-far-cards", "")
	s.upgrade(upgrades)
	left := func(id string) int {
		key := store.ChannelProfileKey(id)
		n := 0
		if s.st.Profile(key) != (store.Profile{}) {
			n++
		}
		if _, _, ok, _ := s.st.Avatar(key); ok {
			n++
		}
		if f, _ := s.st.Faces(); f.Glyphs[key] != "" {
			n++
		}
		return n
	}
	if n := left("own-1"); n != 3 {
		t.Errorf("own-1: %d of 3 kept", n)
	}
	if n := left("far-1"); n != 0 {
		t.Errorf("far-1: %d of 4 left", n)
	}
}

// 0.2.121-script-makers: a script made or changed by "iridium" (Iridium's own id before 0.2.115)
// is by "system"; a person's stays.
func TestUpgradeScriptMakers(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	old := `{"member":"iridium","name":"Iridium","at":1}`
	person := `{"member":"ir_web/kumo","name":"kumo","at":2}`
	if err := s.st.AddScript(store.Script{Channel: "ch-1", Name: "greet", Run: "echo", Triggers: "[]", Enabled: true, Made: old, Changed: person, CreatedAt: 1, ChangedAt: 2}); err != nil {
		t.Fatal(err)
	}
	_ = s.st.Keep(upgradePrefix+"0.2.121-script-makers", "")
	s.upgrade(upgrades)
	x, ok, err := s.st.Script("ch-1", "greet")
	if err != nil || !ok {
		t.Fatalf("script: %v %v", ok, err)
	}
	var made, changed api.ScriptBy
	if json.Unmarshal([]byte(x.Made), &made) != nil || made.Member != api.SystemID || made.Name != "Iridium" {
		t.Errorf("made: %s", x.Made)
	}
	if json.Unmarshal([]byte(x.Changed), &changed) != nil || changed.Member != "ir_web/kumo" {
		t.Errorf("changed: %s", x.Changed)
	}
}

// Places named in words the old way (ir:folder/host:…, ir:folder/<node>:…) are written
// <computer>@<node> after the upgrade; a computer's and a path here are as they were.
func TestUpgradeAtPlaces(t *testing.T) {
	t.Parallel()
	b := start(t)
	if _, _, err := b.s.gate().CreateApp("otae", linkAppType); err != nil {
		t.Fatal(err)
	}
	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work)})
	old := "[ir](ir:folder/host:~/ir) [x](ir:folder/主机:/x) [o](ir:folder/otae:/srv) [m](ir:folder/mac:/Users/k) [p](ir:folder//home/k) [s](<ir:folder/host:/a b>) " +
		"[a](ir:folder/@:/y) [b](ir:folder/@otae:/z) [c](ir:folder/mac@otae:/w) [d](ir:folder/C:/win) host:/plain"
	own := b.s.ownName()
	want := "[ir](ir:folder/host@" + own + ":~/ir) [x](ir:folder/host@" + own + ":/x) [o](ir:folder/host@otae:/srv) [m](ir:folder/mac@" + own + ":/Users/k) [p](ir:folder/host@" + own + ":/home/k) [s](<ir:folder/host@" + own + ":/a b>) " +
		"[a](ir:folder/host@" + own + ":/y) [b](ir:folder/host@otae:/z) [c](ir:folder/mac@otae:/w) [d](ir:folder/host@" + own + ":C:/win) host:/plain"
	seq, _, err := b.s.st.AddChannelMessage(store.ChannelMessage{Channel: ch, Kind: channel.KindUser, Text: old})
	if err != nil {
		t.Fatal(err)
	}
	_ = b.s.st.Keep(upgradePrefix+"0.2.123-at-places", "")
	b.s.upgrade(gatedUpgrades)
	if m, _, err := b.s.st.ChannelMessage(ch, seq); err != nil || m.Text != want {
		t.Fatalf("got %q %v\nwant %q", m.Text, err, want)
	}
	wantIr := "[ir](ir:folder//@ir/host@" + own + "/~/ir) [x](ir:folder//@ir/host@" + own + "/x) [o](ir:folder//@ir/host@otae/srv) [m](ir:folder//@ir/mac@" + own + "/Users/k) [p](ir:folder//@ir/host@" + own + "/home/k) [s](<ir:folder//@ir/host@" + own + "/a b>) " +
		"[a](ir:folder//@ir/host@" + own + "/y) [b](ir:folder//@ir/host@otae/z) [c](ir:folder//@ir/mac@otae/w) [d](ir:folder//@ir/host@" + own + "/C/win) host:/plain"
	_ = b.s.st.Keep(upgradePrefix+"0.3.0-ir-places", "")
	b.s.upgrade(gatedUpgrades)
	if m, _, err := b.s.st.ChannelMessage(ch, seq); err != nil || m.Text != wantIr {
		t.Fatalf("0.3.0-ir-places got %q %v\nwant %q", m.Text, err, wantIr)
	}
}

// A computer paired before its type was kept (its hello alone marks it) is given the type
// computer, to be named among the computers; an app that is none, and a node, are left.
func TestUpgradeComputerType(t *testing.T) {
	t.Parallel()
	b := start(t)
	g := b.s.gate()
	old, _, err := g.CreateApp("oldpc", "")
	if err != nil {
		t.Fatal(err)
	}
	bot, _, err := g.CreateApp("bot", "")
	if err != nil {
		t.Fatal(err)
	}
	node, _, err := g.CreateApp("east", linkAppType)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{old.ID, node.ID} {
		if err := b.s.st.SetMachine(id, []byte(`{"os":"linux"}`)); err != nil {
			t.Fatal(err)
		}
	}
	_ = b.s.st.Keep(upgradePrefix+"0.2.123-computer-type", "")
	b.s.upgrade(gatedUpgrades)
	for id, want := range map[string]string{old.ID: api.TypeComputer, bot.ID: "", node.ID: linkAppType} {
		if info, _ := g.Endpoint(id); info.Type != want {
			t.Errorf("%s: type %q, want %q", info.Name, info.Type, want)
		}
	}
	if _, err := g.CheckName("oldpc", api.TypeComputer); err != gate.ErrNameTaken {
		t.Fatalf("a computer by its name: %v", err)
	}
}

// Legacy single-owner driven:<id>, secondary joined:<whose>/<id>, and single-owner drove:<id> keys
// migrate losslessly into multi-node held:<whose>/<id> and drove:<whose>/<id> keys, removing the
// old keys and remaining idempotent on repeat runs.
func TestUpgradeHeldSessions(t *testing.T) {
	t.Parallel()
	b := start(t)
	st := b.s.st
	for k, v := range map[string]string{
		oldDrivenPrefix + "s1":       "nodeB/s1",
		oldJoinedPrefix + "nodeC/s1": "1",
		oldDrivenPrefix + "s2":       "nodeB/oldB2",
		oldJoinedPrefix + "nodeD/s3": "1",
		oldDrovePrefix + "s4":        "nodeB",
	} {
		if err := st.Keep(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Keep(upgradePrefix+"0.3.0-held-sessions", ""); err != nil {
		t.Fatal(err)
	}
	b.s.upgrade(gatedUpgrades)

	for k, want := range map[string]string{
		heldKey("s1", "nodeB"):  "peer",
		heldKey("s1", "nodeC"):  "peer",
		heldKey("s2", "nodeB"):  "peer",
		heldKey("s3", "nodeD"):  "own",
		droveKey("s4", "nodeB"): "1",
	} {
		if got := st.Kept(k); got != want {
			t.Errorf("Kept(%q) = %q, want %q", k, got, want)
		}
	}
	for _, prefix := range []string{oldDrivenPrefix, oldJoinedPrefix} {
		if left, err := st.KeptUnder(prefix); err != nil || len(left) != 0 {
			t.Errorf("leftover %q: %v (err=%v)", prefix, left, err)
		}
	}
	if got := st.Kept(oldDrovePrefix + "s4"); got != "" {
		t.Errorf("legacy drove:s4 still kept: %q", got)
	}
	if got, peer := b.s.holdersOf("s1"); !peer || !slices.Equal(got, []string{"nodeB", "nodeC"}) {
		t.Errorf("holdersOf(s1) = %v, want [nodeB nodeC]", got)
	}
	// Idempotent second run changes nothing.
	if err := b.s.upgradeHeldSessions(); err != nil {
		t.Fatalf("second upgradeHeldSessions: %v", err)
	}
	if got := st.Kept(droveKey("s4", "nodeB")); got != "1" {
		t.Errorf("droveKey after second run = %q, want 1", got)
	}
	// Releasing the original driven nodeB keeps s1 peer-started while nodeC still holds it.
	if err := st.ForgetKept(heldKey("s1", "nodeB")); err != nil {
		t.Fatal(err)
	}
	if got, peer := b.s.holdersOf("s1"); !peer || !slices.Equal(got, []string{"nodeC"}) {
		t.Errorf("holdersOf(s1) after nodeB release = %v (forPeer=%v), want [nodeC] (forPeer=true)", got, peer)
	}
}

// 0.3.0-drop-memories drops the retired memories table and all historical rows once.
func TestUpgradeDropMemories(t *testing.T) {
	t.Parallel()
	s, cfg, _ := setup(t)
	db, err := sql.Open("sqlite", "file:"+filepath.Join(cfg.StateDir, "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS memories (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			owner TEXT NOT NULL,
			text TEXT NOT NULL,
			session TEXT NOT NULL DEFAULT '',
			channel TEXT NOT NULL DEFAULT '',
			seq INTEGER NOT NULL DEFAULT 0,
			at INTEGER NOT NULL
		)`,
		`INSERT INTO memories (owner, text, session, channel, seq, at) VALUES ('c:s1', 'old note', 's1', 'ch1', 1, 100), ('r:r1', 'role note', 's1', '', 0, 101)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.st.Keep(upgradePrefix+"0.3.0-drop-memories", ""); err != nil {
		t.Fatal(err)
	}
	s.upgrade(gatedUpgrades)
	if s.st.Kept(upgradePrefix+"0.3.0-drop-memories") == "" {
		t.Fatal("0.3.0-drop-memories did not complete")
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'memories'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("memories table still present: count=%d err=%v", n, err)
	}
}


// 0.3.0-drop-link-master migrates any legacy non-empty Master in links.json into
// access(machine="link:"+id, who=master, bash=1) and strips Master fields from links.json.
func TestUpgradeDropLinkMaster(t *testing.T) {
	t.Parallel()
	s, cfg, _ := setup(t)
	linksPath := filepath.Join(cfg.StateDir, "links.json")
	raw := `{"links":[
  {"id":"lnk1","on":true,"name":"Beta","url":"https://beta.example.com","token":"tok1","app":"peer111111111111","master":"peer111111111111/alice","masterName":"Alice","offered":[]},
  {"id":"lnk2","on":true,"name":"Gamma","url":"https://gamma.example.com","token":"tok2","app":"peer222222222222","offered":[]}
]}`
	if err := os.WriteFile(linksPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	s.links.Restart()
	if err := s.st.Keep(upgradePrefix+"0.3.0-drop-link-master", ""); err != nil {
		t.Fatal(err)
	}
	s.upgrade(gatedUpgrades)
	if s.st.Kept(upgradePrefix+"0.3.0-drop-link-master") == "" {
		t.Fatal("0.3.0-drop-link-master did not complete")
	}
	got, err := s.st.AccessList("link:lnk1")
	if err != nil || !got.Users["peer111111111111/alice"].Bash || got.Users["peer111111111111/alice"].Admin {
		t.Fatalf("lnk1 migrated access = %+v (err=%v)", got, err)
	}
	got2, err := s.st.AccessList("link:lnk2")
	if err != nil || len(got2.Users) != 0 {
		t.Fatalf("lnk2 unexpected access = %+v (err=%v)", got2, err)
	}
	after, err := os.ReadFile(linksPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), `"master"`) || strings.Contains(string(after), `"masterName"`) {
		t.Fatalf("links.json still contains legacy master fields: %s", after)
	}
	// Second run is idempotent.
	if err := s.upgradeDropLinkMaster(); err != nil {
		t.Fatalf("second upgradeDropLinkMaster: %v", err)
	}
}

// 0.3.0-host-master assigns the earliest registered non-guest admin login as host Master when none
// is set yet, leaving an existing Master untouched.
func TestUpgradeHostMaster(t *testing.T) {
	t.Parallel()
	b := start(t)
	for _, e := range b.s.gate().Access().Endpoints {
		if e.Kind == gate.KindPanel {
			if err := b.s.st.ChangeAccess(store.Host, b.s.personID(e.ID), "", &store.Access{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	_ = b.addGuest("guest-first")
	first := b.addPanel("alice")
	second := b.addPanel("bob")
	if got, err := b.s.st.AccessList(store.Host); err != nil || got.Master != "" {
		t.Fatalf("initial host access = %+v (err=%v)", got, err)
	}
	if err := b.s.st.Keep(upgradePrefix+"0.3.0-host-master", ""); err != nil {
		t.Fatal(err)
	}
	b.s.upgrade(gatedUpgrades)
	if b.s.st.Kept(upgradePrefix+"0.3.0-host-master") == "" {
		t.Fatal("0.3.0-host-master did not complete")
	}
	got, err := b.s.st.AccessList(store.Host)
	want := b.s.personID(first)
	if err != nil || got.Master != want {
		t.Fatalf("upgraded host Master = %q, want %q (err=%v)", got.Master, want, err)
	}
	other := b.s.personID(second)
	if err := b.s.st.SetHostMaster(other); err != nil {
		t.Fatal(err)
	}
	if err := b.s.upgradeHostMaster(); err != nil {
		t.Fatalf("second upgradeHostMaster: %v", err)
	}
	if got, err := b.s.st.AccessList(store.Host); err != nil || got.Master != other {
		t.Fatalf("existing host Master overwritten: %q, want %q (err=%v)", got.Master, other, err)
	}
}

// 0.3.0-personal-computers deletes unowned or orphaned personal computers and strips any legacy
// shared access rows on owned personal computers, leaving non-computer apps and links untouched.
func TestUpgradePersonalComputers(t *testing.T) {
	t.Parallel()
	b := start(t)
	g := b.s.gate()

	alice := b.addPanel("alice")
	bob := b.addPanel("bob")

	// (a) Unowned computer -> deleted.
	unowned, _, err := g.CreateApp("unowned-pc", api.TypeComputer)
	if err != nil {
		t.Fatal(err)
	}
	// (b) Computer whose owner login was later deleted -> deleted on upgrade.
	charlie := b.addPanel("charlie")
	orphaned, _, err := g.CreateApp("orphan-pc", api.TypeComputer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.SetOwner(orphaned.ID, charlie); err != nil {
		t.Fatal(err)
	}
	if err := g.Revoke(charlie); err != nil {
		t.Fatal(err)
	}
	// (c) Owned computer with valid owner + legacy shared access row -> kept, shares cleared.
	owned, _, err := g.CreateApp("alice-mac", api.TypeComputer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.SetOwner(owned.ID, alice); err != nil {
		t.Fatal(err)
	}
	if err := b.s.st.ChangeAccess(owned.ID, b.s.personID(bob), b.s.personID(alice), &store.Access{Bash: true}); err != nil {
		t.Fatal(err)
	}
	// (d) Non-computer bot and Link apps -> untouched.
	bot, _, err := g.CreateApp("my-bot", "")
	if err != nil {
		t.Fatal(err)
	}
	peer, _, err := g.CreateApp("east", linkAppType)
	if err != nil {
		t.Fatal(err)
	}

	if err := b.s.st.Keep(upgradePrefix+"0.3.0-personal-computers", ""); err != nil {
		t.Fatal(err)
	}
	b.s.upgrade(gatedUpgrades)
	if b.s.st.Kept(upgradePrefix+"0.3.0-personal-computers") == "" {
		t.Fatal("0.3.0-personal-computers did not complete")
	}

	if _, ok := g.Endpoint(unowned.ID); ok {
		t.Errorf("unowned computer %s still exists", unowned.ID)
	}
	if _, ok := g.Endpoint(orphaned.ID); ok {
		t.Errorf("orphaned computer %s still exists", orphaned.ID)
	}
	if info, ok := g.Endpoint(owned.ID); !ok || info.Owner != alice {
		t.Errorf("owned computer = %+v (ok=%v), want owner %q", info, ok, alice)
	}
	if list, err := b.s.st.AccessList(owned.ID); err != nil || len(list.Users) != 0 {
		t.Errorf("owned computer shared access not cleared: %+v (err=%v)", list, err)
	}
	if _, ok := g.Endpoint(bot.ID); !ok {
		t.Errorf("bot app %s was deleted", bot.ID)
	}
	if _, ok := g.Endpoint(peer.ID); !ok {
		t.Errorf("link app %s was deleted", peer.ID)
	}

	// Idempotent second run.
	if err := b.s.upgradePersonalComputers(); err != nil {
		t.Fatalf("second upgradePersonalComputers: %v", err)
	}
	if info, ok := g.Endpoint(owned.ID); !ok || info.Owner != alice {
		t.Errorf("owned computer after second run = %+v (ok=%v)", info, ok)
	}
}

// 0.3.0-unbind-computer-groups turns legacy computer-bound folder groups into
// ordinary unbound groups (keeping name, avatar, and channels) while clearing
// remote computer attributes on those groups and their channels.
func TestUpgradeUnbindComputerGroups(t *testing.T) {
	t.Parallel()
	b := startWith(t, withStartedDiscover(t))
	st := b.s.st

	remoteG, err := st.CreateWorkspace("nicokara-atlas", "mac123:/Users/kumo/nicokara-atlas")
	if err != nil {
		t.Fatal(err)
	}
	localDir := filepath.Join(b.work, "local-proj")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	localG, err := st.CreateWorkspace("local-proj", localDir)
	if err != nil {
		t.Fatal(err)
	}
	// Put a custom avatar on the computer-bound group to verify it survives.
	if err := st.PutAvatar(store.GuildAvatarKey(remoteG), []byte("png"), "v1"); err != nil {
		t.Fatal(err)
	}
	// Remote channel inside the computer-bound group.
	chRemote := session.NewChannelID()
	if err := b.s.ch.Create(store.Channel{ID: chRemote, Name: "chat-1", Cwd: "/Users/kumo/nicokara-atlas", Machine: "mac123"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Show("", chRemote); err != nil {
		t.Fatal(err)
	}
	if err := st.Assign(chRemote, remoteG, true); err != nil {
		t.Fatal(err)
	}
	// Local channel already inside the computer-bound group keeps its local cwd.
	chLocalInRemote := session.NewChannelID()
	if err := b.s.ch.Create(store.Channel{ID: chLocalInRemote, Name: "local-in-remote", Cwd: localDir}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Show("", chLocalInRemote); err != nil {
		t.Fatal(err)
	}
	if err := st.Assign(chLocalInRemote, remoteG, true); err != nil {
		t.Fatal(err)
	}
	// Remote channel NOT in a computer-bound group (ungrouped) is left untouched.
	chLoose := session.NewChannelID()
	if err := b.s.ch.Create(store.Channel{ID: chLoose, Name: "loose", Cwd: "/Users/kumo/other", Machine: "mac123"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Show("", chLoose); err != nil {
		t.Fatal(err)
	}

	if err := st.Keep(upgradePrefix+"0.3.0-unbind-computer-groups", ""); err != nil {
		t.Fatal(err)
	}
	b.s.upgrade(gatedUpgrades)

	// The computer-bound group is now an ordinary unbound group with name and avatar intact.
	g, err := st.Workspace(remoteG)
	if err != nil {
		t.Fatalf("remoteG: %v", err)
	}
	if g.Name != "nicokara-atlas" || g.Path != "" {
		t.Fatalf("remoteG after upgrade = %+v, want name nicokara-atlas and empty path", g)
	}
	if _, _, ok, err := st.Avatar(store.GuildAvatarKey(remoteG)); err != nil || !ok {
		t.Fatalf("remoteG avatar lost: ok=%v err=%v", ok, err)
	}
	// Discover exposes zero remote attributes on it.
	ws, err := b.s.Discover.Workspaces()
	if err != nil {
		t.Fatal(err)
	}
	var gotRemote api.Workspace
	for _, w := range ws {
		if w.ID == remoteG {
			gotRemote = w
		}
	}
	if gotRemote.ID != remoteG || gotRemote.Name != "nicokara-atlas" || gotRemote.Path != "" || gotRemote.Computer != "" || gotRemote.ComputerName != "" || gotRemote.Folder != "" || gotRemote.Offline {
		t.Fatalf("discover workspace = %+v, want clean unbound local group", gotRemote)
	}
	// The local group is untouched.
	lg, err := st.Workspace(localG)
	if err != nil || lg.Path != localDir {
		t.Fatalf("localG = %+v %v, want %q", lg, err, localDir)
	}
	// Remote channel in remoteG stays in remoteG, loses Machine, and points at host scratch folder.
	scratch := filepath.Join(b.s.Home, api.ScratchDir)
	if c, ok := b.s.ch.Channel(chRemote); !ok || c.Machine != "" || c.Cwd != scratch || c.Name != "chat-1" {
		t.Fatalf("chRemote = %+v (ok=%v), want local scratch %q", c, ok, scratch)
	}
	if o := st.Overlay(chRemote); o.Workspace != remoteG {
		t.Fatalf("chRemote workspace = %d, want %d", o.Workspace, remoteG)
	}
	// Local channel in remoteG stays in remoteG and keeps its local cwd.
	if c, ok := b.s.ch.Channel(chLocalInRemote); !ok || c.Machine != "" || c.Cwd != localDir {
		t.Fatalf("chLocalInRemote = %+v (ok=%v), want local %q", c, ok, localDir)
	}
	// Ungrouped remote channel is untouched.
	if c, ok := b.s.ch.Channel(chLoose); !ok || c.Machine != "mac123" || c.Cwd != "/Users/kumo/other" {
		t.Fatalf("chLoose = %+v (ok=%v), want untouched remote", c, ok)
	}
	// Creating a new channel in the migrated group defaults to the host scratch folder (~/Iridium).
	newCh := b.create(200, "web", api.NewSession{Workspace: remoteG})
	if stCh, err := b.s.m.State(newCh); err != nil || stCh.Workspace != remoteG || stCh.Computer != "" || stCh.Cwd != scratch {
		t.Fatalf("new channel in migrated group = %+v %v, want workspace=%d computer=\"\" cwd=%q", stCh, err, remoteG, scratch)
	}
}
