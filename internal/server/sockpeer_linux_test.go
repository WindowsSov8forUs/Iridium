package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// Helper keeps a child alive until stdin closes, optionally lowering RLIMIT_LOCKS first.
// The test process itself never lowers its own RLIMIT_LOCKS.
func TestDetachedPeerHelperProcess(t *testing.T) {
	if os.Getenv("IRIDIUM_DETACHED_HELPER") != "1" {
		return
	}
	if os.Getenv("IRIDIUM_DETACHED_LOWER") == "1" {
		l := unix.Rlimit{Cur: 1 << 30, Max: 1 << 30}
		if err := unix.Setrlimit(unix.RLIMIT_LOCKS, &l); err != nil {
			t.Fatalf("setrlimit: %v", err)
		}
	}
	if _, err := os.Stdout.Write([]byte("R")); err != nil {
		return
	}
	var b [1]byte
	_, _ = os.Stdin.Read(b[:])
}

func TestDetachedSocketPeerUncertain(t *testing.T) {
	t.Parallel()
	var cur unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_LOCKS, &cur); err != nil || cur.Max != unix.RLIM_INFINITY {
		t.Skipf("test process RLIMIT_LOCKS is not unlimited (max=%d err=%v)", cur.Max, err)
	}
	spawn := func(t *testing.T, lower bool) int {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestDetachedPeerHelperProcess$")
		lv := "0"
		if lower {
			lv = "1"
		}
		cmd.Env = append(os.Environ(), "IRIDIUM_DETACHED_HELPER=1", "IRIDIUM_DETACHED_LOWER="+lv)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = stdin.Close()
			_ = cmd.Wait()
		})
		var buf [1]byte
		if _, err := stdout.Read(buf[:]); err != nil {
			t.Fatalf("wait helper ready: %v", err)
		}
		return cmd.Process.Pid
	}

	unloweredPID := spawn(t, false)
	loweredPID := spawn(t, true)

	srv := start(t).s
	srv.detached = true
	h := srv.socketHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	call := func(pid int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/message.create", nil)
		req = req.WithContext(context.WithValue(req.Context(), socketPeerKey{}, pid))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	srv.PeerMarked = true
	if rec := call(unloweredPID); rec.Code != http.StatusOK {
		t.Fatalf("marked+unlowered got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := call(loweredPID); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "this process may be an agent's: it cannot act in person on") {
		t.Fatalf("marked+lowered got %d: %s", rec.Code, rec.Body.String())
	}
	srv.PeerMarked = false
	if rec := call(unloweredPID); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "this process may be an agent's: it cannot act in person on") {
		t.Fatalf("unmarked+unlowered got %d: %s", rec.Code, rec.Body.String())
	}
}
