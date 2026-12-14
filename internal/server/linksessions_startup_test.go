package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/hub"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/sessions"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/store/storetest"
)

func TestLinkFirstHostedSnapshotAfterStartup(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.StateDir = t.TempDir()
	st := storetest.Open(t, filepath.Join(cfg.StateDir, "iridium.db"))
	h := hub.New()
	m, err := session.New(session.Options{Config: cfg, Store: st, Hub: h, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	const name, glyph = "Haru", "🌸"
	id := session.NewChannelID()
	link := serverlink.Link{ID: "peer"}
	dir := filepath.Join(session.HoldRoot(cfg.StatePath()), id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	meta, err := json.Marshal(api.Session{ID: id, Agent: api.AgentClaude, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, session.MetaFile), meta, 0600); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAgentCalled(id, name); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProfile(store.ChannelProfileKey(id), store.Profile{Avatar: glyph}); err != nil {
		t.Fatal(err)
	}
	if err := st.Keep(heldKey(id, linkWhose(link)), session.HeldPeer); err != nil {
		t.Fatal(err)
	}

	// Discovery published this session before the server installed its callbacks.
	m.Load()
	m.Refresh([]string{id})
	s := New(cfg, m, h, t.Logf)
	defer s.Close()
	if _, err := s.links.Add(link); err != nil {
		t.Fatal(err)
	}
	if s.initErr != nil {
		t.Fatal(s.initErr)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	served := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		defer close(served)
		ws, err := websocket.Accept(w, req, nil)
		if err != nil {
			t.Errorf("accept Link: %v", err)
			return
		}
		defer ws.CloseNow()
		_ = (linkLocal{s: s}).ServeSessions(req.Context(), link, &sessions.WS{C: ws})
	}))
	defer ts.Close()

	r := sessions.NewRemote("peer")
	r.Seed(api.SessionState{Session: api.Session{ID: id}, AgentName: name})
	r.Follow([]string{id})
	states := make(chan api.SessionState, 4)
	r.OnState = func(key string, raw json.RawMessage) {
		var state api.SessionState
		if key == "session:"+id && json.Unmarshal(raw, &state) == nil && !state.Offline {
			states <- state
		}
	}
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- r.Attach(ctx, &sessions.WS{C: ws}) }()
	defer func() {
		cancel()
		_ = ws.CloseNow()
		<-done
		<-served
	}()
	check := func(want string) api.SessionState {
		t.Helper()
		select {
		case got := <-states:
			if last := r.Last(id); got.AgentName != want || last == nil || last.AgentName != want {
				t.Fatalf("Link snapshot name = %q, cached = %+v, want %q", got.AgentName, last, want)
			}
			return got
		case <-ctx.Done():
			t.Fatal("no Link snapshot")
			return api.SessionState{}
		}
	}
	first := check(name)
	if first.Title != name || first.Face != "g"+shortHash(glyph) {
		t.Fatalf("first Link snapshot title %q, face %q", first.Title, first.Face)
	}
	blank := ""
	if err := (localSessions{Manager: m, s: s}).PatchAgent(ctx, id, sessions.AgentPatch{Name: &blank}); err != nil {
		t.Fatal(err)
	}
	check("")
}
