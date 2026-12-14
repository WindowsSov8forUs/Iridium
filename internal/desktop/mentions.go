package desktop

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/kumoSleeping/iridium/internal/api"
)

// A first snapshot is the unread backlog. Watermarks survive stream reconnects, including
// mentions consumed while the user was in the channel or had notifications muted.
type mentionHistory struct {
	sync.Mutex
	servers map[string]map[string]int64
}

func (h *mentionHistory) observe(address string, items []api.SideMention) []api.SideMention {
	h.Lock()
	defer h.Unlock()
	if h.servers == nil {
		h.servers = map[string]map[string]int64{}
	}
	marks, known := h.servers[address]
	if !known {
		marks = map[string]int64{}
		h.servers[address] = marks
	}
	var fresh []api.SideMention
	for _, m := range items {
		if m.Channel == "" || m.Seq <= marks[m.Channel] {
			continue
		}
		marks[m.Channel] = m.Seq
		if known {
			fresh = append(fresh, m)
		}
	}
	return fresh
}

func (h *mentionHistory) forget(address string) {
	h.Lock()
	defer h.Unlock()
	delete(h.servers, address)
}

type mentionTarget struct {
	Server  string
	Channel string
	Seq     int64
}

const mentionPrefix = "ir-mention."

func (t mentionTarget) id() string {
	b, _ := json.Marshal(t)
	return mentionPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func (u *ui) openNotification(id string) {
	raw, ok := strings.CutPrefix(id, mentionPrefix)
	if !ok {
		return
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	var target mentionTarget
	if err != nil || json.Unmarshal(b, &target) != nil || target.Seq <= 0 || target.Channel == "" {
		return
	}
	cfg, _ := loadConfig()
	if cfg.server(target.Server) != nil {
		u.openRowAt(target.Server, target.Channel, "", target.Seq)
	}
}

func (u *ui) focusedChannel(server, channel string) bool {
	w := mygo.FocusedWindow()
	if w == nil {
		return false
	}
	u.mu.Lock()
	main := u.main
	var p *mygo.Page
	if main != nil && w == main.win {
		if main.shown == server && main.panes[server] != nil {
			p = main.panes[server].page()
		}
	} else {
		for _, pn := range u.panes {
			if pn.win == w && u.shows[pn.name] == server {
				p = pn.page()
				break
			}
		}
	}
	u.mu.Unlock()
	if p == nil {
		return false
	}
	raw, err := url.Parse(p.URL())
	if err != nil {
		return false
	}
	route, _, _ := strings.Cut(raw.EscapedFragment(), "?")
	id, err := url.PathUnescape(strings.TrimPrefix(route, "/s/"))
	return err == nil && strings.HasPrefix(route, "/s/") && id == channel
}

func requestIDs(requests []api.SideRequest) []string {
	ids := make([]string, 0, len(requests))
	for _, r := range requests {
		ids = append(ids, r.ID)
	}
	return ids
}

func (u *ui) sideAlerts(address string, side api.Side) {
	cfg, _ := loadConfig()
	s := cfg.server(address)
	if s == nil {
		return
	}
	if side.Requests != nil {
		u.approvalsSaid(address, requestIDs(side.Requests))
	}
	items := u.mentions.observe(address, side.Mentions)
	if len(items) == 0 || cfg.DoNotDisturb || s.MentionReminder == "badge" || s.MentionReminder == "silent" {
		return
	}
	titles := map[string]string{}
	for _, rows := range [][]api.SideRow{side.Unread, side.Needs, side.Done, side.Favs} {
		for _, r := range rows {
			titles[r.ID] = r.Title
		}
	}
	go u.notifyMentions(address, titles, items)
}

func (u *ui) notifyMentions(address string, titles map[string]string, items []api.SideMention) {
	for _, m := range items {
		cfg, _ := loadConfig()
		s := cfg.server(address)
		if s == nil || cfg.DoNotDisturb || s.MentionReminder == "badge" || s.MentionReminder == "silent" {
			return
		}
		u.side.Lock()
		current := u.side.sides[address]
		unread := current.Up && slices.ContainsFunc(current.Side.Mentions, func(at api.SideMention) bool { return at.Channel == m.Channel && at.Seq == m.Seq })
		u.side.Unlock()
		if !unread || u.focusedChannel(address, m.Channel) {
			continue
		}
		body := strings.Join(strings.Fields(m.Text), " ")
		if m.Sender != "" {
			if body != "" {
				body = m.Sender + " · " + body
			} else {
				body = m.Sender
			}
		}
		n := mygo.NewNotification(mygo.NotificationOptions{
			ID:    mentionTarget{address, m.Channel, m.Seq}.id(),
			Title: serverName(*s) + " · " + cmp.Or(titles[m.Channel], say("未命名")),
			Body:  cmp.Or(body, say("提及")),
		})
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := n.ShowContext(ctx)
		cancel()
		if err != nil {
			appLog()("mention notification: %v", err)
		}
	}
}
