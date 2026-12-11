package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ident"
)

// An ID taken as input is written whole (docs/node.md "身份"): one written short (agent:<s>, a
// bare login, ir_web/…) is refused by the one parser, 422 bad_id, whatever the way in, and the
// answer says the whole form; written whole, it is taken.
func TestShortIDsRefused(t *testing.T) {
	t.Parallel()
	l := start(t)
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	session := l.agentOf(ch)
	agent := ident.AgentOf(l.s.self, session)
	bad := func(what string, code int, raw, full string) {
		t.Helper()
		var e struct{ Code, Message string }
		_ = json.Unmarshal([]byte(raw), &e)
		if code != 422 || e.Code != "bad_id" || !strings.Contains(e.Message, `"`+full+`"`) {
			t.Errorf("%s: %d %s, want 422 bad_id naming %s", what, code, raw, full)
		}
	}
	var raw string
	code := l.do("web", "PUT", "/v1/internal/channels/"+ch+"/people", api.People{People: []string{"agent:" + session}}, &raw)
	bad("a channel's people", code, raw, agent)
	code = l.do("web", "PATCH", "/v1/internal/channels/"+ch+"/members/agent:"+session, api.MemberPatch{Nick: new("helper")}, &raw)
	bad("a member's path", code, raw, agent)
	code = l.do("web", "PUT", "/v1/internal/channels/"+ch+"/people", api.People{People: []string{"ir_web/*"}}, &raw)
	bad("ir_web's people", code, raw, l.s.self+"/*")
	code = l.sat("web", "message.create", map[string]any{"channel_id": ch, "content": `<at id="agent:` + session + `"/> hi`}, &raw)
	bad("an <at id>", code, raw, agent)
	// Written whole: taken.
	l.want(200, "web", "PATCH", "/v1/internal/channels/"+ch+"/members/"+agent, api.MemberPatch{Nick: new("helper")}, nil)
	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": `<at id="` + agent + `"/> hi`}, nil)
	// No short form of anything here (a node not linked here, no ID at all): said, naming no one,
	// as it was written.
	for _, id := range []string{"zzzzzzzzzzzzzzzz/somebody", "nobody at all"} {
		var sent []struct{ Content string }
		l.wantSat(200, "web", "message.create", map[string]any{"channel_id": ch, "content": `<at id="` + id + `"/> there`}, &sent)
		if len(sent) != 1 || !strings.Contains(sent[0].Content, id) {
			t.Errorf("an <at id> of %q: %+v", id, sent)
		}
	}
}

// Paired again (the link made anew), another Iridium is the same app here, by its node ID: its
// TOKEN renewed, its logins kept, no second app of it.
func TestRepairSameNode(t *testing.T) {
	t.Parallel()
	b, a := start(t), start(t)
	rm := pairLink(t, a, b)
	if rm.App != a.s.self {
		t.Fatalf("A at B: %s, not its node %s", rm.App, a.s.self)
	}
	if _, found, _ := b.s.st.Login(a.s.self, "claude"); !found {
		t.Fatal("A's offered login not at B")
	}
	tok := b.s.gate().TokenHash(a.s.self)
	a.want(200, "socket", "DELETE", "/v1/internal/serverlinks/"+a.s.links.List()[0].ID, nil, nil)
	if again := pairLink(t, a, b); again.App != a.s.self {
		t.Fatalf("paired again as %s", again.App)
	}
	var apps api.Apps
	b.want(200, "socket", "GET", "/v1/internal/apps", nil, &apps)
	n := 0
	for _, x := range apps.Apps {
		if x.Type == "iridium" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d apps of another Iridium at B: %+v", n, apps.Apps)
	}
	if b.s.gate().TokenHash(a.s.self) == tok {
		t.Error("its TOKEN not renewed")
	}
	if _, found, _ := b.s.st.Login(a.s.self, "claude"); !found {
		t.Error("its login not kept")
	}
}
