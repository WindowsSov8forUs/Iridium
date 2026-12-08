package server

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/store"
)

// senderWords names an entry of an on's from: zh in Chinese for a line of the channel, else in
// English as the agents are told it.
func (s *Server) senderWords(e string, zh bool) string {
	switch {
	case e == channel.Everyone, e == channel.AppMember(api.WebApp): // ir_web's logins: all the page's people
		return cond(zh, "全体成员", "any member")
	case e == api.AnyAgent:
		return cond(zh, "任何 agent", "any agent")
	case strings.HasPrefix(e, "agent:"):
		id, _ := store.SessionOfMember(e)
		return "@" + s.ch.Shown(id)
	case strings.HasPrefix(e, scriptMemberPrefix):
		return "「" + strings.TrimPrefix(e, scriptMemberPrefix) + "」"
	case e == channel.AppMember(gate.HostID) || e == channel.PersonMember(gate.HostID, gate.HostID):
		return s.Tag(gate.HostID) // the host's, before 0.2.115
	case strings.HasSuffix(e, "/*"):
		app := strings.TrimSuffix(e, "/*")
		return cmpOr(s.Tag(app), app)
	}
	for _, p := range s.persons() {
		if p.member == e {
			return p.name
		}
	}
	return e
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// onWords says subscriptions as a line of the channel says them, a sentence each, as the page
// does (web/src/chat/channel/scripts.ts triggerLine): 被 @ 时；全体成员说话时；成员加入时 → 欢迎新人.
func (s *Server) onWords(on []api.Trigger) string {
	events := map[string]string{"join": "成员加入"}
	out := []string{"被 @ 时"}
	for _, t := range on {
		var w string
		switch {
		case t.Command != "":
			w = "发送 /" + t.Command + " 时"
		case t.Cron != "":
			w = "定时 " + t.Cron
		case len(t.Event) > 0:
			var evs []string
			for _, e := range t.Event {
				evs = append(evs, cmpOr(events[e], e))
			}
			w = strings.Join(evs, "或") + "时"
		case t.Message != nil:
			var from []string
			for _, e := range t.Message.From {
				from = append(from, s.senderWords(e, true))
			}
			who := strings.Join(from, "、")
			switch {
			case len(t.Message.Words) == 0 && slices.Equal(t.Message.From, []string{api.AnyAgent}):
				w = "任何 agent 说完话时"
			case len(t.Message.Words) > 0:
				w = who + "说到「" + strings.Join(t.Message.Words, "」或「") + "」时"
			case who != "":
				w = who + "说话时"
			default:
				w = "有消息时"
			}
		}
		if t.Text != "" {
			w += " → " + t.Text
		}
		out = append(out, w)
	}
	return strings.Join(out, "；")
}

// eventWords are the events as the agents are told them.
var eventWords = map[string]string{"join": "a member joins"}

// ruleWords says one entry of an on as the agents are told it, without its words:
// any member saying "小克", what the panel or Iridium says, a member joins, at "0 9 * * *", /standup.
func (s *Server) ruleWords(t api.Trigger) string {
	switch {
	case t.Command != "":
		return "/" + t.Command
	case t.Cron != "":
		return fmt.Sprintf("at %q", t.Cron)
	case len(t.Event) > 0:
		var evs []string
		for _, e := range t.Event {
			evs = append(evs, cmpOr(eventWords[e], e))
		}
		return strings.Join(evs, " or ")
	case t.Message != nil:
		var from []string
		for _, e := range t.Message.From {
			from = append(from, s.senderWords(e, false))
		}
		who := strings.Join(from, " or ")
		if len(t.Message.Words) > 0 {
			return cmpOr(who, "anyone") + fmt.Sprintf(" saying %q", strings.Join(t.Message.Words, `" or "`))
		}
		if who == "" {
			return "any message"
		}
		return "what " + who + " says"
	}
	return ""
}

// triggerWords says an on as the agents are told it, each entry with what it asks: "" for none.
func (s *Server) triggerWords(on []api.Trigger) string {
	var out []string
	for _, t := range on {
		w := s.ruleWords(t)
		if t.Text != "" {
			w += " → " + t.Text
		}
		out = append(out, w)
	}
	return strings.Join(out, "; ")
}
