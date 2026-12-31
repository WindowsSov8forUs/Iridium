package ownership

import (
	"context"
	"testing"
)

type autoMemStore struct {
	recs map[string]Record
	far  map[string]FarSnapshot
}

func (m *autoMemStore) Get(sid string) (Record, bool, error) { r, ok := m.recs[sid]; return r, ok, nil }
func (m *autoMemStore) Put(r Record) error                   { m.recs[r.Session] = r; return nil }
func (m *autoMemStore) Delete(sid string) error              { delete(m.recs, sid); return nil }
func (m *autoMemStore) List() ([]Record, error) {
	out := make([]Record, 0, len(m.recs))
	for _, r := range m.recs {
		out = append(out, r)
	}
	return out, nil
}
func (m *autoMemStore) FarSeq(string) (int64, error)                     { return 0, nil }
func (m *autoMemStore) BumpFarSeq(string) (int64, error)                 { return 1, nil }
func (m *autoMemStore) MarkFarDirty(string, string) error                { return nil }
func (m *autoMemStore) ClearFarDirty(string, string, int64) error        { return nil }
func (m *autoMemStore) FarDirty(string) ([]string, error)                { return nil, nil }
func (m *autoMemStore) GetFarOwnership(sid string) (FarSnapshot, bool, error) {
	s, ok := m.far[sid]
	return s, ok, nil
}
func (m *autoMemStore) PutFarOwnership(sid string, s FarSnapshot) error { m.far[sid] = s; return nil }
func (m *autoMemStore) DeleteFarSyncState(string) error                 { return nil }

type autoMemHost struct {
	seats    []Seat
	working  bool
	archived bool
	calls    int
	joining  bool
}

func (h *autoMemHost) Node() string                                       { return "R" }
func (h *autoMemHost) Now() int64                                         { return 100 }
func (h *autoMemHost) LocalChannels(string) ([]Seat, error)               { return h.seats, nil }
func (h *autoMemHost) LocalArchivedChannels(string) ([]string, error)     { return nil, nil }
func (h *autoMemHost) AllLocalSeatedAgents() ([]string, error)            { return []string{"s1"}, nil }
func (h *autoMemHost) LocalSessions() ([]LocalSessionInfo, error)         { return []LocalSessionInfo{{Session: "s1", Archived: h.archived}}, nil }
func (h *autoMemHost) ChannelAgents(string) []string                      { return []string{"s1"} }
func (h *autoMemHost) FarApp(string) string                               { return "" }
func (h *autoMemHost) FarSessionsOf(string) ([]string, error)             { return nil, nil }
func (h *autoMemHost) SessionExists(string) (bool, bool, error)           { return true, h.archived, nil }
func (h *autoMemHost) PeerOnline(string) bool                             { return false }
func (h *autoMemHost) PeerSupportsOwnership(string) bool                  { return true }
func (h *autoMemHost) PeerHolds(string, string) (bool, bool)              { return false, false }
func (h *autoMemHost) PeersHolding(string) ([]string, error)              { return nil, nil }
func (h *autoMemHost) ChannelSharedWithPeer(string, string) bool          { return false }
func (h *autoMemHost) SendSyncOwnership(context.Context, string, []byte) ([]byte, error) {
	return nil, nil
}
func (h *autoMemHost) SendSyncSession(context.Context, string, []byte) ([]byte, error) {
	return nil, nil
}
func (h *autoMemHost) PushOwnership(context.Context, string, []byte) error { return nil }
func (h *autoMemHost) ArchiveOwned(context.Context, []string) error        { h.calls++; h.archived = true; return nil }
func (h *autoMemHost) IsWorking(string) bool                               { return h.working }
func (h *autoMemHost) PeerJoining(string, string) bool                     { return h.joining }
func (h *autoMemHost) OnOwnerArchived(string)                              {}
func (h *autoMemHost) OnOwnerCleared(string, string)                       {}
func (h *autoMemHost) ClearedTo(string) string                             { return "" }
func (h *autoMemHost) LegacyFacts(string) (LegacyFacts, error)             { return LegacyFacts{HasSpawned: true, SpawnedChannel: "c1"}, nil }
func (h *autoMemHost) Logf(string, ...any)                                 {}

func TestAutoArchiveWaitsForTurnAndRechecks(t *testing.T) {
	st := &autoMemStore{
		recs: map[string]Record{"s1": {Session: "s1", ForChannel: true, Home: "R/c1", Rev: 1}},
		far:  map[string]FarSnapshot{},
	}
	h := &autoMemHost{seats: []Seat{{Channel: "R/c1", Archived: true, JoinedAt: 1}}, working: true}
	svc := New(st, h)
	defer svc.Close()

	if _, _, _, err := svc.ReconcileStartup(); err != nil {
		t.Fatal(err)
	}
	// Working: must keep home and defer archiving.
	svc.DrainPendingAutoArchives(context.Background())
	if h.calls != 0 || st.recs["s1"].Home != "R/c1" {
		t.Fatalf("archived while working: calls=%d home=%q", h.calls, st.recs["s1"].Home)
	}
	// Channel restored before turn ends: OnTurnEnded must NOT archive.
	h.seats[0].Archived = false
	h.working = false
	svc.OnTurnEnded(context.Background(), "s1")
	if h.calls != 0 {
		t.Fatalf("archived after channel restored: calls=%d", h.calls)
	}
	// Still archived when turn ends: must archive now.
	h.seats[0].Archived = true
	svc.OnTurnEnded(context.Background(), "s1")
	if h.calls != 1 {
		t.Fatalf("expected archive on turn end, got calls=%d", h.calls)
	}
}
