package server

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/session"
)

// A kind's models at another computer where none of its sessions ran (kumo, 2026-12-01: adding
// a Claude at another computer offered no model and no effort to pick): asked of the agent there,
// its process started through the executor and stopped once it said them, kept for the next
// time; the level last picked for a model there with them. One that cannot say them (agy, whose
// models come only with a session of its own; a program that never answers): none, no error,
// and the page adds it as it is.
func TestChoicesAtAnotherComputer(t *testing.T) {
	t.Parallel()
	hub := &remote.Hub{}
	s, cfg, work := setupWith(t, func(o *session.Options) { o.Remote = hub })
	l := serveLive(t, s, cfg, work, func(s *Server, _ config.Config, _ string) { s.Remote = hub; s.WatchMachines(); s.probeWait = 5 * time.Second })
	join := func(name string, agents []wire.AgentInfo) string {
		t.Helper()
		tok := l.newApp(name)
		exe, err := executor.New(executor.Options{URL: "ws" + strings.TrimPrefix(l.base, "http") + "/v1/internal/exec", Token: tok.Token, State: filepath.Join(t.TempDir(), "state"), Logf: t.Logf, Agents: agents})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { _ = exe.Run(ctx); close(done) }()
		t.Cleanup(func() { cancel(); <-done; exe.Close() })
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, ok := hub.Machine(tok.App.ID).Hello(); ok {
				return tok.App.ID
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s did not connect", name)
			}
		}
	}
	// The fake Claude and agy (the test binary under their names), and a Claude that never answers.
	box := join("box", []wire.AgentInfo{{Agent: "claude", Version: "2.1.318", Argv: []string{cfg.Programs["claude"]}}, {Agent: "agy", Version: "1.5.9", Argv: []string{cfg.Programs["agy"]}}})
	mute := join("mute", []wire.AgentInfo{{Agent: "claude", Version: "2.1.318", Argv: []string{cfg.Programs["pi"]}}})
	choices := func(kind, machine string) (api.AgentChoices, time.Duration) {
		t.Helper()
		var c api.AgentChoices
		at := time.Now()
		l.want(200, "web", "GET", "/v1/internal/agents/"+kind+"/choices?machine="+machine, nil, &c)
		if c.Models == nil || c.Efforts == nil {
			t.Errorf("%s at %s: lists as null: %+v", kind, machine, c)
		}
		return c, time.Since(at)
	}

	// No session of Claude ran there: asked of it, its models and efforts, the default named.
	_ = l.s.st.Keep(session.EffortKey(api.AgentClaude, box, "fake-model"), "high")
	c, _ := choices("claude", box)
	if len(c.Models) != 2 || c.Models[0].Resolved != "fake-model" || !c.Models[0].Default || c.Models[1].Value != "haiku" || !c.Models[1].NoEffort || len(c.Efforts) == 0 {
		t.Fatalf("Claude's at the other computer: %+v", c)
	}
	if c.Picked[c.Models[0].Value] != "high" || c.Picked["haiku"] != "" {
		t.Errorf("the level picked there: %+v", c.Picked)
	}
	// Kept: the next answer at once, its process gone.
	if kept := l.s.st.Kept(choicesKey(api.AgentClaude, box)); !strings.Contains(kept, "fake-haiku") {
		t.Errorf("not kept: %q", kept)
	}
	if again, took := choices("claude", box); len(again.Models) != 2 || took > 2*time.Second {
		t.Errorf("asked again: %+v in %v", again, took)
	}
	if units, _ := hub.Machine(box).Launcher().List(context.Background(), ""); len(units) != 0 {
		t.Errorf("left running there: %v", units)
	}
	// Here, nothing of the other computer's; asked here, this computer's own, Codex's too.
	if here := l.s.st.Kept(choicesKey(api.AgentClaude, "")); here != "" {
		t.Errorf("kept here: %q", here)
	}
	if h, _ := choices("claude", ""); len(h.Models) != 2 {
		t.Errorf("Claude's here: %+v", h)
	}
	if h, _ := choices("codex", ""); len(h.Models) == 0 || h.Models[0].Efforts == nil {
		t.Errorf("Codex's here: %+v", h)
	}

	// agy says its models only in a session: none, at once.
	if a, took := choices("agy", box); len(a.Models) != 0 || took > 2*time.Second {
		t.Errorf("agy: %+v in %v", a, took)
	}
	// A Claude that never answers: none once the wait is out; not asked again meanwhile.
	if m, took := choices("claude", mute); len(m.Models) != 0 || took < 4*time.Second {
		t.Errorf("a mute Claude: %+v in %v", m, took)
	}
	// A computer not there, a kind not there: none.
	if n, _ := choices("claude", "nowhere"); len(n.Models) != 0 {
		t.Errorf("no such computer: %+v", n)
	}
	if n, _ := choices("codex", box); len(n.Models) != 0 {
		t.Errorf("a kind not there: %+v", n)
	}
}
