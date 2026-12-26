package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
)

// A server takes what the one before left it: the sessions another Iridium runs as they were last
// said, and every login's unread as it was, which it counts anew once it serves.
func TestLeft(t *testing.T) {
	t.Parallel()
	r := newRestartRig(t)
	const far = "0b0e4a4e-7d6c-4f0a-9d43-2c1f5a3a8b11"
	row, _ := json.Marshal(farRow{App: "peer", Login: "claude"})
	said, _ := json.Marshal(api.SessionState{Session: api.Session{ID: far, Agent: api.AgentClaude, Title: "elsewhere"}})
	for k, v := range map[string][]byte{farPrefix + far: row, farStatePrefix + far: said} {
		if err := r.st.Keep(k, string(v)); err != nil {
			t.Fatal(err)
		}
	}
	unreads := func(s *Server) (all map[string]api.ChannelUnreads) {
		t.Helper()
		if err := json.Unmarshal(s.hub.Get("unread"), &all); err != nil {
			t.Fatal(err)
		}
		return all
	}

	l, stop := r.up()
	ch := l.create(200, "web", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "first"})
	l.waitReply("web", ch, "ok: first")
	l.want(200, "web", "POST", "/v1/internal/channels/"+ch+"/read", api.Read{Seq: 1 << 40}, nil)
	var reader string
	for deadline := time.Now().Add(10 * time.Second); reader == ""; time.Sleep(10 * time.Millisecond) {
		for who, u := range unreads(l.s) {
			if _, ok := u[ch]; ok {
				reader = who
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("no unread counted")
		}
	}
	stop()
	left := l.s.Left()
	was, ok := left.Unread[reader][ch]
	if !ok || left.Far[far] == nil {
		t.Fatalf("left: %+v", left)
	}

	// Not in the store any more, and counted wrong: what is told is what was left.
	if err := r.st.ForgetKept(farStatePrefix + far); err != nil {
		t.Fatal(err)
	}
	wrong := was
	wrong.N += 99
	left.Unread[reader][ch] = wrong
	r.left = left
	l, stop = r.upWith(func(s *Server) {
		if st, _ := s.far.FarLast(far); st == nil || st.Title != "elsewhere" || !st.Offline {
			t.Errorf("the session elsewhere: %+v", st)
		}
		if got := unreads(s)[reader][ch]; got != wrong {
			t.Errorf("unread before it serves: %+v, left %+v", got, wrong)
		}
	})
	defer stop()
	for deadline := time.Now().Add(10 * time.Second); unreads(l.s)[reader][ch] != was; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("unread once it serves: %+v, want %+v", unreads(l.s)[reader][ch], was)
		}
	}
}
