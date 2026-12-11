package store

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/search"
)

// oldEvents are the names an event entry of a subscription had before the ones of now
// (api.Events): "recv", "script" and "on" (2026-11-23) are "wake", "people" is "join".
var oldEvents = map[string]string{"recv": "wake", "script": "wake", "on": "wake", "people": "join"}

// eventsNow is the subscriptions raw (api.Trigger, as JSON) with their events named as now,
// each once; changed false when they are so already, or raw is no list of them.
func eventsNow(raw string) (string, bool) {
	var on []api.Trigger
	if json.Unmarshal([]byte(raw), &on) != nil {
		return raw, false
	}
	changed := false
	for i, t := range on {
		if len(t.Event) == 0 {
			continue
		}
		var evs []string
		for _, e := range t.Event {
			n := strings.TrimSpace(e)
			if now, ok := oldEvents[n]; ok {
				n = now
			}
			if n != e || slices.Contains(evs, n) {
				changed = true
			}
			if !slices.Contains(evs, n) {
				evs = append(evs, n)
			}
		}
		on[i].Event = evs
	}
	if !changed {
		return raw, false
	}
	b, err := json.Marshal(on)
	if err != nil {
		return raw, false
	}
	return string(b), true
}

// eventsOfNow names the events of every subscription kept as now (eventsNow).
func eventsOfNow(tx *sql.Tx) error { _, err := eachOn(tx, eventsNow); return err }

// eachOn puts each subscription list kept (api.Trigger, as JSON) as now says it (changed false:
// as it is): the agents' (channel_members), the scripts' (channel_scripts), and those of the
// agents a channel archived (meta "archived:<channel>/<member>": {"on": …}). n: how many changed.
func eachOn(tx *sql.Tx, now func(raw string) (string, bool)) (n int, err error) {
	rewrite := func(sel, upd string) error {
		rows, err := tx.Query(sel)
		if err != nil {
			return err
		}
		type change struct {
			raw  string
			keys []any
		}
		var todo []change
		for rows.Next() {
			var a, b, raw string
			if err := rows.Scan(&a, &b, &raw); err != nil {
				rows.Close()
				return err
			}
			if v, ok := now(raw); ok {
				todo = append(todo, change{v, []any{a, b}})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, c := range todo {
			if _, err := tx.Exec(upd, append([]any{c.raw}, c.keys...)...); err != nil {
				return err
			}
		}
		n += len(todo)
		return nil
	}
	if err := rewrite(`SELECT channel, member, triggers FROM channel_members WHERE member LIKE 'agent:%' OR member LIKE '%/agent:%'`,
		`UPDATE channel_members SET triggers = ? WHERE channel = ? AND member = ?`); err != nil {
		return n, err
	}
	if err := rewrite(`SELECT channel, name, triggers FROM channel_scripts`,
		`UPDATE channel_scripts SET triggers = ? WHERE channel = ? AND name = ?`); err != nil {
		return n, err
	}
	// An archived agent's: its "on" within the value, the rest as it is.
	rows, err := tx.Query(`SELECT key, value FROM meta WHERE key LIKE 'archived:%' AND value != ''`)
	if err != nil {
		return n, err
	}
	kept := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return n, err
		}
		kept[k] = v
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return n, err
	}
	for k, v := range kept {
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(v), &obj) != nil || obj["on"] == nil {
			continue
		}
		on, ok := now(string(obj["on"]))
		if !ok {
			continue
		}
		obj["on"] = json.RawMessage(on)
		b, err := json.Marshal(obj)
		if err != nil {
			return n, err
		}
		if _, err := tx.Exec(`UPDATE meta SET value = ? WHERE key = ?`, string(b), k); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// fromRenamed is the subscriptions raw (api.Trigger, as JSON) with old among a message's senders
// now instead, each once; changed false when none had old, or raw is no list of them.
func fromRenamed(raw, old, now string) (string, bool) {
	var on []api.Trigger
	if json.Unmarshal([]byte(raw), &on) != nil {
		return raw, false
	}
	changed := false
	for _, t := range on {
		if t.Message == nil || !slices.Contains(t.Message.From, old) {
			continue
		}
		changed = true
		var from []string
		for _, e := range t.Message.From {
			if e == old {
				e = now
			}
			if !slices.Contains(from, e) {
				from = append(from, e)
			}
		}
		t.Message.From = from
	}
	if !changed {
		return raw, false
	}
	b, err := json.Marshal(on)
	if err != nil {
		return raw, false
	}
	return string(b), true
}

// FromRenamed puts now where old is among the senders of a message subscription, in every
// subscription list kept (the agents', the scripts', the archived agents'); n: how many lists.
func (s *Store) FromRenamed(old, now string) (n int, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if n, err = eachOn(tx, func(raw string) (string, bool) { return fromRenamed(raw, old, now) }); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

// trimWords are the event entries of a subscription there are no more (kumo, 2026-12-07: an
// agent's on is message, cron and join; a command's command too), as a line of the channel
// says them; their names of before too.
var trimWords = map[string]string{"leave": "成员移出时", "rename": "改名时", "wake": "唤醒变更时", "recv": "唤醒变更时", "script": "唤醒变更时", "on": "唤醒变更时", "error": "出错时", "ask": "提问时"}

// trimmed is the subscriptions raw (api.Trigger, as JSON) without what there is no more: the
// events but join (and its old name people, as join), a command on an agent; what went, as a
// line of the channel says it ("成员移出时"), each once; none when nothing did, or raw is no
// list of them.
func trimmed(raw string, agent bool) (string, []string) {
	var on []api.Trigger
	if json.Unmarshal([]byte(raw), &on) != nil {
		return raw, nil
	}
	var gone []string
	drop := func(w string) {
		if !slices.Contains(gone, w) {
			gone = append(gone, w)
		}
	}
	out := make([]api.Trigger, 0, len(on))
	for _, t := range on {
		if agent && t.Command != "" {
			drop("发送 /" + t.Command + " 时")
			continue
		}
		if len(t.Event) > 0 {
			var evs []string
			for _, e := range t.Event {
				switch n := strings.TrimSpace(e); n {
				case "join", "people":
					if !slices.Contains(evs, "join") {
						evs = append(evs, "join")
					}
				default:
					drop(cmp.Or(trimWords[n], n+"时"))
				}
			}
			if len(evs) == 0 {
				continue
			}
			t.Event = evs
		}
		out = append(out, t)
	}
	if len(gone) == 0 {
		return raw, nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return raw, nil
	}
	return string(b), gone
}

// onTrimmed (migration 73) drops from every subscription kept what there is no more (trimmed):
// the agents' (channel_members), the scripts' (channel_scripts), the archived agents' (meta
// "archived:<channel>/<member>": {"on": …}). Each channel that lost some is told so in a line
// of its own (kind event, "on-trim", by no one), what each lost.
func onTrimmed(tx *sql.Tx) error {
	type change struct {
		upd  string
		args []any
	}
	var todo []change
	lost := map[string][]string{} // by channel: "@nick 成员移出时、出错时"
	var chans []string
	tell := func(ch, who string, gone []string) {
		if _, ok := lost[ch]; !ok {
			chans = append(chans, ch)
		}
		if !strings.HasSuffix(who, "」") {
			who += " "
		}
		lost[ch] = append(lost[ch], who+strings.Join(gone, "、"))
	}
	agentNick := func(member, nick, name string) string {
		id := strings.TrimPrefix(member, "agent:")
		if len(id) > 8 {
			id = id[:8]
		}
		return "@" + cmp.Or(nick, name, id)
	}
	rows, err := tx.Query(`SELECT m.channel, m.member, m.triggers, m.nick, COALESCE(n.name, '') FROM channel_members m
		LEFT JOIN agent_names n ON n.session = substr(m.member, 7)
		WHERE m.member LIKE 'agent:%' ORDER BY m.channel, m.joined_at, m.member`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var ch, member, raw, nick, name string
		if err := rows.Scan(&ch, &member, &raw, &nick, &name); err != nil {
			rows.Close()
			return err
		}
		if now, gone := trimmed(raw, true); gone != nil {
			todo = append(todo, change{`UPDATE channel_members SET triggers = ? WHERE channel = ? AND member = ?`, []any{now, ch, member}})
			tell(ch, agentNick(member, nick, name), gone)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = tx.Query(`SELECT channel, name, triggers FROM channel_scripts ORDER BY channel, name`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var ch, name, raw string
		if err := rows.Scan(&ch, &name, &raw); err != nil {
			rows.Close()
			return err
		}
		if now, gone := trimmed(raw, false); gone != nil {
			todo = append(todo, change{`UPDATE channel_scripts SET triggers = ? WHERE channel = ? AND name = ?`, []any{now, ch, name}})
			tell(ch, "命令「"+name+"」", gone)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = tx.Query(`SELECT key, value FROM meta WHERE key LIKE 'archived:%' AND value != '' ORDER BY key`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return err
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(v), &obj) != nil || obj["on"] == nil {
			continue
		}
		now, gone := trimmed(string(obj["on"]), true)
		if gone == nil {
			continue
		}
		obj["on"] = json.RawMessage(now)
		b, err := json.Marshal(obj)
		if err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, change{`UPDATE meta SET value = ? WHERE key = ?`, []any{string(b), k}})
		ch, member, _ := strings.Cut(strings.TrimPrefix(k, "archived:"), "/")
		var nick string
		_ = json.Unmarshal(obj["nick"], &nick)
		tell(ch, agentNick(member, nick, ""), gone)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range todo {
		if _, err := tx.Exec(c.upd, c.args...); err != nil {
			return err
		}
	}
	at := now()
	for _, ch := range chans {
		text := "已去掉不再支持的唤醒：" + strings.Join(lost[ch], "；")
		var seq int64
		if err := tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) + 1 FROM channel_messages WHERE channel = ?`, ch).Scan(&seq); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO channel_messages (`+messageCols+`) VALUES (?, ?, '', '', 'event', ?, ?, '', '', 0, ?, 0, 0)`,
			ch, seq, text, `{"event":{"type":"on-trim"}}`, at)
		if err != nil {
			return err
		}
		if id, err := res.LastInsertId(); err == nil {
			if _, err := tx.Exec(`INSERT INTO channel_fts (rowid, terms) VALUES (?, ?)`, id, search.Terms(text)); err != nil {
				return err
			}
		}
	}
	return nil
}
