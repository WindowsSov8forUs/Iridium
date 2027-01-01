package server

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/session"
)

// grantBox is a computer "box" connected to a live Iridium, serving root alone, command lines
// off; its terminal's answers (answer) and what it was asked and told kept.
type grantBox struct {
	l           *live
	hub         *remote.Hub
	id, token   string
	root, other string
	mu          sync.Mutex
	told        []executor.Denial
	asked       []string
	answer      bool
}

func startBox(t *testing.T) *grantBox { return startBoxNamed(t, "box") }

// startBoxNamed is startBox with the computer called name.
func startBoxNamed(t *testing.T, name string) *grantBox {
	t.Helper()
	b := &grantBox{hub: &remote.Hub{}, answer: true}
	hub := b.hub
	s, cfg, work := setupWith(t, func(o *session.Options) { o.Remote = hub })
	b.l = serveLive(t, s, cfg, work, func(s *Server, _ config.Config, _ string) { s.Remote = hub; s.WatchMachines() })
	b.root, b.other = t.TempDir(), t.TempDir()
	tok := b.l.newComputer(name)
	b.l.mine(tok.App.ID)
	exe, err := executor.New(executor.Options{
		URL: "ws" + strings.TrimPrefix(b.l.base, "http") + "/v1/internal/exec", Token: tok.Token, State: filepath.Join(t.TempDir(), "state"), Logf: t.Logf,
		Roots: []string{b.root},
		Ask: func(_ context.Context, q string) bool {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.asked = append(b.asked, q)
			return b.answer
		},
		Denied: func(d executor.Denial) {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.told = append(b.told, d)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = exe.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; exe.Close() })
	b.id, b.token = tok.App.ID, tok.Token
	b.l.joined(hub, b.id)
	return b
}

// joined waits till app id's executor is connected to hub, and the server has it down as a computer,
// so found by its name among them: a moment after the hub has it.
func (l *live) joined(hub *remote.Hub, id string) {
	l.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, on := hub.Machine(id).Hello()
		if info, ok := l.s.gate().Endpoint(id); on && ok && l.s.isComputer(info) {
			return
		}
		if time.Now().After(deadline) {
			l.t.Fatal("no executor")
		}
	}
}

// join connects another computer called name to the same Iridium, serving a folder of its own
// (root), its person saying yes to what it is asked: its app ID and root.
func (b *grantBox) join(name string) (id, root string) {
	t := b.l.t
	t.Helper()
	root = t.TempDir()
	tok := b.l.newComputer(name)
	exe, err := executor.New(executor.Options{
		URL: "ws" + strings.TrimPrefix(b.l.base, "http") + "/v1/internal/exec", Token: tok.Token, State: filepath.Join(t.TempDir(), "state"), Logf: t.Logf,
		Roots: []string{root},
		Ask:   func(context.Context, string) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = exe.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; exe.Close() })
	b.l.joined(b.hub, tok.App.ID)
	return tok.App.ID, root
}

// computer is box as listed: its hello reaches the list a moment after the hub has it, waited for.
func (b *grantBox) computer() *api.Computer {
	b.l.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var apps api.Apps
		b.l.want(200, "socket", "GET", "/v1/internal/apps", nil, &apps)
		for _, a := range apps.Apps {
			if a.ID == b.id && a.Computer != nil {
				return a.Computer
			}
		}
		if time.Now().After(deadline) {
			b.l.t.Fatal("no box")
		}
	}
}

// grants are the computer_grant needs as caller as (do's) sees them.
func (b *grantBox) grantsAs(as string) []api.Need {
	var ns api.Needs
	b.l.want(200, as, "GET", "/v1/internal/needs", nil, &ns)
	return slices.DeleteFunc(ns.Pending, func(n api.Need) bool { return n.Kind != api.NeedComputerGrant })
}

func (b *grantBox) grants() []api.Need { return b.grantsAs("socket") }

// What a computer turns down for an agent becomes a card in its session and a line at its
// terminal; allowed, the computer asks the person there, and only a yes widens it (docs/exec.md
// "放开"). A person widens or narrows it from its page too.
func TestMachineGrant(t *testing.T) {
	t.Parallel()
	b := startBox(t)
	l, hub, box, root, other := b.l, b.hub, b.id, b.root, b.other
	computer, grants := b.computer, b.grants
	if err := l.s.st.SetAgentCalled("s1", "pal"); err != nil {
		t.Fatal(err)
	}
	if c := computer(); c.Shell || !c.Grant || !slices.Equal(c.Roots, []string{root}) {
		t.Fatalf("listed %+v", c)
	}

	// An agent's command line there, command lines off: refused, a card in its session (once,
	// however often it tries), a line at the computer's terminal.
	for range 2 {
		var raw string
		if code := l.do("agent-in:s1", "POST", "/v1/internal/terms/run", api.TermRun{Computer: atRef("box"), Line: "id"}, &raw); code != http.StatusForbidden || !strings.Contains(raw, "no_shell") || !strings.Contains(raw, "card in this session") {
			t.Fatalf("shell off: %d %s", code, raw)
		}
	}
	ns := grants()
	if len(ns) != 1 || ns[0].Session != "s1" || ns[0].Computer != box || !ns[0].Shell || ns[0].Path != "" || ns[0].Name != "box" {
		t.Fatalf("cards %+v", ns)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		b.mu.Lock()
		n := len(b.told)
		b.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the terminal was not b.told")
		}
	}
	b.mu.Lock()
	if b.told[0].What != executor.DeniedShell || !strings.Contains(b.told[0].By, "pal") {
		t.Errorf("b.told %+v", b.told)
	}
	b.mu.Unlock()

	// Allowed on the page, yes at the computer: command lines run there.
	var st api.NeedReply
	l.want(200, "socket", "POST", "/v1/internal/needs/"+ns[0].ID, api.NeedAnswer{Allow: true}, &st)
	if st.State != "allowed" || len(b.asked) != 1 || !strings.Contains(b.asked[0], "命令行") {
		t.Fatalf("allowed: %+v, b.asked %q", st, b.asked)
	}
	if c := computer(); !c.Shell {
		t.Fatalf("listed %+v", c)
	}
	if hi, _ := hub.Machine(box).Hello(); !hi.ShellOn() {
		t.Fatal("the hello kept says no shell")
	}

	// A file outside its folders: refused with the reason, a card for its folder.
	var raw string
	if code := l.do("agent-in:s1", "GET", "/v1/internal/files?path="+url.QueryEscape(atComputer("box", other)), nil, &raw); code != http.StatusForbidden || !strings.Contains(raw, "not under the folders") {
		t.Fatalf("outside: %d %s", code, raw)
	}
	ns = grants()
	if len(ns) != 1 || ns[0].Shell || ns[0].Path != other {
		t.Fatalf("cards %+v", ns)
	}
	// Declined at the computer: the card ends denied, nothing changes.
	b.mu.Lock()
	b.answer = false
	b.mu.Unlock()
	l.want(200, "socket", "POST", "/v1/internal/needs/"+ns[0].ID, api.NeedAnswer{Allow: true}, &st)
	if st.State != "denied" || len(computer().Roots) != 1 {
		t.Fatalf("declined: %+v %+v", st, computer())
	}

	// From its page: a folder (b.asked there), command lines off (not b.asked).
	b.mu.Lock()
	b.answer = true
	b.mu.Unlock()
	var c api.Computer
	l.want(200, "socket", "POST", "/v1/internal/computers/box/grant", api.ComputerGrant{Roots: []string{other}}, &c)
	if !slices.Equal(c.Roots, []string{root, other}) {
		t.Fatalf("roots %+v", c)
	}
	if code := l.do("agent-in:s1", "GET", "/v1/internal/files?path="+url.QueryEscape(atComputer("box", other)), nil, &raw); code != 200 {
		t.Fatalf("after: %d %s", code, raw)
	}
	n := len(b.asked)
	off := false
	c = api.Computer{}
	l.want(200, "socket", "POST", "/v1/internal/computers/box/grant", api.ComputerGrant{Shell: &off}, &c)
	if c.Shell || len(b.asked) != n {
		t.Fatalf("off: %+v, b.asked %d more", c, len(b.asked)-n)
	}
	b.mu.Lock()
	b.answer = false
	b.mu.Unlock()
	on := true
	var refusal api.Error
	l.want(http.StatusForbidden, "socket", "POST", "/v1/internal/computers/box/grant", api.ComputerGrant{Shell: &on}, &refusal)
	if refusal.Code != "declined" {
		t.Fatalf("declined: %+v", refusal)
	}
	l.want(http.StatusUnprocessableEntity, "socket", "POST", "/v1/internal/computers/box/grant", api.ComputerGrant{Roots: []string{"rel"}}, nil)
	// Its folders set whole (Only): one taken off, not b.asked; all of them, b.asked there.
	n = len(b.asked)
	c = api.Computer{}
	l.want(200, "socket", "POST", "/v1/internal/computers/box/grant", api.ComputerGrant{Roots: []string{other}, Only: true}, &c)
	if !slices.Equal(c.Roots, []string{other}) || len(b.asked) != n {
		t.Fatalf("narrowed: %+v, b.asked %d more", c, len(b.asked)-n)
	}
	l.want(http.StatusForbidden, "socket", "POST", "/v1/internal/computers/box/grant", api.ComputerGrant{Only: true}, &refusal)
	if refusal.Code != "declined" || len(b.asked) != n+1 || !strings.Contains(b.asked[n], "全部文件夹") {
		t.Fatalf("all declined: %+v, b.asked %q", refusal, b.asked)
	}
	b.mu.Lock()
	b.answer = true
	b.mu.Unlock()
	c = api.Computer{}
	l.want(200, "socket", "POST", "/v1/internal/computers/box/grant", api.ComputerGrant{Only: true}, &c)
	if len(c.Roots) != 0 {
		t.Fatalf("all of them: %+v", c)
	}
	// Not a person who may approve: refused.
	l.want(http.StatusForbidden, "agent-in:s1", "POST", "/v1/internal/computers/box/grant", api.ComputerGrant{Shell: &on}, nil)
}

// A computer is its owner's (kumo, 2026-12-08: 谁叫的给谁): what it turns down makes a card in
// whoever's turn it is, the host's too, seen and answered by its owner alone (not the host, nor
// another who manages; kumo #1894, 2026-12-06: 弹出给我审批就行); the agent reads the same either way.
func TestMachineGrantOwner(t *testing.T) {
	t.Parallel()
	b := startBox(t)
	l, box, other := b.l, b.id, b.other
	b.computer()
	otae, err := l.s.gate().CreateWebLogin("otae")
	if err != nil {
		t.Fatal(err)
	}
	own := func(login string) {
		t.Helper()
		if _, err := l.s.gate().SetOwner(box, login); err != nil {
			t.Fatal(err)
		}
	}
	outside := "/v1/internal/files?path=" + url.QueryEscape(atComputer("box", other))

	// otae's box, a turn of another's (the socket's login, this machine's own ir as its person):
	// refused here, its owner's alone (kumo #4790); no card.
	own(otae.ID)
	var raw string
	if code := l.do("agent-in:s1", "GET", outside, nil, &raw); code != http.StatusForbidden || !strings.Contains(raw, "the computer's owner") {
		t.Fatalf("another's turn: %d %s", code, raw)
	}
	if ns := l.s.asks.everything().Pending; len(ns) != 0 {
		t.Fatalf("cards in another's turn: %+v", ns)
	}

	// Its owner's turn: a card, for its owner alone.
	own(l.s.meID())
	if code := l.do("agent-in:s1", "GET", outside, nil, &raw); code != http.StatusForbidden || !strings.Contains(raw, "not under the folders") {
		t.Fatalf("the owner's turn: %d %s", code, raw)
	}
	ns := b.grants()
	if len(ns) != 1 || ns[0].Path != other || ns[0].Computer != box {
		t.Fatalf("cards %+v", ns)
	}
	all := l.s.asks.everything().Pending
	for _, c := range []caller{
		{Identity: gate.HostIdentity},
		{Identity: l.s.webWho(otae.ID, "otae")},
		{Identity: l.s.webWho(l.s.meID(), meName), agent: true, session: "s1"},
	} {
		if got := l.s.needsFor(c, all); len(got) != 0 {
			t.Fatalf("%+v sees %+v", c, got)
		}
	}
	if got := b.grantsAs("bare"); len(got) != 0 {
		t.Fatalf("the host sees %+v", got)
	}
	l.want(http.StatusForbidden, "bare", "POST", "/v1/internal/needs/"+ns[0].ID, api.NeedAnswer{Allow: true}, nil)
	l.want(http.StatusForbidden, "bare", "POST", "/v1/internal/needs/"+ns[0].ID, api.NeedAnswer{}, nil)
	// Given to otae while it waits: the one who manages, its owner no more, sees and answers it not.
	own(otae.ID)
	if got := b.grants(); len(got) != 0 {
		t.Fatalf("no more the owner, sees %+v", got)
	}
	l.want(http.StatusForbidden, "socket", "POST", "/v1/internal/needs/"+ns[0].ID, api.NeedAnswer{Allow: true}, nil)
	// Its owner again: allowed, asked at the computer, the folder served.
	own(l.s.meID())
	var st api.NeedReply
	l.want(200, "socket", "POST", "/v1/internal/needs/"+ns[0].ID, api.NeedAnswer{Allow: true}, &st)
	b.mu.Lock()
	n := len(b.asked)
	b.mu.Unlock()
	if st.State != "allowed" || n != 1 {
		t.Fatalf("allowed: %+v, asked %d", st, n)
	}
	if code := l.do("agent-in:s1", "GET", outside, nil, &raw); code != 200 {
		t.Fatalf("after: %d %s", code, raw)
	}
}

// ir at a computer with its TOKEN links a file at the host only as it may use the host: as
// listing and copying do (folderFor), none who is no person not a guest.
func TestLinkAtTheHostFromAComputer(t *testing.T) {
	t.Parallel()
	b := startBox(t)
	f := filepath.Join(b.l.work, "here.txt")
	if err := os.WriteFile(f, []byte("host"), 0o644); err != nil {
		t.Fatal(err)
	}
	var raw string
	if code := b.l.doWith(b.token, "POST", "/v1/internal/links", api.AttachPath{Path: atHost(f)}, &raw, nil); code != http.StatusForbidden {
		t.Fatalf("a host file linked from box: %d %s", code, raw)
	}
	if code := b.l.do("socket", "POST", "/v1/internal/links", api.AttachPath{Path: atHost(f)}, &raw); code != 200 {
		t.Fatalf("at the host: %d %s", code, raw)
	}
}

// A device decision is delivered to the turn that asked, including a refusal
// or a timeout. An explicitly stopped session cannot be woken by its card.
func TestComputerGrantContinuation(t *testing.T) {
	for _, outcome := range []string{"allowed", "denied", "expired", "stopped"} {
		t.Run(outcome, func(t *testing.T) {
			box := startBox(t)
			l := box.l
			delivered := make(chan string, 1)
			event := l.s.relay.GrantEvent
			l.s.relay.GrantEvent = func(computer, ch, state string) string {
				select {
				case delivered <- state:
				default:
				}
				return event(computer, ch, state)
			}
			ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
			l.waitReply("web", ch, "ok: first")
			id := l.agentOf(ch)
			l.send("web", ch, api.Send{Text: "HOLD"})
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if _, ok := l.s.route.WorkChannel(id); ok {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("waiting for the source task")
				}
			}
			l.want(http.StatusForbidden, "agent-in:"+id, "POST", "/v1/internal/terms/run",
				api.TermRun{Computer: atRef("box"), Line: "printf ready"}, nil)
			cards := box.grants()
			if len(cards) != 1 {
				t.Fatalf("expected one Computer card, got %d", len(cards))
			}
			path := "/v1/internal/needs/" + cards[0].ID
			if outcome == "stopped" {
				l.want(200, "web", "POST", "/v1/internal/sessions/"+id+"/stop", nil, nil)
				l.want(422, "web", "POST", path, api.NeedAnswer{Allow: true}, nil)
				if ledger, _ := l.s.st.SessionLedger(id); ledger.Back != nil {
					t.Fatal("a stopped session can still be woken")
				}
				return
			}
			l.send("web", ch, api.Send{Text: "done"})
			l.waitReply("web", ch, "ok: done")
			if outcome == "expired" {
				l.s.asks.mu.Lock()
				l.s.asks.pruneLocked(time.UnixMilli(cards[0].ExpiresAt))
				l.s.asks.mu.Unlock()
				l.s.asks.publish()
			} else {
				var got api.NeedReply
				l.want(200, "web", "POST", path, api.NeedAnswer{Allow: outcome == "allowed"}, &got)
				if got.State != outcome {
					t.Fatalf("device decision %q, want %q", got.State, outcome)
				}
			}
			select {
			case state := <-delivered:
				if state != outcome {
					t.Fatalf("continuation for %q, want %q", state, outcome)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("decision did not wake the source task")
			}
		})
	}
}

func TestGrantFilesRoundTripAndOldExecutorRejected(t *testing.T) {
	// 1. Live desktop-style executor with SavedScope (CapGrantFiles): close files -> no-fs, reopen -> saved scope restored.
	hub := &remote.Hub{}
	s, cfg, work := setupWith(t, func(o *session.Options) { o.Remote = hub })
	l := serveLive(t, s, cfg, work, func(s *Server, _ config.Config, _ string) { s.Remote = hub; s.WatchMachines() })
	rootA, rootB := t.TempDir(), t.TempDir()
	savedRoots := []string{rootA}
	savedShell := true
	tokNew := l.newComputer("deskbox")
	l.mine(tokNew.App.ID)
	newExe, err := executor.New(executor.Options{
		URL: "ws" + strings.TrimPrefix(l.base, "http") + "/v1/internal/exec", Token: tokNew.Token,
		State: filepath.Join(t.TempDir(), "state-new"), Logf: t.Logf,
		Roots: []string{rootA}, Shell: true,
		SavedScope: func() ([]string, bool, bool) { return savedRoots, savedShell, true },
		Ask:        func(context.Context, string) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctxNew, cancelNew := context.WithCancel(context.Background())
	defer cancelNew()
	go newExe.Run(ctxNew)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if mc := hub.Find(tokNew.App.ID); mc != nil {
			if _, ok := mc.Hello(); ok {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("waiting for deskbox hello")
		}
	}

	no, yes := false, true
	var m api.Computer
	l.want(200, "web", "POST", "/v1/internal/computers/"+tokNew.App.ID+"/grant", api.ComputerGrant{Files: &no}, &m)
	if m.Shell || len(m.Roots) != 1 || filepath.Base(m.Roots[0]) != "no-fs" {
		t.Fatalf("expected no-fs after files=false, got %+v", m)
	}
	if !m.GrantFiles {
		t.Fatalf("expected GrantFiles=true on current desktop executor")
	}
	// Change saved config while closed and verify reopen picks up the live change.
	savedRoots = []string{rootB}
	savedShell = false
	l.want(200, "web", "POST", "/v1/internal/computers/"+tokNew.App.ID+"/grant", api.ComputerGrant{Files: &yes}, &m)
	if m.Shell || len(m.Roots) != 1 || m.Roots[0] != rootB {
		t.Fatalf("expected live saved root [%s] shell=false after reopen, got %+v", rootB, m)
	}

	// 2. Older executor lacking CapGrantFiles: POST grant {files: false} returns fault.NoGrant (422) without mutating shell.
	tok := l.newComputer("oldbox")
	l.mine(tok.App.ID)
	exe, err := executor.New(executor.Options{
		URL: "ws" + strings.TrimPrefix(l.base, "http") + "/v1/internal/exec", Token: tok.Token,
		State: filepath.Join(t.TempDir(), "state-old"), Logf: t.Logf,
		Roots: []string{rootA}, Shell: true, NoGrantFiles: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go exe.Run(ctx)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if mc := hub.Find(tok.App.ID); mc != nil {
			if _, ok := mc.Hello(); ok {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("waiting for oldbox hello")
		}
	}
	var errBody map[string]any
	l.want(http.StatusUnprocessableEntity, "web", "POST", "/v1/internal/computers/"+tok.App.ID+"/grant", api.ComputerGrant{Files: &no}, &errBody)
	if code, _ := errBody["code"].(string); code != "no_grant" {
		t.Fatalf("expected fault code no_grant, got %+v", errBody)
	}
	if !exe.Shell() {
		t.Fatal("oldbox shell must remain untouched when CapGrantFiles is absent")
	}

	// 3. Offline computer receiving {files: false} returns 409 offline (never 422 no_grant).
	cancelNew()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		mc := hub.Find(tokNew.App.ID)
		if mc == nil {
			break
		}
		if _, ok := mc.Hello(); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("waiting for deskbox disconnect")
		}
	}
	var offBody map[string]any
	l.want(http.StatusConflict, "web", "POST", "/v1/internal/computers/"+tokNew.App.ID+"/grant", api.ComputerGrant{Files: &no}, &offBody)
	if code, _ := offBody["code"].(string); code != "offline" {
		t.Fatalf("expected fault code offline for disconnected computer, got %+v", offBody)
	}
}
