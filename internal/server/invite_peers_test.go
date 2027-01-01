package server

import (
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// Inviting a new user on A with pending peer grants on B automatically writes B's Link roster
// when the invitee joins, and rejects/drops the grant if the inviter lost Member rights on B.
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

	// Wait for B's Link roster to receive alice's grant.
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

	// 2. Revoke inviter's Member rights on B, create a second invite, accept -> must be rejected and not written.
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

	// Queue should drain (rejected 403 dropped) and bob must NOT appear on B.
	deadline = time.Now().Add(5 * time.Second)
	for {
		a.s.peerGrantsMu.Lock()
		rem := len(a.s.loadPendingPeerGrantsLocked())
		a.s.peerGrantsMu.Unlock()
		if rem == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("rejected peer grant stayed queued")
		}
		time.Sleep(25 * time.Millisecond)
	}
	list, err := b.s.st.AccessList("link:" + linkBA)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := list.Users[bobWho]; exists {
		t.Fatalf("revoked inviter should not grant bob on B: %+v", list.Users[bobWho])
	}
}
