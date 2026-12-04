package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/ctx/assemble"
)

// A credential stored from a channel's composer (PUT internal/secrets/{name} with the channel):
// its agent is told, after the next message it is given (one not naming it too), the name, the
// glimpse and its note, once; never the value, and the masker leaves the glimpse as it is. In a
// channel of several, each of its agents, the next time it is given something there.
func TestSecretStoredHint(t *testing.T) {
	t.Parallel()
	const value = "sk-abcdefghij1234567890xy9f"
	l := start(t)
	id := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "hi"})
	l.waitReply("web", id, "ok: hi")
	note := "OpenAI, for the evals"
	l.want(200, "web", "PUT", "/v1/internal/secrets/OPENAI_KEY", api.SetSecret{Value: value, Note: &note, Session: id}, nil)
	l.send("web", id, api.Send{Text: "hello"})
	l.waitReply("web", id, "ok: hello")
	const hint = "Stored as a credential: OPENAI_KEY (sk-a…9f) — OpenAI, for the evals. Write {{OPENAI_KEY}} in its place"
	agent := l.agentOf(id)
	if n := toldIn(t, l, agent, hint, value); n != 1 {
		t.Fatalf("told %d times, want once", n)
	}
	if m := l.s.MaskText(hint); m != hint {
		t.Fatalf("masked: %q", m)
	}
	l.send("web", id, api.Send{Text: "again"})
	l.waitReply("web", id, "ok: again")
	if n := toldIn(t, l, agent, hint, value); n != 1 {
		t.Fatalf("told again: %d", n)
	}

	// A channel of several: each agent, as it is next given something there.
	var ms api.ChannelMembers
	l.want(200, "web", "POST", "/v1/internal/channels/"+id+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "guest"}, &ms)
	guest := ms.Members[len(ms.Members)-1].Session
	l.want(200, "web", "PUT", "/v1/internal/secrets/DB_PASS", api.SetSecret{Value: "pw-0123456789abcdZ", Session: id}, nil)
	l.send("web", id, api.Send{Text: "@guest look"})
	l.waitSaid("web", id, "@guest ", "look")
	for end := time.Now().Add(10 * time.Second); toldIn(t, l, guest, "Stored as a credential: DB_PASS (pw-0…dZ).", "pw-0123456789abcdZ") != 1; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the guest was not told")
		}
	}
}

// toldIn is how many of what session's agent was given have want in them; one with not in it
// fails the test.
func toldIn(t *testing.T, l *live, session, want, not string) int {
	t.Helper()
	rows, err := l.s.st.Injections(session, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, in := range rows {
		if strings.Contains(in.Record, not) {
			t.Fatalf("the value given: %s", in.Record)
		}
		var rec assemble.Record
		if json.Unmarshal([]byte(in.Record), &rec) == nil && strings.Contains(rec.Text, want) {
			n++
		}
	}
	return n
}
