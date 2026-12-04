package executor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

// A join is up once its hello is answered, not from the dial (kumo, 2026-12-04: connected at the
// computer, offline at the server); its end is told (Disconnected), and one whose hello is never
// answered is dialed again.
func TestLinkUp(t *testing.T) {
	old := helloWait
	helloWait = 300 * time.Millisecond
	t.Cleanup(func() { helloWait = old })
	answer := make(chan struct{})
	var dials atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		n := dials.Add(1)
		_, b, err := ws.Read(r.Context())
		if err != nil {
			return
		}
		var f wire.Frame
		_ = json.Unmarshal(b, &f)
		if n == 1 {
			<-r.Context().Done() // the first: its hello never answered
			return
		}
		<-answer
		res, _ := json.Marshal(wire.HelloReply{Name: "pc"})
		out, _ := json.Marshal(wire.Frame{ID: f.ID, Result: res})
		_ = ws.Write(r.Context(), websocket.MessageText, out)
		time.Sleep(200 * time.Millisecond)
		// Then it ends.
	}))
	defer srv.Close()
	connected, gone := make(chan string, 4), make(chan error, 4)
	e, err := New(Options{URL: "ws" + strings.TrimPrefix(srv.URL, "http"), Token: "t", State: t.TempDir(), Logf: func(string, ...any) {},
		Connected: func(name string) { connected <- name }, Disconnected: func(err error) { gone <- err }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = e.Run(ctx) }()
	defer e.Close()
	// Dialed, its hello not answered: not up; then given up on.
	time.Sleep(100 * time.Millisecond)
	if up, _ := e.Link(); up || dials.Load() != 1 {
		t.Fatalf("up before its hello is answered: %v (dials %d)", up, dials.Load())
	}
	select {
	case err := <-gone:
		if !strings.Contains(err.Error(), "hello") {
			t.Fatalf("the unanswered hello's end: %v", err)
		}
	case <-time.After(15 * time.Second): // the close's own wait for the other side, 5 s
		t.Fatal("a hello never answered was waited for for ever")
	}
	// Dialed again; still not up till the answer.
	for end := time.Now().Add(5 * time.Second); dials.Load() < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not dialed again")
		}
	}
	if up, _ := e.Link(); up {
		t.Fatal("up before the second hello is answered")
	}
	close(answer)
	select {
	case name := <-connected:
		if up, _ := e.Link(); !up || name != "pc" {
			t.Fatalf("connected as %q, up %v", name, up)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not connected")
	}
	// The connection ends: told, and not up.
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("its end not told")
	}
	if up, _ := e.Link(); up {
		t.Fatal("up after its end")
	}
}
