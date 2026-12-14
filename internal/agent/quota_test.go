package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

var t0 = time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)

func ms(t time.Time) int64 { return t.UnixMilli() }

// three is an account's three windows as read at t0: 5 hours (resets at 11:00), 7 days and
// Fable's 7 days.
func three() []api.QuotaWindow {
	week := ms(t0.Add(48 * time.Hour))
	return []api.QuotaWindow{
		{Group: "session", Percent: 20, ResetsAt: ms(t0.Add(3 * time.Hour))},
		{Group: "weekly", Percent: 60, ResetsAt: week},
		{Group: "weekly", Model: "Fable", Percent: 40, ResetsAt: week},
	}
}

func names(ws []api.QuotaWindow) string {
	var out []string
	for _, w := range ws {
		s := w.Group + "/" + w.Model
		if w.Cached {
			s += "*"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

// The plan changed between two reads (by PlanType, else Plan): nothing kept, a note for the log.
func TestMergeQuotaPlanChanged(t *testing.T) {
	was, _ := MergeQuota(nil, api.AgentQuota{Plan: "Claude Max", PlanType: "max", Windows: three()}, false, t0)
	weekly := []api.QuotaWindow{{Group: "weekly", Percent: 5, ResetsAt: ms(t0.Add(7 * 24 * time.Hour))}}

	q, note := MergeQuota(&was, api.AgentQuota{Plan: "Claude Max", PlanType: "pro", Windows: weekly}, true, t0.Add(time.Minute))
	if names(q.Windows) != "weekly/" || !strings.Contains(note, "max → pro") {
		t.Errorf("plan type changed: %s, %q", names(q.Windows), note)
	}
	// Told only by the hello's plan (an older CLI's read says none).
	was.PlanType = ""
	q, note = MergeQuota(&was, api.AgentQuota{Plan: "Claude Pro", Windows: weekly}, true, t0.Add(time.Minute))
	if names(q.Windows) != "weekly/" || note == "" {
		t.Errorf("plan changed: %s, %q", names(q.Windows), note)
	}
	// The same plan: kept.
	q, note = MergeQuota(&was, api.AgentQuota{Plan: "Claude Max", Windows: weekly}, true, t0.Add(time.Minute))
	if names(q.Windows) != "session/* weekly/ weekly/Fable*" || note != "" {
		t.Errorf("same plan: %s, %q", names(q.Windows), note)
	}
}

// A whole read lacking a window says it is not there: not kept.
func TestMergeQuotaWhole(t *testing.T) {
	was, _ := MergeQuota(nil, api.AgentQuota{PlanType: "max", Windows: three()}, false, t0)
	q, _ := MergeQuota(&was, api.AgentQuota{PlanType: "max", Windows: three()[:2]}, false, t0.Add(time.Minute))
	if names(q.Windows) != "session/ weekly/" {
		t.Errorf("whole: %s", names(q.Windows))
	}
}

// No plan told by either read: a window a read lacks is kept until its reset time or QuotaKeep
// after it was read, whichever is first, then dropped.
func TestMergeQuotaPlanUnknown(t *testing.T) {
	was, _ := MergeQuota(nil, api.AgentQuota{Windows: three()}, false, t0)
	weekly := func() []api.QuotaWindow { return three()[1:2] }

	q, _ := MergeQuota(&was, api.AgentQuota{Windows: weekly()}, true, t0.Add(time.Hour))
	if names(q.Windows) != "session/* weekly/ weekly/Fable*" {
		t.Fatalf("an hour on: %s", names(q.Windows))
	}
	// 11:30: the 5-hour window's reset passed: dropped, not at 0% (the plan may have changed).
	q, _ = MergeQuota(&q, api.AgentQuota{Windows: weekly()}, true, t0.Add(3*time.Hour+30*time.Minute))
	if names(q.Windows) != "weekly/ weekly/Fable*" {
		t.Fatalf("after the reset: %s", names(q.Windows))
	}
	// QuotaKeep after Fable's was read: dropped, its reset time still ahead.
	q, _ = MergeQuota(&q, api.AgentQuota{Windows: weekly()}, true, t0.Add(QuotaKeep+time.Minute))
	if names(q.Windows) != "weekly/" {
		t.Fatalf("after QuotaKeep: %s", names(q.Windows))
	}
}

// The plan told: a window kept whose reset passed is at 0% as it is served (SettleQuota), with
// no new read; one without a reset time goes QuotaKeep after it was read.
func TestSettleQuota(t *testing.T) {
	was, _ := MergeQuota(nil, api.AgentQuota{PlanType: "max", Windows: append(three(), api.QuotaWindow{Group: "other", Percent: 7})}, false, t0)
	q, _ := MergeQuota(&was, api.AgentQuota{PlanType: "max", Windows: three()[1:2]}, true, t0.Add(time.Minute))
	ws := SettleQuota(q.Windows, true, t0.Add(4*time.Hour))
	if names(ws) != "session/* weekly/ weekly/Fable* other/*" || ws[0].Percent != 0 || ws[2].Percent != 40 {
		t.Errorf("settled: %+v", ws)
	}
	if q.Windows[0].Percent != 20 {
		t.Error("settling changed what is kept")
	}
	if ws := SettleQuota(q.Windows, true, t0.Add(QuotaKeep+time.Minute)); names(ws) != "session/* weekly/ weekly/Fable*" {
		t.Errorf("no reset time, QuotaKeep on: %s", names(ws))
	}
}

// A full read can outlive its reset without another read. Keep a still-current week
// even when an idle agent has not been queried for longer than QuotaKeep.
func TestQuotaBetweenReads(t *testing.T) {
	q, _ := MergeQuota(nil, api.AgentQuota{Windows: three()[:2]}, false, t0)
	now := t0.Add(QuotaKeep + time.Hour)
	if ws := SettleQuota(q.Windows, false, now); names(ws) != "weekly/" || ws[0].Percent != 60 {
		t.Errorf("unknown plan: %+v", ws)
	}
	if ws := SettleQuota(q.Windows, true, t0.Add(3*time.Hour)); len(ws) != 2 || ws[0].Percent != 0 || ws[1].Percent != 60 {
		t.Errorf("at reset: %+v", ws)
	}
}
