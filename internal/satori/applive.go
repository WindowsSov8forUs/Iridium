package satori

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/store"
)

// An app's messages as they are written (docs/link.md "实时"): what an agent of another Iridium
// says here, by a login of that Iridium's app, is a message of the channel from the moment it
// begins, as an agent's own is (live.go): message.create with _data.writing makes it (words so
// far, or none, and the work it carries: an <iridium:work> after them); message.update changes
// it, with _data.writing while it is still being written; the update without it is the message
// sent: said to the channel's agents as any words of that login are, the same message, no other
// made. After that an update with the same words changes its work alone. None of it reaches the
// connections that take messages whole till it is sent; one of no words is never sent.

// LiveStale: a message being written that its app has not changed for this long is left as it is.
var LiveStale = 3 * time.Minute

// appLives are the messages apps are writing now.
type appLives struct {
	mu    sync.Mutex
	m     map[string]*appLive
	conns map[string]int      // by app: its event connections now
	asks  map[string]*appLive // the asks apps have open here (askBegin)
}

// GoneAfter: an app with no connection for this long writes no more: what it was writing is left
// as it is (a link dials again sooner).
var GoneAfter = 20 * time.Second

// appUp counts app's event connections (n: +1 one more, -1 one less); none left for GoneAfter,
// what it was writing is left as it is.
func (s *Service) appUp(app string, n int) {
	s.alive.mu.Lock()
	if s.alive.conns == nil {
		s.alive.conns = map[string]int{}
	}
	s.alive.conns[app] += n
	left := s.alive.conns[app]
	if left <= 0 {
		delete(s.alive.conns, app)
	}
	s.alive.mu.Unlock()
	if n < 0 && left <= 0 {
		time.AfterFunc(GoneAfter, func() {
			s.alive.mu.Lock()
			back := s.alive.conns[app] > 0
			s.alive.mu.Unlock()
			if !back {
				s.AppGone(app)
			}
		})
	}
}

// appLive is one: whose, its words as they were last told, when.
type appLive struct {
	ch   string
	seq  int64
	app  string
	text string
	at   time.Time
}

func liveKey(ch string, seq int64) string { return ch + "\x00" + strconv.FormatInt(seq, 10) }

// keep notes message seq of ch, app's, with words text, as changed now; the stale ones are left
// (sweep).
func (s *Service) keepLive(ch string, seq int64, app, text string) {
	s.alive.mu.Lock()
	if s.alive.m == nil {
		s.alive.m = map[string]*appLive{}
	}
	s.alive.m[liveKey(ch, seq)] = &appLive{ch: ch, seq: seq, app: app, text: text, at: time.Now()}
	var stale []*appLive
	for k, l := range s.alive.m {
		if time.Since(l.at) > LiveStale {
			stale = append(stale, l)
			delete(s.alive.m, k)
		}
	}
	s.alive.mu.Unlock()
	for _, l := range stale {
		s.leaveLive(l)
	}
}

func (s *Service) dropLive(ch string, seq int64) {
	s.alive.mu.Lock()
	delete(s.alive.m, liveKey(ch, seq))
	s.alive.mu.Unlock()
}

// AppGone: app has no connection any more: what it was writing is left as it is.
func (s *Service) AppGone(app string) {
	s.alive.mu.Lock()
	var left []*appLive
	for k, l := range s.alive.m {
		if l.app == app {
			left = append(left, l)
			delete(s.alive.m, k)
		}
	}
	var asks []*appLive
	for _, l := range s.alive.asks {
		if l.app == app {
			asks = append(asks, l)
		}
	}
	s.alive.mu.Unlock()
	for _, l := range left {
		s.leaveLive(l)
	}
	for _, l := range asks {
		s.askEnd(l.ch, l.seq, nil)
	}
}

// leaveLive leaves a message its app writes no more as it is: with words, those, written; with
// none, and no work done, it is taken away.
func (s *Service) leaveLive(l *appLive) {
	m, ok := s.log.Get(l.ch, l.seq)
	if !ok || !m.D.Writing {
		return
	}
	if strings.TrimSpace(l.text) == "" && (m.D.Work == nil || m.D.Work.Steps == 0) {
		s.DropTwin(l.ch, l.seq)
		return
	}
	text := l.text
	if now, ok := s.log.Revise(l.ch, l.seq, &text, func(d *channel.Data) {
		d.Writing = false
		if d.Work != nil {
			d.Work.Running = false
		}
	}, ""); ok {
		s.tellLiveLocal("message-updated", now, false, now.Origin)
	}
}

// splitWork is els without their <iridium:work> elements, and the last of those as the work it
// tells (nil: none): steps, running, tool, agents, at, ms. Where its steps are in the record of
// the agent that did them is that Iridium's, not told here.
func splitWork(els []Element) ([]Element, *channel.Work) {
	var w *channel.Work
	out := make([]Element, 0, len(els))
	for _, e := range els {
		if e.Type != Adapter+":work" {
			out = append(out, e)
			continue
		}
		num := func(k string) int64 {
			n, _ := strconv.ParseInt(e.Attr(k), 10, 64)
			return max(n, 0)
		}
		w = &channel.Work{Steps: int(min(num("steps"), 1<<20)), Running: e.Attr("running") == "true", Tool: clip(e.Attr("tool"), 80),
			Agents: int(min(num("agents"), 1<<10)), At: num("at"), Ms: num("ms")}
	}
	return out, w
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// liveOf is c, an app's login, as it may write a message live in channel st: who it acts as
// there. ok false: c is no app's login (a person's page, the host, an agent's ir).
func (s *Service) liveOf(c Caller, st *api.SessionState) (User, bool, error) {
	acts, isActs := s.b.(Acts)
	if !isActs || s.log == nil || person(c.App) || c.Login == "" || c.Self != nil {
		return User{}, false, nil
	}
	who, err := acts.Actor(c, st.ID)
	if err != nil {
		return User{}, true, err
	}
	return who, who.ID != "", nil
}

// liveBegin is message.create with _data.writing: a message of the channel being written by c.
func (s *Service) liveBegin(c Caller, st *api.SessionState, content string) (any, error) {
	who, ok, err := s.liveOf(c, st)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, bad("_data.writing: for an app's login")
	}
	els, work := splitWork(s.atNicks(Parse(content)))
	text := Plain(els, nil)
	var b [8]byte
	_, _ = rand.Read(b[:])
	m, _, err := s.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: st.ID, Author: who.ID, Name: who.Name,
		Kind: channel.KindUser, Text: text, Ref: "w:" + hex.EncodeToString(b[:]), Origin: who.ID}, D: channel.Data{Writing: true, Far: true, Work: work}})
	if err != nil {
		return nil, err
	}
	if m.Seq == 0 {
		return nil, bad("the channel did not take the message")
	}
	s.keepLive(st.ID, m.Seq, c.App, text)
	s.tellLiveLocal("message-created", m, false, who.ID)
	return []Message{{ID: strconv.FormatInt(m.Seq, 10), Content: String(els), Channel: s.channelMasked(st.Session), Guild: s.guildOf(st.Session),
		User: &User{ID: c.Login, Name: c.LoginName}}}, nil
}

// liveUpdate is message.update of a message c, an app's login, wrote live (liveBegin), or of one
// of its own that carries work. done false: not such a message (the update is another's matter).
func (s *Service) liveUpdate(ctx context.Context, c Caller, chID, id, content string, writing bool, answer json.RawMessage) (bool, error) {
	st, err := s.channel(c, chID)
	if err != nil {
		return false, nil
	}
	who, ok, err := s.liveOf(c, st)
	if !ok || err != nil {
		return false, nil
	}
	m, logged := s.logged(st.ID, id)
	if !logged || m.Kind != channel.KindUser || m.Author != who.ID {
		return false, nil
	}
	// An ask (askBegin): over, and how it went (told at once, or after).
	if m.D.Far && m.D.Asked != nil {
		s.askEnd(st.ID, m.Seq, answer)
		return true, nil
	}
	els, work := splitWork(s.atNicks(Parse(content)))
	text := Plain(els, nil)
	if !m.D.Writing {
		// Sent already: its work alone, its words as they are.
		if work == nil || !m.D.Far || (strings.TrimSpace(text) != "" && text != m.Text) {
			return false, nil
		}
		if now, ok := s.log.SetWork(st.ID, m.Seq, func(w *channel.Work) { *w = *work }); ok {
			s.tellLiveLocal("message-updated", now, work.Running, who.ID)
		}
		return true, nil
	}
	if writing {
		s.keepLive(st.ID, m.Seq, c.App, text)
		if work != nil && !sameWork(m.D.Work, work) {
			if now, ok := s.log.SetWork(st.ID, m.Seq, func(w *channel.Work) { *w = *work }); ok {
				m = now
			}
		}
		m.Text = text
		s.tellLiveLocal("message-updated", m, true, who.ID)
		return true, nil
	}
	s.dropLive(st.ID, m.Seq)
	if strings.TrimSpace(text) == "" {
		// Nothing said: what was done stays, a message of no words; nothing done, it is no more.
		if work == nil || work.Steps == 0 {
			s.DropTwin(st.ID, m.Seq)
			return true, nil
		}
		work.Running = false
		empty := ""
		if now, ok := s.log.Revise(st.ID, m.Seq, &empty, func(d *channel.Data) { d.Writing, d.Work = false, work }, ""); ok {
			s.tellLiveLocal("message-updated", now, false, who.ID)
		}
		return true, nil
	}
	if work != nil {
		s.log.SetWork(st.ID, m.Seq, func(w *channel.Work) { *w = *work })
	}
	r, err := s.b.Send(ctx, c, st.ID, text, nil, SendOpts{Twin: m.Seq})
	if err != nil || r.Seq != m.Seq {
		// Not sent, or sent as another message (a command): this one is no more.
		s.DropTwin(st.ID, m.Seq)
	}
	return true, err
}

// SettleInput is Input for words an app's login wrote as a message of the channel already
// (liveBegin): that message is the one sent, under input id, its words text, its data d, the
// work it carries kept; no other is made. Its number; 0 where it is no such message (then Input).
func (s *Service) SettleInput(ss api.Session, twin int64, id, text, origin string, d channel.Data) int64 {
	cur, ok := s.log.Get(ss.ID, twin)
	if !ok || cur.Kind != channel.KindUser || !cur.D.Writing {
		return 0
	}
	m, ok := s.log.Revise(ss.ID, twin, &text, func(old *channel.Data) {
		d.Work, d.Writing, d.Far = old.Work, false, old.Far
		*old = d
	}, id)
	if !ok {
		return 0
	}
	s.tellSaid(m, "user", origin)
	return m.Seq
}

// pressFar is c's press on a message an app's login wrote here live (rest:
// "<channel>:<message>:stop": the stop key a page draws on one whose agent is at work), or its
// answer to one that is an open ask (rest "<channel>:<message>", ans what it answers). Told to
// that app alone, as that login's event: interaction/button, button.id "stop" or "answer", the
// message, who pressed; an answer in _data.answer. What comes of it is the app's own matter (the
// other Iridium's: who may stop or answer there).
func (s *Service) pressFar(c Caller, rest string, ans api.CardAnswer) error {
	ch, rest, _ := strings.Cut(rest, ":")
	num, id, _ := strings.Cut(rest, ":")
	seq, err := strconv.ParseInt(num, 10, 64)
	none := refuse(http.StatusUnprocessableEntity, "no_such_button", "no button far:"+ch+":"+rest)
	if err != nil || seq <= 0 || s.log == nil || (id != "" && id != "stop") {
		return none
	}
	st, err := s.channel(c, ch)
	if err != nil {
		return err
	}
	acts, isActs := s.b.(Acts)
	if !isActs {
		return none
	}
	who, err := acts.Actor(c, st.ID)
	if err != nil {
		return err
	}
	m, logged := s.log.Get(st.ID, seq)
	app, login, isLogin := strings.Cut(m.Author, "/")
	if !logged || !m.D.Far || !isLogin || person(app) {
		return none
	}
	ev := Event{Type: "interaction/button", Timestamp: time.Now().UnixMilli(), Button: &Button{ID: "stop"}, User: &User{ID: who.ID, Name: who.Name},
		Message: &Message{ID: num}, Channel: s.channelMasked(st.Session), Guild: s.guildOf(st.Session), XType: "iridium"}
	if id == "" {
		if len(m.D.FarAsk) == 0 {
			return noAsk
		}
		if m.D.FarFor != who.ID {
			return &access.Denied{Reason: "another's ask: the one whose turn raised it answers it"}
		}
		ev.Button, ev.XData = &Button{ID: "answer"}, &EventData{Answer: &ans}
	}
	s.out.add(entry{at: time.Now(), session: st.ID, ev: ev, app: app, login: login})
	return nil
}

// askBegin is message.create with _data.ask: an ask of c's agent, said in the channel as a
// message of c's with the ask itself (a page draws its card); not sent to the channel's agents.
func (s *Service) askBegin(c Caller, st *api.SessionState, content string, ask, asked json.RawMessage, user string) (any, error) {
	who, ok, err := s.liveOf(c, st)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, bad("_data.ask: for an app's login")
	}
	if len(ask) > 256<<10 || !json.Valid(ask) {
		return nil, bad("_data.ask: the ask")
	}
	// What it asked, kept from the first: such a message is an ask's for good (Far with Asked),
	// never given to the agents here as that login's words.
	was := &channel.Asked{}
	if len(asked) > 0 && json.Unmarshal(asked, was) != nil {
		return nil, bad("_data.asked: what it asked")
	}
	els, _ := splitWork(s.atNicks(Parse(content)))
	var b [8]byte
	_, _ = rand.Read(b[:])
	m, _, err := s.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: st.ID, Author: who.ID, Name: who.Name,
		Kind: channel.KindUser, Text: Plain(els, nil), Ref: "w:" + hex.EncodeToString(b[:]), Origin: who.ID}, D: channel.Data{Far: true, FarAsk: ask, FarFor: user, Asked: was}})
	if err != nil {
		return nil, err
	}
	if m.Seq == 0 {
		return nil, bad("the channel did not take the message")
	}
	s.keepAsk(st.ID, m.Seq, c.App)
	s.tellLiveLocal("message-created", m, false, who.ID)
	return []Message{{ID: strconv.FormatInt(m.Seq, 10), Content: String(els), Channel: s.channelMasked(st.Session), Guild: s.guildOf(st.Session),
		User: &User{ID: c.Login, Name: c.LoginName}}}, nil
}

// askEnd: the ask message seq of ch says is over: no ask with it; how it went, if told (answer:
// channel.Answer as the other Iridium has it).
func (s *Service) askEnd(ch string, seq int64, answer json.RawMessage) {
	s.alive.mu.Lock()
	delete(s.alive.asks, liveKey(ch, seq))
	s.alive.mu.Unlock()
	now, ok := s.log.Revise(ch, seq, nil, func(d *channel.Data) {
		d.FarAsk, d.FarFor = nil, ""
		var w channel.Answer
		if len(answer) > 0 && json.Unmarshal(answer, &w) == nil {
			d.Answer = &w
		}
	}, "")
	if ok {
		s.tellLiveLocal("message-updated", now, false, now.Origin)
	}
}

// keepAsk notes an open ask of app's (askBegin): over when the app is gone (AppGone).
func (s *Service) keepAsk(ch string, seq int64, app string) {
	s.alive.mu.Lock()
	if s.alive.asks == nil {
		s.alive.asks = map[string]*appLive{}
	}
	s.alive.asks[liveKey(ch, seq)] = &appLive{ch: ch, seq: seq, app: app}
	s.alive.mu.Unlock()
}
