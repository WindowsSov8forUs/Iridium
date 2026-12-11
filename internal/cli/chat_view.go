package cli

import (
	"context"
	"hash/fnv"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/tui"
)

// chat is the chat's state, changed on its loop alone (run).
type chat struct {
	e    *env
	in   io.Reader
	out  io.Writer
	ctx  context.Context
	do   chan func()
	scr  tui.Screen
	dec  tui.Decoder
	ed   tui.Editor
	quit bool
	code int

	resize  chan struct{}
	sizeOf  func() (int, int)
	suspend func() bool
	redraw  bool // draw everything again (the size changed)
	leaving bool // the last draw: no input
	frame   int

	ws         *websocket.Conn
	keys       []string // the states carried
	stopEvents func()   // ends the event stream of the Iridium before

	servers []chatServer // the Iridiums to pick from (more than one), "" server: none picked yet
	server  string
	sockHC  *http.Client // this computer's own, on its socket

	ch      string // the channel shown, "" none yet
	name    string
	members api.ChannelMembers
	states  map[string]api.SessionState // the agents' sessions
	viewers []api.Viewer                // who has it open
	msgs    []*cmsg
	loading bool
	past    []string // rows of the channels shown before (not drawn again)

	sel   int   // the message selected, -1 none
	menu  *menu // its menu, open
	quote *cmsg // the message the next one answers
	pal   palette
	note  string // an error or a state, under the input till the next key
	mouse bool   // the mouse is reported (off from a wheel turn till the next key)

	cache      map[*cmsg]drawn
	hits       []hit    // what each row drawn is
	inRow      int      // the input's first row
	palHead    int      // the palette's rows over its items (where it is)
	mentionOff string   // the input the names for @ were closed at (Esc)
	menuX      [][2]int // where the menu's keys are, in cells
}

// drawn is a message's body as drawn last: for its rev and width.
type drawn struct {
	rev, width int
	lines      []tui.Line
}

// hit is what a row drawn is: a message's (msg), the menu's, the palette's (item), the input's.
type hit struct {
	what int
	i    int
}

const (
	hitNone = iota
	hitMsg
	hitWork
	hitMenu
	hitPal
	hitInput
)

const gutter = 2

// inPad is the cells of air left and right of the input's text, in its shade.
const inPad = 1

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (c *chat) spin() string { return spinner[c.frame%len(spinner)] }

// draw draws the chat as it is now.
func (c *chat) draw() {
	rows := c.rows(!c.leaving)
	crow, ccol := -1, 0
	if !c.leaving {
		_, r, col := c.ed.Layout(prompt(), c.scr.W-2*inPad)
		crow, ccol = c.inRow+r, col+inPad
	}
	var s string
	if c.redraw {
		c.redraw = false
		c.past = nil // drawn at another width: not again
		rows = c.rows(!c.leaving)
		s = c.scr.Redraw(rows, crow, ccol)
	} else {
		s = c.scr.Draw(rows, crow, ccol)
	}
	io.WriteString(c.out, s)
}

func prompt() tui.Span { return tui.S("› ", tui.Accent) }

// rows are the chat's rows: the conversation, then (live) what is under it: the asks, the
// status, the input, the palette.
func (c *chat) rows(live bool) []string {
	w := c.scr.W
	var rows []string
	c.hits = c.hits[:0]
	add := func(l tui.Line, h hit) {
		rows = append(rows, l.String())
		c.hits = append(c.hits, h)
	}
	for _, r := range c.past {
		rows = append(rows, r)
		c.hits = append(c.hits, hit{})
	}
	now := time.Now().UnixMilli()
	menuAt := -1
	if c.menu != nil && c.sel >= 0 {
		menuAt = c.sel
	}
	for i, m := range c.msgs {
		lines, workAt := c.message(i, m, w, now)
		for j, l := range lines {
			if i == c.sel && len(l) > 0 {
				l = append(tui.Line{tui.S("▌", tui.Accent), tui.S(" ", 0)}, l[1:]...)
			}
			h := hit{hitMsg, i}
			if j >= workAt && workAt >= 0 {
				h.what = hitWork
			}
			add(l, h)
		}
		if i == menuAt && len(rows)-1 >= c.scr.Visible() {
			add(c.menuLine(), hit{hitMenu, 0})
			menuAt = -2
		}
	}
	if !live {
		return rows
	}
	add(nil, hit{})
	if c.quote != nil {
		add(tui.Line{tui.S("  ↪ #"+strconv.FormatInt(c.quote.seq, 10)+" "+c.quote.who+"  "+oneLine(c.quote.text, w-20), tui.Faint)}, hit{})
	}
	if asks := c.askLines(w); len(asks) > 0 {
		for _, l := range asks {
			add(l, hit{})
		}
		add(nil, hit{})
	}
	if menuAt >= 0 {
		m := c.msgs[menuAt]
		add(tui.Line{tui.S("  #"+strconv.FormatInt(m.seq, 10)+" "+m.who+"  "+oneLine(m.text, w-20), tui.Faint)}, hit{})
		add(c.menuLine(), hit{hitMenu, 0})
	}
	if c.note != "" {
		add(tui.Line{tui.S("  "+tui.Cut(c.note, w-3), tui.Faint)}, hit{})
	}
	// Over the input: what pops up (the palette, the names for @), else the status; the input
	// last, at the bottom: a shaded block, a row of air above and under its lines.
	if pl := c.paletteLines(w); len(pl) > 0 {
		for i, l := range pl {
			add(l, hit{hitPal, i - c.palHead})
		}
	} else {
		add(c.status(w), hit{})
	}
	shade := tui.Shade
	add(tui.Line{}.On(shade, w), hit{hitInput, -1})
	in, _, _ := c.ed.Layout(prompt(), w-2*inPad)
	c.inRow = len(rows)
	for j, l := range in {
		l = append(tui.Line{tui.S(strings.Repeat(" ", inPad), 0)}, l...)
		if j == 0 && c.ed.Empty() {
			l = append(l, tui.S(c.placeholder(), tui.Faint))
		}
		add(l.CutTo(w).On(shade, w), hit{hitInput, 0})
	}
	add(tui.Line{}.On(shade, w), hit{hitInput, -1})
	return rows
}

// message is message i's rows: a header (who, when) unless it goes on from the one before, its
// words, its work in a faint line (its steps under it, unfolded).
func (c *chat) message(i int, m *cmsg, w int, now int64) (lines []tui.Line, workAt int) {
	pad := tui.S(strings.Repeat(" ", gutter), 0)
	if m.kind == "event" {
		out := []tui.Line{nil}
		for _, p := range strings.Split(m.text, "\n") {
			for _, l := range tui.Wrap(tui.Line{tui.S(p, tui.Faint)}, w-gutter-1) {
				out = append(out, append(tui.Line{pad}, l...))
			}
		}
		return out, -1
	}
	if m.text == "" && m.kind != "ask" {
		// Work alone (no words yet, or none): a line of who and what, no header.
		wl := workLine(m, now, c.spin())
		if wl == "" {
			return nil, -1
		}
		out := []tui.Line{{pad, tui.S(tui.Cut(fold(m)+m.who+" · "+wl, w-gutter-1), tui.Faint)}}
		if !c.goesOn(i) {
			out = append([]tui.Line{nil}, out...)
		}
		return append(out, c.steps(m, pad, w)...), len(out) - 1
	}
	var out []tui.Line
	person := c.person(m)
	if !c.goesOn(i) {
		head := tui.Line{pad, tui.S(m.who, tui.Bold|authorColor(m.uid))}
		if tag := c.modelTag(m.uid); tag != "" {
			head = append(head, tui.S("  "+tag, 0))
		}
		head = append(head, tui.S("  "+clock(m.at), tui.Faint))
		if m.kind == "ask" {
			head = append(head, tui.S("  "+askWord(c.askKind(m)), tui.Faint))
		}
		if m.kind == "error" {
			head = append(head, tui.S("  出错", tui.Faint))
		}
		out = append(out, nil)
		if person {
			out = append(out, tui.Line{})
		}
		out = append(out, head)
	}
	if m.quote > 0 {
		out = append(out, tui.Line{pad, tui.S("↪ #"+strconv.FormatInt(m.quote, 10), tui.Faint)})
	}
	if c.cache == nil {
		c.cache = map[*cmsg]drawn{}
	}
	d, ok := c.cache[m]
	if !ok || d.rev != m.rev || d.width != w {
		d = drawn{rev: m.rev, width: w, lines: tui.Markdown(m.text, w-gutter-1)}
		if m.kind == "ask" {
			d.lines = tui.Wrap(tui.Line{tui.S(strings.ReplaceAll(m.text, "\n", "  "), tui.Faint)}, w-gutter-1)
		}
		c.cache[m] = d
	}
	for _, l := range d.lines {
		out = append(out, append(tui.Line{pad}, l...))
	}
	if m.writing {
		if n := len(out); n > 0 && len(out[n-1]) > 1 {
			out[n-1] = append(out[n-1], tui.S(" ▍", tui.Accent))
		} else {
			out = append(out, tui.Line{pad, tui.S("▍", tui.Accent)})
		}
	}
	if person {
		// A person's words stand apart in the input's shade, a row of air under them.
		if i+1 >= len(c.msgs) || !c.goesOn(i+1) {
			out = append(out, tui.Line{})
		}
		start := 0
		if !c.goesOn(i) {
			start = 1
		}
		for j := start; j < len(out); j++ {
			out[j] = out[j].On(tui.Shade, w)
		}
	}
	workAt = -1
	if wl := workLine(m, now, c.spin()); wl != "" {
		workAt = len(out)
		out = append(out, tui.Line{pad, tui.S(tui.Cut(fold(m)+wl, w-gutter-1), tui.Faint)})
		out = append(out, c.steps(m, pad, w)...)
	}
	return out, workAt
}

func fold(m *cmsg) string {
	if m.open {
		return "▾ "
	}
	return "▸ "
}

// steps are m's calls, a faint line each, while its work is unfolded.
func (c *chat) steps(m *cmsg, pad tui.Span, w int) []tui.Line {
	if !m.open {
		return nil
	}
	var out []tui.Line
	for _, s := range m.steps {
		out = append(out, tui.Line{pad, tui.S("  "+tui.Cut(s, w-gutter-3), tui.Faint)})
	}
	return out
}

// goesOn: message i is said by whom said the one before, soon after: no header of its own.
func (c *chat) goesOn(i int) bool {
	if i == 0 {
		return false
	}
	a, b := c.msgs[i-1], c.msgs[i]
	return a.uid == b.uid && a.kind != "event" && a.kind != "ask" && b.kind != "ask" && b.kind != "error" && b.at-a.at < 5*60*1000
}

func (c *chat) askKind(m *cmsg) string {
	for _, st := range c.states {
		for _, a := range st.Asks {
			if a.Card != nil && a.Card.ID == m.card {
				return a.Card.Kind
			}
		}
	}
	return m.askKind
}

func clock(ms int64) string {
	if ms == 0 {
		return ""
	}
	t := time.UnixMilli(ms)
	if time.Since(t) > 20*time.Hour {
		return t.Format("01-02 15:04")
	}
	return t.Format("15:04")
}

func oneLine(s string, w int) string { return tui.Cut(strings.Join(strings.Fields(s), " "), max(8, w)) }

// status is the line over the input: the server (of several), the channel, who is at work (its
// tool, how long), who is looking; Tab shows them all.
func (c *chat) status(w int) tui.Line {
	l := tui.Line{tui.S("  ", 0)}
	if len(c.servers) > 1 && c.server != "" {
		l = append(l, tui.S(serverName(c.server)+" · ", tui.Faint))
	}
	switch {
	case c.server == "" && len(c.servers) > 1:
		return append(l, tui.S("选择服务器", tui.Faint))
	case c.ch == "":
		return append(l, tui.S("选择频道", tui.Faint))
	case c.name == "":
		l = append(l, tui.S(c.ch[:min(8, len(c.ch))], tui.Bold))
	default:
		l = append(l, tui.S(tui.Cut(c.name, w/3), tui.Bold))
	}
	now := time.Now().UnixMilli()
	for _, a := range c.agents() {
		st, ok := c.states[a.Session]
		if !ok {
			continue
		}
		uid := c.agentUID(a.Session)
		nick := tui.S(cmpStr(a.Shown, a.Nick, string(a.Agent)), tui.Bold|authorColor(uid))
		switch {
		case st.Status == api.StatusWaiting:
			l = append(l, tui.S("   ● ", tui.Accent), nick, tui.S(" 等你确认", 0))
		case busy(st.Status):
			what := map[api.Status]string{api.StatusStarting: " 启动中", api.StatusCompacting: " 压缩中"}[st.Status]
			if what == "" {
				what = " 正在工作"
				if wk := c.working(uid); wk != nil {
					if wk.tool != "" {
						what += " · " + wk.tool
					}
					if wk.at > 0 && now-wk.at >= 1000 {
						what += " · " + took(now-wk.at)
					}
				}
			}
			l = append(l, tui.S("   "+c.spin()+" ", tui.Accent), nick, tui.S(what, 0))
		case st.Status == api.StatusError:
			l = append(l, tui.S("   ", 0), nick, tui.S(" 出错", 0))
		}
	}
	if vs := c.viewerNames(); len(vs) > 0 {
		l = append(l, tui.S("   正在看 ", tui.Faint), tui.S(strings.Join(vs, "、"), 0))
	}
	if c.loading {
		l = append(l, tui.S("   载入中", tui.Faint))
	}
	if l.Width() > w-1 {
		l = append(l.CutTo(w-3), tui.S("…", tui.Faint))
	}
	return l
}

// working is the work going on in agent uid's latest message, nil none.
func (c *chat) working(uid string) *work {
	for i := len(c.msgs) - 1; i >= 0; i-- {
		if m := c.msgs[i]; m.uid == uid && m.work != nil && m.work.running {
			return m.work
		}
	}
	return nil
}

// viewerNames are who has the channel open now, but the chat's own login.
func (c *chat) viewerNames() []string {
	var out []string
	for _, v := range c.viewers {
		if v.Member == c.members.Me {
			continue
		}
		out = append(out, cmpStr(v.Name, v.Member))
	}
	return out
}

// serverName is a server's name as the chat says it: this computer's own is 本机.
func serverName(n string) string {
	if n == localServer {
		return "本机"
	}
	return n
}

func (c *chat) placeholder() string {
	if c.ch == "" {
		return ""
	}
	return "发消息，/ 命令，@ 提到"
}

// person: m is a person's words (not an agent's, a bot's, a note, an ask).
func (c *chat) person(m *cmsg) bool {
	return !m.bot && m.uid != "" && !ident.IsAgent(m.uid) && (m.kind == "" || m.kind == "user")
}

// agentUID is the user id of session's agent of the Iridium shown ("<node>/agent:<session>").
func (c *chat) agentUID(session string) string { return ident.AgentOf(c.e.node, session) }

// authorPalette are the names' colours: quiet ones of the 256, one per author by its id.
var authorPalette = []int{110, 174, 150, 180, 139, 109, 216, 146}

func authorColor(uid string) tui.Style {
	h := fnv.New32a()
	h.Write([]byte(uid))
	return tui.Fg(authorPalette[h.Sum32()%uint32(len(authorPalette))])
}

// modelTag is the model and effort an agent (its user id, "<node>/agent:<session>") runs: "Opus
// 5.5 · high"; "" for one not an agent.
func (c *chat) modelTag(uid string) string {
	_, sid, ok := ident.Session(uid)
	if !ok || sid == "" {
		return ""
	}
	st := c.states[sid]
	var mem api.ChannelMember
	for _, m := range c.members.Members {
		if m.Session == sid {
			mem = m
		}
	}
	name := modelName(st, cmpStr(st.Model, mem.Model, st.Pick))
	effort := cmpStr(st.EffortNow, st.Effort, mem.Effort)
	if name == "" {
		return effort
	}
	if effort == "" {
		return name
	}
	return name + " · " + effort
}

// modelName is model id as the agent names it, else in short (claude-opus-5-5: Opus 5.5).
func modelName(st api.SessionState, id string) string {
	if id == "" {
		return ""
	}
	for _, m := range st.Models {
		if (m.Value == id || m.Resolved == id) && m.Name != "" && !strings.HasPrefix(strings.ToLower(m.Name), "default") {
			return m.Name
		}
	}
	base, _, _ := strings.Cut(id, "[")
	rest, ok := strings.CutPrefix(base, "claude-")
	if !ok {
		return id
	}
	parts := strings.Split(rest, "-")
	var words, nums []string
	for _, p := range parts {
		if p == "" {
			continue
		}
		if p[0] >= '0' && p[0] <= '9' {
			if len(p) >= 8 { // a date
				continue
			}
			nums = append(nums, p)
		} else {
			words = append(words, strings.ToUpper(p[:1])+p[1:])
		}
	}
	out := strings.Join(words, " ")
	if len(nums) > 0 {
		out += " " + strings.Join(nums, ".")
	}
	return out
}

// asks are the open asks of the channel's agents: the first whole, with its options numbered
// (typed and Enter answers), the rest counted.
func (c *chat) askLines(w int) []tui.Line {
	var asks []api.Ask
	var who []string
	for _, a := range c.agents() {
		for _, q := range c.states[a.Session].Asks {
			if q.Card != nil {
				asks = append(asks, q)
				who = append(who, cmpStr(a.Shown, a.Nick, string(a.Agent)))
			}
		}
	}
	if len(asks) == 0 {
		return nil
	}
	cd := asks[0].Card
	out := []tui.Line{{tui.S("  ", 0), tui.S(who[0], tui.Bold), tui.S("  "+askWord(cd.Kind)+"  "+cd.Title, tui.Faint)}}
	for _, s := range cd.Summary {
		for _, l := range tui.Wrap(tui.Line{tui.S(s, 0)}, w-gutter-1) {
			out = append(out, append(tui.Line{tui.S("  ", 0)}, l...))
		}
	}
	l := tui.Line{tui.S("  ", 0)}
	for i, o := range cd.Options {
		item := tui.Line{tui.S(strconv.Itoa(i+1)+" ", tui.Accent), tui.S(o.Text+"   ", 0)}
		if l.Width()+item.Width() > w-1 && len(l) > 1 {
			out = append(out, l)
			l = tui.Line{tui.S("  ", 0)}
		}
		l = append(l, item...)
	}
	out = append(out, l)
	if len(asks) > 1 {
		out = append(out, tui.Line{tui.S("  还有 "+strconv.Itoa(len(asks)-1)+" 个", tui.Faint)})
	}
	return out
}

// openAsk is the ask the numbers typed answer, nil for none.
func (c *chat) openAsk() *api.Card {
	for _, a := range c.agents() {
		for _, q := range c.states[a.Session].Asks {
			if q.Card != nil {
				return q.Card
			}
		}
	}
	return nil
}
