package ownership

import (
	"context"
	"encoding/json"
	"errors"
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

type retryMemStore struct {
	autoMemStore
	seq   map[string]int64
	dirty map[string][]string
}

func (m *retryMemStore) FarSeq(sid string) (int64, error) { return m.seq[sid], nil }
func (m *retryMemStore) BumpFarSeq(sid string) (int64, error) {
	m.seq[sid]++
	return m.seq[sid], nil
}
func (m *retryMemStore) MarkFarDirty(peer, sid string) error {
	for _, s := range m.dirty[peer] {
		if s == sid {
			return nil
		}
	}
	m.dirty[peer] = append(m.dirty[peer], sid)
	return nil
}
func (m *retryMemStore) ClearFarDirty(peer, sid string, ackSeq int64) error {
	if ackSeq < m.seq[sid] {
		return nil
	}
	var keep []string
	for _, s := range m.dirty[peer] {
		if s != sid {
			keep = append(keep, s)
		}
	}
	m.dirty[peer] = keep
	return nil
}
func (m *retryMemStore) FarDirty(peer string) ([]string, error) {
	out := make([]string, len(m.dirty[peer]))
	copy(out, m.dirty[peer])
	return out, nil
}

type retryMemHost struct {
	autoMemHost
	online   bool
	onHS     func([]byte) ([]byte, error)
	onSync   func([]byte) ([]byte, error)
	hsCalls  int
	syncReqs []SyncSessionReq
}

func (h *retryMemHost) PeerOnline(string) bool                  { return h.online }
func (h *retryMemHost) PeerHolds(string, string) (bool, bool)   { return true, true }
func (h *retryMemHost) FarSessionsOf(string) ([]string, error)  { return []string{"s1"}, nil }
func (h *retryMemHost) SendSyncOwnership(_ context.Context, _ string, raw []byte) ([]byte, error) {
	h.hsCalls++
	if h.onHS != nil {
		return h.onHS(raw)
	}
	return json.Marshal(SyncOwnershipResp{Epoch: 2, Results: []SyncSessionResult{{Session: "s1", AckSeq: 1}}})
}
func (h *retryMemHost) SendSyncSession(_ context.Context, _ string, raw []byte) ([]byte, error) {
	var req SyncSessionReq
	_ = json.Unmarshal(raw, &req)
	h.syncReqs = append(h.syncReqs, req)
	if h.onSync != nil {
		return h.onSync(raw)
	}
	return json.Marshal(SyncSessionResp{Session: req.Session, AckSeq: req.Seq})
}

func TestRetrySyncUsesAutoFlag(t *testing.T) {
	// 1. Live send fails with Retryable -> retry sends Auto=true.
	st := &retryMemStore{
		autoMemStore: autoMemStore{recs: map[string]Record{}, far: map[string]FarSnapshot{}},
		seq:          map[string]int64{},
		dirty:        map[string][]string{},
	}
	attempt := 0
	h := &retryMemHost{
		autoMemHost: autoMemHost{seats: []Seat{{Channel: "A/c1", Archived: true, JoinedAt: 1}}},
		online:      true,
		onSync: func([]byte) ([]byte, error) {
			attempt++
			if attempt == 1 {
				return json.Marshal(SyncSessionResp{Session: "s1", Retryable: true})
			}
			return json.Marshal(SyncSessionResp{Session: "s1", AckSeq: 1})
		},
	}
	svc := New(st, h)
	defer svc.Close()
	svc.peerSendEpoch["R"] = 1

	if err := svc.markFarChanged("R", "s1", false); err != nil {
		t.Fatal(err)
	}
	// Reset auto for the live attempt so we specifically verify retry flips Auto=true.
	svc.clearSyncAutoIfClean("R", "s1", 1)
	if svc.flushDirtyPeer(context.Background(), "R") {
		t.Fatal("expected first attempt to return false on Retryable")
	}
	if len(h.syncReqs) != 1 || h.syncReqs[0].Auto {
		t.Fatalf("expected live first attempt with Auto=false, got %+v", h.syncReqs)
	}
	if !svc.flushDirtyPeer(context.Background(), "R") {
		t.Fatal("expected second attempt to succeed")
	}
	if len(h.syncReqs) != 2 || !h.syncReqs[1].Auto {
		t.Fatalf("expected retry attempt with Auto=true, got %+v", h.syncReqs)
	}

	// 2. Transport error on SendSyncSession resets epoch and marks Auto=true so retry uses SyncOwnership.
	h.syncReqs = nil
	h.hsCalls = 0
	h.onSync = func([]byte) ([]byte, error) { return nil, errors.New("broken pipe") }
	if err := svc.markFarChanged("R", "s1", false); err != nil {
		t.Fatal(err)
	}
	svc.clearSyncAutoIfClean("R", "s1", st.seq["s1"])
	if svc.flushDirtyPeer(context.Background(), "R") {
		t.Fatal("expected transport error to return false")
	}
	if svc.peerEpoch("R") != 0 || !svc.isSyncAuto("R", "s1") {
		t.Fatalf("expected epoch reset and syncAuto=true after error, got epoch=%d auto=%v", svc.peerEpoch("R"), svc.isSyncAuto("R", "s1"))
	}
	h.onSync = nil
	h.onHS = func([]byte) ([]byte, error) {
		return json.Marshal(SyncOwnershipResp{Epoch: 3, Results: []SyncSessionResult{{Session: "s1", AckSeq: st.seq["s1"]}}})
	}
	if !svc.flushDirtyPeer(context.Background(), "R") {
		t.Fatal("expected retry handshake to succeed")
	}
	if h.hsCalls != 1 {
		t.Fatalf("expected retry to go through SyncOwnership first packet, got hsCalls=%d", h.hsCalls)
	}

	// 3. Offline change stays Auto=true even if a stale non-zero epoch is still cached.
	h.online = false
	svc.peerSendEpoch["R"] = 3
	if err := svc.markFarChanged("R", "s1", false); err != nil {
		t.Fatal(err)
	}
	h.online = true
	h.syncReqs = nil
	if !svc.flushDirtyPeer(context.Background(), "R") {
		t.Fatal("expected offline catch-up flush to succeed")
	}
	if len(h.syncReqs) != 1 || !h.syncReqs[0].Auto {
		t.Fatalf("expected offline catch-up SyncSession with Auto=true, got %+v", h.syncReqs)
	}

	// 4. Receiver HandleSyncSession: Auto=true defers while working; Auto=false archives immediately.
	rst := &retryMemStore{
		autoMemStore: autoMemStore{
			recs: map[string]Record{"s1": {Session: "s1", ForChannel: true, Home: "A/c1", RemoteRunsIn: []Seat{{Channel: "A/c1", JoinedAt: 1}}, Rev: 1}},
			far:  map[string]FarSnapshot{},
		},
		seq:   map[string]int64{},
		dirty: map[string][]string{},
	}
	rh := &retryMemHost{
		autoMemHost: autoMemHost{working: true},
		online:      true,
	}
	rsvc := New(rst, rh)
	defer rsvc.Close()
	rsvc.peerRecvEpoch["A"] = 10
	rsvc.peerLastSeq["A"] = map[string]int64{}

	rawAuto, _ := json.Marshal(SyncSessionReq{
		Epoch: 10, Session: "s1", Seq: 1, Auto: true,
		Channels: []Seat{{Channel: "A/c1", Archived: true, JoinedAt: 1}},
	})
	if _, err := rsvc.HandleSyncSession(context.Background(), "A", rawAuto); err != nil {
		t.Fatal(err)
	}
	if rh.calls != 0 {
		t.Fatalf("expected Auto=true while working to defer archive, got calls=%d", rh.calls)
	}
	rh.working = false
	rsvc.OnTurnEnded(context.Background(), "s1")
	if rh.calls != 1 {
		t.Fatalf("expected deferred Auto=true archive on turn end, got calls=%d", rh.calls)
	}

	// Reset and verify Auto=false still archives immediately while working.
	rst.recs["s1"] = Record{Session: "s1", ForChannel: true, Home: "A/c1", RemoteRunsIn: []Seat{{Channel: "A/c1", JoinedAt: 1}}, Rev: 1}
	rh.archived = false
	rh.calls = 0
	rh.working = true
	rawLive, _ := json.Marshal(SyncSessionReq{
		Epoch: 10, Session: "s1", Seq: 2, Auto: false,
		Channels: []Seat{{Channel: "A/c1", Archived: true, JoinedAt: 1}},
	})
	if _, err := rsvc.HandleSyncSession(context.Background(), "A", rawLive); err != nil {
		t.Fatal(err)
	}
	if rh.calls != 1 {
		t.Fatalf("expected Auto=false while working to archive immediately, got calls=%d", rh.calls)
	}
}
