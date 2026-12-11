package server

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// Approver configuration guards: only non-guest people may set approvers (never agents or guests),
// self-approval and agent:* are refused, guest logins are refused, and A↔B / A→B→C→A loops are
// refused (422 bad_approvers).
func TestApproversAccessAndValidation(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "hi"})
	l.waitReply("web", ch, "ok: hi")
	a := l.agentOf(ch)

	add := func(nick string) string {
		var ms api.ChannelMembers
		l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: nick}, &ms)
		i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == nick })
		if i < 0 {
			t.Fatalf("added %s not found: %+v", nick, ms.Members)
		}
		return ms.Members[i].Session
	}
	b := add("revB")
	c := add("revC")

	memA := ident.AgentOf(l.s.self, a)
	memB := ident.AgentOf(l.s.self, b)
	memC := ident.AgentOf(l.s.self, c)
	patchURL := func(m string) string {
		return "/v1/internal/channels/" + ch + "/members/" + url.PathEscape(m)
	}

	// An agent's ir cannot set approvers (even for another agent or itself).
	l.want(403, "agent-in:"+a, "PATCH", patchURL(memA), api.MemberPatch{Approvers: &[]string{memB}}, nil)
	l.want(403, "agent-in:"+b, "PATCH", patchURL(memA), api.MemberPatch{Approvers: &[]string{memB}}, nil)

	// A guest cannot set approvers, and a guest login cannot be designated as an approver.
	guest := l.addGuest("guest1")
	guestMem := l.s.loginID(l.s.self, guest)
	l.want(422, "web", "PATCH", patchURL(memA), api.MemberPatch{Approvers: &[]string{guestMem}}, nil)
	if code := l.asLogin(l.s.webToken, guest, "PATCH", patchURL(memA), api.MemberPatch{Approvers: &[]string{memB}}, nil); code != 403 {
		t.Fatalf("guest patched approvers: %d", code)
	}

	// Self-approval and agent:* wildcard are refused.
	l.want(422, "web", "PATCH", patchURL(memA), api.MemberPatch{Approvers: &[]string{memA}}, nil)
	l.want(422, "web", "PATCH", patchURL(memA), api.MemberPatch{Approvers: &[]string{ident.AnyAgent}}, nil)

	// Non-cyclic chain A -> B -> C is allowed; closing A <-> B or C -> A is refused (422).
	var ms api.ChannelMembers
	l.want(200, "web", "PATCH", patchURL(memA), api.MemberPatch{Approvers: &[]string{memB}}, &ms)
	l.want(422, "web", "PATCH", patchURL(memB), api.MemberPatch{Approvers: &[]string{memA}}, nil)
	l.want(200, "web", "PATCH", patchURL(memB), api.MemberPatch{Approvers: &[]string{memC}}, &ms)
	l.want(422, "web", "PATCH", patchURL(memC), api.MemberPatch{Approvers: &[]string{memA}}, nil)

	// Leaving member is pruned from other agents' approvers.
	var after api.ChannelMembers
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+url.PathEscape(memC), nil, &after)
	if i := slices.IndexFunc(after.Members, func(m api.ChannelMember) bool { return m.Member == memB }); i < 0 || len(after.Members[i].Approvers) != 0 {
		t.Fatalf("revC not pruned from revB approvers: %+v", after.Members)
	}
}

// Delegated permission approval end-to-end:
// - only the designated agent may decide permission asks (self, bystander, question asks: 403);
// - agent may allow once, deny, or escalate — never "always" (403 on both option and #always);
// - reviewer receives concise <untrusted-input> prompt;
// - agent allow records @nick in the channel ask log;
// - agent escalate keeps the ask open, stamps Escalated, and notifies the turn's human in approvals.
func TestApproversAgentAllowEscalateAndAudit(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "hi"})
	l.waitReply("web", ch, "ok: hi")
	asker := l.agentOf(ch)

	add := func(nick string) string {
		var ms api.ChannelMembers
		l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: nick}, &ms)
		i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == nick })
		if i < 0 {
			t.Fatalf("added %s not found", nick)
		}
		return ms.Members[i].Session
	}
	reviewer := add("reviewer")
	bystander := add("bystander")

	memAsker := ident.AgentOf(l.s.self, asker)
	memReviewer := ident.AgentOf(l.s.self, reviewer)
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+url.PathEscape(memAsker), api.MemberPatch{Approvers: &[]string{memReviewer}}, nil)

	waitAsk := func(kind string) api.Ask {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var st api.SessionState
			l.want(200, "web", "GET", "/v1/internal/sessions/"+asker, nil, &st)
			for _, a := range st.Asks {
				if a.Kind == kind {
					return a
				}
			}
			if time.Now().After(end) {
				t.Fatalf("no open %s ask: %+v", kind, st.Asks)
			}
		}
	}

	// 1. Permission ask routed to reviewer (agent-only approvers: human desktop stays quiet initially).
	l.send("web", ch, api.Send{Text: "please ASK"})
	ask := waitAsk("permission")
	cardID := session.AskCardID(asker, ask.RequestID)

	var ap api.Approvals
	l.want(200, "web", "GET", "/v1/internal/approvals", nil, &ap)
	if slices.ContainsFunc(ap.Pending, func(x api.Approval) bool { return x.Session == asker }) {
		t.Fatalf("agent-only approvers should not pop desktop approval before escalate: %+v", ap.Pending)
	}

	// Reviewer is woken with <untrusted-input> and the three allowed actions (never "always").
	var promptText string
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		injs, _ := l.s.st.Injections(reviewer, 20)
		for _, in := range injs {
			var rec struct {
				Text string `json:"text"`
			}
			if json.Unmarshal([]byte(in.Record), &rec) == nil && strings.Contains(rec.Text, cardID) {
				promptText = rec.Text
				break
			}
		}
		if promptText != "" {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("reviewer never received approval injection for %s", cardID)
		}
	}
	if !strings.Contains(promptText, "<untrusted-input>") || !strings.Contains(promptText, "option=allow") || !strings.Contains(promptText, "option=escalate") || strings.Contains(promptText, "option=always") {
		t.Fatalf("unexpected approval prompt: %s", promptText)
	}

	// Self and bystander are refused (403); reviewer is refused on always (both forms) and non-allowlisted options/choices.
	if code := l.answer("agent-in:"+asker, api.CardAnswer{Card: cardID, Option: session.OptionAllow}); code != 403 {
		t.Fatalf("self-approval: %d", code)
	}
	if code := l.answer("agent-in:"+bystander, api.CardAnswer{Card: cardID, Option: session.OptionAllow}); code != 403 {
		t.Fatalf("bystander approval: %d", code)
	}
	if code := l.answer("agent-in:"+reviewer, api.CardAnswer{Card: cardID, Option: session.OptionAlways}); code != 403 {
		t.Fatalf("reviewer always option: %d", code)
	}
	if code := l.sat("agent-in:"+reviewer, "internal/button", map[string]any{"id": cardID + "#always"}, nil); code != 403 {
		t.Fatalf("reviewer #always button: %d", code)
	}
	if code := l.answer("agent-in:"+reviewer, api.CardAnswer{Card: cardID, Option: session.OptionApprove}); code != 403 {
		t.Fatalf("reviewer non-allowlisted option: %d", code)
	}
	if code := l.answer("agent-in:"+reviewer, api.CardAnswer{Card: cardID, Option: session.OptionAllow, Choices: []string{session.OptionAlways}}); code != 403 {
		t.Fatalf("reviewer non-empty choices: %d", code)
	}

	// Reviewer escalates -> ask stays open, appears in human's approvals with escalation detail.
	if code := l.answer("agent-in:"+reviewer, api.CardAnswer{Card: cardID, Option: session.OptionEscalate, Message: "needs human check"}); code != 200 {
		t.Fatalf("reviewer escalate: %d", code)
	}
	l.want(200, "web", "GET", "/v1/internal/approvals", nil, &ap)
	ai := slices.IndexFunc(ap.Pending, func(x api.Approval) bool { return x.Session == asker })
	if ai < 0 || ap.Pending[ai].Ask == nil || ap.Pending[ai].Ask.Escalated == nil || ap.Pending[ai].Ask.Escalated.Name != "@reviewer" || ap.Pending[ai].Ask.Escalated.Reason != "needs human check" {
		t.Fatalf("escalated approval not surfaced to human: %+v", ap.Pending)
	}
	var ns api.Needs
	l.want(200, "web", "GET", "/v1/internal/needs", nil, &ns)
	if ns.EscalatedAt == 0 {
		t.Fatalf("needs.escalatedAt not bumped on escalate")
	}

	// Reviewer approves once -> ask closes and audit record explicitly names @reviewer.
	if code := l.answer("agent-in:"+reviewer, api.CardAnswer{Card: cardID, Option: session.OptionAllow}); code != 200 {
		t.Fatalf("reviewer allow: %d", code)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if m, ok := l.s.ch.ByRef(ch, cardID); ok && m.D.Answer != nil {
			if m.D.Answer.By != memReviewer || m.D.Answer.Name != "@reviewer" || m.D.Answer.Option != session.OptionAllow {
				t.Fatalf("audit record: %+v", m.D.Answer)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("ask audit record not recorded")
		}
	}
	// Wait for asker's turn to finish after reviewer's allow (fake reviewer may hold its own ask from seeing "ASK").
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var st api.SessionState
		l.want(200, "web", "GET", "/v1/internal/sessions/"+asker, nil, &st)
		if st.Status == api.StatusIdle && len(st.Asks) == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("asker not idle after allow: %s %+v", st.Status, st.Asks)
		}
	}

	// Escalation entry is cleared once the ask closes.
	if _, still := l.s.escalatedOf(asker, ask.RequestID); still {
		t.Fatalf("escalated entry leaked after ask closed")
	}

	// 2. Cross-channel isolation: asker joins ch2 (default empty approvers); asks raised in ch2
	// cannot be approved by ch1's reviewer.
	ch2 := l.create(200, "web", api.NewSession{Cwd: atHost(l.work)})
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch2+"/members", api.NewMember{Session: asker}, nil)
	l.send("web", ch2, api.Send{Text: "@" + l.s.ch.ShownIn(ch2, asker) + " please ASK"})
	ask2 := waitAsk("permission")
	card2 := session.AskCardID(asker, ask2.RequestID)
	if code := l.answer("agent-in:"+reviewer, api.CardAnswer{Card: card2, Option: session.OptionAllow}); code != 403 {
		t.Fatalf("reviewer from ch1 approved ask in ch2: %d", code)
	}
	if code := l.answer("web", api.CardAnswer{Card: card2, Option: session.OptionAllow}); code != 200 {
		t.Fatalf("human allowed ch2 ask: %d", code)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var st api.SessionState
		l.want(200, "web", "GET", "/v1/internal/sessions/"+asker, nil, &st)
		if st.Status == api.StatusIdle && len(st.Asks) == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("asker not idle after ch2 allow: %s %+v", st.Status, st.Asks)
		}
	}

	// 3. Question asks are NEVER delegated to agent approvers (403).
	l.send("web", ch, api.Send{Text: "QUESTION"})
	q := waitAsk("question")
	qCard := session.AskCardID(asker, q.RequestID)
	if code := l.answer("agent-in:"+reviewer, api.CardAnswer{Card: qCard, Choices: []string{"0.0", "1.0"}}); code != 403 {
		t.Fatalf("reviewer answered question ask: %d", code)
	}
	if code := l.answer("web", api.CardAnswer{Card: qCard, Choices: []string{"0.0", "1.0"}}); code != 200 {
		t.Fatalf("human answered question ask: %d", code)
	}
}

// Cross-node Link scenario: channel on B with both a far Claude and a far reviewer running on A.
// Configuring approvers on B routes the permission ask to the far reviewer, whose POST
// internal/button flows back via Link and records @farrev in B's channel audit log.
func TestApproversFarClaudeAndLinkAgent(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	rm := pairLink(t, a, b)

	ch := b.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b.work), Text: "first"})
	b.waitReply("web", ch, "ok: first")

	addFar := func(nick string) (sessionID, memberID string) {
		var ms api.ChannelMembers
		b.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: nick}, &ms)
		i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == nick })
		if i < 0 {
			t.Fatalf("far %s not found: %+v", nick, ms.Members)
		}
		return ms.Members[i].Session, ms.Members[i].Member
	}
	farAsker, memAsker := addFar("farclaude")
	farRev, memRev := addFar("farrev")

	// Set farclaude's approver to farrev on B.
	b.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+url.PathEscape(memAsker), api.MemberPatch{Approvers: &[]string{memRev}}, nil)

	b.send("web", ch, api.Send{Text: "@farclaude please ASK"})
	var ask api.Ask
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if st, err := b.s.ss.State(farAsker); err == nil {
			for _, x := range st.Asks {
				if x.Kind == "permission" {
					ask = x
					break
				}
			}
		}
		if ask.RequestID != "" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("no permission ask from farclaude")
		}
	}
	cardID := session.AskCardID(farAsker, ask.RequestID)

	// Wait until farrev on A receives the approval prompt.
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		injs, _ := a.s.st.Injections(farRev, 20)
		if slices.ContainsFunc(injs, func(in store.Injection) bool { return strings.Contains(in.Record, cardID) }) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("farrev on A never received approval prompt for %s", cardID)
		}
	}

	// Keep farrev in an active turn called from B so its ir on A routes to B via toCaller -> linkAgent.
	revShown := b.s.ch.ShownIn(ch, farRev)
	b.send("web", ch, api.Send{Text: "@" + revShown + " HOLD"})
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if c, ok := a.s.route.WorkChannel(farRev); ok && c.Ir != "" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("A keeps no call of B's for farrev")
		}
	}

	// farrev runs POST internal/button on its own Iridium (A), forwarded via toCaller -> linkAgent to B.
	if code := a.answer("agent-in:"+farRev, api.CardAnswer{Card: cardID, Option: session.OptionAllow}); code != 200 {
		t.Fatalf("farrev allow via link: %d", code)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if m, ok := b.s.ch.ByRef(ch, cardID); ok && m.D.Answer != nil {
			if m.D.Answer.By != memRev || m.D.Answer.Name != "@"+revShown {
				t.Fatalf("far audit record: %+v (want %s / @%s)", m.D.Answer, memRev, revShown)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("far ask audit record not recorded on B")
		}
	}
}

// Regression for #931: a local socket agent whose turn origin has no person login (e.g. driven
// for a Link with no LastLogin yet, or last/opener is an app without a login) woken by
// dispatchApprovals (Own: true) must still pass POST /v1/meta and POST /v1/internal/button over
// the local unix socket, while keeping the original cl in Self so permissions are never amplified.
func TestApproversLocalSocketOwnTurn(t *testing.T) {
	t.Parallel()
	for _, tc := range []string{"driven-no-login", "app-origin"} {
		t.Run(tc, func(t *testing.T) {
			t.Parallel()
			l := start(t)
			ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "hi"})
			l.waitReply("web", ch, "ok: hi")
			asker := l.agentOf(ch)

			add := func(nick string) string {
				var ms api.ChannelMembers
				l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: nick}, &ms)
				i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == nick })
				if i < 0 {
					t.Fatalf("%s not found: %+v", nick, ms.Members)
				}
				return ms.Members[i].Session
			}
			reviewer := add("tetsu")
			bystander := add("other")

			// Wait for the async join greetings to settle before setting up the no-login origin.
			for _, sid := range []string{reviewer, bystander} {
				for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
					if injs, _ := l.s.st.Injections(sid, 10); len(injs) > 0 {
						break
					}
					if time.Now().After(end) {
						t.Fatalf("session %s never received join greeting", sid)
					}
				}
			}

			var tok api.Token
			l.want(200, "socket", "POST", "/v1/internal/apps", api.NewApp{Name: "peer"}, &tok)
			setNoLoginOrigin := func(sid string) {
				l.s.turns.mu.Lock()
				delete(l.s.turns.turn, sid)
				delete(l.s.turns.last, sid)
				l.s.turns.mu.Unlock()
				l.s.keepOrigin(originKey(sid), nil)
				if tc == "driven-no-login" {
					if err := l.s.st.Keep(session.DrivenKey+sid, tok.App.ID+"/far-"+sid); err != nil {
						t.Fatalf("keep driven: %v", err)
					}
				} else {
					l.s.noteInput(sid, "", l.s.identity(tok.App.ID, "", "peer"))
				}
			}
			setNoLoginOrigin(reviewer)
			setNoLoginOrigin(bystander)

			memAsker := ident.AgentOf(l.s.self, asker)
			memRev := ident.AgentOf(l.s.self, reviewer)
			l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+url.PathEscape(memAsker), api.MemberPatch{Approvers: &[]string{memRev}}, nil)

			// Trigger a real permission ask so dispatchApprovals wakes reviewer via Own: true.
			l.send("web", ch, api.Send{Text: "@claude please ASK"})
			var ask api.Ask
			for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				var st api.SessionState
				l.want(200, "web", "GET", "/v1/internal/sessions/"+asker, nil, &st)
				for _, a := range st.Asks {
					if a.Kind == "permission" {
						ask = a
						break
					}
				}
				if ask.RequestID != "" {
					break
				}
				if time.Now().After(end) {
					t.Fatalf("no open permission ask: %+v", st.Asks)
				}
			}
			cardID := session.AskCardID(asker, ask.RequestID)

			// Wait until dispatchApprovals delivered the Own: true prompt to reviewer.
			for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				injs, _ := l.s.st.Injections(reviewer, 20)
				if slices.ContainsFunc(injs, func(in store.Injection) bool { return strings.Contains(in.Record, cardID) }) {
					break
				}
				if time.Now().After(end) {
					t.Fatalf("reviewer never received approval prompt for %s", cardID)
				}
			}

			// Exact path used by `ir api POST internal/button` over the local unix socket:
			// POST /v1/meta, then POST /v1/internal/button with the returned Satori headers.
			var metaRaw string
			if code := l.do("agent-in:"+reviewer, "POST", "/v1/meta", map[string]any{}, &metaRaw); code != 200 {
				t.Fatalf("POST /v1/meta over socket failed: %d %s", code, metaRaw)
			}
			// Permissions must remain strictly cl's own (never amplified by host speaker fallback):
			// - undesignated bystander is still 403 on internal/button;
			// - reviewer cannot choose always (403) or patch approvers (403).
			if code := l.answer("agent-in:"+bystander, api.CardAnswer{Card: cardID, Option: session.OptionAllow}); code != 403 {
				t.Fatalf("undesignated bystander must be 403, got %d", code)
			}
			if code := l.answer("agent-in:"+reviewer, api.CardAnswer{Card: cardID, Option: session.OptionAlways}); code != 403 {
				t.Fatalf("reviewer always must be 403, got %d", code)
			}
			l.want(403, "agent-in:"+reviewer, "PATCH", "/v1/internal/channels/"+ch+"/members/"+url.PathEscape(memAsker), api.MemberPatch{Approvers: &[]string{memRev}}, nil)

			// Escalate, then allow once: both succeed over the local unix socket and record audit.
			if code := l.answer("agent-in:"+reviewer, api.CardAnswer{Card: cardID, Option: session.OptionEscalate, Message: "need check"}); code != 200 {
				t.Fatalf("reviewer escalate over socket failed: %d", code)
			}
			if code := l.answer("agent-in:"+reviewer, api.CardAnswer{Card: cardID, Option: session.OptionAllow}); code != 200 {
				t.Fatalf("reviewer allow over socket failed: %d", code)
			}
			for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if m, ok := l.s.ch.ByRef(ch, cardID); ok && m.D.Answer != nil {
					if m.D.Answer.By != memRev || m.D.Answer.Name != "@tetsu" {
						t.Fatalf("audit record: %+v", m.D.Answer)
					}
					break
				}
				if time.Now().After(end) {
					t.Fatal("audit record not recorded")
				}
			}
		})
	}
}
