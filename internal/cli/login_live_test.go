package cli

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// The terminal's login against a running Iridium (IR_LOGIN_LIVE its public address; skipped
// without): asked for here, allowed there by whoever runs the test (the code is written to
// IR_LOGIN_LIVE_CODE's file), then the chat's first requests, its event stream, a route it may
// not use, and the logout.
func TestLoginLive(t *testing.T) {
	address := os.Getenv("IR_LOGIN_LIVE")
	if address == "" {
		t.Skip("IR_LOGIN_LIVE: a running Iridium's public address")
	}
	tmp := t.TempDir()
	t.Setenv("IRIDIUM_SOCKET", filepath.Join(tmp, "none.sock"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "state"))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	k, err := askLogin(ctx, address, func(at, code string) {
		t.Logf("open %s, code %s", at, code)
		if p := os.Getenv("IR_LOGIN_LIVE_CODE"); p != "" {
			_ = os.WriteFile(p, []byte(code), 0o600)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("logged in as %s, device %s", k.Name, k.Device)
	if err := k.save(); err != nil {
		t.Fatal(err)
	}
	e := newEnv(io.Discard, io.Discard)
	if err := chatEnv("", e); err != nil {
		t.Fatal(err)
	}
	lg, err := e.login()
	if err != nil || lg.User == nil {
		t.Fatalf("meta: %v %+v", err, lg)
	}
	t.Logf("meta: %s %s", lg.Platform, lg.User.ID)
	ws, _, err := websocket.Dial(ctx, "ws://ir/v1/events", &websocket.DialOptions{HTTPClient: e.hc})
	if err != nil {
		t.Fatalf("the event stream: %v", err)
	}
	ws.CloseNow()
	for path, want := range map[string]int{"/v1/internal/me": 200, "/v1/internal/needs": 403, "/v1/internal/secrets": 403} {
		resp, err := e.hc.Get("http://ir" + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("GET %s: %d, want %d", path, resp.StatusCode, want)
		}
	}
	resp, err := e.hc.Post("http://ir/v1/channel.list", "application/json", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("channel.list: %d", resp.StatusCode)
	}
	if code := logoutCmd([]string{address}, io.Discard, io.Discard); code != 0 {
		t.Fatalf("logout: %d", code)
	}
	if _, err := (&loginTransport{k: k}).cookieNow(ctx); !errors.Is(err, errLoginGone) {
		t.Fatalf("its key after logout: %v", err)
	}
}
