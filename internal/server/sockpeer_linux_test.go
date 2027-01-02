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

	"github.com/kumoSleeping/iridium/internal/term"
)

// Helper keeps a child alive until stdin closes, optionally setting RLIMIT_LOCKS to a test tier.
// The test process itself never lowers its own RLIMIT_LOCKS.
func TestDetachedPeerHelperProcess(t *testing.T) {
	if os.Getenv("IRIDIUM_DETACHED_HELPER") != "1" {
		return
	}
	switch os.Getenv("IRIDIUM_DETACHED_TIER") {
	case "daemon":
		l := unix.Rlimit{Cur: 1 << 30, Max: 1 << 30}
		if err := unix.Setrlimit(unix.RLIMIT_LOCKS, &l); err != nil {
			t.Fatalf("setrlimit: %v", err)
		}
	case "webterm":
		l := unix.Rlimit{Cur: (1 << 30) + 1, Max: (1 << 30) + 1}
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

func TestDetachedSocketPeerOrigins(t *testing.T) {
	t.Parallel()
	var cur unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_LOCKS, &cur); err != nil || cur.Max != unix.RLIM_INFINITY {
		t.Skipf("test process RLIMIT_LOCKS is not unlimited (max=%d err=%v)", cur.Max, err)
	}
	spawn := func(t *testing.T, tier string) int {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestDetachedPeerHelperProcess$")
		cmd.Env = append(os.Environ(), "IRIDIUM_DETACHED_HELPER=1", "IRIDIUM_DETACHED_TIER="+tier)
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

	outsidePID := spawn(t, "outside")
	webTermPID := spawn(t, "webterm")
	daemonPID := spawn(t, "daemon")

	srv := start(t).s
	srv.detached = true
	ended := srv.terms.Add(term.Info{ID: "t-ended"}, 80, 24)
	ended.End(term.Exit{})

	var gotOwnTerm bool
	h := srv.socketHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotOwnTerm = callerOf(r).ownTerm
		w.WriteHeader(http.StatusOK)
	}))
	call := func(pid int, hdr http.Header) *httptest.ResponseRecorder {
		gotOwnTerm = false
		req := httptest.NewRequest(http.MethodPost, "/v1/message.create", nil)
		for k, vs := range hdr {
			req.Header[k] = vs
		}
		req = req.WithContext(context.WithValue(req.Context(), socketPeerKey{}, pid))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	srv.PeerMarked = true
	if rec := call(outsidePID, nil); rec.Code != http.StatusOK || gotOwnTerm {
		t.Fatalf("unlimited got code=%d ownTerm=%v body=%s", rec.Code, gotOwnTerm, rec.Body.String())
	}
	if rec := call(webTermPID, nil); rec.Code != http.StatusOK || !gotOwnTerm {
		t.Fatalf("webterm got code=%d ownTerm=%v body=%s", rec.Code, gotOwnTerm, rec.Body.String())
	}
	if rec := call(webTermPID, http.Header{HeaderTerm: {ended.ID}}); rec.Code != http.StatusOK || !gotOwnTerm {
		t.Fatalf("webterm with ended term header got code=%d ownTerm=%v body=%s", rec.Code, gotOwnTerm, rec.Body.String())
	}
	if rec := call(webTermPID, http.Header{HeaderScript: {"ch/sc"}}); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "cannot claim a script from a session or terminal") {
		t.Fatalf("webterm claiming script got code=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := call(daemonPID, nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "terminal outside Iridium") {
		t.Fatalf("daemon/agent got code=%d body=%s", rec.Code, rec.Body.String())
	}

	srv.PeerMarked = false
	for name, pid := range map[string]int{"outside": outsidePID, "webterm": webTermPID, "daemon": daemonPID} {
		if rec := call(pid, nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "terminal outside Iridium") {
			t.Fatalf("unmarked %s got code=%d body=%s", name, rec.Code, rec.Body.String())
		}
	}
}
