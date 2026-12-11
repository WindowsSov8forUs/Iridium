package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/install"
	"github.com/kumoSleeping/iridium/internal/version"
)

// The Iridium on this computer (docs/app.md "本机"): the daemon this same binary is, run as the
// user's service (iridium install -now: systemd, launchd, a logon task) so that it outlives the
// window and the app. A first start of the app puts it in the list and shows it; later starts show
// the one shown last. The app never joins it: it is this computer.

// selfExe is this binary, which is the daemon too; startWait, how long a daemon just started has
// to answer. Tests change them.
var (
	selfExe   = os.Executable
	startWait = 30 * time.Second
)

// localPath is the daemon's config file: IRIDIUM_CONFIG (tests), else its default.
func localPath() string {
	if p := os.Getenv("IRIDIUM_CONFIG"); p != "" {
		return p
	}
	return config.DefaultPath()
}

// localAddress is where the window finds this computer's Iridium: its public address when it has
// one (on loopback its page answers that host only), else its listening address on loopback.
func localAddress() (string, error) {
	cfg, err := config.Load(localPath())
	if err != nil {
		return "", err
	}
	// Always this machine's own address, a public one or not: no login for the window there
	// (otae-c, 2026-11-30: on the public address it had to log in, and seemed gone till then).
	host, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return "", fmt.Errorf("listen %q: %w", cfg.Listen, err)
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port), nil
}

// localState is the local Iridium's, for the pages and the tray: "" not in the list, else
// starting, running, or what stopped it.
type localState struct {
	mu    sync.Mutex
	state string // "启动中", "运行中", or an error's short words
	err   error
	busy  bool
	// tookOver: takeOver tried in this run of the app.
	tookOver bool
	// started: told once this computer's Iridium has started again on the app's binary (the
	// window's cookies looked at again: gui.go recookie). nil: none.
	started func(address string)
	bg      sync.WaitGroup // takeOver under way (tests wait for it)
}

// errBusy: another ensure is at it; that one's end says how it went.
var errBusy = errors.New("busy")

const (
	localStarting = "启动中"
	localRunning  = "运行中"
)

func (l *localState) get() (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state, l.err
}

func (l *localState) set(state string, err error) {
	l.mu.Lock()
	l.state, l.err = state, err
	l.mu.Unlock()
}

// ensure has this computer's Iridium running at address: already answering, else installed as the
// user's service and started (iridium install -now), else, where that cannot be, started by the
// app on its own, apart from it. It returns once it answers, or with why not.
func (l *localState) ensure(ctx context.Context, address string, logf func(string, ...any)) error {
	l.mu.Lock()
	if l.busy {
		l.mu.Unlock()
		return errBusy
	}
	l.busy = true
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.busy = false
		l.mu.Unlock()
	}()
	if answers(ctx, address) {
		l.bg.Go(func() { l.takeOver(context.WithoutCancel(ctx), address, logf) })
		l.set(localRunning, nil)
		return nil
	}
	l.set(localStarting, nil)
	self, err := selfExe()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		l.set("未运行", err)
		return err
	}
	// ir started as the user's service (ir start --headless): its runtime starts this
	// computer's Iridium, as the settings have it on.
	_ = SetServer(true)
	// The runtime already runs (an Iridium is joined): it reads the settings every 2 seconds and
	// starts this computer's Iridium itself. ir start would start the runtime again, and every
	// join's connection with it (kumo, 2026-11-22: 此电脑 turned on, the others were cut off).
	// One kept by a service of before runs joins only (RunJoins): ir start puts the runtime in
	// its place at once.
	if r, running := RuntimeRecord(); running && !r.JoinsOnly && waitAnswer(ctx, address, startWait) {
		l.set(localRunning, nil)
		return nil
	}
	cmd := exec.CommandContext(ctx, self, "start", "--headless", "--as-is", "-config", localPath())
	quiet(cmd)
	out, err := cmd.CombinedOutput()
	logf("local: ir start --headless: %v\n%s", err, out)
	if err == nil && waitAnswer(ctx, address, startWait) {
		l.set(localRunning, nil)
		return nil
	}
	// No user service here (no systemd for the user, say): the runtime on its own, apart from the
	// app, so that it keeps running when the app quits. It runs till the computer restarts.
	serve := exec.Command(self, "run", "-config", localPath())
	quiet(serve)
	detach(serve)
	if err := serve.Start(); err != nil {
		l.set("未运行", err)
		return err
	}
	logf("local: iridium run started apart, pid %d", serve.Process.Pid)
	_ = serve.Process.Release()
	if waitAnswer(ctx, address, startWait) {
		l.set(localRunning, nil)
		return nil
	}
	err = errors.New("本机 Iridium 未响应")
	l.set("未运行", err)
	return err
}

// takeOver: this computer's Iridium, run by the runtime, is to be the app's own version, the app
// and it being one program (otae-c, 2026-12-07: a test build of the app opened, every page was the
// service's older one). Another (an app downloaded and opened from elsewhere, or updated there):
// this binary is put in the service's binary's place, as an update puts it; the runtime sees it
// replaced and starts again on it, its server taken over and started again on it (runtime.go).
// Not ir start: on Windows it ends the runtime through the task scheduler, which left its server
// running on with nothing to look after it, the old version for good (otae-c #498). Once a run
// of the app, in the background: the server answers all along, the page not held for it.
func (l *localState) takeOver(ctx context.Context, address string, logf func(string, ...any)) {
	l.mu.Lock()
	tried := l.tookOver
	l.tookOver = true
	l.mu.Unlock()
	// A build from source with no version stamped (go run) never puts itself in a service's place.
	if tried || version.Version == "dev" {
		return
	}
	c, _ := loadConfig()
	r, ok := RuntimeRecord()
	if !ok || r.JoinsOnly || !c.serverOn() {
		return
	}
	v := localVersion()
	if v == "" || v == version.Version {
		return
	}
	self, err := selfExe()
	if err != nil {
		return
	}
	service := r.Exe
	if service == "" {
		// A runtime of before, which says no binary: where ir start puts it.
		service = defaultServiceExe()
	}
	if service == "" {
		// None there either: ir start, as before.
		logf("local: this computer's Iridium runs %s, the app %s: ir start from %s", v, version.Version, self)
		cmd := exec.CommandContext(ctx, self, "start", "--headless", "--as-is", "-config", localPath())
		quiet(cmd)
		out, err := cmd.CombinedOutput()
		logf("local: ir start --headless: %v\n%s", err, out)
	} else {
		logf("local: this computer's Iridium runs %s, the app %s: %s put in place of %s", v, version.Version, self, service)
		if _, err := placeExe(self, filepath.Dir(service)); err != nil {
			logf("local: %v", err)
			return
		}
	}
	for end := time.Now().Add(5 * time.Minute); time.Now().Before(end); time.Sleep(2 * time.Second) {
		if localVersion() == version.Version && answers(ctx, address) {
			logf("local: runs %s", version.Version)
			l.mu.Lock()
			f := l.started
			l.mu.Unlock()
			if f != nil {
				f(address)
			}
			return
		}
	}
	logf("local: still %s", localVersion())
}

// defaultServiceExe is the service's binary where ir start puts it (cmd/iridium placeFlags), if it
// is there; "" not. Tests change it.
var defaultServiceExe = func() string {
	name := "iridium"
	home, _ := os.UserHomeDir()
	prefix := filepath.Join(home, ".local", "opt", "iridium")
	if runtime.GOOS == "windows" {
		name = "iridium.exe"
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			prefix = filepath.Join(d, "Iridium")
		}
	}
	p := filepath.Join(prefix, name)
	if fi, err := os.Stat(p); err != nil || fi.IsDir() {
		return ""
	}
	return p
}

// placeExe puts exe in the service's place (prefix). Tests change it.
var placeExe = func(exe, prefix string) (string, error) { return install.Place(exe, prefix, "") }

// localVersion is the version this computer's Iridium says it runs ("" none answers on its
// socket). Tests change it.
var localVersion = func() string {
	st, err := askUpdate(localPath())()
	if err != nil {
		return ""
	}
	return st.Current
}

// answers: is an Iridium at address (its /_ir/health)?
func answers(ctx context.Context, address string) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return isIridium(ctx, address) == nil
}

func waitAnswer(ctx context.Context, address string, d time.Duration) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if answers(ctx, address) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(500 * time.Millisecond):
		}
	}
	return false
}

// localBeta says whether this computer's Iridium has Beta 更新 on (config update.beta): the app's
// own update offers betas then too (kumo, 2026-12-09).
func localBeta() bool {
	cfg, err := config.Load(localPath())
	return err == nil && cfg.Update.Beta
}

// setLocalBeta turns Beta 更新 of this computer's Iridium on or off (此电脑 › Beta 更新): by its
// daemon where it runs (PUT settings, the host's own way in: it keeps it in its config and looks
// for an update again), else in its config file, which it reads as it starts. The app's own
// update follows it (localBeta). No such file yet (an app that only uses Iridiums elsewhere): one
// saying this alone, the rest left to the defaults.
func setLocalBeta(on bool) error {
	path := localPath()
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		return os.WriteFile(path, fmt.Appendf(nil, "{\"update\": {\"beta\": %t}}\n", on), 0o600)
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	req, _ := http.NewRequest(http.MethodPut, "http://ir/v1/internal/settings", strings.NewReader(fmt.Sprintf(`{"beta":%t}`, on)))
	req.Header.Set("Content-Type", "application/json")
	res, err := socketClient(cfg.SocketPath(), 10*time.Second).Do(req)
	if err != nil { // not running
		cfg.Update.Beta = on
		return cfg.Save(path)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("beta: %s", res.Status)
	}
	return nil
}

// socketClient asks this computer's Iridium on its socket (sock), the host's own way in.
func socketClient(sock string, timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
}
