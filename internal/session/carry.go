package session

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/agent"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
	"github.com/kumoSleeping/iridium/internal/harness"
	"github.com/kumoSleeping/iridium/internal/transcript"
)

// What the carried states hold beyond the session's own fields: the
// newest blocks while they are small, the context's size, and the quota windows per agent and
// account, kept with their age when no process of theirs runs.

const (
	fileContext = "context.json" // the last get_context_usage answer
	fileQuota   = "quota.json"   // in the state directory: the last windows per agent and account
	// TailBytes: the most of the transcript a tail is read from; TailJSON: the most a tail's
	// blocks may weigh. Past either the page fetches.
	TailBytes = 256 << 10
	TailJSON  = 16 << 10
	// tailSpan: a tail reaches back at least this far, past the states a page may have skipped.
	tailSpan = time.Second
)

// updateTail sets the tail after the transcript grew from old to size.
func (h *Hosted) updateTail(f *transcript.File, old, size int64) {
	now := time.Now()
	h.mu.Lock()
	if h.tailAt.IsZero() || now.Sub(h.tailAt) > tailSpan || h.tailFrom > old {
		h.tailFrom, h.tailAt = old, now
	}
	from := h.tailFrom
	h.mu.Unlock()
	t := h.readTail(f, from, size)
	h.mu.Lock()
	h.tail = t
	h.mu.Unlock()
}

func (h *Hosted) readTail(f *transcript.File, from, size int64) *api.BlockTail {
	t := &api.BlockTail{Start: from, End: size}
	if size-from <= TailBytes {
		if p, err := h.m.withUploads(f).After(from); err == nil && p.End == size && small(p.Blocks) {
			t.Blocks = p.Blocks
			// The files they name, as a page of messages has them (Manager.SetAnnotate).
			if a := h.m.annotate.Load(); a != nil {
				h.mu.Lock()
				cwd := h.meta.Cwd
				h.mu.Unlock()
				(*a)(h.id, cwd, t.Blocks)
			}
		}
	}
	return t
}

// Annotate fills in blocks' Files (files.Service.AnnotateBlocks): what they name that exists.
type Annotate func(session, cwd string, blocks []api.Block)

// SetChannelOf has f say, of a row of the list, the agents of a channel (session and nick) and,
// of a session, the channels it is a member of; List marks the rows with it.
func (m *Manager) SetChannelOf(f func(id string) (agents []api.ChannelAgent, in []string)) {
	m.chanOf.Store(&f)
}

// SetMember has f say whether a session's agent is a member of a channel (docs/channels.md):
// saying something there with ir is then not asked about (speaksOnly).
func (m *Manager) SetMember(f func(session, channel string) bool) { m.memberOf.Store(&f) }

func (m *Manager) member(session, channel string) bool {
	if f := m.memberOf.Load(); f != nil {
		return (*f)(session, channel)
	}
	return false
}

// SetCleared has f told when a session is cleared: old, and the session that goes on in its
// place (Clear, clearedInside), before old goes to the archive.
func (m *Manager) SetCleared(f func(old, next string)) { m.cleared.Store(&f) }

func (m *Manager) tellCleared(old, next string) {
	if f := m.cleared.Load(); f != nil && old != next {
		(*f)(old, next)
	}
}

// SetSpawned has f mark where each listed session was started.
func (m *Manager) SetSpawned(f func([]api.Session)) { m.spawned.Store(&f) }

// SetRemoteHeld has f return the set of sessions channel-owned solely by remote peers.
func (m *Manager) SetRemoteHeld(f func() map[string]bool) { m.remoteHeld.Store(&f) }

// markChannels writes each session's agents, the channels it is in and where it was started
// into list.
func (m *Manager) markChannels(list []api.Session) {
	if f := m.spawned.Load(); f != nil {
		defer (*f)(list)
	}
	f := m.chanOf.Load()
	if f == nil {
		return
	}
	rows := make(map[string]api.Session, len(list))
	for _, s := range list {
		rows[s.ID] = s
	}
	for i := range list {
		agents, in := (*f)(list[i].ID)
		for j := range agents {
			if row, ok := rows[agents[j].Session]; ok {
				agents[j].ShowSession(row, list[i].ID)
			}
		}
		if list[i].Last != nil && list[i].Last.Session != "" {
			if row, ok := rows[list[i].Last.Session]; ok {
				list[i].Last.Color = row.Color
			}
		}
		list[i].Agents, list[i].In = agents, in
	}
}

// SetAnnotate makes the pages of messages and the tails of the sessions' states carry the files
// their blocks name. The server sets it; it comes after the manager.
func (m *Manager) SetAnnotate(a Annotate) { m.annotate.Store(&a) }

// small: no block cut short, and little to carry.
func small(blocks []api.Block) bool {
	for _, b := range blocks {
		if b.Length > 0 || (b.Result != nil && b.Result.Length > 0) {
			return false
		}
	}
	j, err := json.Marshal(blocks)
	return err == nil && len(j) <= TailJSON
}

// ctxEvery: within a turn, the context is read again on a tool call this long after the last read.
const ctxEvery = 30 * time.Second

// refreshContext asks the agent how full its context is (Claude: get_context_usage): at the end of
// each turn, after a compaction, and within a turn on a tool call at most every ctxEvery. The answer is kept beside the holder's files, so it is there
// when no process runs.
func (h *Hosted) refreshContext() {
	ctx, cancel := context.WithTimeout(h.m.ctx, 10*time.Second)
	defer cancel()
	c, err := h.drv.Context(ctx)
	if err != nil {
		return
	}
	if c.Max == 0 {
		// An agent not told its window yet (dsh resumed, or this daemon new): its model's as its
		// machine's catalog has it, else the last one known.
		c.Max = h.catalogWindow()
	}
	if c.Max == 0 {
		if old := h.savedContext(); old != nil {
			c.Max = old.Max
		}
	}
	if err := writeJSON(filepath.Join(h.dir, fileContext), c); err != nil {
		h.logf("context: %v", err)
	}
	h.mu.Lock()
	h.ctxSum = &api.ContextSummary{Used: c.Used, Max: c.Max, At: c.At}
	h.mu.Unlock()
	h.m.o.Hub.Set("context:"+h.id, c)
	h.publish()
}

// catalogWindow is the context window of the model the session runs, as its machine's catalog
// lists it (dsh: harness.Models); 0 if not known.
func (h *Hosted) catalogWindow() int {
	h.mu.Lock()
	now := cmp.Or(h.model, h.meta.Model)
	h.mu.Unlock()
	mo, ok := channelOf[harness.Models](h.m, h.meta.Agent)
	if !ok || h.meta.Machine != "" {
		return 0
	}
	cat, ok := mo.Cached()
	if !ok {
		return 0
	}
	for _, m := range cat.Models {
		if m.Value == now {
			return m.Context
		}
	}
	return 0
}

// savedContext is the last context read, nil if none.
func (h *Hosted) savedContext() *api.Context {
	b, err := os.ReadFile(filepath.Join(h.dir, fileContext))
	if err != nil {
		return nil
	}
	var c api.Context
	if json.Unmarshal(b, &c) != nil {
		return nil
	}
	return &c
}

// Context is the session's context as last read; nil if never.
func (m *Manager) Context(id string) (*api.Context, error) {
	h, err := m.get(id)
	if err != nil {
		return nil, err
	}
	return h.savedContext(), nil
}

func (h *Hosted) refreshQuota() {
	ctx, cancel := context.WithTimeout(h.m.ctx, 10*time.Second)
	defer cancel()
	info, _ := agents.Get(h.meta.Agent)
	var mark string
	if info.DirectQuota != nil {
		if h.meta.Machine != "" {
			return
		}
		mark = h.m.AccountMark(h.meta.Agent)
		if h.m.o.LoginHome != "" && mark == "" {
			h.m.dropDirectQuota(h.meta.Agent, mark)
			return
		}
	}
	u, err := h.drv.Quota(ctx)
	if info.DirectQuota != nil {
		_ = h.m.finishDirectQuota(h.meta.Agent, mark, u, err)
		return
	}
	if err == nil && u != nil && len(u.Windows) > 0 {
		h.setQuota("", u, nil)
	}
	h.refreshBalance(ctx)
}

// refreshBalance reads the account's money, for a driver that has it (dsh); true if it did. Not
// for a session that ran at another computer.
func (h *Hosted) refreshBalance(ctx context.Context) bool {
	info, _ := agents.Get(h.meta.Agent)
	if !info.Caps.Balance || h.meta.Machine != "" {
		return false
	}
	got, err := h.drv.Balance(ctx)
	if err != nil || len(got) == 0 {
		return false
	}
	h.setQuota(info.BalanceProvider, nil, got)
	return true
}

// setQuota keeps the session's quota for provider ("" for agents with a single provider).
func (h *Hosted) setQuota(provider string, u *agent.Usage, balance []api.Balance) {
	h.mu.Lock()
	account, plan := h.account, h.plan
	h.mu.Unlock()
	if h.meta.Machine != "" {
		return // ran at another computer: that login's, not this computer's
	}
	h.m.setQuota(api.AgentQuota{Agent: h.meta.Agent, Provider: provider, Account: account, Plan: plan, Balance: balance}, u)
}

// quotaKey distinguishes providers on one login. An empty provider identifies the login itself.
func quotaKey(a api.Agent, provider, account string) string {
	return string(a) + "\x00" + provider + "\x00" + account
}

func keyOf(q api.AgentQuota) string { return quotaKey(q.Agent, q.Provider, q.Account) }

// quotaKeyLocked is the key of the session's login; h.mu held. One that ran at another computer
// has none of this computer's.
func (h *Hosted) quotaKeyLocked() string {
	if h.meta.Machine != "" {
		return "\x00elsewhere"
	}
	return quotaKey(h.meta.Agent, "", h.account)
}

// keptQuota is an account's quota as kept (quota.json): with Login, the account mark the agent
// was logged in to here as it was read (AccountMark; "" not known), which tells the account now
// logged in to from the others kept (Quota).
type keptQuota struct {
	api.AgentQuota
	Login string `json:"login,omitempty"`
}

// setQuota keeps a read of an account's quota: q with the windows of u (nil: a balance alone),
// merged with what was kept of it (agent.MergeQuota: a read of Claude's may lack some).
func (m *Manager) setQuota(q api.AgentQuota, u *agent.Usage) {
	m.setQuotaFor(q, u, m.AccountMark(q.Agent))
}

// finishDirectQuota keeps a reading only for the login that requested it.
// A switch while the CLI or HTTP request was in flight invalidates it.
func (m *Manager) finishDirectQuota(a api.Agent, mark string, u *agent.Usage, err error) error {
	if errors.Is(err, agent.ErrUnsupported) {
		m.dropDirectQuota(a, mark)
		return nil
	}
	if err == nil && u != nil && len(u.Windows) > 0 && m.AccountMark(a) == mark {
		m.setQuotaFor(api.AgentQuota{Agent: a}, u, mark)
	}
	return err
}

func (m *Manager) setQuotaFor(q api.AgentQuota, u *agent.Usage, login string) {
	partial := false
	if u != nil {
		q.Provider = cmp.Or(u.QuotaProvider, q.Provider)
		q.Windows, q.Credits, q.PlanType, partial = u.Windows, u.Credits, u.Plan, u.Partial
	}
	q = m.mergeQuota(q, partial, login)
	if m.o.Store != nil && u != nil {
		if err := m.o.Store.AddQuotaReadings(q, login); err != nil {
			m.o.Logf("session: quota readings: %v", err)
		}
	}
	if fn := m.onQuota.Load(); fn != nil {
		snap := q
		snap.Windows = slices.Clone(q.Windows)
		m.goTrack(func() { (*fn)(snap) })
	}
}

// mergeQuota keeps q, just read under login, merged with what was kept of its account, and gives it so.
func (m *Manager) mergeQuota(q api.AgentQuota, partial bool, login string) api.AgentQuota {
	m.quotaMu.Lock()
	defer m.quotaMu.Unlock()
	var was *api.AgentQuota
	if w, ok := m.quota[keyOf(q)]; ok && (w.Login == login || !directQuota(q.Agent)) {
		was = &w.AgentQuota
	}
	q, note := agent.MergeQuota(was, q, partial, time.Now())
	if note != "" {
		m.o.Logf("session: quota of %s %s: %s", q.Agent, q.Account, note)
	}
	m.quota[keyOf(q)] = keptQuota{q, login}
	m.saveQuotaLocked()
	return q
}

func directQuota(a api.Agent) bool {
	info, _ := agents.Get(a)
	return info.DirectQuota != nil
}

// A logout must also clear the persisted reading, even without a replacement.
func (m *Manager) dropDirectQuota(a api.Agent, mark string) {
	if m.AccountMark(a) != mark {
		return
	}
	m.quotaMu.Lock()
	defer m.quotaMu.Unlock()
	changed := false
	for k, q := range m.quota {
		if q.Agent == a && (mark == "" || q.Login == mark) {
			delete(m.quota, k)
			changed = true
		}
	}
	if changed {
		m.saveQuotaLocked()
	}
}

func (m *Manager) saveQuotaLocked() {
	saved := make([]keptQuota, 0, len(m.quota))
	for _, q := range m.quota {
		saved = append(saved, q)
	}
	if err := writeJSON(filepath.Join(m.o.Config.StatePath(), fileQuota), saved); err != nil {
		m.o.Logf("session: quota: %v", err)
	}
}

func (m *Manager) loadQuota() {
	m.quotaMu.Lock()
	defer m.quotaMu.Unlock()
	b, err := os.ReadFile(filepath.Join(m.o.Config.StatePath(), fileQuota))
	if err != nil {
		return
	}
	var saved []keptQuota
	if json.Unmarshal(b, &saved) != nil {
		return
	}
	for _, q := range saved {
		m.quota[keyOf(q.AgentQuota)] = q
	}
}

// UpgradeQuota drops from the quota kept in state what an earlier Iridium read at another
// computer, under its login there (said by its machine): not this computer's (server upgrade
// 0.2.121-quota-machines). How many it dropped.
func UpgradeQuota(state string) (int, error) {
	path := filepath.Join(state, fileQuota)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var saved []map[string]json.RawMessage
	if json.Unmarshal(b, &saved) != nil {
		return 0, nil // not read as quota either
	}
	kept := saved[:0]
	for _, q := range saved {
		var machine string
		if raw, ok := q["machine"]; ok && json.Unmarshal(raw, &machine) == nil && machine != "" {
			continue
		}
		delete(q, "machine")
		kept = append(kept, q)
	}
	n := len(saved) - len(kept)
	if n == 0 {
		return 0, nil
	}
	return n, writeJSON(path, kept)
}

// UpgradeBalanceProviders names the provider of balances kept before provider quotas.
func UpgradeBalanceProviders(state string) error {
	path := filepath.Join(state, fileQuota)
	var saved []keptQuota
	if err := readJSONFile(path, &saved); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	changed := false
	for i, q := range saved {
		if info, _ := agents.Get(q.Agent); q.Provider == "" && info.BalanceProvider != "" {
			saved[i].Provider = info.BalanceProvider
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return writeJSON(path, saved)
}

// Quota gives each agent's windows and balances by provider, live when a process of the
// login runs. Of the accounts kept per provider, the one the agent is logged in to now
// (kumo, 2026-12-09: Antigravity's four accounts were sixteen rows): the newest read under its
// account mark (AccountMark); none such (not read since, or not known: dsh, a login in a
// keyring, no LoginHome), the one read last. Asked for (GET /v1/internal/quota), not carried:
// the page asks again each minute (kumo, 2026-11-24).
func (m *Manager) Quota() api.Quota {
	live := map[string]bool{}
	for _, h := range m.all() {
		h.mu.Lock()
		if h.live {
			k := h.quotaKeyLocked()
			if directQuota(h.meta.Agent) && h.meta.Machine == "" {
				provider, _, _ := strings.Cut(h.model, "/")
				k = quotaKey(h.meta.Agent, provider, h.account)
			}
			live[k] = true
		}
		h.mu.Unlock()
	}
	m.quotaMu.Lock()
	cur := map[api.Agent]string{}
	for _, a := range m.quota {
		cur[a.Agent] = ""
	}
	m.quotaMu.Unlock()
	for a := range cur {
		cur[a] = m.AccountMark(a) // reads files: not under quotaMu
	}
	m.quotaMu.Lock()
	defer m.quotaMu.Unlock()
	mine := func(q keptQuota) bool { return cur[q.Agent] != "" && q.Login == cur[q.Agent] }
	type agentProvider struct {
		agent    api.Agent
		provider string
	}
	shown := map[agentProvider]string{}
	for k, a := range m.quota {
		if directQuota(a.Agent) && m.o.LoginHome != "" && !mine(a) {
			continue
		}
		group := agentProvider{a.Agent, a.Provider}
		was, ok := shown[group]
		if !ok {
			shown[group] = k
			continue
		}
		b := m.quota[was]
		if c := cmp.Or(compareBool(mine(a), mine(b)), cmp.Compare(a.At, b.At), strings.Compare(was, k)); c > 0 {
			shown[group] = k
		}
	}
	q := api.Quota{Agents: []api.AgentQuota{}}
	now := time.Now()
	for _, k := range shown {
		a := m.quota[k].AgentQuota
		if directQuota(a.Agent) {
			a.Live = live[keyOf(a)]
		} else {
			a.Live = live[quotaKey(a.Agent, "", a.Account)]
		}
		// A window kept from an earlier read, its reset time passed since, as it stands now.
		a.Windows = agent.SettleQuota(a.Windows, a.PlanType != "" || a.Plan != "", now)
		if agent.StaleDeadQuota(a, now) {
			continue
		}
		if a.Windows == nil {
			a.Windows = []api.QuotaWindow{} // a balance alone (dsh): none, not null
		}
		q.Agents = append(q.Agents, a)
	}
	slices.SortFunc(q.Agents, func(a, b api.AgentQuota) int {
		return strings.Compare(keyOf(a), keyOf(b))
	})
	return q
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// QuotaFor selects the current login's quota for model. Where quotas are per provider,
// the model names it before the first slash. Without a match there is no quota to show.
func (m *Manager) QuotaFor(a api.Agent, model string) *api.AgentQuota {
	provider := ""
	if info, _ := agents.Get(a); info.QuotaByProvider {
		var ok bool
		provider, _, ok = strings.Cut(model, "/")
		if !ok || provider == "" {
			return nil
		}
	}
	for _, q := range m.Quota().Agents {
		if q.Agent == a && q.Provider == provider {
			return &q
		}
	}
	return nil
}

// QuotaOf is the windows of the session's agent and account, nil if it ran at another computer,
// none were read, or an idle session belongs to another account of its agent.
func (m *Manager) QuotaOf(id string) (*api.AgentQuota, error) {
	h, err := m.get(id)
	if err != nil {
		if m.o.Store != nil {
			if st, ferr := m.foreignState(id, nil); ferr == nil {
				if st.Computer != "" {
					return nil, nil
				}
				return m.QuotaFor(st.Agent, st.Model), nil
			}
		} else if s, _, ok := m.found(id); ok {
			if s.Computer != "" {
				return nil, nil
			}
			return m.QuotaFor(s.Agent, ""), nil
		}
		return nil, err
	}
	h.mu.Lock()
	machine := h.meta.Machine
	a, model := h.meta.Agent, cmp.Or(h.model, h.meta.Model)
	account, live := h.account, h.live
	h.mu.Unlock()
	if machine != "" {
		return nil, nil
	}
	provider := ""
	if info, _ := agents.Get(a); info.QuotaByProvider {
		var ok bool
		provider, _, ok = strings.Cut(model, "/")
		if !ok || provider == "" {
			return nil, nil
		}
	}
	if live && account != "" {
		m.quotaMu.Lock()
		kept, ok := m.quota[quotaKey(a, provider, account)]
		m.quotaMu.Unlock()
		if ok {
			out := kept.AgentQuota
			out.Live = true
			out.Windows = agent.SettleQuota(out.Windows, out.PlanType != "" || out.Plan != "", time.Now())
			if out.Windows == nil {
				out.Windows = []api.QuotaWindow{}
			}
			return &out, nil
		}
	}
	q := m.QuotaFor(a, model)
	if q == nil {
		return nil, nil
	}
	if account != "" && q.Account != "" && q.Account != account {
		return nil, nil
	}
	return q, nil
}

// useEvery: a running turn whose agent tells its use only when asked (Caps.Totals) is asked at
// least every so many QuotaEvery, for its use to be counted as it goes.
const useEvery = 5

// quotaLoop reads the windows again every QuotaEvery, through one running process of each agent
// and account: of those with a turn going on, the one asked longest ago; and every useEvery, each.
func (m *Manager) quotaLoop() {
	defer m.wg.Done()
	t := time.NewTicker(m.o.QuotaEvery)
	defer t.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
		}
		for _, h := range quotaDue(m.all(), time.Now(), m.o.QuotaEvery) {
			m.goTrack(h.refreshQuota)
		}
	}
}

// quotaDue are the processes of hs quotaLoop asks now.
func quotaDue(hs []*Hosted, now time.Time, every time.Duration) []*Hosted {
	type live struct {
		h     *Hosted
		key   string
		busy  bool // its use is told only when asked, and grows
		asked time.Time
	}
	var ls []live
	for _, h := range hs {
		info, _ := agents.Get(h.meta.Agent)
		h.mu.Lock()
		if h.live && !h.starting {
			ls = append(ls, live{h, h.quotaKeyLocked(), info.Caps.Totals && (h.turn != agent.Idle || len(h.tasks) > 0), h.useAsked})
		}
		h.mu.Unlock()
	}
	slices.SortStableFunc(ls, func(a, b live) int {
		if a.busy != b.busy {
			if a.busy {
				return -1
			}
			return 1
		}
		return a.asked.Compare(b.asked)
	})
	seen := map[string]bool{}
	var due []*Hosted
	for _, l := range ls {
		if seen[l.key] && !(l.busy && now.Sub(l.asked) >= useEvery*every) {
			continue
		}
		seen[l.key] = true
		l.h.mu.Lock()
		l.h.useAsked = now
		l.h.mu.Unlock()
		due = append(due, l.h)
	}
	return due
}

func (m *Manager) all() []*Hosted {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Hosted, 0, len(m.hosted))
	for _, h := range m.hosted {
		out = append(out, h)
	}
	return out
}

// SetCreated has f run on a session just made, before its agent starts: what was asked for
// with it (req: its role, its card). Its optional undo runs if creation fails.
func (m *Manager) SetCreated(f func(ctx context.Context, id string, req api.NewSession) (func(), error)) {
	m.created.Store(&f)
}

// SetSelf has f say what a session's agent is told of itself in its system prompt
// (assemble.Self), at each start of its process.
func (m *Manager) SetSelf(f func(id string) assemble.Self) { m.selfOf.Store(&f) }

func (m *Manager) self(id string) assemble.Self {
	if f := m.selfOf.Load(); f != nil {
		return (*f)(id)
	}
	return assemble.Self{Name: "agent", IR: true}
}
