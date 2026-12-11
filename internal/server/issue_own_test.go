package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// added is one more device of b's login, let in by b (添加设备): its own key, via device.
func added(b *browser) *browser {
	b.l.t.Helper()
	secret := "added-" + b.device
	v := sha256.Sum256([]byte(secret))
	n := &browser{l: b.l}
	var st struct {
		ID     string
		Number int
	}
	if code := n.do("POST", "/_ir/api/app/start", map[string]any{"device": true, "verifier": base64.RawURLEncoding.EncodeToString(v[:])}, &st); code != 200 {
		b.l.t.Fatalf("app/start: %d", code)
	}
	if code := b.do("POST", "/_ir/api/app/answer", map[string]any{"id": st.ID, "allow": true, "pick": st.Number}, nil); code != 200 {
		b.l.t.Fatalf("app/answer: %d", code)
	}
	var p struct{ Status, Ticket string }
	if code := n.do("POST", "/_ir/api/app/poll", map[string]string{"id": st.ID, "secret": secret}, &p); code != 200 || p.Ticket == "" {
		b.l.t.Fatalf("app/poll: %d %+v", code, p)
	}
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	var f map[string]any
	if code := n.do("POST", "/_ir/api/app/finish", map[string]string{"ticket": p.Ticket, "key": base64.RawURLEncoding.EncodeToString(der)}, &f); code != 200 {
		b.l.t.Fatalf("app/finish: %d", code)
	}
	n.key = k
	n.device, _ = f["device"].(string)
	return n
}

// 签发 for oneself (kumo, 2026-12-07): every login in person, a guest too, issues a link that
// logs one more device in as itself; for another login only who could before (one not a guest,
// the host). Not from a device let in by 添加设备 (as it allows none), not by an agent, at most
// MaxOwnLinks unused at once; a new login stays who manages'.
func TestIssueOwnLink(t *testing.T) {
	t.Parallel()
	l := start(t)
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	var inv api.Invite
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "pad", Guest: true}, &inv)
	pad := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "tab", Guest: true}, &inv)
	tab := enter(l, inv.URL)
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Name: "kumo"}, &inv)
	kumo := enter(l, inv.URL)

	own := func(b *browser, login string) {
		t.Helper()
		var got api.Invite
		if code := b.do("POST", "/v1/internal/invites", api.NewInvite{Login: login}, &got); code != 200 || got.URL == "" || got.Name != login {
			t.Fatalf("%s issues for itself: %d %+v", login, code, got)
		}
		n := enter(l, got.URL)
		var me api.Me
		if n.do("GET", "/v1/internal/me", nil, &me); me.Name != login {
			t.Fatalf("the device it let in: %+v", me)
		}
		var devs api.Devices
		if b.do("GET", "/v1/internal/apps/"+l.s.self+"/logins/"+login+"/devices", nil, &devs); len(devs.Links) != 0 {
			t.Fatalf("a used link still waits: %+v", devs.Links)
		}
	}
	// A guest (the class that was 基本), and one not a guest: each for itself.
	own(pad, "pad")
	own(kumo, "kumo")

	// For another: a guest not, for a guest or one not a guest; one not a guest as before.
	for _, who := range []string{"tab", "kumo"} {
		if code := pad.do("POST", "/v1/internal/invites", api.NewInvite{Login: who}, nil); code != 403 {
			t.Fatalf("a guest issues for %s: %d", who, code)
		}
	}
	if code := kumo.do("POST", "/v1/internal/invites", api.NewInvite{Login: "pad"}, nil); code != 200 {
		t.Fatalf("one not a guest issues for a guest: %d", code)
	}
	// A guest makes no new login, and names none that is not there.
	if code := pad.do("POST", "/v1/internal/invites", api.NewInvite{Name: "new"}, nil); code != 403 {
		t.Fatalf("a guest invites: %d", code)
	}
	if code := pad.do("POST", "/v1/internal/invites", api.NewInvite{Login: "nosuch"}, nil); code != 403 {
		t.Fatalf("a guest names no login: %d", code)
	}
	// An agent: never, for anyone.
	for _, who := range []string{"pad", "kumo"} {
		if code := l.do("agent", "POST", "/v1/internal/invites", api.NewInvite{Login: who}, nil); code != 403 {
			t.Fatalf("an agent issues for %s: %d", who, code)
		}
	}

	// A device let in by 添加设备 issues for none of its login, as it allows none (guest or not).
	for _, b := range []*browser{tab, kumo} {
		a := added(b)
		var me api.Me
		a.do("GET", "/v1/internal/me", nil, &me)
		var e api.Error
		if code := a.do("POST", "/v1/internal/invites", api.NewInvite{Login: me.Name}, &e); code != 403 || e.Code != "added_device" {
			t.Fatalf("an added device of %s: %d %+v", me.Name, code, e)
		}
	}

	// At most MaxOwnLinks unused at once; one revoked makes room.
	var ids []string
	for range webapp.MaxOwnLinks {
		var got api.Invite
		if code := tab.do("POST", "/v1/internal/invites", api.NewInvite{Login: "tab"}, &got); code != 200 {
			t.Fatalf("a link of its own: %d", code)
		}
		ids = append(ids, got.ID)
	}
	var e api.Error
	if code := tab.do("POST", "/v1/internal/invites", api.NewInvite{Login: "tab"}, &e); code != 429 || e.Code != "too_many_links" {
		t.Fatalf("one link too many: %d %+v", code, e)
	}
	l.want(200, "socket", "DELETE", "/v1/internal/apps/"+ids[0], nil, nil)
	if code := tab.do("POST", "/v1/internal/invites", api.NewInvite{Login: "tab"}, nil); code != 200 {
		t.Fatalf("after one revoked: %d", code)
	}
	// Who manages, for it: not held to its own count.
	l.want(200, "socket", "POST", "/v1/internal/invites", api.NewInvite{Login: "tab"}, nil)
}
