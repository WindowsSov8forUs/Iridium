package desktop

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/version"
)

func TestSetLocal(t *testing.T) {
	var c Config
	c.add("https://ir.example.com")
	c.setLocal("http://127.0.0.1:7810", true)
	// After the one added before it: the rail is the list's order (kumo, 2026-12-15).
	if len(c.Servers) != 2 || !c.Servers[1].Local || c.Servers[1].URL != "http://127.0.0.1:7810" || c.current() != "http://127.0.0.1:7810" {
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

// The rail is one list in the list's order, this computer's where it was added or dragged to, no
// line (kumo, 2026-12-15); hidden, it is left out. ⌘1–9 and Ctrl+Tab go by the same order.
func TestRailOrderMixed(t *testing.T) {
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	u := &ui{}
	c, _ := loadConfig() // the first start's
	c.add("https://a.example")
	c.setLocal("http://127.0.0.1:7810", false)
	c.add("https://b.example")
	order := func() string { return strings.Join(u.railOrder(c), " ") }
	if got := order(); got != "https://a.example http://127.0.0.1:7810 https://b.example" {
		t.Fatalf("added: %s", got)
	}
	// Dragged: one dropped on another takes its place, this computer's as any.
	c.reorder("http://127.0.0.1:7810", "https://b.example")
	if got := order(); got != "https://a.example https://b.example http://127.0.0.1:7810" {
		t.Fatalf("local dragged down: %s", got)
	}
	c.reorder("http://127.0.0.1:7810", "https://a.example")
	if got := order(); got != "http://127.0.0.1:7810 https://a.example https://b.example" {
		t.Fatalf("local dragged up: %s", got)
	}
	c.reorder("https://a.example", "https://b.example")
	if got := order(); got != "http://127.0.0.1:7810 https://b.example https://a.example" {
		t.Fatalf("other dragged down: %s", got)
	}
	c.NoServer = true
	if got := order(); got != "https://b.example https://a.example" {
		t.Fatalf("stopped: %s", got)
	}
	// Kept as dragged, a new file's: read again, nothing moved.
	c.NoServer = false
	c.reorder("http://127.0.0.1:7810", "https://a.example")
	if err := saveConfig(c); err != nil {
		t.Fatal(err)
	}
	got, _ := loadConfig()
	if s := strings.Join(u.railOrder(got), " "); s != "https://b.example https://a.example http://127.0.0.1:7810" {
		t.Fatalf("saved: %s", s)
	}
}

// A file from before had the rail put this computer's first whatever the list said: read, it is
// first in the list too, as it was seen; then it moves as any.
func TestRailOrderFromBefore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.json")
	t.Setenv("IR_APP_CONFIG", path)
	old := `{"servers":[{"url":"https://a.example"},{"url":"http://127.0.0.1:7810","local":true},{"url":"https://b.example"}]}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	u := &ui{}
	c, err := loadConfig()
	if err != nil || !c.RailMixed {
		t.Fatalf("read: %+v %v", c, err)
	}
	if s := strings.Join(u.railOrder(c), " "); s != "http://127.0.0.1:7810 https://a.example https://b.example" {
		t.Fatalf("from before: %s", s)
	}
	_, _ = updateConfig(func(c *Config) { c.reorder("http://127.0.0.1:7810", "https://b.example") })
	c, _ = loadConfig()
	if s := strings.Join(u.railOrder(c), " "); s != "https://a.example https://b.example http://127.0.0.1:7810" {
		t.Fatalf("dragged after: %s", s)
	}
	// No file yet: nothing to keep.
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))
	if c, _ := loadConfig(); !c.RailMixed {
		t.Fatal("first start: not mixed")
	}
}

func TestLocalAddress(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	t.Setenv("IRIDIUM_CONFIG", path)
	if a, err := localAddress(); err != nil || a != "http://127.0.0.1:7650" {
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

func TestLocalPathWaitsForEnvOverDefaultConfig(t *testing.T) {
	home := t.TempDir()
	alt := filepath.Join(t.TempDir(), "xdg")
	if err := os.MkdirAll(filepath.Join(home, ".config", "iridium"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(alt, "iridium"), 0o700); err != nil {
		t.Fatal(err)
	}
	defCfg := filepath.Join(home, ".config", "iridium", "config.json")
	altCfg := filepath.Join(alt, "iridium", "config.json")
	if err := os.WriteFile(defCfg, []byte(`{"listen": "127.0.0.1:7810"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(altCfg, []byte(`{"listen": "127.0.0.1:7899"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("IRIDIUM_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("IR_APP_CONFIG", filepath.Join(t.TempDir(), "app.json"))

	envRead.Add(1)
	done := make(chan struct {
		path string
		addr string
		err  error
	}, 1)
	go func() {
		p := localPath()
		a, err := localAddress()
		done <- struct {
			path string
			addr string
			err  error
		}{p, a, err}
	}()
	select {
	case got := <-done:
		envRead.Done()
		t.Fatalf("localPath returned before envRead finished: %+v", got)
	case <-time.After(50 * time.Millisecond):
	}
	t.Setenv("XDG_CONFIG_HOME", alt)
	envRead.Done()
	got := <-done
	if got.err != nil || got.path != altCfg || got.addr != "http://127.0.0.1:7899" {
		t.Fatalf("got %+v, want %q and http://127.0.0.1:7899", got, altCfg)
	}
	if c, err := setServer(true); err != nil || c.local() == nil || c.local().URL != "http://127.0.0.1:7899" {
		t.Fatalf("setServer(true): %+v %v", c.local(), err)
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
	ask, place, def, at, was := localVersion, placeExe, defaultServiceExe, localSchema, version.Version
	defer func() {
		selfExe, localVersion, placeExe, defaultServiceExe, localSchema, version.Version = os.Executable, ask, place, def, at, was
	}()
	localSchema = store.Schema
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
	// The app's service with a binary of its own beside it, the same version even: ir start, which
	// links it to the app's again. Not where that binary migrated the database past the app's.
	inApp := inBundle
	defer func() { inBundle = inApp }()
	inBundle = func(p string) bool { return p == exe }
	apart := filepath.Join(dir, "iridium-apart")
	os.WriteFile(apart, []byte("x"), 0o755)
	rec.Exe = apart
	rec.save(nil)
	moved.Store(true) // it runs the app's version
	localSchema = func() int { return store.Schema() + 1 }
	(&localState{}).takeOver(ctx, srv.URL, t.Logf)
	if got := calls(); len(got) != 0 {
		t.Fatalf("a newer database: %v", got)
	}
	localSchema = store.Schema
	(&localState{}).takeOver(ctx, srv.URL, t.Logf)
	if got := calls(); len(got) != 1 || got[0] != "start" {
		t.Fatalf("apart: %v", got)
	}
	os.Remove(log)
	rec.Exe = exe // the app's own: nothing to do
	rec.save(nil)
	(&localState{}).takeOver(ctx, srv.URL, t.Logf)
	if got := calls(); len(got) != 0 {
		t.Fatalf("one program: %v", got)
	}
	inBundle = inApp
	rec.Exe = ""
	rec.save(nil)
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

func TestLocalAddressWithUnknownFieldAndNewerDB(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	t.Setenv("IRIDIUM_CONFIG", cfgPath)
	if err := os.WriteFile(cfgPath, []byte(`{"listen":"0.0.0.0:7911","futureOption":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	oldSchema := localSchema
	defer func() { localSchema = oldSchema }()

	localSchema = store.Schema
	if _, err := localAddress(); err == nil {
		t.Fatal("same schema with unknown field should still fail strict config.Load")
	}

	localSchema = func() int { return store.Schema() + 2 }
	if got, err := localAddress(); err != nil || got != "http://127.0.0.1:7911" {
		t.Fatalf("newer DB with unknown field: got=(%q, %v), want http://127.0.0.1:7911", got, err)
	}
}

func TestEnsureStopsOnDatabaseNewer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands for the binary")
	}
	dir := t.TempDir()
	logFile := filepath.Join(dir, "calls")
	exe := filepath.Join(dir, "iridium")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho \"$1\" >> "+logFile+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IRIDIUM_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("IR_APP_CONFIG", filepath.Join(dir, "app.json"))
	rec := &Record{Kind: "runtime", Server: "未运行", ServerError: ServerErrorDatabaseNewer}
	rec.save(nil)
	rd, _ := runDir()
	t.Cleanup(func() { _ = os.RemoveAll(rd) })

	oldSelf, oldDef, oldSchema := selfExe, defaultServiceExe, localSchema
	defer func() { selfExe, defaultServiceExe, localSchema = oldSelf, oldDef, oldSchema }()
	selfExe = func() (string, error) { return exe, nil }
	defaultServiceExe = func() string { return exe }
	localSchema = func() int { return store.Schema() + 5 }

	var l localState
	err := l.ensure(context.Background(), "http://127.0.0.1:1", t.Logf)
	if !errors.Is(err, ErrDatabaseNewer) {
		t.Fatalf("runtime record database-newer: err=%v, want ErrDatabaseNewer", err)
	}
	if b, _ := os.ReadFile(logFile); len(b) != 0 {
		t.Fatalf("must not run ir start or iridium run: %q", b)
	}

	// No runtime record, database newer than app, and self is the installed binary.
	_ = os.RemoveAll(rd)
	var l2 localState
	err = l2.ensure(context.Background(), "http://127.0.0.1:1", t.Logf)
	if !errors.Is(err, ErrDatabaseNewer) {
		t.Fatalf("no runtime database-newer: err=%v, want ErrDatabaseNewer", err)
	}
	if b, _ := os.ReadFile(logFile); len(b) != 0 {
		t.Fatalf("must not run ir start or iridium run without runtime: %q", b)
	}
}

func TestEnsureClearsStaleDatabaseNewerAfterRecovery(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("IRIDIUM_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("IR_APP_CONFIG", filepath.Join(dir, "app.json"))
	rec := &Record{Kind: "runtime", Server: "运行中"}
	rec.save(nil)
	rd, _ := runDir()
	t.Cleanup(func() { _ = os.RemoveAll(rd) })

	srv := health()
	defer srv.Close()

	var l localState
	l.set("未运行", ErrDatabaseNewer)
	if got := l.currentServerError(); got != "" {
		t.Fatalf("stale ErrDatabaseNewer not cleared when live runtime recovered: %q", got)
	}
	if _, err := l.get(); err != nil {
		t.Fatalf("cached ErrDatabaseNewer should be cleared, got %v", err)
	}
	if err := l.ensure(context.Background(), srv.URL, t.Logf); err != nil {
		t.Fatalf("ensure after recovery: %v", err)
	}
	if st, err := l.get(); st != localRunning || err != nil {
		t.Fatalf("state after recovery = (%q, %v), want (%q, nil)", st, err, localRunning)
	}
	l.bg.Wait()
}

func TestEnsureNeverSpawnsRunAfterStartFailsOrReportsNewer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands for the binary")
	}
	for _, mode := range []string{"start-fails", "start-reports-newer"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			logFile := filepath.Join(dir, "calls")
			other := filepath.Join(dir, "installed")
			if err := os.WriteFile(other, []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			appCfg := filepath.Join(dir, "app.json")
			t.Setenv("IRIDIUM_CONFIG", filepath.Join(dir, "config.json"))
			t.Setenv("IR_APP_CONFIG", appCfg)
			rd, _ := runDir()
			t.Cleanup(func() { _ = os.RemoveAll(rd) })
			exe := filepath.Join(dir, "self")
			var script string
			if mode == "start-fails" {
				script = "#!/bin/sh\necho \"$1\" >> " + logFile + "\nexit 1\n"
			} else {
				script = "#!/bin/sh\necho \"$1\" >> " + logFile + "\n" +
					"mkdir -p " + rd + "\n" +
					"printf '{\"kind\":\"runtime\",\"pid\":%d,\"server\":\"未运行\",\"serverError\":\"database-newer\"}' " + strconv.Itoa(os.Getpid()) + " > " + filepath.Join(rd, strconv.Itoa(os.Getpid())+".json") + "\n" +
					"exit 0\n"
			}
			if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}

			oldSelf, oldDef, oldSchema, oldWait := selfExe, defaultServiceExe, localSchema, startWait
			defer func() { selfExe, defaultServiceExe, localSchema, startWait = oldSelf, oldDef, oldSchema, oldWait }()
			selfExe = func() (string, error) { return exe, nil }
			defaultServiceExe = func() string { return other }
			localSchema = func() int { return store.Schema() + 5 }
			startWait = 3 * time.Second

			start := time.Now()
			var l localState
			err := l.ensure(context.Background(), "http://127.0.0.1:1", t.Logf)
			if !errors.Is(err, ErrDatabaseNewer) {
				t.Fatalf("err = %v, want ErrDatabaseNewer", err)
			}
			if mode == "start-reports-newer" && time.Since(start) >= 2*time.Second {
				t.Fatalf("waited too long for database-newer: %v", time.Since(start))
			}
			b, _ := os.ReadFile(logFile)
			calls := strings.Fields(string(b))
			if len(calls) != 1 || calls[0] != "start" {
				t.Fatalf("expected only [start], got %v", calls)
			}
		})
	}
}

func TestEnsureSlowNewerBinaryReportsUnresponsiveNotDatabaseNewer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands for the binary")
	}
	dir := t.TempDir()
	logFile := filepath.Join(dir, "calls")
	other := filepath.Join(dir, "installed")
	if err := os.WriteFile(other, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IRIDIUM_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("IR_APP_CONFIG", filepath.Join(dir, "app.json"))
	rd, _ := runDir()
	t.Cleanup(func() { _ = os.RemoveAll(rd) })
	exe := filepath.Join(dir, "self")
	script := "#!/bin/sh\necho \"$1\" >> " + logFile + "\n" +
		"mkdir -p " + rd + "\n" +
		"printf '{\"kind\":\"runtime\",\"pid\":%d,\"server\":\"启动中\"}' " + strconv.Itoa(os.Getpid()) + " > " + filepath.Join(rd, strconv.Itoa(os.Getpid())+".json") + "\n" +
		"exit 0\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	oldSelf, oldDef, oldSchema, oldWait := selfExe, defaultServiceExe, localSchema, startWait
	defer func() { selfExe, defaultServiceExe, localSchema, startWait = oldSelf, oldDef, oldSchema, oldWait }()
	selfExe = func() (string, error) { return exe, nil }
	defaultServiceExe = func() string { return other }
	localSchema = func() int { return store.Schema() + 5 }
	startWait = 200 * time.Millisecond

	var l localState
	err := l.ensure(context.Background(), "http://127.0.0.1:1", t.Logf)
	if err == nil || errors.Is(err, ErrDatabaseNewer) || err.Error() != "本机 Iridium 未响应" {
		t.Fatalf("err = %v, want 本机 Iridium 未响应", err)
	}
	b, _ := os.ReadFile(logFile)
	if calls := strings.Fields(string(b)); len(calls) != 1 || calls[0] != "start" {
		t.Fatalf("expected only [start], got %v", calls)
	}
}

func TestHomeViewClearsStaleStartupErrorWhenAnswering(t *testing.T) {
	srv := health()
	defer srv.Close()
	u := &ui{upd: &selfUpdate{}}
	u.here.set("未运行", errors.New("本机 Iridium 未响应"))
	c := Config{Servers: []Server{{URL: srv.URL, Local: true}}}
	msg := u.homeView(c, "who", "")
	if _, hasErr := msg["error"]; hasErr {
		t.Fatalf("stale error should be cleared when local server answers: %v", msg["error"])
	}
	if st, err := u.here.get(); st != localRunning || err != nil {
		t.Fatalf("here state = (%q, %v), want (%q, nil)", st, err, localRunning)
	}
}

func TestCurrentServerErrorSkipsProbeWhileEnvReading(t *testing.T) {
	prevSchema := localSchema
	called := false
	localSchema = func() int {
		called = true
		envRead.Wait()
		return 999
	}
	defer func() { localSchema = prevSchema }()

	envRead.Add(1)
	envReading.Store(true)
	defer func() {
		envReading.Store(false)
		envRead.Done()
	}()

	var l localState
	done := make(chan string, 1)
	go func() { done <- l.currentServerError() }()
	select {
	case got := <-done:
		if got != "" || called {
			t.Fatalf("got %q called=%v, want empty without probing while envReading", got, called)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("currentServerError blocked while envReading")
	}
}
