package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

// maxUsageDays is the most days GET /v1/internal/usage gives at once.
const maxUsageDays = 366

// maxOffset is the farthest a clock is from UTC (UTC+14), in seconds: GET internal/usage's offset.
const maxOffset = 14 * 3600

// usage is GET /v1/internal/usage?days=N&app=<ID, name or "me">: the last N
// days' (7 by default) usage by day, app, agent and model; by=hour: the last 24 hours' by hour, its days
// "2006-01-02T15" (the 1 天 view, the user, 2026-11-08); by=weekhour: the N days' by weekday and
// hour, the rows' days "1T14" (Monday, 14:00; 7 is Sunday; the heat map, the user, 2026-11-10).
// node=<name or ID>: only the turns that ran there ("" or host: this Iridium; a computer's
// executor, for a session of before 2026-12-04, its own; the user, 2026-11-12).
// session=<ID>: the usage where that session's agent runs (Sessions.Usage): another Iridium's
// for one it runs, asked of it, as its quota is (kumo, 2026-12-06: its bars held down showed
// this Iridium's).
// offset=<seconds east of UTC>: its days and hours by that clock (the page's), else this machine's.
// scope=used: the usage of this node's own, wherever it ran (usedUsage; docs/link.md "用量"); by
// day, hour or weekhour, with no node or channel.
// A row the agent gave no cost is priced at its maker's list price (s.Prices; the user, 2026-11-10). Without an app it is everyone's for those who
// manage (this node's people, the host), else the caller's own; another's only for those who manage.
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
	// offset=<seconds east of UTC>: the days and hours by the asker's clock (otae #1260: a page in
	// another zone than this machine read its hours as its own, hours off); this machine's by
	// default.
	loc, offset := time.Local, localOffset()
	if v := r.URL.Query().Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < -maxOffset || n > maxOffset {
			fail(w, http.StatusBadRequest, "offset is seconds east of UTC, -50400 to 50400")
			return
		}
		loc, offset = time.FixedZone("", n), n
	}
	used := false
	switch r.URL.Query().Get("scope") {
	case "", "agents":
	case "used":
		used = true
	default:
		fail(w, http.StatusBadRequest, "scope is agents or used")
		return
	}
	// session=<ID>: where that session's agent runs (another Iridium's, asked of it; the kept
	// sessions.Router says which), for one who manages and sees it.
	if id := r.URL.Query().Get("session"); id != "" {
		if !s.nonGuest(c) {
			forbid(w, errors.New("only this node's people and the host see the usage where a session runs"))
			return
		}
		// Another Iridium's session ("<node>/<session>"): this node's usage at that Iridium.
		if app, _, remote := s.remoteID(id); remote {
			if err := s.readsShared(c, app); err != nil {
				s.error(w, err)
				return
			}
			if s.far == nil {
				s.error(w, errOffline)
				return
			}
			rm := s.far.Remote(app)
			if !rm.Online() {
				s.error(w, errOffline)
				return
			}
			u, err := rm.PeerUsage(r.Context(), sessions.UsageAsk{Days: days, By: by, Offset: offset})
			if err != nil {
				s.error(w, err)
				return
			}
			reply(w, http.StatusOK, u)
			return
		}
		if at, ok := s.ss.Where(id); !ok || !s.seenBy(c, at) {
			refuse(w, http.StatusNotFound, "not_found", "no such session")
			return
		}
		u, err := s.ss.Usage(r.Context(), id, sessions.UsageAsk{Days: days, By: by, Offset: offset})
		if err != nil {
			s.error(w, err)
			return
		}
		reply(w, http.StatusOK, u)
		return
	}
	var only []string
	ref := r.URL.Query().Get("app")
	switch {
	case ref == "me":
		only = []string{c.ID()}
	case ref == "" && !s.nonGuest(c):
		only = []string{c.ID()}
	case ref != "":
		info, found := s.appRef(ref)
		if !found {
			refuse(w, http.StatusUnprocessableEntity, "no_such_app", s.appMiss(ref).Error())
			return
		}
		if !s.ownCard(c, info) && !s.nonGuest(c) {
			forbid(w, errors.New("only this node's people and the host see another's usage"))
			return
		}
		only = []string{s.cardID(info)}
	}
	var keep func(string) bool
	// node=: where the turns ran, by a node's name or ID ("" or this one's name: this one).
	if ref := r.URL.Query().Get("node"); ref != "" {
		at, err := s.nodeRef(ref)
		if err != nil {
			s.error(w, err)
			return
		}
		keep = func(m string) bool { return m == at }
	}
	of := store.UsageOf{Keep: keep, ByChannel: by == "channel"}
	// channel=<ID>: only the turns for that channel (kumo, 2026-12-04), for one who sees it.
	if ch := r.URL.Query().Get("channel"); ch != "" {
		if !s.seesUsageOf(c, ch) {
			refuse(w, http.StatusNotFound, "not_found", "no such channel")
			return
		}
		of.Channel = ch
	}
	// Of people alone (one's own, or each person's for a manager): Only a person's whole ID, never
	// an app's, whose rows a peer counts by the node (Via).
	if used && (keep != nil || of.Channel != "" || of.ByChannel || r.URL.Query().Has("app")) {
		fail(w, http.StatusBadRequest, "scope=used is by day, hour or weekhour, with no node, channel or app")
		return
	}
	var out api.Usage
	var err error
	if used {
		out, err = s.usedUsage(r.Context(), sessions.UsageAsk{Days: days, By: by, Offset: offset, Only: only})
	} else {
		out, err = s.usageOf(days, by, loc, of, only...)
	}
	if err != nil {
		s.error(w, err)
		return
	}
	// A channel's: the turns other Iridiums ran for it too, its agents there (#1255).
	if !used && (of.Channel != "" || of.ByChannel) {
		s.farChannels(r.Context(), &out, sessions.UsageAsk{Days: days, By: by, Offset: offset, Only: only, Channel: of.Channel}, keep)
	}
	reply(w, http.StatusOK, out)
}

// farChannels adds to out, the usage of this one's channels (ask.Channel, or by channel), the
// turns each Iridium linked here ran for them (Peer.PeerUsage), where it runs at a node keep keeps
// (nil: any); by channel, each named as here. One that does not answer by channel
// (sessions.GivesChannelUsage) is not asked: Missing.
func (s *Server) farChannels(ctx context.Context, out *api.Usage, ask sessions.UsageAsk, keep func(string) bool) {
	var apps []string
	for _, e := range s.gate().Access().Endpoints {
		if isNode(e) && (keep == nil || keep(e.ID)) {
			apps = append(apps, e.ID)
		}
	}
	s.withFar(ctx, out, apps, ask, func(rm *sessions.Remote) bool { return rm.Gives(sessions.GivesChannelUsage) })
	if ask.By != "channel" {
		return
	}
	for _, r := range out.Rows {
		if _, done := out.Channels[r.Day]; !done && r.Day != "" {
			if name := s.channelName(r.Day); name != "" {
				out.Channels[r.Day] = name
			}
		}
	}
}

// askedUsage is usageOf as ask asks it (sessions.UsageAsk: Sessions.Usage, Peer.PeerUsage, and
// scope=used here), checked as GET internal/usage checks its own: by the asker's clock (a fixed
// offset: a day across a switch of summer time is an hour off), of the rows of only and of, those
// counted to ask.Only alone where it names some.
func (s *Server) askedUsage(ask sessions.UsageAsk, of store.UsageOf, only ...string) (api.Usage, error) {
	if ask.Days < 1 || ask.Days > maxUsageDays || !slices.Contains([]string{"", "hour", "weekhour"}, ask.By) {
		return api.Usage{}, fmt.Errorf("%w: days is 1 to %d, by hour or weekhour", session.ErrBadRequest, maxUsageDays)
	}
	if len(ask.Only) > 0 {
		keep := of.Terminals
		of.Terminals = func(t string) bool { return slices.Contains(ask.Only, t) && (keep == nil || keep(t)) }
	}
	return s.usageOf(ask.Days, ask.By, time.FixedZone("", ask.Offset), of, only...)
}

// localOffset is this machine's zone's seconds east of UTC now (sessions.UsageAsk.Offset).
func localOffset() int {
	_, off := time.Now().Zone()
	return off
}

// usedUsage is the usage of this node's own (its people, its bots' logins, Iridium itself),
// wherever it ran (scope=used, kumo #162): the rows here not counted to another Iridium, and
// what each Iridium linked here answers of this one's there (Peer.PeerUsage, named as farUsage
// names it), its rows' Node that Iridium where it says none; ask.Only here and there alike
// (askedUsage). One not connected, or not answering in remoteWait, is in Missing, named in
// Terminals.
func (s *Server) usedUsage(ctx context.Context, ask sessions.UsageAsk) (api.Usage, error) {
	out, err := s.askedUsage(ask, store.UsageOf{Terminals: s.ownUsage})
	if err != nil {
		return api.Usage{}, err
	}
	var apps []string
	for _, e := range s.gate().Access().Endpoints {
		if isNode(e) {
			apps = append(apps, e.ID)
		}
	}
	s.withFar(ctx, &out, apps, ask, nil)
	return out, nil
}

// withFar adds to out what each Iridium of apps (linked here, by its app's ID) answers of ask
// (Peer.PeerUsage), its rows' Node that Iridium where they say none. One not connected, not
// answering in remoteWait, or not asked (may: nil, each is), is in Missing; each named in
// Terminals.
func (s *Server) withFar(ctx context.Context, out *api.Usage, apps []string, ask sessions.UsageAsk, may func(*sessions.Remote) bool) {
	got := make([]*api.Usage, len(apps))
	var wg sync.WaitGroup
	for i, app := range apps {
		if s.far == nil {
			continue
		}
		rm := s.far.Remote(app)
		if !rm.Online() || may != nil && !may(rm) {
			continue
		}
		wg.Go(func() {
			cctx, cancel := context.WithTimeout(ctx, remoteWait)
			defer cancel()
			if u, err := rm.PeerUsage(cctx, ask); err == nil {
				got[i] = &u
			} else {
				s.logf("server: usage at %s: %v", app, err)
			}
		})
	}
	wg.Wait()
	name := func(id string, w api.UsageWho, ok bool) {
		if _, done := out.Terminals[id]; !done && ok {
			out.Terminals[id] = w
		}
	}
	for i, app := range apps {
		if got[i] == nil {
			out.Missing = append(out.Missing, app)
		} else {
			for _, r := range got[i].Rows {
				r.Node = cmp.Or(r.Node, app)
				out.Rows = append(out.Rows, r)
			}
			for id, w := range got[i].Terminals {
				name(id, w, true)
			}
		}
		w, ok := s.usageWho(app) // its rows' Node, or Missing
		name(app, w, ok)
	}
}

// ownUsage: a usage row counted to terminal is this node's own: not to another node's identity
// (docs/node.md "身份"), nor to an Iridium linked here as no one (linkPeer.whose).
func (s *Server) ownUsage(terminal string) bool {
	n := ident.Node(terminal)
	return (n == "" || n == s.self) && !s.isNodeApp(terminal)
}

// usageOf is the usage GET /v1/internal/usage answers: the last days' (by: by day, hour or
// weekhour, as the clock in loc has them; of narrows the rows), only those of the apps and logins
// only names ("": everyone's).
func (s *Server) usageOf(days int, by string, loc *time.Location, of store.UsageOf, only ...string) (api.Usage, error) {
	hourly := by == "hour"
	now := time.Now().In(loc)
	y, m, d := now.Date()
	n, step, format := days, func(i int) time.Time { return time.Date(y, m, d-days+1+i, 0, 0, 0, 0, loc) }, time.DateOnly
	if hourly {
		const hourKey = "2006-01-02T15"
		h := now.Hour()
		n, step, format = 24, func(i int) time.Time { return time.Date(y, m, d, h-23+i, 0, 0, 0, loc) }, hourKey
	}
	bucket := func(t time.Time) string { return t.In(loc).Format(format) }
	if by == "weekhour" && !hourly {
		bucket = func(t time.Time) string {
			t = t.In(loc)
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
		return api.Usage{}, err
	}
	out := api.Usage{Days: make([]string, n), Rows: make([]api.UsageRow, 0, len(got)), Terminals: map[string]api.UsageWho{}}
	for i := range n {
		out.Days[i] = step(i).Format(format)
	}
	name := func(id string) {
		if _, done := out.Terminals[id]; done || id == "" {
			return
		}
		if w, ok := s.usageWho(id); ok {
			out.Terminals[id] = w
		}
	}
	for _, u := range got {
		out.Rows = append(out.Rows, api.UsageRow{Day: u.Day, Terminal: u.Terminal, Via: u.Via, Node: u.Machine, Agent: api.Agent(u.Agent), Model: u.Model, Turns: u.Turns, Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, CostUSD: u.CostUSD, CLI: u.Source == store.SourceCLI})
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
	return out, nil
}

// usageMove is POST /v1/internal/usage/reassign (api.UsageMove): usage counted to the host, to no
// source or to one removed is counted to a login (kumo, 2026-12-04: the host's row was his own
// ir and scripts, 来源不明 the sessions Iridium had not opened). A person who manages.
func (s *Server) usageMove(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.bashUser(c) {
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
	info, found := s.appRef(ref)
	to := s.cardID(info)
	if !found || len(req.From) == 0 || slices.Contains(req.From, to) {
		refuse(w, http.StatusBadRequest, "bad_request", "to: an app or a login there is (its id, its name, me), not one of from; from: the ids the rows have (local, \"\", Iridium, one removed)")
		return
	}
	n, err := s.st.UsageMove(req.From, to, req.Opener)
	if err != nil {
		s.fault(w, err)
		return
	}
	s.logf("server: usage: %d rows of %q counted to %s (%s)", n, req.From, to, c.ID())
	reply(w, http.StatusOK, api.UsageMoved{Moved: n})
}

// seesUsageOf: c may ask for channel ch's usage: one who sees the channel.
func (s *Server) seesUsageOf(c caller, ch string) bool { return s.seesID(c, ch) }

// quotaRefresh is POST /v1/internal/quota/refresh (api.QuotaRefresh): the quota of an agent read
// now, for one who opened its bars (kumo, 2026-12-04: they were as old as the last process); the
// answer is what GET /v1/internal/quota gives, after it.
// sessionQuota is GET /v1/internal/sessions/{id}/quota?refresh: the account its agent runs under
// where it runs (another Iridium's, for a session that one runs: docs/link.md "会话接口"); none
// read, null.
func (s *Server) sessionQuota(w http.ResponseWriter, r *http.Request) {
	// An agent of another Iridium's channel ("<node>/<session>"): its quota there (linknode.go).
	if s.nodeSession(w, r, "quota") {
		return
	}
	q, err := s.ss.Quota(r.Context(), r.PathValue("id"), r.URL.Query().Get("refresh") == "1")
	if err != nil {
		s.error(w, err)
		return
	}
	reply(w, http.StatusOK, q)
}

func (s *Server) quotaRefresh(w http.ResponseWriter, r *http.Request) {
	var req api.QuotaRefresh
	if !readJSON(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.m.RefreshQuota(ctx, req.Agent); err != nil && ctx.Err() == nil {
		s.logf("server: quota of %s: %v", req.Agent, err)
	}
	reply(w, http.StatusOK, s.m.Quota())
}
