package desktop

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/update"
)

// An Iridium's side read over its stream as it is told, its rows' faces fetched once and given
// to the pages as data: URLs; its stream gone, it is told down, its rows kept.
func TestSideStream(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	var pic bytes.Buffer
	_ = png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 8, 8)))
	var faces atomic.Int32
	told := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/internal/face" { // the Iridium's own face, for the rail
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pic.Bytes())
			return
		}
		if strings.HasSuffix(r.URL.Path, "/avatar") {
			faces.Add(1)
			_, _ = w.Write(pic.Bytes())
			return
		}
		select {
		case <-told:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		default:
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		_, b, err := ws.Read(r.Context())
		var id struct {
			Op   int             `json:"op"`
			Body satori.Identify `json:"body"`
		}
		if err != nil || json.Unmarshal(b, &id) != nil || id.Op != satori.OpIdentify || !slices.Contains(id.Body.Watch, "side") {
			t.Errorf("identify: %s", b)
			return
		}
		row := api.SideRow{ID: "c1", Title: "接入 QQ 机器人", Face: "/v1/internal/channels/c1/avatar?of=channel&v=1", UpdatedAt: 1}
		side := api.Side{Needs: []api.SideRow{}, Done: []api.SideRow{row}, Running: []api.SideRow{}, Favs: []api.SideRow{row}}
		msg, _ := json.Marshal(map[string]any{"op": satori.OpState, "body": map[string]any{"type": "state", "data": map[string]any{"key": "side", "value": side}}})
		_ = ws.Write(r.Context(), websocket.MessageText, msg)
		<-told
	}))
	defer srv.Close()
	if _, err := updateConfig(func(c *Config) { c.Servers = append(c.Servers, Server{URL: srv.URL, LoggedIn: true, Title: "霓虹"}) }); err != nil {
		t.Fatal(err)
	}
	u := &ui{pageCookies: func(string) string { return "" }, upd: newSelfUpdate(update.Options{}, false, func() {}, func() {}, t.Logf)}
	defer func() {
		u.mu.Lock()
		u.quitting = true
		u.mu.Unlock()
		u.sideSync()
	}()
	u.sideSync()
	got := func() []sideServer {
		c, _ := loadConfig()
		return u.sidePayload(c, u.railOrder(c))
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		p := got()
		if len(p) == 1 && p[0].Side != nil && len(p[0].Side.Favs) == 1 && strings.HasPrefix(p[0].Side.Favs[0].Face, "data:image/") {
			if !p[0].Up || p[0].Title != "霓虹" || !strings.HasPrefix(p[0].Side.Done[0].Face, "data:image/") {
				t.Errorf("payload: %+v", p[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("payload: %+v", p)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := faces.Load(); n != 1 {
		t.Errorf("the face fetched %d times, once wanted", n)
	}
	// Its stream up, the Iridium's own face had for the rail (otae-c #577: one added kept its
	// letter till the app started again).
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if c, _ := loadConfig(); strings.HasPrefix(c.server(srv.URL).Face, "data:image/") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the Iridium's face never had")
		}
	}
	close(told)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		p := got()
		if len(p) == 1 && !p[0].Up && p[0].Side != nil && len(p[0].Side.Favs) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stream down / rows kept never observed: %+v", p)
		}
	}
}

// Reordering the favorites shown keeps those not shown (archived, not seen) where they were.
func TestFavReorder(t *testing.T) {
	have := []string{"a", "x", "b", "c"}
	if got := favReorder(have, []string{"c", "a", "b"}); !slices.Equal(got, []string{"c", "x", "a", "b"}) {
		t.Errorf("got %v", got)
	}
	if got := favReorder(have, []string{"b", "gone", "a"}); !slices.Equal(got, []string{"b", "x", "a", "c"}) {
		t.Errorf("one no longer there: %v", got)
	}
}

// An Iridium this computer is not lent to (授权操作 off) is in the rail all the same: its side
// is read and given to the pages (otae-c, 2026-12-07: its page lost its own favorites).
func TestSidePayloadNotLent(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	c := Config{Servers: []Server{{URL: "https://ir-test.example", LoggedIn: true, Off: true}}}
	u := &ui{}
	if p := u.sidePayload(c, u.railOrder(c)); len(p) != 1 || p[0].URL != "https://ir-test.example" {
		t.Fatalf("payload: %+v", p)
	}
}

func TestSideInstancesIsolated(t *testing.T) {
	c := Config{Servers: []Server{{URL: "https://a.example", LoggedIn: true}}}
	u1 := &ui{
		pageCookies: func(string) string { return "sid=1" },
		side:        sideState{sides: map[string]sideAt{"https://a.example": {Up: true, Side: api.Side{Asks: 2}}}},
	}
	u2 := &ui{
		pageCookies: func(string) string { return "sid=2" },
	}
	if got1, got2 := u1.cookies("https://a.example"), u2.cookies("https://a.example"); got1 != "sid=1" || got2 != "sid=2" {
		t.Fatalf("cookies leaked across instances: %q / %q", got1, got2)
	}
	if got1, got2 := u1.todoCount(), u2.todoCount(); got1 != 2 || got2 != 0 {
		t.Fatalf("todoCount leaked across instances: %d / %d", got1, got2)
	}
	p1, p2 := u1.sidePayload(c, u1.railOrder(c)), u2.sidePayload(c, u2.railOrder(c))
	if !p1[0].Up || p2[0].Up {
		t.Fatalf("sidePayload leaked across instances: u1=%+v u2=%+v", p1[0], p2[0])
	}
}

func TestTodoCountSkipsNonTargetChannelNeeds(t *testing.T) {
	u := &ui{
		side: sideState{sides: map[string]sideAt{
			"https://a.example": {
				Up: true,
				Side: api.Side{
					Asks: 1,
					Needs: []api.SideRow{
						{ID: "c1", Needs: "confirm", Asked: true, Mine: true, Lamp: api.StatusWaiting},
						{ID: "c2", Needs: "for someone else", Asked: false, Mine: false, Lamp: api.StatusIdle},
						{ID: "c3", At: "me", Mine: true, Lamp: api.StatusIdle},
					},
				},
			},
		}},
	}
	if got := u.todoCount(); got != 3 {
		t.Fatalf("todoCount() = %d, want 3 (1 ask + c1 + c3, skipping c2)", got)
	}
}
