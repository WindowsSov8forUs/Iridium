package satori

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unique"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/store"
)

// What else goes out as events beside what the agents say: a session added, renamed, moved or
// archived (channel-added, channel-updated, channel-removed); a person's message to a session
// (message-created, _data.kind "user"); a login approved, renamed or removed (login-added,
// login-updated, login-removed: to its app). And the events kept across a restart (Keeper).

// Keeper keeps the outbox across a restart: Keep stores an event, Kept visits them newest first
// until the visitor returns false, Drop removes those before the cutoff.
type Keeper interface {
	Keep(session, typ string, data []byte) error
	Kept(since time.Time, visit func([]byte) bool) error
	Drop(before time.Time) error
}

// kept is an outbox entry as stored.
type kept struct {
	SN      int64         `json:"sn"`
	At      int64         `json:"at"`
	Session string        `json:"session,omitempty"`
	Of      string        `json:"of,omitempty"`
	Ev      Event         `json:"ev"`
	Files   []api.FileRef `json:"files,omitempty"`
	App     string        `json:"app,omitempty"`
	Login   string        `json:"login,omitempty"`
}

// Keep has k store each event from now on, and loads what it kept within Keep. Call it once, at the
// start. The numbers go on from the newest one kept; the rest, thousands of rows, is read beside
// the start, and waited for by who asks for one of them (outbox.lockWith).
func (s *Service) Keep(k Keeper) {
	o := s.out
	if err := k.Drop(time.Now().Add(-Keep)); err != nil {
		s.logf("satori: kept events: %v", err)
	}
	var old int64
	s.eachKept(k, func(x kept) bool { old = x.SN; return false })
	o.mu.Lock()
	defer o.mu.Unlock()
	o.keep = k
	if old == 0 {
		return
	}
	o.seq, o.old, o.loaded = max(o.seq, old), old, make(chan struct{})
	go s.loadKept(k, old)
}

// eachKept visits what k kept within Keep, the newest first, till visit says no.
func (s *Service) eachKept(k Keeper, visit func(kept) bool) {
	err := k.Kept(time.Now().Add(-Keep), func(b []byte) bool {
		var x kept
		if json.Unmarshal(b, &x) != nil || x.SN == 0 {
			return true
		}
		return visit(x)
	})
	if err != nil {
		s.logf("satori: kept events: %v", err)
	}
}

// loadKept puts what k kept up to number old before what has come since.
func (s *Service) loadKept(k Keeper, old int64) {
	o := s.out
	defer close(o.loaded)
	var es []entry
	s.eachKept(k, func(x kept) bool {
		if x.SN > old { // come since: in the list already
			return true
		}
		e := entry{sn: x.SN, at: time.UnixMilli(x.At), session: x.Session, of: x.Of, ev: clearAvatarDigest(x.Ev), files: x.Files, app: x.App, login: x.Login}
		e.shareAvatar()
		es = append(es, e)
		return len(es) < KeepMax && !o.closed.Load()
	})
	slices.Reverse(es)
	o.mu.Lock()
	defer o.mu.Unlock()
	q := eventQueue{slots: es, n: len(es)}
	for i := range o.list.n {
		q.push(*o.list.at(i))
	}
	o.list = q
}

func dataAvatarDigest(avatar string) string {
	sum := sha256.Sum256([]byte(avatar))
	return "sha256:" + hex.EncodeToString(sum[:8])
}

// stripDataAvatar returns a shallow copy of ev replacing inline data: URIs on login/user avatars
// with a short deterministic digest so persisted outbox rows do not embed ~80 KB base64 PNGs.
func stripDataAvatar(ev Event) Event {
	if ev.Login != nil && ev.Login.User != nil && strings.HasPrefix(ev.Login.User.Avatar, "data:") {
		lg := *ev.Login
		u := *lg.User
		u.Avatar = dataAvatarDigest(u.Avatar)
		lg.User = &u
		ev.Login = &lg
		if ev.User != nil && strings.HasPrefix(ev.User.Avatar, "data:") {
			ev.User = &u
		}
	} else if ev.User != nil && strings.HasPrefix(ev.User.Avatar, "data:") {
		u := *ev.User
		u.Avatar = dataAvatarDigest(u.Avatar)
		ev.User = &u
	}
	return ev
}

// clearAvatarDigest clears synthetic sha256: placeholders when reloading persisted outbox events.
func clearAvatarDigest(ev Event) Event {
	if ev.Login != nil && ev.Login.User != nil && strings.HasPrefix(ev.Login.User.Avatar, "sha256:") {
		lg := *ev.Login
		u := *lg.User
		u.Avatar = ""
		lg.User = &u
		ev.Login = &lg
		if ev.User != nil && strings.HasPrefix(ev.User.Avatar, "sha256:") {
			ev.User = &u
		}
	} else if ev.User != nil && strings.HasPrefix(ev.User.Avatar, "sha256:") {
		u := *ev.User
		u.Avatar = ""
		ev.User = &u
	}
	return ev
}

// store keeps e (the outbox locked); and drops the old ones now and then.
func (o *outbox) store(e entry, logf func(string, ...any)) {
	if o.keep == nil {
		return
	}
	b, err := json.Marshal(kept{SN: e.sn, At: e.at.UnixMilli(), Session: e.session, Of: e.of, Ev: stripDataAvatar(e.ev), Files: e.files, App: e.app, Login: e.login})
	if err == nil {
		err = o.keep.Keep(e.session, e.ev.Type, b)
	}
	if err != nil {
		logf("satori: keep an event: %v", err)
	}
	if time.Since(o.dropped) > time.Minute {
		o.dropped = time.Now()
		if err := o.keep.Drop(time.Now().Add(-Keep)); err != nil {
			logf("satori: drop old events: %v", err)
		}
	}
}

// ---- channels ----

type chanSeen struct {
	name, guild, needs, needsFor, more string
	shown                              bool
}

type channels struct {
	mu    sync.Mutex
	seen  map[string]chanSeen
	ready bool
}

// needsMore is ss's other marks (api.Session.NeedsMore) in a line, to see them change.
func needsMore(ss api.Session) string {
	var b strings.Builder
	for _, n := range ss.NeedsMore {
		b.WriteString(n.Needs + "\x00" + strings.Join(n.NeedsFor, ",") + "\x01")
	}
	return b.String()
}

func shownChannel(ss api.Session) bool { return !ss.Archived && !ss.Subagent }

// Sessions takes the session list as it is now (the hub's "list"): what came, changed or went
// since the last goes out as channel events. The first list only sets where it starts.
func (s *Service) Sessions(l []api.Session) {
	s.ch.mu.Lock()
	defer s.ch.mu.Unlock()
	now := make(map[string]chanSeen, len(l))
	for _, ss := range l {
		c := channelOf(ss)
		now[ss.ID] = chanSeen{name: c.Name, guild: guildID(ss), needs: ss.Needs, needsFor: strings.Join(ss.NeedsFor, ","), more: needsMore(ss), shown: shownChannel(ss)} // each row, each list: no read of the groups (2026-12-05)
	}
	if s.ch.ready {
		for _, ss := range l {
			was, had := s.ch.seen[ss.ID]
			n := now[ss.ID]
			switch {
			case n.shown && (!had || !was.shown):
				s.emit(ss, Event{Type: "channel-added"}, nil, "")
			case !n.shown && had && was.shown:
				s.emit(ss, Event{Type: "channel-removed"}, nil, "")
			case n.shown && (was.name != n.name || was.guild != n.guild || was.needs != n.needs || was.needsFor != n.needsFor || was.more != n.more):
				s.emit(ss, Event{Type: "channel-updated"}, nil, "")
			}
		}
		for id, was := range s.ch.seen {
			if _, ok := now[id]; !ok && was.shown {
				// Gone from the list: those that saw it last see it go.
				s.emit(api.Session{ID: id, Name: was.name}, Event{Type: "channel-removed"}, nil, "")
			}
		}
	}
	s.ch.seen, s.ch.ready = now, true
}

// ---- guilds ----

// guilds are the folder groups as last told (Guilds): each by its id, with its place among them.
type guilds struct {
	mu    sync.Mutex
	seen  map[int64]guildSeen
	ready bool
}

type guildSeen struct {
	w   api.Workspace
	pos int
}

// Guilds takes the folder groups as they are now (the hub's "guilds"): one that came, changed
// (its name, folder, place among them) or went since the last goes out as guild-added,
// guild-updated, guild-removed, the guild as guild.get gives it, to those who may see that group
// (SeesGuild). The first only sets where it starts.
func (s *Service) Guilds(g api.Guilds) {
	s.gs.mu.Lock()
	defer s.gs.mu.Unlock()
	now := make(map[int64]guildSeen, len(g.Guilds))
	for i, w := range g.Guilds {
		now[w.ID] = guildSeen{w: w, pos: i}
	}
	if s.gs.ready {
		tell := func(typ string, w api.Workspace) {
			s.add(api.Session{}, entry{at: time.Now(), ev: Event{Type: typ, Timestamp: time.Now().UnixMilli(),
				Guild: new(workspaceGuild(w))}})
		}
		for _, w := range g.Guilds {
			was, had := s.gs.seen[w.ID]
			switch n := now[w.ID]; {
			case !had:
				tell("guild-added", w)
			case was.w != n.w || was.pos != n.pos:
				tell("guild-updated", w)
			}
		}
		for id, was := range s.gs.seen {
			if _, ok := now[id]; !ok {
				tell("guild-removed", was.w)
			}
		}
	}
	s.gs.seen, s.gs.ready = now, true
}

// guildEvent is the group event e tells of (Guilds), if it is one.
func guildEvent(e entry) (api.Workspace, bool) {
	if !strings.HasPrefix(e.ev.Type, "guild-") || strings.HasPrefix(e.ev.Type, "guild-member-") || e.ev.Guild == nil || e.ev.Guild.Data == nil {
		return api.Workspace{}, false
	}
	return *e.ev.Guild.Data, true
}

// ---- a message sent ----

// Input is what someone wrote to channel ch (its input id, its text): said in the channel, under
// the number it returns (and whether it is new), and sent as message-created, _data.kind "user",
// to the logins that see it. What an agent sent with ir (of's Sent) is an agent's words as those
// of its turns are: kind "said", told as "progress".
func (s *Service) Input(ch, id, text string, from User, origin string, of ...channel.Data) (int64, bool) {
	if id == "" {
		return 0, false
	}
	d := append(of, channel.Data{})[0]
	kind, told := channel.KindUser, "user"
	if d.Sent {
		kind, told = channel.KindSaid, "progress"
	}
	m, isNew, err := s.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: from.ID, Name: from.Name,
		Kind: kind, Text: text, Ref: id, Origin: origin}, D: d})
	if err != nil {
		s.logf("satori: channel %s: %v", ch, err)
		return 0, false
	}
	if isNew {
		s.tell(m, told, origin)
	}
	return m.Seq, isNew
}

// Said is text, what session's agent wrote in its turn, said whole now in channel ch where it was
// called (a reply written while nobody listened: server missed.go), with data d (Final for its
// turn's last): told as "progress" or "reply".
func (s *Service) Said(ch, session, text, origin string, d channel.Data) (channel.Message, bool) {
	d.Session, d.Sent = session, false
	m, _, err := s.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: s.agentID(session),
		Kind: channel.KindSaid, Text: text, Origin: origin}, D: d})
	if err != nil || m.Seq == 0 {
		s.logf("satori: channel %s of %s: %v", ch, session, err)
		return channel.Message{}, false
	}
	told := "progress"
	if d.Final {
		told = "reply"
	}
	s.tell(m, told, origin)
	return m, true
}

// Login events carry the same data URL twice. Decoding from storage makes
// separate copies, including across consecutive updates of the same login.
func (e *entry) shareAvatar() {
	l := e.ev.Login
	if l == nil || l.User == nil || l.User.Avatar == "" {
		return
	}
	e.avatar = unique.Make(l.User.Avatar)
	l.User.Avatar = e.avatar.Value()
	if u := e.ev.User; u != nil && u.Avatar == l.User.Avatar {
		u.Avatar = l.User.Avatar
	}
}

// ---- logins ----

// LoginEvent tells app's connections that its login l was added, updated or removed (typ
// login-added, login-updated, login-removed).
func (s *Service) LoginEvent(app, typ string, l LoginInfo) {
	lg := s.loginOf(app, l, 0, true)
	if typ == "login-removed" {
		off := StatusOffline
		lg.Status = &off
	}
	ev := Event{Type: typ, Timestamp: time.Now().UnixMilli(), Login: &lg, User: lg.User}
	e := entry{at: time.Now(), ev: ev, app: app, login: l.ID, about: true}
	e.shareAvatar()
	s.out.add(e)
}

// ---- channel.update, channel.delete ----

// channelUpdate renames a channel (data.name), archives, pins, tags or moves it; a folder's mark.
// A session is no channel (PATCH internal/sessions/{id} is its row's).
func (s *Service) channelUpdate(ctx context.Context, c Caller, body []byte) (any, error) {
	var req struct {
		ChannelID string `json:"channel_id"`
		Data      struct {
			Name *string `json:"name"`
		} `json:"data"`
		// Ext: Iridium's own: archived, pinned, color, order (the key it was dragged to),
		// workspace (a folder group by hand, 0 none); a folder's color, pinned, order.
		Ext struct {
			Cwd       *string    `json:"cwd"`
			Archived  *bool      `json:"archived"`
			Pinned    *bool      `json:"pinned"`
			Color     *api.Color `json:"color"`
			Order     *float64   `json:"order"`
			Workspace *int64     `json:"workspace"`
		} `json:"_data"`
	}
	if err := decode(body, &req); err != nil {
		return nil, err
	}
	x := req.Ext
	if path, ok := strings.CutPrefix(req.ChannelID, FolderPrefix); ok {
		if x.Cwd != nil || req.Data.Name != nil || x.Archived != nil || x.Workspace != nil {
			return nil, bad("a folder takes _data.color, pinned, order")
		}
		if _, err := s.folder(ctx, c, req.ChannelID); err != nil {
			return nil, err
		}
		return struct{}{}, s.b.MarkFolder(c, path, api.FolderPatch{Color: x.Color, Pinned: x.Pinned, Order: x.Order})
	}
	st, err := s.channel(c, req.ChannelID)
	if err != nil {
		return nil, err
	}
	if x.Workspace != nil && *x.Workspace < 0 {
		return nil, bad("_data.workspace")
	}
	p := api.SessionPatch{Name: req.Data.Name, Cwd: x.Cwd, Archived: x.Archived, Pinned: x.Pinned, Color: x.Color, Order: x.Order, Workspace: x.Workspace}
	if p == (api.SessionPatch{}) {
		return struct{}{}, nil
	}
	return struct{}{}, s.b.Patch(ctx, c, st.ID, p)
}

// channelDelete archives a channel: it leaves the list; nothing is erased.
func (s *Service) channelDelete(ctx context.Context, c Caller, body []byte) (any, error) {
	var req struct {
		ChannelID string `json:"channel_id"`
	}
	if err := decode(body, &req); err != nil {
		return nil, err
	}
	st, err := s.channel(c, req.ChannelID)
	if err != nil {
		return nil, err
	}
	yes := true
	return struct{}{}, s.b.Patch(ctx, c, st.ID, api.SessionPatch{Archived: &yes})
}

// snSlots: each event goes to each login with an sn of its own, its outbox place times snSlots
// plus the login's turn among those it goes to, so a resume picks up between two of them.
const snSlots = 1024

func fullSN(sn int64, k int) int64 { return sn*snSlots + int64(min(k, snSlots-1)) }

// channelCreate starts a session: guild_id its folder group (loose or
// none: as its folder falls), data.name its name, data.parent_id the session it hangs under (none:
// the caller's own, if it speaks from one), _data the agent's start (agent, cwd, text, ...). The
// channel it gives is the session as channel.get gives it.
func (s *Service) channelCreate(ctx context.Context, c Caller, body []byte) (any, error) {
	var req struct {
		GuildID string `json:"guild_id"`
		Data    struct {
			Name     string `json:"name"`
			ParentID string `json:"parent_id"`
		} `json:"data"`
		Ext api.NewSession `json:"_data"`
	}
	if err := decodeCreate(body, &req); err != nil {
		return nil, err
	}
	n := req.Ext
	n.Workspace, n.Name = 0, req.Data.Name
	g := req.GuildID
	if g != "" && g != Loose {
		if !s.guildThere(c, g) {
			return nil, refuse(fault.NoSuchGuild, "no guild "+g)
		}
		n.Workspace, _ = strconv.ParseInt(g, 10, 64)
	}
	if p := req.Data.ParentID; p != "" {
		// A session here it sees, by its id's start; else as given (an agent's own session id, as
		// its ir has it).
		n.Caller = p
		if id, err := s.idOf(c, p); err == nil && s.b.Sees(c, id) {
			n.Caller = id
		}
	}
	id, err := s.b.Create(ctx, c, n)
	if err != nil {
		return nil, err
	}
	if req.Data.Name != "" {
		name := req.Data.Name
		if err := s.b.Patch(ctx, c, id, api.SessionPatch{Name: &name}); err != nil {
			return nil, err
		}
	}
	st, err := s.b.Session(id)
	if err != nil {
		return Channel{ID: id, Type: ChannelText, Name: req.Data.Name}, nil
	}
	return s.channelFull(c, st.Session), nil
}

// BotWorkChanged carries no machine or message data. Even a replay after
// revocation only tells this login to refresh its current grants.
func (s *Service) BotWorkChanged(app, login string) {
	now := time.Now()
	ev := Event{Type: "internal", Timestamp: now.UnixMilli(), XType: "iridium", XData: &EventData{Type: "bot-work-changed"}}
	s.out.add(entry{at: now, ev: ev, app: app, login: login})
}
