package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
)

func TestLocalExecutorReconnect(t *testing.T) {
	h, dial := localReconnectRig(t)
	headless, drop := dial(wire.Hello{Headless: true})
	original := h.LocalHeadless(wire.CapRun)
	dir, id := startLocalHold(t, h, original, "one")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := headless.Notify(ctx, "out", wire.OutEvent{Hold: id, Data: "before\n"}); err != nil {
		t.Fatal(err)
	}
	waitLocal(t, "initial output", func() bool { return hold.OutSize(dir) == 7 })

	dial(wire.Hello{})
	desktop := h.Local(wire.CapRun)
	if desktop == original || h.LocalHeadless(wire.CapRun) != original {
		t.Fatal("the desktop did not connect alongside the headless executor")
	}
	missing, _ := startLocalHold(t, h, original, "missing")
	drop()
	waitLocal(t, "disconnect", func() bool { _, ok := original.Hello(); return !ok })
	disconnected := original.changed()
	state, err := original.Launcher().State(ctx, "one")
	if err != nil || !state.Exists || state.Active != "disconnected" {
		t.Fatalf("state during disconnect: %+v, %v", state, err)
	}
	input := hold.NewInput(dir)
	t.Cleanup(func() { _ = input.Close() })
	if err := input.WriteLine([]byte("during disconnect")); err != nil {
		t.Fatal(err)
	}

	reconnected, _ := dial(wire.Hello{Headless: true, Holds: []wire.HoldState{{Hold: id, OutSize: 7}}})
	if h.LocalHeadless(wire.CapRun) != original || h.Local(wire.CapRun) != desktop {
		t.Fatal("headless reconnect changed which machine owns either executor")
	}
	original.expireLocal(disconnected, "stale disconnect")
	waitLocal(t, "missing holder exit", func() bool {
		e, _ := hold.ReadExit(missing)
		return e != nil && e.From == "holder"
	})
	waitLocal(t, "queued input", func() bool { return hold.OutSize(dir) > 7 })
	b, err := os.ReadFile(filepath.Join(dir, hold.FileOutLog))
	if err != nil || string(b) != "before\nduring disconnect\n" {
		t.Fatalf("mirrored output: %q, %v", b, err)
	}
	if e, err := hold.ReadExit(dir); err != nil || e != nil {
		t.Fatalf("exit after reconnection: %+v, %v", e, err)
	}
	if err := reconnected.Notify(ctx, "exit", map[string]any{"hold": id, "from": "agent", "code": 0}); err != nil {
		t.Fatal(err)
	}
	waitLocal(t, "real exit", func() bool {
		e, _ := hold.ReadExit(dir)
		return e != nil && e.Code != nil && *e.Code == 0
	})
}

func TestLocalExecutorReconnectTimeout(t *testing.T) {
	h, dial := localReconnectRig(t)
	h.localReconnectWait = 100 * time.Millisecond
	_, drop := dial(wire.Hello{})
	m := h.Local(wire.CapRun)
	dir, _ := startLocalHold(t, h, m, "lost")
	drop()
	waitLocal(t, "disconnect timeout", func() bool {
		e, _ := hold.ReadExit(dir)
		return e != nil && e.From == "holder"
	})
	waitLocal(t, "expired executor removal", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.machines[m.id] == nil
	})
}

func TestLocalExecutorProcessOutlivesSocket(t *testing.T) {
	h, dial := localReconnectRig(t)
	h.localReconnectWait = 20 * time.Millisecond
	var checks atomic.Int64
	h.LocalProcessStart = func(pid int) (uint64, error) {
		checks.Add(1)
		return 42, nil
	}
	hi := wire.Hello{PID: 1234}
	_, drop := dial(hi)
	m := h.Local(wire.CapRun)
	dir, id := startLocalHold(t, h, m, "retained")
	lost, _ := startLocalHold(t, h, m, "lost")
	drop()
	waitLocal(t, "process checked past the fallback deadline", func() bool { return checks.Load() >= 3 })
	for _, d := range []string{dir, lost} {
		if e, err := hold.ReadExit(d); err != nil || e != nil {
			t.Fatalf("exit while the process is alive: %+v, %v", e, err)
		}
	}

	hi.Holds = []wire.HoldState{{Hold: id}}
	c, drop := dial(hi)
	if h.Local(wire.CapRun) != m {
		t.Fatal("the reconnect did not identify the original process")
	}
	waitLocal(t, "missing holder", func() bool {
		e, _ := hold.ReadExit(lost)
		return e != nil && e.From == "holder"
	})
	if err := c.Notify(t.Context(), "exit", map[string]any{"hold": id, "from": "agent", "code": 0}); err != nil {
		t.Fatal(err)
	}
	waitLocal(t, "retained holder's real exit", func() bool {
		e, _ := hold.ReadExit(dir)
		return e != nil && e.Code != nil && *e.Code == 0
	})

	lost, _ = startLocalHold(t, h, m, "no-holds")
	drop()
	waitLocal(t, "disconnected again", func() bool { _, online := m.Hello(); return !online })
	hi.Holds = nil
	dial(hi)
	waitLocal(t, "empty holder snapshot", func() bool {
		e, _ := hold.ReadExit(lost)
		return e != nil && e.From == "holder"
	})
}

func TestLocalExecutorProcessExit(t *testing.T) {
	for _, reason := range []string{"gone", "reused PID"} {
		t.Run(reason, func(t *testing.T) {
			h, dial := localReconnectRig(t)
			h.localReconnectWait = 20 * time.Millisecond
			var changed atomic.Bool
			h.LocalProcessStart = func(pid int) (uint64, error) {
				if !changed.Load() {
					return 42, nil
				}
				if reason == "gone" {
					return 0, os.ErrNotExist
				}
				return 43, nil
			}
			hi := wire.Hello{PID: 1234}
			_, drop := dial(hi)
			m := h.Local(wire.CapRun)
			dir, id := startLocalHold(t, h, m, "retained")
			drop()
			waitLocal(t, "disconnected", func() bool { _, online := m.Hello(); return !online })
			changed.Store(true)
			if reason == "reused PID" {
				hi.Holds = []wire.HoldState{{Hold: id}}
				dial(hi)
				if h.Local(wire.CapRun) == m {
					t.Fatal("a different process took over the old holder")
				}
			}
			waitLocal(t, "process exit", func() bool {
				e, _ := hold.ReadExit(dir)
				return e != nil && e.From == "holder"
			})
			b, err := os.ReadFile(filepath.Join(dir, hold.FileErrLog))
			if err != nil || string(b) != "local executor process exited\n" {
				t.Fatalf("exit reason: %q, %v", b, err)
			}
		})
	}
}

func localReconnectRig(t *testing.T) (*Hub, func(wire.Hello) (*wire.Conn, func())) {
	root := t.TempDir()
	h := &Hub{Dir: func(unit string) string { return filepath.Join(root, unit) }}
	var seq atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeLocal(w, r, fmt.Sprintf("%s-%d", LocalExecID, seq.Add(1)), "local")
	}))
	t.Cleanup(srv.Close)
	return h, func(hi wire.Hello) (*wire.Conn, func()) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		drop := func() { _ = ws.CloseNow() }
		t.Cleanup(drop)
		c := wire.NewConn(ws)
		c.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			if method == "hold.write" {
				var p wire.WriteParams
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, err
				}
				var off int64
				for _, st := range hi.Holds {
					if st.Hold == p.Hold {
						off = st.OutSize
					}
				}
				if err := c.Notify(ctx, "out", wire.OutEvent{Hold: p.Hold, Off: off, Data: p.Line + "\n"}); err != nil {
					return nil, err
				}
			}
			return nil, nil
		}
		go func() { _ = c.Run(t.Context()) }()
		hi.Protocol, hi.Sep, hi.Caps = wire.Protocol, "/", []string{wire.CapRun}
		if err := c.Call(ctx, "hello", hi, nil); err != nil {
			t.Fatal(err)
		}
		waitLocal(t, "executor hello", func() bool {
			if hi.Headless {
				return h.LocalHeadless(wire.CapRun) != nil
			}
			m := h.Local(wire.CapRun)
			if m == nil {
				return false
			}
			got, _ := m.Hello()
			return got != nil && !got.Headless
		})
		return c, drop
	}
}

func startLocalHold(t *testing.T, h *Hub, m *Machine, unit string) (string, string) {
	t.Helper()
	dir := h.Dir(unit)
	if err := hold.Prepare(dir, hold.Spec{Argv: []string{"fake"}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Launcher().Start(t.Context(), platform.Unit{Name: unit}); err != nil {
		t.Fatal(err)
	}
	var rm relayMeta
	waitLocal(t, "hold start", func() bool {
		return readJSON(filepath.Join(dir, FileRemote), &rm) == nil && rm.Started
	})
	return dir, rm.Hold
}

func waitLocal(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("waiting for " + what)
}
