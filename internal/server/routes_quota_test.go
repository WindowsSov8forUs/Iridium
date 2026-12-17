package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

func TestQuotaOtherTokensInWindow(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	loc := time.FixedZone("viewer", 5*3600+45*60)
	now := time.Date(2026, 12, 10, 12, 45, 0, 0, loc)
	at := func(day, hour, minute int) int64 {
		return time.Date(2026, 12, day, hour, minute, 0, 0, loc).UnixMilli()
	}
	q := api.Quota{Agents: []api.AgentQuota{{Agent: api.AgentClaude, Windows: []api.QuotaWindow{
		{Group: "session", Model: "Claude · GPT", ResetsAt: at(10, 14, 25)},
		{Group: "weekly", Model: "Fable"},
	}}}}
	for _, row := range []store.Usage{
		// The 09:00 bucket overlaps the start at 09:25, the 08:00 bucket does not.
		{At: at(10, 9, 2), Model: "ClAu-De", Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4},
		{At: at(10, 8, 59), Model: "claude", Input: 999},
		{At: at(10, 11, 0), Model: "provider/GPT-6", Input: 8},
		{At: at(10, 11, 0), Model: "Gemini", Input: 999},
		{At: at(10, 11, 0), Model: "claude", Machine: "executor", Input: 999},
		{At: at(10, 11, 0), Model: "claude", Via: "requester", Input: 999},
		// The seven daily buckets start on the 4th at midnight in the viewer's zone.
		{At: at(4, 0, 5), Model: "claude-fable", Input: 12},
		{At: at(3, 23, 59), Model: "claude-fable", Input: 999},
	} {
		row.Agent = "claude"
		if err := s.st.AddUsage(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.countOtherTokens(t.Context(), &q, now, func(_, via string) bool { return via == "requester" }); err != nil {
		t.Fatal(err)
	}
	ws := q.Agents[0].Windows
	if ws[0].OtherTokens != 18 || ws[1].OtherTokens != 12 {
		t.Fatalf("window tokens: %+v", ws)
	}
}

// A pi window covers only its provider, even when both offer the same model.
func TestQuotaOtherTokensByProvider(t *testing.T) {
	t.Parallel()
	s, _, _ := setup(t)
	now := time.Now()
	q := api.Quota{Agents: []api.AgentQuota{
		{Agent: api.AgentPi, Provider: "opencode", Windows: []api.QuotaWindow{{Group: "session"}}},
		{Agent: api.AgentPi, Provider: "opencode-go", Windows: []api.QuotaWindow{{Group: "session", Model: "flash"}}},
	}}
	for _, row := range []store.Usage{
		{Model: "opencode/flash", Input: 10},
		{Model: "opencode-go/flash", Input: 20},
		{Model: "opencode-go/pro", Input: 40},
	} {
		row.Agent, row.At = "pi", now.UnixMilli()-1
		if err := s.st.AddUsage(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.countOtherTokens(t.Context(), &q, now, func(_, _ string) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if q.Agents[0].Windows[0].OtherTokens != 10 || q.Agents[1].Windows[0].OtherTokens != 20 {
		t.Fatalf("provider shares: %+v", q.Agents)
	}
}

// An online peer with the previous method list. It must receive no quota RPC.
type oldQuotaPeer struct {
	t     *testing.T
	in    chan sessions.Msg
	ready chan struct{}
}

func (p oldQuotaPeer) Read(ctx context.Context) (sessions.Msg, error) {
	select {
	case m := <-p.in:
		return m, nil
	case <-ctx.Done():
		return sessions.Msg{}, ctx.Err()
	}
}
func (p oldQuotaPeer) Write(_ context.Context, m sessions.Msg) error {
	if m.Hello != nil {
		close(p.ready)
	}
	if m.M == "PeerQuota" {
		p.t.Error("quota requested from a peer without PeerQuota")
	}
	return nil
}
func (oldQuotaPeer) Ping(context.Context) error { return nil }

func TestUsedQuota(t *testing.T) {
	t.Parallel()
	startQuota := func(qs ...api.AgentQuota) *live {
		s, cfg, work := setupWith(t, func(o *session.Options) {
			b, err := json.Marshal(qs)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(o.Config.StatePath(), "quota.json"), b, 0o600); err != nil {
				t.Fatal(err)
			}
		})
		return serveLive(t, s, cfg, work, nil)
	}
	window := []api.QuotaWindow{{Group: "session", Percent: 60}}
	a := startQuota(api.AgentQuota{Agent: api.AgentClaude, Account: "a@example.test", Plan: "private", Windows: window, Balance: []api.Balance{{Currency: "USD", Total: 9}}},
		api.AgentQuota{Agent: api.AgentCodex, Account: "private", Windows: window})
	b := startQuota(api.AgentQuota{Agent: api.AgentCodex, Account: "local", Windows: window})
	rm, _ := pairBoth(t, a, b) // A offers Claude to B.
	for _, row := range []struct {
		host                 *live
		agent, terminal, via string
		n                    int
	}{
		{a, "claude", b.s.self, "", 100},
		{a, "claude", ident.PersonOf(b.s.self, "person"), b.s.self, 200},
		{a, "claude", ident.PersonOf(a.s.self, "me"), "", 7},
		{a, "claude", "third/person", "third", 11},
		{b, "codex", ident.PersonOf(b.s.self, "person"), "", 200},
		{b, "codex", a.s.self, "", 19},
	} {
		if err := row.host.s.st.AddUsage(store.Usage{Agent: row.agent, Terminal: row.terminal, Via: row.via, Input: row.n}); err != nil {
			t.Fatal(err)
		}
	}
	get := func(host *live, params string) []api.AgentQuota {
		var q api.Quota
		host.want(200, "web", "GET", "/v1/internal/quota"+params, nil, &q)
		return q.Agents
	}
	qs := get(b, "?scope=used&offset=20700")
	if len(qs) != 2 {
		t.Fatalf("used quota: %+v", qs)
	}
	local, peer := qs[0], qs[1]
	if local.Node != "" || local.Account != "local" || local.Windows[0].OtherTokens != 19 {
		t.Fatalf("local: %+v", local)
	}
	if peer.Node != a.s.self || peer.Agent != api.AgentClaude || peer.Account != "" || peer.Plan != "" || len(peer.Balance) != 0 || peer.Windows[0].OtherTokens != 18 {
		t.Fatalf("peer: %+v", peer)
	}
	if got := get(a, ""); len(got) != 2 || got[0].Account != "a@example.test" || got[0].Windows[0].OtherTokens != 0 {
		t.Fatalf("executor's own quota: %+v", got)
	}
	if got := get(b, "?scope=agents"); len(got) != 1 || got[0].Windows[0].OtherTokens != 0 {
		t.Fatalf("local agents: %+v", got)
	}

	link, ok := a.s.links.Get(a.s.links.List()[0].ID)
	if !ok {
		t.Fatal("missing test link")
	}
	if err := a.s.links.Remove(link.ID); err != nil {
		t.Fatal(err)
	}
	// A call already holding the old link must observe the revocation.
	if q, err := (linkPeer{s: a.s, l: link}).PeerQuota(t.Context(), 0); err != nil || len(q.Agents) != 0 {
		t.Fatalf("revoked offer: %+v, %v", q, err)
	}
	a.s.links.Close()
	b.s.links.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	old := oldQuotaPeer{t: t, in: make(chan sessions.Msg, 1), ready: make(chan struct{})}
	old.in <- sessions.Msg{Hello: &sessions.Hello{Node: a.s.self, Wire: sessions.WireNow, Methods: []string{"PeerUsage"}}}
	done := make(chan error, 1)
	go func() { done <- rm.Attach(ctx, old) }()
	select {
	case <-old.ready:
	case err := <-done:
		t.Fatalf("old connection: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got := get(b, "?scope=used"); len(got) != 1 || got[0].Account != "local" {
		t.Fatalf("old peer: %+v", got)
	}
	cancel()
	<-done
	if got := get(b, "?scope=used"); len(got) != 1 || got[0].Account != "local" {
		t.Fatalf("offline peer: %+v", got)
	}
}
