package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// A person's words in a channel of one agent are on the channel's row as they are sent, not once
// its agent writes them into its record: Claude records a message only as it takes it in (after
// the call it runs, or once a stopped one has started), and the row's line lagged 5–10 s behind
// the chat (kumo, 2026-12-01). The agent's reply follows from its record.
func TestListShowsSentWordsAtOnce(t *testing.T) {
	t.Parallel()
	l := start(t)
	id := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: l.work, Text: "one LONGWAIT"})
	agent := l.agentOf(id)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var st api.SessionState
		l.do("web", "GET", "/v1/internal/sessions/"+agent, nil, &st)
		if st.Status == api.StatusRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not running: %+v", st)
		}
	}
	stream := watchStates(t, l.base, nil, "list")
	firstState(t, stream)
	// LATER: the fake keeps it till its five-second turn ends, as Claude's queue does.
	sent := time.Now()
	l.wantSat(200, "web", "message.create", map[string]any{"channel_id": id, "content": "two LATER"}, nil)
	lastOf := func(raw []byte) string {
		var e api.StateEvent
		var rows []api.Session
		if json.Unmarshal(raw, &e) != nil || e.Key != "list" {
			return ""
		}
		b, _ := json.Marshal(e.Value)
		json.Unmarshal(b, &rows)
		for _, s := range rows {
			if s.ID == id && s.Last != nil {
				return s.Last.Text
			}
		}
		return ""
	}
	for deadline := time.After(3 * time.Second); ; {
		select {
		case st, ok := <-stream:
			if !ok {
				t.Fatal("the stream closed")
			}
			if lastOf(st.Data) == "two LATER" {
				t.Logf("on the row %v after it was sent", time.Since(sent).Round(time.Millisecond))
				if d := time.Since(sent); d > time.Second {
					t.Fatalf("on the row only %v after it was sent", d)
				}
				return
			}
		case <-deadline:
			t.Fatal("the words sent not on the row 3 s after")
		}
	}
}
