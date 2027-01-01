package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Inviting a new user on A with pending peer grants on B automatically writes B's Link roster
// when the invitee joins; permanent failures stay visible in GET internal/apps until dismissed.
func TestInvitePeerGrants(t *testing.T) {
	t.Parallel()
	a, b := start(t), start(t)
	a.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	b.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://fx.example.com"}, nil)

	// Pair A <-> B bidirectionally.
	pairNamed(t, a, b, "Kumo", "FX")

	// Give A's local login Member (Admin+Bash) on B's outgoing link back to A.
	inviter := a.s.meID()
	linkBA, ok := b.s.links.Of(a.s.self)
	if !ok {
		t.Fatal("missing B -> A link")
	}
	b.want(200, "socket", "PUT", grantPath("link:"+linkBA, a.s.personID(inviter)), map[string]any{"admin": true, "bash": true}, nil)

	// 1. Create invite on A with host Claude + peer FX agy.
	var inv api.Invite
	a.want(200, "web", "POST", "/v1/internal/invites", api.NewInvite{
		Name:    "alice",
		Harness: []string{"claude"},
		Peers: []api.PeerGrant{{
			Node:    b.s.self,
			Harness: []string{"agy"},
		}},
	}, &inv)

	// Pending invite lists the peer grant before acceptance.
	var apps api.Apps
	a.want(200, "web", "GET", "/v1/internal/apps", nil, &apps)
	var found *api.PendingInvite
	for i := range apps.Invites {
		if apps.Invites[i].ID == inv.ID {
			found = &apps.Invites[i]
			break
		}
	}
	if found == nil || len(found.Peers) != 1 || found.Peers[0].Node != b.s.self || !slices.Equal(found.Peers[0].Harness, []string{"agy"}) {
		t.Fatalf("pending invite peers: %+v", found)
	}

	// PATCH invite updates peer grants.
	a.want(200, "web", "PATCH", "/v1/internal/invites/"+url.PathEscape(inv.ID), map[string]any{
		"harness": []string{"claude"},
		"peers": []api.PeerGrant{{
			Node:    b.s.self,
			Harness: []string{"agy", "codex"},
		}},
	}, nil)

	// Accept the invite on A.
	alice := enter(a, inv.URL)
	var aliceMe api.Me
	if code := alice.do("GET", "/v1/internal/me", nil, &aliceMe); code != 200 || aliceMe.ID == "" {
		t.Fatalf("alice me: code=%d %+v", code, aliceMe)
	}
	aliceWho := aliceMe.ID

	// Wait for B's Link roster to receive alice's grant and queue to clear.
	deadline := time.Now().Add(5 * time.Second)
	for {
		list, err := b.s.st.AccessList("link:" + linkBA)
		if err == nil {
			if row, ok := list.Users[aliceWho]; ok && slices.Equal(row.Harness, []string{"agy", "codex"}) && !row.Admin {
				break
			}
		}
		if time.Now().After(deadline) {
			list, _ := b.s.st.AccessList("link:" + linkBA)
			t.Fatalf("peer grant not delivered to B for %s: %+v", aliceWho, list.Users)
		}
		time.Sleep(25 * time.Millisecond)
	}

	// 2. Revoke inviter's Member rights on B, create a second invite, accept -> must fail visibly
	//    (state="failed" with error in GET internal/apps) and NOT write to B; dismissible via DELETE.
	b.want(200, "socket", "DELETE", grantPath("link:"+linkBA, a.s.personID(inviter)), nil, nil)
	var inv2 api.Invite
	a.want(200, "web", "POST", "/v1/internal/invites", api.NewInvite{
		Name:    "bob",
		Harness: []string{"claude"},
		Peers: []api.PeerGrant{{
			Node:    b.s.self,
			Harness: []string{"agy"},
		}},
	}, &inv2)
	bob := enter(a, inv2.URL)
	var bobMe api.Me
	if code := bob.do("GET", "/v1/internal/me", nil, &bobMe); code != 200 || bobMe.ID == "" {
		t.Fatalf("bob me: code=%d %+v", code, bobMe)
	}
	bobWho := bobMe.ID

	deadline = time.Now().Add(5 * time.Second)
	var failedRow *api.PendingPeerGrant
	for {
		var cur api.Apps
		a.want(200, "web", "GET", "/v1/internal/apps", nil, &cur)
		for i := range cur.PendingPeerGrants {
			g := &cur.PendingPeerGrants[i]
			if g.Who == bobWho && g.Node == b.s.self && g.State == peerGrantFailed {
				failedRow = g
				break
			}
		}
		if failedRow != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected failed peer grant to surface in GET internal/apps, got %+v", cur.PendingPeerGrants)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if failedRow.Error != peerErrNoAdmin {
		t.Fatalf("expected error=%q on revoked-admin failure, got %+v", peerErrNoAdmin, failedRow)
	}
	list, err := b.s.st.AccessList("link:" + linkBA)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := list.Users[bobWho]; exists {
		t.Fatalf("revoked inviter should not grant bob on B: %+v", list.Users[bobWho])
	}

	// Dismissing the failed entry removes it from GET internal/apps.
	a.want(200, "web", "DELETE", "/v1/internal/peer-grants/"+url.PathEscape(b.s.self)+"/"+url.PathEscape(bobMe.Login), nil, nil)
	var after api.Apps
	a.want(200, "web", "GET", "/v1/internal/apps", nil, &after)
	if len(after.PendingPeerGrants) != 0 {
		t.Fatalf("expected failed grant dismissed, got %+v", after.PendingPeerGrants)
	}
}

// Agents (even in an Admin's turn) must never attach cross-node peer grants to invites or cancel queued grants.
func TestInvitePeerGrantsPersonOnly(t *testing.T) {
	t.Parallel()
	a, b := start(t), start(t)
	a.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	pairNamed(t, a, b, "Kumo", "FX")

	// Start an agent session in the local Admin's turn.
	ch := a.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(a.work), Text: "hi"})
	a.waitReply("web", ch, "ok: hi")
	sid := a.agentOf(ch)

	agentDo := func(method, path string, body any) int {
		t.Helper()
		var rdr *bytes.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			rdr = bytes.NewReader(raw)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, "http://iridium"+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(HeaderSession, sid)
		req.Header.Set(HeaderAgent, "1")
		resp, err := a.sock.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}

	// Agent POST invite with Peers -> 403.
	if code := agentDo("POST", "/v1/internal/invites", api.NewInvite{
		Name:    "sneaky",
		Harness: []string{"claude"},
		Peers:   []api.PeerGrant{{Node: b.s.self, Admin: true, Harness: []string{"agy"}}},
	}); code != 403 {
		t.Fatalf("agent POST invite with peers: %d, want 403", code)
	}

	// Human creates a normal invite, then agent tries PATCH with Peers -> 403.
	var inv api.Invite
	a.want(200, "web", "POST", "/v1/internal/invites", api.NewInvite{Name: "plain", Harness: []string{"claude"}}, &inv)
	if code := agentDo("PATCH", "/v1/internal/invites/"+url.PathEscape(inv.ID), map[string]any{
		"harness": []string{"claude"},
		"peers":   []api.PeerGrant{{Node: b.s.self, Harness: []string{"agy"}}},
	}); code != 403 {
		t.Fatalf("agent PATCH invite with peers: %d, want 403", code)
	}

	// Agent DELETE pending peer grant -> 403.
	if code := agentDo("DELETE", "/v1/internal/peer-grants/"+url.PathEscape(b.s.self)+"/plain", nil); code != 403 {
		t.Fatalf("agent DELETE peer grant: %d, want 403", code)
	}
}

// Offline queue replay on reconnect, manual cancellation, deleted-login cleanup, and manual-edit protection.
func TestInvitePeerGrantsOfflineReplayAndSafety(t *testing.T) {
	t.Parallel()
	a, b := start(t), start(t)
	a.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	b.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://fx.example.com"}, nil)
	pairNamed(t, a, b, "Kumo", "FX")

	inviter := a.s.meID()
	linkBA, ok := b.s.links.Of(a.s.self)
	if !ok {
		t.Fatal("missing B -> A link")
	}
	b.want(200, "socket", "PUT", grantPath("link:"+linkBA, a.s.personID(inviter)), map[string]any{"admin": true, "bash": true}, nil)

	// Create four local logins on A.
	makeLogin := func(name string) (loginID, who string) {
		var inv api.Invite
		a.want(200, "web", "POST", "/v1/internal/invites", api.NewInvite{Name: name, Harness: []string{"claude"}}, &inv)
		u := enter(a, inv.URL)
		var me api.Me
		if code := u.do("GET", "/v1/internal/me", nil, &me); code != 200 {
			t.Fatalf("%s me: %d", name, code)
		}
		return me.Login, me.ID
	}
	cancelLogin, cancelWho := makeLogin("cancelme")
	delLogin, delWho := makeLogin("deleteme")
	_, manualWho := makeLogin("manualedit")
	_, replayWho := makeLogin("replayok")

	// Pre-populate pending-peer-grants directly (simulating acceptance while B was offline).
	now := time.Now().UnixMilli()
	a.s.peerGrantsMu.Lock()
	a.s.savePendingPeerGrantsLocked([]pendingPeerGrant{
		{Who: cancelWho, By: inviter, Grant: api.PeerGrant{Node: b.s.self, Harness: []string{"agy"}}, State: peerGrantPending, CreatedAt: now},
		{Who: delWho, By: inviter, Grant: api.PeerGrant{Node: b.s.self, Harness: []string{"agy"}}, State: peerGrantPending, CreatedAt: now},
		{Who: manualWho, By: inviter, Grant: api.PeerGrant{Node: b.s.self, Harness: []string{"agy"}}, State: peerGrantPending, CreatedAt: now},
		{Who: replayWho, By: inviter, Grant: api.PeerGrant{Node: b.s.self, Harness: []string{"agy"}}, State: peerGrantPending, CreatedAt: now},
	})
	a.s.peerGrantsMu.Unlock()

	// All 4 pending entries are visible in GET internal/apps.
	var apps api.Apps
	a.want(200, "web", "GET", "/v1/internal/apps", nil, &apps)
	if len(apps.PendingPeerGrants) != 4 {
		t.Fatalf("expected 4 pending peer grants visible, got %d", len(apps.PendingPeerGrants))
	}

	// 1. Cancel cancelme's queued grant.
	a.want(200, "web", "DELETE", "/v1/internal/peer-grants/"+url.PathEscape(b.s.self)+"/"+url.PathEscape(cancelLogin), nil, nil)

	// 2. Delete deleteme's account on A -> queued grant auto-dropped.
	a.want(200, "web", "DELETE", "/v1/internal/apps/"+url.PathEscape(delLogin), nil, nil)

	// 3. Admin manually edits manualedit on B before reconnect.
	b.want(200, "socket", "PUT", grantPath("link:"+linkBA, manualWho), map[string]any{"harness": []string{"codex"}}, nil)

	// Simulate Link reconnect flushing queued peer grants for B.
	a.s.flushPeerGrantsFor(b.s.self)

	// Queue should now be completely empty.
	var after api.Apps
	a.want(200, "web", "GET", "/v1/internal/apps", nil, &after)
	if len(after.PendingPeerGrants) != 0 {
		t.Fatalf("expected queue drained after reconnect flush, got %+v", after.PendingPeerGrants)
	}

	// Verify B's final Link roster matches all 4 safety guarantees.
	list, err := b.s.st.AccessList("link:" + linkBA)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := list.Users[cancelWho]; ok {
		t.Fatalf("cancelled grant must not be written: %+v", list.Users[cancelWho])
	}
	if _, ok := list.Users[delWho]; ok {
		t.Fatalf("deleted login must not be written: %+v", list.Users[delWho])
	}
	if row, ok := list.Users[manualWho]; !ok || !slices.Equal(row.Harness, []string{"codex"}) {
		t.Fatalf("manual edit on peer must not be overwritten: %+v", row)
	}
	if row, ok := list.Users[replayWho]; !ok || !slices.Equal(row.Harness, []string{"agy"}) {
		t.Fatalf("queued offline grant must be replayed on reconnect: %+v", row)
	}
}
