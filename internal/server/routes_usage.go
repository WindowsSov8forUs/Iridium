package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/store"
)

// maxUsageDays is the most days GET /v1/internal/usage gives at once.
const maxUsageDays = 366

// usage is GET /v1/internal/usage?days=N&app=<ID, name or "me"> (terminal= as before 0.2): the last N
// days' (7 by default) usage by day, app, agent and model; by=hour: the last 24 hours' by hour, its days
// "2006-01-02T15" (the 1 天 view, the user, 2026-11-08); by=weekhour: the N days' by weekday and
// hour, the rows' days "1T14" (Monday, 14:00; 7 is Sunday; the heat map, the user, 2026-11-10).
// machine=<app ID or name>: only the turns of the sessions at that computer (an executor; a
// session's usage key at another computer asks for its own, the user, 2026-11-12).
// A row the agent gave no cost is priced at its maker's list price (s.Prices; the user, 2026-11-10). Without an app it is everyone's for those who
// manage (ir_web's logins, the host), else the caller's own; another's only for those who manage.
func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxUsageDays {
			fail(w, http.StatusBadRequest, "days is 1 to 366")
			return
		}
		days = n
	}
	by := r.URL.Query().Get("by")
	hourly := by == "hour"
	var only []string
	ref := r.URL.Query().Get("app")
	if ref == "" {
		ref = r.URL.Query().Get("terminal") // its name before 0.2
	}
	switch {
	case ref == "me":
		only = []string{c.ID()}
	case ref == "" && !s.manager(c):
		only = []string{c.ID()}
	case ref != "":
		info, ok := s.gate().Find(ref)
		if !ok {
			refuse(w, http.StatusUnprocessableEntity, "no_such_app", "no such app")
			return
		}
		if info.ID != c.ID() && !s.manager(c) {
			forbid(w, errors.New("only ir_web's logins and the host see another's usage"))
			return
		}
		only = []string{info.ID}
	}
	// A row from before the rows said where they ran: where its session is now.
	machineOf := func(id string) string {
		mid, _ := s.m.MachineOf(id)
		return mid
	}
	var keep func(string) bool
	if ref := r.URL.Query().Get("machine"); ref != "" {
		info, ok := s.gate().Find(ref)
		if !ok {
			refuse(w, http.StatusUnprocessableEntity, "no_such_app", "no such app")
			return
		}
		at := info.ID
		if info.Host() {
			at = ""
		}
		keep = func(m string) bool { return m == at }
	}
	of := store.UsageOf{MachineOf: machineOf, Keep: keep, ByChannel: by == "channel"}
	// channel=<ID>: only the turns for that channel (kumo, 2026-12-04), for one who sees it.
	if ch := r.URL.Query().Get("channel"); ch != "" {
		if !s.seesUsageOf(c, ch) {
			refuse(w, http.StatusNotFound, "not_found", "no such channel")
			return
		}
		of.Channel = ch
	}
	now := time.Now()
	y, m, d := now.Date()
	n, step, format := days, func(i int) time.Time { return time.Date(y, m, d-days+1+i, 0, 0, 0, 0, time.Local) }, time.DateOnly
	if hourly {
		const hourKey = "2006-01-02T15"
		h := now.Hour()
		n, step, format = 24, func(i int) time.Time { return time.Date(y, m, d, h-23+i, 0, 0, 0, time.Local) }, hourKey
	}
	bucket := func(t time.Time) string { return t.Format(format) }
	if by == "weekhour" && !hourly {
		bucket = func(t time.Time) string {
			wd := int(t.Weekday())
			if wd == 0 {
				wd = 7
			}
			return fmt.Sprintf("%dT%02d", wd, t.Hour())
		}
	}
	var price store.Price
	if s.Prices != nil {
		price = s.Prices.Cost
	}
	got, err := s.st.UsageBy(step(0).UnixMilli(), bucket, price, of, only...)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := api.Usage{Days: make([]string, n), Rows: make([]api.UsageRow, 0, len(got)), Terminals: map[string]api.UsageWho{}}
	for i := range n {
		out.Days[i] = step(i).Format(format)
	}
	name := func(id string) {
		if _, done := out.Terminals[id]; done || id == "" {
			return
		}
		// What Iridium itself wrote, counted so before 2026-11-26 (session.payer): this computer's,
		// not one removed.
		at := id
		if id == api.SourceIridium {
			at = api.HostID
		}
		if info, ok := s.gate().Endpoint(at); ok {
			out.Terminals[id] = api.UsageWho{Name: info.Name, App: info.Identity().App, Avatar: info.Avatar, Host: info.Host(), Named: info.Host() && s.gate().HostNamed()}
			return
		}
		// A login of an app other than ir_web (usageLogin): its name as that app has it.
		if app, login, ok := strings.Cut(id, "/"); ok {
			if l, found, _ := s.st.Login(app, login); found {
				out.Terminals[id] = api.UsageWho{Name: cmpOr(l.Name, login), App: app}
			}
		}
	}
	for _, u := range got {
		out.Rows = append(out.Rows, api.UsageRow{Day: u.Day, Terminal: u.Terminal, Via: u.Via, Machine: u.Machine, Agent: api.Agent(u.Agent), Model: u.Model, Turns: u.Turns, Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, CostUSD: u.CostUSD})
		name(u.Terminal)
		name(u.Via)
		name(u.Machine)
	}
	if of.ByChannel {
		out.Channels = map[string]string{}
		for _, u := range got {
			if _, done := out.Channels[u.Day]; !done && u.Day != "" {
				if name := s.channelName(u.Day); name != "" {
					out.Channels[u.Day] = name
				}
			}
		}
	}
	for _, id := range only { // asked for: named even with no use
		name(id)
	}
	reply(w, http.StatusOK, out)
}

// usageMove is POST /v1/internal/usage/reassign (api.UsageMove): usage counted to the host, to no
// source or to one removed is counted to a login (kumo, 2026-12-04: the host's row was his own
// ir and scripts, 来源不明 the sessions Iridium had not opened). A person who manages.
func (s *Server) usageMove(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.panel(c) {
		forbid(w, errors.New("only a person who manages moves usage: not an agent's ir"))
		return
	}
	var req api.UsageMove
	if !readJSON(w, r, &req) {
		return
	}
	ref := req.To
	if ref == "me" {
		ref = c.ID()
	}
	to, ok := s.gate().Find(ref)
	if !ok || len(req.From) == 0 || slices.Contains(req.From, to.ID) {
		refuse(w, http.StatusBadRequest, "bad_request", "to: an app or a login there is (its id, its name, me), not one of from; from: the ids the rows have (local, \"\", Iridium, one removed)")
		return
	}
	n, err := s.st.UsageMove(req.From, to.ID, req.Opener)
	if err != nil {
		s.fault(w, err)
		return
	}
	s.logf("server: usage: %d rows of %q counted to %s (%s)", n, req.From, to.ID, c.ID())
	reply(w, http.StatusOK, api.UsageMoved{Moved: n})
}

// seesUsageOf: c may ask for channel ch's usage: one who sees the channel.
func (s *Server) seesUsageOf(c caller, ch string) bool { return s.seesID(c, ch) }

// quotaRefresh is POST /v1/internal/quota/refresh (api.QuotaRefresh): the quota of an agent at a
// computer read now, for one who opened its bars (kumo, 2026-12-04: they were as old as the last
// process there); the answer is what GET /v1/internal/quota gives, after it.
func (s *Server) quotaRefresh(w http.ResponseWriter, r *http.Request) {
	var req api.QuotaRefresh
	if !readJSON(w, r, &req) {
		return
	}
	machine := ""
	if req.Machine != "" {
		info, ok := s.gate().Find(req.Machine)
		if !ok {
			refuse(w, http.StatusUnprocessableEntity, "no_such_app", "no such app")
			return
		}
		if !info.Host() {
			machine = info.ID
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.m.RefreshQuota(ctx, req.Agent, machine); err != nil && ctx.Err() == nil {
		s.logf("server: quota of %s at %q: %v", req.Agent, machine, err)
	}
	reply(w, http.StatusOK, s.m.Quota())
}
