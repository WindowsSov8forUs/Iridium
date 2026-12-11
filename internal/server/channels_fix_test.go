package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
)

// An agent woken in a channel acts for whoever woke it: its ir has that login's rights, not
// those of whoever its last turn was for; the channel's first agent, not woken, is as it was.
func TestChannelWakeOrigin(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	second := ms.Members[len(ms.Members)-1].Session
	if o, ok := l.s.originOf(second); !ok || !o.Host() {
		t.Fatalf("the second agent's turn before anyone woke it: %+v %v", o, ok)
	}
	tok := l.newApp("bot")
	bot := tok.Token
	l.nameIn(ch, tok.App.ID)
	code, r := l.send(bot, ch, api.Send{Text: "@claude2 from the bot"})
	if code != 200 {
		t.Fatalf("the bot names the second agent: %d %+v", code, r)
	}
	l.waitSaid("web", second, "from the bot")
	if o, ok := l.s.originOf(second); !ok || o.Host() || o.App == "" {
		t.Errorf("the woken agent's turn is for %+v, not the bot", o)
	}
	if o, ok := l.s.originOf(first); !ok || !o.Host() {
		t.Errorf("the channel's first agent, not woken, is now for %+v", o)
	}
}

// two is a channel of two agents: the one it was made with (l.memberIDs(ch)[0], @claude, woken
// by what its maker says), and a second one in it by a subscription (@claude2).
func two(t *testing.T) (l *live, ch, second string) {
	t.Helper()
	l = start(t)
	ch = l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	return l, ch, ms.Members[len(ms.Members)-1].Session
}

// callIn says text to session id's agent in a channel of its own made now, with it a member
// woken by every person's words: a turn of it called elsewhere. The channel, what was sent.
func (l *live) callIn(as, id, text string) (string, api.SendReply) {
	l.t.Helper()
	ch := l.create(200, as, api.NewSession{Cwd: atHost(l.work)})
	l.want(200, as, "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Session: id, On: channel.EveryoneOn}, nil)
	code, sent := l.send(as, ch, api.Send{Text: text})
	if code != 200 {
		l.t.Fatalf("said in %s: %d %+v", ch, code, sent)
	}
	return ch, sent
}

// running waits until session id's agent is in a turn.
func (l *live) running(id string) {
	l.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var st api.SessionState
		if l.do("web", "GET", "/v1/internal/sessions/"+id, nil, &st); st.Status == api.StatusRunning {
			return
		}
		if time.Now().After(deadline) {
			l.t.Fatalf("no turn in %s", id)
		}
	}
}

// reopenCalls reads the calls from the store as a new process does.
func (l *live) reopenCalls() {
	l.s.route.Reopen()
}

// noCalls waits until session id's agent has no call open.
func (l *live) noCalls(id string) {
	l.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		n := len(l.s.route.Open(id))
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			l.t.Fatalf("%s has %d calls open still", id, n)
		}
	}
}

// ownTurn gives session id's agent words outside every channel, through the manager: a turn no
// channel called it for, as a line of Iridium's own to an agent begins one. A person's words
// begin none any more: said to a session, they are said in a channel made for it (channelFor).
// A call of a channel joins such a turn; it waits for one another channel began
// (elsewhere_test.go).
func (l *live) ownTurn(id, text string) {
	l.t.Helper()
	if _, _, err := l.s.m.SendWith(context.Background(), id, text, session.From(gate.HostID, "Iridium"), true); err != nil {
		l.t.Fatalf("words for %s alone: %v", id, err)
	}
}

// A call waits for the turn that takes its message. Sent while the agent is in a turn of its
// own, the message joins that turn (kumo, 2026-11-19: nothing waits for a turn's end): the call
// is answered by it, what the agent writes from then on said in the channel as it writes it.
// Refused for its quota, the agent is not waited for: the next message goes to it at once.
func TestChannelCallWaitsForItsTurn(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	l.ownTurn(second, "its own work WAIT")
	l.running(second)
	code, r := l.send("web", ch, api.Send{Text: "@claude2 when you can"})
	if code != 200 || r.Queued {
		t.Fatalf("a message for a busy agent: %d %+v", code, r)
	}
	l.waitSaid("web", ch, " @claude2 ", fmt.Sprintf("ok: #%d: <at name=\"claude2\"/> when you can", r.Seq))
	l.noCalls(second)
	l.idle(second)

	l.ownTurn(second, "more of its own QUOTA")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var st api.SessionState
		if l.do("web", "GET", "/v1/internal/sessions/"+second, nil, &st); st.Status != api.StatusRunning && st.Last != nil && st.Last.Text == "You've hit your limit" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not refused for its quota")
		}
	}
	code, r = l.send("web", ch, api.Send{Text: "@claude2 once it is back"})
	if code != 200 || r.Queued {
		t.Fatalf("a message for an agent out of quota: %d %+v", code, r)
	}
	l.waitSaid("web", ch, " @claude2 ", fmt.Sprintf("ok: #%d: <at name=\"claude2\"/> once it is back", r.Seq))
	for _, m := range l.said("web", ch) {
		if strings.Contains(m, "hit your limit") || strings.Contains(m, "more of its own") {
			t.Errorf("another turn's reply said in the channel: %s", m)
		}
	}
	l.noCalls(second)
}

// What an agent called in a channel writes is said there as it writes it, as in a chat: its
// words before a tool call as they come, its last ones as its turn's reply (kumo, 2026-11-17:
// an agent said where it stood, worked on, and its answer never reached the channel).
func TestChannelAnswerAsWritten(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	code, r := l.send("web", ch, api.Send{Text: "@claude2 look FASTSTREAM"})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	l.waitSaid("web", ch, " @claude2 ", "That is all of it.")
	// There as it is written; its turn's reply once the turn has ended.
	var all []channel.Message
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		var err error
		if all, err = l.s.ch.Between(ch, r.Seq, 0, 200); err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(all, func(m channel.Message) bool { return m.Author == ident.AgentOf(l.s.self, second) && m.D.Final }) || time.Now().After(deadline) {
			break
		}
	}
	var got []string
	for _, m := range all {
		if m.Author != ident.AgentOf(l.s.self, second) {
			continue
		}
		k := "progress"
		if m.D.Final {
			k = "reply"
		}
		first, _, _ := strings.Cut(m.Text, "\n")
		got = append(got, k+": "+first)
	}
	if want := []string{"progress: Looking at how the list is drawn first.", "reply: Here is what I found."}; !slices.Equal(got, want) {
		t.Errorf("what it wrote, as said in the channel: %q, want %q", got, want)
	}
	l.noCalls(second)
	for _, m := range l.said("web", ch) {
		if strings.Contains(m, "无回复（#") {
			t.Errorf("a line that it said nothing: %s", m)
		}
	}
}

// A reply said for an agent stays said when it cannot be passed on: after too many agents in a
// row the channel has it and a line that it was not passed on, not a line that the agent said
// nothing.
func TestChannelRelayStopped(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	first := l.memberIDs(ch)[0]
	// One line of agents: a person calls the second alone, into a turn of its own that runs,
	// naming someone nobody is called yet (<at name/>: a plain @ in an agent's echo calls no one);
	// the channel's first agent takes that name meanwhile. The fake agents echo: the second's
	// reply names the first, whose echo names the second...
	at, helper := []api.Trigger{}, "helper"
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, first), api.MemberPatch{On: &at}, nil)
	l.ownTurn(second, "its own work WAIT")
	l.running(second)
	code, r := l.send("web", ch, api.Send{Text: `@claude2 ask <at name="helper"/> back`})
	if code != 200 || r.Queued {
		t.Fatalf("send: %d %+v", code, r)
	}
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, first), api.MemberPatch{Nick: &helper}, nil)
	all := l.waitSaid("web", ch, "event:", "已暂停 #")
	time.Sleep(300 * time.Millisecond)
	all = l.said("web", ch)
	var stoppedAt string
	for _, m := range all {
		if strings.Contains(m, "无回复（#") || strings.Contains(m, "出错：") {
			t.Errorf("a reply that was said is told as none: %s", m)
		}
		if _, rest, ok := strings.Cut(m, "已暂停 #"); ok {
			stoppedAt = strings.TrimSpace(rest)
		}
	}
	// The message not passed on is there, said for the second agent (the fifth in the row).
	if stoppedAt == "" {
		t.Fatalf("no line of what was not passed on:\n%s", strings.Join(all, "\n"))
	}
	found := false
	for _, m := range all {
		found = found || strings.HasPrefix(m, stoppedAt+" @claude2 ok: ")
	}
	if !found {
		t.Errorf("the reply not passed on (#%s) is not in the channel:\n%s", stoppedAt, strings.Join(all, "\n"))
	}
	// A person goes on (继续): said so, once; an agent may not.
	var seq int64
	fmt.Sscan(stoppedAt, &seq)
	l.want(403, "agent-in:"+second, "POST", "/v1/internal/channels/"+ch+"/continue", api.Read{Seq: seq}, nil)
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/continue", api.Read{Seq: seq}, nil)
	l.waitSaid("web", ch, "event:", fmt.Sprintf("已继续 #%d", seq))
	l.want(409, "web", "POST", "/v1/internal/channels/"+ch+"/continue", api.Read{Seq: seq}, nil)
}

// A session cleared goes on as a new one: that one is in the channels the old was in, under
// its nick; the old one, in the archive, is in none and is given nothing. Cleared among several
// by "@nick /clear" (docs/channels.md "命令"): the command its alone, not said there.
func TestChannelClearKeepsMembership(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	first := l.memberIDs(ch)[0]
	// agents are channel id's agents' nicks, by their sessions.
	agents := func(id string) map[string]string {
		t.Helper()
		var ms api.ChannelMembers
		l.want(200, "web", "GET", "/v1/internal/channels/"+id+"/members", nil, &ms)
		in := map[string]string{}
		for _, m := range ms.Members {
			if m.Session != "" {
				in[m.Session] = m.Nick
			}
		}
		return in
	}
	// called is the session called nick in channel id.
	called := func(id, nick string) string {
		t.Helper()
		for session, n := range agents(id) {
			if n == nick {
				return session
			}
		}
		return ""
	}
	// A turn in another channel it is the one agent of: something to clear.
	ownCh, _ := l.callIn("web", second, "work")
	l.waitReply("web", ownCh, "ok: work")
	// Words of its in the channel before the clear.
	code, br := l.send("web", ch, api.Send{Text: "@claude2 before"})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	before := fmt.Sprintf("ok: #%d: <at name=\"claude2\"/> before", br.Seq)
	l.waitSaid("web", ch, " @claude2 ", before)
	l.idle(second)
	// Given to the session itself: no channel, none.
	if code, _ := l.send("web", second, api.Send{Text: "/clear"}); code != 422 {
		t.Fatalf("a command to a session: %d", code)
	}
	// Its own command, named in the channel: not said there, and the answer names the channel.
	code, r := l.send("web", ch, api.Send{Text: "@claude2 /clear"})
	if code != 200 || !r.Command || r.Said || r.Seq != 0 || r.Session != ch {
		t.Fatalf("clear: %d %+v", code, r)
	}
	next := called(ch, "claude2")
	if next == "" || next == second {
		t.Fatalf("@claude2 after the clear is %q (the old session %s, the answer %+v): %+v", next, second, r, agents(ch))
	}
	// Its words from before are the member's as it is now: the new session's, under its nick.
	var page satori.BidiList[satori.Message]
	l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch, "limit": 200}, &page)
	found := false
	for _, m := range page.Data {
		if strings.Contains(m.Content, before) {
			found = true
			if m.User == nil || m.User.ID != ident.AgentOf(l.s.self, next) || m.User.Name != "claude2" {
				t.Errorf("its words from before the clear by %+v, not the new session %s", m.User, next)
			}
		}
	}
	if !found {
		t.Errorf("its words from before the clear are gone")
	}
	if in := agents(ch); in[next] != "claude2" || in[first] != "claude" || len(in) != 2 {
		t.Fatalf("the channel's agents after the clear: %+v (the new session %s, the old %s)", in, next, second)
	}
	if in := agents(ownCh); len(in) != 1 || in[next] == "" {
		t.Errorf("the agents of the channel it was cleared in: %+v, want the new session %s alone", in, next)
	}
	if got := l.s.ch.Of(second); len(got) != 0 {
		t.Errorf("the old session is still in %v", got)
	}
	if sp := l.s.spawnedOf(next); sp == nil || sp.Channel != ch {
		t.Errorf("where the new one was started: %+v", sp)
	}
	// Called by the same name, the new one answers.
	code, sr := l.send("web", ch, api.Send{Text: "@claude2 still there"})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	l.waitSaid("web", ch, " @claude2 ", fmt.Sprintf("ok: #%d: <at name=\"claude2\"/> still there", sr.Seq))
	if p := l.page("web", second); len(p.Blocks) > 4 {
		t.Errorf("the old session was given more: %+v", p.Blocks)
	}

	// The channel's first agent cleared: the channel stays, the new session in it under its nick.
	l.idle(first)
	code, r = l.send("web", ch, api.Send{Text: "@claude /clear"})
	if code != 200 || !r.Command || r.Session != ch {
		t.Fatalf("clear of the channel's first: %d %+v", code, r)
	}
	if in, now := agents(ch), called(ch, "claude"); now == "" || now == first || in[next] != "claude2" || len(in) != 2 {
		t.Errorf("the channel's agents after its first was cleared: %+v (@claude is %q, the old session %s)", in, now, first)
	}
}

// idle waits until session id's agent is in no turn: idle, nothing queued, and nothing given it
// that no turn has begun with yet, as the server follows its turns (origin.go). Idle alone is what
// the agent said last: one just given words is idle till its turn's start is read from it, which
// on a slow runner is after its record has them (TestChannelBare's flake: an app's turn not yet
// begun taken for one over, a person's words then made part of it).
func (l *live) idle(id string) {
	l.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var st api.SessionState
		if l.do("web", "GET", "/v1/internal/sessions/"+id, nil, &st); st.Status == api.StatusIdle && len(st.Queue) == 0 && !l.turnAhead(id) {
			return
		}
		if time.Now().After(deadline) {
			l.t.Fatalf("%s is not idle: %+v", id, st.Session)
		}
	}
}

// turnAhead: the server has a turn of session id going on, or an input given it that no turn has
// begun with yet (origin.go's bookkeeping, from the Manager's notices).
func (l *live) turnAhead(id string) bool {
	l.s.turns.mu.Lock()
	defer l.s.turns.mu.Unlock()
	return l.s.turns.turn[id] != nil || len(l.s.turns.pending[id]) > 0
}

// Who may change a channel's members: a person among its people; an agent of it takes an agent
// out, never changes the people, however its request names itself. A nick, which is the session's everywhere, by whoever may use that
// session; a person is not taken out one by one.
func TestChannelMemberRights(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	l.want(200, "web", "PUT", "/v1/internal/channels/"+ch+"/people", api.People{People: []string{"*"}}, nil)
	// An agent, with or without the agent flag: not the people. A nick it
	// may change: a card is any member's to change (docs/channels.md "资料").
	nick := "renamed"
	for _, as := range []string{"agent-in:" + second, "ir-in:" + second} {
		l.want(403, as, "PUT", "/v1/internal/channels/"+ch+"/people", api.People{People: []string{"*"}}, nil)
		l.want(200, as, "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, second), api.MemberPatch{Nick: &nick}, nil)
		// Another's session is not an agent's to archive.
		l.want(403, as, "DELETE", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, second)+"?archive=1", nil, nil)
	}
	// A guest the channel was not given to sees neither the channel nor the session: it renames
	// neither.
	other := "bots"
	if code := l.asLogin(l.s.webToken, l.addGuest("pad"), "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, second), api.MemberPatch{Nick: &other}, nil); code == 200 {
		t.Errorf("a nick set by one that does not enter the channel: %d", code)
	}
	if got := l.s.ch.ShownIn(ch, second); got != "renamed" {
		t.Errorf("its name there: %q", got)
	}
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, second), api.MemberPatch{Nick: &nick}, nil)
	// People are not removed one by one.
	l.want(400, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/*", nil, nil)
	if !l.s.ch.Has(ch, l.s.personID("anyone")) {
		t.Errorf("everyone was taken out")
	}
	// An agent of the channel takes an agent out, itself too (kumo, 2026-12-04); once out of it,
	// it is not one of the channel's any more.
	var ms api.ChannelMembers
	l.want(200, "agent-in:"+second, "DELETE", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, second), nil, &ms)
	for _, m := range ms.Members {
		if m.Session == second {
			t.Fatalf("still a member: %+v", ms)
		}
	}
	l.want(403, "agent-in:"+second, "DELETE", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, second), nil, nil)
}

// One called in a channel whose turn failed, as its agent told it (every agent but Claude, whose
// record says): the channel is told why (otae-c, 2026-11-29: dsh, pi stopped with no word of
// why).
func TestChannelTurnFailedTold(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	if code, r := l.send("web", ch, api.Send{Text: "@claude2 HOLD"}); code != 200 || r.Seq == 0 {
		t.Fatalf("calling it: %d %+v", code, r)
	}
	l.running(second)
	var c route.Call
	for deadline := time.Now().Add(5 * time.Second); c.Turn == ""; time.Sleep(20 * time.Millisecond) {
		c, _ = l.s.route.WorkChannel(second)
		if time.Now().After(deadline) {
			t.Fatal("its call is bound to no turn")
		}
	}
	l.s.relay.Notice(session.Notice{Session: second, Turn: c.Turn, Kind: session.NoticeTurnEnd, Failed: "401 Unauthorized: invalid api key"})
	l.waitSaid("web", ch, "event:", "@claude2 出错：认证失败")
}
