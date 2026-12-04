package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// listed: channel.list as as reads it (all: _data.all) has channel id.
func (l *live) listed(as, id string, all bool) bool {
	l.t.Helper()
	body := map[string]any{}
	if all {
		body["_data"] = map[string]any{"all": true}
	}
	var out satori.List[satori.Channel]
	l.wantSat(200, as, "channel.list", body, &out)
	return slices.ContainsFunc(out.Data, func(c satori.Channel) bool { return c.ID == id })
}

// shown are channel id's messages as as reads them with message.list (all: _data.all), each
// "<id> <content>", and each's _data.
func (l *live) shown(as, id string, all bool, q string) ([]string, []satori.LogData) {
	l.t.Helper()
	body := map[string]any{"channel_id": id, "limit": 200}
	data := map[string]any{}
	if all {
		data["all"] = true
	}
	if q != "" {
		data["q"] = q
	}
	body["_data"] = data
	var out satori.BidiList[satori.Message]
	l.wantSat(200, as, "message.list", body, &out)
	var words []string
	var ds []satori.LogData
	for _, m := range out.Data {
		var d satori.LogData
		raw, _ := json.Marshal(m.Data)
		_ = json.Unmarshal(raw, &d)
		words, ds = append(words, m.ID+" "+m.Content), append(ds, d)
	}
	return words, ds
}

// has: one of words has part.
func has(words []string, part string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(w, part) })
}

// saidIn waits until the message of session id's own channel with words part is marked said in
// another channel (docs/relay.md); its number.
func (l *live) saidIn(id, part, there string) string {
	l.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		words, ds := l.shown("web", id, true, "")
		for i, w := range words {
			if strings.Contains(w, part) && ds[i].SaidIn == there {
				n, _, _ := strings.Cut(w, " ")
				return n
			}
		}
		if time.Now().After(deadline) {
			l.t.Fatalf("%q not marked said in %s:\n%s", part, there, strings.Join(words, "\n"))
		}
	}
}

// A session started for a channel is no channel of its own (docs/relay.md): what it says is said
// where it is called. ir and the apps neither list it nor read its words from its own channel,
// unless they ask for all. Its words there are marked as said in the channel (step 1): the page
// does not read them there either. The channel's first agent, started with it, is as the one
// added later. What a person says to such a session is said in a channel made for it (kumo,
// 2026-12-05: no session is a channel), not in its own, which stays no channel.
func TestMemberSessionIsNoChannel(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	first := l.memberIDs(ch)[0]
	_, r := l.send("web", ch, api.Send{Text: "@claude2 hello"})
	reply := fmt.Sprintf("ok: #%d: @claude2 hello", r.Seq)
	l.waitSaid("web", ch, reply)
	l.saidIn(second, reply, ch)
	if !l.listed("socket", ch, false) || l.listed("socket", second, false) || l.listed("socket", first, false) {
		t.Errorf("ir's list: the channel %v, the member's session %v, the first agent's %v", l.listed("socket", ch, false), l.listed("socket", second, false), l.listed("socket", first, false))
	}
	if !l.listed("socket", second, true) || !l.listed("socket", first, true) {
		t.Errorf("ir's list of all has not the members' sessions")
	}
	if !l.listed("web", second, false) {
		t.Errorf("the page's list has not the member's session")
	}
	if words, _ := l.shown("socket", second, false, ""); len(words) != 0 {
		t.Errorf("ir reads messages in the member's own channel: %q", words)
	}
	if words, _ := l.shown("socket", first, false, ""); len(words) != 0 {
		t.Errorf("ir reads messages in the first agent's own channel: %q", words)
	}
	if words, _ := l.shown("web", second, false, ""); has(words, reply) {
		t.Errorf("the page reads its reply said in the channel in its own: %q", words)
	}
	if words, _ := l.shown("socket", second, true, ""); !has(words, reply) {
		t.Errorf("its words are not there for one that asks for all: %q", words)
	}
	// A person speaks to it: said in a channel made for it, a channel as any, and answered
	// there; its own is no more a channel than before.
	l.idle(second)
	l.noCalls(second)
	code, alone := l.send("web", second, api.Send{Text: "you alone"})
	room := alone.Session
	if code != 200 || room == "" || room == second || room == ch {
		t.Fatalf("said to the member's session: %d %+v", code, alone)
	}
	answer := fmt.Sprintf("ok: #%d: you alone", alone.Seq)
	l.waitSaid("web", room, answer)
	l.saidIn(second, answer, room)
	if !l.listed("socket", room, false) || l.listed("socket", second, false) {
		t.Errorf("spoken to: the channel made for it listed %v, the session %v", l.listed("socket", room, false), l.listed("socket", second, false))
	}
	if words, _ := l.shown("socket", room, false, ""); !has(words, answer) || has(words, reply) {
		t.Errorf("spoken to, ir reads in the channel made for it: %q", words)
	}
	if words, _ := l.shown("socket", second, false, ""); len(words) != 0 {
		t.Errorf("spoken to, ir reads messages in its own channel: %q", words)
	}
	if words, _ := l.shown("web", second, false, ""); has(words, answer) || has(words, reply) {
		t.Errorf("spoken to, the page reads what it said in the channels in its own: %q", words)
	}
}

// A session that answers in two channels, the one made for what a person says to it alone and
// another (docs/relay.md step 1): what it said in either is no part of its own channel to anyone
// that reads it, the page as ir (message.list, message.get, _data.q, the unread count, its row's
// last words), unless all is asked for; what reads it inside Iridium (the reply a restart missed)
// still has it.
func TestMixedSessionOwnChannel(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	// Its greeting's turn over: what it is given next is a turn of its own.
	l.idle(second)
	l.settled(second)
	l.noCalls(second)
	code, own := l.send("web", second, api.Send{Text: "you alone"})
	room := own.Session
	if code != 200 || room == "" || room == second || room == ch {
		t.Fatalf("said to the session: %d %+v", code, own)
	}
	alone := fmt.Sprintf("ok: #%d: you alone", own.Seq)
	l.waitSaid("web", room, alone)
	l.saidIn(second, alone, room)
	l.idle(second)
	l.settled(second)
	l.want(200, "web", "POST", "/v1/internal/channels/"+second+"/read", api.Read{Seq: 1 << 40}, nil)

	_, r := l.send("web", ch, api.Send{Text: "@claude2 over there"})
	reply := fmt.Sprintf("ok: #%d: @claude2 over there", r.Seq)
	l.waitSaid("web", ch, reply)
	seq := l.saidIn(second, reply, ch)
	l.idle(second)

	for _, as := range []string{"web", "socket"} {
		words, _ := l.shown(as, second, false, "")
		if has(words, alone) || has(words, reply) {
			all, _ := l.shown(as, second, true, "")
			t.Errorf("%s reads its own channel: %q\nall of it: %q", as, words, all)
		}
		if all, _ := l.shown(as, second, true, ""); !has(all, alone) || !has(all, reply) {
			t.Errorf("%s does not read them asking for all: %q", as, all)
		}
		if found, _ := l.shown(as, second, false, "over there"); len(found) != 0 {
			t.Errorf("%s finds the words said in the channel in its own: %q", as, found)
		}
		if found, _ := l.shown(as, second, true, "over there"); !has(found, reply) {
			t.Errorf("%s does not find them asking for all: %q", as, found)
		}
		if code := l.sat(as, "message.get", map[string]any{"channel_id": second, "message_id": seq}, nil); code != 422 {
			t.Errorf("%s gets it: %d", as, code)
		}
		if code := l.sat(as, "message.get", map[string]any{"channel_id": second, "message_id": seq, "_data": map[string]any{"all": true}}, nil); code != 200 {
			t.Errorf("%s does not get it asking for all: %d", as, code)
		}
		// Each is read where it was said.
		if words, _ := l.shown(as, room, false, ""); !has(words, alone) || !has(words, fmt.Sprintf("%d you alone", own.Seq)) || has(words, reply) {
			t.Errorf("%s reads the channel made for it: %q", as, words)
		}
		if words, _ := l.shown(as, ch, false, ""); !has(words, reply) || has(words, alone) {
			t.Errorf("%s reads the other channel: %q", as, words)
		}
	}
	// Nothing in its own but what it said in the two: no channel to ir, which lists both.
	if l.listed("socket", second, false) || !l.listed("socket", room, false) || !l.listed("socket", ch, false) {
		t.Errorf("ir's list: the session %v, the channel made for it %v, the other %v", l.listed("socket", second, false), l.listed("socket", room, false), l.listed("socket", ch, false))
	}
	// Read to its end before: what it said in the channel is nothing unread here.
	var un api.ChannelUnreads
	l.want(200, "web", "GET", "/v1/internal/unread", nil, &un)
	if u := un[second]; u.End <= u.Read || u.N != 0 {
		t.Errorf("unread in its own channel (its end past the place read): %+v", u)
	}
	// The rows' last words: each channel's what was said in it, its own row's neither.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		last := map[string]string{}
		for _, ss := range l.sessions("web") {
			if ss.Last != nil {
				last[ss.ID] = ss.Last.Text
			}
		}
		if strings.Contains(last[room], "you alone") && strings.Contains(last[ch], "over there") &&
			!strings.Contains(last[second], "you alone") && !strings.Contains(last[second], "over there") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the rows' last words: the channel made for it %q, the other %q, its own %q", last[room], last[ch], last[second])
		}
	}
	// A restart's catch-up reads its own channel as it was written.
	if m, ok := l.s.lastSaidSince(second, 0); !ok || !strings.HasPrefix(m.Text, reply) || m.SaidIn != ch {
		t.Errorf("the last it said, as the catch-up reads it: %+v %v", m, ok)
	}
}

// A session that is in a channel it was not started for, out of the one it was started for,
// with nothing in its own channel but what it said in that channel (docs/relay.md step 1): no
// channel to ir and the apps either.
func TestOnlyCopiesIsNoChannel(t *testing.T) {
	t.Parallel()
	l, ch, _ := two(t)
	made := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work})
	lone := l.agentOf(made)
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Session: lone, Nick: "lone"}, nil)
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+made+"/members/agent:"+lone, nil, nil)
	if sp := l.s.spawnedOf(lone); sp != nil && l.s.ch.Speaks(sp.Channel, lone) {
		t.Fatalf("still in the channel it was started for: %+v", sp)
	}
	// Nothing said by it yet: a session as any, listed.
	if !l.listed("socket", lone, false) {
		t.Errorf("out of its channel, nothing said yet: not in ir's list")
	}
	_, r := l.send("web", ch, api.Send{Text: "@lone hi"})
	reply := fmt.Sprintf("ok: #%d: @lone hi", r.Seq)
	l.waitSaid("web", ch, reply)
	l.saidIn(lone, reply, ch)
	l.idle(lone)
	if l.listed("socket", lone, false) || !l.listed("socket", lone, true) || !l.listed("web", lone, false) {
		t.Errorf("listed: ir %v, ir's all %v, the page %v", l.listed("socket", lone, false), l.listed("socket", lone, true), l.listed("web", lone, false))
	}
}
