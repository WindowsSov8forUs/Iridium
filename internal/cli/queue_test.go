package cli

import (
	"io"
	"strings"
	"testing"
)

// While an agent's turn runs, a message said in its channel (ir api message.create) that wakes
// it joins that turn, a person's as an agent's: nothing waits in the queue for the turn's end
// (kumo, 2026-11-19), and the turn's last reply (internal/sessions/{id} --wait) is the one to it.
func TestSendJoinsTurn(t *testing.T) {
	_, work := rig(t)
	// The turn is held (HOLD) till a message joins it: one that waited for its end would not end it.
	r := ir("api", "channel.create", "_data.agent=claude", "_data.cwd="+work, "_data.text=one HOLD")
	ch := strings.TrimSpace(r.out)
	if r.code != 0 || len(ch) != 36 {
		t.Fatalf("new: %+v", r)
	}
	sid := agentOf(t, ch)
	queue := func() []string {
		t.Helper()
		var st struct {
			Queue []struct{ Text string } `json:"queue"`
		}
		if err := newEnv(io.Discard, io.Discard).do("GET", "/v1/internal/sessions/"+sid, nil, &st); err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, q := range st.Queue {
			texts = append(texts, q.Text)
		}
		return texts
	}
	// A person's, from a shell that is no agent's: said in the channel, nothing printed.
	if r := person(t, "api", "message.create", "channel_id="+ch, "_data.text=two"); r.code != 0 || r.out != "" {
		t.Errorf("a person's: %+v", r)
	}
	if q := queue(); len(q) != 0 {
		t.Errorf("a person's message waits: %q", q)
	}
	if want, r := answered(t, ch, "two"), ir("api", "GET", "internal/sessions/"+sid, "--wait"); r.code != 0 || !strings.HasPrefix(r.out, want+"\n") {
		t.Errorf("the turn it joined: %+v, not %q", r, want)
	}
	if r := ir("api", "message.list", "channel_id="+ch); !strings.Contains(r.out, "\tok: #1: one HOLD") {
		t.Errorf("message.list: %+v", r)
	}

	// An agent's: another channel's agent joins this one and calls its agent there, as an agent's
	// ir does (it runs in the session it speaks as), while the turn a person began is held.
	r = ir("api", "channel.create", "_data.agent=claude", "_data.cwd="+work, "_data.text=hi", "--wait")
	if r.code != 0 {
		t.Fatalf("another: %+v", r)
	}
	other := agentOf(t, strings.Split(r.out, "\n")[0])
	t.Setenv("IRIDIUM_SESSION", other)
	if r := ir("api", "POST", "internal/channels/"+ch+"/members", "session="+other); r.code != 0 {
		t.Fatalf("join: %+v", r)
	}
	nick := ""
	for _, l := range strings.Split(ir("api", "GET", "internal/channels/"+ch+"/members", "--pick", "members.session,members.nick").out, "\n") {
		if c := strings.Split(l, "\t"); len(c) == 2 && c[0] == sid {
			nick = c[1]
		}
	}
	if nick == "" {
		t.Fatal("the channel's agent has no nick")
	}
	if r := person(t, "api", "message.create", "channel_id="+ch, "_data.text=@"+nick+" seven HOLD"); r.code != 0 {
		t.Fatalf("a person's: %+v", r)
	}
	// Said in the channel: what it had not read of it is printed, with no wait.
	if r := ir("api", "message.create", "channel_id="+ch, "_data.text=@"+nick+" eight"); r.code != 0 || !strings.Contains(r.out, "one HOLD") {
		t.Errorf("an agent's: %+v", r)
	}
	if q := queue(); len(q) != 0 {
		t.Errorf("an agent's message waits: %q", q)
	}
	if want, r := answered(t, ch, "@"+nick+" eight"), ir("api", "GET", "internal/sessions/"+sid, "--wait"); r.code != 0 || !strings.HasPrefix(r.out, want+"\n") {
		t.Errorf("the turn an agent's joined: %+v, not %q", r, want)
	}
	if r := ir("api", "message.list", "channel_id="+ch); !strings.Contains(r.out, ": @"+nick+" seven HOLD") {
		t.Errorf("message.list: %+v", r)
	}
}
