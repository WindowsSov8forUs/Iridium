package ownership

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kumoSleeping/iridium/internal/fault"
)

// Typed refusal errors for whole-archive validation.
var (
	ErrNotHome           = fault.New(fault.Forbidden, "not the agent's home channel")
	ErrRevConflict       = fault.New(fault.Conflict, "agent ownership changed; refresh and confirm again")
	ErrHasOtherActive    = fault.New(fault.Forbidden, "agent is still active in another channel")
	ErrUnconfirmedPeer   = fault.New(fault.Conflict, "agent's home channel has not synced from its peer yet")
	ErrNotCreator        = fault.New(fault.Forbidden, "an agent may archive only a session it created")
	ErrGuestMultiChannel = fault.New(fault.Forbidden, "a guest cannot archive an agent active in another channel")
	ErrNotRecoverable    = fault.New(fault.Forbidden, "session is not in this channel's recoverable archive list")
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
	ListFarOwnership() (map[string]FarSnapshot, error)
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
	AllLocalSeats() (seats map[string][]Seat, archived map[string]bool, err error)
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
	ArchiveOwned(ctx context.Context, sids []string, owed func(sid string) bool) error
	IsWorking(session string) bool
	PeerJoining(session, peer string) bool
	OnOwnerArchived(sid string)
	OnOwnerCleared(oldSID, nextSID string)
	ClearedTo(oldSID string) string
	LegacyFacts(session string) (LegacyFacts, error)
	Logf(format string, args ...any)
}

// Service coordinates ownership recording, startup reconciliation, archive/leave
// decisions, and cross-node synchronization.
type Service struct {
	leaving sync.Map // sid -> *sync.Mutex, held while sid leaves all local channels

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

	retryMu     sync.Mutex
	closed      bool
	syncActive  map[string]bool
	pushActive  map[string]bool
	retrying    map[string]bool
	syncAuto    map[string]map[string]bool // deferred/retry changes sent with Auto=true (#3890)
	pushDirty   map[string]map[string]int64
	pendingArch map[string]bool
	pendingAuto map[string]bool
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
		syncAuto:      make(map[string]map[string]bool),
		pushDirty:     make(map[string]map[string]int64),
		pendingArch:   make(map[string]bool),
		pendingAuto:   make(map[string]bool),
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

func viewFromRecord(node string, rec Record, local []Seat, archived bool) View {
	return View{
		Session:       rec.Session,
		Node:          node,
		ForChannel:    rec.ForChannel,
		Home:          rec.Home,
		CreatedBy:     rec.CreatedBy,
		RunsIn:        CombineSeats(local, rec.RemoteRunsIn),
		RecoverableIn: NormalizeStrings(rec.RemoteRecoverableIn),
		Archived:      archived,
		Rev:           rec.Rev,
	}
}

func checkLeaveFromRecord(node string, rec Record, local []Seat, archived bool, ch string) bool {
	if !rec.ForChannel || archived {
		return false
	}
	return !HasUnarchivedSeat(CombineSeats(local, rec.RemoteRunsIn), FullChannel(node, ch))
}

// Snapshot is a single-rebuild point-in-time read of all ownership records,
// local seats/archive markers, and far ownership snapshots. Callers must not
// retain it across requests.
type Snapshot struct {
	node     string
	recs     map[string]Record
	local    map[string][]Seat
	archived map[string]bool
	far      map[string]FarSnapshot
}

// Snapshot reads all ownership data once for building a session or member list.
func (s *Service) Snapshot() (*Snapshot, error) {
	recs, err := s.st.List()
	if err != nil {
		return nil, err
	}
	far, err := s.st.ListFarOwnership()
	if err != nil {
		return nil, err
	}
	local, archived, err := s.host.AllLocalSeats()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]Record, len(recs))
	for _, r := range recs {
		byID[r.Session] = r
	}
	return &Snapshot{
		node:     s.host.Node(),
		recs:     byID,
		local:    local,
		archived: archived,
		far:      far,
	}, nil
}

func (snap *Snapshot) HomeOf(sid string) string {
	if snap == nil {
		return ""
	}
	return snap.recs[sid].Home
}

func (snap *Snapshot) Inspect(sid string) (View, bool) {
	if snap == nil {
		return View{}, false
	}
	rec, ok := snap.recs[sid]
	if !ok {
		return View{}, false
	}
	return viewFromRecord(snap.node, rec, snap.local[sid], snap.archived[sid]), true
}

func (snap *Snapshot) CheckLeave(sid, ch string) bool {
	if snap == nil || sid == "" || ch == "" {
		return false
	}
	rec, ok := snap.recs[sid]
	if !ok {
		return false
	}
	return checkLeaveFromRecord(snap.node, rec, snap.local[sid], snap.archived[sid], ch)
}

func (snap *Snapshot) FarSnapshot(sid string) (FarSnapshot, bool) {
	if snap == nil {
		return FarSnapshot{}, false
	}
	f, ok := snap.far[sid]
	return f, ok
}

func (snap *Snapshot) LocalSeats(sid string) []Seat {
	if snap == nil {
		return nil
	}
	return snap.local[sid]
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
	return viewFromRecord(s.host.Node(), rec, local, archived), true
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

// HomeOf returns the authoritative home channel ("<node>/<ch>") for a local or far session.
func (s *Service) HomeOf(sid string) string {
	if sid == "" {
		return ""
	}
	if s.host.FarApp(sid) != "" {
		if snap, ok, err := s.st.GetFarOwnership(sid); err == nil && ok {
			return snap.View.Home
		}
		return ""
	}
	if rec, ok, err := s.st.Get(sid); err == nil && ok {
		return rec.Home
	}
	return ""
}

// CreatedByOf returns the parent agent ID ("<node>/agent:<sid>") that started sid, if any.
func (s *Service) CreatedByOf(sid string) string {
	if sid == "" {
		return ""
	}
	if rec, ok, err := s.st.Get(sid); err == nil && ok {
		return rec.CreatedBy
	}
	return ""
}

// PeerHoldsSeat reports whether peer has any active seat (including "<peer>/*") for sid.
func (s *Service) PeerHoldsSeat(sid, peer string) bool {
	if sid == "" || peer == "" {
		return false
	}
	rec, ok, err := s.st.Get(sid)
	if err != nil || !ok {
		return false
	}
	for _, seat := range rec.RemoteRunsIn {
		if node, _, ok := SplitChannel(seat.Channel); ok && node == peer {
			return true
		}
	}
	return false
}

// SeatPeers returns sorted distinct peer node IDs with active seats for sid.
func (s *Service) SeatPeers(sid string) []string {
	rec, ok, err := s.st.Get(sid)
	if err != nil || !ok || len(rec.RemoteRunsIn) == 0 {
		return nil
	}
	var peers []string
	for _, seat := range rec.RemoteRunsIn {
		if node, _, ok := SplitChannel(seat.Channel); ok && node != "" && node != s.host.Node() {
			peers = append(peers, node)
		}
	}
	return NormalizeStrings(peers)
}

func isRemoteOnly(rec Record, local []Seat) bool {
	return rec.ForChannel && len(rec.RemoteRunsIn) > 0 && len(local) == 0
}

// IsRemoteOnly reports whether sid is channel-owned with remote seats and zero local seats.
func (s *Service) IsRemoteOnly(sid string) bool {
	rec, ok, err := s.st.Get(sid)
	if err != nil || !ok {
		return false
	}
	local, err := s.host.LocalChannels(sid)
	return err == nil && isRemoteOnly(rec, local)
}

// RemoteOnlySet returns sessions that are channel-owned with remote seats and
// zero local seats, reading ownership records and local seats at most once.
func (s *Service) RemoteOnlySet() map[string]bool {
	recs, err := s.st.List()
	if err != nil {
		s.host.Logf("ownership: remote-only list records: %v", err)
		return nil
	}
	hasPeer := false
	for _, rec := range recs {
		if rec.ForChannel && len(rec.RemoteRunsIn) > 0 {
			hasPeer = true
			break
		}
	}
	if !hasPeer {
		return nil
	}
	local, _, err := s.host.AllLocalSeats()
	if err != nil {
		s.host.Logf("ownership: remote-only list seats: %v", err)
		return nil
	}
	out := make(map[string]bool)
	for _, rec := range recs {
		if isRemoteOnly(rec, local[rec.Session]) {
			out[rec.Session] = true
		}
	}
	return out
}

// CheckLeave reports whether removing sid from local channel ch leaves a
// channel-owned session with zero remaining unarchived channels (so it must be archived).
func (s *Service) CheckLeave(sid, ch string) (shouldArchive bool, err error) {
	if sid == "" || ch == "" || s.host.FarApp(sid) != "" {
		return false, nil
	}
	rec, ok, err := s.st.Get(sid)
	if err != nil || !ok || !rec.ForChannel {
		return false, err
	}
	_, archived, err := s.host.SessionExists(sid)
	if err != nil || archived {
		return false, err
	}
	local, err := s.host.LocalChannels(sid)
	if err != nil {
		return false, err
	}
	return checkLeaveFromRecord(s.host.Node(), rec, local, archived, ch), nil
}

// OtherActiveCount counts unarchived seats of sid other than excludeCh (full "<node>/<ch>").
func (s *Service) OtherActiveCount(sid, excludeCh string) (int, error) {
	rec, ok, err := s.st.Get(sid)
	if err != nil || !ok {
		return 0, err
	}
	local, err := s.host.LocalChannels(sid)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, seat := range CombineSeats(local, rec.RemoteRunsIn) {
		if seat.Channel != excludeCh && !seat.Archived {
			count++
		}
	}
	return count, nil
}

// IsArchivedOnly reports whether sid is seated in at least one channel and all
// of its seats are archived.
func (s *Service) IsArchivedOnly(sid string) (bool, error) {
	if sid == "" {
		return false, nil
	}
	if s.host.FarApp(sid) != "" {
		local, err := s.host.LocalChannels(sid)
		if err != nil || len(local) == 0 || HasUnarchivedSeat(local, "") {
			return false, err
		}
		snap, ok, err := s.st.GetFarOwnership(sid)
		if err != nil || !ok || !snap.View.ForChannel {
			return false, err
		}
		return !snap.View.HasOtherActive && snap.View.Home != "" && !IsWildcardChannel(snap.View.Home), nil
	}
	rec, ok, err := s.st.Get(sid)
	if err != nil || !ok || !rec.ForChannel {
		return false, err
	}
	local, err := s.host.LocalChannels(sid)
	if err != nil {
		return false, err
	}
	all := CombineSeats(local, rec.RemoteRunsIn)
	return len(all) > 0 && !HasUnarchivedSeat(all, ""), nil
}

// CanRestoreForPeer reports whether peer may unarchive sid for channel chID ("" for old peers).
// New peers (chID != "") must have "<peer>/<chID>" in RemoteRecoverableIn; drove: is accepted
// only for old peers that omit chID (#3988).
func (s *Service) CanRestoreForPeer(sid, peer, chID string, hasDrove bool) error {
	if sid == "" || peer == "" {
		return ErrNotRecoverable
	}
	if chID == "" && s.host.PeerSupportsOwnership(peer) {
		return ErrNotRecoverable
	}
	rec, ok, err := s.st.Get(sid)
	if err != nil {
		return err
	}
	if chID != "" {
		if ok && slices.Contains(rec.RemoteRecoverableIn, FullChannel(peer, chID)) {
			return nil
		}
		return ErrNotRecoverable
	}
	if ok {
		for _, ch := range rec.RemoteRecoverableIn {
			if node, _, splitOK := SplitChannel(ch); splitOK && node == peer {
				return nil
			}
		}
	}
	if hasDrove {
		return nil
	}
	return ErrNotRecoverable
}

// CheckArchiveFromHome validates whole-archive authorization from home channel fullCh.
func (s *Service) CheckArchiveFromHome(sid, fullCh string, expectedRev int64, allowShared bool, byAgent string, holderNonGuest bool) (Record, error) {
	rec, ok, err := s.st.Get(sid)
	if err != nil {
		return Record{}, err
	}
	if peer, _, hasPeer := SplitChannel(fullCh); hasPeer && peer != s.host.Node() {
		_, peerHolds := s.host.PeerHolds(peer, sid)
		leg, lerr := s.host.LegacyFacts(sid)
		if lerr != nil {
			return Record{}, lerr
		}
		if ClassifyPeerSession(peer, sid, rec, ok, peerHolds, slices.Contains(leg.DrovePeers, peer)) == PeerDenied {
			return Record{}, ErrNotHome
		}
	}
	if !ok || !rec.ForChannel || rec.Home == "" {
		return Record{}, ErrNotHome
	}
	if IsWildcardChannel(rec.Home) {
		return Record{}, ErrUnconfirmedPeer
	}
	if expectedRev > 0 && rec.Rev != expectedRev {
		return Record{}, ErrRevConflict
	}
	if rec.Home != fullCh {
		return Record{}, ErrNotHome
	}
	otherActive, err := s.OtherActiveCount(sid, fullCh)
	if err != nil {
		return Record{}, err
	}
	if byAgent != "" {
		if rec.CreatedBy == "" || rec.CreatedBy != byAgent {
			return Record{}, ErrNotCreator
		}
		if otherActive > 0 && !holderNonGuest {
			return Record{}, ErrGuestMultiChannel
		}
	} else if !allowShared && otherActive > 0 {
		return Record{}, ErrHasOtherActive
	}
	return rec, nil
}

// Remove is the single entry point when sid leaves local channel ch.
// For local sessions it returns shouldArchive=true when the agent is channel-owned
// and no unarchived seat remains.
func (s *Service) Remove(_ context.Context, sid, ch string) (bool, error) {
	if sid == "" || ch == "" {
		return false, nil
	}
	if app := s.host.FarApp(sid); app != "" {
		return false, s.markFarChanged(app, sid, true)
	}
	return s.recomputeLocalWithOrphan(sid, nil, true, "")
}

// ArchiveChannels is the single entry point when local channels are archived (on=true)
// or restored (on=false). Orphaned local agents are queued in pendingArch instead of
// being archived immediately so callers holding session locks (e.g. ArchiveBatch) never
// deadlock (#3535/#3557). Call DrainPendingArchives after locks are released.
func (s *Service) ArchiveChannels(_ context.Context, channels []string, on bool) error {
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
				var shouldArch bool
				shouldArch, err = s.recomputeLocalWithOrphan(sid, nil, true, "")
				if err == nil && on && shouldArch {
					s.queueArchive(sid)
				}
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

func (s *Service) queueArchive(sid string) {
	if sid == "" {
		return
	}
	s.retryMu.Lock()
	if !s.closed {
		s.pendingArch[sid] = true
	}
	s.retryMu.Unlock()
}

func (s *Service) queueAutoArchive(sid string) {
	if sid == "" {
		return
	}
	s.retryMu.Lock()
	if !s.closed {
		s.pendingAuto[sid] = true
	}
	s.retryMu.Unlock()
}

// DrainPendingArchives pops all queued user-initiated orphan sessions and archives
// them immediately outside session/shownMu locks (#3535/#3557/#3670).
func (s *Service) DrainPendingArchives(ctx context.Context) {
	s.retryMu.Lock()
	if len(s.pendingArch) == 0 {
		s.retryMu.Unlock()
		return
	}
	sids := make([]string, 0, len(s.pendingArch))
	for sid := range s.pendingArch {
		sids = append(sids, sid)
	}
	clear(s.pendingArch)
	s.retryMu.Unlock()
	slices.Sort(sids)
	if err := s.host.ArchiveOwned(ctx, sids, s.owes); err != nil {
		s.host.Logf("ownership: archive owned %v: %v", sids, err)
	}
}

// DrainPendingAutoArchives processes owed archives from startup, reconnect, or upgrade.
// Idle sessions are archived immediately; working sessions keep home intact and are
// re-evaluated when their turn finishes (#3670).
func (s *Service) DrainPendingAutoArchives(ctx context.Context) {
	s.retryMu.Lock()
	if len(s.pendingAuto) == 0 {
		s.retryMu.Unlock()
		return
	}
	sids := make([]string, 0, len(s.pendingAuto))
	for sid := range s.pendingAuto {
		sids = append(sids, sid)
	}
	clear(s.pendingAuto)
	s.retryMu.Unlock()
	slices.Sort(sids)
	for _, sid := range sids {
		s.tryAutoArchive(ctx, sid)
	}
}

// OnTurnEnded re-evaluates whether sid still owes an archive when its turn finishes (#3670).
func (s *Service) OnTurnEnded(ctx context.Context, sid string) {
	if sid == "" || s.host.FarApp(sid) != "" {
		return
	}
	s.tryAutoArchive(ctx, sid)
}

func (s *Service) tryAutoArchive(ctx context.Context, sid string) {
	mu := s.sessionLock(sid)
	mu.Lock()
	rec, ok, err := s.st.Get(sid)
	if err != nil || !ok || !rec.ForChannel || rec.Home == "" {
		mu.Unlock()
		return
	}
	exists, archived, err := s.host.SessionExists(sid)
	if err != nil || !exists || archived {
		mu.Unlock()
		return
	}
	local, err := s.host.LocalChannels(sid)
	if err != nil || !NeedsArchive(rec, local, archived) {
		mu.Unlock()
		return
	}
	if s.host.IsWorking(sid) {
		mu.Unlock()
		return
	}
	mu.Unlock()
	if err := s.host.ArchiveOwned(ctx, []string{sid}, s.owes); err != nil {
		s.host.Logf("ownership: auto archive %s: %v", sid, err)
	}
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
func (s *Service) OnCleared(oldSID, nextSID string) {
	if nextSID == "" || s.host.FarApp(nextSID) != "" {
		return
	}
	notArch := false
	_ = s.recomputeLocal(nextSID, &notArch, true, "")
	if oldSID != "" && oldSID != nextSID {
		s.pushClearedToPeers(oldSID, nextSID)
	}
}

// OnChannelRenamed propagates a channel's new Name without bumping ownership Rev (#3753).
func (s *Service) OnChannelRenamed(_ context.Context, chID string) {
	if chID == "" {
		return
	}
	peers := map[string]bool{}
	for _, sid := range s.host.ChannelAgents(chID) {
		if sid == "" {
			continue
		}
		if app := s.host.FarApp(sid); app != "" {
			if err := s.markFarChanged(app, sid, false); err == nil {
				peers[app] = true
			}
		} else if rec, ok, err := s.st.Get(sid); err == nil && ok {
			s.notifyPeers(sid, rec, "")
		}
	}
	for peer := range peers {
		s.kickPeerSync(peer)
	}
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
	s.notifyPeers(sid, next, "")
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
	_, err := s.recomputeLocalWithOrphan(sid, archivedOverride, forceBump, preferred)
	return err
}

func (s *Service) recomputeLocalWithOrphan(sid string, archivedOverride *bool, forceBump bool, preferred string) (bool, error) {
	mu := s.sessionLock(sid)
	mu.Lock()
	defer mu.Unlock()

	rec, hasRec, err := s.st.Get(sid)
	if err != nil {
		return false, err
	}
	local, err := s.host.LocalChannels(sid)
	if err != nil {
		return false, err
	}
	var archived bool
	if archivedOverride != nil {
		archived = *archivedOverride
	} else {
		_, archived, err = s.host.SessionExists(sid)
		if err != nil {
			return false, err
		}
	}
	leg, err := s.host.LegacyFacts(sid)
	if err != nil {
		return false, err
	}
	remoteSeats := rec.RemoteRunsIn
	remoteRecov := rec.RemoteRecoverableIn
	if archived && len(remoteSeats) > 0 {
		extra := make([]string, 0, len(remoteRecov)+len(remoteSeats))
		extra = append(extra, remoteRecov...)
		for _, seat := range remoteSeats {
			if !IsWildcardChannel(seat.Channel) {
				extra = append(extra, seat.Channel)
			}
		}
		remoteRecov = NormalizeStrings(extra)
		remoteSeats = nil
	}
	next := ComputeRecord(ComputeInput{
		Node:        s.host.Node(),
		Session:     sid,
		Prev:        rec,
		HasPrev:     hasRec,
		LocalSeats:  local,
		RemoteSeats: remoteSeats,
		RemoteRecov: remoteRecov,
		Archived:    archived,
		Legacy:      leg,
		Preferred:   preferred,
	})
	// Do not create rows for untracked sessions that have no seats or legacy ownership,
	// nor recreate an archived ghost row right after /clear moved it to next (#3819).
	if !hasRec && !next.ForChannel && len(local) == 0 && len(next.RemoteRunsIn) == 0 {
		return false, nil
	}
	if !hasRec && archived && len(local) == 0 && len(next.RemoteRunsIn) == 0 && s.host.ClearedTo(sid) != "" {
		return false, nil
	}
	if !hasRec || !EqualRecords(rec, next) || forceBump {
		next.Rev = rec.Rev + 1
		if err := s.st.Put(next); err != nil {
			return false, err
		}
		s.notifyPeers(sid, next, "")
	}
	return NeedsArchive(next, local, archived), nil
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
		// Changes queued while offline or without an active epoch must be treated as
		// auto-reconcile on delivery so working agents finish their turn (#3890).
		if !s.host.PeerOnline(peer) || s.peerEpoch(peer) == 0 {
			s.markSyncAuto(peer, sid)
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
		if exists && NeedsArchive(next, local, info.Archived) {
			s.queueAutoArchive(sid)
		}
	}
	if created > 0 || updated > 0 || deleted > 0 {
		s.host.Logf("ownership: startup reconcile: created=%d updated=%d deleted=%d", created, updated, deleted)
	}
	return created, updated, deleted, nil
}

// LeavingAll runs f, which removes sid from all local channels; peers wait until
// f returns before building a sync snapshot so intermediate seats are never sent (#4119).
func (s *Service) LeavingAll(sid string, f func()) {
	v, _ := s.leaving.LoadOrStore(sid, &sync.Mutex{})
	v.(*sync.Mutex).Lock()
	defer v.(*sync.Mutex).Unlock()
	f()
}

func (s *Service) waitLeaving(sid string) {
	if v, ok := s.leaving.Load(sid); ok {
		v.(*sync.Mutex).Lock()
		v.(*sync.Mutex).Unlock()
	}
}

// owes re-checks under sid's lock right as archiving starts so a session restored
// or re-seated after being queued is left untouched (#4173).
func (s *Service) owes(sid string) bool {
	mu := s.sessionLock(sid)
	mu.Lock()
	defer mu.Unlock()
	rec, ok, err := s.st.Get(sid)
	if err != nil || !ok {
		return false
	}
	_, archived, err := s.host.SessionExists(sid)
	if err != nil {
		return false
	}
	local, err := s.host.LocalChannels(sid)
	return err == nil && NeedsArchive(rec, local, archived)
}
