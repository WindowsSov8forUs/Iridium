package relay

import (
	"context"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
)

// say has author say text in ch (a person's words, or Iridium's note): its number.
func (g *rig) say(ch, author, kind, text string) int64 {
	g.t.Helper()
	m, _, err := g.log.Say(channel.Message{ChannelMessage: store.ChannelMessage{Channel: ch, Author: author, Kind: kind, Text: text}})
	if err != nil {
		g.t.Fatal(err)
	}
	return m.Seq
}

// A turn Iridium begins (a greeting, a wake-up) is counted to a person (kumo, 2026-12-07): the
// newest person's message it is given, else the one it is for (who invited it), else its opener,
// else no one: Iridium's own row (system), never an owner (kumo, 2026-12-07: there is none). This
// machine's own way in as no one is no one. Its words stay Iridium's.
func TestIridiumTurnsPaidByPerson(t *testing.T) {
	g := newRig(t)
	g.channel("c1", 0, "a")
	g.say("c1", "kumo", channel.KindUser, "hi")
	g.say("c1", "mapo", channel.KindUser, "make it")
	seq := g.say("c1", api.SystemID, channel.KindEvent, "kumo 邀请了 a")
	kumo := web("kumo")
	greet := func(origin *gate.Identity) session.Call {
		t.Helper()
		n := len(g.ss.given("a"))
		if _, err := g.r.Deliver(context.Background(), Delivery{Channel: "c1", To: "a", Seq: seq, Said: "hello?", From: session.From(api.SystemID, ""), Origin: origin}); err != nil {
			t.Fatal(err)
		}
		got := g.ss.given("a")
		if len(got) != n+1 {
			t.Fatalf("given: %+v", got)
		}
		return got[n].call
	}
	// The greeting of an agent kumo invited, given mapo's words it had not seen: mapo's.
	if c := greet(&kumo); c.Who != "n1/mapo" || c.From != api.SystemID {
		t.Errorf("greeting with a person's words: %+v", c)
	}
	// Nothing unseen: the one who invited it.
	if c := greet(&kumo); c.Who != "n1/kumo" {
		t.Errorf("greeting with none: %+v", c)
	}
	// A cron's wake-up, none unseen and no one it is for: its opener, else Iridium's own.
	g.h.openers = map[string]gate.Identity{"a": web("opener")}
	if c := greet(nil); c.Who != "n1/opener" {
		t.Errorf("a wake-up with none: %+v", c)
	}
	g.h.openers = nil
	if c := greet(nil); c.Who != api.SystemID {
		t.Errorf("a wake-up, no opener: %+v", c)
	}
	// For this machine's own way in as no one, opened by it too: Iridium's own.
	host := gate.HostIdentity
	g.h.openers = map[string]gate.Identity{"a": host}
	if c := greet(&host); c.Who != api.SystemID {
		t.Errorf("for the host, opened by it: %+v", c)
	}
}
