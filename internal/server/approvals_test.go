package server

import (
	"slices"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/session"
)

// One step asked (POST internal/sessions/<its id>/confirm; kumo, 2026-12-01): only its own agent
// asks; manual mode at once, no ask for that; its next step is the approval a person sees, with
// the reason, in GET internal/approvals (an agent sees none); refused, auto mode again.
func TestApprovalStep(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "hi", Mode: "auto"})
	l.waitReply("web", ch, "ok: hi")
	id := l.agentOf(ch)

	l.want(403, "web", "POST", "/v1/internal/sessions/"+id+"/confirm", api.ApprovalAsk{Reason: "x"}, nil)
	l.want(403, "agent", "POST", "/v1/internal/sessions/"+id+"/confirm", api.ApprovalAsk{Reason: "x"}, nil)
	l.want(400, "agent-in:"+id, "POST", "/v1/internal/sessions/"+id+"/confirm", api.ApprovalAsk{Reason: " "}, nil)
	// The old name, …/approval, is gone.
	l.want(404, "agent-in:"+id, "POST", "/v1/internal/sessions/"+id+"/approval", api.ApprovalAsk{Reason: "x"}, nil)
	var as api.ApprovalState
	l.want(200, "agent-in:"+id, "POST", "/v1/internal/sessions/"+id+"/confirm", api.ApprovalAsk{Reason: "npx is needed"}, &as)
	if as.State != "manual" || as.Prev != "auto" {
		t.Fatalf("asked: %+v", as)
	}
	var st api.SessionState
	l.want(200, "web", "GET", "/v1/internal/sessions/"+id, nil, &st)
	if st.Mode != "manual" || len(st.Asks) != 0 {
		t.Fatalf("manual at once, nothing asked: %s %+v", st.Mode, st.Asks)
	}

	l.send("web", ch, api.Send{Text: "please ASK"})
	var ap api.Approvals
	for end := time.Now().Add(10 * time.Second); len(ap.Pending) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no approval listed")
		}
		l.want(200, "web", "GET", "/v1/internal/approvals", nil, &ap)
	}
	a := ap.Pending[0]
	if a.Kind != "step" || a.Session != id || a.Ask == nil || a.Ask.Kind != "permission" || a.Ask.Description != "npx is needed" || a.Ask.Card == nil || a.ID != "step:"+id+":"+a.Ask.RequestID {
		t.Fatalf("the approval: %+v %+v", a, a.Ask)
	}
	// Named by its agent's name, never by its first input ("hi"; kumo, 2026-12-08); its row too.
	if a.Name != l.s.ch.Shown(id) || a.Name == "hi" || a.Name == "" {
		t.Fatalf("named %q, its agent %q", a.Name, l.s.ch.Shown(id))
	}
	if a.Channel != ch || a.ChannelName != l.s.channelName(ch) || a.Summary != "npx is needed" {
		t.Fatalf("channel/summary: ch=%q (%q) summary=%q", a.Channel, a.ChannelName, a.Summary)
	}
	if i := slices.IndexFunc(l.sessions("web"), func(ss api.Session) bool { return ss.ID == id }); i < 0 || l.sessions("web")[i].Title != a.Name {
		t.Fatalf("its row: %d", i)
	}
	l.want(403, "agent-in:"+id, "GET", "/v1/internal/approvals", nil, nil)
	// Another person, who may answer it too, is not told: it is of the turn's own asker.
	other := l.addPanel("other")
	var theirs api.Approvals
	if code := l.asLogin(l.s.webToken, other, "GET", "/v1/internal/approvals", nil, &theirs); code != 200 || len(theirs.Pending) != 0 {
		t.Fatalf("another's approvals: %d %+v", code, theirs.Pending)
	}

	if code := l.answer("web", api.CardAnswer{Card: a.Ask.Card.ID, Option: session.OptionDeny}); code != 200 {
		t.Fatalf("refused: %d", code)
	}
	for end := time.Now().Add(10 * time.Second); st.Mode != "auto" || len(st.Asks) != 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not auto again: %s %+v", st.Mode, st.Asks)
		}
		l.want(200, "web", "GET", "/v1/internal/sessions/"+id, nil, &st)
	}
	l.want(200, "web", "GET", "/v1/internal/approvals", nil, &ap)
	if len(ap.Pending) != 0 {
		t.Fatalf("still listed: %+v", ap.Pending)
	}
}

func TestApprovalSummary(t *testing.T) {
	if got := approvalSummary(api.Ask{
		Tool:        "Bash",
		Description: "run tests",
		Escalated:   &api.AskEscalated{Reason: "needs human review\nline 2"},
		Input:       map[string]any{"command": "rm -rf /tmp/x"},
	}); got != "needs human review" {
		t.Fatalf("escalated priority: %q", got)
	}
	if got := approvalSummary(api.Ask{
		Tool:        "Bash",
		Description: "  install dep\nsecond line",
		Input:       map[string]any{"command": "npm i"},
	}); got != "install dep" {
		t.Fatalf("description priority: %q", got)
	}
	if got := approvalSummary(api.Ask{
		Tool:  "Bash",
		Input: map[string]any{"command": "git status\ngit diff"},
	}); got != "Bash: git status" {
		t.Fatalf("tool+command: %q", got)
	}
	if got := approvalSummary(api.Ask{Tool: "Write"}); got != "Write" {
		t.Fatalf("tool fallback: %q", got)
	}
}
