package server

import (
	"slices"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// 同步更新 (docs/link.md "同步更新"): turned at one Iridium, it is on or off at both; the other not
// reached, turning it on changes neither (节点离线), turning it off this one's half all the same.
// Each one's releases followed are the other's.
func TestSyncUpdate(t *testing.T) {
	t.Parallel()
	a, b := start(t), start(t)
	pairBoth(t, a, b)
	at := func(l *live, other *live) bool {
		return slices.Contains(l.s.settings().Sync, other.s.self)
	}
	set := func(code int, on bool) {
		t.Helper()
		a.want(code, "web", "PUT", "/v1/internal/apps/"+b.s.self+"/sync", api.SyncSet{On: on}, nil)
	}
	set(200, true)
	if !at(a, b) || !at(b, a) {
		t.Fatalf("on: at A %v, at B %v", at(a, b), at(b, a))
	}
	for end := time.Now().Add(10 * time.Second); len(a.s.Follow()) == 0 || len(b.s.Follow()) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("followed: A %v, B %v", a.s.Follow(), b.s.Follow())
		}
	}
	set(200, false)
	if at(a, b) || at(b, a) {
		t.Fatalf("off: at A %v, at B %v", at(a, b), at(b, a))
	}
	set(200, true)
	b.stop()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if id, ok := a.s.linkc.Of(b.s.self); ok && !a.s.linkc.Online(id) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("B still online at A")
		}
	}
	set(200, false) // off: this one's half
	if at(a, b) {
		t.Fatal("off with B away: still on at A")
	}
	set(409, true) // on: neither
	if at(a, b) {
		t.Fatal("on with B away: on at A")
	}
}
