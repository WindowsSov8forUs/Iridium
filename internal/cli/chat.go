package cli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/tui"
)

// ir cli at a terminal is the chat, experimental (docs/chat.md): a channel's conversation in the normal
// screen, as the page has it, through the same calls (Satori, /v1/internal), as the host.

const chatUsage = `usage: ir cli [-c <channel>] [--agent <agent>]... [--role <role>]... [--bot <app>[/<login>]]...
          [--model m] [--effort e] [--mode m] [--cwd dir] [--server s]
  ir cli                  experimental: a channel picked from the list
  ir cli -c <channel>     that channel (its id, the start of it, or its name)
  ir cli --agent claude   a new channel with that agent; --agent, --role, --bot again for more;
                          --cwd /@ir/<computer>@<node>/<path> its folder (else this one, at
                          the host)
  ir cli --server <name>  an Iridium this terminal is logged in to (ir login <address>; its name
                          or address; local: this computer's own)
  One message, its reply printed: ir api message.create channel_id=<id> _data.text=… --wait
  (a new channel: ir api channel.create _data.agent=claude _data.cwd=/@ir/host@<node>/<path>
  _data.text=… --wait)
`

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// chatOpts are the chat's flags.
type chatOpts struct {
	channel                  string
	agents, roles, bots      multi
	model, effort, mode, cwd string
	server                   string
}

func parseChat(args []string, stderr io.Writer) (chatOpts, error) {
	var o chatOpts
	fs := flag.NewFlagSet("ir cli", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.channel, "c", "", "")
	fs.Var(&o.agents, "agent", "")
	fs.Var(&o.roles, "role", "")
	fs.Var(&o.bots, "bot", "")
	fs.StringVar(&o.model, "model", "", "")
	fs.StringVar(&o.effort, "effort", "", "")
	fs.StringVar(&o.mode, "mode", "", "")
	fs.StringVar(&o.cwd, "cwd", "", "")
	fs.StringVar(&o.server, "server", "", "")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("%q is not a flag of the chat", fs.Arg(0))
	}
	if o.channel != "" && (len(o.agents) > 0 || len(o.roles) > 0) {
		return o, errors.New("-c or --agent/--role, not both")
	}
	return o, nil
}

// chatCmd is ir cli at a terminal.
func chatCmd(args []string, in, out *os.File, stderr io.Writer) int {
	o, err := parseChat(args, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "ir: %v\n%s", err, chatUsage)
		return 2
	}
	e := newEnv(out, stderr)
	e.person = true
	sock := e.hc
	var servers []chatServer
	if err := chatEnv(o.server, e); err != nil {
		var many *errServers
		if !errors.As(err, &many) {
			fmt.Fprintf(stderr, "ir: %v\n", err)
			return 1
		}
		servers = many.List // picked in the chat, first
	} else if _, err := e.login(); err != nil {
		fmt.Fprintf(stderr, "ir: %v\n", err)
		return 1
	} else if err := e.loadNode(); err != nil {
		fmt.Fprintf(stderr, "ir: %v\n", err)
		return 1
	}
	undo := tui.Prepare(out)
	defer undo()
	restore, err := tui.MakeRaw(in, out)
	if err != nil {
		fmt.Fprintf(stderr, "ir: %v\n", err)
		return 1
	}
	w, h := tui.Size(out)
	c := newChat(e, in, out, w, h)
	c.servers, c.sockHC = servers, sock
	if all := chatServers(e); len(servers) == 0 && len(all) > 1 {
		c.servers = all // to change to (/ › 服务器)
		c.server = cmpStr(o.server, all[0].Name)
		if e.server != "" {
			for _, s := range all {
				if s.URL == e.server {
					c.server = s.Name
				}
			}
		}
	}
	resize := make(chan struct{}, 1)
	stop := tui.WatchSize(out, resize)
	c.resize, c.sizeOf = resize, func() (int, int) { return tui.Size(out) }
	c.suspend = func() bool {
		io.WriteString(out, c.leaveTerm())
		restore()
		ok := tui.Suspend()
		if r2, err := tui.MakeRaw(in, out); err == nil {
			restore = r2
		}
		io.WriteString(out, c.enterTerm())
		return ok
	}
	code := c.run(o)
	stop()
	restore()
	return code
}

// newChat is a chat drawn on out (w×h cells), its keys read from in.
func newChat(e *env, in io.Reader, out io.Writer, w, h int) *chat {
	c := &chat{e: e, in: in, out: out, do: make(chan func(), 64), sel: -1, states: map[string]api.SessionState{}, mouse: true}
	c.scr.W, c.scr.H = w, h
	return c
}

func (c *chat) enterTerm() string {
	s := tui.Begin
	if c.mouse {
		s += mouseOn
	}
	return s
}

func (c *chat) leaveTerm() string { return mouseOff + tui.End }

const (
	mouseOn  = "\x1b[?1000h\x1b[?1006h"
	mouseOff = "\x1b[?1000l\x1b[?1006l"
)

// run is the chat till it ends: its exit code.
func (c *chat) run(o chatOpts) int {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.ctx = ctx
	io.WriteString(c.out, c.enterTerm()+"\x1b[6n")
	bytes := make(chan []byte, 16)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := c.in.Read(buf)
			if n > 0 {
				bytes <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				close(bytes)
				return
			}
		}
	}()
	// Where the cursor is: the first row is drawn there (a terminal that does not say: the bottom).
	var early []tui.Key
	for wait := time.After(300 * time.Millisecond); !c.scr.Placed(); {
		select {
		case b, ok := <-bytes:
			if !ok {
				return 1
			}
			for _, k := range c.dec.Feed(b) {
				if k.Kind == tui.KeyCursor {
					c.scr.SetTop(k.Row)
				} else {
					early = append(early, k)
				}
			}
		case <-wait:
			c.scr.SetTop(c.scr.H)
		}
	}
	if c.server == "" && len(c.servers) > 1 {
		c.pal.level = "server"
		c.ed.Set("/")
		c.pal.last = "/"
	} else {
		c.listen()
		c.start(o)
	}
	for _, k := range early {
		c.key(k)
	}
	c.draw()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	var esc <-chan time.Time
	for !c.quit {
		select {
		case b, ok := <-bytes:
			if !ok {
				c.quit = true
				break
			}
			for _, k := range c.dec.Feed(b) {
				c.key(k)
			}
			esc = nil
			if c.dec.Pending() {
				esc = time.After(40 * time.Millisecond)
			}
		case <-esc:
			for _, k := range c.dec.Flush() {
				c.key(k)
			}
		case f := <-c.do:
			f()
		case <-c.resize:
			c.scr.W, c.scr.H = c.sizeOf()
			c.redraw = true
		case <-tick.C:
			c.frame++
			if !c.busy() {
				continue
			}
		}
		c.draw()
	}
	c.leave()
	return c.code
}

// later runs f on the chat's loop (from another goroutine).
func (c *chat) later(f func()) {
	select {
	case c.do <- f:
	case <-c.ctx.Done():
	}
}

// async runs f away from the loop, then done with its error on it.
func (c *chat) async(f func() error, done func(error)) {
	go func() {
		err := f()
		c.later(func() { done(err) })
	}()
}

// fail says err under the input till the next key.
func (c *chat) fail(err error) {
	if err != nil {
		c.note = err.Error()
	}
}

// leave draws the conversation without the input and gives the terminal back.
func (c *chat) leave() {
	c.leaving = true
	c.draw()
	io.WriteString(c.out, c.scr.Leave()+c.leaveTerm())
}

// ---- the server ----

// start opens the channel o names (made new with --agent, --role, --bot), else lists the channels.
func (c *chat) start(o chatOpts) {
	switch {
	case o.channel != "":
		id, err := c.findChannel(o.channel)
		if err != nil {
			c.fail(err)
			c.openPalette("")
			return
		}
		c.open(id)
	case len(o.agents) > 0 || len(o.roles) > 0 || len(o.bots) > 0:
		c.note = "新建中"
		c.async(func() error {
			id, err := c.create(o)
			if err == nil {
				c.later(func() { c.open(id) })
			}
			return err
		}, func(err error) {
			c.note = ""
			c.fail(err)
		})
	default:
		c.openPalette("")
	}
}

// channels are the channels to pick from (newest first) and the
// folders they are in.
func (c *chat) channels() (chans, groups []satori.Channel, err error) {
	next := ""
	for range 20 {
		body := map[string]any{}
		if next != "" {
			body["next"] = next
		}
		raw, err := c.e.satori("channel.list", body)
		if err != nil {
			return nil, nil, err
		}
		var l satori.List[satori.Channel]
		if err := json.Unmarshal(raw, &l); err != nil {
			return nil, nil, err
		}
		for _, ch := range l.Data {
			switch {
			case ch.Type == satori.ChannelCategory:
				groups = append(groups, ch)
			case ch.Type == satori.ChannelText && ch.Data != nil && !ch.Data.Subagent:
				chans = append(chans, ch)
			}
		}
		if next = l.Next; next == "" {
			break
		}
	}
	slices.SortStableFunc(chans, func(a, b satori.Channel) int {
		return int(b.Data.UpdatedAt/1000 - a.Data.UpdatedAt/1000)
	})
	// Folders by their newest channel.
	newest := map[string]int{}
	for i, ch := range chans {
		if _, ok := newest[ch.ParentID]; !ok {
			newest[ch.ParentID] = i
		}
	}
	slices.SortStableFunc(groups, func(a, b satori.Channel) int {
		ia, oka := newest[a.ID]
		ib, okb := newest[b.ID]
		switch {
		case oka && okb:
			return ia - ib
		case oka:
			return -1
		case okb:
			return 1
		}
		return 0
	})
	return chans, groups, nil
}

// findChannel is the id of the channel arg names: an id or its start (the server takes it), or a
// name.
func (c *chat) findChannel(arg string) (string, error) {
	var st api.SessionState
	if err := c.e.do("GET", "/v1/internal/sessions/"+url.PathEscape(arg), nil, &st); err == nil {
		return st.ID, nil
	}
	chs, _, err := c.channels()
	if err != nil {
		return "", err
	}
	var hit []string
	for _, ch := range chs {
		if strings.EqualFold(ch.Name, arg) || strings.EqualFold(ch.Data.Name, arg) {
			hit = append(hit, ch.ID)
		}
	}
	switch len(hit) {
	case 0:
		return "", fmt.Errorf("没有频道 %s", arg)
	case 1:
		return hit[0], nil
	}
	return "", fmt.Errorf("%d 个频道叫 %s", len(hit), arg)
}

// create makes the channel o asks for: its first agent or role the channel's own, the rest
// invited with it, the bots among its people (channel.create _data.members, as the page's 新建).
func (c *chat) create(o chatOpts) (string, error) {
	cwd := o.cwd
	if cwd == "" {
		// This folder, at the host of the Iridium it is logged in to (<computer>@<node>:<path>).
		var apps api.Apps
		if err := c.e.do("GET", "/v1/internal/apps", nil, &apps); err != nil {
			return "", err
		}
		here, _ := os.Getwd()
		cwd = place.Join(place.At("", apps.OwnName), here)
	}
	var lineup []api.NewMember
	for _, a := range o.agents {
		lineup = append(lineup, api.NewMember{Agent: api.Agent(a), Model: o.model, Effort: o.effort, Mode: o.mode})
	}
	for _, r := range o.roles {
		lineup = append(lineup, api.NewMember{Role: r, Effort: o.effort, Mode: o.mode})
	}
	data := map[string]any{"cwd": cwd}
	setup := map[string]any{}
	if len(lineup) > 0 {
		first := lineup[0]
		data["agent"], data["model"], data["effort"], data["mode"], data["role"] = first.Agent, first.Model, first.Effort, first.Mode, first.Role
		if len(lineup) > 1 {
			setup["agents"] = lineup[1:]
		}
	}
	if len(o.bots) > 0 {
		people := []string{ident.People(c.e.node)}
		for _, b := range o.bots {
			id, err := c.botMember(b)
			if err != nil {
				return "", err
			}
			people = append(people, id)
		}
		setup["people"] = people
	}
	if len(setup) > 0 {
		data["members"] = setup
	}
	raw, err := c.e.satori("channel.create", map[string]any{"_data": data})
	if err != nil {
		return "", err
	}
	var ch satori.Channel
	if err := json.Unmarshal(raw, &ch); err != nil || ch.ID == "" {
		return "", fmt.Errorf("channel.create: %s", strings.TrimSpace(string(raw)))
	}
	return ch.ID, nil
}

// botMember is a bot as a member of a channel's people: an app (by its id or name), all of its
// logins ("<node>/<app>/*"), or one login of it ("<node>/<app>/<login>").
func (c *chat) botMember(arg string) (string, error) {
	app, login, ok := strings.Cut(arg, "/")
	if !ok {
		login = "*"
	}
	var apps api.Apps
	if err := c.e.do("GET", "/v1/internal/apps", nil, &apps); err != nil {
		return "", err
	}
	for _, a := range apps.Apps {
		if a.ID == app || strings.EqualFold(a.Name, app) {
			if a.Type == "iridium" { // another Iridium: its people "<node>/<login>"
				return a.ID + "/" + login, nil
			}
			return ident.BotOf(c.e.node, a.ID, login), nil // a bot's: "<node>/<app>/<login>"
		}
	}
	return "", fmt.Errorf("没有应用 %s", app)
}

// open makes channel id the one shown: its members, its latest messages, its agents' states
// carried (WATCH).
func (c *chat) open(id string) {
	if c.ch != "" {
		c.past = append(c.past, c.rows(false)...)
	}
	if c.ch != id {
		c.viewers = nil
		c.members = api.ChannelMembers{}
	}
	c.ch, c.msgs, c.sel, c.menu, c.quote = id, nil, -1, nil, nil
	c.loading = true
	c.async(func() error {
		var st api.SessionState
		if err := c.e.do("GET", "/v1/internal/sessions/"+url.PathEscape(id), nil, &st); err != nil {
			return err
		}
		ms, err := c.latestMessages(id)
		if err != nil {
			return err
		}
		c.later(func() {
			if c.ch != id {
				return
			}
			c.name = channelName(st.Session)
			for _, m := range ms {
				c.upsert(m)
			}
			c.loading = false
		})
		return nil
	}, c.fail)
	c.loadMembers()
}

func channelName(s api.Session) string {
	return cmpStr(s.Name, s.Title, path.Base(s.Cwd), s.ID[:min(8, len(s.ID))])
}

// latestMessages are the channel's last messages, in order.
func (c *chat) latestMessages(id string) ([]*cmsg, error) {
	raw, err := c.e.satori("message.list", map[string]any{"channel_id": id, "limit": 40})
	if err != nil {
		return nil, err
	}
	var l satori.BidiList[satori.Message]
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, err
	}
	var out []*cmsg
	for _, m := range l.Data {
		out = append(out, message(m, ""))
	}
	sortMsgs(out)
	return out, nil
}

// loadMembers reads the channel's members, and has its agents' states carried.
func (c *chat) loadMembers() {
	id := c.ch
	c.async(func() error {
		var ms api.ChannelMembers
		if err := c.e.do("GET", "/v1/internal/channels/"+url.PathEscape(id)+"/members", nil, &ms); err != nil {
			return err
		}
		c.later(func() {
			if c.ch == id {
				c.members = ms
				c.watch()
			}
		})
		return nil
	}, c.fail)
}

// agents are the channel's agents' sessions.
func (c *chat) agents() []api.ChannelMember {
	var out []api.ChannelMember
	for _, m := range c.members.Members {
		if m.Session != "" {
			out = append(out, m)
		}
	}
	return out
}

// watch says which states the event stream carries: the agents' sessions, the members' count.
func (c *chat) watch() {
	keys := []string{"channels", "viewers:" + c.ch}
	// WATCH does not repeat states shared by both channels. Keep exactly the
	// subscribed sessions, including slots for those still awaiting a state.
	states := make(map[string]api.SessionState)
	for _, a := range c.agents() {
		if len(keys) == api.MaxWatch {
			break
		}
		keys = append(keys, "session:"+a.Session)
		states[a.Session] = c.states[a.Session]
	}
	c.keys, c.states = keys, states
	if c.ws != nil {
		ws := c.ws
		go func() { _ = sendSignal(c.ctx, ws, satori.OpWatch, satori.Watch{Keys: keys}) }()
	}
}

func sendSignal(ctx context.Context, ws *websocket.Conn, op int, body any) error {
	b, err := json.Marshal(map[string]any{"op": op, "body": body})
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return ws.Write(wctx, websocket.MessageText, b)
}

// events is the event stream, connected again when it drops (from the last event seen).
// listen (again) to the event stream of the Iridium e points at.
func (c *chat) listen() {
	if c.stopEvents != nil {
		c.stopEvents()
	}
	ctx, cancel := context.WithCancel(c.ctx)
	c.stopEvents, c.ws = cancel, nil
	go c.events(ctx, *c.e.hc)
}

// maxWait is the longest the event stream waits to connect again: on this computer's socket a
// moment (a busy daemon answers soon), elsewhere longer.
func (c *chat) maxWait() time.Duration {
	if c.e.server == "" {
		return 2 * time.Second
	}
	return 30 * time.Second
}

// catchUp reads the open channel's latest messages again: the event stream (re)connected, and
// what was said meanwhile came by no event.
func (c *chat) catchUp() {
	id := c.ch
	if id == "" {
		return
	}
	c.async(func() error {
		ms, err := c.latestMessages(id)
		if err != nil {
			return err
		}
		c.later(func() {
			if c.ch != id {
				return
			}
			for _, m := range ms {
				c.upsert(m)
			}
		})
		return nil
	}, func(error) {})
}

// pickServer points the chat at Iridium s: its login read, then its channels.
func (c *chat) pickServer(s chatServer) {
	ne := *c.e
	ne.as, ne.server, ne.node = nil, "", ""
	c.note = "连接中 " + s.Name
	c.async(func() error {
		if s.Local() {
			ne.hc = c.sockHC
		} else if err := ne.useServer(s); err != nil {
			return err
		}
		if _, err := ne.login(); err != nil {
			return err
		}
		if err := ne.loadNode(); err != nil {
			return err
		}
		c.later(func() {
			c.e, c.server, c.note = &ne, s.Name, ""
			if c.ch != "" {
				c.past = append(c.past, c.rows(false)...)
			}
			c.ch, c.name, c.msgs, c.members, c.sel, c.menu, c.quote = "", "", nil, api.ChannelMembers{}, -1, nil, nil
			c.states = map[string]api.SessionState{}
			c.keys, c.viewers = nil, nil
			c.pal.chans, c.pal.groups, c.pal.at = nil, nil, time.Time{}
			c.listen()
			c.openPalette("")
			c.loadChannels()
		})
		return nil
	}, func(err error) {
		if err != nil {
			c.note = ""
			c.fail(err)
		}
	})
}

func (c *chat) events(ctx context.Context, hc http.Client) {
	var sn int64
	for wait := time.Second; ctx.Err() == nil; {
		// On this computer's socket, as the login ir login made here (locallogin.go).
		hdr := http.Header{}
		if l, ok := keptLocal(c.e.sock); ok && c.e.server == "" {
			hdr.Set(headerLocalLogin, l.Token)
		}
		ws, _, err := websocket.Dial(ctx, "ws://ir/v1/events", &websocket.DialOptions{HTTPClient: &hc, HTTPHeader: hdr})
		if err != nil {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return
			}
			wait = min(wait*2, c.maxWait())
			continue
		}
		ws.SetReadLimit(16 << 20)
		var keys []string
		got := make(chan struct{})
		c.later(func() { c.ws, keys = ws, c.keys; close(got) })
		select {
		case <-got:
		case <-ctx.Done():
			ws.CloseNow()
			return
		}
		if sendSignal(ctx, ws, satori.OpIdentify, satori.Identify{SN: sn, Live: true, Watch: keys}) == nil {
			wait = time.Second
			// What was said while it was not connected (before its first connection too, the
			// channel read by then): read again.
			c.later(c.catchUp)
			pctx, pcancel := context.WithCancel(ctx)
			go func() {
				for t := time.NewTicker(10 * time.Second); ; {
					select {
					case <-t.C:
						_ = sendSignal(pctx, ws, satori.OpPing, struct{}{})
					case <-pctx.Done():
						t.Stop()
						return
					}
				}
			}()
			for {
				_, b, err := ws.Read(ctx)
				if err != nil {
					break
				}
				var sig satori.Signal
				if json.Unmarshal(b, &sig) != nil {
					continue
				}
				switch sig.Op {
				case satori.OpEvent:
					var ev satori.Event
					if json.Unmarshal(sig.Body, &ev) == nil {
						sn = max(sn, ev.SN)
						c.later(func() { c.event(ev) })
					}
				case satori.OpState:
					var st satori.State
					if json.Unmarshal(sig.Body, &st) == nil && st.Type == "state" {
						var se struct {
							Key   string          `json:"key"`
							Value json.RawMessage `json:"value"`
						}
						if json.Unmarshal(st.Data, &se) == nil {
							c.later(func() { c.state(se.Key, se.Value) })
						}
					}
				}
			}
			pcancel()
		}
		ws.CloseNow()
		c.later(func() {
			if c.ws == ws {
				c.ws = nil
			}
		})
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
	}
}

// event is an event of the stream: the channel's messages as they come and change.
func (c *chat) event(ev satori.Event) {
	if ev.Channel == nil || ev.Channel.ID != c.ch {
		return
	}
	switch ev.Type {
	case "message-created", "message-updated":
		if ev.Message == nil {
			return
		}
		kind := ""
		if ev.XData != nil {
			kind = ev.XData.Kind
		}
		c.upsert(message(*ev.Message, kind))
	case "message-deleted":
		if ev.Message != nil {
			c.remove(ev.Message.ID)
		}
	case "channel-updated":
		if ev.Channel.Data != nil {
			c.name = channelName(*ev.Channel.Data)
		}
	case "guild-member-added", "guild-member-removed":
		c.loadMembers()
	}
}

// state is a carried state: an agent's session (its status, model, asks), the members' count.
func (c *chat) state(key string, v json.RawMessage) {
	switch {
	case key == "channels":
		c.loadMembers()
	case key == "viewers:"+c.ch:
		var vs []api.Viewer
		if json.Unmarshal(v, &vs) == nil {
			c.viewers = vs
		}
	case strings.HasPrefix(key, "session:"):
		id := strings.TrimPrefix(key, "session:")
		var st api.SessionState
		if _, watching := c.states[id]; watching && json.Unmarshal(v, &st) == nil {
			c.states[id] = st
		}
	}
}

// upsert puts m in the conversation: a new one at its place, one there already changed.
func (c *chat) upsert(m *cmsg) {
	for i, o := range c.msgs {
		same := o.id == m.id || (m.card != "" && o.card == m.card)
		if !same {
			continue
		}
		m.open, m.steps, m.rev = o.open, o.steps, o.rev+1
		if m.seq == 0 && o.seq > 0 {
			m.id, m.seq = o.id, o.seq
		}
		c.msgs[i] = m
		return
	}
	c.msgs = append(c.msgs, m)
	sortMsgs(c.msgs)
}

func (c *chat) remove(id string) {
	c.msgs = slices.DeleteFunc(c.msgs, func(m *cmsg) bool { return m.id == id })
	c.sel = -1
	c.menu = nil
}

// busy: an agent of the channel is at work (the spinner turns).
func (c *chat) busy() bool {
	for _, st := range c.states {
		if busy(st.Status) {
			return true
		}
	}
	for _, m := range c.msgs {
		if m.writing || (m.work != nil && m.work.running) {
			return true
		}
	}
	return false
}

// send says text in the channel (a quote first, if one is set).
func (c *chat) send(text string) {
	if c.ch == "" || strings.TrimSpace(text) == "" {
		return
	}
	content := satori.Escape(text)
	if c.quote != nil && c.quote.seq > 0 {
		content = fmt.Sprintf(`<quote id="%d"/>`, c.quote.seq) + content
	}
	c.quote = nil
	body := map[string]any{"channel_id": c.ch, "content": content, "_data": map[string]any{"id": uuid()}}
	c.async(func() error {
		_, err := c.e.satori("message.create", body)
		return err
	}, c.fail)
}

// stop ends the turn of agent session id (/ › 停止).
func (c *chat) stop(id string) {
	c.async(func() error {
		return c.e.do("POST", "/v1/internal/sessions/"+url.PathEscape(id)+"/interrupt", map[string]any{}, nil)
	}, c.fail)
}

func uuid() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
