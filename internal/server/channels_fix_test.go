package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/deliver"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
)

// An agent woken in a channel acts for whoever woke it: its ir has that login's rights, not
// those of whoever its last turn was for; the channel's first agent, not woken, is as it was.
func TestChannelWakeOrigin(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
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
	ch = l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	return l, ch, ms.Members[len(ms.Members)-1].Session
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

// noCalls waits until session id's agent has no call open.
func (l *live) noCalls(id string) {
	l.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		l.s.calls.mu.Lock()
		n := len(l.s.calls.load(id))
		l.s.calls.mu.Unlock()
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
	l.waitSaid("web", ch, " @claude2 ", fmt.Sprintf("ok: #%d: @claude2 when you can", r.Seq))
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
	l.waitSaid("web", ch, " @claude2 ", fmt.Sprintf("ok: #%d: @claude2 once it is back", r.Seq))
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
		if slices.ContainsFunc(all, func(m channel.Message) bool { return m.Author == "agent:"+second && m.D.Final }) || time.Now().After(deadline) {
			break
		}
	}
	var got []string
	for _, m := range all {
		if m.Author != "agent:"+second {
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

// A turn cut short (the agent stopped) closes its calls: the channel is told the agent said
// nothing, and what it says in a later turn, one of another channel (the one made for what a
// person says to it alone), is not said there.
func TestChannelCallClosedWhenCutShort(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	l.ownTurn(second, "its own work HOLD")
	l.running(second)
	// Open while the turn runs, as a message that joined it leaves it.
	l.s.calls.add(second, called{Channel: ch, Seq: 1, Input: "0190a7c0-0000-7000-8000-000000000001"})
	l.want(200, "web", "POST", "/v1/internal/sessions/"+second+"/stop", nil, nil)
	l.waitSaid("web", ch, "@claude2 ", "（#1）")
	l.noCalls(second)
	code, own := l.send("web", second, api.Send{Text: "unrelated"})
	if code != 200 || own.Session == "" || own.Session == ch || own.Session == second {
		t.Fatalf("send to the second after the stop: %d %+v", code, own)
	}
	l.waitReply("web", own.Session, "ok: unrelated")
	time.Sleep(200 * time.Millisecond)
	for _, m := range l.said("web", ch) {
		if strings.Contains(m, "unrelated") {
			t.Errorf("a later turn's reply said in the channel: %s", m)
		}
	}
}

// Calls kept from before a restart whose turn ended unheard are closed by the next turn's
// start; one whose message still waits in the queue stays open.
func TestCallsOldClosed(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	l.s.calls.add(second, called{Channel: ch, Seq: 1, Input: "0190a7c0-0000-7000-8000-000000000002"})
	// As a new process reads them.
	l.s.calls.of = nil
	l.s.calls.open()
	// A turn of another channel: the one made for what a person says to it alone.
	code, own := l.send("web", second, api.Send{Text: "a new turn"})
	if code != 200 || own.Session == "" || own.Session == ch || own.Session == second {
		t.Fatalf("send: %d %+v", code, own)
	}
	l.waitReply("web", own.Session, "ok: a new turn")
	l.waitSaid("web", ch, "@claude2 ", "（#1）")
	for _, m := range l.said("web", ch) {
		if strings.Contains(m, "a new turn") {
			t.Errorf("a later turn's reply said in the channel: %s", m)
		}
	}
}

// seenOf is how far session id's agent has been given channel ch.
func (l *live) seenOf(ch, id string) int64 {
	l.t.Helper()
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	for _, m := range ms.Members {
		if m.Session == id {
			return m.Seen
		}
	}
	l.t.Fatalf("%s is not in %s", id, ch)
	return 0
}

// A reply said for an agent stays said when it cannot be passed on: after too many agents in a
// row the channel has it and a line that it was not passed on, not a line that the agent said
// nothing.
func TestChannelRelayStopped(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	first := l.memberIDs(ch)[0]
	// One line of agents: a person calls the second alone, into a turn of its own that runs,
	// naming someone nobody is called yet; the channel's first agent takes that name meanwhile.
	// The fake agents echo: the second's reply names the first, whose echo names the second...
	at, helper := []api.Trigger{}, "helper"
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+first, api.MemberPatch{On: &at}, nil)
	l.ownTurn(second, "its own work WAIT")
	l.running(second)
	code, r := l.send("web", ch, api.Send{Text: "@claude2 ask @helper back"})
	if code != 200 || r.Queued {
		t.Fatalf("send: %d %+v", code, r)
	}
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+first, api.MemberPatch{Nick: &helper}, nil)
	all := l.waitSaid("web", ch, "iridium", "已暂停 #")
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
	l.waitSaid("web", ch, "iridium", fmt.Sprintf("已继续 #%d", seq))
	l.want(409, "web", "POST", "/v1/internal/channels/"+ch+"/continue", api.Read{Seq: seq}, nil)
}

// An agent stops another agent's turn in a channel they are both in, naming it by its nick.
func TestInterruptPeerByNick(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	l.want(200, "agent-in:"+second, "POST", "/v1/internal/sessions/claude/interrupt", nil, nil)
	l.want(200, "agent-in:"+second, "POST", "/v1/internal/sessions/@claude/interrupt", nil, nil)
	first := l.memberIDs(ch)[0]
	if id := l.s.peerByNick(caller{session: second}, "claude"); id != first {
		t.Errorf("claude is %q, not the channel's first agent %s", id, first)
	}
	if id := l.s.peerByNick(caller{session: second}, "nobody"); id != "" {
		t.Errorf("nobody is %q", id)
	}
}

// The count of agents passing a message on is a channel's, begun anew by a person speaking in
// it: nothing of one channel's run counts in another, nor outlives its run.
func TestChainsByChannel(t *testing.T) {
	var c chains
	lk := c.person("ch1", "me")
	c.pass("ch1", "a", link{epoch: lk.epoch, hop: 3})
	if got := c.of("ch1", "a"); got.hop != 3 || got.origin != "me" {
		t.Errorf("as passed: %+v", got)
	}
	c.pass("ch1", "a", link{epoch: lk.epoch, hop: 1})
	if got := c.of("ch1", "a"); got.hop != 3 {
		t.Errorf("a shorter line shortened the count: %+v", got)
	}
	if got := c.of("ch2", "a"); got.hop != 0 {
		t.Errorf("one channel's count in another: %+v", got)
	}
	next := c.person("ch1", "you")
	if got := c.of("ch1", "a"); got.hop != 0 || got.origin != "you" || got.epoch != next.epoch {
		t.Errorf("after a person spoke: %+v", got)
	}
	// Turns of words alone count as idle, one with a tool called begins that anew.
	from := deliver.From{Session: "a"}
	if got := c.reach(from, link{hop: 2, idle: 2}); got.hop != 3 || got.idle != 3 {
		t.Errorf("words alone: %+v", got)
	}
	c.saw(session.Notice{Kind: session.NoticeTool, Session: "a"})
	if got := c.reach(from, link{hop: 2, idle: 2}); got.hop != 3 || got.idle != 0 {
		t.Errorf("a tool called: %+v", got)
	}
	c.saw(session.Notice{Kind: session.NoticeTurnStart, Session: "a"})
	if got := c.reach(from, link{hop: 2, idle: 2}); got.idle != 3 {
		t.Errorf("a new turn, no tool yet: %+v", got)
	}
	// What was on its way as the person spoke belongs to the run that is over.
	c.pass("ch1", "a", link{epoch: lk.epoch, hop: 4})
	if got := c.of("ch1", "a"); got.hop != 0 {
		t.Errorf("a pass of the run before counted: %+v", got)
	}
}

// An agent's place in a channel moves as far as what it was given, no further: what its ir was
// refused with is not lost, and what is said while its turn runs is not marked read by the
// reply said for it.
func TestChannelSeenOnlyWhatWasGiven(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	first := l.memberIDs(ch)[0]
	code, r := l.send("web", ch, api.Send{Text: "plain words"})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: plain words", r.Seq))
	// Refused (no such message to answer): what it has not seen is not given, so not read.
	l.wantSat(400, "agent-in:"+second, "message.create", map[string]any{"channel_id": ch, "content": `<quote id="99999"/>no such`}, nil)
	if seen := l.seenOf(ch, second); seen != 0 {
		t.Errorf("a refused send moved its place to %d", seen)
	}
	var raw string
	l.wantSat(200, "agent-in:"+second, "message.create", map[string]any{"channel_id": ch, "content": "now"}, &raw)
	if !strings.Contains(raw, "plain words") {
		t.Errorf("what it had not seen did not come back with the send: %s", raw)
	}

	// Its turn runs; it is called into it; someone speaks meanwhile (to nobody: the channel's
	// first agent takes only what names it); its reply is said for it.
	at := []api.Trigger{}
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+first, api.MemberPatch{On: &at}, nil)
	l.ownTurn(second, "its own work WAIT")
	l.running(second)
	code, call := l.send("web", ch, api.Send{Text: "@claude2 join in"})
	if code != 200 || call.Queued {
		t.Fatalf("a message joining its turn: %d %+v", code, call)
	}
	// Another agent speaks meanwhile (without @ing claude2, so neither woken nor overheard).
	var betweenMsgs []satori.Message
	l.wantSat(200, "agent-in:"+first, "message.create", map[string]any{"channel_id": ch, "content": "said meanwhile"}, &betweenMsgs)
	var betweenSeq int64
	if len(betweenMsgs) > 0 {
		betweenSeq, _ = strconv.ParseInt(betweenMsgs[0].ID, 10, 64)
	}
	if betweenSeq == 0 {
		t.Fatalf("send meanwhile: %+v", betweenMsgs)
	}
	l.waitSaid("web", ch, " @claude2 ", fmt.Sprintf("ok: #%d: @claude2 join in", call.Seq))
	l.noCalls(second)
	if seen := l.seenOf(ch, second); seen >= betweenSeq {
		t.Errorf("read to %d by the reply said for it; said meanwhile is %d, never given", seen, betweenSeq)
	}
	code, next := l.send("web", ch, api.Send{Text: "@claude2 once more"})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	l.waitSaid("web", second, fmt.Sprintf("ok: #%d: @claude2 once more", next.Seq), "]: said meanwhile\n")
}

// An agent subscribed to every person: a message refused wakes nobody, the next said wakes it.
func TestChannelRecvAfterRefusal(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	l.want(200, "web", "PUT", "/v1/internal/channels/"+ch+"/people", api.People{People: []string{"*"}}, nil)
	every := onFrom("*")
	l.want(200, "agent-in:"+second, "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+second, api.MemberPatch{On: &every}, nil)
	// A guest the channel was not given to names it: refused.
	if code := l.satAs(l.addGuest("pad"), "message.create", map[string]any{"channel_id": ch, "_data": map[string]any{"text": "@claude for you"}}, nil); code == 200 {
		t.Fatalf("a guest that does not enter the channel names it: %d", code)
	}
	code, r := l.send("web", ch, api.Send{Text: "the next one said"})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	l.waitSaid("web", second, fmt.Sprintf("ok: #%d: the next one said", r.Seq))
}

// A session cleared goes on as a new one: that one is in the channels the old was in, under
// its nick; the old one, in the archive, is in none and is given nothing. Cleared where it is
// the one agent: the channel made for what a person says to it alone (among several, /clear is
// words).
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
	// A turn in the channel made for what is said to it alone: something to clear, and a channel
	// it is the one agent of.
	code, own := l.send("web", second, api.Send{Text: "work"})
	if code != 200 || own.Session == "" || own.Session == ch || own.Session == second {
		t.Fatalf("send to the second: %d %+v", code, own)
	}
	l.waitReply("web", own.Session, "ok: work")
	// Words of its in the channel before the clear.
	code, br := l.send("web", ch, api.Send{Text: "@claude2 before"})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	before := fmt.Sprintf("ok: #%d: @claude2 before", br.Seq)
	l.waitSaid("web", ch, " @claude2 ", before)
	l.idle(second)
	// Its own command, given to the session itself: no channel is made for it, and the answer
	// names the session it goes on in.
	code, r := l.send("web", second, api.Send{Text: "/clear"})
	if code != 200 || !r.Command {
		t.Fatalf("clear: %d %+v", code, r)
	}
	next := called(ch, "claude2")
	if next == "" || next == second || r.Session != next {
		t.Fatalf("@claude2 after the clear is %q (the old session %s, the answer %+v): %+v", next, second, r, agents(ch))
	}
	// Its words from before are the member's as it is now: the new session's, under its nick.
	var page satori.BidiList[satori.Message]
	l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch, "limit": 200}, &page)
	found := false
	for _, m := range page.Data {
		if strings.Contains(m.Content, before) {
			found = true
			if m.User == nil || m.User.ID != "agent:"+next || m.User.Nick != "claude2" {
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
	if in := agents(own.Session); len(in) != 1 || in[next] == "" {
		t.Errorf("the agents of the channel it was cleared in: %+v, want the new session %s alone", in, next)
	}
	if got := l.s.ch.In(second); len(got) != 0 {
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
	l.waitSaid("web", ch, " @claude2 ", fmt.Sprintf("ok: #%d: @claude2 still there", sr.Seq))
	if p := l.page("web", second); len(p.Blocks) > 4 {
		t.Errorf("the old session was given more: %+v", p.Blocks)
	}

	// The channel's first agent cleared: the channel stays, the new session in it under its nick.
	l.idle(first)
	code, r = l.send("web", first, api.Send{Text: "/clear"})
	if code != 200 || !r.Command || r.Session == "" || r.Session == ch || r.Session == first {
		t.Fatalf("clear of the channel's first: %d %+v", code, r)
	}
	if in, now := agents(ch), called(ch, "claude"); now == "" || now == first || in[next] != "claude2" || len(in) != 2 {
		t.Errorf("the channel's agents after its first was cleared: %+v (@claude is %q, the old session %s)", in, now, first)
	}
}

// idle waits until session id's agent is in no turn.
func (l *live) idle(id string) {
	l.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var st api.SessionState
		if l.do("web", "GET", "/v1/internal/sessions/"+id, nil, &st); st.Status == api.StatusIdle && len(st.Queue) == 0 {
			return
		}
		if time.Now().After(deadline) {
			l.t.Fatalf("%s is not idle: %+v", id, st.Session)
		}
	}
}

// An agent whose session is in the archive is given nothing and holds no place among the
// channel's agents; shown again, it is as it was.
func TestChannelArchivedAgentPassedOver(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	first := l.memberIDs(ch)[0]
	l.wantSat(200, "web", "channel.delete", map[string]any{"channel_id": second}, nil)
	if list, _ := l.s.agentsOf(ch); len(list) != 1 || list[0].Session != first {
		t.Fatalf("the agents messages go to: %+v", list)
	}
	code, r := l.send("web", ch, api.Send{Text: "@claude2 are you there"})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	time.Sleep(300 * time.Millisecond)
	if p := l.page("web", second); len(p.Blocks) != 0 {
		t.Errorf("an archived agent was given: %+v", p.Blocks)
	}
	if !l.s.counts(ch, first) || l.s.counts(ch, second) {
		t.Errorf("which count: the first %v, the archived %v", l.s.counts(ch, first), l.s.counts(ch, second))
	}
	_ = r
}

// One that does not join keeps its nick and is not marked as started for the channel.
func TestChannelJoinRolledBack(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	agent := l.agentOf(ch)
	other := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "other"})
	l.waitReply("web", other, "ok: other")
	// A session there is that does not join (what it would receive is no such thing): the nick
	// asked for it is not set.
	var raw string
	if code := l.do("web", "POST", "/v1/internal/channels/"+other+"/members", api.NewMember{Session: agent, Nick: "newname", On: onFrom("bogus")}, &raw); code != 422 {
		t.Fatalf("a session joining to receive no such thing: %d %s", code, raw)
	}
	if nick := l.s.ch.Nick(agent); nick == "newname" || nick == "" {
		t.Errorf("the nick of one that did not join: %q", nick)
	}
	if ids := l.memberIDs(other); slices.Contains(ids, agent) {
		t.Errorf("it joined all the same: %v", ids)
	}
}

// Among several agents words that merely begin with a slash are said in the channel and reach
// whom they name. A command goes to the agent alone where the channel has one agent.
func TestChannelSlashWords(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	first := l.memberIDs(ch)[0]
	code, r := l.send("web", ch, api.Send{Text: "/home/x is broken @claude2"})
	if code != 200 || !r.Said || r.Seq == 0 {
		t.Fatalf("words beginning with a slash: %d %+v", code, r)
	}
	l.waitSaid("web", second, fmt.Sprintf("ok: #%d: /home/x is broken @claude2", r.Seq))
	for text, want := range map[string]bool{"/clear": true, "/compact now": true, "/home/x": false, "/ what": false, "/nosuchcommand": false, "plain": false} {
		if got := l.s.m.IsCommand(first, text); got != want {
			t.Errorf("IsCommand(%q) = %v", text, got)
		}
	}
	// A command is the agent's still in a channel of one: not said there, given to it.
	solo := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", solo, "ok: first")
	if code, r = l.send("web", solo, api.Send{Text: "/compact"}); code != 200 || r.Said || r.Input == "" {
		t.Fatalf("a command: %d %+v", code, r)
	}
}

// Two people's channel is seen by exactly the two, whatever folders anyone may see, an app's
// login one of them (the other opened it: an app opens none); the same two asking at once get the
// same one.
func TestDirectSeenByItsTwo(t *testing.T) {
	t.Parallel()
	l := start(t)
	bot := l.newApp("bot")
	if ok, err := l.s.st.AddApprovedLogin(bot.App.ID, "main", "main", time.Now()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	ids := make(chan string, 8)
	for range 8 {
		go func() {
			var out struct {
				Channel string `json:"channel"`
			}
			l.do("socket", "POST", "/v1/internal/dm", map[string]string{"user": bot.App.ID + "/main"}, &out)
			ids <- out.Channel
		}()
	}
	dm := <-ids
	for range 7 {
		if id := <-ids; id != dm || id == "" {
			t.Fatalf("the same two at once: %q and %q", dm, id)
		}
	}
	listed := func(as string) bool {
		var page satori.List[satori.Channel]
		l.wantSat(200, as, "channel.list", map[string]any{"guild_id": "loose"}, &page)
		for _, ss := range l.sessions(as) {
			if ss.ID == dm {
				return true
			}
		}
		return false
	}
	// Its two: the Bot's login, which no other channel names, and the host.
	var ms api.ChannelMembers
	if code := l.asLogin(bot.Token, "main", "GET", "/v1/internal/channels/"+dm+"/members", nil, &ms); code != 200 || !ms.Joined || len(ms.Members) != 2 {
		t.Errorf("one of the two, named nowhere else: %d %+v", code, ms)
	}
	if code := l.sat(bot.Token, "message.create", map[string]any{"channel_id": dm, "content": "hello"}, nil); code != 200 {
		t.Errorf("one of the two speaks: %d", code)
	}
	if !listed(bot.Token) || !listed("socket") {
		t.Errorf("listed to its two: the Bot %v, the host %v", listed(bot.Token), listed("socket"))
	}
	// Anyone else: not there (the host sees every other channel, TestDirect).
	other := l.newApp("other").Token
	if code := l.asLogin(other, "", "GET", "/v1/internal/channels/"+dm+"/members", nil, nil); code != 422 {
		t.Errorf("one who is not of the two reads its members: %d", code)
	}
	if code := l.sat(other, "message.list", map[string]any{"channel_id": dm}, nil); code == 200 {
		t.Errorf("one who is not of the two reads it: %d", code)
	}
	if listed(other) {
		t.Errorf("listed to one who is not of the two")
	}
	if l.s.seenBy(caller{Identity: localIdentity}, api.Session{ID: "no-dm"}) != true || l.s.seenBy(caller{Identity: gate.Identity{App: "x", Login: "y"}}, api.Session{ID: dm}) {
		t.Errorf("seenBy")
	}
}

// What a channel gave an agent is found by the input it was given as, not by reading the
// channel out of the words: a channel whose name has a quote in it is forwarded as any.
func TestChannelRelayByInput(t *testing.T) {
	t.Parallel()
	l := start(t)
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": `the "odd" one`}, "_data": map[string]any{"cwd": l.work}}, &made)
	ch := made.ID
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	agent, nick := ms.Members[len(ms.Members)-1].Session, ms.Members[len(ms.Members)-1].Nick
	code, r := l.send("web", ch, api.Send{Text: "@" + nick + " look"})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	l.waitSaid("web", agent, fmt.Sprintf("ok: #%d: @%s look", r.Seq, nick))
	var rec satori.BidiList[satori.Message]
	l.wantSat(200, "web", "internal/block.list", map[string]any{"channel_id": agent}, &rec)
	found := false
	for _, m := range rec.Data {
		found = found || strings.Contains(m.Content, `<iridium:relay channel="`+ch+`"`) && strings.Contains(m.Content, "<message forward>")
	}
	if !found {
		t.Errorf("not forwarded as the channel's: %+v", rec.Data)
	}
}

// What an agent says with ir, and what is said for it, is an agent's words in the channel
// (kind "said": told as progress, or reply when said for it at its turn's end), and is given
// to whom it names once.
func TestChannelAgentWordsAreSaid(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	first := l.memberIDs(ch)[0]
	var sent []satori.Message
	l.wantSat(200, "agent-in:"+second, "message.create", map[string]any{"channel_id": ch, "content": "over to @claude"}, &sent)
	l.waitSaid("web", ch, "@claude ", "ok: #"+sent[0].ID+": over to @claude")
	l.idle(first)
	n := 0
	for _, b := range l.page("web", first).Blocks {
		if b.Kind == api.BlockKindUser && strings.HasPrefix(b.Text, "#"+sent[0].ID+": ") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("what it sent was given to the one it names %d times", n)
	}
	code, r := l.send("web", ch, api.Send{Text: "@claude2 answer (no names)"})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	reply := fmt.Sprintf("ok: #%d: @claude2 answer", r.Seq)
	l.waitSaid("web", ch, " @claude2 ", reply)
	// The fake agents echo what they are given, names and all: their answers may call one another
	// once more, a turn going on as this looks (the second's "ok: #<n>: ok: …", not yet its
	// reply). Only those above are looked at.
	kinds := map[string]string{}
	all, err := l.s.ch.Between(ch, 0, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range all {
		if m.Author == "agent:"+second {
			k := m.Kind
			if m.D.Final {
				k += " final"
			}
			if m.D.Sent {
				k += " sent"
			}
			switch {
			case m.Text == "over to @claude":
				kinds["over to @claude"] = k
			case strings.HasPrefix(m.Text, reply):
				kinds["ok"] = k
			}
		}
	}
	if kinds["over to @claude"] != "said sent" || kinds["ok"] != "said final sent" {
		t.Errorf("the kinds of what the second agent said: %+v", kinds)
	}
	var page satori.BidiList[satori.Message]
	l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch, "limit": 200}, &page)
	listed := 0
	for _, m := range page.Data {
		raw, _ := json.Marshal(m.Data)
		if m.User.Nick == "claude2" && strings.HasPrefix(m.Content, reply) {
			listed++
		}
		switch {
		case m.ID == sent[0].ID && !strings.Contains(string(raw), `"kind":"progress"`):
			t.Errorf("what it sent with ir as listed: %s", raw)
		case m.User.Nick == "claude2" && strings.HasPrefix(m.Content, reply) && !strings.Contains(string(raw), `"kind":"reply"`):
			t.Errorf("what was said for it as listed: %s", raw)
		}
	}
	if listed != 1 {
		t.Errorf("its reply listed %d times", listed)
	}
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
		l.want(200, as, "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+second, api.MemberPatch{Nick: &nick}, nil)
		// Another's session is not an agent's to archive.
		l.want(403, as, "DELETE", "/v1/internal/channels/"+ch+"/members/agent:"+second+"?archive=1", nil, nil)
	}
	// A guest the channel was not given to sees neither the channel nor the session: it renames
	// neither.
	other := "bots"
	if code := l.asLogin(l.s.webToken, l.addGuest("pad"), "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+second, api.MemberPatch{Nick: &other}, nil); code == 200 {
		t.Errorf("a nick set by one that does not enter the channel: %d", code)
	}
	if got := l.s.ch.Nick(second); got != "renamed" {
		t.Errorf("its nick: %q", got)
	}
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+second, api.MemberPatch{Nick: &nick}, nil)
	// People are not removed one by one.
	l.want(400, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/*", nil, nil)
	if !l.s.ch.Has(ch, "anyone", "at all") {
		t.Errorf("everyone was taken out")
	}
	// An agent of the channel takes an agent out, itself too (kumo, 2026-12-04); once out of it,
	// it is not one of the channel's any more.
	var ms api.ChannelMembers
	l.want(200, "agent-in:"+second, "DELETE", "/v1/internal/channels/"+ch+"/members/agent:"+second, nil, &ms)
	for _, m := range ms.Members {
		if m.Session == second {
			t.Fatalf("still a member: %+v", ms)
		}
	}
	l.want(403, "agent-in:"+second, "DELETE", "/v1/internal/channels/"+ch+"/members/agent:"+second, nil, nil)
}

// A channel of one agent: what wakes it is as among several (its subscriptions); what did not
// is given with what next does, as what it has not read of the channel, and it has read to the
// end then.
func TestReadsOfOneAgent(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	agent := l.agentOf(ch)
	at := []api.Trigger{}
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+agent, api.MemberPatch{On: &at}, nil)
	code, more := l.send("web", ch, api.Send{Text: "more"})
	if code != 200 {
		t.Fatalf("send: %d", code)
	}
	// Only @ now (kumo, 2026-11-23: a set of one agent's was not minded): not given, so not read.
	time.Sleep(200 * time.Millisecond)
	if seen := l.seenOf(ch, agent); seen >= more.Seq {
		t.Errorf("read to %d with nothing given; what did not wake it is %d", seen, more.Seq)
	}
	if n := l.count(ch, "more"); n != 1 {
		t.Errorf("words that do not wake it are in the channel %d times, answered or not said", n)
	}
	// Given with what names it next.
	_, and := l.send("web", ch, api.Send{Text: "@claude and"})
	l.waitSaid("web", ch, fmt.Sprintf("ok: #%d: @claude and", and.Seq), "]: more\n")
	var reads api.ChannelReads
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/reads", nil, &reads)
	if len(reads.Readers) != 1 || reads.Readers[0].Seq != reads.End || reads.End < 4 {
		t.Errorf("reads: %+v", reads)
	}
}

// A page at the host (the local page, a tool through the socket) is Iridium itself: not among
// who is looking at a channel, as it is not among its readers; a person on ir_web is.
func TestViewersNotHost(t *testing.T) {
	t.Parallel()
	l := start(t)
	done := l.s.viewing(caller{Identity: localIdentity}, "ch")
	if v := l.s.viewersOf("ch"); len(v) != 0 {
		t.Errorf("the host looking: %+v", v)
	}
	done()
	web := l.s.viewing(caller{Identity: gate.Identity{App: gate.WebApp, Login: "u1", Name: "u1"}}, "ch")
	if v := l.s.viewersOf("ch"); len(v) != 1 || v[0].Member != "ir_web/u1" && !strings.HasSuffix(v[0].Member, "/u1") {
		t.Errorf("a person looking: %+v", v)
	}
	web()
	if v := l.s.viewersOf("ch"); len(v) != 0 {
		t.Errorf("gone: %+v", v)
	}
}

// One called in a channel and stopped by a person before it said anything there: its line says
// it was stopped, not that it said nothing (otae-c, 2026-11-29).
func TestChannelStoppedNotSilent(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	if code, r := l.send("web", ch, api.Send{Text: "@claude2 HOLD"}); code != 200 || r.Seq == 0 {
		t.Fatalf("calling it: %d %+v", code, r)
	}
	l.running(second)
	l.want(200, "web", "POST", "/v1/internal/sessions/"+second+"/interrupt", nil, nil)
	l.waitSaid("web", ch, "iridium", "@claude2 已被 Iridium 停止")
	if n := l.count(ch, "无回复"); n != 0 {
		t.Errorf("stopped told as said nothing %d times", n)
	}
	// Its next turn, not stopped and silent: said nothing, as before.
	l.send("web", ch, api.Send{Text: "@claude2 again (say nothing)"})
	l.waitSaid("web", ch, "iridium", "@claude2 无回复")
}

// One called in a channel whose turn failed, as its agent told it (every agent but Claude, whose
// record says): the channel is told why, and its own channel has its error line (otae-c,
// 2026-11-29: dsh, pi stopped with no word of why).
func TestChannelTurnFailedTold(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	if code, r := l.send("web", ch, api.Send{Text: "@claude2 HOLD"}); code != 200 || r.Seq == 0 {
		t.Fatalf("calling it: %d %+v", code, r)
	}
	l.running(second)
	l.s.sat.Notice(session.Notice{Session: second, Kind: session.NoticeTurnEnd, Failed: "401 Unauthorized: invalid api key"})
	l.waitSaid("web", ch, "iridium", "@claude2 出错：认证失败")
	l.waitSaid("web", second, "401 Unauthorized: invalid api key")
}

// People spelled another way are not news: one login gathered into everyone (or its app's all)
// is still in, not removed (kumo, 2026-12-04: "全体成员，已移出：Ir-Web（kumo）").
func TestPeopleGatheredNotRemoved(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "socket", api.NewSession{Cwd: l.work})
	people := func(p ...string) *channel.Event {
		t.Helper()
		l.want(200, "socket", "PUT", "/v1/internal/channels/"+ch+"/people", api.People{People: p}, nil)
		last, _ := l.s.ch.Get(ch, l.s.ch.End(ch))
		if last.Kind != channel.KindNote || last.D.Event == nil || last.D.Event.Type != "people" {
			t.Fatalf("after %v, the channel's line: %+v", p, last.ChannelMessage)
		}
		return last.D.Event
	}
	people("ir_web/kumo", "bot/main")
	if ev := people("*"); !ev.Everyone || len(ev.Removed) > 0 || len(ev.Added) > 0 {
		t.Errorf("everyone: %+v", ev)
	}
	if ev := people("bot/*", "ir_web/kumo"); ev.Everyone || len(ev.Removed) > 0 || len(ev.Added) > 0 {
		t.Errorf("from everyone to some: %+v", ev)
	}
	if ev := people("ir_web/kumo"); !slices.Equal(ev.Removed, []string{"bot/*"}) || len(ev.Added) > 0 {
		t.Errorf("an app's all gone: %+v", ev)
	}
}

// An agent as a Satori user: its name is what it is called by (its nick, Claude-1b31 till it
// gives itself one), what it runs as in _data.runs, never in its name (kumo, 2026-12-04).
func TestAgentUserName(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	agent := l.agentOf(ch)
	var u satori.User
	l.wantSat(200, "web", "user.get", map[string]any{"user_id": "agent:" + agent}, &u)
	if u.Name == "" || u.Name != u.Nick || u.XData == nil || u.XData.Runs == "" || u.XData.Runs == u.Name {
		t.Fatalf("the agent as a user: %+v %+v", u, u.XData)
	}
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+agent, api.MemberPatch{Nick: ptr("tester")}, nil)
	if l.wantSat(200, "web", "user.get", map[string]any{"user_id": "agent:" + agent}, &u); u.Name != "tester" || u.Nick != "tester" {
		t.Fatalf("named: %+v", u)
	}
}
