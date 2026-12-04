package server

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	pngpkg "image/png"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

// said are channel id's messages as as sees them: "<n> <who> <words>" each. All of them
// (_data.all): of an agent's own channel, what it said in another channel too (docs/relay.md),
// as these tests look there for what an agent was given and wrote; what a reader of the channel
// is given is aside_test.go's.
func (l *live) said(as, id string) []string {
	l.t.Helper()
	var page satori.BidiList[satori.Message]
	l.wantSat(200, as, "message.list", map[string]any{"channel_id": id, "limit": 200, "_data": map[string]any{"all": true}}, &page)
	var out []string
	for _, m := range page.Data {
		// One being written, or said where its agent was called and not yet whole there, is not
		// said yet as these tests mean it (docs/next/ui.md): a page draws it, nothing else has it.
		var d satori.LogData
		if raw, err := json.Marshal(m.Data); err == nil {
			_ = json.Unmarshal(raw, &d)
		}
		if d.Writing || strings.HasPrefix(d.Input, "t:") || d.Kind == "work" {
			continue
		}
		who := m.User.ID
		if m.User.Nick != "" {
			who = "@" + m.User.Nick
		}
		out = append(out, fmt.Sprintf("%s %s %s", m.ID, who, m.Content))
	}
	return out
}

// waitSaid waits until one of channel id's messages has every one of parts.
func (l *live) waitSaid(as, id string, parts ...string) []string {
	l.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		all := l.said(as, id)
		for _, m := range all {
			ok := true
			for _, p := range parts {
				ok = ok && strings.Contains(m, p)
			}
			if ok {
				return all
			}
		}
		if time.Now().After(deadline) {
			l.t.Fatalf("no message with %q in %s:\n%s", parts, id, strings.Join(all, "\n"))
		}
	}
}

// A channel of two agents: the one it was made with keeps receiving what its maker says; the one
// added is a session of its own, given only what names it, with the words under their number and
// what it has not seen of the channel; what it says in its turn stays in its own channel, and it
// speaks in this one with ir. Agents naming each other pass the chain on, four times at most.
func TestChannelOfSeveral(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)

	// One agent: the default members, the panel's logins and the host's (no Bot's), and its agent,
	// a session of its own, woken by its maker's words (the panel's, the host's).
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	if len(ms.Members) != 3 || ms.Members[0].Member != "ir_web/*" || ms.Members[1].Member != "local/*" || first == ch || ms.Members[2].Session != first ||
		channel.EncodeTriggers(ms.Members[2].On) != `[{"message":{"from":["ir_web/*","local/*"]}}]` || !ms.Joined {
		t.Fatalf("default members: %+v", ms)
	}

	// A second agent joins: a session of its own, a nick of its own, only what names it.
	l.want(400, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "a b"}, nil)
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	ms.Members = slices.DeleteFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session == "" })
	if len(ms.Members) != 2 || ms.Members[0].Nick != "claude" || ms.Members[1].Nick != "claude2" || len(ms.Members[1].On) != 0 || ms.Members[1].Name == "" {
		t.Fatalf("members: %+v", ms)
	}
	second := ms.Members[1].Session
	// The channel says who joined, and what happened with it.
	var joined satori.BidiList[satori.Message]
	l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch, "limit": 1}, &joined)
	if raw, _ := json.Marshal(joined.Data[0].Data); joined.Data[0].Content != "@claude2 加入了频道" || !strings.Contains(string(raw), `"type":"join"`) || !strings.Contains(string(raw), `"nick":"claude2"`) {
		t.Errorf("the line of the joining: %+v %s", joined.Data[0], raw)
	}
	if second == "" || second == ch || second == first {
		t.Fatalf("the second agent's session: %+v", ms.Members[2])
	}
	// It has a channel of its own, with itself alone; it is listed as any session, marked with
	// the channel it is in and where it was started.
	var own api.ChannelMembers
	if l.want(200, "web", "GET", "/v1/internal/channels/"+second+"/members", nil, &own); own.Channel != second || len(own.Members) != 3 {
		t.Errorf("the second agent's own channel: %+v", own)
	}
	found := false
	for _, ss := range l.sessions("web") {
		switch ss.ID {
		case second:
			found = true
			if len(ss.In) != 1 || ss.In[0] != ch || ss.Spawned == nil || ss.Spawned.Channel != ch || ss.Launcher != "" {
				t.Errorf("the second agent as listed: %+v", ss)
			}
		case ch:
			if len(ss.Agents) != 2 || ss.Agents[0].Session != first || ss.Agents[1].Nick != "claude2" || len(ss.In) != 0 {
				t.Errorf("the channel as listed: %+v", ss)
			}
		}
	}
	if !found {
		t.Errorf("the second agent is not listed")
	}
	// In it already: not twice, nor the channel's first agent.
	l.want(409, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Session: second}, nil)
	l.want(409, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Session: first}, nil)

	// What a new agent of the kind may start with here: as the latest session of it said.
	var choices api.AgentChoices
	l.want(200, "web", "GET", "/v1/internal/agents/claude/choices?channel="+ch, nil, &choices)
	var st1 api.SessionState
	l.do("web", "GET", "/v1/internal/sessions/"+first, nil, &st1)
	if len(choices.Models) != len(st1.Models) || choices.Models == nil || choices.Efforts == nil {
		t.Errorf("choices: %+v, the session's %+v", choices, st1.Models)
	}
	// The keys it may start with: Claude's UltraCode, off.
	if a := choices.Attached; len(a) != 1 || a[0].From != session.FromIR || !strings.Contains(a[0].Content["en"], `id="claude.ultracode"`) || strings.Contains(a[0].Content["en"], "pressed") {
		t.Errorf("start keys: %+v", a)
	}
	var pi api.AgentChoices
	l.want(200, "web", "GET", "/v1/internal/agents/pi/choices", nil, &pi)
	if len(pi.Models) != 0 || pi.Attached != nil {
		t.Errorf("choices of a kind that never ran: %+v", pi)
	}
	// What was kept is answered at once, with the presets kept beside, no session of it asked.
	_ = l.s.st.Keep(choicesKey(api.AgentDsh, ""), `{"models":[{"value":"flash","name":"Flash"}],"efforts":[]}`)
	_ = l.s.st.Keep("presets:dsh:", `{"presets":[{"id":"standard"},{"id":"ptc"}],"default":"standard"}`)
	l.want(200, "web", "GET", "/v1/internal/agents/dsh/choices", nil, &choices)
	if len(choices.Models) != 1 || choices.Models[0].Value != "flash" || choices.Presets == nil || len(choices.Presets.Presets) != 2 {
		t.Errorf("kept choices: %+v", choices)
	}
	// No model is called "default": the test agent's resolves to a model not listed, a row of
	// its own, marked, and what the session says it runs before the agent names it.
	for _, m := range st1.Models {
		if m.Value == "default" {
			t.Errorf("a model called default: %+v", st1.Models)
		}
	}
	if m, ok := api.DefaultModel(st1.Models); !ok || m.Value != "fake-model" || st1.Pick == "default" || st1.Model == "default" || st1.Model == "" {
		t.Errorf("the default as named: %+v, pick %q, model %q", m, st1.Pick, st1.Model)
	}
	// An agent that names no default: the model its kind last ran there, listed or not; the
	// level last picked for each model, by the id it ran as or its value; the level kept
	// before for the kind as a whole is not read. Kept choices from before, still listing
	// "default": merged.
	_ = l.s.st.Keep(session.RanKey(api.AgentDsh, ""), "pro")
	_ = l.s.st.Keep(session.EffortKey(api.AgentDsh, "", "pro"), "high")
	_ = l.s.st.Keep("ran-effort:dsh:", "low")
	var ran api.AgentChoices
	l.want(200, "web", "GET", "/v1/internal/agents/dsh/choices", nil, &ran)
	if ran.Ran != "pro" || len(ran.Picked) != 1 || ran.Picked["pro"] != "high" || len(ran.Models) != 2 || ran.Models[0].Value != "pro" {
		t.Errorf("the model last ran: %+v", ran)
	}
	_ = l.s.st.Keep(choicesKey(api.AgentDsh, ""), `{"models":[{"value":"default","name":"Default","resolved":"flash-1"},{"value":"flash","name":"Flash","resolved":"flash-1"}],"efforts":[]}`)
	var old api.AgentChoices
	l.want(200, "web", "GET", "/v1/internal/agents/dsh/choices", nil, &old)
	if old.Ran != "" || len(old.Models) != 1 || !old.Models[0].Default {
		t.Errorf("kept choices with a default entry: %+v", old)
	}

	// Nobody named: the channel's first agent alone answers; the second is given nothing.
	code, r := l.send("web", ch, api.Send{Text: "plain words"})
	if code != 200 || r.Seq == 0 {
		t.Fatalf("send: %d %+v", code, r)
	}
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: plain words", r.Seq))
	if p := l.page("web", second); len(p.Blocks) != 0 {
		t.Errorf("the second agent was given: %+v", p.Blocks)
	}

	// Named: it gets the words under their number and what it has not seen, each message once,
	// and is told which channel this is and how it speaks there. What it says in its turn is
	// said in its own channel, not in this one.
	code, r = l.send("web", ch, api.Send{Text: "now @claude2 look"})
	if code != 200 {
		t.Fatalf("send naming: %d %+v", code, r)
	}
	l.waitSaid("web", second, "@claude2 ", fmt.Sprintf("ok: #%d: now @claude2 look", r.Seq))
	p := l.page("web", second)
	if len(p.Blocks) == 0 || p.Blocks[0].Kind != api.BlockKindUser {
		t.Fatalf("the second agent's record: %+v", p.Blocks)
	}
	got := p.Blocks[0].Text
	for _, want := range []string{fmt.Sprintf("#%d: now @claude2 look", r.Seq), "<channel-context>", "Channel: \"", "(" + ch + ") | You: claude2", "text you write posts to this channel",
		"message.list channel_id=" + ch, "claude (", "]: first\n", "]: ok: #1: first\n", "]: plain words\n", "</channel-context>"} {
		if !strings.Contains(got, want) {
			t.Errorf("given without %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "plain words") != 2 { // the words, and the first agent's echo of them
		t.Errorf("given twice:\n%s", got)
	}
	// Its turn ended with nothing said in the channel with ir: its reply is said there for it.
	l.waitSaid("web", ch, " @claude2 ", fmt.Sprintf("ok: #%d: now @claude2 look", r.Seq))
	// What it was given is not a message of its own channel: only what it said is.
	for _, m := range l.said("web", second) {
		if !strings.Contains(m, " @claude2 ") {
			t.Errorf("in the second agent's own channel: %s", m)
		}
	}

	// What it was given is kept: where each part came from.
	// What it was given is kept: where each part came from, and its text as it got it.
	var ins []api.Injection
	l.want(200, "web", "GET", "/v1/internal/sessions/"+second+"/injections", nil, &ins)
	ins = turnsOf(ins)
	if n := len(ins); n == 0 || ins[0].Seq != r.Seq || !strings.Contains(string(ins[0].Record), `"prompts:channel.context.guest"`) || !strings.Contains(string(ins[0].Record), `"text":"`) {
		t.Errorf("injections: %+v", ins)
	}

	// How far each has read: the channel's first agent what it was given and said (not the
	// message that named the second, though it takes all that names nobody), the second what
	// it was given; a person as they say, never back, and not an agent by hand.
	var reads api.ChannelReads
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/reads", nil, &reads)
	if reads.End < r.Seq || len(reads.Readers) != 2 || reads.Readers[0].Member != "agent:"+first || reads.Readers[0].Seq < 1 || reads.Readers[0].Seq >= r.Seq ||
		reads.Readers[1].Nick != "claude2" || reads.Readers[1].Seq < r.Seq || reads.Readers[1].Name == "" {
		t.Errorf("reads: %+v, the message named %d", reads, r.Seq)
	}
	l.want(400, "web", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{}, nil)
	l.want(403, "agent-in:"+second, "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 1}, nil)
	// The host has read it, and is no reader on the page: it is Iridium itself there (a person's
	// reads: TestChannelPeople).
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 3}, &reads)
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 1 << 40}, &reads)
	if len(reads.Readers) != 2 || slices.ContainsFunc(reads.Readers, func(r api.Reader) bool { return !strings.HasPrefix(r.Member, "agent:") }) {
		t.Errorf("the host among the readers: %+v", reads)
	}
	// The channel's first agent taking only what names it has read what it said, not what came
	// after: the message to the second was not given to it.
	at := []api.Trigger{}
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+first, api.MemberPatch{On: &at}, nil)
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/reads", nil, &reads)
	for _, rd := range reads.Readers {
		if rd.Member == "agent:"+first && (rd.Seq < 1 || rd.Seq >= r.Seq) {
			t.Errorf("the first agent taking @ only read to %d, the message to the second %d", rd.Seq, r.Seq)
		}
	}
	every := onFrom("*")
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+first, api.MemberPatch{On: &every}, nil)

	// It speaks in the channel with ir: said there under its nick, given to whom it names.
	var sent []satori.Message
	l.wantSat(200, "agent-in:"+second, "message.create", map[string]any{"channel_id": ch, "content": "seen, @claude go on"}, &sent)
	all := l.waitSaid("web", ch, "@claude ", "seen, @claude go on", "ok: #")
	if !slices.ContainsFunc(all, func(m string) bool { return strings.Contains(m, " @claude2 seen, @claude go on") }) {
		t.Errorf("what it sent is not said under its nick:\n%s", strings.Join(all, "\n"))
	}
	// What it sent says where it is from: the stretch of its own record since it was called.
	// (What an agent writes where it was called is there as it writes it, and points at its
	// record once it is whole: a moment.) That message alone, by its id: the fake agents' echoes
	// of it (the first answers, naming the second, which answers again) carry its words too, and
	// the latest of them may still be being written.
	var page satori.BidiList[satori.Message]
	pointed := false
	for deadline := time.Now().Add(5 * time.Second); !pointed && time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
		l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch, "limit": 200}, &page)
		for _, m := range page.Data {
			if raw, _ := json.Marshal(m.Data); m.ID == sent[0].ID {
				var d satori.LogData
				_ = json.Unmarshal(raw, &d)
				pointed = d.Session == second && d.To > 0 && (d.From == nil || d.To > *d.From)
			}
		}
	}
	if !pointed {
		t.Errorf("what it sent does not point at its record")
	}
	// The members as Satori has them: of the guild, the agents of its sessions and the app's
	// logins; of the channel alone (Iridium's own), its agents with when each joined.
	var gm satori.List[satori.GuildMember]
	l.wantSat(200, "web", "guild.member.list", map[string]any{"guild_id": "loose"}, &gm)
	inGuild := map[string]satori.GuildMember{}
	for _, m := range gm.Data {
		inGuild[m.User.ID] = m
	}
	if m := inGuild["agent:"+second]; m.Nick != "claude2" || m.JoinedAt == 0 || !m.User.IsBot || inGuild["agent:"+first].Nick != "claude" {
		t.Errorf("the guild's members: %+v", gm.Data)
	}
	l.wantSat(200, "web", "guild.member.list", map[string]any{"_data": map[string]any{"channel_id": ch}}, &gm)
	if len(gm.Data) < 2 || gm.Data[0].User.ID != "agent:"+first || gm.Data[1].User.ID != "agent:"+second || gm.Data[1].JoinedAt == 0 {
		t.Errorf("the channel's members: %+v", gm.Data)
	}
	var one satori.GuildMember
	if l.wantSat(200, "web", "guild.member.get", map[string]any{"guild_id": "loose", "user_id": "agent:" + second}, &one); one.Nick != "claude2" || one.User == nil {
		t.Errorf("a member: %+v", one)
	}
	l.wantSat(422, "web", "guild.member.get", map[string]any{"guild_id": "loose", "user_id": "agent:nobody"}, nil)
	l.wantSat(400, "web", "guild.member.list", map[string]any{}, nil)

	// Its record in outline: a turn a line, the channel's message by its words alone. Once its
	// turns have settled (what it said with ir woke the first, whose echo may call it back):
	// the outline's end is then the record's.
	// Settled: no turn after the outline's end, three times in a row (an echo may wake one more
	// after idle, its words said a moment after its turn: again).
	var outline api.Outline
	for k, quiet, last := 0, 0, int64(-1); quiet < 3 && k < 100; k++ {
		l.idle(first)
		l.idle(second)
		l.wantSat(200, "agent-in:"+first, "internal/block.outline", map[string]any{"channel_id": second}, &outline)
		var after api.Outline
		l.wantSat(200, "web", "internal/block.outline", map[string]any{"channel_id": second, "from": fmt.Sprint(outline.End)}, &after)
		if quiet = quiet + 1; len(after.Turns) > 0 || outline.End != last {
			quiet = 0
		}
		last = outline.End
		time.Sleep(150 * time.Millisecond)
	}
	if len(outline.Turns) < 1 || !strings.HasPrefix(outline.Turns[0].Asked, fmt.Sprintf("#%d: now @claude2 look", r.Seq)) || strings.Contains(outline.Turns[0].Asked, "channel-context") ||
		!strings.HasPrefix(outline.Turns[0].Said, "ok: #") || outline.Turns[0].Words != 1 || outline.Turns[0].At == "" || outline.End == 0 {
		t.Errorf("outline: %+v", outline)
	}
	l.wantSat(400, "web", "internal/block.outline", map[string]any{"channel_id": second, "from": "x"}, nil)
	// Nothing after its end. Read again with the end as it is now: an echo may still wake one more
	// turn after the loop above saw it quiet (on a loaded box, -race).
	for k := 0; ; k++ {
		var now, after api.Outline
		l.wantSat(200, "web", "internal/block.outline", map[string]any{"channel_id": second}, &now)
		if l.wantSat(200, "web", "internal/block.outline", map[string]any{"channel_id": second, "from": fmt.Sprint(now.End)}, &after); len(after.Turns) == 0 {
			break
		}
		if k == 20 {
			t.Errorf("outline after the end: %+v", after)
			break
		}
		l.idle(first)
		l.idle(second)
		time.Sleep(150 * time.Millisecond)
	}

	// The fake agents echo what they get. The second keeps sending the first words that name
	// both: the first's echo calls the second back, and so on, until four agents in a row have
	// passed the chain on: then its ir is refused.
	stopped := false
	for i := range 8 {
		words := fmt.Sprintf("@claude tell @claude2 round%d", i)
		code := l.sat("agent-in:"+second, "message.create", map[string]any{"channel_id": ch, "content": words}, nil)
		if code == 409 {
			// Something it had not seen names it (the first's echo, on its way to it): read, again.
			code = l.sat("agent-in:"+second, "message.create", map[string]any{"channel_id": ch, "content": words}, nil)
		}
		if code == 400 {
			stopped = true
			break
		} else if code != 200 {
			t.Fatalf("round %d: %d", i, code)
		}
		l.waitSaid("web", second, fmt.Sprintf("round%d", i))
	}
	if !stopped {
		t.Errorf("the agents went on passing it")
	}
	// A person speaking begins anew.
	if code, _ := l.send("web", ch, api.Send{Text: "@claude2 again"}); code != 200 {
		t.Fatalf("a person after the chain stopped: %d", code)
	}
	l.waitSaid("web", second, "@claude2 again")
	if code := l.sat("agent-in:"+second, "message.create", map[string]any{"channel_id": ch, "content": "fine"}, nil); code != 200 && code != 409 {
		t.Errorf("the second agent after a person spoke: %d", code)
	}

	// An agent reads its own record and its channel.
	if code := l.sat("agent-in:"+first, "internal/block.list", map[string]any{"channel_id": first}, nil); code != 200 {
		t.Errorf("an agent reading its own record: %d", code)
	}
	if code := l.sat("agent-in:"+first, "message.list", map[string]any{"channel_id": ch}, nil); code != 200 {
		t.Errorf("an agent reading its channel: %d", code)
	}
	if code := l.sat("agent-in:"+second, "message.list", map[string]any{"channel_id": ch}, nil); code != 200 {
		t.Errorf("an agent reading a channel it is in: %d", code)
	}
	// An agent leaves: the channel one agent's again; its session stays as it is.
	ms = api.ChannelMembers{}
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/agent:"+second, nil, &ms)
	if len(ms.Members) != 3 {
		t.Fatalf("after it left: %+v", ms)
	}
	var st api.SessionState
	if l.want(200, "web", "GET", "/v1/internal/sessions/"+second, nil, &st); st.Archived {
		t.Errorf("the session of the agent that left: %+v", st.Session)
	}
	// Out of it, it is no member to take out.
	l.want(422, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/agent:"+second, nil, nil)
	code, r = l.send("web", ch, api.Send{Text: "alone again"})
	if code != 200 {
		t.Fatalf("send alone: %d", code)
	}
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: alone again", r.Seq))

	// A session there is joins as it is, under the nick it had; it keeps its own channel.
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Session: second, On: onFrom("*")}, &ms)
	if last := ms.Members[len(ms.Members)-1]; len(ms.Members) != 4 || last.Session != second || last.Nick != "claude2" || !isEveryone(last.On) {
		t.Fatalf("a session there is, joined: %+v", ms)
	}
	// Receiving everything: what a person says with no name wakes it too.
	code, r = l.send("web", ch, api.Send{Text: "to all of you"})
	if code != 200 {
		t.Fatalf("send to all: %d", code)
	}
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: to all of you", r.Seq))
	l.waitSaid("web", second, fmt.Sprintf("ok: #%d: to all of you", r.Seq))
}

// A channel's people: everyone unless chosen. One not a guest who is not among them still reads
// it, and neither speaks in it nor changes it; anyone among them changes who is. A Bot is among
// them only by name (kumo, 2026-12-04: everyone does not count for an app), else it does not see
// the channel at all.
func TestChannelPeople(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	tok := l.newApp("bot")
	bot := tok.Token
	// New: the panel's and the host's, no Bot's (the user, 2026-11-13); the Bot, once named.
	if code, _ := l.send(bot, ch, api.Send{Text: "from the bot"}); code == 200 {
		t.Fatalf("a Bot speaks in a new channel: %d", code)
	}
	l.nameIn(ch, tok.App.ID)
	// Said, not given: its agent is woken by its maker's words alone; what the Bot said it reads
	// with what next wakes it, as what it has not read of the channel.
	code, br := l.send(bot, ch, api.Send{Text: "from the bot"})
	if code != 200 || br.Seq == 0 {
		t.Fatalf("the Bot named speaks: %d %+v", code, br)
	}
	_, mr := l.send("web", ch, api.Send{Text: "and from me"})
	for _, m := range l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: and from me", mr.Seq), fmt.Sprintf("#%d [", br.Seq), "]: from the bot\n") {
		if strings.Contains(m, fmt.Sprintf(" @claude ok: #%d: from the bot", br.Seq)) {
			t.Errorf("the Bot's words woke the agent: %s", m)
		}
	}
	every := onFrom("*")
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+first, api.MemberPatch{On: &every}, nil)
	_, br = l.send(bot, ch, api.Send{Text: "the bot again"})
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: the bot again", br.Seq))
	// A person's place: where they said they read to, never back, never past the end.
	var reads api.ChannelReads
	person := func() api.Reader {
		for _, r := range reads.Readers {
			if !strings.HasPrefix(r.Member, "agent:") {
				return r
			}
		}
		return api.Reader{}
	}
	l.want(200, bot, "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 2}, &reads)
	l.want(200, bot, "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 1}, &reads)
	if p := person(); len(reads.Readers) != 2 || p.Seq != 2 || p.Member == "" || p.Name == "" || p.At == 0 {
		t.Errorf("reads with a person's: %+v", reads)
	}
	l.want(200, bot, "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 1 << 40}, &reads)
	if person().Seq != reads.End {
		t.Errorf("read past the end: %+v", reads)
	}

	// The page chooses the people: itself. Another login not a guest reads, and that is all; the
	// Bot, named no more, does not see it.
	pad := l.addPanel("pad")
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	me := ms.Me
	if me == "" || !ms.Joined {
		t.Fatalf("me: %+v", ms)
	}
	l.want(400, "web", "PUT", "/v1/internal/channels/"+ch+"/people", api.People{People: []string{"nonsense"}}, nil)
	l.want(200, "web", "PUT", "/v1/internal/channels/"+ch+"/people", api.People{People: []string{me}}, &ms)
	if !ms.Joined || len(ms.Members) != 2 || ms.Members[1].Member != me && ms.Members[0].Member != me {
		t.Fatalf("people chosen: %+v", ms)
	}
	if code := l.satAs(pad, "message.create", map[string]any{"channel_id": ch, "content": "again"}, nil); code != 403 {
		t.Errorf("one not among them speaks: %d", code)
	}
	if code := l.satAs(pad, "message.list", map[string]any{"channel_id": ch}, nil); code != 200 {
		t.Errorf("one not among them reads: %d", code)
	}
	var theirs api.ChannelMembers
	if l.asLogin(l.s.webToken, pad, "GET", "/v1/internal/channels/"+ch+"/members", nil, &theirs); theirs.Joined {
		t.Errorf("joined: %+v", theirs)
	}
	if code := l.asLogin(l.s.webToken, pad, "PUT", "/v1/internal/channels/"+ch+"/people", api.People{}, nil); code != 403 {
		t.Errorf("one not among them changes them: %d", code)
	}
	if code := l.asLogin(l.s.webToken, pad, "POST", "/v1/internal/sessions/"+first+"/interrupt", nil, nil); code != 403 {
		t.Errorf("one not among them stops the agent: %d", code)
	}
	if code := l.sat(bot, "message.list", map[string]any{"channel_id": ch}, nil); code != 422 {
		t.Errorf("the Bot named no more reads: %d", code)
	}
	code, mr = l.send("web", ch, api.Send{Text: "mine"})
	if code != 200 {
		t.Errorf("one of them speaks: %d", code)
	}
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: mine", mr.Seq))
	// The host is always one. None chosen: everyone again.
	if code, _ := l.send("socket", ch, api.Send{Text: "host"}); code != 200 {
		t.Errorf("the host speaks: %d", code)
	}
	l.want(200, "web", "PUT", "/v1/internal/channels/"+ch+"/people", api.People{}, &ms)
	if code := l.satAs(pad, "message.create", map[string]any{"channel_id": ch, "content": "back"}, nil); code != 200 {
		t.Errorf("everyone again: %d", code)
	}
	if code, _ := l.send(bot, ch, api.Send{Text: "back"}); code == 200 {
		t.Errorf("everyone's, the Bot not named, speaks: %d", code)
	}
}

// A session made with its channel's members: the agents there from the start, each a session
// of its own, its first words said in the channel, reaching whom they name.
func TestChannelCreatedWhole(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "@helper begin",
		Members: &api.ChannelSetup{Nick: "lead", Agents: []api.NewMember{{Agent: api.AgentClaude, Nick: "helper"}, {Agent: api.AgentClaude}}}})
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	ms.Members = slices.DeleteFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session == "" })
	if len(ms.Members) != 3 || ms.Members[0].Nick != "lead" || ms.Members[1].Nick != "helper" || ms.Members[2].Nick != "claude" {
		t.Fatalf("members: %+v", ms)
	}
	// The one named answers, in its own channel and, said for it, here; the others were given nothing.
	l.waitSaid("web", ms.Members[1].Session, "@helper ", "ok: #1: @helper begin")
	for _, m := range l.said("web", ch) {
		if strings.Contains(m, "@lead ") || strings.Contains(m, "@claude ") {
			t.Errorf("another answered: %s", m)
		}
	}
	if p := l.page("web", ms.Members[2].Session); len(p.Blocks) != 0 {
		t.Errorf("one not named was given: %+v", p.Blocks)
	}
	l.create(400, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Members: &api.ChannelSetup{Agents: []api.NewMember{{Agent: api.AgentClaude, Nick: "a b"}}}})
}

// A channel that is no session's, made as Satori has it (channel.create with no agent): listed
// in its folder, with no agent until one joins; what is said in it is its messages. An app
// names an agent by Satori's <at id>, as a person types its nick.
func TestChannelBare(t *testing.T) {
	t.Parallel()
	l := start(t)
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": l.work}}, &made)
	ch := made.ID
	if ch == "" || made.Name != "room" || made.Type != satori.ChannelText || made.Data == nil || !made.Data.Bare || made.Data.Agent != "" {
		t.Fatalf("made: %+v %+v", made, made.Data)
	}
	listed := false
	for _, ss := range l.sessions("web") {
		if ss.ID == ch {
			listed = ss.Bare && ss.Cwd == l.work && !ss.Archived && ss.Title == "room"
		}
	}
	if !listed {
		t.Fatalf("not listed as it is")
	}
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	if len(ms.Members) != 2 || ms.Members[0].Member != "ir_web/*" || ms.Members[1].Member != "local/*" || !ms.Joined {
		t.Fatalf("members: %+v", ms)
	}
	// Words with nobody to wake are said all the same; a slash is words too.
	code, r := l.send("web", ch, api.Send{Text: "anyone here"})
	if code != 200 || r.Seq != 1 {
		t.Fatalf("send: %d %+v", code, r)
	}
	if code, _ := l.send("web", ch, api.Send{Text: "/clear"}); code != 200 {
		t.Fatalf("send a slash: %d", code)
	}
	if all := l.said("web", ch); len(all) != 2 || !strings.Contains(all[0], "anyone here") {
		t.Fatalf("said: %v", all)
	}
	// An agent joins: a session of its own in the channel's folder; it is given what names it,
	// with what it has not seen, and answers with ir.
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	if len(ms.Members) != 3 || ms.Members[2].Session == "" || ms.Members[2].Cwd != l.work {
		t.Fatalf("members with an agent: %+v", ms)
	}
	agent, nick := ms.Members[2].Session, ms.Members[2].Nick
	tok := l.newApp("bot")
	bot := tok.Token
	l.nameIn(ch, tok.App.ID)
	var sent []satori.Message
	l.wantSat(200, bot, "message.create", map[string]any{"channel_id": ch, "content": `<at id="agent:` + agent + `"/> look at this`}, &sent)
	l.waitSaid("web", agent, "@"+nick+" look at this")
	got := l.page("web", agent).Blocks[0].Text
	for _, want := range []string{"Channel: \"room\" (" + ch + ")", "]: anyone here\n", "text you write posts to this channel"} {
		if !strings.Contains(got, want) {
			t.Errorf("given without %q:\n%s", want, got)
		}
	}
	l.wantSat(200, "agent-in:"+agent, "message.create", map[string]any{"channel_id": ch, "content": "looked"}, &sent)
	l.waitSaid(bot, ch, "@"+nick+" looked")
	// An agent's name for it does not cover the one it has; a channel with none takes it. In a turn
	// of one not a guest's (one an app began may do neither).
	if code := l.sat("agent-in:"+agent, "channel.update", map[string]any{"channel_id": ch, "data": map[string]any{"name": "mine"}}, nil); code != 403 {
		t.Errorf("an agent renames, in a turn the app began: %d", code)
	}
	l.send("web", ch, api.Send{Text: "@" + nick + " and now"})
	l.waitSaid("web", agent, "@"+nick+" and now")
	l.idle(agent)
	l.wantSat(200, "agent-in:"+agent, "channel.update", map[string]any{"channel_id": ch, "data": map[string]any{"name": "mine"}}, nil)
	var unnamed, got2 satori.Channel
	l.wantSat(200, "agent-in:"+agent, "channel.create", map[string]any{"data": map[string]any{"name": "made by an agent"}, "_data": map[string]any{"cwd": l.work}}, &unnamed)
	if l.wantSat(200, "web", "channel.get", map[string]any{"channel_id": ch}, &got2); got2.Name != "room" || unnamed.Name != "made by an agent" {
		t.Errorf("named by an agent: %q, one it made %q", got2.Name, unnamed.Name)
	}
	// Renamed and archived as a session is.
	l.wantSat(200, "socket", "channel.update", map[string]any{"channel_id": ch, "data": map[string]any{"name": "hall"}}, nil)
	l.wantSat(200, "web", "channel.delete", map[string]any{"channel_id": ch}, nil)
	for _, ss := range l.sessions("web") {
		if ss.ID == ch && (!ss.Archived || ss.Title != "hall") {
			t.Errorf("after renaming and archiving: %+v", ss)
		}
	}
	// The agent's session is as it was.
	var st api.SessionState
	if l.want(200, "web", "GET", "/v1/internal/sessions/"+agent, nil, &st); st.Archived {
		t.Errorf("the agent's session: %+v", st.Session)
	}
}

// A bare channel opened by a person can make its remote group appear in the sidebar.
// A channel with no title: the agent a message is for is asked first thing, each turn, to name it,
// its nick with it in one step while that is a default one; once people named it, not.
func TestChannelUntitledToDo(t *testing.T) {
	t.Parallel()
	l := start(t)
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"_data": map[string]any{"cwd": l.work}}, &made)
	ch := made.ID
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	agent, nick := ms.Members[len(ms.Members)-1].Session, ms.Members[len(ms.Members)-1].Nick
	todo := "To do now, before replying: this channel has no title"
	if channel.IsDefaultNick(nick) {
		todo += " and `" + nick + "` is a placeholder nick"
	}
	given := func(words string) string {
		t.Helper()
		if code, _ := l.send("web", ch, api.Send{Text: "@" + nick + " " + words}); code != 200 {
			t.Fatalf("send: %d", code)
		}
		l.waitSaid("web", agent, "@"+nick+" "+words)
		bs := l.page("web", agent).Blocks
		for i := len(bs) - 1; i >= 0; i-- {
			if strings.Contains(bs[i].Text, words) {
				return bs[i].Text
			}
		}
		t.Fatalf("%q not given: %+v", words, bs)
		return ""
	}
	for _, words := range []string{"one", "two"} {
		if got := given(words); !strings.Contains(got, "<channel-context>\n"+todo) || !strings.Contains(got, "channel.update channel_id="+ch) {
			t.Errorf("untitled, %s: %s", words, got)
		}
	}
	l.wantSat(200, "socket", "channel.update", map[string]any{"channel_id": ch, "data": map[string]any{"name": "hall"}}, nil)
	if got := given("three"); strings.Contains(got, "To do now") {
		t.Errorf("titled: %s", got)
	}
}

func TestRemoteBareChannelOwn(t *testing.T) {
	t.Parallel()
	l := start(t)
	machine := l.newApp("remote-pc").App.ID
	agent := l.agentOf(l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work}))
	body := createBody(api.NewSession{Machine: machine, Cwd: l.work})
	for _, c := range []struct {
		as  string
		own bool
	}{
		{"web", true},
		{"agent-in:" + agent, false},
	} {
		var made satori.Channel
		l.wantSat(200, c.as, "channel.create", body, &made)
		if made.Data == nil || made.Data.Own != c.own {
			t.Errorf("created as %s: %+v, want own %t", c.as, made.Data, c.own)
		}
	}
}

// An agent that speaks in a channel with ir is held to what it has seen of it: what it had not
// seen comes back with its send; too far behind, it is told to read first. Its receive set
// wakes it by who speaks; two subscribed to each other are refused. The one that started an
// agent is told when it says nothing.
func TestChannelSendCheckAndRecv(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "guest"}, &ms)
	guest := ms.Members[len(ms.Members)-1].Session
	say := func(as, to, words string) (int, api.SendReply, string) {
		t.Helper()
		var raw string
		code := l.sat(as, "message.create", map[string]any{"channel_id": to, "content": words}, &raw)
		var out []struct {
			Data api.SendReply `json:"_data"`
		}
		if json.Unmarshal([]byte(raw), &out) == nil && len(out) > 0 {
			return code, out[0].Data, raw
		}
		return code, api.SendReply{}, raw
	}

	// A little behind: sent, and what it had not seen comes back; then nothing more to see.
	code, r, raw := say("agent-in:"+guest, ch, "hello all")
	if code != 200 || !r.Said || !strings.Contains(r.Unseen, "Sent. Said in the channel since you last read it") || !strings.Contains(r.Unseen, "]: first\n") ||
		strings.Contains(r.Unseen, "channel_id=self") {
		t.Fatalf("the first send: %d %+v %s", code, r, raw)
	}
	if code, r, _ = say("agent-in:"+guest, ch, "and again"); code != 200 || r.Unseen != "" {
		t.Fatalf("with nothing unseen: %d %+v", code, r)
	}
	// Far behind: told to read first, with what there is to read; then it goes.
	for i := range 7 {
		code, sr := l.send("web", ch, api.Send{Text: fmt.Sprintf("plain %d", i)})
		if code != 200 {
			t.Fatalf("send %d: %d", i, code)
		}
		l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: plain %d", sr.Seq, i))
	}
	if code, _, raw = say("agent-in:"+guest, ch, "late"); code != 409 || !strings.Contains(raw, `"behind"`) || !strings.Contains(raw, "Not sent: 14 messages") || !strings.Contains(raw, "plain 6") {
		t.Fatalf("far behind: %d %s", code, raw)
	}
	if code, r, _ = say("agent-in:"+guest, ch, "late, having read"); code != 200 || r.Unseen != "" {
		t.Fatalf("after reading: %d %+v", code, r)
	}
	for _, m := range l.said("web", ch) {
		if strings.HasSuffix(m, " late") {
			t.Errorf("what was refused was said: %s", m)
		}
	}

	// A receive set: every person's words reach it though they name nobody; any member may
	// change any agent's set, an agent another's too, and the channel says so.
	all := onFrom("*")
	l.want(200, "agent-in:"+guest, "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+guest, api.MemberPatch{On: &all}, &ms)
	of := func(ms api.ChannelMembers, id string) api.ChannelMember {
		for _, m := range ms.Members {
			if m.Session == id {
				return m
			}
		}
		return api.ChannelMember{}
	}
	if !isEveryone(of(ms, guest).On) {
		t.Fatalf("recv set by the agent: %+v", ms.Members)
	}
	_, sr := l.send("web", ch, api.Send{Text: "to everyone"})
	l.waitSaid("web", guest, fmt.Sprintf("ok: #%d: to everyone", sr.Seq))
	l.want(422, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+guest, map[string]any{"on": onFrom("agent:" + guest)}, nil)
	l.want(422, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+guest, map[string]any{"on": onFrom("nobody")}, nil)
	var now api.ChannelMembers
	l.want(200, "agent-in:"+first, "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+guest, map[string]any{"on": []api.Trigger{}}, &now)
	if g := of(now, guest); g.Session == "" || len(g.On) != 0 {
		t.Fatalf("recv set to at: %+v", ms.Members)
	}
	l.waitSaid("web", ch, "iridium", "@guest 唤醒：被 @ 时")
	// Its turn for "to everyone" over and its call closed first: an agent still working for the
	// channel is shown what a person says there meanwhile (an overhear), whatever wakes it; only
	// one at rest is not given words that do not wake it.
	l.idle(guest)
	l.noCalls(guest)
	_, sr = l.send("web", ch, api.Send{Text: "not for the guest"})
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: not for the guest", sr.Seq))
	time.Sleep(300 * time.Millisecond)
	for _, m := range l.said("web", guest) {
		if strings.Contains(m, "not for the guest") {
			t.Errorf("given with an empty set: %s", m)
		}
	}

	// Subscribed to an agent: its turn's last words reach it. Two subscribed to each other are
	// refused as the second is set (subscribe.go ring); a command and an agent that wake each
	// other stop at MaxHops (scripts_test.go).
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+guest, map[string]any{"on": onFrom("agent:" + first)}, nil)
	_, sr = l.send("web", ch, api.Send{Text: "for the first"})
	l.waitSaid("web", guest, fmt.Sprintf("ok: #%d: for the first", sr.Seq), "@guest ok: #")
	var ring api.Error
	if l.want(422, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+first, map[string]any{"on": onFrom("*", "agent:"+guest)}, &ring); ring.Code != "bad_on" {
		t.Errorf("two subscribed to each other: %+v", ring)
	}
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+guest, map[string]any{"on": []api.Trigger{}}, nil)

	// An agent the channel's first agent started: the one that started it is told when the other
	// was called and said nothing.
	l.want(200, "agent-in:"+first, "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "kid"}, &ms)
	kid := ms.Members[len(ms.Members)-1].Session
	found := false
	for _, ss := range l.sessions("web") {
		if ss.ID == kid {
			found = ss.Spawned != nil && ss.Spawned.By == first && ss.Spawned.Channel == ch
		}
	}
	if !found {
		t.Errorf("the one it started is not marked so")
	}
	l.send("web", ch, api.Send{Text: "@kid begin (say nothing)"})
	l.waitSaid("web", ch, "iridium", "@kid 无回复（#")
	// Told in its own session, not in the channel: its answer is in its record.
	l.waitSaid("web", first, "@claude ", "kid, which you started, was called in the channel")
	// Stopped by someone: said so, and by whom (kumo, 2026-11-28).
	l.s.stoppedBy.Store(kid, "kumo")
	l.send("web", ch, api.Send{Text: "@kid again (say nothing)"})
	l.waitSaid("web", ch, "iridium", "@kid 已被 kumo 停止")
}

// A channel's face: given by one of its people, served to whoever sees it, and the channel's
// alone. An agent's (its session's) is its model's too, which a session of that model with none of
// its own has.
func TestChannelAvatar(t *testing.T) {
	t.Parallel()
	l := start(t)
	a := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", a, "ok: first")
	b := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "second"})
	l.waitReply("web", b, "ok: second")
	sa, sb := l.agentOf(a), l.agentOf(b)
	l.want(404, "web", "GET", "/v1/internal/channels/"+a+"/avatar", nil, nil)
	l.want(404, "web", "GET", "/v1/internal/channels/"+sa+"/avatar", nil, nil)
	var png bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	_ = pngpkg.Encode(&png, img)
	put := func(as, id string, body []byte) int {
		return l.do(as, "PUT", "/v1/internal/channels/"+id+"/avatar", map[string]string{"avatar": base64.StdEncoding.EncodeToString(body)}, nil)
	}
	if code := put("web", a, []byte("not an image")); code != 422 {
		t.Errorf("not an image: %d", code)
	}
	// An agent of the channel may too (kumo, 2026-11-17).
	if code := put("agent-in:"+sa, a, png.Bytes()); code != 200 {
		t.Errorf("an agent: %d", code)
	}
	if code := put("web", a, png.Bytes()); code != 200 {
		t.Fatalf("put: %d", code)
	}
	l.want(200, "web", "GET", "/v1/internal/channels/"+a+"/avatar", nil, nil)
	// The channel's alone: no model's, so neither its agent nor another channel has it.
	l.want(404, "web", "GET", "/v1/internal/channels/"+sa+"/avatar", nil, nil)
	l.want(404, "web", "GET", "/v1/internal/channels/"+b+"/avatar", nil, nil)
	// An agent's, given by itself or by a person: the other session of the model has it too, until
	// it is given its own; a's agent's own taken away, the model's stays.
	if code := put("web", sa, []byte("not an image")); code != 422 {
		t.Errorf("an agent's, not an image: %d", code)
	}
	if code := put("agent-in:"+sa, sa, png.Bytes()); code != 200 {
		t.Errorf("an agent its own: %d", code)
	}
	if code := put("web", sa, png.Bytes()); code != 200 {
		t.Fatalf("put an agent's: %d", code)
	}
	l.want(200, "web", "GET", "/v1/internal/channels/"+sa+"/avatar", nil, nil)
	l.want(200, "web", "GET", "/v1/internal/channels/"+sb+"/avatar", nil, nil)
	var u satori.User
	if l.wantSat(200, "web", "user.get", map[string]any{"user_id": "agent:" + sb}, &u); !strings.HasPrefix(u.Avatar, "/v1/internal/channels/"+sb+"/avatar?v=") {
		t.Errorf("the agent as a user: %+v", u)
	}
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+sa+"/avatar", nil, nil)
	l.want(200, "web", "GET", "/v1/internal/channels/"+sa+"/avatar", nil, nil)
	// The channel's taken away: it has none again.
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+a+"/avatar", nil, nil)
	l.want(404, "web", "GET", "/v1/internal/channels/"+a+"/avatar", nil, nil)
}

// Answering a message (<quote id/>) calls no one (kumo, 2026-11-21: only the @ in the words do);
// the agent the words call is given a line of it. @全体Agent calls every agent.
func TestChannelQuoteAndAll(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	// Named by a person, as a session's own channel was by its session's title: no line of its
	// title follows the words an agent is given there.
	l.wantSat(200, "socket", "channel.update", map[string]any{"channel_id": ch, "data": map[string]any{"name": "hall"}}, nil)
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	second := ms.Members[len(ms.Members)-1].Session
	// A turn of its own first: what it runs as (its name in the standing words) is known by then.
	// Said to its session, the words are said in a channel made for it.
	code, sr := l.send("web", second, api.Send{Text: "settle"})
	if code != 200 || sr.Session == "" || sr.Session == second || sr.Session == ch {
		t.Fatalf("send to the second: %d %+v", code, sr)
	}
	other := sr.Session
	l.waitReply("web", other, "ok: settle")

	// The second speaks with ir; a person answers it without naming it.
	var sent []satori.Message
	l.wantSat(200, "agent-in:"+second, "message.create", map[string]any{"channel_id": ch, "content": "a thought of mine"}, &sent)
	if len(sent) != 1 {
		t.Fatalf("sent: %+v", sent)
	}
	var noted []satori.Message
	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": `<quote id="` + sent[0].ID + `"/>just noting`}, &noted)
	if len(noted) != 1 {
		t.Fatalf("noted: %+v", noted)
	}
	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": `<quote id="` + sent[0].ID + `"/>@claude2 tell me more`}, nil)
	l.waitSaid("web", second, "@claude2 ", "tell me more")
	if p := l.page("web", second); !strings.Contains(p.Blocks[len(p.Blocks)-2].Text+p.Blocks[len(p.Blocks)-1].Text, "[answering #"+sent[0].ID+" claude2: a thought of mine] @claude2 tell me more") {
		t.Errorf("the second was not given the quote: %+v", p.Blocks)
	}
	for _, b := range l.page("web", second).Blocks {
		if b.Kind == api.BlockKindUser && strings.HasPrefix(b.Text, "#"+noted[0].ID+": ") {
			t.Errorf("the quote alone called it: %q", b.Text)
		}
	}
	var page satori.BidiList[satori.Message]
	// Not the last few alone: the first agent's answer to the line before, and its work, may
	// come after it.
	l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch, "limit": 20}, &page)
	quotes := 0
	for _, m := range page.Data {
		if strings.HasPrefix(m.Content, `<quote id="`+sent[0].ID+`"/>@claude2 tell me more`) {
			quotes++
		}
	}
	if quotes != 1 {
		t.Errorf("the answer as listed: %+v", page.Data)
	}
	l.wantSat(400, "web", "message.create", map[string]any{"channel_id": ch, "content": `<quote id="99999"/>no such`}, nil)

	// @全体Agent: both, though the second takes only what names it.
	code, r := l.send("web", ch, api.Send{Text: "@全体Agent roll call"})
	if code != 200 {
		t.Fatalf("send to all: %d %+v", code, r)
	}
	l.waitSaid("web", second, "@claude2 ", fmt.Sprintf("#%d: @全体Agent roll call", r.Seq))
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("#%d: @全体Agent roll call", r.Seq))

	// Given again in the same channel, neither the standing words nor "In the channel ..., as
	// before." is repeated (docs/channels.md "增量").
	var allIns []api.Injection
	l.want(200, "web", "GET", "/v1/internal/sessions/"+second+"/injections", nil, &allIns)
	// Spawned for a shared channel: its system prompt has the Title section too, as every
	// session's (kumo, 2026-11-26).
	for _, x := range allIns {
		if strings.Contains(string(x.Record), `"kind":"system"`) {
			if !strings.Contains(string(x.Record), "prompts:title") {
				t.Errorf("spawned channel agent system prompt: %s", x.Record)
			}
		}
	}
	// Its turns in this channel: the one in the channel made for it is not among them.
	ins := slices.DeleteFunc(turnsOf(allIns), func(in api.Injection) bool { return in.Channel != ch })
	if len(ins) < 2 || !strings.Contains(string(ins[0].Record), `"static":"`) || strings.Contains(string(ins[0].Record), `"full":true`) || !strings.Contains(string(ins[len(ins)-1].Record), `"full":true`) ||
		strings.Contains(string(ins[0].Record), "prompts:channel.context.guest\"") || strings.Contains(string(ins[0].Record), "prompts:channel.context.again") {
		t.Errorf("injections: %+v", ins)
	}
	p := l.page("web", second)
	given := ""
	for _, b := range p.Blocks {
		if b.Kind == api.BlockKindUser && strings.HasPrefix(b.Text, fmt.Sprintf("#%d: ", r.Seq)) {
			given = b.Text
		}
	}
	// In its record, Satori's forward: the messages given, each with its author, the call last;
	// never Iridium's standing words (those are the injections', the internal interface).
	var rec satori.BidiList[satori.Message]
	l.wantSat(200, "web", "internal/block.list", map[string]any{"channel_id": second}, &rec)
	fwds := []string{}
	for _, m := range rec.Data {
		if strings.Contains(m.Content, "<message forward>") {
			fwds = append(fwds, m.Content)
		}
	}
	again := ""
	for _, f := range fwds {
		if strings.Contains(f, fmt.Sprintf(` seq="%d"`, r.Seq)) {
			again = f
		}
	}
	// The first is the turn in the channel made for it, the next the first in this one.
	if len(fwds) < 3 || !strings.Contains(fwds[0], `<iridium:relay channel="`+other+`"`) || !strings.Contains(fwds[1], `<iridium:relay channel="`+ch+`"`) ||
		strings.Contains(fwds[0]+fwds[1], "You are claude2") || strings.Contains(fwds[0]+fwds[1], "<channel-context>") ||
		!strings.Contains(fwds[1], `<author id="local" name="Iridium"/>[answering #`+sent[0].ID+` claude2: a thought of mine] @claude2 tell me more</message></message>`) ||
		again == "" || strings.Contains(again, " full>") || !strings.HasSuffix(again, "@全体Agent roll call</message></message>") {
		t.Errorf("forwards:\n%s", strings.Join(fwds, "\n"))
	}
	if strings.Contains(given, `In the channel "`) || strings.Contains(given, "| You: claude2") {
		t.Errorf("given again in same channel with redundant header:\n%s\n%+v", given, p.Blocks)
	}
}

// Consecutive calls in the same channel omit "In the channel ..., as before." (and omit
// <channel-context> altogether when nothing else changed), while returning to the channel after a
// turn elsewhere emits the brief channel reminder without repeating full standing words.
func TestChannelBriefAndSwitch(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	second := ms.Members[len(ms.Members)-1].Session

	// First call in ch: full standing words.
	code, r1 := l.send("web", ch, api.Send{Text: "@claude2 one"})
	if code != 200 {
		t.Fatalf("send 1: %d", code)
	}
	l.waitSaid("web", ch, "@claude2 ", fmt.Sprintf("ok: #%d: @claude2 one", r1.Seq))

	// Words said to second's session are said in a channel made for it (switches active channel
	// context away from ch).
	code, dr := l.send("web", second, api.Send{Text: "direct check"})
	if code != 200 || dr.Session == "" || dr.Session == second || dr.Session == ch {
		t.Fatalf("direct send: %d %+v", code, dr)
	}
	l.waitReply("web", dr.Session, "ok: direct check")

	// Back in ch: brief reminder ("In the channel ..."), not full standing words.
	code, r2 := l.send("web", ch, api.Send{Text: "@claude2 two"})
	if code != 200 {
		t.Fatalf("send 2: %d", code)
	}
	l.waitSaid("web", ch, "@claude2 ", fmt.Sprintf("ok: #%d: @claude2 two", r2.Seq))

	var allIns []api.Injection
	l.want(200, "web", "GET", "/v1/internal/sessions/"+second+"/injections", nil, &allIns)
	var rec2 *api.Injection
	for i := range allIns {
		if allIns[i].Channel == ch && allIns[i].Seq == r2.Seq {
			rec2 = &allIns[i]
			break
		}
	}
	if rec2 == nil || strings.Contains(string(rec2.Record), `"full":true`) || !strings.Contains(string(rec2.Record), "prompts:channel.context.again") {
		t.Errorf("returned after a turn elsewhere (seq %d): %+v", r2.Seq, turnsOf(allIns))
	}
}

// A merged forward (<message forward>) is one message, kept as written for the page; the agent
// it calls reads it as lines, who said each.
func TestChannelForward(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	second := ms.Members[len(ms.Members)-1].Session
	fwd := `<message forward><message><author id="u1" name="Ann"/>a &lt; b</message><message><author id="u2" name="Bob"/>yes</message></message>`
	var sent []satori.Message
	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": "@claude2 see" + fwd}, &sent)
	if len(sent) != 1 {
		t.Fatalf("sent as %d messages: %+v", len(sent), sent)
	}
	l.waitSaid("web", ch, sent[0].ID+" ", satori.Escape(`see<message forward><message><author id="u1" name="Ann"/>a &lt; b</message>`))
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		given := ""
		for _, b := range l.page("web", second).Blocks {
			if b.Kind == api.BlockKindUser && strings.HasPrefix(b.Text, "#"+sent[0].ID+": ") {
				given = b.Text
			}
		}
		if strings.Contains(given, "@claude2 see\n[聊天记录]\nAnn: a < b\nBob: yes") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the forward as given: %q", given)
		}
	}
}

// Two people's channel: the same two, the same one; no agent; its people the two. An app starts
// none (kumo, 2026-12-04: every app limited).
func TestDirect(t *testing.T) {
	t.Parallel()
	l := start(t)
	pad := l.addPanel("pad")
	dm := func(user string, out any) int {
		return l.asLogin(l.s.webToken, pad, "POST", "/v1/internal/dm", map[string]string{"user": user}, out)
	}
	var a, b struct {
		Channel string `json:"channel"`
	}
	var e api.Error
	if code := dm("local", &e); code != 200 {
		t.Fatalf("dm: %d %+v", code, e)
	}
	dm("local", &a)
	dm("local", &b)
	if a.Channel == "" || a.Channel != b.Channel {
		t.Fatalf("dm: %q then %q", a.Channel, b.Channel)
	}
	var ms api.ChannelMembers
	l.want(200, "socket", "GET", "/v1/internal/channels/"+a.Channel+"/members", nil, &ms)
	if len(ms.Members) != 2 || ms.Members[0].Member == ms.Members[1].Member {
		t.Errorf("members: %+v", ms)
	}
	if code := dm("nobody", nil); code != 422 {
		t.Errorf("no such user: %d", code)
	}
	l.want(400, "socket", "POST", "/v1/internal/dm", map[string]string{"user": "local"}, nil)
	if code := l.asLogin(l.newApp("bot").Token, "", "POST", "/v1/internal/dm", map[string]string{"user": "local"}, nil); code != 403 {
		t.Errorf("an app starts one: %d", code)
	}
}

// A session called before its record had anything: what it says there is from line 0, kept as
// such (not dropped as "not known"); said where it was not called, from nothing.
func TestSpokeFromZero(t *testing.T) {
	k := calls{}
	k.add("s1", called{Channel: "c1", Seq: 1, From: 0})
	from := k.spoke("s1", "c1", 30)
	if from == nil || *from != 0 {
		t.Fatalf("from %v", from)
	}
	raw, _ := json.Marshal(channel.Data{Session: "s1", From: from, To: 30})
	if !strings.Contains(string(raw), `"from":0`) {
		t.Errorf("from 0 not kept: %s", raw)
	}
	if from := k.spoke("s1", "c2", 40); from != nil {
		t.Errorf("not called there: from %v", from)
	}
}

// An agent's open calls outlive a restart: kept in the store, read back by a new server's.
func TestCallsKept(t *testing.T) {
	t.Parallel()
	l := start(t)
	any := func(called) bool { return true }
	l.s.calls.add("s1", called{Channel: "c1", Seq: 4, From: 10})
	again := calls{st: l.s.st}
	if from := again.spoke("s1", "c1", 20); from == nil || *from != 10 {
		t.Errorf("spoke after a restart: from %v", from)
	}
	fresh := calls{st: l.s.st}
	if got := fresh.take("s1", any); len(got) != 1 || !got[0].Spoke || got[0].From != 20 {
		t.Errorf("taken: %+v", got)
	}
	if got := (&calls{st: l.s.st}).take("s1", any); len(got) != 0 {
		t.Errorf("taken twice: %+v", got)
	}
}

// An agent invited by the page (greet) is asked to say hello as it joins: a turn of its own,
// its words said in the channel. Without greet (ir, an agent's invite) it says nothing.
func TestChannelInviteGreets(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Greet: true}, &ms)
	l.waitSaid("web", ch, "@claude2", "邀请你加入了这个频道")
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	time.Sleep(300 * time.Millisecond)
	for _, m := range l.said("web", ch) {
		if strings.Contains(m, "@claude3 ") && !strings.Contains(m, "加入了频道") {
			t.Errorf("one invited with no greet spoke: %s", m)
		}
	}
	// No intro is asked for (kumo, 2026-11-24: intros gone).
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Greet: true}, &ms)
	l.waitSaid("web", ch, "@claude4", "邀请你加入了这个频道")
	for _, m := range l.said("web", ch) {
		// Its own words, not the channel's context it echoes after them.
		if first, _, _ := strings.Cut(m, "\n"); strings.Contains(first, "@claude4 ") && strings.Contains(first, "你还没有介绍") {
			t.Errorf("asked for an intro: %s", m)
		}
	}
}

// Invited with text: once it is in, the one inviting says "@nick text" in the channel, which
// calls it; its answer is said there. No greeting then.
func TestChannelInviteWithWords(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "tester", Text: "run the tests", Greet: true}, &ms)
	l.waitSaid("web", ch, "@tester run the tests")
	all := l.waitSaid("web", ch, "@tester", "ok: #")
	for _, m := range all {
		if strings.Contains(m, "邀请你加入了这个频道") {
			t.Errorf("greeted as well: %s", m)
		}
	}
}

// What an agent is given of earlier messages names their files, no paths (kumo, 2026-11-16).
func TestFileNames(t *testing.T) {
	t.Parallel()
	got := fileNames("look at these\n\n[附件] `/home/u/a.png`\n[文件] `/w/report.pdf`", []api.FileRef{{Name: "a.png", Path: "/home/u/a.png"}, {Name: "c.txt", Path: "/x/c.txt"}})
	if want := "look at these\n（附件：a.png、report.pdf、c.txt）"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := fileNames("plain words", nil); got != "plain words" {
		t.Errorf("no files: %q", got)
	}
}

// turnsOf are the injections that are a channel's messages (not the system prompt, other lines).
func turnsOf(ins []api.Injection) []api.Injection {
	var out []api.Injection
	for _, in := range ins {
		if strings.Contains(string(in.Record), `"kind":"turn-prefix"`) {
			out = append(out, in)
		}
	}
	return out
}

// Everything an agent is given is kept whole, with its session: its system prompt, a channel's
// message as it was given, under its number, with the channel's context.
func TestInjectionsWhole(t *testing.T) {
	t.Parallel()
	l := start(t)
	id := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first words"})
	l.waitReply("web", id, "ok: first words")
	var ins []api.Injection
	l.want(200, "web", "GET", "/v1/internal/sessions/"+l.agentOf(id)+"/injections", nil, &ins)
	var system, msg bool
	for _, in := range ins {
		r := string(in.Record)
		system = system || (strings.Contains(r, `"kind":"system"`) && strings.Contains(r, "Hosted by Iridium"))
		msg = msg || (in.Channel == id && in.Seq == 1 && strings.Contains(r, `"kind":"turn-prefix"`) && strings.Contains(r, `"prompts:channel.message"`) &&
			strings.Contains(r, `#1: first words\n\n\u003cchannel-context\u003e\n`))
	}
	if !system || !msg {
		t.Errorf("system %v, message %v: %+v", system, msg, ins)
	}
}

// A channel of no agent of its own is listed with its last words, as a session is: an agent's
// with its nick (kumo, 2026-11-16: the reply there was not shown under its name).
func TestBareChannelLast(t *testing.T) {
	t.Parallel()
	l := start(t)
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": l.work}}, &made)
	room := made.ID
	l.want(200, "web", "POST", "/v1/internal/channels/"+room+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "fish"}, nil)
	l.send("web", room, api.Send{Text: "@fish hello there"})
	l.waitSaid("web", room, "@fish ", "ok: #")
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var row *api.Session
		for _, ss := range l.sessions("web") {
			if ss.ID == room {
				row = &ss
			}
		}
		if row != nil && row.Last != nil && row.Last.Role == "assistant" && row.Last.Nick == "fish" && strings.HasPrefix(row.Last.Text, "ok: #") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the room as listed: %+v", row)
		}
	}
}

func TestForwardPreview(t *testing.T) {
	t.Parallel()
	l := start(t)
	var room satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": "room"}, "_data": map[string]any{"cwd": l.work}}, &room)
	content := `Caption <message forward><message><author name="Ann"/>hello ` + strings.Repeat("x", 250) + `</message></message>`
	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": room.ID, "content": content}, nil)

	var row satori.Channel
	l.wantSat(200, "web", "channel.get", map[string]any{"channel_id": room.ID}, &row)
	if row.Data == nil || row.Data.Last == nil || !strings.HasPrefix(row.Data.Last.Text, "Caption [聊天记录] Ann: hello ") || strings.Contains(row.Data.Last.Text, "<message") {
		t.Fatalf("sidebar preview: %+v", row.Data)
	}
	last, ok := l.s.ch.Latest(room.ID)
	if !ok || !strings.Contains(last.Text, "<message forward>") {
		t.Fatalf("forward missing from the channel log: %+v", last)
	}
}

// A channel made with an agent, with other agents in it, is listed with the last words said
// there, the others' and the people's too, not its first agent's alone (kumo, 2026-11-16).
func TestChannelLast(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "fish"}, nil)
	listed := func(what string, ok func(*api.LastSaid) bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			var row *api.Session
			for _, ss := range l.sessions("web") {
				if ss.ID == ch {
					row = &ss
				}
			}
			if row != nil && row.Last != nil && ok(row.Last) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: the channel as listed: %+v", what, row)
			}
		}
	}
	// Another agent's reply, which its first agent's record has not.
	l.send("web", ch, api.Send{Text: "@fish hello there"})
	l.waitSaid("web", ch, "@fish ", "ok: #")
	listed("fish's reply", func(last *api.LastSaid) bool {
		return last.Role == "assistant" && last.Nick == "fish" && strings.HasPrefix(last.Text, "ok: #")
	})
	// A person's words that wake nobody.
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+first, map[string]any{"on": []api.Trigger{}}, nil)
	l.send("web", ch, api.Send{Text: "just saying"})
	listed("a person's words", func(last *api.LastSaid) bool { return last.Role == "user" && last.Text == "just saying" })
}

// A channel's log shows the files its agents' words give, as a page of their records does: a
// file line in what the agent said in its turn, kept as it is taken in; a file link (ir:<id>) in
// what it sent with ir, found as it is read.
func TestChannelSaidFiles(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "guest"}, &ms)
	guest := ms.Members[len(ms.Members)-1].Session
	png := func(name string) string {
		var b bytes.Buffer
		pngpkg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2)))
		p := filepath.Join(l.work, name)
		if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Sent with ir: its link.
	lk, err := l.s.files.Link(guest, png("sent.png"))
	if err != nil {
		t.Fatal(err)
	}
	l.wantSat(200, "agent-in:"+guest, "message.create", map[string]any{"channel_id": ch, "content": "here " + lk.Markdown}, nil)
	l.waitSaid("web", ch, "@guest here", `<img src="internal:`, "/"+lk.File.Ref+`"`, `title="sent.png"`)

	// Sent with ir and _data.attachments (or _data.paths): attached under the target channel, so
	// its <img> URL points at the channel, not the caller's own session.
	att, err := l.s.files.Attach(ch, png("attached.png"))
	if err != nil {
		t.Fatal(err)
	}
	l.wantSat(200, "agent-in:"+guest, "message.create", map[string]any{"channel_id": ch, "_data": map[string]any{"text": "attached", "attachments": []string{att.Ref}}}, nil)
	l.waitSaid("web", ch, "attached", "/files/"+ch+"/"+att.Ref+`"`, `title="attached.png"`)
	if code := l.do("web", "GET", "/v1/internal/sessions/"+ch+"/files/"+att.Ref, nil, nil); code != 200 {
		t.Fatalf("get attached file: %d", code)
	}

	// Said in its turn: "ok: #<n>: look\n[文件] `<path>`", then the channel's context. Its record
	// has the file. The channel, where its words are said for it, has the words without the file:
	// what an agent says where it was called carries only the files it links (ir:), as it did for
	// every agent called in a channel not its own (answer).
	p := png("said.png")
	_, sr := l.send("web", ch, api.Send{Text: "look\n[文件] `" + p + "`"})
	l.waitSaid("web", first, "@claude ", fmt.Sprintf("ok: #%d: look", sr.Seq), `<img src="internal:`, `title="said.png"`)
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: look", sr.Seq), "said.png")
}

// An agent that works in another folder than the channel's (the user, 2026-11-18): it is told
// where the channel is and where it works; one at home is told nothing of places until then.
func TestChannelAgentElsewhere(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	other := filepath.Join(l.work, "elsewhere")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "away", Cwd: other}, &ms)
	ms.Members = slices.DeleteFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session == "" })
	if len(ms.Members) != 2 || ms.Members[1].Cwd != other {
		t.Fatalf("members: %+v", ms)
	}
	away := ms.Members[1].Session
	code, r := l.send("web", ch, api.Send{Text: "@away look"})
	if code != 200 {
		t.Fatalf("send: %d %+v", code, r)
	}
	l.waitSaid("web", away, "@away ", fmt.Sprintf("ok: #%d: @away look", r.Seq))
	p := l.page("web", away)
	if len(p.Blocks) == 0 {
		t.Fatal("nothing given")
	}
	for _, want := range []string{"Folder: host:" + l.work + ";", "- away (", "at host:" + other, "You work at host:" + other + ":", "(host:" + other + "/notes.md)"} {
		if !strings.Contains(p.Blocks[0].Text, want) {
			t.Errorf("given without %q:\n%s", want, p.Blocks[0].Text)
		}
	}
}

// An agent of the lineup that cannot be started (kumo, 2026-11-18): the channel is made all the
// same and says who is not in it; the start is not answered with an error, which left the page
// where it was to make another at each press.
func TestLineupMemberFails(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Members: &api.ChannelSetup{Agents: []api.NewMember{{Agent: api.AgentClaude, Nick: "far", Machine: "no-such-computer", Cwd: "/"}}}})
	var log satori.BidiList[satori.Message]
	l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch, "limit": 5}, &log)
	said := false
	for _, m := range log.Data {
		said = said || strings.HasPrefix(m.Content, "far（no-such-computer） 未加入：")
	}
	if !said {
		t.Errorf("the channel does not say who is not in it: %+v", log.Data)
	}
}

// An agent whose app is a guest and not named in the channel (one at another computer, kumo,
// 2026-11-18): it sees the channel it is in and the agents in it with it, and no more; it uses none
// of their sessions.
func TestMemberSeesItsChannel(t *testing.T) {
	t.Parallel()
	l := start(t)
	a, b := filepath.Join(l.work, "a"), filepath.Join(l.work, "b")
	for _, d := range []string{a, b} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: b, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	apart := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: b, Text: "apart"})
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "away", Cwd: a}, &ms)
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "near"}, &ms)
	by := map[string]string{}
	for _, m := range ms.Members {
		by[m.Nick] = m.Session
	}
	away, near := by["away"], by["near"]
	if away == "" || near == "" {
		t.Fatalf("members: %+v", ms)
	}
	far := gate.Identity{App: gate.WebApp, Login: l.addGuest("far")}
	state := func(id string) api.Session {
		st, err := l.s.m.State(id)
		if err != nil {
			t.Fatal(err)
		}
		return st.Session
	}
	in := caller{Identity: far, agent: true, session: away}
	for _, id := range []string{ch, first, near, away} {
		if !l.s.seenBy(in, state(id)) {
			t.Errorf("%s of its channel not seen", id)
		}
	}
	if l.s.seenBy(in, state(apart)) || l.s.seenBy(in, state(l.agentOf(apart))) {
		t.Error("a channel it is not in, or that one's agent, seen")
	}
	// The guest itself, no agent's session with it: what it was given alone.
	if l.s.seenBy(caller{Identity: far}, state(ch)) {
		t.Error("the guest sees a channel it was not given")
	}
	if _, err := l.s.using(in, near); err == nil {
		t.Error("it may use a session it sees only beside it")
	}
}

// When answer() creates a channel message before liveSaid attaches work to the agent's own
// message (e.g., NoticeTool flush followed by step when no twin existed yet), liveSaid updates
// that message in place instead of creating a duplicate twin.
func TestAnswerRegistersTwinNoDuplicate(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "start"})
	l.waitReply("web", ch, "ok: start")
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "helper"}, &ms)
	helper := ""
	for _, m := range ms.Members {
		if m.Nick == "helper" {
			helper = m.Session
		}
	}
	if helper == "" {
		t.Fatalf("no helper: %+v", ms)
	}
	// Simulate helper having been called in ch (call open, input taken) and saying a message in its
	// own channel without a twin yet, then answer() sending it and liveSaid() updating its work.
	inID := "in-dup-1"
	l.s.answers.took(helper, inID)
	l.s.calls.add(helper, called{Channel: ch, Seq: 1, From: 0, Input: inID})
	own, _, err := l.s.ch.Say(channel.Message{
		ChannelMessage: store.ChannelMessage{Channel: helper, Author: store.AgentMember(helper), Kind: channel.KindSaid, Text: "v0.2.69 shipped"},
		D:              channel.Data{Session: helper},
	})
	if err != nil {
		t.Fatal(err)
	}
	l.s.answer(helper, own)
	ownWithWork, ok := l.s.ch.SetWork(helper, own.Seq, func(w *channel.Work) {
		w.Steps, w.Tool, w.Running, w.From = 1, "Bash", true, 5
	})
	if !ok {
		t.Fatal("SetWork failed")
	}
	l.s.liveSaid(ownWithWork, false)
	// Wait for the serialized answers queue to drain by appending a barrier.
	done := make(chan struct{})
	l.s.answers.add(helper, func() { close(done) })
	<-done
	rows, err := l.s.ch.List(ch, 0, -1, 50)
	if err != nil {
		t.Fatal(err)
	}
	var hits []channel.Message
	for _, m := range rows {
		if m.Text == "v0.2.69 shipped" {
			hits = append(hits, m)
		}
	}
	if len(hits) != 1 {
		t.Fatalf("expected 1 message in channel, got %d: %+v", len(hits), hits)
	}
	if hits[0].D.Work == nil || hits[0].D.Work.Steps != 1 || hits[0].D.Work.From != 5 {
		t.Fatalf("expected work attached to the single message, got %+v", hits[0].D)
	}
}

// In a bare/shared channel (where agent session != channel id), when the user steers mid-turn,
// tools executed before NoticeUserRecorded stay on the old twin above the user's message; once
// NoticeUserRecorded fires (the agent truly accepted the steer into its transcript), the old twin
// settles strictly before the user block and a new twin opens directly below the user's message.
func TestSharedChannelMidTurnSteerSplitsTwinBelowUserMessage(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{
		Cwd: l.work,
		Members: &api.ChannelSetup{
			Agents: []api.NewMember{{Agent: api.AgentClaude, Nick: "worker", On: onFrom("*")}},
		},
	})
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	var worker string
	for _, m := range ms.Members {
		if m.Session != "" {
			worker = m.Session
		}
	}
	if worker == "" || worker == ch {
		t.Fatalf("expected bare channel worker != ch, got %+v", ms)
	}
	// Open a call for worker in shared channel ch and begin a live turn.
	in1 := "in-turn-1"
	l.s.answers.took(worker, in1)
	l.s.calls.add(worker, called{Channel: ch, Seq: 1, From: 0, Input: in1})
	l.s.sat.Notice(session.Notice{Session: worker, Kind: session.NoticeTurnStart})
	l.s.sat.Notice(session.Notice{Session: worker, Kind: session.NoticeWriting, Text: "Working on it."})
	l.s.sat.Notice(session.Notice{Session: worker, Kind: session.NoticeMessage, Text: "Working on it."})
	l.s.sat.Notice(session.Notice{Session: worker, Kind: session.NoticeTool, Tool: "Read"})
	// Drain satori + answers queues by waiting until twin 1 appears with steps=1.
	waitCond := func(desc string, fn func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if fn() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}
	var firstTwinSeq, firstOwnSeq int64
	waitCond("first twin created and worker has step 1", func() bool {
		ownRows, _ := l.s.ch.List(worker, 0, -1, 50)
		for _, m := range ownRows {
			if m.Text == "Working on it." && m.D.Work != nil && m.D.Work.Steps == 1 {
				firstOwnSeq = m.Seq
			}
		}
		if firstOwnSeq == 0 {
			return false
		}
		rows, _ := l.s.ch.List(ch, 0, -1, 50)
		for _, m := range rows {
			if m.Text == "Working on it." {
				firstTwinSeq = m.Seq
				return true
			}
		}
		return false
	})

	// User posts a steer message into shared channel ch.
	steerMsg, _, err := l.s.ch.Say(channel.Message{
		ChannelMessage: store.ChannelMessage{Channel: ch, Author: "ir_web/kumo", Kind: channel.KindUser, Text: "status?"},
	})
	if err != nil {
		t.Fatal(err)
	}
	in2 := "in-steer-2"
	l.s.answers.took(worker, in2)
	l.s.calls.add(worker, called{Channel: ch, Seq: steerMsg.Seq, From: 0, Input: in2})

	// Tool call BEFORE NoticeUserRecorded stays on firstOwnSeq (above steerMsg, no second twin yet).
	l.s.sat.Notice(session.Notice{Session: worker, Kind: session.NoticeTool, Tool: "Bash"})
	waitCond("step 2 still on first carrier", func() bool {
		m, ok := l.s.ch.Get(worker, firstOwnSeq)
		return ok && m.D.Work != nil && m.D.Work.Steps == 2 && m.D.Work.Running
	})
	if rows, _ := l.s.ch.List(ch, 0, -1, 50); rows[len(rows)-1].Seq != steerMsg.Seq {
		t.Fatalf("expected no message after steer before NoticeUserRecorded, got %+v", rows[len(rows)-1])
	}

	// Now the agent genuinely records steerMsg into its transcript at [400, 480).
	l.s.sat.Notice(session.Notice{Session: worker, Kind: session.NoticeUserRecorded, Text: in2, Before: 400, After: 480})
	l.s.sat.Notice(session.Notice{Session: worker, Kind: session.NoticeTool, Tool: "Edit"})
	// End the turn so the second twin's work settles into DB too.
	l.s.sat.Notice(session.Notice{Session: worker, Kind: session.NoticeTurnEnd})

	var secondTwin channel.Message
	waitCond("old twin settled before user block and new twin created below user steer", func() bool {
		first, ok := l.s.ch.Get(ch, firstTwinSeq)
		if !ok || first.D.Work == nil || first.D.Work.Running || first.D.Work.Steps != 2 || first.D.Work.To != 400 {
			return false
		}
		rows, _ := l.s.ch.List(ch, 0, -1, 50)
		for _, m := range rows {
			if m.Seq > steerMsg.Seq && m.Author == store.AgentMember(worker) && m.D.Work != nil && m.D.Work.Steps == 1 && m.D.Work.From == 480 {
				secondTwin = m
				return true
			}
		}
		return false
	})
	if secondTwin.Seq <= steerMsg.Seq {
		t.Fatalf("expected new twin seq > user steer seq (%d), got %d", steerMsg.Seq, secondTwin.Seq)
	}
}

// onFrom is one message subscription of from.
func onFrom(from ...string) []api.Trigger {
	return []api.Trigger{{Message: &api.MessageTrigger{From: from}}}
}

// isEveryone: on is the words of every person, alone.
func isEveryone(on []api.Trigger) bool {
	return len(on) == 1 && on[0].Message != nil && fmt.Sprint(on[0].Message.From) == "[*]" && len(on[0].Message.Words) == 0
}

// The list reads the channels that are no session's once, however many sessions it hosts, and
// one's name reads none of them but itself (otae, 2026-11-25: each hosted session of a list and
// each block of a page listed them all again, two queries a channel; the daemon at 350% CPU).
func TestBareChannelsReadOnce(t *testing.T) {
	t.Parallel()
	l := start(t)
	var rooms []string
	for i := range 3 {
		var made satori.Channel
		l.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]any{"name": fmt.Sprintf("room %d", i)}, "_data": map[string]any{"cwd": l.work}}, &made)
		rooms = append(rooms, made.ID)
	}
	// Sessions it hosts: each the agent of a channel made with it, which is one more channel that
	// is no session's.
	var hosted []string
	for range 4 {
		ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work})
		id := l.agentOf(ch)
		// Its agent not running: what the list asks of, whether another process runs it.
		l.want(200, "web", "POST", "/v1/internal/sessions/"+id+"/stop", nil, nil)
		rooms, hosted = append(rooms, ch), append(hosted, id)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if !slices.ContainsFunc(l.sessions("web"), func(ss api.Session) bool { return slices.Contains(hosted, ss.ID) && ss.Live }) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the agents run still")
		}
	}
	// What else runs meanwhile (a list pushed, a face drawn) reads them too, as it may: counted
	// are all of them read to find one, and one asked for that is a hosted session.
	var all, one atomic.Int64
	l.s.m.SetBare(func() []api.Session {
		if buf := make([]byte, 16<<10); bytes.Contains(buf[:runtime.Stack(buf, false)], []byte("(*Manager).found(")) {
			all.Add(1)
		}
		return l.s.bareChannels()
	}, func(id string) (api.Session, bool) {
		if slices.Contains(hosted, id) {
			one.Add(1)
		}
		return l.s.bareChannel(id)
	})
	list, err := l.s.m.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < len(rooms)+len(hosted) {
		t.Fatalf("listed %d", len(list))
	}
	if got := l.s.channelName(rooms[1]); got != "room 1" {
		t.Fatalf("a channel's name: %q", got)
	}
	if all.Load() != 0 || one.Load() != 0 {
		t.Fatalf("a list of %d hosted sessions and a name: the channels all read to find one %d times, a hosted session asked for among them %d times", len(hosted), all.Load(), one.Load())
	}
	// Named as its state names it.
	for _, id := range append(rooms, hosted...) {
		st, err := l.s.m.State(id)
		if err != nil {
			t.Fatal(err)
		}
		if want := cmp.Or(st.Name, st.Title); l.s.channelName(id) != l.s.MaskText(want) {
			t.Fatalf("%s: called %q, its state %q", id, l.s.channelName(id), want)
		}
	}
}

// 移出并归档 in one step (kumo, 2026-11-26): the member out and its session archived by the one
// request, archived first, so the list never has it out of the channel and not yet archived.
func TestRemoveAndArchive(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	var ms api.ChannelMembers
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/agent:"+second+"?archive=1", nil, &ms)
	for _, m := range ms.Members {
		if m.Member == "agent:"+second {
			t.Fatalf("still a member: %+v", ms)
		}
	}
	var st api.SessionState
	if l.want(200, "web", "GET", "/v1/internal/sessions/"+second, nil, &st); !st.Archived {
		t.Errorf("its session after 移出并归档: %+v", st.Session)
	}
	// An agent's ir may not: the channel's agent that is left, of itself.
	first := l.agentOf(ch)
	l.want(403, "agent-in:"+first, "DELETE", "/v1/internal/channels/"+ch+"/members/agent:"+first+"?archive=1", nil, nil)
}

// The channel's 归档 (kumo, 2026-11-27): an agent taken out and archived is listed with the
// members, and one request brings it back: out of the archive, in again under its nick.
func TestArchivedBack(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	nick := ""
	for _, m := range ms.Members {
		if m.Member == "agent:"+second {
			nick = m.Nick
		}
	}
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/agent:"+second+"?archive=1", nil, &ms)
	if len(ms.Archived) != 1 || ms.Archived[0].Session != second || ms.Archived[0].Nick != nick || nick == "" {
		t.Fatalf("archived: %+v (nick %q)", ms.Archived, nick)
	}
	l.want(403, "agent-in:"+l.agentOf(ch), "POST", "/v1/internal/channels/"+ch+"/archived/agent:"+second, nil, nil)
	ms = api.ChannelMembers{}
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/archived/agent:"+second, nil, &ms)
	back := false
	for _, m := range ms.Members {
		back = back || (m.Member == "agent:"+second && m.Nick == nick)
	}
	if !back || len(ms.Archived) != 0 {
		t.Fatalf("not back: %+v", ms)
	}
	var st api.SessionState
	if l.want(200, "web", "GET", "/v1/internal/sessions/"+second, nil, &st); st.Archived {
		t.Errorf("still archived: %+v", st.Session)
	}
	// Once only.
	l.want(422, "web", "POST", "/v1/internal/channels/"+ch+"/archived/agent:"+second, nil, nil)
	// Out again without archiving: not in the 归档.
	ms = api.ChannelMembers{}
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/agent:"+second, nil, &ms)
	if len(ms.Archived) != 0 {
		t.Fatalf("listed without being archived: %+v", ms.Archived)
	}
}

// A forward's messages' files go with it (kumo, 2026-12-04: a picture forwarded was only its
// name): each file element naming a file the sender may read (ref and of, or its internal: URL)
// is copied to the message the forward goes in, its element left with the new ref; one the sender
// may not read, or not there, is its name in brackets.
func TestChannelForwardFiles(t *testing.T) {
	t.Parallel()
	l := start(t)
	from := l.create(200, "socket", api.NewSession{Cwd: l.work})
	to := l.create(200, "socket", api.NewSession{Cwd: l.work})
	l.wantSat(200, "socket", "message.create", map[string]any{"channel_id": from,
		"content": `look<img src="data:image/png;base64,` + testagent.TinyPNG + `" title="a.png"/>`}, nil)
	last := func(ch string) satori.Message {
		t.Helper()
		var page satori.BidiList[satori.Message]
		l.wantSat(200, "socket", "message.list", map[string]any{"channel_id": ch, "limit": 50}, &page)
		if len(page.Data) == 0 {
			t.Fatalf("no message in %s", ch)
		}
		return page.Data[len(page.Data)-1]
	}
	// The file as message.list gives it: its internal: URL, its session and ref in it.
	file := regexp.MustCompile(`<img src="(internal:[^"]+/files/([^/"]+)/([^/"]+))"`)
	m := file.FindStringSubmatch(last(from).Content)
	if m == nil {
		t.Fatalf("the picture as listed: %s", last(from).Content)
	}
	src, of, ref := m[1], m[2], m[3]
	fwd := `<message forward><message id="1"><author id="local" name="me"/>look` +
		`<img ref="` + ref + `" of="` + of + `" title="a.png" link="abcdefghij"/>` +
		`<img src="` + src + `" title="again.png"/>` +
		`<img ref="nosuchref" of="` + of + `" title="gone.png"/>` +
		`<file ref="` + ref + `" of="no-such-session" title="far.bin"/></message></message>`
	l.wantSat(200, "socket", "message.create", map[string]any{"channel_id": to, "content": "see " + fwd}, nil)
	got := last(to).Content
	kept := regexp.MustCompile(`<img ref="([^"]+)" title="a\.png" link="abcdefghij"/><img ref="([^"]+)" title="again\.png"/>\[gone\.png\]\[far\.bin\]`).FindStringSubmatch(satori.Unescape(got))
	if kept == nil || kept[1] == ref || strings.Contains(got, `of=`) {
		t.Fatalf("the forward as kept: %s", got)
	}
	// Both are files of the new message, in its channel, and read there.
	for _, r := range kept[1:] {
		if !strings.Contains(got, "/files/"+to+"/"+r+`"`) {
			t.Errorf("%s is not a file of the message: %s", r, got)
		}
		l.want(200, "socket", "GET", "/v1/internal/sessions/"+to+"/files/"+r, nil, nil)
	}
}
