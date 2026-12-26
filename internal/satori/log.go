package satori

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/activity"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// The channels' log (package channel, docs/channels.md) as Satori's messages: message.list and
// message.get read it, a message's id its number in the channel; the events are of what is
// added to it. An agent's record (thinking, tool calls) is not here: internal/block.list.

// agentOf is the agent of session as a user: its id the member it is ("<node>/agent:<session>"), its
// name the one it chose ("" none yet; never its model's or its kind's: docs/channels.md "称呼"),
// no nick (its name in a channel is its member's: memberOf), what it runs as now in _data.runs.
func (s *Service) agentOf(session string) *User {
	u := User{ID: ident.AgentOf(s.node(), session), IsBot: true}
	st, err := s.b.Session(session)
	if err != nil {
		return &u
	}
	if k, ok := s.b.(interface {
		KnownModels(api.Agent, string) []api.Model
	}); ok && len(st.Models) == 0 {
		n := *st
		n.Models = k.KnownModels(st.Agent, st.Computer)
		st = &n
	}
	u.Name = s.log.Name(session)
	u.XData = &UserData{Runs: SessionName(*st), Agent: string(st.Agent), Node: st.Node}
	// Its face, where it was given one (the backend's to say).
	if a, ok := s.b.(interface{ AgentAvatar(session string) string }); ok {
		u.Avatar = a.AgentAvatar(session)
	}
	return &u
}

// SessionName is the name session st's agent goes by (AgentName): an agent whose models say whose
// they are (agents.Info.ModelNamed: agy) by its model and effort alone, while it has a model.
func SessionName(st api.SessionState) string {
	info, _ := agents.Get(st.Agent)
	harness := cmp.Or(info.Name, string(st.Agent))
	if info.ModelNamed && st.Model != "" {
		harness = ""
	}
	// A model that is its harness's own (Claude Code running a Claude model, dsh a DeepSeek one): the
	// model alone, "Opus 5.5 High", not "Claude Opus 5.5 High" (kumo, 2026-12-03: room); another's
	// keeps the harness before it ("Claude deepseek-flash").
	if harness != "" && ownModel(info, st) {
		if name := strings.TrimPrefix(AgentName(harness, st), harness+" "); name != "" {
			return name
		}
	}
	return AgentName(harness, st)
}

// ownModel: the model st runs is its harness's own maker's, by its ID: Claude's by the kind's name;
// dsh's (agents.Info.OwnModels) after the provider it comes by, if any is said.
func ownModel(info agents.Info, st api.SessionState) bool {
	id := strings.ToLower(ModelID(st))
	return strings.HasPrefix(id, strings.ToLower(string(st.Agent))+"-") ||
		info.OwnModels != "" && strings.HasPrefix(id[strings.LastIndex(id, "/")+1:], info.OwnModels)
}

// ModelID is the model session st runs by its own id, as its harness names it (Claude's resolved
// id, pi's and dsh's provider/model, Codex's and agy's own); "" not known, or the harness's
// default. For agents, never a name made for people (kumo, 2026-11-24).
func ModelID(st api.SessionState) string {
	id := st.Model
	for _, m := range st.Models {
		if m.Value == st.Model && m.Resolved != "" {
			id = m.Resolved
		}
	}
	if strings.HasPrefix(strings.ToLower(id), "default") || !api.KnownModel(id) {
		return ""
	}
	return id
}

// AgentName is the name an agent goes by: its harness, the model it runs and the effort, as far
// as they are known ("Claude Opus 5.5 High"); harness "": the model and the effort.
func AgentName(harness string, st api.SessionState) string {
	var parts []string
	if harness != "" {
		parts = append(parts, harness)
	}
	model := st.Model
	for _, m := range st.Models {
		if (m.Value == st.Model || m.Resolved == st.Model) && m.Name != "" {
			model = m.Name
		}
	}
	if strings.HasPrefix(strings.ToLower(model), "default") || !api.KnownModel(model) {
		model = "" // the harness's own choice, or a placeholder (pi's "unknown/unknown"): not a model's name
	}
	if model != "" {
		// A harness's name is not said twice ("Claude Claude Opus").
		if harness != "" {
			model = strings.TrimSpace(strings.TrimPrefix(model, harness))
		}
		if model != "" {
			parts = append(parts, model)
		}
	}
	if e := cmp.Or(st.Effort, st.EffortNow); e != "" {
		parts = append(parts, strings.ToUpper(e[:1])+e[1:])
	}
	return strings.Join(parts, " ")
}

// authorOf is who wrote m, as a user. An agent's session since cleared, as the one it goes on
// as: its words are still that member's, its name and face, its card from them (kumo,
// 2026-11-17: they came as a bare agent once its session was cleared).
func (s *Service) authorOf(m channel.Message, agentsSeen map[string]*User) *User {
	if id, ok := s.sessionOf(m.Author); ok {
		if u := agentsSeen[id]; u != nil {
			return u
		}
		now := id
		if b, ok := s.b.(interface{ SessionNow(id string) string }); ok {
			now = b.SessionNow(id)
		}
		u := s.agentOf(now)
		if agentsSeen != nil {
			agentsSeen[id] = u
		}
		return u
	}
	// An event by no one (a timer, Iridium on its own): no user.
	if m.Author == "" || isEvent(m) && m.Author == api.SystemID {
		return nil
	}
	if m.D.Script != "" {
		return &User{ID: m.Author, Name: m.D.Script, IsBot: true}
	}
	u := &User{ID: m.Author, Name: m.Name}
	s.known(u)
	return u
}

// known makes u, a user as kept (its id, the name it had), who the Backend says it is now
// (Users): its name, face, whether a bot, whose.
func (s *Service) known(u *User) {
	b, ok := s.b.(Users)
	if !ok || u == nil || u.ID == "" {
		return
	}
	k, ok := b.UserOf(u.ID)
	if !ok {
		return
	}
	u.Name = cmp.Or(k.Name, u.Name)
	u.Avatar = cmp.Or(k.Avatar, u.Avatar)
	u.IsBot = u.IsBot || k.IsBot
	if k.XData != nil {
		u.XData = k.XData
	}
}

// memberOf is the author of m, an agent, as a member of m's channel: its name there
// (guild.member.nick, docs/channels.md "称呼"); nil for anyone else, or an agent with no name.
func (s *Service) memberOf(m channel.Message) *GuildMember {
	id, ok := s.sessionOf(m.Author)
	if !ok || s.log == nil {
		return nil
	}
	if b, ok := s.b.(interface{ SessionNow(id string) string }); ok {
		id = b.SessionNow(id)
	}
	ms, _ := s.log.Members(m.Channel)
	for _, x := range ms {
		if x.Session == id && x.Called() != "" {
			return &GuildMember{Nick: x.Called()}
		}
	}
	return nil
}

// EscapeWords is plain words as Satori's content: escaped, but an <at …/> written in them
// (outside code) an element, as a mention is written in either (docs/inputs.md "@").
func EscapeWords(text string) string { return escapeWords(text) }

// wordsContent is plain words (message.create's _data.text) as content: as escapeWords, but a
// line break between the words and an <at> kept as <br/>. Parse drops whitespace with a break at
// either end of text (merge), which would join a status tag standing on a line of its own to the
// words before it, and keep it in them (ExtractStatus).
func wordsContent(text string) string {
	parts := SplitAts(text)
	if len(parts) == 1 {
		return Escape(text)
	}
	const space = " \t\r\n"
	breaks := func(ws string) string {
		if n := strings.Count(ws, "\n"); n > 0 {
			return strings.Repeat("<br/>", n)
		}
		return ws
	}
	for i, p := range parts {
		if i%2 == 1 {
			parts[i] = String(Parse(p))
			continue
		}
		lead := len(p) - len(strings.TrimLeft(p, space))
		trail := max(len(strings.TrimRight(p, space)), lead)
		head, tail := p[:lead], p[trail:]
		if i > 0 {
			head = breaks(head)
		}
		if i < len(parts)-1 {
			tail = breaks(tail)
		}
		parts[i] = head + Escape(p[lead:trail]) + tail
	}
	return strings.Join(parts, "")
}

func escapeWords(text string) string {
	parts := SplitAts(text)
	for i, p := range parts {
		if i%2 == 0 {
			parts[i] = Escape(p)
		} else {
			parts[i] = String(Parse(p))
		}
	}
	return strings.Join(parts, "")
}

// logContent is m's words as content, without its files.
func (s *Service) logContent(m channel.Message) string {
	// Its words escaped; an <at> written in them (kept as it was sent: docs/inputs.md "@") an
	// element again.
	out := escapeWords(s.b.Mask(m.Text))
	if m.D.Choice > 0 {
		out = `<choice of="` + strconv.FormatInt(m.D.Choice, 10) + `"/>` + out
	} else if m.D.Quote > 0 {
		// The message it answers, as Satori has it.
		out = `<quote id="` + strconv.FormatInt(m.D.Quote, 10) + `"/>` + out
	}
	return out
}

// logFiles is m's files: those it was kept with, then those an agent's words link (ir:<id>),
// found as it is read, as a page of the agent's record has them (files.Service.AnnotateBlocks):
// what it sent with ir, what it said before it was taken in with them.
func (s *Service) logFiles(m channel.Message) []api.FileRef {
	if m.Kind != channel.KindSaid {
		return m.D.Files
	}
	out := m.D.Files
	for _, f := range s.b.LinkFiles(m.Text) {
		if !slices.ContainsFunc(out, func(g api.FileRef) bool { return g.Ref == f.Ref }) {
			out = append(slices.Clip(out), f)
		}
	}
	return out
}

// fileOwner is the session whose files m's attachments are served under: the channel, so every
// member who sees the channel (including group-scoped logins, guests and bots that do not see an
// agent's own session) can fetch or forward them.
func fileOwner(m channel.Message) string {
	return cmp.Or(m.Channel, m.D.Session)
}

func (s *Service) withVisualizations(m channel.Message) channel.Message {
	if m.Kind == channel.KindSaid && !m.D.Sent {
		if b, ok := s.b.(interface{ VisualizationText(string, string) string }); ok {
			m.Text = b.VisualizationText(m.D.Session, m.Text)
		}
	}
	return m
}

// logMessage is m as c reads it: its files as c's login may fetch them.
func (s *Service) logMessage(c Caller, m channel.Message, ch *Channel, guild *Guild, seen map[string]*User) Message {
	m = s.withVisualizations(s.log.WithDraft(m))
	out := Message{ID: strconv.FormatInt(m.Seq, 10), Content: s.forApp(c.App, m.Channel, s.logContent(m), eventOf(m)), Channel: ch, Guild: guild,
		User: s.authorOf(m, seen), Member: s.memberOf(m), CreatedAt: m.At, UpdatedAt: m.Edited, Data: logData(m)}
	out.Content += fileElements(c.App, c.Login, fileOwner(m), s.logFiles(m))
	// The files' paths only for the pages (a person's, the host's): an app gets the counts.
	out.Content += activityElement(s.placed(m), c.Only) + s.unthought(c, workElement(m.D.Work))
	if m.Kind == channel.KindAsk && m.D.Card != "" {
		if d, ok := out.Data.(LogData); ok {
			d.Ask = s.openAskData(m.D.Card, m.D.Escalated)
			out.Data = d
		}
	}
	return out
}

// placed is what m's agent did before saying it, its files written as at the machine the agent
// runs at ("<machine's name>:<path>"), where that is not Iridium's own.
func (s *Service) placed(m channel.Message) *activity.Activity {
	a := m.D.Activity
	if a == nil || len(a.Files) == 0 || m.D.Session == "" {
		return a
	}
	st, err := s.b.Session(m.D.Session)
	if err != nil || st.Computer == "" {
		return a
	}
	place := st.Computer
	if u, ok := s.b.User(st.Computer); ok && u.Name != "" {
		place = u.Name
	}
	at := a.At(place)
	return &at
}

// activityElement is what an agent did before it said a message, as an element after the
// words (docs/channels.md "活动"): counts as attributes; paths: the files changed too, each a
// child. "" for nothing done.
func activityElement(a *activity.Activity, paths bool) string {
	if a == nil || a.Empty() {
		return ""
	}
	var kv []string
	num := func(k string, n int64) {
		if n != 0 {
			kv = append(kv, k, strconv.FormatInt(n, 10))
		}
	}
	num("bash", int64(a.Bash))
	num("failed", int64(a.Failed))
	if top := a.Top(6); len(top) > 0 {
		kv = append(kv, "cmds", strings.Join(top, ", "))
	}
	num("read", int64(a.Read))
	num("search", int64(a.Search))
	num("fetch", int64(a.Fetch))
	num("agents", int64(a.Agents))
	num("other", int64(a.Other))
	add, del := a.Lines()
	num("files", int64(len(a.Files)))
	num("add", int64(add))
	num("del", int64(del))
	num("ms", a.Ms)
	var kids []Element
	if paths {
		for _, f := range a.Files {
			fk := []string{"path", f.Path}
			if f.Add != 0 {
				fk = append(fk, "add", strconv.Itoa(f.Add))
			}
			if f.Del != 0 {
				fk = append(fk, "del", strconv.Itoa(f.Del))
			}
			kids = append(kids, Tag(Adapter+":file", fk))
		}
	}
	return String([]Element{Tag(Adapter+":activity", kv, kids...)})
}

// LogData is a listed message's own (_data): Kind as the events have it (user, progress, reply,
// ask, error, event: something that happened, its user who did it); Input, the id of the input a person's message was sent as; Card, an ask's
// card. Where an agent's message is from (docs/channels.md "指向"): Session, the agent's
// session; Block, the block of its record the message is (what it said in a turn); From, To,
// the lines of its record that led to it (what it said with ir). block.list and block.outline
// of that session read them.
type LogData struct {
	Kind    string `json:"kind"`
	Input   string `json:"input,omitempty"`
	Session string `json:"session,omitempty"`
	Block   string `json:"block,omitempty"`
	From    *int64 `json:"from,omitempty"`
	To      int64  `json:"to,omitempty"`
	Card    string `json:"card,omitempty"`
	// Event: what an event tells of (channel.Event).
	Event *channel.Event `json:"event,omitempty"`
	// Quote: the number of the message it answers (its content's <quote id/>).
	Quote int64 `json:"quote,omitempty"`
	// Choice: the number of the message whose quick-action <button> was clicked (<choice of/>).
	Choice int64 `json:"choice,omitempty"`
	// Device: a person's, the device their browser sent it from (api.Device).
	Device string `json:"device,omitempty"`
	// Script: a script of the channel's IR said it (its user "script:<name>").
	Script string `json:"script,omitempty"`
	// Reactions: the emoji put on it, each with who put it on (docs/channels.md "表情").
	Reactions []ReactionSum `json:"reactions,omitempty"`
	// Writing: the agent is writing it now (channel.Data.Writing).
	Writing bool `json:"writing,omitempty"`
	// Ask: an ask's message while the ask is open: the ask itself (api.Ask, its words masked),
	// for a page to put in place of its composer till it is answered (docs/satori.md "边写边发与工作行"). None once
	// it is over: the message-updated that says so has none.
	Ask json.RawMessage `json:"ask,omitempty"`
	// Answer: an ask's message once a person answered it: who and what (channel.Answer).
	Answer *channel.Answer `json:"answer,omitempty"`
	// Asked: an ask's message, what it asked (channel.Asked), kept once it is over.
	Asked *channel.Asked `json:"asked,omitempty"`
	// Edited: when its sender last changed its words (ms; channel.Data.Edited): a page marks it.
	Edited int64 `json:"edited,omitempty"`
	// Far: an agent's words of another Iridium, carried here before 0.2.108 (channel.Data.Far).
	Far bool `json:"far,omitempty"`
	// Wait: turn-end wait/handoff status attached to this message (<at ... wait="..."/>).
	Wait *channel.WaitNote `json:"wait,omitempty"`
	// Buttons: quick-action buttons attached below this message (<button type="send|secret">).
	Buttons []channel.Button `json:"buttons,omitempty"`
}

func logData(m channel.Message) LogData {
	d := LogData{Writing: m.D.Writing, Far: m.D.Far, Kind: m.Kind, Session: m.D.Session, Block: m.D.Block, From: m.D.From, To: m.D.To, Card: m.D.Card, Event: m.D.Event, Quote: m.D.Quote, Choice: m.D.Choice, Device: m.D.Device, Script: m.D.Script, Answer: m.D.Answer, Asked: m.D.Asked, Edited: m.D.Edited, Wait: m.D.Wait, Buttons: m.D.Buttons}
	switch m.Kind {
	case channel.KindUser:
		if !strings.HasPrefix(m.Ref, "b:") {
			d.Input = m.Ref
		}
	case channel.KindEvent:
		d.Kind = channel.KindEvent
	case channel.KindSaid:
		d.Kind = "progress"
		if m.D.Final {
			d.Kind = "reply"
		}
		if m.D.Sent {
			d.Input = m.Ref // sent with ir: the input it was sent as
		}
	}
	return d
}

// eventOf is m's event, where m is one (what its words say of: forApp).
func eventOf(m channel.Message) *channel.Event {
	if !isEvent(m) {
		return nil
	}
	return m.D.Event
}

// isEvent: m is something that happened, not words (kind event).
func isEvent(m channel.Message) bool { return m.Kind == channel.KindEvent }

// logged is the message of channel ch that id names: its number, or what it is from (an
// input's id, an ask's card).
func (s *Service) logged(ch, id string) (channel.Message, bool) {
	if n, err := strconv.ParseInt(id, 10, 64); err == nil && n > 0 {
		return s.log.Get(ch, n)
	}
	return s.log.ByRef(ch, id)
}

// tell sends message m of the log as message-created (kind: user, progress, reply, error) to
// those who see its channel.
func (s *Service) tell(m channel.Message, kind, origin string) {
	m = s.withVisualizations(m)
	st, err := s.b.Session(m.Channel)
	if err != nil {
		return
	}
	// Its _data as message.list gives it (a person's input, an agent's session and block): a page
	// that hears it live tells it apart as one that reads it later does.
	msg := Message{ID: strconv.FormatInt(m.Seq, 10), Content: s.logContent(m), User: s.authorOf(m, nil), Member: s.memberOf(m), CreatedAt: m.At, Data: logData(m)}
	msg.Content += activityElement(m.D.Activity, false)
	s.emitOf(st.Session, fileOwner(m), Event{Type: "message-created", Message: &msg, User: msg.User}, s.logFiles(m), kind, origin)
}

// Whole tells m, what an agent said in its turn, whole: to the connections that take messages
// whole as made; to those that take them live (they have it since it began) as it is now.
func (s *Service) Whole(m channel.Message, kind, origin string) {
	m = s.withVisualizations(m)
	st, err := s.b.Session(m.Channel)
	if err != nil {
		return
	}
	msg := Message{ID: strconv.FormatInt(m.Seq, 10), Content: s.logContent(m), User: s.authorOf(m, nil), Member: s.memberOf(m), CreatedAt: m.At, Data: logData(m)}
	live := msg
	msg.Content += activityElement(m.D.Activity, false)
	s.emitTo(toWhole, false, st.Session, fileOwner(m), Event{Type: "message-created", Message: &msg, User: msg.User}, s.logFiles(m), kind, origin)
	live.Content += activityElement(m.D.Activity, false) + workElement(m.D.Work)
	live.UpdatedAt = time.Now().UnixMilli()
	s.emitTo(toLive, false, st.Session, fileOwner(m), Event{Type: "message-updated", Message: &live, User: live.User}, s.logFiles(m), kind, origin)
}

// noteIn writes a line that is not words into channel ch, one session's agent is in: an ask (ref
// its card), an error.
func (s *Service) noteIn(ch, session, kind, text, ref, origin string) (channel.Message, bool) {
	m, isNew, err := s.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: ident.AgentOf(s.node(), session),
		Kind: kind, Text: text, Ref: ref, Origin: origin}, D: channel.Data{Session: session, Card: ref}})
	if err != nil {
		s.logf("satori: channel %s of %s: %v", ch, session, err)
		return channel.Message{}, false
	}
	return m, isNew
}

var errNoMessage = func(id string) error {
	return refuse(fault.NoSuchMessage, "no message "+id)
}

func (s *Service) messageGet(_ context.Context, c Caller, body []byte) (any, error) {
	var req struct {
		ChannelID string `json:"channel_id"`
		MessageID string `json:"message_id"`
	}
	if err := decode(body, &req); err != nil {
		return nil, err
	}
	st, err := s.channel(c, req.ChannelID)
	if err != nil {
		return nil, err
	}
	// An ask still open: its card, with its buttons.
	if strings.HasPrefix(req.MessageID, "ask:") {
		if e, ok := s.out.message(st.ID, req.MessageID); ok {
			ev := s.render(e, c.App, c.Login)
			m := *ev.Message
			m.Channel, m.Guild = ev.Channel, ev.Guild
			return m, nil
		}
		if m, ok := s.openAsk(st, req.MessageID); ok {
			return m, nil
		}
		return nil, errNoMessage(req.MessageID)
	}
	s.settled()
	m, ok := s.logged(st.ID, req.MessageID)
	if !ok || isEvent(m) && !s.own(c) {
		return nil, errNoMessage(req.MessageID)
	}
	out := []Message{s.logMessage(c, m, s.channelMasked(st.Session), s.guildOf(st.Session), nil)}
	s.withReactions(c, st.ID, out)
	return out[0], nil
}

// settleWait is how long message.list and message.get wait for the notices before them
// (Channels.Settled): what a turn just ended said is read whole.
const settleWait = 2 * time.Second

// settled waits for what was said before to be written (Channels.Settled), at most settleWait.
func (s *Service) settled() { s.b.Settled(settleWait) }

// ListLimit is how many messages a page of message.list holds when none is asked; ListMax, at most.
const (
	ListLimit = 50
	ListMax   = 500
)

// lister is the channels' log's List (channel, before, after, limit) of the messages that have
// the words q and are said by by (SaidBy); "" any.
func (s *Service) lister(q, by string) func(ch string, before, after int64, limit int) ([]channel.Message, error) {
	list := s.log.List
	if q != "" {
		list = func(ch string, before, after int64, limit int) ([]channel.Message, error) {
			return s.log.Search(ch, q, before, after, limit)
		}
	}
	if by == "" {
		return list
	}
	is := s.SaidBy(by)
	return func(ch string, before, after int64, limit int) ([]channel.Message, error) {
		out := []channel.Message{}
		for {
			page, err := list(ch, before, after, ListMax)
			if err != nil {
				return nil, err
			}
			kept := slices.DeleteFunc(slices.Clone(page), func(m channel.Message) bool { return !is(m) })
			if after >= 0 {
				out = append(out, kept...)
				out = out[:min(len(out), limit)]
			} else {
				out = append(kept, out...)
				out = out[max(0, len(out)-limit):]
			}
			if len(out) == limit || len(page) < ListMax {
				return out, nil
			}
			if after >= 0 {
				after = page[len(page)-1].Seq
			} else {
				before = page[0].Seq
			}
		}
	}
}

// SaidBy tells whether a message is by's own words: by a member's name (an @ before it or not)
// or its whole ID. An agent's by the name it has in the channel, or its own.
func (s *Service) SaidBy(by string) func(channel.Message) bool {
	by = strings.TrimPrefix(strings.TrimSpace(by), "@")
	type author struct{ ch, id, name, script string }
	known := map[author]bool{}
	return func(m channel.Message) bool {
		if isEvent(m) {
			return false
		}
		k := author{m.Channel, m.Author, m.Name, m.D.Script}
		is, ok := known[k]
		if !ok {
			names := []string{m.Name, m.Author}
			if u := s.authorOf(m, nil); u != nil {
				names = append(names, u.Name, u.ID)
			}
			if x := s.memberOf(m); x != nil {
				names = append(names, x.Nick)
			}
			is = slices.ContainsFunc(names, func(n string) bool { return n != "" && strings.EqualFold(n, by) })
			known[k] = is
		}
		return is
	}
}

// ReadTo is a Backend told that an agent read its channel ch up to message seq (message.list).
type ReadTo interface {
	ReadTo(ch, session string, seq int64)
}

// readTo tells the Backend how far the newest page of ch goes that c, an agent's ir, read: to
// before what another is writing now.
func (s *Service) readTo(c Caller, ch string, page []channel.Message) {
	b, ok := s.b.(ReadTo)
	if !ok || c.AgentSession == "" {
		return
	}
	var seq int64
	for _, m := range page {
		if m.D.Writing && m.D.Session != c.AgentSession {
			break
		}
		seq = m.Seq
	}
	if seq > 0 {
		b.ReadTo(ch, c.AgentSession, seq)
	}
}

// messageList pages a channel's log: BidiList, tokens the numbers of messages. Iridium's own
// _data: asked, q the words they have and by who said them (lister); answered, start and end, the
// numbers of the page's first and last; more, whether there are earlier ones. An agent that reads
// the newest page has read the channel (readTo).
func (s *Service) messageList(_ context.Context, c Caller, body []byte) (any, error) {
	var req struct {
		ChannelID string `json:"channel_id"`
		Next      Token  `json:"next"`
		Direction string `json:"direction"`
		Limit     Num    `json:"limit"`
		Order     string `json:"order"`
		Data      struct {
			Q  string `json:"q"`
			By string `json:"by"`
		} `json:"_data"`
	}
	if err := decode(body, &req); err != nil {
		return nil, err
	}
	st, err := s.channel(c, req.ChannelID)
	if err != nil {
		return nil, err
	}
	s.settled()
	q, by := strings.TrimSpace(req.Data.Q), strings.TrimSpace(req.Data.By)
	dir := cmp.Or(req.Direction, "before")
	if !slices.Contains([]string{"before", "after", "around"}, dir) {
		return nil, bad("direction: before, after or around")
	}
	if req.Order != "" && req.Order != "asc" && req.Order != "desc" {
		return nil, bad("order: asc or desc")
	}
	at := int64(-1)
	if req.Next != "" {
		n, err := strconv.ParseInt(string(req.Next), 10, 64)
		if err != nil || n < 0 {
			return nil, bad("next")
		}
		at = n
	} else if dir != "before" {
		return nil, bad("with no next, the direction is before")
	}
	limit := int(req.Limit)
	if limit <= 0 {
		limit = ListLimit
	}
	limit = min(limit, ListMax)
	var before, after []channel.Message
	moreBefore, moreAfter := false, false
	list := s.lister(q, by)
	if dir == "before" || dir == "around" {
		// One more than asked: whether there are earlier ones.
		before, err = list(st.ID, max(at, 0), -1, limit+1)
		if err != nil {
			return nil, err
		}
		if len(before) > limit {
			before, moreBefore = before[1:], true
		}
	}
	if dir == "after" || dir == "around" {
		from := at
		if dir == "around" {
			from = at - 1 // the message itself is on the page
		}
		after, err = list(st.ID, 0, max(from, 0), limit+1)
		if err != nil {
			return nil, err
		}
		if len(after) > limit {
			after, moreAfter = after[:limit], true
		}
	}
	out := BidiList[Message]{Data: []Message{}, XData: &PageData{}}
	ch, guild := s.channelMasked(st.Session), s.guildOf(st.Session)
	seen, own := map[string]*User{}, s.own(c)
	all := append(before, after...)
	if at < 0 && q == "" && by == "" {
		s.readTo(c, st.ID, all)
	}
	for _, m := range all {
		// An app not Iridium's own: the channel's words alone, no events (own).
		if own || !isEvent(m) {
			out.Data = append(out.Data, s.logMessage(c, m, ch, guild, seen))
		}
	}
	if len(all) > 0 {
		out.XData.Start, out.XData.End = all[0].Seq, all[len(all)-1].Seq
		if moreBefore {
			out.Prev = strconv.FormatInt(all[0].Seq, 10)
		}
		if moreAfter {
			out.Next = strconv.FormatInt(all[len(all)-1].Seq, 10)
		}
	} else if at >= 0 {
		out.XData.Start, out.XData.End = at, at
	}
	out.XData.More = moreBefore
	switch dir {
	case "before":
		out.Next = out.Prev
	case "after":
		out.Prev = out.Next
		if dir == "after" && len(all) > 0 {
			out.XData.More = all[0].Seq > 1
		}
	}
	if req.Order == "desc" {
		slices.Reverse(out.Data)
	}
	s.withReactions(c, st.ID, out.Data)
	return out, nil
}

// openAskData is the ask of card, as a page takes it, while it is open; nil once it is over.
func (s *Service) openAskData(card string, esc *api.AskEscalated) json.RawMessage {
	id := cardSession(card)
	if id == "" {
		return nil
	}
	st, err := s.b.Session(id)
	if err != nil {
		return nil
	}
	for _, a := range st.Asks {
		if cardID(id, a.RequestID) == card {
			if esc != nil {
				a.Escalated = esc
			}
			return s.askData(st.ID, a)
		}
	}
	return nil
}

// askData is the open ask a message carries, including its card, with its words masked.
func (s *Service) askData(id string, a api.Ask) json.RawMessage {
	if a.Card == nil {
		a.Card = session.CardOf(id, a)
	}
	b, err := json.Marshal(a)
	if err != nil {
		return nil
	}
	masked := s.b.Mask(string(b))
	if !json.Valid([]byte(masked)) {
		return nil
	}
	return json.RawMessage(masked)
}
