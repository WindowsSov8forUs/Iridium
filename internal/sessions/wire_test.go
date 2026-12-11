package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/kumoSleeping/iridium/internal/version"
)

// slowConn writes at most rate bytes a second, as a slow uplink sends.
type slowConn struct {
	net.Conn
	rate int
}

func (c slowConn) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		k := min(len(p), 4<<10)
		time.Sleep(time.Duration(k) * time.Second / time.Duration(c.rate))
		m, err := c.Conn.Write(p[:k])
		n += m
		if err != nil {
			return n, err
		}
		p = p[k:]
	}
	return n, nil
}

// A big message goes in frames: a ping waits for one of them, not for the whole message, which
// on a slow uplink takes longer than websocket gives a ping or a pong to be written (5 s).
func TestWSPingBetweenFrames(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ws.SetReadLimit(64 << 20)
		for {
			if _, _, err := ws.Read(r.Context()); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	const rate = 1 << 20
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return slowConn{Conn: c, rate: rate}, nil
	}}}
	ctx := t.Context()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), &websocket.DialOptions{HTTPClient: hc})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	go func() { _, _, _ = c.Read(ctx) }() // a pong is read by a Read going on
	w := &WS{C: c}

	big := json.RawMessage(`"` + strings.Repeat("x", 2*rate) + `"`) // two seconds to send
	start := time.Now()
	wrote := make(chan error, 1)
	go func() { wrote <- w.Write(ctx, Msg{M: "UploadPart", A: []json.RawMessage{big}}) }()
	time.Sleep(200 * time.Millisecond)
	pinged := time.Now()
	if err := w.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	ping := time.Since(pinged)
	if err := <-wrote; err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	if took < 3*time.Second/2 || ping > took/4 {
		t.Fatalf("a ping took %v while a message took %v", ping, took)
	}
	t.Logf("a ping took %v while a message took %v", ping, took)
}

// An Iridium refused as older (B's Attach: ErrPeerOld) is told B's hello first, its release
// (跟随升级), then reads why as the connection closes: ErrHereOld, which its link dials again less
// often for (link's driveSessions).
func TestWSRefusedOld(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		_ = NewRemote("an app with a rather long name that goes on and on").Attach(r.Context(), &WS{C: ws})
	}))
	defer srv.Close()
	ctx := t.Context()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	a := &WS{C: c}
	if err := a.Write(ctx, Msg{Hello: &Hello{Methods: Methods(), Node: "node-a"}}); err != nil { // no Wire: older
		t.Fatal(err)
	}
	if m, err := a.Read(ctx); err != nil || m.Hello == nil || m.Hello.Version != version.Version {
		t.Fatalf("B's hello: %+v %v", m, err)
	}
	if _, err := a.Read(ctx); !errors.Is(err, ErrHereOld) {
		t.Fatalf("refused as older: %v", err)
	}
}
