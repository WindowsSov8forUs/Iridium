package store

import (
	"context"
	"testing"
	"time"
)

func TestDevicesOpenersTokens(t *testing.T) {
	s, _ := open(t)
	// The host's device: none, then set and set again.
	if d, err := s.Device("local"); d != "" || err != nil {
		t.Fatalf("no device: %q %v", d, err)
	}
	must(t, s.SetDevice("local", "phone"))
	must(t, s.SetDevice("local", "computer"))
	if d, _ := s.Devices(); len(d) != 1 || d["local"] != "computer" {
		t.Fatalf("devices %v", d)
	}
	must(t, s.SetOpener("s1", "x"))
	must(t, s.SetOpener("s1", "y")) // the first stays
	if o, _ := s.Openers(); o["s1"] != "x" || s.Opener("s1") != "x" || s.Opener("s2") != "" {
		t.Fatalf("openers %v", o)
	}
	must(t, s.AddUsage(Usage{Terminal: "x", Session: "s1", Agent: "claude", Model: "m", Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4}))
	must(t, s.AddUsage(Usage{Terminal: "x", Session: "s1", Agent: "claude", Model: "m", Input: 100, At: 1}))
	must(t, s.AddUsage(Usage{Terminal: "y", Session: "s1", Agent: "claude", Model: "m", Input: 1000}))
	if n, err := s.TokensSince("x", 2); err != nil || n != 10 {
		t.Fatalf("tokens %d %v", n, err)
	}
	if n, _ := s.TokensSince("z", 0); n != 0 {
		t.Fatalf("none: %d", n)
	}
	// keep: only the rows of the computers it keeps.
	must(t, s.AddUsage(Usage{Terminal: "x", Session: "s2", Machine: "m1", Agent: "pi", Model: "m", Input: 7}))
	day := func(time.Time) string { return "d" }
	got, err := s.UsageBy(0, day, nil, UsageOf{Keep: func(m string) bool { return m == "m1" }})
	if err != nil || len(got) != 1 || got[0].Input != 7 || got[0].Agent != "pi" || got[0].Machine != "m1" {
		t.Fatalf("kept m1: %+v %v", got, err)
	}
	// A channel's: the turns for it; by channel, a row a channel.
	must(t, s.AddUsage(Usage{Terminal: "x", Session: "s3", Channel: "c1", Agent: "pi", Model: "m", Input: 3}))
	must(t, s.AddUsage(Usage{Terminal: "x", Session: "s4", Channel: "c1", Agent: "pi", Model: "m", Input: 4}))
	got, err = s.UsageBy(0, day, nil, UsageOf{Channel: "c1"})
	if err != nil || len(got) != 1 || got[0].Input != 7 || got[0].Turns != 2 {
		t.Fatalf("c1's: %+v %v", got, err)
	}
	got, err = s.UsageBy(0, day, nil, UsageOf{ByChannel: true}, "x")
	if err != nil || len(got) < 2 || got[len(got)-1].Day != "c1" || got[len(got)-1].Input != 7 {
		t.Fatalf("by channel: %+v %v", got, err)
	}
	if _, err := s.db.Exec(`DELETE FROM usage WHERE session IN ('s3', 's4')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE usage SET machine = NULL WHERE session = 's1'`); err != nil {
		t.Fatal(err)
	}
	// A row from before they said theirs (NULL): placed once (the server's upgrade), the others
	// as they are.
	if ids, err := s.UsageSessionsUnplaced(); err != nil || len(ids) != 1 || ids[0] != "s1" {
		t.Fatalf("unplaced: %v %v", ids, err)
	}
	must(t, s.PlaceUsage("s1", "m2"))
	if ids, _ := s.UsageSessionsUnplaced(); len(ids) != 0 {
		t.Fatalf("still unplaced: %v", ids)
	}
	got, err = s.UsageBy(0, day, nil, UsageOf{Keep: func(m string) bool { return m == "m2" }})
	if err != nil || len(got) != 2 || got[0].Machine != "m2" {
		t.Fatalf("the old rows at m2: %+v %v", got, err)
	}
	if got, _ = s.UsageBy(0, day, nil, UsageOf{Keep: func(m string) bool { return m == "m1" }}); len(got) != 1 {
		t.Fatalf("m1's moved: %+v", got)
	}
}

// A linked peer's usage is filtered by the ownership kept in this store.
func TestUsageBySessionOwner(t *testing.T) {
	s, _ := open(t)
	s.db.SetMaxOpenConns(1)
	must(t, s.Keep("driven:mine", "peer"))
	for _, u := range []Usage{{Session: "mine", Input: 7}, {Session: "other", Input: 11}} {
		must(t, s.AddUsage(u))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	of := UsageOf{Sessions: func(id string) bool {
		var owned bool
		err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM meta WHERE key = ? AND value = ?)`, "driven:"+id, "peer").Scan(&owned)
		must(t, err)
		return owned
	}}
	got, err := s.UsageBy(0, func(time.Time) string { return "day" }, nil, of)
	if err != nil || len(got) != 1 || got[0].Input != 7 || got[0].Turns != 1 {
		t.Fatalf("peer usage = %+v, %v", got, err)
	}
}

// UsageMove: the rows of the terminals given are another's; with byOpener, the one who opened
// their session's first.
func TestUsageMove(t *testing.T) {
	s, _ := open(t)
	must(t, s.AddUsage(Usage{Terminal: "local", Session: "a", Agent: "claude", Model: "m", Input: 1}))
	must(t, s.AddUsage(Usage{Terminal: "", Session: "b", Agent: "claude", Model: "m", Input: 2}))
	must(t, s.AddUsage(Usage{Terminal: "Iridium", Session: "c", Agent: "claude", Model: "m", Input: 4}))
	must(t, s.AddUsage(Usage{Terminal: "other", Session: "a", Agent: "claude", Model: "m", Input: 8}))
	must(t, s.SetOpener("b", "otae"))
	must(t, s.SetOpener("c", "local"))
	n, err := s.UsageMove([]string{"local", "", "Iridium"}, "kumo", true)
	if err != nil || n != 3 {
		t.Fatalf("moved %d %v", n, err)
	}
	u, _ := s.UsageSince(0)
	who := map[string]string{}
	for _, r := range u {
		who[r.Session+"/"+r.Terminal] = r.Terminal
	}
	for _, k := range []string{"a/kumo", "b/otae", "c/kumo", "a/other"} {
		if _, ok := who[k]; !ok {
			t.Fatalf("no %s: %v", k, who)
		}
	}
	if n, _ := s.UsageMove([]string{"local"}, "kumo", false); n != 0 {
		t.Fatalf("again: %d", n)
	}
}

func TestSourceByText(t *testing.T) {
	s, _ := open(t)
	must(t, s.AddInput(Input{ID: "1", Session: "a", Terminal: "pppppppppppppppp", Tag: "mac", Text: "hello", State: "sent", Created: 1}))
	must(t, s.AddInput(Input{ID: "2", Session: "a", Terminal: "local", Tag: "本机", Text: "hello", State: "sent", Created: 2}))
	must(t, s.AddInput(Input{ID: "3", Session: "a", Terminal: "local", Tag: "本机", Text: "/compact", State: "sent", Created: 3}))
	must(t, s.AddInput(Input{ID: "4", Session: "b", Terminal: "local", Tag: "本机", Text: "queued", State: "queued", Created: 4}))
	for _, c := range []struct{ session, text, terminal, tag string }{
		{"a", "[mac] hello", "pppppppppppppppp", "mac"},
		{"a", "[本机] hello", "local", "本机"},
		{"a", "/compact", "local", "本机"},
		{"a", "hello", "", ""},       // typed in a terminal: no tag
		{"b", "[本机] queued", "", ""}, // not sent yet
		{"b", "[mac] hello", "", ""}, // another session's
	} {
		id, tag, ok := s.SourceByText(c.session, c.text)
		if id != c.terminal || tag != c.tag || ok != (c.terminal != "") {
			t.Errorf("%s %q: %q %q %v", c.session, c.text, id, tag, ok)
		}
	}
}
