package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/access"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/fault"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/ownership"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
)

type ownershipStore struct {
	st *store.Store
	s  *Server
}

func toOwnRecord(r store.OwnershipRecord) ownership.Record {
	runs := make([]ownership.Seat, len(r.RemoteRunsIn))
	for i, s := range r.RemoteRunsIn {
		runs[i] = ownership.Seat{Channel: s.Channel, Name: s.Name, Archived: s.Archived, JoinedAt: s.JoinedAt}
	}
	return ownership.Record{
		Session:             r.Session,
		ForChannel:          r.ForChannel,
		Home:                r.Home,
		CreatedBy:           r.CreatedBy,
		RemoteRunsIn:        runs,
		RemoteRecoverableIn: slices.Clone(r.RemoteRecoverableIn),
		Rev:                 r.Rev,
	}
}

func toStoreRecord(r ownership.Record) store.OwnershipRecord {
	runs := make([]store.OwnershipSeat, len(r.RemoteRunsIn))
	for i, s := range r.RemoteRunsIn {
		runs[i] = store.OwnershipSeat{Channel: s.Channel, Name: s.Name, Archived: s.Archived, JoinedAt: s.JoinedAt}
	}
	return store.OwnershipRecord{
		Session:             r.Session,
		ForChannel:          r.ForChannel,
		Home:                r.Home,
		CreatedBy:           r.CreatedBy,
		RemoteRunsIn:        runs,
		RemoteRecoverableIn: slices.Clone(r.RemoteRecoverableIn),
		Rev:                 r.Rev,
	}
}

func (o ownershipStore) Get(sid string) (ownership.Record, bool, error) {
	r, ok, err := o.st.GetOwnership(sid)
	if err != nil || !ok {
		return ownership.Record{}, false, err
	}
	return toOwnRecord(r), true, nil
}

func (o ownershipStore) Put(rec ownership.Record) error {
	var namesChanged bool
	if o.s != nil {
		if prev, ok, _ := o.st.GetOwnership(rec.Session); ok {
			prevBy := map[string]string{}
			for _, x := range prev.RemoteRunsIn {
				prevBy[x.Channel] = x.Name
			}
			for _, x := range rec.RemoteRunsIn {
				if prevBy[x.Channel] != x.Name {
					namesChanged = true
					break
				}
			}
		}
	}
	if err := o.st.PutOwnership(toStoreRecord(rec)); err != nil {
		return err
	}
	if namesChanged && o.s != nil {
		touched := []string{rec.Session}
		if o.s.ch != nil {
			touched = append(touched, o.s.ch.Of(rec.Session)...)
		}
		o.s.membersChanged(touched...)
	}
	return nil
}

func (o ownershipStore) Delete(sid string) error {
	return o.st.DeleteOwnership(sid)
}

func (o ownershipStore) List() ([]ownership.Record, error) {
	rows, err := o.st.ListOwnership()
	if err != nil {
		return nil, err
	}
	out := make([]ownership.Record, len(rows))
	for i, r := range rows {
		out[i] = toOwnRecord(r)
	}
	return out, nil
}

func (o ownershipStore) FarSeq(sid string) (int64, error)     { return o.st.FarSeq(sid) }
func (o ownershipStore) BumpFarSeq(sid string) (int64, error) { return o.st.BumpFarSeq(sid) }
func (o ownershipStore) MarkFarDirty(peer, sid string) error  { return o.st.MarkFarDirty(peer, sid) }
func (o ownershipStore) ClearFarDirty(peer, sid string, seq int64) error {
	return o.st.ClearFarDirty(peer, sid, seq)
}
func (o ownershipStore) FarDirty(peer string) ([]string, error) { return o.st.FarDirty(peer) }
func (o ownershipStore) GetFarOwnership(sid string) (ownership.FarSnapshot, bool, error) {
	raw, ok, err := o.st.GetFarOwnershipRaw(sid)
	if err != nil || !ok {
		return ownership.FarSnapshot{}, false, err
	}
	var snap ownership.FarSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return ownership.FarSnapshot{}, false, err
	}
	return snap, true, nil
}
func (o ownershipStore) ListFarOwnership() (map[string]ownership.FarSnapshot, error) {
	raws, err := o.st.ListFarOwnershipRaw()
	if err != nil {
		return nil, err
	}
	out := make(map[string]ownership.FarSnapshot, len(raws))
	for sid, raw := range raws {
		var snap ownership.FarSnapshot
		if err := json.Unmarshal(raw, &snap); err != nil {
			continue
		}
		out[sid] = snap
	}
	return out, nil
}
func (o ownershipStore) PutFarOwnership(sid string, snap ownership.FarSnapshot) error {
	b, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	prev, had, _ := o.st.GetFarOwnershipRaw(sid)
	if err := o.st.PutFarOwnershipRaw(sid, b); err != nil {
		return err
	}
	if o.s != nil && (!had || !bytes.Equal(prev, b)) {
		// Pass only local channel IDs — never a far session ID — so s.m.Refresh
		// cannot overwrite the far session's pushed hub state (background/holders).
		var chs []string
		if o.s.ch != nil {
			chs = o.s.ch.Of(sid)
		}
		o.s.membersChanged(chs...)
	}
	return nil
}
func (o ownershipStore) DeleteFarSyncState(sid string) error { return o.st.DeleteFarSyncState(sid) }

type ownershipHost struct {
	s *Server
}

func (h ownershipHost) Node() string { return h.s.self }
func (h ownershipHost) Now() int64   { return time.Now().UnixMilli() }

func (h ownershipHost) makeSeat(vis store.Visibility, m store.ChannelMember) ownership.Seat {
	name := ""
	if h.s.ch != nil {
		if info, ok := h.s.ch.Channel(m.Channel); ok {
			name = info.Name
		}
	}
	return ownership.Seat{
		Channel:  ownership.FullChannel(h.s.self, m.Channel),
		Name:     name,
		Archived: channelArchived(vis, m.Channel),
		JoinedAt: m.Joined,
	}
}

func (h ownershipHost) LocalChannels(sid string) ([]ownership.Seat, error) {
	if h.s.st == nil || sid == "" {
		return nil, nil
	}
	vis, err := h.s.st.Visibility()
	if err != nil {
		return nil, err
	}
	rows, err := h.s.st.AllChannelMembers()
	if err != nil {
		return nil, err
	}
	var out []ownership.Seat
	for _, m := range rows {
		msid, ok := h.s.sessionOf(m.Member)
		if !ok || msid != sid {
			continue
		}
		out = append(out, h.makeSeat(vis, m))
	}
	return out, nil
}

func (h ownershipHost) AllLocalSeats() (map[string][]ownership.Seat, map[string]bool, error) {
	if h.s.st == nil {
		return nil, nil, nil
	}
	vis, err := h.s.st.Visibility()
	if err != nil {
		return nil, nil, err
	}
	rows, err := h.s.st.AllChannelMembers()
	if err != nil {
		return nil, nil, err
	}
	seats := make(map[string][]ownership.Seat)
	for _, m := range rows {
		msid, ok := h.s.sessionOf(m.Member)
		if !ok || msid == "" {
			continue
		}
		seats[msid] = append(seats[msid], h.makeSeat(vis, m))
	}
	archived := make(map[string]bool)
	for vk, row := range vis {
		if vk[0] != "" && vk[1] != "" && !row.Shown {
			archived[vk[1]] = true
		}
	}
	if h.s.m != nil {
		for id := range h.s.m.GoneSessions(vis) {
			archived[id] = true
		}
	}
	return seats, archived, nil
}

func (h ownershipHost) LocalArchivedChannels(sid string) ([]string, error) {
	if h.s.st == nil || sid == "" {
		return nil, nil
	}
	rows, err := h.s.st.KeptUnder("archived:")
	if err != nil {
		return nil, err
	}
	var out []string
	for k, v := range rows {
		if v == "" {
			continue
		}
		rest := strings.TrimPrefix(k, "archived:")
		ch, member, ok := strings.Cut(rest, "/")
		if !ok || ch == "" || member == "" {
			continue
		}
		msid, isAgent := h.s.sessionOf(member)
		if !isAgent {
			if _, after, found := strings.Cut(member, "/agent:"); found && after == sid {
				msid, isAgent = after, true
			}
		}
		if isAgent && msid == sid {
			out = append(out, ownership.FullChannel(h.s.self, ch))
		}
	}
	return ownership.NormalizeStrings(out), nil
}

func (h ownershipHost) AllLocalSeatedAgents() ([]string, error) {
	if h.s.st == nil {
		return nil, nil
	}
	rows, err := h.s.st.AllChannelMembers()
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var out []string
	for _, m := range rows {
		sid, ok := h.s.sessionOf(m.Member)
		if !ok || sid == "" || seen[sid] || (h.s.far != nil && h.s.far.Far(sid) != "") {
			continue
		}
		seen[sid] = true
		out = append(out, sid)
	}
	return out, nil
}

func (h ownershipHost) LocalSessions() ([]ownership.LocalSessionInfo, error) {
	seen := make(map[string]ownership.LocalSessionInfo)
	if h.s.m != nil {
		list, err := h.s.m.List(context.Background())
		if err != nil {
			return nil, err
		}
		for _, row := range list {
			if row.Channel || row.Subagent || row.Node != "" {
				continue
			}
			if h.s.far != nil && h.s.far.Far(row.ID) != "" {
				continue
			}
			seen[row.ID] = ownership.LocalSessionInfo{Session: row.ID, Archived: row.Archived}
		}
	}
	if h.s.st != nil {
		vis, err := h.s.st.Visibility()
		if err != nil {
			return nil, err
		}
		for vk, row := range vis {
			agent, sid := vk[0], vk[1]
			if agent == "" || sid == "" {
				continue
			}
			if h.s.far != nil && h.s.far.Far(sid) != "" {
				continue
			}
			if h.s.ch != nil {
				if _, isCh := h.s.ch.Channel(sid); isCh {
					continue
				}
			}
			if _, had := seen[sid]; !had {
				seen[sid] = ownership.LocalSessionInfo{Session: sid, Archived: !row.Shown}
			}
		}
	}
	out := make([]ownership.LocalSessionInfo, 0, len(seen))
	for _, v := range seen {
		out = append(out, v)
	}
	return out, nil
}

func (h ownershipHost) ChannelAgents(ch string) []string {
	if h.s.ch == nil || ch == "" {
		return nil
	}
	return h.s.ch.Agents(ch)
}

func (h ownershipHost) FarApp(sid string) string {
	if h.s.far == nil || sid == "" {
		return ""
	}
	return h.s.far.Far(sid)
}

func (h ownershipHost) FarSessionsOf(peer string) ([]string, error) {
	if h.s.st == nil || peer == "" {
		return nil, nil
	}
	rows, err := h.s.st.KeptUnder(farPrefix)
	if err != nil {
		return nil, err
	}
	var out []string
	for k, v := range rows {
		var r farRow
		if v == "" || json.Unmarshal([]byte(v), &r) != nil || r.App != peer {
			continue
		}
		sid := strings.TrimPrefix(k, farPrefix)
		if sid != "" {
			out = append(out, sid)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (h ownershipHost) SessionExists(sid string) (exists, archived bool, err error) {
	return h.sessionExists(sid, true)
}

// PeerSessionExists reports archived=false for auto-archived missing-folder sessions
// so peers do not unseat or permanently archive them while the folder is away.
func (h ownershipHost) PeerSessionExists(sid string) (exists, archived bool, err error) {
	return h.sessionExists(sid, false)
}

func (h ownershipHost) sessionExists(sid string, includeGone bool) (exists, archived bool, err error) {
	if sid == "" {
		return false, false, nil
	}
	if h.s.m != nil {
		if st, merr := h.s.m.State(sid); merr == nil {
			return true, st.Archived && (includeGone || !h.s.onlyFolderGone(st)), nil
		}
	}
	if h.s.st != nil {
		vis, verr := h.s.st.Visibility()
		if verr != nil {
			return false, false, verr
		}
		for vk, row := range vis {
			if vk[0] != "" && vk[1] == sid {
				return true, !row.Shown, nil
			}
		}
	}
	return false, false, nil
}

func (h ownershipHost) PeerOnline(peer string) bool {
	if peer == "" {
		return false
	}
	if h.s.far != nil && h.s.far.Remote(peer).Online() {
		return true
	}
	_, ok := h.s.ownConns.Load(peer)
	return ok
}

func (h ownershipHost) PeerSupportsOwnership(peer string) bool {
	return h.s.peerOwnership(peer)
}

func (h ownershipHost) PeerHolds(peer, sid string) (forPeer, ok bool) {
	return h.s.heldValue(peer, sid)
}

func (h ownershipHost) PeersHolding(sid string) ([]string, error) {
	if h.s.st == nil || sid == "" {
		return nil, nil
	}
	prefix := session.HeldPrefix(sid)
	rows, err := h.s.st.KeptUnder(prefix)
	if err != nil {
		return nil, err
	}
	var out []string
	for k, v := range rows {
		whose := strings.TrimPrefix(k, prefix)
		if _, ok := session.ParseHeldValue(v); ok && whose != "" {
			out = append(out, whose)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (h ownershipHost) ChannelSharedWithPeer(chID, peer string) bool {
	if chID == "" || peer == "" || h.s.links == nil {
		return false
	}
	g, ok := h.s.guildOf(chID)
	if !ok {
		return false
	}
	l, ok := h.s.links.ByApp(peer)
	if !ok {
		return false
	}
	return h.s.linkHasGroup(l, g)
}

func (h ownershipHost) SendSyncOwnership(ctx context.Context, peer string, raw []byte) ([]byte, error) {
	if h.s.far == nil {
		return nil, sessions.ErrOffline
	}
	return h.s.far.Remote(peer).SyncOwnership(ctx, raw)
}

func (h ownershipHost) SendSyncSession(ctx context.Context, peer string, raw []byte) ([]byte, error) {
	if h.s.far == nil {
		return nil, sessions.ErrOffline
	}
	return h.s.far.Remote(peer).SyncSession(ctx, raw)
}

func (h ownershipHost) PushOwnership(ctx context.Context, peer string, raw []byte) error {
	v, ok := h.s.ownConns.Load(peer)
	if !ok {
		return sessions.ErrOffline
	}
	c, ok := v.(sessions.Conn)
	if !ok {
		return sessions.ErrOffline
	}
	return c.Write(ctx, sessions.Msg{Ownership: raw})
}

func (h ownershipHost) LegacyFacts(sid string) (ownership.LegacyFacts, error) {
	return h.s.legacyFactsOf(sid)
}

func (h ownershipHost) ArchiveOwned(ctx context.Context, sids []string, owed func(string) bool) error {
	return h.s.archiveOwned(ctx, sids, owed)
}

func (s *Server) isWorking(sid string) bool {
	if s.m == nil || sid == "" {
		return false
	}
	st, err := s.m.State(sid)
	if err != nil {
		return false
	}
	switch st.Status {
	case api.StatusRunning, api.StatusStarting, api.StatusCompacting, api.StatusWaiting:
		return true
	}
	return false
}

func (h ownershipHost) IsWorking(sid string) bool {
	return h.s.isWorking(sid)
}

func (h ownershipHost) PeerJoining(sid, peer string) bool {
	return h.s.isPeerJoining(sid, peer)
}

func (h ownershipHost) OnOwnerArchived(sid string) {
	go h.s.onOwnerArchived(context.Background(), sid, false, nil)
}

func (h ownershipHost) OnOwnerCleared(oldSID, nextSID string) {
	go h.s.onOwnerCleared(context.Background(), caller{Identity: gate.HostIdentity}, oldSID, nextSID)
}

func (h ownershipHost) ClearedTo(oldSID string) string {
	if h.s.st == nil || oldSID == "" {
		return ""
	}
	return h.s.st.NextCleared(oldSID)
}

func (h ownershipHost) Logf(format string, args ...any) {
	h.s.logf(format, args...)
}

func (s *Server) legacyFactsOf(sid string) (ownership.LegacyFacts, error) {
	var f ownership.LegacyFacts
	if sp := s.spawnedOf(sid); sp != nil {
		f.HasSpawned = true
		f.SpawnedChannel = sp.Channel
		f.SpawnedBy = sp.By
	}
	if s.st != nil {
		heldPrefix := session.HeldPrefix(sid)
		rows, err := s.st.KeptUnder(heldPrefix)
		if err != nil {
			return f, err
		}
		for k, v := range rows {
			whose := strings.TrimPrefix(k, heldPrefix)
			if forPeer, ok := session.ParseHeldValue(v); ok && whose != "" {
				f.Held = append(f.Held, ownership.HeldPeer{Peer: whose, ForPeer: forPeer})
			}
		}
		slices.SortFunc(f.Held, func(a, b ownership.HeldPeer) int {
			return strings.Compare(a.Peer, b.Peer)
		})
		drovePrefix := "drove:" + sid + "/"
		drows, err := s.st.KeptUnder(drovePrefix)
		if err != nil {
			return f, err
		}
		for k, v := range drows {
			if v != "" {
				f.DrovePeers = append(f.DrovePeers, strings.TrimPrefix(k, drovePrefix))
			}
		}
		slices.Sort(f.DrovePeers)
	}
	return f, nil
}

func (s *Server) ownFullChannel(ch string) string {
	return ownership.FullChannel(s.self, ch)
}

func (s *Server) peerOwnership(app string) bool {
	if app == "" {
		return false
	}
	if s.far != nil {
		if rm := s.far.Remote(app); rm.Online() {
			return rm.Gives(sessions.GivesOwnership)
		}
	}
	if s.links != nil {
		if l, ok := s.links.ByApp(app); ok {
			return s.ir.Takes(l.ID, sessions.GivesOwnership)
		}
	}
	return false
}

func (s *Server) initOwnership() {
	if s.st == nil || s.ch == nil {
		return
	}
	s.own = ownership.New(ownershipStore{st: s.st, s: s}, ownershipHost{s: s})
	if s.m != nil {
		s.m.SetRemoteHeld(s.own.RemoteOnlySet)
	}
	s.ch.OnAgentJoined = func(ch, sid string) {
		if s.own != nil {
			if err := s.own.OnJoined(context.Background(), sid, ch); err != nil {
				s.logf("ownership: join %s in %s: %v", sid, ch, err)
			}
		}
	}
	s.ch.OnAgentLeft = func(ch, sid string) {
		if s.own != nil {
			if _, err := s.own.Remove(context.Background(), sid, ch); err != nil {
				s.logf("ownership: leave %s from %s: %v", sid, ch, err)
			}
		}
	}
	s.ch.OnAgentMoved = func(old, next string) {
		if s.own != nil {
			s.own.OnCleared(old, next)
		}
	}
	s.st.OnShown = func(ids []string, shown bool) {
		if s.own == nil || s.closed.Load() {
			return
		}
		var chs []string
		for _, id := range ids {
			if _, isCh := s.ch.Channel(id); isCh {
				chs = append(chs, id)
				continue
			}
			if s.far != nil && s.far.Far(id) != "" {
				continue
			}
			if !shown {
				s.releaseHeldOnArchive(id)
			}
			if err := s.own.OnArchived(context.Background(), id, !shown); err != nil {
				s.logf("ownership: archived(%v) %s: %v", !shown, id, err)
			}
			if !shown && s.ch != nil && len(s.ch.Of(id)) > 0 {
				skipGone := false
				if s.m != nil {
					if st, err := s.m.State(id); err == nil && st.Gone {
						skipGone = true
					}
				}
				if !skipGone {
					s.queueUnseat(id)
					if s.inArchiveBatch.Load() == 0 {
						go s.drainPendingUnseats(context.Background())
					}
				}
			}
		}
		if len(chs) > 0 {
			if err := s.own.ArchiveChannels(context.Background(), chs, !shown); err != nil {
				s.logf("ownership: channel shown(%v) %v: %v", shown, chs, err)
			}
			if !shown && s.inArchiveBatch.Load() == 0 {
				go s.own.DrainPendingArchives(context.Background())
			}
		}
	}
	if _, _, _, err := s.own.ReconcileStartup(); err != nil {
		s.logf("ownership: startup reconcile: %v", err)
	}
}

// SyncOwnership implements sessions.OwnershipPeer (opaque passthrough).
func (p linkPeer) SyncOwnership(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	if p.s.own == nil {
		return nil, session.ErrNotFound
	}
	whose := p.whose()
	var req ownership.SyncOwnershipReq
	hasReq := json.Unmarshal(raw, &req) == nil
	if hasReq {
		for _, it := range req.Sessions {
			p.s.clearPeerJoining(it.Session, whose)
		}
	}
	reply, err := p.s.own.HandleSyncOwnership(ctx, whose, raw)
	if err == nil && hasReq && len(req.Sessions) > 0 && p.s.st != nil {
		var resp ownership.SyncOwnershipResp
		if json.Unmarshal(reply, &resp) == nil {
			activeOK := make(map[string]bool, len(resp.Results))
			for _, res := range resp.Results {
				if res.Rejected == "" && !res.Retryable && !res.View.Archived {
					activeOK[res.Session] = true
				}
			}
			for _, it := range req.Sessions {
				if len(it.Channels) > 0 && activeOK[it.Session] {
					_ = p.s.st.ForgetKept(archReleasedKey(it.Session, whose))
				}
			}
		}
	}
	return reply, err
}

// SyncSession implements sessions.OwnershipPeer (opaque passthrough).
func (p linkPeer) SyncSession(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	if p.s.own == nil {
		return nil, session.ErrNotFound
	}
	whose := p.whose()
	var req ownership.SyncSessionReq
	hasReq := json.Unmarshal(raw, &req) == nil
	if hasReq {
		p.s.clearPeerJoining(req.Session, whose)
	}
	reply, err := p.s.own.HandleSyncSession(ctx, whose, raw)
	if err == nil && hasReq && len(req.Channels) > 0 && p.s.st != nil {
		var resp ownership.SyncSessionResp
		if json.Unmarshal(reply, &resp) == nil && resp.Rejected == "" && !resp.Retryable && !resp.View.Archived {
			_ = p.s.st.ForgetKept(archReleasedKey(req.Session, whose))
		}
	}
	return reply, err
}

// ArchiveFromHome implements sessions.OwnershipPeer (opaque passthrough).
func (p linkPeer) ArchiveFromHome(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	if p.s.own == nil {
		return nil, session.ErrNotFound
	}
	return p.s.own.HandleArchiveFromHome(ctx, p.whose(), raw)
}

// ClearSession implements sessions.OwnershipPeer for cross-node /clear.
func (p linkPeer) ClearSession(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var req ownership.ClearSessionReq
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("ownership: decode ClearSessionReq: %w", err)
	}
	whose := p.whose()
	if req.Session == "" || !p.s.peerDrives(whose, req.Session) {
		return json.Marshal(ownership.ClearSessionResp{Status: http.StatusForbidden, Error: "session is not held by this node"})
	}
	if p.s.own != nil {
		if archOnly, _ := p.s.own.IsArchivedOnly(req.Session); archOnly {
			return json.Marshal(ownership.ClearSessionResp{Status: http.StatusForbidden, Error: "all channels this agent is in are archived"})
		}
	}
	nid, err := p.s.m.Clear(ctx, req.Session, req.From)
	if err != nil {
		return json.Marshal(ownership.ClearSessionResp{Status: http.StatusInternalServerError, Error: err.Error()})
	}

	return json.Marshal(ownership.ClearSessionResp{Session: nid, Status: http.StatusOK})
}

// WatchOwnership tracks the peer's active sessions.Conn for R -> A ownership pushes.
func (p linkPeer) WatchOwnership(ctx context.Context, c sessions.Conn) {
	whose := p.whose()
	if whose == "" {
		return
	}
	p.s.ownConns.Store(whose, c)
	<-ctx.Done()
	p.s.ownConns.CompareAndDelete(whose, c)
}

func (s *Server) computeOwnershipBackfill() (ownership.BackfillOutput, error) {
	h := ownershipHost{s: s}
	infos, err := h.LocalSessions()
	if err != nil {
		return ownership.BackfillOutput{}, err
	}
	seated, err := h.AllLocalSeatedAgents()
	if err != nil {
		return ownership.BackfillOutput{}, err
	}
	localSeats := make(map[string][]ownership.Seat, len(seated))
	legacy := make(map[string]ownership.LegacyFacts)
	seenIDs := make(map[string]bool, len(infos)+len(seated))

	for _, info := range infos {
		seenIDs[info.Session] = true
	}
	for _, sid := range seated {
		seats, err := h.LocalChannels(sid)
		if err != nil {
			return ownership.BackfillOutput{}, err
		}
		localSeats[sid] = seats
		seenIDs[sid] = true
	}
	for _, prefix := range []string{spawnedKey(""), session.HeldKey, "drove:"} {
		rows, err := s.st.KeptUnder(prefix)
		if err != nil {
			return ownership.BackfillOutput{}, err
		}
		for k, v := range rows {
			if v == "" {
				continue
			}
			var sid string
			switch prefix {
			case spawnedKey(""):
				sid = strings.TrimPrefix(k, prefix)
			case session.HeldKey:
				sid, _, _ = session.ParseHeldKey(k)
			case "drove:":
				sid, _, _ = strings.Cut(strings.TrimPrefix(k, prefix), "/")
			}
			if sid != "" && (s.far == nil || s.far.Far(sid) == "") {
				seenIDs[sid] = true
			}
		}
	}
	for sid := range seenIDs {
		leg, err := h.LegacyFacts(sid)
		if err != nil {
			return ownership.BackfillOutput{}, err
		}
		if leg.HasSpawned || len(leg.Held) > 0 || len(leg.DrovePeers) > 0 {
			legacy[sid] = leg
		}
	}

	return ownership.ComputeBackfill(ownership.BackfillInput{
		Node:       h.Node(),
		Now:        h.Now(),
		Sessions:   infos,
		LocalSeats: localSeats,
		Legacy:     legacy,
	}), nil
}

// upgradeOwnershipBackfill populates session_ownership for every node
// (including nodes with zero far agents) without stopping or archiving any agent.
func (s *Server) upgradeOwnershipBackfill() error {
	out, err := s.computeOwnershipBackfill()
	if err != nil {
		return err
	}
	recs := make([]store.OwnershipRecord, len(out.Records))
	for i, r := range out.Records {
		recs[i] = toStoreRecord(r)
	}
	inserted, err := s.st.SeedOwnership(recs)
	if err != nil {
		return err
	}
	s.logf("server: upgrade: ownership backfill seeded %d/%d rows (confirmed orphans=%d, needs reconcile=%d)",
		inserted, len(recs), len(out.Confirmed), len(out.NeedsReconcile))
	for _, c := range out.Confirmed {
		s.logf("server: upgrade: ownership orphan [confirmed] session=%s reason=%s spawned=%s", c.Session, c.Reason, c.SpawnedChannel)
	}
	for _, c := range out.NeedsReconcile {
		s.logf("server: upgrade: ownership orphan [needs_reconcile] session=%s peers=%v spawned=%s", c.Session, c.HeldPeers, c.SpawnedChannel)
	}
	return nil
}

func channelArchived(vis store.Visibility, ch string) bool {
	row, ok := vis.Row("", ch)
	return ok && !row.Shown
}

type keyLocks struct {
	mu sync.Mutex
	m  map[string]*keyLock
}

type keyLock struct {
	mu   sync.Mutex
	refs int
}

func (k *keyLocks) lock(id string) func() {
	k.mu.Lock()
	if k.m == nil {
		k.m = make(map[string]*keyLock)
	}
	e := k.m[id]
	if e == nil {
		e = &keyLock{}
		k.m[id] = e
	}
	e.refs++
	k.mu.Unlock()
	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		k.mu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(k.m, id)
		}
		k.mu.Unlock()
	}
}

func (k *keyLocks) lockAll(ids []string) func() {
	if len(ids) == 0 {
		return func() {}
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	unlocks := make([]func(), 0, len(sorted))
	for _, id := range sorted {
		if id != "" {
			unlocks = append(unlocks, k.lock(id))
		}
	}
	return func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}
}

// archiveOwned stops & archives local sessions (plus unseated subagents) and removes
// them from all local channels into each channel's archived list, announcing only in
// unarchived channels. Does NOT auto-archive emptied channels.
func (s *Server) archiveOwned(ctx context.Context, sids []string, owed func(string) bool) error {
	var local []string
	seen := map[string]bool{}
	for _, id := range sids {
		if id == "" || seen[id] || (s.far != nil && s.far.Far(id) != "") {
			continue
		}
		seen[id] = true
		local = append(local, id)
	}
	defer s.bringingLocks.lockAll(local)()
	if owed != nil {
		local = slices.DeleteFunc(local, func(id string) bool { return !owed(id) })
	}
	if len(local) == 0 {
		return nil
	}
	var toArchive []string
	if s.m != nil {
		if rows, err := s.m.AgentRows(ctx); err == nil {
			for i, row := range rows {
				if row.Launcher == "" || seen[row.ID] {
					continue
				}
				if len(s.ch.Of(row.ID)) > 0 {
					rows[i].Launcher = ""
					continue
				}
				if s.own != nil {
					if v, ok := s.own.Inspect(row.ID); ok && len(v.RunsIn) > 0 {
						rows[i].Launcher = ""
					}
				}
			}
			toArchive = session.ArchiveIDs(rows, local, true)
		}
	}
	if len(toArchive) == 0 {
		toArchive = local
	}
	s.inArchiveBatch.Add(1)
	err := s.archiveSessionsBatch(ctx, toArchive, true)
	if err != nil {
		s.inArchiveBatch.Add(-1)
		s.logf("ownership: archive owned %v: %v", toArchive, err)
		return err
	}
	s.leaveAllLocalChannels(toArchive)
	s.inArchiveBatch.Add(-1)
	if err := s.archiveAgain(ctx, toArchive); err != nil {
		s.logf("ownership: archive again %v: %v", toArchive, err)
	}
	return nil
}

func (s *Server) leaveAllLocalChannels(sids []string) {
	if s.ch == nil || len(sids) == 0 {
		return
	}
	vis, _ := s.st.Visibility()
	hostCaller := caller{Identity: gate.HostIdentity}
	var touched []string
	for _, id := range sids {
		touched = append(touched, id)
		for _, ch := range s.ch.Of(id) {
			announce := !channelArchived(vis, ch)
			if err := s.leaveAgent(hostCaller, ch, id, true, announce); err != nil && !errors.Is(err, channel.ErrNoMember) {
				s.logf("ownership: leave %s from %s: %v", id, ch, err)
			}
			touched = append(touched, ch)
		}
	}
	s.membersChanged(touched...)
}

func (s *Server) queueUnseat(sid string) {
	if sid == "" {
		return
	}
	s.unseatMu.Lock()
	if s.pendingUnseat == nil {
		s.pendingUnseat = map[string]bool{}
	}
	s.pendingUnseat[sid] = true
	s.unseatMu.Unlock()
}

func (s *Server) drainPendingUnseats(_ context.Context) {
	s.unseatMu.Lock()
	if len(s.pendingUnseat) == 0 {
		s.unseatMu.Unlock()
		return
	}
	sids := make([]string, 0, len(s.pendingUnseat))
	for id := range s.pendingUnseat {
		sids = append(sids, id)
	}
	clear(s.pendingUnseat)
	s.unseatMu.Unlock()
	slices.Sort(sids)
	defer s.bringingLocks.lockAll(sids)()
	var active []string
	for _, id := range sids {
		if s.ch == nil || len(s.ch.Of(id)) == 0 {
			continue
		}
		if s.m != nil {
			if st, err := s.m.State(id); err == nil && (!st.Archived || st.Gone) {
				continue
			}
		}
		active = append(active, id)
	}
	s.leaveAllLocalChannels(active)
}

type peerJoinEntry struct {
	at          time.Time
	emptyBefore bool
}

// markPeerJoining marks sid as joining peer and sets emptyBefore only when sid
// had no home, was not archived before Open, and peer supports ownership sync (#3870).
func (s *Server) markPeerJoining(sid, peer string, archivedBefore bool) {
	emptyBefore := false
	if s.own != nil && !archivedBefore && s.peerOwnership(peer) {
		if v, ok := s.own.Inspect(sid); ok && v.Home == "" && !v.Archived {
			emptyBefore = true
		}
	}
	s.notePeerJoining(sid, peer, emptyBefore)
}

func (s *Server) notePeerJoining(sid, peer string, emptyBefore bool) {
	if sid == "" || peer == "" {
		return
	}
	key := peer + "\x00" + sid
	if !emptyBefore {
		if v, ok := s.peerJoining.Load(key); ok {
			if prev, ok := v.(peerJoinEntry); ok && prev.emptyBefore && time.Since(prev.at) <= 2*time.Minute {
				emptyBefore = true
			}
		}
	}
	s.peerJoining.Store(key, peerJoinEntry{at: time.Now(), emptyBefore: emptyBefore})
}

func (s *Server) clearPeerJoining(sid, peer string) bool {
	if sid == "" || peer == "" {
		return false
	}
	v, ok := s.peerJoining.LoadAndDelete(peer + "\x00" + sid)
	if !ok {
		return false
	}
	e, ok := v.(peerJoinEntry)
	return ok && e.emptyBefore && time.Since(e.at) <= 2*time.Minute
}

func archReleasedKey(id, whose string) string { return "arch-released:" + id + "/" + whose }

// releaseHeldOnArchive persists that R itself archived id for each ownership-sync
// holder while keeping held: intact. A late Close from that peer only releases its
// hold without re-archiving id (even across R restarts); older peers and offline
// peers keep their hold so restoring id leaves them able to talk (#4075).
func (s *Server) releaseHeldOnArchive(id string) {
	if s.st == nil || id == "" {
		return
	}
	peers, _ := s.holdersOf(id)
	for _, p := range peers {
		if s.peerOwnership(p) {
			if err := s.st.Keep(archReleasedKey(id, p), "1"); err != nil {
				s.logf("ownership: keep arch-released %s/%s: %v", id, p, err)
			}
		}
	}
}

func (s *Server) isPeerJoining(sid, peer string) bool {
	if sid == "" || peer == "" {
		return false
	}
	key := peer + "\x00" + sid
	v, ok := s.peerJoining.Load(key)
	if !ok {
		return false
	}
	e, ok := v.(peerJoinEntry)
	if !ok || time.Since(e.at) > 2*time.Minute {
		s.peerJoining.Delete(key)
		return false
	}
	return true
}

func (s *Server) hasOtherUnarchivedLocal(sid, excludeCh string) bool {
	if s.ch == nil || s.st == nil {
		return false
	}
	vis, _ := s.st.Visibility()
	return s.hasOtherUnarchivedLocalWith(vis, sid, excludeCh)
}

func (s *Server) hasOtherUnarchivedLocalWith(vis store.Visibility, sid, excludeCh string) bool {
	if s.ch == nil {
		return false
	}
	for _, ch := range s.ch.Of(sid) {
		if ch != excludeCh && !channelArchived(vis, ch) {
			return true
		}
	}
	return false
}

func (s *Server) legacyFarHome(sid string) string {
	if s.st == nil {
		return ""
	}
	vis, _ := s.st.Visibility()
	return s.legacyFarHomeWith(vis, s.spawnedOf(sid), sid)
}

func (s *Server) legacyFarHomeWith(vis store.Visibility, sp *api.Spawned, sid string) string {
	if sp == nil {
		return ""
	}
	chs := s.ch.Of(sid)
	if sp.Channel != "" && slices.Contains(chs, sp.Channel) && !channelArchived(vis, sp.Channel) {
		return sp.Channel
	}
	var seats []ownership.Seat
	for _, ch := range chs {
		if !channelArchived(vis, ch) {
			var joined int64
			if m, ok := s.memberRow(ch, s.agentID(sid)); ok {
				joined = m.Joined
			}
			seats = append(seats, ownership.Seat{Channel: ch, JoinedAt: joined})
		}
	}
	home, _ := ownership.PickHome(true, false, sp.Channel, seats)
	return home
}

func (s *Server) farWillArchiveWithIn(snap *ownership.Snapshot, vis store.Visibility, kept map[string]string, sid, ch string) bool {
	app := s.far.Far(sid)
	if app == "" {
		return false
	}
	if s.own != nil && s.peerOwnership(app) {
		var fs ownership.FarSnapshot
		var ok bool
		if snap != nil {
			fs, ok = snap.FarSnapshot(sid)
		} else {
			fs, ok = s.own.FarSnapshot(sid)
		}
		if ok {
			return fs.View.ForChannel && fs.View.Home == s.ownFullChannel(ch) && !fs.View.HasOtherActive && !s.hasOtherUnarchivedLocalWith(vis, sid, ch)
		}
	}
	sp := parseSpawned(kept[spawnedKey(sid)])
	return sp != nil && s.legacyFarHomeWith(vis, sp, sid) == ch && !s.hasOtherUnarchivedLocalWith(vis, sid, ch)
}

func (s *Server) farIsSoleChannel(sid, ch string) bool {
	app := s.far.Far(sid)
	if app == "" {
		return false
	}
	if s.own != nil && s.peerOwnership(app) {
		if snap, ok := s.own.FarSnapshot(sid); ok {
			return snap.View.ForChannel && !snap.View.HasOtherActive && !s.hasOtherUnarchivedLocal(sid, ch)
		}
	}
	return s.spawnedOf(sid) != nil && !s.hasOtherUnarchivedLocal(sid, ch)
}

func (s *Server) archiveLegacyFarAfterChannels(ctx context.Context, c caller, channels []string) {
	if s.far == nil || s.ch == nil {
		return
	}
	seen := map[string]bool{}
	for _, ch := range channels {
		for _, sid := range s.ch.Agents(ch) {
			if seen[sid] {
				continue
			}
			seen[sid] = true
			app := s.far.Far(sid)
			if app == "" || s.peerOwnership(app) {
				continue
			}
			if s.spawnedOf(sid) != nil && !s.hasOtherUnarchivedLocal(sid, "") {
				if err := s.ss.Archive(ctx, sid, true); err != nil {
					s.logf("ownership: legacy far archive %s: %v", sid, err)
					continue
				}
				s.onOwnerArchived(ctx, sid, true, &c)
			}
		}
	}
}

func (s *Server) onOwnerCleared(ctx context.Context, c caller, oldSID, nextSID string) {
	if oldSID == "" || nextSID == "" || oldSID == nextSID || s.far == nil {
		return
	}
	defer s.ownArchMu.lock(oldSID)()
	app := s.far.Far(oldSID)
	if app == "" {
		return
	}
	oldChs := s.ch.Of(oldSID)
	ctx = context.WithoutCancel(ctx)
	if s.own != nil {
		if snap, ok := s.own.FarSnapshot(nextSID); ok && snap.View.Archived {
			// nextSID is already archived on its running node (e.g. cleared then archived while offline).
			// Never call farAttach/Open here or the running node would unarchive it.
			oldRow, hasRow := s.farOf(oldSID)
			if !hasRow {
				oldRow = farRow{App: app}
			}
			oldRow.Pending = false
			if err := s.keepFar(nextSID, oldRow); err != nil {
				s.logf("ownership: owner cleared archived keepFar %s -> %s: %v", oldSID, nextSID, err)
				return
			}
			if st, _ := s.far.FarLast(oldSID); st != nil {
				cp := *st
				cp.ID = nextSID
				cp.Node = app
				cp.Status = api.StatusIdle
				cp.Background = false
				cp.WorkChannel = ""
				cp.Waits = nil
				cp.In = nil
				s.farHere(&cp)
				cp.Archived = true
				s.far.Remote(app).Seed(cp)
				s.seedFarShown(cp)
				s.farSaved.updates.Lock()
				s.farSaved.mu.Lock()
				delete(s.farSaved.at, nextSID)
				s.farSaved.mu.Unlock()
				s.keepFarState(cp)
				s.farSaved.updates.Unlock()
			}
			s.cleared(oldSID, nextSID)
			if s.st != nil {
				_ = s.st.ClearFarSnapshot(oldSID)
			}
			s.farLeft(ctx, oldSID)
			s.onOwnerArchived(ctx, nextSID, true, nil)
			return
		}
	}
	// The running node moved this node's hold to nextSID as it cleared (cleared): nothing to ask for.
	row, ok := s.farOf(oldSID)
	if !ok {
		row = farRow{App: app}
	}
	row.Pending = false
	if err := s.keepFar(nextSID, row); err != nil {
		s.logf("ownership: owner cleared keepFar %s -> %s: %v", oldSID, nextSID, err)
		return
	}
	if _, err := s.far.Remote(app).State(nextSID); err != nil {
		s.logf("ownership: owner cleared state %s: %v", nextSID, err)
	}
	if err := s.st.SetOpener(nextSID, c.ID()); err != nil {
		s.logf("server: opener of %s: %v", nextSID, err)
	}
	s.cleared(oldSID, nextSID)
	if s.st != nil {
		_ = s.st.ClearFarSnapshot(oldSID)
	}
	s.farLeft(ctx, oldSID)
	if s.own != nil && len(oldChs) > 0 {
		if err := s.own.OnJoined(ctx, nextSID, oldChs[0]); err != nil {
			s.logf("ownership: owner cleared sync %s -> %s: %v", oldSID, nextSID, err)
		}
	}
}

func (s *Server) clearFarSession(ctx context.Context, c caller, from, ch, to, via string) (api.SendReply, error) {
	app := s.far.Far(to)
	rm := s.far.Remote(app)
	if !rm.Online() {
		return api.SendReply{}, s.nodeDown(app)
	}
	raw, err := json.Marshal(ownership.ClearSessionReq{Session: to, From: from})
	if err != nil {
		return api.SendReply{}, err
	}
	replyRaw, err := rm.ClearSession(ctx, raw)
	if err != nil {
		return api.SendReply{}, err
	}
	var resp ownership.ClearSessionResp
	if err := json.Unmarshal(replyRaw, &resp); err != nil {
		return api.SendReply{}, err
	}
	if resp.Status != 0 && resp.Status != http.StatusOK {
		switch resp.Status {
		case http.StatusForbidden:
			return api.SendReply{}, fault.New(fault.Forbidden, resp.Error)
		case http.StatusConflict:
			return api.SendReply{}, fault.New(fault.Conflict, resp.Error)
		default:
			return api.SendReply{}, fmt.Errorf("clear session failed (%d): %s", resp.Status, resp.Error)
		}
	}
	nid := resp.Session
	if nid != "" && nid != to {
		s.onOwnerCleared(ctx, c, to, nid)
		if err := s.st.SetOpener(nid, c.ID()); err != nil {
			s.logf("server: opener of %s: %v", nid, err)
		}
		s.noteInput(nid, "", s.originFor(c, via))
	}
	return api.SendReply{Session: ch, To: to, Command: true}, nil
}

// onOwnerArchived runs on channel node A when running node R archives sid globally.
// Moves sid out of every local channel into archived: (announcing only in unarchived
// channels) and marks its far record archived while preserving state for archivedOf.
func (s *Server) onOwnerArchived(ctx context.Context, sid string, force bool, who *caller) {
	if sid == "" || s.far == nil || s.far.Far(sid) == "" {
		return
	}
	defer s.ownArchMu.lock(sid)()
	if s.own != nil {
		// Clean up each archiving revision at most once so a late duplicate push
		// cannot unseat an agent that has already been brought back (#4173).
		if snap, ok := s.own.FarSnapshot(sid); ok {
			done, _ := s.ownArchRev.Load(sid)
			if !force && (!snap.View.Archived || done == snap.Rev) {
				return
			}
			s.ownArchRev.Store(sid, snap.Rev)
		}
	}
	ctx = context.WithoutCancel(ctx)
	if st, _ := s.far.FarLast(sid); st != nil {
		if err := s.st.Hide(string(st.Agent), sid, 0, 0); err != nil {
			s.logf("ownership: owner archived hide %s: %v", sid, err)
		}
	}
	vis, _ := s.st.Visibility()
	actor := caller{Identity: gate.HostIdentity}
	if who != nil {
		actor = *who
		s.archBy.Delete(sid)
	} else if av, ok := s.archBy.LoadAndDelete(sid); ok {
		actor = av.(caller)
	}
	chs := s.ch.Of(sid)
	var touched []string
	leaveAll := func() {
		for _, ch := range chs {
			announce := !channelArchived(vis, ch)
			if err := s.leaveAgent(actor, ch, sid, true, announce); err != nil {
				s.logf("ownership: owner archived leave %s from %s: %v", sid, ch, err)
			}
			touched = append(touched, ch)
		}
	}
	if s.own != nil {
		s.own.LeavingAll(sid, leaveAll)
	} else {
		leaveAll()
	}
	if len(chs) > 0 || force {
		s.farLeft(ctx, sid)
		s.membersChanged(touched...)
	}
}

func (s *Server) holderNonGuest(c caller) bool {
	if !c.byAgent() {
		return s.nonGuest(c)
	}
	return s.may(c, store.Host, access.NeedBash) == nil
}

// closeLegacyFarBeforeArchive asks a legacy running node (or one whose link was deleted)
// to stop id before archiving locally. Offline, deleted-link, absent, and unanswered calls
// return nil so agents left in a channel can still be removed.
func (s *Server) closeLegacyFarBeforeArchive(ctx context.Context, app, id string) error {
	rm := s.far.Remote(app)
	if !rm.Online() {
		return nil
	}
	if err := rm.Close(ctx, id); err != nil && !errors.Is(err, session.ErrNotFound) && !errors.Is(err, sessions.ErrOffline) && !errors.Is(err, sessions.ErrUnanswered) {
		return err
	}
	return nil
}

func (s *Server) archiveRemoteFromHome(ctx context.Context, c caller, ch, id string, expectedRev int64) (retErr error) {
	app := s.far.Far(id)
	if !s.peerOwnership(app) {
		// Old running node: stop on the peer first when reachable so explicit refusals
		// leave local channels and archive state unchanged.
		sp := s.spawnedOf(id)
		if sp == nil || s.legacyFarHome(id) != ch {
			return fault.New(fault.Forbidden, "not the agent's home channel")
		}
		if s.hasOtherUnarchivedLocal(id, ch) && (!s.nonGuestAt(c, ch) || c.byAgent()) {
			return fault.New(fault.Forbidden, "agent is still active in another channel")
		}
		if err := s.closeLegacyFarBeforeArchive(ctx, app, id); err != nil {
			return err
		}
		_, err := s.removeAgents(ctx, c, []string{id}, ch, true)
		return err
	}
	rm := s.far.Remote(app)
	if !rm.Online() {
		return fault.New(fault.NodeOffline.At(http.StatusServiceUnavailable), "running node is offline; use remove only to leave this channel")
	}
	req := ownership.ArchiveFromHomeReq{
		Session:        id,
		Channel:        ch,
		ExpectedRev:    expectedRev,
		AllowShared:    s.nonGuestAt(c, ch) && !c.byAgent(),
		HolderNonGuest: s.holderNonGuest(c),
	}
	if c.byAgent() {
		req.ByAgent = s.agentID(c.session)
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}
	// Record caller before sending so an OwnerArchived push arriving ahead of the reply
	// attributes the leave announcements on this node to c (#3964).
	s.archBy.Store(id, c)
	defer func() {
		if retErr != nil {
			s.archBy.Delete(id)
		}
	}()
	replyRaw, err := rm.ArchiveFromHome(ctx, raw)
	if err != nil {
		return err
	}
	var resp ownership.ArchiveFromHomeResp
	if err := json.Unmarshal(replyRaw, &resp); err != nil {
		return fmt.Errorf("ownership: decode ArchiveFromHomeResp: %w", err)
	}
	switch resp.Status {
	case http.StatusConflict:
		return fault.New(fault.Conflict, resp.Error)
	case http.StatusForbidden:
		return fault.New(fault.Forbidden, resp.Error)
	case http.StatusBadRequest:
		return fault.New(fault.BadRequest, resp.Error)
	case 0, http.StatusOK:
		s.onOwnerArchived(ctx, id, true, &c)
		return nil
	default:
		return fmt.Errorf("ownership: ArchiveFromHome failed (%d): %s", resp.Status, resp.Error)
	}
}

func (s *Server) ownershipViewWith(snap *ownership.Snapshot, vis store.Visibility, c caller, ch, sid string) *api.Ownership {
	if s.own == nil || sid == "" {
		return nil
	}
	fullCh := s.ownFullChannel(ch)
	var (
		forChannel   bool
		home         string
		createdBy    string
		allSeats     []ownership.Seat
		remoteHidden int
		hasOtherAct  bool
		rev          int64
	)
	if s.far != nil && s.far.Far(sid) != "" {
		app := s.far.Far(sid)
		if s.peerOwnership(app) {
			var fs ownership.FarSnapshot
			var ok bool
			if snap != nil {
				fs, ok = snap.FarSnapshot(sid)
			} else {
				fs, ok = s.own.FarSnapshot(sid)
			}
			if !ok {
				return nil
			}
			forChannel = fs.View.ForChannel
			home = fs.View.Home
			allSeats = fs.View.RunsIn
			remoteHidden = fs.View.OtherChannelsCount
			hasOtherAct = fs.View.HasOtherActive
			rev = fs.Rev
		} else {
			// Old running node: compute from A-local seats/spawned.
			sp := s.spawnedOf(sid)
			forChannel = sp != nil
			if sp != nil {
				if vis == nil && s.st != nil {
					vis, _ = s.st.Visibility()
				}
				if lh := s.legacyFarHomeWith(vis, sp, sid); lh != "" {
					home = s.ownFullChannel(lh)
				}
				createdBy = sp.By
			}
			if snap != nil {
				allSeats = snap.LocalSeats(sid)
			} else {
				allSeats, _ = (ownershipHost{s: s}).LocalChannels(sid)
			}
		}
	} else {
		var v ownership.View
		var ok bool
		if snap != nil {
			v, ok = snap.Inspect(sid)
		} else {
			v, ok = s.own.Inspect(sid)
		}
		if !ok {
			return nil
		}
		forChannel = v.ForChannel
		home = v.Home
		createdBy = v.CreatedBy
		allSeats = v.RunsIn
		rev = v.Rev
	}

	out := &api.Ownership{
		ForChannel: forChannel,
		CreatedBy:  createdBy,
		Rev:        rev,
	}
	otherHidden := remoteHidden
	homeVisible := false
	hasOtherActive := hasOtherAct
	for _, seat := range allSeats {
		node, bare, ok := ownership.SplitChannel(seat.Channel)
		if seat.Channel != fullCh && !seat.Archived {
			hasOtherActive = true
		}
		if ok && node == s.self {
			if s.seenBy(c, api.Session{ID: bare, Channel: true}) {
				name := ""
				if s.ch != nil {
					if info, ok := s.ch.Channel(bare); ok {
						name = info.Name
					}
				}
				out.RunsIn = append(out.RunsIn, api.OwnershipSeat{
					Channel:  seat.Channel,
					Name:     name,
					Archived: seat.Archived,
				})
				if seat.Channel == home {
					homeVisible = true
				}
			} else if seat.Channel != fullCh {
				otherHidden++
			}
		} else if seat.Channel != fullCh {
			if ok && !ownership.IsWildcardChannel(seat.Channel) && seat.Name != "" && s.readsShared(c, node) == nil && s.remoteVisible(c, node, seat.Channel) {
				out.RunsIn = append(out.RunsIn, api.OwnershipSeat{
					Channel:  seat.Channel,
					Name:     seat.Name,
					Archived: seat.Archived,
				})
				if seat.Channel == home {
					homeVisible = true
				}
			} else {
				otherHidden++
			}
		}
	}
	if home != "" {
		if homeVisible || home == fullCh {
			out.Home = home
		} else {
			out.HomeHidden = true
		}
	}
	out.OtherChannelsCount = otherHidden
	if forChannel && home == fullCh && !ownership.IsWildcardChannel(home) {
		out.MustArchive = !hasOtherActive
		if c.byAgent() {
			out.CanArchive = createdBy != "" && createdBy == s.agentID(c.session) && (!hasOtherActive || s.holderNonGuest(c))
		} else if s.nonGuestAt(c, ch) {
			out.CanArchive = true
		} else if !hasOtherActive {
			out.CanArchive = true
		}
	}
	return out
}

// peerHolders returns (peers, forChannel) for sid via ownership.
func (s *Server) peerHolders(sid string) ([]string, bool) {
	if s.own == nil {
		return nil, false
	}
	v, ok := s.own.Inspect(sid)
	if !ok {
		return nil, false
	}
	return s.own.SeatPeers(sid), v.ForChannel
}

// peerDrives reports whether peer currently holds an active seat for sid (via ownership).
func (s *Server) peerDrives(peer, sid string) bool {
	return s.own != nil && s.own.PeerHoldsSeat(sid, peer)
}

// peerHoldValue returns (forChannel, ok) for peer's seat on sid via ownership.
func (s *Server) peerHoldValue(peer, sid string) (bool, bool) {
	if s.own == nil || !s.own.PeerHoldsSeat(sid, peer) {
		return false, false
	}
	v, ok := s.own.Inspect(sid)
	return ok && v.ForChannel, true
}

// createdBySession resolves sid's parent agent session ID via ownership (for local
// sessions) or the channel node's spawned record (for far sessions).
func (s *Server) createdBySession(sid string) string {
	if s.far != nil && s.far.Far(sid) != "" {
		if sp := s.spawnedOf(sid); sp != nil {
			return sp.By
		}
		return ""
	}
	if s.own == nil {
		return ""
	}
	cb := s.own.CreatedByOf(sid)
	if cb == "" {
		return ""
	}
	if parent, ok := s.sessionOf(cb); ok {
		return parent
	}
	return ""
}

// onlyFolderGone reports whether st looks archived solely because its working folder is
// missing rather than because it was manually archived.
func (s *Server) onlyFolderGone(st *api.SessionState) bool {
	if !st.Gone || s.st == nil {
		return false
	}
	vis, err := s.st.Visibility()
	return err == nil && vis.Shown(string(st.Session.Agent), st.Session.ID)
}
