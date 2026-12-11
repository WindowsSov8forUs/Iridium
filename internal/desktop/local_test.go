package desktop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/version"
)

func TestSetLocal(t *testing.T) {
	var c Config
	c.add("https://ir.example.com")
	c.setLocal("http://127.0.0.1:7810", true)
	if len(c.Servers) != 2 || !c.Servers[0].Local || c.Servers[0].URL != "http://127.0.0.1:7810" || c.current() != "http://127.0.0.1:7810" {
		t.Fatalf("first start: %+v current %q", c.Servers, c.current())
	}
	// Its public address turned on: the entry moves with it, still the one shown.
	c.setLocal("https://me.example.com", false)
	if len(c.Servers) != 2 || c.local().URL != "https://me.example.com" || c.current() != "https://me.example.com" {
		t.Fatalf("moved: %+v current %q", c.Servers, c.current())
	}
	// Another shown: a later start keeps it.
	c.Current = "https://ir.example.com"
	c.setLocal("https://me.example.com", false)
	if c.current() != "https://ir.example.com" {
		t.Fatalf("later start shows %q", c.current())
	}
}

func TestLocalAddress(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	t.Setenv("IRIDIUM_CONFIG", path)
	if a, err := localAddress(); err != nil || a != "http://127.0.0.1:7810" {
		t.Fatalf("default: %q %v", a, err)
	}
	os.WriteFile(path, []byte(`{"listen": "0.0.0.0:7899"}`), 0o600)
	if a, err := localAddress(); err != nil || a != "http://127.0.0.1:7899" {
		t.Fatalf("any address: %q %v", a, err)
	}
	// On the internet too: the window stays on loopback, no login (otae-c, 2026-11-30).
	os.WriteFile(path, []byte(`{"listen": "127.0.0.1:7899", "public": {"origin": "https://me.example.com"}}`), 0o600)
	if a, err := localAddress(); err != nil || a != "http://127.0.0.1:7899" {
		t.Fatalf("public: %q %v", a, err)
	}
}

// health answers as an Iridium does.
func health() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_ir/health" {
			w.Write([]byte(`{"ok":true}`))
			return
		}
		http.NotFound(w, r)
	}))
}

func TestEnsureRunning(t *testing.T) {
	srv := health()
	defer srv.Close()
	selfExe = func() (string, error) { t.Fatal("started one while one answers"); return "", nil }
	defer func() { selfExe = os.Executable }()
	var l localState
	if err := l.ensure(context.Background(), srv.URL, t.Logf); err != nil {
		t.Fatal(err)
	}
	if st, _ := l.get(); st != localRunning {
		t.Fatalf("state %q", st)
	}
	l.bg.Wait()
}

// This computer's Iridium running another version than the app: the app's binary put in the
// service's binary's place (the runtime starts again on it, runtime.go), in the background, once a
// run, till it runs the app's; a runtime of before that says no binary: ir start, as before; the
// same version, or a build with none stamped: left.
func TestTakeOver(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands for the binary")
	}
	srv := health()
	defer srv.Close()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	exe := filepath.Join(dir, "iridium")
	os.WriteFile(exe, []byte("#!/bin/sh\necho \"$1\" >> "+log+"\n"), 0o755)
	t.Setenv("IRIDIUM_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("IR_APP_CONFIG", filepath.Join(dir, "app.json"))
	if err := saveConfig(Config{Servers: []Server{{URL: srv.URL, Local: true}}}); err != nil {
		t.Fatal(err)
	}
	rec := &Record{Kind: "runtime"}
	rec.save(nil)
	var moved atomic.Bool // the service's binary is the app's now
	var placedAt atomic.Value
	ask, place, def, was := localVersion, placeExe, defaultServiceExe, version.Version
	defer func() {
		selfExe, localVersion, placeExe, defaultServiceExe, version.Version = os.Executable, ask, place, def, was
	}()
	selfExe = func() (string, error) { return exe, nil }
	localVersion = func() string {
		if b, _ := os.ReadFile(log); len(b) > 0 || moved.Load() {
			return "v9.9.9"
		}
		return "v1.0.0"
	}
	placeExe = func(exe, prefix string) (string, error) { placedAt.Store(prefix); moved.Store(true); return "", nil }
	defaultServiceExe = func() string { return "" }
	calls := func() []string { b, _ := os.ReadFile(log); return strings.Fields(string(b)) }
	ctx := context.Background()

	version.Version = "dev"
	(&localState{}).takeOver(ctx, srv.URL, t.Logf)
	if len(calls()) != 0 || moved.Load() {
		t.Fatalf("dev: %v", calls())
	}
	// A runtime of before, no binary where ir start puts it either: ir start; once a run.
	version.Version = "v9.9.9"
	l := &localState{}
	l.takeOver(ctx, srv.URL, t.Logf)
	if got := calls(); len(got) != 1 || got[0] != "start" {
		t.Fatalf("calls %v", got)
	}
	l.takeOver(ctx, srv.URL, t.Logf)
	if got := calls(); len(got) != 1 {
		t.Fatalf("again: %v", got)
	}
	// A runtime that says its binary: this one put in its place, no ir start.
	os.Remove(log)
	rec.Exe = filepath.Join(dir, "service", "iridium")
	rec.save(nil)
	(&localState{}).takeOver(ctx, srv.URL, t.Logf)
	if got, _ := placedAt.Load().(string); got != filepath.Join(dir, "service") || len(calls()) != 0 {
		t.Fatalf("placed at %q, calls %v", got, calls())
	}
	// A runtime of before with the binary where ir start puts it: put there.
	moved.Store(false)
	rec.Exe = ""
	rec.save(nil)
	defaultServiceExe = func() string { return filepath.Join(dir, "opt", "iridium") }
	(&localState{}).takeOver(ctx, srv.URL, t.Logf)
	if got, _ := placedAt.Load().(string); got != filepath.Join(dir, "opt") || len(calls()) != 0 {
		t.Fatalf("placed at %q, calls %v", got, calls())
	}
	// Through ensure: in the background, the state 运行中 at once; told when it runs the app's.
	moved.Store(false)
	done := make(chan string, 1)
	l = &localState{started: func(a string) { done <- a }}
	if err := l.ensure(ctx, srv.URL, t.Logf); err != nil {
		t.Fatal(err)
	}
	if st, _ := l.get(); st != localRunning {
		t.Fatalf("state %q", st)
	}
	select {
	case a := <-done:
		if a != srv.URL {
			t.Fatalf("started %q", a)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never told it runs the app's")
	}
	l.bg.Wait()
}

// Beta 更新 set from 此电脑 with no config of this computer's Iridium yet: a file saying it alone,
// which the daemon reads (unknown fields are an error there), the rest its defaults.
func TestSetLocalBetaNoFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iridium", "config.json")
	t.Setenv("IRIDIUM_CONFIG", path)
	if err := setLocalBeta(true); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(path)
	if err != nil || !c.Update.Beta || !localBeta() {
		t.Fatalf("%+v %v", c.Update, err)
	}
	c.Update.Beta = false
	if !reflect.DeepEqual(c, config.Default()) {
		t.Fatal("not the defaults but beta")
	}
}
