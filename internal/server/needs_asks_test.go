package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/gate"
	"github.com/kumoSleeping/iridium/internal/store"
)

// The needs queue carries every session's open asks, for whoever may use the session (one that
// sees it), answered at the session's card.
func TestNeedsAsks(t *testing.T) {
	t.Parallel()
	l := start(t)
	now := time.Now()
	// u1 an admin without bash, u2 a login of an app (limited as a guest), u3 a login of this node
	// not a guest.
	bot := l.newApp("bot")
	l.s.st.AddLogin(bot.App.ID, "u", "u", 20, now)
	if ok, err := l.s.st.ApproveLogin(bot.App.ID, "u", now); !ok || err != nil {
		t.Fatal(ok, err)
	}
	u1 := caller{Identity: l.s.webWho(l.addGuest("narrow"), "")}
	u2 := caller{Identity: gate.Identity{App: bot.App.ID, Login: "u"}}
	u3 := caller{Identity: l.s.webWho(l.addGuest("pad"), "")}
	if err := l.s.setHostAccess(u3.Login, store.Access{Bash: true}); err != nil {
		t.Fatal(err)
	}
	if err := l.s.setHostAccess(u1.Login, store.Access{Admin: true}); err != nil {
		t.Fatal(err)
	}

	// The ask is the agent's session's, not its channel's.
	cr := l.agentOf(l.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "please ASK"}))
	var ask api.Need
	for end := time.Now().Add(10 * time.Second); ask.ID == "" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		var ns api.Needs
		l.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
		for _, n := range ns.Pending {
			if n.Kind == api.NeedAsk {
				ask = n
			}
		}
	}
	if ask.Session != cr || ask.Card == nil || ask.Card.ID != ask.ID || ask.Card.Kind != "permission" {
		t.Fatalf("the ask: %+v", ask)
	}
	all := l.s.asks.everything().Pending
	if len(l.s.needsFor(u1, all)) != 0 || len(l.s.needsFor(u2, all)) != 0 || len(l.s.needsFor(u3, all)) != 1 {
		t.Fatalf("an ask for who may use its session only: u1 %+v, u2 %+v, u3 %+v", l.s.needsFor(u1, all), l.s.needsFor(u2, all), l.s.needsFor(u3, all))
	}
	// The stream's "needs" as its caller sees it.
	if f := l.s.streamFilter(u1); string(f("needs", mustJSON(l.s.asks.everything()))) != `{"pending":[]}` {
		t.Fatal("u1's stream has the ask")
	}
	for _, who := range []caller{u1, u3} {
		code := l.satAs(who.Login, "internal/button", map[string]string{"id": ask.ID, "option": "allow"}, nil)
		if who.Login == u1.Login && code != 422 || who.Login == u3.Login && code != 200 {
			t.Fatalf("answer %s: %d", who.Login, code)
		}
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var ns api.Needs
		l.want(200, "socket", "GET", "/v1/internal/needs", nil, &ns)
		if len(ns.Pending) == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("answered, still there: %+v", ns.Pending)
		}
	}

}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
