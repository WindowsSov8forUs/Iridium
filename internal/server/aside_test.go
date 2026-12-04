package server

import (
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
)

// A session started for a channel, in whose own nobody spoke, is no channel of its own
// (docs/relay.md): what it says is said where it is called. ir and the apps neither list it nor
// read its words from its own channel, unless they ask for all; the page reads them as before.
func TestMemberSessionIsNoChannel(t *testing.T) {
	t.Parallel()
	l, ch, second := two(t)
	l.send("web", ch, api.Send{Text: "@claude2 hello"})
	l.waitSaid("web", ch, "ok: #")
	listed := func(as string, all bool) (first, member bool) {
		t.Helper()
		body := map[string]any{}
		if all {
			body["_data"] = map[string]any{"all": true}
		}
		var out satori.List[satori.Channel]
		l.wantSat(200, as, "channel.list", body, &out)
		for _, c := range out.Data {
			first, member = first || c.ID == ch, member || c.ID == second
		}
		return first, member
	}
	words := func(as string, all bool) int {
		t.Helper()
		body := map[string]any{"channel_id": second}
		if all {
			body["_data"] = map[string]any{"all": true}
		}
		var out satori.BidiList[satori.Message]
		l.wantSat(200, as, "message.list", body, &out)
		return len(out.Data)
	}
	if first, member := listed("socket", false); !first || member {
		t.Errorf("ir's list: the channel %v, the member's session %v", first, member)
	}
	if _, member := listed("socket", true); !member {
		t.Errorf("ir's list of all has not the member's session")
	}
	if _, member := listed("web", false); !member {
		t.Errorf("the page's list has not the member's session")
	}
	if n := words("socket", false); n != 0 {
		t.Errorf("ir reads %d messages in the member's own channel", n)
	}
	if words("socket", true) == 0 || words("web", false) == 0 {
		t.Errorf("its words are not there for one that asks for all, or for the page")
	}
	// A person speaks to it there: a conversation, a channel as any.
	l.send("web", second, api.Send{Text: "you alone"})
	l.waitSaid("web", second, "ok: you alone")
	if _, member := listed("socket", false); !member {
		t.Errorf("spoken to in its own channel, it is not listed")
	}
	if words("socket", false) == 0 {
		t.Errorf("spoken to in its own channel, its words are not read")
	}
}
