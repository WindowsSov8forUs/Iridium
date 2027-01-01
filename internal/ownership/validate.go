package ownership

import (
	"fmt"
	"strings"
)

// PeerAccess classifies what a peer may report for session.
//   - PeerDenied: peer has no relationship with session
//   - PeerRecoverableOnly: peer only holds a legacy drove: record (archived before
//     upgrade), so it may update remote_recoverable_in for its own channels ONLY
//     and must NOT add active seats or modify home/forChannel (#3468 item 2).
//   - PeerFull: peer actively holds session or is already tracked in rec.
type PeerAccess int

const (
	PeerDenied PeerAccess = iota
	PeerRecoverableOnly
	PeerFull
)

// ClassifyPeerSession checks peer's authorization to report ownership state for
// session. This is a permanent security invariant (NOT legacy compat).
func ClassifyPeerSession(peer, session string, rec Record, hasRec, peerHolds, peerDrove bool) PeerAccess {
	if peer == "" || session == "" {
		return PeerDenied
	}
	if peerHolds || (hasRec && RecordHasPeer(rec, peer)) {
		return PeerFull
	}
	if peerDrove {
		return PeerRecoverableOnly
	}
	return PeerDenied
}

// ValidatePeerChannels ensures every reported channel belongs strictly to peer
// (no wildcard, no empty ID, no third-party node ID).
// This is a permanent security invariant (NOT legacy compat).
func ValidatePeerChannels(peer string, seats []Seat, recoverable []string) error {
	for _, s := range seats {
		node, ch, ok := SplitChannel(s.Channel)
		if !ok || ch == "*" || node != peer {
			return fmt.Errorf("ownership: channel %q does not belong to peer %q", s.Channel, peer)
		}
	}
	for _, r := range recoverable {
		node, ch, ok := SplitChannel(r)
		if !ok || ch == "*" || node != peer {
			return fmt.Errorf("ownership: recoverable channel %q does not belong to peer %q", r, peer)
		}
	}
	return nil
}

// ValidatePeerCreatedChannel reports whether a peer-supplied original creation
// channel belongs strictly to peer (empty is allowed).
func ValidatePeerCreatedChannel(peer, ch string) bool {
	if ch == "" {
		return true
	}
	node, id, ok := SplitChannel(ch)
	return ok && node == peer && id != "*"
}

// ValidatePeerCreatedBy reports whether a peer-supplied createdBy string may
// fill an empty Record.CreatedBy: must be empty, or "<peer|self>/agent:<sid>".
// This is a permanent security invariant (NOT legacy compat).
func ValidatePeerCreatedBy(peer, self, createdBy string) bool {
	if createdBy == "" {
		return true
	}
	node, rest, ok := SplitChannel(createdBy)
	if !ok || (node != peer && node != self) {
		return false
	}
	sid, isAgent := strings.CutPrefix(rest, "agent:")
	return isAgent && sid != "" && !strings.ContainsAny(sid, "/: ")
}
