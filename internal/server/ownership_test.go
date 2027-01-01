package server

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/gate"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/ownership"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/revive"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

func waitCond(t *testing.T, label string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", label)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func backupSQLite(t *testing.T, dbPath, dst string) {
	t.Helper()
	_ = os.Remove(dst)
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`VACUUM INTO ?`, dst); err != nil {
		t.Fatal(err)
	}
}

func restoreSQLite(t *testing.T, src, dbPath string) {
	t.Helper()
	for _, sfx := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(dbPath + sfx)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dbPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func makeChannel(t *testing.T, n *live, name string) string {
	t.Helper()
	var ch satori.Channel
	n.wantSat(200, "web", "channel.create", map[string]any{
		"data":  map[string]string{"name": name},
		"_data": map[string]string{"cwd": atHost(n.work)},
	}, &ch)
	return ch.ID
}

func addLocalAgent(t *testing.T, n *live, ch, nick string) string {
	t.Helper()
	var ms api.ChannelMembers
	n.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: nick}, &ms)
	i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == nick })
	if i < 0 {
		t.Fatalf("agent %s missing from channel %s", nick, ch)
	}
	return ms.Members[i].Session
}

// 1. Upgrading a v127 DB with zero far agents creates .v127.bak only, builds
// session_ownership (without legacy_orphan), backfills local sessions, keeps
// HeldOwn standalone sessions standalone, and sets user_version = 128.
func TestOwnershipNoFarAgentUpgrade(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "iridium.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	self := st.Node()
	_ = st.PutChannel(store.Channel{ID: "ch-arch", Name: "arch", Cwd: dir, Created: 1})
	_ = st.PutChannel(store.Channel{ID: "ch-live", Name: "live", Cwd: dir, Created: 2})
	_ = st.Hide("", "ch-arch", 0, 0)
	_ = st.PutChannelMember(store.ChannelMember{Channel: "ch-arch", Member: self + "/agent:s-orphan", Joined: 10})
	_ = st.PutChannelMember(store.ChannelMember{Channel: "ch-arch", Member: self + "/agent:s-transfer", Joined: 10})
	_ = st.PutChannelMember(store.ChannelMember{Channel: "ch-live", Member: self + "/agent:s-transfer", Joined: 20})
	_ = st.Keep("spawned:s-orphan", `{"channel":"ch-arch"}`)
	_ = st.Keep("spawned:s-transfer", `{"channel":"ch-arch"}`)
	_ = st.Keep("held:s-own-standalone/peerX", session.HeldOwn)
	_, _ = st.Show("claude", "s-orphan")
	_, _ = st.Show("claude", "s-transfer")
	_, _ = st.Show("claude", "s-own-standalone")
	_, _ = st.Show("claude", "s-standalone")
	st.Close()

	raw, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DROP TABLE session_ownership; PRAGMA user_version = 127;`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	raw.Close()

	st2, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()

	if _, err := os.Stat(dbPath + ".v127.bak"); err != nil {
		t.Fatalf("expected .v127.bak backup: %v", err)
	}
	if _, err := os.Stat(dbPath + ".pre-agent-id.bak"); err == nil {
		t.Fatalf("unexpected .pre-agent-id.bak created")
	}

	s := &Server{st: st2, self: st2.Node(), logf: t.Logf}
	out, err := s.computeOwnershipBackfill()
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Confirmed) != 1 || out.Confirmed[0].Session != "s-orphan" {
		t.Fatalf("unexpected confirmed orphans: %+v", out.Confirmed)
	}
	if len(out.NeedsReconcile) != 0 {
		t.Fatalf("unexpected needsReconcile: %+v", out.NeedsReconcile)
	}
	if err := s.upgradeOwnershipBackfill(); err != nil {
		t.Fatal(err)
	}
	tr, ok, err := st2.GetOwnership("s-transfer")
	if err != nil || !ok || !tr.ForChannel || tr.Home != self+"/ch-live" {
		t.Fatalf("s-transfer=(%+v, %v, %v), want home=%s/ch-live", tr, ok, err, self)
	}
	sa, ok, err := st2.GetOwnership("s-standalone")
	if err != nil || !ok || sa.ForChannel || sa.Home != "" {
		t.Fatalf("s-standalone=(%+v, %v, %v), want standalone", sa, ok, err)
	}
	ownPeer, ok, err := st2.GetOwnership("s-own-standalone")
	if err != nil || !ok || ownPeer.ForChannel || ownPeer.Home != "" {
		t.Fatalf("s-own-standalone promoted: (%+v, %v, %v)", ownPeer, ok, err)
	}

	checkDB, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer checkDB.Close()
	var uv int
	if err := checkDB.QueryRow(`PRAGMA user_version`).Scan(&uv); err != nil || uv != 128 {
		t.Fatalf("user_version=%d err=%v, want 128", uv, err)
	}
}

// 2. Out-of-order SyncSession, stale epoch, reverse R->A stale rev push,
// standalone HeldOwn staying standalone over SyncSession, and omitting a
// session on SyncOwnership clearing peer seats (#3451 items 1 & 4).
func TestOwnershipOutOfOrderTwoNodes(t *testing.T) {
	a, r := start(t), start(t)
	rm := pairLink(t, r, a)

	ch1 := makeChannel(t, a, "room1")
	ch2 := makeChannel(t, a, "room2")
	var ms api.ChannelMembers
	a.want(200, "web", "POST", "/v1/internal/channels/"+ch1+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "Helper"}, &ms)
	sid := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "Helper" })].Session

	waitCond(t, "R records A/ch1", func() bool {
		v, ok := r.s.own.Inspect(sid)
		return ok && slices.ContainsFunc(v.RunsIn, func(s ownership.Seat) bool { return s.Channel == a.s.self+"/"+ch1 })
	})

	// Capture epoch from live SyncOwnership handshake.
	rawHS, _ := json.Marshal(ownership.SyncOwnershipReq{
		Sessions: []ownership.SyncSessionItem{{
			Session:     sid,
			Seq:         10,
			Channels:    []ownership.Seat{{Channel: a.s.self + "/" + ch1, Archived: false, JoinedAt: 100}},
			Recoverable: []string{},
		}},
	})
	respRaw, err := rm.SyncOwnership(context.Background(), rawHS)
	if err != nil {
		t.Fatal(err)
	}
	var hsResp ownership.SyncOwnershipResp
	_ = json.Unmarshal(respRaw, &hsResp)
	epoch := hsResp.Epoch

	// Send newer seq=20 first, then stale seq=15 and stale epoch.
	newerRaw, _ := json.Marshal(ownership.SyncSessionReq{
		Epoch:   epoch,
		Session: sid,
		Seq:     20,
		Channels: []ownership.Seat{
			{Channel: a.s.self + "/" + ch1, Archived: true, JoinedAt: 100},
			{Channel: a.s.self + "/" + ch2, Archived: false, JoinedAt: 200},
		},
		Recoverable: []string{},
	})
	rNew, err := rm.SyncSession(context.Background(), newerRaw)
	if err != nil {
		t.Fatal(err)
	}
	var newResp ownership.SyncSessionResp
	_ = json.Unmarshal(rNew, &newResp)
	if newResp.Ignored || newResp.Rejected != "" {
		t.Fatalf("newer SyncSession unexpected: %+v", newResp)
	}
	revAfter20 := newResp.Rev

	staleRaw, _ := json.Marshal(ownership.SyncSessionReq{
		Epoch:       epoch,
		Session:     sid,
		Seq:         15,
		Channels:    []ownership.Seat{{Channel: a.s.self + "/" + ch1, Archived: false, JoinedAt: 100}},
		Recoverable: []string{},
	})
	rStale, _ := rm.SyncSession(context.Background(), staleRaw)
	var staleResp ownership.SyncSessionResp
	_ = json.Unmarshal(rStale, &staleResp)
	if !staleResp.Ignored {
		t.Fatalf("expected stale seq=15 ignored, got %+v", staleResp)
	}

	badEpochRaw, _ := json.Marshal(ownership.SyncSessionReq{
		Epoch:       epoch - 1,
		Session:     sid,
		Seq:         99,
		Channels:    []ownership.Seat{{Channel: a.s.self + "/" + ch1, Archived: false, JoinedAt: 100}},
		Recoverable: []string{},
	})
	rBadEpoch, _ := rm.SyncSession(context.Background(), badEpochRaw)
	var badEpochResp ownership.SyncSessionResp
	_ = json.Unmarshal(rBadEpoch, &badEpochResp)
	if !badEpochResp.Ignored || badEpochResp.Rejected != "stale epoch" {
		t.Fatalf("expected stale epoch ignored, got %+v", badEpochResp)
	}

	v, ok := r.s.own.Inspect(sid)
	if !ok || v.Rev != revAfter20 || len(v.RunsIn) != 2 {
		t.Fatalf("stale update mutated state: %+v (want rev=%d, 2 seats)", v, revAfter20)
	}

	// Reverse direction R -> A push: higher rev=50 accepted, stale rev=40 ignored.
	curSnap, _ := a.s.own.FarSnapshot(sid)
	hi, _ := json.Marshal(ownership.OwnershipPush{Epoch: curSnap.Epoch, Session: sid, Rev: 50, View: ownership.PeerView{Session: sid, Node: r.s.self, ForChannel: true, Home: a.s.self + "/" + ch2, Rev: 50}})
	lo, _ := json.Marshal(ownership.OwnershipPush{Epoch: curSnap.Epoch, Session: sid, Rev: 40, View: ownership.PeerView{Session: sid, Node: r.s.self, ForChannel: true, Home: a.s.self + "/" + ch1, Rev: 40}})
	if err := a.s.own.HandleOwnershipPush(context.Background(), r.s.self, hi); err != nil {
		t.Fatal(err)
	}
	if err := a.s.own.HandleOwnershipPush(context.Background(), r.s.self, lo); err != nil {
		t.Fatal(err)
	}
	snap, ok := a.s.own.FarSnapshot(sid)
	if !ok || snap.Rev != 50 || snap.View.Home != a.s.self+"/"+ch2 {
		t.Fatalf("A accepted stale push: %+v", snap)
	}

	// Omitting sid on SyncOwnership clears peer A's seats for sid (#3451 item 4).
	emptyHS, _ := json.Marshal(ownership.SyncOwnershipReq{Sessions: []ownership.SyncSessionItem{}})
	if _, err := rm.SyncOwnership(context.Background(), emptyHS); err != nil {
		t.Fatal(err)
	}
	vAfterOmit, ok := r.s.own.Inspect(sid)
	if !ok || len(vAfterOmit.RunsIn) != 0 {
		t.Fatalf("omitted session still retained peer seats: %+v", vAfterOmit)
	}

	// Standalone HeldOwn session attached to peer A stays standalone (#3451 item 1).
	standaloneID, err := r.s.m.Create(context.Background(), api.NewSession{Agent: api.AgentClaude, Cwd: r.work}, "test")
	if err != nil {
		t.Fatal(err)
	}
	_ = r.s.st.Keep(heldKey(standaloneID, a.s.self), session.HeldOwn)
	if err := r.s.own.RecordPeerHold(standaloneID, a.s.self, false); err != nil {
		t.Fatal(err)
	}
	sv, ok := r.s.own.Inspect(standaloneID)
	if !ok || sv.ForChannel || sv.Home != "" {
		t.Fatalf("RecordPeerHold(forPeer=false) promoted standalone session: %+v", sv)
	}
	saHS, _ := json.Marshal(ownership.SyncOwnershipReq{
		Sessions: []ownership.SyncSessionItem{{
			Session:     standaloneID,
			Seq:         1,
			Channels:    []ownership.Seat{{Channel: a.s.self + "/" + ch1, Archived: false, JoinedAt: 300}},
			Recoverable: []string{},
		}},
	})
	if _, err := rm.SyncOwnership(context.Background(), saHS); err != nil {
		t.Fatal(err)
	}
	sv2, ok := r.s.own.Inspect(standaloneID)
	if !ok || sv2.ForChannel || sv2.Home != "" || len(sv2.RunsIn) != 1 {
		t.Fatalf("SyncOwnership promoted standalone session: %+v", sv2)
	}
}

type persistNode struct {
	t      *testing.T
	root   string
	dbPath string
	work   string
	cfg    config.Config
	l      *platform.Direct
	st     *store.Store
	d      *daemon
	base   string
}

func startPersistNode(t *testing.T, root string) *persistNode {
	t.Helper()
	stateDir := filepath.Join(root, "state")
	work := filepath.Join(root, "work")
	bin := filepath.Join(root, "bin")
	for _, d := range []string{stateDir, work, bin} {
		_ = os.MkdirAll(d, 0o700)
	}
	cfg := config.Default()
	cfg.Listen = "127.0.0.1:0"
	cfg.StateDir = stateDir
	cfg.Socket = testagent.Socket(t)
	cfg.ClaudeHome = filepath.Join(root, "claude")
	cfg.Programs = testagent.Programs(t, bin)
	pn := &persistNode{
		t:      t,
		root:   root,
		dbPath: filepath.Join(stateDir, "iridium.db"),
		work:   work,
		cfg:    cfg,
		l:      &platform.Direct{},
	}
	pn.start()
	t.Cleanup(func() {
		pn.stop()
		testagent.KillAll(pn.l, "iridium-test-", session.HoldRoot(cfg.StatePath()))
	})
	return pn
}

func (pn *persistNode) start() {
	pn.t.Helper()
	st, err := store.Open(pn.dbPath)
	if err != nil {
		pn.t.Fatal(err)
	}
	pn.st = st
	pn.d = runDaemon(pn.t, pn.cfg, st, pn.l)
	pn.base = pn.d.base
	pn.cfg.Listen = strings.TrimPrefix(pn.base, "http://")
}

func (pn *persistNode) stop() {
	if pn.d != nil {
		if pn.d.srv.links != nil {
			pn.d.srv.links.Close()
		}
		pn.d.stop()
		pn.d = nil
	}
	if pn.st != nil {
		_ = pn.st.Close()
		pn.st = nil
	}
}

func (pn *persistNode) liveView() *live {
	cfg := pn.cfg
	sock := &http.Client{Timeout: 20 * time.Second, Transport: loggedIn{state: cfg.StatePath(), socket: true, rt: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", cfg.SocketPath())
	}}}}
	web := stateClient(cfg.StatePath())
	return &live{t: pn.t, s: pn.d.srv, cfg: cfg, base: pn.base, work: pn.work, web: web, sock: sock, stop: pn.stop}
}

// 3. Channel node A rolls back via .bak and reconnects to R: R resets
// lastSeq[A, sid] and accepts subsequent lower seq updates from restored A.
func TestOwnershipChannelNodeBackupRollbackReconnect(t *testing.T) {
	a := startPersistNode(t, t.TempDir())
	r := startPersistNode(t, t.TempDir())
	al, rl := a.liveView(), r.liveView()
	rm := pairLink(t, rl, al)

	ch1 := makeChannel(t, al, "c1")
	ch2 := makeChannel(t, al, "c2")
	ch3 := makeChannel(t, al, "c3")
	ch4 := makeChannel(t, al, "c4")
	var ms api.ChannelMembers
	al.want(200, "web", "POST", "/v1/internal/channels/"+ch1+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "Helper"}, &ms)
	sid := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "Helper" })].Session

	waitCond(t, "R knows ch1", func() bool {
		v, ok := r.d.srv.own.Inspect(sid)
		return ok && len(v.RunsIn) == 1 && v.RunsIn[0].Channel == a.d.srv.self+"/"+ch1
	})
	bak := filepath.Join(t.TempDir(), "a.bak")
	backupSQLite(t, a.dbPath, bak)

	al.want(200, "web", "POST", "/v1/internal/channels/"+ch2+"/members", api.NewMember{Session: sid, Node: rm.App}, nil)
	al.want(200, "web", "POST", "/v1/internal/channels/"+ch3+"/members", api.NewMember{Session: sid, Node: rm.App}, nil)
	waitCond(t, "R knows ch2 and ch3", func() bool {
		v, ok := r.d.srv.own.Inspect(sid)
		return ok && len(v.RunsIn) == 3
	})
	seqBefore, _ := a.st.FarSeq(sid)

	a.stop()
	restoreSQLite(t, bak, a.dbPath)
	a.start()
	al = a.liveView()
	waitCond(t, "A reconnects to R", func() bool {
		return al.s.far.Remote(rm.App).Online()
	})
	waitCond(t, "R resets to restored A/ch1", func() bool {
		v, ok := r.d.srv.own.Inspect(sid)
		return ok && len(v.RunsIn) == 1 && v.RunsIn[0].Channel == a.d.srv.self+"/"+ch1
	})

	al.want(200, "web", "POST", "/v1/internal/channels/"+ch4+"/members", api.NewMember{Session: sid, Node: rm.App}, nil)
	seqAfter, _ := a.st.FarSeq(sid)
	if seqAfter >= seqBefore {
		t.Fatalf("expected restored seqAfter=%d < seqBefore=%d", seqAfter, seqBefore)
	}
	waitCond(t, "R accepts post-rollback seq update with ch4", func() bool {
		v, ok := r.d.srv.own.Inspect(sid)
		return ok && slices.ContainsFunc(v.RunsIn, func(s ownership.Seat) bool { return s.Channel == a.d.srv.self+"/"+ch4 })
	})
}

// 4. Running node R rolls back via .bak and reconnects to A: A resets its rev
// baseline downward and accepts subsequent lower rev pushes from restored R.
func TestOwnershipRunningNodeBackupRollbackReconnect(t *testing.T) {
	a := startPersistNode(t, t.TempDir())
	r := startPersistNode(t, t.TempDir())
	al, rl := a.liveView(), r.liveView()
	rm := pairLink(t, rl, al)

	chA := makeChannel(t, al, "a1")
	chR1 := makeChannel(t, rl, "r1")
	chR2 := makeChannel(t, rl, "r2")
	chR3 := makeChannel(t, rl, "r3")
	var ms api.ChannelMembers
	al.want(200, "web", "POST", "/v1/internal/channels/"+chA+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "Helper"}, &ms)
	sid := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "Helper" })].Session

	waitCond(t, "A caches initial rev", func() bool {
		_, ok := a.d.srv.own.FarSnapshot(sid)
		return ok
	})
	bak := filepath.Join(t.TempDir(), "r.bak")
	backupSQLite(t, r.dbPath, bak)

	rl.want(200, "web", "POST", "/v1/internal/channels/"+chR1+"/members", api.NewMember{Session: sid}, nil)
	rl.want(200, "web", "POST", "/v1/internal/channels/"+chR2+"/members", api.NewMember{Session: sid}, nil)
	var revBefore int64
	rRec, ok := r.d.srv.own.Inspect(sid)
	if !ok {
		t.Fatalf("missing ownership record on R for %s", sid)
	}
	waitCond(t, "A observes R current rev", func() bool {
		snap, ok := a.d.srv.own.FarSnapshot(sid)
		if ok && snap.Rev == rRec.Rev {
			revBefore = snap.Rev
			return true
		}
		return false
	})

	r.stop()
	restoreSQLite(t, bak, r.dbPath)
	r.start()
	rl = r.liveView()
	waitCond(t, "A reconnects to restored R", func() bool {
		return al.s.far.Remote(rm.App).Online()
	})
	waitCond(t, "A resets rev baseline downward", func() bool {
		snap, ok := a.d.srv.own.FarSnapshot(sid)
		return ok && snap.Rev < revBefore
	})

	rl.want(200, "web", "POST", "/v1/internal/channels/"+chR3+"/members", api.NewMember{Session: sid}, nil)
	var revAfter int64
	waitCond(t, "A accepts post-rollback lower rev update", func() bool {
		snap, ok := a.d.srv.own.FarSnapshot(sid)
		if ok && snap.Rev < revBefore && snap.View.HasOtherActive {
			revAfter = snap.Rev
			return true
		}
		return false
	})
	if revAfter >= revBefore {
		t.Fatalf("expected revAfter=%d < revBefore=%d", revAfter, revBefore)
	}
}

// 5. Third-party and unshared local channels are strictly redacted; forged
// foreign channels, REAL unheld agent sessions, and unverified local createdBy
// (referencing a REAL local agent session) are rejected or stripped.
func TestOwnershipRedactionAndPeerValidation(t *testing.T) {
	a, r, c := start(t), start(t), start(t)
	rmA := pairLink(t, r, a)
	pairNamed(t, r, c, "To-c", "From-r")
	if rl, ok := r.s.links.Of(c.s.self); ok {
		r.want(200, "socket", "PUT", grantPath("link:"+rl, c.s.personID(c.s.meID())), api.MachineGrant{All: true, Bash: true, Admin: true, Harness: []string{"*"}}, nil)
	}

	sharedDir := filepath.Join(r.work, "shared-g")
	privDir := filepath.Join(r.work, "priv-g")
	_ = os.MkdirAll(sharedDir, 0o700)
	_ = os.MkdirAll(privDir, 0o700)
	var chSharedObj, chPrivObj satori.Channel
	r.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]string{"name": "shared-room"}, "_data": map[string]string{"cwd": atHost(sharedDir)}}, &chSharedObj)
	r.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]string{"name": "secret-private-room"}, "_data": map[string]string{"cwd": atHost(privDir)}}, &chPrivObj)
	chShared, chPriv := chSharedObj.ID, chPrivObj.ID
	if l, ok := r.s.links.ByApp(a.s.self); ok {
		gShared, _ := r.s.guildOf(chShared)
		r.want(200, "socket", "PUT", grantPath("link:"+l.ID, a.s.self+"/*"), api.MachineGrant{Guilds: []int64{gShared}, Harness: []string{"*"}}, nil)
	}
	chA := makeChannel(t, a, "room-a")
	chC := makeChannel(t, c, "third-party-c-room")

	var ms api.ChannelMembers
	a.want(200, "web", "POST", "/v1/internal/channels/"+chA+"/members", api.NewMember{Agent: api.AgentClaude, Node: rmA.App, Nick: "Helper"}, &ms)
	sid := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "Helper" })].Session
	r.want(200, "web", "POST", "/v1/internal/channels/"+chShared+"/members", api.NewMember{Session: sid}, nil)
	r.want(200, "web", "POST", "/v1/internal/channels/"+chPriv+"/members", api.NewMember{Session: sid}, nil)
	c.want(200, "web", "POST", "/v1/internal/channels/"+chC+"/members", api.NewMember{Session: sid, Node: r.s.self}, nil)

	waitCond(t, "R tracks all 4 channels", func() bool {
		v, ok := r.s.own.Inspect(sid)
		return ok && len(v.RunsIn) == 4
	})

	reqRaw, _ := json.Marshal(ownership.SyncOwnershipReq{
		Sessions: []ownership.SyncSessionItem{{
			Session:     sid,
			Seq:         100,
			Channels:    []ownership.Seat{{Channel: a.s.self + "/" + chA, Archived: false, JoinedAt: 1}},
			Recoverable: []string{},
		}},
	})
	respRaw, err := rmA.SyncOwnership(context.Background(), reqRaw)
	if err != nil {
		t.Fatal(err)
	}
	rawStr := string(respRaw)
	for _, want := range []string{chA, chShared} {
		if !strings.Contains(rawStr, want) {
			t.Fatalf("expected visible channel %q in peer response: %s", want, rawStr)
		}
	}
	for _, leak := range []string{chPriv, "secret-private-room", chC, "third-party-c-room"} {
		if strings.Contains(rawStr, leak) {
			t.Fatalf("peer response leaked %q: %s", leak, rawStr)
		}
	}
	var hs ownership.SyncOwnershipResp
	_ = json.Unmarshal(respRaw, &hs)
	if len(hs.Results) != 1 || hs.Results[0].View.OtherChannelsCount != 2 || !hs.Results[0].View.HasOtherActive {
		t.Fatalf("unexpected redacted view: %+v", hs)
	}

	// Forged foreign channel rejected.
	forgedCh, _ := json.Marshal(ownership.SyncSessionReq{
		Epoch:       hs.Epoch,
		Session:     sid,
		Seq:         101,
		Channels:    []ownership.Seat{{Channel: c.s.self + "/" + chC}},
		Recoverable: []string{},
	})
	fcRaw, _ := rmA.SyncSession(context.Background(), forgedCh)
	var fcResp ownership.SyncSessionResp
	_ = json.Unmarshal(fcRaw, &fcResp)
	if fcResp.Rejected == "" {
		t.Fatalf("expected foreign channel rejection, got %+v", fcResp)
	}

	// REAL unheld local agent session (NOT a channel ID!) rejected.
	unheldSID := addLocalAgent(t, r, chPriv, "Unheld")
	forgedSess, _ := json.Marshal(ownership.SyncSessionReq{
		Epoch:       hs.Epoch,
		Session:     unheldSID,
		Seq:         1,
		Channels:    []ownership.Seat{{Channel: a.s.self + "/" + chA}},
		Recoverable: []string{},
	})
	fsRaw, _ := rmA.SyncSession(context.Background(), forgedSess)
	var fsResp ownership.SyncSessionResp
	_ = json.Unmarshal(fsRaw, &fsResp)
	if fsResp.Rejected == "" {
		t.Fatalf("expected unheld real agent session rejection, got %+v", fsResp)
	}

	// REAL local agent session held by peer A, with createdBy naming unheldSID (NOT in A's channels) -> stripped to "".
	freshSID := addLocalAgent(t, r, chPriv, "Fresh")
	_ = r.s.st.Keep(heldKey(freshSID, a.s.self), session.HeldPeer)
	badCB, _ := json.Marshal(ownership.SyncSessionReq{
		Epoch:       hs.Epoch,
		Session:     freshSID,
		Seq:         1,
		Channels:    []ownership.Seat{{Channel: a.s.self + "/" + chA}},
		Recoverable: []string{},
		CreatedBy:   r.s.self + "/agent:" + unheldSID,
	})
	cbRaw, _ := rmA.SyncSession(context.Background(), badCB)
	var cbResp ownership.SyncSessionResp
	_ = json.Unmarshal(cbRaw, &cbResp)
	if cbResp.Rejected != "" {
		t.Fatalf("expected seat accepted with createdBy stripped, got %+v", cbResp)
	}
	fv, ok := r.s.own.Inspect(freshSID)
	if !ok || fv.CreatedBy != "" {
		t.Fatalf("expected stripped createdBy, got %+v", fv)
	}
}

// 6. Auto-restore bumps rev + restores home + pushes to peer (#3451 item 2),
// /clear preserves home (#3451 item 3), unmake leaves, atomic JoinWith rolls back,
// slow peer does not block channel archiving (#3451 item 5), and archived: list
// syncs into R's remote_recoverable_in (#3451 item 6).
func TestOwnershipAutoRestoreClearSlowPeerAndRecoverable(t *testing.T) {
	a, r := start(t), start(t)
	rm := pairLink(t, r, a)

	chR := makeChannel(t, r, "r-room")
	chA := makeChannel(t, a, "a-room")
	var ms api.ChannelMembers
	a.want(200, "web", "POST", "/v1/internal/channels/"+chA+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "Helper"}, &ms)
	sid := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "Helper" })].Session
	r.want(200, "web", "POST", "/v1/internal/channels/"+chR+"/members", api.NewMember{Session: sid}, nil)

	waitCond(t, "A gets initial snapshot", func() bool {
		snap, ok := a.s.own.FarSnapshot(sid)
		return ok && !snap.View.Archived
	})

	// Archive and auto-restore local session sid via store.Hide / store.Show ->
	// R bumps rev, restores home, AND pushes Archived=false to A (#3451 item 2).
	if err := r.s.st.Hide(string(api.AgentClaude), sid, 0, 0); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "A sees Archived=true", func() bool {
		snap, ok := a.s.own.FarSnapshot(sid)
		return ok && snap.View.Archived
	})
	// Wait for archive unseating on both nodes to finish before restoring (#4119).
	waitCond(t, "archive finished unseating on both nodes", func() bool {
		v, ok := r.s.own.Inspect(sid)
		return ok && v.Archived && v.Home == "" && !r.s.ch.In(chR, sid) && !a.s.ch.In(chA, sid)
	})
	snapArch, _ := a.s.own.FarSnapshot(sid)
	if _, err := r.s.st.Show(string(api.AgentClaude), sid); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "A sees auto-restored Archived=false with higher rev", func() bool {
		snap, ok := a.s.own.FarSnapshot(sid)
		return ok && !snap.View.Archived && snap.Rev > snapArch.Rev
	})
	vRest, _ := r.s.own.Inspect(sid)
	// Archiving sid unseats it from all channels
	// and clears home, so restoring leaves Archived=false and Home="".
	if vRest.Archived || vRest.Home != "" {
		t.Fatalf("expected restored agent with empty home on R, got %+v", vRest)
	}
	revRest := vRest.Rev
	// Duplicate Show does NOT flip marker or bump rev.
	if _, err := r.s.st.Show(string(api.AgentClaude), sid); err != nil {
		t.Fatal(err)
	}
	if vDup, _ := r.s.own.Inspect(sid); vDup.Rev != revRest {
		t.Fatalf("duplicate Show bumped rev %d -> %d", revRest, vDup.Rev)
	}

	// Recoverable list synced from A's archived: table and via keepArchived (#3451 item 6).
	member := r.s.self + "/agent:" + sid
	if err := a.s.st.Keep(archivedKey(chA, member), `{"at":1,"nick":"Helper"}`); err != nil {
		t.Fatal(err)
	}
	if err := a.s.own.OnFarRecoverableChanged(context.Background(), sid); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "R records remote_recoverable_in", func() bool {
		v, ok := r.s.own.Inspect(sid)
		return ok && slices.Contains(v.RecoverableIn, a.s.self+"/"+chA)
	})
	// Clearing archived: removes it from R's remote_recoverable_in.
	if err := a.s.st.Keep(archivedKey(chA, member), ""); err != nil {
		t.Fatal(err)
	}
	if err := a.s.own.OnFarRecoverableChanged(context.Background(), sid); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "R clears remote_recoverable_in", func() bool {
		v, ok := r.s.own.Inspect(sid)
		return ok && !slices.Contains(v.RecoverableIn, a.s.self+"/"+chA)
	})

	// /clear sequence (BeginClear -> SetArchived -> Moved -> EndClear) preserves exact home (#3451 item 3).
	chC1 := makeChannel(t, r, "clear-room-1")
	chC2 := makeChannel(t, r, "clear-room-2")
	oldSID := addLocalAgent(t, r, chC1, "Old")
	r.want(200, "web", "POST", "/v1/internal/channels/"+chC2+"/members", api.NewMember{Session: oldSID}, nil)
	beforeClear, _ := r.s.own.Inspect(oldSID)
	if beforeClear.Home != r.s.self+"/"+chC1 {
		t.Fatalf("expected home=%s/%s, got %+v", r.s.self, chC1, beforeClear)
	}
	r.s.st.BeginClear(oldSID)
	if err := r.s.st.Hide(string(api.AgentClaude), oldSID, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := r.s.ch.Moved(oldSID, "next-cleared-sid"); err != nil {
		t.Fatal(err)
	}
	r.s.st.EndClear(oldSID)
	afterClear, ok := r.s.own.Inspect("next-cleared-sid")
	if !ok || !afterClear.ForChannel || afterClear.Home != beforeClear.Home {
		t.Fatalf("/clear lost home: got %+v want %s", afterClear, beforeClear.Home)
	}

	// Atomic JoinWith failure leaves zero session_ownership row.
	boom := errors.New("boom")
	_, err := r.s.ch.JoinWith(chR, "ghost-sid", nil, "", false, func(tx *sql.Tx) error {
		if err := r.s.st.InsertNewOwnershipTx(tx, "ghost-sid", r.s.self+"/"+chR, ""); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("expected boom, got %v", err)
	}
	if _, ok, _ := r.s.st.GetOwnership("ghost-sid"); ok {
		t.Fatal("failed JoinWith persisted ownership row")
	}

	// Channel unmake (ch.Remove) updates ownership.
	if err := r.s.ch.Remove(chC2); err != nil {
		t.Fatal(err)
	}
	if vGone, ok := r.s.own.Inspect("next-cleared-sid"); !ok || slices.ContainsFunc(vGone.RunsIn, func(s ownership.Seat) bool { return s.Channel == r.s.self+"/"+chC2 }) {
		t.Fatalf("expected chC2 removed after unmake, got %+v", vGone)
	}

	// Slow peer does NOT block OnChannelArchived (#3451 item 5) AND concurrent joins
	// queued while syncing are ALL eventually delivered (#3468 item 1).
	var slowCalls atomic.Int32
	firstStarted := make(chan struct{}, 1)
	slowHost := &slowTestHost{
		NodeID:    "NODEA",
		Agents:    []string{"f1", "f2", "f3"},
		Far:       "NODER",
		Delay:     1 * time.Second,
		Calls:     &slowCalls,
		FirstHit:  firstStarted,
		Delivered: make(map[string]ownership.SyncSessionReq),
	}
	slowSt, err := store.Open(filepath.Join(t.TempDir(), "slow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer slowSt.Close()
	slowSvc := ownership.New(ownershipStore{st: slowSt}, slowHost)
	defer slowSvc.Close()
	if err := slowSvc.OnPeerConnected(context.Background(), "NODER"); err != nil {
		t.Fatal(err)
	}
	// Trigger f1, wait until first SendSyncSession is in flight, then enqueue f2 and f3.
	slowHost.setChan("f1", "ch-a")
	if err := slowSvc.OnJoined(context.Background(), "f1", "ch-a"); err != nil {
		t.Fatal(err)
	}
	<-firstStarted
	for _, fid := range []string{"f2", "f3"} {
		slowHost.setChan(fid, "ch-a")
		if err := slowSvc.OnJoined(context.Background(), fid, "ch-a"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)
	}
	waitCond(t, "slow peer receives all 3 agents and clears dirty", func() bool {
		dirty, err := slowSt.FarDirty("NODER")
		return err == nil && len(dirty) == 0 &&
			slowHost.hasDelivered("f1", "NODEA/ch-a") &&
			slowHost.hasDelivered("f2", "NODEA/ch-a") &&
			slowHost.hasDelivered("f3", "NODEA/ch-a")
	})
	startAt := time.Now()
	if err := slowSvc.ArchiveChannels(context.Background(), []string{"slow-ch"}, true); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(startAt); elapsed > 500*time.Millisecond {
		t.Fatalf("OnChannelArchived blocked on slow peer for %v", elapsed)
	}

	// Pre-upgrade archived remote agent with drove: only (no held:) can sync
	// RecoverableIn into R, while active Channels from that peer are rejected (#3468 item 2).
	droveSID := addLocalAgent(t, r, chC1, "DroveOnly")
	if err := r.s.st.Hide(string(api.AgentClaude), droveSID, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := r.s.st.Keep("drove:"+droveSID+"/"+a.s.self, "1"); err != nil {
		t.Fatal(err)
	}
	droveMember := r.s.self + "/agent:" + droveSID
	if err := a.s.st.Keep(archivedKey(chA, droveMember), `{"at":1,"nick":"DroveOnly"}`); err != nil {
		t.Fatal(err)
	}
	// Active seat reported by drove:-only peer must be rejected.
	dHS, _ := json.Marshal(ownership.SyncOwnershipReq{Sessions: nil})
	dHSRaw, err := rm.SyncOwnership(context.Background(), dHS)
	if err != nil {
		t.Fatal(err)
	}
	var dHSResp ownership.SyncOwnershipResp
	_ = json.Unmarshal(dHSRaw, &dHSResp)
	badActive, _ := json.Marshal(ownership.SyncSessionReq{
		Epoch:       dHSResp.Epoch,
		Session:     droveSID,
		Seq:         1,
		Channels:    []ownership.Seat{{Channel: a.s.self + "/" + chA}},
		Recoverable: []string{a.s.self + "/" + chA},
	})
	badRaw, _ := rm.SyncSession(context.Background(), badActive)
	var badResp ownership.SyncSessionResp
	_ = json.Unmarshal(badRaw, &badResp)
	if badResp.Rejected == "" {
		t.Fatalf("expected active channel from drove:-only peer to be rejected, got %+v", badResp)
	}
	// Recoverable-only report from drove:-only peer succeeds and leaves runsIn/home untouched.
	waitCond(t, "droveSID unseated after Hide", func() bool { return !r.s.ch.In(chC1, droveSID) })
	beforeDrove, _ := r.s.own.Inspect(droveSID)
	okRecov, _ := json.Marshal(ownership.SyncSessionReq{
		Epoch:       dHSResp.Epoch,
		Session:     droveSID,
		Seq:         2,
		Channels:    []ownership.Seat{},
		Recoverable: []string{a.s.self + "/" + chA},
	})
	okRaw, err := rm.SyncSession(context.Background(), okRecov)
	if err != nil {
		t.Fatal(err)
	}
	var okResp ownership.SyncSessionResp
	_ = json.Unmarshal(okRaw, &okResp)
	if okResp.Rejected != "" {
		t.Fatalf("expected drove:-only recoverable report accepted, got %+v", okResp)
	}
	afterDrove, ok := r.s.own.Inspect(droveSID)
	if !ok || !slices.Contains(afterDrove.RecoverableIn, a.s.self+"/"+chA) ||
		len(afterDrove.RunsIn) != len(beforeDrove.RunsIn) || afterDrove.Home != beforeDrove.Home {
		t.Fatalf("unexpected drove:-only state: before=%+v after=%+v", beforeDrove, afterDrove)
	}

	// Peer-created agent also seated in a local channel keeps provisional "<A>/*" home
	// after backfill, settles onto A's CreatedChannel on first reconcile, and does NOT
	// revert after home transfers to local chR (#3468 item 3).
	chLocal := makeChannel(t, r, "local-co")
	peerSID := "peer-created-co-sid"
	if err := r.s.st.PutChannelMember(store.ChannelMember{Channel: chLocal, Member: r.s.self + "/agent:" + peerSID, Joined: 50}); err != nil {
		t.Fatal(err)
	}
	if err := r.s.st.Keep(heldKey(peerSID, a.s.self), session.HeldPeer); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.st.Show(string(api.AgentClaude), peerSID); err != nil {
		t.Fatal(err)
	}
	bfOut, err := r.s.computeOwnershipBackfill()
	if err != nil {
		t.Fatal(err)
	}
	var bfRec store.OwnershipRecord
	var foundBF bool
	for _, rec := range bfOut.Records {
		if rec.Session == peerSID {
			bfRec = toStoreRecord(rec)
			foundBF = true
		}
	}
	if !foundBF || bfRec.Home != a.s.self+"/*" {
		t.Fatalf("expected provisional home %s/*, found=%v rec=%+v", a.s.self, foundBF, bfRec)
	}
	if err := r.s.st.PutOwnership(bfRec); err != nil {
		t.Fatal(err)
	}
	firstSync, _ := json.Marshal(ownership.SyncOwnershipReq{
		Sessions: []ownership.SyncSessionItem{{
			Session:        peerSID,
			Seq:            1,
			Channels:       []ownership.Seat{{Channel: a.s.self + "/" + chA, Archived: false, JoinedAt: 200}},
			Recoverable:    []string{},
			CreatedChannel: a.s.self + "/" + chA,
		}},
	})
	fsRaw, err := rm.SyncOwnership(context.Background(), firstSync)
	if err != nil {
		t.Fatal(err)
	}
	var fsResp ownership.SyncOwnershipResp
	_ = json.Unmarshal(fsRaw, &fsResp)
	if vSettled, _ := r.s.own.Inspect(peerSID); vSettled.Home != a.s.self+"/"+chA {
		t.Fatalf("expected home settled to createdChannel %s/%s, got %+v", a.s.self, chA, vSettled)
	}
	// Archiving chA transfers home to local chLocal.
	archSync, _ := json.Marshal(ownership.SyncSessionReq{
		Epoch:          fsResp.Epoch,
		Session:        peerSID,
		Seq:            2,
		Channels:       []ownership.Seat{{Channel: a.s.self + "/" + chA, Archived: true, JoinedAt: 200}},
		Recoverable:    []string{},
		CreatedChannel: a.s.self + "/" + chA,
	})
	if _, err := rm.SyncSession(context.Background(), archSync); err != nil {
		t.Fatal(err)
	}
	if vMoved, _ := r.s.own.Inspect(peerSID); vMoved.Home != r.s.self+"/"+chLocal {
		t.Fatalf("expected home transferred to %s/%s, got %+v", r.s.self, chLocal, vMoved)
	}
	// Reconnecting with unarchived chA and CreatedChannel must NOT revert home from chLocal.
	reconnSync, _ := json.Marshal(ownership.SyncOwnershipReq{
		Sessions: []ownership.SyncSessionItem{{
			Session:        peerSID,
			Seq:            3,
			Channels:       []ownership.Seat{{Channel: a.s.self + "/" + chA, Archived: false, JoinedAt: 200}},
			Recoverable:    []string{},
			CreatedChannel: a.s.self + "/" + chA,
		}},
	})
	if _, err := rm.SyncOwnership(context.Background(), reconnSync); err != nil {
		t.Fatal(err)
	}
	if vNoRevert, _ := r.s.own.Inspect(peerSID); vNoRevert.Home != r.s.self+"/"+chLocal {
		t.Fatalf("home reverted to createdChannel after concrete assignment: got %+v", vNoRevert)
	}

	// #3507: Dropping peer hold removes "<A>/*" from RunsIn without wiping RecoverableIn.
	peerLink, ok := r.s.links.ByApp(a.s.self)
	if !ok {
		t.Fatalf("missing link for peer %s on R", a.s.self)
	}
	// Case 1: old A removes A-created agent still seated in R's channel (and preserves RecoverableIn).
	oldPeerSID := addLocalAgent(t, r, chLocal, "OldPeerDrop")
	if err := r.s.st.Keep(heldKey(oldPeerSID, a.s.self), session.HeldPeer); err != nil {
		t.Fatal(err)
	}
	if err := r.s.st.PutOwnership(store.OwnershipRecord{
		Session:             oldPeerSID,
		ForChannel:          true,
		Home:                a.s.self + "/*",
		RemoteRunsIn:        []store.OwnershipSeat{{Channel: a.s.self + "/*", JoinedAt: 1}},
		RemoteRecoverableIn: []string{a.s.self + "/" + chA},
		Rev:                 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := (linkPeer{s: r.s, l: peerLink}).Close(context.Background(), oldPeerSID); err != nil {
		t.Fatal(err)
	}
	vOldPeer, ok := r.s.own.Inspect(oldPeerSID)
	if !ok || vOldPeer.Home != r.s.self+"/"+chLocal ||
		slices.ContainsFunc(vOldPeer.RunsIn, func(s ownership.Seat) bool { return strings.HasPrefix(s.Channel, a.s.self+"/") }) ||
		!slices.Contains(vOldPeer.RecoverableIn, a.s.self+"/"+chA) {
		t.Fatalf("case 1 unexpected state after Close: %+v", vOldPeer)
	}

	// Case 2: old A removes R-created agent (held=own); "<A>/*" cleared even after R removes & archives.
	ownDropSID := addLocalAgent(t, r, chLocal, "OwnPeerDrop")
	if err := r.s.st.Keep(heldKey(ownDropSID, a.s.self), session.HeldOwn); err != nil {
		t.Fatal(err)
	}
	if err := r.s.own.RecordPeerHold(ownDropSID, a.s.self, false); err != nil {
		t.Fatal(err)
	}
	if vBefore, _ := r.s.own.Inspect(ownDropSID); !slices.ContainsFunc(vBefore.RunsIn, func(s ownership.Seat) bool { return s.Channel == a.s.self+"/*" }) {
		t.Fatalf("expected <A>/* seat before Close, got %+v", vBefore)
	}
	if err := (linkPeer{s: r.s, l: peerLink}).Close(context.Background(), ownDropSID); err != nil {
		t.Fatal(err)
	}
	if vAfterClose, _ := r.s.own.Inspect(ownDropSID); slices.ContainsFunc(vAfterClose.RunsIn, func(s ownership.Seat) bool { return strings.HasPrefix(s.Channel, a.s.self+"/") }) {
		t.Fatalf("case 2 <A>/* remained after Close(own): %+v", vAfterClose)
	}
	if err := r.s.ch.Leave(chLocal, r.s.self+"/agent:"+ownDropSID); err != nil {
		t.Fatal(err)
	}
	if err := r.s.st.Hide(string(api.AgentClaude), ownDropSID, 0, 0); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "case 2 empty runsIn and home after R leave+archive", func() bool {
		vFinal, ok := r.s.own.Inspect(ownDropSID)
		return ok && len(vFinal.RunsIn) == 0 && vFinal.Home == ""
	})

	// Case 3: both new; R's agent tries to join A's unshared channel and gets 403 -> "<A>/*" undone.
	privADir := filepath.Join(a.work, "priv-a")
	_ = os.MkdirAll(privADir, 0o700)
	var chPrivAObj satori.Channel
	a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]string{"name": "priv-a"}, "_data": map[string]string{"cwd": atHost(privADir)}}, &chPrivAObj)
	deniedSID := addLocalAgent(t, r, chLocal, "DeniedJoin")
	vDeniedBefore, ok := r.s.own.Inspect(deniedSID)
	if !ok {
		t.Fatalf("case 3 missing initial ownership row for %s", deniedSID)
	}
	var rawErr string
	if code := r.do("agent-in:"+deniedSID, "POST", "/v1/internal/channels/"+url.PathEscape(a.s.self+"/"+chPrivAObj.ID)+"/members", api.NewMember{Session: deniedSID}, &rawErr); code != 403 {
		t.Fatalf("case 3 expected 403, got %d: %s", code, rawErr)
	}
	if r.s.heldBy(a.s.self, deniedSID) {
		t.Fatalf("case 3 expected held: undone for %s", deniedSID)
	}
	if vDenied, ok := r.s.own.Inspect(deniedSID); !ok || vDenied.Rev <= vDeniedBefore.Rev ||
		slices.ContainsFunc(vDenied.RunsIn, func(s ownership.Seat) bool { return strings.HasPrefix(s.Channel, a.s.self+"/") }) {
		t.Fatalf("case 3 unexpected state after 403 join refusal: ok=%v before=%+v after=%+v", ok, vDeniedBefore, vDenied)
	}

	// #3535/#3537 item 1: archiving/restoring channels via real HTTP immediately updates ownership.
	cr := makeChannel(t, r, "arch-cr")
	cr2 := makeChannel(t, r, "arch-cr2")
	localArchSID := addLocalAgent(t, r, cr, "Mover")
	r.want(200, "web", "POST", "/v1/internal/channels/"+cr2+"/members", api.NewMember{Session: localArchSID}, nil)
	archOn, archOff := true, false
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{cr}, Archived: &archOn}, nil)
	if v, ok := r.s.own.Inspect(localArchSID); !ok || v.Home != r.s.self+"/"+cr2 {
		t.Fatalf("expected immediate home transfer %s/%s after archiving cr, got ok=%v view=%+v", r.s.self, cr2, ok, v)
	}
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{cr}, Archived: &archOff}, nil)
	// Remote channel transfer via real HTTP: created in chA, also in cr -> archive chA transfers home to cr.
	var farMS api.ChannelMembers
	a.want(200, "web", "POST", "/v1/internal/channels/"+chA+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "FarMover"}, &farMS)
	farMoverSID := farMS.Members[slices.IndexFunc(farMS.Members, func(m api.ChannelMember) bool { return m.Nick == "FarMover" })].Session
	r.want(200, "web", "POST", "/v1/internal/channels/"+cr+"/members", api.NewMember{Session: farMoverSID}, nil)
	waitCond(t, "R records FarMover home at chA", func() bool {
		v, ok := r.s.own.Inspect(farMoverSID)
		return ok && v.Home == a.s.self+"/"+chA
	})
	a.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chA}, Archived: &archOn}, nil)
	waitCond(t, "R transfers FarMover home to cr after chA archived", func() bool {
		v, ok := r.s.own.Inspect(farMoverSID)
		return ok && v.Home == r.s.self+"/"+cr
	})
	a.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chA}, Archived: &archOff}, nil)

	// #3535/#3537 item 2: old peer "<A>/*" stays on original channel restore; once peer upgrades,
	// choose strictly within A's unarchived channels (CreatedChannel first, else earliest joinedAt,
	// else fall through to normal rules when all of A's channels are archived).
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{cr}, Archived: &archOn}, nil)
	// Subcase 2a: earliest joinedAt among A's channels beats restored SpawnedChannel cr.
	chOrig := makeChannel(t, r, "orig-r")
	oldHoldSID := addLocalAgent(t, r, chOrig, "OldHold")
	if err := r.s.st.Keep(heldKey(oldHoldSID, a.s.self), session.HeldPeer); err != nil {
		t.Fatal(err)
	}
	if err := r.s.own.RecordPeerHold(oldHoldSID, a.s.self, true); err != nil {
		t.Fatal(err)
	}
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chOrig}, Archived: &archOn}, nil)
	if v, ok := r.s.own.Inspect(oldHoldSID); !ok || v.Home != a.s.self+"/*" {
		t.Fatalf("expected home transferred to %s/*, got ok=%v view=%+v", a.s.self, ok, v)
	}
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chOrig}, Archived: &archOff}, nil)
	if v, ok := r.s.own.Inspect(oldHoldSID); !ok || v.Home != a.s.self+"/*" {
		t.Fatalf("restoring chOrig stole home from %s/*: got %+v", a.s.self, v)
	}
	upgradeEarliest, _ := json.Marshal(ownership.SyncOwnershipReq{
		Sessions: []ownership.SyncSessionItem{{
			Session: oldHoldSID,
			Seq:     1,
			Channels: []ownership.Seat{
				{Channel: a.s.self + "/late", Archived: false, JoinedAt: 500},
				{Channel: a.s.self + "/early", Archived: false, JoinedAt: 400},
			},
			Recoverable: []string{},
		}},
	})
	if _, err := rm.SyncOwnership(context.Background(), upgradeEarliest); err != nil {
		t.Fatal(err)
	}
	if v, ok := r.s.own.Inspect(oldHoldSID); !ok || v.Home != a.s.self+"/early" {
		t.Fatalf("expected upgraded peer earliest channel %s/early, got %+v", a.s.self, v)
	}
	// Subcase 2b: CreatedChannel wins over earliest joinedAt among A's channels.
	createdSID := addLocalAgent(t, r, chOrig, "OldHoldCreated")
	if err := r.s.st.Keep(heldKey(createdSID, a.s.self), session.HeldPeer); err != nil {
		t.Fatal(err)
	}
	if err := r.s.own.RecordPeerHold(createdSID, a.s.self, true); err != nil {
		t.Fatal(err)
	}
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chOrig}, Archived: &archOn}, nil)
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chOrig}, Archived: &archOff}, nil)
	upgradeCreated, _ := json.Marshal(ownership.SyncOwnershipReq{
		Sessions: []ownership.SyncSessionItem{{
			Session: createdSID,
			Seq:     1,
			Channels: []ownership.Seat{
				{Channel: a.s.self + "/early", Archived: false, JoinedAt: 100},
				{Channel: a.s.self + "/created", Archived: false, JoinedAt: 200},
			},
			CreatedChannel: a.s.self + "/created",
			Recoverable:    []string{},
		}},
	})
	if _, err := rm.SyncOwnership(context.Background(), upgradeCreated); err != nil {
		t.Fatal(err)
	}
	if v, ok := r.s.own.Inspect(createdSID); !ok || v.Home != a.s.self+"/created" {
		t.Fatalf("expected CreatedChannel %s/created, got %+v", a.s.self, v)
	}
	// Subcase 2c: peer upgrades with all channels archived -> falls through to restored chOrig.
	fallSID := addLocalAgent(t, r, chOrig, "OldHoldFall")
	if err := r.s.st.Keep(heldKey(fallSID, a.s.self), session.HeldPeer); err != nil {
		t.Fatal(err)
	}
	if err := r.s.own.RecordPeerHold(fallSID, a.s.self, true); err != nil {
		t.Fatal(err)
	}
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chOrig}, Archived: &archOn}, nil)
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chOrig}, Archived: &archOff}, nil)
	upgradeArchived, _ := json.Marshal(ownership.SyncOwnershipReq{
		Sessions: []ownership.SyncSessionItem{{
			Session:     fallSID,
			Seq:         1,
			Channels:    []ownership.Seat{{Channel: a.s.self + "/gone", Archived: true, JoinedAt: 100}},
			Recoverable: []string{},
		}},
	})
	if _, err := rm.SyncOwnership(context.Background(), upgradeArchived); err != nil {
		t.Fatal(err)
	}
	if v, ok := r.s.own.Inspect(fallSID); !ok || v.Home != r.s.self+"/"+chOrig {
		t.Fatalf("expected fallthrough to %s/%s when peer has no unarchived channels, got %+v", r.s.self, chOrig, v)
	}

	// #3535/#3537 item 3: stalled R->A PushOwnership does not block local mutations,
	// and once unblocked peer ends at the latest rev without older pushes overwriting newer.
	pushHit := make(chan struct{}, 1)
	pushBlock := make(chan struct{})
	var pushCalls atomic.Int32
	pushHost := &slowTestHost{
		NodeID:    "NODER",
		Agents:    []string{"p1"},
		Far:       "",
		Delay:     10 * time.Millisecond,
		Calls:     &pushCalls,
		Delivered: make(map[string]ownership.SyncSessionReq),
		PushHit:   pushHit,
		PushBlock: pushBlock,
	}
	pushSt, err := store.Open(filepath.Join(t.TempDir(), "push.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer pushSt.Close()
	pushSvc := ownership.New(ownershipStore{st: pushSt}, pushHost)
	defer pushSvc.Close()
	pushHost.setChan("p1", "c1")
	if err := pushSvc.RecordPeerHold("p1", "NODEA", true); err != nil {
		t.Fatal(err)
	}
	<-pushHit
	tPush := time.Now()
	if err := pushSvc.OnArchived(context.Background(), "p1", true); err != nil {
		t.Fatal(err)
	}
	if err := pushSvc.OnArchived(context.Background(), "p1", false); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(tPush); elapsed > 500*time.Millisecond {
		t.Fatalf("mutations blocked on stalled PushOwnership for %v", elapsed)
	}
	close(pushBlock)
	wantRec, _, _ := pushSt.GetOwnership("p1")
	waitCond(t, "peer receives latest push rev", func() bool {
		ps := pushHost.getPushes()
		return len(ps) >= 2 && ps[len(ps)-1].Rev == wantRec.Rev && !ps[len(ps)-1].View.Archived
	})
	for i := 1; i < len(pushHost.getPushes()); i++ {
		ps := pushHost.getPushes()
		if ps[i].Rev < ps[i-1].Rev {
			t.Fatalf("out-of-order pushes: %+v", ps)
		}
	}
	_ = sessions.ErrOffline
}

type slowTestHost struct {
	NodeID    string
	Agents    []string
	Far       string
	Delay     time.Duration
	Calls     *atomic.Int32
	FirstHit  chan struct{}
	PushHit   chan struct{}
	PushBlock chan struct{}
	mu        sync.Mutex
	Seats     map[string][]ownership.Seat
	Delivered map[string]ownership.SyncSessionReq
	Pushes    []ownership.OwnershipPush
}

func (h *slowTestHost) getPushes() []ownership.OwnershipPush {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.Pushes)
}

func (h *slowTestHost) setChan(sid, ch string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.Seats == nil {
		h.Seats = make(map[string][]ownership.Seat)
	}
	h.Seats[sid] = []ownership.Seat{{Channel: h.NodeID + "/" + ch, JoinedAt: time.Now().UnixMilli()}}
}

func (h *slowTestHost) hasDelivered(sid, ch string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	req, ok := h.Delivered[sid]
	if !ok {
		return false
	}
	return slices.ContainsFunc(req.Channels, func(s ownership.Seat) bool { return s.Channel == ch })
}

func (h *slowTestHost) Node() string { return h.NodeID }
func (h *slowTestHost) Now() int64   { return time.Now().UnixMilli() }
func (h *slowTestHost) LocalChannels(sid string) ([]ownership.Seat, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.Seats[sid]), nil
}
func (h *slowTestHost) AllLocalSeats() (map[string][]ownership.Seat, map[string]bool, error) {
	return nil, nil, nil
}
func (h *slowTestHost) LocalArchivedChannels(string) ([]string, error)       { return nil, nil }
func (h *slowTestHost) AllLocalSeatedAgents() ([]string, error)              { return h.Agents, nil }
func (h *slowTestHost) LocalSessions() ([]ownership.LocalSessionInfo, error) { return nil, nil }
func (h *slowTestHost) ChannelAgents(string) []string                        { return h.Agents }
func (h *slowTestHost) FarApp(string) string                                 { return h.Far }
func (h *slowTestHost) FarSessionsOf(string) ([]string, error)               { return h.Agents, nil }
func (h *slowTestHost) SessionExists(string) (bool, bool, error)             { return false, false, nil }
func (h *slowTestHost) PeerOnline(string) bool                               { return true }
func (h *slowTestHost) PeerSupportsOwnership(string) bool                    { return true }
func (h *slowTestHost) PeerHolds(string, string) (bool, bool)                { return true, true }
func (h *slowTestHost) PeersHolding(string) ([]string, error)                { return []string{"NODEA"}, nil }
func (h *slowTestHost) ChannelSharedWithPeer(string, string) bool            { return false }
func (h *slowTestHost) SendSyncOwnership(ctx context.Context, _ string, _ []byte) ([]byte, error) {
	h.Calls.Add(1)
	return json.Marshal(ownership.SyncOwnershipResp{Epoch: 1})
}
func (h *slowTestHost) SendSyncSession(ctx context.Context, _ string, raw []byte) ([]byte, error) {
	h.Calls.Add(1)
	var req ownership.SyncSessionReq
	_ = json.Unmarshal(raw, &req)
	select {
	case h.FirstHit <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(h.Delay):
	}
	h.mu.Lock()
	h.Delivered[req.Session] = req
	h.mu.Unlock()
	return json.Marshal(ownership.SyncSessionResp{Session: req.Session, AckSeq: req.Seq, Rev: 1})
}
func (h *slowTestHost) PushOwnership(ctx context.Context, _ string, raw []byte) error {
	if h.PushBlock != nil {
		select {
		case h.PushHit <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-h.PushBlock:
		}
	}
	var msg ownership.OwnershipPush
	if json.Unmarshal(raw, &msg) == nil {
		h.mu.Lock()
		h.Pushes = append(h.Pushes, msg)
		h.mu.Unlock()
	}
	return nil
}
func (h *slowTestHost) LegacyFacts(string) (ownership.LegacyFacts, error) {
	return ownership.LegacyFacts{}, nil
}
func (h *slowTestHost) ArchiveOwned(context.Context, []string, func(string) bool) error { return nil }
func (h *slowTestHost) IsWorking(string) bool                                           { return false }
func (h *slowTestHost) PeerJoining(string, string) bool                                 { return false }
func (h *slowTestHost) OnOwnerCleared(string, string)                                   {}
func (h *slowTestHost) ClearedTo(string) string                                         { return "" }
func (h *slowTestHost) OnOwnerArchived(string)                                          {}
func (h *slowTestHost) Logf(string, ...any)                                             {}

// Ownership acceptance: A->B->C chained archive, non-home restore, plain leave vs
// whole-archive (?archive=1, 403/409, otherChannelsCount, leave announcements),
// managed agents list local-only + Problem 4 restore/bring-back, Problem 11
// OwnerArchived, cross-node ArchiveFromHome, offline home-channel archive
// reconcile, and cwd follow following transferred home.
func TestOwnershipPhase3Acceptance(t *testing.T) {
	a, r := start(t), start(t)
	rm := pairLink(t, r, a)
	archOn, archOff := true, false

	// 1. A -> B -> C chained archive (local) + restore A does not steal home.
	chA1 := makeChannel(t, r, "chain-a")
	chB1 := makeChannel(t, r, "chain-b")
	chC1 := makeChannel(t, r, "chain-c")
	sid := addLocalAgent(t, r, chA1, "Chainer")
	r.want(200, "web", "POST", "/v1/internal/channels/"+chB1+"/members", api.NewMember{Session: sid}, nil)
	r.want(200, "web", "POST", "/v1/internal/channels/"+chC1+"/members", api.NewMember{Session: sid}, nil)
	if v, ok := r.s.own.Inspect(sid); !ok || v.Home != r.s.self+"/"+chA1 {
		t.Fatalf("expected initial home chA1, got %+v", v)
	}
	// Archiving non-home chC1 does not transfer home or archive agent.
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chC1}, Archived: &archOn}, nil)
	if v, ok := r.s.own.Inspect(sid); !ok || v.Home != r.s.self+"/"+chA1 || v.Archived {
		t.Fatalf("archiving non-home changed home or archived: %+v", v)
	}
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chC1}, Archived: &archOff}, nil)
	// Archiving chA1 transfers home to earliest remaining unarchived seat chB1.
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chA1}, Archived: &archOn}, nil)
	if v, ok := r.s.own.Inspect(sid); !ok || v.Home != r.s.self+"/"+chB1 || v.Archived {
		t.Fatalf("expected home transferred to chB1, got %+v", v)
	}
	// Restoring chA1 does NOT steal home back from chB1.
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chA1}, Archived: &archOff}, nil)
	if v, ok := r.s.own.Inspect(sid); !ok || v.Home != r.s.self+"/"+chB1 {
		t.Fatalf("restoring chA1 stole home: %+v", v)
	}
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chA1}, Archived: &archOn}, nil)
	// Archiving chB1 transfers home to chC1.
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chB1}, Archived: &archOn}, nil)
	if v, ok := r.s.own.Inspect(sid); !ok || v.Home != r.s.self+"/"+chC1 || v.Archived {
		t.Fatalf("expected home transferred to chC1, got %+v", v)
	}
	// Archiving last unarchived home chC1 stops & archives sid and moves all 3 into archived:.
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chC1}, Archived: &archOn}, nil)
	if v, ok := r.s.own.Inspect(sid); !ok || !v.Archived || v.Home != "" {
		t.Fatalf("expected agent archived after chC1 archived, got %+v", v)
	}
	for _, ch := range []string{chA1, chB1, chC1} {
		if r.s.ch.In(ch, sid) {
			t.Fatalf("expected %s removed from %s", sid, ch)
		}
		if r.s.st.Kept(archivedKey(ch, r.s.self+"/agent:"+sid)) == "" {
			t.Fatalf("expected %s in archived list of %s", sid, ch)
		}
	}

	// 2. Problem 4: restore from sidebar Archive (/internal/agents/archive) keeps sid in archivedOf(chC1),
	// and bringing back from chC1 makes chC1 the new home.
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chC1}, Archived: &archOff}, nil)
	r.want(200, "web", "POST", "/v1/internal/agents/archive", api.ArchiveAgents{Sessions: []string{sid}, Archived: &archOff}, nil)
	if v, ok := r.s.own.Inspect(sid); !ok || v.Archived || v.Home != "" {
		t.Fatalf("expected unarchived with empty home after archive restore, got %+v", v)
	}
	if !slices.ContainsFunc(r.s.archivedOf(chC1), func(m api.ChannelMember) bool { return m.Session == sid }) {
		t.Fatalf("Problem 4: restored agent disappeared from archivedOf(chC1)")
	}
	r.want(200, "web", "POST", "/v1/internal/channels/"+chC1+"/archived/"+url.PathEscape(r.s.self+"/agent:"+sid), nil, nil)
	if v, ok := r.s.own.Inspect(sid); !ok || v.Home != r.s.self+"/"+chC1 {
		t.Fatalf("expected brought-back chC1 to become home, got %+v", v)
	}

	// 3. Plain leave transfers home; ?archive=1 refuses non-home (403) & stale rev (409),
	// succeeds from home, announces in other unarchived channels, and does not archive empty channels.
	chD1 := makeChannel(t, r, "leave-d")
	chE1 := makeChannel(t, r, "leave-e")
	lSID := addLocalAgent(t, r, chD1, "Leaver")
	r.want(200, "web", "POST", "/v1/internal/channels/"+chE1+"/members", api.NewMember{Session: lSID}, nil)
	memberL := url.PathEscape(r.s.self + "/agent:" + lSID)
	// Non-home ?archive=1 -> 403.
	var raw string
	if code := r.do("web", "DELETE", "/v1/internal/channels/"+chE1+"/members/"+memberL+"?archive=1", nil, &raw); code != 403 {
		t.Fatalf("expected 403 archiving from non-home, got %d: %s", code, raw)
	}
	// Stale expectedRev on home -> 409.
	if code := r.do("web", "DELETE", "/v1/internal/channels/"+chD1+"/members/"+memberL+"?archive=1&expectedRev=999", nil, &raw); code != 409 {
		t.Fatalf("expected 409 for stale expectedRev, got %d: %s", code, raw)
	}
	// Plain leave from home chD1 transfers home to chE1 without archiving.
	r.want(200, "web", "DELETE", "/v1/internal/channels/"+chD1+"/members/"+memberL, nil, nil)
	if v, ok := r.s.own.Inspect(lSID); !ok || v.Archived || v.Home != r.s.self+"/"+chE1 {
		t.Fatalf("expected plain leave to transfer home to chE1, got %+v", v)
	}
	// Whole-archive from home chE1 (joined into chF1 too) removes from both and keeps chF1 unarchived.
	chF1 := makeChannel(t, r, "leave-f")
	r.want(200, "web", "POST", "/v1/internal/channels/"+chF1+"/members", api.NewMember{Session: lSID}, nil)
	vBeforeArch, _ := r.s.own.Inspect(lSID)
	r.want(200, "web", "DELETE", "/v1/internal/channels/"+chE1+"/members/"+memberL+"?archive=1&expectedRev="+strconv.FormatInt(vBeforeArch.Rev, 10), nil, nil)
	if v, ok := r.s.own.Inspect(lSID); !ok || !v.Archived || v.Home != "" {
		t.Fatalf("expected whole-archive from home chE1, got %+v", v)
	}
	if r.s.ch.In(chF1, lSID) {
		t.Fatalf("expected lSID removed from chF1 after whole-archive")
	}
	if vis, _ := r.s.st.Visibility(); !vis.Shown("", chF1) {
		t.Fatalf("expected chF1 to remain unarchived after whole-archive")
	}

	// 4. Guest multi-channel gating & otherChannelsCount (including archived-but-seated channels).
	// Verify CheckArchiveFromHome refuses !allowShared and guest-held parent agent when otherActive > 0.
	chG1 := makeChannel(t, r, "gate-g")
	chH1 := makeChannel(t, r, "gate-h")
	gSID := addLocalAgent(t, r, chG1, "Gated")
	r.want(200, "web", "POST", "/v1/internal/channels/"+chH1+"/members", api.NewMember{Session: gSID}, nil)
	if _, err := r.s.own.CheckArchiveFromHome(gSID, r.s.self+"/"+chG1, 0, false, "", false); !errors.Is(err, ownership.ErrHasOtherActive) {
		t.Fatalf("expected ErrHasOtherActive for !allowShared with active chH1, got %v", err)
	}
	if _, err := r.s.own.CheckArchiveFromHome(gSID, r.s.self+"/"+chG1, 0, true, r.s.self+"/agent:other", false); !errors.Is(err, ownership.ErrNotCreator) {
		t.Fatalf("expected ErrNotCreator, got %v", err)
	}
	// Redacted hidden count via ownershipViewWith for a channel-less caller (no access to chH1).
	if ov := r.s.ownershipViewWith(nil, nil, caller{}, chG1, gSID); ov == nil || ov.OtherChannelsCount != 1 {
		t.Fatalf("expected otherChannelsCount=1 for caller without chH1 access, got %+v", ov)
	}
	// Archiving chH1 keeps it counted in otherChannelsCount while allowing !allowShared.
	r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{chH1}, Archived: &archOn}, nil)
	if ov := r.s.ownershipViewWith(nil, nil, caller{}, chG1, gSID); ov == nil || ov.OtherChannelsCount != 1 {
		t.Fatalf("expected archived-but-seated chH1 still counted in otherChannelsCount=1, got %+v", ov)
	}
	if _, err := r.s.own.CheckArchiveFromHome(gSID, r.s.self+"/"+chG1, 0, false, "", false); err != nil {
		t.Fatalf("expected !allowShared allowed when only archived chH1 remains, got %v", err)
	}

	// 5. Managed agents list returns ONLY local agents on A (far agent from R excluded).
	chFarA := makeChannel(t, a, "far-home-a")
	var farMS api.ChannelMembers
	a.want(200, "web", "POST", "/v1/internal/channels/"+chFarA+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "RemoteOnly"}, &farMS)
	farSID := farMS.Members[slices.IndexFunc(farMS.Members, func(m api.ChannelMember) bool { return m.Nick == "RemoteOnly" })].Session
	var managedA []api.ManagedAgent
	a.want(200, "web", "GET", "/v1/internal/agents", nil, &managedA)
	if slices.ContainsFunc(managedA, func(m api.ManagedAgent) bool { return m.ID == farSID }) {
		t.Fatalf("managed agents list on A leaked remote session %s", farSID)
	}

	// 6. Cross-node ArchiveFromHome: A archives farSID from its home chFarA -> removed on R too.
	chFarR := makeChannel(t, r, "far-side-r")
	r.want(200, "web", "POST", "/v1/internal/channels/"+chFarR+"/members", api.NewMember{Session: farSID}, nil)
	waitCond(t, "A knows farSID home is chFarA", func() bool {
		snap, ok := a.s.own.FarSnapshot(farSID)
		return ok && snap.View.Home == a.s.self+"/"+chFarA
	})
	memberFar := url.PathEscape(r.s.self + "/agent:" + farSID)
	// Non-home R channel refuses ?archive=1.
	if code := r.do("web", "DELETE", "/v1/internal/channels/"+chFarR+"/members/"+memberFar+"?archive=1", nil, &raw); code != 403 {
		t.Fatalf("expected 403 on non-home R channel, got %d: %s", code, raw)
	}
	a.want(200, "web", "DELETE", "/v1/internal/channels/"+chFarA+"/members/"+memberFar+"?archive=1", nil, nil)
	waitCond(t, "R archived farSID and removed from chFarR", func() bool {
		v, ok := r.s.own.Inspect(farSID)
		return ok && v.Archived && !r.s.ch.In(chFarR, farSID)
	})

	// 7. Problem 11: OwnerArchived from R's /internal/agents/archive removes agent from A's channel into archived:.
	chP11 := makeChannel(t, a, "p11-a")
	var p11MS api.ChannelMembers
	a.want(200, "web", "POST", "/v1/internal/channels/"+chP11+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "P11"}, &p11MS)
	p11SID := p11MS.Members[slices.IndexFunc(p11MS.Members, func(m api.ChannelMember) bool { return m.Nick == "P11" })].Session
	waitCond(t, "R tracks p11 in chP11", func() bool {
		v, ok := r.s.own.Inspect(p11SID)
		return ok && v.Home == a.s.self+"/"+chP11
	})
	r.want(200, "web", "POST", "/v1/internal/agents/archive", api.ArchiveAgents{Sessions: []string{p11SID}, Archived: &archOn}, nil)
	waitCond(t, "A moves p11 out of chP11 into archived: after OwnerArchived", func() bool {
		return !a.s.ch.In(chP11, p11SID) && a.s.st.Kept(archivedKey(chP11, r.s.self+"/agent:"+p11SID)) != ""
	})
}

func TestOwnershipPhase3Regressions(t *testing.T) {
	t.Parallel()

	t.Run("FarChildParent_SoleLeave_ArchiveMark_FarClear", func(t *testing.T) {
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		ca := makeChannel(t, a, "ca")
		p := addLocalAgent(t, a, ca, "Parent")
		var ms api.ChannelMembers
		a.want(200, "agent-in:"+p, "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: app, Nick: "Child"}, &ms)
		c := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "Child" })].Session
		waitCond(t, "sync child", func() bool {
			_, ok := a.s.own.FarSnapshot(c)
			return ok
		})
		// Part 1.2: parent link preserved on A.
		if sp := (relayHost{a.s}).Spawned(c); sp == nil || sp.By != p {
			t.Fatalf("Spawned(%s) = %+v, want By=%s", c, sp, p)
		}
		// Part 1.3: archive menu marks far agent.
		var list []api.Session
		a.want(200, "web", "GET", "/v1/internal/sessions", nil, &list)
		foundMark := false
		for _, row := range list {
			if row.ID == ca {
				for _, m := range row.Agents {
					if m.Session == c {
						foundMark = m.ArchiveWith
					}
				}
			}
		}
		if !foundMark {
			t.Fatalf("archive menu did not set ArchiveWith for far agent %s", c)
		}
		// Part 2.4: cross-node /clear with message history.
		code, br := a.send("web", ca, api.Send{Text: "@Child before"})
		if code != 200 {
			t.Fatalf("send: %d", code)
		}
		a.waitSaid("web", ca, " @Child ", "ok: #"+strconv.FormatInt(br.Seq, 10)+":")
		a.idle(c)
		code, cr := a.send("web", ca, api.Send{Text: "@Child /clear"})
		if code != 200 || !cr.Command {
			t.Fatalf("@Child /clear: %d %+v", code, cr)
		}
		var nid string
		waitCond(t, "far clear moved", func() bool {
			ags := a.s.ch.Agents(ca)
			if slices.Contains(ags, c) {
				return false
			}
			for _, x := range ags {
				if x != p {
					nid = x
					return true
				}
			}
			return false
		})
		if got := a.s.far.Far(nid); got != app {
			t.Fatalf("cleared far app=%q want %q", got, app)
		}
		if got := a.s.createdBySession(nid); got != p {
			t.Fatalf("cleared createdBy=%q want %q", got, p)
		}
		if st, err := r.s.m.State(c); err != nil || !st.Archived {
			t.Fatalf("old far session archived=%v err=%v", st.Archived, err)
		}
		waitCond(t, "cleared ownership synced", func() bool {
			v, ok := r.s.own.Inspect(nid)
			return ok && v.ForChannel && v.Home == a.s.self+"/"+ca
		})
		// Part 2.3: plain leave of far agent from sole channel archives at R and keeps in A's archived list.
		mem := url.PathEscape(r.s.self + "/agent:" + nid)
		a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+mem, nil, nil)
		waitCond(t, "sole leave archived", func() bool {
			st, err := r.s.m.State(nid)
			return err == nil && st.Archived && len(a.s.archivedOf(ca)) == 1
		})
	})

	t.Run("SessionListArchiveUnseats", func(t *testing.T) {
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		c1, c2, ca := makeChannel(t, r, "c1"), makeChannel(t, r, "c2"), makeChannel(t, a, "ca")
		s := addLocalAgent(t, r, c1, "L")
		r.want(200, "web", "POST", "/v1/internal/channels/"+c2+"/members", api.NewMember{Session: s}, nil)
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Session: s, Node: app}, nil)
		waitCond(t, "peer seated", func() bool {
			v, ok := r.s.own.Inspect(s)
			return ok && slices.ContainsFunc(v.RunsIn, func(x ownership.Seat) bool { return strings.HasPrefix(x.Channel, a.s.self+"/") })
		})
		r.want(200, "web", "PATCH", "/v1/internal/sessions/"+s, map[string]any{"archived": true}, nil)
		waitCond(t, "all unseated", func() bool {
			return !r.s.ch.In(c1, s) && !r.s.ch.In(c2, s) && !a.s.ch.In(ca, s)
		})
		waitCond(t, "archived lists populated", func() bool {
			return len(r.s.archivedOf(c1)) == 1 && len(r.s.archivedOf(c2)) == 1 && len(a.s.archivedOf(ca)) == 1
		})
	})

	t.Run("StartupOrphanAndSeatless", func(t *testing.T) {
		for _, forget := range []bool{false, true} {
			n := startPersistNode(t, t.TempDir())
			l := n.liveView()
			c1 := makeChannel(t, l, "c1")
			s := addLocalAgent(t, l, c1, "L")
			// Seatless channel-owned session must NOT be archived (#3670 exception 1).
			seatless := addLocalAgent(t, l, c1, "SL")
			l.want(200, "web", "PATCH", "/v1/internal/sessions/"+seatless, map[string]any{"archived": true}, nil)
			l.want(200, "web", "PATCH", "/v1/internal/sessions/"+seatless, map[string]any{"archived": false}, nil)
			l.s.inArchiveBatch.Add(1)
			if err := l.s.m.ArchiveBatch(context.Background(), []string{c1}, true); err != nil {
				t.Fatal(err)
			}
			l.s.inArchiveBatch.Add(-1)
			if forget {
				_ = l.s.st.DeleteOwnership(s)
			}
			n.stop()
			n.start()
			l = n.liveView()
			waitCond(t, "startup orphan archived", func() bool {
				st, err := l.s.m.State(s)
				return err == nil && st.Archived
			})
			if st, err := l.s.m.State(seatless); err != nil || st.Archived {
				t.Fatalf("seatless agent archived=%v err=%v", st.Archived, err)
			}
			n.stop()
		}
	})

	t.Run("OldPeerDrainAndPeerJoiningGuard", func(t *testing.T) {
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		// Exception 2 (#3670): freshly Open'd session omitted from SyncOwnership is NOT archived.
		rm := a.s.far.Remote(app)
		fresh, err := rm.Open(context.Background(), sessions.Open{Login: string(api.AgentClaude)})
		if err != nil {
			t.Fatal(err)
		}
		if !r.s.isPeerJoining(fresh, a.s.self) {
			t.Fatalf("expected peerJoining mark on %s for %s", fresh, a.s.self)
		}
		hsRaw, _ := json.Marshal(ownership.SyncOwnershipReq{Sessions: nil})
		if _, err := rm.SyncOwnership(context.Background(), hsRaw); err != nil {
			t.Fatal(err)
		}
		if st, err := r.s.m.State(fresh); err != nil || st.Archived {
			t.Fatalf("fresh peer-joining session wrongly archived: archived=%v err=%v", st.Archived, err)
		}
		// Part 2.5: old peer lets go via Close -> immediate archive.
		a2, r2 := start(t), start(t)
		app2 := pairLegacyLink(t, r2, a2).App
		ca, cr := makeChannel(t, a2, "ca"), makeChannel(t, r2, "cr")
		s := addLocalAgent(t, r2, cr, "L")
		a2.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Session: s, Node: app2}, nil)
		waitCond(t, "old peer hold recorded", func() bool {
			v, ok := r2.s.own.Inspect(s)
			return ok && slices.ContainsFunc(v.RunsIn, func(x ownership.Seat) bool { return strings.HasPrefix(x.Channel, a2.s.self+"/") })
		})
		on := true
		r2.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{cr}, Archived: &on}, nil)
		a2.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(r2.s.self+"/agent:"+s), nil, nil)
		waitCond(t, "old peer drain archived", func() bool {
			v, ok := r2.s.own.Inspect(s)
			return ok && v.Archived && v.Home == ""
		})
	})

	t.Run("StandaloneCwdAndArchiveFailurePropagation", func(t *testing.T) {
		a := start(t)
		rn := startPersistNode(t, t.TempDir())
		t.Cleanup(rn.stop)
		r := rn.liveView()
		app := pairLink(t, r, a).App
		c1 := makeChannel(t, r, "c1")
		st, err := r.s.m.Create(context.Background(), api.NewSession{Agent: api.AgentClaude, Cwd: r.work}, "网页")
		if err != nil {
			t.Fatal(err)
		}
		r.want(200, "web", "POST", "/v1/internal/channels/"+c1+"/members", api.NewMember{Session: st}, nil)
		on := true
		r.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{c1}, Archived: &on}, nil)
		r.want(200, "web", "PATCH", "/v1/internal/sessions/"+st, map[string]any{"cwd": atHost(filepath.Dir(r.work))}, nil)

		// Part 2.6: R SQLite failure must fail ArchiveFromHome at A and keep seat + home intact.
		ca := makeChannel(t, a, "ca")
		var ms api.ChannelMembers
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: app, Nick: "F"}, &ms)
		farSID := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "F" })].Session
		waitCond(t, "far synced", func() bool {
			_, ok := a.s.own.FarSnapshot(farSID)
			return ok
		})
		db, err := sql.Open("sqlite", "file:"+filepath.Join(rn.cfg.StateDir, "iridium.db")+"?_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec("CREATE TRIGGER zz_fail BEFORE UPDATE ON shown WHEN NEW.session='" + farSID + "' BEGIN SELECT RAISE(ABORT,'boom'); END"); err != nil {
			t.Fatal(err)
		}
		var raw string
		code := a.do("web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(r.s.self+"/agent:"+farSID)+"?archive=1", nil, &raw)
		if code == 200 {
			t.Fatalf("expected failure when R DB fails, got 200: %s", raw)
		}
		if !a.s.ch.In(ca, farSID) {
			t.Fatalf("A removed %s despite R archive failure", farSID)
		}
		if v, ok := r.s.own.Inspect(farSID); !ok || v.Home == "" || v.Archived {
			t.Fatalf("R ownership lost home or marked archived on failure: ok=%v v=%+v", ok, v)
		}
	})
}

func TestOwnershipStage3bRegressions(t *testing.T) {
	t.Parallel()

	t.Run("OfflineRemoveAndArchiveReconnect", func(t *testing.T) {
		for _, how := range []string{"leave", "archive"} {
			t.Run(how, func(t *testing.T) {
				a := start(t)
				rn := startPersistNode(t, t.TempDir())
				t.Cleanup(rn.stop)
				r := rn.liveView()
				app := pairLink(t, r, a).App
				ca := makeChannel(t, a, "ca")
				var ms api.ChannelMembers
				a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: app, Nick: "H"}, &ms)
				c := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "H" })].Session
				waitCond(t, "initial home synced", func() bool {
					v, ok := r.s.own.Inspect(c)
					return ok && v.Home == a.s.self+"/"+ca
				})
				rn.stop()
				waitCond(t, "R offline", func() bool { return !a.s.far.Remote(app).Online() })
				if how == "leave" {
					a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(r.s.self+"/agent:"+c), nil, nil)
				} else {
					on := true
					a.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{ca}, Archived: &on}, nil)
				}
				rn.start()
				r = rn.liveView()
				waitCond(t, "R reconnected", func() bool { return a.s.far.Remote(app).Online() })
				waitCond(t, "R archived after reconnect", func() bool {
					st, err := r.s.m.State(c)
					return err == nil && st.Archived
				})
				waitCond(t, "A archived list updated after offline "+how, func() bool {
					return len(a.s.archivedOf(ca)) == 1
				})
			})
		}
	})

	t.Run("ThreeNodeClearAndOfflinePeerReconnect", func(t *testing.T) {
		a, r := start(t), start(t)
		dn := startPersistNode(t, t.TempDir())
		t.Cleanup(dn.stop)
		d := dn.liveView()
		appA := pairLink(t, r, a).App
		var made serverlink.View
		r.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{
			Name: "Dee", URL: d.base, As: "east",
			Users: []api.MachineMember{{Who: d.s.self + "/*", All: true, Harness: []string{"*"}}},
		}, &made)
		waitCond(t, "Dee pairing need at D", func() bool {
			var ns api.Needs
			d.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
			for _, n := range ns.Pending {
				if n.Kind == api.NeedAppJoin && n.Name == "east" {
					d.want(200, "socket", "POST", "/v1/internal/needs/"+n.ID, api.NeedAnswer{Allow: true}, nil)
					return true
				}
			}
			return false
		})
		var appD string
		waitCond(t, "Dee remote online", func() bool {
			var apps api.Apps
			d.want(200, "socket", "GET", "/v1/internal/apps", nil, &apps)
			for _, x := range apps.Apps {
				if x.Type == "iridium" && x.Name == "east" && d.s.far.Remote(x.ID).Online() {
					appD = x.ID
					return true
				}
			}
			return false
		})
		ca, cr, cd := makeChannel(t, a, "ca"), makeChannel(t, r, "cr"), makeChannel(t, d, "cd")
		var ms api.ChannelMembers
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: appA, Nick: "H"}, &ms)
		c := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "H" })].Session
		r.want(200, "web", "POST", "/v1/internal/channels/"+cr+"/members", api.NewMember{Session: c, Nick: "HR"}, nil)
		d.want(200, "web", "POST", "/v1/internal/channels/"+cd+"/members", api.NewMember{Session: c, Node: appD, Nick: "HD"}, nil)
		waitCond(t, "three seats synced", func() bool {
			v, ok := r.s.own.Inspect(c)
			return ok && len(v.RunsIn) >= 3
		})
		// Give c message history so /clear creates a new session.
		code, br := a.send("web", ca, api.Send{Text: "@H before"})
		if code != 200 {
			t.Fatalf("send: %d", code)
		}
		a.waitSaid("web", ca, " @H ", "ok: #"+strconv.FormatInt(br.Seq, 10)+":")
		a.idle(c)
		// Take D offline while R executes /clear; A updates online, D updates on reconnect.
		dn.stop()
		var dAppAtR string
		for _, l := range r.s.links.List() {
			if l.Name == "Dee" {
				dAppAtR = l.App
			}
		}
		if dAppAtR != "" {
			waitCond(t, "D offline at R", func() bool { return !r.s.far.Remote(dAppAtR).Online() })
		} else {
			time.Sleep(300 * time.Millisecond)
		}
		code, crResp := r.send("web", cr, api.Send{Text: "@HR /clear"})
		if code != 200 || !crResp.Command {
			t.Fatalf("@HR /clear: %d %+v", code, crResp)
		}
		var nid string
		waitCond(t, "R and A switched to new session", func() bool {
			for _, x := range r.s.ch.Agents(cr) {
				if x != c {
					nid = x
					break
				}
			}
			return nid != "" && a.s.ch.In(ca, nid) && !a.s.ch.In(ca, c)
		})
		// Restart D; SyncOwnership returns ClearedTo so D swaps cd too.
		dn.start()
		d = dn.liveView()
		waitCond(t, "D swapped on reconnect", func() bool {
			return d.s.ch.In(cd, nid) && !d.s.ch.In(cd, c)
		})
		if v, ok := r.s.own.Inspect(nid); !ok || v.Home != a.s.self+"/"+ca {
			t.Fatalf("expected home preserved on %s, got ok=%v v=%+v", nid, ok, v)
		}
	})

	t.Run("BidirectionalNamesAndRenameWithoutRevBump", func(t *testing.T) {
		a, r := start(t), start(t)
		_, app := pairBoth(t, r, a)
		ca, cr := makeChannel(t, a, "ANAME"), makeChannel(t, r, "RNAME")
		var ms api.ChannelMembers
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: app, Nick: "H"}, &ms)
		c := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "H" })].Session
		r.want(200, "web", "POST", "/v1/internal/channels/"+cr+"/members", api.NewMember{Session: c, Nick: "HR"}, nil)
		containsName := func(l *live, ch, want string) bool {
			var raw string
			l.do("web", "GET", "/v1/internal/channels/"+ch+"/members", nil, &raw)
			return strings.Contains(raw, want)
		}
		waitCond(t, "both directions see names", func() bool {
			return containsName(a, ca, "RNAME") && containsName(r, cr, "ANAME")
		})
		vBefore, _ := r.s.own.Inspect(c)
		r.want(200, "web", "PATCH", "/v1/internal/channels/"+cr, map[string]any{"name": "NEWNAME"}, nil)
		waitCond(t, "A receives renamed channel", func() bool {
			return containsName(a, ca, "NEWNAME")
		})
		if vAfter, _ := r.s.own.Inspect(c); vAfter.Rev != vBefore.Rev {
			t.Fatalf("rename bumped rev %d -> %d", vBefore.Rev, vAfter.Rev)
		}
	})
}

func TestOwnershipStage3cRegressions(t *testing.T) {
	t.Parallel()

	addFar := func(t *testing.T, a *live, app, ch, nick string) string {
		t.Helper()
		var ms api.ChannelMembers
		a.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Node: app, Nick: nick}, &ms)
		i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == nick })
		if i < 0 {
			t.Fatalf("far agent %s not found in %s", nick, ch)
		}
		return ms.Members[i].Session
	}

	t.Run("PushRejectsWrongPeer", func(t *testing.T) {
		a, r, d := start(t), start(t), start(t)
		app := pairLink(t, r, a).App
		var made serverlink.View
		d.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{
			Name: "Dee", URL: a.base, As: "asDee",
			Users: []api.MachineMember{{Who: a.s.self + "/*", All: true, Harness: []string{"*"}}},
		}, &made)
		waitCond(t, "Dee pairing need at A", func() bool {
			var ns api.Needs
			a.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
			for _, n := range ns.Pending {
				if n.Kind == api.NeedAppJoin && n.Name == "asDee" {
					a.want(200, "socket", "POST", "/v1/internal/needs/"+n.ID, api.NeedAnswer{Allow: true}, nil)
					return true
				}
			}
			return false
		})
		var appD string
		waitCond(t, "Dee remote ready at A", func() bool {
			var apps api.Apps
			a.want(200, "socket", "GET", "/v1/internal/apps", nil, &apps)
			for _, x := range apps.Apps {
				if x.Type == "iridium" && x.Name == "asDee" && a.s.far.Remote(x.ID).Online() {
					appD = x.ID
					return true
				}
			}
			return false
		})
		ca, cb, cr := makeChannel(t, a, "ca"), makeChannel(t, a, "cb"), makeChannel(t, r, "cr")
		c := addFar(t, a, app, ca, "H")
		c2 := addFar(t, a, app, cb, "K")
		other := addLocalAgent(t, r, cr, "Private")
		waitCond(t, "initial far homes synced", func() bool {
			v1, ok1 := r.s.own.Inspect(c)
			v2, ok2 := r.s.own.Inspect(c2)
			return ok1 && ok2 && v1.Home == a.s.self+"/"+ca && v2.Home == a.s.self+"/"+cb
		})
		rawClear, _ := json.Marshal(ownership.OwnershipPush{Session: c, OwnerClearedTo: other})
		if err := a.s.own.HandleOwnershipPush(context.Background(), appD, rawClear); err == nil {
			t.Fatal("expected forged OwnerClearedTo push from wrong peer to fail")
		}
		rawArch, _ := json.Marshal(ownership.OwnershipPush{Session: c2, OwnerArchived: true})
		if err := a.s.own.HandleOwnershipPush(context.Background(), appD, rawArch); err == nil {
			t.Fatal("expected forged OwnerArchived push from wrong peer to fail")
		}
		rawView, _ := json.Marshal(ownership.OwnershipPush{Session: c2, Rev: 999, View: ownership.PeerView{Session: c2, Node: app, ForChannel: true, Archived: true, Rev: 999}})
		if err := a.s.own.HandleOwnershipPush(context.Background(), appD, rawView); err == nil {
			t.Fatal("expected forged PeerView push from wrong peer to fail")
		}
		if !a.s.ch.In(ca, c) || a.s.ch.In(ca, other) || !a.s.ch.In(cb, c2) {
			t.Fatalf("forged push mutated channels: inCa=%v otherInCa=%v inCb=%v", a.s.ch.In(ca, c), a.s.ch.In(ca, other), a.s.ch.In(cb, c2))
		}
	})

	t.Run("RestoredOldNotSwappedOnReconnect", func(t *testing.T) {
		a := start(t)
		rn := startPersistNode(t, t.TempDir())
		t.Cleanup(rn.stop)
		r := rn.liveView()
		app := pairLink(t, r, a).App
		ca, ca2 := makeChannel(t, a, "ca"), makeChannel(t, a, "ca2")
		c := addFar(t, a, app, ca, "H")
		a.send("web", ca, api.Send{Text: "@H before"})
		a.waitSaid("web", ca, "ok: #", "before")
		a.idle(c)
		a.send("web", ca, api.Send{Text: "@H /clear"})
		waitCond(t, "old cleared and archived", func() bool {
			st, err := r.s.m.State(c)
			return !a.s.ch.In(ca, c) && err == nil && st.Archived
		})
		if r.s.st.NextCleared(c) == "" {
			t.Fatal("expected session_before entry for cleared session")
		}
		if r.s.st.Kept("cleared-to:"+c) != "" {
			t.Fatal("cleared-to meta key must not be written")
		}
		r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, map[string]any{"archived": false}, nil)
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca2+"/members", api.NewMember{Session: c, Node: app}, nil)
		waitCond(t, "restored old joined ca2", func() bool {
			v, ok := r.s.own.Inspect(c)
			return ok && v.Home == a.s.self+"/"+ca2
		})
		rn.stop()
		waitCond(t, "R offline", func() bool { return !a.s.far.Remote(app).Online() })
		rn.start()
		r = rn.liveView()
		waitCond(t, "R online after restart", func() bool { return a.s.far.Remote(app).Online() })
		time.Sleep(1200 * time.Millisecond)
		st, err := r.s.m.State(c)
		if !a.s.ch.In(ca2, c) || err != nil || st.Archived {
			t.Fatalf("restored old session swapped/archived after reconnect: inCa2=%v archived=%v err=%v", a.s.ch.In(ca2, c), st.Archived, err)
		}
	})

	t.Run("BusyClearLetsTurnFinish", func(t *testing.T) {
		for _, how := range []string{"from A", "from R, A in it"} {
			t.Run(how, func(t *testing.T) {
				a, r := start(t), start(t)
				app := pairLink(t, r, a).App
				ca, cr := makeChannel(t, a, "ca"), makeChannel(t, r, "cr")
				c := addFar(t, a, app, ca, "H")
				if how != "from A" {
					r.want(200, "web", "POST", "/v1/internal/channels/"+cr+"/members", api.NewMember{Session: c, Nick: "HR"}, nil)
				}
				waitCond(t, "initial home synced", func() bool {
					v, ok := r.s.own.Inspect(c)
					return ok && v.Home == a.s.self+"/"+ca
				})
				f := filepath.Join(t.TempDir(), "go")
				r.ownTurn(c, f+" UNTIL")
				r.running(c)
				if how == "from A" {
					a.send("web", ca, api.Send{Text: "@H /clear"})
				} else {
					r.send("web", cr, api.Send{Text: "@HR /clear"})
				}
				waitCond(t, "A replaced old with new", func() bool { return !a.s.ch.In(ca, c) })
				time.Sleep(500 * time.Millisecond)
				st, err := r.s.m.State(c)
				if err != nil || st.Status != api.StatusRunning || st.Archived {
					t.Fatalf("busy clear %s interrupted old turn: status=%s archived=%v err=%v", how, st.Status, st.Archived, err)
				}
				if err := os.WriteFile(f, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				waitCond(t, "old turn finished with ok:", func() bool {
					st2, err := r.s.m.State(c)
					return err == nil && st2.Last != nil && strings.HasPrefix(st2.Last.Text, "ok:")
				})
				st2, _ := r.s.m.State(c)
				if st2.Archived {
					t.Fatalf("busy clear %s archived old session after turn finished", how)
				}
			})
		}
	})

	t.Run("FailedJoinRestoresEmptyHome", func(t *testing.T) {
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		ca, cr := makeChannel(t, a, "ca"), makeChannel(t, r, "cr")
		addLocalAgent(t, a, ca, "Taken")
		s := addLocalAgent(t, r, cr, "L")
		r.want(200, "web", "PATCH", "/v1/internal/sessions/"+s, map[string]any{"archived": true}, nil)
		r.want(200, "web", "PATCH", "/v1/internal/sessions/"+s, map[string]any{"archived": false}, nil)
		code := a.do("web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Session: s, Node: app, Nick: "Taken"}, nil)
		if code != http.StatusConflict {
			t.Fatalf("expected 409 nick conflict, got %d", code)
		}
		waitCond(t, "restored home back to empty", func() bool {
			v, ok := r.s.own.Inspect(s)
			st, err := r.s.m.State(s)
			return ok && v.Home == "" && len(v.RunsIn) == 0 && err == nil && !st.Archived
		})
		rm := a.s.far.Remote(app)
		if _, err := rm.Open(context.Background(), sessions.Open{Resume: s, Only: true}); err != nil {
			t.Fatal(err)
		}
		if err := rm.Close(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
		v, ok := r.s.own.Inspect(s)
		st, err := r.s.m.State(s)
		if !ok || v.Home != "" || len(v.RunsIn) != 0 || err != nil || st.Archived {
			t.Fatalf("Open+Close after restore archived/kept home: ok=%v home=%q runsIn=%v archived=%v err=%v", ok, v.Home, v.RunsIn, st.Archived, err)
		}
	})

	t.Run("BringBackAndReArchive", func(t *testing.T) {
		// Halfway-failed bring-back between new peers re-archives and remains recoverable.
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		ca := makeChannel(t, a, "ca")
		c := addFar(t, a, app, ca, "H")
		waitCond(t, "initial home synced", func() bool {
			v, ok := r.s.own.Inspect(c)
			return ok && v.Home == a.s.self+"/"+ca
		})
		mem := r.s.self + "/agent:" + c
		a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+"?archive=1", nil, nil)
		waitCond(t, "archived at R and listed at A", func() bool {
			st, err := r.s.m.State(c)
			return err == nil && st.Archived && len(a.s.archivedOf(ca)) == 1
		})
		rm := a.s.far.Remote(app)
		if _, err := rm.Open(context.Background(), sessions.Open{Resume: c, Only: true, ChannelID: ca}); err != nil {
			t.Fatal(err)
		}
		if err := rm.Close(context.Background(), c); err != nil {
			t.Fatal(err)
		}
		waitCond(t, "re-archived after aborted bring-back", func() bool {
			st, err := r.s.m.State(c)
			return err == nil && st.Archived
		})
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/archived/"+url.PathEscape(mem), nil, nil)
		waitCond(t, "rejoined ca", func() bool {
			st, err := r.s.m.State(c)
			return err == nil && !st.Archived && a.s.ch.In(ca, c)
		})
		// Immediately archive again (both ?archive=1 and plain leave) and bring back.
		for i, q := range []string{"?archive=1", ""} {
			a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+q, nil, nil)
			waitCond(t, "re-archived "+strconv.Itoa(i), func() bool {
				st, err := r.s.m.State(c)
				return err == nil && st.Archived && len(a.s.archivedOf(ca)) == 1
			})
			a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/archived/"+url.PathEscape(mem), nil, nil)
			waitCond(t, "brought back "+strconv.Itoa(i), func() bool {
				st, err := r.s.m.State(c)
				return err == nil && !st.Archived && a.s.ch.In(ca, c)
			})
		}
		// Old peer (no ownership sync): plain leave after bring-back still archives immediately.
		a2, r2 := start(t), start(t)
		app2 := pairLegacyLink(t, r2, a2).App
		ca2 := makeChannel(t, a2, "ca2")
		var ms2 api.ChannelMembers
		a2.want(200, "web", "POST", "/v1/internal/channels/"+ca2+"/members", api.NewMember{Agent: api.AgentClaude, Node: app2, Nick: "H2"}, &ms2)
		c2 := ms2.Members[slices.IndexFunc(ms2.Members, func(m api.ChannelMember) bool { return m.Nick == "H2" })].Session
		mem2 := r2.s.self + "/agent:" + c2
		a2.want(200, "web", "DELETE", "/v1/internal/channels/"+ca2+"/members/"+url.PathEscape(mem2)+"?archive=1", nil, nil)
		waitCond(t, "old-peer archived", func() bool {
			st, err := r2.s.m.State(c2)
			return err == nil && st.Archived && len(a2.s.archivedOf(ca2)) == 1
		})
		a2.want(200, "web", "POST", "/v1/internal/channels/"+ca2+"/archived/"+url.PathEscape(mem2), nil, nil)
		waitCond(t, "old-peer brought back", func() bool {
			st, err := r2.s.m.State(c2)
			return err == nil && !st.Archived && a2.s.ch.In(ca2, c2)
		})
		a2.want(200, "web", "DELETE", "/v1/internal/channels/"+ca2+"/members/"+url.PathEscape(mem2), nil, nil)
		waitCond(t, "old-peer re-archived", func() bool {
			st, err := r2.s.m.State(c2)
			return err == nil && st.Archived
		})
	})

	t.Run("OnlineArchiveBusyStopsImmediately", func(t *testing.T) {
		for _, how := range []string{"archive", "leave", "rename-leave"} {
			t.Run(how, func(t *testing.T) {
				a, r := start(t), start(t)
				app := pairLink(t, r, a).App
				ca := makeChannel(t, a, "ca")
				c := addFar(t, a, app, ca, "H")
				waitCond(t, "initial home synced", func() bool {
					v, ok := r.s.own.Inspect(c)
					return ok && v.Home == a.s.self+"/"+ca
				})
				waitCond(t, "far dirty drained", func() bool {
					d, _ := a.s.st.FarDirty(r.s.self)
					return len(d) == 0
				})
				f := filepath.Join(t.TempDir(), "go")
				t.Cleanup(func() { _ = os.WriteFile(f, nil, 0o600) })
				r.ownTurn(c, f+" UNTIL")
				r.running(c)
				mem := r.s.self + "/agent:" + c
				switch how {
				case "archive":
					on := true
					a.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{ca}, Archived: &on}, nil)
				case "leave":
					a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem), nil, nil)
				case "rename-leave":
					a.wantSat(200, "web", "channel.update", map[string]any{"channel_id": ca, "data": map[string]any{"name": "NEW"}}, nil)
					a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem), nil, nil)
				}
				waitCond(t, "busy far agent stopped at once ("+how+")", func() bool {
					st, err := r.s.m.State(c)
					return err == nil && st.Archived
				})
			})
		}
	})

	t.Run("FarArchiveAttributesCaller", func(t *testing.T) {
		a, r, d := start(t), start(t), start(t)
		appA := pairLink(t, r, a).App
		var made serverlink.View
		r.want(200, "socket", "POST", "/v1/internal/serverlinks", serverlink.NewLink{
			Name: "Dee", URL: d.base, As: "east",
			Users: []api.MachineMember{{Who: d.s.self + "/*", All: true, Harness: []string{"*"}}},
		}, &made)
		waitCond(t, "Dee pairing need at D", func() bool {
			var ns api.Needs
			d.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
			for _, n := range ns.Pending {
				if n.Kind == api.NeedAppJoin && n.Name == "east" {
					d.want(200, "socket", "POST", "/v1/internal/needs/"+n.ID, api.NeedAnswer{Allow: true}, nil)
					return true
				}
			}
			return false
		})
		var appD string
		waitCond(t, "Dee remote online", func() bool {
			var apps api.Apps
			d.want(200, "socket", "GET", "/v1/internal/apps", nil, &apps)
			for _, x := range apps.Apps {
				if x.Type == "iridium" && x.Name == "east" && d.s.far.Remote(x.ID).Online() {
					appD = x.ID
					return true
				}
			}
			return false
		})
		ca, ca2, cd := makeChannel(t, a, "ca"), makeChannel(t, a, "ca2"), makeChannel(t, d, "cd")
		c := addFar(t, a, appA, ca, "H")
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca2+"/members", api.NewMember{Session: c, Node: appA, Nick: "H2"}, nil)
		d.want(200, "web", "POST", "/v1/internal/channels/"+cd+"/members", api.NewMember{Session: c, Node: appD, Nick: "HD"}, nil)
		waitCond(t, "all three seats synced", func() bool {
			v, ok := r.s.own.Inspect(c)
			return ok && v.Home == a.s.self+"/"+ca && len(v.RunsIn) == 3
		})
		mem := r.s.self + "/agent:" + c
		a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+"?archive=1", nil, nil)
		leaveAuthor := func(l *live, ch string) string {
			var msgs struct {
				Data []struct {
					Content string `json:"content"`
					User    struct {
						Name string `json:"name"`
					} `json:"user"`
				} `json:"data"`
			}
			l.wantSat(200, "web", "message.list", map[string]any{"channel_id": ch}, &msgs)
			for _, m := range msgs.Data {
				if strings.Contains(m.Content, "移出了频道") || strings.Contains(m.Content, "离开了频道") {
					return m.User.Name
				}
			}
			return ""
		}
		waitCond(t, "leave announcements on A and D", func() bool {
			return leaveAuthor(a, ca) != "" && leaveAuthor(a, ca2) != "" && leaveAuthor(d, cd) != ""
		})
		if got := leaveAuthor(a, ca); got != "用户" {
			t.Fatalf("home channel ca leave author = %q, want 用户", got)
		}
		if got := leaveAuthor(a, ca2); got != "用户" {
			t.Fatalf("other local channel ca2 leave author = %q, want 用户", got)
		}
		if got := leaveAuthor(d, cd); got != "Iridium" {
			t.Fatalf("other node channel cd leave author = %q, want Iridium", got)
		}
	})

	t.Run("QuickArchiveAndRestoreStaysRestored", func(t *testing.T) {
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		for i, wait := range []time.Duration{0, 20, 100, 300} {
			ch := makeChannel(t, a, "qr"+strconv.Itoa(i))
			c := addFar(t, a, app, ch, "Q"+strconv.Itoa(i))
			waitCond(t, "seated", func() bool { v, ok := r.s.own.Inspect(c); return ok && v.Home == a.s.self+"/"+ch })
			on, off := true, false
			r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &on}, nil)
			time.Sleep(wait * time.Millisecond)
			r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &off}, nil)
			time.Sleep(800 * time.Millisecond)
			if st, err := r.s.m.State(c); err != nil || st.Archived {
				t.Fatalf("restored after %vms was archived again: archived=%v err=%v", wait, st.Archived, err)
			}
		}
	})

	t.Run("ParentHolderLivePermission", func(t *testing.T) {
		l := start(t)
		c1, c2 := makeChannel(t, l, "p1"), makeChannel(t, l, "p2")
		parent := addLocalAgent(t, l, c1, "Parent")
		child := addLocalAgent(t, l, c1, "Child")
		l.want(200, "web", "POST", "/v1/internal/channels/"+c2+"/members", api.NewMember{Session: child, Nick: "Child2"}, nil)
		l.s.keepSpawned(child, api.Spawned{By: parent, Channel: c1})
		if rec, ok, err := l.s.st.GetOwnership(child); err != nil || !ok {
			t.Fatalf("child ownership missing: ok=%v err=%v", ok, err)
		} else {
			rec.CreatedBy = l.s.agentID(parent)
			rec.Rev++
			if err := l.s.st.PutOwnership(rec); err != nil {
				t.Fatal(err)
			}
		}
		guest := l.addGuest("guest-p")
		staff := l.addGuest("staff-p")
		if err := l.s.st.ChangeAccess(store.Host, l.s.personID(staff), "", &store.Access{Bash: true}); err != nil {
			t.Fatal(err)
		}
		// Two live holders on parent's turn: first is guest (no bash), second is non-guest (bash).
		guestID := l.s.webWho(guest, "G")
		staffID := l.s.webWho(staff, "S")
		l.s.turns.mu.Lock()
		l.s.turns.inputs["in-guest"] = noted{session: parent, o: guestID, at: time.Now()}
		l.s.turns.inputs["in-staff"] = noted{session: parent, o: staffID, at: time.Now()}
		l.s.turns.turn[parent] = &turnOf{id: "t1", base: &guestID, inputs: []string{"in-guest", "in-staff"}}
		l.s.turns.mu.Unlock()
		pc := caller{Identity: guestID, session: parent}
		if !l.s.holderNonGuest(pc) {
			t.Fatal("expected parent with second non-guest holder to qualify")
		}
		if view := l.s.ownershipViewWith(nil, nil, pc, c1, child); view == nil || !view.CanArchive {
			t.Fatalf("expected CanArchive=true with active non-guest holder, got %+v", view)
		}
		// Revoking the non-guest holder immediately removes multi-channel archive privilege.
		if err := l.s.st.ChangeAccess(store.Host, l.s.personID(staff), "", nil); err != nil {
			t.Fatal(err)
		}
		if l.s.holderNonGuest(pc) {
			t.Fatal("expected parent after staff revocation to lose non-guest qualification")
		}
		if view := l.s.ownershipViewWith(nil, nil, pc, c1, child); view == nil || view.CanArchive {
			t.Fatalf("expected CanArchive=false after revocation, got %+v", view)
		}
		if _, err := l.s.own.CheckArchiveFromHome(child, l.s.self+"/"+c1, 0, false, l.s.agentID(parent), l.s.holderNonGuest(pc)); !errors.Is(err, ownership.ErrGuestMultiChannel) {
			t.Fatalf("expected ErrGuestMultiChannel after revocation, got %v", err)
		}
	})

	t.Run("RestoreChecksRecoverableList", func(t *testing.T) {
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		ca, ca2 := makeChannel(t, a, "ra"), makeChannel(t, a, "ra2")
		c := addFar(t, a, app, ca, "R1")
		waitCond(t, "initial home synced", func() bool {
			v, ok := r.s.own.Inspect(c)
			return ok && v.Home == a.s.self+"/"+ca
		})
		mem := r.s.self + "/agent:" + c
		a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+"?archive=1", nil, nil)
		waitCond(t, "archived at R", func() bool { st, err := r.s.m.State(c); return err == nil && st.Archived })
		// Channel ca2 is NOT in c's recoverable list: direct add must be refused and leave c archived.
		if code := a.do("web", "POST", "/v1/internal/channels/"+ca2+"/members", api.NewMember{Session: c, Node: app}, nil); code != http.StatusForbidden {
			t.Fatalf("expected 403 joining archived agent into non-recoverable ca2, got %d", code)
		}
		if st, err := r.s.m.State(c); err != nil || !st.Archived || r.s.heldBy(a.s.self, c) {
			t.Fatalf("refused restore changed state: archived=%v held=%v err=%v", st.Archived, r.s.heldBy(a.s.self, c), err)
		}
		// Immediate restore from ca (syncing recoverable before Open) succeeds.
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/archived/"+url.PathEscape(mem), nil, nil)
		waitCond(t, "restored in ca", func() bool { st, err := r.s.m.State(c); return err == nil && !st.Archived && a.s.ch.In(ca, c) })
		// New peer omitting ChannelID must be refused (#4173 item 7).
		a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+"?archive=1", nil, nil)
		waitCond(t, "re-archived for empty ChannelID check", func() bool { st, err := r.s.m.State(c); return err == nil && st.Archived })
		rm := a.s.far.Remote(app)
		if _, err := rm.Open(context.Background(), sessions.Open{Resume: c, Only: true}); err == nil {
			t.Fatal("expected new-peer Open without ChannelID to be refused")
		}
		// Real old peer omitting ChannelID still restores via drove:/peer recoverable check.
		a2, r2 := start(t), start(t)
		app2 := pairLegacyLink(t, r2, a2).App
		caOld := makeChannel(t, a2, "ca-old")
		cOld := addFar(t, a2, app2, caOld, "OldR")
		memOld := r2.s.self + "/agent:" + cOld
		a2.want(200, "web", "DELETE", "/v1/internal/channels/"+caOld+"/members/"+url.PathEscape(memOld), nil, nil)
		waitCond(t, "old-peer agent archived", func() bool { st, err := r2.s.m.State(cOld); return err == nil && st.Archived })
		rm2 := a2.s.far.Remote(app2)
		if _, err := rm2.Open(context.Background(), sessions.Open{Resume: cOld, Only: true}); err != nil {
			t.Fatalf("expected old-peer Open without ChannelID to succeed, got %v", err)
		}
		_ = rm2.Close(context.Background(), cOld)
	})

	t.Run("OwnershipViewPerChannelVisibility", func(t *testing.T) {
		a, r := start(t), start(t)
		pairLink(t, r, a)
		// Wait for pairLink's initial grant push so it cannot overwrite the test grant.
		waitCond(t, "real link access received", func() bool {
			_, ok := a.s.receivedAccess.Load(r.s.self)
			return ok
		})
		full1 := r.s.self + "/ch-alpha"
		full2 := r.s.self + "/ch-beta"
		gA := a.addGuest("guestA")
		gB := a.addGuest("guestB")
		pA := a.s.personID(gA)
		pB := a.s.personID(gB)
		// Peer R shares guild 101 with guestA and guild 102 with guestB.
		a.s.receiveLinkAccess(r.s.self, api.LinkAccess{
			On:     true,
			Groups: []int64{101, 102},
			Users: []api.MachineMember{
				{Who: pA, Guilds: []int64{101}},
				{Who: pB, Guilds: []int64{102}},
			},
		})
		a.s.remotes.update(a.s, r.s.self, func(n *remoteNode) {
			if n.Audiences == nil {
				n.Audiences = make(map[string]satori.Audience)
			}
			n.Audiences[full1] = satori.Audience{Guild: 101}
			n.Audiences[full2] = satori.Audience{Guild: 102}
		})
		ca := makeChannel(t, a, "LocalHome")
		sid := addLocalAgent(t, a, ca, "Multi")
		if err := a.s.st.PutOwnership(store.OwnershipRecord{
			Session:    sid,
			ForChannel: true,
			Home:       full2,
			RemoteRunsIn: []store.OwnershipSeat{
				{Channel: full1, Name: "AlphaCh", JoinedAt: 1},
				{Channel: full2, Name: "BetaCh", JoinedAt: 2},
			},
			Rev: 1,
		}); err != nil {
			t.Fatal(err)
		}
		// guestA sees AlphaCh (not home BetaCh); BetaCh is counted only.
		vA := a.s.ownershipViewWith(nil, nil, caller{Identity: a.s.webWho(gA, "guestA")}, ca, sid)
		if vA == nil || !vA.HomeHidden || vA.Home != "" || vA.OtherChannelsCount != 1 ||
			!slices.ContainsFunc(vA.RunsIn, func(s api.OwnershipSeat) bool { return s.Channel == full1 && s.Name == "AlphaCh" }) ||
			slices.ContainsFunc(vA.RunsIn, func(s api.OwnershipSeat) bool { return s.Channel == full2 }) {
			t.Fatalf("guestA view wrong: %+v", vA)
		}
		// guestB sees BetaCh (home); AlphaCh is counted only.
		vB := a.s.ownershipViewWith(nil, nil, caller{Identity: a.s.webWho(gB, "guestB")}, ca, sid)
		if vB == nil || vB.HomeHidden || vB.Home != full2 || vB.OtherChannelsCount != 1 ||
			!slices.ContainsFunc(vB.RunsIn, func(s api.OwnershipSeat) bool { return s.Channel == full2 && s.Name == "BetaCh" }) ||
			slices.ContainsFunc(vB.RunsIn, func(s api.OwnershipSeat) bool { return s.Channel == full1 }) {
			t.Fatalf("guestB view wrong: %+v", vB)
		}
	})

	t.Run("OfflineClearThenArchiveStaysArchived", func(t *testing.T) {
		an := startPersistNode(t, t.TempDir())
		a, r := an.liveView(), start(t)
		app := pairLink(t, r, a).App
		ca, cr := makeChannel(t, a, "ca"), makeChannel(t, r, "cr")
		oldSID := addFar(t, a, app, ca, "H")
		r.want(200, "web", "POST", "/v1/internal/channels/"+cr+"/members", api.NewMember{Session: oldSID, Nick: "HR"}, nil)
		waitCond(t, "R synced ca seat", func() bool {
			v, ok := r.s.own.Inspect(oldSID)
			return ok && len(v.RunsIn) == 2
		})
		code, br := r.send("web", cr, api.Send{Text: "@HR before"})
		if code != 200 {
			t.Fatalf("send: %d", code)
		}
		r.waitSaid("web", cr, " @HR ", "ok: #"+strconv.FormatInt(br.Seq, 10)+":")
		r.idle(oldSID)

		an.stop()
		r.send("web", cr, api.Send{Text: "@HR /clear"})
		waitCond(t, "R cleared oldSID", func() bool { return !r.s.ch.In(cr, oldSID) })
		agents := r.s.ch.Agents(cr)
		if len(agents) != 1 {
			t.Fatalf("expected 1 agent in cr after clear, got %v", agents)
		}
		nextSID := agents[0]
		r.want(200, "web", "PATCH", "/v1/internal/sessions/"+nextSID, map[string]any{"archived": true}, nil)
		waitCond(t, "R archived nextSID", func() bool {
			st, err := r.s.ss.State(nextSID)
			return err == nil && st.Archived
		})

		an.start()
		a = an.liveView()
		waitCond(t, "A reconnected to R", func() bool { return a.s.far.Remote(app).Online() })
		waitCond(t, "A removed oldSID from ca", func() bool { return !a.s.ch.In(ca, oldSID) })
		time.Sleep(800 * time.Millisecond)
		st, err := r.s.ss.State(nextSID)
		if err != nil || !st.Archived {
			t.Fatalf("expected nextSID %s to stay archived on R after A reconnected, got st=%+v err=%v", nextSID, st, err)
		}
		if a.s.ch.In(ca, oldSID) || a.s.ch.In(ca, nextSID) {
			t.Fatalf("expected neither old nor next seated in ca, old=%v next=%v", a.s.ch.In(ca, oldSID), a.s.ch.In(ca, nextSID))
		}
		if arch := a.s.archivedOf(ca); len(arch) != 1 {
			t.Fatalf("expected 1 archived entry in ca (nextSID), got %+v", arch)
		}
	})

	t.Run("ArchivedAndRestoredWhileChannelOffline", func(t *testing.T) {
		for _, kind := range []string{"forChannel", "standalone"} {
			t.Run(kind, func(t *testing.T) {
				an := startPersistNode(t, t.TempDir())
				a, r := an.liveView(), start(t)
				app := pairLink(t, r, a).App
				ca := makeChannel(t, a, "ca")
				var c string
				if kind == "forChannel" {
					c = addFar(t, a, app, ca, "H")
				} else {
					cr := makeChannel(t, r, "cr")
					c = addLocalAgent(t, r, cr, "L")
					a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Session: c, Node: app, Nick: "H"}, nil)
				}
				waitCond(t, "R synced ca seat", func() bool {
					v, ok := r.s.own.Inspect(c)
					return ok && slices.ContainsFunc(v.RunsIn, func(s ownership.Seat) bool { return s.Channel == a.s.self+"/"+ca })
				})
				k0, b0 := a.send("web", ca, api.Send{Text: "@H wordone"})
				if k0 != 200 {
					t.Fatalf("initial send: %d", k0)
				}
				a.waitSaid("web", ca, " @H ", "ok: #"+strconv.FormatInt(b0.Seq, 10)+":")
				r.idle(c)
				an.stop()
				on, off := true, false
				r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &on}, nil)
				time.Sleep(300 * time.Millisecond)
				r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &off}, nil)
				an.start()
				a = an.liveView()
				waitCond(t, "A reconnected", func() bool { return a.s.far.Remote(app).Online() })
				time.Sleep(1200 * time.Millisecond)
				if a.s.ch.In(ca, c) {
					k, b := a.send("web", ca, api.Send{Text: "@H wordtwo"})
					if k != 200 {
						t.Fatalf("agent stayed seated in ca but send failed (%d), held=%v", k, r.s.heldBy(a.s.self, c))
					}
					a.waitSaid("web", ca, " @H ", "ok: #"+strconv.FormatInt(b.Seq, 10)+":")
				}
			})
		}
	})

	t.Run("ArchivedAndRestoredWithOldPeer", func(t *testing.T) {
		for _, kind := range []string{"forChannel", "standalone"} {
			t.Run(kind, func(t *testing.T) {
				a, r := start(t), start(t)
				app := pairLegacyLink(t, r, a).App
				ca := makeChannel(t, a, "ca")
				var c string
				if kind == "forChannel" {
					c = addFar(t, a, app, ca, "H")
				} else {
					cr := makeChannel(t, r, "cr")
					c = addLocalAgent(t, r, cr, "L")
					a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Session: c, Node: app, Nick: "H"}, nil)
				}
				k0, b0 := a.send("web", ca, api.Send{Text: "@H wordone"})
				if k0 != 200 {
					t.Fatalf("initial send: %d", k0)
				}
				a.waitSaid("web", ca, " @H ", "ok: #"+strconv.FormatInt(b0.Seq, 10)+":")
				r.idle(c)
				on, off := true, false
				r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &on}, nil)
				time.Sleep(800 * time.Millisecond)
				r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &off}, nil)
				time.Sleep(800 * time.Millisecond)
				if a.s.ch.In(ca, c) {
					k, b := a.send("web", ca, api.Send{Text: "@H wordtwo"})
					if k != 200 {
						t.Fatalf("old peer agent stayed seated in ca but send failed (%d), held=%v", k, r.s.heldBy(a.s.self, c))
					}
					a.waitSaid("web", ca, " @H ", "ok: #"+strconv.FormatInt(b.Seq, 10)+":")
				}
			})
		}
	})

	t.Run("StandaloneBringBackFromChannelArchive", func(t *testing.T) {
		for _, old := range []bool{false, true} {
			name := "new"
			if old {
				name = "old"
			}
			t.Run(name, func(t *testing.T) {
				a, r := start(t), start(t)
				var app string
				if old {
					app = pairLegacyLink(t, r, a).App
				} else {
					app = pairLink(t, r, a).App
				}
				ca, cr := makeChannel(t, a, "ca"), makeChannel(t, r, "cr")
				c := addLocalAgent(t, r, cr, "L")
				a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Session: c, Node: app, Nick: "H"}, nil)
				if !old {
					waitCond(t, "R synced ca seat", func() bool {
						v, ok := r.s.own.Inspect(c)
						return ok && slices.ContainsFunc(v.RunsIn, func(s ownership.Seat) bool { return s.Channel == a.s.self+"/"+ca })
					})
				}
				on := true
				r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &on}, nil)
				if old {
					time.Sleep(600 * time.Millisecond)
					if a.s.ch.In(ca, c) {
						a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(r.s.self+"/agent:"+c), nil, nil)
						time.Sleep(400 * time.Millisecond)
					}
				} else {
					waitCond(t, "A has archived entry", func() bool { return len(a.s.archivedOf(ca)) == 1 })
				}
				if arch := a.s.archivedOf(ca); len(arch) > 0 {
					a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/archived/"+url.PathEscape(arch[0].Member), nil, nil)
					k, b := a.send("web", ca, api.Send{Text: "@H wordtwo"})
					if k != 200 {
						t.Fatalf("send after bring back: %d", k)
					}
					a.waitSaid("web", ca, " @H ", "ok: #"+strconv.FormatInt(b.Seq, 10)+":")
				} else if !old {
					t.Fatal("expected archived entry for new channel node")
				}
			})
		}
	})

	t.Run("LateCloseAfterRRestartDoesNotReArchive", func(t *testing.T) {
		an := startPersistNode(t, t.TempDir())
		rn := startPersistNode(t, t.TempDir())
		a, r := an.liveView(), rn.liveView()
		app := pairLink(t, r, a).App
		ca := makeChannel(t, a, "ca")
		c := addFar(t, a, app, ca, "H")
		waitCond(t, "R synced home", func() bool {
			v, ok := r.s.own.Inspect(c)
			return ok && v.Home == a.s.self+"/"+ca
		})
		// Stop A before archiving so A's Close cannot arrive until after R restarts.
		an.stop()
		on, off := true, false
		r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &on}, nil)
		waitCond(t, "R persisted arch-released", func() bool { return r.s.st.Kept(archReleasedKey(c, a.s.self)) != "" })
		r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &off}, nil)
		rn.stop()
		rn.start()
		r = rn.liveView()
		if r.s.st.Kept(archReleasedKey(c, a.s.self)) == "" {
			t.Fatal("expected arch-released marker to survive R restart")
		}
		// Simulate a late Close arriving after R restarted.
		rm := linkPeer{s: r.s, l: serverlink.Link{App: a.s.self}}
		_ = rm.Close(context.Background(), c)
		st, err := r.s.m.State(c)
		if err != nil || st.Archived {
			t.Fatalf("late Close after R restart re-archived session: st=%+v err=%v", st, err)
		}
		if r.s.st.Kept(archReleasedKey(c, a.s.self)) != "" {
			t.Fatal("expected arch-released marker cleared after Close")
		}
	})

	t.Run("BackOnlyWhereListed", func(t *testing.T) {
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		ca, other := makeChannel(t, a, "ca"), makeChannel(t, a, "other")
		c := addFar(t, a, app, ca, "H")
		waitCond(t, "home", func() bool { v, ok := r.s.own.Inspect(c); return ok && v.Home == a.s.self+"/"+ca })
		mem := r.s.self + "/agent:" + c
		a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+"?archive=1", nil, nil)
		waitCond(t, "archived", func() bool { st, err := r.s.m.State(c); return err == nil && st.Archived })
		for _, m := range []api.NewMember{{Session: c, Node: app}, {Session: c}, {Session: mem}} {
			code := a.do("web", "POST", "/v1/internal/channels/"+other+"/members", m, nil)
			st, _ := r.s.m.State(c)
			if code < 300 || !st.Archived || a.s.ch.In(other, c) {
				t.Fatalf("brought back where not listed: session=%q node=%q code=%d archived=%v inOther=%v", m.Session, m.Node, code, st.Archived, a.s.ch.In(other, c))
			}
		}
		// Bringing it back in the listed channel ca still succeeds.
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/archived/"+url.PathEscape(mem), nil, nil)
		waitCond(t, "restored in ca", func() bool { st, err := r.s.m.State(c); return err == nil && !st.Archived && a.s.ch.In(ca, c) })
	})

	t.Run("PatchBackWithoutChannelRefused", func(t *testing.T) {
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		ca, other := makeChannel(t, a, "ca"), makeChannel(t, a, "other")
		c := addFar(t, a, app, ca, "H")
		waitCond(t, "home synced", func() bool { v, ok := r.s.own.Inspect(c); return ok && v.Home == a.s.self+"/"+ca })
		mem := r.s.self + "/agent:" + c
		a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+"?archive=1", nil, nil)
		waitCond(t, "archived and listed", func() bool {
			st, err := r.s.m.State(c)
			return err == nil && st.Archived && len(a.s.archivedOf(ca)) == 1
		})
		off := false
		if code := a.do("web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &off}, nil); code < 400 {
			t.Fatalf("expected direct unarchive without channel refused, got %d", code)
		}
		if st, err := r.s.m.State(c); err != nil || !st.Archived {
			t.Fatalf("expected session to stay archived on R, st=%+v err=%v", st, err)
		}
		if code := a.do("web", "POST", "/v1/internal/channels/"+other+"/members", api.NewMember{Session: c}, nil); code < 400 {
			t.Fatalf("expected join into unlisted channel refused, got %d", code)
		}
		if st, err := r.s.m.State(c); err != nil || !st.Archived || a.s.ch.In(other, c) {
			t.Fatalf("expected session archived and absent from other, archived=%v inOther=%v err=%v", st.Archived, a.s.ch.In(other, c), err)
		}
	})

	t.Run("BackWhileStopping", func(t *testing.T) {
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		for i := range 6 {
			ca := makeChannel(t, a, "bs"+strconv.Itoa(i))
			nick := "H" + strconv.Itoa(i)
			c := addFar(t, a, app, ca, nick)
			waitCond(t, "home", func() bool { v, ok := r.s.own.Inspect(c); return ok && v.Home == a.s.self+"/"+ca })
			a.send("web", ca, api.Send{Text: "@" + nick + " hello" + strconv.Itoa(i)})
			waitCond(t, "agent runs", func() bool { st, err := r.s.m.State(c); return err == nil && st.Live })
			a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(r.s.self+"/agent:"+c), nil, nil)
			a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Session: c, Node: app, Nick: nick}, nil)
			time.Sleep(500 * time.Millisecond)
			if st, err := r.s.m.State(c); err != nil || (st.Archived && a.s.ch.In(ca, c)) {
				t.Fatalf("round %d: seated in ca yet archived on R (archived=%v err=%v)", i, st.Archived, err)
			}
		}
	})

	t.Run("LocalBackAtOnce", func(t *testing.T) {
		a := start(t)
		for i := range 15 {
			ca := makeChannel(t, a, "lb"+strconv.Itoa(i))
			sid := addLocalAgent(t, a, ca, "L"+strconv.Itoa(i))
			a.want(200, "web", "PATCH", "/v1/internal/sessions/"+sid, map[string]any{"archived": true}, nil)
			a.want(200, "web", "PATCH", "/v1/internal/sessions/"+sid, map[string]any{"archived": false}, nil)
			time.Sleep(150 * time.Millisecond)
			st, err := a.s.m.State(sid)
			v, _ := a.s.own.Inspect(sid)
			if err != nil || st.Archived || (v.Home != "" && !a.s.ch.In(ca, sid)) {
				t.Fatalf("round %d: archived=%v home=%q inCh=%v err=%v", i, st.Archived, v.Home, a.s.ch.In(ca, sid), err)
			}
		}
	})

	t.Run("BackFromListAtOnce", func(t *testing.T) {
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		for i := range 6 {
			ca, cr := makeChannel(t, a, "blA"+strconv.Itoa(i)), makeChannel(t, r, "blR"+strconv.Itoa(i))
			c := addLocalAgent(t, r, cr, "L"+strconv.Itoa(i))
			nick := "H" + strconv.Itoa(i)
			a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Session: c, Node: app, Nick: nick}, nil)
			waitCond(t, "seat synced", func() bool { v, ok := r.s.own.Inspect(c); return ok && len(v.RunsIn) >= 1 })
			on := true
			r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &on}, nil)
			waitCond(t, "listed at A", func() bool { return len(a.s.archivedOf(ca)) == 1 })
			a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/archived/"+url.PathEscape(a.s.archivedOf(ca)[0].Member), nil, nil)
			a.send("web", ca, api.Send{Text: "@" + nick + " word"})
			waitCond(t, "heard at R", func() bool { st, err := r.s.m.State(c); return err == nil && st.Live })
			if st, err := r.s.m.State(c); err != nil || st.Archived || !a.s.ch.In(ca, c) {
				t.Fatalf("round %d: archived=%v inCh=%v err=%v", i, st.Archived, a.s.ch.In(ca, c), err)
			}
		}
	})

	t.Run("NickTakenAfterRestoreDoesNotArchive", func(t *testing.T) {
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		for wi, where := range []string{"alone", "in cr"} {
			other := "Other" + strconv.Itoa(wi)
			ca, cr := makeChannel(t, a, "nt"+where), makeChannel(t, r, "nr"+where)
			c := addFar(t, a, app, ca, "Same"+strconv.Itoa(wi))
			waitCond(t, "home synced", func() bool { v, ok := r.s.own.Inspect(c); return ok && v.Home == a.s.self+"/"+ca })
			on, off := true, false
			r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &on}, nil)
			waitCond(t, "listed at A", func() bool { return len(a.s.archivedOf(ca)) == 1 })
			r.want(200, "web", "PATCH", "/v1/internal/sessions/"+c, api.SessionPatch{Archived: &off}, nil)
			waitCond(t, "unarchived at R", func() bool { st, err := r.s.m.State(c); return err == nil && !st.Archived })
			if where == "in cr" {
				r.want(200, "web", "POST", "/v1/internal/channels/"+cr+"/members", api.NewMember{Session: c, Nick: "R1"}, nil)
			}
			_ = addFar(t, a, app, ca, other)
			code := a.do("web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Session: c, Node: app, Nick: other}, nil)
			if code < 300 {
				t.Fatalf("%s: expected nick conflict refusal, got %d", where, code)
			}
			time.Sleep(400 * time.Millisecond)
			if st, err := r.s.m.State(c); err != nil || st.Archived {
				t.Fatalf("%s: failed join archived session on R: archived=%v err=%v", where, st.Archived, err)
			}
		}
	})

	t.Run("FarArchiveStaleRevConflict", func(t *testing.T) {
		a, c := start(t), start(t)
		pairLink(t, a, c)
		ca := makeChannel(t, a, "home")
		sid := addLocalAgent(t, a, ca, "H")
		v, ok := a.s.own.Inspect(sid)
		if !ok || v.Rev < 1 {
			t.Fatalf("expected initial rev >= 1, got ok=%v v=%+v", ok, v)
		}
		staleRev := v.Rev
		ca2 := makeChannel(t, a, "second")
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca2+"/members", api.NewMember{Session: sid, Nick: "H2"}, nil)
		waitCond(t, "rev bumped after second join", func() bool {
			v2, ok := a.s.own.Inspect(sid)
			return ok && v2.Rev > staleRev
		})
		mem := url.PathEscape(a.s.self + "/agent:" + sid)
		code := c.do("web", "DELETE", "/v1/internal/channels/"+url.PathEscape(a.s.self+"/"+ca)+"/members/"+mem+"?archive=1&expectedRev="+strconv.FormatInt(staleRev, 10), nil, nil)
		if code != http.StatusConflict {
			t.Fatalf("expected 409 for stale expectedRev via peer node, got %d", code)
		}
		if st, err := a.s.m.State(sid); err != nil || st.Archived || !a.s.ch.In(ca, sid) || !a.s.ch.In(ca2, sid) {
			t.Fatalf("stale rev conflict mutated state: archived=%v inCa=%v inCa2=%v err=%v", st.Archived, a.s.ch.In(ca, sid), a.s.ch.In(ca2, sid), err)
		}
	})
}

// reads counts only what the goroutine it was made on asks: the running server's own refreshes ask too.
type reads struct {
	on   string
	n    map[string]int
	open bool
}

func goroutine() string {
	var b [64]byte
	return string(bytes.Fields(b[:runtime.Stack(b[:], false)])[1])
}
func (r *reads) saw(what string) {
	if goroutine() == r.on && r.open {
		r.n[what]++
	}
}

type countOwnStore struct {
	ownershipStore
	*reads
}

func (c *countOwnStore) List() ([]ownership.Record, error) {
	c.saw("records")
	return c.ownershipStore.List()
}
func (c *countOwnStore) ListFarOwnership() (map[string]ownership.FarSnapshot, error) {
	c.saw("far")
	return c.ownershipStore.ListFarOwnership()
}
func (c *countOwnStore) Get(sid string) (ownership.Record, bool, error) {
	c.saw("one record")
	return c.ownershipStore.Get(sid)
}

type countOwnHost struct {
	ownershipHost
	*reads
}

func (c *countOwnHost) AllLocalSeats() (map[string][]ownership.Seat, map[string]bool, error) {
	c.saw("seats")
	return c.ownershipHost.AllLocalSeats()
}
func (c *countOwnHost) LocalChannels(sid string) ([]ownership.Seat, error) {
	c.saw("one session's seats")
	return c.ownershipHost.LocalChannels(sid)
}

func TestWholeListRemoteHeldConstantReads(t *testing.T) {
	measure := func(n int) map[string]int {
		count := &reads{on: goroutine(), n: map[string]int{}}
		a := start(t)
		r := startWith(t, func(s *Server, _ config.Config, _ string) {
			s.own.Close()
			s.own = ownership.New(&countOwnStore{ownershipStore{st: s.st, s: s}, count}, &countOwnHost{ownershipHost{s: s}, count})
			s.m.SetRemoteHeld(s.own.RemoteOnlySet)
		})
		app := pairLink(t, r, a).App
		ca := makeChannel(t, a, "ca")
		cr := makeChannel(t, r, "cr")
		var roMS api.ChannelMembers
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: app, Nick: "RO"}, &roMS)
		remoteOnly := roMS.Members[slices.IndexFunc(roMS.Members, func(m api.ChannelMember) bool { return m.Nick == "RO" })].Session
		waitCond(t, "remote-only synced", func() bool {
			v, ok := r.s.own.Inspect(remoteOnly)
			return ok && v.Home == a.s.self+"/"+ca
		})
		dual := make([]string, 0, n)
		for i := range n {
			sid := addLocalAgent(t, r, cr, "D"+strconv.Itoa(i))
			_ = r.s.m.Stop(context.Background(), sid)
			a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Session: sid, Node: app, Nick: "P" + strconv.Itoa(i)}, nil)
			dual = append(dual, sid)
		}
		waitCond(t, "dual seats synced", func() bool {
			for _, sid := range dual {
				v, ok := r.s.own.Inspect(sid)
				if !ok || !slices.ContainsFunc(v.RunsIn, func(s ownership.Seat) bool { return s.Channel == a.s.self+"/"+ca }) {
					return false
				}
			}
			return true
		})
		count.open = true
		rows, err := r.s.m.List(context.Background())
		count.open = false
		if err != nil {
			t.Fatal(err)
		}
		have := make(map[string]bool, len(rows))
		for _, row := range rows {
			have[row.ID] = true
		}
		if have[remoteOnly] {
			t.Fatalf("n=%d: remote-only session %s leaked into list", n, remoteOnly)
		}
		for _, sid := range dual {
			if !have[sid] {
				t.Fatalf("n=%d: dual-seated session %s missing from list", n, sid)
			}
		}
		return count.n
	}
	few, many := measure(2), measure(20)
	if !maps.Equal(few, many) || few["records"] == 0 || few["one record"]+few["one session's seats"] != 0 {
		t.Fatalf("one rebuild reads %v with 2 agents, %v with 20", few, many)
	}
}

func TestSnapshotParityFolderGone(t *testing.T) {
	a := start(t)
	ch := makeChannel(t, a, "gone-ch")
	normal := addLocalAgent(t, a, ch, "Alive")
	dir := filepath.Join(t.TempDir(), "vanished")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var ms api.ChannelMembers
	a.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "Gone", Cwd: atHost(dir)}, &ms)
	goneSID := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "Gone" })].Session
	_ = a.s.m.Stop(context.Background(), goneSID)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.m.Recheck(context.Background(), goneSID); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "folder marked gone", func() bool {
		st, err := a.s.m.State(goneSID)
		return err == nil && st.Gone
	})

	snap, err := a.s.own.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := a.s.m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var chRow api.Session
	for _, r := range rows {
		if r.ID == ch {
			chRow = r
		}
	}
	for _, ag := range chRow.Agents {
		sole, _ := a.s.own.CheckLeave(ag.Session, ch)
		want := sole && a.s.own.HomeOf(ag.Session) == a.s.ownFullChannel(ch)
		if ag.ArchiveWith != want {
			t.Fatalf("agent %s list ArchiveWith=%v, want %v", ag.Nick, ag.ArchiveWith, want)
		}
		v1, _ := a.s.own.Inspect(ag.Session)
		v2, _ := snap.Inspect(ag.Session)
		if v1.Archived != v2.Archived {
			t.Fatalf("agent %s Inspect.Archived=%v vs snap=%v", ag.Nick, v1.Archived, v2.Archived)
		}
		o1 := a.s.ownershipViewWith(nil, nil, caller{}, ch, ag.Session)
		o2 := a.s.ownershipViewWith(snap, nil, caller{}, ch, ag.Session)
		if !reflect.DeepEqual(o1, o2) {
			t.Fatalf("agent %s ownershipViewWith(nil)=%+v vs ownershipViewWith(snap)=%+v", ag.Nick, o1, o2)
		}
	}
	on := true
	a.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{ch}, Archived: &on}, nil)
	waitCond(t, "normal agent archived", func() bool {
		vis, _ := a.s.st.Visibility()
		for k, row := range vis {
			if k[1] == normal && !row.Shown {
				return true
			}
		}
		return false
	})
	waitCond(t, "folder-gone agent archived", func() bool {
		vis, _ := a.s.st.Visibility()
		for k, row := range vis {
			if k[1] == goneSID && !row.Shown {
				return true
			}
		}
		return false
	})
}

func TestSharedArchiveUsesNonGuestAt(t *testing.T) {
	for _, where := range []string{"local", "far"} {
		t.Run(where, func(t *testing.T) {
			a, r, c := start(t), start(t), start(t)
			pairBoth(t, a, c)
			app := ""
			if where == "far" {
				app = pairLink(t, r, a).App
			}
			sharedDir := filepath.Join(a.work, "shared-"+where)
			otherDir := filepath.Join(a.work, "other-"+where)
			_ = os.MkdirAll(sharedDir, 0o700)
			_ = os.MkdirAll(otherDir, 0o700)
			var caObj, cbObj, coObj satori.Channel
			a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]string{"name": "home-" + where}, "_data": map[string]string{"cwd": atHost(sharedDir)}}, &caObj)
			a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]string{"name": "second-" + where}, "_data": map[string]string{"cwd": atHost(sharedDir)}}, &cbObj)
			a.wantSat(200, "web", "channel.create", map[string]any{"data": map[string]string{"name": "unshared-" + where}, "_data": map[string]string{"cwd": atHost(otherDir)}}, &coObj)
			ca, cb := caObj.ID, cbObj.ID
			gShared, _ := a.s.guildOf(ca)
			gOther, _ := a.s.guildOf(coObj.ID)

			al, ok := a.s.links.Of(c.s.self)
			if !ok {
				t.Fatal("missing link from A to C")
			}
			setCGrant := func(g api.MachineGrant) {
				for _, login := range []string{gate.HostID, c.s.meID()} {
					if login != "" {
						a.want(200, "socket", "PUT", grantPath("link:"+al, c.s.personID(login)), g, nil)
					}
				}
			}

			var sid, mem string
			var owner *live
			if where == "local" {
				sid = addLocalAgent(t, a, ca, "H")
				a.want(200, "web", "POST", "/v1/internal/channels/"+cb+"/members", api.NewMember{Session: sid, Nick: "H2"}, nil)
				owner = a
				mem = a.s.self + "/agent:" + sid
			} else {
				var ms api.ChannelMembers
				a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: app, Nick: "H"}, &ms)
				sid = ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "H" })].Session
				a.want(200, "web", "POST", "/v1/internal/channels/"+cb+"/members", api.NewMember{Session: sid, Node: app, Nick: "H2"}, nil)
				owner = r
				mem = r.s.self + "/agent:" + sid
				waitCond(t, "R tracks home and second channel", func() bool {
					v, ok := r.s.own.Inspect(sid)
					return ok && v.Home == a.s.self+"/"+ca && len(v.RunsIn) == 2
				})
			}
			farPath := "/v1/internal/channels/" + url.PathEscape(a.s.self+"/"+ca) + "/members"
			getOwn := func() *api.Ownership {
				var ms api.ChannelMembers
				c.want(200, "web", "GET", farPath, nil, &ms)
				i := slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Session == sid })
				if i < 0 {
					return nil
				}
				return ms.Members[i].Ownership
			}
			var raw string

			// 1. Linked user with ordinary (no Bash) grant on shared guild: canArchive=false, DELETE ?archive=1 -> 403.
			setCGrant(api.MachineGrant{Guilds: []int64{gShared}, Harness: []string{"*"}})
			waitCond(t, "C sees ownership", func() bool { o := getOwn(); return o != nil && o.Rev > 0 })
			o := getOwn()
			if o.CanArchive {
				t.Fatalf("ordinary linked user unexpectedly got canArchive=true: %+v", o)
			}
			if code := c.do("web", "DELETE", farPath+"/"+url.PathEscape(mem)+"?archive=1&expectedRev="+strconv.FormatInt(o.Rev, 10), nil, &raw); code != 403 {
				t.Fatalf("ordinary linked user archive expected 403, got %d: %s", code, raw)
			}

			// 2. Linked user with Bash+Admin on a DIFFERENT guild (not sharing ca's guild): refused.
			a.want(200, "socket", "PUT", grantPath("link:"+al, c.s.self+"/*"), api.MachineGrant{Guilds: []int64{gOther}, Harness: []string{"*"}}, nil)
			setCGrant(api.MachineGrant{Guilds: []int64{gOther}, Bash: true, Admin: true, Harness: []string{"*"}})
			if code := c.do("web", "DELETE", farPath+"/"+url.PathEscape(mem)+"?archive=1&expectedRev="+strconv.FormatInt(o.Rev, 10), nil, &raw); code != 403 {
				t.Fatalf("unshared-guild linked user archive expected 403, got %d: %s", code, raw)
			}

			// 3. Local user on A with Bash ONLY in gOther: nonGuest is true, nonGuestAt(ca) is false.
			localOther := a.addGuest("ogb")
			a.want(200, "socket", "PUT", grantPath(store.Host, a.s.personID(localOther)), api.MachineGrant{Guilds: []int64{gOther}, Harness: []string{"codex"}}, nil)
			cOther := caller{Identity: a.s.webWho(localOther, "")}
			if !a.s.nonGuest(cOther) || a.s.nonGuestAt(cOther, ca) {
				t.Fatalf("expected nonGuest=true and nonGuestAt(ca)=false for local user scoped to gOther")
			}
			if ov := a.s.ownershipViewWith(nil, nil, cOther, ca, sid); ov == nil || ov.CanArchive {
				t.Fatalf("local user with Bash only in another guild got canArchive=true: %+v", ov)
			}
			var rawLocal string
			if code := a.asLogin(a.s.webToken, localOther, "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+"?archive=1", nil, &rawLocal); code != 403 && code != 422 {
				t.Fatalf("local user scoped to gOther archive expected 403/422, got %d: %s", code, rawLocal)
			}
			if !a.s.ch.In(ca, sid) || !a.s.ch.In(cb, sid) {
				t.Fatalf("local user scoped to gOther unexpectedly changed membership")
			}

			// 4. Linked user with Bash+Admin on gShared: canArchive=true, DELETE ?archive=1 succeeds (200) across both channels.
			setCGrant(api.MachineGrant{Guilds: []int64{gShared}, Bash: true, Admin: true, Harness: []string{"*"}})
			o = getOwn()
			if o == nil || !o.CanArchive {
				t.Fatalf("linked Bash user on shared guild expected canArchive=true, got %+v", o)
			}
			c.want(200, "web", "DELETE", farPath+"/"+url.PathEscape(mem)+"?archive=1&expectedRev="+strconv.FormatInt(o.Rev, 10), nil, nil)
			waitCond(t, "shared agent archived from both channels", func() bool {
				v, ok := owner.s.own.Inspect(sid)
				return ok && v.Archived && !a.s.ch.In(ca, sid) && !a.s.ch.In(cb, sid)
			})
		})
	}
}

type peekConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekConn) Read(p []byte) (int, error) { return c.r.Read(p) }

type onceListener struct {
	conn net.Conn
	done bool
	addr net.Addr
}

func (l *onceListener) Accept() (net.Conn, error) {
	if l.done {
		return nil, net.ErrClosed
	}
	l.done = true
	return l.conn, nil
}
func (l *onceListener) Close() error   { return nil }
func (l *onceListener) Addr() net.Addr { return l.addr }

// pairLegacyLink pairs r (running node) and a (channel node) through a test-only
// proxy over /v1/internal/link/peer that intercepts /v1/internal/link/sessions
// inside yamux and strips GivesOwnership from Hello.Gives and Hello.Takes so both
// sides treat each other as legacy nodes without modifying production code.
func pairLegacyLink(t *testing.T, r, a *live) *sessions.Remote {
	t.Helper()
	rm, _ := pairLegacyLinkClose(t, r, a)
	return rm
}

func pairLegacyLinkClose(t *testing.T, r, a *live) (*sessions.Remote, func()) {
	t.Helper()
	return pairProxiedLink(t, r, a, false)
}

func pairProxiedLink(t *testing.T, r, a *live, keepOwnership bool) (*sessions.Remote, func()) {
	t.Helper()
	target, err := url.Parse(a.base)
	if err != nil {
		t.Fatal(err)
	}
	pctx, pcancel := context.WithCancel(context.Background())
	rp := httputil.NewSingleHostReverseProxy(target)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if pctx.Err() != nil {
			http.Error(w, "proxy closed", http.StatusBadGateway)
			return
		}
		if req.URL.Path != "/v1/internal/link/peer" {
			rp.ServeHTTP(w, req)
			return
		}
		upWS, err := websocket.Accept(w, req, nil)
		if err != nil {
			return
		}
		upWS.SetReadLimit(-1)
		ctx, cancel := context.WithCancel(req.Context())
		defer cancel()
		go func() {
			select {
			case <-pctx.Done():
				cancel()
			case <-ctx.Done():
			}
		}()
		dialHdr := http.Header{}
		for _, k := range []string{"Authorization", serverlink.PeerDialerHeader} {
			if vs := req.Header.Values(k); len(vs) > 0 {
				dialHdr[k] = vs
			}
		}
		downWS, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(a.base, "http")+"/v1/internal/link/peer", &websocket.DialOptions{HTTPHeader: dialHdr})
		if err != nil {
			_ = upWS.CloseNow()
			return
		}
		downWS.SetReadLimit(-1)
		yCfg := func() *yamux.Config {
			c := yamux.DefaultConfig()
			c.MaxStreamWindowSize = 2 << 20
			c.LogOutput = io.Discard
			return c
		}
		yUp, err := yamux.Server(websocket.NetConn(ctx, upWS, websocket.MessageBinary), yCfg())
		if err != nil {
			_ = upWS.CloseNow()
			_ = downWS.CloseNow()
			return
		}
		defer yUp.Close()
		yDown, err := yamux.Client(websocket.NetConn(ctx, downWS, websocket.MessageBinary), yCfg())
		if err != nil {
			_ = upWS.CloseNow()
			_ = downWS.CloseNow()
			return
		}
		defer yDown.Close()
		go func() {
			<-ctx.Done()
			_ = upWS.CloseNow()
			_ = downWS.CloseNow()
			_ = yUp.Close()
			_ = yDown.Close()
		}()
		pipe := func(c1, c2 net.Conn) {
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = io.Copy(c2, c1)
				_ = c2.Close()
			}()
			_, _ = io.Copy(c1, c2)
			_ = c1.Close()
			<-done
		}
		forward := func(in net.Conn, dstY *yamux.Session) {
			br := bufio.NewReader(in)
			line, _ := br.ReadString('\n')
			pc := &peekConn{Conn: in, r: bufio.NewReader(io.MultiReader(strings.NewReader(line), br))}
			if !strings.HasPrefix(line, "GET "+sessions.Path+" ") {
				out, err := dstY.Open()
				if err != nil {
					_ = in.Close()
					return
				}
				pipe(pc, out)
				return
			}
			// Intercept sessions WebSocket and strip GivesOwnership from Hello both ways.
			srv := &http.Server{Handler: http.HandlerFunc(func(sw http.ResponseWriter, sr *http.Request) {
				cu, err := websocket.Accept(sw, sr, &websocket.AcceptOptions{Subprotocols: []string{sessions.BinaryProtocol}})
				if err != nil {
					return
				}
				defer cu.CloseNow()
				cu.SetReadLimit(64 << 20)
				hdr := http.Header{}
				for _, k := range []string{"Authorization", revive.MachineHeader} {
					if vs := sr.Header.Values(k); len(vs) > 0 {
						hdr[k] = vs
					}
				}
				var sub []string
				if sp := cu.Subprotocol(); sp != "" {
					sub = []string{sp}
				}
				hc := &http.Client{Transport: &http.Transport{
					DialContext: func(context.Context, string, string) (net.Conn, error) { return dstY.Open() },
				}}
				cd, _, err := websocket.Dial(sr.Context(), "ws://peer"+sessions.Path, &websocket.DialOptions{
					HTTPClient:   hc,
					HTTPHeader:   hdr,
					Subprotocols: sub,
				})
				if err != nil {
					return
				}
				defer cd.CloseNow()
				cd.SetReadLimit(64 << 20)
				sctx, scancel := context.WithCancel(sr.Context())
				defer scancel()
				upW, downW := sessions.NewWS(cu), sessions.NewWS(cd)
				pump := func(src, dst *sessions.WS) {
					defer scancel()
					for {
						msg, err := src.Read(sctx)
						if err != nil {
							return
						}
						if msg.Hello != nil && !keepOwnership {
							msg.Hello.Gives = slices.DeleteFunc(slices.Clone(msg.Hello.Gives), func(s string) bool { return s == sessions.GivesOwnership })
							msg.Hello.Takes = slices.DeleteFunc(slices.Clone(msg.Hello.Takes), func(s string) bool { return s == sessions.GivesOwnership })
						}
						if !keepOwnership && msg.M == "Open" && len(msg.A) > 0 {
							var open map[string]any
							if json.Unmarshal(msg.A[0], &open) == nil {
								// A real legacy peer never sends Open.ChannelID.
								delete(open, "channel_id")
								delete(open, "channelId")
								if b, err := json.Marshal(open); err == nil {
									msg.A[0] = b
								}
							}
						}
						if err := dst.Write(sctx, msg); err != nil {
							return
						}
					}
				}
				go pump(upW, downW)
				pump(downW, upW)
			})}
			_ = srv.Serve(&onceListener{conn: pc, addr: in.LocalAddr()})
		}
		go func() {
			for {
				sDown, err := yDown.Accept()
				if err != nil {
					return
				}
				go forward(sDown, yUp)
			}
		}()
		for {
			sUp, err := yUp.Accept()
			if err != nil {
				return
			}
			go forward(sUp, yDown)
		}
	}))
	t.Cleanup(func() { pcancel(); proxy.CloseClientConnections(); proxy.Close() })
	rm := pairLinkTo(t, r, a, proxy.URL)
	if !keepOwnership && (r.s.peerOwnership(a.s.self) || a.s.peerOwnership(rm.App)) {
		t.Fatalf("pairLegacyLink did not strip GivesOwnership: r=%v a=%v", r.s.peerOwnership(a.s.self), a.s.peerOwnership(rm.App))
	}
	closeProxy := func() {
		pcancel()
		proxy.CloseClientConnections()
		proxy.Close()
	}
	return rm, closeProxy
}

func TestLegacyFarArchiveErrors(t *testing.T) {
	// Helper creates a proxied link pair with a far agent in ca (and optionally cb).
	setup := func(t *testing.T, keepOwnership, multi bool) (a, r *live, app, ca, cb, sid, mem string, closeProxy func()) {
		t.Helper()
		a, r = start(t), start(t)
		var rm *sessions.Remote
		rm, closeProxy = pairProxiedLink(t, r, a, keepOwnership)
		app = rm.App
		ca = makeChannel(t, a, "home")
		var ms api.ChannelMembers
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: app, Nick: "Leg"}, &ms)
		sid = ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "Leg" })].Session
		mem = r.s.self + "/agent:" + sid
		if multi {
			cb = makeChannel(t, a, "other")
			a.want(200, "web", "POST", "/v1/internal/channels/"+cb+"/members", api.NewMember{Session: sid, Node: app, Nick: "Leg2"}, nil)
		}
		return
	}
	revokeOnR := func(t *testing.T, a, r *live) {
		t.Helper()
		l, ok := r.s.links.ByApp(a.s.self)
		if !ok {
			t.Fatal("missing link from R to A")
		}
		r.want(200, "socket", "DELETE", grantPath("link:"+l.ID, a.s.self+"/*"), nil, nil)
	}
	checkArchiveRefused := func(t *testing.T, a, r *live, ca, cb, sid, mem string) {
		t.Helper()
		var body string
		code := a.do("web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+"?archive=1", nil, &body)
		if code != http.StatusForbidden || !strings.Contains(body, "message") {
			t.Fatalf("expected 403 refusal with reason, got %d: %s", code, body)
		}
		if !a.s.ch.In(ca, sid) {
			t.Fatalf("agent left home channel %s after refusal", ca)
		}
		if cb != "" && !a.s.ch.In(cb, sid) {
			t.Fatalf("agent left other channel %s after refusal", cb)
		}
		if len(a.s.archivedOf(ca)) != 0 || (cb != "" && len(a.s.archivedOf(cb)) != 0) {
			t.Fatalf("agent wrongly added to archived list after refusal")
		}
		if st, err := r.s.m.State(sid); err != nil || st.Archived {
			t.Fatalf("running node state changed after refusal: archived=%v err=%v", st.Archived, err)
		}
	}
	checkPlainLeaveOnRefusal := func(t *testing.T, a, r *live, ca, sid, mem string) {
		t.Helper()
		var body string
		code := a.do("web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem), nil, &body)
		if code != http.StatusOK {
			t.Fatalf("plain leave when legacy peer refuses expected 200, got %d: %s", code, body)
		}
		if a.s.ch.In(ca, sid) {
			t.Fatalf("agent stayed in channel %s after plain leave", ca)
		}
		if len(a.s.archivedOf(ca)) != 0 {
			t.Fatalf("agent wrongly added to archived list when peer refused stopping")
		}
		if st, err := r.s.m.State(sid); err != nil || st.Archived {
			t.Fatalf("running node unexpectedly archived after refusal: archived=%v err=%v", st.Archived, err)
		}
	}

	t.Run("RefusedArchiveFlagSingle", func(t *testing.T) {
		a, r, _, ca, cb, sid, mem, _ := setup(t, false, false)
		revokeOnR(t, a, r)
		checkArchiveRefused(t, a, r, ca, cb, sid, mem)
	})
	t.Run("RefusedArchiveFlagMulti", func(t *testing.T) {
		a, r, _, ca, cb, sid, mem, _ := setup(t, false, true)
		revokeOnR(t, a, r)
		checkArchiveRefused(t, a, r, ca, cb, sid, mem)
	})
	t.Run("RefusedPlainLeaveSole", func(t *testing.T) {
		a, r, _, ca, _, sid, mem, _ := setup(t, false, false)
		revokeOnR(t, a, r)
		checkPlainLeaveOnRefusal(t, a, r, ca, sid, mem)
	})
	t.Run("RefusedPlainLeaveLastUnarchived", func(t *testing.T) {
		a, r, _, ca, cb, sid, mem, _ := setup(t, false, true)
		on := true
		a.want(200, "web", "POST", "/v1/internal/channels/archive", api.ArchiveChannels{Channels: []string{cb}, Archived: &on}, nil)
		revokeOnR(t, a, r)
		checkPlainLeaveOnRefusal(t, a, r, ca, sid, mem)
	})
	t.Run("AcceptedArchive", func(t *testing.T) {
		for _, tc := range []struct{ name, q string }{{"archive-flag", "?archive=1"}, {"plain-leave", ""}} {
			q := tc.q
			t.Run(tc.name, func(t *testing.T) {
				a, r, _, ca, _, sid, mem, _ := setup(t, false, false)
				a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+q, nil, nil)
				waitCond(t, "legacy accepted archive", func() bool {
					st, err := r.s.m.State(sid)
					return err == nil && st.Archived && !a.s.ch.In(ca, sid) && len(a.s.archivedOf(ca)) == 1
				})
			})
		}
	})
	t.Run("UnreachableStillRemoves", func(t *testing.T) {
		for _, peer := range []struct {
			name string
			keep bool
			how  string
		}{
			{"legacy-offline", false, "offline"},
			{"legacy-deleted", false, "deleted"},
			{"new-deleted", true, "deleted"},
		} {
			for _, tc := range []struct{ name, q string }{{"plain-leave", ""}, {"archive-flag", "?archive=1"}} {
				t.Run(peer.name+"/"+tc.name, func(t *testing.T) {
					a, r, app, ca, _, sid, mem, closeProxy := setup(t, peer.keep, false)
					if peer.keep {
						waitCond(t, "new peer ownership synced", func() bool {
							v, ok := r.s.own.Inspect(sid)
							return ok && v.Home == a.s.self+"/"+ca
						})
					}
					if peer.how == "deleted" {
						l, ok := a.s.links.ByApp(app)
						if !ok {
							t.Fatal("missing link on A")
						}
						a.want(200, "socket", "DELETE", "/v1/internal/serverlinks/"+l.ID, nil, nil)
					} else {
						closeProxy()
					}
					waitCond(t, "running node offline", func() bool {
						return !a.s.far.Remote(app).Online()
					})
					if !a.s.ch.In(ca, sid) {
						t.Fatalf("agent unexpectedly removed when link went %s", peer.how)
					}
					a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+tc.q, nil, nil)
					if a.s.ch.In(ca, sid) {
						t.Fatalf("agent stayed in channel %s after unreachable %s", ca, tc.name)
					}
				})
			}
		}
	})
	t.Run("NewPeerOfflineKeeps503ForArchiveOnly", func(t *testing.T) {
		a, r, app, ca, _, sid, mem, closeProxy := setup(t, true, false)
		waitCond(t, "new peer ownership synced", func() bool {
			v, ok := r.s.own.Inspect(sid)
			return ok && v.Home == a.s.self+"/"+ca
		})
		closeProxy()
		waitCond(t, "running node offline", func() bool {
			return !a.s.far.Remote(app).Online()
		})
		var body string
		code := a.do("web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+"?archive=1", nil, &body)
		if code != http.StatusServiceUnavailable || !strings.Contains(body, "running node is offline; use remove only to leave this channel") {
			t.Fatalf("new peer offline ?archive=1 expected 503, got %d: %s", code, body)
		}
		a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem), nil, nil)
		if a.s.ch.In(ca, sid) {
			t.Fatalf("agent stayed in channel %s after plain leave", ca)
		}
	})
	t.Run("PlainLeaveNotMemberDoesNotClose", func(t *testing.T) {
		a, r, _, ca, _, sid, mem, _ := setup(t, false, false)
		cx := makeChannel(t, a, "not-in")
		var body string
		if code := a.do("web", "DELETE", "/v1/internal/channels/"+cx+"/members/"+url.PathEscape(mem), nil, &body); code == http.StatusOK {
			t.Fatalf("expected error removing non-member, got 200: %s", body)
		}
		if !a.s.ch.In(ca, sid) {
			t.Fatalf("agent left %s when removed from unrelated channel", ca)
		}
		if st, err := r.s.m.State(sid); err != nil || st.Archived {
			t.Fatalf("running node stopped agent for unrelated channel removal: archived=%v err=%v", st.Archived, err)
		}
	})
}

func grantPersonOnly(t *testing.T, a, r *live) (linkID, person string) {
	t.Helper()
	l, ok := r.s.links.ByApp(a.s.self)
	if !ok {
		t.Fatal("missing link from R to A")
	}
	r.want(200, "socket", "DELETE", grantPath("link:"+l.ID, a.s.self+"/*"), nil, nil)
	person = a.s.personID(a.s.meID())
	r.want(200, "socket", "PUT", grantPath("link:"+l.ID, person), api.MachineGrant{All: true, Bash: true, Admin: true, Harness: []string{"*"}}, nil)
	return l.ID, person
}

func TestPersonOnlyLegacyChannelArchive(t *testing.T) {
	setup := func(t *testing.T) (a, r *live, linkID, person, ca, sid string) {
		t.Helper()
		a, r = start(t), start(t)
		rm := pairLegacyLink(t, r, a)
		linkID, person = grantPersonOnly(t, a, r)
		ca = makeChannel(t, a, "home")
		var ms api.ChannelMembers
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "LegP"}, &ms)
		sid = ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "LegP" })].Session
		return
	}
	for _, tc := range []struct {
		name string
		arch func(a *live, ca string)
	}{
		{"SingleChannelArchive", func(a *live, ca string) {
			a.wantSat(200, "web", "channel.update", map[string]any{"channel_id": ca, "_data": map[string]any{"archived": true}}, nil)
		}},
		{"BatchChannelArchive", func(a *live, ca string) {
			a.want(200, "web", "POST", "/v1/internal/channels/archive", map[string]any{"channels": []string{ca}, "archived": true}, nil)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, r, _, _, ca, sid := setup(t)
			tc.arch(a, ca)
			waitCond(t, "legacy running node archived", func() bool {
				st, err := r.s.m.State(sid)
				return err == nil && st.Archived
			})
			if st, err := a.s.m.State(ca); err != nil || !st.Archived {
				t.Fatalf("channel %s not archived: archived=%v err=%v", ca, st.Archived, err)
			}
			if a.s.ch.In(ca, sid) {
				t.Fatalf("agent %s still seated in archived channel %s", sid, ca)
			}
		})
		t.Run(tc.name+"_NoPermissionKeepsChannelArchived", func(t *testing.T) {
			a, r, linkID, person, ca, sid := setup(t)
			r.want(200, "socket", "DELETE", grantPath("link:"+linkID, person), nil, nil)
			tc.arch(a, ca)
			if st, err := a.s.m.State(ca); err != nil || !st.Archived {
				t.Fatalf("channel %s should stay archived when operator lacks peer permission: archived=%v err=%v", ca, st.Archived, err)
			}
			time.Sleep(150 * time.Millisecond)
			if st, err := r.s.m.State(sid); err != nil || st.Archived {
				t.Fatalf("running node should stay active without permission: archived=%v err=%v", st.Archived, err)
			}
		})
	}
}

func TestPersonOnlyBringBackAndClear(t *testing.T) {
	setup := func(t *testing.T) (a, r *live, app, ca, sid, mem string) {
		t.Helper()
		a, r = start(t), start(t)
		rm, _ := pairProxiedLink(t, r, a, true)
		grantPersonOnly(t, a, r)
		app = rm.App
		ca = makeChannel(t, a, "home")
		var ms api.ChannelMembers
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: app, Nick: "V"}, &ms)
		sid = ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "V" })].Session
		mem = r.s.self + "/agent:" + sid
		waitCond(t, "ownership synced to R", func() bool {
			v, ok := r.s.own.Inspect(sid)
			return ok && v.Home == a.s.self+"/"+ca
		})
		return
	}
	assertReplies := func(t *testing.T, a *live, ca, nick, tag string) {
		t.Helper()
		code, sr := a.send("web", ca, api.Send{Text: "@" + nick + " " + tag})
		if code != 200 {
			t.Fatalf("send %s: %d", tag, code)
		}
		a.waitSaid("web", ca, " @"+nick+" ", "ok: #"+strconv.FormatInt(sr.Seq, 10)+":")
	}
	waitArchived := func(t *testing.T, a, r *live, ca, sid string) {
		t.Helper()
		waitCond(t, "archived on R and listed on A", func() bool {
			st, err := r.s.m.State(sid)
			if err != nil || !st.Archived || a.s.ch.In(ca, sid) {
				return false
			}
			for _, am := range a.s.archivedOf(ca) {
				if am.Member == r.s.self+"/agent:"+sid {
					return true
				}
			}
			return false
		})
	}
	waitBroughtBack := func(t *testing.T, a, r *live, ca, sid string) {
		t.Helper()
		waitCond(t, "unarchived on R and seated on A", func() bool {
			st, err := r.s.m.State(sid)
			return err == nil && !st.Archived && a.s.ch.In(ca, sid)
		})
		if st, err := r.s.m.State(sid); err != nil || st.Archived {
			t.Fatalf("expected running on R after bring-back: archived=%v err=%v", st.Archived, err)
		}
	}

	t.Run("ArchiveAgentThenBringBack", func(t *testing.T) {
		a, r, _, ca, sid, mem := setup(t)
		a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+"?archive=1", nil, nil)
		waitArchived(t, a, r, ca, sid)
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/archived/"+url.PathEscape(mem), nil, nil)
		waitBroughtBack(t, a, r, ca, sid)
		assertReplies(t, a, ca, "V", "after-bring-back")
		a.idle(sid)
		a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(mem)+"?archive=1", nil, nil)
		waitArchived(t, a, r, ca, sid)
	})

	t.Run("ArchiveChannelRestoreThenBringBack", func(t *testing.T) {
		a, r, _, ca, sid, mem := setup(t)
		a.want(200, "web", "POST", "/v1/internal/channels/archive", map[string]any{"channels": []string{ca}, "archived": true}, nil)
		waitArchived(t, a, r, ca, sid)
		a.want(200, "web", "POST", "/v1/internal/channels/archive", map[string]any{"channels": []string{ca}, "archived": false}, nil)
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/archived/"+url.PathEscape(mem), nil, nil)
		waitBroughtBack(t, a, r, ca, sid)
		assertReplies(t, a, ca, "V", "after-ch-restore")
		a.idle(sid)
		a.want(200, "web", "POST", "/v1/internal/channels/archive", map[string]any{"channels": []string{ca}, "archived": true}, nil)
		waitArchived(t, a, r, ca, sid)
	})

	t.Run("ArchiveInRunningNodeChannelThenBringBackFromChannelNode", func(t *testing.T) {
		a, r := start(t), start(t)
		rm, _ := pairProxiedLink(t, r, a, true)
		grantPersonOnly(t, a, r)
		cr := makeChannel(t, r, "rhome")
		ca := makeChannel(t, a, "ahome")
		var ms api.ChannelMembers
		r.want(200, "web", "POST", "/v1/internal/channels/"+cr+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "VR"}, &ms)
		sid := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "VR" })].Session
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Session: sid, Node: rm.App, Nick: "VA"}, nil)
		waitCond(t, "both seats synced", func() bool {
			v, ok := r.s.own.Inspect(sid)
			return ok && v.Home == r.s.self+"/"+cr && len(v.RunsIn) >= 2
		})
		memR := r.s.self + "/agent:" + sid
		r.want(200, "web", "DELETE", "/v1/internal/channels/"+cr+"/members/"+url.PathEscape(memR)+"?archive=1", nil, nil)
		waitArchived(t, a, r, ca, sid)
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/archived/"+url.PathEscape(memR), nil, nil)
		waitBroughtBack(t, a, r, ca, sid)
		assertReplies(t, a, ca, "VA", "after-r-archive-bring-back")
	})

	t.Run("ClearFromChannelNode", func(t *testing.T) {
		a, r, app, ca, sid, _ := setup(t)
		assertReplies(t, a, ca, "V", "before")
		a.idle(sid)
		code, cr := a.send("web", ca, api.Send{Text: "@V /clear"})
		if code != 200 || !cr.Command {
			t.Fatalf("@V /clear: %d %+v", code, cr)
		}
		var nid string
		waitCond(t, "channel switched to cleared session", func() bool {
			if a.s.ch.In(ca, sid) {
				return false
			}
			for _, x := range a.s.ch.Agents(ca) {
				if x != sid {
					nid = x
					return true
				}
			}
			return false
		})
		if got := a.s.far.Far(nid); got != app {
			t.Fatalf("cleared far app=%q want %q", got, app)
		}
		if st, err := r.s.m.State(sid); err != nil || !st.Archived {
			t.Fatalf("old session %s should be archived on R: archived=%v err=%v", sid, st.Archived, err)
		}
		if st, err := r.s.m.State(nid); err != nil || st.Archived {
			t.Fatalf("new session %s should be active on R: archived=%v err=%v", nid, st.Archived, err)
		}
		assertReplies(t, a, ca, "V", "after-clear-a")
	})

	t.Run("ClearFromRunningNode", func(t *testing.T) {
		a, r, app, ca, sid, _ := setup(t)
		cr := makeChannel(t, r, "rside")
		r.want(200, "web", "POST", "/v1/internal/channels/"+cr+"/members", api.NewMember{Session: sid, Nick: "VR"}, nil)
		waitCond(t, "two seats synced", func() bool {
			v, ok := r.s.own.Inspect(sid)
			return ok && len(v.RunsIn) >= 2
		})
		assertReplies(t, a, ca, "V", "before-r")
		a.idle(sid)
		code, crResp := r.send("web", cr, api.Send{Text: "@VR /clear"})
		if code != 200 || !crResp.Command {
			t.Fatalf("@VR /clear: %d %+v", code, crResp)
		}
		var nid string
		waitCond(t, "A switched to cleared session from R", func() bool {
			if a.s.ch.In(ca, sid) {
				return false
			}
			for _, x := range a.s.ch.Agents(ca) {
				if x != sid {
					nid = x
					return true
				}
			}
			return false
		})
		if got := a.s.far.Far(nid); got != app {
			t.Fatalf("cleared far app=%q want %q", got, app)
		}
		if st, err := r.s.m.State(sid); err != nil || !st.Archived {
			t.Fatalf("old session %s should be archived on R: archived=%v err=%v", sid, st.Archived, err)
		}
		if st, err := r.s.m.State(nid); err != nil || st.Archived {
			t.Fatalf("new session %s should be active on R: archived=%v err=%v", nid, st.Archived, err)
		}
		assertReplies(t, a, ca, "V", "after-clear-r")
	})

	t.Run("NotInRecoverableListRefused", func(t *testing.T) {
		a, r, app, ca, sid, mem := setup(t)
		// Case 1: peer still holds sid (archived via channel archive where Close had no caller).
		a.want(200, "web", "POST", "/v1/internal/channels/archive", map[string]any{"channels": []string{ca}, "archived": true}, nil)
		waitArchived(t, a, r, ca, sid)
		cb := makeChannel(t, a, "unrelated")
		if code := a.do("web", "POST", "/v1/internal/channels/"+cb+"/members", api.NewMember{Session: sid, Node: app, Nick: "Bad"}, nil); code != http.StatusForbidden {
			t.Fatalf("held archived session joined unrelated channel: got %d want 403", code)
		}
		if code := a.do("web", "POST", "/v1/internal/channels/"+cb+"/archived/"+url.PathEscape(mem), nil, nil); code != http.StatusUnprocessableEntity {
			t.Fatalf("held archived session restored from unrelated archived list: got %d want 422", code)
		}
		if st, err := r.s.m.State(sid); err != nil || !st.Archived {
			t.Fatalf("held archived session should remain archived after refusal: archived=%v err=%v", st.Archived, err)
		}
		// Case 2: R-local session never in ca's archived list.
		cr := makeChannel(t, r, "rlocal")
		var ms api.ChannelMembers
		r.want(200, "web", "POST", "/v1/internal/channels/"+cr+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "OnlyR"}, &ms)
		rid := ms.Members[slices.IndexFunc(ms.Members, func(m api.ChannelMember) bool { return m.Nick == "OnlyR" })].Session
		r.want(200, "web", "DELETE", "/v1/internal/channels/"+cr+"/members/"+url.PathEscape(r.s.self+"/agent:"+rid)+"?archive=1", nil, nil)
		waitCond(t, "rid archived on R", func() bool {
			st, err := r.s.m.State(rid)
			return err == nil && st.Archived
		})
		if code := a.do("web", "POST", "/v1/internal/channels/"+cb+"/members", api.NewMember{Session: rid, Node: app, Nick: "BadR"}, nil); code != http.StatusForbidden {
			t.Fatalf("unseated archived session joined unrelated channel: got %d want 403", code)
		}
		if st, err := r.s.m.State(rid); err != nil || !st.Archived {
			t.Fatalf("unseated archived session should remain archived after refusal: archived=%v err=%v", st.Archived, err)
		}
	})
}

func TestFolderGoneKeepsSeats(t *testing.T) {
	hideDir := func(t *testing.T, r *live, sid string) (orig, bak string) {
		t.Helper()
		_ = r.s.m.Stop(t.Context(), sid)
		st, err := r.s.m.State(sid)
		if err != nil {
			t.Fatalf("state %s: %v", sid, err)
		}
		orig = st.Cwd
		bak = filepath.Join(filepath.Dir(orig), "gone-bak-"+sid)
		if err := os.Rename(orig, bak); err != nil {
			t.Fatalf("rename %s -> %s: %v", orig, bak, err)
		}
		t.Cleanup(func() {
			if _, err := os.Stat(orig); os.IsNotExist(err) {
				_ = os.Rename(bak, orig)
			}
		})
		if _, err := r.s.m.Recheck(t.Context(), sid); err != nil {
			t.Fatalf("recheck gone %s: %v", sid, err)
		}
		waitCond(t, "folder marked gone", func() bool {
			s, err := r.s.m.State(sid)
			return err == nil && s.Gone
		})
		return orig, bak
	}
	restoreDir := func(t *testing.T, r *live, sid, orig, bak string) {
		t.Helper()
		if err := os.Rename(bak, orig); err != nil {
			t.Fatalf("restore %s -> %s: %v", bak, orig, err)
		}
		if _, err := r.s.m.Recheck(t.Context(), sid); err != nil {
			t.Fatalf("recheck restored %s: %v", sid, err)
		}
		waitCond(t, "folder restored", func() bool {
			s, err := r.s.m.State(sid)
			return err == nil && !s.Gone && !s.Archived
		})
	}

	for _, who := range []string{"none", "channel node", "running node", "rename"} {
		t.Run("Restart_"+strings.ReplaceAll(who, " ", "_"), func(t *testing.T) {
			a, r := startPersistNode(t, t.TempDir()), startPersistNode(t, t.TempDir())
			al, rl := a.liveView(), r.liveView()
			rm := pairLink(t, rl, al)
			ca, cb := makeChannel(t, al, "ca"), makeChannel(t, al, "cb")
			var ms api.ChannelMembers
			al.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "H"}, &ms)
			sid := ms.Members[slices.IndexFunc(ms.Members, func(y api.ChannelMember) bool { return y.Nick == "H" })].Session
			al.want(200, "web", "POST", "/v1/internal/channels/"+cb+"/members", api.NewMember{Session: sid, Node: rm.App, Nick: "H2"}, nil)
			waitCond(t, "two seats synced", func() bool {
				v, ok := rl.s.own.Inspect(sid)
				return ok && len(v.RunsIn) == 2
			})
			orig, bak := hideDir(t, rl, sid)
			// Also exercise list rebuild path while gone.
			_, _ = rl.s.m.List(t.Context())
			time.Sleep(400 * time.Millisecond)
			switch who {
			case "channel node":
				a.stop()
				a.start()
				al = a.liveView()
			case "running node":
				r.stop()
				r.start()
				rl = r.liveView()
			case "rename":
				al.wantSat(200, "web", "channel.update", map[string]any{"channel_id": cb, "data": map[string]any{"name": "renamed"}}, nil)
			}
			waitCond(t, "peer online", func() bool { return al.s.far.Remote(rm.App).Online() })
			waitCond(t, "ownership synced while gone", func() bool {
				v, ok := rl.s.own.Inspect(sid)
				return ok && v.Home == al.s.self+"/"+ca && len(v.RunsIn) == 2
			})
			time.Sleep(800 * time.Millisecond)
			if !al.s.ch.In(ca, sid) || !al.s.ch.In(cb, sid) {
				t.Fatalf("%s: agent lost seat while folder gone: ca=%v cb=%v filed=(%d,%d)", who, al.s.ch.In(ca, sid), al.s.ch.In(cb, sid), len(al.s.archivedOf(ca)), len(al.s.archivedOf(cb)))
			}
			if len(al.s.archivedOf(ca)) != 0 || len(al.s.archivedOf(cb)) != 0 {
				t.Fatalf("%s: agent filed in archived list while folder gone: ca=%d cb=%d", who, len(al.s.archivedOf(ca)), len(al.s.archivedOf(cb)))
			}
			if snap, ok := al.s.own.FarSnapshot(sid); ok && snap.View.Archived {
				t.Fatalf("%s: channel node saw gone agent as archived: %+v", who, snap.View)
			}
			restoreDir(t, rl, sid, orig, bak)
			time.Sleep(300 * time.Millisecond)
			if !al.s.ch.In(ca, sid) || !al.s.ch.In(cb, sid) {
				t.Fatalf("%s: agent lost seat after folder returned: ca=%v cb=%v", who, al.s.ch.In(ca, sid), al.s.ch.In(cb, sid))
			}
			v, ok := rl.s.own.Inspect(sid)
			if !ok || v.Home != al.s.self+"/"+ca || len(v.RunsIn) != 2 || len(v.RecoverableIn) != 0 {
				t.Fatalf("%s: ownership changed across folder gone: ok=%v v=%+v", who, ok, v)
			}
		})
	}

	for _, offline := range []bool{false, true} {
		name := "ManualArchiveWhileGone_Online"
		if offline {
			name = "ManualArchiveWhileGone_Offline"
		}
		t.Run(name, func(t *testing.T) {
			a, r := startPersistNode(t, t.TempDir()), startPersistNode(t, t.TempDir())
			al, rl := a.liveView(), r.liveView()
			rm := pairLink(t, rl, al)
			ca, cb := makeChannel(t, al, "ca"), makeChannel(t, al, "cb")
			var ms api.ChannelMembers
			al.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: rm.App, Nick: "H"}, &ms)
			sid := ms.Members[slices.IndexFunc(ms.Members, func(y api.ChannelMember) bool { return y.Nick == "H" })].Session
			al.want(200, "web", "POST", "/v1/internal/channels/"+cb+"/members", api.NewMember{Session: sid, Node: rm.App, Nick: "H2"}, nil)
			waitCond(t, "two seats synced", func() bool {
				v, ok := rl.s.own.Inspect(sid)
				return ok && len(v.RunsIn) == 2
			})
			orig, bak := hideDir(t, rl, sid)
			if offline {
				a.stop()
			}
			rl.want(200, "web", "PATCH", "/v1/internal/sessions/"+sid, map[string]any{"archived": true}, nil)
			if offline {
				a.start()
				al = a.liveView()
				waitCond(t, "peer online", func() bool { return al.s.far.Remote(rm.App).Online() })
			}
			mem := rl.s.self + "/agent:" + sid
			waitCond(t, "manual archive unseated and filed on A", func() bool {
				if al.s.ch.In(ca, sid) || al.s.ch.In(cb, sid) {
					return false
				}
				hasA, hasB := false, false
				for _, am := range al.s.archivedOf(ca) {
					if am.Member == mem {
						hasA = true
					}
				}
				for _, am := range al.s.archivedOf(cb) {
					if am.Member == mem {
						hasB = true
					}
				}
				return hasA && hasB
			})
			if !offline {
				a.stop()
				a.start()
				al = a.liveView()
				waitCond(t, "peer online after restart", func() bool { return al.s.far.Remote(rm.App).Online() })
				time.Sleep(400 * time.Millisecond)
				if al.s.ch.In(ca, sid) || al.s.ch.In(cb, sid) {
					t.Fatalf("manually archived gone agent returned after restart: ca=%v cb=%v", al.s.ch.In(ca, sid), al.s.ch.In(cb, sid))
				}
			}
			if err := os.Rename(bak, orig); err != nil {
				t.Fatalf("restore %s -> %s: %v", bak, orig, err)
			}
			if _, err := rl.s.m.Recheck(t.Context(), sid); err != nil {
				t.Fatalf("recheck restored %s: %v", sid, err)
			}
			waitCond(t, "gone flag cleared while still archived", func() bool {
				st, err := rl.s.m.State(sid)
				return err == nil && !st.Gone && st.Archived
			})
			if al.s.ch.In(ca, sid) || al.s.ch.In(cb, sid) {
				t.Fatalf("manually archived agent re-entered channel after folder returned: ca=%v cb=%v", al.s.ch.In(ca, sid), al.s.ch.In(cb, sid))
			}
			al.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/archived/"+url.PathEscape(mem), nil, nil)
			waitCond(t, "brought back after folder returned", func() bool {
				st, err := rl.s.m.State(sid)
				return err == nil && !st.Archived && !st.Gone && al.s.ch.In(ca, sid)
			})
		})
	}

	for _, where := range []string{"local", "far"} {
		t.Run("SoleChannelArchiveAndLeave_"+where, func(t *testing.T) {
			a, r := start(t), start(t)
			app := ""
			owner := a
			if where == "far" {
				app = pairLink(t, r, a).App
				owner = r
			}
			for _, act := range []string{"archive", "leave"} {
				ch := makeChannel(t, a, "sole-"+where+"-"+act)
				var ms api.ChannelMembers
				var req api.NewMember
				nick := "SA"
				if act == "leave" {
					nick = "SL"
				}
				if where == "far" {
					req = api.NewMember{Agent: api.AgentClaude, Node: app, Nick: nick}
				} else {
					dir := filepath.Join(t.TempDir(), "own-"+act)
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
					req = api.NewMember{Agent: api.AgentClaude, Nick: nick, Cwd: atHost(dir)}
				}
				a.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", req, &ms)
				sid := ms.Members[slices.IndexFunc(ms.Members, func(y api.ChannelMember) bool { return y.Nick == nick })].Session
				waitCond(t, "sole home synced", func() bool {
					v, ok := owner.s.own.Inspect(sid)
					return ok && v.Home == a.s.self+"/"+ch
				})
				orig, bak := hideDir(t, owner, sid)
				mem := owner.s.self + "/agent:" + sid
				if act == "archive" {
					a.want(200, "web", "POST", "/v1/internal/channels/archive", map[string]any{"channels": []string{ch}, "archived": true}, nil)
				} else {
					a.want(200, "web", "DELETE", "/v1/internal/channels/"+ch+"/members/"+url.PathEscape(mem), nil, nil)
				}
				waitCond(t, where+" "+act+" filed", func() bool {
					if a.s.ch.In(ch, sid) {
						return false
					}
					for _, am := range a.s.archivedOf(ch) {
						if am.Member == mem {
							return true
						}
					}
					return false
				})
				if err := os.Rename(bak, orig); err != nil {
					t.Fatalf("restore: %v", err)
				}
				if _, err := owner.s.m.Recheck(t.Context(), sid); err != nil {
					t.Fatalf("recheck: %v", err)
				}
				waitCond(t, where+" "+act+" stays archived after folder back", func() bool {
					st, err := owner.s.m.State(sid)
					return err == nil && !st.Gone && st.Archived
				})
				if act == "archive" {
					a.want(200, "web", "POST", "/v1/internal/channels/archive", map[string]any{"channels": []string{ch}, "archived": false}, nil)
				}
				a.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/archived/"+url.PathEscape(mem), nil, nil)
				waitCond(t, where+" "+act+" brought back", func() bool {
					st, err := owner.s.m.State(sid)
					return err == nil && !st.Archived && !st.Gone && a.s.ch.In(ch, sid)
				})
			}
		})
	}

	t.Run("TwoChannelsLeaveOneTransfersHome", func(t *testing.T) {
		a := start(t)
		ca, cb := makeChannel(t, a, "t1"), makeChannel(t, a, "t2")
		dir := filepath.Join(t.TempDir(), "own-two")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		var ms api.ChannelMembers
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "T", Cwd: atHost(dir)}, &ms)
		sid := ms.Members[slices.IndexFunc(ms.Members, func(y api.ChannelMember) bool { return y.Nick == "T" })].Session
		a.want(200, "web", "POST", "/v1/internal/channels/"+cb+"/members", api.NewMember{Session: sid, Nick: "T2"}, nil)
		orig, bak := hideDir(t, a, sid)
		a.want(200, "web", "DELETE", "/v1/internal/channels/"+ca+"/members/"+url.PathEscape(a.s.self+"/agent:"+sid), nil, nil)
		waitCond(t, "home transferred while gone", func() bool {
			v, ok := a.s.own.Inspect(sid)
			return ok && v.Home == a.s.self+"/"+cb
		})
		restoreDir(t, a, sid, orig, bak)
		v, ok := a.s.own.Inspect(sid)
		if !ok || v.Home != a.s.self+"/"+cb || !a.s.ch.In(cb, sid) {
			t.Fatalf("expected home=%s/%s after restore, got ok=%v v=%+v in=%v", a.s.self, cb, ok, v, a.s.ch.In(cb, sid))
		}
	})

	t.Run("UpgradeBackfillWhileGone", func(t *testing.T) {
		a := start(t)
		ch := makeChannel(t, a, "up")
		dir := filepath.Join(t.TempDir(), "own-up")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		var ms api.ChannelMembers
		a.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "U", Cwd: atHost(dir)}, &ms)
		sid := ms.Members[slices.IndexFunc(ms.Members, func(y api.ChannelMember) bool { return y.Nick == "U" })].Session
		orig, bak := hideDir(t, a, sid)
		if err := a.s.st.DeleteOwnership(sid); err != nil {
			t.Fatal(err)
		}
		if err := a.s.upgradeOwnershipBackfill(); err != nil {
			t.Fatal(err)
		}
		v, ok := a.s.own.Inspect(sid)
		if !ok || !v.ForChannel || v.Home != a.s.self+"/"+ch {
			t.Fatalf("upgrade backfill while gone lost home: ok=%v v=%+v want %s/%s", ok, v, a.s.self, ch)
		}
		restoreDir(t, a, sid, orig, bak)
	})

	t.Run("AddToSecondAndRemove", func(t *testing.T) {
		a, r := start(t), start(t)
		app := pairLink(t, r, a).App
		ca, cb := makeChannel(t, a, "ca"), makeChannel(t, a, "cb")
		var ms api.ChannelMembers
		a.want(200, "web", "POST", "/v1/internal/channels/"+ca+"/members", api.NewMember{Agent: api.AgentClaude, Node: app, Nick: "H"}, &ms)
		sid := ms.Members[slices.IndexFunc(ms.Members, func(y api.ChannelMember) bool { return y.Nick == "H" })].Session
		waitCond(t, "ownership synced", func() bool {
			v, ok := r.s.own.Inspect(sid)
			return ok && v.Home == a.s.self+"/"+ca
		})
		orig, bak := hideDir(t, r, sid)
		_, _ = r.s.m.List(t.Context())
		time.Sleep(600 * time.Millisecond)
		if !a.s.ch.In(ca, sid) || len(a.s.archivedOf(ca)) != 0 {
			t.Fatalf("agent left first channel while folder gone: in=%v filed=%d", a.s.ch.In(ca, sid), len(a.s.archivedOf(ca)))
		}
		var body string
		if code := a.do("web", "POST", "/v1/internal/channels/"+cb+"/members", api.NewMember{Session: sid, Node: app, Nick: "B"}, &body); code != http.StatusOK {
			t.Fatalf("adding gone agent to second channel: got %d want 200: %s", code, body)
		}
		a.want(200, "web", "DELETE", "/v1/internal/channels/"+cb+"/members/"+url.PathEscape(r.s.self+"/agent:"+sid), nil, nil)
		time.Sleep(800 * time.Millisecond)
		if !a.s.ch.In(ca, sid) {
			t.Fatalf("removing gone agent from second channel removed it from first (filed ca=%d cb=%d)", len(a.s.archivedOf(ca)), len(a.s.archivedOf(cb)))
		}
		if len(a.s.archivedOf(ca)) != 0 {
			t.Fatalf("first channel archived list non-empty: %d", len(a.s.archivedOf(ca)))
		}
		restoreDir(t, r, sid, orig, bak)
		time.Sleep(300 * time.Millisecond)
		if !a.s.ch.In(ca, sid) {
			t.Fatalf("agent missing from first channel after folder returned")
		}
	})
}
