package ownership

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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
func (m *autoMemStore) FarSeq(string) (int64, error)              { return 0, nil }
func (m *autoMemStore) BumpFarSeq(string) (int64, error)          { return 1, nil }
func (m *autoMemStore) MarkFarDirty(string, string) error         { return nil }
func (m *autoMemStore) ClearFarDirty(string, string, int64) error { return nil }
func (m *autoMemStore) FarDirty(string) ([]string, error)         { return nil, nil }
func (m *autoMemStore) GetFarOwnership(sid string) (FarSnapshot, bool, error) {
	s, ok := m.far[sid]
	return s, ok, nil
}
func (m *autoMemStore) ListFarOwnership() (map[string]FarSnapshot, error) {
	out := make(map[string]FarSnapshot, len(m.far))
	for k, v := range m.far {
		out[k] = v
	}
	return out, nil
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

func (h *autoMemHost) Node() string                         { return "R" }
func (h *autoMemHost) Now() int64                           { return 100 }
func (h *autoMemHost) LocalChannels(string) ([]Seat, error) { return h.seats, nil }
func (h *autoMemHost) AllLocalSeats() (map[string][]Seat, map[string]bool, error) {
	return map[string][]Seat{"s1": h.seats}, map[string]bool{"s1": h.archived}, nil
}
func (h *autoMemHost) LocalArchivedChannels(string) ([]string, error) { return nil, nil }
func (h *autoMemHost) AllLocalSeatedAgents() ([]string, error)        { return []string{"s1"}, nil }
func (h *autoMemHost) LocalSessions() ([]LocalSessionInfo, error) {
	return []LocalSessionInfo{{Session: "s1", Archived: h.archived}}, nil
}
func (h *autoMemHost) ChannelAgents(string) []string                  { return []string{"s1"} }
func (h *autoMemHost) FarApp(string) string                           { return "" }
func (h *autoMemHost) FarSessionsOf(string) ([]string, error)         { return nil, nil }
func (h *autoMemHost) SessionExists(string) (bool, bool, error)       { return true, h.archived, nil }
func (h *autoMemHost) PeerSessionExists(s string) (bool, bool, error) { return h.SessionExists(s) }
func (h *autoMemHost) PeerOnline(string) bool                         { return false }
func (h *autoMemHost) PeerSupportsOwnership(string) bool              { return true }
func (h *autoMemHost) PeerHolds(string, string) (bool, bool)          { return false, false }
func (h *autoMemHost) PeersHolding(string) ([]string, error)          { return nil, nil }
func (h *autoMemHost) ChannelSharedWithPeer(string, string) bool      { return false }
func (h *autoMemHost) SendSyncOwnership(context.Context, string, []byte) ([]byte, error) {
	return nil, nil
}
func (h *autoMemHost) SendSyncSession(context.Context, string, []byte) ([]byte, error) {
	return nil, nil
}
func (h *autoMemHost) PushOwnership(context.Context, string, []byte) error { return nil }
func (h *autoMemHost) ArchiveOwned(context.Context, []string, func(string) bool) error {
	h.calls++
	h.archived = true
	return nil
}
func (h *autoMemHost) IsWorking(string) bool           { return h.working }
func (h *autoMemHost) PeerJoining(string, string) bool { return h.joining }
func (h *autoMemHost) OnOwnerArchived(string)          {}
func (h *autoMemHost) OnOwnerCleared(string, string)   {}
func (h *autoMemHost) ClearedTo(string) string         { return "" }
func (h *autoMemHost) LegacyFacts(string) (LegacyFacts, error) {
	return LegacyFacts{HasSpawned: true, SpawnedChannel: "c1"}, nil
}
func (h *autoMemHost) Logf(string, ...any) {}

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

func (h *retryMemHost) PeerOnline(string) bool                 { return h.online }
func (h *retryMemHost) PeerHolds(string, string) (bool, bool)  { return true, true }
func (h *retryMemHost) FarSessionsOf(string) ([]string, error) { return []string{"s1"}, nil }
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

type hookFarStore struct {
	mu sync.Mutex
	*autoMemStore
	dirty []string
	onGet func(sid string)
}

func (s *hookFarStore) FarDirty(string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.dirty...), nil
}

func (s *hookFarStore) ClearFarDirty(_ string, sid string, _ int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.dirty[:0]
	for _, d := range s.dirty {
		if d != sid {
			out = append(out, d)
		}
	}
	s.dirty = out
	return nil
}

func (s *hookFarStore) GetFarOwnership(sid string) (FarSnapshot, bool, error) {
	s.mu.Lock()
	snap, ok, err := s.autoMemStore.GetFarOwnership(sid)
	onGet := s.onGet
	s.mu.Unlock()
	if onGet != nil {
		onGet(sid)
	}
	return snap, ok, err
}

func (s *hookFarStore) PutFarOwnership(sid string, snap FarSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.autoMemStore.PutFarOwnership(sid, snap)
}

type staleReplyHost struct {
	*autoMemHost
	node   string
	farApp string
	reply  func() ([]byte, error)
}

func (h *staleReplyHost) Node() string           { return h.node }
func (h *staleReplyHost) PeerOnline(string) bool { return true }
func (h *staleReplyHost) FarApp(string) string   { return h.farApp }
func (h *staleReplyHost) SendSyncSession(context.Context, string, []byte) ([]byte, error) {
	return h.reply()
}

func TestSyncReplyDoesNotOverwriteNewerPush(t *testing.T) {
	inGet := make(chan struct{}, 1)
	releaseGet := make(chan struct{})
	st := &hookFarStore{
		autoMemStore: &autoMemStore{
			recs: map[string]Record{},
			far: map[string]FarSnapshot{
				"s1": {
					Epoch: 10,
					Rev:   1,
					View:  PeerView{Session: "s1", Node: "R", RunsIn: []Seat{{Channel: "A/ca", Name: "ca"}}},
				},
			},
		},
		dirty: []string{"s1"},
	}
	host := &staleReplyHost{
		autoMemHost: &autoMemHost{},
		node:        "A",
		farApp:      "R",
		reply: func() ([]byte, error) {
			return json.Marshal(SyncSessionResp{
				Session: "s1",
				AckSeq:  1,
				Rev:     2,
				View:    PeerView{Session: "s1", Node: "R", RunsIn: []Seat{{Channel: "A/ca", Name: "ca"}}},
			})
		},
	}
	svc := New(st, host)
	defer svc.Close()
	svc.peerSendEpoch["R"] = 10

	// Pause flushDirtyPeer right after it reads rev=1 so HandleOwnershipPush
	// attempts to write rev=3 at the exact interleaving window (#4209).
	var armed atomic.Bool
	armed.Store(true)
	st.onGet = func(sid string) {
		if sid == "s1" && armed.CompareAndSwap(true, false) {
			inGet <- struct{}{}
			<-releaseGet
		}
	}

	syncDone := make(chan bool, 1)
	go func() { syncDone <- svc.flushDirtyPeer(context.Background(), "R") }()
	<-inGet

	rawPush, _ := json.Marshal(OwnershipPush{
		Epoch:   10,
		Session: "s1",
		Rev:     3,
		View: PeerView{
			Session: "s1",
			Node:    "R",
			RunsIn:  []Seat{{Channel: "A/ca", Name: "ca"}, {Channel: "R/cr", Name: "cr"}},
		},
	})
	pushDone := make(chan error, 1)
	go func() { pushDone <- svc.HandleOwnershipPush(context.Background(), "R", rawPush) }()
	select {
	case err := <-pushDone:
		close(releaseGet)
		<-syncDone
		t.Fatalf("push bypassed sessionLock while flushDirtyPeer held snapshot read (err=%v)", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(releaseGet)
	if err := <-pushDone; err != nil {
		t.Fatalf("push failed: %v", err)
	}
	if !<-syncDone {
		t.Fatal("flushDirtyPeer returned false")
	}
	got, ok, err := st.autoMemStore.GetFarOwnership("s1")
	if err != nil || !ok || got.Rev != 3 || len(got.View.RunsIn) != 2 {
		t.Fatalf("expected rev=3 with 2 seats preserved, got ok=%v err=%v snap=%+v", ok, err, got)
	}
}

type snapRaceHost struct {
	*autoMemHost
	sess     func() []byte
	first    func() []byte
	archived []string
}

func (h *snapRaceHost) Node() string                           { return "A" }
func (h *snapRaceHost) PeerOnline(string) bool                 { return true }
func (h *snapRaceHost) FarApp(string) string                   { return "R" }
func (h *snapRaceHost) FarSessionsOf(string) ([]string, error) { return []string{"s1", "s2"}, nil }
func (h *snapRaceHost) OnOwnerArchived(sid string)             { h.archived = append(h.archived, sid) }
func (h *snapRaceHost) SendSyncSession(context.Context, string, []byte) ([]byte, error) {
	return h.sess(), nil
}
func (h *snapRaceHost) SendSyncOwnership(context.Context, string, []byte) ([]byte, error) {
	return h.first(), nil
}

type snapRaceStore struct {
	*hookFarStore
	onPut func(string)
}

func (s *snapRaceStore) PutFarOwnership(sid string, f FarSnapshot) error {
	err := s.hookFarStore.PutFarOwnership(sid, f)
	if g := s.onPut; g != nil {
		g(sid)
	}
	return err
}

func testPeerView(sid, cr string, rev int64, archived bool) PeerView {
	v := PeerView{Session: sid, Node: "R", Rev: rev, Archived: archived, RunsIn: []Seat{{Channel: "A/ca", Name: "ca"}}}
	if cr != "" {
		v.RunsIn = append(v.RunsIn, Seat{Channel: "R/cr", Name: cr})
	}
	return v
}

func testPeerPush(epoch int64, sid, cr string, rev int64) json.RawMessage {
	b, _ := json.Marshal(OwnershipPush{Epoch: epoch, Session: sid, Rev: rev, View: testPeerView(sid, cr, rev, false)})
	return b
}

// A same-rev rename push arriving ahead of a SyncSession reply must not be overwritten (#4228).
func TestRenameOvertakesReply(t *testing.T) {
	st := &snapRaceStore{hookFarStore: &hookFarStore{autoMemStore: &autoMemStore{
		recs: map[string]Record{},
		far:  map[string]FarSnapshot{"s1": {Epoch: 10, Rev: 2, View: testPeerView("s1", "", 2, false)}},
	}, dirty: []string{"s1"}}}
	h := &snapRaceHost{autoMemHost: &autoMemHost{}}
	svc := New(st, h)
	defer svc.Close()
	svc.peerSendEpoch["R"] = 10
	h.sess = func() []byte {
		b, _ := json.Marshal(SyncSessionResp{Session: "s1", AckSeq: 1, Rev: 3, View: testPeerView("s1", "OLD", 3, false)})
		if err := svc.HandleOwnershipPush(context.Background(), "R", testPeerPush(10, "s1", "NEW", 3)); err != nil {
			t.Error(err)
		}
		return b
	}
	svc.flushDirtyPeer(context.Background(), "R")
	got, _, _ := st.autoMemStore.GetFarOwnership("s1")
	if n := got.View.RunsIn[len(got.View.RunsIn)-1].Name; n != "NEW" {
		t.Fatalf("name at A is %q, want NEW (rev %d)", n, got.Rev)
	}
}

// A newer push on the same handshake epoch arriving while earlier first-packet results
// are written must neither be overwritten nor trigger OnOwnerArchived from the stale result (#4228).
func TestPushDuringFirstPacket(t *testing.T) {
	st := &snapRaceStore{hookFarStore: &hookFarStore{autoMemStore: &autoMemStore{
		recs: map[string]Record{},
		far:  map[string]FarSnapshot{},
	}}}
	h := &snapRaceHost{autoMemHost: &autoMemHost{}}
	svc := New(st, h)
	defer svc.Close()
	h.first = func() []byte {
		b, _ := json.Marshal(SyncOwnershipResp{Epoch: 20, Results: []SyncSessionResult{
			{Session: "s1", Rev: 2, View: testPeerView("s1", "", 2, false)},
			{Session: "s2", Rev: 2, View: testPeerView("s2", "", 2, true)},
		}})
		return b
	}
	done := false
	st.onPut = func(sid string) {
		if sid == "s1" && !done {
			done = true
			if err := svc.HandleOwnershipPush(context.Background(), "R", testPeerPush(20, "s2", "cr", 3)); err != nil {
				t.Error(err)
			}
		}
	}
	if err := svc.OnPeerConnected(context.Background(), "R"); err != nil {
		t.Fatal(err)
	}
	got, _, _ := st.autoMemStore.GetFarOwnership("s2")
	if got.Rev != 3 || got.View.Archived {
		t.Fatalf("s2 at A is rev=%d archived=%v, want rev=3 archived=false", got.Rev, got.View.Archived)
	}
	if len(h.archived) != 0 {
		t.Fatalf("stale first-packet result triggered OnOwnerArchived: %v", h.archived)
	}
}

type countingSnapStore struct {
	*autoMemStore
	listCalls    int
	listFarCalls int
	getCalls     int
}

func (c *countingSnapStore) List() ([]Record, error) {
	c.listCalls++
	return c.autoMemStore.List()
}
func (c *countingSnapStore) ListFarOwnership() (map[string]FarSnapshot, error) {
	c.listFarCalls++
	return c.autoMemStore.ListFarOwnership()
}
func (c *countingSnapStore) Get(sid string) (Record, bool, error) {
	c.getCalls++
	return c.autoMemStore.Get(sid)
}

type countingSnapHost struct {
	*autoMemHost
	allSeatsCalls int
	seatsByID     map[string][]Seat
	archByID      map[string]bool
}

func (h *countingSnapHost) LocalChannels(sid string) ([]Seat, error) { return h.seatsByID[sid], nil }
func (h *countingSnapHost) SessionExists(sid string) (bool, bool, error) {
	return true, h.archByID[sid], nil
}
func (h *countingSnapHost) PeerSessionExists(sid string) (bool, bool, error) {
	return h.SessionExists(sid)
}
func (h *countingSnapHost) AllLocalSeats() (map[string][]Seat, map[string]bool, error) {
	h.allSeatsCalls++
	return h.seatsByID, h.archByID, nil
}

func TestSnapshotConstantReadsAndParity(t *testing.T) {
	check := func(n int) (listCalls, listFarCalls, allSeatsCalls, getCalls int) {
		st := &countingSnapStore{autoMemStore: &autoMemStore{recs: map[string]Record{}, far: map[string]FarSnapshot{}}}
		h := &countingSnapHost{autoMemHost: &autoMemHost{}, seatsByID: map[string][]Seat{}, archByID: map[string]bool{}}
		for i := range n {
			sid := "s" + string(rune('a'+i))
			ch := "ch" + string(rune('a'+i))
			arch := i%3 == 0
			st.recs[sid] = Record{
				Session:    sid,
				ForChannel: true,
				Home:       FullChannel("R", ch),
				Rev:        int64(i + 1),
			}
			h.seatsByID[sid] = []Seat{{Channel: FullChannel("R", ch), Archived: arch, JoinedAt: int64(i)}}
			h.archByID[sid] = i%5 == 0
			st.far["far-"+sid] = FarSnapshot{Epoch: 1, Rev: int64(i + 1), View: PeerView{Session: "far-" + sid, Node: "P"}}
		}
		svc := New(st, h)
		defer svc.Close()
		snap, err := svc.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		listCalls, listFarCalls, allSeatsCalls, getCalls = st.listCalls, st.listFarCalls, h.allSeatsCalls, st.getCalls
		for i := range n {
			sid := "s" + string(rune('a'+i))
			ch := "ch" + string(rune('a'+i))
			v1, ok1 := svc.Inspect(sid)
			v2, ok2 := snap.Inspect(sid)
			if ok1 != ok2 || v1.Home != v2.Home || v1.Archived != v2.Archived || v1.Rev != v2.Rev || len(v1.RunsIn) != len(v2.RunsIn) {
				t.Fatalf("Inspect mismatch for %s: svc=(%v,%+v) snap=(%v,%+v)", sid, ok1, v1, ok2, v2)
			}
			if svc.HomeOf(sid) != snap.HomeOf(sid) {
				t.Fatalf("HomeOf mismatch for %s", sid)
			}
			leave1, _ := svc.CheckLeave(sid, ch)
			leave2 := snap.CheckLeave(sid, ch)
			if leave1 != leave2 {
				t.Fatalf("CheckLeave mismatch for %s: svc=%v snap=%v", sid, leave1, leave2)
			}
			f1, fok1 := svc.FarSnapshot("far-" + sid)
			f2, fok2 := snap.FarSnapshot("far-" + sid)
			if fok1 != fok2 || f1.Rev != f2.Rev {
				t.Fatalf("FarSnapshot mismatch for %s", sid)
			}
		}
		return listCalls, listFarCalls, allSeatsCalls, getCalls
	}
	l2, lf2, as2, g2 := check(2)
	l20, lf20, as20, g20 := check(20)
	if l2 != 1 || lf2 != 1 || as2 != 1 || g2 != 0 || l20 != 1 || lf20 != 1 || as20 != 1 || g20 != 0 {
		t.Fatalf("expected constant (1,1,1,0) reads, got n=2:(%d,%d,%d,%d) n=20:(%d,%d,%d,%d)", l2, lf2, as2, g2, l20, lf20, as20, g20)
	}
}

type authTestHost struct {
	autoMemHost
	cleared map[string]string
	exists  map[string]bool
	arch    map[string]bool
	held    map[string]map[string]bool
	drove   map[string][]string
}

func (h *authTestHost) ClearedTo(old string) string { return h.cleared[old] }
func (h *authTestHost) SessionExists(sid string) (bool, bool, error) {
	return h.exists[sid], h.arch[sid], nil
}
func (h *authTestHost) PeerSessionExists(sid string) (bool, bool, error) {
	return h.SessionExists(sid)
}
func (h *authTestHost) LocalChannels(string) ([]Seat, error) { return nil, nil }
func (h *authTestHost) PeerHolds(peer, sid string) (bool, bool) {
	if m := h.held[sid]; m != nil && m[peer] {
		return true, true
	}
	return false, false
}
func (h *authTestHost) LegacyFacts(sid string) (LegacyFacts, error) {
	return LegacyFacts{DrovePeers: h.drove[sid]}, nil
}

func TestSyncAuthBeforeReply(t *testing.T) {
	ctx := context.Background()
	st := &autoMemStore{
		recs: map[string]Record{
			// /clear moved the record from "old" to "new" (peer "A" holds "new").
			"new": {
				Session:      "new",
				ForChannel:   true,
				Home:         "A/ch1",
				Rev:          3,
				RemoteRunsIn: []Seat{{Channel: "A/ch1", Name: "alpha", JoinedAt: 10}},
			},
		},
		far: map[string]FarSnapshot{},
	}
	h := &authTestHost{
		cleared: map[string]string{"old": "new"},
		exists:  map[string]bool{"old": true, "new": true},
		arch:    map[string]bool{"old": true, "new": false},
		held:    map[string]map[string]bool{"new": {"A": true}},
		drove:   map[string][]string{"old": {"B"}},
	}
	svc := New(st, h)
	defer svc.Close()

	syncOne := func(peer, sid string, seq int64) SyncSessionResult {
		raw, err := json.Marshal(SyncOwnershipReq{Sessions: []SyncSessionItem{{
			Session:  sid,
			Seq:      seq,
			Channels: []Seat{{Channel: peer + "/ch1", JoinedAt: 10}},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := svc.HandleSyncOwnership(ctx, peer, raw)
		if err != nil {
			t.Fatal(err)
		}
		var resp SyncOwnershipResp
		if err := json.Unmarshal(reply, &resp); err != nil {
			t.Fatal(err)
		}
		if len(resp.Results) != 1 {
			t.Fatalf("expected 1 result, got %d", len(resp.Results))
		}
		return resp.Results[0]
	}

	// 1. Authorized peer A (record moved to "new") follows ClearedTo.
	resA := syncOne("A", "old", 5)
	if resA.Rejected != "" || resA.ClearedTo != "new" || resA.View.Session != "new" || resA.Rev != 3 {
		t.Fatalf("authorized peer A failed to follow clear: %+v", resA)
	}

	// 2. Peer B with drove: on "old" also follows ClearedTo.
	resB := syncOne("B", "old", 2)
	if resB.Rejected != "" || resB.ClearedTo != "new" || resB.View.Session != "new" {
		t.Fatalf("drove peer B failed to follow clear: %+v", resB)
	}

	// 3. Unrelated peer D reporting cleared "old" gets rejected without ClearedTo/View,
	// matching fabricated "missing-sid".
	resD := syncOne("D", "old", 7)
	resFake := syncOne("D", "missing-sid", 7)
	if resD.Rejected == "" || resD.ClearedTo != "" || resD.Rev != 0 || resD.AckSeq != 0 || resD.View.Session != "" || resD.View.Home != "" || resD.Ignored || resD.Retryable {
		t.Fatalf("unrelated peer D leaked cleared session info: %+v", resD)
	}
	if resFake.Rejected == "" {
		t.Fatalf("expected fabricated sid to be rejected: %+v", resFake)
	}
	if (resD.ClearedTo != resFake.ClearedTo) || (resD.Rev != resFake.Rev) || (resD.AckSeq != resFake.AckSeq) || (resD.Ignored != resFake.Ignored) || (resD.Retryable != resFake.Retryable) || (resD.View.Session != resFake.View.Session) {
		t.Fatalf("cleared vs fabricated response differed: cleared=%+v fake=%+v", resD, resFake)
	}

	// 4. Unrelated peer D sending SyncSession with Seq=0 (<= prevSeq 0) must NOT receive PeerView.
	// Initialize D's epoch first via empty handshake.
	hsRaw, _ := json.Marshal(SyncOwnershipReq{})
	hsReply, err := svc.HandleSyncOwnership(ctx, "D", hsRaw)
	if err != nil {
		t.Fatal(err)
	}
	var hsResp SyncOwnershipResp
	if err := json.Unmarshal(hsReply, &hsResp); err != nil {
		t.Fatal(err)
	}
	sendZero := func(sid string) SyncSessionResp {
		raw, _ := json.Marshal(SyncSessionReq{Epoch: hsResp.Epoch, Session: sid, Seq: 0})
		reply, err := svc.HandleSyncSession(ctx, "D", raw)
		if err != nil {
			t.Fatal(err)
		}
		var resp SyncSessionResp
		if err := json.Unmarshal(reply, &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}
	zReal := sendZero("new")
	zFake := sendZero("missing-sid")
	if zReal.Rejected == "" || zReal.Rev != 0 || zReal.Ignored || zReal.View.Session != "" || zReal.View.Rev != 0 {
		t.Fatalf("unrelated peer D leaked view via Seq=0 SyncSession: %+v", zReal)
	}
	if zFake.Rejected == "" || zReal.Ignored != zFake.Ignored || zReal.Rev != zFake.Rev || zReal.AckSeq != zFake.AckSeq {
		t.Fatalf("real vs fabricated Seq=0 SyncSession differed: real=%+v fake=%+v", zReal, zFake)
	}
}

func TestArchiveFromHomeAuthBeforeRev(t *testing.T) {
	ctx := context.Background()
	st := &autoMemStore{
		recs: map[string]Record{
			"s1": {
				Session:      "s1",
				ForChannel:   true,
				Home:         "R/cr", // ownership moved away from A/ch1
				Rev:          3,
				RemoteRunsIn: []Seat{{Channel: "A/ch1", JoinedAt: 10}},
			},
		},
		far: map[string]FarSnapshot{},
	}
	h := &authTestHost{
		exists: map[string]bool{"s1": true},
		held:   map[string]map[string]bool{"s1": {"A": true}},
	}
	svc := New(st, h)
	defer svc.Close()

	ask := func(peer, sid, ch string, rev int64) ArchiveFromHomeResp {
		raw, err := json.Marshal(ArchiveFromHomeReq{Session: sid, Channel: ch, ExpectedRev: rev, AllowShared: true})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := svc.HandleArchiveFromHome(ctx, peer, raw)
		if err != nil {
			t.Fatal(err)
		}
		var resp ArchiveFromHomeResp
		if err := json.Unmarshal(reply, &resp); err != nil {
			t.Fatal(err)
		}
		return resp
	}

	fake := ask("nobody", "missing-sid", "x", 999)
	realWrongRev := ask("nobody", "s1", "x", 999)
	realRightRev := ask("nobody", "s1", "x", 3)
	if fake.Status != 403 || realWrongRev.Status != 403 || realWrongRev.Error != fake.Error || realRightRev.Status != 403 || realRightRev.Error != fake.Error {
		t.Fatalf("stranger leaked existence/rev: fake=%+v wrongRev=%+v rightRev=%+v", fake, realWrongRev, realRightRev)
	}
	// Related peer A whose home moved from A/ch1 (rev 2) to R/cr (rev 3) must still get 409.
	stale := ask("A", "s1", "ch1", 2)
	if stale.Status != 409 {
		t.Fatalf("related peer with stale rev expected 409, got %+v", stale)
	}
	// Related peer A with current rev 3 (no longer home) gets 403.
	notHome := ask("A", "s1", "ch1", 3)
	if notHome.Status != 403 {
		t.Fatalf("related peer with current rev but non-home expected 403, got %+v", notHome)
	}
}
