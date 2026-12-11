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
	s.st.Keep(session.DrivenKey+"run", "appX/run")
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
	for _, u := range append(upgrades, gatedUpgrades...) {
		_ = s.st.Keep(upgradePrefix+u.name, "")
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

// 0.2.121-memory-channels: a memory that names its own session as its channel (a session was one
// before 2026-12-06) is from no channel; one from another channel keeps it.
func TestUpgradeMemoryChannels(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	owner := store.ChannelProfileKey("s1")
	if _, err := s.st.AddMemory(store.Memory{Owner: owner, Text: "own", Session: "s1", Channel: "s1", Seq: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.AddMemory(store.Memory{Owner: owner, Text: "there", Session: "s1", Channel: "ch-1", Seq: 9}); err != nil {
		t.Fatal(err)
	}
	_ = s.st.Keep(upgradePrefix+"0.2.121-memory-channels", "")
	s.upgrade(upgrades)
	ms, err := s.st.Memories(owner, 0)
	if err != nil || len(ms) != 2 {
		t.Fatalf("memories: %+v %v", ms, err)
	}
	for _, m := range ms {
		switch m.Text {
		case "own":
			if m.Channel != "" || m.Seq != 0 {
				t.Errorf("its own channel kept: %+v", m)
			}
		case "there":
			if m.Channel != "ch-1" || m.Seq != 9 {
				t.Errorf("another channel's lost: %+v", m)
			}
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

// 0.2.123-far-cards: what was kept here of a session another Iridium runs (its card, its face,
// what it remembers) is deleted; a session of this one's keeps its own.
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
		if _, err := s.st.AddMemory(store.Memory{Owner: key, Text: "likes tea"}); err != nil {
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
		if ms, _ := s.st.Memories(key, 0); len(ms) == 1 {
			n++
		}
		if f, _ := s.st.Faces(); f.Glyphs[key] != "" {
			n++
		}
		return n
	}
	if n := left("own-1"); n != 4 {
		t.Errorf("own-1: %d of 4 kept", n)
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
