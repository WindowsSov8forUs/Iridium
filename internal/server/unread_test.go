package server

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// Unread is a login's, the same on each of its devices (unread.go): one login reading leaves
// another's as it was; both streams of one login are told; 全部已读 reads every channel it sees
// to its end, at once; an agent sets none.
func TestUnreadAcrossDevices(t *testing.T) {
	t.Parallel()
	l := start(t)
	bot := l.newApp("bot")
	for _, who := range []string{"ann", "bob"} {
		if ok, err := l.s.st.AddApprovedLogin(bot.App.ID, who, who, time.Now()); !ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	l.want(200, "web", "PUT", "/v1/internal/channels/"+ch+"/people", api.People{People: []string{"*"}}, nil)
	unread := func(who string) (api.ChannelUnread, bool) {
		t.Helper()
		var out api.ChannelUnreads
		if code := l.asLogin(bot.Token, who, "GET", "/v1/internal/unread", nil, &out); code != 200 {
			t.Fatalf("unread of %s: %d", who, code)
		}
		u, ok := out[ch]
		return u, ok
	}
	read := func(who string) {
		t.Helper()
		if code := l.asLogin(bot.Token, who, "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 1 << 40}, nil); code != 200 {
			t.Fatalf("read as %s: %d", who, code)
		}
	}
	if _, ok := unread("ann"); ok {
		t.Error("a channel never read is in it")
	}
	read("ann")
	read("bob")
	end := l.s.ch.End(ch)
	if u, ok := unread("ann"); !ok || u.Read != end || u.End != end || u.N != 0 {
		t.Fatalf("read whole: %+v %v (end %d)", u, ok, end)
	}
	// Two pages of the host's own (two devices of one login), which has read it too.
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 1 << 40}, nil)
	one, two := watchStates(t, l.base, nil, "unread"), watchStates(t, l.base, nil, "unread")
	// Said meanwhile: two words not theirs (the person's, the agent's), unread by both.
	if code, _ := l.send("web", ch, api.Send{Text: "more"}); code != 200 {
		t.Fatal(code)
	}
	l.waitReply("web", ch, "ok: more")
	var a, b api.ChannelUnread
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		a, _ = unread("ann")
		b, _ = unread("bob")
		if a.N >= 2 && b.N >= 2 || time.Now().After(deadline) {
			break
		}
	}
	if a.N < 2 || a.Read != end || a.End <= end || b.N != a.N {
		t.Fatalf("said meanwhile: ann %+v, bob %+v", a, b)
	}
	// Ann reads: hers is read; Bob's as it was. The host reads on one page: both its pages are
	// told.
	read("ann")
	if u, _ := unread("ann"); u.N != 0 || u.Read != u.End {
		t.Errorf("ann's after she read: %+v", u)
	}
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 1 << 40}, nil)
	for _, st := range []<-chan satori.State{one, two} {
		got := false
		for deadline := time.After(5 * time.Second); !got; {
			select {
			case s, ok := <-st:
				if !ok {
					t.Fatal("the stream closed")
				}
				var v struct {
					Key   string             `json:"key"`
					Value api.ChannelUnreads `json:"value"`
				}
				u := v.Value
				if s.Type == "state" && json.Unmarshal(s.Data, &v) == nil && v.Key == "unread" {
					u = v.Value
				}
				if u[ch].End > end && u[ch].N == 0 && u[ch].Read == u[ch].End {
					got = true
				}
			case <-deadline:
				t.Fatal("a page of the host's was not told it read")
			}
		}
	}
	// His place and his count as they were; the channel's end may have moved on meanwhile (an
	// agent's work line, made as a turn of it begins, is a message too).
	if u, _ := unread("bob"); u.Read != b.Read || u.N != b.N {
		t.Errorf("bob's after ann read: %+v, was %+v", u, b)
	}
	// 全部已读: Bob's every channel at its end, his marks gone; an agent's refused.
	l.want(http.StatusForbidden, "agent-in:"+ch, "POST", "/v1/internal/reads", nil, nil)
	var done api.ReadsDone
	if code := l.asLogin(bot.Token, "bob", "POST", "/v1/internal/reads", nil, &done); code != 200 || len(done.Channels) == 0 {
		t.Fatalf("all read: %d %+v", code, done)
	}
	if u, _ := unread("bob"); u.N != 0 || u.Read != u.End {
		t.Errorf("bob after all read: %+v", u)
	}
	var ats api.ChannelAts
	l.asLogin(bot.Token, "bob", "GET", "/v1/internal/ats", nil, &ats)
	if len(ats) != 0 {
		t.Errorf("marks after all read: %+v", ats)
	}
}
