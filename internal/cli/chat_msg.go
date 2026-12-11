package cli

import (
	"encoding/json"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// cmsg is a message of the channel as the chat draws it.
type cmsg struct {
	id   string // its id: the number in the channel, or an ask's card while it is open
	seq  int64
	who  string // who said it, as drawn
	uid  string // their user id ("<node>/agent:<session>", "<node>/<login>", ...)
	bot  bool
	kind string // user, progress, reply, ask, error, note, work
	at   int64  // ms
	text string // Markdown
	// quote: the number of the message it answers.
	quote int64
	// work: what the agent did after it (<iridium:work>), did: before it (<iridium:activity>).
	work    *work
	did     map[string]string
	writing bool
	card    string // an ask's card
	askKind string // an ask's kind: permission, question, plan, manual
	session string // the agent's session it is from
	block   string // its block in that session's record
	from    *int64
	to      int64
	// open: its work unfolded, steps its calls (each a line), read from the session's record.
	open  bool
	steps []string
	rev   int // up by one each time it changes (the drawn rows are kept by it)
}

// work is <iridium:work>: steps so far, running, the last tool, at (ms) it began, ms it took,
// from/to the lines of the agent's record.
type work struct {
	steps   int
	running bool
	tool    string
	at, ms  int64
	from    int64
	to      int64
}

// logData is a channel message's _data as the chat reads it (satori.LogData).
type logData struct {
	Kind    string          `json:"kind"`
	Session string          `json:"session"`
	Block   string          `json:"block"`
	Card    string          `json:"card"`
	Writing bool            `json:"writing"`
	Quote   int64           `json:"quote"`
	From    *int64          `json:"from"`
	To      int64           `json:"to"`
	Answer  *askAnswer      `json:"answer"`
	Asked   *askAsked       `json:"asked"`
	Ask     json.RawMessage `json:"ask"`
}

type askAnswer struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

type askAsked struct {
	Kind    string `json:"kind"`
	Tool    string `json:"tool"`
	Summary string `json:"summary"`
}

// message is a Satori message of the channel (message.list, an event) as a cmsg; kind is the
// event's _data.kind where the message's own does not say.
func message(m satori.Message, kind string) *cmsg {
	c := &cmsg{id: m.ID, at: m.CreatedAt, kind: kind}
	c.seq, _ = strconv.ParseInt(m.ID, 10, 64)
	if m.User != nil {
		c.uid, c.bot = m.User.ID, m.User.IsBot
		c.who = m.User.Nick
		if c.who == "" {
			c.who = m.User.Name
		}
		if c.who == "" {
			c.who = m.User.ID
		}
	}
	var d logData
	if raw, err := json.Marshal(m.Data); err == nil {
		_ = json.Unmarshal(raw, &d)
	}
	if d.Kind != "" {
		c.kind = d.Kind
	}
	c.session, c.block, c.card, c.writing, c.quote, c.from, c.to = d.Session, d.Block, d.Card, d.Writing, d.Quote, d.From, d.To
	if strings.HasPrefix(c.id, "ask:") {
		c.card, c.kind = c.id, "ask"
	}
	c.text = readContent(c, satori.Parse(m.Content))
	if c.kind == "ask" {
		if d.Asked != nil {
			c.askKind = d.Asked.Kind
		}
		switch {
		case d.Asked != nil && d.Answer != nil:
			c.text = askLine(d.Asked) + "\n" + "→ " + d.Answer.Label + " · " + d.Answer.Name
		case d.Asked != nil:
			c.text = askLine(d.Asked)
		}
	}
	return c
}

func askLine(a *askAsked) string {
	return strings.TrimSpace(a.Tool + "  " + a.Summary)
}

// askWord is what an ask is, in a word (the page's ask.* words).
func askWord(kind string) string {
	if w := map[string]string{"permission": "审批", "question": "提问", "plan": "确认计划"}[kind]; w != "" {
		return w
	}
	return kind
}

// readContent is a message's elements as Markdown, its work and activity read off into c.
func readContent(c *cmsg, els []satori.Element) string {
	var b strings.Builder
	var walk func(els []satori.Element)
	walk = func(els []satori.Element) {
		for _, e := range els {
			switch e.Type {
			case "text":
				b.WriteString(e.Attr("content"))
			case "br":
				b.WriteByte('\n')
			case "p":
				if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
					b.WriteByte('\n')
				}
				walk(e.Children)
				b.WriteByte('\n')
			case "b", "strong":
				b.WriteString("**")
				walk(e.Children)
				b.WriteString("**")
			case "i", "em":
				b.WriteString("*")
				walk(e.Children)
				b.WriteString("*")
			case "code":
				b.WriteString("`")
				walk(e.Children)
				b.WriteString("`")
			case "at":
				switch {
				case e.Attr("type") == "all":
					b.WriteString("@全体成员")
				case e.Attr("name") != "":
					b.WriteString("@" + e.Attr("name"))
				default:
					b.WriteString("@" + e.Attr("id"))
				}
			case "sharp":
				b.WriteString("#" + cmpStr(e.Attr("name"), e.Attr("id")))
			case "a":
				inner := satori.Plain(e.Children, nil)
				b.WriteString(cmpStr(inner, e.Attr("href")))
			case "img", "image", "video", "audio", "file":
				name := cmpStr(e.Attr("title"), e.Attr("name"), path.Base(e.Attr("path")))
				if name == "" || name == "." {
					name = map[string]string{"img": "图片", "image": "图片", "video": "视频", "audio": "语音"}[e.Type]
				}
				b.WriteString("[" + cmpStr(name, "文件") + "]")
			case "quote":
				c.quote, _ = strconv.ParseInt(e.Attr("id"), 10, 64)
			case "button":
				// An ask's keys: the chat answers by number under the input.
			case "message":
				b.WriteString("[聊天记录]")
			case satori.Adapter + ":work":
				n := func(k string) int64 { v, _ := strconv.ParseInt(e.Attr(k), 10, 64); return v }
				c.work = &work{steps: int(n("steps")), running: e.Attr("running") != "", tool: e.Attr("tool"), at: n("at"), ms: n("ms"), from: n("from"), to: n("to")}
			case satori.Adapter + ":activity":
				c.did = map[string]string{}
				for _, a := range e.Attrs {
					c.did[a.Key] = a.Value
				}
			default:
				walk(e.Children)
			}
		}
	}
	walk(els)
	return strings.TrimSpace(b.String())
}

func cmpStr(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// workLine is what the agent did, in a line: as the page says it after the turn (did), or its
// steps while and after it works; ms how long. "" for nothing.
func workLine(m *cmsg, now int64, frame string) string {
	var parts []string
	ms := int64(0)
	if d := m.did; len(d) > 0 {
		if n := d["bash"]; n != "" {
			p := "bash " + n
			if d["cmds"] != "" {
				p += "（" + d["cmds"] + "）"
			}
			if d["failed"] != "" {
				p += "，" + d["failed"] + " 次失败"
			}
			parts = append(parts, p)
		}
		if n := d["files"]; n != "" {
			parts = append(parts, n+" 个文件 +"+cmpStr(d["add"], "0")+" −"+cmpStr(d["del"], "0"))
		}
		for _, k := range [][2]string{{"read", "读 "}, {"search", "搜索 "}, {"fetch", "网页 "}, {"agents", "子 agent "}, {"other", "其他工具 "}} {
			if n := d[k[0]]; n != "" {
				parts = append(parts, k[1]+n)
			}
		}
		ms, _ = strconv.ParseInt(d["ms"], 10, 64)
	}
	if w := m.work; w != nil && (len(parts) == 0 || w.running) {
		parts = nil
		if w.running {
			parts = append(parts, frame+" "+cmpStr(w.tool, "思考中"))
			if w.at > 0 {
				ms = now - w.at
			}
		}
		if w.steps > 0 {
			parts = append(parts, strconv.Itoa(w.steps)+" 步")
		}
		if !w.running && w.ms > 0 {
			ms = w.ms
		}
	}
	if len(parts) == 0 {
		return ""
	}
	if ms >= 1000 {
		parts = append(parts, took(ms))
	}
	return strings.Join(parts, " · ")
}

// took is a length of time in words: 12 秒, 3 分 5 秒.
func took(ms int64) string {
	s := max(1, (ms+500)/1000)
	switch {
	case s < 60:
		return strconv.FormatInt(s, 10) + " 秒"
	case s < 3600:
		return strconv.FormatInt(s/60, 10) + " 分 " + strconv.FormatInt(s%60, 10) + " 秒"
	}
	return strconv.FormatInt(s/3600, 10) + " 小时 " + strconv.FormatInt(s/60%60, 10) + " 分"
}

// stepLine is a tool call of the record in a line: its name and what it was given, in short.
func stepLine(b api.Block) string {
	var in map[string]any
	_ = json.Unmarshal([]byte(b.Input), &in)
	arg := ""
	for _, k := range []string{"command", "file_path", "path", "pattern", "query", "url", "description", "prompt"} {
		if s, ok := in[k].(string); ok && s != "" {
			arg = s
			break
		}
	}
	line := b.Name
	if arg != "" {
		line += "  " + strings.Join(strings.Fields(arg), " ")
	}
	if b.Result != nil && b.Result.Error {
		line += "  ✗"
	}
	return line
}

// sortMsgs puts messages in the channel's order: by number, asks still open where they came.
func sortMsgs(ms []*cmsg) {
	sort.SliceStable(ms, func(i, j int) bool {
		a, b := ms[i], ms[j]
		if a.seq > 0 && b.seq > 0 {
			return a.seq < b.seq
		}
		return a.at < b.at
	})
}

// atWords are the words that call a channel's member whose call is call (api.ChannelMember.Call):
// "@" and it; an agent's user id ("<node>/agent:<session>") as Satori's <at id/>.
func atWords(call string) string {
	if ident.IsAgent(call) {
		return `<at id="` + call + `"/>`
	}
	return "@" + call
}
