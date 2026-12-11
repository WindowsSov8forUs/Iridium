package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/channel"
	"github.com/kumoSleeping/iridium/internal/discover"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
)

// oldSession is the id of the session testdata/own has: one that is its own channel, as the
// daemon before 2026-12-05 left it; foundSession, one Iridium only found on disk.
const (
	oldSession   = "ee7582c5-9ff1-4194-be61-047fb11ee34c"
	foundSession = "agent-a0b1c2d3e4f5a6b7c"
)

// No session is a channel (kumo, 2026-12-06): what is said to a session, one Iridium hosts or
// only found on this computer, is refused, its words no channel's, and nothing is made for it;
// its log is none. Its own command (/clear) goes to it in no channel. No agent joins a session,
// and a channel is no agent to add to another.
func TestSpokenToSession(t *testing.T) {
	t.Parallel()
	// The session manager's discovery is this index, as the daemon's is.
	var ix *discover.Index
	srv, cfg, work := setupWith(t, func(o *session.Options) {
		empty := t.TempDir()
		ix = discover.New(discover.Options{ClaudeDir: o.Config.ClaudeHome, CodexHome: empty, PiSessions: empty, DshHome: empty, Store: o.Store, Hub: o.Hub, Procs: discover.ProcFS{Root: empty}, Logf: t.Logf, Settle: 10 * time.Millisecond})
		o.Discovery = ix
	})
	st := srv.st
	// A record Iridium did not write: a session of this folder, found.
	const found = "0c7a52d1-3e6b-4f0a-9d1c-5b2e8a4f6c3d"
	record, err := os.ReadFile("testdata/own/record.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	rec := strings.ReplaceAll(strings.ReplaceAll(string(record), "/the/folder/the/old/session/was/in", work), oldSession, found)
	p := filepath.Join(cfg.ClaudeHome, "projects", strings.ReplaceAll(work, "/", "-"), found+".jsonl")
	os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
	ix.SetOnChange(srv.m.Refresh)
	if err := ix.Start(); err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	srv.Discover = ix
	web := httptest.NewServer(srv.Handler(false))
	defer web.Close()
	d := struct{ base string }{web.URL}
	c := logged(srv, web.Client())
	row := func(id string) (api.Session, bool) {
		for _, s := range sessionsAt(t, c, d.base) {
			if s.ID == id {
				return s, true
			}
		}
		return api.Session{}, false
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(30 * time.Millisecond) {
		if s, ok := row(found); ok && !s.Hosted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the session is not found: %+v", sessionsAt(t, c, d.base))
		}
	}
	// said waits for words of the session's agent in channel ch with these parts.
	said := func(ch, by string, parts ...string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(30 * time.Millisecond) {
			ms, err := st.ChannelMessages(ch, 0, 0, 1000)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ms {
				ok := m.Kind == channel.KindSaid && m.Author == ident.AgentOf(srv.self, by) && !strings.Contains(m.Data, `"writing"`)
				for _, p := range parts {
					ok = ok && strings.Contains(m.Text, p)
				}
				if ok {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("no words of %s with %q in %s: %+v", by, parts, ch, ms)
			}
		}
	}
	post := func(path string, body string) int {
		req, _ := http.NewRequest("POST", d.base+path, strings.NewReader(body))
		pageHeaders(t, c, d.base, req)
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}

	// Spoken to: refused, nothing made, nothing written under its id.
	before := len(sessionsAt(t, c, d.base))
	var body string
	if code := satAt(t, c, d.base, "message.create", map[string]any{"channel_id": found, "_data": map[string]any{"text": "hello again"}}, &body); code != http.StatusUnprocessableEntity || !strings.Contains(body, "no_such_channel") {
		t.Fatalf("spoken to: %d %s", code, body)
	}
	if code := satAt(t, c, d.base, "message.list", map[string]any{"channel_id": found}, &body); code != http.StatusUnprocessableEntity {
		t.Errorf("its log: %d %s", code, body)
	}
	if code := satAt(t, c, d.base, "channel.get", map[string]any{"channel_id": found}, &body); code != http.StatusUnprocessableEntity {
		t.Errorf("as a channel: %d %s", code, body)
	}
	if now := len(sessionsAt(t, c, d.base)); now != before {
		t.Errorf("%d rows after, %d before", now, before)
	}
	if ms, err := st.ChannelMessages(found, 0, 0, 1000); err != nil || len(ms) != 0 {
		t.Errorf("written under the session: %+v (%v)", ms, err)
	}
	var l satori.List[satori.Channel]
	satAt(t, c, d.base, "channel.list", map[string]any{"_data": map[string]any{"all": true}}, &l)
	for _, x := range l.Data {
		if x.ID == found {
			t.Errorf("listed as a channel")
		}
	}

	// No agent joins a session; a channel is no agent of another.
	if code := post("/v1/internal/channels/"+found+"/members", `{"agent":"claude"}`); code != 400 {
		t.Errorf("an agent added to a session: %d", code)
	}
	ch, _ := createAt(t, c, d.base, api.NewSession{Cwd: atHost(work)})
	other, _ := createAt(t, c, d.base, api.NewSession{Cwd: atHost(work)})
	if code := post("/v1/internal/channels/"+other+"/members", `{"session":"`+ch+`"}`); code != 400 {
		t.Errorf("a channel added to a channel as an agent: %d", code)
	}
	// In a channel it is a member of, out of the archive, it answers there.
	no := false
	if code := patchAt(t, c, d.base, found, api.SessionPatch{Archived: &no}); code != 200 {
		t.Fatalf("out of the archive: %d", code)
	}
	if code := post("/v1/internal/channels/"+ch+"/members", `{"session":"`+found+`","nick":"old"}`); code != 200 {
		t.Fatalf("joined: %d", code)
	}
	if code, r := sendAt(t, c, d.base, ch, api.Send{Text: "@old hello again"}); code != 200 {
		t.Logf("DEBUG %d %+v", code, r)
		t.Fatalf("said in its channel: %d", code)
	}
	said(ch, found, "ok: #", "hello again")

	// Its own command goes to it in no channel of its own: none (422); named in the channel, it
	// is its alone. Cleared, the session it goes on in is the channel's member in its place.
	if code, _ := sendAt(t, c, d.base, found, api.Send{Text: "/clear"}); code != 422 {
		t.Fatalf("a command to the session: %d", code)
	}
	code, r := sendAt(t, c, d.base, ch, api.Send{Text: "@old /clear"})
	if code != 200 || !r.Command || r.Session != ch {
		t.Fatalf("cleared: %d %+v", code, r)
	}
	if a := agentAt(t, c, d.base, ch); a == "" || a == found {
		t.Errorf("the channel's agent after the clear is %q (the old session %s)", a, found)
	}
}
