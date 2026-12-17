package server

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/sessions"
)

// home is GET /v1/internal/home (api.Home): the home page's numbers for every caller, whatever
// it may see else (kumo, 2026-12-07: 这些东西没什么不能看的): the last 7 days' tokens, the
// quota windows' use, how many computers and logins are online, the version; sums only, as the
// usage, quota, apps and update routes have them. And the logins online, by name and face alone.
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	offset := localOffset()
	if v := r.URL.Query().Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < -maxOffset || n > maxOffset {
			fail(w, http.StatusBadRequest, "offset is seconds east of UTC, -50400 to 50400")
			return
		}
		offset = n
	}
	out := api.Home{Days: []api.HomeDay{}, Quota: []api.HomeWindow{}, Version: s.updateState().Current}
	u, err := s.usedUsage(r.Context(), sessions.UsageAsk{Days: 7, Offset: offset})
	if err != nil {
		s.fault(w, r, err)
		return
	}
	sum := map[string]int64{}
	for _, x := range u.Rows {
		sum[x.Day] += x.Input + x.Output + x.CacheRead + x.CacheWrite
	}
	for _, d := range u.Days {
		out.Days = append(out.Days, api.HomeDay{Day: d, Tokens: sum[d]})
	}
	q := s.m.Quota().Agents
	slices.SortStableFunc(q, func(a, b api.AgentQuota) int { return cmp.Compare(b.At, a.At) })
	for _, a := range q {
		for _, x := range a.Windows {
			out.Quota = append(out.Quota, api.HomeWindow{Agent: a.Agent, Provider: a.Provider, Group: x.Group, Model: x.Model, Percent: x.Percent})
		}
	}
	all, err := s.allApps()
	if err != nil {
		s.fault(w, r, err)
		return
	}
	for _, a := range all.Apps {
		if a.Computer != nil {
			out.Computers++
			if a.Online || a.Host {
				out.ComputersOnline++
			}
		}
	}
	out.Online = []api.HomeLogin{}
	var on []api.Login
	for _, l := range all.Logins {
		if l.Online && (l.ApprovedAt != 0 || l.App == s.self) {
			out.LoginsOnline++
			on = append(on, l)
		}
	}
	slices.SortStableFunc(on, func(a, b api.Login) int { return cmp.Compare(b.LastSeenAt, a.LastSeenAt) })
	for _, l := range on[:min(len(on), api.HomeOnlineMax)] {
		out.Online = append(out.Online, api.HomeLogin{ID: s.loginID(l.App, l.ID), Name: l.Name, Avatar: l.Avatar})
	}
	reply(w, http.StatusOK, out)
}
