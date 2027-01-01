package ownership

import "slices"

// HeldPeer describes one legacy held:<session>/<peer> entry and whether the
// session was started for that peer (ForPeer=true, "peer") or is this node's
// own session joined to that peer's channel (ForPeer=false, "own").
type HeldPeer struct {
	Peer    string
	ForPeer bool
}

// LegacyFacts holds read-only information from the three legacy ownership keys
// (spawned:, held:, drove:). Channel archived: lists are NOT legacy compat:
// they belong to channels long-term because they keep nicks and wake rules for bring-back.
// No function in this file writes legacy keys back (no dual-write).
type LegacyFacts struct {
	HasSpawned     bool
	SpawnedChannel string
	SpawnedBy      string
	Held           []HeldPeer
	DrovePeers     []string
}

// HasPeerHoldForPeer reports whether any held: entry has ForPeer == true.
func HasPeerHoldForPeer(held []HeldPeer) bool {
	for _, h := range held {
		if h.ForPeer {
			return true
		}
	}
	return false
}

// HeldPeerNames returns sorted unique peer IDs from held.
func HeldPeerNames(held []HeldPeer) []string {
	out := make([]string, 0, len(held))
	for _, h := range held {
		if h.Peer != "" && !slices.Contains(out, h.Peer) {
			out = append(out, h.Peer)
		}
	}
	slices.Sort(out)
	return out
}

// ShouldSkipSync returns true when talking to an older peer that has not
// announced the "ownership" capability flag.
func ShouldSkipSync(peerSupports bool) bool {
	return !peerSupports
}
