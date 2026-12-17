package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

func (s *Server) quota(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Query().Get("scope") {
	case "", "agents":
		reply(w, http.StatusOK, s.m.Quota())
		return
	case "used":
	default:
		fail(w, http.StatusBadRequest, "scope is agents or used")
		return
	}

	_, offset, err := usageClock(r)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	out := s.m.Quota()
	err = s.countOtherTokens(r.Context(), &out, time.Now().In(time.FixedZone("", offset)), func(terminal, _ string) bool {
		return s.ownUsage(terminal)
	})
	if err != nil {
		s.error(w, r, err)
		return
	}
	apps := s.linkedNodes(nil)
	got := readPeers(r.Context(), s, apps, func(rm *sessions.Remote) bool { return rm.Has("PeerQuota") }, func(ctx context.Context, rm *sessions.Remote) (api.Quota, error) {
		return rm.PeerQuota(ctx, offset)
	})
	for i, q := range got {
		if q != nil {
			for _, agent := range q.Agents {
				agent.Node = apps[i]
				out.Agents = append(out.Agents, agent)
			}
		}
	}
	reply(w, http.StatusOK, out)
}

// quotaStart is the start of the first usage bucket that overlaps the window. The page has
// 24 hourly buckets or seven calendar days, including today (usageOf and usagequota.tsx).
func quotaStart(w api.QuotaWindow, now time.Time) (int64, bool) {
	end := time.UnixMilli(max(now.UnixMilli(), w.ResetsAt)).In(now.Location())
	switch w.Group {
	case "session":
		t := end.Add(-5 * time.Hour)
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, t.Location()).UnixMilli(), true
	case "weekly":
		t := end.Add(-7 * 24 * time.Hour)
		start := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
		first := time.Date(now.Year(), now.Month(), now.Day()-6, 0, 0, 0, 0, now.Location())
		return max(start.UnixMilli(), first.UnixMilli()), true
	default:
		return 0, false
	}
}

// quotaModel folds model names the same way as the UI's window matcher.
func quotaModel(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToLower(s))
}

// countOtherTokens annotates a fresh quota snapshot. The source predicate is the same one that
// selects this viewer's usage; only its complement contributes to the anonymous share.
func (s *Server) countOtherTokens(ctx context.Context, q *api.Quota, now time.Time, belongs func(terminal, via string) bool) error {
	type window struct {
		w        *api.QuotaWindow
		start    int64
		provider string
		models   []string
	}
	windows := make(map[string][]window)
	first := now.UnixMilli()
	for _, agent := range q.Agents {
		for i := range agent.Windows {
			w := &agent.Windows[i]
			start, ok := quotaStart(*w, now)
			if !ok || start > now.UnixMilli() {
				continue
			}
			entry := window{w: w, start: start, provider: agent.Provider}
			for model := range strings.SplitSeq(w.Model, " · ") {
				if m := quotaModel(model); m != "" {
					entry.models = append(entry.models, m)
				}
			}
			windows[string(agent.Agent)] = append(windows[string(agent.Agent)], entry)
			first = min(first, start)
		}
	}
	if len(windows) == 0 {
		return nil
	}
	rows, err := s.st.QuotaUsageBetween(ctx, first, now.UnixMilli())
	if err != nil {
		return err
	}
	for _, r := range rows {
		ws := windows[r.Agent]
		if len(ws) == 0 || r.Tokens <= 0 || belongs(r.Terminal, r.Via) {
			continue
		}
		for _, entry := range ws {
			if r.At < entry.start {
				continue
			}
			model := r.Model
			if entry.provider != "" {
				var ok bool
				model, ok = strings.CutPrefix(model, entry.provider+"/")
				if !ok {
					continue
				}
			}
			model = quotaModel(model)
			matches := entry.w.Model == ""
			for _, name := range entry.models {
				if strings.Contains(model, name) {
					matches = true
					break
				}
			}
			if matches {
				entry.w.OtherTokens += r.Tokens
			}
		}
	}
	return nil
}
