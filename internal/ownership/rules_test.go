package ownership

import (
	"slices"
	"strings"
	"testing"
)

func TestPickHomeRules(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		forChannel bool
		archived   bool
		preferred  string
		seats      []Seat
		wantHome   string
		wantOrphan bool
	}{
		{"standalone has no home", false, false, "A/c1", []Seat{{Channel: "A/c1", JoinedAt: 1}}, "", false},
		{"archived has no home", true, true, "A/c1", []Seat{{Channel: "A/c1", JoinedAt: 1}}, "", false},
		{"keeps unarchived preferred", true, false, "B/c2", []Seat{{Channel: "A/c1", JoinedAt: 1}, {Channel: "B/c2", JoinedAt: 2}}, "B/c2", false},
		{"transfers when preferred archived", true, false, "A/c1", []Seat{{Channel: "A/c1", Archived: true, JoinedAt: 1}, {Channel: "C/c3", JoinedAt: 30}, {Channel: "B/c2", JoinedAt: 20}}, "B/c2", false},
		{"tie breaks by channel ID", true, false, "", []Seat{{Channel: "B/c2", JoinedAt: 10}, {Channel: "A/c1", JoinedAt: 10}}, "A/c1", false},
		{"all archived flags orphan", true, false, "A/c1", []Seat{{Channel: "A/c1", Archived: true, JoinedAt: 1}, {Channel: "B/c2", Archived: true, JoinedAt: 2}}, "", true},
		{"zero seats flags orphan", true, false, "", nil, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotHome, gotOrphan := PickHome(tc.forChannel, tc.archived, tc.preferred, tc.seats)
			if gotHome != tc.wantHome || gotOrphan != tc.wantOrphan {
				t.Fatalf("got (%q, %v), want (%q, %v)", gotHome, gotOrphan, tc.wantHome, tc.wantOrphan)
			}
		})
	}
}

func TestMergePeerSeatsExpandsWildcardAndPreservesJoinedAt(t *testing.T) {
	t.Parallel()
	existing := []Seat{
		{Channel: "A/*", JoinedAt: 999},
		{Channel: "C/chC", JoinedAt: 50},
	}
	got := MergePeerSeats("A", existing, []Seat{
		{Channel: "A/chA1", Archived: false, JoinedAt: 10},
		{Channel: "A/chA2", Archived: true, JoinedAt: 20},
	}, 500)
	if len(got) != 3 || got[0].Channel != "A/chA1" || got[0].JoinedAt != 10 || got[1].Channel != "A/chA2" || got[1].JoinedAt != 20 || got[2].Channel != "C/chC" || got[2].JoinedAt != 50 {
		t.Fatalf("unexpected merged seats: %+v", got)
	}
	got2 := MergePeerSeats("A", got, []Seat{
		{Channel: "A/chA1", Archived: true, JoinedAt: 1},
		{Channel: "A/chA3", Archived: false, JoinedAt: 5},
	}, 700)
	if len(got2) != 3 || got2[0].Channel != "A/chA1" || got2[0].JoinedAt != 10 || !got2[0].Archived || got2[2].Channel != "A/chA3" || got2[2].JoinedAt != 700 {
		t.Fatalf("unexpected updated seats: %+v", got2)
	}
}

func TestBuildPeerViewRedactsThirdPartyAndUnshared(t *testing.T) {
	t.Parallel()
	rec := Record{
		Session:    "s1",
		ForChannel: true,
		Home:       "C/secret-ch",
		RemoteRunsIn: []Seat{
			{Channel: "A/chA", Archived: false, JoinedAt: 10},
			{Channel: "C/secret-ch", Archived: false, JoinedAt: 5},
		},
		RemoteRecoverableIn: []string{"A/chA-old", "C/secret-old"},
		Rev:                 7,
	}
	local := []Seat{
		{Channel: "R/shared-local", Archived: false, JoinedAt: 20},
		{Channel: "R/private-local", Archived: true, JoinedAt: 30},
	}
	pv := BuildPeerView("R", rec, local, false, "A", func(chID string) bool { return chID == "shared-local" })
	if pv.Home != "" || !pv.HomeHidden {
		t.Fatalf("expected hidden home, got home=%q hidden=%v", pv.Home, pv.HomeHidden)
	}
	if !pv.HasOtherActive {
		t.Fatalf("expected HasOtherActive=true")
	}
	if pv.OtherChannelsCount != 2 {
		t.Fatalf("expected 2 hidden channels, got %d", pv.OtherChannelsCount)
	}
	if len(pv.RunsIn) != 2 || pv.RunsIn[0].Channel != "A/chA" || pv.RunsIn[1].Channel != "R/shared-local" {
		t.Fatalf("unexpected visible RunsIn: %+v", pv.RunsIn)
	}
	if !slices.Equal(pv.RecoverableIn, []string{"A/chA-old"}) {
		t.Fatalf("unexpected visible RecoverableIn: %+v", pv.RecoverableIn)
	}
	for _, s := range pv.RunsIn {
		if strings.Contains(s.Channel, "secret") || strings.Contains(s.Channel, "private") {
			t.Fatalf("leaked channel ID: %s", s.Channel)
		}
	}
}

func TestComputeBackfillSplitsOrphansAndKeepsHeldOwnStandalone(t *testing.T) {
	t.Parallel()
	out := ComputeBackfill(BackfillInput{
		Node: "R",
		Now:  1000,
		Sessions: []LocalSessionInfo{
			{Session: "s-confirmed", Archived: false},
			{Session: "s-peer", Archived: false},
			{Session: "s-own-peer", Archived: false},
			{Session: "s-transfer", Archived: false},
			{Session: "s-standalone", Archived: false},
		},
		LocalSeats: map[string][]Seat{
			"s-confirmed": {{Channel: "R/old", Archived: true, JoinedAt: 1}},
			"s-transfer":  {{Channel: "R/old", Archived: true, JoinedAt: 1}, {Channel: "R/live", Archived: false, JoinedAt: 2}},
		},
		Legacy: map[string]LegacyFacts{
			"s-confirmed": {HasSpawned: true, SpawnedChannel: "old"},
			"s-peer":      {HasSpawned: true, SpawnedChannel: "old", Held: []HeldPeer{{Peer: "A", ForPeer: true}}},
			"s-own-peer":  {Held: []HeldPeer{{Peer: "A", ForPeer: false}}},
			"s-transfer":  {HasSpawned: true, SpawnedChannel: "old"},
		},
	})
	if len(out.Confirmed) != 1 || out.Confirmed[0].Session != "s-confirmed" {
		t.Fatalf("unexpected confirmed: %+v", out.Confirmed)
	}
	if len(out.NeedsReconcile) != 1 || out.NeedsReconcile[0].Session != "s-peer" {
		t.Fatalf("unexpected needsReconcile: %+v", out.NeedsReconcile)
	}
	for _, r := range out.Records {
		switch r.Session {
		case "s-own-peer":
			if r.ForChannel || r.Home != "" {
				t.Fatalf("HeldOwn session promoted to channel agent: %+v", r)
			}
		case "s-transfer":
			if r.Home != "R/live" {
				t.Fatalf("s-transfer home=%q, want R/live", r.Home)
			}
		case "s-standalone":
			if r.ForChannel || r.Home != "" {
				t.Fatalf("s-standalone=%+v", r)
			}
		}
	}
}

func TestValidatePeerHelpers(t *testing.T) {
	t.Parallel()
	if err := ValidatePeerChannels("A", []Seat{{Channel: "B/c1"}}, nil); err == nil {
		t.Fatal("expected foreign channel rejection")
	}
	if err := ValidatePeerChannels("A", []Seat{{Channel: "A/*"}}, nil); err == nil {
		t.Fatal("expected wildcard channel rejection")
	}
	if err := ValidatePeerChannels("A", nil, []string{"C/ch1"}); err == nil {
		t.Fatal("expected foreign recoverable channel rejection")
	}
	if err := ValidatePeerChannels("A", []Seat{{Channel: "A/c1"}}, []string{"A/c3"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ValidatePeerCreatedBy("A", "R", "C/agent:s1") {
		t.Fatal("expected third-party createdBy rejection")
	}
	if !ValidatePeerCreatedBy("A", "R", "A/agent:s1") || !ValidatePeerCreatedBy("A", "R", "R/agent:s1") {
		t.Fatal("expected peer/self createdBy acceptance")
	}
	if ValidatePeerCreatedChannel("A", "B/ch1") || ValidatePeerCreatedChannel("A", "A/*") || !ValidatePeerCreatedChannel("A", "A/ch1") {
		t.Fatal("unexpected ValidatePeerCreatedChannel result")
	}
}

func TestComputeRecordAwaitsPeerPlaceholder(t *testing.T) {
	t.Parallel()
	leg := LegacyFacts{Held: []HeldPeer{{Peer: "A", ForPeer: true}}}
	local := []Seat{{Channel: "R/chR", JoinedAt: 10}}
	remote := []Seat{{Channel: "A/*", JoinedAt: 20}}
	rec := ComputeRecord(ComputeInput{
		Node:        "R",
		Session:     "s1",
		LocalSeats:  local,
		RemoteSeats: remote,
		Legacy:      leg,
	})
	if rec.Home != "A/*" {
		t.Fatalf("expected provisional home A/*, got %+v", rec)
	}
	// Re-evaluating before peer replies must still hold A/*.
	rec2 := ComputeRecord(ComputeInput{
		Node:        "R",
		Session:     "s1",
		Prev:        rec,
		HasPrev:     true,
		LocalSeats:  local,
		RemoteSeats: remote,
		Legacy:      leg,
	})
	if rec2.Home != "A/*" {
		t.Fatalf("prematurely replaced provisional home A/*: %+v", rec2)
	}
	// Once peer A expands A/* and supplies CreatedChannel A/chA, A/chA wins.
	resolved := MergePeerSeats("A", remote, []Seat{{Channel: "A/chA", JoinedAt: 5}}, 100)
	prev := rec2
	prev.Home = ""
	rec3 := ComputeRecord(ComputeInput{
		Node:        "R",
		Session:     "s1",
		Prev:        prev,
		HasPrev:     true,
		LocalSeats:  local,
		RemoteSeats: resolved,
		Legacy:      leg,
		Preferred:   "A/chA",
	})
	if rec3.Home != "A/chA" {
		t.Fatalf("expected resolved home A/chA, got %+v", rec3)
	}
}
