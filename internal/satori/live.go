package satori

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/channel"
)

// Messages as they are written (docs/satori.md "边写边发与工作行"; internal/relay writes them): what an agent says
// in a turn a channel's message woke is a message of that channel from the moment it begins to
// write it (message-created, _data.writing), changed as it grows (message-updated, the whole of it
// each time) and once more when it is whole. What it does after is that message's work
// (<iridium:work>), changed with each call. These go to the connections that asked for them
// (Identify.Live); the others are told each message once, whole (Whole).

// thoughtAttr is the thought of a work element (workElement): its value escaped, no '"' in it.
var thoughtAttr = regexp.MustCompile(`(<` + Adapter + `:work\b[^>]*?) thought="[^"]*"`)

// unthought is content with its work's thought taken out, for a guest (otae, 2026-12-07): that
// the agent thinks and since when stay, not what it thinks.
func (s *Service) unthought(c Caller, content string) string {
	if !strings.Contains(content, ` thought="`) || !s.b.Guest(c) {
		return content
	}
	return thoughtAttr.ReplaceAllString(content, "$1")
}

// workElement is the work a message carries, as an element after its words: running, steps,
// tool (the last call's name), ms, at, and from, to: the lines of the agent's record it spans.
func workElement(w *channel.Work) string {
	if w == nil || (w.Steps == 0 && !w.Running) {
		return ""
	}
	kv := []string{"steps", strconv.Itoa(w.Steps)}
	if w.Running {
		kv = append(kv, "running", "true")
	}
	if w.Tool != "" {
		kv = append(kv, "tool", w.Tool)
	}
	if w.Tools != "" && w.Tools != w.Tool {
		kv = append(kv, "tools", w.Tools)
	}
	num := func(k string, n int64) {
		if n != 0 {
			kv = append(kv, k, strconv.FormatInt(n, 10))
		}
	}
	num("agents", int64(w.Agents))
	if w.Thinking != 0 {
		num("thinking", w.Thinking)
		if w.Thought != "" {
			kv = append(kv, "thought", w.Thought)
		}
	}
	num("at", w.At)
	num("ms", w.Ms)
	kv = append(kv, "from", strconv.FormatInt(w.From, 10))
	num("to", w.To)
	return String([]Element{Tag(Adapter+":work", kv)})
}

// Live tells the connections of m's channel that take messages live of m: typ
// message-created or message-updated; passing: it will be told again soon.
func (s *Service) Live(typ string, m channel.Message, passing bool, origin string) {
	m = s.withVisualizations(m)
	st, err := s.b.Session(m.Channel)
	if err != nil {
		return
	}
	msg := Message{ID: strconv.FormatInt(m.Seq, 10), Content: s.logContent(m), User: s.authorOf(m, nil), Member: s.memberOf(m), CreatedAt: m.At, Data: logData(m)}
	msg.Content += activityElement(m.D.Activity, false) + workElement(m.D.Work)
	if typ == "message-updated" {
		msg.UpdatedAt = time.Now().UnixMilli()
	}
	s.emitTo(toLive, passing, st.Session, fileOwner(m), Event{Type: typ, Message: &msg, User: msg.User}, s.logFiles(m), logData(m).Kind, origin)
}

// Gone tells those who take messages live that m is no more.
func (s *Service) Gone(m channel.Message, origin string) {
	st, err := s.b.Session(m.Channel)
	if err != nil {
		return
	}
	msg := Message{ID: strconv.FormatInt(m.Seq, 10), User: s.authorOf(m, nil), Member: s.memberOf(m), CreatedAt: m.At, Data: logData(m)}
	s.emitTo(toLive, false, st.Session, "", Event{Type: "message-deleted", Message: &msg, User: msg.User}, nil, logData(m).Kind, origin)
}
