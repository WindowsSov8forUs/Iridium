package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/api"
)

// testdata/usage: get_usage answers (session and behaviors left out) in the shapes Claude Code
// 2.1.337 gave on a Max account, values made up. whole: the usage endpoint's answer, its list of
// limits. headers: the endpoint failed, answered from the last reply's rate-limit headers
// (five_hour, seven_day, model_scoped; no limits); headers-weekly: only seven_day in them.
// snapshot: answered from the snapshot the CLI kept, older. unavailable: rate_limits_available
// false (a process whose login went stale). pro: whole, a Pro plan's.
func usageFixture(t *testing.T, name string) *agent.Usage {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "usage", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	u, err := parseUsage(b)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// windows says windows as "group/model percent [cached]", in order.
func windows(ws []api.QuotaWindow) string {
	var out []string
	for _, w := range ws {
		s := fmt.Sprintf("%s/%s %g", w.Group, w.Model, w.Percent)
		if w.Cached {
			s += " cached"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func TestParseUsageShapes(t *testing.T) {
	for _, c := range []struct {
		name, windows string
		partial       bool
		plan          string
	}{
		{"whole", "session/ 20, weekly/ 60, weekly/Fable 40", false, "max"},
		{"headers", "session/ 25, weekly/ 61, weekly/Fable 41", true, "max"},
		{"headers-weekly", "weekly/ 62", true, "max"},
		{"snapshot", "session/ 18, weekly/ 58, weekly/Fable 38", true, "max"},
		{"unavailable", "", false, ""},
		{"pro", "session/ 5, weekly/ 10", false, "pro"},
	} {
		u := usageFixture(t, c.name)
		if got := windows(u.Windows); got != c.windows || u.Partial != c.partial || u.Plan != c.plan {
			t.Errorf("%s: %q partial %v plan %q", c.name, got, u.Partial, u.Plan)
		}
	}
}

// Reads one after another, kept as the session layer keeps them (agent.MergeQuota): a read
// lacking a window keeps it from the one before, marked; a later read has it again; an older
// read (the snapshot) takes no window back; a window whose reset passed is at 0%; a whole read
// of another plan keeps nothing of the old one.
func TestQuotaReadsKept(t *testing.T) {
	start := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	var kept *api.AgentQuota
	read := func(name string, at time.Time) api.AgentQuota {
		t.Helper()
		u := usageFixture(t, name)
		if len(u.Windows) == 0 {
			return *kept // nothing read: nothing kept anew (refreshQuota)
		}
		q, _ := agent.MergeQuota(kept, api.AgentQuota{Agent: api.AgentClaude, Account: "user@example.com", Plan: "Claude Max", PlanType: u.Plan, Windows: u.Windows}, u.Partial, at)
		kept = &q
		return q
	}
	q := read("whole", start)
	if got := windows(q.Windows); got != "session/ 20, weekly/ 60, weekly/Fable 40" {
		t.Fatalf("whole: %s", got)
	}

	// Only the 7-day window: the others kept, as read at the start.
	q = read("headers-weekly", start.Add(time.Minute))
	if got := windows(q.Windows); got != "session/ 20 cached, weekly/ 62, weekly/Fable 40 cached" {
		t.Fatalf("headers-weekly: %s", got)
	}
	if q.Windows[0].At != start.UnixMilli() || q.Windows[1].At != start.Add(time.Minute).UnixMilli() {
		t.Errorf("read times %+v", q.Windows)
	}
	if q, _ := agent.MergeQuota(kept, api.AgentQuota{}, false, start); q.Windows != nil {
		t.Error("a balance's read keeps windows")
	}

	// The headers again with all three: the 5-hour and Fable's read anew; the 7-day one at 61
	// in the same span is older than the 62 kept.
	q = read("headers", start.Add(2*time.Minute))
	if got := windows(q.Windows); got != "session/ 25, weekly/ 62 cached, weekly/Fable 41" {
		t.Fatalf("headers: %s", got)
	}

	// The CLI's older snapshot takes nothing back.
	q = read("snapshot", start.Add(3*time.Minute))
	if got := windows(q.Windows); got != "session/ 25 cached, weekly/ 62 cached, weekly/Fable 41 cached" {
		t.Fatalf("snapshot: %s", got)
	}

	// No windows read (a stale login's process): nothing changes.
	q = read("unavailable", start.Add(4*time.Minute))
	if got := windows(q.Windows); got != "session/ 25 cached, weekly/ 62 cached, weekly/Fable 41 cached" {
		t.Fatalf("unavailable: %s", got)
	}

	// After the 5-hour window's reset (11:00), a read without it: at 0%, still marked.
	q = read("headers-weekly", time.Date(2026, 11, 24, 11, 30, 0, 0, time.UTC))
	if got := windows(q.Windows); got != "session/ 0 cached, weekly/ 62, weekly/Fable 41 cached" {
		t.Fatalf("reset: %s", got)
	}

	// The whole read again: as it says.
	q = read("whole", start.Add(4*time.Hour))
	if got := windows(q.Windows); got != "session/ 20, weekly/ 60, weekly/Fable 40" {
		t.Fatalf("whole again: %s", got)
	}

	// A Pro plan now: nothing of Max's kept.
	q = read("pro", start.Add(5*time.Hour))
	if got := windows(q.Windows); got != "session/ 5, weekly/ 10" || q.PlanType != "pro" {
		t.Fatalf("pro: %s %q", got, q.PlanType)
	}
}

// A resumed process may be taken up in its first turn. Its log starts with
// the previous process's spend, and subsequent quota reads include work in flight.
func TestFirstTurnAcrossRestart(t *testing.T) {
	for _, initial := range []bool{true, false} {
		h := &harness{t: t}
		d := New(Options{Emit: h.record, Logf: t.Logf})
		d.Attach(func([]byte) error { return nil }, 2)
		if initial {
			d.Feed([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"old-2","response":{"session":{"model_usage":{"opus":{"inputTokens":100,"costUSD":1}}}}}}`), true)
		}
		d.Feed([]byte(`{"type":"system","subtype":"session_state_changed","state":"running"}`), true)
		d.Feed([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"new-2","response":{"session":{"model_usage":{"opus":{"inputTokens":125,"costUSD":1.25}}}}}}`), false)
		d.Feed([]byte(`{"type":"result","usage":{"input_tokens":50},"modelUsage":{"opus":{"inputTokens":150,"costUSD":1.5},"haiku":{"outputTokens":5,"costUSD":0.01}}}`), false)
		turns := find[agent.TurnUsage](h)
		if len(turns) != 1 || turns[0].Total == nil {
			t.Fatalf("turns: %+v", turns)
		}
		u := turns[0]
		if !initial {
			if u.Before != nil || u.Tokens.Input != 50 {
				t.Errorf("no initial reading: %+v", u)
			}
			continue
		}
		delta := u.Total.Since(u.Before)
		if delta["opus"].Input != 50 || delta["opus"].CostUSD != 0.5 || delta["haiku"].Output != 5 || delta["haiku"].CostUSD != 0.01 {
			t.Errorf("first turn: %+v", delta)
		}
	}
}
