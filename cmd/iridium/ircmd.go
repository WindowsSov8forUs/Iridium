package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	cucli "github.com/kumoSleeping/iridium/icu/cli"
	"github.com/kumoSleeping/iridium/internal/agents"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/desktop"
	"github.com/kumoSleeping/iridium/internal/install"
	"github.com/kumoSleeping/iridium/internal/irhelp"
	"github.com/kumoSleeping/iridium/internal/macapp"
)

// ir start, stop, server, join, leave (docs/app.md "运行时"): ir as the user's service, the
// runtime (iridium run), and what it holds: this computer's Iridium on or off, the Iridiums it
// joins. The settings are the app's (desktop.Config), the same the window's switches change; the
// runtime follows them live.

const runtimeUsage = `  ir app                           Iridium's window (the desktop app); one open already comes forward
  ir start [--headless] [--no-server]
                                   ir as this computer's service (at login, too), and its window
                                   unless --headless; --no-server: no Iridium of its own here
  ir stop                          the service stopped and taken away (the settings kept)
  ir server on|link|off            this computer's own Iridium: full web, headless Agent link, or off
  ir icu on|off                    Computer Use (icu) module on or off on this computer
  ir cu <command>                  capture and control the local screen
  ir status                        the version, and what runs here
  ir serve [--mode full|link]      the same in this terminal, till it closes
`

// byAgent: does an agent run this (a session's ir), not a person at a terminal? What starts at
// login is a person's to say.
func byAgent() bool {
	if os.Getenv("CLAUDECODE") != "" {
		return true
	}
	for _, k := range agents.SessionVars() {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

func refuseAgent(cmd string) bool {
	if byAgent() {
		fmt.Fprintf(os.Stderr, "ir %s 改的是这台电脑的开机自启和接入，需在终端里手动运行；agent 不能代为运行（接入别的 Iridium：ir api help joined）。\n", cmd)
		return true
	}
	return false
}

// runtimeCmd is ir's start, stop, server, computer; ok false: not one of them.
func runtimeCmd(args []string) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	// Its help (irhelp.Command): -h is never one of its arguments.
	switch args[0] {
	case "app", "start", "stop", "server", "icu", "computer", "status", "serve":
		if irhelp.Wants(args[1:]) {
			fmt.Print(irhelp.Command(args[0]))
			return 0, true
		}
	}
	switch args[0] {
	case "cu":
		return cucli.Main(args[1:]), true
	case "icu":
		// With anything else it is the cli's: a script for a window.
		if len(args) == 2 && (args[1] == "on" || args[1] == "off") {
			return icuCmd(args[1] == "on"), true
		}
		return 0, false
	case "app":
		return appCmd(), true
	case "start":
		return startCmd(args[1:]), true
	case "stop":
		return stopCmd(args[1:]), true
	case "server":
		return serverCmd(args[1:]), true
	case "computer":
		return computerCmd(args[1:]), true
	case "status":
		return statusCmd(args[1:]), true
	case "serve":
		return run(args[1:]), true
	}
	return 0, false
}

// startCmd is ir start: the settings changed as asked (--no-server), the binary placed,
// the service that runs the runtime written and started (again, on this binary, if it ran), and
// the window opened unless --headless (or there is no screen).
func startCmd(args []string) int {
	if refuseAgent("start") {
		return 2
	}
	fs := flag.NewFlagSet("ir start", flag.ContinueOnError)
	var rf runFlags
	rf.registerOwn(fs)
	headless := fs.Bool("headless", false, "no window")
	asIs := fs.Bool("as-is", false, "the settings as they are (the window's start: this computer's Iridium not turned on)")
	unit := fs.String("unit", "iridium", "the service's name")
	prefix, bin := placeFlags(fs)
	fs.Usage = func() { fmt.Fprint(os.Stderr, "usage:\n"+runtimeUsage) }
	if err := fs.Parse(args); err != nil {
		return 2
	}
	defPrefix, _ := defaultPlacePrefix()
	if code, ok := delegateStart(rf.config, *prefix, defPrefix, args, os.Stdout, os.Executable, runInstalledStart); ok {
		return code
	}
	if !*asIs {
		// ir start runs this computer's own Iridium unless --no-server: asked for here, in words.
		if err := desktop.SetServer(!rf.noServer); err != nil {
			return failedCmd("start", err)
		}
	}
	if !desktop.Needed() {
		fmt.Fprintln(os.Stderr, "ir start: nothing to run: --no-server with no Iridium joined")
		return 2
	}
	exe, err := startRuntime(rf.config, *unit, *prefix, *bin)
	if err != nil {
		return failedCmd("start", err)
	}
	if !*headless && desktop.CanShow() {
		openWindowWith(exe, rf.noServer)
	}
	printStatus(rf.config, *unit)
	return 0
}

// startRuntime has the runtime running as the service: written (again) and started, started
// again if it ran (it may run an older binary), and waited for.
func startRuntime(cfg, unit, prefix, bin string) (string, error) {
	_, running := desktop.RuntimeRecord()
	// A service there already is restarted to take its new command: one `iridium install` made
	// (serve, no runtime record) kept running the server as it was, the runtime never came and the
	// join was dropped (test instance, 2026-12-07).
	restart := running || install.Look(unit).File != ""
	s := service{config: cfg, unit: unit, prefix: prefix, bin: bin, now: true, reload: true, restart: restart, command: "run"}
	exe, err := s.register()
	if err != nil {
		return "", err
	}
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		if r, ok := desktop.RuntimeRecord(); ok && (!running || time.Since(r.Since) < 30*time.Second) {
			return exe, nil
		}
	}
	return "", fmt.Errorf("ir 20 秒内没有起来（ir status 看服务的状态）")
}

// openWindow starts the window apart (one runs already: it shows that one).
func openWindow(noServer bool) { openWindowWith("", noServer) }

func openWindowWith(exe string, noServer bool) {
	self := exe
	if self == "" {
		var err error
		self, err = os.Executable()
		if err != nil {
			return
		}
	}
	// "app" is the public launcher; invoking it here would launch another copy recursively.
	cmd := exec.Command(self, "window")
	if noServer {
		cmd.Args = append(cmd.Args, "--no-server")
	}
	desktop.Detach(cmd)
	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}
}

// appCmd is ir app: the window, as Iridium is opened from the Dock or the Start menu (kumo,
// 2026-11-23: ir start told of first, one saw nothing come). On a Mac through the system (open), the
// app as an app; elsewhere this binary, apart.
func appCmd() int {
	if !desktop.CanShow() {
		fmt.Fprintln(os.Stderr, "ir app: 这台电脑没有图形界面（只要服务：ir start --headless）")
		return 1
	}
	if self, err := os.Executable(); err == nil && runtime.GOOS == "darwin" {
		if r, err := filepath.EvalSymlinks(self); err == nil {
			self = r
		}
		if app := macapp.Of(self); app != "" {
			if out, err := exec.Command("open", app).CombinedOutput(); err != nil {
				fmt.Fprintf(os.Stderr, "ir app: %v %s\n", err, out)
				return 1
			}
			return 0
		}
	}
	openWindow(false)
	return 0
}

// stopCmd is ir stop: the service stopped and taken away; settings, binary and state kept.
func stopCmd(args []string) int {
	if refuseAgent("stop") {
		return 2
	}
	fs := flag.NewFlagSet("ir stop", flag.ContinueOnError)
	unit := fs.String("unit", "iridium", "the service's name")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := install.Uninstall(*unit, func(f string, a ...any) { fmt.Printf(f+"\n", a...) }); err != nil {
		return failedCmd("stop", err)
	}
	return 0
}

// serverCmd is ir server on|link|off.
func serverCmd(args []string) int {
	if len(args) != 1 || (args[0] != "on" && args[0] != "link" && args[0] != "off") {
		fmt.Fprintln(os.Stderr, "usage: ir server on|link|off")
		return 2
	}
	if refuseAgent("server") {
		return 2
	}
	mode := args[0]
	if mode == "on" {
		mode = "full"
	}
	if err := desktop.SetServerMode(mode); err != nil {
		return failedCmd("server", err)
	}
	return applied("server", config.DefaultPath())
}

// icuCmd is ir icu on|off.
func icuCmd(on bool) int {
	if refuseAgent("icu") {
		return 2
	}
	if err := desktop.SetICU(on); err != nil {
		return failedCmd("icu", err)
	}
	return applied("icu", config.DefaultPath())
}

// applied: the runtime takes the settings at once; one not running is started; with nothing left
// for it (no Iridium of this computer's own, none joined) the service is taken away.
func applied(cmd, cfg string) int {
	if !desktop.Needed() {
		if install.Look("iridium").File != "" {
			if err := install.Uninstall("iridium", func(string, ...any) {}); err != nil {
				return failedCmd(cmd, err)
			}
		}
		printStatus(cfg, "iridium")
		return 0
	}
	if !runtimeFollows() {
		if err := ensureRuntime(cfg); err != nil {
			return failedCmd(cmd, err)
		}
	} else {
		time.Sleep(3 * time.Second) // its next look at the settings
	}
	printStatus(cfg, "iridium")
	return 0
}

// ensureRuntime has the runtime running, as the user's service: started if it is not. A server
// installed alone (iridium install: its service runs serve) goes on under the runtime that takes
// its service's place, as this computer's own Iridium, with the config file it had.
func ensureRuntime(cfg string) error {
	if runtimeFollows() {
		return nil
	}
	on, cfg := keepServer(install.Look("iridium"), cfg)
	if on && !desktop.ServerOn() {
		os.Setenv("IRIDIUM_CONFIG", cfg) // its address (desktop.SetServer)
		if err := desktop.SetServer(true); err != nil {
			return err
		}
	}
	home, _ := os.UserHomeDir()
	prefix := filepath.Join(home, ".local", "opt", "iridium")
	bin := filepath.Join(home, ".local", "bin")
	if runtime.GOOS == "windows" {
		prefix = install.ProgramDir()
		if exe := install.ProgramPath(); exe != "" {
			prefix = filepath.Dir(exe)
		}
		bin = prefix
	}
	_, err := startRuntime(cfg, "iridium", prefix, bin)
	return err
}

// runtimeFollows: a runtime runs that does what the settings say: not one kept by a service of
// before (joins only) while this computer's Iridium is on in them.
func runtimeFollows() bool {
	r, ok := desktop.RuntimeRecord()
	return ok && !(r.JoinsOnly && desktop.ServerOn())
}

// keepServer: the service s, about to be the runtime's, runs this computer's Iridium (serve with
// no --no-server), and the config file it runs it with (else cfg). One whose command cannot be
// read is taken to run it: kept on, never stopped by mistake. None (no service): no.
func keepServer(s install.Service, cfg string) (bool, string) {
	if s.File == "" {
		return false, cfg
	}
	if len(s.Argv) == 0 {
		return true, cfg
	}
	serve, on := false, true
	for i, a := range s.Argv[1:] {
		switch {
		case a == "serve":
			serve = true
		case a == "run":
			on = false // the runtime's own: the settings say
		case a == "--no-server" || a == "-no-server":
			on = false
		case (a == "-config" || a == "--config") && i+2 < len(s.Argv):
			cfg = s.Argv[i+2]
		case strings.HasPrefix(a, "-config=") || strings.HasPrefix(a, "--config="):
			_, cfg, _ = strings.Cut(a, "=")
		}
	}
	return serve && on, cfg
}
func failedCmd(cmd string, err error) int {
	fmt.Fprintf(os.Stderr, "ir %s: %v\n", cmd, err)
	return 1
}

// runtimeMain is iridium run: the runtime, as the service runs it.
func runtimeMain(args []string) int {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	cfg := fs.String("config", config.DefaultPath(), "this computer's Iridium's config file")
	fs.Parse(args)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return desktop.Runtime(ctx, desktop.RuntimeOptions{Config: *cfg, Logf: log.Printf})
}
