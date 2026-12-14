//go:build !windows

package remote_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/hold"
	"github.com/kumoSleeping/iridium/internal/platform"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/remote/executor"
	"github.com/kumoSleeping/iridium/internal/remote/wire"
	"github.com/kumoSleeping/iridium/internal/testagent"
)

// rig is a hub behind an HTTP server, and an executor connected to it.
type rig struct {
	t      *testing.T
	root   string // hold directories, by unit
	srv    *httptest.Server
	mu     sync.Mutex
	hub    *remote.Hub
	kind   string // the executor: "go" (internal/remote/executor) or "node" (the dsh plugin's)
	drop   func()
	stop   func()
	state  string
	refuse bool
	opts   func(*executor.Options) // the Go executor's, changed
	exe    *executor.Executor      // the Go one, running now
}

func (r *rig) setRefuse(v bool) {
	r.mu.Lock()
	r.refuse = v
	r.mu.Unlock()
}

// kinds runs test with each executor: the Go one, and the dsh plugin's if node is there.
func kinds(t *testing.T, test func(t *testing.T, kind string)) {
	t.Parallel()
	eachKind(t, func(t *testing.T, kind string) { t.Parallel(); test(t, kind) })
}

// eachKind is kinds one after the other: for a test that sets the environment (t.Setenv).
func eachKind(t *testing.T, test func(t *testing.T, kind string)) {
	for _, k := range []string{"go", "node"} {
		t.Run(k, func(t *testing.T) {
			if k == "node" {
				testagent.DSHPlugin(t)
			}
			test(t, k)
		})
	}
}

func newRig(t *testing.T, kind string) *rig { return newRigWith(t, kind, nil, nil) }

// newRigWith is newRig with the hub and the Go executor's options changed first.
func newRigWith(t *testing.T, kind string, hub func(*remote.Hub), opts func(*executor.Options)) *rig {
	t.Helper()
	r := &rig{t: t, root: t.TempDir(), state: t.TempDir(), kind: kind, opts: opts}
	r.hub = r.newHub()
	if hub != nil {
		hub(r.hub)
	}
	var serveWG sync.WaitGroup
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		serveWG.Add(1)
		defer serveWG.Done()
		if req.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		r.mu.Lock()
		h, refuse := r.hub, r.refuse
		r.mu.Unlock()
		if refuse {
			http.Error(w, "away", http.StatusServiceUnavailable)
			return
		}
		h.Serve(w, req, "m1", "pc")
	}))
	t.Cleanup(func() {
		r.srv.Close()
		serveWG.Wait()
	})
	r.startExecutor()
	t.Cleanup(func() { r.stop() })
	r.waitOnline()
	return r
}

func (r *rig) newHub() *remote.Hub {
	return &remote.Hub{Dir: func(unit string) string { return filepath.Join(r.root, unit) }, Logf: r.t.Logf}
}

func (r *rig) startExecutor() {
	url := "ws" + strings.TrimPrefix(r.srv.URL, "http") + "/v1/internal/exec"
	if r.kind == "node" {
		cmd := exec.Command("node", filepath.Join(testagent.DSHPlugin(r.t), "test", "run.mjs"), url, "tok", r.state)
		cmd.Stderr = testWriter{r.t}
		if err := cmd.Start(); err != nil {
			r.t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		r.drop = func() { _ = cmd.Process.Signal(syscall.SIGUSR1) }
		r.stop = func() {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			}
		}
		return
	}
	o := executor.Options{URL: url, Token: "tok", State: r.state, Logf: r.t.Logf, Shell: true}
	if r.opts != nil {
		r.opts(&o)
	}
	exe, err := executor.New(o)
	if err != nil {
		r.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = exe.Run(ctx); close(done) }()
	r.drop, r.stop = exe.Drop, func() { cancel(); <-done; exe.Close() }
	r.mu.Lock()
	r.exe = exe
	r.mu.Unlock()
}

func (r *rig) busy() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.exe.Busy()
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(b []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(b), "\n"))
	return len(b), nil
}

func (r *rig) machine() *remote.Machine {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hub.Machine("m1")
}

func (r *rig) waitOnline() {
	r.t.Helper()
	waitFor(r.t, "online", func() bool { _, ok := r.machine().Hello(); return ok })
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func readOut(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, hold.FileOutLog))
	return string(b)
}

// start prepares unit's hold directory with a shell echoing its input, and starts it there.
func (r *rig) start(unit string) (string, *hold.Input) {
	r.t.Helper()
	dir := filepath.Join(r.root, unit)
	spec := hold.Spec{Argv: []string{"/bin/sh", "-c", `echo ready; while read l; do echo "got $l"; done; echo bye`}, Env: os.Environ(), Cwd: r.state}
	if err := hold.Prepare(dir, spec); err != nil {
		r.t.Fatal(err)
	}
	if err := r.machine().Launcher().Start(context.Background(), platform.Unit{Name: unit}); err != nil {
		r.t.Fatal(err)
	}
	in := hold.NewInput(dir)
	waitFor(r.t, "ready", func() bool { return strings.Contains(readOut(dir), "ready\n") })
	return dir, in
}

func TestRelay(t *testing.T) { kinds(t, testRelay) }

func testRelay(t *testing.T, kind string) {
	r := newRig(t, kind)
	dir, in := r.start("u1")
	for _, l := range []string{"one", "two"} {
		if err := in.WriteLine([]byte(l)); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "two", func() bool { return strings.Contains(readOut(dir), "got two\n") })

	// The connection goes and comes back: input written meanwhile goes after it, output is not
	// lost or doubled.
	r.setRefuse(true)
	r.drop()
	waitFor(t, "offline", func() bool { _, ok := r.machine().Hello(); return !ok })
	st, _ := r.machine().Launcher().State(context.Background(), "u1")
	if !st.Exists || st.Active != "disconnected" {
		t.Fatalf("state while away: %+v", st)
	}
	if err := in.WriteLine([]byte("three")); err != nil {
		t.Fatal(err)
	}
	r.setRefuse(false)
	r.waitOnline()
	waitFor(t, "three", func() bool { return strings.Contains(readOut(dir), "got three\n") })

	// This side restarts: a new hub takes the holder up from its files.
	r.mu.Lock()
	r.hub = r.newHub()
	r.mu.Unlock()
	r.drop()
	r.waitOnline()
	st, _ = r.machine().Launcher().State(context.Background(), "u1")
	if !st.Exists {
		t.Fatal("not taken up")
	}
	if err := in.WriteLine([]byte("four")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "four", func() bool { return strings.Contains(readOut(dir), "got four\n") })

	if err := r.machine().Launcher().Stop(context.Background(), "u1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "exit", func() bool { e, _ := hold.ReadExit(dir); return e != nil })
	e, _ := hold.ReadExit(dir)
	if e.Code == nil || *e.Code != 0 {
		t.Fatalf("exit %+v", e)
	}
	if got, want := readOut(dir), "ready\ngot one\ngot two\ngot three\ngot four\nbye\n"; got != want {
		t.Fatalf("out.log %q, want %q", got, want)
	}
	if st, _ := r.machine().Launcher().State(context.Background(), "u1"); st.Exists {
		t.Fatal("still there after its exit")
	}
	// The executor forgets it.
	waitFor(t, "forgotten", func() bool {
		ents, _ := os.ReadDir(filepath.Join(r.state, "holds"))
		return len(ents) == 0
	})
}

// The sessions say which agents idle between turns (Launcher.Idle): the executor hears it as it
// changes and each time it connects, and counts only the others busy (an update's restart need
// not wait for them). Away, it counts them all. One that does not say CapIdle is told nothing.
func TestIdleHolds(t *testing.T) {
	t.Parallel()
	r := newRig(t, "go")
	r.start("u1")
	r.start("u2")
	l := r.machine().Launcher().(remote.Launcher)
	if n := r.busy(); n != 2 {
		t.Fatalf("none said idle: %d busy", n)
	}
	l.Idle("u1", true)
	waitFor(t, "u1 idle there", func() bool { return r.busy() == 1 })
	l.Idle("u2", true)
	waitFor(t, "both idle there", func() bool { return r.busy() == 0 })
	l.Idle("u2", false) // a turn begins
	waitFor(t, "u2 at work there", func() bool { return r.busy() == 1 })
	l.Idle("u2", true)
	waitFor(t, "u2 idle again", func() bool { return r.busy() == 0 })

	// Away: what was said is void; back: said again.
	r.setRefuse(true)
	r.drop()
	waitFor(t, "offline", func() bool { _, ok := r.machine().Hello(); return !ok })
	waitFor(t, "all at work while away", func() bool { return r.busy() == 2 })
	r.setRefuse(false)
	r.waitOnline()
	waitFor(t, "idle again once back", func() bool { return r.busy() == 0 })

	// This side restarts: its sessions say it again, the holders taken up.
	r.mu.Lock()
	r.hub = r.newHub()
	r.mu.Unlock()
	r.drop()
	r.waitOnline()
	waitFor(t, "all at work for a new hub", func() bool { return r.busy() == 2 })
	l = r.machine().Launcher().(remote.Launcher)
	l.Idle("u1", true)
	l.Idle("u2", true)
	time.Sleep(100 * time.Millisecond)
	if n := r.busy(); n != 2 {
		t.Fatalf("said idle before taken up: %d busy", n) // no hold of theirs known yet
	}
	for _, u := range []string{"u1", "u2"} {
		if st, _ := l.State(context.Background(), u); !st.Exists {
			t.Fatalf("%s not taken up", u)
		}
	}
	waitFor(t, "idle as the new hub says", func() bool { return r.busy() == 0 })

	// An older executor: nothing is sent it.
	old := newRigWith(t, "go", nil, func(o *executor.Options) { o.NoIdle = true })
	old.start("u3")
	old.machine().Launcher().(remote.Launcher).Idle("u3", true)
	time.Sleep(200 * time.Millisecond)
	if n := old.busy(); n != 1 {
		t.Fatalf("an older executor: %d busy", n)
	}
}

func TestMirror(t *testing.T) { kinds(t, testMirror) }

func testMirror(t *testing.T, kind string) {
	r := newRig(t, kind)
	ctx := context.Background()
	src := filepath.Join(r.state, "t.jsonl")
	local := filepath.Join(r.root, "mirror", "t.jsonl")
	m := r.machine()
	if err := os.WriteFile(src, []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Mirror(ctx, src, local); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(src, os.O_WRONLY|os.O_APPEND, 0)
	_, _ = f.WriteString(strings.Repeat("b", 5000) + "\n")
	f.Close()
	if err := m.Mirror(ctx, src, local); err != nil {
		t.Fatal(err)
	}
	if a, b := mustRead(t, src), mustRead(t, local); a != b {
		t.Fatal("not the same after growing")
	}
	// Rewritten, longer: fetched whole again.
	if err := os.WriteFile(src, []byte(strings.Repeat("c", 6000)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Mirror(ctx, src, local); err != nil {
		t.Fatal(err)
	}
	if a, b := mustRead(t, src), mustRead(t, local); a != b {
		t.Fatal("not the same after a rewrite")
	}
	// Shrunk.
	if err := os.WriteFile(src, []byte("d\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Mirror(ctx, src, local); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, local); got != "d\n" {
		t.Fatalf("after shrinking %q", got)
	}
	if _, err := m.Stat(ctx, filepath.Join(os.Getenv("HOME"), ".ssh", "id")); !wire.IsCode(err, wire.CodeDenied) {
		t.Fatalf("~/.ssh: %v", err)
	}
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A relay ended here whatever its executor says (a stop, then a kill, not answered): its exit is
// written and it is there no more.
func TestRelayEnd(t *testing.T) {
	r := newRig(t, "go")
	dir, _ := r.start("u9")
	l, ok := r.machine().Launcher().(interface{ End(name, why string) })
	if !ok {
		t.Fatal("the launcher cannot end a relay")
	}
	l.End("u9", "did not end when stopped")
	e, _ := hold.ReadExit(dir)
	if e == nil || e.From != "holder" {
		t.Fatalf("exit %+v", e)
	}
	if st, _ := r.machine().Launcher().State(context.Background(), "u9"); st.Exists {
		t.Fatal("still there after it was ended")
	}
}

// An executor before v0.2.90 holds back a line longer than its window and all after it till the
// process ends (QGI, 2026-12-01: a Claude's Read of a picture, its turn's end and replies held 77
// minutes). The relay sees the executor ahead and the mirror still, and takes what follows that
// line from past it: the line left out (a line says how much), the rest whole, later output too.
func TestRelayHeldLine(t *testing.T) {
	r := newRigWith(t, "go", func(h *remote.Hub) { h.HoldWait = 300 * time.Millisecond }, func(o *executor.Options) { o.HoldLongLines = true })
	long := strings.Repeat("图a", 600_000) // 2.4 MB, the windows asked from inside it beginning inside a character
	src := filepath.Join(r.state, "long.txt")
	if err := os.WriteFile(src, []byte(`{"type":"user","big":"`+long+`"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(r.root, "uh")
	script := `echo ready; while read l; do if [ "$l" = big ]; then cat ` + src + `; fi; echo "got $l"; done`
	if err := hold.Prepare(dir, hold.Spec{Argv: []string{"/bin/sh", "-c", script}, Env: os.Environ(), Cwd: r.state}); err != nil {
		t.Fatal(err)
	}
	if err := r.machine().Launcher().Start(context.Background(), platform.Unit{Name: "uh"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "ready", func() bool { return strings.Contains(readOut(dir), "ready\n") })
	in := hold.NewInput(dir)
	for _, l := range []string{"big", "done"} {
		if err := in.WriteLine([]byte(l)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond) // the second's answer says the executor's out.log past the line
	}
	waitFor(t, "the lines after the one held", func() bool { return strings.HasSuffix(readOut(dir), "got done\n") })
	want := "ready\n" + fmt.Sprintf(`{"type":"iridium_skipped","bytes":%d}`, len(long)+len(`{"type":"user","big":""}`)+1) + "\ngot big\ngot done\n"
	if got := readOut(dir); got != want {
		t.Fatalf("the mirror: %.300q, want %q", got, want)
	}
	// What comes later comes as ever, at its place.
	if err := in.WriteLine([]byte("later")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "later", func() bool { return strings.HasSuffix(readOut(dir), "got done\ngot later\n") })
}
