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

// A session started for a channel, in whose own nobody spoke, is no channel of its own
// (docs/relay.md): what it says is said where it is called. ir and the apps neither list it nor
// read its words from its own channel, unless they ask for all. Its words there are marked as
// said in the channel (step 1): the page does not read them there either.
func TestMemberSessionIsNoChannel(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	_, r := l.send("web", ch, api.Send{Text: "@claude2 hello"})
	reply := fmt.Sprintf("ok: #%d: @claude2 hello", r.Seq)
	l.waitSaid("web", ch, reply)
	l.saidIn(second, reply, ch)
	if !l.listed("socket", ch, false) || l.listed("socket", second, false) {
		t.Errorf("ir's list: the channel %v, the member's session %v", l.listed("socket", ch, false), l.listed("socket", second, false))
	}
	if !l.listed("socket", second, true) {
		t.Errorf("ir's list of all has not the member's session")
	}
	if !l.listed("web", second, false) {
		t.Errorf("the page's list has not the member's session")
	}
	if words, _ := l.shown("socket", second, false, ""); len(words) != 0 {
		t.Errorf("ir reads messages in the member's own channel: %q", words)
	}
	if words, _ := l.shown("web", second, false, ""); has(words, reply) {
		t.Errorf("the page reads its reply said in the channel in its own: %q", words)
	}
	if words, _ := l.shown("socket", second, true, ""); !has(words, reply) {
		t.Errorf("its words are not there for one that asks for all: %q", words)
	}
	// A person speaks to it there: a conversation, a channel as any.
	l.send("web", second, api.Send{Text: "you alone"})
	l.waitSaid("web", second, "ok: you alone")
	if !l.listed("socket", second, false) {
		t.Errorf("spoken to in its own channel, it is not listed")
	}
	if words, _ := l.shown("socket", second, false, ""); !has(words, "ok: you alone") || has(words, reply) {
		t.Errorf("spoken to in its own channel, ir reads: %q", words)
	}
}

// A session with a conversation of its own that answers in another channel too (docs/relay.md
// step 1): what it said there is no part of its own channel to anyone that reads it, the page
// as ir (message.list, message.get, _data.q, the unread count, its row's last words), unless all
// is asked for; what reads it inside Iridium (the reply a restart missed) still has it.
func TestMixedSessionOwnChannel(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	// Its greeting's turn over: what it says next is for its own channel alone.
	l.idle(second)
	l.settled(second)
	l.noCalls(second)
	_, own := l.send("web", second, api.Send{Text: "you alone"})
	l.waitSaid("web", second, "ok: you alone")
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
		if !has(words, "ok: you alone") || !has(words, fmt.Sprintf("%d you alone", own.Seq)) || has(words, reply) {
			all, _ := l.shown(as, second, true, "")
			t.Errorf("%s reads its own channel: %q\nall of it: %q", as, words, all)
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
	}
	if !l.listed("socket", second, false) {
		t.Errorf("a session with words of its own is not listed")
	}
	// Read to its end before: what it said in the channel is nothing unread here.
	var un api.ChannelUnreads
	l.want(200, "web", "GET", "/v1/internal/unread", nil, &un)
	if u := un[second]; u.End <= u.Read || u.N != 0 {
		t.Errorf("unread in its own channel (its end past the place read): %+v", u)
	}
	// Its row's last words are its own channel's, not what it said in the other.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var last *api.LastSaid
		for _, ss := range l.sessions("web") {
			if ss.ID == second {
				last = ss.Last
			}
		}
		if last != nil && strings.Contains(last.Text, "you alone") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("its row's last words: %+v", last)
		}
	}
	// A restart's catch-up reads its own channel as it was written.
	if m, ok := l.s.lastSaidSince(second, 0); !ok || !strings.HasPrefix(m.Text, reply) || m.SaidIn != ch {
		t.Errorf("the last it said, as the catch-up reads it: %+v %v", m, ok)
	}
}

// A session that is in another channel, not started for it, with nothing in its own channel but
// what it said in that channel (docs/relay.md step 1): no channel to ir and the apps either.
func TestOnlyCopiesIsNoChannel(t *testing.T) {
	t.Parallel()
	l, ch, _ := two(t)
	lone := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work})
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Session: lone, Nick: "lone"}, nil)
	_, r := l.send("web", ch, api.Send{Text: "@lone hi"})
	reply := fmt.Sprintf("ok: #%d: @lone hi", r.Seq)
	l.waitSaid("web", ch, reply)
	l.saidIn(lone, reply, ch)
	l.idle(lone)
	if l.listed("socket", lone, false) || !l.listed("socket", lone, true) || !l.listed("web", lone, false) {
		t.Errorf("listed: ir %v, ir's all %v, the page %v", l.listed("socket", lone, false), l.listed("socket", lone, true), l.listed("web", lone, false))
	}
}
