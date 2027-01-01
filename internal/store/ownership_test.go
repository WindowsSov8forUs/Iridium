package store

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
)

func TestOwnershipCRUDAndMoveAgentAtomic(t *testing.T) {
	t.Parallel()
	st, err := Open(filepath.Join(t.TempDir(), "iridium.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var uv int
	if err := st.db.QueryRow(`PRAGMA user_version`).Scan(&uv); err != nil || uv != len(schema) {
		t.Fatalf("user_version=%d len(schema)=%d err=%v", uv, len(schema), err)
	}
	// Verify legacy_orphan column does NOT exist (#3365, #3390).
	cols, err := strs(st.db, `SELECT name FROM pragma_table_info('session_ownership')`)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(cols, "legacy_orphan") {
		t.Fatalf("unexpected legacy_orphan column in %v", cols)
	}

	rec := OwnershipRecord{
		Session:             "old-sid",
		ForChannel:          true,
		Home:                "N1/ch1",
		CreatedBy:           "N1/agent:parent",
		RemoteRunsIn:        []OwnershipSeat{{Channel: "N2/ch2", Archived: false, JoinedAt: 123}},
		RemoteRecoverableIn: []string{"N2/ch-old"},
		Rev:                 3,
	}
	if err := st.PutOwnership(rec); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.GetOwnership("old-sid")
	if err != nil || !ok || got.Home != "N1/ch1" || got.Rev != 3 || len(got.RemoteRunsIn) != 1 {
		t.Fatalf("GetOwnership=(%+v, %v, %v)", got, ok, err)
	}

	// MoveAgent moves session_ownership in the same transaction and bumps rev.
	if err := st.MoveAgent("old-sid", "new-sid"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.GetOwnership("old-sid"); ok {
		t.Fatal("old-sid row still present after MoveAgent")
	}
	moved, ok, err := st.GetOwnership("new-sid")
	if err != nil || !ok || moved.Home != "N1/ch1" || moved.Rev != 4 || moved.RemoteRunsIn[0].JoinedAt != 123 {
		t.Fatalf("moved=(%+v, %v, %v)", moved, ok, err)
	}

	// Far sync state helpers: ClearFarDirty respects newer seq; DeleteFarSyncState cleans everything.
	s1, err := st.BumpFarSeq("far-1")
	if err != nil || s1 != 1 {
		t.Fatalf("s1=%d err=%v", s1, err)
	}
	if err := st.MarkFarDirty("peerA", "far-1"); err != nil {
		t.Fatal(err)
	}
	s2, err := st.BumpFarSeq("far-1")
	if err != nil || s2 != 2 {
		t.Fatalf("s2=%d err=%v", s2, err)
	}
	if err := st.ClearFarDirty("peerA", "far-1", s1); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.FarDirty("peerA"); !slices.Equal(d, []string{"far-1"}) {
		t.Fatalf("dirty cleared prematurely: %v", d)
	}
	if err := st.ClearFarDirty("peerA", "far-1", s2); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.FarDirty("peerA"); len(d) != 0 {
		t.Fatalf("expected empty dirty list, got %v", d)
	}
	_ = st.PutFarOwnershipRaw("far-1", json.RawMessage(`{"rev":5}`))
	_ = st.MarkFarDirty("peerA", "far-1")
	if err := st.DeleteFarSyncState("far-1"); err != nil {
		t.Fatal(err)
	}
	if d, _ := st.FarDirty("peerA"); len(d) != 0 {
		t.Fatalf("dirty not deleted: %v", d)
	}
	if _, ok, _ := st.GetFarOwnershipRaw("far-1"); ok {
		t.Fatal("far-ownership not deleted")
	}

	// Shown cache must already reflect committed state inside OnShown, and failed
	// writes must leave both cache and OnShown untouched (#3535/#3537 item 1).
	if _, err := st.Show("", "ch-vis"); err != nil {
		t.Fatal(err)
	}
	var cbCalls int
	var cbShown, cbSawShown bool
	st.OnShown = func(ids []string, shown bool) {
		cbCalls++
		cbShown = shown
		vis, verr := st.Visibility()
		if verr != nil {
			t.Errorf("Visibility inside OnShown: %v", verr)
			return
		}
		cbSawShown = vis.Shown("", ids[0])
	}
	if err := st.Hide("", "ch-vis", 0, 0); err != nil {
		t.Fatal(err)
	}
	if cbCalls != 1 || cbShown || cbSawShown {
		t.Fatalf("after Hide: calls=%d shown=%v sawShown=%v", cbCalls, cbShown, cbSawShown)
	}
	if _, err := st.Show("", "ch-vis"); err != nil {
		t.Fatal(err)
	}
	if cbCalls != 2 || !cbShown || !cbSawShown {
		t.Fatalf("after Show: calls=%d shown=%v sawShown=%v", cbCalls, cbShown, cbSawShown)
	}
	if _, err := st.db.Exec(`CREATE TRIGGER fail_shown_update BEFORE UPDATE ON shown BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	if err := st.Hide("", "ch-vis", 0, 0); err == nil {
		t.Fatal("expected Hide failure from trigger")
	}
	if cbCalls != 2 {
		t.Fatalf("OnShown fired on failed Hide: calls=%d", cbCalls)
	}
	if vis, err := st.Visibility(); err != nil || !vis.Shown("", "ch-vis") {
		t.Fatalf("cache changed on failed Hide: err=%v shown=%v", err, vis.Shown("", "ch-vis"))
	}
	_, _ = st.db.Exec(`DROP TRIGGER fail_shown_update`)
}
