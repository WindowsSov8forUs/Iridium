package store

import (
	"testing"
	"time"
)

func TestChannelTimelineBucketingTimezoneAndCache(t *testing.T) {
	s, _ := open(t)
	// 2027-01-01 23:30 CST (UTC+8) = 15:30 UTC; 45 minutes later is 2027-01-02 00:15 CST (16:15 UTC).
	// In CST (tz=-480), these two messages cross midnight -> 2 buckets.
	// In UTC (tz=0), both are on 2027-01-01 and only 45m apart -> 1 bucket.
	t1 := time.Date(2027, 1, 1, 15, 30, 0, 0, time.UTC)
	t2 := t1.Add(45 * time.Minute)
	t3 := t2.Add(70 * time.Minute)

	ch := "ch-timeline-tz"
	seq1, _, err := s.AddChannelMessage(ChannelMessage{Channel: ch, Author: "app/kumo", Name: "kumo", Kind: "user", Text: "before midnight", At: t1.UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	seq2, _, err := s.AddChannelMessage(ChannelMessage{Channel: ch, Author: "agent:a1", Name: "Moemi", Kind: "said", Text: "after midnight CST", At: t2.UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}

	cst, err := s.ChannelTimeline(ch, -480, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(cst.Buckets) != 2 {
		t.Fatalf("CST buckets = %d, want 2: %+v", len(cst.Buckets), cst.Buckets)
	}
	utc, err := s.ChannelTimeline(ch, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(utc.Buckets) != 1 || utc.Buckets[0].Count != 2 {
		t.Fatalf("UTC buckets = %+v, want 1 bucket of 2", utc.Buckets)
	}

	// Cache isolation: mutating returned slice does not mutate cached copy.
	utc.Buckets[0].Preview = "mutated"
	utc2, err := s.ChannelTimeline(ch, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if utc2.Buckets[0].Preview != "before midnight" {
		t.Fatalf("cache mutated: %+v", utc2)
	}

	// Editing invalidates all timezone variants for this channel.
	if err := s.EditChannelMessage(ch, seq1, "edited first"); err != nil {
		t.Fatal(err)
	}
	cstEdited, err := s.ChannelTimeline(ch, -480, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cstEdited.Buckets[0].Preview != "edited first" {
		t.Fatalf("edit did not invalidate CST cache: %+v", cstEdited)
	}

	// Append + drop invalidate cache.
	seq3, _, err := s.AddChannelMessage(ChannelMessage{Channel: ch, Author: "app/kumo", Name: "kumo", Kind: "user", Text: "later", At: t3.UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	afterAdd, err := s.ChannelTimeline(ch, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterAdd.Buckets) != 2 || afterAdd.End != seq3 {
		t.Fatalf("after append = %+v", afterAdd)
	}
	if err := s.DropChannelMessage(ch, seq3); err != nil {
		t.Fatal(err)
	}
	afterDel, err := s.ChannelTimeline(ch, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterDel.Buckets) != 1 || afterDel.Total != 2 || afterDel.End != seq2 {
		t.Fatalf("after delete = %+v", afterDel)
	}
}
