package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/session"
)

const pendingPeerGrantsKey = "pending-peer-grants"

type pendingPeerGrant struct {
	Who   string        `json:"who"`
	By    string        `json:"by"`
	Grant api.PeerGrant `json:"grant"`
}

// cleanPeerGrants validates and normalizes cross-node pending grants carried on an invite.
func (s *Server) cleanPeerGrants(in []api.PeerGrant) ([]api.PeerGrant, error) {
	if len(in) == 0 {
		return nil, nil
	}
	byNode := make(map[string]api.PeerGrant, len(in))
	var order []string
	for _, raw := range in {
		node := strings.TrimSpace(raw.Node)
		if node == "" {
			return nil, fmt.Errorf("%w: peers[].node is required", session.ErrBadRequest)
		}
		if node == s.self {
			return nil, fmt.Errorf("%w: peers[].node must be a linked node, not host", session.ErrBadRequest)
		}
		if !s.asksNode(node) {
			return nil, fmt.Errorf("%w: peers[].node %q is not a linked node", session.ErrBadRequest, node)
		}
		var harness []string
		for _, h := range raw.Harness {
			h = strings.TrimSpace(h)
			if h == "" {
				continue
			}
			if h == api.AllHarness {
				harness = []string{api.AllHarness}
				break
			}
			if !api.Agent(h).Known() {
				return nil, fmt.Errorf("%w: no such Harness %q (GET internal/agents)", session.ErrBadRequest, h)
			}
			if !slices.Contains(harness, h) {
				harness = append(harness, h)
			}
		}
		var guilds []int64
		if !raw.All {
			for _, g := range raw.Guilds {
				if g > 0 && !slices.Contains(guilds, g) {
					guilds = append(guilds, g)
				}
			}
		}
		// Skip completely empty peer grants so clearing all options on a peer drops it cleanly.
		if !raw.Admin && !raw.All && len(guilds) == 0 && len(harness) == 0 {
			delete(byNode, node)
			continue
		}
		clean := api.PeerGrant{
			Node:    node,
			Admin:   raw.Admin,
			Bash:    raw.Admin,
			All:     raw.All,
			Guilds:  guilds,
			Harness: harness,
		}
		if _, seen := byNode[node]; !seen {
			order = append(order, node)
		}
		byNode[node] = clean
	}
	if len(byNode) == 0 {
		return nil, nil
	}
	out := make([]api.PeerGrant, 0, len(byNode))
	for _, node := range order {
		if g, ok := byNode[node]; ok {
			out = append(out, g)
		}
	}
	return out, nil
}

func (s *Server) loadPendingPeerGrantsLocked() []pendingPeerGrant {
	if s.st == nil {
		return nil
	}
	raw := s.st.Kept(pendingPeerGrantsKey)
	if raw == "" {
		return nil
	}
	var list []pendingPeerGrant
	if json.Unmarshal([]byte(raw), &list) != nil {
		return nil
	}
	return list
}

func (s *Server) savePendingPeerGrantsLocked(list []pendingPeerGrant) {
	if s.st == nil {
		return
	}
	if len(list) == 0 {
		_ = s.st.Keep(pendingPeerGrantsKey, "")
		return
	}
	b, err := json.Marshal(list)
	if err != nil {
		return
	}
	_ = s.st.Keep(pendingPeerGrantsKey, string(b))
}

// queuePeerGrants persists cross-node grants for a newly joined login and kicks off delivery.
func (s *Server) queuePeerGrants(who, by string, grants []api.PeerGrant) {
	if who == "" || len(grants) == 0 {
		return
	}
	s.peerGrantsMu.Lock()
	list := s.loadPendingPeerGrantsLocked()
	nodes := make([]string, 0, len(grants))
	for _, g := range grants {
		list = slices.DeleteFunc(list, func(it pendingPeerGrant) bool {
			return it.Who == who && it.Grant.Node == g.Node
		})
		list = append(list, pendingPeerGrant{Who: who, By: by, Grant: g})
		if !slices.Contains(nodes, g.Node) {
			nodes = append(nodes, g.Node)
		}
	}
	s.savePendingPeerGrantsLocked(list)
	s.peerGrantsMu.Unlock()
	for _, node := range nodes {
		go s.flushPeerGrantsFor(node)
	}
}

// flushPeerGrantsFor delivers any queued invite peer grants targeting peerApp.
// Permanently rejected grants (4xx) are dropped; transient/offline failures stay queued.
func (s *Server) flushPeerGrantsFor(peerApp string) {
	if s == nil || s.linkc == nil || peerApp == "" {
		return
	}
	s.peerGrantsMu.Lock()
	all := s.loadPendingPeerGrantsLocked()
	var due []pendingPeerGrant
	for _, it := range all {
		if it.Grant.Node == peerApp {
			due = append(due, it)
		}
	}
	s.peerGrantsMu.Unlock()
	if len(due) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	done := make(map[string]bool, len(due)) // who -> remove from queue
	delivered := false
	for _, it := range due {
		remove, ok := s.deliverPeerGrant(ctx, it)
		if remove {
			done[it.Who] = true
		}
		if ok {
			delivered = true
		}
	}
	if len(done) > 0 {
		s.peerGrantsMu.Lock()
		cur := s.loadPendingPeerGrantsLocked()
		cur = slices.DeleteFunc(cur, func(it pendingPeerGrant) bool {
			return it.Grant.Node == peerApp && done[it.Who]
		})
		s.savePendingPeerGrantsLocked(cur)
		s.peerGrantsMu.Unlock()
	}
	if delivered {
		s.invalidateRemoteViews(peerApp, nil)
		s.terminalsChanged()
	}
}

// deliverPeerGrant sends one queued grant to its peer node as the inviter.
// Returns (removeFromQueue, succeeded).
func (s *Server) deliverPeerGrant(ctx context.Context, it pendingPeerGrant) (remove bool, ok bool) {
	id, linked := s.linkc.Of(it.Grant.Node)
	if !linked {
		return false, false
	}
	inviter := caller{Identity: s.noOne()}
	if login := it.By; login != "" {
		inviter = caller{Identity: s.webWho(login, "")}
	} else if m := s.hostMasterLogin(); m != "" {
		inviter = caller{Identity: s.webWho(m, "")}
	}
	as := s.linkLogin(inviter, it.Grant.Node)

	// 1. Discover the peer's outgoing Link ID back to this server.
	reqApps, err := http.NewRequestWithContext(ctx, http.MethodGet, "/v1/internal/apps", http.NoBody)
	if err != nil {
		return true, false
	}
	reqApps.Header.Set(headerSettings, "person")
	respApps, err := s.linkc.Send(ctx, id, &as, reqApps)
	if err != nil {
		if !errors.Is(err, serverlink.ErrOffline) {
			s.logf("server: peer grant %s -> %s apps: %v", it.Who, it.Grant.Node, err)
		}
		return false, false
	}
	rawApps, _ := io.ReadAll(io.LimitReader(respApps.Body, 4<<20))
	respApps.Body.Close()
	if respApps.StatusCode == http.StatusUnauthorized || respApps.StatusCode == http.StatusForbidden {
		s.logf("server: peer grant %s -> %s refused (%d)", it.Who, it.Grant.Node, respApps.StatusCode)
		return true, false
	}
	if respApps.StatusCode < 200 || respApps.StatusCode >= 300 {
		return false, false
	}
	var apps api.Apps
	if json.Unmarshal(rawApps, &apps) != nil {
		return false, false
	}
	var peerLinkID string
	for _, l := range apps.Links {
		if l.App == s.self {
			peerLinkID = l.ID
			break
		}
	}
	if peerLinkID == "" {
		s.logf("server: peer grant %s -> %s: peer has no outgoing link back to %s", it.Who, it.Grant.Node, s.self)
		return true, false
	}

	// 2. Write the Link-roster entry for the newly joined user on the peer.
	grant := api.MachineGrant{
		Admin:   it.Grant.Admin,
		Bash:    it.Grant.Admin,
		All:     it.Grant.All,
		Guilds:  it.Grant.Guilds,
		Harness: it.Grant.Harness,
	}
	if grant.Harness == nil {
		grant.Harness = []string{}
	}
	body, err := json.Marshal(grant)
	if err != nil {
		return true, false
	}
	path := "/v1/internal/machines/" + url.PathEscape("link:"+peerLinkID) + "/access/" + url.PathEscape(it.Who)
	reqPut, err := http.NewRequestWithContext(ctx, http.MethodPut, path, bytes.NewReader(body))
	if err != nil {
		return true, false
	}
	reqPut.Header.Set("Content-Type", "application/json")
	reqPut.Header.Set(headerSettings, "person")
	respPut, err := s.linkc.Send(ctx, id, &as, reqPut)
	if err != nil {
		if !errors.Is(err, serverlink.ErrOffline) {
			s.logf("server: peer grant %s -> %s put: %v", it.Who, it.Grant.Node, err)
		}
		return false, false
	}
	rawPut, _ := io.ReadAll(io.LimitReader(respPut.Body, 4<<10))
	respPut.Body.Close()
	if respPut.StatusCode >= 200 && respPut.StatusCode < 300 {
		return true, true
	}
	if respPut.StatusCode >= 400 && respPut.StatusCode < 500 && respPut.StatusCode != http.StatusTooManyRequests {
		s.logf("server: peer grant %s -> %s rejected (%d): %s", it.Who, it.Grant.Node, respPut.StatusCode, strings.TrimSpace(string(rawPut)))
		return true, false
	}
	return false, false
}
