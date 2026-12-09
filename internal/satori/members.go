package satori

import (
	"context"
	"net/http"
	"strings"
	"time"

	channel_ "github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/store"
)

// A guild's members (guild.member.list, guild.member.get): the agents of its sessions, each the
// user "agent:<session>", and the logins of the app that asks. With _data.channel_id (Iridium's
// own): the members of that channel alone, its agents with when each joined it and the name each
// goes by there (nick; docs/channels.md "称呼").

// members are guild's members as c sees them; channel: of that channel only.
func (s *Service) members(ctx context.Context, c Caller, guild, channel string) ([]GuildMember, error) {
	out := []GuildMember{}
	if channel != "" {
		st, err := s.channel(c, channel)
		if err != nil {
			return nil, err
		}
		if s.log != nil {
			ms, err := s.log.Members(st.ID)
			if err != nil {
				return nil, err
			}
			for _, m := range ms {
				if m.Agent() {
					u := s.agentOf(m.Session)
					out = append(out, GuildMember{User: u, Nick: m.Called(), JoinedAt: m.Joined})
				}
			}
		}
	} else {
		l, err := s.b.Sessions(ctx, c)
		if err != nil {
			return nil, err
		}
		for _, ss := range l {
			if ss.Archived || ss.Subagent || ss.Channel || guildID(ss) != guild || !s.b.SeesListed(c, ss) {
				continue
			}
			u := s.agentOf(ss.ID)
			out = append(out, GuildMember{User: u, JoinedAt: ss.CreatedAt})
		}
	}
	for _, lg := range s.b.Logins(c.App) {
		if s.seesUser(c, lg.ID) {
			out = append(out, GuildMember{User: &User{ID: lg.ID, Name: lg.Name}})
		}
	}
	return out, nil
}

func (s *Service) guildMemberList(ctx context.Context, c Caller, body []byte) (any, error) {
	var req struct {
		GuildID string `json:"guild_id"`
		Next    string `json:"next"`
		Data    struct {
			ChannelID string `json:"channel_id"`
		} `json:"_data"`
	}
	if err := decode(body, &req); err != nil {
		return nil, err
	}
	g, err := s.guildOfRequest(c, req.GuildID, req.Data.ChannelID)
	if err != nil {
		return nil, err
	}
	all, err := s.members(ctx, c, g, req.Data.ChannelID)
	if err != nil {
		return nil, err
	}
	p, next, err := page(all, req.Next)
	if err != nil {
		return nil, err
	}
	return List[GuildMember]{Data: p, Next: next}, nil
}

func (s *Service) guildMemberGet(ctx context.Context, c Caller, body []byte) (any, error) {
	var req struct {
		GuildID string `json:"guild_id"`
		UserID  string `json:"user_id"`
		Data    struct {
			ChannelID string `json:"channel_id"`
		} `json:"_data"`
	}
	if err := decode(body, &req); err != nil {
		return nil, err
	}
	if req.UserID == "" {
		return nil, bad("user_id")
	}
	g, err := s.guildOfRequest(c, req.GuildID, req.Data.ChannelID)
	if err != nil {
		return nil, err
	}
	// An agent by its session, whatever the list's length.
	if id, ok := store.SessionOfMember(req.UserID); ok && req.Data.ChannelID == "" {
		st, err := s.session(c, id)
		if err != nil || st.Channel || s.guildOf(st.Session).ID != g {
			return nil, refuse(http.StatusUnprocessableEntity, "no_such_user", "no member "+req.UserID)
		}
		u := s.agentOf(st.ID)
		return GuildMember{User: u, JoinedAt: st.CreatedAt}, nil
	}
	all, err := s.members(ctx, c, g, req.Data.ChannelID)
	if err != nil {
		return nil, err
	}
	for _, m := range all {
		if m.User != nil && m.User.ID == req.UserID {
			return m, nil
		}
	}
	return nil, refuse(http.StatusUnprocessableEntity, "no_such_user", "no member "+req.UserID)
}

// guildOfRequest is the guild a members request names: guild_id (self: the caller's), which c
// sees; with a channel only, none is needed.
func (s *Service) guildOfRequest(c Caller, guild, channel string) (string, error) {
	if guild == "" && channel != "" {
		return "", nil
	}
	g := guild
	if g == "" {
		return "", bad("guild_id")
	}
	if !s.guildThere(c, g) {
		return "", refuse(http.StatusUnprocessableEntity, "no_such_guild", "no guild "+g)
	}
	return g, nil
}

// memberEvent tells the apps not Iridium's own (Service.own) of event m, a channel's member's
// change, as Satori's internal event (_type "iridium"): an agent joined (channel-member-added),
// left (channel-member-removed), was renamed or its card changed (channel-member-updated); a
// person or an app made one of its people, or no longer (added, removed). _data: the event's
// type, the channel, who did it (operator; none for no one) and the member (user). The
// channel's own card changed: channel-updated, to all. Iridium's own are told the event itself
// as a message.
func (s *Service) memberEvent(m channel_.Message) {
	ev := m.D.Event
	if ev == nil {
		return
	}
	ss := s.channelSession(m.Channel)
	tell := func(typ string, u *User) {
		if u == nil {
			return
		}
		e := Event{Type: "internal", Timestamp: time.Now().UnixMilli(), Channel: s.channelMasked(ss), Guild: s.guildOf(ss), XType: "iridium",
			XData: &EventData{Type: typ, Channel: s.channelMasked(ss), Operator: s.authorOf(m, nil), User: u}}
		s.add(ss, entry{at: time.Now(), session: ss.ID, ev: e})
	}
	switch ev.Type {
	case "join":
		tell("channel-member-added", s.memberUser(ev.Member))
	case "leave":
		tell("channel-member-removed", s.memberUser(ev.Member))
	case "rename":
		tell("channel-member-updated", s.memberUser(ev.Member))
	case "profile":
		if ev.Member != "" {
			tell("channel-member-updated", s.memberUser(ev.Member))
		} else {
			s.emit(ss, Event{Type: "channel-updated"}, nil, "")
		}
	case "people":
		for _, p := range ev.Added {
			tell("channel-member-added", s.memberUser(p))
		}
		for _, p := range ev.Removed {
			tell("channel-member-removed", s.memberUser(p))
		}
	}
}

// memberID is the user id of a channel's member (memberUser's): an agent's its member, a login
// of the page by its id, an app's all by the app's id, another app's login as it is; "" for
// everyone, or none.
func memberID(member string) string {
	if _, ok := store.SessionOfMember(member); ok {
		return member
	}
	app, login, cut := strings.Cut(member, "/")
	switch {
	case member == "" || member == channel_.Everyone:
		return ""
	case cut && login == "*":
		return app
	case cut && person(app):
		return login
	}
	return member
}

// memberUser is a channel's member as a user: an agent ("agent:<session>") as agentOf; a person
// by their member string, a login of the page by its id, another app's ("<app>/<login>") as it
// is, an app's all by the app's id; nil for everyone ("*"), or none.
func (s *Service) memberUser(member string) *User {
	if id, ok := store.SessionOfMember(member); ok {
		return s.agentOf(id)
	}
	id := memberID(member)
	if id == "" {
		return nil
	}
	app, login, cut := strings.Cut(member, "/")
	u := &User{ID: id, Name: id}
	s.known(u)
	for _, l := range s.b.Logins(app) {
		if cut && l.ID == login {
			u.Name = l.Name
		}
	}
	return u
}
