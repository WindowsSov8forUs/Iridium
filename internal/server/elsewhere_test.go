package server

import (
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
)

// An agent in two channels, at work for the first when the second calls it (kumo, 2026-12-05):
// the second's message is not joined into that turn. It waits; all the agent writes in the turn,
// its answer too, is said in the first channel; once that turn ends the second's message is a
// turn of its own, answered in the second. Each channel has the answer to what was asked in it,
// and nothing of the other's.
func TestCalledElsewhereWaitsForTheTurn(t *testing.T) {
	t.Parallel()
	l := start(t)
	a := l.make(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Nick: "worker", Text: "first"})
	agent := l.memberIDs(a)[0]
	l.waitSaid("web", a, "ok: #", "first")
	b := l.make(200, "web", api.NewSession{Cwd: l.work})
	l.want(200, "web", "POST", "/v1/internal/channels/"+b+"/members", api.NewMember{Session: agent}, nil)
	l.idle(agent)

	if code, _ := l.send("web", a, api.Send{Text: "the login bug LONGWAIT"}); code != 200 {
		t.Fatalf("send in the first: %d", code)
	}
	l.running(agent)
	code, r := l.send("web", b, api.Send{Text: "@worker the deploy script"})
	if code != 200 || !r.Queued {
		t.Fatalf("a message of another channel for an agent at work: %d %+v", code, r)
	}
	// In the same channel a message joins the turn still.
	if code, r := l.send("web", a, api.Send{Text: "and the logout too"}); code != 200 || r.Queued {
		t.Fatalf("a message of the channel it works for: %d %+v", code, r)
	}
	l.waitSaid("web", a, "ok: #", "the login bug LONGWAIT")
	l.waitSaid("web", b, "ok: #", "the deploy script")
	l.idle(agent)
	var first, second []string
	for _, m := range l.said("web", a) {
		if strings.Contains(m, "ok: ") {
			first = append(first, m)
		}
		if strings.Contains(m, "deploy script") {
			t.Errorf("the second channel's in the first: %s", m)
		}
	}
	for _, m := range l.said("web", b) {
		if strings.Contains(m, "ok: ") {
			second = append(second, m)
		}
		if strings.Contains(m, "login bug") || strings.Contains(m, "logout") {
			t.Errorf("the first channel's in the second: %s", m)
		}
	}
	// The first: its two answers before, the one it joined, and the turn's; the second: its one.
	if len(first) != 3 || !strings.Contains(strings.Join(first, "\n"), "and the logout too") || len(second) != 1 {
		t.Errorf("said in the first: %q\nin the second: %q", first, second)
	}
	l.noCalls(agent)
}

// The turn it waited for is stopped by a person: the message of the other channel is a turn of
// its own all the same, not left paused in the agent's queue with nobody to let it go.
func TestCalledElsewhereGoesOnAfterAStop(t *testing.T) {
	t.Parallel()
	l := start(t)
	a := l.make(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Nick: "worker", Text: "first"})
	agent := l.memberIDs(a)[0]
	l.waitSaid("web", a, "ok: #", "first")
	b := l.make(200, "web", api.NewSession{Cwd: l.work})
	l.want(200, "web", "POST", "/v1/internal/channels/"+b+"/members", api.NewMember{Session: agent}, nil)
	l.idle(agent)
	if code, _ := l.send("web", a, api.Send{Text: "the login bug LONGWAIT"}); code != 200 {
		t.Fatalf("send in the first: %d", code)
	}
	l.running(agent)
	if code, r := l.send("web", b, api.Send{Text: "@worker the deploy script"}); code != 200 || !r.Queued {
		t.Fatalf("a message of another channel for an agent at work: %d %+v", code, r)
	}
	l.want(200, "web", "POST", "/v1/internal/sessions/"+agent+"/interrupt", nil, nil)
	l.waitSaid("web", b, "ok: #", "the deploy script")
	l.idle(agent)
	l.noCalls(agent)
	for _, m := range l.said("web", a) {
		if strings.Contains(m, "deploy script") {
			t.Errorf("the second channel's in the first: %s", m)
		}
	}
}
