package ownership

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Store is the persistence contract implemented by internal/store/ownership.go.
type Store interface {
	Get(session string) (Record, bool, error)
	Put(rec Record) error
	Delete(session string) error
	List() ([]Record, error)

	FarSeq(session string) (int64, error)
	BumpFarSeq(session string) (int64, error)
	MarkFarDirty(peer, session string) error
	ClearFarDirty(peer, session string, seq int64) error
	FarDirty(peer string) ([]string, error)
	GetFarOwnership(session string) (FarSnapshot, bool, error)
	PutFarOwnership(session string, snap FarSnapshot) error
	DeleteFarSyncState(session string) error
}

// Host is the minimal runtime contract wired by server (mirroring relay.Host).
// It carries zero user/permission semantics. Read methods return errors so
// callers abort rather than writing corrupt state on transient failures.
type Host interface {
	Node() string
	Now() int64
	LocalChannels(session string) ([]Seat, error)
	LocalArchivedChannels(session string) ([]string, error)
	AllLocalSeatedAgents() ([]string, error)
	LocalSessions() ([]LocalSessionInfo, error)
	ChannelAgents(ch string) []string
	FarApp(session string) string
	FarSessionsOf(peer string) ([]string, error)
	SessionExists(session string) (exists, archived bool, err error)
	PeerOnline(peer string) bool
	PeerSupportsOwnership(peer string) bool
	PeerHolds(peer, session string) (forPeer, ok bool)
	PeersHolding(session string) ([]string, error)
	ChannelSharedWithPeer(chID, peer string) bool
	SendSyncOwnership(ctx context.Context, peer string, raw []byte) ([]byte, error)
	SendSyncSession(ctx context.Context, peer string, raw []byte) ([]byte, error)
	PushOwnership(ctx context.Context, peer string, raw []byte) error
	LegacyFacts(session string) (LegacyFacts, error)
	Logf(format string, args ...any)
}

// Service coordinates ownership recording, startup reconciliation, and
// cross-node synchronization. In Phase 2 it never stops or archives sessions.
type Service struct {
	st   Store
	host Host

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu        sync.Mutex
	sessLocks map[string]*sync.Mutex
	peerLocks map[string]*sync.Mutex

	syncMu        sync.Mutex
	epochSeq      atomic.Int64
	peerRecvEpoch map[string]int64                    // R's epoch assigned to connected channel node A
	peerLastSeq   map[string]map[string]int64         // R's last accepted seq per [A][sid]
	peerSendEpoch map[string]int64                    // A's latest epoch received from running node R
	pendingPushes map[string]map[string]OwnershipPush // pushes received before SyncOwnership returned

	retryMu    sync.Mutex
	closed     bool
	syncActive map[string]bool
	pushActive map[string]bool
	retrying   map[string]bool
	pushDirty  map[string]map[string]int64
}

// New creates an ownership Service over st and host.
func New(st Store, host Host) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		st:            st,
		host:          host,
		ctx:           ctx,
		cancel:        cancel,
		sessLocks:     make(map[string]*sync.Mutex),
		peerLocks:     make(map[string]*sync.Mutex),
		peerRecvEpoch: make(map[string]int64),
		peerLastSeq:   make(map[string]map[string]int64),
		peerSendEpoch: make(map[string]int64),
		pendingPushes: make(map[string]map[string]OwnershipPush),
		syncActive:    make(map[string]bool),
		pushActive:    make(map[string]bool),
		retrying:      make(map[string]bool),
		pushDirty:     make(map[string]map[string]int64),
	}
	s.epochSeq.Store(time.Now().UnixNano())
	return s
}

// Close cancels background retries and waits for them to exit.
func (s *Service) Close() {
	s.retryMu.Lock()
	s.closed = true
	s.retryMu.Unlock()
	s.cancel()
	s.wg.Wait()
}

func (s *Service) nextEpoch() int64 {
	return s.epochSeq.Add(1)
}

func (s *Service) sessionLock(sid string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.sessLocks[sid]
	if l == nil {
		l = &sync.Mutex{}
		s.sessLocks[sid] = l
	}
	return l
}

func (s *Service) peerSyncLock(peer string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.peerLocks[peer]
	if l == nil {
		l = &sync.Mutex{}
		s.peerLocks[peer] = l
	}
	return l
}

// Inspect returns the unredacted ownership view for session, if known.
func (s *Service) Inspect(sid string) (View, bool) {
	rec, ok, err := s.st.Get(sid)
	if err != nil || !ok {
		return View{}, false
	}
	local, err := s.host.LocalChannels(sid)
	if err != nil {
		return View{}, false
	}
	_, archived, err := s.host.SessionExists(sid)
	if err != nil {
		return View{}, false
	}
	return View{
		Session:       rec.Session,
		Node:          s.host.Node(),
		ForChannel:    rec.ForChannel,
		Home:          rec.Home,
		CreatedBy:     rec.CreatedBy,
		RunsIn:        CombineSeats(local, rec.RemoteRunsIn),
		RecoverableIn: NormalizeStrings(rec.RemoteRecoverableIn),
		Archived:      archived,
		Rev:           rec.Rev,
	}, true
}

// FarSnapshot returns the cached redacted PeerView for a remote session on A.
func (s *Service) FarSnapshot(sid string) (FarSnapshot, bool) {
	snap, ok, err := s.st.GetFarOwnership(sid)
	if err != nil || !ok {
		return FarSnapshot{}, false
	}
	return snap, true
}

// OnJoined records session joining a local channel (called via channel.Service hook).
func (s *Service) OnJoined(_ context.Context, sid, ch string) error {
	if sid == "" || ch == "" {
		return nil
	}
	if app := s.host.FarApp(sid); app != "" {
		return s.markFarChanged(app, sid, true)
	}
	return s.recomputeLocal(sid, nil, true, "")
}

// OnLeft records session leaving a local channel (called via channel.Service hook).
func (s *Service) OnLeft(_ context.Context, sid, ch string) error {
	if sid == "" || ch == "" {
		return nil
	}
	if app := s.host.FarApp(sid); app != "" {
		return s.markFarChanged(app, sid, true)
	}
	return s.recomputeLocal(sid, nil, true, "")
}

// OnChannelArchived records local channels becoming archived and triggers
// async background sync for any far agents seated inside them.
func (s *Service) OnChannelArchived(_ context.Context, channels []string) error {
	return s.handleChannelsState(channels)
}

// OnChannelRestored records local channels becoming active again.
func (s *Service) OnChannelRestored(_ context.Context, channels []string) error {
	return s.handleChannelsState(channels)
}

func (s *Service) handleChannelsState(channels []string) error {
	seen := make(map[string]bool)
	peers := make(map[string]bool)
	var firstErr error
	for _, ch := range channels {
		for _, sid := range s.host.ChannelAgents(ch) {
			if sid == "" || seen[sid] {
				continue
			}
			seen[sid] = true
			var err error
			if app := s.host.FarApp(sid); app != "" {
				err = s.markFarChanged(app, sid, false)
				if err == nil {
					peers[app] = true
				}
			} else {
				err = s.recomputeLocal(sid, nil, true, "")
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	for peer := range peers {
		s.kickPeerSync(peer)
	}
	return firstErr
}

// OnArchived records a local session's archive or restore state change
// (invoked from store.ShowAll/HideAll ONLY when shown actually flipped,
// excluding session/clear.go's in-progress clear via BeginClear/EndClear).
func (s *Service) OnArchived(_ context.Context, sid string, on bool) error {
	if sid == "" || s.host.FarApp(sid) != "" {
		return nil
	}
	return s.recomputeLocal(sid, &on, true, "")
}

// OnCleared pushes ownership after store.MoveAgent atomically moved the row
// from oldSID to nextSID inside its SQLite transaction. If oldSID had been
// archived beforehand without BeginClear, ComputeRecord restores home from
// nextSID's unarchived seats.
func (s *Service) OnCleared(_, nextSID string) {
	if nextSID == "" || s.host.FarApp(nextSID) != "" {
		return
	}
	notArch := false
	_ = s.recomputeLocal(nextSID, &notArch, true, "")
}

// RecordPeerHold records that peer holds sid (from Open/attach/revive).
// Standalone sessions (forPeer == false) keep ForChannel=false and Home="".
func (s *Service) RecordPeerHold(sid, peer string, forPeer bool) error {
	if sid == "" || peer == "" || s.host.FarApp(sid) != "" {
		return nil
	}
	mu := s.sessionLock(sid)
	mu.Lock()
	defer mu.Unlock()
	rec, hasRec, err := s.st.Get(sid)
	if err != nil {
		return err
	}
	local, err := s.host.LocalChannels(sid)
	if err != nil {
		return err
	}
	_, archived, err := s.host.SessionExists(sid)
	if err != nil {
		return err
	}
	leg, err := s.host.LegacyFacts(sid)
	if err != nil {
		return err
	}
	// Ensure leg reflects the just-written held: entry even if caller raced slightly.
	found := false
	for i := range leg.Held {
		if leg.Held[i].Peer == peer {
			if forPeer {
				leg.Held[i].ForPeer = true
			}
			found = true
			break
		}
	}
	if !found {
		leg.Held = append(leg.Held, HeldPeer{Peer: peer, ForPeer: forPeer})
	}
	remote := rec.RemoteRunsIn
	if !RecordHasPeer(rec, peer) {
		remote = NormalizeSeats(append(slices.Clone(remote), Seat{
			Channel:  FullChannel(peer, "*"),
			Archived: false,
			JoinedAt: s.host.Now(),
		}))
	}
	next := ComputeRecord(ComputeInput{
		Node:        s.host.Node(),
		Session:     sid,
		Prev:        rec,
		HasPrev:     hasRec,
		LocalSeats:  local,
		RemoteSeats: remote,
		RemoteRecov: rec.RemoteRecoverableIn,
		Archived:    archived,
		Legacy:      leg,
	})
	if hasRec && EqualRecords(rec, next) {
		return nil
	}
	next.Rev = rec.Rev + 1
	if err := s.st.Put(next); err != nil {
		return err
	}
	s.notifyPeers(sid, next, NormalizeSeats(local), archived, "")
	return nil
}

// OnFarRecoverableChanged notifies R when a channel's archived: list changed for sid.
func (s *Service) OnFarRecoverableChanged(_ context.Context, sid string) error {
	app := s.host.FarApp(sid)
	if app == "" {
		return nil
	}
	return s.markFarChanged(app, sid, true)
}

// recomputeLocal is the single local mutation path for all events.
// forceBump is true ONLY when a decision-relevant fact that may not differ in
// Record fields (archived bit, local seat membership, or local channel archive
// flag) genuinely flipped.
func (s *Service) recomputeLocal(sid string, archivedOverride *bool, forceBump bool, preferred string) error {
	mu := s.sessionLock(sid)
	mu.Lock()
	defer mu.Unlock()

	rec, hasRec, err := s.st.Get(sid)
	if err != nil {
		return err
	}
	local, err := s.host.LocalChannels(sid)
	if err != nil {
		return err
	}
	var archived bool
	if archivedOverride != nil {
		archived = *archivedOverride
	} else {
		_, archived, err = s.host.SessionExists(sid)
		if err != nil {
			return err
		}
	}
	leg, err := s.host.LegacyFacts(sid)
	if err != nil {
		return err
	}
	next := ComputeRecord(ComputeInput{
		Node:        s.host.Node(),
		Session:     sid,
		Prev:        rec,
		HasPrev:     hasRec,
		LocalSeats:  local,
		RemoteSeats: rec.RemoteRunsIn,
		RemoteRecov: rec.RemoteRecoverableIn,
		Archived:    archived,
		Legacy:      leg,
		Preferred:   preferred,
	})
	// Do not create rows for untracked sessions that have no seats or legacy ownership.
	if !hasRec && !next.ForChannel && len(local) == 0 && len(next.RemoteRunsIn) == 0 {
		return nil
	}
	if !hasRec || !EqualRecords(rec, next) || forceBump {
		next.Rev = rec.Rev + 1
		if err := s.st.Put(next); err != nil {
			return err
		}
		s.notifyPeers(sid, next, NormalizeSeats(local), archived, "")
	}
	return nil
}

// markFarChanged records dirty sync state durably and returns immediately.
// When kick is true it schedules asynchronous background delivery so slow peers
// never block channel archiving or member updates (#3451 item 5).
func (s *Service) markFarChanged(peer, sid string, kick bool) error {
	mu := s.sessionLock(sid)
	err := func() error {
		mu.Lock()
		defer mu.Unlock()
		if _, err := s.st.BumpFarSeq(sid); err != nil {
			return err
		}
		return s.st.MarkFarDirty(peer, sid)
	}()
	if err != nil {
		return err
	}
	if kick {
		s.kickPeerSync(peer)
	}
	return nil
}

// ReconcileStartup is the single startup reconciliation pass (#3404 item 5).
// Read errors abort updating/deleting the affected session (or the whole pass)
// so transient errors never corrupt or remove valid rows.
func (s *Service) ReconcileStartup() (created, updated, deleted int, err error) {
	rows, err := s.st.List()
	if err != nil {
		return 0, 0, 0, err
	}
	localList, err := s.host.LocalSessions()
	if err != nil {
		return 0, 0, 0, err
	}
	seated, err := s.host.AllLocalSeatedAgents()
	if err != nil {
		return 0, 0, 0, err
	}

	byID := make(map[string]Record, len(rows))
	allIDs := make(map[string]bool, len(rows)+len(localList)+len(seated))
	for _, r := range rows {
		byID[r.Session] = r
		allIDs[r.Session] = true
	}
	localInfos := make(map[string]LocalSessionInfo, len(localList))
	for _, li := range localList {
		localInfos[li.Session] = li
		allIDs[li.Session] = true
	}
	for _, sid := range seated {
		if sid != "" && s.host.FarApp(sid) == "" {
			allIDs[sid] = true
		}
	}
	ids := make([]string, 0, len(allIDs))
	for sid := range allIDs {
		ids = append(ids, sid)
	}
	slices.Sort(ids)

	for _, sid := range ids {
		rec, hasRec := byID[sid]
		info, exists := localInfos[sid]
		local, err := s.host.LocalChannels(sid)
		if err != nil {
			s.host.Logf("ownership: reconcile skip %s: LocalChannels: %v", sid, err)
			continue
		}
		leg, err := s.host.LegacyFacts(sid)
		if err != nil {
			s.host.Logf("ownership: reconcile skip %s: LegacyFacts: %v", sid, err)
			continue
		}
		peers, err := s.host.PeersHolding(sid)
		if err != nil {
			s.host.Logf("ownership: reconcile skip %s: PeersHolding: %v", sid, err)
			continue
		}
		if !exists && len(local) == 0 && len(rec.RemoteRunsIn) == 0 && len(rec.RemoteRecoverableIn) == 0 && len(peers) == 0 {
			if hasRec {
				if err := s.st.Delete(sid); err != nil {
					return created, updated, deleted, err
				}
				deleted++
			}
			continue
		}
		remote := rec.RemoteRunsIn
		if !hasRec {
			for _, p := range HeldPeerNames(leg.Held) {
				remote = append(remote, Seat{
					Channel:  FullChannel(p, "*"),
					Archived: false,
					JoinedAt: s.host.Now(),
				})
			}
		}
		next := ComputeRecord(ComputeInput{
			Node:        s.host.Node(),
			Session:     sid,
			Prev:        rec,
			HasPrev:     hasRec,
			LocalSeats:  local,
			RemoteSeats: remote,
			RemoteRecov: rec.RemoteRecoverableIn,
			Archived:    info.Archived,
			Legacy:      leg,
		})
		if !hasRec {
			next.Rev = 1
			if err := s.st.Put(next); err != nil {
				return created, updated, deleted, err
			}
			created++
		} else if !EqualRecords(rec, next) {
			next.Rev = rec.Rev + 1
			if err := s.st.Put(next); err != nil {
				return created, updated, deleted, err
			}
			updated++
		}
	}
	if created > 0 || updated > 0 || deleted > 0 {
		s.host.Logf("ownership: startup reconcile: created=%d updated=%d deleted=%d", created, updated, deleted)
	}
	return created, updated, deleted, nil
}
