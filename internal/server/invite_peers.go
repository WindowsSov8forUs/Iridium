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
	"github.com/kumoSleeping/iridium/internal/gate"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/session"
)

const pendingPeerGrantsKey = "pending-peer-grants"

const (
	peerGrantPending = "pending"
	peerGrantFailed  = "failed"

	peerErrNoAdmin     = "no_admin"
	peerErrNoLink      = "no_link"
	peerErrInviterGone = "inviter_gone"
)

type pendingPeerGrant struct {
	Who       string        `json:"who"`
	By        string        `json:"by"`
	Grant     api.PeerGrant `json:"grant"`
	State     string        `json:"state,omitempty"` // pending | failed
	Error     string        `json:"error,omitempty"`
	CreatedAt int64         `json:"createdAt,omitempty"`
}

// cleanPeerGrants validates and normalizes cross-node pending grants carried on an invite.
// Explicit empty grants are preserved so an invite can override a peer's non-empty default;
// omitting a peer from the list inherits that peer's default access.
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
	for i := range list {
		if list[i].State == "" {
			list[i].State = peerGrantPending
		}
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

// pendingPeerGrantsView returns the manager-visible list of queued and failed peer grants.
func (s *Server) pendingPeerGrantsView() []api.PendingPeerGrant {
	s.peerGrantsMu.Lock()
	list := s.loadPendingPeerGrantsLocked()
	s.peerGrantsMu.Unlock()
	if len(list) == 0 {
		return nil
	}
	out := make([]api.PendingPeerGrant, 0, len(list))
	for _, it := range list {
		if !s.localLoginExists(it.Who) {
			continue
		}
		out = append(out, api.PendingPeerGrant{
			Who:       it.Who,
			Node:      it.Grant.Node,
			Grant:     it.Grant,
			State:     it.State,
			Error:     it.Error,
			CreatedAt: it.CreatedAt,
		})
	}
	return out
}

func (s *Server) localLoginExists(who string) bool {
	if s == nil || s.gate() == nil {
		return false
	}
	login, ok := strings.CutPrefix(who, s.self+"/")
	if !ok || login == "" {
		return false
	}
	info, found := s.gate().Endpoint(login)
	return found && info.Kind == gate.KindPanel
}

// dropPeerGrantsForWho removes all pending or failed cross-node invite grants for a deleted login.
func (s *Server) dropPeerGrantsForWho(who string) {
	if who == "" {
		return
	}
	s.peerGrantsMu.Lock()
	list := s.loadPendingPeerGrantsLocked()
	before := len(list)
	list = slices.DeleteFunc(list, func(it pendingPeerGrant) bool { return it.Who == who })
	changed := len(list) != before
	if changed {
		s.savePendingPeerGrantsLocked(list)
	}
	s.peerGrantsMu.Unlock()
	if changed {
		s.terminalsChanged()
	}
}

// cancelPeerGrant handles DELETE /v1/internal/peer-grants/{node}/{login}: cancels a pending
// cross-node invite grant or dismisses a failed one (local human Admin in person only).
func (s *Server) cancelPeerGrant(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	if !s.manager(c) {
		s.forbid(w, r, errManageApps)
		return
	}
	if c.byAgent() {
		s.forbid(w, r, errApprove)
		return
	}
	node := strings.TrimSpace(r.PathValue("node"))
	login := strings.TrimSpace(r.PathValue("login"))
	if node == "" || login == "" {
		s.error(w, r, fmt.Errorf("%w: node and login are required", session.ErrBadRequest))
		return
	}
	who := s.personID(login)
	s.peerGrantsMu.Lock()
	list := s.loadPendingPeerGrantsLocked()
	before := len(list)
	list = slices.DeleteFunc(list, func(it pendingPeerGrant) bool {
		return it.Who == who && it.Grant.Node == node
	})
	changed := len(list) != before
	if changed {
		s.savePendingPeerGrantsLocked(list)
	}
	s.peerGrantsMu.Unlock()
	if changed {
		s.terminalsChanged()
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// queuePeerGrants persists cross-node grants for a newly joined login and kicks off delivery.
func (s *Server) queuePeerGrants(who, by string, grants []api.PeerGrant) {
	if who == "" || len(grants) == 0 {
		return
	}
	now := time.Now().UnixMilli()
	s.peerGrantsMu.Lock()
	list := s.loadPendingPeerGrantsLocked()
	nodes := make([]string, 0, len(grants))
	for _, g := range grants {
		list = slices.DeleteFunc(list, func(it pendingPeerGrant) bool {
			return it.Who == who && it.Grant.Node == g.Node
		})
		list = append(list, pendingPeerGrant{
			Who:       who,
			By:        by,
			Grant:     g,
			State:     peerGrantPending,
			CreatedAt: now,
		})
		if !slices.Contains(nodes, g.Node) {
			nodes = append(nodes, g.Node)
		}
	}
	s.savePendingPeerGrantsLocked(list)
	s.peerGrantsMu.Unlock()
	s.terminalsChanged()
	for _, node := range nodes {
		go s.flushPeerGrantsFor(node)
	}
}

type peerGrantOutcome int

const (
	peerGrantRetry peerGrantOutcome = iota
	peerGrantDone
	peerGrantFail
)

// flushPeerGrantsFor delivers pending invite peer grants targeting peerApp.
// Failed grants stay visible with their error until dismissed or overwritten manually.
func (s *Server) flushPeerGrantsFor(peerApp string) {
	if s == nil || s.linkc == nil || peerApp == "" {
		return
	}
	s.peerGrantsMu.Lock()
	all := s.loadPendingPeerGrantsLocked()
	var due []pendingPeerGrant
	for _, it := range all {
		if it.Grant.Node == peerApp && it.State == peerGrantPending {
			due = append(due, it)
		}
	}
	s.peerGrantsMu.Unlock()
	if len(due) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	removed := make(map[string]bool, len(due))
	failed := make(map[string]string, len(due))
	delivered := false
	for _, it := range due {
		out, reason, ok := s.deliverPeerGrant(ctx, it)
		switch out {
		case peerGrantDone:
			removed[it.Who] = true
			if ok {
				delivered = true
			}
		case peerGrantFail:
			failed[it.Who] = reason
		}
	}
	changed := len(removed) > 0 || len(failed) > 0
	if changed {
		s.peerGrantsMu.Lock()
		cur := s.loadPendingPeerGrantsLocked()
		next := cur[:0]
		for _, it := range cur {
			if it.Grant.Node == peerApp && removed[it.Who] {
				continue
			}
			if it.Grant.Node == peerApp {
				if msg, isFail := failed[it.Who]; isFail {
					it.State = peerGrantFailed
					it.Error = msg
				}
			}
			next = append(next, it)
		}
		s.savePendingPeerGrantsLocked(next)
		s.peerGrantsMu.Unlock()
	}
	if delivered {
		s.invalidateRemoteViews(peerApp, nil)
	}
	if changed || delivered {
		s.terminalsChanged()
	}
}

func peerErrorMessage(status int, raw []byte) string {
	var body struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &body) == nil {
		if msg := strings.TrimSpace(body.Message); msg != "" {
			return msg
		}
		if msg := strings.TrimSpace(body.Error); msg != "" {
			return msg
		}
	}
	if msg := strings.TrimSpace(string(raw)); msg != "" && len(msg) < 200 {
		return msg
	}
	return fmt.Sprintf("HTTP %d", status)
}

// deliverPeerGrant sends one queued grant to its peer node as the human inviter.
func (s *Server) deliverPeerGrant(ctx context.Context, it pendingPeerGrant) (outcome peerGrantOutcome, reason string, delivered bool) {
	// 0. Never deliver for a deleted login; never escalate to Master if the inviter is gone.
	if !s.localLoginExists(it.Who) {
		return peerGrantDone, "", false
	}
	if it.By == "" || !s.localLoginExists(s.personID(it.By)) {
		return peerGrantFail, peerErrInviterGone, false
	}
	id, linked := s.linkc.Of(it.Grant.Node)
	if !linked {
		return peerGrantRetry, "", false
	}
	inviter := caller{Identity: s.webWho(it.By, "")}
	as := s.linkLogin(inviter, it.Grant.Node)

	// 1. Discover the peer's outgoing Link ID back to this server.
	reqApps, err := http.NewRequestWithContext(ctx, http.MethodGet, "/v1/internal/apps", http.NoBody)
	if err != nil {
		return peerGrantFail, err.Error(), false
	}
	reqApps.Header.Set(headerSettings, "person")
	respApps, err := s.linkc.Send(ctx, id, &as, reqApps)
	if err != nil {
		if !errors.Is(err, serverlink.ErrOffline) {
			s.logf("server: peer grant %s -> %s apps: %v", it.Who, it.Grant.Node, err)
		}
		return peerGrantRetry, "", false
	}
	rawApps, _ := io.ReadAll(io.LimitReader(respApps.Body, 4<<20))
	respApps.Body.Close()
	if respApps.StatusCode == http.StatusUnauthorized || respApps.StatusCode == http.StatusForbidden {
		s.logf("server: peer grant %s -> %s refused (%d)", it.Who, it.Grant.Node, respApps.StatusCode)
		return peerGrantFail, peerErrNoAdmin, false
	}
	if respApps.StatusCode < 200 || respApps.StatusCode >= 300 {
		return peerGrantRetry, "", false
	}
	var apps api.Apps
	if json.Unmarshal(rawApps, &apps) != nil {
		return peerGrantRetry, "", false
	}
	// GET internal/apps returns 200 with Full=false and empty Links when the caller is not a Member on the peer.
	if !apps.Full {
		s.logf("server: peer grant %s -> %s refused: caller lacks admin permission on peer", it.Who, it.Grant.Node)
		return peerGrantFail, peerErrNoAdmin, false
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
		return peerGrantFail, peerErrNoLink, false
	}

	// 2. Check peer roster first: if an admin already set a row for this user on the peer,
	//    never overwrite their manual edit.
	rosterPath := "/v1/internal/machines/" + url.PathEscape("link:"+peerLinkID) + "/access"
	reqGet, err := http.NewRequestWithContext(ctx, http.MethodGet, rosterPath, http.NoBody)
	if err != nil {
		return peerGrantFail, err.Error(), false
	}
	reqGet.Header.Set(headerSettings, "person")
	respGet, err := s.linkc.Send(ctx, id, &as, reqGet)
	if err != nil {
		if !errors.Is(err, serverlink.ErrOffline) {
			s.logf("server: peer grant %s -> %s roster get: %v", it.Who, it.Grant.Node, err)
		}
		return peerGrantRetry, "", false
	}
	rawGet, _ := io.ReadAll(io.LimitReader(respGet.Body, 4<<20))
	respGet.Body.Close()
	if respGet.StatusCode == http.StatusUnauthorized || respGet.StatusCode == http.StatusForbidden {
		s.logf("server: peer grant %s -> %s roster refused (%d)", it.Who, it.Grant.Node, respGet.StatusCode)
		return peerGrantFail, peerErrNoAdmin, false
	}
	if respGet.StatusCode < 200 || respGet.StatusCode >= 300 {
		return peerGrantRetry, "", false
	}
	var existing api.MachineAccess
	if json.Unmarshal(rawGet, &existing) == nil {
		for _, u := range existing.Users {
			if u.Who == it.Who {
				s.logf("server: peer grant %s -> %s skipped: explicit peer row already exists", it.Who, it.Grant.Node)
				return peerGrantDone, "", false
			}
		}
	}

	// 3. Write the Link-roster entry for the newly joined user on the peer.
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
		return peerGrantFail, err.Error(), false
	}
	path := rosterPath + "/" + url.PathEscape(it.Who)
	reqPut, err := http.NewRequestWithContext(ctx, http.MethodPut, path, bytes.NewReader(body))
	if err != nil {
		return peerGrantFail, err.Error(), false
	}
	reqPut.Header.Set("Content-Type", "application/json")
	reqPut.Header.Set(headerSettings, "person")
	respPut, err := s.linkc.Send(ctx, id, &as, reqPut)
	if err != nil {
		if !errors.Is(err, serverlink.ErrOffline) {
			s.logf("server: peer grant %s -> %s put: %v", it.Who, it.Grant.Node, err)
		}
		return peerGrantRetry, "", false
	}
	rawPut, _ := io.ReadAll(io.LimitReader(respPut.Body, 4<<10))
	respPut.Body.Close()
	if respPut.StatusCode >= 200 && respPut.StatusCode < 300 {
		return peerGrantDone, "", true
	}
	if respPut.StatusCode == http.StatusUnauthorized || respPut.StatusCode == http.StatusForbidden {
		s.logf("server: peer grant %s -> %s put refused (%d)", it.Who, it.Grant.Node, respPut.StatusCode)
		return peerGrantFail, peerErrNoAdmin, false
	}
	if respPut.StatusCode >= 400 && respPut.StatusCode < 500 && respPut.StatusCode != http.StatusTooManyRequests {
		msg := peerErrorMessage(respPut.StatusCode, rawPut)
		s.logf("server: peer grant %s -> %s rejected (%d): %s", it.Who, it.Grant.Node, respPut.StatusCode, msg)
		return peerGrantFail, msg, false
	}
	return peerGrantRetry, "", false
}
