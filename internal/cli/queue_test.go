package cli

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
)

// While an agent's turn runs, a message said in its channel (ir api message.create) that wakes
// it joins that turn, a person's as an agent's: nothing waits in the queue for the turn's end
// (kumo, 2026-11-19), and the turn's last reply (internal/sessions/{id} --wait) is the one to it.
func TestSendJoinsTurn(t *testing.T) {
	_, work := rig(t)
	// The turn is held (HOLD) till a message joins it: one that waited for its end would not end it.
	r := ir("api", "channel.create", "_data.agent=claude", "_data.cwd="+atHost(work), "_data.text=one HOLD")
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

	// An agent's: another channel's agent, added to this one by a person, calls its agent there,
	// as an agent's ir does (it runs in the session it speaks as), while the turn a person began
	// is held.
	r = ir("api", "channel.create", "_data.agent=claude", "_data.cwd="+atHost(work), "_data.text=hi", "--wait")
	if r.code != 0 {
		t.Fatalf("another: %+v", r)
	}
	other := agentOf(t, strings.Split(r.out, "\n")[0])
	if r := person(t, "api", "POST", "internal/channels/"+ch+"/members", "session="+other); r.code != 0 {
		t.Fatalf("join: %+v", r)
	}
	t.Setenv("IRIDIUM_SESSION", other)
	// What it is shown as there: no name of its own yet, its model's (docs/channels.md "称呼").
	nick := ""
	for _, l := range strings.Split(ir("api", "GET", "internal/channels/"+ch+"/members", "--pick", "members.session,members.shown").out, "\n") {
		if c := strings.Split(l, "\t"); len(c) == 2 && c[0] == sid {
			nick = c[1]
		}
	}
	if nick != "Fake 1" {
		t.Fatalf("the channel's agent is called by %q", nick)
	}
	// Two shown by one name: <at name/> of it would name both; a name for it in the channel.
	nick = "Rin"
	if r := person(t, "api", "PATCH", "internal/channels/"+ch+"/members/"+nodeOf(t)+"/agent:"+sid, "nick="+nick); r.code != 0 {
		t.Fatalf("its name there: %+v", r)
	}
	if r := person(t, "api", "message.create", "channel_id="+ch, "_data.text=@"+nick+" seven HOLD"); r.code != 0 {
		t.Fatalf("a person's: %+v", r)
	}
	// Said in the channel: what it had not read of it is printed, with no wait.
	if r := ir("api", "message.create", "channel_id="+ch, `_data.text=<at name="`+nick+`"/> eight`); r.code != 0 || !strings.Contains(r.out, "one HOLD") {
		t.Errorf("an agent's: %+v", r)
	}
	if q := queue(); len(q) != 0 {
		t.Errorf("an agent's message waits: %q", q)
	}
	if want, r := answered(t, ch, "@"+nick+" eight"), ir("api", "GET", "internal/sessions/"+sid, "--wait"); r.code != 0 || !strings.HasPrefix(strings.ReplaceAll(r.out, `<at name="`+nick+`"/>`, "@"+nick), want+"\n") {
		t.Errorf("the turn an agent's joined: %+v, not %q", r, want)
	}
	if r := ir("api", "message.list", "channel_id="+ch); !strings.Contains(r.out, ": @"+nick+" seven HOLD") {
		t.Errorf("message.list: %+v", r)
	}
	// A person's command named in the channel: its agent's alone, not said there; --wait waits
	// on that agent's turn and prints its reply (a compaction has none, not the one before it).
	if r := person(t, "api", "message.create", "channel_id="+ch, "_data.text=@"+nick+" /compact", "--wait"); r.code != 0 || strings.Contains(r.out, "eight") {
		t.Errorf("a command: %+v", r)
	}
	if r := ir("api", "message.list", "channel_id="+ch); strings.Contains(r.out, "@"+nick+" /compact") {
		t.Errorf("the command was said in the channel: %+v", r)
	}
}

// A linked channel may be known only to the node serving message.create. Sending without
// --wait needs only its receipt, including any messages the caller has not read yet.
func TestSendChannelWithoutLookup(t *testing.T) {
	var out, errs bytes.Buffer
	hc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		var body string
		status := http.StatusOK
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/meta":
			body = `{"logins":[{"platform":"ir","user":{"id":"speaker"}}]}`
		case "POST /v1/message.create":
			body = `[{"_data":{"said":true,"unseen":"previous message"}}]`
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			status, body = http.StatusUnprocessableEntity, `{"code":"no_such_session"}`
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
	code := RunAt([]string{"api", "message.create", "channel_id=1234abcd", "content=hello"}, &out, &errs, hc, At{Session: "agent"})
	if code != 0 || out.String() != "previous message\n" || errs.Len() != 0 {
		t.Fatalf("send: %d, stdout %q, stderr %q", code, out.String(), errs.String())
	}
}
