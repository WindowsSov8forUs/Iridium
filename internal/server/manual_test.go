package server

import (
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/session"
)

// Claude asks for manual approval itself (POST internal/sessions/<its id>/manual): only its own
// agent asks; the ask is the channel's message, and calls the person who spoke there as an @
// does; an agent cannot answer it, a person can; approved, manual mode till the turn ends.
func TestManualAsk(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "go HOLD", Mode: "auto"})
	id := l.agentOf(ch)
	var st api.SessionState
	for end := time.Now().Add(10 * time.Second); st.Status != api.StatusRunning; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no turn: %+v", st)
		}
		l.want(200, "web", "GET", "/v1/internal/sessions/"+id, nil, &st)
	}

	// A person does not ask it, nor an agent for another session.
	l.want(403, "web", "POST", "/v1/internal/sessions/"+id+"/manual", api.ManualAsk{Reason: "x"}, nil)
	l.want(403, "agent", "POST", "/v1/internal/sessions/"+id+"/manual", api.ManualAsk{Reason: "x"}, nil)
	l.want(400, "agent-in:"+id, "POST", "/v1/internal/sessions/"+id+"/manual", api.ManualAsk{Reason: "x", Steps: 99}, nil)
	var ms api.ManualState
	l.want(200, "agent-in:"+id, "POST", "/v1/internal/sessions/"+id+"/manual", api.ManualAsk{Reason: "npx is needed"}, &ms)
	if ms.State != "pending" || ms.Steps != 3 || ms.RequestID == "" {
		t.Fatalf("asked: %+v", ms)
	}
	card := session.AskCardID(id, ms.RequestID)

	// The channel's message of it, and the host called by it.
	var asked channel.Message
	for end := time.Now().Add(10 * time.Second); asked.Seq == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no message of the ask")
		}
		asked, _ = l.s.ch.ByRef(ch, card)
	}
	if asked.Kind != channel.KindAsk {
		t.Fatalf("the ask's message: %+v", asked)
	}
	var ats api.ChannelAts
	for end := time.Now().Add(5 * time.Second); ats[ch].Seq != asked.Seq; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not called: %+v, want #%d", ats, asked.Seq)
		}
		l.want(200, "web", "GET", "/v1/internal/ats", nil, &ats)
	}

	// An agent cannot answer it, its own nor another's.
	if code := l.answer("agent-in:"+id, api.CardAnswer{Card: card, Option: session.OptionAllow}); code != 403 {
		t.Fatalf("its own agent answered: %d", code)
	}
	if code := l.answer("agent", api.CardAnswer{Card: card, Option: session.OptionAllow}); code != 403 {
		t.Fatalf("an agent answered: %d", code)
	}
	l.want(200, "agent-in:"+id, "GET", "/v1/internal/sessions/"+id+"/manual", nil, &ms)
	if ms.State != "pending" {
		t.Fatalf("after the agents: %+v", ms)
	}
	if code := l.answer("web", api.CardAnswer{Card: card, Option: session.OptionAllow}); code != 200 {
		t.Fatalf("the person: %d", code)
	}
	l.want(200, "agent-in:"+id, "GET", "/v1/internal/sessions/"+id+"/manual?wait=10", nil, &ms)
	if ms.State != "approved" {
		t.Fatalf("approved: %+v", ms)
	}
	l.want(200, "web", "GET", "/v1/internal/sessions/"+id, nil, &st)
	if st.Mode != "manual" || len(st.Asks) != 0 {
		t.Fatalf("approved: %s %+v", st.Mode, st.Asks)
	}
	// The turn's end: auto again.
	l.send("web", ch, api.Send{Text: "go on"})
	for end := time.Now().Add(10 * time.Second); st.Mode != "auto"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not back: %s %s", st.Status, st.Mode)
		}
		l.want(200, "web", "GET", "/v1/internal/sessions/"+id, nil, &st)
	}
}

// One step asked (POST internal/sessions/<its id>/approval; kumo, 2026-12-01): only its own agent
// asks; manual mode at once, no ask for that; its next step is the approval a person sees, with
// the reason, in GET internal/approvals (an agent sees none); refused, auto mode again.
func TestApprovalStep(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "hi", Mode: "auto"})
	l.waitReply("web", ch, "ok: hi")
	id := l.agentOf(ch)

	l.want(403, "web", "POST", "/v1/internal/sessions/"+id+"/approval", api.ApprovalAsk{Reason: "x"}, nil)
	l.want(403, "agent", "POST", "/v1/internal/sessions/"+id+"/approval", api.ApprovalAsk{Reason: "x"}, nil)
	l.want(400, "agent-in:"+id, "POST", "/v1/internal/sessions/"+id+"/approval", api.ApprovalAsk{Reason: " "}, nil)
	var as api.ApprovalState
	l.want(200, "agent-in:"+id, "POST", "/v1/internal/sessions/"+id+"/approval", api.ApprovalAsk{Reason: "npx is needed"}, &as)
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
