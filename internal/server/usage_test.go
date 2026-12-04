package server

import (
	"fmt"
	"math"
	"os"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/pricing"
	"github.com/kumoSleeping/iridium/internal/store"
)

// GET /v1/internal/usage: by day, terminal, agent and model; everyone's for 本机 and panels, a channel's
// own for a channel, which may not ask for another's.
func TestUsage(t *testing.T) {
	t.Parallel()
	l := start(t)
	var tok api.Token
	tok = l.newApp("bot")
	bot, botID := tok.Token, tok.App.ID
	st := l.s.st
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	cost := 0.5
	for _, u := range []store.Usage{
		{At: now.UnixMilli(), Terminal: "local", Session: "a", Agent: "claude", Model: "haiku", Input: 10, Output: 20, CacheRead: 30, CacheWrite: 40, CostUSD: &cost},
		{At: now.UnixMilli(), Terminal: "local", Session: "a", Agent: "claude", Model: "haiku", Input: 1, Output: 2, CostUSD: &cost},
		{At: yesterday.UnixMilli(), Terminal: botID, Session: "b", Agent: "pi", Model: "flash", Input: 100},
		{At: now.AddDate(0, 0, -40).UnixMilli(), Terminal: botID, Session: "b", Agent: "pi", Model: "flash", Input: 999},
		{At: now.UnixMilli(), Terminal: "", Session: "c", Agent: "codex", Model: "luna", Output: 5},
	} {
		if err := st.AddUsage(u); err != nil {
			t.Fatal(err)
		}
	}
	var all api.Usage
	l.want(200, "socket", "GET", "/v1/internal/usage", nil, &all)
	if len(all.Days) != 7 || all.Days[6] != now.Format(time.DateOnly) || all.Days[5] != yesterday.Format(time.DateOnly) {
		t.Fatalf("days: %v", all.Days)
	}
	if len(all.Rows) != 3 {
		t.Fatalf("rows: %+v", all.Rows)
	}
	var mine *api.UsageRow
	for i, r := range all.Rows {
		if r.Terminal == "local" {
			mine = &all.Rows[i]
		}
	}
	if mine == nil || mine.Turns != 2 || mine.Input != 11 || mine.Output != 22 || mine.CacheRead != 30 || mine.CostUSD != 1 || mine.Agent != api.AgentClaude || mine.Day != all.Days[6] {
		t.Fatalf("本机's row: %+v", mine)
	}
	if all.Terminals[botID].Name != "bot" || !all.Terminals["local"].Host {
		t.Fatalf("terminals: %+v", all.Terminals)
	}
	var long api.Usage
	l.want(200, "socket", "GET", "/v1/internal/usage?days=60&terminal=bot", nil, &long)
	if len(long.Days) != 60 || len(long.Rows) != 2 || long.Rows[0].Input != 999 {
		t.Fatalf("bot's 60 days: %+v", long.Rows)
	}
	// By hour: the last 24, this hour last; yesterday's row (24h ago) is before the first.
	var hours api.Usage
	l.want(200, "socket", "GET", "/v1/internal/usage?days=1&by=hour", nil, &hours)
	if len(hours.Days) != 24 || hours.Days[23] != now.Format("2006-01-02T15") {
		t.Fatalf("hours: %v", hours.Days)
	}
	if len(hours.Rows) != 2 || hours.Rows[0].Day != hours.Days[23] {
		t.Fatalf("hours' rows: %+v", hours.Rows)
	}
	// By weekday and hour: today's rows at today's weekday and this hour.
	var heat api.Usage
	l.want(200, "socket", "GET", "/v1/internal/usage?by=weekhour", nil, &heat)
	wd := int(now.Weekday())
	if wd == 0 {
		wd = 7
	}
	if len(heat.Days) != 7 || len(heat.Rows) != 3 {
		t.Fatalf("heat: %+v", heat)
	}
	for _, r := range heat.Rows {
		if r.Terminal == "local" && r.Day != fmt.Sprintf("%dT%02d", wd, now.Hour()) {
			t.Fatalf("heat's row: %+v", r)
		}
	}

	// A channel: its own, asked or not; not 本机's.
	var own api.Usage
	l.want(200, bot, "GET", "/v1/internal/usage", nil, &own)
	if len(own.Rows) != 1 || own.Rows[0].Terminal != botID || own.Rows[0].Input != 100 {
		t.Fatalf("the channel's own: %+v", own.Rows)
	}
	l.want(200, bot, "GET", "/v1/internal/usage?terminal=me", nil, &own)
	if len(own.Rows) != 1 {
		t.Fatalf("me: %+v", own.Rows)
	}
	l.want(200, bot, "GET", "/v1/internal/usage?app=me", nil, &own) // terminal= is its name before 0.2
	if len(own.Rows) != 1 {
		t.Fatalf("app=me: %+v", own.Rows)
	}
	l.want(403, bot, "GET", "/v1/internal/usage?app=local", nil, nil)
	l.want(403, bot, "GET", "/v1/internal/usage?terminal=local", nil, nil)
	l.want(422, "socket", "GET", "/v1/internal/usage?app=nobody", nil, nil)
	l.want(400, "socket", "GET", "/v1/internal/usage?days=0", nil, nil)
	// At a computer: only its sessions' turns; none of these sessions is hosted at bot's.
	var at api.Usage
	l.want(200, "socket", "GET", "/v1/internal/usage?machine=bot", nil, &at)
	if len(at.Rows) != 0 {
		t.Fatalf("at bot's computer: %+v", at.Rows)
	}
	l.want(422, "socket", "GET", "/v1/internal/usage?machine=nobody", nil, nil)
	// A turn that ran there says so in its row, and is the computer's alone.
	if err := st.AddUsage(store.Usage{At: now.UnixMilli(), Terminal: "local", Session: "d", Machine: botID, Agent: "claude", Model: "haiku", Input: 3}); err != nil {
		t.Fatal(err)
	}
	l.want(200, "socket", "GET", "/v1/internal/usage?machine=bot", nil, &at)
	if len(at.Rows) != 1 || at.Rows[0].Machine != botID || at.Rows[0].Input != 3 || at.Terminals[botID].Name != "bot" {
		t.Fatalf("at bot's computer: %+v", at)
	}
	var here api.Usage
	l.want(200, "socket", "GET", "/v1/internal/usage?machine=local", nil, &here)
	if len(here.Rows) != 3 {
		t.Fatalf("at this computer: %+v", here.Rows)
	}
	for _, r := range here.Rows {
		if r.Machine != "" {
			t.Fatalf("at this computer, another's: %+v", r)
		}
	}

	// Counted to another: the host's and no one's rows become the app's; a person who manages only.
	l.want(403, bot, "POST", "/v1/internal/usage/reassign", api.UsageMove{From: []string{"local"}, To: "me"}, nil)
	l.want(400, "socket", "POST", "/v1/internal/usage/reassign", api.UsageMove{From: []string{"local"}, To: "nobody"}, nil)
	l.want(400, "socket", "POST", "/v1/internal/usage/reassign", api.UsageMove{From: []string{botID}, To: "bot"}, nil)
	var moved api.UsageMoved
	l.want(200, "socket", "POST", "/v1/internal/usage/reassign", api.UsageMove{From: []string{"local", "", api.SourceIridium}, To: "bot"}, &moved)
	if moved.Moved != 4 {
		t.Fatalf("moved: %+v", moved)
	}
	var after api.Usage
	l.want(200, "socket", "GET", "/v1/internal/usage", nil, &after)
	for _, r := range after.Rows {
		if r.Terminal != botID {
			t.Fatalf("a row still another's: %+v", r)
		}
	}
}

// A row the agent gave no cost (or 0) is priced at its maker's list price; one it priced keeps it.
func TestUsagePriced(t *testing.T) {
	t.Parallel()
	l := start(t)
	f, err := os.Open("../pricing/testdata/api.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if l.s.Prices, err = pricing.Read(f); err != nil {
		t.Fatal(err)
	}
	zero, own := 0.0, 0.5
	now := time.Now().UnixMilli()
	for _, u := range []store.Usage{
		{At: now, Terminal: "local", Session: "a", Agent: "dsh", Model: "mistral/deepseek-v4-1-flash-1017", Input: 1_000_000, CacheRead: 10_000_000},
		{At: now, Terminal: "local", Session: "b", Agent: "pi", Model: "opencode-go/deepseek-flash", Output: 1_000_000, CostUSD: &zero},
		{At: now, Terminal: "local", Session: "c", Agent: "claude", Model: "claude-opus-5-5", Input: 1_000_000, CostUSD: &own},
		{At: now, Terminal: "local", Session: "d", Agent: "codex", Model: "who-knows", Input: 1_000_000},
	} {
		if err := l.s.st.AddUsage(u); err != nil {
			t.Fatal(err)
		}
	}
	var u api.Usage
	l.want(200, "socket", "GET", "/v1/internal/usage", nil, &u)
	want := map[string]float64{"mistral/deepseek-v4-1-flash-1017": 0.15 + 0.03, "opencode-go/deepseek-flash": 0.6, "claude-opus-5-5": 0.5, "who-knows": 0}
	for _, r := range u.Rows {
		if math.Abs(r.CostUSD-want[r.Model]) > 1e-9 {
			t.Errorf("%s: $%v, want $%v", r.Model, r.CostUSD, want[r.Model])
		}
	}
}

// Usage by what it came by (kumo, 2026-12-03: 经哪台电脑来的): a login of an app is counted as
// "<app>/<login>", named as the app has it, the app its via; asked for, an app's own takes in what
// came by it. The turn's origin says both (Owner).
func TestUsageVia(t *testing.T) {
	t.Parallel()
	l := start(t)
	tok := l.newApp("bot")
	bot, botID := tok.Token, tok.App.ID
	st := l.s.st
	if _, err := st.AddApprovedLogin(botID, "u1", "Uno", time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	for _, u := range []store.Usage{
		{At: now, Terminal: "local", Session: "a", Agent: "claude", Model: "haiku", Input: 1},
		{At: now, Terminal: botID + "/u1", Via: botID, Session: "b", Agent: "claude", Model: "haiku", Input: 2},
		{At: now, Terminal: "local", Via: botID, Session: "c", Agent: "claude", Model: "haiku", Input: 4},
	} {
		if err := st.AddUsage(u); err != nil {
			t.Fatal(err)
		}
	}
	var all api.Usage
	l.want(200, "socket", "GET", "/v1/internal/usage", nil, &all)
	if len(all.Rows) != 3 {
		t.Fatalf("rows: %+v", all.Rows)
	}
	vias := map[string]string{}
	for _, r := range all.Rows {
		vias[fmt.Sprint(r.Input)] = r.Via
	}
	if vias["1"] != "" || vias["2"] != botID || vias["4"] != botID {
		t.Fatalf("vias: %v", vias)
	}
	if w := all.Terminals[botID+"/u1"]; w.Name != "Uno" || w.App != botID {
		t.Fatalf("the app's login: %+v", w)
	}
	if all.Terminals[botID].Name != "bot" {
		t.Fatalf("the app it came by, named: %+v", all.Terminals)
	}
	var own api.Usage
	l.want(200, bot, "GET", "/v1/internal/usage", nil, &own)
	if len(own.Rows) != 2 {
		t.Fatalf("the app's own, what came by it too: %+v", own.Rows)
	}
	// Whose a turn is, and what it came by: a computer's ir as its owner; an app's login.
	l.s.turns.mu.Lock()
	l.s.turns.init()
	l.s.turns.turn["s1"] = &turnOf{base: &gate.Identity{App: gate.WebApp, Login: "kumo", Via: "pc"}}
	l.s.turns.turn["s2"] = &turnOf{base: &gate.Identity{App: botID, Login: "u1"}}
	l.s.turns.turn["s3"] = &turnOf{base: &gate.Identity{App: gate.WebApp, Login: "kumo"}}
	l.s.turns.mu.Unlock()
	for id, want := range map[string][2]string{"s1": {"kumo", "pc"}, "s2": {botID + "/u1", botID}, "s3": {"kumo", ""}} {
		if w, v := l.s.Owner(id); w != want[0] || v != want[1] {
			t.Errorf("Owner(%s) = %q, %q; want %v", id, w, v, want)
		}
	}
}
