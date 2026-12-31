// Package ownership owns all agent ownership and archive decision rules,
// per-session coordination, cross-node ownership sync payloads, and
// legacy compatibility helpers. It must never depend on server, relay,
// channel, session, sessions, satori, or database/sql, and never inspects
// human users or permissions.
package ownership

import (
	"cmp"
	"slices"
	"strings"
)

// Seat is one channel membership tracked for an agent session.
// Channel uses "<nodeID>/<channelID>" (or "<nodeID>/*" for an unexpanded
// legacy/mixed-version peer placeholder).
type Seat struct {
	Channel  string `json:"channel"`
	Name     string `json:"name,omitempty"`
	Archived bool   `json:"archived"`
	JoinedAt int64  `json:"joinedAt"`
}

// Record is the persistent running-node row in session_ownership.
// Local channels live in channel_members/shown and are merged on read.
type Record struct {
	Session             string   `json:"session"`
	ForChannel          bool     `json:"forChannel"`
	Home                string   `json:"home"`
	CreatedBy           string   `json:"createdBy,omitempty"`
	RemoteRunsIn        []Seat   `json:"remoteRunsIn"`
	RemoteRecoverableIn []string `json:"remoteRecoverableIn"`
	Rev                 int64    `json:"rev"`
}

// View is the unredacted ownership view of a session on its running node.
// Permission checks and per-viewer redaction belong in server/may.go.
type View struct {
	Session       string   `json:"session"`
	Node          string   `json:"node"`
	ForChannel    bool     `json:"forChannel"`
	Home          string   `json:"home"`
	CreatedBy     string   `json:"createdBy,omitempty"`
	RunsIn        []Seat   `json:"runsIn"`
	RecoverableIn []string `json:"recoverableIn"`
	Archived      bool     `json:"archived"`
	Rev           int64    `json:"rev"`
}

// PeerView is the redacted ownership view sent from running node R to peer.
// Channels belonging to other nodes or unshared local channels are omitted
// completely (never exposing their IDs or names); only counts and HasOtherActive
// are exposed.
type PeerView struct {
	Session            string   `json:"session"`
	Node               string   `json:"node"`
	ForChannel         bool     `json:"forChannel"`
	Home               string   `json:"home"`
	HomeHidden         bool     `json:"homeHidden,omitempty"`
	HasOtherActive     bool     `json:"hasOtherActive"`
	OtherChannelsCount int      `json:"otherChannelsCount"`
	RunsIn             []Seat   `json:"runsIn,omitempty"`
	RecoverableIn      []string `json:"recoverableIn,omitempty"`
	Archived           bool     `json:"archived"`
	Rev                int64    `json:"rev"`
}

// FarSnapshot is cached on a channel node (under far-ownership:<sid>)
// separately from throttled far-state:<sid> so rev baselines never drop.
type FarSnapshot struct {
	Epoch int64    `json:"epoch,omitempty"`
	Rev   int64    `json:"rev"`
	View  PeerView `json:"view"`
}

// SplitChannel splits "<nodeID>/<channelID>" into node and channel.
func SplitChannel(full string) (node, ch string, ok bool) {
	node, ch, ok = strings.Cut(full, "/")
	if !ok || node == "" || ch == "" || strings.Contains(ch, "/") {
		return "", "", false
	}
	return node, ch, true
}

// FullChannel joins node and channel as "<node>/<channel>".
func FullChannel(node, ch string) string {
	if node == "" || ch == "" {
		return ""
	}
	return node + "/" + ch
}

// IsWildcardChannel reports whether full is an unexpanded "<node>/*" placeholder.
func IsWildcardChannel(full string) bool {
	_, ch, ok := SplitChannel(full)
	return ok && ch == "*"
}

// NormalizeAgentID formats id as "<node>/agent:<sid>" if not already qualified.
func NormalizeAgentID(node, id string) string {
	if id == "" {
		return ""
	}
	if _, _, ok := SplitChannel(id); ok {
		return id
	}
	if strings.HasPrefix(id, "agent:") {
		return node + "/" + id
	}
	return node + "/agent:" + id
}

// NormalizeSeats deduplicates seats by channel (keeping the earliest JoinedAt
// and latest Archived bit) and sorts by (JoinedAt, Channel).
func NormalizeSeats(seats []Seat) []Seat {
	if len(seats) == 0 {
		return []Seat{}
	}
	byCh := make(map[string]Seat, len(seats))
	for _, s := range seats {
		if s.Channel == "" {
			continue
		}
		if prev, ok := byCh[s.Channel]; ok {
			if prev.JoinedAt > 0 && (s.JoinedAt == 0 || prev.JoinedAt < s.JoinedAt) {
				s.JoinedAt = prev.JoinedAt
			}
		}
		byCh[s.Channel] = s
	}
	out := make([]Seat, 0, len(byCh))
	for _, s := range byCh {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b Seat) int {
		if c := cmp.Compare(a.JoinedAt, b.JoinedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.Channel, b.Channel)
	})
	return out
}

// NormalizeStrings deduplicates, drops empty entries, and sorts list.
func NormalizeStrings(list []string) []string {
	if len(list) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(list))
	out := make([]string, 0, len(list))
	for _, v := range list {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	slices.Sort(out)
	return out
}

// seatsNamesChanged reports whether two seat lists differ in any channel Name.
func seatsNamesChanged(a, b []Seat) bool {
	na, nb := NormalizeSeats(a), NormalizeSeats(b)
	if len(na) != len(nb) {
		return true
	}
	for i := range na {
		if na[i].Channel != nb[i].Channel || na[i].Name != nb[i].Name {
			return true
		}
	}
	return false
}

// EqualRecords compares ownership facts ignoring Rev and channel Names.
func EqualRecords(a, b Record) bool {
	if a.Session != b.Session || a.ForChannel != b.ForChannel || a.Home != b.Home || a.CreatedBy != b.CreatedBy {
		return false
	}
	return slices.EqualFunc(NormalizeSeats(a.RemoteRunsIn), NormalizeSeats(b.RemoteRunsIn), func(x, y Seat) bool {
		return x.Channel == y.Channel && x.Archived == y.Archived && x.JoinedAt == y.JoinedAt
	}) && slices.Equal(NormalizeStrings(a.RemoteRecoverableIn), NormalizeStrings(b.RemoteRecoverableIn))
}

// MergePeerSeats replaces peer's seats in existing with incoming (all assumed
// validated to belong to peer). Existing JoinedAt values are preserved for
// matching channels; incoming JoinedAt (>0) is adopted ONLY when expanding a
// legacy "<peer>/*" placeholder (first reconcile), otherwise R's clock now.
func MergePeerSeats(peer string, existing, incoming []Seat, now int64) []Seat {
	kept := make([]Seat, 0, len(existing)+len(incoming))
	prevByCh := make(map[string]int64)
	hadWildcard := false
	for _, s := range existing {
		node, ch, ok := SplitChannel(s.Channel)
		if !ok {
			continue
		}
		if node == peer {
			if ch == "*" {
				hadWildcard = true
			} else if s.JoinedAt > 0 {
				prevByCh[s.Channel] = s.JoinedAt
			}
			continue
		}
		kept = append(kept, s)
	}
	for _, s := range incoming {
		node, _, ok := SplitChannel(s.Channel)
		if !ok || node != peer {
			continue
		}
		joined := prevByCh[s.Channel]
		if joined == 0 {
			if hadWildcard && s.JoinedAt > 0 {
				joined = s.JoinedAt
			} else {
				joined = now
			}
		}
		kept = append(kept, Seat{
			Channel:  s.Channel,
			Name:     s.Name,
			Archived: s.Archived,
			JoinedAt: joined,
		})
	}
	return NormalizeSeats(kept)
}

// MergePeerRecoverable replaces peer's entries in existing with incoming (all
// validated to belong to peer).
func MergePeerRecoverable(peer string, existing, incoming []string) []string {
	out := make([]string, 0, len(existing)+len(incoming))
	for _, ch := range existing {
		if node, _, ok := SplitChannel(ch); ok && node != peer {
			out = append(out, ch)
		}
	}
	for _, ch := range incoming {
		if node, _, ok := SplitChannel(ch); ok && node == peer {
			out = append(out, ch)
		}
	}
	return NormalizeStrings(out)
}

// CombineSeats merges local and remote seats sorted by (JoinedAt, Channel).
func CombineSeats(local, remote []Seat) []Seat {
	all := make([]Seat, 0, len(local)+len(remote))
	all = append(all, local...)
	all = append(all, remote...)
	return NormalizeSeats(all)
}

// HasUnarchivedSeat reports whether seats contains any unarchived seat other than excludeCh.
func HasUnarchivedSeat(seats []Seat, excludeCh string) bool {
	for _, s := range seats {
		if s.Channel != excludeCh && !s.Archived {
			return true
		}
	}
	return false
}

// NeedsArchive reports whether rec owes a pending archive (decisions.md #3670):
// channel-owned, not yet archived, home still non-empty, and zero unarchived seats remain.
func NeedsArchive(rec Record, local []Seat, archived bool) bool {
	return rec.ForChannel && !archived && rec.Home != "" && !HasUnarchivedSeat(CombineSeats(local, rec.RemoteRunsIn), "")
}

// PickHome chooses the authoritative home channel under decisions.md rules 1-6:
//   - standalone sessions (!forChannel) and archived sessions have no home;
//   - if preferred is still seated and unarchived, keep it;
//   - otherwise transfer to the earliest unarchived seat by (JoinedAt, Channel);
//   - if none exist, return ("", true) (orphan / missed-archive candidate).
func PickHome(forChannel, archived bool, preferred string, allSeats []Seat) (home string, orphan bool) {
	if !forChannel || archived {
		return "", false
	}
	norm := NormalizeSeats(allSeats)
	if preferred != "" {
		for _, s := range norm {
			if s.Channel == preferred && !s.Archived {
				return preferred, false
			}
		}
	}
	for _, s := range norm {
		if !s.Archived {
			return s.Channel, false
		}
	}
	return "", true
}

// ComputeInput feeds the single authoritative ComputeRecord rule function.
type ComputeInput struct {
	Node        string
	Session     string
	Prev        Record
	HasPrev     bool
	LocalSeats  []Seat
	RemoteSeats []Seat
	RemoteRecov []string
	Archived    bool
	Legacy      LegacyFacts
	CreatedBy   string
	Preferred   string // e.g., peer-reported original creation channel
}

// ComputeRecord is the single function computing a session's ownership record
// for all local events, peer sync updates, startup reconciliation, and backfill.
// held: entries with ForPeer == false (HeldOwn) NEVER mark a standalone session
// as forChannel or assign it a home (decisions.md / design.md 5.1 / #3451).
func ComputeRecord(in ComputeInput) Record {
	local := NormalizeSeats(in.LocalSeats)
	remote := NormalizeSeats(in.RemoteSeats)
	recov := NormalizeStrings(in.RemoteRecov)
	forChannel := (in.HasPrev && in.Prev.ForChannel) ||
		in.Legacy.HasSpawned ||
		HasPeerHoldForPeer(in.Legacy.Held) ||
		len(in.Legacy.DrovePeers) > 0

	createdBy := ""
	if in.HasPrev {
		createdBy = in.Prev.CreatedBy
	}
	if createdBy == "" {
		if in.CreatedBy != "" {
			createdBy = in.CreatedBy
		} else if in.Legacy.SpawnedBy != "" {
			createdBy = NormalizeAgentID(in.Node, in.Legacy.SpawnedBy)
		}
	}

	// While waiting for a peer's first SyncOwnership to confirm the original
	// creation channel of a peer-created agent, keep its provisional "<peer>/*"
	// home instead of locking prematurely onto a local channel (#3468 item 3).
	home := ""
	if forChannel && !in.Archived {
		awaitingPeer := ""
		if in.HasPrev && IsWildcardChannel(in.Prev.Home) {
			if pNode, _, ok := SplitChannel(in.Prev.Home); ok {
				for _, s := range remote {
					if s.Channel == in.Prev.Home && !s.Archived {
						awaitingPeer = pNode
						break
					}
				}
			}
		}
		if awaitingPeer == "" && !in.Legacy.HasSpawned && (!in.HasPrev || in.Prev.Home == "") {
			for _, h := range in.Legacy.Held {
				if !h.ForPeer {
					continue
				}
				wild := FullChannel(h.Peer, "*")
				for _, s := range remote {
					if s.Channel == wild && !s.Archived {
						awaitingPeer = h.Peer
						break
					}
				}
				if awaitingPeer != "" {
					break
				}
			}
		}
		if awaitingPeer != "" {
			home = FullChannel(awaitingPeer, "*")
		} else {
			preferred := ""
			if in.HasPrev && in.Prev.Home != "" && !IsWildcardChannel(in.Prev.Home) {
				preferred = in.Prev.Home
			}
			if preferred == "" && in.Preferred != "" {
				preferred = in.Preferred
			}
			if preferred == "" && in.Legacy.SpawnedChannel != "" {
				preferred = FullChannel(in.Node, in.Legacy.SpawnedChannel)
			}
			// If another peer placeholder is still unexpanded after the first peer
			// reported no CreatedChannel, keep waiting for that peer before falling
			// back to earliest joinedAt.
			if preferred == "" && !in.Legacy.HasSpawned {
				for _, s := range remote {
					if IsWildcardChannel(s.Channel) {
						if pNode, _, ok := SplitChannel(s.Channel); ok {
							for _, h := range in.Legacy.Held {
								if h.ForPeer && h.Peer == pNode {
									home = s.Channel
									break
								}
							}
						}
					}
					if home != "" {
						break
					}
				}
			}
			if home == "" {
				allSeats := CombineSeats(local, remote)
				home, _ = PickHome(forChannel, in.Archived, preferred, allSeats)
				// Owed archive (#3670): when zero unarchived seats remain but the session is
				// still seated in archived channel(s), keep a non-empty home until archiving
				// succeeds so restarts, reconnects, and turn-ends retry without extra fields.
				// Seatless sessions (upgrade backfill 5.1#4) and sessions already cleared of
				// home (e.g. restored from Agent Management) stay empty and are not archived.
				// Also preserve Prev.Home when all seats dropped to zero (e.g. offline remove
				// or peer Close) so NeedsArchive still catches the owed archive (#3753).
				if home == "" && len(allSeats) == 0 && in.HasPrev && in.Prev.Home != "" {
					home = in.Prev.Home
				} else if home == "" && len(allSeats) > 0 && (!in.HasPrev || in.Prev.Home != "") {
					for _, candidate := range []string{in.Prev.Home, preferred} {
						if candidate == "" || IsWildcardChannel(candidate) {
							continue
						}
						for _, s := range allSeats {
							if s.Channel == candidate {
								home = candidate
								break
							}
						}
						if home != "" {
							break
						}
					}
					if home == "" {
						for _, s := range allSeats {
							if !IsWildcardChannel(s.Channel) {
								home = s.Channel
								break
							}
						}
					}
					if home == "" {
						home = allSeats[0].Channel
					}
				}
			}
		}
	}
	rev := int64(0)
	if in.HasPrev {
		rev = in.Prev.Rev
	}
	return Record{
		Session:             in.Session,
		ForChannel:          forChannel,
		Home:                home,
		CreatedBy:           createdBy,
		RemoteRunsIn:        remote,
		RemoteRecoverableIn: recov,
		Rev:                 rev,
	}
}

// BuildPeerView constructs the redacted view sent from running node self to peer.
// isShared reports whether a bare local channel ID on self is shared with peer.
// Unshared local channels and third-party node channels are strictly excluded
// from Home, RunsIn, and RecoverableIn.
func BuildPeerView(self string, rec Record, localSeats []Seat, archived bool, peer string, isShared func(chID string) bool) PeerView {
	visible := func(full string) bool {
		node, chID, ok := SplitChannel(full)
		if !ok {
			return false
		}
		if node == peer {
			return true
		}
		return node == self && chID != "*" && isShared != nil && isShared(chID)
	}
	pv := PeerView{
		Session:    rec.Session,
		Node:       self,
		ForChannel: rec.ForChannel,
		Archived:   archived,
		Rev:        rec.Rev,
	}
	if rec.Home != "" {
		if visible(rec.Home) {
			pv.Home = rec.Home
		} else {
			pv.HomeHidden = true
		}
	}
	all := CombineSeats(localSeats, rec.RemoteRunsIn)
	for _, s := range all {
		node, _, ok := SplitChannel(s.Channel)
		if !ok {
			continue
		}
		if !s.Archived && node != peer {
			pv.HasOtherActive = true
		}
		if visible(s.Channel) {
			pv.RunsIn = append(pv.RunsIn, s)
		} else {
			pv.OtherChannelsCount++
		}
	}
	for _, ch := range NormalizeStrings(rec.RemoteRecoverableIn) {
		if visible(ch) {
			pv.RecoverableIn = append(pv.RecoverableIn, ch)
		}
	}
	return pv
}

// RecordHasPeer reports whether rec references peer in home, remote seats, or
// recoverable channels.
func RecordHasPeer(rec Record, peer string) bool {
	if node, _, ok := SplitChannel(rec.Home); ok && node == peer {
		return true
	}
	for _, s := range rec.RemoteRunsIn {
		if node, _, ok := SplitChannel(s.Channel); ok && node == peer {
			return true
		}
	}
	for _, ch := range rec.RemoteRecoverableIn {
		if node, _, ok := SplitChannel(ch); ok && node == peer {
			return true
		}
	}
	return false
}

// LocalSessionInfo describes a local session known on disk or in shown.
type LocalSessionInfo struct {
	Session  string
	Archived bool
}

// BackfillInput holds the read-only snapshot used to compute initial ownership
// records and the two-category missed-archive report without mutating anything.
type BackfillInput struct {
	Node       string
	Now        int64
	Sessions   []LocalSessionInfo
	LocalSeats map[string][]Seat
	Legacy     map[string]LegacyFacts
}

// OrphanCandidate is one agent that would be archived under the home rules.
type OrphanCandidate struct {
	Session        string   `json:"session"`
	Reason         string   `json:"reason"`
	SpawnedChannel string   `json:"spawnedChannel,omitempty"`
	LocalChannels  []Seat   `json:"localChannels,omitempty"`
	HeldPeers      []string `json:"heldPeers,omitempty"`
	DrovePeers     []string `json:"drovePeers,omitempty"`
}

// BackfillOutput holds computed initial records plus the two missed-archive lists.
type BackfillOutput struct {
	Records        []Record          `json:"records"`
	Confirmed      []OrphanCandidate `json:"confirmed"`
	NeedsReconcile []OrphanCandidate `json:"needsReconcile"`
}

// ComputeBackfill computes initial session_ownership rows via ComputeRecord and
// splits unarchived channel-owned orphan candidates into:
//   - Confirmed: zero unarchived local seats AND zero active held: peers
//   - NeedsReconcile: zero unarchived local seats, BUT held by >=1 peer whose
//     channel archive state cannot be known from this node's DB alone.
//
// Standalone sessions held as "own" stay forChannel=false and are never orphans.
func ComputeBackfill(in BackfillInput) BackfillOutput {
	archivedBy := make(map[string]bool, len(in.Sessions))
	allIDs := make(map[string]bool, len(in.Sessions)+len(in.LocalSeats)+len(in.Legacy))
	for _, s := range in.Sessions {
		if s.Session == "" {
			continue
		}
		allIDs[s.Session] = true
		archivedBy[s.Session] = s.Archived
	}
	for sid := range in.LocalSeats {
		if sid != "" {
			allIDs[sid] = true
		}
	}
	for sid := range in.Legacy {
		if sid != "" {
			allIDs[sid] = true
		}
	}
	ids := make([]string, 0, len(allIDs))
	for sid := range allIDs {
		ids = append(ids, sid)
	}
	slices.Sort(ids)

	var out BackfillOutput
	for _, sid := range ids {
		leg := in.Legacy[sid]
		local := NormalizeSeats(in.LocalSeats[sid])
		heldNames := HeldPeerNames(leg.Held)
		drove := NormalizeStrings(leg.DrovePeers)
		archived := archivedBy[sid]

		var remote []Seat
		for _, peer := range heldNames {
			remote = append(remote, Seat{
				Channel:  FullChannel(peer, "*"),
				Archived: false,
				JoinedAt: in.Now,
			})
		}
		rec := ComputeRecord(ComputeInput{
			Node:        in.Node,
			Session:     sid,
			LocalSeats:  local,
			RemoteSeats: remote,
			Archived:    archived,
			Legacy:      leg,
		})
		rec.Rev = 1
		out.Records = append(out.Records, rec)

		if !rec.ForChannel || archived {
			continue
		}
		hasActiveLocal := false
		for _, s := range local {
			if !s.Archived {
				hasActiveLocal = true
				break
			}
		}
		if hasActiveLocal {
			continue
		}
		cand := OrphanCandidate{
			Session:        sid,
			SpawnedChannel: leg.SpawnedChannel,
			LocalChannels:  local,
			HeldPeers:      heldNames,
			DrovePeers:     drove,
		}
		if len(heldNames) > 0 {
			cand.Reason = "held_by_peer_unknown_channel_state"
			out.NeedsReconcile = append(out.NeedsReconcile, cand)
		} else {
			if leg.HasSpawned {
				cand.Reason = "no_unarchived_local_channel"
			} else {
				cand.Reason = "released_by_all_peers"
			}
			out.Confirmed = append(out.Confirmed, cand)
		}
	}
	return out
}
