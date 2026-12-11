package server

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/store"
)

// toldList waits until the list told to the pages has channels ids (recall reads that one).
func (l *live) toldList(ids ...string) {
	l.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var list []api.Session
		json.Unmarshal(l.s.hub.Get("list"), &list)
		if !slices.ContainsFunc(ids, func(id string) bool {
			return !slices.ContainsFunc(list, func(s api.Session) bool { return s.ID == id })
		}) {
			return
		}
		if time.Now().After(deadline) {
			l.t.Fatalf("%v not listed", ids)
		}
	}
}

// The page's search is an agent's recall (POST internal/recall, all): every kind of message of
// every channel the login sees, a person's, an agent's words as it went and its last, an error,
// but Iridium's own lines; the latest first, paged by key; the words around what was found.
func TestRecallSearch(t *testing.T) {
	t.Parallel()
	l := start(t)
	a := l.create(200, "web", api.NewSession{Cwd: atHost(l.work)})
	b := l.create(200, "web", api.NewSession{Cwd: atHost(l.work)})
	add := func(ch, kind, author, text, data string) {
		if _, _, err := l.s.st.AddChannelMessage(store.ChannelMessage{Channel: ch, Author: author, Kind: kind, Text: text, Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	add(a, channel.KindUser, "local", "deploy the passkey gate", "")
	add(a, channel.KindSaid, ident.AgentOf(l.s.self, "s1"), "looking at the passkey store first", `{"session":"s1"}`)
	add(a, channel.KindSaid, ident.AgentOf(l.s.self, "s1"), strings.Repeat("words before it ", 30)+"the passkey works now", `{"session":"s1","final":true}`)
	add(b, channel.KindError, ident.AgentOf(l.s.self, "s2"), "passkey: 余额不足", "")
	add(b, channel.KindEvent, "", "passkey joined", "")
	l.toldList(a, b)

	var hits []api.RecallHit
	l.want(200, "web", "POST", "/v1/internal/recall", api.Recall{Q: "passkey", All: true, Limit: 3}, &hits)
	heads := func(hs []api.RecallHit) (out []string) {
		for _, h := range hs {
			out = append(out, h.Head)
		}
		return out
	}
	if len(hits) != 3 || hits[0].Channel != b || hits[1].Channel != a || hits[2].Head != "looking at the passkey store first" || hits[0].Key <= hits[1].Key {
		t.Fatalf("the first page: %q", heads(hits))
	}
	// A long one: its words around what was found, cut before them.
	if h := hits[1].Head; !strings.HasPrefix(h, "…") || !strings.HasSuffix(h, "the passkey works now") || len([]rune(h)) > 121 {
		t.Errorf("the words around it: %q", h)
	}
	var more []api.RecallHit
	l.want(200, "web", "POST", "/v1/internal/recall", api.Recall{Q: "passkey", All: true, Limit: 3, Before: hits[2].Key}, &more)
	if len(more) != 1 || more[0].Head != "deploy the passkey gate" || more[0].Who == "" {
		t.Fatalf("the next page: %+v", more)
	}
	l.want(200, "web", "POST", "/v1/internal/recall", api.Recall{Q: "余额", All: true}, &hits)
	if len(hits) != 1 || hits[0].Channel != b || !strings.Contains(hits[0].Get, "message.get") {
		t.Errorf("CJK: %+v", hits)
	}
	// Typed so far: the last word a prefix.
	l.want(200, "web", "POST", "/v1/internal/recall", api.Recall{Q: "pass", All: true, Limit: 50}, &hits)
	if len(hits) != 4 {
		t.Errorf("as typed: %q", heads(hits))
	}
	l.want(400, "web", "POST", "/v1/internal/recall", api.Recall{Q: " "}, nil)
}

func TestExcerpt(t *testing.T) {
	long := strings.Repeat("前面的话 ", 40) + "上下文压缩之后 " + strings.Repeat("after ", 40)
	for _, c := range []struct{ text, q, want string }{
		{"short one", "x", "short one"},
		{"a  b\n c", "b", "a b c"},
		{long, "上下文", "…"},
		{long, "上下", "…"},
		{long, "zzz", "前面的话"},
	} {
		got := excerpt(c.text, c.q, 40)
		if !strings.HasPrefix(got, c.want) || len([]rune(got)) > 42 {
			t.Errorf("excerpt(%.10q, %q) = %q", c.text, c.q, got)
		}
		if c.want == "…" && !strings.Contains(got, "上下文") {
			t.Errorf("excerpt(%q) = %q: not around it", c.q, got)
		}
	}
}

// The search at a size like a long-used Iridium's: IR_SEARCH_SCALE=1 go test -run
// TestSearchScale -v ./internal/server. Channels, messages each, what a query takes.
func TestSearchScale(t *testing.T) {
	if os.Getenv("IR_SEARCH_SCALE") == "" {
		t.Skip("IR_SEARCH_SCALE unset")
	}
	l := start(t)
	const chans, each = 300, 60
	words := strings.Fields("context store channel index search agent reply build deploy passkey sidebar folder machine token stream record transcript query cache paging 上下文 权限 频道 搜索 记录 回复 部署 文件夹")
	rnd := rand.New(rand.NewSource(1))
	say := func(n int) string {
		var b strings.Builder
		for range n {
			b.WriteString(words[rnd.Intn(len(words))] + " ")
		}
		return b.String()
	}
	made := time.Now()
	for i := range chans {
		ch := l.create(200, "web", api.NewSession{Cwd: atHost(l.work)})
		for j := range each {
			kind, author, data := channel.KindUser, "web/kumo", ""
			switch j % 3 {
			case 1:
				kind, author, data = channel.KindSaid, ident.AgentOf(l.s.self, fmt.Sprintf("s%d", i)), `{"session":"x"}`
			case 2:
				kind, author, data = channel.KindSaid, ident.AgentOf(l.s.self, fmt.Sprintf("s%d", i)), `{"session":"x","final":true}`
			}
			text := say(40)
			if i == chans/2 && j == each/2 {
				text += " needle-in-progress 进度里的话"
				kind, data = channel.KindSaid, `{"session":"x"}`
			}
			if _, _, err := l.s.st.AddChannelMessage(store.ChannelMessage{Channel: ch, Author: author, Kind: kind, Text: text, Data: data}); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("%d channels, %d messages made in %v", chans, chans*each, time.Since(made).Round(time.Millisecond))
	time.Sleep(5 * time.Second) // the list and the faces made again for the new channels
	{
		at := time.Now()
		chs := l.s.recallChannels(caller{}, "", true)
		t.Logf("channels: %d in %v", len(chs), time.Since(at))
		at = time.Now()
		list, _ := l.s.m.List(t.Context())
		t.Logf("list: %d in %v", len(list), time.Since(at))
		at = time.Now()
		f, err := l.s.ch.Find(chs, "context", 0, 30)
		t.Logf("find: %d in %v %v", len(f), time.Since(at), err)
		at = time.Now()
		f, err = l.s.ch.Find(nil, "context", 0, 30)
		t.Logf("find all: %d in %v %v", len(f), time.Since(at), err)
	}
	for _, q := range []string{"context", "上下文", "needle", "进度里", "zzznothing", "s"} {
		var hits []api.RecallHit
		at := time.Now()
		runs := 5
		if os.Getenv("IR_SEARCH_RUNS") != "" {
			runs = 100
		}
		for range runs {
			l.want(200, "web", "POST", "/v1/internal/recall", api.Recall{Q: q, All: true, Limit: 30}, &hits)
		}
		t.Logf("q=%-12q %3d hits  %v a query", q, len(hits), (time.Since(at) / time.Duration(runs)).Round(time.Microsecond))
	}
}
