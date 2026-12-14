package store

import (
	"path/filepath"
	"testing"
)

// The list reads each channel's newest messages and last time from a cache (msgcache.go): each
// way a message is written must show in the next read, not the rows read before it.
func TestNewestMessagesAfterEachWrite(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const ch = "c1"
	add := func(text string, at int64) int64 {
		t.Helper()
		seq, _, err := s.AddChannelMessage(ChannelMessage{Channel: ch, Author: "u", Name: "u", Kind: "user", Text: text, At: at})
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	newest := func() ChannelMessage {
		t.Helper()
		rows, err := s.ChannelMessages(ch, 0, -1, 20)
		if err != nil || len(rows) == 0 {
			t.Fatalf("rows %v, %v", rows, err)
		}
		return rows[len(rows)-1]
	}
	add("one", 1000)
	newest() // read once: kept
	if s.ChannelTouched(ch) != 1000 {
		t.Fatalf("touched %d", s.ChannelTouched(ch))
	}
	second := add("two", 2000)
	if m := newest(); m.Text != "two" || s.ChannelTouched(ch) != 2000 {
		t.Fatalf("after a new message: %q, touched %d", m.Text, s.ChannelTouched(ch))
	}
	steps := []struct {
		name  string
		write func() error
		check func(ChannelMessage) bool
	}{
		{"edit", func() error { return s.EditChannelMessage(ch, second, "two, edited") }, func(m ChannelMessage) bool { return m.Text == "two, edited" }},
		{"data", func() error { return s.SetChannelMessageData(ch, second, `{"x":1}`) }, func(m ChannelMessage) bool { return m.Data == `{"x":1}` }},
		{"kind", func() error { return s.SetChannelMessageKind(ch, second, "said") }, func(m ChannelMessage) bool { return m.Kind == "said" }},
	}
	for _, st := range steps {
		newest()
		if err := st.write(); err != nil {
			t.Fatalf("%s: %v", st.name, err)
		}
		if m := newest(); !st.check(m) {
			t.Fatalf("%s: the newest read is still %+v", st.name, m)
		}
	}
	third := add("three", 3000)
	newest()
	if ok, err := s.RecallChannelMessage(ch, third, "u"); err != nil || !ok {
		t.Fatalf("recall: %v %v", ok, err)
	}
	if m := newest(); m.Seq == third && !m.Gone {
		t.Fatalf("after a recall the newest read is still %+v", m)
	}
	fourth := add("four", 4000)
	newest()
	if err := s.DropChannelMessage(ch, fourth); err != nil {
		t.Fatal(err)
	}
	if m := newest(); m.Seq == fourth {
		t.Fatalf("after a drop the newest read is still %+v", m)
	}
	newest()
	if err := s.SettleLiveMessages(); err != nil {
		t.Fatal(err)
	}
}

func TestChannelTouchedIgnoresEvents(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const ch = "c-ev"
	if _, _, err := s.AddChannelMessage(ChannelMessage{Channel: ch, Author: "u", Name: "u", Kind: "user", Text: "hi", At: 2000}); err != nil {
		t.Fatal(err)
	}
	if got := s.ChannelTouched(ch); got != 2000 {
		t.Fatalf("touched %d, want 2000", got)
	}
	if _, _, err := s.AddChannelMessage(ChannelMessage{Channel: ch, Author: "u", Name: "u", Kind: "event", Text: "left", At: 9000}); err != nil {
		t.Fatal(err)
	}
	if got := s.ChannelTouched(ch); got != 2000 {
		t.Fatalf("event message bumped ChannelTouched: got %d, want 2000", got)
	}
	if _, _, err := s.AddChannelMessage(ChannelMessage{Channel: ch, Author: "a", Name: "a", Kind: "work", Text: "", At: 12000}); err != nil {
		t.Fatal(err)
	}
	if got := s.ChannelTouched(ch); got != 2000 {
		t.Fatalf("work message bumped ChannelTouched: got %d, want 2000", got)
	}
	seq, _, err := s.AddChannelMessage(ChannelMessage{Channel: ch, Author: "u", Name: "u", Kind: "user", Text: "recalled", At: 15000})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.ChannelTouched(ch); got != 15000 {
		t.Fatalf("user message did not bump ChannelTouched: got %d, want 15000", got)
	}
	if ok, err := s.RecallChannelMessage(ch, seq, "u"); err != nil || !ok {
		t.Fatalf("recall: %v %v", ok, err)
	}
	if got := s.ChannelTouched(ch); got != 2000 {
		t.Fatalf("recalled message kept ChannelTouched bumped: got %d, want 2000", got)
	}
}
