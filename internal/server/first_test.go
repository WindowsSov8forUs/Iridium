package server

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// A channel's first screen in one answer: its state, members, reads, newest log, its agents'
// states and the work under all agents' words; ?record=1 of an agent's session returns that
// session's raw transcript.
func TestFirstScreen(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	agent := l.agentOf(ch)

	type first struct {
		Session  api.SessionState                 `json:"session"`
		Page     *satori.BidiList[satori.Message] `json:"page"`
		Members  *api.ChannelMembers              `json:"members"`
		Reads    *api.ChannelReads                `json:"reads"`
		Log      *satori.BidiList[satori.Message] `json:"log"`
		Sessions map[string]api.SessionState      `json:"sessions"`
		Work     []struct {
			Session string            `json:"session"`
			Data    []json.RawMessage `json:"data"`
		} `json:"work"`
	}
	// Asked again till the channel is still: a line may come after the reply (its turn's end),
	// between the two asks (a release's check saw them differ once, 2026-11-25).
	var one first
	var log1 satori.BidiList[satori.Message]
	for end := time.Now().Add(2 * time.Second); ; {
		one, log1 = first{}, satori.BidiList[satori.Message]{}
		l.want(200, "web", "GET", "/v1/internal/sessions/"+ch+"/first", nil, &one)
		l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch}, &log1)
		if one.Log != nil && len(one.Log.Data) == len(log1.Data) || time.Now().After(end) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if one.Session.ID != ch || one.Page != nil ||
		one.Members == nil || one.Members.Channel != ch || !one.Members.Joined ||
		one.Reads == nil || one.Reads.Channel != ch ||
		one.Log == nil || len(one.Log.Data) == 0 || len(one.Log.Data) != len(log1.Data) {
		t.Fatalf("one agent channel: %+v", one)
	}
	// The channel is no session: its one agent's state comes with it, and no other.
	if len(one.Sessions) != 1 || one.Sessions[agent].ID != agent {
		t.Errorf("one agent, its sessions: %+v", one.Sessions)
	}
	// ?record=1 returns the raw transcript page (TranscriptView): the agent's session's.
	var recFirst first
	l.want(200, "web", "GET", "/v1/internal/sessions/"+agent+"/first?record=1", nil, &recFirst)
	var rec satori.BidiList[satori.Message]
	l.wantSat(200, "web", "internal/block.list", map[string]any{"channel_id": agent}, &rec)
	if recFirst.Session.ID != agent || recFirst.Page == nil || len(rec.Data) == 0 || len(recFirst.Page.Data) != len(rec.Data) || recFirst.Log != nil {
		t.Fatalf("record view: %+v", recFirst)
	}
	l.want(422, "web", "GET", "/v1/internal/sessions/none/first", nil, nil)

	// Another agent, called and answering: the log, the reads, its state, its work.
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	second := ""
	for _, m := range ms.Members {
		if m.Session != "" && m.Session != agent {
			second = m.Session
		}
	}
	if second == "" {
		t.Fatalf("members: %+v", ms)
	}
	var two first
	l.want(200, "web", "GET", "/v1/internal/sessions/"+ch+"/first", nil, &two)
	var log satori.BidiList[satori.Message]
	l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch}, &log)
	if two.Log == nil || len(two.Log.Data) == 0 || len(two.Log.Data) != len(log.Data) || two.Reads == nil || two.Reads.Channel != ch || two.Sessions[second].ID != second || two.Sessions[agent].ID != agent || two.Page != nil {
		t.Fatalf("two agents: %+v", two)
	}

	// A channel made with a named agent: /first brings its log & agent state, and /clear replaces
	// the sole agent in place while keeping the channel and its history.
	room := l.create(200, "web", api.NewSession{
		Cwd: atHost(l.work),
		Members: &api.ChannelSetup{
			Agents: []api.NewMember{{Agent: api.AgentClaude, Nick: "solo", On: onFrom("*")}},
		},
	})
	var roomMs api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+room+"/members", nil, &roomMs)
	var solo string
	for _, m := range roomMs.Members {
		if m.Session != "" {
			solo = m.Session
		}
	}
	if solo == "" || solo == room {
		t.Fatalf("the channel's agent: %+v", roomMs)
	}
	if code, _ := l.send("web", room, api.Send{Text: "hello room"}); code != 200 {
		t.Fatalf("send to room: %d", code)
	}
	l.waitSaid("web", room, "@solo", "hello room")
	l.idle(solo)
	var roomFirst first
	l.want(200, "web", "GET", "/v1/internal/sessions/"+room+"/first", nil, &roomFirst)
	if roomFirst.Session.ID != room || roomFirst.Log == nil || len(roomFirst.Log.Data) < 2 || roomFirst.Sessions[solo].ID != solo {
		t.Fatalf("room first: %+v", roomFirst)
	}
	code, cr := l.send("web", room, api.Send{Text: "/clear"})
	if code != 200 || cr.Session != room {
		t.Fatalf("clear room solo: %d %+v", code, cr)
	}
	l.want(200, "web", "GET", "/v1/internal/channels/"+room+"/members", nil, &roomMs)
	var nextSolo string
	for _, m := range roomMs.Members {
		if m.Session != "" {
			nextSolo = m.Session
		}
	}
	if nextSolo == "" || nextSolo == solo || nextSolo == room {
		t.Fatalf("room agent not replaced in place: old=%s new=%s members=%+v", solo, nextSolo, roomMs)
	}
	// History stays in the channel and the replacement agent answers under the same nick.
	var roomLog satori.BidiList[satori.Message]
	l.wantSat(200, "web", "message.list", map[string]any{"channel_id": room}, &roomLog)
	if len(roomLog.Data) < 2 {
		t.Fatalf("room history lost: %d", len(roomLog.Data))
	}
	if code, _ := l.send("web", room, api.Send{Text: "after clear"}); code != 200 {
		t.Fatalf("send after clear: %d", code)
	}
	l.waitSaid("web", room, "@solo", "after clear")
}

func TestWorkAt(t *testing.T) {
	bs := []api.Block{{At: "1.0", Kind: "user"}, {At: "2.0", Kind: "thinking"}, {At: "3.0", Kind: "tool"}, {At: "4.0", Kind: "assistant", Text: "said"}, {At: "5.0", Kind: "tool"}, {At: "6.0", Kind: "assistant", Text: "last"}}
	if got := workAt(bs, "6.0", nil, 0); len(got) != 1 || got[0] != 4 {
		t.Errorf("before a block: %v", got)
	}
	if got := workAt(bs, "4.0", nil, 0); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("before a block, to the input: %v", got)
	}
	if got := workAt(bs, "", new(int64(1)), 5); len(got) != 3 || got[0] != 1 || got[2] != 3 {
		t.Errorf("lines from..to: %v", got)
	}
	// A session called first, its record empty then: its stretch begins at line 0.
	if got := workAt(bs, "", new(int64(0)), 5); len(got) != 3 || got[0] != 1 || got[2] != 3 {
		t.Errorf("lines 0..to: %v", got)
	}
	if got := workAt(bs, "", new(int64(2)), 0); got != nil {
		t.Errorf("no place: %v", got)
	}
}

func TestParseWorkTag(t *testing.T) {
	from, to, steps, ok := parseWorkTag(`hello<iridium:work steps="4" from="12" to="25" ms="900"/>`)
	if !ok || from != 12 || to != 25 || steps != 4 {
		t.Fatalf("parseWorkTag: got (%d, %d, %d, %v)", from, to, steps, ok)
	}
	if _, _, _, ok := parseWorkTag(`<iridium:work steps="0" running="true" from="10"/>`); ok {
		t.Fatal("parseWorkTag should skip 0-step work")
	}
}

// The log is processed newest first. Spans may overlap and a result can be on the
// next page. Read the union once, then respect each message's own bounds.
func TestFirstWorkRanges(t *testing.T) {
	log := &firstPage{Data: []json.RawMessage{
		json.RawMessage(`{"user":{"id":"home/agent:a"},"content":"<iridium:work steps=\"1\" from=\"0\" to=\"30\"/>"}`),
		json.RawMessage(`{"user":{"id":"home/agent:a"},"content":"<iridium:work steps=\"2\" from=\"10\" to=\"50\"/>"}`),
	}}
	var reads []string
	ask := func(_, path string, body any) (json.RawMessage, int) {
		b, _ := json.Marshal(body)
		var q struct {
			Next string
			Data struct{ Brief bool } `json:"_data"`
		}
		if path != "/v1/internal/block.list" || json.Unmarshal(b, &q) != nil || !q.Data.Brief {
			return nil, 400
		}
		reads = append(reads, q.Next)
		if q.Next == "0" {
			return json.RawMessage(`{"_data":{"brief":true,"start":0,"end":20,"blocks":[{"kind":"thinking","at":"0.0","text":"…"},{"kind":"tool","at":"10.0","id":"edit"}]}}`), 200
		}
		return json.RawMessage(`{"_data":{"brief":true,"start":20,"end":60,"blocks":[{"kind":"result","at":"20.0","id":"edit","error":true,"images":[{"mime":"image/png"}]},{"kind":"tool","at":"30.0","id":"test"},{"kind":"tool","at":"50.0","id":"later"}]}}`), 200
	}
	work := firstWorks("home", ask, log, "", 0)
	if !slices.Equal(reads, []string{"0", "20"}) || len(work) != 2 {
		t.Fatalf("ranges %v: %+v", reads, work)
	}
	newer, older := work[0].Blocks, work[1].Blocks
	if len(newer) != 2 || newer[0].ID != "edit" || newer[0].Result == nil || !newer[0].Result.Error || len(newer[0].Result.Images) != 1 || newer[1].ID != "test" ||
		len(older) != 2 || older[0].Text != "…" || older[1].ID != "edit" {
		t.Fatalf("newer: %+v; older: %+v", newer, older)
	}
}

func TestBriefWork(t *testing.T) {
	want := api.Image{Mime: "image/png", W: 20, H: 10, Unsent: true}
	raw := want
	raw.Data, raw.Handle, raw.Later = "private pixels", "private handle", true
	blocks := []api.Block{
		{At: "1.0", Kind: api.BlockKindThinking, Text: "   "},
		{At: "2.0", Kind: api.BlockKindThinking, Text: "private thought"},
		{At: "3.0", Kind: api.BlockKindTool, ID: "t1", Name: "Edit",
			Input:  `{"file_path":"/a/b.go","old_string":"line1\nline2","new_string":"line1\nline2b\nline3"}`,
			Result: &api.Result{At: "4.0", Time: 200, Text: "private output", Images: []api.Image{raw}}},
	}
	blocks = append(blocks, api.Block{At: "4.1", Kind: api.BlockKindSystem, Event: api.SystemEventCompact, Compact: &api.Compaction{Before: 50, After: 12}, Text: "private context"})
	p := satori.BriefPage(api.MessagePage{Blocks: blocks}, strings.TrimSpace)
	work := briefSpan(p.Blocks, "", new(int64(0)), 5, 0)
	if len(work) != 3 || work[0].Text != "private thought" || work[2].Compact == nil || work[2].Compact.After != 12 || work[2].Text != "" {
		t.Fatalf("brief thinking: %+v", work)
	}
	eb := work[1]
	if eb.Result == nil || eb.Result.Text != "" || !slices.Equal(eb.Result.Images, []api.Image{want}) || eb.Result.Time != 200 {
		t.Fatalf("brief result: %+v", eb.Result)
	}
	var in map[string]any
	if err := json.Unmarshal([]byte(eb.Input), &in); err != nil {
		t.Fatalf("brief input json: %v (%s)", err, eb.Input)
	}
	if in["file_path"] != "/a/b.go" || in["old_string"] != nil || in["new_string"] != nil {
		t.Fatalf("brief edit input kept heavy fields: %v", in)
	}
	diff, _ := in["_diff"].(map[string]any)
	if diff["added"] != float64(2) || diff["taken"] != float64(1) {
		t.Fatalf("brief edit _diff: got %v, want +2 -1", diff)
	}
}

// A message carrying both <iridium:work> and pre-reply _data.from..to collects both spans,
// including an empty completed span so the client does not re-fetch it on mount.
func TestFirstWorksDualSpan(t *testing.T) {
	log := &firstPage{Data: []json.RawMessage{
		json.RawMessage(`{"user":{"id":"home/agent:a"},"content":"<iridium:work steps=\"1\" from=\"10\" to=\"20\"/>","_data":{"from":0,"to":10}}`),
	}}
	ask := func(_, path string, body any) (json.RawMessage, int) {
		if path != "/v1/internal/block.list" {
			return nil, 400
		}
		return json.RawMessage(`{"_data":{"brief":true,"start":0,"end":25,"blocks":[{"kind":"tool","at":"12.0","id":"t1","name":"Read"}]}}`), 200
	}
	work := firstWorks("home", ask, log, "", 0)
	if len(work) != 2 {
		t.Fatalf("dual span count = %d, want 2: %+v", len(work), work)
	}
	if work[0].From == nil || *work[0].From != 10 || work[0].To != 20 || len(work[0].Blocks) != 1 {
		t.Fatalf("work tag span = %+v, want [10,20) with 1 block", work[0])
	}
	if work[1].From == nil || *work[1].From != 0 || work[1].To != 10 || work[1].Blocks == nil || len(work[1].Blocks) != 0 {
		t.Fatalf("pre-reply span = %+v, want [0,10) with empty non-nil blocks", work[1])
	}
}

// A linked-node agent in a local channel (<other>/agent:<sid>) keeps its "<node>/" prefix for
// both the internal/block.list route and the returned firstWork.Session key, matching the client.
func TestFirstWorksLinkedAgentNodePrefix(t *testing.T) {
	log := &firstPage{Data: []json.RawMessage{
		json.RawMessage(`{"user":{"id":"home/agent:a"},"content":"<iridium:work steps=\"1\" from=\"0\" to=\"5\"/>"}`),
		json.RawMessage(`{"user":{"id":"other/agent:b"},"content":"<iridium:work steps=\"1\" from=\"10\" to=\"20\"/>"}`),
	}}
	var (
		mu    sync.Mutex
		asked []string
	)
	ask := func(_, path string, body any) (json.RawMessage, int) {
		if path != "/v1/internal/block.list" {
			return nil, 400
		}
		b, _ := json.Marshal(body)
		var q struct {
			ChannelID string `json:"channel_id"`
		}
		_ = json.Unmarshal(b, &q)
		mu.Lock()
		asked = append(asked, q.ChannelID)
		mu.Unlock()
		switch q.ChannelID {
		case "a":
			return json.RawMessage(`{"_data":{"brief":true,"start":0,"end":10,"blocks":[{"kind":"tool","at":"1.0","id":"t1","name":"Read"}]}}`), 200
		case "other/b":
			return json.RawMessage(`{"_data":{"brief":true,"start":10,"end":25,"blocks":[{"kind":"tool","at":"12.0","id":"t2","name":"Bash"}]}}`), 200
		default:
			return nil, 404
		}
	}
	work := firstWorks("home", ask, log, "", 0)
	if len(work) != 2 {
		t.Fatalf("linked agent work count = %d, want 2 (asked=%v): %+v", len(work), asked, work)
	}
	if work[0].Session != "other/b" || len(work[0].Blocks) != 1 {
		t.Fatalf("linked agent work = %+v, want session other/b with 1 block", work[0])
	}
	if work[1].Session != "a" || len(work[1].Blocks) != 1 {
		t.Fatalf("local agent work = %+v, want session a with 1 block", work[1])
	}
}
