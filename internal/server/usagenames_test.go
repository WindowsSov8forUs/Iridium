package server

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A person of another Iridium's pages, named there by its app's name (ir_web) as they first spoke
// here before 0.2.121, is named on the usage page as that Iridium's calls name them: the next
// call renames the login, and the upgrade renames those its calls named before. One no call named
// is left.
func TestLinkCallerNamedAsPerson(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	peer, _, err := s.gate().CreateApp("kumo", linkAppType)
	if err != nil {
		t.Fatal(err)
	}
	bot, _, err := s.gate().CreateApp("koishi", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range [][3]string{{peer.ID, "p1", "ir_web"}, {peer.ID, "p2", "ir_web"}, {peer.ID, "p3", "ir_web"}, {peer.ID, "claude", "claude"}, {bot.ID, "u1", "ir_web"}} {
		if _, err := s.st.AddApprovedLogin(l[0], l[1], l[2], time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	// What the calls of the sessions run for it named them, before this Iridium kept it on the login.
	_ = s.st.Keep(usageNameKey(api.Sender(peer.ID, "p1")), "kumo")
	_ = s.st.Keep(usageNameKey(api.Sender(bot.ID, "u1")), "Uno")
	if w, _ := s.usageWho(api.Sender(peer.ID, "p1")); w.Name != "ir_web" {
		t.Fatalf("before: %+v", w)
	}
	_ = s.st.Keep(upgradePrefix+"0.2.122-link-login-names", "")
	s.upgrade(gatedUpgrades)
	for id, want := range map[string]string{"p1": "kumo", "p2": "ir_web", "p3": "ir_web", "claude": "claude"} {
		if w, ok := s.usageWho(api.Sender(peer.ID, id)); !ok || w.Name != want || w.App != peer.ID {
			t.Errorf("%s after the upgrade: %+v, want %q", id, w, want)
		}
	}
	if w, _ := s.usageWho(api.Sender(bot.ID, "u1")); w.Name != "ir_web" {
		t.Errorf("an app's login not another Iridium's, renamed: %+v", w)
	}
	// A call that names its caller (linkPeer.From) names their login as it names them.
	s.keepUsageName(peer.ID, "p2", "kumo")
	if w, _ := s.usageWho(api.Sender(peer.ID, "p2")); w.Name != "kumo" {
		t.Errorf("p2 after its call: %+v", w)
	}
	if l, _, _ := s.st.Login(peer.ID, "p2"); l.Name != "kumo" {
		t.Errorf("p2's login: %+v", l)
	}
	// One with no login here (it spoke no Satori here): the name kept, as before.
	s.keepUsageName(peer.ID, "p9", "neon")
	if w, ok := s.usageWho(api.Sender(peer.ID, "p9")); !ok || w.Name != "neon" {
		t.Errorf("p9: %+v", w)
	}
}

// A turn begun from the page, this machine's (its local login) or through ir_web (its TOKEN and
// the login it speaks for, as package webapp forwards a browser, the phone's and the desktop
// app's window elsewhere alike), is counted to that person's login, never to the app ir_web;
// ir_web's TOKEN that names no login is refused.
func TestPageTurnCountedToLogin(t *testing.T) {
	t.Parallel()
	l := start(t)
	if code := l.asLogin(l.s.webToken, "", "GET", "/v1/internal/me", nil, nil); code != 403 {
		t.Fatalf("ir_web's TOKEN with no login: %d", code)
	}
	here := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "here"})
	l.waitReply("web", here, "ok: here")
	neon := l.addPanel("neon")
	var made struct {
		ID string `json:"id"`
	}
	if code := l.satAs(neon, "channel.create", createBody(api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "there"}), &made); code != 200 || made.ID == "" {
		t.Fatalf("channel.create as neon: %d %+v", code, made)
	}
	l.waitReply("web", made.ID, "ok: there")
	want := map[string]string{l.agentOf(here): l.s.personID(l.s.meID()), l.agentOf(made.ID): l.s.personID(neon)}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		rows, err := l.s.st.UsageSince(0)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, r := range rows {
			if r.Terminal == l.s.self || r.Via == l.s.self {
				t.Fatalf("counted to the app: %+v", r)
			}
			if _, ok := want[r.Session]; ok {
				got[r.Session] = r.Terminal
			}
		}
		if len(got) == len(want) {
			for sid, who := range want {
				if got[sid] != who {
					t.Fatalf("%s counted to %q, want %q", sid, got[sid], who)
				}
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("usage rows: %+v, want %v", rows, want)
		}
	}
	var u api.Usage
	l.want(200, "web", "GET", "/v1/internal/usage", nil, &u)
	if w := u.Terminals[l.s.personID(neon)]; w.Name != "neon" || w.App != l.s.self {
		t.Fatalf("neon named: %+v", w)
	}
}

// Usage rows of a session of the kind link (another Iridium's agent, before 0.2.108) are of the
// agent it was: its far row's kind, else the one its model alone is run by; else left. A row of no
// model takes the model of its session's row of the same agent nearest it; none, left.
func TestUpgradeUsageAgentsAndModels(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	_ = s.st.Keep(farPrefix+"far1", `{"app":"appB","login":"codex","kind":"codex"}`)
	for _, u := range []store.Usage{
		{At: 100, Terminal: "kumo", Session: "far1", Agent: "link", Model: "gpt-6.1", Input: 1},
		{At: 100, Terminal: "kumo", Session: "far2", Agent: "link", Model: "claude-opus-5-5", Input: 2},
		{At: 100, Terminal: "kumo", Session: "far3", Agent: "link", Model: "opencode-go/deepseek-flash", Input: 3},
		{At: 50, Terminal: "kumo", Session: "c1", Agent: "codex", Model: "gpt-6.1", Input: 4},
		{At: 120, Terminal: "kumo", Session: "c1", Agent: "codex", Model: "", Input: 5},
		{At: 400, Terminal: "kumo", Session: "c1", Agent: "codex", Model: "gpt-6.2", Input: 6},
		{At: 130, Terminal: "kumo", Session: "c1", Agent: "claude", Model: "claude-haiku-5-5", Input: 7},
		{At: 100, Terminal: "kumo", Session: "c2", Agent: "codex", Model: "", Input: 8},
	} {
		if err := s.st.AddUsage(u); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"0.2.122-link-usage-agents", "0.2.122-usage-models"} {
		_ = s.st.Keep(upgradePrefix+name, "")
	}
	s.upgrade(upgrades)
	rows, err := s.st.UsageSince(0)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int][2]string{1: {"codex", "gpt-6.1"}, 2: {"claude", "claude-opus-5-5"}, 3: {"link", "opencode-go/deepseek-flash"},
		4: {"codex", "gpt-6.1"}, 5: {"codex", "gpt-6.1"}, 6: {"codex", "gpt-6.2"}, 7: {"claude", "claude-haiku-5-5"}, 8: {"codex", ""}}
	for _, r := range rows {
		if w := want[r.Input]; r.Agent != w[0] || r.Model != w[1] {
			t.Errorf("row %d: %s %q, want %v", r.Input, r.Agent, r.Model, w)
		}
	}
}

// A call another Iridium (B) makes names its caller by the whole ID ("<B>/<login>", docs/node.md
// "身份"): their usage name and face are kept here under that one key, the login of B's app
// here, never "<B>/<B>/<login>".
func TestLinkCallerKeysWhole(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	pairLink(t, a, b)
	l, _ := a.s.links.Get(a.s.links.List()[0].ID)
	whose := l.App
	if whose != b.s.self {
		t.Fatalf("B here by %q, its node %q", whose, b.s.self)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	ref := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	who := b.s.personID("kumo")
	from := linkPeer{s: a.s, l: l}.From("s1", session.Call{Who: who, Name: "Kumo", Face: ref})
	if terminal, _, login := session.FromParts(from); terminal != whose || login != "kumo" {
		t.Fatalf("from: %q", from)
	}
	for deadline := time.Now().Add(5 * time.Second); a.s.st.Kept(usageFaceKey(who)) != ref; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("its face not kept")
		}
	}
	if n := a.s.st.Kept(usageNameKey(who)); n != "Kumo" {
		t.Fatalf("its name: %q", n)
	}
	if key := a.s.loginAvatarKey(whose, "kumo"); key != "login:"+who {
		t.Fatalf("its face's key: %q", key)
	}
	if _, _, ok, _ := a.s.st.Avatar("login:" + who); !ok {
		t.Fatal("its face not under its ID")
	}
	if w, ok := a.s.usageWho(who); !ok || w.Name != "Kumo" || w.App != whose || w.Avatar == "" {
		t.Fatalf("usage row: %+v %v", w, ok)
	}
	twice := whose + "/" + who
	if a.s.st.Kept(usageNameKey(twice)) != "" || a.s.st.Kept(usageFaceKey(twice)) != "" {
		t.Fatal("kept under its node twice")
	}
	if _, _, ok, _ := a.s.st.Avatar("login:" + twice); ok {
		t.Fatal("a face under its node twice")
	}
}
