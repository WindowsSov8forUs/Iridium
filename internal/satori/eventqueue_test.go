package satori

import (
	"encoding/json"
	"testing"
	"time"
)

// A reconnect after a restart gets the latest valid events in order, including
// one update per live message even when the queue wraps between updates.
func TestResumeFullOutbox(t *testing.T) {
	now := time.Now()
	k := &memKeeper{}
	for i := 1; i <= KeepMax+2; i++ {
		b, err := json.Marshal(kept{SN: int64(i), At: now.UnixMilli()})
		if err != nil {
			t.Fatal(err)
		}
		k.kept = append(k.kept, b)
	}
	k.kept = append(k.kept, []byte("{"), []byte("{}"))
	o := newOutbox(t.Logf)
	s := &Service{out: o}
	s.Keep(k)
	got, _ := o.after(0)
	if len(got) != KeepMax || got[0].sn != 3 || got[len(got)-1].sn != int64(KeepMax+2) {
		t.Fatalf("restored %d events, expected SN 3 through %d", len(got), KeepMax+2)
	}
	live := func(id, text string) entry {
		return o.add(entry{at: now, session: "s", passing: true, ev: Event{Message: &Message{ID: id, Content: text}}})
	}
	first := live("a", "partial")
	live("b", "second")
	live("a", "latest")
	last, _ := o.after(first.sn)
	if len(last) != 2 || last[0].ev.Message.ID != "b" || last[1].ev.Message.Content != "latest" {
		t.Fatalf("resume after %d: %+v", first.sn, last)
	}
	all, _ := o.after(0)
	if len(all) != KeepMax || all[0].sn != 5 || all[KeepMax-2].sn != last[0].sn {
		t.Fatalf("unexpected history after wrapping: %d events", len(all))
	}
}
