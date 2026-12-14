package agent

import (
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// An account's quota windows kept across reads. Claude's get_usage now and then answers with only
// some of the windows: when Anthropic's usage endpoint fails, the CLI answers from the rate-limit
// headers of its last reply (the 5-hour and 7-day windows those carried, the per-model one not
// always) or from a snapshot it kept, without its list of limits (Usage.Partial). A window such a
// read lacks is kept as last read, marked Cached; a read with the list is the whole set.

// QuotaKeep is how long a window the reads lack is kept when the plan is not told (no plan to
// compare) or the window has no reset time.
const QuotaKeep = 6 * time.Hour

// sameWindow: two reads of a window whose reset times are this close read the same span of it.
const sameWindow = 10 * time.Minute

// MergeQuota is what is kept of an account's quota after a read: read is the new one (its windows,
// plan, balance), partial says whether its windows may be fewer than the account has, was what was
// kept (nil: none). note is a line for the log when the plan changed.
//
//   - The plan told by both (PlanType, else Plan) and changed: the read alone, nothing kept.
//   - A whole read: as read; a window not in it is not there any more.
//   - A partial read: each window in it as read, but one whose span is the same as kept with a
//     lower percent (older: a window's use only grows in its span) stays as kept; a window it
//     lacks stays as kept, Cached. Then SettleQuota.
func MergeQuota(was *api.AgentQuota, read api.AgentQuota, partial bool, now time.Time) (q api.AgentQuota, note string) {
	t := now.UnixMilli()
	read.At = t
	if read.Windows != nil {
		ws := make([]api.QuotaWindow, len(read.Windows))
		for i, w := range read.Windows {
			w.At, w.Cached = t, false
			ws[i] = w
		}
		read.Windows = ws
	}
	if was == nil {
		return read, ""
	}
	if changed, from, to := planChanged(*was, read); changed {
		return read, "plan " + from + " → " + to + ": the windows kept are dropped"
	}
	if read.PlanType == "" {
		read.PlanType = was.PlanType
	}
	if read.Plan == "" {
		read.Plan = was.Plan
	}
	if !partial {
		return read, ""
	}
	key := func(w api.QuotaWindow) string { return w.Group + "\x00" + w.Model }
	got := map[string]api.QuotaWindow{}
	for _, w := range read.Windows {
		got[key(w)] = w
	}
	out := make([]api.QuotaWindow, 0, len(was.Windows)+len(read.Windows))
	kept := map[string]bool{}
	for _, w := range was.Windows {
		k := key(w)
		kept[k] = true
		r, ok := got[k]
		if ok && !(abs(r.ResetsAt-w.ResetsAt) <= sameWindow.Milliseconds() && r.Percent < w.Percent) {
			out = append(out, r)
			continue
		}
		w.Cached = true
		out = append(out, w)
	}
	for _, w := range read.Windows {
		if !kept[key(w)] {
			out = append(out, w)
		}
	}
	read.Windows = SettleQuota(out, read.PlanType != "" || read.Plan != "", now)
	return read, ""
}

// SettleQuota returns a copy as of now. A reset ends the span even if there
// has been no further read. Keep a known plan's window at zero until its next
// reading. QuotaKeep applies only to windows missing from a later read.
func SettleQuota(windows []api.QuotaWindow, planKnown bool, now time.Time) []api.QuotaWindow {
	if windows == nil {
		return nil
	}
	t := now.UnixMilli()
	out := make([]api.QuotaWindow, 0, len(windows))
	for _, w := range windows {
		if w.Cached && (!planKnown || w.ResetsAt == 0) && t-w.At > QuotaKeep.Milliseconds() {
			continue
		}
		if w.ResetsAt != 0 && w.ResetsAt <= t {
			if !planKnown {
				continue
			}
			w.Percent = 0
		}
		out = append(out, w)
	}
	return out
}

// planChanged says whether the plan of a read differs from the one kept: by PlanType where both
// tell it, else by Plan.
func planChanged(was, read api.AgentQuota) (changed bool, from, to string) {
	switch {
	case was.PlanType != "" && read.PlanType != "":
		return was.PlanType != read.PlanType, was.PlanType, read.PlanType
	case was.Plan != "" && read.Plan != "":
		return was.Plan != read.Plan, was.Plan, read.Plan
	}
	return false, "", ""
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}
