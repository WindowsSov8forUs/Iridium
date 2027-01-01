package ownership

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/fault"
)

// RetryDelays defines exponential backoff for online single-call
// timeout retries, deduplicated per peer.
var RetryDelays = []time.Duration{
	2 * time.Second,
	5 * time.Second,
	15 * time.Second,
	60 * time.Second,
}

// SyncSessionItem is one session's complete snapshot on channel node A.
type SyncSessionItem struct {
	Session        string   `json:"session"`
	Seq            int64    `json:"seq"`
	Channels       []Seat   `json:"channels"`
	Recoverable    []string `json:"recoverable"`
	CreatedBy      string   `json:"createdBy,omitempty"`
	CreatedChannel string   `json:"createdChannel,omitempty"`
}

// SyncOwnershipReq is sent serially by channel node A on every new sessions
// connection to running node R.
type SyncOwnershipReq struct {
	Sessions []SyncSessionItem `json:"sessions"`
}

// SyncSessionResult is R's reply for one session in SyncOwnershipReq.
type SyncSessionResult struct {
	Session   string   `json:"session"`
	AckSeq    int64    `json:"ackSeq"`
	Rev       int64    `json:"rev"`
	Ignored   bool     `json:"ignored,omitempty"`
	Rejected  string   `json:"rejected,omitempty"`
	Retryable bool     `json:"retryable,omitempty"`
	ClearedTo string   `json:"clearedTo,omitempty"`
	View      PeerView `json:"view"`
}

// SyncOwnershipResp carries R's new connection epoch plus per-session baselines.
// A unconditionally resets far-ownership:<sid>.rev from each non-rejected result.
type SyncOwnershipResp struct {
	Epoch   int64               `json:"epoch"`
	Results []SyncSessionResult `json:"results"`
}

// SyncSessionReq carries one session's full channel snapshot from A to R.
type SyncSessionReq struct {
	Epoch          int64    `json:"epoch"`
	Session        string   `json:"session"`
	Seq            int64    `json:"seq"`
	Auto           bool     `json:"auto,omitempty"`
	Channels       []Seat   `json:"channels"`
	Recoverable    []string `json:"recoverable"`
	CreatedBy      string   `json:"createdBy,omitempty"`
	CreatedChannel string   `json:"createdChannel,omitempty"`
}

// SyncSessionResp is R's reply to SyncSessionReq.
type SyncSessionResp struct {
	Session   string   `json:"session"`
	AckSeq    int64    `json:"ackSeq"`
	Rev       int64    `json:"rev"`
	Ignored   bool     `json:"ignored,omitempty"`
	Rejected  string   `json:"rejected,omitempty"`
	Retryable bool     `json:"retryable,omitempty"`
	View      PeerView `json:"view"`
}

// OwnershipPush is sent from R to A when a local session's ownership view changes.
type OwnershipPush struct {
	Epoch          int64    `json:"epoch"`
	Session        string   `json:"session"`
	Rev            int64    `json:"rev"`
	OwnerArchived  bool     `json:"ownerArchived,omitempty"`
	OwnerClearedTo string   `json:"ownerClearedTo,omitempty"`
	View           PeerView `json:"view"`
}

// ArchiveFromHomeReq asks running node R to whole-archive a session from its home channel.
type ArchiveFromHomeReq struct {
	Session        string `json:"session"`
	Channel        string `json:"channel"` // bare channel ID on peer node
	ExpectedRev    int64  `json:"expectedRev,omitempty"`
	AllowShared    bool   `json:"allowShared"`
	ByAgent        string `json:"byAgent,omitempty"`
	HolderNonGuest bool   `json:"holderNonGuest,omitempty"`
}

// ClearSessionReq is sent by channel node A to running node R for cross-node /clear.
type ClearSessionReq struct {
	Session string `json:"session"`
	From    string `json:"from,omitempty"`
}

// ClearSessionResp is R's reply to ClearSessionReq.
type ClearSessionResp struct {
	Session string `json:"session,omitempty"`
	Status  int    `json:"status,omitempty"`
	Error   string `json:"error,omitempty"`
}

// ArchiveFromHomeResp is R's reply to ArchiveFromHomeReq.
type ArchiveFromHomeResp struct {
	Session string   `json:"session"`
	Status  int      `json:"status,omitempty"`
	Error   string   `json:"error,omitempty"`
	Rev     int64    `json:"rev"`
	View    PeerView `json:"view"`
}

// HandleArchiveFromHome validates whole-archive authorization from peer's home
// channel and triggers global archival outside session locks.
func (s *Service) HandleArchiveFromHome(ctx context.Context, peer string, raw json.RawMessage) (json.RawMessage, error) {
	if peer == "" {
		return nil, fmt.Errorf("ownership: empty peer")
	}
	var req ArchiveFromHomeReq
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("ownership: decode ArchiveFromHomeReq: %w", err)
	}
	if req.Session == "" || req.Channel == "" {
		return json.Marshal(ArchiveFromHomeResp{Session: req.Session, Status: 400, Error: "session and channel are required"})
	}
	fullCh := FullChannel(peer, req.Channel)
	mu := s.sessionLock(req.Session)
	mu.Lock()
	_, err := s.CheckArchiveFromHome(req.Session, fullCh, req.ExpectedRev, req.AllowShared, req.ByAgent, req.HolderNonGuest)
	mu.Unlock()
	if err != nil {
		status := 0
		if k := fault.Of(err); k != nil {
			status = k.Status
		}
		if status == 0 {
			return nil, err
		}
		return json.Marshal(ArchiveFromHomeResp{Session: req.Session, Status: status, Error: err.Error()})
	}
	if err := s.host.ArchiveOwned(ctx, []string{req.Session}, nil); err != nil {
		return json.Marshal(ArchiveFromHomeResp{Session: req.Session, Status: 500, Error: err.Error()})
	}
	rec, _, _ := s.st.Get(req.Session)
	pv, _ := s.peerViewOf(req.Session, peer)
	return json.Marshal(ArchiveFromHomeResp{Session: req.Session, Status: 200, Rev: rec.Rev, View: pv})
}

// HandleSyncOwnership runs on running node R when channel node A sends its
// first-packet SyncOwnership handshake. It assigns a new epoch for peer, resets
// lastSeq[peer, sid] for every reported session (handling A's .bak rollback),
// clears peer's seats on any session omitted from req.Sessions (when A rolled
// back past that session's join), validates inputs, and returns redacted PeerViews.
func (s *Service) HandleSyncOwnership(ctx context.Context, peer string, raw json.RawMessage) (json.RawMessage, error) {
	if peer == "" {
		return nil, fmt.Errorf("ownership: empty peer")
	}
	var req SyncOwnershipReq
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("ownership: decode SyncOwnership: %w", err)
	}
	epoch := s.nextEpoch()
	s.syncMu.Lock()
	s.peerRecvEpoch[peer] = epoch
	s.peerLastSeq[peer] = make(map[string]int64, len(req.Sessions))
	s.syncMu.Unlock()

	reported := make(map[string]bool, len(req.Sessions))
	resp := SyncOwnershipResp{
		Epoch:   epoch,
		Results: make([]SyncSessionResult, 0, len(req.Sessions)),
	}
	for _, item := range req.Sessions {
		reported[item.Session] = true
		if err := ValidatePeerChannels(peer, item.Channels, item.Recoverable); err != nil {
			s.host.Logf("ownership: rejected SyncSession from %s for %s: %v", peer, item.Session, err)
			resp.Results = append(resp.Results, SyncSessionResult{
				Session:  item.Session,
				Rejected: err.Error(),
			})
			continue
		}
		if to := s.resolveCleared(item.Session); to != "" {
			// Check authorization across both the cleared session and its successor
			// (MoveAgent moved the record to `to`) before revealing ClearedTo or View.
			access, err := s.classifyPeerSession(peer, item.Session)
			if err != nil {
				resp.Results = append(resp.Results, SyncSessionResult{
					Session:   item.Session,
					Retryable: true,
					Rejected:  err.Error(),
				})
				continue
			}
			if access == PeerDenied {
				access, err = s.classifyPeerSession(peer, to)
				if err != nil {
					resp.Results = append(resp.Results, SyncSessionResult{
						Session:   item.Session,
						Retryable: true,
						Rejected:  err.Error(),
					})
					continue
				}
			}
			if access == PeerDenied {
				msg := peerDeniedMsg(peer, item.Session)
				s.host.Logf("ownership: rejected SyncSession: %s", msg)
				resp.Results = append(resp.Results, SyncSessionResult{
					Session:  item.Session,
					Rejected: msg,
				})
				continue
			}
			reported[to] = true
			pv, _ := s.peerViewOf(to, peer)
			resp.Results = append(resp.Results, SyncSessionResult{
				Session:   item.Session,
				AckSeq:    item.Seq,
				Rev:       pv.Rev,
				ClearedTo: to,
				View:      pv,
			})
			continue
		}
		res := s.applyPeerItem(peer, item, true)
		if res.Rejected == "" && !res.Retryable {
			s.syncMu.Lock()
			if s.peerRecvEpoch[peer] == epoch {
				s.peerLastSeq[peer][item.Session] = item.Seq
			}
			s.syncMu.Unlock()
		}
		resp.Results = append(resp.Results, SyncSessionResult{
			Session:   res.Session,
			AckSeq:    res.AckSeq,
			Rev:       res.Rev,
			Ignored:   res.Ignored,
			Rejected:  res.Rejected,
			Retryable: res.Retryable,
			View:      res.View,
		})
	}

	// Clear peer seats for any session absent from peer's full handshake snapshot
	// (e.g., peer rolled back via .bak to before that session joined peer).
	allRows, err := s.st.List()
	if err != nil {
		return nil, fmt.Errorf("ownership: list rows during SyncOwnership: %w", err)
	}
	for _, r := range allRows {
		if reported[r.Session] || !RecordHasPeer(r, peer) {
			continue
		}
		if s.host.PeerJoining(r.Session, peer) {
			continue
		}
		s.clearPeerSeats(r.Session, peer, true)
	}
	s.DrainPendingAutoArchives(ctx)
	return json.Marshal(resp)
}

// DropPeerHold removes peer's active seats (including "<peer>/*") when peer
// drops its held: entry or a join attempt fails, while preserving peer's
// remote_recoverable_in entries (#3507).
func (s *Service) DropPeerHold(sid, peer string) error {
	return s.clearPeer(sid, peer, false, "", false, false)
}

// CancelPeerHold drops peer's provisional "<peer>/*" hold after a failed join
// on a session that had no home before Open (e.g. restored from the sidebar Archive),
// returning Home to "" instead of treating the aborted join as an owed archive (#3819).
func (s *Service) CancelPeerHold(sid, peer string) error {
	return s.clearPeer(sid, peer, false, "", false, true)
}

func (s *Service) clearPeerSeats(sid, peer string, auto bool) {
	if err := s.clearPeer(sid, peer, true, peer, auto, false); err != nil {
		s.host.Logf("ownership: clearPeerSeats %s/%s: %v", sid, peer, err)
	}
}

func (s *Service) clearPeer(sid, peer string, clearRecov bool, skipPeer string, auto, cancelJoin bool) error {
	if sid == "" || peer == "" {
		return nil
	}
	mu := s.sessionLock(sid)
	mu.Lock()
	defer mu.Unlock()
	rec, hasRec, err := s.st.Get(sid)
	if err != nil {
		return err
	}
	if !hasRec || !RecordHasPeer(rec, peer) {
		return nil
	}
	localSeats, err := s.host.LocalChannels(sid)
	if err != nil {
		return fmt.Errorf("read local channels: %w", err)
	}
	_, archived, err := s.host.PeerSessionExists(sid)
	if err != nil {
		return fmt.Errorf("read session state: %w", err)
	}
	leg, err := s.host.LegacyFacts(sid)
	if err != nil {
		return fmt.Errorf("read legacy facts: %w", err)
	}
	remote := MergePeerSeats(peer, rec.RemoteRunsIn, nil, s.host.Now())
	recov := rec.RemoteRecoverableIn
	if clearRecov {
		recov = MergePeerRecoverable(peer, rec.RemoteRecoverableIn, nil)
	}
	preferred := ""
	if node, _, ok := SplitChannel(rec.Home); !ok || node != peer {
		preferred = rec.Home
	}
	prev := rec
	if cancelJoin && len(localSeats) == 0 && len(remote) == 0 && rec.Home == FullChannel(peer, "*") {
		prev.Home = ""
	}
	next := ComputeRecord(ComputeInput{
		Node:        s.host.Node(),
		Session:     sid,
		Prev:        prev,
		HasPrev:     true,
		LocalSeats:  localSeats,
		RemoteSeats: remote,
		RemoteRecov: recov,
		Archived:    archived,
		Legacy:      leg,
		Preferred:   preferred,
	})
	if EqualRecords(rec, next) {
		return nil
	}
	next.Rev = rec.Rev + 1
	if err := s.st.Put(next); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	s.notifyPeers(sid, next, skipPeer)
	if NeedsArchive(next, localSeats, archived) {
		if auto {
			s.queueAutoArchive(sid)
		} else {
			s.queueArchive(sid)
		}
	}
	return nil
}

// HandleSyncSession runs on running node R when channel node A sends a single
// session's full channel snapshot. Stale epochs or seq <= lastSeq are ignored
// without dropping newer state.
func (s *Service) HandleSyncSession(ctx context.Context, peer string, raw json.RawMessage) (json.RawMessage, error) {
	if peer == "" {
		return nil, fmt.Errorf("ownership: empty peer")
	}
	var req SyncSessionReq
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("ownership: decode SyncSession: %w", err)
	}
	s.syncMu.Lock()
	curEpoch := s.peerRecvEpoch[peer]
	var prevSeq int64
	if m := s.peerLastSeq[peer]; m != nil {
		prevSeq = m[req.Session]
	}
	s.syncMu.Unlock()

	if curEpoch == 0 || req.Epoch != curEpoch {
		return json.Marshal(SyncSessionResp{
			Session:   req.Session,
			AckSeq:    prevSeq,
			Ignored:   true,
			Rejected:  "stale epoch",
			Retryable: true,
		})
	}
	if req.Seq <= prevSeq {
		access, err := s.classifyPeerSession(peer, req.Session)
		if err != nil {
			return json.Marshal(SyncSessionResp{
				Session:   req.Session,
				Retryable: true,
				Rejected:  err.Error(),
			})
		}
		if access == PeerDenied {
			msg := peerDeniedMsg(peer, req.Session)
			s.host.Logf("ownership: rejected SyncSession: %s", msg)
			return json.Marshal(SyncSessionResp{
				Session:  req.Session,
				Rejected: msg,
			})
		}
		pv, _ := s.peerViewOf(req.Session, peer)
		return json.Marshal(SyncSessionResp{
			Session: req.Session,
			AckSeq:  prevSeq,
			Rev:     pv.Rev,
			Ignored: true,
			View:    pv,
		})
	}
	res := s.applyPeerItem(peer, SyncSessionItem{
		Session:        req.Session,
		Seq:            req.Seq,
		Channels:       req.Channels,
		Recoverable:    req.Recoverable,
		CreatedBy:      req.CreatedBy,
		CreatedChannel: req.CreatedChannel,
	}, req.Auto)
	if res.Rejected == "" && !res.Retryable {
		s.syncMu.Lock()
		if s.peerRecvEpoch[peer] == req.Epoch && req.Seq > s.peerLastSeq[peer][req.Session] {
			s.peerLastSeq[peer][req.Session] = req.Seq
		}
		s.syncMu.Unlock()
	}
	s.DrainPendingArchives(ctx)
	s.DrainPendingAutoArchives(ctx)
	return json.Marshal(res)
}

func peerDeniedMsg(peer, sid string) string {
	return fmt.Sprintf("peer %s does not hold session %s", peer, sid)
}

func (s *Service) classifyPeerSession(peer, sid string) (PeerAccess, error) {
	if peer == "" || sid == "" {
		return PeerDenied, nil
	}
	mu := s.sessionLock(sid)
	mu.Lock()
	defer mu.Unlock()
	rec, hasRec, err := s.st.Get(sid)
	if err != nil {
		return PeerDenied, err
	}
	leg, err := s.host.LegacyFacts(sid)
	if err != nil {
		return PeerDenied, err
	}
	_, peerHolds := s.host.PeerHolds(peer, sid)
	peerDrove := slices.Contains(leg.DrovePeers, peer)
	return ClassifyPeerSession(peer, sid, rec, hasRec, peerHolds, peerDrove), nil
}

func (s *Service) applyPeerItem(peer string, item SyncSessionItem, auto bool) SyncSessionResp {
	if item.Session == "" {
		return SyncSessionResp{Rejected: "empty session"}
	}
	if err := ValidatePeerChannels(peer, item.Channels, item.Recoverable); err != nil {
		s.host.Logf("ownership: rejected SyncSession from %s for %s: %v", peer, item.Session, err)
		return SyncSessionResp{Session: item.Session, Rejected: err.Error()}
	}
	mu := s.sessionLock(item.Session)
	mu.Lock()
	defer mu.Unlock()

	rec, hasRec, err := s.st.Get(item.Session)
	if err != nil {
		return SyncSessionResp{Session: item.Session, Retryable: true, Rejected: err.Error()}
	}
	leg, err := s.host.LegacyFacts(item.Session)
	if err != nil {
		return SyncSessionResp{Session: item.Session, Retryable: true, Rejected: err.Error()}
	}
	_, peerHolds := s.host.PeerHolds(peer, item.Session)
	peerDrove := slices.Contains(leg.DrovePeers, peer)
	access := ClassifyPeerSession(peer, item.Session, rec, hasRec, peerHolds, peerDrove)
	if access == PeerDenied {
		msg := peerDeniedMsg(peer, item.Session)
		s.host.Logf("ownership: rejected SyncSession: %s", msg)
		return SyncSessionResp{Session: item.Session, Rejected: msg}
	}
	if access == PeerRecoverableOnly && len(item.Channels) > 0 {
		msg := fmt.Sprintf("peer %s only drove session %s; active channels rejected", peer, item.Session)
		s.host.Logf("ownership: rejected SyncSession: %s", msg)
		return SyncSessionResp{Session: item.Session, Rejected: msg}
	}

	createdBy := item.CreatedBy
	if createdBy != "" {
		if !ValidatePeerCreatedBy(peer, s.host.Node(), createdBy) {
			s.host.Logf("ownership: dropping invalid createdBy %q from peer %s for %s", createdBy, peer, item.Session)
			createdBy = ""
		} else if cbNode, rest, ok := SplitChannel(createdBy); ok && cbNode == s.host.Node() {
			parentSID := strings.TrimPrefix(rest, "agent:")
			_, parentHeld := s.host.PeerHolds(peer, parentSID)
			if !parentHeld {
				if parentRec, ok, _ := s.st.Get(parentSID); ok && RecordHasPeer(parentRec, peer) {
					parentHeld = true
				}
			}
			if !parentHeld {
				s.host.Logf("ownership: dropping unverified local createdBy %q from peer %s for %s", createdBy, peer, item.Session)
				createdBy = ""
			}
		}
	}

	createdCh := item.CreatedChannel
	if createdCh != "" && !ValidatePeerCreatedChannel(peer, createdCh) {
		s.host.Logf("ownership: dropping invalid createdChannel %q from peer %s for %s", createdCh, peer, item.Session)
		createdCh = ""
	}

	localSeats, err := s.host.LocalChannels(item.Session)
	if err != nil {
		return SyncSessionResp{Session: item.Session, Retryable: true, Rejected: err.Error()}
	}
	exists, archived, err := s.host.PeerSessionExists(item.Session)
	if err != nil {
		return SyncSessionResp{Session: item.Session, Retryable: true, Rejected: err.Error()}
	}
	if !exists && len(localSeats) == 0 && !hasRec && !peerHolds && !peerDrove {
		return SyncSessionResp{Session: item.Session, Rejected: fmt.Sprintf("unknown session %s", item.Session)}
	}

	remoteRecov := MergePeerRecoverable(peer, rec.RemoteRecoverableIn, item.Recoverable)
	var next Record
	if access == PeerRecoverableOnly && hasRec {
		// drove:-only peer updates ONLY remote_recoverable_in; never adds seats or alters home/forChannel.
		next = rec
		next.RemoteRecoverableIn = remoteRecov
	} else {
		var remoteSeats []Seat
		preferred := createdCh
		prev := rec
		if access == PeerRecoverableOnly || archived {
			// If R already archived the session, keep peer seats out of RemoteRunsIn
			// and record peer's reported channels as recoverable so A reconciles cleanly.
			remoteSeats = rec.RemoteRunsIn
			if archived {
				recovAdd := make([]string, 0, len(remoteRecov)+len(item.Channels))
				recovAdd = append(recovAdd, remoteRecov...)
				for _, seat := range item.Channels {
					recovAdd = append(recovAdd, seat.Channel)
				}
				remoteRecov = NormalizeStrings(recovAdd)
				remoteSeats = MergePeerSeats(peer, rec.RemoteRunsIn, nil, s.host.Now())
			}
			preferred = ""
			if access == PeerRecoverableOnly {
				createdBy = ""
			}
		} else {
			remoteSeats = MergePeerSeats(peer, rec.RemoteRunsIn, item.Channels, s.host.Now())
			if hasRec && prev.Home == FullChannel(peer, "*") {
				// Expanding "<peer>/*": pick strictly among peer's unarchived channels
				// (CreatedChannel first, else earliest joinedAt); if none, keep a seat
				// as home if owed an archive (#3535/#3670).
				var peerSeats []Seat
				for _, seat := range remoteSeats {
					if node, _, ok := SplitChannel(seat.Channel); ok && node == peer {
						peerSeats = append(peerSeats, seat)
					}
				}
				preferred, _ = PickHome(true, false, createdCh, peerSeats)
				if preferred != "" {
					prev.Home = ""
				}
			} else if hasRec && rec.Home != "" && !IsWildcardChannel(rec.Home) {
				// Once Home is concrete, never revert it back to CreatedChannel (#3468 item 3).
				preferred = ""
			}
		}
		next = ComputeRecord(ComputeInput{
			Node:        s.host.Node(),
			Session:     item.Session,
			Prev:        prev,
			HasPrev:     hasRec,
			LocalSeats:  localSeats,
			RemoteSeats: remoteSeats,
			RemoteRecov: remoteRecov,
			Archived:    archived,
			Legacy:      leg,
			CreatedBy:   createdBy,
			Preferred:   preferred,
		})
	}

	changed := !hasRec || !EqualRecords(rec, next)
	namesChanged := hasRec && !changed && seatsNamesChanged(rec.RemoteRunsIn, next.RemoteRunsIn)
	if changed {
		next.Rev = rec.Rev + 1
		if err := s.st.Put(next); err != nil {
			return SyncSessionResp{Session: item.Session, Retryable: true, Rejected: err.Error()}
		}
	} else if namesChanged {
		next.Rev = rec.Rev
		if err := s.st.Put(next); err != nil {
			return SyncSessionResp{Session: item.Session, Retryable: true, Rejected: err.Error()}
		}
	}
	pv := BuildPeerView(s.host.Node(), next, localSeats, archived, peer, func(chID string) bool {
		return s.host.ChannelSharedWithPeer(chID, peer)
	})
	if changed {
		s.notifyPeers(item.Session, next, peer)
	}
	if NeedsArchive(next, localSeats, archived) {
		if auto {
			s.queueAutoArchive(item.Session)
		} else {
			s.queueArchive(item.Session)
		}
	}
	return SyncSessionResp{
		Session: item.Session,
		AckSeq:  item.Seq,
		Rev:     next.Rev,
		View:    pv,
	}
}

// OnPeerConnected runs on channel node A serially at the start of every new
// sessions connection when peer advertises "ownership".
func (s *Service) OnPeerConnected(ctx context.Context, peer string) error {
	if peer == "" || ShouldSkipSync(s.host.PeerSupportsOwnership(peer)) {
		return nil
	}
	s.syncMu.Lock()
	s.peerSendEpoch[peer] = 0
	s.syncMu.Unlock()
	pmu := s.peerSyncLock(peer)
	pmu.Lock()
	defer pmu.Unlock()

	sids, err := s.host.FarSessionsOf(peer)
	if err != nil {
		s.host.Logf("ownership: list far sessions for %s: %v", peer, err)
		s.scheduleSyncRetry(peer)
		return err
	}
	items := make([]SyncSessionItem, 0, len(sids))
	for _, sid := range sids {
		item, err := s.buildSyncItem(peer, sid)
		if err != nil {
			s.host.Logf("ownership: build SyncOwnership item %s for %s: %v", sid, peer, err)
			s.scheduleSyncRetry(peer)
			return err
		}
		items = append(items, item)
	}
	raw, err := json.Marshal(SyncOwnershipReq{Sessions: items})
	if err != nil {
		return err
	}
	replyRaw, err := s.host.SendSyncOwnership(ctx, peer, raw)
	if err != nil {
		s.host.Logf("ownership: SyncOwnership to %s failed: %v", peer, err)
		s.scheduleSyncRetry(peer)
		return err
	}
	var resp SyncOwnershipResp
	if err := json.Unmarshal(replyRaw, &resp); err != nil {
		s.scheduleSyncRetry(peer)
		return fmt.Errorf("ownership: decode SyncOwnershipResp from %s: %w", peer, err)
	}
	s.syncMu.Lock()
	s.peerSendEpoch[peer] = resp.Epoch
	pending := s.pendingPushes[peer]
	delete(s.pendingPushes, peer)
	s.syncMu.Unlock()

	needRetry := false
	for _, res := range resp.Results {
		if res.Retryable {
			needRetry = true
			continue
		}
		if res.Rejected != "" {
			s.host.Logf("ownership: peer %s rejected %s during SyncOwnership: %s", peer, res.Session, res.Rejected)
			continue
		}
		if res.ClearedTo != "" {
			_ = s.st.ClearFarDirty(peer, res.Session, res.AckSeq)
			s.clearSyncAutoIfClean(peer, res.Session, res.AckSeq)
			if res.View.Session != "" {
				if _, err := s.putFarSnapshot(res.ClearedTo, FarSnapshot{
					Epoch: resp.Epoch,
					Rev:   res.Rev,
					View:  res.View,
				}, false); err != nil {
					s.host.Logf("ownership: save cleared far snapshot %s: %v", res.ClearedTo, err)
				}
			}
			s.host.OnOwnerCleared(res.Session, res.ClearedTo)
			continue
		}
		// Each handshake uses a fresh epoch so peer .bak rollbacks still reset old-epoch
		// snapshots, while newer pushes already received on this epoch are never overwritten.
		saved, err := s.putFarSnapshot(res.Session, FarSnapshot{
			Epoch: resp.Epoch,
			Rev:   res.Rev,
			View:  res.View,
		}, false)
		if err != nil {
			s.host.Logf("ownership: save far snapshot %s: %v", res.Session, err)
		}
		_ = s.st.ClearFarDirty(peer, res.Session, res.AckSeq)
		s.clearSyncAutoIfClean(peer, res.Session, res.AckSeq)
		if err == nil && saved && res.View.Archived {
			s.host.OnOwnerArchived(res.Session)
		}
	}
	// Replay any pushes that arrived on this epoch before SyncOwnership returned.
	for _, msg := range pending {
		if msg.Epoch == resp.Epoch {
			_ = s.applyOwnershipPush(peer, resp.Epoch, msg)
		}
	}
	if needRetry {
		s.scheduleSyncRetry(peer)
	} else if dirty, err := s.st.FarDirty(peer); err == nil && len(dirty) > 0 {
		s.scheduleSyncRetry(peer)
	}
	return nil
}

// HandleOwnershipPush runs on channel node A when running node R pushes a new
// redacted PeerView. Pushes arriving before the active epoch handshake completes
// are buffered and replayed once SyncOwnership finishes.
func (s *Service) HandleOwnershipPush(_ context.Context, peer string, raw json.RawMessage) error {
	var msg OwnershipPush
	if err := json.Unmarshal(raw, &msg); err != nil {
		return fmt.Errorf("ownership: decode OwnershipPush: %w", err)
	}
	if msg.Session == "" || peer == "" || s.host.FarApp(msg.Session) != peer || (msg.View.Node != "" && msg.View.Node != peer) {
		return fmt.Errorf("ownership: OwnershipPush rejected for %q from %q (owner %q, view node %q)", msg.Session, peer, s.host.FarApp(msg.Session), msg.View.Node)
	}
	s.syncMu.Lock()
	curEpoch := s.peerSendEpoch[peer]
	if curEpoch == 0 || (msg.Epoch != 0 && msg.Epoch != curEpoch) {
		if s.pendingPushes[peer] == nil {
			s.pendingPushes[peer] = make(map[string]OwnershipPush)
		}
		prev, had := s.pendingPushes[peer][msg.Session]
		if !had || msg.Epoch != prev.Epoch || msg.Rev > prev.Rev {
			s.pendingPushes[peer][msg.Session] = msg
		}
		s.syncMu.Unlock()
		return nil
	}
	s.syncMu.Unlock()
	err := s.applyOwnershipPush(peer, curEpoch, msg)
	return err
}

func (s *Service) applyOwnershipPush(peer string, curEpoch int64, msg OwnershipPush) error {
	if msg.Epoch != 0 && msg.Epoch != curEpoch {
		return nil
	}
	if msg.Session == "" || peer == "" || s.host.FarApp(msg.Session) != peer || (msg.View.Node != "" && msg.View.Node != peer) {
		return fmt.Errorf("ownership: OwnershipPush rejected for %q from %q (owner %q, view node %q)", msg.Session, peer, s.host.FarApp(msg.Session), msg.View.Node)
	}
	if msg.OwnerClearedTo != "" {
		s.host.OnOwnerCleared(msg.Session, msg.OwnerClearedTo)
		return nil
	}
	saved, err := s.putFarSnapshot(msg.Session, FarSnapshot{
		Epoch: msg.Epoch,
		Rev:   msg.Rev,
		View:  msg.View,
	}, true)
	if err == nil && saved && (msg.OwnerArchived || msg.View.Archived) {
		s.host.OnOwnerArchived(msg.Session)
	}
	return err
}

// putFarSnapshot serializes far-ownership writes per session. Within the same
// connection epoch, only a strictly newer rev is written; the sole exception is
// a push (push=true), which may update channel names at the same rev. Different
// epochs always overwrite so peer .bak rollbacks reset stale baselines (#4228).
func (s *Service) putFarSnapshot(sid string, snap FarSnapshot, push bool) (bool, error) {
	mu := s.sessionLock(sid)
	mu.Lock()
	defer mu.Unlock()
	if prev, ok, err := s.st.GetFarOwnership(sid); err == nil && ok && prev.Epoch == snap.Epoch {
		if snap.Rev < prev.Rev || snap.Rev == prev.Rev && !(push && seatsNamesChanged(prev.View.RunsIn, snap.View.RunsIn)) {
			return false, nil
		}
	}
	if err := s.st.PutFarOwnership(sid, snap); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) buildSyncItem(peer, sid string) (SyncSessionItem, error) {
	s.waitLeaving(sid)
	seq, err := s.st.FarSeq(sid)
	if err != nil {
		return SyncSessionItem{}, err
	}
	rawSeats, err := s.host.LocalChannels(sid)
	if err != nil {
		return SyncSessionItem{}, err
	}
	seats := NormalizeSeats(rawSeats)
	for i := range seats {
		_, bare, ok := SplitChannel(seats[i].Channel)
		if !ok || !s.host.ChannelSharedWithPeer(bare, peer) {
			seats[i].Name = ""
		}
	}
	recov, err := s.host.LocalArchivedChannels(sid)
	if err != nil {
		return SyncSessionItem{}, err
	}
	recov = NormalizeStrings(recov)
	leg, err := s.host.LegacyFacts(sid)
	if err != nil {
		return SyncSessionItem{}, err
	}
	createdBy := ""
	if leg.SpawnedBy != "" {
		createdBy = NormalizeAgentID(s.host.Node(), leg.SpawnedBy)
	}
	createdCh := ""
	if leg.SpawnedChannel != "" {
		createdCh = FullChannel(s.host.Node(), leg.SpawnedChannel)
	}
	return SyncSessionItem{
		Session:        sid,
		Seq:            seq,
		Channels:       seats,
		Recoverable:    recov,
		CreatedBy:      createdBy,
		CreatedChannel: createdCh,
	}, nil
}

func (s *Service) resolveCleared(sid string) string {
	cur := sid
	seen := map[string]bool{}
	for cur != "" && !seen[cur] {
		seen[cur] = true
		// Once a cleared session is restored/reused it gets an active/non-empty ownership row
		// again (MoveAgent moved the old row to next); stop following session_before from it (#3819).
		if rec, hasRec, err := s.st.Get(cur); err == nil && hasRec {
			_, archived, exErr := s.host.PeerSessionExists(cur)
			if (exErr == nil && !archived) || rec.Home != "" || len(rec.RemoteRunsIn) > 0 || len(rec.RemoteRecoverableIn) > 0 {
				break
			}
		}
		next := s.host.ClearedTo(cur)
		if next == "" {
			break
		}
		cur = next
	}
	if cur == sid {
		return ""
	}
	return cur
}

func (s *Service) pushClearedToPeers(oldSID, nextSID string) {
	rec, ok, err := s.st.Get(nextSID)
	if err != nil || !ok {
		return
	}
	peers := map[string]bool{}
	for _, seat := range rec.RemoteRunsIn {
		if node, _, ok := SplitChannel(seat.Channel); ok && node != "" && node != s.host.Node() {
			peers[node] = true
		}
	}
	for peer := range peers {
		if ShouldSkipSync(s.host.PeerSupportsOwnership(peer)) || !s.host.PeerOnline(peer) {
			continue
		}
		s.syncMu.Lock()
		epoch := s.peerRecvEpoch[peer]
		s.syncMu.Unlock()
		raw, err := json.Marshal(OwnershipPush{
			Epoch:          epoch,
			Session:        oldSID,
			Rev:            rec.Rev,
			OwnerClearedTo: nextSID,
		})
		if err != nil {
			continue
		}
		go func(p string, payload []byte) {
			if err := s.host.PushOwnership(s.ctx, p, payload); err != nil {
				s.host.Logf("ownership: push clear %s->%s to %s failed: %v", oldSID, nextSID, p, err)
			}
		}(peer, raw)
	}
}

func (s *Service) kickPeerSync(peer string) {
	if peer == "" || ShouldSkipSync(s.host.PeerSupportsOwnership(peer)) || !s.host.PeerOnline(peer) {
		return
	}
	s.retryMu.Lock()
	if s.closed || s.syncActive[peer] {
		s.retryMu.Unlock()
		return
	}
	s.syncActive[peer] = true
	s.wg.Add(1)
	s.retryMu.Unlock()

	go func() {
		defer s.wg.Done()
		for {
			if !s.flushDirtyPeer(s.ctx, peer) {
				s.retryMu.Lock()
				delete(s.syncActive, peer)
				s.retryMu.Unlock()
				s.scheduleSyncRetry(peer)
				return
			}
			s.retryMu.Lock()
			if s.closed || !s.host.PeerOnline(peer) || ShouldSkipSync(s.host.PeerSupportsOwnership(peer)) {
				delete(s.syncActive, peer)
				s.retryMu.Unlock()
				return
			}
			dirty, err := s.st.FarDirty(peer)
			if err != nil {
				delete(s.syncActive, peer)
				s.retryMu.Unlock()
				s.scheduleSyncRetry(peer)
				return
			}
			if len(dirty) == 0 {
				delete(s.syncActive, peer)
				s.retryMu.Unlock()
				return
			}
			s.retryMu.Unlock()
		}
	}()
}

func (s *Service) flushDirtyPeer(ctx context.Context, peer string) bool {
	if ShouldSkipSync(s.host.PeerSupportsOwnership(peer)) || !s.host.PeerOnline(peer) {
		return false
	}
	s.syncMu.Lock()
	epoch := s.peerSendEpoch[peer]
	s.syncMu.Unlock()
	if epoch == 0 {
		if err := s.OnPeerConnected(ctx, peer); err != nil {
			return false
		}
		s.syncMu.Lock()
		epoch = s.peerSendEpoch[peer]
		s.syncMu.Unlock()
		if epoch == 0 {
			return false
		}
	}
	pmu := s.peerSyncLock(peer)
	pmu.Lock()
	defer pmu.Unlock()

	dirty, err := s.st.FarDirty(peer)
	if err != nil {
		return false
	}
	if len(dirty) == 0 {
		return true
	}
	allOK := true
	for i, sid := range dirty {
		item, err := s.buildSyncItem(peer, sid)
		if err != nil {
			s.markSyncAuto(peer, sid)
			allOK = false
			continue
		}
		req := SyncSessionReq{
			Epoch:          epoch,
			Session:        item.Session,
			Seq:            item.Seq,
			Auto:           s.isSyncAuto(peer, sid),
			Channels:       item.Channels,
			Recoverable:    item.Recoverable,
			CreatedBy:      item.CreatedBy,
			CreatedChannel: item.CreatedChannel,
		}
		raw, err := json.Marshal(req)
		if err != nil {
			s.markSyncAuto(peer, sid)
			allOK = false
			continue
		}
		replyRaw, err := s.host.SendSyncSession(ctx, peer, raw)
		if err != nil {
			s.host.Logf("ownership: SyncSession %s to %s failed: %v", sid, peer, err)
			for _, rem := range dirty[i:] {
				s.markSyncAuto(peer, rem)
			}
			s.syncMu.Lock()
			s.peerSendEpoch[peer] = 0
			s.syncMu.Unlock()
			return false
		}
		var resp SyncSessionResp
		if err := json.Unmarshal(replyRaw, &resp); err != nil {
			s.markSyncAuto(peer, sid)
			allOK = false
			continue
		}
		if resp.Rejected == "stale epoch" {
			for _, rem := range dirty[i:] {
				s.markSyncAuto(peer, rem)
			}
			s.syncMu.Lock()
			s.peerSendEpoch[peer] = 0
			s.syncMu.Unlock()
			return false
		}
		if resp.Retryable {
			// Transient DB/read error on R: keep dirty and retry as auto (#3890).
			s.markSyncAuto(peer, sid)
			allOK = false
			continue
		}
		if resp.Rejected != "" {
			s.host.Logf("ownership: peer %s permanently rejected SyncSession %s: %s", peer, sid, resp.Rejected)
			_ = s.st.ClearFarDirty(peer, sid, item.Seq)
			s.clearSyncAutoIfClean(peer, sid, item.Seq)
			continue
		}
		ownerArch := false
		if !resp.Ignored {
			if saved, err := s.putFarSnapshot(sid, FarSnapshot{
				Epoch: epoch,
				Rev:   resp.Rev,
				View:  resp.View,
			}, false); err == nil && saved && resp.View.Archived {
				ownerArch = true
			}
		}
		_ = s.st.ClearFarDirty(peer, sid, resp.AckSeq)
		s.clearSyncAutoIfClean(peer, sid, resp.AckSeq)
		if ownerArch {
			s.host.OnOwnerArchived(sid)
		}
	}
	return allOK
}

// scheduleRetry is the single deduplicated exponential backoff worker used for
// both A->R sync retries ("sync:"+peer) and R->A push retries ("push:"+peer).
func (s *Service) scheduleRetry(key string, fn func() bool) {
	s.retryMu.Lock()
	if s.closed || s.retrying[key] {
		s.retryMu.Unlock()
		return
	}
	s.retrying[key] = true
	s.wg.Add(1)
	s.retryMu.Unlock()

	go func() {
		defer s.wg.Done()
		defer func() {
			s.retryMu.Lock()
			delete(s.retrying, key)
			s.retryMu.Unlock()
		}()
		for attempt := 0; ; attempt++ {
			delay := RetryDelays[min(attempt, len(RetryDelays)-1)]
			t := time.NewTimer(delay)
			select {
			case <-s.ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
			if fn() {
				return
			}
		}
	}()
}

func (s *Service) peerEpoch(peer string) int64 {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	return s.peerSendEpoch[peer]
}

func (s *Service) markSyncAuto(peer, sid string) {
	s.retryMu.Lock()
	defer s.retryMu.Unlock()
	if s.syncAuto[peer] == nil {
		s.syncAuto[peer] = make(map[string]bool)
	}
	s.syncAuto[peer][sid] = true
}

func (s *Service) isSyncAuto(peer, sid string) bool {
	s.retryMu.Lock()
	defer s.retryMu.Unlock()
	return s.syncAuto[peer][sid]
}

func (s *Service) clearSyncAutoIfClean(peer, sid string, ackSeq int64) {
	curSeq, err := s.st.FarSeq(sid)
	if err != nil || ackSeq < curSeq {
		return
	}
	s.retryMu.Lock()
	if m := s.syncAuto[peer]; m != nil {
		delete(m, sid)
		if len(m) == 0 {
			delete(s.syncAuto, peer)
		}
	}
	s.retryMu.Unlock()
}

// SyncPeerNow marks sid dirty for peer and flushes synchronously so R holds the latest
// recoverable list before A sends Open(ChannelID) for an immediate restore (#3988).
func (s *Service) SyncPeerNow(ctx context.Context, peer, sid string) error {
	if peer == "" || sid == "" || ShouldSkipSync(s.host.PeerSupportsOwnership(peer)) || !s.host.PeerOnline(peer) {
		return nil
	}
	if err := s.markFarChanged(peer, sid, false); err != nil {
		return err
	}
	if !s.flushDirtyPeer(ctx, peer) {
		return fmt.Errorf("ownership: sync %s to %s failed", sid, peer)
	}
	return nil
}

func (s *Service) scheduleSyncRetry(peer string) {
	s.scheduleRetry("sync:"+peer, func() bool {
		return s.flushDirtyPeer(s.ctx, peer)
	})
}

func (s *Service) enqueuePush(peer, sid string, rev int64) {
	s.retryMu.Lock()
	if s.closed {
		s.retryMu.Unlock()
		return
	}
	if s.pushDirty[peer] == nil {
		s.pushDirty[peer] = make(map[string]int64)
	}
	if rev > s.pushDirty[peer][sid] {
		s.pushDirty[peer][sid] = rev
	}
	s.retryMu.Unlock()
	s.kickPeerPush(peer)
}

func (s *Service) kickPeerPush(peer string) {
	if peer == "" || ShouldSkipSync(s.host.PeerSupportsOwnership(peer)) || !s.host.PeerOnline(peer) {
		return
	}
	s.retryMu.Lock()
	if s.closed || s.pushActive[peer] || len(s.pushDirty[peer]) == 0 {
		s.retryMu.Unlock()
		return
	}
	s.pushActive[peer] = true
	s.wg.Add(1)
	s.retryMu.Unlock()

	go func() {
		defer s.wg.Done()
		for {
			if !s.flushPushPeer(peer) {
				s.retryMu.Lock()
				delete(s.pushActive, peer)
				s.retryMu.Unlock()
				s.schedulePushRetry(peer)
				return
			}
			s.retryMu.Lock()
			if s.closed || !s.host.PeerOnline(peer) || ShouldSkipSync(s.host.PeerSupportsOwnership(peer)) || len(s.pushDirty[peer]) == 0 {
				delete(s.pushActive, peer)
				s.retryMu.Unlock()
				return
			}
			s.retryMu.Unlock()
		}
	}()
}

func (s *Service) flushPushPeer(peer string) bool {
	if ShouldSkipSync(s.host.PeerSupportsOwnership(peer)) || !s.host.PeerOnline(peer) {
		return false
	}
	s.retryMu.Lock()
	sids := make([]string, 0, len(s.pushDirty[peer]))
	for id := range s.pushDirty[peer] {
		sids = append(sids, id)
	}
	s.retryMu.Unlock()
	if len(sids) == 0 {
		return true
	}
	slices.Sort(sids)
	allOK := true
	for _, id := range sids {
		if !s.host.PeerOnline(peer) {
			allOK = false
			break
		}
		rec, ok, err := s.st.Get(id)
		if err != nil {
			allOK = false
			continue
		}
		if !ok {
			s.retryMu.Lock()
			delete(s.pushDirty[peer], id)
			s.retryMu.Unlock()
			continue
		}
		local, err := s.host.LocalChannels(id)
		if err != nil {
			allOK = false
			continue
		}
		_, archived, err := s.host.PeerSessionExists(id)
		if err != nil {
			allOK = false
			continue
		}
		pv := BuildPeerView(s.host.Node(), rec, local, archived, peer, func(chID string) bool {
			return s.host.ChannelSharedWithPeer(chID, peer)
		})
		s.syncMu.Lock()
		epoch := s.peerRecvEpoch[peer]
		s.syncMu.Unlock()
		raw, err := json.Marshal(OwnershipPush{Epoch: epoch, Session: id, Rev: rec.Rev, OwnerArchived: archived, View: pv})
		if err != nil {
			allOK = false
			continue
		}
		if err := s.host.PushOwnership(s.ctx, peer, raw); err != nil {
			s.host.Logf("ownership: push %s to %s failed: %v", id, peer, err)
			allOK = false
			continue
		}
		s.retryMu.Lock()
		if s.pushDirty[peer][id] <= rec.Rev {
			delete(s.pushDirty[peer], id)
		}
		s.retryMu.Unlock()
	}
	return allOK
}

func (s *Service) schedulePushRetry(peer string) {
	s.scheduleRetry("push:"+peer, func() bool {
		s.retryMu.Lock()
		if s.closed || s.pushActive[peer] || len(s.pushDirty[peer]) == 0 {
			s.retryMu.Unlock()
			return true
		}
		s.pushActive[peer] = true
		s.retryMu.Unlock()

		ok := s.flushPushPeer(peer)

		s.retryMu.Lock()
		delete(s.pushActive, peer)
		more := !s.closed && len(s.pushDirty[peer]) > 0
		s.retryMu.Unlock()
		if ok && more {
			s.kickPeerPush(peer)
			return true
		}
		return ok
	})
}

func (s *Service) peerViewOf(sid, peer string) (PeerView, bool) {
	rec, ok, err := s.st.Get(sid)
	if err != nil || !ok {
		return PeerView{}, false
	}
	local, err := s.host.LocalChannels(sid)
	if err != nil {
		return PeerView{}, false
	}
	_, archived, err := s.host.PeerSessionExists(sid)
	if err != nil {
		return PeerView{}, false
	}
	return BuildPeerView(s.host.Node(), rec, local, archived, peer, func(chID string) bool {
		return s.host.ChannelSharedWithPeer(chID, peer)
	}), true
}

func (s *Service) notifyPeers(sid string, rec Record, skipPeer string) {
	peers := make(map[string]bool)
	for _, seat := range rec.RemoteRunsIn {
		if node, _, ok := SplitChannel(seat.Channel); ok && node != s.host.Node() && node != skipPeer {
			peers[node] = true
		}
	}
	for _, ch := range rec.RemoteRecoverableIn {
		if node, _, ok := SplitChannel(ch); ok && node != s.host.Node() && node != skipPeer {
			peers[node] = true
		}
	}
	if held, err := s.host.PeersHolding(sid); err == nil {
		for _, peer := range held {
			if peer != "" && peer != skipPeer {
				peers[peer] = true
			}
		}
	}
	for peer := range peers {
		if ShouldSkipSync(s.host.PeerSupportsOwnership(peer)) || !s.host.PeerOnline(peer) {
			continue
		}
		s.enqueuePush(peer, sid, rec.Rev)
	}
}
