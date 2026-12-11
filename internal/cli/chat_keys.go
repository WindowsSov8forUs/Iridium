package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/tui"
)

// key is a key pressed, a paste or the mouse.
func (c *chat) key(k tui.Key) {
	if k.Kind == tui.KeyCursor {
		return
	}
	if k.Kind != tui.KeyMouse {
		c.note = ""
		if !c.mouse {
			c.mouse = true
			io.WriteString(c.out, mouseOn)
		}
	}
	if k.Kind == tui.KeyMouse {
		c.click(k)
		return
	}
	if k.Ctrl && k.Kind == tui.KeyRune {
		switch k.Rune {
		case 'c':
			c.quit = true
			return
		case 'd':
			if c.ed.Empty() {
				c.quit = true
				return
			}
			c.ed.Delete()
		case 'z':
			if c.suspend != nil && c.suspend() {
				c.redraw = true
			}
		case 'l':
			c.redraw = true
		case 'a':
			c.ed.Home()
		case 'e':
			c.ed.End()
		case 'b':
			c.ed.Left()
		case 'f':
			c.ed.Right()
		case 'w':
			c.ed.KillWord()
		case 'u':
			c.ed.KillStart()
		case 'k':
			c.ed.KillEnd()
		case 'p':
			c.up()
		case 'n':
			c.down()
		}
		c.typed()
		return
	}
	if c.menu != nil {
		c.menuKey(k)
		return
	}
	switch k.Kind {
	case tui.KeyEsc:
		// Esc never stops an agent (/ › 停止 does): it closes what is open.
		switch {
		case c.palOpen() && c.ch == "":
			if !c.back() {
				return
			}
			c.ed.Set("/")
		case c.palOpen():
			if c.back() {
				c.ed.Set("/")
			} else {
				c.ed.Set("")
			}
		case c.mentionOpen():
			c.mentionOff = c.ed.Text()
		case c.sel >= 0:
			c.sel = -1
		case c.quote != nil:
			c.quote = nil
		default:
			return
		}
	case tui.KeyUp:
		c.up()
	case tui.KeyDown:
		c.down()
	case tui.KeyEnter:
		c.enter()
	case tui.KeyTab:
		switch {
		case c.palOpen():
			if its := c.items(); len(its) > 0 && its[c.pal.sel].level != "" {
				c.into(its[c.pal.sel].level)
				return
			}
		case c.mentionOpen():
			c.enter()
			return
		case c.ed.Empty() && c.ch != "":
			// Who is in the channel, at work, looking: all of them.
			c.openPalette("")
			c.into("members")
			return
		}
	case tui.KeyNewline:
		c.ed.Insert("\n")
	case tui.KeyLeft:
		if k.Ctrl || k.Alt {
			c.ed.WordLeft()
		} else {
			c.ed.Left()
		}
	case tui.KeyRight:
		if k.Ctrl || k.Alt {
			c.ed.WordRight()
		} else {
			c.ed.Right()
		}
	case tui.KeyHome:
		c.ed.Home()
	case tui.KeyEnd:
		c.ed.End()
	case tui.KeyBackspace:
		switch {
		case k.Alt || k.Ctrl:
			c.ed.KillWord()
		case c.ed.Text() == "/" && c.back():
		case c.ed.Text() == "/" && c.ch == "":
		case c.ed.Empty() && c.quote != nil:
			c.quote = nil
		default:
			c.ed.Backspace()
		}
	case tui.KeyDelete:
		c.ed.Delete()
	case tui.KeyPaste:
		c.sel = -1
		c.ed.Insert(k.Text)
	case tui.KeyRune:
		if k.Alt {
			switch k.Rune {
			case 'b':
				c.ed.WordLeft()
			case 'f':
				c.ed.WordRight()
			}
			break
		}
		c.sel = -1
		c.ed.Insert(string(k.Rune))
	}
	c.typed()
}

// typed: the input may have changed: the palette's lists as it now asks.
func (c *chat) typed() {
	t := c.ed.Text()
	if t == c.pal.last {
		return
	}
	c.pal.last, c.pal.sel = t, 0
	if !strings.HasPrefix(t, "/") {
		return
	}
	if t == "/" && c.server == "" && len(c.servers) > 1 {
		return
	}
	if t == "/" && time.Since(c.pal.at) > 5*time.Second {
		c.loadChannels()
	}
}

func (c *chat) up() {
	switch {
	case c.popOpen():
		c.pal.sel = max(0, c.pal.sel-1)
	case c.sel >= 0:
		c.sel = max(0, c.sel-1)
	case c.ed.Empty() && len(c.msgs) > 0:
		c.sel = len(c.msgs) - 1
	case !c.ed.Up():
		c.ed.Prev()
	}
}

func (c *chat) down() {
	switch {
	case c.popOpen():
		c.pal.sel = min(len(c.popItems())-1, c.pal.sel+1)
	case c.sel >= 0:
		if c.sel++; c.sel >= len(c.msgs) {
			c.sel = -1
		}
	case !c.ed.Down():
		c.ed.Next()
	}
}

// enter: the palette's item run; a selected message's menu opened; an ask answered by its
// numbers; else the input said in the channel.
func (c *chat) enter() {
	text := c.ed.Text()
	switch {
	case c.mentionOpen():
		if its := c.mentionItems(); len(its) > 0 {
			its[min(c.pal.sel, len(its)-1)].run()
		}
	case c.palOpen():
		its := c.items()
		if len(its) == 0 {
			return
		}
		it := its[min(c.pal.sel, len(its)-1)]
		if it.level != "" {
			c.into(it.level)
			return
		}
		c.ed.Submit()
		c.pal.level = ""
		if it.run != nil {
			it.run()
		}
		if c.ch == "" && !c.palOpen() {
			c.openPalette("")
		}
	case c.sel >= 0:
		c.menu = &menu{}
	case c.answer(text):
		c.ed.Submit()
	case c.ch == "":
		c.openPalette("")
	default:
		c.send(c.ed.Submit())
	}
}

// answer: text is the numbers of an open ask's options (more than one for a question of several
// parts): pressed.
func (c *chat) answer(text string) bool {
	cd := c.openAsk()
	if cd == nil {
		return false
	}
	var picked []string
	for _, f := range strings.Fields(text) {
		n, err := strconv.Atoi(f)
		if err != nil || n < 1 || n > len(cd.Options) {
			return false
		}
		picked = append(picked, cd.Options[n-1].ID)
	}
	if len(picked) == 0 {
		return false
	}
	body := map[string]any{"id": cd.ID, "option": picked[0]}
	if len(picked) > 1 || len(cd.Multi) > 0 || cd.Kind == "question" && len(cd.Summary) > 1 {
		body = map[string]any{"id": cd.ID, "choices": picked}
	}
	c.async(func() error {
		_, err := c.e.satori("internal/button", body)
		return err
	}, c.fail)
	return true
}

// ---- the mouse ----

// click: a message selected (left), its menu (right), a key of the menu, an item of the
// palette, a place in the input. A wheel turned hands the mouse back to the terminal (it
// scrolls, text selects) till the next key.
func (c *chat) click(k tui.Key) {
	m := k.Mouse
	if m.Wheel != 0 {
		c.mouse = false
		io.WriteString(c.out, mouseOff)
		return
	}
	if m.Release || m.Motion {
		return
	}
	row := c.scr.RowAt(m.Y)
	h := hit{}
	if row >= 0 && row < len(c.hits) {
		h = c.hits[row]
	}
	switch h.what {
	case hitMsg:
		switch {
		case m.Button == 2:
			c.sel, c.menu = h.i, &menu{}
		case c.sel == h.i && c.menu == nil:
			c.sel = -1
		default:
			c.sel, c.menu = h.i, nil
		}
	case hitWork:
		c.toggleWork(c.msgs[h.i])
	case hitMenu:
		for i, x := range c.menuX {
			if m.X-1 >= x[0] && m.X-1 < x[1] {
				c.menu.sel = i
				c.menuRun()
				return
			}
		}
	case hitPal:
		if h.i < 0 {
			if c.back() {
				c.ed.Set("/")
			}
			return
		}
		c.pal.sel = h.i + c.pal.top
		if c.mentionOpen() {
			c.enter()
			return
		}
		c.enter()
	case hitInput:
		if h.i >= 0 {
			c.ed.SetCursor(c.ed.ColAt(prompt(), c.scr.W-2*inPad, row-c.inRow, m.X-1-inPad))
		}
	default:
		c.sel, c.menu = -1, nil
	}
}

// ---- a message's menu ----

type menu struct {
	sel   int
	emoji bool
}

var emojis = []string{"👍", "🎉", "😂", "👀", "🙏", "✅"}

// menuItems are the keys of the selected message's menu.
func (c *chat) menuItems() []string {
	if c.menu.emoji {
		return emojis
	}
	m := c.msgs[c.sel]
	items := []string{"引用", "复制"}
	if m.kind == "user" && c.own(m) {
		items = append(items, "撤回")
	}
	if m.seq > 0 {
		items = append(items, "表情")
	}
	if m.work != nil || len(m.did) > 0 {
		items = append(items, map[bool]string{true: "折叠", false: "展开"}[m.open])
	}
	return items
}

// menuLine is the menu drawn, under its message.
func (c *chat) menuLine() tui.Line {
	l := tui.Line{tui.S("    ", 0)}
	c.menuX = c.menuX[:0]
	x := 4
	for i, it := range c.menuItems() {
		st := tui.Faint
		if i == c.menu.sel {
			st = tui.Accent | tui.Bold
		}
		w := tui.Width(it)
		c.menuX = append(c.menuX, [2]int{x, x + w})
		l = append(l, tui.S(it, st), tui.S("   ", 0))
		x += w + 3
	}
	return l
}

func (c *chat) menuKey(k tui.Key) {
	n := len(c.menuItems())
	switch k.Kind {
	case tui.KeyEsc:
		c.menu = nil
	case tui.KeyLeft, tui.KeyBackTab, tui.KeyUp:
		c.menu.sel = (c.menu.sel + n - 1) % n
	case tui.KeyRight, tui.KeyTab, tui.KeyDown:
		c.menu.sel = (c.menu.sel + 1) % n
	case tui.KeyEnter:
		c.menuRun()
	}
}

// menuRun does the menu's key selected.
func (c *chat) menuRun() {
	m := c.msgs[c.sel]
	it := c.menuItems()[c.menu.sel]
	if c.menu.emoji {
		c.menu, c.sel = nil, -1
		c.async(func() error {
			_, err := c.e.satori("reaction.create", map[string]any{"channel_id": c.ch, "message_id": strconv.FormatInt(m.seq, 10), "emoji_id": it})
			return err
		}, c.fail)
		return
	}
	switch it {
	case "表情":
		c.menu = &menu{emoji: true}
		return
	case "引用":
		c.quote = m
		if !c.own(m) && m.who != "" && !strings.HasPrefix(c.ed.Text(), "@"+m.who) {
			c.ed.SetCursor(0)
			c.ed.Insert("@" + m.who + " ")
			c.ed.End()
		}
	case "复制":
		io.WriteString(c.out, "\x1b]52;c;"+base64.StdEncoding.EncodeToString([]byte(m.text))+"\x07")
		c.note = "已复制"
	case "撤回":
		c.async(func() error {
			_, err := c.e.satori("message.delete", map[string]any{"channel_id": c.ch, "message_id": strconv.FormatInt(m.seq, 10)})
			return err
		}, c.fail)
	case "展开", "折叠":
		c.toggleWork(m)
	}
	c.menu, c.sel = nil, -1
}

// own: m was said by the chat's own login: its user is the login (Me "<app>/<login>"), or the
// app for one of no login.
func (c *chat) own(m *cmsg) bool {
	me := c.members.Me
	return m.uid != "" && (m.uid == me || strings.HasSuffix(me, "/"+m.uid) || me == m.uid+"/*")
}

// toggleWork folds or unfolds m's work: its calls, read from its agent's record.
func (c *chat) toggleWork(m *cmsg) {
	m.open = !m.open
	m.rev++
	if !m.open || m.steps != nil || m.session == "" {
		return
	}
	from, to := int64(-1), int64(0)
	if m.work != nil {
		from, to = m.work.from, m.work.to
	} else if m.from != nil {
		from, to = *m.from, m.to
	}
	id := m.session
	if from < 0 {
		c.stepsBefore(m)
		return
	}
	c.async(func() error {
		var steps []string
		next := from
		for range 20 {
			raw, err := c.e.satori("internal/block.list", map[string]any{"channel_id": id, "next": strconv.FormatInt(next, 10), "direction": "after", "_data": map[string]any{"blocks": true}})
			if err != nil {
				return err
			}
			var l struct {
				Data satori.PageData `json:"_data"`
			}
			if err := json.Unmarshal(raw, &l); err != nil {
				return err
			}
			done := false
			for _, b := range l.Data.Blocks {
				line, _, _ := strings.Cut(b.At, ".")
				n, _ := strconv.ParseInt(line, 10, 64)
				if to > 0 && n >= to {
					done = true
					break
				}
				if b.Kind == api.BlockKindTool {
					steps = append(steps, stepLine(b))
				}
			}
			if done || l.Data.End <= next || to == 0 {
				break
			}
			next = l.Data.End
		}
		c.later(func() {
			if len(steps) == 0 {
				steps = []string{"—"}
			}
			m.steps = steps
			m.rev++
		})
		return nil
	}, c.fail)
}

// stepsBefore reads m's calls where its message says only what was done before it
// (<iridium:activity>): those of its record between its words and the words before them.
func (c *chat) stepsBefore(m *cmsg) {
	line, _, _ := strings.Cut(m.block, ".")
	if m.block == "" {
		m.steps = []string{"—"}
		return
	}
	id := m.session
	c.async(func() error {
		raw, err := c.e.satori("internal/block.list", map[string]any{"channel_id": id, "next": line, "direction": "before", "limit": 60, "_data": map[string]any{"blocks": true}})
		if err != nil {
			return err
		}
		var l struct {
			Data satori.PageData `json:"_data"`
		}
		if err := json.Unmarshal(raw, &l); err != nil {
			return err
		}
		var steps []string
		for i := len(l.Data.Blocks) - 1; i >= 0; i-- {
			b := l.Data.Blocks[i]
			if b.At == m.block {
				continue
			}
			if b.Kind == api.BlockKindUser || b.Kind == api.BlockKindAssistant {
				break
			}
			if b.Kind == api.BlockKindTool {
				steps = append([]string{stepLine(b)}, steps...)
			}
		}
		c.later(func() {
			if len(steps) == 0 {
				steps = []string{"—"}
			}
			m.steps = steps
			m.rev++
		})
		return nil
	}, c.fail)
}

// ---- the palette: / then words; Enter goes ----

// The palette goes by levels: at the top the commands and the groups (what is typed finds
// channels in any); a group's channels; a command's choices (an agent, a model, …). Enter on one
// with a level goes into it, nothing typed in the input; Backspace on an empty filter goes back.
type palette struct {
	sel, top int
	last     string           // the input it was made for
	level    string           // "" the top, "group:<id>", a command, "<command>@<session>"
	stack    []string         // the levels it came through
	chans    []satori.Channel // the channels to go to
	groups   []satori.Channel // the folders they are in
	at       time.Time        // when they were read
	lists    map[string][]item
}

// item is a row of the palette: run does it; level, the one it goes into.
type item struct {
	label, desc string
	level       string
	run         func()
}

func (c *chat) palOpen() bool { return strings.HasPrefix(c.ed.Text(), "/") }

// openPalette opens the palette at its top with arg typed.
func (c *chat) openPalette(arg string) {
	c.pal.level, c.pal.stack = "", nil
	c.ed.Set("/" + arg)
	c.typed()
}

// into goes into a level of the palette.
func (c *chat) into(level string) {
	c.pal.stack = append(c.pal.stack, c.pal.level)
	c.pal.level, c.pal.sel, c.pal.top = level, 0, 0
	c.ed.Set("/")
	c.pal.last = "/"
	if level == "invite" {
		c.loadInvite()
	}
}

// back goes up a level; false at the top.
func (c *chat) back() bool {
	switch {
	case c.pal.level == "":
		return false
	case c.pal.level == "server" && c.server == "":
		return false
	case len(c.pal.stack) > 0:
		n := len(c.pal.stack) - 1
		c.pal.level, c.pal.stack = c.pal.stack[n], c.pal.stack[:n]
	default:
		c.pal.level = ""
	}
	c.pal.sel, c.pal.top = 0, 0
	return true
}

// commands are the palette's own; level, those that list choices.
var palCommands = []struct {
	name, desc string
	level      bool
}{
	{"stop", "停止", true},
	{"model", "模型", true},
	{"effort", "思考强度", true},
	{"invite", "邀请", true},
	{"members", "成员", true},
	{"record", "记录", true},
	{"new", "新频道，同样的 agent", false},
	{"quit", "退出", false},
}

// items are the palette's rows at its level for what is typed.
func (c *chat) items() []item {
	q := strings.TrimPrefix(c.ed.Text(), "/")
	lv := c.pal.level
	if g, ok := strings.CutPrefix(lv, "group:"); ok {
		return filter(c.chanItems(g), q)
	}
	if lv == "server" {
		var its []item
		for _, sv := range c.servers {
			desc := sv.URL
			if sv.Local() {
				desc = "这台电脑上的 Iridium"
			}
			if sv.Name == c.server {
				desc = "● " + desc
			}
			its = append(its, item{label: serverName(sv.Name), desc: desc, run: func() { c.pickServer(sv) }})
		}
		return filter(its, q)
	}
	if lv != "" {
		return filter(c.choices(lv), q)
	}
	var out []item
	if c.ch != "" {
		for _, cm := range palCommands {
			it := item{label: "/" + cm.name, desc: cm.desc}
			name := cm.name
			if cm.level {
				it.level = name
				if as := c.agents(); len(as) == 1 && (name == "model" || name == "effort") {
					it.level = name + "@" + as[0].Session
				}
			} else {
				it.run = func() { c.runArg(name, "") }
			}
			out = append(out, it)
		}
	}
	if len(c.servers) > 1 {
		out = append(out, item{label: "/server", desc: "服务器 · " + serverName(c.server), level: "server"})
	}
	var groups []item
	for _, g := range c.pal.groups {
		n := 0
		for _, ch := range c.pal.chans {
			if ch.ParentID == g.ID && ch.ID != c.ch {
				n++
			}
		}
		if n > 0 {
			groups = append(groups, item{label: cmpStr(g.Name, path.Base(g.ID)), desc: strconv.Itoa(n) + " 个频道", level: "group:" + g.ID})
		}
	}
	if loose := c.chanItems(""); len(loose) > 0 {
		groups = append(groups, item{label: "其他", desc: strconv.Itoa(len(loose)) + " 个频道", level: "group:"})
	}
	if len(groups) <= 1 {
		// One group: its channels at once.
		return filter(append(out, c.chanItems("*")...), q)
	}
	out = append(out, groups...)
	if strings.TrimSpace(q) == "" {
		return out
	}
	return filter(append(out, c.chanItems("*")...), q)
}

// chanItems are the channels of group g ("" those in none, "*" all) to go to, newest first.
func (c *chat) chanItems(g string) []item {
	known := map[string]bool{}
	for _, f := range c.pal.groups {
		known[f.ID] = true
	}
	var out []item
	for _, ch := range c.pal.chans {
		if ch.ID == c.ch {
			continue
		}
		switch {
		case g == "*":
		case g == "" && !known[ch.ParentID]:
		case g != "" && ch.ParentID == g:
		default:
			continue
		}
		id := ch.ID
		out = append(out, item{label: cmpStr(ch.Name, id[:min(8, len(id))]), desc: chanDesc(ch), run: func() { c.open(id) }})
	}
	return out
}

// choices are a command's: the agents to stop or to set, a model or an effort of one, whom to
// invite, the members, the records.
func (c *chat) choices(lv string) []item {
	cmd, sid, _ := strings.Cut(lv, "@")
	var its []item
	agentItems := func(only func(api.SessionState) bool, then func(id, nick string) item) {
		for _, a := range c.agents() {
			st := c.states[a.Session]
			if only != nil && !only(st) {
				continue
			}
			its = append(its, then(a.Session, cmpStr(a.Shown, a.Nick, string(a.Agent))))
		}
	}
	switch cmd {
	case "stop":
		agentItems(func(st api.SessionState) bool { return busy(st.Status) || st.Status == api.StatusWaiting }, func(id, nick string) item {
			return item{label: nick, desc: c.modelTag(c.agentUID(id)), run: func() { c.stop(id) }}
		})
		if len(its) > 1 {
			ids := make([]string, 0, len(its))
			for _, a := range c.agents() {
				ids = append(ids, a.Session)
			}
			its = append(its, item{label: "全部", run: func() {
				for _, id := range ids {
					c.stop(id)
				}
			}})
		}
		if len(its) == 0 {
			its = append(its, item{label: "没有在干活的 agent", run: func() {}})
		}
	case "model", "effort":
		if sid == "" {
			agentItems(nil, func(id, nick string) item {
				return item{label: nick, desc: c.modelTag(c.agentUID(id)), level: cmd + "@" + id}
			})
			break
		}
		st := c.states[sid]
		if cmd == "model" {
			for _, m := range st.Models {
				v, desc := m.Value, m.Description
				if m.Value == st.Pick || (st.Pick == "" && m.Default) {
					desc = "● " + desc
				}
				its = append(its, item{label: cmpStr(m.Name, m.Value), desc: desc, run: func() { c.setting(sid, "model", v) }})
			}
			break
		}
		efforts := st.Efforts
		for _, m := range st.Models {
			if (m.Value == st.Pick || m.Resolved == st.Model) && len(m.Efforts) > 0 {
				efforts = m.Efforts
			}
		}
		for _, e := range efforts {
			desc := ""
			if e == cmpStr(st.Effort, st.EffortNow) {
				desc = "●"
			}
			its = append(its, item{label: e, desc: desc, run: func() { c.setting(sid, "effort", e) }})
		}
	case "members":
		for _, m := range c.members.Members {
			if m.Session == "" {
				continue
			}
			nick := cmpStr(m.Shown, m.Nick, string(m.Agent))
			st := c.states[m.Session]
			its = append(its, item{label: nick, desc: strings.TrimSpace(statusWord(st.Status) + "   " + c.modelTag(c.agentUID(m.Session))), level: "member@" + m.Session})
		}
		for _, m := range c.members.Members {
			if m.Session == "" && !ident.IsAgent(m.Member) && !strings.HasSuffix(m.Member, "/*") {
				name := cmpStr(m.Name, m.Member)
				its = append(its, item{label: name, desc: "成员", run: func() { c.ed.Insert("@" + name + " ") }})
			}
		}
		for _, v := range c.viewers {
			if v.Member != c.members.Me {
				its = append(its, item{label: cmpStr(v.Name, v.Member), desc: "正在看", run: func() {}})
			}
		}
	case "member":
		// What the page's menu of a member has: call it, compact, model, effort, stop, its record,
		// take it out.
		var mem api.ChannelMember
		for _, m := range c.members.Members {
			if m.Session == sid {
				mem = m
			}
		}
		nick := cmpStr(mem.Shown, mem.Nick, string(mem.Agent))
		st := c.states[sid]
		its = append(its, item{label: "@ " + nick, desc: "提及", run: func() { c.ed.Insert(atWords(nick) + " ") }})
		if busy(st.Status) || st.Status == api.StatusWaiting {
			its = append(its, item{label: "停止", run: func() { c.stop(sid) }})
		}
		its = append(its, item{label: "压缩", desc: "/compact", run: func() { c.compact(sid) }})
		if len(st.Models) > 0 {
			its = append(its, item{label: "模型", desc: modelName(st, cmpStr(st.Model, mem.Model, st.Pick)), level: "model@" + sid})
		}
		its = append(its, item{label: "思考强度", desc: cmpStr(st.EffortNow, st.Effort, mem.Effort), level: "effort@" + sid})
		its = append(its, item{label: "记录", run: func() { c.record(sid, nick) }})
		if sid != c.ch {
			its = append(its, item{label: "移出", level: "remove@" + sid})
		}
	case "remove":
		member := c.agentUID(sid)
		its = append(its, item{label: "确认移出", desc: "它的会话还在", run: func() { c.removeMember(member, false) }})
		its = append(its, item{label: "移出并归档", run: func() { c.removeMember(member, true) }})
	case "record":
		agentItems(nil, func(id, nick string) item {
			return item{label: nick, desc: c.modelTag(c.agentUID(id)), run: func() { c.record(id, nick) }}
		})
	case "invite":
		its = c.pal.lists["invite"]
	}
	return its
}

// statusWord is an agent's status in words.
func statusWord(st api.Status) string {
	switch {
	case st == api.StatusWaiting:
		return "等你确认"
	case st == api.StatusStarting:
		return "启动中"
	case st == api.StatusCompacting:
		return "压缩中"
	case busy(st):
		return "正在工作"
	case st == api.StatusError:
		return "出错"
	}
	return "空闲"
}

// ---- @: the names to mention pop up as one is typed ----

// mention is the @word the cursor is at the end of: where its @ is and what follows it.
func (c *chat) mention() (at int, q string, ok bool) {
	rs := []rune(c.ed.Text())
	pos := c.ed.Cursor()
	i := pos - 1
	for i >= 0 && rs[i] != '@' && !unicode.IsSpace(rs[i]) {
		i--
	}
	if i < 0 || rs[i] != '@' || (i > 0 && !unicode.IsSpace(rs[i-1])) {
		return 0, "", false
	}
	return i, string(rs[i+1 : pos]), true
}

// mentionOpen: the names for an @ pop up (not after Esc, till the input changes).
func (c *chat) mentionOpen() bool {
	if c.ch == "" || c.palOpen() || c.ed.Text() == c.mentionOff {
		return false
	}
	_, _, ok := c.mention()
	return ok
}

// popOpen: the palette or the names for @ are up; popItems, their rows.
func (c *chat) popOpen() bool { return c.palOpen() || c.mentionOpen() }

func (c *chat) popItems() []item {
	if c.palOpen() {
		return c.items()
	}
	return c.mentionItems()
}

// mentionItems are the channel's agents and people for the @ being typed: Enter puts the name.
func (c *chat) mentionItems() []item {
	at, q, ok := c.mention()
	if !ok {
		return nil
	}
	seen := map[string]bool{}
	var its []item
	put := func(name, words, desc string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		its = append(its, item{label: name, desc: desc, run: func() {
			rs := []rune(c.ed.Text())
			ins := []rune(words + " ")
			out := append(append(append([]rune{}, rs[:at]...), ins...), rs[c.ed.Cursor():]...)
			c.ed.Set(string(out))
			c.ed.SetCursor(at + len(ins))
		}})
	}
	for _, m := range c.agents() {
		name := cmpStr(m.Shown, m.Nick, string(m.Agent))
		put(name, atWords(name), strings.TrimSpace(statusWord(c.states[m.Session].Status)+"   "+c.modelTag(c.agentUID(m.Session))))
	}
	for _, m := range c.members.Members {
		if m.Session == "" && !ident.IsAgent(m.Member) && !strings.HasSuffix(m.Member, "/*") && m.Member != c.members.Me {
			put(m.Name, "@"+m.Name, "成员")
		}
	}
	for _, v := range c.viewers {
		if v.Member != c.members.Me {
			put(v.Name, "@"+v.Name, "正在看")
		}
	}
	return filter(its, q)
}

// levelName is a level of the palette in words, for the line over its items.
func (c *chat) levelName(lv string) string {
	if lv == "server" {
		return "服务器"
	}
	if g, ok := strings.CutPrefix(lv, "group:"); ok {
		if g == "" {
			return "其他"
		}
		for _, f := range c.pal.groups {
			if f.ID == g {
				return cmpStr(f.Name, path.Base(g))
			}
		}
		return path.Base(g)
	}
	cmd, sid, _ := strings.Cut(lv, "@")
	name := map[string]string{"member": "成员", "remove": "移出"}[cmd]
	if name == "" {
		name = cmd
	}
	for _, cm := range palCommands {
		if cm.name == cmd {
			name = cm.desc
		}
	}
	if sid != "" && (len(c.agents()) > 1 || cmd == "member" || cmd == "remove") {
		for _, a := range c.agents() {
			if a.Session == sid {
				name += " › " + cmpStr(a.Shown, a.Nick, string(a.Agent))
			}
		}
	}
	return name
}

func chanDesc(ch satori.Channel) string {
	s := ch.Data
	var parts []string
	if len(s.Agents) > 1 {
		for _, a := range s.Agents {
			parts = append(parts, cmpStr(a.Nick, string(a.Agent)))
		}
	} else if len(s.Agents) == 1 {
		parts = append(parts, cmpStr(s.Agents[0].Nick, string(s.Agents[0].Agent)))
	}
	if s.Status != "" && s.Status != api.StatusIdle {
		parts = append(parts, string(s.Status))
	}
	if t := clock(s.UpdatedAt); t != "" {
		parts = append(parts, t)
	}
	return strings.Join(parts, " · ")
}

// filter is the items whose label (or words) have q in them, those that begin with it first.
func filter(its []item, q string) []item {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return its
	}
	var first, rest []item
	for _, it := range its {
		l := strings.ToLower(it.label)
		switch {
		case strings.HasPrefix(strings.TrimPrefix(l, "/"), q):
			first = append(first, it)
		case strings.Contains(l, q) || strings.Contains(strings.ToLower(it.desc), q):
			rest = append(rest, it)
		}
	}
	return append(first, rest...)
}

const palRows = 8

// paletteLines are the palette's rows, under the input: where it is (in a level), at most
// palRows items, the selected in view.
func (c *chat) paletteLines(w int) []tui.Line {
	c.palHead = 0
	if !c.popOpen() {
		return nil
	}
	var out []tui.Line
	if c.palOpen() && c.pal.level != "" {
		out = append(out, tui.Line{tui.S("  ‹ ", tui.Faint), tui.S(c.levelName(c.pal.level), tui.Bold), tui.S("   ⌫ 返回", tui.Faint)})
		c.palHead = 1
	}
	its := c.popItems()
	if len(its) == 0 {
		return append(out, tui.Line{tui.S("    —", tui.Faint)})
	}
	c.pal.sel = max(0, min(c.pal.sel, len(its)-1))
	if c.pal.sel < c.pal.top {
		c.pal.top = c.pal.sel
	}
	if c.pal.sel >= c.pal.top+palRows {
		c.pal.top = c.pal.sel - palRows + 1
	}
	c.pal.top = max(0, min(c.pal.top, len(its)-palRows))
	labelW := 0
	for _, it := range its {
		labelW = max(labelW, tui.Width(it.label)+2)
	}
	labelW = min(labelW, w/2)
	for i := c.pal.top; i < len(its) && i < c.pal.top+palRows; i++ {
		it := its[i]
		mark, st := "    ", tui.Style(0)
		if i == c.pal.sel {
			mark, st = "  › ", tui.Accent|tui.Bold
		}
		label := it.label
		if it.level != "" {
			label += " ›"
		}
		label = tui.Cut(label, labelW)
		pad := strings.Repeat(" ", labelW-tui.Width(label)+2)
		out = append(out, tui.Line{tui.S(mark, tui.Accent), tui.S(label, st), tui.S(pad, 0), tui.S(tui.Cut(it.desc, max(0, w-labelW-9)), tui.Faint)})
	}
	if n := len(its) - (c.pal.top + palRows); n > 0 {
		out = append(out, tui.Line{tui.S("    +"+strconv.Itoa(n), tui.Faint)})
	}
	return out
}

// loadChannels reads the channels to go to and their folders.
func (c *chat) loadChannels() {
	c.pal.at = time.Now()
	c.async(func() error {
		chs, groups, err := c.channels()
		if err == nil {
			c.later(func() { c.pal.chans, c.pal.groups = chs, groups })
		}
		return err
	}, c.fail)
}

// loadInvite reads whom /invite lists: the agents, the roles, the bots.
func (c *chat) loadInvite() {
	if c.pal.lists == nil {
		c.pal.lists = map[string][]item{}
	}
	c.async(func() error {
		var list []item
		var infos []api.AgentInfo
		if err := c.e.do("GET", "/v1/internal/agents", nil, &infos); err == nil {
			for _, a := range infos {
				if a.Missing {
					continue
				}
				kind := a.Agent
				list = append(list, item{label: string(kind), desc: a.Name, run: func() { c.invite(api.NewMember{Agent: kind}) }})
			}
		}
		var roles []api.Role
		if err := c.e.do("GET", "/v1/internal/roles", nil, &roles); err == nil {
			for _, r := range roles {
				name := r.Name
				list = append(list, item{label: name, desc: "角色 · " + string(r.Agent), run: func() { c.invite(api.NewMember{Role: name}) }})
			}
		}
		var apps api.Apps
		if err := c.e.do("GET", "/v1/internal/apps", nil, &apps); err == nil {
			for _, a := range apps.Apps {
				if a.Host || a.Web || a.Type == "computer" {
					continue
				}
				member := a.ID + "/*"
				list = append(list, item{label: a.Name, desc: "Bot", run: func() { c.addPeople(member) }})
			}
		}
		c.later(func() { c.pal.lists["invite"] = list })
		return nil
	}, c.fail)
}

// firstAgent is the session the channel's settings go to: its first agent's.
func (c *chat) firstAgent() string {
	as := c.agents()
	if len(as) > 0 {
		return as[0].Session
	}
	return ""
}

// runArg runs a command of the palette that lists nothing.
func (c *chat) runArg(cmd, _ string) {
	switch cmd {
	case "quit":
		c.quit = true
	case "new":
		var o chatOpts
		for _, a := range c.agents() {
			o.agents = append(o.agents, string(a.Agent))
		}
		c.note = "新建中"
		c.async(func() error {
			id, err := c.create(o)
			if err == nil {
				c.later(func() { c.note = ""; c.open(id) })
			}
			return err
		}, c.fail)
	default:
		c.note = "没有命令 /" + cmd
	}
}

// compact has agent session id compact its context: "@nick /compact" in the channel, the
// command its alone (docs/channels.md "叫起谁"), as the page does.
func (c *chat) compact(id string) {
	c.async(func() error {
		_, err := c.e.satori("message.create", map[string]any{"channel_id": c.ch, "content": `<at id="` + c.agentUID(id) + `"/> /compact`})
		return err
	}, c.fail)
}

// removeMember takes member out of the channel (DELETE …/members/<member>), archived with it.
func (c *chat) removeMember(member string, archive bool) {
	p := "/v1/internal/channels/" + url.PathEscape(c.ch) + "/members/" + url.PathEscape(member)
	if archive {
		p += "?archive=1"
	}
	c.async(func() error {
		return c.e.do("DELETE", p, nil, nil)
	}, func(err error) {
		c.fail(err)
		c.loadMembers()
	})
}

// setting sets the agent's model or effort (PUT …/model, …/effort).
func (c *chat) setting(session, what, v string) {
	if session == "" {
		c.note = "没有 agent"
		return
	}
	c.async(func() error {
		return c.e.do("PUT", "/v1/internal/sessions/"+url.PathEscape(session)+"/"+what, map[string]any{what: v}, nil)
	}, c.fail)
}

// invite brings an agent or a role into the channel (POST …/members).
func (c *chat) invite(m api.NewMember) {
	c.async(func() error {
		return c.e.do("POST", "/v1/internal/channels/"+url.PathEscape(c.ch)+"/members", m, nil)
	}, func(err error) {
		c.fail(err)
		c.loadMembers()
	})
}

// addPeople puts a bot among the channel's people (PUT …/people).
func (c *chat) addPeople(member string) {
	var people []string
	for _, m := range c.members.Members {
		if m.Session == "" && !ident.IsAgent(m.Member) {
			people = append(people, m.Member)
		}
	}
	people = append(people, member)
	c.async(func() error {
		return c.e.do("PUT", "/v1/internal/channels/"+url.PathEscape(c.ch)+"/people", api.People{People: people}, nil)
	}, func(err error) {
		c.fail(err)
		c.loadMembers()
	})
}

// record shows an agent's latest record (its own words, calls, results) as a faint note.
func (c *chat) record(session, nick string) {
	c.async(func() error {
		page, err := c.e.latest(session)
		if err != nil {
			return err
		}
		var lines []string
		for _, b := range page.Blocks {
			switch b.Kind {
			case api.BlockKindTool:
				lines = append(lines, "  "+stepLine(b))
			case api.BlockKindUser:
				lines = append(lines, "> "+oneLine(b.Text, 200))
			case api.BlockKindAssistant:
				lines = append(lines, oneLine(b.Text, 200))
			}
		}
		if len(lines) > 30 {
			lines = lines[len(lines)-30:]
		}
		c.later(func() {
			c.msgs = append(c.msgs, &cmsg{id: fmt.Sprintf("record:%d", time.Now().UnixNano()), kind: "event", at: time.Now().UnixMilli(),
				text: nick + " 的记录\n" + strings.Join(lines, "\n")})
		})
		return nil
	}, c.fail)
}
