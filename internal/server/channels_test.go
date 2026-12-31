package server

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"image"
	pngpkg "image/png"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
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
		// said yet as these tests mean it (docs/satori.md "边写边发与工作行"): a page draws it, nothing else has it.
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
		} else if id, ok := l.s.sessionOf(who); ok {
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

func TestLinkedModelsStayOnTheirNode(t *testing.T) {
	l := start(t)
	local := api.AgentChoices{Models: []api.Model{{Value: "local/model"}}}
	l.s.keepChoicesOf(api.AgentOpenCode, "", "", local)
	key := choicesKey(api.AgentOpenCode, "")
	before := l.s.st.Kept(key)
	st := &api.SessionState{Session: api.Session{ID: "peer-session", Node: "peer", Computer: "host@peer", Agent: api.AgentOpenCode}}
	if l.s.saidNow(st) {
		t.Fatal("linked session with computer treated as local")
	}
	st.Node = ""
	if !l.s.saidNow(st) {
		t.Fatal("local computer catalog discarded")
	}
	l.s.keepChoices(&api.SessionState{
		Session: api.Session{ID: "remote-session", Node: "peer", Agent: api.AgentOpenCode},
		Models:  []api.Model{{Value: "other/model"}},
	})
	if before == "" || l.s.st.Kept(key) != before {
		t.Fatal("linked session replaced the local model catalog")
	}
}

// A channel of two agents: the one it was made with keeps receiving what its maker says; the one
// added is a session of its own, given only what names it, with the words under their number and
// what it has not seen of the channel; what it says in its turn is in its record and said in the
// channel that called it, and it speaks in other channels with ir. Agents naming each other pass the chain on, four times at most.
func TestChannelOfSeveral(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)

	// One agent: the default members, the panel's logins, the owner's among them (no Bot's), and
	// its agent, a session of its own, woken by its maker's words (its login's, as the + panel's
	// 仅自己; never all of the panel's, which 唤醒 has no row for).
	var ms api.ChannelMembers
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	if len(ms.Members) != 2 || ms.Members[0].Member != l.s.self+"/*" || first == ch || ms.Members[1].Session != first ||
		channel.EncodeTriggers(ms.Members[1].On) != `[{"message":{"from":["`+ms.Me+`"]}}]` || !strings.HasPrefix(ms.Me, l.s.self+"/") || !ms.Joined {
		t.Fatalf("default members: %+v", ms)
	}

	// A second agent joins: a session of its own, a nick of its own, only what names it.
	l.want(400, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "a b"}, nil)
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", atOnly, &ms)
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
	for _, want := range []string{`<channel id="` + ch + `">`, `<member name="claude2" id="` + ident.AgentOf(l.s.self, second) + `"/>`, `<member name="claude" id="` + ident.AgentOf(l.s.self, first) + `"/>`,
		`<message id="1"><author name="` + meName + `" id="` + ms.Me + `"/>first</message>`, `<author name="claude"/>ok: #1: first</message>`, `>plain words</message>`,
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
	if reads.End < r.Seq || len(reads.Readers) != 2 || reads.Readers[0].Member != ident.AgentOf(l.s.self, first) || reads.Readers[0].Seq < 1 || reads.Readers[0].Seq >= r.Seq ||
		reads.Readers[1].Nick != "claude2" || reads.Readers[1].Seq < r.Seq || reads.Readers[1].Name == "" {
		t.Errorf("reads: %+v, the message named %d", reads, r.Seq)
	}
	l.want(400, "web", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{}, nil)
	l.want(403, "agent-in:"+second, "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 1}, nil)
	// The owner has read it: a reader as any person is (TestChannelPeople).
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 3}, &reads)
	reads = api.ChannelReads{}
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 1 << 40}, &reads)
	if len(reads.Readers) != 3 || !slices.ContainsFunc(reads.Readers, func(r api.Reader) bool { return r.Member == l.s.personID(l.s.meID()) && r.Name == meName }) {
		t.Errorf("the owner among the readers: %+v", reads)
	}
	// The channel's first agent taking only what names it has read what it said, not what came
	// after: the message to the second was not given to it.
	at := []api.Trigger{}
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, first), api.MemberPatch{On: &at}, nil)
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/reads", nil, &reads)
	for _, rd := range reads.Readers {
		if rd.Member == ident.AgentOf(l.s.self, first) && (rd.Seq < 1 || rd.Seq >= r.Seq) {
			t.Errorf("the first agent taking @ only read to %d, the message to the second %d", rd.Seq, r.Seq)
		}
	}
	every := onFrom("*", ident.AgentOf(l.s.self, second))
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, first), api.MemberPatch{On: &every}, nil)

	// It speaks in the channel with ir: said there under its nick (<at name>, kept as Satori's
	// <at id>; docs/inputs.md "@"), given to the agent its status tag names, which lists it.
	var sent []satori.Message
	l.wantSat(200, "agent-in:"+second, "message.create", map[string]any{"channel_id": ch, "content": "seen, <at name=\"claude\"/> go on\n<at name=\"claude\" wait=\"go on\"/>"}, &sent)
	all := l.waitSaid("web", ch, "@claude ", `seen, <at name="claude"/> go on`, "ok: #")
	if !slices.ContainsFunc(all, func(m string) bool {
		return strings.Contains(m, ` @claude2 seen, <at id="`+ident.AgentOf(l.s.self, first)+`" name="claude"/> go on`)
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
	guildID := strconv.FormatInt(l.s.st.Overlay(ch).Workspace, 10)
	if guildID == "0" {
		guildID = "loose"
	}
	var gm satori.List[satori.GuildMember]
	l.wantSat(200, "web", "guild.member.list", map[string]any{"guild_id": guildID}, &gm)
	inGuild := map[string]satori.GuildMember{}
	for _, m := range gm.Data {
		inGuild[m.User.ID] = m
	}
	if m := inGuild[ident.AgentOf(l.s.self, second)]; m.User == nil || m.User.Name != "claude2" || m.Nick != "" || m.JoinedAt == 0 || !m.User.IsBot || inGuild[ident.AgentOf(l.s.self, first)].User == nil || inGuild[ident.AgentOf(l.s.self, first)].User.Name != "claude" {
		t.Errorf("the guild's members: %+v", gm.Data)
	}
	// Of the channel: its name there is its member's nick (docs/channels.md "称呼").
	l.wantSat(200, "web", "guild.member.list", map[string]any{"_data": map[string]any{"channel_id": ch}}, &gm)
	if len(gm.Data) < 2 || gm.Data[0].User.ID != ident.AgentOf(l.s.self, first) || gm.Data[1].User.ID != ident.AgentOf(l.s.self, second) || gm.Data[1].JoinedAt == 0 || gm.Data[1].Nick != "claude2" {
		t.Errorf("the channel's members: %+v", gm.Data)
	}
	var one satori.GuildMember
	if l.wantSat(200, "web", "guild.member.get", map[string]any{"guild_id": guildID, "user_id": ident.AgentOf(l.s.self, second)}, &one); one.User == nil || one.User.Name != "claude2" {
		t.Errorf("a member: %+v", one)
	}
	l.wantSat(422, "web", "guild.member.get", map[string]any{"guild_id": guildID, "user_id": ident.AgentOf(l.s.self, "nobody")}, nil)
	l.wantSat(400, "web", "guild.member.list", map[string]any{}, nil)

	// Its record in outline: a turn a line, the channel's message by its words alone.
	var outline api.Outline
	l.wantSat(200, "agent-in:"+first, "internal/block.outline", map[string]any{"channel_id": second}, &outline)
	if len(outline.Turns) < 1 || outline.Turns[0].Asked != "now @claude2 look" ||
		!strings.HasPrefix(outline.Turns[0].Said, "ok: #") || outline.Turns[0].Words != 1 || outline.Turns[0].At == "" || outline.End == 0 {
		t.Errorf("outline: %+v", outline)
	}
	l.wantSat(400, "web", "internal/block.outline", map[string]any{"channel_id": second, "from": "x"}, nil)
	// Nothing after its end. What it said with ir woke the first, whose echo may call it back:
	// read again once those turns are over, with the end as it is then.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		for _, id := range []string{first, second} {
			l.idle(id)
			l.settled(id)
		}
		var now, after api.Outline
		l.wantSat(200, "web", "internal/block.outline", map[string]any{"channel_id": second}, &now)
		if l.wantSat(200, "web", "internal/block.outline", map[string]any{"channel_id": second, "from": fmt.Sprint(now.End)}, &after); len(after.Turns) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Errorf("outline after the end: %+v", after)
			break
		}
	}

	// The fake agents echo what they get, handing it on to whom it names ("(hand on)"); the two
	// list each other. The second keeps handing the first words that name both: the first's echo
	// hands them to the second, and so on, until four agents in a row have passed the chain on
	// with words alone: then its ir is refused.
	both := onFrom(ident.AgentOf(l.s.self, first))
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, second), api.MemberPatch{On: &both}, nil)
	stopped := false
	for i := range 8 {
		words := fmt.Sprintf("<at name=\"claude\"/> tell <at name=\"claude2\"/> round%d (hand on)\n<at name=\"claude\" wait=\"hand on\"/>", i)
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
}

// An agent that leaves its last channel is archived, and joins again as it was.
func TestLeavingLastChannel(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", atOnly, &ms)
	second := ms.Members[len(ms.Members)-1].Session
	if code, _ := l.send("web", ch, api.Send{Text: "@claude2 look"}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	l.waitSaid("web", second, "look")
	l.idle(second)
	l.settled(second)

	// An agent leaves its only channel: archived automatically so no orphan agent survives outside channels.
	ms = api.ChannelMembers{}
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, second), nil, &ms)
	if len(ms.Members) != 2 {
		t.Fatalf("after it left: %+v", ms)
	}
	var st api.SessionState
	if l.want(200, "web", "GET", "/v1/internal/sessions/"+second, nil, &st); !st.Archived {
		t.Errorf("the session of the agent that left its last channel should be archived: %+v", st.Session)
	}
	// Out of it, it is no member to take out.
	l.want(422, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, second), nil, nil)
	code, r := l.send("web", ch, api.Send{Text: "alone again"})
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

// What an agent says with ir points at its record as it is when it says it: a live agent's record
// is looked at now and then (ReadEvery), and the end last looked at may lag what it wrote since.
// Never looked at again here: the stretch, read at the end as last looked at, ended before the
// agent's turn, or at nothing.
func TestSentPointsAtRecordNow(t *testing.T) {
	t.Parallel()
	s, cfg, work := setupWith(t, func(o *session.Options) { o.ReadEvery = time.Hour })
	l := serveLive(t, s, cfg, work, nil)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	p, err := l.s.m.Messages(first, -1, -1)
	if err != nil || p.End == 0 {
		t.Fatalf("its record: %+v %v", p, err)
	}
	var sent []satori.Message
	l.wantSat(200, "agent-in:"+first, "message.create", map[string]any{"channel_id": ch, "content": "seen"}, &sent)
	var page satori.BidiList[satori.Message]
	l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch, "limit": 200}, &page)
	i := slices.IndexFunc(page.Data, func(m satori.Message) bool { return m.ID == sent[0].ID })
	if i < 0 {
		t.Fatalf("what it sent is not in the channel: %+v", page.Data)
	}
	raw, _ := json.Marshal(page.Data[i].Data)
	var d satori.LogData
	_ = json.Unmarshal(raw, &d)
	// From the end on, where it wrote nothing since.
	if d.Session != first || d.To < p.End || (d.From != nil && *d.From > d.To) {
		t.Errorf("what it sent does not point at the end of its record, %d: %s", p.End, raw)
	}
}

// A channel's people: everyone unless chosen. One not a guest who is not among them still reads
// it, and neither speaks in it nor changes it; anyone among them changes who is. A Bot is among
// them only by name (kumo, 2026-12-04: everyone does not count for an app), else it does not see
// the channel at all.
func TestChannelPeople(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	tok := l.newBot("bot")
	l.setBotOwner(tok.App.ID)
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
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, first), api.MemberPatch{On: &every}, nil)
	_, br = l.send(bot, ch, api.Send{Text: "the bot again"})
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: the bot again", br.Seq))
	// A person's place: where they said they read to, never back, never past the end.
	var reads api.ChannelReads
	person := func() api.Reader {
		for _, r := range reads.Readers {
			if !strings.HasPrefix(r.Member, l.s.self+"/agent:") {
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

func TestRemoteBareChannelOwn(t *testing.T) {
	t.Parallel()
	l := start(t)
	pc, _, err := l.s.gate().CreateApp("remote-pc", api.TypeComputer)
	if err != nil {
		t.Fatal(err)
	}
	l.mine(pc.ID)
	agent := l.agentOf(l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work)}))
	body := createBody(api.NewSession{Cwd: atComputer("remote-pc", l.work)})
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
// wakes it by who speaks; an agent's last words do not. The one that started an agent is told when
// it says nothing.
func TestChannelSendCheckAndRecv(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", map[string]any{"agent": api.AgentClaude, "nick": "guest", "on": []api.Trigger{}}, &ms)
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
	// The last reply weighs once its turn is over (relay.Weighs: a turn's last, not a line on its
	// way), which is after its words are in the channel.
	l.idle(first)
	l.settled(first)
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
	l.want(200, "agent-in:"+guest, "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, guest), api.MemberPatch{On: &all}, &ms)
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
	l.want(422, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, guest), map[string]any{"on": onFrom(ident.AgentOf(l.s.self, guest))}, nil)
	l.want(422, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, guest), map[string]any{"on": onFrom("nobody")}, nil)
	// A valid session under another node's ID is not the channel member.
	wrong := onFrom(ident.AgentOf("other", first))
	l.want(422, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, guest), api.MemberPatch{On: &wrong}, nil)
	l.want(422, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, On: wrong}, nil)
	var now api.ChannelMembers
	l.want(200, "agent-in:"+first, "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, guest), map[string]any{"on": []api.Trigger{}}, &now)
	if g := of(now, guest); g.Session == "" || len(g.On) != 0 {
		t.Fatalf("recv set to at: %+v", ms.Members)
	}
	l.waitSaid("web", ch, "event:", "@guest 唤醒：仅 @ 时")
	// Its turn for "to everyone" over and its call closed first: words that do not wake it are
	// not given (nor would they be while it works: no overhearing).
	l.idle(guest)
	l.noCalls(guest)
	// quiet checks that neither message seq nor an answer to it woke the guest: called by name
	// after them, it was given nothing for any of those before.
	quiet := func(seq int64) {
		t.Helper()
		_, next := l.send("web", ch, api.Send{Text: "@guest your turn"})
		l.waitSaid("web", ch, "@guest ", fmt.Sprintf(`ok: #%d: <at name="guest"/> your turn`, next.Seq))
		var ins []api.Injection
		l.want(200, "web", "GET", "/v1/internal/sessions/"+guest+"/injections", nil, &ins)
		called := false
		for _, in := range turnsOf(ins) {
			called = called || in.Seq == next.Seq
			if in.Channel == ch && in.Seq >= seq && in.Seq < next.Seq {
				t.Errorf("woken by #%d: %s", in.Seq, in.Record)
			}
		}
		if !called {
			t.Errorf("what it was called with is not among what it was given: %+v", ins)
		}
		l.idle(guest)
		l.noCalls(guest)
	}
	_, sr = l.send("web", ch, api.Send{Text: "not for the guest"})
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: not for the guest", sr.Seq))
	quiet(sr.Seq)

	// Without a mention or handoff, an agent's last words do not wake subscribers.
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, guest), map[string]any{"on": onFrom(ident.AgentOf(l.s.self, first))}, nil)
	_, sr = l.send("web", ch, api.Send{Text: "for the first"})
	l.waitSaid("web", ch, "@claude ", fmt.Sprintf("ok: #%d: for the first", sr.Seq))
	l.idle(first)
	l.settled(first)
	quiet(sr.Seq)
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, first), map[string]any{"on": onFrom("*", ident.AgentOf(l.s.self, guest))}, nil)
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, guest), map[string]any{"on": []api.Trigger{}}, nil)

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

// Answering a message (<quote id/>) calls no one (kumo, 2026-11-21: only the @ in the words do);
// the agent the words call is given a line of it. @全体Agent calls every agent.
func TestChannelQuoteAndAll(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	// Named by a person: no line of its title follows the words an agent is given there.
	l.wantSat(200, "socket", "channel.update", map[string]any{"channel_id": ch, "data": map[string]any{"name": "hall"}}, nil)
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", atOnly, &ms)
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
		!strings.Contains(fwds[1], `<author id="`+l.s.personID(l.s.meID())+`" name="`+meName+`"/>@claude2 tell me more</message></message>`) ||
		again == "" || !strings.HasSuffix(again, `@全体Agent roll call</message></message>`) {
		t.Errorf("forwards:\n%s", strings.Join(fwds, "\n"))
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

// A person's messages right before the one that calls an agent, no one else's between, are part
// of the call: their files given whole, paths and pictures (kumo, 2026-12-08: a picture, then
// "@Mio" alone). Earlier ones, or another's words between, name their files with their number.
func TestChannelCallRunFiles(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, first), map[string]any{"on": []api.Trigger{}}, nil)
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", map[string]any{"agent": api.AgentClaude, "nick": "fish", "on": []api.Trigger{}}, &ms)
	fish := ms.Members[len(ms.Members)-1].Session
	pic := func(name string) (string, string) {
		var b bytes.Buffer
		pngpkg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2)))
		p := filepath.Join(l.work, name)
		if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := l.s.files.Attach(ch, p)
		if err != nil {
			t.Fatal(err)
		}
		return p, f.Ref
	}
	images := func() int {
		in, _ := os.ReadFile(filepath.Join(l.cfg.StatePath(), "hold", fish, "in.log"))
		return bytes.Count(in, []byte(`"type":"image"`))
	}
	send := func(as string, req api.Send) int64 {
		t.Helper()
		code, r := l.send(as, ch, req)
		if code != 200 {
			t.Fatalf("send %+v: %d", req, code)
		}
		return r.Seq
	}

	// Two pictures, then the call alone: all three are the call.
	p1, r1 := pic("one.png")
	p2, r2 := pic("two.png")
	send("web", api.Send{Attachments: []string{r1}})
	send("web", api.Send{Text: "and this", Attachments: []string{r2}})
	send("web", api.Send{Text: "@fish what are these"})
	given := l.givenWith(fish, "what are these")
	if !strings.Contains(given, "[附件] `"+p1+"`") || !strings.Contains(given, "[附件] `"+p2+"`") || strings.Contains(given, "（附件：") {
		t.Fatalf("given:\n%s", given)
	}
	if n := images(); n != 2 {
		t.Errorf("%d images given, want 2", n)
	}
	l.waitSaid("web", ch, "@fish ", "what are these")

	// Another's words between: the picture before them goes by name and number.
	p3, r3 := pic("three.png")
	p4, r4 := pic("four.png")
	s3 := send("web", api.Send{Attachments: []string{r3}})
	l.wantSat(200, "agent-in:"+first, "message.create", map[string]any{"channel_id": ch, "content": "nice"}, nil)
	l.waitSaid("web", ch, "nice")
	send("web", api.Send{Attachments: []string{r4}})
	send("web", api.Send{Text: "@fish and now"})
	given = l.givenWith(fish, "and now")
	if want := fmt.Sprintf("（附件：three.png，#%d）", s3); !strings.Contains(given, want) || strings.Contains(given, p3) || !strings.Contains(given, "[附件] `"+p4+"`") {
		t.Fatalf("given, want %q:\n%s", want, given)
	}
	if n := images(); n != 3 {
		t.Errorf("%d images given, want 3", n)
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
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	first := l.agentOf(ch)
	apart := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(b), Text: "apart"})
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "away", Cwd: atHost(a)}, &ms)
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "near"}, &ms)
	by := map[string]string{}
	for _, m := range ms.Members {
		by[m.Nick] = m.Session
	}
	away, near := by["away"], by["near"]
	if away == "" || near == "" {
		t.Fatalf("members: %+v", ms)
	}
	far := l.s.webWho(l.addGuest("far"), "")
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

// onFrom is one message subscription of from.
func onFrom(from ...string) []api.Trigger {
	return []api.Trigger{{Message: &api.MessageTrigger{From: from}}}
}

// isEveryone: on is the words of every person, alone.
func isEveryone(on []api.Trigger) bool {
	return len(on) == 1 && on[0].Message != nil && fmt.Sprint(on[0].Message.From) == "[*]" && len(on[0].Message.Words) == 0
}

// The channel's 归档 (kumo, 2026-11-27): an agent taken out and archived is listed with the
// members, and one request brings it back: out of the archive, in again under the name it was
// given there (kept while it is still free there).
func TestArchivedBack(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	var ms api.ChannelMembers
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, second), map[string]any{"nick": "Kiri"}, nil)
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	nick := ""
	for _, m := range ms.Members {
		if m.Member == ident.AgentOf(l.s.self, second) {
			nick = m.Nick
		}
	}
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, second)+"?archive=1", nil, &ms)
	if len(ms.Archived) != 1 || ms.Archived[0].Session != second || ms.Archived[0].Nick != nick || nick != "Kiri" {
		t.Fatalf("archived: %+v (nick %q)", ms.Archived, nick)
	}
	l.want(403, "agent", "POST", "/v1/internal/channels/"+ch+"/archived/"+ident.AgentOf(l.s.self, second), nil, nil) // an agent of no known turn
	other := l.agentOf(ch)
	// The original name is still free when the agent returns.
	taken := l.s.ch.Name(second)
	ms = api.ChannelMembers{}
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/archived/"+ident.AgentOf(l.s.self, second), nil, &ms)
	back := false
	for _, m := range ms.Members {
		back = back || (m.Member == ident.AgentOf(l.s.self, second) && m.Nick == nick && m.AgentName == taken)
	}
	if !back || len(ms.Archived) != 0 {
		t.Fatalf("not back: %+v", ms)
	}
	var st api.SessionState
	if l.want(200, "web", "GET", "/v1/internal/sessions/"+second, nil, &st); st.Archived {
		t.Errorf("still archived: %+v", st.Session)
	}
	// Once only.
	l.want(422, "web", "POST", "/v1/internal/channels/"+ch+"/archived/"+ident.AgentOf(l.s.self, second), nil, nil)
	// A nickname saved by the channel is optional. A newly typed nickname
	// must still be available, even when inviting an archived session.
	path := "/v1/internal/channels/" + ch
	member := ident.AgentOf(l.s.self, second)
	l.want(200, "web", "DELETE", path+"/members/"+member+"?archive=1", nil, nil)
	if err := l.s.ch.SetNick(ch, other, "kiri"); err != nil {
		t.Fatal(err)
	}
	var conflict map[string]any
	l.want(409, "web", "POST", path+"/members", api.NewMember{Session: second, Nick: "Kiri"}, &conflict)
	if st, err := l.s.ss.State(second); err != nil || !st.Archived || l.s.ch.In(ch, second) || conflict["code"] != "nick_taken" {
		t.Fatalf("explicit nickname: %+v %v, %v", st, err, conflict)
	}
	l.want(200, "web", "POST", path+"/archived/"+member, nil, nil)
	if got := l.s.ch.ShownIn(ch, second); !l.s.ch.In(ch, second) || got != taken || l.s.ch.ShownIn(ch, other) != "kiri" {
		t.Fatalf("saved nickname conflict: %q", got)
	}
	// While also in another unarchived channel, removing without ?archive=1 keeps it active and out of 归档.
	otherCh := l.create(200, "web", api.NewSession{Cwd: atHost(l.work)})
	l.want(200, "web", "POST", "/v1/internal/channels/"+otherCh+"/members", api.NewMember{Session: second}, nil)
	ms = api.ChannelMembers{}
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+ident.AgentOf(l.s.self, second), nil, &ms)
	if len(ms.Archived) != 0 {
		t.Fatalf("listed without being archived while active in another channel: %+v", ms.Archived)
	}
	if st, err := l.s.ss.State(second); err != nil || st.Archived {
		t.Fatalf("archived despite still belonging to another channel: %+v %v", st, err)
	}
	// Removing from its last remaining unarchived channel automatically archives it and lists it in 归档.
	ms = api.ChannelMembers{}
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+otherCh+"/members/"+ident.AgentOf(l.s.self, second), nil, &ms)
	if len(ms.Archived) != 1 || ms.Archived[0].Session != second {
		t.Fatalf("not archived on leaving last channel: %+v", ms.Archived)
	}
	if st, err := l.s.ss.State(second); err != nil || !st.Archived {
		t.Fatalf("not archived after leaving last channel: %+v %v", st, err)
	}
}

// A free name and existing channel nicknames survive a restore.
func TestContinueArchived(t *testing.T) {
	t.Parallel()
	l, ch, id := two(t)
	own := l.s.ch.Name(id)
	if err := l.s.ch.SetNick(ch, id, "Kai"); err != nil {
		t.Fatal(err)
	}
	keep := l.create(200, "web", api.NewSession{Cwd: atHost(l.work)})
	l.want(200, "web", "POST", "/v1/internal/channels/"+keep+"/members", api.NewMember{Session: id, Nick: "Kiri"}, nil)
	l.want(200, "web", "PATCH", "/v1/internal/sessions/"+id, map[string]bool{"archived": true}, nil)
	next := l.create(200, "web", api.NewSession{Cwd: atHost(l.work), Members: &api.ChannelSetup{Agents: []api.NewMember{{Session: id}}}})
	if st, err := l.s.ss.State(id); err != nil || st.Archived || !l.s.ch.In(next, id) || st.AgentName != own || l.s.ch.ShownIn(next, id) != own {
		t.Fatalf("continued: %+v, %v", st, err)
	}
	// In Phase 3, archiving unseats id into each channel's archived list; bringing back restores nicks.
	member := url.PathEscape(ident.AgentOf(l.s.self, id))
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/archived/"+member, nil, nil)
	l.want(200, "web", "POST", "/v1/internal/channels/"+keep+"/archived/"+member, nil, nil)
	if m, ok := l.s.memberRow(ch, ident.AgentOf(l.s.self, id)); !ok || m.Nick != "Kai" || l.s.ch.ShownIn(keep, id) != "Kiri" {
		t.Fatalf("restored member: %+v, kept %q", m, l.s.ch.ShownIn(keep, id))
	}
	if code, _ := l.send("web", next, api.Send{Text: l.s.callWords(next, id) + " welcome back"}); code != 200 {
		t.Fatalf("first call: %d", code)
	}
	given := l.givenWith(id, "welcome back")
	if strings.Contains(given, "name=<name>") {
		t.Fatalf("unexpected self-naming todo on first call: %q", given)
	}
}

// A forward's messages' files go with it (kumo, 2026-12-04: a picture forwarded was only its
// name): each file element naming a file the sender may read (ref and of, or its internal: URL)
// is copied to the message the forward goes in, its element left with the new ref; one the sender
// may not read, or not there, is its name in brackets.
func TestChannelForwardFiles(t *testing.T) {
	t.Parallel()
	l := start(t)
	from := l.create(200, "socket", api.NewSession{Cwd: atHost(l.work)})
	to := l.create(200, "socket", api.NewSession{Cwd: atHost(l.work)})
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

// New channel agents automatically draw distinct names from the node's name pool
// (never the role's name). A channel can override them independently.
func TestNoNameTillChosen(t *testing.T) {
	t.Parallel()
	l := start(t)
	l.s.ch.GiveName = nil // production behaviour: automatic draw from name_pool
	var made satori.Channel
	l.wantSat(200, "web", "channel.create", map[string]any{"_data": map[string]any{"cwd": atHost(l.work)}}, &made)
	ch := made.ID
	// Two of one role: each gets a distinct auto-drawn pool name, never the role's name.
	var role api.Template
	l.want(200, "web", "POST", "/v1/internal/templates", api.NewTemplate{Name: "克劳德大小姐", Persona: "优雅"}, &role)
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Template: role.ID}, &ms)
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Template: role.ID}, &ms)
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
	if a.Nick == "" || b.Nick == "" || a.Nick == b.Nick || a.Nick == role.Name || b.Nick == role.Name || l.s.ch.Name(a.Session) == "" {
		t.Fatalf("auto pool names: %+v %+v", a, b)
	}
	words := `<at id="` + ident.AgentOf(l.s.self, a.Session) + `"/> hello`
	if code, _ := l.send("web", ch, api.Send{Text: words}); code != 200 {
		t.Fatalf("send: %d", code)
	}
	l.waitSaid("web", a.Session, "hello")
	given := l.givenWith(a.Session, `<message id="3"><author name="`+meName+`" id="`)
	if strings.Contains(given, "name=<name>") || !strings.Contains(given, `id="`+ident.AgentOf(l.s.self, b.Session)+`"/>`) {
		t.Errorf("first call: %s", given)
	}
	path := "/v1/internal/channels/" + ch + "/members/"
	l.want(200, "web", "PATCH", path+a.Member, api.MemberPatch{Nick: new("UniqueRin")}, nil)
	for _, name := range []string{"uniquerin", strings.ToUpper(a.AgentName), meName, "全体Agent"} {
		var refused api.Error
		l.want(409, "agent-in:"+b.Session, "PATCH", path+"self", api.MemberPatch{Nick: &name}, &refused)
		if refused.Code != "nick_taken" {
			t.Fatalf("%q: %+v", name, refused)
		}
	}
	l.want(200, "agent-in:"+b.Session, "PATCH", path+"self", api.MemberPatch{Nick: new("UniqueKai")}, nil)
	l.want(200, "web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &ms)
	calls := map[string]string{}
	for _, m := range ms.Members {
		calls[m.Session] = m.Nick
	}
	if calls[a.Session] != "UniqueRin" || calls[b.Session] != "UniqueKai" || l.s.ch.Name(b.Session) != b.AgentName {
		t.Errorf("names there: %v", calls)
	}
	name := "UniqueKai"
	// @ its name calls it, a command too.
	if to, cmd, ok := l.s.relay.Command(ch, "@"+name+" /compact", true); to != b.Session || cmd != "/compact" || !ok {
		t.Errorf("a command by its name: %q %q %v", to, cmd, ok)
	}
	if to, _, _ := l.s.relay.Command(ch, `<at id="`+ident.AgentOf(l.s.self, a.Session)+`"/> /compact`, true); to != a.Session {
		t.Errorf("a command by its id: %q", to)
	}
}

func TestChangeWorkingDirectory(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "initial"})
	l.waitReply("web", ch, "ok: initial")
	id := l.agentOf(ch)
	first, err := l.s.m.State(id)
	if err != nil {
		t.Fatal(err)
	}
	move := func(target, dir string) {
		t.Helper()
		if code := l.patch("web", target, api.SessionPatch{Cwd: new(atHost(dir))}); code != 200 {
			t.Fatalf("move %s: %d", target, code)
		}
	}
	next, other := t.TempDir(), t.TempDir()
	move(ch, next)
	if row, ok := l.s.ch.Channel(ch); !ok || row.Cwd != next {
		t.Fatalf("channel directory %q", row.Cwd)
	}
	check := func(words, dir string, changed bool) {
		t.Helper()
		l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": words}, nil)
		l.waitReply("web", ch, "ok: "+words)
		st, err := l.s.m.State(id)
		if err != nil || st.Cwd != dir || !st.Live || st.Proc != first.Proc {
			t.Fatalf("session after move: %+v %v", st, err)
		}
		got := l.givenWith(id, words)
		if got == "" || strings.Contains(got, `<changed cwd="`+dir+`"/>`) != changed {
			t.Fatalf("cwd notice on %s: %q", words, got)
		}
	}
	check("following", next, true)
	check("unchanged", next, false)
	move(id, other)
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch, api.ChannelPatch{Cwd: new(atHost(l.work))}, nil)
	check("override", other, true)
}

func TestArchivedMentionNotice(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Cwd: atHost(l.work)})
	l.want(200, "socket", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "GoneOne"}, nil)
	ag := l.agentOf(ch)
	l.want(200, "socket", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "StayMem"}, nil)
	var stay string
	for _, id := range l.s.ch.Agents(ch) {
		if id != ag {
			stay = id
		}
	}
	// Unrelated archived agent in another channel.
	chOther := l.create(200, "web", api.NewSession{Cwd: atHost(l.work)})
	l.want(200, "socket", "POST", "/v1/internal/channels/"+chOther+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "Foreign"}, nil)
	foreign := l.agentOf(chOther)
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+chOther+"/members/"+url.PathEscape(l.s.self+"/agent:"+foreign)+"?archive=1", nil, nil)
	// Absent/unknown session seated in ch must NOT be reported as archived.
	const missing = "00000000-0000-4000-8000-000000000099"
	if _, err := l.s.ch.Join(ch, missing, nil, "Missing", false); err != nil {
		t.Fatal(err)
	}

	// Remove GoneOne into ch's archived list, and archive StayMem while keeping it seated.
	l.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+url.PathEscape(l.s.self+"/agent:"+ag)+"?archive=1", nil, nil)
	arch := true
	l.want(200, "web", "PATCH", "/v1/internal/sessions/"+stay, api.SessionPatch{Archived: &arch}, nil)

	archivedEvents := func() []channel.Message {
		msgs, _ := l.s.ch.List(ch, 0, 0, 100)
		var out []channel.Message
		for _, m := range msgs {
			if m.Kind == channel.KindEvent && m.D.Event != nil && m.D.Event.Type == "undelivered" && m.D.Event.Reason == "agent_archived" {
				out = append(out, m)
			}
		}
		return out
	}

	// 1. In channel's archived list, mentioned twice -> one undelivered event with agent_archived.
	l.wantSat(200, "web", "message.create", map[string]string{"channel_id": ch, "content": "@GoneOne @GoneOne hi"}, nil)
	got := archivedEvents()
	if len(got) != 1 || got[0].D.Event.Nick != "GoneOne" || !strings.Contains(got[0].Text, "已归档") {
		t.Fatalf("archived-list events = %+v", got)
	}
	// 2. Still seated, session archived -> one undelivered event with agent_archived.
	l.wantSat(200, "web", "message.create", map[string]string{"channel_id": ch, "content": "@StayMem hi"}, nil)
	got = archivedEvents()
	if len(got) != 2 || got[1].D.Event.Nick != "StayMem" || !strings.Contains(got[1].Text, "已归档") {
		t.Fatalf("archived-member events = %+v", got)
	}
	// 3. Absent/unknown session seated in ch -> no archived event.
	l.wantSat(200, "web", "message.create", map[string]string{"channel_id": ch, "content": "@Missing hi"}, nil)
	if got = archivedEvents(); len(got) != 2 {
		t.Fatalf("absent session added unexpected archived event: %+v", got)
	}
	// 4. Never in ch -> no archived event.
	l.wantSat(200, "web", "message.create", map[string]string{"channel_id": ch, "content": `<at id="` + l.s.self + `/agent:` + foreign + `" name="Foreign"/> hi`}, nil)
	if got = archivedEvents(); len(got) != 2 {
		t.Fatalf("foreign archived agent added unexpected archived event: %+v", got)
	}
	// 5. Real agent turn reply (passOnWith, len(list) == 1) echoing <at name="GoneOne"/> -> its own undelivered event.
	l.want(200, "socket", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "Speaker"}, nil)
	var sent []satori.Message
	l.wantSat(200, "web", "message.create", map[string]string{"channel_id": ch, "content": `<at name="Speaker"/> <at name="GoneOne"/> ping`}, &sent)
	if len(sent) == 0 {
		t.Fatal("message.create returned no message")
	}
	personSeq, _ := strconv.ParseInt(sent[0].ID, 10, 64)
	dl := time.Now().Add(10 * time.Second)
	var fromPerson, fromAgent bool
	for time.Now().Before(dl) {
		got = archivedEvents()
		fromPerson, fromAgent = false, false
		for _, ev := range got {
			if ev.D.Event.Nick != "GoneOne" {
				continue
			}
			if ev.D.Event.Seq == personSeq {
				fromPerson = true
			} else if ev.D.Event.Seq > personSeq {
				fromAgent = true
			}
		}
		if fromPerson && fromAgent {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !fromPerson || !fromAgent {
		t.Fatalf("expected agent_archived events for both person seq %d and agent reply seq > %d, got %+v", personSeq, personSeq, got)
	}
}
