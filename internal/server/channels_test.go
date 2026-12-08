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
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/route"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

// said are channel id's messages as as sees them: "<n> <who> <words>" each; for a session's id,
// its record's blocks (below).
func (l *live) said(as, id string) []string {
	l.t.Helper()
	// A session is no channel (docs/route.md): what was said to it and what it said are its
	// record's blocks, each "<at> <kind> <text>".
	if _, is := l.s.ch.Channel(id); !is {
		if _, err := l.s.ss.State(id); err == nil {
			var out []string
			for _, b := range l.page(as, id).Blocks {
				if b.Text != "" {
					out = append(out, fmt.Sprintf("%s %s %s", b.At, b.Kind, b.Text))
				}
			}
			return out
		}
	}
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
		who := "-" // an event by no one
		if m.User != nil {
			who = m.User.ID
		}
		if d.Kind == "event" {
			who = "event:" + strings.TrimPrefix(who, "-") // an event, by whom
		} else if id, ok := strings.CutPrefix(who, "agent:"); ok {
			// Its name in the channel, else its own, else as the page shows one with none.
			who = "@" + l.s.ch.Shown(id)
			if m.Member != nil && m.Member.Nick != "" {
				who = "@" + m.Member.Nick
			} else if m.User.Name != "" {
				who = "@" + m.User.Name
			}
		}
		out = append(out, fmt.Sprintf("%s %s %s", m.ID, who, m.Content))
	}
	return out
}

// waitSaid waits until one of channel id's messages has every one of parts.
// givenWith is the last of session id's inputs with words in it, as it was given them (its
// record's user block), waited for a while; "" none.
func (l *live) givenWith(id, words string) string {
	l.t.Helper()
	given := ""
	for deadline := time.Now().Add(10 * time.Second); given == "" && time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
		for _, bl := range l.page("web", id).Blocks {
			if bl.Kind == api.BlockKindUser && strings.Contains(bl.Text, words) {
				given = bl.Text
			}
		}
	}
	return given
}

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
// what it has not seen of the channel; what it says in its turn is in its record and said in the
// channel that called it, and it speaks in other channels with ir. Agents naming each other pass the chain on, four times at most.
func TestChannelOfSeveral(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)

	// One agent: the default members, the panel's logins, the owner's among them (no Bot's), and
	// its agent, a session of its own, woken by its maker's words (its login's, as the + panel's
	// 仅自己; never all of the panel's, which 唤醒 has no row for).
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	if len(ms.Members) != 2 || ms.Members[0].Member != "ir_web/*" || first == ch || ms.Members[1].Session != first ||
		channel.EncodeTriggers(ms.Members[1].On) != `[{"message":{"from":["`+ms.Me+`"]}}]` || !strings.HasPrefix(ms.Me, "ir_web/") || !ms.Joined {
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
	if raw, _ := json.Marshal(joined.Data[0].Data); !strings.HasSuffix(joined.Data[0].Content, " 邀请 @claude2 加入了频道") || joined.Data[0].User == nil || !strings.Contains(string(raw), `"kind":"event"`) || strings.Contains(string(raw), `"by"`) || !strings.Contains(string(raw), `"type":"join"`) || !strings.Contains(string(raw), `"nick":"claude2"`) {
		t.Errorf("the line of the joining: %+v %s", joined.Data[0], raw)
	}
	if second == "" || second == ch || second == first {
		t.Fatalf("the second agent's session: %+v", ms.Members[2])
	}
	// It is no channel; it is listed as any session, marked with the channel it is a member of
	// and where it was started.
	l.want(422, "web", "GET", "/v1/internal/channels/"+second+"/members", nil, nil)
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

	// Named: it gets the channel's words (docs/inputs.md): the members, what it has not seen,
	// each message once, the one that calls it last. What it says in its turn is in its record,
	// and said in this one for it.
	code, r = l.send("web", ch, api.Send{Text: "now @claude2 look"})
	if code != 200 {
		t.Fatalf("send naming: %d %+v", code, r)
	}
	l.waitSaid("web", second, fmt.Sprintf("ok: #%d: now <at name=\"claude2\"/> look", r.Seq))
	p := l.page("web", second)
	if len(p.Blocks) == 0 || p.Blocks[0].Kind != api.BlockKindUser {
		t.Fatalf("the second agent's record: %+v", p.Blocks)
	}
	got := p.Blocks[0].Text
	for _, want := range []string{`<channel id="` + ch + `">`, `<member name="claude2" id="agent:` + second + `"/>`, `<member name="claude" id="agent:` + first + `"/>`,
		`<message id="1"><author name="` + meName + `"/>first</message>`, `<author name="claude"/>ok: #1: first</message>`, `>plain words</message>`,
		fmt.Sprintf(`<message id="%d"><author name="`+meName+`"/>now <at name="claude2"/> look</message>`+"\n</channel>", r.Seq)} {
		if !strings.Contains(got, want) {
			t.Errorf("given without %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "plain words") != 2 { // the words, and the first agent's echo of them
		t.Errorf("given twice:\n%s", got)
	}
	// Its turn ended with nothing said in the channel with ir: its reply is said there for it.
	l.waitSaid("web", ch, " @claude2 ", fmt.Sprintf("ok: #%d: now <at name=\"claude2\"/> look", r.Seq))
	// What it was given is in its record as it was given; what it said, by it.
	for _, m := range l.said("web", second) {
		if !strings.Contains(m, `<at name="claude2"/>`) && !strings.Contains(m, " user <") {
			t.Errorf("in the second agent's record: %s", m)
		}
	}

	// What it was given is kept: each part's sections, and its text as it got it.
	var ins []api.Injection
	l.want(200, "web", "GET", "/v1/internal/sessions/"+second+"/injections", nil, &ins)
	ins = turnsOf(ins)
	if n := len(ins); n == 0 || ins[0].Seq != r.Seq || !strings.Contains(string(ins[0].Record), `{"name":"members","chars":`) || !strings.Contains(string(ins[0].Record), `"text":"`) {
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
	// The owner has read it: a reader as any person is (TestChannelPeople).
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 3}, &reads)
	reads = api.ChannelReads{}
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 1 << 40}, &reads)
	if len(reads.Readers) != 3 || !slices.ContainsFunc(reads.Readers, func(r api.Reader) bool { return r.Member == "ir_web/"+l.s.meID() && r.Name == meName }) {
		t.Errorf("the owner among the readers: %+v", reads)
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

	// It speaks in the channel with ir: said there under its nick, given to whom it names
	// (<at name>, kept as Satori's <at id>; docs/inputs.md "@").
	var sent []satori.Message
	l.wantSat(200, "agent-in:"+second, "message.create", map[string]any{"channel_id": ch, "content": `seen, <at name="claude"/> go on`}, &sent)
	all := l.waitSaid("web", ch, "@claude ", `seen, <at name="claude"/> go on`, "ok: #")
	if !slices.ContainsFunc(all, func(m string) bool {
		return strings.Contains(m, ` @claude2 seen, <at id="agent:`+first+`" name="claude"/> go on`)
	}) {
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
	if m := inGuild["agent:"+second]; m.User.Name != "claude2" || m.Nick != "" || m.JoinedAt == 0 || !m.User.IsBot || inGuild["agent:"+first].User.Name != "claude" {
		t.Errorf("the guild's members: %+v", gm.Data)
	}
	// Of the channel: its name there is its member's nick (docs/channels.md "称呼").
	l.wantSat(200, "web", "guild.member.list", map[string]any{"_data": map[string]any{"channel_id": ch}}, &gm)
	if len(gm.Data) < 2 || gm.Data[0].User.ID != "agent:"+first || gm.Data[1].User.ID != "agent:"+second || gm.Data[1].JoinedAt == 0 || gm.Data[1].Nick != "claude2" {
		t.Errorf("the channel's members: %+v", gm.Data)
	}
	var one satori.GuildMember
	if l.wantSat(200, "web", "guild.member.get", map[string]any{"guild_id": "loose", "user_id": "agent:" + second}, &one); one.User == nil || one.User.Name != "claude2" {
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
	if len(outline.Turns) < 1 || outline.Turns[0].Asked != "now @claude2 look" ||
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
		words := fmt.Sprintf(`<at name="claude"/> tell <at name="claude2"/> round%d`, i)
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
	l.waitSaid("web", second, `<at name="claude2"/> again`)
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
	if len(ms.Members) != 2 {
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

	// A session there is joins as it is, under the nick it had; its record goes on.
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Session: second, On: onFrom("*")}, &ms)
	if last := ms.Members[len(ms.Members)-1]; len(ms.Members) != 3 || last.Session != second || last.Nick != "claude2" || !isEveryone(last.On) {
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
	l.waitSaid("web", first, fmt.Sprintf(`<message id="%d">`, br.Seq), ">from the bot</message>", fmt.Sprintf(`<message id="%d">`, mr.Seq))
	for _, m := range l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: and from me", mr.Seq)) {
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
	// The agent's session is no channel: whoever may use it stops it (kumo, 2026-12-06).
	if code := l.asLogin(l.s.webToken, pad, "POST", "/v1/internal/sessions/"+first+"/interrupt", nil, nil); code != 200 {
		t.Errorf("one not among them, who may use the session, stops the agent: %d", code)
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
	// The one named answers, in its record and, said for it, here; the others were given nothing.
	l.waitSaid("web", ms.Members[1].Session, "ok: #1: <at name=\"helper\"/> begin")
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
	if ch == "" || made.Name != "room" || made.Type != satori.ChannelText || made.Data == nil || !made.Data.Channel || made.Data.Agent != "" {
		t.Fatalf("made: %+v %+v", made, made.Data)
	}
	listed := false
	for _, ss := range l.sessions("web") {
		if ss.ID == ch {
			listed = ss.Channel && ss.Cwd == l.work && !ss.Archived && ss.Title == "room"
		}
	}
	if !listed {
		t.Fatalf("not listed as it is")
	}
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	if len(ms.Members) != 1 || ms.Members[0].Member != "ir_web/*" || !ms.Joined {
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
	if len(ms.Members) != 2 || ms.Members[1].Session == "" || ms.Members[1].Cwd != l.work {
		t.Fatalf("members with an agent: %+v", ms)
	}
	agent, nick := ms.Members[1].Session, ms.Members[1].Nick
	tok := l.newApp("bot")
	bot := tok.Token
	l.nameIn(ch, tok.App.ID)
	var sent []satori.Message
	l.wantSat(200, bot, "message.create", map[string]any{"channel_id": ch, "content": `<at id="agent:` + agent + `"/> look at this`}, &sent)
	l.waitSaid("web", agent, `<at name="`+nick+`"/> look at this`)
	got := l.page("web", agent).Blocks[0].Text
	for _, want := range []string{`<channel id="` + ch + `" name="room">`, `<member name="bot" id="` + tok.App.ID + `/`, `<author name="` + meName + `"/>anyone here</message>`} {
		if !strings.Contains(got, want) {
			t.Errorf("given without %q:\n%s", want, got)
		}
	}
	l.wantSat(200, "agent-in:"+agent, "message.create", map[string]any{"channel_id": ch, "content": "looked"}, &sent)
	l.waitSaid(bot, ch, "@"+nick+" looked")
	// An agent names a channel, whatever name it has (kumo, 2026-12-06). In a turn of one not a
	// guest's (one an app began may not).
	if code := l.sat("agent-in:"+agent, "channel.update", map[string]any{"channel_id": ch, "data": map[string]any{"name": "mine"}}, nil); code != 403 {
		t.Errorf("an agent renames, in a turn the app began: %d", code)
	}
	l.send("web", ch, api.Send{Text: "@" + nick + " and now"})
	l.waitSaid("web", agent, `<at name="`+nick+`"/> and now`)
	l.idle(agent)
	l.wantSat(200, "agent-in:"+agent, "channel.update", map[string]any{"channel_id": ch, "data": map[string]any{"name": "mine"}}, nil)
	var unnamed, got2 satori.Channel
	l.wantSat(200, "agent-in:"+agent, "channel.create", map[string]any{"data": map[string]any{"name": "made by an agent"}, "_data": map[string]any{"cwd": l.work}}, &unnamed)
	if l.wantSat(200, "web", "channel.get", map[string]any{"channel_id": ch}, &got2); got2.Name != "mine" || unnamed.Name != "made by an agent" {
		t.Errorf("named by an agent: %q, one it made %q", got2.Name, unnamed.Name)
	}
	// Renamed by a person: the agent is given the new name, and who gave it (docs/inputs.md).
	l.wantSat(200, "socket", "channel.update", map[string]any{"channel_id": ch, "data": map[string]any{"name": "hall"}}, nil)
	l.send("web", ch, api.Send{Text: "@" + nick + " renamed"})
	l.waitSaid("web", agent, `<at name="`+nick+`"/> renamed`)
	if bs := l.page("web", agent).Blocks; !slices.ContainsFunc(bs, func(b api.Block) bool {
		return b.Kind == api.BlockKindUser && strings.Contains(b.Text, `<channel id="`+ch+`" name="hall" named-by="`)
	}) {
		t.Errorf("not told the new name and who gave it: %+v", bs)
	}
	// Archived as a session is.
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

// A channel with no title: the agent a message is for is asked to name it (<channel><todo>),
// the first time and again every ledger.TodoEvery calls (docs/inputs.md); once people named it,
// not.
func TestChannelUntitledToDo(t *testing.T) {
	t.Parallel()
	l := start(t)
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"_data": map[string]any{"cwd": l.work}}, &made)
	ch := made.ID
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	agent, nick := ms.Members[len(ms.Members)-1].Session, ms.Members[len(ms.Members)-1].Nick
	todo := "<todo>name this channel: ir api channel.update channel_id=" + ch
	given := func(words string) string {
		t.Helper()
		if code, _ := l.send("web", ch, api.Send{Text: "@" + nick + " " + words}); code != 200 {
			t.Fatalf("send: %d", code)
		}
		l.waitSaid("web", agent, `<at name="`+nick+`"/> `+words)
		bs := l.page("web", agent).Blocks
		for i := len(bs) - 1; i >= 0; i-- {
			if bs[i].Kind == api.BlockKindUser && strings.Contains(bs[i].Text, words) {
				return bs[i].Text
			}
		}
		t.Fatalf("%q not given: %+v", words, bs)
		return ""
	}
	if got := given("one"); !strings.Contains(got, todo) {
		t.Errorf("untitled, first: %s", got)
	}
	if got := given("two"); strings.Contains(got, "<todo>") {
		t.Errorf("untitled, asked again at once: %s", got)
	}
	l.wantSat(200, "socket", "channel.update", map[string]any{"channel_id": ch, "data": map[string]any{"name": "hall"}}, nil)
	if got := given("three"); strings.Contains(got, "<todo>") {
		t.Errorf("titled: %s", got)
	}
}

// A channel's folder group is given as its members table is (docs/inputs.md): the first time,
// not again till it changes; renamed, given anew.
func TestChannelGuildGiven(t *testing.T) {
	t.Parallel()
	l := start(t)
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"_data": map[string]any{"cwd": l.work}}, &made)
	ch := made.ID
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	agent, nick := ms.Members[len(ms.Members)-1].Session, ms.Members[len(ms.Members)-1].Nick
	given := func(words string) string {
		t.Helper()
		if code, _ := l.send("web", ch, api.Send{Text: "@" + nick + " " + words}); code != 200 {
			t.Fatalf("send: %d", code)
		}
		l.waitSaid("web", agent, `<at name="`+nick+`"/> `+words)
		bs := l.page("web", agent).Blocks
		for i := len(bs) - 1; i >= 0; i-- {
			if bs[i].Kind == api.BlockKindUser && strings.Contains(bs[i].Text, words) {
				return bs[i].Text
			}
		}
		t.Fatalf("%q not given: %+v", words, bs)
		return ""
	}
	// In no group: its own folder.
	if got := given("one"); !strings.Contains(got, `<guild folder="host:`+l.work+`"/>`) {
		t.Errorf("in none: %s", got)
	}
	if got := given("two"); strings.Contains(got, "<guild") {
		t.Errorf("given again unchanged: %s", got)
	}
	// Put in a group: the group.
	id, err := l.s.st.AddWorkspace("proj", l.work)
	if err != nil {
		t.Fatal(err)
	}
	gid := strconv.FormatInt(id, 10)
	if err := l.s.st.Move(ch, id); err != nil {
		t.Fatal(err)
	}
	if got := given("three"); !strings.Contains(got, `<guild id="`+gid+`" name="proj" folder="host:`+l.work+`"/>`) {
		t.Errorf("in a group: %s", got)
	}
	// The group renamed: given anew.
	if err := l.s.st.RenameWorkspace(id, "renamed"); err != nil {
		t.Fatal(err)
	}
	if got := given("four"); !strings.Contains(got, `<guild id="`+gid+`" name="renamed" folder="host:`+l.work+`"/>`) {
		t.Errorf("renamed: %s", got)
	}
}

// A channel dragged to its place holds it till its next words, then goes up by them (kumo,
// 2026-12-06).
func TestChannelDraggedTillWords(t *testing.T) {
	t.Parallel()
	l := start(t)
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"_data": map[string]any{"cwd": l.work}}, &made)
	if err := l.s.st.SetOrder(made.ID, 12345); err != nil {
		t.Fatal(err)
	}
	if o := l.s.st.Overlay(made.ID).Order; o != 12345 {
		t.Fatalf("dragged: %v", o)
	}
	if code, _ := l.send("web", made.ID, api.Send{Text: "hello"}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	if o := l.s.st.Overlay(made.ID).Order; o != 0 {
		t.Errorf("after words, still where dragged: %v", o)
	}
}

func TestRemoteBareChannelOwn(t *testing.T) {
	t.Parallel()
	l := start(t)
	if _, _, err := l.s.gate().CreateApp("remote-pc", api.TypeComputer); err != nil {
		t.Fatal(err)
	}
	agent := l.agentOf(l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work}))
	body := createBody(api.NewSession{Cwd: "remote-pc:" + l.work})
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
	if code != 200 || !r.Said || !strings.HasPrefix(r.Unseen, `<channel id="`+ch+`">`) || !strings.Contains(r.Unseen, `<author name="`+meName+`"/>first</message>`) ||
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
	l.waitSaid("web", ch, "event:", "@guest 唤醒：被 @ 时")
	// Its turn for "to everyone" over and its call closed first: words that do not wake it are
	// not given (nor would they be while it works: no overhearing).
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
	l.waitSaid("web", guest, fmt.Sprintf("ok: #%d: for the first", sr.Seq), " assistant ok: #")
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
	l.waitSaid("web", ch, "event:", "@kid 无回复（#")
	// Told in its own session, not in the channel: its answer is in its record.
	l.waitSaid("web", first, "kid, which you started, was called in channel")
	// Stopped by someone: said so, and by whom (kumo, 2026-11-28).
	l.s.relay.MarkStopped(kid, satori.User{ID: "kumo", Name: "kumo"})
	l.send("web", ch, api.Send{Text: "@kid again (say nothing)"})
	l.waitSaid("web", ch, "event:", "@kid 已被 kumo 停止")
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
	// Named by a person: no line of its title follows the words an agent is given there.
	l.wantSat(200, "socket", "channel.update", map[string]any{"channel_id": ch, "data": map[string]any{"name": "hall"}}, nil)
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	second := ms.Members[len(ms.Members)-1].Session
	// A turn of its own first: what it runs as (its name in the standing words) is known by then.
	// Called in another channel it is a member of.
	other, _ := l.callIn("web", second, "settle")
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
	l.waitSaid("web", second, `<at name="claude2"/> tell me more`)
	if p := l.page("web", second); !slices.ContainsFunc(p.Blocks, func(b api.Block) bool {
		return b.Kind == api.BlockKindUser && strings.Contains(b.Text, `<quote id="`+sent[0].ID+`"/><at name="claude2"/> tell me more</message>`)
	}) {
		t.Errorf("the second was not given the quote: %+v", p.Blocks)
	}
	for _, b := range l.page("web", second).Blocks {
		if b.Kind == api.BlockKindAssistant && strings.HasPrefix(b.Text, "ok: #"+noted[0].ID+": ") {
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
	l.waitSaid("web", second, fmt.Sprintf(`ok: #%d: <at role="agent"/> roll call`, r.Seq))
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf(`ok: #%d: <at role="agent"/> roll call`, r.Seq))

	// Given again in the same channel: the members table not again, the messages it had not seen
	// alone (docs/inputs.md "账").
	var allIns []api.Injection
	l.want(200, "web", "GET", "/v1/internal/sessions/"+second+"/injections", nil, &allIns)
	// (Its calls: not what came back with its own send, Seq 0.)
	ins := slices.DeleteFunc(turnsOf(allIns), func(in api.Injection) bool { return in.Channel != ch || in.Seq == 0 })
	slices.SortFunc(ins, func(a, b api.Injection) int { return cmp.Compare(a.Seq, b.Seq) })
	for i, in := range ins {
		if strings.Contains(string(in.Record), `{"name":"members"`) != (i == 0) {
			t.Errorf("injections: %+v", ins)
		}
	}
	if len(ins) < 2 {
		t.Errorf("injections: %+v", ins)
	}
	// In its record, Satori's forward: the messages given, each with its author, as words (a
	// mention as @name), the call last; never Iridium's words (those are the injections', the
	// internal interface).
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
		strings.Contains(fwds[0]+fwds[1], "<members>") || strings.Contains(fwds[0]+fwds[1], "<todo>") ||
		!strings.Contains(fwds[1], `<author id="`+l.s.meID()+`" name="`+meName+`"/>@claude2 tell me more</message></message>`) ||
		again == "" || !strings.HasSuffix(again, `@全体Agent roll call</message></message>`) {
		t.Errorf("forwards:\n%s", strings.Join(fwds, "\n"))
	}
}

// Each channel has a ledger of its own (docs/inputs.md "账"): called back in a channel after a
// turn in another, the agent is given its messages alone, its members table not again.
func TestChannelBriefAndSwitch(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	second := ms.Members[len(ms.Members)-1].Session

	// First call in ch: its members table with the messages.
	code, r1 := l.send("web", ch, api.Send{Text: "@claude2 one"})
	if code != 200 {
		t.Fatalf("send 1: %d", code)
	}
	l.waitSaid("web", ch, "@claude2 ", fmt.Sprintf("ok: #%d: <at name=\"claude2\"/> one", r1.Seq))

	// Called in another channel it is a member of (switches active channel context away from ch).
	other, _ := l.callIn("web", second, "direct check")
	l.waitReply("web", other, "ok: direct check")

	// Back in ch: the messages alone.
	code, r2 := l.send("web", ch, api.Send{Text: "@claude2 two"})
	if code != 200 {
		t.Fatalf("send 2: %d", code)
	}
	l.waitSaid("web", ch, "@claude2 ", fmt.Sprintf("ok: #%d: <at name=\"claude2\"/> two", r2.Seq))

	var allIns []api.Injection
	l.want(200, "web", "GET", "/v1/internal/sessions/"+second+"/injections", nil, &allIns)
	var rec2 *api.Injection
	for i := range allIns {
		if allIns[i].Channel == ch && allIns[i].Seq == r2.Seq {
			rec2 = &allIns[i]
			break
		}
	}
	if rec2 == nil || strings.Contains(string(rec2.Record), `{"name":"members"`) || !strings.Contains(string(rec2.Record), `{"name":"messages"`) {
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
			if b.Kind == api.BlockKindUser && strings.Contains(b.Text, `<message id="`+sent[0].ID+`">`) {
				given = b.Text
			}
		}
		if strings.Contains(given, `<at name="claude2"/> see`+"\n[聊天记录]\nAnn: a &lt; b\nBob: yes</message>") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the forward as given: %q", given)
		}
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
	l.waitSaid("web", ch, "@claude2", "invited you to this channel")
	// Asked in its <iridium>, not by a message of Iridium's: its join among the channel's words,
	// Iridium no member of it (kumo, 2026-12-07).
	given := ""
	for _, b := range l.page("web", ms.Members[len(ms.Members)-1].Session).Blocks {
		if b.Kind == api.BlockKindUser && strings.Contains(b.Text, "invited you to this channel") {
			given = b.Text
		}
	}
	if !strings.Contains(given, "invited you to this channel: greet everyone in a sentence or two, saying who you are.") ||
		!regexp.MustCompile(`<event id="\d+" type="join" by="[^"]+"><at name="claude2"/> joined</event>`).MatchString(given) ||
		strings.Contains(given, `name="iridium"`) || strings.Contains(given, `name="system"`) || !strings.HasSuffix(given, "</event>\n</channel>") {
		t.Errorf("the greeting as given: %q", given)
	}
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
	time.Sleep(300 * time.Millisecond)
	for _, m := range l.said("web", ch) {
		if strings.Contains(m, "@claude3 ") && !strings.Contains(m, "加入了频道") {
			t.Errorf("one invited with no greet spoke: %s", m)
		}
	}
	// No intro is asked for (kumo, 2026-11-24: intros gone).
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Greet: true}, &ms)
	l.waitSaid("web", ch, "@claude4", "invited you to this channel")
	for _, m := range l.said("web", ch) {
		// Its own words, not the channel's context it echoes after them.
		if first, _, _ := strings.Cut(m, "\n"); strings.Contains(first, "@claude4 ") && strings.Contains(first, "你还没有介绍") {
			t.Errorf("asked for an intro: %s", m)
		}
	}
}

// Invited with text: once it is in, the one inviting says "<at id/> text" in the channel, which
// calls it; its answer is said there. No greeting then.
func TestChannelInviteWithWords(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "first"})
	l.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "tester", Text: "run the tests", Greet: true}, &ms)
	l.waitSaid("web", ch, `<at id="agent:`+ms.Members[len(ms.Members)-1].Session+`" name="tester"/> run the tests`)
	all := l.waitSaid("web", ch, "@tester", "ok: #")
	for _, m := range all {
		if strings.Contains(m, "invited you to this channel") {
			t.Errorf("greeted as well: %s", m)
		}
	}
}

// turnsOf are the injections that are a channel's messages (not the system prompt, other lines).
func turnsOf(ins []api.Injection) []api.Injection {
	var out []api.Injection
	for _, in := range ins {
		if strings.Contains(string(in.Record), `"kind":"channel"`) {
			out = append(out, in)
		}
	}
	return out
}

// Everything an agent is given is kept whole, with its session: its system prompt, a channel's
// words as they were given, the message under its number, each part's sections with their sizes
// (docs/inputs.md "记账").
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
		system = system || (strings.Contains(r, `"kind":"system"`) && strings.Contains(r, `{"name":"rules","chars":`))
		msg = msg || (in.Channel == id && in.Seq == 1 && strings.Contains(r, `"kind":"channel"`) && strings.Contains(r, `{"name":"messages","chars":`) &&
			strings.Contains(r, `\u003cmessage id=\"1\"\u003e`) && strings.Contains(r, `/\u003efirst words\u003c/message\u003e`))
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
	l.waitSaid("web", first, fmt.Sprintf("ok: #%d: look", sr.Seq), "said.png")
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: look", sr.Seq), "said.png")
}

// An agent that works in another folder than the channel's (the user, 2026-11-18): its system
// prompt says where it works (<self driver-workspace>); the channel's words say nothing of places
// (docs/inputs.md).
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
	l.waitSaid("web", away, fmt.Sprintf("ok: #%d: <at name=\"away\"/> look", r.Seq))
	p := l.page("web", away)
	if len(p.Blocks) == 0 || strings.Contains(p.Blocks[0].Text, other) {
		t.Fatalf("given: %+v", p.Blocks)
	}
	var ins []api.Injection
	l.want(200, "web", "GET", "/v1/internal/sessions/"+away+"/injections", nil, &ins)
	if !slices.ContainsFunc(ins, func(in api.Injection) bool {
		return strings.Contains(string(in.Record), `"kind":"system"`) && strings.Contains(string(in.Record), `driver-workspace=\"`+other+`\"`)
	}) {
		t.Errorf("no driver workspace in its system prompt: %+v", ins)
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

// A member steered mid-turn: the steps before its agent took the words in stay on the message
// above them, settled there at the line the words came in at; the rest go on a new one below.
func TestMidTurnSteerSplitsWorkBelowUserMessage(t *testing.T) {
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
	if worker == "" {
		t.Fatalf("no worker: %+v", ms)
	}
	const turn = "t-steer"
	if _, err := l.s.route.Add(route.Call{Session: worker, Turn: turn, Channel: ch, Seq: 1, Input: "in-turn-1"}); err != nil {
		t.Fatal(err)
	}
	note := func(n session.Notice) { n.Session, n.Turn = worker, turn; l.s.relay.Notice(n) }
	note(session.Notice{Kind: session.NoticeTurnStart})
	note(session.Notice{Kind: session.NoticeWriting, Text: "Working on it."})
	note(session.Notice{Kind: session.NoticeMessage, Text: "Working on it."})
	note(session.Notice{Kind: session.NoticeTool, Tool: "Read"})
	waitCond := func(desc string, fn func() bool) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
			if fn() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s", desc)
	}
	var first int64
	waitCond("the first message with step 1", func() bool {
		rows, _ := l.s.ch.List(ch, 0, -1, 50)
		for _, m := range rows {
			if m.Text == "Working on it." && m.D.Work != nil && m.D.Work.Steps == 1 {
				first = m.Seq
				return true
			}
		}
		return false
	})
	steer, _, err := l.s.ch.Say(channel.Message{
		ChannelMessage: store.ChannelMessage{Channel: ch, Author: "ir_web/kumo", Kind: channel.KindUser, Text: "status?"},
	})
	if err != nil {
		t.Fatal(err)
	}
	const in2 = "in-steer-2"
	if _, err := l.s.route.Add(route.Call{Session: worker, Turn: turn, Channel: ch, Seq: steer.Seq, Input: in2}); err != nil {
		t.Fatal(err)
	}
	// A step before the words are taken in stays on the first message, nothing below the steer.
	note(session.Notice{Kind: session.NoticeTool, Tool: "Bash"})
	waitCond("step 2 on the first message", func() bool {
		m, ok := l.s.ch.Get(ch, first)
		return ok && m.D.Work != nil && m.D.Work.Steps == 2 && m.D.Work.Running
	})
	if rows, _ := l.s.ch.List(ch, 0, -1, 50); rows[len(rows)-1].Seq != steer.Seq {
		t.Fatalf("a message after the steer before it was taken in: %+v", rows[len(rows)-1])
	}
	note(session.Notice{Kind: session.NoticeUserRecorded, Text: in2, Before: 400, After: 480})
	note(session.Notice{Kind: session.NoticeTool, Tool: "Edit"})
	note(session.Notice{Kind: session.NoticeTurnEnd})
	waitCond("the first settled at 400, a new one below the steer from 480", func() bool {
		m, ok := l.s.ch.Get(ch, first)
		if !ok || m.D.Work == nil || m.D.Work.Running || m.D.Work.Steps != 2 || m.D.Work.To != 400 {
			return false
		}
		rows, _ := l.s.ch.List(ch, 0, -1, 50)
		for _, m := range rows {
			if m.Seq > steer.Seq && m.Author == store.AgentMember(worker) && m.D.Work != nil && m.D.Work.Steps == 1 && m.D.Work.From == 480 {
				return true
			}
		}
		return false
	})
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
	l.s.m.SetChannels(func() []api.Session {
		if buf := make([]byte, 16<<10); bytes.Contains(buf[:runtime.Stack(buf, false)], []byte("(*Manager).found(")) {
			all.Add(1)
		}
		return l.s.channelRows()
	}, func(id string) (api.Session, bool) {
		if slices.Contains(hosted, id) {
			one.Add(1)
		}
		return l.s.channelRow(id)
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
// members, and one request brings it back: out of the archive, in again under the name it was
// given there (kept while it is still free there).
func TestArchivedBack(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	var ms api.ChannelMembers
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+second, map[string]any{"nick": "Kiri"}, nil)
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	nick := ""
	for _, m := range ms.Members {
		if m.Member == "agent:"+second {
			nick = m.Nick
		}
	}
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/agent:"+second+"?archive=1", nil, &ms)
	if len(ms.Archived) != 1 || ms.Archived[0].Session != second || ms.Archived[0].Nick != nick || nick != "Kiri" {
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

// An agent has no name till it chooses one (kumo, 2026-12-06): none from its role, shown by its
// model's meanwhile; Iridium's words ask it to choose one (<iridium><todo>). Two may have one
// name; in a channel the later is "<name>-2" there, told once, and may choose another there.
func TestNoNameTillChosen(t *testing.T) {
	t.Parallel()
	l := start(t)
	l.s.ch.GiveName = nil // as Iridium is: no name given
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"_data": map[string]any{"cwd": l.work}}, &made)
	ch := made.ID
	// Two of one role: no name, its role's neither.
	var role api.Role
	l.want(200, "web", "POST", "/v1/internal/roles", api.NewRole{Role: api.Role{Name: "克劳德大小姐", Agent: api.AgentClaude}}, &role)
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Role: role.ID}, &ms)
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Role: role.ID}, &ms)
	var agents []api.ChannelMember
	for _, m := range ms.Members {
		if m.Session != "" {
			agents = append(agents, m)
		}
	}
	if len(agents) != 2 {
		t.Fatalf("members: %+v", ms.Members)
	}
	a, b := agents[0], agents[1]
	if a.Nick != "" || b.Nick != "" || a.Shown == "" || a.Shown == role.Name || b.Shown == "" || b.Shown == role.Name || l.s.ch.Name(a.Session) != "" {
		t.Fatalf("no names: %+v %+v", a, b)
	}
	// Called by its user id, as the page writes it: it is given the words, asked to choose a name
	// and to name the channel.
	words := `<at id="agent:` + a.Session + `"/> hello`
	if code, _ := l.send("web", ch, api.Send{Text: words}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	l.waitSaid("web", a.Session, "hello")
	given := l.givenWith(a.Session, "hello")
	if !strings.Contains(given, "<iridium>\n<todo>choose your name: ir api PATCH internal/self name=<name>\n(a name as anime characters have") || !strings.Contains(given, "<todo>name this channel: ") || !strings.Contains(given, `" id="agent:`+b.Session+`"/>`) {
		t.Errorf("given: %s", given)
	}
	// It chooses one; the other may have it too: in this channel it is rin-2, told so once.
	l.want(200, "agent-in:"+a.Session, "PATCH", "/v1/internal/self", map[string]any{"name": "Rin"}, nil)
	l.want(200, "agent-in:"+b.Session, "PATCH", "/v1/internal/self", map[string]any{"name": "rin"}, nil)
	if l.s.ch.Name(b.Session) != "rin" || l.s.ch.ShownIn(ch, b.Session) != "rin-2" || l.s.ch.ShownIn(ch, a.Session) != "Rin" {
		t.Fatalf("names: %q %q", l.s.ch.Name(b.Session), l.s.ch.ShownIn(ch, b.Session))
	}
	// Its first name: the line of its joining says it, no line of a rename (kumo, 2026-12-07).
	joins := 0
	if all, err := l.s.ch.List(ch, 0, -1, 100); err == nil {
		for _, m := range all {
			e := m.D.Event
			if e == nil {
				continue
			}
			if e.Type == "rename" {
				t.Errorf("a first name told as a rename: %s", m.Text)
			}
			if e.Type == "join" && (e.Member == store.AgentMember(a.Session) && e.Nick == "Rin" || e.Member == store.AgentMember(b.Session) && e.Nick == "rin-2") {
				joins++
			}
		}
	}
	if joins != 2 {
		t.Errorf("the join lines name them by %d of 2 names", joins)
	}
	if code, _ := l.send("web", ch, api.Send{Text: `<at id="agent:` + b.Session + `"/> and you`}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	l.waitSaid("web", b.Session, "and you")
	// Told with its next input: "and you", or one before it that woke it meanwhile (A's words, as
	// the run goes under load), whichever took the note.
	if given := l.givenWith(b.Session, "there you are rin-2"); !strings.Contains(given, "already goes by rin; there you are rin-2.\nTo go by another name there: ir api PATCH internal/channels/"+ch+"/members/self nick=<name>") {
		t.Errorf("not told of rin-2: %s", given)
	}
	// Its name there chosen: not another member's, whatever its case.
	var refused map[string]any
	if code := l.do("agent-in:"+b.Session, "PATCH", "/v1/internal/channels/"+ch+"/members/self", api.MemberPatch{Nick: strp("RIN")}, &refused); code != 409 || !strings.Contains(fmt.Sprint(refused), "choose another") {
		t.Errorf("another's name there: %d %v", code, refused)
	}
	// Nor one a person goes by: the owner's name.
	if code := l.do("agent-in:"+b.Session, "PATCH", "/v1/internal/channels/"+ch+"/members/self", api.MemberPatch{Nick: strp(meName)}, &refused); code != 409 {
		t.Errorf("a person's name: %d %v", code, refused)
	}
	l.want(200, "agent-in:"+b.Session, "PATCH", "/v1/internal/channels/"+ch+"/members/self", api.MemberPatch{Nick: strp("Kai")}, nil)
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	calls := map[string]string{}
	for _, m := range ms.Members {
		calls[m.Session] = m.Nick
	}
	if calls[a.Session] != "Rin" || calls[b.Session] != "Kai" || l.s.ch.Name(b.Session) != "rin" {
		t.Errorf("names there: %v", calls)
	}
	name := "Kai"
	// @ its name calls it, a command too.
	if to, cmd, ok := l.s.relay.Command(ch, "@"+name+" /compact", true); to != b.Session || cmd != "/compact" || !ok {
		t.Errorf("a command by its name: %q %q %v", to, cmd, ok)
	}
	if to, _, _ := l.s.relay.Command(ch, `<at id="agent:`+a.Session+`"/> /compact`, true); to != a.Session {
		t.Errorf("a command by its id: %q", to)
	}
}
